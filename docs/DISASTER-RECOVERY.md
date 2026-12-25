# Disaster recovery

This runbook rebuilds WeManageIt after losing Core, a managed server, a repository, or all of Core's own backups. Read it before you need it, keep a copy outside WeManageIt, and rehearse it (see [Drills](#drills)).

## What to keep, and where

| What | Where it lives | Why you need it | Keep a copy |
|---|---|---|---|
| **Database snapshots** | PostgreSQL; snapshots in `$DATA_DIR/backups` (`/data/backups` in the image) | Users, sessions, servers, stacks, policies, catalog, audit, and every stored secret (encrypted) | Off the Core host: download them (**Backup & Recovery → Backups → Core Database**, or `wmi backups download latest`) or copy the directory to other storage |
| **`master.key`** | `$DATA_DIR/master.key`, or the file `MASTER_KEY_FILE` names | Decrypts every secret in the database: repository passwords, registry and Git credentials, the **agent CA key** and **task key**, HTTPS keys, webhook addresses and other stored secrets | Somewhere separate from the snapshots (a password manager or sealed escrow). Snapshots without it cannot be decrypted; it without snapshots is useless. Keep the one of the time of each snapshot ([The master key](MASTER-KEY.md)) |
| **Repository passwords** | In each restic repository (as keys) and encrypted in Core | Opening backups without Core | Reveal each one for recovery (**Backups → Repositories**, the repository's **Keys** → **Reveal for Recovery**) and keep it with `master.key`, or use passwords you brought and already keep |
| **Repository storage credentials** | Repository variables in Core | Reaching S3, SFTP, rclone and REST storage without Core | With the repository passwords |
| **Agent identities** | `/var/lib/wemanageit-agent/identity.json` on each server (`agent-identity` volume for the container agent) | Reattaching servers without new onboarding keys | The server's own backups; never copy one to another host |
| **Core's address and HTTPS certificate** | Your DNS and reverse proxy | Agents' identities are bound to Core's address; agents trust its certificate (or the `-ca` file) | Your infrastructure records |

Observe's metrics, logs and traces are not in the snapshots: they live in their own schema (`<schema>_telemetry`) or in add-on engines, and a restored Core starts them empty ([Database backup and restore](BACKUPS.md#snapshots)).

The agent identity CA (which signs agents' certificates) is in the database, encrypted with `master.key`: restoring both restores it, and existing agents keep working.

## Scenarios

### Core's host is lost; the database survives

1. Install Core on a new host (see [README](../README.md)) with the same `DATABASE_URL` and the saved `master.key` in its data directory.
2. Serve it at the **same address** with a certificate agents trust.
3. Start Core. Agents reconnect on their own within a minute; check **Infrastructure → Servers**.

### Core and its database are lost

1. Install Core with an **empty** PostgreSQL database, and put the saved `master.key` in its data directory **before the first start**. The PostgreSQL needs `max_locks_per_transaction` of 256 or more for the restore; the shipped `compose.yaml`, Swarm stack and Kubernetes manifests set it ([Restoring](BACKUPS.md#restoring)).
2. Restore the latest snapshot while Core is stopped:

   ```sh
   cp wemanageit-YYYYMMDD-HHMMSS.sql.gz /data/backups/      # or pass a path
   docker compose run --rm --entrypoint wmi app admin database restore --latest --yes
   docker compose up -d app
   ```

   A snapshot from an older version is fine: Core applies newer migrations on start.
3. Serve Core at the **same address** with a trusted certificate. Sign in with an account from the snapshot (sessions from before the snapshot still work until they expire).
4. Check: **Servers** shows the agents online again (they reattach with their identities), a backup policy's **Back up now** succeeds (the restored `master.key` opens the stored repository passwords), and **Executions** shows the history up to the snapshot.
5. Work done after the snapshot is not in it. Import repositories' snapshots taken since (**Backups → Repositories**, the repository's **Import history** → **Import Snapshots**) so the catalog is complete, and redo configuration changes.

**If Core's address must change**, agents cannot reattach: their identities are bound to the old address. On each server, stop the agent, move its identity file aside, and enrol it again with a new onboarding key under a new name. Then reassign stacks, policies and other targets to the new server, and remove the old one.

### `master.key` is lost

The database can be restored, but nothing encrypted in it can be read:

- Agents cannot be verified (the CA key is unreadable): re-enrol every server with new onboarding keys.
- Re-enter every repository password (from your recovery copies) and storage credential, registry and Git credentials, webhook addresses and the other secrets Core stored.
- Repositories themselves are unaffected: their passwords are their own.

Prefer restoring a `master.key` copy whenever one exists.

### A managed server is lost

1. Prepare a replacement server and enrol its agent with backups on (`-backups`), and Docker if it runs containers.
2. Restore the lost server's data onto it: **Backups → Repositories**, the repository's **Restore from**, choose the replacement as the server, the snapshot (`latest` or one from **Backups → Snapshots**), the directory and an empty target directory. For volumes, recreate the containers first, then restore into the volumes (see [Restoring volumes](BACKUP-POLICIES.md#volumes-and-paths-containers-use)).
3. Recreate its stacks on the replacement from their saved definitions in **Infrastructure → Compose Stacks** (**Move** needs the old server reachable, so it does not apply), point its backup policies at the replacement, and remove the lost server.

### A machine must be rebuilt from bare metal

With a [machine image](BACKUP-POLICIES.md#machine-sources) of the server (a machine source with `-machine-backups`):

1. **Backups → Recovery → Recovery Media**: create a recovery command.
2. Boot the machine, its replacement or a new virtual machine from a live Linux (Debian Live, an Ubuntu live session, SystemRescue; USB, ISO or netboot with the iPXE script) and run the command as root. It enrols as a server tagged `recovery`, waiting for approval: approve it in **Servers** by typing at least the first 8 characters of the fingerprint the agent prints on the console. Until then it gets no restore secrets.
3. **Restore…** on the machine in Recovery: choose the point (or a time), the recovery server, and which of its disks each of the machine's disks goes onto. Review the disks it erases and the steps, type the host name, and follow the restore.
4. Remove the recovery media and start the machine from its disk. Restored at the same Core address with its identity, it reconnects as the same server; choose *Enrol as a new server* when the original still runs.

### A container must come back elsewhere

With a [container source](BACKUP-POLICIES.md#container-sources), **Restore…** in Recovery recreates the container with its configuration, data and image on any server with the agent: alongside under a new name, or in place of the original (kept, renamed).

### A repository is lost or damaged

- Policies with several repositories keep working from the others; restore from another one.
- For damage, **Check integrity** names the damaged packs and the repair steps (`restic repair index`, `restic repair packs`). Repair with restic from any server, then check again.
- Append-only or object-locked storage protects against deletion by a compromised server; keep at least one repository like that.

### Core and all its backups are lost

Backups are still readable with restic alone, given the repository password and storage credentials you kept:

```sh
export RESTIC_REPOSITORY=s3:https://s3.amazonaws.com/bucket/server-01
export RESTIC_PASSWORD='the repository password'      # plus storage credentials
restic snapshots --tag wmi:policy:<policy ID>         # or --host <server name>
restic restore latest --target /restore --tag wmi:policy:<policy ID>
```

Snapshots carry the server's name as host and `wmi:policy:`, `wmi:source:` and `wmi:volume:` tags ([Restoring with restic](BACKUP-POLICIES.md#restoring-with-restic)). Then install a new Core, enrol servers again and add the repositories back (**Import history** rebuilds the catalog).

## Drills

Rehearse at least every quarter, and after upgrades:

1. **Core rebuild**: restore the latest database snapshot and `master.key` into a scratch PostgreSQL database and data directory, start a Core on another address with `wmi admin database restore`, sign in, and check servers, policies and the catalog are there (agents stay with production; only the address check is skipped).
2. **Repository without Core**: with only your recovery copy of a repository's password and credentials, list snapshots and restore a directory with restic.
3. **Lost server**: restore a server's latest snapshot onto another server into an empty directory and compare it with the original.
4. **Bare metal**: restore a machine image onto a scratch virtual machine booted from recovery media, start it, and check its services; run container restore tests from Recovery.
5. **Restore tests**: keep scheduled [restore tests](BACKUP-POLICIES.md#restore-tests) on, so verified copies exist before you need them.

Record each drill's date, what was restored, how long it took, and what was missing, and fix the gaps.

## How this runbook is tested

`internal/server` `TestDisasterRecoveryDrill` runs the main path end to end with real restic and a real agent: it backs up a server, snapshots Core's database and keeps `master.key`, discards Core, restores the snapshot into a new database with the same `master.key` and a new data directory at the same address, and checks that the agent reattaches with its identity, that a backup runs with the stored repository password, that a replacement server enrols and restores the lost server's files, and that restic alone opens the repository with its password. `TestBackupKeyRotation` covers revealing a repository password for recovery. The `wmi admin database` commands use the same snapshot and restore code ([BACKUPS.md](BACKUPS.md)).

Not covered by automated tests: real DNS and certificate changes, production-sized databases, cloud storage backends, and re-enrolling a fleet after a lost `master.key`. These are part of `BACKUP-LIVE` and `BK-LIVE` acceptance.
