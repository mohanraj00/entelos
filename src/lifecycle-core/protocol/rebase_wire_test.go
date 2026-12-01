package protocol

// The rebase of protocol 1.4 (#255): one layer candidate goes from propose
// to a rebase and its replay through the Unix socket and through the HTTP
// binding. The manifests and the expected candidate reference come from the
// vectors of REBASE.md, which a person wrote from the text. The Host has no
// conflict check in this test, so each item is a conflicting item with the
// reason no_check, and the Host calls no check.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

const (
	wireMenu  = "content:menu/base"
	wireNotes = "content:house-notes/kitchen-a"
)

// layerRunner passes each content candidate. It is a fixture, not a
// qualification.
type layerRunner struct{}

func (layerRunner) identity() string {
	sum := sha256.Sum256([]byte("wire-layer-runner"))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (r layerRunner) Identity() (string, error) { return r.identity(), nil }

func (r layerRunner) Expected(lifecycle.Candidate) string { return r.identity() }

func (r layerRunner) Qualify(in lifecycle.QualificationInput) (lifecycle.Verdict, error) {
	return lifecycle.Verdict{Outcome: lifecycle.Object{"status": "passed", "bundle_ref": in.Candidate.BundleRef, "implementation_ref": r.identity()}}, nil
}

// layerRuntime has a build and runs nothing. A rebase without a conflict
// check calls no check.
type layerRuntime struct{}

func (layerRuntime) Build() (string, error) {
	sum := sha256.Sum256([]byte("wire-layer-runtime"))
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func (layerRuntime) Execute(map[string][]byte, string, []byte, any) (any, error) {
	return nil, lifecycle.NewFault("implementation_unavailable", "no engine in the rebase wire test", "runtime")
}

func TestRebaseOnTheWire(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "protocol", "content", "vectors", "rebase-cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	value, err := lifecycle.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	manifests := value.(lifecycle.Object)["manifests"].(lifecycle.Object)
	manifest := func(name string) lifecycle.Object {
		return lifecycle.Object{"kind": "content", "manifest": manifests[name].(lifecycle.Object)["text"]}
	}
	ref := func(name string) any { return manifests[name].(lifecycle.Object)["ref"] }
	s := loadTestSchemas(t)
	principals := lifecycle.Object{
		"author":   lifecycle.Object{"actor": "author-a", "roles": lifecycle.Array{"author"}},
		"reviewer": lifecycle.Object{"actor": "reviewer-b", "roles": lifecycle.Array{"reviewer", "reader"}},
		"runner":   lifecycle.Object{"actor": "fixture-runner", "roles": lifecycle.Array{"runner"}},
	}
	for _, transport := range []string{"socket", "http-token", "http-claim"} {
		t.Run(transport, func(t *testing.T) {
			inTempDir(t)
			dir, _ := os.Getwd()
			store, err := lifecycle.OpenGitStore(filepath.Join(dir, "store.git"))
			if err != nil {
				t.Fatal(err)
			}
			host, err := lifecycle.NewHost(store, layerRuntime{}, lifecycle.Object{"actor": "author-a", "roles": lifecycle.Array{"author"},
				"scope": "demo", "functions": lifecycle.Array{wireMenu, wireNotes}, "runner_actor": "fixture-runner", "worker": "local-worker"})
			if err != nil {
				t.Fatal(err)
			}
			host.Runner = layerRunner{}
			send := serveTransport(t, transport, host, s, principals, "demo", "rebase.sock", filepath.Join(dir, transport))
			cursor := ""
			n := 0
			call := func(principal, version, op string, body lifecycle.Object) lifecycle.Object {
				t.Helper()
				n++
				if !lifecycle.Reads[op] {
					body["expected_revision"], body["request_key"] = cursor, fmt.Sprintf("k-%d", n)
				}
				request := lifecycle.Object{"protocol": version, "request_id": fmt.Sprintf("w-%d", n), "operation": op, "body": body}
				payload, err := Canonical(request)
				if err != nil {
					t.Fatal(err)
				}
				response := normal(t, send(principal, payload)).(lifecycle.Object)
				if response["protocol"] != version {
					t.Fatalf("%s: response version %v, want %s", op, response["protocol"], version)
				}
				for _, e := range shape(s, response, op) {
					t.Errorf("%s: %s", op, e)
				}
				if response["status"] == "ok" && !lifecycle.Reads[op] {
					cursor = response["result"].(lifecycle.Object)["cursor"].(string)
				}
				return response
			}
			result := func(response lifecycle.Object) lifecycle.Object {
				t.Helper()
				if response["status"] != "ok" {
					t.Fatalf("refused: %s", lifecycle.Encode(response))
				}
				out := response["result"].(lifecycle.Object)
				if inner, ok := out["result"].(lifecycle.Object); ok {
					return inner
				}
				return out
			}
			refusal := func(response lifecycle.Object, code, stage string) {
				t.Helper()
				d, _ := response["diagnostic"].(lifecycle.Object)
				if response["status"] != code || d["code"] != code || d["stage"] != stage {
					t.Fatalf("got %s, want %s at stage %s", lifecycle.Encode(response), code, stage)
				}
			}
			window := func(extra lifecycle.Object) lifecycle.Object {
				out := lifecycle.Object{"from": "2026-01-01", "until": "2099-01-01"}
				for k, v := range extra {
					out[k] = v
				}
				return out
			}
			sources, plans := map[string]any{}, map[string]any{}
			for _, subject := range []string{wireMenu, wireNotes} {
				sources[subject] = result(call("reviewer", "1.4", "source", window(lifecycle.Object{"function": subject, "text": "Invented rules.",
					"reason": "first", "supersedes": lifecycle.Array{}})))["source_ref"]
				plans[subject] = result(call("reviewer", "1.4", "plan", lifecycle.Object{"source_ref": sources[subject],
					"cases": lifecycle.Array{lifecycle.Object{"name": "limits"}}, "origin": "independent", "supersedes": lifecycle.Array{}}))["plan_ref"]
			}
			propose := func(version, subject, name string) lifecycle.Object {
				return call("author", version, "propose", window(lifecycle.Object{"source_ref": sources[subject], "reason": "update", "candidate": manifest(name)}))
			}
			result(propose("1.4", wireMenu, "menu-1"))
			// Protocol 1.3 carries a layer manifest: it is text in the candidate.
			layer := result(propose("1.3", wireNotes, "notes"))["snapshot_ref"]
			report := result(call("runner", "1.4", "qualify", lifecycle.Object{"snapshot_ref": layer, "plan_ref": plans[wireNotes]}))["report_ref"]
			body := func() lifecycle.Object {
				return lifecycle.Object{"snapshot_ref": layer, "upstream": ref("menu-soup"), "reason": "the menu changed"}
			}
			// The candidate has no verdict yet.
			refusal(call("author", "1.4", "rebase", body()), "verdicts_required", "admission")
			decision := result(call("reviewer", "1.4", "decide", lifecycle.Object{"report_ref": report, "reason": "the notes are correct", "disposition": "accept"}))["decision_ref"]
			// The upstream head did not move yet.
			refusal(call("author", "1.4", "rebase", body()), "stale_upstream", "lifecycle")
			result(propose("1.4", wireMenu, "menu-soup"))
			// A layer manifest on the old upstream head is refused.
			refusal(propose("1.4", wireNotes, "notes"), "stale_base", "lifecycle")
			// Protocol 1.3 does not have the operation.
			refusal(call("author", "1.3", "rebase", body()), "invalid_request", "protocol")
			// A body without a reason does not agree with the schema.
			refusal(call("author", "1.4", "rebase", lifecycle.Object{"snapshot_ref": layer, "upstream": ref("menu-soup")}), "invalid_request", "protocol")
			// A reviewer does not have the role author.
			refusal(call("reviewer", "1.4", "rebase", body()), "forbidden", "authority")
			rebased := result(call("author", "1.4", "rebase", body()))
			conflicts := lifecycle.Array{"note-allergens", "note-bread", "note-soup"}
			if !sameValue(rebased["candidate"], lifecycle.Object{"kind": "content", "ref": ref("notes-on-soup")}) ||
				!sameValue(rebased["head"], lifecycle.Object{"kind": "content", "collection": "house-notes", "partition": "kitchen-a"}) ||
				!sameValue(rebased["clean"], lifecycle.Array{}) || !sameValue(rebased["conflicts"], conflicts) {
				t.Fatalf("rebase result %s", lifecycle.Encode(rebased))
			}
			// The 1.4 proposal read lists the items of the rebase. The 1.3
			// read does not have the field.
			proposal := result(call("reviewer", "1.4", "proposal", lifecycle.Object{"snapshot_ref": rebased["snapshot_ref"]}))
			var listed lifecycle.Array
			for _, id := range conflicts {
				listed = append(listed, lifecycle.Object{"item_id": id, "reason": "no_check"})
			}
			want := lifecycle.Object{"rebase_ref": rebased["rebase_ref"], "from_snapshot_ref": layer, "clean": lifecycle.Array{}, "conflicts": listed,
				"upstream": lifecycle.Object{"collection": "menu", "partition": "base", "from_ref": ref("menu-1"), "ref": ref("menu-soup")}}
			if !sameValue(proposal["rebase"], want) || !sameValue(proposal["bundle"], lifecycle.Object{"content": manifests["notes-on-soup"].(lifecycle.Object)["text"]}) {
				t.Fatalf("1.4 proposal %s", lifecycle.Encode(proposal))
			}
			earlier := result(call("reviewer", "1.3", "proposal", lifecycle.Object{"snapshot_ref": rebased["snapshot_ref"]}))
			if _, has := earlier["rebase"]; has {
				t.Fatalf("1.3 proposal has the rebase field: %s", lifecycle.Encode(earlier))
			}
			// The record read gives the stored rebase record.
			stored := result(call("reviewer", "1.4", "record", lifecycle.Object{"ref": rebased["rebase_ref"], "kind": "rebase"}))
			record, _ := stored["rebase"].(lifecycle.Object)
			from, _ := record["from"].(lifecycle.Object)
			if record["format"] != "entelos.rebase/1" || !sameValue(record["candidate"], rebased["candidate"]) || from["snapshot_ref"] != layer ||
				record["check"] != nil || len(record["items"].(lifecycle.Array)) != len(conflicts) {
				t.Fatalf("rebase record %s", lifecycle.Encode(stored))
			}
			// The rebase gave no verdict and no activation.
			asked := lifecycle.Object{"function": wireNotes, "candidate": rebased["candidate"]}
			if got := result(call("reviewer", "1.4", "approval", asked)); got["approved"] != false || got["state"] != "unknown" {
				t.Fatalf("approval of the rebased candidate %s", lifecycle.Encode(got))
			}
			refusal(call("reviewer", "1.4", "resolve", lifecycle.Object{"function": wireNotes, "date": "2026-11-27"}), "out_of_scope", "resolve")
			refusal(call("reviewer", "1.4", "activate", lifecycle.Object{"decision_ref": decision, "targets": lifecycle.Array{}}), "stale_verdict", "admission")
			// The replay of the record gives the same result.
			replay := result(call("reviewer", "1.4", "rebase_replay", lifecycle.Object{"rebase_ref": rebased["rebase_ref"]}))
			if replay["replay"] != "same" || replay["rebase_ref"] != rebased["rebase_ref"] {
				t.Fatalf("rebase_replay %s", lifecycle.Encode(replay))
			}
			refusal(call("reviewer", "1.3", "rebase_replay", lifecycle.Object{"rebase_ref": rebased["rebase_ref"]}), "invalid_request", "protocol")
			// The verdict of the earlier candidate is stale after the rebase.
			refusal(call("author", "1.4", "rebase", body()), "stale_verdict", "admission")
		})
	}
}
