package lifecycle

// The content proposal kind entelos.content/1. src/protocol/content/CONTENT.md
// is the spec. The Host keeps the manifest text and its digest. It never
// reads, fetches or stores a content item.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	contentKind = "content"
	celKind     = "cel-bundle"
	// contentPrefix starts the subject of a content head. The subject is
	// the value of the "function" field of each lifecycle record of the
	// head: content:<collection>/<partition>.
	contentPrefix = "content:"
	// contentMime is the media type of a stored manifest text.
	contentMime = "application/vnd.entelos.content-manifest+json"
	// contentFile is the name of the manifest text in the files that a
	// qualification runner gets.
	contentFile = "content"

	maxManifestBytes = 262144
	maxContentItems  = 1024
	maxMetadata      = 64
	// An item has 1 to 16 applicability fields. A field has 1 to 8 levels,
	// and a level has 1 to 256 characters.
	maxApplicability = 16
	maxLevels        = 8
	maxLevelText     = 256
	// An item names 1 to 64 upstream items (REBASE.md, Layer fields).
	maxDepends = 64
)

var (
	contentFormat = regexp.MustCompile(`^entelos\.content/(0|[1-9][0-9]*)$`)
	contentName   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	contentDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	contentBase   = regexp.MustCompile(`^(sha256:[0-9a-f]{64})?$`)
	mediaType     = regexp.MustCompile(`^[a-z0-9][a-z0-9.+-]{0,63}/[a-z0-9][a-z0-9.+-]{0,63}$`)

	manifestFields = map[string]bool{"format": true, "collection": true, "partition": true, "base": true, "items": true,
		"metadata": true, "evidence": true, "upstream": true, "requires": true}
	itemFields = map[string]bool{"item_id": true, "digest": true, "size": true, "media_type": true,
		"applicability": true, "depends_on": true}
	evidenceFields = map[string]bool{"format": true, "digest": true}
	upstreamFields = map[string]bool{"collection": true, "partition": true, "ref": true}
	// An entry of requires has the fields of an upstream head
	// (PREREQUISITE.md, Field).
	requiresFields = upstreamFields
)

// candidateResult is the result of the rules of CONTENT.md for one
// candidate. It has the shape of the "expect" values of the vectors.
type candidateResult struct {
	Valid bool
	Code  string
	Rule  string
	Field string
	Kind  string
	// For a valid content candidate.
	Ref        string
	Collection string
	Partition  string
	Manifest   Object
	Text       string
}

// Object gives the result in the vector shape.
func (r candidateResult) Object() Object {
	if !r.Valid {
		out := Object{"valid": false, "code": r.Code}
		if r.Rule != "" {
			out["rule"] = r.Rule
		}
		if r.Field != "" {
			out["field"] = r.Field
		}
		return out
	}
	out := Object{"valid": true, "kind": r.Kind}
	if r.Kind == contentKind {
		out["ref"] = r.Ref
		out["head"] = Object{"kind": contentKind, "collection": r.Collection, "partition": r.Partition}
	}
	return out
}

// subject is the function value of the records of a content head.
func (r candidateResult) subject() string {
	return contentPrefix + r.Collection + "/" + r.Partition
}

// fault gives the refusal of an invalid candidate. The message names the
// rule and, for rule unknown_field, the path of the field.
func (r candidateResult) fault() *Fault {
	message := "the candidate is not valid"
	if r.Rule != "" {
		message = "rule " + r.Rule
	}
	if r.Field != "" {
		message += ": unknown field " + r.Field
	}
	return NewFault(r.Code, message, "")
}

func refused(code, rule string) candidateResult {
	return candidateResult{Code: code, Rule: rule}
}

// judgeCandidate applies the rules of CONTENT.md in their order, then the
// layer rules 17 to 19 of REBASE.md. The first rule that fails gives the
// result.
func judgeCandidate(value any) candidateResult {
	candidate, ok := value.(Object)
	kind, isString := lookupAny(candidate, "kind").(string)
	if !ok || !isString {
		return refused("invalid_candidate", "kind")
	}
	if kind != celKind && kind != contentKind {
		return candidateResult{Code: "unsupported_candidate_kind"}
	}
	if !candidateShape(candidate, kind) {
		return refused("invalid_candidate", "candidate_schema")
	}
	if kind == celKind {
		return candidateResult{Valid: true, Kind: kind}
	}
	text := candidate["manifest"].(string)
	if len(text) > maxManifestBytes {
		return refused("invalid_content", "too_large")
	}
	// Decode is strict: it refuses a duplicate member name, a second value,
	// a non-finite number, a lone surrogate and deep nesting.
	decoded, err := Decode([]byte(text))
	doc, isObject := decoded.(Object)
	if err != nil || !isObject {
		return refused("invalid_content", "json")
	}
	format, isString := doc["format"].(string)
	match := contentFormat.FindStringSubmatch(format)
	if !isString || match == nil {
		return refused("invalid_content", "format")
	}
	if match[1] != "1" {
		return candidateResult{Code: "unsupported_content_format"}
	}
	field, walked := unknownField(text)
	if !walked {
		return refused("invalid_content", "json")
	}
	if field != "" {
		return candidateResult{Code: "invalid_content", Rule: "unknown_field", Field: field}
	}
	if !manifestShape(doc) {
		return refused("invalid_content", "schema")
	}
	items := doc["items"].(Array)
	if len(items) > maxContentItems {
		return refused("invalid_content", "too_many_items")
	}
	seen := map[string]bool{}
	for _, x := range items {
		id := x.(Object)["item_id"].(string)
		if seen[id] {
			return refused("invalid_content", "duplicate_item")
		}
		seen[id] = true
	}
	for i := 1; i < len(items); i++ {
		// Go compares strings by UTF-8 bytes, which is the code point order.
		if items[i-1].(Object)["item_id"].(string) >= items[i].(Object)["item_id"].(string) {
			return refused("invalid_content", "item_order")
		}
	}
	metadata, _ := doc["metadata"].(Object)
	if len(metadata) > maxMetadata {
		return refused("invalid_content", "too_many_metadata")
	}
	for name := range metadata {
		if !contentName.MatchString(name) {
			return refused("invalid_content", "metadata_name")
		}
	}
	// Rule 15 applies to each item before rule 16 applies to any item.
	for _, x := range items {
		if values, has := x.(Object)["applicability"].(Object); has && (len(values) == 0 || len(values) > maxApplicability) {
			return refused("invalid_content", "applicability_count")
		}
	}
	for _, x := range items {
		values, _ := x.(Object)["applicability"].(Object)
		for name := range values {
			if !contentName.MatchString(name) {
				return refused("invalid_content", "applicability_name")
			}
		}
	}
	// The layer rules. Rule 18 applies to each item before rule 19 applies
	// to any item.
	upstream, layered := doc["upstream"].(Object)
	if layered && upstream["collection"] == doc["collection"] && upstream["partition"] == doc["partition"] {
		return refused("invalid_content", "upstream")
	}
	for _, x := range items {
		if _, has := x.(Object)["depends_on"]; has && !layered {
			return refused("invalid_content", "depends_on")
		}
	}
	for _, x := range items {
		list, _ := x.(Object)["depends_on"].(Array)
		for i := 1; i < len(list); i++ {
			if list[i-1].(string) >= list[i].(string) {
				return refused("invalid_content", "depends_order")
			}
		}
	}
	// The prerequisite rules. Rule 20 applies to each entry before rule 21
	// applies to any entry.
	requires, _ := doc["requires"].(Array)
	for _, x := range requires {
		if entry := x.(Object); entry["collection"] == doc["collection"] && entry["partition"] == doc["partition"] {
			return refused("invalid_content", "requires_self")
		}
	}
	for i := 1; i < len(requires); i++ {
		a, b := requires[i-1].(Object), requires[i].(Object)
		if c, d := a["collection"].(string), b["collection"].(string); c > d || (c == d && a["partition"].(string) >= b["partition"].(string)) {
			return refused("invalid_content", "requires_order")
		}
	}
	return candidateResult{Valid: true, Kind: contentKind, Ref: textRef(text),
		Collection: doc["collection"].(string), Partition: doc["partition"].(string), Manifest: doc, Text: text}
}

// textRef is the candidate reference of a manifest text: sha256: and the
// SHA-256 digest of its UTF-8 bytes.
func textRef(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// candidateShape applies the candidate schema of the kind.
func candidateShape(candidate Object, kind string) bool {
	if kind == contentKind {
		_, isString := candidate["manifest"].(string)
		return len(candidate) == 2 && isString
	}
	bundle, ok := candidate["bundle"].(Object)
	if len(candidate) != 2 || !ok || len(bundle) != len(FileNames) {
		return false
	}
	for name := range FileNames {
		if _, isString := bundle[name].(string); !isString {
			return false
		}
	}
	return true
}

// manifestShape applies the manifest schema. Rule unknown_field ran before,
// so each object of the manifest table has only known members.
func manifestShape(doc Object) bool {
	str := func(value any, pattern *regexp.Regexp) bool {
		s, ok := value.(string)
		return ok && pattern.MatchString(s)
	}
	// The walk of rule unknown_field ran before. Check the member names
	// again on the decoded values, so that no unknown field passes.
	known := func(value Object, fields map[string]bool) bool {
		for name := range value {
			if !fields[name] {
				return false
			}
		}
		return true
	}
	if !known(doc, manifestFields) {
		return false
	}
	for _, name := range []string{"format", "collection", "partition", "base", "items"} {
		if _, has := doc[name]; !has {
			return false
		}
	}
	if !str(doc["collection"], contentName) || !str(doc["partition"], contentName) || !str(doc["base"], contentBase) {
		return false
	}
	items, ok := doc["items"].(Array)
	if !ok || len(items) == 0 {
		return false
	}
	for _, x := range items {
		entry, ok := x.(Object)
		if !ok || !known(entry, itemFields) || !str(entry["item_id"], contentName) || !str(entry["digest"], contentDigest) {
			return false
		}
		size, ok := entry["size"].(Int)
		if !ok || strings.HasPrefix(size.Text, "-") {
			return false
		}
		if media, has := entry["media_type"]; has && !str(media, mediaType) {
			return false
		}
		if raw, has := entry["applicability"]; has && !applicabilityShape(raw) {
			return false
		}
		if raw, has := entry["depends_on"]; has {
			list, ok := raw.(Array)
			if !ok || len(list) == 0 || len(list) > maxDepends {
				return false
			}
			for _, name := range list {
				if !str(name, contentName) {
					return false
				}
			}
		}
	}
	if raw, has := doc["upstream"]; has {
		upstream, ok := raw.(Object)
		if !ok || len(upstream) != len(upstreamFields) || !known(upstream, upstreamFields) || !str(upstream["collection"], contentName) ||
			!str(upstream["partition"], contentName) || !str(upstream["ref"], contentDigest) {
			return false
		}
	}
	if raw, has := doc["requires"]; has {
		list, ok := raw.(Array)
		if !ok || len(list) == 0 || len(list) > maxRequires {
			return false
		}
		for _, x := range list {
			entry, ok := x.(Object)
			if !ok || len(entry) != len(requiresFields) || !known(entry, requiresFields) || !str(entry["collection"], contentName) ||
				!str(entry["partition"], contentName) || !str(entry["ref"], contentDigest) {
				return false
			}
		}
	}
	if raw, has := doc["metadata"]; has {
		metadata, ok := raw.(Object)
		if !ok {
			return false
		}
		for _, value := range metadata {
			s, ok := value.(string)
			if !ok || utf8.RuneCountInString(s) > 1024 {
				return false
			}
		}
	}
	if raw, has := doc["evidence"]; has {
		evidence, ok := raw.(Object)
		if !ok || !known(evidence, evidenceFields) || !equal(evidence["format"], "entelos.evidence/1") || !str(evidence["digest"], contentDigest) {
			return false
		}
	}
	return true
}

// keyNode keeps the member names of a JSON value in the order of the text.
type keyNode struct {
	names    []string
	members  map[string]*keyNode
	elements []*keyNode
	object   bool
	array    bool
}

// readKeys reads one value. Each number stays text, so no number gives a
// conversion error. Any error stops the walk.
func readKeys(dec *json.Decoder) (*keyNode, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	node := &keyNode{}
	switch token {
	case json.Delim('{'):
		node.object, node.members = true, map[string]*keyNode{}
		for dec.More() {
			name, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key, _ := name.(string)
			node.names = append(node.names, key)
			if node.members[key], err = readKeys(dec); err != nil {
				return nil, err
			}
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
	case json.Delim('['):
		node.array = true
		for dec.More() {
			entry, err := readKeys(dec)
			if err != nil {
				return nil, err
			}
			node.elements = append(node.elements, entry)
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
	}
	return node, nil
}

// unknownField gives the path of the first member name that the manifest
// table does not define, in the order of the text, or "". The text is a
// strict JSON object. The walk enters only the objects of the table: the
// manifest, each item, the evidence reference, the upstream head and each
// entry of requires. The names in metadata are data.
func unknownField(text string) (string, bool) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	root, err := readKeys(dec)
	if err != nil {
		return "", false
	}
	first := func(node *keyNode, known map[string]bool, path string) string {
		if !node.object {
			return ""
		}
		for _, name := range node.names {
			if !known[name] {
				return path + name
			}
		}
		return ""
	}
	for _, name := range root.names {
		if !manifestFields[name] {
			return name, true
		}
		value := root.members[name]
		switch name {
		case "items":
			if value.array {
				for i, entry := range value.elements {
					if found := first(entry, itemFields, "items["+strconv.Itoa(i)+"]."); found != "" {
						return found, true
					}
				}
			}
		case "evidence":
			if found := first(value, evidenceFields, "evidence."); found != "" {
				return found, true
			}
		case "upstream":
			if found := first(value, upstreamFields, "upstream."); found != "" {
				return found, true
			}
		case "requires":
			if value.array {
				for i, entry := range value.elements {
					if found := first(entry, requiresFields, "requires["+strconv.Itoa(i)+"]."); found != "" {
						return found, true
					}
				}
			}
		}
	}
	return "", true
}

// hostOnlyFields has the request fields of the Host that no protocol schema
// has yet. Protocol 1.3 has the fields propose.candidate and
// activate.applicability, so the schema table has them.
var hostOnlyFields = map[string][]string{"plan": {"imports"}}

// requestSubject gives the function value of a request for the access check
// of a retry. For a content proposal, it is the subject of the head that the
// manifest names.
func requestSubject(op string, q Object) any {
	if raw, has := q["candidate"]; op == "propose" && has {
		if result := judgeCandidate(raw); result.Valid && result.Kind == contentKind {
			return result.subject()
		}
	}
	return item(q, "function")
}

// requestUpstream gives the upstream subject of a propose request with a
// layer candidate, or nil. The access check of a retry reads it.
func requestUpstream(op string, q Object) any {
	if raw, has := q["candidate"]; op == "propose" && has {
		if result := judgeCandidate(raw); result.Valid && result.Kind == contentKind {
			if upstream, layered := result.Manifest["upstream"].(Object); layered {
				return upstreamSubject(upstream)
			}
		}
	}
	return nil
}

// snapshotKind gives the candidate kind of a snapshot. A snapshot without a
// candidate field is a CEL bundle, as from an earlier Host.
func snapshotKind(snapshot Object) string {
	raw, has := snapshot["candidate"]
	if !has {
		return celKind
	}
	kind, _ := lookupAny(raw, "kind").(string)
	if kind != contentKind {
		fail("invalid_record", "unknown snapshot candidate kind", "store")
	}
	return kind
}

// celOnly refuses a content snapshot. Only a CEL bundle is described,
// loaded, invoked or ingested.
func celOnly(snapshot Object) {
	if snapshotKind(snapshot) != celKind {
		fail("unsupported_candidate_kind", "a content candidate is not loaded or invoked; resolve gives its candidate reference", "")
	}
}

// applicabilityShape applies the schema of the applicability of an item: an
// object whose values are lists of 1 to 8 level strings. Rules 15 and 16
// check the count and the names.
func applicabilityShape(raw any) bool {
	values, ok := raw.(Object)
	if !ok {
		return false
	}
	for _, value := range values {
		levels, ok := value.(Array)
		if !ok || len(levels) == 0 || len(levels) > maxLevels {
			return false
		}
		for _, level := range levels {
			s, ok := level.(string)
			if n := utf8.RuneCountInString(s); !ok || n == 0 || n > maxLevelText {
				return false
			}
		}
	}
	return true
}

// itemApplicability gives the applicability of each item that has one, by
// item_id. The Host records the values and does not interpret them.
func itemApplicability(manifest Object) Object {
	out := Object{}
	for _, x := range elements(manifest["items"]) {
		entry := x.(Object)
		if values, has := entry["applicability"]; has {
			out[entry["item_id"].(string)] = values
		}
	}
	return out
}

// confirmApplicability checks the applicability field of an activate
// request. It must be equal to the values of the snapshot: the same items,
// the same names and the same levels in the same order. A snapshot with no
// values takes no field or an empty object. The result is the confirmed set.
func confirmApplicability(q, snapshot Object) Object {
	confirmed, ok := lookup(q, "applicability", Object{}).(Object)
	if !ok {
		fail("invalid_request", "applicability must be an object of item values", "")
	}
	recorded, _ := lookup(snapshot, "applicability", Object{}).(Object)
	if !equal(confirmed, recorded) {
		fail("applicability_mismatch", "the applicability of the request is not the applicability of the snapshot items", "admission")
	}
	return recorded
}

// contentSelection is the dated selection of a content activation. It gives
// the candidate reference. The bundle_ref field holds the same reference, so
// that the qualification bindings of a CEL bundle apply without change.
func contentSelection(v *View, function, at any, event, snapshot Object) Object {
	selection := Object{"function": function, "scope": item(snapshot, "scope"), "date": at, "registry_cursor": v.Cursor,
		"event_ref": item(event, "ref"), "snapshot_ref": item(event, "snapshot_ref"), "bundle_ref": item(snapshot, "bundle_ref"),
		"candidate": item(snapshot, "candidate"), "collection": item(snapshot, "collection"), "partition": item(snapshot, "partition"),
		"report_ref": item(event, "report_ref"), "decision_ref": item(event, "decision_ref")}
	if values, has := event["applicability"]; has {
		selection["applicability"] = values
	}
	return selection
}

// proposeContent writes the snapshot of a valid content candidate. The
// manifest names the head. Its base must be the candidate reference of the
// current head.
func (h *Host) proposeContent(v *View, q Object, result candidateResult) Object {
	for _, name := range []string{"function", "base_snapshot"} {
		if _, has := q[name]; has {
			fail("invalid_request", "a content candidate has no "+name+"; the manifest names the head and the base", "")
		}
	}
	target := h.target(Object{"function": result.subject(), "from": item(q, "from"), "until": item(q, "until")})
	staleMode := lookup(q, "stale_mode", failClosed)
	if !within(staleMode, Array{failClosed, continueStale}) {
		fail("invalid_request", "stale_mode must be fail_closed or continue_stale", "")
	}
	heads := object(item(v.State, "heads"))
	key := headKey(target["function"], target["scope"])
	base := ""
	if ref, _ := heads[key].(string); ref != "" {
		head := h.scoped(v, ref, "snapshot")
		if snapshotKind(head) != contentKind {
			fail("invalid_record", "the head of a content subject is not a content snapshot", "store")
		}
		base = text(item(item(head, "candidate"), "ref"))
	}
	if !equal(result.Manifest["base"], base) {
		fail("stale_base", "the manifest base is not the candidate reference of the current head", "")
	}
	// REBASE.md: a layer candidate names the current head of its upstream
	// subject.
	upstream, layered := result.Manifest["upstream"].(Object)
	upstreamRef := ""
	if layered {
		var head Object
		if upstreamRef, head = h.upstreamHead(v, upstream); head == nil || !equal(item(item(head, "candidate"), "ref"), upstream["ref"]) {
			fail("stale_upstream", "the manifest upstream.ref is not the candidate reference of the current upstream head", "")
		}
	}
	source := h.scoped(v, item(q, "source_ref"), "source")
	if !same(source, target) || !covers(source, target) {
		fail("source_not_applicable", "source does not cover the candidate", "")
	}
	candidate := Object{"kind": contentKind, "ref": result.Ref}
	snapshot := merge(target, Object{"candidate": candidate, "collection": result.Collection, "partition": result.Partition,
		"base": base, "manifest_ref": v.PutRaw(contentMime, []byte(result.Text)), "bundle_ref": result.Ref,
		"source_ref": q["source_ref"], "reason": item(q, "reason"), "producer": h.ctx("actor"), "stale_mode": staleMode,
		"submitted_at": h.now()})
	if evidence, has := result.Manifest["evidence"]; has {
		snapshot["evidence_reference"] = evidence
	}
	// A snapshot with no item values keeps the bytes of an earlier Host.
	if values := itemApplicability(result.Manifest); len(values) > 0 {
		snapshot["applicability"] = values
	}
	// The snapshot of a layer names the upstream snapshot that the Host
	// read. A rebase reads the old upstream manifest from it.
	if layered {
		snapshot["upstream"], snapshot["upstream_snapshot"] = copyObject(upstream), upstreamRef
	}
	// PREREQUISITE.md: the snapshot names the prerequisites of the manifest.
	// propose checks only their form.
	if requires, has := result.Manifest["requires"].(Array); has {
		snapshot["requires"] = copyRequires(requires)
	}
	// The evidence document of the request is kept as for a CEL bundle,
	// after the evidence checks of CONTENT.md.
	evidence, hasEvidence := q["evidence"]
	checkContentEvidence(result.Manifest, evidence, hasEvidence)
	if hasEvidence {
		snapshot["evidence"] = evidence
	}
	ref := v.Put("snapshot", snapshot)
	heads[key] = ref
	return Object{"snapshot_ref": ref, "candidate": copyObject(candidate),
		"head": Object{"kind": contentKind, "collection": result.Collection, "partition": result.Partition}}
}

// evidenceDigest is the digest that a manifest evidence reference names:
// SHA-256 of the canonical record text of the document, without the final
// newline of a record. It is an identity of bytes, not a signature.
func evidenceDigest(doc any) string {
	raw := Encode(doc)
	sum := sha256.Sum256(raw[:len(raw)-1])
	return "sha256:" + hex.EncodeToString(sum[:])
}

// checkContentEvidence applies the evidence checks of CONTENT.md in their
// order. A manifest with an evidence reference needs the document that the
// reference names, and each attached document must pass the admission rules
// of EVIDENCE.md, including its number domain. A document without a reference
// is permitted.
func checkContentEvidence(manifest Object, doc any, hasDoc bool) {
	reference, hasReference := manifest["evidence"]
	if hasReference && !hasDoc {
		fail("evidence_missing", "the manifest names an evidence document and none is attached", "admission")
	}
	if hasReference && !equal(item(reference, "digest"), evidenceDigest(doc)) {
		fail("evidence_mismatch", "the attached evidence document is not the document that the manifest names", "admission")
	}
	if !hasDoc {
		return
	}
	if _, code, rule := admitEvidence(doc); code != "" {
		message := "the evidence document is not admitted"
		if rule != "" {
			message = "rule " + rule
		}
		fail(code, message, "admission")
	}
}

// checkSnapshotEvidence applies the evidence checks to the evidence that a
// content snapshot retains. A snapshot of an earlier Host can hold evidence
// that the checks refuse. Thus an accept and an activation refuse it. A CEL
// snapshot keeps the 1.2 behavior.
func checkSnapshotEvidence(snapshot Object) {
	if snapshotKind(snapshot) != contentKind {
		return
	}
	manifest := Object{}
	if reference, has := snapshot["evidence_reference"]; has {
		manifest["evidence"] = reference
	}
	doc, hasDoc := snapshot["evidence"]
	checkContentEvidence(manifest, doc, hasDoc)
}
