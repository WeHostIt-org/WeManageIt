# Installing WeMonitorIt

WeMonitorIt is the Status edition of WeManageIt: uptime monitors, status pages, vantage points, and [incidents and on-call](INCIDENTS.md), as an app of its own, with a [Start page](START-PAGE.md) for your links. It is the same Core as the full WeManageIt, started as the `status` edition ([Editions](EDITIONS.md)), so it has the same sign-in, users and security, audit trail, alerts and notification channels, executions, in-app upgrades and database snapshots. It runs with Docker Compose: Core and its PostgreSQL database, and optionally agents on other hosts.

## What You Need

- A Linux host with Docker Engine and the Compose plugin.
- Access to `registry.wehostit.org`, the public registry of WeManageIt's images. It needs no login. The Compose file reads the registry from `WMI_REGISTRY`; its default is a placeholder that does not resolve, so set it as below.
- Port 9387 open to the people who use WeMonitorIt, and to agents. Status pages on their own domains also need ports 80 and 443 when WeMonitorIt gets their certificates from Let's Encrypt (see [Status pages](STATUS-PAGES.md)).

## Install

1. In a directory of its own on the host, download `compose.status.yaml` from the [public GitHub repository](https://github.com/WeHostIt-org/WeManageIt):

   ```sh
   curl -fLO https://raw.githubusercontent.com/WeHostIt-org/WeManageIt/main/compose.status.yaml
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
   docker compose -f compose.status.yaml up -d
   ```

5. Open `https://<host>:9387`. WeMonitorIt serves HTTPS with a certificate from its own authority; set `TLS_HOSTNAMES` (the names and addresses you use) or `TLS_ACME_DOMAINS` in `.env` as in [TLS](TLS.md). Set Up WeMonitorIt asks for the setup token from the log:

   ```
   docker compose -f compose.status.yaml logs app | grep "setup token"
   ```

   and creates the first administrator.

WeMonitorIt opens on Monitors. Settings → About says which app this is and what it runs.

## What the Compose File Runs

| Service | What it is |
|---|---|
| `app` | WeMonitorIt: the `wemonitorit` image, on port 9387. It has no access to the host's Docker engine unless you add `compose.docker.yaml` ([below](#other-machines-and-the-docker-engine)), which container monitors on this host (Status → Docker Sockets) and in-app upgrades need. |
| `db` | PostgreSQL 18 with pgvector, the same image as the full WeManageIt's, reached only through a Unix socket. |

Unlike the full WeManageIt's `compose.yaml`, there is no bundled runner and no file-sharing port: WeMonitorIt runs neither.

### Other machines and the Docker engine

Only this host can open port 9387 until `.env` says otherwise:

```sh
WMI_BIND=192.0.2.10                                # this host's address, or 0.0.0.0 for all of them
COMPOSE_FILE=compose.status.yaml:compose.docker.yaml   # only to give it this host's Docker engine
```

The second line is as much as root on this host, for everyone who administers it. `compose.docker.yaml` says what it does. With `COMPOSE_FILE` set, leave `-f compose.status.yaml` out of the commands here.

## Agents (Optional)

Monitors are checked from WeMonitorIt itself. Agents on other hosts add vantage points: places checks also run from, so an outage is confirmed from more than one network, and WeMonitorIt's own network trouble is not mistaken for one ([Vantage points](STATUS.md#vantage-points)). WeMonitorIt uses the same agent image as the full WeManageIt.

1. In WeMonitorIt, open **Servers** and create an onboarding key.
2. On the other host, use `compose.agent.yaml` ([Agent setup](AGENT-SETUP.md#docker-container)) with its `image:` line set to `<your registry>/agent:<the same version as WeMonitorIt>`, `-core=` set to WeMonitorIt's address, and the key in `./secrets/enrollment.key`.
3. Approve the Server when it appears, and choose it under **Status → Vantage Points**.

Keep agents at WeMonitorIt's version; **Settings → Updates & Platform → Versions** upgrades them after WeMonitorIt.

## What WeMonitorIt Checks

Every monitor type of the full WeManageIt's Status, except those that check what only the full WeManageIt manages: Compose stack, Kubernetes workload and Swarm service monitors. Containers are checked through Docker socket hosts (Status → Docker Sockets: this host's socket, or another host's through a read-only socket proxy). Servers with agents can be checked as a whole. WeMonitorIt refuses to save a monitor of a type it leaves out, in the app and through the API ([Editions](EDITIONS.md#enforced-by-core)).

## Upgrades

- **In the app** (with the Docker socket mounted and `WMI_TAG=latest`): **Settings → Updates & Platform → Versions**. WeMonitorIt installs only the newest signed `wemonitorit` image of the release, the same way the full WeManageIt does ([Upgrades](UPGRADES.md#in-app-upgrades)).
- **By hand:** set `WMI_TAG` to the new version, then

  ```
  docker compose -f compose.status.yaml pull app
  docker compose -f compose.status.yaml up -d app
  ```

Each version of WeMonitorIt is released together with WeManageIt, under the same version number; the [upgrade notes](UPGRADES.md#upgrade-notes) apply to both.

## Move to the Full WeManageIt

WeMonitorIt and the full WeManageIt share one database schema, so you can move up on the same database and keep everything: monitors, status pages, users, alerters and history.

1. Take a database snapshot first, on the **Backups** page ([Database backup and restore](BACKUPS.md)).
2. In `.env`, add

   ```
   WMI_IMAGE=server
   ```

   which runs the full WeManageIt's `server` image instead of `wemonitorit`. (Setting `WMI_EDITION=full` with the `wemonitorit` image also works, but that image lacks the tools some parts need, such as Trivy and Helm.)
3. `docker compose -f compose.status.yaml up -d app`.

The full WeManageIt opens on Overview, with every part available; the parts WeMonitorIt did not run start empty. The bundled runner and file sharing's SFTP port are in the full WeManageIt's `compose.yaml`; add them from there if you need them. In-app upgrades then follow the `server` image.

### Moving Back

Setting `WMI_IMAGE` back to `wemonitorit` works, on the same database, and deletes nothing. When the full WeManageIt left data WeMonitorIt does not run (such as stacks, Kubernetes clusters, Flows or workspaces), WeMonitorIt logs a warning at start-up and shows an **Inactive data** warning in Instance health until an administrator acknowledges it. That data stays in the database, inactive, and is active again when you move back up ([Switching Editions](EDITIONS.md#switching-editions)).
