# Management API

JSON over same-origin HTTP. Prefix: `/api`. All mutating requests need `X-WMI-Request: 1` and JSON content type. Browser Origin, when present, must match Host. Authentication uses the `wmi_session` HttpOnly cookie. Public authentication routes are listed below; all other API routes require an active account. Bearer API keys can access resource routes but cannot manage identity/security. Logout is harmless without a session.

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

The complete management contract is [openapi.json](openapi.json), also served at authenticated `GET /api/openapi.json`. Open **API** in the app for interactive documentation and requests. `GET /api/ws` supports the `wmi.v1` resource RPC and job snapshot protocol. See [API integration](API-INTEGRATION.md) for bearer keys, examples, limits, proxy setup, contract maintenance and verification. The existing `/api` prefix is retained; execution history has cursor pagination. Dedicated official SDKs and pagination for every resource are separate work.

Container input, revision/confirmation semantics, replacement recovery and supported scope are documented in [CONTAINERS.md](CONTAINERS.md). Container creation changed from synchronous 201 to asynchronous 202.

## Git integration

Administrator routes under `/api/git`: GET/POST accounts and repositories; PUT/DELETE each by ID; GET repository snapshot; POST repository sync, deploy and webhook-secret. Sync/deploy return 202 Job. Repository updates require the current version. Credentials and webhook secrets are never listed; newly generated webhook secrets are returned once. See [GIT.md](GIT.md) for input fields and limits.

`POST /hooks/git/{id}` is a separate provider-authenticated route, outside browser session/CSRF protection. It validates provider signatures/tokens, branch and owner, then transactionally deduplicates and enqueues a job. Normal `/api` protection is unchanged.

## Multi-server management

Browser routes use existing sessions and mutation protection. All users can list servers; other routes require admin.

| Method | Route | Purpose |
| --- | --- | --- |
| GET | `/api/agents` | Server names/tags, lastSeen, online/revoked, certificateExpires |
| PUT | `/api/agents/{id}` | Update name and tags |
| POST | `/api/agents/{id}/revoke` | Permanently revoke server identity and active requests |
| GET | `/api/agent-keys` | Key metadata, usage counts, expiry and revocation; never secrets |
| POST | `/api/agent-keys` | Create `{name,tags,days,maxUses}`; return `{id,key}` once (201) |
| DELETE | `/api/agent-keys/{id}` | Revoke onboarding key; preserve enrolled hosts |

Deleting the corresponding environment removes the server identity after existing stack/Git references are removed. Key `days` is 1–365; `maxUses=0` means unlimited. Names are 1–80 characters; at most 20 tags, each up to 40 characters.

Agent-only POST routes under `/agent/v1/`: `enroll` accepts `{Key,Name,CSR}` (base64 DER Ed25519 CSR) and returns `{ID,Certificate}`; `poll` returns a task or 204 after 20 seconds; `result` accepts sequenced bounded output; `lease` checks whether a task is still active (410 if gone); `renew` accepts a fresh CSR. Except enrolment, requests require `X-WMI-Certificate`, `X-WMI-Time`, `X-WMI-Nonce` and `X-WMI-Signature` from `internal/agentprotocol`. The protocol is internal and versioned as v1, not a general-purpose Docker proxy or public automation API. See [Agent setup](AGENT-SETUP.md) for TLS, replay and recovery behavior.

## Authentication and SSO

Local or directory login returns 202 with `mfaRequired`, `totp` and `passkey` when a second factor is needed. The HttpOnly `wmi_challenge` cookie binds subsequent factor calls. A completed login sets the session cookie. Security mutations require a browser authentication within five minutes. Public mutations still require the standard request header.

| Method and path (API prefix) | Access | Purpose |
|---|---|---|
| POST /auth/register | Public, policy controlled | Register username/password; new viewer, optionally pending |
| POST /auth/directory/{id}/login | Public | Verify directory username/password |
| GET /auth/challenge | Challenge cookie | Available second factors |
| POST /auth/factor/totp | Challenge cookie | Verify authenticator or recovery code |
| POST /auth/factor/passkey/begin, /finish | Challenge cookie | WebAuthn assertion ceremony |
| POST /auth/providers/{id}/start | Public | Return authorization URL |
| GET /me/security | Browser | Factor and identity metadata |
| POST /me/totp/begin, /finish; DELETE /me/totp | Recent browser | Enroll/remove authenticator |
| POST /me/passkeys/begin, /finish; DELETE /me/passkeys/{id} | Recent browser | Enroll/remove passkey |
| POST /me/recovery | Recent browser | Replace recovery codes; shown once |
| GET, POST /me/api-keys; DELETE /me/api-keys/{id} | Browser; recent for changes | List/create/revoke API keys |
| POST /me/identities/{id}/link; DELETE /me/identities/{id} | Recent browser | Link/unlink provider identity |
| POST /me/directory/{id}/link | Recent browser | Link with directory credentials |
| GET, PUT /authentication/settings | Admin; recent for changes | Public origin, registration and approval |
| GET, POST /authentication/providers; PUT /authentication/providers/{id} | Admin; recent for changes | Provider configuration; secrets redacted |
| POST /authentication/providers/{id}/sync | Recent admin browser | Apply a directory snapshot |
| GET /authentication/users; PUT /authentication/users/{id} | Admin; recent for changes | List accounts; set active/disabled status |

`GET /auth/callback/{id}` is outside `/api`: it validates the provider response and one-time browser-bound OAuth state, then redirects to sign-in/MFA or the workspace. See AUTHENTICATION.md for provider setup and API-key headers.

## Procedures

Administrator-only routes: `GET/POST /procedures`, `PUT/DELETE /procedures/{id}`, `GET /procedures/targets`, `POST /procedures/{id}/run`, `POST /procedures/{id}/webhook-secret`, and `GET /procedures/runs/{job-id}/children`. Updates, deletion and manual runs require the current definition version. Run responses are ordinary 202 Jobs; child jobs expose `parentId` and zero-based `stageIndex`. Use the existing job APIs for status/output/cancellation.

`POST /hooks/procedures/{id}` is outside `/api` and requires timestamped HMAC-SHA256 authentication with a deduplicated delivery UUID. See [PROCEDURES.md](PROCEDURES.md) for exact headers, schemas, target semantics and examples.
## Scheduled automation

Administrator-only schedule CRUD is available at `/api/schedules`; `POST /api/schedules/preview` returns upcoming cron occurrences and `GET /api/schedules/{id}/history` returns the latest 100 occurrence records with linked jobs. Updates/deletes use optimistic versions. See [SCHEDULES.md](SCHEDULES.md) for request bodies, ownership, pause/restart semantics and timezone behavior.

## Advanced Compose stack management

Stack create/update accepts encrypted advanced `configuration` and optimistic `version` fields. New administrator APIs expose `/api/stacks/{id}/services`, `/api/environments/{id}/compose-projects`, and `/api/stack-values` with versioned value mutations. Stack action bodies can select services for deploy/start/stop. See [STACKS.md](STACKS.md) for contracts and compatibility.
