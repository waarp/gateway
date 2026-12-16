// Package config is the "Configuration import and export" screen of the
// Administration section: one page, one form, three cards. The categories
// of the configuration are chosen once, for the export as for the import.
// The export downloads the configuration as JSON or YAML, the secrets and
// the certificates in clear or replaced by the markers of the migration
// tooling; the import reads such a file and simulates or applies it, in one
// transaction, with the options of the REST API (reset of the categories,
// restart of the services). The screen calls the backup package as the REST
// API does; the rights are those of the API: reading for the page and the
// export, writing for the import. Both actions are logged with their user.
package config

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"code.waarp.fr/lib/gui"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/common"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/constants"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/liststate"
	"code.waarp.fr/apps/gateway/gateway/pkg/backup"
	"code.waarp.fr/apps/gateway/gateway/pkg/backup/file"
	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/log"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
)

const (
	// The stylesheet of the screen, under the web interface.
	stylesheet = "/static_v2/config/config.css"

	docPage    = "user/webui/import-export"
	pagePath   = "/config"
	exportPath = "/config/export"
	importPath = "/config/import"

	// The bound of a configuration file. The full export of the demonstration
	// instance weighs 52 KB: a sizeable configuration stays far
	// under this bound, a wrong file does not.
	maxUpload = 64 << 20
	// What the multipart envelope and the other fields add to the file in the
	// request body.
	formOverhead = 64 << 10
	// What the multipart parser keeps in memory before it spills a file to
	// disk.
	formMemory = 1 << 20

	fieldTarget       = "target"
	fieldFormat       = "format"
	fieldRedact       = "redact"
	fieldFile         = "file"
	fieldRestart      = "restart"
	fieldReset        = "reset"
	fieldResetConfirm = "reset_confirm"
	fieldAction       = "action"

	actionSimulate = "simulate"
	actionImport   = "import"

	formatJSON = "json"
	formatYAML = "yaml"
	// The format of the page as it opens and of an export asked without one:
	// an export is mostly a file that circulates, and YAML
	// reads and comments better.
	defaultFormat = formatYAML

	// The result of the previous action, carried by the redirection.
	doneParam       = liststate.DoneParam
	categoriesParam = "categories"
	restartedParam  = "restarted"
	reportParam     = "report"
	doneSimulated   = "simulated"
	doneImported    = "imported"

	stateOK = "ok"

	// The start of the name of a downloaded file: the instance and the time
	// follow, then "-markers" when the secrets are replaced.
	filePrefix    = "waarp-gateway"
	markersSuffix = "-markers"
	timeLayout    = "20060102-150405"
)

// What the gateway keeps of the warnings of an import for its result page:
// the first warnings of each import, the last imports, for a time. The log
// holds every warning.
const (
	maxWarnings    = 100
	maxReports     = 32
	reportLifetime = 15 * time.Minute
	tokenBytes     = 16
)

// categories are the parts of the configuration, named as the REST API
// names its targets, in the order of the card: the categories whose label
// fits on one line first, in the order of the sidebar, then the two whose
// label names their accounts and their authentication, two lines wide at
// 1440 px as at 390 px (measured), so that the card stays
// balanced. The notifications name the categories in the same order. The
// labels are the catalogue keys "config.categories.<name>".
//
//nolint:gochecknoglobals // reference data of the screen
var categories = []string{
	"clients", "rules", "users", "clouds", "snmp", "authorities", "keys", "email", "filewatchers",
	"servers", "partners",
}

// fileTypes are the extensions of a configuration file, as the backup
// package reads them: YAML for .yaml and .yml, JSON otherwise.
//
//nolint:gochecknoglobals // reference data of the screen
var (
	yamlTypes = []string{".yaml", ".yml"}
	fileTypes = append([]string{".json"}, yamlTypes...)
)

// unsafeInName matches what a file name must not carry: the name of the
// instance is written by the operator.
var unsafeInName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

type Handlers struct {
	db      *database.DB
	logger  *log.Logger
	shell   *common.Shell
	reports reports
}

// report is what an import said to the one who ran it: its first warnings
// and the count of the others.
type report struct {
	user     string
	warnings backup.ConfWarnings
	more     int
	expires  time.Time
}

// reports keeps the warnings of the last imports between the import and its
// result page, which comes after a redirection. They stay in the memory of
// the gateway, as its sessions do: the address of the page only carries a
// token, so that a page never shows what an import did not say.
type reports struct {
	mutex   sync.Mutex
	byToken map[string]*report
	order   []string
}

// keep stores the warnings of an import for its user and returns the token
// that finds them again; the oldest report makes room for it.
func (r *reports) keep(user string, warnings backup.ConfWarnings, now time.Time) string {
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return ""
	}

	// The warnings kept are a copy: nothing holds the others in memory.
	shown := make(backup.ConfWarnings, min(len(warnings), maxWarnings))
	copy(shown, warnings)

	kept := &report{user: user, warnings: shown, more: len(warnings) - len(shown), expires: now.Add(reportLifetime)}

	r.mutex.Lock()
	defer r.mutex.Unlock()

	if r.byToken == nil {
		r.byToken = map[string]*report{}
	}

	// The reports that have expired leave, then the oldest one when the
	// others leave no room.
	r.order = slices.DeleteFunc(r.order, func(token string) bool {
		expired := now.After(r.byToken[token].expires)
		if expired {
			delete(r.byToken, token)
		}

		return expired
	})

	if len(r.order) >= maxReports {
		delete(r.byToken, r.order[0])
		r.order = r.order[1:]
	}

	token := hex.EncodeToString(raw)
	r.byToken[token] = kept
	r.order = append(r.order, token)

	return token
}

// of returns the report of a token to the user who ran the import, as long
// as it lasts; nil otherwise.
func (r *reports) of(token, user string, now time.Time) *report {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	kept := r.byToken[token]
	if kept == nil || kept.user != user || now.After(kept.expires) {
		return nil
	}

	return kept
}

func New(db *database.DB, logger *log.Logger) *Handlers {
	return &Handlers{db: db, logger: logger, shell: common.NewShell()}
}

// category is a part of the configuration as a checkbox of the first card.
type category struct {
	Key     string
	Label   string
	Checked bool
}

// choice is a format of the export, one of two joined buttons.
type choice struct {
	Value    string
	Label    string
	Selected bool
}

// importForm is the card of the import: its options, their errors, and the
// refusal of the product when the simulation or the import failed.
type importForm struct {
	Restart      bool
	Reset        bool
	ResetConfirm bool
	FileError    string
	ConfirmError string
	// Refused is the message of the product when it refused the file or the
	// import: shown as is, as the REST API answers it.
	Refused string
	// Warnings are the lines of what the previous import left aside or took
	// with a reservation, and MoreWarnings the count of those not listed.
	Warnings     []string
	MoreWarnings string
	// warned is what the file read says, before the import.
	warned backup.ConfWarnings
}

// pageData is the page: the categories, the export card, the import card,
// the rights.
type pageData struct {
	ExportURL  string
	ImportURL  string
	Write      bool
	Categories []category
	// CategoriesError says that no category is chosen, for the export as for
	// the import.
	CategoriesError string
	Formats         []choice
	Redact          bool
	// ExportError says why the export did not start: the product failed to
	// build the file.
	ExportError string
	Import      importForm
}

// Page renders the screen, with the result of the previous action.
func (h *Handlers) Page(w http.ResponseWriter, r *http.Request) {
	translate := h.shell.Translator(r)
	screen := h.screen(translate, 0)
	screen.Notices = notices(translate, r.URL.Query())

	data := h.newPage(translate, r)

	// The warnings of the previous import are for the one who ran it.
	if kept := h.reports.of(r.URL.Query().Get(reportParam), common.GetUser(r).Username, time.Now()); kept != nil &&
		data.Write {
		data.Import.Warnings = warningLines(translate, kept.warnings)
		data.Import.MoreWarnings = moreWarnings(translate, kept.more)
	}

	h.shell.Render(w, h.logger, r, screen, pageView(data))
}

// newPage is the page as it opens: every category checked, the default
// format, the secrets and the certificates replaced by markers (a file in
// clear is asked for, never obtained by default), nothing asked of the import.
func (h *Handlers) newPage(translate gui.Translator, r *http.Request) pageData {
	return pageData{
		ExportURL:  common.WebuiURL(exportPath),
		ImportURL:  common.WebuiURL(importPath),
		Write:      common.GetUser(r).Permissions.HasPermission(model.PermAdminWrite),
		Categories: allCategories(translate, nil),
		Formats:    formats(translate, defaultFormat),
		Redact:     true,
	}
}

// Export downloads the configuration of the chosen categories, in the
// chosen format, the secrets and the certificates in clear or replaced by
// markers. The file is built whole before it is sent, so that a failure
// renders the page with its cause instead of a cut file. The export is
// logged with its user: a file in clear carries every secret.
func (h *Handlers) Export(w http.ResponseWriter, r *http.Request) {
	translate := h.shell.Translator(r)
	query := r.URL.Query()
	targets := chosen(query[fieldTarget])
	format := formatOf(query.Get(fieldFormat))
	redact := query.Get(fieldRedact) != ""

	if len(targets) == 0 {
		data := h.newPage(translate, r)
		data.Categories = allCategories(translate, append([]string{}, query[fieldTarget]...))
		data.Formats = formats(translate, format)
		data.Redact = redact
		data.CategoriesError = translate("config.categories_none")
		h.shell.Render(w, h.logger, r, h.screen(translate, http.StatusUnprocessableEntity), pageView(data))

		return
	}

	user := common.GetUser(r)
	name := fileName(user.Owner, format, redact, time.Now())

	data, err := backup.Collect(h.db, h.logger, targets)
	if err != nil {
		h.logger.Errorf("failed to export the configuration: %v", err)
		h.exportFailed(w, r, translate)

		return
	}

	if redact {
		redactSecrets(data)
	}

	var buf bytes.Buffer
	if serr := backup.Serialize(data, namedWriter{&buf, name}); serr != nil {
		h.logger.Errorf("failed to export the configuration: %v", serr)
		h.exportFailed(w, r, translate)

		return
	}

	if redact {
		h.logger.Infof("Configuration exported by user %q with the secrets and the certificates "+
			"replaced by markers: %s", user.Username, strings.Join(targets, ", "))
	} else {
		h.logger.Warningf("Configuration exported in clear by user %q, secrets included: %s",
			user.Username, strings.Join(targets, ", "))
	}

	w.Header().Set("Content-Type", mimeOf(format))
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	w.WriteHeader(http.StatusOK)

	if _, werr := w.Write(buf.Bytes()); werr != nil {
		h.logger.Warningf("failed to send the exported configuration: %v", werr)
	}
}

// exportFailed renders the page when the product could not build the file.
func (h *Handlers) exportFailed(w http.ResponseWriter, r *http.Request, translate gui.Translator) {
	data := h.newPage(translate, r)
	data.ExportError = translate("config.export.failed")
	h.shell.Render(w, h.logger, r, h.screen(translate, http.StatusInternalServerError), pageView(data))
}

// Import reads the uploaded file and the options, then simulates or applies
// the import; the page comes back with its errors (422), or the screen
// loads again with the result (Post/Redirect/Get). A file that cannot be
// read is an error of the form, never a failure of the server; a file whose
// values still carry markers is refused. The import is logged with its user.
func (h *Handlers) Import(w http.ResponseWriter, r *http.Request) {
	translate := h.shell.Translator(r)
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+formOverhead)

	data, posted, ok := h.readImport(translate, r)
	if !ok {
		h.refuse(w, r, translate, &posted)

		return
	}

	targets := chosen(r.Form[fieldTarget])
	dry := r.FormValue(fieldAction) != actionImport
	restart := posted.Import.Restart && !dry

	warnings := posted.Import.warned.For(targets)
	warnings.Log(h.logger)

	if err := backup.Import(h.db, h.logger, data, targets, dry, posted.Import.Reset, restart); err != nil {
		posted.Import.Refused = err.Error()
		h.refuse(w, r, translate, &posted)

		return
	}

	done, verb := doneImported, "applied"
	if dry {
		done, verb = doneSimulated, "simulated"
	}

	h.logger.Infof("Configuration import %s by user %q: %s (reset %t, restart %t)",
		verb, common.GetUser(r).Username, strings.Join(targets, ", "), posted.Import.Reset, restart)

	result := url.Values{doneParam: {done}, categoriesParam: {labels(translate, targets)}}
	if restart {
		result.Set(restartedParam, "1")
	}

	if len(warnings) > 0 {
		result.Set(reportParam, h.reports.keep(common.GetUser(r).Username, warnings, time.Now()))
	}

	liststate.RedirectTo(w, r, common.WebuiURL(pagePath), result)
}

// readImport takes the posted fields and the file into the page, and parses
// the file; false, with the page carrying its errors, when something is
// missing or wrong.
func (h *Handlers) readImport(translate gui.Translator, r *http.Request) (*file.Data, pageData, bool) {
	posted := h.newPage(translate, r)

	if err := r.ParseMultipartForm(formMemory); err != nil {
		var tooBig *http.MaxBytesError

		switch {
		case errors.As(err, &tooBig):
			posted.Import.FileError = translate("config.import.file_size")
		case errors.Is(err, http.ErrNotMultipart), errors.Is(err, http.ErrMissingBoundary):
			posted.Import.FileError = translate("config.import.file_missing")
		default:
			posted.Import.FileError = translate("config.import.file_read")
		}

		return nil, posted, false
	}

	// Posted without any category is not the page as it opens: nothing
	// checked. The export card is in the same form: its choices come back as
	// posted when the page is rendered again.
	posted.Categories = allCategories(translate, append([]string{}, r.Form[fieldTarget]...))
	posted.Formats = formats(translate, formatOf(r.FormValue(fieldFormat)))
	posted.Redact = r.FormValue(fieldRedact) != ""
	posted.Import.Restart = r.FormValue(fieldRestart) != ""
	posted.Import.Reset = r.FormValue(fieldReset) != ""
	posted.Import.ResetConfirm = r.FormValue(fieldResetConfirm) != ""

	if len(chosen(r.Form[fieldTarget])) == 0 {
		posted.CategoriesError = translate("config.categories_none")
	}

	if posted.Import.Reset && !posted.Import.ResetConfirm {
		posted.Import.ConfirmError = translate("config.import.confirm_required")
	}

	content, name, ok := h.readFile(translate, r, &posted.Import)
	if !ok || posted.CategoriesError != "" || posted.Import.ConfirmError != "" {
		return nil, posted, false
	}

	// The markers of an export are looked for in what the file says, and the
	// file is refused for them before the import reads it: reading it already
	// hashes the passwords it holds, a marker among them.
	marked, markErr := carriesMarkers(content, name)
	if marked {
		posted.Import.FileError = translate("config.import.markers")

		return nil, posted, false
	}

	// A file the check could not read is not said clean: the import says why
	// it cannot read it either, the check says so otherwise.
	data, warnings, err := backup.ParseData(namedReader{bytes.NewReader(content), name})
	if err == nil {
		err = markErr
	}

	if err != nil {
		posted.Import.FileError = translate("config.import.unreadable")
		posted.Import.Refused = err.Error()

		return nil, posted, false
	}

	posted.Import.warned = warnings

	return data, posted, true
}

// readFile takes the uploaded file: present, of a known type, within the
// bound.
func (h *Handlers) readFile(translate gui.Translator, r *http.Request, form *importForm) ([]byte, string, bool) {
	upload, header, err := r.FormFile(fieldFile)
	if err != nil {
		form.FileError = translate("config.import.file_missing")
		if !errors.Is(err, http.ErrMissingFile) {
			form.FileError = translate("config.import.file_read")
		}

		return nil, "", false
	}
	defer upload.Close() //nolint:errcheck // read only

	if !slices.Contains(fileTypes, strings.ToLower(filepath.Ext(header.Filename))) {
		form.FileError = translate("config.import.file_type")

		return nil, "", false
	}

	content, err := io.ReadAll(io.LimitReader(upload, maxUpload+1))

	switch {
	case err != nil:
		form.FileError = translate("config.import.file_read")
	case len(content) > maxUpload:
		form.FileError = translate("config.import.file_size")
	}

	if form.FileError != "" {
		return nil, "", false
	}

	// The import reads the format from the extension as it is written: the
	// file keeps its name, its extension in lower case as it was accepted.
	ext := filepath.Ext(header.Filename)

	return content, strings.TrimSuffix(header.Filename, ext) + strings.ToLower(ext), true
}

// refuse renders the page again as posted, with its errors.
func (h *Handlers) refuse(w http.ResponseWriter, r *http.Request, translate gui.Translator, posted *pageData) {
	h.shell.Render(w, h.logger, r, h.screen(translate, http.StatusUnprocessableEntity), pageView(*posted))
}

// screen is the page of the screen: the chrome around the cards.
func (h *Handlers) screen(translate gui.Translator, status int) common.Screen {
	return common.Screen{
		Title:   translate("config.title"),
		Section: constants.SidebarSectionAdministration,
		Menu:    constants.SidebarMenuConfig,
		Doc:     docPage,
		Crumbs: []gui.Crumb{
			{Label: translate("nav.home"), URL: common.WebuiURL("/home")},
			{Label: translate("nav.administration")},
			{Label: translate("config.title")},
		},
		Status:      status,
		Stylesheets: []string{stylesheet},
	}
}

// notices turns the result of the previous action into a notification: the
// simulation passed, or the configuration is imported, with the categories
// and, when asked, the restart of the services.
func notices(translate gui.Translator, values url.Values) []gui.Notice {
	done := values.Get(doneParam)
	if done != doneSimulated && done != doneImported {
		return nil
	}

	notice := gui.Notice{Kind: stateOK, Title: translate("config.import."+done, "categories", values.Get(categoriesParam))}
	if values.Get(restartedParam) != "" {
		notice.Text = translate("config.import.restarted")
	}

	return []gui.Notice{notice}
}

// warningLines words the warnings in the language of the operator. The
// names come from the file: they are put in the text in one pass, never read
// as a part of it. A reason the catalogue has no text for is said as the log
// says it.
func warningLines(translate gui.Translator, warnings backup.ConfWarnings) []string {
	lines := make([]string, 0, len(warnings))

	for _, warning := range warnings {
		owner := translate("config.import.warnings.owner." + warning.Kind)
		line := translate("config.import.warnings." + warning.Reason)

		if strings.HasPrefix(owner, "¿") || strings.HasPrefix(line, "¿") {
			lines = append(lines, warning.String())

			continue
		}

		owner = strings.NewReplacer("{owner}", warning.Owner, "{parent}", warning.Parent).Replace(owner)
		lines = append(lines, strings.NewReplacer("{owner}", owner, "{entry}", warning.Entry).Replace(line))
	}

	return lines
}

// moreWarnings says how many warnings the page does not list.
func moreWarnings(translate gui.Translator, more int) string {
	switch {
	case more <= 0:
		return ""
	case more == 1:
		return translate("config.import.warnings.more_one")
	default:
		return translate("config.import.warnings.more", "n", more)
	}
}

// allCategories is every category as a checkbox: all checked when nothing
// was posted (the page opens so), else the posted ones.
func allCategories(translate gui.Translator, posted []string) []category {
	list := make([]category, 0, len(categories))
	for _, key := range categories {
		list = append(list, category{
			Key:     key,
			Label:   translate("config.categories." + key),
			Checked: posted == nil || slices.Contains(posted, key),
		})
	}

	return list
}

// chosen keeps the posted categories the screen knows, in the order of the
// card: an unknown one is dropped, as the REST API ignores it.
func chosen(posted []string) []string {
	kept := make([]string, 0, len(categories))
	for _, key := range categories {
		if slices.Contains(posted, key) {
			kept = append(kept, key)
		}
	}

	return kept
}

// labels names the categories for a notification.
func labels(translate gui.Translator, targets []string) string {
	names := make([]string, 0, len(targets))
	for _, key := range targets {
		names = append(names, translate("config.categories."+key))
	}

	return strings.Join(names, ", ")
}

// formats are the two formats of the export, the chosen one selected.
func formats(translate gui.Translator, format string) []choice {
	return []choice{
		{Value: formatJSON, Label: translate("config.export.json"), Selected: format == formatJSON},
		{Value: formatYAML, Label: translate("config.export.yaml"), Selected: format == formatYAML},
	}
}

// formatOf reads the posted format: JSON or YAML as asked, the default format
// otherwise.
func formatOf(posted string) string {
	if posted == formatJSON || posted == formatYAML {
		return posted
	}

	return defaultFormat
}

// mimeOf is the content type of a downloaded file.
func mimeOf(format string) string {
	if format == formatYAML {
		return "application/yaml; charset=utf-8"
	}

	return "application/json; charset=utf-8"
}

// fileName names a downloaded file after the instance and the time:
// "waarp-gateway-<instance>-<date>-<time>[-markers].<format>".
func fileName(instance, format string, redact bool, now time.Time) string {
	instance = strings.Trim(unsafeInName.ReplaceAllString(instance, "-"), "-")
	if instance == "" {
		instance = "gateway"
	}

	suffix := ""
	if redact {
		suffix = markersSuffix
	}

	return fmt.Sprintf("%s-%s-%s%s.%s", filePrefix, instance, now.Format(timeLayout), suffix, format)
}

// namedWriter and namedReader give the backup package the name it reads the
// format from.
type namedWriter struct {
	io.Writer
	name string
}

func (n namedWriter) Name() string { return n.name }

type namedReader struct {
	io.Reader
	name string
}

func (n namedReader) Name() string { return n.name }
