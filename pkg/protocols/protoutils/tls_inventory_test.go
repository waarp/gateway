package protoutils_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/logging/logtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/protoutils"
)

// At start, the log names the servers and the remote accounts that hold
// several certificates in force, with the one each presents: the operator
// reads there which certificate is in use, where two could be.
func TestInventoryOfTheCertificatesInForce(t *testing.T) {
	t.Parallel()

	now := time.Now()
	server := newTestTLSServer(t)
	pair := newECDSAKeyPair(t)
	server.registerFrom(t, "first", pair, now.Add(-3*testDay), now.Add(testDay))
	server.registerFrom(t, "renewed", pair, now.Add(-testDay), now.Add(testYear))
	server.registerFrom(t, "next", pair, now.Add(-2*testDay), now.Add(testYear))
	server.redate(t, "next", pair, now.Add(testDay), now.Add(testYear))

	single := &model.LocalAgent{Name: "single", Protocol: testProtocol, Address: types.Addr("localhost", 1)}
	require.NoError(t, server.db.Insert(single).Run())
	require.NoError(t, server.db.Insert(&model.Credential{
		LocalAgentID: single.NullableID(), Name: "alone", Type: auth.TLSCertificate,
		Value: pair.cert(t, now.Add(-testDay), now.Add(testDay)), Value2: pair.keyPEM,
	}).Run())

	partner := &model.RemoteAgent{Name: "partner", Protocol: testProtocol, Address: types.Addr("localhost", 2)}
	require.NoError(t, server.db.Insert(partner).Run())

	account := &model.RemoteAccount{RemoteAgentID: partner.ID, Login: "login"}
	require.NoError(t, server.db.Insert(account).Run())

	for name, from := range map[string]time.Duration{"old": -3 * testDay, "new": -testDay} {
		require.NoError(t, server.db.Insert(&model.Credential{
			RemoteAccountID: account.NullableID(), Name: name, Type: auth.TLSCertificate,
			Value: pair.cert(t, now.Add(from), now.Add(testYear)), Value2: pair.keyPEM,
		}).Run())
	}

	out := &lockedBuffer{}
	require.NoError(t, protoutils.LogCertificatesInForce(server.db, logtest.GetTestLogger(t, logtest.WithWriter(out))))

	since := now.Add(-testDay).UTC().Format("2006-01-02 15:04 UTC")
	assert.Equal(t, 1, out.count(`The server "server" holds 2 certificates in force: it presents "renewed", valid since `+since))
	assert.Equal(t, 1, out.count(
		`The remote account "login" of the partner "partner" holds 2 certificates in force: it presents "new", valid since `+since))
	assert.Zero(t, out.count(`"single"`), "nothing to say of a single certificate")
	assert.Equal(t, 2, out.count("certificates in force"))
}

// Instances that share a database see the certificates of one another: the
// inventory of an instance names its own objects only, and goes on.
func TestInventoryLeavesTheObjectsOfAnotherInstance(t *testing.T) {
	t.Parallel()

	now := time.Now()
	server := newTestTLSServer(t)
	pair := newECDSAKeyPair(t)
	server.registerFrom(t, "first", pair, now.Add(-3*testDay), now.Add(testDay))
	server.registerFrom(t, "renewed", pair, now.Add(-testDay), now.Add(testYear))
	require.NoError(t, server.db.Exec("UPDATE local_agents SET owner=? WHERE id=?", "another-instance", server.agent.ID))

	out := &lockedBuffer{}
	require.NoError(t, protoutils.LogCertificatesInForce(server.db, logtest.GetTestLogger(t, logtest.WithWriter(out))))
	assert.Zero(t, out.count("certificates in force"))
}
