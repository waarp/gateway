package backup

import (
	"fmt"

	"code.waarp.fr/apps/gateway/gateway/pkg/backup/file"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/log"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils"
)

type ConfWarnings []string

func (c *ConfWarnings) Add(msg string) { *c = append(*c, msg) }
func (c *ConfWarnings) Addf(msg string, args ...any) {
	*c = append(*c, fmt.Sprintf(msg, args...))
}

func (c *ConfWarnings) Log(logger *log.Logger) {
	for _, warn := range *c {
		logger.Warning(warn)
	}
}

func collectWarnings(data *file.Data) ConfWarnings {
	var w ConfWarnings
	logEmptyPasswords(data, &w)

	return w
}

func logEmptyPasswords(data *file.Data, w *ConfWarnings) {
	isEmptyPswd := func(pswd string) bool {
		return pswd == "" || utils.IsHashOf(pswd, "")
	}

	logPswd := func(creds []file.Credential, ownerFormat string, ownerArgs ...any) {
		ownerDesc := fmt.Sprintf(ownerFormat, ownerArgs...)
		for cred := range utils.ValuesPtr(creds) {
			if cred.Type == auth.Password && isEmptyPswd(cred.Value) {
				w.Addf("Importing %s with an explicitly empty password."+
					"This is a potential security issue and should be avoided if possible.",
					ownerDesc)

				return // an owner can only have one password, so no need to check further
			}
		}
	}

	for server := range utils.ValuesPtr(data.Locals) {
		logPswd(server.Credentials, "server %q", server.Name)
		for locAcc := range utils.ValuesPtr(server.Accounts) {
			logPswd(locAcc.Credentials, "local account %q on server %q", locAcc.Login, server.Name)
		}
	}

	for partner := range utils.ValuesPtr(data.Remotes) {
		logPswd(partner.Credentials, "partner %q", partner.Name)
		for remAcc := range utils.ValuesPtr(partner.Accounts) {
			logPswd(remAcc.Credentials, "remote account %q on partner %q", remAcc.Login, partner.Name)
		}
	}
}
