package servers

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
)

// renewalCert is a certificate of a server on localhost, signed by itself and
// valid between two delays from now.
func renewalCert(t *testing.T, srv *model.LocalAgent, name string, from, to time.Duration) *model.Credential {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "localhost"},
		DNSNames:     []string{"localhost"},
		NotBefore:    time.Now().Add(from),
		NotAfter:     time.Now().Add(to),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)

	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	return &model.Credential{
		LocalAgentID: srv.NullableID(), Name: name, Type: auth.TLSCertificate,
		Value:  string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		Value2: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})),
	}
}

// The last certificate in force of a server that waits for the next one is
// not deleted: the page says so, with the date from which the next one is
// valid and what to do, and keeps both certificates.
func TestDeleteTheLastCertificateInForce(t *testing.T) {
	t.Parallel()

	const day = 24 * time.Hour

	s := newSuite(t)
	srv := &model.LocalAgent{Name: "srv-releve", Protocol: "https", Address: types.Addr("localhost", 8445)}
	require.NoError(t, s.db.Insert(srv).Run())

	current := renewalCert(t, srv, "actuel", -day, 5*day)
	next := renewalCert(t, srv, "suivant", 10*day, 400*day)
	require.NoError(t, s.db.Insert(current).Run())
	require.NoError(t, s.db.Insert(next).Run())

	const confirmation = `<form class="sheet-form-actions" method="post"`

	// The page says so before anything is asked: it offers nothing to confirm.
	rec := s.get(t, permAll, s.path(srv, fmt.Sprintf("/auth/%d/delete", current.ID)))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `<div class="w-banner w-banner--ko"`)
	assert.NotContains(t, rec.Body.String(), confirmation)

	rec = s.get(t, permAll, s.path(srv, fmt.Sprintf("/auth/%d/delete", next.ID)))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), `<div class="w-banner w-banner--ko"`)
	assert.Contains(t, rec.Body.String(), confirmation, "the one that waits can go")

	rec = s.post(t, permAll, s.path(srv, fmt.Sprintf("/auth/%d/delete", current.ID)), nil)
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))

	body := rec.Body.String()
	assert.Contains(t, body, `<div class="w-banner w-banner--ko"`)
	assert.Contains(t, body, "Ce moyen ne peut pas être supprimé.")
	assert.Contains(t, body, "valide qu&#39;à partir du "+time.Now().Add(10*day).UTC().Format("02/01/2006"))
	assert.NotContains(t, body, confirmation, "nothing left to confirm")
	assert.Contains(t, body, `<a class="w-btn w-btn--outline-dark" href="`+s.path(srv, fmt.Sprintf("/auth/%d", current.ID))+`">Retour</a>`)
	assert.EqualValues(t, 2, s.credCount(t, srv))

	rec = s.post(t, permAll, s.path(srv, fmt.Sprintf("/auth/%d/delete", next.ID)), nil)
	require.Equal(t, http.StatusSeeOther, rec.Code, "the one that waits goes first")
}
