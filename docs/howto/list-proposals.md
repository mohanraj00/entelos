# List open proposals

This page describes the v1.2.0 release.

Page through the open content proposals and read how long each one has waited.

## Before you start

Use a reviewer credential for the example scope `kitchen`.
Use [HTTP](serve-http.md) with protocol 1.5 for content detail reads.
Propose a menu or notes candidate without recording a final verdict.

## Read a page

Send this envelope to `POST /v1/request`.
For the transport command, see [Serve HTTP](serve-http.md).

```json
{"protocol":"1.5","request_id":"r-1","operation":"proposals","body":{"limit":2}}
```

Check `status`.
Read `result.proposals`.
Use `submitted_at` for the submission time and `wait_seconds` for elapsed seconds.
Read `state` to see whether the proposal is ready for a verdict.
For a `not_approvable` proposal, read its `refusal`.

## Continue the list

If `next_cursor` is present and nonempty, put it in the next list body.
Keep `limit` in the body.
Replace the value in angle brackets with the returned page token.

```json
{"protocol":"1.5","request_id":"r-2","operation":"proposals",
 "body":{"limit":2,"cursor":"<next_cursor>"}}
```

Stop when `next_cursor` is empty.
Use the page's store `cursor` for the evidence read.
Use a `snapshot_ref` from the page.

```json
{"protocol":"1.5","request_id":"r-3","operation":"proposal",
 "body":{"snapshot_ref":"<snapshot_ref>","cursor":"<store cursor>"}}
```

Start without a page token again to see later changes.

## Expected result

The list gives the oldest open proposals first.
The snapshot reference orders proposals with the same submission time.
The first page fixes the store revision and `as_of` for later pages.
The wait is `as_of` minus `submitted_at`.
An older snapshot without a submission time has no `wait_seconds` and appears last.
A clock change can give a negative wait.
A route with no decision keeps a ready proposal in `awaiting_verdict`.

## Common refusals

| Code | Cause |
|---|---|
| `unauthenticated` | The credential fails authentication. |
| `forbidden` | The principal lacks the reviewer role. |
| `invalid_cursor` | The page token is invalid, belongs to a different context, or names an unavailable store root. |
| `invalid_request` | The page token has no `limit`, or the limit is outside the allowed range. |

See [Concepts](../CONCEPTS.md), [proposals](../operations/proposals.md),
[proposal](../operations/proposal.md) and [APPROVAL.md](../../src/protocol/approval/APPROVAL.md#operations).
