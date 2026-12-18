package backend

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// inputTag is an input element of a template, its attributes in any order,
// on as many lines as they take, with any expression between braces;
// searchType marks a search field.
var (
	inputTag   = regexp.MustCompile(`(?s)<input\b(?:[^>{]|\{[^}]*\})*>`)
	searchType = regexp.MustCompile(`\btype="search"`)
)

// searchInputs gives the search fields of a template.
func searchInputs(content string) []string {
	var out []string

	for _, tag := range inputTag.FindAllString(content, -1) {
		if searchType.MatchString(tag) {
			out = append(out, tag)
		}
	}

	return out
}

// Every search field of a list takes the bound of the search as its maximum
// length, so that the browser stops where the server cuts.
func TestSearchFieldsAreBounded(t *testing.T) {
	t.Parallel()

	reordered := "<input name=\"q\"\n\ttype=\"search\" value={ d.Q }/>"
	assert.Equal(t, []string{reordered}, searchInputs("<p>"+reordered+"</p>"),
		"a field is found whatever the order and the lines of its attributes")

	compared := `<input autofocus?={ d.Count > 0 } type="search"/>`
	assert.Equal(t, []string{compared}, searchInputs("<p>"+compared+"</p>"),
		"and whatever the expressions of its attributes")

	templates, err := filepath.Glob(filepath.Join("handlers", "*", "*.templ"))
	require.NoError(t, err)
	require.NotEmpty(t, templates)

	fields := 0

	for _, path := range templates {
		content, readErr := os.ReadFile(path)
		require.NoError(t, readErr)

		for _, tag := range searchInputs(string(content)) {
			fields++

			assert.Containsf(t, tag, `maxlength={ liststate.MaxValueLength }`,
				"%s: the search field does not take the bound of the search: %s", path, tag)
		}
	}

	assert.GreaterOrEqual(t, fields, 15, "the search fields of the lists")
}
