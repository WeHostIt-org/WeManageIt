<!-- Approved by Kyle on 2026-11-01: Alloy; edge collectors add to the agent; Pyroscope (AGPL-3.0) as an unmodified add-on; gRPC through Core's address; F1–F3 in parallel with C1. -->
# Observe: collector add-on and the plan to compete with Grafana

> **Status:** Approved on 2026-11-01. Built in v1.22.0: C1 (the Alloy Gateway), C6 (Pyroscope profiles) and the fix-ups F1 to F3. The rest follows the roadmap below. User docs: [Observability › Collectors](../OBSERVABILITY.md#collectors).

## In short

- **Observe is further along than it looks.** Phases O1–O13 of `docs/design/observability-workspace.md` are mostly built: Postgres TSDB, PromQL, LogQL, TraceQL subsets, about 20 panel types, 25 transformations, alerting, SLOs, Grafana import and migration, and 13 external data sources.
- **The agent is already a collector.** It sends node_exporter host metrics, cAdvisor container metrics, journald, file and container logs, and scrapes local Prometheus endpoints. So a collector should **add** what the agent can't do, not replace it.
- **Recommendation: Grafana Alloy**, behind one Core "collector plan" that renders to Alloy config. The same plan can also print OpenTelemetry Collector YAML for people who run their own.
- **Two roles:**
  - a **Gateway** (Core add-on, one per instance);
  - an optional **Edge collector** per Server, deployed and configured by Core through the agent.
- **Data still enters through Core's ingest.** Core adds the labels a sender cannot forge and then routes to Postgres or the Victoria* add-ons. Collectors never write to the engines directly.
- **Pyroscope fits as a fourth signal.** Alloy collects profiles, and a Pyroscope add-on stores them. Observe adds a flame graph panel and links between traces and profiles.
- **Where we beat Grafana:** we already know every Server, Stack and container, so correlation, discovery and "act on what you see" need no setup.

**Decisions I need from you** are in [section 6](#6-decisions-for-kyle).

---

## 1. What Observe has today

### 1.1 Built and working

| Area | What exists |
|---|---|
| Storage | Postgres for all signals by default. Metrics are Gorilla-compressed 2-hour chunks with 5 m and 1 h rollups and retention by partition drop. A signal can be switched to VictoriaMetrics, VictoriaLogs, Jaeger v2 or VictoriaTraces add-ons, with dual-write and a history copy |
| Ingest | OTLP/HTTP (protobuf or JSON, gzip), remote_write 1.0, text import, scoped ingest tokens (Server, signals, series cap, byte rate, expiry) |
| Agent | node_exporter host metrics (Linux), cAdvisor container metrics (up to 200 containers), journald, file and container logs with redaction, local Prometheus scrapes. Config is pushed as a signed `observe.config` task |
| Query | PromQL subset (passed through to VictoriaMetrics when it is on), LogQL subset, TraceQL (simple filters), virtual `wmi_host_*`, `wmi_kube_*` and `wmi_uptime_*` series |
| Explore | Split view, history with stars, live tail, PromQL builder, trace waterfall with critical path, logs → trace |
| Browsers | Metrics, Logs, Traces (RED and service graph) |
| Dashboards | 20 panel types, 25 transformations, 7 variable types, ad hoc filters, repeat, annotations, library panels, versions with diff, folder permissions, 24-column grid, Grafana import (including grafana.com by ID) and export |
| Alerting | Multi-query rules, expressions (math, reduce, resample, threshold, classic, SQL), recording rules, state history, preview, silences, mute by maintenance window, Prometheus and Grafana rule import |
| SLOs | Ratio or threshold SLIs, generated recording rules, multi-window burn-rate alerts |
| Sharing | Signed-in snapshots, scheduled reports (snapshot link + CSV links) |
| Migration | Whole-instance Grafana migration through the API. Prometheus- and Loki-compatible query APIs |
| Data sources | Prometheus, VictoriaMetrics, Loki, InfluxDB, PostgreSQL, MySQL, Elasticsearch/OpenSearch, CloudWatch, Zabbix, JSON/HTTP, Jaeger, Tempo |

### 1.2 Half-wired or broken (found in this audit)

| Problem | Where | Fix size |
|---|---|---|
| "Reach through agent" data sources always fail: `AgentHTTP` is never set | `server.go`, `sources/source.go:211` | S |
| Container label scrape discovery (`prometheus.io/scrape`) is stored but nothing reads it | `obs/scrape.go:49` | S–M |
| Target `relabel` rules are saved but never applied; nothing is relabeled for OTLP, remote_write or agent scrapes | `ingest/scrape.go` | S |
| Exemplars are stored, but there is no read path and no UI | `pgstore`, panels | M |
| Long-range reads use rollups but only `last`, so `max`/`avg` over 90 days are wrong-ish | `pgstore/metrics.go:379` | S |
| Ingestion page's OTel Collector snippet uses an `otlp` receiver that it never defines | `Ingestion.tsx:229` | S |
| **Observe pages don't live-update** (`useLoad`, not `useLive`). This breaks the house rule | `observe/pages/common.tsx:64` | M |
| **No links from Server, Stack or container pages into Observe.** This is the biggest missed advantage | inventory pages | M |
| Provisioning as code: the columns and read-only UI exist, but no loader does | `datasources.go`, `rules.go` | M |
| Add-ons have **no resource limits and no upgrade flow** | `addons/catalog` | M |

### 1.3 Not there at all

gRPC OTLP, remote_write 2.0, native histograms, span-metrics and service-graph series, profiling, RUM, eBPF auto-instrumentation, playlists, kiosk mode, notification policy tree, recurring mute timings, Windows Event Log, file/Swarm/k8s scrape discovery, scripted browser checks, server-side PNG/PDF.

---

## 2. Gap analysis against Grafana OSS and Grafana Cloud

Effort: **S** = up to 3 days, **M** = 1–2 weeks, **L** = 3+ weeks.

### 2.1 Dashboards

| | |
|---|---|
| **Have** | 20 panel types, field config, overrides, value mappings, 25 transformations, all common variable types, repeat, library panels, versions, JSON model, Grafana JSON import and export |
| **Missing** | Flame graph, canvas, XY chart, trend, candlestick. Playlists and kiosk/TV mode. Grafana 12-style dynamic dashboards (tabs, conditional rows). Provisioning loader (Git and instance YAML) |
| **Effort** | Panels M, playlists and kiosk S–M, dynamic layouts M, provisioning M |
| **We beat Grafana** | Inventory widgets (servers, alerts, approvals) sit beside panels. Templates per Stack ("Postgres Stack dashboard") pick their variables from inventory, so no `label_values` setup |

### 2.2 Explore

| | |
|---|---|
| **Have** | Metrics, logs and traces; split view; history; live tail; logs → trace; trace waterfall; configurable correlations |
| **Missing** | Trace → logs and trace → metrics buttons. Exemplars on charts. Drilldown apps (queryless metrics, logs with patterns, traces, profiles). Trace → profile |
| **Effort** | Links and exemplars M, drilldowns L |
| **We beat Grafana** | Every series, line and span carries `wmi_environment`, `wmi_stack`, `wmi_service` and `container` from inventory, not from user-tuned relabels. "Related" works out of the box: from a span you get that container's logs, its CPU and its last deploy |

### 2.3 Alerting

| | |
|---|---|
| **Have** | Unified-style rules, expressions, recording rules, state history, silences, Alerters as contact points, maintenance-window muting, imports |
| **Missing** | Notification policy tree (grouping, timings, nested routes). Recurring mute timings ("weekdays 9–17"). Rules on external Prometheus/Loki rulers (read-only listing) |
| **Effort** | Policies M (with the Incidents owner), mute timings S, ruler listing S |
| **We beat Grafana** | An alert can offer the fix: restart the container, roll back the deploy, run a remediation. It uses the existing action, approval and audit model. Grafana can only notify |

### 2.4 SLOs

| | |
|---|---|
| **Have** | Ratio and threshold SLIs, burn-rate alerts, error budget |
| **Missing** | SLO dashboard template, SLO from an uptime monitor in one click, budget-based release gates |
| **Effort** | S–M |
| **We beat Grafana** | Gate deploys and image updates on remaining error budget. We own the deploy pipeline; Grafana doesn't |

### 2.5 Synthetic checks

| | |
|---|---|
| **Have** | Status workspace: HTTP, TCP, DNS, ping, keyword and certificate checks from Core and agent vantage points, charted as `wmi_uptime_*` |
| **Missing** | Scripted multi-step and browser checks (Grafana uses k6 browser) |
| **Effort** | L |
| **We beat Grafana** | Every agent is already a probe location, so there is no private-probe setup |

### 2.6 Profiling (Pyroscope)

| | |
|---|---|
| **Have** | Nothing |
| **Missing** | Everything: ingest, store, flame graph, diff view, trace ↔ profile |
| **Effort** | L (section 3.11) |
| **We beat Grafana** | One switch per Stack turns on profiling for its containers. Profiles are labelled with the Stack and deploy version, so "what got slower since the last deploy" is a built-in diff |

### 2.7 Service graph and APM

| | |
|---|---|
| **Have** | Service graph computed from spans on read; inventory graph (service map) |
| **Missing** | Span-metrics and service-graph series (needed for alerting, and fast at scale), an APM overview per service |
| **Effort** | M (the collector gateway gives this almost for free) |
| **We beat Grafana** | The trace graph is laid over the inventory graph, so we can show "calls it makes" next to "where it runs, what it depends on, what backs it up" |

### 2.8 Frontend / RUM (Faro)

| | |
|---|---|
| **Have** | Nothing |
| **Missing** | Browser SDK intake, web vitals, JS errors, sessions, frontend → backend traces |
| **Effort** | L |
| **We beat Grafana** | The Websites workspace already knows each site, so we can offer one-click "add RUM to this website" |

### 2.9 Data sources

| | |
|---|---|
| **Have** | 13 external sources plus 5 built-in |
| **Missing** | MS SQL, Graphite, Azure Monitor, Google Cloud Monitoring, Zipkin, Pyroscope, OpenTSDB, Splunk, Datadog |
| **Effort** | M each; Pyroscope comes with the profiling MR |
| **We beat Grafana** | Plugin connections (Zabbix, AWS) share credentials, so a secret is entered once |

### 2.10 Permissions

| | |
|---|---|
| **Have** | Folder View/Edit/Admin, data source ACLs, every query runs with the asker's reach, labels the sender can't forge |
| **Missing** | Per-dashboard permissions outside folders. Row-level label policies for external sources (Grafana Enterprise "LBAC") |
| **Effort** | S / M |
| **We beat Grafana** | Our scoping is by Server and workspace for free. Grafana needs Enterprise LBAC for that |

### 2.11 Sharing, snapshots, reporting

| | |
|---|---|
| **Have** | Signed-in links, snapshots, scheduled reports (snapshot link + CSV links) |
| **Missing** | CSV as real attachments, PDF/PNG rendering (optional renderer add-on), public dashboards (skipped on purpose; Status pages cover that) |
| **Effort** | S / M |

### 2.12 Plugins

| | |
|---|---|
| **Have** | WeManageIt plugin API (views, blocks, connections) |
| **Missing** | Grafana panel and data source plugins. **Skipped on purpose:** they are JavaScript bundles that would run inside the signed-in app |
| **Effort** | n/a |

### 2.13 Grafana Cloud extras

| Cloud feature | Our answer | Effort |
|---|---|---|
| Kubernetes monitoring app | Build on the existing cluster connection and `wmi_kube_*` | M |
| Application observability | APM view from span metrics (section 2.7) | M |
| Adaptive metrics / cardinality | We have a cardinality view; add "drop unused series" suggestions | M |
| Knowledge graph / Asserts | **We already have one**: the inventory graph. Add health overlays | M |
| Sift / AI investigations | Later: one "Investigate" button that gathers related signals from inventory | L |
| Fleet management of collectors | This plan (section 3) | — |

---

## 3. Collector design

### 3.1 Why a collector at all, if the agent collects?

The agent covers the basics well and stays the default. A collector adds what the agent can't do, or shouldn't:

| Need | Agent today | Collector |
|---|---|---|
| Host and container metrics, journald and container logs | ✅ | Not needed (no double data) |
| OTLP from apps on the Server (gRPC **and** HTTP) | ❌ | ✅ |
| gRPC OTLP into WeManageIt at all | ❌ (Core serves HTTP only) | ✅ the Gateway takes gRPC |
| Network syslog from switches, firewalls, NAS | ❌ | ✅ |
| Exporters that need credentials (Postgres, MySQL, Redis…) | ❌ | ✅ embedded exporters |
| Tail sampling, span metrics, service graph series | ❌ | ✅ |
| Profiles (Pyroscope), eBPF auto-instrumentation, RUM intake | ❌ | ✅ |

Adding these to the agent would break its size guard (20 MB, 8 MB gzipped) and its lean, low-privilege design.

### 3.2 Alloy or the OpenTelemetry Collector?

| | **Grafana Alloy** | **OTel Collector (contrib)** |
|---|---|---|
| Licence | Apache-2.0 | Apache-2.0 |
| OTel components | Embeds the OTel Collector's (`otelcol.*`) | Native |
| Prometheus pipelines, embedded exporters | ✅ native | Partial (receivers) |
| Profiles (Pyroscope) | ✅ `pyroscope.scrape`, `pyroscope.ebpf`, receive | Profiles signal still experimental |
| RUM (Faro) | ✅ `faro.receiver` | ❌ |
| eBPF auto-instrumentation (Beyla) | ✅ built in | Separate project |
| Config | Alloy syntax (typed, modules) | YAML |
| Remote management | `remotecfg` | OpAMP |
| Distribution | One official build | Contrib is very large; a lean custom build means we maintain builds |

**Recommendation: Alloy, behind one abstraction.**

- Core keeps a **collector plan**: a neutral list of receivers, processors, exporters and targets.
- Core renders the plan to **Alloy config** for the collectors it manages.
- The same plan can render **OTel Collector YAML** under "Copy config for your own collector", because Alloy's `otelcol.*` components map one-to-one. That covers both without running both.
- Only Alloy gives profiles, RUM and eBPF in one binary. Those are exactly the Grafana-parity items we need next.

### 3.3 Topology

| Role | What it is | Runs where | Default |
|---|---|---|---|
| **Gateway** | Core add-on `alloy-gateway`. OTLP gRPC+HTTP intake, syslog, tail sampling, span metrics, service graph; later Faro and Pyroscope intake | A Server chosen at install (often the Core host) | Off until installed |
| **Edge collector** | Alloy as a small Stack on a Server, `wmi-collector`. Local OTLP for apps, embedded exporters for discovered services, later profiles and eBPF | Each Server where it is turned on | Off; one switch per Server or per Server group |
| **Agent** | Unchanged: host, container, journald and log collection, local scrapes | Every Server | On |

Edge collectors send traces to the Gateway when one exists, so tail sampling and span metrics see whole traces. Otherwise they send straight to Core.

### 3.4 How Core configures them

1. **Plan.** Core builds a plan per collector from: Ingestion settings, the Server's inventory (Stacks, containers, labels, ports) and the integrations turned on.
2. **Render.** The plan is rendered to Alloy config. Same input gives the same bytes, and Core stores the hash.
3. **Deliver.**
   - Gateway: the add-on's Compose `configs:` (the existing pattern, as in Garage).
   - Edge: a `compose-v2` stack task with a files bundle. That task is **already signed** end to end (Ed25519 task signing, mTLS channel).
4. **Reload without restart.** After writing the file, the agent calls Alloy's `/-/reload` on loopback. If the reload fails, the old config keeps running and Observe shows the error.
5. **Drift.** The collector's config hash is reported (Alloy self-metrics), and a change re-renders and re-pushes. Same model as the agent's `ObserveDigest` today.
6. **Inventory changes** (a new Stack, a container with scrape labels) re-render within about 60 s (debounced). Only a changed hash is pushed.

Later, Core can speak Alloy `remotecfg` or OpAMP so Alloys outside WeManageIt Servers can be managed. Not needed for v1.

### 3.5 Receivers enabled by default

| Receiver | Gateway | Edge | Note |
|---|---|---|---|
| OTLP gRPC + HTTP | ✅ `:4317/:4318` | ✅ loopback + Docker bridge only | Apps point at `wmi-collector:4317` |
| Host metrics | — | ❌ (agent does it) | Option "Alloy collects everything" for people who prefer it; the agent's matching collectors then switch off |
| Docker / cAdvisor | — | ❌ (agent) | Same |
| journald | — | ❌ (agent) | Same |
| Container logs | — | ❌ (agent) | Same |
| Syslog (RFC 5424/3164, TCP/UDP) | ✅ opt-in port | Opt-in | For network devices |
| Prometheus scrape of discovered exporters | — | ✅ when the Edge runs; otherwise the agent scrapes | See 3.6 |
| Embedded exporters (Postgres, MySQL, Redis/Valkey, …) | — | ✅ per integration | Credentials sealed, from the Stack |
| Collector self-metrics | ✅ | ✅ | Feeds a "Collectors" view |

Processors on every pipeline: `memory_limiter` first, then `batch`, then a `resource` step that writes inventory labels.

### 3.6 Auto-discovery from inventory

Discovery is **rendered by Core into static targets**. Alloy never mounts the Docker socket, which would amount to root on the host.

| Signal from inventory | What Core configures |
|---|---|
| Container labels `prometheus.io/scrape`, `port`, `path`, or `wemanageit.metrics.*` | Scrape target with inventory labels. This also fixes today's unread `Discovery.Containers` flag for the agent path |
| Known images (postgres, mysql/mariadb, redis/valkey, nginx, traefik, caddy, rabbitmq, mongodb, haproxy, memcached, elasticsearch, kafka) | An **integration suggestion** on the Stack page: "Collect Postgres metrics". It turns on the embedded exporter, the dashboard template and the alert rules in one click |
| Apps with native `/metrics` (Traefik, Caddy, Gitea, …) | Suggested scrape, no exporter needed |
| Stack services with `OTEL_*` env, or with "Instrument" turned on | Inject `OTEL_EXPORTER_OTLP_ENDPOINT` and resource attributes on the next deploy (opt-in, shown in the diff) |
| Swarm services, Kubernetes pods | Same rules over the existing connections (later MR) |

Every target gets `wmi_environment`, `wmi_stack`, `wmi_service`, `container` and `wmi_asset` (the inventory key). Correlation then needs no setup.

### 3.7 Where the data lands

| Path | Choice |
|---|---|
| Metrics | Alloy `prometheus.remote_write` → Core `/ingest/v1/write` |
| Logs | Alloy → Core OTLP `/otlp/v1/logs`. Add a Loki push endpoint later only if pipelines need it |
| Traces | Edge → Gateway (tail sampling) → Core `/otlp/v1/traces` |
| Profiles | Alloy → Core profiles ingest → Pyroscope engine (section 3.11) |
| Then | Core's writer stamps scope labels, applies limits, and routes to Postgres or the active Victoria* / Jaeger engine (existing `routedWriter`) |

**Not direct to the Victoria\* add-ons.** That would skip the labels that keep one Server's data from another's, plus the limits and the dual-write during migration. If Core's ingest becomes the bottleneck, the first collector MR includes a load test. A "direct with Core-signed labels" path can come later if the numbers say so.

### 3.8 Security

| Topic | Design |
|---|---|
| Collector → Core auth | An **ingest token issued automatically** per collector, bound to its Server (or the instance for the Gateway), its signals and a series cap. Sealed in the deployment, never shown, rotated on every redeploy and every 30 days, and revoked on uninstall |
| TLS to Core | The collector trusts Core the same way the agent does (pinned, both, or public CA). The CA bundle ships in the config bundle |
| mTLS | v1: TLS + token. Later: Core issues the collector its own short-lived client certificate from the agent CA. Never the agent's own key: sharing it would widen what a compromised collector can do |
| Config integrity | Edge config travels in a signed agent task. A collector can't be pointed elsewhere without Core's key |
| Listeners | Edge OTLP only on loopback and the Docker bridge. Alloy UI only on loopback. Gateway public ports are opt-in and need TLS and app tokens |
| Container hardening | Non-root, read-only root filesystem, `cap_drop: ALL`, no Docker socket |
| Privileged features | eBPF profiling and Beyla need privileges. They are off by default, turned on per Server with sign-in confirmation, audited, and labelled as such |
| Secrets | Exporter credentials are sealed in the Stack. Log redaction stays in the agent; the collector gets the same redaction processor for OTLP logs |

### 3.9 Resource limits

There are **none on any add-on today**. The first MR adds `limits` to `addon.json` (memory, CPUs, pids), applied as Compose limits, for every add-on.

| | Gateway | Edge |
|---|---|---|
| Memory limit | 512 MiB | 256 MiB |
| CPU | 1.0 | 0.5 |
| `GOMEMLIMIT` | 80 % of the limit | 80 % |
| `memory_limiter` | Refuses at 75 %, sender retries | Same |
| Disk (WAL and queues) | 1 GiB cap | 256 MiB cap |

All of these are editable as parameters. Observe shows usage against the limit, and dropped or refused counts.

### 3.10 Upgrades

There is **no add-on upgrade flow today**, so we add one for all add-ons:

1. The catalog version rises, and the add-on card shows **Update Available** with the changes.
2. **Update** redeploys with the same parameters and the new pinned digest, then waits for health.
3. If health fails, it rolls back to the previous digest automatically.
4. Edge collectors update in **waves**: one canary Server first, then the rest in batches. They stop on the first failure.
5. The config renderer is tied to the Alloy version in the catalog, so a new Alloy can't get old syntax.

### 3.11 Where Pyroscope fits

| Part | Design |
|---|---|
| Collection | Alloy `pyroscope.scrape` for discovered Go/pprof endpoints and SDK pushes to the Gateway. `pyroscope.ebpf` for whole-host CPU profiles (privileged, opt-in) |
| Storage | **Pyroscope as a Core add-on**, the profile engine. Profiles are too heavy for Postgres to be the default |
| Licence | Pyroscope is **AGPL-3.0**. Run unmodified as a separate container, like any add-on, that is fine. Decision needed (section 6) |
| Query | A Pyroscope data source (built-in "WeManageIt profiles" when the add-on is in use, external Pyroscope too), scoped by the same labels |
| UI | Flame graph panel, Explore → Profiles, diff of two time ranges (for example before and after a deploy) |
| Correlation | Span ↔ profile through `span_id` labels in pprof, so a slow span opens its CPU profile |

---

## 4. Roadmap (MRs)

Each MR is shippable on its own. ★ = the first MR, built after approval.

### 4.1 Collector track

| # | MR | Contents | Needs | Size |
|---|---|---|---|---|
| ★ **C1** | **Alloy Gateway add-on + Collectors in Observe** | `alloy-gateway` catalog entry (pinned digest). Add-on `limits` for every add-on. Core-rendered config (collector plan → Alloy). Auto-issued ingest token. OTLP gRPC+HTTP and opt-in syslog → Core ingest. Observe → Ingestion → **Collectors** tab (live: state, config hash, throughput, drops, memory against the limit). Telemetry Storage shows it as connected. Fix the broken OTel snippet and add "Copy config for your own collector" (Alloy and OTel YAML). Load test of the ingest path | — | M–L |
| C2 | Add-on upgrades | Update Available, redeploy with health gate, rollback. All add-ons | — | M |
| C3 | Edge collectors | Per-Server switch, `compose-v2` deploy, reload through the agent, drift, waves, hardening | C1, C2 | L |
| C4 | Discovery and integrations | Inventory-rendered targets, image recipes (about 12), dashboard and alert templates per integration, Stack-page suggestions. Also fixes agent label discovery | C3 (agent part can go earlier) | L |
| C5 | Trace pipeline | Tail sampling, span metrics and service graph series on the Gateway, APM view per service, exemplars on charts, trace → logs / metrics buttons | C1 | M |
| C6 | **Profiles (Pyroscope)** | Pyroscope add-on, profile ingest and data source, flame graph panel, Explore → Profiles, diff view, `pyroscope.scrape`, opt-in eBPF, span ↔ profile | C3, C5 | L |
| C7 | eBPF auto-instrumentation | Beyla per Stack (opt-in, privileged): RED metrics and traces with no code changes | C3 | M |
| C8 | Frontend observability | Faro intake on the Gateway, per-website keys and CORS, web vitals, errors and sessions views, frontend → backend traces | C1, C5 | L |

### 4.2 Fix-ups and inventory advantage (can run in parallel with C1)

| # | MR | Contents | Size |
|---|---|---|---|
| F1 | Observe fix-ups | `AgentHTTP` wiring, target relabel, rollup aggregation, exemplar read path, CSV attachments | M |
| F2 | Live Observe | `useLive` on every Observe page, with live events for rules, silences, SLOs, sources, ingestion and storage | M |
| F3 | Inventory ↔ Observe | Metrics, Logs and Traces tabs (or links) on Server, Stack and container pages; "Related" in Explore; deploy annotations on every panel | M |

### 4.3 Grafana-parity track

| # | MR | Contents | Size |
|---|---|---|---|
| G1 | Provisioning as code | Loader for Git and instance YAML: data sources, folders, dashboards, rules | M |
| G2 | Notification policies and mute timings | Policy tree over Alerters and Incidents (with the Incidents owner), recurring mute timings | M |
| G3 | Dashboard extras | Playlists, kiosk/TV mode, tabs and conditional rows, XY chart, trend, candlestick, canvas | M–L |
| G4 | Drilldown apps | Queryless metrics, logs with pattern detection, traces and profiles drilldowns | L |
| G5 | Query depth | Native histograms, remote_write 2.0, TraceQL structural operators and pipelines, LogQL gaps | M–L |
| G6 | Actions from signals | Alert or panel → restart, roll back, remediate, through approvals and audit | M |
| G7 | SLO extras | SLO template, SLO from a monitor, error-budget deploy gates | S–M |
| G8 | Scripted synthetic checks | Multi-step HTTP, then browser checks from agent vantage points | L |
| G9 | More data sources | MS SQL, Graphite, Azure Monitor, Google Cloud Monitoring, Zipkin | M each |
| G10 | Kubernetes monitoring app | Cluster, node and workload views over the existing connection | M |
| G11 | Report rendering | Optional renderer add-on for PNG/PDF | M |

### 4.4 Suggested order

1. **Now:** C1 (approved first MR) in parallel with F1, F2 and F3.
2. **Next:** C2, then C3 and C5 in parallel, then C4.
3. **Then:** C6 Pyroscope, then G1, G2 and G6.
4. **Later:** C7, C8, and the G3–G11 items by demand.

---

## 5. What C1 will look like (the build after approval)

- `internal/modules/addons/catalog/alloy-gateway/` (`addon.json`, `compose.yaml`), with Alloy pinned by digest and a `limits` block.
- `addon.json` gains `limits`. The catalog check enforces sane values, and Compose limits are rendered for every add-on.
- `internal/modules/observability/collectors.go`:
  - the collector plan, the Alloy renderer, the OTel YAML renderer;
  - token issue and rotation;
  - status from Alloy self-metrics.
- Routes:
  - `GET /api/observe/collectors`;
  - `GET /api/observe/collectors/{id}/config` (admin; secrets shown as references);
  - `POST /api/observe/collectors/render` (for "Copy config"). Spec and clients regenerated.
- Web: Ingestion → **Collectors** tab with live updates, the fixed snippet, and a "Connected" state on the add-on card and in Telemetry Storage.
- Tests:
  - renderer golden files;
  - token scope;
  - an end-to-end check that Alloy forwards OTLP into Core in the running app (TLS=off).
- Docs: `docs/ADDONS.md`, `docs/OBSERVABILITY.md` and the design doc's row "Grafana Alloy / Agent: Replaced" → "Managed".

---

## 6. Decisions for Kyle

| # | Question | My recommendation |
|---|---|---|
| 1 | Alloy, the OTel Collector, or both? | **Alloy**, with OTel YAML export through the same plan |
| 2 | Edge collectors: add to the agent or replace its collection? | **Add.** The agent keeps the basics; offer "Alloy collects everything" as an option |
| 3 | Pyroscope is AGPL-3.0. OK as an unmodified add-on container? | **Yes.** The alternative, a native profile store, is L+ |
| 4 | Gateway exposure for apps outside your Servers (and later Faro): its own TLS port, or through Core's address? | **Through Core's address** (`/otlp` gRPC via the Gateway behind Core's proxy) so there's one public endpoint |
| 5 | Start F1–F3 in parallel with C1? | **Yes.** F3 is the cheapest way to look better than Grafana |
