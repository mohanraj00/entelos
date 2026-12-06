package lifecycle

// The rebase of a layered content candidate, src/protocol/content/REBASE.md.

import (
	"strconv"
	"time"
)

const (
	rebaseFormat = "entelos.rebase/1"
	// rebaseKind is the store kind of the record that holds a rebase record
	// and its binding to the scope of the Host.
	rebaseKind = "rebase"
)

// DefaultRebaseTimeout is the time limit of the check calls of one rebase
// or rebase_replay request, if the embedding host sets no other limit.
const DefaultRebaseTimeout = 30 * time.Second

// SetRebaseTimeout sets the time limit of the check calls of one rebase or
// rebase_replay request. A limit of zero or less sets DefaultRebaseTimeout.
// A Host that As gives has the limit of its source at that time.
func (h *Host) SetRebaseTimeout(limit time.Duration) { h.rebaseTimeout = limit }

// checkDeadline starts the time limit of one rebase or rebase_replay
// request (REBASE.md, Time limit). The request calls the function that it
// gives before each check call. After the limit, that function refuses the
// request with rebase_timeout. Thus one request can pass the limit by the
// time of one call.
func (h *Host) checkDeadline() func() {
	limit := h.rebaseTimeout
	if limit <= 0 {
		limit = DefaultRebaseTimeout
	}
	deadline := time.Now().Add(limit)
	return func() {
		if !time.Now().Before(deadline) {
			fail("rebase_timeout", "the check calls of this request used the time limit of "+limit.String()+"; the request has no result", "runtime")
		}
	}
}

// checkInputNames are the names of the check inputs table, in table order.
var checkInputNames = []string{"item_id", "media_type", "depends_on", "changed", "removed", "upstream_changes"}

// checkFields are the fields of the check in a rebase record.
var checkFields = []string{"function", "activation_ref", "snapshot_ref", "bundle_ref", "engine_build"}

// checkRule is the definition check of schema/rebase.schema.json.
var checkRule = evObject([]string{"function", "activation_ref", "snapshot_ref", "bundle_ref", "engine_build", "suspended", "inputs"},
	map[string]*evRule{
		"function": {kind: "string", pattern: policyName}, "activation_ref": evDigest, "snapshot_ref": evDigest,
		"bundle_ref": evDigest, "engine_build": evDigest, "suspended": {kind: "boolean"},
		"inputs": evList(evString(`^[a-z][a-z0-9_]{0,63}$`), 1, 64)})

// checkRebaseContext checks the Host context field conflict_checks
// (REBASE.md, Conflict check).
func checkRebaseContext(ctx Object) error {
	raw, has := ctx["conflict_checks"]
	if !has {
		return nil
	}
	list, ok := raw.(Array)
	seen := Array{}
	for _, x := range list {
		entry, isObject := x.(Object)
		head := lookupAny(entry, "head")
		function, isString := lookupAny(entry, "function").(string)
		if !isObject || len(entry) != 2 || !headShape(head) || head.(Object)["kind"] != contentKind || !isString ||
			!policyName.MatchString(function) || !within(function, ctx["functions"]) || within(head, seen) {
			ok = false
			break
		}
		seen = append(seen, head)
	}
	if !ok {
		return NewFault("configuration_error", "host conflict_checks must be a list of distinct content heads, each with a function that the host serves", "")
	}
	return nil
}

// upstreamSubject is the subject of the upstream head of a layer.
func upstreamSubject(upstream Object) string {
	return contentPrefix + text(item(upstream, "collection")) + "/" + text(item(upstream, "partition"))
}

// upstreamHead gives the head snapshot of the upstream subject of a layer,
// or nil if the subject has no proposal. The subject must be a subject that
// the Host serves.
func (h *Host) upstreamHead(v *View, upstream Object) (string, Object) {
	probe := h.owned(Object{"function": upstreamSubject(upstream), "scope": h.ctx("scope")})
	ref, _ := object(item(v.State, "heads"))[headKey(probe["function"], probe["scope"])].(string)
	if ref == "" {
		return "", nil
	}
	head := h.scoped(v, ref, "snapshot")
	if snapshotKind(head) != contentKind {
		fail("invalid_record", "the head of a content subject is not a content snapshot", "store")
	}
	return ref, head
}

// rebasedText gives the text of the rebased manifest: the canonical text of
// the layer manifest with the new base and the new upstream reference.
func rebasedText(layer Object, layerRef, upstreamRef string) string {
	doc := copyObject(layer)
	doc["base"] = layerRef
	doc["upstream"] = merge(object(item(layer, "upstream")), Object{"ref": upstreamRef})
	raw := Encode(doc)
	return string(raw[:len(raw)-1])
}

// itemValues builds the value of each check input for one item of the layer
// (REBASE.md, Check inputs). old and next are the two upstream manifests.
func itemValues(entry, old, next Object) Object {
	index := func(manifest Object) map[string]any {
		out := map[string]any{}
		for _, x := range elements(manifest["items"]) {
			out[text(item(x, "item_id"))] = x
		}
		return out
	}
	a, b := index(old), index(next)
	depends, _ := entry["depends_on"].(Array)
	changed, removed := Array{}, Array{}
	for _, x := range depends {
		name := x.(string)
		after, kept := b[name]
		if !kept {
			removed = append(removed, name)
		} else if before, had := a[name]; had && !equal(before, after) {
			changed = append(changed, name)
		}
	}
	changes := 0
	for name, before := range a {
		if after, kept := b[name]; !kept || !equal(before, after) {
			changes++
		}
	}
	for name := range b {
		if _, had := a[name]; !had {
			changes++
		}
	}
	return Object{"item_id": entry["item_id"], "media_type": lookup(entry, "media_type", ""), "depends_on": append(Array{}, depends...),
		"changed": changed, "removed": removed, "upstream_changes": Int{strconv.Itoa(changes)}}
}

// rebaseCase is one rebase after its request checks, with the values that
// the Host read.
type rebaseCase struct {
	date string
	// fromRef is the snapshot of the earlier candidate. layer is its
	// manifest, and layerRef is its candidate reference.
	fromRef  string
	layer    Object
	layerRef string
	// old and next are the two upstream manifests. upstreamRef is the
	// candidate reference of next.
	old, next   Object
	upstreamRef string
	// decisions are the accept decisions of the earlier candidate.
	decisions Array
	// configured is false if conflict_checks has no entry for the head.
	configured bool
	// check is the check of the activation that selects the date, or nil.
	check Object
	// typed is false if the check bundle is not a cel-typed/v1 rule with a
	// string output. Then rule 4 fails.
	typed bool
	// call evaluates the check for one item. It gives the output or an
	// error code.
	call func(itemID string, inputs Object) (output, code any)
}

// checkState applies the check rules 1 to 5. They give the same result for
// each item of one rebase. The result is the reason of the first rule that
// fails, or "".
func checkState(c rebaseCase) string {
	switch {
	case !c.configured:
		return "no_check"
	case c.check == nil:
		return "check_inactive"
	case c.check["suspended"] != false:
		return "check_suspended"
	case !c.typed || !checkRule.agrees(c.check):
		return "invalid_check"
	}
	for _, name := range toStrings(c.check["inputs"].(Array)) {
		if !withinStrings(name, checkInputNames) {
			return "unknown_field"
		}
	}
	return ""
}

// checkResult applies the check rules 6 and 7 to the result of one call.
func checkResult(output, code any) (result, reason string, value, failure any) {
	if _, isString := output.(string); code == nil && !isString {
		output, code = nil, "output_type"
	}
	switch {
	case code != nil:
		return "conflict", "check_error", nil, code
	case output == "clean" || output == "conflict":
		return output.(string), "check_output", output, nil
	}
	return "conflict", "invalid_output", output, nil
}

// judgeRebase makes the rebased manifest text and applies the check rules to
// each item, in the order of the items. It gives the text, the rebase record
// and the input object of each call by item_id.
func judgeRebase(c rebaseCase) (manifest string, record Object, inputs map[string]Object) {
	manifest = rebasedText(c.layer, c.layerRef, c.upstreamRef)
	state := checkState(c)
	inputs = map[string]Object{}
	items := Array{}
	for _, x := range elements(c.layer["items"]) {
		entry := x.(Object)
		id := text(entry["item_id"])
		out := Object{"item_id": id, "result": "conflict", "reason": state, "inputs_ref": nil, "output": nil, "error": nil}
		if state == "" {
			values := itemValues(entry, c.old, c.next)
			call := Object{}
			for _, name := range toStrings(c.check["inputs"].(Array)) {
				call[name] = values[name]
			}
			inputs[id] = call
			out["inputs_ref"] = InputDigest(call)
			out["result"], out["reason"], out["output"], out["error"] = checkResult(c.call(id, call))
		}
		items = append(items, out)
	}
	upstream := object(item(c.layer, "upstream"))
	var check any
	if state == "" {
		check = pick(c.check, checkFields...)
	}
	record = Object{"format": rebaseFormat, "date": c.date,
		"from":      Object{"snapshot_ref": c.fromRef, "candidate": Object{"kind": contentKind, "ref": c.layerRef}},
		"candidate": Object{"kind": contentKind, "ref": textRef(manifest)},
		"upstream": Object{"collection": upstream["collection"], "partition": upstream["partition"], "from_ref": upstream["ref"],
			"ref": c.upstreamRef},
		"decisions": c.decisions, "check": check, "items": items}
	return manifest, record, inputs
}

// rebaseLists gives the item_id values of the clean items and of the
// conflicting items of a rebase record, in the order of the items.
func rebaseLists(record Object) (clean, conflicts Array) {
	clean, conflicts = Array{}, Array{}
	for _, x := range elements(record["items"]) {
		if item(x, "result") == "clean" {
			clean = append(clean, item(x, "item_id"))
		} else {
			conflicts = append(conflicts, item(x, "item_id"))
		}
	}
	return clean, conflicts
}

// replayRebase applies the replay checks of REBASE.md to a stored rebase
// record. stored is nil if the store has no check snapshot of the record.
// call is the call of the replay for one item.
func replayRebase(record, stored Object, build string, call func(itemID string) (output, code any)) Object {
	check, _ := record["check"].(Object)
	switch {
	case check == nil:
		return Object{"replay": "same"}
	case stored == nil || !equal(stored["snapshot_ref"], check["snapshot_ref"]) || !equal(stored["bundle_ref"], check["bundle_ref"]):
		return Object{"replay": "refused", "code": "artifact_unavailable"}
	case build != check["engine_build"]:
		return Object{"replay": "refused", "code": "implementation_unavailable"}
	}
	differs := Array{}
	for _, x := range elements(record["items"]) {
		entry := x.(Object)
		result, reason, output, code := checkResult(call(text(entry["item_id"])))
		if result != entry["result"] || reason != entry["reason"] || !equal(output, entry["output"]) || !equal(code, entry["error"]) {
			differs = append(differs, entry["item_id"])
		}
	}
	if len(differs) > 0 {
		return Object{"replay": "differs", "items": differs}
	}
	return Object{"replay": "same"}
}

// manifestOf gives the manifest object of a content snapshot.
func manifestOf(v *View, snapshot Object) Object {
	value, err := Decode(getRaw(v, item(snapshot, "manifest_ref"), contentMime))
	manifest, ok := value.(Object)
	if err != nil || !ok {
		fail("invalid_record", "the manifest of a content snapshot is not a JSON object", "store")
	}
	return manifest
}

// conflictCheck gives the check function of the Host context for the head
// of a layer.
func (h *Host) conflictCheck(head Object) (function string, configured bool) {
	checks, _ := h.Context["conflict_checks"].(Array)
	for _, x := range checks {
		if entry, _ := x.(Object); equal(entry["head"], head) {
			return text(entry["function"]), true
		}
	}
	return "", false
}

// runCheck calls a check on the inputs of one item, with the identity
// checks of an invocation. It writes no receipt: the rebase record has the
// identity of the check, the input digest and the result of each call.
func (h *Host) runCheck(v *View, check Object, files map[string][]byte, reportRef any, inputs Object) (output, code any) {
	var actual any
	if failed := recoverFault(func() {
		build := must(h.Runtime.Build())
		if !equal(build, check["engine_build"]) {
			fail("implementation_unavailable", "exact replay/execution build unavailable", "runtime")
		}
		if reportRef != nil {
			h.qualifiedBuild(v, Object{"report_ref": reportRef})
		}
		actual = must(h.Runtime.Execute(files, "run", Encode(inputs), nil))
		if !equal(lookupAny(actual, "bundle_ref"), check["bundle_ref"]) || !equal(lookupAny(actual, "implementation_ref"), build) {
			fail("artifact_mismatch", "actual execution identity differs from the check", "runtime")
		}
	}); failed != "" {
		return nil, failed
	}
	if status := lookupAny(actual, "status"); status != "ok" {
		if s, ok := status.(string); ok && s != "" {
			return nil, s
		}
		return nil, "runtime_error"
	}
	return lookupAny(actual, "value"), nil
}

// rebase is the write rebase of REBASE.md. It makes a new candidate of a
// layer on the current upstream head, and a rebase record that lists the
// clean items and the conflicting items. It writes no report, no decision
// and no activation.
func (h *Host) rebase(v *View, q Object) Object {
	limit := h.checkDeadline()
	fromRef := text(item(q, "snapshot_ref"))
	from := h.scoped(v, fromRef, "snapshot")
	upstreamRef, _ := item(q, "upstream").(string)
	if !contentDigest.MatchString(upstreamRef) || !truthy(item(q, "reason")) {
		fail("invalid_request", "upstream must be a candidate reference, and reason is required", "")
	}
	// The request checks, in the order of REBASE.md.
	if snapshotKind(from) != contentKind {
		fail("unsupported_candidate_kind", "only a content candidate has a rebase", "")
	}
	layer := manifestOf(v, from)
	upstream, layered := layer["upstream"].(Object)
	if !layered {
		fail("not_layered", "the manifest of this snapshot has no upstream", "")
	}
	headRef, head := h.upstreamHead(v, upstream)
	approval := h.approval(v, Object{"function": from["function"], "candidate": candidateRef(from)})
	if approval["approved"] != true {
		switch approval["state"] {
		case verdictRejected:
			fail("proposal_rejected", "a verdict on this candidate is a reject", "admission")
		case verdictStale:
			fail("stale_verdict", "the head of this subject has other content than this snapshot", "admission")
		}
		fail("verdicts_required", "the candidate does not have each accept verdict that the verdict policy needs", "admission")
	}
	if head == nil || !equal(item(item(head, "candidate"), "ref"), upstreamRef) {
		fail("stale_upstream", "the upstream of the request is not the candidate reference of the current upstream head", "")
	}
	if equal(upstream["ref"], upstreamRef) {
		fail("already_current", "the candidate is on the current upstream head", "")
	}
	// The old upstream manifest is the manifest of the upstream snapshot
	// that the earlier candidate named at its write.
	oldRef, named := from["upstream_snapshot"].(string)
	if !named {
		fail("invalid_record", "the snapshot of the layer does not name its upstream snapshot", "store")
	}
	old := h.scoped(v, oldRef, "snapshot")
	if !equal(candidateRef(old), Object{"kind": contentKind, "ref": upstream["ref"]}) || !equal(old["function"], head["function"]) {
		fail("invalid_record", "the upstream snapshot of the layer does not have the upstream reference of its manifest", "store")
	}
	// The rebased text has a longer base than a first proposal. It must
	// pass the rules of CONTENT.md, as each proposed manifest does.
	layerRef := text(item(item(from, "candidate"), "ref"))
	if judged := judgeCandidate(Object{"kind": contentKind, "manifest": rebasedText(layer, layerRef, upstreamRef)}); !judged.Valid {
		panic(judged.fault())
	}
	decisions := Array{}
	for _, x := range elements(approval["verdicts"]) {
		if item(x, "state") == verdictCurrent {
			decisions = append(decisions, item(x, "decision_ref"))
		}
	}
	now := h.now()
	date := now[:10]
	c := rebaseCase{date: date, fromRef: fromRef, layer: layer, layerRef: layerRef, old: manifestOf(v, old), next: manifestOf(v, head),
		upstreamRef: upstreamRef, decisions: decisions}
	var function string
	var event Object
	var files map[string][]byte
	if function, c.configured = h.conflictCheck(snapshotHead(from)); c.configured {
		var check Object
		if check, event, c.typed = h.ruleAt(v, function, date); check != nil {
			// A check whose bundle the store cannot give lacks a field.
			// Then rule 4 fails.
			c.check = Object{}
			for _, name := range append(append([]string{}, checkFields...), "suspended", "inputs") {
				if value, has := check[name]; has {
					c.check[name] = value
				}
			}
		}
	}
	if checkState(c) == "" {
		// A check whose files the store cannot give fails each call.
		recoverFault(func() { files = h.files(v, h.scoped(v, c.check["snapshot_ref"], "snapshot")) })
	}
	c.call = func(id string, inputs Object) (output, code any) {
		// A refusal at the limit writes nothing, also the stored inputs.
		limit()
		// Store the inputs first. A call that fails then keeps its replay
		// evidence.
		v.PutRaw("application/json", Encode(inputs))
		if files == nil {
			return nil, "artifact_unavailable"
		}
		return h.runCheck(v, c.check, files, event["report_ref"], inputs)
	}
	manifest, record, _ := judgeRebase(c)
	candidate := object(record["candidate"])
	stored := merge(pick(from, interval4...), Object{"rebase": record, "from_upstream_snapshot": oldRef, "upstream_snapshot": headRef,
		"requester": h.ctx("actor"), "rebased_at": now})
	rebaseRef := v.Put(rebaseKind, stored)
	snapshot := merge(pick(from, interval4...), Object{"candidate": copyObject(candidate), "collection": from["collection"],
		"partition": from["partition"], "base": layerRef, "manifest_ref": v.PutRaw(contentMime, []byte(manifest)),
		"bundle_ref": candidate["ref"], "source_ref": from["source_ref"], "reason": item(q, "reason"), "producer": h.ctx("actor"),
		"stale_mode": lookup(from, "stale_mode", failClosed), "submitted_at": now,
		"upstream": merge(upstream, Object{"ref": upstreamRef}), "upstream_snapshot": headRef, "rebased_from": fromRef, "rebase_ref": rebaseRef})
	for _, name := range []string{"evidence_reference", "evidence", "applicability", "requires"} {
		if value, has := from[name]; has {
			snapshot[name] = value
		}
	}
	ref := v.Put("snapshot", snapshot)
	object(item(v.State, "heads"))[headKey(from["function"], from["scope"])] = ref
	clean, conflicts := rebaseLists(record)
	return Object{"rebase_ref": rebaseRef, "snapshot_ref": ref, "candidate": copyObject(candidate),
		"head":  Object{"kind": contentKind, "collection": from["collection"], "partition": from["partition"]},
		"clean": clean, "conflicts": conflicts}
}

// rebaseView gives the rebase field of the proposal read of a rebased
// snapshot (REBASE.md, Review of a rebased candidate), or nil.
func (h *Host) rebaseView(v *View, snapshot Object) Object {
	ref, has := snapshot["rebase_ref"]
	if !has {
		return nil
	}
	record := object(item(h.scoped(v, ref, rebaseKind), "rebase"))
	clean, conflicts := Array{}, Array{}
	for _, x := range elements(record["items"]) {
		if item(x, "result") == "clean" {
			clean = append(clean, Object{"item_id": item(x, "item_id"), "decisions": record["decisions"]})
		} else {
			conflicts = append(conflicts, Object{"item_id": item(x, "item_id"), "reason": item(x, "reason")})
		}
	}
	return Object{"rebase_ref": ref, "from_snapshot_ref": item(item(record, "from"), "snapshot_ref"), "upstream": record["upstream"],
		"clean": clean, "conflicts": conflicts}
}

// rebaseReplay is the read rebase_replay of REBASE.md, Replay. It builds
// the rebased text and the inputs again from the stored manifests, calls the
// stored check again and writes nothing.
func (h *Host) rebaseReplay(v *View, q Object) Object {
	limit := h.checkDeadline()
	ref := text(item(q, "rebase_ref"))
	stored := h.scoped(v, ref, rebaseKind)
	record := object(item(stored, "rebase"))
	out := Object{"cursor": v.Cursor, "rebase_ref": ref}
	from := h.scoped(v, item(item(record, "from"), "snapshot_ref"), "snapshot")
	layer := manifestOf(v, from)
	upstream := object(item(record, "upstream"))
	layerRef, upstreamRef := text(item(item(from, "candidate"), "ref")), text(upstream["ref"])
	if got := textRef(rebasedText(layer, layerRef, upstreamRef)); got != item(item(record, "candidate"), "ref") {
		return merge(out, Object{"replay": "differs", "items": Array{}, "candidate": Object{"kind": contentKind, "ref": got}})
	}
	check, _ := record["check"].(Object)
	if check == nil {
		// A record without a check has no call, so its replay needs no
		// engine.
		return merge(out, replayRebase(record, nil, "", nil))
	}
	var files map[string][]byte
	var held Object
	inputs := map[string]Object{}
	recoverFault(func() {
		snapshot := h.scoped(v, check["snapshot_ref"], "snapshot")
		files = h.files(v, snapshot)
		held = Object{"snapshot_ref": check["snapshot_ref"], "bundle_ref": snapshot["bundle_ref"]}
	})
	// The check declares its inputs in the manifest of its bundle.
	var names []string
	if manifest, err := Decode(files["manifest"]); err == nil {
		declared, _ := lookupAny(manifest, "caller_variables").(Array)
		for _, x := range declared {
			if name, ok := x.(string); ok {
				names = append(names, name)
			}
		}
	}
	old := manifestOf(v, h.scoped(v, item(stored, "from_upstream_snapshot"), "snapshot"))
	next := manifestOf(v, h.scoped(v, item(stored, "upstream_snapshot"), "snapshot"))
	for _, x := range elements(layer["items"]) {
		values := itemValues(x.(Object), old, next)
		call := Object{}
		for _, name := range names {
			call[name] = values[name]
		}
		inputs[text(item(x, "item_id"))] = call
	}
	// Replay check 1 comes before the read of the engine build.
	build := ""
	if held != nil && equal(held["bundle_ref"], check["bundle_ref"]) {
		build = must(h.Runtime.Build())
	}
	changed := map[string]bool{}
	result := replayRebase(record, held, build, func(id string) (any, any) {
		limit()
		return h.runCheck(v, check, files, nil, inputs[id])
	})
	if result["replay"] != "refused" {
		// An item also differs if the replay builds other inputs than the
		// stored input digest names.
		items, _ := result["items"].(Array)
		for _, x := range items {
			changed[text(x)] = true
		}
		differs := Array{}
		for _, x := range elements(record["items"]) {
			id := text(item(x, "item_id"))
			if changed[id] || InputDigest(inputs[id]) != item(x, "inputs_ref") {
				differs = append(differs, id)
			}
		}
		if len(differs) > 0 {
			result = Object{"replay": "differs", "items": differs}
		}
	}
	return merge(out, result)
}
