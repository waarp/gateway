package certinfo

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"code.waarp.fr/apps/gateway/gateway/pkg/utils/testhelpers"
)

func TestCertificate(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "AB:CD:EF", colons([]byte{0xab, 0xcd, 0xef}))

	info, ok := Certificate(testhelpers.ClientFooCert)
	require.True(t, ok)
	assert.Equal(t, "foo", info.Subject)
	assert.Equal(t, "foo", info.Issuer)
	assert.Len(t, info.Fingerprint, 95, "32 bytes in hex pairs with colons")
	assert.Contains(t, info.Public, "-----BEGIN CERTIFICATE-----")

	echo := func(key string, _ ...any) string { return key }
	assert.Equal(t, StateOK, info.Expiry(func(_ string, _ ...any) string { return "02/01/2006" }, time.Now()).State)
	assert.Equal(t, StateWarn, info.Expiry(echo, info.NotAfter.Add(-24*time.Hour)).State)
	assert.Equal(t, StateKO, info.Expiry(echo, info.NotAfter.Add(time.Hour)).State)

	_, ok = Certificate("garbage")
	assert.False(t, ok)

	var none Info
	assert.Empty(t, none.Expiry(echo, time.Now()).State, "no validity, no state")
}

// The sheet of a certificate says what it covers, its serial number and its
// key.
func TestCertificateIdentity(t *testing.T) {
	t.Parallel()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber: big.NewInt(0x1a2b3c),
		Subject:      pkix.Name{CommonName: "files.example"},
		DNSNames:     []string{"files.example", "*.files.example"},
		IPAddresses:  []net.IP{net.ParseIP("192.0.2.10")},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)

	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)

	info := Of(cert)
	assert.Equal(t, []string{"files.example", "*.files.example", "192.0.2.10"}, info.Names)
	assert.Equal(t, "1A:2B:3C", info.Serial)
	assert.Equal(t, "ECDSA P-256", info.KeyType)

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	assert.Equal(t, "RSA 2048", keyOf(&rsaKey.PublicKey))

	edKey, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	assert.Equal(t, "Ed25519", keyOf(edKey))
	assert.Empty(t, keyOf("unknown"))
}

func TestKey(t *testing.T) {
	t.Parallel()

	pub, _, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	key, err := ssh.NewPublicKey(pub)
	require.NoError(t, err)

	info := Key(key)
	assert.Equal(t, ssh.KeyAlgoED25519, info.KeyType)
	assert.Equal(t, ssh.FingerprintSHA256(key), info.Fingerprint)
	assert.True(t, info.NotAfter.IsZero())
}
