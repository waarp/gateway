package rest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/logtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/tasks"
)

func TestRuleTaskUnknownElement(t *testing.T) {
	t.Parallel()

	// SETUP
	db := dbtest.TestDatabase(t)
	logger := logtest.GetTestLogger(t)

	// REQUEST
	body := mkBody(t, map[string]any{
		"name":   "test_rule",
		"isSend": true,
		"preTasks": []map[string]any{{
			"type": tasks.Email,
			"args": map[string]string{
				"sender":     "unknown", // purposefully unknown sender
				"recipients": "foobar@example.com",
				"template":   "email_template",
			},
		}},
	})

	r := makeRequest(http.MethodPost, body, "/api/rules", "")
	w := httptest.NewRecorder()
	addRule(logger, db)(w, r)

	// CHECK RESPONSE
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestRuleTaskCondition(t *testing.T) {
	t.Parallel()

	db := dbtest.TestDatabase(t)
	logger := logtest.GetTestLogger(t)

	post := func(name, condition string) *httptest.ResponseRecorder {
		body := mkBody(t, map[string]any{
			"name":   name,
			"isSend": true,
			"postTasks": []map[string]any{
				{"type": tasks.Delete, "condition": condition},
				{"type": tasks.Delete},
			},
		})

		w := httptest.NewRecorder()
		addRule(logger, db)(w, makeRequest(http.MethodPost, body, "/api/rules", ""))

		return w
	}

	// A condition that cannot be read is refused when the rule is written.
	w := post("refused", `"#TRUEFILENAME#" == "a.csv"`)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "without quotes")
	assert.Equal(t, 1, strings.Count(w.Body.String(), "condition"), "the refusal is said once: %s", w.Body)

	w = post("conditional", `glob(#TRUEFILENAME#, "*.tmp")`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

	var stored model.Tasks

	require.NoError(t, db.Select(&stored).OrderBy("rank", true).Run())
	require.Len(t, stored, 2)
	assert.Equal(t, `glob(#TRUEFILENAME#, "*.tmp")`, stored[0].Condition)
	assert.Empty(t, stored[1].Condition)

	// The rule is given back with its conditions; a task without a
	// condition is written as it was before conditions existed.
	out := FromRuleTasks(stored)
	raw, err := json.Marshal(out)
	require.NoError(t, err)
	assert.JSONEq(t, `[{"type":"DELETE","condition":"glob(#TRUEFILENAME#, \"*.tmp\")"},{"type":"DELETE"}]`,
		string(raw))
	assert.Equal(t, `{"type":"DELETE"}`, string(raw[strings.LastIndex(string(raw), "{"):len(raw)-1]),
		"byte for byte")
}
