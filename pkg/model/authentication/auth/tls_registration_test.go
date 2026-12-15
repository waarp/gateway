package auth_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/modeltest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
)

const (
	regProtocol = "registration-proto"
	regDay      = 24 * time.Hour
)

// regSigner is a certificate that signs others, with its key.
type regSigner struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  string
}

// regCert makes a certificate valid between the two dates: an authority when
// isCA, a certificate for localhost otherwise; self-signed without a parent.
func regCert(t *testing.T, parent *regSigner, isCA bool, from, to time.Time) *regSigner {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	require.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "localhost", SerialNumber: serial.String()},
		NotBefore:    from,
		NotAfter:     to,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}

	if isCA {
		template.IsCA = true
		template.BasicConstraintsValid = true
		template.KeyUsage = x509.KeyUsageCertSign
	} else {
		template.DNSNames = []string{"localhost"}
	}

	issuer, issuerKey := template, key
	if parent != nil {
		issuer, issuerKey = parent.cert, parent.key
	}

	der, err := x509.CreateCertificate(rand.Reader, template, issuer, &key.PublicKey, issuerKey)
	require.NoError(t, err)

	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)

	return &regSigner{
		cert: cert, key: key,
		pem: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
	}
}

func (s *regSigner) keyPEM(t *testing.T) string {
	t.Helper()

	der, err := x509.MarshalPKCS8PrivateKey(s.key)
	require.NoError(t, err)

	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// regServer is a server and what registers its certificates.
type regServer struct {
	db    *database.DB
	agent *model.LocalAgent
}

// The protocols are a table of the whole program: the tests, which run in
// parallel, register theirs once.
//
//nolint:gochecknoglobals // a sync.Once is a global by nature
var regProtocolOnce sync.Once

func newRegServer(t *testing.T) *regServer {
	t.Helper()
	regProtocolOnce.Do(func() { modeltest.AddDummyProtoConfig(regProtocol) })

	db := dbtest.TestDatabase(t)
	agent := &model.LocalAgent{Name: "server", Protocol: regProtocol, Address: types.Addr("localhost", 1234)}
	require.NoError(t, db.Insert(agent).Run())

	return &regServer{db: db, agent: agent}
}

// credential is a certificate of the server, with the chain that follows it.
func (s *regServer) credential(t *testing.T, name string, leaf *regSigner, chain ...*regSigner) *model.Credential {
	t.Helper()

	value := leaf.pem
	for _, link := range chain {
		value += link.pem
	}

	return &model.Credential{
		LocalAgentID: s.agent.NullableID(), Name: name, Type: auth.TLSCertificate,
		Value: value, Value2: leaf.keyPEM(t),
	}
}

func (s *regServer) trust(t *testing.T, root *regSigner) {
	t.Helper()

	require.NoError(t, s.db.Insert(&model.Authority{
		Name: "root", Type: auth.AuthorityTLS, PublicIdentity: root.pem,
	}).Run())
}

// selfSigned is a certificate of the server signed by itself, valid between
// the two delays from now.
func (s *regServer) selfSigned(t *testing.T, name string, from, to time.Duration) *model.Credential {
	t.Helper()

	now := time.Now()

	return s.credential(t, name, regCert(t, nil, false, now.Add(from), now.Add(to)))
}

// A certificate that has expired is refused, alone and beside a valid one.
func TestRegistrationRefusesAnExpiredCertificate(t *testing.T) {
	t.Parallel()

	server := newRegServer(t)
	require.Error(t, server.db.Insert(server.selfSigned(t, "expired", -30*regDay, -regDay)).Run())

	require.NoError(t, server.db.Insert(server.selfSigned(t, "current", -regDay, 5*regDay)).Run())
	require.Error(t, server.db.Insert(server.selfSigned(t, "expired", -30*regDay, -regDay)).Run())
}

// A certificate whose validity starts later is refused on an object that
// holds no certificate, and when it replaces in place the only valid one.
func TestRegistrationRefusesACertificateNotValidYetWithoutAValidOne(t *testing.T) {
	t.Parallel()

	server := newRegServer(t)
	require.Error(t, server.db.Insert(server.selfSigned(t, "next", 10*regDay, 400*regDay)).Run())

	current := server.selfSigned(t, "current", -regDay, 5*regDay)
	require.NoError(t, server.db.Insert(current).Run())

	next := server.selfSigned(t, "next", 10*regDay, 400*regDay)
	current.Value, current.Value2 = next.Value, next.Value2
	require.Error(t, server.db.Update(current).Run())
}

// A chain is refused when one of its certificates is not valid while the
// certificate it ends with is.
func TestRegistrationRefusesAChainThatDoesNotHold(t *testing.T) {
	t.Parallel()

	now := time.Now()
	server := newRegServer(t)
	root := regCert(t, nil, true, now.Add(-400*regDay), now.Add(4000*regDay))
	server.trust(t, root)
	require.NoError(t, server.db.Insert(server.selfSigned(t, "current", -regDay, 5*regDay)).Run())

	insert := func(name string, leaf, intermediate *regSigner) error {
		return server.db.Insert(server.credential(t, name, leaf, intermediate)).Run()
	}

	expired := regCert(t, root, true, now.Add(-400*regDay), now.Add(-regDay))
	require.Error(t, insert("valid-leaf", regCert(t, expired, false, now.Add(-30*regDay), now.Add(300*regDay)), expired),
		"a valid certificate whose intermediate has expired")

	short := regCert(t, root, true, now.Add(-400*regDay), now.Add(5*regDay))
	require.Error(t, insert("late-leaf", regCert(t, short, false, now.Add(10*regDay), now.Add(300*regDay)), short),
		"an intermediate that expires before the certificate starts")
}
