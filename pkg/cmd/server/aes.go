package wgd

import (
	"crypto/cipher"
	"fmt"

	"code.waarp.fr/apps/gateway/gateway/pkg/conf"
	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/authentication/auth"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/modules/r66"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/modules/sftp"
	"code.waarp.fr/apps/gateway/gateway/pkg/snmp"
	parse "code.waarp.fr/apps/gateway/gateway/pkg/tk/config"
)

type ChangeAESPassphrase struct {
	ConfigFile string `short:"c" long:"config" description:"The configuration file to use"`
	NewFile    string `short:"f" long:"file" description:"The file containing the new AES passphrase"`
}

func (c *ChangeAESPassphrase) Execute([]string) error {
	db, _, initErr := initImportExport(c.ConfigFile, nil)
	if initErr != nil {
		return initErr
	}

	return c.Run(db)
}

func (c *ChangeAESPassphrase) Run(db *database.DB) error {
	newAEAD, gcmErr := database.NewAEAD(c.NewFile)
	if gcmErr != nil {
		return fmt.Errorf("failed to load the AES passphrase file: %w", gcmErr)
	}

	serverConfig := conf.ServerConfig{}
	parser, parsErr := parse.NewParser(&serverConfig)
	if parsErr != nil {
		return fmt.Errorf("failed to initialize the config parser: %w", parsErr)
	}

	if err := changeAgentsAESPassphrase(db, newAEAD); err != nil {
		return err
	}

	db.Config.Database.AESPassphrase = c.NewFile
	serverConfig = *db.Config

	if err := parser.WriteFile(c.ConfigFile); err != nil {
		return fmt.Errorf("failed to update the configuration file: %w", err)
	}

	return nil
}

type serializer interface {
	Serialize(database.Access) error
	Deserialize(database.ReadAccess) error
}

type noHookObject[T database.UpdateBean] struct {
	Obj T `gorm:"embedded"`
}

func (o noHookObject[T]) GetID() int64                         { return o.Obj.GetID() }
func (o noHookObject[T]) TableName() string                    { return o.Obj.TableName() }
func (o noHookObject[T]) Appellation() string                  { return o.Obj.Appellation() }
func (o noHookObject[T]) AfterInsert(db database.Access) error { return o.AfterRead(db) }
func (o noHookObject[T]) AfterUpdate(db database.Access) error { return o.AfterRead(db) }

func (o noHookObject[T]) AfterRead(db database.ReadAccess) error {
	if ser, isSer := any(o.Obj).(serializer); isSer {
		//nolint:wrapcheck //wrapping adds nothing here
		return ser.Deserialize(db)
	}

	return nil
}

func (o noHookObject[T]) BeforeWrite(db database.Access) error {
	if ser, isSer := any(o.Obj).(serializer); isSer {
		//nolint:wrapcheck //wrapping adds nothing here
		return ser.Serialize(db)
	}

	return nil
}

type slice[T database.UpdateBean] = database.Slice[noHookObject[T]]

func changeAgentsAESPassphrase(db *database.DB, newAEAD cipher.AEAD) error {
	owner := db.Config.GatewayName

	var servers slice[*model.LocalAgent]
	if err := db.Select(&servers).In("protocol", r66.R66, r66.R66TLS).Run(); err != nil {
		return fmt.Errorf("failed to retrieve the R66 servers: %w", err)
	}

	var creds slice[*model.Credential]
	if err := db.Select(&creds).Where(`
		local_agent_id IN (SELECT id FROM local_agents WHERE owner=?) OR
		remote_agent_id IN (SELECT id FROM remote_agents WHERE owner=?) OR
		local_account_id IN (SELECT id FROM local_accounts WHERE 
			local_agent_id IN (SELECT id FROM local_agents WHERE owner=?)) OR
		remote_account_id IN (SELECT id FROM remote_accounts WHERE
			remote_agent_id IN (SELECT id FROM remote_agents WHERE owner=?))`,
		owner, owner, owner, owner).
		In("type", auth.Password, auth.TLSCertificate, sftp.AuthSSHPrivateKey).Run(); err != nil {
		return fmt.Errorf("failed to retrieve the credentials: %w", err)
	}

	var clouds slice[*model.CloudInstance]
	if err := db.Select(&clouds).Where("secret<>''").Run(); err != nil {
		return fmt.Errorf("failed to retrieve the cloud instances: %w", err)
	}

	var snmpMonitors slice[*snmp.MonitorConfig]
	if err := db.Select(&snmpMonitors).Where(`snmp_v3_auth_passphrase<>'' 
		OR snmp_v3_priv_passphrase<>''`).Run(); err != nil {
		return fmt.Errorf("failed to retrieve the SNMP monitors: %w", err)
	}

	var snmpServers slice[*snmp.ServerConfig]
	if err := db.Select(&snmpServers).Run(); err != nil {
		return fmt.Errorf("failed to retrieve the SNMP server: %w", err)
	}

	db.ChangeAEAD(newAEAD)

	//nolint:wrapcheck //wrapping adds nothing here
	return db.Transaction(func(db *database.Session) error {
		for _, server := range servers {
			if err := db.Update(server).Run(); err != nil {
				return fmt.Errorf("failed to update the R66 server %q: %w", server.Obj.Name, err)
			}
		}

		for _, cred := range creds {
			if err := db.Update(cred).Run(); err != nil {
				return fmt.Errorf("failed to update the credential %q: %w", cred.Obj.Name, err)
			}
		}

		for _, cloud := range clouds {
			if err := db.Update(cloud).Run(); err != nil {
				return fmt.Errorf("failed to update the cloud instance %q: %w", cloud.Obj.Name, err)
			}
		}

		for _, monitor := range snmpMonitors {
			if err := db.Update(monitor).Run(); err != nil {
				return fmt.Errorf("failed to update the SNMP monitor %q: %w", monitor.Obj.Name, err)
			}
		}

		for _, server := range snmpServers {
			if err := db.Update(server).Run(); err != nil {
				return fmt.Errorf("failed to update the SNMP server: %w", err)
			}
		}

		return nil
	})
}
