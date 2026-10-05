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

## Resource syncs module — 2026-10-01

- Unit tests: strict TOML decoding (unknown keys, duplicates across files, invalid container settings, size limits), defaults, `after` ordering across environments, implicit repository dependencies, unknown/ambiguous/self/cyclic references, JSON Schema ⇄ format parity, line diffs and TOML export round-trips.
- PostgreSQL integration (`TestResourceSyncLifecycle`): queued plan/apply, ordered execution, a push after review not affecting the applied commit, convergence to an all-unchanged plan, deploy-only-on-change, stale-plan refusal after an out-of-band stack edit, cross-sync ownership conflicts, retain/prune/release, failure reporting without recording the failed definition, repository creation and sync recording, encrypted plans, admin-only routes, protected repository deletion and credential-free export.
- Jobs lease test: leases refused for resources held by running jobs, submissions rejected while leased, idempotent re-lease, early release and release at completion. Existing jobs/Git suites pass with the lease migration and the refactored Git fetch.
- Container convergence against a Docker API fixture: create when absent, staged replacement by exact name when present, preserving unmanaged settings.
- Real HTTPS Git (`git http-backend` with custom CA): directory listing, regular-file reads, symlink and unsafe-path rejection, and fetching a reviewed commit after the branch moved.
- Browser walkthrough with Edge against the built server, a local HTTPS Git server and PostgreSQL 18: add a sync, plan, review diffs/order, apply (repository created and synced before its stack), converge, push a change, refuse a stale apply, export TOML and the 390 px layout. Screenshots: `screenshots/resource-syncs.png`, `screenshots/resource-sync-plan.png`, `screenshots/resource-syncs-mobile.png`.
- Validation: `go test ./...` against PostgreSQL 18, `go vet ./...`, `gofmt`, TypeScript/Vite production build.
- Fixed while verifying: the jobs dispatcher returned `context canceled` as an error when stopped mid-poll, intermittently failing `TestWorkspaceLifecycle` (about one run in three on the base commit). Stopping is now a clean exit. Unchanged and pre-existing: `TestConcurrencyPauseAndSingleDispatcher` fails when repeated with `-count>1` in one process; single runs pass.
- Not verified: Compose deployments and container replacement on a live Docker engine or agent from a resource sync (the browser walkthrough used `deploy = false` stacks), and live provider (GitHub/GitLab) fetches of older reviewed commits.

## Git webhook module — 2026-10-04

Passed the full Go suite with disposable PostgreSQL, Go vet, frontend production build, OpenAPI 3.1 validation (115 operations), and real-server Chromium browser smoke (`web/tests/webhooks.mjs`). Additional adapter and migration tests cover exact push commit deployment, saved-stack settings preservation, Resource Sync reviewed-plan boundaries, and both historical jobs-v2 database shapes. Browser evidence: `screenshots/webhooks-desktop.png` and `screenshots/webhooks-mobile.png`. The browser queue is paused; no real workload is deployed.

WH-LIVE remains: real Git provider delivery/redelivery through an HTTPS proxy, private Git credentials, upgraded agent stack refresh and Docker deployment. See [WEBHOOKS.md](WEBHOOKS.md). The local Windows race detector was not run; Linux CI supplies the race check.
