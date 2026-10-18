# Proxmox Backup Server

Proxmox Backup Server (PBS) is supported through the official **Proxmox Backup Server plugin** (`wemanageit.pbs`). Install it from **Integrations → Marketplace** (official catalog, plugin API 4); it then has its own page under **Integrations → Proxmox Backup Server**. Its documentation is in its [README](https://git.wehostit.org/wehostit_public/wemanageit-plugins/-/blob/main/plugins/pbs/README.md), and its source and tests are in [wemanageit-plugins](https://git.wehostit.org/wehostit_public/wemanageit-plugins/-/tree/main/plugins/pbs).

PBS stays authoritative for its datastores, retention (prune jobs), verification and garbage collection; WeManageIt never translates them into restic options. Proxmox VE's own backups to PBS storage (vzdump) are a separate feature of the Proxmox page, described in [PROXMOX.md](PROXMOX.md), and need no plugin.

## What the plugin does

- Several PBS servers, each a connection with an API token and, for a self-signed certificate, a pinned SHA-256 fingerprint; a server that only one of your servers can reach is reached through that server's agent.
- **Datastores**: capacity and PBS's forecast of when each is full, garbage collection, maintenance mode, removable datastores, usage and throughput charts, and namespaces.
- **Snapshots and groups**: verification, protection, notes, owners, forgetting, pruning with a dry run, the archives of a snapshot and, for file-level backups, browsing and downloading its files.
- **Jobs**: verify, prune, sync (pull and push) and garbage collection, with their last result and next run; run, create, change, pause and remove.
- **Tasks** and their logs, **remotes** and **traffic control**, **tape**, **users, tokens and permissions**, **notifications**, **certificates** and the **subscription**, and the **server**'s status, charts, services, updates, disks and system log.
- **Alerts** for failed jobs and backups, full or unavailable datastores and expiring certificates; PBS's own notifications through a webhook; **Plugin event** triggers; and Flow steps to run jobs, collect garbage, verify and read a datastore's space.

A connection only reads until **Allow changes** is turned on under its **Connection**; every change is recorded in Activity as `plugin.call`.

## Upgrading from the built-in integration

WeManageIt used to read PBS servers itself under **Backup & recovery → Proxmox Backup Server**. That page, the `/api/pbs` routes and the `pbs.save` and `pbs.delete` Activity entries are gone. Nothing is lost on upgrade:

1. **The saved servers are kept.** Upgrading leaves the `pbs_servers` table, with each server's address, token ID, encrypted secret, pinned fingerprint and last inventory, exactly as it was.
2. **WeManageIt says they are waiting.** While the table holds servers and the plugin is not installed, **Backup & recovery → Backups** shows how many servers wait for the plugin, with a link to install it. An old link to the Proxmox Backup Server page opens Backups there. `GET /api/plugins/legacy` reports the same.
3. **Installing the plugin carries them over.** The install step recreates each server as a connection under its old ID, with the same address, token, secret and fingerprint, and keeps its last inventory. The install's Execution, in **Executions** and **Activity**, lists each server and what happened to it. A secret that cannot be decrypted is left out, and the connection asks for it again.
4. **Carried-over connections only read**, as the built-in integration did, and their tokens keep their Audit role. To run jobs or change PBS from WeManageIt, turn on **Allow changes** and give the token a role that allows the change (such as DatastoreAdmin on `/datastore`).

Installing again leaves existing connections as they are, and nothing is deleted from the `pbs_servers` table, so a downgrade still finds it.

Scripts that called `/api/pbs` use the plugin's handlers instead, through `POST /api/plugins/wemanageit.pbs/call/<handler>` with `{"connection": "<connection ID>", "args": {…}}`: `datastores`, `snapshots`, `groups`, `verifyJobs`, `pruneJobs`, `syncJobs`, `gcJobs`, `tasks` and the others its manifest lists. The connection ID is the old server's ID.

## Verification

Core: `TestLegacyPBS` in `internal/modules/plugins` creates the former `pbs_servers` table with a server, checks that `GET /api/plugins/legacy` reports it waiting, installs a plugin with the PBS plugin's connection fields, and checks that the install step recreates the connection under its old ID with its secret and fingerprint, once, and that the report then shows it carried over. With `WMI_TEST_PBS_PLUGIN` set to the plugin's directory, the same test installs the real plugin. The web check `web/tests/backup-policies.mjs` covers the waiting notice on Backups.

Plugin: `tests/pbs_test.ts` in wemanageit-plugins runs every tab's handlers against a PBS stand-in. Real PBS servers are covered by PBS-LIVE in [FEATURE-CHECKLIST.md](FEATURE-CHECKLIST.md).
