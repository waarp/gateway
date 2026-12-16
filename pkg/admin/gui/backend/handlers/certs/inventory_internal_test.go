package certs

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certinfo"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
)

// selfSigned makes a certificate valid for the given time from now, in PEM.
func selfSigned(t *testing.T, name string, lifetime time.Duration) string {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(lifetime),
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)

	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// Two objects may record the same certificate with two chains, one of them
// with an intermediate about to expire: each object keeps its chain, and the
// certificate ends with the nearest of the chains of the objects a user may
// read, whatever the order they are read in.
func TestTheSameCertificateWithTwoChainsKeepsEachOfThem(t *testing.T) {
	const day = 24 * time.Hour

	leaf := selfSigned(t, "feuille.exemple.test", 200*day)
	short := selfSigned(t, "Intermédiaire ancien", 5*day)
	long := selfSigned(t, "Intermédiaire renouvelé", 300*day)

	server := Use{Kind: KindServer, Name: "srv-z"}
	account := Use{Kind: KindRemoteAccount, Name: "gw-prod", Holder: "banque-a"}

	for _, serverFirst := range []bool{true, false} {
		found := inventory{byKey: map[string]int{}}
		if serverFirst {
			found.add(RolePresented, leaf+long, &server)
			found.add(RolePresented, leaf+short, &account)
		} else {
			found.add(RolePresented, leaf+short, &account)
			found.add(RolePresented, leaf+long, &server)
		}

		list := found.sorted()
		require.Len(t, list, 1)
		require.Len(t, list[0].Uses, 2)
		assert.Equal(t, StateSoon, list[0].State(time.Now()), "the node is judged on the nearest chain")
		assert.Equal(t, "srv-z", list[0].Uses[0].Name)
		assert.Equal(t, "Intermédiaire renouvelé", list[0].Uses[0].Chain[1].Subject)
		assert.Equal(t, "Intermédiaire ancien", list[0].Uses[1].Chain[1].Subject)

		// Who reads the servers only is told nothing of the chain of the account.
		seen := Visible(list, model.PermServersRead)
		require.Len(t, seen, 1)
		require.Len(t, seen[0].Uses, 1)
		assert.Equal(t, StateValid, seen[0].State(time.Now()))
		assert.Equal(t, seen[0].NotAfter, seen[0].Expires, "the leaf ends first in the chain of the server")
		assert.Equal(t, StateSoon, list[0].State(time.Now()), "the list given is left as it was")
	}
}

// A spreadsheet may split a cell on another separator than the one of the
// file: no part of a text of a third party starts a formula.
func TestPlainTextLeavesNoFormulaInAnyPart(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "'=1+1", plainText("=1+1"))
	assert.Equal(t, "Banque, '=1+1; '@x\t'-y", plainText("Banque, =1+1; @x\t-y"))
	assert.Equal(t, "srv-https ; banque-a", plainText("srv-https ; banque-a"))
	assert.Equal(t, "A\r'=1+1", plainText("A\r=1+1"))
	assert.Equal(t, "a\xffb", plainText("a\xffb"), "the bytes of the text are left as they are")
	assert.Empty(t, plainText(""))
}

// The state of a certificate, in words, from its end: each wording has its
// case, the singular ones too.
func TestStateOfWordsEachCase(t *testing.T) {
	t.Parallel()

	keys := func(key string, _ ...any) string { return key }
	now := time.Date(2026, time.December, 14, 12, 0, 0, 0, time.UTC)

	for _, c := range []struct {
		left         time.Duration
		long         bool
		state, label string
	}{
		{-10 * day, true, "ko", "certs.sheet.state.expired"},
		{-36 * time.Hour, true, "ko", "certs.sheet.state.expired_one"},
		{-time.Hour, true, "ko", "certs.sheet.state.expired_today"},
		{time.Hour, true, "warn", "certs.sheet.state.today"},
		{36 * time.Hour, true, "warn", "certs.sheet.state.in_one"},
		{12 * day, true, "warn", "certs.sheet.state.in"},
		{60 * day, true, "", "certs.sheet.state.in"},
		{400 * day, true, "ok", "certs.sheet.state.valid"},
		{400 * day, false, "ok", "certs.one_state.valid"},
		{12 * day, false, "warn", "certs.sheet.state.in"},
	} {
		got := stateOf(keys, now.Add(c.left), now, c.long)
		assert.Equal(t, c.state, got.State, c.left)
		assert.Equal(t, c.label, got.Label, c.left)
		assert.Equal(t, c.long, got.Strong, c.left)
	}

	assert.Equal(t, "certs.sheet.rank.leaf", rankOf(0, &certinfo.Info{SelfSigned: true}))
	assert.Equal(t, "certs.sheet.rank.intermediate", rankOf(1, &certinfo.Info{}))
	assert.Equal(t, "certs.sheet.rank.root", rankOf(2, &certinfo.Info{SelfSigned: true}))
}
