package model

import (
	"fmt"

	"code.waarp.fr/apps/gateway/gateway/pkg/database"
)

// RemoteAccount represents an account on a remote agent. It is used by the
// gateway to authenticate on distant servers for transfers.
type RemoteAccount struct {
	Identifier
	RemoteAgentID int64 `gorm:"column:remote_agent_id"` // The ID of the RemoteAgent this account is attached to
	RemoteAgent   RemoteAgent

	Login string `gorm:"column:login"` // The account's login
}

func (*RemoteAccount) TableName() string   { return TableRemAccounts }
func (*RemoteAccount) Appellation() string { return NameRemoteAccount }
func (*RemoteAccount) Host() string        { return "" }
func (*RemoteAccount) IsServer() bool      { return false }

func (*RemoteAccount) Preloads() []string { return []string{"RemoteAgent"} }

func (r *RemoteAccount) GetName() string { return r.Login }

// BeforeWrite checks if the new `RemoteAccount` entry is valid and can be
// inserted in the database.
//
//nolint:dupl // too many differences to be factorized easily
func (r *RemoteAccount) BeforeWrite(db database.Access) error {
	if r.RemoteAgent.ID != 0 {
		r.RemoteAgentID = r.RemoteAgent.ID
	}

	if r.RemoteAgentID == 0 {
		return database.NewValidationError("the account's agentID cannot be empty")
	}

	if r.Login == "" {
		return database.NewValidationError("the account's login cannot be empty")
	}

	if n, err := db.Count(&RemoteAgent{}).Where("id=?", r.RemoteAgentID).Run(); err != nil {
		return fmt.Errorf("failed to check parent remote agent: %w", err)
	} else if n == 0 {
		return database.NewValidationErrorf(`no remote agent found with the ID "%v"`,
			r.RemoteAgentID)
	}

	if n, err := db.Count(&RemoteAccount{}).Where("id<>? AND remote_agent_id=? AND login=?",
		r.ID, r.RemoteAgentID, r.Login).Run(); err != nil {
		return fmt.Errorf("failed to check for duplicate remote accounts: %w", err)
	} else if n > 0 {
		return database.NewValidationErrorf(
			"a remote account with the same login %q already exist", r.Login,
		)
	}

	return nil
}

// BeforeDelete is called before deleting the account from the database. Its
// role is to check whether the account is still used in any ongoing transfer.
func (r *RemoteAccount) BeforeDelete(db database.Access) error {
	if err := database.CheckFKViolation[*Transfer](db, "remote_account_id=?", r.ID).
		Checkf("the account %q is currently being used in one or more unfinished "+
			"transfers and thus cannot be deleted, cancel these transfers first "+
			"or wait for them to finish", r.Login); err != nil {
		return err
	}

	return database.CheckFKViolation[*FileWatcher](db, "remote_account_id=?", r.ID).
		Checkf("the account %q is currently being used by one or more filewatchers "+
			"and thus cannot be deleted, delete these filewatchers first or change "+
			"their targets", r.Login)
}

// GetCredentials fetch in the database then return the associated Credentials if they exist.
func (r *RemoteAccount) GetCredentials(db database.ReadAccess, authTypes ...string,
) (Credentials, error) {
	return getCredentials(db, r, authTypes...)
}

//nolint:goconst //duplicates are for different tables, best not to factorize
func (r *RemoteAccount) GetCredCond() (string, int64)         { return "remote_account_id=?", r.ID }
func (r *RemoteAccount) SetCredOwner(a *Credential)           { a.RemoteAccountID = r.NullableID() }
func (r *RemoteAccount) GenAccessSelectCond() (string, int64) { return "remote_account_id=?", r.ID }
func (r *RemoteAccount) SetAccessTarget(a *RuleAccess)        { a.RemoteAccountID = r.NullableID() }

func (r *RemoteAccount) GetAuthorizedRules(db database.ReadAccess) ([]*Rule, error) {
	var rules Rules
	if err := db.Select(&rules).Where(
		fmt.Sprintf(
			`id IN (SELECT DISTINCT rule_id FROM %s WHERE remote_agent_id=? OR 
				remote_account_id=?)
			 OR (SELECT COUNT(*) FROM %s WHERE rule_id = id) = 0`,
			TableRuleAccesses, TableRuleAccesses,
		),
		r.RemoteAgentID, r.ID,
	).Run(); err != nil {
		return nil, fmt.Errorf("failed to retrieve the authorized rules: %w", err)
	}

	return rules, nil
}

func (r *RemoteAccount) getParent(db database.ReadAccess) (*RemoteAgent, error) {
	var parent RemoteAgent
	if err := db.Get(&parent, "id=?", r.RemoteAgentID).Run(); err != nil {
		if database.IsNotFound(err) {
			return nil, database.NewValidationErrorf(`no remote agent found with the ID "%v"`, r.RemoteAgentID)
		}

		return nil, fmt.Errorf("failed to check parent remote agent: %w", err)
	}

	return &parent, nil
}

func (r *RemoteAccount) GetProtocol(db database.ReadAccess) (string, error) {
	parent, err := r.getParent(db)
	if err != nil {
		return "", err
	}

	return parent.Protocol, nil
}
