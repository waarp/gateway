package wgd_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	wgd "code.waarp.fr/apps/gateway/gateway/pkg/cmd/server"
	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/modules/r66"
)

// A certificate that has expired stays in the database until an operator
// removes it: the passphrase changes all the same, and the key of that
// certificate deciphers with the new one.
func TestChangeAESPassphraseWithAnExpiredCertificate(t *testing.T) {
	t.Parallel()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	certPEM := func(from, to time.Time) string {
		template := &x509.Certificate{
			SerialNumber: big.NewInt(from.Unix()),
			Subject:      pkix.Name{CommonName: "localhost"},
			DNSNames:     []string{"localhost"},
			NotBefore:    from,
			NotAfter:     to,
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}

		der, certErr := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
		require.NoError(t, certErr)

		return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	}

	const day = 24 * time.Hour

	now := time.Now()
	db := dbtest.TestDatabase(t)

	server := &model.LocalAgent{
		Name: "server", Address: types.Addr("localhost", 1), Protocol: r66.R66TLS,
		ProtoConfig: map[string]any{"serverLogin": "foo", "serverPassword": "bar"},
	}
	require.NoError(t, db.Insert(server).Run())
	require.NoError(t, db.Insert(&model.Credential{
		LocalAgentID: server.NullableID(), Name: "cert", Type: auth.TLSCertificate,
		Value: certPEM(now.Add(-day), now.Add(day)), Value2: keyPEM,
	}).Run())
	require.NoError(t, db.Exec("UPDATE credentials SET value=? WHERE name=?",
		certPEM(now.Add(-3*day), now.Add(-2*day)), "cert"))

	dir := t.TempDir()
	passphrase := make([]byte, 32)
	_, err = rand.Read(passphrase)
	require.NoError(t, err)

	aesFile := filepath.Join(dir, "aes.key")
	require.NoError(t, os.WriteFile(aesFile, passphrase, 0o600))

	command := &wgd.ChangeAESPassphrase{ConfigFile: filepath.Join(dir, "config.ini"), NewFile: aesFile}
	require.NoError(t, command.Run(db))

	var cipherText string
	require.NoError(t, db.QueryRow("SELECT value2 FROM credentials WHERE name=?", "cert").Scan(&cipherText))

	newAEAD, err := database.NewAEAD(aesFile)
	require.NoError(t, err)

	plain, err := database.AESDecrypt(newAEAD, cipherText)
	require.NoError(t, err)
	assert.Equal(t, keyPEM, plain)
}
