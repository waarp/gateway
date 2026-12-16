package config

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/common"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/constants"
	"code.waarp.fr/apps/gateway/gateway/pkg/backup"
	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/testhelpers"
)

const (
	permRead  = model.PermAdminRead
	permWrite = model.PermAdminRead | model.PermAdminWrite

	// The secrets of the fixtures: never in a redacted export.
	secretPassword = "partner-password-never-shown"
	secretSMTP     = "smtp-password-never-shown"
)

// suite is a database, the handlers on it and the router that names their
// routes as the web interface does.
type suite struct {
	db     *database.DB
	router *mux.Router
}

func newSuite(t *testing.T) *suite {
	t.Helper()

	s := &suite{db: dbtest.TestDatabase(t), router: mux.NewRouter()}
	h := New(s.db, testhelpers.GetTestLogger(t))

	r := s.router.PathPrefix(constants.WebuiPrefix).Subrouter()
	r.Path(pagePath).Methods(http.MethodGet).HandlerFunc(h.Page)
	r.Path(exportPath).Methods(http.MethodGet).HandlerFunc(h.Export)
	r.Path(importPath).Methods(http.MethodPost).HandlerFunc(h.Import)

	return s
}

// fixtures: two rules, a server with its TLS certificate, a partner whose
// account has a password, an SMTP credential: something in clear to export.
func (s *suite) fixtures(t *testing.T) {
	t.Helper()

	for _, rule := range []*model.Rule{
		{Name: "releves", IsSend: true, Path: "releves"},
		{Name: "commandes", IsSend: false, Path: "commandes"},
	} {
		require.NoError(t, s.db.Insert(rule).Run())
	}

	server := &model.LocalAgent{Name: "srv-https", Protocol: "https", Address: types.Addr("localhost", 8443)}
	require.NoError(t, s.db.Insert(server).Run())
	require.NoError(t, s.db.Insert(&model.Credential{
		LocalAgentID: server.NullableID(), Name: "cert-localhost", Type: auth.TLSCertificate,
		Value: testhelpers.LocalhostCert, Value2: testhelpers.LocalhostKey,
	}).Run())

	partner := &model.RemoteAgent{Name: "banque-demo", Protocol: "sftp", Address: types.Addr("localhost", 10022)}
	require.NoError(t, s.db.Insert(partner).Run())
	account := &model.RemoteAccount{RemoteAgentID: partner.ID, Login: "prod"}
	require.NoError(t, s.db.Insert(account).Run())
	require.NoError(t, s.db.Insert(&model.Credential{
		RemoteAccountID: account.NullableID(), Name: "password", Type: auth.Password, Value: secretPassword,
	}).Run())

	require.NoError(t, s.db.Insert(&model.SMTPCredential{
		EmailAddress: "noreply@example.org", ServerAddress: types.Addr("smtp.example.org", 587),
		Login: "noreply", Password: secretSMTP,
	}).Run())
}

func (s *suite) request(t *testing.T, perms model.PermsMask, method, target string, body *bytes.Buffer,
	contentType string,
) *httptest.ResponseRecorder {
	t.Helper()

	user := &model.User{Username: "tester", Owner: "gw-test", Permissions: perms}
	ctx := context.WithValue(context.Background(), constants.ContextUserKey, user)
	ctx = context.WithValue(ctx, constants.ContextLanguageKey, "fr")

	var req *http.Request
	if body != nil {
		req = httptest.NewRequestWithContext(ctx, method, target, body)
		req.Header.Set("Content-Type", contentType)
	} else {
		req = httptest.NewRequestWithContext(ctx, method, target, nil)
	}

	rec := httptest.NewRecorder()
	s.router.ServeHTTP(rec, req)

	return rec
}

func (s *suite) get(t *testing.T, perms model.PermsMask, target string) *httptest.ResponseRecorder {
	t.Helper()

	return s.request(t, perms, http.MethodGet, target, nil, "")
}

// upload posts the import form as multipart: the fields, then the file of
// the given name and content (none when the name is empty).
func (s *suite) upload(t *testing.T, fields url.Values, name string, content []byte) *httptest.ResponseRecorder {
	t.Helper()

	body := &bytes.Buffer{}
	w := multipart.NewWriter(body)

	for key, values := range fields {
		for _, v := range values {
			require.NoError(t, w.WriteField(key, v))
		}
	}

	if name != "" {
		part, err := w.CreateFormFile(fieldFile, name)
		require.NoError(t, err)
		_, err = part.Write(content)
		require.NoError(t, err)
	}

	require.NoError(t, w.Close())

	return s.request(t, permWrite, http.MethodPost, "/webui"+importPath, body, w.FormDataContentType())
}

// redirected asserts a 303 to the page and returns the query it carries.
func redirected(t *testing.T, rec *httptest.ResponseRecorder) url.Values {
	t.Helper()

	require.Equal(t, http.StatusSeeOther, rec.Code, rec.Body.String())

	u, err := url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "/webui/config", u.Path)

	return u.Query()
}

func (s *suite) rules(t *testing.T) []string {
	t.Helper()

	var rules model.Rules
	require.NoError(t, s.db.Select(&rules).OrderBy("name", true).Run())

	names := make([]string, 0, len(rules))
	for _, r := range rules {
		names = append(names, r.Name)
	}

	return names
}

func allTargets() url.Values {
	v := url.Values{}
	for _, c := range categories {
		v.Add(fieldTarget, c)
	}

	return v
}

func TestPage(t *testing.T) {
	t.Parallel()

	t.Run("Given a user who may write", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		rec := s.get(t, permWrite, "/webui/config")
		require.Equal(t, http.StatusOK, rec.Code)
		body := rec.Body.String()

		assert.Contains(t, body, "<title>Import et export de la configuration · gw-test · Waarp Gateway</title>")
		assert.Contains(t, body, `<h1 class="w-page-header__title">Import et export de la configuration</h1>`)
		assert.Contains(t, body, `<li><span>Administration</span></li><li><span aria-current="page">Import et export de la configuration</span></li>`)
		assert.Contains(t, body, `href="/webui/config" aria-current="page"`, "the entry of the sidebar")

		// One form for the three cards, not guarded against leaving; the
		// categories once, all checked.
		assert.Contains(t, body, `<form class="w-form cfg-form" method="post" action="/webui/config/import" enctype="multipart/form-data" id="cfg-form" data-noguard>`)
		assert.Equal(t, 1, strings.Count(body, `<form class="w-form cfg-form"`), "one form for the three cards")
		assert.Len(t, regexp.MustCompile(`id="cfg-cat-[a-z]+" name="target" value="[a-z]+" checked aria-describedby="cfg-cat-h">`).FindAllString(body, -1),
			len(categories), "every category once, checked")
		assert.Contains(t, body, `<input type="checkbox" id="cfg-cat-servers" name="target" value="servers" checked aria-describedby="cfg-cat-h"> <span>Serveurs locaux, avec leurs comptes et leur authentification</span>`)

		// The one-line labels first, the two long ones (servers, partners) last.
		var order []string
		for _, m := range regexp.MustCompile(`id="cfg-cat-([a-z]+)" name="target"`).FindAllStringSubmatch(body, -1) {
			order = append(order, m[1])
		}
		assert.Equal(t, []string{"clients", "rules", "users", "clouds", "snmp", "authorities", "keys", "email", "filewatchers",
			"servers", "partners"}, order, "the order of the card")

		// The export card: YAML, the secrets replaced by markers (the warning
		// on a file in clear stays in the page, the stylesheet hides it while
		// the option is checked), an outline button that names its route.
		assert.Contains(t, body, `<input type="radio" name="format" value="json">`)
		assert.Contains(t, body, `<input type="radio" name="format" value="yaml" checked>`)
		assert.Contains(t, body, `<input type="checkbox" name="redact" value="1" id="cfg-redact" checked aria-describedby="cfg-redact-h"> <span>Remplacer les secrets et les certificats par des repères</span>`)
		assert.Contains(t, body, `<strong>Le fichier contient les secrets en clair.</strong>`)
		assert.Contains(t, body, `<button class="w-btn w-btn--outline-dark" type="submit" formaction="/webui/config/export" formmethod="get" formnovalidate id="cfg-export-go">Exporter la configuration</button>`)

		// The import card: the file, the options, the simulation first, one
		// primary action.
		assert.Contains(t, body, `<input type="file" id="cfg-file" name="file" accept=".json,.yaml,.yml,application/json,application/yaml" aria-describedby="cfg-file-h">`)
		assert.NotContains(t, body, `name="file" accept=".json,.yaml,.yml,application/json,application/yaml" required`, "the export must submit without a file")
		assert.Contains(t, body, `L&#39;import est tout ou rien : la première erreur annule l&#39;ensemble.`)
		assert.Contains(t, body, `<input type="checkbox" name="restart" value="1"> <span>Redémarrer les services concernés (serveurs locaux, clients, surveillances)</span>`)
		assert.Contains(t, body, `<input type="checkbox" name="reset" value="1" id="cfg-reset"> <span>Vider ces catégories avant l&#39;import</span>`)
		assert.Contains(t, body, `<input type="checkbox" name="reset_confirm" value="1" id="cfg-reset-confirm" aria-describedby="cfg-confirm-h"> <span>Je confirme la suppression</span>`)
		assert.Contains(t, body, `name="action" value="simulate" id="cfg-simulate">Simuler l&#39;import</button>`)
		assert.Contains(t, body, `<button class="w-btn w-btn--primary cfg-go" type="submit" name="action" value="import" id="cfg-import-go">Importer</button>`)
		assert.Contains(t, body, `<button class="w-btn w-btn--danger cfg-go-reset" type="submit" name="action" value="import" id="cfg-import-reset-go">Vider et importer</button>`)
		assert.Equal(t, 1, strings.Count(body, "w-btn--primary"), "one primary action on the page")
		assert.NotContains(t, body, "w-toast--")
	})

	t.Run("Given a user who may only read", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		body := s.get(t, permRead, "/webui/config").Body.String()

		assert.Contains(t, body, `id="cfg-export-go">`, "the export is for the reader")
		assert.NotContains(t, body, `id="cfg-file"`, "no import form")
		assert.Contains(t, body, `<p class="w-empty__title">L&#39;import demande le droit d&#39;écriture sur l&#39;administration.</p>`)
	})

	t.Run("Given the results of the previous action", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		body := s.get(t, permWrite, "/webui/config?done=simulated&categories=R%C3%A8gles+de+transfert").Body.String()
		assert.Contains(t, body, `<strong>Le fichier est valide : l&#39;import passerait (Règles de transfert).</strong>`)
		assert.NotContains(t, body, "redémarrés")

		body = s.get(t, permWrite, "/webui/config?done=imported&categories=Utilisateurs&restarted=1").Body.String()
		assert.Contains(t, body, `<strong>Configuration importée (Utilisateurs).</strong>`)
		assert.Contains(t, body, `Les services concernés ont été redémarrés.`)

		body = s.get(t, permWrite, "/webui/config?done=bogus").Body.String()
		assert.NotContains(t, body, "w-toast--")
	})
}

func TestExport(t *testing.T) {
	t.Parallel()

	t.Run("Given categories and a format", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)

		rec := s.get(t, permRead, "/webui/config/export?target=rules&target=users&target=bogus&format=yaml")
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "application/yaml; charset=utf-8", rec.Header().Get("Content-Type"))
		assert.Regexp(t, regexp.MustCompile(`^attachment; filename="waarp-gateway-gw-test-\d{8}-\d{6}\.yaml"$`),
			rec.Header().Get("Content-Disposition"))
		body := rec.Body.String()
		assert.True(t, strings.HasPrefix(body, "# Created on "), "the header of the product: %q", body[:40])
		assert.Contains(t, body, "rules:\n")
		assert.Contains(t, body, "- name: commandes\n")
		assert.Contains(t, body, "users:\n")
		assert.NotContains(t, body, "locals:", "an unchosen category")
		assert.NotContains(t, body, "bogus")

		rec = s.get(t, permRead, "/webui/config/export?target=rules")
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "application/yaml; charset=utf-8", rec.Header().Get("Content-Type"), "YAML by default")
		assert.Regexp(t, `\.yaml"$`, rec.Header().Get("Content-Disposition"))
		assert.Contains(t, rec.Body.String(), "rules:\n")

		rec = s.get(t, permRead, "/webui/config/export?target=rules&format=json")
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"), "JSON when asked")
		assert.Regexp(t, `\.json"$`, rec.Header().Get("Content-Disposition"))

		var data map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &data))
		assert.Len(t, data["rules"], 2)
		assert.NotContains(t, data, "users")
	})

	t.Run("Given the secrets in clear, then replaced by markers", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)

		clear := s.get(t, permRead, "/webui/config/export?target=servers&target=partners&target=email&format=json").Body.String()
		assert.Contains(t, clear, secretPassword)
		assert.Contains(t, clear, secretSMTP)
		assert.Contains(t, clear, "BEGIN CERTIFICATE")
		assert.NotContains(t, clear, "__PWD__")

		rec := s.get(t, permRead, "/webui/config/export?target=servers&target=partners&target=email&format=json&redact=1")
		require.Equal(t, http.StatusOK, rec.Code)
		assert.Regexp(t, `-markers\.json"$`, rec.Header().Get("Content-Disposition"), "the file says it")
		body := rec.Body.String()
		assert.NotContains(t, body, secretPassword)
		assert.NotContains(t, body, secretSMTP)
		assert.NotContains(t, body, "BEGIN CERTIFICATE")
		assert.NotContains(t, body, "PRIVATE KEY")
		assert.Contains(t, body, `"__PWD__partners/banque-demo/prod:password"`)
		assert.Contains(t, body, `"__PEM__$GWPKIDIR/servers/srv-https/cert-localhost.pem"`)
		assert.Contains(t, body, `"__KEY__$GWPKIDIR/servers/srv-https/cert-localhost.key"`)
		assert.Contains(t, body, `"__PWD__smtp/noreply@example.org:password"`)
		assert.Contains(t, body, `"name": "srv-https"`, "the rest of the configuration is whole")
	})

	t.Run("Given no category", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)

		for _, target := range []string{"", "?target=bogus&format=yaml&redact=1"} {
			rec := s.get(t, permRead, "/webui/config/export"+target)
			require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
			body := rec.Body.String()
			assert.Contains(t, body, `<span class="w-field__error" id="cfg-cat-h">`)
			assert.Contains(t, body, `Choisissez au moins une catégorie`)
			assert.Contains(t, body, `<h1 class="w-page-header__title">Import et export de la configuration</h1>`, "the page comes back")
		}

		body := s.get(t, permRead, "/webui/config/export?target=bogus&format=yaml&redact=1").Body.String()
		assert.Contains(t, body, `<input type="radio" name="format" value="yaml" checked>`, "the format posted stays")
		assert.Contains(t, body, `id="cfg-redact" checked`, "the option posted stays")
		assert.NotContains(t, body, `value="servers" checked`, "the categories posted stay")
	})
}

func TestImport(t *testing.T) {
	t.Parallel()

	newRule := []byte(`{"rules": [{"name": "imported", "isSend": true, "path": "imported"}]}`)

	t.Run("Given a simulation of the export of the instance", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)

		export := s.get(t, permRead, "/webui/config/export?"+allTargets().Encode()).Body.Bytes()
		fields := allTargets()
		fields.Set(fieldAction, actionSimulate)
		fields.Set(fieldRestart, "1")

		// The export asked without a format is YAML: the file is named so.
		query := redirected(t, s.upload(t, fields, "export.yaml", export))
		assert.Equal(t, doneSimulated, query.Get(doneParam))
		assert.Equal(t, "Clients locaux, Règles de transfert, Utilisateurs, Instances cloud, SNMP, Autorités d'authentification, "+
			"Clés cryptographiques, E-mail, identifiants SMTP et modèles, Surveillances de partenaires, "+
			"Serveurs locaux, avec leurs comptes et leur authentification, Partenaires distants, avec leurs comptes et "+
			"leur authentification", query.Get(categoriesParam), "the categories in the order of the card")
		assert.Empty(t, query.Get(restartedParam), "no restart on a simulation")
		assert.Equal(t, []string{"commandes", "releves"}, s.rules(t), "nothing changed")
	})

	t.Run("Given an import of a new rule", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)

		fields := url.Values{fieldTarget: {"rules"}, fieldAction: {actionImport}, fieldRestart: {"1"}}
		query := redirected(t, s.upload(t, fields, "conf.JSON", newRule))
		assert.Equal(t, doneImported, query.Get(doneParam))
		assert.Equal(t, "Règles de transfert", query.Get(categoriesParam))
		assert.Equal(t, "1", query.Get(restartedParam))
		assert.Equal(t, []string{"commandes", "imported", "releves"}, s.rules(t))
	})

	t.Run("Given an import that empties the category first", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)

		yamlRule := []byte("rules:\n- name: imported\n  isSend: true\n  path: imported\n")
		fields := url.Values{fieldTarget: {"rules"}, fieldAction: {actionImport}, fieldReset: {"1"}, fieldFormat: {formatJSON}}
		rec := s.upload(t, fields, "conf.yaml", yamlRule)
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code, "without the confirmation")
		body := rec.Body.String()
		assert.Contains(t, body, `<span class="w-field__error" id="cfg-confirm-h">`)
		assert.Contains(t, body, `Confirmez la suppression pour vider les catégories`)
		assert.Contains(t, body, `name="reset" value="1" id="cfg-reset" checked>`, "the options posted stay")
		assert.Contains(t, body, `id="cfg-cat-rules" name="target" value="rules" checked`, "the categories posted stay")
		assert.NotContains(t, body, `id="cfg-cat-users" name="target" value="users" checked`)
		assert.Contains(t, body, `<input type="radio" name="format" value="json" checked>`, "the export choices posted stay")
		assert.NotContains(t, body, `id="cfg-redact" checked`, "the markers option, unchecked by the user, stays so")
		assert.Equal(t, []string{"commandes", "releves"}, s.rules(t), "nothing changed")

		fields.Set(fieldResetConfirm, "1")
		query := redirected(t, s.upload(t, fields, "conf.yaml", yamlRule))
		assert.Equal(t, doneImported, query.Get(doneParam))
		assert.Equal(t, []string{"imported"}, s.rules(t), "the rules of the instance are gone")
	})

	t.Run("Given a file the product refuses", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)

		fields := url.Values{fieldTarget: {"rules"}, fieldAction: {actionSimulate}}
		rec := s.upload(t, fields, "conf.json", []byte(`{"rules": [{"name": "", "isSend": true, "path": "x"}]}`))
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		body := rec.Body.String()
		assert.Contains(t, body, `<strong>L&#39;import a été refusé.</strong>`)
		assert.Contains(t, body, `<pre class="cfg-reason"><code>`)
		assert.Contains(t, body, `the rule&#39;s name cannot be empty`, "the message of the product, as is")
		assert.Equal(t, []string{"commandes", "releves"}, s.rules(t))
	})

	t.Run("Given a file that cannot be read", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		fields := url.Values{fieldTarget: {"rules"}, fieldAction: {actionSimulate}}

		rec := s.upload(t, fields, "conf.json", []byte(`{"rules": [`))
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code, "never a 500")
		body := rec.Body.String()
		assert.Contains(t, body, `Le fichier n&#39;est pas un JSON ou un YAML valide.`)
		assert.Contains(t, body, `failed to deserialize file`)

		rec = s.upload(t, fields, "conf.txt", []byte(`{}`))
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		assert.Contains(t, rec.Body.String(), `Choisissez un fichier .json, .yaml ou .yml`)

		rec = s.upload(t, fields, "", nil)
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		assert.Contains(t, rec.Body.String(), `Choisissez le fichier à importer`)

		rec = s.request(t, permWrite, http.MethodPost, "/webui/config/import",
			bytes.NewBufferString(fields.Encode()), "application/x-www-form-urlencoded")
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code, "not even a multipart form")
		assert.Contains(t, rec.Body.String(), `Choisissez le fichier à importer`)
	})

	t.Run("Given a file that still carries markers", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)

		fields := url.Values{fieldTarget: {"partners"}, fieldAction: {actionImport}}
		marked := []byte(`{"remotes": [{"name": "banque-demo", "protocol": "sftp", "address": "localhost:10022",` +
			` "accounts": [{"login": "prod", "credentials": [{"name": "password", "type": "password",` +
			` "value": "__PWD__partners/banque-demo/prod:password"}]}]}]}`)
		rec := s.upload(t, fields, "marked.json", marked)
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		assert.Contains(t, rec.Body.String(), `Le fichier porte encore des repères de secrets`)

		// The same marker in a value of a YAML file, under a harmless comment.
		// The password of an account is a nullable string master does not read from
		// YAML yet (a string is refused, an empty mapping is written): the marker sits
		// in a credential value, as in the JSON file above.
		markedYAML := []byte("# Export of the demonstration instance.\nremotes:\n- name: banque-demo\n  protocol: sftp\n" +
			"  address: localhost:10022\n  accounts:\n  - login: prod\n    credentials:\n    - name: password\n" +
			"      type: password\n      value: __PWD__partners/banque-demo/prod:password\n")
		rec = s.upload(t, fields, "marked.yaml", markedYAML)
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		assert.Contains(t, rec.Body.String(), `Le fichier porte encore des repères de secrets`)

		var cred model.Credential
		require.NoError(t, s.db.Get(&cred, "name=?", "password").Run())
		assert.Equal(t, secretPassword, cred.Value, "the marker did not become the password")

		// A comment that cites the markers is not one: the file passes.
		commented := []byte("# Markers (__PWD__, __KEY__, __PEM__) filled by the tooling on 2026-10-29.\n" +
			"rules:\n- name: imported # the rule a __PWD__ marker once stood next to\n  isSend: true\n  path: imported\n")
		query := redirected(t, s.upload(t, url.Values{fieldTarget: {"rules"}, fieldAction: {actionSimulate}}, "commented.yaml", commented))
		assert.Equal(t, doneSimulated, query.Get(doneParam))
		assert.Equal(t, []string{"commandes", "releves"}, s.rules(t), "a simulation changes nothing")
	})

	// The extension is accepted whatever its case: the file is read in the
	// format it names, and its markers are looked for in that format.
	t.Run("Given a file whose extension is in upper case", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		fields := url.Values{fieldTarget: {"rules"}, fieldAction: {actionSimulate}}

		query := redirected(t, s.upload(t, fields, "CONF.YAML",
			[]byte("# A __PWD__ marker in a comment.\nrules:\n- name: imported\n  isSend: true\n  path: imported\n")))
		assert.Equal(t, doneSimulated, query.Get(doneParam))

		rec := s.upload(t, fields, "CONF.YML", []byte("rules:\n- name: __PWD__x:y\n  isSend: true\n  path: imported\n"))
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		assert.Contains(t, rec.Body.String(), `Le fichier porte encore des repères de secrets`)
	})

	// The import hashes the password of a local account as soon as it reads
	// the file: the markers are looked for before, in what the file says.
	t.Run("Given a marker as the password of a local account", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		fields := url.Values{fieldTarget: {"servers"}, fieldAction: {actionImport}}

		marked := []byte(`{"locals": [{"name": "srv-sftp", "protocol": "sftp", "address": "localhost:10022",` +
			` "accounts": [{"login": "alice", "credentials": [{"name": "password", "type": "password",` +
			` "value": "__PWD__servers/srv-sftp/alice:password"}]}]}]}`)
		rec := s.upload(t, fields, "marked.json", marked)
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		assert.Contains(t, rec.Body.String(), `Le fichier porte encore des repères de secrets`)

		markedYAML := []byte("locals:\n- name: srv-sftp\n  protocol: sftp\n  address: localhost:10022\n" +
			"  accounts:\n  - login: alice\n    credentials:\n    - name: password\n      type: password\n" +
			"      value: __PWD__servers/srv-sftp/alice:password\n")
		rec = s.upload(t, fields, "marked.yaml", markedYAML)
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		assert.Contains(t, rec.Body.String(), `Le fichier porte encore des repères de secrets`)

		var servers model.LocalAgents
		require.NoError(t, s.db.Select(&servers).Run())
		assert.Empty(t, servers, "nothing was imported")

		// The markers are told before the import reads the file at all: a
		// file the import cannot read is refused for its markers first.
		rec = s.upload(t, fields, "marked.json", []byte(`{"locals": "not a list", "note": "__PWD__x:y"}`))
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		assert.Contains(t, rec.Body.String(), `Le fichier porte encore des repères de secrets`)
	})

	// The export of the page, markers in place of the secrets as it offers by
	// default, is not a file to import as it is.
	t.Run("Given the export with markers of a server and its account, imported back", func(t *testing.T) {
		t.Parallel()

		const accountPassword = "account-password-never-shown"

		s := newSuite(t)

		server := &model.LocalAgent{Name: "srv-sftp", Protocol: "sftp", Address: types.Addr("localhost", 10022)}
		require.NoError(t, s.db.Insert(server).Run())
		account := &model.LocalAccount{LocalAgentID: server.ID, Login: "alice"}
		require.NoError(t, s.db.Insert(account).Run())
		require.NoError(t, s.db.Insert(&model.Credential{
			LocalAccountID: account.NullableID(), Name: "password", Type: auth.Password, Value: accountPassword,
		}).Run())

		var before model.Credential
		require.NoError(t, s.db.Get(&before, "name=?", "password").Run())

		for _, format := range []string{"yaml", "json"} {
			exported := s.get(t, permRead, "/webui/config/export?target=servers&redact=1&format="+format)
			require.Equal(t, http.StatusOK, exported.Code)
			require.Contains(t, exported.Body.String(), "__PWD__servers/srv-sftp/alice:password")

			rec := s.upload(t, url.Values{fieldTarget: {"servers"}, fieldAction: {actionImport}},
				"exported."+format, exported.Body.Bytes())
			require.Equal(t, http.StatusUnprocessableEntity, rec.Code, format)
			assert.Contains(t, rec.Body.String(), `Le fichier porte encore des repères de secrets`)

			var after model.Credential
			require.NoError(t, s.db.Get(&after, "name=?", "password").Run())
			assert.Equal(t, before.Value, after.Value, "the marker did not become the password (%s)", format)
		}
	})

	t.Run("Given no category", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		rec := s.upload(t, url.Values{fieldAction: {actionSimulate}}, "conf.json", newRule)
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		body := rec.Body.String()
		assert.Contains(t, body, `<span class="w-field__error" id="cfg-cat-h">`)
		assert.Contains(t, body, `Choisissez au moins une catégorie`)
		assert.NotContains(t, body, `id="cfg-cat-rules" name="target" value="rules" checked`, "the categories posted stay")
	})
}

func TestFileName(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.October, 24, 18, 30, 5, 0, time.FixedZone("CEST", 2*3600))
	assert.Equal(t, "waarp-gateway-gw-prod-20261024-183005.json", fileName("gw-prod", formatJSON, false, now))
	assert.Equal(t, "waarp-gateway-gw-prod-20261024-183005-markers.yaml", fileName("gw-prod", formatYAML, true, now))
	assert.Equal(t, "waarp-gateway-Passerelle-de-recette-20261024-183005.yaml", fileName("Passerelle de recette !", formatYAML, false, now))
	assert.Equal(t, "waarp-gateway-gateway-20261024-183005.json", fileName("///", formatJSON, false, now))
}

// The page that follows an import, simulated or not, lists what the import
// left aside or took with a reservation: the operator does not read the log
// to learn it. The list stays in the gateway: the address of the page only
// carries what finds it again.
func TestImportShowsItsWarnings(t *testing.T) {
	t.Parallel()

	file := []byte(`{"remotes": [{"name": "banque", "protocol": "sftp", "address": "localhost:10022",
		"accounts": [{"login": "prod", "credentials": [{"type": "password", "value": ""}]}]}]}`)

	for _, action := range []string{actionSimulate, actionImport} {
		s := newSuite(t)

		fields := url.Values{fieldTarget: {"partners"}, fieldAction: {action}}
		rec := s.upload(t, fields, "conf.json", file)
		require.NotEmpty(t, redirected(t, rec).Get(reportParam), action)

		location := rec.Header().Get("Location")
		assert.NotContains(t, location, "banque", "no name of the file in the address")

		page := s.get(t, permWrite, location).Body.String()
		assert.Contains(t, page, `class="w-banner w-banner--warn cfg-warnings"`, action)
		assert.Contains(t, page, `<li>Compte « prod » du partenaire « banque » : mot de passe vide.</li>`, action)

		assert.NotContains(t, s.get(t, permRead, location).Body.String(), `cfg-warnings`,
			"the list is for the one who may import")
	}

	t.Run("Given an import bounded to a category without warning", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		fields := url.Values{fieldTarget: {"rules"}, fieldAction: {actionImport}}
		assert.Empty(t, redirected(t, s.upload(t, fields, "conf.json", file)).Get(reportParam))
	})

	t.Run("Given an address written by hand", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)

		for _, forged := range []url.Values{
			{reportParam: {"unknown"}},
			{"warnings": {`[["empty_password","server","a","",""]]`}},
		} {
			forged.Set(doneParam, doneImported)
			page := s.get(t, permWrite, "/webui/config?"+forged.Encode()).Body.String()
			assert.NotContains(t, page, `cfg-warnings`, forged)
		}
	})
}

// A report is found again by the one who ran the import, for a time, and by
// nobody else; the gateway keeps a bounded number of them.
func TestReports(t *testing.T) {
	t.Parallel()

	warnings := backup.ConfWarnings{{Reason: backup.WarnEmptyPassword, Kind: backup.OwnerServer, Owner: "srv"}}
	now := time.Now()

	var kept reports

	token := kept.keep("tester", warnings, now)
	assert.Len(t, token, 32)
	assert.Equal(t, warnings, kept.of(token, "tester", now).warnings)
	assert.Equal(t, warnings, kept.of(token, "tester", now).warnings, "a page loaded again shows it again")
	assert.Nil(t, kept.of(token, "other", now))
	assert.Nil(t, kept.of(token, "tester", now.Add(reportLifetime+time.Second)))

	for range maxReports {
		kept.keep("tester", warnings, now)
	}

	assert.Nil(t, kept.of(token, "tester", now), "the oldest report makes room")
	assert.Len(t, kept.byToken, maxReports)

	many := make(backup.ConfWarnings, maxWarnings+7)
	report := kept.of(kept.keep("tester", many, now), "tester", now)
	assert.Len(t, report.warnings, maxWarnings)
	assert.Equal(t, maxWarnings, cap(report.warnings), "the warnings not shown are not kept")
	assert.Equal(t, 7, report.more)

	kept.keep("tester", warnings, now.Add(reportLifetime+time.Second))
	assert.Len(t, kept.byToken, 1, "a report that has expired leaves when another comes")
}

// The lines of the page word a warning in the language of the operator, with
// the names of the file as they are: a name is never read as a part of the
// text.
func TestWarningLines(t *testing.T) {
	t.Parallel()

	ctx := context.WithValue(context.Background(), constants.ContextLanguageKey, "fr")
	fr := common.NewShell().Translator(httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil))

	lines := warningLines(fr, backup.ConfWarnings{
		{Reason: backup.WarnExpiredCertificate, Kind: backup.OwnerLocalAccount, Owner: "{parent}{entry}", Parent: "{entry}", Entry: "old"},
		{Reason: "a_reason_of_tomorrow", Kind: backup.OwnerServer, Owner: "srv", Entry: "e"},
	})

	require.Len(t, lines, 2)
	assert.Equal(t, "Compte « {parent}{entry} » du serveur « {entry} » : certificat « old » expiré, non importé.",
		lines[0])
	assert.Equal(t, `a_reason_of_tomorrow: server "srv" "e"`, lines[1], "a reason without a text is said as the log says it")

	assert.Equal(t, "Et 1 autre : le journal de la passerelle les donne tous.", moreWarnings(fr, 1))
	assert.Equal(t, "Et 7 autres : le journal de la passerelle les donne tous.", moreWarnings(fr, 7))
	assert.Empty(t, moreWarnings(fr, 0))
}
