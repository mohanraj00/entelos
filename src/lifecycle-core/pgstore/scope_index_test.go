package pgstore_test

import (
	"context"
	"testing"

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
			last, _ := writeScope(t, store, bad, "again", lifecycle.Object{"scope": "team-a", "sequence": "3"})
			h := scopeHost(t, store, "team-a")
			inspectScope(t, h, good, "")
			inspectScope(t, h, bad, "scope_mismatch")
			inspectScope(t, h, nil, "scope_mismatch")
			if err := pgstore.Check(t.Context(), pool, name); err != nil {
				t.Fatalf("valid indexed history: %v", err)
			}
			// Remove the checkpoint of the bad historical cursor. A valid
			// head index cannot hide the missing earlier checkpoint.
			exec(t, pool, "UPDATE entelos.revisions SET record_scopes_ref = NULL WHERE store_id=$1 AND cursor=$2", id, bad)
			inspectScope(t, h, bad, "scope_mismatch")
			if err := pgstore.Check(t.Context(), pool, name); storetest.Code(err) != "invalid_store" {
				t.Fatalf("missing prior index: %v", err)
			}
			// Truncate the last summary but keep its identity. The fallback
			// must find the earlier foreign or unscoped record.
			exec(t, pool, "UPDATE entelos.revisions SET record_scopes = $3 WHERE store_id=$1 AND cursor=$2", id, last, "[\"team-a\"]\n")
			inspectScope(t, h, nil, "scope_mismatch")
			inspectScope(t, h, good, "")
		})
	}
}

func TestScopeIndexIntegrityAndFullScanLimits(t *testing.T) {
	pool := testPool(t)
	name := newName(t)
	store := open(t, pool, name)
	id := storeID(t, pool, name)
	cursor, ref := writeScope(t, store, "", "good", lifecycle.Object{"scope": "team-a"})
	h := scopeHost(t, store, "team-a")
	inspectScope(t, h, cursor, "")
	// Comparing only the summary identity would accept a coherent but
	// incorrect replacement. The restore check derives the set from the
	// actual objects and must refuse it.
	wrong := "[\"team-b\"]\n"
	exec(t, pool, "UPDATE entelos.revisions SET record_scopes=$3, record_scopes_ref=$4 WHERE store_id=$1 AND cursor=$2", id, cursor, wrong, lifecycle.ContentRef([]byte(wrong)))
	if err := pgstore.Check(t.Context(), pool, name); storetest.Code(err) != "invalid_store" {
		t.Fatalf("coherent wrong scope summary: %v", err)
	}
	correct := "[\"team-a\"]\n"
	exec(t, pool, "UPDATE entelos.revisions SET record_scopes=$3, record_scopes_ref=$4 WHERE store_id=$1 AND cursor=$2", id, cursor, correct, lifecycle.ContentRef([]byte(correct)))
	if err := pgstore.Check(t.Context(), pool, name); err != nil {
		t.Fatalf("correct scope summary: %v", err)
	}
	// An indexed inspect uses only the complete scope summary. The store
	// checker independently verifies each body and refuses this damage.
	exec(t, pool, "UPDATE entelos.objects SET body=body || '\\x00'::bytea WHERE store_id=$1 AND ref=$2", id, ref)
	inspectScope(t, h, cursor, "")
	if err := pgstore.Check(t.Context(), pool, name); storetest.Code(err) != "invalid_store" {
		t.Fatalf("damaged object: %v", err)
	}
	exec(t, pool, "UPDATE entelos.revisions SET record_scopes=NULL WHERE store_id=$1 AND cursor=$2", id, cursor)
	inspectScope(t, h, cursor, "artifact_mismatch")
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
	exec(t, pool, "ALTER TABLE entelos.stores DROP COLUMN scope_indexed; ALTER TABLE entelos.revisions DROP COLUMN record_scopes, DROP COLUMN record_scopes_ref; UPDATE entelos.schema_version SET version=1")
	if err := pgstore.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	if err := pgstore.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	store = open(t, pool, name)
	h := scopeHost(t, store, "team-a")
	inspectScope(t, h, first, "")
	inspectScope(t, h, second, "scope_mismatch")
	third, _ := writeScope(t, store, second, "third", lifecycle.Object{"scope": "team-a"})
	inspectScope(t, h, third, "scope_mismatch")
	var indexed int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM entelos.revisions WHERE store_id=$1 AND record_scopes IS NOT NULL", storeID(t, pool, name)).Scan(&indexed); err != nil || indexed != 0 {
		t.Fatalf("legacy scope index count %d: %v", indexed, err)
	}
	if err := pgstore.Check(t.Context(), pool, name); err != nil {
		t.Fatalf("legacy history: %v", err)
	}
	exec(t, pool, "UPDATE entelos.revisions SET record_scopes=$3 WHERE store_id=$1 AND cursor=$2", storeID(t, pool, name), first, "[]\n")
	if err := pgstore.Check(t.Context(), pool, name); storetest.Code(err) != "invalid_store" {
		t.Fatalf("legacy store with stray summary: %v", err)
	}
	inspectScope(t, h, first, "")
	fresh := open(t, pool, newName(t))
	_, _ = writeScope(t, fresh, "", "fresh", lifecycle.Object{"scope": "team-a"})
	inspectScope(t, scopeHost(t, fresh, "team-a"), nil, "")
}
