package lifecycle

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

type volumeTestFS struct {
	fs.FS
	readDir func(string) ([]fs.DirEntry, error)
}

func (f volumeTestFS) ReadDir(name string) ([]fs.DirEntry, error) {
	return f.readDir(name)
}

type volumeTestEntry struct {
	fs.DirEntry
	path string
}

func (e volumeTestEntry) Info() (fs.FileInfo, error) {
	return os.Lstat(e.path)
}

func TestDirSizeSkipsDisappearingEntries(t *testing.T) {
	root := t.TempDir()
	kept := []byte("count these bytes")
	goneFile := filepath.Join(root, "gone-file")
	goneDir := filepath.Join(root, "gone-dir")
	if err := os.WriteFile(filepath.Join(root, "kept"), kept, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(goneFile, []byte("temporary"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(goneDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dir := os.DirFS(root)
	changing := volumeTestFS{FS: dir, readDir: func(name string) ([]fs.DirEntry, error) {
		entries, err := fs.ReadDir(dir, name)
		if err != nil || name != "." {
			return entries, err
		}
		// Keep the directory entries after removing their paths, as a walk
		// can see when Git cleans up temporary files.
		for _, path := range []string{goneFile, goneDir} {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}
		for i, entry := range entries {
			if entry.Name() == "gone-file" {
				// Force a fresh stat even if the filesystem cached the info.
				entries[i] = volumeTestEntry{DirEntry: entry, path: goneFile}
			}
		}
		return entries, nil
	}}
	got, err := dirSize(changing)
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(len(kept)); got != want {
		t.Errorf("dirSize = %d, want %d", got, want)
	}
}

func TestDirSizeFailsForMissingRoot(t *testing.T) {
	if _, err := dirSize(os.DirFS(filepath.Join(t.TempDir(), "missing"))); err == nil {
		t.Fatal("dirSize of a missing root gave no error")
	}
}
