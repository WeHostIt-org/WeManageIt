# Jobs & Executions

Container creation/replacement, Compose validate/deploy/start/stop/restart/down and public image pulls run through a persistent PostgreSQL queue. Their APIs return **202 Accepted** with a job and `Location: /api/jobs/{id}`. The browser can close immediately. The Go worker owns execution, independent of the submitting HTTP request.

## State and recovery

- `pending`: persisted and waiting for capacity; survives a restart. Cancelling transitions directly to `cancelled` without calling the engine. `GET /api/jobs/{id}` gives a pending execution `waiting: {code, reason, link?, linkLabel?}` saying why it has not started: `scheduled` (debounced), `parent` (its parent is not running), `worker` (an Action for a tag Core does not run, with no worker group for it or none connected), `paused`, `slots` (naming the executions, and stopped handlers, that take them), `dispatcher` (this Core does not lead, and why) or `next`.
- `running`: claimed by the dispatcher. Output is saved approximately every second. Cancellation sets `cancelRequested`; the resource remains locked until the handler exits and the terminal state is committed. A handler that has not returned two minutes after its timeout or cancellation is recorded as `failed`, saying so. It keeps its execution slot for up to 15 more minutes, so handlers that do not stop cannot pile up, then stops counting, so they cannot stop the queue either; readiness and the Executions page name it until it returns. Its resources stay locked until it does return.
- `succeeded`: the handler completed without an error or cancellation request.
- `failed`: the operation, timeout, permission recheck, or handler failed. `interrupted=true` marks worker shutdown/startup recovery.
- `cancelled`: cancelled while pending, or a running cancellation request was observed when finalizing. Container replacement attempts bounded recovery; shared data changes cannot be undone. Other engine changes are not rolled back.

On startup, previously running jobs are marked failed/interrupted, keeping saved output and adding a review warning. They are **never automatically retried**. Pending standalone jobs and procedures remain queued; pending children of interrupted procedures are cancelled. A graceful shutdown cancels local handlers, waits for them to exit, and persists their final status. An abrupt process loss is handled on the next startup. Missing/corrupt encryption keys fail closed.

## Execution controls

Administrators manage these under **Executions → Queue Settings** (a side sheet); **Pause Queue** and **Resume Queue** sit in the page header:

- Concurrent workers: 1–32, default 2. Procedure runs, Flow runs and plugin installs have their own slots, so they never wait behind other work. Procedure runs and plugin installs get up to four each; Flow runs get `flowSlots` (1 to 256; 0 or unset means 32). A plugin install that cannot start within 10 minutes (for example while executions are paused) fails, saying why.
- Timeout: 1–1440 minutes, default 30; captured when each job starts.
- Pause: prevents new claims while letting running work finish. Already claimed work may start during the brief settings-poll interval.
- Worker tags Core runs: Core claims untagged work, and work with these tags; other tagged work waits for a [worker group](WORKERS.md) with its tag.
- Keep successful runs, and keep failed, cancelled and interrupted runs: finished runs older than these many days (0–3650) are deleted (0, the default, keeps them all). See [Retention](#retention).

Waiting work is claimed by **priority** (−100 to 100, set on Actions, Flow steps and Flow nodes), then in order. A **debounced** Action's run waits its debounce time, and a newer run of the same Action replaces a waiting one. See [Workers](WORKERS.md#queue-controls).

Queue settings persist in PostgreSQL. Output retains its most recent 64 KiB and shows a truncation notice. The UI polls the open execution every 1.5 seconds, history every 2 seconds (10 seconds while searching output) and the queue summary every 3 seconds.

## Closing the window

Work goes on when its window is closed. For people who may read executions (administrators), the header then shows an executions button with how many of **their own** executions are waiting or running. Opening it lists those, and under **Just Finished** the ones that ended while the app was open; choosing one opens its window again. An execution that [reports progress](#run-history) shows it there with a bar. **All Executions** opens the Executions page, and **Clear Finished** empties the second list. The button shows only while there is something in it.

When an execution started in this tab, or whose window was opened in it, ends while no window shows it, a notice says **Succeeded**, **Failed**, **Cancelled** or **Interrupted** on whatever page they are, with **View Execution**. It is read out politely and takes no focus. A success goes away after about 20 seconds, but not while it is pointed at or has focus, or while a window is open over the page; the others stay until dismissed. At most three show. Runs their schedules start are in the list but give no notice. After a reload the tab still knows what it followed; it keeps the executions' ids only, never their names, for as long as the tab is open.

Nothing new can be read this way: the button asks `GET /api/jobs?state=pending,running&actor=<you>` and `GET /api/jobs/{id}`, with the same checks as the Executions page, and stops when Core refuses. It follows the [live event stream](LIVE-UPDATES.md) and asks on a timer (every 15 seconds) only while the stream is down.

## The Executions page

**Automation → Executions** shows every background run, live.

- **Header:** the queue's state in words (running, paused, or dispatcher stopped), **Pause Queue** or **Resume Queue**, and **Queue Settings**. A banner explains a problem when there is one: the dispatcher is not running, the queue is paused with work waiting, or a run that did not stop after its timeout still holds a slot.
- **Summary strip:** running runs and shared slot use (busy of total), waiting runs and how long the oldest has waited, failures in the last 24 hours with a link to every unresolved failure, the success rate (succeeded over succeeded and failed; cancellations aside) and the 95th percentile duration over the last 24 hours. A value Core could not read shows "Unknown".
- **Filters:** one search line of tokens, such as `state:failed kind:action.run person:kyle after:24h deploy`. Keys are `state` (one or several, comma-separated; `waiting` means pending), `kind`, `person`, `tag`, `resource`, `resolved` (yes or no), `after` and `before` (a date, a local time, `today`, `yesterday`, or an age such as `30m`, `24h` or `7d`). Words without a key search the runs' output. The line suggests keys and values (kinds, people and tags seen in the last 30 days), and **Enter** applies it. Quick filters (Active, Waiting, Failed, Unresolved, Mine, Today) switch their part of the line on and off; **All filters** edits the same line as a form; **Views** saves named lines in this browser. A date that cannot be read is named rather than ignored.
- **The address keeps the view:** `#Executions?q=<line>&run=<id>`. A filtered list or an open run can be bookmarked or shared, survives a reload, and Back closes a run you opened.
- **Runs:** grouped by day, newest first, 50 at a time with **Load Older Runs**. Each row shows the run and its kind, tag, priority and number; its state in words with progress while it runs; why it waits while it waits; who started it, when, and how long it ran. Active runs can be cancelled from the row. Rows can be selected (or all shown) to cancel or mark resolved together. Keyboard: arrow keys or `j` and `k` move between runs, `x` selects, Escape closes the open run and returns focus to its row.
- **The run:** opens beside the list on wide screens (over it below 1280 pixels): its state, why it waits, progress, and **Cancel Execution** or **Open the Action** (or Flows, Procedures). Tabs hold the **Output** (line numbers, find with match count, wrap, copy and download; it follows new output and pauses while you scroll up, offering **Resume Live**), a Builder Flow run's **Nodes** (the timeline of its nodes, as in the [Executions drawer](FLOWS.md#executions), with **Open in Builder**), **Inputs & result**, a Procedure's **Stages** (each opens in place, with Back), and **Details**: a timeline of queued, started and finished with the wait and run times, facts (peak memory, where it ran, worker tag, priority, resource, ID), resolution and public links.
- Live updates can be paused from the Runs panel. The page is usable down to phone widths, in light, dark and high-contrast themes.

### In other workspaces

Infrastructure, Backup & Recovery and Security & Access can have an **Executions** tab of their own under [Related Activity](WORKSPACE-SWITCHER.md#related-activity), for administrators. It is this page, opened on the runs of that workspace's work: a run belongs to the workspace of the page its kind is about, so `compose.up` is Infrastructure's and `backup.run` and `proxmox.backup` are Backup & Recovery's. **All Workspaces** shows every run, and each then names its workspace. The figures at the top are the whole queue's, since every workspace shares it, and so are **Pause Queue** and **Queue Settings**.

### Grouped by job

**Group by Job** lists each job once instead of each run: the same kind of work on the same target (or with the same name, for work about no target). It is off until you switch it on, and the choice is saved to your account.

- **Current Failures** are jobs whose last finished run failed and nobody marked resolved. A job that is running again after a failure stays here until it succeeds.
- **Past Failures** failed in the time shown, but have since succeeded or been marked resolved.
- **Other Jobs** did not fail.

Each row shows the last run, when the first and the last were queued, and how many failed; opening it lists the runs. The list covers the last 7 days unless `after` says otherwise, 50 jobs a page, and takes the same filters. Words find jobs by name or target here, not the output of their runs. A filter never changes whether a job counts as a current failure. The API is `GET /api/jobs/groups`, and `GET /api/jobs?group=<key>` lists one group's runs.

### Why a run waits

A waiting run says why it has not started (`waiting` on `GET /api/jobs/{id}`, and in `GET /api/jobs/summary` for the first 25 runs in line): a `code`, the `reason` in words, and a `link` to the page that resolves it when there is one. The checks follow the dispatcher's own, in this order:

| Code | Meaning |
| --- | --- |
| `scheduled` | A debounced run, waiting until its time unless a newer run replaces it. |
| `parent` | A stage whose Procedure or Flow is not running; the run offers its parent. |
| `worker` | An Action run with a worker tag Core does not run; it names the worker groups with that tag and how many of their workers are connected, and links to Worker groups. |
| `paused` | The queue is paused; the run offers **Resume Queue**. |
| `slots` | Every slot it could use is taken, and by which runs. |
| `dispatcher` | Core's dispatcher is not dispatching (starting, standby, failing, or silent too long), with what to do. |
| `next` | Nothing holds it back; it is next, or behind earlier and higher-priority runs. |
The summary also returns running and pending counts, the oldest waiting time, shared slot use (including handlers that did not stop and still hold a slot), the last 24 hours' outcomes, success rate and 95th percentile duration, unresolved failures, the dispatcher's status (the same as `GET /api/jobs/health`), and the kinds, people and tags of the last 30 days for filter suggestions.

## Run history

History uses stable sequence-based pagination, 50 entries at a time, and filters by state (one or several, comma-separated), kind, resource (such as `action:<id>`), worker tag, person, resolution and a time range (`from` and `to`, RFC 3339). `q` searches the text of runs' output: Core decrypts and searches the newest 2000 matching runs and says how many it searched.

Each execution shows its duration and **peak memory** (the process's maximum resident set on Core and on workers, for Actions in Deno and native runtimes; container runtimes report none). **Execution details** (`/api/jobs/{id}/details`) show an Action run's inputs, with secret inputs as `[secret]`, and its structured result.

Scripts report **progress** by printing `WMI_PROGRESS {"percent": 40, "message": "Uploading"}` (any JSON object with optional `percent`, `message` and `data`). The latest report shows on the execution and in history.

Failed or cancelled runs can be **marked resolved**, with a note. Resolution records who resolved it and when, leaves the run's outcome as it was, and can be undone. Filter by resolution to find failures nobody has handled.

### Retention

Finished runs and their output are kept for two separate periods, under **Queue Settings → History**:

- **Keep successful runs**: informational runs, which succeeded without interruption.
- **Keep failed, cancelled and interrupted runs**: runs with warnings or errors, often worth keeping longer for investigation.

Either can be **0, which keeps those runs forever**. Core prunes runs past their period every hour, and **Prune Now** applies the periods at once and says how many runs it removed. A run is kept while any of its child executions is still running; records that point at a pruned run are detached from it or removed with it. Settings saved before the two periods were separate use their one period for both until the second is set. Pruning is recorded in Activity.

A run can be **shared by public link** for 1 hour to 30 days: anyone with the link sees its state, output and result, read as whoever shared it, until it expires or is revoked. Workspaces can forbid public links ([Delivery](DELIVERY.md#protection-and-rules)).

## Inputs, locks, and authorization

Inputs are immutable encrypted snapshots, including container configuration, Compose YAML, target connection details, and TLS credentials. Subsequent edits or deletion of the originating definition/environment do not change accepted work. Cancel a queued job before forgetting its source if you do not want it to run. Credential revocation may make a previously accepted job fail, as expected.

A partial unique index permits only one pending/running job per resource key. Compose keys use the configured endpoint and project name. Image keys use endpoint and exact image reference. This protects against simultaneous submissions and process restarts. Endpoint aliases and different image references are distinct keys; container deployment jobs instead lock the whole endpoint against other container deployments and direct lifecycle/removal actions. External clients, Compose operations and endpoint aliases are outside this container lock. It is not a global Docker transaction lock.

All execution APIs and settings require administrator access. Workers also recheck the submitting account's current administrator role before calling the handler. Histories and output are administrator-only because engine/Compose output may contain sensitive values. Payloads are never returned by the API; payloads and stored output use the existing AES-GCM vault. Retain the application master key when backing up the database.

Enqueue, start, cancellation request, completion, recovery, and job-setting changes have transactional audit records. If terminal-state persistence fails, a watchdog in the dispatcher records it within ten seconds, with the state it ended in; it also finishes, as interrupted, any running Core execution that nothing in this process runs, so none holds a slot until a restart. While a Core execution runs, Core saves its output and checks for a cancellation request at each poll; when that fails because the database is slow or briefly unreachable, the execution keeps running and the check is retried, and only after 30 seconds of failures is it stopped, since a cancellation request could no longer be seen. A lost response can leave submission outcome unknown: inspect history before submitting again.

## Process and deployment boundary

The dispatcher holds a PostgreSQL session advisory lock on a connection of its own (named `wemanageit:wmi.jobs.worker` in `pg_stat_activity`). If that connection fails it stops its executions and starts over, retrying with backoff; errors reading settings or claiming are retried at the next poll. A second dispatcher waits in standby without touching the first one's running jobs, and takes over when the lock frees; `GET /api/jobs/health` and `/readyz` name the session that holds it. Run one application replica. This guard does not provide distributed fencing, high availability, engine-side exactly-once semantics, or an automatic retry system.

Compose runs without shell interpolation, with private temporary files and a restricted environment. Cancellation targets the process group on Unix and the process tree on Windows; remote engine operations may continue after the local client exits. Image pulls stream bounded JSON events under the worker context. Always inspect the managed resource after cancellation, interruption, or timeout before retrying.

History is pruned only when a retention period is set. Procedures, Flows and outbound agents are implemented; their coordinating executions run outside the worker limit (up to four for Procedures, and `flowSlots`, 32 by default, for Flows), and their steps are child executions; see [Procedures](PROCEDURES.md), [Flows](FLOWS.md) and [Agent setup](AGENT-SETUP.md).

## Verification

Real PostgreSQL tests cover competing submissions, restart recovery, permission revocation, worker limits, pause/resume, single-dispatcher ownership, pending/running cancellation, deadlines/shutdown, encrypted progress, transactional audit, pagination, and browser-request independence. A subprocess fixture exercises Compose arguments, temporary-file cleanup, and cancellation. An HTTPS Docker fixture exercises incremental pull output and cancellation. Browser tests cover queue controls, reload persistence, cancellation, and access restrictions; `web/tests/executions.mjs` covers the Executions page (summary and pause, waiting reasons, deep links and Back, live output with find and wrap, filter tokens, suggestions, quick filters and saved views, bulk resolution, row cancellation, keyboard movement, queue settings, and the phone layout in both themes). `TestGroups` covers jobs grouped by target with current and past failures, and `TestSummaryAndStates` covers the summary's counts and waiting reasons and the multi-state history filter against PostgreSQL.

Actual Docker deployment/image builds and live Compose changes still need a running Docker engine. These tests do not claim live-engine verification.

Container replacement and manual crash-recovery boundaries are documented in [CONTAINERS.md](CONTAINERS.md).

Git sync/deploy jobs use repository-ID locks for sync-only repositories or the shared Compose endpoint/project lock for deployment targets. Git settings are version-checked before and after fetching. Provider webhook deduplication commits atomically with queue insertion. See [GIT.md](GIT.md).

## Resource leases

A running handler can hold additional resource keys with `Jobs.Lease`, for example each Compose project a resource sync deploys. A lease is refused while another job is pending or running for that key or holds a lease on it; while it is held, submissions for that key return 409. Lease grants and job submission take the same per-resource PostgreSQL advisory transaction lock, so they cannot interleave. Leases end with `Release` or when the job reaches a terminal state, and startup recovery clears leases left by an earlier process. Leases are stored in `job_leases` (jobs migration version 2).
