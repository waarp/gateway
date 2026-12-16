package certs_test

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/csv"
	"encoding/hex"
	"encoding/pem"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certs"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
)

// printOf is the fingerprint of the first certificate of a PEM text, as the
// address of its sheet writes it.
func printOf(t *testing.T, pemText string) string {
	t.Helper()

	block, _ := pem.Decode([]byte(pemText))
	require.NotNil(t, block)

	sum := sha256.Sum256(block.Bytes)

	return hex.EncodeToString(sum[:])
}

func sheetOf(t *testing.T, role, pemText string) string {
	t.Helper()

	return "/webui/certificates/" + role + "/" + printOf(t, pemText)
}

func TestSheetShowsTheCertificateAndItsHolders(t *testing.T) {
	fix := newFixture(t)

	rec := fix.get(t, sheetOf(t, "presented", fix.shared), model.PermAll)
	require.Equal(t, http.StatusOK, rec.Code)

	body := rec.Body.String()
	assert.Contains(t, body, `class="w-page-header__title">Certificat « mft.exemple.test »<`)
	assert.Contains(t, body, `class="w-status w-status--warn w-status--strong"`, "its state, in words")
	assert.Equal(t, 3, strings.Count(body, `class="certs-holder"`), "two servers and the account")
	assert.Contains(t, body, "srv-https")
	assert.Contains(t, body, "srv-webdav")
	assert.Contains(t, body, "gw-prod sur banque-a")
	assert.Contains(t, body, `class="certs-names"`)
	assert.Contains(t, body, "ECDSA P-256")
	assert.Contains(t, body, strings.ToUpper(printOf(t, fix.shared)[:2])+":", "the fingerprint, in pairs")
	assert.Contains(t, body, sheetOf(t, "presented", fix.shared)+"/download", "the public part is one click away")
	assert.NotContains(t, body, "PRIVATE KEY")

	// The list links each certificate to its sheet.
	list := fix.get(t, "/webui/certificates", model.PermAll).Body.String()
	assert.Contains(t, panel(t, list, "soon"), `href="`+sheetOf(t, "presented", fix.shared)+`?`)
}

// The other screens link a certificate to its sheet by the address its
// summary gives: the sheet answers there, in each role, and offers the way
// back to the screen it was opened from.
func TestSheetAnswersAtTheAddressTheOtherScreensLinkTo(t *testing.T) {
	fix := newFixture(t)

	all, err := certs.Read(fix.db)
	require.NoError(t, err)
	require.NotEmpty(t, all)

	roles := map[string]bool{}

	for i := range all {
		roles[all[i].Role] = true

		rec := fix.get(t, all[i].Info.SheetURL(all[i].Role)+"?origin=%2Fwebui%2Fpartners%2F1%2Fauth", model.PermAll)
		require.Equal(t, http.StatusOK, rec.Code, all[i].Subject)
		assert.Contains(t, rec.Body.String(), `href="/webui/partners/1/auth"`, all[i].Subject)
	}

	assert.Len(t, roles, 3, "presented, trusted and authority")
}

// A certificate none of whose holders the user may read is not found, as one
// that does not exist: the answer does not tell them apart.
func TestSheetFollowsTheRightsOfTheUser(t *testing.T) {
	fix := newFixture(t)

	seen := fix.get(t, sheetOf(t, "presented", fix.shared), model.PermServersRead)
	require.Equal(t, http.StatusOK, seen.Code)
	assert.Equal(t, 2, strings.Count(seen.Body.String(), `class="certs-holder"`))
	assert.NotContains(t, seen.Body.String(), "gw-prod")
	assert.NotContains(t, seen.Body.String(), "banque-a")

	hidden := fix.get(t, sheetOf(t, "authority", fix.authority), model.PermServersRead)
	assert.Equal(t, http.StatusNotFound, hidden.Code)
	assert.NotContains(t, hidden.Body.String(), "ac-interne")

	absent := fix.get(t, "/webui/certificates/authority/"+strings.Repeat("0", 64), model.PermServersRead)
	assert.Equal(t, http.StatusNotFound, absent.Code)
	assert.Equal(t, strings.ReplaceAll(absent.Body.String(), strings.Repeat("0", 64), ""),
		strings.ReplaceAll(hidden.Body.String(), printOf(t, fix.authority), ""), "the same page for both")

	for name, target := range map[string]string{
		"another role":    sheetOf(t, "trusted", fix.shared),
		"an unknown role": "/webui/certificates/owner/" + printOf(t, fix.shared),
		"capital letters": "/webui/certificates/presented/" + strings.ToUpper(printOf(t, fix.shared)),
		"a short print":   "/webui/certificates/presented/" + printOf(t, fix.shared)[:63],
	} {
		assert.Equal(t, http.StatusNotFound, fix.get(t, target, model.PermAll).Code, name)
	}
}

// Two objects that record the certificate with two chains: the sheet shows
// each chain with the objects that record it, those the user may read only.
func TestSheetShowsTheChainOfEachHolder(t *testing.T) {
	fix := newFixture(t)

	old, _ := certPEM(t, "Intermediaire ancien", 5*day)
	require.NoError(t, fix.db.Exec("UPDATE credentials SET value=? WHERE remote_account_id IS NOT NULL", fix.shared+old))

	all := fix.get(t, sheetOf(t, "presented", fix.shared), model.PermAll).Body.String()
	assert.Equal(t, 2, strings.Count(all, `class="certs-chain"`))
	assert.Contains(t, all, "Intermediaire ancien")

	servers := fix.get(t, sheetOf(t, "presented", fix.shared), model.PermServersRead).Body.String()
	assert.Equal(t, 1, strings.Count(servers, `class="certs-chain"`))
	assert.NotContains(t, servers, "Intermediaire ancien", "the chain of an object the user may not read")
}

func TestDownloadServesThePublicPartOnly(t *testing.T) {
	fix := newFixture(t)

	// A value recorded with a key beside the certificate, and an intermediate.
	inter, key := certPEM(t, "Intermediaire", 300*day)
	require.NoError(t, fix.db.Exec("UPDATE credentials SET value=? WHERE remote_account_id IS NOT NULL",
		fix.shared+key+inter))

	var cred model.Credential
	require.NoError(t, fix.db.Get(&cred, "remote_account_id IS NOT NULL").Run())

	target := sheetOf(t, "presented", fix.shared) + "/download"

	rec := fix.get(t, target, model.PermServersRead)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/x-pem-file", rec.Header().Get("Content-Type"))
	assert.Equal(t, `attachment; filename="mft.exemple.test.pem"`, rec.Header().Get("Content-Disposition"))
	assert.Equal(t, fix.shared, rec.Body.String(), "the certificate the address names, alone")

	// The chain an object records, for who may read the object.
	use := "?use=" + strconv.FormatInt(cred.ID, 10)

	chain := fix.get(t, target+use, model.PermPartnersRead)
	require.Equal(t, http.StatusOK, chain.Code)
	assert.Equal(t, fix.shared+inter, chain.Body.String())
	assert.NotContains(t, chain.Body.String(), "PRIVATE KEY")

	assert.Equal(t, http.StatusNotFound, fix.get(t, target+use, model.PermServersRead).Code,
		"the chain of an object the user may not read")
	assert.Equal(t, http.StatusNotFound, fix.get(t, target+"?use=0", model.PermAll).Code)
	assert.Equal(t, http.StatusNotFound, fix.get(t, target+"?use=x", model.PermAll).Code)
	assert.Equal(t, http.StatusNotFound,
		fix.get(t, sheetOf(t, "authority", fix.authority)+"/download", model.PermServersRead).Code)
}

// bom is the byte order mark of UTF-8.
const bom = "\xEF\xBB\xBF"

// records reads an export: the mark that tells a spreadsheet the encoding,
// then the lines.
func records(t *testing.T, body string) [][]string {
	t.Helper()

	require.True(t, strings.HasPrefix(body, bom), "the export starts with a byte order mark")

	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(body, bom)))
	reader.Comma = ';'

	lines, err := reader.ReadAll()
	require.NoError(t, err)

	return lines
}

func TestExportWritesTheListTheUserSees(t *testing.T) {
	fix := newFixture(t)

	// A subject a spreadsheet would take for a formula, from a third party.
	formula, _ := certPEM(t, "=SOMME(1+1)", 700*day)
	require.NoError(t, fix.db.Insert(&model.Authority{
		Name: "ac-formule", Type: auth.AuthorityTLS, PublicIdentity: formula,
	}).Run())

	now := time.Now().Add(30 * day) // the shared certificate ended 18 days ago

	rec := fix.getAt(t, "/webui/certificates/export", model.PermAll, now)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "text/csv; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Regexp(t, `^attachment; filename="certificates-\d{8}\.csv"$`, rec.Header().Get("Content-Disposition"))

	lines := records(t, rec.Body.String())
	require.Len(t, lines, 5, "the header and the four certificates, whatever their group")
	require.Len(t, lines[0], 11)

	shared := lines[1]
	assert.Equal(t, "mft.exemple.test", shared[0])
	assert.Equal(t, "Présenté", shared[1])
	assert.Equal(t, "Expiré", shared[2])
	assert.Equal(t, "Serveur srv-https ; Serveur srv-webdav ; Compte distant gw-prod sur banque-a", shared[3])
	assert.Regexp(t, `^\d{4}-\d{2}-\d{2}$`, shared[6])
	assert.Equal(t, shared[6], shared[7], "the certificate alone is its chain")
	assert.Equal(t, "742", shared[8], "two years, and twelve days left")
	assert.Equal(t, "-18", shared[9], "a number, for a spreadsheet to sort")
	assert.Len(t, shared[10], 95)

	assert.Equal(t, "'=SOMME(1+1)", lines[4][0], "a text of a third party is never a formula")

	// The search and the filters of the list, and the rights of the user.
	filtered := records(t, fix.getAt(t, "/webui/certificates/export?role=trusted&q=banque", model.PermAll, now).Body.String())
	require.Len(t, filtered, 2)
	assert.Equal(t, "banque-a.exemple.test", filtered[1][0])

	servers := fix.getAt(t, "/webui/certificates/export", model.PermServersRead, now).Body.String()
	require.Len(t, records(t, servers), 2)
	assert.NotContains(t, servers, "banque-a")

	// The list offers the export of what it shows, and follows its filters
	// without a page reload.
	page := fix.get(t, "/webui/certificates?q=banque&role=trusted", model.PermAll).Body.String()
	assert.Contains(t, page, `id="certs-export" data-live-part="list" href="/webui/certificates/export?q=banque&amp;role=trusted"`)

	fragment := fix.get(t, "/webui/certificates?q=banque&fragment=list", model.PermAll).Body.String()
	assert.Contains(t, fragment, `id="certs-export" data-live-part="list" href="/webui/certificates/export?q=banque"`)
}

// A server whose certificate is recorded with a chain that ends before it:
// the export tells the end of the certificate from the end of its chain.
func TestExportTellsTheEndOfTheChain(t *testing.T) {
	fix := newFixture(t)

	server := &model.LocalAgent{Name: "srv-chaine", Protocol: "https", Address: types.Addr("127.0.0.1", 8470)}
	require.NoError(t, fix.db.Insert(server).Run())

	leaf, key := certPEM(t, "chaine.exemple.test", 200*day)
	old, _ := certPEM(t, "Intermediaire ancien", 5*day)
	require.NoError(t, fix.db.Insert(&model.Credential{
		LocalAgentID: server.NullableID(), Name: "cert", Type: auth.TLSCertificate, Value: leaf, Value2: key,
	}).Run())
	require.NoError(t, fix.db.Exec("UPDATE credentials SET value=? WHERE local_agent_id=?", leaf+old, server.ID))

	lines := records(t, fix.get(t, "/webui/certificates/export?q=chaine", model.PermAll).Body.String())
	require.Len(t, lines, 2)
	assert.NotEqual(t, lines[1][6], lines[1][7])
	assert.Equal(t, time.Now().UTC().Add(5*day).Format(time.DateOnly), lines[1][7])
	assert.Equal(t, "930", lines[1][8])
}

// The live list only replaces the parts that stand inside it: the export link
// and the time of the reading, in the header of the page, are among them.
func TestTheHeaderOfTheListFollowsTheLiveList(t *testing.T) {
	fix := newFixture(t)

	page := fix.get(t, "/webui/certificates", model.PermAll).Body.String()
	live := strings.Index(page, `<div data-live `)
	require.GreaterOrEqual(t, live, 0)

	for _, part := range []string{`id="certs-read"`, `id="certs-export"`, `id="certs-count"`, `id="certs-list"`} {
		assert.Greater(t, strings.Index(page, part), live, part)
	}

	assert.Equal(t, 1, strings.Count(page, `class="w-page-header__title"`))
}
func TestEachLineOfTheListOffersItsSheetAndItsDownload(t *testing.T) {
	fix := newFixture(t)

	page := fix.get(t, "/webui/certificates", model.PermAll).Body.String()
	lines := strings.Count(page, `class="certs-subject `)
	require.Positive(t, lines)

	assert.Equal(t, lines, strings.Count(page, `class="w-actions"`), "one menu a line")
	assert.Equal(t, lines, strings.Count(page, `/download"`), "one download a line")
	assert.Equal(t, strings.Count(page, `<table class="w-table w-table--one-line certs-table"`),
		strings.Count(page, `class="certs-col-actions"`))

	ids := regexp.MustCompile(`id="(certs-act-[^"]+)"`).FindAllStringSubmatch(page, -1)
	seen := map[string]bool{}

	for _, id := range ids {
		assert.False(t, seen[id[1]], id[1])
		seen[id[1]] = true
	}

	assert.Len(t, seen, lines)
}

// The sheet comes back to the list, and keeps its download in the menu of
// its header, as the other sheets do.
func TestSheetComesBackToTheListAndKeepsItsActionsInAMenu(t *testing.T) {
	fix := newFixture(t)

	body := fix.get(t, sheetOf(t, "presented", fix.shared)+"?ret=state%3Dsoon", model.PermAll).Body.String()
	assert.Contains(t, body, `class="w-return"`)
	assert.Contains(t, body, `href="/webui/certificates?state=soon"`)
	assert.Contains(t, body, `id="act-detail"`)
	assert.Regexp(t, `id="act-detail" popover>\s*<a href="[^"]+/download">`, body, "the download stands in the menu")
}

// The sheet follows the layout validated for it: full-width cards one under
// the other, the objects and the chain in tables, the state in words.
func TestSheetFollowsItsLayout(t *testing.T) {
	fix := newFixture(t)

	body := fix.get(t, sheetOf(t, "presented", fix.shared), model.PermAll).Body.String()
	assert.Contains(t, body, `class="w-page-header__title">Certificat « mft.exemple.test »<`)
	assert.Contains(t, body, `aria-current="page">mft.exemple.test<`)
	assert.Contains(t, body, `class="w-stack"`)
	assert.Regexp(t, `<dt>État</dt><dd><span class="w-status w-status--warn w-status--strong">Expire dans \d+ jours</span></dd>`, body)
	assert.Contains(t, body, "<dt>Valable du</dt>")
	assert.Contains(t, body, "<dt>Valable jusqu&#39;au</dt>")
	assert.Contains(t, body, "<dt>Utilisé par</dt><dd>3 objets</dd>")

	// The objects, in a table: what each is, its name, its protocol, what
	// the certificate is for there.
	assert.Contains(t, body, `<table class="w-table certs-uses">`)
	assert.Contains(t, body, `<details class="w-fold" data-key="certs-uses" open>`, "a table stands on the page, in no card")
	assert.Contains(t, body, `<details class="w-fold" data-key="certs-chains">`)
	assert.Equal(t, 1, strings.Count(body, `<details class="w-card w-card--fold"`), "the identity alone folds as a card")
	assert.Less(t, strings.Index(body, `data-key="certs-identity"`), strings.Index(body, `data-key="certs-uses"`),
		"the cards that describe the certificate come before the tables")
	assert.Contains(t, body, `class="w-fold__meta">2 serveurs, 1 compte distant<`)
	assert.Equal(t, 2, strings.Count(body, `class="certs-use">Présenté aux partenaires qui se connectent<`))
	assert.Equal(t, 1, strings.Count(body, `class="certs-use">Présenté au partenaire à la connexion<`))
	assert.Contains(t, body, "<td>HTTPS</td>")

	// The identity: the whole subject, the issuer and the key in the header.
	assert.Contains(t, body, `<code class="w-code">CN=mft.exemple.test</code>`)
	assert.Contains(t, body, `class="w-fold__meta">Auto-signé · ECDSA P-256<`)
	assert.NotContains(t, body, "BEGIN CERTIFICATE")

	// The chain, in a table: the rank of each certificate, its end, its state.
	assert.Contains(t, body, `<table class="w-table certs-ranks">`)
	assert.Contains(t, body, `class="certs-rank">Certificat<`)
	assert.Contains(t, body, `class="w-fold__meta">1 certificat, auto-signé<`)
	assert.NotContains(t, body, "Enregistrée par", "said when the objects record several chains only")

	// Several chains: each names the objects that record it, and the ranks.
	old, _ := certPEM(t, "Intermediaire ancien", 5*day)
	require.NoError(t, fix.db.Exec("UPDATE credentials SET value=? WHERE remote_account_id IS NOT NULL", fix.shared+old))

	both := fix.get(t, sheetOf(t, "presented", fix.shared), model.PermAll).Body.String()
	assert.Contains(t, both, `class="w-fold__meta">2 chaînes<`)
	assert.Equal(t, 2, strings.Count(both, "Enregistrée par"))
	assert.Contains(t, both, `class="certs-rank">Racine<`)
}

// The dates of a sheet are in UTC and say so, whatever the time zone of the
// host: the list and its export say the same day.
func TestSheetSaysItsDatesInUTC(t *testing.T) {
	local := time.Local
	time.Local = time.FixedZone("far", 11*3600)

	t.Cleanup(func() { time.Local = local })

	fix := newFixture(t)
	block, _ := pem.Decode([]byte(fix.shared))
	require.NotNil(t, block)

	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)

	const layout = "02/01/2006 à 15:04 UTC"

	body := fix.get(t, sheetOf(t, "presented", fix.shared), model.PermAll).Body.String()
	assert.Contains(t, body, "<dt>Valable du</dt><dd>"+cert.NotBefore.UTC().Format(layout)+"</dd>")
	assert.Contains(t, body, "<dt>Valable jusqu&#39;au</dt><dd>"+cert.NotAfter.UTC().Format(layout)+"</dd>")
}
