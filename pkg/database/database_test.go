package database

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	vers "code.waarp.fr/apps/gateway/gateway/pkg/version"
	. "github.com/smartystreets/goconvey/convey"

	"code.waarp.fr/apps/gateway/gateway/pkg/conf"
)

func testSelectForUpdate(db *DB) {
	if db.engine.Dialector.Name() == sqliteDialector {
		// SQLite does not support SELECT FOR UPDATE, it behaves just like a
		// regular SELECT. So we skip the test.
		return
	}

	bean1 := testValid{ID: 1, String: "str1"}
	bean2 := testValid{ID: 2, String: "str2"}
	bean3 := testValid{ID: 3, String: "str2"}

	db2 := NewDB(db.Config)
	So(db2.Start(), ShouldBeNil)
	Reset(func() { So(db2.close(), ShouldBeNil) })

	transRes := make(chan error, 1)
	trans2 := func(ses *Session) error {
		var beans validList
		if err := ses.SelectForUpdate(&beans).Where("string='str2'").Run(); err != nil {
			return err
		}

		if len(beans) != 0 {
			return NewValidationErrorf("%+v should be empty", beans)
		}

		return nil
	}

	Convey("When executing a 'SELECT FOR UPDATE' query", func() {
		err := db.engine.Create([]*testValid{&bean1, &bean2, &bean3}).Error
		So(err, ShouldBeNil)

		tErr1 := db.Transaction(func(ses *Session) error {
			var beans validList
			err := ses.SelectForUpdate(&beans).Where("string='str2'").Run()
			So(err, ShouldBeNil)

			go func() { transRes <- db2.Transaction(trans2) }()
			time.Sleep(time.Second)

			err2 := ses.Exec(`UPDATE test_valid SET string='new_str2' WHERE string='str2'`)
			So(err2, ShouldBeNil)

			return nil
		})

		So(tErr1, ShouldBeNil)

		tErr2 := <-transRes
		So(tErr2, ShouldBeNil)

		var res []testValid
		So(db.engine.Find(&res).Error, ShouldBeNil)
		So(res, ShouldContain, testValid{ID: 1, String: "str1"})
		So(res, ShouldContain, testValid{ID: 2, String: "new_str2"})
		So(res, ShouldContain, testValid{ID: 3, String: "new_str2"})
	})
}

func testIterate(db *DB) {
	bean1 := testValid{ID: 1, String: "str1"}
	bean2 := testValid{ID: 2, String: "str2"}
	bean3 := testValid{ID: 3, String: "str2"}
	bean4 := testValid{ID: 4, String: "str3"}
	bean5 := testValid{ID: 5, String: "str1"}

	shouldContain := func(query *IterateQuery, exps ...testValid) {
		Convey("When executing the query", func() {
			rows, err := query.Run()
			So(err, ShouldBeNil)
			Reset(rows.Close)

			Convey("Then the result should contain the expected elements", func() {
				for _, exp := range exps {
					So(rows.Next(), ShouldBeTrue)
					var bean testValid
					So(rows.Scan(&bean), ShouldBeNil)
					So(bean, ShouldResemble, exp)
				}

				So(rows.Next(), ShouldBeFalse)
			})
		})
	}

	runTests := func(db ReadAccess) {
		query := db.Iterate(&testValid{}).OrderBy("id", true)

		Convey("With no conditions", func() {
			shouldContain(query, bean1, bean2, bean3, bean4, bean5)
		})

		Convey("With a '=' condition", func() {
			query.Where("string=?", "str2")
			shouldContain(query, bean2, bean3)
		})

		Convey("With a '<>' condition", func() {
			query.Where("string<>?", "str2")
			shouldContain(query, bean1, bean4, bean5)
		})

		Convey("With a '>' condition", func() {
			query.Where("id>?", 3)
			shouldContain(query, bean4, bean5)
		})

		Convey("With a '<' condition", func() {
			query.Where("id<?", 3)
			shouldContain(query, bean1, bean2)
		})

		Convey("With a '>=' condition", func() {
			query.Where("id>=?", 3)
			shouldContain(query, bean3, bean4, bean5)
		})

		Convey("With a '<=' condition", func() {
			query.Where("id<=?", 3)
			shouldContain(query, bean1, bean2, bean3)
		})

		Convey("With a 'AND' condition", func() {
			query.Where("id=? AND string=?", 3, "str2")
			shouldContain(query, bean3)
		})

		Convey("With a 'OR' condition", func() {
			query.Where("string=? OR string=?", "str3", "str2")
			shouldContain(query, bean2, bean3, bean4)
		})

		Convey("With an 'IN' condition", func() {
			query.In("string", "str1", "str2")
			shouldContain(query, bean1, bean2, bean3, bean5)
		})

		Convey("With an 'IN SELECT' condition", func() {
			b1 := &testValid2{ID: 1, String: "str1"}
			b2 := &testValid2{ID: 2, String: "str2"}
			b3 := &testValid2{ID: 3, String: "str3"}
			err := db.getUnderlying().Create([]*testValid2{b1, b2, b3}).Error
			So(err, ShouldBeNil)

			query.Where("string IN (SELECT string FROM test_valid_2 WHERE id=? OR id=?)", 2, 3)
			shouldContain(query, bean2, bean3, bean4)
		})

		Convey("With a limit and offset", func() {
			query.Limit(2, 1)
			shouldContain(query, bean2, bean3)
		})

		Convey("With a 'DISTINCT' clause", func() {
			query.Distinct("string").OrderBy("string", true)
			shouldContain(query, testValid{String: bean1.String},
				testValid{String: bean2.String}, testValid{String: bean4.String})
		})
	}

	Convey("When executing a 'ITERATE' query", func() {
		err := db.engine.Create([]*testValid{
			&bean1, &bean2, &bean3, &bean4, &bean5,
		}).Error
		So(err, ShouldBeNil)

		Convey("As a Standalone query", func() {
			runTests(db)
		})

		Convey("Inside a transaction", func() {
			ses := newTransaction(db)
			runTests(ses)
		})
	})
}

func testSelect(db *DB) {
	bean1 := &testValid{ID: 1, String: "str1"}
	bean2 := &testValid{ID: 2, String: "str2"}
	bean3 := &testValid{ID: 3, String: "str2"}
	bean4 := &testValid{ID: 4, String: "str3"}
	bean5 := &testValid{ID: 5, String: "str1"}

	shouldContain := func(query *SelectQuery, res *validList, exps ...*testValid) {
		Convey("When executing the query", func() {
			So(query.Run(), ShouldBeNil)

			Convey("Then the result should contain the expected elements", func() {
				So(*res, ShouldResemble, validList(exps))
			})
		})
	}

	runTests := func(db ReadAccess) {
		var res validList
		query := db.Select(&res).OrderBy("id", true)

		Convey("With no conditions", func() {
			shouldContain(query, &res, bean1, bean2, bean3, bean4, bean5)
		})

		Convey("With a '=' condition", func() {
			query.Where("string=?", "str2")
			shouldContain(query, &res, bean2, bean3)
		})

		Convey("With a '<>' condition", func() {
			query.Where("string<>?", "str2")
			shouldContain(query, &res, bean1, bean4, bean5)
		})

		Convey("With a '>' condition", func() {
			query.Where("id>?", 3)
			shouldContain(query, &res, bean4, bean5)
		})

		Convey("With a '<' condition", func() {
			query.Where("id<?", 3)
			shouldContain(query, &res, bean1, bean2)
		})

		Convey("With a '>=' condition", func() {
			query.Where("id>=?", 3)
			shouldContain(query, &res, bean3, bean4, bean5)
		})

		Convey("With a '<=' condition", func() {
			query.Where("id<=?", 3)
			shouldContain(query, &res, bean1, bean2, bean3)
		})

		Convey("With a 'AND' condition", func() {
			query.Where("id=? AND string=?", 3, "str2")
			shouldContain(query, &res, bean3)
		})

		Convey("With a 'OR' condition", func() {
			query.Where("string=? OR string=?", "str3", "str2")
			shouldContain(query, &res, bean2, bean3, bean4)
		})

		Convey("With an 'IN' condition", func() {
			query.In("string", "str1", "str2")
			shouldContain(query, &res, bean1, bean2, bean3, bean5)
		})

		Convey("With an 'IN SELECT' condition", func() {
			b1 := &testValid2{ID: 1, String: "str1"}
			b2 := &testValid2{ID: 2, String: "str2"}
			b3 := &testValid2{ID: 3, String: "str3"}
			err := db.getUnderlying().Create([]*testValid2{b1, b2, b3}).Error
			So(err, ShouldBeNil)

			query.Where("string IN (SELECT string FROM test_valid_2 WHERE id=? OR id=?)", 2, 3)
			shouldContain(query, &res, bean2, bean3, bean4)
		})

		Convey("With a limit and offset", func() {
			query.Limit(2, 1)
			shouldContain(query, &res, bean2, bean3)
		})

		Convey("With a 'DISTINCT' clause", func() {
			query.Distinct("string").OrderBy("string", true)
			shouldContain(query, &res, &testValid{String: bean1.String},
				&testValid{String: bean2.String}, &testValid{String: bean4.String})
		})

		Convey("When counting by a column", func() {
			counts, err := query.CountBy("string")
			So(err, ShouldBeNil)
			So(counts, ShouldResemble, map[string]uint64{"str1": 2, "str2": 2, "str3": 1})
		})

		Convey("When counting by a column with a condition and a limit", func() {
			counts, err := query.Where("id>?", 2).Limit(1, 0).CountBy("string")
			So(err, ShouldBeNil)
			So(counts, ShouldResemble, map[string]uint64{"str1": 1, "str2": 1, "str3": 1})
		})

		Convey("When summing a column", func() {
			total, err := query.Sum("id")
			So(err, ShouldBeNil)
			So(total, ShouldEqual, 15)
		})

		Convey("When summing a column with a condition and a limit", func() {
			total, err := query.Where("id>?", 2).Limit(1, 0).Sum("id")
			So(err, ShouldBeNil)
			So(total, ShouldEqual, 12)
		})

		Convey("When summing a column over no entry", func() {
			total, err := query.Where("id>?", 99).Sum("id")
			So(err, ShouldBeNil)
			So(total, ShouldEqual, 0)
		})
	}

	Convey("When executing a 'SELECT' query", func() {
		err := db.engine.Create([]*testValid{
			bean1, bean2, bean3, bean4, bean5,
		}).Error
		So(err, ShouldBeNil)

		Convey("As a Standalone query", func() {
			runTests(db)
		})

		Convey("Inside a transaction", func() {
			ses := newTransaction(db)
			runTests(ses)
		})
	})
}

func testInsert(db *DB) {
	existing := testValid{ID: 1, String: "existing"}
	newElem := testValid{ID: 2, String: "new"}

	runTests := func(db Access) {
		Convey("With a valid record", func() {
			So(db.Insert(&newElem).Run(), ShouldBeNil)

			Convey("Then the record should have been inserted", func() {
				var actuals []testValid
				So(db.getUnderlying().Find(&actuals).Error, ShouldBeNil)
				So(actuals, ShouldHaveLength, 2)

				So(actuals, ShouldContain, testValid{ID: 1, String: "existing"})
				So(actuals, ShouldContain, testValid{ID: 2, String: "new"})
			})

			Convey("Then the `WriteHook` should have been called", func() {
				So(newElem.hooks, ShouldEqual, "write hook")
			})
		})

		Convey("Given that the write hook fails", func() {
			newElem := testWriteFail{ID: 2}
			err := db.Insert(&newElem).Run()

			Convey("Then it should return an error", func() {
				So(err, ShouldWrap, errWriteHook)
			})

			Convey("Then the record should NOT have been inserted", func() {
				var actuals []testValid
				So(db.getUnderlying().Find(&actuals).Error, ShouldBeNil)
				So(actuals, ShouldContain, existing)
			})

			Convey("Then the `WriteHook` should have been called", func() {
				So(newElem.Hooks, ShouldEqual, "write hook")
			})
		})
	}

	Convey("When executing an 'Insert' query", func() {
		err := db.engine.Create(&existing).Error
		So(err, ShouldBeNil)

		Convey("As a Standalone query", func() {
			runTests(db)
		})

		Convey("Inside a transaction", func() {
			ses := newTransaction(db)
			runTests(ses)
		})
	})
}

func testInsertBatch(db *DB) {
	existing := testValid{ID: 1, String: "existing"}
	newElem2 := testValid{ID: 2, String: "new2"}
	newElem3 := testValid{ID: 3, String: "new3"}

	runTests := func(db Access) {
		Convey("With a valid record", func() {
			So(InsertBatch(db, &newElem2, &newElem3), ShouldBeNil)

			Convey("Then the record should have been inserted", func() {
				var actuals []testValid
				So(db.getUnderlying().Find(&actuals).Error, ShouldBeNil)
				So(actuals, ShouldHaveLength, 3)

				So(actuals, ShouldContain, testValid{ID: 1, String: "existing"})
				So(actuals, ShouldContain, testValid{ID: 2, String: "new2"})
				So(actuals, ShouldContain, testValid{ID: 3, String: "new3"})
			})

			Convey("Then the `WriteHook` should have been called", func() {
				So(newElem2.hooks, ShouldEqual, "write hook")
				So(newElem3.hooks, ShouldEqual, "write hook")
			})
		})

		Convey("Given that the write hook fails", func() {
			newElem := testWriteFail{ID: 2}
			err := InsertBatch(db, &newElem)

			Convey("Then it should return an error", func() {
				So(err, ShouldWrap, errWriteHook)
			})

			Convey("Then the record should NOT have been inserted", func() {
				var actuals []testValid
				So(db.getUnderlying().Find(&actuals).Error, ShouldBeNil)
				So(actuals, ShouldContain, existing)
			})

			Convey("Then the `WriteHook` should have been called", func() {
				So(newElem.Hooks, ShouldEqual, "write hook")
			})
		})
	}

	Convey("When executing an 'InsertBatch' query", func() {
		err := db.engine.Create(&existing).Error
		So(err, ShouldBeNil)

		Convey("As a Standalone query", func() {
			runTests(db)
		})

		Convey("Inside a transaction", func() {
			ses := newTransaction(db)
			runTests(ses)
		})
	})
}

func testGet(db *DB) {
	toGet := testValid{ID: 1, String: "update"}
	other := testValid{ID: 2, String: "other"}

	runTests := func(db Access) {
		Convey("With an existing record", func() {
			get := testValid{}
			So(db.Get(&get, "id=?", toGet.ID).Run(), ShouldBeNil)

			Convey("Then the record should have been retrieved", func() {
				So(get, ShouldResemble, toGet)
			})
		})

		Convey("With an unknown record", func() {
			unknown := testValid{}
			err := db.Get(&unknown, "id=?", 3).Run()

			Convey("Then it should return an error", func() {
				So(err, ShouldBeError)
			})
		})
	}

	Convey("When calling the 'Get' method", func() {
		err := db.engine.Create([]*testValid{&toGet, &other}).Error
		So(err, ShouldBeNil)

		Convey("As a Standalone query", func() {
			runTests(db)
		})

		Convey("Inside a transaction", func() {
			ses := newTransaction(db)

			runTests(ses)
		})
	})
}

func testUpdate(db *DB) {
	toUpdate := testValid{ID: 1, String: "update"}
	other := testValid{ID: 2, String: "other"}

	runTests := func(db Access) {
		Convey("With an existing record", func() {
			toUpdate.String = "updated"
			So(db.Update(&toUpdate).Run(), ShouldBeNil)

			Convey("Then the record should have been updated", func() {
				var beans []testValid
				So(db.getUnderlying().Find(&beans).Error, ShouldBeNil)
				So(beans, ShouldHaveLength, 2)
				So(beans, ShouldContain, other)

				exp := testValid{ID: 1, String: "updated"}
				So(beans, ShouldContain, exp)
			})

			Convey("Then the `Validate` hook should have been called", func() {
				So(toUpdate.hooks, ShouldEqual, "write hook")
			})
		})

		Convey("With an unknown record", func() {
			unknown := testValid{ID: 3, String: "fail"}
			err := db.Update(&unknown).Run()

			Convey("Then it should return an error", func() {
				So(err, ShouldBeError)
			})
		})

		Convey("With an a columns condition", func() {
			toUpdate.ID = 1
			toUpdate.String = "updated"
			So(db.Update(&toUpdate).Cols("id").Run(), ShouldBeNil)

			Convey("Then only the set columns should have been updated", func() {
				var beans []testValid
				So(db.getUnderlying().Find(&beans).Error, ShouldBeNil)
				So(beans, ShouldHaveLength, 2)
				So(beans, ShouldContain, other)

				exp := testValid{ID: 1, String: "update"}
				So(beans, ShouldContain, exp)
			})

			Convey("Then the `Validate` hook should have been called", func() {
				So(toUpdate.hooks, ShouldEqual, "write hook")
			})
		})
	}

	Convey("When calling the 'Update' method", func() {
		err := db.engine.Create([]*testValid{&toUpdate, &other}).Error
		So(err, ShouldBeNil)

		Convey("As a Standalone query", func() {
			runTests(db)
		})

		Convey("Inside a transaction", func() {
			ses := newTransaction(db)
			runTests(ses)
		})
	})
}

func testDelete(db *DB) {
	toDelete1 := testValid{ID: 1, String: "delete1"}
	toDelete2 := testValid{ID: 2, String: "delete2"}
	toDeleteFail := testDeleteFail{ID: 1}

	runTests := func(db Access) {
		Convey("With a valid entry", func() {
			So(db.Delete(&toDelete1).Run(), ShouldBeNil)

			Convey("Then the record should no longer be present in the database", func() {
				var beans []testValid
				So(db.getUnderlying().Find(&beans).Error, ShouldBeNil)
				So(beans, ShouldHaveLength, 1)
				So(beans, ShouldNotContain, toDelete1)
			})

			Convey("Then the `BeforeDelete` hook should have been called", func() {
				So(toDelete1.hooks, ShouldEqual, "delete hook")
			})
		})

		Convey("Given that the delete hook fails", func() {
			err := db.Delete(&toDeleteFail).Run()

			Convey("Then it should return an error", func() {
				So(err, ShouldWrap, errDeleteHook)
			})

			Convey("Then the record should still be present in the database", func() {
				var beans []testDeleteFail
				So(db.getUnderlying().Find(&beans).Error, ShouldBeNil)
				So(beans, ShouldNotBeEmpty)
				So(beans[0], ShouldResemble, testDeleteFail{ID: 1})

				if _, ok := db.(*DB); ok {
					Convey("Then the hook changes should have been reverted", func() {
						So(beans, ShouldHaveLength, 1)
					})
				}
			})

			Convey("Then the `BeforeDelete` hook should have been called", func() {
				So(toDeleteFail.hooks, ShouldEqual, "delete hook")
			})
		})

		Convey("With an unknown record", func() {
			unknown := testValid{ID: 3, String: "fail"}
			err := db.Delete(&unknown).Run()

			Convey("Then it should return an error", func() {
				So(err, ShouldBeError)
			})
		})
	}

	Convey("When calling the 'Delete' method", func() {
		err := db.engine.Create([]*testValid{&toDelete1, &toDelete2}).Error
		So(err, ShouldBeNil)
		err = db.engine.Create(&toDeleteFail).Error
		So(err, ShouldBeNil)

		Convey("As a Standalone query", func() {
			runTests(db)
		})

		Convey("Inside a transaction", func() {
			ses := newTransaction(db)
			runTests(ses)
		})
	})
}

func testDeleteAll(db *DB) {
	toDelete1 := testValid{ID: 1, String: "delete1"}
	toDelete2 := testValid{ID: 2, String: "delete2"}
	toDelete3 := testValid{ID: 3, String: "delete2"}
	toDelete4 := testValid{ID: 4, String: "delete3"}

	runTests := func(db Access) {
		Convey("With no conditions", func() {
			So(db.DeleteAll(&toDelete1).Run(), ShouldBeNil)

			Convey("Then all records should have been deleted", func() {
				var beans []testValid
				So(db.getUnderlying().Find(&beans).Error, ShouldBeNil)
				So(beans, ShouldBeEmpty)
			})
		})
	}

	Convey("When calling the 'DeleteAll' method", func() {
		err := db.engine.Create([]*testValid{&toDelete1, &toDelete2, &toDelete3, &toDelete4}).Error
		So(err, ShouldBeNil)

		Convey("As a Standalone query", func() {
			runTests(db)
		})

		Convey("Inside a transaction", func() {
			ses := newTransaction(db)
			runTests(ses)
		})
	})
}

func testTransaction(db *DB) {
	bean := testValid{
		ID:     1,
		String: "test transaction",
	}

	Convey("Given a valid transaction", func() {
		trans := func(ses *Session) error {
			return ses.Insert(&bean).Run()
		}

		Convey("When executing the transaction", func() {
			So(db.Transaction(trans), ShouldBeNil)

			Convey("Then the new insertion should have been committed", func() {
				err := checkExists(db, &bean)
				So(err, ShouldBeNil)
			})
		})
	})

	Convey("Given an invalid transaction", func() {
		trans := func(ses *Session) error {
			So(ses.Insert(&bean).Run(), ShouldBeNil)

			return errors.New("transaction failed") //nolint:err113 // this is a test
		}

		Convey("When executing the transaction", func() {
			So(db.Transaction(trans), ShouldBeError)

			Convey("Then the new insertion should NOT have been committed", func() {
				err := checkExists(db, &bean)
				So(err, ShouldBeError, NewNotFoundError(&bean))
			})
		})
	})
}

func testResetIncrement(db *DB) {
	bean1 := testValid{String: "str1"}
	bean2 := testValid{String: "str2"}

	Convey("When calling the 'ResetIncrement' method", func() {
		err := db.engine.Create([]*testValid{&bean1, &bean2}).Error
		So(err, ShouldBeNil)
		err = db.engine.Delete(&testValid{}).Error
		So(err, ShouldBeNil)

		Convey("Inside a transaction", func() {
			Convey("Given that the table is empty", func() {
				ses := newTransaction(db)
				So(ses.ResetIncrement(&testValid{}), ShouldBeNil)
				ses.commit()

				Convey("Then it should have reset the increment", func() {
					bean3 := testValid{String: "str3"}
					err := db.engine.Create(&bean3).Error
					So(err, ShouldBeNil)

					So(bean3.ID, ShouldEqual, 1)
				})
			})

			Convey("Given that the table is NOT empty", func() {
				bean3 := testValid{String: "str3"}
				err := db.engine.Create(&bean3).Error
				So(err, ShouldBeNil)
				So(bean3.ID, ShouldEqual, 3)

				ses := newTransaction(db)
				So(ses.ResetIncrement(&testValid{}), ShouldBeError, fmt.Sprintf(
					"cannot reset the increment on table %q while there are still rows in it",
					bean3.TableName()))
			})
		})
	})
}

func testQuery(db *DB) {
	bean1 := testValid{String: "str1"}
	bean2 := testValid{String: "str2"}

	runTests := func(db Access) {
		Convey("With no conditions", func() {
			rows, err := db.Query("SELECT string FROM test_valid WHERE string=?", "str1")
			So(err, ShouldBeNil)
			defer rows.Close()

			Convey("Then all records should have been returned", func() {
				var str string
				So(rows.Next(), ShouldBeTrue)
				So(rows.Scan(&str), ShouldBeNil)
				So(str, ShouldEqual, "str1")
				So(rows.Next(), ShouldBeFalse)
				So(rows.Err(), ShouldBeNil)
			})
		})
	}

	Convey("When calling the 'Query' method", func() {
		err := db.engine.Create([]*testValid{&bean1, &bean2}).Error
		So(err, ShouldBeNil)

		Convey("As a Standalone query", func() {
			runTests(db)
		})

		Convey("Inside a transaction", func() {
			ses := newTransaction(db)
			runTests(ses)
		})
	})
}

func testQueryRow(db *DB) {
	bean1 := testValid{String: "str1"}
	bean2 := testValid{String: "str2"}

	runTests := func(db Access) {
		Convey("With no conditions", func() {
			row := db.QueryRow("SELECT string FROM test_valid WHERE string=?", "str1")

			Convey("Then all records should have been returned", func() {
				var str string
				So(row.Scan(&str), ShouldBeNil)
				So(str, ShouldEqual, "str1")
				So(row.Err(), ShouldBeNil)
			})
		})
	}

	Convey("When calling the 'QueryRow' method", func() {
		err := db.engine.Create([]*testValid{&bean1, &bean2}).Error
		So(err, ShouldBeNil)

		Convey("As a Standalone query", func() {
			runTests(db)
		})

		Convey("Inside a transaction", func() {
			ses := newTransaction(db)
			runTests(ses)
		})
	})
}

func testDatabase(db *DB) {
	So(db.engine.AutoMigrate(&testValid{}, &testValid2{}, &testWriteFail{},
		&testDeleteFail{}), ShouldBeNil)
	Reset(func() {
		So(db.engine.Migrator().DropTable(&testValid{}, &testValid2{}, &testWriteFail{},
			&testDeleteFail{}), ShouldBeNil)
	})

	testSelectForUpdate(db)
	testIterate(db)
	testSelect(db)
	testGet(db)
	testInsert(db)
	testInsertBatch(db)
	testUpdate(db)
	testDelete(db)
	testDeleteAll(db)
	testTransaction(db)
	testResetIncrement(db)
	testQuery(db)
	testQueryRow(db)
}

func TestSqlite(t *testing.T) {
	config := conf.ServerConfig{}
	config.Log.Level = "CRITICAL"
	config.Log.LogTo = "stdout"
	config.Database.Type = SQLite
	config.Database.Address = filepath.Join(os.TempDir(), "test.db")
	config.Database.AESPassphrase = filepath.Join(os.TempDir(), "sqlite_test_passphrase.aes")

	defer func() {
		if err := os.Remove(config.Database.AESPassphrase); err != nil {
			t.Logf("Failed to delete passphrase file: %v", err)
		}

		if err := os.Remove(config.Database.Address); err != nil {
			t.Logf("Failed to delete sqlite file: %v", err)
		}
	}()

	db := NewDB(&config)
	if err := db.start(false); err != nil {
		t.Fatal(err)
	}

	defer func() {
		if err := db.close(); err != nil {
			t.Logf("Failed to close database: %v", err)
		}
	}()

	Convey("Given a Sqlite service", t, func() {
		testDatabase(db)
	})
}

func TestDatabaseStartWithNoPassPhraseFile(t *testing.T) {
	config := conf.ServerConfig{}
	config.Log.Level = "CRITICAL"
	config.Log.LogTo = "stdout"
	config.Database.Type = SQLite
	config.Database.Address = filepath.Join(os.TempDir(), "test_no_passphrase.db")
	config.Database.AESPassphrase = filepath.Join(os.TempDir(), "test_no_passphrase.aes")

	Convey("Given a test database", t, func() {
		db := NewDB(&config)

		Convey("When the database service is started", func() {
			So(db.Start(), ShouldBeNil)
			Reset(func() {
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()

				So(db.Stop(ctx), ShouldBeNil)
				So(os.Remove(config.Database.Address), ShouldBeNil)
				So(os.Remove(config.Database.AESPassphrase), ShouldBeNil)
			})

			Convey("Then there is a new passphrase file", func() {
				stats, err := os.Stat(config.Database.AESPassphrase)
				So(err, ShouldBeNil)
				So(stats, ShouldNotBeNil)

				Convey("Then the permissions of the files are secure", func() {
					So(stats.Mode().Perm(), ShouldEqual, aesFilePerm)
				})
			})
		})
	})
}

func TestDatabaseStartVersionMismatch(t *testing.T) {
	root := t.TempDir()

	config := conf.ServerConfig{}
	config.Log.Level = "CRITICAL"
	config.Log.LogTo = "stdout"
	config.Database.Type = SQLite
	config.Database.Address = filepath.Join(root, "test_version_mismatch.db")
	config.Database.AESPassphrase = filepath.Join(root, "test_version_mismatch.aes")

	Convey("Given a test database", t, func() {
		db := NewDB(&config)
		So(db.Start(), ShouldBeNil)
		Reset(func() {
			So(db.close(), ShouldBeNil)
		})

		Convey("Given that the database version does not match the program", func() {
			ver := &version{Current: "0.0.0"}
			err := db.engine.Updates(ver).Error
			So(err, ShouldBeNil)
			So(db.Stop(t.Context()), ShouldBeNil)

			Convey("When starting the database", func() {
				err := db.Start()

				Convey("Then it should return an error", func() {
					So(err, ShouldBeError, &badVersionError{exe: vers.Num, db: ver.Current})
				})
			})
		})
	})
}

type tTransaction struct {
	*Session
}

func (t *tTransaction) commit() {
	So(t.session.Commit().Error, ShouldBeNil)
}

func newTransaction(db *DB) *tTransaction {
	tx := db.engine.Begin()
	Reset(func() { tx.Rollback() })

	return &tTransaction{&Session{db: db, session: tx}}
}
