# Wire protocol 1.0

This file defines the versioned wire protocol between an application module and the lifecycle. Issue [#83](https://github.com/mohanraj00/entelos/issues/83) owns it. The [technology decision](../../docs/decisions/0001-technology.md) selected JSON with a JSON Schema, length-prefixed frames on a Unix socket, and RFC 8785 for canonical bytes.

[STABILITY.md](../../docs/STABILITY.md) states the compatibility of the protocol. The schemas and vectors of 1.0, 1.1, 1.2, 1.3, 1.4 and 1.5 are stable surfaces.

Versions 1.1 and 1.2 are defined in [approval/APPROVAL.md](approval/APPROVAL.md) for issues [#130](https://github.com/mohanraj00/entelos/issues/130) and [#161](https://github.com/mohanraj00/entelos/issues/161). This file defines the base 1.0 contract. Protocol 1.2 also adds the optional `activate.supersedes` array of event references, with the same shape as `targets` ([#180](https://github.com/mohanraj00/entelos/issues/180)). Its [schema](approval/schema/1.2/activate.schema.json) overrides the 1.0 `activate` schema only for 1.2 requests. Versions 1.0 and 1.1 keep the old schema and refuse the field with `invalid_request` at the protocol stage. [SUPERSESSION.md](supersession/SUPERSESSION.md) defines the unchanged Host rules. The Go Host and sidecar implement all three versions.

Protocol 1.2 adds `decision_events` and optional `decide.fact_reviews` (#158).
The [event spec](events/EVENTS.md) defines the read and its refusal order.
The role is `event_reader`, which permits no other operation. The request has `cursor` (optional) and required
`limit` from 1 to 256. The page has `events`, `next_cursor` and `stream_start`.
The [read schema](approval/schema/1.2/decision_events.schema.json) and
[decide schema](approval/schema/1.2/decide.schema.json) apply only to 1.2.
Versions 1.0 and 1.1 refuse the operation and field with `invalid_request`.
The socket and HTTP adapters call the same Host read as JSONL.

Protocol 1.3 carries the content workflow of [CONTENT.md](content/CONTENT.md) ([#213](https://github.com/mohanraj00/entelos/issues/213)). [Version 1.3](#version-13) defines it. The Go Host and sidecar implement it.

Protocol 1.4 carries the rebase of [REBASE.md](content/REBASE.md) ([#255](https://github.com/mohanraj00/entelos/issues/255)). [Version 1.4](#version-14) defines it. The Go Host and sidecar implement it.

Protocol 1.5 carries the policy verdict of [POLICY.md](policy/POLICY.md) ([#285](https://github.com/mohanraj00/entelos/issues/285)). [Version 1.5](#version-15) defines it. The Go Host and sidecar implement it.

## Files

| Path | Content |
|---|---|
| `schema/envelope.schema.json` | The request envelope, the success and failure responses, and the diagnostic object. |
| `schema/<operation>.schema.json` | One file for each lifecycle operation. `$defs/request_body` is the request body. `$defs/result` is the `result` of a success response. |
| `approval/schema/1.3/*.schema.json` | The 1.3 schemas. Each one overrides the earlier schema of the same operation, for requests of 1.3 and higher. |
| `approval/schema/1.4/*.schema.json` | The 1.4 schemas: the two operations of the rebase, and the override of `proposal` for requests of 1.4. |
| `vectors/session-*.json` | Golden request and response vectors. |
| `vectors/jcs.json` | RFC 8785 canonical form vectors. |
| `vectors/envelope-schema.json` | Valid and invalid values for the envelope definitions. |
| `test_protocol.py` | The vector runner. It runs the session vectors through the socket of the Go sidecar. `verify.py` runs it as the `sidecar-protocol` check. |
| `../lifecycle-core/protocol/` | The Go adapter. `../lifecycle-core/cmd/entelos-sidecar` serves it on a Unix domain socket. |

## Unix socket authentication

On the sidecar socket, prefix **each request frame** with the four ASCII bytes
`ENT1` and the 64 lowercase ASCII hex digits of the operator's token. Send
the frame length and JSON immediately after those 68 bytes, with no newline
or separator. The prelude is outside the frame length. Responses use the
ordinary frame format below.

The sidecar checks the prelude and the current token before reading the frame
length or JSON. A missing or wrong credential gets one `unauthenticated`
response with `request_id` set to `""` and diagnostic stage
`authentication`, then the sidecar closes the connection. The Host receives
no request and writes no record. The first byte must arrive within 30 seconds
of opening a connection. Once a prelude starts, it must finish within 30
seconds. An authenticated connection can stay idle between requests. A clean
EOF between requests ends the stream.

The operator configures and rotates the token with
[`--token-file`](../lifecycle-core/README.md#sidecar). This prelude is required
starting with v0.3.0. Clients written for v0.2.0 must change their request
framing before calling the v0.3.0 sidecar. The JSON messages remain at version 1.0.

## Frame

A frame is a 4-byte unsigned big-endian length `N`, then `N` bytes of UTF-8 JSON.

- `N` must be from 1 to 1048576. If `N` is 0 or more than 1048576, the receiver sends one `invalid_frame` response and closes the connection.
- A read can return fewer bytes than requested. The receiver reads again until it has the full header or payload. Only the end of the stream ends a frame early.
- If the stream ends inside a header or inside a payload, the receiver sends one `invalid_frame` response and closes the connection.
- A write can accept fewer bytes than supplied. The receiver writes again until it has written the full frame.
- A response frame also obeys the bound of 1048576 bytes. If a result is larger than the bound, the receiver sends `response_too_large` in its place.
- One request frame gets one response frame, in the same order.
- The receiver encodes each response in the RFC 8785 canonical form.

## Request

```json
{"protocol":"1.0","request_id":"r-1","operation":"describe","body":{"function":"record.visible","date":"2026-11-15"}}
```

| Field | Rule |
|---|---|
| `protocol` | `"MAJOR.MINOR"`. |
| `request_id` | A string of 1 to 128 characters. The caller chooses it. The response echoes it. |
| `operation` | The name of one lifecycle operation. |
| `body` | An object. The schema of the operation defines its fields. |

The receiver rejects these payloads with `invalid_request`:

- JSON that is not valid UTF-8, or that is not one object;
- a duplicate key;
- a number that is not an integer, or an integer outside ±(2^53 − 1);
- an unknown top-level field, a missing field or a field of the wrong type;
- a string that does not match its schema pattern.

The number rule applies at every depth, including in evidence attachments in 1.2 over the socket and HTTP. A number with a decimal point or exponent is refused, even if its value is a whole number. [EVIDENCE.md](evidence/EVIDENCE.md#numbers) defines the integer units that evidence producers use.

Each schema `pattern` starts with `^` and ends with `$`. The pattern must match the full string, as in ECMA-262. A trailing newline does not match `$`. For example, `"2026-11-15\n"` and `"1.0\n"` are invalid.

A write operation also needs `expected_revision` and `request_key` in its body. A read operation must not have them. The `x-entelos-access` value in each schema file shows the access type. The host context (actor, roles, scope) never comes from a request.

## Version rule

The receiver checks the version first, before all other fields.

- If `protocol` is missing or does not agree with the pattern, the response is `invalid_request`.
- If the major version is not 1, the response is `unsupported_version`.
- If the minor version is more than 0, the response is `unsupported_version`. A later minor version can add fields, and this receiver rejects unknown fields.

Each response has `"protocol":"1.0"`, which is the version of the receiver.

## Response

A success:

```json
{"protocol":"1.0","request_id":"r-1","status":"ok","result":{}}
```

A failure:

```json
{"protocol":"1.0","request_id":"r-1","status":"out_of_scope","diagnostic":{"code":"out_of_scope","stage":"resolve","message":"no enabled revision for the exact function/scope/date"}}
```

- `status` is `ok` or the diagnostic code.
- `message` has a maximum of 1024 characters. A character is one Unicode code point, as in JSON Schema `maxLength`. The receiver truncates a longer message.
- Each diagnostic must encode as UTF-8. If a message contains a lone surrogate, the receiver writes it as a backslash escape.
- A success always echoes a valid `request_id` of 1 to 128 characters.
- If the receiver cannot read a valid `request_id`, the response has `"request_id":""`.
- A write success has `result` = `{"cursor":…,"result":…,"reused":…}`. `reused` is `true` for an idempotent retry with the same `request_key` and the same payload.

## Diagnostics

`stage` tells where the failure occurred:

| Stage | Source |
|---|---|
| `authentication` | The Unix socket token was missing, invalid or unavailable. The Host did not get the request. |
| `protocol` | The frame, the envelope, the body schema or the version rule of a content subject. The Host did not get the request, except for the `proposal` read of [version 1.3](#version-13). |
| `authority` | The host roles do not permit the operation. |
| `host` | The Host failed with an unexpected error (`internal_error`). The message has no exception text and no paths. |
| `lifecycle`, `admission`, `resolve`, `runtime`, `store`, `codec` | The Host and the store. The codes are the existing `Fault` codes of the lifecycle core in `src/lifecycle-core`. |

The protocol adds `unauthenticated`, `unsupported_version`, `unsupported_subject`, `invalid_frame`, `response_too_large` and `internal_error`. The receiver also sends `internal_error` if a Host result is outside the value domain, for example a float or an object key that is not a string. All other codes are the existing `Fault` codes, for example `invalid_request`, `forbidden`, `out_of_scope`, `invalid_interval`, `stale_revision`, `idempotency_conflict`, `artifact_unavailable`, `activation_expired` and `activation_revoked`.

`message` is text for a person. A program must use `code` and `stage`. The vectors do not compare `message`.

## Vectors

Each `session-*.json` file has a host `context` and ordered `steps`. The runner makes a fresh empty store for each file and runs the steps in order. A step gives one of these inputs:

- `request`: an object. The runner encodes it in the canonical form.
- `payload_text` or `payload_hex`: the exact payload bytes of one frame.
- `stream_hex`: the exact bytes of a stream with zero or more frames. The expected value is the list of responses. If the step has `read_size`, each read returns a maximum of `read_size` bytes. If the step has `write_size`, each write accepts a maximum of `write_size` bytes. A stream step names its `operation`, so that the runner can check each success result.
- `request` with `pad_to`: the runner adds one unknown field to the envelope or to the body (`pad_to.in`). The field name is `pad_to.key_prefix` followed by padding, so the canonical payload is exactly `pad_to.size` bytes.

The expected response must be equal to the actual response, with these markers:

| Marker | Where | Meaning |
|---|---|---|
| `{"$capture":"name"}` | expected | A nonempty string. The first use binds the name. A later use must be equal. |
| `{"$use":"name"}` | request | The bound value. |
| `{"$type":"string"}` | expected | Any string. |

The runner also checks that each response frame is in the frame bound. It checks each response against the envelope schema and each success result against the result schema of its operation. It compares the exact payload bytes of each frame with the canonical bytes of its object. Before the sessions, the runner checks its own RFC 8785 encoder on `vectors/jcs.json` and its own schema check on `vectors/envelope-schema.json`.

The Go tests do the checks that need a Host in the process. `schema_test.go` checks that each Host operation has one schema file with the same fields as the Host table. In `protocol/adapter_test.go`, a stub Host with a result over the frame bound must give `response_too_large`. A stub Host that panics, a stub Host that returns a float, and a stub Host that returns a value outside the value domain must each give one `internal_error` frame.

If a session file has an error, the runner keeps its store directory under the work directory and lists it in `kept_stores`. An error record keeps the full exception text and the traceback.

## Go sidecar

The Go sidecar (#84) passes the vector files:

- `test_protocol.py --sidecar <binary> --runtime <cel-handoff>` starts a new sidecar process for each session file, with the `context` of the file and a new store. Each frame step uses a new connection. After the response, the runner sends a probe frame with the version `9.0`. If the connection is open, the probe gets `unsupported_version`. If the connection is closed, the stream ends. Thus the runner sees `close`. A stream step sends the bytes in parts of `read_size` bytes and reads the output in parts of `write_size` bytes.
- The runner also checks that the socket file has mode 0600, that each payload is canonical, and that the sidecar removes its socket file and exits with status 0 after SIGTERM.
- A self-test gives the runner a wrong response, a close that the step does not expect and a close that does not occur. The runner must report all three.
- The Go tests in `src/lifecycle-core/protocol/` run all vector files in the process, with short reads and short writes, and the stub Host checks.

## Version 1.3

Version 1.3 carries the content workflow on the socket and on the HTTP binding. The schemas in [`approval/schema/1.3/`](approval/schema/1.3/) override the earlier schema of the same operation, only for 1.3 requests. Each other operation keeps its latest earlier schema.

| Operation | Change in 1.3 |
|---|---|
| `propose` | The optional field `candidate`, with `{"kind":"cel-bundle","bundle":{…}}` or `{"kind":"content","manifest":"…"}`. The fields `function`, `base_snapshot` and `bundle` become optional in the schema. The result can have `candidate` and `head`, and `bundle_ref` becomes optional. |
| `activate` | The optional field `applicability`, an object with one member for each `item_id`. Each member is an object of field names. Each field has 1 or more level strings of 1 to 256 characters. |
| `proposal` | The `bundle` of a content proposal has the one file `content`, with the exact manifest text. |
| `resolve` | The selection of a content subject has `candidate`, `collection` and `partition`. It has no `engine_build`. It has `applicability` if the event has the field. |
| `evidence` | The new reviewer read of [EVIDENCE.md](evidence/EVIDENCE.md#the-evidence-read). |
| `promotion` | The new reviewer read of [PROMOTION.md](promotion/PROMOTION.md#the-promotion-read). |
| `approval` | The new read of [VERDICT.md](verdict/VERDICT.md), with the role `reader`. |

These rules apply:

- The Host applies the candidate rules of [CONTENT.md](content/CONTENT.md#requests). A body with `candidate` and `bundle` gets `invalid_request` at the stage `lifecycle`. A content candidate with `function` or `base_snapshot` gets the same refusal.
- A CEL bundle body without `function`, `base_snapshot` or `bundle` agrees with the 1.3 schema, and the Host refuses it with `invalid_request` at the stage `lifecycle`. In 1.2, the schema refuses the same body at the stage `protocol`.
- Versions 1.0, 1.1 and 1.2 refuse `propose.candidate`, `activate.applicability` and the three reads with `invalid_request` at the stage `protocol`. The Host does not get the request.
- The three reads have the roles and the scope checks of the Host. They give the same result as the Host-only reads of the earlier Host.
- A request with a version that is higher than the highest supported version gets `unsupported_version` with `"protocol":"1.0"`. With the 1.3 schemas, the first such version was 1.4. [Version 1.4](#version-14) moves it to 1.5, and [version 1.5](#version-15) moves it to 1.6.
- Versions 1.0, 1.1 and 1.2 refuse a `resolve` and a `proposal` of a content subject with `unsupported_subject` at the stage `protocol` ([#231](https://github.com/mohanraj00/entelos/issues/231)). The schemas of these versions do not describe a content result. A `resolve` with a `function` that starts with `content:` gets the refusal before the Host gets the request. A `proposal` goes to the Host, because only the snapshot tells the kind. The read publishes no state, and the adapter refuses a result with a content snapshot. A Host refusal of the read, for example `artifact_unavailable`, comes first. The result of a CEL subject does not change in each version. Protocol 1.0 has no `proposal` read.

These stable files change:

| File | Change | Reason |
|---|---|---|
| `schema/envelope.schema.json` | `success.protocol` and `failure.protocol` use `enum` `["1.0","1.1","1.2","1.3"]`. | A 1.3 response is valid. |
| `vectors/envelope-schema.json` | The cases `success-version-1.3` and `failure-version-1.3` become valid. The new cases `success-version-1.4` and `failure-version-1.4` are invalid. | 1.3 is now supported, and 1.4 is the first unsupported minor version. |
| `vectors/session-envelope.json` | Step `higher-minor` sends `"1.4"`. It still expects `unsupported_version` with `"1.0"`. | The same reason. |
| `approval/vectors/approval-version.json` | Step `minor-3` becomes `minor-4` and sends `"1.4"`. It still expects `unsupported_version` with `"1.0"`. | The same reason. |

[`vectors/session-legacy-content.json`](vectors/session-legacy-content.json) has 10 steps for the `unsupported_subject` rule. They propose a content candidate in 1.3, refuse its `proposal` in 1.1 and 1.2 and a `resolve` of its subject in 1.0, 1.1 and 1.2, and send a 1.3 `resolve` and a 1.2 `proposal` of an unknown snapshot to the Host.

[`vectors/session-content.json`](vectors/session-content.json) has 19 steps. They refuse the new fields and reads in 1.0 and 1.2, run a content `propose` and its retry, give three Host refusals, read `evidence`, `approval` and `promotion`, and refuse three invalid `applicability` values at the protocol stage. The candidate `ref` of the expected values is the SHA-256 digest of the exact manifest text, which a person computed outside the Host. The sidecar has the CEL runner, which does not qualify content, so these steps stop before `qualify`.

`TestContentWorkflowOnTheWire` in `../lifecycle-core/protocol/` installs a stub content runner. It runs one content proposal from `source` to `resolve` through the Unix socket and through the HTTP binding with a static token and with a signed claim. It also shows that a 1.2 `activate` cannot confirm the values, so the Host refuses it with `applicability_mismatch`. After the activation, it shows that 1.0 to 1.2 refuse the `resolve` of the subject and 1.1 and 1.2 refuse the `proposal` of the snapshot with `unsupported_subject`.

Limits of 1.3:

- The sidecar installs only the CEL runner. Thus a content proposal through the sidecar gets no passed report. An embedding host installs its own runner, as the test does.
- The content manifest, the evidence document and the applicability values stay experimental formats. The 1.3 schemas check their shape on the wire, not their rules.

## Version 1.4

Version 1.4 carries the rebase of [REBASE.md](content/REBASE.md) on the socket and on the HTTP binding ([#255](https://github.com/mohanraj00/entelos/issues/255)). It also carries the prerequisites of [PREREQUISITE.md](content/PREREQUISITE.md) in two reads ([#256](https://github.com/mohanraj00/entelos/issues/256)). The schemas in [`approval/schema/1.4/`](approval/schema/1.4/) add two operations and override the schemas of `proposal` and `resolve`, only for 1.4 requests. Each other operation keeps its latest earlier schema.

| Operation | Change in 1.4 |
|---|---|
| `rebase` | The new write of [REBASE.md](content/REBASE.md#operation), with the role `author`. The body has `snapshot_ref`, `upstream` and `reason`. The result has `rebase_ref`, `snapshot_ref`, `candidate`, `head`, `clean` and `conflicts`. |
| `rebase_replay` | The new read of [REBASE.md](content/REBASE.md#replay), with the role `reviewer`. The body has `rebase_ref` and the optional `cursor`. The result has `replay`, with `items`, `code` or `candidate` as REBASE.md says. |
| `proposal` | The result of a rebased snapshot has the field `rebase`, with the clean items and the conflicting items apart. The result of a snapshot with prerequisites has the field `requires`. |
| `resolve` | The selection of a content candidate with prerequisites has the field `requires`. |

These rules apply:

- Versions 1.0 to 1.3 refuse `rebase` and `rebase_replay` with `invalid_request` at the stage `protocol`. The Host does not get the request.
- Versions 1.0 to 1.3 do not give the `rebase` field of a `proposal` result. The schemas of these versions do not describe it. The adapter removes the field from the result. The other fields of the result do not change. Versions 1.0 to 1.2 refuse the `proposal` of a content snapshot, as [version 1.3](#version-13) says.
- The schema of `rebase` refuses a body without `reason`, and an `upstream` that is not `sha256:` and 64 lowercase hex digits, at the stage `protocol`. The Host applies the request checks of [REBASE.md](content/REBASE.md#request-checks).
- The two operations have the roles and the scope checks of the Host. They give the same result as the Host operations.
- The 1.4 schemas check the shape of the values on the wire. A `reason` of a conflicting item is a lowercase name, and the `code` of a refused replay is a string. The schemas do not list the reasons and the codes, because the rebase record is an experimental format.
- The `record` read with the kind `rebase` gives the store record of a `rebase_ref`, with the rebase record in its field `rebase`. Each version has this read. Its schema checks only the `format` of the record.
- A layer manifest is text in the `candidate` field of `propose`. Thus version 1.3 also carries the `propose` of a layer candidate, and its `proposal` read gives the snapshot with the layer fields.
- The field `requires` is a list of 1 to 16 entries, in the order of the manifest. Each entry has `collection`, `partition`, `ref` and the boolean `selected` ([PREREQUISITE.md](content/PREREQUISITE.md#reads)). Versions 1.0 to 1.3 do not give the field in a `proposal` result or in a `resolve` result. The adapter removes it. The other fields of the result do not change.
- A manifest with `requires` is text in the `candidate` field of `propose`. Thus version 1.3 also carries the `propose` of a dependent candidate. `activate` applies the activation check for each version, and each version gets the refusal `prerequisite_not_active` at the stage `admission`.
- A request with the version 1.5 or higher gets `unsupported_version` with `"protocol":"1.0"`. [Version 1.5](#version-15) moves this first unsupported version to 1.6.

These stable files change:

| File | Change | Reason |
|---|---|---|
| `schema/envelope.schema.json` | `success.protocol` and `failure.protocol` use `enum` `["1.0","1.1","1.2","1.3","1.4"]`. | A 1.4 response is valid. |
| `vectors/envelope-schema.json` | The cases `success-version-1.4` and `failure-version-1.4` become valid. The new cases `success-version-1.5` and `failure-version-1.5` are invalid. | 1.4 is now supported, and 1.5 is the first unsupported minor version. |
| `vectors/session-envelope.json` | Step `higher-minor` sends `"1.5"`. It still expects `unsupported_version` with `"1.0"`. | The same reason. |
| `vectors/session-content.json` | Step `version-1.4-unsupported` becomes `version-1.5-unsupported` and sends `"1.5"`. It still expects `unsupported_version` with `"1.0"`. | The same reason. |
| `approval/vectors/approval-version.json` | Step `minor-4` becomes `minor-5` and sends `"1.5"`. It still expects `unsupported_version` with `"1.0"`. | The same reason. |

[`vectors/session-rebase.json`](vectors/session-rebase.json) has 15 steps. They refuse the two operations in 1.0 and 1.3, propose a menu and a layer of house notes on it, and refuse three `rebase` bodies and one `rebase_replay` body at the stage `protocol`. They also give four Host refusals: `artifact_unavailable` for an unknown snapshot and for an unknown rebase record, `not_layered` for the menu, and `verdicts_required` for the layer. The manifests and their candidate `ref` values are those of [`content/vectors/rebase-cases.json`](content/vectors/rebase-cases.json).

`TestRebaseOnTheWire` in `../lifecycle-core/protocol/` installs a stub content runner. It runs one layer candidate from `propose` to a `rebase` and its `rebase_replay` through the Unix socket and through the HTTP binding with a static token and with a signed claim. The Host of the test has no conflict check, so each item is a conflicting item with the reason `no_check`. The test compares the rebased candidate `ref` with the vectors of REBASE.md. It also shows the `rebase` field of the 1.4 `proposal` read, the 1.3 read without the field, the `record` read of the rebase record, and the refusals `verdicts_required`, `stale_upstream`, `stale_verdict` and `forbidden`. `TestRebaseLifecycleOnCEL` in `../lifecycle-core/` runs a conflict check on the CEL engine, in the Go Host.

[`vectors/session-prerequisite.json`](vectors/session-prerequisite.json) has 7 steps. They propose a recipe, refuse a card manifest that names its own head and one whose entries are not in ascending order with `invalid_content`, propose a card with a prerequisite in 1.3, and refuse the `resolve` of the card subject, which has no activation. The manifests and their candidate `ref` values are those of [`content/vectors/prerequisite-cases.json`](content/vectors/prerequisite-cases.json).

`TestPrerequisiteOnTheWire` in `../lifecycle-core/protocol/` installs a stub content runner. It runs a recipe and a card that names it from `propose` to `resolve` through the Unix socket and through the HTTP binding with a static token and with a signed claim. It shows the refusal `prerequisite_not_active` in 1.3 and in 1.4, the `requires` field of the 1.4 `proposal` and `resolve` reads with `selected` false and true, and the 1.3 reads without the field. `TestRequiresFieldNeedsProtocol14` shows that the adapter removes only that field.

Limits of 1.4:

- The sidecar installs only the CEL runner. Thus a layer candidate through the sidecar gets no passed report and no verdict, and its `rebase` gets `verdicts_required`. An embedding host installs its own runner, as the test does.
- No session vector has a `rebase` with a result, for the same reason. The Go test has it.
- No vector on the wire has `unsupported_candidate_kind`, a clean item or a replay with a check. The vectors of REBASE.md and the Go Host tests have them.
- No session vector has an activation of a content candidate, for the same reason. Thus no session vector has `prerequisite_not_active` or a read with `requires`. The Go test has them.
- The rebase record and the layer fields stay experimental formats. The 1.4 schemas check their shape on the wire, not their rules.
- The `rebase` field of a `proposal` result repeats the decisions for each clean item. A result over the frame bound gets `response_too_large`, as each result does. Then the `record` read gives the rebase record.
- A `rebase` and a `rebase_replay` of a record with a check call the engine one time for each item. A manifest can have 1024 items. The adapter holds its lock for the full request. Thus one request has a time limit for its check calls, 30 seconds by default. Over the limit, the result is `rebase_timeout` with the stage `runtime` ([REBASE.md](content/REBASE.md#time-limit)). Then the adapter takes the next request.

## Version 1.5

Version 1.5 carries the policy verdict of [POLICY.md](policy/POLICY.md) on the socket and on the HTTP binding ([#285](https://github.com/mohanraj00/entelos/issues/285)). The schemas in [`approval/schema/1.5/`](approval/schema/1.5/) add two operations. Each other operation keeps its latest earlier schema, so a 1.4 request and its result do not change.

| Operation | Change in 1.5 |
|---|---|
| `policy_decide` | The new write of [POLICY.md](policy/POLICY.md#policy_decide), with the role `reviewer`. The body has only `report_ref`, with `expected_revision` and `request_key`. The result has `policy_verdict_ref` and `verdict`, and `decision_ref` for an accept or a refuse. |
| `policy_replay` | The new read of [POLICY.md](policy/POLICY.md#policy_replay), with the role `reviewer`. The body has `policy_verdict_ref` and the optional `cursor`. The result has `replay`, with `outcome` for `differs` and `code` for `refused`. |

These rules apply:

- Versions 1.0 to 1.4 refuse `policy_decide` and `policy_replay` with `invalid_request` at the stage `protocol`. The Host does not get the request.
- The body of `policy_decide` has no input, no outcome and no reason. The Host calls the active policy, and the policy gives the outcome. The schema refuses a body with another field at the stage `protocol`.
- The two operations have the roles and the scope checks of the Host. They give the same result as the Host operations. The policy verdict record names the principal of the request as `requester`.
- The 1.5 schemas check the shape of the values on the wire. The `verdict` of the result has `format`, `kind`, `outcome` and `reason`. The `reason` is a lowercase name. The schema does not list the reasons and the codes, and it does not define the other fields of the verdict, because the policy verdict is an experimental format.
- The `record` read with the kind `policy_verdict` gives the store record of a `policy_verdict_ref`. Each version has this read.
- A request with the version 1.6 or higher gets `unsupported_version` with `"protocol":"1.0"`.

These stable files change:

| File | Change | Reason |
|---|---|---|
| `schema/envelope.schema.json` | `success.protocol` and `failure.protocol` use `enum` `["1.0","1.1","1.2","1.3","1.4","1.5"]`. | A 1.5 response is valid. |
| `vectors/envelope-schema.json` | The cases `success-version-1.5` and `failure-version-1.5` become valid. The new cases `success-version-1.6` and `failure-version-1.6` are invalid. | 1.5 is now supported, and 1.6 is the first unsupported minor version. |
| `vectors/session-envelope.json` | Step `higher-minor` sends `"1.6"`. It still expects `unsupported_version` with `"1.0"`. | The same reason. |
| `vectors/session-content.json` | Step `version-1.5-unsupported` becomes `version-1.6-unsupported` and sends `"1.6"`. It still expects `unsupported_version` with `"1.0"`. | The same reason. |
| `approval/vectors/approval-version.json` | Step `minor-5` becomes `minor-6` and sends `"1.6"`. It still expects `unsupported_version` with `"1.0"`. | The same reason. |

[`vectors/session-policy.json`](vectors/session-policy.json) has 10 steps. They refuse the two operations in 1.0 and 1.4, and refuse three `policy_decide` bodies and one `policy_replay` body at the stage `protocol`. They also give two Host refusals: `artifact_unavailable` for an unknown report and for an unknown policy verdict.

`TestPolicyOnTheWire` in `../lifecycle-core/protocol/` installs a stub runner and a fake engine that gives the stated policy output. A person approves and activates a policy. Then the policy decides one qualified item through the Unix socket and through the HTTP binding with a static token and with a signed claim. The test shows the accept with its decision, the `requester` of the record, the refusals `forbidden` and `duplicate_verdict`, the activation of the accept, a `policy_replay` with `same` and with `differs`, and the refusals of versions 1.0 and 1.4. `TestPolicyVerdictLifecycleOnCEL` in `../lifecycle-core/` runs a typed policy on the CEL engine, in the Go Host.

Limits of 1.5:

- The sidecar installs only the CEL runner. Thus a content item gets no passed report through the sidecar, and its `policy_decide` needs an embedding host with an application runner, as [version 1.4](#version-14) says for a layer candidate.
- No session vector has a `policy_decide` with a result, because the sidecar of the vectors has no policy activation. The Go test has it.
- The policy verdict record stays an experimental format. The 1.5 schemas check its shape on the wire, not its rules.
- A `policy_decide` and a `policy_replay` call the engine one time.

## Limits

- The vectors do not run a rule. `describe` with an activation, `qualify`, `load`, `invoke`, `replay` and `restate` are checked only by their schemas. The [sidecar client](../../examples/sidecar-client/README.md) runs `qualify`, `describe`, `load` and `invoke` through the socket with the pinned runtime, but it is an example, not a vector.
- A record object inside a result (`record`, `receipt`, `report`) must have `format: "entelos.record/1"`. A receipt in the `invoke`, `replay`, `restate` and `receipt` results must also have `stale` (a boolean), `stale_mode` (`fail_closed` or `continue_stale`) and `stale_reason` (`expired`, `revoked` or an empty string), `executor_id` (a nonempty string) and `log_cursor` (an integer). The schemas do not define the other fields of a record. The `state` object has the type `object` only.
- The validator supports only the JSON Schema keywords that the files in `schema/` use.
