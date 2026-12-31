package lifecycle

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func diagnosticMetric(t *testing.T, d *Diagnostics, stage DiagnosticStage, result DiagnosticResult) (DiagnosticStageMetrics, DiagnosticResultMetrics) {
	t.Helper()
	for _, metric := range d.Snapshot() {
		if metric.Stage == stage {
			for _, category := range metric.Results {
				if category.Result == result {
					return metric, category
				}
			}
		}
	}
	t.Fatalf("missing stage %q or result %q", stage, result)
	return DiagnosticStageMetrics{}, DiagnosticResultMetrics{}
}

func expectDiagnostic(t *testing.T, d *Diagnostics, stage DiagnosticStage, result DiagnosticResult, count uint64) {
	t.Helper()
	metric, category := diagnosticMetric(t, d, stage, result)
	if category.Count != count || metric.Pending != 0 {
		t.Fatalf("%s %s: got %d, %d pending, want %d, zero pending", stage, result, category.Count, metric.Pending, count)
	}
}

func TestDiagnosticsAreBoundedAndClosed(t *testing.T) {
	var d Diagnostics
	spans := make([]DiagnosticSpan, DiagnosticCapacity)
	for i := range spans {
		spans[i] = d.Begin(DiagnosticQueue)
	}
	d.Begin(DiagnosticQueue).End(DiagnosticSuccess)
	d.Begin(DiagnosticStage("private scope")).End(DiagnosticSuccess)
	metric, _ := diagnosticMetric(t, &d, DiagnosticQueue, DiagnosticSuccess)
	if metric.Started != DiagnosticCapacity || metric.Pending != DiagnosticCapacity || metric.Dropped != 1 || metric.OldestPending <= 0 {
		t.Fatalf("unexpected pending metrics: %+v", metric)
	}
	for _, span := range spans {
		span.End(DiagnosticResult("private error"))
		span.End(DiagnosticSuccess)
	}
	expectDiagnostic(t, &d, DiagnosticQueue, DiagnosticFailure, DiagnosticCapacity)
	expectDiagnostic(t, &d, DiagnosticQueue, DiagnosticSuccess, 0)
	newSpan := d.Begin(DiagnosticQueue)
	spans[0].End(DiagnosticFailure) // a stale token cannot end a new span
	newSpan.End(DiagnosticSuccess)
	expectDiagnostic(t, &d, DiagnosticQueue, DiagnosticSuccess, 1)
	snapshot := d.Snapshot()
	raw, err := json.Marshal(snapshot)
	if err != nil || bytes.Contains(raw, []byte("private")) {
		t.Fatalf("export contains arbitrary data: %s %v", raw, err)
	}
	snapshot[0].Results[0].Count = 0
	expectDiagnostic(t, &d, DiagnosticQueue, DiagnosticSuccess, 1)
	var disabled *Diagnostics
	disabled.Begin(DiagnosticQueue).EndError(errors.New("secret"))
	if disabled.Snapshot() != nil {
		t.Fatal("disabled collector returned metrics")
	}
}

// failedDiagnosticExport is applied only to a detached snapshot.
type failedDiagnosticExport struct{}

func (failedDiagnosticExport) Write([]byte) (int, error) {
	return 0, errors.New("diagnostic export unavailable")
}

func TestObservedPolicyRefusalAndDuplicate(t *testing.T) {
	w, report := newPolicyWorld(t, &policyEngine{build: engineBuild, output: "refuse"}, "policy")
	var d Diagnostics
	h := w.host("reviewer", "reviewer", w.runner)
	h.SetDiagnostics(&d)
	before := must(w.store.Read(nil)).Cursor
	q := Object{"op": "policy_decide", "report_ref": report, "expected_revision": before, "request_key": "policy-refusal-fixture"}
	out, err := h.Handle(q)
	if err != nil {
		t.Fatal(err)
	}
	result := out.(Object)["result"].(Object)
	if at(result, "verdict", "outcome") != "refuse" || result["decision_ref"] == nil {
		t.Fatalf("expected recorded refusal: %v", result)
	}
	view := must(w.store.Read(nil))
	if view.Cursor == before || view.Cursor != out.(Object)["cursor"] {
		t.Fatal("the policy refusal was not recorded")
	}
	decision := must(view.Get(result["decision_ref"], "decision"))
	if decision["disposition"] != "reject" || decision["kind"] != "policy" {
		t.Fatalf("decision: %v", decision)
	}
	expectDiagnostic(t, &d, DiagnosticDecision, DiagnosticRefused, 1)
	expectDiagnostic(t, &d, DiagnosticTerminal, DiagnosticSuccess, 1)
	expectDiagnostic(t, &d, DiagnosticExecutor, DiagnosticSuccess, 2)
	if err := json.NewEncoder(failedDiagnosticExport{}).Encode(d.Snapshot()); err == nil {
		t.Fatal("export failure fixture did not fail")
	}
	duplicate, err := h.Handle(q)
	if err != nil || duplicate.(Object)["reused"] != true || duplicate.(Object)["cursor"] != out.(Object)["cursor"] || !equal(duplicate.(Object)["result"], result) {
		t.Fatalf("retry after export failure: %v %v", duplicate, err)
	}
	expectDiagnostic(t, &d, DiagnosticTerminal, DiagnosticDuplicate, 1)
	expectDiagnostic(t, &d, DiagnosticDecision, DiagnosticRefused, 1)
	stale := copyObject(q)
	stale["request_key"] = "another-fixture-request"
	if _, err := h.Handle(stale); faultCode(t, err) != "stale_revision" {
		t.Fatalf("expected stale revision: %v", err)
	}
	expectDiagnostic(t, &d, DiagnosticTerminal, DiagnosticRetry, 1)
	if must(w.store.Read(nil)).Cursor != view.Cursor {
		t.Fatal("retry or export changed the head")
	}
	raw, err := json.Marshal(d.Snapshot())
	if err != nil || strings.Contains(string(raw), "policy-refusal-fixture") || strings.Contains(string(raw), "sha256:") {
		t.Fatalf("export leaked record identifiers: %s %v", raw, err)
	}
}

func TestObservedPolicyAcceptance(t *testing.T) {
	w, report := newPolicyWorld(t, &policyEngine{build: engineBuild, output: "accept"}, "policy")
	var diagnostics Diagnostics
	h := w.host("reviewer", "reviewer", w.runner)
	h.SetDiagnostics(&diagnostics)
	out, err := h.Handle(Object{"op": "policy_decide", "report_ref": report, "expected_revision": must(w.store.Read(nil)).Cursor, "request_key": "policy-acceptance-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	result := out.(Object)["result"].(Object)
	if at(result, "verdict", "outcome") != "accept" || result["decision_ref"] == nil {
		t.Fatalf("expected recorded acceptance: %v", result)
	}
	decision := must(must(w.store.Read(nil)).Get(result["decision_ref"], "decision"))
	if decision["disposition"] != "accept" || decision["kind"] != "policy" {
		t.Fatalf("decision: %v", decision)
	}
	expectDiagnostic(t, &diagnostics, DiagnosticDecision, DiagnosticSuccess, 1)
	expectDiagnostic(t, &diagnostics, DiagnosticTerminal, DiagnosticSuccess, 1)
}

func TestObservedLostPublicationResult(t *testing.T) {
	w, _ := raceWorld(t, NewMemoryStore())
	_, decision := w.decided("pass")
	slow := &slowPublisher{release: make(chan struct{}), calls: make(chan slowCall, 1), late: make(chan struct{})}
	w.publisher, w.publishTimeout = slow, 200*time.Millisecond
	var d Diagnostics
	h := w.host("reviewer", "reviewer", w.runner)
	h.SetDiagnostics(&d)
	before := must(w.store.Read(nil)).Cursor
	q := Object{"op": "activate", "expected_revision": before, "request_key": "lost-callback-fixture", "decision_ref": decision, "targets": Array{}}
	if _, err := h.Handle(q); faultCode(t, err) != "publish_timeout" {
		t.Fatalf("expected timeout, got %v", err)
	}
	call := <-slow.calls
	close(slow.release)
	<-slow.late
	if must(w.store.Read(nil)).Cursor != before || w.activations() != nil {
		t.Fatal("lost callback committed an activation")
	}
	expectDiagnostic(t, &d, DiagnosticPublication, DiagnosticTimeout, 1)
	expectDiagnostic(t, &d, DiagnosticTerminal, DiagnosticTimeout, 1)
	fast := &testPublisher{}
	w.publisher = fast
	restarted := w.host("reviewer", "reviewer", w.runner)
	var fresh Diagnostics
	restarted.SetDiagnostics(&fresh)
	accepted, err := restarted.Handle(q)
	if err != nil || accepted.(Object)["reused"] != false || len(fast.records) != 1 || !bytes.Equal(call.record, fast.records[0]) {
		t.Fatalf("retry: %v %v", accepted, err)
	}
	expectDiagnostic(t, &fresh, DiagnosticActivation, DiagnosticSuccess, 1)
	expectDiagnostic(t, &fresh, DiagnosticPublication, DiagnosticSuccess, 1)
	expectDiagnostic(t, &fresh, DiagnosticTerminal, DiagnosticSuccess, 1)
	expectDiagnostic(t, &fresh, DiagnosticTerminal, DiagnosticTimeout, 0)
	if _, err := restarted.Handle(q); err != nil {
		t.Fatal(err)
	}
	expectDiagnostic(t, &fresh, DiagnosticTerminal, DiagnosticDuplicate, 1)
	if len(fast.records) != 1 || len(must(w.store.Read(nil)).State["events"].(Array)) != 1 {
		t.Fatal("duplicate publication or event")
	}
}
