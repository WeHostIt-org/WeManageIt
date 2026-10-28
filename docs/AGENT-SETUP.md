# Multi-server management

The **Servers** screen manages Linux hosts that connect outbound to Core over HTTPS. Each enrolment creates an environment, so existing container operations, image pulls, container deployments, Compose and Git deployments use the selected server. There is no configured host-count limit. Names must be unique; tags can be edited and searched. All users see inventory; only administrators manage identities and onboarding keys.

## Install command

The quickest way to add a Linux server: **Add environment → Linux server (install script)**. Choose an optional server name (the host's name by default), tags, how to install the agent and what to allow, then **Generate install command** and run the command on the server:

```sh
curl -fsSL 'https://manage.example.org/agent/v1/install.sh' | sudo sh -s -- --core 'https://manage.example.org' --key '<key>' --method systemd --name 'web-01'
```

The dialog waits and shows when the server has connected. The command:

- carries a single-use onboarding key, valid for 1 hour, 24 hours or 7 days. It is listed under **Servers → Onboarding keys** as *Install command: \<name\>*, and revoking it there invalidates the command. The key ends up in the server's shell history, so keep the validity short.
- downloads the installer from Core (`GET /agent/v1/install.sh`, which holds no secrets), so the server must reach Core over HTTPS. Core uses its public URL from **Settings**, or the address the browser used when that is not set; plain HTTP is refused.
- when Core serves its own certificate (from its local authority, or another one public authorities do not trust), first fetches Core's authority from `GET /agent/v1/ca.pem` and accepts it only if its SHA-256 digest matches the one in the command. The script, the agent download and the agent's connection are then verified against it, and the agent keeps it (`/etc/wemanageit/core-ca.pem`, `-ca`). No certificate has to be copied by hand, and nothing skips verification.
- installs as a **system service** (`--method systemd`): it downloads the agent binary for the server's architecture (amd64, arm64 or armv7) from Core, which serves the binaries in its image (`AGENT_DIR`), installs `deploy/wemanageit-agent.service`, writes `/etc/wemanageit/agent.env` and the key, and adds a drop-in, `install.conf`, for the options chosen: `-host-root /`, `-backups` (with `ProtectHome=read-only`), `-machine-backups` (machine images; implies `-backups`), `-builds`, `-uptime` (**Run uptime checks**) and `-terminal` (with the sandbox lifted, as in `wemanageit-agent-terminal.conf`).
- or runs the agent once in a live system for a bare-metal restore (`--method recovery`; see [Backups](#backups)).
- or as a **Docker container** (`--method docker`): it writes `/opt/wemanageit-agent/compose.yaml` like `compose.agent.yaml`, with the agent image at Core's version (`WMI_AGENT_IMAGE` on Core overrides it), and starts it. Run `docker login` for a private registry first. Host terminals need the system service.
- waits up to two minutes for the agent to enrol, then deletes the key file. If it does not enrol, the command prints the agent's log.

Running it again on an enrolled server stops with an error; `--force` keeps a backup of the old identity and enrols the server again as a new server (revoke the old one in Servers). For other platforms, Kubernetes or more options, follow the manual steps below.

## Docker container

The release pipeline publishes an agent image (`<registry>/<project>/agent:<version>`, see [Releases](RELEASES.md)) with the docker CLI, Compose, Buildx and a shell, so stacks, builds and checkouts work from the container. Use the same version as Core. Steps 1 and 3 below still apply. Then copy `compose.agent.yaml` to the host, run `docker login registry.wehostit.org` with a token that has `read_registry`, set the Core address and server name (the image defaults to `registry.wehostit.org/wehostit_staff/wemanageit/agent:1`), put the onboarding key in `./secrets/enrollment.key`, and run `docker compose -f compose.agent.yaml up -d`.

Differences from the systemd service:

- The container controls the host's Docker through the mounted socket, which is root-equivalent, like the service.
- Set `-name`. The default is the container's hostname, which changes when the container is recreated.
- The identity lives in the `agent-identity` volume. Without it, a recreated container needs a new onboarding key.
- Checkout scripts and build pre-build commands run inside the agent container, not on the host. Bind paths in Compose files and host build contexts still refer to the host, because the host's Docker engine resolves them.
- Host management needs the host filesystem mounted read-only, such as `-v /:/host:ro` with `-host-root /host`.
- `-terminal` opens shells inside the agent container, not on the host. Use the systemd service for host shells.

## Linux installation

1. Make Core reachable over HTTPS: directly (Core serves HTTPS by default, see [TLS.md](TLS.md)) or through a reverse proxy. With a proxy, forward `/agent/v1/` unchanged, preserve Host and allow requests of at least 35 seconds. Do not put a browser-only login challenge on agent routes. No inbound port is needed on managed hosts. Both machines need accurate system clocks.
2. Install Docker Engine and its Compose plugin on the host. Build with Go 1.26+:

   ```sh
   CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o wemanageit-agent ./cmd/agent
   # Use GOARCH=arm64 for ARM64 Linux.
   ```

   The GitLab `agent-build` job also produces the agent binary for every supported platform and SHA256 checksums. To run the agent as a container instead, see [Docker container](#docker-container). Install the matching binary at `/usr/local/bin/wemanageit-agent`, mode 0755.
3. In **Servers → Create onboarding key**, choose default tags, expiry (1–365 days) and maximum enrolments (0 means unlimited). The secret appears once. Place it in `/etc/wemanageit/enrollment.key`, owned by the service user, mode 0600. Do not pass secrets on the command line.
4. Create `/etc/wemanageit/agent.env`, mode 0600:

   ```ini
   WMI_CORE=https://manage.example.org
   WMI_NAME=production-toronto-01
   ```

5. Install `deploy/wemanageit-agent.service` in `/etc/systemd/system/`, then run:

   ```sh
   sudo systemctl daemon-reload
   sudo systemctl enable --now wemanageit-agent
   sudo journalctl -u wemanageit-agent -f
   ```

6. Wait for the server to appear online, then open its containers. Remove the host's copy of the enrollment key after success; retain the reusable key securely if needed for other hosts.

When public authorities do not trust Core's certificate, give the agent `-ca-fingerprint` with the SHA-256 fingerprint of Core's authority from **Settings → HTTPS** (or `WMI_CA_FINGERPRINT` in `agent.env`): the agent downloads the authority from `/agent/v1/ca.pem`, accepts it only with that fingerprint and verifies Core against it. Or give a CA file with `-ca /etc/wemanageit/core-ca.pem` (`WMI_CA`). After enrolment, Core sends its authority with the agent's certificate and the agent keeps it in its identity file, so later starts need neither. TLS verification cannot be disabled. This authority establishes trust in Core's HTTPS certificate, separate from the agent identity CA.

The service runs as root to control Docker. Socket access grants host-level control regardless of Unix account name. Agent-host Compose jobs invoke the installed `docker compose` plugin. Existing single-file, image-based Compose restrictions apply; bind paths refer to that host.

## Platforms

`scripts/package-agents.sh` builds an archive per platform, `wemanageit-agent-<os>-<arch>.tar.gz`, with the agent, **restic** and **rclone** (pinned versions, checked against their publishers' checksums when packaged) and a README, plus the bare agent binary and `SHA256SUMS`. The agent uses the restic and rclone next to it, then those on `PATH`; `-restic` and `-rclone` choose others. The GitLab `agent-build` job builds the archives too but keeps only the bare binaries and `SHA256SUMS`, because the archives exceed the artifact size limit.

| Platform | Archive | Bundled tools | Backups of paths and commands | Docker (volumes, containers, stacks) | Host management, package updates |
|---|---|---|---|---|---|
| Linux amd64, arm64 | `linux-amd64`, `linux-arm64` | restic, rclone | Yes | Yes | Yes |
| Linux armv7 (Raspberry Pi 2/3, many NAS) | `linux-arm` | restic, rclone | Yes | Yes | Yes |
| Linux MIPS, MIPS little-endian (routers) | `linux-mips`, `linux-mipsle` | restic, rclone | Yes | Where Docker runs | Yes, with apt, apk, dnf or zypper |
| Linux MIPS64, MIPS64 little-endian | `linux-mips64`, `linux-mips64le` | restic only: rclone has no build, so rclone and SFTP repositories are unavailable | Yes | Where Docker runs | Yes |
| macOS Intel, Apple silicon | `darwin-amd64`, `darwin-arm64` | restic, rclone | Yes | Through Docker Desktop's `/var/run/docker.sock` | No |
| Windows x64 | `windows-amd64` | restic, rclone | Yes | No | No |
| Windows on ARM | `windows-arm64` | rclone; restic for x64, which Windows 11 runs under emulation (restic has no ARM64 build) | Yes | No | No |

The 32-bit MIPS builds use software floating point, so they run on cores without an FPU.

**Limits by platform:**

- **Windows:** the agent keeps its key and identity in `%ProgramData%\WeManageIt`. Docker is reached through a named pipe there, which the agent does not use, so only paths and commands are backed up. Paths are Windows paths (`C:\Data`); restic shows them as `/C/Data`. Files open for writing may be skipped and reported as incomplete; schedule backups when the applications are idle, or back up their own exports. Run it as a scheduled task at startup, as SYSTEM to read every file:

  ```powershell
  schtasks /Create /TN "WeManageIt agent" /SC ONSTART /RU SYSTEM /TR "\"C:\Program Files\WeManageIt\wemanageit-agent.exe\" -core https://core.example.org -backups"
  ```

- **macOS:** files live in `/Library/Application Support/WeManageIt`. Give the agent **Full Disk Access** (System Settings → Privacy & Security) to back up protected folders. Run it with launchd (a `LaunchDaemon` with `RunAtLoad` and `KeepAlive`).
- **Small devices (armv7, MIPS):** restic keeps the repository's index in memory: plan on at least 256 MB of free RAM for small repositories, more for many files. Put the restic cache (next to the identity file) on writable storage, not flash that wears.
- Terminals, image builds and checkouts need a shell and Docker as on Linux; host management, package updates and restarts are Linux only.

Hardware acceptance (`AGENT-PLATFORM-LIVE`) still needs a run of the archive on a Raspberry Pi (armv7), a MIPS router or NAS, a MIPS64 board, an Intel and an Apple silicon Mac, and a Windows on ARM device: enrolment, a backup with the bundled restic, a restore, and an rclone repository where bundled. Windows x64 is tested: the packaged archive's agent enrolled with Core and backed up with its bundled restic.

## Identity lifecycle

- Hosts generate distinct Ed25519 keys and send CSRs with the onboarding key. Core issues 30-day certificates. Onboarding secrets are stored only as SHA256 hashes; default tags, expiry and usage counts stay visible.
- The agent automatically rotates its key and certificate when fewer than seven days remain; old certificates overlap for 15 minutes. The identity file `/var/lib/wemanageit-agent/identity.json` is atomically persisted with mode 0600 and bound to the Core address. Persist it; do not clone it between hosts. Core's CA key is encrypted in PostgreSQL with the existing master key. Back up these identities, database and master key securely.
- Key revocation prevents new enrolments without disconnecting existing hosts. Server revocation rejects certificates and cancels active requests; workloads keep running. It is irreversible. To reconnect, stop the agent, back up and remove its active identity file, and enrol under a new unique name. Reassign saved stack/Git targets as needed, then forget the old environment after removing its references.
- If an initial enrolment response is lost, inspect Servers before retrying; a server record may already exist. Revoke/forget it before fresh enrolment. Duplicate names and failed transactions do not consume key uses.
- Hosts offline past certificate expiry need fresh enrolment. The signing CA lasts ten years; root CA replacement requires an operator migration and re-enrolment. Automatic rotation covers agent leaf keys/certificates, not the root.

## Protocol and limits

Requests carry certificate-verified signatures over method, path, timestamp, nonce and body hash inside verified HTTPS. When the agent reaches Core directly, the connection is also **mutual TLS**: agents offer the protocol name `wmi-agent/1`, Core then asks for their identity certificate in the handshake and verifies it against the agent authority, and refuses a signed request whose agent differs from the connection's. Browsers never offer that name, so they are never asked for a certificate. Through a TLS-terminating proxy, the signatures alone authenticate agents. **Servers** shows how each server last connected: mutual TLS, TLS (an agent older than mutual TLS, still accepted), HTTPS to a reverse proxy, or plain HTTP. Replay nonces persist across Core restarts. Agent routes need no browser session or CSRF header; every route except enrolment requires a valid signature. Do not log enrollment bodies or identity headers at the proxy.

Long polls last up to 20 seconds. Online means an authenticated request within 60 seconds, not necessarily a healthy Docker engine. Agents execute up to four requests concurrently; Core bounds outstanding work to 16 per host. Output streams in bounded chunks. Existing job timeouts apply, capped at two hours. Core cancels requests after heartbeat expiry; agents check leases every five seconds and cancel local clients if Core disappears. Engine mutations already accepted can still finish: inspect before retrying.

Use one Core replica. Pending jobs persist, but active agent requests are in memory and never replayed after disconnect or restart. Existing job recovery reports interrupted work. This is not HA or exactly-once execution. Revocation/deleting an agent environment invalidates access even for old job snapshots.

The adapter requires Docker API 1.41–1.47. `-socket /absolute/path.sock` targets another Docker-compatible local socket, such as Podman's `/run/podman/podman.sock`; see [PODMAN.md](PODMAN.md) for what differs. Compose also requires a Docker-compatible `docker compose` executable.

## Live acceptance

Before production, verify Linux amd64/arm64 installation, Docker create/redeploy/pull/logs, Compose and Git deployments on two real hosts, NAT/proxy reconnect, Core restart during work, timed renewal and any desired Podman configuration. Automated tests use a mock Docker engine. Host metrics, history and threshold alerts are described in [MONITORING.md](MONITORING.md); alert notification delivery is a separate future module.

## Host management

Host filesystem browsing, PCI devices and physical disks are off unless the agent is started with `-host-root`. To enable them, add a systemd override (`sudo systemctl edit wemanageit-agent`), clear ExecStart and append `-host-root /`:

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/wemanageit-agent -core ${WMI_CORE} -name ${WMI_NAME} -host-root /
```

An administrator must also enable host management for the environment in **Hosts**. Access is read-only and confined to the host root. The unit's `ProtectHome=true` hides home directories from the agent. Upgrade agents with Core first, because older agents reject host requests. See [HOSTS.md](HOSTS.md).

## Terminals

Container terminals work on every agent. Host shells (server terminals) are off unless the agent runs with `-terminal`. Install [deploy/wemanageit-agent-terminal.conf](../deploy/wemanageit-agent-terminal.conf) as `/etc/systemd/system/wemanageit-agent.service.d/terminal.conf` and restart the agent. The drop-in also lifts the unit sandbox, which shells would otherwise inherit, leaving a read-only filesystem, hidden home directories and no `sudo`. Terminal streams use a WebSocket the agent opens to Core, signed like its other requests, so no inbound port is needed. See [TERMINALS.md](TERMINALS.md).

## Checkouts

Repository checkouts are off unless the agent runs with `-checkouts`, because their scripts run commands on the server. Install [deploy/wemanageit-agent-checkouts.conf](../deploy/wemanageit-agent-checkouts.conf) as `/etc/systemd/system/wemanageit-agent.service.d/checkouts.conf` and restart the agent. Scripts inherit the unit's sandbox; add `ReadWritePaths=` for anything they change outside `/var/lib/wemanageit-agent`. See [CHECKOUTS.md](CHECKOUTS.md).

## Projects with repository files

Git Stacks, and Git repositories set to deploy with their repository's files, need a directory for each project's files, kept between deployments. Set `WMI_PROJECTS=/var/lib/wemanageit-agent/projects` for the agent: install [deploy/wemanageit-agent-projects.conf](../deploy/wemanageit-agent-projects.conf) as `/etc/systemd/system/wemanageit-agent.service.d/projects.conf` (it sets the variable and keeps the options the installer gave), or install with `--projects`, or set `wemanageit_agent_projects` with the Ansible role; then restart the agent. `-projects DIR` on the command line does the same. When the agent runs in a container, mount the directory at the same path on the host and in the container, so bind mounts in the Compose files point at real host paths. See [Git Stacks](STACKS.md#git-stacks) and [GIT.md](GIT.md#deploying-with-the-repositorys-files).

## Adopted Stacks and their directories

A Git Stack adopted from another tool keeps running in the directory its containers already ran from, such as `/etc/komodo/stacks/<stack>/<run directory>`, so its relative bind mounts keep their data ([Adopted Stacks](STACKS.md#adopted-stacks-and-their-working-directory)). The agent writes the commit's files there only below the directories in `WMI_STACK_DIRS`, and systemd's sandbox must let it write them: install [deploy/wemanageit-agent-stack-dirs.conf](../deploy/wemanageit-agent-stack-dirs.conf) as `/etc/systemd/system/wemanageit-agent.service.d/stack-dirs.conf`, change `/etc/komodo/stacks` in both lines to where your stacks live, then run `systemctl daemon-reload && systemctl restart wemanageit-agent`. New installs take `--stack-dirs /etc/komodo/stacks`. Such Stacks do not need `-projects`. For Core's own engine, set `WMI_STACK_DIRS` for Core.

## Image builds

Image builds are off unless the agent runs with `-builds`, because their pre-build commands run on the server. Add it to ExecStart in a drop-in (or set `wemanageit_agent_builds: true` with the Ansible role). Builds use the server's docker CLI with Buildx. See [BUILDS.md](BUILDS.md).

## Plugin relays

A plugin can reach a service only one of your servers can reach, such as an API on its private network, through that server's agent (see [PLUGINS.md](PLUGINS.md#reaching-services-through-an-agent)). Relays are off unless the agent runs with `-plugin-relay`. Add it to ExecStart in a drop-in, or set `wemanageit_agent_plugin_relay: true` with the Ansible role.

With relays on, the agent makes the HTTP and HTTPS requests Core sends from installed plugins, using the server's network and its trusted certificates. Core sends only requests to the hosts a plugin declares and an administrator routed through this server. Each request body is at most 2 MiB, each response at most 8 MiB, and redirects are not followed.

## Uptime checks

With `-uptime`, and once an administrator approves the server under **Status → Vantage points**, the agent becomes a **vantage point** for [Status](STATUS.md#vantage-points): it checks monitors from its own network, so an outage is confirmed before anyone is told, and it can check what only it can reach (system services, PM2 processes, Tailscale peers, services on its private network). Tick **Run uptime checks** in the install command (`--uptime`), add `-uptime` to ExecStart in a drop-in, or add it to the container's command. The published agents leave out the database, MongoDB, Kafka, MQTT, JSON query and GameDig checkers to stay small; Core runs those checks (see [How agents check](STATUS.md#how-agents-check)).

- Core sends the agent its check plan as an `uptime-plan` task: the monitors assigned to it, with the settings and secrets they need. The agent keeps the plan in its state directory next to its identity (`uptime-plan.sealed`, mode 0600), encrypted with a key derived from its identity key, and keeps checking from it across restarts and while Core is unreachable. After a certificate renewal it seals the plan again with the new key.
- Results go to `POST /agent/v1/uptime/results`, signed like every agent request, every 5 seconds or at once on a change of state; with nothing to send, the agent still posts every 30 seconds so Core knows it checks. Results Core does not receive are kept (24 hours, at most 50,000) and uploaded later, marked late.
- Core can ask for a check now (`uptime-probe`) when its own check of a monitor fails.
- An agent can be a **watcher** that tells people directly when Core is unreachable. Its plan then also holds the chosen Alerters' addresses and tokens, sealed like the rest; see [Watchers](STATUS.md#watchers).
- System service checks run `systemctl is-active` (or `sc query` on Windows), PM2 checks `pm2 jlist` and Tailscale checks `tailscale ping` as the agent's user. In a container these see only the container; run the agent as a service to check the host's services. Ping needs unprivileged ping sockets (`net.ipv4.ping_group_range`) or `CAP_NET_RAW`.

## Vulnerabilities

With `-host-root`, Core also reads the server's package databases (dpkg, apk and rpm, and the OS release files) for its vulnerability inventory; nothing else is read. Image scans need no agent option. See [VULNERABILITIES.md](VULNERABILITIES.md).

Remediation runs upgrade a server's packages only when the agent also runs with `-os-updates`, because it then runs apt-get, apk, dnf or zypper as root. With `-host-root /host` in a container, the package manager runs through `chroot /host`, so mount the host root read-write for it. With systemd, install [deploy/wemanageit-agent-os-updates.conf](../deploy/wemanageit-agent-os-updates.conf) as a drop-in; it lifts the unit's read-only system directories. Only packages named in the reviewed plan are upgraded, at the exact versions it checked. See [VULNERABILITIES.md](VULNERABILITIES.md#remediation-runs).

Checking a server's packages for fixes (**Check for fixes**) needs only `-host-root`: the agent asks the package manager which version it would install (`apt-cache policy`, `dnf repoquery`, `apk policy`, `zypper info`, `pacman -Si`, from its cached metadata) and compares it with the fixed version using the distribution's own rules (`dpkg --compare-versions`, `rpm.vercmp`, `apk version -t`, `vercmp`). Refreshing the metadata first (*Refresh package lists*) also needs `-os-updates`. After an install, the agent finds the services and containers still running replaced files from `/proc`; in a container that needs `pid: host` (without it the step says to restart them yourself). Restarting services (`systemctl try-restart`) and the server needs `-os-updates`. Units that need a reboot instead (systemd's own, D-Bus, user sessions) and the agent itself are never restarted; SSH and the container engine restart last.

## Backups

Backup policies are off unless the agent runs with `-backups`, and their hooks and command sources also need `-backup-commands`, because they run commands on the server. The agent image includes restic and rclone; other installs need restic 0.17 or later on PATH (or `-restic`), and rclone (or `-rclone`) for SFTP and rclone repositories. In a container, mount what policies back up at the same paths, including `/var/lib/docker/volumes` for volumes, or give the agent `-backup-mount host=agent[:ro]` mounts, which also cover Windows drives, and policies then name host paths. With systemd, install [deploy/wemanageit-agent-backups.conf](../deploy/wemanageit-agent-backups.conf) as a drop-in. See [BACKUP-POLICIES.md](BACKUP-POLICIES.md).

Container sources need only `-backups` and the Docker socket (and `-backup-commands` for commands run inside the container). Machine images need `-machine-backups` and the agent running as root on the host; the install command's `--machine-backups` adds the flag, read-only home directories, and write access to `/etc/lvm` and `/run/lock` for LVM snapshots. In a container, mount the host's `/` read-only and give `-host-root`.

**Recovery mode.** `-recovery` runs the agent in a live Linux system booted on a machine to rebuild, where it may erase and repartition the disks a reviewed bare-metal restore maps; a normal agent refuses that. The install command's `--method recovery` (**Backups → Recovery → Recovery media**) downloads the agent into `/tmp/wemanageit-recovery`, installs restic and the disk tools from the live system's packages when missing, and runs it in the foreground, enrolled as a server tagged `recovery` with a key valid 1–24 hours. Nothing is installed on the disks. For netbooting, Core serves `/agent/v1/recovery-hook.sh`, a live-config hook that reads `wmi.core`, `wmi.key` and `wmi.name` from the kernel command line. See [Containers and whole machines](BACKUP-POLICIES.md#containers-and-whole-machines).

## Asynchronous agents and Kubernetes

Add `-async -checkin 5m` (30s–24h) for servers on intermittent or outbound-only links: the agent checks in with a snapshot and stays connected only when Core has work. To manage a Kubernetes cluster, run the agent in the cluster with `-kubernetes` using `deploy/kubernetes-agent.yaml` and an image built from `Dockerfile.agent`. See [CONNECTIONS.md](CONNECTIONS.md).

## Private registries

Core resolves registry credentials (see [REGISTRIES.md](REGISTRIES.md)) and sends them with each pull or Compose run, so nothing is stored on the server. Upgrade agents with Core: older agents drop the credentials and pull anonymously.

## Advanced Compose stack settings

Upgrade agents with Core before using host paths, override files, `.env`, shared bindings, CLI options or service selections. These use the versioned `compose-v2` task; older agents reject it. Host paths refer to the managed Linux host, not Core. Legacy single-definition Git/Compose tasks retain the original operation. See [STACKS.md](STACKS.md).
