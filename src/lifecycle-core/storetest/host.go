package storetest

// Store-neutral Host cases. Each case uses a Host with a signer and a
// publisher, so the store must run the commit steps of each view (it embeds
// lifecycle.CommitSteps, or it is a store of the lifecycle package).

import (
	"bytes"
	"context"
	"testing"
	"time"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

func activation(key, root, decision string) object {
	return object{"op": "activate", "expected_revision": root, "request_key": key, "decision_ref": decision, "targets": array{}}
}

// raceStore runs a second write inside the first write of the key
// "activate-first", after its apply and before its compare-and-swap.
type raceStore struct {
	lifecycle.CommitSteps
	lifecycle.Store
	inside func()
}

func (s *raceStore) Transact(expected, key, payload any, apply func(*lifecycle.View) (any, error)) (lifecycle.Object, error) {
	return s.Store.Transact(expected, key, payload, func(v *lifecycle.View) (any, error) {
		result, err := apply(v)
		if key == "activate-first" && s.inside != nil {
			inside := s.inside
			s.inside = nil
			inside()
		}
		return result, err
	})
}

// RunActivationRace sends two activations of one decision, with two request
// keys, at the same root. The second activation goes through second, inside
// the first write, after its apply and before its compare-and-swap. first
// and second are two handles of one new, empty store. The first write must
// give stale_revision, and only the write that won publishes a record.
func RunActivationRace(t *testing.T, first, second lifecycle.Store) {
	t.Helper()
	w := newWorld(t)
	publisher := &recordPublisher{}
	w.publisher = publisher
	decision := w.decided(first)
	root := head(t, first).Cursor
	race := &raceStore{Store: first}
	var won any
	race.inside = func() {
		out, err := w.host(second, "reviewer", "reviewer").Handle(activation("activate-second", root, decision))
		if err != nil {
			t.Errorf("second: %v", err)
			return
		}
		won = out.(object)["result"].(object)["event_ref"]
	}
	_, err := w.host(race, "reviewer", "reviewer").Handle(activation("activate-first", root, decision))
	if Code(err) != "stale_revision" {
		t.Fatalf("first: %v", err)
	}
	if won == nil || publisher.count() != 1 {
		t.Fatalf("published %d records, want only the record of the write that won", publisher.count())
	}
	out, err := w.host(first, "reviewer", "reviewer").Handle(object{"op": "inspect"})
	if err != nil {
		t.Fatal(err)
	}
	activations, _ := out.(object)["state"].(object)["activations"].(object)
	event, _ := won.(string)
	stored, err := head(t, first).GetRaw(activations[event], lifecycle.Media("activation"))
	if err != nil || !bytes.Equal(publisher.records[0], stored) {
		t.Fatalf("the published record is not the stored record: %v", err)
	}
	state := head(t, first).State
	if len(state["events"].(array)) != 1 || len(state["outbox"].(object)) != 1 {
		t.Fatal("the losing activation left an event or outbox entry")
	}
}

// RunReopenExactState writes a state with edge-case keys and values, then
// changes it. reopen closes store and gives a new handle to the same data.
// The new handle must give the exact state at each cursor and the same
// history. foreign is a different, empty store: it must not know the
// cursors.
func RunReopenExactState(t *testing.T, store lifecycle.Store, reopen func() lifecycle.Store, foreign lifecycle.Store) {
	t.Helper()
	before := object{
		"nothing": nil, "": object{}, "a": object{"child": true}, "a-": object{},
		"\x00\x01~": array{array{}, object{}, lifecycle.Int{Text: "123456789012345678901"}, -0.25, nil},
		"positions": array{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11},
	}
	first, err := store.Transact("", "save", nil, func(v *lifecycle.View) (any, error) {
		for k, value := range before {
			v.State[k] = value
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	saved := head(t, store)
	second, err := store.Transact(first["cursor"], "edit", nil, func(v *lifecycle.View) (any, error) {
		delete(v.State, "nothing")
		delete(v.State, "\x00\x01~")
		v.State["a"] = 3
		v.State["a-"] = array{nil}
		v.State["positions"] = array{false}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	current := head(t, store)
	if _, ok := current.State["nothing"]; ok || !bytes.Equal(lifecycle.Encode(current.State["positions"]), lifecycle.Encode(array{false})) {
		t.Fatalf("edit did not remove old state: %s", lifecycle.Encode(current.State))
	}
	reopened := reopen()
	for _, want := range []*lifecycle.View{saved, current} {
		got, err := reopened.Read(want.Cursor)
		if err != nil || !bytes.Equal(lifecycle.Encode(got.State), lifecycle.Encode(want.State)) {
			t.Fatalf("reopen %s: %v", want.Cursor, err)
		}
		// A view owns its state: a change must not reach a later read.
		for k := range got.State {
			delete(got.State, k)
		}
	}
	again, err := reopened.Read(current.Cursor)
	if err != nil || !bytes.Equal(lifecycle.Encode(again.State), lifecycle.Encode(current.State)) {
		t.Fatalf("a change of a view reached the store: %v", err)
	}
	history, err := reopened.History(second["cursor"].(string))
	if err != nil || len(history) != 2 || history[0] != second["cursor"] || history[1] != first["cursor"] {
		t.Fatalf("history %v: %v", history, err)
	}
	if _, err := foreign.Read(second["cursor"]); Code(err) != "unknown_cursor" {
		t.Fatalf("foreign cursor: %v", err)
	}
}

// RunPublisherBeforeCommitFailure checks a commit that fails after the
// publisher succeeded. breakCommit makes each later commit of store fail
// after the commit steps ran, and repair undoes it. The Host must give
// store_error and keep no local state. A retry after repair must commit
// and publish the same record bytes again.
func RunPublisherBeforeCommitFailure(t *testing.T, store lifecycle.Store, breakCommit, repair func()) {
	t.Helper()
	w := newWorld(t)
	publisher := &recordPublisher{}
	w.publisher = publisher
	decision := w.decided(store)
	start := head(t, store)
	breakCommit()
	h := w.host(store, "reviewer", "reviewer")
	q := activation("activation", start.Cursor, decision)
	if _, err := h.Handle(q); Code(err) != "store_error" {
		t.Fatalf("commit failure: %v", err)
	}
	if publisher.count() != 1 || head(t, store).Cursor != start.Cursor {
		t.Fatal("expected an external publication and no local commit")
	}
	repair()
	got, err := h.Handle(q)
	if err != nil || got.(object)["reused"] != false || publisher.count() != 2 {
		t.Fatalf("retry after commit failure: %v %v", got, err)
	}
	if !bytes.Equal(publisher.records[0], publisher.records[1]) {
		t.Fatal("retry changed the publication bytes")
	}
}

// slowPublisher tells when it starts and returns only after a release.
type slowPublisher struct {
	started chan struct{}
	release chan struct{}
}

func (p *slowPublisher) Publish(ctx context.Context, record, signed []byte) error {
	p.started <- struct{}{}
	select {
	case <-p.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// RunPublisherHoldsRoot starts an activation with a slow publisher on store.
// While the publisher runs, it sends a competing write through other, a
// second handle of the same store, at the same root. check gets the error
// of that write and its time, and states the bound of the adapter: for
// example, a lock timeout or an immediate stale_revision. After the
// publisher returns, the activation must commit.
func RunPublisherHoldsRoot(t *testing.T, store, other lifecycle.Store, check func(t *testing.T, err error, elapsed time.Duration)) {
	t.Helper()
	w := newWorld(t)
	decision := w.decided(store)
	before := head(t, store).Cursor
	slow := &slowPublisher{started: make(chan struct{}, 1), release: make(chan struct{})}
	w.publisher, w.limit = slow, 4*time.Second
	h := w.host(store, "reviewer", "reviewer")
	done := make(chan error, 1)
	go func() {
		_, err := h.Handle(activation("activation", before, decision))
		done <- err
	}()
	deadline := time.NewTimer(6 * time.Second)
	defer deadline.Stop()
	select {
	case <-slow.started:
	case err := <-done:
		t.Fatalf("activation returned before publishing: %v", err)
	case <-deadline.C:
		t.Fatal("publisher did not start")
	}
	began := time.Now()
	_, err := other.Transact(before, "contender", nil, func(*lifecycle.View) (any, error) { return nil, nil })
	elapsed := time.Since(began)
	close(slow.release)
	check(t, err, elapsed)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("activation failed after the publisher returned: %v", err)
		}
	case <-deadline.C:
		t.Fatal("activation did not finish")
	}
	state := head(t, other).State
	if requests, _ := state["requests"].(object); requests["activation"] == nil || len(state["events"].(array)) != 1 {
		t.Fatal("the activation did not commit")
	}
}
