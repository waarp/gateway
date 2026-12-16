package certinfo

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/testhelpers"
)

func TestRoleOfAMeansFollowsItsKind(t *testing.T) {
	t.Parallel()

	assert.Equal(t, RolePresented, RoleOf(auth.TLSCertificate), "the gateway holds the key")
	assert.Equal(t, RoleTrusted, RoleOf(auth.TLSTrustedCertificate))
	assert.Empty(t, RoleOf(auth.Password), "a kind that holds no certificate has no role")
}

func TestListedTellsWhatTheCertificatesScreenLists(t *testing.T) {
	t.Parallel()

	info, read := Certificate(testhelpers.ClientFooCert)
	require.True(t, read)
	assert.True(t, info.Listed())

	unread := Info{}
	assert.False(t, unread.Listed(), "a value that cannot be read")

	undated := Info{Subject: "foo", Fingerprint: "AB:CD"}
	assert.False(t, undated.Listed(), "no end date: a key, not a certificate")

	undated.NotAfter = time.Now()
	assert.True(t, undated.Listed())
}
