// Command content-service embeds the Go lifecycle Host for a content
// workflow and serves it to remote callers on the HTTP binding of wire
// protocol 1.5, and optionally on a Unix socket. It is an example: an
// application copies it and replaces the item runner, the policy text, the
// publisher and the store settings.
//
// Usage: content-service --config FILE
//
// The configuration file names the trusted host context, the store, the
// pinned CEL executable and the private files. The service checks each
// credential as the sidecar does (src/lifecycle-core/cmd/entelos-sidecar/
// AUTH.md): a signed claim of the issuer file on HTTP, and a token of the
// credentials file on the socket. GET /health gives the store kind, the
// signer key ID and the protocol versions, with no credential.
//
// When the service listens, it writes one JSON line to stdout:
// {"http":"<address>","status":"listening"}, with "socket" when it has one.
// On SIGINT or SIGTERM, it stops and exits with status 0.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
	"github.com/mohanraj00/entelos/src/lifecycle-core/protocol"
)

func main() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, signals))
}

// run starts the service and serves until stop gets a value or a server
// fails. It gives the exit status.
func run(args []string, stdout, stderr io.Writer, stop <-chan os.Signal) int {
	flags := flag.NewFlagSet("content-service", flag.ContinueOnError)
	flags.SetOutput(stderr)
	path := flags.String("config", "", "the configuration file")
	if err := flags.Parse(args); err != nil || *path == "" || flags.NArg() != 0 {
		fmt.Fprintln(stderr, "content-service: usage: content-service --config FILE")
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, "content-service:", err)
		return 1
	}
	c, err := loadConfig(*path)
	if err != nil {
		return fail(err)
	}
	host, store, keyID, err := openHost(c)
	if err != nil {
		return fail(err)
	}
	if closer, ok := store.(io.Closer); ok {
		defer closer.Close()
	}
	schemas, err := protocol.LoadSchemas(c.Schema)
	if err == nil {
		err = schemas.LoadApproval(protocol.ApprovalDir(c.Schema))
	}
	if err != nil {
		return fail(err)
	}
	adapter := protocol.NewAdapter(host, schemas)
	done := make(chan error, 2)
	ready := lifecycle.Object{"status": "listening"}

	l, loopback, err := protocol.ListenHTTP(c.HTTPListen, c.HTTPAllowRemote)
	if err != nil {
		return fail(err)
	}
	scope, _ := host.Context["scope"].(string)
	api, err := protocol.NewHTTPHandler(adapter, protocol.HTTPConfig{IssuerFile: c.IssuerFile, CredentialsFile: c.CredentialsFile,
		Loopback: loopback, Tenant: scope, Log: func(s string) { fmt.Fprintln(stderr, "content-service:", s) }})
	if err != nil {
		l.Close()
		return fail(err)
	}
	mux := http.NewServeMux()
	mux.Handle(protocol.HTTPPath, api)
	mux.Handle(HealthPath, newHealth(c.Store.Kind, keyID, adapter))
	server := protocol.NewHTTPServer(mux)
	defer server.Shutdown()
	go func() {
		if err := server.Serve(l); err != nil {
			done <- fmt.Errorf("http: %w", err)
		}
	}()
	ready["http"] = l.Addr().String()

	if c.Socket != "" {
		socket, err := protocol.NewCredentialServer(adapter, c.CredentialsFile)
		if err != nil {
			return fail(err)
		}
		listener, err := protocol.Listen(c.Socket)
		if err != nil {
			return fail(err)
		}
		defer socket.Shutdown(listener)
		go func() { done <- socket.Serve(listener) }()
		ready["socket"] = c.Socket
	}
	stdout.Write(lifecycle.Encode(ready))
	select {
	case <-stop:
		return 0
	case err := <-done:
		if err == nil {
			err = errors.New("a server stopped")
		}
		return fail(err)
	}
}

// openHost opens the store and makes the Host with the service runner, the
// signer and the stub publisher. The context must not contain actor or
// roles: each actor comes from a credential. It also gives the key ID of
// the signer.
func openHost(c *config) (*lifecycle.Host, lifecycle.Store, string, error) {
	raw, err := os.ReadFile(c.Context)
	if err != nil {
		return nil, nil, "", err
	}
	context, err := lifecycle.Decode(raw)
	if err != nil {
		return nil, nil, "", err
	}
	ctx, ok := context.(lifecycle.Object)
	if !ok {
		return nil, nil, "", fmt.Errorf("%s: the context is not a JSON object", c.Context)
	}
	for _, name := range []string{"actor", "roles"} {
		if _, has := ctx[name]; has {
			return nil, nil, "", fmt.Errorf("%s: the context must not contain %s; a credential gives it", c.Context, name)
		}
	}
	key, err := readPrivate(c.SigningKey, "signing key", 4096)
	if err != nil {
		return nil, nil, "", err
	}
	signer, err := lifecycle.NewSigner(key)
	if err != nil {
		return nil, nil, "", err
	}
	if err := os.MkdirAll(c.PublishDir, 0o700); err != nil {
		return nil, nil, "", err
	}
	rt, err := lifecycle.NewCELRuntime(c.Runtime, filepath.Join(c.Work, "tmp"))
	if err != nil {
		return nil, nil, "", err
	}
	store, err := openStore(c.Store)
	if err != nil {
		return nil, nil, "", err
	}
	runner := &serviceRunner{cel: &lifecycle.CELRunner{Runtime: rt}, items: &itemRunner{files: os.DirFS(c.Items)}}
	host, err := lifecycle.NewHostWithRunner(store, rt, runner, ctx)
	if err != nil {
		if closer, ok := store.(io.Closer); ok {
			closer.Close()
		}
		return nil, nil, "", err
	}
	host.SetSigner(signer)
	host.SetPublisher(dirPublisher{dir: c.PublishDir})
	return host, store, signer.KeyID(), nil
}
