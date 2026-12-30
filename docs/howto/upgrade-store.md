# Upgrade a store and qualify again

This page describes the v1.2.0 release.

Keep the accepted history while you install a new build and qualify content for it.

## Before you start

Read the [release upgrade steps](../../CHANGELOG.md#upgrade-steps) and [compatibility rules](../STABILITY.md).
Keep a backup of the store.
Keep the earlier build, runtime and retained objects needed for replay.
Identify the active snapshots, reports, plans and event references before you stop the service.
Keep the `candidate.ref` of each current content proposal head.
Use the work directory from [Embed the Host](embed-host.md).

## Check the store and install the build

Stop the Hosts that write to the store.
For a Git store, build `entelos-migrate` from the source of the new build.
Run these commands from its repository root.
Set `STORE_PATH` to the path of the existing bare store.

```sh
go -C src/lifecycle-core build -o "$GUIDE_WORK/entelos-migrate" ./cmd/entelos-migrate
"$GUIDE_WORK/entelos-migrate" --repo "$STORE_PATH" --dry-run
```

For a Git history with the current review index, the action is `current`.
The dry run writes nothing.
The command from v0.8.0 through v1.1.0 gives `index_incomplete` on a store with a policy decision and writes nothing.

For PostgreSQL, run the new adapter's `pgstore.Migrate` as specified in the [schema migration rules](../STABILITY.md#postgresql-store-adapter).
The [`postgres` CI job](../../.github/workflows/ci.yml) tests schema setup and refusal of a later schema version in `TestLifecyclePath` and `TestOpenRefusesABadNameAndAnotherVersion`.
`TestScopeIndexLegacyMigration` tests the upgrade of a store from schema version 1 to version 2. It makes the version 1 tables from the current schema, and does not use a database of an earlier release. See [`SchemaVersion`](../../src/lifecycle-core/pgstore/schema.go).

For SQLite, use the [adapter and backup notes](../SUPPORT.md#experimental-sqlite-store).
Install the new binaries.
Update consumers that must verify signed records with `requires`.

## Qualify and activate again

Use the new Host to read the old proposals.
First, qualify and activate the policy and the conflict check.
Then qualify and activate the upstream heads, then the layers that depend on them.
If the policy still needs its old build, `policy_decide` gives `verdict.outcome: route`, `verdict.reason: policy_error` and `verdict.receipt.error: implementation_unavailable`.

For each open proposal with a report, qualify again with its snapshot and plan.
For each active candidate that is still the proposal head, send `qualify`.
If you need to keep active content whose candidate differs from the proposal head, copy its manifest from `bundle.content` in the `proposal` result.
Set the manifest's `base` to the current head's `candidate.ref` and send `propose` again with the active content, its source, dates and any attached evidence.
For a layer with changed dependencies, use the current upstream head in `upstream.ref` and the active prerequisite references in `requires`.
Qualify the returned `snapshot_ref` with the applicable `plan_ref`.

```json
{"snapshot_ref":"<snapshot_ref>","plan_ref":"<plan_ref>"}
```

Use the current store cursor and a new request key for each write.
Check that the new report passed on the new build.
If the CEL engine identity changed, build a bundle with the new `implementation_ref`.
Propose it and qualify that snapshot with its plan.
Use the [policy bundle procedure](policy-verdict.md) for a typed policy or conflict check.
An accept of kind `model` satisfies neither requirement. An accept of kind `policy` satisfies only `policy`.
After a build change, `approval` can still give `approved: true` if an earlier accept satisfies the requirement and the counts meet the verdict policy.
If `approval` gives `true`, name an accept that satisfies the requirement and has a valid report for the installed build.

Record a human accept on the new report with `decide`.
If a person already gave a verdict on that snapshot, a second verdict from that person gives `duplicate_verdict`.
Use a different person who has given no verdict on that snapshot, or ask the author to propose the item again.
For a CEL rule, the author can use the same bundle and set `base_snapshot` to the current head.
For a content item, keep the content and set the manifest's `base` to the current head's `candidate.ref`.
If the author proposes the item again, qualify the new snapshot before the person accepts it.
If the same person accepts the same candidate reference again, their actor kind must agree with the earlier verdict.

```json
{"report_ref":"<new report_ref>","reason":"new lifecycle build"}
```

If you must refresh a policy verdict for a snapshot with a policy decision, propose a fresh snapshot.
Get the required verdicts for the new report before activation.
For a rule or content candidate with an earlier activation, replace it with `activate`.

```json
{"decision_ref":"<new decision_ref>","targets":[],"supersedes":["<old event_ref>"]}
```

Confirm applicability and check prerequisites again when they apply.
For a rule, run `load` before you resume calls.
For content, read the selection with `resolve`.

## Expected result

The stored records and cursors remain readable.
The new report names the installed lifecycle build.
The activation names the new report and decision.
Earlier accepted cursors still give the earlier selection.

## Common refusals

| Code | Cause |
|---|---|
| `implementation_unavailable` | The installed build differs from the build the report or receipt requires. |
| `duplicate_verdict` | The actor already gave a verdict on the same snapshot, or the snapshot already has a policy decision. |
| `human_verdict_required` | The accept that `activate` names does not satisfy the head's verdict requirement. |
| `stale_verdict` | The report's candidate differs from the proposal head. To keep the active content, re-propose it on the current head and qualify the new snapshot before you send `decide`. |
| `invalid_store` | The Git path is missing or the database has a later store schema version. |

See [Concepts](../CONCEPTS.md), [qualify](../operations/qualify.md),
[decide](../operations/decide.md), [activate](../operations/activate.md),
[resolve](../operations/resolve.md), [replay](../operations/replay.md),
[Build identity](../../src/lifecycle-core/README.md#build-identity) and
[SUPERSESSION.md](../../src/protocol/supersession/SUPERSESSION.md).
