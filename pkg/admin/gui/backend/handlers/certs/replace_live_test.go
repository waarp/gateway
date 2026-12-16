package certs_test

import (
	"crypto/tls"
	"encoding/pem"
	"io"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/handlers/certs"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/protoutils"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/testhelpers"
)

// A server that listens while its certificate is replaced: the connection
// opened after receives the new certificate, and nothing restarts. The one
// opened before goes on, as any connection past its handshake does: the test
// holds it open to show that the saving takes nothing down.
func TestReplaceIsPresentedByARunningServerFromTheNextConnection(t *testing.T) {
	fix := newFixture(t)
	now := time.Now()
	agent := fix.methods(t)["srv-https"][0].LocalAgentID.Int64

	listener, err := tls.Listen("tcp", "127.0.0.1:0",
		protoutils.GetServerTLSConfig(fix.db, testhelpers.GetTestLogger(t), agent))
	require.NoError(t, err)

	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}

			go func() {
				defer conn.Close()

				_, _ = io.Copy(conn, conn) // says back what it hears
			}()
		}
	}()

	connect := func() *tls.Conn {
		t.Helper()

		dialer := &net.Dialer{Timeout: 5 * time.Second}
		conn, dialErr := tls.DialWithDialer(dialer, "tcp", listener.Addr().String(),
			&tls.Config{InsecureSkipVerify: true}) //nolint:gosec // the test reads the certificate presented itself
		require.NoError(t, dialErr)

		t.Cleanup(func() { _ = conn.Close() })

		return conn
	}
	presented := func(conn *tls.Conn) string {
		leaf := conn.ConnectionState().PeerCertificates[0]

		return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw}))
	}
	speak := func(conn *tls.Conn, word string) string {
		t.Helper()

		require.NoError(t, conn.SetDeadline(time.Now().Add(5*time.Second)))

		_, writeErr := conn.Write([]byte(word))
		require.NoError(t, writeErr)

		heard := make([]byte, len(word))
		_, readErr := io.ReadFull(conn, heard)
		require.NoError(t, readErr)

		return string(heard)
	}

	before := connect()
	assert.Equal(t, fix.shared, presented(before))
	assert.Equal(t, "one", speak(before, "one"))

	renewal, _ := signedBy(t, fix.sharedKey(t), sharedName, now.Add(-time.Hour), now.Add(300*day))
	req := fix.request(t, renewal, now)
	out, err := certs.Replace(fix.db, req)
	require.NoError(t, err)

	req.Save, req.All, req.Shown, req.Selected = true, false, shown(out), shown(out)
	out, err = certs.Replace(fix.db, req)
	require.NoError(t, err)
	require.True(t, out.Saved)

	assert.Equal(t, renewal, presented(connect()), "the next connection receives the new certificate")
	assert.Equal(t, "two", speak(before, "two"), "the connection in progress goes on")
}
