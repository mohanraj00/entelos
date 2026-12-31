package pgstore_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mohanraj00/entelos/src/lifecycle-core/pgstore"
	"github.com/mohanraj00/entelos/src/lifecycle-core/storetest"
)

// TestDiagnosticRecovery proves the head and ordered receipt inputs after
// restoring into a new database. An optional separate target server lets
// an operator repeat exactly the fixture into an empty PostgreSQL instance.
// The missing-object assertion uses the check of historical object references
// that #300 added.
func TestDiagnosticRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	admin, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatal("configure source test connection")
	}
	t.Cleanup(admin.Close)
	targetAdmin := admin
	sourceTools := os.Getenv("ENTELOS_PG_TOOLS_CONTAINER")
	targetTools := sourceTools
	if dsn := os.Getenv("ENTELOS_PG_RESTORE_DSN"); dsn != "" {
		targetAdmin, err = pgxpool.New(ctx, dsn)
		if err != nil {
			t.Fatal("configure separate target test connection")
		}
		t.Cleanup(targetAdmin.Close)
		targetTools = os.Getenv("ENTELOS_PG_RESTORE_TOOLS_CONTAINER")
	}
	requireBackupTools(t, ctx, admin, sourceTools)
	if targetAdmin != admin {
		requireBackupTools(t, ctx, targetAdmin, targetTools)
	}
	source := backupDatabase(t, ctx, admin)
	restored := backupDatabase(t, ctx, targetAdmin)
	if err := pgstore.Migrate(ctx, source); err != nil {
		t.Fatal(err)
	}
	name := newName(t)
	store := open(t, source, name)
	var uid string
	if err := source.QueryRow(ctx, "SELECT uid FROM entelos.stores WHERE name = $1", name).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	// The fixture specifies seven setup writes (source, plan, propose,
	// qualify, decide, activate, load) and three sequential invocations.
	// The cursor namespace is established when the empty store opens.
	expectedHead := fmt.Sprintf("pg:%s:10", uid)
	storetest.BuildDiagnosticRecovery(t, store)
	storetest.CheckDiagnosticRecovery(t, store, expectedHead)
	if err := pgstore.Check(ctx, source, name); err != nil {
		t.Fatal(err)
	}
	dump := backupTool(ctx, sourceTools, "pg_dump", "--no-password", "--format=custom", "--schema=entelos", "--dbname", source.Config().ConnConfig.Database)
	useBackupDatabase(dump, sourceTools, source)
	archive, err := dump.Output()
	if err != nil {
		t.Fatalf("pg_dump: %v", err)
	}
	restore := backupTool(ctx, targetTools, "pg_restore", "--no-password", "--exit-on-error", "--single-transaction", "--dbname", restored.Config().ConnConfig.Database)
	useBackupDatabase(restore, targetTools, restored)
	restore.Stdin = bytes.NewReader(archive)
	if err := restore.Run(); err != nil {
		t.Fatalf("pg_restore: %v", err)
	}
	if err := pgstore.Check(ctx, restored, name); err != nil {
		t.Fatalf("check fresh restore: %v", err)
	}
	first := storetest.CheckDiagnosticRecovery(t, open(t, restored, name), expectedHead)
	id := storeID(t, restored, name)
	exec(t, restored, "UPDATE entelos.objects SET body = body || '\\x00'::bytea WHERE store_id = $1 AND ref = $2", id, first)
	if err := pgstore.Check(ctx, restored, name); storetest.Code(err) != "invalid_store" {
		t.Fatalf("check corrupted receipt: %v", err)
	}
	exec(t, restored, "DELETE FROM entelos.objects WHERE store_id = $1 AND ref = $2", id, first)
	if err := pgstore.Check(ctx, restored, name); storetest.Code(err) != "invalid_store" {
		t.Fatalf("check absent receipt: %v", err)
	}
}
