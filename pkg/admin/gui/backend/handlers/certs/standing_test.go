package certs_test

import (
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certs"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/protoutils"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/compatibility"
)

// renewed gives the first server of the fixture, which holds the shared
// certificate, a certificate that took over and one registered ahead.
func (f *fixture) renewed(t *testing.T, now time.Time) (takesOver, ahead string) {
	t.Helper()

	var server model.LocalAgent
	require.NoError(t, f.db.Get(&server, "name=?", "srv-https").Run())

	// Both cover the name of the shared certificate, as a renewal does.
	insert := func(name string, from, to time.Time) string {
		cert, key := datedPEM(t, name, from, to, "mft.exemple.test")
		require.NoError(t, f.db.Insert(&model.Credential{
			LocalAgentID: server.NullableID(), Name: name, Type: auth.TLSCertificate, Value: cert, Value2: key,
		}).Run())

		return cert
	}

	return insert("renouvele.exemple.test", now.Add(-time.Minute), now.Add(300*day)),
		insert("suivant.exemple.test", now.Add(5*day), now.Add(400*day))
}

func standingOn(t *testing.T, list []certs.Certificate, subject, object string, now time.Time) protoutils.Standing {
	t.Helper()

	cert := find(t, list, subject)
	for i := range cert.Uses {
		if cert.Uses[i].Name == object {
			return cert.Uses[i].Standing(now)
		}
	}

	require.Failf(t, "object not found", "%q on %q", subject, object)

	return protoutils.StandingUnknown
}

// A certificate has a standing on each object that presents it: the same one
// may be presented by a server and replaced on another.
func TestReadTellsTheStandingOfACertificateOnEachObject(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	fix.renewed(t, now)

	list, err := certs.Read(fix.db)
	require.NoError(t, err)

	assert.Equal(t, protoutils.StandingReplaced, standingOn(t, list, "mft.exemple.test", "srv-https", now))
	assert.Equal(t, protoutils.StandingPresented, standingOn(t, list, "mft.exemple.test", "srv-webdav", now))
	assert.Equal(t, protoutils.StandingPresented, standingOn(t, list, "mft.exemple.test", "gw-prod", now))
	assert.Equal(t, protoutils.StandingPresented, standingOn(t, list, "renouvele.exemple.test", "srv-https", now))
	assert.Equal(t, protoutils.StandingUpcoming, standingOn(t, list, "suivant.exemple.test", "srv-https", now))

	// What is received from a third party, and an authority, have none.
	assert.Equal(t, protoutils.StandingUnknown, standingOn(t, list, "banque-a.exemple.test", "banque-a", now))
	assert.Equal(t, protoutils.StandingUnknown, standingOn(t, list, "ac-interne", "ac-interne", now))

	// Twenty days later the shared certificate has expired and the one
	// registered ahead took over.
	later := now.Add(20 * day)
	assert.Equal(t, protoutils.StandingExpired, standingOn(t, list, "mft.exemple.test", "srv-https", later))
	assert.Equal(t, protoutils.StandingPresentedForLack, standingOn(t, list, "mft.exemple.test", "srv-webdav", later))
	assert.Equal(t, protoutils.StandingReplaced, standingOn(t, list, "renouvele.exemple.test", "srv-https", later))
	assert.Equal(t, protoutils.StandingPresented, standingOn(t, list, "suivant.exemple.test", "srv-https", later))
}

// AS2 signs and deciphers with the first certificate registered, whatever
// the TLS layer presents: the certificates of its objects have no standing.
func TestACertificateOfAnAS2ObjectHasNoStanding(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()

	server := &model.LocalAgent{Name: "srv-as2", Protocol: "as2-tls", Address: types.Addr("127.0.0.1", 8445)}
	require.NoError(t, fix.db.Insert(server).Run())

	for _, name := range []string{"as2-un.exemple.test", "as2-deux.exemple.test"} {
		cert, key := datedPEM(t, name, now.Add(-time.Hour), now.Add(100*day))
		require.NoError(t, fix.db.Insert(&model.Credential{
			LocalAgentID: server.NullableID(), Name: name, Type: auth.TLSCertificate, Value: cert, Value2: key,
		}).Run())
	}

	list, err := certs.Read(fix.db)
	require.NoError(t, err)

	assert.Equal(t, protoutils.StandingUnknown, standingOn(t, list, "as2-un.exemple.test", "srv-as2", now))
	assert.Equal(t, protoutils.StandingUnknown, standingOn(t, list, "as2-deux.exemple.test", "srv-as2", now))
}

// An R66 object may present the historic certificate instead of its own
// while that one is allowed: its certificates have no standing then.
func TestACertificateOfAnR66ObjectHasNoStandingWhileTheHistoricOneIsAllowed(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()

	server := &model.LocalAgent{Name: "srv-r66", Protocol: "r66-tls", Address: types.Addr("127.0.0.1", 6667)}
	require.NoError(t, fix.db.Insert(server).Run())

	cert, key := datedPEM(t, "r66.exemple.test", now.Add(-time.Hour), now.Add(100*day))
	require.NoError(t, fix.db.Insert(&model.Credential{
		LocalAgentID: server.NullableID(), Name: "cert", Type: auth.TLSCertificate, Value: cert, Value2: key,
	}).Run())

	list, err := certs.Read(fix.db)
	require.NoError(t, err)
	assert.Equal(t, protoutils.StandingPresented, standingOn(t, list, "r66.exemple.test", "srv-r66", now))

	allowed := compatibility.IsLegacyR66CertificateAllowed
	compatibility.IsLegacyR66CertificateAllowed = true

	t.Cleanup(func() { compatibility.IsLegacyR66CertificateAllowed = allowed })

	list, err = certs.Read(fix.db)
	require.NoError(t, err)
	assert.Equal(t, protoutils.StandingUnknown, standingOn(t, list, "r66.exemple.test", "srv-r66", now))
}

// standingCells are the cells of the standing of a sheet, in the order of
// its lines.
func standingCells(t *testing.T, body string) []string {
	t.Helper()

	var cells []string

	for _, part := range strings.Split(body, `<td class="certs-standing">`)[1:] {
		cell, _, found := strings.Cut(part, "</td>")
		require.True(t, found)

		cells = append(cells, cell)
	}

	return cells
}

func TestSheetTellsTheStandingOfTheCertificateOnEachObject(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	_, ahead := fix.renewed(t, now)

	rec := fix.getAt(t, sheetOf(t, "presented", fix.shared), model.PermAll, now)
	require.Equal(t, http.StatusOK, rec.Code)

	// The lines: srv-https, srv-webdav, then the account.
	cells := standingCells(t, rec.Body.String())
	require.Len(t, cells, 3)
	assert.Contains(t, cells[0], "w-status--off")
	assert.Contains(t, cells[0], ">Remplacé<")
	assert.Contains(t, cells[1], "w-status--ok")
	assert.Contains(t, cells[1], ">Présenté<")
	assert.Contains(t, cells[2], ">Présenté<")

	cells = standingCells(t, fix.getAt(t, sheetOf(t, "presented", ahead), model.PermAll, now).Body.String())
	require.Len(t, cells, 1)
	assert.Contains(t, cells[0], "À venir, à partir du "+now.Add(5*day).UTC().Format("02/01/2006"))

	later := now.Add(20 * day)
	cells = standingCells(t, fix.getAt(t, sheetOf(t, "presented", fix.shared), model.PermAll, later).Body.String())
	require.Len(t, cells, 3)
	assert.Contains(t, cells[0], "w-status--ko")
	assert.Contains(t, cells[0], ">Expiré<")
	assert.Contains(t, cells[1], "w-status--ko")
	assert.Contains(t, cells[1], "Présenté faute de certificat en vigueur")

	// What is received has no standing: the cell says nothing.
	cells = standingCells(t, fix.get(t, sheetOf(t, "trusted", fix.partner), model.PermAll).Body.String())
	require.Len(t, cells, 1)
	assert.NotContains(t, cells[0], "w-status")
}

// An object that presents certificates of two key types presents one of
// each: the standing names the key type, which tells the two apart.
func TestSheetNamesTheKeyTypeWhenAnObjectPresentsTwo(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()

	var server model.LocalAgent
	require.NoError(t, fix.db.Get(&server, "name=?", "srv-https").Run())

	private, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	cert, key := signedBy(t, private, "rsa.exemple.test", now.Add(-time.Hour), now.Add(100*day))
	require.NoError(t, fix.db.Insert(&model.Credential{
		LocalAgentID: server.NullableID(), Name: "rsa", Type: auth.TLSCertificate, Value: cert, Value2: key,
	}).Run())

	cells := standingCells(t, fix.getAt(t, sheetOf(t, "presented", cert), model.PermAll, now).Body.String())
	require.Len(t, cells, 1)
	assert.Contains(t, cells[0], ">Présenté (clés RSA)<")

	// The lines: srv-https, which presents two key types, then srv-webdav.
	cells = standingCells(t, fix.getAt(t, sheetOf(t, "presented", fix.shared), model.PermAll, now).Body.String())
	require.Len(t, cells, 3)
	assert.Contains(t, cells[0], ">Présenté (clés ECDSA)<")
	assert.Contains(t, cells[1], ">Présenté<")
}

// A certificate another one comes before is still presented to the peers
// that one does not suit: the sheet says so, and does not say it replaced.
func TestSheetSaysACertificateStillPresentedForItsNames(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()

	var server model.LocalAgent
	require.NoError(t, fix.db.Get(&server, "name=?", "srv-https").Run())

	// The shared certificate covers its own name, this recent one another.
	cert, key := datedPEM(t, "autre-nom.exemple.test", now.Add(-time.Minute), now.Add(100*day))
	require.NoError(t, fix.db.Insert(&model.Credential{
		LocalAgentID: server.NullableID(), Name: "autre", Type: auth.TLSCertificate, Value: cert, Value2: key,
	}).Run())

	cells := standingCells(t, fix.getAt(t, sheetOf(t, "presented", fix.shared), model.PermAll, now).Body.String())
	require.Len(t, cells, 3)
	assert.Contains(t, cells[0], "w-status--ok")
	assert.Contains(t, cells[0], ">Encore présenté pour les noms qu&#39;il est seul à couvrir<")
}
