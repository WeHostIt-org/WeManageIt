# Tracing and OpenTelemetry

Core can send its traces and service logs to an OpenTelemetry collector, such as the OpenTelemetry Collector, Grafana Alloy or Tempo, Jaeger, Honeycomb, Datadog or Elastic. It uses OTLP over HTTP with the JSON encoding. Export is **off until an administrator turns it on**. While it is off, nothing is sent to a collector, API requests are not traced, and outbound requests carry no trace headers.

Separately, Core keeps its own telemetry in the [Observe](OBSERVABILITY.md) area whether or not export is on: its service logs, and at least 10 % of the traces it starts (executions; API and outbound requests only while export is on), shown under **Observe → Traces** and kept 3 days by default. The `localTraces` setting of `PUT /api/observe/settings` turns that off. Collectors that send OTLP to Core are described in [Observability](OBSERVABILITY.md#ingestion).

## What is traced

| Span | Kind | Attributes |
|---|---|---|
| Each API request, named by its route pattern (such as `GET /api/jobs/{id}`). Static files of the web app are left out. | server | `http.request.method`, `http.route` (the pattern, never the path, which can carry tokens such as `/hooks/{token}`), `http.response.status_code`. 5xx responses are errors. |
| Each execution Core runs (`execution stack.deploy`, `execution action.run` …), from start to final state. | internal | `wmi.execution.id`, `wmi.execution.kind`, `wmi.execution.state`. Failed and cancelled runs are errors. |
| Each **outbound HTTP request**: alerters and webhooks, registries, Git providers, ACME, plugin catalogs, telemetry, and anything else that uses Go's default transport, plus the registry, Git provider and promotion clients. | client | `http.request.method`, `url.full` (scheme, host and port only: user information, paths and queries can carry credentials, as in Slack webhook paths or `?token=`), `server.address`, `server.port`, `http.response.status_code`. Errors and 5xx answers are errors. |

Spans nest: an execution's outbound requests are its children, and a request's work is the request's child.

Spans never record request or response headers (such as `Authorization` or `X-API-Key`) or bodies. Tracing an outbound request wraps the client's own transport, so its dialer and checks stay in force: clients that refuse private or cloud metadata addresses still refuse them.

A request with a W3C `traceparent` header continues the caller's trace. Outbound requests carry a `traceparent` header while export is on, so services that trace too join the same trace. Agents, workers and direct Docker or Kubernetes connections use clients of their own and are not traced yet.

## Logs

Service logs (Core's log and its workers'; see [Service logs](WORKERS.md#service-logs)) go to the collector as log records:

- `severityText` and `severityNumber` follow the line's level: INFO 9, WARN 13, ERROR 17.
- The source is in `wmi.source`.
- Lines written during a traced operation carry its trace and span IDs.

Every span and log record carries the resource attributes `service.name` (default `wemanageit`), `service.version` and `service.instance.id` (the host name).

## Settings

**Settings → Observability → OpenTelemetry** (administrators):

- **Collector endpoint**: the collector's OTLP/HTTP base address, such as `https://otel.example.org:4318`. Traces go to `/v1/traces` and logs to `/v1/logs`.
- **Headers** sent with every export, such as `Authorization: Bearer …` or a vendor's API key header. Values are stored encrypted, are never shown again, and are kept when left empty. A header left out is removed.
- **Service name**, and **Sample traces (%)**: the share of traces Core starts that are exported. Traces whose caller sampled them are always followed.
- **Export traces**, **Export service logs**, then **Turn Export On** (**Turn Export Off** stops it).
- **Send a Test** sends one span and one log record at once and reports the collector's answer.

The panel shows what this Core sent and dropped, its last export and its last error. Changes are recorded in Activity (`opentelemetry.settings`). Other Cores sharing the database pick up changes within 30 seconds.

## Limits

- Spans and log records are sent every 5 seconds, or sooner once 512 are waiting, at most 512 per request, with a 10-second timeout.
- Each kind is buffered up to 4,096. Beyond that, and for batches the collector refuses, records are **dropped and counted**, so a collector that is down never grows Core's memory or slows requests.
- The exporter's own requests are never traced.
- There is no SDK: `internal/tracing` is a small encoder, so Core carries no OpenTelemetry dependency.

## API

See the [OpenAPI contract](openapi.json): `GET`/`PUT /api/opentelemetry` and `POST /api/opentelemetry/test` (administrators).

## Verification

`internal/tracing` tests run against a fake collector. They cover:

- the traceparent format
- server, internal and client spans nesting under a caller's trace
- no credential from a URL's user information, path or query, a request header, a failed request's error or a route's path reaching the collector
- the traceparent sent onward
- a traced client whose dialer refuses cloud metadata addresses still refusing them
- log records carrying their span
- resource attributes and headers
- parent-based ratio sampling
- a refused batch dropped with its error
- the bounded buffer
- nothing recorded or sent while export is off

`internal/server` `TestOpenTelemetryExport` covers:

- validation
- header values sealed and never shown, kept or removed
- the version check
- the test export
- a request continuing its caller's trace
- an execution span
- access and audit
