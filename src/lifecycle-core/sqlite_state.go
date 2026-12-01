//go:build entelos_sqlite

package lifecycle

import (
	"database/sql"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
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

// The separator sorts below all bytes allowed in a segment, so all of a
// node's children follow it before the next sibling.
const sqliteSeparator = "\x01"

var (
	sqliteEscape   = strings.NewReplacer("~", "~0", sqliteSeparator, "~1", "\x00", "~2")
	sqliteUnescape = strings.NewReplacer("~2", "\x00", "~1", sqliteSeparator, "~0", "~")
)

// Fixed-width positions sort in array order. Paths sort before their children.
func sqliteIndex(i int) string { return strconv.FormatUint(uint64(i)+(1<<63), 16) }

func (s *sqliteSnapshot) copyEntries() map[string]string {
	out := make(map[string]string, len(s.entries))
	for k, v := range s.entries {
		out[k] = v
	}
	return out
}

func (s *sqliteSnapshot) view(source *SQLiteStore) *View {
	return newView(source, s.cursor, sqliteClone(s.state).(Object), s.copyEntries())
}

func sqliteClone(value any) any {
	switch x := value.(type) {
	case Object:
		out := maps.Clone(x)
		for k, v := range x {
			switch v.(type) {
			case Object, Array:
				out[k] = sqliteClone(v)
			}
		}
		return out
	case Array:
		out := slices.Clone(x)
		for i, v := range x {
			switch v.(type) {
			case Object, Array:
				out[i] = sqliteClone(v)
			}
		}
		return out
	default:
		return x
	}
}

// Request records are canonical JSON from an earlier write.
func sqliteSameJSON(a, b any) bool {
	switch x := b.(type) {
	case Object:
		y, ok := a.(Object)
		if !ok || len(x) != len(y) {
			return false
		}
		for key, value := range x {
			old, has := y[key]
			if !has || !sqliteSameJSON(old, value) {
				return false
			}
		}
		return true
	case Array:
		y, ok := a.(Array)
		if !ok || len(x) != len(y) {
			return false
		}
		for i, value := range x {
			if !sqliteSameJSON(y[i], value) {
				return false
			}
		}
		return true
	default:
		return sqliteSameScalar(a, b)
	}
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

type sqliteContainer struct {
	path, key string
	value     any
}

func (parent *sqliteContainer) add(key string, value any) error {
	switch x := parent.value.(type) {
	case Object:
		x[sqliteUnescape.Replace(key)] = value
	case Array:
		if key != sqliteIndex(len(x)) {
			return NewFault("invalid_store", "invalid SQLite array position", "store")
		}
		parent.value = append(x, value)
	}
	return nil
}

func sqliteReadState(q sqliteQuery, seq int64) (Object, error) {
	rows, err := q.Query(`SELECT path, value FROM state
		WHERE since <= ? AND (until IS NULL OR ? < until) ORDER BY path`, seq, seq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stack := []sqliteContainer{{value: Object{}}}
	finish := func() error {
		last := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		return stack[len(stack)-1].add(last.key, last.value)
	}
	for rows.Next() {
		var path, raw string
		if err := rows.Scan(&path, &raw); err != nil {
			return nil, err
		}
		split := strings.LastIndexByte(path, sqliteSeparator[0])
		if split < 0 {
			return nil, NewFault("invalid_store", "invalid SQLite state path", "store")
		}
		for len(stack) > 1 && stack[len(stack)-1].path != path[:split] {
			if err := finish(); err != nil {
				return nil, err
			}
		}
		parent := &stack[len(stack)-1]
		if parent.path != path[:split] {
			return nil, NewFault("invalid_store", "missing SQLite state parent", "store")
		}
		key := path[split+1:]
		switch raw {
		case "{":
			stack = append(stack, sqliteContainer{path, key, Object{}})
		case "[":
			stack = append(stack, sqliteContainer{path, key, Array{}})
		default:
			value, err := Decode([]byte(raw))
			if err != nil {
				return nil, err
			}
			if err := parent.add(key, value); err != nil {
				return nil, err
			}
		}
	}
	for len(stack) > 1 {
		if err := finish(); err != nil {
			return nil, err
		}
	}
	return stack[0].value.(Object), rows.Err()
}

type sqliteAbsent struct{}

// A nil value closes the preceding version without adding a new one.
type sqliteChanges map[string]*string

func sqliteStateChanges(base *sqliteSnapshot, view *View) (Object, sqliteChanges, error) {
	if !sqliteSameJSON(base.state["requests"], view.State["requests"]) {
		return nil, nil, NewFault("invalid_store", "request records are managed by the store", "store")
	}
	before := base.state
	if base.seq == 0 {
		before = nil // No entries on disk before the first write.
	}
	after := copyObject(view.State)
	delete(after, "requests")
	changes := sqliteChanges{}
	state, err := changes.object("", before, after)
	return state, changes, err
}

func (c sqliteChanges) object(path string, before, after Object) (Object, error) {
	out := make(Object, len(after))
	for key, value := range after {
		if !utf8.ValidString(key) {
			return nil, NewFault("invalid_record", "state key is not UTF-8", "store")
		}
		old, ok := before[key]
		if ok && sqliteSameScalar(old, value) {
			out[key] = old
			continue
		}
		if !ok {
			old = sqliteAbsent{}
		}
		var err error
		out[key], err = c.visit(path+sqliteSeparator+sqliteEscape.Replace(key), old, value)
		if err != nil {
			return nil, err
		}
	}
	for key, value := range before {
		if _, ok := after[key]; !ok && (path != "" || key != "requests") {
			c.remove(path+sqliteSeparator+sqliteEscape.Replace(key), value)
		}
	}
	return out, nil
}

func sqliteSameScalar(a, b any) bool {
	switch x := b.(type) {
	case nil, bool, string, Int, int:
		return a == b
	case float64:
		y, ok := a.(float64)
		return ok && math.Float64bits(x) == math.Float64bits(y)
	default:
		return false
	}
}

func (c sqliteChanges) visit(path string, before, after any) (any, error) {
	switch next := asArray(after).(type) {
	case Object:
		old, ok := before.(Object)
		if !ok {
			c.remove(path, before)
			marker := "{"
			c[path] = &marker
		}
		return c.object(path, old, next)
	case Array:
		old, ok := before.(Array)
		if !ok {
			c.remove(path, before)
			marker := "["
			c[path] = &marker
		}
		out := make(Array, len(next))
		for i, value := range next {
			var previous any = sqliteAbsent{}
			if i < len(old) {
				previous = old[i]
			}
			if sqliteSameScalar(previous, value) {
				out[i] = previous
				continue
			}
			var err error
			out[i], err = c.visit(path+sqliteSeparator+sqliteIndex(i), previous, value)
			if err != nil {
				return nil, err
			}
		}
		for i := len(next); i < len(old); i++ {
			c.remove(path+sqliteSeparator+sqliteIndex(i), old[i])
		}
		return out, nil
	default:
		c.remove(path, before)
		raw := Encode(after)
		decoded, err := Decode(raw)
		value := string(raw)
		c[path] = &value
		return decoded, err
	}
}

func (c sqliteChanges) remove(path string, value any) {
	switch x := value.(type) {
	case sqliteAbsent:
		return
	case Object:
		for k, v := range x {
			c.remove(path+sqliteSeparator+sqliteEscape.Replace(k), v)
		}
	case Array:
		for i, v := range x {
			c.remove(path+sqliteSeparator+sqliteIndex(i), v)
		}
	}
	c[path] = nil
}

func sqliteWrite(tx *sql.Tx, rev sqliteRevision, key, digest string, result []byte, envelopes map[string][]byte, changes sqliteChanges) error {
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
