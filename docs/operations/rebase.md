# `rebase`

This page describes the state after the v1.1.0 release.

Move an approved content layer to the new head of its upstream. The Host writes a new candidate and a rebase record. It writes no report, no verdict and no activation.

| | |
|---|---|
| Kind | Write. It takes `expected_revision` and `request_key`. |
| Role | `author` |
| Protocol | Wire protocol 1.4 and later |
| Contract | [REBASE.md](../../src/protocol/content/REBASE.md), [rebase.schema.json](../../src/protocol/approval/schema/1.4/rebase.schema.json) |

`snapshot_ref` is the approved layer candidate. `upstream` is the candidate `ref` of the current upstream head. [CONCEPTS.md](../CONCEPTS.md#layer-and-rebase) explains a layer and its upstream.
The [approval](approval.md) read must give `approved: true` for the layer.

## Example

The request:

```json
{
 "op": "rebase",
 "snapshot_ref": "<snapshot_ref>",
 "upstream": "sha256:7c471a7f899d84b106cb807eb8b6e29007a4442a8d68d6f321699f81dde1a0c5",
 "reason": "the menu changed",
 "expected_revision": "<cursor>",
 "request_key": "<request_key>"
}
```

The expected response:

```json
{
 "data": {
  "cursor": "<cursor>",
  "result": {
   "rebase_ref": "<rebase_ref>",
   "snapshot_ref": "<snapshot_ref>",
   "candidate": {
    "kind": "content",
    "ref": "sha256:62d5ce90fda6959bfc1e64c5caff22191416d74ffea12dbddc0febc0c40e04af"
   },
   "head": {
    "kind": "content",
    "collection": "house-notes",
    "partition": "kitchen-a"
   },
   "clean": [],
   "conflicts": ["note-allergens", "note-bread", "note-soup"]
  },
  "reused": false
 },
 "status": "ok"
}
```

The Go test `TestRebaseOnTheWire` in [rebase_wire_test.go](../../src/lifecycle-core/protocol/rebase_wire_test.go) sends this request. A value in angle brackets comes from an earlier step of the test or from the Host. The `snapshot_ref` of the result is the new candidate.

The Host of this test has no conflict check, so each item is a conflict with the reason `no_check`. The [content service example](../../examples/content-service/README.md#the-content-cycle) has a conflict check. There, a changed soup gives `clean` with `note-bread` and `conflicts` with `note-soup`.

After the rebase, the earlier verdicts are stale. Qualify the new candidate, and get its verdicts. An activation of the earlier candidate stays active until a later event changes it. The [`proposal`](proposal.md) read gives the reason of each conflict in 1.4 and later.

On the socket, put the fields without `op` in `body`, and the name in `operation`. [README.md](README.md#two-forms-of-a-request) shows the two forms.

## Errors

Each error has a `status` and a `diagnostic` with a `code`. The tests show these codes for this operation:

- `artifact_unavailable`: the snapshot is not in the store.
- `unsupported_candidate_kind`: the snapshot is not a content candidate.
- `not_layered`: the manifest has no `upstream`.
- `proposal_rejected`: a verdict on the candidate is a reject.
- `stale_verdict`: the head of the layer has other content than the snapshot.
- `verdicts_required`: the candidate does not have each accept verdict that the Host needs.
- `stale_upstream`: `upstream` is not the candidate `ref` of the current upstream head. Read the new head, and send a new request.
- `already_current`: the layer is on this upstream head.
- `invalid_content`: the rebased manifest breaks a rule of [CONTENT.md](../../src/protocol/content/CONTENT.md#rules).
- `rebase_timeout`: the check calls used the time limit, 30 seconds by default. The Host wrote nothing.
- `invalid_request`: `reason` is empty, `upstream` is not a reference, or the version is 1.0 to 1.3.

Each write can also give `stale_revision`, `idempotency_conflict` and `forbidden`. [PROTOCOL.md](../../src/protocol/PROTOCOL.md#diagnostics) gives the stages of the codes.
