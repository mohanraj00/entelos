package main

// The image starts with mounted files only (#285). The test runs the image
// of CONTENT_SERVICE_IMAGE with a read-only root file system, no
// capabilities and a user that is not root, one time for each store kind. It reads the health and writes
// one source over HTTP with a signed claim. It skips without the variable.

import (
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestImageStart(t *testing.T) {
	image := os.Getenv("CONTENT_SERVICE_IMAGE")
	if image == "" {
		t.Skip("CONTENT_SERVICE_IMAGE is not set")
	}
	// The image has no shell, and its user is not root.
	if user := docker(t, "image", "inspect", "--format", "{{.Config.User}}", image); user != "nonroot" {
		t.Fatalf("image user %q, want nonroot", user)
	}
	if out, err := exec.Command("docker", "run", "--rm", "--entrypoint", "/bin/sh", image, "-c", "true").CombinedOutput(); err == nil {
		t.Fatalf("the image has a shell\n%s", out)
	}

	for _, kind := range []string{"git", "sqlite"} {
		t.Run(kind, func(t *testing.T) { testImageStore(t, image, kind) })
	}
}

// testImageStore starts the image with one store kind.
func testImageStore(t *testing.T, image, kind string) {
	dir := t.TempDir()
	etc := filepath.Join(dir, "etc")
	volumes := map[string]string{"store": "/var/lib/entelos/store", "work": "/var/lib/entelos/work", "publish": "/var/lib/entelos/publish"}
	for _, name := range []string{"etc", "store", "work", "publish"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	claimKey, keyID := writeSample(t, etc)
	at := func(name string) string { return "/etc/content-service/" + name }
	writeConfig(t, etc, at, lifecycle.Object{"store": lifecycle.Object{"kind": kind, "path": volumes["store"] + "/store"},
		"runtime": "/opt/entelos/bin/cel-handoff", "work": volumes["work"], "schema": "/opt/entelos/protocol/schema",
		"items": "/var/lib/entelos/items", "http_listen": "0.0.0.0:8080", "http_allow_remote": true, "publish_dir": volumes["publish"]})
	items, err := filepath.Abs("items")
	if err != nil {
		t.Fatal(err)
	}

	// The private files must have the owner of the process. Thus the
	// container runs as the user of this test, which is not root.
	user := strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid())
	if os.Getuid() == 0 {
		t.Fatal("run this test as a user that is not root")
	}
	args := []string{"run", "--detach", "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--user", user, "--publish", "127.0.0.1::8080", "--tmpfs", "/tmp",
		"--volume", etc + ":/etc/content-service:ro", "--volume", items + ":/var/lib/entelos/items:ro"}
	for name, target := range volumes {
		args = append(args, "--volume", filepath.Join(dir, name)+":"+target)
	}
	id := docker(t, append(args, image)...)
	defer func() {
		if t.Failed() {
			out, _ := exec.Command("docker", "logs", id).CombinedOutput()
			t.Logf("service log:\n%s", out)
		}
		exec.Command("docker", "rm", "--force", id).Run()
	}()
	address := docker(t, "port", id, "8080/tcp")
	s := &service{t: t, url: "http://" + strings.Split(address, "\n")[0], key: claimKey}

	// Wait at most 30 seconds for the listener.
	var raw []byte
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(250 * time.Millisecond) {
		response, err := http.Get(s.url + HealthPath)
		if err == nil {
			raw, _ = io.ReadAll(response.Body)
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no health read in 30 seconds: %v", err)
		}
	}
	value, _ := lifecycle.Decode(raw)
	doc, _ := value.(lifecycle.Object)
	if doc["status"] != "ok" || doc["store"] != kind || doc["signer_key_id"] != keyID ||
		!sameJSON(doc["protocol_versions"], lifecycle.Array{"1.0", "1.1", "1.2", "1.3", "1.4", "1.5"}) {
		t.Fatalf("health %s", raw)
	}
	// A write with a signed claim reaches the store on the volume.
	s.result("reviewer-a", "source", window(menuSubject, lifecycle.Object{"text": "Invented rules of the kitchen.", "reason": "first",
		"supersedes": lifecycle.Array{}}))
}
