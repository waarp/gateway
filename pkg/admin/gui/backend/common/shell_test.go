package common_test

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/common"
)

// Every screen builds its own shell at initialisation: the shells share one
// translation catalogue, loaded once for the whole web interface.
func TestShellsShareTheCatalog(t *testing.T) {
	t.Parallel()

	first, second := common.NewShell().Catalog(), common.NewShell().Catalog()
	require.NotEmpty(t, first)
	assert.Equal(t, reflect.ValueOf(first).Pointer(), reflect.ValueOf(second).Pointer(),
		"the second shell uses the catalogue of the first one")
}
