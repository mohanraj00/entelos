//go:build entelos_sqlite

package lifecycle

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openSQLiteTest(t *testing.T, path string) *SQLiteStore {
	t.Helper()
	store, err := OpenSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	return store
}

func TestSQLiteStoragePortVectors(t *testing.T) {
	for _, vector := range storageVectors(t) {
		t.Run(vector["id"].(string), func(t *testing.T) {
			store := openSQLiteTest(t, filepath.Join(t.TempDir(), "state.db"))
			for _, mismatch := range runVector(store, vector) {
				t.Error(mismatch)
			}
		})
	}
}

func TestSQLiteLifecycleScenario(t *testing.T) {
	run := requireScenario(t)
	driver, err := newScenarioDriver(filepath.Join(run.dir, "sqlite"), run.binary, run.driver.fixture)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(driver.work, "state.db")
	driver.openStore = func() (Store, func(), error) {
		store, err := OpenSQLiteStore(path)
		return store, func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		}, err
	}
	_, err = driver.demonstrate(os.Getenv("LIFECYCLE_CEL_BUNDLE"))
	if err != nil {
		t.Fatal(err)
	}
	if len(driver.trace) != len(run.driver.trace) || len(driver.checks) != len(run.driver.checks) {
		t.Fatal("the SQLite run did not complete the lifecycle scenario")
	}
}

type sqliteActivationRace struct {
	*SQLiteStore
	beforePublish func()
}

func (s *sqliteActivationRace) Transact(expected, key, payload any, apply func(*View) (any, error)) (Object, error) {
	return s.SQLiteStore.Transact(expected, key, payload, func(v *View) (any, error) {
		result, err := apply(v)
		if key == "activate-first" {
			s.beforePublish()
		}
		return result, err
	})
}

func TestSQLiteActivationRace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	store := openSQLiteTest(t, path)
	other := openSQLiteTest(t, path)
	wrapper := &sqliteActivationRace{SQLiteStore: store}
	w, publisher := raceWorld(t, wrapper)
	raceActivations(t, w, publisher, func(second func()) {
		wrapper.beforePublish = func() {
			w.store = other
			defer func() { w.store = wrapper }()
			second()
		}
	})
	head := root(t, store)
	if len(head.State["events"].(Array)) != 1 || len(head.State["outbox"].(Object)) != 1 {
		t.Fatal("the losing activation left an event or outbox entry")
	}
}

func TestSQLiteReopensExactState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state ?#.db")
	store := openSQLiteTest(t, path)
	before := Object{
		"schema": nil, "": Object{}, "a": Object{"child": true}, "a-": Object{},
		"\x00\x01~": Array{Array{}, Object{}, Int{"123456789012345678901"}, -0.25, nil},
		"positions": Array{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11},
	}
	first, err := store.Transact("", "save", nil, func(v *View) (any, error) {
		for k, value := range before {
			v.State[k] = value
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	saved := root(t, store)
	second, err := store.Transact(first["cursor"], "edit", nil, func(v *View) (any, error) {
		delete(v.State, "schema")
		delete(v.State, "\x00\x01~")
		v.State["a"] = 3
		v.State["a-"] = Array{nil}
		v.State["positions"] = Array{false}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	current := root(t, store)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openSQLiteTest(t, path)
	for _, want := range []*View{saved, current} {
		got, err := reopened.Read(want.Cursor)
		if err != nil || !bytes.Equal(Encode(got.State), Encode(want.State)) {
			t.Fatalf("reopen %s: %v", want.Cursor, err)
		}
		for k := range got.State {
			delete(got.State, k)
		}
	}
	if _, ok := current.State["schema"]; ok || !equal(current.State["positions"], Array{false}) {
		t.Fatalf("edit did not remove old state: %s", Encode(current.State))
	}
	history, err := reopened.History(second["cursor"].(string))
	if err != nil || len(history) != 2 || history[0] != second["cursor"] || history[1] != first["cursor"] {
		t.Fatalf("history %v: %v", history, err)
	}
	foreign := openSQLiteTest(t, filepath.Join(t.TempDir(), "other.db"))
	if _, err := foreign.Read(second["cursor"]); code(err) != "unknown_cursor" {
		t.Fatalf("foreign cursor: %v", err)
	}
}

func TestSQLitePublisherHoldsWriteLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	store := openSQLiteTest(t, path)
	other := openSQLiteTest(t, path)
	w, _ := raceWorld(t, store)
	_, decision := w.decided("pass")
	before := root(t, store).Cursor
	slow := &slowPublisher{release: make(chan struct{}, 1), calls: make(chan slowCall, 1), late: make(chan struct{})}
	defer close(slow.release)
	w.publisher, w.publishTimeout = slow, 4*time.Second
	h := w.host("reviewer", "reviewer", w.runner)
	q := Object{"op": "activate", "expected_revision": before, "request_key": "activation", "decision_ref": decision, "targets": Array{}}

	done := make(chan error, 1)
	go func() {
		_, err := h.Handle(q)
		done <- err
	}()
	deadline := time.NewTimer(6 * time.Second)
	defer deadline.Stop()
	select {
	case <-slow.calls:
	case err := <-done:
		t.Fatalf("activation returned before publishing: %v", err)
	case <-deadline.C:
		t.Fatal("publisher did not start")
	}

	began := time.Now()
	_, err := other.Transact(before, "contender", nil, func(*View) (any, error) { return nil, nil })
	elapsed := time.Since(began)
	slow.release <- struct{}{}
	// SQLite can end the busy wait a little before the nominal timeout, so accept half of it.
	busyWait := time.Duration(sqliteBusyMS/2) * time.Millisecond
	if fault, ok := err.(*Fault); !ok || fault.Code != "store_error" || fault.Message != sqliteLockWait || elapsed < busyWait {
		t.Errorf("competing write took %s, want a lock timeout after %s: %v", elapsed, busyWait, err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("activation failed after the publisher returned: %v", err)
		}
	case <-deadline.C:
		t.Fatal("activation did not finish")
	}
	head := root(t, other)
	if head.Cursor == before || item(item(head.State, "requests"), "activation") == nil || len(head.State["events"].(Array)) != 1 {
		t.Fatal("the activation did not commit")
	}
}

// A publisher that gives no answer holds the write lock only until the
// publish timeout. Then the Host stops the write with publish_timeout, the
// store commits nothing and a second writer gets the lock.
func TestSQLitePublishTimeoutFreesWriteLock(t *testing.T) {
	for _, obey := range []bool{true, false} {
		t.Run(map[bool]string{true: "obeys-the-context", false: "ignores-the-context"}[obey], func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.db")
			store := openSQLiteTest(t, path)
			other := openSQLiteTest(t, path)
			w, _ := raceWorld(t, store)
			_, decision := w.decided("pass")
			before := root(t, store).Cursor
			slow := &slowPublisher{obey: obey, release: make(chan struct{}), calls: make(chan slowCall, 1), late: make(chan struct{})}
			defer close(slow.release)
			w.publisher, w.publishTimeout = slow, 200*time.Millisecond
			q := Object{"op": "activate", "expected_revision": before, "request_key": "activation", "decision_ref": decision, "targets": Array{}}
			_, err := w.host("reviewer", "reviewer", w.runner).Handle(q)
			if f, ok := err.(*Fault); !ok || f.Code != "publish_timeout" || f.Stage != "publish" {
				t.Fatalf("got %v, want publish_timeout", err)
			}
			<-slow.calls
			if root(t, other).Cursor != before {
				t.Fatal("a publish after the time limit changed the store")
			}
			if _, err := other.Transact(before, "contender", nil, func(*View) (any, error) { return nil, nil }); err != nil {
				t.Fatalf("second writer after the publish timeout: %v", err)
			}
		})
	}
}

func TestSQLitePublisherSuccessBeforeCommitFailure(t *testing.T) {
	store := openSQLiteTest(t, filepath.Join(t.TempDir(), "state.db"))
	w, publisher := raceWorld(t, store)
	_, decision := w.decided("pass")
	start := root(t, store)
	if _, err := store.db.Exec(`CREATE TABLE broken (
		revision INTEGER REFERENCES revisions(seq) DEFERRABLE INITIALLY DEFERRED);
		CREATE TRIGGER fail_commit AFTER INSERT ON requests
		BEGIN INSERT INTO broken VALUES (-1); END;`); err != nil {
		t.Fatal(err)
	}
	h := w.host("reviewer", "reviewer", w.runner)
	q := Object{"op": "activate", "request_key": "activation", "expected_revision": start.Cursor, "decision_ref": decision, "targets": Array{}}
	if _, err := h.Handle(q); code(err) != "store_error" {
		t.Fatalf("commit failure: %v", err)
	}
	if len(publisher.records) != 1 || root(t, store).Cursor != start.Cursor {
		t.Fatal("expected an external publication and no local commit")
	}
	if _, err := store.db.Exec("DROP TRIGGER fail_commit"); err != nil {
		t.Fatal(err)
	}
	got, err := h.Handle(q)
	if err != nil || got.(Object)["reused"] != false || len(publisher.records) != 2 {
		t.Fatalf("retry after commit failure: %v %v", got, err)
	}
	if !bytes.Equal(publisher.records[0], publisher.records[1]) {
		t.Fatal("retry changed the publication bytes")
	}
}

const sqliteProcessMime = "text/plain"

func sqliteProcessApply(v *View) (any, error) {
	v.State["child"] = true
	return v.PutRaw(sqliteProcessMime, []byte("child data")), nil
}

// TestSQLiteProcessHelper runs as a separate test process. It pauses on a
// known side of COMMIT, so the parent can kill it without a timing guess.
func TestSQLiteProcessHelper(t *testing.T) {
	path := os.Getenv("ENTELOS_SQLITE_CHILD_STORE")
	if path == "" {
		t.Skip("used by the SQLite process test")
	}
	store := openSQLiteTest(t, path)
	waitForKill := func() {
		fmt.Println("child-ready")
		time.Sleep(time.Hour)
	}
	_, err := store.Transact(os.Getenv("ENTELOS_SQLITE_CHILD_CURSOR"), "child", nil, func(v *View) (any, error) {
		if os.Getenv("ENTELOS_SQLITE_CHILD_PHASE") == "before" {
			v.beforeCommit(func() error { waitForKill(); return nil })
		}
		return sqliteProcessApply(v)
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForKill()
}

func TestSQLiteRecoversAfterProcessKill(t *testing.T) {
	for _, phase := range []string{"before", "after"} {
		t.Run(phase, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "crash.db")
			store := openSQLiteTest(t, path)
			var savedRef string
			_, err := store.Transact("", "initial", nil, func(v *View) (any, error) {
				savedRef = v.PutRaw(sqliteProcessMime, []byte("initial"))
				return nil, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			pinned := root(t, store)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			testBin, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			child := exec.CommandContext(ctx, testBin, "-test.run=^TestSQLiteProcessHelper$")
			child.Env = append(os.Environ(), "ENTELOS_SQLITE_CHILD_STORE="+path,
				"ENTELOS_SQLITE_CHILD_CURSOR="+pinned.Cursor, "ENTELOS_SQLITE_CHILD_PHASE="+phase)
			stdout, err := child.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			child.Stderr = os.Stderr
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			ended := false
			defer func() {
				if !ended {
					child.Process.Kill()
					child.Wait()
				}
			}()
			line, err := bufio.NewReader(stdout).ReadString('\n')
			if err != nil || strings.TrimSpace(line) != "child-ready" {
				t.Fatalf("child did not reach %s COMMIT: %q %v", phase, line, err)
			}
			if phase == "before" {
				began := time.Now()
				_, err := store.Transact(pinned.Cursor, "contender", nil, func(v *View) (any, error) { return nil, nil })
				elapsed := time.Since(began)
				if fault, ok := err.(*Fault); !ok || fault.Code != "store_error" || fault.Message != sqliteLockWait ||
					elapsed < time.Duration(sqliteBusyMS/2)*time.Millisecond || elapsed > 10*time.Second {
					t.Fatalf("competing write took %s: %v", elapsed, err)
				}
				if root(t, store).Cursor != pinned.Cursor {
					t.Fatal("reader saw the uncommitted child write")
				}
			}
			if err := child.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			child.Wait()
			ended = true

			reopened := openSQLiteTest(t, path)
			head := root(t, reopened)
			committed := phase == "after"
			childRef := ContentRef(Envelope(sqliteProcessMime, []byte("child data")))
			if (head.Cursor != pinned.Cursor) != committed || (head.State["child"] == true) != committed {
				t.Fatal("reopen disagrees with the side of COMMIT where the child died")
			}
			if _, err := head.GetRaw(childRef, sqliteProcessMime); (err == nil) != committed {
				t.Fatalf("child content visibility: %v", err)
			}
			got, err := reopened.Transact(pinned.Cursor, "child", nil, sqliteProcessApply)
			if err != nil || got["reused"] != committed || got["result"] != childRef ||
				committed && got["cursor"] != head.Cursor {
				t.Fatalf("retry: %v %v", got, err)
			}
			if _, err := pinned.GetRaw(childRef, ""); code(err) != "artifact_unavailable" {
				t.Fatalf("pinned read saw future content: %v", err)
			}
			if raw, err := pinned.GetRaw(savedRef, sqliteProcessMime); err != nil || string(raw) != "initial" {
				t.Fatalf("pinned initial content: %q %v", raw, err)
			}
		})
	}
}
