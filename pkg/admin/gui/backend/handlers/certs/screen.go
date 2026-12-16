package certs

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"code.waarp.fr/lib/gui"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/common"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/constants"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certinfo"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/liststate"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/protoform"
	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/log"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
)

const (
	// The stylesheet of the screen, under the web interface.
	stylesheet = "/static_v2/certs/certs.css"

	docPage  = "user/webui/certificats"
	pagePath = certinfo.SheetsPath

	// The cookie that keeps the state of the list for the browser session.
	stateCookie = "webui_certificates_list"

	// The group shown and the filters of the list.
	stateParam    = "state"
	roleParam     = "role"
	kindParam     = "kind"
	protocolParam = "protocol"
	issuerParam   = "issuer"

	sortExpiry  = "expiry"
	sortSubject = "subject"
	sortRole    = "role"
	sortIssuer  = "issuer"
	sortLife    = "life"

	// Prefixes of the catalogue keys chosen at run time.
	stateKeyPrefix = "certs.state."
	roleKeyPrefix  = "certs.role."
	kindKeyPrefix  = "certs.kind."
	sortKeyPrefix  = "certs.sort."

	day = 24 * time.Hour
)

//nolint:gochecknoglobals // reference data of the screen
var (
	// The groups of the screen, from the most urgent; the variant of the
	// tile and the state of the status of each.
	states = []stateSpec{
		{ID: StateExpired, Variant: "ko", Status: "ko"},
		{ID: StateSoon, Variant: "warn", Status: "warn"},
		{ID: StateLater, Variant: "info", Status: "off"},
		{ID: StateValid, Variant: "ok", Status: "ok"},
	}
	roles = []string{RolePresented, RoleTrusted, RoleAuthority}

	counter = liststate.Counter{
		One: "certs.count_one", Many: "certs.count",
		ShownOne: "certs.count_shown_one", ShownMany: "certs.count_shown",
	}

	listSpec = liststate.Spec{
		Path: pagePath, Cookie: stateCookie,
		Sorts: []string{sortExpiry, sortSubject, sortRole, sortIssuer, sortLife}, Sizes: liststate.DefaultSizes,
		ParseFilters: parseFilter,
		FilterParams: []string{stateParam, roleParam, kindParam, protocolParam, issuerParam},
	}
)

type stateSpec struct{ ID, Variant, Status string }

// Handlers serves the pages of the screen.
type Handlers struct {
	db     *database.DB
	logger *log.Logger
	shell  *common.Shell
	now    func() time.Time // the clock of the states, fixed by the tests
}

func New(db *database.DB, logger *log.Logger) *Handlers {
	return &Handlers{db: db, logger: logger, shell: common.NewShell(), now: time.Now}
}

// filter keeps the certificates of the chosen roles, kinds of holders,
// protocols and issuers; State is the group shown, empty for the most urgent
// one that holds a certificate.
type filter struct {
	State     string
	Roles     []string
	Kinds     []string
	Protocols []string
	Issuers   []string
}

// known keeps the values of a parameter that belong to a list, each once.
func known(values, among []string) []string {
	return distinct(values, func(value string) bool { return slices.Contains(among, value) })
}

// distinct keeps the values of a parameter that pass a test, each once, in
// the order given. A parameter may be repeated thousands of times in an
// address: the values met are kept in a set, not searched in a list.
func distinct(values []string, keep func(string) bool) []string {
	var kept []string

	seen := make(map[string]struct{}, len(values))

	for _, value := range values {
		if _, met := seen[value]; met {
			continue
		}

		seen[value] = struct{}{}

		if keep(value) {
			kept = append(kept, value)
		}
	}

	return kept
}

// notEmpty keeps the protocols and the issuers asked for, which are checked
// later against those the list holds.
func notEmpty(value string) bool { return value != "" }

// parseFilter reads the filters from a query, dropping what is unknown.
func parseFilter(v url.Values) liststate.Filters {
	f := &filter{
		Roles:     known(v[roleParam], roles),
		Kinds:     known(v[kindParam], kinds),
		Protocols: distinct(v[protocolParam], notEmpty),
		Issuers:   distinct(v[issuerParam], notEmpty),
	}

	if slices.ContainsFunc(states, func(s stateSpec) bool { return s.ID == v.Get(stateParam) }) {
		f.State = v.Get(stateParam)
	}

	return f
}

func (f *filter) Values() url.Values {
	v := url.Values{}
	if f.State != "" {
		v.Set(stateParam, f.State)
	}

	for param, values := range map[string][]string{
		roleParam: f.Roles, kindParam: f.Kinds, protocolParam: f.Protocols, issuerParam: f.Issuers,
	} {
		for _, value := range values {
			v.Add(param, value)
		}
	}

	return v
}

// Count is the number of filters set; the group shown is not one.
func (f *filter) Count() int {
	return len(f.Roles) + len(f.Kinds) + len(f.Protocols) + len(f.Issuers)
}

// matches tells whether a certificate passes the filters: its role and its
// issuer among the chosen ones, and one of its holders of a chosen kind and
// of a chosen protocol.
func (f *filter) matches(cert *Certificate) bool {
	if len(f.Roles) > 0 && !slices.Contains(f.Roles, cert.Role) {
		return false
	}

	if len(f.Issuers) > 0 && !slices.Contains(f.Issuers, issuerOf(cert)) {
		return false
	}

	if len(f.Kinds) == 0 && len(f.Protocols) == 0 {
		return true
	}

	return slices.ContainsFunc(cert.Uses, func(use Use) bool {
		return (len(f.Kinds) == 0 || slices.Contains(f.Kinds, use.Kind)) &&
			(len(f.Protocols) == 0 || slices.Contains(f.Protocols, use.Protocol))
	})
}

func filterOf(q *liststate.Query) *filter {
	if f, ok := q.Filters.(*filter); ok {
		return f
	}

	return &filter{}
}

// issuerOf is the issuer a certificate is filtered by; none for one that
// signs itself.
func issuerOf(cert *Certificate) string {
	if cert.SelfSigned {
		return ""
	}

	return cert.Issuer
}

// protoLabel names a protocol as the product shows it ("R66-TLS").
func protoLabel(key string) string {
	if p := protoform.ProtocolOf(key); p != nil {
		return p.Label
	}

	return key
}

// searched tells whether the search matches a certificate: its subject, its
// issuer, or the name of one of its holders.
func searched(search liststate.Search, cert *Certificate) bool {
	if search.Empty() || search.Matches(cert.Subject) || search.Matches(cert.Issuer) {
		return true
	}

	return slices.ContainsFunc(cert.Uses, func(use Use) bool {
		return search.Matches(use.Name) || search.Matches(use.Holder)
	})
}

// box is a checkbox of a filter.
type box struct {
	Name    string
	Value   string
	Label   string
	Checked bool
}

// holder is an object that holds a certificate, as a cell names it.
type holder struct {
	Kind string // translated
	Name string
	URL  string
}

type row struct {
	Subject  string
	URL      string // its sheet, with the state of the list to come back to
	ActID    string // the id of its menu, unique in the page
	Actions  []gui.Action
	Role     string // RolePresented, RoleTrusted or RoleAuthority
	RoleText string
	RoleHelp string
	First    holder
	More     int    // the other holders
	Holders  string // every holder, for the tooltip
	Issuer   string
	End      string
	Life     string
	LifeHelp string
	Left     gui.Status
}

// group is a tab of the screen: its tile counts its certificates, its panel
// shows one page of them.
type group struct {
	ID          string
	Selected    bool
	Caption     string
	Sort        string
	Dir         string
	Base        string // address of the group, which the column headers extend with the sort
	Rows        []row
	Tile        gui.TileProps
	Pager       *liststate.Pager
	PagerHidden map[string]string
	Size        int
	Empty       string // what an empty group says
}

type listData struct {
	Action       string
	Q            string
	Hidden       map[string]string
	State        string // the group shown, carried by the toolbar
	Roles        []box
	Kinds        []box
	Protocols    []box
	Issuers      []box
	FiltersOpen  bool
	FiltersCount int
	ResetURL     string
	ExportURL    string // the export of what the list shows
	Count        string
	Groups       []group
	Sizes        []int
	ReadAt       string
	Empty        bool
	// NoneVisible: the node holds certificates, none on an object the user
	// may read.
	NoneVisible bool
	NoMatch     bool
	NoMatchText string
	NoMatchURL  string
	NoMatchLink string
	Error       bool
	RetryURL    string
}

// List serves GET /webui/certificates.
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) {
	fragment := liststate.IsListFragment(r)
	if listSpec.Restore(w, r) {
		return
	}

	translate := h.shell.Translator(r)
	query := listSpec.Parse(r.URL.Query())
	screen := common.Screen{
		Title:   translate("certs.title"),
		Section: constants.SidebarSectionMonitoring,
		Menu:    constants.SidebarMenuCertificates,
		Doc:     docPage,
		Crumbs: []gui.Crumb{
			{Label: translate("nav.home"), URL: common.WebuiURL("/home")},
			{Label: translate("nav.supervision")},
			{Label: translate("certs.title")},
		},
		Stylesheets: []string{stylesheet},
		Head:        gui.LiveAssets(),
		Wide:        true,
	}

	all, err := Read(h.db)
	if err != nil {
		h.logger.Errorf("failed to list the certificates: %v", err)

		if fragment {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)

			return
		}

		screen.Status = http.StatusInternalServerError
		h.shell.Render(w, h.logger, r, screen,
			listView(listData{Error: true, RetryURL: listSpec.ListURLOf(query.WithPage(query.Page))}))

		return
	}

	visible := Visible(all, common.GetUser(r).Permissions)
	data := buildList(translate, visible, query, h.now(), common.GetUser(r).Permissions)
	data.NoneVisible = len(visible) == 0 && len(all) > 0

	if fragment {
		h.shell.RenderFragment(w, h.logger, r, listFragment(data))

		return
	}

	h.shell.Render(w, h.logger, r, screen, listView(data))
}

// checkedFilter reads the filters of a list state and checks them against
// the list: a protocol or an issuer the list does not hold is dropped, before
// any address carries it. It returns the values the list holds as well.
func checkedFilter(all []Certificate, asked *liststate.Query) (active filter, protocols, issuers []string) {
	active = *filterOf(asked)
	protocols, issuers = valuesOf(all)
	active.Protocols, active.Issuers = known(active.Protocols, protocols), known(active.Issuers, issuers)

	return active, protocols, issuers
}

// matching keeps the certificates a search and filters keep, whatever their
// group: the list and its export show the same ones.
func matching(all []Certificate, search liststate.Search, active *filter) []Certificate {
	var kept []Certificate

	for i := range all {
		if searched(search, &all[i]) && active.matches(&all[i]) {
			kept = append(kept, all[i])
		}
	}

	return kept
}

// buildList computes the page: search and filters, the four groups, the
// group shown, its sort and its page.
func buildList(translate gui.Translator, all []Certificate, asked *liststate.Query, now time.Time,
	perms model.PermsMask,
) listData {
	// The filters are checked against the list on a copy of the state asked:
	// every address of the page is built from that copy.
	checked := *asked
	filters, protocols, issuers := checkedFilter(all, asked)
	query, active := &checked, &filters
	query.Filters = active
	data := listData{
		Action:   listSpec.ListURLOf(nil),
		Q:        query.Q,
		Hidden:   query.ToolbarHidden(),
		State:    active.State,
		ResetURL: listSpec.ResetURL(),
		Sizes:    liststate.DefaultSizes,
		ReadAt:   now.Format(time.TimeOnly),
	}
	data.FiltersCount, data.FiltersOpen = active.Count(), active.Count() > 0
	data.ExportURL = exportURL(query, active)

	data.Roles, data.Kinds = roleBoxes(translate, active), kindBoxes(translate, active)
	data.Protocols = valueBoxes(protocolParam, protocols, active.Protocols, protoLabel)
	data.Issuers = valueBoxes(issuerParam, issuers, active.Issuers, func(issuer string) string { return issuer })

	byState := map[string][]Certificate{}
	matched := matching(all, query.Search, active)
	kept := len(matched)

	for i := range matched {
		state := matched[i].State(now)
		byState[state] = append(byState[state], matched[i])
	}

	data.Count = counter.Text(translate, len(all), kept)

	switch {
	case len(all) == 0:
		data.Empty = true

		return data
	case kept == 0:
		data.NoMatch = true

		if query.Q != "" {
			withoutQ := *query
			withoutQ.Q = ""
			data.NoMatchText = translate("certs.none.title", "query", query.Q)
			data.NoMatchURL, data.NoMatchLink = listSpec.ExplicitListURL(withoutQ.Values()), translate("search.clear")
		} else {
			data.NoMatchText = translate("certs.none.filters")
			data.NoMatchURL, data.NoMatchLink = listSpec.ResetURL(), translate("filters.reset")
		}

		return data
	}

	shown := shownState(active.State, byState)

	for _, spec := range states {
		// The sort and the page apply to the group shown; the others keep
		// the default sort and start at their first page.
		groupQuery := *query
		groupFilter := *active
		groupFilter.State = spec.ID
		groupQuery.Filters = &groupFilter

		if spec.ID != shown {
			groupQuery.Sort, groupQuery.Dir, groupQuery.Page = sortExpiry, liststate.DirAsc, 1
		}

		data.Groups = append(data.Groups,
			makeGroup(translate, spec, byState[spec.ID], &groupQuery, spec.ID == shown, now, perms))
	}

	return data
}

// shownState is the group shown: the one asked for, else the most urgent one
// that holds a certificate.
func shownState(asked string, byState map[string][]Certificate) string {
	if asked != "" {
		return asked
	}

	for _, spec := range states {
		if len(byState[spec.ID]) > 0 {
			return spec.ID
		}
	}

	return states[0].ID
}

func makeGroup(translate gui.Translator, spec stateSpec, certs []Certificate, query *liststate.Query,
	selected bool, now time.Time, perms model.PermsMask,
) group {
	title := translate(stateKeyPrefix+spec.ID, delays()...)
	sortCerts(translate, certs, query.Sort, query.Dir)

	result := group{
		ID:       spec.ID,
		Selected: selected,
		Sort:     query.Sort,
		Dir:      query.Dir,
		Size:     query.Size,
		Base:     listSpec.ListURLOf(query.FilterValues()),
		Empty:    translate("certs.empty_group."+spec.ID, delays()...),
		Tile: gui.TileProps{
			Label: title, Value: strconv.Itoa(len(certs)), Variant: spec.Variant,
			SR: counted(translate, len(certs),
				"certs.tile.sr_none", "certs.tile.sr_one", "certs.tile.sr", "state", title),
			Statuses: []gui.Status{{State: spec.Status, Label: translate("certs.tile.status." + spec.ID), Strong: true}},
			Foot:     tileFoot(translate, spec.ID, certs),
			Href:     listSpec.ListURLOf(query.FilterValues()), Controls: spec.ID, Selected: selected,
		},
	}

	if len(certs) == 0 {
		return result
	}

	bounds := query.Bounds(len(certs))
	result.Caption = translate("certs.caption", "state", title,
		"page", bounds.Page, "pages", bounds.Pages, "sort", translate(sortKeyPrefix+query.Sort))

	carried := query.Encode(bounds.Page)

	for i := range certs[bounds.From:bounds.To] {
		line := makeRow(translate, &certs[bounds.From+i], now)
		line.URL = liststate.WithRet(sheetURL(&certs[bounds.From+i]), carried)
		line.ActID = "certs-act-" + spec.ID + "-" + strconv.Itoa(i)
		line.Actions = []gui.Action{
			{Icon: "eye", Label: translate("certs.action.view"), URL: line.URL},
			{Icon: "download", Label: translate("certs.action.download"), URL: sheetURL(&certs[bounds.From+i]) + downloadPath},
		}

		if cert := &certs[bounds.From+i]; replaceable(cert, perms) {
			line.Actions = append(line.Actions, gui.Action{
				Icon: "rotate", Label: translate("certs.action.replace"),
				URL: liststate.WithRet(replaceURL(cert), carried),
			})
		}

		result.Rows = append(result.Rows, line)
	}

	result.PagerHidden = query.PagerHidden()
	result.Pager = listSpec.Pager(query,
		translate("certs.pager", "from", bounds.From+1, "to", bounds.To, "total", len(certs)), bounds)

	return result
}

// delays are the bounds of the groups, in days, for the texts that name them:
// the thresholds in force.
func delays() []any {
	rule := certinfo.CurrentThresholds()

	return []any{"soon", int(rule.Warning / day), "later", int(rule.Notice / day)}
}

// counted words a count with the key for none, for one or for several.
func counted(translate gui.Translator, n int, none, one, many string, args ...any) string {
	key := many

	switch n {
	case 0:
		key = none
	case 1:
		key = one
	}

	return translate(key, append([]any{"n", n}, args...)...)
}

// tileFoot says what matters in a group: who has to act for the urgent
// ones, the next end for the others.
func tileFoot(translate gui.Translator, state string, certs []Certificate) string {
	if len(certs) == 0 {
		return ""
	}

	switch state {
	case StateExpired, StateSoon:
		own := 0

		for i := range certs {
			if certs[i].Role == RolePresented {
				own++
			}
		}

		return counted(translate, own, "certs.tile.own_none", "certs.tile.own_one", "certs.tile.own")
	case StateLater:
		next := certs[0].Expires
		for i := range certs {
			if certs[i].Expires.Before(next) {
				next = certs[i].Expires
			}
		}

		return translate("certs.tile.next", "date", next.Format(translate("auth.date")))
	default:
		return translate("certs.tile.nothing")
	}
}

func makeRow(translate gui.Translator, cert *Certificate, now time.Time) row {
	names := make([]string, 0, len(cert.Uses))
	for i := range cert.Uses {
		names = append(names, holderOf(translate, &cert.Uses[i]).text())
	}

	life := lifeDays(cert)
	layout := translate("auth.date")

	return row{
		Subject:  cert.Subject,
		Role:     cert.Role,
		RoleText: translate(roleKeyPrefix + cert.Role),
		RoleHelp: translate(roleKeyPrefix + cert.Role + "_help"),
		First:    holderOf(translate, &cert.Uses[0]),
		More:     len(cert.Uses) - 1,
		Holders:  strings.Join(names, " ; "),
		Issuer:   issuerText(translate, &cert.Info),
		End:      cert.Expires.Format(layout),
		Life:     translate("certs.days", "n", life),
		LifeHelp: translate("auth.detail.validity_text",
			"from", cert.NotBefore.Format(layout), "to", cert.NotAfter.Format(layout)),
		Left: leftOf(translate, cert, now),
	}
}

// issuerText names the issuer, or says that the certificate signs itself.
func issuerText(translate gui.Translator, info *certinfo.Info) string {
	if info.SelfSigned {
		return translate("auth.detail.self_signed")
	}

	return info.Issuer
}

// lifeDays is the lifetime of a certificate, in days.
func lifeDays(cert *Certificate) int {
	return int(cert.NotAfter.Sub(cert.NotBefore).Round(day) / day)
}

// daysLeft counts the days to the end of the chain of a certificate; negative
// once it is past.
func daysLeft(cert *Certificate, now time.Time) int {
	return int(cert.Expires.Sub(now) / day)
}

// leftOf says how long a certificate has left, in days, with the state of
// its group: the word carries the state, the shape is left to the tile.
func leftOf(translate gui.Translator, cert *Certificate, now time.Time) gui.Status {
	days := daysLeft(cert, now)

	switch cert.State(now) {
	case StateExpired:
		if days == 0 {
			return gui.Status{State: "ko", Label: translate("certs.left.expired_today"), Strong: true}
		}

		return gui.Status{State: "ko", Label: translate("certs.left.expired", "n", -days), Strong: true}
	case StateSoon:
		if days == 0 {
			return gui.Status{State: "warn", Label: translate("certs.left.today"), Strong: true}
		}

		return gui.Status{State: "warn", Label: translate("certs.left.in", "n", days), Strong: true}
	default:
		return gui.Status{Label: translate("certs.left.in", "n", days)}
	}
}

// holderOf names an object and links its sheet. An account is named with the
// server or the partner it belongs to.
func holderOf(translate gui.Translator, use *Use) holder {
	id := strconv.FormatInt(use.ID, 10)
	parent := strconv.FormatInt(use.HolderID, 10)
	named := holder{Kind: translate(kindKeyPrefix + use.Kind), Name: use.Name}

	switch use.Kind {
	case KindServer:
		named.URL = common.WebuiURL("/servers/" + id)
	case KindPartner:
		named.URL = common.WebuiURL("/partners/" + id)
	case KindLocalAccount:
		named.Name = translate("certs.account_of", "account", use.Name, "holder", use.Holder)
		named.URL = common.WebuiURL("/servers/" + parent + "/accounts/" + id)
	case KindRemoteAccount:
		named.Name = translate("certs.account_of", "account", use.Name, "holder", use.Holder)
		named.URL = common.WebuiURL("/partners/" + parent + "/accounts/" + id)
	default:
		named.URL = common.WebuiURL("/authorities/" + id)
	}

	return named
}

func (h holder) text() string { return h.Kind + " " + h.Name }

// sortCerts sorts by the asked column, on what the cell shows; ties keep the
// nearest end first.
func sortCerts(translate gui.Translator, certs []Certificate, key, dir string) {
	lifeOf := func(c *Certificate) time.Duration { return c.NotAfter.Sub(c.NotBefore) }

	slices.SortStableFunc(certs, func(left, right Certificate) int {
		var order int

		switch key {
		case sortSubject:
			order = strings.Compare(strings.ToLower(left.Subject), strings.ToLower(right.Subject))
		case sortRole:
			order = cmp.Compare(slices.Index(roles, left.Role), slices.Index(roles, right.Role))
		case sortIssuer:
			issuerLeft, issuerRight := issuerText(translate, &left.Info), issuerText(translate, &right.Info)
			order = strings.Compare(strings.ToLower(issuerLeft), strings.ToLower(issuerRight))
		case sortLife:
			order = cmp.Compare(lifeOf(&left), lifeOf(&right))
		default:
			order = left.Expires.Compare(right.Expires)
		}

		if dir == liststate.DirDesc {
			order = -order
		}

		return cmp.Or(order, left.Expires.Compare(right.Expires), strings.Compare(left.Subject, right.Subject))
	})
}

func roleBoxes(translate gui.Translator, active *filter) []box {
	boxes := make([]box, 0, len(roles))
	for _, role := range roles {
		boxes = append(boxes, box{
			Name: roleParam, Value: role, Label: translate(roleKeyPrefix + role + "_help"),
			Checked: slices.Contains(active.Roles, role),
		})
	}

	return boxes
}

func kindBoxes(translate gui.Translator, active *filter) []box {
	boxes := make([]box, 0, len(kinds))
	for _, kind := range kinds {
		boxes = append(boxes, box{
			Name: kindParam, Value: kind, Label: translate(kindKeyPrefix + kind),
			Checked: slices.Contains(active.Kinds, kind),
		})
	}

	return boxes
}

// valuesOf lists the protocols and the issuers met in the certificates the
// user may see.
func valuesOf(all []Certificate) (protocols, issuers []string) {
	for i := range all {
		if issuer := issuerOf(&all[i]); issuer != "" && !slices.Contains(issuers, issuer) {
			issuers = append(issuers, issuer)
		}

		for j := range all[i].Uses {
			if protocol := all[i].Uses[j].Protocol; protocol != "" && !slices.Contains(protocols, protocol) {
				protocols = append(protocols, protocol)
			}
		}
	}

	return protocols, issuers
}

// valueBoxes offers the values of a filter, sorted by label.
func valueBoxes(param string, values, checked []string, label func(string) string) []box {
	boxes := make([]box, 0, len(values))
	for _, value := range values {
		boxes = append(boxes, box{
			Name: param, Value: value, Label: label(value), Checked: slices.Contains(checked, value),
		})
	}

	slices.SortFunc(boxes, func(a, b box) int {
		return strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))
	})

	return boxes
}
