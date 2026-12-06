# Content service

This example is a service that embeds the Go lifecycle Host for a content workflow. Remote callers use it through the HTTP binding and an optional Unix socket. An application copies this folder. Then it replaces the runner, the policy text, the publisher and the store settings.

The example is experimental ([STABILITY.md](../../docs/STABILITY.md#experimental-surfaces)). It has no compatibility promise.

## What the application replaces

| Part | File | What the example does |
|---|---|---|
| Item runner | [runner.go](runner.go) | It reads `<item_id>.md` from the `items` directory and compares the digest and the size with the plan cases. Replace it with the checks of your content. |
| Policy text | [policy/](policy/) | `report_passed ? "accept" : "refuse"`. A person approves it as a `cel-typed/v1` bundle. |
| Conflict check | [check/](check/) | A note conflicts if an upstream item that it depends on changed or went away. |
| Publisher | [publisher.go](publisher.go) | It writes each signed activation and suspension record to `publish_dir`, with the SHA-256 of the record as the file name. A retry of the same bytes succeeds. Other bytes for an existing name fail. |
| Context | [context.json](context.json) | The tenant scope, the heads, the verdict requirement of each head, the policy function and the conflict check. |
| Store settings | `store` in the configuration | `git` or `sqlite`. The SQLite store needs the build tag `entelos_sqlite`. [store.go](store.go) is the switch. A later store adapter adds one entry there. |

## What the application keeps

- The authentication of [AUTH.md](../../src/lifecycle-core/cmd/entelos-sidecar/AUTH.md): signed claims from the issuer file on HTTP, and the credentials file on the socket. The service uses the same protocol functions as the sidecar.
- The signing key in a private file, and `Host.SetSigner`.
- The health read and the configuration checks.
- The composite runner in [runner.go](runner.go). The Host accepts one runner identity, but a content service needs two runners: the CEL runner for the policy and the check, and the item runner for content. The composite identity is a digest of the CEL build and the item runner identity. The composite runner sends a content candidate to the item runner and each other candidate to the CEL runner.

## Configuration

The service reads one JSON file: `content-service --config FILE`. An unknown field, a second JSON value or a missing field stops the start. The file holds no secret. It names these files and addresses:

| Field | Value |
|---|---|
| `store` | `{"kind": "git" or "sqlite", "path"}` |
| `context` | The trusted host context. It must not contain `actor` or `roles`, because a credential gives them. |
| `runtime`, `work` | The pinned CEL executable and its work directory. |
| `schema` | The directory `src/protocol/schema`. The approval schemas are in `../approval/schema` from it. |
| `items` | The directory of the item files. |
| `socket` | Optional. The path of the Unix socket. |
| `http_listen`, `http_allow_remote` | An IP literal and a port. A remote address needs `http_allow_remote` and a TLS proxy in front of the service. |
| `issuer_file`, `credentials_file`, `signing_key` | Private files: mode 0600, owned by the user of the process. |
| `publish_dir` | The directory of the stub publisher. |

When the service listens, it writes one line to stdout, for example `{"http":"127.0.0.1:8080","status":"listening"}`.

`GET /health` needs no credential. It gives the store kind, the key ID of the signer and the protocol versions. It gives no secret and no store content.

## The content cycle

[service_test.go](service_test.go) starts the service and runs this cycle over HTTP with protocol 1.5. The expected values come from the specs and from the files of this folder.

1. A person approves the policy and the conflict check. `policy_decide` on the policy itself gives `route` with the reason `policy_change`.
2. `menu/main` has the requirement `human`. `policy_decide` gives `route` with the reason `human_required`. A person accepts, and the decision activates.
3. `notes/main` is a layer on the menu (`upstream`), and it requires the active menu (`requires`). The policy accepts it, and its decision activates it. `policy_replay` gives `same`.
4. A new menu changes the soup. The `rebase` of the notes keeps `note-bread` clean and sends `note-soup` back to review. `rebase_replay` gives `same`.
5. `entelos-verify` checks each of the four published records offline against the public key set.

Run it from this folder with the pinned CEL executable:

```sh
go -C ../../src/cel-handoff build -o "$PWD/cel-handoff" ./cmd/cel-handoff
LIFECYCLE_CEL_BINARY="$PWD/cel-handoff" go test -count=1 .
LIFECYCLE_CEL_BINARY="$PWD/cel-handoff" CONTENT_SERVICE_STORE=sqlite go test -count=1 -tags entelos_sqlite .
```

Remove the `cel-handoff` file after the run.

## Image and deployment

Build the image from the root of the repository:

```sh
docker build -f examples/content-service/Dockerfile -t content-service:local .
```

The final stage is a distroless image, pinned by digest, with no shell. It runs as the user `nonroot`. It has the service, the CEL executable, the protocol schemas and the git program, because the Host reads the git version when it starts. The configuration, the context and the three private files come from mounts. The store, the work directory and the publish directory are volumes.

[image_test.go](image_test.go) starts the image with a read-only root file system, no capabilities and mounted files only, one time for each store kind. Run it with `CONTENT_SERVICE_IMAGE=content-service:local go test -run TestImageStart .`. Docker must be able to mount the temporary directory of the test.

[deploy/deployment.yaml](deploy/deployment.yaml) is a sample for a cluster. It is not a tested release file. A secret volume gives the owner root, so an init container copies the private files to a memory volume as the user of the service.

## Limits

- One writer process for one store. The example has no high availability and no backup.
- The stub publisher writes to a local directory. Replace it for a real target.
- The HTTP binding has no TLS. Put a TLS proxy in front of a remote listener.
