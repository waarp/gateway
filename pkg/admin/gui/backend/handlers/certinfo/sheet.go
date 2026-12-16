package certinfo

import (
	"strings"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/common"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
)

// The role of a certificate tells who renews it.
const (
	// RolePresented: the gateway presents the certificate and stores its
	// private key.
	RolePresented = "presented"
	// RoleTrusted: the certificate was received from a third party, the
	// gateway accepts it.
	RoleTrusted = "trusted"
	// RoleAuthority: the certificate of a certification authority.
	RoleAuthority = "authority"
)

// RoleOf is the role a means holds its certificate in, from its kind: the
// gateway presents the one it stores with its key, it trusts the other.
// Nothing for a kind that holds no certificate.
func RoleOf(credType string) string {
	switch credType {
	case auth.TLSCertificate:
		return RolePresented
	case auth.TLSTrustedCertificate:
		return RoleTrusted
	default:
		return ""
	}
}

// Listed tells whether the "Certificates" screen lists a certificate, so
// whether it has a sheet: one that could be read and that has an end date.
func (i *Info) Listed() bool {
	return !i.NotAfter.IsZero()
}

// SheetsPath is the "Certificates" screen, under the web interface prefix:
// the sheet of a certificate lives under it.
const SheetsPath = "/certificates"

// Print writes the fingerprint of a certificate as the address of its sheet
// does.
func (i *Info) Print() string {
	return strings.ToLower(strings.ReplaceAll(i.Fingerprint, ":", ""))
}

// SheetURL is the address of the sheet of a certificate on the
// "Certificates" screen, in the role it is held in: the screens that show a
// certificate lead to it.
func (i *Info) SheetURL(role string) string {
	return common.WebuiURL(SheetsPath + "/" + role + "/" + i.Print())
}
