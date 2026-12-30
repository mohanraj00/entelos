package pgstore_test

// A scope-scan workload distinct from the concurrent invoke volume test.
// It writes batches of independently specified record bytes through the
// adapter and measures Host inspect of the same captured cursor. It does
// not measure per-invocation publication throughput.
import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
	"github.com/mohanraj00/entelos/src/lifecycle-core/storetest"
)

func TestPostgresInspectVolume(t *testing.T) {
	out := os.Getenv("ENTELOS_PG_INSPECT_VOLUME")
	if out == "" {
		t.Skip("set ENTELOS_PG_INSPECT_VOLUME to a new output directory")
	}
	if err := os.Mkdir(out, 0o700); err != nil {
		t.Fatal(err)
	}
	n := volumeEnv(t, "ENTELOS_PG_INSPECT_RECORDS", 100000, 1000, 100000)
	pool := testPool(t)
	ctx := context.Background()
	name := newName(t)
	store := open(t, pool, name)
	const batch = 1000
	const samples = 5
	const media = "application/vnd.cel-lifecycle.receipt+json"
	padding := strings.Repeat("a", 1024)
	// Specify the exact bytes and independently calculate all expected refs
	// before starting the timed read. The adapter cannot supply the oracle.
	refs := make(lifecycle.Array, n)
	bodies := make([][]byte, n)
	for i := range n {
		body := fmt.Appendf(nil, "{\"format\":\"entelos.record/1\",\"padding\":\"%s\",\"scope\":\"team-a\",\"sequence\":%d}\n", padding, i)
		bodies[i] = body
		refs[i] = fmt.Sprintf("sha256:%x", sha256.Sum256(append([]byte(media+"\x00"), body...)))
	}
	server := map[string]string{}
	for _, q := range []string{"SELECT version()", "SHOW fsync", "SHOW synchronous_commit", "SHOW shared_buffers", "SHOW work_mem", "SHOW max_connections"} {
		var value string
		if err := pool.QueryRow(ctx, q).Scan(&value); err != nil {
			t.Fatal(err)
		}
		server[q] = value
	}
	type sample struct {
		Mode    string  `json:"mode"`
		Time    float64 `json:"ms"`
		Code    string  `json:"code"`
		Correct bool    `json:"correct"`
	}
	var measured []sample
	written := 0
	start := time.Now()
	var setup time.Duration
	defer func() {
		report := map[string]any{"records": n, "written": written, "batch": batch, "planned_samples": samples,
			"samples": measured, "setup_ms": float64(setup.Microseconds()) / 1000, "total_ms": float64(time.Since(start).Microseconds()) / 1000,
			"server": server, "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH, "gomaxprocs": runtime.GOMAXPROCS(0), "passed": !t.Failed()}
		raw, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			t.Error(err)
			return
		}
		if err := os.WriteFile(filepath.Join(out, "summary.json"), raw, 0o600); err != nil {
			t.Error(err)
		}
	}()
	cursor := ""
	for i := 0; i < n; i += batch {
		end := min(i+batch, n)
		result, err := store.Transact(cursor, "batch-"+strconv.Itoa(i), nil, func(v *lifecycle.View) (any, error) {
			for j := i; j < end; j++ {
				if got := v.PutRaw(media, bodies[j]); got != refs[j] {
					t.Fatalf("reference %d differs from fixture", j)
				}
			}
			v.State["receipts"] = refs[:end]
			return nil, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		cursor = result["cursor"].(string)
		written = end
	}
	setup = time.Since(start)
	fresh := open(t, pool, name)
	h, err := lifecycle.NewHost(fresh, nil, lifecycle.Object{"actor": "reviewer", "roles": lifecycle.Array{"reviewer"}, "scope": "team-a", "runner_actor": "runner", "worker": "worker", "functions": lifecycle.Array{"library"}})
	if err != nil {
		t.Fatal(err)
	}
	for i := range samples {
		mode := "warm"
		if i == 0 {
			mode = "cold"
		}
		begin := time.Now()
		result, err := h.Handle(lifecycle.Object{"op": "inspect", "cursor": cursor})
		elapsed := time.Since(begin)
		point := sample{Mode: mode, Time: float64(elapsed.Microseconds()) / 1000, Code: storetest.Code(err)}
		if err == nil {
			obj, ok := result.(lifecycle.Object)
			if ok && obj["cursor"] == cursor {
				state, ok := obj["state"].(lifecycle.Object)
				if ok {
					got, ok := state["receipts"].(lifecycle.Array)
					point.Correct = ok && len(got) == len(refs)
					if point.Correct {
						for j, ref := range got {
							if ref != refs[j] {
								point.Correct = false
								break
							}
						}
					}
				}
			}
		}
		measured = append(measured, point)
		t.Logf("%+v", point)
		if !point.Correct {
			t.Errorf("inspect attempt %d differs from independent fixture: %v", i, err)
		}
	}
}
