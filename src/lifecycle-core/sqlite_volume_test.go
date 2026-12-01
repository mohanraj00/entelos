//go:build entelos_sqlite

package lifecycle

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"
)

const (
	sqliteVolumeBytes   = 1_000_000_000
	sqliteVolumeWriteMS = 1000
	sqliteVolumeRetryMS = 300_000
)

type sqliteVolumePoint struct {
	Receipts  int     `json:"receipts"`
	Bytes     int64   `json:"store_bytes"`
	P50       float64 `json:"write_p50_ms"`
	P95       float64 `json:"write_p95_ms"`
	Retry     float64 `json:"first_retry_ms"`
	RetryCode string  `json:"first_retry_code"`
	Inspect   float64 `json:"inspect_ms"`
	Events    float64 `json:"decision_events_ms"`
}

// Set ENTELOS_SQLITE_VOLUME to a fresh output directory. The run keeps
// each checkpoint and the per-write timings there.
func TestSQLiteStoreVolume(t *testing.T) {
	out := os.Getenv("ENTELOS_SQLITE_VOLUME")
	if out == "" {
		t.Skip("set ENTELOS_SQLITE_VOLUME to run the SQLite volume test")
	}
	max := 20_000
	if raw := os.Getenv("ENTELOS_SQLITE_VOLUME_MAX"); raw != "" {
		var err error
		max, err = strconv.Atoi(raw)
		if err != nil || max < 1000 || max > 20_000 {
			t.Fatal("ENTELOS_SQLITE_VOLUME_MAX must be an integer from 1000 to 20000")
		}
	}
	if err := os.Mkdir(out, 0o700); err != nil {
		t.Fatal(err)
	}
	storeDir := filepath.Join(out, "store")
	if err := os.Mkdir(storeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(storeDir, "volume.db")
	store, err := OpenSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	r := &volumeRun{t: t, path: path, store: store, cursor: "",
		runner: &fixtureRunner{name: "fixture-a", verdicts: map[string]string{bundleRefOf("pass"): "passed"}}}
	r.prepare()
	caller := r.host("caller", "caller", store)
	reviewer := r.host("reviewer", "reviewer", store)
	events := r.host("events", "event_reader", store)
	csv, err := os.Create(filepath.Join(out, "writes.csv"))
	if err != nil {
		t.Fatal(err)
	}
	defer csv.Close()
	fmt.Fprintln(csv, "receipt,write_ms")

	var first, original Object
	var points []sqliteVolumePoint
	var traffic []sqliteVolumeTraffic
	var stop string
	save := func() {
		t.Helper()
		sqliteSaveVolume(t, out, points, traffic, stop, sqliteStoreBytes(t, storeDir))
	}
	for _, mark := range []int{100, 500, 1000, 2000, 4600, 5000, 10000, 20000} {
		mark = min(mark, max)
		var lat []time.Duration
		for r.written < mark {
			n := r.written
			fields := invokeFields(n)
			if first == nil {
				first = with(fields, Object{"op": "invoke", "expected_revision": r.cursor, "request_key": "v-" + strconv.Itoa(r.keys+1)})
			}
			start := time.Now()
			result, err := r.write(caller, "invoke", fields)
			if err != nil {
				t.Fatalf("receipt %d: %v", n+1, err)
			}
			d := time.Since(start)
			lat = append(lat, d)
			r.written++
			if n == 0 {
				original = Object{"cursor": r.cursor, "result": result, "reused": true}
			}
			if _, err := fmt.Fprintf(csv, "%d,%.3f\n", r.written, float64(d.Microseconds())/1000); err != nil {
				t.Fatal(err)
			}
			if r.written%100 == 0 && sqliteStoreBytes(t, storeDir) >= sqliteVolumeBytes {
				break
			}
		}
		point := sqliteVolumePoint{Receipts: r.written, Bytes: sqliteStoreBytes(t, storeDir)}
		point.P50, point.P95, _ = quantiles(lat)
		for _, suffix := range []string{"-wal", "-shm"} {
			if _, err := os.Stat(path + suffix); err != nil {
				t.Fatal(err)
			}
		}
		point.Retry, point.RetryCode = timed(func() error {
			got, err := caller.Handle(first)
			if err == nil && string(Encode(got)) != string(Encode(original)) {
				return errors.New("retry differs from the original cursor or result")
			}
			return err
		})
		if point.RetryCode != "ok" {
			t.Fatal(point.RetryCode)
		}
		measure := func(h *Host, request Object) float64 {
			ms, code := timed(func() error { _, err := h.Handle(request); return err })
			if code != "ok" {
				t.Fatal(code)
			}
			return ms
		}
		point.Inspect = measure(reviewer, Object{"op": "inspect"})
		point.Events = measure(events, Object{"op": "decision_events", "limit": Int{Text: "256"}})
		points = append(points, point)
		t.Logf("%+v", point)
		if point.Bytes >= sqliteVolumeBytes || point.P95 >= sqliteVolumeWriteMS || point.Retry >= sqliteVolumeRetryMS {
			stop = fmt.Sprintf("a limit was reached at %d receipts", r.written)
		}
		save()
		if stop != "" || mark == max {
			break
		}
	}

	if stop == "" {
		for _, offered := range []int{5, 10, 20, 50, 100} {
			traffic = append(traffic, sqliteMeasureTraffic(r, storeDir, 1, offered, false))
		}
		for _, writers := range []int{1, 2, 4} {
			traffic = append(traffic, sqliteMeasureTraffic(r, storeDir, writers, 0, false))
			traffic = append(traffic, sqliteMeasureTraffic(r, storeDir, writers, 0, true))
		}
	}
	save()
	if r.written < 1000 {
		t.Fatalf("only %d receipts, want at least 1000", r.written)
	}
}

func sqliteSaveVolume(t *testing.T, out string, points []sqliteVolumePoint, traffic []sqliteVolumeTraffic, stop string, bytes int64) {
	t.Helper()
	identity, err := Implementation()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.MarshalIndent(map[string]any{
		"checkpoints": points, "traffic": traffic, "stopped": stop, "final_store_bytes": bytes,
		"implementation_ref": identity, "go": runtime.Version(), "goos": runtime.GOOS, "goarch": runtime.GOARCH,
		"journal_mode": "wal", "synchronous": "FULL", "busy_timeout_ms": sqliteBusyMS,
		"wal_autocheckpoint_pages": sqliteCheckpointPages,
		"gomaxprocs":               runtime.GOMAXPROCS(0), "gogc": os.Getenv("GOGC"),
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

type sqliteVolumeTraffic struct {
	Writers int     `json:"writers"`
	Offered int     `json:"offered_per_s"`
	Queued  bool    `json:"queued"`
	Writes  int     `json:"writes"`
	Stale   int     `json:"stale_revision"`
	Busy    int     `json:"lock_timeouts"`
	PerS    float64 `json:"writes_per_s"`
	P50     float64 `json:"write_p50_ms"`
	P95     float64 `json:"write_p95_ms"`
}

func sqliteMeasureTraffic(r *volumeRun, storeDir string, writers, offered int, queued bool) sqliteVolumeTraffic {
	r.t.Helper()
	type job struct {
		host    *Host
		store   *SQLiteStore
		request Object
		done    chan error
	}
	write := func(j job) error {
		// The trusted caller assigns the current cursor at service time.
		// Host.Handle applies all checks before the write can publish.
		head, err := sqliteHead(j.store.db)
		if err != nil {
			return sqliteFault(err)
		}
		j.request["expected_revision"] = head.cursor
		_, err = j.host.Handle(j.request)
		return err
	}
	var queue chan job
	var drained chan struct{}
	if queued {
		queue = make(chan job, writers)
		drained = make(chan struct{})
		go func() {
			defer close(drained)
			for j := range queue {
				j.done <- write(j)
			}
		}()
	}

	stats := sqliteVolumeTraffic{Writers: writers, Offered: offered, Queued: queued}
	start := time.Now()
	var mu sync.Mutex
	var lat []time.Duration
	var workers sync.WaitGroup
	for w := 0; w < writers; w++ {
		workers.Go(func() {
			store := r.store.(*SQLiteStore)
			var err error
			h := r.host("caller", "caller", store)
			mode := fmt.Sprintf("%d-%d-%t-%d", writers, offered, queued, w)
			for i := 0; ; i++ {
				if i%10 == 0 && sqliteStoreBytes(r.t, storeDir) >= sqliteVolumeBytes {
					return
				}
				if offered == 0 {
					if i == 100 {
						return
					}
				} else {
					if time.Since(start) >= 5*time.Second {
						return
					}
					time.Sleep(time.Until(start.Add(time.Duration(i) * time.Second / time.Duration(offered))))
				}
				q := with(invokeFields(1_000_000+i), Object{"op": "invoke", "request_key": fmt.Sprintf("traffic-%s-%d", mode, i)})
				begin := time.Now()
				j := job{host: h, store: store, request: q}
				for {
					if queue == nil {
						err = write(j)
					} else {
						j.done = make(chan error, 1)
						queue <- j
						err = <-j.done
					}
					mu.Lock()
					if err == nil {
						stats.Writes++
						lat = append(lat, time.Since(begin))
						mu.Unlock()
						break
					}
					var f *Fault
					switch {
					case errors.As(err, &f) && f.Code == "stale_revision":
						stats.Stale++
					case errors.As(err, &f) && f.Code == "store_error" && f.Message == sqliteLockWait:
						stats.Busy++
					default:
						mu.Unlock()
						r.t.Error(err)
						return
					}
					mu.Unlock()
				}
			}
		})
	}
	workers.Wait()
	if queue != nil {
		close(queue)
		<-drained
	}
	stats.P50, stats.P95, _ = quantiles(lat)
	stats.PerS = float64(stats.Writes) / time.Since(start).Seconds()
	r.t.Logf("%+v", stats)
	return stats
}

// sqliteStoreBytes gives the size of the store files. It reports an error
// with t.Errorf, so a writer goroutine can call it. After an error it gives
// the largest size, so that each write loop stops.
func sqliteStoreBytes(t *testing.T, dir string) int64 {
	t.Helper()
	n, err := dirSize(os.DirFS(dir))
	if err != nil {
		t.Errorf("store size: %v", err)
		return math.MaxInt64
	}
	return n
}
