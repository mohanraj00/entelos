//go:build entelos_sqlite

package lifecycle

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	sqlite "modernc.org/sqlite"
)

const (
	sqliteBusyMS          = 1000
	sqliteCheckpointPages = 1000
	sqliteApplicationID   = 0x454e544c
	sqliteSchemaVersion   = 1
	sqliteLockWait        = "SQLite lock wait expired"
)

// SQLiteStore is an experimental local adapter of the storage port.
type SQLiteStore struct {
	db *sql.DB
	id string

	mu       sync.Mutex
	snapshot *sqliteSnapshot
}

type sqliteRevision struct {
	seq    int64
	cursor string
}

type sqliteSnapshot struct {
	sqliteRevision
	state   Object
	entries map[string]string
}

var _ Store = (*SQLiteStore)(nil)

// OpenSQLiteStore opens or creates a local store file. The caller owns the
// directory and must keep it private. This API requires entelos_sqlite.
func OpenSQLiteStore(path string) (*SQLiteStore, error) {
	if path == "" {
		return nil, NewFault("invalid_store", "a SQLite store file is required", "store")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, sqliteFault(err)
	}
	if err := sqlitePrepareFile(path); err != nil {
		return nil, err
	}

	options := url.Values{"mode": {"rw"}, "_txlock": {"immediate"}, "_pragma": {
		fmt.Sprintf("busy_timeout(%d)", sqliteBusyMS), "synchronous(FULL)", "foreign_keys(ON)",
		fmt.Sprintf("wal_autocheckpoint(%d)", sqliteCheckpointPages),
	}}
	dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: options.Encode()}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, sqliteFault(err)
	}
	s := &SQLiteStore{db: db}
	if err := s.initialize(); err != nil {
		db.Close()
		return nil, sqliteFault(err)
	}
	return s, nil
}

// Closing a separate descriptor can release SQLite's file locks in this
// process. Finish creating the file before another open can use it.
var sqliteCreateMu sync.Mutex

func sqlitePrepareFile(path string) error {
	sqliteCreateMu.Lock()
	defer sqliteCreateMu.Unlock()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	switch {
	case err == nil:
		if err := f.Close(); err != nil {
			return sqliteFault(err)
		}
	case errors.Is(err, os.ErrExist):
		info, err := os.Lstat(path)
		if err != nil {
			return sqliteFault(err)
		}
		if !info.Mode().IsRegular() {
			return NewFault("invalid_store", "SQLite store must be a regular file", "store")
		}
	default:
		return sqliteFault(err)
	}

	return nil
}

func (s *SQLiteStore) initialize() error {
	ctx := context.Background()
	// An existing store needs no write lock to open.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	var appID int
	err = tx.QueryRow("PRAGMA application_id").Scan(&appID)
	tx.Rollback()
	if err != nil {
		return err
	}
	if appID == 0 {
		if err := s.createSchema(); err != nil {
			return err
		}
	} else if appID != sqliteApplicationID {
		return NewFault("invalid_store", "unrecognized SQLite store", "store")
	}

	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version != sqliteSchemaVersion {
		return NewFault("invalid_store", "unknown SQLite store version", "store")
	}
	var journal string
	if err := s.db.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil {
		return err
	}
	if journal != "wal" {
		if err := s.db.QueryRow("PRAGMA journal_mode=WAL").Scan(&journal); err != nil {
			return err
		}
		if journal != "wal" {
			return NewFault("invalid_store", "SQLite store requires WAL", "store")
		}
	}
	return s.db.QueryRow("SELECT id FROM store").Scan(&s.id)
}

func (s *SQLiteStore) createSchema() error {
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var appID, objects int
	if err := tx.QueryRow("PRAGMA application_id").Scan(&appID); err != nil {
		return err
	}
	if appID == sqliteApplicationID {
		return nil // Another opener initialized it.
	}
	if err := tx.QueryRow("SELECT count(*) FROM sqlite_schema").Scan(&objects); err != nil {
		return err
	}
	if appID != 0 || objects != 0 {
		return NewFault("invalid_store", "unrecognized SQLite store", "store")
	}
	if _, err := tx.Exec(sqliteSchema); err != nil {
		return err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return sqliteFault(err)
	}
	if _, err := tx.Exec("INSERT INTO store (id) VALUES (?)", hex.EncodeToString(id[:])); err != nil {
		return err
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA application_id=%d; PRAGMA user_version=%d", sqliteApplicationID, sqliteSchemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

// Close releases the store's database connections. Finish using its views first.
func (s *SQLiteStore) Close() error { return s.db.Close() }

func (s *SQLiteStore) runsCommitSteps() {}

func sqliteFault(err error) error {
	if err == nil {
		return nil
	}
	var fault *Fault
	if errors.As(err, &fault) {
		return fault
	}
	var dbErr *sqlite.Error
	if errors.As(err, &dbErr) && dbErr.Code()&0xff == 5 { // SQLITE_BUSY
		return NewFault("store_error", sqliteLockWait, "store")
	}
	return NewFault("store_error", err.Error(), "store")
}

type sqliteQuery interface {
	QueryRow(string, ...any) *sql.Row
	Query(string, ...any) (*sql.Rows, error)
}

func sqliteHead(q sqliteQuery) (sqliteRevision, error) {
	var rev sqliteRevision
	err := q.QueryRow("SELECT seq, cursor FROM revisions ORDER BY seq DESC LIMIT 1").Scan(&rev.seq, &rev.cursor)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return rev, err
}

func sqliteResolve(q sqliteQuery, cursor any) (sqliteRevision, error) {
	if cursor == nil {
		return sqliteHead(q)
	}
	at, err := cursorAt(cursor, "")
	if err != nil || at == "" {
		return sqliteRevision{}, err
	}
	rev := sqliteRevision{cursor: at}
	err = q.QueryRow("SELECT seq FROM revisions WHERE cursor = ?", at).Scan(&rev.seq)
	if errors.Is(err, sql.ErrNoRows) {
		err = NewFault("unknown_cursor", "cursor is not in accepted history", "store")
	}
	return rev, err
}

func (s *SQLiteStore) Read(cursor any) (*View, error) {
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, sqliteFault(err)
	}
	defer tx.Rollback()
	rev, err := sqliteResolve(tx, cursor)
	if err != nil {
		return nil, sqliteFault(err)
	}
	snapshot, err := s.loadSnapshot(tx, rev)
	if err != nil {
		return nil, sqliteFault(err)
	}
	return snapshot.view(s), nil
}

func (s *SQLiteStore) loadSnapshot(q sqliteQuery, rev sqliteRevision) (*sqliteSnapshot, error) {
	s.mu.Lock()
	cached := s.snapshot
	s.mu.Unlock()
	if cached != nil && cached.sqliteRevision == rev {
		return cached, nil
	}
	data := &sqliteSnapshot{sqliteRevision: rev, state: EmptyState(), entries: map[string]string{}}
	if rev.seq == 0 {
		return data, nil
	}
	state, err := sqliteReadState(q, rev.seq)
	if err != nil {
		return nil, err
	}
	data.state = state
	requests, err := sqliteReadRequests(q, rev.seq)
	if err != nil {
		return nil, err
	}
	data.state["requests"] = requests
	rows, err := q.Query("SELECT ref FROM envelopes WHERE since <= ?", rev.seq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			return nil, err
		}
		if !refPattern.MatchString(ref) {
			return nil, NewFault("invalid_store", "invalid SQLite envelope reference", "store")
		}
		data.entries["o-"+ref[7:]] = ref
	}
	return data, rows.Err()
}

func (s *SQLiteStore) History(cursor string) ([]string, error) {
	if cursor == "" {
		return nil, nil
	}
	// The revision index is append-only, so this bound stays fixed.
	rev, err := sqliteResolve(s.db, cursor)
	if err != nil {
		return nil, sqliteFault(err)
	}
	rows, err := s.db.Query("SELECT cursor FROM revisions WHERE seq <= ? ORDER BY seq DESC", rev.seq)
	if err != nil {
		return nil, sqliteFault(err)
	}
	defer rows.Close()
	var cursors []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, sqliteFault(err)
		}
		cursors = append(cursors, id)
	}
	return cursors, sqliteFault(rows.Err())
}

func (s *SQLiteStore) object(handle string) ([]byte, error) {
	var raw []byte
	err := s.db.QueryRow("SELECT body FROM envelopes WHERE ref = ?", handle).Scan(&raw)
	return raw, sqliteFault(err)
}

func sqliteReuse(q sqliteQuery, key, digest string) (Object, error) {
	var previous, cursor string
	var raw []byte
	err := q.QueryRow(`SELECT r.payload_ref, r.result, v.cursor
		FROM requests r JOIN revisions v ON v.seq = r.since WHERE r.key = ?`, key).Scan(&previous, &raw, &cursor)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if previous != digest {
		return nil, NewFault("idempotency_conflict", "key was used for another payload", "")
	}
	result, err := Decode(raw)
	if err != nil {
		return nil, err
	}
	return Object{"cursor": cursor, "result": result, "reused": true}, nil
}

func (s *SQLiteStore) prepare(expected any, key, digest string) (*sqliteSnapshot, Object, error) {
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	reused, err := sqliteReuse(tx, key, digest)
	if reused != nil || err != nil {
		return nil, reused, err
	}
	rev, err := sqliteHead(tx)
	if err != nil {
		return nil, nil, err
	}
	if expected != rev.cursor {
		return nil, nil, NewFault("stale_revision", "capture the current root and re-evaluate", "")
	}
	data, err := s.loadSnapshot(tx, rev)
	return data, nil, err
}

func (s *SQLiteStore) Transact(expected, key, payload any, apply func(*View) (any, error)) (Object, error) {
	k, err := checkKey(key)
	if err != nil {
		return nil, err
	}
	digest := requestDigest(payload)
	base, reused, err := s.prepare(expected, k, digest)
	if base == nil {
		return reused, sqliteFault(err)
	}

	view := base.view(s)
	result, err := apply(view)
	if err != nil {
		return nil, err
	}
	raw := Encode(result)
	savedResult, err := Decode(raw)
	if err != nil {
		return nil, err
	}

	next := sqliteRevision{seq: base.seq + 1}
	next.cursor = strings.Join([]string{"sqlite", s.id, strconv.FormatInt(next.seq, 10)}, ":")
	state, changes, err := sqliteStateChanges(base, view)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return nil, sqliteFault(err)
	}
	defer tx.Rollback()
	head, err := sqliteHead(tx)
	if err != nil {
		return nil, sqliteFault(err)
	}
	if head != base.sqliteRevision {
		return nil, NewFault("stale_revision", "root CAS lost; no state/outbox was published", "")
	}
	if err := sqliteWrite(tx, next, k, digest, raw, view.pending, changes); err != nil {
		return nil, sqliteFault(err)
	}
	if err := runSteps(view.steps); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, sqliteFault(err)
	}

	requests := copyObject(base.state["requests"].(Object))
	requests[k] = Object{"payload_ref": digest, "result": savedResult}
	state["requests"] = requests
	entries := base.copyEntries()
	for ref := range view.pending {
		entries["o-"+ref[7:]] = ref
	}
	s.mu.Lock()
	if s.snapshot == nil || s.snapshot.seq < next.seq {
		s.snapshot = &sqliteSnapshot{sqliteRevision: next, state: state, entries: entries}
	}
	s.mu.Unlock()
	return Object{"cursor": next.cursor, "result": result, "reused": false}, nil
}
