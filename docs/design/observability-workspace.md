# Observability: Grafana parity inside WeManageIt

> **Status:** Built (v1.20.0, merged in !198 with the other core features, including the Core add-ons for VictoriaMetrics, VictoriaLogs and Jaeger). User docs: [Observability](../OBSERVABILITY.md).

Status: approved 2026-10-22 (see [Decisions](#15-decisions)). Built in phases (see [§13](#13-phases-and-merge-requests)), each phase its own merge request.

**Goal.** People who run Grafana next to WeManageIt can stop doing so. WeManageIt stores its own metrics, logs and traces and queries them. It reads the systems people already have (Prometheus, Loki, VictoriaMetrics, InfluxDB, SQL databases, Elasticsearch/OpenSearch, CloudWatch, Zabbix, JSON APIs). It draws them with Grafana's panel types, variables, transformations and overrides, alerts on them, and imports Grafana dashboards, including dashboards from Grafana.com by ID. All of this runs inside WeManageIt's permission model and on the modest VPS it already runs on.

Five rules shape the design:

1. **One dashboard system.** Observability panels are widget types of the existing [Dashboard workspace](dashboard-workspace.md) (`internal/modules/dashboards`). There is no second dashboard list, grid, sharing model or JSON format. A new **Observe** area holds what dashboards are not: Explore, alert rules, data sources, ingestion and storage.
2. **Everything is read as the viewer.** WeManageIt's own telemetry carries reserved `wmi_*` labels. The query engine injects the viewer's reach into every selector after parsing, so no query text can widen it. External data sources are resources with their own grants. Every outbound connection goes through the SSRF guard (`internal/probe/guard.go`), and every credential is sealed with `Vault.Seal`/`SealFor`.
3. **Postgres first, optional engines later.** A fresh install needs nothing beyond Postgres. VictoriaMetrics, VictoriaLogs and Jaeger v2 (with VictoriaTraces behind an experimental flag) are optional services that Core deploys and manages once an instance outgrows Postgres. Redis, Elasticsearch and OpenSearch are never required.
4. **Alerting evaluates here and pages elsewhere.** Observability evaluates rules and raises and resolves ordinary WeManageIt alerts (`alerts.Raise`/`Resolve`). Alerters deliver them, and [Incidents and on-call](incidents-oncall.md) (sibling design) groups, escalates and pages through its incident rules. Silences before raising live here; routing, escalation and on-call live in Incidents.
5. **Small dependencies.** This follows the Platform rule ([platform.md](platform.md)): no Prometheus server library, OpenTelemetry SDK or AWS SDK. Core gets hand-written parsers and encoders over `net/http`. The agent binary keeps passing its size guard. The web app adds one small charting library, uPlot (§7.4).

## Contents

1. [Where it fits](#1-where-it-fits)
2. [Feature parity matrix](#2-feature-parity-matrix)
3. [Architecture](#3-architecture)
4. [Storage decision](#4-storage-decision)
5. [Ingestion](#5-ingestion)
6. [Query layer](#6-query-layer)
7. [Data sources](#7-data-sources)
8. [Data model and migrations](#8-data-model-and-migrations)
9. [API and spec.go entries](#9-api-and-specgo-entries)
10. [UI: pages and the panel editor](#10-ui-pages-and-the-panel-editor)
11. [Permissions and scoping](#11-permissions-and-scoping)
12. [Grafana import and migration](#12-grafana-import-and-migration)
13. [Phases and merge requests](#13-phases-and-merge-requests)
14. [Test plan](#14-test-plan)
15. [Decisions](#15-decisions)

## 1. Where it fits

### 1.1 What exists today

| Piece | Today | Consequence for this design |
|---|---|---|
| `dashboards` module (phase a merged) | Personal dashboards. Widgets are `{id,type,config}`, with a layout per breakpoint on a 12-column grid. `GET /api/dashboards/{id}/data` resolves each widget's API reads in process as the viewer (`data.go`, `read1`). Phase b (SSE hub, cache, filtering) is pending | Panels become widget types. Panel queries become a new data-key kind resolved by the query layer. The hub and cache from phase b carry panel refreshes |
| Dashboard design §4.13 / phase h | "Charts and the query builder": Metric chart, Stat, Meter, Heat map, a form-only builder, `dashboard_sources` (Prometheus/JSON) | **Superseded by this design.** Phase h becomes Observability phases O3 and O8. `dashboard_sources` is replaced by `obs_datasources` (§8). The form builder survives as the visual mode of the query editor |
| `monitoring` | `host_metrics` (CPU, memory, disk per server; 60 s; 30 days) with thresholds and `monitoring_alerts` | Kept as is. Exposed read-only as `wmi_host_*` series through a virtual adapter (§6.5). The richer agent metrics of §5.1 go to the new store |
| `metrics` + `internal/metrics` | Core's Prometheus exposition at `/metrics`, token-gated, off by default | Core scrapes its own registry in process into the store (§5.5). No network hop and no token needed |
| `opentelemetry` + `internal/tracing` | Exports Core's spans and service logs over OTLP/HTTP JSON to an external collector | Kept. A new **local sink** sends the same spans and logs to the store as well, so WeManageIt can show its own traces with no collector |
| `servicelogs` | `service_logs` table (source, level, message), retention prune, hourly S3 archive | Becomes one log stream family `{service="wemanageit", source=…}` in the log store (§5.6). The archive moves onto the log store in O4 |
| `uptime` (Status) | Monitors, beats, `uptime_stats` (minute/hour/day), vantage points, incidents on status pages | This **is** synthetic monitoring (§2.7). Stats are exposed as `wmi_uptime_*` virtual series |
| `alerts` | Alerters, `alerts`, deliveries | The one sink for rule signals: alerts of type `observability_rule` (§3.4), delivered by Alerters and picked up by Incidents |
| `kube_metrics` | Cluster, node, namespace CPU and memory; 1 min; 7 days | Virtual `wmi_kube_*` series |
| Web charts | `LineChart` (1–2 series, Show data table), `BarChart` | Kept for app pages. Panels use uPlot with the same summary and Show data table pattern (§10.6) |

### 1.2 Areas

| Area | Pages | Owner |
|---|---|---|
| **Dashboard** (existing) | Dashboards, with Grafana-grade panels as widgets; folders; library panels; playlists; snapshots | `dashboards` module, extended |
| **Observe** (new) | Explore (metrics, logs, traces), Alert rules, Recording rules, SLOs, Data sources, Ingestion, Storage, Correlations | New `observability` module |
| **Incidents** (sibling) | Incidents, incident rules (routing, grouping, suppression), escalation policies, on-call | Incidents design |
| **Status** (existing) | Synthetic checks and status pages | `uptime` |
| Search (sibling) | Global search; log hits come from this design's query layer | Search design |

### 1.3 Sibling interlocks

| Sibling | Interface | Who owns what |
|---|---|---|
| [Incidents and on-call](incidents-oncall.md) | One path: `alerts.Raise`/`alerts.Resolve` with key `obs:<fingerprint>`, type `observability_rule`, labels, annotations and generatorURL in `Details`. Incidents reads them through `alerts.OnChange` (§3.4) | Observability: rule evaluation, rule state, silences before raising, the alert list panel, and the Grafana importer (it maps contact points to Alerters and policies to incident rules). Alerts: the signal store and delivery (Alerters). Incidents: incident rules with `labelMatchers`, suppression, escalation, on-call and acknowledgement |
| [Search](search.md) | `query.Logs(ctx, reach, LogQuery{…}) (LogPage, error)` and `query.Tail(…)`, in process (contract in §6.3) | **Observability owns the log store and the log query engine** (LogQL subset, §6.3). Search owns the global box, the entity index and ranking, and calls `query.Logs` as its "logs" provider. Search's free text becomes `\|= "text"`. A hit deep-links to `#observe/explore?ds=wmi-logs&q=…` |
| [Service map and inventory](service-map-inventory.md) | The **WeManageIt inventory** data source (§7.2) reads the service map's entities and edges. The node graph panel and the trace service graph reuse the service map's graph renderer | Service map owns the inventory graph and its renderer. Observability adds trace-derived edges (`wmi_service_graph_*`) and offers them to the service map as an overlay |
| [Compliance and drift](compliance-drift.md) | Drift and compliance results as `wmi_compliance_*` virtual series and annotations | Compliance owns evaluation; Observability charts it |
| Plugins (Zabbix, AWS, CrowdSec and others) | Data sources stay built into Core (§7.3). A plugin may *offer* its connection for reuse (§15, Q6). Plugin `chart` sections stay dashboard widgets | Plugin sessions own their connections |

These interfaces were sent to the sibling sessions as proposals (shared notes: `obs-search-query-layer.md`). The design records them as agreed unless a sibling objects in review.

## 2. Feature parity matrix

**Verdicts.** **Match** means built to Grafana's level for the common cases. **Partial** means the useful core is built and named gaps are left. **Defer** means sensible but not in this plan's phases. **Skip** means not built, for the reason given. "Phase" refers to §13.

### 2.1 Dashboards and panels

| Grafana feature | Verdict | How / why | Phase |
|---|---|---|---|
| Dashboards (grid, rows, time picker, refresh, time zone, links, versions) | **Match** | The existing dashboard model gains a 24-column mode (Grafana's grid, so imports keep their layout), time zone, refresh choices, `now-…` relative ranges, hide time picker, dashboard links and version history (`dashboard_versions`) | O3 |
| Rows (collapsible, repeating) | **Match** | Section heading widget becomes a row that collapses and contains panels, with "repeat for" | O3 |
| Time series | **Match** | uPlot: lines, bars, points, stacking, fill, gradient by value only, not decoration (Graphite), log/linear/symlog axes, multiple axes, thresholds as lines or bands, legend as list or table with calcs, tooltip single/all, series overrides | O3 |
| Stat | **Match** | Value, sparkline, colour mode (value, background is offered as "tone" with icon and words), text mode, reduce calcs, multiple values | O3 |
| Gauge | **Match** | Drawn as a 270° arc **with** the value and the threshold name as text (decision 12), so state never depends on colour. The "Meter" style (horizontal bar) is offered as an alternative | O3 |
| Bar gauge | **Match** | Basic, LCD-style becomes segmented, gradient; horizontal and vertical; min/max/thresholds | O3 |
| Bar chart | **Match** | Categorical x, grouped or stacked, horizontal; value labels | O8 |
| Table | **Match** | Cell types (auto, colour text, colour background tone, gauge, sparkline, JSON, image, data links, actions), column filters, sort, pagination, footer reducers, column width, overrides by field | O3 |
| Heatmap | **Match** | From Prometheus histograms (`le` buckets) or calculated buckets; colour scheme from a sequential ramp that passes contrast; exemplars as points; the Show data table holds figures | O8 |
| Histogram | **Match** | Calculated buckets from series values, combine, bucket size/offset | O8 |
| Logs | **Match** | Log lines with level icon and word, time, labels, wrap, prettify JSON, dedupe, order, "show context", links to trace by `trace_id` | O4 |
| Traces | **Match** | Waterfall, span details (attributes, events, links, resource), critical path highlight, search within a trace, span filters | O7 |
| Node graph | **Match** | Reuses the service-map renderer; nodes with arc stats as text, edges with rate and error figures; data frames `nodes`/`edges` as in Grafana | O7 |
| Geomap | **Partial** | Markers, heatmap and route layers on a bundled offline world/country outline (Natural Earth 110 m, public domain). Tile basemaps only when an admin sets a tile URL (browser fetch, allowed by CSP per instance). No GeoJSON upload in the first cut | O14 |
| State timeline | **Match** | State bands per series, with value mappings to state names and icons | O8 |
| Status history | **Match** | Grid of periodic states with text in cells | O8 |
| Text | **Match** | Markdown (sanitized, already exists as a widget) and HTML **sanitized** to the status page allowlist; variables interpolated (escaped) | O3 |
| Alert list | **Match** | Rule states from `obs_alert_rule_state`, grouped by folder/label, and Incidents' open groups when Incidents ships | O9 |
| Pie chart | **Match** | Pie and donut, with labels **and** a legend table (Graphite: values never only by colour); "Other" bucket beyond N slices | O8 |
| Canvas | **Defer** | A free-form drawing surface with bound elements. Large editor, low use in imports, and hard to make accessible. Imports keep a placeholder with a link to the original JSON | — |
| Other built-ins: Dashboard list, Annotations list, News (RSS), Welcome, Flame graph, XY chart, Trend, Candlestick, Datagrid | Dashboard list and Annotations list **Match** (O8). News **Match** (existing Feed widget). Flame graph **Defer** (no profiling store). XY chart, Trend **Partial** via time series with a numeric x field (O8). Candlestick **Defer**. Datagrid **Skip** (it edits data in the browser) | | |
| Panel plugins from the Grafana catalog | **Skip** | They are JavaScript bundles that would run inside the authenticated app. Plugin API views and blocks remain the way to extend | — |

### 2.2 Variables and templating

| Feature | Verdict | How / why | Phase |
|---|---|---|---|
| Query variables | **Match** | Against any data source: `label_values(metric, label)`, `label_names()`, `metrics(regex)`, `query_result(expr)` for Prometheus-style sources; SQL query; LogQL label values; inventory lists (servers, monitors…). Regex filter and capture, sort, refresh on load or on time change, multi-value, include All (custom all value) | O3 |
| Custom, constant, textbox, interval (with auto), data source variables | **Match** | Interval auto uses steps and min interval like Grafana | O3 |
| Ad hoc filters | **Match** | Key/operator/value pills added to every query of the chosen data source. For PromQL they become injected label matchers; for LogQL, stream selectors; for SQL, a `$__adhocFilters` macro (not added silently) | O11 |
| Chained variables | **Match** | Dependency graph, cycle detection | O3 |
| Global variables (`$__interval`, `$__rate_interval`, `$__range`, `$__from/to` with formats, `$__dashboard`, `$__user.login`, `$__org`, `$timeFilter`) | **Match** | Same names, so imported queries run unchanged | O3 |
| Format options (`${var:csv}`, `regex`, `pipe`, `json`, `sqlstring`, `queryparam`, `raw`, `glob`, `lucene`, `percentencode`, `singlequote`, `doublequote`, `text`, `date`) | **Match** | Same syntax; SQL interpolation always quotes and escapes (`sqlstring`) unless `raw` is chosen explicitly and the data source allows it (§7.4) | O3 |
| Repeating panels and rows | **Match** | Horizontal or vertical repeat per value; cap of 48 repeats (as the dashboard design says) | O3 |
| Variables as URL parameters (`var-x=`) | **Match** | Same parameter names, so links from Grafana alerts keep working | O3 |

### 2.3 Transformations, overrides, thresholds, units

| Feature | Verdict | How / why | Phase |
|---|---|---|---|
| Transformations | **Match** for the common set | Add field from calculation (binary, reduce row, unary, cumulative, window), Concatenate, Config from query results, Convert field type, Extract fields (JSON, key=value, regex), Filter by name, Filter data by values, Filter by query, Format time, Group by, Grouping to matrix, Histogram, Join by field (outer, inner, OUTER tabular), Labels to fields, Limit, Merge, Organize fields (rename, reorder, hide), Partition by values, Reduce (series to rows, reduce fields), Rename by regex, Rows to fields, Series to rows, Sort by, Spatial (defer), Time series to table, Regression analysis (defer), Format string. Implemented in TypeScript in a web worker. The same package is compiled for Go-side use only where alert rules need it (§6.6 uses expressions, not transformations) | O8 |
| Field config: units | **Match** | Grafana's unit IDs (`bytes`, `decbytes`, `percentunit`, `s`, `ms`, `reqps`, `short`, currency, data rate, temperature…) with the same scaling, so imports keep their formatting | O3 |
| Min, max, decimals, display name (with `${__field.labels.x}`), no value, colour scheme | **Match** | Colour schemes are limited to the Graphite palettes: classic palette (categorical, contrast-checked), single colour, sequential ramps, threshold-based | O3 |
| Thresholds (absolute and percentage), threshold style on graphs | **Match** | Each threshold step has a **name** ("Warning", "Critical") shown in tooltips and table cells, so colour never carries meaning alone | O3 |
| Value mappings (value, range, regex, special) | **Match** | Mapping to text, icon and colour | O3 |
| Data links and actions | **Match** for links | Links interpolate `${__value.raw}`, `${__field.labels.x}`, `${__url_time_range}`. Links to other dashboards keep variables. "Actions" (Grafana 11 HTTP calls) are **Skip**: buttons that call arbitrary URLs from a panel bypass WeManageIt's action model. Quick actions (dashboard design §9.4) cover it | O3 |
| Overrides (by name, regex, type, query, field returned by a query) with any property | **Match** | | O3 |

### 2.4 Annotations, Explore, correlations

| Feature | Verdict | How / why | Phase |
|---|---|---|---|
| Native annotations (point and region, tags, text) | **Match** | `obs_annotations`, created from a panel (Ctrl-click) or the API; dashboard-scoped or organization-wide by tag | O8 |
| Query annotations | **Match** | From any data source (PromQL `ALERTS`, LogQL, SQL, Elasticsearch), and built-in WeManageIt sources: deploys, job runs, alert/incident open-resolve, maintenance windows, image updates, backup runs, config changes from audit (filtered by `audit.read`) | O8 |
| Explore: metrics | **Match** | Query editor (builder and code), split view, time sync, query history (per user, 14 days; starred kept), add to dashboard, inspector | O2/O3 |
| Explore: logs | **Match** | Log volume histogram, level filter, label browser, live tail (SSE), context, "show logs from this trace", field stats ("Detected fields"), download as text/JSON within limits | O4 |
| Explore: traces | **Match** | Search by service, name, duration, status, attributes (TraceQL **subset**, §6.4); trace view; trace to logs and metrics | O7 |
| Explore Metrics / Logs Drilldown ("queryless" apps) | **Partial** | A metrics browser: pick a metric, see breakdowns by label as small multiples. A logs browser: services → label breakdowns → patterns. Pattern detection is **Defer** | O8 |
| Correlations (data links between sources, rule-based) | **Match** | `obs_correlations`: source data source + field → target query template with variables; trace↔logs (`trace_id`), logs→metrics, exemplars→traces | O7 |
| Exemplars | **Match** | Stored with samples when sent by OTLP or remote_write; shown on time series and heatmap; link to trace | O7 |
| Query inspector | **Match** | Data (frames, download CSV), Stats (rows, series, bytes scanned, time), Query (what was sent after interpolation; secrets never shown), JSON (panel, data) | O3 |

### 2.5 Data sources

| Feature | Verdict | How / why | Phase |
|---|---|---|---|
| WeManageIt metrics, logs, traces | **Match** | Native, §4–§6 | O1–O7 |
| WeManageIt inventory | **Match** | §7.2 | O3 |
| Prometheus | **Match** | HTTP API, PromQL passthrough, metadata, exemplars, `$__rate_interval` | O5 |
| VictoriaMetrics (external) | **Match** | As Prometheus plus MetricsQL passthrough | O5 |
| Loki | **Match** | LogQL passthrough, label APIs, live tail via polling (no websocket to external hosts) | O5 |
| InfluxDB | **Partial** | InfluxQL (1.x/2.x compat) and SQL (3.x) as text queries. Flux **Skip**: it is deprecated in InfluxDB 3 | O11 |
| PostgreSQL, MySQL/MariaDB | **Match** | Text SQL with macros, read-only enforcement (§7.4) | O11 |
| Elasticsearch / OpenSearch | **Partial** | Read-only: Lucene query string with metric aggregations (count, avg, sum, min, max, percentiles, cardinality) and date histogram or terms group-by; raw documents and logs mode. No PPL/SQL modes in the first cut | O11 |
| CloudWatch | **Partial** | Metrics (`GetMetricData` with metric search and math expressions) and Logs Insights queries; SigV4 hand-written; static keys or assume-role. Cross-account observability **Defer** | O11 |
| Zabbix | **Match** for metrics | JSON-RPC: host group → host → application/tag → item, history and trends, problems as annotations and table, text and log items as a table with a regex filter (O17). Can reuse the Zabbix plugin's connection (§7.5) | O11, O17 |
| JSON/HTTP (Infinity-like) | **Match** | GET/POST JSON, CSV, XML with JSONPath/columns, backend-side fetch only | O5 |
| Tempo, Jaeger, Zipkin (external traces) | **Partial** | Jaeger and Tempo (TraceQL passthrough) trace lookup and search; Zipkin trace by ID and search by service, span, tags and duration (O17). Service graphs from Zipkin dependencies **Defer** | O7, O17 |
| Mixed data source per panel, `-- Dashboard --` (reuse another panel's results) | **Match** | | O3 |
| Expressions (server-side math, reduce, resample, threshold) | **Match** | Same as Grafana SSE; used by panels and alert rules (§6.6) | O9 |
| Microsoft SQL Server | **Match** | T-SQL with macros; each query in a rolled-back transaction with a lock timeout, timeout and row limit; dialled through the outbound guard. Named instances **Skip** (give the port) | O17 |
| Graphite | **Partial** | Render API targets, metric tree and tag metadata for variables, glob formatting of multi-value variables. Annotations and the visual target builder **Defer** | O17 |
| ClickHouse | **Match** | HTTP interface, SQL with the official plugin's macros, `readonly=2` with time and row limits (or a server-enforced read-only user) | O17 |
| Azure Monitor | **Partial** | Client secret sign-in; metrics of resources with dimension filters, Log Analytics (KQL) and Resource Graph; public, China and US Government clouds. Managed identity, workload identity and Application Insights traces **Skip** | O17 |
| Google Cloud Monitoring | **Partial** | Service account key sign-in; metric queries (filters, aligner, reducer, group by) and PromQL. MQL **Skip** (deprecated by Google), SLO queries **Defer** | O17 |
| SQLite and CSV files | **Match** | From an address or a File Sharing share read through the adder's grants and recorded in Activity; SQLite on a read-only copy with an authorizer (no ATTACH, PRAGMA or writes); CSV typed from values or a schema | O17 |
| Google Sheets | **Match** | API key or service account key, range as a table or time series, answers cached for five minutes by default | O17 |
| Other Grafana data sources (OpenTSDB, Splunk, Datadog…) | **Defer** | Added on demand behind the same interface; a way for others to add sources is in [observe-plugin-data-sources.md](observe-plugin-data-sources.md) | — |
| Data source plugins from the Grafana catalog | **Skip** | Same reason as panel plugins | — |

### 2.6 Alerting

| Feature | Verdict | How / why | Phase |
|---|---|---|---|
| Alert rules (multi-query, expressions, condition, pending period, keep firing for, labels, annotations, no data / error handling, runbook URL, panel link) | **Match** | §6.6 | O9 |
| Rule groups and evaluation interval, folders | **Match** | Folders are the dashboard folders | O9 |
| Data source–managed rules (Prometheus/Loki ruler) | **Partial** | Read-only listing of an external Prometheus/Loki's rules and alerts. Editing them **Skip** (their own config is the source of truth) | O9 |
| Recording rules | **Match** | Write back into the WeManageIt metric store | O9 |
| Contact points | **Match (existing)** | Alerters (the `alerts` module) are the contact points. Observability alerts reach them like every other alert | — |
| Notification policies (routing tree, grouping, timings) | **Partial** | `obs_notification_policies`: one Alertmanager-style tree (matchers, continue, inherited Alerters, mute and active time intervals) chooses the Alerters of a firing instance. Grouping and group timings stay with incident rules and escalation policies | O20 |
| Silences | **Match** | `obs_silences` in Observability, evaluated before an alert is raised (§3.4) | O9 |
| Mute timings / active timings | **Match** | Maintenance windows for rules and folders, plus recurring `obs_time_intervals` in Alertmanager format, used by notification policies as mute or active times | O9, O20 |
| Alert state history | **Match** | `obs_alert_state_history`, kept 30 days; the "state history" view per rule | O9 |
| Import of Prometheus rule files | **Match** | YAML `groups:` → rules (and recording rules) | O9 |
| Import of Grafana alert rules | **Match** | Unified alerting provisioning JSON/YAML. Observability's importer also maps contact points, notification policies and mute timings itself (§12.3) | O10 |

### 2.7 Organization, sharing and lifecycle

| Feature | Verdict | How / why | Phase |
|---|---|---|---|
| Library panels | **Match** | `dashboard_library_panels`; widget config `{"library": "<uid>"}`; "used in N dashboards"; editing updates every user | O10 |
| Folders (nested) and folder permissions | **Match** | `dashboard_folders` with view/edit/admin per user and group, inherited. Needs dashboard phase j (team and organization dashboards) | O10 |
| Dashboard permissions | **Match** | Dashboard phase j shares, plus folder inheritance | O10 |
| Playlists | **Match** | Dashboard design §5.4 (phase i); adds "by tag" playlists | (dashboards i) |
| Snapshots | **Match** | Frozen data and JSON, explicit warning that the data is visible to whoever has the link, expiry (1 h – 30 d), deletable, audited (§11.5). External snapshot servers **Skip** | O13 |
| Public dashboards ("shared dashboards") | **Match** | Off by default; hashed, revocable links with expiry, read with the sharer's rights frozen at share time (§11.6) | O20 |
| Reporting / PDF | **Partial** | Print stylesheet and scheduled snapshot-link reports with CSV (O13). Server-side PNG and PDF through the optional Renderer add-on (headless Chromium that reaches only Core). Scheduled reports with a PDF attached are not built yet | O13, O20 |
| Dashboard JSON import (Grafana model, schema v16+) | **Match** | §12 | O10 |
| Grafana.com dashboards by ID | **Match** | Fetched by Core through the guard when external fetches are on and `grafana.com` is allowlisted (dashboard design decision 6) | O10 |
| Provisioning as code | **Match** | Files in a Git repository (existing Git/GitOps modules) or the declarative instance YAML (`wmi instance apply`): data sources (secrets by reference to secret backends), folders, dashboards (ours or Grafana JSON), alert and recording rules (Prometheus or Grafana format). Provisioned items are read-only in the UI with "Provisioned from …" | O13 |
| Dashboard versions and diff, restore | **Match** | `dashboard_versions`, 50 kept per dashboard; JSON diff view | O3 |
| Grafana HTTP API compatibility | **Partial** | Only Prometheus/Loki-compatible **query** APIs (§9.3), so an existing Grafana can use WeManageIt as a data source during migration. The Grafana management API is **Skip** | O2/O4 |
| Teams, orgs, LDAP/OAuth | n/a | WeManageIt's own IAM groups and SSO | — |

### 2.8 The wider Grafana stack

| Feature | Verdict | How / why | Phase |
|---|---|---|---|
| SLOs (Grafana SLO app) | **Match** | `obs_slos`: ratio (good/total) or threshold SLIs over any metric query, target, window (7/28/30 d). Generates recording rules and multi-window, multi-burn-rate alert rules (fast 1 h/5 m at 14.4×, slow 6 h/30 m at 6×). SLO dashboard template. Uptime monitors become ready-made SLIs | O9 |
| Synthetic monitoring | **Match (existing)** | The Status workspace already runs HTTP, TCP, DNS, ping, keyword and certificate checks from Core and agent vantage points with consensus. New: its results as `wmi_uptime_*` series and probe-duration histograms, so they chart and alert like any metric. Scripted browser checks **Defer** | O2 |
| Mimir (metrics backend) | **Replaced** | Postgres store, then optional VictoriaMetrics single-node (§4). Horizontal clustering **Skip**: not the deployment target | O1/O12 |
| Loki | **Replaced** | Postgres log store, then optional VictoriaLogs | O4/O12 |
| Tempo | **Replaced** | Postgres span store, then optional VictoriaTraces | O7/O12 |
| Pyroscope (profiling) | **Planned** | Alloy collects profiles and a Pyroscope Core add-on stores them; flame graph panel and trace ↔ profile links ([observe-collectors.md](observe-collectors.md), MR C6) | C6 |
| k6 (load testing) | **Partial** | Not embedded: k6 is AGPL and a large binary. An Automation **template** runs `grafana/k6` as a container job and streams results to WeManageIt through k6's Prometheus remote-write output (§5.4). A "k6 results" dashboard template. Cloud k6 **Skip** | O13 |
| Grafana OnCall / IRM | **Hand-off** | Incidents and on-call design | Incidents |
| Grafana Alloy / Agent | **Managed** | The WeManageIt agent (§5.1) keeps collecting the basics. Alloy is a Core-managed collector for what the agent does not do: the Alloy Gateway Core add-on (OTLP gRPC and HTTP, syslog, gRPC at Core's address), then edge collectors on each server. Plan: [observe-collectors.md](observe-collectors.md) | C1 |
| Faro (frontend RUM) | **Defer** | | — |

## 3. Architecture

### 3.1 Components

```
                  ┌────────────────────────── Core ─────────────────────────────┐
 agents ──signed──▶ ingest/agent ─┐                                              │
 OTLP/HTTP ───────▶ ingest/otlp  ─┤   ┌──────────────┐   ┌───────────────────┐   │
 remote_write ────▶ ingest/prom  ─┼──▶│ telemetry    │──▶│ store backends     │   │
 scrape loop ─────▶ ingest/scrape─┤   │ writer       │   │  pg (default)      │   │
 Core registry ───▶ ingest/self  ─┤   │ (relabel,    │   │  victoriametrics   │   │
 service logs ────▶ ingest/svclog─┘   │  wmi_* labels,│   │  victorialogs      │   │
 tracing sink ────▶ ingest/traces     │  limits)     │   │  victoriatraces    │   │
                                      └──────────────┘   └─────────▲─────────┘   │
                                                                   │             │
  dashboards data ─┐   ┌──────────────────────────────┐            │             │
  explore ─────────┼──▶│ query layer (reach-scoped)   │────────────┘             │
  alert evaluator ─┤   │ PromQL/LogQL/TraceQL subsets │──▶ external sources ─guard─▶ Prometheus, Loki,
  search (logs) ───┘   │ frames, expressions          │    (sealed creds)          SQL, ES, CloudWatch…
                       └──────────────────────────────┘                            │
                  └──────────────────────────────────────────────────────────────┘
```

New Go packages:

| Package | Contents |
|---|---|
| `internal/telemetry/model` | Labels, samples, log lines, spans, data frames (`Frame{Name, Meta, Fields[]}`, `Field{Name, Type, Labels, Config, Values}`; Grafana's frame model, so field config and transformations line up) |
| `internal/telemetry/pgstore` | The Postgres TSDB, log store and span store (§4.2) |
| `internal/telemetry/vm` | Clients for VictoriaMetrics, VictoriaLogs and VictoriaTraces as backends (write and read) |
| `internal/telemetry/ingest` | Agent, OTLP (protobuf and JSON), remote_write, scrape, self, service logs, tracing sink |
| `internal/telemetry/query` | Parsers and evaluators: PromQL subset, LogQL subset, TraceQL subset; reach injection; budgets |
| `internal/telemetry/sources` | Data source interface and implementations (§7) |
| `internal/modules/observability` | HTTP handlers, settings, data sources, rules, evaluator loop, SLOs, correlations, snapshots, Grafana import |
| `internal/modules/dashboards` (extended) | Panel widget types, variables, folders, library panels, versions |

### 3.2 Data flow for a panel

1. The dashboard data endpoint (dashboard design §8.2) sees a panel widget. Its data key is `obs.query?h=<hash of interpolated queries, range, step, datasource>`.
2. The resolver calls `query.Run(ctx, viewer, PanelQueries)` with the viewer's identity (`serveAs` reach).
3. The query layer interpolates variables, checks the viewer may query each data source, injects scope, enforces budgets, runs the queries concurrently with a limit of 4 per request, applies expressions, and returns frames.
4. The browser applies transformations and field config, then renders.
5. The phase-b hub refreshes the key on the panel's interval. Viewers with the same permission fingerprint share one evaluation.

### 3.3 HA and multi-Core

The Platform HA design elects an **active Core**. Ingest endpoints work on every Core: writes go to Postgres or the optional engines, which are shared. These loops run on the active Core only: the scrape scheduler, compaction and retention, rule evaluation, recording rules, SLO generation and Grafana.com sync. Each holds its own `platform.LockConn` lock, never a pool connection held for long (the Platform pool-starvation rule). The in-memory head (§4.2) is per Core and flushed every 5 s, so a failover loses at most 5 s of buffered samples. Agents retry, and OTLP senders retry on 503.

### 3.4 Alerting hand-off

The evaluator produces instances `{rule_uid, fingerprint(labels), state: normal|pending|firing|recovering|nodata|error, value, labels, annotations}`.

There is **one path**, agreed with the Incidents design (`incidents-oncall.md` §3.6, §4.1, §4.2):

- **Raise and resolve.** On every transition into firing, the evaluator calls `alerts.Raise`. On every transition out of firing, it calls `alerts.Resolve`. Each alert has:
  - key `obs:<fingerprint>`;
  - type `observability_rule`;
  - level `critical`, `warning` or `info`, from the rule's `severity` label, with `warning` as the default;
  - `Details` holding the instance's labels and annotations, `rule_uid`, `generatorURL` and the value.
- **Alerts is the signal store.** Alerters, the notification inbox and alert history work for observability alerts as for every other source, before and after Incidents ships.
- **Incidents picks them up** through its `alerts.OnChange` hook and its incident rules. Its rules do the grouping, escalation and on-call paging. Matching on observability labels uses the `labelMatchers` condition (`=`, `!=`, `=~`, `!~` over `Details`), which the Incidents build adds (decision 14).
- **Observability sends nothing itself.** It has no contact points and no routing tree.

**Silences live here.** Suppressing an alert so that it is never raised has to happen before `alerts.Raise`, so it is evaluated in Observability. `obs_silences` holds label matchers, a start and end, a comment and the creator, and is audited.

- A matching instance still updates its state and history, which mark it "silenced", but it does not raise or resolve an alert.
- **Mute timings** are the shared maintenance windows (`uptime_maintenance` with targets). A rule or folder may name maintenance windows during which its instances are treated as silenced.
- Suppressing on the Incidents side, after the alert has been stored, remains possible through incident rules with the `suppress` action.

## 4. Storage decision

### 4.1 Options

| Signal | Option | Footprint | Strengths | Weaknesses |
|---|---|---|---|---|
| Metrics | **Postgres (chunked TSDB)** | Nothing new | Backups, HA and permissions already solved; one dependency | Write amplification; ~10× more disk than a purpose-built TSDB even with compression; vacuum pressure |
| | Postgres + TimescaleDB | Extension | Compression, continuous aggregates | Not available on many managed Postgres or distro packages; TSL licence for compression. **Rejected as required**, may be detected and used later |
| | **VictoriaMetrics single-node** (Apache-2.0) | One static Go binary, ~50–150 MB RAM at 100k series | ~0.4–1 byte/sample, Prometheus API, remote_write, MetricsQL superset of PromQL, downsampling-free long retention, low CPU | Another service to run, back up and upgrade |
| | Prometheus TSDB / Mimir | Prometheus ~2× VM's RAM; Mimir needs object storage and many components | Reference PromQL | Heavier; Mimir is aimed at clusters. **Rejected** |
| Logs | **Postgres (partitioned table, pg_trgm)** | Nothing new | Same as above; good for low volume and exact filtering | ~250–400 B/line on disk with the trigram index; substring search beyond a few days gets slow |
| | **VictoriaLogs** (Apache-2.0) | One binary, low RAM | 10–30× compression, fast full-text, LogsQL, accepts Loki push/JSON/OTLP | Young (GA 2024); LogsQL differs from LogQL (we translate, §6.3) |
| | Loki | Several MB of config, object storage for scale | Matches LogQL | Heavier than VictoriaLogs for single node; **external data source only** |
| | Elasticsearch/OpenSearch | ≥ 1–2 GB heap | | **Ruled out** as a requirement; supported only as an external read-only source |
| Traces | **Postgres (partitioned spans)** | Nothing new | Fine for Core's own spans and small services | Poor beyond ~100 spans/s sustained |
| | **VictoriaTraces** (Apache-2.0) | One binary | Same family and ops model as VM/VL; OTLP in, Jaeger query API out | Newest of the three. **Behind an "experimental" flag** until it has a stable release we have tested |
| | **Jaeger v2** (Badger) | One binary | Mature, OTLP in, Jaeger query API | Separate ops model; Badger needs care with disk. **The stable managed trace engine** (decision 4), offered as a Core add-on |
| | Tempo | Object storage | TraceQL | Heavier; external data source only |

### 4.2 Decision

**Default: Postgres for all three signals.** Optional, Core-managed: **VictoriaMetrics** (metrics) and **VictoriaLogs** (logs), shipped as supported. For traces, **Jaeger v2** is the stable managed engine and **VictoriaTraces** is shipped behind an experimental flag. Tempo is an external source only.

The Postgres stores are designed to be good enough for the common WeManageIt install: ≤ 50 servers, Core's own telemetry, a few scraped exporters.

**Metrics in Postgres.**

- `obs_series` holds one row per series: metric name, labels as `jsonb`, a 16-byte label hash, the scoping environment, and first and last seen.
- New samples are buffered in memory per Core and written every 5 s with `COPY` into `obs_samples_head` (series_id, ts_ms, value). This table is partitioned by hour.
- Every 15 minutes, compaction packs each closed 2-hour window per series into one **Gorilla-compressed chunk** (delta-of-delta timestamps, XOR floats; about 1.3–2 bytes per sample) in `obs_chunks`, partitioned by day. Compaction then drops the head partitions it has packed.
- Downsampled chunks (`obs_chunks_5m`, `obs_chunks_1h`) keep min, max, sum, count and last per step. The query planner picks raw, 5 m or 1 h data from the step and range, so long ranges stay cheap.
- Retention drops whole daily partitions. Raw data is kept 15 days by default, 5 m data 90 days and 1 h data 400 days.
- Partitions are created ahead of time by the maintenance loop. There are no triggers. This is a deliberate exception to the dashboards module's "no partitions" rule, because deleting rows at this volume would bloat the table and take the pool.

**Logs in Postgres.**

- `obs_log_streams` holds the label set of each stream. `obs_logs` holds one row per line (ts, stream_id, severity, body, attributes jsonb, trace_id, span_id) and is partitioned by day.
- Each partition gets a btree on `(stream_id, ts)`.
- Every partition inside the **hot window** also gets a `pg_trgm` GIN index on `body`. The hot window is the log retention, capped at 30 days.
- Default retention is 7 days on Postgres, to protect disk on a small VPS. Admins may raise it to 30 days. That is the window the Search design assumes, and the Storage page shows its disk cost before the change.
- Partitions older than 30 days, when retention is longer, lose the trigram index and are searched by stream and time under the time budget (`partial` results, §6.3).
- If `pg_trgm` cannot be created (no privilege), search falls back to a bounded `ILIKE` scan and the Storage page says so (decision 3).

**Traces in Postgres.**

- `obs_spans` is partitioned by day.
- `obs_traces` holds one summary row per trace: root service and name, start, duration, span count, error flag and services. It is used for search.
- Default retention is 3 days.

**Thresholds to switch.** The Storage page measures these continuously and recommends the switch with the figures. It never switches by itself.

| Signal | Recommend the optional engine when any holds for 24 h |
|---|---|
| Metrics | > 50 000 active series, or > 5 000 samples/s ingested, or raw retention > 30 days wanted, or metric storage > 20 GiB, or p95 panel query > 2 s |
| Logs | > 2 GiB/day or > 5 M lines/day ingested, or retention > 14 days wanted, or p95 log search over 24 h > 3 s |
| Traces | > 100 spans/s sustained, or retention > 7 days wanted |

On a 2 vCPU / 4 GiB VPS these thresholds keep the Postgres stores under about 20 % CPU and 1 GiB of shared buffers' working set (load test, §14).

### 4.3 How the optional engines are deployed

"Core-deployed" means Core installs, configures, upgrades and monitors them. The person does not run them by hand.

| Install type | How |
|---|---|
| **Core add-ons** (the default) | The Core add-on catalog (`internal/modules/addons`) installs `victoriametrics`, `victorialogs`, `jaeger` and `victoriatraces` as stacks on a chosen server (pinned image digests). Observability **detects** an installed add-on (its installation, server and parameters), offers "Use as metrics/logs/traces backend" on the Storage page, and connects to it through the guard on the server's private address. The add-on cards then show the integration as **connected** |
| Docker / Compose (Platform container platforms) | The same add-on stacks, placed on the Core host |
| Native packages | Core downloads the release binary through the release-integrity path (signature or checksum pinned in Core's release manifest), runs it as a supervised child process bound to 127.0.0.1, with a data directory under Core's state directory |
| Kubernetes (operator) | The operator adds a StatefulSet for each enabled engine from the `WeManageIt` resource |
| External | The admin points Core at an existing VictoriaMetrics/VictoriaLogs URL (through the guard; private network allowed per setting) |

Rules for every install type:

- **Auth.** The engines' HTTP APIs have no authentication of their own. Core is their only client: the add-on binds to a private address, Core may set a random bearer token (sealed) where the engine supports one (`-httpAuth.*`), and users never reach the engines directly. Every read goes through the query layer and its reach injection.
- **Backups.** The existing backup policies get a "telemetry engines" source that snapshots the engines (their snapshot API) to the backup repository. The Core database backup stays small because telemetry is no longer in Postgres.
- **Migration.** Turning an engine on starts dual-write. A background job then copies history out of the Postgres store (chunks re-encoded as remote_write, logs as JSON lines). When the copy is verified, reads switch and the Postgres partitions are dropped on the admin's confirmation (step-up). Turning an engine off reverses this, limited to what fits the Postgres retention.
- **Health.** Each engine's own `/metrics` is self-scraped. A dead engine raises a critical alert (Platform critical alerts). Writes buffer to a bounded on-disk spool (default 1 GiB) and drop the oldest data with a counter when it is full.

## 5. Ingestion

All ingest paths share one **writer**. For every sample, line or span the writer:

1. Applies per-source relabel rules (Prometheus `relabel_configs` semantics: keep, drop, replace, labelmap, labeldrop, labelkeep, hashmod).
2. **Overwrites** the reserved labels `wmi_environment`, `wmi_source`, `wmi_agent` and `wmi_tenant` from the authenticated sender, never from the payload (§11.2).
3. Enforces limits: at most 64 labels per series, 1 KiB per label value, 64 KiB per log line, and a per-source cap on active series (default 20 000) and log bytes/s. New series beyond the cap are dropped with a counter and a once-per-hour warning on the Ingestion page.
4. Hands the batch to the active backend.

### 5.1 Agent metrics

The agent already sends a `hoststats.Sample` with each check-in. It gains an optional **metrics** payload, sent every 15 s by default (per server: 10 s–5 min), with node_exporter-compatible names so the most popular Grafana dashboards (Node Exporter Full, ID 1860) import and work unchanged:

| Family | Names |
|---|---|
| CPU | `node_cpu_seconds_total{cpu,mode}`, `node_load1/5/15`, `node_context_switches_total`, `node_procs_running/blocked` |
| Memory | `node_memory_MemTotal_bytes`, `MemAvailable`, `Buffers`, `Cached`, `SwapTotal/Free`, … |
| Disk | `node_disk_read/written_bytes_total`, `node_disk_io_time_seconds_total`, `node_disk_reads/writes_completed_total` |
| Filesystem | `node_filesystem_size/avail/free_bytes{mountpoint,fstype,device}` |
| Network | `node_network_receive/transmit_bytes/packets/errs/drop_total{device}` |
| System | `node_boot_time_seconds`, `node_time_seconds`, `node_uname_info`, `node_os_info` |
| Containers | cAdvisor-compatible `container_cpu_usage_seconds_total`, `container_memory_working_set_bytes`, `container_network_*_bytes_total`, `container_fs_*`, labelled `name`, `image`, `container_label_com_docker_compose_project` (only allowlisted labels) |

Collection reads `/proc`, `/sys` and cgroup files directly (Linux) and the Docker/Podman stats API the agent already uses. There are no new Go modules. The agent's CI size guard must stay green, and the estimated growth is under 150 KiB.

Transport: the agent's existing authenticated channel (signed agent tasks and mTLS from sec-12) carries a new message type `metrics.v1`. This is a compact Prometheus remote-write-like protobuf without labels repeated per sample: a series table is sent once per connection, then series references. Batches are gzip-compressed. Agents buffer up to 10 minutes in memory when Core is unreachable.

Windows and macOS agents send the subset they can read. The Windows names follow `windows_exporter`.

### 5.2 Agent logs

**On by default at errors only** (decision 11): container logs and the journal are collected at level warning and above, detected from the line, the stream (stderr) or the journal priority. Each server and each source can be set to *all*, *errors only* or *off*. Settings are made from Core (Observe → Ingestion → Agent logs) and pushed to the agent as signed configuration:

| Source | Collection |
|---|---|
| journald | The agent reads the journal through `journalctl --output=json --follow --after-cursor` (no cgo, no libsystemd), with unit and priority filters and a stored cursor |
| Files | Glob paths with tail, rotation detection (inode + size) and a position file; multiline start pattern |
| Containers | Docker/Podman log API, following stdout/stderr for containers matching label filters; labels `container`, `compose_project`, `compose_service`, `image` |
| Windows Event Log | `wevtutil qe` polling; **Defer** to after Linux |

Lines are batched (≤ 1 MiB or 2 s), compressed and sent as `logs.v1` on the agent channel, with backpressure. The agent's disk buffer is bounded (default 64 MiB, oldest dropped, counted).

**Secrets.** File paths are limited to an allowlist that the admin sets per server. `/etc/shadow`, key directories and WeManageIt's own state directory are refused. An optional per-source **redaction** step masks patterns (bearer tokens, `password=`, AWS keys, private-key blocks) on the agent before sending. It is on by default.

### 5.3 OTLP ingest

| Endpoint | Formats |
|---|---|
| `POST /otlp/v1/metrics` | OTLP/HTTP protobuf and JSON, gzip |
| `POST /otlp/v1/logs` | same |
| `POST /otlp/v1/traces` | same |

- **gRPC is not decoded by Core.** It would need the gRPC stack in Core. Instead Core checks the token of an OTLP/gRPC call at its own address and passes the call to the Alloy Gateway Core add-on, which forwards it over OTLP/HTTP with the same token ([observe-collectors.md](observe-collectors.md)).
- **Authentication.** Senders authenticate with an **ingest token** (`Authorization: Bearer wmi_ingest_…`). The token is stored hashed and shown once. Creating it needs step-up auth.
- **Scope.** Each token is bound to a scope: an environment (or none, for instance-level data), allowed signals, a series cap, a byte rate, and optional fixed labels. The writer stamps `wmi_environment`/`wmi_tenant` from the token, so a sender cannot write into another environment's data.
- **Metric conversion** follows the OTel → Prometheus rules (the `_total` suffix, units as suffixes, `target_info` for resource attributes, cumulative only). Delta temporality is converted to cumulative per series in the writer. Exponential histograms are kept as native-histogram-like buckets in VictoriaMetrics and converted to classic `le` buckets in the Postgres store.
- **Core's own sink.** The Platform `internal/tracing` exporter gets a second destination, **local**, that hands spans and logs straight to the writer, with no HTTP and no token. It is on by default when Observability is enabled. The external OTLP export stays independent.

### 5.4 Prometheus scrape and remote_write

**Scrape jobs** (Observe → Ingestion → Scrape):

- **Target sources:**
  - static targets;
  - **WeManageIt discovery**: containers with `prometheus.io/scrape=true` or `wemanageit.metrics.port/path` labels, Swarm services, Kubernetes pods/services with the usual annotations through the existing cluster connection, uptime monitors' URLs on request;
  - file/HTTP SD JSON.
- **Who scrapes.** Each job chooses who scrapes:
  - **Core** fetches through the SSRF guard. Private addresses must be allowed explicitly on the job, and metadata addresses are always refused.
  - An **agent** scrapes targets on its own server or network (the common case) and sends the results on the agent channel. The scrape config travels as a signed agent task. The agent only scrapes addresses its admin-set allowlist permits (default: loopback, the Docker networks on the host, and the host's own addresses).
- **Settings** per job: interval (≥ 5 s), timeout, honor_labels (default false), relabel and metric_relabel rules, sample limit, TLS settings and basic/bearer auth (sealed).
- **Formats:** Prometheus text and OpenMetrics, through a hand-written parser. Protobuf exposition is not supported.

**remote_write receive.** `POST /ingest/v1/write` (Prometheus remote-write 1.0: snappy-compressed protobuf, using snappy from `klauspost/compress`, already in `go.mod`, and a hand-written protobuf decoder) and `POST /ingest/v1/import/prometheus` (text). Both use ingest tokens with the same scoping. This lets Prometheus, Alloy, vmagent, Telegraf and k6 push to WeManageIt. Remote-write 2.0 is **Defer**.

### 5.5 Core's own metrics

When Observability is enabled, the active Core and every replica collect their `internal/metrics` registry in process every 15 s into the store with `job="wemanageit", instance=<replica>`. `/metrics` stays as it is for external scrapers. Queue, execution, HTTP, agent, backup and runtime metrics are therefore chartable with no configuration. A "WeManageIt internals" dashboard template ships with them.

### 5.6 Service logs

The `servicelogs` writer gets a second sink that sends each line to the log store as stream `{service="wemanageit", source=<source>, level=<level>, instance=<replica>}`. `service_logs` stays the source of truth for the existing page until O4 is complete. Then:

- the Logs page reads from the log store;
- the S3 archive reads hours from the log store, with the same object layout and the same settings;
- `service_logs` is kept for one release as a compatibility view and then dropped (migration O4-3).

### 5.7 Existing WeManageIt data as metrics

A **virtual adapter** answers selectors for reserved metric families from existing tables, without copying them:

| Family | Source |
|---|---|
| `wmi_host_cpu_percent`, `wmi_host_memory_used_bytes`, `wmi_host_disk_used_bytes{mount}`… | `host_metrics` |
| `wmi_kube_cpu_cores`, `wmi_kube_memory_bytes`… | `kube_metrics` |
| `wmi_uptime_up`, `wmi_uptime_latency_seconds`, `wmi_uptime_ratio{range}`… | `uptime_stats` and beats |
| `wmi_backup_runs_total{outcome}`, `wmi_backup_bytes_added`… | Backup runs |
| `wmi_job_runs_total{kind,outcome}`, `wmi_job_duration_seconds` | Job tables (the dashboard design's rollups) |
| `wmi_alerts_open{level,type}`, `wmi_vulnerabilities_open{severity}`, `wmi_compliance_*` | Their modules |

Virtual series carry the same `wmi_environment` labels and the same scoping. They support selectors, range functions and aggregations like stored series. The adapter returns samples, and the engine does the rest.

## 6. Query layer

### 6.1 Decision: native PromQL, as a subset, plus passthrough

WeManageIt **supports PromQL natively**, because it is what imported dashboards, alert rules, SLO tools and people already write. A query builder that writes PromQL keeps the dashboard design's promise that nobody must learn a language: the builder is the default, and "Code" is one click away.

| Approach | Verdict |
|---|---|
| Import `github.com/prometheus/prometheus/promql` | **Rejected.** It pulls in the Prometheus module tree (tens of MB of dependencies, k8s client indirectly), against the Platform rule |
| A different query language of our own | **Rejected.** Imports would need translation, and people would need to learn it |
| **Hand-written PromQL parser and evaluator** over the store interface, covering the subset that real dashboards use; anything outside it fails with an error that names the unsupported feature | **Chosen** for the Postgres store |
| **Passthrough** to VictoriaMetrics (MetricsQL is a superset) after reach injection on the parsed AST | **Chosen** when the VM backend is on, and for external Prometheus/VM sources |

**Supported PromQL subset** (checked against the corpus of the 100 most-downloaded Grafana.com dashboards; §14.2):

- Selectors with `=`, `!=`, `=~`, `!~`; range vectors; `offset`; `@ start()/end()/<ts>`; subqueries `[r:s]`.
- Aggregations: `sum avg min max count group stddev stdvar topk bottomk quantile count_values` with `by/without`.
- Binary operators: arithmetic, comparison (with `bool`), and `and or unless`, with `on/ignoring/group_left/group_right`.
- Functions: `rate irate increase delta idelta deriv predict_linear resets changes`, `*_over_time` (including `quantile_over_time`, `last_over_time`, `present_over_time`), `histogram_quantile`, `abs ceil floor round clamp clamp_min clamp_max exp ln log2 log10 sqrt sgn`, `time timestamp vector scalar`, `label_replace label_join`, `absent absent_over_time`, `sort sort_desc`, `day_of_month day_of_week hour minute month year days_in_month`.
- **Not in the subset:** native histogram functions (`histogram_count/sum/fraction` when the data is native) and `info()`. With VM on, these pass through. Since O18, `holt_winters`/`double_exponential_smoothing`, `limitk/limit_ratio`, `sort_by_label`, `mad_over_time` and `ts_of_*_over_time` are in the subset; `docs/PROMQL-CONFORMANCE.md` is the generated conformance report.
- Staleness markers and lookback delta (5 m) follow Prometheus semantics, so results match. A golden test against real Prometheus outputs keeps them honest (§14.1).

### 6.2 Scope injection

After parsing, the engine walks the AST and **adds matchers** to every vector selector, in the manner of prom-label-proxy:

- `wmi_environment=~"<ids the viewer may read>"`. `platform.Reach` is a predicate (`reach(kind, id) bool`), so the engine lists the environments that have series in the queried range (from `obs_series.environment_id`, cached per minute) and keeps those for which `reach("environment", id)` holds. Or `wmi_environment=""` for instance-level series, which need `observability.read` at instance level.
- `wmi_tenant` when workspace scoping applies (§11.3).

The injection happens on the AST, never on text, so the query cannot escape it. Subqueries, `absent` and functions with label arguments are handled: `label_replace` cannot rename `wmi_*` labels, which the engine refuses at parse time. When the viewer may read no environment, the selector gets an impossible matcher, and the result is empty, not an error, so dashboards degrade quietly.

Passthrough to VictoriaMetrics re-serializes the scoped AST. VictoriaMetrics also gets `extra_filters[]` with the same matchers as a second, independent guard.

### 6.3 LogQL subset (shared with Search)

- Stream selectors.
- Line filters `|= != |~ !~`, including the `or` chain.
- Parsers: `| json`, `| logfmt`, `| regexp`, `| pattern`, `| unpack`.
- Label filters with numeric, duration and bytes comparisons.
- `| line_format`, `| label_format` with Go-template-like syntax **without** functions that touch files, environment variables or the network. These are evaluated by our own small template engine, not `text/template`.
- `| drop` and `| keep`.
- Metric queries: `count_over_time rate bytes_over_time bytes_rate sum_over_time avg_over_time max/min_over_time quantile_over_time first/last_over_time absent_over_time` with `unwrap`, plus aggregations as in PromQL.

The same AST-level scope injection applies, on stream selectors.

**On Postgres:**

- Stream selectors resolve to `stream_id`s through a GIN index on `obs_log_streams.labels`.
- Line filters become `body LIKE`/`~` predicates that the trigram index serves.
- Parsers and label filters run in Go.

**On VictoriaLogs:** the scoped AST is **translated** into LogsQL. Stream filters become `{…}`, line filters become phrase or regexp filters, parsers become `unpack_json`/`unpack_logfmt`/`extract`, and stats become `stats by`. When a construct has no translation, the error names it. Loki external sources get LogQL passthrough.

**Contract with Search** (agreed with the Search design):

- **Calls.**
  - `query.Logs(ctx, reach, LogQuery{Text, Labels, From, To, Limit, Cursor}) (LogPage, error)` returns `LogPage{Lines []LogLine, Stats, Partial bool, Cursor string}`.
  - `query.Tail(ctx, reach, LogQuery) (<-chan LogLine, error)` follows new lines.
  - Both take free text and label constraints, never raw LogQL from an untrusted caller.
- **One table for every log stream.** `obs_logs` holds Core service logs, agent logs (journald, files) and container and workload logs.
  - Common labels: `source`, `level`, `container`, `compose_project` (exposed to Search as `stack`), `service`.
  - Scope labels: `wmi_environment` (Search's "server") and `wmi_tenant` (Search's "workspace").
  - Records that are not streams stay in Search's own index: execution output, audit, alert history and incidents.
- **Scope inside SQL.** The viewer's scope becomes a predicate on `obs_log_streams.environment_id` / `tenant` (through the `stream_id` list) **before** `ORDER BY … LIMIT`. Stats and counts are computed on the scoped set only. Results are never filtered afterwards, which would give short pages and leak counts.
- **Match offsets.** Each `LogLine` carries `Matches []struct{Start, End int}` (byte offsets), computed in Go from the line filters. Search's palette and results page and Explore highlight with the same offsets.
- **Time budget.** The < 1 s p95 guarantee covers the last 24 h. Longer ranges scan daily partitions newest first under a time budget (2 s for Search, 30 s for Explore). When the budget runs out, the page comes back with `Partial: true` and a `Cursor` to continue.
- **Tail.**
  - The ingest writer publishes each committed batch to an in-process hub.
  - Other replicas learn of it through `NOTIFY obs_logs` with a payload of stream IDs and the batch's latest timestamp, which stays under the 8 KB limit. They then read the new rows by `(stream_id, ts > cursor)`.
  - Search's live tail and Explore's live mode both use `query.Tail`. Scope is checked when the tail starts and again whenever grants change.

### 6.4 TraceQL subset

- Span set filters `{ resource.service.name = "x" && duration > 500ms && status = error && span.http.route =~ "/api/.*" }`.
- Structural `>>` and `>` (descendant and child).
- `| count() > n`, `| avg(duration) > x`.
- `select()`.

On Postgres, filters become SQL on `obs_spans` with jsonb attribute predicates over a bounded time window (default and maximum 24 h per search on Postgres). On VictoriaTraces, filters are translated to its LogsQL-based query. Tempo sources get passthrough.

### 6.5 Results and budgets

All sources return **data frames**. Budgets protect a small VPS:

| Budget | Default (admin-adjustable) |
|---|---|
| Query timeout | 30 s (alert rules 15 s; Search 2 s) |
| Series returned per query | 10 000 |
| Points per series | 11 000 (Prometheus' limit); step raised automatically with a notice |
| Samples scanned per query (Postgres) | 50 M |
| Log lines returned | 5 000 (Explore can page) |
| Concurrent queries per user / instance | 4 / 32 |
| Result size | 16 MiB per panel request |

Results are cached by (interpolated query, aligned range, step, scope fingerprint). The time range is aligned to the step so that refreshes hit the cache. This is the dashboard hub's cache with an observability key class.

### 6.6 Expressions and alert evaluation

Server-side expressions follow Grafana's: **Math** (`$A / $B * 100`), **Reduce** (last, mean, min, max, sum, count, with drop/replace non-numeric), **Resample**, **Threshold** (above, below, within/outside range, with recovery threshold), **Classic condition** (for imported legacy alerts), and **SQL expressions** **Defer**.

Rule evaluation:

- Rule groups are evaluated on the active Core at their interval (≥ 10 s), as a **service identity** scoped to the rule's folder owner's reach at save time. The reach is re-checked on every save. A rule cannot read data its last editor could not read, and the editor sees which environments the rule covers.
- State transitions follow Grafana: pending period, keep firing for, no data and error handling (NoData/Alerting/OK/KeepLast, Error/Alerting/OK/KeepLast).
- Instances are written to `obs_alert_rule_state` and history to `obs_alert_state_history`.
- Recording rules write their results back to the metric store under `wmi_tenant` of their folder.

## 7. Data sources

### 7.1 Interface

```go
type Source interface {
    Kind() string
    Query(ctx context.Context, sc Scope, q []Query, tr TimeRange) ([]model.Frame, error)
    Metadata(ctx context.Context, sc Scope, req MetaRequest) (MetaResult, error) // metric names, labels, values, tables, fields
    Health(ctx context.Context) HealthResult
}
```

Each kind registers a config schema (validated on save), a query editor (web), the variables it supports, and whether it supports annotations, logs, traces, alerting, ad hoc filters and backend-side expressions.

### 7.2 Built-in WeManageIt sources

| Source | What | Scoping |
|---|---|---|
| `wmi-metrics` | The metric store plus virtual families (PromQL) | AST injection (§6.2) |
| `wmi-logs` | The log store (LogQL) | AST injection |
| `wmi-traces` | The span store (TraceQL subset) | `wmi_environment` on spans plus service ownership |
| `wmi-inventory` | Servers, containers, stacks, monitors, jobs, alerts, certificates, service-map entities and edges as tables. Queried by picking an entity type, filters and columns, or by "any list endpoint in the API catalog" (the dashboard design's API value). Also the `nodes`/`edges` frames for the node graph | Read in process through the API authorizer as the viewer, exactly as dashboard widgets do (`data.go`) |
| `wmi-annotations` | Built-in annotation sources (§2.4) | As their modules |

### 7.3 External sources (first set)

| Kind | Protocol | Query | Notes |
|---|---|---|---|
| Prometheus | HTTP API v1 | PromQL passthrough (parsed first, so variables and ad hoc filters are injected safely) | `$__rate_interval` from the scrape interval set on the source |
| VictoriaMetrics | Prometheus API + `/api/v1/export` | MetricsQL passthrough | Optional `extra_label` tenant |
| Loki | `/loki/api/v1/query(_range)`, labels, series | LogQL passthrough | Tenant header `X-Scope-OrgID` optional |
| InfluxDB | 1.x `/query`; 2.x v1-compat; 3.x `/api/v3/query_sql` | InfluxQL, SQL | Token or user/password, sealed |
| PostgreSQL | pgx (already a dependency) | SQL with macros | Read-only enforced (§7.4) |
| MySQL / MariaDB | `go-sql-driver/mysql` (already in `go.mod`) | SQL with macros | Read-only enforced |
| Elasticsearch / OpenSearch | `_msearch`, `_mapping`, `_field_caps` only | Lucene + aggregations builder; raw DSL edit **disabled** (keeps the source read-only: no `_update_by_query`, scripts disabled in the body by validation) | Basic, API key or SigV4 (OpenSearch Service), sealed |
| CloudWatch | `monitoring` `GetMetricData`, `ListMetrics`; `logs` `StartQuery`/`GetQueryResults` | Metric search, math, Logs Insights | Hand-written SigV4; static keys or STS AssumeRole with external ID; region list; budget for CloudWatch API cost shown before running wide queries |
| Zabbix | JSON-RPC `/api_jsonrpc.php` | host group/host/item selectors with regex; history/trends switch by range; problems | API token, sealed |
| JSON/HTTP | GET/POST | JSONPath/JMESPath, CSV, XML; columns with types | Header/query auth sealed; URL templates allow variables only in path/query, never host |
| Jaeger / Tempo | Jaeger query API; Tempo `/api/search`, `/api/traces` | Trace ID, search, TraceQL (Tempo) | O7 |

### 7.4 Security rules for every external source

- **SSRF guard.** Every HTTP source uses the `probe` guard dialer: resolve, check, then connect to the checked address. It re-checks on every redirect (at most 3) and refuses cloud metadata addresses always. SQL sources dial through the same guard (pgx `DialFunc`, the mysql driver's `RegisterDialContext`).
- **Private networks.** Most self-hosted Prometheus servers are on a LAN, so each source has **"Allow private network addresses"**. Only an admin can turn it on, it needs step-up auth, and it is audited. Without it, private, loopback, link-local and CGNAT addresses are refused.
- **Access via agent.** A source can instead be marked **"Reach through agent X"**. Core sends the query as a signed agent task, and the agent makes the HTTP or SQL call on its own network against its allowlist. Private databases are reachable this way without opening them to Core. (O11; HTTP kinds first, SQL second.)
- **Credentials** (passwords, tokens, keys, TLS client keys, AWS secrets) are sealed with `Vault.Seal`/`SealFor` and never returned. The API shows `hasPassword: true`. An empty value on update keeps the stored one, the pattern used by Alerters and the OTel headers. Credentials never appear in logs, traces, the query inspector, error messages (errors are scrubbed of the source URL's userinfo and query strings that match secret names) or exports. A credential change is audited without its value.
- **Read-only SQL.**
  - Postgres sessions open with `SET SESSION CHARACTERISTICS AS TRANSACTION READ ONLY`, `statement_timeout`, `idle_in_transaction_session_timeout` and `default_transaction_read_only=on`. Each query runs in a `READ ONLY` transaction that is rolled back.
  - MySQL runs `START TRANSACTION READ ONLY` with `MAX_EXECUTION_TIME`.
  - Multiple statements are disabled in both drivers, and results are capped at 50 000 rows.
  - The docs still tell admins to use a read-only database user. The source page warns if the connected user can write (a check of `has_table_privilege` or `SHOW GRANTS`).
- **Interpolation.** Variables in SQL are quoted with the dialect's escaping (`sqlstring`). In PromQL, LogQL and Lucene they are escaped for the language. `raw` format needs the source flag "Allow raw variable interpolation", which is off by default.
- **Response limits.** 32 MiB per response, 30 s timeout, gzip bomb guard (decompressed limit).
- **Health check.** It runs on save and every 5 minutes. Failures appear on the Data sources page and raise a warning alert after 3 failures.

### 7.5 Reusing a plugin connection's credential

Decision 6 allows a Core data source to use the credential of an installed plugin's connection (Zabbix, AWS, and others that declare it), so the secret is entered once. Core unsealing a plugin's secret crosses a boundary, so the rules are strict:

- **The plugin declares it.** A connection is reusable only if the plugin's manifest declares it under plugin API 6 `contributes.datasourceCredentials`. The declaration lists the data source kind (`zabbix`, `cloudwatch`, …), the connection fields that map to the data source's URL and credential fields, and the fields that are never shared. Without it, nothing is reusable.
- **The caller may use the connection.** Linking needs `observability.admin` **and** the plugin's connection-use permission for that connection, checked through the plugin module, including workspace scope and resources-mode grants on `plugin-connection`. Linking needs step-up and is audited as `observability.datasource.link` (data source, plugin, connection, fields, never values).
- **Narrow unsealing.** Core unseals the connection's fields **at query time only**, in the data source's process, through a plugin-module function `plugins.ConnectionSecret(ctx, pluginID, connectionID, field, purpose)`. The function checks the declaration and the link, and records an audit event per (data source, connection) at most once per hour, with a counter. The value never enters `obs_datasources`, the API, logs or the inspector.
- **The link follows the connection.** Rotating the plugin connection's secret takes effect on the next query. Deleting the connection, uninstalling the plugin or removing the declaration breaks the link: the data source shows "Connection unavailable" and its queries fail closed.
- **Who may query is still the data source's rule** (§11.4). Linking does not widen who can read through the plugin. Plugin-side permissions are not consulted at query time, because the admin made that choice when linking.
- **Guard.** The URL still goes through the SSRF guard and `allow_private` as for any source.

## 8. Data model and migrations

### 8.1 Telemetry tables (module `observability`, key `wmi.observability.telemetry`)

```sql
-- metrics
obs_series(id bigint generated always as identity primary key,
  metric text not null, labels jsonb not null, labels_hash bytea not null unique,
  environment_id uuid null, tenant text not null default '', source_id uuid null,
  first_seen timestamptz not null, last_seen timestamptz not null)
  -- indexes: (metric), GIN (labels jsonb_path_ops), (environment_id), (last_seen)
obs_samples_head(series_id bigint, ts_ms bigint, value float8, exemplar jsonb null)
  partition by range (ts_ms)              -- hourly partitions, dropped after compaction
obs_chunks(series_id bigint, start_ms bigint, end_ms bigint, n int, data bytea,
  primary key(series_id, start_ms)) partition by range (start_ms)      -- daily
obs_chunks_5m(...same...), obs_chunks_1h(...same...)                   -- daily / monthly
obs_metric_meta(metric text primary key, type text, unit text, help text)

-- logs
obs_log_streams(id bigint identity primary key, labels jsonb, labels_hash bytea unique,
  environment_id uuid null, tenant text, first_seen, last_seen)
obs_logs(ts timestamptz, stream_id bigint, severity smallint, body text,
  attrs jsonb, trace_id bytea null, span_id bytea null) partition by range (ts)  -- daily
  -- per partition: btree(stream_id, ts desc); GIN(body gin_trgm_ops) inside the hot window (≤ 30 days)

-- traces
obs_spans(trace_id bytea, span_id bytea, parent_span_id bytea, service text, name text,
  kind smallint, start_ns bigint, duration_ns bigint, status smallint, attrs jsonb,
  resource jsonb, events jsonb, links jsonb, environment_id uuid null, tenant text)
  partition by range (start_ns)                                        -- daily
obs_traces(trace_id bytea primary key, start_ns bigint, duration_ns bigint,
  root_service text, root_name text, spans int, errors int, services text[],
  environment_id uuid null, tenant text)                               -- partitioned daily
```

### 8.2 Configuration tables (key `wmi.observability.schema`)

```sql
obs_settings(singleton bool primary key, enabled bool, backends jsonb, retention jsonb,
  budgets jsonb, version int)                       -- backends: pg|vm|vl|vt, urls, sealed tokens
obs_datasources(id uuid pk, uid text unique, kind text, name text unique,
  url text, settings jsonb, sealed jsonb,           -- sealed: {password, token, ...} via Vault.Seal
  allow_private bool, via_agent uuid null, is_default bool,
  provisioned_from text null, created_by uuid, created_at, updated_at, version int)
obs_scrape_jobs(id uuid pk, name text unique, scraper text check (scraper in ('core','agent')),
  agent_id uuid null, targets jsonb, discovery jsonb, interval_s int, timeout_s int,
  relabel jsonb, metric_relabel jsonb, auth_sealed jsonb, sample_limit int, enabled bool, version int)
obs_ingest_tokens(id uuid pk, name text, token_hash bytea unique, prefix text,
  signals text[], environment_id uuid null, tenant text, fixed_labels jsonb,
  series_limit int, bytes_per_s int, created_by uuid, created_at, last_used_at, expires_at null, revoked_at null)
obs_agent_log_sources(id uuid pk, environment_id uuid, kind text, config jsonb,
  redact bool, enabled bool, version int)
obs_relabel_rules(id uuid pk, scope text, rules jsonb)          -- per ingest source kind
obs_alert_rule_groups(id uuid pk, folder_id uuid, name text, interval_s int,
  unique(folder_id, name))
obs_alert_rules(id uuid pk, uid text unique, group_id uuid, title text, kind text check (kind in ('alert','record')),
  queries jsonb, condition text, for_s int, keep_firing_s int, no_data text, exec_err text,
  labels jsonb, annotations jsonb, record jsonb null, paused bool,
  scope_snapshot jsonb, dashboard_uid text null, panel_id text null,
  provisioned_from text null, updated_by uuid, updated_at, version int)
obs_alert_rule_state(rule_id uuid, fingerprint bytea, state text, labels jsonb, value jsonb,
  started_at, last_eval, last_sent_at, primary key(rule_id, fingerprint))
obs_silences(id uuid pk, matchers jsonb, starts_at timestamptz, ends_at timestamptz,
  comment text, folder_id uuid null, created_by uuid, created_at, expired_at null)
obs_alert_state_history(id bigserial, rule_id uuid, fingerprint bytea, from_state text,
  to_state text, at timestamptz, value jsonb) partition by range (at)  -- daily, 30 days
obs_slos(id uuid pk, name text, folder_id uuid, sli jsonb, target numeric, window text,
  alerting jsonb, generated_rule_ids uuid[], version int)
obs_correlations(id uuid pk, source_uid text, label text, target jsonb, transform jsonb, version int)
obs_annotations(id bigserial pk, dashboard_id uuid null, panel_id text null,
  time_ms bigint, time_end_ms bigint null, tags text[], text text,
  environment_id uuid null, created_by uuid, created_at)
obs_query_history(id bigserial, user_id uuid, datasource_uid text, query jsonb,
  starred bool, comment text, at timestamptz)          -- unstarred kept 14 days
obs_snapshots(id uuid pk, key_hash bytea unique, dashboard jsonb, frames bytea,  -- zstd-compressed frames
  created_by uuid, created_at, expires_at)
obs_report_schedules(id uuid pk, dashboard_id uuid, cron text, recipients jsonb,
  panels_csv text[], created_by uuid, enabled bool)
obs_grafana_migrations(id uuid pk, source_url text, sealed jsonb, state text, report jsonb,
  created_by uuid, created_at)
```

### 8.3 Dashboards module changes (key `wmi.dashboards.schema`, next versions)

```sql
alter table dashboards add column uid text unique;            -- stable id; Grafana uid kept on import
alter table dashboards add column folder_id uuid null references dashboard_folders(id);
alter table dashboards add column columns smallint not null default 12 check (columns in (12,24));
alter table dashboards add column time jsonb not null default '{}';    -- from,to,timezone,refresh,hidePicker,weekStart,fiscalYearStart
alter table dashboards add column variables jsonb not null default '[]';
alter table dashboards add column annotations jsonb not null default '[]';  -- annotation queries
alter table dashboards add column links jsonb not null default '[]';
alter table dashboards add column tags text[] not null default '{}';
alter table dashboards add column provenance jsonb null;      -- {source:'grafana'|'grafana.com'|'file', id, revision, imported_at}
alter table dashboards add column provisioned_from text null;
dashboard_folders(id uuid pk, uid text unique, parent_id uuid null, title text,
  owner_kind text, owner_id uuid null, provisioned_from text null, created_at, version int)
dashboard_folder_permissions(folder_id uuid, principal_kind text, principal_id uuid,
  level text check (level in ('view','edit','admin')))
dashboard_library_panels(id uuid pk, uid text unique, folder_id uuid, name text,
  model jsonb, version int, updated_by uuid, updated_at)
dashboard_versions(dashboard_id uuid, version int, data jsonb, message text,
  created_by uuid, created_at, primary key(dashboard_id, version))  -- last 50
```

The widget config of the new **panel** types (`obs.timeseries`, `obs.stat`, `obs.gauge`, `obs.bargauge`, `obs.barchart`, `obs.table`, `obs.heatmap`, `obs.histogram`, `obs.logs`, `obs.traces`, `obs.nodegraph`, `obs.geomap`, `obs.statetimeline`, `obs.statushistory`, `obs.text`, `obs.alertlist`, `obs.piechart`, `obs.dashlist`, `obs.annolist`, `obs.placeholder`) is a Grafana-shaped panel model:

```json
{"datasource":{"uid":"wmi-metrics"},"targets":[{"refId":"A","expr":"…","legendFormat":"{{instance}}"}],
 "transformations":[…],"fieldConfig":{"defaults":{"unit":"bytes","thresholds":{…},"mappings":[…]},"overrides":[…]},
 "options":{…},"interval":"","maxDataPoints":null,"timeFrom":null,"timeShift":null,
 "repeat":"server","repeatDirection":"h","library":null,"links":[…]}
```

Keeping Grafana's shape makes import nearly lossless and lets people paste Grafana panel JSON. The dashboards validator checks it against a JSON Schema per panel type. The existing 512 KiB limit per dashboard rises to 2 MiB for dashboards in 24-column mode, because imported dashboards are large.

### 8.4 Migration order and safety

1. `wmi.observability.schema` v1 creates the config tables. `wmi.observability.telemetry` v1 creates the parent partitioned tables. The maintenance loop creates partitions (today plus 2 days ahead) at start and hourly. Both migrations are additive and run in the normal module migration transaction.
2. The `pg_trgm` extension is created when possible (`CREATE EXTENSION IF NOT EXISTS pg_trgm`). Failure is tolerated and recorded in `obs_settings`.
3. The dashboard columns are additive with defaults. Existing dashboards are unchanged (12 columns, no folder).
4. `dashboard_sources` (planned in the dashboard design, phase l) is **not created**. If it exists by the time this ships, migration `wmi.dashboards.schema` v_n copies rows into `obs_datasources` (sealed secrets re-sealed for the new purpose with `SealFor`) and drops it.
5. `service_logs` removal is a later migration (O4-3), after one release with both.
6. Down-migrations exist for the config tables (tests run up → down → up). Dropping telemetry tables is not done by down-migration. Data removal happens only from the Storage page with confirmation.

## 9. API and spec.go entries

### 9.1 Routes

All routes go into `internal/modules/api/spec.go` with their access, so they appear in `docs/openapi.json`, the API Explorer, the MCP tool list (read routes) and the CLI. The access names are the catalog's own (`user`, `admin`) plus rights (§11.1). "Scoped" means results are cut to the caller's reach.

**Query and Explore**

| Method and path | Purpose | Access |
|---|---|---|
| `POST /api/observe/query` | Run panel/Explore queries (`{queries[], range, maxDataPoints, intervalMs, scopedVars}`) → frames | `observability.read`; per-source query permission; scoped |
| `POST /api/observe/query/stream` | SSE: live tail of logs, streaming long queries | Same |
| `GET /api/observe/datasources/{uid}/metadata` | Metric names, label names/values, tables/fields (`?kind=&match=&q=`) | Same |
| `GET /api/observe/history`, `PUT /api/observe/history/{id}`, `DELETE …/{id}` | Query history and stars | Own |
| `POST /api/observe/annotations`, `GET …`, `PUT/DELETE …/{id}` | Native annotations | Dashboard edit, or `observability.write` for organization-wide |
| `GET /api/observe/traces/{traceId}` | One trace | Scoped |

**Data sources**

| Method and path | Purpose | Access |
|---|---|---|
| `GET /api/observe/datasources` | List (no secrets; `hasX` flags) | `observability.read`, filtered to sources the caller may query |
| `POST /api/observe/datasources`, `PUT …/{uid}`, `DELETE …/{uid}` | Manage | `observability.admin`; step-up on credential, `allow_private` or `via_agent` change |
| `POST /api/observe/datasources/{uid}/test` | Health check now | `observability.admin` |
| `GET/PUT /api/observe/datasources/{uid}/permissions` | Groups that may query | `observability.admin` |

**Ingestion and storage**

| Method and path | Purpose | Access |
|---|---|---|
| `POST /otlp/v1/metrics`, `/otlp/v1/logs`, `/otlp/v1/traces` | OTLP/HTTP ingest | Ingest token |
| `POST /ingest/v1/write`, `POST /ingest/v1/import/prometheus` | Remote write and text import (outside /api/, so no session or request-protection header) | Ingest token |
| `GET/POST /api/observe/ingest-tokens`, `DELETE …/{id}` | Tokens (shown once) | `observability.admin`, step-up on create |
| `GET/POST/PUT/DELETE /api/observe/scrape-jobs[/{id}]`, `GET …/{id}/targets` | Scrape jobs and target state | `observability.admin` |
| `GET/PUT /api/observe/agent-logs/{environmentId}` | Agent log sources | Admin, or `observability.admin` with a write grant on the server |
| `GET /api/observe/ingest/stats` | Rates, series, drops per source | `observability.admin` |
| `GET/PUT /api/observe/settings` | Enable, retention, budgets | `observability.admin` |
| `GET /api/observe/storage` | Sizes, cardinality top-N, thresholds (§4.2), recommendation | `observability.admin` |
| `POST /api/observe/storage/backends/{kind}` | Enable, disable or migrate an optional engine (job) | Admin, step-up |
| `GET /api/observe/cardinality?metric=&label=` | Cardinality explorer | `observability.admin` |

**Rules and SLOs**

| Method and path | Purpose | Access |
|---|---|---|
| `GET /api/observe/rules`, `GET …/{uid}`, `POST`, `PUT …/{uid}`, `DELETE …/{uid}` | Alert and recording rules | Read: folder view. Write: folder edit and `observability.write` |
| `POST /api/observe/rules/preview` | Evaluate without saving | `observability.write` |
| `POST /api/observe/rules/{uid}/pause`, `…/resume` | | `observability.write` |
| `GET /api/observe/rules/{uid}/state`, `…/history` | Instances and state history | Folder view |
| `GET/POST /api/observe/silences`, `PUT/DELETE …/{id}` | Silences, evaluated before an alert is raised (§3.4) | Read: `observability.read`. Write: `observability.write` (folder edit for folder-scoped silences); audited |
| `POST /api/observe/rules/import` | Prometheus rule YAML or Grafana provisioning (`?dryRun=1`) | `observability.write` |
| `GET /api/observe/external-rules/{uid}` | Rules of an external Prometheus/Loki | Source query permission |
| `GET/POST/PUT/DELETE /api/observe/slos[/{id}]`, `GET …/{id}/report` | SLOs and their budget report | Folder view / edit |
| `GET/POST/PUT/DELETE /api/observe/correlations[/{id}]` | Correlations | `observability.admin` |

**Dashboards (additions to the dashboards module)**

| Method and path | Purpose | Access |
|---|---|---|
| `GET/POST/PUT/DELETE /api/dashboard-folders[/{id}]`, `GET/PUT …/{id}/permissions` | Folders | Folder admin |
| `GET/POST/PUT/DELETE /api/dashboard-library-panels[/{uid}]`, `GET …/{uid}/connections` | Library panels | Folder view/edit |
| `GET /api/dashboards/{id}/versions`, `GET …/versions/{version}`, `POST …/versions/{version}/restore` | Versions | View / edit |
| `POST /api/observe/snapshots`, `GET /api/observe/snapshots/{key}` (signed-in only), `DELETE /api/observe/snapshots/{id}` | Snapshots | Create: view, with an explicit `acknowledgeDataSharing`. Read: key |
| `POST /api/dashboard-import/grafana` | Grafana JSON, or `{"gnetId":1860,"revision":…}` (`?dryRun=1` returns the conversion report and inputs) | User; external fetch setting for `gnetId` |
| `POST /api/observe/migrations/grafana`, `GET …/{id}` | Bulk migration from a Grafana instance | Admin, step-up |
| `GET/POST /api/observe/reports`, `PUT/DELETE /api/observe/reports/{id}`, `POST …/{id}/run` | Scheduled reports | Dashboard edit |
| `GET /api/dashboards/{id}/export?format=grafana` | Export as Grafana JSON (best effort) | View |

### 9.2 spec.go entries (form)

The entries follow the existing tuple `{method, path, summary, input, output, access, status, description}`. Representative lines:

```go
{"POST", "/api/observe/query", "Run observability queries", "ObserveQueryRequest", "ObserveQueryResponse", "user", 200, "Runs up to 26 queries (refId A–Z) against data sources the caller may query, with variables already resolved by the caller or passed as scopedVars. WeManageIt metrics, logs and traces are cut to the caller's environments by matchers added after parsing; external sources are queried with the source's own credentials, which are never returned. Results are data frames. Budgets: 30 s, 10 000 series, 11 000 points per series, 16 MiB."},
{"GET", "/api/observe/datasources", "List data sources", "", "ObserveDatasource[]", "user", 200, "Sources the caller may query, with their kind and capabilities. Credentials are shown only as hasPassword, hasToken and similar flags."},
{"POST", "/api/observe/datasources", "Create a data source", "ObserveDatasourceInput", "ObserveDatasource", "admin", 201, "Needs observability.admin. Credentials are sealed and never returned. URLs are checked by the outbound guard: private addresses only with allowPrivate (step-up sign-in), metadata addresses never. viaAgent sends queries through that agent instead of from Core."},
{"POST", "/api/observe/ingest-tokens", "Create an ingest token", "ObserveIngestTokenInput", "ObserveIngestTokenCreated", "admin", 201, "Needs observability.admin and a recent step-up sign-in. The token is shown once and stored hashed. Data sent with it is labelled with its environment and tenant whatever the payload says."},
{"POST", "/otlp/v1/metrics", "Send OTLP metrics", "binary", "OK", "ingest", 200, "OTLP/HTTP protobuf or JSON, gzip allowed, at most 16 MiB. Authorization: Bearer <ingest token> with the metrics signal. 429 when the token's rate or series limit is exceeded; 503 while storage is unavailable (retry)."},
{"POST", "/api/v1/write", "Prometheus remote write", "binary", "OK", "ingest", 204, "Remote-write 1.0 (snappy protobuf). Same token rules as OTLP."},
{"POST", "/api/observe/rules", "Create an alert or recording rule", "ObserveRuleInput", "ObserveRule", "user", 201, "Needs edit on the folder and observability.write. The rule evaluates with the environments its editor can read, recorded on save. Firing instances raise alerts of type observability_rule with key obs:<fingerprint> (resolved when they recover) unless a silence matches; Alerters and Incidents' rules take them from there."},
{"POST", "/api/dashboards/import/grafana", "Import a Grafana dashboard", "GrafanaImportInput", "GrafanaImportResult", "user", 200, "A Grafana dashboard JSON, or gnetId and revision to fetch from grafana.com when external fetches are enabled. dryRun returns the inputs to map (data sources, constants) and the conversion report per panel."},
{"GET", "/api/prom/api/v1/query_range", "Prometheus-compatible range query", "", "PromResponse", "user", 200, "For Grafana and other Prometheus clients during migration. Authenticates with an API token; results are cut to the token owner's environments."},
```

New `access` value `ingest` marks token-authenticated ingest routes, which bypass sessions and CSRF but not rate limits. The `authorize()` chain gets an `ingest` branch that accepts only ingest tokens and only on these paths. Component schemas (`ObserveQueryRequest`, `Frame`, `ObserveDatasource`, `ObserveRule`, `GrafanaImportResult`…) are `typed(...)` from the Go structs, as for dashboards.

### 9.3 Compatibility APIs

These are read-only, authenticated with a WeManageIt API token, and scoped to its owner:

- `GET|POST /api/prom/api/v1/{query,query_range,series,labels,label/{name}/values,metadata}`.
- `GET /api/loki/loki/api/v1/{query,query_range,labels,label/{name}/values,series}`.

An existing Grafana can then add WeManageIt as a Prometheus and Loki data source while people migrate, and other tools (k9s, promtool, Alertmanager consumers) can read the data.

### 9.4 MCP and CLI

MCP read tools: `observe_query` (budgets halved), `observe_datasources`, `observe_rules`, `observe_trace`. CLI: `wmi observe query|rules import|datasources|ingest-tokens create` and `wmi dashboards import --grafana file.json|--gnet 1860`.

## 10. UI: pages and the panel editor

### 10.1 Observe area

The Observe area is added to the header switcher after Status. Page ownership lives in `web/src/lib/workspaces.ts`.

| Page | Contents |
|---|---|
| **Explore** (`#observe/explore`) | Data source picker; query editor (Builder / Code); time range; Run (Shift+Enter); split pane (two queries side by side with time sync); results by type: graph and table for metrics, volume histogram and log list for logs, trace search results and trace view for traces; "Add to dashboard"; query history drawer; inspector |
| **Metrics** (`#observe/metrics`) | The metrics browser: search metrics, see type, unit and help, and breakdowns by label as small multiples. Cardinality per metric for admins |
| **Logs** (`#observe/logs`) | The logs browser: services, levels over time, top labels; "Open in Explore". The current **Service logs** page becomes a preset here |
| **Traces** (`#observe/traces`) | Service list with rate, errors and duration (RED) from spans, the service graph (node graph), trace search |
| **Alert rules** (`#observe/rules`) | Rules by folder and group with state, health and last evaluation; silences (create from an instance, list, expire); create and edit; state history; import |
| **Recording rules** | The same list, filtered to `record` |
| **SLOs** | List with target, SLI, error budget remaining and burn rate; create wizard |
| **Data sources** | List with health; add wizard by kind; permissions tab; "Explore" and "Build a dashboard" shortcuts |
| **Ingestion** | Tabs: Agents (metrics interval, log sources per server), OTLP, Remote write, Scrape jobs (targets with up/down, last error, duration), Tokens, Relabel rules, Drops |
| **Storage** | Backends and their state, size per signal, retention, cardinality top-N, the threshold meters of §4.2 with the recommendation, enable or migrate an engine |
| **Correlations** | Source → target rules with a test pane |

### 10.2 Panel editor

The panel editor opens from a panel's menu (**Edit**, `e` while the panel is focused) as a full-screen view inside the dashboard. It follows Grafana's layout, so imports and habits carry over. It is built from Graphite components.

```
┌──────────────────────────────────────────────────────────┬──────────────────────────────┐
│ ← Back to dashboard   Panel title        [Table view] [Discard] [Save]  │ Visualization ▾ (search)   │
├──────────────────────────────────────────────────────────┤ ─ Options search ─────────── │
│                                                          │ Panel: title, description,   │
│                   Live preview (the real panel)          │   transparent, links, repeat │
│                                                          │ Tooltip · Legend · Axis      │
│                                                          │ Graph styles (per type)      │
├──────────────────────────────────────────────────────────┤ Standard options: unit, min, │
│ [Queries 3] [Transformations 2] [Alert 1]                 │   max, decimals, display     │
│ Data source: wmi-metrics ▾  Query options: max points,    │   name, colour scheme, no    │
│   min interval, relative time, time shift                 │   value                      │
│ A  Builder | Code   metric ▾  labels  operations  ⋯       │ Data links                   │
│    Legend {{instance}}  Format: time series  Type: range  │ Value mappings               │
│ B  …                                                      │ Thresholds (named steps)     │
│ + Query  + Expression                                     │ Overrides (+ Add override)   │
└──────────────────────────────────────────────────────────┴──────────────────────────────┘
```

- **Visualization picker.** Every panel type with a preview of how the current data would look. "Suggestions" ranks types from the frame shape, as Grafana does.
- **Query editors per source.**
  - The PromQL builder has metric, label filters, operations (rate, sum by, histogram quantile…) and a "hints" line ("Consider rate() for counters").
  - The Code mode has autocompletion of metric names, labels and functions from the metadata endpoint, with syntax errors and unsupported-feature errors inline.
  - LogQL has a builder and code. SQL has a code editor with macros and a table/column browser. Lucene and Zabbix have field pickers. JSON/HTTP has a URL, parser and columns.
  - The code editor is the Monaco editor Automation already uses, with PromQL, LogQL and TraceQL tokenizers added.
- **Transformations tab.** An ordered list of steps. Each step shows its output in a debug view (input → output table). Steps can be disabled and reordered.
- **Alert tab.** "New alert rule from this panel" copies the queries, sets the dashboard and panel links, and lists the panel's rules with their state.
- **Table view toggle.** Shows the raw frames in a table.
- **Inspector** (`i`): Data, Stats, Query, JSON, Panel JSON (editable, validated).
- **Library panel.** "Unlink" and "Save as library panel".
- **Undo/redo** follows the dashboard edit session (dashboard design §6.2).
- **Keyboard.** Every control is reachable. Options are a single column of collapsible sections with headings, and the options search filters them.

### 10.3 Dashboard additions

- **Toolbar.** Time picker (relative and absolute, recent ranges, time zone, fiscal year), refresh picker (off, 5 s with a minimum the admin can raise, … 1 d), variables bar (pills; ad hoc filter pills) and the annotations toggles.
- **Rows** that collapse and repeat. Panels can be **viewed** full-screen (`v`).
- **Settings tabs.** General, Variables (editor with preview of values and the dependency graph), Annotations, Links, Versions (diff and restore), Permissions (folder inheritance shown), JSON model (edit, validated).
- **Share menu.** Link (with time and variables, shortened), Snapshot (signed-in only), Export (WeManageIt JSON, Grafana JSON), Embed (panel iframe for signed-in viewers only).
- **Import** (`#dashboard/import`): upload, paste, or Grafana.com ID/URL. Then the inputs step maps `${DS_*}` to local data sources, then the conversion report, then import into a folder.

### 10.4 Folders and library panels

Manage dashboards (dashboard design §1) gets a folder tree with breadcrumbs, a search across titles, tags and panel titles (via the Search sibling's index), bulk move, and a "Library panels" tab with usage.

### 10.5 Graphite and accessibility

- Every panel type has a text equivalent: the summary label and the **Show data table**, as `LineChart` does today.
- Threshold steps have names. Status, state timeline and status history cells show words or icons, not colour alone.
- Pie slices have direct labels and a legend table.
- Heatmaps and geomaps rely on the data table for exact figures.
- Palettes are limited to the contrast-checked categorical set and the sequential and diverging ramps from the dataviz rules.
- "Gradient" fills are allowed only as value encodings, never as decoration.
- Panel option values that cannot meet contrast (custom colours from imports) are mapped to the nearest palette entry on import, with a note in the conversion report. A "keep original colours" switch exists per dashboard for wall screens, and it is decision 8.

### 10.6 Rendering

- **uPlot** (MIT, about 50 KB minified) draws time series, bar charts, histograms, heatmaps, state timeline and status history. It handles 100 k+ points smoothly on small laptops, where SVG `LineChart` would stall.
- Canvas drawing is paired with an off-screen data table and an ARIA summary.
- Frames are sent as **Apache Arrow IPC** streams (decision 9) and decoded in a web worker with the `apache-arrow` package (pinned version, loaded only by Observe and panel chunks). Transformations run in the same worker. JSON frames stay available (`Accept: application/json`) for API clients, MCP and tests.
- Each panel type is a separate lazy chunk.

## 11. Permissions and scoping

### 11.1 Rights

| Right | Grants | Default holders |
|---|---|---|
| `observability.read` | Explore, metrics/logs/traces browsers, query WeManageIt data (scoped), and query external sources the caller's groups may use | Viewer and above |
| `observability.write` | Alert and recording rules, SLOs, annotations organization-wide, library panels (with folder edit) | Operator and above |
| `observability.admin` | Data sources, ingestion, ingest tokens, scrape jobs, correlations, storage settings, cardinality | Admin |

Dashboards keep their own sharing (view and edit). Folders add view, edit and admin, which their dashboards, library panels, rules and SLOs inherit. Admins have everything.

### 11.2 WeManageIt data: scoped by labels the sender cannot forge

- Every series, stream and span carries `wmi_environment` (the server or environment it came from) and `wmi_tenant` (the workspace, §11.3), **set by the writer from the authenticated sender**:
  - agent → its environment;
  - ingest token → its bound environment and tenant;
  - scrape job → the job's environment, or the agent's for agent scrapes;
  - Core's own data → empty (instance level).
- In resources mode, the viewer's reach (`platform.Reach`, the helper from sec-11 and sec-15) gives the environments they may read. The query layer injects them (§6.2).
- Instance-level series (Core internals, ingest without environment) need `observability.read` granted at instance scope, which admins have and others may be given.
- Virtual series (§5.7) and the inventory source are scoped by their modules' own filters (`scoped(list, reach)` in alerts, `permitsNamed` in uptime).
- **Logs need more care.** Container and journald logs can hold secrets. Reading `wmi-logs` for an environment needs the same `logs` specific right that container logs need today (`logsRole`), not only server read. The query layer checks it per environment and drops environments without it from the injected matcher.

### 11.3 Workspaces

Following sec-15's workspace authorization:

- Data sources, alert rules, folders and ingest tokens may belong to a workspace (`tenant`).
- Workspace members see that workspace's items. Instance items are visible as their rights allow.
- Data ingested with a workspace-bound token is tagged `wmi_tenant=<workspace>` and readable only by that workspace's members, plus admins.

### 11.4 External data sources

External sources are not filterable per row, so access is per source:

- A source lists the groups (and, in resources mode, users) that may **query** it. Admins can always query.
- A dashboard panel on a source the viewer may not query shows "Not available to you", as widgets do. The dashboard editor warns when sharing a dashboard whose sources some recipients cannot query.
- Variables on such sources return no options for that viewer.

### 11.5 Snapshots

A snapshot holds **data**, not queries. Creating one shows exactly what will be readable by any **signed-in** user with the link: the data the creator can see now. It needs `acknowledgeDataSharing: true` and is audited with the dashboard, the panel count and the expiry.

- The key is 32 random bytes, stored hashed, with an expiry of at most 30 days.
- The creator or an admin can delete it.
- Reading a snapshot always needs a signed-in session (decision 7). There is no public snapshot setting.

### 11.6 Public dashboards

Decision 7 kept sharing signed-in only until O20, which adds public links under these conditions:

- Off until an administrator allows them (Settings, Dashboard Sharing); turning the setting off stops every link at once.
- Only someone with admin access to the dashboard makes a link, and acknowledges that its data becomes public. The key is shown once and stored as a digest; links can expire and be revoked, and create and revoke are audited. Views are counted, not audited one by one.
- A visitor's cookies and headers are ignored. The link serves only the dashboard's saved queries, with only the variables and ranges the sharer allowed, and refreshes no faster than every 30 seconds, from a cache.
- Data is read with the sharer's scope frozen when the link was made, intersected with their scope now. A sharer who is disabled or loses access to the dashboard stops the link. Inventory, annotation and profile sources, Action buttons and custom panels are never served.
- Requests are rate limited per link and per address; the page has its own strict CSP and no app shell. Revoked, expired and unknown links answer 404 alike.

### 11.7 Secrets and audit

- Sealed: data source credentials, scrape auth, the bearer tokens of the optional engines, and the Grafana migration token. All use `Vault.Seal`/`SealFor` with a purpose string per kind.
- Hashed: ingest tokens and snapshot keys.
- **Never logged or exported.** Errors from sources are scrubbed. The query inspector shows the interpolated query, not headers. Exports omit sealed fields. A test (§14.4) feeds known secrets through every path and greps logs, traces, audit and API output for them.
- **Audit events** (`observability.*`): data source create, update and delete (fields changed, never values); `allow_private` and `via_agent` changes; ingest token create and revoke; scrape job changes; rule changes; silence create, update and expire; storage backend changes and data removal; snapshot create and delete; plugin connection use by a data source (link, unlink and every unseal, §7.5); Grafana migration; agent log source changes.
- Queries themselves are not audited (volume). Query history is per user and private.
- **Step-up** is required for: creating ingest tokens; changing data source credentials, `allow_private`, `via_agent` or a plugin connection link; storage backend changes and data deletion; and Grafana instance migration.

### 11.8 Abuse limits

- Query budgets (§6.5) per user and instance.
- Ingest per token (series, bytes/s) and globally (writer queue depth, after which senders get 429/503).
- Scrape targets per job (1 000).
- Explore live tail: 2 per user, 30 minutes each.

## 12. Grafana import and migration

### 12.1 Dashboard JSON

The import steps:

1. **Parse.** Grafana dashboard JSON with `schemaVersion` 16 to current. Older schema versions are upgraded by porting Grafana's migration steps that matter: graph to timeseries, singlestat to stat or gauge, table-old to table, `rows` to panels.
2. **Inputs.** Map `__inputs` (`DS_PROMETHEUS`, constants) and `${DS_*}` / datasource uid references to local data sources by kind. Variables of type `datasource` stay variables.
3. **Panels.** Map each by type (§2.1).
   - Unknown or deferred types (canvas, third-party plugins, flame graph) become **placeholders** that keep the original JSON and say "Canvas panels aren't supported yet. The original is kept."
   - `gridPos` keeps its 24-column coordinates on a 24-column dashboard. Breakpoint layouts below `lg` are derived as the dashboard design describes.
4. **Queries.** Queries are kept verbatim. PromQL is parsed against the subset when the target is `wmi-metrics`, and unsupported constructs are listed per panel ("uses holt_winters; enable VictoriaMetrics or edit").
5. **Metric names.** A mapping table rewrites well-known exporter metrics only when the target is `wmi-metrics` and the source metric is absent but an equivalent exists. For example, `node_*` from node_exporter is native, so it needs no rewrite. cAdvisor names are mostly native. `kube_*` from kube-state-metrics needs a scrape job, which the report suggests.
6. **Variables, annotations, links, time settings, tags** are carried over. Legacy dashboard alerts (`panel.alert`) become alert rules **as a draft** for review.
7. **Library panels** referenced by uid: inlined, or created as library panels when the import is a migration.
8. **Report.** For each panel: imported as is, imported with changes (what), or placeholder (why). It is shown before saving (`dryRun`) and kept in `provenance`.

### 12.2 Grafana.com by ID

- `gnetId` and an optional revision are fetched by Core from `https://grafana.com/api/dashboards/{id}/revisions/{rev}/download` through the guard. This needs external fetches enabled and `grafana.com` on the allowlist (dashboard design decision 6), and admins see that hint when it is off.
- The download is cached per (id, revision) for 24 h.
- Offline instances paste JSON instead.
- Templates for "Node Exporter Full" (1860) and "cAdvisor" equivalents ship as WeManageIt-native templates as well, so the common case needs no external fetch.

### 12.3 Migrating a whole Grafana instance

Observe → Data sources → **Migrate from Grafana**: URL and a **service account token** (Viewer, or Admin if data source details are wanted). The token is sealed and goes through the guard (private network allowed per this migration, step-up).

A job reads `/api/folders`, `/api/search`, `/api/dashboards/uid/*`, `/api/datasources` (Grafana never returns secret values, so credentials are **asked for** per data source in the review step), `/api/library-elements`, `/api/v1/provisioning/alert-rules`, and `contact-points`, `policies` and `mute-timings`. Observability's importer maps these itself through the owning modules' APIs:

- **Contact points** become Alerters (`alerts` module API) where the kind exists: email, Slack, Discord, Teams, Telegram, webhook, ntfy, Gotify, PagerDuty, Opsgenie and others the alerts module supports. Secrets are asked for, since Grafana doesn't return them.
- **Notification policies** become Incidents rules with `labelMatchers`, plus escalation policies (Incidents API) when Incidents is enabled. Otherwise they become type and level filters on the Alerters.
- **Mute timings** become maintenance windows where they are one-off, and are listed otherwise.

Whatever doesn't map is listed for the user in the plan: nested policy timings, `continue` chains, templates and unsupported contact point kinds.

It produces a plan (folders, dashboards, sources, rules, with conflicts), which the admin applies. The job is resumable and idempotent by uid. Permissions are mapped where Grafana teams match WeManageIt groups by name, and otherwise left to the admin, with a list.

### 12.4 Provisioning as code

The provisioning directory (or Git repository via an existing GitOps sync) holds:

```
observability/
  datasources/*.yaml     # Grafana's provisioning format accepted; secrets as ${secret:backend/path} refs
  dashboards/<folder>/*.json   # Grafana or wmi.dashboard/v1
  rules/*.yaml           # Prometheus rule groups or Grafana alerting provisioning
  slos/*.yaml
```

The declarative instance YAML (Platform) gains an `observability:` section with the same content inline. Applying shows a plan and needs step-up for data source credential changes. Provisioned items are read-only in the UI and show their source. "Copy to edit" makes an unmanaged duplicate.

## 13. Phases and merge requests

Each phase is its own commit series on one build branch from the latest main, with Go tests, Playwright tests (`npm run test:observe`), `docs/OBSERVABILITY.md` (new) and `docs/DASHBOARDS.md` updated, OpenAPI regenerated from `spec.go`, screenshots in the Graphite matrix, the agent size guard green, and a check in the running app with `TLS=off`.

Prerequisites: **dashboard phase b** (hub, cache, filtering) for O3. **Dashboard phase j** (shares, team and organization dashboards) for O10's folders and permissions. Dashboard phase h is **replaced** by O3 and O8 and is not built separately.

| Phase | MR | Contents | Depends on |
|---|---|---|---|
| **O1** | Telemetry store | `internal/telemetry/{model,pgstore,ingest}`. Migrations of §8.1 and settings. Head writer, Gorilla chunks, compaction, 5 m/1 h rollups, partition maintenance and retention on the active Core. Core self-metrics (§5.5). Agent `metrics.v1` with node_exporter names (§5.1). Storage page (sizes, retention) | — |
| **O2** | Query engine | PromQL parser and evaluator (subset), scope injection, budgets, cache key class. Virtual `wmi_*` families (§5.7). `POST /api/observe/query`, metadata. Prometheus-compatible read API (§9.3). Explore (metrics) with the code editor. `observability.*` rights | O1 |
| **O3** | Panels I and the panel editor | uPlot. Panel widget types: time series, stat, gauge, bar gauge, table, text. Field config (units, thresholds, mappings, overrides, links). Panel editor. Variables engine (query, custom, constant, textbox, interval, data source; chaining; formats; URL). Repeating rows and panels. 24-column mode, rows, versions, JSON model. `wmi-metrics` builder. `wmi-inventory` source | O2, dashboards b |
| **O4** | Logs | Log store; service logs into it (dual-write); agent log sources (journald, files, containers) with redaction; LogQL subset; logs panel; Explore logs with volume, context and live tail; `query.Logs` for Search; Loki-compatible read API; S3 archive moved onto the store | O2 |
| **O4-3** | Service logs cleanup | Remove `service_logs` (one release after O4) | O4 + 1 release |
| **O5** | External sources I | Source framework, sealed credentials, guard, `allow_private`, health checks, permissions. Prometheus, VictoriaMetrics, Loki, JSON/HTTP. Mixed and `-- Dashboard --` sources | O3 |
| **O6** | Ingest | OTLP/HTTP (metrics, logs, traces into the store; traces kept only from O7 on), remote_write and text import, ingest tokens, relabeling, scrape jobs (Core and agent), WeManageIt discovery, Ingestion page | O1, O4 |
| **O7** | Traces | Span store; Core's local tracing sink; TraceQL subset; traces panel and Explore traces; service graph and node graph (with the service-map renderer); exemplars; correlations; Jaeger/Tempo sources | O6 |
| **O8** | Panels II and transformations | Bar chart, pie, heatmap, histogram, state timeline, status history, dashboard list, annotations list. All transformations of §2.3 in a worker. Annotations (native and query, built-in WeManageIt sources). Metrics and logs browsers | O3 |
| **O9** | Alerting, recording rules, SLOs | Expressions, evaluator, rule state and history, `alerts.Raise`/`Resolve` path (type `observability_rule`), silences and maintenance-window muting, Grafana contact point and policy mapping (used by O10), alert list panel, Prometheus rule import, external rule listing, SLOs with generated rules, synthetic monitoring series | O2 (O5 for external-source rules) |
| **O10** | Grafana import, folders, library panels | Grafana JSON import with conversion report, Grafana.com by ID, folders and folder permissions, library panels, Grafana instance migration, Grafana export | O3, O8, dashboards j |
| **O11** | External sources II | InfluxDB, PostgreSQL, MySQL, Elasticsearch/OpenSearch, CloudWatch, Zabbix; ad hoc filters; access via agent | O5 |
| **O12** | Optional engines | VictoriaMetrics and VictoriaLogs as Core-managed services (containers, native, operator); dual-write and migration jobs; LogQL → LogsQL translation; backups of engines; threshold recommendations; VictoriaTraces behind a flag | O4, O6 |
| **O13** | Sharing and lifecycle | Signed-in snapshots, scheduled reports (link + CSV) and print stylesheet, provisioning as code (files, Git, declarative YAML), k6 Automation template and dashboard | O10 |
| **O14** | Geomap | Offline world outline, markers, heatmap and route layers, optional tile URL | O8 |

**Parallel work.** After O3, the panel phases O8 and O14 and the source phases O5 and O11 can run in parallel sessions, because each panel type and each source kind has its own directory and the registries are append-only. O4 and O6/O7 touch the ingest writer and should not overlap with each other.

**Size.** O1–O3 make a usable "Grafana for WeManageIt's own data". O4–O9 reach parity with the common Grafana + Prometheus + Loki + Alertmanager stack. O10–O13 make migration painless.

## 14. Test plan

### 14.1 Correctness

- **PromQL.** Golden tests: about 600 query and dataset cases (adapted from the Prometheus `promqltest` scripts, Apache-2.0, vendored as test data), evaluated by our engine and compared with recorded Prometheus results, with a 1e-9 relative tolerance. Every unsupported function returns the named error. A parser fuzz test runs with `go test -fuzz` in CI for 60 s.
- **LogQL and TraceQL.** Table tests per operator. LogQL → LogsQL translation is checked by golden strings. When the VictoriaLogs engine is enabled in the CI job, results are compared with Postgres for the same data.
- **Gorilla chunks.** Round-trip property tests (NaN, ±Inf, stale markers, out-of-order rejection, duplicate timestamps), fuzzed decoder, and compaction idempotency.
- **Rollups.** For each function, results from 5 m and 1 h rollups match raw results within the documented tolerance, or the planner refuses to use them (for example `irate`).
- **OTLP.** Protobuf and JSON fixtures from the OTel proto repository (Apache-2.0). Delta-to-cumulative, histograms and the resource-to-`target_info` mapping.
- **remote_write.** Fixtures generated by Prometheus. Snappy and size limits.
- **Scrape parser.** Prometheus text and OpenMetrics conformance fixtures, plus fuzzing.
- **Transformations** (TypeScript). Unit tests per transformation with Grafana-documented examples.
- **Field config and units.** Table tests of unit formatting against Grafana's documented outputs.

### 14.2 Grafana import

- **Corpus.** The 100 most-downloaded Grafana.com dashboards are fetched by a CI job (not committed, because licences vary) and imported in dry-run. The job reports per-panel fidelity. The gate is ≥ 95 % of panels "as is" or "with changes", no import error, and ≥ 90 % of their PromQL in the subset.
- **Committed fixtures.** Hand-written dashboards covering every panel type, every variable type, repeats, rows, library panels, legacy graph/singlestat, schema versions 16, 27, 36 and current, and legacy alerts.
- **Round trip.** Import → export Grafana JSON → import is stable.
- **Instance migration.** Against a recorded Grafana API (HTTP fixtures).

### 14.3 Permissions and scoping (in the permission matrix)

- For each role, resources-mode grant set and workspace: queries on `wmi-metrics`, `wmi-logs` and `wmi-traces` return only permitted environments. A **property test** generates random PromQL and LogQL (selectors, subqueries, `label_replace`, `or`, `absent`, `offset`) and asserts that no returned series carries a forbidden `wmi_environment`.
- Logs need the `logs` specific: server read without it returns nothing from `wmi-logs`.
- Senders cannot forge labels: OTLP, remote_write and agent payloads carrying `wmi_environment`/`wmi_tenant` are overwritten, tested per path.
- External sources: a non-permitted group gets 403 on query and "Not available to you" in panels. Variables return no options.
- Rules evaluate with the saved scope, and a scope shrink on the editor's next save is reflected.
- Snapshots and shared links refuse anonymous requests.
- Snapshots: expiry, deletion, the acknowledgement requirement.
- Shared dashboards read as the viewer (the dashboard design's existing tests extended to panels).

### 14.4 Security

- **SSRF**, for every source kind, scrape jobs, Grafana.com and Grafana migration: private, loopback, link-local, CGNAT and metadata addresses (IPv4, IPv6 and mapped); DNS rebinding (first answer public, second private); redirect to a private address; `allow_private` off and on; metadata refused even with `allow_private`. The tests reuse the guard's existing harness.
- **Secret leakage.** Known secret strings are configured into every credential field. The test then runs health checks, failing queries, exports, inspector, audit, logs (servicelogs capture), traces (tracing local sink) and API responses, and asserts that the strings are absent. This follows the pattern of `audit_secrets.go` in alerts and uptime.
- **SQL read-only.** `INSERT`, `UPDATE`, `DELETE`, `DROP`, `COPY … TO PROGRAM`, `SELECT pg_sleep`, multi-statement and `SET` attempts are all refused or time out. MySQL likewise.
- **Elasticsearch.** Bodies with scripts or non-search endpoints are refused.
- **Template injection** in `line_format` and data links cannot read files or environment variables. Text panel HTML is sanitized (XSS corpus).
- **Ingest tokens.** Hashed at rest, step-up enforced, revoked tokens rejected within 5 s on every replica.
- **Agent.** Log file allowlist enforced (`/etc/shadow` refused). Redaction patterns are applied before sending. Signed configuration and tasks are verified.

### 14.5 Performance and resources

- **Load on a 2 vCPU / 4 GiB VM** (CI nightly or a manual job; Docker is not available locally): 50 000 active series at 5 000 samples/s for 6 h on Postgres. Targets: compaction keeps up, p95 range query (24 h, 20 series) < 500 ms, 7-day query using rollups < 1 s, Core RSS growth < 300 MiB, no pool starvation (pool wait p99 < 50 ms).
- Logs at 2 M lines/day: p95 24 h substring search < 3 s with `pg_trgm`.
- A Go benchmark per evaluator function and chunk codec, with regression gates.
- A Playwright test of a 60-panel imported dashboard: first data < 2 s on LAN, no long tasks > 200 ms after first paint (worker decoding), and a memory ceiling.
- Agent: CPU < 1 % on an idle host for metrics at 15 s; binary size within the guard.

### 14.6 Operations

- **HA.** Two Cores. Kill the active one: scrape, compaction and evaluation move to the standby within the election timeout, no duplicate rule notifications (fingerprint dedupe in Incidents and Alerters), and the head flush window is respected.
- **Optional engines.** Enable VictoriaMetrics and VictoriaLogs (the CI job runs their containers). Then check dual-write, migration copy and verification, read switch, backup and restore of the engine snapshot, disable and copy back.
- **Migrations.** Up/down/up for configuration tables. Partition maintenance across a DST change and a month boundary. Retention drops the right partitions.
- **Upgrade test.** An instance with `service_logs` data upgrades through O4 and O4-3 without losing the last 7 days.

### 14.7 UI

Playwright suites for:

- Explore (metrics, logs, traces, split, history);
- the panel editor for every panel type and option category;
- variables (chained, multi, All, repeat);
- transformations debug;
- import with the conversion report;
- rules and SLO wizards;
- the Data sources and Ingestion pages.

They run in the Graphite matrix (widths, themes, high contrast, largest text) with axe checks. Keyboard-only paths cover the panel editor, the time picker and variables.

## 15. Decisions

Approved 2026-10-22. Where the decision differs from what the design first proposed, the sections above have been revised to match.

1. **Navigation.** A new **Observe** area; dashboards stay in Dashboard.
2. **Retention on Postgres** as designed: metrics 15 d raw, 90 d at 5 m, 400 d at 1 h; logs 7 d; traces 3 d.
3. **`pg_trgm`** is used when it can be created. Otherwise search falls back to bounded `ILIKE` scans (and `tsvector` where Search uses it), with a warning on the Storage page.
4. **Trace store.** **Jaeger v2** is the stable managed trace engine. **VictoriaTraces** is offered behind an experimental flag. Both are Core add-ons (§4.3).
5. **Go modules.** `klauspost/compress` is promoted to a direct dependency. OTLP and remote_write decoders are hand-written.
6. **Plugin connections as data sources.** **Allowed.** A Core data source may reference a plugin connection's sealed credential, under the rules of §7.5 (audited, scoped, and only for connections the caller may use), designed with plugin API 6.
7. **Sharing is signed-in only.** Snapshots are readable only by signed-in users. There are no public snapshots and no public (anonymous) dashboards (§11.5, §11.6).
8. **Imported colours** are mapped to the palette, with a per-dashboard "Keep original colours" switch.
9. **Frame transport.** **Apache Arrow IPC now.** The query API returns Arrow IPC streams (`Accept: application/vnd.apache.arrow.stream`), with JSON frames kept for API clients, MCP and tests. The web app adds the `apache-arrow` package at a pinned version (§10.6).
10. **Reports** are a link plus CSV. Chromium rendering is deferred.
11. **Agent and container log collection** is on by default at **errors only** (warnings and errors). Collecting everything is a per-server or per-source choice (§5.2).
12. **Gauges** are arcs with the value and the threshold name as text.
13. **Search ownership.** Observability owns the log store and the LogQL engine. Search calls `query.Logs` and `query.Tail` (§6.3).
14. **`labelMatchers`** (`=`, `!=`, `=~`, `!~` over alert `Details`) is added to Incidents rules by the Incidents build.
