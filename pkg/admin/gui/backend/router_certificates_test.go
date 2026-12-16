package backend

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/constants"
	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/testhelpers"
)

// TestCertificatesRouter checks that the certificates screen opens with the
// right to read one of the kinds of objects that hold a certificate (the
// servers, the partners, the administration for the authorities), is refused
// without any of them, and serves GET only.
func TestCertificatesRouter(t *testing.T) {
	t.Parallel()

	db := dbtest.TestDatabase(t)
	router := mux.NewRouter()
	MakeCertificatesRouter(router, db, testhelpers.GetTestLogger(t))

	serveAt := func(perms model.PermsMask, method, target string) int {
		ctx := context.WithValue(context.Background(), constants.ContextUserKey,
			&model.User{Username: "reader", Owner: "gw-test", Permissions: perms})
		ctx = context.WithValue(ctx, constants.ContextLanguageKey, "en")

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, method, target, nil))

		return rec.Code
	}
	serve := func(perms model.PermsMask, method string) int { return serveAt(perms, method, "/certificates") }

	for name, perms := range map[string]model.PermsMask{
		"the servers": model.PermServersRead, "the partners": model.PermPartnersRead,
		"the administration": model.PermAdminRead,
	} {
		assert.Equal(t, http.StatusOK, serve(perms, http.MethodGet), "a user who reads %s", name)
	}

	assert.Equal(t, http.StatusForbidden, serve(0, http.MethodGet), "a user without any right")
	assert.Equal(t, http.StatusForbidden, serve(model.PermTransfersRead|model.PermRulesRead|model.PermUsersRead,
		http.MethodGet), "a user who reads none of the holders")
	assert.Equal(t, http.StatusMethodNotAllowed, serve(model.PermAll, http.MethodPost))

	// The export, the sheet of a certificate and its download stand behind the
	// same door, and read only.
	sheet := "/certificates/presented/" + strings.Repeat("0", 64)

	for _, target := range []string{"/certificates/export", sheet, sheet + "/download"} {
		assert.Equal(t, http.StatusForbidden, serveAt(model.PermTransfersRead, http.MethodGet, target), target)
		assert.Equal(t, http.StatusMethodNotAllowed, serveAt(model.PermAll, http.MethodPost, target), target)
	}

	assert.Equal(t, http.StatusOK, serveAt(model.PermServersRead, http.MethodGet, "/certificates/export"))
	assert.Equal(t, http.StatusNotFound, serveAt(model.PermServersRead, http.MethodGet, sheet))
}
