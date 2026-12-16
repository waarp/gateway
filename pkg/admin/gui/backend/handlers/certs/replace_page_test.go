package certs_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/constants"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certs"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/testhelpers"
)

// post sends a form to a page of the screen.
func (f *fixture) post(t *testing.T, target string, perms model.PermsMask, values url.Values,
) *httptest.ResponseRecorder {
	t.Helper()

	router := mux.NewRouter()
	handlers := certs.New(f.db, testhelpers.GetTestLogger(t))
	handlers.Routes(router.PathPrefix(constants.WebuiPrefix).Subrouter(),
		func(next http.Handler) http.Handler { return next })

	user := &model.User{Username: "tester", Owner: f.db.Config.GatewayName, Permissions: perms}
	ctx := context.WithValue(context.Background(), constants.ContextUserKey, user)
	ctx = context.WithValue(ctx, constants.ContextLanguageKey, "fr")

	req := httptest.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	return rec
}

var (
	hiddenChain = regexp.MustCompile(`name="chain" value="([^"]*)"`)
	shownField  = regexp.MustCompile(`name="shown" value="(\d+)"`)
	checkedUse  = regexp.MustCompile(`name="use" value="(\d+)"[^>]*checked`)
)

// answer reads, in the page that shows the checks, what its form sends back.
func answer(t *testing.T, body string) url.Values {
	t.Helper()

	chain := hiddenChain.FindStringSubmatch(body)
	require.NotNil(t, chain, "the certificate read goes on with the form")

	values := url.Values{"chain": {strings.NewReplacer("&#10;", "\n", "&#43;", "+").Replace(chain[1])}}

	for _, found := range shownField.FindAllStringSubmatch(body, -1) {
		values.Add("shown", found[1])
	}

	for _, found := range checkedUse.FindAllStringSubmatch(body, -1) {
		values.Add("use", found[1])
	}

	return values
}

func TestReplacePageAsksForTheCertificateFirst(t *testing.T) {
	fix := newFixture(t)
	page := sheetOf(t, "presented", fix.shared) + "/replace"

	rec := fix.get(t, page, model.PermAll)
	require.Equal(t, http.StatusOK, rec.Code)

	body := rec.Body.String()
	assert.Contains(t, body, `class="w-page-header__title">Remplacer le certificat « mft.exemple.test »<`)
	assert.Contains(t, body, `name="cert_pem"`)
	assert.Contains(t, body, `name="cert_file"`)
	assert.NotContains(t, body, `name="key_pem"`, "the key comes last, when it is needed")
	assert.NotContains(t, body, `name="use"`)
	assert.Contains(t, body, ">Vérifier<")

	// The sheet and the list lead to the page, for who may replace.
	sheet := fix.get(t, sheetOf(t, "presented", fix.shared), model.PermAll).Body.String()
	assert.Contains(t, sheet, `class="w-btn w-btn--primary" href="`+page)

	list := fix.get(t, "/webui/certificates", model.PermAll).Body.String()
	assert.Contains(t, list, page+"?", "from the menu of its line as well")

	reader := fix.get(t, sheetOf(t, "presented", fix.shared), model.PermServersRead).Body.String()
	assert.NotContains(t, reader, page, "reading alone does not replace")
	assert.Equal(t, http.StatusForbidden, fix.get(t, page, model.PermServersRead).Code)
	assert.Equal(t, http.StatusForbidden,
		fix.post(t, page, model.PermServersRead, url.Values{"cert_pem": {fix.shared}}).Code)

	// An authority is replaced on its own screen.
	assert.Equal(t, http.StatusNotFound,
		fix.get(t, sheetOf(t, "authority", fix.authority)+"/replace", model.PermAll).Code)
	assert.NotContains(t, fix.get(t, sheetOf(t, "authority", fix.authority), model.PermAll).Body.String(), "/replace")
}

func TestReplacePageShowsTheChecksThenSaves(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	page := sheetOf(t, "presented", fix.shared) + "/replace"
	renewal, _ := signedBy(t, fix.sharedKey(t), sharedName, now.Add(-time.Hour), now.Add(300*day))

	rec := fix.post(t, page, model.PermAll, url.Values{"cert_pem": {renewal}})
	require.Equal(t, http.StatusOK, rec.Code)

	body := rec.Body.String()
	assert.GreaterOrEqual(t, strings.Count(body, `class="certs-check"`), 4, "each check, in words")
	assert.Equal(t, 3, strings.Count(body, `name="use"`), "the objects, to choose among")
	assert.Equal(t, 3, len(checkedUse.FindAllString(body, -1)), "all chosen at first")
	assert.Contains(t, body, "la clé privée est conservée")
	assert.NotContains(t, body, `name="key_pem"`)
	assert.Contains(t, body, `name="keep"`)
	assert.NotContains(t, body, "PRIVATE KEY")
	assert.Contains(t, body, "Présenté dès la prochaine connexion")

	values := answer(t, body)
	assert.Equal(t, renewal, values.Get("chain"))

	rec = fix.post(t, page, model.PermAll, values)
	require.Equal(t, http.StatusSeeOther, rec.Code, rec.Body.String())

	location := rec.Header().Get("Location")
	assert.True(t, strings.HasPrefix(location, sheetOf(t, "presented", renewal)+"?"), location)
	assert.Equal(t, renewal, fix.methods(t)["srv-webdav"][0].Value)

	sheet := fix.get(t, location, model.PermAll)
	require.Equal(t, http.StatusOK, sheet.Code)
	assert.Contains(t, sheet.Body.String(), "Certificat remplacé sur 3 objets")
}

func TestReplacePageAsksForTheKeyOfAnotherKeyAndNeverShowsIt(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	before := fix.methods(t)
	page := sheetOf(t, "presented", fix.shared) + "/replace"
	other, otherKey := datedPEM(t, sharedName, now.Add(-time.Hour), now.Add(300*day))
	secret := strings.Split(otherKey, "\n")[1]

	// A private key given with the certificate is refused, and not shown again.
	rec := fix.post(t, page, model.PermAll, url.Values{"cert_pem": {other + otherKey}})
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Contains(t, rec.Body.String(), "Déposez le certificat seul")
	assert.NotContains(t, rec.Body.String(), secret)
	assert.NotContains(t, rec.Body.String(), `name="chain"`)

	rec = fix.post(t, page, model.PermAll, url.Values{"cert_pem": {other}})
	require.Equal(t, http.StatusOK, rec.Code)

	body := rec.Body.String()
	assert.Contains(t, body, `name="key_pem"`)
	assert.Contains(t, body, "déposez sa clé privée")

	// Without the key, nothing is saved and the field says so.
	values := answer(t, body)
	rec = fix.post(t, page, model.PermAll, values)
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Contains(t, rec.Body.String(), "Déposez la clé privée du nouveau certificat")
	assert.Equal(t, before, fix.methods(t))

	// A key the product refuses: told on the objects, the key not shown again.
	wrong := before["srv-https"][0].Value2
	values.Set("key_pem", wrong)
	rec = fix.post(t, page, model.PermAll, values)
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Contains(t, rec.Body.String(), "La clé privée n&#39;est pas celle du certificat déposé")
	assert.Contains(t, rec.Body.String(), "Rien n&#39;a été enregistré")
	assert.NotContains(t, rec.Body.String(), "validation failed", "the words of the product stay inside")
	assert.NotContains(t, rec.Body.String(), strings.Split(wrong, "\n")[1])
	assert.Equal(t, before, fix.methods(t))

	values.Set("key_pem", otherKey)
	rec = fix.post(t, page, model.PermAll, values)
	require.Equal(t, http.StatusSeeOther, rec.Code, rec.Body.String())
	assert.Equal(t, strings.TrimSpace(otherKey), strings.TrimSpace(fix.methods(t)["gw-prod"][0].Value2))
}

func TestReplacePageRefusesWhatItDidNotOffer(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	before := fix.methods(t)
	page := sheetOf(t, "presented", fix.shared) + "/replace"
	renewal, _ := signedBy(t, fix.sharedKey(t), sharedName, now.Add(-time.Hour), now.Add(300*day))
	perms := model.PermServersRead | model.PermServersWrite | model.PermPartnersRead

	rec := fix.post(t, page, perms, url.Values{"cert_pem": {renewal}})
	require.Equal(t, http.StatusOK, rec.Code)

	body := rec.Body.String()
	assert.Equal(t, 2, strings.Count(body, `name="use"`), "the account is shown, not offered")
	assert.Contains(t, body, "Vous n&#39;avez pas le droit de modifier cet objet")

	// The account asked for all the same.
	values := answer(t, body)
	values.Add("use", strconv.FormatInt(before["gw-prod"][0].ID, 10))
	rec = fix.post(t, page, perms, values)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, before, fix.methods(t))

	// The list of the objects changed since the page was shown: what the
	// user left out stays left out.
	values = answer(t, body)
	values["shown"] = values["shown"][:1]
	values["use"] = values["use"][:1]
	rec = fix.post(t, page, perms, values)
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), "Les objets qui emploient ce certificat ont changé")
	assert.Len(t, checkedUse.FindAllString(rec.Body.String(), -1), 1)
	assert.Equal(t, before, fix.methods(t))

	// Nothing chosen: nothing saved, and the page says so.
	values = answer(t, body)
	values.Del("use")
	rec = fix.post(t, page, perms, values)
	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Contains(t, rec.Body.String(), "Rien n&#39;a été enregistré")
	assert.Contains(t, rec.Body.String(), "Cochez au moins un objet")

	// The checks asked for again save nothing.
	values = answer(t, body)
	values.Set("step", "check")
	rec = fix.post(t, page, perms, values)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, before, fix.methods(t))

	// A text that is no certificate.
	rec = fix.post(t, page, perms, url.Values{"cert_pem": {"pas un certificat"}})
	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Contains(t, rec.Body.String(), "Le contenu déposé ne contient pas de certificat lisible")

	// Nothing given.
	rec = fix.post(t, page, perms, url.Values{})
	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)

	// More than the page reads.
	rec = fix.post(t, page, perms, url.Values{"cert_pem": {strings.Repeat("A", 2<<20)}})
	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)

	// A certificate the user may not see.
	rec = fix.post(t, page, model.PermRulesRead, url.Values{"cert_pem": {renewal}})
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestReplacePageKeepsTheCurrentCertificateUntilTheNewOneStarts(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	page := sheetOf(t, "presented", fix.shared) + "/replace"
	ahead, _ := signedBy(t, fix.sharedKey(t), sharedName, now.Add(5*day), now.Add(300*day))

	rec := fix.post(t, page, model.PermAll, url.Values{"cert_pem": {ahead}})
	require.Equal(t, http.StatusOK, rec.Code)

	body := rec.Body.String()
	assert.Contains(t, body, "Le certificat actuel reste en place")
	assert.NotContains(t, body, `name="keep"`, "nothing to choose")

	// One object left out: the notice tells what was done, and what was not.
	values := answer(t, body)
	values["use"] = values["use"][:2]
	rec = fix.post(t, page, model.PermAll, values)
	require.Equal(t, http.StatusSeeOther, rec.Code, rec.Body.String())

	sheet := fix.get(t, rec.Header().Get("Location"), model.PermAll).Body.String()
	assert.Contains(t, sheet, "Certificat ajouté sur 2 objets")
	assert.Contains(t, sheet, "1 objet garde l&#39;ancien certificat seul")
}

func TestReplacePageCountsTheDaysLostADayBegunIncluded(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	page := sheetOf(t, "presented", fix.shared) + "/replace"

	// The current certificate ends in twelve days.
	for lost, said := range map[time.Duration]string{
		2 * time.Hour:  "plus proche d&#39;un jour",
		60 * time.Hour: "plus proche de 3 jours",
	} {
		sooner, _ := signedBy(t, fix.sharedKey(t), sharedName, now.Add(-time.Hour), now.Add(12*day-lost))

		rec := fix.post(t, page, model.PermAll, url.Values{"cert_pem": {sooner}})
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), said)
	}
}
