package certs_test

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certs"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/protoutils"
)

const sharedName = "mft.exemple.test"

// methods reads the authentication methods of the node, by the name of
// their object, in the order of their registration.
func (f *fixture) methods(t *testing.T) map[string][]*model.Credential {
	t.Helper()

	var all model.Credentials
	require.NoError(t, f.db.Select(&all).OrderBy("id", true).Run())

	found := map[string][]*model.Credential{}

	for _, cred := range all {
		var owner string

		switch {
		case cred.LocalAgentID.Valid:
			var server model.LocalAgent
			require.NoError(t, f.db.Get(&server, "id=?", cred.LocalAgentID.Int64).Run())
			owner = server.Name
		case cred.RemoteAgentID.Valid:
			var partner model.RemoteAgent
			require.NoError(t, f.db.Get(&partner, "id=?", cred.RemoteAgentID.Int64).Run())
			owner = partner.Name
		case cred.RemoteAccountID.Valid:
			var account model.RemoteAccount
			require.NoError(t, f.db.Get(&account, "id=?", cred.RemoteAccountID.Int64).Run())
			owner = account.Login
		}

		found[owner] = append(found[owner], cred)
	}

	return found
}

// sharedKey is the private key recorded with the shared certificate.
func (f *fixture) sharedKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()

	block, _ := pem.Decode([]byte(f.methods(t)["srv-https"][0].Value2))
	require.NotNil(t, block)

	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	require.NoError(t, err)

	private, ok := key.(*ecdsa.PrivateKey)
	require.True(t, ok)

	return private
}

// request asks to replace the shared certificate of the fixture on every
// object, with every right.
func (f *fixture) request(t *testing.T, deposit string, now time.Time) *certs.Request {
	t.Helper()

	list, err := certs.Read(f.db)
	require.NoError(t, err)

	target := find(t, list, sharedName)

	return &certs.Request{
		Role: target.Role, Print: strings.ToLower(strings.ReplaceAll(target.Fingerprint, ":", "")),
		Deposit: deposit, All: true, Perms: model.PermAll, Now: now,
	}
}

func lineOf(t *testing.T, out *certs.Outcome, object string) *certs.Line {
	t.Helper()

	for i := range out.Lines {
		if out.Lines[i].Use.Name == object {
			return &out.Lines[i]
		}
	}

	require.Failf(t, "line not found", "object %q", object)

	return nil
}

func shown(out *certs.Outcome) []int64 {
	ids := make([]int64, 0, len(out.Lines))
	for i := range out.Lines {
		ids = append(ids, out.Lines[i].Use.CredID)
	}

	return ids
}

func TestReplaceWithACertificateOfTheSameKey(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	key := fix.sharedKey(t)
	before := fix.methods(t)
	renewal, _ := signedBy(t, key, sharedName, now.Add(-time.Hour), now.Add(300*day))

	// The preview judges every object with the product, and saves nothing.
	req := fix.request(t, renewal, now)
	out, err := certs.Replace(fix.db, req)
	require.NoError(t, err)

	assert.False(t, out.Saved)
	assert.True(t, out.Verdict.SameKey)
	assert.False(t, out.NeedsKey)
	assert.False(t, out.Verdict.Blocked())
	require.Len(t, out.Lines, 3)

	for _, object := range []string{"srv-https", "srv-webdav", "gw-prod"} {
		line := lineOf(t, out, object)
		assert.Equal(t, certs.LineReplaced, line.State, object)
		assert.Empty(t, line.Refusal, object)
		assert.Equal(t, protoutils.StandingPresented, line.Standing, object)
	}

	assert.Equal(t, before, fix.methods(t), "the preview changed nothing")

	// The saving writes the certificate in place of the old one: same method,
	// same name, same key, on every object.
	req.Save, req.All, req.Shown, req.Selected = true, false, shown(out), shown(out)
	out, err = certs.Replace(fix.db, req)
	require.NoError(t, err)
	require.True(t, out.Saved)
	assert.Zero(t, out.Kept)
	assert.Equal(t, 3, out.Written)

	after := fix.methods(t)

	for _, object := range []string{"srv-https", "srv-webdav", "gw-prod"} {
		require.Len(t, after[object], 1, object)
		assert.Equal(t, before[object][0].ID, after[object][0].ID, object)
		assert.Equal(t, "cert", after[object][0].Name, object)
		assert.Equal(t, renewal, after[object][0].Value, object)
		assert.Equal(t, before[object][0].Value2, after[object][0].Value2, object)
	}

	assert.Equal(t, before["banque-a"], after["banque-a"], "the other certificates are left alone")
}

func TestReplaceWithACertificateOfAnotherKeyAsksForItsKey(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	before := fix.methods(t)
	other, otherKey := datedPEM(t, sharedName, now.Add(-time.Hour), now.Add(300*day))

	req := fix.request(t, other, now)
	out, err := certs.Replace(fix.db, req)
	require.NoError(t, err)
	assert.False(t, out.Verdict.SameKey)
	assert.True(t, out.NeedsKey)

	// Without the key, nothing is saved.
	req.Save, req.All, req.Shown, req.Selected = true, false, shown(out), shown(out)
	out, err = certs.Replace(fix.db, req)
	require.NoError(t, err)
	assert.False(t, out.Saved)
	assert.True(t, out.NeedsKey)
	assert.Equal(t, before, fix.methods(t))

	// A key that is not the one of the certificate is refused by the product,
	// on every object, and nothing is saved.
	req.Key = before["srv-https"][0].Value2
	out, err = certs.Replace(fix.db, req)
	require.NoError(t, err)
	assert.False(t, out.Saved)
	assert.NotEmpty(t, lineOf(t, out, "srv-https").Refusal)
	assert.Equal(t, before, fix.methods(t))

	req.Key = otherKey
	out, err = certs.Replace(fix.db, req)
	require.NoError(t, err)
	require.True(t, out.Saved)

	after := fix.methods(t)
	assert.Equal(t, other, after["gw-prod"][0].Value)
	assert.Equal(t, otherKey, after["gw-prod"][0].Value2)
}

func TestReplaceKeepsTheOldCertificateWhenAsked(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	key := fix.sharedKey(t)
	before := fix.methods(t)
	end := now.Add(300 * day)
	renewal, _ := signedBy(t, key, sharedName, now.Add(-time.Minute), end)

	req := fix.request(t, renewal, now)
	req.Keep = true

	out, err := certs.Replace(fix.db, req)
	require.NoError(t, err)

	name := "cert-" + end.UTC().Format(time.DateOnly)
	assert.Equal(t, name, lineOf(t, out, "srv-https").NewName)

	// One object is left out: it keeps the old certificate alone.
	req.Save, req.All, req.Shown = true, false, shown(out)
	req.Selected = []int64{lineOf(t, out, "srv-https").Use.CredID, lineOf(t, out, "gw-prod").Use.CredID}

	out, err = certs.Replace(fix.db, req)
	require.NoError(t, err)
	require.True(t, out.Saved)
	assert.Equal(t, 1, out.Kept)

	after := fix.methods(t)
	require.Len(t, after["srv-https"], 2)
	assert.Equal(t, before["srv-https"][0], after["srv-https"][0], "the old method is left as it was")
	assert.Equal(t, name, after["srv-https"][1].Name)
	assert.Equal(t, renewal, after["srv-https"][1].Value)
	assert.Equal(t, before["srv-https"][0].Value2, after["srv-https"][1].Value2)
	assert.Equal(t, before["srv-webdav"], after["srv-webdav"])

	// Kept again at the next renewal: the date is replaced, not added, and an
	// object that already holds the new certificate is left alone.
	list, err := certs.Read(fix.db)
	require.NoError(t, err)

	target := find(t, list, sharedName)
	require.Len(t, target.Uses, 3)

	out, err = certs.Replace(fix.db, fix.request(t, renewal, now))
	require.NoError(t, err)
	assert.Equal(t, certs.LineInPlace, lineOf(t, out, "srv-https").State)
	assert.Equal(t, certs.LineReplaced, lineOf(t, out, "srv-webdav").State)
	assert.Zero(t, out.Kept, "an object that holds both does not keep the old one alone")
}

func TestReplaceNamesTheNewMethodWithinTheColumn(t *testing.T) {
	end := time.Date(2028, time.March, 4, 0, 0, 0, 0, time.UTC)
	free := func(string) bool { return false }

	assert.Equal(t, "cert-2028-03-04", certs.NewMethodName("cert", end, free))
	assert.Equal(t, "cert-2028-03-04", certs.NewMethodName("cert-2027-01-02", end, free), "the date is replaced")

	taken := func(name string) bool { return name == "cert-2028-03-04" }
	assert.Equal(t, "cert-2028-03-04-2", certs.NewMethodName("cert", end, taken))

	long := certs.NewMethodName(strings.Repeat("n", 100), end, free)
	assert.Len(t, long, 100)
	assert.True(t, strings.HasSuffix(long, "n-2028-03-04"))
}

func TestReplaceAheadKeepsTheCurrentCertificate(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	key := fix.sharedKey(t)
	ahead, _ := signedBy(t, key, sharedName, now.Add(5*day), now.Add(300*day))

	req := fix.request(t, ahead, now)
	out, err := certs.Replace(fix.db, req)
	require.NoError(t, err)
	assert.True(t, out.KeepForced)
	assert.Equal(t, protoutils.StandingUpcoming, lineOf(t, out, "srv-https").Standing)
	assert.False(t, lineOf(t, out, "srv-https").Gap, "the current one lasts until then")

	req.Save, req.All, req.Shown, req.Selected = true, false, shown(out), shown(out)
	out, err = certs.Replace(fix.db, req)
	require.NoError(t, err)
	require.True(t, out.Saved)

	after := fix.methods(t)
	require.Len(t, after["srv-https"], 2)
	assert.Equal(t, fix.shared, after["srv-https"][0].Value)
	assert.Equal(t, ahead, after["srv-https"][1].Value)

	// A certificate that starts after the current one has ended leaves a gap.
	late, _ := signedBy(t, key, sharedName, now.Add(20*day), now.Add(300*day))
	out, err = certs.Replace(fix.db, fix.request(t, late, now))
	require.NoError(t, err)
	assert.True(t, lineOf(t, out, "srv-webdav").Gap)
}

// withoutAddress makes a certificate of the key that covers a name alone:
// the product refuses it on a server reached by its address.
func withoutAddress(t *testing.T, key *ecdsa.PrivateKey, name string, from, to time.Time) string {
	t.Helper()

	template := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: name}, NotBefore: from, NotAfter: to,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		DNSNames:    []string{name},
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)

	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestReplaceSavesEverythingOrNothing(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	before := fix.methods(t)
	narrow := withoutAddress(t, fix.sharedKey(t), sharedName, now.Add(-time.Hour), now.Add(300*day))

	// The preview names the objects the product refuses the certificate on.
	req := fix.request(t, narrow, now)
	out, err := certs.Replace(fix.db, req)
	require.NoError(t, err)
	assert.NotEmpty(t, lineOf(t, out, "srv-https").Refusal)
	assert.Empty(t, lineOf(t, out, "gw-prod").Refusal)

	req.Save, req.All, req.Shown, req.Selected = true, false, shown(out), shown(out)
	out, err = certs.Replace(fix.db, req)
	require.NoError(t, err)
	assert.False(t, out.Saved)
	assert.NotEmpty(t, lineOf(t, out, "srv-webdav").Refusal)
	assert.Equal(t, before, fix.methods(t), "the account was not saved alone")

	// Without the objects that refuse it, the saving goes on.
	req.Selected = []int64{lineOf(t, out, "gw-prod").Use.CredID}
	out, err = certs.Replace(fix.db, req)
	require.NoError(t, err)
	assert.True(t, out.Saved)
	assert.Equal(t, 2, out.Kept)
}

func TestReplaceChecksTheRightsAndTheListAtTheSaving(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	before := fix.methods(t)
	renewal, _ := signedBy(t, fix.sharedKey(t), sharedName, now.Add(-time.Hour), now.Add(300*day))

	// A user who may not write the partners sees the account, not selectable.
	req := fix.request(t, renewal, now)
	req.Perms = model.PermServersRead | model.PermServersWrite | model.PermPartnersRead

	out, err := certs.Replace(fix.db, req)
	require.NoError(t, err)
	assert.Equal(t, certs.LineNoRight, lineOf(t, out, "gw-prod").State)
	assert.Equal(t, certs.LineReplaced, lineOf(t, out, "srv-https").State)

	// Asking for it all the same is refused, and nothing is saved.
	req.Save, req.All, req.Shown, req.Selected = true, false, shown(out), shown(out)
	_, err = certs.Replace(fix.db, req)
	require.ErrorIs(t, err, certs.ErrForbidden)
	assert.Equal(t, before, fix.methods(t))

	// A user who sees nothing of the certificate is told it does not exist.
	req.Perms = model.PermRulesRead
	_, err = certs.Replace(fix.db, req)
	require.ErrorIs(t, err, certs.ErrNotFound)

	// An object that took the certificate since the page was shown: nothing
	// is saved, the page says the list changed.
	req = fix.request(t, renewal, now)
	out, err = certs.Replace(fix.db, req)
	require.NoError(t, err)

	req.Save, req.All, req.Selected = true, false, shown(out)
	req.Shown = shown(out)[:2]
	_, err = certs.Replace(fix.db, req)
	require.ErrorIs(t, err, certs.ErrListChanged)
	assert.Equal(t, before, fix.methods(t))

	// A method that does not hold the certificate cannot be asked for.
	req.Shown = shown(out)
	req.Selected = []int64{before["banque-a"][0].ID}
	_, err = certs.Replace(fix.db, req)
	require.ErrorIs(t, err, certs.ErrListChanged)
}

func TestReplaceATrustedCertificateKeepsTheCertificateAlone(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	before := fix.methods(t)

	list, err := certs.Read(fix.db)
	require.NoError(t, err)

	target := find(t, list, "banque-a.exemple.test")
	renewal, key := datedPEM(t, "banque-a.exemple.test", now.Add(-time.Hour), now.Add(300*day))
	req := &certs.Request{
		Role: target.Role, Print: strings.ToLower(strings.ReplaceAll(target.Fingerprint, ":", "")),
		Deposit: renewal, All: true, Perms: model.PermAll, Now: now,
	}

	out, err := certs.Replace(fix.db, req)
	require.NoError(t, err)
	assert.False(t, out.NeedsKey, "a trusted certificate has no key")

	// A private key has no place there.
	req.Deposit = renewal + key
	_, err = certs.Replace(fix.db, req)
	require.ErrorIs(t, err, certs.ErrHoldsPrivateKey)

	req.Deposit, req.Save, req.All, req.Shown, req.Selected = renewal, true, false, shown(out), shown(out)
	out, err = certs.Replace(fix.db, req)
	require.NoError(t, err)
	require.True(t, out.Saved)

	after := fix.methods(t)
	assert.Equal(t, before["banque-a"][0].ID, after["banque-a"][0].ID)
	assert.Equal(t, renewal, after["banque-a"][0].Value)
	assert.Empty(t, after["banque-a"][0].Value2)

	// An authority is not replaced from here.
	authority := find(t, list, "ac-interne")
	req = &certs.Request{
		Role: authority.Role, Print: strings.ToLower(strings.ReplaceAll(authority.Fingerprint, ":", "")),
		Deposit: renewal, All: true, Perms: model.PermAll, Now: now,
	}
	_, err = certs.Replace(fix.db, req)
	require.ErrorIs(t, err, certs.ErrNotFound)
}

// An AS2 object reads its certificates when it starts and uses the first
// one: replacing it from here would promise what the product does not do.
func TestReplaceLeavesAnAS2ObjectAside(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()

	server := &model.LocalAgent{Name: "srv-as2", Protocol: "as2-tls", Address: types.Addr("127.0.0.1", 8445)}
	require.NoError(t, fix.db.Insert(server).Run())

	shared := fix.methods(t)["srv-https"][0]
	require.NoError(t, fix.db.Insert(&model.Credential{
		LocalAgentID: server.NullableID(), Name: "cert", Type: auth.TLSCertificate,
		Value: shared.Value, Value2: shared.Value2,
	}).Run())

	before := fix.methods(t)
	renewal, _ := signedBy(t, fix.sharedKey(t), sharedName, now.Add(-time.Hour), now.Add(300*day))

	req := fix.request(t, renewal, now)
	out, err := certs.Replace(fix.db, req)
	require.NoError(t, err)
	assert.Equal(t, certs.LineAside, lineOf(t, out, "srv-as2").State)

	req.Save, req.All, req.Shown, req.Selected = true, false, shown(out), shown(out)
	_, err = certs.Replace(fix.db, req)
	require.ErrorIs(t, err, certs.ErrForbidden)

	req.Selected = []int64{lineOf(t, out, "srv-https").Use.CredID}
	out, err = certs.Replace(fix.db, req)
	require.NoError(t, err)
	require.True(t, out.Saved)
	assert.Equal(t, before["srv-as2"], fix.methods(t)["srv-as2"])
	assert.Equal(t, 3, out.Kept)
}

// A chain recorded before the forms bounded what they take is still read.
func TestReplaceReadsALongChainRecorded(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()

	// Every object records it: none gives a shorter chain to judge against.
	require.NoError(t, fix.db.Exec("UPDATE "+model.TableCredentials+" SET value=? WHERE type=? AND value=?",
		strings.Repeat(fix.shared, 17), auth.TLSCertificate, fix.shared))

	renewal, _ := signedBy(t, fix.sharedKey(t), sharedName, now.Add(-time.Hour), now.Add(300*day))

	out, err := certs.Replace(fix.db, fix.request(t, renewal, now))
	require.NoError(t, err)
	assert.Equal(t, certs.LineReplaced, lineOf(t, out, "srv-webdav").State)
}

// The objects shown are checked at every saving, whatever is asked for.
func TestReplaceChecksTheListEvenWhenEveryObjectIsAskedFor(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	before := fix.methods(t)
	renewal, _ := signedBy(t, fix.sharedKey(t), sharedName, now.Add(-time.Hour), now.Add(300*day))

	req := fix.request(t, renewal, now)
	out, err := certs.Replace(fix.db, req)
	require.NoError(t, err)

	req.Save, req.Shown = true, shown(out)[:2]
	_, err = certs.Replace(fix.db, req)
	require.ErrorIs(t, err, certs.ErrListChanged)
	assert.Equal(t, before, fix.methods(t))
}

// A certificate registered ahead is replaced in its own method: the object
// holds another one that is valid today, and the product accepts it.
func TestReplaceACertificateRegisteredAhead(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	_, ahead := fix.renewed(t, now)

	var held *model.Credential

	for _, cred := range fix.methods(t)["srv-https"] {
		if cred.Value == ahead {
			held = cred
		}
	}

	require.NotNil(t, held)

	block, _ := pem.Decode([]byte(held.Value2))
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	require.NoError(t, err)

	private, ok := key.(*ecdsa.PrivateKey)
	require.True(t, ok)

	again, _ := signedBy(t, private, "suivant.exemple.test", now.Add(6*day), now.Add(500*day), sharedName)
	req := &certs.Request{
		Role: certs.RolePresented, Print: printOf(t, ahead),
		Deposit: again, All: true, Perms: model.PermAll, Now: now,
	}

	out, err := certs.Replace(fix.db, req)
	require.NoError(t, err)
	assert.False(t, out.Verdict.Blocked())
	assert.False(t, out.KeepForced, "the one replaced is not the one in force")
	assert.Empty(t, lineOf(t, out, "srv-https").Refusal)

	req.Save, req.All, req.Shown, req.Selected = true, false, shown(out), shown(out)
	out, err = certs.Replace(fix.db, req)
	require.NoError(t, err)
	require.True(t, out.Saved)
	assert.Len(t, fix.methods(t)["srv-https"], 3, "replaced in its method")
}
