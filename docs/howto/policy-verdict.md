# Get a policy verdict

This page describes the v1.2.0 release.

Qualify and activate a CEL policy, then use it to judge a content candidate.

## Before you start

Use the [example context](configure-heads.md) and [composite runner](embed-host.md).
Use [HTTP](serve-http.md) with protocol 1.5, or use the same bodies with `Host.HandleAs`.
Get separate author, runner and reviewer credentials.

For each write, add `expected_revision` and `request_key` as shown in [Serve HTTP](serve-http.md).
In the bodies below, replace each value in angle brackets with the named value.

## Prepare the policy bundle

Use the rule in [policy.cel](../../examples/content-service/policy/policy.cel).

```cel
report_passed ? "accept" : "refuse"
```

Use the example [policy files](../../examples/content-service/policy/).
Follow `typedBundle` in [service_test.go](../../examples/content-service/service_test.go) to build the bundle.
Set `function_id` to `approval-policy` and `profile` to `cel-typed/v1`.
Set `caller_variables` to `["report_passed"]`.
Use the example limits in the manifest.
Keep the example fixed value `audit_rate_ppm` for the audit draw.
Get `implementation_ref` from `runtime.Build()`.
Use `lifecycle.Encode` on the decoded environment and fixed data.
For each component, use `lifecycle.ContentRef(lifecycle.Envelope(lifecycle.Mimes[name], data))`.
Put these references in `environment_ref`, `source_ref` and `fixed_ref`.
Give the Host the four files as strings in `bundle`.

## Qualify and activate the policy

Use a reviewer to send `source` with this body.
Choose an interval that includes the Host's UTC date.

```json
{"function":"approval-policy","from":"2026-01-01","until":"2099-01-01",
 "text":"Invented rules of the kitchen.","reason":"first","supersedes":[]}
```

Send `plan` as the reviewer.
Set its `source_ref` to the returned reference.
Use [policy/cases.json](../../examples/content-service/policy/cases.json) for `cases`.
Set `origin` to `stated by the test` for the fixture.
Use `supersedes: []` for the first plan.
Keep the `plan_ref`.

Send `propose` as the author.
Use the same function, interval and `source_ref`.
Set `reason` to `first` and `base_snapshot` to `""` for the first proposal.
Add the prepared `bundle`.
Send `qualify` as the runner.

```json
{"snapshot_ref":"<snapshot_ref>","plan_ref":"<plan_ref>"}
```

Read the report status.
Use [Record a human verdict](human-verdict.md) to accept and activate the passed report.
For each policy change, send `decide` as `reviewer-a` with kind `human`, which you add to the example context in [Configure heads](configure-heads.md#install-the-context).

## Judge a candidate

Qualify a content candidate for `notes/main` with an independent plan.
For a layered example, use the manifest fields in [Activate with a prerequisite](prerequisite.md).
Send `policy_decide` as the reviewer.

```json
{"report_ref":"<notes report_ref>"}
```

Keep `policy_verdict_ref` for `policy_replay`.

```json
{"policy_verdict_ref":"<policy_verdict_ref>"}
```

## Expected result

A passed notes report gives `verdict.outcome: accept` and a `decision_ref`.
A failed report gives `refuse` when the policy runs.
The example selects every accept for audit.
Send accepts with `verdict.audit.selected: true` to a reviewer.
If the reviewer rejects an active snapshot, use [suspend](../operations/suspend.md) to stop its activation.
A `route` result gives no `decision_ref`.
Replay of the stored notes verdict gives `replay: same` with the same policy build.

## Common refusals and routes

| Code or reason | Cause |
|---|---|
| `stale_verdict` | The report names content that differs from the head. |
| `proposal_rejected` | A verdict already rejects the snapshot. |
| `duplicate_verdict` | This snapshot already has a policy accept or refuse. |
| `no_policy` | No policy is active on the Host's UTC date. The result is `route`. |
| `policy_change` | The report is for a change to the policy itself. The result is `route`. |
| `policy_error` | The policy call failed. The result is `route`. |

See [Concepts](../CONCEPTS.md), [source](../operations/source.md), [plan](../operations/plan.md),
[propose](../operations/propose.md), [qualify](../operations/qualify.md),
[policy_decide](../operations/policy_decide.md), [policy_replay](../operations/policy_replay.md)
and [POLICY.md](../../src/protocol/policy/POLICY.md).
