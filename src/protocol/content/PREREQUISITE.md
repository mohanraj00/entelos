# Prerequisite of a content candidate

This file specifies the prerequisites of a content candidate. A prerequisite is a candidate of a second content head that must be active before the candidate becomes active. Issue [#256](https://github.com/mohanraj00/entelos/issues/256) tracks it.

Status: **implemented in the Go Host, unstable**. The Host reads the manifest field `requires`, and `activate` applies the activation check ([`prerequisite.go`](../../lifecycle-core/prerequisite.go)). Wire protocol 1.4 carries the read fields ([PROTOCOL.md](../PROTOCOL.md#version-14)). The schemas and the vectors in this directory are the contract. The vectors have expected values that a person wrote from this text. No candidate output made them. [`check_prerequisite.py`](check_prerequisite.py) applies the rules of this file to the vectors, without a Host. The Go tests of `src/lifecycle-core` run the same vectors on a Host. [CONTENT.md](CONTENT.md) specifies the content manifest.

## Terms

| Term | Meaning |
|---|---|
| Prerequisite | One entry of the manifest field `requires`. It names a content head and one candidate `ref` of that head. |
| Prerequisite head | The content head that a prerequisite names. |
| Dependent candidate | A content candidate whose manifest has `requires`. |
| Selected | A head selects a candidate at a date if the dated selection of the head at that date gives that candidate. |

## Example

A recipe app has two collections. A person approves each recipe of the head `content:recipes/main`. The app makes a print card from each approved recipe. The cards are the head `content:print-cards/main`, and an approved policy can decide each candidate of the cards.

A card candidate names the recipe candidate that it came from, in `requires`. The review of the two candidates can occur at the same time. `activate` of the card candidate refuses while the recipe candidate is not active. After the recipe candidate activates, the same request passes, and the event record names the recipe candidate. The case `not-active-then-active` of the vectors is this example.

## Decision

1. A manifest names its prerequisites. Thus they are in the manifest text, and the candidate `ref`, each report and each verdict bind them.
2. `propose` checks only the form of the field. It does not read the prerequisite heads.
3. `activate` checks each prerequisite for each date of the activation. The Host fails closed: if one prerequisite is not selected at one date, `activate` refuses and writes no record.
4. The event record of the activation names each prerequisite. Thus the signed activation record ([ACTIVATION.md](../activation/ACTIVATION.md)) shows them.
5. After the activation, the Host does not change the dependent activation. A later `suspend` or a later activation of a prerequisite head does not suspend it. The `resolve` read of the dependent subject reports each prerequisite that is not selected.
6. The check and the reads use only the records of one root. Thus a read at an earlier cursor gives the same result from the same inputs.

The Host does not read the items. Thus it cannot check that a derived item agrees with its source. The qualification runner of the application does that check.

## Field

The field is an optional field of the content manifest of version 1. It comes into version 1 by the rule of [CONTENT.md](CONTENT.md#versions) for an unstable version. [`schema/manifest.schema.json`](schema/manifest.schema.json) gives its shape.

| Field | Type | Rule |
|---|---|---|
| `requires` | array | Optional. 1 to 16 prerequisites, in strictly ascending order of `collection`, then of `partition`. |
| `requires[].collection`, `requires[].partition` | string | The names of the prerequisite head. The same characters as `collection`. |
| `requires[].ref` | string | The candidate `ref` that the prerequisite head must select. `sha256:` and 64 lowercase hex digits. |

A manifest without the field keeps its bytes and its `ref`. A prerequisite head is a content head. A CEL function cannot be a prerequisite.

The field does not change the layer fields of [REBASE.md](REBASE.md). A layer candidate can also have `requires`, and its `requires` can name its upstream head. A rebase keeps the `requires` of the earlier manifest, as it keeps each field that is not `base` or `upstream.ref`.

## Rules

A reader applies these rules after rule 19 of [REBASE.md](REBASE.md#layer-rules). The first rule that fails gives the result. A field with the wrong shape, an empty list and a list of more than 16 entries fail rule 9 (`schema`). An unknown member name in an entry fails rule 8 (`unknown_field`), with a path of the form `requires[0].colour`.

| Step | Rule | Result |
|---|---|---|
| 20 | No entry of `requires` names the `collection` and the `partition` of the manifest. | `invalid_content`, rule `requires_self` |
| 21 | The entries of `requires` are in strictly ascending order of `collection`, by Unicode code point. Two entries with the same `collection` are in strictly ascending order of `partition`. | `invalid_content`, rule `requires_order` |

Rule 21 also refuses two entries for one head. Thus a manifest names one candidate for each prerequisite head.

## Proposal

`propose` applies the rules of this file with the rules of CONTENT.md, before it writes the snapshot. It does not check that the Host serves a prerequisite head, that the head has a proposal, or that the `ref` is a candidate of the head. Thus an author can propose a dependent candidate before its prerequisite has a proposal.

The snapshot of a dependent candidate has the field `requires`, with the `requires` array of the manifest. A snapshot of a manifest without the field keeps the bytes of an earlier Host.

## Activation check

`activate` applies this check to a snapshot with `requires`. The check comes after the report checks, the verdict checks and the confirmation of the applicability values ([CONTENT.md](CONTENT.md#qualification-and-activation)). It comes before the checks of `targets` and `supersedes` of the event. The Host reads the store at the root of the write.

For each entry of `requires`, in the order of the entries, these conditions must be true:

| Step | Condition |
|---|---|
| 1 | The subject `content:<collection>/<partition>` of the entry is a subject that the Host serves. |
| 2 | For each date of the interval of the activation, the subject selects the `ref` of the entry. |

If a condition is false, `activate` refuses with `prerequisite_not_active` at the stage `admission`. It writes no event, no activation record and no other record. The root does not change.

The interval of the activation has each date from `from` to the day before `until`. The subject selects a `ref` at a date if, at the root of the write, an enable event of the subject is active at that date and the `resolve` selection of that event has that `ref` as its `candidate.ref`. A date with no enabled revision, a date that a `suspend` event covers and a date with a different candidate do not select the `ref`. A stale selection that `resolve` gives in the mode `continue_stale` for an expired or revoked activation does not select a `ref`.

The dated selection of a subject changes only at the `from` date and the `until` date of an event of that subject. Thus the Host examines the `from` date of the activation and each such event date in the interval.

These points follow:

- The prerequisite must be active for the full interval of the dependent activation. A dependent candidate with a longer interval than its prerequisite does not activate.
- The order of the two `activate` requests is fixed: the prerequisite first. One request cannot activate the two candidates.
- The check does not read the verdicts of the prerequisite candidate. An active candidate has them, because `activate` checks them.
- A retry of an `activate` request with the same `request_key` gives the stored result, as each write does. It does not apply the check again.

| Code | Use |
|---|---|
| `prerequisite_not_active` | A prerequisite head of the snapshot is not a subject of the Host, or it does not select the named candidate for each date of the activation. |

## Records

The event record of an activation of a dependent candidate has the field `requires`, with the `requires` array of the snapshot. An event record of a snapshot without the field has the bytes of an earlier Host.

The activation record of [ACTIVATION.md](../activation/ACTIVATION.md) has the optional field `requires`, with the `requires` of the event. An activation record of an event without the field has the bytes of an earlier Host. A consumer that reads an activation record with `requires` checks, in its own store, that each named candidate is the active candidate of its head.

The records name the candidate `ref` of each prerequisite. They do not name the events of the prerequisite heads that the check read.

## Reads

### `resolve`

The selection of a dependent subject has the field `requires` if the selected event has it. Each entry is `{"collection", "partition", "ref", "selected"}`. `selected` is `true` if the prerequisite head selects the `ref` at the date of the read, at the root of the read. Else it is `false`, also for a head that the Host does not serve.

`resolve` does not refuse a selection with a prerequisite that is not selected. The application decides what a reader does with such a selection.

### `proposal`

The `proposal` read of a snapshot with `requires` has the field `requires`. Each entry is `{"collection", "partition", "ref", "selected"}`. `selected` is `true` if the two conditions of the [activation check](#activation-check) are true for the entry, for the interval of the snapshot, at the root of the read. Thus a reviewer sees the prerequisites of a proposal, and which of them stop an `activate` at this root.

The snapshot in the result also has its field `requires`, as the store has it.

## Replay

A replay of a content activation is `resolve` with the `cursor` of an earlier root ([CONTENT.md](CONTENT.md#qualification-and-activation)). It gives the `requires` entries of the event that the date selected at that root, with the `selected` values of that root. A later `suspend` of a prerequisite head changes the value at a later root. It does not change the value at the earlier root.

The activation check is a function of the snapshot and of the events of the prerequisite heads at the root of the write. A reader can apply the conditions again to the events of that root.

## Protocol version

Wire protocol 1.4 has the `requires` field of the `resolve` result and of the `proposal` result ([PROTOCOL.md](../PROTOCOL.md#version-14)). The versions before 1.4 do not describe the two fields, so the adapter of the wire protocol removes them from the results of these versions. The other fields of the results do not change.

A manifest with `requires` is text in the `candidate` field of `propose`. Thus protocol 1.3 also carries the `propose` of a dependent candidate, and `activate` applies the check for each protocol version. The code `prerequisite_not_active` is a new code of the Host.

## Vectors

[`vectors/prerequisite-cases.json`](vectors/prerequisite-cases.json) has `subjects`, `manifests` and two lists. `subjects` gives the subjects that the Host of the cases serves. `manifests` gives each manifest text and its `ref`. The `ref` values were calculated with `shasum -a 256`. The checker calculates them again with Python `hashlib`.

- Each item of `rule_cases` has a `manifest` text and the `expect` of the rules of CONTENT.md, of the layer rules and of the rules of this file.
- Each item of `cases` starts with an empty store, and a source and a plan for each subject. Each step has one operation and an `expect`:
  - `propose`: the manifest name, with `from` and `until`. The result is the name, or `{"error": <code>, "rule": <rule>}`.
  - `approve`: the manifest name. The fixture runner gives a passed report for the last proposal of that name, and a reviewer accepts it. The step has no result.
  - `activate`: the manifest name. The request activates the last decision of that name, with the optional `targets`, a list of manifest names. The result is the name, or `{"error": <code>}`.
  - `suspend`: the subject, with `from`, `until` and `targets`, a list of manifest names. The step has no result.
  - `mark`: keep the current root as a named cursor.
  - `resolve`: the subject and the `date`, with an optional `cursor` name. The result is `{"candidate": <name>}`, with the `requires` list of the read for a dependent candidate, or `{"error": "out_of_scope"}`.
  - `proposal`: the manifest name. The result is the `requires` list of the read.

The five cases that #256 names are `active`, `not-active-then-active`, `unknown-head`, `own-head` and `suspended-later`.

`check_prerequisite.py` does these checks:

1. It checks each `ref` of `manifests`, and each manifest against the rules.
2. It applies the rules to each rule case.
3. It runs the steps of each case on a model of the events, with the selection rule of [SUPERSESSION.md](../supersession/SUPERSESSION.md), and compares each result with `expect`.
4. It checks that each rule and each code of this file has one or more cases.
5. A self-test changes a copy of the vectors and checks that the checker reports each change.

Agreement of the checker and the vectors shows that the two agree with each other. It does not show that a Host agrees.

The Go test `TestPrerequisiteRuleVectors` in [`prerequisite_test.go`](../../lifecycle-core/prerequisite_test.go) runs the rule cases on the Host rules. `TestHostPrerequisiteVectors` runs each case on a Host with a fixture runner. After each refused `activate`, it checks that the root did not change. It also checks the `requires` field of each snapshot, each event and each signed activation record against the manifest.

[`../vectors/session-prerequisite.json`](../vectors/session-prerequisite.json) has the steps that the sidecar can run: the `propose` of a prerequisite and of a dependent candidate, and the refusals of rules 20 and 21. `TestPrerequisiteOnTheWire` in `../../lifecycle-core/protocol/` runs the activation check and the two reads through the Unix socket and through the HTTP binding, for the versions 1.3 and 1.4.

## Limits

- The Host does not suspend a dependent activation when a prerequisite stops being selected. The `resolve` read reports it, and the application decides.
- A prerequisite head must be a subject of the Host, in the scope of the Host. A prerequisite on a head of a different scope or of a different Host is not possible.
- The check reads the dated selection only. It does not check that the prerequisite candidate is the head of its subject, so a prerequisite can be an active candidate that a newer proposal will replace.
- The Host does not check that the `ref` of an entry is a candidate that the store has. A wrong `ref` is never selected, so `activate` refuses.
- A cycle of two manifests that name each other never activates, because each waits for the other. The Host does not report the cycle at `propose`.
- A manifest has 16 prerequisites or fewer.
- The `resolve` read of a dependent subject reads the events of each prerequisite head. The `proposal` read does the same for each event date in the interval.
- The fields are not signed apart from the records that hold them. A digest is an identity of bytes, not a signature.
