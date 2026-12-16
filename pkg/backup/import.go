// Package backup provides two methods to generate export of the database for
// backup or migration purpose, and to import a previous dump in order to
// restore the database.
package backup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/goccy/go-yaml"

	"code.waarp.fr/apps/gateway/gateway/pkg/backup/file"
	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/log"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/tasks"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils"
)

var errDry = database.NewValidationError("dry run")

//nolint:gochecknoinits //init is needed here
func init() {
	tasks.ImportData = func(db database.Access, logger *log.Logger, file *tasks.UpdateconfFile) error {
		data, warns, err := ParseData(file)
		if err != nil {
			return err
		}

		warns.Log(logger)

		return Import(db, logger, data, []string{"all"}, false, false, false)
	}
}

// ImportData reads the content of the reader r, parses it as json and imports
// the subsets specified in targets.
// If dry is true, then the data is not really imported, but a simulation of
// the import is performed.
//
// Possible values for targets are 'rules' for the transfer rules, 'servers' for
// local servers and accounts, 'partners' for remote partners and accounts, or
// 'all' for all data.
//
// The reset parameter states whether the database should be reset before
// importing. A value of 1 means 'reset', a value of 2 means
// 'reset with no confirmation prompt', and any other value means 'no reset'.
//
// It returns the warnings of the imported subsets: the entries the import
// left aside, and those it took with a reservation.
func ImportData(db *database.DB, r importFile, targets []string, dry, reset bool) (ConfWarnings, error) {
	data, warns, err := ParseData(r)
	if err != nil {
		return nil, err
	}

	warns = warns.For(targets)
	logger := logging.NewLogger("import")
	warns.Log(logger)

	if impErr := Import(db, logger, data, targets, dry, reset, false); impErr != nil {
		return nil, impErr
	}

	return warns, nil
}

func ParseData(r importFile) (*file.Data, ConfWarnings, error) {
	var data file.Data
	if err := deserializeFile(r, &data); err != nil {
		return nil, nil, err
	}

	if err := preprocessImport(&data); err != nil {
		return nil, nil, err
	}

	return &data, collectWarnings(&data, time.Now()), nil
}

//nolint:gocognit,gocyclo,cyclop,funlen //function cannot realistically be split
func Import(db database.Access, logger *log.Logger, data *file.Data, targets []string,
	dry, reset, startServices bool,
) error {
	const timeout = 10 * time.Minute

	if err := db.TransactionWithTimeout(timeout, func(ses *database.Session) error {
		if utils.ContainsOneOf(targets, "authorities", "all") {
			if err := importAuthorities(logger, ses, data.Authorities, reset); err != nil {
				return err
			}
		}

		if utils.ContainsOneOf(targets, "clouds", "all") {
			if err := importCloud(logger, ses, data.Clouds, reset); err != nil {
				return err
			}
		}

		if utils.ContainsOneOf(targets, "clients", "all") {
			if err := importClients(logger, ses, data.Clients, reset, startServices); err != nil {
				return err
			}
		}

		if utils.ContainsOneOf(targets, "partners", "all") {
			if err := importRemoteAgents(logger, ses, data.Remotes, reset); err != nil {
				return err
			}
		}

		if utils.ContainsOneOf(targets, "servers", "all") {
			if err := importLocalAgents(logger, ses, data.Locals, reset, startServices); err != nil {
				return err
			}
		}

		if utils.ContainsOneOf(targets, "keys", "all") {
			if err := importCryptoKeys(logger, ses, data.CryptoKeys, reset); err != nil {
				return err
			}
		}

		if utils.ContainsOneOf(targets, "email", "all") {
			if err := importEmailConf(logger, ses, data.EmailConfig, reset); err != nil {
				return err
			}
		}

		if utils.ContainsOneOf(targets, "rules", "all") {
			if err := importRules(logger, ses, data.Rules, reset); err != nil {
				return err
			}
		}

		if utils.ContainsOneOf(targets, "users", "all") {
			if err := importUsers(logger, ses, data.Users, reset); err != nil {
				return err
			}
		}

		if utils.ContainsOneOf(targets, "snmp", "all") {
			if err := importSNMPConfig(logger, ses, data.SNMPConfig, reset, startServices); err != nil {
				return err
			}
		}

		if utils.ContainsOneOf(targets, "filewatchers", "all") {
			if err := importFilewatchers(logger, ses, data.Filewatchers, reset, startServices); err != nil {
				return err
			}
		}

		if dry {
			return errDry
		}

		return nil
	}); err != nil {
		if dry && errors.Is(err, errDry) {
			return nil
		}

		return fmt.Errorf("cannot import file: %w", err)
	}

	return nil
}

func ImportHistory(db *database.DB, r io.Reader, dry bool) error {
	tErr := db.Transaction(func(ses *database.Session) error {
		if err := ses.DeleteAll(&model.HistoryEntry{}).Run(); err != nil {
			return fmt.Errorf("failed to purge history table: %w", err)
		}

		if err := ses.DeleteAll(&model.Transfer{}).Run(); err != nil {
			return fmt.Errorf("failed to purge transfers table: %w", err)
		}

		maxID, impErr := importHistory(ses, r)
		if impErr != nil {
			return impErr
		}

		// We advance the transfer ID auto-increment to the highest value imported
		// to avoid ID conflicts with new future transfers.
		// We don't advance the auto-increment when doing a dry run because it's
		// useless, and it causes problems with MySQL because it auto-commits the
		// transaction.
		if !dry {
			if err := ses.AdvanceIncrement(&model.Transfer{}, maxID); err != nil {
				return fmt.Errorf("cannot advance increment of transfers table: %w", err)
			}
		}

		if dry {
			return errDry
		}

		return nil
	})

	if tErr != nil {
		if dry && errors.Is(tErr, errDry) {
			return nil
		}

		return fmt.Errorf("cannot import file: %w", tErr)
	}

	return nil
}

type importFile interface {
	io.Reader
	Name() string
}

func deserializeFile(f importFile, data *file.Data) error {
	var decErr error

	ext := filepath.Ext(f.Name())
	switch ext {
	case ".yaml", ".yml":
		decoder := yaml.NewDecoder(f)
		decErr = decoder.Decode(data)
	default:
		decoder := json.NewDecoder(f)
		decErr = decoder.Decode(&data)
	}

	if decErr != nil {
		return fmt.Errorf("failed to deserialize file %q: %w", f.Name(), decErr)
	}

	return nil
}
