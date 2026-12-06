package lifecycle

// The vectors of src/protocol/content/vectors/rebase-cases.json, run on the
// rule functions of the rebase and on a Host. The expected values come from
// the vector file. A person wrote them from REBASE.md. No expected value
// comes from a run of this code.

import (
	"os"
	"strings"
	"testing"
	"time"
)

const (
	menuSubject  = "content:menu/base"
	notesSubject = "content:house-notes/kitchen-a"
	checkName    = "notes.conflict"
)

var notesHead = Object{"kind": "content", "collection": "house-notes", "partition": "kitchen-a"}

func rebaseVectors(t *testing.T) Object {
	t.Helper()
	return contentVectors(t, "rebase-cases.json")
}

func manifestText(doc Object, name any) string {
	return text(doc["manifests"].(Object)[name.(string)].(Object)["text"])
}

func manifestRef(doc Object, name any) string {
	return text(doc["manifests"].(Object)[name.(string)].(Object)["ref"])
}

func decoded(t *testing.T, raw string) Object {
	t.Helper()
	value, err := Decode([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return value.(Object)
}

// The layer rules give the stated result of each layer case.
func TestRebaseLayerVectors(t *testing.T) {
	doc := rebaseVectors(t)
	for _, raw := range doc["layer_cases"].(Array) {
		c := raw.(Object)
		got := judgeCandidate(Object{"kind": "content", "manifest": c["manifest"]}).Object()
		if !equal(got, c["expect"]) {
			t.Errorf("%s: %s, want %s", c["name"], Encode(got), Encode(c["expect"]))
		}
	}
	for name, raw := range doc["manifests"].(Object) {
		got := judgeCandidate(Object{"kind": "content", "manifest": raw.(Object)["text"]})
		if !got.Valid || got.Ref != raw.(Object)["ref"] {
			t.Errorf("manifest %s: %s", name, Encode(got.Object()))
		}
	}
}

// oldUpstream gives the manifest of the vectors that a layer names in
// upstream.ref.
func oldUpstream(t *testing.T, doc, layer Object) Object {
	t.Helper()
	for _, raw := range doc["manifests"].(Object) {
		if raw.(Object)["ref"] == item(item(layer, "upstream"), "ref") {
			return decoded(t, text(raw.(Object)["text"]))
		}
	}
	t.Fatal("the vectors have no manifest of the old upstream head")
	return nil
}

// The rule functions give the stated text, record and replay result of each
// case that passes the request checks. TestHostRebaseVectors runs the
// request checks.
func TestRebaseVectors(t *testing.T) {
	doc := rebaseVectors(t)
	defaults := doc["defaults"].(Object)
	records := map[string]Object{}
	for _, raw := range doc["cases"].(Array) {
		c := merge(copyObject(defaults), raw.(Object))
		name, expect := text(c["name"]), c["expect"].(Object)
		if _, refused := expect["error"]; refused {
			continue
		}
		layer := decoded(t, manifestText(doc, c["layer"]))
		check, _ := c["check"].(Object)
		calls, _ := c["calls"].(Object)
		manifest, record, _ := judgeRebase(rebaseCase{date: text(c["date"]), fromRef: text(c["from_snapshot_ref"]), layer: layer,
			layerRef: manifestRef(doc, c["layer"]), old: oldUpstream(t, doc, layer), next: decoded(t, manifestText(doc, c["upstream"])),
			upstreamRef: manifestRef(doc, c["upstream"]), decisions: c["decisions"].(Array), configured: c["configured"] == true,
			check: check, typed: true,
			call: func(id string, _ Object) (any, any) {
				call, ok := calls[id].(Object)
				if !ok {
					t.Errorf("%s: the rules reach the call of %s, and the case has no call", name, id)
					return nil, "no_call"
				}
				return call["output"], call["error"]
			}})
		if manifest != manifestText(doc, expect["manifest"]) {
			t.Errorf("%s: text\n%s\nwant\n%s", name, manifest, manifestText(doc, expect["manifest"]))
		}
		if !equal(record, expect["record"]) {
			t.Errorf("%s: record\n%s\nwant\n%s", name, Encode(record), Encode(expect["record"]))
		}
		clean, conflicts := rebaseLists(record)
		if !equal(clean, expect["clean"]) || !equal(conflicts, expect["conflicts"]) {
			t.Errorf("%s: clean %s, conflicts %s", name, Encode(clean), Encode(conflicts))
		}
		records[name] = record
	}
	for _, raw := range doc["replays"].(Array) {
		r := raw.(Object)
		name := text(r["name"])
		stored, _ := r["store_check"].(Object)
		calls, _ := r["calls"].(Object)
		got := replayRebase(records[text(r["of"])], stored, text(r["build"]), func(id string) (any, any) {
			call, ok := calls[id].(Object)
			if !ok {
				t.Errorf("%s: the replay reaches the call of %s, and the case has no call", name, id)
				return nil, "no_call"
			}
			return call["output"], call["error"]
		})
		if !equal(got, r["expect"]) {
			t.Errorf("%s: replay %s, want %s", name, Encode(got), Encode(r["expect"]))
		}
	}
}

func TestRebaseContext(t *testing.T) {
	base := Object{"actor": "a", "roles": Array{"reviewer"}, "scope": "demo", "runner_actor": "r", "worker": "w",
		"functions": Array{checkName, notesSubject}}
	entry := Object{"head": notesHead, "function": checkName}
	if _, err := NewHost(NewMemoryStore(), &fakeEngine{build: engineBuild}, merge(copyObject(base), Object{"conflict_checks": Array{entry}})); err != nil {
		t.Fatal(err)
	}
	for _, list := range []any{
		"notes.conflict",
		Array{Object{"head": notesHead}},
		Array{Object{"head": notesHead, "function": "other.check"}},
		Array{Object{"head": notesHead, "function": checkName, "extra": true}},
		Array{Object{"head": Object{"kind": "cel-bundle", "function": checkName, "scope": "demo"}, "function": checkName}},
		Array{entry, entry},
	} {
		_, err := NewHost(NewMemoryStore(), &fakeEngine{build: engineBuild}, merge(copyObject(base), Object{"conflict_checks": list}))
		if fault, ok := err.(*Fault); !ok || fault.Code != "configuration_error" {
			t.Errorf("%s: %v, want configuration_error", Encode(list), err)
		}
	}
}

// rebaseRunner passes each candidate. It is a fixture, not a qualification.
type rebaseRunner struct{}

func (rebaseRunner) Identity() (string, error) { return fixtureIdentity("rebase-fixture"), nil }

func (rebaseRunner) Expected(Candidate) string { return fixtureIdentity("rebase-fixture") }

func (rebaseRunner) Qualify(in QualificationInput) (Verdict, error) {
	return Verdict{Outcome: Object{"status": "passed", "bundle_ref": in.Candidate.BundleRef,
		"implementation_ref": fixtureIdentity("rebase-fixture"), "cases": Int{Text: "1"}}}, nil
}

// rebaseEngine is a Go fake of the CEL runtime. A run of a cel-typed/v1
// bundle gives the next stated call. It is not a CEL engine; the scenario
// TestRebaseLifecycleOnCEL runs a real check.
type rebaseEngine struct {
	t     *testing.T
	build string
	calls []Object
	runs  int
	// delay is the time of each check call.
	delay time.Duration
}

func (e *rebaseEngine) Build() (string, error) { return e.build, nil }

func (e *rebaseEngine) Execute(files map[string][]byte, command string, inputs []byte, cases any) (any, error) {
	manifest := must(Decode(files["manifest"])).(Object)
	out := Object{"status": "ok", "bundle_ref": ContentRef(Envelope(Mimes["manifest"], files["manifest"])), "implementation_ref": e.build}
	switch command {
	case "describe":
		out["function_id"] = lookup(manifest, "function_id", "record.visible")
		return out, nil
	case "run":
		if manifest["profile"] != policyProfile {
			out["result"] = true
			return out, nil
		}
		if e.runs >= len(e.calls) {
			e.t.Errorf("the Host calls the check %d times, and the case has %d calls", e.runs+1, len(e.calls))
			out["status"] = "no_call"
			return out, nil
		}
		time.Sleep(e.delay)
		call := e.calls[e.runs]
		e.runs++
		if code, failed := call["error"]; failed {
			out["status"] = code
		} else {
			out["value"] = call["output"]
		}
		return out, nil
	}
	return nil, NewFault("unexpected_command", "the rebase engine does not run "+command, "runtime")
}

// rebaseRun is one vector case on a Host.
type rebaseRun struct {
	t         *testing.T
	doc       Object
	w         *world
	engine    *rebaseEngine
	sources   map[string]string
	plans     map[string]string
	layer     Object
	from      string
	decision  string
	rebaseRef string
}

var wide = Object{"from": "2025-01-01", "until": "2029-01-01"}

func (r *rebaseRun) subject(function string) (source, plan string) {
	if _, has := r.sources[function]; !has {
		w := r.w
		r.sources[function] = w.must("reviewer", "reviewer", "source", with(wide, Object{"function": function, "text": "invented rules",
			"reason": "first", "supersedes": Array{}}))["source_ref"].(string)
		r.plans[function] = w.must("reviewer", "reviewer", "plan", Object{"source_ref": r.sources[function], "cases": Array{Object{"name": "one"}},
			"origin": "independent", "supersedes": Array{}})["plan_ref"].(string)
	}
	return r.sources[function], r.plans[function]
}

func (r *rebaseRun) propose(manifest string) (Object, error) {
	result := judgeCandidate(Object{"kind": "content", "manifest": manifest})
	source, _ := r.subject(result.subject())
	return r.w.do("author", "author", r.w.runner, "propose", with(wide, Object{"candidate": Object{"kind": "content", "manifest": manifest},
		"source_ref": source, "reason": "update"}))
}

func (r *rebaseRun) mustPropose(manifest string) string {
	r.t.Helper()
	out, err := r.propose(manifest)
	if err != nil {
		r.t.Fatalf("propose: %v", err)
	}
	return out["snapshot_ref"].(string)
}

func (r *rebaseRun) qualify(function, snapshot string) string {
	_, plan := r.subject(function)
	return r.w.must("fixture-runner", "runner", "qualify", Object{"snapshot_ref": snapshot, "plan_ref": plan})["report_ref"].(string)
}

// newRebaseRun makes the state of one vector case: the old upstream head,
// the check function, the layer with its verdicts and the moved upstream
// head.
func newRebaseRun(t *testing.T, doc, c Object) *rebaseRun {
	t.Helper()
	now := text(c["date"]) + "T09:00:00Z"
	engine := &rebaseEngine{t: t, build: engineBuild}
	w := newWorld(t, rebaseRunner{})
	w.now, w.engine = &now, engine
	w.functions = Array{menuSubject, notesSubject, checkName, "record.visible"}
	w.context = Object{}
	if c["configured"] == true {
		w.context["conflict_checks"] = Array{Object{"head": notesHead, "function": checkName}}
	}
	r := &rebaseRun{t: t, doc: doc, w: w, engine: engine, sources: map[string]string{}, plans: map[string]string{}}
	r.mustPropose(manifestText(doc, "menu-1"))
	if check, active := c["check"].(Object); active {
		// A check without a bundle_ref in the vectors is the check of a
		// bundle that is not a typed rule.
		profile := policyProfile
		if _, has := check["bundle_ref"]; !has {
			profile = "p"
		}
		manifest := string(Encode(Object{"caller_variables": check["inputs"], "environment_ref": "env", "function_id": checkName,
			"limits": Object{}, "profile": profile}))
		source, _ := r.subject(checkName)
		snapshot := w.must("author", "author", "propose", with(wide, Object{"function": checkName, "base_snapshot": "", "source_ref": source,
			"bundle": Object{"manifest": manifest, "environment": `{"output":{"type":"string"}}`, "source": text(doc["synthetic_check"]), "fixed": "{}"},
			"reason": "the conflict check"}))["snapshot_ref"].(string)
		decision := w.must("reviewer", "reviewer", "decide", Object{"report_ref": r.qualify(checkName, snapshot), "reason": "a person approves the check"})["decision_ref"]
		event := w.must("reviewer", "reviewer", "activate", Object{"decision_ref": decision, "targets": Array{}})["event_ref"]
		if check["suspended"] == true {
			w.must("reviewer", "reviewer", "suspend", with(wide, Object{"function": checkName, "targets": Array{event}, "reason": "the check is wrong"}))
		}
	}
	if c["layer"] == nil {
		// A CEL snapshot has no rebase.
		r.from, _, _ = w.candidate("pass")
	} else {
		text := manifestText(doc, c["layer"])
		r.layer = decoded(t, text)
		r.from = r.mustPropose(text)
		report := r.qualify(notesSubject, r.from)
		switch c["approval"] {
		case "approved", "stale":
			r.decision = w.must("reviewer", "reviewer", "decide", Object{"report_ref": report, "reason": "accept"})["decision_ref"].(string)
		case "rejected":
			w.must("reviewer", "reviewer", "decide", Object{"report_ref": report, "reason": "reject", "disposition": "reject"})
		}
		if c["approval"] == "stale" {
			// A later candidate of the layer moves its head.
			later := merge(r.layer, Object{"base": manifestRef(doc, c["layer"]), "metadata": Object{"note": "later"}})
			raw := Encode(later)
			r.mustPropose(string(raw[:len(raw)-1]))
		}
	}
	// Move the upstream head from the first menu to the head of the case.
	var chain []string
	for name := text(c["head"]); name != "menu-1"; {
		chain = append([]string{name}, chain...)
		base := decoded(t, manifestText(doc, name))["base"]
		name = ""
		for other := range doc["manifests"].(Object) {
			if manifestRef(doc, other) == base {
				name = other
			}
		}
	}
	for _, name := range chain {
		r.mustPropose(manifestText(doc, name))
	}
	if r.layer != nil {
		calls, _ := c["calls"].(Object)
		for _, x := range r.layer["items"].(Array) {
			if call, has := calls[text(item(x, "item_id"))].(Object); has {
				engine.calls = append(engine.calls, call)
			}
		}
	}
	return r
}

func (r *rebaseRun) read(q Object) Object {
	r.t.Helper()
	role := "reviewer"
	if q["op"] == "approval" {
		role = "reader"
	}
	out, err := r.w.host(role, role, r.w.runner).Handle(q)
	if err != nil {
		r.t.Fatalf("%s: %v", q["op"], err)
	}
	return out.(Object)
}

// The Host gives the stated refusal or the stated candidate, lists and item
// results of each case. The references of the snapshots, the decisions and
// the check are those of the store of the test, not the invented ones of
// the vectors.
func TestHostRebaseVectors(t *testing.T) {
	doc := rebaseVectors(t)
	defaults := doc["defaults"].(Object)
	runs := map[string]*rebaseRun{}
	for _, raw := range doc["cases"].(Array) {
		c := merge(copyObject(defaults), raw.(Object))
		name, expect := text(c["name"]), c["expect"].(Object)
		r := newRebaseRun(t, doc, c)
		before := must(r.w.store.Read(nil)).Cursor
		out, err := r.w.do("author", "author", r.w.runner, "rebase", Object{"snapshot_ref": r.from, "upstream": manifestRef(doc, c["upstream"]),
			"reason": "the menu changed"})
		if code, refused := expect["error"]; refused {
			if err == nil || faultCode(t, err) != code {
				t.Errorf("%s: %v, want %s", name, err, code)
			}
			// A refusal writes nothing, so the root does not change.
			if after := must(r.w.store.Read(nil)).Cursor; after != before {
				t.Errorf("%s: a refusal changed the root", name)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		want := expect["record"].(Object)
		if !equal(out["candidate"], want["candidate"]) || !equal(out["clean"], expect["clean"]) || !equal(out["conflicts"], expect["conflicts"]) ||
			!equal(out["head"], notesHead) {
			t.Errorf("%s: result %s", name, Encode(out))
		}
		if r.engine.runs != len(r.engine.calls) {
			t.Errorf("%s: the Host called the check %d times, want %d", name, r.engine.runs, len(r.engine.calls))
		}
		r.rebaseRef = out["rebase_ref"].(string)
		stored := r.read(Object{"op": "record", "kind": rebaseKind, "ref": r.rebaseRef})
		record := stored["rebase"].(Object)
		for _, field := range []string{"format", "date", "candidate", "upstream", "items"} {
			if !equal(record[field], want[field]) {
				t.Errorf("%s: record %s\n%s\nwant\n%s", name, field, Encode(record[field]), Encode(want[field]))
			}
		}
		if !equal(record["from"], Object{"snapshot_ref": r.from, "candidate": at(want, "from", "candidate")}) ||
			!equal(record["decisions"], Array{r.decision}) || (record["check"] == nil) != (want["check"] == nil) {
			t.Errorf("%s: record %s", name, Encode(record))
		}
		if check, has := record["check"].(Object); has && (check["function"] != checkName || check["engine_build"] != engineBuild) {
			t.Errorf("%s: check %s", name, Encode(check))
		}
		// The proposal read has the rebased text and lists the clean items
		// and the conflicting items apart.
		proposal := r.read(Object{"op": "proposal", "snapshot_ref": out["snapshot_ref"]})
		if at(proposal, "bundle", "content") != manifestText(doc, expect["manifest"]) || at(proposal, "proposal", "state") != "awaiting_qualification" ||
			at(proposal, "snapshot", "rebased_from") != r.from {
			t.Errorf("%s: proposal %s", name, Encode(proposal))
		}
		view := proposal["rebase"].(Object)
		clean, conflicts := Array{}, Array{}
		for _, x := range want["items"].(Array) {
			if item(x, "result") == "clean" {
				clean = append(clean, Object{"item_id": item(x, "item_id"), "decisions": Array{r.decision}})
			} else {
				conflicts = append(conflicts, Object{"item_id": item(x, "item_id"), "reason": item(x, "reason")})
			}
		}
		if !equal(view, Object{"rebase_ref": r.rebaseRef, "from_snapshot_ref": r.from, "upstream": want["upstream"], "clean": clean, "conflicts": conflicts}) {
			t.Errorf("%s: rebase view %s", name, Encode(view))
		}
		// The rebase gives no verdict to the new candidate.
		approval := r.read(Object{"op": "approval", "function": notesSubject, "candidate": want["candidate"]})
		if approval["approved"] != false || approval["state"] != verdictUnknown {
			t.Errorf("%s: approval of the rebased candidate %s", name, Encode(approval))
		}
		runs[name] = r
	}
	for _, raw := range doc["replays"].(Array) {
		p := raw.(Object)
		name := text(p["name"])
		r := runs[text(p["of"])]
		if r == nil {
			t.Errorf("%s: no stored record of %s", name, p["of"])
			continue
		}
		record := r.read(Object{"op": "record", "kind": rebaseKind, "ref": r.rebaseRef})["rebase"].(Object)
		check, _ := record["check"].(Object)
		held, _ := p["store_check"].(Object)
		if (check == nil) != (held == nil) || (held != nil && !equal(held, pick(defaults["check"].(Object), "snapshot_ref", "bundle_ref"))) {
			// This Host test has no store without the check snapshot.
			// TestRebaseVectors runs these replays on the rule function.
			continue
		}
		calls, _ := p["calls"].(Object)
		r.engine.calls, r.engine.runs, r.engine.build = nil, 0, engineBuild
		if p["build"] != at(defaults, "check", "engine_build") {
			r.engine.build = "sha256:" + strings.Repeat("f", 64)
		}
		for _, x := range r.layer["items"].(Array) {
			if call, has := calls[text(item(x, "item_id"))].(Object); has {
				r.engine.calls = append(r.engine.calls, call)
			}
		}
		before := must(r.w.store.Read(nil)).Cursor
		got := r.read(Object{"op": "rebase_replay", "rebase_ref": r.rebaseRef})
		delete(got, "cursor")
		delete(got, "rebase_ref")
		if !equal(got, p["expect"]) {
			t.Errorf("%s: replay %s, want %s", name, Encode(got), Encode(p["expect"]))
		}
		if after := must(r.w.store.Read(nil)).Cursor; after != before {
			t.Errorf("%s: a replay changed the root", name)
		}
	}
}

// The upstream check of propose gives the stated result of each admission.
func TestHostRebaseAdmissions(t *testing.T) {
	doc := rebaseVectors(t)
	for _, raw := range doc["admissions"].(Array) {
		c := raw.(Object)
		w := newWorld(t, rebaseRunner{})
		w.functions = Array{menuSubject, notesSubject}
		r := &rebaseRun{t: t, doc: doc, w: w, sources: map[string]string{}, plans: map[string]string{}}
		if head := c["upstream_head"]; head != nil {
			if head != "menu-1" {
				r.mustPropose(manifestText(doc, "menu-1"))
			}
			r.mustPropose(manifestText(doc, head))
		}
		out, err := r.propose(manifestText(doc, c["manifest"]))
		if expect, refused := c["expect"].(Object); refused {
			if err == nil || faultCode(t, err) != expect["error"] {
				t.Errorf("%s: %v, want %s", c["name"], err, expect["error"])
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c["name"], err)
			continue
		}
		snapshot := r.read(Object{"op": "record", "kind": "snapshot", "ref": out["snapshot_ref"]})
		upstream, layered := decoded(t, manifestText(doc, c["manifest"]))["upstream"]
		if _, has := snapshot["upstream"]; has != layered || (layered && !equal(snapshot["upstream"], upstream)) {
			t.Errorf("%s: snapshot %s", c["name"], Encode(snapshot))
		}
	}
}

// A layer on a subject that the Host does not serve is out of scope, at
// propose and at a retry of the propose on a Host without the subject.
func TestRebaseUpstreamScope(t *testing.T) {
	doc := rebaseVectors(t)
	w := newWorld(t, rebaseRunner{})
	w.functions = Array{menuSubject, notesSubject}
	r := &rebaseRun{t: t, doc: doc, w: w, sources: map[string]string{}, plans: map[string]string{}}
	r.mustPropose(manifestText(doc, "menu-1"))
	source, _ := r.subject(notesSubject)
	root := must(w.store.Read(nil)).Cursor
	q := with(wide, Object{"op": "propose", "candidate": Object{"kind": "content", "manifest": manifestText(doc, "notes")}, "source_ref": source,
		"reason": "update", "expected_revision": root, "request_key": "layer-1"})
	w.functions = Array{notesSubject}
	if _, err := w.host("author", "author", w.runner).Handle(q); err == nil || faultCode(t, err) != "out_of_scope" {
		t.Fatalf("propose without the upstream subject: %v", err)
	}
	w.functions = Array{menuSubject, notesSubject}
	if _, err := w.host("author", "author", w.runner).Handle(q); err != nil {
		t.Fatal(err)
	}
	w.functions = Array{notesSubject}
	if _, err := w.host("author", "author", w.runner).Handle(q); err == nil || faultCode(t, err) != "out_of_scope" {
		t.Fatalf("retry without the upstream subject: %v", err)
	}
}

// A rebase never activates content. The dated selection stays on the
// earlier candidate until the rebased candidate has its own report, verdict
// and activation record.
func TestRebaseDoesNotActivate(t *testing.T) {
	doc := rebaseVectors(t)
	var c Object
	for _, raw := range doc["cases"].(Array) {
		if raw.(Object)["name"] == "one-conflict" {
			c = merge(copyObject(doc["defaults"].(Object)), raw.(Object))
		}
	}
	r := newRebaseRun(t, doc, c)
	w := r.w
	w.signer, _ = newTestSigner(t)
	first := w.must("reviewer", "reviewer", "activate", Object{"decision_ref": r.decision, "targets": Array{}})["event_ref"]
	resolve := func() Object {
		return must(w.host("reader", "reader", w.runner).Handle(Object{"op": "resolve", "function": notesSubject, "date": "2026-03-01"})).(Object)
	}
	activations := len(w.activations())
	out := w.must("author", "author", "rebase", Object{"snapshot_ref": r.from, "upstream": manifestRef(doc, "menu-soup"), "reason": "the menu changed"})
	if selected := resolve(); selected["snapshot_ref"] != r.from || len(w.activations()) != activations {
		t.Fatalf("the rebase changed the selection: %s", Encode(selected))
	}
	// The earlier verdict is stale, and it does not activate the new
	// candidate.
	if _, err := w.do("reviewer", "reviewer", w.runner, "activate", Object{"decision_ref": r.decision, "targets": Array{},
		"supersedes": Array{first}}); err == nil {
		t.Fatal("the earlier decision activated after the rebase")
	}
	if approval := r.read(Object{"op": "approval", "function": notesSubject, "candidate": Object{"kind": "content", "ref": manifestRef(doc, "notes")}}); approval["state"] != verdictStale {
		t.Fatalf("approval of the earlier candidate: %s", Encode(approval))
	}
	// A second rebase of the earlier snapshot is refused: its verdict is stale.
	if _, err := w.do("author", "author", w.runner, "rebase", Object{"snapshot_ref": r.from, "upstream": manifestRef(doc, "menu-soup"),
		"reason": "again"}); err == nil || faultCode(t, err) != "stale_verdict" {
		t.Fatalf("second rebase: %v", err)
	}
	snapshot := out["snapshot_ref"].(string)
	decision := w.must("reviewer", "reviewer", "decide", Object{"report_ref": r.qualify(notesSubject, snapshot), "reason": "the soup note is correct"})["decision_ref"]
	w.must("reviewer", "reviewer", "activate", Object{"decision_ref": decision, "targets": Array{}, "supersedes": Array{first}})
	if selected := resolve(); selected["snapshot_ref"] != snapshot || !equal(selected["candidate"], out["candidate"]) {
		t.Fatalf("resolve after the activation: %s", Encode(selected))
	}
}

// A policy cannot approve a conflict check. The head of a check function
// has the requirement human, also if a context entry says policy.
func TestConflictCheckNeedsAHumanVerdict(t *testing.T) {
	w := newWorld(t, rebaseRunner{})
	w.functions = Array{notesSubject, checkName, "approval-policy"}
	w.context = Object{"conflict_checks": Array{Object{"head": notesHead, "function": checkName}}, "policy_functions": Array{"approval-policy"},
		"requirements": Array{Object{"head": Object{"kind": "cel-bundle", "function": checkName, "scope": "demo"}, "requirement": "policy"}}}
	h := w.host("reviewer", "reviewer", w.runner)
	if got := h.requirementOf(Object{"function": checkName, "scope": "demo"}); got != "human" {
		t.Fatalf("requirement of the check head: %s", got)
	}
	if got := h.requirementOf(Object{"function": "approval-policy", "scope": "demo"}); got != "human" {
		t.Fatalf("requirement of the policy head: %s", got)
	}
}

// A real check on CEL gives the stated result of the case one-conflict, and
// the replay of the record gives the same result. The expected values come
// from the vector file, not from a run.
func TestRebaseLifecycleOnCEL(t *testing.T) {
	binary := os.Getenv("LIFECYCLE_CEL_BINARY")
	if binary == "" {
		if os.Getenv("LIFECYCLE_REQUIRE_SCENARIO") != "" {
			t.Fatal("LIFECYCLE_CEL_BINARY is not set")
		}
		t.Skip("LIFECYCLE_CEL_BINARY is not set")
	}
	rt, err := NewCELRuntime(binary, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	build := must(rt.Build())
	doc := rebaseVectors(t)
	var expect Object
	for _, raw := range doc["cases"].(Array) {
		if raw.(Object)["name"] == "one-conflict" {
			expect = raw.(Object)["expect"].(Object)
		}
	}
	now := "2026-03-01T09:00:00Z"
	w := newWorld(t, &CELRunner{Runtime: rt})
	w.now, w.engine = &now, rt
	w.functions = Array{menuSubject, notesSubject, checkName}
	w.context = Object{"conflict_checks": Array{Object{"head": notesHead, "function": checkName}}}
	r := &rebaseRun{t: t, doc: doc, w: w, sources: map[string]string{}, plans: map[string]string{}}

	// A person approves the check. Its expected values are stated here from
	// the check text, not from a run.
	list := func(name string) Object { return Object{"name": name, "type": "list", "items": "string"} }
	check := Object{"function_id": checkName, "profile": "cel-typed/v1", "caller_variables": Array{"changed", "removed"},
		"limits": at(readVector(t, "typed/admission-record.json"), "bundle", "limits"), "fixed": Object{},
		"environment": Object{"name": checkName, "variables": Array{list("changed"), list("removed")}, "output": Object{"type": "string"}},
		"source":      doc["synthetic_check"]}
	cases := Array{
		Object{"case": "no-change", "inputs": Object{"changed": Array{}, "removed": Array{}}, "status": "ok", "value": "clean"},
		Object{"case": "changed", "inputs": Object{"changed": Array{"dish-soup"}, "removed": Array{}}, "status": "ok", "value": "conflict"},
		Object{"case": "removed", "inputs": Object{"changed": Array{}, "removed": Array{"dish-soup"}}, "status": "ok", "value": "conflict"},
	}
	source := w.must("reviewer", "reviewer", "source", with(wide, Object{"function": checkName, "text": "an invented conflict rule",
		"reason": "rebase test", "supersedes": Array{}}))["source_ref"]
	plan := w.must("reviewer", "reviewer", "plan", Object{"source_ref": source, "cases": cases, "origin": "stated in the test", "supersedes": Array{}})["plan_ref"]
	snapshot := w.must("author", "author", "propose", with(wide, Object{"function": checkName, "base_snapshot": "", "source_ref": source,
		"bundle": typedBundle(t, check, build), "reason": "rebase test"}))["snapshot_ref"]
	report := w.must("fixture-runner", "runner", "qualify", Object{"snapshot_ref": snapshot, "plan_ref": plan})
	if at(report, "report", "status") != "passed" {
		t.Fatalf("check report %s", Encode(report))
	}
	decision := w.must("reviewer", "reviewer", "decide", Object{"report_ref": report["report_ref"], "reason": "a person approves the check"})["decision_ref"]
	w.must("reviewer", "reviewer", "activate", Object{"decision_ref": decision, "targets": Array{}})

	// The content candidates go through a fixture runner. The CEL runner
	// refuses content.
	r.mustPropose(manifestText(doc, "menu-1"))
	from := r.mustPropose(manifestText(doc, "notes"))
	_, notesPlan := r.subject(notesSubject)
	qualified, err := w.do("fixture-runner", "runner", rebaseRunner{}, "qualify", Object{"snapshot_ref": from, "plan_ref": notesPlan})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := w.do("reviewer", "reviewer", rebaseRunner{}, "decide", Object{"report_ref": qualified["report_ref"], "reason": "accept"})
	if err != nil {
		t.Fatal(err)
	}
	r.mustPropose(manifestText(doc, "menu-soup"))
	out := w.must("author", "author", "rebase", Object{"snapshot_ref": from, "upstream": manifestRef(doc, "menu-soup"), "reason": "the menu changed"})
	want := expect["record"].(Object)
	if !equal(out["candidate"], want["candidate"]) || !equal(out["clean"], expect["clean"]) || !equal(out["conflicts"], expect["conflicts"]) {
		t.Fatalf("rebase %s", Encode(out))
	}
	record := r.read(Object{"op": "record", "kind": rebaseKind, "ref": out["rebase_ref"]})["rebase"].(Object)
	if !equal(record["items"], want["items"]) || !equal(record["decisions"], Array{accepted["decision_ref"]}) ||
		at(record, "check", "engine_build") != build || at(record, "check", "snapshot_ref") != snapshot {
		t.Fatalf("record %s", Encode(record))
	}
	if replay := r.read(Object{"op": "rebase_replay", "rebase_ref": out["rebase_ref"]}); replay["replay"] != "same" {
		t.Fatalf("rebase_replay %s", Encode(replay))
	}
}

// A layer manifest at the size limit has a rebased text over the limit,
// because the base of the rebased text is a reference. The rebase refuses
// it with the rule of CONTENT.md and writes nothing.
func TestRebaseRefusesATextOverTheLimit(t *testing.T) {
	doc := rebaseVectors(t)
	level := strings.Repeat("x", maxLevelText)
	layer := decoded(t, manifestText(doc, "notes"))
	var items Array
	for i := 0; i < 7; i++ {
		values := Object{}
		for j := 0; j < maxApplicability; j++ {
			values["field-"+string(rune('a'+j))] = Array{level, level, level, level, level, level, level, level}
		}
		items = append(items, Object{"item_id": "note-" + string(rune('a'+i)), "digest": "sha256:" + strings.Repeat("a", 64), "size": Int{Text: "1"},
			"applicability": values})
	}
	layer["items"] = items
	size := func() int { return len(Encode(layer)) - 1 }
	// Add metadata values until the text has the limit.
	metadata := Object{}
	layer["metadata"] = metadata
	for i := 0; size() < maxManifestBytes && i < maxMetadata; i++ {
		name := "m-" + string(rune('a'+i/26)) + string(rune('a'+i%26))
		metadata[name] = ""
		room := maxManifestBytes - size()
		// Keep room for one more entry if this entry cannot fill the text.
		if room > 1024 && room < 1024+16 {
			room = 1024 - 16
		}
		metadata[name] = strings.Repeat("y", max(0, min(room, 1024)))
	}
	if size() != maxManifestBytes {
		t.Fatalf("the test manifest has %d bytes, want %d", size(), maxManifestBytes)
	}
	raw := Encode(layer)
	w := newWorld(t, rebaseRunner{})
	w.functions = Array{menuSubject, notesSubject}
	r := &rebaseRun{t: t, doc: doc, w: w, sources: map[string]string{}, plans: map[string]string{}}
	r.mustPropose(manifestText(doc, "menu-1"))
	from := r.mustPropose(string(raw[:len(raw)-1]))
	w.must("reviewer", "reviewer", "decide", Object{"report_ref": r.qualify(notesSubject, from), "reason": "accept"})
	r.mustPropose(manifestText(doc, "menu-tart"))
	before := must(w.store.Read(nil)).Cursor
	_, err := w.do("author", "author", w.runner, "rebase", Object{"snapshot_ref": from, "upstream": manifestRef(doc, "menu-tart"), "reason": "the menu changed"})
	if fault, ok := err.(*Fault); !ok || fault.Code != "invalid_content" || fault.Message != "rule too_large" {
		t.Fatalf("rebase of a text at the limit: %v", err)
	}
	if after := must(w.store.Read(nil)).Cursor; after != before {
		t.Fatal("a refusal changed the root")
	}
}

// brokenEngine is an engine that is not available.
type brokenEngine struct{}

func (brokenEngine) Build() (string, error) {
	return "", NewFault("implementation_unavailable", "no engine", "runtime")
}

func (brokenEngine) Execute(map[string][]byte, string, []byte, any) (any, error) {
	return nil, NewFault("implementation_unavailable", "no engine", "runtime")
}

// A record without a check has no call. Its replay gives the result without
// an engine. A record with a check needs the engine.
func TestRebaseReplayWithoutACheckNeedsNoEngine(t *testing.T) {
	doc := rebaseVectors(t)
	for name, want := range map[string]string{"no-check": "", "one-conflict": "implementation_unavailable"} {
		var c Object
		for _, raw := range doc["cases"].(Array) {
			if raw.(Object)["name"] == name {
				c = merge(copyObject(doc["defaults"].(Object)), raw.(Object))
			}
		}
		r := newRebaseRun(t, doc, c)
		out := r.w.must("author", "author", "rebase", Object{"snapshot_ref": r.from, "upstream": manifestRef(doc, c["upstream"]), "reason": "the menu changed"})
		r.w.engine = brokenEngine{}
		got, err := r.w.host("reviewer", "reviewer", r.w.runner).Handle(Object{"op": "rebase_replay", "rebase_ref": out["rebase_ref"]})
		if want != "" {
			if err == nil || faultCode(t, err) != want {
				t.Errorf("%s: %v, want %s", name, err, want)
			}
			continue
		}
		if err != nil || got.(Object)["replay"] != "same" {
			t.Errorf("%s: replay %s, %v", name, Encode(got), err)
		}
	}
}

// A rebase and a rebase_replay stop at the time limit of their check calls
// with rebase_timeout (#268). The refusal writes nothing. Then the next
// request, of a different principal, gets its result.
func TestRebaseTimeLimit(t *testing.T) {
	doc := rebaseVectors(t)
	var c Object
	for _, raw := range doc["cases"].(Array) {
		if item(raw, "name") == "all-clean" {
			c = merge(copyObject(doc["defaults"].(Object)), raw.(Object))
		}
	}
	r := newRebaseRun(t, doc, c)
	calls := r.engine.calls
	// Each call takes 100 ms, and the limit is 150 ms. The Host refuses
	// before the third call. A slow test machine can use the time limit
	// before the second call.
	const delay, limit = 100 * time.Millisecond, 150 * time.Millisecond
	limited := func(actor, role string, q Object) (Object, error) {
		h := r.w.host(actor, role, r.w.runner)
		h.SetRebaseTimeout(limit)
		out, err := h.Handle(q)
		if err != nil {
			return nil, err
		}
		return out.(Object), nil
	}
	body := Object{"op": "rebase", "snapshot_ref": r.from, "upstream": manifestRef(doc, c["upstream"]), "reason": "the menu changed"}
	next := func(when string) {
		t.Helper()
		// read stops the test if the Host refuses the request.
		if proposal := r.read(Object{"op": "proposal", "snapshot_ref": r.from}); at(proposal, "snapshot", "candidate", "ref") != manifestRef(doc, c["layer"]) {
			t.Errorf("%s: the next request gives %s", when, Encode(proposal))
		}
	}
	refused := func(when string, err error) {
		t.Helper()
		if err == nil || faultCode(t, err) != "rebase_timeout" || r.engine.runs < 1 || r.engine.runs >= len(calls) {
			t.Fatalf("%s: %v after %d calls, want rebase_timeout after 1 or 2 calls", when, err, r.engine.runs)
		}
	}

	r.engine.delay = delay
	before := must(r.w.store.Read(nil)).Cursor
	q := merge(copyObject(body), Object{"expected_revision": before, "request_key": "limited-rebase"})
	_, err := limited("author", "author", q)
	refused("rebase", err)
	if after := must(r.w.store.Read(nil)).Cursor; after != before {
		t.Fatal("a rebase over the limit changed the root")
	}
	next("after the rebase")

	// The same request without a delay gets its result.
	r.engine.delay, r.engine.runs = 0, 0
	q["request_key"] = "rebase"
	out, err := limited("author", "author", q)
	if err == nil {
		out = out["result"].(Object)
	}
	if err != nil || !equal(out["clean"], c["expect"].(Object)["clean"]) {
		t.Fatalf("rebase in the limit: %v %s", err, Encode(out))
	}

	// The replay calls the check again for each item.
	r.engine.calls, r.engine.runs, r.engine.delay = calls, 0, delay
	before = must(r.w.store.Read(nil)).Cursor
	_, err = limited("reviewer", "reviewer", Object{"op": "rebase_replay", "rebase_ref": out["rebase_ref"]})
	refused("rebase_replay", err)
	if after := must(r.w.store.Read(nil)).Cursor; after != before {
		t.Fatal("a replay changed the root")
	}
	next("after the replay")
	r.engine.runs, r.engine.delay = 0, 0
	if got, err := limited("reviewer", "reviewer", Object{"op": "rebase_replay", "rebase_ref": out["rebase_ref"]}); err != nil || got["replay"] != "same" {
		t.Fatalf("replay in the limit: %v %s", err, Encode(got))
	}
}
