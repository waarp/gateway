package backup

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/backup/file"
	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/logtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
)

func TestTaskConditionIsExportedAndImported(t *testing.T) {
	t.Parallel()

	db := dbtest.TestDatabase(t)

	var logs bytes.Buffer

	logger := logtest.GetTestLogger(t, logtest.WithWriter(&logs))

	rule := &model.Rule{Name: "rule", IsSend: true, Path: "rule/send"}
	require.NoError(t, db.Insert(rule).Run())

	const condition = `glob(#TRUEFILENAME#, "*.tmp")`

	// Two tasks in a row, the first one alone with a condition: each keeps
	// its own.
	list := []file.Task{{Type: "DELETE", Condition: condition}, {Type: "DELETE"}}
	require.NoError(t, importRuleTasks(logger, db, list, rule, model.ChainPost))

	var stored model.Tasks

	require.NoError(t, db.Select(&stored).OrderBy("rank", true).Run())
	require.Len(t, stored, 2)
	assert.Equal(t, condition, stored[0].Condition)
	assert.Empty(t, stored[1].Condition, "the condition of a task is not carried to the next one")
	assert.NotContains(t, logs.String(), "condition")

	exported, err := exportRuleTasks(db, rule.ID, string(model.ChainPost))
	require.NoError(t, err)
	assert.Equal(t, list[0].Condition, exported[0].Condition)

	// A task without a condition is exported as before conditions existed.
	raw, err := json.Marshal(exported[1])
	require.NoError(t, err)
	assert.Equal(t, `{"type":"DELETE","args":{}}`, string(raw))

	// An import that knows nothing of the conditions replaces the chain:
	// the condition is lost, and the log says so.
	require.NoError(t, importRuleTasks(logger, db, []file.Task{{Type: "DELETE"}}, rule, model.ChainPost))

	stored = nil
	require.NoError(t, db.Select(&stored).Run())
	require.Len(t, stored, 1)
	assert.Empty(t, stored[0].Condition)
	assert.Contains(t, logs.String(), "WARNING")
	assert.Contains(t, logs.String(), `The import removes the condition of the POST task n°0 of rule "rule"`)

	// A condition that cannot be read is refused.
	err = importRuleTasks(logger, db, []file.Task{{Type: "DELETE", Condition: `#NOSUCHMARKER# == "a"`}},
		rule, model.ChainPost)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "#NOSUCHMARKER#")
}
