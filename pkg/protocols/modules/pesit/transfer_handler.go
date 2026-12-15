package pesit

import (
	"context"
	"errors"
	"io"
	"path"
	"strconv"

	"code.waarp.fr/lib/pesit"

	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/fs"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/log"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
	"code.waarp.fr/apps/gateway/gateway/pkg/pipeline"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/protoutils"
	"code.waarp.fr/apps/gateway/gateway/pkg/snmp"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils"
)

type transferHandler struct {
	db      *database.DB
	logger  *log.Logger
	agent   *model.LocalAgent
	account *model.LocalAccount
	conf    *ServerConfig
	tracer  func() pipeline.Trace

	connFreetext string

	ctx    context.Context
	cancel context.CancelCauseFunc
	pip    *pipeline.Pipeline
	file   *pipeline.FileStream
}

func (t *transferHandler) getRuleByPrefix(filepath string, isSend bool) (*model.Rule, error) {
	dir := path.Dir(filepath)

	rule, err := protoutils.GetClosestRule(t.db, t.logger, t.account, dir, isSend)
	if err != nil {
		switch {
		case errors.Is(err, protoutils.ErrDatabase):
			return nil, pesit.NewDiagnostic(pesit.CodeInternalError, "database error")
		case errors.Is(err, protoutils.ErrRuleNotFound):
			return nil, pesit.NewDiagnostic(pesit.CodeParameterError, "no rule found for filepath")
		case errors.Is(err, protoutils.ErrPermissionDenied):
			return nil, pesit.NewDiagnostic(pesit.CodeUnauthorizedCaller, "transfer refused: permission denied")
		default:
			return nil, pesit.NewDiagnostic(pesit.CodeInternalError, "unexpected internal error")
		}
	}

	return rule, nil
}

func (t *transferHandler) getRuleByName(name string, isSend bool) (*model.Rule, error) {
	var rule model.Rule
	if err := t.db.Get(&rule, "name=? AND is_send=?", name, isSend).Run(); err != nil {
		if database.IsNotFound(err) {
			t.logger.Errorf("No %s rule named %q", utils.If(isSend, "send", "receive"), name)

			return nil, pesit.NewDiagnostic(pesit.CodeParameterError, "no rule found for filename")
		}

		t.logger.Errorf("Failed to retrieve rule: %v", err)

		return nil, pesit.NewDiagnostic(pesit.CodeInternalError, "database error")
	}

	return &rule, nil
}

//nolint:funlen //no easy way to split for now
func (t *transferHandler) SelectFile(req *pesit.ServerTransfer) error {
	// retrieve the rule and initialize the transfer
	var (
		isSend    bool
		operation string
	)

	filename := req.FilenamePI12()
	if t.conf.CompatibilityMode == CompatibilityModeNonStandard {
		filename = req.FileLabelPI37()
	}

	t.logger.Debugf("Request received for file %q by %q", filename, req.ClientLogin())

	if t.conf.MaxMessageSize < req.MessageSize() {
		req.SetMessageSize(t.conf.MaxMessageSize)
	}

	if !req.IsSend() {
		if req.TransferID() == 0 {
			t.logger.Warning("Missing client transfer ID")

			return pesit.NewDiagnostic(pesit.CodeParameterError, "missing client transfer ID")
		}
	}

	switch {
	case req.IsSend():
		operation = "Download"
		isSend = true
	case req.IsReceive():
		operation = "Upload"
		isSend = false
	default:
		t.logger.Warning("Unknown transfer method (should be either send or receive)")

		return pesit.NewDiagnostic(pesit.CodeMessageTypeRefused, "unknown transfer method")
	}

	var (
		rule             *model.Rule
		ruleErr          error
		remoteTransferID string
	)

	if t.conf.CompatibilityMode == CompatibilityModeNonStandard {
		rule, ruleErr = t.getRuleByName(req.FilenamePI12(), isSend)
	} else {
		rule, ruleErr = t.getRuleByPrefix(filename, isSend)
	}

	if ruleErr != nil {
		t.logger.Errorf("Failed to get the transfer rule: %v", ruleErr)
		return ruleErr
	}

	filepath := trimRequestPath(filename, rule)

	if req.TransferID() != 0 {
		remoteTransferID = utils.FormatUint(req.TransferID())
	}

	// initialize the pipeline
	t.logger.Infof("%s of file %q requested by %q using rule %q",
		operation, filename, req.ClientLogin(), rule.Name)

	t.ctx, t.cancel = context.WithCancelCause(context.Background())

	if err := t.initPipeline(req, remoteTransferID, filepath, rule); err != nil {
		t.logger.Warningf("Transfer request for file %q refused: %v", filename, err)

		return err
	}

	req.StopReceived = stopReceived(t.pip)
	req.ConnectionAborted = connectionAborted(t.pip)
	req.RestartReceived = restartReceived(t.pip, req)
	req.CheckpointRequestReceived = checkpointRequestReceived(t.pip)

	if req.TransferID() == 0 {
		pesitID, convErr := strconv.ParseUint(t.pip.TransCtx.Transfer.RemoteTransferID, 10, 32)
		if convErr != nil {
			t.pip.SetError(types.TeInternal, "failed to parse Pesit transfer ID")
			t.logger.Errorf("Failed to parse Pesit transfer ID: %v", convErr)

			return pesit.NewDiagnostic(pesit.CodeInternalError, "failed to parse Pesit transfer ID")
		}

		req.SetTransferID(uint32(pesitID))
	}

	if rule.IsSend {
		articleSize, sizeErr := getSendArticlesSize(t.pip, nil)
		if sizeErr != nil {
			t.pip.SetError(sizeErr.Code(), sizeErr.Details())

			return pesit.NewDiagnostic(pesit.CodeInternalError, sizeErr.Details())
		}

		req.SetArticleFormat(getArticlesFormat(t.pip))
		req.SetArticleSize(articleSize)
	} else {
		addArticleFormat(t.pip, req)
	}

	t.logger.Infof("Transfer request for file %q accepted", filename)

	return nil
}

func (t *transferHandler) mkTransfer(remoteID, filepath string, rule *model.Rule,
) (*model.Transfer, error) {
	if trans, err := pipeline.GetOldTransferByRemoteID(t.db, remoteID, t.account,
		rule); err == nil {
		return trans, nil
	} else if !database.IsNotFound(err) {
		return nil, transErrToPesitErr(err)
	}

	// CFT mode -> no filename, so we use the rule instead
	if filepath == "" {
		if rule.IsSend {
			if trans, err := pipeline.GetAvailableTransferByRule(t.db, remoteID, t.account, rule); err == nil {
				return trans, nil
			} else if !database.IsNotFound(err) {
				return nil, transErrToPesitErr(err)
			}

			return nil, pesit.NewDiagnostic(pesit.CodeFileNotExists, "no available transfer found")
		}

		filepath = generateDestFilename(remoteID, t.account, rule)
	}

	if trans, err := pipeline.GetAvailableTransferByFilename(t.db, filepath, remoteID,
		t.account, rule); err == nil {
		return trans, nil
	} else if !database.IsNotFound(err) {
		return nil, transErrToPesitErr(err)
	}

	return pipeline.MakeServerTransfer(remoteID, filepath, t.account, rule), nil
}

func (t *transferHandler) initPipeline(req *pesit.ServerTransfer,
	remoteID, filepath string, rule *model.Rule,
) error {
	trans, tErr := t.mkTransfer(remoteID, filepath, rule)
	if tErr != nil {
		t.logger.Errorf("Failed to check for existing transfers: %v", tErr)

		return tErr
	}

	pip, pipErr := pipeline.NewServerPipeline(t.db, t.logger, trans, t, snmp.GlobalService)
	if pipErr != nil {
		t.logger.Errorf("Failed to initialize pipeline: %v", pipErr)

		return transErrToPesitErr(pipErr)
	}

	pip.SetInterruptionHandlers(t.Pause, t.Interrupt, t.Cancel)
	t.pip = pip

	if t.tracer != nil {
		t.pip.Trace = t.tracer()
	}

	setTransInfo(t.pip, clientConnFreetextKey, t.connFreetext)
	setTransInfo(t.pip, clientTransFreetextKey, req.ClientFreeText())

	// Legacy profile: the free text (PI 99) is a structured header, and the
	// caller's free parameter travels apart, in PI 94. The parameter is what
	// rules expect as free text; the header stays available under its own key.
	if parm := req.LegacyParmPI94(); req.LegacyProfile() && parm != "" {
		setTransInfo(t.pip, clientTransFreetextRawKey, req.ClientFreeText())
		setTransInfo(t.pip, clientTransFreetextKey, parm)
	}

	setTransInfo(t.pip, customerIDKey, req.CustomerID())
	setTransInfo(t.pip, bankIDKey, req.BankID())

	// Read before the library fills a missing creation date with the current
	// time for its answer: only what the partner sent is kept.
	announcedVars := &announced{
		callerID:      req.FileCallerID(),
		serverID:      req.FileServerID(),
		priority:      req.Priority(),
		keyLength:     req.KeyLength(),
		keyOffset:     req.KeyOffset(),
		reservedSpace: req.ReservationSpaceMaxSize(),
		reservedUnit:  req.ReservationSpaceUnit(),
		creation:      req.CreationDate(),
		lastAccess:    req.LastAccess(),
	}
	defer func() {
		announcedVars.tz = getTZ(pip)
		keepAnnounced(pip, announcedVars)
	}()

	if pip.TransCtx.Rule.IsSend {
		if err := setFileType(t.pip, req); err != nil {
			return err
		}

		if err := setFileOrganization(t.pip, req); err != nil {
			return err
		}

		if err := setFileEncoding(t.pip, req); err != nil {
			return err
		}

		if err := setFreetext(pip, serverTransFreetextKey, req); err != nil {
			t.logger.Errorf("Failed to set server transfer freetext: %v", err)

			return transErrToPesitErr(err)
		}
	} else {
		setTransInfo(t.pip, fileEncodingKey, req.DataCoding().String())
		setTransInfo(t.pip, fileTypeKey, req.FileType())
		setTransInfo(t.pip, organizationKey, req.FileOrganization().String())
	}

	return utils.RunWithCtx(t.ctx, func() error {
		// execute the pre-tasks
		if err := t.pip.PreTasks(); err != nil {
			return transErrToPesitErr(err)
		}

		// set the attributes of the response
		if rule.IsSend {
			stat, statErr := fs.Stat(t.pip.TransCtx.Transfer.LocalPath)
			if statErr != nil {
				return toPesitErr(pesit.CodeInternalError, statErr)
			}

			req.SetReservationSpace(makeReservationSpaceKB(stat), pesit.UnitKB)
			req.SetCreationDate(stat.ModTime())
		}

		return nil
	})
}

//nolint:gocritic //can't change the function's signature, this is an interface method
func (t *transferHandler) OpenFile(*pesit.ServerTransfer) error {
	t.pip.Logger.Debug("Opening file")

	// TODO handle compression once implemented in the library
	if err := utils.RunWithCtx(t.ctx, func() error {
		stream, stErr := t.pip.StartData()
		if stErr != nil {
			return transErrToPesitErr(stErr)
		}

		t.file = stream

		return nil
	}); err != nil {
		t.pip.Logger.Debugf("File opening failed: %v", err)

		return err
	}

	t.pip.Logger.Debug("File opened successfully")

	return nil
}

func (t *transferHandler) StartDataTransfer(dtr *pesit.ServerTransfer) error {
	t.pip.Logger.Debug("Checking for recovery")

	if err := utils.RunWithCtx(t.ctx, func() error {
		// Synchronisation points are counted by both sides on the interval
		// negotiated with the peer (PI 7), which is not necessarily the
		// configured one.
		interval := int64(dtr.CheckpointSize())

		// A request that is not a restart, for a transfer already known
		// (an earlier attempt was interrupted): the peer sends the whole
		// file again, so the file must be written from its beginning.
		if !dtr.IsRecovered() {
			if t.pip.TransCtx.Transfer.Progress > 0 {
				if _, err := t.file.Seek(0, io.SeekStart); err != nil {
					return toPesitErr(pesit.CodeInternalError, err)
				}
			}

			return nil
		}

		// The restart point counts the bytes sent, which a delimited text file
		// does not map to a file offset: the transfer has to start over.
		if separator, sepErr := getArticlesSeparator(t.pip); sepErr != nil {
			return toPesitErr(pesit.CodeInternalError, sepErr)
		} else if separator != nil && t.pip.TransCtx.Rule.IsSend {
			return pesit.NewDiagnostic(pesit.CodeOtherTransferError,
				"cannot restart the transfer of a delimited text file, request it again from the start")
		}

		// If the server is the receiver, set the recovery point
		// If the server is the receiver, it chooses the recovery point:
		// the last point before what was received.
		if !t.pip.TransCtx.Rule.IsSend {
			dtr.SetRecoveryPoint(recoveryPoint(t.pip.TransCtx.Transfer.Progress, interval))
		}

		// Then change the file offset to the corresponding byte
		offset := recoveryOffset(dtr.RecoveryPoint(), interval)
		if _, err := t.file.Seek(offset, io.SeekStart); err != nil {
			return toPesitErr(pesit.CodeInternalError, err)
		}

		return nil
	}); err != nil {
		t.logger.Debugf("Recovery check failed: %v", err)

		return err
	}

	t.pip.Logger.Debug("Recovery check successful")

	return nil
}

// articleReceiver is the part of *pesit.ServerTransfer a reception reads from.
type articleReceiver interface {
	GetNextRecvArticle() (io.Reader, error)
}

func (t *transferHandler) receiveTransfer(trans articleReceiver) error {
	articlesLen := newArticleLengths()
	t.pip.TransCtx.Transfer.TransferInfo[articlesLengthsKey] = articlesLen

	for {
		article, aErr := trans.GetNextRecvArticle()
		if aErr != nil {
			// Without an article, the reception is over: a success diagnostic
			// (connection already released) is not an error.
			if errors.Is(aErr, pesit.ErrNoMoreArticle) || !t.handleError(aErr) {
				return nil
			}

			//nolint:wrapcheck //wrapping adds nothing here
			return aErr
		}

		start := t.pip.TransCtx.Transfer.Progress

		if _, err := io.Copy(t.file, article); err != nil {
			return toPesitErr(pesit.CodeInternalError, err)
		}

		end := t.pip.TransCtx.Transfer.Progress
		articlesLen.Add(uint16(end - start))
	}
}

func (t *transferHandler) sendTransfer(trans *pesit.ServerTransfer) error {
	format := getArticlesFormat(t.pip)
	lengths, isMArticles, artErr := isMultiArticles(t.pip)
	if artErr != nil {
		return toPesitErr(pesit.CodeInternalError, artErr)
	}

	separator, sepErr := getArticlesSeparator(t.pip)
	if sepErr != nil {
		return toPesitErr(pesit.CodeInternalError, sepErr)
	}

	// A delimited text file: one article per record, bounded by the
	// article size announced when the file was selected.
	if format == pesit.FormatVariable && separator != nil {
		if err := sendDelimitedArticles(trans, t.file, separator, int(trans.ArticleSize())); err != nil {
			return toPesitErr(pesit.CodeOtherTransferError, err)
		}

		return nil
	}

	size := getArticlesSize(lengths)
	trans.SetArticleFormat(format)
	trans.SetArticleSize(size)

	if format == pesit.FormatVariable && isMArticles {
		return t.multiSend(trans, t.file, lengths)
	}

	if _, err := io.Copy(trans, t.file); err != nil {
		return toPesitErr(pesit.CodeInternalError, err)
	}

	return nil
}

func (t *transferHandler) multiSend(trans articleSender, file io.Reader, lengths *articleLengths) error {
	trans.SetManualArticleHandling(true)

	for length := range lengths.All() {
		article, aErr := trans.StartNextSendArticle()
		if aErr != nil {
			// Without an article, the emission is over: a success diagnostic
			// (a partner cancel with diagnostic 0) is not an error.
			if !t.handleError(aErr) {
				return nil
			}

			return aErr //nolint:wrapcheck //wrapping adds nothing here
		}

		content := io.LimitReader(file, int64(length))

		if _, err := io.Copy(article, content); err != nil {
			return toPesitErr(pesit.CodeInternalError, err)
		}
	}

	return nil
}

func (t *transferHandler) DataTransfer(trans *pesit.ServerTransfer) error {
	t.pip.Logger.Debug("Data transfer started")

	// The exchange runs on a copy of the handler state: RunWithCtx may return
	// before it ends (when the context is done), and DeselectFile then resets
	// the handler for the next transfer on the connection.
	data := *t

	if err := utils.RunWithCtx(t.ctx, func() error {
		if data.pip.TransCtx.Rule.IsSend {
			return data.sendTransfer(trans)
		}

		return data.receiveTransfer(trans)
	}); err != nil {
		data.logger.Debugf("Data transfer failed: %v", err)

		var stopErr error

		switch {
		case errors.Is(err, errServerPause):
			stopErr = trans.Stop(pesit.StopSuspend, err)
		case errors.Is(err, errServerCanceled):
			stopErr = trans.Stop(pesit.StopCancel, err)
		default:
			stopErr = trans.Stop(pesit.StopError, err)
		}

		if stopErr != nil {
			data.logger.Errorf("Failed to stop transfer: %v", stopErr)
		}

		return err
	}

	data.logger.Debug("Data transfer completed")

	return nil
}

func (t *transferHandler) EndTransfer(_ *pesit.ServerTransfer, err error) error {
	if err != nil && t.handleError(err) {
		return nil
	}

	t.pip.Logger.Debug("Data transfer finished")

	return nil
}

func (t *transferHandler) CloseFile(pErr error) error {
	t.pip.Logger.Debug("Closing file")

	if pErr != nil && t.handleError(pErr) {
		return nil
	}

	if err := utils.RunWithCtx(t.ctx, func() error {
		if err := t.pip.EndData(); err != nil {
			return transErrToPesitErr(err)
		}

		return nil
	}); err != nil {
		t.pip.Logger.Debugf("File closing failed: %v", err)

		return err
	}

	t.pip.Logger.Debug("File closed successfully")

	return nil
}

func (t *transferHandler) DeselectFile(pErr error) error {
	t.pip.Logger.Debug("Finalizing transfer")

	// Reset transfer-specific state so the handler is ready for another
	// transfer cycle on the same connection (multi-file support).
	defer func() {
		t.pip.SetInterruptionHandlers(nil, nil, nil)
		t.pip = nil
		t.file = nil
		t.ctx = nil
		t.cancel = nil
	}()

	if pErr != nil && t.handleError(pErr) {
		return nil
	}

	go func(pip *pipeline.Pipeline) {
		if err := pip.PostTasks(); err != nil {
			pip.Logger.Errorf("Transfer post-tasks failed: %v", err)

			return
		}

		if err := pip.EndTransfer(); err != nil {
			pip.Logger.Errorf("Transfer finalization failed: %v", err)

			return
		}

		pip.Logger.Debug("Transfer finalization successful")
	}(t.pip)

	return nil
}

var (
	errServerPause     = pesit.NewDiagnostic(pesit.CodeVolontaryTermination, "transfer paused by user")
	errServerCanceled  = pesit.NewDiagnostic(pesit.CodeVolontaryTermination, "transfer canceled by user")
	errServerInterrupt = pesit.NewDiagnostic(pesit.CodeUserServiceTermination, "service is shutting down")
)

func (t *transferHandler) stop(signal error) error {
	t.cancel(signal)

	return nil
}

func (t *transferHandler) Pause(context.Context) error {
	return t.stop(errServerPause)
}

func (t *transferHandler) Interrupt(context.Context) error {
	return t.stop(errServerInterrupt)
}

func (t *transferHandler) Cancel(context.Context) error {
	return t.stop(errServerCanceled)
}

func (t *transferHandler) handleError(err error) bool {
	// The transfer may already have been reset by DeselectFile (for instance
	// when a late error comes from the data exchange): there is nothing left
	// to update, and the error must not stop the server.
	if t.pip == nil {
		t.logger.Warningf("Error after the end of the transfer: %v", err)

		return false
	}

	var pesitErr pesit.Diagnostic
	if !errors.As(err, &pesitErr) {
		t.pip.Logger.Errorf("Unexpected error: %v", err)
		t.pip.SetError(types.TeUnknown, err.Error())

		return true
	}

	switch pesitErr.GetCode() {
	case pesit.CodeSuccess:
		return false
	case pesit.CodeVolontaryTermination:
		t.pip.Logger.Info("Transfer canceled by remote client")

		if cErr := t.pip.Cancel(t.ctx); cErr != nil {
			t.pip.Logger.Errorf("Failed to cancel transfer: %v", cErr)
		}
	case pesit.CodeTryLater:
		t.pip.Logger.Info("Transfer paused by remote client")

		if pErr := t.pip.Pause(t.ctx); pErr != nil {
			t.pip.Logger.Errorf("Failed to pause transfer: %v", pErr)
		}
	default:
		t.pip.Logger.Errorf("Error on remote client: %v", pesitErr)
		pipErr := pesitErrToPipErr("error on remote client", pesitErr)
		t.pip.SetError(pipErr.Code(), pipErr.Details())
	}

	return true
}

// recoveryPoint returns the last synchronisation point reached before
// progress bytes, for the interval (in bytes) negotiated with the peer. Without
// checkpoints, a transfer can only start over.
func recoveryPoint(progress, interval int64) uint32 {
	if interval <= 0 || progress <= 0 {
		return 0
	}

	return uint32(progress / interval) //nolint:gosec // bounded by the file size
}

// recoveryOffset returns the byte offset of a synchronisation point, for the
// interval (in bytes) negotiated with the peer.
func recoveryOffset(point uint32, interval int64) int64 {
	if interval <= 0 {
		return 0
	}

	return int64(point) * interval
}
