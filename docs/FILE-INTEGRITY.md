# File Integrity

**Security & Access → File Integrity** tells you what changed on your Servers: system programs, configuration, SSH
keys, scheduled jobs, services and sudo rules, and, with the host sensors, users and groups, loaded kernel modules and
containers running with access to the host. The agent sends metadata and SHA-256 hashes, never the contents of a file,
and nothing here changes a Server. Changes feed [Detections](DETECTIONS.md), whose rules raise [alerts](ALERTS.md).

It is off on every Server until someone turns it on.

## How it works

On each Server where it is on, the agent scans the watched paths on a schedule (every 60 minutes by default). For each
file, directory and link it records the size, permissions, owner, modification and change times, a link's target and
the SHA-256 hash of the file. The first scan takes the **baseline** and reports nothing. Each later scan is compared
with the previous one, and what differs is recorded as a change:

| Change | Means |
| --- | --- |
| Added | A file, user, group, module or container that was not there before |
| Modified | The contents (hash), a link's target or a sensor's details changed. For a file without a hash, its size or times |
| Permissions or Owner | Only the permissions or the owner changed |
| Removed | It is gone. Reported only after a complete scan, so a scan cut short never reports files as removed |

Each change is filed under a category from its path, such as SSH keys, Scheduled jobs (cron), Services (systemd),
Sudo, Users and groups, Programs (`bin` and `sbin` directories), Boot, Kernel modules, Containers, Applications (`/opt`,
`/srv`) and Configuration (the rest of `/etc`).

### Package updates

Installing or updating packages changes many system files at once. When the package database (dpkg, rpm or apk)
changed since the previous scan, changes to files whose change time is within 30 minutes of it are marked **During a
package update**, and so are new users and groups. The Changes tab hides them by default (**Hide Changes From Package
Updates**), and the starter rules for programs, sudoers, cron and services leave them out. The package database is
only looked at for its size and time; it is not read.

## What is never read

- **File contents** never leave the Server. Only hashes do.
- **Secrets are never opened.** Private keys (`id_rsa`, `id_ed25519`, `*.key`, `*.pem` and similar), `/etc/shadow`,
  `/etc/gshadow`, `.env` files, password, token and credential files, everything in `/etc/ssl/private`,
  `/etc/letsencrypt`, `/etc/wireguard` and `/etc/openvpn`, and anything below a directory named `secrets`, `private` or
  `.gnupg` are compared by metadata only: their size, permissions, owner and times. Their hash shows **Not read: may hold
  secrets**. Files that hold a short password next to text anyone could guess (such as `sasl_passwd`, `.htpasswd`,
  `debian.cnf`, `wp-config.php`, Wi-Fi and NetworkManager connections, keytabs and keyrings) are treated the same way,
  because their hash alone could be guessed.
- **In an `.ssh` directory** only public files are hashed: `*.pub`, `authorized_keys`, `authorized_keys2`,
  `known_hosts`, `config` and `rc`. Every other file there may be a private key under any name and is compared by
  metadata only.
- **Directories a user can write** (such as `/home/alice/.ssh`): a file there that another user owns and that has more
  than one hard link is not hashed, so a user cannot link a file they cannot read into their own directory and learn
  its hash. Another file system mounted there is listed, not entered.
- **Kernel file systems** (`/proc`, `/sys` and the like) reached through a bind mount are never read, and FIFOs,
  sockets and devices are never opened.
- **Users and groups** are read from `/etc/passwd` and `/etc/group` for names, IDs, home directories, shells and
  members. Password fields are never used.

## What can be watched

Paths must be at or below one of these roots: `/etc`, `/usr`, `/bin`, `/sbin`, `/lib`, `/lib64`, `/boot`, `/opt`,
`/srv`, `/root/.ssh`, `/home/*/.ssh` and `/var/spool/cron`. A `*` stands for one directory name, as in
`/home/*/.ssh`. The agent checks every path again after resolving symbolic links: a path, or a link inside it, that
leads out of these roots is refused and listed on the Servers tab. While scanning, links are recorded, never followed:
every directory on the way to a file is opened without following a link, so a directory swapped for a link during a
scan is not read.

The defaults watch `/etc`, `/usr/local/bin`, `/usr/local/sbin`, `/root/.ssh`, `/home/*/.ssh`, `/opt`, `/srv` and
`/var/spool/cron`, and leave out `*.swp` and `/etc/ld.so.cache`. **Leave Out** takes patterns over a whole path
(starting with `/`) or over a file name, with `*` and `?`.

## Turning it on for a Server

1. The Server must be managed through its agent, with host management on.
2. Open **Servers**, choose the Server, then **Change**.
3. Turn on **Watch This Server's Files**, adjust the paths, exclusions, sensors and budgets, and choose **Review and
   Save**. The confirmation lists what changes.

Changing the paths or exclusions, or turning it off, forgets the baseline: the next scan takes a new one, so files that
are no longer watched are not reported as removed. **Scan Now** starts a scan at once.

### Budgets

Every scan is bounded on the Server:

| Budget | Default | Allowed |
| --- | --- | --- |
| Files per scan | 20,000 | 100 to 100,000 |
| Data hashed per scan | 512 MB | 1 to 4,096 MB |
| Largest file hashed | 64 MB | 1 to 256 MB (larger files are compared by size and times) |
| Processor share | 20 % | 5 to 50 % (the agent pauses between reads to stay within it) |
| Time | 5 minutes | Fixed |

A scan that reaches a budget stops early and shows **Partial scan** with the reason. At most 1,000 changes are recorded
per scan; the rest are counted.

### Host sensors

With **Watch Users, Groups, Kernel Modules and Containers** on (the default), each scan also reports:

- users and groups, with their IDs, home directory, shell and members;
- loaded kernel modules;
- running Docker containers with access to the host: privileged, sharing the host's process, network or IPC
  namespace, with dangerous capabilities such as `SYS_ADMIN`, or mounting the Docker socket or a sensitive host path.

## Detection rules

File integrity changes are the **File integrity** source of [Detections](DETECTIONS.md). Its fields are `path`,
`change`, `category`, `kind` (`file`, `directory`, `link`, `other`, `user`, `group`, `module` or `container`),
`duringUpdate` (`yes` or `no`), `mode`, `owner`, `hashBefore`, `hashAfter`, `detail`, `environment` and `server`.
Seven starter rules use it; like every starter rule they are drafts until you enable them.

Hits raise alerts only. No rule bans, blocks or isolates anything; to act, use [CrowdSec](CROWDSEC.md),
[Fail2ban](FAIL2BAN.md) or [Firewall](FIREWALL.md), with their own rights, confirmations and protected addresses.

## Settings

Administrators have a **Settings** tab:

- **Stop Every Scan** is the kill switch for the whole installation: no Server is scanned, on schedule or by hand,
  until it is cleared. Baselines and changes stay.
- **Servers Scanned at Once**: 1 to 8 (2 by default).

Changes are kept as long as the firewall's events (see the firewall settings), or for the period chosen under
Detections' [Retention](DETECTIONS.md#retention) tab, then deleted.

## Who can do what

- Anyone who can read a Server sees its changes, state and baseline. Lists and counts only include the Servers you can
  read.
- Turning monitoring on or off for a Server, changing what is watched and **Scan Now** need write access to the Server
  and the **File integrity collection** right (`fim.collect`), or an administrator. It is a right of its own, so being
  allowed to collect firewall data does not allow reading a Server's files.
- The settings are for administrators.

Every change of what is watched (`fim.collect`), every **Scan Now** (`fim.scan`) and every settings change
(`fim.settings`) is audited.

## Agents

File integrity needs an agent that knows the `fim-scan` task. An older agent shows **Agent needs an upgrade** on the
Servers tab; upgrade it from the Server's agent page. The task runs no command and no shell: it only lists directories,
reads file metadata and hashes files.

## Editions

File Integrity is part of the full app and of WeSecureIt.

## API

| Method | Path | What it does |
| --- | --- | --- |
| GET | `/api/fim` | The overview: each Server you can read, its state and changes in 24 hours |
| GET | `/api/fim/changes` | Changes, newest first; `server`, `change`, `category`, `updates=hide`, `before`, `limit` |
| GET, PUT | `/api/fim/settings` | The kill switch and concurrency (administrators) |
| GET, PUT | `/api/environments/{id}/fim` | What is watched on a Server |
| POST | `/api/environments/{id}/fim/scan` | Scan a Server now |
| GET | `/api/environments/{id}/fim/baseline` | A Server's baseline, by path; `prefix`, `after`, `limit` |

See the API reference for the fields.
