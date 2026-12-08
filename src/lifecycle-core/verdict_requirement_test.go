package lifecycle

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func requirementHead(function, requirement string) Object {
	return Object{"head": Object{"kind": celKind, "function": function, "scope": "demo"}, "requirement": requirement}
}

func requirementReport(w *world, function string, files Object, base any) (snapshot, plan, report string) {
	interval := with(window, Object{"function": function})
	source := w.must("reviewer", "reviewer", "source", with(interval, Object{"text": "sample rule", "reason": "review", "supersedes": Array{}}))["source_ref"]
	plan = w.must("reviewer", "reviewer", "plan", Object{"source_ref": source, "cases": Array{Object{"name": "one"}}, "origin": "independent", "supersedes": Array{}})["plan_ref"].(string)
	snapshot = w.must("author", "author", "propose", with(interval, Object{"base_snapshot": base, "source_ref": source, "bundle": files, "reason": "review"}))["snapshot_ref"].(string)
	report = w.must("fixture-runner", "runner", "qualify", Object{"snapshot_ref": snapshot, "plan_ref": plan})["report_ref"].(string)
	return
}

func requirementDecision(w *world, actor, report, disposition string) Object {
	return w.must(actor, "reviewer", "decide", Object{"report_ref": report, "reason": "sample verdict", "disposition": disposition})
}

func requirementCandidate(w *world, snapshotRef string) Object {
	return candidateRef(get(must(w.store.Read(nil)), snapshotRef, "snapshot"))
}

func checkRequirementApproval(t *testing.T, w *world, function string, candidate Object, approved bool, state string, counts, required Object, verdicts int) {
	t.Helper()
	out := must(w.host("reader", "reader", w.runner).Handle(Object{"op": "approval", "function": function, "candidate": candidate})).(Object)
	if len(out) != 6 || out["cursor"] == nil || out["approved"] != approved || out["state"] != state ||
		!equal(out["counts"], counts) || !equal(out["required"], required) || len(elements(out["verdicts"])) != verdicts {
		t.Errorf("approval = %s, want approved %t, state %s, counts %v, required %v and %d verdicts", Encode(out), approved, state, counts, required, verdicts)
	}
}

func activateRequirementDecision(t *testing.T, w *world, decision any, code string, targets ...any) bool {
	t.Helper()
	root := must(w.store.Read(nil)).Cursor
	result, err := w.do("reviewer", "reviewer", w.runner, "activate", Object{"decision_ref": decision, "targets": append(Array{}, targets...)})
	if code == "" {
		if err != nil || result["event_ref"] == nil {
			t.Errorf("activate = %v, %v, want an event", result, err)
		} else if event := must(Decode(w.stored(result["event_ref"], "event"))).(Object); event["decision_ref"] != decision {
			t.Errorf("activation names %v, want %v", event["decision_ref"], decision)
		}
	} else {
		if fault, ok := err.(*Fault); !ok || fault.Code != code {
			t.Errorf("activate = %v, %v, want %s", result, err, code)
		}
		if must(w.store.Read(nil)).Cursor != root {
			t.Error("activation refusal changed the store root")
		}
	}
	return err == nil
}

func TestNamedActivationRequirement(t *testing.T) {
	for _, c := range []struct {
		name, requirement, actor, code string
	}{
		{"requirement human, named accept of a human actor", "human", "second-person", ""},
		{"requirement human, named accept of an actor with no kind", "human", "unlisted", ""},
		{"requirement human, named accept of a model actor", "human", "model", "human_verdict_required"},
		{"requirement human, named accept of a policy actor", "human", "service", "human_verdict_required"},
		{"requirement human, named accept from policy_decide", "human", "", "human_verdict_required"},
		{"requirement policy, named accept of a human actor", "policy", "second-person", ""},
		{"requirement policy, named accept of an actor with no kind", "policy", "unlisted", ""},
		{"requirement `policy`, named accept of a `model` actor", "policy", "model", "human_verdict_required"},
		{"requirement policy, named accept of a policy actor", "policy", "service", ""},
		{"requirement policy, named accept from policy_decide", "policy", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Install a policy so the same setup can produce both kinds of
			// policy accept. Change the requirement after policy_decide if needed.
			w, report := newPolicyWorld(t, &policyEngine{build: engineBuild, output: "accept"}, "policy")
			w.context["actor_kinds"] = Object{"person": "human", "second-person": "human", "model": "model", "service": "policy"}
			person := requirementDecision(w, "person", report, "accept")["decision_ref"]
			var named any
			if c.actor == "" {
				named = w.must("service", "reviewer", "policy_decide", Object{"report_ref": report})["decision_ref"]
				if named == nil {
					t.Fatal("policy_decide did not record an accept")
				}
			} else {
				named = requirementDecision(w, c.actor, report, "accept")["decision_ref"]
			}
			w.context["requirements"] = Array{requirementHead("record.visible", c.requirement)}
			if activated := activateRequirementDecision(t, w, named, c.code); c.code != "" && !activated {
				activateRequirementDecision(t, w, person, "")
			}
		})
	}
}

func TestNamedActivationVerdictOrder(t *testing.T) {
	for _, c := range []struct {
		name string
		code string
	}{
		{"reject with a missing count", "proposal_rejected"},
		{"missing count", "verdicts_required"},
		{"counts met", "human_verdict_required"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, rebaseRunner{})
			w.context = Object{"actor_kinds": Object{"person": "human", "model": "model"}, "verdict_policy": Object{"human": 1, "model": 1}}
			_, _, report := requirementReport(w, "record.visible", bundle("pass"), "")
			model := requirementDecision(w, "model", report, "accept")["decision_ref"]
			switch c.code {
			case "proposal_rejected":
				requirementDecision(w, "person", report, "reject")
				activateRequirementDecision(t, w, model, c.code)
			case "verdicts_required":
				activateRequirementDecision(t, w, model, c.code)
				person := requirementDecision(w, "person", report, "accept")["decision_ref"]
				activateRequirementDecision(t, w, person, "")
			default:
				person := requirementDecision(w, "person", report, "accept")["decision_ref"]
				if !activateRequirementDecision(t, w, model, c.code) {
					activateRequirementDecision(t, w, person, "")
				}
			}
		})
	}
}

func TestNamedActivationWithoutActorKinds(t *testing.T) {
	for _, named := range []string{"first", "second"} {
		t.Run(named, func(t *testing.T) {
			w := newWorld(t, rebaseRunner{})
			_, _, report := requirementReport(w, "record.visible", bundle("pass"), "")
			decisions := Object{
				"first":  requirementDecision(w, "first", report, "accept")["decision_ref"],
				"second": requirementDecision(w, "second", report, "accept")["decision_ref"],
			}
			activateRequirementDecision(t, w, decisions[named], "")
		})
	}
}

func TestNamedActivationKeepsEarlierModelEvent(t *testing.T) {
	const fixtureEnv = "ENTELOS_TEST_EARLIER_MODEL_EVENT_DIR"
	const function = "record.visible"
	now := "2026-11-20T09:00:00Z"
	w := newWorld(t, rebaseRunner{})
	w.now = &now
	if dir := os.Getenv(fixtureEnv); dir != "" {
		// The model actor used a Host with no actor_kinds. Its decision
		// has no stored kind, so the Host can record this earlier event.
		w.store = must(OpenGitStore(filepath.Join(dir, "state.git")))
		_, _, report := requirementReport(w, function, bundle("pass"), "")
		decision := requirementDecision(w, "model", report, "accept")["decision_ref"]
		request := Object{"op": "activate", "expected_revision": must(w.store.Read(nil)).Cursor,
			"request_key": "earlier-model-activation", "decision_ref": decision, "targets": Array{}}
		response := must(w.host("reviewer", "reviewer", w.runner).Handle(request)).(Object)
		if err := os.WriteFile(filepath.Join(dir, "activation.json"), Encode(Object{"request": request, "result": response["result"]}), 0600); err != nil {
			t.Fatal(err)
		}
		return
	}

	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestNamedActivationKeepsEarlierModelEvent$")
	cmd.Env = append(os.Environ(), fixtureEnv+"="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("write earlier event: %v\n%s", err, out)
	}
	fixture := must(Decode(must(os.ReadFile(filepath.Join(dir, "activation.json"))))).(Object)
	request := fixture["request"].(Object)
	w.store = must(OpenGitStore(filepath.Join(dir, "state.git")))
	w.context = Object{"actor_kinds": Object{"model": "model"}}
	root := must(w.store.Read(nil)).Cursor
	resolved := must(w.host("reader", "reader", w.runner).Handle(Object{"op": "resolve", "function": function, "date": now[:10]})).(Object)
	if resolved["event_ref"] == nil || resolved["event_ref"] != at(fixture, "result", "event_ref") || resolved["decision_ref"] != request["decision_ref"] {
		t.Fatalf("resolve = %s, want the earlier activation", Encode(resolved))
	}
	retry := must(w.host("reviewer", "reviewer", w.runner).Handle(request)).(Object)
	if retry["reused"] != true || !equal(retry["result"], fixture["result"]) {
		t.Fatalf("retry = %s, want the stored result %s", Encode(retry), Encode(fixture["result"]))
	}
	if must(w.store.Read(nil)).Cursor != root {
		t.Error("retry changed the store root")
	}
}

func TestStoredDecideRequirements(t *testing.T) {
	zero := Object{"human": 0, "model": 0, "policy": 0}
	human := Object{"human": 1, "model": 0, "policy": 0}
	model := Object{"human": 0, "model": 1, "policy": 0}
	policy := Object{"human": 0, "model": 0, "policy": 1}
	for _, c := range []struct {
		name, requirement, actor, kind, code string
		counts, required                     Object
		approved                             bool
	}{
		{"human-on-human", "human", "person", "human", "", human, zero, true},
		{"human-on-policy", "policy", "person", "human", "", human, zero, true},
		{"no-kind-on-human", "human", "unlisted", "", "", zero, zero, true},
		{"no-kind-on-policy", "policy", "unlisted", "", "", zero, zero, true},
		{"model-on-human", "human", "model", "model", "human_verdict_required", model, zero, false},
		{"model-on-policy", "policy", "model", "model", "human_verdict_required", model, zero, false},
		{"policy-on-human", "human", "service", "policy", "human_verdict_required", policy, zero, false},
		{"policy-on-policy", "policy", "service", "policy", "", policy, zero, true},
		{"no-kinds-in-context", "human", "unlisted", "", "", zero, zero, true},
		{"no-kind-with-human-count", "human", "unlisted", "", "verdicts_required", zero, human, false},
		{"human-with-human-count", "human", "person", "human", "", human, human, true},
		{"model-count-without-satisfying-accept", "human", "model", "model", "human_verdict_required", model, model, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, rebaseRunner{})
			w.context = Object{"requirements": Array{requirementHead("record.visible", c.requirement)}}
			if c.name != "no-kinds-in-context" {
				w.context["actor_kinds"] = Object{"person": "human", "model": "model", "service": "policy"}
			}
			if !equal(c.required, zero) {
				w.context["verdict_policy"] = c.required
			}
			snapshot, _, report := requirementReport(w, "record.visible", bundle("pass"), "")
			decision := requirementDecision(w, c.actor, report, "accept")
			record := decision["decision"].(Object)
			if kind, present := record["kind"]; (c.kind == "" && present) || (c.kind != "" && kind != c.kind) {
				t.Fatalf("stored kind = %v, want %q", kind, c.kind)
			}
			candidate := requirementCandidate(w, snapshot)
			checkRequirementApproval(t, w, "record.visible", candidate, c.approved, "current", c.counts, c.required, 1)
			activateRequirementDecision(t, w, decision["decision_ref"], c.code)
		})
	}
}

func TestStoredRequirementForRuleChanges(t *testing.T) {
	for _, c := range []struct {
		name, function, actor, kind string
		counts                      Object
	}{
		{"policy-change-model", "approval-policy", "model", "model", Object{"human": 0, "model": 1, "policy": 0}},
		{"policy-change-policy", "approval-policy", "service", "policy", Object{"human": 0, "model": 0, "policy": 1}},
		{"conflict-check-change-model", checkName, "model", "model", Object{"human": 0, "model": 1, "policy": 0}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, rebaseRunner{})
			w.engine = &policyEngine{build: engineBuild, output: "accept"}
			w.functions = Array{"approval-policy", checkName, notesSubject}
			w.context = Object{
				"policy_functions": Array{"approval-policy"},
				"conflict_checks":  Array{Object{"head": notesHead, "function": checkName}},
				"requirements":     Array{requirementHead(c.function, "policy")},
				"actor_kinds":      Object{c.actor: c.kind, "person": "human"},
			}
			manifest := Object{"function_id": c.function, "profile": policyProfile,
				"caller_variables": Array{}, "environment_ref": "env", "limits": Object{}}
			fileSet := func(source string) Object {
				manifest["source_ref"] = ContentRef(Envelope(Mimes["source"], []byte(source)))
				return with(policyBundle, Object{"manifest": string(Encode(manifest)), "source": source})
			}
			before, after := `"refuse"`, `"accept"`
			if c.function == checkName {
				before, after = `"conflict"`, `"clean"`
			}
			files := fileSet(before)
			base, _, firstReport := requirementReport(w, c.function, files, "")
			firstAccept := requirementDecision(w, "person", firstReport, "accept")
			event := w.must("reviewer", "reviewer", "activate", Object{"decision_ref": firstAccept["decision_ref"], "targets": Array{}})["event_ref"]
			snapshot, _, report := requirementReport(w, c.function, fileSet(after), base)
			candidate := requirementCandidate(w, snapshot)
			first := requirementDecision(w, c.actor, report, "accept")
			zero := Object{"human": 0, "model": 0, "policy": 0}
			checkRequirementApproval(t, w, c.function, candidate, false, "current", c.counts, zero, 1)
			if activateRequirementDecision(t, w, first["decision_ref"], "human_verdict_required", event) {
				return
			}
			person := requirementDecision(w, "person", report, "accept")
			required := zero
			if c.kind == "model" {
				required = Object{"human": 1, "model": 1, "policy": 0}
				w.context["verdict_policy"] = required
			}
			checkRequirementApproval(t, w, c.function, candidate, true, "current", with(c.counts, Object{"human": 1}), required, 2)
			if !activateRequirementDecision(t, w, first["decision_ref"], "human_verdict_required", event) {
				activateRequirementDecision(t, w, person["decision_ref"], "", event)
			}
		})
	}
}

func TestStoredRequirementForPolicyService(t *testing.T) {
	w, report := newPolicyWorld(t, &policyEngine{build: engineBuild, output: "accept"}, "policy")
	w.functions = append(w.functions, "record.ready")
	w.context["requirements"] = append(w.context["requirements"].(Array), requirementHead("record.ready", "human"))
	w.context["actor_kinds"] = Object{"service": "policy", "person": "human"}
	policyDecision := w.must("service", "reviewer", "policy_decide", Object{"report_ref": report})
	if at(policyDecision, "verdict", "outcome") != "accept" {
		t.Fatalf("policy_decide = %s", Encode(policyDecision))
	}
	zero := Object{"human": 0, "model": 0, "policy": 0}
	policyCount := Object{"human": 0, "model": 0, "policy": 1}
	candidate := Object{"kind": celKind, "ref": bundleRefOf("pass")}
	checkRequirementApproval(t, w, "record.visible", candidate, true, "current", policyCount, zero, 1)
	activateRequirementDecision(t, w, policyDecision["decision_ref"], "")

	files := with(bundle("ready"), Object{"manifest": string(Encode(Object{"function_id": "record.ready", "profile": "p",
		"caller_variables": Array{}, "environment_ref": "env", "limits": Object{}}))})
	w.runner.(*fixtureRunner).verdicts[ContentRef(Envelope(Mimes["manifest"], []byte(text(files["manifest"]))))] = "passed"
	snapshot, _, readyReport := requirementReport(w, "record.ready", files, "")
	route := w.must("service", "reviewer", "policy_decide", Object{"report_ref": readyReport})
	if at(route, "verdict", "reason") != "human_required" || route["decision_ref"] != nil {
		t.Fatalf("policy_decide = %s, want human_required and no decision", Encode(route))
	}
	own := requirementDecision(w, "service", readyReport, "accept")
	ready := requirementCandidate(w, snapshot)
	checkRequirementApproval(t, w, "record.ready", ready, false, "current", policyCount, zero, 1)
	if activateRequirementDecision(t, w, own["decision_ref"], "human_verdict_required") {
		return
	}
	person := requirementDecision(w, "person", readyReport, "accept")
	checkRequirementApproval(t, w, "record.ready", ready, true, "current", Object{"human": 1, "model": 0, "policy": 1}, zero, 2)
	if !activateRequirementDecision(t, w, own["decision_ref"], "human_verdict_required") {
		activateRequirementDecision(t, w, person["decision_ref"], "")
	}
}

func TestStoredRequirementForPolicyDecisionOnHumanHead(t *testing.T) {
	w, report := newPolicyWorld(t, &policyEngine{build: engineBuild, output: "accept"}, "policy")
	decision := w.must("reviewer", "reviewer", "policy_decide", Object{"report_ref": report})
	w.context["requirements"] = Array{requirementHead("record.visible", "human")}
	w.context["actor_kinds"] = Object{"person": "human"}
	candidate := Object{"kind": celKind, "ref": bundleRefOf("pass")}
	zero := Object{"human": 0, "model": 0, "policy": 0}
	checkRequirementApproval(t, w, "record.visible", candidate, false, "unknown", zero, zero, 0)
	w.context["verdict_policy"] = Object{"human": 1}
	activateRequirementDecision(t, w, decision["decision_ref"], "human_verdict_required")
	delete(w.context, "verdict_policy")
	person := requirementDecision(w, "person", report, "accept")
	checkRequirementApproval(t, w, "record.visible", candidate, true, "current", Object{"human": 1, "model": 0, "policy": 0}, zero, 1)
	activateRequirementDecision(t, w, person["decision_ref"], "")
}

func TestStoredRequirementAfterAnotherVerdict(t *testing.T) {
	for _, reject := range []bool{false, true} {
		name := "person-after-model"
		if reject {
			name = "model-reject-after-person"
		}
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, rebaseRunner{})
			w.context = Object{"actor_kinds": Object{"person": "human", "model": "model"}}
			snapshot, _, report := requirementReport(w, "record.visible", bundle("pass"), "")
			candidate := requirementCandidate(w, snapshot)
			zero := Object{"human": 0, "model": 0, "policy": 0}
			if reject {
				person := requirementDecision(w, "person", report, "accept")
				checkRequirementApproval(t, w, "record.visible", candidate, true, "current", Object{"human": 1, "model": 0, "policy": 0}, zero, 1)
				requirementDecision(w, "model", report, "reject")
				checkRequirementApproval(t, w, "record.visible", candidate, false, "rejected", zero, zero, 2)
				activateRequirementDecision(t, w, person["decision_ref"], "proposal_rejected")
				return
			}
			model := requirementDecision(w, "model", report, "accept")
			w.context["actor_kinds"] = Object{"model": "human", "person": "human"}
			checkRequirementApproval(t, w, "record.visible", candidate, false, "current", Object{"human": 0, "model": 1, "policy": 0}, zero, 1)
			if activateRequirementDecision(t, w, model["decision_ref"], "human_verdict_required") {
				return
			}
			person := requirementDecision(w, "person", report, "accept")
			checkRequirementApproval(t, w, "record.visible", candidate, true, "current", Object{"human": 1, "model": 1, "policy": 0}, zero, 2)
			if !activateRequirementDecision(t, w, model["decision_ref"], "human_verdict_required") {
				activateRequirementDecision(t, w, person["decision_ref"], "")
			}
		})
	}
}

func TestStoredRequirementAfterPlanReplacement(t *testing.T) {
	const function = "record.visible"
	for _, test := range []struct {
		name  string
		kinds Object
		code  string
	}{
		{"with-actor-kinds", Object{"first": "human", "second": "human", "other": "model"}, "human_verdict_required"},
		{"without-actor-kinds", nil, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := newWorld(t, rebaseRunner{})
			w.context = Object{"requirements": Array{requirementHead(function, "human")}}
			if test.kinds != nil {
				w.context["actor_kinds"] = test.kinds
			}
			snapshot, plan, report := requirementReport(w, function, bundle("pass"), "")
			candidate := requirementCandidate(w, snapshot)
			first := requirementDecision(w, "first", report, "accept")["decision_ref"]
			zero := countKinds(nil)
			counts := with(zero, Object{})
			if test.kinds != nil {
				counts["human"] = 1
			}
			checkRequirementApproval(t, w, function, candidate, true, "current", counts, zero, 1)
			active := w.must("reviewer", "reviewer", "activate", Object{"decision_ref": first, "targets": Array{}})["event_ref"]

			source := get(must(w.store.Read(nil)), plan, "plan")["source_ref"]
			replacement := w.must("reviewer", "reviewer", "plan", Object{"source_ref": source, "cases": Array{Object{"name": "two"}},
				"origin": "independent", "supersedes": Array{plan}})["plan_ref"]
			checkRequirementApproval(t, w, function, candidate, true, "current", zero, zero, 1)
			activateRequirementDecision(t, w, first, "stale_qualification", active)

			fresh := w.must("fixture-runner", "runner", "qualify", Object{"snapshot_ref": snapshot, "plan_ref": replacement})["report_ref"].(string)
			checkRequirementApproval(t, w, function, candidate, true, "current", zero, zero, 1)
			activateRequirementDecision(t, w, first, "stale_qualification", active)

			other := requirementDecision(w, "other", fresh, "accept")["decision_ref"]
			counts = with(zero, Object{})
			if test.kinds != nil {
				counts["model"] = 1
			}
			checkRequirementApproval(t, w, function, candidate, true, "current", counts, zero, 2)
			activated := activateRequirementDecision(t, w, other, test.code, active)
			if test.code == "" || activated {
				return
			}
			second := requirementDecision(w, "second", fresh, "accept")
			checkRequirementApproval(t, w, function, candidate, true, "current", with(counts, Object{"human": 1}), zero, 3)
			if !activateRequirementDecision(t, w, other, "human_verdict_required", active) {
				activateRequirementDecision(t, w, second["decision_ref"], "", active)
			}
		})
	}
}

func TestStoredRequirementForRebase(t *testing.T) {
	doc := rebaseVectors(t)
	r := newRebaseRun(t, doc, with(doc["defaults"].(Object), Object{"approval": "lacking",
		"head": "menu-tart", "check": nil, "configured": false}))
	w := r.w
	w.context["actor_kinds"] = Object{"model": "model", "person": "human"}
	report := r.qualify(notesSubject, r.from)
	decision := requirementDecision(w, "model", report, "accept")
	candidate := requirementCandidate(w, r.from)
	zero := Object{"human": 0, "model": 0, "policy": 0}
	checkRequirementApproval(t, w, notesSubject, candidate, false, "current", Object{"human": 0, "model": 1, "policy": 0}, zero, 1)
	activateRequirementDecision(t, w, decision["decision_ref"], "human_verdict_required")
	body := Object{"snapshot_ref": r.from, "upstream": manifestRef(doc, "menu-tart"), "reason": "upstream changed"}
	root := must(w.store.Read(nil)).Cursor
	_, err := w.do("author", "author", w.runner, "rebase", body)
	if fault, ok := err.(*Fault); !ok || fault.Code != "verdicts_required" {
		t.Fatalf("rebase = %v, want verdicts_required", err)
	}
	if must(w.store.Read(nil)).Cursor != root {
		t.Error("rebase refusal changed the store root")
	}
	person := requirementDecision(w, "person", report, "accept")
	checkRequirementApproval(t, w, notesSubject, candidate, true, "current", Object{"human": 1, "model": 1, "policy": 0}, zero, 2)
	activateRequirementDecision(t, w, person["decision_ref"], "")
	result := w.must("author", "author", "rebase", body)
	if want := (Object{"kind": contentKind, "ref": manifestRef(doc, "notes-on-tart")}); !equal(result["candidate"], want) ||
		!equal(result["clean"], Array{}) || !equal(result["conflicts"], Array{"note-allergens", "note-bread", "note-soup"}) {
		t.Fatalf("rebase = %s, want notes-on-tart with three conflicts", Encode(result))
	}
}

func TestStoredRequirementAfterBuildChange(t *testing.T) {
	const function = "record.visible"
	w := newWorld(t, rebaseRunner{})
	w.context = Object{"actor_kinds": Object{"person": "human", "model": "model", "service": "policy"}}
	snapshot, plan, report := requirementReport(w, function, bundle("pass"), "")
	person := requirementDecision(w, "person", report, "accept")
	event := w.must("reviewer", "reviewer", "activate", Object{"decision_ref": person["decision_ref"], "targets": Array{}})["event_ref"]
	if event == nil {
		t.Fatal("activate before build change did not return an event")
	}
	candidate := requirementCandidate(w, snapshot)
	zero := countKinds(nil)
	checkRequirementApproval(t, w, function, candidate, true, "current", with(zero, Object{"human": 1}), zero, 1)

	upgraded := w.host("reader", "reader", w.runner)
	upgraded.BuildRef = ContentRef([]byte("new lifecycle build"))
	read := Object{"op": "approval", "function": function, "candidate": candidate}
	result := must(upgraded.Handle(read)).(Object)
	if result["approved"] != true || result["state"] != "current" || !equal(result["counts"], zero) {
		t.Fatalf("approval after build change = %s, want approved and current with no counted verdicts", Encode(result))
	}
	root := must(w.store.Read(nil)).Cursor
	_, err := upgraded.As("reviewer", []string{"reviewer"}).Handle(Object{"op": "activate", "expected_revision": root,
		"request_key": "activation-after-build-change", "decision_ref": person["decision_ref"], "targets": Array{event}})
	if code := faultCode(t, err); code != "implementation_unavailable" {
		t.Fatalf("activate after build change = %s, want implementation_unavailable", code)
	}
	if must(w.store.Read(nil)).Cursor != root {
		t.Fatal("activation refusal changed the store root")
	}

	withModelCount := upgraded.As("reader", []string{"reader"})
	withModelCount.Context["verdict_policy"] = Object{"model": 1}
	if result := must(withModelCount.Handle(read)).(Object); result["approved"] != false || !equal(result["counts"], zero) {
		t.Fatalf("approval before the model accepts = %s, want unapproved with no counted verdicts", Encode(result))
	}
	fresh := must(upgraded.HandleAs("fixture-runner", []string{"runner"}, Object{"op": "qualify",
		"expected_revision": root, "request_key": "qualify-after-build-change", "snapshot_ref": snapshot, "plan_ref": plan}))
	root = must(w.store.Read(nil)).Cursor
	must(upgraded.HandleAs("model", []string{"reviewer"}, Object{"op": "decide",
		"expected_revision": root, "request_key": "accept-after-build-change", "report_ref": at(fresh, "result", "report_ref"),
		"reason": "sample verdict"}))
	modelCount := Object{"human": 0, "model": 1, "policy": 0}
	for _, host := range []*Host{upgraded, withModelCount} {
		if result := must(host.Handle(read)).(Object); result["approved"] != true || result["state"] != "current" || !equal(result["counts"], modelCount) {
			t.Errorf("approval after the model accepts = %s, want approved and current with one counted model verdict", Encode(result))
		}
	}
}

func TestRebaseAfterPlanReplacementAndModelAccept(t *testing.T) {
	doc := rebaseVectors(t)
	r := newRebaseRun(t, doc, with(doc["defaults"].(Object), Object{"approval": "lacking",
		"head": "menu-tart", "check": nil, "configured": false}))
	w := r.w
	w.context["actor_kinds"] = Object{"person": "human", "model": "model"}
	report := r.qualify(notesSubject, r.from)
	person := requirementDecision(w, "person", report, "accept")
	event := w.must("reviewer", "reviewer", "activate", Object{"decision_ref": person["decision_ref"], "targets": Array{}})["event_ref"]

	source, plan := r.subject(notesSubject)
	r.plans[notesSubject] = w.must("reviewer", "reviewer", "plan", Object{"source_ref": source, "cases": Array{Object{"name": "two"}},
		"origin": "independent", "supersedes": Array{plan}})["plan_ref"].(string)
	fresh := r.qualify(notesSubject, r.from)
	candidate := requirementCandidate(w, r.from)
	zero := Object{"human": 0, "model": 0, "policy": 0}
	checkRequirementApproval(t, w, notesSubject, candidate, true, "current", zero, zero, 1)

	model := requirementDecision(w, "model", fresh, "accept")
	checkRequirementApproval(t, w, notesSubject, candidate, true, "current", Object{"human": 0, "model": 1, "policy": 0}, zero, 2)
	activateRequirementDecision(t, w, model["decision_ref"], "human_verdict_required", event)

	result := w.must("author", "author", "rebase", Object{"snapshot_ref": r.from, "upstream": manifestRef(doc, "menu-tart"), "reason": "upstream changed"})
	if want := (Object{"kind": contentKind, "ref": manifestRef(doc, "notes-on-tart")}); !equal(result["candidate"], want) {
		t.Fatalf("rebase = %s, want notes-on-tart", Encode(result))
	}
}

func TestStoredNonHumanRequirementsAfterBuildChange(t *testing.T) {
	const function = "record.visible"
	for _, test := range []struct {
		kind, requirement string
		approved          bool
	}{
		{"model", "human", false},
		{"model", "policy", false},
		{"policy", "human", false},
		{"policy", "policy", true},
	} {
		t.Run(test.kind+"-on-"+test.requirement, func(t *testing.T) {
			w := newWorld(t, rebaseRunner{})
			w.context = Object{
				"actor_kinds":  Object{"service": test.kind},
				"requirements": Array{requirementHead(function, test.requirement)},
			}
			snapshot, _, report := requirementReport(w, function, bundle("pass"), "")
			requirementDecision(w, "service", report, "accept")
			candidate := requirementCandidate(w, snapshot)
			upgraded := w.host("reader", "reader", w.runner)
			upgraded.BuildRef = ContentRef([]byte("new lifecycle build"))
			result := must(upgraded.Handle(Object{"op": "approval", "function": function, "candidate": candidate})).(Object)
			zero := Object{"human": 0, "model": 0, "policy": 0}
			if result["approved"] != test.approved || result["state"] != "current" ||
				!equal(result["counts"], zero) || len(elements(result["verdicts"])) != 1 {
				t.Fatalf("approval after build change = %s, want approved %t, state current, no counted verdicts and one verdict", Encode(result), test.approved)
			}
		})
	}
}

func TestStoredRequirementEarlierStore(t *testing.T) {
	const function = "record.visible"
	w := newWorld(t, rebaseRunner{})
	w.store = must(OpenGitStore(filepath.Join(t.TempDir(), "earlier.git")))
	now := "2026-11-20T09:00:00Z"
	w.now = &now
	w.context = Object{
		"requirements": Array{requirementHead(function, "policy")},
		"actor_kinds":  Object{"service": "policy", "person": "human"},
	}
	active, _, activeReport := requirementReport(w, function, bundle("active"), "")
	activeDecision := requirementDecision(w, "service", activeReport, "accept")["decision_ref"]
	request := Object{"op": "activate", "expected_revision": must(w.store.Read(nil)).Cursor,
		"request_key": "earlier-activation", "decision_ref": activeDecision, "targets": Array{}}
	response := must(w.host("reviewer", "reviewer", w.runner).Handle(request)).(Object)
	event := at(response, "result", "event_ref")
	open, _, openReport := requirementReport(w, function, bundle("open"), active)
	openDecision := requirementDecision(w, "service", openReport, "accept")["decision_ref"]

	resolve := Object{"op": "resolve", "function": function, "date": "2026-11-20"}
	readResolve := func() Object {
		return must(w.host("reader", "reader", w.runner).Handle(resolve)).(Object)
	}
	before := readResolve()
	if before["event_ref"] != event || before["decision_ref"] != activeDecision {
		t.Fatalf("resolve before requirement change = %s, want the service activation", Encode(before))
	}
	activeBytes := w.stored(activeDecision, "decision")
	openBytes := w.stored(openDecision, "decision")
	zero := countKinds(nil)
	policyCount := with(zero, Object{"policy": 1})
	candidate := requirementCandidate(w, open)
	checkRequirementApproval(t, w, function, candidate, true, "current", policyCount, zero, 1)

	w.context["requirements"] = Array{requirementHead(function, "human")}
	retry := must(w.host("reviewer", "reviewer", w.runner).Handle(request)).(Object)
	if retry["reused"] != true || !equal(retry["result"], response["result"]) {
		t.Fatalf("earlier activation retry = %s, want the stored result %s", Encode(retry), Encode(response["result"]))
	}
	checkRequirementApproval(t, w, function, candidate, false, "current", policyCount, zero, 1)
	if activateRequirementDecision(t, w, openDecision, "human_verdict_required", event) {
		t.FailNow()
	}
	if got := readResolve(); !equal(got, before) {
		t.Fatalf("resolve after requirement change = %s, want %s", Encode(got), Encode(before))
	}

	person := requirementDecision(w, "person", openReport, "accept")["decision_ref"]
	checkRequirementApproval(t, w, function, candidate, true, "current", with(policyCount, Object{"human": 1}), zero, 2)
	resolved := w.must("reviewer", "reviewer", "activate", Object{"decision_ref": person, "targets": Array{event}})["event_ref"]
	if got := readResolve(); got["event_ref"] != resolved || got["decision_ref"] != person {
		t.Fatalf("resolve after person accepts = %s, want the human activation", Encode(got))
	}
	if !bytes.Equal(w.stored(activeDecision, "decision"), activeBytes) || !bytes.Equal(w.stored(openDecision, "decision"), openBytes) {
		t.Fatal("the Host changed an earlier decision record")
	}
}
