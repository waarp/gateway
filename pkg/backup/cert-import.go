package backup

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"code.waarp.fr/apps/gateway/gateway/pkg/backup/file"
	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/log"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/compatibility"
)

// certsNotValidYetLast imports the entries of an object in their order, the
// certificates refused because their validity has not started being tried
// again after the others: an export lists the next certificate of an object
// before the valid one that allows it when it was registered first. An entry
// that a later one of the same name has replaced is not tried again.
func certsNotValidYetLast[T any](list []T, nameOf func(T) string, importOne func(T) error) error {
	var notValidYet []T

	for _, src := range list {
		notValidYet = slices.DeleteFunc(notValidYet, func(earlier T) bool { return nameOf(earlier) == nameOf(src) })

		if err := importOne(src); errors.Is(err, auth.ErrCertNotValidYet) {
			notValidYet = append(notValidYet, src)
		} else if err != nil {
			return err
		}
	}

	for _, src := range notValidYet {
		if err := importOne(src); err != nil {
			return err
		}
	}

	return nil
}

// leavesAsideExpiredCert tells whether the entry is a certificate that has
// expired, and says so in the log. Such a certificate is of no use any more
// and its registration is refused: it is not imported, so that a file that
// holds one, as every export does once a certificate has been renewed, is
// imported all the same.
func leavesAsideExpiredCert(logger *log.Logger, db database.ReadAccess, cred *model.Credential,
	owner model.CredOwnerTable,
) bool {
	if !auth.CertificateHasExpired(cred.Type, cred.Value, time.Now()) {
		return false
	}

	logger.Warningf("The certificate %q of the %s has expired: it is not imported",
		cred.Name, describeOwner(db, owner))

	return true
}

// describeOwner names the owner of a credential as the warnings of an import
// name it: an account with the server or the partner it belongs to, when it
// can be read.
func describeOwner(db database.ReadAccess, owner model.CredOwnerTable) string {
	switch owner := owner.(type) {
	case *model.LocalAgent:
		return fmt.Sprintf("server %q", owner.Name)
	case *model.RemoteAgent:
		return fmt.Sprintf("partner %q", owner.Name)
	case *model.LocalAccount:
		var server model.LocalAgent
		if err := db.Get(&server, "id=?", owner.LocalAgentID).Run(); err == nil {
			return fmt.Sprintf("local account %q on server %q", owner.Login, server.Name)
		}

		return fmt.Sprintf("local account %q", owner.Login)
	case *model.RemoteAccount:
		var partner model.RemoteAgent
		if err := db.Get(&partner, "id=?", owner.RemoteAgentID).Run(); err == nil {
			return fmt.Sprintf("remote account %q on partner %q", owner.Login, partner.Name)
		}

		return fmt.Sprintf("remote account %q", owner.Login)
	default:
		return owner.Appellation()
	}
}

// Deprecated: to be replaced by importAuth.
func importCerts(logger *log.Logger, db database.Access, list []file.Certificate,
	owner model.CredOwnerTable,
) error {
	nameOf := func(src file.Certificate) string { return src.Name }

	return certsNotValidYetLast(list, nameOf, func(src file.Certificate) error {
		// Create model with basic info to check existence
		var crypto model.Credential

		// Check if crypto exists
		exist := true

		dbErr := db.Get(&crypto, "name=?", src.Name).And(owner.GetCredCond()).Run()
		if database.IsNotFound(dbErr) {
			exist = false
		} else if dbErr != nil {
			return fmt.Errorf("failed to retrieve certificate %q: %w", src.Name, dbErr)
		}

		// Populate
		owner.SetCredOwner(&crypto)
		crypto.Name = src.Name

		switch {
		case src.Certificate != "" && src.PrivateKey != "":
			if compatibility.IsLegacyR66CertPEM(src.Certificate) {
				crypto.Type = r66LegacyCert
			} else {
				crypto.Type = auth.TLSCertificate
				crypto.Value = src.Certificate
				crypto.Value2 = src.PrivateKey
			}
		case src.Certificate != "":
			if compatibility.IsLegacyR66CertPEM(src.Certificate) {
				crypto.Type = r66LegacyCert
			} else {
				crypto.Type = auth.TLSTrustedCertificate
				crypto.Value = src.Certificate
			}
		case src.PublicKey != "":
			crypto.Type = "ssh_public_key"
			crypto.Value = src.PublicKey
		case src.PrivateKey != "":
			crypto.Type = "ssh_private_key"
			crypto.Value = src.PrivateKey
		}

		if leavesAsideExpiredCert(logger, db, &crypto, owner) {
			return nil
		}

		// Create/Update
		if exist {
			logger.Infof("Update certificate %q", crypto.Name)
			dbErr = db.Update(&crypto).Run()
		} else {
			logger.Infof("Create certificate %q", crypto.Name)
			dbErr = db.Insert(&crypto).Run()
		}

		if dbErr != nil {
			return fmt.Errorf("failed to import certificate %q: %w", crypto.Name, dbErr)
		}

		return nil
	})
}
