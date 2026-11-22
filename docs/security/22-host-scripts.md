# 22. Host Scripts: trust model

Host Scripts run a script that a WeManageIt administrator wrote on a Server's host, through the
agent. This record covers the agent and protocol side (`internal/agent/hostscript.go`,
`internal/agentprotocol/hostscript.go`): what the agent checks, what it trusts Core with, and what
is left, and the Core side that sends the tasks (Scripts placed on **Server Hosts**,
`internal/modules/actions/hostrun.go`; see [Core side](#core-side)).

## What it gives Core

A Server with `-host-scripts` runs whatever script Core sends, as any user in its
`-host-script-users` (default `root`), outside the agent's systemd sandbox. On such a Server,
whoever controls Core has a root shell, as with `-terminal`. The option is tagged **Root Access**
in **Change Agent Options** and in **What Should This Server Allow?**. This adds little to what
Core can already do through the Docker socket on a Server without `-docker-restricted`
([AGENT-SETUP.md](../AGENT-SETUP.md#what-the-agents-options-do-and-do-not-protect)), but it is a
direct path on Servers where Docker is restricted or absent.

## What the server decides, and Core cannot change

- **The option.** Off by default. Only someone with root on the Server turns it on (installer
  `--host-scripts`, or the agent flag). The agent reports it in `X-WMI-Agent-Options`; Core only
  shows it. Without it, the task is refused with *Host Scripts are not enabled on this server.
  Restart the agent with -host-scripts*.
- **The users.** `-host-script-users` (installer `--host-script-users`) lists the users scripts may
  run as. A task naming any other user is refused before anything is written. The list is read
  at start and is never taken from Core.
- **The interpreters.** Only `sh`, `bash`, `python3`, `perl` and `pwsh`, found on the host's
  `PATH`. The agent does not install them.
- **Containers.** An agent in a Docker container or Kubernetes refuses Host Scripts: there they
  would run inside the agent's container, not on the host. The check fails closed: any sign of a
  container (its cgroup, `/.dockerenv`, `/run/.containerenv`) refuses, even when Docker cannot say
  which container it is.
- **The user list survives the option.** `install.sh --update-options` keeps
  `-host-script-users` while Host Scripts are off, so turning them on again does not fall back to
  root.

## What the agent checks for each task

Before writing or running anything:

1. The task is signed by Core's pinned task key, before its deadline, and has not run before
   (the existing signed-task check, [12](12-agents-transport.md), [18](18-agent-trust.md)). The
   signature covers the body, so the script, user, timeout, variables and limits cannot be
   changed in transit. An agent enrolled with a Core from before task keys accepts unsigned
   tasks; it refuses Host Scripts until it has a task key (*upgrade Core and the agent, or enrol
   the server again*). For every task kind, a signed deadline more than 25 hours ahead
   (`agentprotocol.MaxTaskLifetime`) is refused: agents remember accepted task IDs for 25 hours,
   so a later deadline would let a captured task run again once forgotten. The longest tasks
   (backups, OS updates, Host Scripts) get 24 hours from Core.
2. The script's SHA-256 is computed again and compared with the one in the body. A mismatch is
   refused (*The script does not match its SHA-256; nothing was run*). This lets Core record which
   exact script it approved and ran, and catches a body that was built wrongly.
3. The user is in the allowed list, is a valid Unix name and exists on the host.
4. The timeout is 1 second to 24 hours (default 600 s); kept output is 1 KiB to 16 MiB (default
   1 MiB); the script is at most 1 MiB; at most 64 variables, with names
   `[A-Za-z_][A-Za-z0-9_]*` and values without NUL. Names that load code before the script runs
   are refused (any case): prefixes `LD_`, `DYLD_`, `SYSTEMD_`, `PYTHON`, `PERL5`, `PERLLIB`,
   `PERLIO`, `MALLOC_`, `GLIBC_`, `BASH_FUNC_`, and `GCONV_PATH`, `BASH_ENV`, `ENV`, `IFS`,
   `SHELLOPTS`, `BASHOPTS`, `PS4`, `PROMPT_COMMAND`, `CDPATH`, `LOCPATH`, `NLSPATH`,
   `HOSTALIASES`, `RES_OPTIONS`, `LOCALDOMAIN`, `NOTIFY_SOCKET`, `PERLDB_OPTS`, `PSMODULEPATH`,
   `DOTNET_STARTUP_HOOKS`. `PATH` and `HOME` are allowed: they affect only the script, which
   runs as its user. The same rules apply with and without systemd.
5. The interpreter is installed (*This server has no python3 to run the script with*).

## How it runs

- The script is written to `/var/lib/wemanageit-agent/host-scripts/script-*` (mode 0700, owned by
  the user it runs as; the directory is 0711, so it cannot be listed) and removed when the run
  ends. The agent's `/tmp` is private to its unit, so it is not used.
- **With systemd**, it runs as `systemd-run --pipe --wait --collect --uid=<user>
  -p RuntimeMaxSec=<timeout> -p KillMode=control-group`: a transient service with its own cgroup,
  started by systemd itself, so it is outside the agent's sandbox and needs no sandbox drop-in.
  At the timeout systemd stops the whole cgroup. Variables are written to
  `host-scripts/env-*` (mode 0600, owned by root), passed as `-p EnvironmentFile=`, which PID 1
  reads as root when the unit starts, and removed after the run. They never reach `systemd-run`'s
  own environment (it runs as root, so `LD_PRELOAD` there would be root code execution), its
  command line, or the unit's `Environment=` property, which any local user can read with
  `systemctl show`. The script's own environment stays readable only by its user and root, as
  for any process (`/proc/<pid>/environ`).
- **Concurrency.** At most two Host Scripts run at once (`agentprotocol.HostScriptConcurrent`),
  outside the agent's four operation slots, so long scripts cannot starve other work; a third is
  refused rather than queued.
- **Start-up cleanup.** When the agent starts, it removes `script-*` and `env-*` files left in
  `host-scripts/` and stops leftover `wemanageit-host-script-*` units, since nothing waits for
  them and nothing is replayed.
- **Without systemd**, it runs as a process group of the agent with the user's credentials, a
  plain environment (`PATH`, `HOME`, `USER`, `LOGNAME`, `LANG` and the variables), and the group
  is killed at the timeout.
- **Lost lease.** The agent renews its lease on the task every five seconds. When Core stops
  answering for it, the run is cancelled: the agent stops the transient unit (`systemctl stop`),
  which kills everything the script started, or kills the process group. Nothing is replayed after
  a reconnect or restart. If the agent itself is killed, an orphaned unit still stops at its
  `RuntimeMaxSec`.
- **Output.** stdout and stderr are streamed together as `application/x-ndjson` events until the
  kept-output limit has been sent; after that only the last bytes are kept and returned with the
  exit event, so a noisy script cannot flood Core. After a failed send the agent writes no more
  lines, so Core never parses a line after a broken one. The exit event carries the exit code (-1 when
  killed), whether it timed out and whether output was truncated.

## Core side

Scripts placed on **Server Hosts** ([ACTIONS.md](../ACTIONS.md#scripts-on-server-hosts)) are the
only sender.

- **Who.** Creating, editing, deploying, testing, running and reading host scripts and their runs
  needs an instance administrator acting as themselves: a workspace role or a permission that
  raises someone to administrator (`delegation`) is refused, and so is a Procedure or Flow step
  started that way. The caller also needs manage (write) access to every resolved target Server,
  skipped ones included.
- **What.** Only the deployed version runs, except a test run of the draft by an administrator.
  The script, its environment and its kept output are sealed with the master key at rest. The
  saved script's SHA-256 is recorded on the run; each `action.host.run` audit entry records it
  (`sha256`) and the SHA-256 of what the agent ran, including the `set --` line (`agentSha256`),
  which the agent checks again.
- **Output.** A script's output is kept only with its Server's result (`GET /api/host-runs/{id}`,
  instance administrators). The run's execution (kind `action.host`) gets one status line per
  Server and the summary, never script output, and the Executions API (read, details, events,
  list, cancel, resolve) and run links refuse the kind to anyone but an instance administrator
  acting as themselves (404, as if it did not exist), so a right such as `deployment.operate`
  reaches none of it. Notifications, audit entries and the Schedule timeline carry statuses,
  reasons and the summary only.
- **Approval.** Each run waits for one Approval naming the script, version, SHA-256, inputs, user
  and every Server, answered by someone other than the starter (unless the script allows it) with
  a recent sign-in. When it is approved, Core resolves the Servers again as the starter and
  compares a digest of the SHA-256, interpreter, user, runnable Servers and a hash of the stored
  script as sent and its variables (length-prefixed, sorted) with the one approved; any
  difference, an unreadable stored input, a newer deployed version, or lost access fails the run.
  **Run Without Approval** is bound to one deployed version, its SHA-256 and the Servers resolved
  when it was confirmed (the confirmation lists them, and the request must name exactly them);
  a waived run runs only on those, skipping Servers that resolve later with *Not Covered by Run
  Without Approval* until an instance administrator confirms it again with step-up. It is cleared
  by the next deploy or save, and never covers drafts or Procedure and Flow steps. The change
  calendar applies either way.
- **Inputs.** Values reach the script only as environment variables (`WMI_ARGS`, and `WMI_ARG_n`
  with a `set -- "$WMI_ARG_1" …` line for shell scripts), never as script text. Secret inputs,
  Shared configuration variables, run tokens, codebases and dependencies are not sent.
- **Targets.** Servers, tags and Fleet groups are resolved when the run starts; Servers without
  the option, without an agent, with a containerised agent, or Kubernetes clusters are skipped
  with the reason and never sent a task. One run per script per Server (lease
  `action-host:<action>:<server>`); at most 64 Servers at once per run, and at most four host runs
  at once on a Core. More Servers run in batches; the execution's limit is 72 hours, and a run
  whose batches could take longer (15 minutes' wait for offline agents plus the timeout each) is
  refused at save and at start, so a run is never cut off mid-batch by the execution limit.
- **Boundaries.** Servers and Fleet groups are instance-wide, not workspace items, so the boundary
  for targets is the caller's manage (write) access to each Server: saving, running, resuming an
  approved run and turning on Run Without Approval refuse a target the caller may not manage, and
  the target preview lists only manageable Servers (counting the others). Deleting a host script
  or discarding its draft needs an instance administrator too.
- **Restarts.** Nothing is retried or caught up. A Core restart marks running host runs
  interrupted; agents stop their scripts when Core stops renewing the lease.

## What is not covered

- Root on the Server is root: the script can change the agent, its options and its identity.
  Turning the option on trusts Core and its administrators with the host.
- Output can contain secrets the script prints. The agent does not mask it; Core decides where
  it is stored and who sees it.
- A user other than `root` must be able to traverse `/var/lib/wemanageit-agent` (systemd's
  default mode 0755) to read its script.
- The automated tests run the direct path and a fake `systemd-run` (which checks the variables
  reach only the environment file). Real `systemd-run` behaviour (`EnvironmentFile=` parsing,
  `WorkingDirectory=-~`, the user switch, stopping units on a lost lease) has to be checked on a
  Linux host.

## Tests

`internal/agent/hostscript_test.go`: refusals (option off, user not allowed, default users,
hash mismatch, unknown or missing interpreter, limits, bad variables, containers), a run with
exit code, environment and working directory, output truncation with the kept tail, timeout kill
and a lost lease, the `systemd-run` command line (no variable value on it), and
`-host-script-users` parsing. `internal/modules/agents`: the option in the options command and
compose flags (`TestOptionArgs`) and in `install.sh --update-options` (`TestInstallHostScripts`).
`web/src/modules/agents/agentOptions.test.ts`: the option's refusal, tags and install field.
Core side: `internal/modules/actions/hostrun_test.go` and `hostapproval_test.go` (output kept out
of the execution, batch limits, the inputs in the digest and the Approval, the waiver's stored
Servers), `internal/modules/jobs/private_test.go` (admin-only execution kinds). The database
paths (waiver storage, resume, the Executions list filter) are not covered by unit tests.
