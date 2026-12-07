# 23. Stack commands: trust model

A Stack of host files with a working directory (a project taken over in place) can run a command
of the person's choosing for Deploy, Update, Pull, Stop or Down instead of Compose, such as
mailcow's `./update.sh --force` ([STACKS.md](../STACKS.md#commands)). This record covers who may
set such a command, how it reaches the Server and what the agent checks
(`internal/modules/stacks/commands.go`, `detect.go`, `internal/agentprotocol/stackcommands.go`).

## Who may set and run commands

- **Setting or changing** a Stack's commands (`configuration.commands` in `POST`/`PUT
  /api/stacks`) needs, besides the route's own permission: an instance administrator acting as
  themselves (role `admin`, no delegation: not raised by a workspace role, a right or an agent
  token's grant), write on the Server (the permission Scripts on Server hosts check), and execute
  on the Stack (its deploy permission). This is the check Host Scripts use
  (`errHostAdmin`, `mayManage` in `internal/modules/actions/hostrun.go`), plus the Stack's deploy
  permission. Saving without changing commands needs nothing more, so other administrators and
  the desktop app can still edit other settings. Each change is audited as `stack.commands` with
  the old and new commands (action, mode, command line, timeout, variable names; never values)
  and where they run (source, working directory, host files, host env files).
- **Where a command runs counts as the command.** A relative program such as `./update.sh` is
  resolved from `workingDirectory` at run time, so when the old or the new configuration has any
  Script action, a change to `workingDirectory`, `source`, `hostFiles` or `hostEnvFiles` needs the
  same check and is audited the same way (`samePlace`). Otherwise someone who may edit and deploy
  the Stack could point it at another allowed directory holding their own `update.sh`. On a Stack
  without scripts these stay ordinary settings.
- **Moving** a Stack with scripts to another Server (`POST /api/moves`) needs the same check
  against the destination Server (`mayMoveCommands` in `internal/modules/moves/moves.go`).
- **Converting** a Git repository deployment into a Git Stack is refused while the Stack it would
  adopt has a Script action, with a message to set the actions back to Compose first: a Git Stack
  cannot run commands, and keeping them would leave it unable to run those actions.
- **Reading suggestions** (`GET /api/stacks/{id}/commands`) needs the same, since it reads files
  on the Server.
- **Running** needs only the Stack's deploy permission. The command is copied from the saved
  Stack into the execution when it is queued (`prepareStack`); no run request can name or change
  it. Bulk actions, schedules, Flows, GitOps and automatic updates queue the same executions.

## How it runs

- No shell. The command line is split into words (quotes and backslashes only) and executed
  directly; the first word is a program inside the working directory, an absolute path or a
  name on the agent's `PATH`. Words such as `&&` or `|` are refused rather than passed on. No
  other Stack field is interpolated; variables go into the environment, and names that make a
  loader, interpreter or password helper run code first (`LD_*`, `BASH_FUNC_*`, `BASH_ENV`, `ENV`,
  `PYTHON*`, `PERL5*`, `NODE_OPTIONS`, `RUBYOPT`, `RUBYLIB`, `JAVA_TOOL_OPTIONS`, `_JAVA_OPTIONS`,
  `JDK_JAVA_OPTIONS`, `*_ASKPASS`, `IFS`, …) or Compose's reserved ones are refused.
- Output is bounded by the job layer: an execution keeps the latest 64 KiB
  (`jobs.Output`, `MaxOutput` in `internal/modules/jobs/output.go`, and `tail` in `remote.go`)
  behind a line saying earlier output was truncated; the runner itself keeps only the last 1 KiB
  for the question hint.
- The working directory must be below the Server's `WMI_STACK_DIRS` (resolved through symbolic
  links); otherwise the run is refused with the directory to allow. The command runs as the
  agent's user (root for the systemd service), inside the agent's systemd sandbox, so only
  allowed directories are writable.
- Stdin is the null device, in its own process group; the timeout (default 30 minutes, at most
  4 hours), Cancel and a lost lease kill the whole group.
- `bao://` values are resolved by Core when the run is queued, carried in the encrypted execution
  and the signed agent task, and redacted from the output.
- A Server with restrictions (Stack restrictions on the Server, or an agent with
  `-docker-restricted`) refuses commands both in Core and on the agent: a script bypasses every
  Compose check.

## Older agents

A run with a command is sent only as the `compose-v3` task. Agents from before Stack commands
answer "Unknown agent operation", which Core reports as "predates Stack commands"; they never
receive the command in a `compose-v2` task, where they would ignore it and run Compose instead.
Current agents refuse a `compose-v2` task that carries a command (`checkBundleCommand` in
`internal/agent/dockerpolicy.go`), so a command only ever runs from the v3 kind.

## What is left

- Root on the Server is root: anyone allowed to set commands can run anything the agent's user
  can, within the sandbox's writable paths. Allowing a directory with `WMI_STACK_DIRS` is what
  opts a Server in.
- Output can contain secrets the script prints itself; only resolved `bao://` values are masked.
- A command changed after a run was queued does not change that run; the queued one runs what was
  saved when it was queued.

## Tests

`internal/modules/stacks/commands_test.go`: resolution of default and script per action and
the gate's inner steps, word splitting and refused operators, validation, the allow-list
refusal, closed stdin with the prompt hint, timeout and cancel, a run on the host with a redacted
secret and a restricted Server refused (Linux only), compose-v3 only for scripts, the permission
check, audit contents, `samePlace`, refused interpreter variables and detection.
`internal/server/stackcommands_test.go` (PostgreSQL): saving, auditing and refusing changes
through the API, including working directory, source and host file changes on a Stack with
scripts by someone raised to edit and deploy it, which still work on a Stack without.
`internal/modules/moves/commands_test.go`: moving a Stack with scripts. `internal/modules/git/stacks_test.go`
(PostgreSQL): conversion refused. `internal/agent/dockerpolicy_test.go`: commands only in v3.
