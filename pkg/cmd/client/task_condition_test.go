package wg

import (
	"testing"

	"github.com/mattn/go-colorable"
	"github.com/stretchr/testify/assert"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/rest/api"
)

func TestTaskIsDisplayedWithItsCondition(t *testing.T) {
	t.Parallel()

	w := newTestOutput()
	displayTaskChain(colorable.NewNonColorable(w), "Post tasks", []*api.Task{
		{Type: "DELETE", Condition: `glob(#TRUEFILENAME#, "*.tmp")`},
		{Type: "MOVE", Args: map[string]string{"path": "done"}},
	})

	assert.Equal(t, `  -Post tasks:
    -Task #1 "DELETE"
      -Condition: glob(#TRUEFILENAME#, "*.tmp")
    -Task #2 "MOVE" with args:
      -path: done
`, w.String())
}
