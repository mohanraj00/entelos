package lifecycle

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Each test runs on both adapters of the storage port.
func eachStore(t *testing.T, test func(t *testing.T, s Store)) {
	t.Run("git", func(t *testing.T) {
		s, err := OpenGitStore(filepath.Join(t.TempDir(), "state.git"))
		if err != nil {
			t.Fatal(err)
		}
		test(t, s)
	})
	t.Run("memory", func(t *testing.T) { test(t, NewMemoryStore()) })
}

func code(err error) string {
	var f *Fault
	if errors.As(err, &f) {
		return f.Code
	}
	if err == nil {
		return ""
	}
	return "error:" + err.Error()
}

func root(t *testing.T, s Store) *View {
	t.Helper()
	v, err := s.Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// write stores one record under a state field and gives the new cursor.
func write(t *testing.T, s Store, expected, key, value string) string {
	t.Helper()
	r, err := s.Transact(expected, key, Object{"value": value}, func(v *View) (any, error) {
		v.State["heads"].(Object)[key] = v.Put("source", Object{"value": value})
		return value, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return r["cursor"].(string)
}

// interrupt makes the next publication fail. lost is true if the root moves
// first (a stale writer); otherwise the failure is a storage failure.
func interrupt(t *testing.T, s Store, fail error) {
	switch s := s.(type) {
	case *GitStore:
		s.Hook = func(g *GitStore, args []string, data []byte) (GitResult, error) {
			if args[0] == "update-ref" {
				g.Hook = nil
				if fail != nil {
					return GitResult{}, fail
				}
				return GitResult{Code: 1, Stderr: []byte("disk full")}, nil
			}
			return g.RunGit(args, data)
		}
	case *MemoryStore:
		s.BeforePublish = func() error {
			s.BeforePublish = nil
			if fail != nil {
				return fail
			}
			return NewFault("store_error", "disk full", "store")
		}
	}
}

func TestInterruptionBeforePublicationThenRecovery(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		first := write(t, s, "", "a", "1")
		interrupt(t, s, NewFault("store_error", "process stopped", "store"))
		if _, err := s.Transact(first, "b", Object{"value": "2"}, func(*View) (any, error) { return "2", nil }); code(err) != "store_error" {
			t.Fatalf("got %v", err)
		}
		if root(t, s).Cursor != first {
			t.Fatal("an interrupted write was published")
		}
		write(t, s, first, "b", "2")
	})
}

// The root CAS succeeds, but the reply is lost. A retry with the old
// expected revision, after a later write, gives the original cursor and
// result without a second apply. Another payload with the key is refused.
func TestLostReplyRetryGivesTheOriginalResult(t *testing.T) {
	s, err := OpenGitStore(filepath.Join(t.TempDir(), "state.git"))
	if err != nil {
		t.Fatal(err)
	}
	s.Hook = func(g *GitStore, args []string, data []byte) (GitResult, error) {
		result, err := g.RunGit(args, data)
		if args[0] == "update-ref" && err == nil && result.Code == 0 {
			g.Hook = nil
			return GitResult{}, NewFault("simulated_reply_loss", "injected after a successful CAS", "store")
		}
		return result, err
	}
	payload := Object{"op": "test-marker"}
	stage := func(v *View) (any, error) {
		return Object{"marker": v.Put("test-marker", Object{"note": "committed before reply loss"})}, nil
	}
	if _, err := s.Transact("", "reply-lost", payload, stage); code(err) != "simulated_reply_loss" {
		t.Fatalf("got %v", err)
	}
	accepted := root(t, s).Cursor
	if accepted == "" {
		t.Fatal("the CAS did not publish")
	}
	if _, err := s.Transact(accepted, "later", Object{"op": "later"}, func(*View) (any, error) { return Object{"later": "accepted"}, nil }); err != nil {
		t.Fatal(err)
	}
	retry, err := s.Transact("", "reply-lost", payload, func(*View) (any, error) {
		t.Fatal("the retry applied the command twice")
		return nil, nil
	})
	if err != nil || retry["reused"] != true || retry["cursor"] != accepted {
		t.Fatalf("retry: %v %v", retry, err)
	}
	if _, err := s.Transact(accepted, "reply-lost", Object{"op": "different"}, stage); code(err) != "idempotency_conflict" {
		t.Fatalf("conflict: %v", err)
	}
}

func TestStorageFailureIsNotAStaleWriter(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		first := write(t, s, "", "a", "1")
		interrupt(t, s, nil)
		_, err := s.Transact(first, "b", Object{}, func(*View) (any, error) { return nil, nil })
		if code(err) != "store_error" || root(t, s).Cursor != first {
			t.Fatalf("got %v", err)
		}
	})
}

func TestGitEnvironmentCannotRedirectObjects(t *testing.T) {
	elsewhere := t.TempDir()
	t.Setenv("GIT_OBJECT_DIRECTORY", elsewhere)
	t.Setenv("GIT_DIR", elsewhere)
	s, err := OpenGitStore(filepath.Join(t.TempDir(), "state.git"))
	if err != nil {
		t.Fatal(err)
	}
	first := write(t, s, "", "a", "1")
	entries, _ := os.ReadDir(elsewhere)
	if len(entries) != 0 {
		t.Fatalf("objects went to %s", elsewhere)
	}
	if _, err := s.Git(nil, "cat-file", "-e", first); err != nil {
		t.Fatal(err)
	}
}

func TestGitStoreRefusesANonBareRepository(t *testing.T) {
	work := filepath.Join(t.TempDir(), "work")
	if out, err := exec.Command("git", "init", "-q", work).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	if _, err := OpenGitStore(filepath.Join(work, ".git")); code(err) != "invalid_store" {
		t.Fatalf("got %v", err)
	}
}

// A caller that changes the bytes of a read does not change the store.
func TestReadBytesAreACopy(t *testing.T) {
	eachStore(t, func(t *testing.T, s Store) {
		write(t, s, "", "a", "1")
		view := root(t, s)
		ref := view.State["heads"].(Object)["a"]
		raw, err := view.GetRaw(ref, "")
		if err != nil {
			t.Fatal(err)
		}
		for i := range raw {
			raw[i] = 'X'
		}
		if got, err := root(t, s).Get(ref, "source"); err != nil || got["value"] != "1" {
			t.Fatalf("a changed read buffer changed the store: %v %v", got, err)
		}
		pending := root(t, s)
		staged := pending.PutRaw("text/plain", []byte("abc"))
		first, _ := pending.GetRaw(staged, "text/plain")
		first[0] = 'X'
		if again, err := pending.GetRaw(staged, "text/plain"); err != nil || string(again) != "abc" {
			t.Fatalf("a changed read buffer changed staged content: %q %v", again, err)
		}
	})
}

// A history root without a requests object is a store fault, not a panic.
func TestReuseRefusesAHistoryRootWithoutRequests(t *testing.T) {
	s := NewMemoryStore()
	commit := func(id, parent string, state Object) {
		body := Envelope(Media("state"), Encode(state))
		s.objects[ContentRef(body)] = body
		s.commits[id] = memoryCommit{parent: parent, entries: map[string]string{"state.json": ContentRef(body)}}
		s.root = id
	}
	broken := EmptyState()
	delete(broken, "requests")
	commit("c1", "", broken)
	current := EmptyState()
	current["requests"] = Object{"a": Object{"payload_ref": requestDigest(Object{}), "result": nil}}
	commit("c2", "c1", current)
	if _, err := s.Transact("", "a", Object{}, nil); code(err) != "invalid_store" {
		t.Fatalf("got %v", err)
	}
}

// A media type that is not UTF-8 is a request error. The Host maps it to
// invalid_request.
func TestNonUTF8MediaTypeFollowsTheReference(t *testing.T) {
	view := root(t, NewMemoryStore())
	ref := view.PutRaw("\xff", []byte("x"))
	if _, err := view.GetRaw(ref, "text/plain"); err == nil {
		t.Fatal("no error")
	} else if _, ok := err.(*requestError); !ok {
		t.Fatalf("got %T %v", err, err)
	}
}
