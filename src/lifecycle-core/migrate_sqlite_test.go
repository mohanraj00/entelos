//go:build entelos_sqlite

package lifecycle

import (
	"path/filepath"
	"testing"
)

func TestMigrationOfSQLiteHostReviews(t *testing.T) {
	store := must(OpenSQLiteStore(filepath.Join(t.TempDir(), "state.db")))
	t.Cleanup(func() { store.Close() })
	want := writeMigrationReviews(t, store)
	checkMigrationReviews(t, store, func(t *testing.T) Store {
		path := filepath.Join(t.TempDir(), "copy.db")
		if _, err := store.db.Exec("VACUUM INTO ?", path); err != nil {
			t.Fatal(err)
		}
		copy := must(OpenSQLiteStore(path))
		t.Cleanup(func() { copy.Close() })
		return copy
	}, want)
}
