# Host/server monitoring

**Infrastructure → Monitoring** shows CPU, memory and disk usage for agent-managed servers. It includes multi-server history charts and per-server warning/critical thresholds. Source product names identify requirements; this is not Komodo wire compatibility.

Core's own health (requests, executions, agents, workers, backups, its database pool and runtime) is exported for Prometheus; see [Prometheus metrics](METRICS.md).

Not to be confused with [Status](STATUS.md), the uptime monitoring workspace, which checks whether services (websites, ports, databases, containers and more) answer, and keeps their uptime history.

## What is collected

Core asks each agent-managed server for one sample per collection interval. The agent reads its own Linux host:

- **CPU**: aggregate busy time from `/proc/stat`, measured over 0.5 seconds, as a percentage of all cores. iowait counts as idle.
- **Memory**: `MemTotal − MemAvailable` from `/proc/meminfo`, falling back to free + buffers + cache on kernels without `MemAvailable`.
- **Disk**: real filesystems from `/proc/mounts` (ext2/3/4, XFS, Btrfs, ZFS, F2FS, FAT/exFAT, NTFS, ReiserFS, JFS, bcachefs), one mount per device. Used and usable space match `df` (reserved blocks excluded). The aggregate is the sum across those filesystems. Mounts hidden by the systemd unit's sandboxing, such as `/home` under `ProtectHome=true`, are skipped.

These are aggregate counters, so collection does not need host management or `-host-root`. Direct socket and remote TLS environments are listed as "Agent required": the Docker API does not report host CPU, memory or filesystem usage, and Core usually runs in a container. Older agents report "Upgrade this server's agent to collect metrics".

For disk health, arrays, sensors, services and updates, see [Host health](HOST-HEALTH.md).

## Collection, history and retention

- Core polls all agent environments, eight at a time, with a 20-second limit per server. Offline or failing servers keep their last sample, and the collection error is shown on their card.
- Administrators set the **collection interval** (15–3600 seconds, default 60) and **history retention** (1–365 days, default 30) under **Monitoring → Collection and Retention**. Expired samples and resolved alerts are pruned hourly. Changes are recorded in Activity.
- History charts cover 1 hour, 6 hours, 24 hours, 7 days or 30 days. Samples are averaged into about 300 buckets per range: 1, 2, 5, 30 or 120 minutes. Missing buckets break the line instead of bridging the gap. Charts use the same 0–100% scale for every server and show up to eight servers in name order, each in a fixed color. Every chart has a legend, a crosshair tooltip listing every server, and a table view. Every server, including those beyond eight, is listed in the cards below the charts.
- Storage is one row per server per sample. At the default interval, 30 days is about 43,000 rows per server.

## Thresholds and alerts

Each server has warning and critical percentages for CPU, memory and disk. The defaults are CPU 80/95, memory 85/95 and disk 80/90. Administrators change them with **Edit Thresholds** on the server's card. Warnings must be below critical levels, and changes are audited.

Core evaluates every new sample in the same transaction that stores it:

- Crossing a threshold opens an alert recording the level, value and threshold.
- Moving between warning and critical resolves the previous alert and opens one at the new level.
- Falling below the warning level resolves the alert. Each server has at most one active alert per resource.
- Alerts are evaluated on single samples. There is no smoothing or minimum duration, so a short spike opens and resolves an alert within one interval.

Active alerts appear at the top of Monitoring and on each server's card. `GET /api/monitoring/alerts` lists active alerts and recent history. Threshold alerts are also recorded as **Server CPU usage**, **Server memory usage** and **Server disk usage** alerts, which [Alerters](ALERTS.md) deliver to Slack, Discord, Telegram, ntfy, Gotify, Apprise, email or webhooks.

## Infrastructure Overview

**Infrastructure → Overview** is the first page of the Infrastructure workspace. It brings these Servers together with what needs attention:

- **Summary counts:** Servers online and offline, alerts firing (with how many are critical), warnings, waiting image updates and failed deployments.
- **Needs Attention:** critical first, then newest; the first 12 show, and **Show All** lists the rest. It lists open Server, container, Stack, Kubernetes and Swarm alerts, threshold breaches, offline agents, waiting image updates and Stacks whose latest deployment in the last 24 hours failed. Each item links to the page that handles it, and to its incident when one is open. A source that cannot be read is named as not checked; the rest still shows.
- **Servers:** one card per Server, with its health, agent online or offline, when it last reported, and live CPU, memory and disk against its thresholds. Each card opens the [Server's page](HOSTS.md#server-pages); administrators also get **Edit Thresholds**, which opens Monitoring. **All**, **Needs Attention** and **Offline** filter the cards. Kubernetes clusters and directly connected engines are listed without usage, since host metrics need an agent-managed Server.

Everyone sees only the Servers, Stacks and Swarms they may read. Counts include only those.

### Live usage

While anyone has the overview open, the active Core samples standard agents every 10 seconds, on top of the collection interval. These live samples replace each Server's latest value only. History, retention and threshold alerts stay on the collection interval, so the page adds no rows and opens no alerts. Asynchronous servers still report at check-in. The page polls `GET /api/infrastructure/overview` every 5 seconds while the tab is visible, and its header shows **Live** with how fresh the data is (**Live paused · retrying** when a refresh fails). Each poll keeps live sampling on for 30 seconds, through `monitoring_settings.live_until`, so it also works when another Core replica serves the page.

## In the desktop app

The desktop app's Monitoring page is the browser's: the range, the alerts, the three charts (or their tables), the Server cards with **Edit Thresholds**, and **Collection and Retention** for administrators.

## Roles

Every signed-in role can view monitoring, history and alerts. Only administrators change collection settings or thresholds.

## API

See the [OpenAPI contract](openapi.json):

- `GET /api/monitoring`: latest sample, thresholds, active alerts and collection status per environment.
- `GET /api/infrastructure/overview`: Servers with live usage and agent connection, what needs attention, and counts (see Infrastructure Overview).
- `GET /api/monitoring/history?range=24h`: bucketed CPU, memory and disk percentages per server.
- `GET /api/monitoring/alerts`: active alerts first, then recent resolved alerts (200 at most).
- `GET`/`PUT /api/monitoring/settings`: `{"intervalSeconds": 60, "retentionDays": 30}` (PUT admin).
- `PUT /api/monitoring/{id}/thresholds`: six percentages (admin).

## Verification

`internal/hoststats` tests cover `/proc/stat`, `/proc/meminfo` (with and without `MemAvailable`) and `/proc/mounts` parsing, including octal escapes, device de-duplication, filesystem filtering, skipped inaccessible mounts and cancellation. `internal/agent` tests fetch a real sample over the signed agent transport. `internal/modules/monitoring` PostgreSQL tests cover collection with offline and older agents, rejection of invalid samples, threshold validation, alert open/escalate/resolve, overview and history buckets, settings validation, pruning, audit records and environment deletion cascade. `web/tests/monitoring.mjs` (`npm run test:monitoring`) checks the real settings API. It drives charts, cards and threshold editing with Playwright fixtures standing in for agent data.

Live acceptance (`MON-LIVE`) still requires real Linux agents under load. Compare readings with `top`, `free` and `df`, confirm collection keeps running across agent restarts and Core restarts, and confirm long-term retention and pruning.
