package backend

import (
	"fmt"
	"net/http"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/common"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/locale"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
)

func withPermissions(perm model.PermsMask, next http.Handler) http.HandlerFunc {
	return withAccess(func(perms model.PermsMask) bool { return perms.HasPermission(perm) }, next)
}

// withAccess serves a page to the users whose rights pass the given test, and
// refuses it to the others: for a page that opens with one of several rights.
func withAccess(allowed func(model.PermsMask) bool, next http.Handler) http.HandlerFunc {
	errorsLocalization := locale.ParseLocalizationFile(locale.ErrorsFile)

	return func(w http.ResponseWriter, r *http.Request) {
		user := common.GetUser(r)
		language := locale.GetLanguage(r)

		if !allowed(user.Permissions) {
			text := locale.MakeLocalText(language, errorsLocalization)

			w.WriteHeader(http.StatusForbidden)
			fmt.Fprintln(w, text["unauthorized"])

			return
		}

		next.ServeHTTP(w, r)
	}
}
