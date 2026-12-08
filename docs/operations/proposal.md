# `proposal`

This page covers the Host and wire protocol through 1.5.

Read one proposal with its reports, verdicts and evidence.

| | |
|---|---|
| Kind | Read. |
| Role | `reviewer` |
| Protocol | Wire protocol 1.1 and later |
| Contract | [APPROVAL.md](../../src/protocol/approval/APPROVAL.md) |

## Example

The request:

```json
{
 "protocol": "1.1",
 "request_id": "v-8",
 "operation": "proposal",
 "body": {
  "snapshot_ref": "<snap-1>"
 }
}
```

The expected response:

```json
{
 "protocol": "1.1",
 "request_id": "v-8",
 "status": "ok",
 "result": {
  "cursor": "<string>",
  "as_of": "2026-11-22T09:00:00Z",
  "proposal": {
   "snapshot_ref": "<snap-1>",
   "function": "record.visible",
   "scope": "demo",
   "from": "2026-10-01",
   "until": "2026-12-01",
   "producer": "author-a",
   "reason": "initial proposal",
   "bundle_ref": "<bundle-1>",
   "stale_mode": "fail_closed",
   "state": "awaiting_verdict",
   "refusal": "",
   "report_refs": [
    "<report-1>"
   ],
   "decision_refs": [],
   "submitted_at": "2026-11-20T09:00:00Z",
   "wait_seconds": 172800
  },
  "snapshot": {
   "format": "entelos.record/1",
   "producer": "author-a",
   "submitted_at": "2026-11-20T09:00:00Z",
   "bundle_ref": "<bundle-1>"
  },
  "source": {
   "format": "entelos.record/1",
   "text": "<75 characters>"
  },
  "bundle": {
   "manifest": "<string>",
   "environment": "<string>",
   "source": "<string>",
   "fixed": "<string>"
  },
  "reports": [
   "<object with 5 fields>"
  ],
  "decisions": []
 }
}
```

The step `read-evidence` of [approval-verdicts.json](../../src/protocol/approval/vectors/approval-verdicts.json) has this request. The Go test `TestApprovalVectors` runs it through the sidecar socket. `<name>` is a value from an earlier step of the same file. An object of the expected response can have more fields than the vector names. Long values are cut.

On the socket, put the fields without `op` in `body`, and the name in `operation`. [README.md](README.md#two-forms-of-a-request) shows the two forms.

## Content and policy

Use `snapshot_ref` and an optional store `cursor` to read the proposal at one root.
For content, use wire protocol 1.3 or later.
Read the exact manifest text in `bundle.content`.
The snapshot has `candidate`, `collection`, `partition`, `base` and `manifest_ref`.
A layer snapshot also has `upstream` and `upstream_snapshot`.
A rebased snapshot has `rebased_from` and `rebase_ref`.

With protocol 1.4 or later, the result of a rebased proposal has `rebase`.
Its fields are `rebase_ref`, `from_snapshot_ref`, `upstream`, `clean` and `conflicts`.
Each clean entry has `item_id` and earlier `decisions`.
Each conflicting entry has `item_id` and `reason`.
See [REBASE.md](../../src/protocol/content/REBASE.md#review-of-a-rebased-candidate).

For a snapshot with prerequisites, protocol 1.4 or later gives top-level `requires`.
Each entry contains `collection`, `partition`, `ref` and `selected`.
`selected` means the prerequisite covers the full proposal interval at this cursor.
The snapshot's own `requires` retains the manifest entries.
See [PREREQUISITE.md](../../src/protocol/content/PREREQUISITE.md#reads).

The `decisions` list includes decisions from policy accepts or refusals.
Such decisions have `kind: policy` and `policy_verdict_ref`.
Read that reference with [record](record.md) and kind `policy_verdict`.
A policy route writes no decision and has no entry in this list.
See [policy_decide](policy_decide.md).

## Errors

Each error has a `status` and a `diagnostic` with a `code`. The tests show these codes for this operation:

- `artifact_unavailable` means the snapshot or a stored dependency is absent.
- `unsupported_subject` means a 1.1 or 1.2 request reads a content proposal.
- `invalid_record` means the reference identifies the wrong record kind.
- `out_of_scope` means the snapshot belongs to a different scope or an unserved subject.
- `unknown_cursor` means the cursor is outside accepted history.
- `forbidden` means the principal lacks the reviewer role.
- `index_unavailable` means the store has no review index.

[PROTOCOL.md](../../src/protocol/PROTOCOL.md#diagnostics) gives the stages of the codes.
