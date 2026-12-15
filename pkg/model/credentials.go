package model

import (
	"database/sql"
	"fmt"

	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication"
)

// CredOwnerTable is the interface implemented by all valid Credential owner table types.
// Valid owner types are LocalAgent, RemoteAgent, LocalAccount & RemoteAccount.
type CredOwnerTable interface {
	authentication.Owner
	database.Identifier
	database.Table

	// GetProtocol returns the protocol used by the credential's owner.
	GetProtocol(db database.ReadAccess) (string, error)

	// SetCredOwner sets the target CredOwnerTable as owner of the given Credential
	// instance (by setting the corresponding foreign key to its own ID).
	SetCredOwner(cred *Credential)

	// GetCredentials returns the list of all the owner's authentication methods
	// of the given types. If no type is given, all types are returned.
	GetCredentials(db database.ReadAccess, credTypes ...string) (Credentials, error)
}

// Credential represents a triplet comprised of an authentication method, and two
// authentication value. That triplet is attached to an owner, and can be used to
// authenticate said owner. An owner can have any number of Credential attached
// to it.
type Credential struct {
	Identifier

	// The id of the object these credentials are linked to. Only one can be
	// valid at a time.
	LocalAgentID    sql.NullInt64 `gorm:"column:local_agent_id"`
	RemoteAgentID   sql.NullInt64 `gorm:"column:remote_agent_id"`
	LocalAccountID  sql.NullInt64 `gorm:"column:local_account_id"`
	RemoteAccountID sql.NullInt64 `gorm:"column:remote_account_id"`

	Name string `gorm:"column:name"` // The credentials' display name.
	Type string `gorm:"column:type"` // The method of authentication.

	// The authentication value (i.e. the password, certificate, hash...) in text format.
	Value string `gorm:"column:value"`

	// The secondary authentication value (when applicable) in text format.
	Value2 string `gorm:"column:value2"`
}

func (*Credential) TableName() string   { return TableCredentials }
func (*Credential) Appellation() string { return NameCredentials }
func (c *Credential) IsInternal() bool {
	return c.LocalAccountID.Valid || c.RemoteAgentID.Valid
}

// BeforeWrite checks if the new `Crypto` entry is valid and can be inserted
// in the database.
func (c *Credential) BeforeWrite(db database.Access) error {
	if c.Type == "" {
		return database.NewValidationError("the authentication method's type is missing")
	}

	if c.Name == "" {
		c.Name = c.Type
	}

	if sum := countTrue(c.LocalAgentID.Valid, c.RemoteAgentID.Valid,
		c.LocalAccountID.Valid, c.RemoteAccountID.Valid); sum == 0 {
		return database.NewValidationError("the authentication method is missing an owner")
	} else if sum > 1 {
		return database.NewValidationError("the authentication method cannot have multiple targets")
	}

	return c.validate(db)
}

func (c *Credential) getOwner(db database.ReadAccess) (CredOwnerTable, authentication.Handler, error) {
	var owner interface {
		database.GetBean
		CredOwnerTable
	}

	switch {
	case c.LocalAgentID.Valid:
		owner = &LocalAgent{ID: c.LocalAgentID.Int64}
	case c.RemoteAgentID.Valid:
		owner = &RemoteAgent{ID: c.RemoteAgentID.Int64}
	case c.LocalAccountID.Valid:
		owner = &LocalAccount{ID: c.LocalAccountID.Int64}
	case c.RemoteAccountID.Valid:
		owner = &RemoteAccount{ID: c.RemoteAccountID.Int64}
	default:
		return nil, nil, database.NewValidationError("the authentication method is missing an owner")
	}

	if err := db.Get(owner, "id=?", owner.GetID()).Run(); err != nil {
		if database.IsNotFound(err) {
			return nil, nil, database.NewValidationErrorf(`no %s found with ID "%v"`,
				owner.Appellation(), owner.GetID())
		}

		return nil, nil, fmt.Errorf("failed to retrieve %s credential owner: %w",
			owner.Appellation(), err)
	}

	protocol, protoErr := owner.GetProtocol(db)
	if protoErr != nil {
		return nil, nil, fmt.Errorf("failed to retrieve the owner's protocol: %w", protoErr)
	}

	handler, handlErr := c.AuthHandler(protocol)
	if handlErr != nil {
		return nil, nil, handlErr
	}

	return owner, handler, nil
}

// AuthHandler returns the handler of the credential's authentication method,
// given its owner (an agent presents external credentials, an account
// authenticating to us is checked against internal ones) and the owner's
// protocol. It returns a validation error when the protocol does not support
// this method for this owner.
func (c *Credential) AuthHandler(protocol string) (authentication.Handler, error) {
	var handler authentication.Handler

	switch {
	case c.LocalAgentID.Valid, c.RemoteAccountID.Valid:
		handler = authentication.GetExternalAuthMethod(c.Type, protocol)
	case c.RemoteAgentID.Valid, c.LocalAccountID.Valid:
		handler = authentication.GetInternalAuthHandler(c.Type, protocol)
	default:
		return nil, database.NewValidationError("the authentication method is missing an owner")
	}

	if handler == nil {
		return nil, database.NewValidationErrorf(
			"protocol %q does not support the authentication method %q",
			protocol, c.Type,
		)
	}

	return handler, nil
}

func (c *Credential) validate(db database.Access) error {
	owner, handler, ownErr := c.getOwner(db)
	if ownErr != nil {
		return ownErr
	}

	if n, err := db.Count(c).Where(owner.GetCredCond()).Where("id<>? AND name=?",
		c.ID, c.Name).Run(); err != nil {
		return fmt.Errorf("failed to check for duplicate credentials: %w", err)
	} else if n > 0 {
		return database.NewValidationErrorf(
			"an authentication method with the same name %q already exist",
			c.Name,
		)
	}

	if handler.CanOnlyHaveOne() {
		if n, err := db.Count(c).Where(owner.GetCredCond()).Where("type=? AND id<>?",
			c.Type, c.ID).Run(); err != nil {
			return fmt.Errorf("failed to check for duplicate credentials: %w", err)
		} else if n > 0 {
			return database.NewValidationErrorf("this %s already has a %s authentication method",
				owner.Appellation(), c.Type)
		}
	}

	if err := c.validateValue(db, owner, handler); err != nil {
		return database.NewValidationErrorf("failed to validate authentication value: %w", err)
	}

	return c.serialize(db, handler)
}

// validateValue validates the value for its owner when the handler knows how
// to, alone otherwise.
func (c *Credential) validateValue(db database.ReadAccess, owner CredOwnerTable, handler authentication.Handler,
) error {
	if forOwner, ok := handler.(authentication.OwnerValidator); ok {
		//nolint:wrapcheck //the caller wraps the error of either validation
		return forOwner.ValidateFor(db, owner, c.ID, c.Value, c.Value2)
	}

	//nolint:wrapcheck //the caller wraps the error of either validation
	return handler.Validate(db, c.Value, c.Value2, "", owner.Host(), owner.IsServer())
}

// BeforeDelete is called before deleting the credential from the database.
// It asks the handler of the authentication method, when it has a say,
// whether its owner can do without this value.
func (c *Credential) BeforeDelete(db database.Access) error {
	owner, handler, err := c.getOwner(db)
	if err != nil {
		// A value that could not be registered today is removed freely.
		if database.IsValidationError(err) {
			return nil
		}

		return err
	}

	if validator, ok := handler.(authentication.RemovalValidator); ok {
		// A refusal of the handler is a validation error; a failure is not.
		if valErr := validator.ValidateRemoval(db, owner, c.ID); valErr != nil {
			return fmt.Errorf("failed to remove the %s: %w", c.Type, valErr)
		}
	}

	return nil
}

func (c *Credential) AfterInsert(db database.Access) error {
	return c.Deserialize(db)
}

func (c *Credential) AfterUpdate(db database.Access) error {
	return c.Deserialize(db)
}

// AfterRead deserializes the authentication value (when it is relevant).
func (c *Credential) AfterRead(db database.ReadAccess) error {
	return c.Deserialize(db)
}

func (c *Credential) Deserialize(db database.ReadAccess) error {
	_, handler, ownErr := c.getOwner(db)
	if ownErr != nil {
		return ownErr
	}

	if des, ok := handler.(authentication.Deserializer); ok {
		var err error

		if c.Value, c.Value2, err = des.FromDB(db, c.Value, c.Value2); err != nil {
			return database.NewValidationErrorf(
				"failed to deserialize the authentication value: %w",
				err,
			)
		}
	}

	return nil
}

func (c *Credential) Serialize(db database.Access) error {
	_, handler, ownErr := c.getOwner(db)
	if ownErr != nil {
		return ownErr
	}

	return c.serialize(db, handler)
}

func (c *Credential) serialize(db database.Access, handler authentication.Handler) error {
	if ser, ok := handler.(authentication.Serializer); ok {
		var err error
		if c.Value, c.Value2, err = ser.ToDB(db, c.Value, c.Value2); err != nil {
			return fmt.Errorf("failed to serialize the authentication value: %w", err)
		}
	}

	return nil
}
