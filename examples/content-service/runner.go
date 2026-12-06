package main

// The runner of the service. An application replaces the item runner with
// its own checks. It keeps the service runner, which joins the item runner
// and the CEL runner under one identity.

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"runtime"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

//go:embed runner.go
var runnerSource string

func digest(raw []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) }

// serviceRunner qualifies the two kinds of candidate of the service: the
// CEL runner qualifies a CEL bundle, for example the policy, and the item
// runner qualifies a content manifest. The Host checks one runner identity
// for each report. Thus the service runner has one identity: the digest of
// the CEL engine build and the item runner identity. A change of either one
// changes the identity, so a passed report never moves to another runner.
type serviceRunner struct {
	cel   *lifecycle.CELRunner
	items *itemRunner
}

func (r *serviceRunner) Identity() (string, error) {
	build, err := r.cel.Identity()
	if err != nil {
		return "", err
	}
	items, err := r.items.Identity()
	if err != nil {
		return "", err
	}
	return digest([]byte("entelos-content-service-runner\x00" + build + "\x00" + items)), nil
}

func (r *serviceRunner) Expected(lifecycle.Candidate) string {
	identity, _ := r.Identity()
	return identity
}

// Qualify sends a content manifest to the item runner and a CEL bundle to
// the CEL runner. The verdict names the service runner identity.
func (r *serviceRunner) Qualify(in lifecycle.QualificationInput) (lifecycle.Verdict, error) {
	identity, err := r.Identity()
	if err != nil {
		return lifecycle.Verdict{}, err
	}
	var verdict lifecycle.Verdict
	if _, content := in.Files["content"]; content {
		verdict, err = r.items.Qualify(in)
	} else {
		verdict, err = r.cel.Qualify(in)
		// The CEL check names the engine that ran it. It must be the
		// engine that described the candidate, as CELRunner.Expected
		// states.
		if outcome, ok := verdict.Outcome.(lifecycle.Object); err == nil && (!ok || outcome["implementation_ref"] != in.Candidate.EngineBuild) {
			return lifecycle.Verdict{}, lifecycle.NewFault("implementation_unavailable", "the engine of the check is not the engine that described the candidate", "runner")
		}
	}
	if err != nil {
		return lifecycle.Verdict{}, err
	}
	outcome, ok := verdict.Outcome.(lifecycle.Object)
	if !ok {
		return lifecycle.Verdict{}, lifecycle.NewFault("invalid_report", "the runner outcome is not an object", "runner")
	}
	named := lifecycle.Object{}
	for k, v := range outcome {
		named[k] = v
	}
	named["implementation_ref"] = identity
	verdict.Outcome = named
	return verdict, nil
}

type item struct {
	ID     string `json:"item_id"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}

type manifest struct {
	Items []item `json:"items"`
}

// itemRunner checks that each item of a manifest has a file with the
// digest and the size of the manifest and of the plan case. The plan has
// one case for each item: {"item_id", "digest", "size"}. Replace it with
// the checks of the application.
type itemRunner struct{ files fs.FS }

func (*itemRunner) Identity() (string, error) {
	return digest([]byte(runnerSource + "\x00" + runtime.Version())), nil
}

func (r *itemRunner) Qualify(in lifecycle.QualificationInput) (lifecycle.Verdict, error) {
	raw := in.Files["content"]
	if digest(raw) != in.Candidate.BundleRef {
		return lifecycle.Verdict{}, lifecycle.NewFault("artifact_mismatch", "manifest identity differs", "runner")
	}
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return lifecycle.Verdict{}, lifecycle.NewFault("invalid_content", "the manifest is not JSON", "runner")
	}
	var cases []item
	if err := json.Unmarshal(lifecycle.Encode(in.Cases), &cases); err != nil {
		return lifecycle.Verdict{}, lifecycle.NewFault("invalid_plan", "expected item digests and sizes", "runner")
	}
	expected := make(map[string]item, len(cases))
	for _, c := range cases {
		if _, duplicate := expected[c.ID]; duplicate {
			return lifecycle.Verdict{}, lifecycle.NewFault("invalid_plan", "duplicate item case", "runner")
		}
		expected[c.ID] = c
	}
	status := "passed"
	checks := lifecycle.Array{}
	listed := make(map[string]bool, len(m.Items))
	for _, it := range m.Items {
		listed[it.ID] = true
		// A Host-validated item_id has no slash. Read only this folder.
		body, err := fs.ReadFile(r.files, it.ID+".md")
		c, covered := expected[it.ID]
		matches := covered && err == nil && len(body) == c.Size && digest(body) == c.Digest && len(body) == it.Size && digest(body) == it.Digest
		checks = append(checks, lifecycle.Object{"item_id": it.ID, "passed": matches})
		if !matches {
			status = "failed"
		}
	}
	// A plan case with no manifest item fails, so a candidate cannot drop an item.
	for _, c := range cases {
		if !listed[c.ID] {
			checks = append(checks, lifecycle.Object{"item_id": c.ID, "passed": false})
			status = "failed"
		}
	}
	return lifecycle.Verdict{Outcome: lifecycle.Object{"status": status, "bundle_ref": in.Candidate.BundleRef, "items": checks}}, nil
}
