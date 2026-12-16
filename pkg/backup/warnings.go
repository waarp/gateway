package backup

import (
	"fmt"
	"slices"
	"time"

	"code.waarp.fr/apps/gateway/gateway/pkg/backup/file"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/log"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/compatibility"
)

// The reasons of a warning.
const (
	// WarnEmptyPassword: the object is imported with an empty password.
	WarnEmptyPassword = "empty_password"
	// WarnExpiredCertificate: the certificate has expired, it is not imported.
	WarnExpiredCertificate = "expired_certificate"
)

// The kinds of object a warning is about.
const (
	OwnerServer        = "server"
	OwnerPartner       = "partner"
	OwnerLocalAccount  = "local_account"
	OwnerRemoteAccount = "remote_account"
)

// ConfWarning is what an import says to its caller about one entry of the
// file: an entry it left aside, or one it takes with a reservation. It names
// the entry and never carries its value.
type ConfWarning struct {
	// Reason is one of the Warn* constants.
	Reason string
	// Target is the category of the file the entry belongs to.
	Target string
	// Kind is the kind of the object that owns the entry, one of the Owner*
	// constants; Owner is its name, and Parent the server or the partner of
	// an account.
	Kind   string
	Owner  string
	Parent string
	// Entry is the name of the entry, when the warning is about one entry of
	// the object rather than the object itself.
	Entry string
}

func (c ConfWarning) owner() string {
	switch c.Kind {
	case OwnerServer:
		return fmt.Sprintf("server %q", c.Owner)
	case OwnerPartner:
		return fmt.Sprintf("partner %q", c.Owner)
	case OwnerLocalAccount:
		return fmt.Sprintf("local account %q on server %q", c.Owner, c.Parent)
	case OwnerRemoteAccount:
		return fmt.Sprintf("remote account %q on partner %q", c.Owner, c.Parent)
	default:
		return fmt.Sprintf("%s %q", c.Kind, c.Owner)
	}
}

// String is the warning as the log and the command line say it.
func (c ConfWarning) String() string {
	switch c.Reason {
	case WarnExpiredCertificate:
		return fmt.Sprintf("The certificate %q of the %s has expired: it is not imported", c.Entry, c.owner())
	case WarnEmptyPassword:
		return fmt.Sprintf("Importing %s with an explicitly empty password. "+
			"This is a potential security issue and should be avoided if possible.", c.owner())
	default:
		return fmt.Sprintf("%s: %s %q", c.Reason, c.owner(), c.Entry)
	}
}

// ConfWarnings are the warnings of an import, in the order of the file.
type ConfWarnings []ConfWarning

// For returns the warnings of the given categories of the file: an import
// bounded to some categories only reports what it was asked to import.
func (c ConfWarnings) For(targets []string) ConfWarnings {
	if slices.Contains(targets, "all") {
		return c
	}

	var kept ConfWarnings

	for _, warn := range c {
		if slices.Contains(targets, warn.Target) {
			kept = append(kept, warn)
		}
	}

	return kept
}

func (c ConfWarnings) Log(logger *log.Logger) {
	for _, warn := range c {
		logger.Warning(warn.String())
	}
}

// credOwner is the object whose entries are looked at.
type credOwner struct{ target, kind, name, parent string }

func (o credOwner) warning(reason, entry string) ConfWarning {
	return ConfWarning{
		Reason: reason, Target: o.target, Kind: o.kind,
		Owner: cutName(o.name), Parent: cutName(o.parent), Entry: cutName(entry),
	}
}

// maxNameInWarning is how much of a name a warning carries. A name of the
// file is only bounded by the size of the file: the name of an entry that is
// left aside never reaches the database, which would refuse a long one.
const maxNameInWarning = 120

// cutName is the start of a long name, enough to find the entry in the file.
func cutName(name string) string {
	count := 0

	for i := range name {
		count++
		if count > maxNameInWarning {
			return name[:i] + "…"
		}
	}

	return name
}

// collectWarnings looks at the entries of every server, partner and account
// of the file. It takes out of the file the certificates that have expired:
// such a certificate is of no use any more and its registration is refused,
// so it is left aside for a file that holds one, as every export does once a
// certificate has been renewed, to be imported all the same.
func collectWarnings(data *file.Data, now time.Time) ConfWarnings {
	var warns ConfWarnings

	look := func(owner credOwner, creds *[]file.Credential, certs *[]file.Certificate) {
		warns = append(warns, emptyPassword(owner, *creds)...)

		*creds = slices.DeleteFunc(*creds, func(cred file.Credential) bool {
			return expired(&warns, owner, cred.Name, cred.Type, cred.Value, now)
		})
		*certs = slices.DeleteFunc(*certs, func(cert file.Certificate) bool {
			// A historic R66 certificate is known by its text, not judged.
			return !compatibility.IsLegacyR66CertPEM(cert.Certificate) &&
				expired(&warns, owner, cert.Name, auth.TLSCertificate, cert.Certificate, now)
		})
	}

	for server := range utils.ValuesPtr(data.Locals) {
		look(credOwner{"servers", OwnerServer, server.Name, ""}, &server.Credentials, &server.Certificates)

		for account := range utils.ValuesPtr(server.Accounts) {
			look(credOwner{"servers", OwnerLocalAccount, account.Login, server.Name},
				&account.Credentials, &account.Certificates)
		}
	}

	for partner := range utils.ValuesPtr(data.Remotes) {
		look(credOwner{"partners", OwnerPartner, partner.Name, ""}, &partner.Credentials, &partner.Certificates)

		for account := range utils.ValuesPtr(partner.Accounts) {
			look(credOwner{"partners", OwnerRemoteAccount, account.Login, partner.Name},
				&account.Credentials, &account.Certificates)
		}
	}

	return warns
}

func expired(warns *ConfWarnings, owner credOwner, name, credType, certPEM string, now time.Time) bool {
	if !auth.CertificateHasExpired(credType, certPEM, now) {
		return false
	}

	*warns = append(*warns, owner.warning(WarnExpiredCertificate, name))

	return true
}

func emptyPassword(owner credOwner, creds []file.Credential) ConfWarnings {
	for cred := range utils.ValuesPtr(creds) {
		if cred.Type == auth.Password && (cred.Value == "" || utils.IsHashOf(cred.Value, "")) {
			// An owner can only have one password, no need to look further.
			return ConfWarnings{owner.warning(WarnEmptyPassword, "")}
		}
	}

	return nil
}
