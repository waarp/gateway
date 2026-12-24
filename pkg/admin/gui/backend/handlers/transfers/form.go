package transfers

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"code.waarp.fr/lib/gui"
	"golang.org/x/exp/collection/set"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/liststate"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/protoform"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/internal"
	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/tasks"
)

// Names of the fields of the pages that add and preregister a transfer.
const (
	fieldFile    = "file"
	fieldOutput  = "output"
	fieldRule    = "rule"
	fieldAccount = "account"
	fieldClient  = "client"
	fieldStart   = "start"
	// The transfer information: one name and one value per row, as the page
	// this screen replaces; "add_info" asks for one more row without
	// JavaScript.
	fieldInfoName  = "info_name"
	fieldInfoValue = "info_value"
	fieldInfoAdd   = "add_info"
	// The stored JSON of a value shown again (a task edited), kept while the
	// value is unchanged; empty for a typed one.
	fieldInfoRaw = "info_raw"
	fieldTries   = "tries"
	fieldDelay   = "delay"
	fieldFactor  = "factor"

	maxTries = 127 // the attempts are an int8
)

type field = protoform.Field

// option is a choice of a select, in a group (the direction of a rule, the
// partner or the server of an account).
type option struct {
	Value    string
	Label    string
	Selected bool
	// Restricted marks a rule that lists who may use it: transfers.js then
	// offers the accounts it authorizes alone.
	Restricted bool
	// Rules lists, space separated, the restricted rules that authorize the
	// account: those that list it, or its partner or server. Empty when none.
	Rules string
	// Protocol is the protocol key of a client, or of the partner of an
	// account (data-protocol): transfers.js offers, for the account chosen,
	// the clients of its partner's protocol alone.
	Protocol string
}

type optGroup struct {
	Label   string
	Options []option
}

// formData is the page that adds a client transfer (Server false) or
// preregisters a server transfer (Server true).
type formData struct {
	Title     string
	Action    string
	CancelURL string
	Server    bool
	HasErrors bool
	Refused   string // a refusal of the model no field carries

	File      field
	Output    field
	Rule      field
	Rules     []optGroup
	Account   field
	Accounts  []optGroup
	Client    field
	Clients   []option
	Start     field      // the start of a client transfer, the due date of a server one
	Infos     []InfoPair // the rows of the transfer information, an empty one last
	InfoError string
	Tries     field
	Delay     field
	Factor    field
}

// InfoPair is a row of the transfer information. Raw is the stored JSON of
// the value (a task edited): an unchanged value keeps it, so that a number
// stays a number; the transfer form leaves it empty.
type InfoPair struct {
	Name    string
	Value   string
	Raw     string
	Invalid bool
}

// ReadInfoPairs reads the posted rows of the transfer information, in
// order; an empty row is dropped.
func ReadInfoPairs(values url.Values) []InfoPair {
	var out []InfoPair

	names, vals, raws := values[fieldInfoName], values[fieldInfoValue], values[fieldInfoRaw]
	for i, name := range names {
		pair := InfoPair{Name: strings.TrimSpace(name)}
		if i < len(vals) {
			pair.Value = strings.TrimSpace(vals[i])
		}

		if i < len(raws) {
			pair.Raw = raws[i]
		}

		if pair.Name != "" || pair.Value != "" {
			out = append(out, pair)
		}
	}

	return out
}

// AddsInfo says whether the form asks for one more row of transfer
// information (without JavaScript): it comes back as typed, nothing saved.
func AddsInfo(values url.Values) bool { return values.Has(fieldInfoAdd) }

// InfoObject reads the rows of the transfer information: a value needs a
// name, a name comes once (the faulty row marked, its message returned); a
// value unchanged since it was shown keeps its stored JSON.
func InfoObject(translate gui.Translator, pairs []InfoPair) (map[string]any, string) {
	info := map[string]any{}
	msg := ""

	for i := range pairs {
		pair := &pairs[i]

		switch _, twice := info[pair.Name]; {
		case pair.Name == "":
			pair.Invalid, msg = true, translate("transfers.form.error.info_name", "n", i+1)
		case twice:
			pair.Invalid, msg = true, translate("transfers.form.error.info_twice", "name", pair.Name)
		case pair.Raw != "" && json.Valid([]byte(pair.Raw)) && InfoText(json.RawMessage(pair.Raw)) == pair.Value:
			info[pair.Name] = json.RawMessage(pair.Raw)
		default:
			info[pair.Name] = pair.Value
		}
	}

	return info, msg
}

// InfoPairs are the rows of a stored transfer information, by name, each
// value shown as text (a string as it is, any other value as its JSON).
func InfoPairs(info map[string]json.RawMessage) []InfoPair {
	out := make([]InfoPair, 0, len(info))
	for _, name := range slices.Sorted(maps.Keys(info)) {
		out = append(out, InfoPair{Name: name, Value: InfoText(info[name]), Raw: string(info[name])})
	}

	return out
}

// PairRows are the rows of the free keys of a task (SETINFO), by name, each
// value as it is stored.
func PairRows(args map[string]string) []InfoPair {
	out := make([]InfoPair, 0, len(args))
	for _, name := range slices.Sorted(maps.Keys(args)) {
		out = append(out, InfoPair{Name: name, Value: args[name]})
	}

	return out
}

// SelfReference finds, among the rows of transfer information a task sets, a
// value that reads an information the same rows set, itself included:
// the variables of a task are replaced before it runs, from the information
// as it is then, so such a value takes the value from before the task, or
// nothing. It gives the row and the key read, and whether it found one. A
// marker reads a key as it is, like the tasks do: #TI___followID__# reads
// __followID__, and no other spelling.
func SelfReference(rows []InfoPair) (row int, ref string, found bool) {
	names := make(set.Set[string], len(rows))
	for _, pair := range rows {
		names.Insert(pair.Name)
	}

	for i, pair := range rows {
		for _, key := range tasks.InfoMarkers(pair.Value) {
			if names.Contains(key) {
				return i, key, true
			}
		}
	}

	return 0, "", false
}

// infoActions are the actions of a row of transfer information, run by
// transfers.js: a variable inserted into the value when the tasks
// substitute them (vars names the list), the row removed. The removal alone
// renders as the icon button, named with the row.
func infoActions(ctx context.Context, n int, vars string) []gui.Action {
	remove := gui.Action{Icon: "xmark", Label: gui.T(ctx, "transfers.form.info_remove"), Command: "remove", Danger: true}
	if vars == "" {
		remove.Label = gui.T(ctx, "transfers.form.info_remove_n", "n", n)

		return []gui.Action{remove}
	}

	return []gui.Action{{Icon: "list", Label: gui.T(ctx, "transfers.form.info_vars"), Command: "vars"}, remove}
}

// InfoText is a stored value of the transfer information as a row shows it.
func InfoText(raw json.RawMessage) string {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text
	}

	return string(raw)
}

// pageOf is the page that adds (or preregisters) a transfer, without its
// choices: its title, where it posts, where "Cancel" leads; a due date one
// day ahead for a server transfer.
func pageOf(translate gui.Translator, r *http.Request, server bool) *formData {
	form := &formData{
		Title: translate("transfers.new.title"), Action: r.URL.RequestURI(), CancelURL: listURL(ret(r)), Server: server,
	}

	if server {
		form.Title = translate("transfers.preregister.title")
		form.Start.Value = time.Now().Add(24 * time.Hour).Format(localLayout) //nolint:mnd // one day ahead
	}

	return form
}

// choices reads what the selects of the page offer: the rules by direction,
// the accounts by partner (or by server), the clients.
func (h *Handlers) choices(translate gui.Translator, form *formData) error {
	rules, err := internal.ListRules(h.db, "name", true, 0, 0)
	if err != nil {
		return err //nolint:wrapcheck // logged by the caller
	}

	var accesses model.RuleAccesses
	if selectErr := h.db.Select(&accesses).Run(); selectErr != nil {
		return selectErr //nolint:wrapcheck // logged by the caller
	}

	grants := grantsOf(accesses)

	send := optGroup{Label: translate("transfers.form.rules_send")}
	receive := optGroup{Label: translate("transfers.form.rules_receive")}

	for _, rule := range rules {
		opt := option{Value: strconv.FormatInt(rule.ID, 10), Label: rule.Name, Restricted: grants.restricted[rule.ID]}
		opt.Selected = opt.Value == form.Rule.Value

		if rule.IsSend {
			send.Options = append(send.Options, opt)
		} else {
			receive.Options = append(receive.Options, opt)
		}
	}

	form.Rules = []optGroup{send, receive}

	if form.Server {
		return h.serverChoices(form, grants)
	}

	return h.clientChoices(form, grants)
}

// clientChoices are the remote accounts by partner, and the clients.
func (h *Handlers) clientChoices(form *formData, grants ruleGrants) error {
	var partners model.RemoteAgents
	if err := h.db.Select(&partners).OrderBy("name", true).Run(); err != nil {
		return err //nolint:wrapcheck // logged by the caller
	}

	var accounts model.RemoteAccounts
	if err := h.db.Select(&accounts).OrderBy("login", true).Run(); err != nil {
		return err //nolint:wrapcheck // logged by the caller
	}

	for _, partner := range partners {
		group := optGroup{Label: partner.Name}

		for _, account := range accounts {
			if account.RemoteAgentID != partner.ID {
				continue
			}

			opt := accountOption(account.ID, account.Login, form.Account.Value)
			opt.Rules = grants.rulesOf(account.ID, partner.ID, grants.byRemoteAccount, grants.byRemoteAgent)
			opt.Protocol = partner.Protocol
			group.Options = append(group.Options, opt)
		}

		if len(group.Options) > 0 {
			form.Accounts = append(form.Accounts, group)
		}
	}

	var clients model.Clients
	if err := h.db.Select(&clients).OrderBy("name", true).Run(); err != nil {
		return err //nolint:wrapcheck // logged by the caller
	}

	for _, client := range clients {
		form.Clients = append(form.Clients, option{
			Value: client.Name, Label: client.Name + " · " + protocolLabel(client.Protocol),
			Selected: client.Name == form.Client.Value, Protocol: client.Protocol,
		})
	}

	return nil
}

// ClientMismatch is the message that refuses a client whose protocol is not
// the protocol of the partner, "" when they match; the page that adds
// a transfer and the TRANSFER task of a rule share it, under the client
// field, before the model says the same in its own words.
func ClientMismatch(translate gui.Translator, clientProtocol, partnerProtocol string) string {
	if clientProtocol == partnerProtocol {
		return ""
	}

	return translate("transfers.form.error.client_protocol",
		"client", protocolLabel(clientProtocol), "partner", protocolLabel(partnerProtocol))
}

// serverChoices are the local accounts by server.
func (h *Handlers) serverChoices(form *formData, grants ruleGrants) error {
	var servers model.LocalAgents
	if err := h.db.Select(&servers).OrderBy("name", true).Run(); err != nil {
		return err //nolint:wrapcheck // logged by the caller
	}

	var accounts model.LocalAccounts
	if err := h.db.Select(&accounts).OrderBy("login", true).Run(); err != nil {
		return err //nolint:wrapcheck // logged by the caller
	}

	for _, server := range servers {
		group := optGroup{Label: server.Name}

		for _, account := range accounts {
			if account.LocalAgentID == server.ID {
				opt := accountOption(account.ID, account.Login, form.Account.Value)
				opt.Rules = grants.rulesOf(account.ID, server.ID, grants.byLocalAccount, grants.byLocalAgent)
				group.Options = append(group.Options, opt)
			}
		}

		if len(group.Options) > 0 {
			form.Accounts = append(form.Accounts, group)
		}
	}

	return nil
}

// ruleGrants are the access entries of the rules, by what they list. A rule
// without any entry is open to everyone; the others authorize the accounts
// they list and every account of the partners or servers they list, as
// model.IsRuleAuthorized reads them.
type ruleGrants struct {
	restricted                     map[int64]bool
	byRemoteAccount, byRemoteAgent map[int64][]int64
	byLocalAccount, byLocalAgent   map[int64][]int64
}

func grantsOf(accesses model.RuleAccesses) ruleGrants {
	g := ruleGrants{
		restricted:      map[int64]bool{},
		byRemoteAccount: map[int64][]int64{}, byRemoteAgent: map[int64][]int64{},
		byLocalAccount: map[int64][]int64{}, byLocalAgent: map[int64][]int64{},
	}

	for _, a := range accesses {
		g.restricted[a.RuleID] = true

		switch {
		case a.RemoteAccountID.Valid:
			g.byRemoteAccount[a.RemoteAccountID.Int64] = append(g.byRemoteAccount[a.RemoteAccountID.Int64], a.RuleID)
		case a.RemoteAgentID.Valid:
			g.byRemoteAgent[a.RemoteAgentID.Int64] = append(g.byRemoteAgent[a.RemoteAgentID.Int64], a.RuleID)
		case a.LocalAccountID.Valid:
			g.byLocalAccount[a.LocalAccountID.Int64] = append(g.byLocalAccount[a.LocalAccountID.Int64], a.RuleID)
		case a.LocalAgentID.Valid:
			g.byLocalAgent[a.LocalAgentID.Int64] = append(g.byLocalAgent[a.LocalAgentID.Int64], a.RuleID)
		}
	}

	return g
}

// rulesOf lists, sorted and once each, the restricted rules that authorize
// an account: those listing the account, those listing its partner or server.
func (g ruleGrants) rulesOf(account, agent int64, byAccount, byAgent map[int64][]int64) string {
	ids := slices.Concat(byAccount[account], byAgent[agent])
	slices.Sort(ids)

	parts := make([]string, 0, len(ids))
	for _, id := range slices.Compact(ids) {
		parts = append(parts, strconv.FormatInt(id, 10))
	}

	return strings.Join(parts, " ")
}

func accountOption(id int64, login, chosen string) option {
	value := strconv.FormatInt(id, 10)

	return option{Value: value, Label: login, Selected: value == chosen}
}

// read fills the form with the posted values.
func (f *formData) read(values url.Values) {
	get := func(name string) string { return strings.TrimSpace(values.Get(name)) }

	f.File.Value, f.Output.Value = get(fieldFile), get(fieldOutput)
	f.Rule.Value, f.Account.Value, f.Client.Value = get(fieldRule), get(fieldAccount), get(fieldClient)
	f.Start.Value = get(fieldStart)

	f.Infos = ReadInfoPairs(values)
	f.Tries.Value, f.Delay.Value, f.Factor.Value = get(fieldTries), get(fieldDelay), get(fieldFactor)
}

// parsed is what the form gives once checked.
type parsed struct {
	rule    *model.Rule
	start   time.Time
	info    map[string]any
	tries   int8
	delay   int32
	factor  float32
	account int64
}

// validate checks the form before the model: the file, the rule, the
// account, the date, the transfer information and the retries.
func (h *Handlers) validate(translate gui.Translator, form *formData) (parsed, bool) {
	var out parsed

	refuse := func(fld *field, msg string) {
		fld.Error = msg
		form.HasErrors = true
	}
	fail := func(fld *field, key string) { refuse(fld, translate(key)) }

	if form.File.Value == "" {
		fail(&form.File, "transfers.form.error.required")
	}

	if id, err := strconv.ParseInt(form.Rule.Value, 10, 64); err != nil {
		fail(&form.Rule, "transfers.form.error.choose")
	} else if rule, getErr := internal.GetRuleByID(h.db, id); getErr != nil {
		fail(&form.Rule, "transfers.form.error.choose")
	} else {
		out.rule = rule
	}

	if id, err := strconv.ParseInt(form.Account.Value, 10, 64); err != nil {
		fail(&form.Account, "transfers.form.error.choose")
	} else {
		out.account = id
	}

	if !form.Server && form.Client.Value == "" {
		// The model still takes a client by default; the interface asks for
		// what the product will require.
		fail(&form.Client, "transfers.form.error.choose")
	}

	switch start, ok := parseLocal(form.Start.Value); {
	case ok && form.Server && !start.After(time.Now()):
		// As the REST API: a due date in the past would never be met.
		fail(&form.Start, "transfers.form.error.due_past")
	case ok:
		out.start = start
	case form.Start.Value != "" || form.Server:
		fail(&form.Start, "transfers.form.error.date")
	}

	out.info = form.infos(translate)
	out.tries, out.delay, out.factor = form.retries(translate, refuse)

	return out, !form.HasErrors
}

// factorNumber is the field of the growth factor of the retry delay: a
// decimal, 0 or more (0: the factor of the client), stored in 32 bits, the
// same as the retryIncrementFactor argument of the TRANSFER task.
func factorNumber() *protoform.Number { return &protoform.Number{Decimal: true, Float32: true} }

// retries reads the retries of a client transfer, each one optional: the
// attempts, the first delay in seconds, the growth factor.
func (f *formData) retries(translate gui.Translator, refuse func(fld *field, msg string),
) (tries int8, delay int32, factor float32) {
	if f.Tries.Value != "" {
		if n, err := strconv.ParseInt(f.Tries.Value, 10, 8); err != nil || n < 0 {
			refuse(&f.Tries, translate("transfers.form.error.tries", "max", maxTries))
		} else {
			tries = int8(n)
		}
	}

	if f.Delay.Value != "" {
		if n, err := strconv.ParseInt(f.Delay.Value, 10, 32); err != nil || n < 0 {
			refuse(&f.Delay, translate("transfers.form.error.delay"))
		} else {
			delay = int32(n)
		}
	}

	if f.Factor.Value != "" {
		if value, msg := factorNumber().Read(translate, f.Factor.Value); msg != "" {
			refuse(&f.Factor, msg)
		} else {
			factor = float32(value)
		}
	}

	return tries, delay, factor
}

// infos reads the transfer information of the form: a value needs a name,
// and a name comes once.
func (f *formData) infos(translate gui.Translator) map[string]any {
	info, msg := InfoObject(translate, f.Infos)
	if msg != "" {
		f.InfoError, f.HasErrors = msg, true
	}

	return info
}

// render shows the page, with its choices.
func (h *Handlers) render(w http.ResponseWriter, r *http.Request, form *formData, status int) {
	translate := h.shell.Translator(r)
	form.Infos = append(form.Infos, InfoPair{}) // the row to fill next

	screen := h.screen(form.Title, crumbs(translate, form.Title, ret(r)), status)
	screen.Scripts = []string{script} // the rows of the transfer information
	screen.Return = &gui.Link{Label: translate("transfers.back"), URL: listURL(ret(r))}
	h.shell.Render(w, h.logger, r, screen, formView(form))
}

// NewForm serves GET /webui/transfers/new.
func (h *Handlers) NewForm(w http.ResponseWriter, r *http.Request) { h.showForm(w, r, false) }

// PreregisterForm serves GET /webui/transfers/preregister.
func (h *Handlers) PreregisterForm(w http.ResponseWriter, r *http.Request) { h.showForm(w, r, true) }

func (h *Handlers) showForm(w http.ResponseWriter, r *http.Request, server bool) {
	translate := h.shell.Translator(r)

	form := pageOf(translate, r, server)
	if err := h.choices(translate, form); err != nil {
		h.logger.Errorf("failed to read the choices of the transfer form: %v", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)

		return
	}

	h.render(w, r, form, 0)
}

// Create serves POST /webui/transfers/new: a client transfer, planned at the
// given start (now by default). The list follows, with a notification.
func (h *Handlers) Create(w http.ResponseWriter, r *http.Request) { h.save(w, r, false) }

// Preregister serves POST /webui/transfers/preregister: a server transfer,
// available until its due date.
func (h *Handlers) Preregister(w http.ResponseWriter, r *http.Request) { h.save(w, r, true) }

// save reads, checks and stores the posted form. A refused form, by the
// screen or by the model, is rendered again with its errors (422).
func (h *Handlers) save(w http.ResponseWriter, r *http.Request, server bool) {
	translate := h.shell.Translator(r)

	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)

		return
	}

	form := pageOf(translate, r, server)
	form.read(r.PostForm)

	// One more row of transfer information, without JavaScript: the form
	// comes back as typed, nothing is checked nor saved.
	if AddsInfo(r.PostForm) {
		if err := h.choices(translate, form); err != nil {
			h.logger.Errorf("failed to read the choices of the transfer form: %v", err)
			http.Error(w, "Internal error", http.StatusInternalServerError)

			return
		}

		h.render(w, r, form, http.StatusOK)

		return
	}

	values, ok := h.validate(translate, form)

	var (
		trans  *model.Transfer
		result = "added"
		err    error
	)

	if ok {
		if server {
			trans, err = h.preregister(translate, form, &values)
			result = "preregistered"
		} else {
			trans, err = h.add(translate, form, &values)
		}
	}

	switch {
	case ok && err == nil && trans != nil:
		listSpec.RedirectList(w, r, ret(r), url.Values{
			liststate.DoneParam: {result}, liststate.NameParam: {strconv.FormatInt(trans.ID, 10)},
		})

		return
	case err != nil && !database.IsValidationError(err) && !database.IsNotFound(err):
		h.logger.Errorf("failed to add a transfer: %v", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)

		return
	case err != nil:
		// A refusal a field carries says it there; the others in the banner.
		if !form.HasErrors {
			form.Refused = err.Error()
		}

		form.HasErrors = true
	}

	if choiceErr := h.choices(translate, form); choiceErr != nil {
		h.logger.Errorf("failed to read the choices of the transfer form: %v", choiceErr)
		http.Error(w, "Internal error", http.StatusInternalServerError)

		return
	}

	h.render(w, r, form, http.StatusUnprocessableEntity)
}

// add plans a client transfer with the client chosen, which must be of the
// protocol of the partner: the refusal goes under the client field,
// before the model says the same in its own words.
func (h *Handlers) add(translate gui.Translator, form *formData, checked *parsed) (*model.Transfer, error) {
	account, err := internal.GetPartnerAccountByID(h.db, checked.account)
	if err != nil {
		form.Account.Error, form.HasErrors = translate("transfers.form.error.choose"), true

		return nil, err //nolint:wrapcheck // turned into the error of the field
	}

	if authErr := h.authorized(translate, form, checked.rule, &model.Transfer{
		RuleID: checked.rule.ID, RemoteAccountID: account.NullableID(),
	}); authErr != nil {
		return nil, authErr
	}

	var partner model.RemoteAgent
	if getErr := h.db.Get(&partner, "id=?", account.RemoteAgentID).Run(); getErr != nil {
		return nil, getErr //nolint:wrapcheck // logged by the caller
	}

	client, err := internal.GetClient(h.db, form.Client.Value)
	if err != nil {
		form.Client.Error, form.HasErrors = translate("transfers.form.error.choose"), true

		return nil, err //nolint:wrapcheck // turned into the error of the field
	}

	if msg := ClientMismatch(translate, client.Protocol, partner.Protocol); msg != "" {
		form.Client.Error, form.HasErrors = msg, true

		return nil, refused("the client %q is not of the protocol of the partner %q", client.Name, partner.Name)
	}

	output := form.Output.Value
	if output == "" {
		output = baseName(form.File.Value)
	}

	//nolint:wrapcheck // the model says why
	return internal.InsertNewTransfer(h.db, form.File.Value, output, checked.rule, account, client, checked.start,
		checked.tries, checked.delay, checked.factor, checked.info)
}

// preregister makes a server transfer available until its due date.
func (h *Handlers) preregister(translate gui.Translator, form *formData, checked *parsed) (*model.Transfer, error) {
	account, err := internal.GetServerAccountByID(h.db, checked.account)
	if err != nil {
		return nil, err //nolint:wrapcheck // turned into a refusal
	}

	if authErr := h.authorized(translate, form, checked.rule, &model.Transfer{
		RuleID: checked.rule.ID, LocalAccountID: account.NullableID(),
	}); authErr != nil {
		return nil, authErr
	}

	//nolint:wrapcheck // the model says why
	return internal.RegisterNewTransfer(h.db, form.File.Value, checked.rule, account, checked.start, checked.info)
}

// authorized refuses, under the field of the account, an account the rule
// does not authorize, as the model would when the transfer is written: the
// page offers the authorized accounts alone, but the server keeps the last
// word.
func (h *Handlers) authorized(translate gui.Translator, form *formData, rule *model.Rule, trans *model.Transfer) error {
	allowed, err := model.IsRuleAuthorized(h.db, trans)
	if err != nil {
		return err //nolint:wrapcheck // logged by the caller
	}

	if !allowed {
		form.Account.Error, form.HasErrors = translate("transfers.form.error.not_allowed", "rule", rule.Name), true

		return refused("the rule %q does not authorize the account", rule.Name)
	}

	return nil
}

// refused is the error of a form the handler refuses before the model does: a
// validation error, which the caller tells from a failure of the product
// (database.IsValidationError). The field refused carries the message for the
// user; the error only says why in the logs.
func refused(format string, args ...any) error {
	return database.NewValidationErrorf(format, args...) //nolint:wrapcheck // the kind of the error is the signal
}

// baseName is the last element of a path, "/" or "\" separated.
func baseName(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}

	return p
}
