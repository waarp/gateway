package certs_test

import (
	"crypto"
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
	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
	_ "code.waarp.fr/apps/gateway/gateway/pkg/protocols" // registers the protocols the model validates
)

const day = 24 * time.Hour

// certPEM makes a self-signed certificate for a name, valid for the given
// time from now, and its key, both in PEM.
// The certificates of the tests were issued two years ago, unless a test
// says otherwise: the thresholds stand as they are set, whatever the time a
// certificate has left.
const issuedAgo = 730 * day

func certPEM(t *testing.T, name string, lifetime time.Duration) (cert, key string) {
	t.Helper()

	return datedPEM(t, name, time.Now().Add(-issuedAgo), time.Now().Add(lifetime))
}

// datedPEM makes a self-signed certificate for a name, valid between two
// moments, and its key, both in PEM.
func datedPEM(t *testing.T, name string, from, to time.Time, covered ...string) (cert, key string) {
	t.Helper()

	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	return signedBy(t, private, name, from, to, covered...)
}

// signedBy makes the certificate of a key that signs itself. It covers its
// own name, unless other names are given.
func signedBy(t *testing.T, private crypto.Signer, name string, from, to time.Time, covered ...string,
) (cert, key string) {
	t.Helper()

	if len(covered) == 0 {
		covered = []string{name}
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name},
		NotBefore: from, NotAfter: to,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		DNSNames:    covered,
		// The model checks a certificate against the address of its holder.
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, private.Public(), private)
	require.NoError(t, err)

	keyDER, err := x509.MarshalPKCS8PrivateKey(private)
	require.NoError(t, err)

	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
}

// fixture is a node with a certificate shared by two servers and a remote
// account, the certificate of a partner, and an authority.
type fixture struct {
	db                         *database.DB
	shared, partner, authority string // the certificates, in PEM
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	fix := &fixture{db: dbtest.TestDatabase(t)}
	insert := func(bean database.InsertBean) {
		t.Helper()
		require.NoError(t, fix.db.Insert(bean).Run())
	}

	https := &model.LocalAgent{Name: "srv-https", Protocol: "https", Address: types.Addr("127.0.0.1", 8443)}
	insert(https)

	webdav := &model.LocalAgent{Name: "srv-webdav", Protocol: "webdav-tls", Address: types.Addr("127.0.0.1", 8444)}
	insert(webdav)

	bank := &model.RemoteAgent{Name: "banque-a", Protocol: "https", Address: types.Addr("127.0.0.1", 6443)}
	insert(bank)

	ours := &model.RemoteAccount{RemoteAgentID: bank.ID, Login: "gw-prod"}
	insert(ours)

	var sharedKey string

	fix.shared, sharedKey = certPEM(t, "mft.exemple.test", 12*day)
	insert(&model.Credential{
		LocalAgentID: https.NullableID(), Name: "cert", Type: auth.TLSCertificate, Value: fix.shared, Value2: sharedKey,
	})
	insert(&model.Credential{
		LocalAgentID: webdav.NullableID(), Name: "cert", Type: auth.TLSCertificate, Value: fix.shared, Value2: sharedKey,
	})
	insert(&model.Credential{
		RemoteAccountID: ours.NullableID(), Name: "cert", Type: auth.TLSCertificate, Value: fix.shared, Value2: sharedKey,
	})

	fix.partner, _ = certPEM(t, "banque-a.exemple.test", 60*day)
	insert(&model.Credential{
		RemoteAgentID: bank.NullableID(), Name: "confiance", Type: auth.TLSTrustedCertificate, Value: fix.partner,
	})

	fix.authority, _ = certPEM(t, "ac-interne", 400*day)
	insert(&model.Authority{Name: "ac-interne", Type: auth.AuthorityTLS, PublicIdentity: fix.authority})

	return fix
}

func find(t *testing.T, list []certs.Certificate, subject string) certs.Certificate {
	t.Helper()

	for i := range list {
		if list[i].Subject == subject {
			return list[i]
		}
	}

	require.Failf(t, "certificate not found", "subject %q", subject)

	return certs.Certificate{}
}

func TestReadGroupsByCertificate(t *testing.T) {
	fix := newFixture(t)

	list, err := certs.Read(fix.db)
	require.NoError(t, err)
	require.Len(t, list, 3, "one entry per certificate, whatever the number of objects that hold it")

	shared := find(t, list, "mft.exemple.test")
	assert.Equal(t, certs.RolePresented, shared.Role)
	require.Len(t, shared.Uses, 3)

	// The uses are sorted: the servers by name, then the account.
	assert.Equal(t, certs.KindServer, shared.Uses[0].Kind)
	assert.Equal(t, "srv-https", shared.Uses[0].Name)
	assert.Equal(t, "https", shared.Uses[0].Protocol)
	assert.Equal(t, "srv-webdav", shared.Uses[1].Name)
	assert.Equal(t, certs.KindRemoteAccount, shared.Uses[2].Kind)
	assert.Equal(t, "gw-prod", shared.Uses[2].Name)
	assert.Equal(t, "banque-a", shared.Uses[2].Holder)
	assert.Equal(t, "https", shared.Uses[2].Protocol)

	partner := find(t, list, "banque-a.exemple.test")
	assert.Equal(t, certs.RoleTrusted, partner.Role)
	require.Len(t, partner.Uses, 1)
	assert.Equal(t, certs.KindPartner, partner.Uses[0].Kind)
	assert.Equal(t, "banque-a", partner.Uses[0].Name)

	authority := find(t, list, "ac-interne")
	assert.Equal(t, certs.RoleAuthority, authority.Role)
	require.Len(t, authority.Uses, 1)
	assert.Equal(t, certs.KindAuthority, authority.Uses[0].Kind)
	assert.Equal(t, "ac-interne", authority.Uses[0].Name)

	// The nearest expiry comes first.
	assert.Equal(t, "mft.exemple.test", list[0].Subject)
	assert.Equal(t, "ac-interne", list[2].Subject)
}

func TestReadSkipsWhatIsNotACertificate(t *testing.T) {
	fix := newFixture(t)

	server := &model.LocalAgent{Name: "srv-sftp", Protocol: "sftp", Address: types.Addr("127.0.0.1", 2222)}
	require.NoError(t, fix.db.Insert(server).Run())
	require.NoError(t, fix.db.Insert(&model.Authority{Name: "illisible", Type: auth.AuthorityTLS, PublicIdentity: fix.authority}).Run())
	require.NoError(t, fix.db.Exec("UPDATE auth_authorities SET public_identity='pas un certificat' WHERE name='illisible'"))

	list, err := certs.Read(fix.db)
	require.NoError(t, err)
	assert.Len(t, list, 3)
}

func TestVisibleFollowsTheRights(t *testing.T) {
	fix := newFixture(t)

	list, err := certs.Read(fix.db)
	require.NoError(t, err)

	t.Run("Every right", func(t *testing.T) {
		assert.Len(t, certs.Visible(list, model.PermAll), 3)
	})

	t.Run("Without the partners", func(t *testing.T) {
		seen := certs.Visible(list, model.PermServersRead|model.PermAdminRead)
		require.Len(t, seen, 2, "the certificate of the partner is not listed")

		shared := find(t, seen, "mft.exemple.test")
		require.Len(t, shared.Uses, 2, "the remote account belongs to a partner")
		assert.Equal(t, certs.KindServer, shared.Uses[0].Kind)
		assert.Equal(t, certs.KindServer, shared.Uses[1].Kind)
	})

	t.Run("Without the administration", func(t *testing.T) {
		seen := certs.Visible(list, model.PermServersRead|model.PermPartnersRead)
		require.Len(t, seen, 2)
		assert.NotEqual(t, certs.RoleAuthority, seen[0].Role)
		assert.NotEqual(t, certs.RoleAuthority, seen[1].Role)
	})

	t.Run("No right", func(t *testing.T) {
		assert.Empty(t, certs.Visible(list, 0))
	})

	t.Run("The list read is left as it was", func(t *testing.T) {
		assert.Len(t, find(t, list, "mft.exemple.test").Uses, 3)
	})
}

func TestStateFollowsTheExpiry(t *testing.T) {
	end := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	cert := certs.Certificate{}
	cert.Expires = end

	for _, test := range []struct {
		name string
		now  time.Time
		want string
	}{
		{"After the end", end.Add(time.Second), certs.StateExpired},
		{"The day before", end.Add(-day), certs.StateSoon},
		{"Thirty days before, to the second", end.Add(-30*day + time.Second), certs.StateSoon},
		{"Just over thirty days before", end.Add(-30*day - time.Second), certs.StateLater},
		{"Just over ninety days before", end.Add(-90*day - time.Second), certs.StateValid},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, cert.State(test.now))
		})
	}
}
