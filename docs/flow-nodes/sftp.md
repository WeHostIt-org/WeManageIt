# SFTP

SFTP lists, downloads, uploads, deletes and renames files on any host by its address, over SFTP. Downloads become items' files in the [binary data store](../FLOWS.md#binary-data), and uploads send items' files. Use it to collect exports and logs from hosts without the WeManageIt agent, or to drop configuration and reports onto them.

The node logs in with an [SSH Credential](../CREDENTIALS.md#ssh-credentials), as the [SSH](ssh.md) node does, with the same pinned host keys, allowed hosts and private-network rules. Listing and downloading never ask for an Approval; uploads, deletes and renames do, unless the Credential runs unattended ([Approvals](#approvals)).

Plain FTP and FTPS are not supported.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| SSH Credential (slot `credential`) | Required. The SSH Credential to log in with. | none |
| Operation (`operation`) | `list`, `download`, `upload`, `delete` or `rename`. | `list` |
| Host (`host`) | Required. A host name or address, or `host:port`. It must be one of the Credential's allowed hosts. | none |
| Port (`port`) | The SSH port, when **Host** gives none. | `22` |
| Path (`path`) | Required. The remote file or folder, such as `/srv/exports/report.csv`. Relative paths start in the login's home folder. | none |
| Include subfolders (`recursive`) | With `list`: list the whole tree. With `delete`: delete a folder with everything in it. | off |
| New path (`newPath`) | With `rename`: where the file or folder goes. | none |
| Binary property (`binaryProperty`) | With `download`: the name the file gets under `binary`. With `upload`: the item's file to send. | `data` |
| If the file exists (`ifExists`) | With `upload` and `rename`: `overwrite` or `fail`. | `overwrite` |
| Create missing folders (`createDirectories`) | With `upload` and `rename`: create the folders the path needs. | on |
| Timeout (seconds) (`timeout`) | How long each file may take, 1 to 3600. | `300` |
| Approvers, Wait for approval, Not whoever started the run, Require Recent Sign-In | The Approval's settings, as for [SSH](ssh.md#parameters); Require Recent Sign-In is always on and locked, as SFTP changes files on the host. | |

The parameters are evaluated for each input item: each item is one path.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`. Every item has the `host` and pairs with its input item.

| Operation | Items |
|---|---|
| `list` | One item per entry of the folder (or the whole tree), or one for a file: `{"path", "name", "type", "size", "modified", "mode"}`. `type` is `file`, `directory`, `symlink` or `other`; `mode` is the permissions in octal, such as `0644`. |
| `download` | One item per file, with the entry's fields and the file under **Binary property**. |
| `upload` | `{"path", "size", "fileName", "uploaded": true}`. |
| `delete` | `{"path", "deleted": true}`. |
| `rename` | `{"path": <new path>, "oldPath", "renamed": true}`. |

The node opens one SSH connection and SFTP session per host, and handles the items one after the other. Files stream through Core in both directions. A change whose outcome was saved is not made again when the run resumes.

### Approvals

Uploads, deletes and renames ask for one Approval for the node's run, titled for example *Upload report.csv to /srv/drop/report.csv on files.example.com:22 over SFTP*, or *Change &lt;n&gt; paths over SFTP*. The change calendar checks each as an automation (`sftp.upload`, `sftp.delete` or `sftp.rename`). An admin-saved SSH Credential with **Run without an Approval** skips the Approval, as for [SSH](ssh.md#approvals).

Each change is audited as `flow.node.sftp.<operation>`, with the host, path, new path, Credential and who approved it. Listing and downloading are not audited beyond the Credential's use.

## Limits and Errors

- At most 1,000 paths in one run of the node, and 10,000 listed entries in all: *over 10000 entries; list fewer at a time*.
- A downloaded file is at most the limit for one file, and counts against the run's limit ([Binary Data](../FLOWS.md#binary-data)).
- Errors name the path and host and say what the server answered, such as *no such file or folder*, *permission denied* or *exists already*.
- Downloading a folder fails with *not a regular file*; list it, then download its files.
- Deleting a folder that is not empty fails unless **Include subfolders** is on.
- In [evaluations](../FLOW-EVALUATIONS.md), the node is never run: it reaches hosts outside WeManageIt.

---

[Flow Nodes](README.md) · [SSH](ssh.md) · [Git](git.md) · [Flows](../FLOWS.md)
