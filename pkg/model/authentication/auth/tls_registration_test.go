package auth_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/modeltest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/compatibility"
)

const (
	regProtocol = "registration-proto"
	regDay      = 24 * time.Hour
)

// regSigner is a certificate that signs others, with its key.
type regSigner struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  string
}

// regCert makes a certificate valid between the two dates: an authority when
// isCA, a certificate for localhost otherwise; self-signed without a parent.
func regCert(t *testing.T, parent *regSigner, isCA bool, from, to time.Time) *regSigner {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	require.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "localhost", SerialNumber: serial.String()},
		NotBefore:    from,
		NotAfter:     to,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}

	if isCA {
		template.IsCA = true
		template.BasicConstraintsValid = true
		template.KeyUsage = x509.KeyUsageCertSign
	} else {
		template.DNSNames = []string{"localhost"}
	}

	issuer, issuerKey := template, key
	if parent != nil {
		issuer, issuerKey = parent.cert, parent.key
	}

	der, err := x509.CreateCertificate(rand.Reader, template, issuer, &key.PublicKey, issuerKey)
	require.NoError(t, err)

	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)

	return &regSigner{
		cert: cert, key: key,
		pem: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
	}
}

func (s *regSigner) keyPEM(t *testing.T) string {
	t.Helper()

	der, err := x509.MarshalPKCS8PrivateKey(s.key)
	require.NoError(t, err)

	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// regServer is a server and what registers its certificates.
type regServer struct {
	db    *database.DB
	agent *model.LocalAgent
}

// The protocols are a table of the whole program: the tests, which run in
// parallel, register theirs once.
//
//nolint:gochecknoglobals // a sync.Once is a global by nature
var regProtocolOnce sync.Once

func newRegServer(t *testing.T) *regServer {
	t.Helper()
	regProtocolOnce.Do(func() { modeltest.AddDummyProtoConfig(regProtocol) })

	db := dbtest.TestDatabase(t)
	agent := &model.LocalAgent{Name: "server", Protocol: regProtocol, Address: types.Addr("localhost", 1234)}
	require.NoError(t, db.Insert(agent).Run())

	return &regServer{db: db, agent: agent}
}

// credential is a certificate of the server, with the chain that follows it.
func (s *regServer) credential(t *testing.T, name string, leaf *regSigner, chain ...*regSigner) *model.Credential {
	t.Helper()

	value := leaf.pem
	for _, link := range chain {
		value += link.pem
	}

	return &model.Credential{
		LocalAgentID: s.agent.NullableID(), Name: name, Type: auth.TLSCertificate,
		Value: value, Value2: leaf.keyPEM(t),
	}
}

func (s *regServer) trust(t *testing.T, root *regSigner) {
	t.Helper()

	require.NoError(t, s.db.Insert(&model.Authority{
		Name: "root", Type: auth.AuthorityTLS, PublicIdentity: root.pem,
	}).Run())
}

// expire gives a stored certificate dates that have passed, as time does:
// the registration refuses them.
func (s *regServer) expire(t *testing.T, name string) {
	t.Helper()

	expired := s.selfSigned(t, name, -30*regDay, -regDay)
	require.NoError(t, s.db.Exec("UPDATE credentials SET value=? WHERE name=?", expired.Value, name))
}

// selfSigned is a certificate of the server signed by itself, valid between
// the two delays from now.
func (s *regServer) selfSigned(t *testing.T, name string, from, to time.Duration) *model.Credential {
	t.Helper()

	now := time.Now()

	return s.credential(t, name, regCert(t, nil, false, now.Add(from), now.Add(to)))
}

// A certificate that has expired is refused, alone and beside a valid one.
func TestRegistrationRefusesAnExpiredCertificate(t *testing.T) {
	t.Parallel()

	server := newRegServer(t)
	require.Error(t, server.db.Insert(server.selfSigned(t, "expired", -30*regDay, -regDay)).Run())

	require.NoError(t, server.db.Insert(server.selfSigned(t, "current", -regDay, 5*regDay)).Run())
	require.Error(t, server.db.Insert(server.selfSigned(t, "expired", -30*regDay, -regDay)).Run())
}

// A certificate whose validity starts later is refused on an object that
// holds no certificate, and when it replaces in place the only valid one.
func TestRegistrationRefusesACertificateNotValidYetWithoutAValidOne(t *testing.T) {
	t.Parallel()

	server := newRegServer(t)
	require.Error(t, server.db.Insert(server.selfSigned(t, "next", 10*regDay, 400*regDay)).Run())

	current := server.selfSigned(t, "current", -regDay, 5*regDay)
	require.NoError(t, server.db.Insert(current).Run())

	next := server.selfSigned(t, "next", 10*regDay, 400*regDay)
	current.Value, current.Value2 = next.Value, next.Value2
	require.Error(t, server.db.Update(current).Run())
}

// A chain is refused when one of its certificates is not valid while the
// certificate it ends with is.
func TestRegistrationRefusesAChainThatDoesNotHold(t *testing.T) {
	t.Parallel()

	now := time.Now()
	server := newRegServer(t)
	root := regCert(t, nil, true, now.Add(-400*regDay), now.Add(4000*regDay))
	server.trust(t, root)
	require.NoError(t, server.db.Insert(server.selfSigned(t, "current", -regDay, 5*regDay)).Run())

	insert := func(name string, leaf, intermediate *regSigner) error {
		return server.db.Insert(server.credential(t, name, leaf, intermediate)).Run()
	}

	expired := regCert(t, root, true, now.Add(-400*regDay), now.Add(-regDay))
	require.Error(t, insert("valid-leaf", regCert(t, expired, false, now.Add(-30*regDay), now.Add(300*regDay)), expired),
		"a valid certificate whose intermediate has expired")

	short := regCert(t, root, true, now.Add(-400*regDay), now.Add(5*regDay))
	require.Error(t, insert("late-leaf", regCert(t, short, false, now.Add(10*regDay), now.Add(300*regDay)), short),
		"an intermediate that expires before the certificate starts")
}

// A certificate whose validity starts later is registered beside a valid one,
// a gap between the two being accepted, and refused with its reason on an
// object that holds none.
func TestRegisterACertificateNotValidYet(t *testing.T) {
	t.Parallel()

	server := newRegServer(t)
	require.ErrorIs(t, server.db.Insert(server.selfSigned(t, "next", 10*regDay, 400*regDay)).Run(),
		auth.ErrCertNotValidYet)

	// The valid one is registered as a file gives it, a blank line after it.
	current := server.selfSigned(t, "current", -regDay, 5*regDay)
	current.Value += "\n"
	require.NoError(t, server.db.Insert(current).Run())
	require.NoError(t, server.db.Insert(server.selfSigned(t, "next", 10*regDay, 400*regDay)).Run())

	// In place of the only valid one, it stays refused, with the same reason.
	other := server.selfSigned(t, "other", 10*regDay, 400*regDay)
	current.Value, current.Value2 = other.Value, other.Value2
	require.ErrorIs(t, server.db.Update(current).Run(), auth.ErrCertNotValidYet)
}

// The certificate that allows one not valid yet is valid today: neither an
// expired one nor another one that is not valid yet does.
func TestRegisterACertificateNotValidYetBesideOnesThatAreNotValid(t *testing.T) {
	t.Parallel()

	server := newRegServer(t)
	require.NoError(t, server.db.Insert(server.selfSigned(t, "current", -regDay, 5*regDay)).Run())
	require.NoError(t, server.db.Insert(server.selfSigned(t, "next", 10*regDay, 400*regDay)).Run())

	// The current one has expired: the registration refuses such dates.
	expired := server.selfSigned(t, "expired", -30*regDay, -regDay)
	require.NoError(t, server.db.Exec("UPDATE credentials SET value=? WHERE name=?", expired.Value, "current"))

	require.ErrorIs(t, server.db.Insert(server.selfSigned(t, "later", 20*regDay, 400*regDay)).Run(),
		auth.ErrCertNotValidYet)
}

// A remote account prepares the renewal of its certificate the same way.
func TestRegisterACertificateNotValidYetOnARemoteAccount(t *testing.T) {
	t.Parallel()

	server := newRegServer(t)
	partner := &model.RemoteAgent{Name: "partner", Protocol: regProtocol, Address: types.Addr("localhost", 1234)}
	require.NoError(t, server.db.Insert(partner).Run())

	account := &model.RemoteAccount{RemoteAgentID: partner.ID, Login: "login"}
	require.NoError(t, server.db.Insert(account).Run())

	held := func(name string, from, to time.Duration) *model.Credential {
		cred := server.selfSigned(t, name, from, to)
		cred.LocalAgentID, cred.RemoteAccountID = account.NullableID(), account.NullableID()
		cred.LocalAgentID.Valid = false

		return cred
	}

	require.ErrorIs(t, server.db.Insert(held("next", 10*regDay, 400*regDay)).Run(), auth.ErrCertNotValidYet)
	current := held("current", -regDay, 5*regDay)
	require.NoError(t, server.db.Insert(current).Run())
	require.NoError(t, server.db.Insert(held("next", 10*regDay, 400*regDay)).Run())

	// Its last certificate in force is kept the same way.
	require.ErrorIs(t, server.db.Delete(current).Run(), auth.ErrLastCertInForce)
}

// The chain of a certificate not valid yet is verified at the date its
// validity starts.
func TestRegisterAChainNotValidYet(t *testing.T) {
	t.Parallel()

	now := time.Now()
	server := newRegServer(t)
	root := regCert(t, nil, true, now.Add(-400*regDay), now.Add(4000*regDay))
	server.trust(t, root)
	require.NoError(t, server.db.Insert(server.selfSigned(t, "current", -regDay, 5*regDay)).Run())

	coming := regCert(t, root, true, now.Add(5*regDay), now.Add(800*regDay))
	next := regCert(t, coming, false, now.Add(10*regDay), now.Add(300*regDay))
	require.NoError(t, server.db.Insert(server.credential(t, "next", next, coming)).Run(),
		"an intermediate not valid today, valid when the certificate starts")
}

// The registration reads the certificates the owner holds, never their keys:
// a key that no longer deciphers does not stand in the way of the next one.
func TestRegisterACertificateNotValidYetReadsNoKey(t *testing.T) {
	t.Parallel()

	server := newRegServer(t)
	require.NoError(t, server.db.Insert(server.selfSigned(t, "current", -regDay, 5*regDay)).Run())
	require.NoError(t, server.db.Exec("UPDATE credentials SET value2=? WHERE name=?", "$AES$undecipherable", "current"))

	require.NoError(t, server.db.Insert(server.selfSigned(t, "next", 10*regDay, 400*regDay)).Run())
}

// The valid certificate that allows one not valid yet is one of its owner:
// the one of another object does not.
func TestRegisterACertificateNotValidYetLooksAtItsOwnerOnly(t *testing.T) {
	t.Parallel()

	server := newRegServer(t)
	require.NoError(t, server.db.Insert(server.selfSigned(t, "current", -regDay, 5*regDay)).Run())

	agent := &model.LocalAgent{Name: "other", Protocol: regProtocol, Address: types.Addr("localhost", 1235)}
	require.NoError(t, server.db.Insert(agent).Run())

	other := &regServer{db: server.db, agent: agent}
	require.ErrorIs(t, other.db.Insert(other.selfSigned(t, "next", 10*regDay, 400*regDay)).Run(),
		auth.ErrCertNotValidYet)
}

// The rule judges a certificate when it is registered or replaced. One that
// is written again as it stands, to be renamed or to have its key enciphered
// anew, is not refused for the valid one its owner no longer holds.
func TestWriteAgainACertificateNotValidYet(t *testing.T) {
	t.Parallel()

	server := newRegServer(t)
	current := server.selfSigned(t, "current", -regDay, 5*regDay)
	next := server.selfSigned(t, "next", 10*regDay, 400*regDay)
	require.NoError(t, server.db.Insert(current).Run())
	require.NoError(t, server.db.Insert(next).Run())
	server.expire(t, "current")

	next.Name = "renamed"
	require.NoError(t, server.db.Update(next).Run())

	// Another certificate in its place is a registration: the rule applies.
	other := server.selfSigned(t, "other", 20*regDay, 400*regDay)
	next.Value, next.Value2 = other.Value, other.Value2
	require.ErrorIs(t, server.db.Update(next).Run(), auth.ErrCertNotValidYet)
}

// Written again as it stands is said of a certificate itself: a copy of one
// not valid yet is a registration, which the rule judges.
func TestRegisterACopyOfACertificateNotValidYet(t *testing.T) {
	t.Parallel()

	server := newRegServer(t)
	current := server.selfSigned(t, "current", -regDay, 5*regDay)
	next := server.selfSigned(t, "next", 10*regDay, 400*regDay)
	require.NoError(t, server.db.Insert(current).Run())
	require.NoError(t, server.db.Insert(next).Run())
	server.expire(t, "current")

	copied := &model.Credential{
		LocalAgentID: server.agent.NullableID(), Name: "copy", Type: auth.TLSCertificate,
		Value: next.Value, Value2: next.Value2,
	}
	require.ErrorIs(t, server.db.Insert(copied).Run(), auth.ErrCertNotValidYet)
}

// A certificate that expires stays registered until it is removed. Written
// again as it stands, it is not judged again: neither its dates nor its chain
// stand in the way of a new name or of a key enciphered anew. Its key still
// has to be its own.
func TestWriteAgainACertificateThatHasExpired(t *testing.T) {
	t.Parallel()

	server := newRegServer(t)
	current := server.selfSigned(t, "current", -regDay, 5*regDay)
	require.NoError(t, server.db.Insert(current).Run())

	expired := server.selfSigned(t, "expired", -30*regDay, -regDay)
	require.NoError(t, server.db.Exec("UPDATE credentials SET value=? WHERE name=?", expired.Value, "current"))

	current.Name, current.Value, current.Value2 = "renamed", expired.Value, expired.Value2
	require.NoError(t, server.db.Update(current).Run())

	other := server.selfSigned(t, "other", -regDay, 5*regDay)
	current.Value2 = other.Value2
	require.Error(t, server.db.Update(current).Run(), "the key of another certificate")

	// Another expired certificate in its place is a registration: refused.
	again := server.selfSigned(t, "again", -20*regDay, -regDay)
	current.Value, current.Value2 = again.Value, again.Value2
	require.Error(t, server.db.Update(current).Run())
}

// Written again as it stands is said of one line, of one owner and of one
// text: on another owner, or with a blank line more, a certificate that has
// expired is a registration, and refused.
func TestWriteAnExpiredCertificateElsewhereOrOtherwise(t *testing.T) {
	t.Parallel()

	server := newRegServer(t)
	current := server.selfSigned(t, "current", -regDay, 5*regDay)
	require.NoError(t, server.db.Insert(current).Run())

	expired := server.selfSigned(t, "expired", -30*regDay, -regDay)
	require.NoError(t, server.db.Exec("UPDATE credentials SET value=? WHERE name=?", expired.Value, "current"))

	current.Value, current.Value2 = expired.Value+"\n", expired.Value2
	require.Error(t, server.db.Update(current).Run(), "a blank line more")

	agent := &model.LocalAgent{Name: "other", Protocol: regProtocol, Address: types.Addr("localhost", 1235)}
	require.NoError(t, server.db.Insert(agent).Run())

	current.Value, current.LocalAgentID = expired.Value, agent.NullableID()
	require.Error(t, server.db.Update(current).Run(), "another owner")
}

// The chain of a certificate written again as it stands is not judged again
// either: the authority that signed it may have been removed since.
func TestWriteAgainACertificateWhoseAuthorityIsGone(t *testing.T) {
	t.Parallel()

	now := time.Now()
	server := newRegServer(t)
	root := regCert(t, nil, true, now.Add(-400*regDay), now.Add(4000*regDay))
	server.trust(t, root)

	signed := server.credential(t, "signed", regCert(t, root, false, now.Add(-regDay), now.Add(300*regDay)))
	require.NoError(t, server.db.Insert(signed).Run())
	require.NoError(t, server.db.DeleteAll(&model.Authority{}).Where("name=?", "root").Run())

	signed.Name = "renamed"
	require.NoError(t, server.db.Update(signed).Run())

	copied := server.credential(t, "copy", regCert(t, root, false, now.Add(-regDay), now.Add(300*regDay)))
	require.Error(t, server.db.Insert(copied).Run(), "a registration is judged")
}

// The last certificate in force of an owner is not removed while a
// certificate not valid yet stays: the owner would present, until its
// validity starts, a certificate no peer accepts. The refusal gives that date.
func TestRemoveTheLastCertificateInForce(t *testing.T) {
	t.Parallel()

	server := newRegServer(t)
	current := server.selfSigned(t, "current", -regDay, 5*regDay)
	other := server.selfSigned(t, "other", -regDay, 6*regDay)
	next := server.selfSigned(t, "next", 10*regDay, 400*regDay)

	require.NoError(t, server.db.Insert(current).Run())
	require.NoError(t, server.db.Insert(other).Run())
	require.NoError(t, server.db.Insert(next).Run())

	require.NoError(t, server.db.Delete(other).Run(), "another one in force stays")

	// The date given is the nearest one, to the minute, whatever the order.
	later := server.selfSigned(t, "later", 20*regDay, 400*regDay)
	require.NoError(t, server.db.Insert(later).Run())

	err := server.db.Delete(current).Run()
	require.ErrorIs(t, err, auth.ErrLastCertInForce)
	require.True(t, database.IsValidationError(err), "a refusal, not a failure")

	var refusal *auth.LastCertInForceError
	require.ErrorAs(t, err, &refusal)
	require.WithinDuration(t, time.Now().Add(10*regDay), refusal.NextValidFrom, time.Minute)
	require.ErrorContains(t, err, refusal.NextValidFrom.UTC().Format("2006-01-02 15:04 UTC"))

	require.NoError(t, server.db.Delete(later).Run())

	require.NoError(t, server.db.Delete(next).Run())
	require.NoError(t, server.db.Delete(current).Run(), "no certificate is left waiting")
}

// What is not in force is removed freely, and a certificate that has expired
// is not one an owner waits for: its last one in force goes beside it.
func TestRemoveACertificateBesideOnesNotInForce(t *testing.T) {
	t.Parallel()

	server := newRegServer(t)
	current := server.selfSigned(t, "current", -regDay, 5*regDay)
	old := server.selfSigned(t, "old", -regDay, 5*regDay)
	next := server.selfSigned(t, "next", 10*regDay, 400*regDay)

	require.NoError(t, server.db.Insert(current).Run())
	require.NoError(t, server.db.Insert(old).Run())
	server.expire(t, "old")
	require.NoError(t, server.db.Delete(current).Run(), "an expired one stays: nothing is waited for")

	require.NoError(t, server.db.Insert(current).Run())
	require.NoError(t, server.db.Insert(next).Run())
	server.expire(t, "current")
	require.NoError(t, server.db.Delete(old).Run(), "an expired one, none being in force")
	require.NoError(t, server.db.Delete(current).Run())
}

// A value of a type its owner no longer knows could not be registered today:
// it is removed freely.
func TestRemoveACredentialOfAnUnknownType(t *testing.T) {
	t.Parallel()

	server := newRegServer(t)
	current := server.selfSigned(t, "current", -regDay, 5*regDay)
	require.NoError(t, server.db.Insert(current).Run())
	require.NoError(t, server.db.Exec("UPDATE credentials SET type=? WHERE name=?", "retired_type", "current"))

	current.Type = "retired_type"
	require.NoError(t, server.db.Delete(current).Run())
}

// Only a TLS certificate, presented or trusted, is judged on its dates: the
// historic R66 certificate, expired long ago, is a value of another type that
// its own handler accepts as it is.
func TestCertificateHasExpiredJudgesTLSCertificatesOnly(t *testing.T) {
	t.Parallel()

	now := time.Now()
	historic := compatibility.LegacyR66CertPEM

	require.True(t, auth.CertificateHasExpired(auth.TLSCertificate, historic, now))
	require.True(t, auth.CertificateHasExpired(auth.TLSTrustedCertificate, historic, now))
	require.False(t, auth.CertificateHasExpired("r66_legacy_certificate", historic, now))
	require.False(t, auth.CertificateHasExpired(auth.TLSCertificate, "not a certificate", now))
}
