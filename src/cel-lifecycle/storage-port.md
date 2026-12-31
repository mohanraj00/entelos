# Storage port and DB-adapter obligations

This record defines follow-on obligations. [storage-port-spec.md](storage-port-spec.md) specifies the port operations, error codes and invariants. The JSON vectors in [conformance/storage/](conformance/storage/) test that specification. The local Git adapter ([gitstore.go](../lifecycle-core/gitstore.go)) and an in-memory adapter ([memstore.go](../lifecycle-core/memstore.go)) pass the vectors. The experimental SQLite adapter ([sqlite_store.go](../lifecycle-core/sqlite_store.go)) runs the same vectors and Host lifecycle scenario as Git. The standalone verifier runs those SQLite checks with `entelos_sqlite`. [SUPPORT.md](../../docs/SUPPORT.md#experimental-sqlite-store) gives its local operating limits.

The Host uses store `read(cursor)`, `transact(expected,key,payload,apply)` and accepted `history(cursor)`. A read view exposes its captured cursor/state and immutable `put`, `get`, `put_raw` and `get_raw` operations. Mutations run through validated Host commands; a candidate must not receive the raw trusted store callback. Git-specific plumbing stays in `gitstore.go`.

High-volume services are outside the scope of the Git and SQLite adapters. The PostgreSQL adapter `pgstore` is for a longer history and more than one writer. [SUPPORT.md](../../docs/SUPPORT.md#postgresql-store) gives its measured range and its limits. The SQLite range of up to 20,000 receipts comes from one run under host load.

| Obligation | Local reference | Required DB behavior / conformance |
|---|---|---|
| Immutable content | Media/NUL/body content refs, verified Git blobs | Durable exact-byte blob identity, integrity checks and immutable rows/objects; no latest alias during reads |
| Atomic accepted state | One tree and root CAS | One transaction or equivalent atomic revision publication for heads/events/requests/tasks/outbox; reject stale writers |
| Historical/batch read | Capture accepted first-parent root, use its tree | Stable versioned view at an explicit cursor; ordinary current-row reads are insufficient |
| Idempotent success | Key/payload/result in root; origin cursor found in history | Unique key namespace with actor/scope/policy-bound payload and original result/cursor; check existing success before stale revision |
| Qualification/admission | Snapshot/source/plan/build/runner bindings verified before CAS | Recheck those bindings and source/test supersession against the committed revision; a precomputed passed flag is insufficient |
| Applicability | Exact scope, half-open dates, explicit interval masks | Same overlap/partial-mask/suspension and fail-closed ambiguity semantics; no implicit SQL iteration priority |
| Runtime observation | Loaded event/snapshot/build stored separately | Preserve desired versus observed loaded state, including unavailable revision behavior |
| Receipt retention | Immutable inputs/closure/outcome and append-only receipt refs | Transactional append/uniqueness with retained dependencies and access policy; report actual, not desired, identities |
| Correction/replay | Old inputs/build/snapshot preserved; restatement links prior receipt | Byte-identical replay inputs, a recorded `matches_original` response comparison, or an explicit unavailable result; later-cursor restatement must remain a separate record |
| Task recovery | Checkpoint CAS, owner and fencing token; manual takeover | Transactional claim/checkpoint/complete with fencing; document lease/clock policy if added |
| Outbox and recovery | Commit entry with activation; ack after observed load | Commit activation and outbox atomically, retry delivery idempotently, preserve original success after reply loss |
| Failed publication | No accepted event/outbox; orphan blobs may remain | No partial committed business state; explicitly handle unreferenced blob cleanup and transaction rollback |
| Trust/durability | Local repo writers and host contexts trusted | Application authentication/authorization, tenant boundaries, backup/retention and DB/object-store durability are separate requirements |

## Adapter interface

A store adapter in another package implements `Store` with these [stable declarations](../../docs/STABILITY.md#postgresql-store-adapter) of `lifecycle`.

- `NewStoreView` gives a view at a cursor, from a state and a map from object name to store handle. The view keeps its own copy of both. `ObjectReader` reads an object body by its handle, and reads the objects of a scope scan in one call.
- The optional experimental `ScopeIndexReader` gives the complete distinct record scopes at the captured cursor. The adapter derives the index from committed object bytes with `RecordScope`, keeps it atomic with the revision, and checks its completeness. A missing or incomplete index uses the ordinary bounded scan. A record without a string scope has a separate null entry. An adapter that supports restore checks the index against the verified object bytes.
- `CheckRequestKey` checks the request key. `RequestDigest` gives the identity of a payload. The adapter keeps the digest and the result for each key, and gives the original result for a retry with the same digest.
- `View.Staged` gives the objects that `apply` staged. The adapter writes them in the same commit as the new root.
- `View.RunCommitSteps` runs the commit steps. The adapter calls it after it owns the root update and before the commit. If it gives an error, the adapter keeps nothing. An adapter that calls it embeds `CommitSteps`. A Host with a publisher refuses a store without that mark.
- `DiffState` gives the changed state rows of a write, and `RebuildState` makes a state from its rows. `StateChanges.Apply` gives a copy of a cached state, changed by the rows of later revisions, so an adapter does not rebuild the full state after a write of another handle. A row is a path and a value. The paths in byte order put each parent before its children. Thus an adapter can store only the changed rows, as the SQLite adapter does.

The test kit `storetest` ([storetest/](../lifecycle-core/storetest/)) has the vector runner, the store-neutral port cases, the Host cases and a volume harness. It uses only the standard library. An adapter runs it in its own tests.

The PostgreSQL adapter [pgstore](../lifecycle-core/pgstore/) uses these declarations. [SUPPORT.md](../../docs/SUPPORT.md#postgresql-store) gives its operating limits and restore procedure.

The Git adapter evaluates deterministic CEL outside a held write lock, then publishes only if the captured root still matches. A DB adapter may prepare work from an immutable snapshot and validate its exact dependencies inside the final transaction. It must not run a slow external process under an unbounded row lock or silently drop the final version check.

A new adapter must first pass the storage vectors. Before portability is claimed, also run the same Host/command conformance for concurrent activation, partial masks, historical reads, source/test supersession, request retries/conflicts, load observations, receipt replay/restatement, task fences and outbox recovery on the DB adapter. Add realistic transaction failure/restart/durability checks for that database. The present fault injections exercise the local publication contract only. A scheduler and production database operations are outside this contract.
