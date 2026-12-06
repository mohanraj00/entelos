package storetest

// The runner of the storage port vectors in
// src/cel-lifecycle/conformance/storage. It follows test_storage_port.py.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

// The invariants of the storage port spec. The vectors must cover each one.
var vectorInvariants = []string{"atomic_publication", "idempotent_success", "immutable_content_identity", "known_record_format",
	"no_partial_state_after_failure", "stable_historical_read", "stale_cas_rejection"}

// RunVectors runs each storage port vector in dir on a new store. open
// gives a new, empty store for each vector, and the vector is a subtest of
// t with the vector ID as its name. The vectors must cover each invariant
// of the storage port spec.
func RunVectors(t *testing.T, dir string, open func(t *testing.T) lifecycle.Store) {
	t.Helper()
	for _, vector := range loadVectors(t, dir) {
		t.Run(vector["id"].(string), func(t *testing.T) {
			for _, m := range runVector(open(t), vector) {
				t.Error(m)
			}
		})
	}
}

func loadVectors(t *testing.T, dir string) []object {
	t.Helper()
	paths, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(paths) == 0 {
		t.Fatal("no storage port vectors found in " + dir)
	}
	covered := map[string]bool{}
	var vectors []object
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		value, err := lifecycle.Decode(raw)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		vector, ok := value.(object)
		if !ok || vector["format"] != "storage-port-vector/v1" {
			t.Fatalf("%s: unknown vector format", path)
		}
		for _, x := range vector["invariants"].(array) {
			covered[x.(string)] = true
		}
		vectors = append(vectors, vector)
	}
	names := make([]string, 0, len(covered))
	for name := range covered {
		names = append(names, name)
	}
	sort.Strings(names)
	if strings.Join(names, ",") != strings.Join(vectorInvariants, ",") {
		t.Fatalf("vectors cover %v; the spec names %v", names, vectorInvariants)
	}
	return vectors
}

type vectorRun struct {
	store      lifecycle.Store
	names      map[string]string
	mismatches []string
}

// vectorAbort stops a vector on a harness error, like an exception in Python.
type vectorAbort struct{ message string }

func (r *vectorRun) abort(format string, args ...any) {
	panic(vectorAbort{fmt.Sprintf(format, args...)})
}

func (r *vectorRun) value(expr any) any {
	if s, ok := expr.(string); ok && strings.HasPrefix(s, "$") {
		cursor, found := r.names[s[1:]]
		if !found {
			r.abort("unbound cursor name %s", s)
		}
		return cursor
	}
	return expr
}

// same compares two decoded values by their canonical bytes.
func (r *vectorRun) same(where string, actual, expected any) {
	a, e := lifecycle.Encode(actual), lifecycle.Encode(expected)
	if !bytes.Equal(a, e) {
		r.mismatches = append(r.mismatches, fmt.Sprintf("%s: expected %s, actual %s", where, e, a))
	}
}

func (r *vectorRun) error(where string, expect object, err error) {
	var f *lifecycle.Fault
	got := "unexpected:" + fmt.Sprint(err)
	if errors.As(err, &f) {
		got = f.Code
	}
	if _, has := expect["error"]; !has {
		r.mismatches = append(r.mismatches, fmt.Sprintf("%s: expected %s, actual error %s", where, lifecycle.Encode(expect), got))
		return
	}
	r.same(where+".error", got, expect["error"])
}

func (r *vectorRun) bind(where, name string, cursor string) {
	reused := false
	for _, x := range r.names {
		reused = reused || x == cursor
	}
	if cursor == "" || reused {
		r.mismatches = append(r.mismatches, where+": expected a new nonempty cursor, actual "+cursor)
	}
	r.names[name] = cursor
}

func (r *vectorRun) actions(where string, view *lifecycle.View, actions any) error {
	for i, raw := range actions.(array) {
		at := fmt.Sprintf("%s.actions[%d]", where, i)
		action := raw.(object)
		switch {
		case action["raise"] != nil:
			return lifecycle.NewFault(action["raise"].(string), "vector apply failure", "vector")
		case action["cursor_is"] != nil:
			r.same(at+".cursor", view.Cursor, r.value(action["cursor_is"]))
		case action["set"] != nil:
			path := action["set"].(array)
			target := view.State
			for _, name := range path[:len(path)-1] {
				next, ok := target[name.(string)].(object)
				if !ok {
					next = object{}
					target[name.(string)] = next
				}
				target = next
			}
			target[path[len(path)-1].(string)] = action["value"]
		case action["put"] != nil:
			r.same(at+".ref", view.Put(action["put"].(string), action["value"]), action["expect_ref"])
		case action["put_raw"] != nil:
			r.same(at+".ref", view.PutRaw(action["put_raw"].(string), []byte(action["text"].(string))), action["expect_ref"])
		case action["get"] != nil || action["get_raw"] != nil:
			var actual object
			var err error
			if action["get"] != nil {
				var value object
				value, err = view.Get(action["get"], action["kind"].(string))
				actual = object{"value": value}
			} else {
				mime, _ := action["mime"].(string)
				var raw []byte
				raw, err = view.GetRaw(action["get_raw"], mime)
				actual = object{"text": string(raw)}
			}
			if err != nil {
				r.error(at, action["expect"].(object), err)
			} else {
				r.same(at, actual, action["expect"])
			}
		case action["transact"] != nil:
			r.step(at+".transact", action["transact"].(object))
		default:
			keys := make([]string, 0, len(action))
			for k := range action {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			r.abort("unknown action: %s", strings.Join(keys, ","))
		}
	}
	return nil
}

func (r *vectorRun) checkView(where string, view *lifecycle.View, expect object) {
	if c, has := expect["cursor"]; has {
		r.same(where+".cursor", view.Cursor, r.value(c))
	}
	if s, has := expect["state"]; has {
		r.same(where+".state", view.State, s)
	}
	if includes, ok := expect["state_includes"].(object); ok {
		for name, value := range includes {
			r.same(where+".state."+name, view.State[name], value)
		}
	}
}

func (r *vectorRun) step(where string, step object) {
	expect := step["expect"].(object)
	_, wantError := expect["error"]
	switch step["op"] {
	case "read":
		var cursor any
		if c, has := step["cursor"]; has {
			cursor = r.value(c)
		}
		view, err := r.store.Read(cursor)
		if err != nil {
			r.error(where, expect, err)
			return
		}
		if wantError {
			r.mismatches = append(r.mismatches, where+": expected an error, actual cursor "+view.Cursor)
			return
		}
		r.checkView(where, view, expect)
		if actions, has := step["actions"]; has {
			if err := r.actions(where, view, actions); err != nil {
				r.abort("%v", err)
			}
		}
	case "history":
		cursors, err := r.store.History(r.value(step["cursor"]).(string))
		if err != nil {
			r.abort("%v", err)
		}
		want := array{}
		for _, x := range expect["cursors"].(array) {
			want = append(want, r.value(x))
		}
		got := array{}
		for _, x := range cursors {
			got = append(got, x)
		}
		r.same(where+".cursors", got, want)
	case "transact":
		calls := 0
		apply := step["apply"].(object)
		outcome, err := r.store.Transact(r.value(step["expected"]), step["key"], step["payload"], func(v *lifecycle.View) (any, error) {
			calls++
			if err := r.actions(where+".apply", v, apply["actions"]); err != nil {
				return nil, err
			}
			return apply["result"], nil
		})
		switch {
		case err != nil:
			r.error(where, expect, err)
		case wantError:
			r.mismatches = append(r.mismatches, fmt.Sprintf("%s: expected %s, actual %s", where, lifecycle.Encode(expect), lifecycle.Encode(outcome)))
		default:
			if name, ok := expect["bind"].(string); ok {
				r.bind(where+".cursor", name, outcome["cursor"].(string))
			}
			if c, has := expect["cursor"]; has {
				r.same(where+".cursor", outcome["cursor"], r.value(c))
			}
			r.same(where+".result", outcome["result"], expect["result"])
			r.same(where+".reused", outcome["reused"], expect["reused"])
		}
		if n, has := expect["apply_calls"]; has {
			r.same(where+".apply_calls", lifecycle.Int{Text: fmt.Sprint(calls)}, n)
		}
	default:
		r.abort("unknown step op: %v", step["op"])
	}
}

func runVector(store lifecycle.Store, vector object) (mismatches []string) {
	r := &vectorRun{store: store, names: map[string]string{}}
	defer func() {
		if p := recover(); p != nil {
			mismatches = append(r.mismatches, fmt.Sprintf("harness: %v", p))
		}
	}()
	for i, step := range vector["steps"].(array) {
		r.step(fmt.Sprintf("steps[%d]", i), step.(object))
	}
	return r.mismatches
}
