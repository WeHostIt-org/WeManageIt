# Proxmox VE

WeManageIt reads Proxmox VE clusters: their nodes, virtual machines, LXC containers and storage, and which guests live on which storage. It uses an API token with a read-only role, so discovery cannot change anything on the cluster.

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

## Discover

**Discover** reads the cluster now and keeps what it found, with the time:

- **Nodes**: status, CPU use of their cores, memory.
- **Virtual machines and containers**: ID, name, type, node, status (running, stopped, template), tags, CPU and memory use, and their **storage volumes**, from each guest's disks and mount points (`scsi0`, `rootfs`, `mp0`…). CD-ROMs and host bind mounts are not storage volumes. A guest whose configuration the token may not read says so.
- **Storage**: type, content, use, whether it is shared, and the guests with volumes on it (local storage for its own node's guests, shared storage for any node's).

When discovery fails, the cluster shows why: a refused token, a role missing on a path, an unreachable address, or a certificate that does not match the pinned fingerprint. The last inventory is kept.

## Backups and restores

**Backups** on the Proxmox page use Proxmox's own **vzdump**, to any storage that holds backups (directory, NFS, CIFS or Proxmox Backup Server):

- **Back Up Now** a guest in one of vzdump's modes, and the run says how consistent the copy is, from the mode and vzdump's log:
  - *snapshot* keeps the guest running. A virtual machine is **application-consistent** when the QEMU guest agent froze its file systems (the agent installed and enabled in the VM's options); otherwise it is crash-consistent, like a sudden power loss. A container's snapshot is crash-consistent.
  - *suspend* pauses the guest briefly (crash-consistent);
  - *stop* shuts it down for the backup and starts it again (**consistent**).
  For databases, prefer stop mode, the guest agent with the database's own freeze hooks, or a [backup policy](BACKUP-POLICIES.md) that streams a database dump.
- The list shows every backup on the cluster's backup storages, newest first, with its size, notes, Proxmox Backup Server's own verification when there is one, and WeManageIt's.
- **Verify** restores a backup to a **temporary guest** (the next free ID, unique MAC addresses, not started) on the storage you choose, checks it has its configuration and disks, and removes it with its disks. The backup then shows when it was verified and by whom. A temporary guest that could not be removed is named in the output.
- **Restore** creates a **new guest** (the next free ID) from a backup, or, with *Restore over the original guest*, replaces the original, which must be **stopped**; a running guest is never overwritten.

Each backup, restore and verification is an execution with Proxmox's task log, and is listed under **Backup activity**. To schedule backups, use Proxmox's backup jobs (Datacenter → Backup); WeManageIt lists what they write.

For backups, restores and verification, the token also needs **VM.Backup** and **Datastore.AllocateSpace** on the backup storage, **VM.Allocate** and **VM.Config.*** (for restores), **Datastore.AllocateSpace** on the storage restored to, and **VM.PowerMgmt** for stop mode and starting restored guests.

## Guest updates

**Guest Updates** on the Proxmox page update a virtual machine's or container's packages with a recovery point and checks around it.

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

## API

- `GET /api/proxmox`: clusters, without secrets, with the time and error of the last discovery.
- `POST /api/proxmox`, `PUT /api/proxmox/{id}` (current version), `DELETE /api/proxmox/{id}`.
- `POST /api/proxmox/{id}/discover`: discover now; `GET /api/proxmox/{id}/inventory`: the last inventory.
- `GET|POST /api/proxmox/{id}/update-plans`: plans with their runs, or plan one (`vmid`, `method` guest-agent or agent with `environmentId`, `reboot`, `healthUrl`, `rollback`).
- `POST /api/proxmox-update-plans/{id}/decision` (`approve`, `note`); `POST /api/proxmox-update-plans/{id}/run` (`digest`, `override`).
- `GET /api/proxmox/{id}/backups`: backups on the cluster's backup storages and WeManageIt's backup, restore and verification records; `POST /api/proxmox/{id}/backups` (`vmid`, `storage`, `mode`), `POST /api/proxmox/{id}/backups/verify` (`volid`, `node`, `storage`) and `POST /api/proxmox/{id}/backups/restore` (`volid`, `node`, `storage`, `targetVmid`, `overwrite`, `start`).
- `GET|PUT /api/proxmox-updates/settings`: `secondApprover`, windows, `requireWindow`, `healthSeconds`, `rebootMinutes`.

All need an administrator.

## Verification

Discovery is tested against a fake of the Proxmox VE API over TLS that checks the token header, with a pinned self-signed certificate, a guest the token may not read, local and shared storage, a wrong pin and a refused token. Backups are tested against the same fake: a vzdump backup whose log shows the guest agent froze the file systems, the listing of two storages' backups, a verification that restores to a temporary guest, checks its disks and removes it, a restore as a new guest, and refusing to overwrite a running guest. Guest updates are tested against the same fake extended with snapshots, tasks, guest-agent commands, restarts and rollbacks: validation of what each method can update, the second approver, digests and required windows, a run that restarts and passes its health checks, a run rolled back after its health address fails, and a failed upgrade rolled back. Runs through a WeManageIt agent in a guest are covered by planning checks and the package update tests, not end to end.

Live acceptance against a real cluster is tracked as PROXMOX-LIVE: discovery, and guest updates through the guest agent (form-encoded command arrays, VM.GuestAgent permissions on Proxmox VE 9) and through an agent in an LXC container, snapshots on LVM-thin, ZFS and Ceph, rollbacks of running guests, and restarts; vzdump to directory and Proxmox Backup Server storage in each mode, guest-agent freezing, verification and restores of virtual machines and containers.
