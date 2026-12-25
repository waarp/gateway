package locale_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/exp/collection/set"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/locale"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/webfs"
)

// Every key of the catalogue, the kit's common strings included, has a text
// in every language: the language files carry the same keys.
func TestCatalogIsComplete(t *testing.T) {
	t.Parallel()

	catalog, err := locale.LoadCatalog()
	require.NoError(t, err)
	require.NotEmpty(t, catalog)

	for _, key := range catalog.Keys() {
		for _, lang := range locale.Languages() {
			assert.NotEmptyf(t, catalog[key][lang], "key %q has no %s text", key, lang)
		}
	}
}

// The handlers load the catalogue once per process: every call returns the same
// catalogue instead of parsing the language files again.
func TestMustLoadCatalogLoadsOnce(t *testing.T) {
	t.Parallel()

	first, second := locale.MustLoadCatalog(), locale.MustLoadCatalog()
	require.NotEmpty(t, first)
	assert.Equal(t, reflect.ValueOf(first).Pointer(), reflect.ValueOf(second).Pointer(),
		"the second call returns the catalogue of the first one")
}

// Every key called by a template exists in the catalogue, and every key of the
// product catalogue is used by a template or a handler: no orphan.
func TestCatalogMatchesTemplates(t *testing.T) {
	t.Parallel()

	catalog, err := locale.LoadCatalog()
	require.NoError(t, err)

	raw, err := fs.ReadFile(webfs.WebFS, locale.CatalogDir+"/fr.yaml")
	require.NoError(t, err)

	product, err := locale.ParseLanguage(raw)
	require.NoError(t, err)

	templates := readAll(t, webfs.WebFS, "*.gohtml", "*/*.gohtml", "*/*/*.gohtml")
	components := readSources(t, "..", ".templ")
	sources := readSources(t, "..", ".go")

	call := regexp.MustCompile(`\bt "([A-Za-z0-9_.]+)"`)
	for name, content := range templates {
		for _, match := range call.FindAllStringSubmatch(content, -1) {
			assert.Truef(t, catalog.Has(match[1]), "%s calls key %q, missing from the catalogue", name, match[1])
		}
	}

	// A component translates with gui.T(ctx, "key", ...).
	componentCall := regexp.MustCompile(`\bT\(ctx, "([A-Za-z0-9_.]+)"`)
	for name, content := range components {
		for _, match := range componentCall.FindAllStringSubmatch(content, -1) {
			assert.Truef(t, catalog.Has(match[1]), "%s calls key %q, missing from the catalogue", name, match[1])
		}
	}

	templates = append(templates, components...)

	literal := regexp.MustCompile(`"([A-Za-z0-9_.]+\.?)"`)
	used, prefixes := set.Of[string](), set.Of[string]()

	for _, content := range append(templates, sources...) {
		for _, match := range literal.FindAllStringSubmatch(content, -1) {
			if strings.HasSuffix(match[1], ".") {
				prefixes.Insert(match[1])
			} else {
				used.Insert(match[1])
			}
		}
	}

	for key := range product {
		assert.Truef(t, used.Contains(key) || hasPrefix(key, prefixes),
			"key %q is used by no template nor handler", key)
	}
}

func hasPrefix(key string, prefixes set.Set[string]) bool {
	for prefix := range prefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}

	return false
}

func readAll(t *testing.T, fsys fs.FS, patterns ...string) []string {
	t.Helper()

	var contents []string

	for _, pattern := range patterns {
		names, err := fs.Glob(fsys, pattern)
		require.NoError(t, err)

		for _, name := range names {
			data, err := fs.ReadFile(fsys, name)
			require.NoError(t, err)

			contents = append(contents, string(data))
		}
	}

	return contents
}

// readSources reads the files of the extension under the root: the Go
// sources without the tests and the generated code, or the templ components.
func readSources(t *testing.T, root, ext string) []string {
	t.Helper()

	var contents []string

	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ext) ||
			strings.HasSuffix(path, "_test.go") || strings.HasSuffix(path, "_templ.go") {
			return err
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		contents = append(contents, string(data))

		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, contents)

	return contents
}

func TestTranslator(t *testing.T) {
	t.Parallel()

	french, err := locale.ParseLanguage([]byte("services:\n  live: \"Actualisé à {time} · toutes les {seconds} s\"\n"))
	require.NoError(t, err)

	english, err := locale.ParseLanguage([]byte("services:\n  live: \"Updated at {time}\"\n"))
	require.NoError(t, err)

	catalog := locale.Catalog{}
	require.NoError(t, catalog.Add("fr", french))
	require.NoError(t, catalog.Add("en", english))

	assert.Equal(t, "Actualisé à 10:41:03 · toutes les 10 s",
		catalog.Translator("fr")("services.live", "time", "10:41:03", "seconds", 10))
	assert.Equal(t, "Updated at {time}", catalog.Translator("en")("services.live"),
		"a parameter that is not given stays as a placeholder")
	assert.Equal(t, "¿services.missing?", catalog.Translator("fr")("services.missing"))
	assert.True(t, catalog.Has("services.live"))
	assert.False(t, catalog.Has("services"), "a section is not an entry")
}

func TestParseLanguageErrors(t *testing.T) {
	t.Parallel()

	_, err := locale.ParseLanguage([]byte("services:\n  title: 10\n"))
	require.ErrorIs(t, err, locale.ErrCatalogEntry, "a number is not a text")

	_, err = locale.ParseLanguage([]byte("services:\n  title: [a, b]\n"))
	require.ErrorIs(t, err, locale.ErrCatalogEntry, "a list is not a text")

	texts, err := locale.ParseLanguage([]byte("nav:\n  home: Accueil\n"))
	require.NoError(t, err)

	catalog := locale.Catalog{}
	require.NoError(t, catalog.Add("fr", texts))
	require.ErrorIs(t, catalog.Add("fr", texts), locale.ErrCatalogDuplicate)
	require.NoError(t, catalog.Add("en", map[string]string{"nav.home": "Home"}))
	assert.True(t, catalog.Has("nav.home"))
}
