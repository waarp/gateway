package backup

import (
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
// ones included: imported over the object it comes from, such a certificate
// is written again as it stands and does not fail the import. On an object
// that does not hold it, it is a registration, and refused.
func TestImportAgainACertificateThatHasExpired(t *testing.T) {
	t.Parallel()

	makeCert, keyPEM := selfSignedKey(t)
	server, db := renewalServer(t)
	require.NoError(t, db.Insert(&model.Credential{
		LocalAgentID: server.NullableID(), Name: "current", Type: auth.TLSCertificate,
		Value: makeCert(-renewalDay, renewalDay), Value2: keyPEM,
	}).Run())

	expired := makeCert(-3*renewalDay, -2*renewalDay)
	require.NoError(t, db.Exec("UPDATE credentials SET value=? WHERE name=?", expired, "current"))

	require.NoError(t, credentialsImport(nolog(t), db,
		[]file.Credential{{Name: "current", Type: auth.TLSCertificate, Value: expired, Value2: keyPEM}}, server))
	require.NoError(t, importCerts(nolog(t), db,
		[]file.Certificate{{Name: "current", Certificate: expired, PrivateKey: keyPEM}}, server))

	other, otherDB := renewalServer(t)
	require.Error(t, credentialsImport(nolog(t), otherDB,
		[]file.Credential{{Name: "current", Type: auth.TLSCertificate, Value: expired, Value2: keyPEM}}, other))
}
