package locale_test

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/locale"
)

// The messages of the refusals are read once per process: every route
// protected by a right shares them instead of reading the file again.
func TestErrorMessagesAreReadOnce(t *testing.T) {
	t.Parallel()

	first, second := locale.ErrorMessages(), locale.ErrorMessages()
	require.NotEmpty(t, first)
	assert.Equal(t, reflect.ValueOf(first).Pointer(), reflect.ValueOf(second).Pointer(),
		"the second call returns the messages of the first one")
}
