package storetest

// Store-neutral Host cases. Each case uses a Host with a signer and a
// publisher, so the store must run the commit steps of each view (it embeds
// lifecycle.CommitSteps, or it is a store of the lifecycle package).

import (
	"bytes"
	"context"
	"fmt"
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

// RunCommitInterrupted starts an activation with a publisher on store. The
// publisher calls interrupt, then succeeds. interrupt makes the commit of
// that write fail, for example by a stop of its database connection. The
// Host must give the fault code want and keep no local state. A retry of
// the same request must then commit.
func RunCommitInterrupted(t *testing.T, store lifecycle.Store, interrupt func(), want string) {
	t.Helper()
	w := newWorld(t)
	decision := w.decided(store)
	start := head(t, store)
	calls := 0
	w.publisher = publisherFunc(func() error {
		calls++
		if calls == 1 {
			interrupt()
		}
		return nil
	})
	h := w.host(store, "reviewer", "reviewer")
	q := activation("activation", start.Cursor, decision)
	if _, err := h.Handle(q); Code(err) != want {
		t.Fatalf("interrupted commit: got %v, want %s", err, want)
	}
	if head(t, store).Cursor != start.Cursor {
		t.Fatal("the interrupted write was committed")
	}
	got, err := h.Handle(q)
	if err != nil || got.(object)["reused"] != false || calls != 2 {
		t.Fatalf("retry after the interrupt: %v %v", got, err)
	}
	if head(t, store).Cursor == start.Cursor {
		t.Fatal("the retry did not commit")
	}
}

type publisherFunc func() error

func (f publisherFunc) Publish(ctx context.Context, record, signed []byte) error { return f() }

// RunLifecyclePath runs the lifecycle path with the fixture runner: source,
// plan, propose, qualify, decide, activate, load, invoke, then the reads
// receipt, resolve, inspect, decision_events and replay. Each request
// uses a new store handle from open, as a new process does. An inspect at
// an early cursor after the later writes must give the state that inspect
// gave at that cursor before them.
func RunLifecyclePath(t *testing.T, open func() lifecycle.Store) {
	t.Helper()
	w := newWorld(t)
	do := func(actor, role string, q object) object {
		t.Helper()
		store := open()
		if !lifecycle.Reads[q["op"].(string)] {
			w.keys++
			q["expected_revision"] = head(t, store).Cursor
			q["request_key"] = fmt.Sprintf("%s-%d", q["op"], w.keys)
		}
		out, err := w.host(store, actor, role).Handle(q)
		if err != nil {
			t.Fatalf("%s: %v", q["op"], err)
		}
		return out.(object)
	}
	result := func(out object) object { return out["result"].(object) }
	source := result(do("reviewer", "reviewer", with(window, object{"op": "source", "text": "visible rule", "reason": "first", "supersedes": array{}})))["source_ref"]
	plan := result(do("reviewer", "reviewer", object{"op": "plan", "source_ref": source, "cases": array{object{"name": "one"}},
		"origin": "independent", "supersedes": array{}}))["plan_ref"]
	proposal := result(do("author", "author", with(window, object{"op": "propose", "base_snapshot": "", "source_ref": source,
		"bundle": object{"manifest": manifest("pass"), "environment": "{}", "source": "pass", "fixed": "{}"}, "reason": "first"})))
	report := result(do("fixture-runner", "runner", object{"op": "qualify", "snapshot_ref": proposal["snapshot_ref"], "plan_ref": plan}))["report_ref"]
	decision := result(do("reviewer", "reviewer", object{"op": "decide", "report_ref": report, "reason": "fixture verdict"}))["decision_ref"]
	early := head(t, open()).Cursor
	before := lifecycle.Encode(do("reviewer", "reviewer", object{"op": "inspect", "cursor": early}))
	do("reviewer", "reviewer", object{"op": "activate", "decision_ref": decision, "targets": array{}})
	do("worker", "worker", object{"op": "load", "function": ruleFunction, "date": "2026-11-15"})
	receipt := result(do("caller", "caller", with(invokeFields(1), object{"op": "invoke"})))["receipt_ref"]
	do("caller", "caller", with(invokeFields(2), object{"op": "invoke"}))
	got := do("reader", "reader", object{"op": "receipt", "receipt_ref": receipt})
	if receipt == nil || got["mode"] != "invoke" || got["function"] != ruleFunction {
		t.Errorf("receipt read: %s", lifecycle.Encode(got))
	}
	do("reader", "reader", object{"op": "resolve", "function": ruleFunction, "date": "2026-11-15"})
	do("events", "event_reader", object{"op": "decision_events", "limit": lifecycle.Int{Text: "16"}})
	do("reader", "reader", object{"op": "replay", "receipt_ref": receipt, "reason": "check"})
	if after := lifecycle.Encode(do("reviewer", "reviewer", object{"op": "inspect", "cursor": early})); !bytes.Equal(after, before) {
		t.Fatalf("inspect at an early cursor changed after later writes:\n%s\n%s", before, after)
	}
	state := head(t, open()).State
	if len(state["receipts"].(array)) < 2 || len(state["events"].(array)) != 1 {
		t.Fatalf("the path did not record its receipts and its event: %s", lifecycle.Encode(state))
	}
}
