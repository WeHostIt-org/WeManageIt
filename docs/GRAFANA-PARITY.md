<!-- Generated from internal/parity by go run ./cmd/parity -write docs/GRAFANA-PARITY.md. Edit internal/parity/features.yaml and cases.yaml, not this file. -->

# Grafana Feature Parity

How WeManageIt Observe covers what Grafana does, feature by feature, and the query checks that compare its results with Prometheus. **Match** means built to Grafana's level for the common cases. **Partial** means the useful core is built and named gaps are left. **Replaced** and **Managed** mean another part of the Grafana stack is covered by WeManageIt's own store or collector. **Defer** means sensible but not built yet. **Skip** means not built, for the reason given. Phases refer to the [design](design/observability-workspace.md).

## Summary

| Area | Features | Match | Partial | Replaced | Managed | Defer | Skip | Hand-off | n/a |
|---|---|---|---|---|---|---|---|---|---|
| [Dashboards and panels](#dashboards-and-panels) | 22 | 18 | 2 |  |  | 1 | 1 |  |  |
| [Variables and templating](#variables-and-templating) | 8 | 8 |  |  |  |  |  |  |  |
| [Transformations, overrides, thresholds, units](#transformations-overrides-thresholds-units) | 7 | 7 |  |  |  |  |  |  |  |
| [Annotations, Explore, correlations](#annotations-explore-correlations) | 9 | 8 | 1 |  |  |  |  |  |  |
| [Data sources](#data-sources) | 23 | 14 | 7 |  |  | 1 | 1 |  |  |
| [Alerting](#alerting) | 11 | 9 | 2 |  |  |  |  |  |  |
| [Organization, sharing and lifecycle](#organization-sharing-and-lifecycle) | 13 | 10 | 2 |  |  |  |  |  | 1 |
| [The wider Grafana stack](#the-wider-grafana-stack) | 10 | 3 | 1 | 3 | 1 | 1 |  | 1 |  |
| **All** | **103** | **77** | **15** | **3** | **1** | **3** | **2** | **1** | **1** |

## Query Checks

Each check writes the same generated series to Prometheus and to WeManageIt, runs the query over the same range on both, and compares the results series by series and point by point. They are run by hand with `go run ./cmd/parity compare` (see [Observability](OBSERVABILITY.md#grafana-parity)), which writes its results to a folder.

| Check | Query | Feature |
|---|---|---|
| Raw gauge series | `parity_temperature` | Prometheus |
| Arithmetic on a series | `parity_temperature * 2 + 1` | Prometheus |
| Counter rate, with a counter reset | `rate(parity_requests_total[5m])` | Prometheus |
| Instant rate | `irate(parity_requests_total[2m])` | Prometheus |
| Counter increase | `increase(parity_requests_total[10m])` | Prometheus |
| Aggregation by a label | `sum by (code) (rate(parity_requests_total[5m]))` | Prometheus |
| Ratio of two aggregations | `sum(rate(parity_requests_total{code="500"}[5m])) / sum(rate(parity_requests_total[5m]))` | Prometheus |
| Average, minimum and maximum over time | `avg_over_time(parity_temperature[10m]) + min_over_time(parity_temperature[10m]) - max_over_time(parity_temperature[10m])` | Prometheus |
| Gauge delta | `delta(parity_temperature[10m])` | Prometheus |
| Histogram quantile from classic buckets | `histogram_quantile(0.9, sum by (le) (rate(parity_latency_seconds_bucket[5m])))` | Prometheus |
| Top series | `topk(1, parity_temperature)` | Prometheus |
| Regular expression and negative matchers | `parity_requests_total{instance=~"a\|b", code!="200"}` | Prometheus |

## Dashboards and panels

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
| Canvas | **Defer** | A free-form drawing surface with bound elements. Large editor, low use in imports, and hard to make accessible. Imports keep a placeholder with a link to the original JSON | - |
| Other built-ins: Dashboard list, Annotations list, News (RSS), Welcome, Flame graph, XY chart, Trend, Candlestick, Datagrid | **Partial** | Dashboard list and Annotations list **Match** (O8). News **Match** (existing Feed widget). Flame graph **Match** (profiles data source). XY chart, Trend **Partial** via time series with a numeric x field (O8). Candlestick **Defer**. Datagrid **Skip** (it edits data in the browser) | - |
| Panel plugins from the Grafana catalog | **Skip** | They are JavaScript bundles that would run inside the authenticated app. Plugin API views and blocks remain the way to extend | - |

## Variables and templating

| Grafana feature | Verdict | How / why | Phase |
|---|---|---|---|
| Query variables | **Match** | Against any data source: `label_values(metric, label)`, `label_names()`, `metrics(regex)`, `query_result(expr)` for Prometheus-style sources; SQL query; LogQL label values; inventory lists (servers, monitors…). Regex filter and capture, sort, refresh on load or on time change, multi-value, include All (custom all value) | O3 |
| Custom, constant, textbox, interval (with auto), data source variables | **Match** | Interval auto uses steps and min interval like Grafana | O3 |
| Ad hoc filters | **Match** | Key/operator/value pills added to every query of the chosen data source. For PromQL they become injected label matchers; for LogQL, stream selectors; for SQL, a `$__adhocFilters` macro (not added silently) | O11 |
| Chained variables | **Match** | Dependency graph, cycle detection | O3 |
| Global variables (`$__interval`, `$__rate_interval`, `$__range`, `$__from/to` with formats, `$__dashboard`, `$__user.login`, `$__org`, `$timeFilter`) | **Match** | Same names, so imported queries run unchanged | O3 |
| Format options (`${var:csv}`, `regex`, `pipe`, `json`, `sqlstring`, `queryparam`, `raw`, `glob`, `lucene`, `percentencode`, `singlequote`, `doublequote`, `text`, `date`) | **Match** | Same syntax; SQL interpolation always quotes and escapes (`sqlstring`) unless `raw` is chosen explicitly and the data source allows it (§7.4) | O3 |
| Repeating panels and rows | **Match** | Horizontal or vertical repeat per value; cap of 48 repeats (as the dashboard design says) | O3 |
| Variables as URL parameters (`var-x=`) | **Match** | Same parameter names, so links from Grafana alerts keep working | O3 |

## Transformations, overrides, thresholds, units

| Grafana feature | Verdict | How / why | Phase |
|---|---|---|---|
| Transformations | **Match** for the common set | Add field from calculation (binary, reduce row, unary, cumulative, window), Concatenate, Config from query results, Convert field type, Extract fields (JSON, key=value, regex), Filter by name, Filter data by values, Filter by query, Format time, Group by, Grouping to matrix, Histogram, Join by field (outer, inner, OUTER tabular), Labels to fields, Limit, Merge, Organize fields (rename, reorder, hide), Partition by values, Reduce (series to rows, reduce fields), Rename by regex, Rows to fields, Series to rows, Sort by, Spatial (defer), Time series to table, Regression analysis (defer), Format string. Implemented in TypeScript in a web worker. The same package is compiled for Go-side use only where alert rules need it (§6.6 uses expressions, not transformations) | O8 |
| Field config: units | **Match** | Grafana's unit IDs (`bytes`, `decbytes`, `percentunit`, `s`, `ms`, `reqps`, `short`, currency, data rate, temperature…) with the same scaling, so imports keep their formatting | O3 |
| Min, max, decimals, display name (with `${__field.labels.x}`), no value, colour scheme | **Match** | Colour schemes are limited to the Graphite palettes: classic palette (categorical, contrast-checked), single colour, sequential ramps, threshold-based | O3 |
| Thresholds (absolute and percentage), threshold style on graphs | **Match** | Each threshold step has a **name** ("Warning", "Critical") shown in tooltips and table cells, so colour never carries meaning alone | O3 |
| Value mappings (value, range, regex, special) | **Match** | Mapping to text, icon and colour | O3 |
| Data links and actions | **Match** for links | Links interpolate `${__value.raw}`, `${__field.labels.x}`, `${__url_time_range}`. Links to other dashboards keep variables. "Actions" (Grafana 11 HTTP calls) are **Skip**: buttons that call arbitrary URLs from a panel bypass WeManageIt's action model. Quick actions (dashboard design §9.4) cover it | O3 |
| Overrides (by name, regex, type, query, field returned by a query) with any property | **Match** |  | O3 |

## Annotations, Explore, correlations

| Grafana feature | Verdict | How / why | Phase |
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

## Data sources

| Grafana feature | Verdict | How / why | Phase |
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
| Mixed data source per panel, `-- Dashboard --` (reuse another panel's results) | **Match** |  | O3 |
| Expressions (server-side math, reduce, resample, threshold) | **Match** | Same as Grafana SSE; used by panels and alert rules (§6.6) | O9 |
| Microsoft SQL Server | **Match** | T-SQL with macros; each query in a rolled-back transaction with a lock timeout, timeout and row limit; dialled through the outbound guard. Named instances **Skip** (give the port) | O17 |
| Graphite | **Partial** | Render API targets, metric tree and tag metadata for variables, glob formatting of multi-value variables. Annotations and the visual target builder **Defer** | O17 |
| ClickHouse | **Match** | HTTP interface, SQL with the official plugin's macros, `readonly=2` with time and row limits (or a server-enforced read-only user) | O17 |
| Azure Monitor | **Partial** | Client secret sign-in; metrics of resources with dimension filters, Log Analytics (KQL) and Resource Graph; public, China and US Government clouds. Managed identity, workload identity and Application Insights traces **Skip** | O17 |
| Google Cloud Monitoring | **Partial** | Service account key sign-in; metric queries (filters, aligner, reducer, group by) and PromQL. MQL **Skip** (deprecated by Google), SLO queries **Defer** | O17 |
| SQLite and CSV files | **Match** | From an address or a File Sharing share read through the adder's grants and recorded in Activity; SQLite on a read-only copy with an authorizer (no ATTACH, PRAGMA or writes); CSV typed from values or a schema | O17 |
| Google Sheets | **Match** | API key or service account key, range as a table or time series, answers cached for five minutes by default | O17 |
| Other Grafana data sources (OpenTSDB, Splunk, Datadog…) | **Defer** | Added on demand behind the same interface; a way for others to add sources is in [observe-plugin-data-sources.md](design/observe-plugin-data-sources.md) | - |
| Data source plugins from the Grafana catalog | **Skip** | Same reason as panel plugins | - |

## Alerting

| Grafana feature | Verdict | How / why | Phase |
|---|---|---|---|
| Alert rules (multi-query, expressions, condition, pending period, keep firing for, labels, annotations, no data / error handling, runbook URL, panel link) | **Match** | §6.6 | O9 |
| Rule groups and evaluation interval, folders | **Match** | Folders are the dashboard folders | O9 |
| Data source–managed rules (Prometheus/Loki ruler) | **Partial** | Read-only listing of an external Prometheus/Loki's rules and alerts. Editing them **Skip** (their own config is the source of truth) | O9 |
| Recording rules | **Match** | Write back into the WeManageIt metric store | O9 |
| Contact points | **Match** (existing) | Alerters (the `alerts` module) are the contact points. Observability alerts reach them like every other alert | - |
| Notification policies (routing tree, grouping, timings) | **Partial** | `obs_notification_policies`: one Alertmanager-style tree (matchers, continue, inherited Alerters, mute and active time intervals) chooses the Alerters of a firing instance. Grouping and group timings stay with incident rules and escalation policies | O20 |
| Silences | **Match** | `obs_silences` in Observability, evaluated before an alert is raised (§3.4) | O9 |
| Mute timings / active timings | **Match** | Maintenance windows for rules and folders, plus recurring `obs_time_intervals` in Alertmanager format, used by notification policies as mute or active times | O9, O20 |
| Alert state history | **Match** | `obs_alert_state_history`, kept 30 days; the "state history" view per rule | O9 |
| Import of Prometheus rule files | **Match** | YAML `groups:` → rules (and recording rules) | O9 |
| Import of Grafana alert rules | **Match** | Unified alerting provisioning JSON/YAML. Observability's importer also maps contact points, notification policies and mute timings itself (§12.3) | O10 |

## Organization, sharing and lifecycle

| Grafana feature | Verdict | How / why | Phase |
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
| Provisioning as code | **Match** | Observe provisioning bundles (YAML or JSON, `apiVersion: observe.wemanageit/v1`) declare data sources, folders and their permissions, dashboards (its own or Grafana's JSON), alert rules, time intervals and the notification policy tree under a source name. Core applies them from `OBSERVE_PROVISIONING_DIR` every five minutes, and through `POST /api/observe/provisioning/plan` and `/apply` for Git pipelines. Provisioned items are read-only in the UI and API with "Provisioned from …"; applying again changes nothing; items a bundle drops are removed. | O13, O20 |
| Dashboard versions and diff, restore | **Match** | `dashboard_versions`, 50 kept per dashboard; JSON diff view | O3 |
| Grafana HTTP API compatibility | **Partial** | Only Prometheus/Loki-compatible **query** APIs (§9.3), so an existing Grafana can use WeManageIt as a data source during migration. The Grafana management API is **Skip** | O2/O4 |
| Teams, orgs, LDAP/OAuth | **n/a** | WeManageIt's own IAM groups and SSO | - |

## The wider Grafana stack

| Grafana feature | Verdict | How / why | Phase |
|---|---|---|---|
| SLOs (Grafana SLO app) | **Match** | `obs_slos`: ratio (good/total) or threshold SLIs over any metric query, target, rolling window (7/28/30/90 d) or calendar month. Generates recording rules and multi-window, multi-burn-rate alert rules (fast 1 h/5 m at 14.4×, slow 6 h/30 m at 6×, both tunable). Error budgets with exclusions, breaches and reports. Uptime monitors, Flows, Actions and backup policies are ready-made SLIs | O9 |
| Synthetic monitoring | **Match** (existing) | The Status workspace already runs HTTP, TCP, DNS, ping, keyword and certificate checks from Core and agent vantage points with consensus. New: its results as `wmi_uptime_*` series and probe-duration histograms, so they chart and alert like any metric. Scripted browser checks **Defer** | O2 |
| Mimir (metrics backend) | **Replaced** | Postgres store, then optional VictoriaMetrics single-node (§4). Horizontal clustering **Skip**: not the deployment target | O1/O12 |
| Loki | **Replaced** | Postgres log store, then optional VictoriaLogs | O4/O12 |
| Tempo | **Replaced** | Postgres span store, then optional VictoriaTraces | O7/O12 |
| Pyroscope (profiling) | **Match** | Alloy collects profiles and the Pyroscope Core add-on stores them; the Profiles page (flame graph, top table, diff between ranges), the Flame graph panel, the WeManageIt profiles and Pyroscope data sources, and span-to-profile links | C6 |
| k6 (load testing) | **Partial** | Not embedded: k6 is AGPL and a large binary. An Automation **template** runs `grafana/k6` as a container job and streams results to WeManageIt through k6's Prometheus remote-write output (§5.4). A "k6 results" dashboard template. Cloud k6 **Skip** | O13 |
| Grafana OnCall / IRM | **Hand-off** | Incidents and on-call design | Incidents |
| Grafana Alloy / Agent | **Managed** | The WeManageIt agent (§5.1) keeps collecting the basics. Alloy is a Core-managed collector for what the agent does not do: the Alloy Gateway Core add-on (OTLP gRPC and HTTP, syslog, gRPC at Core's address), then edge collectors on each server. Plan: [observe-collectors.md](design/observe-collectors.md) | C1 |
| Faro (frontend RUM) | **Defer** |  | - |
