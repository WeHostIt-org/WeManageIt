# Script isolation

A sandbox limits what an Action's script can reach. Choose one per Action (**Settings → Isolation**) or set an instance default, and optionally require every run to be sandboxed. Flow steps carry the same settings. Source product names (Windmill's NSJAIL sandboxing and AI sandboxes) identify requirements; this is not Windmill compatibility.

## Sandboxes

| | Process sandbox | Container sandbox |
|---|---|---|
| Where | Deno Actions on Core; Deno and native interpreter runs on Linux workers; **every** run on the bundled runner | Container runtimes on a Docker server from Core; Deno Actions, run in a `denoland/deno` container on the Action's server |
| How | [bubblewrap](https://github.com/containers/bubblewrap) user, PID, IPC, UTS and cgroup namespaces (and network, when off) around the process, with Deno's own permissions | A container with every capability dropped and `no-new-privileges`, optionally a read-only root filesystem, another OCI runtime such as `runsc` (gVisor) or a non-root user |
| Filesystem | System directories read-only (`/usr`, libraries, certificates and name resolution, not the rest of `/etc`), private `/tmp`, `/proc` and `/dev`, the run's working directory, and the listed paths | The image's filesystem (read-only when chosen, with a private `/tmp` and a fresh `/work` volume) and the listed paths as bind mounts |
| Network | Full, none (a new network namespace), or for Deno an allowlist of hosts (Deno's `--allow-net`; Core's API stays allowed so the client works) | Full, or none (`NetworkMode: none`) |
| Limits | Memory: Deno's heap (`--max-old-space-size`), or the address space of other programs with `prlimit` | Memory, CPUs and processes through Docker |
| Environment | Only `PATH`, the locale and the run's own variables | The run's own variables |

Only unsandboxed Deno runs by instance administrators get `--allow-run`; every sandboxed run, and every delegated run (always sandboxed), cannot start subprocesses. `allowRun: false` in `PUT /api/actions/isolation` takes it from administrators' unsandboxed runs too. Extra **readable** and **writable** paths are absolute host paths; `/`, `/proc`, `/sys`, `/dev`, `/boot`, `/root`, `/etc/shadow` and the Docker socket are refused.

Process sandboxes need Linux with `bwrap` installed (`apt install bubblewrap`, `apk add bubblewrap`). Core's image and workers without it refuse sandboxed runs with that reason rather than running them unsandboxed; **Instance Defaults and Requirement…** shows whether Core can run them. Unprivileged user namespaces must be allowed on the host (or `bwrap` installed setuid). Container sandboxes need a Docker server, and run from Core: an Action with a worker tag takes a process sandbox. A network allowlist works only for Deno; other runtimes take full or no network.

## Defaults and requirement

**Instance Defaults and Requirement…** (from any Action's isolation settings, or `PUT /api/actions/isolation`) sets:

- the **default sandbox** for Actions that choose none: a container default suits container runtimes, while Deno Actions without a Docker server then fail with a request to choose one;
- **Require a sandbox for every run**: an Action without its own sandbox and without a default does not run, with the reason in its execution;
- `allowRun` (API only): unsandboxed Deno runs by instance administrators may start subprocesses. On by default, including on installs upgraded from before it existed; a request that leaves it out keeps the current value.
- the **Default Docker Server for Container Runtimes** (`PUT /api/actions/placement`): where scripts set to run on **WeManageIt** start their container when no runner offers their language, and where Container image and Browser scripts set to run on WeManageIt always run ([Where it runs](ACTIONS.md#where-it-runs)). Runs there use the Action's sandbox or the default above, as on any Server. It applies to every workspace's scripts, including delegated editors' scripts that could not otherwise choose that Server.

**Delegated runs are always sandboxed.** A run whose actor is not an instance administrator (a workspace developer or operator, or anyone acting through rights or permissions) needs the Action's own sandbox or the default, whether or not the requirement is on, including on instances that never configured isolation. Without one the run fails with: *Script isolation is required for runs by people who are not instance administrators*. To let such runs work, an administrator sets a default sandbox here (a container sandbox for container runtimes, a process sandbox for Deno where Core has bubblewrap) or gives the Action its own.

SQL and SSH Actions run their statements on the database and their commands on the remote host; they are never sandboxed and are not affected by the requirement.

## Workers

Workers receive the sandbox in the run's package. Sandboxed packages carry their command in a field older workers do not read, so a worker that predates sandboxes refuses the run (`Nothing to run`) instead of running it without one: upgrade workers with Core. Windows and macOS workers refuse process sandboxes.

A worker started with `--sandbox process` sandboxes every run: the Action's own process sandbox when it has one, otherwise a process sandbox with full outbound network. The [bundled runner](WORKERS.md#the-bundled-runner) always runs this way, so a script placed on WeManageIt never runs unsandboxed, whatever the instance default. It cannot take a container sandbox: such scripts run on the Default Docker Server.

## Limits

- The allowlist checks host names Deno connects to; DNS itself and other runtimes are not filtered.
- A process sandbox shares the kernel with Core or the worker; for untrusted code, prefer a container sandbox with `runsc`.
- The bundled runner's full network reaches whatever its container can: the internet, Core's API, and other services on the Compose network. PostgreSQL is not among them (Unix socket only). Put services the runner must not reach on another network.
- Locked Deno dependencies install on Core and are not available in Deno container sandboxes; use a process sandbox for those Actions.
