# Files

The **Files** tab of a Server's page (and of **Infrastructure → Hosts**) browses and changes a server's files. You can browse, download, upload, edit, rename, move, change permissions on and delete files and folders. It reaches a server in one of two ways:

- **Via Agent:** for agent-managed servers with [host management](HOSTS.md#host-management-filesystem-pci-devices-disks) on. No SSH access is needed.
- **SFTP:** for any server you can log in to over SSH, with or without an agent. Add it as an **SSH Server** (**Infrastructure → Servers → SSH Servers**) with an SSH [Credential](CREDENTIALS.md).

Only administrators can open the Files tab. Every change and every download is recorded in Activity.

## Via Agent

Browsing and downloads need what [host management](HOSTS.md#host-management-filesystem-pci-devices-disks) needs: the agent started with `-host-root`, and **Host Management** on for the server.

Changing files needs a second switch, **Allow File Changes** in the Files tab. It's off by default, and turning it on asks you to confirm it's you. Turning it off needs no confirmation and takes effect at once, because Core checks both switches before every change. Changes are recorded in Activity as `files.settings`.

Writes run as signed agent tasks:

- **Uploads and edits.** The content travels as a task artifact that the agent checks against its SHA-256. It's written to a temporary file in the same folder and renamed into place, so a reader never sees half a file.
- **Replaced files** keep their mode and owner. New files take the mode you give, 0644 by default.
- **Paths** are confined to the host root with `os.Root`, so links can't lead outside it.
- **Refused paths:** the root folder itself, and `/proc`, `/sys` and `/dev`, where a write changes the running system rather than a file.

Agents older than this Core refuse file changes, and the tab tells you to upgrade them. Browsing still works.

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

- **Browse.** Click a folder or a breadcrumb segment. Folders come first, and listings stop at 5000 entries, with a notice.
- **Download.** Through the agent, files up to 8 MiB. Over SFTP, up to 64 MiB, streamed. Select several to download them one after another; folders are skipped.
- **Upload.** Use **Upload** or drop files on the table, up to 64 MiB each. If a file of that name exists, you're asked whether to replace it.
- **New Folder** and **New File.** A new file is created empty and opens in the editor.
- **Edit.** Text files up to 1 MiB open in the editor. Binary files, and files that aren't valid UTF-8, can only be downloaded. If the file changed on the server since you opened it, the save is refused (409) and you can **Reload** it, so you never overwrite someone else's change unknowingly.
- **Rename** and **Move.** Rename changes the name in the same folder. Move sends the selected items to another folder. An existing target is never replaced unless asked.
- **Delete is permanent.** There's no trash. Deleting a folder deletes everything in it, so you must type the folder's name to confirm. When several items include a folder, you type `delete`. Links are removed and never followed.

Activity actions: `files.upload`, `files.edit`, `files.mkdir`, `files.rename`, `files.delete`, `files.chmod` and `files.download` (SFTP). Downloads through the agent are recorded as `host.download`, as before. Each entry has the server (`agent:<environment>` or `sftp:<ssh server>`), the path and the outcome. Failed attempts are recorded too.

## API

See the [OpenAPI contract](openapi.json). All routes are admin-only.

- `GET|PUT /api/environments/{id}/host/files/settings`: `{"allowChanges": true|false}`. Turning it on needs step-up.
- `PUT /api/environments/{id}/host/files/content?path=&create=1&expect=&mode=`: the request body is the file, up to 64 MiB. It returns `{"entry": …}`.
- `POST /api/environments/{id}/host/files/change`: `{"action": "mkdir"|"rename"|"delete"|"chmod", "path", "target", "mode", "recursive", "overwrite"}`.
- `GET|POST /api/ssh-servers` (`?environment=` filters by Linked Server), and `GET|PUT|DELETE /api/ssh-servers/{id}`.
- `GET /api/ssh-servers/{id}/files?path=` and `/files/content?path=` have the same shapes as the agent's `/host/files` routes. `GET /files/download?path=` streams the file.
- `PUT /api/ssh-servers/{id}/files/content` and `POST /api/ssh-servers/{id}/files/change` work as the agent's routes do.

Errors:

| Status | Meaning |
|---|---|
| 403 | Changes aren't allowed, or the path is read-only or not permitted. |
| 409 | The file exists, or changed since it was opened. |
| 502 | The agent or the SSH server couldn't be reached, or the agent needs an upgrade. |

## Verification

- **`internal/hostinfo` tests** cover writes, the `expect` check, `create`, and the mode and owner a replaced file keeps. They also cover mkdir, rename (into itself, overwrite), recursive and non-recursive delete, chmod, and refused paths. `TestLinksStayInsideRoot` skips on Windows, which lacks the symlink privilege.
- **`internal/modules/files` PostgreSQL tests** run against a fake agent and an in-memory SFTP server (`pkg/sftp`). They cover:
  - both switches, step-up, and the change route;
  - SSH Server validation, CRUD and credential use;
  - downloads and audit records.

Live acceptance (`FILES-LIVE`) still needs:

- a real Linux agent with `-host-root /`, under systemd with `ReadWritePaths`, and in a container with a read-write mount;
- an older agent, to see the upgrade message;
- a real OpenSSH server with key and password Credentials, an unpinned host key, and an SSH user without write permission.
