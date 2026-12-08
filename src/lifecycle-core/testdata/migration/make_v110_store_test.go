package lifecycle

// Run this test in the v1.1.0 source tree. See README.md.

import (
	"encoding/base64"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestMakeV110Store(t *testing.T) {
	out := os.Getenv("V110_FIXTURE_OUT")
	if out == "" {
		t.Fatal("V110_FIXTURE_OUT is required")
	}
	store := must(OpenGitStore(t.TempDir() + "/state.git"))
	now := "2026-11-20T09:00:00Z"
	engine := &policyEngine{build: engineBuild, output: "accept"}
	policyRef := ContentRef(Envelope(Mimes["manifest"], []byte(policyManifest)))
	runner := &fixtureRunner{name: "fixture-a", verdicts: map[string]string{bundleRefOf("pass"): "passed", policyRef: "passed"}}
	w := &world{t: t, store: store, runner: runner, now: &now, engine: engine, functions: Array{"record.visible", "approval-policy"},
		context: Object{"policy_functions": Array{"approval-policy"}, "requirements": Array{Object{"head": recordHead, "requirement": "policy"}}}}
	policyWindow := with(window, Object{"function": "approval-policy"})
	source := w.must("reviewer", "reviewer", "source", with(policyWindow, Object{"text": "sample policy", "reason": "first", "supersedes": Array{}}))["source_ref"]
	plan := w.must("reviewer", "reviewer", "plan", Object{"source_ref": source, "cases": Array{Object{"name": "one"}}, "origin": "independent", "supersedes": Array{}})["plan_ref"]
	policy := w.must("author", "author", "propose", with(policyWindow, Object{"base_snapshot": "", "source_ref": source, "bundle": policyBundle, "reason": "first"}))["snapshot_ref"]
	policyReport := w.must("fixture-runner", "runner", "qualify", Object{"snapshot_ref": policy, "plan_ref": plan})["report_ref"]
	approval := w.must("reviewer", "reviewer", "decide", Object{"report_ref": policyReport, "reason": "sample verdict"})["decision_ref"]
	w.must("reviewer", "reviewer", "activate", Object{"decision_ref": approval, "targets": Array{}})
	item, itemPlan, _ := w.candidate("pass")
	itemReport := w.must("fixture-runner", "runner", "qualify", Object{"snapshot_ref": item, "plan_ref": itemPlan})["report_ref"]
	verdict := w.must("reviewer", "reviewer", "policy_decide", Object{"report_ref": itemReport})
	if at(verdict, "verdict", "outcome") != "accept" || verdict["decision_ref"] == nil {
		t.Fatalf("policy verdict: %s", Encode(verdict))
	}
	refs := Object{"policy_snapshot": policy, "policy_report": policyReport, "policy_approval": approval,
		"item_snapshot": item, "item_report": itemReport, "item_decision": verdict["decision_ref"]}

	// Export the first-parent history with Git plumbing.
	commits := Array{}
	blobs := Object{}
	list := must(store.Git(nil, "rev-list", "--first-parent", "--reverse", RootRef))
	for _, commit := range strings.Fields(string(list)) {
		message := must(store.Git(nil, "log", "-1", "--format=%B", commit))
		listing := must(store.Git(nil, "ls-tree", commit))
		tree := Object{}
		for _, row := range strings.Split(strings.TrimSpace(string(listing)), "\n") {
			meta, name, _ := strings.Cut(row, "\t")
			oid := strings.Fields(meta)[2]
			tree[name] = oid
			if _, has := blobs[oid]; !has {
				blobs[oid] = base64.StdEncoding.EncodeToString(must(store.Git(nil, "cat-file", "blob", oid)))
			}
		}
		commits = append(commits, Object{"message": strings.TrimSpace(string(message)), "tree": tree})
	}
	fixture := Object{"format": "entelos.migration-fixture/1",
		"made_by": Object{"tag": "v1.1.0", "commit": os.Getenv("V110_COMMIT"), "go": runtime.Version(), "file": "testdata/migration/make_v110_store_test.go"},
		"refs":    refs, "commits": commits, "blobs": blobs}
	if err := os.WriteFile(out, Encode(fixture), 0o644); err != nil {
		t.Fatal(err)
	}
}
