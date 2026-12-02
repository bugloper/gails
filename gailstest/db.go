package gailstest

import (
	"context"
	"testing"
)

// TestDB is what DB needs from a database handle; *orm.DB implements it.
// gailstest does not import orm, so apps without a database don't link one
// into their tests.
type TestDB[D any] interface {
	BeginForTest(ctx context.Context) (D, error)
}

type rollbacker interface{ Rollback() error }

// DB returns a transaction on db that is rolled back when the test ends, so
// tests can write freely without cleaning up and can run against a shared
// database. Build the app under test with the returned DB:
//
//	tx := gailstest.DB(t, db)
//	app := gailstest.New(t, build(tx))
//
// orm.Tx calls inside the code under test become savepoints, and so does
// each ORM write outside one, so a write that fails (a duplicate the test
// provokes) leaves the transaction usable, as in production. AfterCommit
// hooks never run, because the test transaction never commits; test them
// against a real commit.
func DB[D rollbacker](t testing.TB, db TestDB[D]) D {
	t.Helper()
	tx, err := db.BeginForTest(context.Background())
	if err != nil {
		t.Fatalf("gailstest: beginning test transaction: %v", err)
	}
	t.Cleanup(func() {
		if err := tx.Rollback(); err != nil {
			t.Errorf("gailstest: rolling back test transaction: %v", err)
		}
	})
	return tx
}
