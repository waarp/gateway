// Package certs reads the TLS certificates of the node for the web
// interface: each certificate once, with the objects that hold it. The
// "Certificates" screen and the certificates cell of the dashboard both read
// through it.
package certs

import (
	"cmp"
	"crypto/x509"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certinfo"
	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/modules/as2"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/modules/r66"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/protoutils"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/compatibility"
)

// The role of a certificate tells who renews it.
const (
	// RolePresented: the gateway presents the certificate and stores its
	// private key.
	RolePresented = "presented"
	// RoleTrusted: the certificate was received from a third party, the
	// gateway accepts it.
	RoleTrusted = "trusted"
	// RoleAuthority: the certificate of a certification authority.
	RoleAuthority = "authority"
)

// The kinds of objects that hold a certificate.
const (
	KindServer        = "server"
	KindPartner       = "partner"
	KindLocalAccount  = "local_account"
	KindRemoteAccount = "remote_account"
	KindAuthority     = "authority"
)

// The state of a certificate at a given moment, from the most urgent: the
// one rule of the pages that judge a certificate.
const (
	StateExpired = certinfo.ExpiryExpired
	StateSoon    = certinfo.ExpirySoon
	StateLater   = certinfo.ExpiryLater
	StateValid   = certinfo.ExpiryValid
)

// Use is an object that holds a certificate. An account is named by its
// login and by its holder, the server or the partner it belongs to. The same
// object may hold a certificate twice, under two names.
type Use struct {
	Kind     string
	ID       int64
	Name     string
	HolderID int64  // the server or the partner of an account
	Holder   string // its name
	Protocol string // empty for an authority
	CredID   int64  // the authentication method that records the certificate; zero for an authority
	CredName string // its name
	// Chain is the certificate, then the intermediates the object records
	// with it: two objects may record the same certificate with two chains.
	Chain []certinfo.Info
	// Expires is the end of that chain: the end of its certificate that ends
	// first, as the sheets judge it; Starts is the start of that certificate,
	// whose lifetime the end is judged on.
	Starts, Expires time.Time

	// presented lists the certificates the object presents, in the order of
	// their registration, and rank is the place of this one among them: what
	// its standing is judged on. Nil for a certificate the object receives,
	// and for an object whose protocol does not follow the order of the TLS
	// layer alone.
	presented []*x509.Certificate
	rank      int
}

// KeyType names the key type of the certificate when the object presents
// certificates of several: it presents one of each, which the standing alone
// does not tell apart. Empty otherwise.
func (u *Use) KeyType() string {
	if u.rank >= len(u.presented) || u.presented[u.rank] == nil {
		return ""
	}

	own := u.presented[u.rank].PublicKeyAlgorithm

	if slices.ContainsFunc(u.presented, func(leaf *x509.Certificate) bool {
		return leaf != nil && leaf.PublicKeyAlgorithm != own
	}) {
		return own.String()
	}

	return ""
}

// followsTLSOrder tells whether the objects of a protocol present their
// certificates in the order of the TLS layer, and nothing else. AS2 signs
// and deciphers with the first certificate registered, whatever the
// connection presents. An R66 object may present the historic certificate
// instead of its own while that one is allowed.
func followsTLSOrder(protocol string) bool {
	switch protocol {
	case as2.AS2, as2.AS2TLS:
		return false
	case r66.R66TLS:
		return !compatibility.IsLegacyR66CertificateAllowed
	default:
		return true
	}
}

// Standing tells what the object does of the certificate at now, among those
// it presents: a server or a remote account may hold several, one of which
// is presented. A certificate received from a third party has none.
func (u *Use) Standing(now time.Time) protoutils.Standing {
	if u.rank >= len(u.presented) {
		return protoutils.StandingUnknown
	}

	return protoutils.Standings(u.presented, now, u.side())[u.rank]
}

// side is the side of the TLS connection the object presents its
// certificates on.
func (u *Use) side() protoutils.Side {
	if u.Kind == KindRemoteAccount {
		return protoutils.ClientSide
	}

	return protoutils.ServerSide
}

// ReadRight is the right a user needs to see the object.
func (u *Use) ReadRight() model.PermsMask {
	switch u.Kind {
	case KindServer, KindLocalAccount:
		return model.PermServersRead
	case KindPartner, KindRemoteAccount:
		return model.PermPartnersRead
	default:
		return model.PermAdminRead
	}
}

// Certificate is a certificate of the node and the objects that hold it.
type Certificate struct {
	certinfo.Info

	Role string
	// Expires is the nearest end of the chains of the objects listed, and
	// Starts the start of the certificate that ends then: a user is told
	// nothing of the chain of an object they may not read.
	Starts, Expires time.Time
	Uses            []Use
}

// nearestEnd is the end of the chain of the uses that ends first, with the
// start of the certificate that carries it.
func nearestEnd(uses []Use) (start, end time.Time) {
	for i := range uses {
		if end.IsZero() || uses[i].Expires.Before(end) {
			start, end = uses[i].Starts, uses[i].Expires
		}
	}

	return start, end
}

// State judges the certificate at now, on the end of its chain, by the
// thresholds in force.
func (c *Certificate) State(now time.Time) string {
	return certinfo.Judge(c.Starts, c.Expires, now)
}

// certRow is what the inventory reads of an authentication method: who holds
// it and its public value. It is not the model on purpose: the model reads
// the holder of each row again and deciphers the private key that goes with a
// certificate, which a screen that shows neither has no use for. The value of
// a certificate is recorded in clear.
type certRow struct {
	ID              int64         `gorm:"column:id"`
	LocalAgentID    sql.NullInt64 `gorm:"column:local_agent_id"`
	RemoteAgentID   sql.NullInt64 `gorm:"column:remote_agent_id"`
	LocalAccountID  sql.NullInt64 `gorm:"column:local_account_id"`
	RemoteAccountID sql.NullInt64 `gorm:"column:remote_account_id"`
	Name            string        `gorm:"column:name"`
	Type            string        `gorm:"column:type"`
	Value           string        `gorm:"column:value"`
}

// presenter is the server or the remote account that presents certificates.
type presenter struct{ server, account int64 }

// presents tells whether the row is a certificate its object presents, and
// which object: a server, or a remote account.
func (c *certRow) presents() (presenter, bool) {
	return presenter{server: c.LocalAgentID.Int64, account: c.RemoteAccountID.Int64},
		c.Type == auth.TLSCertificate && (c.LocalAgentID.Valid || c.RemoteAccountID.Valid)
}

func (*certRow) TableName() string   { return model.TableCredentials }
func (*certRow) Appellation() string { return model.NameCredentials }

// serverRow is what the inventory reads of a server, for the same reason: the
// model deciphers the password some protocols keep in its configuration.
type serverRow struct {
	ID       int64  `gorm:"column:id"`
	Name     string `gorm:"column:name"`
	Protocol string `gorm:"column:protocol"`
}

func (*serverRow) TableName() string   { return model.TableLocAgents }
func (*serverRow) Appellation() string { return model.NameLocalAgent }

// holders names the servers, the partners and the accounts that hold a
// certificate, read once for the whole inventory.
type holders struct {
	servers        map[int64]*serverRow
	partners       map[int64]*model.RemoteAgent
	localAccounts  map[int64]*model.LocalAccount
	remoteAccounts map[int64]*model.RemoteAccount
}

// idSet gathers identifiers, each once, in the order met.
type idSet struct {
	seen map[int64]struct{}
	list []any // as a query takes them
}

func (s *idSet) add(id int64) {
	if s.seen == nil {
		s.seen = map[int64]struct{}{}
	}

	if _, known := s.seen[id]; !known {
		s.seen[id] = struct{}{}
		s.list = append(s.list, id)
	}
}

// ids lists the valid identifiers a column of the credentials holds.
func ids(creds database.Slice[*certRow], column func(*certRow) sql.NullInt64) *idSet {
	set := &idSet{}

	for _, cred := range creds {
		if id := column(cred); id.Valid {
			set.add(id.Int64)
		}
	}

	return set
}

// readHolders reads the objects the credentials belong to, and those only:
// the cost follows the number of certificates, not the size of the node.
func readHolders(db database.ReadAccess, creds database.Slice[*certRow]) (*holders, error) {
	var (
		servers        database.Slice[*serverRow]
		partners       model.RemoteAgents
		localAccounts  model.LocalAccounts
		remoteAccounts model.RemoteAccounts
	)

	found := &holders{
		servers:        map[int64]*serverRow{},
		partners:       map[int64]*model.RemoteAgent{},
		localAccounts:  map[int64]*model.LocalAccount{},
		remoteAccounts: map[int64]*model.RemoteAccount{},
	}

	serverIDs := ids(creds, func(c *certRow) sql.NullInt64 { return c.LocalAgentID })
	partnerIDs := ids(creds, func(c *certRow) sql.NullInt64 { return c.RemoteAgentID })

	if set := ids(creds, func(c *certRow) sql.NullInt64 { return c.LocalAccountID }); len(set.list) > 0 {
		if err := db.Select(&localAccounts).In("id", set.list...).Run(); err != nil {
			return nil, fmt.Errorf("failed to read the local accounts: %w", err)
		}

		for _, account := range localAccounts {
			found.localAccounts[account.ID] = account
			serverIDs.add(account.LocalAgentID)
		}
	}

	if set := ids(creds, func(c *certRow) sql.NullInt64 { return c.RemoteAccountID }); len(set.list) > 0 {
		if err := db.Select(&remoteAccounts).In("id", set.list...).Run(); err != nil {
			return nil, fmt.Errorf("failed to read the remote accounts: %w", err)
		}

		for _, account := range remoteAccounts {
			found.remoteAccounts[account.ID] = account
			partnerIDs.add(account.RemoteAgentID)
		}
	}

	if len(serverIDs.list) > 0 {
		if err := db.Select(&servers).In("id", serverIDs.list...).Run(); err != nil {
			return nil, fmt.Errorf("failed to read the servers: %w", err)
		}

		for _, server := range servers {
			found.servers[server.ID] = server
		}
	}

	if len(partnerIDs.list) > 0 {
		if err := db.Select(&partners).In("id", partnerIDs.list...).Run(); err != nil {
			return nil, fmt.Errorf("failed to read the partners: %w", err)
		}

		for _, partner := range partners {
			found.partners[partner.ID] = partner
		}
	}

	return found, nil
}

// useOf names the object a credential belongs to; false when the object, or
// the holder of an account, is not one of this node.
func (h *holders) useOf(cred *certRow) (Use, bool) {
	use := Use{CredID: cred.ID, CredName: cred.Name}

	switch {
	case cred.LocalAgentID.Valid:
		server, ok := h.servers[cred.LocalAgentID.Int64]
		if !ok {
			return use, false
		}

		use.Kind, use.ID, use.Name, use.Protocol = KindServer, server.ID, server.Name, server.Protocol
	case cred.RemoteAgentID.Valid:
		partner, ok := h.partners[cred.RemoteAgentID.Int64]
		if !ok {
			return use, false
		}

		use.Kind, use.ID, use.Name, use.Protocol = KindPartner, partner.ID, partner.Name, partner.Protocol
	case cred.LocalAccountID.Valid:
		account, ok := h.localAccounts[cred.LocalAccountID.Int64]
		if !ok {
			return use, false
		}

		server, ok := h.servers[account.LocalAgentID]
		if !ok {
			return use, false
		}

		use.Kind, use.ID, use.Name = KindLocalAccount, account.ID, account.Login
		use.HolderID, use.Holder, use.Protocol = server.ID, server.Name, server.Protocol
	case cred.RemoteAccountID.Valid:
		account, ok := h.remoteAccounts[cred.RemoteAccountID.Int64]
		if !ok {
			return use, false
		}

		partner, ok := h.partners[account.RemoteAgentID]
		if !ok {
			return use, false
		}

		use.Kind, use.ID, use.Name = KindRemoteAccount, account.ID, account.Login
		use.HolderID, use.Holder, use.Protocol = partner.ID, partner.Name, partner.Protocol
	default:
		return use, false
	}

	return use, true
}

// inventory gathers the certificates by role and fingerprint: the same
// certificate held by several objects is one entry. The same certificate in
// two roles is two entries: two parties renew it.
type inventory struct {
	byKey map[string]int
	list  []Certificate
}

func (i *inventory) add(role, pemText string, use *Use) {
	chain := certinfo.Chain(pemText)
	if len(chain) == 0 || chain[0].NotAfter.IsZero() {
		return
	}

	key := role + " " + chain[0].Fingerprint

	index, known := i.byKey[key]
	if !known {
		index = len(i.list)
		i.byKey[key] = index
		i.list = append(i.list, Certificate{Info: chain[0], Role: role})
	}

	nearest := certinfo.Nearest(chain)
	use.Chain, use.Starts, use.Expires = chain, nearest.NotBefore, nearest.NotAfter
	i.list[index].Uses = append(i.list[index].Uses, *use)
}

// sorted ends the inventory: the objects of a certificate sorted by kind, then
// by name; the certificates by the nearest end of their chains. Nothing
// depends on the order the entries were read in.
func (i *inventory) sorted() []Certificate {
	for index := range i.list {
		slices.SortFunc(i.list[index].Uses, compareUses)
		i.list[index].Starts, i.list[index].Expires = nearestEnd(i.list[index].Uses)
	}

	slices.SortStableFunc(i.list, func(a, b Certificate) int {
		return cmp.Or(a.Expires.Compare(b.Expires), cmp.Compare(a.Subject, b.Subject),
			cmp.Compare(a.Role, b.Role), cmp.Compare(a.Fingerprint, b.Fingerprint))
	})

	return i.list
}

// ownCertificates restricts the credentials to the TLS certificates held by
// the objects of this node: a database may be shared with other instances,
// whose credentials are not this node's to read.
const ownCertificates = `(type=? OR type=?) AND (
	local_agent_id IN (SELECT id FROM local_agents WHERE owner=?) OR
	remote_agent_id IN (SELECT id FROM remote_agents WHERE owner=?) OR
	local_account_id IN (SELECT id FROM local_accounts WHERE local_agent_id IN
		(SELECT id FROM local_agents WHERE owner=?)) OR
	remote_account_id IN (SELECT id FROM remote_accounts WHERE remote_agent_id IN
		(SELECT id FROM remote_agents WHERE owner=?)))`

// Read reads the TLS certificates of the node: the certificates and the
// trusted certificates of its servers, its partners and their accounts, and
// the TLS authorities. A value that is not a certificate is skipped. The
// chain that ends first comes first; the objects of a certificate are sorted
// by kind, then by name.
func Read(db *database.DB) ([]Certificate, error) {
	return read(db, db.Config.GatewayName)
}

// read reads the certificates of a node, in a transaction as well.
func read(db database.ReadAccess, node string) ([]Certificate, error) {
	var (
		creds       database.Slice[*certRow]
		authorities model.Authorities
	)

	if err := db.Select(&creds).Where(ownCertificates, auth.TLSCertificate, auth.TLSTrustedCertificate,
		node, node, node, node).Run(); err != nil {
		return nil, fmt.Errorf("failed to read the certificates: %w", err)
	}

	if err := db.Select(&authorities).Where("type=?", auth.AuthorityTLS).Run(); err != nil {
		return nil, fmt.Errorf("failed to read the authorities: %w", err)
	}

	named, err := readHolders(db, creds)
	if err != nil {
		return nil, err
	}

	// The order of the registration is the one the standings are judged on.
	slices.SortFunc(creds, func(a, b *certRow) int { return cmp.Compare(a.ID, b.ID) })

	found := inventory{byKey: map[string]int{}}
	presented := map[presenter][]*x509.Certificate{}

	for _, cred := range creds {
		if object, ok := cred.presents(); ok {
			presented[object] = append(presented[object], auth.CertificateLeaf(cred.Value))
		}
	}

	ranks := map[presenter]int{}

	for _, cred := range creds {
		use, ok := named.useOf(cred)
		if !ok {
			continue
		}

		role := RoleTrusted

		if cred.Type == auth.TLSCertificate {
			role = RolePresented
		}

		if object, presents := cred.presents(); presents && followsTLSOrder(use.Protocol) {
			use.presented, use.rank = presented[object], ranks[object]
			ranks[object]++
		}

		found.add(role, cred.Value, &use)
	}

	for _, authority := range authorities {
		found.add(RoleAuthority, authority.PublicIdentity,
			&Use{Kind: KindAuthority, ID: authority.ID, Name: authority.Name})
	}

	return found.sorted(), nil
}

// kinds lists the kinds of holders in the order they are shown: what the
// gateway serves first, then what it reaches.
//
//nolint:gochecknoglobals // reference data of the inventory
var kinds = []string{KindServer, KindLocalAccount, KindPartner, KindRemoteAccount, KindAuthority}

func kindRank(kind string) int { return slices.Index(kinds, kind) }

//nolint:gocritic // by value: the signature slices.SortFunc asks for
func compareUses(a, b Use) int {
	return cmp.Or(
		cmp.Compare(kindRank(a.Kind), kindRank(b.Kind)),
		cmp.Compare(a.Holder, b.Holder),
		cmp.Compare(a.Name, b.Name),
		cmp.Compare(a.CredName, b.CredName),
		cmp.Compare(a.CredID, b.CredID),
	)
}

// Visible keeps what a user may see: the objects they have the right to read,
// and the certificates that still have one. The list given is left as it was.
func Visible(all []Certificate, perms model.PermsMask) []Certificate {
	seen := make([]Certificate, 0, len(all))

	for i := range all {
		cert := all[i]
		cert.Uses = slices.DeleteFunc(slices.Clone(cert.Uses), func(use Use) bool {
			return !perms.HasPermission(use.ReadRight())
		})

		if len(cert.Uses) > 0 {
			cert.Starts, cert.Expires = nearestEnd(cert.Uses)
			seen = append(seen, cert)
		}
	}

	// The ends may have moved: the nearest first again.
	slices.SortStableFunc(seen, func(a, b Certificate) int { return a.Expires.Compare(b.Expires) })

	return seen
}
