package certs_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/constants"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certs"
	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/testhelpers"
)

// get asks the list as a user with the given rights, in French.
func (f *fixture) get(t *testing.T, target string, perms model.PermsMask) *httptest.ResponseRecorder {
	t.Helper()

	return f.getAt(t, target, perms, time.Now())
}

// getAt asks the list at a given moment of the clock of the screen.
func (f *fixture) getAt(t *testing.T, target string, perms model.PermsMask, now time.Time,
) *httptest.ResponseRecorder {
	t.Helper()

	router := mux.NewRouter()
	handlers := certs.New(f.db, testhelpers.GetTestLogger(t))
	handlers.SetNow(func() time.Time { return now })
	handlers.Routes(router.PathPrefix(constants.WebuiPrefix).Subrouter(),
		func(next http.Handler) http.Handler { return next })

	user := &model.User{Username: "tester", Owner: f.db.Config.GatewayName, Permissions: perms}
	ctx := context.WithValue(context.Background(), constants.ContextUserKey, user)
	ctx = context.WithValue(ctx, constants.ContextLanguageKey, "fr")

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody))

	return rec
}

// region cuts the list out of a page: the tiles and the tables, without the
// toolbar and its filters.
func region(t *testing.T, body string) string {
	t.Helper()

	start := strings.Index(body, `<div id="certs-list"`)
	require.GreaterOrEqual(t, start, 0)

	end := strings.Index(body[start:], "<template data-live-error>")
	if end < 0 {
		return body[start:]
	}

	return body[start : start+end]
}

// panel cuts the panel of a group out of a page.
func panel(t *testing.T, body, group string) string {
	t.Helper()

	start := strings.Index(body, `<section class="certs-panel" role="tabpanel" id="`+group+`"`)
	require.GreaterOrEqual(t, start, 0, "panel %q", group)

	end := strings.Index(body[start:], "</section>")
	require.Greater(t, end, 0)

	return body[start : start+end]
}

func TestListShowsEachCertificateInTheGroupOfItsExpiry(t *testing.T) {
	fix := newFixture(t)

	rec := fix.get(t, "/webui/certificates", model.PermAll)
	require.Equal(t, http.StatusOK, rec.Code)

	body := rec.Body.String()

	// Four tiles, tabs of four panels; the most urgent group that holds a
	// certificate is the one shown.
	for _, group := range []string{"expired", "soon", "later", "valid"} {
		assert.Contains(t, body, `id="tab-`+group+`"`)
	}

	assert.Contains(t, body, `id="tab-soon" aria-controls="soon" aria-selected="true"`)
	assert.Contains(t, body, `id="tab-expired" aria-controls="expired" aria-selected="false"`)
	assert.NotContains(t, panel(t, body, "soon"), " hidden")
	assert.Contains(t, panel(t, body, "expired"), " hidden")

	var https model.LocalAgent
	require.NoError(t, fix.db.Get(&https, "name=?", "srv-https").Run())

	// The shared certificate: one row, in twelve days, its first holder
	// linked and the others counted.
	soon := panel(t, body, "soon")
	assert.Equal(t, 1, strings.Count(soon, `class="certs-subject`))
	assert.Contains(t, soon, "mft.exemple.test")
	assert.Contains(t, soon, `href="/webui/servers/`+strconv.FormatInt(https.ID, 10)+`"`)
	assert.Contains(t, soon, `class="w-badge w-badge--neutral certs-more"`)
	assert.Contains(t, soon, `class="certs-role" data-role="presented"`)
	assert.Contains(t, soon, `class="w-status w-status--warn w-status--strong"`)

	later := panel(t, body, "later")
	assert.Contains(t, later, "banque-a.exemple.test")
	assert.Contains(t, later, `data-role="trusted"`)

	valid := panel(t, body, "valid")
	assert.Contains(t, valid, "ac-interne")
	assert.Contains(t, valid, `data-role="authority"`)

	assert.Contains(t, panel(t, body, "expired"), `class="w-empty`)
}

func TestListFollowsTheRightsOfTheUser(t *testing.T) {
	fix := newFixture(t)

	rec := fix.get(t, "/webui/certificates", model.PermServersRead)
	require.Equal(t, http.StatusOK, rec.Code)

	body := region(t, rec.Body.String())
	assert.Contains(t, body, "mft.exemple.test")
	assert.NotContains(t, body, "banque-a", "neither the partner nor the remote account")
	assert.NotContains(t, body, "ac-interne")
	assert.Contains(t, panel(t, body, "soon"), `certs-more">+ 1<`, "two servers: one named, one counted")
}

func TestListSearchAndFilters(t *testing.T) {
	fix := newFixture(t)

	t.Run("Search by the name of a holder", func(t *testing.T) {
		body := region(t, fix.get(t, "/webui/certificates?q=webdav", model.PermAll).Body.String())
		assert.Contains(t, body, "mft.exemple.test")
		assert.NotContains(t, body, "banque-a.exemple.test")
		assert.NotContains(t, body, "ac-interne")
	})

	t.Run("Filter by role", func(t *testing.T) {
		body := region(t, fix.get(t, "/webui/certificates?role=trusted", model.PermAll).Body.String())
		assert.Contains(t, body, "banque-a.exemple.test")
		assert.NotContains(t, body, "mft.exemple.test")
		assert.Contains(t, body, `id="tab-later" aria-controls="later" aria-selected="true"`,
			"the group shown follows what the filters leave")
	})

	t.Run("Filter by kind of object", func(t *testing.T) {
		body := region(t, fix.get(t, "/webui/certificates?kind=authority", model.PermAll).Body.String())
		assert.Contains(t, body, "ac-interne")
		assert.NotContains(t, body, "mft.exemple.test")
	})

	t.Run("An unknown filter value is dropped", func(t *testing.T) {
		body := region(t, fix.get(t, "/webui/certificates?role=nobody&state=never", model.PermAll).Body.String())
		assert.Contains(t, body, "mft.exemple.test")
		assert.Contains(t, body, "banque-a.exemple.test")
	})

	t.Run("The group asked for is the one shown", func(t *testing.T) {
		body := fix.get(t, "/webui/certificates?state=valid", model.PermAll).Body.String()
		assert.Contains(t, body, `id="tab-valid" aria-controls="valid" aria-selected="true"`)
	})
}

func TestListFragmentAndEmptyNode(t *testing.T) {
	fix := newFixture(t)

	t.Run("The list alone, for the update in place", func(t *testing.T) {
		rec := fix.get(t, "/webui/certificates?fragment=list", model.PermAll)
		require.Equal(t, http.StatusOK, rec.Code)

		body := rec.Body.String()
		assert.NotContains(t, body, "<html")
		assert.Contains(t, body, `id="certs-list"`)
		assert.Contains(t, body, "mft.exemple.test")
	})

	t.Run("A node without any certificate", func(t *testing.T) {
		empty := &fixture{db: dbtest.TestDatabase(t)}

		rec := empty.get(t, "/webui/certificates", model.PermAll)
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), `class="w-empty`)
		assert.NotContains(t, rec.Body.String(), `role="tablist"`)
	})
}

// The clock moved past the end of the shared certificate: it is expired, the
// two holders of a single certificate presented by the gateway are worded in
// the singular.
func TestListAtAFixedClock(t *testing.T) {
	fix := newFixture(t)

	body := region(t, fix.getAt(t, "/webui/certificates", model.PermAll, time.Now().Add(20*day)).Body.String())

	assert.Contains(t, body, `id="tab-expired" aria-controls="expired" aria-selected="true"`)

	expired := panel(t, body, "expired")
	assert.Contains(t, expired, "mft.exemple.test")
	assert.Contains(t, expired, `class="w-status w-status--ko w-status--strong">Expiré depuis 8 j<`)
	assert.Contains(t, body, "dont 1 présenté par la passerelle")
	assert.Contains(t, body, "1 certificat, Expirés")
	assert.NotContains(t, body, "1 certificats")
}

// A certificate that ends within the day says so, not "in 0 days".
func TestListWordsTheLastDay(t *testing.T) {
	fix := newFixture(t)

	soon := region(t, fix.getAt(t, "/webui/certificates", model.PermAll, time.Now().Add(12*day-3*time.Hour)).Body.String())
	// templ escapes the apostrophe: the words are matched up to it.
	assert.Contains(t, soon, ">Expire aujourd")
	assert.NotContains(t, soon, "Dans 0 j")

	late := region(t, fix.getAt(t, "/webui/certificates", model.PermAll, time.Now().Add(12*day+3*time.Hour)).Body.String())
	assert.Contains(t, late, ">Expiré aujourd")
	assert.NotContains(t, late, "depuis 0 j")
}

func TestListSortAndPages(t *testing.T) {
	fix := newFixture(t)

	// Eleven more authorities in the group beyond ninety days: twelve rows.
	for i := range 11 {
		cert, _ := certPEM(t, "ac-"+string(rune('b'+i)), time.Duration(500+i)*day)
		require.NoError(t, fix.db.Insert(&model.Authority{
			Name: "autorite-" + string(rune('b'+i)), Type: auth.AuthorityTLS, PublicIdentity: cert,
		}).Run())
	}

	t.Run("The first page of ten, the nearest end first", func(t *testing.T) {
		valid := panel(t, fix.get(t, "/webui/certificates?state=valid", model.PermAll).Body.String(), "valid")
		assert.Equal(t, 10, strings.Count(valid, `class="certs-subject`))
		assert.Less(t, strings.Index(valid, ">ac-interne<"), strings.Index(valid, ">ac-b<"))
		assert.Contains(t, valid, "Certificats 1 à 10 sur 12")
		assert.Contains(t, valid, `aria-sort="ascending"`)
	})

	t.Run("The second page", func(t *testing.T) {
		valid := panel(t, fix.get(t, "/webui/certificates?state=valid&page=2", model.PermAll).Body.String(), "valid")
		assert.Equal(t, 2, strings.Count(valid, `class="certs-subject`))
		assert.Contains(t, valid, "Certificats 11 à 12 sur 12")
	})

	t.Run("Sorted by certificate, descending", func(t *testing.T) {
		valid := panel(t,
			fix.get(t, "/webui/certificates?state=valid&sort=subject&dir=desc", model.PermAll).Body.String(), "valid")
		assert.Less(t, strings.Index(valid, ">ac-l<"), strings.Index(valid, ">ac-k<"))
		assert.NotContains(t, valid, ">ac-b<", "the first names are on the second page")
	})

	t.Run("The sort and the page are those of the group shown only", func(t *testing.T) {
		body := fix.get(t, "/webui/certificates?state=valid&sort=subject&dir=desc&page=2", model.PermAll).Body.String()
		later := panel(t, body, "later")
		assert.Contains(t, later, "banque-a.exemple.test", "the other groups start at their first page")
		assert.Contains(t, later, `aria-sort="ascending"`)
	})
}

func TestListStates(t *testing.T) {
	fix := newFixture(t)

	t.Run("A search without a result offers to clear it", func(t *testing.T) {
		body := region(t, fix.get(t, "/webui/certificates?q=introuvable", model.PermAll).Body.String())
		assert.Contains(t, body, `class="w-empty`)
		assert.Contains(t, body, "introuvable")
		assert.NotContains(t, body, `role="tablist"`)
	})

	t.Run("Filters without a result offer to reset them", func(t *testing.T) {
		body := region(t, fix.get(t, "/webui/certificates?role=trusted&kind=server", model.PermAll).Body.String())
		assert.Contains(t, body, `class="w-empty`)
		assert.Contains(t, body, "reset=1")
	})

	t.Run("A protocol or an issuer the list does not hold is dropped", func(t *testing.T) {
		// The addresses of the list (tiles, sort, pages) no longer carry them;
		// the language links of the chrome repeat the address asked.
		body := region(t, fix.get(t, "/webui/certificates?protocol=inconnu&issuer=personne", model.PermAll).Body.String())
		assert.Contains(t, body, "mft.exemple.test")
		assert.NotContains(t, body, "inconnu")
		assert.NotContains(t, body, "personne")
	})

	t.Run("A user who may read none of the holders", func(t *testing.T) {
		rec := fix.get(t, "/webui/certificates", model.PermTransfersRead)
		require.Equal(t, http.StatusOK, rec.Code)

		body := rec.Body.String()
		assert.Contains(t, body, `class="w-empty`)
		assert.Contains(t, body, "certs-empty--rights")

		for _, name := range []string{"mft.exemple.test", "banque-a", "ac-interne", "srv-https"} {
			assert.NotContains(t, body, name)
		}
	})

	t.Run("The filters offered follow the rights too", func(t *testing.T) {
		body := fix.get(t, "/webui/certificates", model.PermServersRead).Body.String()
		assert.NotContains(t, body, "banque-a")
		assert.NotContains(t, body, "ac-interne")
	})

	t.Run("The toolbar carries the group, the sort and the rows per page through a new search", func(t *testing.T) {
		body := fix.get(t, "/webui/certificates", model.PermAll).Body.String()
		assert.Contains(t, body, `data-live-carry="state sort dir size"`)
	})

	t.Run("A reading that fails says so", func(t *testing.T) {
		broken := newFixture(t)
		require.NoError(t, broken.db.Exec("DROP TABLE auth_authorities"))

		rec := broken.get(t, "/webui/certificates", model.PermAll)
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.Contains(t, rec.Body.String(), `w-banner--ko`)
		assert.NotContains(t, rec.Body.String(), "auth_authorities")
	})
}
