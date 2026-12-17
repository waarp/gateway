package backup

import (
	"testing"

	. "github.com/smartystreets/goconvey/convey"

	"code.waarp.fr/apps/gateway/gateway/pkg/backup/file"
	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
)

func TestImportClients(t *testing.T) {
	t.Parallel()

	target := []string{"clients"}

	Convey("Given a database", t, func(c C) {
		db := database.TestDatabase(c)

		Convey("Given a database with some client", func() {
			client := &model.Client{
				Name:         "client",
				Protocol:     testProtocol,
				LocalAddress: types.Addr("localhost", 1111),
			}
			So(db.Insert(client).Run(), ShouldBeNil)

			other := &model.Client{
				Name:         "other",
				Protocol:     testProtocol,
				LocalAddress: types.Addr("localhost", 2222),
			}
			So(db.Insert(other).Run(), ShouldBeNil)

			Convey("Given a list of new clients", func() {
				newClient := file.Client{
					Name:                 "new_cli",
					Protocol:             testProtocol,
					Disabled:             false,
					LocalAddress:         "localhost:11111",
					ProtoConfig:          map[string]any{},
					NbOfAttempts:         5,
					FirstRetryDelay:      90,
					RetryIncrementFactor: 1.5,
				}

				updatedClient := file.Client{
					Name:         client.Name,
					Protocol:     testProtocol,
					Disabled:     true,
					ProtoConfig:  map[string]any{},
					LocalAddress: "localhost:22222",
				}

				data := &file.Data{Clients: []file.Client{newClient, updatedClient}}

				Convey("When calling the importClients method", func() {
					So(Import(db, discard(), data, target, false, false, false), ShouldBeNil)

					var dbClients model.Clients
					So(db.Select(&dbClients).OrderBy("id", true).Run(), ShouldBeNil)
					So(dbClients, ShouldHaveLength, 3)

					Convey("Then the new client should have been imported", func() {
						dbClient := dbClients[2]

						So(dbClient, ShouldResemble, &model.Client{
							Identifier:           model.ID(3),
							Owner:                db.Config.GatewayName,
							Name:                 newClient.Name,
							Protocol:             newClient.Protocol,
							LocalAddress:         mustAddr(newClient.LocalAddress),
							NbOfAttempts:         newClient.NbOfAttempts,
							FirstRetryDelay:      newClient.FirstRetryDelay,
							RetryIncrementFactor: newClient.RetryIncrementFactor,
							ProtoConfig:          newClient.ProtoConfig,
							Disabled:             newClient.Disabled,
						})
					})

					Convey("Then the existing client should have been updated", func() {
						So(dbClients[0], ShouldResemble, &model.Client{
							Identifier:   client.Identifier,
							Owner:        client.Owner,
							Name:         updatedClient.Name,
							Protocol:     updatedClient.Protocol,
							LocalAddress: mustAddr(updatedClient.LocalAddress),
							ProtoConfig:  updatedClient.ProtoConfig,
							Disabled:     updatedClient.Disabled,
						})
					})

					Convey("Then the other client should be unchanged", func() {
						So(dbClients[1], ShouldResemble, other)
					})
				})

				Convey("When calling the importLocals method with reset ON", func() {
					So(Import(db, discard(), data, target, false, true, false), ShouldBeNil)

					var dbClients model.Clients
					So(db.Select(&dbClients).OrderBy("id", true).Run(), ShouldBeNil)
					So(dbClients, ShouldHaveLength, 2)

					Convey("Then only the imported clients should be unchanged", func() {
						So(dbClients[0].Name, ShouldEqual, newClient.Name)
						So(dbClients[1].Name, ShouldEqual, updatedClient.Name)
					})
				})
			})
		})
	})
}
