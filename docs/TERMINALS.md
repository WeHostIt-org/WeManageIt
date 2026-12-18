# Terminals

Administrators, and people with execute and the **Terminal** permission on a server ([Permissions](PERMISSIONS.md#resource-permissions)), can open interactive shells from the browser, the [CLI](CLI.md) and the [API](openapi.json):

- **Server terminals:** host shells on agent-managed servers.
- **Container terminals:** shells inside running containers on any engine connection.

Source product names identify requirements; this is not Komodo or Portainer compatibility.

## Opening a terminal

- **Terminals** page (**Infrastructure → Terminals**, administrators only): **New Terminal** opens a shell inside a container, or on the server for an agent-managed environment.
- **A Server's page:** **Open Host Terminal** on agent-managed Servers.
- **Containers:** the terminal button on a running container, or the **Terminal** tab of its page.
- **Compose Stacks → Services:** the terminal button next to a service's running container. This covers stack service and deployment terminals.
- **CLI:** `wmi ssh <server>` and `wmi exec <environment> <container>`.

Each session has a name, which defaults to the server or container and is made unique, for example `web 2`. You can open several sessions on the same server or container: up to 32 open in total, and 8 per environment. The shell is the one chosen when opening, otherwise the default shell from **Terminal Settings**. Without either, WeManageIt starts `bash` when the server or container has it, otherwise `sh`. Host shells are login shells.

## Sessions persist and can be shared

Sessions live in Core and do not depend on the browser:

- **Reconnecting:** closing the tab, losing the connection or switching pages detaches. Reopening the session replays the last 256 KiB of output and continues live.
- **Sharing:** several administrators can attach to the same session at once, up to 8 viewers. Everyone sees the same output, and input from any of them reaches the shell. The session list shows who opened each session and how many viewers are attached.
- **Ending:** a session ends when its shell exits (the exit code is shown), when an administrator closes it, or when it has had nobody attached and no activity for the idle timeout (8 hours by default). An ended session stays listed for 10 minutes so its final output can be read.
- **Core restarts** end every session, because the sessions live in Core's memory.

A viewer that cannot keep up with very fast output is disconnected rather than slowing the terminal. Reconnecting replays the scrollback.

## Running commands through the API

`POST /api/terminals/{id}/execute` with `{"command": "...", "timeoutSeconds": 60}` runs one command line in the session's shell and returns `{"output", "exitCode", "timedOut"}`:

- **Shared state:** the command runs in the same shell, so the working directory, variables and anything else it changes persist, and attached viewers see it run.
- **Syntax:** the shell must accept POSIX `sh` syntax. Combine several commands with `;` or `&&`.
- **Limits:** one command runs at a time per terminal. Output is capped at 1 MiB.
- **Timeout:** after `timeoutSeconds` (1–600) the call returns with `timedOut: true` and the command keeps running.
- **Output:** terminal control sequences such as colours are not removed. With TTYs, programs may colour or page their output, so prefer `--no-pager` or `NO_COLOR=1`-style options.

Actions call it as `wmi.runCommandInTerminal(id, { command })`, and other clients as `wmi call runCommandInTerminal <id> -d '{"command":"uptime"}'`. Open and close sessions with `openTerminal` and `closeTerminal`.

## Settings

**Terminals → Terminal Settings**, or `GET/PUT /api/terminals/settings`:

| Setting | Default | Effect |
|---|---|---|
| Allow Server terminals | on | Turning it off closes open server terminals and refuses new ones. |
| Allow container terminals | on | The same, for container terminals. |
| Default shell | empty | A shell path without arguments, such as `/bin/bash`. Empty means bash when available, otherwise sh. |
| Idle timeout | 480 minutes | Closes sessions with nobody attached and no activity (5–10080 minutes). |

## Enabling host shells on a server

Host shells also need the agent's own switch, which is off by default: the agent runs as root, so a host shell is a root shell on that server. Container terminals need only the Docker socket the agent already uses. The switch limits a feature; it does not stop whoever controls Core from getting a root shell another way, such as a privileged container through the Docker socket. See [What the agent's options do and do not protect](AGENT-SETUP.md#what-the-agents-options-do-and-do-not-protect).

1. Install [deploy/wemanageit-agent-terminal.conf](../deploy/wemanageit-agent-terminal.conf) as `/etc/systemd/system/wemanageit-agent.service.d/terminal.conf`.
2. Run `systemctl daemon-reload && systemctl restart wemanageit-agent`.

The drop-in adds `-terminal` and lifts the default unit's sandbox (`ProtectSystem`, `ProtectHome`, `PrivateTmp`, `NoNewPrivileges`). Shells inherit the agent's sandbox, so without this the filesystem would be read-only, home directories hidden and `sudo` unusable. If the agent also uses `-host-root`, keep both flags on the `ExecStart` line. Upgrade agents with Core first: older agents reject terminal requests, and the UI says so.

## In the desktop app

The desktop app's **Terminals** page is the same page: the sessions beside the chosen terminal, **New Terminal**, **Terminal Settings** and **SSH Logins** (adding and editing rules) all work in the app. Removing an ended session or an SSH Login rule deletes it, so those open the browser. See [the desktop app](DESKTOP.md).

## Security

- **Who:** opening, attaching and running commands need an administrator, or execute with the **Terminal** permission on the server (and **Attach** to join other people's sessions there, except Remote Access sessions to hosts behind the server, which only their owner and administrators reach). Changing settings needs an administrator. API keys need the same. Every open, attach, command, close and settings change is audited.
- **Transport:** container terminals on direct socket or TLS engines connect from Core to the engine. On agent-managed servers, the agent receives the request through its normal outbound poll, then opens a WebSocket back to Core. That connection is signed with its certificate like every other agent request, so servers still need no inbound ports. Terminals do not use the agent's four operation slots.
- **Browser connections:** browsers must send a matching `Origin` (as for `/api/ws`). Credentials in WebSocket URLs are rejected.
- **What a terminal can do:** a container terminal can do whatever the container's user can. A host shell can do whatever root can. Granting administrator access, or an administrator API key, grants this.
- **Closing:** closing a terminal hangs up the shell. Host shells receive SIGHUP for the whole session, then SIGKILL after 5 seconds. Docker has no API to kill an exec process, so a container program that ignores the hangup keeps running inside the container.

## API

See the [OpenAPI contract](openapi.json):

- `GET/POST /api/terminals`;
- `GET/DELETE /api/terminals/{id}`;
- `POST /api/terminals/{id}/execute`;
- `GET/PUT /api/terminals/settings`;
- `GET /api/terminals/{id}/attach`.

**Remote Access:** `POST /api/terminals` with a `connectionId` opens a [Remote Access](REMOTE-ACCESS.md) connection on its own server. Everything above still applies, Connect access is checked on top, the launch is audited as `remote.connection.launch`, and the session lists its `connectionId`.

**Recording:** [Remote Access](REMOTE-ACCESS.md#recording) records sessions when its settings or a connection ask for it, and with **Apply To Every Terminal** also terminals opened here. A recorded session prints `[This session is recorded]` when it opens and lists `recorded: true`; when recording is required and cannot start, `POST /api/terminals` answers 503 and no session opens.
**Attaching (WebSocket):** request the `wmi.terminal.v1` subprotocol.

- **From the server:** the scrollback and then live output, as binary frames. A `{"type":"exit","code":n}` text frame reports that the session ended.
- **To the server:** keystrokes as binary frames, and `{"type":"resize","cols":n,"rows":n}` as text.
- **Detaching:** closing the connection detaches; the session keeps running.

## Not included

- Terminals on Core's own host.
- Sessions that survive a Core restart.

## Verification

- `internal/terminal` tests:
  - container exec through a fake engine that performs Docker's real upgrade handshake and runs `sh`, covering input, output, resizing, exit codes and missing containers;
  - the agent-to-Core bridge over a real WebSocket;
  - on Linux, a real pseudo-terminal: TTY detection, size, resize, exit code and hang-up of background jobs.
- `internal/agent` `TestTerminalsThroughAgent` runs terminals through a real enrolled agent over TLS:
  - a container exec over the signed WebSocket;
  - errors from the engine;
  - five open terminals while ordinary engine calls still succeed;
  - the `-terminal` switch, and the platform check for host shells.
- `internal/server` `TestTerminals` covers the API and WebSocket against the full server:
  - validation and roles;
  - unique names and shell selection;
  - command execution: output, exit status, shared shell state, timeouts and single-line enforcement;
  - attaching with cookies, Origin rules and API keys;
  - shared viewers, resize forwarding, detaching and reattaching with scrollback;
  - exit codes, closing, settings that close open sessions, the default shell, the idle reaper and audit records;
  - the CLI's `exec`, interactive `exec`, detach, `ssh` refusal on direct engines, list and close.
- `web/tests/terminals.mjs` (`npm run test:terminals`) tests the browser UI against the real server and an HTTPS Docker fixture:
  - opening a terminal from Containers, typing in xterm.js, and reconnecting after a reload with scrollback;
  - two administrators sharing a session, API command execution and the exit status;
  - the new-terminal dialog and disabling container terminals;
  - viewer restrictions and the 390px mobile layout.

Live acceptance (`TERM-LIVE`) still requires host shells on a real Linux agent with the drop-in, container terminals on real Docker engines through an agent and over TLS, the browser behind a TLS reverse proxy, and `wmi ssh` from Linux, macOS and Windows terminals.
