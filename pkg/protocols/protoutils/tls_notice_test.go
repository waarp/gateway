package protoutils_test

import (
	"bytes"
	"crypto/tls"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/logging/logtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/protoutils"
)

const noneInForce = "is in force"

// lockedBuffer is a log a server writes from the goroutines of its
// connections.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p) //nolint:wrapcheck // a test double
}

func (b *lockedBuffer) count(text string) int {
	b.mu.Lock()
	defer b.mu.Unlock()

	return strings.Count(b.buf.String(), text)
}

// A server that holds no certificate in force goes on presenting one, as it
// always has, and says so: once, not at each connection, and again each time
// it falls back into that state.
func TestServerSaysOnceThatNoCertificateIsInForce(t *testing.T) {
	t.Parallel()

	now := time.Now()
	server := newTestTLSServer(t)
	pair := newECDSAKeyPair(t)
	server.register(t, "only", pair, now.Add(testDay))

	out := &lockedBuffer{}
	conf := protoutils.GetServerTLSConfig(server.db, logtest.GetTestLogger(t, logtest.WithWriter(out)), server.agent.ID)
	hello := func() {
		t.Helper()

		_, err := conf.GetConfigForClient(&tls.ClientHelloInfo{})
		require.NoError(t, err)
	}

	hello()
	assert.Zero(t, out.count(noneInForce), "nothing to say of a certificate in force")

	server.expire(t, "only", pair, now.Add(-time.Hour))
	hello()
	hello()
	hello()
	assert.Equal(t, 1, out.count("None of the 1 certificates of the server "+noneInForce))

	server.redate(t, "only", pair, now.Add(-testDay), now.Add(testDay))
	hello()
	assert.Equal(t, 1, out.count("presents a certificate in force again"))

	server.expire(t, "only", pair, now.Add(-time.Hour))
	hello()
	hello()
	assert.Equal(t, 2, out.count("None of the 1 certificates of the server "+noneInForce), "said again when it happens again")
}

// A transfer whose account holds no certificate in force says so in its log.
func TestClientSaysThatNoCertificateIsInForce(t *testing.T) {
	t.Parallel()

	now := time.Now()
	partner := &model.RemoteAgent{Name: "partner", Address: types.Addr("localhost", 0)}
	configure := func(t *testing.T, from, to time.Time) *lockedBuffer {
		t.Helper()

		out := &lockedBuffer{}
		creds := clientCredentials(t, []*testKeyPair{newECDSAKeyPair(t)}, []time.Time{from}, []time.Time{to})
		_, err := protoutils.GetClientTLSConf(logtest.GetTestLogger(t, logtest.WithWriter(out)),
			partner, &model.Client{}, nil, creds, nil)
		require.NoError(t, err)

		return out
	}

	assert.Zero(t, configure(t, now.Add(-testDay), now.Add(testDay)).count(noneInForce))
	assert.Equal(t, 1, configure(t, now.Add(-testDay), now.Add(-time.Hour)).count(
		`None of the 1 certificates of the account used with the partner "partner" `+noneInForce))
	assert.Equal(t, 1, configure(t, now.Add(testDay), now.Add(testYear)).count(noneInForce), "not valid yet")
}
