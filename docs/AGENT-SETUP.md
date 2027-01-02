# Multi-server management

The **Servers** screen manages Linux hosts that connect outbound to Core over HTTPS. Each enrolment creates an environment, so existing container operations, image pulls, container deployments, Compose and Git deployments use the selected server. There is no configured host-count limit. Names must be unique; tags can be edited and searched. All users see inventory; only administrators manage identities and onboarding keys.

## Install command

The quickest way to add a Linux server: **Infrastructure → Environments → Connect Environment**. It goes in steps, and **Back** keeps what you entered:

1. **What to Connect**: choose **Linux Server (Install Script)**. Each choice says how it communicates.
2. **Connection**: what the server needs, an optional server name (the host's name by default), tags, how to install the agent and how long the command works.
3. **Capabilities**: under **What Should This Server Allow?**, choose **Containers Only**, **Containers and Backups** or **Server Management**, or open **Advanced** to choose each option.
4. **Review**: the capabilities the server will have, when the command expires and whether the server waits for approval.

Each option under **Advanced** has a plain explanation and the same name as in [Change Agent Options](#change-agent-options-in-wemanageit); risky ones are tagged **Runs Commands**, **Root Access** or **Reads Every File**, and **Backups** and **Restrict Docker** are tagged **Suggested**. **Containers Only** ticks just **Restrict Docker**: untick it for a build server or for containers that mount the Docker socket, and the command gets `--no-docker-restricted`. Options that need the system service are greyed out for a Docker container. Then **Generate Install Command** on the review, which makes the key, and run the command on the server:

```sh
 export WMI_ONBOARDING_KEY='<key>'; curl -fsSL 'https://manage.example.org/agent/v1/install.sh' | sudo --preserve-env=WMI_ONBOARDING_KEY sh -s -- --core 'https://manage.example.org' --method systemd --name 'web-01'
```

The dialog waits and shows when the server has connected. The command:

- carries a single-use onboarding key, valid for 1 hour, 24 hours or 7 days, bound to the server name when you gave one. It is listed under **Servers → Onboarding Keys** as *Install Command: \<name\>* (*Install Command: Any Host* without a name), and revoking it there invalidates the command. The key is passed in the environment (`WMI_ONBOARDING_KEY`), never on a command line where `ps` shows it; the leading space keeps the line out of shell history where `HISTCONTROL` ignores it. `--key` still works.
- downloads the installer from Core (`GET /agent/v1/install.sh`, which holds no secrets), so the server must reach Core over HTTPS. Core uses its public URL from **Settings**, or the address the browser used when that is not set; plain HTTP is refused.
- when Core serves its own certificate (from its local authority, or another one public authorities do not trust), first fetches Core's authority from `GET /agent/v1/ca.pem` and accepts it only if its SHA-256 digest matches the one in the command. The script, the agent download and the agent's connection are then verified against it, and the agent keeps it (`/etc/wemanageit/core-ca.pem`, `-ca`). No certificate has to be copied by hand, and nothing skips verification.
- when the address in the command answers with a publicly trusted certificate (a proxy in front of Core, say) and no Agent Trust choice says otherwise, instead verifies the script and the download against the system's authorities and adds `--system-roots`, so the agent, which still keeps the authority Core sends at enrolment, trusts both. Without it the agent would refuse that certificate after enrolling. Core checks the address at most hourly; choosing **Trust Only Core's Authority** on [Agent Trust](TLS.md#agent-trust) keeps the pinned command, and **Core Now Uses a Publicly Trusted Certificate** or **Stop Trusting the Private Authority** always adds `--system-roots`.
- installs as a **system service** (`--method systemd`): it downloads the agent binary for the server's architecture (amd64, arm64 or armv7) from Core, which serves the binaries in its image (`AGENT_DIR`), installs `deploy/wemanageit-agent.service`, writes `/etc/wemanageit/agent.env` and the key, and adds a drop-in, `install.conf`, for the options chosen: `-host-root /` (`--host-management`), `-backups` (with `ProtectHome=read-only`), `-machine-backups` (machine images; implies `-backups`), `-builds`, `-projects /var/lib/wemanageit-agent/projects` (`--projects`, for Git Stacks), `-stack-dirs DIRS` (`--stack-dirs`, with `ReadWritePaths` for them; see [Adopted Stacks](#adopted-stacks-and-their-directories)), `-uptime` (**Run uptime checks**), `-os-updates` (**OS updates**, with `-host-root /` and `ProtectSystem=false`; `--os-updates`) and `-terminal` (with the sandbox lifted, as in `wemanageit-agent-terminal.conf`), `-backup-commands` (`--backup-commands`), `-compliance-tools` (`--compliance-tools`), `-plugin-relay` (`--plugin-relay`) and `-file-connector nfs` (`--file-connector nfs`, a [LAN connector](#lan-connectors-for-file-sharing)). `--system-roots` adds `-system-roots` (see [Agent Trust](TLS.md#agent-trust)). New installs also get `-docker-restricted` ([below](#what-the-agents-options-do-and-do-not-protect)); `--no-docker-restricted` leaves it off.
- checks the downloaded agent against the **signed release** before running it, for the system service, `--upgrade` and recovery ([below](#release-signature-check)).
- or runs the agent once in a live system for a bare-metal restore (`--method recovery`; see [Backups](#backups)).
- or as a **Docker container** (`--method docker`): it writes `/opt/wemanageit-agent/compose.yaml` like `compose.agent.yaml`, with the agent image at Core's version (`WMI_AGENT_IMAGE` on Core overrides it) and `-docker-restricted` unless `--no-docker-restricted` is given, and starts it. Run `docker login` for a private registry first. Host terminals need the system service.
- waits up to two minutes for the agent to enrol, then deletes the key file. If it does not enrol, the command prints the agent's log.

A server enrolled by an install command starts **waiting for approval** (see [Approval](#approval)): approve it in **Servers** before it gets tags and work.

Running it again on an enrolled server stops with an error. To change the agent's options there, use `--update-options` ([below](#changing-an-agents-options)); to upgrade it, `--upgrade` ([Upgrades](UPGRADES.md#native-agents)); neither needs a key or enrols the server again. `--force` keeps a backup of the old identity and enrols the server again as a new server (revoke the old one in Servers). For other platforms, Kubernetes or more options, follow the manual steps below.

### Release signature check

Each release signs a manifest that names the SHA-256 of every agent binary Core serves ([release integrity](security/04-release-integrity.md)). Core serves the manifest of the release it runs next to the binaries, at `GET /agent/v1/download/manifest.json` and `manifest.sig`. The installer:

1. checks the signature with `openssl` and the WeManageIt release key written into `install.sh` itself (the key in `internal/releasekey/release-signing.pub`, which agents also carry);
2. requires the downloaded agent's SHA-256 to be the one the manifest gives for the server's platform;
3. stops, installing nothing, when either check fails.

So a Core or a connection that serves another agent cannot also serve a signature that matches it. Core's `SHA256SUMS` is no longer what the installer trusts.

**What the server needs.** `openssl`, which most distributions install. Version 1.1.1 checks the WeManageIt release key (ECDSA P-256). A fork's Ed25519 key needs OpenSSL 3.0 or later. Live systems for `--method recovery` may need `openssl` installed first.

**Where Core finds its manifest.** It uses the newest release from the last release check when that is Core's own version, and keeps it. Otherwise it asks the release feed for its own release by tag. This works for GitLab (`…/releases/permalink/latest`) and GitHub (`…/releases/latest`) feeds, at most once every ten minutes after a failure. A Core with another feed, or one that cannot reach it, has no manifest until it has checked for releases while it ran the newest release.

**When the signature cannot be checked**, the installer stops and says why. This happens when:

- `openssl` is missing;
- Core is a development build, which has no signed release;
- Core has not found its release's manifest.

`--insecure-skip-signature` then checks the agent only against Core's `SHA256SUMS`, as installers did before, with a warning. That is no protection against a compromised Core. A signature that does not verify, or an agent that does not match a verified manifest, is always refused. Only `--insecure-skip-checksum` installs the agent anyway.

**Which key the installer trusts.**

- The script Core serves is the `install.sh` of Core's version in the repository, byte for byte, so you can compare the two.
- A Core whose administrator set `WMI_RELEASE_PUBLIC_KEY` (a fork that signs its own releases) serves the script with that key instead.
- `--release-key FILE` names the key on the command line.
- For a check that does not depend on Core at all, fetch `install.sh` from the [public GitHub repository](https://github.com/WeHostIt-org/WeManageIt) at Core's release tag, compare it, and run it with the same options. The script then holds the key, so a compromised Core can serve neither a matching script nor a matching agent.

## Docker container

The release pipeline publishes an agent image (`<registry>/<project>/agent:<version>`, see [Releases](RELEASES.md)) with the docker CLI, Compose, Buildx and a shell, so stacks, builds and checkouts work from the container. Use the same version as Core. Steps 1 and 3 below still apply. Then download [`compose.agent.yaml`](https://raw.githubusercontent.com/WeHostIt-org/WeManageIt/main/compose.agent.yaml) from the public GitHub repository to the host, set `WMI_REGISTRY=registry.wehostit.org/wehostit_staff/wemanageit` in a `.env` file beside it (a public registry, so no login is needed; add `WMI_IMAGE_PREFIX` when Core's `.env` has it), set the Core address and server name (the file uses the `agent:latest` image of that registry, which can be [upgraded in the app](UPGRADES.md#in-app-upgrades); edit its `image:` line to pin a version), put the onboarding key in `./secrets/enrollment.key`, and run `docker compose -f compose.agent.yaml up -d`.

Differences from the systemd service:

- The container controls the host's Docker through the mounted socket, which is root-equivalent, like the service.
- Set `-name`. The default is the container's hostname, which changes when the container is recreated.
- The identity lives in the `agent-identity` volume. Without it, a recreated container needs a new onboarding key.
- Checkout scripts and build pre-build commands run inside the agent container, not on the host. Bind paths in Compose files and host build contexts still refer to the host, because the host's Docker engine resolves them.
- Host management needs the host filesystem mounted read-only, such as `-v /:/host:ro` with `-host-root /host`.
- [Firewall](FIREWALL.md) reads also need the host's network namespace (`network_mode: host`, and `pid: host` so the
  agent can confirm it) and the `NET_ADMIN` capability, which listing the nftables and iptables rulesets requires
  (`cap_add: [NET_ADMIN]`). The native agent running as root has both.
- Firewall [traffic sampling](FIREWALL.md#traffic) needs the same, and byte counts need
  `net.netfilter.nf_conntrack_acct=1` on the host. Noting names from DNS answers also needs `cap_add: [NET_RAW]`.
- [Tenant](TENANTS.md) work needs `-host-root`, the host's network namespace (`network_mode: host`, and `pid: host` so the
  agent can confirm it) and `cap_add: [NET_ADMIN]`, because the agent fences tenant networks with the host's nftables. An
  agent in its own network namespace, or one that cannot tell, does not report the tenant policy and gets no tenant work:
  there its fence would load into the agent's own namespace and fence nothing. The native agent running as root has all
  three. Where the host has the conntrack tool, the agent also forgets a tenant subnet's tracked connections the first
  time it fences it.
- `-terminal` opens shells inside the agent container, not on the host. Use the systemd service for host shells.
- Host Scripts (`-host-scripts`) are refused in a container, where they would run inside the agent's container. Use the systemd service.

## Windows

**Connect Environment > Windows Server or PC** gives a PowerShell command and an installer (MSI) for Windows 10, 11 and Windows Server 2019 and newer. Both install the agent as a Windows service. See [Windows computers](WINDOWS.md).

## Linux installation

1. Make Core reachable over HTTPS: directly (Core serves HTTPS by default, see [TLS.md](TLS.md)) or through a reverse proxy. With a proxy, forward `/agent/v1/` unchanged, preserve Host and allow requests of at least 35 seconds. Do not put a browser-only login challenge on agent routes. No inbound port is needed on managed hosts. Both machines need accurate system clocks.
2. Install Docker Engine and its Compose plugin on the host. Build with Go 1.26+:

   ```sh
   CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o wemanageit-agent ./cmd/agent
   # Use GOARCH=arm64 for ARM64 Linux.
   ```

   The GitLab `agent-build` job also produces the agent binary for every supported platform and SHA256 checksums. To run the agent as a container instead, see [Docker container](#docker-container). Install the matching binary at `/usr/local/bin/wemanageit-agent`, mode 0755.
3. In **Servers → Create Onboarding Key**, choose default tags, expiry (1–365 days, 7 by default), maximum enrolments (1 by default; 0 means unlimited), optionally the one **Server name** it may enrol, and whether new servers get work and tags at once (**Give new Servers work and tags at once, without approval**; off by default, see [Approval](#approval)). The secret appears once. Place it in `/etc/wemanageit/enrollment.key`, owned by the service user, mode 0600. Do not pass secrets on the command line.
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

6. Wait for the server to appear online, approve it if it waits for approval, then open its containers. Remove the host's copy of the enrollment key after success; retain the reusable key securely if needed for other hosts.

When public authorities do not trust Core's certificate, give the agent `-ca-fingerprint` with the SHA-256 fingerprint of Core's authority from **Settings → Security → HTTPS Certificate** (or `WMI_CA_FINGERPRINT` in `agent.env`): the agent downloads the authority from `/agent/v1/ca.pem`, accepts it only with that fingerprint and verifies Core against it. Or give a CA file with `-ca /etc/wemanageit/core-ca.pem` (`WMI_CA`). After enrolment, Core sends its authority with the agent's certificate and the agent keeps it in its identity file, so later starts need neither. TLS verification cannot be disabled. This authority establishes trust in Core's HTTPS certificate, separate from the agent identity CA.

While an authority is pinned (`-ca`, `-ca-fingerprint` or the one sent at enrolment), the agent trusts only it for Core, not the system's authorities. `-system-roots` (`WMI_SYSTEM_ROOTS=true`) adds them back, for example while Core moves to a publicly trusted certificate; without it, the agent stops connecting when Core's certificate changes to one from another authority. A staged rotation of Core's own authority reaches agents within a day ([TLS](TLS.md#certificates)).

### Approval

A server enrolled with a key that does not approve at once (the default for new keys and every install command) is **waiting for approval**: its key's tags wait, and it receives only read requests (Docker or Kubernetes reads, usage, host details), so no fleet or tag-matched work, uptime plans or restores. An administrator selects **Approve** on it in **Servers**. Recovery servers always wait, and are approved by typing at least the first 8 characters of the identity fingerprint the agent prints. Keys created before approval existed keep approving at once.

### Signed tasks

Core signs every task it sends an agent with an Ed25519 task key, separate from the agent CA. The agent pins the key at enrolment and checks the signature, deadline and task ID before running anything. From the moment the key is stored, unsigned tasks are refused. A task ID runs once, even across restarts (`seen-tasks.json` next to the identity, kept 25 hours; a task whose deadline is further ahead is refused). A downloaded artifact is saved and checked against its signed digest before anything reads it. Core's hourly trust answer and renewal answers are signed with the same key, so only Core can change the authority or trust mode an agent pins. Agents enrolled with a Core from before task keys pin the key over a connection their pinned authority verifies, and until then accept unsigned tasks; `-require-signed-tasks` (`WMI_REQUIRE_SIGNED_TASKS=true`) refuses those too. See [security/12-agents-transport.md](security/12-agents-transport.md) and [security/18-agent-trust.md](security/18-agent-trust.md).

### What the agent's options do and do not protect

The agent's options switch features on and off. **They are not a boundary against Core.** Whoever controls Core (an administrator, a role allowed to create containers or stacks on the server, or an attacker who has taken over Core) controls every Docker server it manages:

- Through the Docker socket, Core can start a privileged container with `/` mounted and run commands in it. That is root on the host, with `-terminal`, `-host-root`, `-os-updates`, `-host-scripts` and `-builds` all off.
- With `-host-root /` and `-os-updates`, the service may write the whole file system (`ProtectSystem=false`). The agent refuses host file changes to the places a write would run code as root: its own state, configuration and binary, systemd and udev, init scripts, cron and at, the package managers' hooks, the loader's preload files, Docker's configuration and data, and the program directories (`/usr`, `/bin`, `/sbin`, `/lib*`, `/boot`), also through symbolic links ([security record 18](security/18-agent-trust.md#host-writes-with--os-updates)). Other files, such as sudoers, PAM, SSH keys and shell profiles, still give root to whoever may write them.
- `-tunnel` reaches any loopback port unless `-tunnel-ports` lists the allowed ones.

Two options narrow this:

- `-docker-restricted` (`WMI_DOCKER_RESTRICTED=true`) makes the agent itself refuse, whatever Core sends:
  - privileged containers, host paths, host namespaces, devices, added capabilities, security options and sysctls, for containers, Swarm services and Compose definitions, with the same checks as **Environments → Security restrictions**;
  - privileged commands in containers;
  - commands, terminals and file uploads in the agent's own container;
  - Docker plugins;
  - image builds, whose Dockerfiles the agent does not check.

  Git Stacks and Compose projects from repositories run: the agent checks the configuration Compose resolves from their files (every Compose file, `include` and `extends`, with the env files) before anything runs, and refuses a project whose Compose files, included files or env files are outside the project, come from a remote include, or cannot be read. A Compose service with a local build context is refused, as builds are. Named volumes, ports and ordinary containers still work.

  New installs turn it on (`--no-docker-restricted` turns it off). The agent's own default is off, and `--upgrade` and `--update-options` keep what an installed agent runs with, so existing servers keep working. Before turning it on for a server, see what it would refuse there in **Settings → Security → Docker Restriction**: it lists which Docker servers run without it (or with an agent too old to say), and **Check Server** or **Check Connected Servers** asks each connected server's Docker engine which containers, Swarm services and Stacks Core could no longer create or deploy, and why. Offline and sleeping servers are not checked; the card says so. The same is in `GET /api/agents/docker-restriction` and `GET /api/agents/{id}/docker-restriction`. Turn it on with `--update-options --docker-restricted` and the server's other options.
- `-tunnel-ports 22,9000` (`WMI_TUNNEL_PORTS`) limits tunnels to sshd and, for example, a step-ca add-on.

Even with both set, an agent running as root with Docker is only as trustworthy as Core. Treat Core, and the people who administer it, as root on every server it manages.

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
| Windows x64 | `windows-amd64` | restic, rclone | Yes | [Where Docker runs](WINDOWS.md#docker) | [Yes](WINDOWS.md) |
| Windows on ARM | `windows-arm64` | rclone; restic for x64, which Windows 11 runs under emulation (restic has no ARM64 build) | Yes | [Where Docker runs](WINDOWS.md#docker) | [Yes](WINDOWS.md) |

The 32-bit MIPS builds use software floating point, so they run on cores without an FPU.

**Limits by platform:**

- **Windows:** use **Connect Environment > Windows Server or PC**, which installs the agent as a service: see [Windows computers](WINDOWS.md). An agent that was set up by hand, such as with a scheduled task, keeps working with its files in `%ProgramData%\WeManageIt`; it is not upgraded from WeManageIt.
- **macOS:** files live in `/Library/Application Support/WeManageIt`. Give the agent **Full Disk Access** (System Settings → Privacy & Security) to back up protected folders. Run it with launchd (a `LaunchDaemon` with `RunAtLoad` and `KeepAlive`).
- **Small devices (armv7, MIPS):** restic keeps the repository's index in memory: plan on at least 256 MB of free RAM for small repositories, more for many files. Put the restic cache (next to the identity file) on writable storage, not flash that wears.
- Terminals, image builds and checkouts need a shell and Docker as on Linux; on macOS, host management, package updates and restarts are not available.

Hardware acceptance (`AGENT-PLATFORM-LIVE`) still needs a run of the archive on a Raspberry Pi (armv7), a MIPS router or NAS, a MIPS64 board, an Intel and an Apple silicon Mac, and a Windows on ARM device: enrolment, a backup with the bundled restic, a restore, and an rclone repository where bundled. Windows x64 is tested: the packaged archive's agent enrolled with Core and backed up with its bundled restic.

## Identity lifecycle

- Hosts generate distinct Ed25519 keys and send CSRs with the onboarding key. Core issues 30-day certificates, from its built-in authority or, with the [step-ca add-on](ADDONS.md#step-ca) used for agent certificates, from step-ca (14 to 30 days). Onboarding secrets are stored only as SHA256 hashes; default tags, expiry and usage counts stay visible.
- The agent automatically rotates its key and certificate in the last third of its life or its last seven days, whichever comes first (agents older than v1.22.0: the last seven days only), and at its next hourly check when Core asks it to renew, such as when Servers move to step-ca; old certificates overlap for 15 minutes. The identity file `/var/lib/wemanageit-agent/identity.json` is atomically persisted with mode 0600 and bound to the Core address. Persist it; do not clone it between hosts. Core's CA key is encrypted in PostgreSQL with the existing master key. Back up these identities, database and master key securely.
- Key revocation prevents new enrolments without disconnecting existing hosts. Server revocation rejects certificates and cancels active requests; workloads keep running. It is irreversible. To reconnect, stop the agent, back up and remove its active identity file, and enrol under a new unique name. Reassign saved stack/Git targets as needed, then forget the old environment after removing its references.
- If an initial enrolment response is lost, inspect Servers before retrying; a server record may already exist. Revoke/forget it before fresh enrolment. Duplicate names and failed transactions do not consume key uses.
- Hosts offline past certificate expiry need fresh enrolment, unless **Renewal Grace** (**Settings → Security → Agent Certificates**, off by default) lets them renew with the expired certificate for that many days. The signing CA lasts five years (authorities created by older versions keep their ten); root CA replacement requires an operator migration and re-enrolment. Automatic rotation covers agent leaf keys/certificates, not the root.

### Uninstall

```bash
curl -fsSL https://core.example.org/agent/v1/install.sh | sudo sh -s -- --uninstall
```

This stops the service, removes the [config files with secrets](#config-files-with-secrets) Core delivered into the server's
memory, and then the service and the binary. Add `--method docker` for a container. `/etc/wemanageit` and
`/var/lib/wemanageit-agent` stay, with the agent's identity and the files of your projects: delete them yourself when you do
not need them. Revoke the server in Core too.

If you remove the agent by hand, stop it and then empty `/run/wemanageit-files`, or restart the server.

## Protocol and limits

Requests carry certificate-verified signatures over method, path, timestamp, nonce and body hash inside verified HTTPS. When the agent reaches Core directly, the connection is also **mutual TLS**: agents offer the protocol name `wmi-agent/1`, Core then asks for their identity certificate in the handshake and verifies it against the agent authority, and refuses a signed request whose agent differs from the connection's. Browsers never offer that name, so they are never asked for a certificate. Through a TLS-terminating proxy, the signatures alone authenticate agents. **Servers** shows how each server last connected, under **Reaches Core over** on its card: mutual TLS, TLS (an agent older than mutual TLS, still accepted), HTTPS to a reverse proxy, or plain HTTP. **Edit Server → Require mutual TLS once the Server has used it** then refuses that server's requests without its client certificate, against a proxy that strips it or a stolen key used through a TLS-terminating path. Replay nonces persist across Core restarts. Agent routes need no browser session or CSRF header; every route except enrolment requires a valid signature. Do not log enrollment bodies or identity headers at the proxy.

Long polls last up to 20 seconds. Online means an authenticated request within 60 seconds, not necessarily a healthy Docker engine. Agents execute up to four requests concurrently; Core bounds outstanding work to 16 per host. Output streams in bounded chunks. Existing job timeouts apply, capped at two hours (24 hours for backups, OS updates and Host Scripts). Core cancels requests after heartbeat expiry; agents check leases every five seconds and cancel local clients if Core disappears. Engine mutations already accepted can still finish: inspect before retrying.

Agents connect to the one active Core; with [high availability](HIGH-AVAILABILITY.md), standbys forward their requests to it. Pending jobs persist, but active agent requests are in memory and are not replayed after a Core restart or takeover. While Core runs, an operation is offered to an agent again only when it certainly did not run (see [Connections](CONNECTIONS.md)). Existing job recovery reports interrupted work, and an operation that failed with its outcome unknown may have run partly or fully. This is not exactly-once execution. Revocation/deleting an agent environment invalidates access even for old job snapshots.

### Tenants

Agents report the tenant policy they enforce (`X-WMI-Agent-Tenancy`), and Core sends work for a tenant only to agents that report the current one ([TENANCY.md](TENANCY.md#the-workload-policy)). The agent checks every tenant task again before it runs, and treats a container that carries a tenant label, or has a tenant's name, as the tenant's: its WeManageIt labels are never trusted, so it is never served as a website preview. Nothing changes for an installation without tenants.

The adapter requires Docker API 1.41–1.47. `-socket /absolute/path.sock` targets another Docker-compatible local socket, such as Podman's `/run/podman/podman.sock`; see [PODMAN.md](PODMAN.md) for what differs. Compose also requires a Docker-compatible `docker compose` executable.

## Live acceptance

Before production, verify Linux amd64/arm64 installation, Docker create/redeploy/pull/logs, Compose and Git deployments on two real hosts, NAT/proxy reconnect, Core restart during work, timed renewal and any desired Podman configuration. Automated tests use a mock Docker engine. Host metrics, history and threshold alerts are described in [MONITORING.md](MONITORING.md); notifications go through Alerters ([ALERTS.md](ALERTS.md)).

## Metrics and logs for Observe

Every agent can send host and container metrics (node_exporter and cAdvisor names), journal and container logs, files you allow, and local Prometheus scrapes to the [Observe](OBSERVABILITY.md) area. The agent collects only what a signed configuration from Core asks for. By default that is metrics, and warnings and errors from logs (**Observe → Telemetry Storage** sets the default); administrators change it per server under **Observe → Ingestion → Agents**. Secrets in log lines are masked before they leave the server, and data waits in bounded memory while Core is unreachable (asynchronous agents send it with their check-in). Read positions are kept next to the identity (`observe-positions.json`). Agents from before Observe collect nothing. Container metrics include each container's limits, restarts, stops for want of memory and time held back by its CPU limit, which [rightsizing](RIGHT-SIZING.md) reads.

## Changing an agent's options

WeManageIt cannot switch an agent's options on: they are set on the server, by someone who can run commands there as root. This is on purpose, so a compromised WeManageIt or administrator account cannot give itself root on your servers.

### Change Agent Options in WeManageIt

When something is refused because an option is off on the server (such as *Machine images are not enabled on this server. Restart the agent with -machine-backups*), WeManageIt says so plainly, for example *Machine Images are not enabled on web-01. This is switched on from the server, not from WeManageIt.*, with a **Change Agent Options** button. The same button is on each Server's card in **Servers** and in the **Host Management** panel of **Hosts**. It opens **Change Agent Options · \<server\>**:

- every option with a checkbox, a one-line explanation and tags: **On Now** for what the agent runs with now, **Will Turn On** or **Will Turn Off** for your changes, and **Runs Commands**, **Root Access** or **Reads Every File** for risky ones (**Root Access** on **Restrict Docker** when it is unticked). The option the refusal asked for is already ticked, and ticking an option ticks what it needs (Machine Images and Backup Commands tick Backups; OS Updates and Compliance Tools tick Host Management).
- the command to run on the server as root, with **Copy Command**. For an agent installed with the install command (systemd) it is `install.sh --update-options` naming every ticked option, and `--no-backup-commands`, `--no-compliance-tools`, `--no-plugin-relay`, `--no-projects` or `--no-docker-restricted` for those you untick that the agent runs with now ([below](#changing-an-agents-options)). It carries no key: changing an enrolled agent's options needs none. When Core uses its own certificate authority, the command first fetches it and checks its digest, as the install command does. Stack directories, checkouts, `-ca` and other flags the dialog does not list are kept.
- for an agent in a **Docker container**, `--update-options` does not apply: the dialog lists the flags to put under `command:` in `/opt/wemanageit-agent/compose.yaml` (keep the `-core`, `-name` and `-ca` lines), with the volumes Host Management (`/:/host:ro`) and Backups need, then `docker compose -f /opt/wemanageit-agent/compose.yaml up -d`. Options that need the system service (Host Terminal, OS Updates, Host Scripts, Machine Images, Compliance Tools, SSH Logins, LAN File Sharing, Git Stack Files) are greyed out. For Kubernetes it lists the flags for the Deployment's `args`; when WeManageIt cannot tell how the agent was installed, it shows the systemd command and the plain flags.
- a status line, *Waiting for \<server\> to reconnect with the new options*, which turns into *\<server\> reconnected with the new options* once the agent comes back reporting them.

Agents report the options they run with at every request (by flag name, never paths or other values); Core shows them and cannot change them. Agents from before this report nothing: their options show as **Unknown**, and the dialog says to tick everything the server should keep, since `--update-options` turns off what it is not given. Writing the command needs an administrator, changes nothing on the server, and is recorded in Activity (`agent.options.command`, with the options asked for).

### Changing options on the server

The agent's options are flags on its `ExecStart`. Systemd uses only the **last** `ExecStart` among the unit and its drop-ins (read in name order), so a second drop-in that sets `ExecStart`, such as the examples in `deploy/` or a `systemctl edit` override, silently replaces the installer's and drops every option in `install.conf`. Keep all options in one place:

- **Installed with the install command** (systemd): change them with the installer, which needs no key and does not enrol the server again:

  ```bash
  curl -fsSL https://core.example.org/agent/v1/install.sh | sudo sh -s -- --update-options --host-management --backups --os-updates
  ```

  `--update-options` sets the options to exactly the ones given (`--host-management`, `--backups`, `--machine-backups`, `--builds`, `--terminal`, `--os-updates`, `--host-scripts`, `--uptime`, `--network-probes`, `--system-roots`, `--ssh-certificates`, `--file-connector`), so name every option the server should keep; `--host-script-users` replaces the users Host Scripts may run as, which are kept when not given, also while Host Scripts are off; `--projects` and `--stack-dirs` replace the agent's `-projects` and `-stack-dirs`, which are kept when not given (`--no-projects` turns projects off); `--backup-commands`, `--compliance-tools` and `--plugin-relay` turn those on, their `--no-` forms turn them off, and each is kept when neither is given; and `--docker-restricted` or `--no-docker-restricted` turns `-docker-restricted` on or off, which is kept when neither is given. It rewrites `install.conf` with one `ExecStart` and the sandbox changes each option needs, keeps any other flags (`-ca`, `-checkouts`, `-require-signed-tasks`…), prints the options before and after, and restarts the agent. On servers set up with older instructions, it moves the `ExecStart` of other drop-ins (`terminal.conf`, `os-updates.conf`, `override.conf`…) into `install.conf`: their `ExecStart` lines are commented out, a copy of each file is kept as `*.bak`, and their other settings still apply. An `ExecStart` that does not run `/usr/local/bin/wemanageit-agent -core ${WMI_CORE} -name ${WMI_NAME}` is left alone, and the installer says so.
- **By hand**: add the flag to the one `ExecStart` the agent uses, in `install.conf` when it exists or else in one drop-in of your own, with every other flag the agent needs. The `deploy/wemanageit-agent-*.conf` examples each replace `ExecStart`: use them only for the sandbox lines they add, and merge their flags into your one `ExecStart`.

Run `systemctl cat wemanageit-agent` to see the unit, its drop-ins and the `ExecStart` that applies.

## Host management

Host filesystem browsing, PCI devices and physical disks are off unless the agent is started with `-host-root`. To enable them, use **Change Agent Options** on the Server (or the button on the refusal) with **Host Management** ticked, or run the installer with `--update-options --host-management` and the server's other options (see [Changing an agent's options](#changing-an-agents-options)). By hand, append `-host-root /` to the agent's one `ExecStart`, for a manual install in a single override (`sudo systemctl edit wemanageit-agent`) that holds every flag:

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/wemanageit-agent -core ${WMI_CORE} -name ${WMI_NAME} -host-root /
```

An administrator must also enable host management for the environment in **Hosts**. Access is confined to the host root and read-only unless **Allow File Changes** is turned on; changes are then limited by the unit's sandbox (`ProtectSystem=strict`, so only `ReadWritePaths` are writable), and never reach the agent's own files, systemd, cron and the other places a write would run code as root ([above](#what-the-agents-options-do-and-do-not-protect)). See [FILES.md](FILES.md#where-an-agent-can-write). File transfers use a file channel over the WebSocket the agent already opens to Core for terminals, so they need no `-terminal` and no inbound port; a server can have at most 8 open at once. Agents from before the file channel keep the older host tasks, with their 8 MiB download and 64 MiB upload limits. [File shares](FILE-SHARING.md) use the same channel, opened on the share's folder: the agent checks that the folder has no symbolic link along its path and serves nothing outside it. The unit's `ProtectHome=true` hides home directories from the agent. Upgrade agents with Core first, because older agents reject host requests. See [HOSTS.md](HOSTS.md).

## Terminals

Container terminals work on every agent. Host shells (server terminals) are off unless the agent runs with `-terminal`. Run the installer with `--update-options --terminal` and the server's other options, or, by hand, add `-terminal` to the agent's one `ExecStart` with the sandbox lines of [deploy/wemanageit-agent-terminal.conf](../deploy/wemanageit-agent-terminal.conf) (that example replaces `ExecStart`; see [Changing an agent's options](#changing-an-agents-options)). Either way the sandbox is lifted, which shells would otherwise inherit, leaving a read-only filesystem, hidden home directories and no `sudo`. Terminal streams use a WebSocket the agent opens to Core, signed like its other requests, so no inbound port is needed. See [TERMINALS.md](TERMINALS.md).

SSH Logins (Terminals through step-ca's short-lived SSH certificates) and reaching step-ca through the agent need `-tunnel` (or `WMI_TUNNEL=true`): it lets Core open TCP tunnels to the server's loopback ports and keep its SSH certificates in `/etc/ssh/wemanageit`. The installer's `--ssh-certificates` (systemd only) sets it and makes sshd trust those certificates. See [step-ca](ADDONS.md#step-ca). [Databases](DATABASES.md) reached through the agent use the same tunnel: list their ports in `-tunnel-ports` when it is set.

## Jump connections

[Remote Access](REMOTE-ACCESS.md#reaching-a-host-through-a-server) connections to a host behind a server go through that server's agent. They need -jump (`WMI_JUMP=true`), which is off by default:

- `-jump-ports 22,2222` (`WMI_JUMP_PORTS`) lists the ports a jump may reach. The default is 22 only.
- `-jump-networks 10.20.0.0/16` (`WMI_JUMP_NETWORKS`) limits jumps to these networks. Without it, only private addresses are allowed (10/8, 172.16/12, 192.168/16, 100.64/10 and fc00::/7); a public address needs a network here that names it.
- -jump also lets the agent send [Wake-on-LAN](REMOTE-ACCESS.md#wake-on-lan) packets for a connection's host, to the broadcast addresses of its own private IPv4 networks only.

Turn them on in **Change Agent Options** (**Jump Connections**, with **Jump Ports** and **Jump Networks**), which writes the command to run on the server, or with the installer: `install.sh --update-options --jump --jump-ports 22,2222 --jump-networks 10.20.0.0/16` (and the server's other options). In a container, add `-jump`, `-jump-ports=...` and `-jump-networks=...` to `compose.yaml`. The agent does not report its jump ports and networks, so enter them again whenever you change its options.

A jump never reaches the server itself (loopback, every address of its network interfaces, read when the jump opens, and the gateways of its Docker networks), link-local or cloud metadata addresses (including Azure's 168.63.129.16), multicast, or the IPv4-compatible (`::/96`) and IPv4-translated (`::ffff:0:0:0/96`) IPv6 forms, and every address a host name resolves to is checked before the agent connects. The SSH login runs in Core with an SSH Credential, so the agent never sees the password or key. Older agents answer that they predate jumps.

## Proxmox provisioning

A Proxmox provisioning profile can include the **WeManageIt agent** step: the guest's bootstrap script then installs the agent with a one-time enrolment, so a new guest appears as a Server on its own. The bootstrap command also works on a server outside Proxmox. Provisioning runs cloud-init snippets and `pct exec` through the agent on each Proxmox node, which needs Host Scripts. See [Proxmox provisioning](PROXMOX-PROVISIONING.md).

## Host Scripts

Host Scripts run a script (`sh`, `bash`, `python3`, `perl` or `pwsh`) on the Server itself. They are off unless the agent runs with `-host-scripts`, which WeManageIt cannot turn on: tick **Host Scripts** in **Change Agent Options** (or in **What Should This Server Allow?** when connecting a Server) and run the command it gives, or run the installer with `--update-options --host-scripts` and the server's other options. Scripts run as `root` unless the server says otherwise: `--host-script-users root,deploy` (the agent's `-host-script-users`) lists the users they may run as, and a script for any other user is refused. WeManageIt cannot add users to that list.

Before anything runs, the agent checks the signed task: the option is on, the user is allowed, the script matches the SHA-256 it was sent with, and the interpreter is installed (otherwise it says *This server has no python3 to run the script with*). It writes the script to a private file under `/var/lib/wemanageit-agent/host-scripts`, owned by the user it runs as and removed afterwards, and runs it with `systemd-run` as a transient unit (`wemanageit-host-script-…`) with its own cgroup, outside the agent's sandbox, so it needs no sandbox lines in `install.conf`. The script starts in the user's home directory, with the variables it was sent. They go to a file only root can read, which systemd loads into the script's environment (`EnvironmentFile=`) and the agent removes afterwards: they are never on a command line, in `systemd-run`'s own environment or in the unit's properties (`systemctl show`). Variables that make the loader, a shell, Python or Perl run code before the script (`LD_*`, `GCONV_PATH`, `BASH_ENV`, `ENV`, `IFS`, `PYTHON*`, `PERL5*` and similar) are refused. Host Scripts need tasks signed by Core: an agent with no task key pinned refuses them. At most two run at once on a server, beside its other work; a third is refused.

Each script has a timeout (10 minutes by default, at most 24 hours): when it passes, systemd stops the unit and everything the script started, and the run is reported as timed out. If the agent loses its task from Core (Core restarts, or the connection drops for long enough), the agent stops the unit as well; nothing is run again later. When the agent starts, it stops Host Script units and removes script files a previous run left (after a crash or a restart of the server). Output (stdout and stderr together) streams back while the script runs; at most the last 1 MiB is kept by default, up to 16 MiB. The run reports the exit code.

Without systemd (an agent run by hand, or another init system), the script runs as a process group of the agent, as the user, and is killed the same way on timeout. Host Scripts are refused in a Docker container or Kubernetes, where they would run inside the agent's container. A user other than `root` must be able to reach `/var/lib/wemanageit-agent` (systemd creates it with mode 0755). See [security/22-host-scripts.md](security/22-host-scripts.md) for what this option trusts.

## Workstations and remote assistance

A computer somebody works on gets the **Workstation** profile: **Devices > Add Device** makes its command ([Devices](DEVICES.md)). On the device these options decide, and Core cannot change them:

- `-profile workstation` (`--profile workstation`): the agent checks in now and then, and refuses every kind of work that is not fit for a workstation. Its files are never open to Core. It needs the systemd service and implies `-host-root /`. `-async=false` keeps it connected instead.
- `-share LIST` (`--share LIST`): what it also shows, of `packages`, `services`, `sessions`, `network`, `compliance` and `containers`, or `none`. The default is `packages,services`.
- `-remote-assistance` (`--remote-assistance`): Core may ask the person at the computer to share their screen. They are asked every time and see it while it lasts. It needs systemd, tasks signed by Core, `x11vnc`, `zenity` or `kdialog`, and an X11 session. A server's agent can have it too.

The agent also reads them from its environment: `WMI_PROFILE`, `WMI_SHARE` and `WMI_REMOTE_ASSISTANCE=true`. `--update-options` keeps the profile and the shares unless they are given; `--profile server` turns a workstation back into a server.

## LAN connectors for File Sharing

`-file-connector nfs` (`WMI_FILE_CONNECTOR=nfs`; the installer's `--file-connector nfs`, systemd only) lets this
server present File Sharing shares to its own network over NFS v3 (a **LAN connector**, see
[FILE-SHARING.md](FILE-SHARING.md#nfs-on-your-network-lan-connectors)). It is the only agent option that listens on a
port, so Core cannot turn it on: an administrator picks the addresses and client networks in Core, and the agent
refuses anything but private addresses (10/8, 172.16/12, 192.168/16, fc00::/7; never public, loopback, link-local or
`0.0.0.0`) and closes connections from outside the allowed networks before reading them. It listens only while Core
holds its connection open, and is read-only. Open the port (2049 by default) in the server's firewall for the client
networks only. `-file-connector smb` is refused: SMB is not available.

## Checkouts

Repository checkouts are off unless the agent runs with `-checkouts`, because their scripts run commands on the server. Add `-checkouts /var/lib/wemanageit-agent/checkouts` to the agent's one `ExecStart` (in `install.conf` for the install command's service; `--update-options` keeps it), as [deploy/wemanageit-agent-checkouts.conf](../deploy/wemanageit-agent-checkouts.conf) shows, and restart the agent. Scripts inherit the unit's sandbox; add `ReadWritePaths=` for anything they change outside `/var/lib/wemanageit-agent`. See [CHECKOUTS.md](CHECKOUTS.md).

## Projects with repository files

Git Stacks, and Git repositories set to deploy with their repository's files, need a directory for each project's files, kept between deployments. Set `WMI_PROJECTS=/var/lib/wemanageit-agent/projects` for the agent: install [deploy/wemanageit-agent-projects.conf](../deploy/wemanageit-agent-projects.conf) as `/etc/systemd/system/wemanageit-agent.service.d/projects.conf` (it sets the variable and does not replace `ExecStart`, so the options in `install.conf` are kept), install with `--projects`, run the installer with `--update-options --projects` and the server's other options, or set `wemanageit_agent_projects` with the Ansible role; then restart the agent. `-projects DIR` on the agent's one `ExecStart` does the same, and `--update-options` keeps it. When the agent runs in a container, mount the directory at the same path on the host and in the container, so bind mounts in the Compose files point at real host paths. See [Git Stacks](STACKS.md#git-stacks) and [GIT.md](GIT.md#deploying-with-the-repositorys-files).

## Adopted Stacks and their directories

A Git Stack adopted from another tool keeps running in the directory its containers already ran from, such as `/etc/komodo/stacks/<stack>/<run directory>` (Komodo Stacks from linked repositories run in `/etc/komodo/repos/<repository>/<server>/<stack>`), so its relative bind mounts keep their data ([Adopted Stacks](STACKS.md#adopted-stacks-and-their-working-directory)). The agent writes the commit's files there only below the directories in `WMI_STACK_DIRS`, and systemd's sandbox must let it write them: install [deploy/wemanageit-agent-stack-dirs.conf](../deploy/wemanageit-agent-stack-dirs.conf) as `/etc/systemd/system/wemanageit-agent.service.d/stack-dirs.conf` (it sets the variable and `ReadWritePaths`, not `ExecStart`), change `/etc/komodo/stacks` in both lines to where your stacks live (keep the `-` before each `ReadWritePaths` directory, so a directory removed later cannot stop the agent from starting), then run `systemctl daemon-reload && systemctl restart wemanageit-agent`. New installs take `--stack-dirs /etc/komodo/stacks` (or `/etc/komodo/stacks,/etc/komodo/repos`), and `--update-options --stack-dirs DIRS` sets them on an installed agent (with `ReadWritePaths=-…` in `install.conf`; `--update-options` without it keeps the agent's stack directories). Each directory must exist: the installer refuses a missing one and names it. Find the directories your Stacks run in with `docker inspect --format '{{index .Config.Labels "com.docker.compose.project.working_dir"}}' $(docker ps -q)`. If the agent does not stay running after `--update-options` (checked for about 15 seconds), the installer puts the previous drop-ins back, restarts it and shows the journal. Such Stacks do not need `-projects`. For Core's own engine, set `WMI_STACK_DIRS` for Core. A Compose project taken over in place ([Taking over a running project](STACKS.md#taking-over-a-running-project)), such as mailcow in `/opt/mailcow-dockerized`, runs Compose in its own directory the same way: allow that directory with `--update-options --stack-dirs /opt/mailcow-dockerized` (add it to the ones the agent already has).

The extra directory is only needed while Stacks run there. [Relocate Stack](STACKS.md#relocating-a-stack) moves a Stack into the `-projects` directory (which must be set). Once every Stack is moved and the old directories are removed, drop them again: run `--update-options` with `--stack-dirs` naming only the directories still in use, or remove the `stack-dirs.conf` drop-in, then restart the agent.

## Image builds

Image builds are off unless the agent runs with `-builds`, because their pre-build commands run on the server. `-docker-restricted`, on for new installs, refuses them as well: install with `--builds --no-docker-restricted` for a build server. Run the installer with `--update-options --builds` and the server's other options, add it to the agent's one `ExecStart` ([Changing an agent's options](#changing-an-agents-options)), or set `wemanageit_agent_builds: true` with the Ansible role. Builds use the server's docker CLI with Buildx. See [BUILDS.md](BUILDS.md).

## Plugin relays

A plugin can reach a service only one of your servers can reach, such as an API on its private network, through that server's agent (see [PLUGINS.md](PLUGINS.md#reaching-services-through-an-agent)). Relays are off unless the agent runs with `-plugin-relay`. Add it to the agent's one `ExecStart` (`--update-options` keeps it), or set `wemanageit_agent_plugin_relay: true` with the Ansible role.

With relays on, the agent makes the HTTP and HTTPS requests Core sends from installed plugins, using the server's network and its trusted certificates. Core sends only requests to the hosts a plugin declares and an administrator routed through this server. Each request body is at most 2 MiB, each response at most 8 MiB, and redirects are not followed.

## External exposure scans

With `-exposure-scanner` (or `WMI_EXPOSURE_SCANNER=true`), the server may be the **scan vantage point** for [Firewall › Exposure](FIREWALL.md#external-scan): it makes TCP connections to your other Servers' public addresses to see which ports answer from outside. WeManageIt cannot turn this on. Add it to the agent's one `ExecStart` (`--update-options` keeps flags it does not list) or to the container's command, on a server outside the networks of the Servers it scans, such as a small VPS at another provider.

Whatever Core asks, the agent dials IP addresses only (never a name), refuses private, loopback, link-local, shared, documentation, multicast and cloud metadata addresses, sends nothing but a TLS handshake on TLS ports, and keeps to at most 16 addresses and 1,024 ports an address per task, 20 connections a second, 8 at once, 3 seconds per connection and 180 seconds per task. Stopping a scan in Core stops the agent within about 5 seconds.

## Network probes

With `-network-probes` (or `WMI_NETWORK_PROBES=true`), the agent measures latency, loss and jitter to the other Servers and external targets of its [Network Quality](NETWORK-QUALITY.md) groups, and the path to them. Tick **Network Probes** in the install command or in **Change Agent Options**, or run the installer with `--network-probes`. WeManageIt cannot turn this on.

Whatever Core asks, the agent refuses loopback, link-local, multicast and cloud metadata addresses, and keeps to 100 packets a second, 1,400 bytes a packet, 20 packets a round and 500 links. It stops when Core has not confirmed its plan for an hour. What it sends holds no data of yours.

- **ICMP** probes and paths need unprivileged ping sockets (`net.ipv4.ping_group_range`) or `CAP_NET_RAW`. TCP probes need neither.
- **UDP** probes need the target's agent to answer: start it with `-network-echo-port <port>` (`--network-echo-port` in the installer, **Network Echo Port** in the options) and open that UDP port to the group's Servers. All the Servers of a group use the same port, which the group names. It answers only requests signed for its own groups in the last 30 seconds, so the Servers' clocks must be right, with answers no larger than the requests.
- In a container, use `network_mode: host`; otherwise the agent measures from the container's network.

## Config files with secrets

With `-secret-files /run/wemanageit-files` (or `WMI_SECRET_FILES`), Core may write [config files](CONFIG-FILES.md) that contain secrets
into that folder. WeManageIt cannot turn this on. The folder must be in memory (`tmpfs`), like everything under `/run`; the agent
refuses one on a disk. It writes nowhere else, follows no links, and removes the files when the assignment ends, when Core has
not been heard for the time Core set, or when the agent is stopped: those that are sensitive, unless Core's settings say otherwise.

- **systemd:** set `WMI_SECRET_FILES` in `/etc/wemanageit/agent.env`. The unit makes the folder with `RuntimeDirectory=`. When
  the agent crashes or is killed, the unit's `ExecStopPost=` runs `wemanageit-agent -drop-secret-files`, which removes what the
  agent would have. It reads the folder from `WMI_SECRET_FILES`, so one named only by the flag is emptied when the agent
  starts again. A unit from an older installation has no such line: add it, or run the installer again.
- **Docker container:** also mount the folder at the same path, and create it at every start of the server, for example with
  `d /run/wemanageit-files 0711 root root` in `/etc/tmpfiles.d/wemanageit.conf`:

  ```yaml
      volumes:
        - /run/wemanageit-files:/run/wemanageit-files
  ```

  A container that is killed empties the folder when it starts again, before it takes new files. Keep its
  `restart: unless-stopped`, and empty the folder yourself when you remove the container with `docker rm -f`.

Swap can move memory to a disk. Encrypt it or turn it off on servers that hold secrets.

## Host firewall changes

With `-firewall-manage` (or `WMI_FIREWALL_MANAGE=true`), Core may apply [rule sets](FIREWALL.md#rule-sets-and-changes) to this server's host firewall. WeManageIt cannot turn this on. It also needs `-host-root`, the host's network namespace (the native agent, or a container with `network_mode: host` and `pid: host`) and `nft` on the host.

The agent writes only its own nftables table, `inet wmi_managed`, with `nft -f -` (the script on standard input, no shell), after `nft -c` as a dry run. Before each change it checks again that SSH, its connection to Core, DNS, loopback, established connections and IPv6 neighbour discovery stay open, and saves the table it replaces in a `firewall` folder beside its identity file (mode 0700, files 0600). It restores that table by itself unless Core confirms the change within the window, also after a restart. To remove WeManageIt's rules by hand: `nft delete table inet wmi_managed`.

## Intrusion detection

With `-host-root`, the agent reads the logs of the Suricata and Zeek [add-ons](ADDONS.md) from WeManageIt's own directories, `/var/log/wmi-suricata` and `/var/log/wmi-zeek`, for [Intrusion Detection](FIREWALL.md#intrusion-detection). It reads only those directories and runs nothing. It removes rotated log files there once it has read them and they are more than a day old, so the add-ons do not fill the disk.

With `-ids-manage` (or `WMI_IDS_MANAGE=true`), Core may also change Suricata's rules. WeManageIt cannot turn this on. It also needs `-host-root` and Docker. The agent writes only three files in `/etc/wmi-suricata` (`disable.conf`, `threshold.config` and `custom.rules`), which it renders itself from the typed rule set. Then, inside the Suricata container and without a shell, it runs `suricata-update` and `suricatasc -c reload-rules`. It refuses when Suricata runs inline (NFQUEUE or an IPS copy mode), where a rule could drop traffic. It saves the files and the merged rule file it replaces in an `ids` folder beside its identity file (mode 0700, files 0600), and restores them by itself unless Core confirms the change within the window, also after a restart. To remove WeManageIt's rule changes by hand, delete the three files and restart the Suricata add-on.

## Uptime checks

With `-uptime`, and once an administrator approves the server under **Status → Vantage Points**, the agent becomes a **vantage point** for [Status](STATUS.md#vantage-points): it checks monitors from its own network, so an outage is confirmed before anyone is told, and it can check what only it can reach (system services, PM2 processes, Tailscale peers, services on its private network). Tick **Run uptime checks** in the install command (`--uptime`), run the installer with `--update-options --uptime` and the server's other options, or add it to the container's command. The published agents leave out the database, MongoDB, Kafka, MQTT, JSON query and GameDig checkers to stay small; Core runs those checks (see [How agents check](STATUS.md#how-agents-check)).

`-uptime` also lets the agent read the [SNMP devices](OBSERVABILITY.md#snmp-devices) an administrator gives it: switches, UPSs and printers on its network.

- Core sends the agent its check plan as an `uptime-plan` task: the monitors assigned to it, with the settings and secrets they need. The agent keeps the plan in its state directory next to its identity (`uptime-plan.sealed`, mode 0600), encrypted with a key derived from its identity key, and keeps checking from it across restarts and while Core is unreachable. After a certificate renewal it seals the plan again with the new key.
- Results go to `POST /agent/v1/uptime/results`, signed like every agent request, every 5 seconds or at once on a change of state; with nothing to send, the agent still posts every 30 seconds so Core knows it checks. Results Core does not receive are kept (24 hours, at most 50,000) and uploaded later, marked late.
- Core can ask for a check now (`uptime-probe`) when its own check of a monitor fails.
- An agent can be a **watcher** that tells people directly when Core is unreachable. Its plan then also holds the chosen Alerters' addresses and tokens, sealed like the rest; see [Watchers](STATUS.md#watchers).
- System service checks run `systemctl is-active` (or `sc query` on Windows), PM2 checks `pm2 jlist` and Tailscale checks `tailscale ping` as the agent's user. In a container these see only the container; run the agent as a service to check the host's services. Ping needs unprivileged ping sockets (`net.ipv4.ping_group_range`) or `CAP_NET_RAW`.

## Vulnerabilities

With `-host-root`, Core also reads the server's package databases (dpkg, apk and rpm, and the OS release files) for its vulnerability inventory; nothing else is read. Image scans need no agent option. See [VULNERABILITIES.md](VULNERABILITIES.md).

With `-host-root`, the agent can also read disk health, ZFS pools, services and pending updates for [Host health](HOST-HEALTH.md#collectors). What it reads is chosen per server.

Remediation runs upgrade a server's packages only when the agent also runs with `-os-updates`, because it then runs apt-get, apk, dnf or zypper as root. With `-host-root /host` in a container, the package manager runs through `chroot /host`, so mount the host root read-write for it. With systemd, tick **OS updates** in the install command (`--os-updates`) or run the installer with `--update-options --os-updates` and the server's other options; it adds `-host-root / -os-updates` and lifts the unit's read-only system directories (`ProtectSystem=false`). By hand, merge [deploy/wemanageit-agent-os-updates.conf](../deploy/wemanageit-agent-os-updates.conf) into the agent's one `ExecStart`: installed as a drop-in of its own, it replaces `install.conf`'s `ExecStart` and drops its options ([Changing an agent's options](#changing-an-agents-options)). Only packages named in the reviewed plan are upgraded, at the exact versions it checked. See [VULNERABILITIES.md](VULNERABILITIES.md#remediation-runs).

Checking a server's packages for fixes (**Check for fixes**) needs only `-host-root`: the agent asks the package manager which version it would install (`apt-cache policy`, `dnf repoquery`, `apk policy`, `zypper info`, `pacman -Si`, from its cached metadata) and compares it with the fixed version using the distribution's own rules (`dpkg --compare-versions`, `rpm.vercmp`, `apk version -t`, `vercmp`). Refreshing the metadata first (*Refresh package lists*) also needs `-os-updates`. A plan's dry run refreshes it too, to find repositories that would make the upgrade fail; the agent names them (by sources file or repository ID, with the URL) and, with apt, reports the version installed now. Older agents only report the package manager's error. After an install, the agent finds the services and containers still running replaced files from `/proc`; in a container that needs `pid: host` (without it the step says to restart them yourself). Restarting services (`systemctl try-restart`) and the server needs `-os-updates`. Units that need a reboot instead (systemd's own, D-Bus, user sessions) and the agent itself are never restarted; SSH and the container engine restart last.

## Compliance scans

[Compliance](COMPLIANCE.md) checks read a server's facts through `-host-root`. Scans that run Lynis, OpenSCAP or kube-bench also need `-compliance-tools`, because they run as root; the agent uses them only when they are installed on the host and never installs them.

## Backups

Backup policies are off unless the agent runs with `-backups`, and their hooks and command sources also need `-backup-commands`, because they run commands on the server. The agent image includes restic and rclone; other installs need restic 0.17 or later on PATH (or `-restic`), and rclone (or `-rclone`) for SFTP and rclone repositories. In a container, mount what policies back up at the same paths, including `/var/lib/docker/volumes` for volumes, or give the agent `-backup-mount host=agent[:ro]` mounts, which also cover Windows drives, and policies then name host paths. With systemd, tick **Backups** in the install command, use **Change Agent Options** on the Server, or run the installer with `--update-options --backups` and the server's other options (by hand, merge [deploy/wemanageit-agent-backups.conf](../deploy/wemanageit-agent-backups.conf) into the agent's one `ExecStart`). See [BACKUP-POLICIES.md](BACKUP-POLICIES.md).

Container sources need only `-backups` and the Docker socket (and `-backup-commands` for commands run inside the container). Machine images need `-machine-backups` and the agent running as root on the host; the install command's `--machine-backups` adds the flag, read-only home directories, and write access to `/etc/lvm` and `/run/lock` for LVM snapshots. In a container, mount the host's `/` read-only and give `-host-root`.

**Recovery mode.** `-recovery` runs the agent in a live Linux system booted on a machine to rebuild, where it may erase and repartition the disks a reviewed bare-metal restore maps; a normal agent refuses that. The install command's `--method recovery` (**Backups → Recovery → Recovery Media**) downloads the agent into `/tmp/wemanageit-recovery`, installs restic and the disk tools from the live system's packages when missing, and runs it in the foreground, enrolled as a server tagged `recovery` with a key valid 1–24 hours, waiting for approval by its fingerprint ([Approval](#approval)). Nothing is installed on the disks. For netbooting, Core serves `/agent/v1/recovery-hook.sh`, a live-config hook that reads `wmi.core`, `wmi.key` and `wmi.name` from the kernel command line. See [Containers and whole machines](BACKUP-POLICIES.md#containers-and-whole-machines).

## Asynchronous agents and Kubernetes

Add `-async -checkin 5m` (30s–24h) for servers on intermittent or outbound-only links: the agent checks in with a snapshot and stays connected only when Core has work. To manage a Kubernetes cluster, run the agent in the cluster with `-kubernetes` using `deploy/kubernetes-agent.yaml` and an image built from `Dockerfile.agent`. See [CONNECTIONS.md](CONNECTIONS.md).

## Private registries

Core resolves registry credentials (see [REGISTRIES.md](REGISTRIES.md)) and sends them with each pull or Compose run, so nothing is stored on the server. Upgrade agents with Core: older agents drop the credentials and pull anonymously.

## Advanced Compose stack settings

Upgrade agents with Core before using host paths, override files, `.env`, shared bindings, CLI options or service selections. These use the versioned `compose-v2` task; older agents reject it. Host paths refer to the managed Linux host, not Core. Legacy single-definition Git/Compose tasks retain the original operation. See [STACKS.md](STACKS.md).
