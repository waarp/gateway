package backup

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/backup/file"
	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/log"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/logtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/testhelpers"
)

const renewalDay = 24 * time.Hour

// selfSignedKey is a key and what makes certificates for localhost with it,
// signed by themselves and valid between two delays from now.
func selfSignedKey(t *testing.T) (certPEM func(from, to time.Duration) string, keyPEM string) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	certPEM = func(from, to time.Duration) string {
		template := &x509.Certificate{
			SerialNumber: big.NewInt(time.Now().UnixNano()),
			Subject:      pkix.Name{CommonName: "localhost"},
			DNSNames:     []string{"localhost"},
			NotBefore:    time.Now().Add(from),
			NotAfter:     time.Now().Add(to),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		}

		der, certErr := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
		require.NoError(t, certErr)

		return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	}

	return certPEM, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
}

// nextCertificate is a certificate whose validity starts in ten days, with
// its key.
func nextCertificate(t *testing.T) (certPEM, keyPEM string) {
	t.Helper()

	makeCert, keyPEM := selfSignedKey(t)

	return makeCert(10*renewalDay, 400*renewalDay), keyPEM
}

func renewalServer(t *testing.T) (*model.LocalAgent, *database.DB) {
	t.Helper()

	db := dbtest.TestDatabase(t)
	server := &model.LocalAgent{Name: "server", Protocol: testProtocol, Address: types.Addr("localhost", 6666)}
	require.NoError(t, db.Insert(server).Run())

	return server, db
}

// An export lists the certificates of an object in the order they were
// registered: the next one may come before the valid one that allows it. The
// certificates of an object are judged together, whatever their order.
func TestImportTheNextCertificateBeforeTheValidOne(t *testing.T) {
	t.Parallel()

	nextCert, nextKey := nextCertificate(t)

	t.Run("credentials", func(t *testing.T) {
		t.Parallel()

		server, db := renewalServer(t)
		list := []file.Credential{
			{Name: "next", Type: auth.TLSCertificate, Value: nextCert, Value2: nextKey},
			{Name: "current", Type: auth.TLSCertificate, Value: testhelpers.LocalhostCert, Value2: testhelpers.LocalhostKey},
		}
		require.NoError(t, credentialsImport(nolog(t), db, list, server))

		var stored model.Credentials
		require.NoError(t, db.Select(&stored).Where(server.GetCredCond()).Run())
		assert.Len(t, stored, 2)

		// Alone, the next one stays refused, with its reason.
		other, otherDB := renewalServer(t)
		require.ErrorIs(t, credentialsImport(nolog(t), otherDB, list[:1], other), auth.ErrCertNotValidYet)
	})

	t.Run("certificates", func(t *testing.T) {
		t.Parallel()

		server, db := renewalServer(t)
		list := []file.Certificate{
			{Name: "next", Certificate: nextCert, PrivateKey: nextKey},
			{Name: "current", Certificate: testhelpers.LocalhostCert, PrivateKey: testhelpers.LocalhostKey},
		}
		require.NoError(t, importCerts(nolog(t), db, list, server))

		var stored model.Credentials
		require.NoError(t, db.Select(&stored).Where(server.GetCredCond()).Run())
		assert.Len(t, stored, 2)

		other, otherDB := renewalServer(t)
		require.ErrorIs(t, importCerts(nolog(t), otherDB, list[:1], other), auth.ErrCertNotValidYet)
	})
}

// An entry that names again a certificate of the list replaces it: the next
// certificate tried again after the others does not come back over it.
func TestImportACertificateNamedTwice(t *testing.T) {
	t.Parallel()

	nextCert, nextKey := nextCertificate(t)
	server, db := renewalServer(t)
	list := []file.Credential{
		{Name: "renewed", Type: auth.TLSCertificate, Value: nextCert, Value2: nextKey},
		{Name: "current", Type: auth.TLSCertificate, Value: testhelpers.LocalhostCert, Value2: testhelpers.LocalhostKey},
		{
			Name: "renewed", Type: auth.TLSCertificate,
			Value: testhelpers.OtherLocalhostCert, Value2: testhelpers.OtherLocalhostKey,
		},
	}
	require.NoError(t, credentialsImport(nolog(t), db, list, server))

	var renewed model.Credential
	require.NoError(t, db.Get(&renewed, "name=?", "renewed").And(server.GetCredCond()).Run())
	assert.Equal(t, testhelpers.OtherLocalhostCert, renewed.Value)
}

// An export holds the certificates of an object as they are, the expired
// ones included. Such a certificate is of no use any more, and the
// registration refuses it: the import leaves it aside, says so, and goes on,
// where it failed as a whole. What the object already holds stays.
func TestImportLeavesAsideACertificateThatHasExpired(t *testing.T) {
	t.Parallel()

	makeCert, keyPEM := selfSignedKey(t)
	expired := makeCert(-3*renewalDay, -2*renewalDay)

	logged := func(t *testing.T) (*log.Logger, *bytes.Buffer) {
		t.Helper()

		out := &bytes.Buffer{}

		return logtest.GetTestLogger(t, logtest.WithWriter(out)), out
	}

	t.Run("credentials", func(t *testing.T) {
		t.Parallel()

		server, db := renewalServer(t)
		logger, out := logged(t)
		require.NoError(t, credentialsImport(logger, db, []file.Credential{
			{Name: "old", Type: auth.TLSCertificate, Value: expired, Value2: keyPEM},
			{Name: "current", Type: auth.TLSCertificate, Value: testhelpers.LocalhostCert, Value2: testhelpers.LocalhostKey},
		}, server))

		var stored model.Credentials
		require.NoError(t, db.Select(&stored).Where(server.GetCredCond()).Run())
		require.Len(t, stored, 1)
		assert.Equal(t, "current", stored[0].Name)
		assert.Contains(t, out.String(), `The certificate "old" of the server "server" has expired: it is not imported`)
	})

	t.Run("certificates", func(t *testing.T) {
		t.Parallel()

		server, db := renewalServer(t)
		logger, out := logged(t)
		require.NoError(t, importCerts(logger, db, []file.Certificate{
			{Name: "old", Certificate: expired, PrivateKey: keyPEM},
			{Name: "current", Certificate: testhelpers.LocalhostCert, PrivateKey: testhelpers.LocalhostKey},
		}, server))

		var stored model.Credentials
		require.NoError(t, db.Select(&stored).Where(server.GetCredCond()).Run())
		require.Len(t, stored, 1)
		assert.Contains(t, out.String(), `"old"`)
	})

	t.Run("the certificate trusted of a partner", func(t *testing.T) {
		t.Parallel()

		server, db := renewalServer(t)
		account := &model.LocalAccount{LocalAgentID: server.ID, Login: "partner"}
		require.NoError(t, db.Insert(account).Run())

		logger, out := logged(t)
		require.NoError(t, credentialsImport(logger, db, []file.Credential{
			{Name: "old", Type: auth.TLSTrustedCertificate, Value: expired},
		}, account))

		var stored model.Credentials
		require.NoError(t, db.Select(&stored).Where(account.GetCredCond()).Run())
		assert.Empty(t, stored)
		assert.Contains(t, out.String(), `The certificate "old" of the local account "partner" on server "server" has expired`)
	})

	t.Run("the one the object holds stays", func(t *testing.T) {
		t.Parallel()

		server, db := renewalServer(t)
		require.NoError(t, db.Insert(&model.Credential{
			LocalAgentID: server.NullableID(), Name: "old", Type: auth.TLSCertificate,
			Value: makeCert(-renewalDay, renewalDay), Value2: keyPEM,
		}).Run())
		require.NoError(t, db.Exec("UPDATE credentials SET value=? WHERE name=?", expired, "old"))

		require.NoError(t, credentialsImport(nolog(t), db,
			[]file.Credential{{Name: "old", Type: auth.TLSCertificate, Value: expired, Value2: keyPEM}}, server))

		var stored model.Credentials
		require.NoError(t, db.Select(&stored).Where(server.GetCredCond()).Run())
		require.Len(t, stored, 1)
		assert.Equal(t, expired, stored[0].Value)
	})
}
