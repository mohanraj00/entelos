//go:build entelos_sqlite

package lifecycle

// Test access for the external SQLite tests.

const (
	SQLiteBusyMS   = sqliteBusyMS
	SQLiteLockWait = sqliteLockWait
)

// SQLiteExec runs a statement on the database of a store.
func SQLiteExec(s *SQLiteStore, query string) error {
	_, err := s.db.Exec(query)
	return err
}
