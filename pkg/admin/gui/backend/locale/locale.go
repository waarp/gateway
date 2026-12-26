package locale

import (
	"fmt"
	"io/fs"
	"net/http"
	"sync"

	"github.com/goccy/go-yaml"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/constants"
	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/webfs"
)

// errorsFile holds the messages of the refusals of the web interface, read
// through ErrorMessages.
const errorsFile = "errors.yaml"

type Dictionary map[string]string

type LocalizationData map[string]Dictionary

func MakeLocalText(language string, locData LocalizationData,
) map[string]string {
	dictionary := make(map[string]string)

	for key, value := range locData {
		dictionary[key] = value[language]
	}

	return dictionary
}

func parseLocalizationFile(filename string) LocalizationData {
	rawData, opErr := fs.ReadFile(webfs.WebFS, filename)
	if opErr != nil {
		panic(fmt.Sprintf("failed to read localization file %q: %v", filename, opErr))
	}

	var localizationData LocalizationData

	if err := yaml.Unmarshal(rawData, &localizationData); err != nil {
		panic(fmt.Sprintf("failed to unmarshal localization file %q: %v", filename, err))
	}

	return localizationData
}

// ErrorMessages returns the messages of the refusals of the web interface.
// They are read once per process and every route shares them, so they must
// only be read.
func ErrorMessages() LocalizationData { return sharedErrorMessages() }

// sharedErrorMessages reads the messages on its first call, then returns the
// same messages to every later call.
//
//nolint:gochecknoglobals // read once, shared by every route
var sharedErrorMessages = sync.OnceValue(func() LocalizationData {
	return parseLocalizationFile(errorsFile)
})

func GetLanguage(r *http.Request) string {
	//nolint:forcetypeassert //assertion always succeeds
	return r.Context().Value(constants.ContextLanguageKey).(string)
}
