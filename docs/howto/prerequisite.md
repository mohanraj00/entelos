# Activate with a prerequisite

This page describes the v1.2.0 release.

Activate a notes candidate only after the named menu candidate covers its full interval.

## Before you start

Use the [example heads](configure-heads.md) and the [content runner](embed-host.md).
Propose the first menu and keep its `candidate.ref`.
Use protocol 1.4 or later for the prerequisite reads.
Use protocol 1.5 if you request a policy verdict.

## Add the prerequisite

Use the menu candidate reference in the notes manifest.
Use the following fields from the example layer.
Set `base` to `""` for the first notes proposal.
Include the note items with their digests, sizes and `depends_on` lists.

```json
{
  "upstream":{"collection":"menu","partition":"main","ref":"<menu candidate.ref>"},
  "requires":[{"collection":"menu","partition":"main","ref":"<menu candidate.ref>"}]
}
```

The example uses `dish-bread` for the dependency of `note-bread`.
It uses `dish-soup` for the dependency of `note-soup`.
`upstream` records the layer's base for rebase.
`requires` controls whether activation can succeed.

Propose the notes with `candidate.kind: content` and the manifest text in `candidate.manifest`.
Use overlapping intervals that let the menu cover the notes from start to end.
Qualify the notes with the independent plan.
Get a notes `decision_ref` from a [policy accept](policy-verdict.md) or a [human accept](human-verdict.md).

## Activate in order

Read the notes `proposal` as a reviewer.

```json
{"snapshot_ref":"<notes snapshot_ref>"}
```

Read the `selected` flag in each `requires` entry.
Activate the menu first with its human decision.
Then send `activate` for the notes as a reviewer.
Add the current `expected_revision` and a `request_key` to the write.

```json
{"decision_ref":"<notes decision_ref>","targets":[]}
```

Read the dated selection with `resolve` as a reader.

```json
{"function":"content:notes/main","date":"2026-11-15"}
```

## Expected result

The example notes activation returns an `event_ref`.
At that date, the notes selection gives the menu prerequisite with `selected: true`.
A later change or suspension of the menu can make `selected` false.
The notes selection still returns.
Apply the application's rule for serving it.

## Common refusals

| Code | Cause |
|---|---|
| `invalid_content` | The manifest requires its own head or lists prerequisites out of order. |
| `prerequisite_not_active` | The exact menu candidate fails to cover the full notes interval. The Host commits nothing. |
| `stale_revision` | The store moved since the request was prepared. Recheck the menu at the current revision. |
| `out_of_scope` | The requested notes selection has no enabled revision for the exact date and scope. |

See [Concepts](../CONCEPTS.md), [propose](../operations/propose.md), [proposal](../operations/proposal.md),
[activate](../operations/activate.md), [resolve](../operations/resolve.md)
and [PREREQUISITE.md](../../src/protocol/content/PREREQUISITE.md).
