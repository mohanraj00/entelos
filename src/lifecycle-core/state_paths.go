package lifecycle

// The state path codec of the store adapters. An adapter keeps the state
// as rows of (path, value) and writes only the changed rows. See
// src/cel-lifecycle/storage-port.md.

import (
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The separator sorts below all bytes allowed in a segment, so all of a
// node's children follow it before the next sibling.
const statePathSeparator = "\x01"

var (
	statePathEscape   = strings.NewReplacer("~", "~0", statePathSeparator, "~1", "\x00", "~2")
	statePathUnescape = strings.NewReplacer("~2", "\x00", "~1", statePathSeparator, "~0", "~")
)

// Fixed-width positions sort in array order. Paths sort before their children.
func statePathIndex(i int) string { return strconv.FormatUint(uint64(i)+(1<<63), 16) }

// StateChanges is the result of DiffState, for store adapters. Each key is
// a state path. A non-nil value is the new row value of the path. A nil
// value closes the current row of the path and adds no new row. A path and
// a value contain no NUL byte. Paths in byte order put each parent before
// its children.
type StateChanges map[string]*string

// DiffState compares the state of a view with its base state, for store
// adapters. base is the state at the base revision, with its "requests"
// field. baseStored is false if no state rows exist yet. next is the state
// after apply.
//
// It gives the new state without the "requests" field, and the changed
// rows. The new state shares its unchanged values with base, so the caller
// must not change base after the call. The "requests" field belongs to the
// store: if next changes it, DiffState gives invalid_store.
func DiffState(base, next Object, baseStored bool) (Object, StateChanges, error) {
	if !sameStoredJSON(base["requests"], next["requests"]) {
		return nil, nil, NewFault("invalid_store", "request records are managed by the store", "store")
	}
	before := base
	if !baseStored {
		before = nil
	}
	after := copyObject(next)
	delete(after, "requests")
	changes := StateChanges{}
	state, err := changes.object("", before, after)
	return state, changes, err
}

// cloneState gives a deep copy of the objects and arrays of a state.
func cloneState(state Object) Object { return cloneValue(state).(Object) }

// RebuildState makes a state from its rows, for store adapters. each calls
// add one time for each row that is valid at the revision, in byte order of
// the path. A row comes from StateChanges. The result has no "requests"
// field. A row order or a path that DiffState cannot make gives
// invalid_store.
func RebuildState(each func(add func(path, value string) error) error) (Object, error) {
	stack := []stateContainer{{value: Object{}}}
	finish := func() error {
		last := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		return stack[len(stack)-1].add(last.key, last.value)
	}
	add := func(path, raw string) error {
		split := strings.LastIndexByte(path, statePathSeparator[0])
		if split < 0 {
			return NewFault("invalid_store", "invalid state path", "store")
		}
		for len(stack) > 1 && stack[len(stack)-1].path != path[:split] {
			if err := finish(); err != nil {
				return err
			}
		}
		parent := &stack[len(stack)-1]
		if parent.path != path[:split] {
			return NewFault("invalid_store", "missing state parent", "store")
		}
		key := path[split+1:]
		switch raw {
		case "{":
			stack = append(stack, stateContainer{path, key, Object{}})
		case "[":
			stack = append(stack, stateContainer{path, key, Array{}})
		default:
			value, err := Decode([]byte(raw))
			if err != nil {
				return err
			}
			return parent.add(key, value)
		}
		return nil
	}
	if err := each(add); err != nil {
		return nil, err
	}
	for len(stack) > 1 {
		if err := finish(); err != nil {
			return nil, err
		}
	}
	return stack[0].value.(Object), nil
}

// Apply changes a state by the rows of c, for store adapters, and gives
// the result. state has no "requests" field. Apply does not change state:
// it changes a copy. c holds the rows that changed between two
// revisions. A path whose row was closed has a nil value, unless a new row
// of the path is valid at the later revision. Apply ignores a deletion
// below a path that c also changes, because that change replaces or
// removes the full value. A row that StateChanges cannot hold gives
// invalid_store.
func (c StateChanges) Apply(state Object) (Object, error) {
	paths := make([]string, 0, len(c))
	for path := range c {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	var root any = cloneState(state)
	var err error
	// Children sort after their parent, so the reverse order closes each
	// child first and shortens an array from its end.
	for i := len(paths) - 1; i >= 0; i-- {
		if c[paths[i]] == nil && !c.changesAncestor(paths[i]) {
			if root, err = applyRow(root, paths[i], nil); err != nil {
				return nil, err
			}
		}
	}
	for _, path := range paths {
		if value := c[path]; value != nil {
			if root, err = applyRow(root, path, value); err != nil {
				return nil, err
			}
		}
	}
	return root.(Object), nil
}

// changesAncestor says if c has a row for an ancestor of path.
func (c StateChanges) changesAncestor(path string) bool {
	for i := strings.LastIndex(path, statePathSeparator); i > 0; i = strings.LastIndex(path[:i], statePathSeparator) {
		if _, changed := c[path[:i]]; changed {
			return true
		}
	}
	return false
}

// applyRow sets (value not nil) or removes the node at path. A removal of
// a node that does not exist does nothing.
func applyRow(root any, path string, value *string) (any, error) {
	if !strings.HasPrefix(path, statePathSeparator) {
		return nil, NewFault("invalid_store", "invalid state path", "store")
	}
	return applySegments(root, strings.Split(path[1:], statePathSeparator), value)
}

func applySegments(node any, segments []string, value *string) (any, error) {
	invalid := NewFault("invalid_store", "invalid state row", "store")
	key, last := segments[0], len(segments) == 1
	var next any
	if last && value != nil {
		switch *value {
		case "{":
			next = Object{}
		case "[":
			next = Array{}
		default:
			decoded, err := Decode([]byte(*value))
			if err != nil {
				return nil, err
			}
			next = decoded
		}
	}
	switch x := node.(type) {
	case Object:
		name := statePathUnescape.Replace(key)
		child, has := x[name]
		switch {
		case last && value == nil:
			delete(x, name)
		case last:
			x[name] = next
		case !has && value == nil:
		case !has:
			return nil, invalid
		default:
			updated, err := applySegments(child, segments[1:], value)
			if err != nil {
				return nil, err
			}
			x[name] = updated
		}
		return x, nil
	case Array:
		raw, err := strconv.ParseUint(key, 16, 64)
		if err != nil || raw < 1<<63 || statePathIndex(int(raw-1<<63)) != key {
			return nil, invalid
		}
		i := raw - 1<<63
		n := uint64(len(x))
		switch {
		case last && value == nil && i+1 == n:
			return x[:i], nil
		case last && value == nil && i >= n:
			return x, nil
		case last && value == nil:
			return nil, invalid
		case last && i < n:
			x[i] = next
			return x, nil
		case last && i == n:
			return append(x, next), nil
		case i < n:
			updated, err := applySegments(x[i], segments[1:], value)
			if err != nil {
				return nil, err
			}
			x[i] = updated
			return x, nil
		case value == nil:
			return x, nil
		}
		return nil, invalid
	case nil:
		if value == nil {
			return nil, nil
		}
	}
	if value == nil {
		return node, nil
	}
	return nil, invalid
}

func cloneValue(value any) any {
	switch x := value.(type) {
	case Object:
		out := maps.Clone(x)
		for k, v := range x {
			switch v.(type) {
			case Object, Array:
				out[k] = cloneValue(v)
			}
		}
		return out
	case Array:
		out := slices.Clone(x)
		for i, v := range x {
			switch v.(type) {
			case Object, Array:
				out[i] = cloneValue(v)
			}
		}
		return out
	default:
		return x
	}
}

// Request records are canonical JSON from an earlier write.
func sameStoredJSON(a, b any) bool {
	switch x := b.(type) {
	case Object:
		y, ok := a.(Object)
		if !ok || len(x) != len(y) {
			return false
		}
		for key, value := range x {
			old, has := y[key]
			if !has || !sameStoredJSON(old, value) {
				return false
			}
		}
		return true
	case Array:
		y, ok := a.(Array)
		if !ok || len(x) != len(y) {
			return false
		}
		for i, value := range x {
			if !sameStoredJSON(y[i], value) {
				return false
			}
		}
		return true
	default:
		return sameStoredScalar(a, b)
	}
}

type stateContainer struct {
	path, key string
	value     any
}

func (parent *stateContainer) add(key string, value any) error {
	switch x := parent.value.(type) {
	case Object:
		x[statePathUnescape.Replace(key)] = value
	case Array:
		if key != statePathIndex(len(x)) {
			return NewFault("invalid_store", "invalid state array position", "store")
		}
		parent.value = append(x, value)
	}
	return nil
}

type stateAbsent struct{}

func (c StateChanges) object(path string, before, after Object) (Object, error) {
	out := make(Object, len(after))
	for key, value := range after {
		if !utf8.ValidString(key) {
			return nil, NewFault("invalid_record", "state key is not UTF-8", "store")
		}
		old, ok := before[key]
		if ok && sameStoredScalar(old, value) {
			out[key] = old
			continue
		}
		if !ok {
			old = stateAbsent{}
		}
		var err error
		out[key], err = c.visit(path+statePathSeparator+statePathEscape.Replace(key), old, value)
		if err != nil {
			return nil, err
		}
	}
	for key, value := range before {
		if _, ok := after[key]; !ok && (path != "" || key != "requests") {
			c.remove(path+statePathSeparator+statePathEscape.Replace(key), value)
		}
	}
	return out, nil
}

func sameStoredScalar(a, b any) bool {
	switch x := b.(type) {
	case nil, bool, string, Int, int:
		return a == b
	case float64:
		y, ok := a.(float64)
		return ok && math.Float64bits(x) == math.Float64bits(y)
	default:
		return false
	}
}

func (c StateChanges) visit(path string, before, after any) (any, error) {
	switch next := asArray(after).(type) {
	case Object:
		old, ok := before.(Object)
		if !ok {
			c.remove(path, before)
			marker := "{"
			c[path] = &marker
		}
		return c.object(path, old, next)
	case Array:
		old, ok := before.(Array)
		if !ok {
			c.remove(path, before)
			marker := "["
			c[path] = &marker
		}
		out := make(Array, len(next))
		for i, value := range next {
			var previous any = stateAbsent{}
			if i < len(old) {
				previous = old[i]
			}
			if sameStoredScalar(previous, value) {
				out[i] = previous
				continue
			}
			var err error
			out[i], err = c.visit(path+statePathSeparator+statePathIndex(i), previous, value)
			if err != nil {
				return nil, err
			}
		}
		for i := len(next); i < len(old); i++ {
			c.remove(path+statePathSeparator+statePathIndex(i), old[i])
		}
		return out, nil
	default:
		c.remove(path, before)
		raw := Encode(after)
		decoded, err := Decode(raw)
		value := string(raw)
		c[path] = &value
		return decoded, err
	}
}

func (c StateChanges) remove(path string, value any) {
	switch x := value.(type) {
	case stateAbsent:
		return
	case Object:
		for k, v := range x {
			c.remove(path+statePathSeparator+statePathEscape.Replace(k), v)
		}
	case Array:
		for i, v := range x {
			c.remove(path+statePathSeparator+statePathIndex(i), v)
		}
	}
	c[path] = nil
}
