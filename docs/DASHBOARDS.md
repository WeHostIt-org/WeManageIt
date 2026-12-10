# Dashboards

The **Dashboard** area, first in the workspace switcher, holds your dashboards. Each one is a grid of boxes (widgets) that you choose, size and place yourself: WeManageIt's own widgets, and observability panels that chart metrics, logs and traces from [Observe](OBSERVABILITY.md)'s data sources. The design is in [design/dashboard-workspace.md](design/dashboard-workspace.md); the observability panels are described in [design/observability-workspace.md](design/observability-workspace.md).

## Your dashboards

- The first time you open Dashboard, pick a template. **Operator home** shows what Overview shows, as widgets you can change. **Flow Insights** charts Flow runs, failures, run time and time saved from the `wmi_flow_*` metrics ([Flow Insights](FLOW-INSIGHTS.md#the-flow-insights-dashboard)). **Blank** starts empty. **New Dashboard** offers the same templates later.
- The strip above a dashboard lists your dashboards. Each one has its own link, `#dashboard/<name>`.
- **Manage Dashboards** (**Manage** above a dashboard) has two tabs:
  - **Dashboards** lists dashboards and **folders**. **New Dashboard**, **New Folder** and **Import** (a [Grafana dashboard](#grafana-dashboards)) are at the top. Each dashboard's menu has Open, Make default, Rename, Move to folder…, Duplicate, Move up and Move down, and Delete. A folder's menu has Rename or Move Folder, Permissions, New Folder Inside and Delete Folder.
  - **Library Panels** lists panels kept once and used on many dashboards. Editing a library panel changes it everywhere.
- **After You Sign In** chooses whether WeManageIt opens on Overview or on your default dashboard. Overview stays the start page until you change it.
- A dashboard outside a folder is private: only you (and administrators) see it. A dashboard in a folder is also seen, edited or administered by the people and groups the folder's **Permissions** name (View, Edit or Admin). Library panels in a folder follow its permissions too.
- Each person can keep up to 100 dashboards, with up to 150 widgets each (300 on a 24-column dashboard).

## Editing

Choose **Edit**. While editing:

- **Add** opens the widget and panel list, which you can search. A new widget goes in the first free space, and its settings open straight away.
- **Move or resize** a widget with the mouse, pen or touch. To move it, drag its grip. To resize it, drag the corner at the bottom right. Widgets snap to the grid, and the others move out of the way.
- **With the keyboard**, focus a widget's grip and press Space. The arrow keys then move it, Shift+arrow keys resize it, Space puts it down, and Escape puts it back. Each step is announced.
- **Each widget's menu** has Settings (Edit for observability panels), **Move or Resize…**, Lock Position, Duplicate and Remove, and, when the dashboard has rows, putting the widget in a row or taking it out. **Move or Resize…** offers sizes S, M, L and XL and one step in each direction, so you never need to drag.
- Undo and Redo work until you choose **Done**, which saves, or **Cancel**, which drops the changes.

The grid has 12 columns on wide screens, 8 on tablets, 4 on small tablets and 1 on phones. A dashboard can use **24 columns** on wide screens instead (Grafana's grid, so imported dashboards keep their layout; **Grid width on wide screens** in the dashboard's settings). Rows are 2.5 rem tall, so they grow with your text size. A layout you arrange at one width is kept for that width only ("Own layout for tablets"). **Use Automatic Layout Here** goes back to the layout worked out from the wide one.

If the dashboard was saved in another window while you were editing, saving fails and offers **Reload**.

### Dashboard settings

**Settings** opens the dashboard's settings, with tabs **General** (name, description, tags, folder, grid width, time options and **Keep original colours**), **Variables**, **Annotations**, **Links**, **Versions** (the last 50 saved versions: compare two, or restore one), **Permissions** (of the dashboard's folder) and **JSON Model**.

## Widgets

A standalone app offers only the widgets whose data it runs: WeObserveIt has no Monitor list, Verdict, My approvals or Servers widget. A dashboard brought from the full WeManageIt keeps them, marked as not included ([Editions](EDITIONS.md)).

| Widget | Shows |
|---|---|
| Estate summary | Environments, servers, open alerts, image updates and needs attention. Administrators also get executions, schedules, expiring certificates and backups. |
| Needs attention | The attention queue, critical items first, each with a link to review it. |
| Verdict | One sentence: "All systems normal", or what is wrong. |
| Continue working | Pages and resources you opened recently in this browser. |
| My approvals | Approvals waiting for an answer, and whether you may answer them. |
| Servers | Servers with their state, CPU, memory, disk and last check-in, optionally by tag or only those with a problem. |
| Open alerts | Open alerts by level. |
| Monitor list | Uptime monitors with their state, recent checks, 24-hour uptime and response time. |
| Clock | The time and date, optionally in up to six other time zones. |
| Text | Markdown you write in the widget's settings. |
| Notes | Markdown notes you edit in place with **Edit Notes**, without entering edit mode. |
| Bookmarks | Links in folders. |
| Section heading | A heading, and an optional note, that divides a dashboard. |
| Group | Up to eight widgets in one box, behind tabs or one above another. |

### Observability panels

Observability panels query [Observe](OBSERVABILITY.md)'s data sources, with Grafana's panel model: queries, transformations, field options, thresholds, value mappings and overrides. The panels are time series, stat, gauge, bar gauge, bar chart, table, heatmap, histogram, logs, traces, flame graph (a [profile](OBSERVABILITY.md#profiles) with its top table), node graph, geomap (an offline world map), state timeline, status history, text panel, alert list, pie chart, dashboard list, annotations list and news (an RSS or Atom feed). A **row** is a heading that collapses and holds the panels below it, and can repeat for each value of a variable. A panel WeManageIt cannot draw yet is kept as an **Unsupported panel**, with its original settings.

A panel's menu has **View (v)**, **Edit (e)**, **Inspect (i)** (its data, query and JSON) and **Share**. Above the dashboard are the time range (with quick ranges and **Zoom Out**), **Refresh every**, the dashboard's variables, ad hoc filters and annotation toggles. Every dashboard with observability panels has a **Deploys** annotation, on by default, that marks deploys on its charts and follows a `server`, `stack` or `container` variable ([Inventory and Observe](OBSERVABILITY.md#inventory-and-observe)). Colours from imported dashboards are mapped to WeManageIt's palette unless **Keep original colours** is on.

**Queries and query options**: a panel's queries can read different data sources. **Add Expression** adds a query that computes on Core over the other queries' results, with the same types as alert rules: **Math** (`$A / $B * 100`), **Reduce** (one number per series: last, mean, min, max, sum, count), **Resample**, **Threshold** and **Classic condition**. Untick **Show this query** to use a query only as an expression's input; hidden queries that no expression reads do not run. Each query has its own **Time Shift** (such as `1d`), which runs it over an earlier range and draws it over the current one, its series marked "1d ago". The panel's **Query Options** add **Cache Timeout** (reuse the panel's results for up to an hour, never longer than the refresh interval) and **Compare With** (`1d`, `1w`): every shown query runs again over the earlier range and is drawn as a second, dashed series beside the current one, named with "(1d ago)". **Insert From Library** adds a query saved in the [Query Library](OBSERVABILITY.md#query-library).

**Live updates**: choose **Refresh every** (5 s, 10 s, 15 s, 30 s or longer; an administrator can raise the shortest choice) and the panels update by themselves. Over a range that ends now (such as the last 6 hours), the dashboard keeps one connection open and receives only the newest points; otherwise, or if the connection cannot be made, it asks again every interval. Each panel says when it was last updated, and **Not Current** with the reason when an update failed, while it keeps showing the older data. **Pause Live Updates** stops them until you choose **Resume Live Updates**; they also stop while the tab is hidden. Screen readers hear when live updates start, pause or fail, not each update. See [Live data](OBSERVABILITY.md#live-data).

## Sharing

**Share** on a dashboard or panel has tabs:

- **Link**: a link to the dashboard (or panel), optionally locked to the current time range. Links are for signed-in people only.
- **Snapshot**: stores the data the panels show now, not the queries, for anyone signed in who has the link, until it expires (at most 30 days). Your snapshots are listed there and under [Observe → Snapshots](OBSERVABILITY.md#snapshots).
- **Export**: the dashboard as JSON.
- **Scheduled Reports**: every hour, day or week, send a link to a fresh snapshot, with a CSV of chosen panels (attached to emails, linked elsewhere), through chosen Alerters. Reports run with their creator's access.

## Grafana dashboards

**Manage Dashboards → Import** imports a Grafana dashboard (JSON from schema 16 on): upload or paste its JSON, or give a grafana.com dashboard ID or address. Fetching from grafana.com is off until an administrator turns it on (`grafanaCom` in `PUT /api/observe/settings`; there is no switch on a page yet); otherwise download the JSON from grafana.com and paste it. Map its data sources to WeManageIt's, read the per-panel report of what imports and what does not, and import. Queries mapped to WeManageIt metrics are checked against its PromQL. Node Exporter dashboards work with WeManageIt's own metrics, since agents use node_exporter metric names.

A panel's data source maps to a WeManageIt data source of the same kind: Prometheus, Loki, Graphite, InfluxDB, PostgreSQL, MySQL, Microsoft SQL Server, ClickHouse (the official plugin), Elasticsearch and OpenSearch, CloudWatch, Azure Monitor, Google Cloud Monitoring, Zabbix, Infinity and JSON API, CSV (the CSV plugin), SQLite, Google Sheets, Jaeger, Zipkin and Tempo. Their queries import as they are. Panels on other plugins import without data until you choose a source for them.

## Data and permissions

A dashboard stores only its settings. Its widgets' data is read when the dashboard opens and again every refresh interval (**Settings → General → Workspace**, or the dashboard's own **Refresh every**) while the page is visible.

Core makes those reads **as you**, through the same API, permission checks and filtering as every other page. A widget therefore shows only what you may see, and says "Not available to you" when you may not read its source. Widgets that use the same data share one read. Observability panels run their queries through `POST /api/observe/query`, also as you, so two people looking at one shared dashboard may see different data.

## API

| Route | What it does |
|---|---|
| `GET /api/dashboards`, `POST /api/dashboards` | List your dashboards. Create one: blank, from a `template`, or a copy of one of yours (`from`). |
| `GET`, `PUT`, `DELETE /api/dashboards/{id}` | Read (by ID or link name), save (with the current `version`; a stale version gets 409), delete. |
| `PUT /api/dashboards/order` | Put your dashboards in a new order. |
| `GET`, `PUT /api/dashboards/preferences` | Your default dashboard and start page. |
| `GET /api/dashboards/widgets`, `GET /api/dashboards/templates` | The widget catalog and the templates, limited to what your role may add. |
| `GET /api/dashboards/{id}/data` | The data for a dashboard's widgets: each read once, made as you. `widgets=<id,id>` limits it to those widgets. |
| `GET /api/dashboards/data?type=&config=` | The data for one widget that is not saved yet. |
| `GET /api/dashboards/{id}/versions`, `GET …/versions/{version}`, `POST …/versions/{version}/restore` | Saved versions. |
| `GET /api/dashboards/{id}/export` | The dashboard as Grafana JSON. |
| `/api/dashboard-folders…` | Folders, and `GET`, `PUT /api/dashboard-folders/{id}/permissions`. |
| `/api/dashboard-library-panels…` | Library panels, and `GET …/{uid}/connections` (the dashboards that use one). |
| `POST /api/dashboard-import/grafana` | Import a Grafana dashboard. |
| `/api/observe/snapshots…`, `/api/observe/reports…` | Snapshots and scheduled reports. |

A layout is `{ "lg": [{ "i": "<widget id>", "x": 0, "y": 0, "w": 6, "h": 8 }], "md": [...] }`. `x` and `w` are in columns; `y` and `h` are in rows. `lg` must place every widget. `xl`, `md`, `sm` and `xs` appear only for widths someone arranged themselves.
