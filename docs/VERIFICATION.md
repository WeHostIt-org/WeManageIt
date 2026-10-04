# Verification — Docker foundation and Jobs & Executions

Verified locally on Windows on 2026-09-28; container module checks extended on 2026-09-29. Tests used isolated PostgreSQL 18.4 databases/schemas, a local Go toolchain, Node.js 24, and headless Microsoft Edge. No existing user containers were changed.

## Container module verification — 2026-09-29

- Complete Go suite against disposable PostgreSQL schemas and `go vet`; native Windows build and Linux/amd64 cross-build.
- Docker API fixture tests: advanced-setting preservation, named/anonymous storage reuse, explicit configuration changes, unsupported workload rejection, endpoint exclusion, staged replacement, retained backup restart policy, failed creation/start, cancellation recovery, failed recovery reporting and partial creation results.
- HTTP/PostgreSQL integration: queued creation, definition/revision validation, confirmation enforcement, duplicate deployment and direct-action conflicts, encrypted snapshots, cancellation and admin-only routes.
- Browser: real queued container creation/cancellation, rich form fields; UI-only Docker fixtures for edit prefilling, preserved command arguments, explicit confirmation and stale-revision feedback. Desktop and 390px mobile layout inspected. These browser fixtures do not establish live Docker functionality.
- Live Docker acceptance is deferred to the user's deployment testing. Follow CONTAINERS.md and leave CD-LIVE / original WMI acceptance items unchecked until actual results are recorded.

## Passed

- Jobs & Executions: complete local Go test suite and vet; native Windows server build and Linux/amd64 cross-build.
- Jobs PostgreSQL tests: simultaneous submissions allow one active resource owner, queued/running cancellation, encrypted bounded progress, transactional audits, timeout/shutdown, pending-job recovery, interrupted-job history without replay, request-disconnect independence, permission revocation, queue pause/concurrency, second-dispatcher rejection, settings validation, and cursor pagination.
- Handler tests: actual subprocess argument handling, temporary Compose-file cleanup and process cancellation; HTTPS Docker fixture streaming progress/cancellation and asynchronous pull success/failure.
- Browser: queued Compose execution survives a page reload, history is accessible after navigation, pending cancellation works, pause/resume/settings persist, and viewer access to execution history is rejected. Executions screenshot visually reviewed.

- Go build and `go vet ./...`.
- Docker Compose deployment configuration validation (`docker compose config --quiet`).
- Go unit tests: authenticated encryption round trip, wrong-key rejection, nonce uniqueness, master-key persistence, Docker endpoint restrictions, container configuration validation, Docker log demultiplexing/truncation, Docker API errors, mutual-TLS connection and bounded version negotiation, cross-origin request protection.
- Real PostgreSQL integration test: first-admin setup and duplicate prevention, password hashing, sessions, all three roles, forbidden mutations/logs/inspect access, settings validation, environment lifecycle, encrypted TLS/Compose storage, stack references preventing environment deletion, audit creation, password-change session revocation, old-password rejection, login/logout.
- Docker API fixture integration over HTTPS: health, inventory, logs, create, start/stop/restart/pause/unpause, removal disabled by default, image pulls and registry-error propagation. This fixture is not a live Docker engine.
- TypeScript check and Vite production build. The Windows sandbox required Vite's `--configLoader native`; normal `npm run build` is configured for standard development/CI.
- Browser smoke test: administrator setup, environment create/edit/forget, Compose save/forget, workspace settings, user creation, activity, sign-out/login, viewer UI restrictions and server-side authorization. Mobile width 390px and desktop width 1440px.
- Desktop and mobile screenshots visually inspected. Screenshots show a disposable test workspace, not a running deployment or live fleet.
- npm dependency audit: no reported vulnerabilities at installation time.

## Not verified here

- Docker image build, startup under Docker Compose, real Docker socket/container operations, or live Compose lifecycle: the local Docker daemon was not running.
- Go race detector on Windows (the local compiler toolchain for it was not configured). GitLab CI includes `go test -race` on Linux but that pipeline has not yet run.
- Production reverse proxy/TLS deployment, high availability, restore testing, and large-fleet performance.

## Browser test reproduction

Build and start the app against a **fresh disposable PostgreSQL database**. From `web`, run `npm ci` and `npx playwright install chromium`, then set `WMI_BASE_URL` to that app and `WMI_SETUP_TOKEN` to its startup token. Run `npm run test:e2e`. Optionally set `WMI_BROWSER_EXECUTABLE` to an installed Chromium-family browser and `WMI_SCREENSHOT_DIR` to a directory for screenshots.

The browser test intentionally creates administrator/viewer test accounts and temporary environment/stack records. Never run it against a production workspace.

## Remaining release gate

On a disposable Linux Docker host: run `scripts/start.sh`, complete setup, connect the local socket, pull a small public image, create/start/log/stop/remove a test container, validate/deploy/stop/start/tear down an image-based Compose stack with a named volume, restart WeManageIt and verify persistence, then test a remote mutual-TLS engine. Record actual results before declaring the Docker milestone production-ready.

## Git module verification - 2026-09-29

Automated verification covers PostgreSQL-backed account/repository lifecycle, credentials and snapshots encrypted at rest, role restrictions, stale edits/executions, deployment snapshot handoff and shared project locks, provider signature validation, concurrent delivery deduplication, secret rotation and owner revocation. An actual Git client fetches from a local HTTPS smart-Git server with Basic authentication and custom CA trust, including commit pins and failed credentials. Browser tests cover multiple accounts/server addresses/repositories, editing, queued sync/cancellation, one-time webhook setup, hidden stored tokens and responsive layout. Go tests/vet, frontend build and Windows/Linux server builds are checked.

These tests use disposable databases, local Git repositories and API/Compose fixtures. Live Git provider delivery, real private-provider authorization and Git-backed Docker workloads remain pending user deployment testing; follow GIT.md.

## Multi-server agent module — 2026-10-01

- PostgreSQL tests: distinct identities, reusable-key use limits under concurrent enrollment, transactional rollback, secret hashing/non-disclosure, tag edits, endpoint spoof prevention, role restrictions, expiry, renewal overlap, revocation and cascading identity deletion.
- Protocol tests: signature tampering/replay rejection, cross-host routing isolation, response ordering, streaming Docker output, Compose snapshot delegation/progress/error propagation and canceled leases.
- Actual outbound agent client over an `httptest` HTTPS Core: enroll, save/reload identity, remove onboarding secret and execute negotiated Docker API requests through a mock engine.
- Browser: create a key, enroll two hosts with valid CSRs, edit/search tags, revoke a key/server, and verify responsive desktop/mobile layouts alongside the existing smoke suite. Screenshots: `screenshots/servers.png` and `screenshots/servers-mobile.png`.
- Validation: `go test ./...` with PostgreSQL, `go vet ./...`, TypeScript/Vite production build and Linux amd64/arm64 agent cross-compilation. Race checks remain configured in Linux CI; this Windows environment lacks a race-compatible C compiler.
- Not verified: live Linux systemd installation, Docker/Compose/Git execution on real hosts, NAT/proxy interruption, timed leaf renewal, long-term/root CA migration, Podman compatibility. These remain explicit checklist acceptance gates.

## Authentication and enterprise sign-in — 2026-10-01

All Go tests passed against disposable PostgreSQL schemas; go vet and the production frontend build passed. Authentication tests exercise approval/disablement, API-key restrictions/revocation, TOTP replay and recovery, invalidated primary proofs, HTTPS OIDC discovery/token fixtures (PKCE, state, nonce, audience and expiry), and an LDAPS protocol fixture (TLS trust, user bind, escaped filters, explicit linking and snapshot synchronization). Browser smoke passed with a virtual WebAuthn authenticator, TOTP/recovery login, registration approval, account disablement, key revocation, provider configuration and existing module regressions. Authentication desktop/mobile screenshots were visually reviewed. Server and agent cross-builds passed for Linux amd64 and arm64; the Windows server build also passed. The race detector remains a CI check rather than a locally verified result.

Real provider interoperability, actual AD/LDAP deployment and timed synchronization, physical/platform passkeys, HTTPS proxy settings and backup recovery remain deployment acceptance gates. No production-readiness or exhaustive security-audit claim is made. See AUTHENTICATION.md.

## Procedures / workflow automation — 2026-10-03

- Full `go test ./...` passed against an isolated PostgreSQL 18.4 test instance; `go vet ./...` passed.
- Procedure tests cover parallel operations, sequential stages, single-worker progress, failure barriers, parent/child cancellation, atomic resource conflicts, tag expansion and immutable snapshots, encryption, stale definitions, permissions/revoked owners, restart recovery, Git/Compose shared-lock adapters, webhook signatures/expiry/rotation, and concurrent delivery deduplication.
- TypeScript and Vite production build passed using `npm run build -- --configLoader runner` (the sandbox blocked esbuild's default config bundling directory traversal).
- `web/tests/procedures.mjs` passed against the real API in headless Edge: create/edit/reorder, explicit and tag targets, queued runs, cancellation, signed webhook deduplication, secret hiding, reload persistence, deletion, and desktop/390px mobile layout. Screenshots were visually inspected. The queue remained paused; no real engine operations were performed by these browser tests.
- Native Windows and Linux/amd64 server builds passed. Live multi-host Docker/Compose/Git operations and deployed webhook callers remain PR-LIVE acceptance work; see PROCEDURES.md. Race checks remain a Linux CI responsibility.
## Scheduled automation — 2026-10-03

- Complete Go test suite passed against a fresh disposable PostgreSQL instance; `go vet ./...` passed. Native Windows and Linux/amd64 server builds passed.
- Schedule tests cover cron parsing, lists/ranges/steps, IANA timezones, spring/fall DST and leap days; concurrent dispatch, restart persistence, catch-up/skip, queue pause/resume, disabled schedules, overlapping Procedures, revoked/demoted owners, encryption, transactional rollback, stale snapshots, stale edits and administrator-only APIs.
- TypeScript and Vite production build passed with `npm run build -- --configLoader runner`.
- `web/tests/schedules.mjs` passed against the real server API in headless Edge: preview validation, creation/editing, enable/disable, history, reload persistence, deletion and desktop/390px mobile layout. Screenshots were visually inspected. Its queue remained paused; it performed no live engine operations.
- Live scheduled multi-host execution remains SA-LIVE. Race-detector coverage remains configured in Linux CI; no local race-detector or deployed pipeline success is claimed.

## Docker Compose stack management — 2026-10-04

- Full Go test suite passed with disposable PostgreSQL; the final targeted stacks/agent tests and `go vet ./...` passed. Tests cover encrypted settings and shared values, immutable execution snapshots, stale writes/runs, permissions, project locks, import discovery, health summaries, service targeting, command arguments, temporary-file cleanup and the outbound agent v2 protocol.
- Real Docker Compose 2.29.1 configuration parsing verified multi-file merging and literal environment interpolation without contacting a Docker engine.
- TypeScript/Vite production build, native Windows server build, Linux amd64 server build and Linux amd64/arm64 agent builds passed.
- `web/tests/stacks.mjs` passed against the real server API and a local HTTPS Docker fixture in headless Edge: shared secret hiding, file uploads, settings persistence, health display, service-only queued execution/cancellation, project import, host-source restrictions and desktop/mobile layout. Screenshots `compose-stacks.png`, `compose-services.png` and `compose-stacks-mobile.png` were visually reviewed.
- The host-file working-directory test is Linux-only and was skipped locally on Windows. Live Docker deployment, upgraded Linux agent execution, host-file behavior, cancellation/restart and volume preservation remain CS-LIVE acceptance work. Race checks remain configured in Linux CI. See STACKS.md for reproduction and limitations.

## Management API — 2026-10-04

- Full Go suite passed with disposable PostgreSQL schemas; final API/server tests and `go vet ./...` passed. Native Windows and Linux amd64/arm64 server builds passed.
- OpenAPI route coverage verifies all 101 registered management operations. Export freshness and schema-reference tests passed. Swagger Parser validated the OpenAPI 3.1 document; openapi-typescript 7.13.0 generated a declaration file that passed TypeScript checking.
- Real application HTTP/WebSocket tests cover bearer-key authentication, account-security isolation, request-protection headers, audited mutations, deployment conflict handling, current job/cancellation snapshots, role downgrades, key revocation and session logout. Protocol tests cover disallowed origins and paths, query-string rejection, connection caps, malformed/oversized frames and response limits.
- `web/tests/api.mjs` passed against the built server in headless Edge: representative responses validated against the contract, endpoint search/filter, HTTP reads/writes, mutation confirmation, bearer-key permission rejection, contract download, live cancellation snapshots and desktop/390px mobile layout. The queue stayed paused; no Docker workloads ran. Screenshots `api-explorer.png`, `api-websocket.png` and `api-explorer-mobile.png` were visually reviewed.
- The TypeScript/Vite production build and independent contract validation passed. CI now runs OpenAPI validation alongside the web build; no deployed pipeline or local race-detector result is claimed. Actual TLS reverse-proxy upgrades, long-lived heartbeat/reconnect behavior and external clients operating live workloads remain API-LIVE. See API-INTEGRATION.md.
