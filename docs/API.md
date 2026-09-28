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
| POST /environments/{id}/containers | Admin | Create stopped container |
| POST /environments/{id}/containers/{container}/{action} | Operator/admin | start, stop, restart, pause, unpause; remove requires admin + setting |
| GET /environments/{id}/containers/{container}/logs | Operator/admin | Last 500 log lines |
| GET /environments/{id}/containers/{container}/inspect | Admin | Raw inspection; may expose secrets |
| POST /environments/{id}/images/pull | Admin | Public image pull: image reference |
| GET, POST /stacks | Admin | List/create definitions |
| PUT /stacks/{id} | Admin | Change definition; name/environment are immutable |
| DELETE /stacks/{id} | Admin | Forget definition, preserving workloads |
| POST /stacks/{id}/{action} | Admin | validate, deploy, start, stop, down |
| GET /settings | Any user | Workspace settings |
| PUT /settings | Admin | instanceName, refreshSeconds (5–300), allowContainerRemoval |
| GET /audit | Admin | Latest 200 recorded events |

Errors are `{ "error": "message" }`. Typical statuses: 400 invalid input, 401 unauthenticated, 403 forbidden, 404 unknown resource, 409 conflict, 429 login rate limit, 502 engine/Compose failure. The health probe is `/healthz` and checks database availability.

An OpenAPI specification, stable API versioning, API keys, WebSockets, pagination, and generated clients are planned; this document does not claim those are implemented.
