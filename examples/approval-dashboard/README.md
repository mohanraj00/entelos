# Approval dashboard

This example is a small standalone approval dashboard (issue [#157](https://github.com/mohanraj00/entelos/issues/157)). A reviewer sees the open proposals, the wait time, the evidence and the qualification result of each one. The reviewer records an accept or a reject verdict.

**The dashboard is optional. The [approval API](../../src/protocol/approval/APPROVAL.md) is the contract.** Any other client of the API can replace the dashboard. The dashboard has no state of its own. It reads and changes state only through the HTTP binding of the API.

## How it works

- The sidecar serves the page with `--http-static <directory>`. The page and the API thus have the same origin. The HTTP binding sends no CORS headers, so a page on another origin cannot read a response.
- The page sends each request to `POST /v1/request` with `Authorization: Bearer <token>`. In this example, the token is a local static token of `--credentials-file` (`--http-local-tokens`, loopback only).
- The page keeps the token in memory only. It does not store the token. A new page load needs the token again.
- The page uses the [mugham](https://github.com/mohanraj00/mugham) UI kit, release `v1.1.0`, with contract format 2. Each fill has the contract version `1.0.0`. [mugham.json](mugham.json) is the one pin: the repository, the tag and the commit. To change the kit version, change this file. `run.py` refuses a checkout if the tag or `HEAD` is not the pinned commit.
- The kit shows each value as text, never as markup. A proposal reason such as `<b>x</b>` shows as the characters `<b>x</b>`.
- A fill has no `actions` key. The page binds each action in code, and the kit refuses a fill with an `actions` key.
- The kit gives one `key` to all tries of one action. The page sends this key as the `request_key` of `decide`, so a retry of the same verdict does not record a second verdict.
- Each card and the form show their author in the authorship slot. The page binds the same actor to the element, so the kit refuses a fill that names a different author.

| Part | Kit component | Data |
|---|---|---|
| List | one `card` for each proposal, each with 6 `fact` | The result of `proposals`, the oldest first. The facts include the wait time and the verdict status. If no proposal is open, the list shows `No open proposal.` |
| Evidence | `card`, `fact` and `text` | The result of `proposal`: the snapshot, the source, each bundle text, each report and each verdict. |
| Verdict | two `action-button` (Accept, Reject) and one `editable-form` | The form keeps the reason in the page. It does not call the API. A button shows a confirm step first. After the person confirms, it sends `decide` with the kept reason. It shows `Done` only after the API gives the verdict record, and it shows the verdict reference from the receipt. If the API refuses, the button shows `Not done` and the refusal code. |

The page does not use `card-grid`, because a card grid gives one author to all of its cards. Each proposal and each verdict has its own author.

The page gets the author type of a verdict from the decision record. For other cards, it uses the writer's role.

| Item | Author | Type |
|---|---|---|
| Proposal card | The `producer` of the proposal | `agent` |
| Source card | The `attester` of the source record | `human` |
| Report card | The `runner` of the report | `system` |
| Human verdict | The `actor` of the decision record | `human` |
| Model verdict | The `actor` of the decision record | `agent` |
| Policy verdict | The `actor` of the decision record | `system` |
| Verdict with a missing or unknown kind | The `actor` of the decision record | `agent` |
| Reason form | The page, `approval-dashboard` | `system` |

If the API gives no id, the page shows the id `unknown`. A producer can be a person or an agent. The page shows each producer as `agent`, so it never shows the content of an agent as the content of a person.

The kit v1.1.0 also has `mu-citation` and `mu-excerpt`. The page does not use them, because the API gives no `https:` locator for a source or a bundle text, and the citation slot needs one.

The `proposal` read gives decision records. Each card shows the disposition, kind, actor and time.

- The card uses `kind` from the record. A missing kind shows `not stated`. An unknown kind shows as text with a limit of 200 characters.
- The kind `policy` has two sources ([KINDS.md](../../src/protocol/verdict/KINDS.md#relation-to-the-policy-verdict)):
  - A `decide` record of an actor that `actor_kinds` names as `policy`. The application runs the policy check and calls `decide` with its own credential. The record has `kind: "policy"` and no `policy_verdict_ref`.
  - A record that `policy_decide` writes. It has `kind: "policy"` and a `policy_verdict_ref`. A `policy_verdict_ref` takes precedence over `kind`.
- A policy verdict does not count as a human verdict, for either source. For the requirement rules of [POLICY.md](../../src/protocol/policy/POLICY.md#verdict-requirement), an accept of either source does not satisfy a head with the `human` requirement and satisfies a head with the `policy` requirement. On a `human` head, the Host ignores decisions with `policy_verdict_ref`; a `decide` record of a `policy` actor stays a decision on the snapshot but does not satisfy the requirement. The counts of `verdict_policy` count either source under the kind `policy` only.
- The list cards and the proposal card in the evidence view show the proposal status. A proposal that awaits a verdict shows `Waits for a verdict`. A superseded snapshot or a proposal with the refusal `stale_qualification` shows a status that starts with `Stale:`.

## Run it

`make verify` runs the browser test. To open the dashboard yourself, build the sidecar, `cel-handoff` and the record bundle as `verify.py` does. Then run:

```sh
python3 -B examples/approval-dashboard/run.py --work <new directory> --sidecar <entelos-sidecar> \
  --cel-binary <cel-handoff> --record-bundle <record-bundle> --serve
```

The script uses a clean pinned checkout supplied via `--mugham` or clones the kit at the pin. With `--serve`, it starts a sidecar on `127.0.0.1`, adds three synthetic proposals and sets the kind of both `reviewer-a` and `reviewer-b` to `human` in the Host context. It prints the URL and the path of a private file (mode 0600) containing both tokens. Open the URL and enter either token. Stop the script with Ctrl-C.

## Browser test

Without `--serve`, `run.py` runs [test/harness.html](test/harness.html) in headless Chromium. The harness loads the dashboard in a frame on the same origin. It types, presses and reads the shown text as a person does:

1. An unknown token: the page shows the `unauthenticated` refusal.
2. The list: three cards, the oldest first, with the wait time and the verdict status of each.
3. The evidence view of the oldest proposal: the facts, the bundle text, the report, the reason as text and the author of each card.
4. The confirm step: `Cancel` sends no action. A confirmed accept with no kept reason sends no request.
5. One verdict: `reviewer-a` accepts and confirms. The button is `Pending` before the receipt and `Done` after it, with the verdict reference. The page then shows the new verdict record.
6. One API refusal: the same actor rejects the same snapshot and confirms. The API refuses with `duplicate_verdict`, and the Reject button shows it.
7. The list after the verdict: the accepted proposal is not open.

The unit cases of the harness also show that the pinned kit refuses a fill with an `actions` key, a fill with no authorship slot, and a fill whose author is not the bound actor.

The test uses its own Host context. It leaves `reviewer-b` without a kind and adds the model reviewer `checker-m`, the `dashboard.policy` policy function and the `record.verdicts` head with the `policy` verdict requirement. This gives the test one stored verdict of each kind (`human`, `model`, `policy`) and one with no kind.

The seed uses wire 1.5 for `policy_decide` and uses the returned decision reference to activate the bundle for `record.verdicts`. The harness reads that proposal through the API and checks the text and author of all four verdict cards. Unit cases cover an unknown kind with markup characters, a policy reference that conflicts with the kind, and a hand-written `decide` record of a `policy` actor with kind `policy` and no `policy_verdict_ref`.

The expected values come from APPROVAL.md, issue #302 and the seed steps. After the browser exits, `run.py` reads the proposal as `reviewer-b` through the API. It checks that the verdict record exists and that its reference is the reference that the page showed.

The harness gets its job file from the site directory. That file holds a test token, so `run.py` adds it only in a test run, never with `--serve`.

## Limits

- The test runs in one browser: the Chromium of `ENTELOS_BROWSER` or a known path. The kit needs Chrome 123, Safari 17.2 or Firefox 138 or later.
- The page does not show the case inputs or the case outputs of a report. It shows the pass count.
- A bundle text longer than 10000 characters shows only its first 10000 characters, with the count of the omitted characters.
- The list shows at most 100 proposals. The page uses protocol 1.1. The API supports pagination from 1.2.
- The page does not refresh by itself. Press `Back to the list` to read the list again.
- A local static token is for a local run only. For a remote reviewer, use signed claims and a TLS front proxy, as APPROVAL.md says.
