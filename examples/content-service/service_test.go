package main

// The full content cycle against the running service over HTTP (#285). Two
// heads: menu/main needs a human verdict, and notes/main, a layer on the
// menu, takes a policy verdict. A conflict check decides the rebase of the
// notes. The expected values come from the specs and
// from the files of this test, not from a run.
//
// The test needs the pinned CEL executable in LIFECYCLE_CEL_BINARY. It
// skips without it, unless CONTENT_SERVICE_REQUIRE is set. The store kind
// is CONTENT_SERVICE_STORE: git (the default) or sqlite, which needs the
// build tag entelos_sqlite.

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
	"github.com/mohanraj00/entelos/src/lifecycle-core/protocol"
)

const (
	testScope    = "kitchen"
	testIssuer   = "https://issuer.example.test"
	testAudience = "content-service"
	menuSubject  = "content:menu/main"
	notesSubject = "content:notes/main"
	policyName   = "approval-policy"
	checkName    = "notes.conflict"
)

func writePrivate(t *testing.T, path string, raw []byte) {
	t.Helper()
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readJSON(t *testing.T, path string) any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	value, err := lifecycle.Decode(raw)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return value
}

// service is one running service and its HTTP client state.
type service struct {
	t       *testing.T
	url     string
	key     ed25519.PrivateKey
	cursor  string
	n       int
	publish string
}

// claim gives a signed claim for one subject of the issuer file.
func (s *service) claim(subject string) string {
	segment := func(v lifecycle.Object) string { return base64.RawURLEncoding.EncodeToString(lifecycle.Encode(v)) }
	now := time.Now().Unix()
	input := segment(lifecycle.Object{"alg": "EdDSA", "kid": "claims-1", "typ": "JWT"}) + "." + segment(lifecycle.Object{
		"iss": testIssuer, "aud": testAudience, "sub": subject, "tenant": testScope,
		"iat": lifecycle.Int{Text: strconv.FormatInt(now, 10)}, "exp": lifecycle.Int{Text: strconv.FormatInt(now+300, 10)}})
	return input + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(s.key, []byte(input)))
}

// call posts one request of protocol 1.5 and gives the response. A write
// gets the current cursor and a new request key.
func (s *service) call(subject, op string, body lifecycle.Object) lifecycle.Object {
	s.t.Helper()
	s.n++
	if !lifecycle.Reads[op] {
		body["expected_revision"], body["request_key"] = s.cursor, fmt.Sprintf("k-%d", s.n)
	}
	payload, err := protocol.Canonical(lifecycle.Object{"protocol": "1.5", "request_id": fmt.Sprintf("r-%d", s.n), "operation": op, "body": body})
	if err != nil {
		s.t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, s.url+protocol.HTTPPath, bytes.NewReader(payload))
	if err != nil {
		s.t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+s.claim(subject))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		s.t.Fatal(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		s.t.Fatal(err)
	}
	value, err := lifecycle.Decode(raw)
	if err != nil {
		s.t.Fatalf("%s: response %q: %v", op, raw, err)
	}
	out := value.(lifecycle.Object)
	if out["status"] == "ok" && !lifecycle.Reads[op] {
		s.cursor = out["result"].(lifecycle.Object)["cursor"].(string)
	}
	return out
}

// result gives the result of an accepted request, without the write
// envelope.
func (s *service) result(subject, op string, body lifecycle.Object) lifecycle.Object {
	s.t.Helper()
	response := s.call(subject, op, body)
	if response["status"] != "ok" {
		s.t.Fatalf("%s refused: %s", op, lifecycle.Encode(response))
	}
	out := response["result"].(lifecycle.Object)
	if inner, ok := out["result"].(lifecycle.Object); ok {
		return inner
	}
	return out
}

// window gives the function and the interval of each write of the test.
func window(function string, extra lifecycle.Object) lifecycle.Object {
	out := lifecycle.Object{"function": function, "from": "2026-01-01", "until": "2099-01-01"}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// proposed writes a source and a plan, and proposes a candidate. The body
// gives the candidate fields. It gives the snapshot and the plan references.
func (s *service) proposed(function string, cases lifecycle.Array, body lifecycle.Object) (any, any) {
	s.t.Helper()
	source := s.result("reviewer-a", "source", window(function, lifecycle.Object{"text": "Invented rules of the kitchen.", "reason": "first",
		"supersedes": lifecycle.Array{}}))["source_ref"]
	plan := s.result("reviewer-a", "plan", lifecycle.Object{"source_ref": source, "cases": cases, "origin": "stated by the test",
		"supersedes": lifecycle.Array{}})["plan_ref"]
	body["source_ref"], body["reason"] = source, "first"
	body = window(function, body)
	// The manifest of a content candidate names its head. The body has no
	// function.
	if _, content := body["candidate"]; content {
		delete(body, "function")
	}
	return s.result("author-a", "propose", body)["snapshot_ref"], plan
}

// qualified proposes a candidate and qualifies it. The report must pass. It
// gives the snapshot and the report references.
func (s *service) qualified(function string, cases lifecycle.Array, body lifecycle.Object) (any, any) {
	s.t.Helper()
	snapshot, plan := s.proposed(function, cases, body)
	out := s.result("runner-a", "qualify", lifecycle.Object{"snapshot_ref": snapshot, "plan_ref": plan})
	if report, _ := out["report"].(lifecycle.Object); report["status"] != "passed" {
		s.t.Fatalf("%s: report %s", function, lifecycle.Encode(out))
	}
	return snapshot, out["report_ref"]
}

// approved lets a person accept a report and activates the decision.
func (s *service) approved(report any) {
	s.t.Helper()
	decision := s.result("reviewer-a", "decide", lifecycle.Object{"report_ref": report, "disposition": "accept", "reason": "a person checked it"})
	s.result("reviewer-a", "activate", lifecycle.Object{"decision_ref": decision["decision_ref"], "targets": lifecycle.Array{}})
}

// typedBundle makes the four bundle files of a cel-typed/v1 rule from one
// directory of this example. The manifest names the engine build and the
// content references of the other three files.
func typedBundle(t *testing.T, dir, function, source string, inputs lifecycle.Array, build string) lifecycle.Object {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, source))
	if err != nil {
		t.Fatal(err)
	}
	data := map[string][]byte{"environment": lifecycle.Encode(readJSON(t, filepath.Join(dir, "environment.json"))),
		"source": raw, "fixed": lifecycle.Encode(readJSON(t, filepath.Join(dir, "fixed.json")))}
	manifest := lifecycle.Object{"function_id": function, "profile": "cel-typed/v1", "caller_variables": inputs,
		"limits": readJSON(t, filepath.Join("policy", "limits.json")), "implementation_ref": build}
	for key, field := range map[string]string{"environment": "environment_ref", "source": "source_ref", "fixed": "fixed_ref"} {
		manifest[field] = lifecycle.ContentRef(lifecycle.Envelope(lifecycle.Mimes[key], data[key]))
	}
	data["manifest"] = lifecycle.Encode(manifest)
	files := lifecycle.Object{}
	for key, value := range data {
		files[key] = string(value)
	}
	return files
}

// itemEntry gives the manifest entry and the plan case of one item text.
func itemEntry(id string, text []byte, dependsOn ...string) (lifecycle.Object, lifecycle.Object) {
	entry := lifecycle.Object{"item_id": id, "digest": digest(text), "size": lifecycle.Int{Text: strconv.Itoa(len(text))}}
	planCase := lifecycle.Object{"item_id": id, "digest": entry["digest"], "size": entry["size"]}
	if len(dependsOn) > 0 {
		list := lifecycle.Array{}
		for _, d := range dependsOn {
			list = append(list, d)
		}
		entry["depends_on"] = list
	}
	return entry, planCase
}

// manifestText gives the manifest text of a content candidate and its ref.
func manifestText(fields lifecycle.Object, entries ...lifecycle.Object) (string, string) {
	out := lifecycle.Object{"format": "entelos.content/1", "partition": "main"}
	for k, v := range fields {
		out[k] = v
	}
	items := lifecycle.Array{}
	for _, e := range entries {
		items = append(items, e)
	}
	out["items"] = items
	text := lifecycle.Encode(out)
	return string(text), digest(text)
}

// testCycle runs the content cycle of the README against the service.
func testCycle(t *testing.T, s *service, binary, items string) {
	runtime, err := lifecycle.NewCELRuntime(binary, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	build, err := runtime.Build()
	if err != nil {
		t.Fatal(err)
	}
	cases := func(path string) lifecycle.Array { return readJSON(t, path).(lifecycle.Array) }
	text := func(name string) []byte {
		raw, err := os.ReadFile(filepath.Join(items, name+".md"))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}

	// 1. A person approves the policy and the conflict check. A policy
	// cannot decide a change of itself.
	_, report := s.qualified(policyName, cases(filepath.Join("policy", "cases.json")), lifecycle.Object{"base_snapshot": "",
		"bundle": typedBundle(t, "policy", policyName, "policy.cel", lifecycle.Array{"report_passed"}, build)})
	if out := s.result("reviewer-a", "policy_decide", lifecycle.Object{"report_ref": report}); out["verdict"].(lifecycle.Object)["reason"] != "policy_change" {
		t.Fatalf("policy_decide of the policy %s", lifecycle.Encode(out))
	}
	s.approved(report)
	_, report = s.qualified(checkName, cases(filepath.Join("check", "cases.json")), lifecycle.Object{"base_snapshot": "",
		"bundle": typedBundle(t, "check", checkName, "check.cel", lifecycle.Array{"changed", "removed"}, build)})
	s.approved(report)

	// 2. menu/main needs a human verdict: the policy routes it.
	bread, breadCase := itemEntry("dish-bread", text("dish-bread"))
	soup, soupCase := itemEntry("dish-soup", text("dish-soup"))
	menu1, menu1Ref := manifestText(lifecycle.Object{"collection": "menu", "base": ""}, bread, soup)
	_, report = s.qualified(menuSubject, lifecycle.Array{breadCase, soupCase}, lifecycle.Object{"candidate": lifecycle.Object{"kind": "content", "manifest": menu1}})
	if out := s.result("reviewer-a", "policy_decide", lifecycle.Object{"report_ref": report}); out["verdict"].(lifecycle.Object)["outcome"] != "route" ||
		out["verdict"].(lifecycle.Object)["reason"] != "human_required" || out["decision_ref"] != nil {
		t.Fatalf("policy_decide of the menu %s", lifecycle.Encode(out))
	}
	s.approved(report)

	// 3. notes/main is a layer on the menu, and it requires the active
	// menu. The policy accepts it, and its decision activates it.
	noteBread, noteBreadCase := itemEntry("note-bread", text("note-bread"), "dish-bread")
	noteSoup, noteSoupCase := itemEntry("note-soup", text("note-soup"), "dish-soup")
	upstream := lifecycle.Object{"collection": "menu", "partition": "main", "ref": menu1Ref}
	notes, _ := manifestText(lifecycle.Object{"collection": "notes", "base": "", "upstream": upstream, "requires": lifecycle.Array{upstream}}, noteBread, noteSoup)
	notesSnapshot, report := s.qualified(notesSubject, lifecycle.Array{noteBreadCase, noteSoupCase},
		lifecycle.Object{"candidate": lifecycle.Object{"kind": "content", "manifest": notes}})
	accepted := s.result("reviewer-a", "policy_decide", lifecycle.Object{"report_ref": report})
	if accepted["verdict"].(lifecycle.Object)["outcome"] != "accept" || accepted["decision_ref"] == nil {
		t.Fatalf("policy_decide of the notes %s", lifecycle.Encode(accepted))
	}
	s.result("reviewer-a", "activate", lifecycle.Object{"decision_ref": accepted["decision_ref"], "targets": lifecycle.Array{}})
	if replay := s.result("reviewer-a", "policy_replay", lifecycle.Object{"policy_verdict_ref": accepted["policy_verdict_ref"]}); replay["replay"] != "same" {
		t.Fatalf("policy_replay %s", lifecycle.Encode(replay))
	}

	// 4. A new menu changes the soup. The rebase keeps the bread note,
	// and the soup note goes back to review.
	newSoup, newSoupCase := itemEntry("dish-soup", []byte("Soup of the day: lentil soup.\n"))
	menu2, menu2Ref := manifestText(lifecycle.Object{"collection": "menu", "base": menu1Ref}, bread, newSoup)
	s.proposed(menuSubject, lifecycle.Array{breadCase, newSoupCase}, lifecycle.Object{"candidate": lifecycle.Object{"kind": "content", "manifest": menu2}})
	rebased := s.result("author-a", "rebase", lifecycle.Object{"snapshot_ref": notesSnapshot, "upstream": menu2Ref, "reason": "the soup changed"})
	if !sameJSON(rebased["clean"], lifecycle.Array{"note-bread"}) || !sameJSON(rebased["conflicts"], lifecycle.Array{"note-soup"}) {
		t.Fatalf("rebase %s", lifecycle.Encode(rebased))
	}
	view := s.result("reviewer-a", "proposal", lifecycle.Object{"snapshot_ref": rebased["snapshot_ref"]})["rebase"].(lifecycle.Object)
	want := lifecycle.Object{"rebase_ref": rebased["rebase_ref"], "from_snapshot_ref": notesSnapshot,
		"upstream":  lifecycle.Object{"collection": "menu", "partition": "main", "from_ref": menu1Ref, "ref": menu2Ref},
		"clean":     lifecycle.Array{lifecycle.Object{"item_id": "note-bread", "decisions": lifecycle.Array{accepted["decision_ref"]}}},
		"conflicts": lifecycle.Array{lifecycle.Object{"item_id": "note-soup", "reason": "check_output"}}}
	if !sameJSON(view, want) {
		t.Fatalf("proposal of the rebased candidate %s", lifecycle.Encode(view))
	}
	if replay := s.result("reviewer-a", "rebase_replay", lifecycle.Object{"rebase_ref": rebased["rebase_ref"]}); replay["replay"] != "same" {
		t.Fatalf("rebase_replay %s", lifecycle.Encode(replay))
	}
}

func TestContentCycleOverHTTP(t *testing.T) {
	binary := os.Getenv("LIFECYCLE_CEL_BINARY")
	if binary == "" {
		if os.Getenv("CONTENT_SERVICE_REQUIRE") != "" {
			t.Fatal("LIFECYCLE_CEL_BINARY is not set")
		}
		t.Skip("LIFECYCLE_CEL_BINARY is not set")
	}
	kind := os.Getenv("CONTENT_SERVICE_STORE")
	if kind == "" {
		kind = "git"
	}
	if _, known := openers[kind]; !known {
		t.Fatalf("store kind %q is not in this build", kind)
	}
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	items, err := filepath.Abs("items")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"work", "publish"} {
		if err := os.MkdirAll(path(name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	verify := path("entelos-verify")
	if out, err := exec.Command("go", "build", "-o", verify, "github.com/mohanraj00/entelos/src/lifecycle-core/cmd/entelos-verify").CombinedOutput(); err != nil {
		t.Fatalf("build entelos-verify: %v\n%s", err, out)
	}

	claimKey, keyID := writeSample(t, dir)

	storePath := path("store.git")
	if kind == "sqlite" {
		if err := os.MkdirAll(path("sqlite"), 0o700); err != nil {
			t.Fatal(err)
		}
		storePath = filepath.Join(path("sqlite"), "store.db")
	}
	schema, _ := filepath.Abs(filepath.Join("..", "..", "src", "protocol", "schema"))
	writeConfig(t, dir, path, lifecycle.Object{"store": lifecycle.Object{"kind": kind, "path": storePath}, "runtime": binary,
		"work": path("work"), "schema": schema, "items": items, "http_listen": "127.0.0.1:0", "publish_dir": path("publish")})

	// Start the service. The first line on stdout is the ready line.
	reader, writer := io.Pipe()
	stop := make(chan os.Signal, 1)
	exit := make(chan int, 1)
	var stderr bytes.Buffer
	go func() { exit <- run([]string{"--config", path("config.json")}, writer, &stderr, stop) }()
	line, err := bufio.NewReader(reader).ReadBytes('}')
	if err != nil {
		t.Fatalf("no ready line: %v\n%s", err, stderr.String())
	}
	var ready struct{ HTTP, Status string }
	if err := json.Unmarshal(line, &ready); err != nil || ready.Status != "listening" {
		t.Fatalf("ready line %q", line)
	}
	defer func() {
		stop <- syscall.SIGTERM
		if code := <-exit; code != 0 {
			t.Errorf("exit status %d\n%s", code, stderr.String())
		}
	}()
	s := &service{t: t, url: "http://" + ready.HTTP, key: claimKey, publish: path("publish")}

	// The health read needs no credential and gives no secret.
	response, err := http.Get(s.url + HealthPath)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(response.Body)
	response.Body.Close()
	healthValue, _ := lifecycle.Decode(raw)
	healthDoc, _ := healthValue.(lifecycle.Object)
	if healthDoc["status"] != "ok" || healthDoc["store"] != kind || healthDoc["signer_key_id"] != keyID ||
		!sameJSON(healthDoc["protocol_versions"], lifecycle.Array{"1.0", "1.1", "1.2", "1.3", "1.4", "1.5"}) {
		t.Fatalf("health %s", raw)
	}

	testCycle(t, s, binary, items)

	// Each published record verifies offline against the public key set.
	files, _ := filepath.Glob(filepath.Join(s.publish, "*.json"))
	if len(files) != 4 {
		t.Fatalf("published %d records, want 4: the activations of the policy, the check, the menu and the notes", len(files))
	}
	sort.Strings(files)
	for _, file := range files {
		out, err := exec.Command(verify, "--keys", path("keyset.json"), file).CombinedOutput()
		if err != nil || !strings.Contains(string(out), `"status":"ok"`) {
			t.Errorf("entelos-verify %s: %v\n%s", filepath.Base(file), err, out)
		}
	}
}

// writeSample writes the private files of one service to dir: the signing
// key and its public key set, the issuer file, the credentials file and the
// context of this example. It gives the private key of the claims and the
// key ID of the signer.
func writeSample(t *testing.T, dir string) (ed25519.PrivateKey, string) {
	t.Helper()
	path := func(name string) string { return filepath.Join(dir, name) }
	// The signing key and its public key set.
	signingKey, err := lifecycle.NewSigningKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	writePrivate(t, path("signing-key.json"), signingKey)
	signer, err := lifecycle.NewSigner(signingKey)
	if err != nil {
		t.Fatal(err)
	}
	writePrivate(t, path("keyset.json"), lifecycle.Encode(lifecycle.Object{"format": lifecycle.KeySetFormat, "signer": "content-service",
		"keys": lifecycle.Array{signer.PublicKey()}}))

	// The principals: a signed claim on HTTP, and the same roles in the
	// credentials file, as AUTH.md requires.
	_, claimKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	principals := []struct {
		subject string
		roles   lifecycle.Array
	}{
		{"author-a", lifecycle.Array{"author"}},
		{"reviewer-a", lifecycle.Array{"reviewer", "reader"}},
		{"runner-a", lifecycle.Array{"runner"}},
	}
	issued, credentials := lifecycle.Array{}, lifecycle.Array{}
	for _, p := range principals {
		issued = append(issued, lifecycle.Object{"subject": p.subject, "roles": p.roles})
		token := make([]byte, 32)
		rand.Read(token)
		sum := sha256.Sum256([]byte(hex.EncodeToString(token)))
		credentials = append(credentials, lifecycle.Object{"token_sha256": hex.EncodeToString(sum[:]), "actor": p.subject, "roles": p.roles})
	}
	public := claimKey.Public().(ed25519.PublicKey)
	writePrivate(t, path("issuer.json"), lifecycle.Encode(lifecycle.Object{"format": protocol.IssuerFormat, "issuer": testIssuer,
		"audience": testAudience, "max_lifetime_seconds": lifecycle.Int{Text: "3600"}, "principals": issued,
		"keys": lifecycle.Array{lifecycle.Object{"kty": "OKP", "crv": "Ed25519", "kid": "claims-1", "x": base64.RawURLEncoding.EncodeToString(public)}}}))
	writePrivate(t, path("credentials.json"), lifecycle.Encode(lifecycle.Object{"format": protocol.CredentialsFormat, "principals": credentials}))

	// The trusted host context of this example: menu/main needs a human
	// verdict, and notes/main takes a policy verdict.
	writePrivate(t, path("context.json"), lifecycle.Encode(readJSON(t, "context.json")))
	return claimKey, signer.KeyID()

}

// writeConfig writes config.json to dir. at gives the path of a file of
// dir as the service sees it.
func writeConfig(t *testing.T, dir string, at func(string) string, fields lifecycle.Object) {
	t.Helper()
	config := lifecycle.Object{"context": at("context.json"), "issuer_file": at("issuer.json"), "credentials_file": at("credentials.json"),
		"signing_key": at("signing-key.json")}
	for k, v := range fields {
		config[k] = v
	}
	writePrivate(t, filepath.Join(dir, "config.json"), lifecycle.Encode(config))
}

func sameJSON(a, b any) bool { return bytes.Equal(lifecycle.Encode(a), lifecycle.Encode(b)) }
