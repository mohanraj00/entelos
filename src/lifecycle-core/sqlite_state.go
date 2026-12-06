//go:build entelos_sqlite

package lifecycle

import (
	"database/sql"
)

const sqliteSchema = `
CREATE TABLE store (id TEXT NOT NULL);
CREATE TABLE revisions (seq INTEGER PRIMARY KEY, cursor TEXT NOT NULL UNIQUE);
CREATE TABLE envelopes (
	ref TEXT PRIMARY KEY, since INTEGER NOT NULL REFERENCES revisions(seq), body BLOB NOT NULL
) WITHOUT ROWID;
CREATE TABLE requests (
	key TEXT PRIMARY KEY, since INTEGER NOT NULL REFERENCES revisions(seq),
	payload_ref TEXT NOT NULL, result BLOB NOT NULL
) WITHOUT ROWID;
CREATE TABLE state (
	path TEXT NOT NULL, since INTEGER NOT NULL REFERENCES revisions(seq),
	until INTEGER REFERENCES revisions(seq), value TEXT NOT NULL,
	PRIMARY KEY(path, since)
) WITHOUT ROWID;
CREATE UNIQUE INDEX state_live ON state(path) WHERE until IS NULL;
`

func (s *sqliteSnapshot) copyEntries() map[string]string {
	out := make(map[string]string, len(s.entries))
	for k, v := range s.entries {
		out[k] = v
	}
	return out
}

func (s *sqliteSnapshot) view(source *SQLiteStore) *View {
	return newView(source, s.cursor, cloneState(s.state), s.copyEntries())
}

func sqliteReadRequests(q sqliteQuery, seq int64) (Object, error) {
	rows, err := q.Query("SELECT key, payload_ref, result FROM requests WHERE since <= ?", seq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	requests := Object{}
	for rows.Next() {
		var key, digest string
		var raw []byte
		if err := rows.Scan(&key, &digest, &raw); err != nil {
			return nil, err
		}
		result, err := Decode(raw)
		if err != nil {
			return nil, err
		}
		requests[key] = Object{"payload_ref": digest, "result": result}
	}
	return requests, rows.Err()
}

func sqliteReadState(q sqliteQuery, seq int64) (Object, error) {
	rows, err := q.Query(`SELECT path, value FROM state
		WHERE since <= ? AND (until IS NULL OR ? < until) ORDER BY path`, seq, seq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	state, err := RebuildState(func(add func(path, value string) error) error {
		for rows.Next() {
			var path, raw string
			if err := rows.Scan(&path, &raw); err != nil {
				return err
			}
			if err := add(path, raw); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return state, rows.Err()
}

func sqliteStateChanges(base *sqliteSnapshot, view *View) (Object, StateChanges, error) {
	return DiffState(base.state, view.State, base.seq != 0)
}

func sqliteWrite(tx *sql.Tx, rev sqliteRevision, key, digest string, result []byte, envelopes map[string][]byte, changes StateChanges) error {
	if _, err := tx.Exec("INSERT INTO revisions (seq, cursor) VALUES (?, ?)", rev.seq, rev.cursor); err != nil {
		return err
	}
	if _, err := tx.Exec("INSERT INTO requests (key, since, payload_ref, result) VALUES (?, ?, ?, ?)", key, rev.seq, digest, result); err != nil {
		return err
	}
	for ref, raw := range envelopes {
		if _, err := tx.Exec("INSERT INTO envelopes (ref, since, body) VALUES (?, ?, ?) ON CONFLICT(ref) DO NOTHING", ref, rev.seq, raw); err != nil {
			return err
		}
	}
	for path, value := range changes {
		if _, err := tx.Exec("UPDATE state SET until = ? WHERE path = ? AND until IS NULL", rev.seq, path); err != nil {
			return err
		}
		if value != nil {
			if _, err := tx.Exec("INSERT INTO state (path, since, value) VALUES (?, ?, ?)", path, rev.seq, *value); err != nil {
				return err
			}
		}
	}
	return nil
}
