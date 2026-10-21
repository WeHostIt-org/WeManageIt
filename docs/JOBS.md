# Jobs & Executions

Container creation/replacement, Compose validate/deploy/start/stop/down and public image pulls run through a persistent PostgreSQL queue. Their APIs return **202 Accepted** with a job and `Location: /api/jobs/{id}`. The browser can close immediately. The Go worker owns execution, independent of the submitting HTTP request.

## State and recovery

- `pending`: persisted and waiting for capacity; survives a restart. Cancelling transitions directly to `cancelled` without calling the engine. `GET /api/jobs/{id}` gives a pending execution `waiting: {code, reason, link?, linkLabel?}` saying why it has not started: `scheduled` (debounced), `parent` (its parent is not running), `worker` (an Action for a tag Core does not run, with no worker group for it or none connected), `paused`, `slots` (naming the executions, and stopped handlers, that take them), `dispatcher` (this Core does not lead, and why) or `next`.
- `running`: claimed by the dispatcher. Output is saved approximately every second. Cancellation sets `cancelRequested`; the resource remains locked until the handler exits and the terminal state is committed. A handler that has not returned two minutes after its timeout or cancellation is recorded as `failed`, saying so. It keeps its execution slot for up to 15 more minutes, so handlers that do not stop cannot pile up, then stops counting, so they cannot stop the queue either; readiness and the Executions page name it until it returns. Its resources stay locked until it does return.
- `succeeded`: the handler completed without an error or cancellation request.
- `failed`: the operation, timeout, permission recheck, or handler failed. `interrupted=true` marks worker shutdown/startup recovery.
- `cancelled`: cancelled while pending, or a running cancellation request was observed when finalizing. Container replacement attempts bounded recovery; shared data changes cannot be undone. Other engine changes are not rolled back.

On startup, previously running jobs are marked failed/interrupted, keeping saved output and adding a review warning. They are **never automatically retried**. Pending standalone jobs and procedures remain queued; pending children of interrupted procedures are cancelled. A graceful shutdown cancels local handlers, waits for them to exit, and persists their final status. An abrupt process loss is handled on the next startup. Missing/corrupt encryption keys fail closed.

## Execution controls

Administrators manage these in **Executions → Execution settings**:

- Concurrent workers: 1–32, default 2. Procedure runs, Flow runs and plugin installs have their own slots (up to four of each), so they never wait behind other work. A plugin install that cannot start within 10 minutes (for example while executions are paused) fails, saying why.
- Timeout: 1–1440 minutes, default 30; captured when each job starts.
- Pause: prevents new claims while letting running work finish. Already claimed work may start during the brief settings-poll interval.
- Worker tags Core runs: Core claims untagged work, and work with these tags; other tagged work waits for a [worker group](WORKERS.md) with its tag.
- Keep run history: finished runs older than this many days are deleted daily (0, the default, keeps them all). Rows that refer to a deleted run lose the reference.

Waiting work is claimed by **priority** (−100 to 100, set on Actions and Flow steps), then in order. A **debounced** Action's run waits its debounce time, and a newer run of the same Action replaces a waiting one. See [Workers](WORKERS.md#queue-controls).

Queue settings persist in PostgreSQL. Output retains its most recent 64 KiB and shows a truncation notice. The UI polls the open execution every 1.5 seconds and history every 2 seconds.

## Run history

History uses stable sequence-based pagination, 50 entries at a time, and filters by state, kind, resource (such as `action:<id>`), worker tag, person, resolution and a time range (`from` and `to`, RFC 3339). `q` searches the text of runs' output: Core decrypts and searches the newest 2000 matching runs and says how many it searched.

Each execution shows its duration and **peak memory** (the process's maximum resident set on Core and on workers, for Actions in Deno and native runtimes; container runtimes report none). **Execution details** (`/api/jobs/{id}/details`) show an Action run's inputs, with secret inputs as `[secret]`, and its structured result.

Scripts report **progress** by printing `WMI_PROGRESS {"percent": 40, "message": "Uploading"}` (any JSON object with optional `percent`, `message` and `data`). The latest report shows on the execution and in history.

Failed or cancelled runs can be **marked resolved**, with a note. Resolution records who resolved it and when, leaves the run's outcome as it was, and can be undone. Filter by resolution to find failures nobody has handled.

### Retention

Finished runs and their output are kept for two separate periods, under **Execution settings**:

- **Keep successful runs**: informational runs, which succeeded without interruption.
- **Keep failed, cancelled and interrupted runs**: runs with warnings or errors, often worth keeping longer for investigation.

Either can be **0, which keeps those runs forever**. Core prunes runs past their period every hour, and **Prune now** applies the periods at once and says how many runs it removed. A run is kept while any of its child executions is still running; records that point at a pruned run are detached from it or removed with it. Settings saved before the two periods were separate use their one period for both until the second is set. Pruning is recorded in Activity.

A run can be **shared by public link** for 1 hour to 30 days: anyone with the link sees its state, output and result, read as whoever shared it, until it expires or is revoked. Workspaces can forbid public links ([Delivery](DELIVERY.md#protection-and-rules)).

## Inputs, locks, and authorization

Inputs are immutable encrypted snapshots, including container configuration, Compose YAML, target connection details, and TLS credentials. Subsequent edits or deletion of the originating definition/environment do not change accepted work. Cancel a queued job before forgetting its source if you do not want it to run. Credential revocation may make a previously accepted job fail, as expected.

A partial unique index permits only one pending/running job per resource key. Compose keys use the configured endpoint and project name. Image keys use endpoint and exact image reference. This protects against simultaneous submissions and process restarts. Endpoint aliases and different image references are distinct keys; container deployment jobs instead lock the whole endpoint against other container deployments and direct lifecycle/removal actions. External clients, Compose operations and endpoint aliases are outside this container lock. It is not a global Docker transaction lock.

All execution APIs and settings require administrator access. Workers also recheck the submitting account's current administrator role before calling the handler. Histories and output are administrator-only because engine/Compose output may contain sensitive values. Payloads are never returned by the API; payloads and stored output use the existing AES-GCM vault. Retain the application master key when backing up the database.

Enqueue, start, cancellation request, completion, recovery, and job-setting changes have transactional audit records. If terminal-state persistence fails, a watchdog in the dispatcher records it within ten seconds, with the state it ended in; it also finishes, as interrupted, any running Core execution that nothing in this process runs, so none holds a slot until a restart. A lost response can leave submission outcome unknown: inspect history before submitting again.

## Process and deployment boundary

The dispatcher holds a PostgreSQL session advisory lock on a connection of its own (named `wemanageit:wmi.jobs.worker` in `pg_stat_activity`). If that connection fails it stops its executions and starts over, retrying with backoff; errors reading settings or claiming are retried at the next poll. A second dispatcher waits in standby without touching the first one's running jobs, and takes over when the lock frees; `GET /api/jobs/health` and `/readyz` name the session that holds it. Run one application replica. This guard does not provide distributed fencing, high availability, engine-side exactly-once semantics, or an automatic retry system.

Compose runs without shell interpolation, with private temporary files and a restricted environment. Cancellation targets the process group on Unix and the process tree on Windows; remote engine operations may continue after the local client exits. Image pulls stream bounded JSON events under the worker context. Always inspect the managed resource after cancellation, interruption, or timeout before retrying.

History is pruned only with *Keep run history* set. Procedures, Flows and outbound agents are implemented; Procedures and Flows each run up to four coordinating executions outside the worker limit, and their steps are child executions; see [Procedures](PROCEDURES.md) and [Agent setup](AGENT-SETUP.md).

## Verification

Real PostgreSQL tests cover competing submissions, restart recovery, permission revocation, worker limits, pause/resume, single-dispatcher ownership, pending/running cancellation, deadlines/shutdown, encrypted progress, transactional audit, pagination, and browser-request independence. A subprocess fixture exercises Compose arguments, temporary-file cleanup, and cancellation. An HTTPS Docker fixture exercises incremental pull output and cancellation. Browser tests cover queue controls, reload persistence, cancellation, and access restrictions.

Actual Docker deployment/image builds and live Compose changes still need a running Docker engine. These tests do not claim live-engine verification.

Container replacement and manual crash-recovery boundaries are documented in [CONTAINERS.md](CONTAINERS.md).

Git sync/deploy jobs use repository-ID locks for sync-only repositories or the shared Compose endpoint/project lock for deployment targets. Git settings are version-checked before and after fetching. Provider webhook deduplication commits atomically with queue insertion. See [GIT.md](GIT.md).

## Resource leases

A running handler can hold additional resource keys with `Jobs.Lease`, for example each Compose project a resource sync deploys. A lease is refused while another job is pending or running for that key or holds a lease on it; while it is held, submissions for that key return 409. Lease grants and job submission take the same per-resource PostgreSQL advisory transaction lock, so they cannot interleave. Leases end with `Release` or when the job reaches a terminal state, and startup recovery clears leases left by an earlier process. Leases are stored in `job_leases` (jobs migration version 2).
