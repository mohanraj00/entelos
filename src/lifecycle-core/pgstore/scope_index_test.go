package pgstore_test

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
	"github.com/mohanraj00/entelos/src/lifecycle-core/pgstore"
	"github.com/mohanraj00/entelos/src/lifecycle-core/storetest"
)

func scopeHost(t *testing.T, store *pgstore.Store, scope string) *lifecycle.Host {
	t.Helper()
	h, err := lifecycle.NewHost(store, nil, lifecycle.Object{"actor": "reviewer", "roles": lifecycle.Array{"reviewer"}, "scope": scope,
		"runner_actor": "runner", "worker": "worker", "functions": lifecycle.Array{"library"}})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func writeScope(t *testing.T, store *pgstore.Store, cursor, key string, record lifecycle.Object) (string, string) {
	t.Helper()
	var ref string
	out, err := store.Transact(cursor, key, nil, func(v *lifecycle.View) (any, error) {
		ref = v.Put("receipt", record)
		v.State["receipts"] = append(v.State["receipts"].(lifecycle.Array), ref)
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out["cursor"].(string), ref
}

func inspectScope(t *testing.T, h *lifecycle.Host, cursor any, want string) {
	t.Helper()
	q := lifecycle.Object{"op": "inspect"}
	if cursor != nil {
		q["cursor"] = cursor
	}
	out, err := h.Handle(q)
	if storetest.Code(err) != want {
		t.Fatalf("inspect %v: got %v want %s", cursor, err, want)
	}
	if want == "" && out == nil || want != "" && out != nil {
		t.Fatal("inspect returned an incorrect result shape")
	}
}

func TestScopeIndexAtHistoricalCursors(t *testing.T) {
	pool := testPool(t)
	for _, tc := range []struct {
		name   string
		record lifecycle.Object
	}{
		{"different-scope", lifecycle.Object{"scope": "team-b"}},
		{"missing-scope", lifecycle.Object{}},
		{"non-string-scope", lifecycle.Object{"scope": lifecycle.Array{"team-a"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := newName(t)
			store := open(t, pool, name)
			id := storeID(t, pool, name)
			good, _ := writeScope(t, store, "", "good", lifecycle.Object{"scope": "team-a"})
			bad, _ := writeScope(t, store, good, "bad", tc.record)
			_, _ = writeScope(t, store, bad, "again", lifecycle.Object{"scope": "team-a", "sequence": "3"})
			h := scopeHost(t, store, "team-a")
			inspectScope(t, h, good, "")
			inspectScope(t, h, bad, "scope_mismatch")
			inspectScope(t, h, nil, "scope_mismatch")
			if err := pgstore.Check(t.Context(), pool, name); err != nil {
				t.Fatalf("valid indexed history: %v", err)
			}
			if got := scopeCounts(t, pool, id); !slices.Equal(got, []int64{1, 2, 2}) {
				t.Fatalf("scope counts %v", got)
			}
			// Remove the count of the bad historical cursor. A valid head
			// index cannot hide the missing earlier count.
			exec(t, pool, "UPDATE entelos.revisions SET record_scope_count = NULL WHERE store_id=$1 AND cursor=$2", id, bad)
			inspectScope(t, h, bad, "scope_mismatch")
			checkScopes(t, pool, name, "invalid_store")
			exec(t, pool, "UPDATE entelos.revisions SET record_scope_count = 2 WHERE store_id=$1 AND cursor=$2", id, bad)
			checkScopes(t, pool, name, "")
			// Remove the row of the foreign or unscoped record. The count
			// shows the loss, and the scan must find that record.
			exec(t, pool, "DELETE FROM entelos.record_scopes WHERE store_id=$1 AND since=2", id)
			inspectScope(t, h, nil, "scope_mismatch")
			inspectScope(t, h, bad, "scope_mismatch")
			inspectScope(t, h, good, "")
			checkScopes(t, pool, name, "invalid_store")
			// With an equal wrong count, only the check can find the loss.
			exec(t, pool, "UPDATE entelos.revisions SET record_scope_count = 1 WHERE store_id=$1", id)
			checkScopes(t, pool, name, "invalid_store")
		})
	}
}

func checkScopes(t *testing.T, pool *pgxpool.Pool, name, want string) {
	t.Helper()
	if err := pgstore.Check(t.Context(), pool, name); storetest.Code(err) != want {
		t.Fatalf("check: got %v want %q", err, want)
	}
}

// scopeCounts gives the scope count of each revision, or -1 for a revision
// with no complete index.
func scopeCounts(t *testing.T, pool *pgxpool.Pool, id int64) []int64 {
	t.Helper()
	rows, err := pool.Query(t.Context(), "SELECT coalesce(record_scope_count, -1) FROM entelos.revisions WHERE store_id=$1 ORDER BY seq", id)
	if err != nil {
		t.Fatal(err)
	}
	counts, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		t.Fatal(err)
	}
	return counts
}

func TestScopeIndexIntegrity(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	store := open(t, pool, name)
	id := storeID(t, pool, name)
	cursor, ref := writeScope(t, store, "", "good", lifecycle.Object{"scope": "team-a"})
	h := scopeHost(t, store, "team-a")
	inspectScope(t, h, cursor, "")
	// A row that does not agree with its identity gives the scan.
	right, wrong := "\"team-a\"\n", "\"team-b\"\n"
	exec(t, pool, "UPDATE entelos.record_scopes SET scope=$2 WHERE store_id=$1", id, wrong)
	inspectScope(t, h, cursor, "")
	checkScopes(t, pool, name, "invalid_store")
	// A coherent wrong row agrees with its identity. The restore check
	// derives the scope from the actual objects and must refuse the row.
	exec(t, pool, "UPDATE entelos.record_scopes SET ref=$2 WHERE store_id=$1", id, lifecycle.ContentRef([]byte(wrong)))
	inspectScope(t, h, cursor, "scope_mismatch")
	checkScopes(t, pool, name, "invalid_store")
	exec(t, pool, "UPDATE entelos.record_scopes SET ref=$2, scope=$3 WHERE store_id=$1", id, lifecycle.ContentRef([]byte(right)), right)
	checkScopes(t, pool, name, "")
	// The rows are correct, but the count is not.
	exec(t, pool, "UPDATE entelos.revisions SET record_scope_count=2 WHERE store_id=$1", id)
	inspectScope(t, h, cursor, "")
	checkScopes(t, pool, name, "invalid_store")
	exec(t, pool, "UPDATE entelos.revisions SET record_scope_count=1 WHERE store_id=$1", id)
	// A scope with no object is an error, with and without an equal count.
	exec(t, pool, "INSERT INTO entelos.record_scopes (store_id, ref, since, scope) VALUES ($1, $2, 1, $3)", id, lifecycle.ContentRef([]byte(wrong)), wrong)
	checkScopes(t, pool, name, "invalid_store")
	exec(t, pool, "UPDATE entelos.revisions SET record_scope_count=2 WHERE store_id=$1", id)
	checkScopes(t, pool, name, "invalid_store")
	exec(t, pool, "DELETE FROM entelos.record_scopes WHERE store_id=$1 AND scope=$2", id, wrong)
	exec(t, pool, "UPDATE entelos.revisions SET record_scope_count=1 WHERE store_id=$1", id)
	checkScopes(t, pool, name, "")
	// An indexed inspect uses only the scope index. The store checker
	// independently verifies each body and refuses this damage.
	exec(t, pool, "UPDATE entelos.objects SET body=body || '\\x00'::bytea WHERE store_id=$1 AND ref=$2", id, ref)
	inspectScope(t, h, cursor, "")
	checkScopes(t, pool, name, "invalid_store")
	exec(t, pool, "UPDATE entelos.revisions SET record_scope_count=NULL WHERE store_id=$1 AND cursor=$2", id, cursor)
	inspectScope(t, h, cursor, "artifact_mismatch")
}

// A scope that the store has already adds no row, and a write with many
// records adds one row for each new scope. An object that is not a record
// has no scope. A scope can have a NUL byte.
func TestScopeIndexKeepsOneRowForEachScope(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	store := open(t, pool, name)
	id := storeID(t, pool, name)
	cursor := ""
	for i, scopes := range [][]any{{"a", "b", "a", nil}, {"b", "a"}, {}, {"c\x00", "b", lifecycle.Array{"c"}}} {
		out, err := store.Transact(cursor, "write-"+strconv.Itoa(i), nil, func(v *lifecycle.View) (any, error) {
			v.PutRaw("text/plain", []byte("part "+strconv.Itoa(i)))
			for n, scope := range scopes {
				record := lifecycle.Object{"n": strconv.Itoa(i) + "." + strconv.Itoa(n)}
				if scope != nil {
					record["scope"] = scope
				}
				v.Put("receipt", record)
			}
			return nil, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		cursor = out["cursor"].(string)
	}
	if got := scopeCounts(t, pool, id); !slices.Equal(got, []int64{3, 3, 3, 4}) {
		t.Fatalf("scope counts %v", got)
	}
	rows, err := pool.Query(t.Context(), "SELECT since || ' ' || scope FROM entelos.record_scopes WHERE store_id=$1 ORDER BY since, scope COLLATE \"C\"", id)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	want := []string{"1 \"a\"\n", "1 \"b\"\n", "1 null\n", "4 \"c\\u0000\"\n"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("scope rows %q: %v", got, err)
	}
	checkScopes(t, pool, name, "")
}

// A record that the scan cannot read makes the index incomplete from that
// revision on. Earlier cursors keep their index, and the history is valid.
func TestScopeIndexStopsAtUnreadableRecord(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	store := open(t, pool, name)
	id := storeID(t, pool, name)
	first, _ := writeScope(t, store, "", "first", lifecycle.Object{"scope": "team-a"})
	out, err := store.Transact(first, "unreadable", nil, func(v *lifecycle.View) (any, error) {
		v.Put("receipt", lifecycle.Object{"scope": "team-b"})
		v.PutRaw(lifecycle.Media("receipt"), []byte("{"))
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	second := out["cursor"].(string)
	third, _ := writeScope(t, store, second, "third", lifecycle.Object{"scope": "team-c"})
	if got := scopeCounts(t, pool, id); !slices.Equal(got, []int64{1, -1, -1}) {
		t.Fatalf("scope counts %v", got)
	}
	h := scopeHost(t, store, "team-a")
	inspectScope(t, h, first, "")
	for _, cursor := range []string{second, third} {
		if out, err := h.Handle(lifecycle.Object{"op": "inspect", "cursor": cursor}); err == nil || out != nil {
			t.Fatalf("inspect with an unreadable record: %v", out)
		}
	}
	checkScopes(t, pool, name, "")
	exec(t, pool, "UPDATE entelos.revisions SET record_scope_count=1 WHERE store_id=$1 AND seq=3", id)
	checkScopes(t, pool, name, "invalid_store")
}

func TestScopeIndexReadLimit(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	store := open(t, pool, name)
	cursor, ref := writeScope(t, store, "", "good", lifecycle.Object{"scope": "team-a"})
	// A scope of a later revision must not stop the index of this cursor.
	writeScope(t, store, cursor, "later", lifecycle.Object{"scope": "team-b"})
	h := scopeHost(t, store, "team-a")
	// Damage the body, so that the result shows if the read used the scan.
	exec(t, pool, "UPDATE entelos.objects SET body=body || '\\x00'::bytea WHERE store_id=$1 AND ref=$2", storeID(t, pool, name), ref)
	size := len("\"team-a\"\n")
	for limit, want := range map[int]string{size: "", size - 1: "artifact_mismatch"} {
		restore := pgstore.SetMaxScopeBytes(limit)
		inspectScope(t, h, cursor, want)
		restore()
	}
}

func TestScopeIndexLegacyMigration(t *testing.T) {
	admin, err := pgxpool.New(t.Context(), testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	pool := backupDatabase(t, context.Background(), admin)
	if err := pgstore.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	name := newName(t)
	store := open(t, pool, name)
	first, _ := writeScope(t, store, "", "first", lifecycle.Object{"scope": "team-a"})
	second, _ := writeScope(t, store, first, "second", lifecycle.Object{"scope": "team-b"})
	// The isolated test reconstructs the v1 table columns without touching
	// the stored state, objects, cursors or requests. Migrate must preserve
	// that history and leave its index unavailable.
	exec(t, pool, "ALTER TABLE entelos.stores DROP COLUMN scope_indexed; ALTER TABLE entelos.revisions DROP COLUMN record_scope_count; DROP TABLE entelos.record_scopes; UPDATE entelos.schema_version SET version=1")
	// The new adapter refuses version 1 until Migrate runs.
	checkScopes(t, pool, name, "invalid_store")
	if _, err := pgstore.Open(t.Context(), pool, name); storetest.Code(err) != "invalid_store" {
		t.Fatalf("open of a version 1 database: %v", err)
	}
	for range 2 {
		if err := pgstore.Migrate(t.Context(), pool); err != nil {
			t.Fatal(err)
		}
	}
	checkScopes(t, pool, name, "")
	store = open(t, pool, name)
	h := scopeHost(t, store, "team-a")
	inspectScope(t, h, first, "")
	inspectScope(t, h, second, "scope_mismatch")
	third, _ := writeScope(t, store, second, "third", lifecycle.Object{"scope": "team-a"})
	inspectScope(t, h, third, "scope_mismatch")
	id := storeID(t, pool, name)
	if got := scopeCounts(t, pool, id); !slices.Equal(got, []int64{-1, -1, -1}) {
		t.Fatalf("legacy scope counts %v", got)
	}
	checkScopes(t, pool, name, "")
	exec(t, pool, "UPDATE entelos.revisions SET record_scope_count=0 WHERE store_id=$1 AND cursor=$2", id, first)
	checkScopes(t, pool, name, "invalid_store")
	inspectScope(t, h, first, "")
	fresh := open(t, pool, newName(t))
	_, _ = writeScope(t, fresh, "", "fresh", lifecycle.Object{"scope": "team-a"})
	inspectScope(t, scopeHost(t, fresh, "team-a"), nil, "")
}
