package pgstore_test

import (
	"context"
	"testing"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
	"github.com/mohanraj00/entelos/src/lifecycle-core/pgstore"
	"github.com/mohanraj00/entelos/src/lifecycle-core/storetest"
)

func TestCheckMissingStateObject(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	const outside = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	type referenceCase struct {
		name string
		set  func(lifecycle.Object, string)
	}
	tests := []referenceCase{
		{"heads", func(s lifecycle.Object, r string) { s["heads"] = lifecycle.Object{"head": r} }},
		{"sources", func(s lifecycle.Object, r string) { s["sources"] = lifecycle.Array{r} }},
		{"plans", func(s lifecycle.Object, r string) { s["plans"] = lifecycle.Array{r} }},
		{"events", func(s lifecycle.Object, r string) { s["events"] = lifecycle.Array{r} }},
		{"receipts", func(s lifecycle.Object, r string) { s["receipts"] = lifecycle.Array{r} }},
		{"review-key", func(s lifecycle.Object, r string) { s["reviews"] = lifecycle.Object{r: lifecycle.Object{}} }},
		{"review-report", func(s lifecycle.Object, r string) {
			s["reviews"] = lifecycle.Object{"fixture": lifecycle.Object{"reports": lifecycle.Array{r}}}
		}},
		{"review-decision", func(s lifecycle.Object, r string) {
			s["reviews"] = lifecycle.Object{"fixture": lifecycle.Object{"decisions": lifecycle.Array{r}}}
		}},
		{"worker-event", func(s lifecycle.Object, r string) {
			s["workers"] = lifecycle.Object{"worker": lifecycle.Object{"event_ref": r}}
		}},
		{"worker-snapshot", func(s lifecycle.Object, r string) {
			s["workers"] = lifecycle.Object{"worker": lifecycle.Object{"snapshot_ref": r}}
		}},
		{"task-key", func(s lifecycle.Object, r string) { s["tasks"] = lifecycle.Object{r: lifecycle.Object{}} }},
		{"task-observation", func(s lifecycle.Object, r string) {
			s["tasks"] = lifecycle.Object{"task": lifecycle.Object{"observation_ref": r}}
		}},
		{"task-correction", func(s lifecycle.Object, r string) {
			s["tasks"] = lifecycle.Object{"task": lifecycle.Object{"correction_snapshot": r}}
		}},
		{"outbox-key", func(s lifecycle.Object, r string) { s["outbox"] = lifecycle.Object{r: lifecycle.Object{}} }},
		{"outbox-event", func(s lifecycle.Object, r string) {
			s["outbox"] = lifecycle.Object{"event": lifecycle.Object{"event_ref": r}}
		}},
		{"executor-receipt", func(s lifecycle.Object, r string) { s["executors"] = lifecycle.Object{"executor": lifecycle.Array{r}} }},
		{"decision-stream", func(s lifecycle.Object, r string) {
			s["decision_stream"] = lifecycle.Object{"decisions": lifecycle.Array{r}}
		}},
		{"case-key", func(s lifecycle.Object, r string) { s["case_candidates"] = lifecycle.Object{r: ""} }},
		{"case-decision", func(s lifecycle.Object, r string) { s["case_candidates"] = lifecycle.Object{"fixture": r} }},
	}
	for _, field := range []string{"signatures", "activations", "suspensions"} {
		tests = append(tests,
			referenceCase{field + "-key", func(s lifecycle.Object, r string) { s[field] = lifecycle.Object{r: ""} }},
			referenceCase{field + "-value", func(s lifecycle.Object, r string) { s[field] = lifecycle.Object{"fixture": r} }})
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			name := newName(t)
			s := open(t, pool, name)
			var ref string
			first, err := s.Transact("", "first", outside, func(v *lifecycle.View) (any, error) {
				ref = v.PutRaw("text/plain", []byte("required library object"))
				tc.set(v.State, ref)
				return outside, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := pgstore.Check(ctx, pool, name); err != nil {
				t.Fatalf("valid head: %v", err)
			}
			// Remove the reference from the current state. The earlier cursor still requires the bytes.
			_, err = s.Transact(first["cursor"], "second", outside, func(v *lifecycle.View) (any, error) {
				for field := range v.State {
					if field != "requests" {
						delete(v.State, field)
					}
				}
				for field, value := range lifecycle.EmptyState() {
					if field != "requests" {
						v.State[field] = value
					}
				}
				return nil, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := pgstore.Check(ctx, pool, name); err != nil {
				t.Fatalf("valid store: %v", err)
			}
			exec(t, pool, "DELETE FROM entelos.objects WHERE store_id = $1 AND ref = $2", storeID(t, pool, name), ref)
			if err := pgstore.Check(ctx, pool, name); storetest.Code(err) != "invalid_store" {
				t.Fatalf("missing required object: got %v, want invalid_store", err)
			}
		})
	}
}

func TestCheckRequiresObjectAtReferencedRevision(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	name := newName(t)
	s := open(t, pool, name)
	const ref = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	// A separate store holding the same actual bytes cannot satisfy a reference.
	other := open(t, pool, newName(t))
	var objectRef string
	if _, err := other.Transact("", "foreign", nil, func(v *lifecycle.View) (any, error) {
		objectRef = v.PutRaw("text/plain", []byte("library record"))
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	first, err := s.Transact("", "first", nil, func(v *lifecycle.View) (any, error) {
		v.State["heads"] = lifecycle.Object{"first": objectRef}
		return ref, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pgstore.Check(ctx, pool, name); storetest.Code(err) != "invalid_store" {
		t.Fatalf("foreign object: got %v, want invalid_store", err)
	}
	if _, err := s.Transact(first["cursor"], "later", nil, func(v *lifecycle.View) (any, error) {
		v.PutRaw("text/plain", []byte("library record"))
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := pgstore.Check(ctx, pool, name); storetest.Code(err) != "invalid_store" {
		t.Fatalf("object published after its reference: got %v, want invalid_store", err)
	}
}

func TestCheckAllowsExternalDigests(t *testing.T) {
	pool := testPool(t)
	const outside = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	name := newName(t)
	s := open(t, pool, name)
	_, err := s.Transact("", "first", outside, func(v *lifecycle.View) (any, error) {
		v.State["workers"] = lifecycle.Object{"worker": lifecycle.Object{"bundle_ref": outside, "engine_build": outside, "observed_cursor": outside}}
		v.State["tasks"] = lifecycle.Object{"task": lifecycle.Object{"token": outside, "note": outside}}
		v.State["decision_stream"] = lifecycle.Object{"after": outside, "namespace": outside}
		v.State["application"] = lifecycle.Object{outside: outside}
		return lifecycle.Object{"payload_ref": outside, "result": outside}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pgstore.Check(context.Background(), pool, name); err != nil {
		t.Fatalf("external identities need no object row: %v", err)
	}
}
