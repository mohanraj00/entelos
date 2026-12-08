# `activate`

This page covers the Host and wire protocol through 1.5.

Make an approved decision effective for its date interval. `targets` names the earlier events that the activation replaces.

| | |
|---|---|
| Kind | Write. It takes `expected_revision` and `request_key`. |
| Role | `reviewer` |
| Protocol | Wire protocol 1.0 and later |
| Contract | [activate.schema.json](../../src/protocol/schema/activate.schema.json) |

## Example

The Host request, as the JSONL host `lifecycle-core` reads it:

```json
{
 "decision_ref": "sha256:c469fa50dd62...",
 "expected_revision": "45779a393cba...",
 "op": "activate",
 "request_key": "initial-activate",
 "targets": []
}
```

The response:

```json
{
 "data": {
  "cursor": "ef3f35da8fef...",
  "result": {
   "event_ref": "sha256:03d902de6302..."
  },
  "reused": false
 },
 "status": "ok"
}
```

The step `initial-activate` of [scenario.py](../../src/lifecycle-core/client/scenario.py) sends this request as the actor `reviewer`. `verify.py` and the README demo run it. Long values are cut, and `...` ends a cut reference.

On the socket, put the fields without `op` in `body`, and the name in `operation`. [README.md](README.md#two-forms-of-a-request) shows the two forms.

## Admission and dates

Send the `decision_ref` of an accept on the exact snapshot and report.
For a head that permits a policy verdict, this can come from [policy_decide](policy_decide.md).
The Host checks the verdict requirement and the counts in `verdict_policy` on that snapshot.
One accept on the same snapshot must satisfy the requirement.
Its report must still be valid, and its decision bindings must agree with the report.
A policy accept counts only as `policy` for those counts.
A rebased snapshot needs its own qualification and verdict.

The request can name a different `decide` accept of that snapshot, including a `model` accept.
The activation event records the decision that the request names.
The other accepts stay in the store. To read them, use `verdicts` in [approval](approval.md) and match `decision.snapshot_ref` to the snapshot.
If the application needs a person's accept in the event, name that decision in `activate`.
See [POLICY.md](../../src/protocol/policy/POLICY.md#verdict-requirement-in-the-host).

The interval comes from the snapshot.
Use `targets` to mask earlier events within that interval.
Use `supersedes` to replace earlier activations from the new start date onward.
Wire protocol 1.2 adds `supersedes`.
See [SUPERSESSION.md](../../src/protocol/supersession/SUPERSESSION.md).

Wire protocol 1.3 adds `applicability`.
For a snapshot with these values, send the same item IDs, names and ordered levels.
For a snapshot with no values, omit the field or send `{}`.
See [CONTENT.md](../../src/protocol/content/CONTENT.md#qualification-and-activation).

The Host checks `requires` from the snapshot at the write cursor.
Each prerequisite head must select the exact named candidate for the full activation interval.
The event and a signed activation record retain the `requires` entries.
This check applies at all wire versions.
See [PREREQUISITE.md](../../src/protocol/content/PREREQUISITE.md#activation-check).

A successful write gives `event_ref`.
If a publisher is installed, it receives the signed activation before the store commits.
See [ACTIVATION.md](../../src/protocol/activation/ACTIVATION.md#publisher).

## Errors

Each error has a `status` and a `diagnostic` with a `code`. The tests show these codes for this operation:

- `forbidden`: the actor is not a reviewer.
- `ambiguous_activation`: the activation leaves two live events for one date, because `targets` does not name the earlier event.
- `idempotency_conflict`: the `request_key` was used for a different request.
- `proposal_rejected` means a verdict rejects the snapshot.
- `invalid_targets` means a mask target is duplicated, absent or outside the allowed interval or scope.
- `invalid_supersession` means an earlier event fails a supersession rule.
- `invalid_decision` means the supplied decision fails the accept or report binding checks.
- `stale_verdict` means the candidate differs from the current head.
- `human_verdict_required` means no accept on a valid report satisfies the requirement, or the request names a `policy_decide` record on a human head.
- `verdicts_required` means the current verdicts fail the configured count.
- `applicability_mismatch` means the request differs from the snapshot's applicability values.
- `prerequisite_not_active` means a required head fails to select the named candidate for the full interval.
- `implementation_unavailable` means the report requires a different installed build.
- `evidence_missing`, `evidence_mismatch` and `invalid_evidence` can refuse a content activation.
- `record_too_large` and `unsignable_record` can refuse an activation when a signer is installed.
- `publish_unsigned`, `publish_unsupported`, `publish_refused` and `publish_timeout` stop the commit.

A store with no review index gives `index_unavailable`.

Each write can also give `stale_revision`, `idempotency_conflict` and `forbidden`. [PROTOCOL.md](../../src/protocol/PROTOCOL.md#diagnostics) gives the stages of the codes.
