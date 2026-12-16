package certs

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certchain"
)

// testCert makes the certificate of a key that signs itself, for the given
// names (those that read as an IP address are covered as addresses), and
// its PEM.
func testCert(t *testing.T, key any, names []string, from, to time.Time) (*x509.Certificate, string) {
	t.Helper()

	var public any

	switch private := key.(type) {
	case *ecdsa.PrivateKey:
		public = &private.PublicKey
	case *rsa.PrivateKey:
		public = &private.PublicKey
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: names[0]},
		NotBefore: from, NotAfter: to,
	}

	for _, name := range names {
		if ip := net.ParseIP(name); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
		} else {
			template.DNSNames = append(template.DNSNames, name)
		}
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, public, key)
	require.NoError(t, err)

	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)

	return cert, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// one is the chain of a certificate given alone.
func one(cert *x509.Certificate) []*x509.Certificate { return []*x509.Certificate{cert} }

func levelOf(t *testing.T, checks []check, name string) string {
	t.Helper()

	for _, c := range checks {
		if c.Name == name {
			return c.Level
		}
	}

	require.Failf(t, "check not found", "%q in %v", name, checks)

	return ""
}

func TestDepositRefusesAPrivateKeyAndKeepsTheCertificatesAlone(t *testing.T) {
	t.Parallel()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	now := time.Now()
	_, certPEM := testCert(t, key, []string{"mft.example.test"}, now.Add(-time.Hour), now.Add(day))

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))

	_, err = readDeposit(certPEM + keyPEM)
	require.ErrorIs(t, err, ErrHoldsPrivateKey)

	_, err = readDeposit("-----BEGIN EC PRIVATE KEY-----\nAAAA\n-----END EC PRIVATE KEY-----\n" + certPEM)
	require.ErrorIs(t, err, ErrHoldsPrivateKey)

	_, err = readDeposit("not a certificate")
	require.ErrorIs(t, err, certchain.ErrNoCertificate)

	// The causes stay readable for the page, which names the foreign certificate.
	_, first := testCert(t, key, []string{"a.example.test"}, now.Add(-time.Hour), now.Add(day))
	_, second := testCert(t, key, []string{"b.example.test"}, now.Add(-time.Hour), now.Add(day))
	_, third := testCert(t, key, []string{"c.example.test"}, now.Add(-time.Hour), now.Add(day))

	var unrelated *certchain.UnrelatedError

	_, err = readDeposit(first + second + third)
	require.ErrorAs(t, err, &unrelated)

	// A chain holds a few certificates: a text that holds many more is refused
	// before any signature is checked.
	_, err = readDeposit(strings.Repeat(certPEM, 50))
	require.ErrorIs(t, err, certchain.ErrTooManyCertificates)

	// What goes on is the certificates encoded again: nothing else of the text.
	chain, err := readDeposit("some words\n" + certPEM + "\ntrailing words")
	require.NoError(t, err)
	assert.Equal(t, certPEM, chain.PEM())
}

func TestJudgeTheNewCertificateAgainstTheCurrentOne(t *testing.T) {
	t.Parallel()

	now := time.Now()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	names := []string{"mft.example.test", "backup.example.test"}
	current, _ := testCert(t, key, names, now.Add(-300*day), now.Add(20*day))

	t.Run("A renewal for the same key and the same names passes every check", func(t *testing.T) {
		t.Parallel()

		next, _ := testCert(t, key, names, now.Add(-time.Hour), now.Add(200*day))
		verdict := judge(one(current), one(next), RolePresented, now)

		assert.True(t, verdict.SameKey)
		assert.False(t, verdict.Blocked())
		assert.False(t, verdict.ChainOnly, "another certificate")

		for _, name := range []string{checkExpired, checkNames, checkExpiry, checkKeyType, checkStarted} {
			assert.Equal(t, levelOK, levelOf(t, verdict.Checks, name), name)
		}
	})

	t.Run("A certificate that has expired blocks", func(t *testing.T) {
		t.Parallel()

		next, _ := testCert(t, key, names, now.Add(-30*day), now.Add(-day))
		verdict := judge(one(current), one(next), RolePresented, now)

		assert.Equal(t, levelBlock, levelOf(t, verdict.Checks, checkExpired))
		assert.True(t, verdict.Blocked())
	})

	t.Run("Names left, an earlier end and another key type warn", func(t *testing.T) {
		t.Parallel()

		next, _ := testCert(t, rsaKey, names[:1], now.Add(-time.Hour), now.Add(10*day))
		verdict := judge(one(current), one(next), RolePresented, now)

		assert.False(t, verdict.SameKey)
		assert.False(t, verdict.Blocked())
		assert.Equal(t, levelWarn, levelOf(t, verdict.Checks, checkNames))
		assert.Equal(t, []string{"backup.example.test"}, verdict.LostNames)
		assert.Equal(t, levelWarn, levelOf(t, verdict.Checks, checkExpiry))
		assert.Equal(t, levelWarn, levelOf(t, verdict.Checks, checkKeyType))
	})

	t.Run("A wildcard covers the names it stands for", func(t *testing.T) {
		t.Parallel()

		next, _ := testCert(t, other, []string{"*.example.test"}, now.Add(-time.Hour), now.Add(200*day))
		verdict := judge(one(current), one(next), RolePresented, now)

		assert.False(t, verdict.SameKey, "another key of the same type")
		assert.Equal(t, levelOK, levelOf(t, verdict.Checks, checkNames))
		assert.Equal(t, levelOK, levelOf(t, verdict.Checks, checkKeyType))
	})

	t.Run("A certificate not valid yet informs when presented, blocks when trusted", func(t *testing.T) {
		t.Parallel()

		next, _ := testCert(t, key, names, now.Add(5*day), now.Add(200*day))

		presented := judge(one(current), one(next), RolePresented, now)
		assert.Equal(t, levelInfo, levelOf(t, presented.Checks, checkStarted))
		assert.False(t, presented.Blocked())

		trusted := judge(one(current), one(next), RoleTrusted, now)
		assert.Equal(t, levelBlock, levelOf(t, trusted.Checks, checkStarted))
		assert.True(t, trusted.Blocked())
	})

	t.Run("The same certificate given again blocks", func(t *testing.T) {
		t.Parallel()

		verdict := judge(one(current), one(current), RolePresented, now)
		assert.Equal(t, levelBlock, levelOf(t, verdict.Checks, checkSame))
		assert.False(t, verdict.ChainOnly)
	})

	t.Run("The same certificate with other intermediates is an update of its chain", func(t *testing.T) {
		t.Parallel()

		old, _ := testCert(t, other, []string{"Old CA"}, now.Add(-300*day), now.Add(5*day))
		renewed, _ := testCert(t, other, []string{"Old CA"}, now.Add(-day), now.Add(900*day))

		verdict := judge([]*x509.Certificate{current, old}, []*x509.Certificate{current, renewed}, RolePresented, now)

		assert.True(t, verdict.ChainOnly)
		assert.True(t, verdict.SameKey)
		assert.Equal(t, levelOK, levelOf(t, verdict.Checks, checkSame))
		assert.False(t, verdict.Blocked())
		assert.Equal(t, 15*day, verdict.Gain.Round(day), "from the end of the old intermediate to the end of the certificate")
	})

	t.Run("An address of the current certificate left by the new one warns", func(t *testing.T) {
		t.Parallel()

		withIP, _ := testCert(t, key, []string{"mft.example.test", "192.0.2.10", "2001:db8::10"},
			now.Add(-day), now.Add(20*day))
		next, _ := testCert(t, key, []string{"mft.example.test"}, now.Add(-time.Hour), now.Add(200*day))
		verdict := judge(one(withIP), one(next), RolePresented, now)

		assert.Equal(t, levelWarn, levelOf(t, verdict.Checks, checkNames))
		assert.Equal(t, []string{"192.0.2.10", "2001:db8::10"}, verdict.LostNames)

		kept, _ := testCert(t, key, []string{"mft.example.test", "192.0.2.10", "2001:db8::10"}, now.Add(-time.Hour), now.Add(200*day))
		assert.Equal(t, levelOK, levelOf(t, judge(one(withIP), one(kept), RolePresented, now).Checks, checkNames))
	})

	t.Run("A certificate not valid yet is for the product to accept on each object", func(t *testing.T) {
		t.Parallel()

		// The object may hold another certificate that is valid today.
		ended, _ := testCert(t, key, names, now.Add(-300*day), now.Add(-day))
		next, _ := testCert(t, key, names, now.Add(5*day), now.Add(200*day))
		verdict := judge(one(ended), one(next), RolePresented, now)

		assert.Equal(t, levelInfo, levelOf(t, verdict.Checks, checkStarted))

		// An intermediate that ends before the certificate starts refuses it.
		brief, _ := testCert(t, other, []string{"Brief CA"}, now.Add(-day), now.Add(2*day))
		short := judge(one(current), []*x509.Certificate{next, brief}, RolePresented, now)
		assert.Equal(t, levelBlock, levelOf(t, short.Checks, checkExpired))

		authority := judge(one(current), one(next), RoleAuthority, now)
		assert.Equal(t, levelBlock, levelOf(t, authority.Checks, checkStarted))
	})

	t.Run("The intermediates count for the validity and for the end", func(t *testing.T) {
		t.Parallel()

		next, _ := testCert(t, key, names, now.Add(-time.Hour), now.Add(200*day))
		ended, _ := testCert(t, other, []string{"Ended CA"}, now.Add(-300*day), now.Add(-day))
		short, _ := testCert(t, other, []string{"Short CA"}, now.Add(-300*day), now.Add(5*day))
		ahead, _ := testCert(t, other, []string{"New CA"}, now.Add(2*day), now.Add(900*day))

		expired := judge(one(current), []*x509.Certificate{next, ended}, RolePresented, now)
		assert.Equal(t, levelBlock, levelOf(t, expired.Checks, checkExpired))

		sooner := judge(one(current), []*x509.Certificate{next, short}, RolePresented, now)
		assert.Equal(t, levelWarn, levelOf(t, sooner.Checks, checkExpiry))
		assert.Equal(t, -15*day, sooner.Gain.Round(day))

		later := judge([]*x509.Certificate{current, short}, one(next), RolePresented, now)
		assert.Equal(t, levelOK, levelOf(t, later.Checks, checkExpiry))

		// The product verifies the chain when the certificate starts, today
		// at the earliest: an intermediate that starts later refuses it.
		notYet := judge(one(current), []*x509.Certificate{next, ahead}, RolePresented, now)
		assert.Equal(t, levelBlock, levelOf(t, notYet.Checks, checkStarted))

		later2, _ := testCert(t, key, names, now.Add(3*day), now.Add(200*day))
		together := judge(one(current), []*x509.Certificate{later2, ahead}, RolePresented, now)
		assert.Equal(t, levelInfo, levelOf(t, together.Checks, checkStarted), "started when the certificate starts")
	})

	t.Run("The bounds of the validity are part of it, and the same end is not an earlier one", func(t *testing.T) {
		t.Parallel()

		at := now.Truncate(time.Second)
		starting, _ := testCert(t, other, names, at, current.NotAfter)
		ending, _ := testCert(t, other, names, at.Add(-day), at)

		first := judge(one(current), one(starting), RoleTrusted, at)
		assert.Equal(t, levelOK, levelOf(t, first.Checks, checkStarted))
		assert.Equal(t, levelOK, levelOf(t, first.Checks, checkExpiry), "the same end")
		assert.Zero(t, first.Gain)

		last := judge(one(current), one(ending), RoleTrusted, at)
		assert.Equal(t, levelOK, levelOf(t, last.Checks, checkExpired))

	})
}
