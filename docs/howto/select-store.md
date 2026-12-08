# Select a store

This page describes the v1.2.0 release.

Choose the storage adapter for your content service and start a new history.

## Before you start

First, create the private `GUIDE_WORK` directory in [Embed the Host](embed-host.md).
Read the adapter limits in [SUPPORT.md](../SUPPORT.md#operating-limits).
Plan backups and keep the history needed for replay.

## Use Git

Choose an unused path for a dedicated bare repository.
Set the `store` field of the content-service configuration.

```json
{"kind":"git","path":"<absolute work path>/kitchen.git"}
```

Start the service with that configuration.
The default build calls `lifecycle.OpenGitStore(path)` at startup.
It creates a bare repository if the path is absent.

## Use SQLite

Build the service with the SQLite adapter.

```sh
go -C examples/content-service build -tags entelos_sqlite -o "$GUIDE_WORK/content-service-sqlite" .
```

Choose a new file in a private directory on a local filesystem.
Set the `store` field for that build.

```json
{"kind":"sqlite","path":"<absolute work path>/kitchen.db"}
```

Start that build with the new configuration.
The service calls `lifecycle.OpenSQLiteStore(path)`.
Use a SQLite-aware backup that includes the WAL state.
See the [SQLite limits](../SUPPORT.md#experimental-sqlite-store).

## Use PostgreSQL from Go

Use the separate `github.com/mohanraj00/entelos/src/lifecycle-core/pgstore` module.
Give it a pool that your application owns.
The example command accepts Git and tagged SQLite.
Embed the Host in your application to use PostgreSQL.

Import `context`, `github.com/jackc/pgx/v5/pgxpool` and the `pgstore` package.

```go
func openKitchenStore(ctx context.Context, pool *pgxpool.Pool) (*pgstore.Store, error) {
    if err := pgstore.Migrate(ctx, pool); err != nil {
        return nil, err
    }
    return pgstore.Open(ctx, pool, "kitchen")
}
```

Run `Migrate` once per database before you open its stores.
Pass the opened store to `lifecycle.NewHostWithRunner`.
Keep the pool open while the Host uses the store.
For the writer turn, use `store.AcquireWriterTurn(ctx, maxWait)`.
Use the returned cursor for the write and defer the returned release function.
Follow the [PostgreSQL writer turn and pool rules](../SUPPORT.md#postgresql-store).
Follow the [backup and restore procedure](../SUPPORT.md#back-up-and-restore-a-postgresql-store).

The [`postgres` CI job](../../.github/workflows/ci.yml) tests these steps in `TestLifecyclePath`, `TestWriterTurnSerializesWrites` and `TestBackupRestoreAndCheck`.

## Start a new history

Use a fresh path for Git or SQLite.
Use an unused name for PostgreSQL.
Stop new work on the old store.
Keep write access to it for `replay`, which writes a receipt.
Keep the build needed to replay its recorded answers.
Author and qualify the initial candidates in the new store.
For PostgreSQL, the `postgres` CI job tests separate histories in `TestStoresAreIsolated`. There is no CI test for the full change from one adapter to another.

## Expected result

The fresh store starts at the empty cursor.
Its first accepted write gives a cursor for the new history.
The old store keeps its own cursors and records.

## Common refusals

| Code | Cause |
|---|---|
| `invalid_store` | The Git repository is not bare, or the database has an incompatible store version. |
| `stale_revision` | Another write moved the root. Read it again and re-evaluate. |
| `writer_turn_timeout` | PostgreSQL could not give the writer turn before the deadline. |
| `store_error` | A store operation failed, for example a SQLite lock wait or a database error. |

See [Concepts](../CONCEPTS.md), [resolve](../operations/resolve.md), [replay](../operations/replay.md),
[the storage port](../../src/cel-lifecycle/storage-port-spec.md) and [SUPPORT.md](../SUPPORT.md).
