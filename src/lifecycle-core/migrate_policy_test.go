package lifecycle

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeMigrationReviews makes reports and decisions through the Host.
// The expected index lists their references in write order.
func writeMigrationReviews(t *testing.T, store Store) Object {
	t.Helper()
	now := "2026-11-20T09:00:00Z"
	engine := &policyEngine{build: engineBuild}
	runner := &fixtureRunner{name: "fixture-a", verdicts: map[string]string{}}
	w := &world{t: t, store: store, runner: runner, now: &now, engine: engine,
		functions: Array{"approval-policy", "record.visible", "record.archived", loanSubject}}
	w.context = Object{
		"actor_kinds":      Object{"reviewer": "human", "model-reviewer": "model"},
		"policy_functions": Array{"approval-policy"},
		"requirements": Array{
			Object{"head": recordHead, "requirement": "policy"},
			Object{"head": with(recordHead, Object{"function": "record.archived"}), "requirement": "policy"},
			Object{"head": Object{"kind": "content", "collection": "loan-rules", "partition": "region-a"}, "requirement": "policy"},
		},
	}

	qualify := func(snapshot, plan any) any {
		out := w.must("fixture-runner", "runner", "qualify", Object{"snapshot_ref": snapshot, "plan_ref": plan})
		if at(out, "report", "status") != "passed" {
			t.Fatalf("qualification: %s", Encode(out))
		}
		return out["report_ref"]
	}
	propose := func(function string, body Object) (string, any, any) {
		interval := with(window, Object{"function": function})
		source := w.must("reviewer", "reviewer", "source", with(interval, Object{"text": "sample rule", "reason": "first", "supersedes": Array{}}))["source_ref"]
		plan := w.must("reviewer", "reviewer", "plan", Object{"source_ref": source, "cases": Array{Object{"name": "one"}}, "origin": "independent", "supersedes": Array{}})["plan_ref"]
		request := with(body, Object{"from": interval["from"], "until": interval["until"], "source_ref": source, "reason": "first"})
		out := w.must("author", "author", "propose", request)
		ref := lookup(out, "bundle_ref", at(out, "candidate", "ref")).(string)
		runner.verdicts[ref] = "passed"
		return out["snapshot_ref"].(string), plan, qualify(out["snapshot_ref"], plan)
	}
	decide := func(actor, kind, disposition string, report any) any {
		out := w.must(actor, "reviewer", "decide", Object{"report_ref": report, "reason": "sample verdict", "disposition": disposition})
		if at(out, "decision", "kind") != kind || at(out, "decision", "disposition") != disposition {
			t.Fatalf("decision: %s", Encode(out))
		}
		return out["decision_ref"]
	}
	policyDecide := func(outcome string, report any) Object {
		engine.output = outcome
		out := w.must("reviewer", "reviewer", "policy_decide", Object{"report_ref": report})
		if at(out, "verdict", "outcome") != outcome || at(out, "verdict", "reason") != "policy_output" {
			t.Fatalf("policy %s: %s", outcome, Encode(out))
		}
		return out
	}

	policy, _, policyReport := propose("approval-policy", Object{"function": "approval-policy", "base_snapshot": "", "bundle": policyBundle})
	policyApproval := decide("reviewer", "human", "accept", policyReport)
	w.must("reviewer", "reviewer", "activate", Object{"decision_ref": policyApproval, "targets": Array{}})

	visible, visiblePlan, firstReport := propose("record.visible", Object{"function": "record.visible", "base_snapshot": "", "bundle": bundle("visible")})
	humanAccept := decide("reviewer", "human", "accept", firstReport)
	now = "2026-11-20T10:00:00Z"
	secondReport := qualify(visible, visiblePlan)
	modelAccept := decide("model-reviewer", "model", "accept", secondReport)
	policyAccept := policyDecide("accept", secondReport)["decision_ref"]

	archivedBundle := bundle("archived")
	archivedManifest := must(Decode([]byte(manifest("archived")))).(Object)
	archivedManifest["function_id"] = "record.archived"
	archivedBundle["manifest"] = string(Encode(archivedManifest))
	archived, _, archivedReport := propose("record.archived", Object{"function": "record.archived", "base_snapshot": "", "bundle": archivedBundle})
	beforeRoute := must(store.Read(nil)).State["reviews"]
	route := policyDecide("route", archivedReport)
	if _, has := route["decision_ref"]; has || !equal(must(store.Read(nil)).State["reviews"], beforeRoute) {
		t.Fatalf("the route changed the review index: %s", Encode(route))
	}
	humanReject := decide("reviewer", "human", "reject", archivedReport)

	content, _, contentReport := propose(loanSubject, Object{"candidate": Object{"kind": "content", "manifest": firstManifest(t)}})
	policyRefuse := policyDecide("refuse", contentReport)["decision_ref"]

	return Object{
		policy:   Object{"reports": Array{policyReport}, "decisions": Array{policyApproval}},
		visible:  Object{"reports": Array{firstReport, secondReport}, "decisions": Array{humanAccept, modelAccept, policyAccept}},
		archived: Object{"reports": Array{archivedReport}, "decisions": Array{humanReject}},
		content:  Object{"reports": Array{contentReport}, "decisions": Array{policyRefuse}},
	}
}

func copyMigrationGitStore(t *testing.T, store *GitStore) Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.git")
	if err := os.CopyFS(path, os.DirFS(store.Path)); err != nil {
		t.Fatal(err)
	}
	return must(OpenGitStore(path))
}

func checkMigrationReviews(t *testing.T, store Store, copyStore func(*testing.T) Store, want Object) {
	t.Helper()
	before := must(store.Read(nil))
	hostIndex := before.State["reviews"]
	if !equal(hostIndex, want) {
		t.Fatalf("Host index %s, want %s", Encode(hostIndex), Encode(want))
	}
	for _, run := range []struct {
		name string
		dry  bool
	}{{"dry_run", true}, {"write", false}} {
		t.Run("current/"+run.name, func(t *testing.T) {
			out := migrate(t, store, run.dry, "current")
			after := must(store.Read(nil))
			if out["cursor"] != before.Cursor || after.Cursor != before.Cursor || !equal(out["writes"], Array{}) {
				t.Fatalf("current store changed: %s", Encode(out))
			}
		})
	}
	t.Run("missing_index", func(t *testing.T) {
		copied := copyStore(t)
		must(copied.Transact(before.Cursor, "remove-review-index", Object{}, func(v *View) (any, error) {
			delete(v.State, "reviews")
			return Object{}, nil
		}))
		unindexed := must(copied.Read(nil))
		t.Run("dry_run", func(t *testing.T) {
			out := migrate(t, copied, true, "dry_run")
			write := out["writes"].(Array)[0].(Object)
			if write["field"] != "state.reviews" || !equal(write["value"], hostIndex) {
				t.Fatalf("dry run gives the wrong index: %s", Encode(write))
			}
			if after := must(copied.Read(nil)); after.Cursor != unindexed.Cursor {
				t.Fatal("the dry run moved the cursor")
			}
		})
		t.Run("write", func(t *testing.T) {
			out := migrate(t, copied, false, "migrated")
			after := must(copied.Read(nil))
			if out["from_cursor"] != unindexed.Cursor || out["cursor"] != after.Cursor ||
				must(copied.History(after.Cursor))[1] != unindexed.Cursor {
				t.Fatalf("the migration must add one commit: %s", Encode(out))
			}
			if !equal(after.State["reviews"], hostIndex) {
				t.Fatalf("STOP: migration wrote %s, Host wrote %s", Encode(after.State["reviews"]), Encode(hostIndex))
			}
		})
	})
}

func TestMigrationOfHostReviews(t *testing.T) {
	t.Run("git", func(t *testing.T) {
		store := must(OpenGitStore(filepath.Join(t.TempDir(), "state.git")))
		want := writeMigrationReviews(t, store)
		checkMigrationReviews(t, store, func(t *testing.T) Store { return copyMigrationGitStore(t, store) }, want)
	})
	t.Run("memory", func(t *testing.T) {
		store := NewMemoryStore()
		want := writeMigrationReviews(t, store)
		checkMigrationReviews(t, store, func(*testing.T) Store {
			return &MemoryStore{root: store.root, commits: maps.Clone(store.commits), objects: maps.Clone(store.objects)}
		}, want)
	})
}

func TestMigrationOfV110PolicyStore(t *testing.T) {
	f := loadMigrationStore(t, "v110-store.json", "v1.1.0")
	want := Object{
		f.refs["policy_snapshot"].(string): Object{"reports": Array{f.refs["policy_report"]}, "decisions": Array{f.refs["policy_approval"]}},
		f.refs["item_snapshot"].(string):   Object{"reports": Array{f.refs["item_report"]}, "decisions": Array{f.refs["item_decision"]}},
	}
	checkMigrationReviews(t, f.store, func(t *testing.T) Store { return copyMigrationGitStore(t, f.store) }, want)
}

func TestMigrationRefusesUnknownReviewResults(t *testing.T) {
	for _, name := range []string{"unnamed_decision", "unnamed_report", "unknown_decision_shape", "unknown_shape_for_known_decision"} {
		t.Run(name, func(t *testing.T) {
			f := loadV030Store(t)
			before := must(f.store.Read(nil))
			var ref string
			craft(t, f.store, func(state Object, put func(string, Object) string) {
				result := Object{}
				switch name {
				case "unnamed_report":
					record := get(before, f.refs["open_report"], "qualification")
					record["status"] = "failed"
					ref = put("qualification", record)
				case "unknown_shape_for_known_decision":
					ref = f.refs["activated_decision"].(string)
					result = Object{"decision_ref": ref, "extra": true}
				default:
					record := get(before, f.refs["activated_decision"], "decision")
					record["reason"] = "sample decision"
					ref = put("decision", record)
					if name == "unknown_decision_shape" {
						result = Object{"decision_ref": ref, "extra": true}
					}
				}
				state["requests"].(Object)["crafted"] = Object{"payload_ref": "x", "result": result}
			})
			root := must(f.store.Root())
			for _, dry := range []bool{true, false} {
				out, err := MigrateReviewIndex(f.store, dry)
				fault, ok := err.(*Fault)
				if !ok || fault.Code != "index_incomplete" || !strings.Contains(fault.Message, ref) {
					t.Errorf("dry run %v: got %v, %v, want index_incomplete for %s", dry, out, err, ref)
				}
				if must(f.store.Root()) != root {
					t.Fatal("a refused migration moved the cursor")
				}
			}
		})
	}
}
