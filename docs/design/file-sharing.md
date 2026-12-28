# File Sharing: shares, Share Users, protocol servers and transfers

> **Status:** Approved by Kyle on 2026-11-17. Phase F1 (the streaming file channel) is built on branch
> `claude/file-sharing-f1`, not yet released; [§7.6](#76-as-built-in-f1) records what was built and where it departs
> from this design. Phases F2 onwards are built on branch `claude/file-sharing-f2-11`, not yet released; each phase's
> "as built" section records what was built and where it departs ([§7.7](#77-as-built-in-f2) for F2, [§9.7](#97-as-built-in-f3) for F3, [§6.5](#65-as-built-in-f4) for F4, [§11.5](#115-as-built-in-f5) for F5, [§12.4](#124-as-built-in-f6) for F6, [§12.5](#125-as-built-in-f7) for F7, [§6.6](#66-as-built-in-f8-ftps) for F8). The
> brainstorm decisions (marked **Agreed**) and every recommendation of the first draft, including the answers to its
> questions, are approved; they are recorded in [§19](#19-decisions-of-2026-11-17). One point is still open (§19).
> The approved mockups are in [file-sharing/](file-sharing/index.html) beside this file (HTML; the PNG exports the
> [library rules](README.md#maintenance) ask for are still to be made).

Builds on the [Files Manager](files-manager.md) design and [Files](../FILES.md) (the admin-only Files tab), the
[Status monitoring](status-monitoring.md) design (custom hostnames with certificates), [High availability](../HIGH-AVAILABILITY.md),
[Security 18](../security/18-agent-trust.md), [Security 19](../security/19-core-isolation.md) and
[Security 13](../security/13-public-data-probe-ssrf.md).

## In short

- **A new File Sharing workspace.** A **share** is a named pointer, with its own permissions, to a folder on an agent
  host, a whole disk or mount on an agent host, a Docker volume, or a remote location WeManageIt reaches as a client
  (WeManageIt is then a gateway in front of it). A share on an agent needs that server's Host Management switch on,
  and write grants also need Allow File Changes (§4).
- **Step one is a streaming file channel between Core and agents, with resume** (§7). Today agent file access is
  a task per request, capped at 8 MiB per read and 64 MiB per write. Everything else here depends on the channel,
  and the existing Files tab benefits first: large downloads and uploads through the agent.
- **Protocol servers listen on Core, each off until an administrator turns it on** (§6): SFTP and SCP on one SSH port,
  WebDAV on Core's HTTPS port under `/dav/`, then FTPS (plain FTP refused unless an administrator switches it on).
  SMB and NFS never listen on Core: an agent on the customer's network presents chosen shares to that LAN only and
  carries the traffic to Core through its existing encrypted connection, the **LAN connector** (§8).
- **Share Users** are a new account kind (`kind = 'share'`) in the normal Users list (§9). They cannot use the main web
  app, have no role there and see only shares granted to them. Regular users can be granted shares too, and so can
  WeManageIt groups and SSO or LDAP directory groups.
- **The File Share page** (`/files` on Core, optionally on its own hostname with its own certificate, as status pages)
  is where Share Users and other grantees browse, upload, make links and manage their **file access password** and
  **SSH keys** (§10). Protocols never accept a web password from someone who signs in with SSO or two-factor.
- **Grants** carry a level (Read, Upload Only, Read and Write, Manage), an optional expiry, IP allowlist and allowed
  protocols. Each share can have a quota. Sub-folder permissions inside a share are later (§13).
- **Public links** (§11): a file-list page with downloads, optional upload, expiry, password and download limit, and an
  upload-only drop box. Anonymous protocol access is read-only by default.
- **Client side** (§12): saved **File Connections** (SFTP exists; FTPS and WebDAV next; SMB and NFS later; S3, Azure
  and GCS storage already exist) for browsing, transfers and remote-location shares, and **Transfer Jobs** (copy,
  move, sync) built as a Flow node with a simple schedule, so they reuse run history and alerts.
- **Safety defaults** (§16): sign-in limits and lockout from `auth/limits.go`, every transfer audited, symbolic links
  never followed out of a share, `os.Root` containment and the Security 19 protected paths, the probe egress guard for
  client connections, and listeners on the active Core with standbys forwarding (§17).

**Decisions of 2026-11-17** are in [§19](#19-decisions-of-2026-11-17). **What the code makes hard, and what was
decided because of it**, is in [§18](#18-what-the-code-makes-hard-and-the-decisions-taken).

---

## 1. What exists today (audit)

| Area | Where | Today | What File Sharing needs from it |
|---|---|---|---|
| Files tab, agent route | `internal/modules/files/files.go`, `backend.go`, `handlers.go`; `web/src/modules/files/FileManager.tsx` | Admin-only browse and change of an agent host's files. Two switches: Host Management (browse) and Allow File Changes (writes, step-up). Tables `host_file_changes`, `ssh_servers`. Audit `files.*`, `host.download`. | The two switches gate shares on that server. The browser component (`FileManager.tsx`, `paths.ts`, `dialogs.tsx`) is reused by the File Share page. |
| Files tab, SFTP route | `files/sshservers.go`, `backend.go` (`sftpBackend`) | SSH Servers reached with an `ssh` Credential: pinned host keys, allowed hosts, guarded dialer, 64 MiB streamed downloads. | The SFTP **client** for File Connections and remote-location shares. |
| Agent host files | `internal/hostinfo/hostinfo.go`, `change.go` | `os.OpenRoot(-host-root)` containment; `MaxFileBytes = 8 << 20` for reads; writes via temp file and rename; refuses the root itself, `/proc`, `/sys`, `/dev`; keeps mode and owner. | The containment rules move into the agent's channel handlers (§7). The 8 MiB cap stays for the old task path only. |
| Agent transport | `internal/modules/agents/transport.go`, `checkout.go`, `terminal.go`, `ssh.go` | Agents always dial Core. Tasks are delivered on long polls (at most 8 open per agent) and kept in the active Core's memory (`m.tasks`). Results come back as signed POSTs of at most 256 KiB each, artifacts as one signed GET. `Terminal()` asks the agent to open a **signed WebSocket back to Core**; `Tunnel()` (mode `tcp`) turns it into a `net.Conn`. No agent listens on a port. | The file channel (§7) is a new terminal mode over that same signed WebSocket, carrying SFTP. The LAN connector (§8) is the first agent feature that listens, so it gets its own agent option. |
| Accounts | `auth/serviceaccounts.go` (`users.kind`, default `person`), `auth/guests.go` (`kind = 'guest'`, `guestAllowed` allowlist, `role = 'viewer'` stored) | Account kinds `person`, `service`, `guest`. Guests reach only app traffic and their own account. | Share Users follow the guest pattern exactly: `kind = 'share'`, a path allowlist in `authorize`, never a role that counts. |
| Sign-in limits | `auth/limits.go` | In-memory limiter per address or IPv6 /64 (through trusted proxies) and `auth_failures(subject, factor)` shared by replicas, growing lockout, identity alert. Unknown names behave like real ones. | Protocol sign-ins use both layers (§9.4). |
| Directory sign-in | `auth/directory.go` | LDAP / AD: search with the bind account, then bind as the user; groups expanded and synced by `RunDirectorySync`. | Live password check for LDAP users on protocols (§9.3). Group names for directory-group grants. |
| Public links | `internal/modules/delivery/links.go` | Run links: token `wmr_…`, only a digest stored (`run_links.digest`), expiry, revocation, audit `run.link.create`, read as whoever shared it while they still may. | The same token pattern for share links (`wms_…`, §11). |
| Custom hostnames | `internal/modules/uptime/host.go`, `domains.go` | `StatusHosts` routes verified status domains to their pages only; names pushed to the certificates module with `SetTLSNames`; ownership proof by TXT record. | The same for an optional File Share hostname (§10.4). |
| Non-HTTP listener | `internal/modules/triggers/email.go`, `cmd/server/main.go` | The SMTP trigger listener (`WMI_SMTP_ADDR`) is the only non-HTTP listener, and it runs in leader work only. Core's HTTPS port sniffs plain HTTP (`server.Sniff`). | The pattern for protocol listeners (§6.1, §17). |
| High availability | `cmd/server/main.go` (`platform.Lead`), `internal/modules/replicas/replicas.go`, `docs/HIGH-AVAILABILITY.md` | One active Core holds agents, terminals and tasks; standbys forward HTTP to it, signed with a key from the master key, keeping the client's address. | Listeners and forwarding for protocols (§17). |
| Egress guard | `internal/probe/dial.go` (`GuardedDial`), `flows/egress.go`, Security 19 M-4 | Metadata always refused; private networks only for administrator-saved resources or Flow private hosts. | Every client connection (§12.1). |
| Object storage | `internal/modules/storage`, `flows/storagenode.go` | S3 (and compatible), Azure and GCS storage and the Object Storage node. | A source and target kind for Transfer Jobs; not a share source in the first version (§19, decision 12). |
| Flows and schedules | `internal/modules/flows` (`registerNode`), `internal/modules/schedules` | Nodes, run history, alerts on failure, schedules. | The **File Transfer** node and the job schedule (§12.3). |
| Rights | `auth/permissions.go` | Named rights (`incidents.manage`, `backup.operate` …) matched to routes. | A new right `files.share` (§14). |
| Migrations | `module_migrations(module, version)` as in `incidents/schema.go` | Per-module numbered versions. | Module `fileshare`, versions 1–8 (§5). |
| Libraries | `go.mod` | `github.com/pkg/sftp` (client **and** server), `golang.org/x/crypto/ssh`, `golang.org/x/net` (has `webdav`), `go-ldap`. No FTP, SMB or NFS library. | New dependencies, each a licence and size check in its phase (§15). |

## 2. Concepts

| Term | Meaning |
|---|---|
| **Share** | A named pointer to a place holding files, with a slug (`finance-drop`), a source, grants, links, protocol options and a quota. Shares are instance-level, not in a workspace (§19, decision 1). |
| **Source** | Where the files are: `folder` (a path on an agent host), `mount` (a whole disk or mount point on an agent host), `volume` (a Docker volume on an agent's Docker), `remote` (a path on a File Connection). |
| **Grant** | Gives one principal a level on one share, with optional expiry, IP allowlist and allowed protocols. |
| **Principal** | A user (any kind: person, Share User, not service accounts in v1), a WeManageIt group (`iam_groups`), or a directory group (an SSO or LDAP provider plus a group name as the provider reports it). |
| **Level** | **Read** (list, download), **Upload Only** (list only what they uploaded in this session, upload; no overwrite, no download), **Read and Write** (also overwrite, rename, make folders, delete), **Manage** (also create links and grant existing accounts and groups up to Read and Write; never Manage, and no new Share Users; §19, decision 6). |
| **Share User** | An account of kind `share`. Signs in only to the File Share page and the protocols. |
| **File access password / SSH key** | The secrets a person uses on protocols. Local Share Users may use their account password instead (§9.2). |
| **Link** | A public web link to a share or one folder or file in it, or an upload-only drop box. |
| **Protocol server** | A listener on Core (SFTP and SCP, WebDAV, FTPS) or on a connector agent's LAN address (SMB, NFS). |
| **File Connection** | A saved client connection to a remote server (SFTP, FTPS, WebDAV; later SMB, NFS). |
| **Transfer Job** | Copy, move or sync between two locations, run by a Flow with one File Transfer node and a schedule. |
| **File channel** | The streaming path between Core and one agent: SFTP over the agent's signed WebSocket (§7). |
| **LAN connector** | An agent that presents shares over SMB or NFS on its own network (§8). |

## 3. How it fits together

```
 Share Users, people, anonymous                          Customer LAN
   │ SFTP/SCP :2222  WebDAV /dav/  FTPS :2121             SMB / NFS clients
   │ File Share page /files   links /s/…                      │ 445 / 2049 (LAN address only)
   ▼                                                          ▼
 ┌──────────── Core (active) ───────────────┐        ┌── agent (connector) ──┐
 │ protocol front ends ─► share resolver ─► │        │ smb/nfs front end     │
 │   auth + limits        grants, quota     │◄──────►│   (signed WebSocket,  │
 │                        audit             │ files  │    agent dials Core)  │
 │ VFS backends:                            │channel └───────────────────────┘
 │   agent channel (SFTP over WebSocket) ───┼──────► agent (share source) os.Root
 │   remote client (SFTP/FTPS/WebDAV/…) ────┼──────► remote server (egress guard)
 └──────────────────────────────────────────┘
```

Every front end (SFTP, SCP, WebDAV, FTPS, the File Share page, links, the LAN connector, the File Transfer node)
talks to one interface, `fileshare.FS`, which is resolved per request from the share and the caller's
grant:

```go
// FS is one share as one caller may use it.
type FS interface {
    Stat(ctx context.Context, p string) (Entry, error)
    List(ctx context.Context, p string, page Cursor) ([]Entry, Cursor, error)
    Open(ctx context.Context, p string, offset int64) (io.ReadCloser, error)          // Read
    Create(ctx context.Context, p string, opts CreateOptions) (Upload, error)        // Upload, ReadAndWrite
    Mkdir, Rename, Remove(ctx context.Context, …) error                              // ReadAndWrite
}
// Upload is a write in progress: WriteAt for protocols that write at offsets,
// Commit renames the hidden part file into place, Abort keeps it for resume.
```

The resolver applies, in this order, for every operation: account active and not expired → grant (direct or through a
group) not expired → client address in the grant's allowlist → protocol allowed by the grant and the share → level
allows the operation → path is clean and inside the share → quota → source reachable. Refusals are generic on the wire
("Permission denied", "No such file") and specific in Activity.

## 4. Shares and their sources

| Source | Fields | Needs | Notes |
|---|---|---|---|
| **Folder on an agent host** | Server, Path (absolute) | Host Management on; **Allow File Changes** on for any grant above Read and for public upload. | Path is checked by the agent with `os.Root` under `-host-root`; Core refuses `/`, `/proc`, `/sys`, `/dev` and the Security 19 protected list (`/etc`, `/root`, `/boot`, `/run`, `/var/run`, `/var/lib/docker`, `/var/lib/containerd`, `/var/lib/postgresql`, `/var/lib/wemanageit`) and anything containing them, unless an instance administrator ticks **Allow System Folder** with step-up. |
| **Whole disk or mount** | Server, Mount (picked from `hostinfo.Disks` and the host's mounts) | Same switches. | Stored as a path plus the mount's identity (filesystem UUID when known), so a disk mounted elsewhere after a reboot is noticed: the share shows *Mount Changed* and refuses access until confirmed. `/` itself is refused. |
| **Docker volume** | Server, Volume | Same switches; a Docker endpoint on the agent. | Core asks the agent's Docker for the volume's `Mountpoint` (`GET /volumes/{name}` through the `docker` task) and serves that path through the file channel, which must be visible under `-host-root`. Agents installed as a container with `/:/host:ro` give **read-only** volume shares only (§18). Local-driver volumes only; others are refused (§19, decision 2). |
| **Remote location** | File Connection, Path | The connection (§12.1). | WeManageIt is a gateway: users authenticate to WeManageIt, Core authenticates to the remote server with the connection's Credential. Shown with a **Gateway** tag. |

Common share fields: Name, Slug (lowercase, unique, used in paths), Description, Read Only (caps every grant at
Read), Quota (bytes, optional), Max File Size (optional), Protocols (which server protocols may reach
it at all), Anonymous (§11.4), Hidden Files (show or hide dot files; part files are always hidden).

**Quota:** counted by WeManageIt, not by the filesystem. A share's usage is measured by a scan task when it
is created and every hour (`du`-like walk in the agent's channel handler, capped at 1 million entries), and adjusted by
every write WeManageIt makes in between. An upload that would cross the quota is refused before it starts when the size
is known (WebDAV, the web page, FTPS `ALLO`) and stopped when it crosses during the write (SFTP). Writes made outside
WeManageIt are seen at the next scan (§19, decision 3).

**Archive, never delete (house rule):** a share is archived, which revokes its links and refuses all access at once,
and can be restored. Its grants and history stay.

## 5. Data model

New module `internal/modules/fileshare`, schema in `fileshare/schema.go`, applied through `module_migrations` with
module `fileshare`. Each version lands with the phase that first needs it (§20).

### 5.1 Version 1 (phase F1): resumable uploads

F1 creates the module with this one table, so the Files tab's resumable uploads and every later front end share it.

```sql
CREATE TABLE file_upload_parts(
 id uuid PRIMARY KEY,
 share_id uuid,                                -- NULL for the admin Files tab
 environment_id uuid, connection_id uuid,      -- where the part file lives
 user_id uuid, link_id uuid, path text NOT NULL, part_name text NOT NULL,   -- .wmi-part-<id> beside the target
 size bigint, received bigint NOT NULL DEFAULT 0, sha256_state bytea,
 started_at timestamptz NOT NULL DEFAULT now(), touched_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX file_upload_parts_one ON file_upload_parts(coalesce(share_id, environment_id, connection_id), path, coalesce(user_id, link_id));
```

As built (§7.6): `environment_id` references `environments(id) ON DELETE CASCADE`, an `options jsonb` column keeps an
upload's `create` and `mode` (a resume must match them), and `file_upload_parts_touched` indexes `touched_at` for the
sweep. The schema is in `fileshare.go`, not a separate `schema.go`.

### 5.2 Version 2 (phase F2): shares and grants

```sql
CREATE TABLE file_shares(
 id uuid PRIMARY KEY, name text NOT NULL UNIQUE, slug text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,62}$'),
 description text NOT NULL DEFAULT '',
 source text NOT NULL CHECK (source IN ('folder','mount','volume','remote')),
 environment_id uuid REFERENCES environments(id) ON DELETE SET NULL,     -- folder, mount, volume (archived: may be null)
 path text NOT NULL DEFAULT '',                                           -- folder, mount, remote
 mount_identity text NOT NULL DEFAULT '',                                 -- mount: filesystem UUID
 volume text NOT NULL DEFAULT '',                                         -- volume
 connection_id uuid,                                                      -- remote (FK added in version 6)
 read_only boolean NOT NULL DEFAULT false, allow_system boolean NOT NULL DEFAULT false,
 quota_bytes bigint CHECK (quota_bytes IS NULL OR quota_bytes > 0), used_bytes bigint NOT NULL DEFAULT 0, used_at timestamptz,
 max_file_bytes bigint, protocols text[] NOT NULL DEFAULT '{web,sftp,scp,webdav}', show_hidden boolean NOT NULL DEFAULT false,
 anonymous jsonb NOT NULL DEFAULT '{}',          -- phase F5 fills it: {"protocols":["sftp"],"upload":false}
 state text NOT NULL DEFAULT 'active' CHECK (state IN ('active','archived')),
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(), version integer NOT NULL DEFAULT 1,
 CHECK ((source IN ('folder','mount','volume')) = (environment_id IS NOT NULL)));

CREATE TABLE file_share_grants(
 id uuid PRIMARY KEY, share_id uuid NOT NULL REFERENCES file_shares(id) ON DELETE CASCADE,
 principal text NOT NULL CHECK (principal IN ('user','group','directory-group')),
 user_id uuid REFERENCES users(id) ON DELETE CASCADE, group_id uuid REFERENCES iam_groups(id) ON DELETE CASCADE,
 provider_id uuid REFERENCES auth_providers(id) ON DELETE CASCADE, directory_group text NOT NULL DEFAULT '',
 level text NOT NULL CHECK (level IN ('read','upload','write','manage')),
 expires_at timestamptz, allow_cidrs cidr[] NOT NULL DEFAULT '{}', protocols text[] NOT NULL DEFAULT '{}',  -- empty: any the share allows
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, created_at timestamptz NOT NULL DEFAULT now(), note text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX file_share_grants_one ON file_share_grants(share_id, principal, coalesce(user_id,group_id,provider_id), directory_group);

-- Usage per share is also kept here so the list page needs no scan.
CREATE TABLE file_transfers(
 id bigserial PRIMARY KEY, at timestamptz NOT NULL DEFAULT now(), share_id uuid, user_id uuid, link_id uuid,
 protocol text NOT NULL, action text NOT NULL, path text NOT NULL, bytes bigint NOT NULL DEFAULT 0,
 outcome text NOT NULL, client_ip inet, session text NOT NULL DEFAULT '');
CREATE INDEX file_transfers_share_at ON file_transfers(share_id, at DESC);
```

`file_transfers` is the Activity tab's source (fast, pruned after 90 days); the sealed audit trail gets
one entry per transfer as well (§16.4; §19, decision 4).

### 5.3 Version 3 (phase F3): Share Users and file access secrets

```sql
-- users.kind gains 'share' (users.kind is free text today; a CHECK is not added, as for 'guest').
CREATE TABLE share_users(
 user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 source text NOT NULL CHECK (source IN ('local','ldap','sso')), provider_id uuid REFERENCES auth_providers(id),
 email text NOT NULL DEFAULT '', expires_at timestamptz, self_service boolean NOT NULL DEFAULT true,
 sponsor_id uuid REFERENCES users(id) ON DELETE SET NULL, note text NOT NULL DEFAULT '');

CREATE TABLE file_access_secrets(
 id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK (kind IN ('password','ssh-key')),
 name text NOT NULL DEFAULT '',                 -- "Laptop", "Backup script"
 password_hash text NOT NULL DEFAULT '',        -- bcrypt, as account passwords (hashPublic)
 public_key text NOT NULL DEFAULT '', fingerprint text NOT NULL DEFAULT '',  -- SHA256:… ; ed25519, ecdsa, rsa ≥ 3072
 expires_at timestamptz, last_used timestamptz, last_ip inet,
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, created_at timestamptz NOT NULL DEFAULT now(),
 revoked_at timestamptz);
CREATE UNIQUE INDEX file_access_keys_fp ON file_access_secrets(fingerprint) WHERE kind='ssh-key' AND revoked_at IS NULL;
CREATE UNIQUE INDEX file_access_one_password ON file_access_secrets(user_id) WHERE kind='password' AND revoked_at IS NULL;
```

An SSH key fingerprint is unique across all accounts, so a key identifies one account (no username guessing needed,
and a key cannot be shared silently between people).

### 5.4 Version 4 (phases F4 and F9): protocol settings and the File Share page

```sql
CREATE TABLE file_protocols(
 protocol text PRIMARY KEY CHECK (protocol IN ('sftp','webdav','ftps','smb','nfs')),
 enabled boolean NOT NULL DEFAULT false, listen text NOT NULL DEFAULT '',     -- ':2222'; WebDAV '' = Core's HTTPS port
 options jsonb NOT NULL DEFAULT '{}',          -- ftps: passive range, implicit port, allowPlain; sftp: scp, ciphers profile
 host_key text NOT NULL DEFAULT '',            -- sealed: SealFor("fileshare.hostkey", protocol, pem)
 updated_by uuid, updated_at timestamptz NOT NULL DEFAULT now());

CREATE TABLE file_page_settings(            -- one row
 id boolean PRIMARY KEY DEFAULT true CHECK (id), path text NOT NULL DEFAULT '/files',
 hostname text NOT NULL DEFAULT '', token text NOT NULL DEFAULT '', state text NOT NULL DEFAULT 'none',
 title text NOT NULL DEFAULT 'File Share', logo_asset text NOT NULL DEFAULT '', help_text text NOT NULL DEFAULT '');

```

### 5.5 Version 5 (phase F5): links

```sql
CREATE TABLE file_share_links(
 id uuid PRIMARY KEY, share_id uuid NOT NULL REFERENCES file_shares(id) ON DELETE CASCADE,
 digest bytea NOT NULL UNIQUE,                 -- SHA-256 of the token; the token is shown once
 hint text NOT NULL,                           -- last 4 characters, to tell links apart
 kind text NOT NULL CHECK (kind IN ('files','dropbox')),
 path text NOT NULL DEFAULT '/', target text NOT NULL DEFAULT 'folder' CHECK (target IN ('folder','file')),
 allow_upload boolean NOT NULL DEFAULT false, password_hash text NOT NULL DEFAULT '',
 expires_at timestamptz NOT NULL, max_downloads integer, downloads integer NOT NULL DEFAULT 0,
 max_upload_bytes bigint, notify_user boolean NOT NULL DEFAULT false, label text NOT NULL DEFAULT '',
 created_by uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE, created_at timestamptz NOT NULL DEFAULT now(),
 revoked_at timestamptz, revoked_by uuid);
```

### 5.6 Version 6 (phase F6): File Connections

```sql
CREATE TABLE file_connections(
 id uuid PRIMARY KEY, name text NOT NULL UNIQUE,
 protocol text NOT NULL CHECK (protocol IN ('sftp','ftps','webdav','smb','nfs')),
 host text NOT NULL, port integer NOT NULL, base_path text NOT NULL DEFAULT '/',
 workspace_id uuid NOT NULL, credential_id uuid,               -- ssh, password or certificate Credentials
 via_environment_id uuid REFERENCES environments(id),           -- reach it through an agent's tunnel (§12.1)
 options jsonb NOT NULL DEFAULT '{}',                           -- ftps: explicit|implicit, pinned cert; webdav: url path
 admin_saved boolean NOT NULL DEFAULT false,                    -- may reach private networks
 created_by uuid, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
ALTER TABLE file_shares ADD CONSTRAINT file_shares_connection FOREIGN KEY (connection_id) REFERENCES file_connections(id) ON DELETE RESTRICT;
```

`ssh_servers` stays as it is. The File Connections page also lists SSH Servers as SFTP connections
(read-through, not migrated), so there is one list of places WeManageIt reaches as a client.

### 5.7 Version 7 (phase F7): Transfer Jobs

```sql
CREATE TABLE file_transfer_jobs(
 id uuid PRIMARY KEY, name text NOT NULL UNIQUE, flow_id uuid NOT NULL, schedule_id uuid,
 mode text NOT NULL CHECK (mode IN ('copy','move','sync')),
 source jsonb NOT NULL, target jsonb NOT NULL,      -- {"kind":"share|connection|storage","id":…,"path":…}
 options jsonb NOT NULL DEFAULT '{}',               -- include/exclude globs, newer-than, overwrite, mirror deletions, verify
 owner_id uuid, created_at timestamptz NOT NULL DEFAULT now());
```

The job row is a convenience record: the Flow is the truth (§12.3).

### 5.8 Version 9 (phases F10 and F11): LAN connectors

```sql
CREATE TABLE file_connectors(
 id uuid PRIMARY KEY, environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 protocol text NOT NULL CHECK (protocol IN ('smb','nfs')),
 listen inet[] NOT NULL,                     -- LAN addresses only; never 0.0.0.0, never a public address
 allow_cidrs cidr[] NOT NULL,                -- clients that may connect
 shares uuid[] NOT NULL DEFAULT '{}', enabled boolean NOT NULL DEFAULT false,
 options jsonb NOT NULL DEFAULT '{}',        -- smb: workgroup, signing required; nfs: squash uid/gid
 state text NOT NULL DEFAULT 'off', state_detail text NOT NULL DEFAULT '', seen_at timestamptz,
 UNIQUE(environment_id, protocol));
-- SMB only: NTLM needs an NT hash per file access password (§8.3).
ALTER TABLE file_access_secrets ADD COLUMN nt_hash text NOT NULL DEFAULT '';   -- sealed, SealFor("fileshare.nt", id, …)
```

## 6. Protocol servers on Core

### 6.1 Listeners

| Protocol | Listener | Default | Notes |
|---|---|---|---|
| SFTP and SCP | One TCP port, `x/crypto/ssh` server; subsystem `sftp` served by `pkg/sftp`'s `RequestServer`; `exec scp -t/-f` handled by a small SCP implementation | Off; `:2222` when turned on | Port 2222 so it never fights the host's sshd. SCP is a switch under SFTP (on by default once SFTP is on), because OpenSSH 9's `scp` already speaks SFTP and only `scp -O` needs the old protocol. |
| WebDAV | **Core's HTTPS port**, path `/dav/` (`golang.org/x/net/webdav` with a custom `FileSystem` and `LockSystem`) | Off | No new port. It gets Core's certificate, `server.Sniff`, the HTTP limits and standby forwarding for free. An optional own port can come later. Refused on plain-HTTP Cores (`TLS=off`) unless `SECURE_COOKIES=true` says a TLS proxy is in front. |
| FTPS | Explicit TLS on `:2121` (AUTH TLS), optional implicit on `:990`; passive data ports `50000–50099` | Off | Library `github.com/fclairamb/ftpserverlib` (MIT). Plain FTP is refused (`534`/`530` before `USER`) unless **Allow Plain FTP** is on (§16.3). |
| SMB, NFS | **Never on Core.** On connector agents only (§8) | Off | |

Each listener is a `fileshare.Listener` started from `leaderWork` (like the SMTP trigger) and also on
standbys as a forwarder (§17). Every listener:

- has a connection cap (default 256 per protocol, 16 per client address), an idle timeout (10 minutes) and a
  handshake/authentication deadline (30 seconds);
- refuses before authentication when the client address is over the sign-in limiter (§9.4), with no banner variation;
- reads the client address directly, or from the signed forwarding preamble on a standby-forwarded connection;
- reports health (listening, connections, last error) to **File Sharing → Protocols** and to Instance health, so a
  port that failed to bind raises an Instance health alert.

**Settings changed** (port, switch, host key) apply within 5 seconds on the active Core without a restart: the listener
loop watches `file_protocols` (LISTEN/NOTIFY with a 30-second poll fallback, as other settings).

### 6.2 Host keys and certificates

- **SSH host key:** an Ed25519 key generated on first enable, sealed in `file_protocols.host_key`, the same on every
  Core (so failover does not change it). The Protocols page shows `SHA256:…` and the `known_hosts` line, with
  **Rotate Host Key** (step-up; the old key is offered alongside for 7 days with the OpenSSH `hostkeys-00@openssh.com`
  extension). An RSA 3072 key can be added for old clients (off by default).
- **TLS (FTPS):** Core's own certificate (`app.Certificates.TLSConfig()`), so ACME renewals apply; or a certificate
  picked from **Settings → HTTPS** for a dedicated name (`files.example.com`). TLS 1.2 minimum. FTPS requires TLS on
  the data channel too (`PROT P`) and TLS session reuse between control and data (the defence against data-channel
  stealing).
- **WebDAV:** Core's HTTPS certificate, or the File Share page's hostname certificate when it has one (§10.4).

### 6.3 Authentication per protocol

| Protocol | Accepts | Username |
|---|---|---|
| SFTP / SCP | `publickey` (file access SSH keys); `password` and `keyboard-interactive` (file access password, LDAP directory password, or a local Share User's account password, §9.2). No agent or X11 forwarding, no port forwarding, no shell, no `exec` other than `scp`. | The WeManageIt username. A key identifies its account, so the username must match the key's owner. `anonymous` for anonymous access (§11.4). |
| WebDAV | HTTP Basic over TLS with the same passwords; **no** session cookies and no CSRF-able state; `Authorization` never logged. | Same. |
| FTPS | `USER`/`PASS` after `AUTH TLS` (explicit) or on an implicit-TLS connection. | Same, or `anonymous`. |
| SMB (connector) | NTLMv2 with an SMB password (§8.3). | Same. |
| NFS (connector) | None per user (NFSv3 `AUTH_SYS`); access by client address only (§8.4). | — |

Every successful sign-in opens a **file session** (in memory on the active Core, id recorded in `file_transfers`)
holding the account, the resolved grants (re-checked every 60 seconds and on every share change, so revoking a grant
or suspending an account cuts the session within a minute), the client address and the protocol.

### 6.4 From a request to a share

- **Namespace.** Every protocol shows the same tree: `/` lists the shares the account may use over that protocol and
  from that address, as folders named by slug; `/finance-drop/2026/q3.xlsx` is `q3.xlsx` under the share's
  `2026` folder. `/` is read-only. An account with a single share can set **Open Directly In** (a
  per-account option) so `/` is that share, for clients that cannot change folder.
- **WebDAV** URLs are `https://core.example.com/dav/<slug>/<path>`; `/dav/` lists shares.
- **Paths** are cleaned once (`path.Clean`, no `..` after cleaning, no NUL, at most 4096 bytes and 255 per name, no
  control characters), then joined under the share root by the backend, which contains them again (`os.Root` on the
  agent, a prefix check plus the remote server's own permissions for remote shares).
- **Agent-backed share:** the operation goes to the share's **file channel** (§7), opened with the share's root and
  read-only flag. One channel per (agent, share, writable) is pooled and shared by sessions.
- **Remote share:** the operation goes to a pooled client connection for the File Connection (§12.1), with the share's
  path as root.
- **Upload Only** grants: `List` returns only entries this account created in this share during the last 24 hours
  (tracked in `file_transfers`), `Open` is refused, and `Create` refuses existing names (the client gets "File
  exists"; the web page offers rename).

### 6.5 As built in F4

Built on branch `claude/file-sharing-f2-11`, not yet released. User documentation:
[FILE-SHARING.md](../FILE-SHARING.md#sftp-and-scp).

**What was built**

- Migration v4: `file_protocols` (rows for sftp, webdav and ftps; `old_host_key`, `old_key_until` and
  `rsa_host_key` added for rotation and the RSA key; `version` for optimistic changes) and `file_page_settings`
  (one row). `GET /api/file-protocols`, `PUT /api/file-protocols/{protocol}` (step-up when turning one on; only
  `sftp` in this version), `POST /api/file-protocols/sftp/rotate-key` (step-up), `GET|PUT /api/file-page` (title and
  help text; the hostname waits for F9).
- `auth.ProtocolPassword` / `ProtocolKey` / `ProtocolKeyLimited` (`internal/modules/auth/protocolauth.go`): the
  web's address limiter (10 a minute), a new lockout factor `files` (5 per network, 50 everywhere), the file access
  password first, then an LDAP Share User's live directory bind (60-second positive cache, linked subject checked,
  groups refreshed) or a local Share User's account password while they have no second factor (whose failures also
  count for the web password factor). Unknown names cost one bcrypt compare like known ones. Audits
  `fileshare.signin`, `.signin.failed`, `.signin.locked`.
- File sessions (`fileshare/session.go`): the namespace of §6.4, access re-read when the grant epoch changes or every
  60 seconds, and a watcher every 5 seconds; a lost account, a revoked or replaced secret (or a new account password),
  or less access to a share the session opened closes the connection.
- The SSH server (`sshserver.go`, `golang.org/x/crypto/ssh`): mlkem768x25519 / curve25519 key exchange,
  chacha20-poly1305 and AES-GCM only; Ed25519, ECDSA, `sk-` and RSA-SHA2 user keys (`ssh-rsa` SHA-1 refused);
  password, keyboard-interactive and public key; `MaxAuthTries` 6; 30 seconds to authenticate; idle timeout; caps per
  listener and per address. Session channels only: `subsystem sftp` (`pkg/sftp` `RequestServer` over `ShareFS`,
  `sftp.go`) or `exec scp -t|-f` (`scp.go`, own implementation with name checks, fuzzed); no shell, no
  forwarding. Rotation offers `hostkeys-00@openssh.com` and answers `hostkeys-prove-00@openssh.com`.
- Listeners (`listeners.go`) on every Core from `cmd/server/main.go`, reloading settings every 5 seconds. A standby
  forwards each connection with `replicas.Tunnel`: an HTTPS `Upgrade: wmi-tunnel` request to
  `/files-tunnel/sftp` signed exactly like forwarded requests; `replicas.Accept` checks it and marks the request
  (`replicas.Forwarded`), and the active Core hijacks the connection and serves it with the client's address.
- `/files-api/me` carries `connect` (host, port, fingerprint, command) for My Access; the File Share page's title and
  help text come from `file_page_settings`.
- Web: **File sharing → Protocols** (administrators) after `protocols.html`: the SFTP and SCP panel and the File
  Share Page panel.
- Tests: `internal/server` `TestSFTP` against a real agent with the `x/crypto/ssh` client and `pkg/sftp` client
  (and, with `WMI_OPENSSH_TEST=1`, OpenSSH's own `sftp` and `scp -O`); `fileshare` `TestParseSCP`,
  `TestSCPHeader` and two fuzz targets.

**Departures, and why**

- **Rotation answers with the old key for 7 days** and announces the new one, instead of offering both in the
  handshake: `x/crypto/ssh` holds one key per algorithm. During those days clients see the old fingerprint; the
  Protocols page and My Access say which key answers.
- **Settings reload by polling** every 5 seconds (and at once on the Core that saved them), not LISTEN/NOTIFY.
- **No refusal before the handshake** for an address over the limiter: the limiter counts each password attempt, so a
  check at connect time would count connections. Attempts over the limit fail like wrong passwords.
- **Listener health** is on the Protocols page only; an Instance health alert for a port that failed to bind is not
  raised yet.
- **SFTP limits:** resuming an upload part-way through, appending, truncating, links and cross-share moves are refused;
  `setstat` of times and modes is accepted and ignored (so clients do not report failures).
- **Anonymous SFTP** waits for links and anonymous access (F5).
- **Omitted screens** (no mockup): none beyond the mockup's WebDAV, FTPS and connector panels, which arrive with
  their phases; the hostname field shows the stored value read-only until F9.

### 6.6 As built in F8 (FTPS)

Built on branch `claude/file-sharing-f2-11`, not yet released. User documentation:
[FILE-SHARING.md](../FILE-SHARING.md#ftps).

**What was built**

- `fileshare/ftps.go`: `github.com/fclairamb/ftpserverlib` v0.32.7 (MIT; brings `github.com/spf13/afero` v1.15.0,
  Apache-2.0) with a driver over file sessions, as SFTP: list, download (REST for downloads), upload through
  `ShareFS.Create` committed at the end of the transfer and dropped when the library reports an interrupted one,
  mkdir, rename inside a share, delete. Explicit TLS on `listen`, implicit TLS on `options.implicitListen`, both with
  Core's certificate (`certificates.TLSConfig`), TLS 1.2 minimum. Passive range and passive address options;
  connection caps and idle timeout as SFTP. `ftps` is now editable in `file_protocols`.
- TLS required on control and data for everyone (`PreAuthUser` sets it per connection); with `allowPlain` (step-up)
  the server accepts plain connections but refuses a named account at `USER`, before its password; plain anonymous
  sessions use protocol `ftp`, which a share must list in its anonymous protocols.
- My Access lists FTPS. Web: the FTPS panel on Protocols after `protocols.html`.
- Tests: `internal/server` `TestFTPS` with `github.com/jlaffaye/ftp`: explicit and implicit TLS, web password
  refused, list, download, upload (3.6 MB), resumed upload refused, mkdir, rename, delete, root read-only, traversal,
  named account refused on plain, anonymous over FTPS and (with Allow Plain FTP) plain, read-only, Activity protocols;
  then the F6 FTPS client against it: a pinned-certificate File Connection, test, download, a gateway share, and an F7
  transfer from the connection into a share. `fileshare` `TestFTPSOptions`.

**Departures, and why**

- **Active mode is off** (`DisableActiveMode`): `PORT` would let a client make Core connect anywhere.
- **Upload resume** (`REST` + `STOR`, `APPE`) is refused, as for SFTP, rather than continuing part files.
- **TLS session reuse** between control and data is not enforced (the library does not offer it); the data connection
  must come from the control connection's address instead (`PasvConnectionsCheck`).
- **Passive listeners bind every interface** (the library listens on `0.0.0.0`); the listen addresses are honoured.
- **No certificate choice** (§6.2's dedicated certificate): FTPS serves Core's certificate; it comes with F9's
  hostname.
- **Standbys do not listen** for FTPS (no forwarding), as agreed in §17.

## 7. The streaming transfer path (phase F1, first)

### 7.1 Why

The agent route today is task-per-request: a read is one `host` task whose result comes back in ≤256 KiB signed POSTs
and is capped at 8 MiB (`hostinfo.MaxFileBytes`); a write is one task whose content is a staged artifact downloaded
in one GET, capped at 64 MiB. Each operation pays a long-poll round trip. That cannot serve an SFTP client that pipelines
32 reads of 32 KiB at arbitrary offsets, a 20 GiB upload, or a resume.

### 7.2 Design: SFTP over the agent's signed WebSocket

- A new terminal mode **`files`** (`terminal.Spec{Mode: "files", Files: &FilesSpec{…}}`). Core calls the existing
  `agents.Module.Terminal()`; the agent receives the task on its poll and opens the **signed WebSocket back to Core**
  (`terminalSocket`, subprotocol `wmi-files.v1`). No agent listener, no new transport.
- Over that byte stream the **agent runs `pkg/sftp`'s `RequestServer`** with handlers written for the agent:
  - every path goes through `os.Root` opened at `-host-root` + the share path, so `..` and symbolic links cannot leave
    the share (links inside the share are shown as links and never followed for writes; reads of a link that resolves
    outside fail with "Permission denied");
  - `readOnly` refuses every write request in the agent itself;
  - the hostinfo refusals stay (root itself, `/proc`, `/sys`, `/dev`), and the agent refuses the
    Security 19 protected list unless the spec says `allowSystem` (signed, so only Core can say it);
  - writes go to a hidden part file `.wmi-part-<id>` in the same folder; `Commit` (SFTP `close` after a full write,
    or an explicit extended request `wmi-commit@wemanageit`) renames it into place keeping mode and owner of a
    replaced file, as `hostinfo/change.go` does;
  - extended requests: `wmi-hash@wemanageit` (SHA-256 of a range, for verify and resume), `wmi-usage@wemanageit`
    (quota scan), `statvfs@openssh.com`.
- **Core runs `pkg/sftp`'s client** on its end, with concurrent reads and writes (`UseConcurrentReads`,
  `UseConcurrentWrites`, 64 outstanding requests, 256 KiB packets) for throughput over high-latency links.
- **The spec is signed** like every task (`FilesSpec{Root, ReadOnly, AllowSystem, Share, Session, IdleSeconds}`), so
  the agent checks it came from Core.
- **Lifetime:** a channel closes after 2 minutes idle; at most 8 channels per agent (a limit on the agent too,
  `-files-channels`), queued fairly per share beyond that.
- **Agent version gate:** an agent that answers "Unknown terminal mode" gets *Upgrade this server's agent to share
  files*; the old task path keeps working for the Files tab.
- **Containment in depth:** the agent enforces the root and read-only flags it was given; Core enforces grants,
  levels and quota. A compromised Core can still open any root on any agent with Host Management (it can today, §16.1).

### 7.3 Docker volumes

The channel's root is the volume's `Mountpoint` as seen by the agent: `/var/lib/docker/volumes/<name>/_data` on a
systemd agent with `-host-root /`, or `/host/var/lib/docker/volumes/<name>/_data` in the container install. The
systemd unit's `ProtectSystem=strict` makes it read-only unless `ReadWritePaths` includes it; the container install's
`/:/host:ro` makes it read-only. The share page shows **Read Only on This Server** with the fix (§18).

### 7.4 Resume

- **SFTP and SCP clients** resume by writing at an offset (`reput`, `put -a`). Core keeps the part file of an
  interrupted upload for 24 hours (`file_upload_parts`), keyed by share, path and account. A later open of the same path
  for writing at offset = part size, by the same account, appends to the part file; anything else starts a new part.
  `Commit` happens when the client closes after writing the declared or final size. Expired parts are removed by a
  daily sweep on the agent (through the channel) — removal of a WeManageIt temporary file, not user data.
- **FTPS:** `REST` + `STOR`/`APPE` and `REST` + `RETR`, same part files.
- **WebDAV:** downloads support `Range`. Uploads are whole-file `PUT`s (WebDAV has no standard resumable upload);
  large uploads should use the web page or SFTP.
- **Web page and links:** resumable uploads in 8 MiB chunks: `POST /files-api/uploads` (creates the part, returns
  its id), `PATCH /files-api/uploads/{id}` with `Upload-Offset` (tus-style; the browser retries the last chunk after
  a network drop and asks `HEAD` for the offset), `POST /files-api/uploads/{id}/commit` with the whole-file SHA-256
  the browser computed (checked with `wmi-hash@wemanageit` before the rename). Downloads use `Range`.
- **Between Core and agent** a broken WebSocket is reopened and the SFTP client re-issues the outstanding requests at
  their offsets; the protocol client sees a stall, not an error, for up to 30 seconds.

### 7.5 What the Files tab gets in F1

The admin Files tab switches its agent route to the channel when the agent supports it: downloads and uploads without
the 8 MiB / 64 MiB limits (the 1 MiB editor limit stays), with resumable uploads. Shippable alone.

### 7.6 As built in F1

Built, not yet released. User documentation: [FILES.md](../FILES.md#via-agent); transport and security:
[Security 12](../security/12-agents-transport.md#file-channel).

**What was built**

- Terminal mode `files` with a signed `FilesSpec{Root, ReadOnly, IdleSeconds}` (`internal/terminal`), opened by
  `agents.Module.Files`; a server waiting for approval is sent only read-only channels (`readOnlyTask`).
- On the agent, `internal/filechannel` serves `pkg/sftp`'s `RequestServer` over `os.Root` at `-host-root`. Every
  change goes through `hostinfo` (`changeable`, so the root, `/proc`, `/sys`, `/dev` and the protected list of
  `protect.go` apply, also through links; `Mkdir`, `Rename`, `Delete`, `Chmod`, `Commit`). Part files are opened
  with `openat(O_NOFOLLOW)` and checked on the descriptor (regular, the agent's own, one link); mode and owner are set
  through the descriptor; reads take regular files only and never block on a FIFO. Part files are hidden from
  listings, also the host task's.
- WeManageIt extended requests: `wmi-change`, `wmi-commit`, `wmi-hash` (SHA-256 of a range) and `wmi-abort`, framed
  beside SFTP because `pkg/sftp` has no custom extended requests on either side.
- At most 8 channels per agent (separate from terminal slots); 120 s idle by default, 10 minutes at most.
- Core: a channel pool in `fileshare` (one read-only and one writable channel per agent, closed after 90 s idle,
  agents without the channel remembered for a minute), migration v1, and resumable uploads
  (`POST …/host/files/uploads`, `PATCH …/uploads/{upload}?offset=`, `POST …/commit`, `DELETE …` to cancel).
  Core keeps an incremental SHA-256 of what it received and compares it with the agent's `wmi-hash` before the commit.
- Files tab: `GET …/host/files/download` streams any size; `PUT …/content` streams; uploads go in 8 MiB pieces with
  retries and offset resync, and fall back to one-piece uploads on 501. Agents without the channel keep the task path
  with its limits. No new UI beyond removing the size-limit messages.

**Departures from §5.1 and §7, and why**

- **Packets of 32 KiB, not 256 KiB:** `pkg/sftp`'s server caps reads at 32 KiB; 64 concurrent requests per file give
  the throughput instead.
- **Subprotocol:** the channel reuses the terminal WebSocket's `wmi.agent-terminal.v1` rather than a new
  `wmi-files.v1`; the mode in the signed spec tells the agent what to serve.
- **No `-files-channels` flag:** the limit is fixed at 8, with no fair queueing per share (no shares yet).
- **No `AllowSystem`, `Share` or `Session` in the spec:** the protected list of `protect.go` always applies, and
  only `Root: "/"` is accepted until shares need sub-roots.
- **No `wmi-usage` or `statvfs@openssh.com`:** nothing in F1 needs them.
- **No reconnect of a broken WebSocket with re-issued requests:** a broken channel fails its requests, the web page
  retries the piece, and the pool opens a new channel.
- **Offset as `?offset=` with a 409 answer carrying `received`,** not an `Upload-Offset` header and `HEAD`.
- **Browser SHA-256 optional and not sent by the web page:** Core checks its own digest against the agent's.
- **Sweep driven by Core** (hourly, in leader work, in its own goroutine), not a daily sweep on the agent; parts are
  left while Host Management or Allow File Changes is off.
- **No `Range` on downloads.** Files over 64 MiB are saved through a direct link, so failures there show as browser
  download failures. Size-0 pseudo-files stream without `Content-Length`, up to 64 MiB; a growing file is sent as the
  size it had.
- **Plain SFTP writes** into an existing file only as whole-file replacement (truncate or exclusive create).
- **The editor's `GET …/content`** still uses the host task (8 MiB), as the editor is limited to 1 MiB anyway.
- **Agent version gate:** older agents are not told to upgrade; the Files tab falls back to the task path silently,
  and resumable uploads answer 501.
- **Schema:** the extra `options` column, the foreign key and the `touched_at` index (§5.1).

### 7.7 As built in F2

Built on branch `claude/file-sharing-f2-11`, not yet released. User documentation:
[FILE-SHARING.md](../FILE-SHARING.md).

**What was built**

- Migration v2 (`file_shares`, `file_share_grants`, `file_transfers`), the right `files.share`, and the management API
  of §15.1 for shares, grants, usage, Activity and the summary (`internal/modules/fileshare/shares.go`, `grants.go`,
  `api.go`), with catalog entries.
- **Sub-root channels.** `FilesSpec.Root` may now name a share's folder. The agent requires that the folder resolves
  to itself under the host root (no link along its path), opens it as a second `os.Root`, and serves reads from it;
  changes and the extended requests map share paths to host paths and go through `hostinfo` after checking that the
  resolved parent lies inside the share (`internal/filechannel/server.go`, `toHost`). A new `wmi-usage` extended
  request walks the share (at most a million entries). Core's pool is keyed by agent, root and read-only.
- The resolver (`access.go`): grants of a person, their WeManageIt groups (the everyone group for `kind = 'person'`)
  and directory groups (from `auth_identities.groups`), filtered by expiry, address and protocol, the highest level
  winning; capped by the share's read-only flag, Host Management, Allow File Changes and Mount Changed; checked on
  every request.
- The `FS` interface (`fs.go`) with `agentFS` over the file channel, and `ShareFS` (`sharefs.go`) applying levels,
  hidden files, quota, the largest file, Upload Only's own-uploads view, and Activity (`file_transfers` plus one audit
  entry per transfer or change).
- The File Share page's API (`portal.go`, `/files-api/…`, behind the session and the CSRF and origin checks) and its
  web app (`web/files.html`, `web/src/files-portal/`): My Shares and the File Browser with resumable uploads (the F1
  part files, keyed by share), ranged downloads, streamed zip downloads (10 GiB, 100,000 entries), New Folder, Rename,
  Move and Delete. A minimal sign-in form is on the page; people with a second factor finish on the main sign-in.
- The File Sharing workspace with the **Shares** page (list, New Share and Edit Share, share detail with the Access and
  Activity tabs, Grant Access and Edit Access) after the mockups. **File Share** in the account menu for anyone with a
  grant or the right.
- Usage scans every 10 minutes for shares not measured within the hour, and Activity pruned after 90 days, in the
  leader loop.

**Departures, and why**

- **Volume shares are read-only** on every agent: the agent's protected list covers `/var/lib/docker`, and changing
  that list is a security decision outside this phase. The mockups' *Read Only on This Server* state is always shown.
- **`environment_id` is `ON DELETE SET NULL`**, not `RESTRICT`, with the check allowing no server only for an archived
  share: an active share keeps its server (removing it answers 409 and says to archive its shares), and an archived one
  lets it go, since shares cannot be deleted. Such a share cannot be restored.
- **Extra columns:** `file_shares.mount_changed`, `file_transfers.who` and `.detail`, and a check on
  `max_file_bytes`.
- **Grants are checked on every request** rather than cached with an epoch per session; the epoch counter exists for
  the protocol servers (F4).
- **Changes have a small race window** against local users on the server: Core checks a change's folder, then the
  agent applies it with `hostinfo`'s own checks. A local user who swaps a folder inside a share for a link in between
  can redirect that one change within what the agent may write anyway. Reads are race-free (`os.Root`). Documented
  in FILE-SHARING.md.
- **Omitted screens** (no mockup): none in F2. The share detail's **Links** and **Protocols** tabs come with F5 and F4;
  the sidebar's **Links** and **File Activity** entries in the mockups point at the share detail and have no page of
  their own, so they are not built.

## 8. The LAN connector for SMB and NFS

### 8.1 Shape

- **Agreed:** SMB and NFS are never exposed on Core's public address. An agent on the customer's network presents the
  shares it is given to that LAN, and carries the traffic to Core through its existing encrypted connection.
- **Transport:** the connector is a long-lived terminal-mode task **`connector`**: the agent opens a signed
  WebSocket to Core and runs a multiplexed stream protocol over it (yamux-style framing:
  `github.com/hashicorp/yamux`, MPL-2.0, or a 200-line in-house framing, chosen when phase F10 starts). On the agent, the SMB or NFS front end turns
  each client operation into a call on a `fileshare.FS` that lives on **Core**, reached over that stream. Core does the
  sign-in check, grants, quota and audit, exactly as for Core's own listeners. The agent is a protocol front end, not
  a decision maker.
- **Local data:** when the share's source is on the connector agent itself, data still
  flows through Core in v1 (one path, one audit, one permission check). A later optimisation can let the agent serve
  reads locally after Core authorises each open.

### 8.2 The agent listens (the first time)

Listening is a change to the agent's trust model (`transport.go`: no agent listeners). So:

- **A local agent option** `-file-connector` (`WMI_FILE_CONNECTOR=smb,nfs`), off by default and set only by whoever
  installs the agent (`install.sh --file-connector smb`). Core cannot turn it on: a compromised Core cannot open ports
  on servers whose owner did not agree.
- **Bind addresses** are chosen in Core from the agent's reported interfaces and must be private (RFC 1918, ULA,
  CGNAT is refused); the agent refuses a public or wildcard address whatever Core sends.
- **Client allowlist** (`allow_cidrs`) is required and enforced by the agent before any protocol byte is read.
- The **Connectors** panel on the Protocols page shows each connector's state: *Listening On 10.20.0.15:445 ·
  3 Clients*, *Agent Option Missing*, *Port in Use*, *Agent Too Old*.

### 8.3 SMB

- **Library (§19, decision 8):** there is no mature pure-Go SMB2/3 server. Decided: adopt and harden a Go SMB2 server
  (for example the `go-smb2` server fork used by `macos-fuse-t`) with SMB 3.1.1 only, signing and encryption required,
  SMB1 never, and a fuzzing harness before release. Samba in a container next to the agent was rejected (far more
  moving parts). SMB is the last phase and is dropped in favour of WebDAV mounts if the library work does not hold up.
- **Authentication:** NTLMv2 verifies a challenge-response computed from the **NT hash** of the password. A bcrypt hash
  cannot check it, and an LDAP directory password cannot be checked live (the server never sees it). So SMB needs:
  - an **SMB password** per account: the file access password, whose NT hash is kept sealed when the person sets or
    changes it while SMB is on (`file_access_secrets.nt_hash`). An NT hash is password-equivalent for SMB, so it is
    sealed with the master key and never leaves Core; the connector forwards the challenge and response to Core, which
    verifies them;
  - LDAP and SSO users use a file access password for SMB, never their directory password (until an AD join, later).
- **Share names:** each share the connector presents is an SMB share named by its slug.

### 8.4 NFS

- **Library:** `github.com/willscott/go-nfs` (Apache-2.0, NFSv3 over a `billy.Filesystem`) on the agent.
- **No per-user authentication** in NFSv3 (`AUTH_SYS` trusts the client's claimed uid). So NFS access is per **client
  network**, not per person: the connector's NFS export of a share is a grant to a CIDR, with all access squashed to one
  identity (the share's NFS identity, a Share User or a service identity chosen by the administrator),
  read-only by default. This differs from every other protocol (§19, decision 9).
- NFSv4 with Kerberos is later, if ever.

### 8.5 As built in F10 (NFS)

- **Transport, no framing library:** the connector is terminal mode `connector` (signed task, the agent's signed
  WebSocket back to Core, `agent-connector` in the live sockets). Over it **Core serves SFTP** (`pkg/sftp`'s
  `RequestServer`, the same handlers as Core's SFTP server) and the agent is the SFTP client. SFTP multiplexes requests
  itself, so neither yamux nor an in-house framing was needed.
- **Agent** (`internal/fileconnector`, `internal/agent/connector.go`): `-file-connector nfs` (`fileconnector.Enabled`
  refuses smb). `Listen` checks the spec (option, 1–8 private `ip:port`, 1–64 private client networks within one RFC
  1918/ULA range; `internal/lanaddr`) and opens the listeners before Core is told the connector is ready, so an address
  in use is reported as such. `go-nfs` (v0.0.4, Apache-2.0) serves NFSv3 + MOUNT on each listener over a read-only
  `billy.Filesystem` (go-billy v5.9.0, Apache-2.0) on the SFTP client: no write capability (ROFS), modes 0444/0555,
  owner uid/gid from the spec, open files kept 10 s and stats 2 s so a burst of READs is one open (one Activity entry).
  The listener closes connections from outside `allowCidrs` before reading, holds at most 64, drops a client idle for
  15 minutes, and closes them all when the connection to Core ends. One connector per protocol: a new connection
  replaces the running one. Mounts of `/` or `/<slug>`; `AUTH_NULL`.
- **Core** (`connectors.go`): migration v9 `file_connectors` (as §5.8, with `listen text[]` of `ip:port`,
  `identity_id`, `created_by`, `created_at`, `updated_at` and `version`; no `nt_hash`). Admin API with step-up when
  turned on, audits `fileshare.connector.create|update`, and `GET /api/file-connectors/servers/{environment}` (task
  `file-connector-info`). The leader (`StartConnectors`, every 15 s and on save) keeps one connection per enabled
  connector, retries a failed one after a minute, and records the state from the agent's refusal (option-missing,
  agent-too-old, port-in-use, offline, error). The connection's file session uses the identity's grants with protocol
  `nfs`, only the presented shares, read-only (Create/Modify/Manage removed; shares without Download dropped), without
  a client address (grants with an address list do not apply).
- **Departures:** read-only always (NFS writes arrive as unaligned offset writes that Core's SFTP accepts only as
  whole-file replacement); no client counts in the state; no NFS client for File Connections (Linux exports require
  a privileged source port by default, which Core as a non-root container cannot use, and `go-nfs-client` is
  unmaintained); the identity is required (no per-share NFS identity); Docker-method agents cannot be connectors.
- Tests: `internal/fileconnector` (checks, a real NFS client against an in-memory SFTP tree, allowlist, Core gone) and
  `internal/server/connectors_test.go` (TestNFSConnector end to end with a real agent and go-nfs-client;
  TestNFSConnectorOptionMissing); `TestInstallFileConnector`.

### 8.6 Decision in F11: SMB dropped

Phase F11 was to adopt and harden a Go SMB2 server (§8.3) and add an SMB client, and the plan allowed dropping SMB "in
favour of WebDAV mounts if the library work does not hold up". It does not hold up, so **SMB is dropped**:

- The candidates are not a sound base. `hirochachacha/go-smb2` (BSD-2) is a **client**, and the server code derived
  from that family (such as the fork named in §8.3) is single-purpose, has no release process or security record,
  and was not written to face hostile clients. We found no maintained pure-Go SMB2/3 server offering SMB 3.1.1 with
  signing and encryption. Hardening one into something we could expose to a whole network
  (signing and encryption required, NTLMv2 with Core verifying sealed NT hashes, a fuzzing harness, compound and
  credit handling, oplocks and leases) is a project of its own, not a phase.
- Shipping a weak SMB server would undo the point of the LAN connector: the agent's listener faces every machine on
  the network, and SMB's attack surface is large.
- Consequences: no `smb` connector (API 400; the agent's `-file-connector smb` and the installer refuse it), no
  `file_access_secrets.nt_hash` column, no SMB client for File Connections (an SMB client without the server was not
  worth a library on its own; mounting the SMB server on an agent's server and sharing the folder covers it).
  `file_connectors.protocol` keeps `smb` in its check so a later version can add it without a migration.
- Windows and macOS clients use WebDAV (Map Network Drive / Connect to Server), SFTP or FTPS; documented in
  FILE-SHARING.md#smb. Revisit if a maintained, audited pure-Go SMB 3.1.1 server appears.
- **Libraries:** `github.com/willscott/go-nfs` v0.0.4 (Apache-2.0), `github.com/go-git/go-billy/v5` v5.9.0
  (Apache-2.0), and their dependencies `github.com/hashicorp/golang-lru/v2` v2.0.7 (MPL-2.0, used unmodified) and
  `github.com/rasky/go-xdr` (ISC); `github.com/willscott/go-nfs-client` (BSD-2) in tests only.

## 9. Share Users and sign-in

### 9.1 The account kind

- `users.kind = 'share'`, with `role = 'viewer'` stored only because the column is `NOT NULL` (guests do the same).
  **The role never counts:** `authorize` gets a `shareAllowed(r)` allowlist next to `guestAllowed(r)` that admits only
  `/files-api/…`, `GET /api/me`, `GET|DELETE /api/me/sessions…` and the password and factor routes of `/api/me`.
  Everything else answers 403. A test walks every catalog route as a Share User and expects 403 (§16.5).
- Share Users appear in **Identity & Access → Users** with the kind tag **Share User**, can be suspended (which cuts
  their file sessions within a minute) and are never removed by the expiry sweep: at expiry they are **suspended**
  (house rule: no deletes; removal stays a manual administrator action).
- They can be members of WeManageIt groups (for grants), but group roles and rights never apply to them.
- **File Sharing → Share Users** is the same accounts filtered, with the share-specific columns (source, shares,
  last protocol use, expiry).
- Signing in at the main address sends a Share User to the File Share page (§10.1).

### 9.2 Local Share Users

- Created by an administrator or a `files.share` holder: Username, Display Name, Email, Expires, Sponsor, and
  **Password** (set now, or **Send Invitation** using the existing invitation flow) and/or **SSH Keys**.
- **Self-service** (on by default): they may change their password, add and revoke SSH keys and set a separate file
  access password on **My Access**.
- **Protocol passwords:** a local Share User may use their account password on protocols (they have no SSO, and
  two-factor is optional for them). If they turn on two-factor on the File Share page, protocols stop accepting the
  account password and require a file access password or a key (the same rule as regular users, §9.5).

### 9.3 LDAP Share Users

- An LDAP or AD provider can be marked **Share Users From This Directory** (policy flag `shareUsers`, like `guests`).
  A directory account signing in to the File Share page becomes (or links to) a Share User.
- **Protocols:** the directory password, checked **live** with the existing `directorySearch` (bind as the user) on
  every sign-in, with a 60-second positive cache keyed on a hash of the password (so an SFTP client that
  opens 8 connections does not cause 8 binds). Directory groups refresh from `RunDirectorySync` and on each live bind.
- A disabled directory account fails the next bind; the cache keeps a session open for at most 60 seconds more.

### 9.4 Limits and lockout (shared with web sign-in)

- The **address limiter** (`limiter.hit`, per address or IPv6 /64) is the same instance the web sign-in uses, so
  attempts over SFTP, FTPS, WebDAV and the web all count together for one address.
- The **account counter** is the same `auth_failures` table. Protocols use their own factor
  (`files`), so 10 wrong SFTP passwords lock that account's **protocol** sign-in with the same growing lockout and
  identity alert, but do not lock the person out of the web app (otherwise anyone who can reach port 2222 can lock an
  administrator out of the web UI). The web password factor still counts protocol failures that used the account
  password (local Share Users). §19, decision 7.
- Unknown usernames behave like real ones (same timing: a dummy bcrypt compare; same messages).
- **SSH keys** are not rate limited per account (a wrong key costs nothing), but an address offering more than 20
  keys in one minute is limited.

### 9.5 Regular users, SSO and two-factor

- **Agreed:** a regular user who signs in with SSO (OIDC, SAML) or has two-factor uses a **file access password** or
  an **SSH key** on protocols, never the web password.
- **Decided (§19, decision 10):** this applies to every regular user, with or without two-factor. Protocols cannot ask for a
  second factor, so the web password on a protocol is a way around two-factor policy and around step-up; a separate
  secret is also revocable without touching web access.
- SSO users (regular or Share User) set their file access password and keys on the File Share page after signing in
  with SSO. The page asks for a fresh SSO sign-in (`max_age`/`prompt=login`, the existing step-up) before showing the
  form.
- File access passwords are generated by default (24 characters, shown once, **Copy**), or chosen (at least 12
  characters, checked against the existing password policy). Each has an optional expiry.

### 9.6 Groups provision access

- A grant to a **WeManageIt group** covers its current members.
- A grant to a **directory group** (`provider_id` + `directory_group`) covers every account whose `auth_identities`
  row for that provider lists the group (`i.groups && ARRAY[…]`, as `GuestAccess` does). With **Share Users From This
  Directory** on, a person in that group can sign in to the File Share page without an administrator creating them
  first: membership provisions the account and the access, and leaving the group removes the access at the next sync
  or sign-in.

### 9.7 As built in F3

Built on branch `claude/file-sharing-f2-11`, not yet released. User documentation:
[FILE-SHARING.md](../FILE-SHARING.md#share-users) and [AUTHENTICATION.md](../AUTHENTICATION.md).

**What was built**

- `users.kind = 'share'` and `shareAllowed` (`internal/modules/auth/shareusers.go`), checked in `authSession` next to
  guests: `/files-api/…`, `GET /api/me` and its account, security, assurance and session routes, the password,
  TOTP, passkey, recovery and step-up routes, `PUT /api/me/profile` and `/api/me/file-access…`. Everything else is
  403 *"Share Users open the File Share page only"*; role and elevations are forced to viewer. `HasRight` is false
  for them, role changes are refused, and group roles and provider mappings skip them. Sessions last at most 12 hours.
  `TestShareUsers` walks every non-public catalog route as a Share User (made an administrator in the database) and
  expects that 403.
- `GET /api/me` carries `kind` and, for Share Users, `home: "/files/"`; the main web app sends them there.
- Migration v3: `share_users`, `file_access_secrets` (with `last_via` and a check tying each kind to its columns)
  and `file_share_pending` (an SSO invitation's first grants, applied when the account first appears).
- The API of §15.1 for Share Users and secrets, `/api/me/file-access` and `/files-api/access` (the same handlers),
  plus `GET /api/share-users/providers` and `/directory` (look a directory account up with the search bind) and
  `POST /api/share-users/{id}/password` (set or generate; ends their sessions).
- Local Share Users with **Send Invitation** (a 72-hour set-up link: `auth_password_resets.purpose = 'setup'`, which
  the reset confirmation accepts for a Share User without a password; it opens the main sign-in page's reset form),
  **Set Now** (generated, shown once) or **No Password** (keys only); LDAP Share Users linked to their directory
  entry at creation (`auth_identities` and `auth_directory_users`), signing in through the existing directory
  sign-in; SSO Share Users through an invitation of kind `share` (`auth_invitations.kind`), turned into a Share
  User by `consumeInvitation`. Provider policy `shareUsers` (not with `guests`) makes new SSO sign-ins Share Users
  and lets a directory provision Share Users at their own sign-in (never by sync).
- File access passwords (generated: 24 characters from a look-alike-free alphabet in groups of four, about 139 bits;
  or chosen, 12–72 bytes; bcrypt at `auth.PasswordCost`; one active per account) and SSH keys (ed25519, ECDSA,
  RSA ≥ 3072, the FIDO `sk-` variants; options and multiple keys refused; stored without the comment; SHA256
  fingerprint unique among active keys). Adding one needs `auth.Recent` (a sign-in within five minutes or a
  step-up); revoking does not. `CheckFileAccessPassword` (constant work: a dummy compare when there is none) and
  `KeyOwner` (constant-time comparison of the stored key) are ready for the protocol servers (F4).
- The expiry sweep (every minute, leader loop) suspends expired Share Users with the reason *Expired* and ends their
  sessions; nothing is removed.
- Web: **File sharing → Share Users** (list, filters, New Share User for the three kinds with SSH keys and Initial
  Access, Edit in the same dialog, row actions) after `share-users.html`; **My Access** on the File Share page
  (`/files/~access`) after `portal-access.html`; the **Share User** tag in Identity & access → Users.

**Departures, and why**

- **Email and expiry live on `users`** (`users.email`, `users.expires_at`), not `share_users`: sign-in, the session
  check and the reset flow already read them there.
- **`share_users` rows are optional.** Accounts a provider makes (policy `shareUsers`) have none until an
  administrator edits them; their source is read from their identities.
- **The sign-in answer does not carry `home`**; `GET /api/me` does, which the app reads right after every sign-in.
- **Idle timeout** for Share User sessions follows the instance's session policy; only the 12-hour cap is specific.
- **Step-up on My Access** is a fresh sign-in: the page offers **Sign In Again** rather than the main app's step-up
  dialog (no mockup for one on the File Share page).
- **Omitted screens** (no mockup): an administrator's view of one Share User's secrets (the API has it; the list shows
  counts), a Share User detail page, and a set-up page on the File Share page (the emailed link uses the main sign-in
  page's existing reset form). The **Connect** panel on My Access is built and fills in with F4.
- **The design's "group roles never apply"** is enforced in `recomputeGroupRole` and mappings; group *grants* still
  apply, as designed.

## 10. The File Share page

### 10.1 Where it is

- **Default:** `https://core.example.com/files/` (path configurable once). A second Vite entry
  (`web/files.html`, `web/src/files-portal/`) builds a small React app that reuses the Graphite tokens, the
  `FileManager` table and `paths.ts`, not the main shell. Its API is `/files-api/…`.
- **Optional hostname** (`files.example.com`) with its own certificate, proved and served as status domains are
  (§10.4).
- A Share User who signs in at `/` is sent to `/files/` (the sign-in answer carries `"home": "/files/"`); a
  regular user sees **File Share** in the account menu when they hold any grant.

### 10.2 Screens

1. **Sign In:** username and password, the SSO buttons of providers that allow Share Users or regular users, and
   *Forgot Password* for local accounts. The same sign-in API as the main app; the page title and logo come from
   `file_page_settings`.
2. **My Shares:** cards or rows per share with level, expiry, size and quota, and **Open**.
3. **File Browser:** breadcrumb, Upload (drag and drop, resumable), New Folder, Download (files; folders as a streamed
   zip, capped at 10 GiB), Rename, Move, Delete (with the Files tab's confirmation rules), **Share Link**
   for Manage grants, and a quota bar.
4. **My Access:** file access password (set, generate, revoke, expiry), SSH keys (add with name and optional expiry,
   fingerprint, last used, revoke), and **Connect** instructions per protocol the account may use: host, port,
   username, the SSH host key fingerprint to compare, and ready commands (`sftp -P 2222 alice@files.example.com`,
   WinSCP and Cyberduck settings, the WebDAV URL and how to map it in Windows and macOS, `curl` for FTPS).
5. **Links** (Manage grants): the links they created, with downloads, expiry and **Revoke**.

### 10.3 Sessions

The same `sessions` table and cookie; a Share User session is limited by `shareAllowed`. `SameSite=Strict`, the
`__Host-` prefix when Secure. Idle timeout 30 minutes and absolute 12 hours (shorter than the app's).

### 10.4 Custom hostname

As status domains: an administrator enters the hostname, adds the `TXT` record `_wemanageit-files.<name>` (or points
DNS at the configured targets), Core verifies it, pushes it to the certificates module and requests the certificate.
On that host only `/files/…`, `/files-api/…`, `/s/…` (links), `/dav/…` (when WebDAV is on) and the two well-known
paths answer; the main app, `/api/`, agents, SCIM and webhooks are not found there (a `FileHosts` wrapper next to
`StatusHosts` in `server.go`). A name same-site with Core needs the `sameSite` confirmation, as in Security 13.

### 10.5 As built in F9

- Migration v8 adds `checked_at`, `verified_at`, `check_txt`, `check_routing`, `check_error` and `same_site` to
  `file_page_settings`; the LAN connectors' migration becomes v9 (§5.8).
- `PUT /api/file-page` takes `hostname` (nil keeps, `""` removes) and `sameSite`. A new name is normalised (lower case,
  IDNA, no port, IP or wildcard, at least one dot), checked against Core's names (`CoreNames`) and status domains,
  needs step-up, gets a new token (`wmi-files-<32 hex>`) and starts `pending`. `POST /api/file-page/domain/verify`
  (admin) checks the TXT record and routing (the well-known proof, HTTPS then HTTP, up to three redirects on the same
  host; tokens compared in constant time) and sets `verified` or `failed`; a verified name stays verified on a failed
  re-check. There is no periodic re-check, and DNS pointing at configured targets is not an alternative to the TXT
  record: both TXT and routing are required.
- `FileHosts` (`hostname.go`) sits between `PreviewHosts` and `StatusHosts`. It caches the state for 15 seconds. On the
  hostname: the proof answers while pending; ACME challenges pass; anything else is 404 until verified; then `/` → 302
  `/files/`, and only `/files/`, `/files-api/`, `/s/`, `/dav/`, `/assets/`, `/icons/`, `/robots.txt`, `/favicon.ico`
  and `POST /api/auth/login|logout` pass. Only password sign-in works there; 2FA and SSO finish on Core's address.
- The certificate goes through `certificates.SetNames("file-share", …)`: `acme` for a public name when Core serves
  TLS, `internal` for a private one, `proxy` when a proxy ends TLS. The panel shows its state; there is no issue date
  in the API, so the panel shows "valid until" instead of the mockup's "issued".
- Tests: `internal/server/filehost_test.go` (TestFileHostname) and `fileshare/hostname_test.go`.

## 11. Public links

### 11.1 Kinds

| Kind | Shows | Can |
|---|---|---|
| **Files** (folder) | A file-list page: name, size, modified; breadcrumbs below the linked folder | Download files (and the folder as zip); upload if **Allow Upload** is on (into the linked folder, never overwriting) |
| **Files** (one file) | The file's name, size and a Download button | Download |
| **Drop Box** | An upload form only, with an optional message from the owner and the size limit | Upload; never list or download; the uploader sees only what they uploaded in this page visit |

### 11.2 Options

Expiry (required; default 7 days, at most the creator's grant expiry and at most 365 days; §19, decision 14), Password
(optional; bcrypt), Download Limit (counts completed downloads of any file; the link stops at the limit), Upload Size
Limit (drop box), Label, **Notify Me** (an email or the creator's notification rules when someone uploads or the
limit is reached).

### 11.3 Tokens and safety

- Token `wms_` + 32 random bytes in base64url (as run links' `wmr_`), only its SHA-256 stored; shown once with
  **Copy**; the list shows the label and the last 4 characters.
- URL `https://files.example.com/s/<token>`. The token is in the path so direct downloads and `curl` work; the pages
  send `Referrer-Policy: no-referrer`, `Cache-Control: no-store`, `X-Robots-Tag: noindex`, and Core's request logging
  and the audit trail redact `/s/<token>` to its hint (`/s/…k3Q9`).
- A password-protected link sets a short-lived cookie (`__Host-wms`, 1 hour, bound to the link id) after the password
  is accepted. Password attempts use the address limiter and a per-link counter: 10 failures lock the link for 15
  minutes and notify its creator.
- Links act **as their creator while they still may**: if the creator's grant is revoked, expires or drops below the
  level the link needs (Read for files, Upload Only for drop boxes), the link stops working (the run links rule).
- Downloads are served with `Content-Disposition: attachment` and `X-Content-Type-Options: nosniff` (never rendered
  inline from Core's origin, so an uploaded HTML file cannot run script there). A preview pane for images
  and PDFs can come later from a sandboxed origin.
- Uploads through links are written as `name (2).ext` on a clash, never overwrite, and are recorded with the link and
  the uploader's address.

### 11.4 Anonymous protocol access

- **Agreed:** per share, an administrator may allow anonymous access over chosen protocols, **read-only by default**.
  Username `anonymous` (any password, or none). Anonymous upload over protocols only when an administrator explicitly
  allows it per share (switch **Allow Anonymous Upload Over Protocols**, step-up, with a warning); otherwise anonymous
  upload is only through a drop-box link.
- Anonymous sessions see only the shares that allow anonymous access, have their own connection cap (32 total)
  and a per-address bandwidth cap whose default is still open (§19, Still open).

### 11.5 As built in F5

Built on branch `claude/file-sharing-f2-11`, not yet released. User documentation:
[FILE-SHARING.md](../FILE-SHARING.md#webdav), [Public links](../FILE-SHARING.md#public-links),
[Anonymous access](../FILE-SHARING.md#anonymous-access).

**What was built**

- Migration v5: `file_share_links` as §5.5 plus `uploads`, `message`, `failures` and `locked_until`, and an index on
  `share_id`; `file_settings` (one row: `anon_conn_mbps` 10, `anon_share_mbps` 50, `anon_sessions` 32; 0 means no
  limit). The migration clears `anonymous.upload` on every share.
- Links (`fileshare/links.go`): token `wms_` + 32 random bytes (base64url), SHA-256 stored, last four characters as
  the hint. Admin API `/api/file-shares/{id}/links` (list, create, revoke) and the File Share page's
  `/files-api/shares/{slug}/links` for Manage grants (their own links; no screen yet). Public routes `/s/{token}/info`,
  `unlock`, `list`, `download`, `zip`, `uploads` (resumable, the link's id as the upload owner); `/s/<token>` itself
  is the File Share app (`files.html`), `no-store` and `X-Robots-Tag: noindex`. Every request re-checks the
  creator's access (a `link` caller: share protocol `web`; grant protocols empty, `web` or `link`; grants with
  addresses never apply) and answers 410 when it no longer covers the link. Downloads are counted atomically when they
  start from byte 0. Password: bcrypt; unlock sets `__Host-wms` (`wms` over plain HTTP), `linkID.expiry.HMAC` with
  a key derived from the master key, for an hour; 10 failures lock for 15 minutes and mail the creator
  (`auth.MailUser`); an address may try 20 a minute (`auth.LinkLimited`).
- Anonymous access (`fileshare/anonymous.go`): `Session` gains anonymous sessions (no account; the shares whose
  `anonymous.protocols` name the protocol, list and download only), counted against `anon_sessions`, with
  `golang.org/x/time/rate` limiters per connection and per share on file reads. SFTP: user `anonymous` with any
  password or none (`NoClientAuth`); WebDAV: Basic user `anonymous`. Settings API `GET|PUT
  /api/file-sharing/settings` (administrators).
- WebDAV (`fileshare/dav.go`): `golang.org/x/net/webdav` at `/dav/` on the public mux, outside the web session
  (cookies removed). HTTPS only (or `Secure` behind a proxy). Basic sign-in through `auth.ProtocolPassword` (protocol
  `webdav`), sessions cached for 5 minutes under an HMAC of username, password and address. `davFS` over the file
  session; PUT checks the announced length before the commit; in-memory lock system with timeouts capped at 600
  seconds; `Depth: infinity` PROPFIND and folder COPY refused; XML bodies capped at 1 MiB; deadlines extended while
  data flows. `webdav` is editable in `/api/file-protocols` (no listen address).
- Web: the share detail's Links and Protocols tabs (`ShareLinks.tsx`, after `share-detail.html`), the Protocols
  page's WebDAV panel, and the public link pages in the File Share app (`LinkPage.tsx`, after `link.html`,
  `link-dropbox.html` and `link-password.html`).
- Tests: `internal/server` `TestLinks` and `TestWebDAV` (the `studio-b12/gowebdav` client, BSD-3-Clause, and
  `pkg/sftp` for anonymous SFTP) against a real agent.

**Departures, and why**

- **Anonymous access is read-only, always** (Kyle's decision), instead of §11.4's optional anonymous upload: the
  share update refuses `anonymous.upload`; drop-box links collect files.
- **Bandwidth caps** default to 10 Mbit/s per connection and 50 Mbit/s per share (decision 11, settled), per Core;
  public links are not throttled.
- **Link password attempts** use their own limiter (20 a minute per address), so they never use up an address's web
  sign-in attempts.
- **No screens without mockups:** the File Share page's own **Share Link** button and a Links screen there are not
  built (the API is); the **Anonymous Access** limits panel on the Protocols page has no mockup and follows the File
  Share Page panel.
- **WebDAV sessions** are not listed on the Protocols page (no listener of their own).

## 12. Client connections and transfer jobs

### 12.1 File Connections

- Protocols in order: **SFTP** (exists, through SSH Servers and `ssh` Credentials), **FTPS** (`github.com/jlaffaye/ftp`,
  ISC, explicit and implicit TLS, pinned certificate option), **WebDAV** (`github.com/studio-b12/gowebdav`, BSD-3, or a
  small in-house PROPFIND client, chosen when phase F6 starts), then **SMB** (`github.com/hirochachacha/go-smb2` client, BSD-2) and
  **NFS** (`github.com/vmware/go-nfs-client`, BSD-2/Apache). S3, Azure and GCS already exist as storage.
- Credentials are ordinary Credentials (`ssh`, a new `password` use for FTPS/WebDAV/SMB, client certificates
  optional), opened as the user who uses them, recorded in the Credential's history, as SSH Servers do.
- **Egress guard** (Agreed, Security 19 M-4): every dial goes through `probe.GuardedDial`, after resolution; metadata
  addresses are never reachable; private, loopback, link-local and CGNAT addresses only for connections an instance
  administrator saved (`admin_saved`), or through an agent (**Via Server**, `via_environment_id`: the connection is
  dialled through that agent's `-tunnel`, for remote servers only that LAN can reach).
- **Browse** in the File Connections page with the same `FileManager` table, admin-only (like SSH Servers), and use
  a connection as a share source (§4) or a Transfer Job end.

### 12.2 Gateway shares

A remote-location share keeps its own grants; users never see the remote credential. The remote server sees Core's
address and the connection's identity, so its own logs name WeManageIt, not the person: Activity is the record of who
did what (§16.4).

### 12.4 As built in F6

Built on branch `claude/file-sharing-f2-11`, not yet released. User documentation:
[FILE-SHARING.md](../FILE-SHARING.md#file-connections).

**What was built**

- Migration v6: `file_connections` as §5.6 plus `saved_by` (whose use of the Credential a gateway share relies on),
  `version`, `last_check`, `last_ok` and `last_result`; the foreign key from `file_shares.connection_id`.
- API (`fileshare/connections.go`): list (with SSH Servers for administrators, read-through), create, read, change
  (version), test, browse and download, for File sharing management. Credential kinds: `ssh` for SFTP, the existing
  `basic_auth` for FTPS and WebDAV (no new `password` type was needed); its allowed hosts must name the host.
  Private addresses (resolved at save) need an instance administrator (`admin_saved`); metadata addresses are refused.
  Pinning reads the certificate at save (SHA-256 of the leaf).
- Clients (`fileshare/remote.go`), pooled per connection, version and identity for 3 idle minutes, every dial
  through `probe.GuardedDialer`: SFTP with `sshdial` and `pkg/sftp`; FTPS with `github.com/jlaffaye/ftp` v0.2.4
  (ISC), up to 4 idle control connections, data connections through the same guarded dialer; WebDAV with
  `github.com/studio-b12/gowebdav` v0.13.0 (BSD-3-Clause) for properties and changes, and plain requests for ranged
  reads and streamed writes (gowebdav buffers writes of unknown length in memory). Writes go to `~wmi-part-<hex>` and
  are renamed on commit; FTPS and WebDAV writes are streams, with up to 64 MiB of out-of-order pieces held.
- Gateway shares: `source remote` with `connectionId` and a folder checked through the connection; `backend` opens
  it as the connection's last saver.
- Web: **File sharing → File Connections** after `connections.html` (without its Transfer Jobs panel, F7), and Remote
  Location in New Share after `new-share.html`.
- Tests: `internal/server` `TestFileConnections`: SFTP and WebDAV connections to this Core's own servers in front of
  a real agent, and gateway shares on both used through the File Share page, SFTP and WebDAV. The FTPS client is
  tested with the FTPS server in F8.

**Departures, and why**

- **Via Server is not built:** an agent's tunnel reaches only its own loopback ports; dialling other LAN hosts needs a
  new, security-sensitive agent capability. The column exists; the API refuses it.
- **Web uploads to gateway shares** answer 501: resumable uploads keep part files on an agent. Protocol uploads work.
- **Dot names:** part files are `~wmi-part-…`, not dot files, because servers that hide dot files (WeManageIt
  itself) refuse them.
- **No delete route** for connections (none in §15.1); a connection in use cannot be removed (foreign key).

### 12.3 Transfer Jobs

- **Agreed:** a Flow node plus a simple schedule, reusing run history and alerts.
- **The File Transfer node** (`flows/filetransfer.go`, `registerNode`): inputs Source and Target (a share, a File
  Connection or a storage location, each with a path), Mode (**Copy**, **Move**, **Sync**), filters (include and
  exclude globs, newer than, larger than), **Overwrite** (never, if newer, always), **Verify** (size, or SHA-256 when
  both ends support it), **Mirror Deletions** (sync only, off by default; deleted files go to the target's
  `.wmi-trash/<date>/` instead of being removed; §19, decision 16), **Dry Run**. Output: counts, bytes, and a list of
  failures. It runs on Core's worker (the node runs where Flows run today; agent-to-agent copies stream Core-in-the-
  middle through both channels).
- **The editor in File Sharing → Transfer Jobs** is a form, not the Flow builder: name, source, target, mode, options,
  schedule (every N minutes or hours, daily at, weekly on, cron), alert on failure, and **Run Now**. Saving creates or
  updates a Flow named `Transfer: <name>` in the chosen workspace with one File Transfer node and a schedule. **Open in
  Flow Builder** is there for people who want more steps; once edited there, the form shows *Edited in Flow Builder*
  and becomes read-only.
- **Run as:** the job's owner; the run is refused if the owner lost access to either end. Each run's transfers are in
  `file_transfers` with `protocol = 'job'`.
- **Resume:** a job interrupted mid-file continues from the part file on the next run.

### 12.5 As built in F7

Built on branch `claude/file-sharing-f2-11`, not yet released. User documentation:
[FILE-SHARING.md](../FILE-SHARING.md#transfer-jobs), [flow-nodes/file-transfer.md](../flow-nodes/file-transfer.md).

**What was built**

- Migration v7: `file_transfer_jobs` as §5.7, plus `workspace_id`, `flow_version` (the Flow version this form
  saved; a different one means *Edited in Flow Builder*), `schedule`, `alerters`, `runs` (the last 20 runs'
  counts), `updated_at` and `version`. No `schedule_id`: the Flow's Schedule node owns its Schedule.
- The File Transfer node `core.fileTransfer` (`flows/filetransfer.go`, group Files) calls
  `flows.FileTransfers`, which `fileshare/transfers.go` implements: walk the source (at most 200,000 files, symlinks
  and part files skipped), filters, overwrite rule, stream with SHA-256, commit, verify (size, or read back and
  compare), remove from the source for Move, Mirror Deletions into `.wmi-trash/<date>/`. Share ends go through
  `ShareFS` with the run's user's grants (Caller protocol `job`), so quota, hidden files and Activity apply; File
  Connection ends need File sharing management and use of the Credential. Overlapping ends of one share or
  connection are refused.
- Flows gained `SaveGraph` (the old save handler's body, shared), `RunFlow`, `RecentRuns`, `NextRun` and
  `LoadFlow` for other modules.
- API (`fileshare/transferjobs.go`): list, create, read, change (version), run (`dryRun` answers at once). Saving
  needs File sharing management and the workspace developer role, checks both ends as the saver and builds the
  graph: Start and Schedule into File Transfer; On Failure into Send Alert when Alerters are chosen.
- Web: the Transfer Jobs panel on File Connections and the job page after `transfer-job.html`.
- Tests: `internal/server` `TestTransferJobs` (grants needed, checks, dry run, Run Now through the jobs worker into a
  real agent's folders with filters and Activity, skipping unchanged files, Sync with Mirror Deletions, Move refused
  without Read and Write, clamped folders, overlap, connection ends refused without the right, version and Flow
  Builder 409s, audits); `fileshare` `TestTransferPatterns`, `TestTransferChecks`; flows `TestNodeDocs`.

**Departures, and why**

- **Object Storage ends** are not built: the node takes shares and File Connections. Storage needs its own reader
  and writer and a permission model for workspace Storage in a transfer; later.
- **Resume:** an interrupted file starts again from the beginning; part files are dropped, not continued.
- **Copies run one file at a time** on Core's worker; agent-to-agent copies stream Core-in-the-middle.
- **On Failure** names Alerters by ID (the mockup's single named group is a list here).

## 13. Later (not in the first version)

- Sub-folder permissions inside a share (Agreed as later; make another share meanwhile).
- File versioning and a recycle bin per share; previews from a sandboxed origin; antivirus scanning of uploads (ClamAV
  as an add-on); bandwidth limits per grant; AD join for SMB with directory passwords; NFSv4 with Kerberos; object
  storage buckets as share sources; serving connector reads locally; sharing to service accounts.

## 14. Permissions

| Who | Can |
|---|---|
| **Instance administrator** | Everything, including protocol settings, connectors, anonymous upload, Allow System Folder, plain FTP, the File Share hostname. Step-up for: turning on a protocol, plain FTP, anonymous upload, Allow System Folder, rotating the host key. |
| **Right `files.share` "File sharing management"** (new, `auth/permissions.go`) | Create and archive shares on servers they may manage, grants and links on any share, Share Users, File Connections (not private-network ones), Transfer Jobs. Not protocol settings or connectors. Match `* /api/file-shares*`, `* /api/share-users*`, `* /api/file-connections*`, `* /api/transfer-jobs*`. |
| **Manage grant** on a share | That share's links and grants, at most up to Read and Write, to existing accounts and groups; read its Activity. |
| **Read / Upload Only / Read and Write grant** | Use the share as the level allows; make links only with Manage. |
| **Share User** | The File Share page and protocols, only for granted shares. Nothing in the main app. |

Workspace roles do not apply: shares are instance-level (§19, decision 1). The audit right (`audit.read`) reads every
share's Activity.

## 15. HTTP API

### 15.1 Routes (main app, `/api/…`)

| Method and path | Who | What |
|---|---|---|
| `GET /api/file-shares` | files.share, Manage holders (theirs) | List shares: source, server, usage, grants count, links count, state. `?state=active|archived`, `?q=` |
| `POST /api/file-shares` | files.share | Create. |
| `GET|PUT /api/file-shares/{id}` | files.share; Manage (read) | Read, change (current `version` required, 409). |
| `POST /api/file-shares/{id}/archive`, `/restore` | files.share | Archive revokes links and cuts sessions; restore. |
| `GET /api/file-shares/{id}/usage` | as read | Usage, quota, last scan; `POST …/usage` rescans. |
| `GET|POST /api/file-shares/{id}/grants`, `PUT|DELETE /api/file-shares/{id}/grants/{grant}` | files.share, Manage | Grants. DELETE revokes a grant (a permission record, not user data). |
| `GET|POST /api/file-shares/{id}/links`, `POST /api/file-shares/{id}/links/{link}/revoke` | files.share, Manage | Links; the token is in the create answer only. |
| `GET /api/file-shares/{id}/activity` | files.share, Manage, audit.read | `file_transfers`, newest first, cursor. |
| `GET /api/file-shares/sources?environment=` | files.share | Folders, mounts and volumes the server offers, with the switches' state. |
| `GET|POST /api/share-users`, `GET|PUT /api/share-users/{id}`, `POST /api/share-users/{id}/suspend`, `/resume`, `/invite` | files.share | Share Users. |
| `GET|POST /api/share-users/{id}/secrets`, `POST …/secrets/{secret}/revoke` | files.share | Their file access password and keys. |
| `GET|PUT /api/file-protocols`, `PUT /api/file-protocols/{protocol}`, `POST /api/file-protocols/sftp/rotate-key` | admin | Protocol switches and options. |
| `GET|POST /api/file-connectors`, `PUT /api/file-connectors/{id}` | admin | LAN connectors. |
| `GET|PUT /api/file-page`, `POST /api/file-page/domain/verify` | admin | File Share page path, hostname, title, logo. |
| `GET|POST /api/file-connections`, `GET|PUT /api/file-connections/{id}`, `GET /api/file-connections/{id}/files?path=`, `GET …/files/download?path=`, `POST /api/file-connections/{id}/test` | files.share (admin for private networks) | File Connections. |
| `GET|POST /api/transfer-jobs`, `GET|PUT /api/transfer-jobs/{id}`, `POST /api/transfer-jobs/{id}/run` | files.share | Transfer Jobs (the Flow is created and changed through them). |
| `GET|POST /api/me/file-access`, `POST /api/me/file-access/{secret}/revoke` | any signed-in user with a grant | Their own file access password and keys (step-up for SSO and two-factor users). |

### 15.2 File Share page API (`/files-api/…`, Share Users and grantees)

`GET /files-api/me` (account, shares, protocols they may use, connection details) · `GET /files-api/shares/{slug}/list?path=&cursor=` ·
`GET /files-api/shares/{slug}/download?path=` (Range) · `GET /files-api/shares/{slug}/zip?path=` · `POST /files-api/uploads`,
`HEAD|PATCH /files-api/uploads/{id}`, `POST /files-api/uploads/{id}/commit` · `POST /files-api/shares/{slug}/change`
(`mkdir`, `rename`, `move`, `delete`) · `GET|POST /files-api/shares/{slug}/links` (Manage) · `GET|POST /files-api/access`,
`POST /files-api/access/{secret}/revoke`.

### 15.3 Public link routes (no session)

`GET /s/{token}` (page) · `POST /s/{token}/unlock` (password) · `GET /s/{token}/list?path=` · `GET /s/{token}/download?path=` ·
`POST /s/{token}/uploads`, `PATCH /s/{token}/uploads/{id}`, `POST /s/{token}/uploads/{id}/commit`.

### 15.4 Catalog entries (`internal/modules/api/spec.go`)

```go
// fileshare
{"GET", "/api/file-shares", "List shares", "", "FileShare[]", "user", 200, "Shares you manage: every share with File sharing management, or those you hold a Manage grant on. state active (default) or archived; q matches name and slug. Each has its source, server, usage and quota, and grant and link counts."},
{"POST", "/api/file-shares", "Create a share", "FileShareInput", "FileShare", "user", 201, "File sharing management. name, slug (a-z, 0-9, -), source folder, mount, volume or remote; environmentId and path, volume, or connectionId and path; readOnly, quotaBytes, maxFileBytes, protocols, showHidden. A share on a server needs Host Management on there; a path inside a protected system folder needs allowSystem and an instance administrator with step-up."},
{"GET", "/api/file-shares/{id}", "Read a share", "", "FileShare", "user", 200, "Includes the server switches' state (hostManagement, allowChanges) and why writes are unavailable, if they are."},
{"PUT", "/api/file-shares/{id}", "Change a share", "FileShareInput", "FileShare", "user", 200, "File sharing management. Current version required; 409 when it changed. The source cannot change; archive and create another."},
{"POST", "/api/file-shares/{id}/archive", "Archive a share", "", "FileShare", "user", 200, "Refuses all access at once, revokes its links and ends open file sessions on it. Files are not touched."},
{"POST", "/api/file-shares/{id}/restore", "Restore a share", "", "FileShare", "user", 200, "Links stay revoked."},
{"GET", "/api/file-shares/{id}/grants", "List a share's grants", "", "FileShareGrant[]", "user", 200, "File sharing management or a Manage grant on it."},
{"POST", "/api/file-shares/{id}/grants", "Grant access to a share", "FileShareGrantInput", "FileShareGrant", "user", 201, "principal user, group or directory-group (providerId and group); level read, upload, write or manage; expiresAt, allowCidrs, protocols. A Manage holder may grant up to write, never above their own level. Write levels need Allow File Changes on the share's server."},
{"PUT", "/api/file-shares/{id}/grants/{grant}", "Change a grant", "FileShareGrantInput", "FileShareGrant", "user", 200, "Takes effect on open sessions within a minute."},
{"DELETE", "/api/file-shares/{id}/grants/{grant}", "Revoke a grant", "", "OK", "user", 200, "Ends that access on open sessions within a minute; links its holder made stop working when nothing else grants them the level."},
{"GET", "/api/file-shares/{id}/links", "List a share's links", "", "FileShareLink[]", "user", 200, "Never the token: its label and last four characters, downloads, expiry and state."},
{"POST", "/api/file-shares/{id}/links", "Create a link", "FileShareLinkInput", "FileShareLinkCreated", "user", 201, "kind files or dropbox; path; allowUpload; password; expiresAt (required, at most 365 days and your grant's expiry); maxDownloads; maxUploadBytes; label; notify. The answer holds the URL with its token, shown once."},
{"POST", "/api/file-shares/{id}/links/{link}/revoke", "Revoke a link", "", "OK", "user", 200, ""},
{"GET", "/api/file-shares/{id}/activity", "Read a share's activity", "", "FileTransferPage", "user", 200, "Transfers, sign-ins and refusals on this share, newest first: before (cursor), limit (1–200), user, protocol, action."},
{"GET", "/api/share-users", "List Share Users", "", "ShareUser[]", "user", 200, "File sharing management. q, state (active, suspended, expired), source (local, ldap, sso)."},
{"POST", "/api/share-users", "Create a Share User", "ShareUserInput", "ShareUser", "user", 201, "username, displayName, email, source local (password or invite), ldap or sso (providerId); expiresAt; selfService; sshKeys; shares (initial grants)."},
{"POST", "/api/share-users/{id}/suspend", "Suspend a Share User", "", "ShareUser", "user", 200, "Ends their sessions and file sessions within a minute."},
{"GET", "/api/file-protocols", "Read file protocol settings", "", "FileProtocol[]", "admin", 200, "Each protocol's switch, listen address, options, host key fingerprint or certificate, and live state (listening, connections, last error)."},
{"PUT", "/api/file-protocols/{protocol}", "Change a file protocol", "FileProtocolInput", "FileProtocol", "admin", 200, "Turning a protocol on, and Allow Plain FTP, need step-up. Applies within 5 seconds without a restart."},
{"POST", "/api/file-protocols/sftp/rotate-key", "Rotate the SSH host key", "", "FileProtocol", "admin", 200, "Step-up. The old key is still offered for 7 days so clients can learn the new one."},
{"GET", "/api/file-connectors", "List LAN connectors", "", "FileConnector[]", "admin", 200, "Per server: protocol, listen addresses, allowed client networks, shares and state (listening, agent option missing, port in use, agent too old)."},
{"POST", "/api/file-connectors", "Add a LAN connector", "FileConnectorInput", "FileConnector", "admin", 201, "environmentId, protocol smb or nfs, listen (private addresses the server reports), allowCidrs (required), shares. The agent must run with -file-connector."},
{"GET", "/api/file-connections", "List File Connections", "", "FileConnection[]", "user", 200, "File sharing management. With SSH Servers as SFTP connections."},
{"POST", "/api/file-connections", "Add a File Connection", "FileConnectionInput", "FileConnection", "user", 201, "protocol sftp, ftps, webdav (smb, nfs later); host, port, basePath, workspaceId and credentialId; viaEnvironmentId; options. Private addresses only when an instance administrator saves it."},
{"POST", "/api/file-connections/{id}/test", "Test a File Connection", "", "ConnectionTest", "user", 200, "Connects, checks the host key or certificate and lists basePath."},
{"GET", "/api/transfer-jobs", "List Transfer Jobs", "", "TransferJob[]", "user", 200, "With each job's last run, next run and Flow."},
{"POST", "/api/transfer-jobs", "Create a Transfer Job", "TransferJobInput", "TransferJob", "user", 201, "name, workspaceId, source and target ({kind share, connection or storage; id; path}), mode copy, move or sync, options, schedule, alertOnFailure. Creates the Flow and its schedule."},
{"POST", "/api/transfer-jobs/{id}/run", "Run a Transfer Job now", "TransferRunInput", "JobRef", "user", 202, "dryRun optional."},
{"GET", "/api/me/file-access", "List your file access secrets", "", "FileAccessSecret[]", "user", 200, "Your file access password (never its value) and SSH keys, with last use."},
{"POST", "/api/me/file-access", "Add a file access secret", "FileAccessSecretInput", "FileAccessSecretCreated", "user", 201, "kind password (generate or value, expiresAt) or ssh-key (publicKey, name, expiresAt). Step-up for SSO and two-factor accounts. A generated password is in the answer only."},
```

### 15.5 Live updates

`useLive` topics `file-shares` (list and detail), `file-protocols` (listener state), `file-connectors`,
`transfer-jobs`; the Activity tab streams new transfers.

## 16. Security

### 16.1 What each party can reach

| If this is compromised | It can reach | Not |
|---|---|---|
| **Core** | Everything under `-host-root` on every agent with Host Management (it can today through the Files tab and the `host` task); every remote location through saved Credentials; every share's data passing through it. It **cannot** open a LAN listener on an agent whose installer did not set `-file-connector` (§8.2). | — |
| **A share's agent** | That host's files (it is root there); it can serve false content to people reading that share, and see what is uploaded to it. | Other agents' files, other shares, Credentials (they never leave Core), passwords (sign-in checks happen on Core). |
| **A connector agent** | The SMB/NFS traffic it carries: the files of every share it presents, in both directions, and SMB challenge-responses (not NT hashes: Core verifies). | Shares it does not present. A connector presents only shares an administrator listed on it, and the page warns when one of them lives on another server ("traffic for this share will pass through *nas-gw-01*"); §19, decision 13. |
| **A Share User account** | Granted shares at the granted level, within the grant's addresses and protocols. | The main app and API (`shareAllowed`), other shares (paths are per share; `/` lists only theirs). |
| **A link token** | That link's folder or file, at the link's level, until expiry, revocation or download limit. | Anything above the linked folder; anything once the creator's grant ends. |

### 16.2 Threats and limits

- **Path traversal and links:** one clean step on Core, `os.Root` on the agent, refusals of system paths; symbolic links
  never followed out of a share (Agreed). Rename and move are checked at both ends inside the same share; cross-share
  moves are copy-then-remove done by Core, each end checked.
- **Brute force:** §9.4. SSH `MaxAuthTries` 6 per connection; 30 seconds to authenticate; generic failures; identity
  alert on lockout; the address limiter shared with the web.
- **Link tokens:** 256-bit, digest only, redacted in logs, no referrer, expiry required, password attempts limited,
  download limits, revocation, act-as-creator (§11.3).
- **Uploaded content as an attack on viewers:** downloads always as attachments with `nosniff`; the File Share page has
  a strict CSP (`default-src 'self'`, no inline script) (§11.3).
- **Zip bombs / huge folders:** folder zips are streamed, capped at 10 GiB and 100,000 entries.
- **Resource exhaustion:** connection caps per protocol and per address; channel caps per agent; upload part files
  count against quota; part files expire after 24 hours; listings paged (5000 per page as today).
- **SSRF through File Connections:** §12.1; the remote host is re-checked on every dial (DNS rebinding cannot pass).
- **SSH server surface:** only `session` channels with the `sftp` subsystem or `exec scp …`; no forwarding of any kind;
  modern algorithms only (curve25519, ed25519, chacha20-poly1305/aes-gcm; `ssh-rsa` SHA-1 refused).
- **WebDAV:** `LOCK` timeouts capped at 10 minutes; `PROPFIND Depth: infinity` refused; XML bodies capped at 1 MiB;
  no cookies accepted on `/dav/` (Basic only), so no CSRF.
- **Data at rest** is the source's business (agent disks, remote servers). WeManageIt keeps no copies except part files
  and Core-side staging for Core-to-Core-in-the-middle transfers (in `DATA_DIR/fileshare/staging`, never on C:-style
  small system disks: the path is configurable).

### 16.3 Plain FTP

Plain FTP sends usernames, passwords and files in the clear. **Allow Plain FTP** (step-up) is off by default and, when
on, serves **anonymous read-only access only**: a named account (any kind) is refused before `PASS` on a plain
connection and told to use FTPS, and anonymous upload is never offered without TLS. The Protocols page and the
Encryption status card (`encryption-in-transit.md`) show it as *Not Encrypted* (§18, decision 5).

### 16.4 Audit actions

All `Category` values as the audit module's categories.

| Action | Category | When |
|---|---|---|
| `fileshare.share.create`, `.update`, `.archive`, `.restore` | change | Share changes |
| `fileshare.grant.create`, `.update`, `.revoke` | authorization | Grants |
| `fileshare.link.create`, `.revoke`, `.unlock-failed`, `.locked` | access | Links |
| `fileshare.user.create`, `.update`, `.suspend`, `.resume`, `.expire` | identity | Share Users |
| `fileshare.secret.create`, `.revoke` | identity | File access passwords and keys (never the value) |
| `fileshare.signin`, `fileshare.signin.failed`, `fileshare.signin.locked` | authentication | Protocol sign-ins (with protocol, address, method) |
| `fileshare.download`, `.upload`, `.mkdir`, `.rename`, `.move`, `.delete` | access / change | **Every transfer and change** (Agreed): one entry per file, at the end of the transfer, with share, path, bytes, protocol, session, address, outcome (partial transfers say so). Listings are not audited (§19, decision 4). |
| `fileshare.protocol.update`, `.hostkey.rotate`, `fileshare.connector.create`, `.update` | change | Settings |
| `fileshare.connection.create`, `.update`, `fileshare.job.create`, `.update`, `.run` | change / execution | Client side |

Volume: one audit entry per file can be large for sync jobs and SFTP mirrors. So a Transfer Job run writes
one audit entry per run with its counts, and per-file rows only to `file_transfers` (§19, decision 4).

### 16.5 Tests (each phase)

- `shareAllowed`: every catalog route as a Share User → 403, except the allowlist.
- Agent channel handlers: traversal, symlinks out of root, protected paths, read-only, part files, rename keeping mode
  and owner (as `hostinfo` tests; symlink tests skip on Windows).
- Protocol servers against real clients in CI containers: OpenSSH `sftp` and `scp -O`, `curl` (FTPS, WebDAV),
  `rclone` (WebDAV, SFTP), `lftp`; resume after killing the connection; lockout across protocols and the web.
- Links: expiry, limits, password lock, act-as-creator after revocation, `nosniff` and attachment headers.
- Fuzzing for the SCP parser, WebDAV XML and (later) the SMB server.

## 17. High availability

- Agents, their tasks and file channels live on the **active Core** (`m.tasks` is in memory). So file sessions must
  end there.
- **Agreed default:** protocol sessions are served by the active Core.
- **Decided (§19, decision 15):** listeners also run on **standbys**, which forward each accepted TCP connection to the
  active Core's advertised address over TLS (the same certificate check as HTTP forwarding), with a signed preamble
  (listener, client address, time; key derived from the master key as `replicas.sign` does). The active Core checks
  the signature and uses the original client address for limits, allowlists and Activity. Then a load balancer can send
  SFTP traffic to any Core, exactly as for HTTP, and the client address is not lost. WebDAV gets this for free (it is
  HTTP on the main port).
- **FTPS** keeps the agreed active-only rule: its passive data connections must reach the Core that owns the control
  connection, and the passive address it announces must be that Core's. Put FTPS behind `/readyz?active`-checked
  balancing (TCP health check on the active Core only) or a virtual IP.
- **Failover:** open sessions drop (clients reconnect; SFTP and FTPS clients resume with part files, which live on
  the agent or remote server, not on Core). The SSH host key is the same on every Core, so clients do not warn.
- **LAN connectors** reconnect to the new active Core like every agent connection.

## 18. What the code makes hard, and the decisions taken

Decided on 2026-11-17. Points 2 to 7 change or tighten the brainstorm decisions; each says why.

1. **The 8 MiB / 64 MiB caps and task-per-request transport** make agent shares impossible without the file channel.
   So the channel is step one (§7); it reuses the signed WebSocket of terminals and tunnels, so the transport does not
   change.
2. **SMB and NFS on agents make the agent listen,** which the agent model (`transport.go`, Security 18) has never
   allowed. So the LAN connector is switched on only by the local agent option `-file-connector`, which Core cannot
   set; the agent binds only to private addresses and requires a client allowlist (§8.2). A compromised Core cannot
   open ports on servers whose owner did not agree.
3. **SMB has no good Go server library and needs password-equivalent NT hashes.** NTLM cannot verify bcrypt hashes or
   LDAP passwords live. So SMB is the last phase, uses sealed NT hashes verified only on Core, and is dropped in favour
   of WebDAV (which Windows and macOS mount natively) if the library work does not hold up (§8.3).
4. **NFSv3 has no user authentication.** Per-person grants cannot apply. So NFS access is per client network,
   squashed to one identity, and read-only by default (§8.4).
5. **Plain FTP exposes passwords.** So plain FTP, when an administrator allows it at all, serves anonymous read-only
   access only; named accounts must use FTPS (§16.3).
6. **Lockout fully shared with the web** would let anyone who reaches an open SFTP port lock an administrator out of
   the web app. So protocols share the address limiter and the `auth_failures` table with web sign-in, but count
   account failures under their own factor `files` (§9.4).
7. **Web passwords on protocols** bypass two-factor policy and step-up. So every regular user, with or without
   two-factor or SSO, uses a file access password or an SSH key on protocols, never the web password (§9.5). Local
   Share Users may still use their account password while they have no two-factor (§9.2).
8. **Docker volumes** are only reachable through the host path; container-installed agents mount the host read-only
   and the systemd unit protects `/var/lib/docker` from writes, so writable volume shares need agent installation
   changes (§7.3). Decided: host path, local-driver volumes only (§19, decision 2).
9. **`users.role` is `NOT NULL`**: Share Users store `viewer` like guests. Any code that checks `Role` without the
   kind gate would treat them as viewers. The `shareAllowed` gate in `authorize` and the route walk test (§16.5) are
   what make this safe; they land with version 3, before any Share User can exist.
10. **"Every transfer audited"** in the hash-chained audit trail could grow fast for sync jobs and mirrors. So
    protocol and web transfers get one audit entry per file, Transfer Jobs one per run, and per-file rows go to
    `file_transfers` (§19, decision 4).
11. **FTPS and HA:** passive data ports cannot be forwarded by standbys cleanly, so FTPS stays on the active Core only
    (§17).
12. **Quota on agent folders** cannot be exact without filesystem quotas; WeManageIt's count plus hourly scans is
    approximate for writes made outside it (§19, decision 3).

## 19. Decisions of 2026-11-17

Kyle approved the mockups and every recommendation of the first draft ("I approve the mockups and all your
proposals"). The draft's questions were answered with its proposals:

1. **Shares are instance-level** (no workspace), managed with the new right `files.share` (§2, §14).
2. **Docker volumes** are served through the host path in the file channel; local-driver volumes only (§4, §7.3).
3. **Quota** is approximate: WeManageIt's own count plus hourly scans (§4).
4. **Audit:** one audit entry per file for protocol and web transfers, one per run for Transfer Jobs, per-file rows in
   `file_transfers`; listings are not audited (§16.4).
5. **Ports:** SFTP and SCP on 2222; WebDAV on Core's HTTPS port under `/dav/`; FTPS on 2121 with passive ports
   50000–50099 (§6.1).
6. **Manage grants** may grant existing accounts and groups up to Read and Write; they cannot grant Manage or create
   Share Users (§2, §14).
7. **Lockout:** protocol failures count under their own factor `files`, in the same table and behind the same
   address limiter as web sign-in (§9.4).
8. **SMB:** a hardened Go SMB 3.1.1 server on the agent, with sealed NT hashes; last phase, dropped for WebDAV if it
   does not hold up (§8.3).
9. **NFS:** per client network, squashed to one identity, read-only by default (§8.4).
10. **File access passwords:** every regular user uses a file access password or an SSH key on protocols, never the web
    password (§9.5).
11. **Anonymous protocol access:** at most 32 anonymous connections in total, and a per-address bandwidth cap (§11.4).
12. **Object storage as a share source** is later (§13).
13. **Connectors** present only shares an administrator listed on them; a share on another server may be listed, and
    the page warns that its traffic passes through the connector (§16.1).
14. **Links:** expiry required, default 7 days, at most 365 days and the creator's grant expiry (§11.2).
15. **HA:** listeners run on every Core; standbys forward SFTP and SCP connections to the active Core with a signed
    preamble carrying the client address; FTPS stays on the active Core only (§17).
16. **Mirror deletions** in sync jobs move files to `.wmi-trash/<date>/` on the target instead of deleting them (§12.3).

Also approved: the six points in §18 (2 to 7) that change or tighten the brainstorm decisions, and the mockups in
`G:\wmi-tmp\file-sharing-workspace\` as they are.

### Still open

- **Anonymous bandwidth cap default** (decision 11): the draft asked for a value and proposed none. It is to be set
  before phase F5 (anonymous read) ships.
- **Library picks left to the phase** (not product decisions): settled. The connector needs no stream framing (Core
  serves SFTP over the connection, §8.5, F10); the WebDAV client is `gowebdav` (F6).

## 20. Build plan

Each phase is its own branch and merge request, shippable alone, with user docs (`docs/FILE-SHARING.md`), catalog
entries, tests and the README status row updated.

| Phase | What | Ships |
|---|---|---|
| **F1 Streaming file channel** (built, not yet released; §7.6) | Module `fileshare` with migration v1 (`file_upload_parts`); terminal mode `files` on the agent with `pkg/sftp` `RequestServer` handlers over `os.Root`; Core SFTP client pool; part files, resume, hash extension; Files tab switched to it (no 8 MiB / 64 MiB limits for capable agents); agent version gate. | Large and resumable files in the existing Files tab. |
| **F2 Shares and grants** | Migration v2; the File Sharing workspace (Shares, share detail with Access and Activity tabs); grants to users and groups; the resolver and `FS` interface; regular users browse granted shares in a minimal File Share page at `/files`. Right `files.share`. | Admins share folders, mounts and volumes with colleagues on the web. |
| **F3 Share Users and the File Share page** | Migration v3; `kind = 'share'`, `shareAllowed` and the route walk test (first commit of the phase); Share Users page and dialog (local, LDAP, SSO); directory-group grants; My Access (file access password, SSH keys); redirect from the main sign-in. | External people get accounts that reach only their shares. |
| **F4 SFTP and SCP server** | Migration v4 (`file_protocols`, `file_page_settings`); SSH listener with host key, limits, lockout factor, anonymous off; SCP; Protocols page; standby forwarding. | Share access from any SFTP client. |
| **F5 WebDAV server and links** | `/dav/` with `x/net/webdav`; migration v5 links; public link pages (files, file, drop box, password); anonymous read over protocols. | Mapped drives and public links. |
| **F6 File Connections (client) and gateway shares** | Migration v6; FTPS and WebDAV clients, SFTP from SSH Servers; egress guard; Via Server; remote-location shares. | WeManageIt as a gateway in front of other servers. |
| **F7 Transfer Jobs** | Migration v7; File Transfer node; Transfer Jobs page and editor; schedules, alerts, run history. | Scheduled copy, move and sync. |
| **F8 FTPS server** | `ftpserverlib`; explicit and implicit TLS; passive range; plain FTP switch and its limits. | FTPS for legacy clients. |
| **F9 File Share hostname** | `file_page_settings` hostname, proof, certificate, `FileHosts`. | `files.example.com`. |
| **F10 LAN connector: NFS** | Migration v9; agent option `-file-connector`; connector task and stream; go-nfs on the agent; Connectors panel. NFS client for File Connections. | NFS on the customer LAN. |
| **F11 LAN connector: SMB** | Hardened Go SMB server on the agent (§19, decision 8; dropped for WebDAV if it does not hold up), NT hashes, SMB client for File Connections. **Dropped (§8.6):** no sound pure-Go SMB server. | WebDAV, SFTP and FTPS for Windows and macOS clients. |
| **Later** | §13. | |

Each phase that adds a dependency starts with a licence check and reports the Core and agent binary size difference
(the agent's size guard applies to F1, F10 and F11).
