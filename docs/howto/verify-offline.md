# Verify a record offline

This page describes the v1.2.0 release.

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
