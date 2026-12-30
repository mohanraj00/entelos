package pgstore

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"regexp"
	"strconv"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

var refPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// refreshLimit is the largest count of revisions that a cache refresh
// applies. A larger gap rebuilds the state from all its rows.
const refreshLimit = 1000

// Store is one named store of the PostgreSQL adapter. It implements
// lifecycle.Store, and it runs the commit steps of each write. Its methods
// are safe for concurrent use. More than one Store value, in one process
// or in more than one, can use the same named store.
type Store struct {
	lifecycle.CommitSteps
	pool         *pgxpool.Pool
	id           int64
	uid          string
	scopeIndexed bool

	mu    sync.Mutex
	cache *snapshot
}

var _ lifecycle.Store = (*Store)(nil)

// snapshot is the state at one revision, with its "requests" field. The
// cache owns it: a view gets a copy.
type snapshot struct {
	seq     int64
	cursor  string
	state   lifecycle.Object
	entries map[string]string
}

func (s *snapshot) view(r reader) *lifecycle.View {
	return lifecycle.NewStoreView(r, s.cursor, s.state, s.entries)
}

// reader reads the object bodies of one store.
type reader struct {
	s   *Store
	seq int64
}

func (r reader) ReadObject(handle string) ([]byte, error) {
	var body []byte
	err := r.s.pool.QueryRow(context.Background(), "SELECT body FROM entelos.objects WHERE store_id = $1 AND ref = $2",
		r.s.id, handle).Scan(&body)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, lifecycle.NewFault("artifact_unavailable", handle, "store")
	}
	return body, fault(err)
}

// EachObject reads the bodies in one query. The view gives the handles in
// byte order, which is the order of the "C" collation of ref.
func (r reader) EachObject(handles []string, visit func(body []byte) error) error {
	ctx := context.Background()
	rows, err := r.s.pool.Query(ctx, "SELECT body FROM entelos.objects WHERE store_id = $1 AND ref = ANY($2) ORDER BY ref",
		r.s.id, handles)
	if err != nil {
		return fault(err)
	}
	defer rows.Close()
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			return fault(err)
		}
		if err := visit(body); err != nil {
			return err
		}
	}
	return fault(rows.Err())
}

func (s *Store) readOnly(ctx context.Context) (pgx.Tx, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	return tx, fault(err)
}

func (s *Store) head(ctx context.Context, q querier) (int64, string, error) {
	var seq int64
	var cursor string
	err := q.QueryRow(ctx, "SELECT head_seq, head_cursor FROM entelos.stores WHERE id = $1", s.id).Scan(&seq, &cursor)
	return seq, cursor, err
}

// HeadCursor gives the current root cursor without loading state. The
// cursor of an empty store is "".
func (s *Store) HeadCursor(ctx context.Context) (string, error) {
	_, cursor, err := s.head(ctx, s.pool)
	return cursor, fault(err)
}

// resolve gives the sequence number of an accepted cursor.
func (s *Store) resolve(ctx context.Context, q querier, cursor string) (int64, error) {
	var seq int64
	err := q.QueryRow(ctx, "SELECT seq FROM entelos.revisions WHERE store_id = $1 AND cursor = $2", s.id, cursor).Scan(&seq)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, lifecycle.NewFault("unknown_cursor", "cursor is not in accepted history", "store")
	}
	return seq, err
}

// Read gives an immutable view at a cursor. A nil cursor is the current
// root, and an empty cursor is the empty state.
func (s *Store) Read(cursor any) (*lifecycle.View, error) {
	r := reader{s: s}
	if cursor == "" {
		return lifecycle.NewStoreView(r, "", lifecycle.EmptyState(), map[string]string{}), nil
	}
	at, ok := cursor.(string)
	if cursor != nil && !ok {
		return nil, lifecycle.NewFault("unknown_cursor", "cursor is not in accepted history", "store")
	}
	ctx := context.Background()
	tx, err := s.readOnly(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var seq int64
	if cursor == nil {
		seq, at, err = s.head(ctx, tx)
	} else {
		seq, err = s.resolve(ctx, tx, at)
	}
	if err != nil {
		return nil, fault(err)
	}
	snap, err := s.snapshot(ctx, tx, seq, at)
	if err != nil {
		return nil, fault(err)
	}
	r.seq = seq
	return snap.view(r), nil
}

// History lists the accepted cursors up to cursor, newest first.
func (s *Store) History(cursor string) ([]string, error) {
	if cursor == "" {
		return nil, nil
	}
	ctx := context.Background()
	// The revisions are append-only, so this bound stays fixed.
	seq, err := s.resolve(ctx, s.pool, cursor)
	if err != nil {
		return nil, fault(err)
	}
	rows, err := s.pool.Query(ctx, "SELECT cursor FROM entelos.revisions WHERE store_id = $1 AND seq <= $2 ORDER BY seq DESC", s.id, seq)
	if err != nil {
		return nil, fault(err)
	}
	cursors, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return cursors, fault(err)
}

// snapshot gives the state at a revision. It uses the cache, refreshes the
// cache to a later revision, or rebuilds the state from its rows.
func (s *Store) snapshot(ctx context.Context, q querier, seq int64, cursor string) (*snapshot, error) {
	s.mu.Lock()
	cached := s.cache
	s.mu.Unlock()
	var next *snapshot
	var err error
	switch {
	case cached != nil && cached.seq == seq:
		return cached, nil
	case cached != nil && seq > cached.seq && seq-cached.seq <= refreshLimit:
		next, err = s.refresh(ctx, q, cached, seq, cursor)
	default:
		next, err = s.load(ctx, q, seq, cursor)
	}
	if err != nil {
		return nil, err
	}
	s.keep(next)
	return next, nil
}

// keep caches a snapshot if it is later than the cached one.
func (s *Store) keep(next *snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache == nil || s.cache.seq < next.seq {
		s.cache = next
	}
}

// load rebuilds the state at a revision from all its rows.
func (s *Store) load(ctx context.Context, q querier, seq int64, cursor string) (*snapshot, error) {
	snap := &snapshot{seq: seq, cursor: cursor, state: lifecycle.EmptyState(), entries: map[string]string{}}
	if seq == 0 {
		return snap, nil
	}
	rows, err := q.Query(ctx, `SELECT path, value FROM entelos.state
		WHERE store_id = $1 AND since <= $2 AND (until IS NULL OR until > $2) ORDER BY path`, s.id, seq)
	if err != nil {
		return nil, err
	}
	state, err := lifecycle.RebuildState(func(add func(path, value string) error) error {
		defer rows.Close()
		for rows.Next() {
			var path, value string
			if err := rows.Scan(&path, &value); err != nil {
				return err
			}
			if err := add(path, value); err != nil {
				return err
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	snap.state = state
	requests := lifecycle.Object{}
	if err := s.addRequests(ctx, q, requests, 0, seq); err != nil {
		return nil, err
	}
	snap.state["requests"] = requests
	return snap, s.addObjects(ctx, q, snap.entries, 0, seq)
}

// refresh applies the rows of the revisions after a cached snapshot.
func (s *Store) refresh(ctx context.Context, q querier, cached *snapshot, seq int64, cursor string) (*snapshot, error) {
	changes := lifecycle.StateChanges{}
	rows, err := q.Query(ctx, `SELECT path FROM entelos.state
		WHERE store_id = $1 AND until > $2 AND until <= $3 AND since <= $2`, s.id, cached.seq, seq)
	if err != nil {
		return nil, err
	}
	closed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	for _, path := range closed {
		changes[path] = nil
	}
	rows, err = q.Query(ctx, `SELECT path, value FROM entelos.state
		WHERE store_id = $1 AND since > $2 AND since <= $3 AND (until IS NULL OR until > $3)`, s.id, cached.seq, seq)
	if err != nil {
		return nil, err
	}
	var path, value string
	if _, err := pgx.ForEachRow(rows, []any{&path, &value}, func() error {
		v := value
		changes[path] = &v
		return nil
	}); err != nil {
		return nil, err
	}
	// Apply changes a copy. The cached state and its request map do not change.
	state := maps.Clone(cached.state)
	requests := maps.Clone(state["requests"].(lifecycle.Object))
	delete(state, "requests")
	if state, err = changes.Apply(state); err != nil {
		return nil, err
	}
	if err := s.addRequests(ctx, q, requests, cached.seq, seq); err != nil {
		return nil, err
	}
	state["requests"] = requests
	next := &snapshot{seq: seq, cursor: cursor, state: state, entries: maps.Clone(cached.entries)}
	return next, s.addObjects(ctx, q, next.entries, cached.seq, seq)
}

// addRequests adds the request records of the revisions after "after", up
// to "upto".
func (s *Store) addRequests(ctx context.Context, q querier, requests lifecycle.Object, after, upto int64) error {
	rows, err := q.Query(ctx, "SELECT key, payload_ref, result FROM entelos.requests WHERE store_id = $1 AND since > $2 AND since <= $3",
		s.id, after, upto)
	if err != nil {
		return err
	}
	var key, raw []byte
	var digest string
	_, err = pgx.ForEachRow(rows, []any{&key, &digest, &raw}, func() error {
		result, err := lifecycle.Decode(raw)
		if err != nil {
			return err
		}
		requests[string(key)] = lifecycle.Object{"payload_ref": digest, "result": result}
		return nil
	})
	return err
}

// addObjects adds the objects of the revisions after "after", up to
// "upto", to the entries of a view.
func (s *Store) addObjects(ctx context.Context, q querier, entries map[string]string, after, upto int64) error {
	rows, err := q.Query(ctx, "SELECT ref FROM entelos.objects WHERE store_id = $1 AND since > $2 AND since <= $3", s.id, after, upto)
	if err != nil {
		return err
	}
	var ref string
	_, err = pgx.ForEachRow(rows, []any{&ref}, func() error {
		if !refPattern.MatchString(ref) {
			return lifecycle.NewFault("invalid_store", "invalid object reference", "store")
		}
		entries["o-"+ref[7:]] = ref
		return nil
	})
	return err
}

// reuse finds an earlier success of a request key. It gives nil if the key
// has no earlier success.
func (s *Store) reuse(ctx context.Context, q querier, key, digest string) (lifecycle.Object, error) {
	var previous, cursor string
	var raw []byte
	err := q.QueryRow(ctx, `SELECT r.payload_ref, r.result, v.cursor FROM entelos.requests r
		JOIN entelos.revisions v ON v.store_id = r.store_id AND v.seq = r.since
		WHERE r.store_id = $1 AND r.key = $2`, s.id, []byte(key)).Scan(&previous, &raw, &cursor)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if previous != digest {
		return nil, lifecycle.NewFault("idempotency_conflict", "key was used for another payload", "")
	}
	result, err := lifecycle.Decode(raw)
	if err != nil {
		return nil, err
	}
	return lifecycle.Object{"cursor": cursor, "result": result, "reused": true}, nil
}

// prepare gives the head snapshot for a write, or the original result of
// the key. It holds no lock.
func (s *Store) prepare(ctx context.Context, expected any, key, digest string) (*snapshot, lifecycle.Object, error) {
	tx, err := s.readOnly(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback(ctx)
	reused, err := s.reuse(ctx, tx, key, digest)
	if reused != nil || err != nil {
		return nil, reused, err
	}
	seq, cursor, err := s.head(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	if expected != cursor {
		return nil, nil, lifecycle.NewFault("stale_revision", "capture the current root and re-evaluate", "")
	}
	snap, err := s.snapshot(ctx, tx, seq, cursor)
	return snap, nil, err
}

// Transact runs apply on the current view and publishes the result only if
// the root is still the expected revision. The view has an empty requests
// map that apply must leave alone. A request key that already
// succeeded gives its original result. apply runs outside each
// transaction. The write takes the row lock of the store with NOWAIT: if
// another write holds it, Transact gives stale_revision at once.
func (s *Store) Transact(expected, key, payload any, apply func(*lifecycle.View) (any, error)) (lifecycle.Object, error) {
	k, err := lifecycle.CheckRequestKey(key)
	if err != nil {
		return nil, err
	}
	digest := lifecycle.RequestDigest(payload)
	ctx := context.Background()
	base, reused, err := s.prepare(ctx, expected, k, digest)
	if base == nil {
		return reused, fault(err)
	}
	writeState := maps.Clone(base.state)
	writeState["requests"] = lifecycle.Object{}
	view := lifecycle.NewStoreView(reader{s: s, seq: base.seq}, base.cursor, writeState, base.entries)
	requestsView := view.State["requests"].(lifecycle.Object)
	result, err := apply(view)
	if err != nil {
		return nil, err
	}
	// DiffState compares values, so it cannot detect an equal replacement map.
	if requests, ok := view.State["requests"].(lifecycle.Object); !ok || len(requests) != 0 ||
		reflect.ValueOf(requests).UnsafePointer() != reflect.ValueOf(requestsView).UnsafePointer() {
		return nil, lifecycle.NewFault("invalid_store", "request records are managed by the store", "store")
	}
	raw := lifecycle.Encode(result)
	savedResult, err := lifecycle.Decode(raw)
	if err != nil {
		return nil, err
	}
	state, changes, err := lifecycle.DiffState(writeState, view.State, base.seq != 0)
	if err != nil {
		return nil, err
	}
	staged := view.Staged()
	next := &snapshot{seq: base.seq + 1, entries: maps.Clone(base.entries)}
	next.cursor = "pg:" + s.uid + ":" + strconv.FormatInt(next.seq, 10)

	reused, err = s.write(ctx, base, next, k, digest, raw, staged, changes, view)
	if reused != nil || err != nil {
		return reused, err
	}
	requests := maps.Clone(base.state["requests"].(lifecycle.Object))
	requests[k] = lifecycle.Object{"payload_ref": digest, "result": savedResult}
	state["requests"] = requests
	next.state = state
	for ref := range staged {
		next.entries["o-"+ref[7:]] = ref
	}
	s.keep(next)
	return lifecycle.Object{"cursor": next.cursor, "result": result, "reused": false}, nil
}

// write publishes one revision in one transaction. The row lock of the
// store is the compare-and-swap. It gives the original result if another
// write of the same key committed first. An error of a commit step stays
// as it is, and each database error is a fault.
func (s *Store) write(ctx context.Context, base, next *snapshot, key, digest string, result []byte,
	staged map[string][]byte, changes lifecycle.StateChanges, view *lifecycle.View) (lifecycle.Object, error) {
	// The staged bytes are final, so this work does not need the row lock.
	scopeRefs, scopes, indexed := s.stagedScopes(staged)
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, fault(err)
	}
	defer tx.Rollback(ctx)
	// A stopped holder releases the lock after this time.
	if _, err := tx.Exec(ctx, "SET LOCAL idle_in_transaction_session_timeout = '60s'"); err != nil {
		return nil, fault(err)
	}
	var headSeq int64
	if err := tx.QueryRow(ctx, "SELECT head_seq FROM entelos.stores WHERE id = $1 FOR UPDATE NOWAIT", s.id).Scan(&headSeq); err != nil {
		return nil, fault(err)
	}
	// Check the key again under the lock, so that two writes of one key
	// never make two records.
	if reused, err := s.reuse(ctx, tx, key, digest); reused != nil || err != nil {
		return reused, fault(err)
	}
	if headSeq != base.seq {
		return nil, stale()
	}
	batch := &pgx.Batch{}
	if indexed {
		batch.Queue(insertIndexedRevision, s.id, next.seq, next.cursor, scopeRefs, scopes)
	} else {
		batch.Queue("INSERT INTO entelos.revisions (store_id, seq, cursor) VALUES ($1, $2, $3)", s.id, next.seq, next.cursor)
	}
	batch.Queue("UPDATE entelos.stores SET head_seq = $2, head_cursor = $3 WHERE id = $1", s.id, next.seq, next.cursor)
	batch.Queue("INSERT INTO entelos.requests (store_id, key, since, payload_ref, result) VALUES ($1, $2, $3, $4, $5)",
		s.id, []byte(key), next.seq, digest, result)
	for ref, body := range staged {
		batch.Queue("INSERT INTO entelos.objects (store_id, ref, since, body) VALUES ($1, $2, $3, $4) ON CONFLICT (store_id, ref) DO NOTHING",
			s.id, ref, next.seq, body)
	}
	for path, value := range changes {
		batch.Queue("UPDATE entelos.state SET until = $3 WHERE store_id = $1 AND path = $2 AND until IS NULL", s.id, path, next.seq)
		if value != nil {
			batch.Queue("INSERT INTO entelos.state (store_id, path, since, value) VALUES ($1, $2, $3, $4)", s.id, path, next.seq, *value)
		}
	}
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return nil, fault(err)
	}
	if err := view.RunCommitSteps(); err != nil {
		return nil, err
	}
	return nil, fault(tx.Commit(ctx))
}
