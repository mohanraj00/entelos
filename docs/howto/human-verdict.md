# Record a human verdict

This page describes the v1.2.0 release.

Route a menu proposal to a person and record that reviewer's verdict.

## Before you start

Use the example [head configuration](configure-heads.md).
Get a qualified report for `content:menu/main`.
Use the independent plan and the separate author, runner and reviewer identities.
Give the reviewer access to the proposal evidence.
Use `reviewer-a` with kind `human`, which you add to the example context in [Configure heads](configure-heads.md#install-the-context).

Use [HTTP](serve-http.md) with protocol 1.5, or call the embedded Host.
Add the current `expected_revision` and a new `request_key` to each write.
Replace the values in angle brackets with references from your store.

## Route the proposal

Send `policy_decide` as a reviewer.

```json
{"report_ref":"<menu report_ref>"}
```

Read `verdict.outcome` and `verdict.reason`.
When the outcome is `route`, give a reviewer the snapshot reference.
Use [List open proposals](list-proposals.md) for a review queue.

## Review and decide

Read `proposal` as the reviewer.

```json
{"snapshot_ref":"<menu snapshot_ref>"}
```

Read the source and the manifest in `bundle.content`.
Check the report and its plan in `reports`.
Read the existing decisions and evidence.
Record the review reason before sending `decide`.

```json
{"report_ref":"<menu report_ref>","disposition":"accept","reason":"a person checked it"}
```

Use `disposition: reject` to reject the proposal.
For an accepted report, keep the returned `decision_ref`.
Name this accept in `activate` to make the first menu effective for its interval. The accept must satisfy the head's requirement and have a valid report.

```json
{"decision_ref":"<decision_ref>","targets":[]}
```

If the snapshot has applicability values, confirm the same values in `activate.applicability`.
For a replacement, name the necessary earlier events in `targets` or `supersedes`.
Use [activate](../operations/activate.md) for the difference.

## Expected result

The example menu routes with reason `human_required`.
The route keeps the proposal open for a person.
An accept writes a decision on the exact qualification report.
A successful activation gives `event_ref`.
A reject closes this snapshot to a later accept.

## Common refusals

| Code | Cause |
|---|---|
| `forbidden` | The principal lacks the reviewer role. |
| `separation_required` | The reviewer is the producer or the report runner. |
| `qualification_failed` | The reviewer tried to accept a failed report. |
| `duplicate_verdict` | This actor already gave a verdict on the snapshot. |
| `stale_verdict` | The report's candidate differs from the current head. |
| `proposal_rejected` | An earlier verdict rejects this snapshot. |
| `human_verdict_required` | The accept that `activate` names does not satisfy the verdict requirement. |

See [Concepts](../CONCEPTS.md), [proposal](../operations/proposal.md),
[decide](../operations/decide.md), [policy_decide](../operations/policy_decide.md)
and [APPROVAL.md](../../src/protocol/approval/APPROVAL.md).
