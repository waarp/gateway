package protoutils_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/protoutils"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/testhelpers"
)

const (
	testDay  = 24 * time.Hour
	testYear = 365 * testDay
	rsaBits  = 2048
)

// testKeyPair is a key and the certificates made for it: one key signs
// several, so that a test changes the dates of a certificate already stored.
type testKeyPair struct {
	key    crypto.Signer
	keyPEM string
}

func newTestKeyPair(t *testing.T, key crypto.Signer, err error) *testKeyPair {
	t.Helper()
	require.NoError(t, err)

	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	return &testKeyPair{
		key:    key,
		keyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
	}
}

func newECDSAKeyPair(t *testing.T) *testKeyPair {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)

	return newTestKeyPair(t, key, err)
}

func newRSAKeyPair(t *testing.T) *testKeyPair {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, rsaBits)

	return newTestKeyPair(t, key, err)
}

// cert is a self-signed certificate for localhost, valid between the two
// dates, as a server and as a client.
func (k *testKeyPair) cert(t *testing.T, from, to time.Time) string {
	t.Helper()

	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	require.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "localhost"},
		DNSNames:     []string{"localhost"},
		NotBefore:    from,
		NotAfter:     to,
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, k.key.Public(), k.key)
	require.NoError(t, err)

	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// testTLSServer is a server and the certificates registered for it, by name.
type testTLSServer struct {
	db    *database.DB
	agent *model.LocalAgent
}

func newTestTLSServer(t *testing.T) *testTLSServer {
	t.Helper()

	db := dbtest.TestDatabase(t)
	agent := &model.LocalAgent{
		Name: "server", Protocol: testProtocol, Address: types.Addr("localhost", 0),
	}
	require.NoError(t, db.Insert(agent).Run())

	return &testTLSServer{db: db, agent: agent}
}

// register stores a certificate valid since yesterday.
func (s *testTLSServer) register(t *testing.T, name string, pair *testKeyPair, to time.Time) {
	t.Helper()

	cred := &model.Credential{
		LocalAgentID: s.agent.NullableID(), Name: name, Type: auth.TLSCertificate,
		Value: pair.cert(t, time.Now().Add(-testDay), to), Value2: pair.keyPEM,
	}
	require.NoError(t, s.db.Insert(cred).Run())
}

// expire gives a stored certificate, for the same key, dates that have
// passed: the registration refuses them.
func (s *testTLSServer) expire(t *testing.T, name string, pair *testKeyPair, to time.Time) {
	t.Helper()

	require.NoError(t, s.db.Exec("UPDATE credentials SET value=? WHERE name=?",
		pair.cert(t, to.Add(-testDay), to), name))
}

func (s *testTLSServer) certificates(t *testing.T) []time.Time {
	t.Helper()

	certs, err := protoutils.GetServerCertificates(s.db, testhelpers.GetTestLogger(t), s.agent)
	require.NoError(t, err)

	ends := make([]time.Time, len(certs))
	for i := range certs {
		ends[i] = certs[i].Leaf.NotAfter
	}

	return ends
}

// presented is the end of the certificate the server presents to a client, in
// a real handshake. The client checks nothing: an expired certificate is read
// as any other.
func (s *testTLSServer) presented(t *testing.T, client *tls.Config) time.Time {
	t.Helper()

	server := protoutils.GetServerTLSConfig(s.db, testhelpers.GetTestLogger(t), s.agent.ID)
	client.InsecureSkipVerify = true //nolint:gosec // the test reads the certificate presented, it trusts nothing
	client.ServerName = "localhost"

	serverSide, clientSide := net.Pipe()

	t.Cleanup(func() {
		_ = serverSide.Close() //nolint:errcheck // nothing to do of a pipe that fails to close
		_ = clientSide.Close() //nolint:errcheck // nothing to do of a pipe that fails to close
	})

	done := make(chan error, 1)
	go func() { done <- tls.Server(serverSide, server).HandshakeContext(t.Context()) }()

	conn := tls.Client(clientSide, client)
	require.NoError(t, conn.HandshakeContext(t.Context()))
	require.NoError(t, <-done)

	return conn.ConnectionState().PeerCertificates[0].NotAfter
}

func utc(moment time.Time) time.Time { return moment.UTC().Truncate(time.Second) }

// A server with one certificate presents it, expired or not.
func TestServerWithOneCertificatePresentsIt(t *testing.T) {
	t.Parallel()

	server := newTestTLSServer(t)
	now := time.Now()
	only := newECDSAKeyPair(t)

	server.register(t, "only", only, now.Add(testDay))
	assert.Equal(t, utc(now.Add(testDay)), server.presented(t, &tls.Config{MinVersion: tls.VersionTLS12}))

	server.expire(t, "only", only, now.Add(-time.Hour))
	assert.Equal(t, utc(now.Add(-time.Hour)), server.presented(t, &tls.Config{MinVersion: tls.VersionTLS12}))
}

// Certificates that are all valid, or all expired, keep the order of their
// registration.
func TestServerCertificatesKeepTheOrderOfRegistration(t *testing.T) {
	t.Parallel()

	server := newTestTLSServer(t)
	now := time.Now()
	first, second := newECDSAKeyPair(t), newECDSAKeyPair(t)

	server.register(t, "first", first, now.Add(testDay))
	server.register(t, "second", second, now.Add(testYear))
	assert.Equal(t, []time.Time{utc(now.Add(testDay)), utc(now.Add(testYear))}, server.certificates(t))

	server.expire(t, "first", first, now.Add(-time.Hour))
	server.expire(t, "second", second, now.Add(-2*time.Hour))
	assert.Equal(t, []time.Time{utc(now.Add(-time.Hour)), utc(now.Add(-2 * time.Hour))}, server.certificates(t),
		"none is valid: the choice does not change")
}

// Certificates of different key types are chosen by what the peer supports,
// whatever the order of their registration.
func TestServerPresentsTheKeyTypeThePeerSupports(t *testing.T) {
	t.Parallel()

	server := newTestTLSServer(t)
	now := time.Now()

	server.register(t, "rsa", newRSAKeyPair(t), now.Add(testDay))
	server.register(t, "ecdsa", newECDSAKeyPair(t), now.Add(testYear))

	onlyRSA := &tls.Config{
		MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12,
		CipherSuites: []uint16{tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256},
	}
	onlyECDSA := &tls.Config{
		MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12,
		CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256},
	}

	assert.Equal(t, utc(now.Add(testDay)), server.presented(t, onlyRSA))
	assert.Equal(t, utc(now.Add(testYear)), server.presented(t, onlyECDSA))
}

// The next certificate registered first stays the one presented when the
// second expires.
func TestServerKeepsItsFirstCertificateWhenALaterOneExpires(t *testing.T) {
	t.Parallel()

	server := newTestTLSServer(t)
	now := time.Now()
	next, current := newECDSAKeyPair(t), newECDSAKeyPair(t)

	server.register(t, "next", next, now.Add(testYear))
	server.register(t, "current", current, now.Add(testDay))
	server.expire(t, "current", current, now.Add(-time.Hour))

	assert.Equal(t, utc(now.Add(testYear)), server.presented(t, &tls.Config{MinVersion: tls.VersionTLS12}))
}

func clientCredentials(t *testing.T, pairs []*testKeyPair, froms, tos []time.Time) []*model.Credential {
	t.Helper()

	creds := make([]*model.Credential, len(pairs))
	for i, pair := range pairs {
		creds[i] = &model.Credential{
			Name: "cert", Type: auth.TLSCertificate,
			Value: pair.cert(t, froms[i], tos[i]), Value2: pair.keyPEM,
		}
	}

	return creds
}

// clientPresents is the end of the certificate a remote account presents to
// a server that asks for one with the given signature schemes.
func clientPresents(t *testing.T, creds []*model.Credential, schemes ...tls.SignatureScheme) time.Time {
	t.Helper()

	partner := &model.RemoteAgent{Name: "partner", Address: types.Addr("localhost", 0)}

	conf, err := protoutils.GetClientTLSConf(testhelpers.GetTestLogger(t), partner, &model.Client{}, nil, creds, nil)
	require.NoError(t, err)

	presented, err := conf.GetClientCertificate(&tls.CertificateRequestInfo{
		SignatureSchemes: schemes, Version: tls.VersionTLS13,
	})
	require.NoError(t, err)
	require.NotEmpty(t, presented.Certificate, "a certificate is presented")

	leaf, err := x509.ParseCertificate(presented.Certificate[0])
	require.NoError(t, err)

	return leaf.NotAfter
}

// A remote account presents the first certificate the server supports, and
// its first one when the server supports none.
func TestClientPresentsTheCertificateTheServerSupports(t *testing.T) {
	t.Parallel()

	now := time.Now()
	past := []time.Time{now.Add(-testDay), now.Add(-testDay)}
	creds := clientCredentials(t, []*testKeyPair{newRSAKeyPair(t), newECDSAKeyPair(t)},
		past, []time.Time{now.Add(testDay), now.Add(testYear)})

	assert.Equal(t, utc(now.Add(testYear)), clientPresents(t, creds, tls.ECDSAWithP256AndSHA256))
	assert.Equal(t, utc(now.Add(testDay)), clientPresents(t, creds, tls.PSSWithSHA256))
	assert.Equal(t, utc(now.Add(testDay)), clientPresents(t, creds, tls.Ed25519),
		"none is supported: the first one, and the server decides")
}

// A server that holds its current certificate and the next one presents the
// current one until it expires, then the next one, at the first connection
// that follows: the order of registration decides among the valid ones only.
func TestServerPresentsTheValidCertificate(t *testing.T) {
	t.Parallel()

	server := newTestTLSServer(t)
	now := time.Now()
	current, next, other := newECDSAKeyPair(t), newECDSAKeyPair(t), newECDSAKeyPair(t)
	client := func() *tls.Config { return &tls.Config{MinVersion: tls.VersionTLS12} }

	server.register(t, "current", current, now.Add(testDay))
	server.register(t, "next", next, now.Add(testYear))
	server.register(t, "other", other, now.Add(2*testYear))
	assert.Equal(t, utc(now.Add(testDay)), server.presented(t, client()), "all valid: the first registered")

	server.expire(t, "current", current, now.Add(-time.Hour))
	assert.Equal(t, utc(now.Add(testYear)), server.presented(t, client()), "the first one that is valid")
	assert.Equal(t,
		[]time.Time{utc(now.Add(testYear)), utc(now.Add(2 * testYear)), utc(now.Add(-time.Hour))},
		server.certificates(t), "the valid ones in their order, then the expired one")
}

// A valid certificate takes over an expired one of the same key type, a valid
// one of another type being registered first.
func TestServerPresentsTheValidCertificateOfAKeyType(t *testing.T) {
	t.Parallel()

	server := newTestTLSServer(t)
	now := time.Now()
	expired := newECDSAKeyPair(t)

	server.register(t, "rsa", newRSAKeyPair(t), now.Add(testDay))
	server.register(t, "ecdsa-current", expired, now.Add(testDay))
	server.register(t, "ecdsa-next", newECDSAKeyPair(t), now.Add(testYear))
	server.expire(t, "ecdsa-current", expired, now.Add(-time.Hour))

	onlyECDSA := &tls.Config{
		MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12,
		CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256},
	}
	assert.Equal(t, utc(now.Add(testYear)), server.presented(t, onlyECDSA))
}

// A remote account that holds its current certificate and the next one
// presents the one that is valid, to a server that supports both and to one
// that supports none.
func TestClientPresentsTheValidCertificate(t *testing.T) {
	t.Parallel()

	now := time.Now()
	past := []time.Time{now.Add(-testDay), now.Add(-testDay)}
	creds := clientCredentials(t, []*testKeyPair{newECDSAKeyPair(t), newECDSAKeyPair(t)},
		past, []time.Time{now.Add(-time.Hour), now.Add(testYear)})

	assert.Equal(t, utc(now.Add(testYear)), clientPresents(t, creds, tls.ECDSAWithP256AndSHA256))
	assert.Equal(t, utc(now.Add(testYear)), clientPresents(t, creds, tls.Ed25519))
}

// A certificate whose validity has not started is not presented before one
// that is valid.
func TestClientSkipsACertificateNotValidYet(t *testing.T) {
	t.Parallel()

	now := time.Now()
	creds := clientCredentials(t, []*testKeyPair{newECDSAKeyPair(t), newECDSAKeyPair(t)},
		[]time.Time{now.Add(time.Hour), now.Add(-testDay)},
		[]time.Time{now.Add(2 * testYear), now.Add(testYear)})

	assert.Equal(t, utc(now.Add(testYear)), clientPresents(t, creds, tls.ECDSAWithP256AndSHA256))
}
