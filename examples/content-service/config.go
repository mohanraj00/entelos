package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"syscall"
)

// maxConfig is more than the largest valid configuration file.
const maxConfig = 64 << 10

// config is the configuration file of the service. It names files and
// addresses. It holds no secret: each secret is a separate private file,
// for example a mounted secret.
type config struct {
	// Store selects the store adapter and its location.
	Store storeConfig `json:"store"`
	// Context is the trusted host context file. A request cannot supply it.
	Context string `json:"context"`
	// Runtime is the pinned CEL executable. Work is its work directory.
	Runtime string `json:"runtime"`
	Work    string `json:"work"`
	// Schema is the src/protocol/schema directory.
	Schema string `json:"schema"`
	// Items is the directory of the item files that the item runner reads.
	Items string `json:"items"`
	// Socket is the optional Unix socket path.
	Socket string `json:"socket"`
	// HTTPListen is the IP literal and port of the HTTP binding.
	HTTPListen      string `json:"http_listen"`
	HTTPAllowRemote bool   `json:"http_allow_remote"`
	// The private files: the issuer of signed claims, the principals with
	// their token digests, and the signing key.
	IssuerFile      string `json:"issuer_file"`
	CredentialsFile string `json:"credentials_file"`
	SigningKey      string `json:"signing_key"`
	// PublishDir is the directory of the stub publisher.
	PublishDir string `json:"publish_dir"`
}

type storeConfig struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
}

// loadConfig reads and checks a configuration file. An unknown field, a
// missing field or a second JSON value refuses the file.
func loadConfig(path string) (*config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxConfig+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxConfig {
		return nil, fmt.Errorf("%s: the configuration file is larger than %d bytes", path, maxConfig)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var c config
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("%s: the configuration file has more than one JSON value", path)
	}
	required := map[string]string{"store.kind": c.Store.Kind, "store.path": c.Store.Path, "context": c.Context, "runtime": c.Runtime,
		"work": c.Work, "schema": c.Schema, "items": c.Items, "http_listen": c.HTTPListen, "issuer_file": c.IssuerFile,
		"credentials_file": c.CredentialsFile, "signing_key": c.SigningKey, "publish_dir": c.PublishDir}
	for _, name := range []string{"store.kind", "store.path", "context", "runtime", "work", "schema", "items", "http_listen",
		"issuer_file", "credentials_file", "signing_key", "publish_dir"} {
		if required[name] == "" {
			return nil, fmt.Errorf("%s: the field %s is required", path, name)
		}
	}
	return &c, nil
}

// readPrivate reads a private file with limit bytes or fewer. It applies the
// rule of the sidecar (AUTH.md): a regular file with mode 0600, owned by the
// user of this process.
func readPrivate(path, what string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !ok || int(st.Uid) != os.Geteuid() || info.Mode().Perm() != 0o600 {
		return nil, fmt.Errorf("%s: the %s must be a regular file with mode 0600, owned by the user of this process", path, what)
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("%s: the %s is larger than %d bytes", path, what, limit)
	}
	return raw, nil
}
