package storetest

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

// RunPort runs the store-neutral cases of the storage port, each as a
// subtest of t. open gives a new, empty store for each case and a function
// to reopen the same store. A memory store returns the same handle.
func RunPort(t *testing.T, open func(t *testing.T) (lifecycle.Store, func() lifecycle.Store)) {
	t.Helper()
	cases := []struct {
		name string
		run  func(t *testing.T, s lifecycle.Store)
	}{
		{"stale-writer", staleWriterIsRefused},
		{"retry-and-conflict", retryIsIdempotentAndConflictIsRefused},
		{"historical-read", historicalReadAndSnapshotsDoNotMix},
		{"failed-apply", failedApplyPublishesNothing},
		{"two-writers", twoConcurrentWritersHaveOneWinner},
		{"request-key-bound", requestKeyIsBounded},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, _ := open(t)
			c.run(t, s)
		})
	}
	t.Run("request-history", func(t *testing.T) {
		s, reopen := open(t)
		requestHistorySurvivesWrites(t, s, reopen)
	})
}

// write stores one record under a state field and gives the new cursor.
func write(t *testing.T, s lifecycle.Store, expected, key, value string) string {
	t.Helper()
	r, err := s.Transact(expected, key, object{"value": value}, func(v *lifecycle.View) (any, error) {
		v.State["heads"].(object)[key] = v.Put("source", object{"value": value})
		return value, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return r["cursor"].(string)
}

func staleWriterIsRefused(t *testing.T, s lifecycle.Store) {
	first := write(t, s, "", "a", "1")
	_, err := s.Transact("", "b", object{}, func(*lifecycle.View) (any, error) { return nil, nil })
	if Code(err) != "stale_revision" || head(t, s).Cursor != first {
		t.Fatalf("got %v", err)
	}
}

func retryIsIdempotentAndConflictIsRefused(t *testing.T, s lifecycle.Store) {
	first := write(t, s, "", "a", "1")
	second := write(t, s, first, "b", "2")
	// A lost reply: the caller retries with its old expected revision.
	r, err := s.Transact("", "a", object{"value": "1"}, func(*lifecycle.View) (any, error) {
		t.Error("apply must not run on a retry")
		return nil, nil
	})
	if err != nil || r["cursor"] != first || r["reused"] != true || r["result"] != "1" {
		t.Fatalf("retry: %v %v", r, err)
	}
	if _, err := s.Transact(second, "a", object{"value": "other"}, nil); Code(err) != "idempotency_conflict" {
		t.Fatalf("conflict: %v", err)
	}
	if head(t, s).Cursor != second {
		t.Fatal("a retry changed the root")
	}
}

func requestHistorySurvivesWrites(t *testing.T, s lifecycle.Store, reopen func() lifecycle.Store) {
	keys := []string{"a", "b", "c"}
	values := []string{"1", "2", "3"}
	cursors := make([]string, len(keys))
	want := object{}
	cursor := ""
	for i, key := range keys {
		cursor = write(t, s, cursor, key, values[i])
		cursors[i] = cursor
		want[key] = object{"payload_ref": lifecycle.RequestDigest(object{"value": values[i]}), "result": values[i]}
	}
	check := func(handle lifecycle.Store) {
		got := head(t, handle)
		if got.Cursor != cursor || !bytes.Equal(lifecycle.Encode(got.State["requests"]), lifecycle.Encode(want)) {
			t.Fatalf("request history at %s: %v", got.Cursor, got.State["requests"])
		}
		for i, key := range keys[:2] {
			r, err := handle.Transact("", key, object{"value": values[i]}, func(*lifecycle.View) (any, error) {
				t.Error("apply ran on a retry")
				return nil, nil
			})
			if err != nil || r["cursor"] != cursors[i] || r["result"] != values[i] || r["reused"] != true {
				t.Fatalf("retry of %s: %v %v", key, r, err)
			}
		}
	}
	check(s)
	check(reopen())
}

// RunRequestMapRefusals checks adapters that reject changes to requests.
func RunRequestMapRefusals(t *testing.T, s lifecycle.Store) {
	t.Helper()
	cursor := write(t, s, "", "a", "1")
	before := lifecycle.Encode(head(t, s).State)
	for _, tc := range []struct {
		name   string
		mutate func(object)
	}{
		{"add-entry", func(state object) { state["requests"].(object)["extra"] = "bad" }},
		{"set-earlier-key", func(state object) { state["requests"].(object)["a"] = "bad" }},
		{"replace-map", func(state object) { state["requests"] = object{} }},
		{"remove-field", func(state object) { delete(state, "requests") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ref string
			_, err := s.Transact(cursor, "refused", nil, func(v *lifecycle.View) (any, error) {
				ref = v.Put("source", object{"value": "refused"})
				tc.mutate(v.State)
				return "refused", nil
			})
			if Code(err) != "invalid_store" {
				t.Fatalf("got %v, want invalid_store", err)
			}
			after := head(t, s)
			if after.Cursor != cursor || !bytes.Equal(lifecycle.Encode(after.State), before) {
				t.Fatal("refused write changed the head")
			}
			if _, err := after.Get(ref, "source"); Code(err) != "artifact_unavailable" {
				t.Fatalf("refused content: %v", err)
			}
		})
	}
}

func historicalReadAndSnapshotsDoNotMix(t *testing.T, s lifecycle.Store) {
	first := write(t, s, "", "a", "1")
	second := write(t, s, first, "b", "2")
	old, err := s.Read(first)
	if err != nil {
		t.Fatal(err)
	}
	if _, has := old.State["heads"].(object)["b"]; has {
		t.Fatal("a historical view shows a later write")
	}
	later := head(t, s)
	ref := later.State["heads"].(object)["b"]
	if _, err := old.Get(ref, "source"); Code(err) != "artifact_unavailable" {
		t.Fatalf("an old view reads a later object: %v", err)
	}
	if got, err := later.Get(ref, "source"); err != nil || got["value"] != "2" {
		t.Fatalf("%v %v", got, err)
	}
	history, _ := s.History(second)
	if len(history) != 2 || history[0] != second || history[1] != first {
		t.Fatalf("history %v", history)
	}
	if _, err := s.Read(strings.Repeat("a", 40)); err == nil {
		t.Fatal("a cursor outside history was read")
	}
	if v, err := s.Read(""); err != nil || len(v.State["heads"].(object)) != 0 {
		t.Fatalf("empty cursor: %v", err)
	}
}

func failedApplyPublishesNothing(t *testing.T, s lifecycle.Store) {
	first := write(t, s, "", "a", "1")
	_, err := s.Transact(first, "b", object{}, func(v *lifecycle.View) (any, error) {
		v.State["heads"].(object)["b"] = v.Put("source", object{})
		return nil, lifecycle.NewFault("forbidden", "no", "")
	})
	if Code(err) != "forbidden" || head(t, s).Cursor != first {
		t.Fatalf("got %v", err)
	}
	// The key stays free for a later valid request.
	write(t, s, first, "b", "2")
}

func twoConcurrentWritersHaveOneWinner(t *testing.T, s lifecycle.Store) {
	var ready, done sync.WaitGroup
	ready.Add(2)
	done.Add(2)
	errs := make([]error, 2)
	for i, key := range []string{"x", "y"} {
		go func() {
			defer done.Done()
			_, errs[i] = s.Transact("", key, object{}, func(v *lifecycle.View) (any, error) {
				v.State["heads"].(object)[key] = v.Put("source", object{"key": key})
				ready.Done()
				ready.Wait() // both writers captured the same root
				return key, nil
			})
		}()
	}
	done.Wait()
	codes := map[string]int{Code(errs[0]): 1}
	codes[Code(errs[1])]++
	if codes[""] != 1 || codes["stale_revision"] != 1 {
		t.Fatalf("got %v and %v", errs[0], errs[1])
	}
	if heads := head(t, s).State["heads"].(object); len(heads) != 1 {
		t.Fatalf("both writes are visible: %v", heads)
	}
}

func requestKeyIsBounded(t *testing.T, s lifecycle.Store) {
	for _, key := range []any{"", strings.Repeat("k", 129), 7, nil} {
		if _, err := s.Transact("", key, object{}, nil); Code(err) != "invalid_request" {
			t.Fatalf("%v: %v", key, err)
		}
	}
	write(t, s, "", strings.Repeat("é", 128), "1")
}
