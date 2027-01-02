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
| **Profiles** | `#observe/profiles` | Flame graphs of where services spend CPU and memory, a timeline to narrow the range, and **Diff** between two ranges, with the Pyroscope Core add-on ([Profiles](#profiles)) |
| **Alert Rules** | `#observe/rules` | Alerting and recording rules by folder and group, with their state, health and last evaluation ([Alerting](#alerting)) |
| **Silences** | `#observe/silences` | Silences that keep matching alerts from notifying |
| **Notification Policies** | `#observe/policies` | The tree that sends each firing alert to chosen Alerters by its labels, and the **Time Intervals** that mute a policy or say when it is active ([Notification policies](#notification-policies)) |
| **SLOs** | `#observe/slos` | Service level objectives, what they achieved, the error budget left, breaches and reports ([SLOs](#slos)) |
| **Errors** | `#observe/errors` | Errors your applications report, grouped into issues, with the code and the release ([Errors](ERROR-TRACKING.md)) |
| **Web Analytics** | `#observe/web-analytics` | Visits of your websites, without cookies or anything that says who came ([Web Analytics](WEB-ANALYTICS.md)) |
| **Network Quality** | `#observe/network-quality` | Latency, loss and jitter between Servers, measured by their agents, and the network paths between them ([Network Quality](NETWORK-QUALITY.md)) |
| **Data Sources** | `#observe/datasources` | The sources Explore, dashboards and rules read, with their health ([Data sources](#data-sources)) |
| **Ingestion** | `#observe/ingestion` | Administrators: tabs **Agents**, **Host Health**, **Collectors**, **OTLP and Remote Write**, **Tokens**, **Pull Sources** (scrape jobs and [subscriptions](#subscriptions)), **Profiles** and **Stats** ([Ingestion](#ingestion), [Collectors](#collectors), [Profiles](#profiles)) |
| **Telemetry Storage** | `#observe/storage` | Administrators: thresholds, the engine per signal, installed storage add-ons and retention ([What WeManageIt stores](#what-wemanageit-stores)) |
| **Correlations** | `#observe/correlations` | Administrators: links from a field in one source's results to a query on another ([Correlations](#correlations)) |
| **Grafana Migration** | `#observe/migration` | Administrators: read a Grafana instance and bring its dashboards, contact points, notification policies and mute timings over ([Coming from Grafana](#coming-from-grafana)) |
| **Snapshots** | `#observe/snapshots` | Dashboard snapshots you made (every snapshot, for administrators), and **Open a snapshot link** ([Snapshots](#snapshots)) |
| **Query Library** | `#observe/queries` | Queries you saved and queries shared with you, to open in Explore, edit, share and delete ([Query Library](#query-library)) |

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
| Logs | Core's service logs, agent container, journal and Windows Event Log logs (warnings and errors by default), log files you allow, OpenTelemetry logs | 7 days |
| Traces | Core's own executions (10 % of traces; its API and outbound requests only while OpenTelemetry export is on), OpenTelemetry traces | 3 days |
| Profiles | Only with the Pyroscope Core add-on: the Alloy Profiler on Servers, the Alloy Gateway (Core itself and Profile Targets), Pyroscope SDKs | 14 days (7 or 30 at install), in Pyroscope |

Each 5-minute and hourly rollup keeps the bucket's last value, minimum, maximum, sum and count, so `max_over_time`, `min_over_time`, `sum_over_time`, `count_over_time` and `avg_over_time` give the same answer over old, rolled-up ranges as over raw data (other functions read the last value).

Retention is set under **Observe → Telemetry Storage → Retention**: raw samples up to 400 days, each rollup at least as long as the one before, logs up to 400 days and traces up to 90. The same form sets the **Default Agent Log Collection** (warnings and errors, everything, or off). Data is kept in Postgres in partitions that are dropped whole, so retention never slows the database. Retention applies to the Postgres store; engines keep their own.

### Bigger installations

Telemetry Storage's **Thresholds** panel shows when an instance outgrows Postgres (for example more than 50 000 active series, 5 000 samples a second, 5 million log lines a day or 100 spans a second) and recommends an engine. Install one from **Integrations → Marketplace → Core Add-Ons** (VictoriaMetrics, VictoriaLogs, Jaeger v2, or VictoriaTraces as an experiment). It then appears under **Installed Add-Ons** with **Use as … Store**. You can also choose **Change** on a signal under **Engines** and point at an existing engine by address. With **Copy existing data to the new store**, WeManageIt writes to both while it copies the past, then reads from the engine. Changing a store asks you to confirm your sign-in. The engines are reached only by Core, on a private address; people never query them directly.

WeObserveIt, the Observe edition as an app of its own, keeps every signal in Postgres: it has no storage engines, Collectors or Profiles, which come with Core add-ons ([Installing WeObserveIt](WEOBSERVEIT.md#what-weobserveit-leaves-out)).

## Who sees what

Every query runs as the person asking. WeManageIt's own data carries the server it came from (`wmi_environment`) and the workspace (`wmi_tenant`), set from the sender's identity, never from the payload; the query engine adds the caller's servers to every selector after parsing, so no query text can widen it. In resource mode you see the servers you may read; logs also need the logs permission on the server, as container logs do. External data sources list the people and groups who may query them (everyone with access to Observe when the list is empty); administrators can always query.

Rights ([Permissions](PERMISSIONS.md)): **Observability administration** (`observability.admin`) manages data sources, ingestion, storage, correlations and migrations; **Alerting and SLOs** (`observability.write`) manages rules, silences, SLOs and organization-wide annotations; **Read SLOs** (`slo.read`) and **Manage SLOs** (`slo.manage`) cover SLOs alone. The Ingestion, Telemetry Storage and Correlations pages open for administrators only.

## Explore

Pick a data source, write a query (or build one: PromQL has a builder, LogQL a label browser, traces search by service, span, duration and status), and run it with Shift+Enter. Logs show a volume chart and the lines, with **Live Tail**; traces open as a waterfall. The **Patterns** tab beside the log lines groups the newest 5,000 lines of the query into patterns: lines that differ only in their variable parts (numbers, IDs, addresses, durations) share one, written with `<_>` for each variable part, such as `GET <_> took <_> status=<_>`. Each pattern shows how many lines it has, their share, their usual level and the newest line; **Show Only** and **Hide** add a pattern line filter (`|> "…"` or `!> "…"`) to the query. **Split** compares two queries on the same time range. **Query History** keeps your queries 14 days (starred entries until you remove them). **Add to Dashboard** saves the query as a panel. **Refresh every** runs the queries again on an interval while the time range ends now ([Live data](#live-data)).

**Exemplars** (in the PromQL options of a range query) draws the exemplars stored with the series, from OpenTelemetry or remote write, as diamonds on the time series panel; choosing one opens its trace (`trace_id` label). The same data is served at `/api/prom/api/v1/query_exemplars` for Grafana. With an external metrics store, exemplars are not shown.

**Related**: when a result names a Server, Stack or container through its labels, Explore offers it. A row of **Related** buttons under the run controls lists the objects the results name; a log line's details and a span's details have a **Related** button. Each opens a dialog with the object's page, its **Logs**, **Metrics** and **Traces** in Explore over the same time range, and its recent deploys. The charts in Explore mark the deploys of the objects the results name.

Results that name a service (the `service_name` or `service.name` label, or `job` on metrics sent over OpenTelemetry) offer it the same way, with its logs, metrics and traces. Every link keeps the time range and the labels you came from, and Back returns to the query you left and runs it again.

**Starter queries**: while a query is still empty, Explore offers a few for the chosen data source, such as CPU use by Server, lines that mention an error or slow traces. Choosing one fills it in and runs it. An empty Query Library offers the same ones.

WeManageIt's PromQL covers what dashboards use (selectors, range functions, aggregations including `limitk` and `limit_ratio`, binary operators with vector matching, subqueries, `histogram_quantile`, `double_exponential_smoothing` (also as `holt_winters`), `sort_by_label`, `mad_over_time`, `ts_of_max_over_time` and the other `ts_of_*` functions, date and label functions). Anything outside it (native histogram functions and `info()`) fails with an error that names the feature; with VictoriaMetrics as the metrics store, those queries pass through. [PromQL Conformance](PROMQL-CONFORMANCE.md) lists every conformance case and its outcome, by function. LogQL covers stream selectors, line filters (including pattern filters `|> "<_> status=500 <_>"` and `!>`, and `|= ip("10.0.0.0/8")` for addresses in a prefix or `from-to` range), `json` and `logfmt` (all fields, or only the ones you name: `| json path="request.path", level` or `| logfmt --strict who="user"`), `regexp`, `pattern`, label filters (also `client = ip("192.168.0.0/16")`), `line_format`, `label_format`, `drop`, `keep`, `unwrap` and metric queries. Templates in `line_format` and `label_format` read `.label`, `__line__` and `__timestamp__`, and offer `ToUpper`, `ToLower`, `TrimSpace`, `title`, `default`, `replace`, `trunc`, `substr`, `trimPrefix`, `trimSuffix`, `trimAll`, `alignLeft`, `alignRight`, `regexReplaceAll`, `regexReplaceAllLiteral`, `printf`, `date`, `unixEpoch`, `unixEpochMillis` and `unixEpochNanos`, as calls (`{{ printf "%s %s" .a .b }}`) or after a pipe (`{{ .msg | trunc 40 }}`). Traces accept a trace ID or a TraceQL query:

- A span filter `{ … }` holds conditions joined by `&&`, `||` and `!`, with parentheses. Conditions compare `name`, `status` (`ok`, `error`, `unset`), `duration`, `kind` (`server`, `client`, `producer`, `consumer`, `internal`), `statusMessage`, the trace's `traceDuration`, `rootName` and `rootServiceName`, and attributes: `span.<name>` for the span's, `resource.<name>` for its resource's, `.<name>` for either. Operators are `=`, `!=`, `>`, `>=`, `<`, `<=`, `=~` and `!~`; `= nil` finds spans without the attribute. `resource.wmi_environment` matches the sending Server.
- Span filters combine: `&&` (both found in the trace), `||` (either), `>>` (descendants), `>` (children), `<<` (ancestors), `<` (parents) and `~` (siblings). `{ resource.service.name = "web" } >> { status = error }` finds traces where an error happens below the web service.
- A pipeline follows with `|`: `count()`, `avg()`, `min()`, `max()` and `sum()` compared with a number or duration, `by(attribute)` to group, and further `{ … }` filters. `{ kind = client } | by(resource.service.name) | count() > 10`.

The store first narrows the search with the conditions it can index (service, span name, errors, duration and exact attribute values); when the query needs more, Core reads the spans of up to 500 candidate traces (200,000 spans at most) and evaluates the query over each. Negated structural operators, `select()` and TraceQL metrics are not supported; Tempo data sources run full TraceQL.

### Writing queries

The code editors for PromQL, LogQL and TraceQL check the query on the server half a second after you stop typing: a problem is underlined where it is, and the line under the editor says what it is and at which character. Dashboard variables such as `$job` or `${__interval}` are accepted. Hovering a function shows its signature and what it does, and completion lists the same help. **Format Query** rewrites a PromQL or LogQL query in its standard layout (a query with a problem is not changed).

Each language also has a visual **Builder** that writes the query as you go, and keeps its fields with the query so it reopens as it was (editing the code by hand leaves the builder):

- **SQL** (PostgreSQL, MySQL, Microsoft SQL Server, SQLite and ClickHouse): a table, columns with an optional aggregation and alias, filters, group by, a time column with a time bucket (`$__timeGroupAlias` and `$__timeFilter`, or the panel interval), order and a limit. Names are quoted the way the database expects, and SQL Server limits with `TOP`.
- **LogQL**: stream labels, any number of line filters (contains, regular expression or pattern, and their opposites), a parser (`json`, `logfmt`, `pattern` or `regexp`) with label filters after it, a line format, and a metric (lines or bytes, per second or in total) summed by labels.
- **TraceQL**: conditions on span fields and attributes joined by all (`&&`) or any (`||`).

## Query Library

**Save to Library** in Explore keeps the queries of a pane with a title, a description and tags. **Observe → Query Library** lists the queries you saved and those shared with you, with search, a tag filter and **Show** (all, saved by me, shared with me). **Open in Explore** runs one again; **Insert From Library** in Explore and in a panel's editor adds a saved query there (in a panel, onto free query letters; from another data source it replaces the panel's queries and keeps its expressions).

Only you see a saved query until you **Share** it with people or groups, each with **View** (run and copy it) or **Edit** (also change it). Only the owner and administrators delete a query or change who it is shared with; administrators see every saved query. Each person keeps up to 1,000. Saving over a query someone else changed in the meantime is refused, so reload and save again. Creating, changing, deleting and sharing are written to the audit log.

## Live data

Dashboards and Explore can update by themselves: choose **Refresh every** (5 s at the fastest) and pause with **Pause Live Updates**. How fresh the data is depends on two things: how often it is collected, and how soon Core can read what arrives.

- **Collection interval.** Agents collect each Server's metrics, and scrape jobs read their targets, every **15 seconds** by default. Set the default under **Observe → Telemetry Storage → Live Updates** (5 to 300 seconds), or per Server (**Ingestion → Agents**, Metrics Interval) and per scrape job (Interval); 0 follows the default. An agent sends what it collected as often as it collects, every 5 to 10 seconds. With a 5 s interval, a new sample reaches a panel within about 5 to 10 seconds.
- **Readable on arrival.** Core reads what it accepted before writing it to the database, so a sample is readable as soon as it arrives. A standby Core reads it after the next write, within 5 seconds.
- **Shared reads.** Panels that ask the same question at the same moment (the same source, query, step, time range and access) share one read, and a result is reused for at most a fifth of the shorter of the panel's step and its refresh interval (1 to 15 seconds). A 5 s refresh therefore never shows a result more than 1 second older than it asked for. People who may read different Servers never share a result.
- **Steady points.** A panel's points lie on multiples of its step, as Grafana's do, so a refresh adds points at the end and the ones already drawn stay where they are. The newest point is therefore up to one step old; use an instant query for a value that must be the latest.
- **Panel streams.** A dashboard refreshing over a range that ends now opens one stream for all its panels. Core runs the panels on the refresh interval and sends only the newest points of each time series query on WeManageIt metrics (reading the last 30 seconds again, so late data is corrected); other queries are sent whole. Each run applies your current access; a stream closes when you sign out or lose access, after 30 minutes (the page opens a new one), and when the tab is hidden. At most 4 streams are open per person. Administrators can turn streams off under **Live Updates**, and dashboards then ask again every interval.

Measured in WeManageIt's tests on a development machine: a sample was readable 3 to 10 ms after Core accepted it from an agent, a scrape job, OTLP or remote write, and refreshing a 60-panel dashboard (the same three queries repeated, as a viewer of one Server) took 41 ms at the median and 90 ms at the 95th percentile. Your figures depend on the database and how much data a panel reads.

### Load Test

A dashboard of 60 panels, showing the last hour and refreshing every 5 seconds, over 5,000 active series collected every 15 seconds. WeManageIt, Postgres and Valkey together had 2 processors and 4 GiB of memory (a limit set on a larger development machine). The viewers were played by `cmd/observebench`, which reads what a browser reads but does not draw, on other processors.

| Viewers | First load (median, slowest) | Refresh (median, 95th percentile) | Refreshes missed | Age of the newest sample (median, 95th percentile) | Sent to each viewer | Processors used | Memory |
|---|---|---|---|---|---|---|---|
| 1 | 889 ms, 889 ms | 161 ms, 173 ms | 0 of 10 | 164 ms, 876 ms | 75 KiB/s | 0.1 | 0.4 GiB |
| 5 | 1.1 s, 1.2 s | 136 ms, 180 ms | 0 of 50 | 166 ms, 1.1 s | 75 KiB/s | 0.2 | 0.5 GiB |
| 10 | 858 ms, 1.0 s | 40 ms, 184 ms | 0 of 70 | 184 ms, 848 ms | 93 KiB/s | 0.5 | 0.7 GiB |
| 20 | 864 ms, 1.2 s | 4 ms, 186 ms | 0 of 140 | 343 ms, 1.0 s | 93 KiB/s | 0.5 | 0.8 GiB |
| 40 | 1.4 s, 1.9 s | 4 ms, 190 ms | 0 of 280 | 464 ms, 1.6 s | 93 KiB/s | 0.6 | 0.8 GiB |
| 5, each with their own time range | 2.2 s, 2.3 s | 177 ms, 223 ms | 0 of 35 | 180 ms, 2.1 s | 92 KiB/s | 0.4 | 0.8 GiB |
| 10, each with their own time range | 4.9 s, 5.4 s | 175 ms, 1.5 s | 0 of 69 | 180 ms, 4.7 s | 92 KiB/s | 0.7 | 0.9 GiB |
| 20, each with their own time range | 11.3 s, 11.8 s | 230 ms, 3.7 s | 23 of 138 | 249 ms, 11.0 s | 91 KiB/s | 1.1 | 1.0 GiB |
| 40, each with their own time range | 18.6 s, 32.5 s | 3.3 s, 4.8 s | 139 of 291 | 3.4 s, 18.1 s | 88 KiB/s | 1.9 | 1.1 GiB |

- **People looking at the same dashboard share its reads**, so 40 viewers cost little more than 10, and none missed a refresh.
- **People who each look at another time range share nothing.** On a machine this size, up to 10 of them kept up. With 20, one refresh in six was missed, and with 40 nearly half were, with both processors busy: give such an installation more processors.
- The first two rows were measured for 60 seconds each in one run, the others for 45 seconds each in another, because the first two rows of that second run were disturbed by other work on the machine. The bytes sent include the first load, so they are higher in the shorter run.

To measure your own hardware, run `go run ./cmd/observebench` against a fresh installation that you can throw away: it creates users, tokens and samples.

Faster collection writes more samples. Every active series writes one sample per interval:

| Active series | Every 60 s | Every 15 s (default) | Every 10 s | Every 5 s |
|---|---|---|---|---|
| 5 000 | 83 a second | 333 a second | 500 a second | 1 000 a second |
| 50 000 | 833 a second | 3 333 a second | 5 000 a second | 10 000 a second |

Postgres is comfortable up to about 5 000 samples a second ([Bigger installations](#bigger-installations)). **Telemetry Storage → Live Data** shows this for your own series, how fresh each ingest path is (the typical and slowest time from a sample's timestamp to its arrival), and how many panel reads were shared.

## Inventory and Observe

Every Server, Stack and container page has an **Observe** tab. It needs no setup, because WeManageIt labels the data itself:

| Object | Metrics | Logs | Traces |
|---|---|---|---|
| Server | host CPU and memory: `node_*{wmi_environment="<id>"}` | `{wmi_environment="<id>"}` | `{ resource.wmi_environment = "<id>" }` |
| Stack | containers: `container_*{wmi_environment="<id>", container_label_com_docker_compose_project="<stack>"}` | `{wmi_environment="<id>", compose_project="<stack>"}` | adds `resource.service.namespace = "<stack>"` |
| Container | containers: `container_*{wmi_environment="<id>", name="<container>"}` | `{wmi_environment="<id>", container="<container>"}` | adds `resource.container.name = "<container>"` |

`wmi_environment` is the Server's ID, set from the sender (agent or ingest token). Agents label container logs with `container`, `compose_project` and `compose_service`, and container metrics cAdvisor-style (`name`, `container_label_com_docker_compose_project`). OpenTelemetry logs with the resource attribute `container.name` get the same `container` label. For traces, set `service.namespace` to the Stack's name (for example `OTEL_RESOURCE_ATTRIBUTES=service.namespace=shop`); the OpenTelemetry Docker resource detector sets `container.name`.

The tab shows the last hour (change it with the time picker); it refreshes every 30 seconds or on the Server's refresh interval. Each panel has **Open in Explore** with the same query. The Stack and container **Logs** tabs, which read the engine live, also have **Open in Explore** for the stored lines.

**All changes**: the events source's `changes` type reads [Recent Changes](CHANGE-TIMELINE.md) as the viewer, with the same `environment`, `stack` and `container` fields. On a **Telemetry** tab, **Mark All Changes** adds them to the charts.

**Deploys**: the events source (`wmi-annotations`) has a `deploys` type: Compose operations, container creation and replacement, applied image updates, template deploys and moves. Its `environment` (a Server's ID or name), `stack` and `container` fields narrow it to one object; a container's deploys include its Stack's. The Observe tabs mark the object's deploys on their charts and list them under **Recent Deploys**. Every dashboard with Observe panels gets a **Deploys** annotation, on by default and switchable like the others; it follows a single-valued `server` (or `environment`, `wmi_environment`), `stack` (or `compose_project`) or `container` variable. Deploys and the `jobs` type need the right to list executions; without it they are empty rather than an error.

`npm run test:inventory-observe` (in `web/`, with `WMI_BASE_URL` and `WMI_SETUP_TOKEN` for a fresh workspace) checks that each Observe tab opens Explore with its scoped query, that a Stack's deploy is listed and marked, and that a stored log line offers Related.

## Data sources

Built in: **WeManageIt metrics**, **logs**, **traces**, **inventory** (servers, alerts, monitors, the service map and more as tables) and **events** (annotations from alerts, jobs, deploys and incidents). With **Add a Data Source** you can add Prometheus, VictoriaMetrics, Loki, Graphite, InfluxDB (InfluxQL or SQL), PostgreSQL, MySQL, Microsoft SQL Server, ClickHouse, Elasticsearch or OpenSearch, CloudWatch, Azure Monitor, Google Cloud Monitoring, Zabbix 7, JSON over HTTP, CSV files, SQLite databases, Google Sheets, Jaeger, Zipkin and Tempo. **Test** checks a source and shows its health.

- Credentials are sealed and never shown again; changing them, allowing private network addresses or routing through an agent asks you to confirm your sign-in.
- Every connection goes through Core's outbound guard: cloud metadata addresses are never reachable, private addresses only when allowed for that source, and a redirect from a public address to a private one is refused.
- SQL sources run read-only transactions with a timeout and a row limit; use a read-only database user as well.
- A source can use a plugin connection's credential (Zabbix, AWS) when the plugin offers it, so the secret is entered once.
- **Microsoft SQL Server** runs each query in a transaction that is always rolled back, with a 30 second lock timeout; named instances are not supported, so give the instance's port. **ClickHouse** is reached over its HTTP interface and runs queries with `readonly=2`, a 30 second limit and the row limit; turn on **Server enforces read-only** when the user is already read-only on the server, which then gets no query settings. Both take the same macros as PostgreSQL and MySQL, and ClickHouse also takes its own (`$__timeFilter_ms`, `$__dateFilter`, `$__fromTime`, `$__toTime`, `$__interval_s` and others).
- **Graphite** reads metric paths, tag queries and render functions; a variable can list the nodes under a path (`servers.*`), tags (`tags()`) or a tag's values (`tag_values(region)`), and a multi-value variable becomes a `{a,b}` glob. Graphite has no annotations here.
- **Azure Monitor** signs in with an app registration's client secret (give it Monitoring Reader, and Log Analytics Reader for logs) and answers metrics of a resource, Log Analytics (KQL, with `$__timeFilter()`) and Resource Graph queries, in Azure's public, China or US Government cloud. **Google Cloud Monitoring** signs in with a service account key (Monitoring Viewer) and answers metric queries (metric type, filters, aligner, reducer and group by) and PromQL; MQL, which Google has deprecated, and SLO queries are not supported.
- **Zipkin** finds traces by ID or by service, span name, tags and duration. **Zabbix** also shows text and log items as a table (newest first, with an optional regular expression filter).
- **CSV files** and **SQLite databases** are read from an address or from a File Sharing share. A share is read through the grants of the person who added the data source: their grant must allow downloads, every read is recorded in the share's Activity, and a revoked grant stops the source. The file is kept for a minute by default (**Keep for**), and may be up to 64 MiB. SQLite runs SQL on a private, read-only copy: only reading statements are allowed (no `ATTACH`, `PRAGMA` or changes). CSV columns are typed from their values (numbers, true or false, times, text), or by a schema in the query.
- **Google Sheets** reads a range (the first sheet by default) as a table, with an API key for spreadsheets shared with anyone who has the link, or a service account key for spreadsheets shared with the service account. Answers are kept for five minutes by default to stay within Google's quota.
- CSV over HTTP from an API that also needs JSON handling still fits **JSON over HTTP**, which reads CSV bodies too; the CSV file source is the simpler choice for a plain file.
- **Connect through** a server sends the source's requests from that server's agent, for sources on that server's private network. The agent must run with `-plugin-relay`. Core still refuses cloud metadata addresses, URLs with credentials in them and request bodies over 2 MiB, and the agent applies its own rules to what it dials.

## Ingestion

| Sender | Endpoint | Authentication |
|---|---|---|
| OpenTelemetry Collector, SDKs | `POST /otlp/v1/metrics`, `/otlp/v1/logs`, `/otlp/v1/traces` (protobuf or JSON, gzip) | `Authorization: Bearer wmi_ingest_…` |
| Prometheus, Alloy, vmagent, Telegraf, k6 | `POST /ingest/v1/write` (remote write 1.0) | same |
| Scripts | `POST /ingest/v1/import/prometheus` (exposition text) | same |
| OpenTelemetry SDKs and collectors over gRPC | Core's own address (OTLP/gRPC), passed to the [Alloy Gateway](#collectors) | same |
| Pyroscope SDKs, Alloy `pyroscope.write` | `POST /push.v1.PusherService/Push` (protobuf or JSON), and the older `POST /ingest?name=app{label=value}` ([Profiles](#profiles)) | same, a token that may send `profiles` |

Create ingest tokens under **Observe → Ingestion → Tokens** (shown once). A token is bound to a server or workspace and to the signals it may send; its data is labelled with that server whatever the payload says. **OTLP and Remote Write** has a ready-to-copy Prometheus `remote_write` configuration and **Your Own Collector**, which writes a Grafana Alloy or OpenTelemetry Collector configuration for the signals you choose (and syslog, if you like) with Core's address filled in. OTLP over gRPC needs the Alloy Gateway Core add-on.

**Pull Sources** holds what Core or an agent goes and reads. **Scrape Jobs** collect Prometheus endpoints, either from Core (through the guard) or from an agent on the target's network; **Targets** shows each target's last scrape. A job's targets come from its static list, Prometheus HTTP service discovery, and, with **Discovery**, the running containers of a server:

- **Containers** finds containers labelled `prometheus.io/scrape=true` on the agent's server (agent jobs) or on the server the data is labelled with (Core jobs). `prometheus.io/port` picks the port (otherwise the lowest exposed TCP port), `prometheus.io/path` the path and `prometheus.io/scheme` the scheme. An agent scrapes the container's address on its Docker network; Core scrapes the port published on the server's address, or the container's address when the job allows private addresses. Each series gets a `container` label with the container's name.
- **Target relabelling** runs Prometheus `relabel_configs` on each target before it is scraped, by Core or by an agent. Rules see `__address__`, `__scheme__`, `__metrics_path__`, `__param_<name>` and the discovery labels: `__meta_docker_container_id`, `__meta_docker_container_name`, `__meta_docker_container_label_<label>` (unsafe characters as `_`), `__meta_docker_network_name`, `__meta_docker_network_ip`, `__meta_docker_port_private` and `__meta_docker_port_public`. Labels starting with `__` are dropped afterwards; `instance` defaults to the address. A target left without an address is skipped. **Metric relabelling** then runs on the scraped series.
- Agents scrape at most 100 targets per job. Agents older than this release scrape only plain `host:port` targets; a target whose scheme, path or parameters were changed by discovery or relabelling needs an updated agent.

**Host Health** lists the problems of every server, such as failing disks, degraded arrays and failed services, and sets what each agent reads. See [Host health](HOST-HEALTH.md).

**Agents** sets log collection per server: warnings and errors (the default), everything, or nothing; file sources must be under directories you allow, secrets in log lines are masked before they leave the server, and some paths (`/etc/shadow`, SSH keys, WeManageIt's state) are never readable. On Windows, add the source **Windows Event Log** with the channels to read, such as `System`, `Application`, `Security` or `Microsoft-Windows-TaskScheduler/Operational`; without any it reads System and Application, and so does a Windows server that uses the defaults, which also sends its [sign-ins and account changes](WINDOWS.md#sign-ins). Events carry the labels `source="eventlog"`, `channel` and `provider`, and the event ID and computer beside the line; warnings and errors include failed audits. Channels other than System, Application and Setup need an administrator, and the agent must run as SYSTEM to read Security. Lines that reach Core another way, such as OTLP, syslog or an ingestion token, can be masked as they arrive with **Mask Secrets as Logs Arrive** in [Secret Scanning](SECRET-SCANNING.md#masking-at-ingest), which is off by default. **Stats** shows active series by source and, since Core started, the requests, accepted, rejected and dropped counts for each push protocol.

### Push sources

Senders that do not speak OTLP or remote write push to these addresses with an ingest token. They work with any token straight away, using each protocol's defaults. **Observe → Ingestion → Push Sources** lists the addresses, and **New Source** binds one protocol to one token with its own mapping, relabelling and limits, a **Preview** of what a sample would store, and a copy-ready client snippet.

| Protocol | Address | Clients |
|---|---|---|
| Loki push | `POST /loki/api/v1/push` (JSON, gzip; or protobuf, snappy) | Promtail, Grafana Alloy `loki.write`, Fluent Bit, Vector, the Docker logging driver |
| InfluxDB line protocol | `POST /ingest/influx/api/v2/write`, `POST /ingest/influx/write` (InfluxDB 1), with `precision` | Telegraf, scripts |
| Elasticsearch bulk | `POST /ingest/elastic/_bulk`, `/ingest/elastic/{index}/_bulk` | Fluent Bit `es`, scripts |
| Datadog agent API | `/ingest/datadog` as the agent's `dd_url` and `logs_dd_url` | the Datadog agent, DogStatsD applications through it, scripts that post series or logs as to Datadog |
| HTTP endpoint | `POST /ingest/v1/http/{path}` (JSON, NDJSON, CSV or form) | webhooks, scripts |
| StatsD and DogStatsD | the Alloy Gateway, UDP and TCP 8125 | application libraries |
| Graphite plaintext | the Alloy Gateway, TCP 2003 | carbon relays, scripts |

How each protocol is stored:

- **Loki**: each stream's labels become log labels; structured metadata becomes attributes (`trace_id` and `span_id` link to traces). The level comes from a `level` label, or is found in the line (`level=error`, `"level":"warn"`, `ERROR`); otherwise it is `unknown`. Valid streams are kept; if some entries are bad, the answer is 400 with the first reasons, as Loki does.
- **InfluxDB**: each numeric field becomes a metric named `measurement_field`, tags become labels. Fields are gauges unless they match the source's **Counters** patterns. String fields, and boolean fields unless **Store Booleans as 1 and 0** is on, are left out and counted. When some lines are bad, the good ones are stored and the answer is 400 with the reason of each refused line (the first 10 in the message, up to 50 in `data`, with `line_number`, `error_message` and `original_line`), which Telegraf writes to its log. The organisation, bucket and database parameters are ignored; the token decides where data goes. `/ingest/influx/ping` and `/health` answer so clients start.
- **Elasticsearch bulk**: `index` and `create` actions are stored as log lines (`message`, `log.level`, `@timestamp`), the index as the `index` label, `host.name` and `service.name` as labels. Other actions are refused per item; the answer has the usual `items` list.
- **Datadog agent**: set the agent's `dd_url` (and `logs_config.logs_dd_url`) to Core's address with `/ingest/datadog` and its API key to an ingest token; **New Source** has the whole configuration. Metric names keep their words with dots as underscores (`system.cpu.idle` becomes `system_cpu_idle`), and tags become labels, as do the host and device. Counts, and rates that name their interval (how the agent sends DogStatsD counters), are added up into counters for `rate()`; other rates and gauges stay as sent. Distributions keep `_count`, `_sum` and the quantiles 0, 0.5, 0.75, 0.9, 0.95, 0.99 and 1 of each interval. Service checks are the gauge `datadog_service_check` (0 OK, 1 warning, 2 critical, 3 unknown) with a `check` label. Events and logs are log lines: `service_name`, `source`, `host`, `env`, `container` and `kube_namespace` are labels, the other tags attributes, and a level found in the line wins over the agent's. Datadog adds a host's own tags on its side, so `expected_tags_duration` makes the agent send them. Traces, live processes, host details and flares are not kept: send traces as OTLP, and turn those features off, or the agent goes on sending them to Datadog.
- **HTTP endpoint**: a source's mapping reads the body. Records come from a path such as `$.items[*]`, the time from a path (RFC 3339 or Unix seconds to nanoseconds), labels from paths, and either metrics (a name and a value path) or a log line (a path, or text with `{{path}}` placeholders). Templates cover JSON metrics, NDJSON logs, CSV metrics and build webhooks. The sender can send the token as a bearer token, as `X-Gitlab-Token`, or sign the body with the source's signing secret (`X-Hub-Signature-256` over the body exactly as sent, checked before anything else; sealed and never shown again). **Send or Upload** maps a pasted body or a CSV file and stores it once.
- **StatsD and Graphite** arrive at the [Alloy Gateway](#collectors), which turns them into metrics every flush interval and sends them to Core with the listener's own token. Counters, gauges, timers and histograms are kept (timers as the percentiles you choose), and a set becomes the number of different values seen in each flush interval (up to 500,000 values over 10,000 sets). Templates such as `servers.*.cpu.* cpu server=$1 core=$2` give dotted names labels; without a template, dots become `_`. Tags (`|#name:value`) become labels. The pickle protocol is not accepted.

**Checked with the real senders.** These run against Core's push addresses with Docker, each with an ordinary configuration, in `TestRealClients` (`WMI_TEST_CLIENTS=1 go test ./internal/modules/observability -run TestRealClients`): Promtail, Grafana Alloy, Fluent Bit (its `loki` and `es` outputs), Vector, the Docker Loki logging driver, and Telegraf (`influxdb_v2` and `http` outputs). The Datadog agent runs in `TestRealDatadogAgent`, and the Alloy Gateway with its listeners in `TestRealGateway`.

Every response says how many entries were accepted and rejected, with the line and reason for the first 50 rejections. The table shows the same counts per source since Core started, the last rejections and when the token last sent data.

**Security.** All push addresses need an ingest token: `Authorization: Bearer`, `Token` (InfluxDB 2), `DD-API-KEY` (Datadog), or basic authentication with the token as the password or user name. The token fixes the server, workspace and series limit; the labels `wmi_environment`, `wmi_tenant`, `wmi_source` and `wmi_agent` are set by Core whatever the payload says (`wmi_source` is the protocol, or `http:<path>`). `X-Scope-OrgID` is ignored. A source can lower the largest body (16 MiB at most) and set bytes per second; a token's own limits still apply. StatsD and Graphite have no authentication of their own, so a listener's data must belong to a server, a listener starts **Off** (Core refuses its data until it is turned on), and its ports should be reachable only from your network. Removing a source revokes its listener tokens.

### SNMP devices

Switches, routers, UPSs, printers and hosts that speak SNMP are read on a schedule and kept as metrics. Add one under **Ingestion › Pull Sources › SNMP Devices** (administrators). SNMP versions 1, 2c and 3 work; version 3 signs in with SHA-256, SHA-1 or MD5 and encrypts with AES-128 or DES.

| What to Read | Metrics | From |
|---|---|---|
| System | `snmp_uptime_seconds`, `snmp_device_info` (name, description, location) | SNMPv2-MIB |
| Interfaces | `snmp_interface_receive_bytes_total`, `snmp_interface_transmit_bytes_total`, `snmp_interface_errors_total` and `snmp_interface_discards_total` (`direction` in or out), `snmp_interface_up`, `snmp_interface_admin_up`, `snmp_interface_speed_bits_per_second`, `snmp_interface_info` (description, alias) | IF-MIB, with 64-bit counters except in version 1 |
| Processor and Memory | `snmp_processor_load_percent`, `snmp_memory_size_bytes`, `snmp_memory_used_bytes`, `snmp_storage_size_bytes`, `snmp_storage_used_bytes` | HOST-RESOURCES-MIB, else Cisco's own tables |
| UPS | `snmp_ups_on_battery`, `snmp_ups_charge_percent`, `snmp_ups_runtime_seconds`, `snmp_ups_load_percent`, `snmp_ups_input_volts`, `snmp_ups_battery_volts`, `snmp_ups_temperature_celsius`, `snmp_ups_alarms`, `snmp_ups_info` | UPS-MIB, else APC's PowerNet-MIB |
| Printer Supplies | `snmp_printer_supply_percent`, `snmp_printer_tray_percent`, `snmp_printer_pages_total` | Printer-MIB |
| Your Own OIDs | the name you give | one value, or a table's column, whose rows get the label `index` |

- **Read By.** Choose WeManageIt or the agent of a Server that can reach the device. The agent needs **Uptime Checks** (`-uptime`) in **Change Agent Options**, and a version that knows SNMP devices. One reader takes up to 200 devices.
- **Read Now** asks the device once and shows what it answers, and what it lacks. Nothing is stored.
- **Labels and access.** Every series has `device` (the name), `instance` (the address) and `job="snmp"`. What WeManageIt reads belongs to the Server you choose; what an agent reads belongs to its own Server.
- **Alerts.** `up{job="snmp"}` is 1 after a good reading and 0 after a failed one. For example, `up{job="snmp"} == 0` finds devices that do not answer, `snmp_ups_on_battery == 1` a power cut, and `snmp_interface_admin_up == 1 and snmp_interface_up == 0` a port that went down.
- **Safety.** Passwords and communities are sealed, never shown, and must be entered again when the device's address, user or reader changes. An agent gets only its own devices, in its signed settings. WeManageIt reaches a private address only with **Allow private network addresses**. Versions 1 and 2c send the community unencrypted; use version 3 where the device has it, with a user who may only read.

### Subscriptions

A subscription listens to a message broker for as long as it is on, and keeps its messages as metrics or log lines. Add one under **Ingestion › Pull Sources › Subscriptions** (administrators).

| Broker | Where it comes from | What to listen to |
|---|---|---|
| MQTT 3.1.1 | a saved MQTT Connection, or an address | topics such as `factory/{line}/{machine}/state`; `#` at the end takes everything below |
| Kafka (and compatible ones such as Redpanda) | a saved Kafka Connection, or addresses with PLAIN or SCRAM sign-in | topic names; the topic becomes the label `topic` |
| NATS | addresses, with a user or a token | subjects such as `sensors.{site}.temperature`; `>` at the end takes everything below |

- **Labels from the topic.** `{name}` stands for one part that changes and becomes a label of that name. Labels can come from a message's fields too, and those win.
- **What is kept.** For metrics, name the field that holds each number; leave the field empty when the message is only a number. For logs, keep the whole message or one field. Messages may be JSON or plain text. **Listen** hears real messages for 10 seconds (or 20 messages) and shows what each becomes; nothing is stored, and the broker keeps no trace.
- **Nothing is lost or kept twice on purpose.** A message is acknowledged after it is stored. MQTT brokers (QoS 1) and Kafka send again what was not, so a message can arrive a second time after a failure but does not go missing while Core restarts. NATS keeps nothing: what is published while Core is away is missed, and the list counts what came too fast.
- **Labels and access.** Data carries `wmi_source` (such as `mqtt:Line Temperatures`) and the Server you choose, which decides who may read it.
- **Connection lost.** Core connects again after 1 second, then waits twice as long each time up to a minute; the list shows why.
- **Safety.** A Connection is read as the person who saved the subscription last, who must be allowed to use it, and reaches private networks only when an administrator saved the Connection. An address entered here needs **Allow private network addresses** for that. Passwords and tokens are sealed, never shown, and must be entered again when the broker's address changes. New ones ask you to confirm your sign-in.

With more than one Core, the active one listens.

### Write from automation

`POST /api/observe/write` writes metrics and log lines from a script, an Action (**Write telemetry**) or the **Write to Observe** Flow node. It takes `environmentId` and up to 1,000 `metrics` (`name`, `value`, `labels`, `time`, `type` gauge or counter) and 1,000 `logs` (`body`, `level`, `labels`, `time`). It needs the right to change that server (or administrator rights without one), and the data is labelled `wmi_source="automation"` with that server.

## Collectors

The agent already collects each Server's metrics, container metrics and logs. A collector adds what the agent does not: OTLP over gRPC, network syslog, and batching and memory limits in front of Core. WeManageIt uses [Grafana Alloy](https://grafana.com/oss/alloy-opentelemetry-collector/) for the collectors it runs.

**The Alloy Gateway** is a [Core add-on](ADDONS.md). Install it from **Integrations → Marketplace → Core Add-Ons** on the server Core runs on, or on any server Core can reach.

- **WeManageIt writes its configuration** when you install it: OTLP receivers on gRPC (4317) and HTTP (4318), a memory limiter and batching, forwarding to Core's OTLP/HTTP, and optionally syslog (RFC 5424 or RFC 3164, TCP and UDP on the **Syslog port**, 1514 by default). You can read it under **Collectors → View Configuration**. It holds no secrets.
- **Each sender keeps its own token.** The gateway forwards every sender's `Authorization` header to Core, which checks the token again and labels the data with that token's server and workspace. A sender without a valid token is refused by Core.
- **Its own token** is issued at install and is used only for the gateway's own data: syslog lines and its own metrics, labelled `collector="<name>"`. It shows on the Tokens tab as managed by WeManageIt, and it is revoked when you uninstall the gateway.
- **OTLP over gRPC at Core's address.** Core accepts OTLP/gRPC calls on its own address (HTTPS, or HTTP/2 without TLS when `TLS=off`). It checks the token, then passes the call to a running gateway on the gateway's private address. With the default listen address, 127.0.0.1, that works when the gateway runs on Core's server; choose the server's private address otherwise. Without a running gateway, gRPC calls are refused as unavailable.
- **StatsD and Graphite listeners.** Define a listener under **Push Sources** (templates, flush interval, timer percentiles), then name it in the gateway's **StatsD Listener** or **Graphite Listener** setting when you install it. StatsD listens on UDP and TCP (8125 by default), with a small companion container that counts sets; Graphite runs in a small companion container on TCP (2003 by default). Each listener gets its own token, copied from the source token's server, workspace, rate and expiry; it sends only to remote write, stops when the source's token is revoked or expires, and is revoked when you uninstall the gateway. Changing a listener's templates takes effect at the next install.
- **Limits.** The gateway's container is limited to 512 MB and 1 CPU by default (settings at install); the memory limiter refuses data at 75 % of that, and senders retry. It runs with a read-only file system, no Linux capabilities, and no Docker socket.

**Collectors** (Observe → Ingestion) lists each gateway with its state, server, version, whether it runs the configuration WeManageIt wrote, memory against its limit, when its token was last used, and per signal what it received, refused and failed to send over the last five minutes. These figures come from the gateway's own metrics.

To change a gateway's settings, use **Change Settings** on its installation under **Add-ons → Alloy Gateway**: WeManageIt writes its configuration again, redeploys the same stack in place and replaces its tokens ([Add-ons](ADDONS.md#changing-settings-in-place)). A gateway installed before profiling was added does not collect Core's profiles or Profile Targets: **Observe → Ingestion → Profiles** says so, and **Change Settings** with nothing changed fixes that. Span metrics and tail sampling follow the plan in [design/observability-workspace.md](design/observability-workspace.md).

## Profiles

Continuous profiling shows where services spend CPU and memory, down to the function. It needs the **Pyroscope** [Core add-on](ADDONS.md), which keeps the profiles; Core never links Pyroscope's code and people never reach Pyroscope directly. Without it, **Observe → Profiles** offers to install it, and collectors that send profiles are told all is well while Core drops them.

**Where profiles come from:**

- **The Alloy Profiler** is a Core add-on installed per Server (or **Profile This Server** on a Server's Observe tab, for administrators). It profiles the CPU of every process on the Server with eBPF: containers are named after their Compose service (labels `service_name`, `container`, `compose_project`), processes outside containers `host/<executable>`. It also scrapes the Go `pprof` endpoints of containers labelled `wemanageit.profiles.scrape=true`, with `wemanageit.profiles.port` and optionally `wemanageit.profiles.path`. It needs `privileged`, the host's PID namespace and network, so installing it asks you to confirm your sign-in. Its token may send only profiles and is bound to its Server. It reads its list of containers from Core every 30 seconds, so new containers need nothing from you.
- **The Alloy Gateway** scrapes Core's own Go profiles (CPU, memory, goroutines) from a path only its own token may read, and the **Profile Targets** under **Observe → Ingestion → Profiles**: Go `pprof` endpoints by address, each with a service name and optionally the Server it runs on. Profiles of Core and of Profile Targets without a Server are seen by administrators only.
- **Pyroscope SDKs** push to Core's address with an ingest token that may send `profiles` (see [Ingestion](#ingestion)).

Core labels every profile with the token's Server and workspace (`wmi_environment`, `wmi_tenant`) whatever the sender says, and everyone sees only the profiles of Servers they can reach.

**The Profiles page** picks a service, a profile type (CPU first) and label filters, shows the total over time (drag to narrow the range) and the flame graph with a **Top Table**. **Diff** compares a baseline range with a comparison range: functions that grew are red, those that shrank green. For a Stack the ranges default to before and after its last deploy. Flame graphs merge at most 7 days.

**Links.** Servers and Stacks show their top functions by CPU on their Observe tab, with **Open in Profiles**; Stacks add **Compare with Last Deploy**. Trace spans have **Profiles for This Span** (from SDKs that tag spans), and the Related strip links an object's profiles. Profiles are also a data source, **WeManageIt profiles**, for Explore and the **Flame graph** dashboard panel; an existing Pyroscope can be added as a **Pyroscope** data source. Grafana dashboards' flame graph panels import as Flame graph panels.

**Limits.** Profile Targets are scraped without credentials. Core's profiles come from whichever replica answers, so with several replicas they are a mix. SDKs push to Core directly, not through the gateway.

## Alerting

Alert rules query any source that supports it, combine results with expressions (math, reduce, resample, threshold and Grafana's classic conditions), and fire after a pending period. **Preview** in the rule editor shows the instances the rule would produce now. A firing rule raises an ordinary WeManageIt alert (type `observability_rule`, **Observe alert rule** in Alerters), so Alerters deliver it and incident rules can route it by label (`label.<name>` in the alert's details). **Silences** keep matching instances from notifying; rules can also be muted during [maintenance windows](STATUS.md#maintenance) from **Status → Maintenance**. Recording rules write their results back as metrics. Prometheus rule files and Grafana alerting provisioning files import under **Alert Rules → Import**.

### Notification policies

Without a policy tree, a firing alert goes to every Alerter that matches it. **Notification Policies** routes alerts the way Grafana and Alertmanager do instead:

- Every alert enters the **Default Policy**. It goes down to the first child policy whose matchers it meets (`team="db"`, `severity=~"critical|page"`, `env!="prod"`), then to that child's children, and the deepest policy that takes it delivers it.
- A policy with **Continue to the next matching policy** lets the next matching sibling take the alert too, so one alert can reach several Alerters.
- A policy without Alerters uses its parent's. A Default Policy without Alerters leaves alerts that reach it to every matching Alerter.
- **Muted During** holds a policy back during the chosen time intervals; **Active Only During** holds it back outside them. When every policy that takes an alert is held back, the alert waits, shown as silenced, and is raised when the time interval ends if it is still firing.
- **Test Routing** shows where an alert with the labels you type would go now.

**Time Intervals** name times in Alertmanager's format: times of day (`09:00-17:00`), weekdays (`monday:friday`), days of the month (`1:7`, `-1` for the last day), months, years and a time zone; every field given must match. A time interval used by a policy cannot be deleted or renamed until the policies stop using it. Policies and time intervals that came from provisioning files are read-only here.

Operators and administrators, and people with the **Alerting and SLOs** right, change policies and time intervals; everyone who reads alert rules sees them. API: `GET` and `PUT /api/observe/policies` (the whole tree, with its `version`), `POST /api/observe/policies/test`, `GET` and `POST /api/observe/time-intervals`, and `PUT` and `DELETE /api/observe/time-intervals/{id}`.

### Provisioning as code

A provisioning bundle declares data sources, dashboard folders, dashboards, alert rules, time intervals and the notification policy tree in one YAML or JSON file. Every part is optional:

```yaml
apiVersion: observe.wemanageit/v1
datasources:
  - uid: prod-prometheus        # how dashboards and rules name it
    name: Production Prometheus
    kind: prometheus
    url: https://prometheus.example.com
    settings: {basicAuth: true, basicAuthUser: observe}
    secrets:
      basicAuthPassword: {env: OBSERVE_SECRET_PROMETHEUS}
folders:
  - uid: team-api
    title: API Team
    permissions:                # leave out to set them on the page
      - {group: Developers, level: view}
dashboards:
  - uid: api-health
    folder: team-api
    file: dashboards/api-health.json
  - uid: api-latency            # a dashboard exported from Grafana
    folder: team-api
    format: grafana
    inputs: {DS_PROMETHEUS: prod-prometheus}
    file: dashboards/api-latency.json
timeIntervals:
  - name: Weekends
    time_intervals:
      - weekdays: ["saturday", "sunday"]
policies:                       # the Default Policy and its children
  receivers: ["<Alerter ID>"]
  routes:
    - matchers: [{label: team, op: "=", value: db}]
      receivers: ["<Alerter ID>"]
      mute_time_intervals: [Weekends]
rules:                          # Prometheus rule files or Grafana alerting files
  - format: prometheus          # or grafana
    folder: team-api            # the uid of the dashboard folder the groups go in
    content: |
      groups:
        - name: api
          rules:
            - alert: HighLoad
              expr: load > 5
              for: 5m
```

Every bundle has a **source**. What a bundle makes shows **Provisioned from** its source and is read-only on pages and in the API. Applying the same bundle again changes nothing, and items the bundle no longer lists are removed. A bundle cannot take over an item of the same name that was made by hand or by another source; any such conflict stops the apply before anything changes.

- **Data sources** hold `uid`, `name`, `kind`, `url`, `settings`, `secrets`, `allowPrivate`, `viaAgent` (a server), `isDefault`, and `groups` and `users` that may use it, by name or ID. A secret is a `value`, or an `env`: the name of an environment variable of Core that begins with `OBSERVE_SECRET_`. With `_FILE` after its name, the variable holds the path of a file with the secret. A changed secret is stored the next time the bundle is applied.
- **Folders** hold `uid`, `title`, `parent` (the uid of the folder they are in) and `permissions` for a `group` or `user` with a level of `view`, `edit` or `admin`. A folder with no permissions is seen by administrators only.
- **Dashboards** hold a `folder` and a `dashboard`: the JSON that `GET /api/dashboards/{id}` returns, or with `format: grafana` a Grafana dashboard, whose data sources `inputs` maps. The uid in the bundle wins over the one in the JSON. Each change is a new version in the dashboard's history. To try something out, make a copy with **Duplicate** in Manage Dashboards.

- **Files:** set `OBSERVE_PROVISIONING_DIR` to a folder on the Core host. Core applies each `.yaml`, `.yml` and `.json` file there at start and every five minutes, with the source `file:<file name>`. Dashboards and rules can be kept in subfolders and named with `file`; a path cannot lead out of the folder. Problems are written to Core's log.
- **Git:** keep the bundle in a repository and let its pipeline, or a GitOps automation, call `POST /api/observe/provisioning/apply` with an administrator's API key and a source such as `git:infra/observe`. `POST /api/observe/provisioning/plan` takes the same body and lists the changes without making them, for a merge request check.
- **Declarative YAML:** the same bundle is the declarative form; `wmi` calls the same two endpoints.

Through the API, `dashboard` and `content` go in the bundle itself, as there are no files beside it. An API key cannot set a data source's credentials, private network access or agent: declare such a data source in a file on the server, and name its uid in the bundle from Git.

## SLOs

A Service Level Objective (SLO) says how good a service must be, such as 99.9% of checks passing over 28 days. What may still fail is its **error budget**: 0.1% of 28 days is about 40 minutes.

**What counts as good.** An SLO measures good events out of all valid ones:

| Measure | A Good Event |
|---|---|
| Uptime of a Monitor | A check that passes, from Core or the agents together. Checks during the monitor's own maintenance do not count |
| Response Time of a Monitor | A check that passes within the time you set. A failed check is never fast |
| Runs of a Flow or an Action | A run that succeeds. Cancelled runs do not count |
| Runs of a Backup Policy | A run that succeeds completely. A partial one is not good |
| Metrics: Good and Total Events | Two counters, or PromQL that may use `$__window`. Metrics from plugins and your own services work like any other |
| Metrics: Threshold on a Measurement | A minute in which the measurement is on the right side of the threshold |

You can choose only what you may read yourself.

**Target and window.** The window is the last 7, 28, 30 or 90 days, or a calendar month in a time zone you choose. In a month, the budget is that of the whole month from its first day. An SLO can also have a service from [Inventory](INVENTORY.md), an owner, a tier from 1 to 4 and a runbook, whose address its alerts carry.

**Counting.** Core counts events every minute, in steps of five minutes, and goes back over the window, at least a month, when an SLO is new or what it measures changes, as far as there is data. Results are kept for 400 days. An SLO made before error budgets were counted says so: save it again to start.

**The budget.** The SLOs page lists those nearest to running out first; **Group by Service** shows them by service. Opening one shows the budget left as a share, in minutes and in failures, its line over the window, burn rates over windows from 5 minutes to 3 days, and when it is spent at the rate of the last day. A burn rate of 1× spends the budget exactly over the window. The state is Healthy, Running Low (less than a quarter left), Exhausted or Unknown (nothing measured, which is never shown as perfect). Each time a budget is spent is listed under **Breaches** until it recovers.

**Left out.** Choose planned maintenance windows that are never held against the SLO. A window started by hand is left out from the moment it is seen to be on. **Exclude Time** leaves out a time or an incident, with a reason; an open incident is left out until it is resolved. A step of five minutes that overlaps an excluded time is left out whole. Results always say how much was left out, and reports say why.

**Alerts.** Two alert rules are made for each SLO: a fast burn (1 hour and 5 minutes, 14.4 times too fast, critical) and a slow burn (6 hours and 30 minutes, 6 times too fast, a warning). Each needs both windows, so it starts quickly and stops soon after the problem does. **Tune This Alert** changes the windows, rate, wait and severity. They are ordinary [alerts](ALERTS.md), held back during the SLO's maintenance windows. With a service chosen, the [incident](INCIDENTS.md) they open is about that service and follows its escalation policy.

**Reports.** **Report** downloads a month as PDF or CSV: what each SLO achieved, whether it met its target, the minutes missed, and what was left out and why. The API also takes dates and returns JSON.

**Status pages.** An SLO marked **Allow on Public Status Pages** can be shown on a [status page](STATUS-PAGES.md#service-levels) and has a badge. Anyone can then read its name, target and result, and nothing else.

**Who sees them.** Everyone who may open Observe sees SLOs, except those about a monitor, Flow, Action or backup policy they may not read. When an SLO measures metrics from servers you may not read, its result is hidden and you see the numbers for what you may read. Operators and administrators, and people with **Manage SLOs** or **Alerting and SLOs**, change them. Every change, exclusion and report is in the audit trail. SLOs are the platform's: inside a [tenant](TENANCY.md) they are closed.

**Elsewhere.** The [Get SLO Status](flow-nodes/get-slo-status.md) node holds a Flow while a budget is nearly spent, the **Error budgets** widget puts them on a [dashboard](DASHBOARDS.md), and `wmi slo` and the MCP tools `wmi_slo_list`, `wmi_slo_get`, `wmi_slo_breaches` and `wmi_slo_report` read them. API: `/api/observe/slos`, `/api/observe/slos/{id}/exclusions`, `/api/observe/slo-breaches` and `/api/observe/slo-reports`.

## Correlations

A correlation turns a field in one data source's results into a link to a query on another, for example from a log line's `traceId` to the trace in WeManageIt traces. **New Correlation** takes the source, the field, the target source and the target query as JSON, where `${field}` stands for the value. **Transformations** (a regular expression or logfmt) extract more variables from the field, and **Test** fills the query from a sample value with **Try it in Explore**.

## Snapshots

A snapshot freezes a dashboard with the data its panels showed, for every signed-in person who has the link, for up to 30 days. Take one from a dashboard's **Share → Snapshot**. Keys are stored only as a digest, so a snapshot opens from its link (paste it under **Open a snapshot link**). Each panel of an open snapshot has **Download CSV**. Deleting a snapshot stops its link working.

[Scheduled reports](DASHBOARDS.md) send a link to a fresh snapshot through chosen Alerters. Email Alerters attach each chosen panel's CSV to the message (up to 5 MiB a file and 15 MiB a report); other Alerters send a link to each CSV instead.

## Coming from Grafana

- **Import a dashboard:** **Manage Dashboards → Import**, paste the JSON or give a grafana.com dashboard ID (when an administrator has turned on **Allow importing dashboards from grafana.com** under **Settings → Observability → Dashboard Sharing**), map its data sources, read the per-panel report, and import. Agents use node_exporter metric names, so Node Exporter dashboards work with WeManageIt's own metrics. See [Dashboards](DASHBOARDS.md#grafana-dashboards).
- **Migrate an instance:** administrators open **Grafana Migration** (`#observe/migration`), give the Grafana address and a service account token, and choose **Read Grafana**. Core seals the token and reads folders, dashboards, data sources, library panels, alert rules, contact points, notification policies and mute timings; nothing changes yet. It reads at most 32 MiB per request and 256 MiB in all, and the plan says where it stopped. **Open** a migration to see what Grafana holds and what could not be read, map each Grafana data source to one of yours (enter secrets on Data Sources; Grafana never returns them), choose what to bring over (panel colours, contact points as Alerters, notification policies and mute timings) and **Apply Migration**. Mute timings become [time intervals](#notification-policies) and the policy tree becomes this instance's tree, with contact points matched to Alerters by name; the tree is applied only when there is none yet, and grouping and group timings are left to incident rules. Dashboards keep their Grafana folder: each goes into the top-level folder of the same name, which is made when there is none (Grafana's General folder means no folder). The result lists what was not migrated. Applying twice imports the dashboards twice. Alert rules import under **Alert Rules → Import** with the Grafana format. API: `GET /api/observe/migrations`, `POST /api/observe/migrations/grafana`, `GET /api/observe/migrations/{id}` and `POST /api/observe/migrations/{id}/apply`, with sign-in confirmation.
- **Keep Grafana while you move:** WeManageIt answers Prometheus (`/api/prom/api/v1/…`) and Loki (`/api/loki/loki/api/v1/…`) query APIs with an API key, scoped to its owner, so an existing Grafana can read from it.

## Grafana parity

[Grafana Feature Parity](GRAFANA-PARITY.md) lists Grafana's features area by area with how WeManageIt covers each: Match, Partial, Defer or Skip, with the reason. It is generated from `internal/parity/features.yaml` (`go run ./cmd/parity -write docs/GRAFANA-PARITY.md`), and a unit test fails when the two differ.

The same report lists **query checks**: PromQL queries (rates with a counter reset, aggregations, ratios, functions over time, a histogram quantile and more) that must give the same answer from WeManageIt as from Prometheus. `go run ./cmd/parity compare` writes the same generated series to a Prometheus started with `--web.enable-remote-write-receiver` and to Core, runs each query over the same range on both and compares them series by series and point by point. It reaches Core with its first-run setup token (`-setup-token-file`, on a fresh instance) or an API token and a metrics ingest token (`-api-token-file` and `-ingest-token-file`), and writes `results.json` and `results.md`. It is run by hand; no pipeline runs it.

[Grafana Comparison](GRAFANA-COMPARISON.md) puts the two side by side: one dashboard, made in Grafana and imported here, over the same samples. A program compares what every panel's queries answer, the lines as drawn, the values as printed and a 5 second refresh. The `grafana-comparison` pipeline job runs it (`scripts/grafana-comparison.sh` says how to run it yourself) and fails when they differ; each release publishes the page of its own run.

## Desktop app

The desktop app's Observe pages are the web's, native: the Logs Browser, Metrics Browser and Traces (with the same time range button), Profiles, Alert Rules, Silences, SLOs, Data Sources, Ingestion, Telemetry Storage, Correlations and Snapshots, with their create and edit dialogs, Pause and Resume, Expire, tokens shown once and every other change that can be undone. Explore and the rich viewers it holds (query editors, a trace's waterfall, the flame graph, the drawn service graph and a snapshot's charts) open in the app's web view; the other pages' **Open in Explore** buttons land there with their query and range. Deleting a rule, an SLO, a data source, a correlation, a snapshot, a scrape job or a profile target, revoking a token and removing a stored secret are for good, so they open the page in the browser.
