package wgd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/logtest"
)

// The command says what the import left aside or took with a reservation on
// its own output, whatever its verbosity, simulated or not: the log of the
// server is not read when the gateway is stopped.
func TestImportCommandReportsItsWarnings(t *testing.T) {
	t.Parallel()

	source := filepath.Join(t.TempDir(), "import.json")
	require.NoError(t, os.WriteFile(source, []byte(`{"locals": [{
		"name": "server", "protocol": "`+testProtocol+`", "address": "localhost:1",
		"credentials": [{"type": "password", "value": ""}]
	}]}`), 0o600))

	for _, dry := range []bool{true, false} {
		out := &bytes.Buffer{}
		cmd := &ImportCommand{File: source, Target: []string{"all"}, Dry: dry}

		require.NoError(t, cmd.Run(dbtest.TestDatabase(t), logtest.GetTestLogger(t), out))
		assert.Equal(t, "Warning: Importing server \"server\" with an explicitly empty password. "+
			"This is a potential security issue and should be avoided if possible.\n"+
			"Import successful, with 1 warning.\n", out.String())
	}

	t.Run("a category without warning", func(t *testing.T) {
		t.Parallel()

		out := &bytes.Buffer{}
		cmd := &ImportCommand{File: source, Target: []string{"rules"}}

		require.NoError(t, cmd.Run(dbtest.TestDatabase(t), logtest.GetTestLogger(t), out))
		assert.Equal(t, "Import successful.\n", out.String())
	})
}
