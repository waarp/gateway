package certs

import (
	"crypto/x509"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certchain"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certinfo"
	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/modules/as2"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/protoutils"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils"
)

var (
	// ErrNotFound: the certificate is not one the user may replace, or see.
	ErrNotFound = errors.New("no such certificate to replace")
	// ErrForbidden: an object asked for is one the user may not write, or
	// one the page leaves aside.
	ErrForbidden = errors.New("an object asked for cannot be replaced from here")
	// ErrListChanged: the objects that hold the certificate are no longer
	// the ones the page showed.
	ErrListChanged = errors.New("the objects that hold the certificate have changed")
)

// DepositError tells that the text given is not a certificate to go on
// with; it wraps why.
type DepositError struct{ err error }

func (e *DepositError) Error() string { return e.err.Error() }
func (e *DepositError) Unwrap() error { return e.err }

// The error that ends a transaction that must save nothing.
var errUndo = errors.New("nothing to save")

// What becomes of an object that holds the certificate to replace.
const (
	// LineReplaced: the object may take the new certificate.
	LineReplaced = "replaced"
	// LineInPlace: the object already holds the new certificate.
	LineInPlace = "in_place"
	// LineAside: the object reads its certificates when it starts and uses
	// the first one; the page does not replace it.
	LineAside = "aside"
	// LineNoRight: the user may not write the object.
	LineNoRight = "no_right"
)

// maxNameLength is the size of the name of an authentication method.
const maxNameLength = 100

// Request asks to replace a certificate, on the objects selected, by the one
// given. Without Save, nothing is kept: the answer tells what would happen.
type Request struct {
	Role  string
	Print string // the fingerprint of the certificate, as its address writes it

	Deposit string // the new certificate and its intermediates, in PEM
	Key     string // its private key, when it is not the one recorded

	All      bool    // every object that may take it, as the page first offers
	Selected []int64 // else the methods asked for
	Shown    []int64 // the methods the page showed, checked at the saving
	Keep     bool    // keep the old certificate beside the new one
	Save     bool

	Perms model.PermsMask
	Now   time.Time
}

// Line is an object that holds the certificate to replace, and what the
// request does of it.
type Line struct {
	Use      Use
	State    string
	Selected bool
	// NewName names the method that records the new certificate when the old
	// one is kept.
	NewName string
	// Standing is the standing of the new certificate on the object once
	// saved, as the sheet will tell it; unknown where the sheet tells none.
	Standing protoutils.Standing
	// Gap: the current certificate ends before the new one starts.
	Gap bool
	// Refusal is why the product refuses the new certificate on the object.
	Refusal string
}

// Outcome is what a request did, or would do.
type Outcome struct {
	Target  Certificate
	New     certinfo.Info // the new certificate
	Chain   string        // the new certificate and its intermediates, encoded again
	Verdict *verdict
	Lines   []Line
	// Keep: the old certificate stays beside the new one; KeepForced: because
	// the new one is not valid yet.
	Keep, KeepForced bool
	// NeedsKey: the new certificate was issued for another key, to be given.
	NeedsKey bool
	Saved    bool
	// Written counts the objects the new certificate is recorded on, and
	// Kept those shown that keep the old certificate alone.
	Written, Kept int

	// deposit is what was given, put in order: what a refusal is explained
	// with.
	deposit *certchain.Chain
}

// refused tells whether the product refused the certificate on an object.
func (o *Outcome) refused() bool {
	return slices.ContainsFunc(o.Lines, func(l Line) bool { return l.Refusal != "" })
}

// WriteRight is the right a user needs to replace the certificate of the
// object.
func (u *Use) WriteRight() model.PermsMask {
	switch u.Kind {
	case KindServer, KindLocalAccount:
		return model.PermServersWrite
	default:
		return model.PermPartnersWrite
	}
}

// ownerCondition restricts the authentication methods to those of the
// object.
func (u *Use) ownerCondition() (condition string, id int64) {
	switch u.Kind {
	case KindServer:
		return "local_agent_id=?", u.ID
	case KindPartner:
		return "remote_agent_id=?", u.ID
	case KindLocalAccount:
		return "local_account_id=?", u.ID
	default:
		return "remote_account_id=?", u.ID
	}
}

// stored is the chain an object records, in the order TLS expects when it
// can be put in it, as recorded otherwise. A trusted certificate counts
// alone.
func (u *Use) stored(role string) []*x509.Certificate {
	// Read one by one: what is recorded is not bound as what a form takes.
	certs := make([]*x509.Certificate, 0, len(u.Chain))

	for i := range u.Chain {
		if cert := auth.CertificateLeaf(u.Chain[i].Public); cert != nil {
			certs = append(certs, cert)
		}
	}

	if len(certs) == 0 {
		return nil
	}

	if len(certs) <= certchain.MaxCertificates {
		if chain, err := certchain.Assemble(certs); err == nil {
			certs = chain.Certs
		}
	}

	if role == RoleTrusted {
		return certs[:1]
	}

	return certs
}

var datedSuffix = regexp.MustCompile(`-\d{4}-\d{2}-\d{2}(-\d+)?$`)

// NewMethodName names the method that records a renewal beside the old one:
// the name of the old one, the date of a former renewal taken off, then the
// end of the new certificate. It fits the column and is not taken.
func NewMethodName(old string, end time.Time, taken func(string) bool) string {
	base := datedSuffix.ReplaceAllString(old, "")
	suffix := "-" + end.UTC().Format(time.DateOnly)

	for count := 1; ; count++ {
		if count > 1 {
			suffix = "-" + end.UTC().Format(time.DateOnly) + "-" + strconv.Itoa(count)
		}

		for utf8.RuneCountInString(base)+len(suffix) > maxNameLength {
			_, size := utf8.DecodeLastRuneInString(base)
			base = base[:len(base)-size]
		}

		if name := base + suffix; !taken(name) {
			return name
		}
	}
}

// replacement is a request being answered, in its transaction.
type replacement struct {
	db   *database.Session
	req  *Request
	out  *Outcome
	next []*x509.Certificate // the new certificate, with what its role records of its chain
	pem  string              // the same, as recorded
}

// Replace answers a request. The certificate is found as its sheet finds it:
// one the user may not see does not exist. Everything is saved, or nothing:
// when the product refuses the certificate on an object, the object and the
// reason are told and nothing is kept.
func Replace(db *database.DB, req *Request) (*Outcome, error) {
	if req.Role != RolePresented && req.Role != RoleTrusted {
		return nil, ErrNotFound
	}

	chain, err := readDeposit(req.Deposit)
	if err != nil {
		return nil, &DepositError{err: err}
	}

	var out *Outcome

	// What is written is built again at each attempt of the transaction.
	err = db.Transaction(func(ses *database.Session) error {
		job := &replacement{db: ses, req: req, next: chain.Certs, pem: chain.PEM()}
		if req.Role == RoleTrusted {
			job.next, job.pem = chain.Certs[:1], chain.LeafPEM()
		}

		job.out = &Outcome{New: certinfo.Of(chain.Leaf()), Chain: job.pem, deposit: chain}
		out = job.out

		if runErr := job.run(db.Config.GatewayName); runErr != nil {
			return runErr
		}

		if !out.Saved {
			return errUndo
		}

		return nil
	})
	if err != nil && !errors.Is(err, errUndo) {
		return nil, fmt.Errorf("failed to replace the certificate: %w", err)
	}

	return out, nil
}

func (r *replacement) run(node string) error {
	all, err := read(r.db, node)
	if err != nil {
		return err
	}

	visible := Visible(all, r.req.Perms)

	found := slices.IndexFunc(visible, func(c Certificate) bool {
		return c.Role == r.req.Role && printOf(&c.Info) == r.req.Print
	})
	if found < 0 {
		return ErrNotFound
	}

	out := r.out
	out.Target = visible[found]

	reference := r.reference()
	if reference == nil {
		return ErrNotFound
	}

	// A certificate not valid yet cannot take the place of the one in force:
	// that one stays until then. One registered ahead is replaced in its
	// method.
	out.Verdict = judge(reference, r.next, r.req.Role, r.req.Now)
	out.KeepForced = r.req.Role == RolePresented && r.req.Now.Before(r.next[0].NotBefore) &&
		utils.ValidAt(reference[0], r.req.Now)
	out.Keep = (r.req.Keep || out.KeepForced) && !out.Verdict.ChainOnly
	out.NeedsKey = r.req.Role == RolePresented && !out.Verdict.SameKey && r.req.Key == ""

	r.lines(all)

	if selErr := r.selection(); selErr != nil {
		return selErr
	}

	if out.Verdict.Blocked() || out.NeedsKey {
		return nil
	}

	written, err := r.writeAll()
	if err != nil {
		return err
	}

	out.Saved = r.req.Save && written > 0 && !out.refused()

	return nil
}

// writeAll records the new certificate on the objects selected, and counts
// them and the objects that keep the old certificate alone.
func (r *replacement) writeAll() (written int, err error) {
	out := r.out

	for i := range out.Lines {
		line := &out.Lines[i]
		if !line.Selected {
			continue
		}

		if wErr := r.write(line); wErr != nil {
			return 0, wErr
		}

		written++
	}

	// An object that already holds the new certificate does not keep the
	// old one alone.
	out.Written, out.Kept = written, len(out.Lines)-written

	for i := range out.Lines {
		if out.Lines[i].State == LineInPlace {
			out.Kept--
		}
	}

	return written, nil
}

// reference is the chain the new certificate is judged against: of the
// chains the objects record with the certificate to replace, the one that
// ends first among those the new one differs from. When every object records
// the chain given, there is nothing to save, and the judgment says so.
func (r *replacement) reference() []*x509.Certificate {
	var reference []*x509.Certificate

	uses := r.out.Target.Uses

	for i := range uses {
		chain := uses[i].stored(r.req.Role)

		switch {
		case chain == nil:
		case reference == nil:
			reference = chain
		case sameChain(reference, r.next) && !sameChain(chain, r.next):
			reference = chain
		case !sameChain(chain, r.next) && endOf(chain).Before(endOf(reference)):
			reference = chain
		}
	}

	return reference
}

func sameChain(a, b []*x509.Certificate) bool {
	return slices.EqualFunc(a, b, (*x509.Certificate).Equal)
}

// lines tells what becomes of each object that holds the certificate.
func (r *replacement) lines(all []Certificate) {
	out := r.out

	// The objects that already hold the new certificate, in the same role.
	var holders []Use

	if at := slices.IndexFunc(all, func(c Certificate) bool {
		return c.Role == r.req.Role && c.Fingerprint == out.New.Fingerprint
	}); at >= 0 && !out.Verdict.ChainOnly {
		holders = all[at].Uses
	}

	out.Lines = make([]Line, len(out.Target.Uses))

	for i := range out.Target.Uses {
		line := &out.Lines[i]
		line.Use = out.Target.Uses[i]
		use := &line.Use

		switch {
		case !r.req.Perms.HasPermission(use.WriteRight()):
			line.State = LineNoRight
		case use.Protocol == as2.AS2 || use.Protocol == as2.AS2TLS:
			line.State = LineAside
		case sameChain(use.stored(r.req.Role), r.next),
			slices.ContainsFunc(holders, func(h Use) bool { return h.Kind == use.Kind && h.ID == use.ID }):
			line.State = LineInPlace
		default:
			line.State = LineReplaced
			line.Selected = r.req.All || slices.Contains(r.req.Selected, use.CredID)
		}

		if line.State != LineReplaced {
			continue
		}

		line.Standing = r.standing(use)
		line.Gap = out.Keep && r.req.Now.Before(startOf(r.next)) && use.Expires.Before(startOf(r.next))
	}
}

// standing is the standing of the new certificate on the object once saved:
// in the place of the old one, or registered after the others.
func (r *replacement) standing(use *Use) protoutils.Standing {
	if use.presented == nil || use.rank >= len(use.presented) {
		return protoutils.StandingUnknown
	}

	after, rank := slices.Clone(use.presented), use.rank

	if r.out.Keep {
		after, rank = append(after, r.next[0]), len(after)
	} else {
		after[rank] = r.next[0]
	}

	return protoutils.Standings(after, r.req.Now, use.side())[rank]
}

// selection checks what the form asks against what the page may offer: the
// methods shown are still the ones that hold the certificate, and each one
// asked for may be replaced.
func (r *replacement) selection() error {
	lines := r.out.Lines
	known := make([]int64, len(lines))

	for i := range lines {
		known[i] = lines[i].Use.CredID
	}

	if r.req.Save {
		shown := slices.Clone(r.req.Shown)
		slices.Sort(shown)

		sorted := slices.Clone(known)
		slices.Sort(sorted)

		if !slices.Equal(slices.Compact(shown), sorted) {
			return ErrListChanged
		}
	}

	if r.req.All {
		return nil
	}

	for _, id := range r.req.Selected {
		at := slices.Index(known, id)
		if at < 0 {
			return ErrListChanged
		}

		if state := lines[at].State; state == LineNoRight || state == LineAside {
			return ErrForbidden
		}
	}

	return nil
}

// write records the new certificate on an object: in the method of the old
// one, or in a new method beside it. The key that goes with it is the one
// given, else the one the object itself records. A refusal of the product is
// told on the line; anything else ends the transaction.
func (r *replacement) write(line *Line) error {
	var cred model.Credential

	err := r.db.Get(&cred, "id=?", line.Use.CredID).Run()

	switch {
	case database.IsNotFound(err):
		return ErrListChanged
	case database.IsValidationError(err):
		line.Refusal = err.Error()

		return nil
	case err != nil:
		return fmt.Errorf("failed to read the method to replace: %w", err)
	}

	// Read as the inventory reads it.
	if leaf := auth.CertificateLeaf(cred.Value); leaf == nil ||
		certinfo.Of(leaf).Fingerprint != r.out.Target.Fingerprint {
		return ErrListChanged
	}

	key := ""

	if r.req.Role == RolePresented {
		if key = r.req.Key; key == "" {
			key = cred.Value2
		}
	}

	if r.out.Keep {
		line.NewName, err = r.newName(&line.Use)
		if err != nil {
			return err
		}

		beside := model.Credential{
			LocalAgentID: cred.LocalAgentID, RemoteAgentID: cred.RemoteAgentID,
			LocalAccountID: cred.LocalAccountID, RemoteAccountID: cred.RemoteAccountID,
			Name: line.NewName, Type: cred.Type, Value: r.pem, Value2: key,
		}
		err = r.db.Insert(&beside).Run()
	} else {
		cred.Value, cred.Value2 = r.pem, key
		err = r.db.Update(&cred).Run()
	}

	switch {
	case database.IsValidationError(err):
		line.Refusal = err.Error()
	case err != nil:
		return fmt.Errorf("failed to record the new certificate: %w", err)
	}

	return nil
}

// newName names the method of the new certificate among those of the
// object.
func (r *replacement) newName(use *Use) (string, error) {
	var methods database.Slice[*certRow]

	condition, id := use.ownerCondition()
	if err := r.db.Select(&methods).Where(condition, id).Run(); err != nil {
		return "", fmt.Errorf("failed to read the names of the methods: %w", err)
	}

	taken := func(name string) bool {
		return slices.ContainsFunc(methods, func(m *certRow) bool { return m.Name == name })
	}

	return NewMethodName(use.CredName, r.next[0].NotAfter, taken), nil
}
