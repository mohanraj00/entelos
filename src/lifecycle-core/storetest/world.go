// Package storetest is the test kit of the storage port. A store adapter
// runs these cases in its own tests, so each adapter passes the same
// vectors and the same Host cases as the stores of the lifecycle package.
// The package uses only the standard library and the lifecycle package.
//
// Each function takes a *testing.T and reports each failure on it. A Host
// in these cases uses a fixture runner and a fake CEL runtime, so no case
// needs a CEL executable or a network.
package storetest

import (
	"context"
	"crypto/rand"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

type (
	object = lifecycle.Object
	array  = lifecycle.Array
)

// Code gives the fault code of an error: "" for nil, the code of a
// *lifecycle.Fault, or "error:" and the text of another error.
func Code(err error) string {
	var f *lifecycle.Fault
	if errors.As(err, &f) {
		return f.Code
	}
	if err == nil {
		return ""
	}
	return "error:" + err.Error()
}

// head gives the current view of a store.
func head(t testing.TB, s lifecycle.Store) *lifecycle.View {
	t.Helper()
	v, err := s.Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

const ruleFunction = "record.visible"

var engineBuild = "sha256:" + strings.Repeat("e", 64)

// fixtureRunner gives the verdict "passed" for each bundle in its table.
type fixtureRunner struct{ passed map[string]bool }

func fixtureIdentity() string {
	return lifecycle.ContentRef(lifecycle.Envelope(lifecycle.Media("fixture-runner"), []byte("storetest")))
}

func (r *fixtureRunner) Identity() (string, error) { return fixtureIdentity(), nil }

func (r *fixtureRunner) Expected(lifecycle.Candidate) string { return fixtureIdentity() }

func (r *fixtureRunner) Qualify(in lifecycle.QualificationInput) (lifecycle.Verdict, error) {
	if !r.passed[in.Candidate.BundleRef] {
		return lifecycle.Verdict{}, lifecycle.NewFault("runner_unavailable", "the fixture has no verdict for this bundle", "runner")
	}
	return lifecycle.Verdict{Outcome: object{"status": "passed", "bundle_ref": in.Candidate.BundleRef,
		"implementation_ref": fixtureIdentity(), "cases": lifecycle.Int{Text: "1"}}}, nil
}

// fakeEngine describes and runs a bundle, and refuses check, so only the
// fixture runner qualifies.
type fakeEngine struct{}

func (fakeEngine) Build() (string, error) { return engineBuild, nil }

func (fakeEngine) Execute(files map[string][]byte, command string, inputs []byte, cases any) (any, error) {
	bundle := lifecycle.ContentRef(lifecycle.Envelope(lifecycle.Mimes["manifest"], files["manifest"]))
	switch command {
	case "describe":
		return object{"function_id": ruleFunction, "bundle_ref": bundle, "implementation_ref": engineBuild}, nil
	case "run":
		return object{"status": "ok", "bundle_ref": bundle, "implementation_ref": engineBuild, "result": true}, nil
	}
	return nil, lifecycle.NewFault("unexpected_command", "the fake engine does not run "+command, "runtime")
}

func manifest(rule string) string {
	return `{"caller_variables":[],"environment_ref":"env","limits":{},"profile":"p","rule":"` + rule + `"}`
}

func bundleRef(rule string) string {
	return lifecycle.ContentRef(lifecycle.Envelope(lifecycle.Mimes["manifest"], []byte(manifest(rule))))
}

var window = object{"function": ruleFunction, "from": "2026-11-01", "until": "2027-01-01"}

func with(base, extra object) object {
	out := object{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// recordPublisher keeps each record that it gets.
type recordPublisher struct {
	mu      sync.Mutex
	records [][]byte
}

func (p *recordPublisher) Publish(ctx context.Context, record, signed []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.records = append(p.records, record)
	return nil
}

func (p *recordPublisher) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.records)
}

// world is a set of Hosts on one store, with a signer and a publisher.
type world struct {
	t         testing.TB
	runner    *fixtureRunner
	signer    *lifecycle.Signer
	publisher lifecycle.Publisher
	limit     time.Duration
	keys      int
}

func newWorld(t testing.TB) *world {
	t.Helper()
	raw, err := lifecycle.NewSigningKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := lifecycle.NewSigner(raw)
	if err != nil {
		t.Fatal(err)
	}
	runner := &fixtureRunner{passed: map[string]bool{bundleRef("pass"): true}}
	return &world{t: t, runner: runner, signer: signer}
}

// host gives a Host of one actor with one role on a store.
func (w *world) host(store lifecycle.Store, actor, role string) *lifecycle.Host {
	w.t.Helper()
	context := object{"actor": actor, "roles": array{role}, "scope": "demo", "runner_actor": "fixture-runner",
		"worker": "worker-1", "functions": array{ruleFunction}}
	h, err := lifecycle.NewHostWithRunner(store, fakeEngine{}, w.runner, context)
	if err != nil {
		w.t.Fatal(err)
	}
	h.SetSigner(w.signer)
	h.SetPublisher(w.publisher)
	h.SetPublishTimeout(w.limit)
	return h
}

// must sends one write request at the current root and gives its result.
func (w *world) must(store lifecycle.Store, actor, role, op string, fields object) object {
	w.t.Helper()
	w.keys++
	q := object{"op": op, "expected_revision": head(w.t, store).Cursor, "request_key": op + "-" + strconv.Itoa(w.keys)}
	for k, v := range fields {
		q[k] = v
	}
	out, err := w.host(store, actor, role).Handle(q)
	if err != nil {
		w.t.Fatalf("%s: %v", op, err)
	}
	return out.(object)["result"].(object)
}

// decided records a source, a plan and a passed candidate, and gives the
// decision reference.
func (w *world) decided(store lifecycle.Store) string {
	w.t.Helper()
	source := w.must(store, "reviewer", "reviewer", "source", with(window, object{"text": "visible rule", "reason": "first", "supersedes": array{}}))["source_ref"]
	plan := w.must(store, "reviewer", "reviewer", "plan", object{"source_ref": source, "cases": array{object{"name": "one"}}, "origin": "independent", "supersedes": array{}})["plan_ref"]
	proposal := w.must(store, "author", "author", "propose", with(window, object{"base_snapshot": "", "source_ref": source,
		"bundle": object{"manifest": manifest("pass"), "environment": "{}", "source": "pass", "fixed": "{}"}, "reason": "first"}))
	report := w.must(store, "fixture-runner", "runner", "qualify", object{"snapshot_ref": proposal["snapshot_ref"], "plan_ref": plan})["report_ref"]
	return w.must(store, "reviewer", "reviewer", "decide", object{"report_ref": report, "reason": "fixture verdict"})["decision_ref"].(string)
}
