# Host management

The **Hosts** screen shows what each connected engine runs on. It also offers opt-in, read-only host management for agent-managed servers. Source product names identify requirements; this is not Portainer agent wire compatibility.

## Engine host details

Every signed-in role can open Hosts and choose an environment. Core reads the engine's `/info`, `/version` and `/plugins` endpoints through the existing direct or agent connection and shows:

- Hostname, operating system, kernel, architecture, CPU count and memory.
- Engine name and version (Docker, Docker Engine - Community, or Podman when the engine reports a Podman component) and negotiated API version.
- Storage driver and driver status, logging driver, cgroup driver/version and the engine root directory.
- Available volume, network, logging and authorization plugins, installed managed plugins with enabled state and interface types, runtimes, security options, and container/image counts.

Managed-plugin listing is optional; engines that do not implement `/plugins` still return the other details.

## Host management (filesystem, PCI devices, disks)

Host management is **disabled by default** and controlled by two independent switches. Both must be on:

1. **Core switch, per environment.** An administrator enables it in **Hosts → Host management** after a confirmation that explains the risk. The switch is stored in PostgreSQL and checked on every request, so disabling takes effect immediately. Changes are recorded in Activity as `host.enable` / `host.disable`.
2. **Agent switch, per server.** The agent must be started with `-host-root`, usually `-host-root /`. Without it, the agent refuses every host request, even if Core's switch is on. See [Agent setup](AGENT-SETUP.md#host-management).

Only agent-managed servers support host management. Direct socket and remote TLS connections cannot enable it: Core usually runs in a container and has no trustworthy view of the engine host. Only administrators can enable it or use it. Viewers and operators see engine details only.

When both switches are on, administrators can:

- **Browse the filesystem.** Directories list name, type, size, modification time, mode and symlink targets, directories first, up to 5000 entries. Files download as-is up to 8 MiB. Each download, successful or failed, is recorded in Activity as `host.download` with the environment and path.
- **View PCI devices.** Address, class, vendor/device IDs, kernel driver and, when the host has `pci.ids` installed (`/usr/share/hwdata`, `/usr/share/misc` or `/usr/share`), vendor and device names.
- **View physical disks.** Device path, size, vendor/model, serial or WWID, SSD/HDD, transport (NVMe, ATA, SCSI, USB, virtio, MMC), removable flag and partitions. Loop, RAM, device-mapper and software-RAID devices are excluded because they are not physical disks.
- **See uptime and restart needs.** Host details add *Up for* (with the boot time), the running kernel and *Restart: needed* or *not needed*. A restart is needed when the distribution flags it (`/run/reboot-required` on Debian and Ubuntu, listing the packages that asked), or when a kernel in `/lib/modules` was installed after the running one, or the running one was removed (other distributions). Uptime comes from the kernel the agent shares with the host. The rest of the inventory (operating system, kernel, hardware, containers, images and their digests, ports and volumes) is the engine's and the existing pages', and is not duplicated.

## Package updates

With host management on, **Package updates** on Hosts (**Check for updates**) lists the server's pending package updates with its own package manager. It reads, and changes nothing:

| Systems | Command (through `chroot` into the host root when it is not `/`) | Security updates |
|---|---|---|
| Debian, Ubuntu | `apt list --upgradable` | from `*-security` suites |
| Red Hat, Rocky, Alma, CentOS, Fedora, Oracle, Amazon, Azure Linux | `dnf -q --cacheonly check-update` | from security repositories |
| Alpine, Wolfi | `apk list -u` | — |
| openSUSE, SLES | `zypper --non-interactive --no-refresh list-updates` | from security repositories |

The system is recognized from `/etc/os-release`. Each update shows the package, its current and available versions and the repository; security updates are marked.

The check uses the package lists the server already has and does not refresh them, so it does not depend on the network or change the server. Its **freshness** is shown: when those lists were last refreshed (from `/var/lib/apt/lists`, `/var/cache/dnf`, `/var/cache/apk` or `/var/cache/zypp`). Lists older than a week are flagged, with the command to refresh them (`apt update`, `dnf makecache`, `apk update`, `zypper refresh`); servers usually refresh them on their own schedule. The check also says whether a restart is needed (see above). Its **evidence** is the command that ran and what it printed. The last check is kept per server and audited (`host.updates.check`). It needs the agent's `-host-root`, but not `-os-updates`, which only upgrading needs.

## Security model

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
- `GET /api/environments/{id}/host/status`: uptime, boot time, running kernel and restart needs (admin, enabled). Host details include the same as `status` for administrators while host management is on.
- `GET /api/environments/{id}/host/files?path=/etc` (admin, enabled).
- `GET /api/environments/{id}/host/files/content?path=/etc/hostname`: base64 `content` (admin, enabled, audited).

## Verification

`internal/hostinfo` tests cover PCI parsing and name resolution, disk filtering and partitions, directory listing order, traversal/symlink escape refusal, size limits and path validation using fake sysfs trees. `internal/agent` tests cover the agent's `-host-root` gate and a real host request over the signed transport. `internal/modules/hosts` PostgreSQL tests cover details parsing, the Core switch, role enforcement, path validation, error mapping, older-agent detection and audit records. `web/tests/hosts.mjs` (`npm run test:hosts`) checks real engine details from a Docker API fixture. It drives the host-management UI with Playwright route fixtures standing in for an agent, so it does not exercise a real host.

Live acceptance (`HM-LIVE` in the feature checklist) still requires a real Linux agent with `-host-root /`. On that host, check filesystem browsing and downloads, PCI and disk inventory on physical and virtual hardware, `ProtectHome` behaviour, an older-agent upgrade message, and that disabling either switch blocks access.
