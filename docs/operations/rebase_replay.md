# `rebase_replay`

This page describes the state after the v1.1.0 release.

Run a stored rebase again and compare the result. The read writes nothing.

| | |
|---|---|
| Kind | Read. |
| Role | `reviewer` |
| Protocol | Wire protocol 1.4 and later |
| Contract | [REBASE.md](../../src/protocol/content/REBASE.md#replay), [rebase_replay.schema.json](../../src/protocol/approval/schema/1.4/rebase_replay.schema.json) |

## Example

The request:

```json
{
 "op": "rebase_replay",
 "rebase_ref": "<rebase_ref>"
}
```

The expected response:

```json
{
 "data": {
  "cursor": "<cursor>",
  "rebase_ref": "<rebase_ref>",
  "replay": "same"
 },
 "status": "ok"
}
```

The Go test `TestRebaseOnTheWire` in [rebase_wire_test.go](../../src/lifecycle-core/protocol/rebase_wire_test.go) sends this request. A value in angle brackets comes from an earlier step of the test.

The optional field `cursor` selects an earlier accepted revision of the store.

| `replay` | Meaning |
|---|---|
| `same` | The rebased text and each item result are equal to the stored ones. |
| `differs` | `items` lists each item with a different result. If the rebased text differs, `items` is empty and `candidate` has the new reference. |
| `refused` | The replay did not run the check. `code` is `artifact_unavailable` (the store does not have the check) or `implementation_unavailable` (the engine has another build). |

`differs` and `refused` are results with the status `ok`, not errors.

On the socket, put the fields without `op` in `body`, and the name in `operation`. [README.md](README.md#two-forms-of-a-request) shows the two forms.

## Errors

Each error has a `status` and a `diagnostic` with a `code`. The tests show these codes for this operation:

- `artifact_unavailable`: the rebase record is not in the store.
- `rebase_timeout`: the check calls used the time limit, 30 seconds by default.
- `invalid_request`: the request has no `rebase_ref`, or the version is 1.0 to 1.3.

A caller without the role `reviewer` gets `forbidden`. [PROTOCOL.md](../../src/protocol/PROTOCOL.md#diagnostics) gives the stages of the codes.
