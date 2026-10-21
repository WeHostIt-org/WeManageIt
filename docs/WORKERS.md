# Workers

Core runs Actions and Flow steps itself. Workers run them elsewhere: on machines with GPUs or more memory, on Windows, inside private networks, or simply on more machines. Each worker is a small program, `wmi-worker`, that connects **out** to Core over HTTPS: it needs no inbound port, no database access and no Docker socket on Core. Manage workers under **Automation → Workers**, or through `/api/worker-groups`.

## Worker groups and tags

A **worker group** is a pool of workers with:

- **Tags** (such as `gpu`, `windows`, `eu-private`). An Action's **Worker tag** setting, or a Flow step's, sends its runs to workers whose group has the tag. Untagged work runs on Core. Core can also run tags itself (**Execution settings → Worker tags Core runs**).
- **Runs at once per worker** (concurrency).
- **Dedicated to an Action:** the group runs only that Action's runs, for throughput.
- An **initialization script**, run in the worker's shell when it starts (install binaries, mount drives), and a **periodic script** every few minutes. Their results appear under **Events**.
- **Autoscaling:** an Action of your own starts and stops workers (with a cloud API, Docker or Kubernetes). When the queue changes, Core runs it with `group`, `desired`, `current`, `pending` and `running`, between the group's minimum and maximum, and waits `cooldownSeconds` (120) between runs.

Issue a group's **token** (shown once; issuing another replaces it) and start workers with it:

```sh
wmi-worker --url https://manage.example.org --token wmw_… --name gpu-1 --dir /var/lib/wmi-worker
```

Releases build `wmi-worker` for Linux, macOS and Windows (amd64 and arm64) next to `wmi`; `go build ./cmd/worker` builds it from source. Flags fall back to `WMI_URL`, `WMI_WORKER_TOKEN`, `WMI_WORKER_NAME` and `WMI_WORKER_DIR`. `--insecure` skips TLS verification for test installations only. The worker reports its host, OS, architecture and the runtimes it found (Deno, Python, Node, Bun, PowerShell, Bash, Go and others on its PATH). It claims work by tag, streams output, honours cancellation and reports each run's peak memory. A worker that stops sending heartbeats is marked lost after a minute; its running work fails as interrupted and is not retried.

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

Native Windows workers run PowerShell, Deno, Python and other Windows interpreters. Linux runtimes that need a container image do not run there.

## Queue controls

- **Priority** (−100 to 100) on Actions and Flow steps: higher runs first among waiting work.
- **Debounce** on Actions: a run waits this many seconds; a newer run of the same Action replaces a waiting one. It applies to an Action's own runs, not to Flow steps.
- **Concurrency** (1–32) and **timeout** (1–1440 minutes) on Core; see [Jobs & Executions](JOBS.md).

## SSH hosts

The **SSH** runtime runs a shell script on another host over SSH, from Core. Its secret (Shared configuration) holds `host: host:port`, `user: name`, and `password: …` or a PEM private key; `fingerprint: SHA256:…` pins the host key (without it, any host key is accepted). Arguments are exported as `WMI_ARGS` and as environment variables, and the result is the last line printed as `WMI_RESULT {json}`.

## Service logs

Core's own log and each worker's log go to **Overview → Service logs**: searchable by source, level, text and time, kept 7 days by default (1–365).
