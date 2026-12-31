package storetest

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

// DiagnosticAttempt preserves every attempt, including errors and timeouts.
type DiagnosticAttempt struct {
	Index   int     `json:"index"`
	Attempt int     `json:"attempt"`
	WriteMS float64 `json:"write_ms"`
	LockMS  float64 `json:"lock_ms"`
	Code    string  `json:"code"`
}

type DiagnosticWrite struct {
	Index    int                 `json:"index"`
	QueueMS  float64             `json:"queue_ms"`
	WriteMS  float64             `json:"write_ms"`
	TotalMS  float64             `json:"total_ms"`
	Code     string              `json:"code"`
	Correct  bool                `json:"correct"`
	Attempts []DiagnosticAttempt `json:"attempts"`
}

type DiagnosticPhase struct {
	Observer bool                               `json:"observer"`
	Records  int                                `json:"records"`
	Writers  int                                `json:"writers"`
	Writes   []DiagnosticWrite                  `json:"writes"`
	WriteP50 float64                            `json:"write_p50_ms"`
	WriteP95 float64                            `json:"write_p95_ms"`
	WriteP99 float64                            `json:"write_p99_ms"`
	LockP50  float64                            `json:"lock_p50_ms"`
	LockP95  float64                            `json:"lock_p95_ms"`
	LockP99  float64                            `json:"lock_p99_ms"`
	Retries  int                                `json:"retries"`
	Failures int                                `json:"failures"`
	Attempts int                                `json:"attempts"`
	Codes    map[string]int                     `json:"attempt_codes"`
	Metrics  []lifecycle.DiagnosticStageMetrics `json:"metrics"`
}

func elapsedMS(duration time.Duration) float64 { return float64(duration.Nanoseconds()) / 1e6 }

// fixtureInput derives the expected digest directly from the literal
// canonical input JSON, without taking the digest from a receipt or Host.
func fixtureInput(n int) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(fmt.Sprintf("application/json\x00{\"state\":\"ready-%d\"}\n", n))))
}

func diagnosticQuantiles(values []float64) (float64, float64, float64) {
	if len(values) == 0 {
		return 0, 0, 0
	}
	sort.Float64s(values)
	return values[(len(values)-1)*50/100], values[(len(values)-1)*95/100], values[(len(values)-1)*99/100]
}

// RunDiagnosticWriterPhase uses a new store and a fixed set of concurrent
// requests. A failure stays in Writes and does not suppress later jobs.
func RunDiagnosticWriterPhase(t *testing.T, records, writers int, observer bool, open func() lifecycle.Store,
	acquire func(lifecycle.Store, *lifecycle.Diagnostics) (string, func(), error), progress func(DiagnosticWrite)) DiagnosticPhase {
	t.Helper()
	store := open()
	w := newWorld(t)
	w.must(store, "reviewer", "reviewer", "activate", object{"decision_ref": w.decided(store), "targets": array{}})
	w.must(store, "worker", "worker", "load", object{"function": ruleFunction, "date": "2026-11-15"})
	var collector *lifecycle.Diagnostics
	if observer {
		collector = &lifecycle.Diagnostics{}
	}
	result := DiagnosticPhase{Observer: observer, Records: records, Writers: writers, Writes: make([]DiagnosticWrite, records), Codes: map[string]int{}}
	type job struct {
		index  int
		queued time.Time
		span   lifecycle.DiagnosticSpan
	}
	jobs := make(chan job, records)
	for i := range records {
		jobs <- job{i, time.Now(), collector.Begin(lifecycle.DiagnosticQueue)}
	}
	close(jobs)
	var workers sync.WaitGroup
	for range writers {
		h := w.host(open(), "caller", "caller")
		h.SetDiagnostics(collector)
		workers.Go(func() {
			for j := range jobs {
				begin := time.Now()
				j.span.End(lifecycle.DiagnosticSuccess)
				write := DiagnosticWrite{Index: j.index, QueueMS: elapsedMS(begin.Sub(j.queued))}
				q := with(invokeFields(j.index), object{"op": "invoke", "request_key": fmt.Sprintf("diagnostic-%d", j.index)})
				for attempt := 1; attempt <= 3; attempt++ {
					started := time.Now()
					cursor, release, err := acquire(h.Store, collector)
					lockMS := elapsedMS(time.Since(started))
					var response any
					if err == nil {
						q["expected_revision"] = cursor
						response, err = h.Handle(q)
						release()
					}
					code := Code(err)
					if strings.HasPrefix(code, "error:") {
						code = "other_error"
					}
					write.Attempts = append(write.Attempts, DiagnosticAttempt{Index: j.index, Attempt: attempt, WriteMS: elapsedMS(time.Since(started)), LockMS: lockMS, Code: code})
					write.Code = code
					if err == nil {
						out, _ := response.(object)
						value, _ := out["result"].(object)
						receipt, _ := value["receipt"].(object)
						actual, _ := value["actual"].(object)
						write.Correct = out["reused"] == false && actual["result"] == true && actual["status"] == "ok" && receipt["inputs_ref"] == fixtureInput(j.index)
						break
					}
					if code != "stale_revision" || attempt == 3 {
						break
					}
					time.Sleep(time.Duration(attempt) * time.Millisecond)
				}
				write.WriteMS = elapsedMS(time.Since(begin))
				write.TotalMS = elapsedMS(time.Since(j.queued))
				result.Writes[j.index] = write
				if progress != nil {
					progress(write)
				}
			}
		})
	}
	workers.Wait()
	var writes, locks []float64
	for _, write := range result.Writes {
		writes = append(writes, write.WriteMS)
		if !write.Correct || write.Code != "" {
			result.Failures++
		}
		result.Retries += max(0, len(write.Attempts)-1)
		for _, attempt := range write.Attempts {
			result.Attempts++
			result.Codes[attempt.Code]++
			locks = append(locks, attempt.LockMS)
		}
	}
	result.WriteP50, result.WriteP95, result.WriteP99 = diagnosticQuantiles(writes)
	result.LockP50, result.LockP95, result.LockP99 = diagnosticQuantiles(locks)
	result.Metrics = collector.Snapshot()
	// Successful requests each have one independently expected input digest
	// and log position. A failed request has no accepted receipt.
	view := head(t, store)
	refs := view.State["receipts"].(array)
	if len(refs) != records {
		t.Errorf("receipt count %d, frozen workload requires %d", len(refs), records)
	}
	expected := map[string]bool{}
	for _, write := range result.Writes {
		if write.Correct {
			expected[fixtureInput(write.Index)] = true
		}
	}
	if len(refs) != len(expected) {
		t.Errorf("receipt count %d, expected %d", len(refs), len(expected))
	}
	for i, ref := range refs {
		record, err := view.Get(ref, "receipt")
		if err != nil {
			t.Error(err)
			continue
		}
		input, _ := record["inputs_ref"].(string)
		if !expected[input] || record["log_cursor"] != (lifecycle.Int{Text: fmt.Sprint(i + 1)}) {
			t.Errorf("unexpected receipt at position %d", i+1)
		}
		delete(expected, input)
	}
	if len(expected) != 0 {
		t.Errorf("missing %d expected receipts", len(expected))
	}
	if result.Failures != 0 {
		t.Errorf("%d of %d writes failed", result.Failures, records)
	}
	return result
}

// BuildDiagnosticRecovery writes three sequential invocations with known
// inputs. The caller records the independently expected store head.
func BuildDiagnosticRecovery(t *testing.T, store lifecycle.Store) {
	t.Helper()
	w := newWorld(t)
	w.must(store, "reviewer", "reviewer", "activate", object{"decision_ref": w.decided(store), "targets": array{}})
	w.must(store, "worker", "worker", "load", object{"function": ruleFunction, "date": "2026-11-15"})
	h := w.host(store, "caller", "caller")
	var diagnostics lifecycle.Diagnostics
	h.SetDiagnostics(&diagnostics)
	for i := range 3 {
		q := with(invokeFields(i), object{"op": "invoke", "request_key": fmt.Sprintf("restore-%d", i), "expected_revision": head(t, store).Cursor})
		out, err := h.Handle(q)
		if err != nil || out.(object)["reused"] != false {
			t.Fatalf("restore fixture invoke %d: %v %v", i, out, err)
		}
	}
}

// CheckDiagnosticRecovery verifies three independently specified receipt
// inputs in exact order at the expected cursor, and reads the answer bytes.
// It returns the first stored receipt reference for corruption injection.
func CheckDiagnosticRecovery(t *testing.T, store lifecycle.Store, expectedHead string) string {
	t.Helper()
	view := head(t, store)
	if view.Cursor != expectedHead {
		t.Fatalf("head %q, want %q", view.Cursor, expectedHead)
	}
	refs := view.State["receipts"].(array)
	if len(refs) != 3 {
		t.Fatalf("receipt count %d, want 3", len(refs))
	}
	for i, ref := range refs {
		record, err := view.Get(ref, "receipt")
		if err != nil {
			t.Fatal(err)
		}
		if record["inputs_ref"] != fixtureInput(i) || record["log_cursor"] != (lifecycle.Int{Text: fmt.Sprint(i + 1)}) || record["mode"] != "invoke" {
			t.Fatalf("unexpected receipt %d", i+1)
		}
		body, err := view.GetRaw(record["response_ref"], "application/json")
		if err != nil {
			t.Fatal(err)
		}
		value, err := lifecycle.Decode(body)
		if err != nil || value.(object)["status"] != "ok" || value.(object)["result"] != true {
			t.Fatalf("unexpected answer %d: %v", i+1, err)
		}
	}
	// A new Host and a new collector have no diagnostic history. The
	// accepted request key in the restored store still returns its first
	// receipt without a second write or executor call.
	h := newWorld(t).host(store, "caller", "caller")
	var diagnostics lifecycle.Diagnostics
	h.SetDiagnostics(&diagnostics)
	q := with(invokeFields(0), object{"op": "invoke", "request_key": "restore-0", "expected_revision": ""})
	result, err := h.Handle(q)
	if err != nil || result.(object)["reused"] != true || result.(object)["result"].(object)["receipt_ref"] != refs[0] {
		t.Fatalf("restarted request retry: %v %v", result, err)
	}
	if head(t, store).Cursor != expectedHead {
		t.Fatal("retry changed the restored head")
	}
	for _, metric := range diagnostics.Snapshot() {
		switch metric.Stage {
		case lifecycle.DiagnosticExecutor:
			if metric.Started != 0 {
				t.Fatal("retry executed again")
			}
		case lifecycle.DiagnosticTerminal:
			for _, category := range metric.Results {
				if category.Result == lifecycle.DiagnosticDuplicate && category.Count != 1 {
					t.Fatal("fresh collector did not record the retry")
				}
			}
		}
	}
	return refs[0].(string)
}
