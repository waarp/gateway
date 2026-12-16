package rest

import (
	"encoding/json"
	"net/http"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/rest/api"
	"code.waarp.fr/apps/gateway/gateway/pkg/backup"
	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/log"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils"
)

const (
	UpdateconfTargetsHeader = "Targets"
	UpdateconfRestartHeader = "Restart"
	UpdateconfResetHeader   = "Reset"
	UpdateconfDryRunHeader  = "Dry-Run"

	jsonFormat = "application/json"
	yamlFormat = "application/yaml"
	targetAll  = "all"
)

type importFile struct{ *http.Request }

func (i *importFile) Read(b []byte) (int, error) {
	return i.Body.Read(b) //nolint:wrapcheck //wrapping adds nothing here
}

func (i *importFile) Name() string {
	switch i.Header.Get("Content-Type") {
	case yamlFormat:
		return "import.yaml"
	case jsonFormat:
		return "import.json"
	default:
		return "import.json"
	}
}

func isHeaderSet(r *http.Request, header string) bool {
	return utils.EqualFold(r.Header.Get(header), "true", "yes", "1")
}

func updateconf(logger *log.Logger, db *database.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		file := &importFile{r}
		data, warnings, dataErr := backup.ParseData(file)
		if handleError(w, logger, dataErr) {
			return
		}

		targets := r.Header[UpdateconfTargetsHeader]
		if len(targets) == 0 {
			targets = []string{targetAll}
		}

		warnings = warnings.For(targets)
		warnings.Log(logger)

		isDry := isHeaderSet(r, UpdateconfDryRunHeader)
		withReset := isHeaderSet(r, UpdateconfResetHeader)
		withRestart := isHeaderSet(r, UpdateconfRestartHeader)

		if err := backup.Import(db, logger, data, targets, isDry, withReset,
			withRestart); handleError(w, logger, err) {
			return
		}

		// The warnings are the only body of the response: without any, it
		// stays as it has always been.
		if len(warnings) == 0 {
			w.WriteHeader(http.StatusCreated)

			return
		}

		w.Header().Set("Content-Type", jsonFormat)
		w.WriteHeader(http.StatusCreated)

		if err := json.NewEncoder(w).Encode(importResult(warnings)); err != nil {
			logger.Warningf("Failed to send the warnings of the import: %v", err)
		}
	}
}

func importResult(warnings backup.ConfWarnings) api.OutImportResult {
	result := api.OutImportResult{Warnings: make([]api.OutImportWarning, len(warnings))}

	for i, warning := range warnings {
		result.Warnings[i] = api.OutImportWarning{
			Reason: warning.Reason, Target: warning.Target, Kind: warning.Kind,
			Owner: warning.Owner, Parent: warning.Parent, Entry: warning.Entry,
			Message: warning.String(),
		}
	}

	return result
}

type exportFile struct {
	r *http.Request
	http.ResponseWriter
}

func (i *exportFile) setFormat() {
	switch i.r.Header.Get("Accept") {
	case yamlFormat:
		i.Header().Set("Content-Type", yamlFormat)
	case jsonFormat:
		i.Header().Set("Content-Type", jsonFormat)
	default:
		i.Header().Set("Content-Type", jsonFormat)
	}
}

func (i *exportFile) Name() string {
	switch i.r.Header.Get("Accept") {
	case yamlFormat:
		return "export.yaml"
	case jsonFormat:
		return "export.json"
	default:
		return "export.json"
	}
}

func exportconf(logger *log.Logger, db *database.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		targets := r.Header[UpdateconfTargetsHeader]
		if len(targets) == 0 {
			targets = []string{targetAll}
		}

		f := &exportFile{r, w}
		f.setFormat()

		if err := backup.Export(db, logger, f, targets); handleError(w, logger, err) {
			return
		}

		w.WriteHeader(http.StatusOK)
	}
}
