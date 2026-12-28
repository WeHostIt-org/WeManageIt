# Native installation

Core also runs without containers, as a system service on Linux, Windows or macOS. CI packs one archive per platform: `wemanageit-server-<os>-<arch>.tar.gz` for Linux and macOS, and `.zip` for Windows, for amd64 and arm64, with `SHA256SUMS`. Each archive holds:

- `wemanageit`, the server
- `wmi`, the [command-line client](CLI.md)
- `web/`, the web app (Core finds it next to the server)
- `core.env.example`, the example settings
- the platform's service file

To build the archives yourself, clone the [public GitHub repository](https://github.com/WeHostIt-org/WeManageIt), build the web app, then run `VERSION=… sh scripts/package-server.sh`.

## What Core needs on the machine

- **PostgreSQL 18**, local or remote, with a `wemanageit` database and a `wmi` role that owns it (Core creates its telemetry schema there). Install the contrib package too, so Core can create `pg_trgm` for Search and log search; without it, Search has no typo tolerance. Optionally install pgvector (`postgresql-18-pgvector` on Debian and Ubuntu) for indexed search in Flows' vector stores; without it they search exactly, up to 200,000 chunks a store. Core never changes a native PostgreSQL itself; it creates the `vector` extension when the server has it and its role may ([PostgreSQL](DEPLOYMENT.md#postgresql)). When PostgreSQL starts ordering text differently, after a move to another operating system or a C library upgrade that changes the collation version, Core rebuilds its text indexes on its next start, showing a progress page meanwhile ([Database updates before Core starts](UPGRADES.md#database-updates-before-core-starts)).
- **Valkey** (or Redis 7+), local or remote, for Core's cache of each Server's state ([CACHE.md](CACHE.md)). Core refuses to start without it. Install your distribution's `valkey` (or `redis-server`) package, bind it to `127.0.0.1`, set `requirepass`, turn persistence off (`save ""`, `appendonly no`), and set `maxmemory 256mb` with `maxmemory-policy noeviction` ([Sizing Valkey](CACHE.md#sizing-valkey)). On Windows and macOS, run it in WSL, a container or on another machine, with TLS when it is not local.
- **git**, for Git repositories, GitOps, builds and checkouts.
- **Deno 2**, for Actions, plugins and apps (`DENO_BIN` when it is not on the service's PATH).
- The **docker CLI with the Compose plugin**, only to manage this machine's Docker engine or to run Compose stacks from Core. Servers managed through agents need nothing here.
- Optional: **helm**, **kubectl**, **omnictl** and **trivy** for Kubernetes, Talos clusters from Sidero Omni and vulnerability scanning (`HELM_BIN`, `KUBECTL_BIN`, `OMNICTL_BIN`, `TRIVY_BINARY`), and **bubblewrap** for process sandboxes ([Script isolation](SCRIPT-ISOLATION.md)).

The container image ships all of these. A native installation uses what the machine has, and **Settings** says what is missing.

## Settings

Core reads its settings from environment variables. A native installation keeps them in one file, passed with `--env-file FILE` (or `WMI_ENV_FILE`):

- Blank lines and `#` comments are skipped.
- `KEY=VALUE` and `export KEY=VALUE` are both accepted, and values may be quoted.
- Variables the service manager sets win over the file.

Start from `core.env.example`. At the least, set:

- `DATABASE_URL`
- `VALKEY_ADDR` and `VALKEY_PASSWORD` (or `VALKEY_PASSWORD_FILE`), see [Configuration](CACHE.md#configuration)
- `DATA_DIR`, the vault's `master.key` and Core's caches. Back it up with the database.
- `LISTEN_ADDR` (default `127.0.0.1:8080`; the example uses `0.0.0.0:9387`)
- `TLS_HOSTNAMES` or `TLS_ACME_DOMAINS` (see [TLS](TLS.md))

Keep the file readable only by Core's account and administrators, because it holds the database and Valkey passwords. The variables are described in [TLS and environment](TLS.md#other-core-variables).

Run **one Core per database**. A second Core against the same database does not run executions: its dispatcher waits for the first one's lock. To run several Cores for availability, see [High availability](HIGH-AVAILABILITY.md) (`WMI_HA=on`). The first-run setup token is printed in Core's log.

## Linux

```sh
useradd --system --home-dir /var/lib/wemanageit --shell /usr/sbin/nologin wemanageit
install -d /opt/wemanageit && cp -r wemanageit wmi web /opt/wemanageit/
install -d -m 0750 -o root -g wemanageit /etc/wemanageit
install -m 0640 -o root -g wemanageit core.env.example /etc/wemanageit/core.env   # then edit it
cp wemanageit.service /etc/systemd/system/
systemctl daemon-reload && systemctl enable --now wemanageit
journalctl -u wemanageit | grep 'setup token'
```

`wemanageit.service` runs Core as the `wemanageit` user, with `--env-file /etc/wemanageit/core.env`. Its data lives in `/var/lib/wemanageit` (a systemd state directory, mode 0700). The unit is hardened:

- no capabilities and no new privileges
- a read-only system, with a private `/tmp` and private devices
- protected kernel settings and home directories
- `UMask=0077`

Two settings are commented out in the unit:

- `SupplementaryGroups=docker` lets Core manage this machine's Docker engine.
- `CAP_NET_BIND_SERVICE` lets Core listen on 443 or 80, for Let's Encrypt.

Upgrade by replacing the files in `/opt/wemanageit` and running `systemctl restart wemanageit`.

## Windows

In an elevated PowerShell, in the unpacked archive:

```powershell
.\install.ps1
notepad C:\ProgramData\WeManageIt\core.env   # set DATABASE_URL and TLS_HOSTNAMES
Start-Service WeManageIt
Select-String 'setup token' C:\ProgramData\WeManageIt\data\core.log
```

`install.ps1` copies the server, `wmi.exe` and the web app to `C:\Program Files\WeManageIt`. It writes `C:\ProgramData\WeManageIt\core.env` from the example, with `DATA_DIR` set to `C:\ProgramData\WeManageIt\data`. Then it installs the **WeManageIt** service:

- It runs as its own virtual account, `NT SERVICE\WeManageIt`, not LocalSystem.
- It starts automatically (delayed, after the network), and restarts after failures.
- `C:\ProgramData\WeManageIt` is readable only by that account, SYSTEM and Administrators.

Core talks to the Windows service manager directly. A stop or a shutdown lets Core finish its work and close its listeners, within 30 seconds. As a service, Core writes its log to `core.log` in the data directory. `.\install.ps1 -Uninstall` removes the service and keeps the files and data.

Docker on Windows is reached as a remote engine or through an agent. Core's own machine needs only PostgreSQL, git and Deno.

## macOS

```sh
sudo dscl . -create /Users/_wemanageit UserShell /usr/bin/false
sudo dscl . -create /Users/_wemanageit UniqueID 451 && sudo dscl . -create /Users/_wemanageit PrimaryGroupID 451
sudo dscl . -create /Groups/_wemanageit PrimaryGroupID 451
sudo mkdir -p /usr/local/wemanageit /usr/local/etc/wemanageit /usr/local/var/wemanageit /usr/local/var/log
sudo cp -R wemanageit wmi web /usr/local/wemanageit/
sudo cp core.env.example /usr/local/etc/wemanageit/core.env   # then edit it; DATA_DIR=/usr/local/var/wemanageit
sudo chown -R _wemanageit:_wemanageit /usr/local/var/wemanageit && sudo chmod 0700 /usr/local/var/wemanageit
sudo chown root:_wemanageit /usr/local/etc/wemanageit/core.env && sudo chmod 0640 /usr/local/etc/wemanageit/core.env
sudo cp org.wehostit.wemanageit.plist /Library/LaunchDaemons/
sudo launchctl bootstrap system /Library/LaunchDaemons/org.wehostit.wemanageit.plist
```

The launchd job runs Core as `_wemanageit` with the settings file. It starts at boot, restarts after a failure, and logs to `/usr/local/var/log/wemanageit.log`. Its PATH includes Homebrew's prefixes, where git and Deno usually live. Stop it with `sudo launchctl bootout system/org.wehostit.wemanageit`.

## Verification

- `internal/platform` `TestLoadEnvFile` covers the settings file: comments, `export`, quotes, variables already set winning, and bad lines named.
- `cmd/server` `TestServiceStop` (Windows) runs the service handler. It checks:
  - it reports Running
  - a stop becomes SIGTERM for Core
  - it reports StopPending, and returns only once Core has stopped
  - Core stopping on its own is reported as a failure, so recovery restarts it
- `TestNativeServiceFiles` checks that:
  - the example settings name only variables Core reads
  - the systemd unit and launchd job start Core with the settings file, as an unprivileged user
  - the Windows installer uses the virtual account, the restart actions and the restricted folder

`scripts/package-server.sh` runs in CI for every platform. A native Windows build was started with only `--env-file`: it served the web app from beside the binary (an earlier version of this check also saw it stop while another Core held the database; Cores now wait instead). Installing and running the services on real machines is the live check `NATIVE-LIVE`.
