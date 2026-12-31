package pgstore_test

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
	"github.com/mohanraj00/entelos/src/lifecycle-core/pgstore"
	"github.com/mohanraj00/entelos/src/lifecycle-core/storetest"
)

// TestPostgresDiagnosticVolume is opt-in. The frozen workload is two pairs
// (off/on, then on/off), 200 invokes per phase, four writers. It measures
// the collector against the disabled collector on the same source build.
func TestPostgresDiagnosticVolume(t *testing.T) {
	out := os.Getenv("ENTELOS_PG_DIAGNOSTICS_VOLUME")
	if out == "" {
		t.Skip("set ENTELOS_PG_DIAGNOSTICS_VOLUME to a new output directory")
	}
	commit := os.Getenv("ENTELOS_SOURCE_COMMIT")
	if decoded, err := hex.DecodeString(commit); err != nil || len(decoded) != 20 {
		t.Fatal("set ENTELOS_SOURCE_COMMIT to the full source commit of this run")
	}
	const records, writers = 200, 4
	if err := os.Mkdir(out, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	config, err := pgxpool.ParseConfig(testDSN(t))
	if err != nil {
		t.Fatal("invalid diagnostic fixture DSN")
	}
	// A turn holder needs a separate connection for Transact. Match the
	// existing volume fixture so four waiting writers cannot starve it.
	config.MaxConns = int32(4 * (writers + 1))
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal("configure diagnostic fixture pool")
	}
	t.Cleanup(pool.Close)
	if err := pgstore.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	server := map[string]string{}
	for _, q := range []string{"SELECT version()", "SHOW fsync", "SHOW synchronous_commit", "SHOW shared_buffers", "SHOW work_mem", "SHOW max_connections"} {
		var value string
		if err := pool.QueryRow(ctx, q).Scan(&value); err != nil {
			t.Fatal(err)
		}
		server[q] = value
	}
	build, err := lifecycle.Implementation()
	if err != nil {
		t.Fatal(err)
	}
	attempts, err := os.OpenFile(filepath.Join(out, "writes.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer attempts.Close()
	var phases []storetest.DiagnosticPhase
	var overhead []float64
	var mu sync.Mutex
	var completed int
	started := time.Now()
	const target = 5.0
	save := func() {
		summary := map[string]any{"source_commit": commit, "lifecycle_build": build,
			"go": runtime.Version(), "goos": runtime.GOOS, "goarch": runtime.GOARCH, "gomaxprocs": runtime.GOMAXPROCS(0), "server": server,
			"records_per_phase": records, "writers": writers, "pool_max_connections": config.MaxConns, "planned_phases": 4, "completed_phases": len(phases),
			"planned_writes": 4 * records, "recorded_writes": completed, "missing_writes": 4*records - completed,
			"phases": phases, "overhead_p95_percent": overhead, "overhead_target_percent": target,
			"elapsed_ms": float64(time.Since(started).Nanoseconds()) / 1e6, "passed_functional_checks": !t.Failed() && len(phases) == 4}
		raw, err := json.MarshalIndent(summary, "", "  ")
		if err != nil {
			t.Error(err)
			return
		}
		temp := filepath.Join(out, "summary.tmp")
		if err := os.WriteFile(temp, raw, 0o600); err != nil {
			t.Error(err)
			return
		}
		if err := os.Rename(temp, filepath.Join(out, "summary.json")); err != nil {
			t.Error(err)
		}
	}
	save()
	defer save()
	for phaseIndex, observed := range []bool{false, true, true, false} {
		name := newName(t)
		phase := storetest.RunDiagnosticWriterPhase(t, records, writers, observed,
			func() lifecycle.Store { return open(t, pool, name) },
			func(s lifecycle.Store, d *lifecycle.Diagnostics) (string, func(), error) {
				return s.(*pgstore.Store).AcquireWriterTurnObserved(ctx, 10*time.Second, d)
			},
			func(write storetest.DiagnosticWrite) {
				mu.Lock()
				defer mu.Unlock()
				if err := json.NewEncoder(attempts).Encode(map[string]any{"phase": phaseIndex, "write": write}); err != nil {
					t.Errorf("retain write %d: %v", write.Index, err)
				} else {
					completed++
				}
			})
		phases = append(phases, phase)
		t.Logf("phase %d observed %t, n=%d p50=%.3f p95=%.3f p99=%.3f ms, lock p95=%.3f ms, attempts=%d retries=%d failures=%d",
			phaseIndex, observed, records, phase.WriteP50, phase.WriteP95, phase.WriteP99, phase.LockP95, phase.Attempts, phase.Retries, phase.Failures)
		if phaseIndex == 1 || phaseIndex == 3 {
			base, candidate := phases[phaseIndex-1].WriteP95, phase.WriteP95
			if phaseIndex == 3 {
				base, candidate = candidate, base
			}
			if base > 0 {
				ratio := 100 * (candidate - base) / base
				overhead = append(overhead, ratio)
				t.Logf("pair p95 overhead %.3f%%, target <= %.1f%%, met=%t", ratio, target, ratio <= target)
			}
		}
		save()
	}
}
