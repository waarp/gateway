package certs

import (
	"encoding/csv"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"code.waarp.fr/lib/gui"
	"github.com/gorilla/mux"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/common"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/constants"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certinfo"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/liststate"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/protoutils"
)

const (
	// The variables of the address of a certificate: its role and its
	// SHA-256 fingerprint, in lower case hex digits.
	roleVar  = "role"
	printVar = "fingerprint"
	// The authentication method whose chain a download asks for.
	useParam = "use"

	exportPath   = pagePath + "/export"
	downloadPath = "/download"

	pemType = "application/x-pem-file"
	csvType = "text/csv; charset=utf-8"
	// The mark that tells a spreadsheet the encoding of an export.
	byteOrderMark = "\xEF\xBB\xBF"

	// A downloaded certificate is named after its subject, bounded.
	fileNameMax     = 64
	fileNameDefault = "certificate"

	// What a spreadsheet takes for the start of a formula.
	formulaStarts = "=+-@\t\r"
	cellEnds      = ",;\t\r\n" // the separators a spreadsheet may split a line on

	// Prefix of the catalogue keys of the state of one certificate.
	oneStateKeyPrefix = "certs.one_state."
	useKeyPrefix      = "certs.sheet.use."
	kindsKeyPrefix    = "certs.sheet.kinds."
	standingKeyPrefix = "certs.sheet.standing."
)

// Routes registers the pages of the screen, each behind the guard: the list,
// its export, the sheet of a certificate and its download, which read, and the
// page that replaces a certificate, which writes.
func (h *Handlers) Routes(router *mux.Router, guard func(http.Handler) http.Handler) {
	get := func(path string, handler http.HandlerFunc) {
		router.Path(path).Methods(http.MethodGet).Handler(guard(handler))
	}
	// No count in the pattern: the fingerprint is compared whole.
	sheet := pagePath + "/{" + roleVar + "}/{" + printVar + ":[0-9a-f]+}"

	get(pagePath, h.List)
	get(exportPath, h.Export)
	get(sheet, h.Detail)
	get(sheet+downloadPath, h.Download)
	get(sheet+replacePath, h.ReplaceForm)
	// The page that replaces a certificate asks for the right to write one of
	// its objects at least, then checks it on each object it is asked to
	// change.
	router.Path(sheet + replacePath).Methods(http.MethodPost).Handler(guard(http.HandlerFunc(h.ReplaceSubmit)))
}

// printOf writes the fingerprint of a certificate as its address does.
func printOf(info *certinfo.Info) string {
	return strings.ToLower(strings.ReplaceAll(info.Fingerprint, ":", ""))
}

// sheetURL is the address of the sheet of a certificate.
func sheetURL(cert *Certificate) string {
	return common.WebuiURL(pagePath + "/" + cert.Role + "/" + printOf(&cert.Info))
}

// certificate finds the certificate the address names among those the user
// may see. One they may not see is not found, as one that does not exist:
// the answer does not tell them apart. False once the answer is written.
func (h *Handlers) certificate(w http.ResponseWriter, r *http.Request) (*Certificate, bool) {
	all, err := Read(h.db)
	if err != nil {
		h.logger.Errorf("failed to list the certificates: %v", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)

		return nil, false
	}

	vars := mux.Vars(r)
	visible := Visible(all, common.GetUser(r).Permissions)

	for i := range visible {
		if visible[i].Role == vars[roleVar] && printOf(&visible[i].Info) == vars[printVar] {
			return &visible[i], true
		}
	}

	h.notFound(w, r)

	return nil, false
}

type notFoundData struct {
	Title     string
	Text      string
	BackLabel string
	BackURL   string
}

func (h *Handlers) notFound(w http.ResponseWriter, r *http.Request) {
	translate := h.shell.Translator(r)
	carried := listSpec.Ret(r)
	title := translate("certs.not_found.title")
	screen := h.sheetScreen(translate, title, title, carried)
	screen.Status = http.StatusNotFound

	h.shell.Render(w, h.logger, r, screen, notFoundView(notFoundData{
		Title:     title,
		Text:      translate("certs.not_found.text"),
		BackLabel: translate("certs.back"),
		BackURL:   listSpec.ListURL(carried),
	}))
}

// sheetScreen is the chrome of the sheet: the list, as the user left it,
// then the page.
func (h *Handlers) sheetScreen(translate gui.Translator, title, crumb, carried string) common.Screen {
	return common.Screen{
		Title:   title,
		Section: constants.SidebarSectionMonitoring,
		Menu:    constants.SidebarMenuCertificates,
		Doc:     docPage,
		Crumbs: []gui.Crumb{
			{Label: translate("nav.home"), URL: common.WebuiURL("/home")},
			{Label: translate("nav.supervision")},
			{Label: translate("certs.title"), URL: listSpec.ListURL(carried)},
			{Label: crumb},
		},
		Return:      &gui.Link{Label: translate("certs.back"), URL: listSpec.ListURL(carried)},
		Stylesheets: []string{stylesheet},
		Wide:        true,
	}
}

// useLine is an object that holds the certificate, on the sheet.
type useLine struct {
	holder

	Protocol string
	Use      string // what the certificate is for on that object
	// Standing is what the object does of the certificate among those it
	// presents; nil for a certificate it receives.
	Standing *gui.Status
}

// chainCert is a certificate of a chain.
type chainCert struct {
	Rank    string
	Subject string
	End     string
	State   gui.Status
}

// chainView is a chain recorded with the certificate, and the objects that
// record that one.
type chainView struct {
	Holders  string
	Certs    []chainCert
	Download string // empty for a certificate recorded alone: its own download serves it
}

type sheetData struct {
	Title   string
	Subject string
	Actions []gui.Action

	State    gui.Status
	From     string
	To       string
	Life     string
	RoleText string
	Count    string
	// ChainEnd is said when a chain ends before the certificate.
	ChainEnd string

	Uses     []useLine
	UsesMeta string

	ReplaceURL string // empty when the user may not replace the certificate

	FullSubject  string
	Names        []string
	Issuer       string
	Serial       string
	Fingerprint  string
	Key          string
	IdentityMeta string

	Chains     []chainView
	ChainsMeta string
}

// Detail serves GET /webui/certificates/{role}/{fingerprint}: the sheet of a
// certificate, in reading.
func (h *Handlers) Detail(w http.ResponseWriter, r *http.Request) {
	cert, ok := h.certificate(w, r)
	if !ok {
		return
	}

	translate := h.shell.Translator(r)
	now := h.now()
	layout := translate("certs.sheet.moment")
	issuer := issuerText(translate, &cert.Info)
	data := sheetData{
		Title:   translate("certs.sheet.title", "subject", cert.Subject),
		Subject: cert.Subject,
		Actions: []gui.Action{
			{Icon: "download", Label: translate("certs.action.download"), URL: sheetURL(cert) + downloadPath},
		},
		State:        stateOf(translate, cert.Starts, cert.Expires, now, true),
		From:         cert.NotBefore.UTC().Format(layout),
		To:           cert.NotAfter.UTC().Format(layout),
		Life:         oneOrMore(translate, lifeDays(cert), "certs.sheet.days_one", "certs.sheet.days"),
		RoleText:     translate(roleKeyPrefix + cert.Role + "_help"),
		Count:        oneOrMore(translate, len(cert.Uses), "certs.sheet.holders_one", "certs.sheet.holders"),
		UsesMeta:     usesMeta(translate, cert.Uses),
		FullSubject:  cert.FullSubject,
		Names:        cert.Names,
		Issuer:       issuer,
		Serial:       cert.Serial,
		Fingerprint:  cert.Fingerprint,
		Key:          cert.KeyType,
		IdentityMeta: issuer,
	}

	if cert.KeyType != "" {
		data.IdentityMeta = issuer + " · " + cert.KeyType
	}

	if replaceable(cert, common.GetUser(r).Permissions) {
		data.ReplaceURL = liststate.WithRet(replaceURL(cert), listSpec.Ret(r))
	}

	if cert.Expires.Before(cert.NotAfter) {
		data.ChainEnd = translate("certs.sheet.chain_end", "date", cert.Expires.UTC().Format(translate("auth.date")))
	}

	for i := range cert.Uses {
		use := &cert.Uses[i]
		line := useLine{
			holder: holderOf(translate, use), Use: translate(useKeyPrefix + use.Kind),
			Standing: standingOf(translate, use, now),
		}

		if use.Protocol != "" {
			line.Protocol = protoLabel(use.Protocol)
		}

		data.Uses = append(data.Uses, line)
	}

	data.Chains = chainsOf(translate, cert, now)
	data.ChainsMeta = chainsMeta(translate, cert, data.Chains)

	screen := h.sheetScreen(translate, data.Title, cert.Subject, listSpec.Ret(r))
	screen.Notices = replacedNotice(translate, r.URL.Query())

	h.shell.Render(w, h.logger, r, screen, sheetView(data))
}

// standingOf words what an object does of the certificate among those it
// presents: the one of several a server or a remote account holds that it
// presents, and why not the others. Nil for a certificate that has no
// standing. The key type is named when the object presents several.
func standingOf(translate gui.Translator, use *Use, now time.Time) *gui.Status {
	var status gui.Status

	switch use.Standing(now) {
	case protoutils.StandingPresented:
		status = gui.Status{State: "ok", Label: translate(standingKeyPrefix + "presented")}
	case protoutils.StandingPresentedForLack:
		status = gui.Status{State: "ko", Label: translate(standingKeyPrefix + "presented_for_lack")}
	case protoutils.StandingAlternate:
		status = gui.Status{State: "ok", Label: translate(standingKeyPrefix + "alternate." + use.Kind)}
	case protoutils.StandingReplaced:
		status = gui.Status{State: "off", Label: translate(standingKeyPrefix + "replaced")}
	case protoutils.StandingUpcoming:
		from := use.Chain[0].NotBefore.UTC().Format(translate("auth.date"))
		status = gui.Status{State: "off", Label: translate(standingKeyPrefix+"upcoming", "date", from)}
	case protoutils.StandingExpired:
		status = gui.Status{State: "ko", Label: translate(standingKeyPrefix + "expired")}
	case protoutils.StandingUnknown:
		return nil
	}

	if key := use.KeyType(); key != "" {
		status.Label = translate(standingKeyPrefix+"of_key", "standing", status.Label, "key", key)
	}

	return &status
}

// usesMeta counts the objects of a certificate by what they are, in the
// order of the kinds: "3 servers, 1 remote account".
func usesMeta(translate gui.Translator, uses []Use) string {
	counts := map[string]int{}
	for i := range uses {
		counts[uses[i].Kind]++
	}

	var parts []string

	for _, kind := range kinds {
		if n := counts[kind]; n > 0 {
			parts = append(parts, oneOrMore(translate, n, kindsKeyPrefix+kind+"_one", kindsKeyPrefix+kind))
		}
	}

	return strings.Join(parts, ", ")
}

// chainsMeta sums the chains up: their number when the objects record
// several, else the number of certificates of the one chain, and whether it
// goes up to a certificate that signs itself.
func chainsMeta(translate gui.Translator, cert *Certificate, chains []chainView) string {
	if len(chains) != 1 || len(cert.Uses) == 0 {
		return oneOrMore(translate, len(chains), "certs.sheet.chains_one", "certs.sheet.chains")
	}

	chain := cert.Uses[0].Chain
	text := oneOrMore(translate, len(chain), "certs.sheet.certs_one", "certs.sheet.certs")

	switch last := &chain[len(chain)-1]; {
	case !last.SelfSigned:
		return text
	case len(chain) == 1:
		return text + ", " + translate("certs.sheet.self_signed")
	default:
		return text + ", " + translate("certs.sheet.complete")
	}
}

// stateOf words the state of a certificate from its end: how long it has
// left once the end comes near, how long ago it ended once past. The shape
// and the word carry the state, never the colour alone. The strong wording
// is the one of the certificate itself: it counts the days of a valid one,
// which a line of a chain, next to its end, does not.
func stateOf(translate gui.Translator, start, end, now time.Time, strong bool) gui.Status {
	days := int(end.Sub(now) / day)

	switch near := certinfo.Judge(start, end, now); near {
	case StateExpired:
		return gui.Status{
			State: "ko", Strong: strong,
			Label: counted(translate, -days, "certs.sheet.state.expired_today",
				"certs.sheet.state.expired_one", "certs.sheet.state.expired"),
		}
	case StateSoon, StateLater:
		state := "warn"
		if near == StateLater {
			state = "" // to plan for: the words say it, without a shape
		}

		return gui.Status{
			State: state, Strong: strong,
			Label: counted(translate, days, "certs.sheet.state.today", "certs.sheet.state.in_one", "certs.sheet.state.in"),
		}
	default:
		if !strong {
			return gui.Status{State: "ok", Label: translate(oneStateKeyPrefix + StateValid)}
		}

		return gui.Status{State: "ok", Strong: true, Label: translate("certs.sheet.state.valid", "n", days)}
	}
}

// oneOrMore words a count that is never zero.
func oneOrMore(translate gui.Translator, n int, one, many string) string {
	return counted(translate, n, one, one, many)
}

// chainsOf gathers the objects of a certificate by the chain they record, in
// the order of the objects.
func chainsOf(translate gui.Translator, cert *Certificate, now time.Time) []chainView {
	var (
		views   []chainView
		holders [][]string
		byPrint = map[string]int{}
	)

	for i := range cert.Uses {
		use := &cert.Uses[i]

		prints := make([]string, 0, len(use.Chain))
		for j := range use.Chain {
			prints = append(prints, use.Chain[j].Fingerprint)
		}

		key := strings.Join(prints, " ")

		index, known := byPrint[key]
		if !known {
			index = len(views)
			byPrint[key] = index
			view := chainView{}

			for j := range use.Chain {
				view.Certs = append(view.Certs, chainCert{
					Rank:    translate(rankOf(j, &use.Chain[j])),
					Subject: use.Chain[j].Subject,
					End:     use.Chain[j].NotAfter.UTC().Format(translate("auth.date")),
					State:   stateOf(translate, use.Chain[j].NotBefore, use.Chain[j].NotAfter, now, false),
				})
			}

			if use.CredID != 0 && len(use.Chain) > 1 {
				view.Download = liststate.WithQuery(sheetURL(cert)+downloadPath,
					url.Values{useParam: {strconv.FormatInt(use.CredID, 10)}})
			}

			views = append(views, view)
			holders = append(holders, nil)
		}

		holders[index] = append(holders[index], holderOf(translate, use).text())
	}

	for i := range views {
		views[i].Holders = strings.Join(holders[i], " ; ")
	}

	return views
}

// rankOf is the catalogue key of the rank of a certificate in a chain: the
// certificate itself, then the intermediates, up to a root that signs itself.
func rankOf(index int, info *certinfo.Info) string {
	switch {
	case index == 0:
		return "certs.sheet.rank.leaf"
	case info.SelfSigned:
		return "certs.sheet.rank.root"
	default:
		return "certs.sheet.rank.intermediate"
	}
}

// Download serves GET /webui/certificates/{role}/{fingerprint}/download: the
// certificate the address names, alone; with ?use=, the chain the object
// behind that authentication method records, for who may read the object.
// The public part only, written again from the certificates read: what is
// recorded beside them never leaves.
func (h *Handlers) Download(w http.ResponseWriter, r *http.Request) {
	cert, ok := h.certificate(w, r)
	if !ok {
		return
	}

	chain := []certinfo.Info{cert.Info}

	if asked, given := r.URL.Query()[useParam]; given {
		id, err := strconv.ParseInt(asked[0], 10, 64)

		index := slices.IndexFunc(cert.Uses, func(use Use) bool { return use.CredID == id })
		if err != nil || id <= 0 || index < 0 {
			h.notFound(w, r)

			return
		}

		chain = cert.Uses[index].Chain
	}

	var body strings.Builder
	for i := range chain {
		body.WriteString(chain[i].Public)
	}

	w.Header().Set("Content-Type", pemType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+fileName(cert.Subject)+`.pem"`)

	if _, err := w.Write([]byte(body.String())); err != nil {
		h.logger.Warningf("failed to write a certificate: %v", err)
	}
}

// fileName turns the subject of a certificate, a text of a third party, into
// a file name: letters, digits, dots, dashes and underscores, bounded.
func fileName(subject string) string {
	var name strings.Builder

	for _, char := range subject {
		switch {
		case name.Len() >= fileNameMax:
		case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z', char >= '0' && char <= '9',
			char == '.', char == '-', char == '_':
			name.WriteRune(char)
		default:
			name.WriteByte('-')
		}
	}

	if cleaned := strings.Trim(name.String(), ".-"); cleaned != "" {
		return cleaned
	}

	return fileNameDefault
}

// exportURL is the export of what a list state shows: its search and its
// filters, the four groups.
func exportURL(query *liststate.Query, active *filter) string {
	every := *active
	every.State = ""
	asked := *query
	asked.Filters = &every

	return liststate.WithQuery(common.WebuiURL(exportPath), asked.FilterValues())
}

// Export serves GET /webui/certificates/export: the certificates the list
// shows with the same search and filters, the four groups, as a file a
// spreadsheet opens.
func (h *Handlers) Export(w http.ResponseWriter, r *http.Request) {
	all, err := Read(h.db)
	if err != nil {
		h.logger.Errorf("failed to list the certificates: %v", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)

		return
	}

	translate := h.shell.Translator(r)
	now := h.now()
	visible := Visible(all, common.GetUser(r).Permissions)
	query := listSpec.Parse(r.URL.Query())
	active, _, _ := checkedFilter(visible, query)
	kept := matching(visible, query.Search, &active)

	w.Header().Set("Content-Type", csvType)
	w.Header().Set("Content-Disposition", `attachment; filename="certificates-`+now.Format("20060102")+`.csv"`)

	if _, err = w.Write([]byte(byteOrderMark)); err != nil {
		h.logger.Warningf("failed to write the export of the certificates: %v", err)

		return
	}

	writer := csv.NewWriter(w)
	// The separator a spreadsheet expects follows the language.
	if separator, size := utf8.DecodeRuneInString(translate("certs.export.separator")); size > 0 {
		writer.Comma = separator
	}

	lines := [][]string{{
		translate("certs.col.subject"), translate("certs.col.role"), translate("certs.export.state"),
		translate("certs.col.used"), translate("certs.col.issuer"), translate("certs.export.start"),
		translate("certs.export.end"), translate("certs.export.chain_end"), translate("certs.export.life"),
		translate("certs.export.left"), translate("auth.detail.fingerprint"),
	}}
	for i := range kept {
		lines = append(lines, exportLine(translate, &kept[i], now))
	}

	if err = writer.WriteAll(lines); err != nil {
		h.logger.Warningf("failed to write the export of the certificates: %v", err)
	}
}

// exportLine is a certificate in the export. The dates are written as a
// spreadsheet reads them, the durations as numbers; the texts that come from
// a certificate or from an object are kept from being read as formulas.
func exportLine(translate gui.Translator, cert *Certificate, now time.Time) []string {
	names := make([]string, 0, len(cert.Uses))
	for i := range cert.Uses {
		names = append(names, holderOf(translate, &cert.Uses[i]).text())
	}

	return []string{
		plainText(cert.Subject),
		translate(roleKeyPrefix + cert.Role),
		translate(oneStateKeyPrefix+cert.State(now), delays()...),
		plainText(strings.Join(names, " ; ")),
		plainText(issuerText(translate, &cert.Info)),
		cert.NotBefore.Format(time.DateOnly),
		cert.NotAfter.Format(time.DateOnly),
		cert.Expires.Format(time.DateOnly),
		strconv.Itoa(lifeDays(cert)),
		strconv.Itoa(daysLeft(cert, now)),
		cert.Fingerprint,
	}
}

// plainText keeps a text of a third party from being read as a formula by a
// spreadsheet, whatever the separator it splits the line on: an apostrophe
// goes before what would start one, at the start of the text and of each
// part.
func plainText(text string) string {
	var plain strings.Builder

	starts := true // at the start of the text, or of a part a spreadsheet may split off

	// Byte by byte: every character looked for is one byte, and the others
	// are written as they are.
	for i := range len(text) {
		char := text[i]

		if starts && strings.IndexByte(formulaStarts, char) >= 0 {
			plain.WriteByte('\'')
		}

		if char != ' ' {
			starts = strings.IndexByte(cellEnds, char) >= 0
		}

		plain.WriteByte(char)
	}

	return plain.String()
}
