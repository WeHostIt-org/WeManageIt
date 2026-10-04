# Jobs & Executions

Container creation/replacement, Compose validate/deploy/start/stop/down and public image pulls run through a persistent PostgreSQL queue. Their APIs return **202 Accepted** with a job and `Location: /api/jobs/{id}`. The browser can close immediately. The Go worker owns execution, independent of the submitting HTTP request.

## State and recovery

- `pending`: persisted and waiting for capacity; survives a restart. Cancelling transitions directly to `cancelled` without calling the engine.
- `running`: claimed by the dispatcher. Output is saved approximately every second. Cancellation sets `cancelRequested`; the resource remains locked until the handler exits and the terminal state is committed.
- `succeeded`: the handler completed without an error or cancellation request.
- `failed`: the operation, timeout, permission recheck, or handler failed. `interrupted=true` marks worker shutdown/startup recovery.
- `cancelled`: cancelled while pending, or a running cancellation request was observed when finalizing. Container replacement attempts bounded recovery; shared data changes cannot be undone. Other engine changes are not rolled back.

On startup, previously running jobs are marked failed/interrupted, keeping saved output and adding a review warning. They are **never automatically retried**. Pending standalone jobs and procedures remain queued; pending children of interrupted procedures are cancelled. A graceful shutdown cancels local handlers, waits for them to exit, and persists their final status. An abrupt process loss is handled on the next startup. Missing/corrupt encryption keys fail closed.

## Execution controls

Administrators manage these in **Executions → Execution settings**:

- Concurrent workers: 1–4, default 2.
- Timeout: 1–120 minutes, default 30; captured when each job starts.
- Pause: prevents new claims while letting running work finish. Already claimed work may start during the brief settings-poll interval.

Queue settings persist in PostgreSQL. Output retains its most recent 64 KiB and shows a truncation notice. History uses stable sequence-based pagination, 50 entries at a time, with state filtering. The UI polls the open execution every 1.5 seconds and history every 2 seconds; progress is text/status, not a fabricated percentage.

## Inputs, locks, and authorization

Inputs are immutable encrypted snapshots, including container configuration, Compose YAML, target connection details, and TLS credentials. Subsequent edits or deletion of the originating definition/environment do not change accepted work. Cancel a queued job before forgetting its source if you do not want it to run. Credential revocation may make a previously accepted job fail, as expected.

A partial unique index permits only one pending/running job per resource key. Compose keys use the configured endpoint and project name. Image keys use endpoint and exact image reference. This protects against simultaneous submissions and process restarts. Endpoint aliases and different image references are distinct keys; container deployment jobs instead lock the whole endpoint against other container deployments and direct lifecycle/removal actions. External clients, Compose operations and endpoint aliases are outside this container lock. It is not a global Docker transaction lock.

All execution APIs and settings require administrator access. Workers also recheck the submitting account's current administrator role before calling the handler. Histories and output are administrator-only because engine/Compose output may contain sensitive values. Payloads are never returned by the API; payloads and stored output use the existing AES-GCM vault. Retain the application master key when backing up the database.

Enqueue, start, cancellation request, completion, recovery, and job-setting changes have transactional audit records. If terminal-state persistence fails, the record stays running and retains its resource lock; after the worker/server restarts it is recovered as interrupted. A lost response can leave submission outcome unknown: inspect history before submitting again.

## Process and deployment boundary

The worker holds a PostgreSQL session advisory lock for its lifetime and stops dispatching if that connection fails. A second dispatcher is rejected without touching the first one's running jobs. Run one application replica. This guard does not provide distributed fencing, high availability, engine-side exactly-once semantics, or an automatic retry system.

Compose runs without shell interpolation, with private temporary files and a restricted environment. Cancellation targets the process group on Unix and the process tree on Windows; remote engine operations may continue after the local client exits. Image pulls stream bounded JSON events under the worker context. Always inspect the managed resource after cancellation, interruption, or timeout before retrying.

History has no automatic pruning yet. Scheduling, action scripts and build orchestration remain separate future modules. Procedures and outbound agents are implemented; see [Procedures](PROCEDURES.md) and [Agent setup](AGENT-SETUP.md).

## Verification

Real PostgreSQL tests cover competing submissions, restart recovery, permission revocation, worker limits, pause/resume, single-dispatcher ownership, pending/running cancellation, deadlines/shutdown, encrypted progress, transactional audit, pagination, and browser-request independence. A subprocess fixture exercises Compose arguments, temporary-file cleanup, and cancellation. An HTTPS Docker fixture exercises incremental pull output and cancellation. Browser tests cover queue controls, reload persistence, cancellation, and access restrictions.

Actual Docker deployment/image builds and live Compose changes still need a running Docker engine. These tests do not claim live-engine verification.

Container replacement and manual crash-recovery boundaries are documented in [CONTAINERS.md](CONTAINERS.md).

Git sync/deploy jobs use repository-ID locks for sync-only repositories or the shared Compose endpoint/project lock for deployment targets. Git settings are version-checked before and after fetching. Provider webhook deduplication commits atomically with queue insertion. See [GIT.md](GIT.md).

## Procedure coordinators and child jobs

Procedure runs use up to four coordinator slots separate from the configured operation-worker limit. Children share the ordinary worker pool and resource locks, so a one-worker setting cannot deadlock a procedure. Stages are inserted atomically; failure stops later stages. Parent cancellation cancels pending children and requests running-child cancellation. Each child retains its resource lock until its handler exits. Parent and zero-based stage IDs are included in child job responses. See [PROCEDURES.md](PROCEDURES.md) for snapshots, restart recovery and webhook semantics.

## Advanced Compose snapshots

Stack submissions snapshot uploaded files, explicit `.env` contents, resolved shared-value bindings, CLI options and any service selection. Host-file stacks snapshot the paths but read their contents at execution time. Whole-stack and service-only actions share the endpoint/project lock. See [STACKS.md](STACKS.md).
