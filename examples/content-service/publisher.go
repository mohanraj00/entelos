package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// dirPublisher is the stub publisher. It writes each signed activation
// record and each signed suspension record to one file in a directory. The
// file name is the SHA-256 of the record bytes. A retry of the same bytes
// succeeds. Other bytes for an existing name refuse the write. An
// application replaces it with a publisher for its own target.
type dirPublisher struct{ dir string }

func (p dirPublisher) Publish(ctx context.Context, record, signed []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	sum := sha256.Sum256(record)
	name := filepath.Join(p.dir, hex.EncodeToString(sum[:])+".json")
	same := func() error {
		old, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if !bytes.Equal(old, signed) {
			return fmt.Errorf("publish: %s has other bytes", filepath.Base(name))
		}
		return nil
	}
	if err := same(); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(p.dir, ".publish-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(signed); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A link does not replace an existing name. Thus two writes for one
	// name cannot replace each other's bytes.
	if err := os.Link(tmp.Name(), name); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return same()
		}
		return err
	}
	return nil
}
