# `policy_replay`

This page describes the v1.2.0 release.

Run a stored policy verdict on its original inputs and compare the result.

| | |
|---|---|
| Kind | Read |
| Role | `reviewer` |
| Protocol | Wire protocol 1.5 on the socket and HTTP. Also available through the Go Host and JSONL Host. |
| Contract | [POLICY.md](../../src/protocol/policy/POLICY.md#replay) |

## Example

The Host request uses `op`.

```json
{
 "op": "policy_replay",
 "policy_verdict_ref": "<policy_verdict_ref>"
}
```

Use `operation` and `body` on the wire, as in [Operations](README.md#two-forms-of-a-request).
Use an optional store `cursor` to read the verdict at that accepted root.
The Host uses the stored policy snapshot, bundle and inputs.
It checks the saved outcome, output, error and audit selection.
It writes no record.

A successful read gives `cursor`, `policy_verdict_ref` and `replay`.

| `replay` | Meaning |
|---|---|
| `same` | The check agrees with the stored verdict. |
| `differs` | The check differs. `outcome` gives the replayed outcome. |
| `refused` | The check could not run. `code` gives the reason. |

The result codes for `refused` are `no_receipt`, `input_mismatch`,
`artifact_unavailable` for a missing or mismatched policy snapshot, and
`implementation_unavailable` for a different engine build.
A route before a policy call has no receipt.

`TestPolicyVerdictLifecycleOnCEL` exercises this read in [policy_test.go](../../src/lifecycle-core/policy_test.go).
[session-policy.json](../../src/protocol/vectors/session-policy.json) has the wire refusal cases.

## Errors

These codes refuse the operation itself.

| Code | Cause |
|---|---|
| `invalid_request` | The request uses the wrong body or wire protocol 1.0 to 1.4. |
| `artifact_unavailable` | The policy verdict is absent at the root. |
| `invalid_record` | The reference names another record kind. |
| `unknown_cursor` | The cursor is outside accepted history. |
| `out_of_scope` | The verdict is outside the installed scope or subjects. |
| `forbidden` | The principal lacks the reviewer role. |

See [policy_decide](policy_decide.md), [Get a policy verdict](../howto/policy-verdict.md)
and [Protocol 1.5](../../src/protocol/PROTOCOL.md#version-15).
