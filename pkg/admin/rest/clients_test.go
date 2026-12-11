package rest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"code.waarp.fr/apps/gateway/gateway/pkg/database/dbtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/logging/logtest"
	"code.waarp.fr/apps/gateway/gateway/pkg/protocols"
	. "github.com/smartystreets/goconvey/convey"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/gatewayd/services"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/model/types"
	"code.waarp.fr/apps/gateway/gateway/pkg/utils"
)

const (
	clientsPathFormat = "/clients"
	clientPathFormat  = "/clients/%s"

	clientAPIPath  = "/clients/{client}"
	clientsAPIPath = "/clients"
)

func TestClientAdd(t *testing.T) {
	t.Parallel()

	Convey("Given a REST server", t, func(c C) {
		test := makeTestRESTServer(c)

		Convey("When adding a new client", func() {
			jsonClient := map[string]any{
				"name":         "new_client",
				"protocol":     testProto1,
				"protoConfig":  map[string]any{"key": "val"},
				"localAddress": ":0",
			}

			url := test.URL + clientsPathFormat
			resp := test.post(url, jsonClient)

			Convey("Then it should return a code 201", func() {
				So(readBody(resp.Body), ShouldBeBlank)
				So(resp.StatusCode, ShouldEqual, http.StatusCreated)

				Convey("Then it should have added the client to the database", func() {
					var dbClients model.Clients
					So(test.db.Select(&dbClients).Run(), ShouldBeNil)
					So(dbClients, ShouldHaveLength, 1)
					So(dbClients[0], ShouldResemble, &model.Client{
						Identifier:   model.ID(1),
						Owner:        test.db.Config.GatewayName,
						Name:         jsonClient["name"].(string),
						Protocol:     jsonClient["protocol"].(string),
						LocalAddress: mustAddr(jsonClient["localAddress"].(string)),
						ProtoConfig:  jsonClient["protoConfig"].(map[string]any),
					})

					Convey("Then it should have added (but not started) the service", func() {
						newService, ok := services.Clients.Get(dbClients[0])
						So(ok, ShouldBeTrue)
						So(stateCode(newService), ShouldEqual, utils.StateOffline)
					})
				})
			})
		})
	})
}

func TestClientList(t *testing.T) {
	t.Parallel()

	Convey("Given a REST server", t, func(c C) {
		test := makeTestRESTServer(c)

		dbClient1 := &model.Client{
			Name: "test_client1", Protocol: testProto1,
			LocalAddress: types.Addr("localhost", 1),
		}
		So(test.db.Insert(dbClient1).Run(), ShouldBeNil)

		dbClient2 := &model.Client{
			Name: "test_client2", Protocol: testProto2,
			LocalAddress: types.Addr("localhost", 2),
		}
		So(test.db.Insert(dbClient2).Run(), ShouldBeNil)

		Convey("When listing the clients", func() {
			url := test.URL + clientsPathFormat
			resp := test.get(url)

			Convey("Then it should return a code 200", func() {
				So(resp.StatusCode, ShouldEqual, http.StatusOK)
				So(resp.Header.Get("Content-Type"), ShouldEqual, "application/json")

				Convey("Then it should have returned the clients", func() {
					content := parseBody(resp.Body)
					expected := map[string]any{
						"clients": []any{
							map[string]any{
								"name":                 dbClient1.Name,
								"enabled":              !dbClient1.Disabled,
								"protocol":             dbClient1.Protocol,
								"localAddress":         dbClient1.LocalAddress.String(),
								"protoConfig":          dbClient1.ProtoConfig.Map(),
								"firstRetryDelay":      0.0,
								"nbOfAttempts":         0.0,
								"retryIncrementFactor": 0.0,
							},
							map[string]any{
								"name":                 dbClient2.Name,
								"enabled":              !dbClient2.Disabled,
								"protocol":             dbClient2.Protocol,
								"localAddress":         dbClient2.LocalAddress.String(),
								"protoConfig":          dbClient2.ProtoConfig.Map(),
								"firstRetryDelay":      0.0,
								"nbOfAttempts":         0.0,
								"retryIncrementFactor": 0.0,
							},
						},
					}

					So(content, ShouldResemble, expected)
				})
			})
		})
	})
}

func TestClientGet(t *testing.T) {
	t.Parallel()

	Convey("Given a REST server", t, func(c C) {
		test := makeTestRESTServer(c)

		dbClient := &model.Client{
			Name:                 "test_client",
			Protocol:             testProto1,
			LocalAddress:         types.Addr("localhost", 1),
			Disabled:             false,
			NbOfAttempts:         5,
			FirstRetryDelay:      90,
			RetryIncrementFactor: 1.5,
			ProtoConfig:          map[string]any{"key": "val"},
		}
		So(test.db.Insert(dbClient).Run(), ShouldBeNil)

		Convey("When retrieving a client", func() {
			url := fmt.Sprintf(test.URL+clientPathFormat, dbClient.Name)
			resp := test.get(url)

			Convey("Then it should return a code 200", func() {
				So(resp.StatusCode, ShouldEqual, http.StatusOK)
				So(resp.Header.Get("Content-Type"), ShouldEqual, "application/json")

				Convey("Then it should have returned the client", func() {
					content := parseBody(resp.Body)
					expected := map[string]any{
						"name":                 dbClient.Name,
						"enabled":              !dbClient.Disabled,
						"protocol":             dbClient.Protocol,
						"localAddress":         dbClient.LocalAddress.String(),
						"protoConfig":          dbClient.ProtoConfig.Map(),
						"firstRetryDelay":      float64(dbClient.FirstRetryDelay),
						"nbOfAttempts":         float64(dbClient.NbOfAttempts),
						"retryIncrementFactor": float64(dbClient.RetryIncrementFactor),
					}

					So(content, ShouldResemble, expected)
				})
			})
		})
	})
}

func TestClientUpdate(t *testing.T) {
	t.Parallel()

	Convey("Given a REST server", t, func(c C) {
		test := makeTestRESTServer(c)

		dbClient := &model.Client{
			Name: "test_client", Protocol: testProto1,
			LocalAddress: types.Addr("localhost", 1),
		}
		So(test.db.Insert(dbClient).Run(), ShouldBeNil)

		service := makeAndStartTestService(dbClient.Name)
		services.Clients.Add(dbClient, service)
		defer services.Clients.Remove(t.Context(), dbClient)

		Convey("When updating a client", func() {
			jsonClient := map[string]any{
				"name":         "new_client",
				"protocol":     testProto2,
				"localAddress": ":2",
			}

			url := fmt.Sprintf(test.URL+clientPathFormat, dbClient.Name)
			resp := test.patch(url, jsonClient)

			Convey("Then it should return a code 201", func() {
				So(readBody(resp.Body), ShouldBeBlank)
				So(resp.StatusCode, ShouldEqual, http.StatusCreated)

				Convey("Then it should have updated the client", func() {
					var dbClients model.Clients
					So(test.db.Select(&dbClients).Run(), ShouldBeNil)
					So(dbClients, ShouldHaveLength, 1)
					So(dbClients[0], ShouldResemble, &model.Client{
						Identifier:   dbClient.Identifier,
						Owner:        dbClient.Owner,
						Name:         jsonClient["name"].(string),
						Protocol:     jsonClient["protocol"].(string),
						LocalAddress: mustAddr(jsonClient["localAddress"].(string)),
						ProtoConfig:  dbClient.ProtoConfig,
					})
				})
			})

			Convey("Then it should have restarted the service", func() {
				newService, ok := services.Clients.Get(dbClient)
				So(ok, ShouldBeTrue)
				So(stateCode(newService), ShouldEqual, utils.StateRunning)
				So(service.stopped, ShouldBeTrue)
			})
		})

		Convey("When updating a client with invalid parameters", func() {
			jsonClient := map[string]any{
				"name":         "new_client",
				"protocol":     testProto2,
				"localAddress": 1234,
			}

			url := fmt.Sprintf(test.URL+clientPathFormat, dbClient.Name)
			resp := test.patch(url, jsonClient)

			Convey("Then it should return a code 400", func() {
				So(readBody(resp.Body), ShouldContainSubstring, "malformed JSON object")
				So(resp.StatusCode, ShouldEqual, http.StatusBadRequest)

				Convey("Then the database should be unchanged", func() {
					var dbClients model.Clients
					So(test.db.Select(&dbClients).Run(), ShouldBeNil)
					So(dbClients, ShouldHaveLength, 1)
					So(dbClients[0], ShouldResemble, dbClient)
				})

				Convey("Then it should have left the service untouched", func() {
					newService, ok := services.Clients.Get(dbClient)
					So(ok, ShouldBeTrue)
					So(stateCode(newService), ShouldEqual, utils.StateRunning)
					So(service.stopped, ShouldBeFalse)
				})
			})
		})
	})
}

func TestClientReplace(t *testing.T) {
	t.Parallel()

	Convey("Given a REST server", t, func(c C) {
		test := makeTestRESTServer(c)

		dbClient := &model.Client{
			Name: "test_client", Protocol: testProto1,
			LocalAddress: types.Addr("localhost", 1),
		}
		So(test.db.Insert(dbClient).Run(), ShouldBeNil)

		service := makeAndStartTestService(dbClient.Name)
		services.Clients.Add(dbClient, service)
		defer services.Clients.Remove(t.Context(), dbClient)

		Convey("When replacing a client", func() {
			jsonClient := map[string]any{
				"name":         "new_client",
				"protocol":     testProto2,
				"localAddress": ":2",
			}

			url := fmt.Sprintf(test.URL+clientPathFormat, dbClient.Name)
			resp := test.put(url, jsonClient)

			Convey("Then it should return a code 201", func() {
				So(readBody(resp.Body), ShouldBeBlank)
				So(resp.StatusCode, ShouldEqual, http.StatusCreated)

				Convey("Then it should have updated the client", func() {
					var dbClients model.Clients
					So(test.db.Select(&dbClients).Run(), ShouldBeNil)
					So(dbClients, ShouldHaveLength, 1)
					So(dbClients[0], ShouldResemble, &model.Client{
						Identifier:   dbClient.Identifier,
						Owner:        dbClient.Owner,
						Name:         jsonClient["name"].(string),
						Protocol:     jsonClient["protocol"].(string),
						LocalAddress: mustAddr(jsonClient["localAddress"].(string)),
						ProtoConfig:  map[string]any{},
					})
				})

				Convey("Then it should have restarted the service", func() {
					newService, ok := services.Clients.Get(dbClient)
					So(ok, ShouldBeTrue)
					So(stateCode(newService), ShouldEqual, utils.StateRunning)
					So(service.stopped, ShouldBeTrue)
				})
			})
		})
	})
}

func TestClientDelete(t *testing.T) {
	t.Parallel()

	Convey("Given a REST server", t, func(c C) {
		test := makeTestRESTServer(c)

		dbClient := &model.Client{
			Name: "test_client", Protocol: testProto1,
			LocalAddress: types.Addr("localhost", 1),
		}
		So(test.db.Insert(dbClient).Run(), ShouldBeNil)

		dbClient2 := &model.Client{
			Name: "test_client2", Protocol: testProto2,
			LocalAddress: types.Addr("localhost", 2),
		}
		So(test.db.Insert(dbClient2).Run(), ShouldBeNil)

		service := makeAndStartTestService(dbClient.Name)
		services.Clients.Add(dbClient, service)
		defer services.Clients.Remove(t.Context(), dbClient)

		Convey("When deleting the client", func() {
			url := fmt.Sprintf(test.URL+clientPathFormat, dbClient.Name)
			resp := test.delete(url)

			Convey("Then it should return a code 204", func() {
				So(readBody(resp.Body), ShouldBeBlank)
				So(resp.StatusCode, ShouldEqual, http.StatusNoContent)

				Convey("Then it should have deleted the client", func() {
					var dbClients model.Clients
					So(test.db.Select(&dbClients).Run(), ShouldBeNil)
					So(dbClients, ShouldHaveLength, 1)
					So(dbClients[0], ShouldResemble, dbClient2)
				})

				Convey("Then it should have stopped the service", func() {
					So(stateCode(service), ShouldEqual, utils.StateOffline)
					So(services.Clients.Exists(dbClient), ShouldBeFalse)
				})
			})
		})
	})
}

func TestClientStart(t *testing.T) {
	// Setup
	logger := logtest.GetTestLogger(t)
	db := dbtest.TestDatabase(t)

	dbClient := &model.Client{
		Name:         "test_client",
		Protocol:     testProto1,
		LocalAddress: types.Addr("localhost", 12345),
	}
	require.NoError(t, db.Insert(dbClient).Run())

	client, err := protocols.MakeClient(db, dbClient)
	require.NoError(t, err)
	services.Clients.Add(dbClient, client)

	// Request
	handler := startClient(logger, db)
	req := makeRequest(http.MethodPatch, nil, clientAPIPath, dbClient.Name)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	// Check response
	assert.Equal(t, http.StatusAccepted, w.Code)
	assert.Empty(t, w.Body.String())

	// Check service
	service, exists := services.Clients.Get(dbClient)
	assert.True(t, exists)
	assert.Equal(t, utils.StateRunning, stateCode(service))
}

func TestClientStop(t *testing.T) {
	// Setup
	logger := logtest.GetTestLogger(t)
	db := dbtest.TestDatabase(t)

	dbClient := &model.Client{
		Name:         "test_client",
		Protocol:     testProto1,
		LocalAddress: types.Addr("localhost", 12345),
	}
	require.NoError(t, db.Insert(dbClient).Run())

	client, err := protocols.MakeClient(db, dbClient)
	require.NoError(t, err)
	require.NoError(t, client.Start())
	services.Clients.Add(dbClient, client)

	// Request
	handler := stopClient(logger, db)
	req := makeRequest(http.MethodPatch, nil, clientAPIPath, dbClient.Name)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	// Check response
	assert.Equal(t, http.StatusAccepted, w.Code)
	assert.Empty(t, w.Body.String())

	// Check service
	service, exists := services.Clients.Get(dbClient)
	assert.True(t, exists)
	assert.Equal(t, utils.StateOffline, stateCode(service))
}
