# Installing WeObserveIt

WeObserveIt is the Observe edition of WeManageIt: metrics, logs and traces, dashboards, alert rules, SLOs and external data sources, as an app of its own. It is the same Core as the full WeManageIt, started as the `observe` edition ([Editions](EDITIONS.md)), so it has the same sign-in, users and security, audit trail, alerts and notification channels, executions, in-app upgrades and database snapshots. It runs with Docker Compose: Core and its PostgreSQL database, which also stores the telemetry, and optionally agents on your Servers.

## What You Need

- A Linux host with Docker Engine and the Compose plugin.
- Access to `registry.wehostit.org`, the public registry of WeManageIt's images. It needs no login. The Compose file reads the registry from `WMI_REGISTRY`; its default is a placeholder that does not resolve, so set it as below.
- Port 9387 open to the people who use WeObserveIt and to everything that sends it telemetry: agents, OpenTelemetry SDKs and collectors, and Prometheus remote write.
- Disk for the database: see [Storage](#storage).

## Install

1. In a directory of its own on the host, download `compose.observe.yaml` from the [public GitHub repository](https://github.com/WeHostIt-org/WeManageIt):

   ```sh
   curl -fLO https://raw.githubusercontent.com/WeHostIt-org/WeManageIt/main/compose.observe.yaml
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
   docker compose -f compose.observe.yaml up -d
   ```

5. Open `https://<host>:9387`. WeObserveIt serves HTTPS with a certificate from its own authority; set `TLS_HOSTNAMES` (the names and addresses people, agents and senders use) or `TLS_ACME_DOMAINS` in `.env` as in [TLS](TLS.md). Set Up WeObserveIt asks for the setup token from the log:

   ```
   docker compose -f compose.observe.yaml logs app | grep "setup token"
   ```

   and creates the first administrator.

WeObserveIt opens on Dashboards. Settings → About says which app this is and what it runs.

## What the Compose File Runs

| Service | What it is |
|---|---|
| `app` | WeObserveIt: the `weobserveit` image, on port 9387. Telemetry arrives on the same port. It has no access to the host's Docker engine unless you add `compose.docker.yaml` ([below](#other-machines-and-the-docker-engine)), which only in-app upgrades need. |
| `db` | PostgreSQL 18 with pgvector, the same image as the full WeManageIt's, reached only through a Unix socket. It holds the settings, users and every stored metric, log line and span, with 256 MiB of shared memory for queries over long ranges (`DB_SHM_SIZE` changes it). |

Unlike the full WeManageIt's `compose.yaml`, there is no bundled runner and no file-sharing port: WeObserveIt runs neither.

### Other machines and the Docker engine

Only this host can open port 9387 until `.env` says otherwise:

```sh
WMI_BIND=192.0.2.10                                # this host's address, or 0.0.0.0 for all of them
COMPOSE_FILE=compose.observe.yaml:compose.docker.yaml   # only to give it this host's Docker engine
```

The second line is as much as root on this host, for everyone who administers it. `compose.docker.yaml` says what it does. With `COMPOSE_FILE` set, leave `-f compose.observe.yaml` out of the commands here.

## Sending Telemetry

Everything is sent to WeObserveIt's address with an ingest token (**Observe → Ingestion → Tokens**), as `Authorization: Bearer wmi_ingest_…`:

| What | Where |
|---|---|
| OpenTelemetry over HTTP | `https://<host>:9387/otlp/v1/metrics`, `/otlp/v1/logs`, `/otlp/v1/traces` |
| Prometheus remote write | `https://<host>:9387/ingest/v1/write` |
| Prometheus text import | `https://<host>:9387/ingest/v1/import/prometheus` |
| Scrape jobs | WeObserveIt or an agent reads Prometheus `/metrics` endpoints you list, or finds through HTTP service discovery |
| Data kept elsewhere, such as in Prometheus or Loki | Read in place as external data sources (**Observe → Data Sources** lists the kinds) |

**Ingestion → OTLP and Remote Write** lists the addresses and writes configuration for an OpenTelemetry Collector or Grafana Alloy you run yourself. See [Observability](OBSERVABILITY.md#ingestion) for the details.

## Agents (Optional)

Agents on your Servers send their host's metrics and its container and journal logs, and can scrape targets only they reach. WeObserveIt uses the same agent image as the full WeManageIt.

1. In WeObserveIt, open **Servers** and create an onboarding key.
2. On the Server, use `compose.agent.yaml` ([Agent setup](AGENT-SETUP.md#docker-container)) with its `image:` line set to `<your registry>/agent:<the same version as WeObserveIt>`, `-core=` set to WeObserveIt's address, and the key in `./secrets/enrollment.key`.
3. Approve the Server when it appears. Its telemetry shows on its page (the Observe tab) and in Explore; **Observe → Ingestion → Agents** sets which logs it collects.

Keep agents at WeObserveIt's version; **Settings → Updates & Platform → Versions** upgrades them after WeObserveIt.

## Databases

**Infrastructure → Databases** watches PostgreSQL, Valkey and Redis servers live, Core's own included. WeObserveIt does not read servers' containers, so add each database by address, directly or through a Server's agent ([Databases](DATABASES.md)).

## Network Quality

**Observe → Network Quality** measures latency, loss and jitter between the Servers whose agents run network probes, and to external targets ([Network Quality](NETWORK-QUALITY.md)). Start those agents with `-network-probes`.

## Errors

**Observe → Errors** groups the errors your applications report into issues, with the code, the release and what happened before ([Errors](ERROR-TRACKING.md)).

## Web Analytics

**Observe → Web Analytics** counts visits of your websites from a line in their pages or from a Server's access log, without cookies or identities ([Web Analytics](WEB-ANALYTICS.md)).

## What WeObserveIt Leaves Out

WeObserveIt has every part of the full WeManageIt's Observe and Dashboards except those that need Core add-ons or parts it does not run. Core refuses them through the API as well as in the app ([Editions](EDITIONS.md#enforced-by-core)):

- **Storage engines.** Metrics, logs and traces are kept in PostgreSQL. VictoriaMetrics, VictoriaLogs and Jaeger, as Core add-ons or at an address, are for the full WeManageIt.
- **Collectors.** The Alloy Gateway is a Core add-on, so OTLP over gRPC and syslog are not received; send OTLP over HTTP, or run your own collector that sends OTLP over HTTP.
- **Profiles.** Continuous profiles are kept by the Pyroscope add-on; the Profiles page is not shown.
- **Discovery from a Server's containers** in scrape jobs; list targets or use HTTP service discovery instead.
- **Dashboard widgets** that show what WeObserveIt does not run: Monitor list, Verdict, My approvals, Delivery metrics and Servers. A dashboard made in the full WeManageIt keeps them, and they say they are not included.
- **Metrics read in place** from Server monitoring, Kubernetes and uptime history (`wmi_host_*`, `wmi_kube_*`, `wmi_uptime_*`), and muting alert rules during Status maintenance windows.

## Storage

Telemetry lives in the database volume (`postgres-data`). How much it needs depends on what you send and how long you keep it: set retention under **Observe → Telemetry Storage → Retention** (by default 15 days of raw metrics, 90 days at 5 minutes, 400 days hourly, 7 days of logs and 3 days of traces). Data is kept in partitions that are dropped whole, so expiry does not slow the database.

To size the disk, start with the defaults, watch **Telemetry Storage → Usage** for a few days, and allow for:

- the metric, log and trace storage it shows, grown in step with longer retention;
- room for one database snapshot (**Backups**) next to it, if you keep snapshots on the same disk;
- PostgreSQL's own overhead, with at least 20 % free.

The **Thresholds** panel says when an installation goes beyond what PostgreSQL handles comfortably (for example more than 50 000 active series, 5 000 samples a second, 5 million log lines a day or 100 spans a second). Then shorten retention, give the database more memory and faster disk, or move to the full WeManageIt, which can switch each signal to an engine ([Observability](OBSERVABILITY.md#bigger-installations)).

## Upgrades

- **In the app** (with the Docker socket mounted and `WMI_TAG=latest`): **Settings → Updates & Platform → Versions**. WeObserveIt installs only the newest signed `weobserveit` image of the release, the same way the full WeManageIt does ([Upgrades](UPGRADES.md#in-app-upgrades)).
- **By hand:** set `WMI_TAG` to the new version, then

  ```
  docker compose -f compose.observe.yaml pull app
  docker compose -f compose.observe.yaml up -d app
  ```

Each version of WeObserveIt is released together with WeManageIt, under the same version number; the [upgrade notes](UPGRADES.md#upgrade-notes) apply to both.

## Move to the Full WeManageIt

WeObserveIt and the full WeManageIt share one database schema, so you can move up on the same database and keep everything: telemetry, dashboards, rules, data sources, users and alerters.

1. Take a database snapshot first, on the **Backups** page ([Database backup and restore](BACKUPS.md)).
2. In `.env`, add

   ```
   WMI_IMAGE=server
   ```

   which runs the full WeManageIt's `server` image instead of `weobserveit`. (Setting `WMI_EDITION=full` with the `weobserveit` image also works, but that image lacks the tools some parts need, such as Trivy and Helm.)
3. `docker compose -f compose.observe.yaml up -d app`.

The full WeManageIt opens on Overview, with every part available; the parts WeObserveIt did not run start empty. Storage engines, the Alloy Gateway and Profiles are then available from **Integrations → Marketplace → Core Add-Ons**. The bundled runner and file sharing's SFTP port are in the full WeManageIt's `compose.yaml`; add them from there if you need them. In-app upgrades then follow the `server` image.

### Moving Back

Setting `WMI_IMAGE` back to `weobserveit` works, on the same database, and deletes nothing. When the full WeManageIt left data WeObserveIt does not run (such as stacks, uptime monitors, Core add-ons or workspaces), WeObserveIt logs a warning at start-up and shows an **Inactive data** warning in Instance health until an administrator acknowledges it. That data stays in the database, inactive, and is active again when you move back up ([Switching Editions](EDITIONS.md#switching-editions)).

A signal that the full WeManageIt stored in an engine keeps being written there, but WeObserveIt cannot switch it to another engine: under **Telemetry Storage → Engines**, **Change** only moves it back to PostgreSQL. Do that before moving back if you will not keep the engine running.
