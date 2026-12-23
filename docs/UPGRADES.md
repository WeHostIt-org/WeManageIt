# Upgrades and telemetry

**Settings → Updates & Platform → Versions** shows the version Core runs, the newest release, and the version and platform each agent reported (older than Core, current, or newer). Agents report their version with every request to Core.

The newest release comes from a **release feed**: an https latest-release API in GitLab's or GitHub's format, the one your build came from ([Releases](RELEASES.md#where-a-build-comes-from)) by default. A build that names none checks nothing until you save an address. **Check Now** asks it once; **Check for a new release daily** asks it once a day (on by default; turning it off is kept across upgrades). The request is a plain `GET` with nothing about the installation: no version, address or identifier is sent.

**Private projects.** While the project is private, its feed answers anonymous requests with *404 Project Not Found*, so the check fails until the feed can be read. Either enter an **Access token** and **Save Feed** (a GitLab personal, project or group access token with `read_api` scope, or a GitHub token), or point the feed at a public mirror of the releases. The token is sent as `Authorization: Bearer`, only to the feed's host (Go drops it on a redirect to another host). It is sealed with the master key and never shown again. It is forgotten when the feed moves to another host; **Remove Token** clears it. In-app upgrades need a working feed, because the signed manifest naming the image digests comes from the release description.

**When a check fails**, the page says what came back instead of a release:

- the HTTP status and the feed's own reason (*404 Project Not Found*);
- an answer that is not JSON, such as an HTML sign-in page, with where a redirect led;
- an empty answer;
- JSON that is not one release (a list API);
- no answer at all.

**Check Now** answers 200 with that message in `latest.error`, as the daily check records it. A reverse proxy that replaces 5xx answers with its own page therefore cannot hide it (that was the "unreadable response"). Saving a different feed forgets what the old one said. A Core whose version is X.Y.Z is never called a development build; when the newest release is unknown because the check failed, the page says so.

## In-app upgrades

When Core or an agent runs the `:latest` image (or an untagged one, which means the same), it can be upgraded from Settings → Updates & Platform → Versions instead of pulling a new Compose stack. Agents that run as the `wemanageit-agent` system service upgrade from there too ([native agents](#native-agents)). Administrators see **Update available** in the header when a newer release is known; it opens Settings → Updates & Platform → Versions, and can be dismissed for that release. Images pinned to a version (`:1.4.0`, `:1`) or a digest, Kubernetes agents and other native installs keep the manual steps below, and the page says why.

**Upgrade Now** (beside the newer release) asks to confirm, then **Upgrade Core**:

1. Optionally (**Back up the Core database first**, on by default) backs up the Core database, as **Back Up Now** does, so the upgrade can be undone (migrations only run forward).
2. Pulls the image with the credentials from **Registries** that apply everywhere. For a private registry, add its address (the host in `WMI_REGISTRY`) there with a `read_registry` token; the error says so when the pull is refused.
3. Starts a short-lived helper container (`wmi-upgrade-…`) from the new image, with Core's Docker socket. The helper stops Core, creates its replacement with the same configuration (Compose labels, ports, volumes, networks and secrets included; what the old image supplied, such as its environment and health check, comes from the new image), and waits until it reports healthy. Then it removes the old container. If the new one does not become healthy within 3 minutes, it puts the old container back and starts it.
4. The browser shows an upgrade page through the restart: it reconnects when the new version answers `/readyz`, then reloads the interface. The new Core reads the helper's log and exit code, records the outcome in Activity and on the page, and removes the helper.

Core needs `/var/run/docker.sock` mounted, which `compose.docker.yaml` does and `compose.yaml` alone does not. It is as much as root on the host. Only one upgrade runs at a time.

**Upgrade agents** (**Upgrade** per agent, or **Upgrade N Agents** for every agent older than Core): available once Core runs the newest release and the feed has given its signed manifest. Until then the page says why (Core is behind, or the release check failed) and offers no upgrade that would be refused. It also lists what older agents lack, by the release that brought it. Core works through each agent: it pulls the agent image on that server and starts the helper there, which replaces the agent the same way. Core then waits for the agent to reconnect with the new version before the next server, and stops the rollout at the first that does not. Agents report the container they run in and its image; agents from before in-app upgrades are found by their container's command (one per server) the first time.

### Valkey and in-app upgrades

Core requires Valkey ([CACHE.md](CACHE.md)). When an in-app upgrade replaces a Core that runs as a plain Docker or Docker Compose container and has no Valkey configured (`VALKEY_ADDR` and `VALKEY_URL` unset), the upgrade helper, which runs the new image, adds one **before it touches Core**:

1. It pulls `valkey/valkey` at the same tag and digest as the Compose files' `valkey` service (Docker Hub, no credentials).
2. It creates a small volume for the password and writes a new random password (64 hex characters) into it as a root-only file. The password is written through a container that is created and never started, the way `docker cp` copies a file: it is not in any container's environment, command line or labels, so `docker inspect` does not show it, and it is never in the upgrade's log.
3. It starts a Valkey container with the Compose service's settings: memory only (`--save '' --appendonly no`), `--maxmemory 256mb --maxmemory-policy noeviction`, the password from the volume (mounted read-only), restart `unless-stopped`, the same health check, no capabilities but the four the image needs, and no published port. It joins Core's network (for a Compose project only the project's `default` network) with the alias `valkey`.
4. It waits until Valkey reports healthy, then replaces Core as usual, adding `VALKEY_ADDR=<Valkey container>:6379`, `VALKEY_PASSWORD_FILE=/run/wmi-valkey/password`, the password volume (read-only at `/run/wmi-valkey`) and `WMI_VALKEY_PROVISIONED`, which tells Core to show the notice below.

What it creates:

| | Compose project `<project>` | Plain Docker |
|---|---|---|
| Valkey container | `<project>-valkey-1` (`<project>_valkey_1` for Compose v1), with the project's Compose labels and `com.docker.compose.service=valkey` | `wmi-valkey` |
| Password volume | `<project>_wmi-valkey-secret` | `wmi-valkey-secret` |

Both carry the label `org.wemanageit.valkey`. No data is moved: Valkey holds only Core's cache, which Core refills from the Servers.

The confirmation on Settings → Updates & Platform → Versions says when an upgrade will add Valkey, and the upgrade's log shows each step. A retry, or a later upgrade, finds the container and password and reuses them; when Core already has Valkey, nothing is added. If the new Core does not become healthy, the old Core is put back exactly as it was, and the Valkey container and volume stay (they are harmless and the next attempt reuses them). If Valkey cannot be added (the pull fails, no network, a container with that name that the upgrade did not create), the upgrade stops before Core is touched, the current Core keeps running, and the error points here: add Valkey by hand as [Upgrade notes](#upgrade-notes) describe, then upgrade again.

**Afterwards, update your Compose file.** The upgrade cannot edit it: the helper does not see the host's files, and a rewritten file would lose your comments and layout. Until the file has Valkey, the next `docker compose up -d` recreates Core without Valkey, and Core does not start. Settings → Updates & Platform → Versions (and the header) show **Add Valkey to Your Compose File** with the file's path and a **Copy Valkey Service** button until Core is recreated from a file that has it. Take from the new `compose.yaml`:

- the `valkey` service (the copied text) and the `valkey_password` entry under `secrets:`;
- in the `app` service: `VALKEY_ADDR: valkey:6379`, `VALKEY_PASSWORD_FILE: /run/secrets/valkey_password`, `valkey_password` under `secrets:`, and `valkey` with `condition: service_healthy` under `depends_on:`;
- create the password: `umask 077; od -An -N32 -tx1 /dev/urandom | tr -d ' \n' > .secrets/valkey_password`.

Then `docker compose up -d`. Compose recreates the Valkey container from the file (same name, its own password) and Core with the file's settings, and the notice goes away. The `…wmi-valkey-secret` volume is then unused; remove it with `docker volume rm` if you like. Do not run `docker compose up --remove-orphans` before the file has the service: it would remove the Valkey container Core uses. Plain Docker installs: keep the variables and the volume above when you recreate Core with `docker run`.

**Not added automatically:** Docker Swarm, Kubernetes manifests, Helm, AWS Fargate and native installs, and a Core container on Docker's default `bridge` network or with `network_mode: host`. On Swarm and Kubernetes-hosted Docker, and with those network modes, the helper stops before it touches Core and says why (and from this version on, Versions says so up front and offers no upgrade until Valkey is configured); the others cannot use in-app upgrades. Follow the steps for your install in [Upgrade notes](#upgrade-notes).


### Native agents

An agent that runs as the `wemanageit-agent` systemd service (installed with `--method systemd`) shows **Upgrade** on Settings → Updates & Platform → Versions like a container agent, and takes part in **Upgrade N Agents**, one server at a time. Core:

1. Checks that the signed release for its version names an agent binary for the server's platform, and that the binary Core serves (`AGENT_DIR`) is that one.
2. Sends it to the agent as a signed task, with the release's signed manifest.
3. The agent checks the task's signature, the manifest against the **release key built into the agent** (so Core alone cannot make it install anything but a genuine release), that the release is newer than itself and the binary's SHA-256. It keeps the binary in `/var/lib/wemanageit-agent/upgrade/`, runs it once (`-version`), and starts a helper in a transient systemd unit (`wemanageit-agent-upgrade-…`), outside the service's sandbox, so it survives the restart.
4. The helper keeps the current binary as `/usr/local/bin/wemanageit-agent.previous`, installs the new one (an atomic rename), and restarts the service. When the new agent reaches Core it confirms; if it does not within 5 minutes, the helper puts the previous binary back and restarts the service, and the agent reports the rollback.
5. Core waits for the agent to reconnect with the new version and moves to the next server, or stops the rollout and shows **Rolled back** with the helper's log (`journalctl -u 'wemanageit-agent-upgrade-*'` on the server).

Native upgrades need an agent that already has them and a release whose signed manifest lists the agent binaries (releases after 1.21.4). Agents from before, and agents run outside the service, show why and are upgraded once by hand with the installer, which needs no key on an enrolled server:

```bash
curl -fsSL https://core.example.org/agent/v1/install.sh | sudo sh -s -- --upgrade
```

`--upgrade` downloads Core's agent, checks it against the signed manifest of Core's release ([Release signature check](AGENT-SETUP.md#release-signature-check)), keeps the previous binary as `wemanageit-agent.previous`, restarts the service and puts the previous binary back if the new one does not stay running. It reads Core's address from `/etc/wemanageit/agent.env` (or `--core`), and `--ca-file` when Core's certificate is not publicly trusted.

**Agents and Core's certificate.** Agents from 1.19 on that enrolled with Core's own authority trust only that authority for its certificate. Agents from before 1.19 also trusted the system's authorities; from this release on, an upgraded agent keeps doing so, so an upgrade never cuts it off (1.19 to 1.21 did, when Core had moved to a publicly trusted certificate). See [Agent Trust](TLS.md#agent-trust) before changing Core's certificate.

## Anonymous telemetry

WeManageIt never reports to its makers: no release contains an address of ours that an installation sends anything to by itself, and none will.

For organisations that run many installations, **Settings → Observability → Anonymous Telemetry** can send a small report to a collector **you** run. It is **off** and has no address until an administrator enters one. When on, Core sends one report a week to that https address as JSON, at most 4 KB. An installation that still had the address earlier releases filled in is turned off when Core starts. **Show What Is Sent** displays the exact report first, and **Send Now** sends one. The whole report:

```json
{
  "schema": 1,
  "installation": "a random UUID, made when telemetry is turned on",
  "version": "1.4.0",
  "os": "linux",
  "arch": "amd64",
  "database": "postgresql 18",
  "counts": {"environments": "6-20", "agents": "2-5", "stacks": "21-100", "users": "2-5",
             "backupPolicies": "6-20", "repositories": "2-5", "procedures": "6-20"},
  "agentPlatforms": {"linux/amd64": "2-5", "linux/arm64": "1"},
  "features": {"backups": true, "kubernetes": false, "proxmox": true, "singleSignOn": false,
               "vulnerabilityScans": true, "alerters": true}
}
```

Counts are ranges (0, 1, 2–5, 6–20, 21–100, 100+), never exact numbers. The report never includes names (of servers, stacks, policies, repositories or people), addresses, host names, credentials or secrets, backup contents or snapshots, vulnerability findings or package inventories, logs, or anything from the managed servers. Turning telemetry off stops it and forgets the installation ID; turning it on again makes a new one, so reports before and after cannot be linked. Turning it on and off is recorded in Activity. `TestTelemetry` checks that nothing is sent while it is off and that a report from an installation with named servers, policies and repository secrets contains none of them.

## Compatibility

- **Core first, then agents.** Core works with agents of its own and earlier versions: when an older agent lacks something new, the feature says the agent needs upgrading (for example *"This server's agent predates restarts"*) and everything else keeps working. Some features fall back instead: the Files tab uses host tasks with an agent that predates the [file channel](FILES.md#via-agent), with their 8 MiB download and 64 MiB upload limits, until the agent is upgraded. [File shares](FILE-SHARING.md) need agents of the version that brings them, which confine a share's file channel to its folder; on older agents a share answers *"Upgrade this server's agent to share files"*. Agents newer than Core are not supported; upgrade Core before them.
- **Database migrations run forward only**, when the new Core starts. To go back, restore the database snapshot taken before the upgrade and start the previous version (see [Database backup and restore](BACKUPS.md)).
- One Core is active at a time (its job dispatcher holds a lock; with [high availability](HIGH-AVAILABILITY.md), standbys wait), so upgrading Core is a short interruption, usually under a minute. Agents keep their workloads running and reconnect on their own; scheduled work waits and runs when Core is back.

## Supported upgrade paths

| From | To | How |
|---|---|---|
| Any 1.x | The newest 1.x | Directly. No release in between is needed |
| 1.x | 2.x | First the last 1.x, then 2.x. The release notes of 2.0 name what to do between them |
| A newer version | An older one | Not supported in place. Restore the backup made before the upgrade |
| A standalone app | The full WeManageIt | Directly, on the same database, at the same version or newer |
| The full WeManageIt | A standalone app | Not supported in place. Use [Sections](SECTIONS.md) to hide what you do not need |

An upgrade changes the database when the new Core first starts. The changes only go forward, which is why going back means restoring a backup.

The installer does the whole path in one command: it checks, tries the new version on a copy of the database, backs up the database, and only then upgrades. If the new version does not start, it says so, and its `rollback` command puts back the old version and its data. It does not copy `master.key`: keep a copy of that yourself. See [Upgrade and go back](INSTALL.md#upgrade-and-go-back).

## Try an upgrade first

The installer does this by itself. By hand, with Docker Compose, let the new version update a copy of the database. Your installation keeps running and is not changed:

```sh
docker compose exec db sh -c 'createdb -U wmi wemanageit_trial && pg_dump -U wmi -Fc --exclude-schema="*_sample" --exclude-schema="*_sample_telemetry" wemanageit | pg_restore -U wmi --no-owner -d wemanageit_trial'
docker compose pull app
docker compose run --rm --no-deps -e DATABASE_NAME=wemanageit_trial app check-upgrade
docker compose exec db dropdb -U wmi wemanageit_trial
```

- `check-upgrade` ends with an error when an update of the database fails, and says which.
- It runs only on a database whose name ends with `_trial`, starts no server and does no work: no schedules, notifications or connections.
- The copy needs about as much free space as the database. It holds the same private data, so remove it afterwards.

## Database updates before Core starts

Before it starts, Core checks its PostgreSQL and, when needed, updates it while it serves only a progress page. The web app shows **Updating the Database** in place of sign-in (or of the workspace, if it was open), with each step, a progress bar and an estimate, and opens WeManageIt when it is done; an in-app upgrade's page shows the same steps. Nothing on it can be changed, and it names no table, index or value. `/readyz` answers 200 `migrating` meanwhile ([Health probes](API.md#health-probes)), so the in-app upgrade does not roll Core back, and every other API answers 503 until Core starts. Your Servers and their workloads keep running.

**Moving to PostgreSQL with pgvector (Docker Compose).** When PostgreSQL has no pgvector, Core runs from Compose with the Docker socket, it finds its database container in the same Compose project (the service its `DATABASE_HOST` names, or the one sharing its socket volume), and that container runs an official PostgreSQL 18 image (`postgres:18`, `postgres:18-alpine` and so on), Core:

1. downloads `pgvector/pgvector:0.8.6-pg18-bookworm` (`WMI_POSTGRES_IMAGE` names another, such as a mirror) while the database keeps running;
2. backs up the database to `/data/backups`, like **Back Up Now**, unless an in-app upgrade took a snapshot in the last hour;
3. recreates the `db` container on the new image with everything else unchanged (volumes, secrets, command, labels), as an in-app upgrade replaces Core, and waits until it is healthy. Both images run PostgreSQL 18, so the data directory opens as it is; the new image's entrypoint hands it to its `postgres` user;
4. rebuilds the text indexes (below) and creates the `vector` extension in `wmi_ext`.

If the download or backup fails, nothing has changed. If the new container does not become healthy within 3 minutes, does not accept connections, or has no pgvector, Core puts the previous one back. Either way Core starts without pgvector (vector stores [search exactly](FLOWS-RAG.md#pgvector)), Settings → Updates & Platform → Versions says why (**pgvector not installed**), and Core tries again with the next version, not on every restart. If the database moved but the `vector` extension could not be created, Core starts too, with exact search, and its log says why. `WMI_POSTGRES_SWITCH=off` turns the move off; it never happens with `WMI_HA=on`. Anywhere else (Swarm, Kubernetes, native installs, a PostgreSQL you run yourself, Compose without the socket) Core never changes the database server; see [PostgreSQL](DEPLOYMENT.md#postgresql) for what to do there.

Core cannot edit `compose.yaml` on the host, so afterwards Settings → Updates & Platform → Versions shows **Update compose.yaml's Database Image**, with **Copy Image Line**: change the `db` service's `image:` line to the new image and run `docker compose up -d db`, which briefly restarts the database; the notice goes once the container is recreated from the changed file. Until you do, `docker compose pull` followed by `docker compose up -d` can put the old image back; Core then notices within 10 seconds, restarts, rebuilds the text indexes again and moves the database to pgvector again, so data stays correct but the rebuild runs twice.

If Core cannot start safely, for example when a text index cannot be rebuilt and there is no previous image to put back, the page says so, `/readyz` answers 503, and after a minute Core exits so its restart policy tries again; its log says why.

**Rebuilding text indexes (every installation).** Alpine's C library (musl) orders text by code point; Debian's (glibc) orders it by language rules. An index on text built under one is out of order under the other, and PostgreSQL does not notice: unique checks and lookups can quietly go wrong. Core records which ordering its indexes were built under (`core_collation`), and when PostgreSQL's ordering differs, as after moving between those images (by Core, a changed stack file or StatefulSet, or a restore onto another server), it rebuilds the indexes of its schema that depend on it, one at a time, before anything writes, then records the new ordering (`ALTER DATABASE … REFRESH COLLATION VERSION`). Indexes on IDs, numbers and times are left alone, so large telemetry tables cost only their few text indexes. A rebuild needs free disk about the size of the index being rebuilt. If one cannot be rebuilt (two values that differed before now count as equal in a unique index), Core puts the previous image back when it moved it, rebuilds what it had rebuilt, and starts as before; its log names the index.

## Upgrading Core by hand

1. **Read the release notes** for the new version, from the link on Settings → Updates & Platform → Versions.
2. **Check it is healthy now:** `GET /readyz` answers 200 (see [Health probes](API.md#health-probes)), and nothing important is running in **Automation → Executions**. **Pause Queue** there to let running work finish first.
3. **Back up the database** and keep the copy off Core: `wmi backups create` then `wmi backups download latest --out pre-upgrade.sql.gz` (or **Backup & Recovery → Backups → Core Database → Back Up Now** and download it). Keep `master.key` too.
4. **Upgrade:** with Docker Compose, keep `:latest` or set `WMI_TAG` in `.env` to the new version (the Swarm stack reads `WEMANAGEIT_IMAGE` instead), and run `docker compose pull app && docker compose up -d app`. For a native install, replace the binary and the web directory and restart the service.
5. **Wait until ready:** poll `/readyz` until it answers 200 (`docker compose ps` shows the container healthy, since the image's health check uses it). If it stays 503, its checks say what is wrong.
6. **Verify:** sign in, Settings → Updates & Platform → Versions shows the new version, **Infrastructure → Servers** are online, and **Resume Queue** if you paused it.

If the new version does not become ready: stop it, restore `pre-upgrade.sql.gz` with the previous image (`docker compose run --rm --entrypoint wmi app admin database restore pre-upgrade.sql.gz --yes`), and start the previous version.

### Upgrade notes

- **Next release: the Compose files name no registry, publish to this host only and leave the Docker socket out.** A running installation does not change until you take the new `compose.yaml` (or an edition's file). **Before you do, put this in the `.env` file beside it**, or Core does not start, other machines and agents lose it, and it can no longer manage this host:
  - `WMI_REGISTRY=` the registry and path your images come from now: the part before `/server` in the old `image:` line. The edition files had this already.
  - `WMI_BIND=0.0.0.0` to keep answering on every address, or better this host's own address. It covers the HTTPS port and the SFTP port. Without it only this host reaches them.
  - `COMPOSE_FILE=compose.yaml:compose.docker.yaml` to keep Core's access to this host's Docker engine, for a **Local socket** environment and in-app upgrades. Copy `compose.docker.yaml` too, and read its warning. With an edition's file, name that file first.
  - Then `docker compose config` shows the result before `docker compose up -d` applies it. `compose.agent.yaml` needs `WMI_REGISTRY` too.
  - **Docker Swarm:** `WEMANAGEIT_IMAGE` must be set, and the socket line in the stack file is a comment until you uncomment it. **Helm:** set `image.server` (and `image.agent`) to an image with its digest; `image.allowTags: true` accepts a tag. **AWS Fargate:** the `Image` parameter has no default any more.
  - An installation that is running keeps its release feed, its official plugin catalog and its agents' images. A Core that names no registry ([Releases](RELEASES.md#where-a-build-comes-from)) needs `WMI_AGENT_IMAGE` to write the install command for an agent in Docker.
- **Next release: the official plugin catalog moves to the `v3` channel.** WeManageIt 1.35 and earlier read the `v2` channel, which is now frozen: it keeps offering the plugins and versions it listed, so those installations keep a working Marketplace, but they see no plugins or versions published later, and the Marketplace notes `WeManageIt offers wemanageit.newer-plugins 1.0.0 needs plugin API 999; update WeManageIt to install it.` **Update WeManageIt to see newer plugins.** After the upgrade, WeManageIt reads the official catalog afresh from `v3` (indexes up to 64 MiB) the next time the Marketplace opens; installed plugins are not touched. A `WMI_OFFICIAL_CATALOG_URL` that points at a mirror of `v2` keeps working but stays frozen: point it at a mirror of `v3`. See [The official catalog](PLUGINS.md#the-official-catalog).
- **Next release: groundwork for multi-tenancy.** Nothing you can see changes. On its first start Core adds a `tenant_id` column (owned by the built-in platform tenant) and row-level security policies to most of its tables, without rewriting them, and four tables of its own (`tenants`, `tenant_members`, `tenancy_tables`, `tenancy_settings`). Where Core's database role may create roles (the bundled PostgreSQL, or a role with `CREATEROLE`) it also creates the role `wemanageit_app` for later use; native installs and databases you run yourself can skip it for now. A database role other than Core's that sets `app.tenant_id` would be filtered by the new policies; nothing does today. See [TENANCY.md](TENANCY.md#database-roles), which also gives the SQL that removes all of it.
- **Next release: tenants.** Nothing changes until an administrator turns tenancy on under **Security & access → Tenants** and creates a tenant: everyone keeps signing in and working as before, as the platform's people. Core adds four tables (`tenant_invitations`, `tenant_sessions`, `tenant_policies`, `tenant_support_access`) and a few columns to `tenants` and `tenant_members` on its first start. Two new rights, **Tenant administration** and **Tenant support access**, are separated from administration when duties are separated, so grant them to whoever runs tenants. Every signed-in request now checks the person's tenant memberships, one extra small database round trip. A tenant's members can reach only their tenant's own pages until each module is scoped by tenant in a later release, and API keys work in the platform only. See [Tenants](TENANTS.md) and [TENANCY.md](TENANCY.md#what-tn2-puts-in-place).
- **Next release: notifications, API keys and sections inside tenants.** Nothing changes on an installation without tenants. On its first start Core adds the table `tenant_sections`, changes the default of every `tenant_id` column to the session's tenant (still the platform when none is set; no table is rewritten), and turns on row-level security enforcement for `user_notifications` and `auth_api_keys`. Enforcement filters only the application role `wemanageit_app`, which Core now uses for these two tables' work inside a tenant; Core's own role, backups and every other module work as before. A tenant's members get their own **Notifications** and **API Keys**, and Owners and Admins a **Sections** tab; platform staff can withhold sections per tenant. Where `wemanageit_app` could not be created (native installs and databases you run yourself, see [Database roles](TENANCY.md#database-roles)), these pages answer "not available yet" inside tenants until a superuser creates it. Support access is now always read-only, as a viewer, and inside a tenant nobody acts as a platform administrator. See [TENANCY.md](TENANCY.md#what-tn3-puts-in-place).
- **Next release: plans, quotas and usage for tenants.** Nothing changes on an installation without limits. On its first start Core adds four tables (`tenant_plans`, `tenant_quotas`, `tenant_usage_daily`, `tenant_quota_states`) and a quota trigger on members, servers, stacks, Flows, executions and API keys; each fires only for rows of a tenant other than the platform, and is installed without waiting more than 3 seconds for a busy table (it is retried on the next start). A new right, **Tenant Plans and Quotas**, is separated from administration; when duties are separated, grant it to whoever sets plans. Setting a tenant's plan and limits moves from Tenant Administration to this right. The active Core records each tenant's usage every 15 minutes, and Instance health now warns while the database role tenants need is not ready ([Tenants](TENANTS.md#plans-quotas-and-usage)).
- **Next release: Core's database pool defaults to 40 connections.** It was 20 (or 4 per CPU when that was more, up to 64). One Core can now use about 60 connections with its lock and search connections, so on a PostgreSQL server shared with other Cores or applications, check that `max_connections` (100 by default) covers them all ([Connection limits](DEPLOYMENT.md#connection-limits)). `DATABASE_MAX_CONNS` and `pool_max_conns` still set the size. The bundled PostgreSQL (Compose, Swarm, Kubernetes) now starts with `max_connections=200`; an existing installation keeps its old compose file and PostgreSQL's default of 100 until `-c max_connections=200` is added to the `db` command (beside `max_locks_per_transaction=256`) and PostgreSQL is restarted.
- **Next release: Valkey is required.** Core keeps each Server's last known state in Valkey and answers pages from it, so a slow or offline Server no longer holds pages up ([CACHE.md](CACHE.md)). Core refuses to start without `VALKEY_ADDR` (or `VALKEY_URL`) and a reachable Valkey, and the error says so. **Add Valkey before you upgrade Core:**
  - **Docker Compose** (`compose.yaml` and the edition files): take the new file's `valkey` service, its `valkey_password` secret, and the `app` service's `VALKEY_ADDR`, `VALKEY_PASSWORD_FILE`, `secrets` and `depends_on` lines. Create the password with `umask 077; od -An -N32 -tx1 /dev/urandom | tr -d ' \n' > .secrets/valkey_password` (`scripts/start.sh` and `start.ps1` do it for new installs). Then run `docker compose pull && docker compose up -d`.
  - **In-app upgrades** on Docker and Docker Compose installs add Valkey by themselves before they replace Core ([Valkey and in-app upgrades](#valkey-and-in-app-upgrades)); afterwards, add the `valkey` service to your Compose file as Versions asks. The release you upgrade from shows its usual confirmation, without a word about Valkey, because it predates this; the upgrade's log says what is added. On Swarm, Kubernetes-hosted Docker, `network_mode: host` or the default `bridge` network the upgrade stops before touching Core and the current Core keeps running: add Valkey as below first.
  - **Docker Swarm:** `printf '%s' "$(openssl rand -hex 24)" | docker secret create wemanageit_valkey_password -`, then deploy the new `deploy/swarm/stack.yaml`.
  - **Kubernetes manifests:** `kubectl -n wemanageit create secret generic wemanageit-valkey --from-literal=password="$(openssl rand -hex 24)"`, then apply the new `deploy/kubernetes` (it adds `valkey.yaml`).
  - **Helm:** `helm upgrade` runs Valkey and generates its password (`valkey.bundled: true`), or set `valkey.address` and `valkey.passwordSecret` for your own.
  - **AWS Fargate:** create an ElastiCache for Valkey cache with in-transit encryption and an AUTH token, store the token in Secrets Manager, and update the stack with `ValkeyAddress` and `ValkeyPasswordSecretArn`.
  - **Native installs:** install Valkey or Redis 7+ ([Native installation](NATIVE.md#what-core-needs-on-the-machine)) and add `VALKEY_ADDR` and `VALKEY_PASSWORD` to `core.env`.
  - **High availability:** every Core must use the same Valkey.
  - If you used the Valkey add-on's **Use for Core**, you can point `VALKEY_ADDR` and the password at that installation instead. Either way, Core's own Valkey now takes the place of that setting, and the add-on is retired: it can no longer be installed, and an installation keeps running until you uninstall it ([ADDONS.md](ADDONS.md#valkey-retired-built-into-core)).
  - List responses for containers, images, volumes, networks and host details now carry `X-WMI-State-Source`, `X-WMI-State-At` and `X-WMI-State-Age`. They can answer 503 with `Retry-After` while a Server that has never answered is still being read. Scripts that call these APIs should retry on 503.
- **Next release: Change Agent Options.** Agents now report which options they run with, and **Change Agent Options** (on each Server, and on any refusal such as *Restart the agent with -backups*) writes the command to run on the server to change them; WeManageIt still cannot change them itself ([AGENT-SETUP.md](AGENT-SETUP.md#change-agent-options-in-wemanageit)). Upgrade agents to see **On Now**; older agents show **Unknown**. `install.sh --update-options` now also takes `--backup-commands`, `--compliance-tools` and `--plugin-relay` (each kept when not given, turned off with its `--no-` form) and `--no-projects`. `-plugin-relay` moves before `-docker-restricted` in `install.conf`; nothing else changes for scripts that already run `--update-options`.
- **Next release: no SMB.** File Sharing does not serve SMB and has no SMB client: no sound pure-Go SMB server exists, and a weak one would face a whole network. Windows and macOS clients map WebDAV as a network drive, or use SFTP or FTPS. See [SMB](FILE-SHARING.md#smb).
- **Next release: NFS LAN connectors.** A server whose agent runs with the new `-file-connector nfs` option (`install.sh --update-options --file-connector nfs` and the server's other options) can present shares to its own network over NFS v3, read-only, from File sharing → Protocols → LAN Connectors. Upgrade the agent first: older agents show **Agent Too Old**. Nothing listens until an administrator adds a connector on such a server. See [NFS on your network](FILE-SHARING.md#nfs-on-your-network-lan-connectors).
- **Next release: a hostname for the File Share page.** File sharing → Protocols → File Share Page has a Hostname field: once its `TXT` record and routing are verified, that name serves only the File Share page, links and WebDAV, with its own certificate. Nothing changes until an administrator sets one. A reverse proxy in front of Core must route the name to Core and pass `/.well-known/wemanageit-files/`. See [Its own hostname](FILE-SHARING.md#its-own-hostname).
- **Next release: FTPS.** File sharing → Protocols has an FTPS panel (off by default): explicit TLS on `:2121`, optional implicit TLS, passive ports 50000–50099, and plain FTP for anonymous read-only shares only when an administrator allows it. Nothing listens until it is turned on. See [FTPS](FILE-SHARING.md#ftps).
- **Next release: scripts run with no Server.** A Script's **Settings → Where It Runs** chooses **WeManageIt** (no Server: the new bundled runner, else the Default Docker Server for Container Runtimes) or **Container on a Server**. Saved scripts keep running where they did. `compose.yaml` adds the `runner` service, the `runner` network and the `runner-trust` and `runner-state` volumes; nothing needs creating on the host, since Core writes the runner's token itself. In-app upgrades replace only Core: to start the runner, take the new `compose.yaml` and run `docker compose pull runner && docker compose up -d`, and update it the same way later. Without the runner, scripts on WeManageIt use the Default Docker Server, and runs by people who are not administrators use it only when they may run on that Server. Scripts with dependencies always use the Default Docker Server. Swarm, Kubernetes and native installs get no runner; run one with `wmi-worker --sandbox process` in a group tagged `wmi-runner`. See [Where it runs](ACTIONS.md#where-it-runs).
- **Next release: Transfer Jobs.** File sharing → File Connections has a Transfer Jobs panel that copies, moves or syncs files between shares and File Connections on a schedule, saved as Flows with the new File Transfer node. Nothing changes until someone makes one. See [Transfer Jobs](FILE-SHARING.md#transfer-jobs).
- **Next release: File Connections and gateway shares.** File sharing can reach SFTP, FTPS and WebDAV servers as a client (File sharing → File Connections) and share a folder on one (source Remote Location). Nothing changes until someone adds a connection. Connections to private network addresses need an administrator. See [File Connections](FILE-SHARING.md#file-connections).
- **Next release: WebDAV, public links and anonymous access for file sharing.** WebDAV is served at `/dav/` on Core's HTTPS address, off until an administrator turns it on (File sharing → Protocols); a reverse proxy in front of Core must pass the WebDAV methods (`PROPFIND`, `PROPPATCH`, `MKCOL`, `COPY`, `MOVE`, `LOCK`, `UNLOCK`) and the `Depth`, `Destination`, `Overwrite`, `If`, `Lock-Token` and `Timeout` headers. Public links live under `/s/`; a proxy must pass that path too. Anonymous access over protocols is read-only: a share that had anonymous upload switched on loses it in this upgrade. See [WebDAV](FILE-SHARING.md#webdav) and [Public links](FILE-SHARING.md#public-links).
- **Next release: SFTP for file sharing.** File sharing can serve SFTP and SCP on port 2222, off until an administrator turns it on (File sharing → Protocols). `compose.yaml` now publishes `2222:2222`; add that line to the `app` service's `ports` in an existing `compose.yaml` (and to the Swarm stack or the Kubernetes service) before turning SFTP on. See [SFTP and SCP](FILE-SHARING.md#sftp-and-scp).
- **Next release: PostgreSQL with pgvector.** Core's bundled PostgreSQL moves from `postgres:18-alpine` to `pgvector/pgvector:0.8.6-pg18-bookworm`, for Flows' vector stores. With Docker Compose, Core does it by itself when the new version first starts, with a progress page and a snapshot first; see [Database updates before Core starts](#database-updates-before-core-starts). Afterwards, change the `db` service's `image:` line in your `compose.yaml` (Settings → Updates & Platform → Versions reminds you). For Swarm and the Kubernetes manifests, apply the new stack file or `postgres.yaml`; Core rebuilds its text indexes on its next start. Nothing changes for a PostgreSQL you run yourself, native installs or high availability; install pgvector there if you want indexed vector search. Vector stores work without it, with exact search. See [PostgreSQL](DEPLOYMENT.md#postgresql).
- **1.22.0: a bigger PostgreSQL lock table for database restores.** A restore (`wmi admin database restore`) replaces every table in one transaction and holds about 18,000 locks, more than PostgreSQL's default lock table, so on a default PostgreSQL it fails with *out of shared memory* and changes nothing. The bundled PostgreSQL in `compose.yaml`, the Swarm stack and the Kubernetes manifests now starts with `max_locks_per_transaction=256`. An upgrade replaces only Core, so existing installations keep their old PostgreSQL definition: add `"-c", "max_locks_per_transaction=256"` to the `db` service's `command` in Compose or Swarm (`args` on the Kubernetes StatefulSet) and restart PostgreSQL (`docker compose up -d db`), which briefly stops Core's database. On a PostgreSQL you run yourself, set it in `postgresql.conf` and restart. See [Backups](BACKUPS.md#restoring).
- **1.21.4: release feed token.** While the project is private, the release check fails with *404 Project Not Found* until you enter an **Access token** on Settings → Updates & Platform → Versions (see [Private projects](#upgrades-and-telemetry) above). In-app upgrades need the check to work.
- **1.20.0: Observe, Incidents, Search, Compliance and the inventory.**
  - Core creates the schema `<schema>_telemetry` (`public_telemetry` by default) for Observe's metrics, logs and traces, and `pg_trgm` in `wmi_ext` when it may. The database role needs `CREATE` on the database, as the owner has; Core does not start without it. Without `pg_trgm`, Search has no typo tolerance and **Settings → Search** says so. Telemetry is not part of Core database snapshots ([BACKUPS.md](BACKUPS.md#snapshots)).
  - Upgraded agents send host and container metrics, and warnings and errors from the journal and container logs, to Core by default. Change the default under **Observe → Telemetry Storage**, or per server under **Observe → Ingestion → Agents**. Core also stores its own metrics and a sample of its own traces there.
  - **Resources** became **Infrastructure → Inventory** (old links open it). Incidents can page people: set up **Incidents → On-Call** and escalation policies before relying on them ([INCIDENTS.md](INCIDENTS.md)).
- **1.19.0: security hardening** ([docs/security](security/README.md)).
  - Servers enrolled with new onboarding keys and every install command **wait for approval** in **Servers** before they get tags and work; keys created earlier keep approving at once ([Approval](AGENT-SETUP.md#approval)).
  - Core signs agent tasks. An agent that has seen a signed task refuses unsigned ones, so rolling Core back below 1.19.0 stops those agents' work until `"SignedTasks":true` is removed from their `identity.json` ([Signed tasks](AGENT-SETUP.md#signed-tasks)).
  - Agents with a pinned authority for Core no longer trust the system's authorities too. Before moving Core to a publicly trusted certificate, start them with `-system-roots`.
  - New local authorities are name-constrained and last five years. Existing ones keep working; rotate them when convenient ([TLS](TLS.md#certificates)).
- **1.19.0 stopped with "Provide DATABASE_URL or a readable DATABASE_PASSWORD_FILE".** 1.19.0 runs Core as the `wmi` user (uid 10001) instead of root. Compose's `db_password` file secret keeps the host file's owner and mode, usually root and 0600, so Core could no longer read it. The next release fixes this with no manual steps: started as root, the image's entrypoint gives Core a private copy of each secret file it cannot read and logs one line naming the variable. It never changes the host file, which the `db` container also reads. Pull the new image and run `docker compose up -d app` (an in-app upgrade cannot start while Core is down). Until then, `WMI_RUN_AS_ROOT=true` in the `app` service's environment, or `chown 10001:10001 .secrets/db_password` on the host, also gets 1.19.0 running. If you start Core directly as another user (`user:`, `--user`, Kubernetes), the files must stay readable by that user. See [security/04-release-integrity.md](security/04-release-integrity.md).

## Upgrading agents by hand (rolling)

Upgrade agents one server at a time, so only one server is ever between versions:

1. On Settings → Updates & Platform → Versions, pick a server whose agent is **older than Core**. Avoid one with backups or deployments running (Executions).
2. Upgrade it: for the container agent, `docker compose -f compose.agent.yaml pull && docker compose -f compose.agent.yaml up -d`; for the systemd service, `install.sh --upgrade` (above); for another native agent, replace the binary (or the [platform archive](AGENT-SETUP.md#platforms), which brings matching restic and rclone) and restart the service. The identity file is kept, so it reconnects as the same server.
3. **Check it** within a minute: the server is online in **Servers**, and Settings → Updates & Platform → Versions shows it current. Run something small on it, such as a backup policy's **Back up now** (on **Backups → Policies**), before the next server.
4. Repeat for the next server.

An agent that does not reconnect keeps its old identity; check its log, and restart the previous binary if needed. Its workloads were never stopped.

## Verification

`internal/modules/versions` tests version ordering, including development builds, and `TestNativeUpgrade` a native rollout: the signed binary sent, success on reconnect, a reported rollback, and nothing sent for a binary the release does not name. `internal/agent` `TestNativeUpgradeTask` refuses unsigned, foreign, older and mismatched releases and starts the helper for a genuine one, and `TestNativeHelper` swaps the binary and rolls back in temporary directories; `internal/modules/agents` `TestInstallUpgrade` covers `install.sh --upgrade`. `internal/server` `TestVersions` shows Core's and an older agent's versions, rejects a non-https feed, and checks a GitLab-format feed without sending anything else; it also refuses in-app upgrades where Core cannot replace itself or Core is behind the newest release, and `TestVersionChecksDefaultOn` keeps an administrator's choice to turn checks off. `internal/selfupgrade` tests which images upgrade in place and finding the container from `/proc/self/mountinfo` (Docker and Podman); `internal/modules/containers` `TestUpgradeConfigFollowsNewImage` keeps a Compose container's configuration while the new image's defaults apply. The browser checks cover Settings → Updates & Platform → Versions. Upgrading real installations, including database migrations between released versions, is part of release acceptance (`RELEASE-LIVE`).
