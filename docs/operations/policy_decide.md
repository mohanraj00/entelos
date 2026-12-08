# `policy_decide`

This page describes the v1.2.0 release.

Write the active policy's verdict on a qualification report.

| | |
|---|---|
| Kind | Write |
| Role | `reviewer` |
| Protocol | Wire protocol 1.5 on the socket and HTTP. Also available through the Go Host and JSONL Host. |
| Contract | [POLICY.md](../../src/protocol/policy/POLICY.md#policy_decide) |

## Example

The Host request uses `op`.

```json
{
 "op": "policy_decide",
 "report_ref": "<report_ref>",
 "expected_revision": "<cursor>",
 "request_key": "<request key>"
}
```

Use `operation` and `body` on the wire, as in [Operations](README.md#two-forms-of-a-request).
The Host selects the active policy on its current UTC date.
It reads the policy's input fields from stored records.
The caller sends only the report reference and the write controls.
[POLICY.md](../../src/protocol/policy/POLICY.md#policy-inputs) gives the input fields.

The write result contains `policy_verdict_ref` and `verdict`.
Read the stored record with [record](record.md) and kind `policy_verdict`.

| `verdict.outcome` | Result |
|---|---|
| `accept` | The write includes `decision_ref`. The decision can go to [activate](activate.md) if its admission checks pass. |
| `refuse` | The write includes `decision_ref` for a rejection of the snapshot. |
| `route` | The write stores the route and its reason. A ready proposal stays open for a person. |

For example, `human_required` and `policy_change` route to a person.
`no_policy`, `policy_suspended`, `invalid_policy`, `unknown_field`,
`missing_input`, `policy_error` and `invalid_output` are also route reasons.
Check the inner outcome even when the outer status is `ok`.

`TestPolicyDecideAcceptActivates` exercises the Host request in [policy_test.go](../../src/lifecycle-core/policy_test.go).
[session-policy.json](../../src/protocol/vectors/session-policy.json) has the request shapes and refusal cases.

## Errors

| Code | Cause |
|---|---|
| `invalid_request` | An unsupported body field, or a request through wire protocol 1.0 to 1.4. |
| `artifact_unavailable` | The report or its snapshot is absent. |
| `invalid_record` | The reference names another record kind. |
| `out_of_scope` | The report or snapshot is outside the installed scope or subjects. |
| `stale_verdict` | The subject's head has different content. |
| `proposal_rejected` | A verdict already rejects the snapshot. |
| `duplicate_verdict` | The snapshot already has a policy accept or refuse. A route can run again. |
| `separation_required` | The policy actor already gave a different kind of verdict on that content. |
| `forbidden` | The principal lacks the reviewer role. |
| `stale_revision` | The store revision moved before the write. |
| `idempotency_conflict` | The request key belongs to a different payload. |

See [Get a policy verdict](../howto/policy-verdict.md) and
[Protocol 1.5](../../src/protocol/PROTOCOL.md#version-15).
