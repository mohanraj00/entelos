package lifecycle

// The vectors of src/protocol/content/PREREQUISITE.md on the Host rules and
// on a Host. A person wrote each expected value from the text. The
// references of the snapshots, the decisions and the events are those of
// the store of the test.

import (
	"bytes"
	"fmt"
	"testing"
)

func prerequisiteVectors(t *testing.T) Object {
	t.Helper()
	return contentVectors(t, "prerequisite-cases.json")
}

// The rules 20 and 21 give the stated result of each rule case.
func TestPrerequisiteRuleVectors(t *testing.T) {
	doc := prerequisiteVectors(t)
	for _, raw := range doc["rule_cases"].(Array) {
		c := raw.(Object)
		got := judgeCandidate(Object{"kind": "content", "manifest": c["manifest"]}).Object()
		if !equal(got, c["expect"]) {
			t.Errorf("%s: %s, want %s", c["name"], Encode(got), Encode(c["expect"]))
		}
	}
	for name, raw := range doc["manifests"].(Object) {
		if got := textRef(text(raw.(Object)["text"])); got != raw.(Object)["ref"] {
			t.Errorf("manifest %s: ref %s", name, got)
		}
	}
}

// prerequisiteRun is the state of one vector case.
type prerequisiteRun struct {
	t         *testing.T
	doc       Object
	w         *world
	keys      *KeySet
	sources   map[string]string
	plans     map[string]string
	snapshots map[string]string
	decisions map[string]string
	events    map[string]string
	marks     map[string]string
}

func newPrerequisiteRun(t *testing.T, doc Object) *prerequisiteRun {
	t.Helper()
	w := newWorld(t, rebaseRunner{})
	w.functions = doc["subjects"].(Array)
	signer, keys := newTestSigner(t)
	w.signer = signer
	r := &prerequisiteRun{t: t, doc: doc, w: w, keys: keys, sources: map[string]string{}, plans: map[string]string{},
		snapshots: map[string]string{}, decisions: map[string]string{}, events: map[string]string{}, marks: map[string]string{}}
	for _, subject := range w.functions {
		name := text(subject)
		r.sources[name] = w.must("reviewer", "reviewer", "source", with(wide, Object{"function": name, "text": "invented rules",
			"reason": "first", "supersedes": Array{}}))["source_ref"].(string)
		r.plans[name] = w.must("reviewer", "reviewer", "plan", Object{"source_ref": r.sources[name], "cases": Array{Object{"name": "one"}},
			"origin": "independent", "supersedes": Array{}})["plan_ref"].(string)
	}
	return r
}

func (r *prerequisiteRun) manifest(name any) Object {
	return decoded(r.t, manifestText(r.doc, name))
}

// requires gives the requires value of a record of the manifest: the list
// of the manifest, or nil for a manifest without the field.
func (r *prerequisiteRun) requires(name any) any {
	if list, has := r.manifest(name)["requires"]; has {
		return list
	}
	return nil
}

func (r *prerequisiteRun) cursor() string {
	return must(r.w.store.Read(nil)).Cursor
}

func (r *prerequisiteRun) read(role string, q Object) (Object, error) {
	out, err := r.w.host(role, role, r.w.runner).Handle(q)
	if err != nil {
		return nil, err
	}
	return out.(Object), nil
}

func (r *prerequisiteRun) mustRead(role string, q Object) Object {
	r.t.Helper()
	out, err := r.read(role, q)
	if err != nil {
		r.t.Fatalf("%s: %v", q["op"], err)
	}
	return out
}

// nameOf gives the manifest name of a candidate reference.
func (r *prerequisiteRun) nameOf(ref any) any {
	for name := range r.doc["manifests"].(Object) {
		if manifestRef(r.doc, name) == ref {
			return name
		}
	}
	r.t.Fatalf("no manifest has the ref %v", ref)
	return nil
}

func (r *prerequisiteRun) refs(names any, of map[string]string) Array {
	out := Array{}
	list, _ := names.(Array)
	for _, name := range list {
		out = append(out, of[text(name)])
	}
	return out
}

// step runs one step. It gives the result in the shape of expect, or nil
// for a step with no result.
func (r *prerequisiteRun) step(where string, step Object) any {
	t, w := r.t, r.w
	switch {
	case step["propose"] != nil:
		name := text(step["propose"])
		manifest := manifestText(r.doc, name)
		// A refused text names no subject that the Host reads, so the
		// source of the first subject is sufficient.
		source := r.sources[text(w.functions[0])]
		if judged := judgeCandidate(Object{"kind": "content", "manifest": manifest}); judged.Valid {
			source = r.sources[judged.subject()]
		}
		before := r.cursor()
		out, err := w.do("author", "author", w.runner, "propose", Object{"from": step["from"], "until": step["until"],
			"candidate": Object{"kind": "content", "manifest": manifest}, "source_ref": source, "reason": "update"})
		if err != nil {
			if r.cursor() != before {
				t.Errorf("%s: a refused propose changed the root", where)
			}
			return failure(err)
		}
		r.snapshots[name] = out["snapshot_ref"].(string)
		// The snapshot names the prerequisites of the manifest.
		snapshot := r.mustRead("reviewer", Object{"op": "record", "kind": "snapshot", "ref": r.snapshots[name]})
		if !equal(snapshot["requires"], r.requires(name)) {
			t.Errorf("%s: snapshot requires %s", where, Encode(snapshot["requires"]))
		}
		return r.nameOf(item(out["candidate"], "ref"))
	case step["approve"] != nil:
		name := text(step["approve"])
		subject := upstreamSubject(r.manifest(name))
		report := w.must("fixture-runner", "runner", "qualify", Object{"snapshot_ref": r.snapshots[name], "plan_ref": r.plans[subject]})["report_ref"]
		r.decisions[name] = w.must("reviewer", "reviewer", "decide", Object{"report_ref": report, "reason": "accept"})["decision_ref"].(string)
		return nil
	case step["activate"] != nil:
		name := text(step["activate"])
		before := r.cursor()
		out, err := w.do("reviewer", "reviewer", w.runner, "activate", Object{"decision_ref": r.decisions[name], "targets": r.refs(step["targets"], r.events)})
		if err != nil {
			// A refusal writes no record, so the root does not change.
			if r.cursor() != before {
				t.Errorf("%s: a refused activate changed the root", where)
			}
			return failure(err)
		}
		r.events[name] = out["event_ref"].(string)
		r.recorded(where, name)
		return name
	case step["suspend"] != nil:
		w.must("reviewer", "reviewer", "suspend", Object{"function": step["suspend"], "from": step["from"], "until": step["until"],
			"targets": r.refs(step["targets"], r.events), "reason": "stop"})
		return nil
	case step["mark"] != nil:
		r.marks[text(step["mark"])] = r.cursor()
		return nil
	case step["resolve"] != nil:
		q := Object{"op": "resolve", "function": step["resolve"], "date": step["date"]}
		if name, has := step["cursor"]; has {
			q["cursor"] = r.marks[text(name)]
		}
		out, err := r.read("reader", q)
		if err != nil {
			return failure(err)
		}
		got := Object{"candidate": r.nameOf(item(out["candidate"], "ref"))}
		if list, has := out["requires"]; has {
			got["requires"] = list
		}
		return got
	case step["proposal"] != nil:
		name := text(step["proposal"])
		out := r.mustRead("reviewer", Object{"op": "proposal", "snapshot_ref": r.snapshots[name]})
		if !equal(item(out["snapshot"], "requires"), r.requires(name)) {
			t.Errorf("%s: proposal snapshot requires %s", where, Encode(item(out["snapshot"], "requires")))
		}
		return out["requires"]
	}
	t.Fatalf("%s: unknown step %s", where, Encode(step))
	return nil
}

// recorded checks the requires field of the event record and of the signed
// activation record of an activation against the manifest.
func (r *prerequisiteRun) recorded(where, name string) {
	t, w := r.t, r.w
	want := r.requires(name)
	event := r.mustRead("reviewer", Object{"op": "record", "kind": "event", "ref": r.events[name]})
	if !equal(event["requires"], want) {
		t.Errorf("%s: event requires %s", where, Encode(event["requires"]))
	}
	signed := r.mustRead("reviewer", Object{"op": "record", "kind": "signed", "ref": w.signatures()[w.activations()[r.events[name]].(string)]})
	result, err := VerifyActivation(Encode(signed), r.keys)
	if err != nil {
		t.Fatalf("%s: %v", where, err)
	}
	record := result["record"].(Object)
	if _, has := record["requires"]; !equal(record["requires"], want) || has != (want != nil) {
		t.Errorf("%s: activation record requires %s", where, Encode(record["requires"]))
	}
}

// The Host gives the stated result of each step of each case.
func TestHostPrerequisiteVectors(t *testing.T) {
	doc := prerequisiteVectors(t)
	for _, raw := range doc["cases"].(Array) {
		c := raw.(Object)
		r := newPrerequisiteRun(t, doc)
		for n, x := range c["steps"].(Array) {
			step := x.(Object)
			where := text(c["name"]) + "[" + string(rune('0'+n/10)) + string(rune('0'+n%10)) + "]"
			got := r.step(where, step)
			want, has := step["expect"]
			if has != (got != nil) || (has && !equal(got, want)) {
				t.Errorf("%s: %s, want %s", where, Encode(got), Encode(want))
			}
		}
	}
}

type prerequisiteReadStore struct {
	Store
	eventReads int
}

func (s *prerequisiteReadStore) Read(cursor any) (*View, error) {
	v, err := s.Store.Read(cursor)
	if err == nil {
		v.source = prerequisiteReadSource{v.source, s}
	}
	return v, err
}

func (s *prerequisiteReadStore) Transact(expected, key, payload any, apply func(*View) (any, error)) (Object, error) {
	return s.Store.Transact(expected, key, payload, func(v *View) (any, error) {
		v.source = prerequisiteReadSource{v.source, s}
		return apply(v)
	})
}

type prerequisiteReadSource struct {
	objectSource
	store *prerequisiteReadStore
}

func (s prerequisiteReadSource) object(handle string) ([]byte, error) {
	body, err := s.objectSource.object(handle)
	if bytes.HasPrefix(body, []byte(Media("event")+"\x00")) {
		s.store.eventReads++
	}
	return body, err
}

func TestPrerequisiteEventReads(t *testing.T) {
	const (
		entries = 16
		from    = "2026-11-01"
		until   = "2027-01-01"
	)
	vectors := prerequisiteVectors(t)
	dependent := decoded(t, manifestText(vectors, "card-1"))
	dependentHead := upstreamSubject(dependent)
	subjects := Array{dependentHead}
	requires, selected := Array{}, Array{}
	manifests := Object{}
	for i := range entries {
		partition := fmt.Sprintf("part-%02d", i)
		manifest := decoded(t, manifestText(vectors, "recipe-1"))
		manifest["partition"] = partition
		raw := string(Encode(manifest))
		head := upstreamSubject(manifest)
		subjects = append(subjects, head)
		manifests[head] = Object{"text": raw, "ref": textRef(raw)}
		entry := Object{"collection": manifest["collection"], "partition": partition, "ref": textRef(raw)}
		requires = append(requires, entry)
		selected = append(selected, with(entry, Object{"selected": true}))
	}
	dependent["requires"] = requires
	raw := string(Encode(dependent))
	manifests[dependentHead] = Object{"text": raw, "ref": textRef(raw)}
	r := newPrerequisiteRun(t, Object{"subjects": subjects, "manifests": manifests})
	prepare := func(head string) {
		t.Helper()
		if got := r.step(head, Object{"propose": head, "from": from, "until": until}); got != head {
			t.Fatalf("propose %s: %v", head, got)
		}
		r.step(head, Object{"approve": head})
	}
	for _, subject := range subjects[1:] {
		head := text(subject)
		prepare(head)
		r.w.must("reviewer", "reviewer", "activate", Object{"decision_ref": r.decisions[head]})
	}
	prepare(dependentHead)
	store := &prerequisiteReadStore{Store: r.w.store}
	r.w.store = store
	checkReads := func(t *testing.T, got, want int) {
		t.Helper()
		if got != want {
			t.Errorf("read %d event records, want %d (one read per stored event)", got, want)
		}
	}
	checkSelected := func(t *testing.T, role string, q Object) {
		t.Helper()
		out, err := r.read(role, q)
		if err != nil {
			t.Fatal(err)
		}
		if !equal(out["requires"], selected) {
			t.Errorf("requires = %s, want %s", Encode(out["requires"]), Encode(selected))
		}
	}
	r.w.must("reviewer", "reviewer", "activate", Object{"decision_ref": r.decisions[dependentHead]})
	activationReads := store.eventReads
	t.Run("activate", func(t *testing.T) {
		checkReads(t, activationReads, entries)
	})
	t.Run("proposal", func(t *testing.T) {
		store.eventReads = 0
		checkSelected(t, "reviewer", Object{"op": "proposal", "snapshot_ref": r.snapshots[dependentHead]})
		checkReads(t, store.eventReads, entries+1)
	})
	t.Run("resolve", func(t *testing.T) {
		store.eventReads = 0
		checkSelected(t, "reader", Object{"op": "resolve", "function": dependentHead, "date": from})
		checkReads(t, store.eventReads, entries+1)
	})
}
