package storetest

import (
	"strings"
	"testing"
	"time"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

// A harness abort keeps the mismatches that came before it.
func TestVectorAbortKeepsEarlierMismatches(t *testing.T) {
	got := runVector(lifecycle.NewMemoryStore(), object{"steps": array{
		object{"op": "read", "expect": object{"cursor": "not-empty"}},
		object{"op": "unknown", "expect": object{}},
	}})
	if len(got) != 2 || !strings.HasPrefix(got[0], "steps[0].cursor") || !strings.HasPrefix(got[1], "harness:") {
		t.Fatalf("got %q", got)
	}
}

// A short volume run on the memory store gives one row for each point and
// each phase, and the writers of the second phase retry stale writes.
func TestVolumeRunOnMemory(t *testing.T) {
	stores := map[string]*lifecycle.MemoryStore{}
	points := RunVolume(t, VolumeConfig{
		Points: []int{10, 40},
		Phases: []int{1, 4},
		Open: func(t testing.TB, name string) lifecycle.Store {
			if stores[name] == nil {
				stores[name] = lifecycle.NewMemoryStore()
			}
			return stores[name]
		},
		Limit: 10 * time.Second,
	})
	if len(points) != 4 {
		t.Fatalf("got %d points, want 4", len(points))
	}
	for i, p := range points {
		writers := []int{1, 1, 4, 4}[i]
		records := []int{10, 40, 10, 40}[i]
		if p.Writers != writers || p.Records != records || p.WriteP95 <= 0 || p.FirstRetry <= 0 {
			t.Errorf("point %d: %+v", i, p)
		}
		if writers == 1 && p.Retries != 0 {
			t.Errorf("one writer retried: %+v", p)
		}
	}
	for name, s := range stores {
		view, err := s.Read(nil)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(view.State["receipts"].(array)); n != 40 {
			t.Errorf("%s has %d receipts, want 40", name, n)
		}
	}
}
