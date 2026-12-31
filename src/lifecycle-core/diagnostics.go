package lifecycle

import (
	"context"
	"math"
	"slices"
	"sync"
	"time"
)

// DiagnosticStage and DiagnosticResult are closed diagnostic labels. They
// never carry request, record, scope or error text.
type DiagnosticStage string
type DiagnosticResult string

const (
	DiagnosticQueue       DiagnosticStage = "queue"
	DiagnosticWriterTurn  DiagnosticStage = "writer_turn"
	DiagnosticValidation  DiagnosticStage = "validation"
	DiagnosticExecutor    DiagnosticStage = "executor"
	DiagnosticDecision    DiagnosticStage = "decision"
	DiagnosticActivation  DiagnosticStage = "activation"
	DiagnosticPublication DiagnosticStage = "publication"
	DiagnosticTerminal    DiagnosticStage = "terminal"
)

const (
	DiagnosticSuccess   DiagnosticResult = "success"
	DiagnosticRefused   DiagnosticResult = "refused"
	DiagnosticDuplicate DiagnosticResult = "duplicate"
	DiagnosticRetry     DiagnosticResult = "retry"
	DiagnosticTimeout   DiagnosticResult = "timeout"
	DiagnosticFailure   DiagnosticResult = "failure"
	DiagnosticAborted   DiagnosticResult = "aborted"
)

var diagnosticStages = [...]DiagnosticStage{DiagnosticQueue, DiagnosticWriterTurn, DiagnosticValidation, DiagnosticExecutor,
	DiagnosticDecision, DiagnosticActivation, DiagnosticPublication, DiagnosticTerminal}
var diagnosticResults = [...]DiagnosticResult{DiagnosticSuccess, DiagnosticRefused, DiagnosticDuplicate, DiagnosticRetry, DiagnosticTimeout, DiagnosticFailure, DiagnosticAborted}

// DiagnosticCapacity bounds the number of outstanding spans that the
// zero-value Diagnostics remembers. Further starts increment Dropped.
const DiagnosticCapacity = 1024

// DiagnosticResultMetrics are counts and elapsed durations per result.
type DiagnosticResultMetrics struct {
	Result DiagnosticResult `json:"result"`
	Count  uint64           `json:"count"`
	Total  time.Duration    `json:"total_ns"`
	Max    time.Duration    `json:"max_ns"`
}

// DiagnosticStageMetrics is a snapshot of one stage. Started counts
// tracked starts, Pending counts those still outstanding, and Dropped
// counts starts that could not be tracked. OldestPending is zero when no
// tracked operation is pending.
type DiagnosticStageMetrics struct {
	Stage         DiagnosticStage           `json:"stage"`
	Started       uint64                    `json:"started"`
	Pending       uint64                    `json:"pending"`
	Dropped       uint64                    `json:"dropped"`
	OldestPending time.Duration             `json:"oldest_pending_ns"`
	Results       []DiagnosticResultMetrics `json:"results"`
}

type diagnosticSlot struct {
	started time.Time
	stage   int
	serial  uint64
}

type diagnosticCounts struct {
	started, pending, dropped uint64
	results                   [len(diagnosticResults)]DiagnosticResultMetrics
}

// Diagnostics is a bounded process-local collector. Its zero value is
// ready to use. It holds no observer callbacks, exporter or record data.
// A nil collector disables diagnostics. A collector must not be copied.
type Diagnostics struct {
	mu     sync.Mutex
	counts [len(diagnosticStages)]diagnosticCounts
	slots  [DiagnosticCapacity]diagnosticSlot
	next   int
	serial uint64
}

// DiagnosticSpan is an opaque token for one tracked start. Copies and
// repeated End calls are safe. A zero token is inactive.
type DiagnosticSpan struct {
	collector *Diagnostics
	slot      int
	serial    uint64
}

// Begin starts a stage. Unknown labels and nil collectors are ignored.
func (d *Diagnostics) Begin(stage DiagnosticStage) DiagnosticSpan {
	if d == nil {
		return DiagnosticSpan{}
	}
	index := slices.Index(diagnosticStages[:], stage)
	if index < 0 {
		return DiagnosticSpan{}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.slots {
		slot := (d.next + i) % len(d.slots)
		if d.slots[slot].started.IsZero() {
			d.serial++
			d.slots[slot] = diagnosticSlot{started: time.Now(), stage: index, serial: d.serial}
			d.next = (slot + 1) % len(d.slots)
			d.counts[index].started++
			d.counts[index].pending++
			return DiagnosticSpan{collector: d, slot: slot, serial: d.serial}
		}
	}
	d.counts[index].dropped++
	return DiagnosticSpan{}
}

// End finishes a tracked stage once. Unknown result labels count as
// failure, so they cannot add a new exported label.
func (s DiagnosticSpan) End(result DiagnosticResult) {
	d := s.collector
	if d == nil {
		return
	}
	index := slices.Index(diagnosticResults[:], result)
	if index < 0 {
		index = slices.Index(diagnosticResults[:], DiagnosticFailure)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	slot := &d.slots[s.slot]
	if slot.started.IsZero() || s.serial != slot.serial {
		return
	}
	elapsed := time.Since(slot.started)
	counts := &d.counts[slot.stage]
	metric := &counts.results[index]
	metric.Count++
	if elapsed > time.Duration(math.MaxInt64)-metric.Total {
		metric.Total = time.Duration(math.MaxInt64)
	} else {
		metric.Total += elapsed
	}
	metric.Max = max(metric.Max, elapsed)
	counts.pending--
	*slot = diagnosticSlot{}
}

// EndError classifies an operation error without exporting its text.
func (s DiagnosticSpan) EndError(err error) {
	if s.collector != nil {
		s.End(diagnosticError(err))
	}
}

func diagnosticError(err error) DiagnosticResult {
	if err == nil {
		return DiagnosticSuccess
	}
	if err == context.Canceled {
		return DiagnosticAborted
	}
	if err == context.DeadlineExceeded {
		return DiagnosticTimeout
	}
	if _, ok := err.(*requestError); ok {
		return DiagnosticRefused
	}
	f, ok := err.(*Fault)
	if !ok || f == nil {
		return DiagnosticFailure
	}
	switch f.Code {
	case "writer_turn_timeout", "publish_timeout", "rebase_timeout":
		return DiagnosticTimeout
	case "stale_revision", "update_in_progress":
		return DiagnosticRetry
	case "store_error", "invalid_store", "configuration_error", "implementation_unavailable", "runner_unavailable", "artifact_unavailable", "artifact_mismatch", "runtime_error":
		return DiagnosticFailure
	default:
		return DiagnosticRefused
	}
}

// Snapshot returns a detached copy of the bounded metrics. Callers export
// this copy outside the request and transaction; an export failure cannot
// change a receipt or the result of a Host call.
func (d *Diagnostics) Snapshot() []DiagnosticStageMetrics {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	metrics := make([]DiagnosticStageMetrics, len(diagnosticStages))
	for i, stage := range diagnosticStages {
		counts := &d.counts[i]
		metrics[i] = DiagnosticStageMetrics{Stage: stage, Started: counts.started, Pending: counts.pending, Dropped: counts.dropped,
			Results: make([]DiagnosticResultMetrics, len(diagnosticResults))}
		for j, result := range diagnosticResults {
			metrics[i].Results[j] = counts.results[j]
			metrics[i].Results[j].Result = result
		}
	}
	for _, slot := range d.slots {
		if !slot.started.IsZero() {
			metrics[slot.stage].OldestPending = max(metrics[slot.stage].OldestPending, now.Sub(slot.started))
		}
	}
	return metrics
}

// SetDiagnostics installs a collector before a Host starts serving. The
// Host's principal copies share the same collector. Nil disables it.
func (h *Host) SetDiagnostics(d *Diagnostics) { h.diagnostics = d }

func diagnosticPanic(span DiagnosticSpan, failure any) {
	if err, ok := failure.(error); ok {
		span.EndError(err)
	} else {
		span.End(DiagnosticAborted)
	}
}

func (h *Host) execute(files map[string][]byte, command string, inputs []byte, cases any) (result any, err error) {
	if h.diagnostics == nil {
		return h.Runtime.Execute(files, command, inputs, cases)
	}
	span := h.diagnostics.Begin(DiagnosticExecutor)
	defer func() {
		if failure := recover(); failure != nil {
			diagnosticPanic(span, failure)
			panic(failure)
		}
		if err != nil {
			span.EndError(err)
			return
		}
		status := lookupAny(result, "status")
		if command == "describe" && status == nil {
			bundle, bundleOK := lookupAny(result, "bundle_ref").(string)
			build, buildOK := lookupAny(result, "implementation_ref").(string)
			if bundleOK && bundle != "" && buildOK && build != "" {
				span.End(DiagnosticSuccess)
				return
			}
		}
		switch status {
		case "ok", "passed":
			span.End(DiagnosticSuccess)
		case "needs_input", "invalid_input", "input_type", "output_type", "invalid_request", "failed":
			span.End(DiagnosticRefused)
		default:
			span.End(DiagnosticFailure)
		}
	}()
	return h.Runtime.Execute(files, command, inputs, cases)
}

func (h *Host) qualifyObserved(input QualificationInput) (result Verdict, err error) {
	if h.diagnostics == nil {
		return h.Runner.Qualify(input)
	}
	span := h.diagnostics.Begin(DiagnosticExecutor)
	defer func() {
		if failure := recover(); failure != nil {
			diagnosticPanic(span, failure)
			panic(failure)
		}
		if err == nil && lookupAny(result.Outcome, "status") != "passed" {
			span.End(DiagnosticRefused)
			return
		}
		span.EndError(err)
	}()
	return h.Runner.Qualify(input)
}

func (h *Host) applyObserved(v *View, op string, q Object) (value any) {
	stage := DiagnosticStage("")
	switch op {
	case "decide", "policy_decide", "decide_case":
		stage = DiagnosticDecision
	case "activate", "suspend":
		stage = DiagnosticActivation
	}
	if h.diagnostics == nil || stage == "" {
		return h.apply(v, op, q)
	}
	span := h.diagnostics.Begin(stage)
	defer func() {
		if failure := recover(); failure != nil {
			diagnosticPanic(span, failure)
			panic(failure)
		}
		if stage == DiagnosticDecision {
			verdict := lookupAny(value, "verdict")
			if q["disposition"] == "reject" || lookupAny(verdict, "outcome") == "refuse" || lookupAny(verdict, "outcome") == "route" {
				span.End(DiagnosticRefused)
				return
			}
		}
		span.End(DiagnosticSuccess)
	}()
	return h.apply(v, op, q)
}
