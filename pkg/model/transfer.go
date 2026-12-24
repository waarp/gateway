package model

import (
	"database/sql"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"time"

	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/fs"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/log"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils"
)

// UnknownSize defines the value given to Transfer.Filesize when the file size is
// unknown.
const UnknownSize int64 = -1

// Transfer represents one record of the 'transfers' table.
type Transfer struct {
	Identifier
	Owner                string                  `gorm:"column:owner"`
	RemoteTransferID     string                  `gorm:"column:remote_transfer_id"`
	RuleID               int64                   `gorm:"column:rule_id"`
	ClientID             sql.NullInt64           `gorm:"column:client_id"`
	LocalAccountID       sql.NullInt64           `gorm:"column:local_account_id"`
	RemoteAccountID      sql.NullInt64           `gorm:"column:remote_account_id"`
	SrcFilename          string                  `gorm:"column:src_filename"`
	DestFilename         string                  `gorm:"column:dest_filename"`
	LocalPath            string                  `gorm:"column:local_path"`
	RemotePath           string                  `gorm:"column:remote_path"`
	Filesize             int64                   `gorm:"column:filesize"`
	Start                time.Time               `gorm:"column:start;type:timestamp;serializer:timestamp"`
	Stop                 time.Time               `gorm:"column:stop;type:timestamp;serializer:timestamp"`
	Status               types.TransferStatus    `gorm:"column:status"`
	Step                 types.TransferStep      `gorm:"column:step"`
	Progress             int64                   `gorm:"column:progress"`
	TaskNumber           int8                    `gorm:"column:task_number"`
	ErrCode              types.TransferErrorCode `gorm:"column:error_code"`
	ErrDetails           string                  `gorm:"column:error_details"`
	RemainingTries       int8                    `gorm:"column:remaining_tries"`
	NextRetryDelay       int32                   `gorm:"column:next_retry_delay"`
	RetryIncrementFactor float32                 `gorm:"column:retry_increment_factor"`
	NextRetry            time.Time               `gorm:"column:next_retry;type:timestamp;serializer:timestamp"`
	Infos                TransferInfos           `gorm:"foreignKey:TransferID"`
	TransferInfo         map[string]any          `gorm:"-"`
}

func (*Transfer) TableName() string   { return TableTransfers }
func (*Transfer) Appellation() string { return NameTransfer }
func (t *Transfer) GetName() string   { return utils.FormatInt(t.ID) }

//nolint:goconst //best keep separate
func (*Transfer) Preloads() []string { return []string{"Infos"} }

func (t *Transfer) IsServer() bool { return t.LocalAccountID.Valid }

// For server transfers, we force the filepath to be relative for security reasons.
func (t *Transfer) confineServerFilename(rule *Rule) error {
	if rule.IsSend {
		localPath, pathErr := fs.Localize(t.SrcFilename)
		if pathErr != nil {
			return database.NewValidationError("the source file path is invalid")
		}

		if localPath == "." {
			return database.NewValidationError("the source file is missing")
		}

		t.SrcFilename = filepath.ToSlash(localPath)
		t.RemotePath, t.DestFilename = "", ""

		return nil
	}

	localPath, pathErr := fs.Localize(t.DestFilename)
	if pathErr != nil {
		return database.NewValidationError("the destination file path is invalid")
	}

	if localPath == "." {
		return database.NewValidationError("the destination file is missing")
	}

	t.DestFilename = filepath.ToSlash(localPath)
	t.RemotePath, t.SrcFilename = "", ""

	return nil
}

func (t *Transfer) checkMandatoryValues(rule *Rule, protocol string) error {
	if t.IsServer() {
		if err := t.confineServerFilename(rule); err != nil {
			return err
		}
	} else if t.SrcFilename == "" {
		return database.NewValidationError("the source file is missing")
	}

	if t.RemotePath != "" && t.LocalPath == "" {
		return database.NewValidationError("the local path is missing")
	}

	if t.Start.IsZero() {
		t.Start = time.Now()
	}

	if t.Status == "" {
		t.Status = types.StatusPlanned
	}

	if t.RemoteTransferID == "" {
		var err error
		if t.RemoteTransferID, err = generateRemoteID(protocol); err != nil {
			return fmt.Errorf("failed to generate remote transfer ID: %w", err)
		}
	}

	if t.TransferInfo == nil {
		t.TransferInfo = make(map[string]any)
	}

	if _, ok := t.TransferInfo[FollowID]; !ok {
		t.TransferInfo[FollowID] = generateFollowID()
	}

	if !types.ValidateStatusForTransfer(t.Status) {
		return database.NewValidationErrorf("%q is not a valid transfer status", t.Status)
	}

	if !t.Step.IsValid() {
		return database.NewValidationErrorf("%q is not a valid transfer step", t.Step)
	}

	if !t.ErrCode.IsValid() {
		return database.NewValidationErrorf("%q is not a valid transfer error code", t.ErrCode)
	}

	if t.LocalPath != "" {
		if err := fs.ValidPath(t.LocalPath); err != nil {
			return database.NewValidationErrorf("invalid local path: %v", err)
		}
	}

	t.RemotePath = filepath.ToSlash(t.RemotePath)

	if t.ID == 0 {
		t.NextRetry = t.Start
	}

	return nil
}

// BeforeWrite checks if the new `Transfer` entry is valid and can be
// inserted in the database.
//
//nolint:funlen,cyclop //no easy way to split the function
func (t *Transfer) BeforeWrite(db database.Access) error {
	if t.RuleID == 0 {
		return database.NewValidationError("the transfer's rule ID cannot be empty")
	}

	var rule Rule
	if err := db.Get(&rule, "id=?", t.RuleID).Run(); err != nil {
		if database.IsNotFound(err) {
			return database.NewValidationErrorf("the rule %d does not exist", t.RuleID)
		}

		return fmt.Errorf("failed to retrieve rule: %w", err)
	}

	var protocol, agentType, agent, account string

	switch {
	case t.LocalAccountID.Valid && t.RemoteAccountID.Valid:
		return database.NewValidationError("the transfer cannot have both a local and remote account ID")
	case t.RemoteAccountID.Valid:
		var acc RemoteAccount
		if err := db.Get(&acc, "id=?", t.RemoteAccountID.Int64).Eager().Run(); err != nil {
			if database.IsNotFound(err) {
				return database.NewValidationErrorf("the remote account %d does not exist",
					t.RemoteAccountID.Int64)
			}

			return fmt.Errorf("failed to retrieve remote account: %w", err)
		}

		if !t.ClientID.Valid {
			return database.NewValidationError("the transfer is missing a client ID")
		}

		var client Client
		if err := db.Get(&client, "id=?", t.ClientID.Int64).Run(); err != nil {
			if database.IsNotFound(err) {
				return database.NewValidationErrorf("the client %d does not exist",
					t.ClientID.Int64)
			}

			return fmt.Errorf("failed to retrieve client: %w", err)
		}

		if acc.RemoteAgent.Protocol != client.Protocol {
			return database.NewValidationErrorf(
				"the partner's protocol %q does not match the client's protocol %q",
				acc.RemoteAgent.Protocol, client.Protocol,
			)
		}

		t.setRetryParameters(&client)

		protocol = client.Protocol
		agent = acc.RemoteAgent.Name
		agentType = "partner"
		account = acc.Login
	case t.LocalAccountID.Valid:
		acc := LocalAccount{}
		if err := db.Get(&acc, "id=?", t.LocalAccountID.Int64).Eager().Run(); err != nil {
			if database.IsNotFound(err) {
				return database.NewValidationErrorf("the local account %d does not exist",
					t.LocalAccountID.Int64)
			}

			return fmt.Errorf("failed to retrieve local account: %w", err)
		}

		t.clearRetryParameters()

		protocol = acc.LocalAgent.Protocol
		agent = acc.LocalAgent.Name
		agentType = "server"
		account = acc.Login
	default:
		return database.NewValidationError("the transfer is missing an account ID")
	}

	// A new transfer only: the pipeline keeps writing a transfer under way.
	if t.ID == 0 && !RetryFactorFits(float64(t.RetryIncrementFactor)) {
		return database.NewValidationErrorf("the transfer's retry increment factor must be a finite number, not %v",
			t.RetryIncrementFactor)
	}

	if err := t.checkMandatoryValues(&rule, protocol); err != nil {
		return err
	}

	// Check for rule access
	if auth, err := IsRuleAuthorized(db, t); err != nil {
		return err
	} else if !auth {
		return database.NewValidationErrorf(
			"account %q of %s %q is not allowed to use %s rule %q",
			account, agentType, agent, rule.Direction(), rule.Name,
		)
	}

	return nil
}

func (t *Transfer) AfterInsert(db database.Access) error {
	t.Infos = make(TransferInfos, 0, len(t.TransferInfo))
	for k, v := range t.TransferInfo {
		t.Infos = append(t.Infos, TransferInfo{TransferID: t.NullableID(), Name: k, Value: v})
	}

	if err := database.InsertBatch[TransferInfo](db, t.Infos...); err != nil {
		return fmt.Errorf("failed to insert transfer info: %w", err)
	}

	return nil
}

//nolint:dupl //too complicated to factorize
func (t *Transfer) UpdateInfo(db database.Access) error {
	if len(t.Infos) == 0 {
		if err := db.Select(&t.Infos).Where("transfer_id=?", t.ID).Run(); err != nil {
			return fmt.Errorf("failed to retrieve transfer info: %w", err)
		}
	}

	oldInfo := t.Infos.AsMap()

	var deleted []any
	for oldKey := range oldInfo {
		if _, ok := t.TransferInfo[oldKey]; !ok {
			deleted = append(deleted, oldKey)
		}
	}

	var added TransferInfos
	for key, newVal := range t.TransferInfo {
		oldVal, existed := oldInfo[key]
		if existed {
			if reflect.DeepEqual(oldVal, newVal) {
				continue // value has not changed, skip it
			}

			// if value has changed, delete the old one
			deleted = append(deleted, key)
		}

		// if value has changed or did not exist before, add it
		added = append(added, TransferInfo{
			TransferID: t.NullableID(),
			Name:       key,
			Value:      newVal,
		})
	}

	// nothing to add or delete, return early
	if len(deleted) == 0 && len(added) == 0 {
		return nil
	}

	return db.Transaction(func(db *database.Session) error {
		// delete all changed or removed values
		if len(deleted) > 0 {
			if err := db.DeleteAll(TransferInfo{}).
				Where("transfer_id=?", t.GetID()).
				In("name", deleted...).
				Run(); err != nil {
				return fmt.Errorf("failed to delete transfer info: %w", err)
			}
		}

		// add new and changed values
		if len(added) > 0 {
			if err := database.InsertBatch[TransferInfo](db, added...); err != nil {
				return fmt.Errorf("failed to insert transfer info: %w", err)
			}
		}

		t.Infos = infoFromMap(t.TransferInfo)

		return nil
	})
}

func (t *Transfer) AfterRead(database.ReadAccess) error {
	t.TransferInfo = t.Infos.AsMap()

	return nil
}

func (t *Transfer) makeAgentInfo(db database.ReadAccess,
) (proto, client, agent, account string, err error) {
	if t.IsServer() {
		var locAcc LocalAccount
		if err = db.Get(&locAcc, "id=?", t.LocalAccountID.Int64).Run(); err != nil {
			return "", "", "", "", fmt.Errorf("failed to retrieve local account: %w", err)
		}

		var locAg LocalAgent
		if err = db.Get(&locAg, "id=?", locAcc.LocalAgentID).Run(); err != nil {
			return "", "", "", "", fmt.Errorf("failed to retrieve local agent: %w", err)
		}

		proto = locAg.Protocol
		agent = locAg.Name
		account = locAcc.Login

		return proto, "", agent, account, nil
	}

	var remAcc RemoteAccount
	if err = db.Get(&remAcc, "id=?", t.RemoteAccountID.Int64).Run(); err != nil {
		return "", "", "", "", fmt.Errorf("failed to retrieve remote account: %w", err)
	}

	var remAg RemoteAgent
	if err = db.Get(&remAg, "id=?", remAcc.RemoteAgentID).Run(); err != nil {
		return "", "", "", "", fmt.Errorf("failed to retrieve remote agent: %w", err)
	}

	var cli Client
	if err = db.Get(&cli, "id=?", t.ClientID).Run(); err != nil {
		return "", "", "", "", fmt.Errorf("failed to retrieve client: %w", err)
	}

	proto = cli.Protocol
	client = cli.Name
	agent = remAg.Name
	account = remAcc.Login

	return proto, client, agent, account, nil
}

// MakeHistoryEntry converts the `Transfer` entry into an equivalent `HistoryEntry`
// entry with the given time as the end date.
func (t *Transfer) MakeHistoryEntry(db database.ReadAccess, stop time.Time) (*HistoryEntry, error) {
	var rule Rule
	if err := db.Get(&rule, "id=?", t.RuleID).Run(); err != nil {
		return nil, fmt.Errorf("failed to retrieve rule name: %w", err)
	}

	protocol, clientName, agentName, accountLogin, err := t.makeAgentInfo(db)
	if err != nil {
		return nil, err
	}

	if !types.ValidateStatusForHistory(t.Status) {
		return nil, database.NewValidationErrorf(
			"a transfer cannot be recorded in history with status %q",
			t.Status,
		)
	}

	if !t.Stop.IsZero() {
		stop = t.Stop
	}

	hist := HistoryEntry{
		Identifier:       t.Identifier,
		Owner:            t.Owner,
		RemoteTransferID: t.RemoteTransferID,
		IsServer:         t.IsServer(),
		IsSend:           rule.IsSend,
		Account:          accountLogin,
		Agent:            agentName,
		Client:           clientName,
		Protocol:         protocol,
		SrcFilename:      t.SrcFilename,
		DestFilename:     t.DestFilename,
		LocalPath:        t.LocalPath,
		RemotePath:       t.RemotePath,
		Filesize:         t.Filesize,
		Rule:             rule.Name,
		Start:            t.Start,
		Stop:             stop,
		Status:           t.Status,
		ErrCode:          t.ErrCode,
		ErrDetails:       t.ErrDetails,
		Step:             t.Step,
		Progress:         t.Progress,
		TaskNumber:       t.TaskNumber,
		TransferInfo:     t.TransferInfo,
	}

	return &hist, nil
}

func (t *Transfer) CopyToHistory(db database.Access, logger *log.Logger, end time.Time) error {
	hist, hErr := t.MakeHistoryEntry(db, end)
	if hErr != nil {
		logger.Errorf("Failed to convert transfer to history: %v", hErr)

		return hErr
	}

	if err := db.Insert(hist).Run(); err != nil {
		logger.Errorf("Failed to create new history entry: %v", err)

		return fmt.Errorf("failed to create new history entry: %w", err)
	}

	return nil
}

// MoveToHistory removes the transfer entry from the database, converts it into a
// history entry, and inserts the new history entry in the database.
// If any of these steps fails, the changes are reverted and an error is returned.
func (t *Transfer) MoveToHistory(db database.Access, logger *log.Logger, end time.Time) error {
	if err := db.Transaction(func(ses *database.Session) error {
		if err := t.CopyToHistory(ses, logger, end); err != nil {
			return err
		}

		if err := ses.Delete(t).Run(); err != nil {
			logger.Errorf("Failed to delete transfer for archival: %v", err)

			return fmt.Errorf("failed to delete transfer for archival: %w", err)
		}

		return nil
	}); err != nil {
		return fmt.Errorf("failed to move transfer to history: %w", err)
	}

	return nil
}

func (t *Transfer) setRetryParameters(client *Client) {
	if t.ID == 0 {
		if t.RemainingTries == 0 {
			t.RemainingTries = client.NbOfAttempts
		}

		if t.NextRetryDelay == 0 {
			t.NextRetryDelay = client.FirstRetryDelay
		}

		if t.RetryIncrementFactor == 0 {
			t.RetryIncrementFactor = client.RetryIncrementFactor
		}
	}

	t.NextRetryDelay = FirstRetryDelay(t.RemainingTries, t.NextRetryDelay)

	if t.NextRetryDelay != 0 && t.RetryIncrementFactor == 0 {
		t.RetryIncrementFactor = 1.0
	}

	if t.Status == types.StatusPlanned && t.NextRetry.IsZero() {
		t.NextRetry = t.Start
	}
}

func (t *Transfer) clearRetryParameters() {
	t.RemainingTries = 0
	t.NextRetryDelay = 0
	t.RetryIncrementFactor = 0
}

func GetTransferFromParentID(db database.ReadAccess, parent *Transfer) (*Transfer, error) {
	id := utils.FormatInt(parent.ID)
	rank := utils.FormatInt(parent.TaskNumber)

	var transfer Transfer
	if err := db.Get(&transfer,
		"id=(SELECT transfer_id FROM transfer_info WHERE name=? AND value=? AND "+
			"transfer_id IN (SELECT transfer_id FROM transfer_info WHERE name=? AND value=?))",
		SyncTransferID, id, SyncTransferRank, rank).
		Run(); err != nil {
		return nil, fmt.Errorf("failed to retrieve transfer: %w", err)
	}

	return &transfer, nil
}

func (t *Transfer) CheckResumable() error {
	if t.IsServer() {
		return ErrResumeServer
	}

	switch t.Status {
	case types.StatusPaused, types.StatusInterrupted, types.StatusError:
	default:
		return ErrResumeRunning
	}

	if parentID := t.TransferInfo[SyncTransferID]; parentID != nil {
		return &ResumeSyncError{ID: t.ID, ParentID: parentID}
	}

	return nil
}

// Resume plans the transfer again where it stopped (see CheckResumable): its
// next attempt is at when.
func (t *Transfer) Resume(db database.Access, when time.Time) error {
	if err := t.CheckResumable(); err != nil {
		return err
	}

	t.setResumed(when)

	if err := db.Update(t).Run(); err != nil {
		return fmt.Errorf("failed to update transfer: %w", err)
	}

	return nil
}

// setResumed puts the transfer in the state of one that resumes: planned
// again, its error cleared, its next attempt at when, its end forgotten. The
// columns written are resumedCols.
func (t *Transfer) setResumed(when time.Time) {
	t.Status = types.StatusPlanned
	t.ErrCode = types.TeOk
	t.ErrDetails = ""
	t.NextRetry = when
	t.Stop = time.Time{}
}

// resumedCols are the columns setResumed writes.
func resumedCols() []string {
	return []string{"status", "error_code", "error_details", "next_retry", "stop"}
}

// ResumeTransfers plans the given transfers again at once, in one statement,
// as Resume does each of them: the caller has checked them (CheckResumable)
// and gives a transaction when the resumption of the set must hold or fall as
// one. Nothing is written without an identifier.
func ResumeTransfers(db database.Access, ids []int64, when time.Time) error {
	if len(ids) == 0 {
		return nil
	}

	resumed := &Transfer{}
	resumed.setResumed(when)

	if err := db.UpdateAll(resumed).Cols(resumedCols()...).In("id", utils.AsAny(ids)...).Run(); err != nil {
		return fmt.Errorf("failed to resume the transfers: %w", err)
	}

	return nil
}

func (t *Transfer) CopyInfo() map[string]any {
	clone := maps.Clone(t.TransferInfo)
	delete(clone, SyncTransferID)
	delete(clone, SyncTransferRank)

	return clone
}
