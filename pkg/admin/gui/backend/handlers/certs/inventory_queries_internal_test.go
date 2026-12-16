package certs

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
)

// countedReads counts the queries a reading starts.
type countedReads struct {
	database.ReadAccess

	queries int
}

func (c *countedReads) Select(bean database.SelectBean) *database.SelectQuery {
	c.queries++

	return c.ReadAccess.Select(bean)
}

func (c *countedReads) Iterate(bean database.IterateBean) *database.IterateQuery {
	c.queries++

	return c.ReadAccess.Iterate(bean)
}

func (c *countedReads) Get(bean database.GetBean, where string, args ...any) *database.GetQuery {
	c.queries++

	return c.ReadAccess.Get(bean, where, args...)
}

func (c *countedReads) Count(bean database.IterateBean) *database.CountQuery {
	c.queries++

	return c.ReadAccess.Count(bean)
}

func (c *countedReads) Query(query string, args ...any) (*sql.Rows, error) {
	c.queries++

	return c.ReadAccess.Query(query, args...) //nolint:wrapcheck // a counter, the error is the one of the base
}

func (c *countedReads) QueryRow(query string, args ...any) *sql.Row {
	c.queries++

	return c.ReadAccess.QueryRow(query, args...)
}

// The holders of the certificates are read together, by kind: the number of
// queries of a reading does not follow the number of certificates.
func TestTheQueriesOfAReadingDoNotFollowTheNumberOfCertificates(t *testing.T) {
	const day = 24 * time.Hour

	db := dbtest.TestDatabase(t)

	addPartner := func(index int) {
		name := fmt.Sprintf("partenaire-%02d", index)
		partner := &model.RemoteAgent{
			Name: name, Protocol: "https", Address: types.Addr("127.0.0.1", uint16(6000+index)), //nolint:gosec // small
		}
		require.NoError(t, db.Insert(partner).Run())
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		require.NoError(t, err)

		_, trusted := testCert(t, key, []string{name + ".exemple.test", "127.0.0.1"},
			time.Now().Add(-issuedAgo), time.Now().Add(200*day))

		require.NoError(t, db.Insert(&model.Credential{
			RemoteAgentID: partner.NullableID(), Name: "confiance", Type: auth.TLSTrustedCertificate, Value: trusted,
		}).Run())
	}

	reading := func() (certificates, queries int) {
		counted := &countedReads{ReadAccess: db}

		list, err := read(counted, db.Config.GatewayName)
		require.NoError(t, err)

		return len(list), counted.queries
	}

	addPartner(1)

	one, queriesOfOne := reading()
	require.Equal(t, 1, one)
	require.Positive(t, queriesOfOne)

	for index := 2; index <= 12; index++ {
		addPartner(index)
	}

	twelve, queriesOfTwelve := reading()
	require.Equal(t, 12, twelve)
	assert.Equal(t, queriesOfOne, queriesOfTwelve)
}
