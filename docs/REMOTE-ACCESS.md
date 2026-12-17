# Remote Access

**Remote Access → Remote Connections** is one catalogue of the places you connect to: every agent-managed Server and the hosts you reach through them. Opening a connection starts a [terminal](TERMINALS.md) with your own access, and every launch is recorded in the [audit trail](AUDIT.md).

Remote Access is part of the full app. It is not offered inside [tenants](TENANCY.md).

## The catalogue

- **Servers** is an automatic folder: each agent-managed Server appears in it with its SSH connection, and leaves it when the Server is removed. These entries cannot be edited or removed.
- **Saved connections** are entries administrators add, in folders of their own (up to 8 levels deep). A saved connection either opens on a Server itself, optionally as an [SSH Login](ADDONS.md#step-ca), or reaches **a host through a Server**: the Server's agent opens the TCP connection, so Core never dials the host itself.
- **Tags** and the **search** box filter by name, Server, host, login, protocol and tag. Saved connections are also found by the global search, by the people a grant on the connection, a folder above it or one of their groups lets open them.
- **Favourites:** the star on a row adds the connection to your **Favourites**. Favourites are your own.

SSH connections can be opened today. SFTP, RDP, VNC and Telnet entries can be catalogued so the list is complete, and show why they cannot be opened yet.

The catalogue never holds a password or key. A connection to a host names an SSH [Credential](CONNECTIONS.md) in a workspace; the secret stays in the Credential, and the catalogue only shows the Credential's name.

## Opening a connection

- **Open** starts the connection in the split view below the catalogue. Up to 4 terminals show side by side, and stack on narrow screens.
- **Open In New Tab** opens the page in a new browser tab with the connection started. It hands the new tab a single-use token, valid for a minute, so only this app's own button starts a connection directly.
- A link `#Remote%20connections?connection=<id>&open=1` from anywhere else (a message, a bookmark, another site) never starts a session on its own: the page highlights the connection and asks first, naming its target. Choose **Open Connection** to start it.
- **Open In Terminals** (administrators) hands the connection to the [Terminals](TERMINALS.md) page.
- **CLI:** `wmi connections` lists your catalogue and `wmi connect <connection>` opens one; `wmi sessions` and `wmi recordings` list sessions and recordings, and `wmi recordings verify` and `wmi recordings export` check and save one. See [CLI](CLI.md#remote-connections).

**Detach** closes the view and leaves the session running; administrators find it under **Terminals**. **End Session** hangs up the shell.

## Who can open what

Opening a connection never gives more than you already have. A launch is a Server terminal on the connection's Server (`POST /api/terminals` with a `connectionId`), so everything that applies to terminals applies here too:

1. **Terminal permission:** you need execute and the **Terminal** permission on the connection's Server ([Permissions](PERMISSIONS.md#resource-permissions)), or to be an administrator.
2. **Connect access:** administrators open every connection. Everyone else needs Connect access to the connection or to a folder that holds it (folder access covers the folders below it). Connect access to the **Servers** folder covers every Server's automatic connection.
3. **Server rules:** the Server's terminal settings, security restrictions and step-up still apply.
4. **Credential use:** a connection to a host also needs use access to its Credential, whose allowed hosts and pinned host keys apply.

You only see the connections you could open: anything else is hidden, and opening it directly answers as if it did not exist. People who are not administrators do not see which Credential a connection uses. A connection opens with its own login only; a launch that asks for another is refused.

An open session ends, within the live check's interval, when you lose Connect access, the Terminal permission or use of the Credential, or when an administrator deletes the connection or changes its Server, host, port, login or Credential.

A terminal that reaches a host through a Server belongs to the person who opened it: only they and administrators (by their own role, not one a permission raised) can see it, attach to it, type into it or close it. The **attach** permission on the Server does not reach the hosts behind it.

Administrators manage Connect access with **Connect Access** on the page, or `GET/POST /api/remote/access` and `DELETE /api/remote/access/{id}`. Grants name a person or a group.

## Reaching a host through a Server

A connection to a host needs the Server's agent to allow jumps:

- Turn on **Jump Connections** in **Change Agent Options** for the server, or start the agent with `-jump` (`WMI_JUMP=true`). See [Agent setup](AGENT-SETUP.md#jump-connections).
- The **New Connection** dialog says whether the chosen server's agent allows jumps, and the catalogue notes connections whose server does not (or whose agent is too old to say).
- `-jump-ports` (`WMI_JUMP_PORTS`) lists the ports it may reach, by default only 22.
- `-jump-networks` (`WMI_JUMP_NETWORKS`) limits the addresses it may reach, for example `10.20.0.0/16,192.168.10.0/24`. Without it, jumps reach private addresses only; a public host needs a network here that names it.

The agent never reaches the server itself (loopback, its interface addresses and its Docker gateways), link-local and cloud metadata addresses or multicast through a jump, and it checks every address a host name resolves to. Core refuses the same addresses when a connection is saved: `localhost`, loopback, link-local, metadata and multicast addresses, IPv4-compatible and IPv4-translated IPv6 forms, and anything that is not a plain host name or IP address. Names, logins and tags may not hold control characters, and logins must be plain Unix user names, so nothing typed into the catalogue can become a command, an option or part of a URL.

## Sessions

**Remote Access → Remote Sessions** lists sessions: every launched connection, and other terminals while recording covers them. Administrators see all of them; everyone else sees their own and the sessions of connections they hold **Watch** access to. **Live** and **Ended** filter the list.

- **Watch** opens a live session read only: you see the recent output and what happens next, and nothing you type reaches the host. Administrators and people with Watch access can watch. Each watch is recorded in the audit trail, and it ends when your Watch access goes.
- Watchers see output **masked** like a recording, so they see what a replay would show and no more. Masking needs a little output after a secret to be sure of it, so the watch runs a moment behind the terminal: usually under half a second, and up to 10 seconds after a long word or a value that looks like the start of a secret, when nothing follows it.
- Watching has its own limits, apart from people's own terminals: up to 4 watchers on a session, 3 watches at once per person and 32 on a Core. A watcher that falls behind is disconnected and can reconnect; it never slows the session.
- **End Session** (administrators, by their own role) ends a live session at once, with an optional reason that is kept with the session and in the audit trail.
- **Replay** opens the session's recording, when there is one and you may watch it.

**Several Cores.** Each session runs on the Core that opened it, and the list shows sessions of every Core sharing the database. Requests always go to the active Core, so a session that another Core runs is listed as open with that Core's name, and it cannot be watched or ended from here; it ends when its terminal does, or when that Core stops. A session whose Core has stopped is closed within 10 minutes.

## Recording

Administrators choose what is recorded under **Session Recordings → Recording Settings** (`GET/PUT /api/remote/recording-settings`):

| Setting | Default | What it does |
|---|---|---|
| Record Sessions | Off | **On** records Remote Access sessions. **Required** records them and refuses a session that cannot be recorded; a session whose recording stops (storage full, a size or length limit, a storage error) ends. Switching to **Required** applies to sessions already open: each starts recording and says so in the terminal, or ends with a notice when it cannot be recorded. |
| Apply To Every Terminal | Off | Also records terminals opened from the **Terminals** page. |
| Record Typed Input | Off | Stores what people type as well as what the host prints. Off by default, because typed input can hold passwords. |
| Keep For (Days) | 90 | Ended recordings are removed after this, unless they are on legal hold (1 to 3650). |
| Largest Recording (MB) | 64 | A recording stops at this size (1 to 1024). |
| Longest Recording (Hours) | 12 | A recording stops after this long (1 to 72). |
| Storage For All Recordings (GB) | 20 | New recordings do not start once recordings use this much (1 to 4096). |

A saved connection can also be set to **Always Record** in its dialog. Its sessions are recorded even when recording is off, and they are refused when they cannot be. When the connection is one on a Server itself (not a host behind it), every terminal on that Server must be recorded, so the **Terminals** page cannot be used to avoid it. Nobody, administrators included, can turn recording off for a session that a setting or a connection requires, other than by changing that setting.

People in a recorded session can see it: the terminal prints `[This session is recorded]` when it opens, or when recording starts later, and the split view, the **Terminals** list and **Remote Sessions** show a **Recorded** badge.

### What recording covers

Recording covers interactive terminals: Remote Access connections, and with **Apply To Every Terminal** terminals on Servers and in containers opened from the **Terminals** page. A terminal opened without a connection is listed under its Server's own connection, so Watch access on the **Servers** folder covers it.

Other ways to run something on a Server cannot be recorded yet. While every session on a Server must be recorded (**Required** with **Apply To Every Terminal**, or an **Always Record** connection to the Server itself), Core refuses them there:

- one-off commands in a container (**Run Command**);
- Kubernetes pod shells and one-off `kubectl` commands;
- plugin consoles (on any Server, as a console may reach more than one).

Not covered by recording, and not refused: Actions, Flows, Runbooks and Procedures (each run is in the audit trail and its own run history), file transfers, Kubernetes port forwarding, and the Desktop client's local terminals.

### What is stored

- A recording is a stream of timed events: output, resizes and, when the setting is on, input. It is stored in the database in chunks, compressed and then sealed with AES-GCM under a key derived from Core's master key, bound to the recording and the chunk's position, so a chunk cannot be read, changed or moved without it showing.
- The chunks form a **hash chain**: each chunk's MAC covers the one before it. The chain's last MAC and the number of chunks are written to the audit trail when the session ends (`remote.session.end`), so removing chunks from the end, or replacing the whole recording, is caught too.
- **Secrets are masked before anything is stored or watched.** The values of the Credential a connection logs in with are replaced by `*` of the same length, and so is anything the [secret scanner](SECRET-SCANNING.md) recognises, such as access tokens, JSON Web Tokens and private keys, even when the value arrives split across several pieces of output. Core holds back the end of the output until it is sure of it: the last 512 bytes, a match still open at the end, and a word still being written, up to 32 KiB and 10 seconds. Credential values of 4 or 5 characters are masked only when they mix letters with digits or symbols, so that ordinary words are not starred everywhere.
- A sealed chunk also binds the session: its person, connection, target and start time. Changing any of them in the database makes the recording fail its check.

**What masking cannot catch.** Masking finds secrets in the text as the host printed it. It misses:

- a secret the terminal splits, such as an echoed password wrapped at the edge of the screen, or with colour or cursor codes inside it;
- a secret longer than 32 KiB, or one printed so slowly that more than 10 seconds pass inside it;
- Credential values shorter than 4 characters, and 4 or 5 character values made only of letters or only of digits;
- secrets the scanner has no pattern for and that are not the connection's Credential, such as a password in a file shown with `cat`;
- a password typed at a prompt, when **Record Typed Input** is on: input is masked the same way, so only the connection's Credential and recognised secrets are hidden.

Treat recordings as sensitive, and use Watch access and shares sparingly.
- Without a master key Core records nothing, and **Required** refuses sessions.

## Replay

**Remote Access → Session Recordings** lists the recordings you may watch, with search by connection, target or person. Open one to replay it:

- **Play**, **Pause**, **Start** and the position slider, at 0.5× to 16× speed.
- **Search Output** finds text in the output and jumps to it. **Markers** jump to resizes and to where output resumed after a pause.
- Core checks a recording as it serves it: every chunk must open and read, follow the chunk before it and agree with the session's record. The player shows one of three states:
  - **Verified:** every chunk checked out, and the audit trail agrees: the entry that started the session names the same person, connection, target and start time, and the entry that ended it holds the chain's last MAC and chunk count.
  - **Not Yet Verified:** nothing is wrong so far, but the end cannot be vouched for yet: the session is still open, or the Core recording it stopped before the session ended (shown when nothing was written for over 6 minutes).
  - **Does Not Match:** a chunk, the chain or the audit trail disagrees. The recording is not played.
- A problem found part way through a replay or download stops it with an error, so a damaged recording never looks complete. A whole download ends with the trailers `X-WMI-Recording-Chunks` and `X-WMI-Recording-Status`, which `wmi recordings export` checks before it keeps the file.
- Long recordings (over 64 chunks) play in parts: choose the **Part** above the player. Each part is checked as it loads; **Verified** comes from the check of the whole recording.
- **Download** saves the recording as an [asciicast v2](https://docs.asciinema.org/manual/asciicast/v2/) file, for audits or a player of your choice.

A recording is what a host printed, so it is treated as untrusted: it is only ever written into a terminal emulator or shown as plain text, never as a web page, and it is served with `Content-Security-Policy: sandbox` and `nosniff`. Links in it cannot be opened from the player.

Administrators also have:

- **Share:** lets one person watch a recording for 1 to 168 hours without Watch access, through **Copy Link**. Shares can be stopped early.
- **Legal Hold:** keeps a recording past retention and blocks its removal. Placing a hold needs a reason.
- **Remove Recording:** removes it for good. A recording on hold or still recording cannot be removed; the removal itself checks this again. Holding a recording that was removed in the meantime answers that it is not found.

## Watch access

Watching live sessions and replaying recordings is a right of its own, apart from Connect access. Administrators grant it in **Connect Access** by choosing **Watch Sessions and Recordings**, on a connection or a folder, to a person or a group; Watch access to the **Servers** folder covers every Server's own connection and other terminals on Servers. Connect access does not include it, and Watch access does not let anyone open a connection. You do not get Watch access to your own sessions by opening them.

Anyone without Watch access, or a share, gets the same answer for a recording or session as for one that does not exist, so they cannot learn that it does.
## Audit

Each launch writes `remote.connection.launch` with the connection, Server, protocol, host, login, the terminal it opened and its outcome. Refusals are recorded too, with the reason, including those refused before the connection is looked up, and the entry names the user the Credential logged in as. When a host cannot be reached, people who are not administrators see only that it failed; the reason is in the audit entry. The terminal itself also writes its usual `terminal.create` entry. Changes to the catalogue write `remote.connection.create`, `remote.connection.update`, `remote.connection.delete`, `remote.folder.*`, `remote.access.grant` and `remote.access.revoke`.

Sessions and recordings write:

- `remote.session.start` and `remote.session.end` (with the recording's chunk count and last MAC), `remote.session.terminate` and `remote.session.watch`.
- `remote.recording.view`, `remote.recording.export`, `remote.recording.delete` (also by retention), `remote.recording.hold`, `remote.recording.share`, `remote.recording.unshare` and `remote.recording.settings`.

A replay, download or watch that cannot be written to the audit trail is refused. A failed integrity check writes a `failure` entry.

## AI Clients

An [AI client](MCP.md#read-tools) with the **Remote Access** domain may list the connections the person may see (`read.config` on Remote connections in the [AI permission rules](AI.md#permissions)), never a credential. AI clients cannot open, change or share connections.

## API

| Operation | Route |
|---|---|
| Your catalogue | `GET /api/remote/connections` |
| Save a connection (administrators) | `POST /api/remote/connections`, `PUT /api/remote/connections/{id}` |
| Remove a connection (administrators) | `DELETE /api/remote/connections/{id}` |
| Favourite | `PUT` or `DELETE /api/remote/connections/{id}/favourite` |
| Folders (administrators) | `POST /api/remote/folders`, `PUT` and `DELETE /api/remote/folders/{id}` |
| Connect access (administrators) | `GET` and `POST /api/remote/access`, `DELETE /api/remote/access/{id}` |
| Open a connection | `POST /api/terminals` with `connectionId`, `environmentId` and `target: "server"` |
| Sessions | `GET /api/remote/sessions`, `POST /api/remote/sessions/{id}/terminate` (administrators) |
| Watch a live session | `GET /api/remote/sessions/{id}/watch` (WebSocket, `wmi.terminal.v1`) |
| Recordings | `GET /api/remote/recordings`, `GET` and `DELETE /api/remote/recordings/{id}` |
| Replay, download and check | `GET /api/remote/recordings/{id}/cast` (`?part=N` for one part of a long recording), `/export`, `/verify` (`status`: `verified`, `unverified` or `mismatch`) |
| Legal hold and shares (administrators) | `PUT /api/remote/recordings/{id}/hold`, `GET` and `POST /api/remote/recordings/{id}/shares`, `DELETE /api/remote/recordings/{id}/shares/{share}` |
| Recording settings (administrators) | `GET` and `PUT /api/remote/recording-settings` |
| Connect or Watch access | `right`: `connect` (default) or `watch` on `POST /api/remote/access` |

The full contract is in [openapi.json](openapi.json).

## Limitations

- A second person cannot type into someone else's session yet; watching is read only.
- With several Cores, a session another Core runs is listed but cannot be watched or ended from the active Core.
- RDP and VNC sessions cannot be opened yet, so only terminal sessions are recorded.
