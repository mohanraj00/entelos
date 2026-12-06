package lifecycle

import (
	"bytes"
	"testing"
)

// Apply of the net rows between two revisions gives the state of the later
// revision. A store adapter refreshes a cached state in this way.
func TestStateChangesApplyGivesTheLaterState(t *testing.T) {
	states := []Object{
		{"a": Object{"b": 1, "c": Array{1, 2, 3}}, "\x00\x01~": "x", "list": Array{Object{"k": true}}},
		{"a": Object{"b": 2, "c": Array{1, 2}}, "\x00\x01~": Array{nil}, "list": Array{Object{"k": false}, 4}, "new": Object{}},
		{"a": "scalar", "list": Array{}, "new": Object{"deep": Object{"x": Array{Array{1}}}}},
		{"a": Array{Object{"z": 1}}, "list": Array{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17}, "new": Object{"deep": nil}},
		{},
	}
	diffs := make([]StateChanges, len(states))
	stored := make([]Object, len(states))
	for i, s := range states {
		base := Object{"requests": Object{}}
		if i > 0 {
			base = copyObject(stored[i-1])
			base["requests"] = Object{}
		}
		next := copyObject(s)
		next["requests"] = Object{}
		var err error
		stored[i], diffs[i], err = DiffState(base, next, i > 0)
		if err != nil {
			t.Fatal(err)
		}
	}
	for from := range states {
		for to := from + 1; to < len(states); to++ {
			// The net rows: the last change of each path in (from, to].
			net := StateChanges{}
			for i := from + 1; i <= to; i++ {
				for path, value := range diffs[i] {
					net[path] = value
				}
			}
			got, err := net.Apply(cloneState(stored[from]))
			if err != nil {
				t.Fatalf("%d to %d: %v", from, to, err)
			}
			if !bytes.Equal(Encode(got), Encode(stored[to])) {
				t.Errorf("%d to %d: got %s, want %s", from, to, Encode(got), Encode(stored[to]))
			}
		}
	}
	if _, err := (StateChanges{"no-separator": nil}).Apply(Object{}); code(err) != "invalid_store" {
		t.Fatalf("invalid path: %v", err)
	}
	value := "1"
	if _, err := (StateChanges{statePathSeparator + "a" + statePathSeparator + "b": &value}).Apply(Object{}); code(err) != "invalid_store" {
		t.Fatalf("missing parent: %v", err)
	}
}

// A path of an intermediate revision can have its last change below an
// ancestor that a later revision replaces or removes. The base state never
// had that path, so its deletion does nothing.
func TestStateChangesApplyIgnoresDeletionsBelowAChangedAncestor(t *testing.T) {
	a := statePathSeparator + "a"
	two, array := "2", "["
	three := "3"
	for name, c := range map[string]struct {
		base    Object
		changes StateChanges
		want    Object
	}{
		// a: [0], then {"b":1}, then 2.
		"replaced": {
			Object{"a": Array{0}},
			StateChanges{a: &two, a + statePathSeparator + statePathIndex(0): nil, a + statePathSeparator + "b": nil},
			Object{"a": 2},
		},
		// a: [0], then {"b":1}, then no a.
		"removed": {
			Object{"a": Array{0}},
			StateChanges{a: nil, a + statePathSeparator + statePathIndex(0): nil, a + statePathSeparator + "b": nil},
			Object{},
		},
		// a: [0], then {"b":{"c":1}}, then [3].
		"nested": {
			Object{"a": Array{0}},
			StateChanges{a: &array, a + statePathSeparator + statePathIndex(0): &three, a + statePathSeparator + "b": nil,
				a + statePathSeparator + "b" + statePathSeparator + "c": nil},
			Object{"a": Array{3}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := c.changes.Apply(c.base)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(Encode(got), Encode(c.want)) {
				t.Fatalf("got %s, want %s", Encode(got), Encode(c.want))
			}
		})
	}
}
