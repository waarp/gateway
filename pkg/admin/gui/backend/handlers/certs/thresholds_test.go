package certs_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certinfo"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certs"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
)

// serverWith registers a server that holds a certificate valid between two
// dates.
func (f *fixture) serverWith(t *testing.T, name string, from, to time.Time) string {
	t.Helper()

	var servers model.LocalAgents
	require.NoError(t, f.db.Select(&servers).Run())

	server := &model.LocalAgent{
		Name: name, Protocol: "https", Address: types.Addr("127.0.0.1", uint16(9443+len(servers))), //nolint:gosec // a few servers
	}
	require.NoError(t, f.db.Insert(server).Run())

	cert, key := datedPEM(t, name+".exemple.test", from, to)
	require.NoError(t, f.db.Insert(&model.Credential{
		LocalAgentID: server.NullableID(), Name: "cert", Type: auth.TLSCertificate, Value: cert, Value2: key,
	}).Run())

	return cert
}

func TestACertificateIsJudgedOnItsLifetime(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()

	// 47 days of life, 37 left: within 90 days, in its first third.
	fix.serverWith(t, "court", now.Add(-10*day), now.Add(37*day))
	// The same end on a certificate of more than a year.
	fix.serverWith(t, "long", now.Add(-361*day), now.Add(37*day))

	list, err := certs.Read(fix.db)
	require.NoError(t, err)

	short, long := find(t, list, "court.exemple.test"), find(t, list, "long.exemple.test")
	assert.Equal(t, certs.StateValid, short.State(now))
	assert.Equal(t, certs.StateLater, long.State(now))

	// The sheet says the same.
	sheet := fix.get(t, sheetOf(t, "presented", fix.serverWith(t, "bref", now.Add(-10*day), now.Add(37*day))),
		model.PermAll)
	require.Equal(t, http.StatusOK, sheet.Code)
	assert.Contains(t, sheet.Body.String(), "Valide, expire dans 3")
}

func TestTheScreenFollowsTheThresholdsInForce(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	long := fix.serverWith(t, "long", now.Add(-361*day), now.Add(37*day))

	body := fix.get(t, "/webui/certificates", model.PermAll).Body.String()
	assert.Contains(t, body, "Sous 30 jours")
	assert.Contains(t, body, "Sous 90 jours")

	certinfo.SetThresholds(certinfo.Thresholds{Warning: 45 * day, Notice: 120 * day})
	t.Cleanup(func() { certinfo.SetThresholds(certinfo.DefaultThresholds()) })

	body = fix.get(t, "/webui/certificates", model.PermAll).Body.String()
	assert.Contains(t, body, "Sous 45 jours")
	assert.Contains(t, body, "Sous 120 jours")

	list, err := certs.Read(fix.db)
	require.NoError(t, err)
	found := find(t, list, "long.exemple.test")
	assert.Equal(t, certs.StateSoon, found.State(now))

	sheet := fix.get(t, sheetOf(t, "presented", long), model.PermAll).Body.String()
	assert.Contains(t, sheet, `w-status--warn`)
}
