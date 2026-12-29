# Installing WeRecoverIt

WeRecoverIt is the Backup edition of WeManageIt: backup policies, repositories, snapshots and restores of your servers' files, Docker volumes, containers, databases and whole machines, as an app of its own. It is the same Core as the full WeManageIt, started as the `backup` edition ([Editions](EDITIONS.md)), so it has the same sign-in, users and security, audit trail, alerts and notification channels, executions, Procedures and Schedules, in-app upgrades and database snapshots. It runs with Docker Compose: Core, its PostgreSQL database, and an agent on every Server you back up.

Backups run only on agents. WeRecoverIt plans them, schedules them and keeps the catalog of snapshots; each Server's agent runs [restic](https://restic.net), so data is encrypted on the Server before it leaves, and a repository can be restored with restic and its password alone, without WeRecoverIt. A WeRecoverIt without an enrolled agent has nothing to back up but its own database.

## What You Need

- A Linux host with Docker Engine and the Compose plugin, for WeRecoverIt.
- Access to `registry.wehostit.org`, the public registry of WeManageIt's images. It needs no login. The Compose file reads the registry from `WMI_REGISTRY`; its default is a placeholder that does not resolve, so set it as below.
- Port 9387 open to the people who use WeRecoverIt and to the agents on your Servers. Agents connect out to WeRecoverIt over HTTPS; no port needs to be open on the Servers.
- Somewhere to keep backups: a directory or disk on a Server, an S3-compatible bucket, an SFTP server, a restic REST server, or anything rclone reaches ([Repositories](BACKUP-POLICIES.md#repositories)). Keep at least one copy away from the Servers it protects.

## Install

1. In a directory of its own on the host, download `compose.backup.yaml` from the [public GitHub repository](https://github.com/WeHostIt-org/WeManageIt):

   ```sh
   curl -fLO https://raw.githubusercontent.com/WeHostIt-org/WeManageIt/main/compose.backup.yaml
   ```

2. Next to it, create a `.env` file with the registry, and the version if you do not want `latest`:

   ```
   WMI_REGISTRY=registry.wehostit.org/wehostit_staff/wemanageit
   WMI_TAG=latest
   ```

   If you keep a copy of the images in a registry of your own, name that one. When the image names in your registry start with a prefix (`<registry>/wemanageit-server` instead of `<registry>/server`), also set `WMI_IMAGE_PREFIX`, here to `wemanageit-`. Pin a version (such as `1.30.0`) to upgrade by hand; `latest` can be upgraded in the app.
3. Create the database password, readable only by root:

   ```
   mkdir -p .secrets
   openssl rand -base64 32 > .secrets/db_password
   chmod 600 .secrets/db_password
   ```

4. Start it:

   ```
   docker compose -f compose.backup.yaml up -d
   ```

5. Open `https://<host>:9387`. WeRecoverIt serves HTTPS with a certificate from its own authority; set `TLS_HOSTNAMES` (the names and addresses people and agents use) or `TLS_ACME_DOMAINS` in `.env` as in [TLS](TLS.md). Set Up WeRecoverIt asks for the setup token from the log:

   ```
   docker compose -f compose.backup.yaml logs app | grep "setup token"
   ```

   and creates the first administrator.

WeRecoverIt opens on Backups. Settings → About says which app this is and what it runs. Before you go on, copy `master.key` out of the `app-data` volume to somewhere safe: without it, the repository passwords WeRecoverIt stores cannot be read ([Backup administration](BACKUP-ADMINISTRATION.md)).

## What the Compose File Runs

| Service | What it is |
|---|---|
| `app` | WeRecoverIt: the `werecoverit` image, on port 9387. It has no access to the host's Docker engine unless you add `compose.docker.yaml` ([below](#other-machines-and-the-docker-engine)), which only in-app upgrades need. Backups never use it. |
| `db` | PostgreSQL 18 with pgvector, the same image as the full WeManageIt's, reached only through a Unix socket. It holds the settings, users, policies, the repositories' encrypted passwords and the snapshot catalog; the backups themselves stay in the repositories. |
| `agent` | Only with `--profile agent`: the agent for this host, from the same `agent` image as every edition, with backups turned on. See [Enrol Agents](#enrol-agents). |

Unlike the full WeManageIt's `compose.yaml`, there is no bundled runner and no file-sharing port: WeRecoverIt runs neither. The `werecoverit` image does not carry restic: agents do.

### Other machines and the Docker engine

Only this host can open port 9387 until `.env` says otherwise:

```sh
WMI_BIND=192.0.2.10                                # this host's address, or 0.0.0.0 for all of them
COMPOSE_FILE=compose.backup.yaml:compose.docker.yaml   # only to give it this host's Docker engine
```

The second line is as much as root on this host, for everyone who administers it. `compose.docker.yaml` says what it does. With `COMPOSE_FILE` set, leave `-f compose.backup.yaml` out of the commands here.

## Enrol Agents

Every Server you back up needs the WeManageIt agent, started with `-backups`, at the same version as WeRecoverIt. Agents are listed under **Servers**, where administrators create onboarding keys and approve new Servers.

### This Host

The Compose file has an agent for the host WeRecoverIt runs on:

1. In WeRecoverIt, open **Servers** and choose **Create Onboarding Key**. Save the key, which is shown once:

   ```
   mkdir -p .secrets/agent
   nano .secrets/agent/enrollment.key   # paste the key
   chmod 600 .secrets/agent/enrollment.key
   ```

2. Open **Settings → Security → HTTPS Certificate** and copy the authority's SHA-256 fingerprint into `.env`, so the agent trusts WeRecoverIt's own certificate:

   ```
   WMI_CA_FINGERPRINT=AB:CD:...
   ```

   With a publicly trusted certificate (`TLS_ACME_DOMAINS`), leave it out.
3. Choose what the agent may back up. It reaches only its backup mounts: by default `/srv` (as `BACKUP_DATA_DIR`, writable, so restores into a directory work there) and the Docker volumes (read-only). Set `BACKUP_DATA_DIR` in `.env` for another directory, and `AGENT_NAME` for the name the Server is listed under (`backup-host` by default).
4. Start it:

   ```
   docker compose -f compose.backup.yaml --profile agent up -d
   ```

5. The Server appears under **Servers**, waiting for approval: check the fingerprint it printed in its log (`docker compose -f compose.backup.yaml logs agent`) and choose **Approve**.

Backing up through hooks and command sources (such as database dumps) needs `-backup-commands` as well: uncomment it in the Compose file. Machine images need the agent installed on the host itself ([Machine sources](BACKUP-POLICIES.md#machine-sources)).

### Other Servers

On each other Server, create an onboarding key the same way, then either:

- run the agent in Docker with `compose.agent.yaml` ([Agent setup](AGENT-SETUP.md#docker-container)): set its `image:` line to `<your registry>/agent:<the same version as WeRecoverIt>`, `-core=` to WeRecoverIt's address, uncomment `-backups`, and mount what policies read ([Backup mounts](BACKUP-POLICIES.md#backup-mounts)); or
- install it on the host with the one-line command from **Add Environment** with backups turned on, or from the platform archive, which includes restic and rclone ([Agent setup](AGENT-SETUP.md), [Backup administration](BACKUP-ADMINISTRATION.md)).

**Change Agent Options** on a Server's card or page writes the command that turns backups, backup commands or machine images on later. Keep agents at WeRecoverIt's version; **Settings → Updates & Platform → Versions** upgrades them after WeRecoverIt.

## Repositories and Policies

Under **Backups**:

1. **Repositories → Add Repository**: where backups go, with the repository password restic encrypts it with. Keep a copy of that password outside WeRecoverIt; restoring needs it. **Test** opens the repository from a Server before you rely on it.
2. **Policies → Add Policy**: a Server, what to back up from it (paths, Docker volumes, containers, command output or the whole machine), the repositories to save to in order, retention and a schedule.
3. **Overview** and **Coverage** show whether everything is protected, what is stale and what has never been restore-tested.

A policy's schedule is an ordinary Procedure and Schedule that the policy manages. Under **Procedures**, WeRecoverIt offers the backup steps (run a policy, test restoring its latest snapshot, check or copy a repository) and the Core database backup, so you can chain them, for example a nightly backup followed by a restore test. [Backup policies](BACKUP-POLICIES.md) describes every option.

## Servers

**Servers** in WeRecoverIt is about each Server's protection, not what runs on it. Each card shows two badges: the connection (**Online**, **Offline**, **Asleep**, **Waiting for approval**, **Revoked** or **Can't verify Core**) and the backups:

| Badge | Meaning |
| --- | --- |
| **Protected** | The newest run of its policies succeeded, within the last 48 hours. |
| **Backing Up** | A run is under way. |
| **Backup Overdue** | No successful run in the last 48 hours, such as a Server that has been offline. |
| **Backup Partly Failed** | The newest run saved some sources or repositories, not all. |
| **Backup Failed** | The newest run failed or was interrupted. |
| **Not Backed Up Yet** | Policies back it up, but none has run yet. |
| **Not Backed Up** | No enabled policy backs it up. |

Below its connection (connection mode, last connected, certificate expiry, how it reaches WeRecoverIt, what it trusts, and any trust problem), the card's **Backups** block shows the last backup and how it went, the last success when that run failed, the next scheduled backup (or *Waiting for the Server to connect* while it is offline), how many enabled policies back it up and its recovery points. The fleet summary counts the Servers whose last backup failed under **Backup Failing**.

A card's actions are, in order: **Approve** (new Servers) or **Back Up Now** (online Servers that a policy backs up: it runs every enabled policy of the Server, as each policy's own Back Up Now does), **View Failure** (the failed run's output), Edit, **Change Agent Options**, **Wake** (async Servers that are asleep or offline) and **Revoke**. Choose a Server's name to open its page:

- **Backup Summary**: last backup, last success, next backup and the number of recovery points; when the last backup failed, why, with **View Failure** and **Open Repository**.
- **Recovery Points**: the 20 newest, with their policy, repository and size; **Restore** restores one into a directory on a Server, as on the Snapshots tab.
- **Policies Covering This Server**: each policy with what it backs up, its schedule, what it keeps and where, and how its last run went. **Add to a Policy** opens **Backups → Policies**.
- **Agent Options**: whether the agent runs with Backups (`-backups`), Machine Images (`-machine-backups`) and Backup Commands (`-backup-commands`). They are switched on from the Server; **Change Agent Options** writes the command.
- **Connection and Trust**, with the same trust problem notice as the card.

The onboarding key dialogs leave out uptime vantage points and Docker and Kubernetes instructions, and show the command that starts the agent with `-backups`; add `-machine-backups` for machine images. Without these flags a Server enrols but cannot be backed up. Every other edition, the full WeManageIt included, keeps its usual Servers page.

## Restores

- **Snapshots**: browse a snapshot, download files, restore paths into a directory or in place, and run restore tests.
- **Recovery**: bring back a whole container or a whole machine, onto the same Server or another, and make recovery media for bare-metal restores ([Containers and whole machines](BACKUP-POLICIES.md#containers-and-whole-machines)).
- **Without WeRecoverIt**: every repository is a plain restic repository, so `restic -r <repository> restore` with its password works from anywhere ([Disaster recovery](DISASTER-RECOVERY.md)).

WeRecoverIt's own database is under **Backups → Core Database**; restore it from the command line while the app is stopped, as that tab shows ([Database backup and restore](BACKUPS.md)).

## Recovery Readiness

**Recovery** scores how ready each Server is to come back: backups against its RPO, restore tests, copies and sites, with every point lost explained. **Recovery Objectives** sets each Server's RTO and RPO. Without the full WeManageIt's inventory, only Servers are listed ([Recovery](RECOVERY.md)).

**Recovery Plans** builds plans of stages and steps that restore backups, check Servers, wait and hold manual tasks, with variables, a dry run, versions and YAML import and export. **Recovery Runs** runs a published plan step by step with a live view, pause, skip, retry, cancel and rollback stages ([Running a plan](RECOVERY.md#running-a-plan)). Steps that run Actions, Procedures, Flows or Runbooks, approval and notify steps, DNS and route cutover and maintenance page steps (they need plugins), importing from runbooks and Approvals to publish or to start a run are part of the full WeManageIt. **Recovery Reports** gives each quarter's drills, measured RTO and RPO, gaps and trend, with PDF and CSV downloads ([Quarterly report](RECOVERY.md#quarterly-report)); recording a report as Compliance evidence is part of the full WeManageIt.

## What WeRecoverIt Leaves Out

WeRecoverIt has every part of the full WeManageIt's Backups except those that only other parts use. Core refuses them through the API as well as in the app ([Editions](EDITIONS.md#enforced-by-core)):

- **The backup gate before updates.** Only image updates, vulnerability fixes and package updates consult it, and WeRecoverIt runs none of them, so it is not shown and cannot be changed. Its settings stay for when you move to the full WeManageIt.
- **New shared values.** Shared configuration belongs to Stacks. A repository that uses shared values (from the full WeManageIt) keeps them, and they still work; new credentials are typed into the repository.
- **Procedure steps of other parts**, such as deploying a stack or running an Action. A Procedure brought from the full WeManageIt with such steps cannot run until they are removed.
- **Pages of other parts**: containers, stacks, image updates, vulnerabilities, Server monitoring and plugins. A Server's page shows its backups instead of its containers, metrics and resource use ([Servers](#servers)).

## Upgrades

- **In the app** (with the Docker socket mounted and `WMI_TAG=latest`): **Settings → Updates & Platform → Versions**. WeRecoverIt installs only the newest signed `werecoverit` image of the release, the same way the full WeManageIt does ([Upgrades](UPGRADES.md#in-app-upgrades)). Then upgrade the agents from the same page.
- **By hand:** set `WMI_TAG` to the new version, then

  ```
  docker compose -f compose.backup.yaml pull
  docker compose -f compose.backup.yaml up -d
  ```

  (add `--profile agent` to both when this host runs the agent).

Each version of WeRecoverIt is released together with WeManageIt, under the same version number; the [upgrade notes](UPGRADES.md#upgrade-notes) apply to both. A backup or restore interrupted by restarting WeRecoverIt is not tried again, so upgrade outside backup windows.

## Move to the Full WeManageIt

WeRecoverIt and the full WeManageIt share one database schema, so you can move up on the same database and keep everything: policies, repositories, the snapshot catalog, restore tests, Servers and their agents, users and alerters.

1. Take a database snapshot first: **Backups → Core Database → Back Up Now** ([Database backup and restore](BACKUPS.md)).
2. In `.env`, add

   ```
   WMI_IMAGE=server
   ```

   which runs the full WeManageIt's `server` image instead of `werecoverit`. (Setting `WMI_EDITION=full` with the `werecoverit` image also works, but that image lacks the tools some parts need, such as Trivy and Helm.)
3. `docker compose -f compose.backup.yaml up -d app`.

The full WeManageIt opens on Overview, with every part available; the parts WeRecoverIt did not run start empty, and the backup gate, shared values and every Procedure step are available again. Agents keep their identities and need no change. The bundled runner and file sharing's SFTP port are in the full WeManageIt's `compose.yaml`; add them from there if you need them. In-app upgrades then follow the `server` image.

### Moving Back

Setting `WMI_IMAGE` back to `werecoverit` works, on the same database, and deletes nothing. When the full WeManageIt left data WeRecoverIt does not run (such as stacks, Actions, uptime monitors or workspaces), WeRecoverIt logs a warning at start-up and shows an **Inactive data** warning in Instance health until an administrator acknowledges it. That data stays in the database, inactive, and is active again when you move back up ([Switching Editions](EDITIONS.md#switching-editions)).

Before moving back, check **Procedures** for steps other than backups: those Procedures stop running in WeRecoverIt until the steps are removed. Backup policies, their schedules and the gate's settings are not affected.
