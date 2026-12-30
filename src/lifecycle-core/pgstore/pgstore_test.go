package pgstore_test

// The tests read ENTELOS_PG_DSN. Without it they skip, or fail if
// ENTELOS_PG_REQUIRED=1. The tests that share a database do not run
// in parallel, because some change a trigger or the schema version.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
	"github.com/mohanraj00/entelos/src/lifecycle-core/pgstore"
	"github.com/mohanraj00/entelos/src/lifecycle-core/storetest"
)

const vectorDir = "../../cel-lifecycle/conformance/storage"

func postgresRequired() bool {
	return os.Getenv("ENTELOS_PG_REQUIRED") == "1"
}

func TestPostgresRequired(t *testing.T) {
	const key = "ENTELOS_PG_REQUIRED"
	for _, tc := range []struct {
		name  string
		value string
		unset bool
		want  bool
	}{
		{name: "one", value: "1", want: true},
		{name: "zero", value: "0", want: false},
		{name: "empty", value: "", want: false},
		{name: "unset", unset: true, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(key, tc.value)
			if tc.unset {
				if err := os.Unsetenv(key); err != nil {
					t.Fatal(err)
				}
			}
			if got := postgresRequired(); got != tc.want {
				t.Errorf("postgresRequired() = %t, want %t", got, tc.want)
			}
		})
	}
}

func testDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("ENTELOS_PG_DSN")
	if dsn == "" {
		if postgresRequired() {
			t.Fatal("ENTELOS_PG_REQUIRED=1 but ENTELOS_PG_DSN is missing")
		}
		t.Skip("set ENTELOS_PG_DSN to run the PostgreSQL tests")
	}
	return dsn
}

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := pgstore.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

func newName(t *testing.T) string {
	t.Helper()
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "test-" + hex.EncodeToString(b)
}

func open(t *testing.T, pool *pgxpool.Pool, name string) *pgstore.Store {
	t.Helper()
	s, err := pgstore.Open(context.Background(), pool, name)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func opener(pool *pgxpool.Pool) func(t *testing.T) lifecycle.Store {
	return func(t *testing.T) lifecycle.Store {
		name := newName(t)
		checkOnCleanup(t, pool, name)
		return open(t, pool, name)
	}
}

func checkOnCleanup(t *testing.T, pool *pgxpool.Pool, name string) {
	t.Helper()
	t.Cleanup(func() {
		if err := pgstore.Check(context.Background(), pool, name); err != nil {
			t.Errorf("check of valid store: %v", err)
		}
	})
}

func storeID(t *testing.T, pool *pgxpool.Pool, name string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(context.Background(), "SELECT id FROM entelos.stores WHERE name = $1", name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestStoragePortVectors(t *testing.T) {
	storetest.RunVectors(t, vectorDir, opener(testPool(t)))
}

func TestStoragePortCases(t *testing.T) {
	pool := testPool(t)
	storetest.RunPort(t, func(t *testing.T) (lifecycle.Store, func() lifecycle.Store) {
		name := newName(t)
		checkOnCleanup(t, pool, name)
		reopen := func() lifecycle.Store { return open(t, pool, name) }
		return reopen(), reopen
	})
}

func TestStoreRefusesRequestMapChanges(t *testing.T) {
	pool := testPool(t)
	storetest.RunRequestMapRefusals(t, open(t, pool, newName(t)))
}

func TestActivationRace(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	checkOnCleanup(t, pool, name)
	storetest.RunActivationRace(t, open(t, pool, name), open(t, pool, name))
}

func TestReopensExactState(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	checkOnCleanup(t, pool, name)
	reopen := func() lifecycle.Store { return open(t, pool, name) }
	storetest.RunReopenExactState(t, open(t, pool, name), reopen, open(t, pool, newName(t)))
}

func TestLifecyclePath(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	checkOnCleanup(t, pool, name)
	storetest.RunLifecyclePath(t, func() lifecycle.Store { return open(t, pool, name) })
}

// A deferred constraint trigger fails the commit after the commit steps
// and the publisher ran.
func TestPublisherSuccessBeforeCommitFailure(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	checkOnCleanup(t, pool, name)
	store := open(t, pool, name)
	trigger := "fail_commit_" + strconv.FormatInt(storeID(t, pool, name), 10)
	exec(t, pool, `CREATE OR REPLACE FUNCTION public.entelos_test_fail() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN RAISE EXCEPTION 'test commit failure'; END $$`)
	drop := func() { exec(t, pool, "DROP TRIGGER IF EXISTS "+trigger+" ON entelos.requests") }
	t.Cleanup(drop)
	storetest.RunPublisherBeforeCommitFailure(t, store, func() {
		exec(t, pool, "CREATE CONSTRAINT TRIGGER "+trigger+` AFTER INSERT ON entelos.requests
			DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
			WHEN (NEW.store_id = `+strconv.FormatInt(storeID(t, pool, name), 10)+`)
			EXECUTE FUNCTION public.entelos_test_fail()`)
	}, drop)
}

// A second writer of the same store does not wait for a slow publisher:
// NOWAIT gives stale_revision at once.
func TestPublisherHoldsRowLock(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	checkOnCleanup(t, pool, name)
	storetest.RunPublisherHoldsRoot(t, open(t, pool, name), open(t, pool, name), func(t *testing.T, err error, elapsed time.Duration) {
		if storetest.Code(err) != "stale_revision" || elapsed > time.Second {
			t.Errorf("competing write took %s, want stale_revision at once: %v", elapsed, err)
		}
	})
}

// The end of the connection of a writer, while the publisher runs, stops
// the commit and releases the row lock.
func TestTerminatedWriterKeepsNothing(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	checkOnCleanup(t, pool, name)
	storetest.RunCommitInterrupted(t, open(t, pool, name), func() {
		// The tests do not run in parallel, so only the writer holds a
		// row lock on entelos.stores now.
		var stopped bool
		err := pool.QueryRow(context.Background(), `SELECT coalesce(bool_and(pg_terminate_backend(pid)), false) FROM pg_locks
			WHERE relation = 'entelos.stores'::regclass AND mode = 'RowShareLock' AND pid <> pg_backend_pid()`).Scan(&stopped)
		if err != nil || !stopped {
			t.Errorf("terminate the writer: %v %v", stopped, err)
		}
	}, "store_error")
}

// Two stores with the same request key and the same payload stay apart.
func TestStoresAreIsolated(t *testing.T) {
	pool := testPool(t)
	a, b := open(t, pool, newName(t)), open(t, pool, newName(t))
	write := func(s *pgstore.Store, value string) string {
		out, err := s.Transact("", "same-key", nil, func(v *lifecycle.View) (any, error) {
			v.State["heads"].(lifecycle.Object)["x"] = v.Put("source", lifecycle.Object{"value": value})
			return nil, nil
		})
		if err != nil || out["reused"] != false {
			t.Fatalf("write: %v %v", out, err)
		}
		return out["cursor"].(string)
	}
	first := write(a, "a")
	write(b, "b")
	if _, err := b.Read(first); storetest.Code(err) != "unknown_cursor" {
		t.Fatalf("a cursor of another store was read: %v", err)
	}
	if _, err := b.History(first); storetest.Code(err) != "unknown_cursor" {
		t.Fatalf("a history of another store was read: %v", err)
	}
	ref := func(s *pgstore.Store) any {
		v, err := s.Read(nil)
		if err != nil {
			t.Fatal(err)
		}
		return v.State["heads"].(lifecycle.Object)["x"]
	}
	if ref(a) == ref(b) {
		t.Fatal("two stores have the same head object")
	}
	if view, _ := b.Read(nil); view != nil {
		if _, err := view.Get(ref(a), "source"); storetest.Code(err) != "artifact_unavailable" {
			t.Fatalf("a store read an object of another store: %v", err)
		}
	}
}

// Two writers with the same request key at the same base make one record.
// The second writer gets the original result, from the check under the
// row lock.
func TestSameKeyTwoWritersMakeOneRecord(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	first, second := open(t, pool, name), open(t, pool, name)
	payload := lifecycle.Object{"n": "1"}
	apply := func(v *lifecycle.View) (any, error) {
		v.State["heads"].(lifecycle.Object)["k"] = v.Put("source", lifecycle.Object{"n": "1"})
		return "done", nil
	}
	var inner lifecycle.Object
	outer, err := first.Transact("", "same", payload, func(v *lifecycle.View) (any, error) {
		var err error
		inner, err = second.Transact("", "same", payload, apply)
		if err != nil {
			t.Errorf("inner write: %v", err)
		}
		return apply(v)
	})
	if err != nil && storetest.Code(err) != "stale_revision" {
		t.Fatalf("outer write: %v", err)
	}
	if err == nil && (outer["reused"] != true || outer["cursor"] != inner["cursor"]) {
		t.Fatalf("outer write made a second record: %v, inner %v", outer, inner)
	}
	history, err := first.History(inner["cursor"].(string))
	if err != nil || len(history) != 1 {
		t.Fatalf("history %v: %v", history, err)
	}
	view, err := first.Read(nil)
	if err != nil || view.Cursor != inner["cursor"] {
		t.Fatalf("head %v: %v", view, err)
	}
}

// A refresh after the writes of another handle gives the same state as a
// rebuild from all rows.
func TestRefreshMatchesRebuild(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	reader, writer := open(t, pool, name), open(t, pool, name)
	cursor := ""
	for i := range 12 {
		out, err := writer.Transact(cursor, "w"+strconv.Itoa(i), nil, func(v *lifecycle.View) (any, error) {
			heads := v.State["heads"].(lifecycle.Object)
			heads["k"+strconv.Itoa(i%4)] = v.Put("source", lifecycle.Object{"i": strconv.Itoa(i)})
			if i%3 == 0 {
				delete(heads, "k"+strconv.Itoa((i+1)%4))
			}
			v.State["sources"] = append(v.State["sources"].(lifecycle.Array)[:min(i%5, len(v.State["sources"].(lifecycle.Array)))], strconv.Itoa(i))
			return nil, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		cursor = out["cursor"].(string)
		if i%4 == 1 {
			// The reader caches this revision, then refreshes after later writes.
			if _, err := reader.Read(nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	got, err := reader.Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	want, err := open(t, pool, name).Read(cursor)
	if err != nil {
		t.Fatal(err)
	}
	if string(lifecycle.Encode(got.State)) != string(lifecycle.Encode(want.State)) {
		t.Fatalf("refresh %s\nrebuild %s", lifecycle.Encode(got.State), lifecycle.Encode(want.State))
	}
}

// The reader caches a container that later revisions replace two times. The
// path of the intermediate revision does not reach the refresh.
func TestRefreshAcrossAReplacedContainer(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	reader, writer := open(t, pool, name), open(t, pool, name)
	cursor := ""
	for i, value := range []any{lifecycle.Array{"0"}, lifecycle.Object{"b": "1"}, "2"} {
		out, err := writer.Transact(cursor, "w"+strconv.Itoa(i), nil, func(v *lifecycle.View) (any, error) {
			v.State["a"] = value
			return nil, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		cursor = out["cursor"].(string)
		if i == 0 {
			if _, err := reader.Read(nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	got, err := reader.Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Cursor != cursor || got.State["a"] != "2" {
		t.Fatalf("got %v at %s, want 2 at %s", got.State["a"], got.Cursor, cursor)
	}
}

func TestOpenRefusesABadNameAndAnotherVersion(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	for _, name := range []string{"", "a b", "a/b", string(make([]byte, 129))} {
		if _, err := pgstore.Open(ctx, pool, name); storetest.Code(err) != "invalid_store" {
			t.Errorf("name %q: %v", name, err)
		}
	}
	existingName, newStoreName := newName(t), newName(t)
	open(t, pool, existingName)
	later := pgstore.SchemaVersion + 1
	t.Cleanup(func() { exec(t, pool, "UPDATE entelos.schema_version SET version = $1", pgstore.SchemaVersion) })
	exec(t, pool, "UPDATE entelos.schema_version SET version = $1", later)

	readState := func() (version int, stores int64, newExists bool) {
		t.Helper()
		err := pool.QueryRow(ctx, `SELECT version, (SELECT count(*) FROM entelos.stores),
			EXISTS (SELECT 1 FROM entelos.stores WHERE name = $1) FROM entelos.schema_version`, newStoreName).
			Scan(&version, &stores, &newExists)
		if err != nil {
			t.Fatal(err)
		}
		return version, stores, newExists
	}
	beforeVersion, beforeStores, newExists := readState()
	if beforeVersion != later || newExists {
		t.Fatalf("test setup: schema version %d, want %d, new store exists %t", beforeVersion, later, newExists)
	}
	if err := pgstore.Check(ctx, pool, existingName); storetest.Code(err) != "invalid_store" {
		t.Errorf("check of a later version: %v", err)
	}
	if err := pgstore.Migrate(ctx, pool); storetest.Code(err) != "invalid_store" {
		t.Errorf("migrate of a later version: %v", err)
	}
	if _, err := pgstore.Open(ctx, pool, newStoreName); storetest.Code(err) != "invalid_store" {
		t.Errorf("open with a later version: %v", err)
	}
	if version, stores, newExists := readState(); version != beforeVersion || stores != beforeStores || newExists {
		t.Errorf("schema version %d, want %d, store count %d, want %d, new store exists %t",
			version, beforeVersion, stores, beforeStores, newExists)
	}
}

func TestCheckFindsAChangedObject(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	name := newName(t)
	store := open(t, pool, name)
	cursor := ""
	for i := range 3 {
		out, err := store.Transact(cursor, "c"+strconv.Itoa(i), nil, func(v *lifecycle.View) (any, error) {
			v.State["heads"].(lifecycle.Object)["k"] = v.Put("source", lifecycle.Object{"i": strconv.Itoa(i)})
			return nil, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		cursor = out["cursor"].(string)
	}
	if err := pgstore.Check(ctx, pool, name); err != nil {
		t.Fatalf("check of a good store: %v", err)
	}
	if err := pgstore.Check(ctx, pool, newName(t)); storetest.Code(err) != "invalid_store" {
		t.Fatalf("check of a missing store: %v", err)
	}
	exec(t, pool, "UPDATE entelos.objects SET body = body || '\\x00'::bytea WHERE store_id = $1", storeID(t, pool, name))
	if err := pgstore.Check(ctx, pool, name); storetest.Code(err) != "invalid_store" {
		t.Fatalf("check of a changed object: %v", err)
	}
}
