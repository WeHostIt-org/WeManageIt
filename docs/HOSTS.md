# Host management

The **Hosts** page (**Infrastructure → Hosts**, and the **Host** tab of each Server's page) shows what each connected engine runs on. It also offers opt-in host management for agent-managed servers: read-only, unless [Allow File Changes](FILES.md) is also turned on. Source product names identify requirements; this is not Portainer agent wire compatibility.

## Engine host details

Every signed-in role can open Hosts and choose an environment. Core reads the engine's `/info`, `/version` and `/plugins` endpoints through the existing direct or agent connection and shows:

- Hostname, operating system, kernel, architecture, CPU count and memory.
- Engine name and version (Docker, Docker Engine - Community, or Podman when the engine reports a Podman component) and negotiated API version.
- Storage driver and driver status, logging driver, cgroup driver/version and the engine root directory.
- Available volume, network, logging and authorization plugins, installed managed plugins with enabled state and interface types, runtimes, security options, and container/image counts.

A Server whose agent runs without Docker, or whose engine does not answer, shows a note with the reason instead of these details. Host Health, package updates and Host Management stay available.

Managed-plugin listing is optional; engines that do not implement `/plugins` still return the other details.

## Host health

The **Host Health** panel shows the problems of the selected server and the readings behind them: disks, arrays, filesystems, CPUs, memory, network, sensors, services, updates and certificates. **Collectors** sets what its agent reads. See [Host health](HOST-HEALTH.md).

## Host management (filesystem, PCI devices, disks)

Host management is **disabled by default** and controlled by two independent switches. Both must be on:

1. **Core switch, per environment.** An administrator enables it in **Hosts → Host Management** after a confirmation that explains the risk. The switch is stored in PostgreSQL and checked on every request, so disabling takes effect immediately. Changes are recorded in Activity as `host.enable` / `host.disable`.
2. **Agent switch, per server.** The agent must be started with `-host-root`, usually `-host-root /`. Without it, the agent refuses every host request, even if Core's switch is on. See [Agent setup](AGENT-SETUP.md#host-management).

Only agent-managed servers support host management. Direct socket and remote TLS connections cannot enable it: Core usually runs in a container and has no trustworthy view of the engine host. Only administrators can enable it or use it. Viewers and operators see engine details only.

When both switches are on, administrators can:

- **Browse the filesystem** in the **Files** tab. Directories list name, type, size, modification time, mode and symlink targets, directories first, up to 5000 entries. Files download as-is, with no size limit through the file channel (up to 8 MiB from agents that predate it). Each download, successful or failed, is recorded in Activity as `host.download` with the environment and path. Uploading, editing, renaming and deleting files needs a third switch, **Allow File Changes**; servers without an agent can be reached over SFTP as SSH Servers. See [FILES.md](FILES.md).
- **View PCI devices.** Address, class, vendor/device IDs, kernel driver and, when the host has `pci.ids` installed (`/usr/share/hwdata`, `/usr/share/misc` or `/usr/share`), vendor and device names.
- **View physical disks.** Device path, size, vendor/model, serial or WWID, SSD/HDD, transport (NVMe, ATA, SCSI, USB, virtio, MMC), removable flag and partitions. Loop, RAM, device-mapper and software-RAID devices are excluded because they are not physical disks.
- **See uptime and restart needs.** Host details add *Up for* (with the boot time), the running kernel and *Restart: needed* or *not needed*. A restart is needed when the distribution flags it (`/run/reboot-required` on Debian and Ubuntu, listing the packages that asked), or when a kernel in `/lib/modules` was installed after the running one, or the running one was removed (other distributions). The notice on the Server says why, one reason per line, and folds the packages it waits on under **Waiting on N packages**. Uptime comes from the kernel the agent shares with the host. The rest of the inventory (operating system, kernel, hardware, containers, images and their digests, ports and volumes) is the engine's and the existing pages', and is not duplicated.

## Package updates

With host management on, **Package Updates** on Hosts (**Check for Updates**) lists the server's pending package updates with its own package manager. It reads, and changes nothing:

| Systems | Command (through `chroot` into the host root when it is not `/`) | Security updates |
|---|---|---|
| Debian, Ubuntu | `apt list --upgradable` | from `*-security` suites |
| Red Hat, Rocky, Alma, CentOS, Fedora, Oracle, Amazon, Azure Linux | `dnf -q --cacheonly check-update` | from security repositories |
| Alpine, Wolfi | `apk list -u` | — |
| openSUSE, SLES | `zypper --non-interactive --no-refresh list-updates` | from security repositories |

The system is recognized from `/etc/os-release`. Each update shows the package, its current and available versions and the repository; security updates are marked.

The check uses the package lists the server already has and does not refresh them, so it does not depend on the network or change the server. Its **freshness** is shown: when those lists were last refreshed (from `/var/lib/apt/lists`, `/var/cache/dnf`, `/var/cache/apk` or `/var/cache/zypp`). Lists older than a week are flagged, with the command to refresh them (`apt update`, `dnf makecache`, `apk update`, `zypper refresh`); servers usually refresh them on their own schedule. The check also says whether a restart is needed (see above). Its **evidence** is the command that ran and what it printed. The last check is kept per server and audited (`host.updates.check`). It needs the agent's `-host-root`, but not `-os-updates`, which only upgrading needs.

## Reviewed package updates

Below the check, **Update Packages** turns pending updates into a reviewed plan and runs it as an execution:

1. **Review Plan** from the latest check: all pending packages or the ones you tick, what happens about a **Restart** (*When the Server asks for one*, the default; *Always*; *Never*) and, optionally, **Verify with a Procedure**: a Procedure that checks the server afterwards (for example one that checks your services). The plan shows the exact commands the agent will run (`apt-get install -y --only-upgrade …`, `apk add --upgrade …`, `dnf -y upgrade …` or `zypper --non-interactive update …`) and keeps the versions it reviewed. A newer check makes the plan **stale**; review a new one.
2. **Run Now**, or **Run in the Next Window** (the next **maintenance window**). Windows (days, start and end in a timezone, shared rules with vulnerability remediation) are set under **Maintenance Windows**, with **Allow for a restart (minutes)**. When windows are required, running outside one needs a reason, which is recorded. A scheduled run starts when its window opens, as the administrator who scheduled it, and can be cancelled until then. One package update per server is scheduled or running at a time.

A run, in order:

- passes the [backup gate](BACKUP-POLICIES.md#backup-gate-before-updates) for the server's files, when it is on: *block* stops the run, *warn* records why;
- reads the server's boot time, then upgrades the packages through the agent;
- checks again; when the plan restarts (always, or the server now asks for it), asks systemd to restart the host and waits up to **Allow for a restart** (15 minutes by default) for the agent to answer with a **new boot time**, then checks again;
- runs the verifying Procedure, as the person who started the run, and waits for it.

It **succeeds** only when the upgraded packages are no longer pending, a restart it made left nothing asking for another, and the Procedure succeeded. Each run keeps its **evidence**: the gate's verdict, packages upgraded and still pending, whether the server asked for a restart, boot times before and after, the Procedure's execution and result. The latest check is replaced by the run's last one.

Windows computers use the same plans with Windows Update: see [Windows](WINDOWS.md#updates).

Upgrading and restarting need the agent's `-host-root` and `-os-updates`. In a container, the restart runs `systemctl --no-block reboot` through `chroot`, so the host root must be mounted recursively (`/:/host:rslave`) for the host's `/run/systemd` to be reachable. A server that goes down before the agent confirms the restart is judged by its boot time.

## Server pages

Opening a Server from **Infrastructure → Servers**, **Environments**, the Infrastructure **Overview** or search opens its page (`#server/<environment>/<tab>`). The header shows the connection now (**Connected** or **Unreachable**, with the reason and when it last answered) and when it was checked ([Environment health](LIVE-UPDATES.md#environment-health)), apart from when its workloads were read and when telemetry last arrived; administrators of agent-managed Servers get **Open Host Terminal**. A summary strip shows CPU, memory, storage (usage needs an agent-managed Server, see [Monitoring](MONITORING.md)) and workloads. A value at or above its [alert threshold](MONITORING.md#thresholds-and-alerts) is marked **Warning** or **Critical**, with a link to the open alert.

### When a Server cannot be reached

The pages of a Server, its Stacks and its containers show two facts, each with its own time: the **connection** now, and the **last known state** of what runs there. A container last seen running is not reported as running now. Actions that need the Server, such as Start, Stop, Logs, terminals and **Review and Deploy**, are off with the reason until it is connected again. An [asynchronous agent](CONNECTIONS.md#standard-and-asynchronous-agents) between check-ins counts as connected. A Stack's definition can still be edited and saved in its **Configuration** tab.

Its tabs:

| Tab | Shows |
|---|---|
| **Overview** | **Resource Use** (the last hour of CPU and memory), **Server Facts** (address, runtime, operating system, capacity, connection, and uptime and restart needs while host management is on), **Operational Context** (links to the Server's recovery points and vulnerability findings) and **Workloads**: Compose Stacks, Compose projects not saved in WeManageIt and standalone containers, each opening its own page |
| **Containers** | The [Containers](CONTAINERS.md) list for this Server |
| **Statistics** | Every running container's usage at once (Docker engines; see [Statistics](CONTAINERS.md#statistics)) |
| **Networking**, **Storage**, **Images** | The [Networks](NETWORKS.md), [Volumes](VOLUMES.md) and [Images](IMAGES.md) pages for this Server |
| **Host** | This page's engine details, host management and package updates |
| **Observe** | The Server in [Observe](OBSERVABILITY.md#inventory-and-observe): host CPU and memory with its deploys and executions marked, its stored logs, recent deploys and traces, each with **Open in Explore** |

When the engine cannot be reached, the page says so and does not show its containers as stopped.

## In the desktop app

The desktop app's **Hosts** page, and a Server's **Host** tab, are the same page: the host's facts, Plugins and Engine, Package Updates with reviewed plans, their runs and maintenance windows, Teleport Access, and Host Management with PCI Devices and Physical Disks all work in the app. The **Files** tab is the browser's file manager, opened in the app's web view. See [the desktop app](DESKTOP.md).

## Security model

- The Server's name stays at the top while you scroll the page.
- Access is read-only. There are no upload, rename, delete or permission-change operations.
- The agent resolves every path inside the configured host root using Go's `os.Root`. Parent traversal is cleaned at the root, and symlinks that point outside the root (including absolute links when the root is not `/`) are refused.
- Paths must be absolute, at most 4096 bytes, and contain no NUL or backslash. Core and the agent both validate them.
- Host files can contain credentials, such as `/etc/shadow`, private keys and application secrets. Enable host management only on servers whose administrators are trusted with host-level read access. Docker socket access already grants equivalent control, but host management makes reading files much easier.
- The systemd unit's `ProtectHome=true` hides `/home`, `/root` and `/run/user` from the agent, and those directories appear empty. Relax it in a systemd override only if you need them.
- Results stream through the existing signed agent protocol with bounded chunks. Core reads at most 12 MiB per response.

## Upgrades and errors

Agents released before host management reject the `host` task. Core reports this as "Upgrade this server's agent to use host management". Agent permission errors (403), missing paths (404) and invalid requests (400) are passed through with their message. Other agent failures return 502.

## API

See the [OpenAPI contract](openapi.json):

- `GET /api/environments/{id}/host`: engine details and management status (any role).
- `PUT /api/environments/{id}/host/settings`: `{"enabled": true|false}` (admin).
- `GET /api/environments/{id}/host/devices` and `/host/disks` (admin, enabled).
- `POST /api/environments/{id}/host/updates/check`: check pending package updates now, read-only; `GET /api/environments/{id}/host/updates`: the last check (admin, enabled).
- `GET|POST /api/environments/{id}/host/update-plans`: list plans with runs, or review one (`packages`, `reboot`, `procedureId`); `POST /api/host-update-plans/{id}/run` (`digest`, `when` now or window, `override`); `POST /api/host-update-runs/{id}/cancel`; `GET|PUT /api/host-updates/settings` (windows, `requireWindow`, `rebootMinutes`) (admin).
- `GET /api/environments/{id}/host/status`: uptime, boot time, running kernel and restart needs (admin, enabled). Host details include the same as `status` for administrators while host management is on.
- `GET /api/environments/{id}/host/files?path=/etc` (admin, enabled).
- `GET /api/environments/{id}/host/files/content?path=/etc/hostname`: base64 `content` and its `sha256` (admin, enabled, audited).
- File changes and SSH Servers: see [FILES.md](FILES.md#api).

## Verification

`internal/hostinfo` tests cover PCI parsing and name resolution, disk filtering and partitions, directory listing order, traversal/symlink escape refusal, size limits and path validation using fake sysfs trees. `internal/agent` tests cover the agent's `-host-root` gate and a real host request over the signed transport. `internal/modules/hosts` PostgreSQL tests cover details parsing, the Core switch, role enforcement, path validation, error mapping, older-agent detection and audit records. `web/tests/hosts.mjs` (`npm run test:hosts`) checks real engine details from a Docker API fixture. It drives the host-management UI with Playwright route fixtures standing in for an agent, so it does not exercise a real host.

`internal/server` `TestHostPackageUpdates` runs reviewed package updates through a real agent with a stand-in package manager and `systemctl`, restarting the agent with a new boot time: validation, required windows, scheduling, cancelling and the window scheduler, the upgrade, restart and verification, a failing Procedure, stale plans and the evidence. `TestWindowsUpdates` does the same for a Windows server with stand-ins for Windows Update (it needs `pwsh`). `web/tests/backup-policies.mjs` drives the plan review, run and evidence on the Hosts page.

Live acceptance of package updates (`HOSTPKG-LIVE`) still requires real Debian/Ubuntu, RHEL-family, Alpine and SUSE servers: real upgrades, a real restart through `chroot` from a container agent and from a native agent, and a slow or failed restart.

Live acceptance (`HM-LIVE` in the feature checklist) still requires a real Linux agent with `-host-root /`. On that host, check filesystem browsing and downloads, PCI and disk inventory on physical and virtual hardware, `ProtectHome` behaviour, an older-agent upgrade message, and that disabling either switch blocks access.
