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
func leavesAsideExpiredCert(logger *log.Logger, cred *model.Credential, owner model.CredOwnerTable) bool {
	if !auth.CertificateHasExpired(cred.Type, cred.Value, time.Now()) {
		return false
	}

	logger.Warningf("The certificate %q of the %s has expired: it is not imported", cred.Name, owner.Appellation())

	return true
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

		if leavesAsideExpiredCert(logger, &crypto, owner) {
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
