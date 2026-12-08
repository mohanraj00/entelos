# Rebase of a content candidate `entelos.rebase/1`

This file specifies the rebase of a layered content candidate on a new upstream head. Issue [#255](https://github.com/mohanraj00/entelos/issues/255) tracks it. A rebase makes a new candidate on the new head and sends only the conflicting items back to review.

Status: **implemented in the Go Host, unstable**. The Host reads the two layer fields, and it has the write `rebase` and the read `rebase_replay` ([`rebase.go`](../../lifecycle-core/rebase.go)). Wire protocol 1.4 carries the two operations ([PROTOCOL.md](../PROTOCOL.md#version-14)). The schemas and the vectors in this directory are the contract. The vectors have expected values that a person wrote from this text. No candidate output made them. [`check_rebase.py`](check_rebase.py) applies the rules of this file to the vectors, without a Host. The Go tests of `src/lifecycle-core` run the same vectors on the rule functions and on a Host. [CONTENT.md](CONTENT.md) specifies the content manifest.

## Terms

| Term | Meaning |
|---|---|
| Layer | A content head whose items depend on the items of a second content head. |
| Upstream head | The content head that a layer depends on. |
| Layer candidate | A content candidate whose manifest has the field `upstream`. |
| Rebase | The write that makes a new layer candidate on a new upstream head. |
| Conflict check | A CEL rule of the profile `cel-typed/v1` with a `string` output. It decides `clean` or `conflict` for one item. |
| Clean item | An item that the conflict check found independent of the upstream change. It keeps a link to its earlier verdict. |
| Conflicting item | An item that goes back to review. |

## Example

A recipe app has a shared base menu, the head `content:menu/base`. Each kitchen has a collection of house notes, for example the head `content:house-notes/kitchen-a`. The notes are a layer on the base menu. The note `note-soup` names the dish `dish-soup` in `depends_on`.

The base menu changes the soup. The rebase of the approved notes makes a new candidate on the new menu head. The conflict check finds that `note-soup` names a changed dish, so that note is a conflicting item. The other notes are clean items. The kitchen approver examines one note, gives a verdict on the new candidate and activates it. The case `one-conflict` of the vectors is this example.

## Decision

1. A layer manifest names its upstream head and the candidate `ref` of that head. Thus a rebase changes the manifest text and gives a new candidate `ref`.
2. An item can name the upstream items that it depends on.
3. The Host makes the text of the rebased manifest. It changes only `base` and `upstream.ref`. It does not change an item.
4. The application gives the conflict check as a typed function. The Host context names the function for the head of the layer. The function goes through `propose`, `qualify`, a human `decide` and `activate`, as each rule does.
5. The Host builds the inputs of the check from the manifests. A producer or a caller cannot supply an input value.
6. The Host fails closed. If the check is absent, suspended or not valid, or a call gives an error, the item is a conflicting item.
7. A rebase writes a snapshot and a rebase record. It writes no report, no decision and no activation. The rebased candidate needs a qualification, a verdict and an activation record ([ACTIVATION.md](../activation/ACTIVATION.md)), as each candidate does.
8. A clean item does not carry a verdict to the new candidate. The rebase record links each clean item to the accept decisions of the earlier candidate. Thus the reviewer of the new candidate examines the conflicting items only.
9. A replay of a rebase record gives the same result from the same stored inputs.

Decision 8 keeps the verdict rule of [CONTENT.md](CONTENT.md#candidate-reference): a changed manifest has a new reference, and a verdict never moves to changed bytes.

## Layer fields

The two fields are optional fields of the content manifest of version 1. They come into version 1 by the rule of [CONTENT.md](CONTENT.md#versions) for an unstable version. [`schema/manifest.schema.json`](schema/manifest.schema.json) gives their shape.

| Field | Type | Rule |
|---|---|---|
| `upstream` | object | Optional. The upstream head of the layer. |
| `upstream.collection`, `upstream.partition` | string | The names of the upstream head. The same characters as `collection`. |
| `upstream.ref` | string | The candidate `ref` of the upstream head that the author used. `sha256:` and 64 lowercase hex digits. |
| `items[].depends_on` | array | Optional. 1 to 64 `item_id` values of the upstream manifest, in strictly ascending order. |

A manifest without the two fields keeps its bytes and its `ref`. An item without `depends_on` depends on no upstream item.

## Layer rules

A reader applies these rules after rule 16 of [CONTENT.md](CONTENT.md#rules). The first rule that fails gives the result. A layer field with the wrong shape fails rule 9 (`schema`), and an unknown member name in `upstream` fails rule 8 (`unknown_field`).

| Step | Rule | Result |
|---|---|---|
| 17 | `upstream` does not name the `collection` and the `partition` of the manifest. | `invalid_content`, rule `upstream` |
| 18 | If an item has `depends_on`, the manifest has `upstream`. | `invalid_content`, rule `depends_on` |
| 19 | Each `depends_on` is in strictly ascending order, by Unicode code point. | `invalid_content`, rule `depends_order` |

Rule 19 also refuses an `item_id` that occurs two times in one `depends_on`.

For a layer candidate, `propose` applies one more check after the `stale_base` check. The upstream subject must be a subject that the Host serves, in the scope of the Host. Else `propose` refuses with `out_of_scope`. The `upstream.ref` must be the candidate `ref` of the current head of the upstream subject. Else `propose` refuses with `stale_upstream`. An upstream subject with no proposal also gives `stale_upstream`. The snapshot of a layer candidate has the field `upstream`, with the `upstream` object of the manifest. It also has the field `upstream_snapshot`, with the reference of the upstream head snapshot that the Host read.

The Host does not check that an `item_id` of `depends_on` is in the upstream manifest. The check input `removed` shows such an item.

## Operation

`rebase` is a write of the role `author`. The body is `{"snapshot_ref", "upstream", "reason", "expected_revision", "request_key"}`. `snapshot_ref` is the snapshot of the approved layer candidate. `upstream` is the candidate `ref` of the new upstream head.

If all of the request checks pass, the Host does these steps in one write:

1. It makes the rebased manifest text and its candidate `ref`.
2. It applies the check rules to each item of the manifest, in the order of the items.
3. It writes a record of the store kind `rebase` with the rebase record of this file.
4. It writes a snapshot of the new candidate. The snapshot has the interval, the `source_ref`, the `stale_mode`, the `evidence`, the `evidence_reference`, the `applicability` and the `requires` ([PREREQUISITE.md](PREREQUISITE.md)) of the earlier snapshot, and the `reason` of the request. It has `rebased_from` with the earlier `snapshot_ref` and `rebase_ref` with the reference of the record. It has `upstream` with the new `ref` and `upstream_snapshot` with the new upstream head snapshot. The new snapshot becomes the head of the layer.

The result is `{"rebase_ref", "snapshot_ref", "candidate", "head", "clean", "conflicts"}`. `clean` and `conflicts` are lists of `item_id` values, in the order of the items.

After the write, the head of the layer is the new snapshot. Thus each verdict on the earlier candidate is `stale` ([VERDICT.md](../verdict/VERDICT.md)). An activation of the earlier candidate stays as it is. The rebase does not change the dated selection.

## Request checks

The snapshot must be in the scope of the Host. Else the result is `out_of_scope`. The `upstream` of the request must be a candidate `ref`, and the `reason` must not be empty. Else the result is `invalid_request`. Then the Host applies these checks in this order. The first check that fails gives the result. Each failure is a refusal, and the Host writes no record.

| Step | Check | Result |
|---|---|---|
| 1 | The snapshot is a content snapshot. | `unsupported_candidate_kind` |
| 2 | The manifest of the snapshot has `upstream`. | `not_layered` |
| 3 | No verdict on the candidate is a reject. | `proposal_rejected` |
| 4 | The head of the layer has the candidate of the snapshot. | `stale_verdict` |
| 5 | The candidate has a current accept that satisfies the verdict requirement. Its snapshot meets the verdict policy. | `verdicts_required` |
| 6 | The `upstream` of the request is the candidate `ref` of the current head of the upstream subject. | `stale_upstream` |
| 7 | The `upstream` of the request is not the `upstream.ref` of the manifest. | `already_current` |

After check 2, the upstream subject of the layer must be a subject that the Host serves. Else the result is `out_of_scope`.

After check 7, the rebased manifest text must pass the rules of [CONTENT.md](CONTENT.md#rules). Its `base` is longer than the empty `base` of a first proposal, so a text near the size limit can fail rule `too_large`. Then the result is `invalid_content` with the rule, and the Host writes no record.

Checks 3 to 5 together are the `approved` result of the `approval` read ([VERDICT.md](../verdict/VERDICT.md), [KINDS.md](../verdict/KINDS.md)). If the read gives `approved`, the three checks pass. Else the state `rejected` fails check 3, the state `stale` fails check 4, and each other state fails check 5. Check 6 refuses a request for a head that moved again before the write. The caller reads the new head and sends a new request.

## Rebased manifest

The rebased manifest is the manifest object of the earlier candidate with two changed values:

- `base` is the candidate `ref` of the earlier candidate.
- `upstream.ref` is the `upstream` of the request.

Its text is the canonical text of that object, as [CONTENT.md](CONTENT.md#evidence) defines the canonical text: the members of each object in ascending order of their names, no white space between tokens and raw UTF-8 characters. Its candidate `ref` is `sha256:` and the SHA-256 digest of the UTF-8 bytes of that text. The text keeps each item, `metadata` and `evidence` of the earlier manifest.

## Conflict check

The Host context gives `conflict_checks`, a list of `{"head", "function"}` entries. A head is a content head `{"kind": "content", "collection", "partition"}`. The function is a function that the Host serves. The Host checks the field when it starts. A value that is not a list of such entries with distinct heads is `configuration_error`.

The verdict requirement of the head of a check function is `human`, as for a policy function ([POLICY.md](../policy/POLICY.md#verdict-requirement)). A check cannot be approved by a policy.

The Host reads these values of the activation of the check function that selects the date of the write. The definition `check` of [`schema/rebase.schema.json`](schema/rebase.schema.json) gives the fields. They are the fields of a policy ([POLICY.md](../policy/POLICY.md#policy)) without `audit_rate_ppm`: `function`, `activation_ref`, `snapshot_ref`, `bundle_ref`, `engine_build`, `suspended` and `inputs`.

The Host calls the check with the identity checks of an invocation. The build of the engine must be `check.engine_build`. The lifecycle build must be the build of the qualification report of the check. The answer of the engine must name `check.bundle_ref` and the build of the engine. A failure of one of these checks is the error of the call, for example `implementation_unavailable` or `artifact_mismatch`. A call writes no receipt. The rebase record has the identity of the check, the input digest and the result of each call.

## Check inputs

The Host builds each input for one item. The old upstream manifest is the manifest of the upstream snapshot whose candidate `ref` is the `upstream.ref` of the earlier manifest. The new upstream manifest is the manifest of the new upstream head. Two entries are equal if the two item objects are equal JSON values.

| Input | Type | Value |
|---|---|---|
| `item_id` | string | The `item_id` of the item. |
| `media_type` | string | The `media_type` of the item, or an empty string. |
| `depends_on` | list of string | The `depends_on` of the item, or an empty list. |
| `changed` | list of string | The values of `depends_on` that the two upstream manifests have with entries that are not equal. |
| `removed` | list of string | The values of `depends_on` that the new upstream manifest does not have. |
| `upstream_changes` | int | The number of `item_id` values whose entries are not equal in the two upstream manifests. An item of one manifest only counts. |

The call gets only the inputs that the check declares. The `inputs_ref` of a call is the input digest of [POLICY.md](../policy/POLICY.md#policy-inputs).

## Check rules

The Host applies these rules to each item, in this order. The first rule that fails gives the result.

| Step | Rule | Result |
|---|---|---|
| 1 | `conflict_checks` has an entry for the head of the layer. | `conflict`, reason `no_check` |
| 2 | An activation of the check function selects the date. | `conflict`, reason `check_inactive` |
| 3 | No `suspend` event of that activation covers the date. | `conflict`, reason `check_suspended` |
| 4 | The check agrees with the check schema, and its bundle is a typed rule with a `string` output. | `conflict`, reason `invalid_check` |
| 5 | Each declared input is a name of the check inputs table. | `conflict`, reason `unknown_field` |
| 6 | The call gives a value, not an error. | `conflict`, reason `check_error` |
| 7 | The value is the string `clean` or `conflict`. | `conflict`, reason `invalid_output` |

If all of the rules pass, the result is the value of the call, and the reason is `check_output`.

Rules 1 to 5 come before the call and give the same result for each item of one rebase. If one of them fails, the Host calls nothing, and the record has no `check`. Rules 6 and 7 apply to each item separately. Thus an error for one item does not change the result of a second item.

## Rebase record

[`schema/rebase.schema.json`](schema/rebase.schema.json) gives the fields.

| Field | Type | Rule |
|---|---|---|
| `format` | string | `entelos.rebase/1`. |
| `date` | string | The UTC date of the Host clock at the write, `YYYY-MM-DD`. |
| `from.snapshot_ref` | digest | The snapshot of the earlier candidate. |
| `from.candidate` | object | The candidate reference of the earlier candidate. |
| `candidate` | object | The candidate reference of the rebased candidate. |
| `upstream.collection`, `upstream.partition` | string | The upstream head. |
| `upstream.from_ref`, `upstream.ref` | digest | The candidate `ref` of the old and of the new upstream manifest. |
| `decisions` | array | The accept decisions of the earlier candidate that the `approval` read counts, 1 or more. Each clean item keeps this link to its earlier verdict. |
| `check` | object or null | The fields `function`, `activation_ref`, `snapshot_ref`, `bundle_ref` and `engine_build` of the check. `null` if no call occurred. |
| `items` | array | One entry for each item of the manifest, in the order of the items. |
| `items[].item_id` | string | The item. |
| `items[].result` | string | `clean` or `conflict`. |
| `items[].reason` | string | `check_output`, or the reason of the first rule that failed. |
| `items[].inputs_ref` | digest or null | The input digest of the call. `null` if no call occurred. |
| `items[].output` | string or null | The value of the call. `null` if no call occurred or the call gave an error. |
| `items[].error` | string or null | The error code of the engine. `null` if the call gave a value or no call occurred. |

A field that is not in this table is not permitted. The Host stores the canonical input bytes of each call at its `inputs_ref`.

The store record of the kind `rebase` has the rebase record in its field `rebase`. It also has `function`, `scope`, `from` and `until` of the layer, the two upstream snapshots in `from_upstream_snapshot` and `upstream_snapshot`, the principal of the request in `requester` and the time of the write in `rebased_at`. The snapshot of the rebased candidate names the store record in `rebase_ref`.

## Review of a rebased candidate

The `proposal` read of a rebased snapshot has the field `rebase`: `{"rebase_ref", "from_snapshot_ref", "upstream", "clean", "conflicts"}`. Each entry of `clean` is `{"item_id", "decisions"}`. Each entry of `conflicts` is `{"item_id", "reason"}`. Thus a reviewer sees the clean items and the conflicting items apart.

A `decide` on the rebased candidate is a verdict on the candidate, as [APPROVAL.md](../approval/APPROVAL.md) says. The Host does not record a verdict for one item. An application that must release the clean items first proposes them as a separate candidate.

## Replay

`rebase_replay` is a read of the role `reviewer`. The body is `{"rebase_ref", "cursor"}`. It builds the rebased text and the inputs again from the stored manifests, and it calls the stored check again. It writes nothing. The result is `{"cursor", "rebase_ref", "replay"}`, with `items` for `differs` and `code` for `refused`.

First the replay makes the rebased text again. If its candidate `ref` is not the `candidate` of the record, the result is `differs` with an empty `items` list and the field `candidate` with the new reference. Then a record without a `check` has no call, and its result is `same`. The replay of such a record does not read the build of the engine. For a record with a `check`, the replay applies these checks in this order:

| Step | Check | Result |
|---|---|---|
| 1 | The store has the snapshot with the reference `check.snapshot_ref`, and its `bundle_ref` is `check.bundle_ref`. | `artifact_unavailable` |
| 2 | The build of the engine is `check.engine_build`. | `implementation_unavailable` |

Then the replay calls the check for each item. Rules 6 and 7 give the result of each item. The result of the replay is `same` if the `result`, the `reason`, the `output` and the `error` of each item are equal to the stored ones. Else it is `differs`, with the `item_id` of each item that differs. An item also differs if the input digest that the replay builds is not the stored `inputs_ref`. A replay does not change the stored record.

## Time limit

One `rebase` request and one `rebase_replay` request each have a time limit for their check calls. The default limit is 30 seconds. An embedding host sets another limit with `Host.SetRebaseTimeout`. The limit starts when the Host gets the request.

The Host compares the time with the limit before each check call. If the request used the limit, the result is `rebase_timeout` with the stage `runtime`. This result is a refusal of the request, not an item result and not a replay result. A `rebase` with this result writes nothing, also no stored inputs. The caller can send the request again later, or the operator can set a higher limit.

The Host does not stop a call that started before the limit. Thus a request can pass the limit by the time of one call. The CEL runtime stops one call after 15 seconds. The time limit is the longest time that one request holds the other requests of the wire protocol adapter, plus the time of one call.


Wire protocol 1.4 has `rebase`, `rebase_replay` and the `rebase` field of the `proposal` result ([PROTOCOL.md](../PROTOCOL.md#version-14)). It came by the rule of [STABILITY.md](../../../docs/STABILITY.md#compatibility-promise-for-1x-releases) for a new minor version. Thus the sidecar and the HTTP binding have the two operations, and they give the same results as the Go Host and the JSONL Host.

The versions 1.0 to 1.3 do not have the two operations or the field. They refuse the two operations with `invalid_request` at the stage `protocol`. A version that does not describe the `rebase` field does not give it: the adapter of the wire protocol removes the field from a `proposal` result of these versions.

The 1.4 schemas are a stable surface. They give the shape of the request bodies and of the results. The rebase record, its reasons and its codes stay unstable, as the status of this file says.

A layer manifest is text in the `candidate` field of `propose`. Thus protocol 1.3 carries the `propose` of a layer candidate, and the `proposal` read gives its snapshot with the layer fields.

The major version of the record is the number after the slash in `format`. Version 1 is unstable. After it is stable, a new field, a new reason or a new check input needs a new major version.

## Vectors

[`vectors/rebase-cases.json`](vectors/rebase-cases.json) has `manifests`, `defaults` and four lists. `manifests` gives each manifest text and its `ref`. The `ref` values and the input digests were calculated with `shasum -a 256`. The checker calculates them again with Python `hashlib`. The field `synthetic_check` gives the check expression of the cases. A person read that expression to state each call value. The checker does not run it.

- Each item of `layer_cases` has a `manifest` text and the `expect` of the rules of CONTENT.md and of the layer rules.
- Each item of `admissions` has a `manifest` name, the manifest name of the upstream head or `null`, and `expect`: `ok` or `{"error": "stale_upstream"}`.
- Each item of `cases` is one `rebase` request. It can replace a member of `defaults`: `date`, `layer`, `from_snapshot_ref`, `decisions`, `approval`, `configured` and `check`. `layer` is the manifest name of the earlier candidate, or `null` for a CEL snapshot. `approval` is `approved`, `rejected`, `stale` or `lacking`. `head` is the manifest name of the current upstream head, and `upstream` is the manifest name that the request names. `configured` is `false` if `conflict_checks` has no entry for the head. `check` is `null` if no activation selects the date. A case has `calls`, by `item_id`, only if the rules reach the call. Each call is `{"output": <string>}` or `{"error": <code>}`. `expect` is `{"error": <code>}`, or the manifest name of the rebased text with `clean`, `conflicts` and the rebase `record`.
- Each item of `replays` has `of`, the name of the case with the stored record, `store_check`, `build`, the `calls` of the replay and `expect`. `store_check` is the snapshot that the store gives for the check of the record, as `{"snapshot_ref", "bundle_ref"}`, or `null`.

The four cases that #255 names are `all-clean`, `one-conflict`, `check-fails` and `head-moved-again`.

`check_rebase.py` does these checks:

1. It checks each `ref` of `manifests`, and each manifest against the rules.
2. It applies the layer rules to each layer case and the upstream check of `propose` to each admission.
3. It applies the request checks and the check rules to each case. It builds the rebased text, the inputs and the input digests, and it compares the result with `expect`. It checks each expected record against the record schema.
4. It applies the replay checks to each replay.
5. It checks that each layer rule, each reason, each refusal code and each replay result of this file has one or more cases.
6. A self-test changes a copy of the vectors and checks that the checker reports each change.

Agreement of the checker and the vectors shows that the two agree with each other. It does not show that a Host agrees.

The Go tests in [`rebase_test.go`](../../lifecycle-core/rebase_test.go) run the vectors on the Host code. `TestRebaseLayerVectors` and `TestRebaseVectors` run the rule functions with the invented references of the vectors. `TestHostRebaseAdmissions` and `TestHostRebaseVectors` run each admission, each case and each replay that needs no changed store on a Host. There the references of the snapshots, the decisions and the check are those of the store of the test. `TestRebaseLifecycleOnCEL` runs the case `one-conflict` with the check expression on the CEL engine. `TestRebaseOnTheWire` in [`protocol/`](../../lifecycle-core/protocol/rebase_wire_test.go) runs a rebase and its replay through the socket and the HTTP binding of protocol 1.4.

## Limits

- The sidecar installs only the CEL runner, which does not qualify content. Thus a layer candidate gets no verdict through the sidecar, and its `rebase` gets `verdicts_required`. An application embeds the Host with its own runner.
- No Host test has a store without the check snapshot. The rule function has those replay cases.
- The upstream head is the last proposal of the upstream subject, as the `base` rule of CONTENT.md uses the last proposal. The Host does not check that the upstream candidate has an approval or an activation.
- The upstream subject must be in the scope of the Host. A layer on a head of a different scope is not possible.
- The Host does not refuse the `decide` or the `activate` of a layer candidate whose upstream head moved after the `propose`. The application starts the rebase.
- The Host calls the check one time for each item. A manifest can have 1024 items. The time limit of a request stops a long series of calls. A large manifest with a slow check can need a higher limit than the default.
- A list input has 64 items or fewer in the profile `cel-typed/v1`. The `max_list_items` limit of the check bundle can be lower. Then a longer `depends_on` gives `check_error`, and the item is a conflicting item.
- The check reads only the values of the inputs table. It cannot read the content of an item. Entelos does not read the items.
- A verdict is on a candidate. The record has no verdict for one item, and a clean item does not make the new candidate approved.
- The rebase record has no signature. Its digests are identities, not signatures.
- The vectors use invented digests for the records, so they do not go through a store.
