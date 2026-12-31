# Support scope

This page describes the v1.2.0 release. The tags of this release are `v1.2.0`, `src/lifecycle-core/v1.2.0` and `src/lifecycle-core/pgstore/v1.2.0`.

I maintain this as a source reference and a Go dependency, not a hosted product or package-registry release. [STABILITY.md](STABILITY.md) names the stable surfaces. There is no support SLA or promised upgrade schedule.

The supported work is reproducing the supplied examples, fixing defects in documented contract/lifecycle behavior and reviewing dependency-pin updates with the same checks. Report a small neutral reproducer, source revision, tool versions and expected/actual behavior. Real customer data, credentials and confidential source material do not belong in reports.

The supplied examples include `examples/content-service` (#285): a service that embeds the Host for a content workflow, with an image build and a sample deployment. CI tests the service and starts the image. CI does not apply the sample deployment.

## Edge executor freeze

On 2026-11-13, the maintainer froze the edge executor line until v1.0 ([#162](https://github.com/mohanraj00/entelos/issues/162)). The line has these parts: the WASM build of the executor, the browser bridge, the IndexedDB receipt log, `ingest` of executor logs, and the planned gomobile package.

- The code and its tests stay. I do not remove them.
- No new work starts on this line until v1.0. I do not add a feature, an example or a platform.
- I still fix a security defect in the frozen code. I also keep the tests in CI.
- The frozen line gets no support beyond this. Report a security defect through [SECURITY.md](../SECURITY.md).

## Compatibility and retention

The reviewed local run uses Go 1.27.2, Python 3.14.6 and Git 2.54.0 on macOS arm64. The `standalone` job of the `CI` GitHub Actions workflow runs the same verifier on the `ubuntu-24.04` runner (x86_64) with Go 1.27.2, Python 3.14.6 and the runner's Git (2.56.0 in the first run). The same job also runs `verify.py` on the `macos-15` runner (arm64) with the same Go and Python versions and the runner's Git. Other toolchain/OS combinations have not been tested. The concurrency test requires POSIX fork; Windows is outside this reference's tested scope. The browser checks need a Chromium browser. `ENTELOS_BROWSER` names it, and CI uses the Chrome of the runner image. The sidecar is POSIX only. These runners are not a cross-platform support claim.

CEL Go is pinned to v0.32.0 and the author CLI source to commit 5eac36c53cd8971fa1e5548374238183e0d8b302. The module lockfiles select the dependency closure. A pin or runtime-source change requires new build identity, fresh qualification and the relevant checks. Keep the old build/inputs/artifacts for exact replay. The Git store does not archive executable toolchains for you.

[STABILITY.md](STABILITY.md) gives the compatibility promises, the stable and experimental surfaces, and the deprecation path. A surface that the stability pin does not check can change in any release. The exceptions are the promises for [record readability](STABILITY.md#record-readability-and-execution-compatibility) and the [PostgreSQL schema and fault codes](STABILITY.md#postgresql-store-adapter). Content hashes are not signatures or source authority.

Each stored record has a `format` field. The current value is `entelos.record/1`. The number after the slash is the major version. A reader reads only the major version that it knows. If a record has no `format` field or an unknown major version, the read fails closed with the diagnostic `unsupported_record_format`. If the `format` value has a different shape, the read fails with `invalid_record`. The storage port spec and the `record-format` storage vector define this rule.

[STABILITY.md](STABILITY.md#record-readability-and-execution-compatibility) gives the rules for record readability and execution compatibility across releases.

Stores from v0.1.0 are not migrated. The v0.1.0 snapshot declared the records unstable, and its records have no `format` field. The current code does not read them; each read of such a record gives `unsupported_record_format`. There is no migration tool. To keep a v0.1.0 store readable, keep the v0.1.0 code and build with it. Compatibility replay across record formats needs its own explicit design and tests.

## Operating limits

The implementation is for modest local histories and trusted host adapters. Each receipt commits through the same root. Backups, retention, filesystem durability, sensitive-data access and cleanup of unreachable objects are operator responsibilities.

High-volume services are outside the scope of the Git and SQLite adapters. For a shared database, use the [PostgreSQL store](#postgresql-store).

### Inspect limits

`inspect` uses the complete PostgreSQL scope index when available. Other adapters and PostgreSQL stores with an unavailable index read each stored object at the cursor for their scope check. The full scan gives `store_error` if one object exceeds 16 MiB or the total exceeds 256 MiB. The limit depends on bytes. Writes, retries and other reads continue. Use another read or run `inspect` at an earlier cursor below the limit.

On the memory store with the Host, one `invoke` record of the volume workload added 1,517 bytes of objects, so that workload reaches the limit at about 177,000 records. One run of [content-update](../examples/content-update/) stored 5,318 bytes of objects across 7 writes with a 2-item manifest. Larger manifests in each proposal reach the limit earlier.

### Git store volume

I use three limits for one Git store: a store size of 1 GB, a write p95 of 1 second and a retry of the first request of 300 seconds. The supported volume is 1000 receipts for each store and one writer at about 1 write per second ([#164](https://github.com/mohanraj00/entelos/issues/164)). The limit comes from one run of `TestGitStoreVolume` in `src/lifecycle-core/volume_test.go` on commit `d7f63f3`. The run was on an Apple M4 with 10 cores, 24 GiB of memory and an APFS SSD, with macOS 27.0.1 and Go 1.27.2. Other work also ran on the machine. The 1-minute load average was 10.75 at the start and 8.74 at the end. `make check` does not run the test. It runs only when `ENTELOS_STORE_VOLUME` names an output directory.

| Receipts | Store size | `state.json` | Write p50 | Write p95 | `inspect` | `decision_events` | Retry of the first request |
|---|---|---|---|---|---|---|---|
| 100 | 2.3 MB | 0.2 MB | 0.39 s | 0.77 s | 0.10 s | 0.11 s | 7.9 s |
| 500 | 51 MB | 1.0 MB | 0.40 s | 0.56 s | 0.18 s | 0.16 s | 49 s |
| 1000 | 209 MB | 2.0 MB | 0.36 s | 0.61 s | 0.37 s | 0.36 s | 194 s |
| 2000 | 831 MB | 4.0 MB | 0.64 s | 1.27 s | 0.60 s | 0.41 s | not run |
| 4600 | 4.37 GB | 9.3 MB | 0.70 s | 0.95 s | 0.87 s | 0.45 s | not run |

Each write commits the full `state.json`, so the store size grows with the square of the receipt count. The retry of an earlier request walks the first-parent history, so its time grows with the history. The run skipped the retry after 1000 receipts, because it took more than 60 seconds. It stopped the receipt phase when the store passed 4 GiB.

At 4600 receipts, one writer got about 1.2 writes per second at each offered rate from 5 to 100 per second. A higher offered rate gives a backlog, not more writes. Concurrent writers give fewer writes: 2 writers got 0.75 writes per second, and 4 writers got 0.45 writes per second. Of the 1541 attempts of the 4 writers, 1141 got `stale_revision` and retried.

The retry limit is the first limit that a store passes. From 500 to 1000 receipts, the retry time grew from 49 s to 194 s, about 4 times. If it grows with the square of the receipt count, it passes 300 seconds at about 1250 receipts. That estimate is not a measurement. The store size passes 1 GB between 2000 and 4600 receipts, and the write p95 passed 1 second at 2000 receipts. The supported volume of 1000 receipts keeps a margin of about 20 percent below the first limit.

Above 1000 receipts, writes and reads still give correct results, but the store size and the retry time grow fast. Do these steps:

1. Start a new store for a new history, and keep the old store for replay.
2. Make retries only for recent requests, or accept a longer retry time.
3. For a larger history or more than one writer, use the [PostgreSQL store](#postgresql-store). For a larger local history with one writer, see the [experimental SQLite store](#experimental-sqlite-store).

### Experimental SQLite store

Go callers can build with `-tags entelos_sqlite` and use `OpenSQLiteStore(path)` in a private directory on a local filesystem. Finish using the store and its views before calling `Close`. The CLI uses the Git adapter.

The SQLite store keeps each envelope by content reference, writes changed state paths by revision and indexes successful request keys. It commits all three in one transaction. It uses WAL, `synchronous=FULL` and an automatic checkpoint at 1000 WAL pages. Use a SQLite-aware backup and keep the paired database and WAL together. A long read transaction can delay checkpoints. A Go view captures the revision and releases the read transaction when it returns.

SQLite holds the database-wide write lock while the Host waits for the publisher. The Host limits this wait to 10 seconds by default (`DefaultPublishTimeout`). Use `Host.SetPublishTimeout` to change the limit. If the publisher gives no answer by the deadline, the Host ends the write with `publish_timeout`. If the lock stays held through the 1-second SQLite busy wait, a second writer gets `store_error`.

For trusted callers that set the expected revision, the volume harness uses a bounded queue. It reads the head when a request leaves the queue and gives the Host an explicit expected revision. Other writers can still move the head. A publisher may finish before a local commit fails, so its external write must tolerate a retry of the same bytes.

The measured operating range for this experimental workload is up to 20,000 receipts with one writer. This range comes from one run under host load. The limits were 1 GB on disk, 1 second for write p95 and 300 seconds for the first-request retry. The harness uses the same Host workload and fixture runner as the Git volume test. Sizes include the database, WAL and shared-memory file. Each percentile covers the writes since the previous checkpoint. Every retry returned the original result and cursor.

`TestSQLiteStoreVolume` ran on an Apple M4 with 10 cores, 24 GiB of RAM and an APFS Apple SSD AP0512Z. The OS was macOS 27.0.1 (26A434), arm64. The base revision was `6f66e0034df9bd7680e0a881d92953747982133f` with the #246 adapter before its commit. The core implementation was `sha256:4e96245952a11f1aadd19d203cf63f5fca9998f0d86755a6c84e10a510c582a8`. The build used Go 1.27.2, `modernc.org/sqlite v1.63.0` and `entelos_sqlite`. The run used `GOMAXPROCS=2` and `GOGC=500`. Other work ran on the machine. The 1-, 5- and 15-minute load averages were 20.46, 49.61, 41.18 at the start and 7.86, 9.65, 21.98 at the end.

| Receipts | Store size (MB) | Write p50 (ms) | Write p95 (ms) | `inspect` (ms) | `decision_events` (ms) | First retry (ms) |
|---:|---:|---:|---:|---:|---:|---:|
| 100 | 4.87 | 1.091 | 2.540 | 5.098 | 0.385 | 0.233 |
| 500 | 8.77 | 2.827 | 8.839 | 61.560 | 2.670 | 0.150 |
| 1,000 | 13.83 | 6.735 | 15.224 | 71.884 | 5.783 | 0.148 |
| 2,000 | 24.04 | 18.207 | 105.621 | 380.611 | 32.732 | 0.159 |
| 4,600 | 49.95 | 78.289 | 393.149 | 373.962 | 35.253 | 0.480 |
| 5,000 | 53.68 | 56.579 | 89.811 | 390.224 | 26.405 | 0.358 |
| 10,000 | 103.88 | 83.696 | 234.028 | 1913.861 | 175.393 | 0.590 |
| 20,000 | 203.71 | 110.378 | 221.772 | 2386.383 | 85.144 | 2.219 |

The receipt phase ended at the 20,000-receipt test target. The adapter still copies the decoded view in memory for each new request. A historical read rebuilds state for its revision.

To repeat, set `ENTELOS_SQLITE_VOLUME` to a fresh directory outside the source tree and run `go test -tags entelos_sqlite -run '^TestSQLiteStoreVolume$' -v -timeout 0 .` from `src/lifecycle-core`. The test saves completed checkpoints and per-write timings.

The offered-rate and concurrency tests used a separate 2,000-receipt run of the same build. The larger run stopped after saving its final receipt checkpoint. The 1-minute load average for the comparison was 29.80 at the start and 126.43 at the end. At offered rates of 5, 10, 20, 50, 100 writes per second, one direct writer completed 5.1, 9.9, 11.6, 9.2, 9.3 writes per second, respectively. Each phase ran on a growing store under changing load. Latency includes retries and queue wait.

| Writers | Mode | Successes | Stale faults | Lock timeouts | Writes per second | Write p50 (ms) | Write p95 (ms) |
|---:|---|---:|---:|---:|---:|---:|---:|
| 1 | Direct | 100 | 0 | 0 | 16.88 | 38.87 | 152.13 |
| 1 | Queue | 100 | 0 | 0 | 23.91 | 34.24 | 82.68 |
| 2 | Direct | 200 | 153 | 0 | 15.54 | 56.75 | 538.35 |
| 2 | Queue | 200 | 0 | 0 | 7.28 | 184.07 | 815.25 |
| 4 | Direct | 400 | 818 | 0 | 2.60 | 507.87 | 6417.05 |
| 4 | Queue | 400 | 0 | 0 | 9.68 | 327.92 | 927.04 |

### PostgreSQL store

The separate Go module `src/lifecycle-core/pgstore` is a [stable adapter](STABILITY.md#postgresql-store-adapter) of the storage port. Its build does not link the SQLite driver, and the lifecycle module does not import it. It uses the pure Go driver `github.com/jackc/pgx/v5` and needs no CGO.

The caller makes a `pgxpool.Pool` and owns it. The adapter never reads a connection string or a password. Call `pgstore.Migrate` one time for each database, then call `pgstore.Open(ctx, pool, name)` for each store. One database holds many stores. A read or a write of one store never sees another store. Give the database account only the privileges on the `entelos` schema that the adapter needs.

Tested versions: CI tests only PostgreSQL 18, with the image `postgres:18.7` pinned by digest. Other PostgreSQL versions are not tested.

A write keeps the changed state rows, the new objects and the request key in one transaction. Its `apply` callback gets an empty `requests` map. Leave that map unread and unchanged. `Read` still gives the full map, and a retry still gives the original result and cursor. Use `HeadCursor(ctx)` if you only need the current cursor. It reads the root without loading state or building a view.

`Transact` locks the store row with `FOR UPDATE NOWAIT` and checks the request key again under the lock. Thus two writers with the same request key make one record. A writer that loses the compare-and-swap gets `stale_revision`. To retry, capture the current root, re-evaluate the write and use backoff with jitter. The row lock stays held while the Host waits for the publisher (`DefaultPublishTimeout`). The transaction sets `idle_in_transaction_session_timeout` to 60 seconds.

An embedded Host can call `AcquireWriterTurn(ctx, maxWait)` before a write. It waits for that store's advisory lock, then reads the current cursor. For the measured volume range with more than one writer on a store, the operator must have every writer use `AcquireWriterTurn`. Defer the returned release function around the write. Repeated calls to release are safe. The deadline covers getting a connection, waiting for the turn and reading the cursor. If the deadline expires, the call gives `writer_turn_timeout`. Once acquired, the turn ends on release, connection loss or after 60 seconds of database inactivity. The turn is optional for correctness. Every write goes through the same compare-and-swap.

Each waiting writer and each holder occupies one connection. `Transact` needs a second connection while the turn is held. Use at least two connections for one caller, and leave at least one connection free beyond the maximum number of simultaneous turn calls. A pool filled by holders and waiters can deadlock because the holder needs a connection to finish. With a pooler in transaction mode, budget backend connections the same way and use a driver query mode the pooler supports. The pooler must keep each transaction on one backend until it ends. The database tests cover writer ordering, lock and pool wait timeouts, release after backend termination, store isolation, repeated release and compare-and-swap with a writer outside the queue. They use direct database connections. Pooler operation and the 60-second idle expiry are untested.

A store cursor is `pg:<store uid>:<revision>`. A new store gets a new random uid. There is no import from another adapter. To change adapters, start a new store with a new history. Stop new work on the old store and keep it for replay. The `replay` operation writes a receipt, so it needs write access to the old store.

`SchemaVersion` identifies the database schema that the adapter uses. A 1.x release can only add tables, nullable columns or indexes. It never rewrites an object body, a cursor, a state row or a request result. `Migrate` takes an advisory lock so concurrent calls are safe. An adapter that finds a later schema version gives `invalid_store` and changes nothing. See the [schema migration rules](STABILITY.md#postgresql-store-adapter).

Schema version 2 adds a scope index. The table `record_scopes` has one row for each distinct record scope of a store, with the revision that first has it. Records without a string scope share one row for null. Each revision has the number of scopes at its cursor. The rows and the count come from the staged object bytes. The adapter classifies these bytes before it takes the root lock, and it commits the rows and the count with the objects and the revision. A write that adds no scope adds no row, so the cost of a write does not grow with the number of scopes. The index uses space proportional to the number of distinct scopes.

Existing stores keep their history and use the full scope scan. If a record body cannot be classified, that revision and each later one have no count and use the full scan. A read also uses the full scan if the number of rows differs from the count, if a row does not agree with its identity, or if the encoded scopes are larger than 16 MiB. The full scan keeps its original limits. The scope check reads only the distinct scopes of that cursor, while `inspect` still returns the full state and its state materialization grows with the history. Indexed `inspect` does not verify the bytes of each stored object, and it cannot find a wrong index that agrees with its own count and identities. Run `entelos-pgcheck` for the restore integrity check, which derives the index from the objects.

A database error gives `store_error` with only the SQLSTATE code, so no row value, host or user name goes to a caller.

#### Back up and restore a PostgreSQL store

Backups are an operator responsibility. Use a dump of the `entelos` schema or a base backup with a WAL archive. For a schema dump, use client tools of the server's major version. From the source checkout, install the check command into your Go binary directory and put it on `PATH`.

```sh
go -C src/lifecycle-core/pgstore install ./cmd/entelos-pgcheck
```

Set the PostgreSQL connection environment, including `PGHOST`, `PGPORT`, `PGUSER` and `PGPASSFILE` if needed. Replace the database and store names below. Restore into a new empty database and check every store.

The commands below apply to a backup with schema version 2. If the backup has schema version 1, restore it with the same tools, but do not run the new `entelos-pgcheck` first. Use the procedure in [Restore a version 1 backup](#restore-a-version-1-backup).

```sh
pg_dump --dbname=entelos_live --schema=entelos --format=custom --file=entelos.dump &&
createdb --maintenance-db=postgres --template=template0 entelos_restored &&
pg_restore --dbname=entelos_restored --exit-on-error --single-transaction entelos.dump &&
PGDATABASE=entelos_restored entelos-pgcheck store_one store_two
```

Serve only if `pg_dump`, `pg_restore` and `entelos-pgcheck` each exit 0. `pg_dump` reads one consistent snapshot. With `--exit-on-error --single-transaction`, `pg_restore` applies the entire restore or rolls it back. The check finds changed object bodies and compares the revision count and last revision with the head.

`Check` also finds absent object rows referenced by Host state indexes, including indexes of earlier revisions. It checks exact content references in these positions.

| State field | Required object references |
|---|---|
| `heads`, `sources`, `plans`, `events`, `receipts` | Values or array elements |
| `reviews` | Snapshot keys and the elements of `reports` and `decisions` |
| `workers` | `event_ref` and `snapshot_ref` |
| `tasks` | Observation keys, `observation_ref` and `correction_snapshot` when present |
| `outbox` | Event keys and `event_ref` |
| `executors`, `decision_stream` | Receipt log elements and elements of `decision_stream.decisions` |
| `case_candidates`, `signatures`, `activations`, `suspensions` | Reference keys and nonempty reference values |

The object must exist at the revision at which the state row first names it. PostgreSQL checks the historical state rows against the object table in the database and returns at most one missing reference to the client. The state row layout makes this a PostgreSQL restore check. The storage port permits arbitrary application state and defines no restore operation, so the rule belongs to this adapter's check of the Host indexes.

Payload digests, task fence tokens, worker build and bundle identities, cursors and arbitrary request results or application data need not have object rows. The check does not trace references inside object bodies or detect the loss of an object that is absent from those state indexes. Exit 0 from `entelos-pgcheck` alone cannot prove that a restore includes every original object. A later read can still give `artifact_unavailable`.

The command calls `pgstore.Check` and prints one line per store in argument order. It prints `store N ok` or `store N failed: CODE`, where `N` is the argument number. The command prints only the fault code on failure. Pool configuration errors and errors without a lifecycle fault give `store_error`. It exits 0 if all checks pass, 1 if any check fails, and 2 for invalid arguments.

`Check` runs read-only and takes no writer lock. It also checks row revision bounds and rebuilds state at the head. A missing store, a missing indexed object, an object hash mismatch, an inconsistent head or an invalid revision bound gives `invalid_store`. For a store with a scope index, `Check` also derives each scope and each count from the stored objects in revision order. A missing, changed or extra scope row or count gives `invalid_store`, even if an indexed read used the full scan. This comparison keeps the identity of each distinct scope and one object body at a time.

The restore test uses `pg_dump` and `pg_restore` on `PATH`. These tools read TLS options from the PostgreSQL environment because they do not parse `ENTELOS_PG_DSN`. Set `ENTELOS_PG_TOOLS_CONTAINER` to the server container to use its tools through `docker exec`. The test login needs permission to create two temporary databases.

##### Restore a version 1 backup

The v1.2.0 adapter uses schema version 1. The adapter in this source uses schema version 2. `Open` and `Check` do not migrate a database. On a version 1 database, they give `invalid_store` until `Migrate` runs. `entelos-pgcheck` prints only the fault code, so this result looks the same as the result for a damaged store.

After the restore, read the schema version of the restored copy:

```sh
psql --dbname=entelos_restored --no-align --tuples-only --command='SELECT version FROM entelos.schema_version'
```

If the version is 1, select the procedure for your purpose:

- To check the restored copy without a schema change, use an `entelos-pgcheck` that you built from the v1.2.0 source. Use this copy only with the v1.2.0 adapter.
- To use the restored copy with this adapter, call `pgstore.Migrate` on that copy from a Go program. Then run the new `entelos-pgcheck` for each store. The v1.2.0 command refuses the copy after the migration.

`Migrate` changes the schema and is not an integrity check. The new `entelos-pgcheck` does not run `Migrate`. To check the version 1 data before the schema change, run the v1.2.0 command first, then migrate the copy and run the new command. The migrated stores keep their history and continue to use the full scope scan.

Caution: Do not call `Migrate` on the live database to test a backup. There is no downgrade.

#### PostgreSQL volume run

The [PostgreSQL volume](../.github/workflows/pg-volume.yml) workflow runs `TestPostgresStoreVolume` on a manual dispatch only. It runs on the GitHub-hosted runner `ubuntu-24.04` with the same pinned `postgres:18.7` service container and its default settings. One job uses 1 writer and one job uses 4 writers, each with its own database. The points are 1,000, 5,000 and 10,000 records, then each 10,000 to 100,000 records. A phase stops when a write p95 or a first-request retry is more than 1 second. Each job records the runner, the server version and the server settings (`fsync`, `synchronous_commit`, `shared_buffers`, `max_connections`, `work_mem`) with the table, and uploads them as an artifact.

[Run 47717247926](https://github.com/mohanraj00/entelos/actions/runs/47717247926) used source commit `f2fd69c` and four writers on `ubuntu-24.04` with `postgres:18.7`. Writers took no turn and called `Read(nil)` for the cursor before each attempt. The phase stopped at 30,000 records when write p95 exceeded 1,000 ms. The write latency and stale retry columns cover the writes since the previous point.

| Records | Write p50 (ms) | Write p95 (ms) | Write max (ms) | Stale retries | Most retries of one write | First retry (ms) | `inspect` head (ms) | `inspect` early (ms) | `decision_events` (ms) | Row bytes (MB) |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 1,000 | 9.6 | 21.9 | 10,875 | 441 | 142 | 0.66 | 56.3 | 4.2 | 5.2 | 4.0 |
| 5,000 | 59.7 | 150.3 | 67,120 | 6,041 | 501 | 0.56 | 267.6 | 2.2 | 22.9 | 19.9 |
| 10,000 | 181.5 | 420.9 | 103,849 | 12,399 | 365 | 0.60 | 549.5 | 2.3 | 44.1 | 39.8 |
| 20,000 | 434.7 | 862.2 | 528,266 | 29,111 | 867 | 0.55 | 1,065.1 | 2.6 | 97.3 | 79.8 |
| 30,000 | 786.8 | 1401.1 | 561,262 | 29,953 | 707 | 0.62 | 1,562.7 | 6.0 | 291.4 | 119.8 |

The same run also used one writer on `f2fd69c` on an `ubuntu-24.04` runner with an Azure kernel. Each measured point met both targets. The job hit its 5 h 45 min test time limit after the 50,000-record point and did not reach 100,000 records, so it did not pass.

| Records | Write p50 (ms) | Write p95 (ms) | Write max (ms) | Stale retries | Most retries of one write | First retry (ms) | `inspect` head (ms) | `inspect` early (ms) | `decision_events` (ms) | Row bytes (MB) |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 1,000 | 8.7 | 13.6 | 49.7 | 0 | 0 | 0.90 | 79.7 | 2.4 | 5.7 | 4.0 |
| 5,000 | 37.0 | 63.5 | 98.7 | 0 | 0 | 0.58 | 260.2 | 2.0 | 27.4 | 19.9 |
| 10,000 | 101.3 | 145.2 | 180.7 | 0 | 0 | 0.60 | 512.5 | 3.7 | 46.9 | 39.8 |
| 20,000 | 214.9 | 304.0 | 355.1 | 0 | 0 | 0.62 | 992.5 | 2.1 | 166.7 | 79.8 |
| 30,000 | 387.4 | 496.7 | 578.5 | 0 | 0 | 0.60 | 1,675.9 | 2.4 | 139.5 | 119.8 |
| 40,000 | 560.8 | 701.1 | 816.5 | 0 | 0 | 0.66 | 2,239.8 | 3.3 | 268.3 | 159.8 |
| 50,000 | 738.4 | 884.4 | 987.0 | 0 | 0 | 0.68 | 2,612.5 | 6.1 | 561.0 | 199.7 |

The new method drops the deep copy and comparison of old request records on each write. It uses the writer turn to avoid a full `Read(nil)` for each cursor. The turn is meant to reduce contention. Write time includes waiting for the turn, all attempts and backoff. Each point keeps `inspect` of the head and adds a full `Read(nil)` through the same warm handle.

Source commit `2f64fae` met both targets at every point through 100,000 records with 1 writer and with 4 writers that each used the writer turn. Write p95 and first-request retry were each at most 1 second. [Run 47746892042](https://github.com/mohanraj00/entelos/actions/runs/47746892042).

The jobs used Go 1.27.2 and the pinned PostgreSQL 18.7 service container. Server settings were `fsync=on`, `synchronous_commit=on`, `shared_buffers=128MB`, `max_connections=100` and `work_mem=4MB`. Each writer count ran once in its own job and database. Both jobs used GitHub-hosted `ubuntu-24.04` x86_64 runners with 4 CPUs and about 16 GB of RAM. The 1-writer job used Azure kernel `7.0.0-1020-azure`. The 4-writer job used AWS kernel `7.0.0-1018-aws`.

| Writers | Records | Write p50 (ms) | Write p95 (ms) | Write max (ms) | Stale retries | First retry (ms) | `inspect` head (ms) | `Read(nil)` head (ms) | `inspect` early (ms) | `decision_events` (ms) | Row bytes (MB) |
|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | 1,000 | 3.5 | 16.5 | 179.9 | 0 | 1.04 | 52.4 | 3.9 | 1.9 | 7.1 | 4.0 |
| 1 | 5,000 | 3.7 | 11.0 | 338.5 | 0 | 0.45 | 228.4 | 26.6 | 1.6 | 34.3 | 19.9 |
| 1 | 10,000 | 4.4 | 11.0 | 332.9 | 0 | 0.42 | 426.5 | 38.3 | 1.6 | 54.4 | 39.8 |
| 1 | 20,000 | 5.1 | 17.8 | 244.0 | 0 | 1.89 | 878.5 | 79.3 | 1.4 | 103.3 | 79.8 |
| 1 | 30,000 | 6.5 | 27.0 | 541.3 | 0 | 2.86 | 1,369.7 | 122.6 | 1.4 | 152.2 | 119.8 |
| 1 | 40,000 | 8.6 | 40.0 | 416.2 | 0 | 0.90 | 1,706.6 | 251.7 | 1.6 | 183.2 | 159.8 |
| 1 | 50,000 | 9.7 | 44.5 | 377.4 | 0 | 0.90 | 2,210.0 | 200.6 | 1.5 | 265.0 | 199.7 |
| 1 | 60,000 | 11.2 | 53.8 | 581.2 | 0 | 0.92 | 2,710.0 | 255.2 | 1.8 | 281.2 | 239.7 |
| 1 | 70,000 | 13.6 | 65.2 | 439.4 | 0 | 0.94 | 3,086.4 | 309.4 | 1.8 | 360.7 | 279.7 |
| 1 | 80,000 | 14.9 | 71.2 | 416.9 | 0 | 0.92 | 3,705.3 | 387.4 | 1.6 | 378.9 | 319.7 |
| 1 | 90,000 | 15.7 | 76.4 | 351.3 | 0 | 2.79 | 4,023.2 | 748.3 | 1.6 | 420.6 | 359.7 |
| 1 | 100,000 | 16.1 | 80.5 | 342.0 | 0 | 2.30 | 4,447.5 | 897.7 | 1.7 | 479.4 | 399.6 |
| 4 | 1,000 | 10.6 | 14.6 | 23.4 | 0 | 1.05 | 40.5 | 2.7 | 1.1 | 4.1 | 4.0 |
| 4 | 5,000 | 13.0 | 29.8 | 55.0 | 0 | 0.81 | 181.9 | 17.7 | 1.2 | 20.5 | 19.9 |
| 4 | 10,000 | 16.7 | 49.4 | 92.3 | 0 | 0.51 | 385.6 | 34.0 | 1.5 | 34.3 | 39.8 |
| 4 | 20,000 | 23.0 | 87.4 | 164.7 | 0 | 0.77 | 743.7 | 69.0 | 1.9 | 67.5 | 79.8 |
| 4 | 30,000 | 26.3 | 128.5 | 206.9 | 0 | 0.76 | 1,068.5 | 251.6 | 1.5 | 127.4 | 119.8 |
| 4 | 40,000 | 38.4 | 196.0 | 295.0 | 0 | 0.82 | 1,369.2 | 425.5 | 1.7 | 171.3 | 159.8 |
| 4 | 50,000 | 41.4 | 243.0 | 395.1 | 0 | 0.79 | 2,074.5 | 199.0 | 1.6 | 224.3 | 199.7 |
| 4 | 60,000 | 47.3 | 304.6 | 438.5 | 0 | 0.37 | 2,434.4 | 230.3 | 1.9 | 233.1 | 239.7 |
| 4 | 70,000 | 65.9 | 400.0 | 646.2 | 0 | 2.78 | 2,329.4 | 633.5 | 4.7 | 742.6 | 279.7 |
| 4 | 80,000 | 69.1 | 447.6 | 694.7 | 0 | 0.89 | 3,469.9 | 307.7 | 1.4 | 350.3 | 319.7 |
| 4 | 90,000 | 70.8 | 487.4 | 764.6 | 0 | 2.15 | 2,989.7 | 899.0 | 4.3 | 895.8 | 359.7 |
| 4 | 100,000 | 78.7 | 567.2 | 930.1 | 0 | 1.01 | 3,507.1 | 1,286.8 | 1.8 | 486.6 | 399.6 |

The writer counts ran on different hosts, so the table gives no same-host comparison. The passing and failed runs give no controlled before-and-after comparison. Write p95 rises overall with record count, and measurement ends at 100,000 records. The 4-writer numbers apply only if every writer uses the turn. No run measured 4 writers without it on this code.

A client that gets the head through a Host read pays for the full view. At 100,000 records with 4 writers, the warm `Read(nil)` took 1.3 seconds. An embedded Host can get the cursor through `HeadCursor` or `AcquireWriterTurn`. In this earlier full-scan run, head `inspect` read every stored object. At 100,000 records it took 4.4 seconds with 1 writer and 3.5 seconds with 4 writers. No indexed comparison or latency target is reported here.

To repeat on another database, set `ENTELOS_PG_VOLUME_DSN` to a connection string of a database for this test only, and set `ENTELOS_PG_VOLUME` to a new directory outside the source tree. Then run `go test -run '^TestPostgresStoreVolume$' -v -timeout 0 .` from `src/lifecycle-core/pgstore`. `ENTELOS_PG_VOLUME_MAX` sets the last point and `ENTELOS_PG_VOLUME_WRITERS` sets the writer count.

Fault injection checks process-level publication and lost replies. It does not establish power-loss durability, consensus across clones or production DB portability. Worker state is a preparation acknowledgement, not live deployment health. Tasks have manual claims/checkpoints/fences, without lease expiry or a scheduler. Activation expiry compares the invocation date with the activation interval. The Host reads no clock, and there is no clock synchronization policy beyond the local clock of the executor that sets the date. A full numeric allowance model, structured wire types, custom capabilities, remote synchronization and automatic learning are outside the maintained example scope.

For a contribution, keep it tied to a concrete workflow and state what is tested. An adapter is not supported merely because it implements a similarly named method. New guarantees require independent expectations and relevant conformance checks.
