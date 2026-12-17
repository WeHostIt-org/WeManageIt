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
- **CLI:** `wmi connections` lists your catalogue and `wmi connect <connection>` opens one; see [CLI](CLI.md#remote-connections).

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

## Audit

Each launch writes `remote.connection.launch` with the connection, Server, protocol, host, login, the terminal it opened and its outcome. Refusals are recorded too, with the reason, including those refused before the connection is looked up, and the entry names the user the Credential logged in as. When a host cannot be reached, people who are not administrators see only that it failed; the reason is in the audit entry. The terminal itself also writes its usual `terminal.create` entry. Changes to the catalogue write `remote.connection.create`, `remote.connection.update`, `remote.connection.delete`, `remote.folder.*`, `remote.access.grant` and `remote.access.revoke`.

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

The full contract is in [openapi.json](openapi.json).
