# Dashboards

The **Dashboard** area, first in the workspace switcher, holds your dashboards. Each one is a grid of boxes (widgets) that you choose, size and place yourself: WeManageIt's own widgets, and observability panels that chart metrics, logs and traces from [Observe](OBSERVABILITY.md)'s data sources. The design is in [design/dashboard-workspace.md](design/dashboard-workspace.md); the observability panels are described in [design/observability-workspace.md](design/observability-workspace.md).

## Your dashboards

- The first time you open Dashboard, pick a template. **My Home** shows what Overview shows, for you to arrange. **Operator home** shows the same with more widgets. **Flow Insights** charts Flow runs, failures, run time and time saved from the `wmi_flow_*` metrics ([Flow Insights](FLOW-INSIGHTS.md#the-flow-insights-dashboard)). **PostgreSQL** and **Valkey** chart the databases on the Databases page from their recorded history, the wmi_postgres_* and wmi_valkey_* metrics ([Databases](DATABASES.md#starter-dashboards)). **CrowdSec** charts decisions and alerts from CrowdSec reads ([CrowdSec](CROWDSEC.md)). **Host Health** charts disks, temperatures, CPU speed and network errors of your servers ([Host health](HOST-HEALTH.md)). **Blank** starts empty. **New Dashboard** offers the same templates later.
- The strip above a dashboard lists your dashboards. Each one has its own link, `#dashboard/<name>`.
- **Manage Dashboards** (**Manage** above a dashboard) has these tabs:
  - **Dashboards** lists dashboards and **folders**. **New Dashboard**, **New Folder** and **Import** (a [Grafana dashboard](#grafana-dashboards)) are at the top. Each dashboard's menu has Open, Make default, Rename, Move to folder…, Duplicate, Move up and Move down, and Delete. A folder's menu has Rename or Move Folder, Permissions, New Folder Inside and Delete Folder.
  - **Library Panels** lists panels kept once and used on many dashboards. Editing a library panel changes it everywhere.
  - **Playlists** ([Kiosk mode and playlists](#kiosk-mode-and-playlists)).
  - **Default for Everyone**, for administrators, chooses people's [home page](#your-home-page).
- **After You Sign In** chooses whether WeManageIt opens on Overview, on your default dashboard or on the [Start page](START-PAGE.md). Until you choose, it opens the home page an administrator chose for you, else Overview, or the Start page when an administrator set that.
- A dashboard outside a folder is private: only you (and administrators) see it. A dashboard in a folder is also seen, edited or administered by the people and groups the folder's **Permissions** name (View, Edit or Admin). Library panels in a folder follow its permissions too.
- Each person can keep up to 100 dashboards, with up to 150 widgets each (300 on a 24-column dashboard).

## Your home page

**Customize** on Overview makes a home page of your own: a dashboard named **My Home** that only you see. Choose what it starts from (what Overview shows now, the default your administrator chose, or blank) and whether it opens after you sign in. It then opens ready to edit. Overview itself does not change and stays in the menu. When you already have a home page, **Customize** opens it for editing.

A dashboard's **⋯** menu has:

- **Open After I Sign In**, or **Open on Overview Instead** when it already does.
- **Reset to the Default…** on your own home page: its widgets and layout become those of the default home page, or what Overview shows when there is none. The version before stays in **Settings**, **Versions**.

### Default for Everyone

Administrators choose the home page people have until they make their own, in **Manage Dashboards**, **Default for Everyone**:

- **For Everyone** is one dashboard for all people. Without one, people start on Overview or the Start page.
- **For Groups** gives the members of a group another one. Someone in several groups gets the first in the list.
- **People may make a home page of their own** is on by default. When it is off, everyone but administrators always starts on the chosen page, and **Customize** is hidden. Home pages people made earlier stay as dashboards.

A dashboard chosen here can be viewed by the people it is chosen for, whatever folder it is in. Its widgets still show each person only the data they may read. Widgets that need a higher role are left out of the copy **Customize** makes.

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

**Settings** opens the dashboard's settings, with tabs **General** (name, description, tags, folder, grid width, time options and **Keep original colours**), **Look** (see [Theming](#theming)), **Variables**, **Annotations**, **Links**, **Versions** (the last 50 saved versions: compare two, or restore one), **Permissions** (of the dashboard's folder) and **JSON Model**.

## Widgets

A standalone app offers only the widgets whose data it runs: WeObserveIt has no Monitor list, Verdict, My approvals, Delivery metrics, Servers, AI Usage and Spending, Costs, Open Incidents, My Work, Flow Runs, Backups or Estate Health widget. A dashboard brought from the full WeManageIt keeps them, marked as not included ([Editions](EDITIONS.md)).

| Widget | Shows |
|---|---|
| Estate summary | Environments, servers, open alerts, image updates and needs attention. Administrators also get executions, schedules, expiring certificates and backups. |
| Needs attention | The attention queue, critical items first, each with a link to review it. |
| Verdict | One sentence: "All systems normal", or what is wrong. |
| Continue working | Pages and resources you opened recently in this browser. |
| My approvals | Approvals waiting for an answer, and whether you may answer them. |
| Delivery metrics | Deployment frequency, lead time, change failure rate and time to restore over the days you choose ([Delivery Metrics](DELIVERY-METRICS.md)). |
| Web analytics | Visitors, visits, page views, bounce rate and visit duration of one website over the days you choose ([Web Analytics](WEB-ANALYTICS.md)). |
| Servers | Servers with their state, CPU, memory, disk and last check-in, optionally by tag or only those with a problem. |
| Open alerts | Open alerts by level. |
| Latest errors | Unresolved [errors](ERROR-TRACKING.md) of one application or all of them, by when they were last seen, their age or how often they happen. |
| Readiness | Services with their [readiness](READINESS.md) score, level and heaviest gap, the least ready first, with what a score counts and when it was evaluated. Choose a tier, or only services below a rule. |
| Error budgets | [Service Level Objectives](OBSERVABILITY.md#slos) with their target, result and the error budget left, those nearest to running out first. Choose a service or states to show. |
| Monitor list | Uptime monitors with their state, recent checks, 24-hour uptime and response time. |
| AI Usage and Spending | What your own AI use cost this month, against your limit, and the models it went to. |
| Costs | For administrators: this month's spend, the forecast, last month, budgets and the Servers that cost most ([Costs](COST.md)). |
| Open Incidents | Open incidents, newest first, and who is on call now ([Incidents](INCIDENTS.md)). |
| My Work | Open issues assigned to you, with their status and due date ([Work](WORK.md)). |
| Flow Runs | For administrators: the newest Flow runs, or only the failed ones ([Flows](FLOWS.md)). |
| Upcoming Schedules | For administrators: what runs next, over the hours you choose ([Schedules](SCHEDULES.md)). |
| Backups | For administrators: backup policies with their last and next run, failed ones first ([Backup policies](BACKUP-POLICIES.md)). |
| Estate Health | Your environments: whether each answers and how many workloads run, unreachable ones first. |
| Clock | The time and date, optionally in up to six other time zones. |
| Text | Markdown you write in the widget's settings. |
| Notes | Markdown notes you edit in place with **Edit Notes**, without entering edit mode. |
| Bookmarks | Links in folders. |
| Section heading | A heading, and an optional note, that divides a dashboard. |
| Group | Up to eight widgets in one box, behind tabs or one above another. |

### Observability panels

Observability panels query [Observe](OBSERVABILITY.md)'s data sources, with Grafana's panel model: queries, transformations, field options, thresholds, value mappings and overrides. The panels are time series, stat, gauge, bar gauge, bar chart, table, heatmap, histogram, logs, traces, flame graph (a [profile](OBSERVABILITY.md#profiles) with its top table), node graph, geomap (an offline world map), state timeline, status history, text panel, alert list, pie chart, dashboard list, annotations list and news (an RSS or Atom feed), candlestick, XY chart, trend, canvas and custom (see [More panels](#more-panels)). A **row** is a heading that collapses and holds the panels below it, and can repeat for each value of a variable. A panel WeManageIt cannot draw yet is kept as an **Unsupported panel**, with its original settings.

A panel's menu has **View (v)**, **Edit (e)**, **Inspect (i)** (its data, query and JSON) and **Share**. Above the dashboard are the time range (with quick ranges and **Zoom Out**), **Refresh every**, the dashboard's variables, ad hoc filters and annotation toggles. Every dashboard with observability panels has a **Deploys** annotation, on by default, that marks deploys on its charts and follows a `server`, `stack` or `container` variable ([Inventory and Observe](OBSERVABILITY.md#inventory-and-observe)). Colours from imported dashboards are mapped to WeManageIt's palette unless **Keep original colours** is on.

**Annotations** (**Settings → Annotations**) follow Grafana's rules: a tag query shows annotations that have **all** its tags unless **Match any tag** is on, and **Panels** limits a query's annotations to the panels you list, or to every other panel. A region (an annotation with an end time) shows when any part of it falls in the time range. You see only annotations from environments you may read.

**Queries and query options**: a panel's queries can read different data sources. **Add Expression** adds a query that computes on Core over the other queries' results, with the same types as alert rules: **Math** (`$A / $B * 100`), **Reduce** (one number per series: last, mean, min, max, sum, count), **Resample**, **Threshold** and **Classic condition**. Untick **Show this query** to use a query only as an expression's input; hidden queries that no expression reads do not run. Each query has its own **Time Shift** (such as `1d`), which runs it over an earlier range and draws it over the current one, its series marked "1d ago". The panel's **Query Options** add **Cache Timeout** (reuse the panel's results for up to an hour, never longer than the refresh interval) and **Compare With** (`1d`, `1w`): every shown query runs again over the earlier range and is drawn as a second, dashed series beside the current one, named with "(1d ago)". **Insert From Library** adds a query saved in the [Query Library](OBSERVABILITY.md#query-library).

**Live updates**: choose **Refresh every** (5 s, 10 s, 15 s, 30 s or longer; an administrator can raise the shortest choice) and the panels update by themselves. Over a range that ends now (such as the last 6 hours), the dashboard keeps one connection open and receives only the newest points; otherwise, or if the connection cannot be made, it asks again every interval. Each panel says when it was last updated, and **Not Current** with the reason when an update failed, while it keeps showing the older data. **Pause Live Updates** stops them until you choose **Resume Live Updates**; they also stop while the tab is hidden. Screen readers hear when live updates start, pause or fail, not each update. See [Live data](OBSERVABILITY.md#live-data).

### More panels

- **Candlestick**: open, high, low and close per interval, with an optional volume pane. Rising intervals are hollow and falling ones filled, so direction never depends on colour; the tooltip says "rising" or "falling". Choose candles, OHLC bars, or close as a line.
- **XY chart**: one numeric field against another. Series differ by marker shape (circle, square, triangle, diamond), named in the legend; a field can set the marker size.
- **Trend**: like a time series, but along any increasing numeric field (such as distance or temperature) instead of time.
- **Canvas**: text, live values, rectangles, ellipses, icons and links placed on a fixed area. Edit an element's position and size with number fields and move it in the list with **Up** and **Down**; there is no drag. The panel's data table lists every element and its value, for screen readers.
- **Custom**: your own HTML, CSS and script, run in a sandboxed frame (`/panel-frame/v1`) that has no session, cannot fetch from the network or reach other pages, and gets only the panel's data, through a private channel. If the script opens another page in its frame, the panel stops and gets no more data. A browser still lets a sandboxed frame open a page of its own, so a script could put what it was given in that page's address: add custom code only from people you trust with the data of everyone who views the dashboard. Each part holds up to 64 KiB. The script receives `panel.root` (the panel's element), `panel.frames`, `panel.options` (the Settings JSON), `panel.width`, `panel.height`, `panel.theme` and `panel.timeZone`. `panel.onRender(fn)` runs `fn` again on each refresh, `panel.setSummary(text)` gives screen readers a description, and `panel.requestHeight(px)` asks for more room.

Panel options follow Grafana's for time series, stat, table, bar chart and gauge; [PANEL-OPTIONS.md](PANEL-OPTIONS.md) lists them, generated by `node scripts/panel-options.mjs`.

### Action buttons

An editor can add up to 10 **Action Buttons** to a panel (**Edit → Action Buttons**), each running an [Action](ACTIONS.md) on a target, with arguments that may use the dashboard's variables. Clicking one asks to confirm, naming the Action and its target and listing every argument it sends, with the variables filled in as they were when the confirmation opened (the target is the panel's label; the arguments are what the Action gets); the run uses **your** rights (people who may not run Actions are told so) and is audited with the dashboard and panel it came from. Snapshots and public dashboards never include the buttons.

### Theming

**Look** holds the dashboard's own **series palette** (up to 12 colours, each needing 3:1 contrast against the panel), **custom units** (a prefix or suffix, a scale factor and steps such as 1000 k; no code; pick them in a field's Unit as "Custom: name"), and **quick ranges** shown beside the time picker. A panel can set its own **background**, **text** and **border** colours or a gradient (**Edit → Panel Colours**); a background and text pair below 4.5:1 contrast is refused, and with only a background set the text turns black or white, whichever reads better. **Transparent** removes the panel's background.

### Kiosk mode and playlists

Add `kiosk` to a dashboard's link (`#dashboard/<name>?kiosk`) to hide the menu, header and toolbar. **Exit Kiosk Mode**, or Escape, leaves it. To hide one control instead, add `_dash.hideTimePicker`, `_dash.hideVariables`, `_dash.hideLinks` or `_dash.hideRefresh`. `timezone=` sets the time zone for that link; each dashboard's own time zone is in **Settings → General**.

**Manage Dashboards → Playlists** lists playlists: dashboards by uid or by tag, each shown for a set time (at least 10 seconds). **Play in Kiosk Mode** starts one. The playlist bar has **Previous**, **Pause**, **Next** and **Stop**; paused, it stays on the current dashboard. Each viewer sees only the dashboards they may open. Operators and administrators create and change playlists.

## Sharing

**Share** on a dashboard or panel has tabs:

- **Link**: a link to the dashboard (or panel), optionally locked to the current time range. Links are for signed-in people only.
- **Public Link**: a read-only link that works without signing in, when an administrator allows it. See [Public dashboards](#public-dashboards).
- **Snapshot**: stores the data the panels show now, not the queries, for anyone signed in who has the link, until it expires (at most 30 days). Your snapshots are listed there and under [Observe → Snapshots](OBSERVABILITY.md#snapshots).
- **Export**: the dashboard as JSON.
- **Image or PDF**: the dashboard, or the panel, as a PNG or PDF file. See [Images and PDF](#images-and-pdf).
- **Scheduled Reports**: every hour, day or week, send a link to a fresh snapshot, with a CSV of chosen panels (attached to emails, linked elsewhere), through chosen Alerters. Reports run with their creator's access.

## Public dashboards

A public link shows one dashboard, read-only, to anyone who has the link, without signing in. It is off until an administrator turns on **Settings → Observability → Dashboard Sharing → Allow public dashboards**. Turning it off stops every public link at once; turning it on again brings back the links that were not revoked and have not expired.

To make one, open the dashboard's **Share → Public Link**. Only the dashboard's owner, its folder's administrators and administrators can. Choose:

- **Longest Time Range**: the longest range a visitor may pick (up to 30 days), and the range the page **Opens With**.
- **Updates**: off, or every 30 seconds or longer. The page reads data no more often than that, whatever the visitor does, and has a **Pause Updates** button.
- **Expires After**: never, or a day to a year.
- **Values Visitors May Choose**: for each variable with fixed values, the values a visitor may pick. Other variables keep their saved value and are not shown. Visitors cannot type values.

Confirm that anyone with the link sees the data, then **Create Public Link**. The link is shown once: its key is kept only as a digest, so copy it then. The tab lists the dashboard's links with their state and view count, and **Revoke** stops one at once.

What a public page shows, and what it never does:

- It runs only the dashboard's own saved queries on the server. A visitor cannot send a query, choose a data source, or ask for a range or value the link does not offer; such requests are refused.
- Answers carry data only: no query text, no notices and no data links, and a query that fails says only that the panel's data could not be read.
- Data is read as the person who made the link, with the access they had then, narrowed to the access they have now. If they lose the dashboard or their account is turned off, the link stops.
- The page ignores any sign-in: an administrator who opens a public link sees the same as everyone else.
- Panels with custom code, Action buttons, data links and panels that list other pages (dashboard lists, alert lists, news) are not shown. Inventory, event and profile data sources are not read.
- A revoked, expired or unknown link answers "Not found", without saying which.
- Requests are limited per link and per address, and the same answer is reused for the link's update interval (at least 30 seconds).
- The page is its own document, without the app, under a strict Content Security Policy: it loads only its own files, cannot be framed, and is not indexed.

Making and revoking links are audited (`observability.public_dashboard.create`, `.revoke`). Views are counted on the link, not audited one by one.

## Images and PDF

**Share → Image or PDF** draws the dashboard, or one panel, as a PNG image or a PDF file, as you see it with the current variables. Choose the format, a size (320 to 3840 pixels wide, 200 to 4320 high) and a time range (up to 90 days), then **Download**.

It needs two things from an administrator: **Settings → Observability → Dashboard Sharing → Allow PNG and PDF rendering**, and the [Renderer add-on](ADDONS.md) installed and running. The Renderer is a headless Chromium; Core's Docker image has no browser, so drawing is an add-on rather than part of Core. Keep its listen address at 127.0.0.1 when Core runs on the same server, or a private address only Core reaches: its DevTools port has no password. Core does not use a Renderer that listens on every address (`0.0.0.0`, `::`) or on a public address: the add-on shows why, and drawing answers that the Renderer is not used until it is reinstalled with a loopback or private listen address.

How a drawing stays safe:

- Core makes a job that lives one minute, with a credential that opens only that job's page and data. Core adds the credential to the browser's requests itself, only for Core's own address (its public address, **Settings → General**).
- Every other request the page makes, to any other host, port or scheme, is refused before it leaves the browser.
- The data is read as you, with your access at that moment. Panels with custom code, Action buttons and links are left out, as on public dashboards.
- Each drawing runs in a fresh browser context that is thrown away afterwards. At most two run at once (a third waits with "try again"), each for at most 30 seconds, and a file over 20 MiB is refused.

Drawings are audited (`observability.render`).

## Grafana dashboards

**Manage Dashboards → Import** imports a Grafana dashboard (JSON from schema 16 on): upload or paste its JSON, or give a grafana.com dashboard ID or address. Fetching from grafana.com is off until an administrator turns it on (**Settings → Observability → Dashboard Sharing → Allow importing dashboards from grafana.com**, or `grafanaCom` in `PUT /api/observe/settings`); otherwise download the JSON from grafana.com and paste it. Map its data sources to WeManageIt's, read the per-panel report of what imports and what does not, and import. Queries mapped to WeManageIt metrics are checked against its PromQL. Node Exporter dashboards work with WeManageIt's own metrics, since agents use node_exporter metric names.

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
| `GET`, `PUT /api/dashboards/preferences` | Your default dashboard and start page (`overview`, `dashboard` or `start`). |
| `GET /api/dashboards/widgets`, `GET /api/dashboards/templates` | The widget catalog and the templates, limited to what your role may add. |
| `GET /api/dashboards/{id}/data` | The data for a dashboard's widgets: each read once, made as you. `widgets=<id,id>` limits it to those widgets. |
| `GET /api/dashboards/data?type=&config=` | The data for one widget that is not saved yet. |
| `GET /api/dashboards/{id}/versions`, `GET …/versions/{version}`, `POST …/versions/{version}/restore` | Saved versions. |
| `GET /api/dashboards/{id}/export` | The dashboard as Grafana JSON. |
| `/api/dashboard-folders…` | Folders, and `GET`, `PUT /api/dashboard-folders/{id}/permissions`. |
| `GET`, `POST /api/dashboard-playlists`, `GET`, `PUT`, `DELETE …/{id}` | Playlists (operators and administrators change them). |
| `GET /api/dashboard-playlists/{id}/dashboards` | A playlist's dashboards in order, only those you may open. |
| `GET /panel-frame/v1` | The sandboxed frame custom panels run in (no session; strict Content Security Policy). |
| `/api/dashboard-library-panels…` | Library panels, and `GET …/{uid}/connections` (the dashboards that use one). |
| `POST /api/dashboard-import/grafana` | Import a Grafana dashboard. |
| `/api/observe/snapshots…`, `/api/observe/reports…` | Snapshots and scheduled reports. |
| `GET /api/observe/public-dashboards?dashboard=<id>` | Whether public dashboards are on, and a dashboard's public links (all of them for its administrators, else your own). |
| `POST /api/observe/public-dashboards` | Make a public link: `dashboardId`, `expiresHours`, `maxRangeSeconds`, `defaultRangeSeconds`, `refreshSeconds`, `variables` (allowed values by name) and `acknowledgePublic: true`. Returns the key once. |
| `POST /api/observe/public-dashboards/{id}/revoke` | Revoke a link. |
| `GET /public/dashboards/{key}` | The public page (no session). |
| `GET /api/observe/render/status` | Whether rendering is allowed and a Renderer is running. |
| `POST /api/observe/render` | Draw a dashboard or panel: `dashboardId`, `panelId`, `format` (`png` or `pdf`), `width`, `height`, `rangeSeconds`, `vars`. Returns the file. |
| `GET /public/api/dashboards/{key}`, `GET …/{key}/data?range=<seconds>&var-<name>=<value>` | The public page's dashboard and data (no session; nothing else is accepted). |

A layout is `{ "lg": [{ "i": "<widget id>", "x": 0, "y": 0, "w": 6, "h": 8 }], "md": [...] }`. `x` and `w` are in columns; `y` and `h` are in rows. `lg` must place every widget. `xl`, `md`, `sm` and `xs` appear only for widths someone arranged themselves.
