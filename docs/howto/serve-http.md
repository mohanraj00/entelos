# Serve HTTP with signed claims

This page describes the v1.2.0 release.

Serve the content API behind a TLS proxy and connect an approval dashboard on the same origin.

## Before you start

Build the binaries in [Embed the Host](embed-host.md).
Prepare the [context](configure-heads.md), [store](select-store.md) and [signing key](signing-and-publisher.md).
Use a TLS proxy and a claim issuer that your application operates.

## Configure the service

Use [the example configuration](../../examples/content-service/README.md#configuration).
Set `runtime` to the built CEL binary.
Set `schema` to the absolute path of `src/protocol/schema`.
Set `items` to the path of `examples/content-service/items`.
Set the work, store and publish paths inside the work directory.
Use `127.0.0.1:8080` for `http_listen` if the proxy runs on the same machine.
Keep the connection from the proxy to the service on loopback or on a private, encrypted network.
For a remote connection, set `http_allow_remote` to `true` and permit access only from the proxy.
The service uses plain HTTP and each API request carries a bearer credential.

Set `issuer_file`, `credentials_file` and `signing_key` to private files.
Use mode 0600 and the operating system user of the service.
Give `issuer_file` the public Ed25519 keys and the allowed subjects and roles.
Use the file shapes in [APPROVAL.md](../../src/protocol/approval/APPROVAL.md#credentials).
Keep roles equal for actors that appear in both credential files.
Issue a separate signed claim to each authenticated reviewer.
Set `tenant` to `kitchen` and match `iss` and `aud` to the issuer file.
Set the claim's time bounds with the issuer's UTC clock.

Save the service configuration as `config.json` in the work directory.
Start the service.

```sh
"$GUIDE_WORK/content-service" --config "$GUIDE_WORK/config.json"
```

Terminate TLS at the proxy.
Forward `POST /v1/request` and its Authorization header to the service.
Use a loopback Host header on the upstream request when the listener is on loopback.
Use the proxy for ingress controls such as rate limits and access to the listener.

## Send an operation

Save a request envelope to `request.json` in the work directory.
This read lists the first page with the reviewer credential.

```json
{"protocol":"1.5","request_id":"r-1","operation":"proposals","body":{"limit":2}}
```

For writes, include `expected_revision` and `request_key` in the body.
Use the current store cursor, or `""` before the first write.
After an accepted write, read `result.cursor` and `result.result`.
An exact retry uses the same request key and body.
Use `result` directly for reads.

Set `SERVICE_URL` to the proxy's HTTPS origin.
Give the client a private `authorization.header` file with one Authorization bearer header.
Keep that file with mode 0600 and outside any served directory.

```sh
curl --silent --show-error --header @"$GUIDE_WORK/authorization.header" \
  --header 'Content-Type: application/json' --data-binary @"$GUIDE_WORK/request.json" \
  "${SERVICE_URL%/}/v1/request"
```

Check the JSON `status` and `diagnostic.code`.

## Connect the approval dashboard

Use a clean checkout of the dashboard kit at the pin in [mugham.json](../../examples/approval-dashboard/mugham.json).
Set `MUGHAM_SOURCE` to that checkout's path.
Assemble the public site from the repository root.

```sh
python3 -B - "$GUIDE_WORK" "$MUGHAM_SOURCE" <<'PYTHON'
import runpy
import sys
from pathlib import Path

dashboard = runpy.run_path("examples/approval-dashboard/run.py")
work = Path(sys.argv[1])
fetch_kit = dashboard["fetch_kit"]
build_site = dashboard["build_site"]
kit, _ = fetch_kit(work, Path(sys.argv[2]))
build_site(work, kit, None)
PYTHON
```
For content proposals, edit `$GUIDE_WORK/site/api.js` and change `protocol: '1.1'` to `protocol: '1.5'`.
The shipped dashboard uses 1.1, which gives `unsupported_subject` on a content proposal detail read.
Serve `$GUIDE_WORK/site` at the TLS origin of `/v1/request`.
Never serve `$GUIDE_WORK`. It contains private files.
Use the reviewer's signed claim in the dashboard credential field.
Set [`actor_kinds` in the Host context](configure-heads.md#install-the-context) before the first verdict so `decide` records the reviewer's kind.
The dashboard lists open proposals. To read an accepted proposal, send [`proposal`](../operations/proposal.md) as a reviewer with its `snapshot_ref`.
A passed content report shows `Cases passed 0 of 0` because this counter reads only the CEL case results.
For prerequisite and conflict details, use the `proposal` JSON fields.

## Expected result

The service prints a listening record with `status: listening`.
The `GET /health` response gives the store kind, the signer key ID and supported protocol versions.
A valid reviewer claim permits proposal reads and the `decide` write.
For the example cycle, run `TestContentCycleOverHTTP` as described in the [example README](../../examples/content-service/README.md#the-content-cycle).

## Common refusals

| Code | Cause |
|---|---|
| `unauthenticated` | The claim is missing, expired or fails the issuer checks. |
| `forbidden` | The principal lacks the operation's role. |
| `invalid_request` | The HTTP request or envelope has the wrong shape. |
| `invalid_frame` | The body exceeds the request bound. |

See [Concepts](../CONCEPTS.md), [proposals](../operations/proposals.md), [decide](../operations/decide.md),
[APPROVAL.md](../../src/protocol/approval/APPROVAL.md#http-binding) and
[Sidecar authentication](../../src/lifecycle-core/cmd/entelos-sidecar/AUTH.md).
