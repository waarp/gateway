package migrations

import (
	"fmt"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testVer0_18_1RepairRetryFactors(t *testing.T, eng *testEngine) Change {
	mig := Migrations[69]

	// factors reads the growth factor of each row of a table, by id.
	factors := func(tb testing.TB, table string) map[int64]float64 {
		tb.Helper()

		rows, err := eng.DB.Query("SELECT id, retry_increment_factor FROM " + table)
		require.NoError(tb, err)

		defer rows.Close()

		read := map[int64]float64{}

		for rows.Next() {
			var (
				id     int64
				factor float64
			)

			require.NoError(tb, rows.Scan(&id, &factor))
			read[id] = factor
		}

		require.NoError(tb, rows.Err())

		return read
	}

	// taskArgs reads the arguments of each task of the rule, by rank.
	taskArgs := func(tb testing.TB) map[int64]jsonObj {
		tb.Helper()

		rows, err := eng.DB.Query("SELECT rank, args FROM tasks")
		require.NoError(tb, err)

		defer rows.Close()

		read := map[int64]jsonObj{}

		for rows.Next() {
			var (
				rank int64
				args jsonObj
			)

			require.NoError(tb, rows.Scan(&rank, &args))
			read[rank] = args
		}

		require.NoError(tb, rows.Err())

		return read
	}

	t.Run("When applying the 0.18.1 repair of the retry factors", func(t *testing.T) {
		eng.NoError(t, `INSERT INTO rules(id, name, is_send, path) VALUES (1, 'push', TRUE, '/push')`)
		eng.NoError(t, `INSERT INTO local_agents(id,owner,name,protocol,address)
			VALUES (10, 'gw', 'sftp_serv', 'sftp', '1.1.1.1:1111')`)
		eng.NoError(t, `INSERT INTO local_accounts(id,local_agent_id,login) VALUES (100, 10, 'toto')`)

		// The factors a 0.18.0 gateway may hold. MySQL refuses a factor that
		// is not a finite number, SQLite turns a NaN into a NULL its column
		// refuses: PostgreSQL alone stores all three.
		bad := map[int64]float64{2: math.Inf(1), 3: math.Inf(-1)}
		if eng.Dialect == PostgreSQL {
			bad[4] = math.NaN()
		}

		if eng.Dialect == MySQL {
			bad = map[int64]float64{}
		}

		eng.NoError(t, `INSERT INTO clients(id, owner, name, protocol, retry_increment_factor)
			VALUES (1, 'gw', 'kept', 'sftp', 2.5)`)
		eng.NoError(t, `INSERT INTO transfers(id, owner, remote_transfer_id, rule_id, local_account_id,
				src_filename, dest_filename, retry_increment_factor)
			VALUES (1, 'gw', 'r1', 1, 100, '/src/1', '/dst/1', 2.5)`)

		for id, factor := range bad {
			eng.NoError(t, `INSERT INTO clients(id, owner, name, protocol, retry_increment_factor)
				VALUES (?, 'gw', ?, 'sftp', ?)`, id, fmt.Sprintf("bad%d", id), factor)
			eng.NoError(t, `INSERT INTO transfers(id, owner, remote_transfer_id, rule_id, local_account_id,
					src_filename, dest_filename, retry_increment_factor)
				VALUES (?, 'gw', ?, 1, 100, '/src', '/dst', ?)`, id, fmt.Sprintf("r%d", id), factor)
		}

		eng.NoError(t, `INSERT INTO tasks(rule_id, chain, rank, type, args) VALUES
			(1, 'POST', 0, 'TRANSFER', '{"file":"a","retryIncrementFactor":"1e39"}'),
			(1, 'POST', 1, 'TRANSFER', '{"file":"b","retryIncrementFactor":"inf"}'),
			(1, 'POST', 2, 'TRANSFER', '{"file":"c","retryIncrementFactor":"nan"}'),
			(1, 'POST', 3, 'TRANSFER', '{"file":"d","retryIncrementFactor":"-1e39"}'),
			(1, 'POST', 4, 'TRANSFER', '{"file":"e","retryIncrementFactor":"1.5"}'),
			(1, 'POST', 5, 'TRANSFER', '{"file":"f","retryIncrementFactor":"#FACTOR#"}'),
			(1, 'POST', 6, 'TRANSFER', '{"file":"g"}'),
			(1, 'POST', 7, 'COPY', '{"path":"h","retryIncrementFactor":"inf"}')`)

		t.Cleanup(func() {
			eng.NoError(t, `DELETE FROM tasks`)
			eng.NoError(t, `DELETE FROM transfers`)
			eng.NoError(t, `DELETE FROM clients`)
			eng.NoError(t, `DELETE FROM local_accounts`)
			eng.NoError(t, `DELETE FROM local_agents`)
			eng.NoError(t, `DELETE FROM rules`)
		})

		require.NoError(t, eng.Upgrade(mig), "The migration should not fail")

		// The repaired factor keeps the schedule: the wait was capped at the
		// largest 32-bit value either way; a NaN, which gave no wait, gives
		// a constant one.
		want := map[int64]float64{1: 2.5}
		for id, factor := range bad {
			switch {
			case math.IsNaN(factor):
				want[id] = 1
			case factor > 0:
				want[id] = math.MaxFloat32
			default:
				want[id] = -math.MaxFloat32
			}
		}

		t.Run("Then the factors of the clients should be finite numbers", func(t *testing.T) {
			assert.Equal(t, want, factors(t, "clients"))
		})

		t.Run("Then the factors of the transfers should be finite numbers", func(t *testing.T) {
			assert.Equal(t, want, factors(t, "transfers"))
		})

		t.Run("Then the factors of the TRANSFER tasks should be finite numbers in 32 bits", func(t *testing.T) {
			args := taskArgs(t)

			assert.Equal(t, jsonObj{"file": "a", "retryIncrementFactor": "3.4028234663852886e+38"}, args[0])
			assert.Equal(t, jsonObj{"file": "b", "retryIncrementFactor": "3.4028234663852886e+38"}, args[1])
			assert.Equal(t, jsonObj{"file": "c", "retryIncrementFactor": "1"}, args[2])
			assert.Equal(t, jsonObj{"file": "d", "retryIncrementFactor": "-3.4028234663852886e+38"}, args[3])
			assert.Equal(t, jsonObj{"file": "e", "retryIncrementFactor": "1.5"}, args[4], "a finite factor is kept")
			assert.Equal(t, jsonObj{"file": "f", "retryIncrementFactor": "#FACTOR#"}, args[5],
				"what is not a number is left to the task, which refuses it already")
			assert.Equal(t, jsonObj{"file": "g"}, args[6], "no factor, none added")
			assert.Equal(t, jsonObj{"path": "h", "retryIncrementFactor": "inf"}, args[7], "another type of task is left alone")
		})
	})

	return mig
}
