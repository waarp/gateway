package protoutils_test

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/protoutils"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/testhelpers"
)

// certOf is a certificate of the pair that signs itself under the given
// common name, for the given names.
func (k *testKeyPair) certOf(t *testing.T, commonName string, names []string, from, to time.Time) string {
	t.Helper()

	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	require.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: commonName},
		DNSNames:     names,
		NotBefore:    from,
		NotAfter:     to,
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, k.key.Public(), k.key)
	require.NoError(t, err)

	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func leafOf(t *testing.T, certPEM string) *x509.Certificate {
	t.Helper()

	leaf := auth.CertificateLeaf(certPEM)
	require.NotNil(t, leaf)

	return leaf
}

func leafOfPair(t *testing.T, pair *testKeyPair, from, to time.Time) *x509.Certificate {
	t.Helper()

	return leafOf(t, pair.cert(t, from, to))
}

// The standing of a certificate says what the TLS layer does of it among the
// certificates of its object, given in the order of their registration.
func TestStandingsOfTheCertificatesOfAnObject(t *testing.T) {
	t.Parallel()

	now := time.Now()
	day := 24 * time.Hour
	ecdsa, rsa := newECDSAKeyPair(t), newRSAKeyPair(t)

	t.Run("A renewal takes over the certificate it replaces", func(t *testing.T) {
		t.Parallel()

		// The one presented started last, and is not the one that ends last.
		leafs := []*x509.Certificate{
			leafOfPair(t, ecdsa, now.Add(-30*day), now.Add(350*day)),
			leafOfPair(t, ecdsa, now.Add(-day), now.Add(300*day)),
			leafOfPair(t, ecdsa, now.Add(10*day), now.Add(400*day)),
			leafOfPair(t, ecdsa, now.Add(-90*day), now.Add(-60*day)),
		}
		want := []protoutils.Standing{
			protoutils.StandingReplaced,
			protoutils.StandingPresented,
			protoutils.StandingUpcoming,
			protoutils.StandingExpired,
		}

		assert.Equal(t, want, protoutils.Standings(leafs, now, protoutils.ServerSide))
		assert.Equal(t, want, protoutils.Standings(leafs, now, protoutils.ClientSide))
	})

	t.Run("Each key type presents its own certificate", func(t *testing.T) {
		t.Parallel()

		leafs := []*x509.Certificate{
			leafOfPair(t, ecdsa, now.Add(-30*day), now.Add(30*day)),
			leafOfPair(t, rsa, now.Add(-day), now.Add(300*day)),
		}

		assert.Equal(t, []protoutils.Standing{
			protoutils.StandingPresented,
			protoutils.StandingPresented,
		}, protoutils.Standings(leafs, now, protoutils.ServerSide))
	})

	t.Run("A key type with no certificate in force presents its first one", func(t *testing.T) {
		t.Parallel()

		leafs := []*x509.Certificate{
			leafOfPair(t, ecdsa, now.Add(-90*day), now.Add(-60*day)),
			leafOfPair(t, ecdsa, now.Add(10*day), now.Add(400*day)),
			leafOfPair(t, rsa, now.Add(-day), now.Add(300*day)),
		}

		assert.Equal(t, []protoutils.Standing{
			protoutils.StandingPresentedForLack,
			protoutils.StandingUpcoming,
			protoutils.StandingPresented,
		}, protoutils.Standings(leafs, now, protoutils.ServerSide))
	})

	t.Run("A certificate that cannot be read has no standing", func(t *testing.T) {
		t.Parallel()

		leafs := []*x509.Certificate{nil, leafOfPair(t, ecdsa, now.Add(-day), now.Add(day))}

		assert.Equal(t, []protoutils.Standing{
			protoutils.StandingUnknown,
			protoutils.StandingPresented,
		}, protoutils.Standings(leafs, now, protoutils.ServerSide))
	})

	t.Run("The same certificate registered twice is presented twice", func(t *testing.T) {
		t.Parallel()

		leaf := leafOfPair(t, ecdsa, now.Add(-day), now.Add(day))

		assert.Equal(t, []protoutils.Standing{
			protoutils.StandingPresented,
			protoutils.StandingPresented,
		}, protoutils.Standings([]*x509.Certificate{leaf, leaf}, now, protoutils.ServerSide))
	})

	t.Run("A server still presents a certificate for the names the recent one leaves", func(t *testing.T) {
		t.Parallel()

		leafs := []*x509.Certificate{
			leafOf(t, ecdsa.certOf(t, "a", []string{"localhost", "public.example.test"}, now.Add(-30*day), now.Add(30*day))),
			leafOf(t, ecdsa.certOf(t, "a", []string{"localhost"}, now.Add(-day), now.Add(300*day))),
		}

		assert.Equal(t, []protoutils.Standing{
			protoutils.StandingAlternate,
			protoutils.StandingPresented,
		}, protoutils.Standings(leafs, now, protoutils.ServerSide))

		// A client is not asked for a name.
		assert.Equal(t, []protoutils.Standing{
			protoutils.StandingReplaced,
			protoutils.StandingPresented,
		}, protoutils.Standings(leafs, now, protoutils.ClientSide))
	})

	t.Run("The certificates that come before one replace it together", func(t *testing.T) {
		t.Parallel()

		// The oldest covers a name the most recent leaves, and the second covers.
		leafs := []*x509.Certificate{
			leafOf(t, ecdsa.certOf(t, "a", []string{"y.example.test"}, now.Add(-30*day), now.Add(30*day))),
			leafOf(t, ecdsa.certOf(t, "a", []string{"x.example.test", "y.example.test"}, now.Add(-10*day), now.Add(60*day))),
			leafOf(t, ecdsa.certOf(t, "a", []string{"x.example.test"}, now.Add(-day), now.Add(300*day))),
		}

		assert.Equal(t, []protoutils.Standing{
			protoutils.StandingReplaced,
			protoutils.StandingAlternate,
			protoutils.StandingPresented,
		}, protoutils.Standings(leafs, now, protoutils.ServerSide))

		// The same with issuers, on the side of a client.
		leafs = []*x509.Certificate{
			leafOf(t, ecdsa.certOf(t, "former issuer", nil, now.Add(-30*day), now.Add(30*day))),
			leafOf(t, ecdsa.certOf(t, "former issuer", nil, now.Add(-10*day), now.Add(60*day))),
			leafOf(t, ecdsa.certOf(t, "new issuer", nil, now.Add(-day), now.Add(300*day))),
		}

		assert.Equal(t, []protoutils.Standing{
			protoutils.StandingReplaced,
			protoutils.StandingAlternate,
			protoutils.StandingPresented,
		}, protoutils.Standings(leafs, now, protoutils.ClientSide))
	})

	t.Run("A recent certificate that covers the names with a wildcard replaces", func(t *testing.T) {
		t.Parallel()

		leafs := []*x509.Certificate{
			leafOf(t, ecdsa.certOf(t, "a", []string{"mft.example.test"}, now.Add(-30*day), now.Add(30*day))),
			leafOf(t, ecdsa.certOf(t, "a", []string{"*.example.test"}, now.Add(-day), now.Add(300*day))),
		}

		assert.Equal(t, []protoutils.Standing{
			protoutils.StandingReplaced,
			protoutils.StandingPresented,
		}, protoutils.Standings(leafs, now, protoutils.ServerSide))
	})

	t.Run("A client still presents a certificate of another issuer", func(t *testing.T) {
		t.Parallel()

		leafs := []*x509.Certificate{
			leafOf(t, ecdsa.certOf(t, "former issuer", []string{"localhost"}, now.Add(-30*day), now.Add(30*day))),
			leafOf(t, ecdsa.certOf(t, "new issuer", []string{"localhost"}, now.Add(-day), now.Add(300*day))),
		}

		assert.Equal(t, []protoutils.Standing{
			protoutils.StandingAlternate,
			protoutils.StandingPresented,
		}, protoutils.Standings(leafs, now, protoutils.ClientSide))

		// A server is asked for a name, whoever issued the certificate.
		assert.Equal(t, []protoutils.Standing{
			protoutils.StandingReplaced,
			protoutils.StandingPresented,
		}, protoutils.Standings(leafs, now, protoutils.ServerSide))
	})

	assert.Empty(t, protoutils.Standings(nil, now, protoutils.ServerSide))
}

// The standings follow what a server presents in a real handshake: the one
// said presented to a client that asks for no name, and the one said still
// presented to a client that asks for a name it alone covers.
func TestStandingsNameTheCertificateTheServerPresents(t *testing.T) {
	t.Parallel()

	now := time.Now()
	day := 24 * time.Hour
	pair := newECDSAKeyPair(t)
	server := newTestTLSServer(t)

	// The certificate presented starts last; the one that ends last is another.
	names := [][]string{{"localhost", "public.example.test"}, {"localhost"}, {"localhost"}}
	froms := []time.Time{now.Add(-30 * day), now.Add(-2 * day), now.Add(-10 * day)}
	tos := []time.Time{now.Add(30 * day), now.Add(200 * day), now.Add(300 * day)}
	leafs := make([]*x509.Certificate, len(froms))

	for i := range froms {
		certPEM := pair.certOf(t, "localhost", names[i], froms[i], tos[i])
		leafs[i] = leafOf(t, certPEM)

		require.NoError(t, server.db.Insert(&model.Credential{
			LocalAgentID: server.agent.NullableID(), Name: string(rune('a' + i)), Type: auth.TLSCertificate,
			Value: certPEM, Value2: pair.keyPEM,
		}).Run())
	}

	standings := protoutils.Standings(leafs, now, protoutils.ServerSide)
	assert.Equal(t, []protoutils.Standing{
		protoutils.StandingAlternate, protoutils.StandingPresented, protoutils.StandingReplaced,
	}, standings)

	presented := slices.Index(standings, protoutils.StandingPresented)
	require.GreaterOrEqual(t, presented, 0)
	assert.Equal(t, utc(tos[presented]), server.presented(t, &tls.Config{}))

	// presented sets the name the client asks for after the configuration is
	// given: the handshake below is made by hand.
	alternate := slices.Index(standings, protoutils.StandingAlternate)
	require.GreaterOrEqual(t, alternate, 0)
	assert.Equal(t, utc(tos[alternate]), server.presentedFor(t, "public.example.test"))
}

// presentedFor is the end of the certificate the server presents to a client
// that asks for the given name, in a real handshake.
func (s *testTLSServer) presentedFor(t *testing.T, name string) time.Time {
	t.Helper()

	server := protoutils.GetServerTLSConfig(s.db, testhelpers.GetTestLogger(t), s.agent.ID)
	client := &tls.Config{
		ServerName:         name,
		InsecureSkipVerify: true, //nolint:gosec // the test reads the certificate presented, it trusts nothing
	}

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
