package pgstore_test

// TestPostgresStoreVolume measures the adapter as the record count grows.
// It runs only if ENTELOS_PG_VOLUME_DSN names a database and
// ENTELOS_PG_VOLUME names a new output directory:
//
//	ENTELOS_PG_VOLUME_DSN=<dsn> ENTELOS_PG_VOLUME=<dir> go test -run TestPostgresStoreVolume -timeout 0 .
//
// ENTELOS_PG_VOLUME_MAX is the last point (1000 to 100000, default
// 100000). ENTELOS_PG_VOLUME_WRITERS is the writer count of the phase
// (default 1). The run writes summary.json after each point, so a stopped
// run keeps its earlier points. A write p95 or a first-request retry of
// more than 1 s fails the test and stops the phase.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
	"github.com/mohanraj00/entelos/src/lifecycle-core/pgstore"
	"github.com/mohanraj00/entelos/src/lifecycle-core/storetest"
)

// The points. The extra points between 10,000 and 100,000 stop a slow run
// early, before the time limit of the job.
var volumePoints = []int{1000, 5000, 10000, 20000, 30000, 40000, 50000, 60000, 70000, 80000, 90000, 100000}

func volumeEnv(t *testing.T, name string, def, low, high int) int {
	t.Helper()
	raw := os.Getenv(name)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < low || n > high {
		t.Fatalf("%s must be an integer from %d to %d", name, low, high)
	}
	return n
}

func TestPostgresStoreVolume(t *testing.T) {
	dsn, out := os.Getenv("ENTELOS_PG_VOLUME_DSN"), os.Getenv("ENTELOS_PG_VOLUME")
	if dsn == "" || out == "" {
		t.Skip("set ENTELOS_PG_VOLUME_DSN and ENTELOS_PG_VOLUME to run the volume test")
	}
	last := volumeEnv(t, "ENTELOS_PG_VOLUME_MAX", 100000, 1000, 100000)
	writers := volumeEnv(t, "ENTELOS_PG_VOLUME_WRITERS", 1, 1, 16)
	if err := os.Mkdir(out, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("ENTELOS_PG_VOLUME_DSN is not a valid connection string")
	}
	config.MaxConns = int32(4 * (writers + 1))
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := pgstore.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	server := map[string]string{}
	for _, q := range []string{"SELECT version()", "SHOW fsync", "SHOW synchronous_commit", "SHOW shared_buffers",
		"SHOW max_connections", "SHOW work_mem"} {
		var value string
		if err := pool.QueryRow(ctx, q).Scan(&value); err != nil {
			t.Fatal(err)
		}
		server[q] = value
	}
	var points []int
	for _, p := range volumePoints {
		if p <= last {
			points = append(points, p)
		}
	}
	run := strconv.FormatInt(time.Now().UnixNano(), 36)
	var measured []storetest.VolumePoint
	save := func() {
		raw, err := json.MarshalIndent(map[string]any{
			"points": measured, "server": server, "writers": writers, "max": last,
			"go": runtime.Version(), "goos": runtime.GOOS, "goarch": runtime.GOARCH, "gomaxprocs": runtime.GOMAXPROCS(0),
			"runner": map[string]string{"os": os.Getenv("RUNNER_OS"), "arch": os.Getenv("RUNNER_ARCH"), "image": os.Getenv("ImageOS"),
				"image_version": os.Getenv("ImageVersion")},
		}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		tmp := filepath.Join(out, "summary.tmp")
		if err := os.WriteFile(tmp, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, filepath.Join(out, "summary.json")); err != nil {
			t.Fatal(err)
		}
	}
	measured = storetest.RunVolume(t, storetest.VolumeConfig{
		Points: points,
		Phases: []int{writers},
		Open: func(t testing.TB, name string) lifecycle.Store {
			s, err := pgstore.Open(ctx, pool, name+"-"+run)
			if err != nil {
				t.Fatal(err)
			}
			return s
		},
		AcquireWrite: func(s lifecycle.Store) (string, func(), error) {
			return s.(*pgstore.Store).AcquireWriterTurn(ctx, time.Minute)
		},
		Size: func(t testing.TB, name string) int64 {
			var size int64
			err := pool.QueryRow(ctx, `WITH s AS (SELECT id FROM entelos.stores WHERE name = $1)
				SELECT coalesce((SELECT sum(pg_column_size(x.*)) FROM entelos.state x, s WHERE x.store_id = s.id), 0)
				+ coalesce((SELECT sum(pg_column_size(x.*)) FROM entelos.objects x, s WHERE x.store_id = s.id), 0)
				+ coalesce((SELECT sum(pg_column_size(x.*)) FROM entelos.requests x, s WHERE x.store_id = s.id), 0)
				+ coalesce((SELECT sum(pg_column_size(x.*)) FROM entelos.revisions x, s WHERE x.store_id = s.id), 0)`,
				name+"-"+run).Scan(&size)
			if err != nil {
				t.Error(err)
			}
			return size
		},
		Progress: func(p storetest.VolumePoint) {
			measured = append(measured, p)
			t.Logf("%+v", p)
			save()
		},
	})
	save()
}
