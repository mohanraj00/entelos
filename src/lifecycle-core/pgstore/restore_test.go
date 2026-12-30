package pgstore_test

import (
	"bytes"
	"context"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
	"github.com/mohanraj00/entelos/src/lifecycle-core/pgstore"
)

func TestBackupRestoreAndCheck(t *testing.T) {
	dsn := testDSN(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal("could not configure the PostgreSQL test connection")
	}
	t.Cleanup(admin.Close)

	container := os.Getenv("ENTELOS_PG_TOOLS_CONTAINER")
	requireBackupTools(t, ctx, admin, container)

	source := backupDatabase(t, ctx, admin)
	restored := backupDatabase(t, ctx, admin)
	if err := pgstore.Migrate(ctx, source); err != nil {
		t.Fatal(err)
	}
	name := newName(t)
	original := open(t, source, name)
	var first lifecycle.Object
	head := ""
	for i := range 3 {
		value := strconv.Itoa(i)
		out, err := original.Transact(head, "write-"+value, value, func(v *lifecycle.View) (any, error) {
			ref := v.Put("source", lifecycle.Object{"value": value})
			v.State["heads"].(lifecycle.Object)["current"] = ref
			return ref, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = out
		}
		head = out["cursor"].(string)
	}

	dump := backupTool(ctx, container, "pg_dump", "--no-password", "--format=custom", "--schema=entelos",
		"--dbname", source.Config().ConnConfig.Database)
	useBackupDatabase(dump, container, source)
	archive, err := dump.Output()
	if err != nil {
		t.Fatalf("pg_dump failed: %v", err)
	}
	restore := backupTool(ctx, container, "pg_restore", "--no-password", "--exit-on-error", "--single-transaction",
		"--dbname", restored.Config().ConnConfig.Database)
	useBackupDatabase(restore, container, restored)
	restore.Stdin = bytes.NewReader(archive)
	if err := restore.Run(); err != nil {
		t.Fatalf("pg_restore failed: %v", err)
	}

	check := filepath.Join(t.TempDir(), "entelos-pgcheck")
	// go test runs this test in the package directory, which is the module root.
	if out, err := osexec.CommandContext(ctx, "go", "build", "-mod=readonly", "-o", check, "./cmd/entelos-pgcheck").CombinedOutput(); err != nil {
		t.Fatalf("build entelos-pgcheck: %v\n%s", err, out)
	}
	runCheck := func(wantCode int, wantOutput string) {
		t.Helper()
		cmd := osexec.CommandContext(ctx, check, name)
		useBackupDatabase(cmd, "", restored)
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != wantCode || string(out) != wantOutput {
			t.Fatalf("entelos-pgcheck want exit %d and %q, got %v and %q", wantCode, wantOutput, err, out)
		}
	}
	runCheck(0, "store 1 ok\n")

	reopened := open(t, restored, name)
	for _, store := range []*pgstore.Store{original, reopened} {
		if got, err := store.HeadCursor(ctx); err != nil || got != head {
			t.Fatalf("head cursor: got %q, want %q: %v", got, head, err)
		}
	}
	early := first["cursor"].(string)
	ref := first["result"].(string)
	readEarly := func(store *pgstore.Store) ([]byte, []byte) {
		t.Helper()
		view, err := store.Read(early)
		if err != nil {
			t.Fatalf("read at first cursor: %v", err)
		}
		heads, _ := view.State["heads"].(lifecycle.Object)
		if view.Cursor != early || heads["current"] != ref {
			t.Fatal("read did not give the state at the first cursor")
		}
		raw, err := view.GetRaw(ref, lifecycle.Media("source"))
		if err != nil {
			t.Fatal(err)
		}
		return lifecycle.Encode(view.State), raw
	}
	wantState, wantBody := readEarly(original)
	if state, body := readEarly(reopened); !bytes.Equal(state, wantState) || !bytes.Equal(body, wantBody) {
		t.Fatal("restored early read differs from source")
	}
	for _, store := range []*pgstore.Store{original, reopened} {
		got, err := store.Transact("", "write-0", "0", func(*lifecycle.View) (any, error) {
			t.Fatal("retry ran apply")
			return nil, nil
		})
		if err != nil || got["reused"] != true || got["cursor"] != early || got["result"] != ref {
			t.Fatalf("retry did not give the original result and cursor: %v", err)
		}
	}

	execSQL := "UPDATE entelos.objects SET body = body || '\\x00'::bytea WHERE store_id = $1 AND ref = $2"
	if tag, err := restored.Exec(ctx, execSQL, storeID(t, restored, name), ref); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("change one restored object: %v", err)
	}
	runCheck(1, "store 1 failed: invalid_store\n")
	// Deleting the damaged row must still fail the check. The first state
	// revision names the object even though the head points at a later one.
	if tag, err := restored.Exec(ctx, "DELETE FROM entelos.objects WHERE store_id = $1 AND ref = $2", storeID(t, restored, name), ref); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("remove one restored object: %v", err)
	}
	runCheck(1, "store 1 failed: invalid_store\n")
}

func requireBackupTools(t *testing.T, ctx context.Context, admin *pgxpool.Pool, container string) {
	t.Helper()
	var version int
	if err := admin.QueryRow(ctx, "SELECT current_setting('server_version_num')::integer").Scan(&version); err != nil {
		t.Fatal("could not read the PostgreSQL server version")
	}
	for _, tool := range []string{"pg_dump", "pg_restore"} {
		out, err := backupTool(ctx, container, tool, "--version").Output()
		_, versionText, _ := strings.Cut(strings.TrimSpace(string(out)), ") ")
		major, _, _ := strings.Cut(versionText, ".")
		if err != nil || major != strconv.Itoa(version/10000) {
			message := tool + " of the PostgreSQL server's major version is required on PATH or in ENTELOS_PG_TOOLS_CONTAINER"
			if postgresRequired() {
				t.Fatalf("%s when ENTELOS_PG_REQUIRED=1", message)
			}
			t.Skip(message)
		}
	}

}

func backupDatabase(t *testing.T, ctx context.Context, admin *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	name := newName(t)
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident+" TEMPLATE template0"); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP DATABASE "+ident); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	})
	config := admin.Config()
	config.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func backupTool(ctx context.Context, container, tool string, args ...string) *osexec.Cmd {
	if container == "" {
		return osexec.CommandContext(ctx, tool, args...)
	}
	return osexec.CommandContext(ctx, "docker", append([]string{"exec", "-i", container, tool}, args...)...)
}

func useBackupDatabase(cmd *osexec.Cmd, container string, pool *pgxpool.Pool) {
	config := pool.Config().ConnConfig
	if container != "" {
		// Use the server container's local connection, independent of its published port.
		cmd.Args = append(cmd.Args, "--username", config.User)
		return
	}
	cmd.Env = append(cmd.Environ(), "PGHOST="+config.Host, "PGPORT="+strconv.Itoa(int(config.Port)),
		"PGUSER="+config.User, "PGDATABASE="+config.Database, "PGPASSWORD="+config.Password)
	if config.TLSConfig == nil {
		cmd.Env = append(cmd.Env, "PGSSLMODE=disable")
	}
}
