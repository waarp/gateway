package model

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
)

// notFinite are the factors the JSON of the API and of the export cannot write.
//
//nolint:gochecknoglobals // shared by the tests of the file
var notFinite = map[string]float32{
	"+Inf": float32(math.Inf(1)), "-Inf": float32(math.Inf(-1)), "NaN": float32(math.NaN()),
}

func TestRetryFactorFits(t *testing.T) {
	t.Parallel()

	for _, factor := range []float64{1, 0.5, 0, -2, math.MaxFloat32} {
		assert.True(t, RetryFactorFits(factor), "%v is a finite number in 32 bits", factor)
	}

	for _, factor := range []float64{math.Inf(1), math.Inf(-1), math.NaN(), 1e39, -1e39} {
		assert.False(t, RetryFactorFits(factor), "%v is not a finite number in 32 bits", factor)
	}
}

func TestClientRefusesAFactorThatIsNotFinite(t *testing.T) {
	t.Parallel()

	db := dbtest.TestDatabase(t)

	for name, factor := range notFinite {
		client := &Client{
			Name: "cli", Protocol: testProtocol, NbOfAttempts: 3, FirstRetryDelay: 10,
			RetryIncrementFactor: factor,
		}

		err := db.Insert(client).Run()
		require.Error(t, err, name)
		assert.True(t, database.IsValidationError(err), "%s: %v", name, err)
		assert.ErrorContains(t, err, "retry increment factor", name)
	}

	client := &Client{
		Name: "cli", Protocol: testProtocol, NbOfAttempts: 3, FirstRetryDelay: 10,
		RetryIncrementFactor: math.MaxFloat32,
	}
	require.NoError(t, db.Insert(client).Run(), "the largest finite factor is kept")

	client.RetryIncrementFactor = float32(math.Inf(1))
	require.Error(t, db.Update(client).Run(), "an update is checked as well")
}

func TestTransferRefusesAFactorThatIsNotFinite(t *testing.T) {
	t.Parallel()

	db := dbtest.TestDatabase(t)

	client := &Client{
		Name: "cli", Protocol: testProtocol, NbOfAttempts: 3, FirstRetryDelay: 10, RetryIncrementFactor: 2,
	}
	require.NoError(t, db.Insert(client).Run())

	partner := &RemoteAgent{Name: "partner", Protocol: testProtocol, Address: types.Addr("localhost", 1)}
	require.NoError(t, db.Insert(partner).Run())

	account := &RemoteAccount{RemoteAgentID: partner.ID, Login: "login"}
	require.NoError(t, db.Insert(account).Run())

	rule := &Rule{Name: "push", IsSend: true, Path: "push"}
	require.NoError(t, db.Insert(rule).Run())

	transfer := func(factor float32) *Transfer {
		return &Transfer{
			RuleID: rule.ID, ClientID: client.NullableID(), RemoteAccountID: account.NullableID(),
			SrcFilename: "file", RetryIncrementFactor: factor,
		}
	}

	t.Run("Given a factor that is not finite", func(t *testing.T) {
		for name, factor := range notFinite {
			err := db.Insert(transfer(factor)).Run()
			require.Error(t, err, name)
			assert.True(t, database.IsValidationError(err), "%s: %v", name, err)
			assert.ErrorContains(t, err, "retry increment factor", name)
		}
	})

	t.Run("Given a factor inherited from a client that is not finite", func(t *testing.T) {
		require.NoError(t, db.Exec("UPDATE clients SET retry_increment_factor=? WHERE id=?",
			math.Inf(1), client.ID))
		t.Cleanup(func() {
			require.NoError(t, db.Exec("UPDATE clients SET retry_increment_factor=2 WHERE id=?", client.ID))
		})

		err := db.Insert(transfer(0)).Run()
		require.Error(t, err)
		assert.ErrorContains(t, err, "retry increment factor")
	})

	t.Run("Given a transfer already written with a factor that is not finite", func(t *testing.T) {
		trans := transfer(0)
		require.NoError(t, db.Insert(trans).Run())
		assert.InDelta(t, 2, trans.RetryIncrementFactor, 0, "the factor of the client")

		require.NoError(t, db.Exec("UPDATE transfers SET retry_increment_factor=? WHERE id=?",
			math.Inf(1), trans.ID))

		var stored Transfer
		require.NoError(t, db.Get(&stored, "id=?", trans.ID).Run())
		require.True(t, math.IsInf(float64(stored.RetryIncrementFactor), 1))

		stored.Progress = 10
		require.NoError(t, db.Update(&stored).Run(), "the pipeline keeps writing the transfer")
	})
}
