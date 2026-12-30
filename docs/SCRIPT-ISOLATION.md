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

## Sandbox templates

A workspace keeps container sandboxes under a name in its [Agent Library](AGENT-LIBRARY.md#sandbox-templates), with an image, limits, a network and a server. Choose one under **Isolation** instead of settings of the Action's own; a run gets the template as it is when it starts. Actions in a container, with or without a template, can also mount the library's [volumes](AGENT-LIBRARY.md#volumes) and copy [artifacts](AGENT-LIBRARY.md#artifacts) to the workspace's storage.

## Defaults and requirement

**Instance Defaults and Requirement…** (from any Action's isolation settings, or `PUT /api/actions/isolation`) sets:

- the **default sandbox** for Actions that choose none: a container default suits container runtimes, while Deno Actions without a Docker server then fail with a request to choose one;
- **Require a sandbox for every run**: an Action without its own sandbox and without a default does not run, with the reason in its execution;
- `allowRun` (API only): unsandboxed Deno runs by instance administrators may start subprocesses. On by default, including on installs upgraded from before it existed; a request that leaves it out keeps the current value.
- the **Default Docker Server for Container Runtimes** (`PUT /api/actions/placement`): where scripts set to run on **WeManageIt** start their container when no runner offers their language, and where Container image and Browser scripts set to run on WeManageIt always run ([Where it runs](ACTIONS.md#where-it-runs)). Runs there use the Action's sandbox or the default above, as on any Server. It is no way around Server permissions: an instance administrator's own run may use it, but a delegated run (see below) uses it only when the person it runs as may execute on that Server; otherwise the run fails with *the person it runs as has no execute access to the Default Docker Server*, and an administrator grants that access, starts the bundled runner, or picks a Server the person may use. Scripts with dependencies always use it, since the bundled runner installs no packages yet.

**Delegated runs are always sandboxed.** A run whose actor is not an instance administrator (a workspace developer or operator, or anyone acting through rights or permissions) needs the Action's own sandbox or the default, whether or not the requirement is on, including on instances that never configured isolation. Without one the run fails with: *Script isolation is required for runs by people who are not instance administrators*. To let such runs work, an administrator sets a default sandbox here (a container sandbox for container runtimes, a process sandbox for Deno where Core has bubblewrap) or gives the Action its own.

SQL and SSH Actions run their statements on the database and their commands on the remote host; they are never sandboxed and are not affected by the requirement.

## Workers

Workers receive the sandbox in the run's package. Sandboxed packages carry their command in a field older workers do not read, so a worker that predates sandboxes refuses the run (`Nothing to run`) instead of running it without one: upgrade workers with Core. Windows and macOS workers refuse process sandboxes.

A worker started with `--sandbox process` sandboxes every run: the Action's own process sandbox when it has one, otherwise a process sandbox with full outbound network. The [bundled runner](WORKERS.md#the-bundled-runner) always runs this way, so a script placed on WeManageIt never runs unsandboxed, whatever the instance default. It cannot take a container sandbox: such scripts run on the Default Docker Server.

A worker started with `--sandbox process` also skips its group's init and periodic scripts, which would run outside the sandbox, and the bundled runner's `wmi-runner` group refuses them when saved.

## The bundled runner

What confines a script on the bundled runner, and what does not:

- **Docker's seccomp and AppArmor profiles are off for the runner container** (`seccomp=unconfined`, `apparmor=unconfined`, `systempaths=unconfined` in `compose.yaml`). Bubblewrap needs to create user namespaces and mount a fresh `/proc`, which those profiles and Docker's masked `/proc` forbid. So no system-call filter applies to the runner or its scripts: every system call the kernel offers to an unprivileged user is available, including ones Docker's default profile blocks (such as `keyctl`, `bpf` for unprivileged programs where the host allows it, `userfaultfd` and creating further user namespaces). No AppArmor profile limits file access either. A kernel bug reachable through one of those calls is the main risk; the host kernel's own settings (for example `kernel.unprivileged_bpf_disabled`) still apply.
- **What bubblewrap still enforces.** Each script gets new user, PID, IPC, UTS and cgroup namespaces: it sees only its own processes, cannot signal the worker, and runs as the unprivileged runner user, with no capabilities over anything outside its own namespaces. The system's programs are read-only, `/tmp` is private, only the run's own directory is writable, and the environment holds only `PATH`, the locale and the run's own variables, so the worker's token, its worker secret in `runner-state` and other runs' directories are out of reach. `/proc` is the script's own, and there is no Docker socket, database socket, master key or Core volume to find.
- **What the container still enforces.** `no-new-privileges`, every capability dropped except the five the start script needs before it drops to the runner user (which never holds them), a memory limit (`RUNNER_MEMORY`, 2 GB) and 512 processes for the whole runner.
- **Network.** Full outbound: the internet and Core's listeners, on a network shared with Core alone; see [The bundled runner](WORKERS.md#the-bundled-runner).

For code you do not trust, prefer a container sandbox on a Docker Server with `runsc` (gVisor), which keeps a system-call filter between the script and the kernel.

## Limits

- The allowlist checks host names Deno connects to; DNS itself and other runtimes are not filtered.
- A process sandbox shares the kernel with Core or the worker; for untrusted code, prefer a container sandbox with `runsc`.
- The bundled runner's full network reaches the internet and Core, on its own `runner` network: not PostgreSQL (Unix socket only, not mounted) or other services in the project. It can still reach the host's published ports and your LAN; block those with the host's firewall if scripts must not.
- Locked Deno dependencies install on Core and are not available in Deno container sandboxes; use a process sandbox for those Actions.
