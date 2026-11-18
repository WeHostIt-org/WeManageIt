# Files Manager

Status: approved by Kyle on 2026-11-07. The layout follows the mockup: a Files tab with Via Agent and SFTP routes, a breadcrumb, a toolbar (Upload, New Folder, New File, Refresh), a table with row actions (Download, Edit, Rename, Delete), a selection bar (Download, Move, Delete), drag-and-drop upload, and an edit dialog that warns before replacing a changed file.

## Decisions

- **Two routes, one table.**
  - Servers with Host Management use the agent.
  - Servers without an agent, or with an agent plus an SFTP route, use SFTP with an SSH credential (`ssh` credential type: pinned host keys, allowed hosts, guarded dialer).
- **SSH Servers.** Infrastructure → Servers gains SSH-only entries: name, host, port, SSH credential and a starting directory. Each opens a workspace with only the Files tab. An SSH Server can also be linked to an agent environment, which then offers it as a second route.
- **Delete is permanent** after a confirmation dialog. Deleting a folder asks you to type its name. Every delete is audited.
- **Changes are a separate switch.** On agent servers, browsing stays under Host Management. **Allow File Changes** is a second per-server switch, off by default, and turning it on needs step-up. On SSH Servers, changes follow the credential: the server's Files tab is admin-only, and every change is audited.
- **Audit:** `files.upload`, `files.edit`, `files.mkdir`, `files.rename`, `files.delete` and `files.chmod`. Each carries the route (`agent` or `sftp`), the server and the path, plus `host.download` / `files.download` for reads.
- **Safe edits.** Edit sends the SHA-256 of the content it opened. The server refuses the save (409) when the file changed since then, and the dialog offers Reload.

## Agent operations

- Tasks of kind `host`. The new actions are `write`, `mkdir`, `rename`, `delete` and `chmod`. `Task.Path` is the path, and `Task.Body` is a JSON `agentprotocol.HostFileChange`. Both are covered by the task signature.
- `write` brings the content as a task artifact. Core stages the upload, and the agent downloads it and checks the SHA-256 that the signature covers. That's how 64 MiB uploads avoid passing through the task.
- The agent confines every path with `os.Root` under `-host-root`, so `..` and symlinks cannot leave it. It writes to a temporary file in the same directory and renames it into place, so a failed upload never leaves a half-written file. Write tasks are not read-only, so a server waiting for approval does not get them.
- Older agents answer "Unknown agent operation". Core then says "Upgrade this server's agent to change files".

## Limits

- **Listings:** 5000 entries.
- **Downloads through the agent:** 8 MiB, as today. Through SFTP: 64 MiB.
- **Uploads:** 64 MiB per file, either route.

Since File Sharing's first phase ([F1](file-sharing.md#76-as-built-in-f1), the file channel), agents with the channel have no download or upload limit, and uploads resume. The limits above remain for SFTP and for agents that predate the channel. See [FILES.md](../FILES.md#via-agent).
- **The editor:** text files up to 1 MiB.
