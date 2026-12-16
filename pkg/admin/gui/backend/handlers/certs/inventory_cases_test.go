package certs_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certs"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
)

// signed makes a certificate valid for the given time from now, signed by its
// parent (itself without one), and returns it with its key.
func signed(t *testing.T, tmpl, parent *x509.Certificate, parentKey *ecdsa.PrivateKey, lifetime time.Duration,
) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	tmpl.NotBefore, tmpl.NotAfter = time.Now().Add(-time.Hour), time.Now().Add(lifetime)
	if parent == nil {
		parent, parentKey = tmpl, key
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, parentKey)
	require.NoError(t, err)

	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)

	return cert, key
}

func pemOf(certificates ...*x509.Certificate) string {
	var text []byte
	for _, cert := range certificates {
		text = append(text, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})...)
	}

	return string(text)
}

// A chain ends when the first of its certificates ends: a leaf valid for
// months behind an intermediate about to expire is about to fail.
func TestAChainExpiresWithItsNearestCertificate(t *testing.T) {
	fix := newFixture(t)

	root, rootKey := signed(t, &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Racine de test"},
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}, nil, nil, 400*day)
	inter, interKey := signed(t, &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Intermédiaire de test"},
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}, root, rootKey, 5*day)
	leaf, leafKey := signed(t, &x509.Certificate{
		SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "chaine.exemple.test"},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}, inter, interKey, 200*day)

	keyDER, err := x509.MarshalECPrivateKey(leafKey)
	require.NoError(t, err)

	require.NoError(t, fix.db.Insert(&model.Authority{
		Name: "racine-de-test", Type: auth.AuthorityTLS, PublicIdentity: pemOf(root),
	}).Run())

	server := &model.LocalAgent{Name: "srv-chaine", Protocol: "https", Address: types.Addr("127.0.0.1", 8450)}
	require.NoError(t, fix.db.Insert(server).Run())
	require.NoError(t, fix.db.Insert(&model.Credential{
		LocalAgentID: server.NullableID(), Name: "cert", Type: auth.TLSCertificate, Value: pemOf(leaf, inter),
		Value2: string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})),
	}).Run())

	list, err := certs.Read(fix.db)
	require.NoError(t, err)

	chained := find(t, list, "chaine.exemple.test")
	require.Len(t, chained.Uses, 1)
	require.Len(t, chained.Uses[0].Chain, 2)
	assert.WithinDuration(t, inter.NotAfter, chained.Expires, time.Second, "the intermediate ends first")
	assert.Equal(t, certs.StateSoon, chained.State(time.Now()))
	assert.Equal(t, "chaine.exemple.test", list[0].Subject, "sorted on the end of the chain, the nearest first")
}

// The same certificate is counted once per role: presented by the gateway and
// trusted from a partner are two things to renew, by two parties.
func TestTheSameCertificateInTwoRolesIsTwoEntries(t *testing.T) {
	fix := newFixture(t)

	partner := &model.RemoteAgent{Name: "miroir", Protocol: "https", Address: types.Addr("127.0.0.1", 6444)}
	require.NoError(t, fix.db.Insert(partner).Run())
	require.NoError(t, fix.db.Insert(&model.Credential{
		RemoteAgentID: partner.NullableID(), Name: "confiance", Type: auth.TLSTrustedCertificate, Value: fix.shared,
	}).Run())

	list, err := certs.Read(fix.db)
	require.NoError(t, err)

	var roles []string

	for i := range list {
		if list[i].Subject == "mft.exemple.test" {
			roles = append(roles, list[i].Role)
		}
	}

	assert.ElementsMatch(t, []string{certs.RolePresented, certs.RoleTrusted}, roles)
}

// A certificate recorded on a local account names the account and its server.
func TestACertificateOfALocalAccount(t *testing.T) {
	fix := newFixture(t)

	var server model.LocalAgent
	require.NoError(t, fix.db.Get(&server, "name=?", "srv-https").Run())

	account := &model.LocalAccount{LocalAgentID: server.ID, Login: "logi-b"}
	require.NoError(t, fix.db.Insert(account).Run())

	cert, _ := certPEM(t, "logi-b", 45*day)
	require.NoError(t, fix.db.Insert(&model.Credential{
		LocalAccountID: account.NullableID(), Name: "client", Type: auth.TLSTrustedCertificate, Value: cert,
	}).Run())

	list, err := certs.Read(fix.db)
	require.NoError(t, err)

	held := find(t, list, "logi-b")
	require.Len(t, held.Uses, 1)

	use := held.Uses[0]
	assert.Equal(t, certs.KindLocalAccount, use.Kind)
	assert.Equal(t, "logi-b", use.Name)
	assert.Equal(t, "srv-https", use.Holder)
	assert.Equal(t, server.ID, use.HolderID)
	assert.Equal(t, "https", use.Protocol)
	assert.Equal(t, "client", use.CredName)
	assert.NotZero(t, use.CredID)

	// A local account is seen with the right on the servers.
	for _, seen := range certs.Visible(list, model.PermPartnersRead|model.PermAdminRead) {
		assert.NotEqual(t, "logi-b", seen.Subject)
	}

	assert.Len(t, find(t, certs.Visible(list, model.PermServersRead), "logi-b").Uses, 1)
}

// Listing the certificates needs no private key: one the base cannot decipher
// does not prevent reading the certificate it goes with.
func TestReadingTheCertificatesDeciphersNoKey(t *testing.T) {
	fix := newFixture(t)

	require.NoError(t, fix.db.Exec("UPDATE credentials SET value2=? WHERE type=?",
		"not-a-ciphered-key", auth.TLSCertificate))

	var creds model.Credentials
	require.Error(t, fix.db.Select(&creds).Where("type=?", auth.TLSCertificate).Run(), "the model deciphers the key")

	list, err := certs.Read(fix.db)
	require.NoError(t, err)
	assert.Len(t, list, 3)
}

// Two instances may share a database: the certificates of the other one are
// not this node's, and do not prevent reading its own.
func TestTheCertificatesOfAnotherInstanceAreLeftAside(t *testing.T) {
	fix := newFixture(t)

	own := fix.db.Config.GatewayName
	fix.db.Config.GatewayName = "autre-instance"

	t.Cleanup(func() { fix.db.Config.GatewayName = own })

	foreign := &model.LocalAgent{Name: "srv-autre", Protocol: "https", Address: types.Addr("127.0.0.1", 8460)}
	require.NoError(t, fix.db.Insert(foreign).Run())

	cert, key := certPEM(t, "autre.exemple.test", 3*day)
	require.NoError(t, fix.db.Insert(&model.Credential{
		LocalAgentID: foreign.NullableID(), Name: "cert", Type: auth.TLSCertificate, Value: cert, Value2: key,
	}).Run())

	fix.db.Config.GatewayName = own

	list, err := certs.Read(fix.db)
	require.NoError(t, err)

	for i := range list {
		assert.NotEqual(t, "autre.exemple.test", list[i].Subject)
	}

	assert.Len(t, list, 3)
}

// Nor does it need the password of a server: one the base cannot decipher
// does not prevent reading the certificates of that server.
func TestReadingTheCertificatesDeciphersNoServerPassword(t *testing.T) {
	fix := newFixture(t)

	require.NoError(t, fix.db.Exec("UPDATE local_agents SET protocol=?, proto_config=? WHERE name=?",
		"r66-tls", `{"serverLogin":"srv","serverPassword":"not-a-ciphered-password"}`, "srv-https"))

	var servers model.LocalAgents
	require.Error(t, fix.db.Select(&servers).Run(), "the model deciphers the password")

	list, err := certs.Read(fix.db)
	require.NoError(t, err)
	assert.Len(t, list, 3)
}
