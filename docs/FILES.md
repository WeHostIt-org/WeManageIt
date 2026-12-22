# Files

The **Files** tab of a Server's page (and of **Infrastructure → Hosts**) browses and changes a server's files. You can browse, download, upload, edit, rename, move, change permissions on and delete files and folders. It reaches a server in one of two ways:

- **Via Agent:** for agent-managed servers with [host management](HOSTS.md#host-management-filesystem-pci-devices-disks) on. No SSH access is needed.
- **SFTP:** for any server you can log in to over SSH, with or without an agent. Add it as an **SSH Server** (**Infrastructure → Servers → SSH Servers**) with an SSH [Credential](CREDENTIALS.md).

Only administrators can open the Files tab. Every change and every download is recorded in Activity.

## Via Agent

Browsing and downloads need what [host management](HOSTS.md#host-management-filesystem-pci-devices-disks) needs: the agent started with `-host-root`, and **Host Management** on for the server.

Changing files needs a second switch, **Allow File Changes** in the Files tab. It's off by default, and turning it on asks you to confirm it's you. Turning it off needs no confirmation and takes effect at once, because Core checks both switches before every change. Changes are recorded in Activity as `files.settings`.

Transfers and changes go through the server's **file channel**: an SFTP session the agent serves over the same signed WebSocket it already opens back to Core for [terminals](TERMINALS.md). No port is opened on the server, and nothing about the agent's connection changes.

- **No size limit.** Uploads and downloads stream through the channel, so large files are neither held in Core's memory nor staged.
- **Same checks as before.** The agent applies every change with the same code host tasks use: both switches, the refused paths below, and confinement to the host root. A server waiting for approval gets only a read-only channel, so it can be browsed and downloaded from, never changed.
- **Uploads and edits** are written to a hidden part file (`.wmi-part-…`) in the same folder. Core and the agent each compute the SHA-256 of what arrived. Only when they match is the part renamed into place, so a reader never sees half a file. A part that fails the check is removed.
- **Resumable uploads.** The Files tab sends files in 8 MiB pieces. If the connection drops, it continues from the last piece the server stored. An upload the tab gives up on is removed from the server at once. A part left behind is removed after 24 hours, while Host Management and Allow File Changes are both on; with either off, it stays (hidden) until they are on again, because the agent is sent no changes then. Starting an upload of the same file after 24 hours starts it anew.
- **Replaced files** keep their mode and owner. New files take the mode you give, 0644 by default.
- **Paths** are confined to the host root with `os.Root`, so links can't lead outside it. A part file is never written or put in place through a link, inside the root or out of it. Only regular files are read; FIFOs and devices are refused.
- **Refused paths:** the root folder itself, and `/proc`, `/sys` and `/dev`, where a write changes the running system rather than a file.
- **Limits:** at most 8 file channels per server at once; an idle channel closes after two minutes.

**Older agents.** An agent that predates the file channel keeps the signed host tasks it used before, with their limits: downloads up to 8 MiB, and uploads up to 64 MiB, sent as a task artifact the agent checks against its SHA-256. Agents older than that refuse file changes, and the tab tells you to upgrade them. Browsing still works.

### Where an agent can write

The agent can only change what its own sandbox lets it change:

- **systemd (`deploy/wemanageit-agent.service`).** The unit sets `ProtectSystem=strict` and `ProtectHome=true`. By default only `/var/lib/wemanageit-agent` is writable, and home directories are hidden. To change files elsewhere, add the folders to `ReadWritePaths` in a drop-in (`sudo systemctl edit wemanageit-agent`). Change `ProtectHome` to `read-only` or `false` to see home directories. A refused write says the path is read-only for the agent.
- **Container.** Host management mounts the host root read-only (`-v /:/host:ro`). To change files, mount the host root, or only the folders you need, read-write.

Granting write access to more folders is a decision about that server. The agent runs as root, so anyone who can change files through it can change anything in those folders.

## SFTP (SSH Servers)

An SSH Server is a host WeManageIt reaches over SFTP. Its fields:

| Field | Meaning |
|---|---|
| Name | Unique name, shown in the list and in Activity. |
| Host, Port | Address without a port, and the port (22 by default). |
| Workspace, SSH Credential | A Credential of type `ssh` in that workspace: the user, the private key or password, the pinned host keys and the hosts it may be used for. |
| Start Folder | The folder the Files tab opens in (`/` by default). |
| Linked Server | Optional. An agent-managed Server whose Files tab offers this SFTP route next to **Via Agent**. |

Adding, editing and removing SSH Servers is recorded as `files.ssh-server.create`, `.update` and `.delete`. Nothing is checked on the server when one is added. Removing one removes it from WeManageIt only.

Every request:

- opens the Credential as the user who made it, so you need use access to the Credential, and records the use in the Credential's history (as the Flow "SSH Server *name*");
- checks the host key against the Credential's pinned keys. An unknown key is refused, and the error gives the `known_hosts` line to add if it's the right host;
- refuses hosts the Credential doesn't allow, and cloud metadata addresses.

Changes run as the Credential's SSH user, with that user's permissions. Uploads and edits are written to a temporary file and renamed into place. There's no Allow File Changes switch for SFTP: the SSH user's own permissions are the limit.

## Using the Files tab

- **Where you are.** The server's name, the folder and what you can do with the selection stay at the top while a long list scrolls.
- **Actions.** A file's row has **Download** and **Edit**; its menu has **Rename**, **Move** and, apart from them and in red, **Delete**. With items selected, **Delete** is after a line at the end of the bar. The question names the item, or how many, with the folder and the server.
- **Browse.** Click a folder or a breadcrumb segment. Folders come first, and listings stop at 5000 entries, with a notice.
- **Download.** Through the agent, any size; files over 64 MiB are saved by the browser directly. Over SFTP, up to 64 MiB, streamed. Select several to download them one after another; folders are skipped.
- **Upload.** Use **Upload** or drop files on the table. Through the agent there is no size limit, and an interrupted upload resumes; over SFTP, up to 64 MiB each. If a file of that name exists, you're asked whether to replace it.
- **New Folder** and **New File.** A new file is created empty and opens in the editor.
- **Edit.** Text files up to 1 MiB open in the editor. Binary files, and files that aren't valid UTF-8, can only be downloaded. If the file changed on the server since you opened it, the save is refused (409) and you can **Reload** it, so you never overwrite someone else's change unknowingly.
- **Rename** and **Move.** Rename changes the name in the same folder. Move sends the selected items to another folder. An existing target is never replaced unless asked.
- **Delete is permanent.** There's no trash. Deleting a folder deletes everything in it, so you must type the folder's name to confirm. When several items include a folder, you type `delete`. Links are removed and never followed.

Activity actions: `files.upload`, `files.edit`, `files.mkdir`, `files.rename`, `files.delete`, `files.chmod` and `files.download` (SFTP). Downloads through the agent are recorded as `host.download`, as before. Each entry has the server (`agent:<environment>` or `sftp:<ssh server>`), the path and the outcome. Failed attempts are recorded too.

## API

See the [OpenAPI contract](openapi.json). All routes are admin-only.

- `GET|PUT /api/environments/{id}/host/files/settings`: `{"allowChanges": true|false}`. Turning it on needs step-up.
- `PUT /api/environments/{id}/host/files/content?path=&create=1&expect=&mode=`: the request body is the file, streamed through the file channel with no size limit (64 MiB for agents without one). It returns `{"entry": …}`.
- `GET /api/environments/{id}/host/files/download?path=`: streams the file as an attachment. Needs Host Management only; recorded as `host.download`.
- `POST /api/environments/{id}/host/files/uploads`: `{"path", "size", "create", "mode"}` starts a resumable upload, or resumes the caller's unfinished upload of the same path and size. It returns `{"id", "path", "size", "received"}`.
- `PATCH /api/environments/{id}/host/files/uploads/{upload}?offset=`: the body is the next piece (up to 64 MiB), starting at `offset`, which must equal `received`. A mismatch answers 409 with `received`, so the client continues from there.
- `POST /api/environments/{id}/host/files/uploads/{upload}/commit`: `{"sha256"}` (optional) checks, verifies with the agent and puts the file in place. Recorded as `files.upload` with `resumable: true`.
- `DELETE /api/environments/{id}/host/files/uploads/{upload}`: cancels an upload, removing its part file from the server at once.

Downloads send a file as the size it had when the download started, also when it grows meanwhile (a log). Pseudo-files under `/proc` and `/sys`, which report no size, are sent without `Content-Length`, up to 64 MiB. Only regular files are read; FIFOs, sockets and devices are refused (400).
- `POST /api/environments/{id}/host/files/change`: `{"action": "mkdir"|"rename"|"delete"|"chmod", "path", "target", "mode", "recursive", "overwrite"}`.
- `GET|POST /api/ssh-servers` (`?environment=` filters by Linked Server), and `GET|PUT|DELETE /api/ssh-servers/{id}`.
- `GET /api/ssh-servers/{id}/files?path=` and `/files/content?path=` have the same shapes as the agent's `/host/files` routes. `GET /files/download?path=` streams the file.
- `PUT /api/ssh-servers/{id}/files/content` and `POST /api/ssh-servers/{id}/files/change` work as the agent's routes do.

Errors:

| Status | Meaning |
|---|---|
| 403 | Changes aren't allowed, or the path is read-only or not permitted. |
| 409 | The file exists, or changed since it was opened, or an upload piece's offset isn't where the upload stands. |
| 413 | An upload piece goes past the size given (nothing past the size is written, so sending the right piece again continues the upload), or a whole-file upload to an agent without the file channel is over 64 MiB. |
| 501 | Resumable uploads: the server's agent predates the file channel. Upload the file in one piece instead (the Files tab does this itself). |
| 502 | The agent or the SSH server couldn't be reached, or the agent needs an upgrade. |

## Verification

- **`internal/hostinfo` tests** cover writes, the `expect` check, `create`, and the mode and owner a replaced file keeps. They also cover mkdir, rename (into itself, overwrite), recursive and non-recursive delete, chmod, and refused paths. `TestLinksStayInsideRoot` skips on Windows, which lacks the symlink privilege.
- **`internal/filechannel` tests** cover the channel's server: confinement, links that would leave the root (Linux), part files, resume, the agent-side hash, read-only channels, refusals and the idle timeout.
- **`internal/server` `TestFileChannelLargeTransfers`** moves a file over 70 MiB both ways through Core and a real agent, in one piece and as a resumable upload. **`TestFileChannelFallback`** checks that an agent without the channel keeps the host task path and its limits.
- **`internal/modules/files` PostgreSQL tests** run against a fake agent and an in-memory SFTP server (`pkg/sftp`). They cover:
  - both switches, step-up, and the change route;
  - SSH Server validation, CRUD and credential use;
  - downloads and audit records.

Live acceptance (`FILES-LIVE`) still needs:

- a real Linux agent with `-host-root /`, under systemd with `ReadWritePaths`, and in a container with a read-write mount;
- an older agent, to see the upgrade message and the task path's limits;
- large transfers over a real network, and an upload interrupted by a dropped connection;
- a real OpenSSH server with key and password Credentials, an unpinned host key, and an SSH user without write permission.
