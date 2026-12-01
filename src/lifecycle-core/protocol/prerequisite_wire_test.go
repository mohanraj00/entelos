package protocol

// The prerequisite of PREREQUISITE.md on the wire (#256): a dependent
// candidate and its prerequisite go from propose to resolve through the
// Unix socket and through the HTTP binding. The manifests come from the
// vectors of PREREQUISITE.md, which a person wrote from the text.

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

const (
	wireCards   = "content:print-cards/main"
	wireRecipes = "content:recipes/main"
)

func TestPrerequisiteOnTheWire(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "protocol", "content", "vectors", "prerequisite-cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	value, err := lifecycle.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	manifests := value.(lifecycle.Object)["manifests"].(lifecycle.Object)
	ref := func(name string) any { return manifests[name].(lifecycle.Object)["ref"] }
	entry := func(selected bool) string {
		return string(lifecycle.Encode(lifecycle.Array{lifecycle.Object{"collection": "recipes", "partition": "main", "ref": ref("recipe-1"), "selected": selected}}))
	}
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
				"scope": "demo", "functions": lifecycle.Array{wireCards, wireRecipes}, "runner_actor": "fixture-runner", "worker": "local-worker"})
			if err != nil {
				t.Fatal(err)
			}
			host.Runner = layerRunner{}
			send := serveTransport(t, transport, host, s, principals, "demo", "requires.sock", filepath.Join(dir, transport))
			cursor := ""
			n := 0
			call := func(principal, version, op string, body lifecycle.Object) lifecycle.Object {
				t.Helper()
				n++
				if !lifecycle.Reads[op] {
					body["expected_revision"], body["request_key"] = cursor, fmt.Sprintf("k-%d", n)
				}
				payload, err := Canonical(lifecycle.Object{"protocol": version, "request_id": fmt.Sprintf("w-%d", n), "operation": op, "body": body})
				if err != nil {
					t.Fatal(err)
				}
				response := normal(t, send(principal, payload)).(lifecycle.Object)
				for _, e := range shape(s, response, op) {
					t.Errorf("%s %s: %s", op, version, e)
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
			// approved proposes a manifest and gives it a passed report and
			// an accept verdict. It gives the snapshot and the decision.
			approved := func(version, subject, name string) (any, any) {
				t.Helper()
				source := result(call("reviewer", version, "source", lifecycle.Object{"from": "2026-01-01", "until": "2027-01-01", "function": subject,
					"text": "Invented rules.", "reason": "first", "supersedes": lifecycle.Array{}}))["source_ref"]
				plan := result(call("reviewer", version, "plan", lifecycle.Object{"source_ref": source,
					"cases": lifecycle.Array{lifecycle.Object{"name": "limits"}}, "origin": "independent", "supersedes": lifecycle.Array{}}))["plan_ref"]
				proposed := result(call("author", version, "propose", lifecycle.Object{"from": "2026-01-01", "until": "2027-01-01", "source_ref": source,
					"reason": "update", "candidate": lifecycle.Object{"kind": "content", "manifest": manifests[name].(lifecycle.Object)["text"]}}))
				if got := proposed["candidate"].(lifecycle.Object)["ref"]; got != ref(name) {
					t.Fatalf("%s: candidate %v", name, got)
				}
				report := result(call("runner", version, "qualify", lifecycle.Object{"snapshot_ref": proposed["snapshot_ref"], "plan_ref": plan}))["report_ref"]
				decision := result(call("reviewer", version, "decide", lifecycle.Object{"report_ref": report, "reason": "the cases pass", "disposition": "accept"}))["decision_ref"]
				return proposed["snapshot_ref"], decision
			}
			activate := func(version string, decision any) lifecycle.Object {
				return call("reviewer", version, "activate", lifecycle.Object{"decision_ref": decision, "targets": lifecycle.Array{}})
			}
			// requires gives the field of a read as text, or "" for a
			// result without the field.
			requires := func(version, op string, body lifecycle.Object) string {
				t.Helper()
				out := result(call("reviewer", version, op, body))
				if list, has := out["requires"]; has {
					return string(lifecycle.Encode(list))
				}
				return ""
			}
			_, recipe := approved("1.4", wireRecipes, "recipe-1")
			// Protocol 1.3 carries a manifest with prerequisites: it is
			// text in the candidate.
			card, decision := approved("1.3", wireCards, "card-1")
			// A rule of the field refuses a manifest that names its own head.
			refusal(call("author", "1.4", "propose", lifecycle.Object{"from": "2026-01-01", "until": "2027-01-01", "source_ref": ref("recipe-1"),
				"reason": "update", "candidate": lifecycle.Object{"kind": "content", "manifest": manifests["card-self"].(lifecycle.Object)["text"]}}), "invalid_content", "lifecycle")
			// The recipe is approved and not active. Each version gets the
			// refusal of the activation.
			if got := requires("1.4", "proposal", lifecycle.Object{"snapshot_ref": card}); got != entry(false) {
				t.Fatalf("1.4 proposal requires %s", got)
			}
			for _, version := range []string{"1.3", "1.4"} {
				refusal(activate(version, decision), "prerequisite_not_active", "admission")
			}
			result(activate("1.4", recipe))
			// The 1.4 reads give the field. The 1.3 reads do not.
			if got := requires("1.4", "proposal", lifecycle.Object{"snapshot_ref": card}); got != entry(true) {
				t.Fatalf("1.4 proposal requires %s", got)
			}
			if got := requires("1.3", "proposal", lifecycle.Object{"snapshot_ref": card}); got != "" {
				t.Fatalf("1.3 proposal requires %s", got)
			}
			result(activate("1.3", decision))
			asked := lifecycle.Object{"function": wireCards, "date": "2026-06-01"}
			if got := requires("1.4", "resolve", asked); got != entry(true) {
				t.Fatalf("1.4 resolve requires %s", got)
			}
			if got := requires("1.3", "resolve", asked); got != "" {
				t.Fatalf("1.3 resolve requires %s", got)
			}
			// The recipe read has no field: it has no prerequisite.
			if got := requires("1.4", "resolve", lifecycle.Object{"function": wireRecipes, "date": "2026-06-01"}); got != "" {
				t.Fatalf("1.4 resolve of the prerequisite %s", got)
			}
		})
	}
}
