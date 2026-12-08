# `decide`

This page covers the Host and wire protocol through 1.5.

Record the verdict of a reviewer on one qualification report. Version 1.1 adds the `reject` disposition.

| | |
|---|---|
| Kind | Write. It takes `expected_revision` and `request_key`. |
| Role | `reviewer` |
| Protocol | Wire protocol 1.0 and later |
| Contract | [decide.schema.json](../../src/protocol/schema/decide.schema.json) |

## Example

The Host request, as the JSONL host `lifecycle-core` reads it:

```json
{
 "expected_revision": "c64870bfa9c2...",
 "op": "decide",
 "reason": "manual fixture approval",
 "report_ref": "sha256:2bc0d97fcc6f...",
 "request_key": "initial-decide"
}
```

The response:

```json
{
 "data": {
  "cursor": "45779a393cba...",
  "result": {
   "decision": "<object with 12 fields>",
   "decision_ref": "sha256:c469fa50dd62..."
  },
  "reused": false
 },
 "status": "ok"
}
```

The step `initial-decide` of [scenario.py](../../src/lifecycle-core/client/scenario.py) sends this request as the actor `reviewer`. `verify.py` and the README demo run it. Long values are cut, and `...` ends a cut reference.

On the socket, put the fields without `op` in `body`, and the name in `operation`. [README.md](README.md#two-forms-of-a-request) shows the two forms.

## Report and verdict

Send `report_ref` and a nonempty `reason`.
Wire protocol 1.1 adds the optional `disposition`, with `accept` as the default.
Version 1.2 adds optional `fact_reviews` for [evidence review](../../src/protocol/approval/APPROVAL.md#fact-reviews-in-12).
The current result gives `decision_ref` and the `decision` record.
A 1.0 response gives only `decision_ref` inside the write result.

For an accept, the Host checks the report, snapshot, runner and build.
A content report must bind the exact candidate.
The Host checks the evidence attached to the snapshot.
An accept must concern the current content of the subject.
The Host permits a reviewer to reject a failed or stale report.
Separation and duplicate verdict checks apply to both dispositions.

The optional `actor_kinds` context maps the reviewer to a record `kind`.
The stored kind controls which verdict requirement an accept satisfies.
See [KINDS.md](../../src/protocol/verdict/KINDS.md#relation-to-the-policy-verdict).
The Host checks roles and uses the installed actor identity for separation.
For a policy decision from an active CEL policy, use [policy_decide](policy_decide.md).
The head requirement and the verdict counts apply at [activate](activate.md).
For a rebased candidate, the verdict covers the new candidate as a whole.
The snapshot binds its layer fields and any `requires` entries.
See [VERDICT.md](../../src/protocol/verdict/VERDICT.md),
[KINDS.md](../../src/protocol/verdict/KINDS.md) and
[CONTENT.md](../../src/protocol/content/CONTENT.md#qualification-and-activation).

## Errors

Each error has a `status` and a `diagnostic` with a `code`. The tests show these codes for this operation:

- `forbidden`: the actor is not a reviewer.
- `qualification_failed`: the report has the status `failed`.
- `untrusted_runner`: the report is not from the runner that the Host context names in `runner_actor`.
- `stale_qualification`: the source or the plan of the report is no longer valid, or the report names another candidate.
- `separation_required`: the reviewer is also the producer of the snapshot or the runner of the report.
- `duplicate_verdict` means the reviewer already gave a verdict on this snapshot.
- `stale_verdict` means an accept concerns content that differs from the current head.
- `proposal_rejected` means an earlier verdict rejects the snapshot.
- `implementation_unavailable` means the report needs a different lifecycle or runner build.
- `evidence_missing`, `evidence_mismatch` and `invalid_evidence` can refuse an accept on content.
- `invalid_request` covers a missing reason, an invalid disposition or an unsupported wire field.

`separation_required` also applies when an actor tries to give verdicts of different kinds on the same content.

A store with no review index gives `index_unavailable`.

Each write can also give `stale_revision`, `idempotency_conflict` and `forbidden`. [PROTOCOL.md](../../src/protocol/PROTOCOL.md#diagnostics) gives the stages of the codes.
