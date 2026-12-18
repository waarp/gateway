package common

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The language switcher reloads the current page in the chosen language,
// with its address when it is bounded as an origin is, alone otherwise: the
// header does not grow with the address asked.
func TestLanguagesCarryABoundedAddress(t *testing.T) {
	t.Parallel()

	r := httptest.NewRequest(http.MethodGet, "/webui/partners?q=srv&page=2", nil)
	switcher := languages(r, "fr")
	require.Len(t, switcher, 2)
	assert.Equal(t, "/webui/partners?language=fr&page=2&q=srv", switcher[0].URL)
	assert.Equal(t, "/webui/partners?language=en&page=2&q=srv", switcher[1].URL)

	r = httptest.NewRequest(http.MethodGet, "/webui/partners?q="+strings.Repeat("x", MaxOriginLength), nil)
	for _, language := range languages(r, "fr") {
		assert.Equal(t, "/webui/partners?language="+language.Code, language.URL, "an address too long is not carried")
	}
}
