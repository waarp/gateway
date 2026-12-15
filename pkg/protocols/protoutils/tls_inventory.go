package protoutils

import (
	"crypto/x509"
	"database/sql"
	"fmt"
	"time"

	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/log"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
)

// presentedCert is a certificate a server or a remote account presents, read
// without its key.
type presentedCert struct {
	LocalAgentID    sql.NullInt64 `gorm:"column:local_agent_id"`
	RemoteAccountID sql.NullInt64 `gorm:"column:remote_account_id"`
	Name            string        `gorm:"column:name"`
	Value           string        `gorm:"column:value"`
}

func (*presentedCert) TableName() string   { return model.TableCredentials }
func (*presentedCert) Appellation() string { return model.NameCredentials }

// LogCertificatesInForce names in the log the servers and the remote accounts
// of this instance that hold several certificates in force, with the one
// each presents first: where two certificates could be in use, the log of
// the start says which one is.
func LogCertificatesInForce(db database.ReadAccess, logger *log.Logger) error {
	var certs database.Slice[*presentedCert]
	if err := db.Select(&certs).Where("type=?", auth.TLSCertificate).
		Where("local_agent_id IS NOT NULL OR remote_account_id IS NOT NULL").
		OrderBy("id", true).Run(); err != nil {
		return fmt.Errorf("failed to retrieve the certificates: %w", err)
	}

	type ownerKey struct{ server, account int64 }

	var (
		owners []ownerKey
		held   = map[ownerKey][]*presentedCert{}
	)

	for _, cert := range certs {
		key := ownerKey{server: cert.LocalAgentID.Int64, account: cert.RemoteAccountID.Int64}
		if _, known := held[key]; !known {
			owners = append(owners, key)
		}

		held[key] = append(held[key], cert)
	}

	now := time.Now()
	leafOf := func(cert *presentedCert) *x509.Certificate { return auth.CertificateLeaf(cert.Value) }

	for _, key := range owners {
		list := held[key]

		inForce := inForceFirst(list, leafOf, now)
		if inForce <= 1 {
			continue
		}

		owner, err := describeCertOwner(db, key.server, key.account)
		if database.IsNotFound(err) {
			continue // the object of another instance
		} else if err != nil {
			return err
		}

		logger.Infof("The %s holds %d certificates in force: it presents %q, valid since %s",
			owner, inForce, list[0].Name, leafOf(list[0]).NotBefore.UTC().Format("2006-01-02 15:04 UTC"))
	}

	return nil
}

func describeCertOwner(db database.ReadAccess, serverID, accountID int64) (string, error) {
	if accountID == 0 {
		var server model.LocalAgent
		if err := db.Get(&server, "id=?", serverID).Run(); err != nil {
			return "", fmt.Errorf("failed to retrieve the server of a certificate: %w", err)
		}

		return fmt.Sprintf("server %q", server.Name), nil
	}

	var account model.RemoteAccount
	if err := db.Get(&account, "id=?", accountID).Run(); err != nil {
		return "", fmt.Errorf("failed to retrieve the account of a certificate: %w", err)
	}

	var partner model.RemoteAgent
	if err := db.Get(&partner, "id=?", account.RemoteAgentID).Run(); err != nil {
		return "", fmt.Errorf("failed to retrieve the partner of a certificate: %w", err)
	}

	return fmt.Sprintf("remote account %q of the partner %q", account.Login, partner.Name), nil
}
