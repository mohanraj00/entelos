# Configure heads

This page describes the v1.2.0 release.

Set the content heads and their verdict requirements in the trusted Host context.

## Before you start

Use the [content-service example](../../examples/content-service/README.md).
First, create `GUIDE_WORK` in [Embed the Host](embed-host.md).
Choose the application scope and the identity of the qualification runner.

## Install the context

Copy the example context from the repository root.

```sh
cp examples/content-service/context.json "$GUIDE_WORK/context.json"
```

Set the service configuration field `context` to this file's absolute path.
For a Go embedding, decode the JSON with `lifecycle.Decode`.
Pass the decoded object to `lifecycle.NewHostWithRunner`.

Use these fields from the file.

| Field | Setting |
|---|---|
| `scope` | `kitchen` for both heads and both CEL functions. |
| `functions` | `content:menu/main`, `content:notes/main`, `approval-policy` and `notes.conflict`. |
| `runner_actor` | `runner-a`, the trusted report writer. |
| `worker` | `service-worker`, the worker slot name. |
| `policy_functions` | `["approval-policy"]`, the function that supplies policy verdicts. |
| `conflict_checks` | The mapping from the `notes/main` content head to `notes.conflict`. |

Use a separate `requirements` entry for each content head.

```json
[
  {"head":{"kind":"content","collection":"menu","partition":"main"},"requirement":"human"},
  {"head":{"kind":"content","collection":"notes","partition":"main"},"requirement":"policy"}
]
```

Keep `actor` and `roles` out of the context file for this service.
Map each verified credential to the actor and roles for its request.
Give the principal `runner-a` the role `runner`.
Use separate principals for proposal authors and reviewers.

Before the first verdict, add `"actor_kinds": {"reviewer-a": "human"}` to the Host context for the example human reviewer.
Use the actor ID from the verified credential. `decide` records the configured `kind` in the verdict.

Use [Get a policy verdict](policy-verdict.md) to install the policy.
Use [Rebase a layer](rebase-layer.md) to install the conflict check.

## Expected result

The Host serves both content subjects in scope `kitchen`.
For a qualified menu report, `policy_decide` gives `route` with reason `human_required`.
For a passed notes report and an active example policy, it gives `accept`.

A head with no explicit requirement defaults to `human`.
A policy function and a conflict check function always have the `human` requirement.
The Host uses the kind in the stored decision. In `activate`, name an accept that satisfies the requirement and has a valid report.

| Accept record | Satisfies `human` | Satisfies `policy` |
|---|---|---|
| `decide` with kind `human` or no kind | Yes | Yes |
| `decide` with kind `model` | No | No |
| `decide` with kind `policy` | No | Yes |
| `policy_decide` | No | Yes |

Name each actor that is not a person in `actor_kinds`.
A `verdict_policy` with `"human": 1` also refuses an accept with no kind when there is no counted human accept.
It applies to each head of the Host, including the notes head.
See [KINDS.md](../../src/protocol/verdict/KINDS.md).

## Common refusals

| Code | Cause |
|---|---|
| `configuration_error` | A required context field is missing, or two entries name the same head. |
| `out_of_scope` | The requested subject is absent from the installed functions. |
| `human_verdict_required` | The accept that `activate` names does not satisfy the requirement. |
| `verdicts_required` | The current verdicts do not meet the configured counts. |

See [Concepts](../CONCEPTS.md), [policy_decide](../operations/policy_decide.md),
[activate](../operations/activate.md), [POLICY.md](../../src/protocol/policy/POLICY.md)
and [APPROVAL.md](../../src/protocol/approval/APPROVAL.md#principals-and-authentication).
