package dashboard

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
)

// A certificate held by two servers is one certificate to renew: the cell
// counts it once, as the "Certificates" screen lists it once.
func TestCertificateHeldTwiceIsCountedOnce(t *testing.T) {
	db := dbtest.TestDatabase(t)
	cert, key := certPEM(t, "mft.exemple.test", time.Now().Add(10*24*time.Hour))

	for i, name := range []string{"srv-https", "srv-webdav"} {
		server := &model.LocalAgent{Name: name, Protocol: "https", Address: types.Addr("127.0.0.1", uint16(8443+i))}
		require.NoError(t, db.Insert(server).Run())
		require.NoError(t, db.Insert(&model.Credential{
			LocalAgentID: server.NullableID(), Name: "cert", Type: auth.TLSCertificate, Value: cert, Value2: key,
		}).Run())
	}

	sum, err := readCerts(db, time.Now())
	require.NoError(t, err)

	assert.Equal(t, 1, sum.Total)
	assert.Equal(t, 1, sum.Expiring)
	assert.Zero(t, sum.Expired)
	require.Len(t, sum.Items, 1)
	require.Len(t, sum.Items[0].Holders, 2)
	assert.Equal(t, ownerServer, sum.Items[0].Holders[0].Owner)
	assert.Equal(t, "srv-https", sum.Items[0].Holders[0].Name)
}

// bothWaysCertPEM makes a self-signed certificate a server presents and a
// client presents too, valid until notAfter, and its key, both in PEM.
func bothWaysCertPEM(t *testing.T, name string, notAfter time.Time) (cert, key string) {
	t.Helper()

	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name},
		NotBefore: time.Now().AddDate(-2, 0, 0), NotAfter: notAfter,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		DNSNames:    []string{name}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &private.PublicKey, private)
	require.NoError(t, err)

	keyDER, err := x509.MarshalECPrivateKey(private)
	require.NoError(t, err)

	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
}

// A certificate held by a server and by the account of a partner: the cell
// names the first holder the user may read, whichever right they have, and
// nobody without one.
func TestCertificatesCellNamesAHolderTheUserMayRead(t *testing.T) {
	db := dbtest.TestDatabase(t)
	cert, key := bothWaysCertPEM(t, "mft.exemple.test", time.Now().Add(10*24*time.Hour))

	server := &model.LocalAgent{Name: "srv-https", Protocol: "https", Address: types.Addr("127.0.0.1", 8443)}
	require.NoError(t, db.Insert(server).Run())
	require.NoError(t, db.Insert(&model.Credential{
		LocalAgentID: server.NullableID(), Name: "cert", Type: auth.TLSCertificate, Value: cert, Value2: key,
	}).Run())

	partner := &model.RemoteAgent{Name: "banque-a", Protocol: "https", Address: types.Addr("127.0.0.1", 6443)}
	require.NoError(t, db.Insert(partner).Run())

	account := &model.RemoteAccount{RemoteAgentID: partner.ID, Login: "gw-prod"}
	require.NoError(t, db.Insert(account).Run())
	require.NoError(t, db.Insert(&model.Credential{
		RemoteAccountID: account.NullableID(), Name: "cert", Type: auth.TLSCertificate, Value: cert, Value2: key,
	}).Run())

	sum, err := readCerts(db, time.Now())
	require.NoError(t, err)
	require.Len(t, sum.Items, 1)

	txt := texts{translate: func(key string, args ...any) string {
		if key == healthKeys+"cert_item" {
			return args[1].(string) //nolint:forcetypeassert // the owner, a string by construction
		}

		if len(args) > 1 {
			return key + "=" + args[1].(string) //nolint:forcetypeassert // the name, a string by construction
		}

		return key
	}}

	servers := certsCell(txt, &sum, model.PermServersRead)
	assert.Contains(t, servers.Title, "cert_server=srv-https")
	assert.NotContains(t, servers.Title, "gw-prod")
	assert.NotEmpty(t, servers.Href)

	partners := certsCell(txt, &sum, model.PermPartnersRead)
	assert.Contains(t, partners.Title, "cert_account=gw-prod")
	assert.NotContains(t, partners.Title, "srv-https")
	assert.NotEmpty(t, partners.Href)

	none := certsCell(txt, &sum, model.PermTransfersRead)
	assert.Empty(t, none.Title)
	assert.Empty(t, none.Href)
	assert.Equal(t, servers.Value, none.Value, "the count is the same for all")
}

// One expired certificate and two about to expire: the figure counts the
// three, and so does the text.
func TestCertificatesCellAccountsForBothKinds(t *testing.T) {
	t.Parallel()

	txt := texts{translate: func(key string, args ...any) string {
		return strings.TrimPrefix(key, healthKeys) + fmt.Sprint(args)
	}}

	both := certsCell(txt, &certSummary{Total: 12, Expired: 1, Expiring: 2}, model.PermAll)
	assert.Equal(t, "3", both.Value)
	assert.Equal(t, "/ 12", both.Unit)
	assert.Equal(t, stateKO, both.State)
	assert.Equal(t, "certs_both[expired certs_expired_one[] soon certs_soon[n 2]]", both.Text)

	// Alone, each kind keeps its wording.
	expired := certsCell(txt, &certSummary{Total: 12, Expired: 2}, model.PermAll)
	assert.Equal(t, "2", expired.Value)
	assert.Equal(t, "certs_expired[n 2]", expired.Text)

	soon := certsCell(txt, &certSummary{Total: 12, Expiring: 1}, model.PermAll)
	assert.Equal(t, "1", soon.Value)
	assert.Equal(t, "certs_expiring_one[]", soon.Text)
}

// The date of an item is the end of the nearest chain of the node: the cell
// names a holder whose chain ends on that date, not one whose chain lasts.
func TestCertificatesCellNamesTheHolderOfTheChainThatEnds(t *testing.T) {
	end := time.Now().Add(5 * 24 * time.Hour)
	item := certItem{NotAfter: end, Holders: []certHolder{
		{Owner: ownerServer, Name: "srv-z", Right: model.PermServersRead, Ends: end.Add(300 * 24 * time.Hour)},
		{Owner: ownerAccount, Name: "gw-prod", Right: model.PermPartnersRead, Ends: end},
	}}

	_, named := item.holderFor(model.PermServersRead)
	assert.False(t, named, "the chain of the server does not end on that date")

	holder, named := item.holderFor(model.PermServersRead | model.PermPartnersRead)
	require.True(t, named)
	assert.Equal(t, "gw-prod", holder.Name)
}
