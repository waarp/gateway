package backup

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/backup/file"
	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/compatibility"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/testhelpers"
)

type jsonImportFile struct{ *bytes.Buffer }

func (*jsonImportFile) Name() string { return "test.json" }

func importFileOf(t *testing.T, data *file.Data) *jsonImportFile {
	t.Helper()

	raw, err := json.Marshal(data)
	require.NoError(t, err)

	return &jsonImportFile{bytes.NewBuffer(raw)}
}

// fileWithExpiredCerts is a file whose server, and the account of this
// server, hold an expired certificate each beside what they keep.
func fileWithExpiredCerts(t *testing.T) *file.Data {
	t.Helper()

	makeCert, keyPEM := selfSignedKey(t)
	expired := makeCert(-3*renewalDay, -2*renewalDay)

	return &file.Data{
		Locals: []file.LocalAgent{{
			Name: "server", Protocol: testProtocol, Address: "localhost:1",
			Credentials: []file.Credential{
				{Name: "old", Type: auth.TLSCertificate, Value: expired, Value2: keyPEM},
				{Name: "current", Type: auth.TLSCertificate, Value: testhelpers.LocalhostCert, Value2: testhelpers.LocalhostKey},
			},
			Certificates: []file.Certificate{{Name: "older", Certificate: expired, PrivateKey: keyPEM}},
			Accounts: []file.LocalAccount{{
				Login:       "account",
				Credentials: []file.Credential{{Name: "trusted", Type: auth.TLSTrustedCertificate, Value: expired}},
			}},
		}},
		Remotes: []file.RemoteAgent{{
			Name: "partner", Protocol: testProtocol, Address: "localhost:2",
			Credentials: []file.Credential{{Name: "gone", Type: auth.TLSTrustedCertificate, Value: expired}},
		}},
	}
}

// The file as it is read no longer holds the certificates that have expired,
// and the warnings name each of them with its owner: what the caller of an
// import is told.
func TestParseDataLeavesAsideTheExpiredCertificates(t *testing.T) {
	t.Parallel()

	data, warnings, err := ParseData(importFileOf(t, fileWithExpiredCerts(t)))
	require.NoError(t, err)

	require.Len(t, data.Locals[0].Credentials, 1)
	assert.Equal(t, "current", data.Locals[0].Credentials[0].Name)
	assert.Empty(t, data.Locals[0].Certificates)
	assert.Empty(t, data.Locals[0].Accounts[0].Credentials)
	assert.Empty(t, data.Remotes[0].Credentials)

	assert.ElementsMatch(t, ConfWarnings{
		{Reason: WarnExpiredCertificate, Target: "servers", Kind: OwnerServer, Owner: "server", Entry: "old"},
		{Reason: WarnExpiredCertificate, Target: "servers", Kind: OwnerServer, Owner: "server", Entry: "older"},
		{
			Reason: WarnExpiredCertificate, Target: "servers", Kind: OwnerLocalAccount,
			Owner: "account", Parent: "server", Entry: "trusted",
		},
		{Reason: WarnExpiredCertificate, Target: "partners", Kind: OwnerPartner, Owner: "partner", Entry: "gone"},
	}, warnings)

	texts := make([]string, len(warnings))
	for i := range warnings {
		texts[i] = warnings[i].String()
	}

	assert.Contains(t, texts, `The certificate "old" of the server "server" has expired: it is not imported`)
	assert.Contains(t, texts,
		`The certificate "trusted" of the local account "account" on server "server" has expired: it is not imported`)
}

// A warning belongs to a category of the file: an import bounded to other
// categories does not report it.
func TestWarningsOfTheImportedCategories(t *testing.T) {
	t.Parallel()

	_, warnings, err := ParseData(importFileOf(t, fileWithExpiredCerts(t)))
	require.NoError(t, err)

	assert.Len(t, warnings.For([]string{"all"}), 4)
	assert.Len(t, warnings.For([]string{"rules", "partners"}), 1)
	assert.Empty(t, warnings.For([]string{"rules"}))
}

// The import of a file returns its warnings to its caller, simulated or not,
// and stores what it did not leave aside.
func TestImportDataReturnsItsWarnings(t *testing.T) {
	t.Parallel()

	for _, dry := range []bool{true, false} {
		db := dbtest.TestDatabase(t)

		warnings, err := ImportData(db, importFileOf(t, fileWithExpiredCerts(t)), []string{"servers"}, dry, false)
		require.NoError(t, err)
		assert.Len(t, warnings, 3)

		var stored model.Credentials
		require.NoError(t, db.Select(&stored).Run())

		if dry {
			assert.Empty(t, stored)
		} else {
			require.Len(t, stored, 1)
			assert.Equal(t, "current", stored[0].Name)
		}
	}
}

// The certificate an object already holds stays as it is when the file
// brings it again, expired: the import does not judge what it leaves aside.
func TestImportKeepsTheExpiredCertificateTheObjectHolds(t *testing.T) {
	t.Parallel()

	makeCert, keyPEM := selfSignedKey(t)
	expired := makeCert(-3*renewalDay, -2*renewalDay)

	server, db := renewalServer(t)
	require.NoError(t, db.Insert(&model.Credential{
		LocalAgentID: server.NullableID(), Name: "old", Type: auth.TLSCertificate,
		Value: makeCert(-renewalDay, renewalDay), Value2: keyPEM,
	}).Run())
	require.NoError(t, db.Exec("UPDATE credentials SET value=? WHERE name=?", expired, "old"))

	warnings, err := ImportData(db, importFileOf(t, &file.Data{Locals: []file.LocalAgent{{
		Name: server.Name, Protocol: server.Protocol, Address: server.Address.String(),
		Credentials: []file.Credential{{Name: "old", Type: auth.TLSCertificate, Value: expired, Value2: keyPEM}},
	}}}), []string{"all"}, false, false)
	require.NoError(t, err)
	require.Len(t, warnings, 1)

	var stored model.Credentials
	require.NoError(t, db.Select(&stored).Where(server.GetCredCond()).Run())
	require.Len(t, stored, 1)
	assert.Equal(t, expired, stored[0].Value)
}

// The historic R66 certificate is known by its text and never judged on its
// dates, which ended long ago: an instance that allows it imports it.
//
//nolint:paralleltest // the test sets the global switch of the historic certificate
func TestParseDataKeepsTheHistoricR66Certificate(t *testing.T) {
	compatibility.IsLegacyR66CertificateAllowed = true

	t.Cleanup(func() { compatibility.IsLegacyR66CertificateAllowed = false })

	data, warnings, err := ParseData(importFileOf(t, &file.Data{Locals: []file.LocalAgent{{
		Name: "server", Protocol: testProtocol, Address: "localhost:1",
		Certificates: []file.Certificate{{
			Name: "legacy", Certificate: compatibility.LegacyR66CertPEM, PrivateKey: compatibility.LegacyR66KeyPEM,
		}},
	}}}))
	require.NoError(t, err)
	assert.Empty(t, warnings)
	assert.Len(t, data.Locals[0].Certificates, 1)
}

// A warning names its entry with the start of a long name: what an import
// says to its caller stays small whatever the file holds.
func TestWarningsCutLongNames(t *testing.T) {
	t.Parallel()

	makeCert, keyPEM := selfSignedKey(t)
	long := strings.Repeat("é", 5000)

	_, warnings, err := ParseData(importFileOf(t, &file.Data{Locals: []file.LocalAgent{{
		Name: long, Protocol: testProtocol, Address: "localhost:1",
		Accounts: []file.LocalAccount{{Login: long, Credentials: []file.Credential{{
			Name: long, Type: auth.TLSCertificate, Value: makeCert(-3*renewalDay, -2*renewalDay), Value2: keyPEM,
		}}}},
	}}}))
	require.NoError(t, err)
	require.Len(t, warnings, 1)

	cut := strings.Repeat("é", maxNameInWarning) + "…"
	assert.Equal(t, cut, warnings[0].Owner)
	assert.Equal(t, cut, warnings[0].Parent)
	assert.Equal(t, cut, warnings[0].Entry)
}
