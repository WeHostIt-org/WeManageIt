# Remote Access

**Remote Access → Remote Connections** is one catalogue of the places you connect to: every agent-managed Server and the hosts you reach through them. Opening a connection starts a [terminal](TERMINALS.md) with your own access, and every launch is recorded in the [audit trail](AUDIT.md).

Remote Access is part of the full app. It is not offered inside [tenants](TENANCY.md).

## The catalogue

- **Servers** is an automatic folder: each agent-managed Server appears in it with its SSH connection, and leaves it when the Server is removed. These entries cannot be edited or removed.
- **Saved connections** are entries administrators add, in folders of their own (up to 8 levels deep). A saved connection either opens on a Server itself, optionally as an [SSH Login](ADDONS.md#step-ca), or reaches **a host through a Server**: the Server's agent opens the TCP connection, so Core never dials the host itself.
- **Tags** and the **search** box filter by name, Server, host, login, protocol and tag. Saved connections are also found by the global search, by the people a grant on the connection, a folder above it or one of their groups lets open them.
- **Favourites:** the star on a row adds the connection to your **Favourites**. Favourites are your own.

SSH connections open as terminals, RDP and VNC connections open as desktops in the browser through the [graphical gateway](#graphical-sessions), SFTP connections open a [file browser](#files) and **Port Forward** connections open a [port forward](#port-forwards). Telnet entries can be catalogued so the list is complete, and show why they cannot be opened yet.

The catalogue never holds a password or key. A connection to a host names a [Credential](CONNECTIONS.md) in a workspace: an SSH Credential for SSH, a Remote Desktop Credential for RDP and VNC (optional for a VNC server that takes no password). The secret stays in the Credential, and the catalogue only shows the Credential's name.

Each row says what will happen before you open it:

- **Reachability:** whether the Server the connection goes through is connected now, and when its agent was last seen. A host behind the Server is only tried when you open the connection, so its own state is not shown.
- **Identity:** who the connection signs in as. A Server's own connection uses its agent's shell, normally root; an SSH Login or a Credential signs in as that user, with that user's rights. Only administrators see the Credential's name.
- **Approval**, beside **Open**: **No approval needed**, **Approval needed**, **Closed now**, or until when your approved or break-glass access lasts.

While the Server cannot be reached, **Open**, **Open in New Tab**, **Open in Terminals** and **Wake Host** are off and the row says why. The page checks again every 30 seconds.

## Opening a connection

- **Open** starts the connection in the split view below the catalogue. Up to 4 terminals show side by side, and stack on narrow screens.
- **Open in New Tab** opens the page in a new browser tab with the connection started. It hands the new tab a single-use token, valid for a minute, so only this app's own button starts a connection directly.
- A link `#Remote%20connections?connection=<id>&open=1` from anywhere else (a message, a bookmark, another site) never starts a session on its own: the page highlights the connection and asks first, naming its target. Choose **Open Connection** to start it.
- **Open in Terminals** (administrators) hands the connection to the [Terminals](TERMINALS.md) page.
- **CLI:** `wmi connections` lists your catalogue and `wmi connect <connection>` opens one; `wmi sessions` and `wmi recordings` list sessions and recordings, and `wmi recordings verify` and `wmi recordings export` check and save one. `wmi remote` ends sessions, shares typing, moves files over SFTP, forwards ports and lists Teleport sessions. See [CLI](CLI.md#remote-connections).

**Detach** closes the view and leaves the session running; administrators find it under **Terminals**. **End Session** hangs up the shell.

## Graphical sessions

RDP and VNC connections open as desktops in the browser. They run through **guacd**, the Apache Guacamole proxy, installed as an [add-on](ADDONS.md) on a Server:

1. Install the **guacd** add-on on Core's own server. It runs alone on an internal Docker network (172.31.248.0/29 by default) that publishes no port and has no way out: Core reaches guacd on its fixed address there, and guacd reaches only Core. guacd has no password of its own, so Core reaches it in the clear only when the add-on runs on Core's own server. A guacd on another server is used only with its TLS certificate pinned (step 2) and a route from Core to its network; otherwise it is refused.
2. In **Remote Connections**, choose **Graphical Gateway** (administrators), pick the add-on, and, only if you need to, set:
   - **Relay Address**: the address on Core that guacd connects to for each session, a loopback or private address. Empty uses the first address of the add-on's network.
   - **guacd Address**: the one address guacd connects from. Empty uses guacd's fixed address on its network. The relay takes nothing from any other address.
   - **TLS Fingerprint**: the SHA-256 fingerprint of guacd's certificate, when the add-on has a TLS certificate and key. Set, Core reaches guacd only over TLS with that certificate.
3. Add a **Remote Desktop** Credential under Connections, Credentials, with the desktop's user, password, domain (RDP) and its allowed hosts, and choose it on the RDP or VNC connection. A VNC connection without a Credential opens only when every access policy that covers it allows **VNC Without A Credential**: whoever reaches such a desktop uses it.

How a desktop opens:

- Opening the connection runs the same checks as a terminal: Connect access, the access policies, the Terminal permission on the connection's Server, the Server's rules, the host rules and step-up. The gateway must be ready, and an RDP connection needs its Credential.
- Core reads the Credential as the person opening it (they need use access to it), checks the desktop against its allowed hosts, and gives it to guacd only. **The password never reaches the browser**, the logs or the recording.
- guacd is not told the desktop's address. It is told a one-time relay on Core: a port that takes one connection, from guacd's address only, while the handshake runs (at most 30 seconds, and 10 seconds once guacd is ready), then goes on through the connection's Server's agent to the desktop, like an SSH jump. A connection from any other address is closed without using up the one. So the agent's jump rules, the host rules (no cloud metadata addresses, no loopback) and the outbound rules apply, and guacd itself only needs to reach Core.
- RDP security is set per connection. **NLA** (the default) checks the Credential before the desktop shows anything; **TLS Only** is for desktops without NLA. The desktop's certificate is checked by guacd: **Verify** (the default) accepts only a certificate guacd trusts for the relay address, which few desktops have; **Pin Fingerprints** accepts only certificates with the SHA-256 fingerprints you enter; **Trust on First Use, Then Pin** has Core read the certificate through the agent the first time and pin it (`remote.connection.certificate.pin`); **Ignore** checks nothing, needs an administrator, and is audited when set (`remote.connection.certificate.ignore`) and for each session (`remote.session.certificate.ignored`).
- A desktop that redirects guacd to another server (RDP server redirection) is not followed anywhere useful: guacd has no setting to refuse it, but FreeRDP's reconnection goes to the relay's port, which takes one connection only, and guacd's network reaches nothing but Core's server. This was checked against the guacd 1.6.0 source (it has no redirection handling of its own; FreeRDP follows redirections itself), not on a live desktop.
- Core sits between guacd and the browser and reads every instruction both ways, with limits on size (16 KiB per instruction, 128 elements). Stream numbers must be 0 to 63, written plainly, and a stream still open cannot be opened again. Drawing, mouse and keyboard pass. The clipboard, files, a mapped drive and sound pass only as the access policies allow, within their limits; a refused copy or file is answered with a refusal, never passed. Requests for a password, microphones, pipes and anything unknown are dropped. Error texts from guacd are replaced with fixed ones.
- The browser holds at most 64 streams and 64 MiB of them at once, reads each image's size before decoding it (at most 4096 by 4096 pixels), and keeps all its canvases within 64 million pixels.
- A desktop shows in the tab that opened it, once: the first tab claims it, and a second one at the same moment is refused. Closing the tab, leaving the page or losing the connection ends the session; open the connection again to continue. It cannot be attached from the Terminals page or the CLI.
- In the desktop, **Ctrl+Alt+Shift** gives the keyboard back to the page. **Clipboard and Files** shows text the desktop copied (copy it with **Copy Text**), sends text to the desktop's clipboard, sends a file, and lists files the desktop sent: nothing downloads by itself, each waits for **Save**. Each part of an upload waits for the desktop's answer, so several uploads can run at once and a refusal stops one at once.
- Each clipboard copy and file writes `remote.session.clipboard` or `remote.session.file` with its direction, size and cleaned file name, never its content: once when it starts (`started`), and again when it ends, is refused or is cut short (`success` or `failure` with the reason). Entries still open when the session ends are written as cut short before the session closes.
- An upload over the size limit is stopped, not finished: guacd is never told it ended. What arrived before the limit may remain in the session's drive folder until that folder is removed.
- Sessions end like terminals: when access goes, outside the policy hours, at the longest session or idle limits, when the connection changes, or when an administrator ends it. A policy change that takes away a right the session opened with (the clipboard, files, a smaller limit, the drive, sound or resizing) ends the session.
- The mapped drive lives in guacd's memory (`/tmp`, emptied when guacd restarts). Each session has its own folder there, named for the session and the latest time it can end (its longest session limit, or 12 hours). The add-on removes folders whose time has passed, and any folder over its **Drive Limit** (256 MB by default), every 30 seconds. A folder stays until then after its session ends early.
Recording a desktop keeps what the screen showed: the drawing only. Clipboard text, files, sound and typed keys are never recorded, whatever **Record Typed Input** says. Recordings are sealed, hash chained and kept like terminal recordings, and replay in the browser on the same display, with the same controls. Graphical recordings are larger than terminal ones: the size limit stops a long one, and a session that must be recorded then ends.
### Helping somebody at their computer

[Remote assistance](DEVICES.md#remote-assistance) of Devices uses the same gateway and [recording](#recording), with other rules: the person at the computer agrees first, only the person who asked opens the screen, and nobody watches the session. It is no connection in the catalogue and needs no Credential.

## Files

An **SFTP** connection reaches a host through a Server with an SSH Credential, like an SSH connection, and opens a **file browser** in the split view instead of a terminal. It goes through the same Connect access, access policies, approval, hours, recording, limits and live checks as a terminal, and ends the same way.

- **Browse:** the browser starts in the login's home folder. **Up**, a folder name or a typed path moves around; up to 1,000 entries show, folders first. Names come from the host and are shown as text only.
- **Download** and **Upload** need **Allow File Transfer** in the access policies, within its **Largest File (MB)**; without it the browser is read only. An upload refuses a file that exists; a file over the limit or cut short is removed again. The CLI's `--overwrite` writes to a temporary name beside the file and replaces the file only once the upload arrived whole, so a failed overwrite leaves the file as it was. **New Folder** needs the same right.
- **A server's own desktop**: an RDP connection to a Windows server itself goes through its agent's own port 3389, which its option **Remote Desktop** allows. See [Windows](WINDOWS.md#remote-desktop).
- **Blocked File Types** in a policy refuse transfers of those extensions both ways (every policy's list counts). Names are compared the way a Windows host or a browser saving the file reads them: in lower case, without trailing dots and spaces and cut at a `:`, and every part after a dot counts (`report.tar.gz` matches both `gz` and `tar.gz`). Names that end in a dot or a space, or hold a `:`, are refused for every transfer.
- **Scan Files for Malware** in a policy sends each download to the installation's malware scanner (the one [Docs](DOCS-WORKSPACE.md) uses) before it leaves Core. A file the scanner flags or cannot scan is refused, and so is every download while no scanner is set up. A file larger than the scanner checks (its limit in MB, set in Docs) is refused before any of it is read, so Core never holds more than that. A download given up while it waits for the scanner is recorded in the audit trail too. Uploads are not scanned.
- **Audit:** each transfer writes `remote.session.file` with the direction, path, size and SHA-256, and refusals with the reason; a new folder writes `remote.session.folder`.
- **Recording:** a files session records its activity log, every folder listed and every file moved with its size and SHA-256, never the files. **Required** recording keeps the log like a terminal's output.

From the CLI, `wmi remote files <connection> ls [PATH]`, `get <PATH> [-o FILE]`, `put <FILE> <PATH> [--overwrite]` and `mkdir <PATH>` each open a files session, use it and close it.

## Port forwards

A **Port Forward** connection names a host and port that a Server can reach. Opening it lets the person who opened it, and only them, connect a program on their own computer (a database client, for example) to that port through Core and the Server's agent.

- **Always approved:** a port forward needs an approved [access request](#access-requests) every time, also for people with standing Connect access and for administrators. The request is temporary, and the forward ends when it ends or is revoked. Break-glass, where a policy allows it, opens one too.
- **Only the requester:** each connection of the forward is a WebSocket (`wmi.forward.v1`) to Core from the person who opened it; Core refuses anyone else as if the forward did not exist. Up to 8 connections at once.
- **Same rules:** every connection goes through the agent's jump rules and the host rules (no cloud metadata or loopback addresses), and the forward follows the access policies' hours, limits and live checks.
- **Not recorded:** a forward carries the program's own traffic, which Core cannot record. A connection or policy that requires recording refuses forwards, and a forward already open ends at the next live check when a policy starts requiring it.
- **Each connection** ends when the program or Core closes it, and frees its place among the 8 at once. The session's log (each connection opened and closed, with its byte counts) is recorded and audited like any launch.
- **Use it from the CLI:** a browser cannot listen for a program, so **Open** shows the command: `wmi remote forward <connection> --listen 127.0.0.1:PORT`. The CLI listens on a loopback IP address only (`127.0.0.1` or `[::1]`, not a name).
- **Approvers see the port:** the Approval for a port forward names the host and port it reaches, and the approval counts for that port only.

## Typing together

The person who opens a terminal session from a connection can let others type in it: **Remote Sessions â†’ Share Typing** on their live session.

- The other person needs **Watch** access to the connection and must be able to open it now themselves, and every access policy that covers either of them must have **Allow Shared Typing** (off by default). Up to three people.
- They join through **Join and Type** on Remote Sessions; their right is checked when they join and with every key they send, and they type only there (also administrators: attaching from the Terminals page stays read only). Everyone in the session sees a line when someone may start or stops typing, and Remote Sessions lists who may type. Only the owner's window sets the terminal size.
- The recording marks who typed whenever the person typing changes (a marker in the replay's list of places), and command rules apply to each person's own line.
- The owner takes typing back at once with **Stop Typing**; administrators can too. Typing also ends when the person loses Watch access, can no longer open the connection, or a policy stops allowing shared typing.
- Desktops and service sessions (files, forwards) cannot be shared for typing.
- Audit: `remote.session.typist.add` and `remote.session.typist.remove`.

## Command rules

An access policy can hold up to 50 **command rules**, each an RE2 pattern (up to 300 characters) with an action, checked against each line typed at a shell prompt in a terminal session the policy covers. A line is checked when its Enter is typed, and only when the terminal showed (echoed) what was typed: a line typed at a prompt that does not echo, such as a password for `sudo`, `ssh` or a database client, is never checked, refused or stored, and its Enter goes through. A line pasted with its Enter waits a moment for the echo.

- **Deny** stops a matching line: Core sends Ctrl+C instead of its Enter, the session says the policy refused it, and the audit trail gets `remote.session.command` with outcome `denied`.
- **Alert** lets the line run and writes `remote.session.command` with outcome `alert`.
- **Allow** lists: when a policy has allow rules, a line must match one of them; with several such policies, it must match one in each.

Lines in the audit entry are masked like the recording. Command rules follow the policies as they change in open sessions, and also hold terminals on a Server opened from the Terminals page; a command sent through the API is checked line by line, and a deny on any line refuses it.

**They are a guard rail, not a security boundary.** Core sees typed keys, not what the shell runs:

- **Allow lists can** keep people to the commands they are meant to type at a prompt, and make a slip (a command typed on the wrong Server) stop before it runs.
- **Allow lists cannot** stop a person who means to get round them: anything typed where the terminal does not echo (after `stty -echo`, in a password prompt), run by a script, an alias or a function, recalled from history, completed with Tab, or typed inside a program such as an editor or a database client is not checked against them. `true; rm -rf /tmp/x` is one line, checked as a whole.
- **Deny and alert rules** see the same lines, so a determined person can avoid them the same ways.
## Who can open what

Opening a connection never gives more than you already have. A launch is a Server terminal on the connection's Server (`POST /api/terminals` with a `connectionId`), so everything that applies to terminals applies here too:

1. **Terminal permission:** you need execute and the **Terminal** permission on the connection's Server ([Permissions](PERMISSIONS.md#resource-permissions)), or to be an administrator.
2. **Connect access:** administrators open every connection. Everyone else needs Connect access to the connection or to a folder that holds it (folder access covers the folders below it). Connect access to the **Servers** folder covers every Server's automatic connection.
3. **Server rules:** the Server's terminal settings, security restrictions and step-up still apply.
4. **Credential use:** a connection to a host also needs use access to its Credential, whose allowed hosts and pinned host keys apply.
5. **Access policies:** [access policies](#access-policies) can narrow this further: hours, protocols, an approved access request, recording, a recent sign-in and session limits. An approved [access request](#access-requests) stands in for Connect access while it lasts.

You only see the connections you could open: anything else is hidden, and opening it directly answers as if it did not exist. People who are not administrators do not see which Credential a connection uses. A connection opens with its own login only; a launch that asks for another is refused.

An open session ends, within the live check's interval, when you lose Connect access, the Terminal permission or use of the Credential, when an access request ends or a policy's hours close, or when an administrator deletes the connection or changes its Server, host, port, login or Credential.

A terminal that reaches a host through a Server belongs to the person who opened it: only they and administrators (by their own role, not one a permission raised) can see it, attach to it, type into it or close it. The **attach** permission on the Server does not reach the hosts behind it.

Administrators manage Connect access with **Connect Access** on the page, or `GET/POST /api/remote/access` and `DELETE /api/remote/access/{id}`. Grants name a person or a group.

## Reaching a host through a Server

A connection to a host needs the Server's agent to allow jumps:

- Turn on **Jump Connections** in **Change Agent Options** for the server, or start the agent with `-jump` (`WMI_JUMP=true`). See [Agent setup](AGENT-SETUP.md#jump-connections).
- The **New Connection** dialog says whether the chosen server's agent allows jumps, and the catalogue notes connections whose server does not (or whose agent is too old to say).
- `-jump-ports` (`WMI_JUMP_PORTS`) lists the ports it may reach, by default only 22.
- `-jump-networks` (`WMI_JUMP_NETWORKS`) limits the addresses it may reach, for example `10.20.0.0/16,192.168.10.0/24`. Without it, jumps reach private addresses only; a public host needs a network here that names it.

The agent never reaches the server itself (loopback, its interface addresses and its Docker gateways), link-local and cloud metadata addresses or multicast through a jump, and it checks every address a host name resolves to. Core refuses the same addresses when a connection is saved: `localhost`, loopback, link-local, metadata and multicast addresses, IPv4-compatible and IPv4-translated IPv6 forms, and anything that is not a plain host name or IP address. Names, logins and tags may not hold control characters, and logins must be plain Unix user names, so nothing typed into the catalogue can become a command, an option or part of a URL.

## Wake On LAN

A connection to a host behind a Server can wake that host when it is asleep or off:

- An administrator enters the host's **Wake-On-LAN MAC Address** in the connection (six pairs of hex digits, such as `00:11:22:aa:bb:cc`). Only a host's own address is accepted: multicast, broadcast and all-zero addresses are refused, and a connection to the Server itself takes none.
- **Wake Host** in the connection's menu (or `wmi remote wake <connection>`) asks the Server's agent to send a magic packet for that address. It needs what opening the connection needs at that moment: Connect access or an approved access request, the policies' hours and a recent sign-in where a policy asks for one. A connection you cannot see is not found.
- The agent needs **Jump Connections** (`-jump`), like any connection to a host behind it. It sends the packet to UDP port 9 on the broadcast address of each private IPv4 network it is on, and to `255.255.255.255`; Core cannot name any other address, so the packet never leaves the Server's own networks. The host must be on one of those networks, with Wake-on-LAN turned on in its firmware and network card.
- One Wake per connection every 30 seconds, and at most 10 a minute through one server's agent over all its connections. Each Wake is audited as `remote.connection.wake` with the networks the packet went to.
- The packet is sent without an answer: open the connection once the host has had time to start.

## Sessions

**Remote Access → Remote Sessions** lists sessions: every launched connection, and other terminals while recording covers them. Administrators see all of them; everyone else sees their own and the sessions of connections they hold **Watch** access to. **Live** and **Ended** filter the list.

- **Watch** opens a live session read only: you see the recent output and what happens next, and nothing you type reaches the host. Administrators and people with Watch access can watch. Each watch is recorded in the audit trail, and it ends when your Watch access goes. When the session's owner lets you type, the button reads **Join and Type** (see [Typing together](#typing-together)).
- **Watching a desktop** (RDP and VNC) joins the running desktop at the graphical gateway as a read-only viewer: guacd sends the whole screen first, then what changes, and its read-only setting ignores the watcher's keyboard and mouse. Core passes nothing from the watcher's page but frame acknowledgements, and a watcher gets no clipboard, files or sound, whatever the owner may use. No Credential is sent for a watcher. A gateway that does not offer the read-only setting is not joined: the watch is refused. The watch ends with the session, and the same watch limits (4 watchers a session, 3 per person, 32 a Core) and audit apply.
- **Teleport sessions** (administrators of the main organisation): when [Teleport](TELEPORT.md) clusters are connected, their sessions from the clusters' audit logs are listed below Core's own, with **Open in Teleport** for the recording. Teleport applies its own access, recording and limits to them; Core does not import Teleport recordings, which are in Teleport's own format.
- Watchers see output **masked** like a recording, so they see what a replay would show and no more. Masking needs a little output after a secret to be sure of it, so the watch runs a moment behind the terminal: usually under half a second, and up to 10 seconds after a long word or a value that looks like the start of a secret, when nothing follows it.
- Watching has its own limits, apart from people's own terminals, for terminals and desktops alike: up to 4 watchers on a session, 3 watches at once per person and 32 on a Core. A watcher that falls behind is disconnected and can reconnect; it never slows the session.
- **End Session** (administrators, by their own role) ends a live session at once, with an optional reason that is kept with the session and in the audit trail.
- **Replay** opens the session's recording, when there is one and you may watch it.

**Several Cores.** Each session runs on the Core that opened it, and the list shows sessions of every Core sharing the database. Requests always go to the active Core, so a session that another Core runs is listed as open with that Core's name, and it cannot be watched or ended from here; it ends when its terminal does, or when that Core stops. A session whose Core has stopped is closed within 10 minutes.

## Recording

Administrators choose what is recorded under **Session Recordings → Recording Settings** (`GET/PUT /api/remote/recording-settings`):

| Setting | Default | What it does |
|---|---|---|
| Record Sessions | Off | **On** records Remote Access sessions. **Required** records them and refuses a session that cannot be recorded; a session whose recording stops (storage full, a size or length limit, a storage error) ends. Switching to **Required** applies to sessions already open: each starts recording and says so in the terminal, or ends with a notice when it cannot be recorded. |
| Apply to Every Terminal | Off | Also records terminals opened from the **Terminals** page. |
| Record Typed Input | Off | Stores what people type as well as what the host prints. Off by default, because typed input can hold passwords. |
| Keep For (Days) | 90 | Ended recordings are removed after this, unless they are on legal hold (1 to 3650). |
| Largest Recording (MB) | 64 | A recording stops at this size (1 to 1024). |
| Longest Recording (Hours) | 12 | A recording stops after this long (1 to 72). |
| Storage for All Recordings (GB) | 20 | New recordings do not start once recordings use this much (1 to 4096). |

A saved connection can also be set to **Always Record** in its dialog. Its sessions are recorded even when recording is off, and they are refused when they cannot be. When the connection is one on a Server itself (not a host behind it), every terminal on that Server must be recorded, so the **Terminals** page cannot be used to avoid it. Nobody, administrators included, can turn recording off for a session that a setting or a connection requires, other than by changing that setting.

People in a recorded session can see it: the terminal prints `[This session is recorded]` when it opens, or when recording starts later, and the split view, the **Terminals** list and **Remote Sessions** show a **Recorded** badge.

### What recording covers

Recording covers interactive terminals: Remote Access connections, and with **Apply to Every Terminal** terminals on Servers and in containers opened from the **Terminals** page. A terminal opened without a connection is listed under its Server's own connection, so Watch access on the **Servers** folder covers it.

Other ways to run something on a Server cannot be recorded yet. While every session on a Server must be recorded (**Required** with **Apply to Every Terminal**, or an **Always Record** connection to the Server itself), Core refuses them there:

- one-off commands in a container (**Run Command**);
- Kubernetes pod shells and one-off `kubectl` commands;
- plugin consoles (on any Server, as a console may reach more than one).

Not covered by recording, and not refused: Actions, Flows, Runbooks and Procedures (each run is in the audit trail and its own run history), file transfers, Kubernetes port forwarding, and the Desktop client's local terminals.

### What is stored

- A recording is a stream of timed events: output, resizes and, when the setting is on, input. It is stored in the database in chunks, compressed and then sealed with AES-GCM under a key derived from Core's master key, bound to the recording and the chunk's position, so a chunk cannot be read, changed or moved without it showing.
- The chunks form a **hash chain**: each chunk's MAC covers the one before it. The chain's last MAC and the number of chunks are written to the audit trail when the session ends (`remote.session.end`), so removing chunks from the end, or replacing the whole recording, is caught too.
- When the [master key](MASTER-KEY.md) is replaced, recordings are sealed again and the chain is made again. An entry `remote.recording.rekey` in the audit trail ties the new last MAC to the old one, so the check still reaches the end of the session. A recording that did not match before still does not.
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
## Access policies

**Remote Access → Access Policies** (administrators) narrows who may open which connections, when, how and with which controls. A policy never gives access on its own: people still need Connect access (or an approved access request) and the Terminal permission on the connection's Server, as described in [Who can open what](#who-can-open-what).

A policy has:

| Part | What it does |
|---|---|
| **Applies To** | The people and groups it names (the Everyone group included). Administrators are covered when a policy names them or a group they are in. |
| **Connections, Folders, Tags** | Which connections it covers. A folder covers the folders below it, and the **Servers** folder covers every Server's own connection. All three empty covers every connection. |
| **When** | Days of the week with a start and end time in a time zone. An end before the start runs past midnight; the same start and end means the whole day. No days means any time. Outside these hours the connections cannot be opened, and open sessions end within 30 seconds of the window closing. |
| **Protocols** | The protocols it allows; none ticked allows every protocol. |
| **Allow Clipboard**, **Allow File Transfer** | Separate rights, off by default, each with a size limit (up to 1024 KB and 10240 MB). They apply to [graphical sessions](#graphical-sessions); terminal sessions have no clipboard or file channel, and text pasted into a terminal is typed input. |
| **Map a Drive (RDP)**, **Play the Desktop's Sound**, **Keep the Desktop Size Fixed** | For graphical sessions, off by default. A mapped drive needs file transfer too. Without a fixed size the desktop follows the browser window. |
| **Approval Required** | The people it names open the covered connections only with an approved [access request](#access-requests), standing Connect access or not. **This can widen access:** when the policy names a person or group directly (not only through Everyone) and chooses connections, folders or tags, those people see the connections it covers and may ask for them without Connect access, and an approval opens them. **Approver Groups** are chosen from the groups of the approval workspace (stored by ID, so renaming a group keeps it); none leaves approval to administrators. |
| **Allow Break-Glass** | **This widens access:** the people it names directly may open the covered connections at once in an emergency, also without Connect access. It cannot be saved for the Everyone group or without connections, folders or tags. See [Break-glass](#break-glass). |
| **Recording Required** | Sessions are recorded, and refused when they cannot be, like a connection set to **Always Record**. Switching it on applies to sessions already open. |
| **Recent Sign-In Required** | Opening a covered connection asks for a recent sign-in (step-up). |
| **Longest Session (Minutes)** | Sessions end after this long (0 is no limit). |
| **End After Idle (Minutes)** | Sessions end when nothing is typed for this long (0 is no limit). |
| **Blocked File Types**, **Scan Files for Malware** | For [SFTP files](#files), with file transfer: extensions refused, and a malware scan before each download. |
| **Allow Shared Typing** | Owners of terminal sessions may let others type ([Typing together](#typing-together)). Off by default; every policy must allow it. |
| **Command Rules** | Allow, deny and alert patterns for typed lines ([Command rules](#command-rules)). |
| **Open During These Windows** | [Change Calendar](CHANGE-CALENDAR.md) freeze windows during which the covered connections open, together with the days and hours above when set. A window that is switched off or removed closes them. |
| **Close Connections During Change Freezes** | While a freeze in block, approval or defer mode covers the connection's Server, the connections do not open and open sessions end at the next live check. On a Server's own connection this holds every way onto the Server: terminals from the Terminals page, the CLI, the desktop app and API keys, and container and pod terminals. Only break-glass passes. When the Change Calendar cannot answer, the connections stay closed. |

When several policies cover the same person and connection, each control takes its strictest value: every policy's hours must be open, every policy's protocols must allow it, recording, step-up and approval apply when any policy asks, the shortest limits win, the clipboard, file transfer, a mapped drive and sound stay off unless every policy allows them (with the smallest limit), and the size is fixed when any policy fixes it. Shared typing needs every policy to allow it, blocked file types add up, a malware scan applies when any policy asks, every policy's change windows must be on, and change freezes close the connections when any policy asks. Break-glass is allowed when any policy that names the person directly and chooses what it covers allows it. When several policies ask for approval from different approvers, each set of approvers must approve: a request opens one Approval per distinct set (a policy without approver groups counts as the administrators' set), and it is approved only when all of them are. A policy that is switched off does nothing.

The policies list shows a policy that names something that no longer exists: a person or group, an approver group, a connection or a folder. A policy with a missing approver group refuses the requests it covers until it is fixed; it never falls back to other approvers.

### Terminals on a Server

A policy that covers a Server's own connection (through the connection, the **Servers** folder or the Server's tags) holds every terminal on that Server, however it is opened: the Terminals page, the CLI, the desktop app, API keys, AI assistant tools, the agent shell, SSH logins and container and pod terminals. They are judged as that connection with every control: hours, protocol, approval, recent sign-in, recording, longest session and idle time. A refused terminal on the Terminals page offers **Request Access**, which asks for the Server's own connection; an approved request then opens terminals on the Server too.

One-off container and pod commands, Kubernetes exec consoles and plugin consoles cannot keep these controls, so they are refused on a Server whose policies set hours, Change Calendar windows, change freezes, approval, recording, a recent sign-in or session limits.

Not covered: environments that are not agent-managed (a Docker engine reached directly, or a Kubernetes cluster reached through its API without a Server) have no Server connection, so access policies do not apply to their terminals; their terminal rules and recording settings still do.

### Changes that move a connection out of a policy

Moving or copying a connection to another folder, removing a tag from it or from its Server, or changing its Server can take it out of a policy, and with it the policy's controls. These changes are audited (`remote.connection.update`, and the Server's own change entries), and an approved request stops counting as soon as the connection it was approved for changes (see [Access requests](#access-requests)).

### When access cannot be checked

If the database does not answer when your groups or policies are read, the launch is refused. For open sessions, the live check gives each session its own 10-second limit and keeps a session that was fine through two passes it could not check; on the third it ends the session. A slow pass never ends sessions whose access was confirmed.

The session limits are checked every 5 seconds and follow a changed policy in open sessions; the longest session is counted on a clock that a change of the system time does not move. The live check that ends sessions whose access went runs every 30 seconds.

## Access requests

**Remote Access → Access Requests** lists the access you asked for and your break-glass uses; administrators can show everyone's.

- On **Remote Connections**, a connection that needs approval shows **Request Access** instead of **Open**. Give a reason (10 to 500 characters) and choose how long. The request opens one Approval per set of approvers in the approval workspace, answered by the policies' approver groups or by administrators, never by the person asking. Answering asks the approver for a recent sign-in. If an answer cannot be applied at once it is tried again, and a sweep every 30 seconds applies any left over.
- An approval is for what was asked: the connection's Server, host, port, login, Credential and protocol, and the minutes. When the last approver answers, the request is judged again; if the connection changed or no policy asks for approval of it any more, the request ends as **Failed** with the reason. A connection changed after approval no longer opens with it, and sessions it opened end at the next live check.
- Once approved, you can open the connection for the minutes you asked, counted from the approval. When the time is up, sessions it opened end within 5 seconds, and new launches are refused.
- **Cancel Request** withdraws a request that waits (administrators can cancel anyone's); **End Access** gives access back early. Administrators can **Revoke Access**; sessions it allowed end at once on this Core and within 30 seconds on others. A revocation that comes while a session is opening ends it too.
- A request no one answers expires after **Requests Wait (Hours)**. You can have up to 5 requests waiting; requests sent at once are counted together, so the limit holds.
- An approved request does not lift the policy's hours, protocols or recording: only break-glass passes the hours.

Administrators set requests up under **Access Policies → Access Settings**:

| Setting | Default | What it does |
|---|---|---|
| Approval Workspace | None | The workspace whose Approvals answer requests. Requests are refused until one is chosen. |
| Longest Request (Minutes) | 240 | The longest a request may ask for (5 to 1440). |
| Requests Wait (Hours) | 24 | How long a request waits for an answer (1 to 168). |
| Break-Glass Lasts (Minutes) | 60 | How long break-glass access lasts (5 to 480). |
| Review Standing Access Every (Days) | 90 | When standing access is due for review, and unused (7 to 365). |

## Break-glass

Break-glass is emergency access without waiting for approval. It needs a recent sign-in in a browser or the desktop app: API keys and AI clients cannot use it, and the CLI points you to the browser. Where a policy allows it, **Break Glass** in the connection's menu asks for a reason of at least 20 characters and opens the connection at once for **Break-Glass Lasts (Minutes)**, inside or outside the policy's hours. Each use:

- writes `remote.breakglass` to the audit trail; break-glass that cannot be audited is refused;
- raises a critical `remote_break_glass` alert, delivered through your [notification routes](ALERTS.md) like any critical alert, and linked to **Access Requests**. The use is saved with its audit entry in one transaction and stays in an outbox until the alert is sent; a sweep every 30 seconds sends any alert that could not be sent at once (for up to 7 days);
- waits for a review: an administrator other than the person who used it reads the reason, replays the sessions and chooses **Review** with a note (`remote.breakglass.review`).

Break-glass does not pass recording, the Terminal permission, the Server's own rules or a protocol a policy does not allow. Each person may use it 3 times a day, also when several uses are sent at once.

## Access reviews

**Remote Access → Access Reviews** (administrators) lists every standing Connect and Watch grant with when it was last confirmed and, for Connect access, last used to open a connection. **Due for Review** shows grants nobody confirmed within the review period; **Unused** shows Connect grants older than the period that opened nothing in it. Use is counted only when the grant was the reason for access (not an administrator's role or an access request), and terminals opened on a Server from the Terminals page count as a use of Connect access to the Server's own connection. A grant is never called unused for the time before use was recorded: grants that existed before this version count from its upgrade. **Keep Access** confirms a grant (`remote.access.review`); **Revoke** removes it. Break-glass uses waiting for a review are counted at the top.

## Audit

Each launch writes `remote.connection.launch` with the connection, Server, protocol, host, login, the terminal it opened and its outcome. Refusals are recorded too, with the reason, including those refused before the connection is looked up, and the entry names the user the Credential logged in as. When a host cannot be reached, people who are not administrators see only that it failed; the reason is in the audit entry. The terminal itself also writes its usual `terminal.create` entry. Changes to the catalogue write `remote.connection.create`, `remote.connection.update`, `remote.connection.delete`, `remote.folder.*`, `remote.access.grant` and `remote.access.revoke`; a [Wake](#wake-on-lan) writes `remote.connection.wake`.

Sessions and recordings write:

- `remote.session.start` and `remote.session.end` (with the recording's chunk count and last MAC), `remote.session.terminate` and `remote.session.watch`.
- `remote.session.clipboard` and `remote.session.file` for each clipboard copy and file of a graphical session, and `remote.gateway.settings` for the graphical gateway.
- `remote.session.file` (with path, size and SHA-256) and `remote.session.folder` for SFTP files; `remote.session.typist.add` and `remote.session.typist.remove` for shared typing; `remote.session.command` for denied and alert lines.
- `remote.recording.view`, `remote.recording.export`, `remote.recording.delete` (also by retention), `remote.recording.hold`, `remote.recording.share`, `remote.recording.unshare` and `remote.recording.settings`.

Access policies and requests write:

- `remote.policy.create`, `remote.policy.update`, `remote.policy.delete` and `remote.access.settings`.
- `remote.request.create`, `remote.request.approve`, `remote.request.reject`, `remote.request.cancel` and `remote.request.revoke`; `remote.breakglass` and `remote.breakglass.review`; `remote.access.review`.
- A launch an access request allowed names it (`request`) and the policies that applied (`policies`) in `remote.connection.launch`.

A replay, download or watch that cannot be written to the audit trail is refused. A failed integrity check writes a `failure` entry.

## AI Clients

An [AI client](MCP.md#read-tools) with the **Remote Access** domain may list the connections the person may see (`read.config` on Remote connections in the [AI permission rules](AI.md#permissions)), never a credential, list sessions (`wmi_remote_list_sessions`, `read.personal` on Remote sessions) and the person's access requests (`wmi_remote_list_requests`), and ask for access with `wmi_remote_request_access` (`act` on Access requests): the person approves the tool call, then the request waits for its approvers as usual; it is never break-glass.

AI clients cannot open, change or share connections, and never open or join a session: they cannot watch, type, move files, forward ports, end sessions, or read a recording's content or shares (they may list recordings and check one). No setting enables this.

## API

| Operation | Route |
|---|---|
| Your catalogue | `GET /api/remote/connections` |
| Save a connection (administrators) | `POST /api/remote/connections`, `PUT /api/remote/connections/{id}` |
| Remove a connection (administrators) | `DELETE /api/remote/connections/{id}` |
| Favourite | `PUT` or `DELETE /api/remote/connections/{id}/favourite` |
| Wake a connection's host | `POST /api/remote/connections/{id}/wake` |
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
| Access policies (administrators) | `GET` and `POST /api/remote/policies`, `PUT` and `DELETE /api/remote/policies/{id}` |
| Access settings (administrators) | `GET` and `PUT /api/remote/access-settings` |
| Access requests | `GET` and `POST /api/remote/requests` (`breakGlass: true` for break-glass, `?scope=all` for administrators), `POST /api/remote/requests/{id}/cancel`, `/revoke` and `/review` (administrators) |
| Access reviews (administrators) | `GET /api/remote/reviews`, `POST /api/remote/access/{id}/review` |
| Graphical gateway (administrators) | `GET` and `PUT /api/remote/gateway` |
| Shared typing | `POST /api/remote/sessions/{id}/typists` (`userId`), `DELETE /api/remote/sessions/{id}/typists/{user}` |
| SFTP files | `GET /api/remote/files/{terminal}` (`?path=`), `GET .../download?path=`, `PUT .../upload?path=` (raw body, `&overwrite=true`), `POST .../folders` |
| Port forward | `GET /api/remote/forwards/{terminal}/connect` (WebSocket, `wmi.forward.v1`, binary frames) |
| Teleport sessions (platform administrators) | `GET /api/remote/teleport-sessions` |
| Change Calendar windows for policies (administrators) | `GET /api/remote/change-windows` |
| Open a desktop | `POST /api/terminals` with `connectionId`, `environmentId`, `target: "server"`, and `width` and `height` in pixels; then `GET /api/terminals/{id}/attach` (WebSocket, `wmi.terminal.v1`) carries Guacamole instructions as binary frames |

The full contract is in [openapi.json](openapi.json).

## Limitations

- Shared typing covers terminal sessions; desktops cannot be shared, and a person who may type cannot change the terminal size.
- Command rules see typed keys only (see [Command rules](#command-rules)).
- Port forwards run from the CLI; the browser cannot carry them, and the desktop app does not yet.
- Teleport recordings replay in Teleport; Core lists Teleport sessions but does not import their recordings.
- Wake-on-LAN wakes hosts behind a Server only, not a Server itself (its agent is not running while it sleeps), and only on IPv4 networks. Sending the packet was tested against a stand-in for the network; waking a real machine has not been checked yet.
- With several Cores, a session another Core runs is listed but cannot be watched or ended from the active Core.
- Only one tab controls a desktop: it cannot be shared for typing, reattached or handed to another person; others can only watch it. Watching a desktop was tested against a stand-in for guacd; joining a real guacd read only has not been checked yet.
- Through the relay, guacd sees the desktop's certificate under the relay's address, so **Verify** fails for most desktops: pin their certificates or trust them on first use.
- The guacd add-on's own outbound traffic is limited by its internal network only: other processes on Core's server can reach guacd's address, and services on Core's server that listen on every address are reachable from guacd through the network's gateway. Firewall them if that matters.
- Several monitors are not supported: a desktop is one screen. The gateway, guacd 1.6.0, has no setting or instruction for more than one RDP monitor, so this waits for a guacd release that has one.
- Port forwards for web admin pages do not open in a browser tab: Core would have to serve the forwarded page under its own address, where the page's scripts could act with your WeManageIt sign-in. Use `wmi remote forward` and open the page from your own computer.
- The browser draws the common Guacamole instructions (images, rectangles, copies and the cursor); rare drawing such as arcs and gradients is left out.
- Each part of a long desktop recording replays from a blank screen until the desktop redraws it.
- Terminal sessions have no clipboard or file channel, so the clipboard and file transfer rights apply to graphical sessions only.
- The desktop app and the CLI do not show desktops yet.
- Search lists only the connections you may open with standing Connect access, not those you may request.
- Access policies do not apply to environments that are not agent-managed (see [Terminals on a Server](#terminals-on-a-server)).
- Approved requests and break-glass uses from before this version carry no record of what was approved, so they no longer count; ask again.
