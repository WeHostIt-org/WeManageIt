# Status: uptime monitoring and public status pages

> **Status:** Built (v1.18.0 to v1.18.5, merged in !116, !124, !126 and !134), and Web Push later ([push notifications](../NOTIFICATIONS.md#push-notifications)). User docs: [Status](../STATUS.md), [Status pages](../STATUS-PAGES.md).

Status: design, for review before the build. Built in phases (see [Phases](#13-phases)), each phase its own merge request.

**Goal.** Replace a separate Uptime Kuma with a built-in **Status** workspace in Core. It checks services from Core and from agents, notifies through the existing Alerters, and publishes status pages. Pages are public, styled per page and served on any number of custom domains with automatic certificates. Every Uptime Kuma feature is either built or explicitly mapped (the [checklist](#2-uptime-kuma-feature-checklist)). Nothing is skipped silently.

Three rules shape the whole design:

1. **A page visitor's browser never gets the authority of a WeManageIt session.** Status pages run no user script. They are served from an isolated origin, or as an opaque origin with `Content-Security-Policy: sandbox`. User HTML and CSS are sanitized on the server.
2. **Nothing is reported down because of WeManageIt's own trouble.** Agents verify failures from other vantage points. When Core is the one in trouble, people hear that instead.
3. **Reuse before adding.** This means the alert store, Alerters and deliveries ([ALERTS.md](../ALERTS.md)), the agent channel ([AGENT-SETUP.md](../AGENT-SETUP.md)), the certificates module with ACME and the local authority ([encryption-in-transit.md](encryption-in-transit.md)), the Docker engine adapter, the shared Monaco editor, the Graphite components and the API catalog.

## 1. Where it fits

### A new workspace area: Status

The header switcher gets a ninth area, **Status** ("Uptime, status pages and incidents"), owned in `web/src/lib/workspaces.ts` like Websites and Web views. Its pages:

| Page | What it is | Who sees it |
|---|---|---|
| **Status overview** | Every monitor's state and uptime, open incidents, upcoming maintenance, the vantage points' health, and a "needs attention" list | Everyone |
| **Monitors** | The monitor list (search, filters by state, type and tag, bulk pause, resume and delete) and the linkable monitor page `#monitor/<id>/<tab>`. The monitor page has Overview (uptime, response chart, beats, certificate and events), Checks (each vantage point's latest result), Settings and History | Everyone (read). Changes need operator or admin, see [Permissions](#11-permissions) |
| **Status pages** | Pages, their monitors and groups, domains, and the **Design** editor with live preview | Everyone (read); page editors |
| **Incidents** | Incidents with their timeline of updates and affected monitors and pages | Everyone (read); operators |
| **Maintenance** | One-off and recurring windows | Everyone (read); operators |
| **Vantage points** | Core and the agents that run or verify checks, their freshness and agreement, and the Core-down watchers | Everyone (read); admins |
| **Docker sockets** | Docker hosts outside WeManageIt, reached read-only through a socket proxy | Admins |
| **Uptime import** | Import from Uptime Kuma | Admins |
| **Status settings** | Retention, defaults, the canary targets, the dead-man's switch and the status page base domain | Admins |

Notification destinations stay where they are, under **Alerts → Alerters** in Overview. The Status area links there, and each monitor picks its Alerters in place (see §6).

### Relation to Monitoring and Alerts

| | [Monitoring](../MONITORING.md) (Infrastructure) | [Alerts](../ALERTS.md) (Overview) | **Status** (new) |
|---|---|---|---|
| Question it answers | How busy are my servers? | What is wrong right now, and who is told? | Can my users reach my services, and what do I tell them? |
| Data | CPU, memory and disk samples per agent server | Alerts, Alerters, deliveries, inbox | Monitors, heartbeats, uptime statistics, incidents, maintenance, status pages |
| Source | Agent `stats` task | Monitoring, the infrastructure poller, backups, plugins and **Status** | Checks run by Core and agents, and push |
| Audience | Operators | Operators | Operators, and the public through status pages |

Status **raises alerts through the alerts module**. Each monitor's state change is an alert of the new type `uptime_monitor` (key `uptime:<monitor>`), so the alert history, the inbox, the deliveries list, retries with backoff and every Alerter kind work unchanged. It adds three more types: `uptime_certificate` (certificate or domain expiry), `uptime_path` ("WeManageIt cannot reach it, but an agent confirms it is up") and `uptime_core` (Core's network is degraded, or Core is unreachable from agents). The infrastructure poller's container and stack alerts stay: they are automatic and need no setup. Container and stack *monitors* are the deliberate, configured version, with retries, history, uptime and public display. MONITORING.md gets a "Not to be confused with" note pointing here, and the reverse.

## 2. Uptime Kuma feature checklist

Uptime Kuma was studied at its current `master` (2.x): `server/model/monitor.js` (fields and retry logic), `server/monitor-types/*` (27 checkers), `server/notification.js` (116 providers), status pages, maintenance, badges, the API, import and settings. Every row below has a phase and how it is done here. **Native** means built into Core. **Agent** means it is run by an agent because it needs the host. A phase letter refers to §13.

### 2.1 Monitor types

| Uptime Kuma type | Here | Phase | How |
|---|---|---|---|
| HTTP(s) | Native | a | `net/http` with its own transport per monitor (see §2.2) |
| HTTP(s) – Keyword (with invert) | Native | a | Searches the body, capped at 1 MiB, case-sensitive like Kuma |
| HTTP(s) – JSON query (JSONata, with operators `==` `!=` `<` `<=` `>` `>=` `contains` …) | Native | a | JSONata expressions run in goja (already a dependency) with jsonata-js bundled (MIT), a 1 s interrupt and the operator comparison. Imported Kuma expressions run unchanged |
| TCP port | Native | a | Dial, with optional TLS and expected TLS alert |
| Ping (count, packet size, per-request timeout, numeric) | Native | a | ICMP through `golang.org/x/net/icmp`: unprivileged datagram sockets on Linux (`net.ipv4.ping_group_range`, the container default), raw sockets with `CAP_NET_RAW`. A clear error says which one is missing |
| DNS (resolver, record type, port, conditions) | Native | a | `x/net/dns/dnsmessage` over UDP, falling back to TCP. Record types A, AAAA, CAA, CNAME, MX, NS, PTR, SOA, SRV and TXT. Conditions use Kuma's builder (record contains, equals, starts and ends with) |
| Push | Native | a | `GET`/`POST /api/push/<token>?status=up&msg=&ping=`, the same path and parameters as Kuma, so existing push clients only change their host. "No push within the interval" means down |
| Docker container | Native | a, f | Through the engine adapter: any WeManageIt environment (socket, TLS or agent) picked from a list, or a [socket proxy](#9-docker-socket-proxy) host |
| gRPC(s) – Keyword | Native | a | gRPC over `x/net/http2` with no gRPC library. Two modes: the standard health service (`grpc.health.v1.Health/Check`, encoded by hand) and a unary call with the request body given as protobuf JSON, encoded through the server's reflection service, or raw base64. Keyword match on the decoded response. Kuma's protobuf text definition is imported as the method plus body |
| PostgreSQL, MySQL/MariaDB, Microsoft SQL Server, Oracle | Native | a | pgx, go-sql-driver/mysql, go-mssqldb and go-ora, all already dependencies. Connect, then run the optional query |
| MongoDB | Native | a | The official Go driver (`go.mongodb.org/mongo-driver/v2`), a new dependency (MongoDB's SCRAM and TLS are not worth reimplementing). Runs `ping`, or the given command with an expected value |
| Redis | Native | a | A small RESP client: TLS, AUTH, ACL user and `PING`. No dependency |
| SMTP (security none, STARTTLS, TLS) | Native | a | Banner, EHLO and STARTTLS, with go-smtp's client |
| RADIUS | Native | a | Access-Request per RFC 2865 (PAP), with the called and calling station IDs. Accept means up; Reject means up when "reject is OK" is ticked, else down. A small hand-written encoder |
| Kafka producer (brokers, topic, SSL, SASL, auto-create) | Native | a | franz-go (a dependency) produces the message |
| MQTT (topic, expected message, check type keyword or JSON query, WebSocket path) | Native | a | paho (a dependency) |
| RabbitMQ (nodes, credentials) | Native | a | The management API's `/api/health/checks/alarms` on each node, as Kuma does |
| SNMP (v1, v2c, v3; OID, JSON-path operators, expected value) | Native | a (v1/v2c), a (v3) | GET through asn1-ber (a dependency). v3 USM (MD5/SHA authentication, DES/AES privacy) is written for this and tested against RFC 3414 vectors |
| NTP (stratum, offset and root-dispersion thresholds) | Native | a | One SNTP query |
| SFTP (path, password or key) | Native | a | `x/crypto/ssh` plus a minimal SFTP `stat` (protocol version 3) |
| SIP OPTIONS | Native | a | UDP, TCP or TLS OPTIONS. A 2xx answer means up |
| Steam game server | Native | a | A2S_INFO over UDP, with the challenge |
| GameDig (300+ games) | Native, sandboxed | a | The GameDig npm package in Deno (already shipped for plugins and Actions), with `--allow-net` limited to the one host and port, no file or environment access, and a 15 s limit. Runs on Core, or on an agent with `-uptime` |
| Real browser (Chromium, screenshot, remote browser) | Native | a | Chrome DevTools Protocol over WebSocket (coder/websocket, a dependency): a local Chromium (`UPTIME_CHROMIUM`) or a **remote browser** URL (browserless and the like, as in Kuma). It navigates, waits for load, checks the status and keyword, and keeps a JPEG screenshot (≤ 200 KiB, the last per monitor). At most two at a time |
| WebSocket upgrade (subprotocol, ignore Sec-WebSocket-Accept) | Native | a | coder/websocket |
| Tailscale ping | Agent | g | `tailscale ping` on an agent with `-uptime` |
| System service (systemd, Windows service) | Agent | g | `systemctl is-active` or `sc query` on the chosen agent |
| PM2 process | Agent | g | `pm2 jlist` on the chosen agent |
| Globalping (probes worldwide) | Native | a | The Globalping REST API (`api.globalping.io`, optional token): measurement from chosen locations |
| Group | Native | a | Up when every child is up; nested groups; children's maintenance and pause respected |
| Manual | Native | a | State set by hand, with a note |
| *(1.x)* HTTP JSON query by JSONPath | Imported | h | Converted to JSONata |
| **WeManageIt resources** (not in Kuma) | Native | a | Picked from lists, never typed (§8): container, Compose stack, server or agent, Kubernetes workload (ready replicas), Swarm service, web app or route (from Web views discovery: published ports, Traefik, Caddy, Homepage and Pangolin) |

### 2.2 Monitor settings

| Kuma field(s) | Here | Phase |
|---|---|---|
| name, description, parent (group), tags with values and colours | Yes. Tags are shared with Status pages and filters | a |
| interval (20 s–24 h), retryInterval, timeout, maxretries | Yes. Interval 20 s–24 h (push 20 s–30 d), timeout up to 80 % of the interval (Kuma's rule) | a |
| resendInterval (re-notify every N down beats) | Yes, through `alerts.Notify` | b |
| upsideDown | Yes | a |
| accepted_statuscodes (`200-299` ranges and single codes) | Yes | a |
| method, body, body encoding (JSON, form, XML, raw), headers | Yes. Headers and body are sealed in the vault | a |
| maxredirects, ignoreTls, ipFamily (v4/v6/auto), cacheBust, expectedTlsAlert | Yes | a |
| authMethod: basic, NTLM (domain, workstation), OAuth2 client credentials (token URL, scopes, audience, auth method), bearer, mTLS (client cert, key, CA) | Yes. NTLM through go-ntlmssp (already indirect), OAuth2 through `x/oauth2`. Secrets are sealed | a |
| proxyId (HTTP, HTTPS, SOCKS4, SOCKS5, SOCKS5h; auth; default proxy; apply to all) | Yes: **proxies** are a Status resource, with SOCKS through `x/net/proxy` and HTTP CONNECT | a |
| expiryNotification (certificate, with days settings 7/14/21 by default) | Yes. Days are configurable, and the chain is checked (intermediate expiry too) | a/b |
| domainExpiryNotification | Yes, through RDAP (IANA bootstrap, cached daily). TLDs without RDAP are shown as unknown | a/b |
| saveResponse, saveErrorResponse, responseMaxLength | Yes. The last body, ≤ 64 KiB, sealed. Shown to people with write on the monitor | a |
| conditions (DNS, SNMP) | Yes | a |
| notificationIDList | Yes: the monitor's **Alerters** (§6) | b |
| weight (display order) | Yes: ordering in groups and pages | a |
| active / forceInactive (pause) | Yes: pause and resume, bulk too | a |
| retryOnlyOnStatusCodeFailure | Yes | a |
| screenshot, remote_browser, screenshot_delay | Yes (real browser) | a |
| Kuma has no vantage points | **New**: vantage (Core, agents, both), quorum, and the agents to use (§7) | g |
| Kuma has no infrastructure links | **New**: the WeManageIt resource behind a monitor, which links both ways (§8) | a |

### 2.3 Everything else

| Uptime Kuma feature | Here | Phase |
|---|---|---|
| Up/down/pending/maintenance states, retries to pending, important beats | Yes, the same state machine (§4.3) | a |
| Dashboard: list with search and filters, uptime 24 h/30 d/1 y, average response, certificate info, beat bar, events table, response chart with ranges, clear events and heartbeats, clone | Yes: Status overview, Monitors and the monitor page | a |
| Statistics in minutely, hourly and daily tables (2.x) | Yes (§4.4) | a |
| Data retention (keepDataPeriodDays), clear statistics | Yes | a |
| Maintenance: manual, single window, recurring interval, recurring weekdays, recurring day of month, cron with duration; timezone; affects monitors and status pages | Yes (§4.5). The existing `MaintenanceWindows` component is extended | a |
| Notifications: 116 providers, default enabled, apply on all existing monitors, test | Yes, through Alerters: native kinds, Apprise and template presets. Every provider is mapped in [Appendix A](#appendix-a-notification-providers) | b |
| Status pages: slug, title, description, footer, logo, theme (light, dark, auto), show tags, show powered by, show certificate expiry, groups of monitors, clickable URLs, auto-refresh interval, custom CSS, Google Analytics | Yes. Analytics are limited to provider IDs: Google, Umami, Plausible and Matomo snippets are generated by Core with their origins allowed in the CSP. Pasted code is never accepted (§5.4) | c |
| Status page incident (one pinned, styles info/warning/danger/primary/light/dark) | Yes, as full incidents with an update timeline, affected monitors and Kuma's styles (§4.6) | c |
| Maintenance shown on pages | Yes | c |
| Custom domain names per status page | Yes, unlimited, with DNS checks and automatic certificates (§5.5) | d |
| Search-engine visibility (noindex) | Yes, per page | c |
| Status page JSON (`/api/status-page/<slug>`, `/api/status-page/heartbeat/<slug>`) | Yes, the same paths and shape | c |
| RSS feed of a status page | Yes: RSS and Atom | c |
| Badges: status, uptime, ping, avg-response, cert-exp, response; label, colours, style, suffix, prefix | Yes, the same `/api/badge/<id>/<kind>` paths and parameters, rendered as SVG in Go. Only for monitors on a published page, as in Kuma | c |
| Prometheus `/metrics` with API keys | Yes: `GET /api/uptime/metrics` with a WeManageIt API key (bearer or basic), the same metric names (`monitor_status`, `monitor_response_time`, `monitor_cert_days_remaining`, `monitor_cert_is_valid`) | b |
| API keys | WeManageIt API keys (existing) | — |
| Docker hosts (socket or TCP) | Environments, plus [socket proxies](#9-docker-socket-proxy) | a, f |
| Remote browsers | Yes (real browser) | a |
| Proxies | Yes | a |
| Settings: primary base URL, TLS expiry days, Chrome executable, Steam API key, trust proxy, NSCD, entry page | Base URL is Core's public URL. TLS days and Chromium are Status settings. Steam's API key is only needed for Kuma's "Steam Web API" mode, also supported. Trusting proxies is Core's existing `X-Forwarded-*` rules. NSCD does not apply (Go resolver). The entry page is the Status landing | a |
| 2FA, users, multi-user | WeManageIt accounts, MFA, roles and permissions (stronger than Kuma's single user) | — |
| Backup export/import JSON (1.x) | Import (§10). Export: WeManageIt's own database backups and `GET /api/uptime/export` (Kuma-shaped JSON) | h |
| Socket.IO live API | Not exposed. WeManageIt's REST API, OpenAPI and generated clients replace it. Import reads Kuma's | h |
| Languages (i18n) | Not planned here: the WeManageIt UI is English-only. Status page *content* is whatever the page author writes | — |

## 3. Data model

One module, `internal/modules/uptime`, with versioned migrations like every other module (advisory transaction lock, `module_migrations`). Checkers live in `internal/probe` with no server dependencies, so Core and the agent share them (as `internal/hoststats` is shared). There are no triggers, functions, views or partitioned tables, because Core's database snapshots refuse them ([BACKUPS.md](../BACKUPS.md)).

```
uptime_monitors      id uuid, name, type, parent_id → uptime_monitors (group), description,
                     config jsonb (non-secret settings), secrets text (vault-sealed JSON: headers, body,
                     passwords, tokens, connection strings, client keys), interval_s, retry_interval_s,
                     timeout_ms, max_retries, resend_every, upside_down, active, weight,
                     resource jsonb (the WeManageIt resource: kind + ids), proxy_id, vantage jsonb,
                     push_token_digest (SHA-256; the token is shown once and can be rotated),
                     alerters uuid[], created_by, version, created_at, updated_at
uptime_state         monitor_id PK → monitors ON DELETE CASCADE, status (up|down|pending|maintenance|paused|unknown),
                     retries, down_count, last_check, next_check, last_change, last_latency_ms, last_message,
                     cert jsonb (issuer, subject, notAfter, chain), domain_expiry, last_response (sealed)
uptime_beats         monitor_id, at timestamptz, status smallint, latency_ms int, message text, vantage text
                     ('core' or agent id), important bool, verified jsonb — BRIN(at), btree(monitor_id, at DESC)
uptime_stat_minute   monitor_id, bucket, up, down, maintenance, pending, latency_sum/min/max, n — 24 h
uptime_stat_hour     same, 90 days
uptime_stat_day      same, 5 years (configurable)
uptime_tags          id, name unique, color          uptime_monitor_tags  monitor_id, tag_id, value
uptime_proxies       id, protocol, host, port, auth (sealed), is_default
uptime_maintenance   id, title, description, strategy, active, timezone, starts, ends, weekdays int[],
                     days_of_month int[], interval_days, cron, duration_minutes, monitor_ids uuid[], page_ids uuid[]
uptime_incidents     id, title, style, state (investigating|identified|monitoring|resolved), pinned,
                     monitor_ids, page_ids, started_at, resolved_at, created_by
uptime_incident_updates  id, incident_id, state, body (Markdown, rendered safely), at, author
uptime_pages         id, slug unique, title, description, footer, logo (asset id), theme, published,
                     options jsonb (show tags, powered by, certificate expiry, refresh seconds, noindex, analytics),
                     design_version → uptime_page_designs, version
uptime_page_groups   id, page_id, name, position;  uptime_page_monitors  group_id, monitor_id, position,
                     display_name, show_url
uptime_page_designs  id, page_id, version, template text, css text, base_theme, author, created_at  (history)
uptime_page_drafts   page_id PK, template, css, base_theme, based_on, updated_by, updated_at
uptime_assets        id, page_id, content_type, bytes (≤ 1 MiB; images and fonts only, sniffed), sha256
uptime_domains       id, page_id, hostname unique (lower-case, IDNA), token, state (pending|verified|failed),
                     tls (acme|internal|proxy), checked_at, check jsonb, verified_at, created_by
uptime_docker_hosts  id, name, url, tls (sealed client cert/key/CA), checked_at, check jsonb
uptime_watchers      agent environment_id, priority, alerters uuid[] (allowed to receive agent fallback)
uptime_settings      one row: retention, TLS expiry days, Chromium, canaries, dead-man URL, base domain, …
uptime_imports       id, source, inventory (sealed), mapping, results, created_by
```

Monitors with secrets follow the Alerter rules: secrets are never returned, and an empty field on save keeps the stored value.

## 4. Engine

### 4.1 Scheduler and scale

The target is **10,000 active monitors on one Core** (a 4-core VM). That is about 170 checks a second at a 60 s interval. Most checks wait on the network, not the CPU.

- **One scheduler per Core**, held by a session advisory lock (`:wmi.uptime.scheduler`), like the job worker. A second Core replica waits and takes over if the first dies. Core stays single-replica by design ([ARCHITECTURE.md](../ARCHITECTURE.md)); the lock only prevents double checking.
- **A timer heap** keyed by `next_check`. New monitors are spread by `hash(id) mod interval`, so ten thousand monitors created at once do not fire together.
- **Bounded workers.** A global pool (default 256 in flight, a setting) and per-type pools: real browser 2, GameDig 8, ping 64, database 32. Checks that would overrun their interval are skipped and counted ("check overran"), never queued without bound.
- **In-memory state, batched writes.** The state machine runs in memory. Beats and state rows are written in batches every second (multi-row `INSERT`, `UPDATE … FROM (VALUES …)`). State transitions are written immediately in their own transaction together with the alert (§6). On start, state is loaded from `uptime_state`.
- **Per-target politeness.** At most four concurrent checks to one host:port, so a misconfigured burst cannot hammer a service.
- **Resolver cache.** A shared DNS cache honouring TTLs, max 5 min. DNS monitors bypass it.
- **Process limits.** File descriptors are budgeted (one per in-flight check). Real browser and GameDig run in subprocesses with their own limits.
- **Measured, not assumed.** The phase a tests include a load test: 10,000 fake monitors against an in-process target, which must hold their intervals with less than 5 % skipped (local, not CI). The result is recorded in VERIFICATION.md.

### 4.2 Push monitors

`/api/push/<token>` is on the public mux. It is rate-limited per token (10/s) and looks the token up by its digest. It records a beat with the given status, message and ping. The scheduler marks a push monitor down when nothing arrived within interval plus retries. Tokens are 32 random characters (Kuma uses 10; imported Kuma tokens are kept so existing clients keep working, see §10).

### 4.3 State machine

As in Kuma, so imported monitors behave the same:

- A check fails: if `retries < max_retries`, retries++ and the state is **pending** (the next check uses the retry interval); otherwise **down**. Success resets the retries.
- Upside-down mode inverts success and failure. Monitors in maintenance record **maintenance** and never notify. Paused monitors record nothing.
- **Important beats** are the first beat, up→down, pending→down, down→up and anything to or from maintenance. Only important beats raise or resolve the alert. While down, every `resend_every` down beats calls `alerts.Notify` again.
- Group monitors take the worst child state (pending counts as up until the child is down).
- With vantage points, a "failure" is the **consensus** result of §7, not Core's check alone.

### 4.4 History and statistics

Raw beats are kept 14 days by default (1–365). Each beat also updates the minute bucket in memory. Minute buckets are flushed every minute and rolled up into hours and days. Uptime over 24 h comes from minutes and hours, 30 days from hours, and 1 year from days, so reads never scan raw beats. Pruning deletes in batches of 10,000 rows per transaction, hourly. At 10,000 monitors and 60 s, raw beats are about 14 M rows a day. The BRIN index on `at` keeps time pruning cheap, and the btree index serves the per-monitor chart. The design note in VERIFICATION records the measured table size.

Charts reuse `LineChart` and `BarChart` (Graphite chart rules: labelled axes, units, data age, a table view, dashed second series). Ranges are 1 h, 6 h, 24 h, 7 d, 30 d and 1 y, with about 300 points each.

### 4.5 Maintenance

Kuma's strategies (manual, single, recurring interval, weekdays, day of month, cron with duration), evaluated in the window's IANA timezone, including windows that cross midnight. It uses `robfig/cron/v3`, a dependency. A window affects chosen monitors, or every monitor on chosen status pages. Pages show active and upcoming windows. The existing `MaintenanceWindows` component (change windows) is reused for the form.

### 4.6 Incidents

An incident has a title and a Kuma style, plus a state and a timeline of updates (investigating → identified → monitoring → resolved), affected monitors and pages, and a pinned flag. Update bodies are Markdown rendered by Core to the same sanitized HTML subset as templates (§5.3). Operators can open an incident from a down monitor in one step, prefilled. Status pages show open incidents and the last 14 days of resolved ones (configurable), and the RSS and Atom feeds carry them.

## 5. Status pages

### 5.1 How a page is rendered

Pages are rendered **on the server in Go**, as complete HTML that links its stylesheets (no inline styles):

- the **base theme** (Graphite dark, Graphite light, Auto, plus the starter themes of §5.6) as a stylesheet;
- the page's **sanitized CSS** (§5.3);
- the **sanitized template** (§5.2) with its slots expanded by Core.

A page works with **JavaScript off**. Refresh is `<meta http-equiv="refresh">` at the page's interval (default 60 s, or 0 for off). An optional **live updates** switch adds one first-party script, served from the status origin and fixed at build time (its SHA-256 is in the CSP). It refreshes the slot fragments from the page's own JSON and formats relative times. No user script runs, ever (see §5.4 for why, and the one sandboxed alternative considered).

Pages are cached per page and theme for 10 s (busy pages behind Cloudflare also get `Cache-Control: public, max-age=10`), so a traffic spike reads memory, not the database.

### 5.2 Templates and slots

A template is HTML with **slot elements**. Core expands them into its own markup:

```html
<header class="hero">
  <wmi-logo></wmi-logo>
  <h1><wmi-text field="title"></wmi-text></h1>
  <wmi-overall></wmi-overall>            <!-- "All systems operational" / "Partial outage" / … -->
</header>
<wmi-incidents limit="5"></wmi-incidents>
<wmi-maintenance></wmi-maintenance>
<section class="services">
  <wmi-groups bars="90" uptime="30d"></wmi-groups>   <!-- every group, monitor, beat bar and uptime -->
</section>
<footer><wmi-text field="footer"></wmi-text> <wmi-powered-by></wmi-powered-by></footer>
```

| Slot | Expands to |
|---|---|
| `<wmi-overall>` | The page's overall state, worded and with an icon |
| `<wmi-groups bars uptime>` / `<wmi-group name>` / `<wmi-monitor id\|name>` | Groups, monitors, beat bars (N most recent beats), uptime over 24h/7d/30d/1y, response time, tags and certificate expiry, as the page options allow |
| `<wmi-uptime monitor range>`, `<wmi-status monitor>`, `<wmi-response monitor>` | One value, for custom layouts |
| `<wmi-chart monitor range>` | An inline SVG response chart, rendered by Core with no script |
| `<wmi-incidents limit state>`, `<wmi-maintenance>` | Incidents with their timelines; active and upcoming windows |
| `<wmi-text field>` | Title, description or footer (escaped; description and footer may be Markdown) |
| `<wmi-logo>`, `<wmi-updated>`, `<wmi-powered-by>`, `<wmi-feed-links>` | Logo, "updated at", attribution, RSS and Atom links |

Every slot output carries stable class names and `data-state="up|down|…"` attributes, so CSS can style any part. Repetition and conditions come from the slots, not from a template language. Authors cannot write loops or expressions, so there is nothing to evaluate and nothing to escape wrongly. Text the author types is just HTML. Monitor names and incident text only enter through slots, escaped by Core.

### 5.3 Sanitizing

On save, and again on render (defence in depth if the rules change), templates go through an **allowlist sanitizer** built on `x/net/html` (a dependency):

- Elements: structural and text elements (`div section header footer main nav article aside h1–h6 p span a ul ol li dl dt dd table thead tbody tr th td img figure figcaption picture source details summary strong em b i u s small code pre blockquote hr br time abbr svg` with a safe SVG subset), plus the `wmi-*` slots. **Refused:** `script style link meta base iframe frame object embed form input button textarea select template noscript` and every other element. Refused elements are removed with their content, and the editor lists each one.
- Attributes: `class id title lang dir role aria-* data-* alt width height colspan rowspan datetime open` and `href`/`src`/`srcset` filtered as below. **Refused:** every `on*` handler, `style` attributes (styling belongs in the CSS, which is sanitized as a whole), `formaction`, `xlink:href` outside the SVG subset.
- URLs: `href` allows `https:`, `http:`, `mailto:`, `#fragment` and relative links. `src` allows the page's own assets (`/assets/<id>`), `data:image/(png|jpeg|gif|webp)` and `https:` images when the page's "external images" option is on (off by default, because external images tell a third party who views the page). Never `javascript:`, `vbscript:`, `data:text/html` or `file:`. Links get `rel="noopener noreferrer nofollow"`.
- **CSS** is parsed by a tokenizer (CSS Syntax Level 3) and rebuilt. It refuses `@import`, `@charset`, `@namespace`, `expression(`, `behavior`, `-moz-binding`, `javascript:` and any `url()` outside the page's assets, `data:` images and fonts, and (when allowed) `https:` images. It escapes `</style`. It keeps `@media`, `@supports`, `@font-face` (page assets only), `@keyframes`, `@layer`, custom properties and nesting. Size limits are 256 KiB of CSS and 128 KiB of template.

The sanitizer is fuzzed (Go native fuzzing) against a corpus of known XSS vectors (OWASP cheat sheet, html5sec) in its tests. The test fails if any output, parsed by `x/net/html`, contains an element or attribute outside the allowlist.

### 5.4 Isolation and the security boundary

User HTML and CSS must never act with a WeManageIt session. Each layer below would be enough alone:

1. **No user script.** It is removed by the sanitizer and forbidden by CSP.
2. **CSP on every status response:** `default-src 'none'; style-src 'self'; img-src 'self' data:` (plus `https:` only when the page allows external images); `font-src 'self' data:; script-src` `'none'` or the live-updates script's hash; `connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors` from the page's embed setting (default `*`, so pages can be embedded, as in Kuma); plus `X-Content-Type-Options: nosniff` and `Referrer-Policy: no-referrer`. Analytics, when chosen, add exactly that provider's script and connect origin. Core generates the snippet from the site ID and never takes pasted code. Analytics need script, so a page with analytics on also gets the live script's mode of operation (fixed scripts only).
3. **A separate origin.** Pages are served on their custom domains and on an optional **status base domain** (`<slug>.status.example.org`). Session cookies are host-only (no `Domain`), so they are never sent to those hosts. Even same-site sibling hosts (status.example.com beside wemanageit.example.com) cannot act: every mutating API call needs the custom header and a matching `Origin`, which Core checks ([ARCHITECTURE.md](../ARCHITECTURE.md)). A cross-origin request with that header needs a CORS preflight, which Core never grants.
4. **An opaque origin on Core's own host.** `https://<core>/status/<slug>` (Kuma's path, so links keep working) is also served, with `Content-Security-Policy: sandbox` (without `allow-same-origin`). Even a sanitizer bypass would run in an opaque origin: no cookies, no same-origin API access, and SameSite=Strict cookies withheld.
5. **Host routing** (§5.5): on a status host, Core serves *only* the status routes. `/api/*` (except the public status JSON, badges and push), the app, `/agent/v1/*`, `/r/*`, SCIM and webhooks answer 404 there. A status domain can never become a way into the app.

**Considered and not built: user JavaScript.** The safe way would be a widget in an `<iframe sandbox="allow-scripts">` on its own opaque origin, `connect-src` limited to the page's public JSON, and no network otherwise. It adds a second rendering path and a large review surface for little gain over slots and CSS. Kuma does not allow it either. It is recorded as a possible follow-up, not a phase.

### 5.5 Custom domains and certificates

**Unlimited** domains per page (`status.example.com`, `status.example.org`, `status.acme.test`, `status.example.net` …). Each domain belongs to one page, and a page may also have no domain.

**Host-based routing.** A middleware at the front of Core's public handler lower-cases the `Host` (port stripped, IDNA-normalised), looks it up in an in-memory map of verified status hosts (refreshed when a domain changes), and sends status hosts to the status handler. Core's own names (public URL host, `TLS_HOSTNAMES`, ACME domains) can never be added as status domains. `X-Forwarded-Host` is honoured only from trusted proxies, under the existing forwarding rules.

**Check DNS.** The domain row shows what to create and checks it on request (**Check DNS**) and every 10 minutes while pending:

1. Resolve `A`/`AAAA`/`CNAME` through the system resolver **and** two public resolvers (1.1.1.1, 8.8.8.8; configurable for air-gapped installs). Report what each sees: the expected target (a CNAME to Core's public host, or Core's public addresses from the settings or the public URL), a Cloudflare-proxied answer (recognised from Cloudflare's published ranges, embedded and updatable), or something else.
2. **Routing proof.** Fetch `http://<domain>/.well-known/wemanageit-status/<token>` (and over `https://` when a certificate already exists) and expect the token. This proves that requests for the name reach *this* Core, through whatever proxies are in between. A domain is **verified** only when this succeeds. DNS answers alone are advice (proxies hide the origin).
3. Optional ownership proof before switching DNS: a `TXT` record `_wemanageit-status.<domain>` with the token. It lets an administrator stage a domain before moving traffic.

The plain-HTTP handler (`server.PlainHTTP`) answers `/.well-known/wemanageit-status/` and `/.well-known/acme-challenge/` on any host without redirecting, as it already does for ACME.

**Certificates: reuse the certificates module (!106), no new certificate code.**

- `certificates.Module` gains `SetNames(source string, names []NameRequest)`. The uptime module calls it with its verified domains and each one's TLS mode. The ACME manager's `HostPolicy` becomes Core's ACME domains **plus** the registered names, each with its own `acmeName` state, backoff, renewal and status. The 1–10 name limit stays on Core's *own* ACME domains only. Registered names have no fixed limit. They are requested only after the routing proof, so unverified names never spend Let's Encrypt rate limits (50 certificates per registered domain per week, 300 new orders per account per 3 hours, documented on the page).
- **`acme`** (default for public names): tls-alpn-01 when Core terminates TLS directly, http-01 otherwise. http-01 is now also answered on the HTTPS handler, because Cloudflare's "Always Use HTTPS" sends validation through HTTPS to the origin.
- **`internal`**: a certificate from Core's local authority, for names that are not public (`status.lan`) or for proxies that trust Core's CA. The on-demand path gains the registered names outside its 100-name cap.
- **`proxy`**: the reverse proxy in front terminates TLS with its own certificate (for example Traefik's resolver). Core requests nothing, and the domain row says so.
- `HSTSFor` already decides per name: HSTS only with a publicly trusted certificate.
- The Status settings and **Settings → HTTPS** list each status name's certificate state, expiry and last error. Expiry within 14 days raises `uptime_certificate`.

**HTTPS-by-default fit.** Status hosts are served on the same sniffed listener. Plain HTTP on a status host redirects to HTTPS (except the two well-known paths), unless a trusted proxy says the client already used HTTPS. With `TLS=off` (Core behind a TLS-terminating proxy), every domain is `proxy` mode and the proxy owns certificates.

**Reverse proxy and Cloudflare requirements** (written up in a new `docs/STATUS-PAGES.md`):

- Every status domain must reach Core with its `Host` preserved. **Traefik:** either one router per domain (`Host(\`status.example.net\`)`) or one low-priority catch-all (`HostRegexp(\`{any:.+}\`)`, priority 1) to Core's service. For Core's own ACME, use a TCP router with `HostSNI(...)` and `tls.passthrough=true`, so tls-alpn-01 reaches Core. Otherwise use Traefik's certresolver and `proxy` mode.
- **Cloudflare:** a `CNAME status → wemanageit.example.com` (or A/AAAA to the origin). Proxied (orange) works with SSL mode **Full (strict)**: Core's certificate must be valid for the name, so use `acme` with http-01 or `proxy` mode. tls-alpn-01 cannot pass through Cloudflare's proxy. A proxied CNAME into a hostname in **another Cloudflare account** fails with error 1014 (CNAME cross-user banned): use DNS-only (grey cloud) to the origin, keep both zones in one account, or use Cloudflare for SaaS. Apex domains use Cloudflare's CNAME flattening or A records.
- WAF and "Under Attack" or bot challenges must not block `/.well-known/` paths, or verification and ACME fail.

### 5.6 Starter themes and guidance

Five starter designs ship as embedded files: **Graphite** (the product's dark theme), **Graphite Light**, **Minimal**, **Classic** (close to Kuma's layout, so imported pages look familiar) and **Terminal** (mono). Each is a full template plus CSS using the slots, and copying one into a page starts the custom design. The editor's **Reference** panel lists every slot, its attributes, its generated class names and `data-*` states, and the CSS custom properties the base themes read (`--status-up`, `--status-down`, `--surface`, …). Examples ("one big status light", "grid of service cards", "brand colours only") are one click away.

## 6. Notifications

Status uses the **alerts module** for every notification. That gives one alert history, one inbox, one delivery queue and one place to configure destinations.

- **Per-monitor Alerters.** A monitor lists the Alerters it notifies, like Kuma's per-monitor notification ticks. `alerts.Event` gains `Route []string`. When set, the alert goes to exactly those enabled Alerters (still subject to each one's minimum level and send-resolved setting), instead of matching rules. An Alerter marked **Default for new monitors** is ticked on new monitors, and **Apply to all monitors** adds it to every existing one (both from Kuma). Monitors with no Alerters fall back to rule matching on the type `uptime_monitor`, so a "send all uptime alerts to #ops" Alerter works without ticking anything. `alerts.Ref` gains kinds `monitor` and `monitor-tag` for allow- and blocklists.
- **Messages.** Down: `🔴 DOWN: api.example.org: HTTP 503 (verified by 3 of 3 vantage points)`. Up: `✅ UP: … after 4 min`. Details carry Monitor, URL, Status, Latency, Error, Vantage points and Duration.
- **More destinations.** Kuma has 116 providers. They are covered in three tiers ([Appendix A](#appendix-a-notification-providers) maps each one):
  1. **Native kinds** added to the alerts module for widely used services with their own formatting: Microsoft Teams (Workflows webhooks and Adaptive Cards), Google Chat, Matrix, Pushover, PagerDuty (Events v2 with dedup key = alert key, so resolve closes it), Opsgenie, Rocket.Chat, Mattermost (already through Slack), Signal (signal-cli REST), Home Assistant, Pushbullet, Twilio SMS, SendGrid, Resend, Brevo, Splunk On-Call, Squadcast, GoAlert, Grafana OnCall, Alerta, SIGNL4, Zoho Cliq, Feishu/Lark, DingTalk, WeCom, Bark, Gorush, LINE Messaging, Threema Gateway, Nextcloud Talk, Pumble, Keep, Jira Service Management, ClickUp, Webpush (VAPID, to people's browsers from their inbox settings) and others listed in the appendix.
  2. **Apprise**, already a kind, reaches about 100 more services. Its URL forms are documented per provider in the appendix.
  3. **Template webhook**, a new kind with method, URL, headers, and a body template using the same `{{alert.*}}` fields, sealed. It ships **presets** as data (method, URL pattern, fields and body) for the long tail of regional SMS and chat gateways (46elks, Octopush, SMSC, SerwerSMS, Cellsynt, …). The Add Alerter form shows a preset as a normal form with named fields.
- **Prometheus metrics** at `/api/uptime/metrics` (API key) for people who alert through Alertmanager instead.
- **Dead-man's switch for Core.** Status settings take an outbound heartbeat URL (healthchecks.io, Better Stack, Cronitor, an Uptime Kuma push monitor, or any URL). Core requests it every minute while the scheduler is healthy. If Core dies, the external service notices. This is the **external notifier** for Core-down, needing nothing from WeManageIt's own machine.

## 7. Vantage points and agent-verified outages

### 7.1 Vantage points

A **vantage point** is Core or an agent with `-uptime` (a new opt-in agent flag; the install command gains **Run uptime checks**). Each monitor chooses:

- **Where:** `core` (default without agents), `agents` (only chosen agents check, for things only they can reach), or `core+agents` (default once any uptime agent exists).
- **Which agents:** chosen servers, or "any N of the uptime agents" (Core picks by tag and spreads load).
- **Agreement (quorum):** `all` (down only when every fresh vantage point fails, the default), `majority`, or `any` (strict: one failure is enough, as Kuma does with one vantage point).

### 7.2 How agents run checks

- Core sends each uptime agent its **check plan**: the monitors assigned to it, with their settings and the secrets they need. It travels as a versioned `uptime-plan` task over the existing signed and mutual-TLS channel, and is sent again when it changes. Async agents receive it on check-in. The agent keeps the plan in its state directory (mode 0600, sealed with a key derived from its identity key) so it keeps checking across restarts and Core outages.
- The agent runs the checks on its own schedule with `internal/probe`, the same code as Core. Results go to `POST /agent/v1/uptime/results` (signed, batched every 5 s, or immediately on a state change). Results Core cannot receive are buffered in a ring (24 h or 50,000 results) and uploaded when Core is reachable again, so history has no gap. Beats from buffers are flagged as late.
- **On-demand verification.** When Core's own check of a `core+agents` monitor fails and retries are used up, Core sends an `uptime-probe` task to the monitor's agents and waits up to 15 s for fresh answers, beyond what their schedules already sent.

### 7.3 Consensus rules

For each evaluation, Core gathers the **fresh** result of each vantage point: within 2 × interval plus 30 s for scheduled results, or the on-demand answer. An agent that is offline, or not heartbeating to Core within 60 s (the existing liveness), counts as **no answer**, never as up or down.

| Core | Agents (fresh answers) | Result | Notification |
|---|---|---|---|
| up | any | **up** | — |
| down | quorum says up (e.g. any agent up with `all`) | **up**, beat marked "Core's path failing: <error>" | `uptime_path` (warning): "WeManageIt cannot reach api.example.org (connection timed out), but web-01 and edge-02 confirm it is up." Once per outage, resolved when Core's own check succeeds |
| down | quorum says down | **down** (after retries, as usual) | `uptime_monitor` down, naming the vantage points that agree |
| down | no answers (all offline) | **down**, marked "not verified" | Down, with "agents could not verify" in the message |
| — (Core network degraded, §7.4) | quorum says down | **down** | Down, verified by agents |
| — (Core network degraded) | no answers | **unknown** (not down) | One `uptime_core` alert covers it |

For `agents`-only monitors, Core does not check. The agents' quorum decides, and with no fresh answers the state becomes **unknown** after 2 × interval, raising nothing until an answer arrives.

### 7.4 When Core itself is the problem

- **Canaries.** Core checks a few independent targets every 30 s: by default its default gateway, `1.1.1.1:53` and `9.9.9.9:53` over TCP, and its public URL. These are configurable. If most canaries fail, **or** at least 30 % of Core's checks (minimum 5) fail within a minute while agents report those monitors up, Core enters **network degraded**. In that state it suspends down transitions based only on its own checks (agent-verified downs still count) and raises one `uptime_core` alert: "WeManageIt's network is degraded; N monitors could only be checked by agents." It leaves the state after two clean minutes.
- **Core down or unreachable (watchers).** Administrators pick 1–3 uptime agents as **watchers**, in priority order, and the Alerters agents may use directly. Only kinds that are a plain HTTPS request (webhook, template webhook, ntfy, Gotify, Slack, Discord, Telegram, Teams, Google Chat, Matrix, Pushover, PagerDuty, Opsgenie) qualify, never SMTP. Their sealed destinations are added to those watchers' plans. When a watcher has had no successful request to Core for 3 minutes, it sends: "web-01 cannot reach WeManageIt (https://wemanageit.example.com) since 14:03 UTC: connection refused. From web-01: 41 monitors up, 1 down (mail.example.org)." It sends again every 6 hours while the outage lasts, and once more when Core answers. To avoid three copies, watcher *k* waits *k* × 2 minutes and first asks the other watchers' Core address (as seen from its network): if Core answers for them, the outage is local to watcher *k* and it sends nothing. If not, it sends, mentioning that higher-priority watchers may already have. A duplicate in a real Core outage is acceptable; silence is not.
- **Agents that cannot reach Core** (Core up, one agent's path down) appear in Vantage points as stale. Their monitors fall back to the other vantage points. The existing *Server offline* alert covers the agent itself. Their buffered results are uploaded on reconnect, and stale results never count toward consensus.
- The **dead-man's switch** (§6) is the independent backstop when every agent is also down or not configured.

## 8. Monitoring existing infrastructure

The monitor form's **What to check** step starts with *Something in WeManageIt* or *An address*. *Something in WeManageIt* opens a picker (the Web views quick-add picker's pattern) that searches what the person can read:

| Pick | Monitor created | Checks |
|---|---|---|
| A container (per server, with state and health) | `container` | Running and healthy, through the engine adapter (agents included); restarts count as down beats |
| A Compose stack | `stack` | `stacks.Module.Health`: every non-ignored service running |
| A server or agent | `server` | Agent liveness or the engine's `/_ping`; the host's latency |
| A Kubernetes workload | `kubernetes` | Ready replicas equal desired, through the Kubernetes module |
| A Swarm service | `swarm` | Running tasks equal desired |
| A web app (published port, Traefik, Caddy, Homepage, Pangolin route) or an HTTP route under `/r/` | `http`, prefilled | URL, expected status and keyword; the vantage defaults to the container's own server agent plus Core |

The monitor stores the resource's IDs (not names), follows renames, and shows the resource's link. The resource's page shows its monitors (a **Status** facts row on server, stack and container pages). Picking needs read access to that resource; viewing the monitor later needs only Status read. A deleted resource leaves the monitor down with "The container no longer exists" until it is removed or re-pointed.

## 9. Docker socket proxy

For Docker hosts that are **not** WeManageIt environments: someone else's server, a NAS, a customer's host. WeManageIt can watch their containers with **read-only, least-privilege** access.

- **Setup.** The **Docker sockets → Add** dialog shows a Compose snippet for `tecnativa/docker-socket-proxy` (or the compatible `linuxserver/socket-proxy`) with only `PING=1 VERSION=1 INFO=1 CONTAINERS=1` and `POST=0` (everything else 0). It binds to a private address, or puts it behind a TLS terminator with client certificates (a Traefik TCP router or stunnel snippet is included). The host is saved as `tcp://` or `https://` with an optional client certificate.
- **Least privilege on Core's side too.** Core's transport for these hosts allows only `GET` on `/_ping`, `/version`, `/info`, `/containers/json` and `/containers/{id}/json`, whatever the proxy permits. Nothing else leaves Core.
- **Test.** **Test connection** checks `/_ping` and `/version` (API 1.41–1.47), lists containers, then confirms the proxy **refuses** what it should: `GET /secrets`, `GET /images/json` and `POST /containers/wmi-probe-does-not-exist/start`. That container name cannot exist, so a 404 means "the proxy let a write through" (red: "This proxy allows writes; set POST=0"), and a 403 means good. Plain `tcp://` to a public address is flagged and counted on **Settings → Encryption** as a plain path.
- **Monitors** of type Docker container can pick socket-proxy hosts beside environments.
- **Infrastructure.** **Add environment** gains a *Docker host through a read-only socket proxy* entry. It explains that such hosts can be watched but not managed, and opens **Status → Docker sockets**. They are not environments: every Infrastructure feature assumes full control.
- An agent is still the better choice for hosts you control, and the dialog says so.

## 10. Uptime Kuma import

**Uptime import** reads Kuma in three ways:

1. **Backup JSON** (1.x **Settings → Backup → Export**: `version`, `notificationList`, `monitorList`, with tags and proxies in later 1.x).
2. **Live connection** to Kuma 1.x or 2.x: address, user name, password, optional 2FA code. Core speaks Socket.IO (Engine.IO v4) over WebSocket with coder/websocket, calls `login`, and collects the lists Kuma pushes on login (`monitorList`, `notificationList`, `proxyList`, `dockerHostList`, `apiKeyList`, `maintenanceList`, status pages through `getStatusPage`) and optionally heartbeat history (`getMonitorBeats`, 1–365 days). The credentials are used once and not stored.
3. **MariaDB backend** of Kuma 2.x: a read-only connection with the MySQL driver.

Kuma 2.x's default SQLite file is read through the live connection rather than by parsing `kuma.db`. A SQLite reader is not added, and the import page says so.

Like the existing imports ([IMPORT.md](../IMPORT.md)), the import is **planned, reviewed, then applied** as an `uptime.import` execution:

- **Monitors** with every field mapped (§2.2). JSONPath (1.x) becomes JSONata. Push tokens are kept, so push clients keep working after changing the host. Docker hosts are mapped to environments or socket proxies.
- **Notifications** become Alerters: native kinds where they exist, else Apprise or template presets. Unmappable providers are listed as *needs attention*, never dropped silently.
- **Tags, proxies, maintenance and status pages** (with groups, CSS, footer, incidents, domains as pending domains). Optionally, **history** goes into beats and statistics.
- Every item gets a result line: created, updated, skipped (already exists by name), or needs attention with the reason.

## 11. Permissions

- **Instance roles:** viewers see monitors, pages, incidents and maintenance. Operators also pause and resume, check now, create and update incidents, run maintenance now and acknowledge. Administrators do everything, including Docker sockets, vantage points, watchers, settings and import.
- **Resource permissions** (PERMISSIONS.md) gain two kinds, classified from the path by `authorize`:
  - **Monitors** (`/api/uptime/monitors/{id}`): read, execute (check now, pause, resume) and write (edit, delete). This lets a team own its monitors without being administrators.
  - **Status pages** (`/api/uptime/pages/{id}`): read, execute (post incidents for the page) and write (design, domains, publish). A designer can have write on one page.
- Creating a monitor of an infrastructure resource needs **read** on that resource (the picker only lists those). The monitor's secrets are returned to no one. "Save response" bodies are shown only with write on the monitor.
- Public routes need nothing: status pages, their JSON and feeds, badges for monitors on published pages, and push with its token. They are rate-limited per client address and audited only in aggregate.
- Every change is audited (`platform.AuditTx`) with redacted before and after values.

## 12. API

All operations are in the catalog (`internal/modules/api/spec.go`), so `docs/openapi.json`, the generated clients (TypeScript, Python, Rust), the CLI's `wmi ops` and Actions' client pick them up. The catalog version is regenerated in each phase.

| Method | Path | Access |
|---|---|---|
| GET, POST | `/api/uptime/monitors` (filters: state, type, tag, q, parent; paging) | user / admin* |
| GET, PUT, DELETE | `/api/uptime/monitors/{id}` | user / write |
| POST | `/api/uptime/monitors/{id}/{pause\|resume\|check\|clone}`, `/api/uptime/monitors/{id}/push-token` | execute / write |
| POST | `/api/uptime/monitors/bulk` (pause, resume, delete, tag) | per item |
| GET | `/api/uptime/monitors/{id}/beats?range=`, `/stats`, `/events`, `/vantage`, `/screenshot`, `/response` | user / write |
| DELETE | `/api/uptime/monitors/{id}/beats`, `/events` | write |
| GET | `/api/uptime/overview` | user |
| GET, POST, PUT, DELETE | `/api/uptime/tags`, `/api/uptime/proxies`, `/api/uptime/maintenance` | user / admin (maintenance: operator) |
| GET, POST, PUT | `/api/uptime/incidents`, `/api/uptime/incidents/{id}/updates` | user / operator |
| GET, POST, PUT, DELETE | `/api/uptime/pages`, `/api/uptime/pages/{id}` | user / write |
| GET, PUT | `/api/uptime/pages/{id}/draft`; POST `/publish`, `/discard`; GET `/designs`, POST `/designs/{v}/restore` | write |
| POST | `/api/uptime/pages/{id}/preview` (renders a draft for the editor; returns sanitizer findings) | write |
| POST, DELETE | `/api/uptime/pages/{id}/assets` | write |
| GET, POST, DELETE | `/api/uptime/pages/{id}/domains`; POST `/api/uptime/domains/{id}/check` | write |
| GET, POST, PUT, DELETE | `/api/uptime/docker-hosts`; POST `/api/uptime/docker-hosts/{id}/test` | admin |
| GET, PUT | `/api/uptime/vantage`, `/api/uptime/watchers`, `/api/uptime/settings` | user / admin |
| POST | `/api/uptime/imports` (file or connection), GET `/api/uptime/imports/{id}`, POST `/api/uptime/imports/{id}/apply` | admin |
| GET | `/api/uptime/export`, `/api/uptime/metrics` | admin / API key |
| GET, POST | public: `/api/push/{token}`, `/api/badge/{id}/{kind}`, `/api/status-page/{slug}`, `/api/status-page/heartbeat/{slug}`, `/status/{slug}`, `/status/{slug}/feed.{rss,atom}`, `/assets/{id}`, `/.well-known/wemanageit-status/{token}` | public |
| agent | `POST /agent/v1/uptime/results`; tasks `uptime-plan`, `uptime-probe` | agent signature |

\* "admin" here means administrators, or write on the resource kind through resource permissions.

## 13. Phases

Each phase is its own branch from the latest `origin/main` and its own merge request. Phase *n+1* is rebased after phase *n* merges. Every phase updates FEATURE-CHECKLIST.md (new IDs from WMI-1239), the API docs, `openapi.json`, the generated clients, VERIFICATION.md and its user documentation.

| Phase | Delivers | User docs |
|---|---|---|
| **0. Design** (this MR) | This document | — |
| **a. Engine and workspace** | `internal/probe` with every Native checker of §2.1, the scheduler, state machine, beats and statistics, push, tags, proxies, maintenance, groups, monitors of WeManageIt resources (picker), the Status workspace area (overview, monitors, monitor page with charts, maintenance), permissions kinds, API | `docs/STATUS.md` |
| **b. Notifications** | `uptime_*` alert types, per-monitor Alerters with `Route`, defaults and apply-to-all, resend, certificate and domain expiry, new native Alerter kinds, template webhook with presets, Prometheus metrics, the dead-man's switch | ALERTS.md, NOTIFICATION-RECIPES.md |
| **c. Public status pages** | Pages, groups, incidents with timelines, server rendering, base and starter themes, sanitized CSS, opaque-origin serving at `/status/<slug>`, JSON, RSS and Atom, badges, analytics IDs, assets, caching | `docs/STATUS-PAGES.md` |
| **d. Custom domains** | Host routing, DNS check and routing proof, certificates `SetNames` with ACME, internal and proxy modes, status base domain, Settings → HTTPS rows, Traefik and Cloudflare documentation | STATUS-PAGES.md, TLS.md |
| **e. Editor** | Templates with slots, the sanitizer and its fuzzing, the Design editor (Monaco, Reference panel, starter themes, examples), drafts, versions and restore, sandboxed live preview | STATUS-PAGES.md |
| **f. Socket proxy** | Docker socket hosts, Core-side allowlist transport, the test (including the write probe), Infrastructure entry, encryption status row | `docs/STATUS.md#docker-socket-proxy` |
| **g. Agent-verified checks** | Agent `-uptime` (plan, scheduler, buffer, results), agent-only types (Tailscale, system service, PM2), vantage settings, consensus, canaries and degraded mode, watchers with direct fallback notifications, Vantage points page, install command option | AGENT-SETUP.md, STATUS.md |
| **h. Uptime Kuma import** | Backup JSON, live Socket.IO, MariaDB, plan and apply, history, export | IMPORT.md |

The Graphite theme and the `impeccable` design and polish passes are applied in each UI phase (a, c, e, f, g). Each UI phase gets a browser test in `web/tests/` in the existing Playwright style, run locally with `TLS=off`.

### Verification approach (no Docker on the development machine)

- Go: unit tests per checker against in-process fakes: `httptest` (HTTP, keyword, JSON, redirects, auth incl. NTLM and OAuth2, mTLS), a TCP listener, an in-process DNS server, push, Redis/SMTP/SIP/NTP/RADIUS/Steam fakes, `kfake` for Kafka, mochi-mqtt for MQTT, and the fake Docker engine `internal/server` already uses. Database checkers run against the test PostgreSQL. MySQL, MSSQL, Oracle and MongoDB connect-and-fail paths only locally, with the real servers left to `UPTIME-LIVE`.
- PostgreSQL tests for the module and server tests through the API, in the existing style (`TEST_DATABASE_URL`).
- Linux-only paths (unprivileged ping sockets, agent subprocesses) and the Docker-based CI jobs are left to the GitLab pipeline and listed as not run locally in each MR.
- **Live acceptance (UPTIME-LIVE)** still needs: real targets of every type, a real Let's Encrypt certificate through Cloudflare and Traefik on the four example domains, a real Core outage watched by two agents, and real deliveries to the new Alerter kinds.

## 14. Risks and open questions

- **Load at the top end.** 10,000 monitors at 20 s would be 500 checks a second. The scheduler's limits make overload visible ("check overran" counts on the overview) rather than silent. Horizontal check capacity comes from agents: `agents`-only monitors offload Core entirely.
- **Let's Encrypt limits** with many domains under one registered domain. Mitigated by verifying before ordering and by backoff. A wildcard needs DNS-01, which this design does not add. Use `proxy` mode with a wildcard certificate on the proxy instead.
- **New dependencies:** the MongoDB driver (and jsonata-js, bundled as a file, run in goja). Everything else uses modules already in `go.mod`.
- **Agent fallback secrets.** Watchers hold sealed copies of the chosen Alerters' destinations. Only HTTPS kinds the administrator ticks are given, and revoking an agent invalidates its plan. The trade-off is stated in the UI.

## Appendix A: notification providers

How each of Uptime Kuma's providers is reached. **N** = native Alerter kind (phase b), **A** = Apprise URL, **T** = template webhook preset, **✓** = already an Alerter kind today.

| Provider | | Provider | | Provider | |
|---|---|---|---|---|---|
| 360messenger (WhatsApp) | T | 46elks | T | AlertNow | T |
| Alerta | N | Aliyun SMS | T | Amoot SMS | T |
| Apprise | ✓ | Bale | T | Bark | N |
| BearSMS | T | Bitrix24 | T | Brevo | N |
| CallMeBot | T | Cellsynt | T | ClickSend SMS | T |
| ClickUp | N | DingDing (DingTalk) | N | Discord | ✓ |
| EgoSMS | T | Evolution API (WhatsApp) | T | Feishu / Lark | N |
| FlashDuty | T | Flowtriq | T | Fluxer | T |
| FreeMobile | T | GoAlert | N | Google Chat | N |
| Google Sheets | T (Apps Script webhook) | Gorush | N | Gotify | ✓ |
| Grafana OnCall | N | GTX Messaging | T | HaloPSA | T |
| Heii On-Call | T | Home Assistant | N | Indigo | T |
| Jira Service Management | N | Keep | N | Kook | T |
| LINE Messaging | N | LunaSea | T | Matrix | N |
| Mattermost | ✓ (Slack kind) | Max | T | Milky | T |
| Nextcloud Talk | N | Nostr | A | Notifery | T |
| NotifyApp | T | ntfy | ✓ | Octopush | T |
| OneBot | T | OneChat | T | Onesender | T |
| Ooredoo | T | OpenWA | T | Opsgenie | N |
| PagerDuty | N | PagerTree | T | Pinglet | T |
| Plivo | T | PromoSMS | T | Pumble | N |
| Pushbullet | N | PushDeer | T | Pushover | N |
| PushPlus | T | Pushy | T | Resend | N |
| Rocket.Chat | N | SendGrid | N | ServerChan | T |
| SerwerSMS | T | Seven.io | T | Signal (signal-cli REST) | N |
| Signalgrid | T | SIGNL4 | N | Slack | ✓ |
| SMS Eagle | T | SMS Gateway (Android) | T | SMS Manager | T |
| SMS Partner | T | SMS Planet | T | SMSC | T |
| SMS.ir | T | SMTP (email) | ✓ | Splunk On-Call | N |
| Spug Push | T | Squadcast | N | Stackfield | T |
| Microsoft Teams | N | Techulus Push | T | Telegram | ✓ |
| Teltonika (router SMS) | T | Telnyx | T | Threema Gateway | N |
| TurboSMTP | T | Twilio | N | VK | T |
| VK Teams | T | WAHA (WhatsApp) | T | Webhook | ✓ |
| Webpush | N | WeCom | N | Whapi | T |
| Wpush | T | WxPusher | T | YZJ | T |
| Zoho Cliq | N | | | | |

Each **T** preset is tested by rendering its request against a recorded example from the provider's documentation. Each **N** kind is tested against a local HTTP server like the existing kinds. Providers whose APIs need an account to confirm are tracked under NOTIFY-LIVE.
