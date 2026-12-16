package rest

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/testhelpers"
)

// An import that has nothing to say answers 201 without a body.
func TestUpdateconfAnswersWithoutBody(t *testing.T) {
	t.Parallel()

	req := makeRequest(http.MethodPost, mkBody(t, map[string]any{
		"rules": []map[string]any{{"name": "test-rule", "isSend": false, "path": "/rule-path"}},
	}), updateconfAPIPath, "")

	w := httptest.NewRecorder()
	updateconf(testhelpers.GetTestLogger(t), dbtest.TestDatabase(t)).ServeHTTP(w, req)

	require.Equal(t, http.StatusCreated, w.Code)
	assert.Empty(t, w.Body.String())
	assert.Empty(t, w.Header().Get("Content-Type"))
}
