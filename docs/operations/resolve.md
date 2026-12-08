# `resolve`

This page covers the Host and wire protocol through 1.5.

Select the active snapshot of a function for a date, at the current cursor or at an earlier `cursor`.

| | |
|---|---|
| Kind | Read. |
| Role | `reader` |
| Protocol | Wire protocol 1.0 and later |
| Contract | [resolve.schema.json](../../src/protocol/schema/resolve.schema.json) |

## Example

The Host request, as the JSONL host `lifecycle-core` reads it:

```json
{
 "date": "2026-10-15",
 "function": "record.visible",
 "op": "resolve"
}
```

The response:

```json
{
 "data": {
  "bundle_ref": "sha256:ac0f00224bd8...",
  "date": "2026-10-15",
  "decision_ref": "sha256:c469fa50dd62...",
  "engine_build": "sha256:8ce0f5a21a9c...",
  "event_ref": "sha256:03d902de6302...",
  "function": "record.visible",
  "registry_cursor": "eddc8c97acf1...",
  "report_ref": "sha256:2bc0d97fcc6f...",
  "scope": "demo",
  "snapshot_ref": "sha256:80f4ceae1728..."
 },
 "status": "ok"
}
```

The step `resolve` of [scenario.py](../../src/lifecycle-core/client/scenario.py) sends this request as the actor `reader`. `verify.py` and the README demo run it. Long values are cut, and `...` ends a cut reference.

On the socket, put the fields without `op` in `body`, and the name in `operation`. [README.md](README.md#two-forms-of-a-request) shows the two forms.

## Resolve content

Send the subject in `function`, for example `content:notes/main`.
Use a canonical date within the intended activation interval.
Use wire protocol 1.3 or later for a content subject.
The selection gives `candidate`, `collection` and `partition`.
Its `bundle_ref` equals the content `candidate.ref`.
Only a rule selection has `engine_build`.
The selection gives the event's `applicability` when present.
Read layer metadata with [proposal](proposal.md).

With wire protocol 1.4 or later, a dependent selection has `requires`.
Each entry gives `collection`, `partition`, `ref` and `selected`.
`selected` checks one date at this cursor.
The read still returns a dependent selection when a prerequisite has `selected: false`.
The application decides whether to serve that selection.

For a prior selection, pass its accepted store `cursor` in the request.
The response names that cursor in `registry_cursor`.
The Host reads the earlier events and reports the prerequisites at that root.
See [CONTENT.md](../../src/protocol/content/CONTENT.md#qualification-and-activation)
and [PREREQUISITE.md](../../src/protocol/content/PREREQUISITE.md#reads).

## Errors

Each error has a `status` and a `diagnostic` with a `code`. The tests show these codes for this operation:

- `out_of_scope` means the function is outside the context or no event is active for the exact scope and date.
- `ambiguous_activation` means more than one live event matches.
- `unknown_cursor` means the cursor is outside accepted history.
- `forbidden` means the principal lacks the reader role.
- `unsupported_subject`: a 1.0 to 1.2 request names a content subject.

[PROTOCOL.md](../../src/protocol/PROTOCOL.md#diagnostics) gives the stages of the codes.
