# Prometheus metrics

Core serves its own metrics at `GET /metrics` in the Prometheus text exposition format (version 0.0.4): HTTP requests, executions, agents, workers, backup outcomes, the database pool and the Go runtime. It is **off until an administrator turns it on**. While it is off, `/metrics` answers 404 like any unknown path.

This is separate from the [uptime metrics](STATUS.md) at `GET /api/uptime/metrics`, which describe the services Status monitors and are read with an API key.

Independently of `/metrics`, Core writes the same series every 15 seconds into its own [Observe](OBSERVABILITY.md) store, labelled `job="wemanageit"` and `instance` (the host name), so they can be queried and alerted on there without a scraper. The `selfMetrics` setting of `PUT /api/observe/settings` turns that off.

## Turning it on

Under **Settings → Observability → Prometheus Metrics**, an administrator:

1. **Issues a scrape token** (**Issue Scrape Token**). The `wmm_…` token is shown once. Only its SHA-256 digest is stored. Issuing another (**Replace Scrape Token**) replaces the first; **Revoke Token** removes it.
2. Optionally **allows scrapes from this machine without the token**, for a scraper on Core's own host. Only connections from `127.0.0.1` or `::1` count, and only when they carry no `X-Forwarded-For`, `Forwarded` or `X-Real-IP` header. A reverse proxy on the same host forwards requests from anywhere, so its requests never count as local. When Core serves HTTPS, its loopback listener (`LOCAL_ADDR`, 127.0.0.1:8081 by default) answers `/metrics` over plain HTTP too.
3. Optionally lists **allowed networks**: addresses or CIDR ranges, at most 32. When the list is not empty, a scrape from any other address is refused, even with the token. Behind a reverse proxy, Core sees the proxy's address, so list the proxy, not the scraper.
4. Selects **Turn Metrics On** (after **Save Access** for the two options above). This needs a token or loopback scrapes.

**Show What Is Served** previews exactly what a scrape returns. Changes to the settings and tokens are recorded in Activity (`metrics.settings`, `metrics.token.issue`, `metrics.token.revoke`). The panel also shows when this Core was last scraped and from where.

A refused scrape gets `401` with `WWW-Authenticate: Bearer`. It is counted in `wmi_metrics_scrapes_total{result="denied"}`.

### Prometheus configuration

```yaml
scrape_configs:
  - job_name: wemanageit
    scheme: https
    metrics_path: /metrics
    authorization:
      type: Bearer
      credentials_file: /etc/prometheus/wemanageit-token
    static_configs:
      - targets: ["manage.example.org"]
```

When Core uses a certificate from its local authority, add `tls_config: { ca_file: … }` with the authority from **Settings → Security → HTTPS Certificate**.

## What is exposed

Label values are route patterns, kinds, tags, group and policy names, and server names and IDs. They are never request paths, people, addresses or secrets. Each counter and histogram keeps at most 2,000 label combinations. Beyond that, values are counted under `other`.

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `wmi_http_requests_total` | counter | `route`, `code` | Requests answered, by the route pattern that matched (such as `GET /api/jobs/{id}`; `unmatched` otherwise) and status code. WebSocket upgrades count as `101` when they end. |
| `wmi_http_request_duration_seconds` | histogram | `route` | Response time. |
| `wmi_http_requests_in_flight` | gauge | | Requests being answered now. |
| `wmi_executions` | gauge | `state`, `tag`, `where` | Executions pending, or running on `core` or a `worker`, by worker tag (`""` is untagged). |
| `wmi_execution_oldest_pending_seconds` | gauge | `tag` | How long the oldest execution that could start has waited. |
| `wmi_executions_finished_total` | counter | `kind`, `state`, `where` | Executions that ended: succeeded, failed or cancelled. |
| `wmi_execution_duration_seconds` | histogram | `kind`, `where` | How long they ran. Executions that never started (expired) are counted but not timed. |
| `wmi_agents` | gauge | `state`, `mode` | Enrolled agents: online, offline or revoked; standard or async. |
| `wmi_agent_up` | gauge | `agent`, `name` | 1 while a server's agent is connected (asynchronous agents: within twice their check-in interval plus a minute). |
| `wmi_agent_last_seen_timestamp_seconds` | gauge | `agent`, `name` | When it was last heard from. |
| `wmi_workers` | gauge | `group`, `state` | Remote workers, alive or lost (no heartbeat for a minute). |
| `wmi_worker_running`, `wmi_worker_slots` | gauge | `group` | Executions a group's live workers run, and can run at once. |
| `wmi_backup_runs_total` | counter | `outcome` | Backup policy runs that ended: succeeded, partial, failed or cancelled. |
| `wmi_backup_policy_enabled` | gauge | `policy` | Whether each policy is enabled. |
| `wmi_backup_last_run_timestamp_seconds`, `wmi_backup_last_run_succeeded` | gauge | `policy` | When the last run ended, and whether it succeeded. |
| `wmi_backup_last_success_timestamp_seconds` | gauge | `policy` | When the policy last succeeded. Alert on its age. |
| `wmi_flow_runs_total` | counter | `workspace`, `flow`, `flow_id`, `kind`, `state` | Production Flow runs that ended: succeeded, failed or cancelled. Each retry attempt is a run; tests are not counted. `kind` is `graph` (Builder Flows) or `openflow` (Outline Flows). |
| `wmi_flow_run_duration_seconds` | histogram | `workspace`, `flow`, `flow_id`, `kind` | Running time of those runs. Time waiting for an Approval or a Wait is left out. |
| `wmi_flow_time_saved_seconds_total` | counter | `workspace`, `flow`, `flow_id`, `kind` | Time saved by successful runs, from each Flow's time saved per run. |
| `wmi_db_pool_connections` | gauge | `state` | Pooled database connections: acquired, idle or constructing. |
| `wmi_db_pool_max_connections` | gauge | | The pool's limit (`DATABASE_MAX_CONNS` or `pool_max_conns`). |
| `wmi_db_pool_acquires_total`, `wmi_db_pool_empty_acquires_total`, `wmi_db_pool_canceled_acquires_total`, `wmi_db_pool_acquire_seconds_total` | counter | | Connections taken; taken when none was idle; waits abandoned because their request ended; time spent waiting. A rising abandoned count means a starved pool. |
| `wmi_build_info` | gauge | `version` | Always 1. |
| `wmi_metrics_scrapes_total` | counter | `result` | Scrapes answered (`ok`) and refused (`denied`). |
| `wmi_crowdsec_active_decisions` | gauge | `source`, `origin`, `type` | Active [CrowdSec](CROWDSEC.md) decisions per Server or connection. |
| `wmi_crowdsec_alerts_24h` | gauge | `source` | CrowdSec alerts in the last 24 hours. |
| `wmi_crowdsec_bouncer_lag_seconds` | gauge | `server`, `bouncer` | Seconds since a bouncer last pulled decisions. |
| `wmi_crowdsec_decisions_by_scenario` | gauge | `scenario` | Active decisions by scenario, community blocklists left out (top 50). |
| `wmi_proxy_requests_5m` | gauge | `server`, `class` | [Proxy](FIREWALL.md#pangolin-and-traefik) requests in the last 5 minutes, by status class (`2xx` to `5xx`). Read from the stored per-minute counts on each scrape. |
| `wmi_proxy_refused_5m` | gauge | `server`, `kind` | Proxy requests refused in the last 5 minutes: `denied` (403), `auth_failed` (401) or `rate_limited` (429). |
| `wmi_proxy_response_ms_avg_5m` | gauge | `server` | Mean proxy response time in milliseconds over the last 5 minutes. |
| `wmi_netflow_bytes_5m` | gauge | `server`, `direction` | [Traffic](FIREWALL.md#traffic) bytes in the last 5 minutes, by direction (`in` received, `out` sent). The prefix is `wmi_netflow_` because `wmi_flow_` belongs to Automation Flows. |
| `wmi_netflow_connections_5m` | gauge | `server` | New connections seen by traffic sampling in the last 5 minutes. |
| `wmi_netflow_remotes_5m` | gauge | `server` | Distinct remote addresses in the last 5 minutes. |
| `wmi_netflow_sample_ms` | gauge | `server` | Wall time of the Server's last traffic sample on the agent, in milliseconds. |
| `wmi_netflow_sample_cpu_ms` | gauge | `server` | Agent CPU time used by the last traffic sample, in milliseconds. |
| `wmi_netflow_sampler_memory_bytes` | gauge | `server` | Memory the agent's traffic sampler keeps between samples (an estimate). |
| `wmi_netflow_new_destinations_24h` | gauge | `server` | New destinations (`new_destination` events) in the last 24 hours. |
| `go_*`, `process_*` | | | The Go runtime (goroutines, memory, garbage collection) and, on Linux, the process's CPU time, resident memory and file descriptors, under the names the official client library uses. |

Counters are per Core process and start from zero when Core restarts, except the `wmi_flow_*` ones: they are lifetime totals read from the database, so they survive restarts and every replica reports the same values (aggregate them with `max without(instance)`, not `sum`). `flow_id` keeps a Flow's series when it is renamed; every Flow is exported from its creation, at 0 until it runs, up to 5,000 Flows. How runs are counted, and the **Flow Insights** dashboard template built on these series, are in [Flow Insights](FLOW-INSIGHTS.md). Gauges read from the database (executions, agents, workers, backups) are read on each scrape. Each read has a 3-second limit, and the whole scrape has 10 seconds. A source whose tables do not exist yet is left out rather than reported as zero.

### Example alerts

```yaml
- alert: WeManageItBackupStale
  expr: time() - wmi_backup_last_success_timestamp_seconds > 2 * 86400
- alert: WeManageItAgentDown
  expr: wmi_agent_up == 0
  for: 10m
- alert: WeManageItQueueWaiting
  expr: wmi_execution_oldest_pending_seconds > 600
- alert: WeManageItFlowFailing
  expr: increase(max without(instance) (wmi_flow_runs_total{state="failed"})[1h:]) > 3
- alert: WeManageItPoolStarved
  expr: increase(wmi_db_pool_canceled_acquires_total[5m]) > 0
```

## API

See the [OpenAPI contract](openapi.json). All operations require an administrator.

- `GET /api/metrics/settings`, `PUT /api/metrics/settings` (`enabled`, `loopback`, `networks`, `version`; 409 when the settings changed).
- `POST /api/metrics/token` returns the new token once; `DELETE /api/metrics/token` revokes it.
- `GET /api/metrics/preview` returns what `/metrics` serves now.

## Verification

`internal/metrics` tests cover the text format (HELP and TYPE once per family, cumulative buckets with `+Inf`, `_sum` and `_count`, label and help escaping), the series limit and the runtime names. `internal/server` `TestPrometheusMetrics` runs a real Core on PostgreSQL. It covers: 404 while off; turning on without a token refused; the token stored only as a digest; wrong and missing tokens refused; request, execution, agent, worker, backup, pool and runtime series; pending executions with their age; network limits that apply even with the token; loopback scrapes without the token but not when forwarded; revocation; administrator-only settings and preview; and audit records.
