package certs

import (
	"errors"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"code.waarp.fr/lib/gui"
	"github.com/gorilla/mux"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/common"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certchain"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/liststate"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/means"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/protoutils"
)

const (
	replacePath = "/replace"

	// The bound of what the page reads: a certificate, its
	// intermediates and a private key hold in a few kilobytes. The form is
	// read in memory: the key given never goes to a temporary file.
	maxDeposit = 1 << 20

	fieldCertFile = "cert_file"
	fieldCertPem  = "cert_pem"
	fieldChain    = "chain"
	fieldUse      = "use"
	fieldShown    = "shown"
	fieldKeep     = "keep"
	fieldKeyFile  = "key_file"
	fieldKeyPem   = "key_pem"
	fieldStep     = "step"
	stepCheck     = "check"

	replacedParam = "replaced"
	besideParam   = "beside"
	keptParam     = "kept"

	replaceKeyPrefix = "certs.replace."
	maxSubjectShown  = 80
)

type checkView struct {
	Status gui.Status
	Text   string
}

type replaceLine struct {
	holder

	ID      string // the method, as the form names it
	Offered bool   // the object may be chosen
	Checked bool
	Text    string
	Gap     string
	NewName string
	Refusal string
}

type replaceData struct {
	Title     string
	Subject   string
	Action    string
	CancelURL string

	Banner       *gui.BannerProps
	DepositError string

	// Read: the certificate given was read; the page shows what it found.
	Read       bool
	Chain      string
	NewSubject string
	NewPeriod  string
	Checks     []checkView
	Lines      []replaceLine
	Trusted    bool
	KeepOffer  bool
	Keep       bool
	KeepText   string // why the old certificate stays, when it must
	KeyText    string // the key recorded is kept
	KeyAsked   bool
	KeyError   string
	CanSave    bool
	Blocked    string // why nothing can be saved
}

// replaceable tells whether the user may replace the certificate on one of
// its objects at least: what the sheet and the list offer the page on.
func replaceable(cert *Certificate, perms model.PermsMask) bool {
	return cert.Role != RoleAuthority && slices.ContainsFunc(cert.Uses, func(use Use) bool {
		return perms.HasPermission(use.WriteRight())
	})
}

func replaceURL(cert *Certificate) string { return sheetURL(cert) + replacePath }

func (h *Handlers) replaceData(r *http.Request, cert *Certificate) *replaceData {
	translate := h.shell.Translator(r)
	carried := listSpec.Ret(r)

	return &replaceData{
		Title:     translate(replaceKeyPrefix+"title", "subject", cert.Subject),
		Subject:   cert.Subject,
		Action:    liststate.WithRet(replaceURL(cert), carried),
		CancelURL: liststate.WithRet(sheetURL(cert), carried),
	}
}

func (h *Handlers) renderReplace(w http.ResponseWriter, r *http.Request, data *replaceData, status int) {
	translate := h.shell.Translator(r)
	screen := h.sheetScreen(translate, data.Title, data.Subject, listSpec.Ret(r))
	screen.Status = status

	h.shell.Render(w, h.logger, r, screen, replaceView(data))
}

// ReplaceForm serves GET /webui/certificates/{role}/{fingerprint}/replace:
// the page that asks for the new certificate.
func (h *Handlers) ReplaceForm(w http.ResponseWriter, r *http.Request) {
	cert, ok := h.certificate(w, r)
	if !ok {
		return
	}

	if !h.mayReplace(w, r, cert) {
		return
	}

	h.renderReplace(w, r, h.replaceData(r, cert), http.StatusOK)
}

// mayReplace tells whether the page is for this user and this certificate:
// an authority is replaced on its own screen, and who may write none of the
// objects has nothing to do here. False once the answer is written.
func (h *Handlers) mayReplace(w http.ResponseWriter, r *http.Request, cert *Certificate) bool {
	switch {
	case cert.Role == RoleAuthority:
		h.notFound(w, r)

		return false
	case !replaceable(cert, common.GetUser(r).Permissions):
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)

		return false
	default:
		return true
	}
}

// methodIDs reads the methods a field of the form lists.
func methodIDs(values []string) []int64 {
	list := make([]int64, 0, len(values))

	for _, value := range values {
		if id, err := strconv.ParseInt(value, 10, 64); err == nil {
			list = append(list, id)
		}
	}

	return list
}

// readReplace reads the form within its bound. The answer is written when it
// cannot be read.
func (h *Handlers) readReplace(w http.ResponseWriter, r *http.Request) (*Request, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxDeposit)

	var err error
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		// The whole of a body within the bound stays in memory.
		err = r.ParseMultipartForm(2 * maxDeposit) //nolint:mnd // above the bound
	} else {
		err = r.ParseForm()
	}

	var deposit, key string

	if err == nil {
		deposit, err = means.FilesOrText(r, fieldCertFile, fieldCertPem)
	}

	if err == nil {
		key, err = means.FileOrText(r, fieldKeyFile, fieldKeyPem)
	}

	var tooLarge *http.MaxBytesError

	switch {
	case errors.As(err, &tooLarge):
		http.Error(w, http.StatusText(http.StatusRequestEntityTooLarge), http.StatusRequestEntityTooLarge)

		return nil, false
	case err != nil:
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)

		return nil, false
	}

	carriedChain := r.PostFormValue(fieldChain)
	if deposit == "" {
		deposit = carriedChain
	}

	vars := mux.Vars(r)
	shown := r.PostForm[fieldShown]

	return &Request{
		Role: vars[roleVar], Print: vars[printVar],
		Deposit: deposit, Key: key,
		All:      len(shown) == 0,
		Selected: methodIDs(r.PostForm[fieldUse]), Shown: methodIDs(shown),
		Keep: r.PostFormValue(fieldKeep) != "",
		// The first sending reads the certificate; the next one saves, unless
		// the checks are asked for again.
		Save:  carriedChain != "" && len(shown) > 0 && !slices.Contains(r.PostForm[fieldStep], stepCheck),
		Perms: common.GetUser(r).Permissions, Now: h.now(),
	}, true
}

// depositError says, in the words of the page, why the text given is not a
// certificate to go on with. Nothing of the text is repeated but the name of
// a certificate foreign to the chain.
func depositError(translate gui.Translator, err error) (string, bool) {
	var (
		refused   *DepositError
		unrelated *certchain.UnrelatedError
	)

	if !errors.As(err, &refused) {
		return "", false
	}

	switch {
	case errors.Is(err, ErrHoldsPrivateKey):
		return translate(replaceKeyPrefix + "error.private_key"), true
	case errors.Is(err, certchain.ErrTooManyCertificates):
		return translate("auth.form.error.too_many", "max", certchain.MaxCertificates), true
	case errors.Is(err, certchain.ErrNoLeaf):
		return translate("auth.form.error.no_leaf"), true
	case errors.As(err, &unrelated):
		subject := []rune(unrelated.Subject)
		if len(subject) > maxSubjectShown {
			subject = append(subject[:maxSubjectShown], '…')
		}

		return translate("auth.form.error.unrelated", "name", string(subject)), true
	default:
		return translate(replaceKeyPrefix + "error.unreadable"), true
	}
}

// ReplaceSubmit serves POST /webui/certificates/{role}/{fingerprint}/replace:
// the checks of the certificate given, then its saving. Nothing the user
// gives is trusted twice: the certificate is read again, the objects, the
// rights and the key to keep are worked out again at each sending.
func (h *Handlers) ReplaceSubmit(w http.ResponseWriter, r *http.Request) {
	cert, ok := h.certificate(w, r)
	if !ok {
		return
	}

	if !h.mayReplace(w, r, cert) {
		return
	}

	req, ok := h.readReplace(w, r)
	if !ok {
		return
	}

	translate := h.shell.Translator(r)
	data := h.replaceData(r, cert)

	if req.Deposit == "" {
		data.DepositError = translate(replaceKeyPrefix + "error.required")
		h.renderReplace(w, r, data, http.StatusUnprocessableEntity)

		return
	}

	out, err := Replace(h.db, req)
	status := http.StatusOK

	// What the page did not offer is refused; the page then shows where
	// things stand, with of the choice of the user what still holds.
	switch {
	case errors.Is(err, ErrListChanged):
		status = http.StatusConflict
		data.Banner = &gui.BannerProps{Kind: "warn", Title: translate(replaceKeyPrefix + "error.list_changed")}
	case errors.Is(err, ErrForbidden):
		status = http.StatusForbidden
		data.Banner = &gui.BannerProps{Kind: "ko", Title: translate(replaceKeyPrefix + "error.forbidden")}
	}

	if status != http.StatusOK {
		again := *req
		again.Save, again.All, again.Selected, again.Shown = false, true, nil, nil
		out, err = Replace(h.db, &again)

		if err == nil {
			for i := range out.Lines {
				line := &out.Lines[i]
				line.Selected = line.Selected && slices.Contains(req.Selected, line.Use.CredID)
			}
		}
	}

	if text, known := depositError(translate, err); known {
		data.DepositError = text
		h.renderReplace(w, r, data, http.StatusUnprocessableEntity)

		return
	}

	switch {
	case errors.Is(err, ErrNotFound):
		h.notFound(w, r)

		return
	case err != nil:
		h.logger.Errorf("failed to replace a certificate: %v", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)

		return
	}

	if out.Saved {
		done := url.Values{replacedParam: {strconv.Itoa(out.Written)}, keptParam: {strconv.Itoa(out.Kept)}}
		if out.Keep {
			done.Set(besideParam, "1")
		}

		sheet := liststate.WithRet(sheetURL(&Certificate{Info: out.New, Role: req.Role}), listSpec.Ret(r))
		separator := "?"

		if strings.Contains(sheet, "?") {
			separator = "&"
		}

		http.Redirect(w, r, sheet+separator+done.Encode(), http.StatusSeeOther)

		return
	}

	h.fill(translate, data, req, out)

	if req.Save && status == http.StatusOK {
		status = http.StatusUnprocessableEntity
		data.Banner = &gui.BannerProps{
			Kind: "ko", Title: translate(replaceKeyPrefix + "unsaved.title"), Text: unsavedText(translate, out),
		}
	}

	h.renderReplace(w, r, data, status)
}

// checkState is the state of the kit that shows the level of a check.
func checkState(level string) string {
	switch level {
	case levelOK:
		return "ok"
	case levelWarn:
		return "warn"
	case levelBlock:
		return "ko"
	default:
		return "off"
	}
}

// fill writes what the request found into the page.
func (h *Handlers) fill(translate gui.Translator, data *replaceData, req *Request, out *Outcome) {
	date := translate("auth.date")
	next := &out.New

	data.Read = true
	data.Chain = out.Chain
	data.NewSubject = next.Subject
	data.NewPeriod = translate(replaceKeyPrefix+"period",
		"from", next.NotBefore.UTC().Format(date), "to", next.NotAfter.UTC().Format(date))
	data.Trusted = req.Role == RoleTrusted
	data.Keep = out.Keep
	data.KeepOffer = !out.KeepForced && !out.Verdict.ChainOnly

	if out.KeepForced {
		data.KeepText = translate(replaceKeyPrefix+"keep.forced", "date", next.NotBefore.UTC().Format(date))
	}

	// A day begun counts: an end a few hours nearer is one day nearer.
	days := int(math.Ceil(out.Verdict.Gain.Abs().Hours() / 24)) //nolint:mnd // hours in a day
	params := []any{
		"names", strings.Join(out.Verdict.LostNames, ", "), "date", next.NotBefore.UTC().Format(date),
	}

	for _, c := range out.Verdict.Checks {
		key := replaceKeyPrefix + "check." + c.Name + "_" + c.Level
		if c.Name == checkSame && c.Level == levelOK {
			if !out.Verdict.ChainOnly {
				continue
			}

			key = replaceKeyPrefix + "check.chain_only"
		}

		text := translate(key, params...)
		if c.Name == checkExpiry && c.Level == levelWarn {
			text = oneOrMore(translate, days, key+"_one", key)
		}

		data.Checks = append(data.Checks, checkView{
			Status: gui.Status{
				State: checkState(c.Level), Label: translate(replaceKeyPrefix + "level." + c.Level), Strong: true,
			},
			Text: text,
		})
	}

	keyRefusal := fillLines(translate, data, out)

	if req.Role != RolePresented {
		return
	}

	switch {
	case out.Verdict.SameKey && req.Key == "" && keyRefusal == "":
		data.KeyText = translate(replaceKeyPrefix + "key.same")
	default:
		data.KeyAsked = true
		data.KeyError = keyRefusal

		if out.NeedsKey && req.Save {
			data.KeyError = translate(replaceKeyPrefix + "key.required")
		}
	}
}

// fillLines writes the objects into the page, and why nothing can be saved
// when it is so. A refusal of the product is told in the words of the page;
// one that bears on the key is returned, to be told once, on its field.
func fillLines(translate gui.Translator, data *replaceData, out *Outcome) (keyRefusal string) {
	for i := range out.Lines {
		view := lineView(translate, &out.Lines[i], out)

		if refusal := out.Lines[i].Refusal; refusal != "" {
			if text, onKey := means.ExplainRefusal(translate, out.deposit, refusal); onKey {
				keyRefusal = text
			} else {
				view.Refusal = text
			}
		}

		data.Lines = append(data.Lines, view)
	}

	offered := slices.ContainsFunc(out.Lines, func(l Line) bool { return l.State == LineReplaced })
	data.CanSave = offered && !out.Verdict.Blocked()

	switch {
	case out.Verdict.Blocked():
		data.Blocked = translate(replaceKeyPrefix + "blocked.check")
	case !offered:
		data.Blocked = translate(replaceKeyPrefix + "blocked.none")
	}

	return keyRefusal
}

// unsavedText says why a saving asked for saved nothing.
func unsavedText(translate gui.Translator, out *Outcome) string {
	selected := slices.ContainsFunc(out.Lines, func(l Line) bool { return l.Selected })

	switch {
	case out.Verdict.Blocked():
		return translate(replaceKeyPrefix + "blocked.check")
	case out.NeedsKey:
		return translate(replaceKeyPrefix + "key.required")
	case !selected:
		return translate(replaceKeyPrefix + "unsaved.none")
	default:
		return translate(replaceKeyPrefix + "unsaved.refused")
	}
}

func lineView(translate gui.Translator, line *Line, out *Outcome) replaceLine {
	date := translate("auth.date")
	use := &line.Use
	view := replaceLine{
		holder: holderOf(translate, use), ID: strconv.FormatInt(use.CredID, 10),
		Offered: line.State == LineReplaced, Checked: line.Selected,
		Text: translate(replaceKeyPrefix + "line." + line.State),
	}

	if line.State != LineReplaced {
		return view
	}

	switch line.Standing {
	case protoutils.StandingPresented:
		view.Text = translate(replaceKeyPrefix + "line.presented")
	case protoutils.StandingUpcoming:
		view.Text = translate(replaceKeyPrefix+"line.upcoming", "date", out.New.NotBefore.UTC().Format(date))
	case protoutils.StandingAlternate, protoutils.StandingReplaced:
		view.Text = translate(replaceKeyPrefix + "line.beside")
	case protoutils.StandingPresentedForLack, protoutils.StandingExpired, protoutils.StandingUnknown:
	}

	if line.Gap {
		view.Gap = translate(replaceKeyPrefix+"line.gap",
			"end", use.Expires.UTC().Format(date), "start", out.New.NotBefore.UTC().Format(date))
	}

	if out.Keep && line.NewName != "" {
		view.NewName = translate(replaceKeyPrefix+"line.new_name", "name", line.NewName)
	}

	return view
}

// replacedNotice tells, on the sheet of the new certificate, what the
// replacement did.
func replacedNotice(translate gui.Translator, values url.Values) []gui.Notice {
	done, err := strconv.Atoi(values.Get(replacedParam))
	if err != nil || done <= 0 {
		return nil
	}

	key := replaceKeyPrefix + "done"
	if values.Get(besideParam) != "" {
		key = replaceKeyPrefix + "added"
	}

	notice := gui.Notice{Kind: "ok", Title: oneOrMore(translate, done, key+"_one", key)}

	if kept, keptErr := strconv.Atoi(values.Get(keptParam)); keptErr == nil && kept > 0 {
		notice.Text = oneOrMore(translate, kept, replaceKeyPrefix+"kept_one", replaceKeyPrefix+"kept")
	}

	return []gui.Notice{notice}
}
