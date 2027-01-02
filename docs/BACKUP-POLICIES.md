# Backup policies

Backup policies back up servers' files, Docker volumes and command output, such as database dumps, with [restic](https://restic.net). restic runs on the server, through its WeManageIt agent. Its snapshots are:

- **deduplicated:** unchanged data is never stored twice
- **incremental:** after the first run, only changed data is sent
- **encrypted on the server:** the repository is encrypted before anything leaves the server

Restoring needs only restic and the repository password, not WeManageIt.

WeRecoverIt, the Backup edition as an app of its own, has everything on this page except the [backup gate before updates](#backup-gate-before-updates), which only the full WeManageIt's updates consult, and new shared values for repositories ([Installing WeRecoverIt](WERECOVERIT.md#what-werecoverit-leaves-out)).

Find them under **Backup & Recovery → Backups**, whose tabs follow how you work through backups:

- **Overview:** whether everything is protected (below)
- **Policies:** policies, their schedules, last runs and history
- **Snapshots:** what can be restored
- **Recovery:** containers and whole machines to restore whole, and recovery media ([below](#containers-and-whole-machines))
- **Repositories:** where policies save to
- **Coverage:** what is protected and what is left out
- **Core Database:** snapshots of WeManageIt's own database ([BACKUPS.md](BACKUPS.md))

Proxmox Backup Server is a plugin now ([PBS.md](PBS.md)). While servers saved by the former built-in integration wait for it, Backups says how many and links to the Marketplace; once it is installed, it links to the plugin's page.

All of it is for administrators, and for people given the **Backup operations** [right](PERMISSIONS.md#rights) (destructive restores, deletion and recovery-material export are separate rights). A **Backup policies** [resource permission](PERMISSIONS.md#resource-permissions) gives someone one policy and its runs.

## Overview

Backups opens on its **Overview**:

- **the verdict**, one line in words: failing policies first, then policies needing attention, then copies older than 2 days, then copies whose integrity was never checked; only when none of those apply does it say every copy is fresh and checked. Beside it, how many policies are enabled on how many servers, and how many passed a restore test in 30 days;
- totals: fresh copies, copies whose integrity was checked, and policies restore-tested in 30 days, each of all;
- **Needs attention**: enabled policies whose last run did not succeed, that have not backed up successfully for 2 days, or that never ran. A failure leads with a plain summary and a link to its fix ([common errors](COMMON-ERRORS.md)), with the original text under **Full Error**. Each policy also names the newest snapshot that you can restore from and its age; a repository that failed its last integrity check does not count;
- **Policies**: each policy's **run history**, its last 14 runs oldest first, each drawn by its shape (filled succeeded, half-filled partial, crossed failed, dashed running) and summarised in words; then each destination as a separate copy with its freshness and integrity check, the next run and the last restore test;
- **Repositories**: what each repository stores as a share of everything measured, with its compression, snapshots, policies and integrity check. Restic repositories have no fixed size, so free space is never guessed, and an unmeasured repository says so;
- **Last 30 days**: runs per day by outcome (succeeded, partial, failed or interrupted) and the bytes they added to repositories;
- **Recent runs**, each with its execution output, and its policy leading to that policy's snapshots.

The workspace status on the main Overview has a **Backups** card with the number of policies needing attention, and how many failed. It opens Backups. The same data is available as `GET /api/backup-dashboard`.

## Coverage

**Coverage** (a tab of Backups) shows, for each server with the agent, what backups protect:

- the **server** itself, through the enabled policies that back up its paths or command output;
- each **Docker volume**, through a policy's volume source, an every-volume source that does not skip it, or a path source over its data directory;
- each **container**, through the volumes and directories it mounts. It is as protected as its weakest mount: one unprotected mount makes it unprotected, and it names the mounts not backed up.

Each shows the policies covering it, its latest successful copy and its latest passed [restore test](#restore-tests):

| Status | Means |
|---|---|
| Protected | Copied within the stale limit (48 hours by default) and restore-tested within the verification limit (30 days) |
| Unverified | Copied recently, but no passed restore test of its data recently |
| Stale | Covered, but never copied successfully or not within the limit |
| Unprotected | No enabled policy covers it |
| No data | A container with no volumes or bind mounts |

Change both limits on the tab, or list only what needs attention. Servers that cannot list their containers and volumes, such as offline ones, say so and show only their own coverage. `GET /api/backup-coverage` returns the same, with `staleHours` and `verifyDays`.

## Backup gate before updates

The **backup gate** (on the Coverage tab) makes updates wait for the backups of exactly the data they change. It applies to image updates, on request and automatic, and to vulnerability fixes:

| Update | Data it changes |
|---|---|
| A container's image | Each of the container's volumes and bind mounts |
| A stack's services | Each volume and bind mount of the stack's containers |
| A server's packages | The server's files and command output that policies back up |

Each piece of data passes when it has a successful copy within *Copy within (hours)* (24 by default) in at least *Repositories with a copy* repositories (1 by default), and a passed [restore test](#restore-tests) of its data within *Restore-tested within (days)* (30). **An unverified or unknown backup does not satisfy the gate**: data no policy covers, never backed up, or never restore-tested fails it. Containers with no volumes or mounts have nothing to back up and pass.

| Gate | Effect |
|---|---|
| Off | No effect (the default) |
| Warn | The update goes ahead; its event and output say what is missing |
| Block | The update waits. A requested update is refused with why; an automatic one is recorded as *blocked* and tried again at the next check; a vulnerability fix fails |

`POST /api/backup-gate/check` shows the verdict for a container, stack or server without updating anything. This gate is separate from vulnerability remediation's own *backup first* setting, which asks only for a recent successful run on the server; both apply.

## Prepare the server

Policies run on Linux servers and [Windows computers](WINDOWS.md#backups) with the WeManageIt agent. This section is about Linux. Backups are off until the agent allows them. WeManageIt cannot switch these on itself: when a run or a source check is refused because one is off, it says which (*Backups are not enabled on storage-01. This is switched on from the server, not from WeManageIt.*) with a **Change Agent Options** button. The button, also on each Server in **Servers**, writes the command to run on the server as root with **Backups**, **Backup Commands** or **Machine Images** ticked, and shows when the agent reconnects with them ([Change Agent Options](AGENT-SETUP.md#change-agent-options-in-wemanageit)). The flags behind them:

| Agent flag | Allows |
|---|---|
| `-backups` | Backing up paths and Docker volumes the agent can read, to repositories set in Core |
| `-backup-commands` | Also hooks and command sources. They run commands on the server as the agent's user |
| `-restic PATH` | Use this restic executable (default: `restic` on PATH, version 0.17 or later) |
| `-rclone PATH` | Use this rclone executable for SFTP and rclone repositories (default: `rclone` on PATH) |
| `-machine-backups` | Also machine sources: every file on the server, or whole disks. Needs the agent running as root on the host |
| `-recovery` | Bare-metal restores, in a recovery environment only (see [Containers and whole machines](#containers-and-whole-machines)) |
| `-backup-mount HOST=AGENT[:ro]` | A host directory backups may reach, and where the agent sees it (repeatable; see below) |

The agent image includes restic and rclone. When the agent runs in a container, it reads paths as the container sees them. Mount what policies back up **at the same paths**, so the snapshots carry the host's paths:

```yaml
    command:
      - -core=https://manage.example.org
      - -name=storage-01
      - -backups
      - -backup-commands
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - /var/lib/docker/volumes:/var/lib/docker/volumes:ro   # Docker volumes
      - /srv:/srv:ro                                        # files
      - /srv/backups:/srv/backups                           # a local repository
```

### Backup mounts

Mounting at the same paths is not always possible: a Windows drive, a NAS share mounted elsewhere, or a host directory you would rather not expose under its own name. Give the agent **backup mounts** instead, one `-backup-mount` per host directory, as *host directory*=*where the agent sees it*:

```yaml
    command:
      - -backups
      - -backup-mount=/srv=/host/srv:ro
      - -backup-mount=/srv/backups=/host/backups
      - -backup-mount=/var/lib/docker/volumes=/host/volumes:ro
      - -backup-mount=C:\=/host/c:ro          # a Windows drive, as Docker Desktop or WSL mounts it
    volumes:
      - /srv:/host/srv:ro
      - /srv/backups:/host/backups
      - /var/lib/docker/volumes:/host/volumes:ro
      - /mnt/c:/host/c:ro
```

With backup mounts:

- policies, and local repositories, name **host** paths (`/srv/app`, `C:\Users\Kim\Documents`); the agent translates them through the most specific mount. Windows paths match without regard to case, with either slash.
- only what is under a mount is reached. Any other path is skipped, with the reason, and a local repository elsewhere fails.
- Docker volumes are found through a mount that covers their data directory.
- `:ro` marks a mount the agent never writes to. Before a backup writes to a local repository, the agent refuses a read-only mount, a read-only file system, a directory it may not write to, or a mount that is missing in the container (*not available to the agent*). restic never starts for that repository, and the other repositories still run.

The source check shows each host path with where the agent reads it. Snapshots record the agent's paths.

For a systemd install from the install command, use **Change Agent Options**, or run `install.sh --update-options --backups` (add `--backup-commands` or `--machine-backups`) with the server's other options. For a manual systemd install, use [deploy/wemanageit-agent-backups.conf](../deploy/wemanageit-agent-backups.conf) and install restic from your distribution or [its releases](https://github.com/restic/restic/releases).

restic keeps its cache in `/var/lib/wemanageit-agent/restic-cache`.

## Repositories

A repository is where restic stores snapshots. Several policies can share one; each snapshot records the policy, source and server.

Choose its **kind** and fill in its fields; WeManageIt builds the restic repository from them:

| Kind | Fields | Credentials |
|---|---|---|
| Directory on the server | An absolute directory on the policy's server | — |
| S3-compatible storage | Service (Amazon S3, MinIO, Backblaze B2, Cloudflare R2 or another), endpoint (not needed for Amazon S3), bucket, prefix (a folder in the bucket, so several repositories can share it) and region (R2 uses `auto`) | Access key ID and secret access key |
| SFTP server | Host, port (22), user, directory, the server's **host key**, and whether to sign in with a private key or a password | The private key (unencrypted, OpenSSH or PEM) or the password |
| REST server | The address of a [rest-server](https://github.com/restic/rest-server) (or another server of restic's REST protocol) with the repository's path, its CA certificate when it has a private CA, and whether it is **append-only** | The server's user and password |
| rclone backend | Any [rclone backend](https://rclone.org/overview/) by name, such as \`drive\` (Google Drive), \`onedrive\`, \`azureblob\`, \`dropbox\` or \`webdav\`, the repository's path on it, and options one per line as \`key = value\`, as in \`rclone.conf\` | Secret options, named in lowercase as in \`rclone.conf\`, such as \`token\` (from \`rclone authorize "drive"\`), \`client_secret\` or \`key\` |
| Other restic repository | A restic repository string: an absolute path, or `s3:`, `sftp:`, `rest:`, `rclone:`, `b2:`, `azure:`, `gs:` or `swift:` followed by its address. See [restic's documentation](https://restic.readthedocs.io/en/stable/030_preparing_a_new_repo.html). | Environment variables, as below |

SFTP repositories use rclone's SFTP client, through restic's rclone backend, so they work with a password as well as a key and need no `ssh` program on the server. WeManageIt **verifies the server's host key**: enter it as `ssh-keyscan -t ed25519 host` prints it. A server that presents another key fails that repository. The key or password is written to a private file only while a run needs it, and the password is given to rclone obscured.

rclone backends are repositories like any other: the same policies, schedules and history run them, through restic's rclone backend and the agent's rclone. Options that rclone stores obscured, such as WebDAV's \`pass\`, take the obscured value \`rclone obscure\` prints. An OAuth token for Google Drive or OneDrive comes from \`rclone authorize\` on a machine with a browser; rclone refreshes it during runs, but WeManageIt keeps the saved one, so re-authorize when it is revoked.

An **append-only** REST server (\`rest-server --append-only\`) keeps snapshots from being deleted or changed, even by someone holding the repository's password, so a compromised server cannot destroy its backups. Backups work as usual; WeManageIt never forgets or prunes snapshots there, and the server refuses it anyway.

For example, MinIO at `https://minio.example.org:9000`, bucket `backups` and prefix `storage-01` becomes `s3:https://minio.example.org:9000/backups/storage-01`, and Amazon S3's bucket `company-backups` becomes `s3:s3.amazonaws.com/company-backups`. The region is given to restic as `AWS_DEFAULT_REGION`.

| Field | |
|---|---|
| Password | Encrypts the repository. **Keep a copy outside WeManageIt**; without it nothing can be restored. |
| Credentials and variables | Environment variables given only to restic, such as `AWS_ACCESS_KEY_ID`/`AWS_SECRET_ACCESS_KEY`, `B2_ACCOUNT_ID`/`B2_ACCOUNT_KEY` or `RESTIC_REST_USERNAME`/`RESTIC_REST_PASSWORD`. A kind's credential fields are stored the same way. |

The password and credentials are encrypted in Core and never shown again:

- leave the password empty when editing to keep it
- a variable with an empty value keeps its saved value
- removing a variable deletes it

The password and each credential can instead come from a **shared value** in [Shared configuration](SHARED-CONFIGURATION.md) (*Password from* and *… from* in the editor): the repository names the value, and Core reads it only when a run or a test needs it. Rotating a shared credential then changes it everywhere it is used. A repository's password must still open the repository: changing a shared password changes the key restic tries, not the repository's own keys.

### Importing existing repositories

A restic repository made elsewhere (by hand, another tool, or a WeManageIt install you are replacing) can be added like any repository, with its password. **Import History** in its menu then lists its snapshots from a server that can reach it, any server with the agent, not necessarily the one that made them, and adds them to WeManageIt's snapshot catalog marked *imported*, with who imported them and when. Nothing in the repository changes, and neither its original policy nor its original server is needed. Snapshots WeManageIt made carry their policy's tag, and are linked to that policy when it still exists. Importing again adds only new snapshots.

**One record per repository.** Policies share a repository by choosing the same record. A second record for the same location (the same derived restic repository) is refused, and the existing one is named.

A repository that does not exist yet is created by the first backup. An existing repository is used as it is; a wrong password fails that repository.

### The snapshot catalog

WeManageIt keeps a **catalog** of the snapshots in each repository, so their history survives the repository's record, the policy and the server. Synchronizing a catalog lists the repository's snapshots from a server and makes the catalog match. Snapshots WeManageIt has not recorded are added (as *imported*, with who synchronized). Records of snapshots no longer in the repository, such as those forgotten with restic directly, are removed. Nothing in the repository changes.

The catalog is synchronized:

- **after every backup**, for each of its repositories, which also covers its retention. Snapshots the run made are linked to the run and its execution;
- on request: **Sync Catalog** (in a repository's menu) from a server you choose, or **Sync all** for every enabled repository. Sync all reads each repository from the server of a policy that uses it, or else the server of its last connection test, and names the repositories it could not;
- **periodically**, every *Sync catalogs every (hours)* hours (under the repository list; 0, the default, turns it off), for every enabled repository not synchronized within that time. It runs as the administrator who set it, and stops, saying so, if that account is no longer an active administrator.

Each repository shows when its catalog was last synchronized, or why the last synchronization failed.

**Snapshots** (a tab of Backups) lists the catalog of every repository, newest first, 50 at a time (*Load more*). Filter it by policy, repository, host (the server or machine that made the snapshot), origin (made by a policy, or imported) and day range. Each snapshot shows its time, restic ID and tags, repository, policy and source (and volume), host, paths, the size and file count the backup read and what it added, and its origin: the backup run's execution, or who imported it and when. The API (`GET /api/backup-snapshots`) takes the same filters, with times in RFC 3339, and a cursor for the next page.

### Browsing snapshots

**Browse** (the folder on a snapshot) lists the snapshot's directories one at a time, with each entry's type, size, modification time, mode, owner and, for links, target. Snapshot paths are as restic names them: `/srv/app`, and `/C/Users` for a Windows `C:\Users`. *Restore this directory* opens a restore of the directory you are in.

Listings are read through a server's agent without locking or changing the repository. By default that is the server that made the snapshot while it is online, else another online server with the agent that can reach the repository, as when the original host is lost; the dialog says which. *Read through* picks one. Listings stop at 5000 entries per directory.

**Downloads**: the arrow on a file downloads it, and on a directory, or *Download as ZIP* for the directory you are in, downloads it as a ZIP archive. The server's agent streams it from the repository (`restic dump`, with `--archive zip` for directories) through Core to your browser as restic reads it. Nothing is staged on the server or on Core, so large downloads take no disk space but cannot resume. Each download first gets a **ticket**: a link that works once, for the administrator who asked, for one minute, for that path of that snapshot only. Paths are absolute snapshot paths without `..` parts. Downloads are audited (`backup.snapshot.download`). An error before any data arrives is reported; one midway ends the download early, and a ZIP cut short does not open. Snapshots of a repository removed from WeManageIt cannot be browsed until it is added again.

### History after deletions

Snapshot history outlives what made it:

- **Deleting a policy** keeps its snapshots in the catalog under the policy's name; only its run history goes. Deleting a server deletes its policies, with the same result.
- **Deleting a repository record** keeps its snapshots in the catalog, with the repository's name and location, but deletes its password and credentials. Snapshots shows such repositories with how many snapshots are kept. **Add it again** asks for the location (prefilled), password and backend credentials, and adding a repository at the same location, here or under Repositories, attaches the kept snapshots to it again.
- **Restore** (on a snapshot) restores it through any server with the agent that can reach its repository, defaulting to the server that made it. When that server is gone, the dialog says so; restore through another one.

**Removing a record** (**Remove Record** in a snapshot's menu) takes it out of the catalog only, after you type its short ID, and is audited (`backup.snapshot.record.remove`). It is not deleting the snapshot: the snapshot and its data stay in the repository and restic can still restore it, and while it is there the next synchronization records it again. Snapshots leave repositories through the policy's [retention](#retention) (forget and prune). Core's own database snapshots have their own deletion, under *Core database*. Remove records of snapshots that are already gone, such as those of a lost repository whose catalog cannot be synchronized.

### Append-only and object-locked storage

**Deletions** in the repository editor says whether the storage accepts deletions:

| Choice | For |
|---|---|
| Allowed | Ordinary storage: retention forgets and prunes snapshots there |
| Append-only | A REST server started with `--append-only`, or other storage that takes new data but refuses deletions |
| Object lock (WORM) | S3 Object Lock or other write-once storage that keeps objects for a retention period |

WeManageIt never forgets or prunes snapshots in append-only or object-locked repositories. Core refuses that maintenance, and the agent refuses it again when asked. On write-once storage a prune would rewrite the index while the packs it drops stay locked, so retention there is the bucket's own retention. A REST repository marked *Append-only server* is append-only whatever is chosen. The list shows *Append-only* or *Object lock* on such repositories.

The setting describes the storage; it does not configure it. Turn on object lock and its retention on the bucket, or start rest-server with `--append-only`, with the storage provider.

### Size and maintenance

**Measure Stored Size** (in each repository's menu) reads, from a server you choose, what the repository stores after deduplication and compression, what that is before compression, and how many snapshots it holds, without locking it. The list shows the last measurement, when and from which server it was taken, under *Stored*; a repository never measured shows *Not measured*.

Measuring runs as **repository maintenance**, a `backup.maintenance` execution in Executions that holds the repository, so maintenance of one repository runs one at a time. Maintenance running or waiting shows on the repository, and opens its output.

### Replication

**Replication** (in a repository's menu) keeps a second physical copy of another repository's snapshots in this one, with `restic copy` run by a server whose agent reaches both. **Copy now** copies what is missing; to copy on a schedule, add the Procedure step **Copy snapshots into a backup repository** (`backup.replicate`) to a scheduled Procedure. Each copy is repository maintenance in Executions and holds both repositories.

- A copy adds what the target lacks and never deletes. Snapshots forgotten in the source stay in the target until the target's own retention (a policy that saves there) or a person removes them.
- An empty target is created with the source's chunker parameters, so copied data deduplicates as it did in the source.
- One restic process copies both ways at once, so two repositories that need different values of the same backend variable (two sets of S3 keys, for example) cannot be copied by one server; WeManageIt refuses before starting.
- A canceled or interrupted copy keeps what it saved; the next copy continues from there.
- After a copy, the target's catalog is synchronized, so its recovery points and freshness show the copies. The repository records the last copy's result and time.

### One at a time per repository

Backups, retention, integrity checks, measurements and restores that use the same repository run **one at a time**. Each execution holds its repositories while it runs, taking them in a fixed order so two executions never wait for each other. Policies that share a repository, and maintenance on it, take turns, and policies on different repositories run side by side.

- An execution that finds a repository busy **waits**. Its output says which execution it is waiting for, and the repository list shows the execution holding it and those waiting. A waiting execution uses one of the execution slots set in Executions.
- **Wait for a busy repository** (under the repository list, 60 minutes by default) bounds the wait. An execution still waiting then fails with the repository and what held it, and a backup's policy history shows the failed run.
- After waiting, a backup **checks its policy again**: a deleted policy stops, a disabled one stops unless it was run manually, and repositories added meanwhile are held too. The output notes when the policy changed after the run was queued; the run uses the current version.
- One of each kind of maintenance is queued per repository at a time; another request answers that one is already queued. Restores queue freely.

### Bandwidth limits

**Bandwidth** (under the repository list) bounds how fast backups, restores, checks, browsing, downloads and other work move data to and from repositories, in KiB/s, separately for upload and download:

- a **server**'s limit applies to everything its agent does with any repository;
- a **policy**'s limit applies to its backups (and the retention after them);
- a **repository**'s limit applies to all work with it, from any server.

The **lowest** limit set applies in each direction. **Effective limits** shows, for a server and optionally a policy, the limit that applies to each repository and where it comes from; a backup's, restore's, restore test's and integrity check's output also states it. Limits are restic's own (`--limit-upload`, `--limit-download`), so they bound every backend, rclone and SFTP included, and apply per restic process: two repositories written at once each get their limit. Setting both directions to 0 removes a limit. Agents released before limits ignore them.

### Repository keys

Two kinds of key protect backups, and they are separate:

| Key | Protects | Where it lives |
|---|---|---|
| The **repository password** (data key) | The backups: restic encrypts every snapshot with the repository's master key, which each of its restic keys unlocks with a password | In the repository (restic keys) and, encrypted, in Core |
| Core's **master.key** | The secrets Core stores, including repository passwords | Core's data directory (see [BACKUPS.md](BACKUPS.md)) |

Losing the repository password loses the backups; losing master.key loses only Core's copy of it. Keep the repository password (or a reveal of it) somewhere Core is not.

**Keys** in a repository's menu manages its data key through a server's agent:

- **Rotate** to a password you bring (12 characters or more), or leave it empty to generate one (256 random bits). The agent adds a restic key for the new password, checks that it opens the repository, then removes the key the old password opened; backups and restores use the new password from then on. The new password is stored before anything changes, so a rotation that stops halfway never loses access: its version shows *failed* with whether both passwords open the repository. Each password is a **version**: *active* (in use), *retired* (removed from the repository), *failed* or *pending*. Passwords are never listed.
- **Keys in the repository** lists the restic keys the repository holds, read through the agent. **Revoke** removes one that is not in use, such as a key added by hand outside WeManageIt or left by a rotation that did not finish. The key in use cannot be revoked; rotate it instead.
- **Reveal for recovery** shows the password in use to an administrator who signed in within the last five minutes and gives a reason. Every reveal is recorded with the repository (who, when, why) and audited.

Repositories whose password is a shared value are rotated outside WeManageIt: change the password with `restic key add` and `restic key remove`, then update the shared value. Append-only and object-locked storage may refuse removing the old key; the rotation then reports that both passwords open the repository.

To recover without Core, reveal (or keep) the password, then follow [Restoring with restic](#restoring-with-restic).

### Integrity checks

**Check Integrity** (in each repository's menu) runs `restic check` from a server you choose, as repository maintenance with its output in Executions. Choose how deeply:

| Check | Reads | Finds |
|---|---|---|
| Structure and metadata only | The index and snapshots | Missing packs, broken trees and index errors |
| Also read a sample of the data | That, and a percentage of the data (`--read-data-subset`) | Also damaged data in the part it reads; different checks read different parts |
| Also read all of the data | That, and every pack (`--read-data`) | Any damaged data. It downloads the whole repository |

The repository shows its last check: *Intact*, or *Damaged* or *Check failed* with restic's message, the packs restic named, and the repair steps. The steps are to read restic's troubleshooting guide, `restic repair packs <packs>` for damaged packs, `restic repair index`, `restic repair snapshots --forget`, then a backup and a full check. The failed execution lists them too. WeManageIt does not repair repositories itself.

**Check Schedule** (in each repository's menu) checks it on a schedule of its own, independent of the policies that save to it: a cron expression and timezone, the check depth and the server to check from. It runs as a managed Procedure, *Repository check: <name>*, with a Schedule, like a policy's schedule; turning it off removes them, and so does deleting the repository. Procedures can also check repositories with the *Check a backup repository's integrity* step (`backup.verify`), which uses the repository's schedule settings, or a metadata check from the server of a policy using it.

### Testing and disabling

**Test connection** (in the editor, before saving, and on each repository) opens the repository from a server you choose, with its password, without creating or changing anything. The result is one of:

| Result | Means |
|---|---|
| Opens | The repository is there and the password opens it |
| Empty | Nothing is there yet; the first backup creates the repository |
| Wrong password | A repository is there, and this password does not open it |
| Unreachable | The server could not reach it, with restic's reason (a test gives up after 30 seconds) |

The last test of each repository shows in the list. Saving a policy tests its repositories from the policy's server: a repository with a wrong password or that cannot be reached refuses the policy, and an empty one is noted. When the server cannot test (offline, or an older agent), the policy is saved with a warning.

A **disabled** repository is left out of every policy's runs, and the run says so; a policy whose repositories are all disabled fails. Disable a repository while its storage is being replaced, for example.

Deleting a repository in WeManageIt does not touch its data. A repository a policy saves to cannot be deleted.

## Policies

A policy names:

- **a server**, where restic runs
- **sources**
- **exclusions:** restic `--exclude` patterns such as `*.tmp` or `/srv/app/cache`, for path and volume sources; directories with a `CACHEDIR.TAG` are also skipped
- **repositories**, in priority order
- **a schedule**
- **hooks**
- **variables** for hooks and commands

### Sources

| Kind | Backs up |
|---|---|
| Files and directories | Absolute paths, one snapshot for the source |
| One Docker volume | The volume's data directory, found from Docker when the backup runs |
| Every Docker volume | Every volume on the server when the backup runs, except those left out, one snapshot each. Volumes added since the last run are included and reported, and volumes that went away are reported; nothing needs restarting. |
| Command output | A command's standard output, streamed into the snapshot as a file without a dump file on disk, such as `docker exec postgres pg_dumpall -U postgres` saved as `database.sql`. It has arguments (one per line, no shell) and an optional timeout. |
| A container | A container's volumes and bind mounts, its configuration (`docker inspect`) and Compose files as one recovery point, and optionally its image; made consistent by a pause, a stop, or commands run inside it. See [Containers and whole machines](#containers-and-whole-machines) |
| The whole machine | Every local file system with the disk layout, or whole disks as images, for bare-metal restores. See [Containers and whole machines](#containers-and-whole-machines) |

**Review Policy** ends the editor. The review names the Server, the next run and the repositories; asks the Server which sources it can read now and whether each repository opens; and lists the hooks and containers that stop or pause on every run and what retention forgets. A repository that does not open, or a name in use, stops it. Nothing is saved or backed up until **Save Policy**.

**Check sources** in the editor asks the server what it can back up now: each path, volume and command, protected or skipped, with the reason. For example:

- a path that does not exist, or is not mounted into the agent's container
- with backup mounts, a path under none of them
- a volume whose data is not visible to the agent
- a command that is not installed, or needs `-backup-commands`

Every run lists the same at the top of its output.

A command source runs once per backup and its output goes to every repository at the same time, so every copy holds the same dump. If the command fails or times out, restic is stopped before its input ends, and no repository keeps a partial dump.

### Repositories and partial failures

A policy saves to up to eight repositories, in order. This gives you independent copies, for example a local disk, a NAS over SFTP and S3 for 3-2-1. Each is checked and written separately; one failing does not stop the others.

A run is:

- **succeeded:** every source was saved completely to every repository
- **partial:** something did not work, and the execution fails with what. That is:
  - a repository failed
  - a source was skipped
  - restic could not read some files (an *incomplete* snapshot that holds the rest)
  - a source was not saved
- **failed:** nothing was saved, a pre hook stopped the backup, or a post hook failed

### Retention

**Retention** in the policy editor says how many of the policy's snapshots each run keeps: the last *n*, and the newest of each hour, day, week, month and year (restic's `--keep-last`, `--keep-hourly` and so on). It applies to each source separately (`restic forget --tag wmi:policy:<id> --group-by host,paths`), in each repository, right after the backup, in the same execution. Leaving every field empty keeps everything.

- A repository is only cleaned up after every source was saved to it. When a source failed there, nothing is forgotten, so a failing backup never thins out the copies you have.
- [Append-only and object-locked](#append-only-and-object-locked-storage) repositories are skipped, and the run says so.
- **Prune** also removes the data only forgotten snapshots used (`restic prune`). It takes longer and locks the repository meanwhile. Without it, forgotten snapshots' data stays until a later prune.
- The run's output and history show, for each repository, how many snapshots were kept and forgotten. Forgotten snapshots leave WeManageIt's snapshot catalog. A retention failure makes the run partial, with the reason.

**Preview retention** (in the policy editor's Summary section, for a saved policy) asks the server's agent what the retention being edited would keep and forget in each repository now (`restic forget --dry-run`), changing nothing. It lists the snapshots each repository would forget, says whether their data would be pruned in the same run or stay until a prune, and shows held snapshots as kept. `POST /api/backup-policies/{id}/retention-preview` takes an optional `retention` to preview before saving.

#### Holds

**Hold** (the lock on a snapshot in Snapshots) keeps a recovery point through its policy's retention until it is released, or until the date you choose. It needs a reason, records who held it, and is audited (`backup.snapshot.hold`, `backup.snapshot.release`). The agent works out what retention would forget, takes held snapshots out, and forgets the rest by ID, so held snapshots keep their IDs.

- A hold is WeManageIt's protection. Someone with the repository password can still delete the snapshot with restic directly; for protection against that, use [append-only or object-locked storage](#append-only-and-object-locked-storage).
- An agent too old to honour holds would forget held snapshots, so when a policy has holds and its server's agent cannot preview retention, retention is skipped for that run and the output says to upgrade the agent.
- `GET /api/backup-holds` lists the holds in force; `PUT` and `DELETE /api/backup-snapshots/{id}/hold` hold and release.

### Interruptions

A backup whose server stops answering midway (the agent stops or its connection drops long enough for Core to count the server offline) ends as **interrupted**, a status of its own in the policy's history.

A backup is interrupted when the connection to its server is lost during it: the server goes offline, or its agent stops reporting on the backup, so WeManageIt cannot know how far it got. By default an interrupted backup fails like any other. **Try again when the connection to the server is lost** (under *Interruptions* in the editor) opts a policy in to recovery:

- the execution keeps its repositories, waits for the server to reconnect (*Minutes to wait for reconnection*, per attempt), and runs the backup again with the policy as it is then;
- it tries at most *More attempts* (1–5) more times, each recorded as a run in the history;
- after the last attempt, or when the server does not come back in time, the execution fails and the last run says why.

Only backups are tried again. Restores, checks and other executions are never repeated by themselves, and executions interrupted by restarting WeManageIt stay interrupted as before; the policy's next scheduled run backs up again.

### Hooks

Hooks run commands on the server with arguments (no shell) and a deadline (default 300 seconds), for example to pause an application or flush a database:

- **Before the backup** (pre): if one fails with *Fail*, nothing is backed up.
- **After the backup** (post): post hooks always run, even after a failed or canceled backup, with `WMI_BACKUP_STATUS` set to `succeeded`, `partial` or `failed`. A failing post hook with *Fail* fails the run; the snapshots are still saved.
- *Report and continue* only reports the failure.

Hooks and command sources also receive:

- `WMI_BACKUP_POLICY`
- `WMI_BACKUP_PHASE` (`pre`, `post` or `source`)
- the policy's variables
- `PATH`, `HOME`, `LANG`, `TZ` and proxy settings from the agent's environment

They never receive the repository passwords or backend credentials; only restic does.

### Variables and redaction

Put credentials such as `PGPASSWORD` in the policy's variables, not in arguments. They are encrypted in Core and write-only, like repository credentials. Wherever their values appear in the output, they are replaced with `[redacted]`. That includes repository passwords and backend credentials, and the URL-escaped forms of each.

### Schedules and history

A schedule is a five-field cron expression in a timezone. Saving creates a Procedure and a Schedule named **Backup policy: *name***. They show under Procedures and Schedules with their occurrences, and run on WeManageIt's scheduler:

- **Disabling** the policy disables its Schedule.
- **Clearing** the schedule removes both.
- **Missed** backups run once when Core is back.
- **Extra stages** can be added to the Procedure, such as a notification.

**Back up now** runs a policy at once, also when it is disabled. The **Run a backup policy** step adds a policy to any Procedure; disabled policies refuse to run from Procedures.

Each run is a `backup.run` execution, with live output and cancellation. One run of a policy happens at a time. The policy list shows the next and last run. **History** shows the last 50 runs with:

- the trigger and outcome
- each repository's result and the data it added
- volumes added or removed
- a link to the output

Runs can take up to 24 hours, within the execution timeout under **Executions → Queue Settings**.

### Each Server's backups

A policy backs up one Server, so a Server's backups are those of the policies that name it. `GET /api/backup-servers` rolls them up for every agent Server: a status (`protected`, `running`, `overdue` when nothing succeeded in the last 48 hours, `partial`, `failed`, `never` or `unprotected`), the newest run of its enabled policies with its error and execution, the last success, the soonest scheduled run, every policy with its sources, schedule, retention and repositories, and the count and time of its newest recovery points. `GET /api/backup-servers/{id}` adds the Server's 20 newest recovery points, and `POST /api/backup-servers/{id}/run` backs it up now: it queues a run of every enabled policy of the Server, leaving any already running to finish. All three are for administrators. WeRecoverIt's Servers page shows them ([Servers](WERECOVERIT.md#servers)).

## Restoring

**Restore** (in each repository's menu, in the red group with **Delete**) restores a snapshot through a server's agent, any server that can reach the repository, as a `backup.restore` execution with live output; canceling it stops restic. Choose:

- the **snapshot**, by its ID or `latest`;
- optionally a **directory in the snapshot**, such as `/srv/app`, to restore only its contents. restic names a Windows path `C:\Data` as `/C/Data`. Without one, the whole snapshot is restored under its full paths;
- the directory to **restore into**, absolute on the server. It must be empty or new: a restore never writes over existing files. With [backup mounts](#backup-mounts) it is a host path, and the agent refuses read-only mounts and file systems, missing mounts and directories it may not write before restic starts.

### Reviewed restores

**Restore** on a snapshot in *Snapshots*, and *Restore this directory* while browsing, restore through a reviewed plan:

1. Choose **what**: the whole snapshot, or selected files and directories (snapshot paths, one per line). Choose **where**: into another directory, empty or new, or **back to the original location**. Choose which **existing files** it overwrites there: those that differ from the backup (default), only those older than the backup, all of them, or none, restoring only what is missing. Choose the **server**: by default the one that made the snapshot when it is online, else another one that can reach the repository, as when the original server is lost.
2. **Review restore** plans it on the server with a dry run (`restic restore --dry-run`) that writes nothing. It shows how many files would be new, overwritten and left unchanged, the bytes written, and the files written, overwritten ones marked. Restoring over the original location asks you to type the snapshot's short ID.
3. **Restore** queues the plan as a `backup.restore` execution. It plans again first and stops without writing anything if the destination or the snapshot changed since the review (any file the plan would write, or its size or time). Each plan runs once and expires after an hour.

Into a directory, one selected directory restores its contents, one file restores the file, and several paths keep their full paths below the directory. In place, each path goes back where it was backed up, through the agent's [backup mounts](#backup-mounts), whose read-only mounts are refused. The [Windows agent](WINDOWS.md#backups) puts files back on their own drive. Elsewhere, restoring in place from a Windows snapshot needs backup mounts for its drive (restic names `C:\x` `/C/x`), or a directory instead. Files the snapshot does not hold are left alone.

### Restore tests

A backup is only as good as its restore. A **restore test** (**Test** on a snapshot) proves the data comes back readable, not just that restic exited cleanly:

1. The server's agent restores the snapshot, each of its paths, into a private temporary directory beside its identity file, away from live data.
2. restic verifies what it wrote against the repository (`restic restore --verify`).
3. The agent reads every file back in full and compares the files and their sizes with the snapshot's own listing: a file missing, unreadable or of the wrong size is a problem.
4. The temporary directory is removed, whatever happened.

It **passes** only with no problems and at least one file read back; otherwise it **fails**, listing up to 20 problems. When the server goes offline or its agent stops reporting during the test, it is **interrupted**: whether it ran, and whether its directory was removed, is unknown; its execution ends interrupted too, and the agent removes stale restore-test directories when it starts again. Each test is recorded: status, files read back and bytes, problems, server, how long, whether the directory was removed, and its execution. Snapshots shows each snapshot's last test, and the Overview the recent ones. `GET /api/backup-restore-tests` lists them by snapshot or policy.

**Application checks.** Reading files back proves the files, not the application. A policy's **recovery checks** are hooks with the phase *On restored data, in restore tests*. They run only in restore tests, after the read-back, with the policy's variables, `WMI_RESTORE_DIR` (the restored paths, each at its own path below it: `/srv/app` at `$WMI_RESTORE_DIR/srv/app`) and `WMI_SNAPSHOT`. Exiting 0 passes; anything else fails the test. For example, import a database dump into a throwaway container and query it:

```sh
docker run --rm -v "$WMI_RESTORE_DIR/srv/db:/dump:ro" postgres:16 \
  sh -c 'pg_ctl init -D /tmp/pg >/dev/null && pg_ctl -D /tmp/pg -w start >/dev/null &&
         psql -q -U postgres -f /dump/database.sql && psql -U postgres -c "SELECT count(*) FROM orders"'
```

Checks need `-backup-commands` on the server. Their output (the last 4 KB) is kept with the test.

The agent also checks **file metadata**: each file's modification time, and its permissions on Linux, must match the snapshot.

**Evidence.** Each test keeps what it proved, tied to the exact snapshot: the snapshot ID, the repository and server, every check's result and output, and a **manifest digest**. That is the SHA-256 of the sorted list of every file read back with its size and SHA-256, so the same snapshot restores to the same digest, and a different digest means different data. It also keeps the **measured recovery time**: restoring, reading back, checks, and in all. *Evidence* on a restore test downloads it as JSON (`GET /api/backup-restore-tests/{id}/evidence`).

To test regularly, add the Procedure step **Test restoring a backup policy's latest snapshot** (`backup.restoretest`) and give the Procedure a Schedule. It tests the policy's newest snapshot in its first enabled repository, from the policy's server. Restore tests need room on the server for the data they restore.

### Volumes and paths containers use

Restoring in place under a running container corrupts what it holds: a database reading its files while restic replaces them, for example. Before each path of an in-place restore, the agent asks Docker which running containers mount it, or a directory above or below it, as a volume or a bind mount. Those paths are **skipped**, naming the containers, and the other paths are still restored. Read-only backup mounts and file systems are refused too, before anything is written.

The review lists each path with its result, and the execution reports every path: restored, incomplete (with restic's first error), failed, or skipped (with why). A restore where some paths did not come back is **partial** and the execution fails, saying how many and why. When every path is skipped, nothing is restored.

To restore a Docker volume in place:

1. Stop the containers that use it: `docker stop <container>`, or for a Compose stack, *Stop* on the stack, which keeps its volumes. Leave them stopped, not removed, so their configuration stays.
2. In *Snapshots*, find the volume's snapshot (its source shows the volume) and **Restore** it back to the original location. The review shows the volume's path as restored, not skipped.
3. Run the restore, then start the containers again: `docker start <container>`, or *Start* on the stack.
4. Check the application, such as its health check or a database query, before relying on it.

A server without Docker has no containers to guard against. If Docker cannot be asked, paths are skipped rather than written blind.

The execution reports the files and bytes restored. If restic could not restore some items completely, it says how many and names one. A disabled repository can still be restored from. Restoring over live data, in place, and restoring volumes are tracked separately.

## Containers and whole machines

Path and volume sources protect data. Two more kinds protect what runs on it, so it can come back whole: a **container** with its data, configuration and image, and a **whole machine**, down to its disks. The design is in [docs/design/backup-sources-and-restore.md](design/backup-sources-and-restore.md).

### Container sources

A container source names a container on the policy's server. Each run captures, as **one recovery point** (one snapshot per repository):

- the data of each of its volumes and bind mounts. Sockets, devices and tmpfs mounts are not data; they are noted and kept as they are;
- a **manifest**: its `docker inspect` configuration, image, image ID and registry digest, mounts, networks and Compose project;
- its Compose files and `.env`, when the agent can read them;
- with **Also save the image**, the image itself (`docker save`), streamed into a second snapshot of the same capture without touching the disk. Without it, restores pull the recorded digest.

**Consistency** says how the copy is made safe for the application:

| Choice | Effect |
|---|---|
| Pause for the copy | Docker pauses the container while its data is copied and unpauses it right after, even when the copy fails or is cancelled |
| Run commands inside it | Commands run inside the container before the copy (such as `pg_dumpall -f` onto a volume, or `redis-cli SAVE`) and after it, with the policy's variables. Needs `-backup-commands`. A failing first command saves nothing |
| Stop for the copy | Stopped for the copy and started again if it was running |
| Copy while it runs | No downtime; crash-consistent at best |

Snapshots carry `wmi:container:<name>`, `wmi:capture:<id>`, `wmi:part:data` (or `image`) and `wmi:manifest:<path>` tags. Coverage and the backup gate count a container source as covering all of its container's data.

### Machine sources

A machine source images the server. It needs the agent flag `-machine-backups` (it reads every file, secrets included) and the agent running as root on the host: the systemd service (the install command's `--machine-backups` adds the flag, and **Change Agent Options** with **Machine Images** ticked writes the command that adds it later), or a container with the host's `/` mounted read-only and `-host-root`.

- **Every local file system** (default): one deduplicated restic snapshot of the server's root, crossing into every local file system (ext2/3/4, XFS, Btrfs, F2FS, vfat for the EFI partition) and leaving out the contents of network, pseudo and overlay mounts, `/tmp`, `/var/tmp`, swap files and Docker's image layers. With it goes the **disk layout**: every disk's partition table, file systems with their UUIDs and labels, LVM groups (from `/etc/lvm/backup`), mounts, `/etc/fstab`, UEFI or BIOS boot, the bootloader, the kernel and the system. Single files restore from it like from any snapshot.
- **Whole disks**: each listed device as a raw image, through an LVM snapshot of each logical volume when chosen (always removed afterwards), or as it is, which is crash-consistent while in use. Files cannot be browsed in an image.

Layouts a bare-metal restore cannot rebuild (software RAID, ZFS, LUKS, Btrfs) are recorded and named in each run's output; their files still restore one by one.

### Recovery

**Backups → Recovery** lists every container and machine with recovery points, the newest one, and its last restore test. **Restore…** opens a wizard:

1. **Recovery point.** The points, newest first, across every repository, with size, whether the image was saved, holds and restore tests. *Restore to a point in time* picks the newest point at or before a time. The side panel shows what the point holds, read from its manifest.
2. **Target.**
   - A container goes **alongside**, as a copy under a new name with new volumes (`<volume>-restored-<id>`) and its bind mounts' data under a directory you choose, on its own server or **any other**; or **in place of** the original, on its own server: the original is stopped and renamed `<name>-replaced-<id>`, and kept.
   - A machine goes onto a **recovery server**: the machine itself (or its replacement, or a new virtual machine) booted into a live Linux that runs the recovery command (below). Map each of the machine's disks to a disk there. Disks smaller than the original, or with anything mounted (such as the live system's own USB stick), cannot be chosen.
3. **Review.** The server's agent plans the restore without changing anything. For a container: how the image arrives (already there, loaded from the backup, or pulled by digest), each volume, bind mount, network and port, and what stands in the way, such as a name or published port in use (choose *Leave published ports out* for a copy beside the original). For a machine: each disk that will be erased with its model, serial and current partitions, and every step. A plan with conflicts cannot run.
4. **Confirm.** Replacing a container needs its name typed, a bare-metal restore the machine's host name. The plan runs once, within an hour.
5. **Restore.** A `backup.recovery` execution with live output. It plans again first and stops without writing anything if the server, its disks or the snapshot changed since the review. A container restore that fails after renaming the original gives it its name back and starts it again; what it created is listed.

A **bare-metal restore** partitions the disks (`sfdisk`), recreates LVM (`pvcreate --uuid`, `vgcfgrestore`), makes each file system with its original UUID and label so `/etc/fstab` and the bootloader find it, mounts them, restores the files, recreates `/proc`, `/sys`, `/dev`, `/run` and `/tmp`, and in a chroot reinstalls GRUB (UEFI or BIOS) or systemd-boot and regenerates the initramfs. *Enrol as a new server* removes the restored agent identity, for when the original machine still runs. A whole-disk image is written back onto its disk. Then remove the recovery media and start the machine from its disk.

**Recovery media** (on the same page) creates a one-time command, valid for up to 24 hours, to run as root in the live system: it downloads the agent from Core, installs restic and the disk tools from the live system's packages when missing, and runs the agent in the foreground with `-recovery`, enrolled as a server tagged `recovery`. Nothing is installed on the disks. For netbooting, it also gives an iPXE script for a Debian live system: live-config runs Core's hook (`/agent/v1/recovery-hook.sh`, which holds no secrets), which reads Core's address and the key from the kernel command line. A normal agent refuses bare-metal restores.

For a Proxmox VE guest, the hypervisor's own backups are another path: **Infrastructure → Proxmox → Backups** backs up with vzdump, verifies into a temporary guest (a real boot test) and restores as a new guest.

### Container and machine restore tests

The flask on a container or machine in Recovery tests restoring its newest point. The result is recorded with the [restore tests](#restore-tests), so coverage and the backup gate count it:

- **Container**: restores it into temporary volumes on its server (or another), creates it under a temporary name with **no network** and no published ports, starts it, and passes when it keeps running for the test window (30 seconds by default) and, when its image has a health check, is healthy. The container and its volumes are removed afterwards.
- **Machine** (file systems): restores `/boot` and `/etc` into a private directory and checks the image could boot: a kernel and initramfs, the bootloader's configuration, every UUID in `/etc/fstab` among the recorded file systems, and a layout a bare-metal restore can rebuild. A real boot needs a virtual machine: restore onto one, or use the Proxmox verification.

The file read-back test (**Test** in Snapshots) works on container and machine snapshots too.

### Recovery API

`GET /api/backup-recovery/items`, `GET /api/backup-recovery/timeline` (`kind`, `name`, `host`, optional `at`), `GET /api/backup-snapshots/{id}/manifest`, `GET /api/backup-recovery/disks`, `POST /api/backup-recovery/container/plan`, `POST /api/backup-recovery/machine/plan`, `GET /api/backup-recovery/plans/{id}`, `POST /api/backup-recovery/plans/{id}/run`, `POST /api/backup-snapshots/{id}/container-test` and `/machine-test`, and `POST /api/agents/install` with method `recovery`. See the [contract](openapi.json); the CLI reaches them with `wmi call`.

## Restoring with restic

restic also restores everything directly, without WeManageIt. Snapshots carry:

| Field | Value |
|---|---|
| Host | The server's name in WeManageIt |
| Tags | `wmi:policy:<policy ID>`, `wmi:source:<source name>`, and `wmi:volume:<name>` for volumes; for containers and machines also `wmi:container:<name>` or `wmi:machine:<host>`, `wmi:capture:<id>`, `wmi:part:<part>`, `wmi:manifest:<path>` and, for disk images, `wmi:device:<path>` |
| Paths | The paths as the agent read them; command output is `/<saved as name>` |

```sh
export RESTIC_REPOSITORY=s3:https://s3.amazonaws.com/bucket/server-01
export RESTIC_PASSWORD='the repository password'   # and backend credentials
restic snapshots --host storage-01
restic restore latest --tag wmi:source:files --target /tmp/restore
restic restore latest --tag wmi:volume:db --target /tmp/restore
restic dump latest --tag wmi:source:database /database.sql > database.sql
```

To restore a volume in place with restic directly, stop the containers that use it first and restore into its data directory.

A container capture restores with restic too: `restic dump <id> <manifest path>` prints its `container.json` (the `wmi:manifest:` tag names the path), which holds the original `docker inspect` and where each mount's data is in the snapshot; restore those paths into new volumes and recreate the container from it. A machine image's `machine.json` holds the `sfdisk --dump` of each disk and the file systems' UUIDs for rebuilding by hand from a live system.

## Notifications

### Health check pings

A policy can ping a **Healthchecks.io** check, hosted or self-hosted (**Health Check** in the policy's menu). Set the check's ping URL, such as `https://hc-ping.com/<uuid>` or `https://hc-ping.com/<ping key>/<slug>`; it is stored encrypted and never shown again. Each run sends:

| When | Ping | Body |
|---|---|---|
| The run starts (its repositories are free) | `/start` | Policy, server and trigger |
| The connection was lost and the run will be tried again | `/log` | What happened and the next attempt; the check's state does not change |
| The run succeeded | success (the URL itself) | Policy, server, outcome and duration |
| The run failed, was only partly saved, ran out of attempts, could not start, or was cancelled | `/fail` | The same, with why |

Every ping of a run carries the execution's ID as `rid`, so Healthchecks measures each run's duration even when runs overlap. A backup interrupted and recovered pings start, log, then success: it never reports success before the backup is saved, nor failure while it can still recover. **Send test ping** sends a `/log` ping, which the check records without changing its state. Pings are tried three times and never fail a backup; the policy shows the last ping and its error, which names only the host.

Failed and partly saved runs, damaged repositories and finished maintenance reach the [Alerters](ALERTS.md) that select the *Backup run* and *Repository maintenance* types, with the policy, execution, repository and error.

## Live acceptance

Live acceptance on real servers and storage backends is tracked as BACKUP-POLICY-LIVE.

## Verification

### Coverage of backup risks

Each risk has a test that runs real restic through a real agent (`internal/server` and `internal/agent`), unless noted:

| Risk | Test |
|---|---|
| Repositories are encrypted: no plaintext in repository files, a wrong password opens nothing | `TestBackupSafety`; `TestBackupKeyRotation` (old and revoked keys stop working) |
| One repository failing while others succeed (partial multi-destination results) | `TestBackupRun` (one of two repositories rejects the password: the run is partial, each repository's result kept) |
| Retention isolation: one policy's retention never forgets another policy's snapshots in a shared repository | `TestBackupSafety` |
| Locks: work on a repository runs one at a time, waits, and gives up at its deadline | `TestBackupRepositoryQueue` |
| Cancellation: a cancelled backup stops and frees its repository for the next run | `TestBackupSafety` |
| Disconnection recovery: a backup interrupted by a lost agent is tried again, and health checks never report success early | `TestBackupInterruptedRecovery` |
| Tampered or corrupt data: modified packs fail a full check, deleted packs fail a check with the repair steps | `TestBackupSafety`, `TestBackupRecoveryHandlers` |
| Authorized restores: only administrators restore, plan restores, browse, download, reveal or list keys, or run policies | `TestBackupSafety`; reviewed restores' digest checks in `TestBackupReviewedRestore` |
| Restores that actually work | `TestBackupRecoveryHandlers`, `TestBackupReviewedRestore`, restore tests in `TestBackupRestoreTests`, and the full-Core drill `TestDisasterRecoveryDrill` |

Real storage backends (S3, B2, SFTP, REST, rclone remotes, object lock) and agent platforms beyond the development machine are accepted separately: `BK-LIVE`, `BACKUP-POLICY-LIVE` and `AGENT-PLATFORM-LIVE`.


- `internal/agent` `TestBackupRun` uses real restic against two local repositories, one of which rejects the password. It covers:
  - paths with an exclusion
  - every volume from a Docker volume list, with one left out and one not visible
  - a command source, with hooks and redaction
  - a failing command that saves nothing, and a failing pre hook
  - flags that refuse backups and commands
  - reading the snapshots back with the restic CLI
- `internal/server` `TestBackupPolicies` runs the full server over TLS with a real enrolled agent and restic. It covers:
  - repositories with write-only secrets, validation and access
  - the source preview
  - a partial run, then a successful run reporting a new volume
  - the managed Procedure and Schedule, a scheduled run, disabling and clearing the schedule, and deletion
- `node tests/backup-policies.mjs` drives the Backups tabs, repository editor, policy editor, source check, history and **Back up now**.
- `internal/agent` `TestContainerBackupRestore` and `TestContainerExecConsistency` capture a container with real restic and a fake Docker engine (pause and unpause, commands inside the container, a failing one that saves nothing, the image streamed into its own snapshot), read the manifest back, and restore it alongside (with a port conflict refused first), in place of the original (kept under another name), and as a restore test without a network that removes what it made. `TestContainerResolve` classifies volumes, bind mounts, sockets and tmpfs.
- `internal/agent` `TestMachineLayout`, `TestMachineRestoreHelpers` and `TestMachineImageRoundTrip` record a disk layout (GPT, LVM, UEFI, GRUB) from faked disk tools, plan bare-metal restores onto fitting, too small and in-use disks, image a server's file systems with real restic (network mounts and `/tmp` left out), pass a machine test, and rebuild it in a recovery environment, checking every disk command in order and the restored files. Real disks, bootloaders and live systems are `MACHINE-LIVE`.
- `internal/server` `TestBackupContainerRecovery` and `TestBackupMachineRecovery` run Core with an enrolled agent and restic: container source validation, a paused capture, the recovery list, points for a time, the manifest, a reviewed plan run once with its digest, the typed name for replacing, a container restore test counted by coverage, a machine image, and bare-metal plans refused on the machine's own agent.
- `node tests/recovery.mjs` drives Recovery: the list, point in time, the container wizard alongside and in place, the bare-metal disk mapping and erase confirmation, recovery media and the container source editor, at desktop and phone widths.
