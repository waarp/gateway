package migrations

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testVer0_19_0AddTaskRunCondition(t *testing.T, eng *testEngine) Change {
	mig := Migrations[69]

	// readTask returns the task of the test as the database holds it.
	readTask := func(tb testing.TB) (typ, args string) {
		tb.Helper()

		require.NoError(tb, eng.DB.QueryRow(`SELECT type, args FROM tasks
			WHERE rule_id=1 AND chain='POST' AND rank=0`).Scan(&typ, &args))

		return typ, args
	}

	t.Run("When applying the 0.19.0 task run condition addition", func(t *testing.T) {
		eng.NoError(t, `INSERT INTO rules(id, name, is_send, path)
			VALUES (1, 'push', TRUE, '/push')`)
		eng.NoError(t, `INSERT INTO tasks(rule_id, chain, rank, type, args)
			VALUES (1, 'POST', 0, 'DELETE', '{}')`)

		t.Cleanup(func() {
			eng.NoError(t, `DELETE FROM tasks`)
			eng.NoError(t, `DELETE FROM rules`)
		})

		tableShouldNotHaveColumns(t, eng.DB, "tasks", "run_condition")

		require.NoError(t, eng.Upgrade(mig), "The migration should not fail")

		t.Run("Then it should have added the column", func(t *testing.T) {
			tableShouldHaveColumns(t, eng.DB, "tasks", "run_condition")
		})

		t.Run("Then the existing task should be kept, with no condition", func(t *testing.T) {
			typ, args := readTask(t)
			assert.Equal(t, "DELETE", typ)
			assert.JSONEq(t, "{}", args)

			var condition string

			require.NoError(t, eng.DB.QueryRow(`SELECT run_condition FROM tasks
				WHERE rule_id=1 AND chain='POST' AND rank=0`).Scan(&condition))
			assert.Empty(t, condition)
		})

		t.Run("When reverting the migration", func(t *testing.T) {
			require.NoError(t, eng.Downgrade(mig), "Reverting the migration should not fail")

			t.Run("Then it should have dropped the column", func(t *testing.T) {
				tableShouldNotHaveColumns(t, eng.DB, "tasks", "run_condition")
			})

			t.Run("Then the existing task should be kept", func(t *testing.T) {
				typ, args := readTask(t)
				assert.Equal(t, "DELETE", typ)
				assert.JSONEq(t, "{}", args)
			})
		})
	})

	return mig
}
