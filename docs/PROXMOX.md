# Proxmox VE

WeManageIt runs Proxmox VE clusters day to day: it polls their health, nodes, virtual machines, LXC containers (Guests) and storage in the background, starts, stops, migrates and snapshots Guests, backs them up and updates them, and raises alerts when a node, quorum or storage needs attention. It uses an API token: with a read-only role it only reads, and each operation needs the privilege named below. Proxmox VE 9 is the target version.

## Create a scoped token

On the cluster (Datacenter → Permissions):

1. Create a user for WeManageIt, such as `wemanageit@pve`.
2. Give it the **PVEAuditor** role on `/`. PVEAuditor reads every node, guest and storage, and changes nothing.
3. Create an API token for it, such as `discovery`. Either turn **Privilege Separation** off, so the token has the user's role, or give the token the same PVEAuditor role on `/`.
4. Copy the token's secret; Proxmox shows it once.

## Add the cluster

In **Infrastructure → Proxmox**, **Add Cluster**:

| Field | Value |
|---|---|
| Address | The cluster's HTTPS address, such as `https://pve.example.org:8006`; any node of the cluster |
| Token ID | `user@realm!name`, such as `wemanageit@pve!discovery` |
| Token secret | Write-only: it is sealed like other credentials and never returned. Leave it empty when editing to keep it |
| Certificate fingerprint | For the default self-signed certificate: its SHA-256 fingerprint (node → System → Certificates), with or without colons. WeManageIt then trusts that certificate alone. Empty: the certificate must be publicly trusted |

The desktop app has the same **Add Cluster** form, on the Proxmox page.

Every connection to the cluster passes WeManageIt's outbound address guard: the address you typed may be on a private network, a cloud metadata address never. Each cluster keeps one set of connections, closed when its address or fingerprint changes or it is removed.

Changing a cluster's address or fingerprint drops its saved token secret, so enter the secret again; the change needs a recent sign-in and an administrator (permissions and rights never raise someone to it), and Activity records the old and new values.

## Polling and health

Core polls every cluster **every 30 seconds** (only the active Core, with [high availability](HIGH-AVAILABILITY.md)). Each poll reads the cluster's resources and health; each Guest's configuration is read again every 10 minutes, when a Guest appears or moves, and on **Refresh**, which polls now. The page follows each poll as it lands.

The **Overview** tab shows:

- **Cluster**: quorate or not (a single node is always quorate), the Proxmox VE version, nodes online, Guests running and how many are linked to Servers, and storage near full.
- **What the token may do**: read from `/access/permissions` on every full poll. Buttons the token cannot use are disabled with the privilege it lacks.
- **Nodes**: status, CPU, memory, root disk, load, uptime, Proxmox VE version and kernel, from each online node's `/nodes/{node}/status`.
- **High Availability**: the HA manager and each resource's state, when HA manages Guests.

When polling fails, the page says why and how many polls in a row failed; the last inventory is kept.

### Alerts

The **Proxmox cluster, node or storage problem** alert type (`proxmox_health`) opens:

| Alert | Level | Raised when | Resolved when |
|---|---|---|---|
| Unreachable | Critical | Three polls in a row fail (refused token, address, certificate pin) | A poll succeeds |
| Lost quorum | Critical | The cluster is not quorate | It is quorate again |
| Node down | Critical | A node is offline in two polls in a row | It is online again |
| Storage nearly full | Warning at 85%, critical at 95% | A storage (per node; shared storage once) is that full | It is below 85% |
| HA resource in error | Warning | An HA resource is in error, fence or recovery | It leaves that state |

Alerters, silences and incident rules select it like any other type; see [Alerts](ALERTS.md).

## Discover

**Refresh** (or the background poll) reads the cluster and keeps what it found, with the time:

- **Nodes**: status, CPU use of their cores, memory.
- **Virtual machines and containers**: ID, name, type, node, status (running, stopped, template), tags, CPU and memory use, and their **storage volumes**, from each guest's disks and mount points (`scsi0`, `rootfs`, `mp0`…). CD-ROMs and host bind mounts are not storage volumes. A guest whose configuration the token may not read says so.
- **Storage**: type, content, use, whether it is shared, and the guests with volumes on it (local storage for its own node's guests, shared storage for any node's).

When discovery fails, the cluster shows why: a refused token, a role missing on a path, an unreachable address, or a certificate that does not match the pinned fingerprint. The last inventory is kept.

## Guests

The **Guests** tab lists every virtual machine and container with its status, node, use and the **Server** it is: when the WeManageIt agent runs in a Guest, the [inventory](INVENTORY.md) links them by the Guest's SMBIOS UUID and network addresses, and the Server's name opens it. Search by ID, name, tag or Server, and filter by node, type, status and whether it is linked.

Each Guest's menu, and the **Guest page** that opens from its name, offer what fits its state:

| Action | What it does | Token privilege |
|---|---|---|
| **Start**, **Shut Down**, **Reboot** | Shut Down and Reboot ask the Guest to stop cleanly (180 seconds) | `VM.PowerMgmt` |
| **Suspend**, **Resume** | Virtual machines only | `VM.PowerMgmt` |
| **Stop**, **Reset** | Cut the power, or restart at once (Reset: virtual machines only). Type the Guest's name to confirm | `VM.PowerMgmt` |
| **Migrate…** | Lists the other nodes and why Proxmox would refuse any. A running virtual machine moves live with its local disks; a running container restarts on the new node. With storage local to each node, disks always move with the Guest | `VM.Migrate` |
| **Take Snapshot…** | Name, description and, for a running virtual machine, its memory | `VM.Snapshot` |
| **Roll Back**, **Delete** (on the Snapshots tab) | Type the Guest's name to confirm. Rolling back a running Guest to a snapshot without memory starts it again | `VM.Snapshot.Rollback`, `VM.Snapshot` |

Each action is an execution that follows the Proxmox task and keeps its log, so Execution Progress shows it, and the audit trail records it (`proxmox.guest.<action>`) with the Guest. One execution at a time works on a Guest; the list shows what it is doing (Migrating, Rolling back…). After the task, Core polls the cluster so every page shows the result. Templates are not operated on.

The Guest page also shows the Guest's live status, lock and HA state, its IP addresses (from the QEMU guest agent, or the container's interfaces), disks, snapshots (and which one it runs from), and its operations. The **Operations** tab lists every Guest's.

### An operator token

Create a role for WeManageIt on the cluster (Datacenter → Permissions → Roles) with `VM.Audit`, `VM.PowerMgmt`, `VM.Migrate`, `VM.Snapshot`, `VM.Snapshot.Rollback`, `VM.Backup`, `VM.Console`, `Datastore.Audit`, `Datastore.AllocateSpace` and `Sys.Audit`, and give it to the token on `/` (or on `/vms` and `/storage`), alongside PVEAuditor. Privileges given only on some Guests (`/vms/<id>` or a pool) count as "some Guests".

## Backups and restores

The **Backups** tab of the Proxmox page uses Proxmox's own **vzdump**, to any storage that holds backups (directory, NFS, CIFS or Proxmox Backup Server):

- **Back Up Now** a guest in one of vzdump's modes, and the run says how consistent the copy is, from the mode and vzdump's log:
  - *snapshot* keeps the guest running. A virtual machine is **application-consistent** when the QEMU guest agent froze its file systems (the agent installed and enabled in the VM's options); otherwise it is crash-consistent, like a sudden power loss. A container's snapshot is crash-consistent.
  - *suspend* pauses the guest briefly (crash-consistent);
  - *stop* shuts it down for the backup and starts it again (**consistent**).
  For databases, prefer stop mode, the guest agent with the database's own freeze hooks, or a [backup policy](BACKUP-POLICIES.md) that streams a database dump.
- The list shows every backup on the cluster's backup storages, newest first, with its size, notes, Proxmox Backup Server's own verification when there is one, and WeManageIt's.
- **Verify** restores a backup to a **temporary guest** (the next free ID, unique MAC addresses, not started) on the storage you choose, checks it has its configuration and disks, and removes it with its disks. The backup then shows when it was verified and by whom. A temporary guest that could not be removed is named in the output.
- **Restore** creates a **new guest** (the next free ID) from a backup, or, with *Restore over the original guest*, replaces the original, which must be **stopped**; a running guest is never overwritten.

Each backup, restore and verification is an execution with Proxmox's task log, and is listed below the backups. To schedule backups, use Proxmox's backup jobs (Datacenter → Backup); WeManageIt lists what they write.

For backups, restores and verification, the token also needs **VM.Backup** and **Datastore.AllocateSpace** on the backup storage, **VM.Allocate** and **VM.Config.*** (for restores), **Datastore.AllocateSpace** on the storage restored to, and **VM.PowerMgmt** for stop mode and starting restored guests.

### Backup servers

**Backup Servers** on the Proxmox page opens [Proxmox Backup Server](PBS.md), built into WeManageIt. A backup server linked to the cluster (its **Proxmox Cluster** setting) adds a **Proxmox Backup Server** list to the cluster's **Backups** tab: each guest's backup group on the server's datastores, with its snapshot count and latest backup.

The Backups tab, and Proxmox Backup Server, are also in the WeRecoverIt edition, which has no other part of the Proxmox page.

## Guest updates

**Guest Updates**, on the **Updates** tab of the Proxmox page, update a virtual machine's or container's packages with a recovery point and checks around it.

1. **Plan an update** of a discovered guest (not a template) with **Plan Update**:
   - **QEMU guest agent** (virtual machines): WeManageIt reads the guest's system through the agent (`qemu-guest-agent` installed and enabled in the VM options) and runs its package manager there: `apt-get update` and `apt-get -y upgrade`, `apk update` and `apk upgrade`, `dnf -y upgrade` or `zypper --non-interactive update`. A restart is needed when `/run/reboot-required` exists.
   - **WeManageIt agent in the guest** (virtual machines and LXC containers): choose the server of the agent running in the guest; it upgrades every pending package as [package updates](HOSTS.md#reviewed-package-updates) do, and says whether a restart is needed. Proxmox has no API to run commands in LXC containers, so containers need this.
   - **Restart** when the guest asks for one (default), always or never; an optional **Health address** that must answer 2xx or 3xx; and whether to **roll back** to the snapshot on failure (on by default).
   The plan lists every step it will take.
2. **Approve**: by default another administrator approves each plan (whoever made it cannot); **Reject** ends it. Turn the second approver off under **Approval, Windows and Health Rules**.
3. **Update \<guest\>** updates it: in a maintenance window, or with a recorded reason when windows are required.

A run, as an execution:

- passes the [backup gate](BACKUP-POLICIES.md#backup-gate-before-updates) for the guest's server, when the plan names one;
- takes a **Proxmox snapshot** (`wmi-update-<time>`) as the recovery point; if it fails (for example storage without snapshots), nothing is changed;
- upgrades, then restarts the guest through Proxmox when the plan says;
- checks **health** within the health window (120 seconds by default): the guest is running, its guest agent (or WeManageIt agent) answers, and the health address answers;
- when the upgrade, restart or health checks fail and rollback is on, **rolls back** to the snapshot, starts the guest if it was running, and checks it runs again.

Each run keeps a **recovery report**: who approved it, the gate, the snapshot, whether it upgraded and restarted, the health checks that passed or failed, whether it rolled back and recovered, and how long it took. The run is *succeeded*, *rolled-back* (failed, and recovered) or *failed*. Snapshots are kept; remove them in Proxmox when you no longer need them.

The token needs more than PVEAuditor for updates: **VM.Snapshot** and **VM.Snapshot.Rollback**, **VM.PowerMgmt**, and for the guest agent **VM.Monitor** (Proxmox VE 8) or **VM.GuestAgent.Unrestricted** (Proxmox VE 9), on the guests (for example `/vms`). Without them, the step that needs one fails with the path it may not change.

## Provisioning

The cluster's **Provisioning** tab creates virtual machines and containers from profiles, builds templates from cloud images, keeps an address registry, and brings existing guests in line with a profile; each guest's **Onboarding** tab shows its checklist. See [Proxmox provisioning](PROXMOX-PROVISIONING.md).

## API

- `GET /api/proxmox`: clusters, without secrets, with the time and error of the last poll.
- `POST /api/proxmox`, `PUT /api/proxmox/{id}` (current version), `DELETE /api/proxmox/{id}`.
- `POST /api/proxmox/{id}/discover`: poll now, configurations included; `GET /api/proxmox/{id}/inventory`: the last inventory.
- `GET /api/proxmox/{id}/status`: health from the last poll, polling failures, the Servers Guests are linked to (`servers`) and the Guests being operated on (`busy`).
- `GET /api/proxmox/{id}/guests/{vmid}`: a Guest now. `POST …/guests/{vmid}/power` (`action`, and `confirm` for stop and reset); `GET|POST …/guests/{vmid}/migrate` (check, or `target`); `POST …/guests/{vmid}/snapshots` (`name`, `description`, `ram`); `POST …/snapshots/{name}/rollback` (`confirm`, `start`); `DELETE …/snapshots/{name}` (`confirm`). Each answers 202 with the execution.
- `GET /api/proxmox/{id}/operations`: the 50 latest Guest operations (`vmid` filters).
- `GET|POST /api/proxmox/{id}/update-plans`: plans with their runs, or plan one (`vmid`, `method` guest-agent or agent with `environmentId`, `reboot`, `healthUrl`, `rollback`).
- `POST /api/proxmox-update-plans/{id}/decision` (`approve`, `note`); `POST /api/proxmox-update-plans/{id}/run` (`digest`, `override`).
- `GET /api/proxmox/{id}/backups`: backups on the cluster's backup storages and WeManageIt's backup, restore and verification records; `POST /api/proxmox/{id}/backups` (`vmid`, `storage`, `mode`), `POST /api/proxmox/{id}/backups/verify` (`volid`, `node`, `storage`) and `POST /api/proxmox/{id}/backups/restore` (`volid`, `node`, `storage`, `targetVmid`, `overwrite`, `start`).
- `GET|PUT /api/proxmox-updates/settings`: `secondApprover`, windows, `requireWindow`, `healthSeconds`, `rebootMinutes`.

All need an administrator.

## Verification

Polling and Guest operations are tested against a stateful fake of the Proxmox VE 9 API (`TestProxmoxPolling`, `TestProxmoxGuestOperations`): health, HA and the token's capabilities; alerts for lost quorum, a node down for two polls, storage at 90% and 96%, three failed polls, and their resolution; power changes with confirmation and state checks, a live migration with local disks, snapshots taken with memory, rolled back and deleted, a failed task, the operations list and the audit trail.

Discovery is tested against a fake of the Proxmox VE API over TLS that checks the token header, with a pinned self-signed certificate, a guest the token may not read, local and shared storage, a wrong pin and a refused token. Backups are tested against the same fake: a vzdump backup whose log shows the guest agent froze the file systems, the listing of two storages' backups, a verification that restores to a temporary guest, checks its disks and removes it, a restore as a new guest, and refusing to overwrite a running guest. Guest updates are tested against the same fake extended with snapshots, tasks, guest-agent commands, restarts and rollbacks: validation of what each method can update, the second approver, digests and required windows, a run that restarts and passes its health checks, a run rolled back after its health address fails, and a failed upgrade rolled back. Runs through a WeManageIt agent in a guest are covered by planning checks and the package update tests, not end to end.

Live acceptance against a real cluster is tracked as PROXMOX-LIVE: discovery, polling and health on Proxmox VE 9, every power change, live migration with local ZFS disks between nodes, snapshots with memory, and guest updates through the guest agent (form-encoded command arrays, VM.GuestAgent permissions on Proxmox VE 9) and through an agent in an LXC container, snapshots on LVM-thin, ZFS and Ceph, rollbacks of running guests, and restarts; vzdump to directory and Proxmox Backup Server storage in each mode, guest-agent freezing, verification and restores of virtual machines and containers.
