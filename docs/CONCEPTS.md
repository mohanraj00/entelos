# Content workflow concepts

This page describes the state after the v1.1.0 release.

This page explains the terms of the content workflow. Each section links to the spec that owns the rule. If this page and a spec differ, the spec is correct.

Use this workflow if an application serves approved content, for example documents, tables or rule files that Entelos does not run. For a CEL rule that Entelos runs, start with [WALKTHROUGH.md](WALKTHROUGH.md).

![Content path from a candidate to an offline check, with the rebase of a layer](diagrams/content-path.svg)

## The example

The [content service example](../examples/content-service/README.md) is a runnable service with two heads:

| Head | Items | Who can approve |
|---|---|---|
| `content:menu/main` | `dish-bread`, `dish-soup` | A person |
| `content:notes/main` | `note-bread`, `note-soup` | An approved policy |

The notes are a layer on the menu. They also require that the menu is active. The sections below use these names.

## Host, context and roles

The **Host** is the Go library that checks and records each operation. The application embeds it.

The **Host context** is the configuration that the application gives to the Host. A request cannot change it. It has these parts, with others:

| Term | Meaning | In the example |
|---|---|---|
| **Scope** | The owner name of the records. A request can use only records of the same scope. | `kitchen` |
| **Subjects** | The functions and content heads that the Host accepts, in `functions`. | `content:menu/main`, `content:notes/main` and two rule functions |
| **Actor** | The identity that makes a request, for example a person or a service. | `runner-a` is the runner |
| **Role** | What an actor can do. Each operation needs one role, for example `author` for `propose`, `runner` for `qualify` and `reviewer` for `decide`. | From the signed claims of the caller |

The application authenticates each caller. Then it gives the actor and the roles to the Host. The request body never gives them.

Specs: [APPROVAL.md](../src/protocol/approval/APPROVAL.md#principals-and-authentication), [KINDS.md](../src/protocol/verdict/KINDS.md#host-context). [INTEGRATION.md](INTEGRATION.md) lists what the application supplies.

## Candidate, item and manifest

A **candidate** is the object that a `propose` request gives for review. It has the kind `cel-bundle` or `content`.

A **content manifest** is a JSON text that lists the **items** by digest, size and optional media type. Entelos stores the manifest text. It does not read, fetch or store the items. The application keeps them.

The **candidate reference** has the kind and a `ref`. For content, the `ref` is the SHA-256 digest of the exact manifest bytes. A digest is an identity, not a signature.

Spec: [CONTENT.md](../src/protocol/content/CONTENT.md).

## Head and base

A **head** is a collection and a partition, for example `menu` and `main`. Its subject is `content:menu/main`. The current head is the last proposal for that subject, approved or not.

The `base` of a new manifest names the candidate that it changes. If another proposal moved the head, `propose` refuses with `stale_base`.

Spec: [CONTENT.md](../src/protocol/content/CONTENT.md#host-behavior).

## Qualification

The application gives the **runner** that checks its content. `qualify` calls the runner with the plan cases, and the Host writes a report. The report is bound to one exact snapshot. It never moves to changed bytes.

The runner can also give a **`change_class`**, a short name for the type of the change. The application selects the names. The Host keeps the value in the report, and a policy can read it.

A passed report is not an approval.

Specs: [CONTENT.md](../src/protocol/content/CONTENT.md#qualification-and-activation), [POLICY.md](../src/protocol/policy/POLICY.md#policy-inputs).

## Verdict

A **verdict** is a decision on one candidate. The Host calculates its state from the store at each read:

| State | Meaning |
|---|---|
| `current` | The head has the content of the verdict. |
| `stale` | The head has other content. If the head returns to the same content, the verdict is current again. |
| `rejected` | A verdict on the candidate is a reject. |

A verdict can have a **kind**: `human`, `model` or `policy`. The Host context maps each actor to its kind. It can also set how many verdicts of each kind a candidate needs.

The actor of a verdict must differ from the producer and from the runner. One actor also cannot give verdicts of two kinds on the same content. If a verdict breaks one of these rules, `decide` refuses with **`separation_required`**.

Specs: [VERDICT.md](../src/protocol/verdict/VERDICT.md), [KINDS.md](../src/protocol/verdict/KINDS.md#separation).

## Policy verdict

A **policy** is a CEL rule that decides a proposal. A person approves and activates the policy first, as for each other rule. The answer of the policy is `accept`, `refuse` or `route`. `route` sends the proposal to a person. If the Host cannot get a valid answer, the result is also `route`.

The **policy inputs** are the values that a policy can read: the result of the report, the `change_class`, the review state of the evidence and the measured error bound. The Host builds each value from its records. A producer, a reviewer or a caller cannot supply one. If a policy needs an input that has no value, the proposal goes to a person.

The **verdict requirement** of a head is `human` or `policy`. The default is `human`. A policy function and a conflict check function also have the requirement `human`. The Host uses the kind in the stored decision. An accept from `decide` with kind `human` or no kind satisfies either requirement. An accept from `decide` with kind `policy` or from `policy_decide` satisfies only `policy`. An accept of kind `model` satisfies neither requirement.

In `activate`, name an accept that satisfies the requirement and has a valid report. The activation event records that accept. The Host checks the required counts on the snapshot.

An actor with no kind still satisfies `human` through `decide`. Name each actor that is not a person in `actor_kinds`. A `verdict_policy` with `"human": 1` also refuses an accept with no kind when there is no counted human accept. It applies to each head of the Host.

To stop the policy, suspend it. Then each proposal goes to a person.

Spec: [POLICY.md](../src/protocol/policy/POLICY.md), with the [policy inputs](../src/protocol/policy/POLICY.md#policy-inputs).

## Activation, supersession and suspension

An **activation** makes an approved candidate effective for a date interval. The `from` date is in the interval. The `until` date is not.

The caller confirms the applicability values of the manifest. Entelos compares them as exact data and does not interpret them.

Three actions change an earlier activation:

| Action | Effect |
|---|---|
| `targets` of a new activation | Masks the earlier event only in the interval of the new event. |
| `supersedes` of a new activation | Removes the earlier update from the start date of the new event, with no end. |
| `suspend` | Masks its targets on its dates, with no replacement. |

Specs: [ACTIVATION.md](../src/protocol/activation/ACTIVATION.md), [SUPERSESSION.md](../src/protocol/supersession/SUPERSESSION.md).

## Prerequisite

A manifest can have `requires`: a list of heads, each with an exact `ref`. `activate` refuses with `prerequisite_not_active` if a required candidate is not active on each date of the interval. Thus activate the menu before the notes.

The check occurs only at the activation. A later change of the menu does not suspend the notes. The `resolve` read shows if each prerequisite is still selected.

Spec: [PREREQUISITE.md](../src/protocol/content/PREREQUISITE.md).

## Layer and rebase

A **layer** is a head whose items depend on the items of a second head, the **upstream**. The manifest of a layer names the upstream candidate. An item names the upstream items that it uses in `depends_on`.

When the upstream head moves, [`rebase`](operations/rebase.md) makes a new layer candidate on the new upstream. A **conflict check**, an approved CEL rule of the application, gives one result for each item:

- A **clean** item is independent of the upstream change. It keeps a link to its earlier verdict.
- A **conflicting** item goes back to review. An item is also conflicting if the check is missing or fails.

In the example, a new soup makes `note-soup` conflicting, and `note-bread` stays clean.

A verdict is on a candidate, not on an item. Thus the new candidate needs its own report and verdicts, also if each item is clean. [`rebase_replay`](operations/rebase_replay.md) runs a stored rebase again and compares the result.

Spec: [REBASE.md](../src/protocol/content/REBASE.md).

## Publisher

A **publisher** is an adapter of the application. It gives each signed activation or suspension record to a consumer, for example a content store. The Host calls it before the commit. If the publisher refuses or uses its time limit, the Host commits nothing.

After a time limit or a failed commit, the consumer can have a record that the store does not have. A retry of the same request gives the same bytes. Thus the consumer must accept a record that it already has.

Spec: [ACTIVATION.md](../src/protocol/activation/ACTIVATION.md#publisher).

## Signed record and key set

With a signing key, the Host signs its verdict, activation and suspension records with Ed25519. A consumer checks a record with `entelos-verify` and a **key set**, with no call to the Host. The consumer must get the key set through a trusted channel.

A valid signature shows who signed the bytes. It does not show that the record is the current selection. Only the Host answers that question.

Spec: [SIGNED.md](../src/protocol/signed/SIGNED.md).

## Cursor and replay

A **cursor** names one accepted revision of the store. A write names the cursor that it read in `expected_revision`. If the store moved, the write refuses with `stale_revision`.

`resolve` with an earlier `cursor` gives the selection at that revision. Entelos does not run content, so this read is the replay of a content selection.

Spec: [storage-port-spec.md](../src/cel-lifecycle/storage-port-spec.md).

## Who does what

| The application | Entelos |
|---|---|
| Keeps the items and serves them | Keeps the manifests, the reports, the verdicts and the events |
| Gives the runner, the policy text and the conflict check | Calls them and records the results |
| Authenticates each caller and gives its roles | Checks the role, the scope and the separation of each request |
| Interprets the applicability values | Compares the values as exact data |
| Gives the publisher and keeps the signing key safe | Signs the records and calls the publisher before the commit |
