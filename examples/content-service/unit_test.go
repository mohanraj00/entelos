package main

// The checks of the configuration file, the private files, the stub
// publisher and the health read. They need no CEL executable.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validConfig = `{"store":{"kind":"git","path":"s"},"context":"c","runtime":"r","work":"w","schema":"d","items":"i",
"http_listen":"127.0.0.1:0","issuer_file":"f","credentials_file":"t","signing_key":"k","publish_dir":"p"}`

func TestConfigRefusals(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"unknown field":  strings.Replace(validConfig, `"work"`, `"token":"x","work"`, 1),
		"second value":   validConfig + "{}",
		"missing field":  strings.Replace(validConfig, `"signing_key":"k",`, "", 1),
		"empty store":    strings.Replace(validConfig, `"kind":"git"`, `"kind":""`, 1),
		"not an object":  `[]`,
		"too large file": validConfig + strings.Repeat(" ", maxConfig),
	} {
		path := filepath.Join(dir, "config.json")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadConfig(path); err == nil {
			t.Errorf("%s: the configuration is accepted", name)
		}
	}
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(validConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := loadConfig(path); err != nil || c.Store.Kind != "git" || c.HTTPAllowRemote {
		t.Fatalf("valid configuration: %+v, %v", c, err)
	}
	if _, err := openStore(storeConfig{Kind: "unknown", Path: dir}); err == nil {
		t.Error("an unknown store kind is accepted")
	}
}

func TestPrivateFileRule(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readPrivate(path, "signing key", 2); err != nil {
		t.Fatalf("a private file is refused: %v", err)
	}
	if _, err := readPrivate(path, "signing key", 1); err == nil {
		t.Error("a file over the limit is accepted")
	}
	for _, mode := range []os.FileMode{0o640, 0o400, 0o644} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		if _, err := readPrivate(path, "signing key", 2); err == nil {
			t.Errorf("mode %o is accepted", mode)
		}
	}
	if _, err := readPrivate(filepath.Dir(path), "signing key", 2); err == nil {
		t.Error("a directory is accepted")
	}
}

func TestStubPublisher(t *testing.T) {
	dir := t.TempDir()
	p := dirPublisher{dir: dir}
	record, signed := []byte(`{"record":1}`), []byte(`{"signed":1}`)
	if err := p.Publish(context.Background(), record, signed); err != nil {
		t.Fatal(err)
	}
	// A retry of the same bytes succeeds.
	if err := p.Publish(context.Background(), record, signed); err != nil {
		t.Fatalf("retry: %v", err)
	}
	// Other bytes for the same record do not replace the first bytes.
	if err := p.Publish(context.Background(), record, []byte(`{"signed":2}`)); err == nil {
		t.Fatal("other bytes are accepted")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 1 {
		t.Fatalf("files %v", files)
	}
	if raw, _ := os.ReadFile(files[0]); string(raw) != string(signed) {
		t.Fatalf("published bytes %s", raw)
	}
	// A cancelled context writes nothing.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := p.Publish(ctx, []byte(`{"record":2}`), signed); err == nil {
		t.Fatal("a cancelled publish is accepted")
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 1 {
		t.Fatalf("files after a cancelled publish %v", files)
	}
}

func TestHealthMethods(t *testing.T) {
	h := &health{body: []byte(`{"status":"ok"}`)}
	for method, want := range map[string]int{http.MethodGet: 200, http.MethodHead: 200, http.MethodPost: 405, http.MethodPut: 405} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, HealthPath, nil))
		if w.Code != want {
			t.Errorf("%s: status %d, want %d", method, w.Code, want)
		}
	}
}
