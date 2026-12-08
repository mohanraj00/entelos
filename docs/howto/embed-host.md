# Embed the Host

This page describes the v1.2.0 release.

Install the Entelos Host with a runner that checks your content.

## Before you start

Use Go 1.27.2 or later and Git.
Start at the repository root.
Use the synthetic files in [content-service](../../examples/content-service/README.md).

## Build the example

Keep the binaries and runtime files in a new work directory.

```sh
GUIDE_WORK="$(mktemp -d "${TMPDIR:-/tmp}/entelos-guide.XXXXXXXX")" &&
[ -n "$GUIDE_WORK" ] &&
export GUIDE_WORK &&
go -C src/cel-handoff build -o "$GUIDE_WORK/cel-handoff" ./cmd/cel-handoff &&
go -C examples/content-service build -o "$GUIDE_WORK/content-service" .
```

Use this work directory to [configure the heads](configure-heads.md) and [select a store](select-store.md).

## Install the runner

Use the runner types from [runner.go](../../examples/content-service/runner.go).
Put this function in the same Go package as those types.
Import `os` and `github.com/mohanraj00/entelos/src/lifecycle-core` as `lifecycle`.

```go
func embedHost(store lifecycle.Store, rt lifecycle.Runtime, items string,
    ctx lifecycle.Object) (*lifecycle.Host, error) {
    runner := &serviceRunner{
        cel:   &lifecycle.CELRunner{Runtime: rt},
        items: &itemRunner{files: os.DirFS(items)},
    }
    return lifecycle.NewHostWithRunner(store, rt, runner, ctx)
}
```

Open the CEL binary with `lifecycle.NewCELRuntime(binary, workDir)`.
Point `items` to the directory that holds `dish-bread.md` and the other item files.
Give `embedHost` the store, runtime, item path and context.

The composite runner uses the CEL runner for the policy and conflict check.
Its identity binds the CEL build and the identity of the item runner.
The item runner checks each file against its manifest entry and its plan case.
Supply the plan from an independent source.

## Qualify a proposal

Send `source` as the reviewer for the subject `content:menu/main`.
Use the interval and source text from [Get a policy verdict](policy-verdict.md).
Use [Serve HTTP](serve-http.md) to send bodies as wire operations.
Add the write controls to each request.

Send `plan` with the returned `source_ref`.
Give each case an `item_id`, a `digest` and a byte `size`.
As a shortcut in this example, copy the cases from the manifest entries below.
In a service, get the cases from a source independent of the manifest author.
Use `origin: stated by the test` and `supersedes: []`.
Keep the `plan_ref`.

Use this manifest for the first menu.
Encode it as a JSON string in `candidate.manifest`.
Use `candidate.kind: content`.

```json
{
  "format":"entelos.content/1","collection":"menu","partition":"main","base":"",
  "items":[
    {"item_id":"dish-bread","digest":"sha256:c3dbdae6607d5d1425b131da92947ece0d1a01e5c50349eba3716da507fc8470","size":41},
    {"item_id":"dish-soup","digest":"sha256:517f91242a59743591232f5a1bfb54c8935d5d84636ed2a0a0282126f2c4c524","size":30}
  ]
}
```

Send `propose` as the author with `candidate`, `source_ref`, `from`, `until` and `reason`.
The manifest supplies the head and base.
Keep the `snapshot_ref` from `propose`.

Set `expected_revision` in the `qualify` call to the current store cursor, held in the Go variable `cursor`.

```go
result, err := host.HandleAs("runner-a", []string{"runner"}, lifecycle.Object{
    "op": "qualify", "snapshot_ref": snapshotRef, "plan_ref": planRef,
    "expected_revision": cursor, "request_key": "qualify-menu-1",
})
```

Check `err` before you read the result.
In a service, get the actor and roles from verified credentials.

## Expected result

The result contains `report_ref` and `report` inside the write result.
The report has status `passed` when every expected digest and size agrees.
A changed file fails its case and gives a report with status `failed`.

## Common refusals

| Code | Cause |
|---|---|
| `configuration_error` | The runner or a required context field is absent. |
| `forbidden` | The principal lacks the `runner` role. |
| `unsupported_candidate_kind` | The CEL runner alone received a content manifest. The report is `unresolved`. |
| `stale_revision` | The store moved before the write. Read the current cursor and check the request again. |

See [Concepts](../CONCEPTS.md), [propose](../operations/propose.md),
[qualify](../operations/qualify.md), [CONTENT.md](../../src/protocol/content/CONTENT.md)
and [RUNNER.md](../../src/lifecycle-core/RUNNER.md).
