# Platform: deployment, hosting and observability

> **Status:** Built (v1.19.0; the `platform/*` branches merged through !190). User docs: [Deploying Core](../DEPLOYMENT.md), [Native installation](../NATIVE.md), [High availability](../HIGH-AVAILABILITY.md), [Configuration as code](../CONFIGURATION.md), [Kubernetes operator](../OPERATOR.md), [Prometheus metrics](../METRICS.md), [Tracing and OpenTelemetry](../TRACING.md), [Workers](../WORKERS.md).

Status: in progress on `platform/master`. Each feature lands through its own merge request into that branch; the master merge request into `main` lists them.

This note covers the two remaining Platform sections of the [feature checklist](../FEATURE-CHECKLIST.md#platform): **Deployment and hosting** and **Observability**. Requirements come from Windmill's self-hosting, infrastructure-as-code, high-availability, OpenTelemetry, error-handling and critical-alert documentation. As everywhere in WeManageIt, a product name says where a requirement came from, not that WeManageIt is compatible with it.

## Rules for the whole section

- **Core stays lean.** No OpenTelemetry SDK, Prometheus client or Kubernetes client library: the metrics exposition, the OTLP/HTTP JSON exporter and the operator's Kubernetes calls are small hand-written encoders over `net/http`. The agent binary is untouched (its CI size guard stays green), and anything heavy is a separate binary or an optional component.
- **The database pool is not for long holds.** A recent outage was pool starvation. Loops that hold an advisory lock use `platform.LockConn` (a connection outside the pool); every query is bounded by a context with a timeout; new background loops never wait on each other through the pool.
- **Off by default, visible when on.** Metrics scraping, trace and log export, and log archiving send nothing until an administrator turns them on. Settings show where data goes and the last success or error.
- **Secrets stay sealed.** Exporter headers, scrape tokens and storage keys are encrypted with the vault, shown once, and audited when changed.

## Work items

| Merge request | Checklist items | Summary |
|---|---|---|
| Prometheus metrics | WMI-1013 | `/metrics` in the Prometheus text format: HTTP requests, executions, agents, runtime and process, backups. Off until a scrape token is issued, or loopback-only. |
| Queue and concurrency | WMI-1012 | Queue delay (waiting age, start delay percentiles) and concurrency per Core and worker group, with history and a chart on Workers. |
| Critical alerts | WMI-1019 | Instance and worker failures (pool starvation, stopped dispatcher, lost workers, unserved tags, failing background loops, low disk) raised as critical alerts to Alerters and a banner for administrators, with acknowledgement. |
| Workspace error handlers | WMI-1017 | An Action per workspace that runs when any run in the workspace fails, with the failure as its arguments, and per-item opt-out. |
| Tracing and OpenTelemetry | WMI-1014, WMI-1015 | Spans for requests, executions and outbound HTTP (W3C `traceparent`), exported with service logs over OTLP/HTTP. |
| Service log archive | WMI-1016 | Compressed hourly archives of service logs in S3-compatible storage before retention prunes them. |
| Container platforms | WMI-0668, WMI-0671, WMI-1031 | Docker Swarm stack, plain Kubernetes manifests and AWS Fargate (ECS) definitions, checked by tests against Core's configuration. |
| Native packages | WMI-0672 | Core release archives for Linux, Windows and macOS with the web app, a systemd unit, a Windows service and a launchd job. |
| Replicas and high availability | WMI-1034, WMI-1035 | Several Cores share one database (`WMI_HA=on`): an elected active Core runs the background work and agents, hot standbys forward requests to it and take over through a PostgreSQL advisory lock, workers scale on their own, and PostgreSQL failover is followed through multi-host URLs. See [High availability](../HIGH-AVAILABILITY.md). |
| Instance administration | WMI-1036 | Super administrators see and change every workspace's settings in one place, with defaults for new workspaces. |
| Declarative configuration | WMI-1037, WMI-1038 | Instance and worker configuration as YAML, exported and applied with a plan through the API and `wmi instance`. |
| Kubernetes operator | WMI-1039 | `wmi operator` reconciles `WeManageIt` and `WorkerGroup` custom resources into a Core through its API. |

Each merge request carries its own design detail, tests, documentation, OpenAPI and client updates, and checklist ticks.
