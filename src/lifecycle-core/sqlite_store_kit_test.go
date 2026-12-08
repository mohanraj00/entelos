//go:build entelos_sqlite

package lifecycle_test

// The storage port test kit on the SQLite store.

import (
	"path/filepath"
	"testing"
	"time"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
	"github.com/mohanraj00/entelos/src/lifecycle-core/storetest"
)

func openSQLite(t *testing.T, path string) *lifecycle.SQLiteStore {
	t.Helper()
	store, err := lifecycle.OpenSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func newSQLite(t *testing.T) lifecycle.Store {
	return openSQLite(t, filepath.Join(t.TempDir(), "state.db"))
}

func TestSQLiteStoragePortVectors(t *testing.T) { storetest.RunVectors(t, vectorDir, newSQLite) }

func TestSQLiteStoragePortCases(t *testing.T) {
	storetest.RunPort(t, func(t *testing.T) (lifecycle.Store, func() lifecycle.Store) {
		path := filepath.Join(t.TempDir(), "state.db")
		reopen := func() lifecycle.Store { return openSQLite(t, path) }
		return reopen(), reopen
	})
}

func TestSQLiteStoreRefusesRequestMapChanges(t *testing.T) {
	storetest.RunRequestMapRefusals(t, newSQLite(t))
}

func TestSQLiteActivationRace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	storetest.RunActivationRace(t, openSQLite(t, path), openSQLite(t, path))
}

func TestSQLiteReopensExactState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state ?#.db")
	store := openSQLite(t, path)
	reopen := func() lifecycle.Store {
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
		return openSQLite(t, path)
	}
	storetest.RunReopenExactState(t, store, reopen, newSQLite(t))
}

func TestSQLitePublisherHoldsWriteLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	storetest.RunPublisherHoldsRoot(t, openSQLite(t, path), openSQLite(t, path), func(t *testing.T, err error, elapsed time.Duration) {
		// SQLite can end the busy wait a little before the nominal timeout, so accept half of it.
		busyWait := time.Duration(lifecycle.SQLiteBusyMS/2) * time.Millisecond
		if fault, ok := err.(*lifecycle.Fault); !ok || fault.Code != "store_error" || fault.Message != lifecycle.SQLiteLockWait || elapsed < busyWait {
			t.Errorf("competing write took %s, want a lock timeout after %s: %v", elapsed, busyWait, err)
		}
	})
}

func TestSQLitePublisherSuccessBeforeCommitFailure(t *testing.T) {
	store := openSQLite(t, filepath.Join(t.TempDir(), "state.db"))
	exec := func(query string) {
		if err := lifecycle.SQLiteExec(store, query); err != nil {
			t.Fatal(err)
		}
	}
	storetest.RunPublisherBeforeCommitFailure(t, store, func() {
		exec(`CREATE TABLE broken (
			revision INTEGER REFERENCES revisions(seq) DEFERRABLE INITIALLY DEFERRED);
			CREATE TRIGGER fail_commit AFTER INSERT ON requests
			BEGIN INSERT INTO broken VALUES (-1); END;`)
	}, func() { exec("DROP TRIGGER fail_commit") })
}

func TestSQLiteLifecyclePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	storetest.RunLifecyclePath(t, func() lifecycle.Store { return openSQLite(t, path) })
}
