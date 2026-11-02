# Observability

The **Observe** area keeps and shows WeManageIt's own metrics, logs and traces, reads the monitoring systems you already run, alerts on them, and imports Grafana dashboards. Dashboards themselves stay in the **Dashboard** area: observability panels are dashboard widgets (see [Dashboards](DASHBOARDS.md)). The design and its decisions are in [docs/design/observability-workspace.md](design/observability-workspace.md).

## Pages

Each Observe page has its own link, `#observe/<name>`. Explore keeps its queries in the link after `?`, so a link reopens the same queries.

| Page | Link | What it is for |
|---|---|---|
| **Explore** | `#observe/explore` | Ad hoc queries against any data source, with split view, query history and live tail ([below](#explore)) |
| **Metrics Browser** | `#observe/metrics` | Search metric names, see a metric's labels, an overall chart and small multiples broken down by its labels. Administrators also see **Cardinality**: the metrics with the most series and the labels with the most values |
| **Logs Browser** | `#observe/logs` | Services (or any label) found in the logs, volume by level over time, the latest lines of a chosen service, and the labels with the most values |
| **Traces** | `#observe/traces` | Services with their requests, errors and p95 duration, the **Service Graph** of calls between them, and **Trace Search** by service, span name, minimum duration and errors only |
| **Alert Rules** | `#observe/rules` | Alerting and recording rules by folder and group, with their state, health and last evaluation ([Alerting](#alerting)) |
| **Silences** | `#observe/silences` | Silences that keep matching alerts from notifying |
| **SLOs** | `#observe/slos` | Service level objectives, what they achieved and the error budget left |
| **Data Sources** | `#observe/datasources` | The sources Explore, dashboards and rules read, with their health ([Data sources](#data-sources)) |
| **Ingestion** | `#observe/ingestion` | Administrators: tabs **Agents**, **OTLP and Remote Write**, **Tokens**, **Scrape Jobs** and **Stats** ([Ingestion](#ingestion)) |
| **Telemetry Storage** | `#observe/storage` | Administrators: thresholds, the engine per signal, installed storage add-ons and retention ([What WeManageIt stores](#what-wemanageit-stores)) |
| **Correlations** | `#observe/correlations` | Administrators: links from a field in one source's results to a query on another ([Correlations](#correlations)) |
| **Snapshots** | `#observe/snapshots` | Dashboard snapshots you made (every snapshot, for administrators), and **Open a snapshot link** ([Snapshots](#snapshots)) |

Every browser page has **Open in Explore**, which carries its query over.

## How it fits together

- **Core add-ons store the data at scale.** By default everything is kept in Postgres. VictoriaMetrics, VictoriaLogs, Jaeger v2 and VictoriaTraces are [Core add-ons](ADDONS.md) that Telemetry Storage can switch a signal to.
- **Dashboards show it.** Observability panels are Dashboard widgets that run their queries through the same query engine as Explore; **Add to Dashboard** in Explore saves a query as a panel.
- **Alerts carry it to people.** A firing alert rule or SLO burn-rate alert raises an ordinary WeManageIt alert, which [Alerters](ALERTS.md) deliver.
- **Incidents page someone.** [Incident rules](INCIDENTS.md#where-incidents-come-from) can turn those alerts into incidents, matching on their labels, and page the on-call person.

[Alerts](ALERTS.md#from-a-check-to-a-page) shows the whole path from a check to a page.

## What WeManageIt stores

| Signal | Where it comes from | Kept (Postgres defaults) |
|---|---|---|
| Metrics | Agents (node_exporter and cAdvisor names), Core itself (`job="wemanageit"`), scrape jobs, OpenTelemetry (OTLP/HTTP), Prometheus remote write, text import; history of servers, Kubernetes and uptime monitors read in place as `wmi_host_*`, `wmi_kube_*` and `wmi_uptime_*` | 15 days raw, 90 days at 5 minutes, 400 days hourly |
| Logs | Core's service logs, agent container and journal logs (warnings and errors by default), log files you allow, OpenTelemetry logs | 7 days |
| Traces | Core's own executions (10 % of traces; its API and outbound requests only while OpenTelemetry export is on), OpenTelemetry traces | 3 days |

Retention is set under **Observe → Telemetry Storage → Retention**: raw samples up to 400 days, each rollup at least as long as the one before, logs up to 400 days and traces up to 90. The same form sets the **Default agent log collection** (warnings and errors, everything, or off). Data is kept in Postgres in partitions that are dropped whole, so retention never slows the database. Retention applies to the Postgres store; engines keep their own.

### Bigger installations

Telemetry Storage's **Thresholds** panel shows when an instance outgrows Postgres (for example more than 50 000 active series, 5 000 samples a second, 5 million log lines a day or 100 spans a second) and recommends an engine. Install one from **Integrations → Marketplace → Core Add-Ons** (VictoriaMetrics, VictoriaLogs, Jaeger v2, or VictoriaTraces as an experiment). It then appears under **Installed Add-Ons** with **Use as … Store**. You can also choose **Change** on a signal under **Engines** and point at an existing engine by address. With **Copy existing data to the new store**, WeManageIt writes to both while it copies the past, then reads from the engine. Changing a store asks you to confirm your sign-in. The engines are reached only by Core, on a private address; people never query them directly.

## Who sees what

Every query runs as the person asking. WeManageIt's own data carries the server it came from (`wmi_environment`) and the workspace (`wmi_tenant`), set from the sender's identity, never from the payload; the query engine adds the caller's servers to every selector after parsing, so no query text can widen it. In resource mode you see the servers you may read; logs also need the logs permission on the server, as container logs do. External data sources list the people and groups who may query them (everyone with access to Observe when the list is empty); administrators can always query.

Rights ([Permissions](PERMISSIONS.md)): **Observability administration** (`observability.admin`) manages data sources, ingestion, storage, correlations and migrations; **Alerting and SLOs** (`observability.write`) manages rules, silences, SLOs and organization-wide annotations. The Ingestion, Telemetry Storage and Correlations pages open for administrators only.

## Explore

Pick a data source, write a query (or build one: PromQL has a builder, LogQL a label browser, traces search by service, span, duration and status), and run it with Shift+Enter. Logs show a volume chart and the lines, with **Live Tail**; traces open as a waterfall. **Split** compares two queries on the same time range. **Query History** keeps your queries 14 days (starred entries until you remove them). **Add to Dashboard** saves the query as a panel.

**Related**: when a result names a Server, Stack or container through its labels, Explore offers it. A row of **Related** buttons under the run controls lists the objects the results name; a log line's details and a span's details have a **Related** button. Each opens a dialog with the object's page, its **Logs**, **Metrics** and **Traces** in Explore over the same time range, and its recent deploys. The charts in Explore mark the deploys of the objects the results name.

WeManageIt's PromQL covers what dashboards use (selectors, range functions, aggregations, binary operators with vector matching, subqueries, `histogram_quantile`, date and label functions). Anything outside it fails with an error that names the feature; with VictoriaMetrics as the metrics store, those queries pass through. LogQL covers stream selectors, line filters, `json`, `logfmt`, `regexp`, `pattern`, label filters, `line_format`, `label_format`, `drop`, `keep`, `unwrap` and metric queries. Traces accept a trace ID or a simple TraceQL filter such as `{ resource.service.name = "web" && duration > 500ms }`; `resource.wmi_environment` matches the sending Server and other `resource.<attribute>` conditions match the span's resource.

## Inventory and Observe

Every Server, Stack and container page has an **Observe** tab. It needs no setup, because WeManageIt labels the data itself:

| Object | Metrics | Logs | Traces |
|---|---|---|---|
| Server | host CPU and memory: `node_*{wmi_environment="<id>"}` | `{wmi_environment="<id>"}` | `{ resource.wmi_environment = "<id>" }` |
| Stack | containers: `container_*{wmi_environment="<id>", container_label_com_docker_compose_project="<stack>"}` | `{wmi_environment="<id>", compose_project="<stack>"}` | adds `resource.service.namespace = "<stack>"` |
| Container | containers: `container_*{wmi_environment="<id>", name="<container>"}` | `{wmi_environment="<id>", container="<container>"}` | adds `resource.container.name = "<container>"` |

`wmi_environment` is the Server's ID, set from the sender (agent or ingest token). Agents label container logs with `container`, `compose_project` and `compose_service`, and container metrics cAdvisor-style (`name`, `container_label_com_docker_compose_project`). OpenTelemetry logs with the resource attribute `container.name` get the same `container` label. For traces, set `service.namespace` to the Stack's name (for example `OTEL_RESOURCE_ATTRIBUTES=service.namespace=shop`); the OpenTelemetry Docker resource detector sets `container.name`.

The tab shows the last hour (change it with the time picker); it refreshes every 30 seconds or on the Server's refresh interval. Each panel has **Open in Explore** with the same query. The Stack and container **Logs** tabs, which read the engine live, also have **Open in Explore** for the stored lines.

**Deploys**: the events source (`wmi-annotations`) has a `deploys` type: Compose operations, container creation and replacement, applied image updates, template deploys and moves. Its `environment` (a Server's ID or name), `stack` and `container` fields narrow it to one object; a container's deploys include its Stack's. The Observe tabs mark the object's deploys on their charts and list them under **Recent Deploys**. Every dashboard with Observe panels gets a **Deploys** annotation, on by default and switchable like the others; it follows a single-valued `server` (or `environment`, `wmi_environment`), `stack` (or `compose_project`) or `container` variable. Deploys and the `jobs` type need the right to list executions; without it they are empty rather than an error.

`npm run test:inventory-observe` (in `web/`, with `WMI_BASE_URL` and `WMI_SETUP_TOKEN` for a fresh workspace) checks that each Observe tab opens Explore with its scoped query, that a Stack's deploy is listed and marked, and that a stored log line offers Related.

## Data sources

Built in: **WeManageIt metrics**, **logs**, **traces**, **inventory** (servers, alerts, monitors, the service map and more as tables) and **events** (annotations from alerts, jobs, deploys and incidents). With **Add a Data Source** you can add Prometheus, VictoriaMetrics, Loki, InfluxDB (InfluxQL or SQL), PostgreSQL, MySQL, Elasticsearch or OpenSearch, CloudWatch, Zabbix 7, JSON over HTTP, Jaeger and Tempo. **Test** checks a source and shows its health.

- Credentials are sealed and never shown again; changing them, allowing private network addresses or routing through an agent asks you to confirm your sign-in.
- Every connection goes through Core's outbound guard: cloud metadata addresses are never reachable, private addresses only when allowed for that source, and a redirect from a public address to a private one is refused.
- SQL sources run read-only transactions with a timeout and a row limit; use a read-only database user as well.
- A source can use a plugin connection's credential (Zabbix, AWS) when the plugin offers it, so the secret is entered once.

## Ingestion

| Sender | Endpoint | Authentication |
|---|---|---|
| OpenTelemetry Collector, SDKs | `POST /otlp/v1/metrics`, `/otlp/v1/logs`, `/otlp/v1/traces` (protobuf or JSON, gzip) | `Authorization: Bearer wmi_ingest_…` |
| Prometheus, Alloy, vmagent, Telegraf, k6 | `POST /ingest/v1/write` (remote write 1.0) | same |
| Scripts | `POST /ingest/v1/import/prometheus` (exposition text) | same |

Create ingest tokens under **Observe → Ingestion → Tokens** (shown once). A token is bound to a server or workspace and to the signals it may send; its data is labelled with that server whatever the payload says. **OTLP and Remote Write** has ready-to-copy OpenTelemetry Collector and Prometheus `remote_write` configurations. gRPC OTLP is not served; put an OpenTelemetry Collector in front.

**Scrape Jobs** collect Prometheus endpoints, either from Core (through the guard) or from an agent on the target's network; **Targets** shows each target's last scrape. **Agents** sets log collection per server: warnings and errors (the default), everything, or nothing; file sources must be under directories you allow, secrets in log lines are masked before they leave the server, and some paths (`/etc/shadow`, SSH keys, WeManageIt's state) are never readable. **Stats** shows active series by source.

## Alerting

Alert rules query any source that supports it, combine results with expressions (math, reduce, resample, threshold and Grafana's classic conditions), and fire after a pending period. **Preview** in the rule editor shows the instances the rule would produce now. A firing rule raises an ordinary WeManageIt alert (type `observability_rule`, **Observe alert rule** in Alerters), so Alerters deliver it and incident rules can route it by label (`label.<name>` in the alert's details). **Silences** keep matching instances from notifying; rules can also be muted during [maintenance windows](STATUS.md#maintenance) from **Status → Maintenance**. Recording rules write their results back as metrics. Prometheus rule files and Grafana alerting provisioning files import under **Alert Rules → Import**.

**SLOs** take a good/total ratio or a threshold over any metric, a target and a window of 7 to 30 days; WeManageIt generates the recording rules and multi-window burn-rate alerts and reports the error budget.

## Correlations

A correlation turns a field in one data source's results into a link to a query on another, for example from a log line's `traceId` to the trace in WeManageIt traces. **New Correlation** takes the source, the field, the target source and the target query as JSON, where `${field}` stands for the value. **Transformations** (a regular expression or logfmt) extract more variables from the field, and **Test** fills the query from a sample value with **Try it in Explore**.

## Snapshots

A snapshot freezes a dashboard with the data its panels showed, for every signed-in person who has the link, for up to 30 days. Take one from a dashboard's **Share → Snapshot**. Keys are stored only as a digest, so a snapshot opens from its link (paste it under **Open a snapshot link**). Each panel of an open snapshot has **Download CSV**. Deleting a snapshot stops its link working.

## Coming from Grafana

- **Import a dashboard:** **Manage Dashboards → Import**, paste the JSON or give a grafana.com dashboard ID (when an administrator has allowed fetching from grafana.com), map its data sources, read the per-panel report, and import. Agents use node_exporter metric names, so Node Exporter dashboards work with WeManageIt's own metrics. See [Dashboards](DASHBOARDS.md#grafana-dashboards).
- **Migrate an instance:** the API reads folders, dashboards, data sources (enter their secrets again; Grafana never returns them), library panels, alert rules and contact points with a Grafana service account token: `POST /api/observe/migrations/grafana` with the Grafana URL and token (Observability administration, with sign-in confirmation) reads a plan, `GET /api/observe/migrations/{id}` shows it, and `POST /api/observe/migrations/{id}/apply` carries it out. Contact points become Alerters; notification policies are listed for you to recreate as incident rules. There is no page for this yet.
- **Keep Grafana while you move:** WeManageIt answers Prometheus (`/api/prom/api/v1/…`) and Loki (`/api/loki/loki/api/v1/…`) query APIs with an API key, scoped to its owner, so an existing Grafana can read from it.
