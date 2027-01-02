# File sharing

The **File sharing** workspace shares folders, disks and Docker volumes on your servers with the people you choose. A
**share** is a named pointer to one place holding files, with its own grants. People with a grant open their shares
on the **File Share** page at `/files/`, where they browse, download and upload in the browser.

Shares are instance-wide: they belong to no automation workspace. The admin-only [Files](FILES.md) tab, which browses a
whole server, is separate and unchanged.

## Who manages shares

- **Administrators** manage every share.
- **File sharing management** (the `files.share` right, given in **Identity & access → Permissions**) lets others
  create, change, archive and restore shares, grant and revoke access, and read Activity. Sharing a system folder and
  allowing anonymous upload still need an administrator.
- A **Manage grant** on a share lets its holder grant and revoke access to that share, read its Activity and see it in
  **File sharing → Shares**. They can give at most Read and Write, and cannot change or archive the share.

Others don't see the workspace. Anyone with a grant sees **File Share** in the account menu.

## Share Users

A **Share User** is an account for someone outside your organisation who should reach the shares you grant them and
nothing else. They sign in on the File Share page (`/files/`); signing in at WeManageIt's main address takes them
there. Whatever their role, groups or rights, a Share User's session answers 403 everywhere in the main app and API
except their own account (password, second factors, sessions) and the File Share page. Their stored role is
**viewer** only because every account needs one; it never counts, and it cannot be changed.

**File sharing → Share Users** lists them with how they sign in, what their file programs use (**Protocol
Secrets**), their shares, last use and expiry. They also appear in **Identity & access → Users** with the **Share
User** tag. **New Share User** creates one of three kinds:

- **Local Account:** a username, display name, email, expiry and either
  - **Send Invitation:** a single-use link, valid for 72 hours, emailed to them to choose their password (needs the
    mail server and public URL in Settings);
  - **Set Now:** WeManageIt generates a 24-character password, shown once for you to pass on; or
  - **No Password:** SSH keys only.

  Any number of **SSH keys** (ed25519, ECDSA, or RSA of 3072 bits or more) can be added with names and expiry.
- **LDAP Directory:** choose an LDAP or AD provider and the directory account. WeManageIt looks it up with the
  provider's search bind and links it; the person signs in with their directory password, checked by the directory
  at each sign-in, so a disabled directory account cannot sign in.
- **Single Sign-On:** choose an OIDC, Google, GitHub or SAML provider and their email. This makes an **invitation**
  (7 days): the account is created, as a Share User, when they first sign in through that provider, and their
  **Initial Access** is granted then. No account is ever linked by email address.

**Initial Access** grants one share at once (Read, Upload Only or Read and Write, with allowed addresses); add more on
the share's Access tab. **Self-Service** (on by default) lets them set a file access password and manage their SSH
keys themselves on **My Access**.

A provider can also make every new sign-in a Share User: set `shareUsers` in its policy (see
[Authentication](AUTHENTICATION.md)). A directory with it provisions Share Users only when they sign in themselves,
never by sync.

The row menu has **Edit** (display name, email, expiry, self-service), **Send Invitation** (local, with an email),
**Generate New Password** (local; shown once; ends their sessions), and **Suspend** or **Resume**. Suspending ends
their sessions at once. At their expiry, Core **suspends** them (status reason *Expired*) and ends their sessions; it
never removes an account. Resume an expired Share User by changing the expiry first. Removing one stays a manual
action in Identity & access.

Share User sessions last at most 12 hours.

### File access passwords and SSH keys

File programs (SFTP, WebDAV, FTPS) cannot ask for a second factor or use single sign-on, so they sign in with a **file
access password** or an **SSH key**:

- Regular users always use one of these in file programs, never their web password.
- Share Users who sign in with SSO do too. Local Share Users may also use their account password until they turn on
  two-factor; LDAP Share Users use their directory password.

**My Access** on the File Share page shows the file access password (set, expiry, last use), **Generate New
Password** (24 characters, shown once), **Choose My Own** (12–72 bytes), **Revoke**, and the SSH keys with their
fingerprints, last use and expiry, **Add SSH Key** and **Revoke**. Adding either needs a recent sign-in: if yours is
older than five minutes, the page asks you to sign in again. A new file access password replaces the old one. An SSH
key belongs to one account only: adding a key another account uses is refused. Keys are stored without their comment.
Revoking is always allowed and ends file sessions using the secret within a minute. Administrators see and revoke a
Share User's secrets through the API (`/api/share-users/{id}/secrets`).

Only hashes of passwords are stored (bcrypt, as account passwords), and no password is shown again after it is made.

## Shares

**File sharing → Shares** lists shares with their source, access, protocols, usage and state. **New Share** asks for:

- **Name** and **Slug.** The slug (lowercase letters, digits and dashes) names the share in addresses, such as
  `/files/ap-drop/`. It is unique.
- **Source:**
  - **Folder on a Server:** an absolute path on a server with an agent, such as `/srv/exchange`. It must exist and be a
    folder.
  - **Disk or Mount:** a mount point the server reports (from its mount table, with the filesystem's UUID where the
    server has one). If a different disk is later mounted there, or none, the share shows **Mount Changed** and refuses
    access until a manager clicks **Confirm the Disk Now Mounted**. Core checks the mount at most every 5 minutes.
  - **Docker Volume:** a volume with the `local` driver on the server's Docker. Volume shares are **read-only**: the
    agent never changes files under `/var/lib/docker`.
  - **Remote Location:** a folder on a [File Connection](#file-connections) ([Gateway shares](#gateway-shares)).
- **Limits:** a **Quota** and a **Max File Size** (empty for none). Sizes read as `500 GB`, `20 GiB` or a number of
  bytes.
- **Read Only** caps every grant at Read. **Show Hidden Files** shows names starting with a dot; upload part files
  (`.wmi-part-…`) are never shown or reachable.
- **Protocols** the share allows: **Web** (the File Share page), SFTP, SCP, WebDAV and FTPS. Each of the others also
  has to be turned on for the instance under **Protocols**.

A share on a server needs **Host Management** on for that server, as the Files tab does. Grants above Read, and uploads,
also need **Allow File Changes** (see [Files](FILES.md#via-agent)); without it a share works read-only, and its
page says why. Turning either switch off takes effect at once.

**System folders** are refused: `/` itself, `/proc`, `/sys`, `/dev`, `/etc`, `/root`, `/boot`, `/run`, `/var/run`,
`/usr`, `/bin`, `/sbin`, `/lib`, `/lib64`, `/var/lib/docker`, `/var/lib/containerd`, `/var/lib/postgresql` and
WeManageIt's own `/var/lib/wemanageit` and `/var/lib/wemanageit-agent`, anything inside them, and any folder that
contains one (so `/var` is refused, `/srv/exchange` is not). An administrator can allow one with **Allow System
Folder** after confirming it's them. The agent still refuses writes where it always does (see
[Where an agent can write](FILES.md#where-an-agent-can-write)).

**Edit** changes everything but the source. Edits are checked against the share's version, so two people editing at
once can't overwrite each other's change. **Archive** stops every kind of access at once; grants are kept and no file
is touched, and **Restore** brings the share back with its grants. When no share is active, the list says so and offers **Show
Archived Shares**. A server with active shares cannot be removed;
archive its shares first. An archived share whose server was removed stays listed (for its Activity) and cannot be
restored.

### Usage and quota

Usage is WeManageIt's own count: each upload through WeManageIt adds to it at once, and Core measures every share's
folder at most hourly (up to a million entries) through its agent. Changes made on the server by other means show at
the next measurement. **Usage** on a share's API measures it now. A quota is enforced on uploads through WeManageIt
(507 when full) and is approximate by design.

## Access

A share's **Access** tab lists its grants. **Grant Access** gives one of:

| Level | What it allows |
|---|---|
| **Read** | List and download. |
| **Upload Only** | Upload new files. They see only their own uploads, never replace a file, and never see anything else. |
| **Read and Write** | Also replace, rename, move, make folders and delete. |
| **Manage** | Also grant others (up to Read and Write) and read Activity. |

Each grant is to a **person** (a user or a Share User), a **WeManageIt group** (members at the time
of each request; the built-in everyone group means every regular account), or a **directory group** from an SSO or
LDAP provider, matched by the group names the provider reported when the person last signed in.

A grant can also have:

- an **expiry**, after which it stops working;
- **allowed addresses**, addresses or CIDR ranges (`10.40.0.0/16`, `198.51.100.24`); empty allows any;
- **allowed protocols**; none chosen means every protocol the share allows.

Someone with several grants on a share (their own and their groups') gets the highest level among those that apply to
the address and protocol they use. Grants, archiving and the server's switches are checked on **every** request, so a
change applies at once, including to an upload in progress.

## The File Share page

`/files/` lists the shares granted to the signed-in person, with their level, expiry, usage and quota, and **Open**.
Inside a share:

- **Browse** folders; the breadcrumb leads back. Folders and files from the server are listed as they are, except
  hidden files (unless the share shows them) and upload part files.
- **Download** a file (resumable: ranges are honoured), or a folder as a **zip**, streamed, up to 10 GiB and 100,000
  files.
- **Upload** with the button or by dropping files on the table. Uploads go in 8 MiB pieces and resume on their own
  after a dropped connection. A name that exists asks **Replace**, **Keep Both** or **Skip**; Replace needs Read and
  Write.
- **New Folder**, **Rename**, **Move** and **Delete** for Read and Write.

The server's name and the share's folder are never shown on this page. Downloads are always sent as attachments, so a
shared HTML file can't run in WeManageIt's address.

People who sign in with a second factor finish signing in on WeManageIt's main sign-in page and then open the File
Share page from the account menu.

The header of the File Share page and of a public link's page has **Help** and **Accessibility**, as in the main app
(see [Help and accessibility](ACCESSIBILITY.md)).

### Its own hostname

The File Share page can have a hostname of its own, such as `files.example.com`, so that people outside never see
Core's address. An administrator enters it under File sharing → Protocols → **File Share Page** → **Hostname** and
saves (this asks you to confirm it's you). Then:

1. Add a `TXT` record named `_wemanageit-files.<hostname>` holding the token the panel shows (`wmi-files-…`; it is
   public, not a secret).
2. Point the hostname at Core: a DNS record for Core's address, or a route on the reverse proxy in front of Core.
3. Press **Verify**. Core looks up the record and fetches `/.well-known/wemanageit-files/<token>` on the hostname
   (HTTPS, then HTTP). Both must pass.

Once verified, Core gets a certificate for the name as it does for status page domains: from Let's Encrypt when Core
serves HTTPS itself and the name is public, from Core's own authority for a private name, or none when a proxy ends TLS.
On that hostname only the File Share page (`/files/`), links (`/s/…`), WebDAV (`/dav/`) and password sign-in answer;
`/` leads to `/files/`, and the main app, its API, agents and SCIM are not found. People with a second factor or
single sign-on sign in on Core's main address. A failed re-check of a verified name keeps it working and shows the
error. Clearing the field removes the name.

Core refuses its own names and status page domains. A name on the same site as Core (for example `files.example.com`
next to `core.example.com`) needs **Same Site as Core** ticked, because pages there count as same-site to Core's
cookies; a name under another domain is safer. Changes and checks are audited (`fileshare.hostname.update`,
`fileshare.hostname.verify`).

## SFTP and SCP

File programs such as `sftp`, `scp`, WinSCP, FileZilla, Cyberduck and rclone reach the same shares over SFTP.
**File sharing → Protocols** (administrators) turns it on:

- **SFTP and SCP** is off until you tick its **Turned On** switch, which asks you to confirm it's you. It listens on
  **:2222** by default, so it never competes with the server's own SSH; change **Listen Address** to `host:port` or
  `:port`.
  Changes apply within 5 seconds, without a restart. The heading shows whether it is listening, its sessions, or why it
  could not listen (a port in use, for example).
- With Docker, publish the port: `compose.yaml` maps port 2222 on the address in `WMI_BIND`, this host only without it; add the line to an older
  `compose.yaml`, and to the Swarm stack or Kubernetes service if you use them.
- **Max Connections** (256) and **Per Address** (16) cap connections; **Idle Timeout** (10 minutes) closes connections
  nothing crossed for that long. A client has 30 seconds and 6 tries to sign in.
- **Allow SCP** (on) serves the legacy protocol of `scp -O`. OpenSSH 9 and later use SFTP for `scp` anyway.
- **Host Key:** an Ed25519 key made when SFTP is first turned on, sealed with the master key and the same on every
  Core. The page shows its `SHA256:` fingerprint and the `known_hosts` line to compare. **Rotate Host Key** (you
  confirm it's you) makes a new one: the current key keeps answering for 7 days while OpenSSH clients with
  `UpdateHostKeys` learn the new one, then the new key answers. **Offer an RSA Host Key** adds an RSA 3072 key for
  clients too old for Ed25519.

**Connecting.** The username is the WeManageIt username. The password is a [file access
password](#file-access-passwords-and-ssh-keys), or a local Share User's account password while they have no second
factor, or an LDAP Share User's directory password (checked by the directory, remembered for a minute); or sign in
with an SSH key added on **My Access**, which only works for the account it belongs to. A web password of a regular
account never works here. **My Access → Connect** shows the host, port, host key fingerprint and a ready `sftp`
command.

**What you see.** `/` lists your shares that allow SFTP (or SCP) for you from your address, as folders named by
their slug: `/finance-drop/2026/q3.xlsx`. `/` itself cannot be changed. Levels apply as on the File Share page:
Read lists and downloads; Upload Only uploads new files and lists only what you uploaded in the last 24 hours; Read
and Write also replaces, renames and deletes. Quota and the largest file size apply while a file is written; an upload
lands under its name only when the client closes it. Hidden files follow the share's setting.

**Limits.** Moving between shares is refused (copy, then delete). Resuming an upload part-way through, appending and
changing a file's size are refused; send the whole file again. Times and permissions a client sets are accepted and
not applied. Links, port forwarding, shells and commands other than `scp` are refused.

**Sessions follow access.** A file session re-checks the account and its grants every minute and at once after a
grant, share or secret changes: revoking a grant, a file access password or a key, suspending an account or archiving
a share ends affected sessions within seconds.

**Sign-in limits.** Sign-ins over file programs and on the web share the address limit (ten a minute per address); SSH
keys offered have their own (20 a minute). Failed passwords lock **file sign-in** for that name from that network after
five failures, and everywhere after 50, without locking the person's web sign-in. A local Share User's account
password also guards the web, so its failures count there too. Sign-ins are audited as `fileshare.signin`,
`fileshare.signin.failed` and `fileshare.signin.locked`, with the protocol, address and method.

**High availability.** Every Core listens. A standby forwards each SFTP connection to the active Core over HTTPS, signed
like forwarded requests, so limits, allowed addresses and Activity see the client's own address. A load balancer can
send SFTP to any Core. Open sessions drop when the active Core changes; clients reconnect.

The **File Share Page** panel sets the page's **Title** and **Help Text** (one line each).

## WebDAV

WebDAV lets Windows (**Map Network Drive**), macOS Finder (**Go → Connect to Server**), Cyberduck, rclone and other
programs open the same shares as a drive. It is served on Core's own HTTPS address at **`/dav/`**, so there is no extra
port to publish.

- **File sharing → Protocols → WebDAV** turns it on (you confirm it's you). It is off by default. The panel shows the
  address to give people; **My Access → Connect** shows it too.
- WebDAV needs HTTPS: requests over plain HTTP are refused unless Core is served over HTTPS (behind a proxy, too).
- **Signing in** works as for SFTP: the WeManageIt username with a file access password, a local Share User's account
  password, or an LDAP Share User's directory password. A regular account's web password never works, and the
  browser's own session never reaches `/dav/`. A signed-in client is remembered for 5 minutes so each request does
  not check the password again; a revoked grant or password still ends it within seconds.
- **What you see** is the same tree as SFTP: `/dav/` lists your shares that allow WebDAV, `/dav/finance-drop/…` is
  inside one. Levels, quota, the largest file size and hidden files apply as on the File Share page. An upload lands
  when it has fully arrived.
- **Limits.** Listing a whole tree at once (`Depth: infinity`) and copying folders are refused; copy files instead.
  Moving between shares is refused. Locks last at most 10 minutes. Downloads are sent with
  `X-Content-Type-Options: nosniff` and never run in a browser from Core's address.

## FTPS

FTPS is FTP with TLS, for programs and devices that speak nothing newer (FileZilla, WinSCP, scanners, older
integrations). Use SFTP or WebDAV where you can.

- **File sharing → Protocols → FTPS** turns it on (you confirm it's you); it is off by default. **Explicit TLS Port**
  (default `:2121`) takes `AUTH TLS`; **Implicit TLS Port** (for example `:990`) is optional. Clients use passive
  mode on the **Passive Ports** (default 50000–50099) and connect to the **Passive Address** (an IPv4 address; empty
  uses the address the client reached). Open the listen and passive ports in your firewall; the passive ports listen
  on every interface of the Core.
- **TLS is required** on the control and data connections, with Core's own certificate, so renewals apply. Active
  mode (`PORT`) is off: the server never connects out to an address a client names. A data connection must come from
  the control connection's address.
- **Signing in** works as for SFTP: the WeManageIt username with a file access password, a local Share User's account
  password, or an LDAP Share User's directory password; never a regular account's web password. Failures count
  towards the protocol lockout, not the web one.
- **What you see** is the same tree as SFTP: `/` lists your shares that allow FTPS. Levels, quota, the largest file
  size and hidden files apply; uploads land when complete. Resuming or appending to an upload (`REST` before
  `STOR`, `APPE`) is refused: send the whole file. Resuming a download works. FTP sends no length, so a client that
  drops the connection mid-upload without saying so leaves a short file; prefer SFTP for large uploads.
- **Plain FTP.** **Allow Plain FTP** (you confirm it's you) also serves **anonymous read-only** access without TLS,
  for shares whose anonymous access includes *FTP*. A named account on a plain connection is refused before it sends
  a password. It is shown as *Not Encrypted*.
- **High availability:** FTPS listens on the active Core only; a standby does not listen. Point clients at a name that
  follows the active Core.

## Public links

A link lets anyone who has it reach a folder or a file without an account: to send files to a customer, or to collect
them. Open a share and choose **Links → New Link**. Holders of a share's **Manage** grant and people with File sharing
management make links; the share must allow **Web**.

- **Files** opens a folder (or one file) to download. **Allow Upload** also lets visitors add files to the folder.
- **Drop Box** is a folder visitors upload into and never see: they can't list or download anything.
- **Expires** is required: at most 365 days, and never later than your own access to the share.
- **Password** (optional, 8 to 72 characters). Ten wrong passwords lock the link for 15 minutes and email you; an
  address may try at most 20 a minute.
- **Download Limit** counts each download from the start (a zip counts once); at the limit the link stops serving
  downloads. **Upload Size Limit** caps each file a visitor sends.
- **Notify Me** emails you when a file arrives or the download limit is reached (when email is set up).
- **Label** and **Message** appear on the link's page.

The link's address (`https://…/s/wms_…`) is shown **once**, when you make it; WeManageIt keeps only a digest of it.
The Links tab lists each link by its label and the last four characters, with its state (active, expired, revoked,
download limit reached or locked), downloads and uploads. **Revoke** stops a link at once; archiving a share revokes
all its links.

**A link acts as you.** It works only while your own access allows it: when your grant is revoked, expires or drops
below what the link needs (Read for files, Upload Only for a drop box, Read and Write for files with uploads), the link
stops working and visitors see that it is no longer available. A grant limited to addresses never makes links.

**What visitors get.** The link's page shows the files with **Download** and **Download Folder (Zip)**, or the drop
zone. Uploads never replace a file: a file with a name that exists is saved as `name (2).ext`. A visitor may give
their name, which Activity records with the upload, the link and their address. Pages and downloads are never cached
or indexed, and downloads are always saved, never opened in the browser.

## Anonymous access

A share can be opened without signing in, **read-only**, over SFTP, SCP or WebDAV: for public software downloads, for
example. Open the share's **Protocols** tab and tick the protocols under **Anonymous Access** (administrators only).
Anonymous visitors sign in with the username `anonymous` and any password (or none, over SFTP); they see only the
shares that allow anonymous access over that protocol and can list and download, never change anything. To collect
files from people without accounts, use a drop-box link.

**File sharing → Protocols → Anonymous Access** limits anonymous use: **Per Connection** (10 Mbit/s), **Per Share**
(50 Mbit/s for all anonymous connections to one share together) and **Anonymous Connections** (32 at once on each
Core). 0 means no limit. Anonymous downloads are recorded in Activity as `anonymous` with the address.

## NFS on your network (LAN connectors)

SMB and NFS never listen on Core. Instead, a server on your network presents chosen shares to that network over
**NFS v3**, read-only, and carries the traffic to Core through its agent's own encrypted connection. Core still checks
access, records Activity and audits, as for its other protocols.

1. Install or update the server's agent with `--file-connector nfs` (systemd only; see
   [AGENT-SETUP.md](AGENT-SETUP.md#lan-connectors-for-file-sharing)). Core cannot turn this on.
2. Add **NFS** to the protocols of each share to present.
3. Under File sharing → Protocols → **SMB and NFS: LAN Connectors**, choose **Add Connector**: the server, the
   addresses it listens on (private addresses only: 10/8, 172.16/12, 192.168/16, fc00::/7; never public, loopback or
   `0.0.0.0`), the **Clients Allowed** networks (required, private only), the shares, and the **Identity**: the person or
   Share User whose grants the connector uses. Turning it on asks you to confirm it's you.

NFS v3 has no per-person sign-in, so access is per client network: every client in **Clients Allowed** sees the
presented shares that the identity's grants allow over NFS, **read-only** whatever the grant's level, with every file
owned by uid and gid 65534. Grants with an address list do not apply over NFS (the client's address is not passed
through), so give the identity grants without one. Clients from other networks are disconnected before anything is
read. The connector holds at most 64 client connections.

Mount it with NFS v3 over TCP; the server answers mount requests on the same port:

```sh
mount -t nfs -o vers=3,proto=tcp,port=2049,mountport=2049,nolock,ro 10.20.0.15:/ /mnt/files
```

`/` lists the presented shares by slug; `10.20.0.15:/<slug>` mounts one share. A share on another server may be
presented too: its traffic passes through the connector's server, and the panel says so.

The panel shows each connector's state: **Listening**, **Agent Option Missing** (reinstall with
`--file-connector nfs`), **Agent Too Old**, **Port in Use**, **Offline** or **Error**. The active Core keeps the
connection open and reconnects within a minute when it drops; the agent stops listening whenever it is not connected.
If the identity loses access to a presented share, the connection ends and is opened again. Activity records NFS
downloads with the protocol `nfs`; changes are audited (`fileshare.connector.create`, `.update`).

Not in this version: writing over NFS, client counts, and an NFS client for File Connections. SMB is not available
(see [SMB](#smb)).

## SMB

**WeManageIt does not serve SMB, and has no SMB client.** We found no sound SMB 2/3 server written in pure Go: the
existing code is a client, or experimental server forks without a release process, SMB 3.1.1 signing and encryption,
or hardening against hostile clients. A file server that accepts connections from a whole network must be one we can
stand behind, so rather than ship something weak, SMB was dropped. Core and the agent refuse it: the connector API
answers 400, and `-file-connector smb` and `install.sh --file-connector smb` stop with an error.

For Windows and macOS clients, use instead:

- **WebDAV** (`https://<core>/dav/`, or the File Share hostname): Windows maps it as a network drive
  (`net use Z: https://files.example.com/dav/`, or **Map Network Drive** in Explorer) and macOS connects to it from
  Finder (**Go → Connect to Server**). It works across the internet, over HTTPS.
- **SFTP** with a client such as WinSCP, Cyberduck or FileZilla, or **FTPS** for software that only speaks FTP.
- **NFS** through a LAN connector for Linux and macOS machines on one network (read-only).

To reach an existing SMB server's files from WeManageIt, mount it on a server with an agent and share that folder.

## File Connections

**File sharing → File Connections** lists the servers WeManageIt reaches as a client: to browse them, to put a gateway
share in front of them, or (later) to copy to and from. People with File sharing management add them; administrators
also see their SSH Servers here (changed under Infrastructure → SSH Servers).

- **New Connection:** SFTP, FTPS (explicit `AUTH TLS` or implicit TLS) or WebDAV (HTTPS); name, host, port, the
  **Base Folder** everything is under, and a Credential from a workspace: an **SSH** Credential for SFTP (its pinned
  host keys are checked) or a **Basic Auth** Credential (user and password) for FTPS and WebDAV. The Credential's
  allowed hosts must name the host, and you need use of the Credential. SMB and NFS connections come later.
- **Pin the Server Certificate** (FTPS, WebDAV) reads the server's certificate when you save and refuses the
  connection if it ever changes; a self-signed certificate then works too. Without it the certificate must be valid
  for the host name.
- **Networks.** Every connection goes through Core's egress guard: cloud metadata addresses are never reachable, and
  private, loopback and link-local addresses only for connections an instance administrator saved. Reaching a server
  through one of your servers' agents (**Via Server**) is not available yet.
- **Test** connects and lists the base folder; **Browse** opens folders and downloads files (downloads are audited as
  `fileshare.connection.download`). **Last Check** shows the last test or failure.
- Saving is audited as `fileshare.connection.create` and `.update`. A connection that a share uses cannot be
  removed.

### Gateway shares

A share's source can be **Remote Location**: a folder on a File Connection. People reach it like any share (the File
Share page, SFTP, SCP, WebDAV) with their own grants and file access passwords, and never see the connection's
Credential: WeManageIt signs in to the remote server as the connection, using the Credential as the person who saved
the connection last. The remote server's logs therefore name WeManageIt; Activity records who did what. Shares on a
connection show a **Gateway** tag.

Limits: uploads from the File Share page in the browser are not available on gateway shares yet (use SFTP or
WebDAV); FTPS and WebDAV servers take an upload in order, so a client resuming part-way through is refused; uploads
are written under a temporary `~wmi-part-…` name and renamed when complete; usage is not measured, so quotas count
only what is uploaded through WeManageIt; symbolic links on an SFTP server are listed but never followed.

## Transfer Jobs

**File sharing → File Connections → Transfer Jobs** copies files on a schedule between shares and File Connections:
pull a partner's SFTP folder into a share every morning, move finished exports to an archive server, or keep two
folders in step. People with File sharing management and the developer role in a workspace make them.

- **From And To:** a Source and a Target, each a share or a File Connection with a folder. The target folder must
  exist. Object Storage ends are not available yet.
- **What to Transfer:** **Copy** (the source stays as it is), **Move** (each source file is removed after its copy is
  verified) or **Sync** (the target is made to match the source). **Include** and **Exclude** take patterns separated
  by commas: `*.csv` matches names in every folder, `reports/*.pdf` a path from the source folder. **Only Files
  Newer Than** a number of days. **When a File Exists:** Replace If Newer, Never Replace or Always Replace. **Verify:**
  SHA-256 (the copy is read back and compared) or Size Only.
- **Mirror Deletions** (Sync only): files in the target that are gone from the source are moved to
  `.wmi-trash/<date>/` in the target folder. Nothing is ever removed from the target; empty that folder yourself
  when you no longer need it.
- **Schedule and Alerts:** Daily At, Every N Minutes, Weekly On, Cron or Only When Run, in a time zone; **On Failure**
  sends an alert to the Alerters you choose.
- **Run As:** a job runs as whoever saved it last. A share end uses their own grants (Read on a source, Read and
  Write to move out of it; Upload Only or more on a target, Read and Write to replace or trash files), so a job
  stops working when their access does; a File Connection end needs File sharing management and use of its
  Credential. The share's quota, maximum file size and hidden files apply, and each file is in the share's
  **Activity** (protocol *job*).
- **Dry Run** lists what would be transferred without changing anything. **Run Now** starts a run; **Recent Runs**
  shows the last ten with what each copied, skipped and failed.

A job is saved as a Flow named **Transfer: <name>** with one [File Transfer](flow-nodes/file-transfer.md) node and its
schedule, so its runs are in **Executions** and it can be retried like any Flow. **Open in Flow Builder** opens it;
once you change it there, the Transfer Job form is read-only and shows **Edited in Flow Builder**.

Saving and running are audited as `fileshare.transferjob.create`, `.update` and `.run`; each run's counts as
`fileshare.transfer.run`. A file interrupted part-way starts again from the beginning on the next run.

## Activity

A share's **Activity** tab lists uploads, downloads, changes and refusals, newest first, with who, the path, size,
protocol, address and outcome; filter it by protocol and kind. It is kept 90 days. Every transfer and change is also
in the audit trail, one entry per file: `fileshare.upload`, `fileshare.download`, `fileshare.mkdir`,
`fileshare.rename` and `fileshare.delete`. Changes to shares and grants are audited as `fileshare.share.create`,
`.update`, `.archive`, `.restore`, and `fileshare.grant.create`, `.update`, `.revoke`. Share Users are audited as
`fileshare.user.create`, `.update`, `.suspend`, `.resume`, `.password`, `.invite` and `.expire`, and file access
secrets as `fileshare.secret.create` and `.revoke`. Protocol settings are audited as `fileshare.protocol.update`,
`fileshare.hostkey.rotate` and `fileshare.page.update`; links as `fileshare.link.create`, `.revoke`,
`.unlock-failed` and `.locked`; anonymous limits as `fileshare.settings.update`. Listings are not audited.

## Safety

- Every path is cleaned and confined to the share's folder. `..` never leaves it, and a symbolic link inside a share
  that leads out of it is never followed, for reading or writing: the agent opens the share's folder as an `os.Root`
  and resolves every link inside it. Changes go through the same checks as the Files tab, after Core checks that
  their folder resolves inside the share.
- A share's folder is checked when the share is created, and on the agent each time a channel to it opens: it must be
  a folder, with no symbolic link along its path.
- Names longer than 255 bytes, paths longer than 4,096 bytes, and names with control characters are refused.
- A link's page and its API (`/s/…`) need no session; changes there need the same request-protection header. A link
  token is 256 random bits, compared by its SHA-256 digest; its password cookie is bound to that link and signed with a
  key derived from the master key.
- The page's API (`/files-api/…`) takes the same session as the app, the same request-protection header and origin
  check, and answers 404 for a share the person may not use, so share names can't be probed.
- **Known limit:** someone with a shell on the server who swaps a folder inside a share for a symbolic link exactly
  while a change is applied can race the check for that one change. Reads are not affected. Give shell access on file
  servers accordingly.

## In the desktop app

The desktop app has a **File Sharing** section with the same four pages, laid out as in the browser. Shares,
grants, links, Share Users (with their passwords and SSH keys), the protocols and LAN connectors, File Connections and
Transfer Jobs are added and edited in the app, with the same dialogs; a link, a generated password or a set-up link is
shown once, with **Copy**. Browsing a share's or an SSH Server's files, a job's runs in Executions and the Flow Builder
behind a Transfer Job open the browser. See [WeManageIt Desktop](DESKTOP.md).

## Servers and agents

Shares need agents from this version on: the agent confines a share's file channel to the share's folder. With an
older agent, opening the share on the File Share page says *"Upgrade this server's agent to share files"*. The Files tab
keeps working with older agents. See [Upgrades](UPGRADES.md).

## API

The management API is under `/api/file-shares`, `/api/share-users`, `/api/file-protocols`, `/api/file-page` and
`/api/file-sharing/settings`, links under `/api/file-shares/{id}/links`, File Connections under `/api/file-connections`, Transfer Jobs under `/api/transfer-jobs`, and
your own file access under
`/api/me/file-access` (see [API](API.md#file-sharing) and [openapi.json](openapi.json)). The
File Share page's API is under `/files-api/` and is not part of the management contract: it is for the page, and may
change between versions.
