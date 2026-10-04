# API integration

The **API** page is an interactive reference for the implemented management modules. Search by path/action/method, filter by module, inspect request/response schemas, enter parameters and send a request to the current workspace. Mutations require an explicit review checkbox. Responses can contain secrets; the explorer keeps credentials and responses in component memory, clears them on leaving the page, and limits displayed responses to 100,000 characters.

## HTTP contract

- Authenticated download: `GET /api/openapi.json`, or **OpenAPI 3.1** in the explorer.
- Offline contract: [openapi.json](openapi.json). It contains all 101 registered management operations in this checkout, with request/response schemas, action enums, permissions, errors, authentication and job pagination.
- Regenerate after changing the contract: `go run ./cmd/openapi -out docs/openapi.json`.
- Validate: `go test ./internal/modules/api`, then `cd web && npm run test:openapi`. CI checks route coverage, schema references, export freshness and OpenAPI validity.

The contract is OpenAPI 3.1.0 with JSON Schema 2020-12 semantics. It can be consumed by compatible client generators. Docker inspection and WebAuthn payloads retain extensible objects because their protocols define additional fields. Generated clients must still handle errors and asynchronous execution; an official language SDK is separate work.

The current HTTP prefix remains `/api`; the contract's `info.version` identifies the documented interface, not a separate versioned URL. Additive fields are allowed. Clients should tolerate new response properties and check status codes. Request decoding rejects unknown fields on normal management mutations. Most reads return bounded or small complete lists; only executions currently support cursor pagination (`state`, `before`, 50 items, `nextCursor=0` at the end).

This is the WeManageIt API, not Komodo or Portainer protocol compatibility. The contract covers registered `/api` management routes, including authentication; `/healthz`, OAuth browser callbacks, signed provider webhooks (`/hooks/*`) and the outbound agent protocol (`/agent/v1/*`) have separate transport contracts in [API.md](API.md), [AUTHENTICATION.md](AUTHENTICATION.md), [GIT.md](GIT.md), [PROCEDURES.md](PROCEDURES.md) and [AGENT-SETUP.md](AGENT-SETUP.md). Modules on unmerged branches, including Resource Sync, are not advertised as available by this checkout's contract. Kubernetes proxying remains unimplemented.

## Authenticate an integration

Create a key under **Security → API keys** while recently signed in. Choose a role and an expiry of 1–365 days. The key is returned once. Its effective permissions cannot exceed its owner's current permissions. Revocation, expiry, owner disablement and role changes apply to HTTP requests and WebSocket operations. These are role-level keys, not per-resource permission grants.

Send `Authorization: Bearer <key>` over HTTPS. Identity/security endpoints require a browser session; keys cannot create other keys, change account credentials or configure authentication. Keys and session cookies are alternatives; an Authorization header takes precedence. Do not place credentials in URLs. All mutations require `X-WMI-Request: 1`; browser origins must match the workspace host.

Examples below assume `WMI_URL` and `WMI_API_KEY` are set in your shell. Keep the key out of source control and application logs.

```sh
# Current effective identity
curl --fail-with-body "$WMI_URL/api/me" \
  -H "Authorization: Bearer $WMI_API_KEY"

# List the newest running executions
curl --fail-with-body "$WMI_URL/api/jobs?state=running" \
  -H "Authorization: Bearer $WMI_API_KEY"

# Queue a reviewed Procedure version. Replace the placeholders first.
curl --fail-with-body -X POST "$WMI_URL/api/procedures/PROCEDURE_ID/run" \
  -H "Authorization: Bearer $WMI_API_KEY" \
  -H 'X-WMI-Request: 1' -H 'Content-Type: application/json' \
  --data '{"version":1}'
```

A `202` response means accepted, not completed. Save its job ID and `Location`, then poll that job or subscribe over WebSocket. A canceled HTTP request or disconnected socket does not undo a queued operation. Inspect history before retrying after a network failure. Request IDs do not deduplicate mutations. Resource locks reject overlapping deployments; version/revision checks reject stale resource edits. There is no blanket automatic retry or idempotency guarantee.

## WebSocket protocol

Connect to `wss://YOUR_HOST/api/ws` with subprotocol **`wmi.v1`**. Browser clients use their HttpOnly session cookie and must supply a matching Origin (the browser does this automatically). Machine clients send their bearer key in the upgrade request's Authorization header; they may omit Origin. Query strings are rejected, and credentials cannot be sent in frames. Account-security operations, recursive WebSocket calls, callbacks, agent traffic and webhooks are unavailable through this transport.

Every request frame is a JSON object with a nonempty string `id` (up to 64 characters), `type`, and—for requests/subscriptions—`method` and `path`. `body` is a JSON value, not a JSON-encoded string. Unknown envelope fields, binary frames and malformed JSON close the connection.

```json
{"id":"inventory-1","type":"request","method":"GET","path":"/api/environments"}
```

```json
{"id":"run-1","type":"request","method":"POST","path":"/api/procedures/PROCEDURE_ID/run","body":{"version":1}}
```

Responses echo the request ID, HTTP status and parsed HTTP body. Accepted jobs also include `location`:

```json
{"id":"run-1","type":"response","status":202,"body":{"id":"JOB_ID","state":"pending"},"location":"/api/jobs/JOB_ID"}
```

The abbreviated body above illustrates the envelope; actual jobs include their timestamps, actor and other fields described in OpenAPI. Ordinary operations support GET, POST, PUT and DELETE. They execute sequentially per connection through the same HTTP handlers, role checks, auditing, validation and resource locks. The transport supplies the request-protection header after validating the upgrade origin; callers cannot override forwarded credentials or inject arbitrary headers. Each dispatched operation has a 30-second context deadline. Requests that exceed the 3 MiB response limit return 413; use HTTP for larger responses.

To watch one job:

```json
{"id":"watch-1","type":"subscribe","method":"GET","path":"/api/jobs/JOB_ID"}
```

The server sends an immediate `type: "snapshot"` reply containing the current job. It checks every two seconds and sends another snapshot only when the serialized body changes. Snapshots include bounded output; this is current-state delivery, not an event log, and rapid intermediate states may be coalesced. A successful new subscription replaces the previous one. A failed subscription leaves the existing subscription intact. Send `{"id":"stop-1","type":"unsubscribe"}` to remove it. A terminal job remains available until you unsubscribe or disconnect.

Credentials are revalidated on every dispatched operation and every two seconds while idle. Losing job-read permission emits a 403 snapshot and ends the subscription; credential expiry/revocation or session logout emits a 401 and closes the connection. An idle authentication failure has an empty `id`. A request already accepted can finish under the normal execution system's authorization rules.

Limits: four connections per user, 64 per server, one subscription per connection, 2 MiB inbound frames, 10-second write deadlines, 30-second heartbeat pings with a 5-second pong deadline and a 15-minute connection lifetime. Reconnect manually and read the latest state; there is no resume cursor, event replay or automatic mutation retry. Failed upgrades use HTTP errors (including 401/403/429); malformed/unsupported frames use standard WebSocket close codes.

Browser example (run only on your workspace origin):

```js
const socket = new WebSocket(
  `${location.protocol === "https:" ? "wss:" : "ws:"}//${location.host}/api/ws`,
  "wmi.v1",
);
socket.onopen = () => socket.send(JSON.stringify({
  id: "inventory-1", type: "request", method: "GET", path: "/api/environments",
}));
socket.onmessage = event => console.log(JSON.parse(event.data));
// Explicitly close when finished. Never log credentials or sensitive job output.
```

## Reverse proxy and development

Preserve the public Host, forward the WebSocket upgrade, and terminate TLS at the trusted proxy. Do not put the key into proxy URLs or logs. With secure cookies enabled, browser WebSocket origins must use HTTPS. The Vite development proxy has `ws: true` for `/api`; use the same browser origin as the UI.

Example Nginx location (inside your existing TLS server):

```nginx
location /api/ws {
    proxy_pass http://127.0.0.1:8080;
    proxy_http_version 1.1;
    proxy_set_header Host $http_host;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_read_timeout 75s;
}
```

## Verification and deployment acceptance

Automated coverage includes registered-route parity, exported-contract freshness, independent OpenAPI validation, representative response validation against schemas, real HTTP/WebSocket requests against PostgreSQL, API-key role caps, audited mutations, duplicate-job conflicts, job cancellation snapshots, session/key revocation, origin restrictions, malformed/oversized frames and connection limits. Browser tests exercise the explorer with the real API, key permission failures, download, live job updates and desktop/mobile layouts; the queue is paused and no Docker workload runs.

Run `go test ./...` with a disposable `TEST_DATABASE_URL`; `go vet ./...`; `npm run test:openapi`; and `npm run build` under `web`. The browser test is `npm run test:api`, with the same fresh-database/server-executable environment as `test:schedules` (no Docker fixture is needed). See [VERIFICATION.md](VERIFICATION.md).

API-LIVE remains deployment acceptance: verify HTTPS and WebSocket upgrade through your actual reverse proxy, idle heartbeat/reconnect behavior, a real external bearer-key client, and completion/cancellation of live host operations. The automated tests do not claim production proxy interoperability, a deployed CI pass, load testing or Linux race-detector results.
