# Install a signer and publisher

This page describes the v1.2.0 release.

Sign the Host records, publish activations and suspensions, and rotate the signing key.

## Before you start

Use a Host and a store from [Embed the Host](embed-host.md) and [Select a store](select-store.md).
Use a private work directory for a test key.
Use your own key store for a deployment.

## Make a test key

From the repository root, build `entelos-keygen` and give `--out` the path of a new private file.

```sh
go -C src/lifecycle-core build -o "$GUIDE_WORK/entelos-keygen" ./cmd/entelos-keygen
"$GUIDE_WORK/entelos-keygen" --out "$GUIDE_WORK/signing-key.json"
```

The command creates the file with mode 0600 and refuses an existing file.
It prints the public key set entry in `data.key`.
In `$GUIDE_WORK/keyset.json`, set `format` to `entelos.keyset/1` and `signer` to `content-service`.
Put the entry in the `keys` array.

Set `signing_key` in the content-service configuration to the private file's path.
Set `publish_dir` to the directory for published records.
Keep the private key with the signer.
Give consumers the public `keyset.json` through a trusted channel.

## Install a publisher

The example installs both adapters in `openHost`.
Use these calls on the Host before it serves requests.
Use the `*lifecycle.Signer` from `lifecycle.NewSigner`.
Use the publisher implementation in [publisher.go](../../examples/content-service/publisher.go).

```go
host.SetSigner(signer)
host.SetPublisher(dirPublisher{dir: publishDir})
host.SetPublishTimeout(lifecycle.DefaultPublishTimeout)
```

For your target, implement `Publish(ctx context.Context, record, signed []byte) error`.
Stop work when the context ends.
Accept a retry of the same bytes.
Keep the publisher independent of calls to the Host or store.
It runs while the store holds the write lock.

## Rotate the key

Generate a new key in a separate private directory.
Add its public entry with status `active` to the existing key set.
Set the old entry's status to `retired`.
Distribute the updated set before you start the Host with the new key.
Set a compromised key's status to `revoked` and distribute the changed set.
Revocation also refuses earlier signatures from that key.

## Expected result

The Host signs reviewer and policy decision records, event records, activation records and suspension records.
The example publisher writes signed activation and suspension files.
Their names are the SHA-256 of the unsigned record bytes with suffix `.json`.
With a retired key still in the set, consumers can verify its earlier records.

## Common refusals

| Code | Cause |
|---|---|
| `configuration_error` | The signing key document is invalid. |
| `publish_unsigned` | The Host has a publisher and lacks a signer. |
| `publish_unsupported` | The store cannot call the publisher before commit under its lock. |
| `publish_refused` | The publisher returned an error. The Host commits nothing. |
| `publish_timeout` | The deadline expired. The Host commits nothing, but the consumer can have the record. |

See [Concepts](../CONCEPTS.md), [activate](../operations/activate.md),
[suspend](../operations/suspend.md), [record](../operations/record.md),
[SIGNED.md](../../src/protocol/signed/SIGNED.md) and
[ACTIVATION.md](../../src/protocol/activation/ACTIVATION.md#publisher).
