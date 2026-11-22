# 22. Host Scripts: trust model

Host Scripts run a script that a WeManageIt administrator wrote on a Server's host, through the
agent. This record covers the agent and protocol side (`internal/agent/hostscript.go`,
`internal/agentprotocol/hostscript.go`): what the agent checks, what it trusts Core with, and what
is left. The Core feature that sends these tasks is a separate piece.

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
  would run inside the agent's container, not on the host.

## What the agent checks for each task

Before writing or running anything:

1. The task is signed by Core's pinned task key, before its deadline, and has not run before
   (the existing signed-task check, [12](12-agents-transport.md), [18](18-agent-trust.md)). The
   signature covers the body, so the script, user, timeout, variables and limits cannot be
   changed in transit.
2. The script's SHA-256 is computed again and compared with the one in the body. A mismatch is
   refused (*The script does not match its SHA-256; nothing was run*). This lets Core record which
   exact script it approved and ran, and catches a body that was built wrongly.
3. The user is in the allowed list, is a valid Unix name and exists on the host.
4. The timeout is 1 second to 24 hours (default 600 s); kept output is 1 KiB to 16 MiB (default
   1 MiB); the script is at most 1 MiB; at most 64 variables, with names
   `[A-Za-z_][A-Za-z0-9_]*`, none starting with `SYSTEMD_`, values without NUL.
5. The interpreter is installed (*This server has no python3 to run the script with*).

## How it runs

- The script is written to `/var/lib/wemanageit-agent/host-scripts/script-*` (mode 0700, owned by
  the user it runs as; the directory is 0711, so it cannot be listed) and removed when the run
  ends. The agent's `/tmp` is private to its unit, so it is not used.
- **With systemd**, it runs as `systemd-run --pipe --wait --collect --uid=<user>
  -p RuntimeMaxSec=<timeout> -p KillMode=control-group`: a transient service with its own cgroup,
  started by systemd itself, so it is outside the agent's sandbox and needs no sandbox drop-in.
  At the timeout systemd stops the whole cgroup. Variables are passed with `--setenv=NAME`, so
  their values come from `systemd-run`'s environment and never appear on a command line.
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
  exit event, so a noisy script cannot flood Core. The exit event carries the exit code (-1 when
  killed), whether it timed out and whether output was truncated.

## What is not covered

- Root on the Server is root: the script can change the agent, its options and its identity.
  Turning the option on trusts Core and its administrators with the host.
- Output can contain secrets the script prints. The agent does not mask it; Core decides where
  it is stored and who sees it.
- A user other than `root` must be able to traverse `/var/lib/wemanageit-agent` (systemd's
  default mode 0755) to read its script.
- The `systemd-run` path, the user switch and the cgroup kill are exercised only by the unit
  tests' command line checks and on Linux hosts; the automated tests run the direct path.

## Tests

`internal/agent/hostscript_test.go`: refusals (option off, user not allowed, default users,
hash mismatch, unknown or missing interpreter, limits, bad variables, containers), a run with
exit code, environment and working directory, output truncation with the kept tail, timeout kill
and a lost lease, the `systemd-run` command line (no variable value on it), and
`-host-script-users` parsing. `internal/modules/agents`: the option in the options command and
compose flags (`TestOptionArgs`) and in `install.sh --update-options` (`TestInstallHostScripts`).
`web/src/modules/agents/agentOptions.test.ts`: the option's refusal, tags and install field.
