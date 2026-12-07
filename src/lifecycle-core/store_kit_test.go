package lifecycle_test

// The storage port test kit on the Git and memory stores.

import (
	"path/filepath"
	"testing"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
	"github.com/mohanraj00/entelos/src/lifecycle-core/storetest"
)

const vectorDir = "../cel-lifecycle/conformance/storage"

func openGit(t *testing.T, path string) *lifecycle.GitStore {
	t.Helper()
	store, err := lifecycle.OpenGitStore(path)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func newGit(t *testing.T) lifecycle.Store {
	return openGit(t, filepath.Join(t.TempDir(), "state.git"))
}

func newMemory(*testing.T) lifecycle.Store { return lifecycle.NewMemoryStore() }

func TestStoragePortVectors(t *testing.T) {
	t.Run("git", func(t *testing.T) { storetest.RunVectors(t, vectorDir, newGit) })
	t.Run("memory", func(t *testing.T) { storetest.RunVectors(t, vectorDir, newMemory) })
}

func TestStoragePortCases(t *testing.T) {
	t.Run("git", func(t *testing.T) {
		storetest.RunPort(t, func(t *testing.T) (lifecycle.Store, func() lifecycle.Store) {
			path := filepath.Join(t.TempDir(), "state.git")
			reopen := func() lifecycle.Store { return openGit(t, path) }
			return reopen(), reopen
		})
	})
	t.Run("memory", func(t *testing.T) {
		storetest.RunPort(t, func(t *testing.T) (lifecycle.Store, func() lifecycle.Store) {
			s := newMemory(t)
			return s, func() lifecycle.Store { return s }
		})
	})
}

func TestStoreActivationRace(t *testing.T) {
	t.Run("git", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "state.git")
		storetest.RunActivationRace(t, openGit(t, path), openGit(t, path))
	})
	t.Run("memory", func(t *testing.T) {
		store := lifecycle.NewMemoryStore()
		storetest.RunActivationRace(t, store, store)
	})
}

func TestStoreReopensExactState(t *testing.T) {
	t.Run("git", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "state.git")
		reopen := func() lifecycle.Store { return openGit(t, path) }
		storetest.RunReopenExactState(t, openGit(t, path), reopen, newGit(t))
	})
	t.Run("memory", func(t *testing.T) {
		store := lifecycle.NewMemoryStore()
		storetest.RunReopenExactState(t, store, func() lifecycle.Store { return store }, lifecycle.NewMemoryStore())
	})
}

func TestStoreLifecyclePath(t *testing.T) {
	t.Run("git", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "state.git")
		storetest.RunLifecyclePath(t, func() lifecycle.Store { return openGit(t, path) })
	})
	t.Run("memory", func(t *testing.T) {
		store := lifecycle.NewMemoryStore()
		storetest.RunLifecyclePath(t, func() lifecycle.Store { return store })
	})
}
