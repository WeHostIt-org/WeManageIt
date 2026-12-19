# Git

Git reads a Git repository and commits to it: it fetches a branch and lists its files, reads files into items, or commits items' files (and deletions) as one commit and pushes it. Use it to keep configuration in a repository, such as rendering a config in a Flow and pushing it, or reading a repository's files to deploy them.

The node works over HTTPS, with a Basic Auth or Bearer Token Credential or none for a public repository, or over SSH with an [SSH Credential](../CREDENTIALS.md#ssh-credentials). Reading never asks for an Approval; **Commit and Push** does, unless an SSH Credential runs unattended ([Approvals](#approvals)).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Credential (slot `credential`) | An SSH Credential for an SSH repository; a Basic Auth (user and token or password) or Bearer Token Credential for an HTTPS one. Optional for reading a public HTTPS repository. | none |
| Operation (`operation`) | `clone` (**Clone or Pull**), `readFiles` (**Read Files**) or `commit` (**Commit and Push**). | `clone` |
| Repository (`repository`) | Required. `https://host/path`, `ssh://user@host[:port]/path`, or `user@host:path`, such as `git@git.example.com:ops/config.git`. | none |
| Branch (`branch`) | The branch to read or push to. | `main` |
| Commit (`commit`) | With `clone` and `readFiles`: a full 40-character commit SHA to read instead of the branch's head. | none |
| Folder (`folder`) | With `clone`: list only the files under this folder. | none |
| Paths (`paths`) | With `readFiles`: required. Files to read, separated by commas or lines; `*` and `?` match within one folder, such as `nginx/*.conf, compose.yaml`. | none |
| File path (`filePath`) | With `commit`: where each item's file goes in the repository, such as `{{ $json.path }}`. Empty commits no file for the item. | none |
| Content (`content`) | With `commit`: the file's text. Empty uses the item's file under **Binary property**. | none |
| Binary property (`binaryProperty`) | With `readFiles`: the name each file gets under `binary`. With `commit`: the item's file to commit when **Content** is empty. | `data` |
| Delete paths (`deletePaths`) | With `commit`: files or folders to remove in the same commit, separated by commas. | none |
| Commit message (`message`) | With `commit`: required. | none |
| Author name (`authorName`) | With `commit`. Empty is the user the run acts as. | none |
| Author email (`authorEmail`) | With `commit`. | none |
| Timeout (seconds) (`timeout`) | How long the whole operation may take, 1 to 900. | `120` |
| Approvers, Wait for approval, Not whoever started the run, Require Recent Sign-In | The Approval's settings, as for [SSH](ssh.md#parameters). | |

**Repository**, **Branch** and the other settings are read once per run, from the first item. **File path** and **Content** are evaluated for each item.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`. Every item has `repository` and `branch`.

| Operation | Items |
|---|---|
| `clone` | One item: `{"commit", "files": [{"path", "size"}], "count"}`, plus `folder` when set. |
| `readFiles` | One item per file: `{"commit", "path", "size"}`, with the file under **Binary property**. |
| `commit` | One item: `{"commit", "changed", "files", "deleted"}`. `changed` is false when the files were already as given; then nothing is pushed and `commit` is the branch's head. |

**Commit and Push** fetches the branch, writes all the items' files and deletions as one commit on top of its head, and pushes it. When someone else pushed in the meantime, the node fails with *The branch moved while committing; try again* and changes nothing. A commit whose outcome was saved is not pushed again when the run resumes.

The node never keeps a working copy: each run fetches what it needs into a temporary repository that is removed afterwards.

### Connections

git runs inside Core and reaches the remote only through Core, so the node follows the same egress rules as [HTTP Request](http-request.md#private-networks) and [SSH](ssh.md#private-networks):

- **HTTPS:** git connects through a proxy in Core that tunnels only to the repository's host and port, through the egress guard. With a Credential, the host must be one of its allowed hosts, and the token is sent only there. Tokens and passwords belong in the Credential: an address with `user:password@` is refused.
- **SSH:** Core logs in with the SSH Credential, checking the host's key against its pinned host keys, and runs git's `git-upload-pack` or `git-receive-pack` for the configured repository over that connection. git never sees the key and never runs `ssh`. The address's user (`git@…`) replaces the Credential's user.

Cloud metadata addresses are always refused. Private addresses are refused unless an instance administrator saved the Credential last, or an instance administrator allowed the host in **Settings → Flows → Private Hosts**. Only `https://` and SSH addresses are supported: `http://`, `git://`, `file://` and local paths are refused.

### Approvals

**Commit and Push** asks for an Approval on every run, titled for example *Commit and push 2 file(s) to nginx/site.conf, nginx/tls.conf on main of git.example.com/ops/config.git: Update nginx*. The change calendar checks it as an automation (`git.push`). Over SSH, an admin-saved SSH Credential with **Run without an Approval** skips the Approval, as for [SSH](ssh.md#approvals); HTTPS pushes always ask.

Each push is audited as `flow.node.git.push`, with the repository, branch, files, deleted paths, Credential and who approved it. Pushing over HTTPS needs a Credential: *pushing needs a Credential*.

## Limits and Errors

- At most 5,000 files listed by `clone`: give a **Folder** for larger repositories.
- `readFiles` reads at most 1,000 files, each at most 16 MiB and 64 MiB in all.
- A commit holds at most 1,000 files, each at most 16 MiB and 64 MiB in all. Paths use letters, digits, `_`, `.`, `/` and `-`; two items may not write the same path.
- A pattern that matches nothing fails the node: *&lt;path&gt; is not a file in &lt;branch&gt; at &lt;commit&gt;*.
- The node fails with git's own message when the repository or branch does not exist or the login is refused; secrets are never part of it.
- In [evaluations](../FLOW-EVALUATIONS.md), the node is never run: it reaches hosts outside WeManageIt.

---

[Flow Nodes](README.md) · [SSH](ssh.md) · [SFTP](sftp.md) · [Flows](../FLOWS.md)
