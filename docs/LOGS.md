# Logs and inspection

## Container logs

**Infrastructure → Containers → Logs** opens a log viewer for a container. Docker does the selection, Core does the search:

- **Lines**: the last 100, 500 (default), 1,000, 5,000 or 10,000 lines.
- **Time range**: any time, or the last 15 minutes, hour, 6 hours, 24 hours or 7 days. The API also takes `since` and `until` as durations (`15m`, `2h`, `7d`) or RFC 3339 times.
- **Stream**: stdout and stderr, or one of them.
- **Search**: a substring, or a regular expression (RE2 syntax), optionally ignoring case. **Hide matches** inverts the search. Matches are highlighted, and the viewer shows how many of the lines read matched.
- **Timestamps** on or off, **Follow** (refresh every 3 seconds) and **Download** as a `.log` file.

When the line count is reached, the viewer says older lines exist.

## Compose service logs

**Infrastructure → Compose Stacks → Services → All Logs** or a service's **More → Logs** merge the logs of the stack's containers in time order, like `docker compose logs`. Each line starts with its container name. The same options apply, plus a service filter. The newest lines across all containers are kept.

**Infrastructure → Docker Swarm → a service → Logs** reads `docker service logs` across the service's tasks with the same options, each line prefixed with its task and node. See [Docker Swarm](SWARM.md#services).

## Other logs

- **Overview → Service Logs** shows Core's and its workers' own log ([Service logs](WORKERS.md#service-logs)).
- **Observe → Logs Browser** and **Observe → Explore** query logs kept over time: agents' journal and container logs, log files you allow, Core's service logs and OpenTelemetry logs, in LogQL ([Observability](OBSERVABILITY.md)). The viewers above read Docker live instead.
- [Search](SEARCH.md#logs-executions-and-history) (`in:logs`) searches service logs, a container's logs and the Observe log store together.

## Core's own log

Core writes its own log to standard error (on a Windows service, `core.log` in the data directory), and the same lines go to **Overview → Service Logs**. Two settings, read when Core starts, decide what is written and how:

| Variable | Values | Default |
|---|---|---|
| `WMI_LOG_LEVEL` | `debug`, `info`, `warn` (or `warning`), `error`: the least severe line written | `info` |
| `WMI_LOG_FORMAT` | `text` (`time=… level=INFO msg="…" key=value`) or `json` (one JSON object per line, for log collectors) | `text` |

Any other value stops Core at startup with a message naming the setting. Service Logs keep `info` and above whatever the level, so `debug` adds lines only to standard error.

**Requests.** Core logs a line named `Request` when a request ends, with `request_id`, `method`, `route` (the route that answered, such as `GET /api/jobs/{id}`) or `path` (for the web app's own files and unknown paths), `status`, `bytes`, `duration_ms` and `remote` (the client's address). Answered requests are `debug`, refused ones (4xx) `info` and failures (5xx) `error`, so at the default level only requests that went wrong are logged; set `WMI_LOG_LEVEL=debug` for every request. A request whose handler crashes answers 500 and logs an `error` line with the stack.

**Request IDs.** Every response has an `X-Request-ID` header, and error responses repeat it as `request_id` (`{"error": "…", "request_id": "…"}`). Quote it when reporting a problem. To find what happened, search Core's log or **Overview → Service Logs** for that ID. A request that arrives with its own `X-Request-ID` of 8–64 letters, digits, `-` or `_` (as many reverse proxies add) keeps it, so the proxy's log and Core's share the ID; any other value is replaced. A standby Core forwards the ID to the active Core with the request ([High availability](HIGH-AVAILABILITY.md)). To see where a slow request's time went, read its `Server-Timing` header ([Request timing](API.md#request-timing)).

**What is never logged.** Request lines carry no query strings, headers, cookies or bodies, and public link tokens are cut from paths (`/s/…`). Any field whose name says it holds a password, secret, token, cookie, credential or authorization is written as `[redacted]`.

**Errors in the app.** When the web app or WeManageIt Desktop catches an error, it can report it to Core (`POST /api/client-errors`), which logs a `warn` line named `Client error` with `user_id`, `request_id`, `message`, `stack`, `component_stack`, `url` (without its query string), `user_agent` and `app_version`. Reports are cut to size, cleaned of line breaks, limited per person and not stored anywhere but the log ([API](API.md)). They are not audit entries: the [audit trail](AUDIT.md) records what people did, so an accepted report is not in **Overview → Activity**. To find one, search the log for its `request_id` or for `Client error`. A report refused for permission is still recorded as `access.denied`.

**How lines are structured.** Every line Core writes has a fixed message, such as `Backup failed`, and the details as named fields: snake_case names such as `server_id`, `job_id` and `addr`, the error in `error`, and `request_id` when the line belongs to a request. Search or filter on a field rather than on the message's wording. Levels follow meaning: `error` for failures, `warn` for recoverable or unusual events and retries, `info` for routine events such as startup, and `debug` for detail. The agent writes the same kind of lines to its own standard error.

Lines from libraries Core uses that write plain log lines get the level their words suggest: `error` for failures and errors, `warn` for warnings and retries, otherwise `info`.

## Inspection

**Inspect** shows a container's full Docker inspection. Environment variable values are masked (`KEY=••••••`), since they often hold passwords and tokens. Administrators can **Reveal Values**, which is recorded in Activity as `container.inspect.reveal`. Every inspection is audited.

## Who can see what

**Settings → People & Access → Container Access** decides:

| Setting | Choices | Default |
|---|---|---|
| Who Can Read Logs | viewers and above, operators and above, administrators | operators and above |
| Who Can Inspect Containers | viewers and above, operators and above, administrators | administrators |
| Never reveal environment values in inspections | on or off | off: administrators may reveal |

The server enforces these settings for container logs, Compose service logs and inspections, whether through the browser, the API or API keys. Changes are audited. On top of the role, a [resource permission](PERMISSIONS.md#resource-permissions) with the specific **Logs** or **Inspect** permission lets someone read one server's or stack's logs or inspections; such a request never reveals masked values. In resource mode, these permissions are required.

## API

| Method | Path | Notes |
|---|---|---|
| GET | `/api/environments/{id}/containers/{container}/logs` | `tail`, `since`, `until`, `stream`, `timestamps`, `q`, `regex`, `ignoreCase`, `invert` |
| GET | `/api/stacks/{id}/logs` | the same, plus `service` |
| GET | `/api/environments/{id}/containers/{container}/inspect` | `reveal=true` for administrators |

Log responses are `{logs, lines, matched, limited}`.

## Verification

Go tests cover option parsing (tails, durations, streams, invalid regular expressions), Docker's query, merged ordering, literal and regular-expression search, inversion and masking. The server tests use a TLS Docker fixture with multiplexed log frames and check:

- the default and configured log roles, and the inspect role
- searches across containers and services, and the newest-lines limit
- masking for every role, reveal for administrators only, the never-reveal setting, and the reveal audit entry

Browser checks drive the log viewer's search, highlighting, line count and time range, inspection reveal, and the access settings. Live acceptance is tracked by LOGS-LIVE.
