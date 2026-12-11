package controller

import (
	"context"
	"path"
	"path/filepath"
	"sync"
	"testing"
	"time"

	. "github.com/smartystreets/goconvey/convey"

	"code.waarp.fr/apps/gateway/gateway/pkg/database"
	"code.waarp.fr/apps/gateway/gateway/pkg/fs"
	"code.waarp.fr/apps/gateway/gateway/pkg/gatewayd/services"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
	"code.waarp.fr/apps/gateway/gateway/pkg/pipeline"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols/protocolstest"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils/testhelpers"
)

func TestControllerListen(t *testing.T) {
	root := t.TempDir()

	Convey("Given a database", t, func(c C) {
		logger := testhelpers.TestLogger(c, "test_controller")
		db := database.TestDatabase(c)

		client := &model.Client{Name: "client", Protocol: testProtocol}
		So(db.Insert(client).Run(), ShouldBeNil)

		cliService := protocolstest.NewTestClient(db, client)
		So(cliService.Start(), ShouldBeNil)

		services.Clients.Add(client, cliService)
		defer services.Clients.Remove(t.Context(), client)

		remote := &model.RemoteAgent{
			Name: "test remote", Protocol: client.Protocol,
			Address: types.Addr("localhost", 1111),
		}
		So(db.Insert(remote).Run(), ShouldBeNil)

		account := &model.RemoteAccount{
			RemoteAgentID: remote.ID,
			Login:         "test login",
		}
		So(db.Insert(account).Run(), ShouldBeNil)

		rootPath := filepath.Join(root, "controller-listen")

		rule := &model.Rule{Name: "test rule", IsSend: true}
		So(db.Insert(rule).Run(), ShouldBeNil)

		Convey("Given a controller", func() {
			db.Config.Paths.GatewayHome = rootPath
			db.Config.Paths.DefaultInDir = "in"
			db.Config.Paths.DefaultOutDir = "out"
			db.Config.Paths.DefaultTmpDir = "tmp"

			cont := &Controller{
				DB:     db,
				ticker: time.NewTicker(time.Millisecond),
				logger: logger,
				wg:     new(sync.WaitGroup),
				ctx:    context.Background(),
			}

			Convey("Given a planned transfer", func(c C) {
				path1 := path.Join(rootPath, "out", "file_1")
				So(fs.MkdirAll(path.Dir(path1)), ShouldBeNil)
				So(fs.WriteFullFile(path1, []byte("hello world")), ShouldBeNil)

				trans := &model.Transfer{
					RuleID:          rule.ID,
					ClientID:        client.NullableID(),
					RemoteAccountID: account.NullableID(),
					SrcFilename:     "file_1",
					Start:           time.Date(2022, 1, 1, 1, 0, 0, 0, time.UTC),
					Status:          types.StatusPlanned,
				}
				So(db.Insert(trans).Run(), ShouldBeNil)

				Convey("When the controller starts new transfers", func() {
					cont.Run()

					Convey("After waiting enough time", func() {
						cont.wg.Wait()

						Convey("Then it should have retrieved the planned "+
							"transfer entry", func() {
							var transfers model.Transfers

							So(db.Select(&transfers).Run(), ShouldBeNil)
							So(transfers, ShouldBeEmpty)
						})

						Convey("Then it should have created the new history entries", func() {
							var historyEntries model.HistoryEntries

							So(db.Select(&historyEntries).Run(), ShouldBeNil)
							So(historyEntries, ShouldNotBeEmpty)
						})
					})
				})

				Convey("When the transfer lasts longer than a controller tick", func() {
					Convey("When the controller starts new transfers several times", func() {
						cont.Run()
						time.Sleep(10 * time.Millisecond)

						cont.Run()
						time.Sleep(10 * time.Millisecond)

						cont.Run()

						cont.wg.Wait()

						Convey("Then the transfer has only been started once", func() {
							var historyEntries model.HistoryEntries

							So(db.Select(&historyEntries).Run(), ShouldBeNil)
							So(historyEntries, ShouldHaveLength, 1)
						})
					})
				})
			})

			Convey("Given that we reached the transfer limit", func() {
				path1 := path.Join(rootPath, "out", "file_1")
				So(fs.MkdirAll(path.Dir(path1)), ShouldBeNil)
				So(fs.WriteFullFile(path1, []byte("hello world")), ShouldBeNil)

				trans1 := &model.Transfer{
					RuleID:          rule.ID,
					ClientID:        client.NullableID(),
					RemoteAccountID: account.NullableID(),
					SrcFilename:     "file_1",
					RemainingTries:  1,
				}
				So(db.Insert(trans1).Run(), ShouldBeNil)

				path2 := path.Join(rootPath, "out", "file_2")
				So(fs.MkdirAll(path.Dir(path1)), ShouldBeNil)
				So(fs.WriteFullFile(path2, []byte("hello world")), ShouldBeNil)

				trans2 := &model.Transfer{
					RuleID:          rule.ID,
					ClientID:        client.NullableID(),
					RemoteAccountID: account.NullableID(),
					SrcFilename:     "file_2",
				}
				So(db.Insert(trans2).Run(), ShouldBeNil)

				pipeline.List.SetLimits(1, 1)

				Convey("When the controller retrieves new transfers", func() {
					plannedTrans, dbErr := cont.retrieveClientTransfers()
					So(dbErr, ShouldBeNil)

					Convey("Then it should return a limited amount of transfers", func() {
						So(plannedTrans, ShouldHaveLength, 1)
					})

					Convey("And the transfer should have been updated", func() {
						var check model.Transfer
						So(db.Get(&check, "id=?", trans1.ID).Run(), ShouldBeNil)

						So(check.Status, ShouldEqual, types.StatusRunning)
						So(check.RemainingTries, ShouldEqual, 0)
						So(check.NextRetry, ShouldBeZeroValue)
					})
				})
			})
		})
	})
}
