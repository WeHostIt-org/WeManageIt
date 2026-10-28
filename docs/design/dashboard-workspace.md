# Dashboard: a customizable workspace for everything WeManageIt knows

> **Status:** Built (v1.19.0, merged in !177 and !142, the latter through !190). User docs: [Dashboards](../DASHBOARDS.md).

Status: design, for review before the build. Built in phases (see [Phases](#14-phases)), each phase its own merge request.

**Goal.** A new **Dashboard** workspace where every person builds the screens they want. They choose the look: theme, accent, density, background and the style of each widget. They choose the layout: drag, resize and snap every box, keep several dashboards, share them with people and teams, and keep a separate layout per screen size. They choose the content: any data WeManageIt holds, from servers to plugins, plus shortcuts to services, bookmarks, notes, clocks, feeds and charts built from any metric.

Four rules shape the design:

1. **A widget shows only what its viewer may see.** Data is always read as the person looking at it, through the same authorization as the rest of the API. A shared dashboard never lends its owner's access. A widget that the viewer cannot read says "Not available to you" and names nothing.
2. **One dashboard costs a handful of requests, however many widgets it has.** The first paint uses one batched request, and live updates use one stream per tab. Widgets that need the same data share a single read, on the server and across viewers. Nothing is fetched once per widget.
3. **Customization stays inside Graphite.** People choose among options that already meet the [Graphite evolution](graphite-evolution/README.md) contract: contrast, icon and text for state, no colour-only meaning, and a keyboard path for every drag. Nothing in the editor can produce an unreadable dashboard.
4. **Reuse before adding.** This means the API catalog and its authorizer, the Web views Boards persistence, `LineChart` and `BarChart`, the `Panel`, `MetricStrip`, `Status` and `Facts` components, plugin views and blocks, the discovery of container web UIs, and the existing overview endpoints.

## Contents

1. [Where it fits](#1-where-it-fits)
2. [What there is to show](#2-what-there-is-to-show)
3. [What we learn from other dashboards](#3-what-we-learn-from-other-dashboards)
4. [Widget catalog](#4-widget-catalog)
5. [Dashboard-wide controls](#5-dashboard-wide-controls)
6. [Layout and the grid engine](#6-layout-and-the-grid-engine)
7. [Look: themes, accent, density, backgrounds and widget style](#7-look-themes-accent-density-backgrounds-and-widget-style)
8. [Data, live updates and performance](#8-data-live-updates-and-performance)
9. [Sharing and permissions](#9-sharing-and-permissions)
10. [Import, export and templates](#10-import-export-and-templates)
11. [Keyboard, accessibility and mobile](#11-keyboard-accessibility-and-mobile)
12. [Plugins](#12-plugins)
13. [Data model and API](#13-data-model-and-api)
14. [Phases](#14-phases)
15. [Review points](#15-review-points)

## 1. Where it fits

### A new workspace area: Dashboard

The header switcher gets a tenth area, **Dashboard** ("Your dashboards"). It is placed first, before Overview. Page ownership lives in `web/src/lib/workspaces.ts`, as it does for Status and Web views.

| Page | What it is | Who sees it |
|---|---|---|
| **Dashboard** | The active dashboard, with a strip of the viewer's dashboards (own, shared with them, team and organization ones), an **Edit** toggle, the time range and variables (§5), and full screen. Linkable as `#dashboard/<slug>` | Everyone signed in |
| **Manage dashboards** | Lists of your dashboards, shared with you, team and organization dashboards; duplicate, share, export, import, set default, reorder | Everyone signed in (sharing to teams and the organization: see §9) |
| **Templates** | Starter dashboards (§10.3), each with a preview and **Use template** | Everyone signed in |
| **Dashboard settings** | Organization defaults: the default dashboard for new users, allowed external hosts for feeds and embeds, icon packs, limits | Admins |

Each person also chooses a **start page** under Settings → Reading preferences: Dashboard (their default dashboard) or Overview. New installs keep Overview as the start page until a user chooses otherwise. Admins can switch the organization default to Dashboard.

### Relation to Overview, Status overview and Web views

| | Overview (`#Overview`) | Status overview | Web views Boards | **Dashboard** (new) |
|---|---|---|---|---|
| What it is | The curated operations page: estate summary, needs attention, continue working | Uptime verdict, counts and attention | Embedded pages in a grid | Anything, arranged by the viewer |
| Who decides the content | WeManageIt | WeManageIt | The user (pages only) | The user, a team or an admin |
| Stays? | Yes. It is also offered as the "Operator home" template, built from the same widgets | Yes | Yes. A **Web view** widget embeds a page or a whole board (§4.11), and Boards can later move onto the new grid engine | — |

Overview is not replaced. Its three sections become widgets (Estate summary, Needs attention, Continue working), so a person can start from the same page and change it.

## 2. What there is to show

The survey covered `internal/modules/*` (54 modules), the 1,046 routes in the API catalog (`internal/modules/api/spec.go`, also `docs/openapi.json`), the web workspaces and the plugins. The full widget list is in §4. These facts shape the design:

| Fact | Consequence |
|---|---|
| Overview endpoints already exist: `/api/summary`, `/api/attention`, `/api/uptime/overview`, `/api/backup-dashboard`, `/api/vulnerabilities`, `/api/image-updates`, `/api/versions`, `/api/monitoring`, `/api/security/encryption`, `/api/authentication/security-summary`, `/api/environments/{id}/kubernetes` | Most summary widgets need no new endpoint, only a resolver (§8.2) |
| Stored time series: `host_metrics` (CPU, memory, disk per agent server; 60 s, 30 days), `kube_metrics` (cluster, node, namespace; 1 min, 7 days), `uptime_stats` (minute 26 h, hour 92 d, day 5 y), the backup trend by day, plugin `chart` sources | These become the metric catalog for the chart builder (§4.13) |
| **No stored history** for containers, stacks, jobs, alerts or vulnerabilities | Container sparklines use a short in-memory buffer kept by the live hub (§8.3). Daily rollups for alerts, jobs and vulnerabilities are new, small tables (phase h) |
| No server push for state changes. `/api/ws` re-runs allowlisted GETs every 2 s, one subscription per connection, 4 connections per user; SSE exists only for job and flow output | Dashboards get one SSE stream per tab, fed by a shared server-side hub (§8.3), not one poll per widget |
| `/api/summary`, `/api/monitoring`, `/api/alerts` and `/api/uptime/overview` are **not** filtered by resource grants in resources mode (they are absent from `listRoutes` in `auth/authorize.go`) | Dashboard resolvers must filter them, and the endpoints themselves are fixed in phase b (§9.3) |
| Plugin data (`POST /api/plugins/{id}/call/{handler}`) is admin-only, uncached, and costs a Deno start (≈0.25 s) per call | Plugin widgets need a cache and an explicit opt-in before non-admins see them (§12) |
| Per-user boards with jsonb items, `version` and a 409 on conflicting saves already exist in `webview_boards` | The dashboard store copies that model (§13.1) |
| The Boards grid is span-based CSS grid auto-placement, one layout for every width, native HTML5 drag (no touch) | A new grid engine with coordinates and layouts per breakpoint (§6), built so Boards can move onto it later |
| `LineChart` (time, 1–2 series, gaps, Show data table), `BarChart`, `BeatBar`, `MetricStrip`, `Status`, `Facts`, `Panel`, `RowMenu`, `Modal`, `Ago` | The building blocks of most widgets. The new parts are `Sparkline`, `Meter`, `HeatStrip` and `StatusGrid` |
| Container web UIs are discovered from published ports, Traefik, Caddy and Homepage labels, `wemanageit.web.url` and Pangolin routes | Service shortcuts fill themselves in (§4.11) |
| Icons are lucide only. Pages have a favicon from the probe or a monogram | An icon pack for services is new (§4.11, review point 5) |
| Theme preferences are per browser (`wmi.appearance` in localStorage), and cyan is the only accent | The dashboard look is stored with the dashboard on the server, and the accent applies only inside the dashboard (§7) |

## 3. What we learn from other dashboards

| Product | What it does well | What we take | What we leave |
|---|---|---|---|
| **Homarr** | Drag-and-resize grid edited in place; layouts per screen size; integration widgets (media, downloads, DNS); app tiles with a ping; board permissions per group | Edit mode in place, layouts per breakpoint, app tiles with live status, permissions per group, a widget picker with search | Integration widgets that store third-party credentials in the browser |
| **Homepage** (gethomepage) | `services.yaml` groups whose tiles show live service stats; Docker label discovery; bookmarks; info widgets (resources, search, date, weather); very fast | Service groups with a stats line, discovery (WeManageIt already reads Homepage labels), bookmark groups, the info strip, **import of `services.yaml` and `bookmarks.yaml`** | YAML as the only editor |
| **Dashy** | Themes and a theme editor; several pages; status checks on items; sections that collapse; keyboard shortcuts per item; a "workspace" view that opens apps in a side frame | Themes, collapsible sections, a hotkey per shortcut, opening a service in a Web view instead of a new tab, **import of `conf.yml`** | Free CSS theming (it breaks contrast) |
| **Heimdall** | Simple app launcher; "enhanced apps" that show a live number; tags as folders | App launcher, enhanced service tiles (a live figure on the tile), folders | — |
| **Grafana** | Query builder; dashboard variables and a shared time range; thresholds; repeating a panel per variable value; annotations on charts; JSON model; playlists | Shared time range and variables (§5), thresholds on stat and chart widgets, **Repeat for each** (§5.3), annotations of deploys, incidents and maintenance on charts, a versioned JSON model, playlists for wall screens | Query languages users must learn; panels with no text equivalent |
| **Uptime Kuma** | The list of monitors with beat bars; quick counts | Beat bars and the monitor list (already in Status) as widgets | — |
| **Glance** | Fast, server-rendered columns; RSS, releases, calendar, weather, monitors; tabbed groups of widgets; a cache per widget | A **Group** widget that tabs several widgets in one box, server-side feeds with a cache, a releases feed | Columns-only layout |

## 4. Widget catalog

**Sizes.** The grid has 12 columns on wide screens and rows of 2.5 rem (§6). Every widget declares its smallest size and the presets it supports:

| Preset | Columns × rows | Typical use |
|---|---|---|
| **S** | 3 × 4 | One figure, one status, a shortcut, a clock |
| **M** | 6 × 6 | A short list, a chart, a card |
| **L** | 6 × 12 | A long list or table, a chart with a legend and a table |
| **XL** | 12 × 12 | Full width: wide tables, multi-series charts, embeds |

Any size between the smallest and the grid's width is allowed; presets are shortcuts. A widget adapts to its own width through container queries (as Boards tiles already do): an M chart drops its legend into the Show data table at S, a list shows fewer columns.

**Common configuration.** Every widget has a title (shown, hidden or custom), an icon, a link target (the resource page by default), its style (§7.5), the breakpoints it is hidden on, "Hide when empty", and for lists a row limit, sort and filters. Lists offer **scope**: all I can see, an environment, a tag, a named resource, or a dashboard variable (§5). Below, *Config* lists only what is particular to each widget.

**Refresh.** *Live* means pushed through the dashboard stream (§8.3) as soon as the hub sees a change (5–15 s tiers, per data class). *Poll N* means the hub reads the source every N, shared by everyone who watches it. *Static* means the widget changes only when it is edited.

**Access.** Roles are viewer < operator < admin. "Filtered" means the list is cut to the resources the viewer can read in resources mode (`permitsNamed`). A right such as `backup.operate` is named where it applies. Actions inside widgets always use the viewer's own access, and the button is disabled with the reason when it is missing.

**Source.** An existing endpoint, or **new** with what is needed.

Counts: 159 widgets in 14 categories.

### 4.1 Overview and attention

| Widget | Shows / does | Sizes | Config | Source | Refresh | Access |
|---|---|---|---|---|---|---|
| Estate summary | Metric strip: environments, servers online/offline, open and critical alerts, image updates; for admins also executions, automation, schedules, expiring certificates and backups | S–XL | Cells to show and their order | `/api/summary` | Live | Viewer; admin cells admin only; filtered (fixed in phase b) |
| Needs attention | The operations queue, critical first, each row with its action; sources that cannot be read are named | M–XL | Sources, minimum level, limit | `/api/attention` | Live | Viewer; admin sources admin only; filtered |
| Verdict | One sentence with an icon: "All systems normal", "2 servers offline, 1 backup failing", with links | S–XL | Which domains count | Composite of summary, attention and uptime overview | Live | Viewer, filtered |
| Continue working | Recent pages and resources | S–L | Limit | **New** `GET/POST /api/me/recent` (moves recents from localStorage to the server, so they follow the person) | Live | Own |
| My approvals | Approvals waiting for me, with Approve and Reject | M–L | Kind (workflow, flow, template deployment, remediation plan) | `/api/approvals` | Live | Viewer; `canRespond` |
| Notification inbox | My unread notifications, Mark read | M–L | Minimum level | `/api/notifications` | Live | Own |
| What changed | A digest of the last 24 h or the dashboard range: deploys, alerts raised and resolved, backups, jobs failed, updates applied, sign-ins of note | M–XL | Range, domains | **New** `GET /api/changes?from=&to=`, a merge of jobs, alerts, audit, backup runs and image-update events | Poll 1 min | Viewer, filtered; audit items need `audit.read` |
| Activity feed | Audit tail: who did what, where | M–XL | Actors, actions, resource kinds | `/api/audit` | Live | `audit.read` |
| Section heading | A heading and an optional one-line note that divides a dashboard | 3–12 × 1–2 | Text, level, alignment | — | Static | Everyone |
| Group | Several widgets in one box behind tabs or stacked with collapse | M–XL | Child widgets, tabs or stack, remember the open tab | — | Children's | Children's |

### 4.2 Servers and hosts

| Widget | Shows / does | Sizes | Config | Source | Refresh | Access |
|---|---|---|---|---|---|---|
| Servers | Every server with state (online, offline, asleep, revoked), kind, tags, last seen, CPU, memory and disk | M–XL | Columns, group by tag or kind, show as list or status grid | `/api/environments`, `/api/agents`, `/api/monitoring` | Live | Viewer, filtered (server) |
| Server card | One server: header with state and data age, metric strip (CPU, memory, disk, uptime, containers running), reboot needed, pending updates, quick links (containers, terminal, logs) | S–L | Server, cells, links | `/api/environments/{id}/health`, `/host`, `/host/status`, `/api/monitoring` | Live | Server read; host status admin |
| Resource usage chart | CPU, memory or disk over time for one or many servers, thresholds drawn as reference lines | M–XL | Servers or tag, metric, range, compare to previous period | `/api/monitoring/history` | Poll 1 min | Viewer, filtered |
| Top consumers | Servers ranked by CPU, memory or disk, with meters | S–L | Metric, top N | `/api/monitoring` | Live | Viewer, filtered |
| Disk space | Each mount of chosen servers with a meter and free space; warns at the server's thresholds | M–L | Servers, mounts, show only above % | `/api/monitoring` (`latest.disks`), `/host/disks` | Poll 1 min | Viewer, filtered |
| Usage heat map | Servers × hours, shaded by CPU, memory or disk; values in the Show data table | L–XL | Metric, range | `/api/monitoring/history` | Poll 5 min | Viewer, filtered |
| Threshold alerts | Recent CPU, memory and disk threshold crossings | M–L | Servers, level | `/api/monitoring/alerts` | Live | Viewer, filtered |
| Agents | Agents with online state, mode, transport, version and certificate expiry; Wake for asleep agents | M–XL | Columns, only problems | `/api/agents`, `/api/versions` | Live | Viewer; Wake operator |
| Agent versions | Agents current, behind or ahead of Core | S–M | — | `/api/versions` | Poll 15 min | Viewer |
| OS updates | Servers with pending package updates, security updates and reboot needed; **Check now** | M–L | Servers, only security | `/host/updates`, `/host/status` | Poll 15 min | Server read; check needs operator |
| Host update plans | Plans with state and next run; Run | M–L | — | `/host/update-plans`, `POST /api/host-update-plans/{id}/run` | Live | Admin |
| Proxmox | Nodes and guests with state, CPU, memory, uptime | M–XL | Connection, nodes, guest types | `/api/proxmox/{id}/inventory` | Poll 1 min | Admin |
| Proxmox backups | Guest backups, last result and age; Back up now | M–L | Connection, guests | `/api/proxmox/{id}/backups` | Poll 5 min | Admin |
| Fleets | Fleet groups, deployments with plan state, edge jobs with last run | M–XL | Groups | `/api/fleets/*` | Poll 1 min | Viewer; actions operator |
| Fleet compliance | Policies passed and failed per group | S–L | Policies | `/api/fleets/policies` + last check report | Poll 15 min | Admin |
| Worker groups | Groups with concurrency, pending and running work, alive workers | S–L | Groups | `/api/worker-groups` | Live | Admin (`workers.manage`) |
| Azure container groups | ACI groups with state; Start, Stop, Restart | M–L | Connection, resource groups | `/api/aci/connections/{id}/groups` | Poll 1 min | Viewer; actions operator |
| Core instance | WeManageIt itself: version, uptime, database size, TLS state, last Core backup | S–M | Cells | `/api/versions`, `/api/tls`, `/api/backups`, **new** `GET /api/system/instance` (uptime, database size) | Poll 5 min | Viewer; database size admin |

### 4.3 Containers

| Widget | Shows / does | Sizes | Config | Source | Refresh | Access |
|---|---|---|---|---|---|---|
| Containers | Containers with state, health, image, uptime, CPU and memory; row actions Start, Stop, Restart, Logs, Open web UI | M–XL | Servers, name or label filter, states, columns | `/api/environments/{id}/containers/page` (batched across servers, §8.2) | Live | Server read; actions operator |
| Container card | One container: state, health, image and tag, uptime, restart count, live CPU and memory with sparklines, ports, web UI link, Restart and Logs | S–L | Container (by server and name, so it survives recreation) | `/containers/{c}/summary`, `/stats` | Live (5 s) | Server read; actions operator |
| Container stats | Live CPU, memory, network and block IO for chosen containers, the last hour | M–XL | Containers, metrics | `/containers/{c}/stats` via the hub buffer (§8.3) | Live (5 s) | Server read |
| Top containers | Containers ranked by CPU or memory across servers | S–L | Servers, metric, top N | `/api/environments/{id}/stats` | Live | Server read |
| Unhealthy containers | Containers unhealthy, restarting, exited non-zero or OOM-killed | S–L | Servers, include stopped | Containers lists (shared read) | Live | Server read |
| Container log tail | The last lines of a container's log, following | M–XL | Container, lines, filter text, timestamps | `/containers/{c}/logs` | Live (5 s) | Server read with `logs` specific (`logsRole`) |
| Images | Images per server with size, dangling and unused; Prune (confirm) | M–L | Servers | `/images` | Poll 5 min | Server read; prune admin |
| Volumes and networks | Volumes and networks with size and use; unused ones marked | M–L | Servers | `/volumes`, `/networks` | Poll 5 min | Server read |
| Image updates | Images with an update available, risky ones flagged; Check and Apply | M–XL | Servers, only risky | `/api/image-updates` | Poll 5 min | Viewer; apply operator |
| Engine info | Docker or Podman version, CPUs, memory, containers running/total | S–M | Server | `/api/environments/{id}/health` | Poll 1 min | Server read |

### 4.4 Stacks, Swarm, Kubernetes and templates

| Widget | Shows / does | Sizes | Config | Source | Refresh | Access |
|---|---|---|---|---|---|---|
| Stacks | Stacks with state and services healthy n/m; Deploy, Start, Stop, Pull | M–XL | Servers, states | `/api/stacks`, `/api/stacks/{id}/services` | Live | Admin (stack grants in resources mode) |
| Stack card | One stack: services with replicas and health, last deploy, source, actions | S–L | Stack | `/api/stacks/{id}`, `/services` | Live | Stack read; actions write |
| Compose projects | Projects found on servers that are not managed stacks; Adopt | M–L | Servers | `/compose-projects` | Poll 5 min | Admin |
| Swarm health | Quorum, nodes ready/down, services degraded, tasks failing, problems | S–L | Swarm | `/api/swarms/{id}/health` | Live | Swarm read |
| Swarm services | Services with replicas desired/running; Restart, Scale, Roll back | M–XL | Swarm, filter | `/api/swarms/{id}/services` | Live | Swarm read; actions operator |
| Swarm nodes | Nodes with role, availability, state, engine version | M–L | Swarm | `/api/swarms/{id}/nodes` | Poll 1 min | Swarm read |
| Kubernetes cluster | Version, nodes ready, pods running/pending/failed, warnings | S–L | Cluster | `/api/environments/{id}/kubernetes` | Live | Server read |
| Kubernetes capacity | Requests and usage against capacity per node or namespace | M–XL | Cluster, by node or namespace | `/kubernetes/resources` | Poll 1 min | Server read |
| Kubernetes metrics | CPU and memory over time for the cluster, a node or a namespace | M–XL | Cluster, scope, name, range | `/kubernetes/metrics` | Poll 1 min | Server read |
| Kubernetes workloads | Deployments, StatefulSets, DaemonSets and Jobs not ready, with Restart and Scale | M–XL | Cluster, namespaces, only not ready | `/kubernetes/workloads` | Live | Server read; actions operator |
| Kubernetes nodes | Nodes with conditions, pressure and schedulability; Cordon, Uncordon (Drain is not a quick action) | M–L | Cluster | `/kubernetes/resources` | Poll 1 min | Server read; actions operator |
| Helm releases | Releases with chart, version, state and drift | M–L | Cluster, namespaces | `/kubernetes/helm/releases`, `/drift` | Poll 5 min | Server read |
| GitOps in clusters | Argo/Flux applications with sync and health; Sync | M–L | Cluster | `/kubernetes/gitops`, `/kubernetes/applications` | Poll 1 min | Server read; sync operator |
| Pod security and policies | Namespaces by Pod Security level, policy violations | M–L | Cluster | `/kubernetes/podsecurity`, `/policies` | Poll 15 min | Server read |
| Kubernetes protection | Protection plans and the last drill result | S–M | Cluster | `/kubernetes/protection` | Poll 15 min | Server read |
| Template deployments | Deployments waiting for approval and recent ones; Approve, Reject | M–L | — | `/api/templates/deployments` | Live | Viewer; approve per approver rules |

### 4.5 Status: uptime, incidents and maintenance

| Widget | Shows / does | Sizes | Config | Source | Refresh | Access |
|---|---|---|---|---|---|---|
| Uptime overview | Verdict, counts by state, 24 h uptime, monitors down or retrying | S–L | Tags | `/api/uptime/overview` | Live | Viewer, filtered (fixed in phase b) |
| Monitor list | Monitors with state, beat bar, uptime and latency, in Kuma's style; Check now, Pause | M–XL | Tags, types, states, group by tag or parent, beat count | `/api/uptime/monitors` + **new** multi-monitor beats `GET /api/uptime/beats?ids=&limit=` | Live | Viewer, filtered (uptime-monitor); actions operator |
| Monitor card | One monitor: state with since, beat bar, uptime 24 h/30 d/1 y, average latency, certificate expiry, response chart | S–L | Monitor, ranges | `/api/uptime/monitors/{id}`, `/stats` | Live | Monitor read |
| Response times | Latency over time for one or more monitors, with min/max band as a table | M–XL | Monitors, range | **New** multi-monitor `GET /api/uptime/stats?ids=&range=` | Poll 1 min | Filtered |
| Uptime table | Monitors × 24 h, 7 d, 30 d, 1 y uptime with SLA target tone | M–XL | Monitors or tags, ranges, SLA target | Same multi-monitor stats | Poll 5 min | Filtered |
| Uptime calendar | A year of daily uptime per monitor as a strip, each day's figure in the table | M–XL | Monitor, year | `/stats?range=1y` | Poll 1 h | Monitor read |
| SLA and error budget | Target, achieved, budget left in minutes for the period, burn rate | S–M | Monitor or group, target, period (month, quarter) | `/stats` (computed in the resolver) | Poll 5 min | Monitor read |
| Status page | A status page's verdict and groups as its visitors see it, with a link to the public page | M–L | Page | `/api/uptime/pages/{id}` | Live | Page read |
| Incidents | Open incidents with their latest update, and recent resolved ones; Post update | M–L | Pages, include resolved for N days | `/api/uptime/incidents` | Live | Viewer; post operator |
| Maintenance | Windows in progress and upcoming in the next N days | S–L | Days ahead, monitors or pages | `/api/uptime/maintenance` | Poll 1 min | Viewer |
| Certificate and domain expiry (monitors) | Monitored sites whose TLS certificate or domain expires soon | S–L | Days ahead | `/api/uptime/overview` (attention of kind certificate) | Poll 15 min | Filtered |
| Vantage points | Core and agents that run checks: freshness, agreement, degraded mode | S–M | — | `/api/uptime/vantage` | Live | Viewer |
| Status badge | A single badge (status, uptime, ping, certificate expiry) like the public badges | S | Monitor, kind, period | `/api/badge/{id}/{kind}` data | Live | Monitor read |

### 4.6 Alerts and notifications

| Widget | Shows / does | Sizes | Config | Source | Refresh | Access |
|---|---|---|---|---|---|---|
| Open alerts | Open alerts with level, resource and age; Resolve | M–XL | Levels, types, servers, tags | `/api/alerts?state=open` | Live | Viewer, filtered (fixed in phase b); resolve operator |
| Alert history | Alerts raised per day by level, and the mean time to resolve | M–XL | Range, types, group by type or server | **New** `alert_daily` rollup and `GET /api/alerts/stats` | Poll 5 min | Viewer, filtered |
| Alert deliveries | Failed and retrying deliveries per Alerter; Retry | M–L | Alerters | `/api/alert-deliveries` | Live | Admin |
| Alerters | Alerters with last delivery result; Test | S–M | — | `/api/alerters` | Poll 5 min | Admin |
| Noisiest sources | Resources and types that raised the most alerts in the range | M–L | Range, top N | `/api/alerts/stats` | Poll 15 min | Viewer, filtered |

### 4.7 Backups and recovery

| Widget | Shows / does | Sizes | Config | Source | Refresh | Access |
|---|---|---|---|---|---|---|
| Backup overview | Metric strip: policies, servers, repositories, snapshots, stored size, attention | S–XL | Cells | `/api/backup-dashboard` | Poll 1 min | `backup.operate` or admin |
| Backup trend | Runs per day succeeded, partial, failed, and bytes added | M–XL | Range, policies | `/api/backup-dashboard` (`trend`) | Poll 5 min | `backup.operate` |
| Recent backup runs | Runs with status, duration, size added, error; link to the job | M–XL | Policies, servers, status | `/api/backup-dashboard` (`recent`) | Live | `backup.operate` |
| Backups needing attention | Policies and servers overdue, failing or never run | S–L | — | `/api/backup-dashboard` (`attention`) | Live | `backup.operate` |
| Backup coverage | Servers, volumes and databases protected and not protected | M–L | Servers | `/api/backup-coverage` | Poll 15 min | `backup.operate` |
| Recovery points | Newest restore point per policy against its RPO | M–L | Policies | `/api/backup-recovery-points` | Poll 5 min | `backup.operate` |
| Repositories | Capacity, growth, last verify and replication state; Verify | M–L | Repositories | `/api/backup-repositories`, `/{id}/replication` | Poll 15 min | `backup.operate` |
| Restore tests | Last restore test per policy with result and age | M–L | Policies | `/api/backup-restore-tests` | Poll 15 min | `backup.operate` |
| Backup policy card | One policy: schedule, last and next run, retention, **Run now** | S–M | Policy | `/api/backup-policies/{id}` | Live | Policy read; run `backup.operate` |
| Holds and gate | Legal holds and the backup gate's last check | S–M | — | `/api/backup-holds`, `/api/backup-gate` | Poll 15 min | `backup.operate` |
| Core backup | WeManageIt's own database backups: schedule, last result, size; Back up now | S–M | — | `/api/backups` | Poll 5 min | Admin |

### 4.8 Security and access

| Widget | Shows / does | Sizes | Config | Source | Refresh | Access |
|---|---|---|---|---|---|---|
| Vulnerabilities | Open findings by severity, exploited (KEV), overdue, fixable, accepted | S–L | Servers, severities | `/api/vulnerabilities` | Poll 5 min | Scoped (`scopeOf`) |
| Top findings | P1 and P2 findings with package, image, fix version and age | M–XL | Priority, KEV only, fixable only | `/api/vulnerabilities/findings` | Poll 5 min | Scoped |
| Scan coverage | Servers with images scanned, stale or failed scans; Scan | M–L | — | `/api/vulnerabilities` (`coverage`) | Poll 15 min | Scoped; scan admin |
| Patch plans | Plans with state, approvals and last run; Dry run | M–L | States | `/api/vulnerabilities/plans`, `/runs` | Live | Scoped; dry run operator |
| Vulnerability trend | Open findings by severity per day | M–XL | Range | **New** `vulnerability_daily` rollup and `GET /api/vulnerabilities/trend` | Poll 1 h | Scoped |
| Certificates | Every certificate WeManageIt knows with days left: Core TLS, agent certificates, status page domains, monitored sites, Kubernetes ingresses, plugin-reported ones | M–XL | Sources, days ahead | **New** `GET /api/certificates/expiring`, merging `/api/tls`, agent certificates, uptime and plugin events | Poll 15 min | Viewer; each source as its own access |
| Encryption | Encryption-in-transit checks passed and failing | S–L | — | `/api/security/encryption` | Poll 15 min | Admin |
| Sign-in security | Failed sign-ins, accounts without MFA, risky sessions | S–L | Range | `/api/authentication/security-summary` | Poll 5 min | Admin (`identity.admin`) |
| Sessions | Active sessions (mine; everyone's for admins) with device and place; Sign out | M–L | Mine or all | `/api/me/sessions`, `/api/authentication/sessions` | Live | Own; all admin |
| Access reviews and elevations | Reviews due, elevations active and requested | S–L | — | `/api/authentication/reviews`, `/elevations`, `/api/me/reviews` | Poll 5 min | Own; all admin |
| My security | My MFA, passkeys, recent sign-ins and sessions | S–M | — | `/api/me/security` | Poll 5 min | Own |
| Audit integrity | Audit chain verification result and last export | S | — | `/api/audit/verify` | Poll 1 h | `audit.read` |

### 4.9 Automation

| Widget | Shows / does | Sizes | Config | Source | Refresh | Access |
|---|---|---|---|---|---|---|
| Jobs | Running and queued jobs with progress, recent failures; Cancel | M–XL | Kinds, states, actors | `/api/jobs` | Live | `deployment.operate` or admin |
| Job outcomes | Jobs per hour or day by outcome, and duration percentiles | M–XL | Range, kinds | **New** `job_daily` rollup and `GET /api/jobs/stats` | Poll 5 min | `deployment.operate` |
| Upcoming runs | The schedule timeline for the next hours or days | M–L | Range, kinds | `/api/schedules/timeline` | Poll 1 min | Viewer, filtered |
| Schedule health | Schedules failing, disabled or missed | S–L | — | `/api/schedules` | Poll 1 min | Viewer, filtered |
| Run button | One button that runs a procedure, action or flow, asking for its inputs in a form, then shows the run's state and output | S–M | Target, preset inputs, confirmation text | `POST /api/procedures/{id}/run`, `/api/actions/{id}/run`, `/api/flows/{id}/run`; output via SSE `/api/jobs/{id}/events` | Live | Execute on the target |
| Procedures | Procedures with last run and outcome; Run | M–L | Folder or tag | `/api/procedures` | Poll 1 min | Viewer, filtered; run execute |
| Actions and flows | Actions and flows with last run; Run | M–L | Workspace | `/api/actions`, `/api/flows` | Poll 1 min | Viewer, filtered |
| Flow runs | Recent flow runs with step progress | M–L | Flows | `/api/flows/{id}/runs` | Live | Flow read |
| Triggers | Triggers with last fire and outcome | M–L | — | `/api/triggers` | Poll 1 min | Viewer |
| Webhooks | Webhooks with recent deliveries and failures | M–L | — | `/api/webhooks`, `/{id}/deliveries` | Poll 1 min | Admin |
| Apps | Apps with last build and deploy; Deploy | M–L | — | `/api/apps`, `/{id}/builds` | Poll 1 min | Viewer, filtered; deploy write |
| Workspaces | Automation workspaces with items and recent runs | M–L | Workspaces | `/api/workspaces`, `/{id}/items` | Poll 5 min | Member |

### 4.10 Delivery, Git and versions

| Widget | Shows / does | Sizes | Config | Source | Refresh | Access |
|---|---|---|---|---|---|---|
| Builds | Builds with last state, commit and duration; Run | M–XL | Builds | `/api/builds` | Live | Viewer, filtered; run write |
| Builders | Builders with health; Check | S–M | — | `/api/builders` | Poll 5 min | Admin |
| Git repositories | Repositories with branch, last commit, sync state; Sync | M–L | — | `/api/git/repositories` | Poll 1 min | Viewer, filtered |
| GitOps syncs | Syncs with drift and pending plan; Refresh, Apply (confirm with the plan summary) | M–XL | — | `/api/gitops/syncs`, `/{id}/plan` | Poll 1 min | Viewer; apply write |
| GitOps automations | Automations with last run; Run | M–L | — | `/api/gitops/automations` | Poll 1 min | Viewer; run execute |
| Checkouts | Checkouts with branch and state; Pull | M–L | — | `/api/checkouts` | Poll 1 min | Viewer, filtered |
| Promotions | Promotions waiting and applied | M–L | — | `/api/promotions` | Live | Viewer; apply per rules |
| CI results | Latest CI pipelines and test results | M–XL | Repositories | `/api/ci-results`, `/api/ci-tests` | Poll 1 min | Viewer |
| Deployed versions | Items and the version deployed where; Redeploy | M–XL | Items | `/api/item-versions` | Poll 5 min | Viewer; redeploy write |
| Remote instances | Linked WeManageIt instances and their state | S–M | — | `/api/remote-instances` | Poll 5 min | Admin |
| Websites | Sites with the published release; Publish | M–L | Sites | `/api/websites/sites`, `/report` | Poll 5 min | Viewer; publish per site |
| Registries | Registries with the last test result | S–M | — | `/api/registries` | Poll 15 min | Viewer, filtered |
| WeManageIt updates | Core version, latest release, update available, agents behind; Check now | S–M | — | `/api/versions` | Poll 1 h | Viewer; check admin |
| Releases feed | New releases of images in use or of chosen projects (GitHub, GitLab, Docker Hub) | M–L | Sources, limit | `/api/image-updates`; **new** feed fetcher (§8.5) for project releases | Poll 1 h | Viewer |

### 4.11 Services, shortcuts and navigation

| Widget | Shows / does | Sizes | Config | Source | Refresh | Access |
|---|---|---|---|---|---|---|
| Service | One service tile: icon, name, description, live state in words (from a monitor, a container, a stack or a probe), an optional live figure (Heimdall's "enhanced app": a container's CPU, a monitor's latency, a plugin fact), opens in a new tab, the same tab or a Web view | S–M | Name, URL, icon (pack, upload, favicon, monogram), status source, figure, open mode, hotkey | Status from the bound resource; probe `POST /api/web-views/probe` | Live | The tile is visible to all viewers of the dashboard; status and figure need read on the bound resource, else "Unknown" |
| Services | A group of service tiles in Homepage's style (list or icon grid), sections that collapse, auto-filled | M–XL | Fill from: discovered container web UIs, Web views boards, HTTP routes, Pangolin resources, uptime monitors, stacks; filter by server or tag; manual additions; layout, columns, show descriptions | `/api/environments/{id}/web-apps` (batched), `/api/web-views/boards`, `/api/http-routes`, Pangolin plugin view, `/api/uptime/monitors` | Live | Each auto-filled entry only if the viewer can read its source |
| App launcher | A dense grid of icons only, with tooltips, like a phone's home screen | S–XL | Entries (same as Services), icon size | Same as Services | Live | Same |
| Bookmarks | Links in folders, with icons and optional hotkeys | S–XL | Folders, links, open mode, show icons | Stored in the widget | Static | Everyone |
| Search | WeManageIt global search, and web search engines chosen by the user; `/` focuses the dashboard's search | S–XL | Engines (DuckDuckGo, Google, Kagi, custom URL template), default engine, search WeManageIt first | `/api/search` | — | Viewer, filtered |
| Quick actions | A set of buttons: restart a container or stack, check a monitor, run a backup policy, run a procedure, trigger a sync, wake a server, pause a monitor | S–L | Actions with targets and labels, confirmation per action | The existing action endpoints | Live (state after each run) | Each button needs the viewer's access to its target; disabled with the reason otherwise |
| Web view | One embedded page, as in Boards: sandbox, zoom, auto-reload, full screen, fallback card when framing is refused | M–XL | URL or a Boards page, sandbox, zoom, refresh | `POST /api/web-views/probe`, the embed policy `/api/web-views/settings` | Per config | Everyone; embed policy enforced |
| Web views board | A whole Boards board inside the dashboard, as tabs | L–XL | Board | `/api/web-views/boards/{id}` | Per page | Owner of the board |
| Discovered web UIs | Every container web UI WeManageIt found, with container state | M–XL | Servers | `/api/environments/{id}/web-apps` | Poll 1 min | Server read |
| HTTP routes | User HTTP routes with methods, recent calls and errors | M–L | — | `/api/http-routes` | Poll 1 min | Admin |
| Ingresses | Kubernetes ingresses with hosts and TLS | M–L | Cluster | Kubernetes networking | Poll 5 min | Server read |
| Terminal launcher | Buttons that open a terminal on chosen servers or containers | S–M | Targets | `/api/terminals` | Static | Server read with `terminal` specific |
| Dashboard links | Links to other dashboards, as tabs or buttons, with the active one marked | S–XL | Dashboards | Dashboards list | Static | Viewer's own access to each dashboard |
| Page links | Links to WeManageIt pages and resources (any linkable `#...` page) | S–L | Pages | — | Static | Hidden when the viewer cannot open the page |

### 4.12 Information and personal

| Widget | Shows / does | Sizes | Config | Source | Refresh | Access |
|---|---|---|---|---|---|---|
| Clock | Time and date, optionally several time zones | S–L | Zones, 12 or 24 h, seconds, date format | Browser clock | Live (local) | Everyone |
| Weather | Current conditions and a short forecast | S–L | Place (search), units, days | **New** server-side fetch from Open-Meteo (no key), cached 30 min | Poll 30 min | Everyone; the admin can disable external fetches |
| Calendar | Month or agenda: maintenance windows, scheduled runs, certificate expiries, backup holds ending, and ICS feeds | M–XL | Sources, ICS URLs, view, days | `/api/uptime/maintenance`, `/api/schedules/timeline`, certificates; **new** ICS fetcher (§8.5) | Poll 5 min | Each source as its own access |
| Notes | Markdown notes edited in place; on shared dashboards, editors see each other's changes | S–XL | — | Stored in the widget, saved with the dashboard version | Live (on change) | View with the dashboard; edit needs edit on the dashboard |
| Markdown | Fixed text, headings, lists, links and images (sanitized, no script) | S–XL | Markdown | Stored | Static | Everyone |
| Checklist | A to-do list with ticks; optionally resets daily or weekly (a runbook for a shift) | S–L | Items, reset rule | Stored | Live (on change) | Edit on the dashboard to tick |
| Countdown | Days and hours to a date or from an event | S | Date, label | Stored | Live (local) | Everyone |
| Feed | RSS, Atom or JSON Feed items, including WeManageIt status page feeds and release feeds | M–XL | Feeds, limit, show summaries, open mode | **New** feed fetcher (§8.5) | Poll 15 min | Everyone; admin allowlist |
| Image | An image or logo, uploaded or by URL | S–XL | Image, fit, alt text (required) | Dashboard assets | Static | Everyone |
| On-call note | Who is on call, from a schedule written in the widget, or a link to an external rota | S–M | Rota (names and times), zone | Stored | Live (local) | Everyone |

### 4.13 Charts and data builders

| Widget | Shows / does | Sizes | Config | Source | Refresh | Access |
|---|---|---|---|---|---|---|
| Metric chart | A line or bar chart of any metric in the catalog: one or two series (Graphite's limit for readable colour), or one series per entity up to 8 with direct labels; thresholds; annotations for deploys, incidents, alerts and maintenance | M–XL | Query (builder below), range (or the dashboard's), compare to the previous period, stacked, annotations | **New** `POST /api/dashboards/query` | Poll by range (1 min for ≤ 24 h) | The query runs as the viewer; entities filtered |
| Stat | One value with unit, a delta against the previous period, a sparkline and threshold tones written in words | S–M | Query, reduce (last, average, min, max, sum, p95), thresholds, decimals | Same | Same | Same |
| Meter | A value against a maximum as a horizontal bar with the figure, thresholds marked (Graphite has no dials) | S–M | Query, max, thresholds | Same | Same | Same |
| Table | Any list source with chosen columns, filter, sort, row links and formats | M–XL | Source (any list endpoint in the catalog of sources), columns, formats, filter, sort | The resolver for that list | That source's | That source's |
| Status grid | Entities × checks as state tiles with words (servers × CPU/memory/disk/agent/backup/vulnerabilities, or monitors × vantage points) | M–XL | Rows, columns, source per column | Composite | Live | Each cell as its source |
| Heat map | Time × entity shaded by value; the Show data table holds the figures | L–XL | Query, buckets | `/api/dashboards/query` | Poll 5 min | Same |
| Top list | Entities ranked by any metric | S–L | Query, top N, order | Same | Same | Same |
| API value | A value or list from any GET in the API catalog that the viewer may call, mapped with a JSON path | S–XL | Endpoint, parameters, JSON path, format | The endpoint, called through the in-process authorizer (§8.2) | Poll ≥ 30 s | The endpoint's own access |
| External JSON | A value or list from an external JSON or Prometheus endpoint defined by an admin as a data source | S–XL | Data source, path or PromQL, format | **New** admin data sources (§8.5) | Poll ≥ 1 min | Admins decide which groups may use each source |

**The metric catalog and query builder.** `GET /api/dashboards/metrics` lists what the viewer may chart, each with entities, unit and finest resolution:

| Family | Metrics | Entities | Resolution and retention |
|---|---|---|---|
| Servers | CPU %, memory %, memory used, disk %, disk used (per mount) | Servers, tags | 60 s, 30 days (`host_metrics`) |
| Kubernetes | CPU, memory | Cluster, node, namespace | 1 min, 7 days (`kube_metrics`), or the cluster's Prometheus |
| Containers | CPU %, memory, network, block IO | Containers | 5 s, 1 hour, in memory (§8.3); stored history is a later option |
| Uptime | Uptime %, latency avg/min/max, checks up/down | Monitors, tags | Minute 26 h, hour 92 d, day 5 y (`uptime_stats`) |
| Backups | Runs by outcome, bytes added, stored size | Policies, repositories | Daily |
| Alerts | Raised, resolved, open, time to resolve | Types, servers, levels | Daily (new rollup) |
| Jobs | Runs by outcome, duration p50/p95 | Kinds | Hourly and daily (new rollup) |
| Vulnerabilities | Open by severity, KEV, overdue | Servers | Daily (new rollup) |
| Plugins | Every `chart` section's series | Plugin connection | As the plugin returns them, cached (§12) |
| External | Admin data sources (Prometheus range queries) | As defined | As the source allows |

The builder is a form, not a language: **metric** → **entities** (pick, by tag, or a dashboard variable) → **aggregate** (average, min, max, sum, p95, count; per entity or combined) → **group by** (entity, tag, server) → **range and resolution** (auto: about 300 points, the same as `/api/monitoring/history`). The query runs on the server; one request returns every series. An "Edit as JSON" view shows the stored query for people who prefer it.

### 4.14 Plugins

| Widget | Shows / does | Sizes | Config | Source | Refresh | Access |
|---|---|---|---|---|---|---|
| Plugin chart | Any `chart` section of an installed plugin (Authentik sign-ins, NetBird traffic, PBS datastore usage, WHMCS income and so on) | M–XL | Plugin, connection, chart, arguments | Cached plugin call (§12) | Poll at the plugin's interval (≥ 1 min) | Admin, or groups the admin allowed (§12.2) |
| Plugin facts | Any `facts` section (PBS node status, Mailcow status, Authentik system facts) | S–L | Plugin, connection, facts, items | Same | Same | Same |
| Plugin view | Any `view` section, drawn with the existing blocks (overview pages of Authentik, NetBird, PBS, WHMCS, Pangolin) | M–XL | Plugin, connection, view | Same | Same | Same; block actions stay admin-only |
| Plugin events | Recent events from a plugin's sources (failed backups in PBS, suspicious requests in Authentik, peers awaiting approval in NetBird) | M–L | Plugin, event types, levels | `/api/plugins/{id}/events` | Poll 1 min | Same |
| Plugin widget | A widget a plugin declares for dashboards (Plugin API 6, §12.3): a stat, chart, facts, list or view with a link to the plugin page | Per declaration | Per declaration | Same | Same | Same |

Plugin widgets that the existing plugins would declare in phase k:

| Plugin | Widgets |
|---|---|
| Authentik | Sign-ins and failures (chart), Users by type, Outposts by state, Certificates by expiry, Failed tasks, System facts |
| NetBird | Peers connected (stat), Peers by OS, Peers awaiting approval (list), Traffic 24 h, Service requests 24 h, Version |
| PBS | Datastore usage (meter per datastore), Last backup per guest, Failed jobs, Node CPU and IO wait, Subscription |
| WHMCS | Income by month, Tickets waiting (stat), Orders and tickets 30 days, Cron health |
| Mailcow | Status facts, Active fail2ban bans (stat), Mail storage (meter) |
| Pangolin | Sites online, Resources exposed, Recent changes, Protection state |
| Cloudflare | Token expiry (stat) |

## 5. Dashboard-wide controls

### 5.1 Time range

A dashboard has a time range (last 1 h, 6 h, 24 h, 7 d, 30 d, 90 d, 1 y, or from–to) shown in its toolbar. Every chart, history and digest widget follows it unless it is pinned to its own range. The range is in the URL (`#dashboard/ops?range=7d`), so a link shows the same view.

### 5.2 Variables

A dashboard may declare variables, as Grafana does, shown as pickers in its toolbar: **Server**, **Tag**, **Cluster**, **Namespace**, **Monitor tag**, **Plugin connection**, or a fixed list. Widgets choose "use variable" for their scope. One "Server overview" dashboard then serves every server. Choices are in the URL. A variable's options are only those the viewer can read.

### 5.3 Repeat for each

A widget or a whole section can **repeat for each** value of a variable or each member of a tag ("a Server card for every server tagged `prod`"). Repeats are laid out in a flow inside their section and capped at 48.

### 5.4 Wall mode and playlists

**Wall mode** shows a dashboard full screen with no app chrome and no hover-only content, keeps the screen awake (Screen Wake Lock), and uses the Wall density (§7.3). A **playlist** rotates through chosen dashboards every N seconds, with Pause and Next on the keyboard. Wall mode runs in a signed-in session; read-only display tokens for unattended screens are a review point (§15).

## 6. Layout and the grid engine

### 6.1 Model

Each widget has a position per **breakpoint**:

| Breakpoint | Dashboard width | Columns |
|---|---|---|
| `xl` | ≥ 1600 px | 12 (wider gaps; optional 16-column mode for wall screens) |
| `lg` | 1100–1599 px | 12 |
| `md` | 800–1099 px | 8 |
| `sm` | 560–799 px | 4 |
| `xs` | < 560 px | 1 (a single stack) |

The breakpoint is chosen by the width of the dashboard container, not the window, so it is right with the sidebar open or closed. A layout item is `{ id, x, y, w, h, hidden? }` in columns and rows. Rows are 2.5 rem, so they grow with the reading size and the layout never clips text at the largest size; a widget whose content does not fit scrolls inside itself, never the page.

Only `lg` is required. A breakpoint without its own layout is **derived**: scale `x` and `w` to the column count, keep the order by `(y, x)` and compact upward. Editing at a breakpoint saves its own layout, shown as a "Custom layout for tablet" chip with **Reset to automatic**. `xs` is a single column in reading order, which people can reorder and where they can hide widgets. That covers mobile (§11.3).

### 6.2 Behaviour

- **Snap:** positions and sizes always land on the grid. Drag shows a placeholder where the widget will land.
- **Collisions:** a dragged widget pushes others down. When it drops, the layout compacts upward (vertical gravity), as in react-grid-layout. A dashboard can turn compaction off for a free layout where gaps stay.
- **Lock:** a widget can be locked in place, and a whole dashboard can be locked against editing.
- **Undo:** every edit can be undone and redone (Ctrl+Z, Ctrl+Shift+Z) until the edit session ends. **Cancel** throws away the session; **Done** saves.
- **Add:** the widget picker is a searchable side panel grouped by the categories of §4, with each widget's description, sizes and whether the viewer can use it. A widget is added at the first free place that fits, or dragged from the panel.
- **Copy and move:** widgets can be duplicated, copied to another dashboard, and grouped (§4.1 Group).
- **Sections:** a Section heading can collapse the widgets under it.

### 6.3 Engine

A new grid engine in `web/src/components/grid/`: `GridLayout` (pure layout functions: place, move, resize, collide, compact, derive a breakpoint) and `Grid` (the React component with pointer events, keyboard and the placeholder). The layout functions are pure and unit-tested on their own.

The Boards grid is not reused as it is. It places tiles by flow order and spans, has one layout for every width and uses native HTML5 drag, which does not work on touch. Its good parts carry over: the jsonb store with `version` and the 409 response, the serialized save queue, the normalizer that clamps old data, the keyboard resize and move, the menu alternatives to drag, the error boundary per tile, and the container queries. Once the engine has shipped, Boards can switch to it in a separate MR. That is not part of this plan.

Pointer events (mouse, pen and touch) drive drag and resize, with a 6 px threshold so taps still open things and a long press to start a drag on touch. Drag and resize are always also available from the keyboard and from each widget's menu (§11.1), since Graphite allows no drag-only operation.

No library is added. react-grid-layout would save a few days but brings its own styling and a focus model that does not match Graphite (review point 3).

## 7. Look: themes, accent, density, backgrounds and widget style

All choices are stored with the dashboard (so a shared dashboard looks the same for everyone), except that each viewer may override the theme and density for themselves.

### 7.1 Theme

**Follow my preference** (default), **Graphite dark**, **Light**, or **High contrast**: the existing token sets of `graphite.css` and `evolution.css`, applied with `data-theme` and `data-contrast` on the dashboard's root element rather than the page. No new token set is invented.

### 7.2 Accent

The accent replaces cyan **inside the dashboard only**, for links, selection, focus and the first chart series. The header, sidebar and the rest of the app keep cyan. The choices are a fixed set, each with a dark, light and high-contrast value checked at build time for 4.5:1 text contrast and 3:1 against panels: **Signal cyan** (default), **Teal**, **Green**, **Blue**, **Violet**, **Amber**, **Orange** and **Rose**. The status colours never change, and an accent too close to a status colour (green and good, rose and bad) gets its own shade so the two stay distinct. Magenta stays the second series with its dash. There is no free colour picker, because it could not guarantee contrast (review point 2).

### 7.3 Density

**Comfortable** and **Compact** as everywhere in the app (`data-density`), plus **Wall**: larger metric values, titles in the title size, no row actions, wider gaps, for screens read from across a room.

### 7.4 Background

**Canvas** (default), a **tone** from the neutral ramp (canvas, panel or raised), or an **image** (uploaded, at most 4 MiB, stored as a dashboard asset and served from Core). An image always sits under a solid canvas-coloured scrim of at least 85 % opacity, and panels stay opaque, so text contrast is unchanged. There is no blur, glass or gradient, as Graphite rules out. Gaps between widgets are Narrow, Normal or Wide.

### 7.5 Widget style

| Option | Choices |
|---|---|
| Frame | Panel (default: 12 px, 1 px edge), Flush (no frame, for headings, clocks and shortcuts), Inset (8 px, divider edge) |
| Title | Shown, hidden (still the accessible name), custom text; an optional icon from lucide or the service icon pack |
| Emphasis | None, or **Highlight**: a 1 px accent edge and the accent on the title. Never a coloured fill or rail (Graphite's rule) |
| Accent | Inherit, or one of the accents in §7.2 |
| Text scale | −1 to +2 steps of the reading scale, inside the widget |
| Value style | For stats and meters: the metric style, or the large Wall style |
| Visibility | Hide on chosen breakpoints; hide when empty; hide unless a condition holds ("only when something is down") |

Custom CSS is not offered. Status pages accept sanitized CSS because they are public pages on another origin. A dashboard runs inside the authenticated app, so the risk is higher and nothing here needs it.

## 8. Data, live updates and performance

### 8.1 Widgets in code

Each widget type is registered once on the server and once in the web app.

- **Server** (`internal/modules/dashboards/widgets/<category>.go`): the type, its config schema (validated when a dashboard is saved), sizes, the access it needs (a role, a right, a resource kind), and one or more **data keys** derived from its config. A data key is a source plus normalized parameters, for example `uptime.monitors` or `monitoring.history?range=24h&ids=a,b`. A **resolver** reads each key.
- **Web** (`web/src/modules/dashboard/widgets/<category>/`): the component, its config form and its empty, loading, error and "Not available to you" states. Categories load as separate chunks, so a dashboard downloads only the code for the widgets it uses.

`GET /api/dashboards/widgets` returns the catalog for the viewer: each type with its schema, sizes and whether it is available, and the reason when it is not.

### 8.2 One request for the first paint

`POST /api/dashboards/{id}/data` takes the dashboard's visible widgets (and the range and variables), collects their data keys, **removes duplicates** (ten monitor cards share one `uptime.monitors` read; the Containers, Unhealthy containers and Top containers widgets share each server's container list), resolves the keys concurrently with a limit, and returns `{ keys: { <key>: { data, at, error? } }, widgets: { <id>: [keys] } }`.

Resolvers call the existing endpoints **in-process through the same authorizer**, the way `/api/ws` already serves requests: a synthetic request with the viewer's session goes through `authorize()`, `listRoutes` filtering and the handler. Every widget therefore has exactly the access the viewer has in the rest of the app. Composite resolvers (Verdict, Status grid, Certificates) are built from other keys.

Where a widget would otherwise need one call per entity, the plan adds a batched endpoint: `GET /api/uptime/beats?ids=`, `GET /api/uptime/stats?ids=&range=`, containers and web apps for many servers in one call (`GET /api/containers?environments=`, `GET /api/web-apps?environments=`), and container stats for a list. No widget makes N calls for N entities.

Widgets outside the viewport are resolved but rendered only when they scroll into view (IntersectionObserver); their data stays small because lists are capped by their row limit on the server.

### 8.3 One live stream

`GET /api/dashboards/{id}/stream` is a Server-Sent Events stream, one per open dashboard tab, sending `data` events `{ key, data, at }` only when a key's content changed (compared by hash), plus `heartbeat` every 25 s and `reload` when the dashboard itself was edited elsewhere.

Behind it is a **hub** in Core:

- The hub holds the set of keys that any open dashboard watches, each with its subscribers.
- It reads each key once per interval, whatever the number of viewers. Viewers share a read when they share a **permission fingerprint**: a hash of the role, rights and resource grants that affect that key, so two viewers with the same access see one read and a viewer with less access gets a separate one. In roles mode most keys have one fingerprint for everyone.
- Intervals come in tiers: 5 s (container stats, running jobs), 15 s (default; the instance's `refreshSeconds` when longer), 1 min, 5 min, 15 min and 1 h, as the catalog lists. Reads are single-flight and time-limited.
- The hub keeps a ring buffer of the last hour of stats for each container someone is watching, which feeds container sparklines and charts without a new table. It stops sampling a container five minutes after its last watcher leaves.
- When a tab is hidden, the browser closes the stream and reopens it on return with the keys' last `at`, so the hub sends only what changed.
- On a cluster of Core instances each instance runs its own hub for its own streams. That is acceptable because reads go to the database and agents, which already serve many clients.

Limits: 4 streams per user (as `/api/ws`), 500 keys per stream, and the stream closes after 12 hours so that sessions and access are re-checked. Revoking a session or changing a grant closes the affected streams.

The stream replaces the 41 separate `setInterval` loops for anything on a dashboard. The rest of the app is not changed by this plan.

### 8.4 Cache

The data endpoint and the hub share a cache keyed by (data key, permission fingerprint) with each key's tier as its time to live, so opening a dashboard that someone else is watching costs nothing. Plugin keys (§12) and external fetches (§8.5) have longer lives. The cache is in memory, capped at 64 MiB, least recently used first.

### 8.5 External data: feeds, weather, calendars and data sources

Feeds, ICS calendars, weather, release feeds and admin data sources are fetched **by Core**, never by the browser. That keeps third-party requests out of the session and lets results be cached for everyone. Each fetch uses the existing outbound guard (no private or loopback addresses unless the admin allows them, a 5 s timeout, 2 MiB limit, redirects re-checked) and an admin allowlist under Dashboard settings. Feeds and calendars are parsed on the server and returned as plain items; Markdown and feed HTML are sanitized with the status page sanitizer. Admins can turn external fetches off entirely.

Admin **data sources** (Prometheus or JSON over HTTP) store their credentials sealed like Alerter secrets. Widgets refer to a data source by ID and never see the credential. Each source lists the groups allowed to use it.

### 8.6 Budgets

| Measure | Budget |
|---|---|
| Requests to show a 60-widget dashboard | 1 for the dashboard, 1 for data, 1 stream; widget code from cache after the first visit |
| Time to first data on a LAN | < 1 s at 60 widgets with a warm cache |
| Data payload | Lists capped by the widget's limit; series downsampled to about 300 points; ≤ 1 MiB per data response |
| Hub reads | One per (key, fingerprint, interval), whatever the number of viewers |
| Browser | No layout shift after first data (widgets reserve their size); renders only visible widgets; charts drawn once per change |

A Go benchmark and a Playwright test with 120 widgets keep these budgets honest.

## 9. Sharing and permissions

### 9.1 Who owns a dashboard

| Kind | Owner | Who can see it | Who can edit it |
|---|---|---|---|
| **Personal** | A user | The owner, and people or groups it is shared with | The owner, and people or groups given edit |
| **Team** | A group (IAM group) | Members of the group | Members given edit by the group's dashboard editors; admins |
| **Organization** | WeManageIt | Everyone signed in | Admins |

Sharing levels are **view** and **edit**. Only the owner (or an admin) can share, delete or transfer a dashboard. Creating team dashboards needs edit rights given by an admin to that group; organization dashboards need an admin. Every create, share, edit, import and delete is audited (`dashboard.*`).

A viewer can **pin** any dashboard they can see to their own strip, set any of them as their default, and **duplicate** one to make it their own. A viewer's personal overrides (theme, density, collapsed sections, the open tab of a Group, ticks in a personal checklist) are stored per user, so they do not change the dashboard for others.

### 9.2 Data is always read as the viewer

A dashboard stores configuration, never data and never access. When Alice shares a dashboard with Bob, every widget reads as Bob:

- A list shows only what Bob can read; its count and totals are Bob's.
- A widget bound to one resource that Bob cannot read says "Not available to you", without the resource's name, which is shown only when the viewer can read it. The editor warns when sharing a dashboard whose bound resources some recipients cannot read.
- Actions use Bob's access and Bob's confirmations; a button Bob may not use is disabled with the reason.
- Notes, Markdown, bookmarks and service tiles are content the owner chose to share, so they are visible to everyone who can see the dashboard. The editor says this beside those widgets.

### 9.3 Filling the gaps in today's filtering

`/api/summary`, `/api/monitoring` (and its history and alerts), `/api/alerts` and `/api/uptime/overview` return every server's data to any signed-in user, even in resources mode. Dashboards make that easier to see, so phase b fixes the endpoints themselves: they filter by the viewer's server and uptime-monitor grants, and counts are computed over what the viewer can read. Roles mode is unchanged. The change has its own tests in the permission matrix. Because a read-only security audit is running in parallel, phase b checks its findings first and does not overlap a fix it proposes.

### 9.4 Quick actions and confirmations

Actions from widgets go through the normal endpoints, so roles, grants, separated duties, approvals and step-up sign-in all apply unchanged. Confirmations are proportional to risk:

| Risk | Examples | Confirmation |
|---|---|---|
| Read-only or reversible check | Check monitor now, refresh a sync plan, check for updates | None |
| Changes state, easy to reverse | Restart or start a container, pause a monitor, run a backup policy, wake a server, run a procedure with no destructive steps | A dialog naming the target and the effect; Enter confirms |
| Disruptive | Stop a stack, scale to zero, cordon a node, apply a GitOps plan, run a procedure marked destructive | A dialog with the plan or impact and typing the target's name |
| Destructive or irreversible | Remove a container, prune, restore, drain, delete | **Not offered as a quick action.** The widget links to the page where it is done |

## 10. Import, export and templates

### 10.1 JSON format

A dashboard exports as `wmi.dashboard/v1` JSON: name, description, theme, variables, widgets with config and style, layouts per breakpoint, and the referenced resources by ID **and** by name and kind. The format has a JSON Schema in `docs/schemas/dashboard.v1.json` and is documented in `docs/DASHBOARDS.md`. It never contains data, secrets, data source credentials or session details. Images are embedded as data URIs up to the asset limit. Export of a single widget is also possible (copy as JSON), and pasting widget JSON into a dashboard adds it.

### 10.2 Import

`POST /api/dashboards/import` validates the file against the schema and the widget catalog, then shows a **rebind** step for references that do not resolve on this instance: each is matched by name and kind where possible, otherwise the person picks a replacement or leaves the widget unbound. Unknown widget types (from a newer version, or a plugin not installed) are kept as placeholders that say what is missing. Older format versions are migrated on import.

Import also reads other dashboards' formats for services and bookmarks: **Homepage** `services.yaml` and `bookmarks.yaml`, **Dashy** `conf.yml` (sections, items, icons), **Homarr** board exports (apps and bookmarks), and **Heimdall** exported items. Their tiles become Services and Bookmarks widgets, and an app's URL is matched to a discovered container or monitor where possible so it gets a live state.

### 10.3 Templates

Templates are built from the same widgets, as JSON files in `internal/modules/dashboards/templates/` that go through the same import path. Admins can save any dashboard as an organization template.

| Template | Contents |
|---|---|
| **Operator home** | Today's Overview as widgets: Verdict, Estate summary, Needs attention, My approvals, Continue working, Servers |
| **Homelab** | Services (auto-filled), Bookmarks, Search, Clock and Weather, Servers with usage, Monitor list, Image updates, Backup overview |
| **Status wall** | Wall mode: Uptime overview, Monitor list, Incidents, Maintenance, Response times, Open alerts |
| **Server overview** | A Server variable; Server card, usage charts, disk space, containers, OS updates, alerts, backups and vulnerabilities for that server |
| **Containers** | Containers, Unhealthy containers, Top containers, Container stats, Stacks, Image updates |
| **Kubernetes** | A Cluster variable; cluster, capacity, metrics, workloads, nodes, Helm, GitOps |
| **Backups** | Every backup widget in §4.7 |
| **Security** | Vulnerabilities, Top findings, Patch plans, Certificates, Encryption, Sign-in security, Access reviews |
| **Automation** | Jobs, Job outcomes, Upcoming runs, Schedule health, Run buttons, Approvals |
| **Delivery** | Builds, Git repositories, GitOps syncs, Promotions, CI results, Deployed versions |
| **Identity and network** (with plugins) | Authentik, NetBird and Pangolin widgets |
| **Business** (with plugins) | WHMCS widgets, Mailcow status |
| **Blank** | Nothing |

New users get the organization's default dashboard, or Operator home when there is none. A first-run panel on an empty dashboard offers the templates.

## 11. Keyboard, accessibility and mobile

The target is WCAG 2.2 AA, reviewed in the Graphite matrix (1920, 1440, 1024, 390 and 320 px; dark, light and high contrast; compact; the largest text size).

### 11.1 Keyboard

| Where | Keys |
|---|---|
| Dashboard | `g d` opens the default dashboard; `[` and `]` previous and next dashboard; `/` focuses Search; `e` toggles Edit; `f` full screen; `t` focuses the time range; `?` lists the shortcuts |
| Service and bookmark hotkeys | A letter or digit chosen per entry opens it (Dashy's idea); shown on the tile; only when focus is not in a field |
| Widgets | Tab moves between widgets in reading order (`y`, then `x`, for the current breakpoint); each widget is a labelled region; its menu opens with the menu key or Shift+F10 |
| Edit mode | Focus a widget, press Space to pick it up; arrows move it a cell; Shift+arrows resize; Space drops; Escape cancels and puts it back. Each step is announced ("Servers, column 4, row 2, 6 by 6"). The menu has Move, Resize (with presets S/M/L/XL), Duplicate, Copy to, Remove, Lock |
| Wall mode | Space pauses the playlist; arrows go to the previous and next dashboard; Escape leaves |

### 11.2 Accessibility

- Every widget is a `section` with an accessible name (its title, also when the title is hidden), and its loading, empty, error and "Not available" states are written in words.
- State is an icon and words; colour never carries meaning alone (Graphite's rule), including in status grids and heat maps, which have a Show data table.
- Charts keep LineChart's summary label and Show data table; new chart types follow the same pattern.
- Live changes are not announced one by one. A widget whose state changes to bad announces it once through a polite live region, and Wall mode announces nothing.
- Reduced motion turns off placeholder and reflow animation; edits then move in steps.
- The layout never scrolls sideways at 320 px or at the largest text size.

### 11.3 Mobile

Below 560 px a dashboard is one column (`xs`), in reading order or the person's own order for that breakpoint, with hidden widgets left out. Widgets render their compact form (lists show fewer columns; charts move their legend into the table). The toolbar collapses into a menu; time range and variables open as a sheet. Edit mode works on touch (long press to drag, handles of 44 px) but suggests the reorder list, which is easier on a phone: a list of the widgets with Move up, Move down and Hide. Pull to refresh reloads the data. Phones can add a dashboard to the home screen as a link to `#dashboard/<slug>`.

## 12. Plugins

### 12.1 Pinning existing plugin sections (no plugin change)

Any `chart`, `facts` or `view` section of an installed plugin can be a widget (§4.14): the picker lists the sections from the plugin's manifest, with the connection and arguments. The data goes through a new **cached read**: `POST /api/dashboards/{id}/data` resolves plugin keys by calling the section's read handler once per (plugin, connection, handler, arguments) per interval (at least 1 minute, default 5) and caching the result. Handlers that the manifest marks as writes, file results or secret results are refused. Without the cache, every tile would cost a Deno start per viewer.

### 12.2 Who can see plugin data

Today only admins can call plugins. Dashboards keep that default. An admin can **publish** a plugin section or widget to groups (Dashboard settings → Plugin data), as is already done for container panels: the data becomes readable by those groups, and actions inside it stay admin-only. Publishing is audited. A plugin that declares `wmi` operations can only be published when the section's handler does not use them, because those calls run as the calling admin.

### 12.3 Plugin API 6: `contributes.widgets`

Plugins can declare dashboard widgets that are more compact than their page sections:

```json
"contributes": {
  "widgets": [{
    "id": "signins",
    "label": "Sign-ins",
    "description": "Sign-ins and failures per day",
    "type": "stat|chart|facts|list|view",
    "sizes": ["S", "M"],
    "source": "loginsChart",
    "args": {},
    "chart": "line", "x": "day", "series": [{"key": "logins", "label": "Sign-ins"}, {"key": "failed", "label": "Failed"}], "unit": "",
    "value": {"key": "logins", "reduce": "last", "unit": "", "delta": true},
    "items": [{"key": "version", "label": "Version"}],
    "refresh": "5m",
    "requires": "<capability>",
    "link": "overview"
  }]
}
```

The shapes reuse the existing section validators; `stat` adds `value`, and `list` reuses `table` columns. The source must be a read handler. Core lists them as contributions of kind `widget`, shows "Adds N dashboard widgets" in the install review, and draws them with the components in §4.13. The plugin repository then gets one MR per plugin declaring the widgets in §4.14.

## 13. Data model and API

### 13.1 Tables

Module `dashboards`, migrations in `module_migrations` under `wmi.dashboards.schema`, the same pattern as `webviews`. No triggers or partitions.

```sql
dashboards(
  id uuid primary key,
  owner_kind text check (owner_kind in ('user','group','organization')),
  owner_id uuid,                -- user or group; null for organization
  name text, slug text,         -- slug unique per owner
  description text, icon text,
  look jsonb,                   -- theme, accent, density, background, gaps
  variables jsonb, time_range text,
  widgets jsonb,                -- [{id, type, config, style}]
  layouts jsonb,                -- {lg:[{id,x,y,w,h,hidden,locked}], md:…, sm:…, xs:…}
  locked boolean, compact boolean,
  template text,                -- the template it came from, if any
  version int,                  -- optimistic concurrency, 409 on mismatch
  created_by uuid, created_at, updated_at
)
dashboard_shares(dashboard_id, principal_kind ('user','group'), principal_id, level ('view','edit'), created_by, created_at)
dashboard_user_state(user_id, dashboard_id, pinned bool, position int, overrides jsonb)  -- theme/density overrides, collapsed sections, personal checklist ticks
dashboard_preferences(user_id primary key, default_dashboard_id, start_page)
dashboard_assets(id, dashboard_id, kind, content_type, bytes, sha256, created_at)        -- background images and pictures
dashboard_sources(id, kind ('prometheus','json','feed','ics'), name, url, sealed_secret, groups uuid[], created_by)
dashboard_plugin_publications(plugin_id, section_or_widget, groups uuid[], published_by, published_at)
alert_daily, job_daily, vulnerability_daily   -- small rollups for history widgets (phase h)
```

Limits: 100 personal dashboards per user, 150 widgets per dashboard, 512 KiB of JSON per dashboard, 4 MiB per asset. Notes and checklists live in the widget's config and save with the dashboard's version; when two editors change the same dashboard the second save gets a 409, and the editor merges widget by widget (other widgets' changes are kept; the same widget asks which to keep).

### 13.2 API

All routes go in the API catalog (`spec.go`) with their access, so they appear in `docs/openapi.json` and the API Explorer.

| Method and path | What it does | Access |
|---|---|---|
| `GET /api/dashboards` | Dashboards the viewer can see, with pinned state and order | User |
| `POST /api/dashboards` | Create (blank, from a template, or a duplicate) | User; team and organization per §9.1 |
| `GET /api/dashboards/{id}` | One dashboard (by ID or `slug`) | View |
| `PUT /api/dashboards/{id}` | Save, with `version` | Edit |
| `DELETE /api/dashboards/{id}` | Delete | Owner or admin |
| `PUT /api/dashboards/order` | Order of the viewer's strip | User |
| `GET`/`PUT /api/dashboards/{id}/shares` | Shares | Owner or admin |
| `PUT /api/dashboards/{id}/state` | The viewer's pin and overrides | View |
| `GET`/`PUT /api/dashboards/preferences` | Default dashboard and start page | User |
| `GET /api/dashboards/{id}/export` | Export JSON | View |
| `POST /api/dashboards/import` | Import (ours, Homepage, Dashy, Homarr, Heimdall); `?dryRun=1` returns the rebind list | User |
| `GET /api/dashboards/templates` | Templates | User |
| `GET /api/dashboards/widgets` | Widget catalog for the viewer | User |
| `GET /api/dashboards/metrics` | Metric catalog for the viewer | User |
| `POST /api/dashboards/{id}/data` | Batched data for widgets | View |
| `POST /api/dashboards/query` | Run a metric query (also used by the editor's preview) | User; the query as the viewer |
| `GET /api/dashboards/{id}/stream` | SSE live stream | View |
| `POST`/`GET`/`DELETE /api/dashboards/{id}/assets` | Images | Edit |
| `GET /api/dashboard-icons?q=` | Search the icon pack | User |
| `GET`/`PUT /api/dashboards/settings` | Organization settings: default dashboard, allowlist, external fetches, limits | Admin |
| `GET`/`POST`/`PUT`/`DELETE /api/dashboards/sources` | Admin data sources | Admin |
| `GET`/`PUT /api/dashboards/plugin-publications` | Published plugin data | Admin |
| `GET /api/changes` | The change digest (§4.1) | User, filtered |
| `GET /api/me/recent`, `POST /api/me/recent` | Recents on the server | User |
| `GET /api/uptime/beats?ids=`, `GET /api/uptime/stats?ids=` | Batched uptime reads | User, filtered |
| `GET /api/containers?environments=`, `GET /api/web-apps?environments=` | Batched container and web UI reads | User, filtered |
| `GET /api/alerts/stats`, `GET /api/jobs/stats`, `GET /api/vulnerabilities/trend` | Rollups | As their modules |
| `GET /api/certificates/expiring` | Every certificate with its expiry | User; per source |
| `GET /api/system/instance` | Core uptime and database size | User; size admin |

MCP gets read tools for dashboards (list, get, export) so assistants can describe or build dashboards, and the CLI gets `wmi dashboards export|import`.

## 14. Phases

Each phase is its own MR from the latest main (or stacked on the previous one when it depends on it), with Go tests, Playwright tests (`npm run test:dashboard`), `docs/DASHBOARDS.md` updated, screenshots in the Graphite matrix, and a check in the running app with `TLS=off`.

| Phase | MR | Contents | Depends on |
|---|---|---|---|
| **a** | Foundation | The `dashboards` module and tables; CRUD, order, preferences; the Dashboard area and pages; the grid engine with breakpoints, keyboard and touch, undo, the widget picker; the widget registry and `POST /data` with dedupe; the start page setting; 14 first widgets: Estate summary, Needs attention, Verdict, Continue working (local recents), My approvals, Servers, Open alerts, Monitor list, Clock, Markdown, Notes, Bookmarks, Section heading, Group; templates Operator home and Blank | — |
| **b** | Live and scoped | The SSE stream and hub with tiers, fingerprints and the cache; container stats buffer; server-side recents; resource filtering for `/api/summary`, `/api/monitoring*`, `/api/alerts` and `/api/uptime/overview` (§9.3); the batched endpoints of §8.2 | a |
| **c** | Services and shortcuts | Service, Services, App launcher, Search, Web view, Web views board, Discovered web UIs, Dashboard links, Page links; auto-fill from discovery, boards, routes, Pangolin and monitors; the icon pack and `/api/dashboard-icons`; hotkeys; import of Homepage, Dashy, Homarr and Heimdall services and bookmarks; template Homelab | b |
| **d** | Infrastructure and containers | Every widget in §4.2, §4.3 and §4.4 not yet built; templates Server overview, Containers and Kubernetes; the Server and Cluster variables (variables engine and Repeat for each) | b |
| **e** | Status, alerts and calendar | §4.5 and §4.6 (Alert history waits for h), Calendar, Countdown, On-call note; template Status wall | b |
| **f** | Backups and security | §4.7 and §4.8 (Vulnerability trend waits for h); `/api/certificates/expiring`; templates Backups and Security | b |
| **g** | Automation, delivery and quick actions | §4.9 and §4.10; the Run button with its input form and live output; Quick actions with the confirmations of §9.4; templates Automation and Delivery | b |
| **h** | Charts and the query builder | Metric chart, Stat, Meter, Table, Status grid, Heat map, Top list, API value; the metric catalog and `POST /query`; `Sparkline`, `Meter`, `HeatStrip`, `StatusGrid` components; annotations; the daily rollups and their history widgets (Alert history, Noisiest sources, Job outcomes, Vulnerability trend) | b |
| **i** | Look | Themes, accents, Wall density, backgrounds and assets, gaps, widget style options, per-viewer overrides; Wall mode and playlists | a |
| **j** | Sharing, teams, templates and JSON | Shares, team and organization dashboards, pinning, duplicate; export and import of `wmi.dashboard/v1` with rebind; the JSON Schema; admin templates; MCP and CLI | a |
| **k** | Plugins | Pinning plugin sections with the cached read; publishing plugin data to groups; Plugin events; Plugin API 6 `contributes.widgets` in Core; then one MR per plugin in the plugin repository (Authentik, NetBird, PBS, WHMCS, Mailcow, Pangolin, Cloudflare); templates Identity and network, Business | b, h |
| **l** | External data | Weather, Feed, Releases feed, ICS in Calendar, External JSON and admin data sources, Image, Checklist; the allowlist and outbound guard settings; What changed digest and `/api/changes` | b |

Phases c to l only need a and b, so after b several can run in parallel sessions as long as they do not touch the same files: each category of widgets has its own directory on both sides, and the registry is the one shared file (append-only).

## 15. Review points

**Decisions (approved 2026-10-20).**

1. Dashboard is a new first area. Overview stays the start page until each user switches.
2. Accents and background images are allowed, inside dashboards only.
3. The custom grid engine is approved.
4. Plugin data reaches non-admins only when an admin publishes it to groups.
5. Bundle dashboard-icons (Apache-2.0) and simple-icons (CC0), with their licence notices.
6. External fetches (weather, feeds, ICS, data sources) are **off by default**. An admin enables them per instance with an allowlist. Fetching is SSRF-safe: resolve, then connect to the checked address; block private, loopback, link-local and metadata addresses; refuse redirects to them. It reuses the Web views probe guard.
7. Display tokens are left out.
8. Container history stays in memory for one hour.
9. Phase b builds on the security workstream for resource-mode filtering (sec-11) rather than duplicating it. It uses that workstream's filtering helpers once they have merged, and until then does not change the behaviour of `/api/summary`, `/api/monitoring`, `/api/alerts` or `/api/uptime/overview`.

The questions as they were put for review:

1. **Area and start page.** A tenth area named Dashboard, placed first; Overview stays and becomes a template too. New installs keep Overview as the start page until a user or admin chooses Dashboard. The alternative is to make Dashboard the start page for everyone straight away.
2. **Accent and backgrounds bend Graphite slightly.** Graphite fixes cyan and forbids decoration. This design allows a fixed set of contrast-checked accents inside dashboards only and background images under an 85 % scrim, and keeps every other rule (no glow, glass, gradient, coloured rails or colour-only state). No free colour picker and no custom CSS.
3. **A custom grid engine rather than react-grid-layout.** About the same algorithm, no dependency, and keyboard and touch built to Graphite's rules. Boards moves to it later, separately.
4. **Plugin data for non-admins** needs an admin to publish it per group (§12.2). The alternative, a new resource kind `plugin` with read grants, is larger and can follow if publishing is not enough.
5. **Icon pack.** Bundle a curated set of service icons from *dashboard-icons* (Apache-2.0) and *simple-icons* (CC0), served by Core, with no CDN and no call home; plus uploads and favicons from the probe. Brand icons are trademarks; using them to label a link to that service is normal practice in Homarr, Homepage and Dashy.
6. **External fetches from Core** (feeds, weather, ICS, data sources): on by default with the outbound guard and an allowlist that starts with Open-Meteo, or off by default?
7. **Unattended screens.** Wall mode needs a signed-in session. Read-only display tokens bound to one dashboard (and to the access of the person who made them) would suit TVs, but they are a new kind of credential, so they are left out of this plan unless asked for.
8. **Container history** is kept in memory for an hour while someone watches. A stored `container_metrics` table, sampled by agents, could follow if people want container charts over days.
9. **Phase b changes four existing endpoints** to filter by resource grants in resources mode. That is a behaviour change for people in resources mode who today see everything there; it is the correct behaviour, but it should be called out in the release notes.
