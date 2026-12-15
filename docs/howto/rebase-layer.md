# Rebase a layer

This page describes the v1.2.0 release.

Move an approved notes candidate to a new menu head and inspect only its conflicting items.

## Before you start

Use the [example context](configure-heads.md).
Activate the old `menu/main` manifest, then approve and activate a `notes/main` candidate that requires it.
Keep the notes `candidate.ref`, its snapshot reference and the old menu candidate reference.
Keep the activation `event_ref` for each of the old menu and notes.
Use wire protocol 1.4 or 1.5, or call the embedded Host.

## Install the conflict check

Use the [check files](../../examples/content-service/check/) of the example.
Use the bundle steps in [Get a policy verdict](policy-verdict.md) with function `notes.conflict`.
Use `check.cel` as the source file and `["changed","removed"]` as `caller_variables`.
Use `check/cases.json` for the independent plan and `policy/limits.json` for the limits.
Qualify, accept and activate the check as shown in [Record a human verdict](human-verdict.md).
Use `reviewer-a` with kind `human`, which you add to the example context in [Configure heads](configure-heads.md#install-the-context).
Include the Host's UTC date in the check activation interval.

## Rebase the notes

Check [`approval`](../operations/approval.md) as a reader with the notes `candidate.ref`. The result must give `approved: true`.
If only a model accepted the layer, get an accept that satisfies the layer head's requirement.
On a human head, a policy actor's accept also needs a current accept from a person.

Add `expected_revision` and `request_key` to each write as in [Serve HTTP](serve-http.md).
Prepare a new menu manifest with the old menu candidate reference in `base`.
Keep the bread item.
Copy the items directory and replace `dish-soup.md` in the copy with `Soup of the day: lentil soup.` followed by one newline.
Set the soup item's digest and size from the changed bytes.
Use a menu proposal interval that covers the full notes interval.
Send `propose` with the new manifest as in [Embed the Host](embed-host.md#qualify-a-proposal).
Keep the new menu `candidate.ref` and `snapshot_ref` from the `propose` result.

Stop the service, point `items` at the copied directory and start the service again with the same store.
Record a new [plan](../operations/plan.md) for the menu source with the new soup digest and byte size and the unchanged bread case.
Qualify the new menu snapshot with that `plan_ref` and have a human reviewer accept the passed report.
Keep the menu `decision_ref` for activation below.

Send `rebase` as an author.
Replace the values in angle brackets.

```json
{"snapshot_ref":"<old notes snapshot_ref>","upstream":"<new menu candidate.ref>",
 "reason":"the soup changed"}
```

Use the returned `snapshot_ref` for a reviewer read of `proposal`.

```json
{"snapshot_ref":"<rebased notes snapshot_ref>"}
```

Show the reviewer the items in `rebase.conflicts`.
Keep the earlier decision references from `rebase.clean` with the evidence.
To repeat the check, send `rebase_replay` as a reviewer.

```json
{"rebase_ref":"<rebase_ref>"}
```

## Expected result

`note-bread` is clean and keeps a link to the earlier decision.
`note-soup` conflicts with reason `check_output`.
Replay with the same stored check and engine gives `replay: same`.

The rebase creates a new proposal and leaves the dated selection in place.
Qualify the new candidate before you accept it.
If `rebase.conflicts` has entries, have a person review the conflicts and use `decide`.
The example policy reads only `report_passed` and does not check the conflicts.
A verdict covers the whole candidate.
If you must release the clean items first, propose them as a separate candidate.

## Update the prerequisite

Check `requires` before activation.
A rebase copies the old `requires` values even when it changes `upstream.ref`.
After a new menu activation supersedes the old one, `activate` gives `prerequisite_not_active` for notes that still require the old menu on those dates.

1. Copy the rebased notes manifest from `bundle.content` in the `proposal` result.
2. Set `base` to the rebased notes `candidate.ref`. In `requires`, set `requires[].ref` for `menu/main` to the new menu `candidate.ref`. Keep `upstream.ref` on the new menu.
3. Send `propose` with `candidate.kind` set to `content` and `candidate.manifest` set to the changed manifest as a JSON string. Use the notes `source_ref`, `from` and `until`. Give a `reason`.
4. Send `qualify` with the new `snapshot_ref` and the `plan_ref` for the changed manifest. Have a person review the conflicts. To accept a passed report, use `decide` with the new `report_ref`, `disposition` set to `accept` and a `reason`.
5. Send `activate` with the new menu `decision_ref`, `targets: []` and `supersedes: ["<old menu event_ref>"]`.
   Check that the new menu is active for the full notes interval, then send `activate` with the new notes `decision_ref`, `targets: []` and `supersedes: ["<old notes event_ref>"]`.
   In each request, confirm `applicability` if the manifest has applicability values.

## Common refusals

| Code | Cause |
|---|---|
| `not_layered` | The old manifest lacks `upstream`. |
| `stale_upstream` | The supplied reference differs from the current upstream head. |
| `already_current` | The layer already names that upstream reference. |
| `verdicts_required` | The old layer lacks the required current verdicts. |
| `rebase_timeout` | The conflict check ran past the request deadline. |

See [Concepts](../CONCEPTS.md), [proposal](../operations/proposal.md),
[rebase](../operations/rebase.md), [rebase_replay](../operations/rebase_replay.md)
and [REBASE.md](../../src/protocol/content/REBASE.md).
