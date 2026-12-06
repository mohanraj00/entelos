package protocol

// The policy verdict of protocol 1.5: an active policy decides one qualified
// item, and the replay calls the policy again, through the Unix socket and
// through the HTTP binding. The engine is a fake that gives the stated
// policy output. It is not a CEL engine; TestPolicyVerdictLifecycleOnCEL in
// the lifecycle package runs a real policy.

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
	wirePolicy = "approval-policy"
	wireItem   = "record.visible"
	// wirePolicyManifest is a cel-typed/v1 policy with one input.
	wirePolicyManifest = `{"caller_variables":["report_passed"],"environment_ref":"env","function_id":"approval-policy","limits":{},"profile":"cel-typed/v1"}`
)

// policyRuntime gives the function_id of a manifest to describe. A run of a
// cel-typed/v1 bundle gives output. A run of another bundle gives true.
type policyRuntime struct{ output string }

func (policyRuntime) Build() (string, error) {
	sum := sha256.Sum256([]byte("wire-policy-runtime"))
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func (r *policyRuntime) Execute(files map[string][]byte, command string, _ []byte, _ any) (any, error) {
	value, err := lifecycle.Decode(files["manifest"])
	if err != nil {
		return nil, err
	}
	manifest := value.(lifecycle.Object)
	build, _ := r.Build()
	out := lifecycle.Object{"status": "ok", "bundle_ref": lifecycle.ContentRef(lifecycle.Envelope(lifecycle.Mimes["manifest"], files["manifest"])),
		"implementation_ref": build}
	switch command {
	case "describe":
		out["function_id"] = wireItem
		if id, ok := manifest["function_id"].(string); ok {
			out["function_id"] = id
		}
		return out, nil
	case "run":
		if manifest["profile"] != "cel-typed/v1" {
			out["result"] = true
		} else {
			out["value"] = r.output
		}
		return out, nil
	}
	return nil, lifecycle.NewFault("unexpected_command", "the policy wire test does not run "+command, "runtime")
}

func TestPolicyOnTheWire(t *testing.T) {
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
			runtime := &policyRuntime{output: "accept"}
			host, err := lifecycle.NewHost(store, runtime, lifecycle.Object{"actor": "author-a", "roles": lifecycle.Array{"author"},
				"scope": "demo", "functions": lifecycle.Array{wireItem, wirePolicy}, "runner_actor": "fixture-runner", "worker": "local-worker",
				"policy_functions": lifecycle.Array{wirePolicy},
				"requirements": lifecycle.Array{lifecycle.Object{"head": lifecycle.Object{"kind": "cel-bundle", "function": wireItem, "scope": "demo"},
					"requirement": "policy"}}})
			if err != nil {
				t.Fatal(err)
			}
			host.Runner = layerRunner{}
			send := serveTransport(t, transport, host, s, principals, "demo", "policy.sock", filepath.Join(dir, transport))
			cursor := ""
			n := 0
			call := func(principal, version, op string, body lifecycle.Object) lifecycle.Object {
				t.Helper()
				n++
				if !lifecycle.Reads[op] {
					body["expected_revision"], body["request_key"] = cursor, fmt.Sprintf("k-%d", n)
				}
				request := lifecycle.Object{"protocol": version, "request_id": fmt.Sprintf("p-%d", n), "operation": op, "body": body}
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
			// qualified proposes a bundle of a function and qualifies it. It
			// gives the report reference.
			qualified := func(function string, bundle lifecycle.Object) any {
				t.Helper()
				window := lifecycle.Object{"function": function, "from": "2026-01-01", "until": "2099-01-01"}
				source := result(call("reviewer", "1.5", "source", merged(window, lifecycle.Object{"text": "Invented rules.", "reason": "first",
					"supersedes": lifecycle.Array{}})))["source_ref"]
				plan := result(call("reviewer", "1.5", "plan", lifecycle.Object{"source_ref": source, "cases": lifecycle.Array{lifecycle.Object{"name": "one"}},
					"origin": "independent", "supersedes": lifecycle.Array{}}))["plan_ref"]
				snapshot := result(call("author", "1.5", "propose", merged(window, lifecycle.Object{"base_snapshot": "", "source_ref": source,
					"bundle": bundle, "reason": "first"})))["snapshot_ref"]
				return result(call("runner", "1.5", "qualify", lifecycle.Object{"snapshot_ref": snapshot, "plan_ref": plan}))["report_ref"]
			}
			// A person approves and activates the policy.
			policyReport := qualified(wirePolicy, lifecycle.Object{"manifest": wirePolicyManifest, "environment": `{"output":{"type":"string"}}`,
				"source": `report_passed ? "accept" : "refuse"`, "fixed": `{"audit_rate_ppm":1000000}`})
			approved := result(call("reviewer", "1.5", "decide", lifecycle.Object{"report_ref": policyReport, "reason": "a person approves the policy"}))
			result(call("reviewer", "1.5", "activate", lifecycle.Object{"decision_ref": approved["decision_ref"], "targets": lifecycle.Array{}}))
			report := qualified(wireItem, lifecycle.Object{"manifest": `{"caller_variables":[],"environment_ref":"env","limits":{},"profile":"p","rule":"pass"}`,
				"environment": "{}", "source": "pass", "fixed": "{}"})

			// Versions 1.0 to 1.4 do not have the two operations.
			refusal(call("reviewer", "1.4", "policy_decide", lifecycle.Object{"report_ref": report}), "invalid_request", "protocol")
			refusal(call("reviewer", "1.0", "policy_decide", lifecycle.Object{"report_ref": report}), "invalid_request", "protocol")
			// The policy gives the outcome. A body with an outcome does not
			// agree with the schema.
			refusal(call("reviewer", "1.5", "policy_decide", lifecycle.Object{"report_ref": report, "outcome": "accept"}), "invalid_request", "protocol")
			// An author does not have the role reviewer.
			refusal(call("author", "1.5", "policy_decide", lifecycle.Object{"report_ref": report}), "forbidden", "authority")

			out := result(call("reviewer", "1.5", "policy_decide", lifecycle.Object{"report_ref": report}))
			verdict, _ := out["verdict"].(lifecycle.Object)
			if verdict["outcome"] != "accept" || verdict["reason"] != "policy_output" || out["decision_ref"] == nil {
				t.Fatalf("policy_decide %s", lifecycle.Encode(out))
			}
			// The record names the principal of the request.
			stored := result(call("reviewer", "1.5", "record", lifecycle.Object{"ref": out["policy_verdict_ref"], "kind": "policy_verdict"}))
			if stored["requester"] != "reviewer-b" {
				t.Fatalf("policy verdict record %s", lifecycle.Encode(stored))
			}
			refusal(call("reviewer", "1.5", "policy_decide", lifecycle.Object{"report_ref": report}), "duplicate_verdict", "admission")
			// The policy accept activates the item, as a decide does.
			result(call("reviewer", "1.5", "activate", lifecycle.Object{"decision_ref": out["decision_ref"], "targets": lifecycle.Array{}}))

			replay := func(version string) lifecycle.Object {
				return call("reviewer", version, "policy_replay", lifecycle.Object{"policy_verdict_ref": out["policy_verdict_ref"]})
			}
			if got := result(replay("1.5")); got["replay"] != "same" || got["policy_verdict_ref"] != out["policy_verdict_ref"] {
				t.Fatalf("policy_replay %s", lifecycle.Encode(got))
			}
			runtime.output = "route"
			if got := result(replay("1.5")); got["replay"] != "differs" || got["outcome"] != "route" {
				t.Fatalf("policy_replay after a change %s", lifecycle.Encode(got))
			}
			refusal(replay("1.4"), "invalid_request", "protocol")
		})
	}
}
