# Workflow diagnostics

A Host may have one `Diagnostics` collector, installed with `SetDiagnostics` before the Host starts serving. Principal copies share it. A PostgreSQL caller may use `AcquireWriterTurnObserved` with the same collector. A caller may measure its own bounded request queue with `Begin(DiagnosticQueue)` and `End` when work leaves the queue.

The collector reports process-local timing and counts. It contains no request key, cursor, scope, subject, actor, input, record content, reference, credential or error message. Export only the detached result of `Snapshot`. The application exports it after or outside the authoritative operation. The collector has no export callback in a transaction, and an export error changes no result or receipt.

## Stages

| Stage | Start and end |
|---|---|
| `queue` | Application enqueue and dequeue, rejection or cancellation. The Host has no queue. |
| `writer_turn` | PostgreSQL writer-turn acquisition, including the wait for a connection, ending with the cursor or acquisition failure. |
| `validation` | Entry to `Handle` until request shape, role and write prerequisites are checked. Later checks belong to the operation they protect. |
| `executor` | Each actual runtime execution or qualification runner call. |
| `decision` | Applying a decide, policy_decide or decide_case operation before commit. |
| `activation` | Applying an activate or suspend operation before commit. |
| `publication` | Actual publication callback during the commit step, ending at its return or timeout. |
| `terminal` | Entry to `Handle` until the final returned result or error, including the store commit for a write. |

Stages can overlap. An activation or decision stage can succeed before the write fails or the publisher times out. Only the returned Host result and accepted store state determine success of a write. A durable policy refusal is `refused` for `decision` and `success` for `terminal`. An idempotent retry that returns the earlier result has only validation and terminal stages. It does not run apply or publication again.

## Results and metrics

| Result | Meaning |
|---|---|
| `success` | The stage completed successfully. |
| `refused` | The stage returned a refusal, a policy route or reject, or a qualification that did not pass. |
| `duplicate` | A Host request returned an existing accepted result, with `reused: true`. A key conflict or duplicate-verdict fault is a refusal. |
| `retry` | A stale revision or an update-in-progress fault. The caller decides whether to retry. |
| `timeout` | The observed operation reported a writer-turn, publication or rebase timeout, or a context deadline. |
| `failure` | A known store, configuration, artifact, executor or other non-workflow error. |
| `aborted` | A canceled context or an unclassified panic. The diagnostic does not intercept the existing panic propagation. |

An executor result with status `ok` or `passed`, or a successful description with a build and bundle identity, counts as success. The input, output and failed-check statuses named by the implementation count as refusal. Unexpected statuses count as failure. A non-fault error with no direct closed classification counts as failure; the collector does not invoke error methods to derive labels. Thus a context error that another error wraps also counts as failure. `AcquireWriterTurnObserved` reads the context of its caller, so a canceled wait for a writer turn counts as `aborted`.

For each stage `Snapshot` returns `started`, `pending`, `dropped`, `oldest_pending_ns`, and a fixed result list with `count`, `total_ns`, and `max_ns`. Durations use elapsed monotonic time where the Go clock supports it. Total duration saturates at the representable duration limit. The collector tracks at most 1024 outstanding spans across the stages. A start beyond capacity increments `dropped`, has no pending or terminal entry, and never delays the authoritative operation to retain a diagnostic. Pending age is the oldest tracked span's age. When `dropped` is nonzero, the metrics are incomplete. Unknown stage names are ignored and unknown result names count as failure. A duplicate or stale span completion does not change the counters.

A process restart creates a new collector. The old process's outstanding counts do not establish whether its writes committed. Recover from the authoritative store and request keys. Restore verification checks the expected head and receipt sequence, and the PostgreSQL store checker verifies object integrity under its documented limits.

## Comparison workload

The paired diagnostic volume fixture runs a fixed number of synthetic library-record invocations through four writers and the PostgreSQL writer-turn API. The workload has one expected successful result per input, one receipt per request key and exactly one increasing log position per accepted invocation. The comparison uses the same fixture, Go build and database configuration for collector-disabled and collector-enabled runs. It retains every attempt, its duration, writer wait and error code, plus every terminal request result. The summary gives sample counts, p50, p95 and p99 of end-to-end write latency and writer wait, retries and failure counts. The comparison target is at most 5 percent increase in write p95 for this workload. A miss is recorded; it does not change any refusal or acceptance criterion.
