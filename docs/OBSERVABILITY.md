# Observability

The **Observe** area keeps and shows WeManageIt's own metrics, logs and traces, reads the monitoring systems you already run, alerts on them, and imports Grafana dashboards. Dashboards themselves stay in the **Dashboard** area: observability panels are dashboard widgets. The design and its decisions are in [docs/design/observability-workspace.md](design/observability-workspace.md).

## What WeManageIt stores

| Signal | Where it comes from | Kept (Postgres defaults) |
|---|---|---|
| Metrics | Agents (node_exporter and cAdvisor names), Core itself (`job="wemanageit"`), scrape jobs, OpenTelemetry (OTLP/HTTP), Prometheus remote write, text import; history of servers, Kubernetes and uptime monitors read in place as `wmi_host_*`, `wmi_kube_*` and `wmi_uptime_*` | 15 days raw, 90 days at 5 minutes, 400 days hourly |
| Logs | Core's service logs, agent container and journal logs (warnings and errors by default), log files you allow, OpenTelemetry logs | 7 days |
| Traces | Core's own requests and executions (10 % of traces), OpenTelemetry traces | 3 days |

Retention is set under **Observe → Telemetry storage**. Data is kept in Postgres in partitions that are dropped whole, so retention never slows the database.

### Bigger installations

Telemetry storage shows when an instance outgrows Postgres (for example more than 50 000 active series, 5 000 samples a second, 5 million log lines a day or 100 spans a second) and recommends an engine. Install it from **Marketplace → Core add-ons** (VictoriaMetrics, VictoriaLogs, Jaeger v2, or VictoriaTraces as an experiment) or point at an existing one, then choose **Use as … store**. With **Copy history**, WeManageIt writes to both while it copies the past, then reads from the engine. The engines are reached only by Core, on a private address; people never query them directly.

## Who sees what

Every query runs as the person asking. WeManageIt's own data carries the server it came from (`wmi_environment`) and the workspace (`wmi_tenant`), set from the sender's identity, never from the payload; the query engine adds the caller's servers to every selector after parsing, so no query text can widen it. In resource mode you see the servers you may read; logs also need the logs permission on the server, as container logs do. External data sources list the people and groups who may query them (everyone with access to Observe when the list is empty); administrators can always query.

Rights: **Observability administration** (`observability.admin`) manages data sources, ingestion, storage, correlations and migrations; **Alerting and SLOs** (`observability.write`) manages rules, silences, SLOs and organization-wide annotations.

## Explore

Pick a data source, write a query (or build one: PromQL has a builder, LogQL a label browser, traces search by service, span, duration and status), and run it with Shift+Enter. Logs show a volume chart and the lines, with live tail; traces open as a waterfall. Split view compares two queries on the same time range. Your history is kept 14 days (starred entries until you remove them). **Add to dashboard** saves the query as a panel.

WeManageIt's PromQL covers what dashboards use (selectors, range functions, aggregations, binary operators with vector matching, subqueries, `histogram_quantile`, date and label functions). Anything outside it fails with an error that names the feature; with VictoriaMetrics as the metrics store, those queries pass through. LogQL covers stream selectors, line filters, `json`, `logfmt`, `regexp`, `pattern`, label filters, `line_format`, `label_format`, `drop`, `keep`, `unwrap` and metric queries. Traces accept a trace ID or a simple TraceQL filter such as `{ resource.service.name = "web" && duration > 500ms }`.

## Data sources

Built in: **WeManageIt metrics**, **logs**, **traces**, **inventory** (servers, alerts, monitors, the service map and more as tables) and **events** (annotations from alerts, jobs and incidents). You can add Prometheus, VictoriaMetrics, Loki, InfluxDB (InfluxQL or SQL), PostgreSQL, MySQL, Elasticsearch or OpenSearch, CloudWatch, Zabbix 7, JSON over HTTP, Jaeger and Tempo.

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

Create ingest tokens under **Observe → Ingestion → Tokens** (shown once). A token is bound to a server or workspace and to the signals it may send; its data is labelled with that server whatever the payload says. gRPC OTLP is not served; put an OpenTelemetry Collector in front.

**Scrape jobs** collect Prometheus endpoints, either from Core (through the guard) or from an agent on the target's network. **Agent logs** are set per server: warnings and errors (the default), everything, or nothing; file sources must be under directories you allow, secrets in log lines are masked before they leave the server, and some paths (`/etc/shadow`, SSH keys, WeManageIt's state) are never readable.

## Alerting

Alert rules query any source that supports it, combine results with expressions (math, reduce, resample, threshold and Grafana's classic conditions), and fire after a pending period. A firing rule raises an ordinary WeManageIt alert (type `observability_rule`), so Alerters deliver it and Incidents' rules can route it by label (`label.<name>` in the alert's details). **Silences** stop instances from raising alerts while they match; rules can also be muted during maintenance windows. Recording rules write their results back as metrics. Prometheus rule files and Grafana alerting provisioning files import under **Alert rules → Import**.

**SLOs** take a good/total ratio or a threshold over any metric, a target and a window; WeManageIt generates the recording rules and multi-window burn-rate alerts and reports the error budget.

## Dashboards

Observability panels (time series, stat, gauge, bar gauge, bar chart, table, heatmap, histogram, logs, traces, node graph, geomap, state timeline, status history, text, alert list, pie chart, dashboard list, annotation list) are widgets of the Dashboard area, with Grafana's variables, transformations, field options, thresholds, value mappings and overrides. Dashboards can use a 24-column grid, rows that collapse and repeat, folders with permissions, library panels and versions. Colours from imported dashboards are mapped to the palette unless **Keep original colours** is on.

Sharing is for signed-in people only: links, and **snapshots** that store the data you see now for anyone signed in with the link (up to 30 days). **Scheduled reports** send a link to a fresh snapshot and CSV of chosen panels to Alerters.

## Coming from Grafana

- **Import a dashboard:** Dashboard → Import, paste the JSON or give a Grafana.com ID (when an administrator has allowed fetching from grafana.com), map its data sources, read the per-panel report, and import. Agents use node_exporter metric names, so Node Exporter dashboards work with WeManageIt's own metrics.
- **Migrate an instance:** Observe → Data sources → Migrate from Grafana reads folders, dashboards, data sources (enter their secrets again; Grafana never returns them), library panels, alert rules and contact points with a service account token. Contact points become Alerters; notification policies are listed for you to recreate as Incidents rules.
- **Keep Grafana while you move:** WeManageIt answers Prometheus (`/api/prom/api/v1/…`) and Loki (`/api/loki/loki/api/v1/…`) query APIs with an API key, scoped to its owner, so an existing Grafana can read from it.
