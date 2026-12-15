package pesit

import (
	"crypto/tls"
	"errors"
	"io"
	"net"

	"code.waarp.fr/lib/pesit"

	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/fs"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/log"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
	"code.waarp.fr/apps/gateway/gateway/pkg/pipeline"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/protocol"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/protoutils"
	"code.waarp.fr/apps/gateway/gateway/pkg/tasks"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils"
)

// Ensures Client implements the optional clientService interfaces.
var _ interface {
	protocol.TransferClient
	protocol.PauseHandler
	protocol.CancelHandler
	tasks.MessageSender
} = &clientTransfer{}

type clientTransfer struct {
	// sendFile is the file being sent, read by the request to size the articles.
	sendFile io.ReadSeeker

	isTLS      bool
	pip        *pipeline.Pipeline
	clientConf *ClientConfigTLS
	client     *pesit.Client
	dialer     *protoutils.TraceDialer
	pesitID    uint32

	pTrans *pesit.ClientTransfer
}

func (c *clientTransfer) configureClient(config *PartnerConfig) *pipeline.Error {
	// configure checkpoints
	if utils.If(config.DisableCheckpoints.Valid,
		config.DisableCheckpoints.Value,
		c.clientConf.DisableCheckpoints) {
		c.client.AllowCheckpoints(pesit.CheckpointDisabled, 0)
	} else {
		c.client.AllowCheckpoints(
			utils.If(config.CheckpointSize != 0,
				config.CheckpointSize,
				uint(c.clientConf.CheckpointSize)),
			utils.If(config.CheckpointWindow != 0,
				config.CheckpointWindow,
				c.clientConf.CheckpointWindow),
		)

		// configure restarts
		c.client.AllowRestart(!utils.If(config.DisableRestart.Valid,
			config.DisableRestart.Value, c.clientConf.DisableRestart))
	}

	if config.UseNSDU.Valid && config.UseNSDU.Value {
		c.client.SetNSDUUsage(true)
	}

	if config.DisablePreConnection {
		c.client.SetPreConnectionUsage(false)
	} else {
		c.client.SetPreConnectionUsage(true)

		for _, cred := range c.pip.TransCtx.RemoteAccountCreds {
			if cred.Type == PreConnectionAuth {
				c.client.SetPreConnectLogin(cred.Value)
				c.client.SetPreConnectPassword(cred.Value2)

				break
			}
		}
	}

	return setFreetext(c.pip, clientConnFreetextKey, c.client)
}

func (c *clientTransfer) Request() *pipeline.Error { return nil }

func (c *clientTransfer) request() *pipeline.Error {
	var fileInfo fs.FileInfo

	if c.pip.TransCtx.Rule.IsSend {
		var statErr error
		if fileInfo, statErr = fs.Stat(c.pip.TransCtx.Transfer.LocalPath); statErr != nil {
			return pipeline.FileErrToTransferErr(statErr)
		}
	}

	// parse the partner's proto config
	var partConf PartnerConfigTLS
	if err := utils.JSONConvert(c.pip.TransCtx.RemoteAgent.ProtoConfig, &partConf); err != nil {
		c.pip.Logger.Errorf("Failed to parse the pesit partner's proto config: %v", err)

		return pipeline.NewErrorWith(err, types.TeInternal, "failed to parse the pesit partner's proto config")
	}

	if partConf.ExpectsAck {
		c.pip.TransCtx.Transfer.TransferInfo[ackExpectedKey] = true

		if partConf.AckTimeout != "" {
			c.pip.TransCtx.Transfer.TransferInfo[ackTimeout] = partConf.AckTimeout
		}
	}

	// connect to partner
	realAddr := c.pip.DB.Config.Overrides.GetRealAddress(c.pip.TransCtx.RemoteAgent.Address.Host,
		utils.FormatUint(c.pip.TransCtx.RemoteAgent.Address.Port))

	conn, connErr := c.dialer.Dial("tcp", realAddr)
	if connErr != nil {
		c.pip.Logger.Errorf("Failed to connect to partner: %v", connErr)

		return pipeline.NewErrorWith(connErr, types.TeConnection, "failed to connect to partner")
	}

	if err := c.sendRequest(fileInfo, &partConf, conn); err != nil {
		if closeErr := conn.Close(); closeErr != nil && !errors.Is(err, net.ErrClosed) {
			c.pip.Logger.Warningf("Failed to close connection: %v", closeErr)
		}

		return err
	}

	return nil
}

//nolint:funlen,gocognit,gocyclo,cyclop //no easy way to split the function for now
func (c *clientTransfer) sendRequest(fileInfo fs.FileInfo, partConf *PartnerConfigTLS,
	conn net.Conn,
) (pipErr *pipeline.Error) {
	isStandardMode := partConf.CompatibilityMode == CompatibilityModeStandard

	serverLogin := c.pip.TransCtx.RemoteAgent.Name
	if partConf.Login != "" {
		serverLogin = partConf.Login
	}

	c.client = pesit.NewClient(c.pip.TransCtx.RemoteAccount.Login,
		getPassword(c.pip.TransCtx.RemoteAccountCreds), serverLogin)
	c.client.Logger = c.pip.Logger.AsStdLogger(log.LevelDebug)
	c.client.NetworkTrace = c.pip.Logger.AsStdLogger(log.LevelTrace)

	if err := c.configureClient(&partConf.PartnerConfig); err != nil {
		return err
	}

	if c.isTLS {
		tlsConfig, tlsErr := protoutils.GetClientTLSConfig(c.pip.TransCtx, c.pip.Logger)
		if tlsErr != nil {
			return pipeline.NewErrorWith(tlsErr, types.TeInternal, "failed to make TLS config")
		}

		conn = tls.Client(conn, tlsConfig)
	}

	if err := c.client.Connect(conn); err != nil {
		c.pip.Logger.Errorf("Failed to open PeSIT connection: %v", err)

		return pipeline.NewErrorWith(err, types.TeConnection, "failed to connect to partner")
	}

	defer func() {
		if pipErr != nil {
			c.client.Abort(pipErr)
		}
	}()

	if err := c.authenticateServer(); err != nil {
		return err
	}

	setTransInfo(c.pip, serverConnFreetextKey, c.client.ServerFreeText())

	// initialize transfer
	method := pesit.MethodRecv

	if c.pip.TransCtx.Rule.IsSend {
		c.client.SetAccessType(pesit.AccessWrite)
		method = pesit.MethodSend
	} else {
		c.client.SetAccessType(pesit.AccessRead)
	}

	c.pTrans = pesit.NewTransfer(method, c.pip.TransCtx.Transfer.RemotePath)

	// configure recovery if transfer is resumed
	if prog := c.pip.TransCtx.Transfer.Progress; prog != 0 ||
		c.pip.TransCtx.Transfer.Step > types.StepData {
		if !c.client.HasRestart() {
			return pipeline.NewError(types.TeForbidden,
				"cannot resume transfer, server does not allow restarts")
		}

		// The restart point counts the bytes sent, which a delimited text file
		// does not map to a file offset: the transfer has to start over.
		if separator, sepErr := getArticlesSeparator(c.pip); sepErr != nil {
			return sepErr
		} else if separator != nil && c.pip.TransCtx.Rule.IsSend {
			c.pip.TransCtx.Transfer.Progress = 0
			prog = 0
		}

		c.pTrans.SetRecovered(true)

		if c.pip.TransCtx.Rule.IsSend && c.client.HasCheckpoints() {
			checkpointNb := prog / int64(c.client.CheckpointSize())
			c.pTrans.SetRecoveryPoint(uint32(checkpointNb))
		}
	}

	c.pTrans.SetTransferID(c.pesitID)
	c.pTrans.SetMessageSize(partConf.MaxMessageSize)

	if c.pip.TransCtx.Rule.IsSend {
		articleSize, sizeErr := getSendArticlesSize(c.pip, c.sendFile)
		if sizeErr != nil {
			return sizeErr
		}

		c.pTrans.SetArticleFormat(getArticlesFormat(c.pip))
		c.pTrans.SetArticleSize(articleSize)
	}

	c.pTrans.StopReceived = stopReceived(c.pip)
	c.pTrans.ConnectionAborted = connectionAborted(c.pip)
	c.pTrans.RestartReceived = restartReceived(c.pip, c.pTrans)
	c.pTrans.CheckpointRequestReceived = checkpointRequestReceived(c.pip)

	if err := setFreetext(c.pip, clientTransFreetextKey, c.pTrans); err != nil {
		return err
	}

	if err := setBankID(c.pip, c.pTrans); err != nil {
		return err
	}

	if err := setCustomerID(c.pip, c.pTrans); err != nil {
		return err
	}

	if !isStandardMode {
		c.pTrans.SetFilenamePI12(c.pip.TransCtx.Rule.Name)

		if !partConf.NoPI37 {
			c.pTrans.SetFileLabelPI37(c.pip.TransCtx.Transfer.RemotePath)
		}
	}

	if c.pip.TransCtx.Rule.IsSend {
		c.pTrans.SetCreationDate(fileInfo.ModTime())
		c.pTrans.SetReservationSpace(makeReservationSpaceKB(fileInfo), pesit.UnitKB)

		if err := setFileType(c.pip, c.pTrans); err != nil {
			return err
		}

		if err := setFileOrganization(c.pip, c.pTrans); err != nil {
			return err
		}

		if err := setFileEncoding(c.pip, c.pTrans); err != nil {
			return err
		}
	}

	// request transfer
	if err := c.client.SelectFile(c.pTrans); err != nil {
		c.pip.Logger.Errorf("Failed to make transfer request: %v", err)

		return toPipErr(types.TeForbidden, "failed to make transfer request", err)
	}

	if !c.pip.TransCtx.Rule.IsSend {
		c.pip.TransCtx.Transfer.RemoteTransferID = utils.FormatUint(c.pTrans.TransferID())
		c.pip.TransCtx.Transfer.Filesize = model.UnknownSize

		setTransInfo(c.pip, fileEncodingKey, c.pTrans.DataCoding().String())
		setTransInfo(c.pip, fileTypeKey, c.pTrans.FileType())
		setTransInfo(c.pip, organizationKey, c.pTrans.FileOrganization().String())

		// The answer to a retrieval (ACK(SELECT)) carries the file identifiers,
		// the space to reserve and the dates; not the priority nor the key. A
		// server that echoes the identifiers of the connection in PGI 9 says
		// nothing new: only different ones are kept.
		keepAnnounced(c.pip, &announced{
			tz:            getTZ(c.pip),
			callerID:      unlessSame(c.pTrans.ClientLogin(), c.client.ClientLogin()),
			serverID:      unlessSame(c.pTrans.ServerLogin(), c.client.ServerLogin()),
			reservedSpace: c.pTrans.ReservationSpaceMaxSize(),
			reservedUnit:  c.pTrans.ReservationSpaceUnit(),
			creation:      c.pTrans.CreationDate(),
			lastAccess:    c.pTrans.LastAccess(),
		})

		addArticleFormat(c.pip, c.pTrans)
	}

	setTransInfo(c.pip, serverTransFreetextKey, c.pTrans.ServerFreeText())

	return nil
}

func (c *clientTransfer) authenticateServer() *pipeline.Error {
	if c.client.NewServerPassword() != "" {
		c.pip.Logger.Error("Server is not allowed to change its password")
		c.SendError(types.TeForbidden, "changing password is not allowed")

		return pipeline.NewError(types.TeForbidden, "changing password is not allowed")
	}

	var servPwd model.Credential
	if err := c.pip.DB.Get(&servPwd, "remote_agent_id=? AND type=?",
		c.pip.TransCtx.RemoteAgent.ID, auth.Password).Run(); err == nil {
		if !utils.IsHashOf(servPwd.Value, c.client.ServerPassword()) {
			c.pip.Logger.Error("Server authentication failed: bad password")
			c.SendError(types.TeBadAuthentication, "server authentication failed")

			return pipeline.NewError(types.TeBadAuthentication, "server authentication failed: bad password")
		}
	} else if !database.IsNotFound(err) {
		c.pip.Logger.Errorf("Failed to retrieve partner password: %v", err)
		c.SendError(types.TeInternal, "database error")

		return pipeline.NewErrorWith(err, types.TeInternal, "failed to retrieve partner password")
	}

	return nil
}

func (c *clientTransfer) Send(fullFile protocol.SendFile) *pipeline.Error {
	c.sendFile = fullFile

	if err := c.request(); err != nil {
		return err
	}

	sendFailed := func(err error) *pipeline.Error {
		c.pip.Logger.Errorf("Failed to send data: %v", err)

		pErr := toPesitErr(pesit.CodeOtherTransferError, err)
		if hErr := c.halt(pesit.StopError, pErr); hErr != nil {
			c.pip.Logger.Warningf("Failed to send error to partner: %v", hErr)
		}

		return toPipErr(types.TeDataTransfer, "failed to send data", err)
	}

	copyArticle := func(article io.Writer, file io.Reader) *pipeline.Error {
		if _, err := io.Copy(article, file); err != nil {
			return sendFailed(err)
		}

		return nil
	}

	return c.dataTransfer(func() *pipeline.Error {
		format := getArticlesFormat(c.pip)
		artLengths, isMArt, artErr := isMultiArticles(c.pip)
		if artErr != nil {
			return sendFailed(artErr)
		}

		separator, sepErr := getArticlesSeparator(c.pip)
		if sepErr != nil {
			return sepErr
		}

		// A delimited text file: one article per record, bounded by the
		// article size announced with the request.
		if format == pesit.FormatVariable && separator != nil {
			if err := sendDelimitedArticles(c.pTrans, fullFile, separator,
				int(c.pTrans.ArticleSize())); err != nil {
				return sendFailed(err)
			}

			return nil
		}

		if format == pesit.FormatFixed || !isMArt {
			return copyArticle(c.pTrans, fullFile)
		}

		c.pTrans.SetManualArticleHandling(true)

		for length := range artLengths.All() {
			article, aErr := c.pTrans.StartNextSendArticle()
			if aErr != nil {
				c.pip.Logger.Errorf("Failed to start next article: %v", aErr)

				return toPipErr(types.TeDataTransfer, "failed to start next article", aErr)
			}

			file := io.LimitReader(fullFile, int64(length))

			if err := copyArticle(article, file); err != nil {
				return err
			}
		}

		return nil
	}, fullFile)
}

func (c *clientTransfer) Receive(file protocol.ReceiveFile) *pipeline.Error {
	if err := c.request(); err != nil {
		return err
	}

	return c.dataTransfer(func() *pipeline.Error {
		lengths := newArticleLengths()
		c.pip.TransCtx.Transfer.TransferInfo[articlesLengthsKey] = lengths

		for {
			article, aErr := c.pTrans.GetNextRecvArticle()
			if errors.Is(aErr, pesit.ErrNoMoreArticle) {
				return nil
			} else if aErr != nil {
				c.pip.Logger.Errorf("Failed to retrieve next article: %v", aErr)

				return toPipErr(types.TeDataTransfer, "failed to retrieve next article", aErr)
			}

			start := c.pip.TransCtx.Transfer.Progress

			if _, err := io.Copy(file, article); err != nil {
				c.pip.Logger.Errorf("Failed to retrieve data: %v", err)

				pErr := toPesitErr(pesit.CodeOtherTransferError, err)
				if hErr := c.halt(pesit.StopError, pErr); hErr != nil {
					c.pip.Logger.Warningf("Failed to send error to partner: %v", hErr)
				}

				return toPipErr(types.TeDataTransfer, "failed to retrieve data", err)
			}

			end := c.pip.TransCtx.Transfer.Progress
			lengths.Add(uint16(end - start))
		}
	}, file)
}

func (c *clientTransfer) dataTransfer(doTransfer func() *pipeline.Error,
	file io.Seeker,
) (pipErr *pipeline.Error) {
	defer func() {
		if pipErr != nil {
			c.pip.Logger.Warningf("failed to close connection: %v", pipErr)
			c.client.Abort(transErrToPesitErr(pipErr))
		}
	}()

	if err := c.pTrans.OpenFile(); err != nil {
		c.pip.Logger.Errorf("Failed to open transfer file: %v", err)

		return toPipErr(types.TeInternal, "failed to open transfer file", err)
	}

	if err := c.pTrans.StartDataTransfer(); err != nil {
		c.pip.Logger.Errorf("Failed to start data transfer: %v", err)

		return toPipErr(types.TeInternal, "failed to start data transfer", err)
	}

	if c.pTrans.IsRecovered() {
		ckptSize := int64(c.pTrans.CheckpointSize())
		ckptNumber := int64(c.pTrans.RecoveryPoint())
		offset := ckptSize * ckptNumber

		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			c.pip.Logger.Errorf("Failed to seek to offset: %v", err)

			return toPipErr(types.TeInternal, "failed to seek to offset", err)
		}
	}

	if err := doTransfer(); err != nil {
		return err
	}

	if err := c.pTrans.EndDataTransfer(); err != nil {
		c.pip.Logger.Errorf("Failed to end data transfer: %v", err)

		return toPipErr(types.TeInternal, "failed to end data transfer", err)
	}

	if err := c.pTrans.CloseFile(nil); err != nil {
		c.pip.Logger.Errorf("Failed to close transfer file: %v", err)

		return toPipErr(types.TeInternal, "failed to close transfer file", err)
	}

	if err := c.pTrans.DeselectFile(nil); err != nil {
		c.pip.Logger.Errorf("Failed to end transfer: %v", err)

		return toPipErr(types.TeFinalization, "failed to end transfer", err)
	}

	c.pTrans = nil

	if err := c.client.Close(nil); err != nil {
		c.pip.Logger.Warningf("failed to close connection: %v", err)
		c.client.Abort(err)

		return toPipErr(types.TeConnection, "failed to close connection", err)
	}

	c.client = nil

	return nil
}

func (c *clientTransfer) EndTransfer() *pipeline.Error {
	return nil
}

func (c *clientTransfer) SendError(code types.TransferErrorCode, details string) {
	pErr := transErrToPesitErr(pipeline.NewError(code, details))

	if err := c.halt(pesit.StopError, pErr); err != nil {
		c.pip.Logger.Warning(err.Details())
	}
}

var (
	errClientPause  = pesit.NewDiagnostic(pesit.CodeTryLater, "transfer was paused by user")
	errClientCancel = pesit.NewDiagnostic(pesit.CodeVolontaryTermination, "transfer was canceled by user")
)

func (c *clientTransfer) Pause() *pipeline.Error {
	if err := c.halt(pesit.StopError, errClientPause); err != nil {
		c.pip.Logger.Error(err.Details())

		return nil
	}

	return nil
}

func (c *clientTransfer) Cancel() *pipeline.Error {
	if err := c.halt(pesit.StopCancel, errClientCancel); err != nil {
		c.pip.Logger.Errorf("Failed to halt transfer: %v", err)

		return nil
	}

	return nil
}

func (c *clientTransfer) halt(cause pesit.StopCause, pErr pesit.Diagnostic) *pipeline.Error {
	defer func() {
		if c.client != nil {
			if cErr := c.client.Close(pErr); cErr != nil {
				c.pip.Logger.Warningf("failed to close connection: %v", cErr)
				c.client.Abort(cErr)
			}
		}
	}()

	var retErr *pipeline.Error

	//nolint:nestif // no easy way to reduce complexity here
	if c.pTrans != nil {
		if err := c.pTrans.Stop(cause, pErr); err != nil {
			var diag pesit.Diagnostic
			if !errors.As(err, &diag) || diag.GetCode() != pesit.CodeVolontaryTermination {
				retErr = toPipErr(types.TeUnknownRemote, "failed to send error to partner", err)
			}
		}

		if c.pTrans.IsFileOpened() {
			if err := c.pTrans.CloseFile(pErr); err != nil {
				retErr = toPipErr(types.TeUnknownRemote, "failed to close transfer file", err)
			}
		}

		if err := c.pTrans.DeselectFile(pErr); err != nil {
			retErr = toPipErr(types.TeUnknownRemote, "failed to deselect transfer file", err)
		}
	}

	return retErr
}
