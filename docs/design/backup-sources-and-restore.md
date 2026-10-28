# Backup sources and restore: files, containers, whole machines

> **Status:** Built (v1.17.2, merged in !108). Live acceptance on real hardware is still open (`MACHINE-LIVE`, `CONTAINER-RESTORE-LIVE`). User docs: [Containers and whole machines](../BACKUP-POLICIES.md#containers-and-whole-machines).

Status: implemented in phases (agent capture, Core orchestration and API, UI). Live acceptance on real hardware is tracked as `MACHINE-LIVE` and `CONTAINER-RESTORE-LIVE`.

This extends [backup policies](../BACKUP-POLICIES.md), which already back up paths, Docker volumes and command output with restic, restore files into a directory or back in place through reviewed plans, and test restores. It adds two source kinds, **container** and **machine**, and the restore workflows that go with them. It does not build on Proxmox Backup Server: PBS moves out of Core into a plugin, and nothing here depends on it.

## Goals

| Protect | Capture | Restore |
|---|---|---|
| Files and directories | restic snapshot of paths (exists) | File-level restore into a directory or in place (exists), at any point in time |
| A container | Its volumes and bind mounts, its configuration (`docker inspect`), its Compose project files and labels, optionally its image, app-consistent through exec hooks, a brief pause, or a stop | Recreate it on the same server (replacing or alongside) or on another server, with its data |
| A whole machine (VPS, server, bare metal) | Filesystem-level image of every local filesystem plus the disk layout, or a block-level image of whole disks | Bare-metal restore onto the same or new hardware from a recovery environment (live ISO or netboot); hypervisor snapshot path for virtual machines |
| Every kind | — | Point-in-time choice, a reviewed plan before anything is written, typed confirmation for destructive restores, live progress, and restore tests that prove the copy works |

Non-goals: Windows machine images (Windows servers keep file-level backups through backup mounts), ZFS and Btrfs subvolume layouts and software RAID in machine images (the plan refuses them, naming why), and continuous data protection (point in time means a snapshot, not a journal).

## One engine, one repository model

Everything stays restic, run by the server's agent, so the properties policies already have carry over unchanged:

- **Deduplicated and incremental**: content-defined chunking deduplicates files, volumes, image tarballs and raw disk images alike. A block image of a 100 GB disk that changed 2 GB stores about 2 GB.
- **Encrypted at rest** before it leaves the server (AES-256 in restic's repository format, keyed by the repository password). Core never sees plaintext; it keeps the repository password encrypted with `master.key`. Key rotation, reveal-for-recovery and `restic` alone for recovery work as before.
- **Repository targets**: every repository kind (local directory, S3-compatible, SFTP, REST/append-only, rclone, any restic URL), multiple repositories per policy for 3-2-1, replication, append-only and object-lock storage.
- **Retention** is the policy's: `restic forget --group-by host,paths` per source, holds, preview. A container's capture tag groups its data and image snapshots so retention never keeps one without the other (see below).
- **Scheduling** is the policy's schedule (a managed Procedure and Schedule), Procedure steps, the backup gate and health check pings. A container or machine source is just another source in a policy.

Why not kopia: restic is already shipped in the agent image and archives, every existing feature (keys, holds, catalog, browse, download, restore tests) speaks it, and its repository format is stable and documented. A second engine would double the surface for no new property.

## Source: files and directories

Unchanged (`kind: path`). Restore adds the **point-in-time** picker (below). File-level restore of container and machine snapshots uses the same browse, download and reviewed-restore code, because they are ordinary restic snapshots with ordinary paths.

## Source: container

```json
{"name": "db", "kind": "container", "container": "postgres-1",
 "consistency": "exec", "preExec": ["pg_dumpall", "-U", "postgres", "-f", "/var/lib/postgresql/data/dump.sql"],
 "postExec": ["rm", "-f", "/var/lib/postgresql/data/dump.sql"], "includeImage": false}
```

### What the agent captures

When the backup runs, the agent asks Docker for the container (`GET /containers/{name}/json`) and builds one **capture**:

1. **Manifest** (`container.json`): the full inspect document, the image reference, image ID and repository digests, every mount (type, volume name and driver, source on the host, destination in the container, read-only), the Compose project, service, working directory and config files from its `com.docker.compose.*` labels, the networks, the consistency used, and a capture ID. Written to a private staging directory beside the agent identity (`backup-staging/<policy>/<source>/`) and backed up with the data.
2. **Compose files**: each config file and the project's `.env`, copied into the staging directory when the agent can read them.
3. **Data**: each volume's data directory and each bind mount's source, as the agent sees them (through backup mounts). `tmpfs` mounts are not data. A mount the agent cannot read is reported as skipped, and the run is partial.
4. **Image** (optional, `includeImage`): `GET /images/{id}/get` streamed into restic's stdin as `/<container>.image.tar`, a separate snapshot, never staged on disk. Useful for images built locally or from registries that may disappear; otherwise the restore pulls the recorded digest.

The data and manifest go into **one snapshot**, so a point in time is consistent between configuration and data. Tags: `wmi:policy:`, `wmi:source:`, `wmi:container:<name>`, `wmi:capture:<id>`, `wmi:part:data` (or `wmi:part:image`) and `wmi:manifest:<path of container.json in the snapshot>`. Core reads the manifest's location from the tag without listing the snapshot, and `restic dump` reads it without restoring.

### Consistency

| Mode | What happens | Consistency | Downtime |
|---|---|---|---|
| `none` | Copy while it runs | Crash-consistent at best; fine for static content | None |
| `exec` | Run `preExec` **inside** the container (Docker exec) before the copy, `postExec` after, e.g. `pg_dumpall` to a file on a volume, `redis-cli SAVE`, `mysqldump --single-transaction` | Application-consistent for what the command dumps | None |
| `pause` | Docker pause (cgroup freezer) for the data copy only, unpaused right after, even when the copy fails or is canceled | Crash-consistent snapshot with no writes during the copy | The copy's duration (seconds for small volumes; dedup keeps it short) |
| `stop` | Stop (30 s grace) for the data copy, start again only if it was running | Fully consistent | The copy's duration plus restart |

Exec hooks need `-backup-commands` on the agent, like command sources. Their output is redacted like every other hook. A failing `preExec` stops that source (nothing is copied, the container is left as it was); `postExec` always runs. Policy-level pre/post hooks still run around the whole policy. Unpause and start use a context that survives cancellation, so a canceled backup never leaves a container paused or stopped.

## Source: machine

```json
{"name": "root", "kind": "machine", "mode": "filesystem"}
{"name": "disks", "kind": "machine", "mode": "block", "devices": ["/dev/vda"], "snapshot": "lvm"}
```

Machine sources need the agent flag **`-machine-backups`** (separate from `-backups`, because it reads every file on the server, including secrets) and the agent running as root on the host (the systemd service, or a container with `-host-root /host` and the host's `/` mounted read-only).

### Filesystem mode (default)

The agent reads the mount table and backs up every **local** filesystem (ext2/3/4, XFS, Btrfs as a plain filesystem, F2FS, vfat for the EFI system partition), one file system at a time (`--one-file-system`), skipping network and pseudo file systems (`proc`, `sysfs`, `tmpfs`, `devtmpfs`, `overlay`, `nfs`, `cifs`, `fuse.*`, …), and these always: `/proc`, `/sys`, `/dev`, `/run`, `/tmp`, `/var/tmp`, `/var/cache/apt/archives`, `/var/lib/docker/overlay2`, swap files, the restic cache and the agent's staging directory. The policy's exclusions apply too.

Alongside, the **layout manifest** (`machine.json`) records what a bare-metal restore needs to rebuild the disks:

- disks (`lsblk -J -b`): name, size, model, serial, partitions, file system types, UUIDs, labels, mount points;
- each disk's partition table (`sfdisk --json`), GPT or MBR;
- LVM physical volumes, volume groups and logical volumes (`vgcfgbackup` text per group);
- `/etc/fstab`, the boot mode (UEFI when `/sys/firmware/efi` exists, else BIOS), the bootloader (GRUB, systemd-boot), the kernel, `os-release`, the hostname and network configuration files.

Layouts using mdraid, ZFS, LUKS-encrypted volumes or Btrfs subvolumes are recorded but marked **unsupported for bare-metal**: their files still restore file by file, and the machine plan refuses with the reason.

### Block mode

Each listed device is streamed to restic's stdin (`/dev/vda` saved as `/dev/vda.img`). Deduplication keeps repeat images small. Consistency:

- `snapshot: lvm`: for logical volumes, the agent creates an LVM snapshot (`lvcreate -s -L 10%ORIGIN`), streams the snapshot, removes it (always, even on failure);
- `snapshot: none`: the live device is read; the result is crash-consistent and the run says so. Use it for disks that are idle or unmounted, or prefer filesystem mode.

Freezing the root file system (`fsfreeze`) is not offered: the agent itself writes to it and would deadlock.

### Hypervisor path for virtual machines

For a server that is a Proxmox VE guest, the hypervisor can image it better than the guest can: a vzdump snapshot backup, application-consistent with the QEMU guest agent. WeManageIt already does that on the **Proxmox** page (back up, verify into a temporary guest, restore as a new guest or over a stopped original). The Recovery page points to that path next to the restic machine image; matching a server to its guest automatically (by name or MAC address) is a follow-up. Nothing here goes through PBS in Core; vzdump writes to any Proxmox backup storage the cluster has.

## Restore workflows

Every restore follows the same shape: **choose what → choose when (point in time) → choose where → review a dry-run plan → confirm → watch progress**. Plans are made on the target server by its agent without writing anything, stored for an hour, and run only with their digest; running plans again first and stops if anything changed (the existing reviewed-restore rule). All restores are administrator-only and audited.

### Point in time

A point in time is a snapshot. The wizard shows a timeline of the item's recovery points (from the catalog, across every repository of its policies), with each one's repository, size, whether it is held, and its last restore test. Choosing a time picks the newest point at or before it; choosing a point picks it exactly. `GET /api/backup-recovery/timeline?kind=…&target=…&at=…` answers the same.

### File-level restore

Unchanged reviewed restores, now reachable from container and machine points too (browse a machine image and restore `/etc/nginx`, or one file of a volume).

### Container restore: same server or another

Input: the capture (snapshot), the target server, a **name** (default: the original), and a **mode**:

| Mode | On the target server |
|---|---|
| `alongside` (default) | Creates the container under a new name with **new** volumes (`<volume>-restored-<short id>`) and bind data under a directory you choose; the original keeps running |
| `replace` (same server only) | Stops the original, renames it `<name>-replaced-<time>` (kept, never deleted), restores its volumes into new volumes, and creates the restored container under the original name. Typed confirmation of the container name |

The agent's dry run reports, before anything changes:

- the image: present, restorable from the image snapshot, or to be pulled by digest; and whether the server's architecture matches;
- each volume: the new volume name, and refusal if it exists and is not empty;
- each bind mount: where its data goes (a new directory, empty or missing; original bind paths are never overwritten);
- networks: joined when they exist, created (bridge) when they do not;
- conflicts: the name in use, published ports in use on the target, devices or host paths that do not exist there;
- the bytes and files to restore.

Running it: pull or load the image, create volumes and restore their data (`restic restore <snap>:<path>`), restore bind data, recreate networks, create the container from the manifest with mounts rewritten, and start it if asked. Each step is reported; a failure stops and lists what was created so it can be removed. Compose labels are kept, so `docker compose` still recognizes the service; the Compose files are restored next to the bind data for redeploying the whole project instead.

### Bare-metal restore

1. **Recovery environment.** Boot the machine (or a replacement, or a new VM) from any live Linux, such as Debian Live, Ubuntu Desktop's live session or SystemRescue, from an ISO, USB or netboot. **Recovery → Recovery media** generates a one-time command (an onboarding key valid for hours) that downloads the agent from Core and runs it in **recovery mode** in the live system's memory: `curl -fsSL https://core/agent/v1/install.sh | sh -s -- --method recovery --core … --key …`. It installs restic from the live system's package manager when missing. For netboot, the same page gives an iPXE script that boots a live kernel and initrd from URLs you set, with the command in the kernel command line for an unattended start. The recovery agent enrols as a server tagged `recovery`, allows machine restores only, and shows the disks it sees.
2. **Plan.** Choose the machine image and point in time, the recovery server, and map each original disk to a target disk (each must be at least as large; the plan proposes a mapping by size and order). The dry run lists every disk that will be **erased**, with its model, serial, size and current partitions; the partition tables to write; the file systems to create with their original UUIDs and labels (so `/etc/fstab` and the bootloader keep working); LVM groups to recreate; the data to restore; and the bootloader steps. Unsupported layouts stop here with why.
3. **Confirm** by typing the original hostname. Disks that hold a mounted file system in the recovery environment are refused.
4. **Run.** Partition (`sfdisk`), recreate LVM (`pvcreate --uuid`, `vgcfgrestore`), make file systems with their UUIDs (`mkfs.ext4 -U`, `mkfs.xfs -m uuid=`, `mkfs.vfat -i`, `mkswap -U`), mount them under `/mnt/wmi-target` in mount-point order, restore each file system from the snapshot, recreate the excluded directories, bind `/dev`, `/proc`, `/sys` and `/run`, and in a chroot reinstall the bootloader (`grub-install` and `update-grub`/`grub2-mkconfig`, or `bootctl install`) and regenerate the initramfs. Unmount, report, and the machine is ready to reboot from its disk.
5. Block images restore by writing each image to its mapped disk (`restic dump … > /dev/sdX`), after the same review and confirmation.

The original server's identity file is restored with the machine, so a restore onto the same machine at the same Core address brings its agent back as the same server. Onto **new** hardware alongside the original, delete `/var/lib/wemanageit-agent/identity.json` in the plan's option *Enrol as a new server* so two machines never share an identity.

### Restore tests and verification

- **Files**: the existing restore tests (restore to a private directory, `--verify`, read back, digest, checks).
- **Containers** (`container-test`): the agent restores the capture into **temporary** volumes, creates the container under a temporary name with **no network** and no published ports, starts it, and passes when it stays running for the test window and, when the image defines a health check, reports healthy. Then it removes the container and the temporary volumes, whatever happened. The result is recorded as a restore test with its evidence.
- **Machines** (`machine-test`): restores the image into a private directory and checks it is bootable: a kernel and initramfs under `/boot`, the bootloader configuration, `/etc/fstab` entries matching the manifest's UUIDs, and the manifest's layout supported for bare metal. A real boot test needs a VM: on Proxmox, the hypervisor path's **Verify**.

Scheduled tests use the existing *Test restoring a backup policy's latest snapshot* Procedure step, which restores and reads back the files of any snapshot, container and machine captures included; a Procedure step for container and machine tests is a follow-up.

## Safety checks, in one place

- Agent flags gate capability: `-backups`, `-backup-commands` (exec hooks), `-machine-backups` (machine sources), `-recovery` (machine restores, only in a recovery environment; a normal agent refuses them).
- Nothing destructive happens without a stored plan, its digest and, for replace and bare-metal, a typed confirmation; plans expire after an hour and re-plan before running.
- Containers are never deleted by a restore: replace renames the original and keeps it.
- Volumes and directories written by a restore must be new or empty.
- Bare-metal refuses disks smaller than the original, disks with mounted file systems, and unsupported layouts.
- Pause and stop are always undone, even on cancellation.
- Every restore and test is an execution with live output, cancellation, audit and the repository queue (one at a time per repository).

## API (summary)

| Method | Path | |
|---|---|---|
| GET | `/api/backup-recovery/items` | Protected containers and machines, with their latest points |
| GET | `/api/backup-recovery/timeline` | Recovery points of one item, optionally the one at a time |
| GET | `/api/backup-snapshots/{id}/manifest` | A container or machine snapshot's manifest |
| POST | `/api/backup-recovery/container/plan` | Plan a container restore (dry run on the target) |
| POST | `/api/backup-recovery/machine/plan` | Plan a bare-metal restore on a recovery server |
| GET / POST | `/api/backup-restores/{id}`, `/api/backup-restores/{id}/run` | Review and run any plan (existing endpoints; plans now have a kind) |
| POST | `/api/backup-snapshots/{id}/container-test`, `/machine-test` | Restore tests for containers and machines |
| POST | `/api/agents/install` (method `recovery`) | A recovery-mode command with a one-time onboarding key, and the iPXE script |
| GET | `/api/backup-recovery/disks` | The disks a recovery server sees, for the mapping |

## Phases

1. **Agent**: protocol types; container capture (manifest, compose files, data, image, consistency, exec); machine capture (filesystem and block, layout manifest, LVM snapshots); container restore with dry run; container restore test; machine restore planning and execution in recovery mode; machine test. Commands that touch disks go through a runner tests replace.
2. **Core**: source validation; catalog understanding of the new tags; recovery items and points; manifest reads; container and machine plans on the existing plan table (with a kind); tests; recovery media command; `openapi.json`.
3. **UI**: source editors for container and machine; a **Recovery** section (protected items, recovery media); the restore wizard (what, when, where, review, confirm, progress) as self-contained components in `web/src/modules/backups/recovery/`.

## Verification status

- Agent: container capture, restore and test, machine layout, bare-metal plan and rebuild, with real restic where available (`internal/agent`); the restic-backed cases run in CI.
- Core: recovery API end to end with an enrolled agent and restic (`internal/server` `TestBackupContainerRecovery`, `TestBackupMachineRecovery`); they need restic and PostgreSQL, so they run in CI.
- UI: `web/tests/recovery.mjs` against the real server, with agent answers as fixtures.
- Not yet: real disks, bootloaders, live media and engines (`MACHINE-LIVE`, `CONTAINER-RESTORE-LIVE`).
