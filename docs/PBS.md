# Proxmox Backup Server

**Backup & recovery → Proxmox Backup Server** connects Proxmox Backup Server (PBS) instances read-only, so their datastores, verification and jobs show beside WeManageIt's own restic repositories. WeManageIt never changes a PBS server: PBS's retention (prune jobs), verification and garbage collection stay authoritative, and are not translated into restic options.

## Connecting

Create an API token in PBS (**Configuration → Access Control → API Token**) and give it the **Audit** role on `/` (or on the datastores to show). Then **Add server** with:

- **Address**: the server's HTTPS address, such as `https://pbs.example.org:8007`.
- **API token ID**: `user@realm!name`, and its **secret**, which is write-only: it is encrypted, never shown again, and an empty secret on edit keeps the saved one.
- **Certificate fingerprint** (optional): the SHA-256 fingerprint PBS shows on its dashboard, for a self-signed certificate. With it set, only that certificate is trusted; a different certificate is refused.

**Read now** reads the server and keeps what it read until the next read.

## What it shows

- **Datastores**: used, total and available space; garbage collection's pending space (what PBS would reclaim on its next run, as PBS reports it) and what its last run removed; maintenance mode.
- **Backup groups** in each namespace (up to 50 per datastore): snapshot count and size, the last backup, how many snapshots PBS verified as OK, failed or never verified, and how many are protected from pruning.
- **PBS jobs**: verify, prune and sync jobs with their datastore, schedule, sync remote, last result and next run.

A token without access to part of the server still reads the rest; the paths it may not read are listed, so missing information is never mistaken for an empty datastore.

## API

| Method | Path | |
| --- | --- | --- |
| GET, POST | `/api/pbs` | List; add (`name`, `url`, `tokenId`, `tokenSecret`, `fingerprint`) |
| PUT, DELETE | `/api/pbs/{id}` | Change (current `version`); remove from WeManageIt only |
| POST | `/api/pbs/{id}/discover` | Read the server now |
| GET | `/api/pbs/{id}/inventory` | The last read; 404 before the first |

All are for administrators. Saving and removing are recorded in Activity (`pbs.save`, `pbs.delete`).

## Verification

`TestProxmoxBackupServer` reads a PBS API stand-in through a scoped token and a pinned certificate: datastores, capacity, garbage collection, namespaces, groups with verification and protection, jobs, the paths the token may not read, that no request changes anything, and that a different certificate is refused. Real PBS servers are covered by PBS-LIVE.
