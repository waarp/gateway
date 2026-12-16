package means

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"code.waarp.fr/lib/gui"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/common"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certinfo"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/liststate"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/protoform"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/modules/pesit"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/modules/r66/r66auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/modules/sftp"
)

// kv is a row of a key/value list.
type kv = protoform.KV

type detailData struct {
	Title       string
	Name        string
	Owner       string
	Type        string
	Tabs        []Tab
	TabsLabel   string
	BackURL     string
	EditURL     string
	DeleteURL   string
	Expiry      gui.Status
	Rows        []kv
	Public      string // the public part, when there is one
	PublicTitle string
	PublicMeta  string // the fingerprint, short, in the heading of the folded public part
	// Chain is every certificate of a chain, when there are several: the
	// sheet shows them in a table.
	Chain []chainRow
}

// chainRow is a certificate of a chain on the sheet: its role, what it
// says, its validity.
type chainRow struct {
	Role     string
	Subject  string
	Issuer   string
	Validity string
	Expiry   gui.Status
}

// buildDetail describes a means in reading: what identifies it, never the
// secret.
func buildDetail(translate gui.Translator, own *Owner, cred *view, now time.Time) detailData {
	data := detailData{
		Title:     translate("auth.detail.title", "name", cred.Name),
		Name:      cred.Name,
		Owner:     own.Label,
		Type:      TypeLabel(translate, cred.Type),
		TabsLabel: translate(own.Texts.Tabs),
		BackURL:   own.WithRet(own.AuthURL),
		Expiry:    cred.expiry(translate, now),
	}

	if own.Rights.Write {
		data.EditURL = own.Link(own.CredURL(cred.ID, EditSuffix))
	}

	if own.Rights.Delete {
		data.DeleteURL = own.Link(own.CredURL(cred.ID, DeleteSuffix))
	}

	never := translate("auth.detail.never_shown")
	date := translate("auth.date")

	switch {
	case cred.isCert() && cred.Subject != "":
		issuer := kv{Label: translate("auth.detail.issuer"), Value: cred.Issuer, Mono: true}
		if cred.SelfSigned {
			issuer = kv{Label: translate("auth.detail.issuer"), Value: translate("auth.detail.self_signed")}
		}

		data.Rows = []kv{
			{
				Label: translate("auth.detail.subject"), Value: cred.Subject, Mono: true,
				URL: liststate.WithOrigin(cred.sheetURL(), own.Origin),
			},
			issuer,
			{
				Label: translate("auth.detail.validity"),
				Value: translate("auth.detail.validity_text",
					"from", cred.NotBefore.Format(date), "to", cred.NotAfter.Format(date)),
			},
			{Label: translate("auth.detail.fingerprint"), Value: cred.Fingerprint, Mono: true},
		}

		if cred.Type == auth.TLSCertificate {
			data.Rows = append(data.Rows, kv{Label: translate("auth.detail.private_key"), Value: never})
		}

		data.Public, data.PublicTitle = cred.Public, translate("auth.detail.pem")
		data.PublicMeta = shortFingerprint(cred.Fingerprint)

		if len(cred.Chain) > 1 {
			data.Rows = append(data.Rows, kv{
				Label: translate("auth.detail.chain"), Value: translate("auth.content.chain", "n", len(cred.Chain)),
			})
			data.Chain, data.Public = chainRows(translate, cred.Chain, now)
			data.PublicTitle = translate("auth.detail.chain_pem")
		}
	case cred.Type == sftp.AuthSSHPublicKey && cred.KeyType != "":
		data.Rows = []kv{
			{Label: translate("auth.detail.key_type"), Value: cred.KeyType, Mono: true},
			{Label: translate("auth.detail.fingerprint"), Value: cred.Fingerprint, Mono: true},
		}
		data.Public, data.PublicTitle = cred.Public, translate("auth.detail.public_key")
		data.PublicMeta = shortFingerprint(cred.Fingerprint)
	case cred.Type == sftp.AuthSSHPrivateKey && cred.KeyType != "":
		data.Rows = []kv{
			{Label: translate("auth.detail.key_type"), Value: cred.KeyType, Mono: true},
			{Label: translate("auth.detail.fingerprint"), Value: cred.Fingerprint, Mono: true},
			{Label: translate("auth.detail.private_key"), Value: never},
		}
	case cred.Type == pesit.PreConnectionAuth:
		data.Rows = preConnectionRows(translate, cred, never)
	case cred.Type == r66auth.AuthLegacyCertificate:
		data.Rows = []kv{{Label: translate("auth.detail.content"), Value: translate("auth.detail.legacy")}}
	default:
		data.Rows = []kv{{Label: translate("auth.detail.content"), Value: never}}
	}

	return data
}

// chainRows describes every certificate of a chain (the certificate, then
// its intermediates) and writes the chain in full, as it is stored.
func chainRows(translate gui.Translator, chain []certinfo.Info, now time.Time) ([]chainRow, string) {
	date := translate("auth.date")
	rows := make([]chainRow, 0, len(chain))

	var public strings.Builder

	for i := range chain {
		c := &chain[i]
		role := translate("auth.detail.chain_role.intermediate")
		if i == 0 {
			role = translate("auth.detail.chain_role.leaf")
		}

		rows = append(rows, chainRow{
			Role: role, Subject: c.Subject, Issuer: c.Issuer,
			Validity: translate("auth.detail.validity_text", "from", c.NotBefore.Format(date), "to", c.NotAfter.Format(date)),
			Expiry:   c.Expiry(translate, now),
		})
		public.WriteString(c.Public)
	}

	return rows, public.String()
}

// preConnectionRows are the rows of a PeSIT pre-connection: its login, and
// whether it holds a password; neither is required.
func preConnectionRows(translate gui.Translator, cred *view, never string) []kv {
	login := kv{Label: translate("auth.detail.pre_login"), Value: translate("auth.detail.pre_no_login")}
	if cred.Login != "" {
		login = kv{Label: translate("auth.detail.pre_login"), Value: cred.Login, Mono: true}
	}

	password := kv{Label: translate("auth.detail.pre_password"), Value: translate("auth.detail.pre_no_password")}
	if cred.HasPassword {
		password = kv{Label: translate("auth.detail.pre_password"), Value: never}
	}

	return []kv{login, password}
}

// Detail serves GET …/auth/{cid}: a means in reading.
func (p *Pages) Detail(w http.ResponseWriter, r *http.Request, own *Owner) {
	cred, ok := p.credential(w, r, own)
	if !ok {
		return
	}

	v := viewOf(cred)
	data := buildDetail(p.Shell.Translator(r), own, &v, time.Now())

	tabs, ok := p.tabs(w, own)
	if !ok {
		return
	}

	data.Tabs = tabs
	p.Shell.Render(w, p.Logger, r, own.screen(data.Title, cred.Name, 0, nil), detailView(data))
}

// -------------------------------------------------------------- delete ----

type deleteData struct {
	Title     string
	Text      string
	Name      string
	Type      string
	Owner     string
	Summary   string
	Tabs      []Tab
	TabsLabel string
	CancelURL string
	Action    string
	// Blocked says why the means cannot be deleted, when the product refuses.
	Blocked string
}

// deletePage renders the confirmation page, or, with a refusal of the
// product, the same page that says why and offers nothing to confirm.
func (p *Pages) deletePage(w http.ResponseWriter, r *http.Request, own *Owner, cred *model.Credential,
	refusal error, status int,
) {
	translate := p.Shell.Translator(r)
	v := viewOf(cred)

	data := deleteData{
		Title:     translate("auth.delete.title", "name", cred.Name),
		Text:      translate(own.Texts.Delete),
		Name:      cred.Name,
		Type:      TypeLabel(translate, cred.Type),
		Owner:     own.Label,
		Summary:   v.summary(translate),
		TabsLabel: translate(own.Texts.Tabs),
		CancelURL: own.WithRet(own.CredURL(cred.ID, "")),
		Action:    own.WithRet(own.CredURL(cred.ID, DeleteSuffix)),
	}

	tabs, ok := p.tabs(w, own)
	if !ok {
		return
	}

	data.Tabs = tabs

	if refusal != nil {
		data.Blocked = deletionRefusal(translate, refusal)
	}

	p.Shell.Render(w, p.Logger, r, own.screen(data.Title, data.Title, status, nil), deleteView(data))
}

// deletionRefusal says a refusal of the product in the words of the user:
// the last certificate in force, with the time from which the one that
// follows is valid. Any other cause is shown as the product says it.
func deletionRefusal(translate gui.Translator, refusal error) string {
	if last := new(auth.LastCertInForceError); errors.As(refusal, &last) {
		from := last.NextValidFrom.UTC()

		return translate("auth.delete.blocked_last_cert",
			"date", from.Format(translate("auth.date")), "time", from.Format("15:04"))
	}

	return refusal.Error()
}

// DeleteForm serves GET …/auth/{cid}/delete: the confirmation page, which
// says at once a refusal the deletion would meet.
func (p *Pages) DeleteForm(w http.ResponseWriter, r *http.Request, own *Owner) {
	cred, ok := p.credential(w, r, own)
	if !ok {
		return
	}

	refusal := cred.BeforeDelete(p.DB)
	if refusal != nil && !common.Refused(refusal) {
		p.Logger.Errorf("failed to check the deletion of the authentication means %q: %v", cred.Name, refusal)
		http.Error(w, "Internal error", http.StatusInternalServerError)

		return
	}

	p.deletePage(w, r, own, cred, refusal, 0)
}

// Delete serves POST …/auth/{cid}/delete.
func (p *Pages) Delete(w http.ResponseWriter, r *http.Request, own *Owner) {
	cred, ok := p.credential(w, r, own)
	if !ok {
		return
	}

	if err := p.DB.Delete(cred).Run(); err != nil {
		if common.Refused(err) {
			p.deletePage(w, r, own, cred, err, http.StatusUnprocessableEntity)

			return
		}

		p.Logger.Errorf("failed to delete the authentication means %q: %v", cred.Name, err)
		http.Error(w, "Internal error", http.StatusInternalServerError)

		return
	}

	p.redirect(w, r, own, liststate.DoneDeleted, cred.Name, "", "")
}

// shortFingerprint is the start of a fingerprint, for the heading of the
// folded public part: enough to recognise it, the sheet has it in full.
func shortFingerprint(fingerprint string) string {
	const shown = 20
	if len(fingerprint) <= shown {
		return fingerprint
	}

	return fingerprint[:shown] + "…"
}
