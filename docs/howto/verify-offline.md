# Verify a record offline

The signature-verifier steps describe v1.2.0. The `CheckPublished` section describes the experimental consumer check in the unreleased v1.3 source.

Verify the signature and the record bytes with a trusted public key set.

## Before you start

Get the public key set from the signer through a trusted channel.
Get one signed activation file from the example publisher.
Use [Install a signer and publisher](signing-and-publisher.md) to produce these files.
Use the work directory from [Embed the Host](embed-host.md).

## Use the verifier command

From the repository root, build the command.
Put the public key set and the signed document in the work directory.
Use the names `keyset.json` and `signed.json` for these copies.

```sh
go -C src/lifecycle-core build -o "$GUIDE_WORK/entelos-verify" ./cmd/entelos-verify
"$GUIDE_WORK/entelos-verify" --keys "$GUIDE_WORK/keyset.json" "$GUIDE_WORK/signed.json"
```

Check the process exit status.
Exit 0 gives a JSON response with `status: ok`.
Exit 1 gives a refusal.
Exit 2 gives a usage error.

## Verify from Go

Import `github.com/mohanraj00/entelos/src/lifecycle-core` as `lifecycle`.
Read the public key set and signed record into byte slices.
For an activation, pass those bytes to this function.

```go
func verifyActivation(rawKeys, signed []byte) (lifecycle.Object, error) {
    keys, err := lifecycle.ParseKeySet(rawKeys)
    if err != nil {
        return nil, err
    }
    return lifecycle.VerifyActivation(signed, keys)
}
```

Use `VerifySuspension` for a suspension.
Both functions check the signature and the record shape.
`VerifySigned` verifies the signed document and its record bytes without checking the record shape.
Check the error before you use the record.
Check the record kind, scope and subject for your use.
For an activation, check the snapshot and candidate references, `base`, the `from` and `until` interval, `applicability` and `requires` when present.
If you need the current selection, read `resolve` from the Host for the intended date.
Check each item against its digest and size before you serve the item bytes.

## Compare the activation with the local head

The source reference has a consumer check, `CheckPublished`, for a caller that keeps its head and the active prerequisite heads. Pass the original signed document and key-set bytes, the trusted subject, the current head, the prerequisite references, the exact received manifest bytes and the accepted-event identities for the trusted signer and subject. A nil head means unknown. A pointer to an empty string is the known first head. Supply an empty `Events` list for a known empty history and nil when the history is unknown. Suspension checks that its targets are known events and returns the signed ordered list.

For a CEL candidate, the manifest reference includes its media type and a zero byte before the text. Content uses the SHA-256 of the manifest bytes alone. See [Consumer check](../../src/protocol/activation/ACTIVATION.md#consumer-check) for the refusal order and local-state rules.

The browser reference uses the same Go check in WebAssembly. Build it with `GOOS=js GOARCH=wasm go -C src/lifecycle-core build -o "$GUIDE_WORK/entelos-consumer.wasm" ./cmd/entelos-consumer-wasm`, and load the Go release's `wasm_exec.js` with [entelos-consumer.mjs](../../src/protocol/activation/web/entelos-consumer.mjs). Pass the module bytes to `loadConsumerVerifier` and use the returned check function with the `ConsumerInput` JSON shape. Byte arrays are base64-encoded strings in that shape. The check performs no network request.

A result of `ok` verifies the received record against the supplied local state. It cannot establish that no newer record exists, that a key set is fresh or that all item bodies arrived. For `replayed`, acknowledge the identical accepted record and make no new state change.

For `event_conflict` or `target_mismatch`, refuse the update and recover trusted event history from evidence of earlier acceptance as needed. A target can also be an event that the Host activated before it had a signing key. There is then no published record reference to recover. A publisher refusal prevents the suspension from committing on the Host, so the target can stay active. Before installing a publisher on an existing Host, ask the owner to resolve these events and reconcile the Host and consumer state through a separate approved procedure. If this is not possible, do not install the publisher on that Host. The reference check has no recovery for a missing published record. Do not add an accepted identity without evidence of acceptance.

Keep accepted-event identities until the application verifies checkpoint evidence proving safe compaction. Do not discard them by time alone or truncate unverified history. For `ok`, check item digests and commit the new event identity and update together in one local transaction.

## Expected result

The example's signed activation verifies with its public key set.
The result identifies the signer, key and record kind.
The signature binds the exact record bytes.
The offline check has no current store cursor.

## Common refusals

| Code | Cause |
|---|---|
| `invalid_keyset` | The key set has invalid fields, encodings or key IDs. |
| `unknown_key` | The record names a key outside the set. |
| `revoked_key` | The key set marks the key as revoked. |
| `record_mismatch` | The record bytes differ from their reference. |
| `signature_invalid` | The signature fails the check. |

See [Concepts](../CONCEPTS.md), [record](../operations/record.md),
[resolve](../operations/resolve.md) and [SIGNED.md](../../src/protocol/signed/SIGNED.md).
