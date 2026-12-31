package pgstore_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
	"github.com/mohanraj00/entelos/src/lifecycle-core/pgstore"
	"github.com/mohanraj00/entelos/src/lifecycle-core/storetest"
)

func noChanges(*lifecycle.View) (any, error) { return nil, nil }

func TestHeadCursor(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	s := open(t, pool, name)
	check := func(want string) {
		t.Helper()
		got, err := s.HeadCursor(t.Context())
		if err != nil || got != want {
			t.Fatalf("head cursor %q: %v, want %q", got, err, want)
		}
		view, err := s.Read(nil)
		if err != nil || view.Cursor != got {
			t.Fatalf("read head: %v %v, want %q", view, err, got)
		}
	}
	check("")
	out, err := open(t, pool, name).Transact("", "first", nil, noChanges)
	if err != nil {
		t.Fatal(err)
	}
	check(out["cursor"].(string))
	var writeView *lifecycle.View
	_, err = s.Transact(out["cursor"], "second", nil, func(v *lifecycle.View) (any, error) {
		writeView = v
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if requests, ok := writeView.State["requests"].(lifecycle.Object); !ok || len(requests) != 0 {
		t.Fatalf("write view requests: %v", writeView.State["requests"])
	}
}

func takeTurn(t *testing.T, s *pgstore.Store) (string, func()) {
	t.Helper()
	cursor, release, err := s.AcquireWriterTurn(t.Context(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	return cursor, release
}

func TestWriterTurnSerializesWrites(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	first, second := open(t, pool, name), open(t, pool, name)
	id := storeID(t, pool, name)
	cursor, release := takeTurn(t, first)
	type outcome struct {
		base string
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		base, release, err := second.AcquireWriterTurn(t.Context(), 10*time.Second)
		if err == nil {
			_, err = second.Transact(base, "second", nil, noChanges)
			release()
		}
		done <- outcome{base, err}
	}()
	// Make the second writer wait before the first publishes.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		var waiting bool
		err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks
			WHERE locktype = 'advisory' AND objsubid = 2 AND NOT granted
			AND ((classid::bigint << 32) | objid::bigint) = $1)`, id).Scan(&waiting)
		if err != nil {
			t.Fatalf("waiting writer: %v", err)
		}
		if waiting {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	out, err := first.Transact(cursor, "first", nil, noChanges)
	if err != nil {
		t.Fatal(err)
	}
	release()
	release()
	if r := <-done; r.err != nil || r.base != out["cursor"] {
		t.Fatalf("second writer used %q: %v, want %q", r.base, r.err, out["cursor"])
	}
}

func TestWriterTurnTimeout(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	store := open(t, pool, name)
	_, release := takeTurn(t, store)
	check := func(ctx context.Context, s *pgstore.Store, wait time.Duration) {
		t.Helper()
		cursor, release, err := s.AcquireWriterTurn(ctx, wait)
		if release != nil {
			release()
		}
		if storetest.Code(err) != "writer_turn_timeout" || release != nil || cursor != "" {
			t.Fatalf("acquire turn: cursor %q, release present %t, error %v", cursor, release != nil, err)
		}
	}
	check(t.Context(), store, 100*time.Millisecond)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	check(ctx, store, 5*time.Second)
	release()

	config := pool.Config()
	config.MaxConns, config.MinConns, config.MinIdleConns = 1, 0, 0
	one, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(one.Close)
	store = open(t, one, name)
	_, release = takeTurn(t, store)
	check(t.Context(), store, 100*time.Millisecond)
	release()
	takeTurn(t, store)
}

func TestObservedWriterTurnTimeout(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	store := open(t, pool, name)
	start, release := takeTurn(t, store)
	var diagnostics lifecycle.Diagnostics
	queue := diagnostics.Begin(lifecycle.DiagnosticQueue)
	queue.End(lifecycle.DiagnosticSuccess)
	if cursor, done, err := store.AcquireWriterTurnObserved(t.Context(), 100*time.Millisecond, &diagnostics); storetest.Code(err) != "writer_turn_timeout" || cursor != "" || done != nil {
		t.Fatalf("observed acquisition: cursor %q, release %v, error %v", cursor, done != nil, err)
	}
	if head, err := store.HeadCursor(t.Context()); err != nil || head != start {
		t.Fatalf("timeout changed the head: %q %v", head, err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	var stopped lifecycle.Diagnostics
	time.AfterFunc(100*time.Millisecond, cancel)
	if cursor, done, err := store.AcquireWriterTurnObserved(canceled, time.Minute, &stopped); storetest.Code(err) != "store_error" || cursor != "" || done != nil {
		t.Fatalf("canceled acquisition: cursor %q, release %v, error %v", cursor, done != nil, err)
	}
	release()
	check := func(d *lifecycle.Diagnostics, result lifecycle.DiagnosticResult, want uint64) {
		t.Helper()
		for _, metric := range d.Snapshot() {
			if metric.Stage == lifecycle.DiagnosticWriterTurn {
				for _, category := range metric.Results {
					if category.Result == result {
						if category.Count != want || metric.Pending != 0 || want != 0 && category.Total <= 0 {
							t.Fatalf("writer turn %s: %+v", result, metric)
						}
						return
					}
				}
			}
		}
		t.Fatal("writer turn metric missing")
	}
	check(&diagnostics, lifecycle.DiagnosticTimeout, 1)
	check(&stopped, lifecycle.DiagnosticAborted, 1)
	// A fresh process-local collector begins empty even when the store is
	// reopened at the same cursor.
	var restarted lifecycle.Diagnostics
	store = open(t, pool, name)
	cursor, done, err := store.AcquireWriterTurnObserved(t.Context(), time.Second, &restarted)
	if err != nil || cursor != start || done == nil {
		t.Fatalf("observed acquire after reopening: %q %v", cursor, err)
	}
	defer done()
	check(&restarted, lifecycle.DiagnosticTimeout, 0)
	check(&restarted, lifecycle.DiagnosticSuccess, 1)
}

func TestWriterTurnReleasedAfterConnectionCloses(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	s := open(t, pool, name)
	id := storeID(t, pool, name)
	_, release := takeTurn(t, s)
	// Wait for the backend to exit before the next acquisition.
	var stopped bool
	err := pool.QueryRow(t.Context(), `SELECT pg_terminate_backend(pid, 5000) FROM pg_locks
		WHERE locktype = 'advisory' AND objsubid = 2 AND granted
		AND ((classid::bigint << 32) | objid::bigint) = $1`, id).Scan(&stopped)
	if err != nil || !stopped {
		t.Fatalf("terminate holder: %v %v", stopped, err)
	}
	takeTurn(t, s)
	release()
	release()
}

func TestWriterTurnsAreStoreLocal(t *testing.T) {
	pool := testPool(t)
	first, second := open(t, pool, newName(t)), open(t, pool, newName(t))
	takeTurn(t, first)
	takeTurn(t, second)
}

func TestWriterTurnDoesNotReplaceCAS(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	first, second := open(t, pool, name), open(t, pool, name)
	cursor, _ := takeTurn(t, first)
	var winner lifecycle.Object
	_, err := first.Transact(cursor, "with-turn", nil, func(*lifecycle.View) (any, error) {
		var err error
		winner, err = second.Transact(cursor, "without-turn", nil, noChanges)
		if err != nil {
			t.Fatalf("writer without a turn: %v", err)
		}
		return nil, nil
	})
	if storetest.Code(err) != "stale_revision" {
		t.Fatalf("turn holder: %v, want stale_revision", err)
	}
	if _, err := second.Transact(cursor, "stale-without-turn", nil, noChanges); storetest.Code(err) != "stale_revision" {
		t.Fatalf("writer without a turn: %v, want stale_revision", err)
	}
	got, err := first.HeadCursor(t.Context())
	if err != nil || got != winner["cursor"] {
		t.Fatalf("head cursor %q: %v, want %q", got, err, winner["cursor"])
	}
}
