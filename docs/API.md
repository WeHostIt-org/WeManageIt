# API, first milestone

JSON over same-origin HTTP. Prefix: `/api`. All mutating requests need `X-WMI-Request: 1` and JSON content type. Browser Origin, when present, must match Host. Authentication uses the `wmi_session` HttpOnly cookie. All routes except setup/login/status require authentication (logout is harmless without a session).

| Method and path | Access | Purpose |
|---|---|---|
| GET /auth/status | Public | Whether setup is required |
| POST /auth/setup | Setup token | First administrator: username, password, setupToken |
| POST /auth/login | Public, rate limited | Username and password |
| POST /auth/logout | Session | Revoke current session |
| GET /me | Any user | Current identity |
| POST /me/password | Any user | Current password and new password; revokes all sessions |
| GET, POST /users | Admin | List/create users |
| GET /environments | Any user | Environment metadata, never credentials |
| POST /environments | Admin | Name, endpoint, tags, optional tls {ca, certificate, key} |
| PUT, DELETE /environments/{id} | Admin | Edit/forget environment |
| GET /environments/{id}/health | Any user | Engine metadata and counts |
| GET /environments/{id}/containers | Any user | Container inventory |
| POST /environments/{id}/containers | Admin | Queue creation with optional pull/start; 202 Job + Location |
| GET /environments/{id}/containers/{container}/definition | Admin | Editable configuration and revision; may expose secrets |
| POST /environments/{id}/containers/{container}/replace | Admin | Queue reviewed replacement with revision and confirm; 202 Job + Location |
| POST /environments/{id}/containers/{container}/{action} | Operator/admin | start, stop, restart, pause, unpause; remove requires admin + setting |
| GET /environments/{id}/containers/{container}/logs | Operator/admin | Last 500 log lines |
| GET /environments/{id}/containers/{container}/inspect | Admin | Raw inspection; may expose secrets |
| POST /environments/{id}/images/pull | Admin | Queue public image pull; 202 Job + Location |
| GET, POST /stacks | Admin | List/create definitions |
| PUT /stacks/{id} | Admin | Change definition; name/environment are immutable |
| DELETE /stacks/{id} | Admin | Forget definition, preserving workloads |
| POST /stacks/{id}/{action} | Admin | Queue validate, deploy, start, stop, down; 202 Job + Location |
| GET /jobs | Admin | History, optional state and before cursor; 50 items + nextCursor |
| GET /jobs/{id} | Admin | Status, timestamps, actor, interrupted/cancel flags, decrypted bounded output |
| POST /jobs/{id}/cancel | Admin | Cancel pending work or request cancellation of running work; 409 if terminal |
| GET, PUT /jobs/settings | Admin | concurrency (1–4), timeoutMinutes (1–120), paused |
| GET /settings | Any user | Workspace settings |
| PUT /settings | Admin | instanceName, refreshSeconds (5–300), allowContainerRemoval |
| GET /audit | Admin | Latest 200 recorded events |

Container creation/replacement, Compose and image-pull responses are asynchronous: HTTP 202 means accepted, not completed. Poll the returned job at `/api/jobs/{id}`. Its state is pending, running, succeeded, failed, or cancelled. A failed job with interrupted=true requires review before retrying. Duplicate active jobs for the same resource return 409. Clients must not blindly retry a submission after a network failure; inspect execution history first.

Errors are `{ "error": "message" }`. Typical statuses: 400 invalid input, 401 unauthenticated, 403 forbidden, 404 unknown resource, 409 conflict, 429 login rate limit, 502 engine/Compose failure. The health probe is `/healthz` and checks database availability.

An OpenAPI specification, stable API versioning, API keys, WebSockets, pagination, and generated clients are planned; this document does not claim those are implemented.

Container input, revision/confirmation semantics, replacement recovery and supported scope are documented in [CONTAINERS.md](CONTAINERS.md). Container creation changed from synchronous 201 to asynchronous 202.

## Git integration

Administrator routes under `/api/git`: GET/POST accounts and repositories; PUT/DELETE each by ID; GET repository snapshot; POST repository sync, deploy and webhook-secret. Sync/deploy return 202 Job. Repository updates require the current version. Credentials and webhook secrets are never listed; newly generated webhook secrets are returned once. See [GIT.md](GIT.md) for input fields and limits.

`POST /hooks/git/{id}` is a separate provider-authenticated route, outside browser session/CSRF protection. It validates provider signatures/tokens, branch and owner, then transactionally deduplicates and enqueues a job. Normal `/api` protection is unchanged.
