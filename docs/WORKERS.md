# Workers

Core runs Actions and Flow steps itself. Workers run them elsewhere: on machines with GPUs or more memory, on Windows, inside private networks, or simply on more machines. Each worker is a small program, `wmi-worker`, that connects **out** to Core over HTTPS: it needs no inbound port, no database access and no Docker socket on Core. Manage workers under **Automation → Workers**, or through `/api/worker-groups`.

## Worker groups and tags

A **worker group** is a pool of workers with:

- **Tags** (such as `gpu`, `windows`, `eu-private`). An Action's **Worker tag** setting, or a Flow step's, sends its runs to workers whose group has the tag. Untagged work runs on Core. Core can also run tags itself (**Executions → Queue Settings → Worker tags Core runs**).
- **Runs at once per worker** (concurrency).
- **Dedicated to an Action:** the group runs only that Action's runs, for throughput.
- An **initialization script**, run in the worker's shell when it starts (install binaries, mount drives), and a **periodic script** every few minutes. Their results appear under **Events**.
- **Autoscaling:** an Action of your own starts and stops workers (with a cloud API, Docker or Kubernetes). When the queue changes, Core runs it with `group`, `desired`, `current`, `pending` and `running`, between the group's minimum and maximum, and waits `cooldownSeconds` (120) between runs.

Issue a group's **token** (shown once; issuing another replaces it) and start workers with it:

```sh
wmi-worker --url https://manage.example.org --token wmw_… --name gpu-1 --dir /var/lib/wmi-worker
```

Releases build `wmi-worker` for Linux, macOS and Windows (amd64 and arm64) next to `wmi`; `go build ./cmd/worker` builds it from source. Flags fall back to `WMI_URL`, `WMI_WORKER_TOKEN`, `WMI_WORKER_NAME` and `WMI_WORKER_DIR`. Core gives each worker a secret of its own at its first heartbeat and requires it from then on; the worker keeps it in `WMI_WORKER_SECRET_FILE`, else `worker-<name>-<core>.secret` in the user's configuration directory, else in its working directory. `--insecure` skips TLS verification for test installations only. The worker reports its host, OS, architecture and the runtimes it found (Deno, Python, Node, Bun, PowerShell, Bash, Go and others on its PATH). It claims work by tag, streams output, honours cancellation and reports each run's peak memory. A worker that stops sending heartbeats is marked lost after a minute; its running work fails as interrupted and is not retried.

### Configuration file

`--config worker.yaml` (or `WMI_WORKER_CONFIG`) reads the worker's settings from a YAML file. Flags and the environment win over it:

```yaml
url: https://manage.example.org
tokenFile: /run/secrets/wmi-worker-token   # or token: wmw_…
name: gpu-1
dir: /var/lib/wmi-worker
caFile: /etc/wmi/core-ca.pem               # Core's authority, when it serves its own certificate
```

Unknown keys are refused, so a misspelt one is never silently ignored. Give `token` or `tokenFile`, not both; `tokenFile` keeps the token out of the file, for example in a Kubernetes or Docker secret. Worker groups themselves can be declared in the [instance configuration](CONFIGURATION.md).

## What runs on workers

Actions in Deno and in container runtimes run on workers **natively**: the worker uses the interpreter on its own PATH instead of a container, so install the runtimes your Actions need, for example with the initialization script. PowerShell runs as `pwsh`. Arguments, environment and shared secrets go to the worker inside the run's encrypted package, and the run's API token is valid while it lasts. SQL and SSH runtimes connect out from Core and cannot take a tag. Runs with a process [sandbox](SCRIPT-ISOLATION.md) run inside bubblewrap on Linux workers; other workers, and workers that predate sandboxes, refuse them.

Native Windows workers run PowerShell, Deno, Python and other Windows interpreters. Linux runtimes that need a container image do not run there. A worker reports an interpreter only when it can run it: on Windows, the Microsoft Store's `python` stub that only offers to install Python is not reported.

`--sandbox process` (`WMI_WORKER_SANDBOX=process`) makes a worker run **every** execution in a process sandbox with outbound network, even one whose Action chose none; without working bubblewrap it runs nothing and says why. `--token-file` (`WMI_WORKER_TOKEN_FILE`) reads the group token from a file, such as a Compose secret. A worker started with `--ca-file` waits for that file to appear.

## The bundled runner

`compose.yaml` ships a worker of its own, the **runner** service (image `…/wemanageit/runner`), so scripts set to run on **WeManageIt** ([Where it runs](ACTIONS.md#where-it-runs)) need no Server: a Python script that calls Authentik's API by its URL runs there.

- **Enrollment.** Nothing to create on the host. On its first start Core writes a random group token (`wmw_` and 48 hex characters, readable only by Core's user) to `RUNNER_TOKEN_FILE`, in the `runner-trust` volume that only Core and the runner mount; the runner waits for it, and its start script gives the runner user its own copy. Core creates the reserved worker group `wmi-runner` with the tag `wmi-runner` (4 runs at once per worker) and keeps its token equal to the file's, checking again every five minutes. To replace the token, remove the file (`docker compose exec app rm /run/wmi-runner-trust/token`, then `docker compose restart app runner`): Core writes a new one and the runner registers again. `RUNNER_TOKEN_FILE` may instead name a file you provide, such as a Compose secret; Core then only reads it.
- **Trust.** The runner connects to `https://core.wmi.internal:8080`, a name Core has on the runner's own network, for which Core's own authority issues a certificate on demand. Core writes that authority (`ca.pem`) beside the token, and the runner trusts only it. With a publicly trusted or uploaded certificate, set `RUNNER_CORE_URL` to Core's public `https://` address.
- **Network.** The runner is only on the `runner` network, which it shares with Core alone. It reaches the internet and Core's listeners there (HTTPS on 8080, and file sharing's ports when an administrator turns them on), not the `db` service or anything else in the project: the database has no TCP listener at all, and its socket volume is not mounted. Like any container, it can still reach addresses outside Docker that the host can, including the host's published ports and your LAN; block those with the host's firewall if scripts must not.
- **What it runs.** Bash, BusyBox `sh`, Python 3, Node.js (TypeScript by removing types), Perl 5, Lua 5.4, Ruby and PHP, from Alpine. Core sends a run there only when a live runner reports the interpreter. PowerShell is not in the image: Alpine has no package for it, and Microsoft's musl build would add about 180 MB, more than all the other interpreters together. Bun and Go are not in it either. Those, and the runtimes that need a container (any image, browser automation, DuckDB, Ansible, Rust, C#, Java, R, Nushell), run on the **Default Docker Server for Container Runtimes**.
- **Dependencies.** The runner installs no packages yet. A script with a requirements block (or `requirements.txt`, `package.json` and the like) skips the runner and runs on the Default Docker Server, which installs them into the locked cache as usual; with no default Server it fails and says so.
- **Isolation.** The runner works as an unprivileged user (uid 10002) and starts every script inside bubblewrap (`--sandbox process`); see [The bundled runner](SCRIPT-ISOLATION.md#the-bundled-runner) for exactly what that does and does not enforce. The container has no Docker socket, no database socket, no master key and no Core volume; it holds its group token, its worker secret (in the `runner-state` volume) and run directories. Memory is limited to `RUNNER_MEMORY` (2 GB) and processes to 512 for the whole runner.
- **No init or periodic scripts.** They run outside the sandbox, as the worker's own user, so the `wmi-runner` group refuses them when saved, Core never sends them to it, and a worker started with `--sandbox process` skips them.
- **Updates.** In-app upgrades replace Core only. Update the runner on Core's host with `docker compose pull runner && docker compose up -d runner` (or `scripts/start.sh`, which pulls every service). Its image is signed with the release key like the server and agent images ([Releases](RELEASES.md)).
- **Scaling.** Run more runners with `docker compose up -d --scale runner=3`; each registers under its container's host name. The `wmi-runner` group appears under **Automation → Workers** like any other; leave its tags as they are.

Without a runner, scripts on WeManageIt run on the Default Docker Server, and with neither they fail with a message saying what to set up.

## Queue controls

- **Priority** (−100 to 100) on Actions and Flow steps: higher runs first among waiting work.
- **Debounce** on Actions: a run waits this many seconds; a newer run of the same Action replaces a waiting one. It applies to an Action's own runs, not to Flow steps.
- **Concurrency** (1–32) and **timeout** (1–1440 minutes) on Core; see [Jobs & Executions](JOBS.md).

## Queue and concurrency

**Automation → Workers** opens with **Queue and Concurrency**, refreshed every 5 seconds:

- **Waiting now**: executions that could start now, wherever they would run, and how long the oldest has waited. Executions held by a debounce or delay, or waiting for their parent Flow or Procedure step, are not counted until they could start.
- **Start delay** on Core and on workers: the 95th and 50th percentile wait over the last hour. The wait runs from when an execution could first start (when it was queued, or when its delay ended) to when Core or a worker began running it.
- **Slots in use**: Core's shared slots (**Executions → Queue Settings → Concurrent workers**; Procedure and Flow runs and plugin installs have their own) and the slots of live workers (live workers × runs at once per worker).
- **Pools**: Core and each worker group, with their tags, what waits for them, the oldest wait, running out of slots, and live and lost workers. A group with no live workers is marked. A pool whose slots are all in use is marked too, because new work waits there.
- **Unserved tags**: tags with executions waiting that no worker group has and Core does not run. Those executions wait until a group gets the tag.
- **History** over 1 hour to 30 days: the start delay (p95) on Core and on workers, running against slots, and executions waiting, all pools summed. Core samples every pool each minute and keeps the samples 30 days. When several Cores share a database, one sample per minute is kept.

The API is `GET /api/queue` and `GET /api/queue/history?range=1h|6h|24h|7d|30d` (administrators).

## SSH hosts

The **SSH** runtime runs a shell script on another host over SSH, from Core. Its secret (Shared configuration) holds `host: host:port`, `user: name`, and `password: …` or a PEM private key, and `fingerprint: SHA256:…`, the host key it must present. Without a fingerprint the run stops before signing in and names the key the host showed, to check on the host (`ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`) and add. Arguments are exported as `WMI_ARGS` and as environment variables, and the result is the last line printed as `WMI_RESULT {json}`.

## Service logs

Core's own log and each worker's log go to **Overview → Service Logs**: searchable by source, level, text and time, kept 7 days by default (1–365). A warning or error that is [common](COMMON-ERRORS.md) leads with a plain summary and its fix; the line itself is under **Full Error**.

### Archive to S3

**Service Logs → Archive to S3** keeps service logs beyond their retention in S3-compatible storage (Amazon S3, MinIO, Cloudflare R2, Backblaze B2, Wasabi and others):

- Each complete hour becomes one object, `<prefix>/service-logs/YYYY/MM/DD/HH.jsonl.gz` (UTC). It is gzip-compressed JSON lines with `at`, `source`, `level` and `message`, oldest first. An hour without lines is written too, so gaps in the archive mean gaps in archiving, not quiet hours.
- Core archives every ten minutes. **Archive Now** does it at once. A run writes at most 48 hours, so a long storage outage catches up over several runs. An hour is written only once it is over. Writing it again replaces the object with the same lines.
- **Test and Turn On** first writes and deletes a probe object (`<prefix>/service-logs/.wemanageit-check`). Storage that refuses is reported, and archiving stays off. Archiving starts from the oldest line still kept.
- While archiving is on, **retention never deletes lines that are not archived yet**. When the storage fails, lines stay in the database until it recovers. The panel shows the error, the hour archived through, the last run and the objects written.
- The secret key is stored encrypted and never shown. Leave it empty to keep it. Changes are recorded in Activity (`service_logs.archive`).
- With several Cores on one database, one archives at a time: an advisory lock on a connection of its own, not one of the pool's.

Give the key only `s3:PutObject` and `s3:DeleteObject` on the prefix. The delete is used only for the probe. A bucket lifecycle rule decides how long archives are kept.

The API is `GET`/`PUT /api/service-logs/archive` and `POST /api/service-logs/archive/run` (administrators).

## Desktop app

The desktop app's Workers page is the web's: the Queue and Concurrency panel with its range choice and charts, then each worker group with its workers. Creating and editing groups, issuing or replacing a group's token (shown once, with the command to start a worker) and reading a group's events are native. Deleting a group is for good, so it opens the page in the browser.
