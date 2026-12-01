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
- Jobs PostgreSQL tests: simultaneous submissions allow one active resource owner, queued/running cancellation, encrypted bounded progress, transactional audits, timeout/shutdown, pending-job recovery, interrupted-job history without replay, request-disconnect independence, permission revocation, queue pause/concurrency, second-dispatcher standby and takeover, dispatcher restart after a lost connection, the watchdog for running executions nothing runs, stopped handlers that never return, pending-execution reasons, settings validation, and cursor pagination.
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

## Host management — 2026-10-04

- Complete Go suite with `-race` and `go vet ./...` passed on Linux (golang:1.26) against disposable PostgreSQL 18 schemas, and the Linux arm64 agent cross-build passed. The Windows native suite and server build also passed; the PCI fixture test is skipped there because Windows file names cannot contain PCI address colons.
- `internal/hostinfo`: fake sysfs PCI trees with `pci.ids` name resolution and class names, disk filtering (loop/device-mapper excluded), WWID/serial, partitions, directory ordering, traversal and symlink-escape refusal through `os.Root`, 8 MiB download limit and path validation; part files (`TestCommitPart`, `TestPartLinks`).
- `internal/filechannel`: the agent's SFTP file channel: containment, links that would leave the root (Linux), resume, the hash extension, read-only channels, refusals and the idle timeout. `internal/server` `TestFileChannelLargeTransfers` moves over 64 MiB both ways through Core and a real agent; `TestFileChannelFallback` keeps the host task path for agents without the channel.
- `internal/agent`: the `-host-root` gate, absolute-root validation and a real host listing/404 over the signed outbound transport through Core.
- `internal/modules/hosts` (PostgreSQL): `/info`/`/version`/`/plugins` parsing, the per-environment switch (off by default, agent-only, applied to the next request), admin-only enforcement before any agent call, path canonicalisation, agent error pass-through, older-agent upgrade message, `host.enable`/`host.disable`/`host.download` audit records and environment deletion cascade.
- OpenAPI route coverage and export freshness passed (107 operations); Swagger Parser validated the regenerated document.
- `web/tests/hosts.mjs` passed in headless Edge. It checked real Core details from a mutual-TLS Docker API fixture, direct-connection refusal, enable confirmation, filesystem navigation, symlink targets, download, permission errors, PCI devices, disks, disable, viewer UI/API restrictions and 390px mobile layout without horizontal overflow. Agent responses in this test are Playwright UI fixtures. Screenshots `hosts.png` and `hosts-mobile.png` were visually reviewed.
- `web/tests/smoke.mjs` stops at "Authentication policy saved." on this branch and on the pre-rebase base commit (9a3dc67); this pre-existing failure is outside the module and was not investigated further.
- Not verified: a real Linux host with `-host-root /`, physical PCI/disk inventories, systemd `ProtectHome` behaviour and an actual older-agent upgrade. These are tracked as HM-LIVE.

## Host/server monitoring — 2026-10-04

- The current `main` (0bb2c0a) does not compile, run or pass its own tests. Its server wiring, `go.mod`/`go.sum`, jobs migration 2 and `App.tsx` were damaged in merges. To test this branch, a scratch copy applied those repairs, which are not part of this branch: Procedures/Schedules wiring, the four missing requirements, the jobs `parent_id`/`stage_index` columns and the `App.tsx` page type. With them, the complete Go suite passed against PostgreSQL 18.1 on Windows, except `TestContractCoversRegisteredManagementRoutes`. That test fails only on GitOps routes `main` never added to the contract. The same suite on `main` with the same repairs gives identical results for every pre-existing package. `go vet ./...` and gofmt passed. Docker was unavailable, so no Linux race-detector run was made.
- `internal/hoststats`: `/proc/stat` CPU accounting, `/proc/meminfo` with and without `MemAvailable`, `/proc/mounts` filtering and de-duplication with octal escapes, skipped inaccessible mounts, disk aggregation and cancellation.
- `internal/agent`: a stats sample fetched through Core over the signed outbound transport.
- `internal/modules/monitoring` (PostgreSQL): collection from healthy, offline and older agents with direct connections skipped, invalid samples rejected, threshold validation/roles/404, alert open/escalate/resolve with one active alert per resource, overview, bucketed history and range validation, settings validation, pruning of samples and resolved alerts, audit records and environment deletion cascade. Writing this test found and fixed a bug where a server with no active alert failed to record samples.
- OpenAPI export freshness and Swagger Parser validation passed (113 operations).
- `web/tests/monitoring.mjs` passed in headless Edge. It checked the alert strip, three multi-server charts with legend, direct labels, gap breaks, crosshair tooltip and table view, server status/meters/collection errors, range filtering, threshold editing, the real settings API (validation, persistence, audit), viewer restrictions and 390px mobile layout. Agent metric responses are Playwright UI fixtures. `web/tests/hosts.mjs` was rerun and passed. Screenshots `monitoring.png` and `monitoring-mobile.png` were visually reviewed; the review caught overlapping mobile axis labels, which were fixed. The chart palette passed the categorical palette validator on white (adjacent CVD ΔE 9.1); its contrast warning is covered by the legend and table views.
- Not verified: real Linux agents under load compared with `top`/`free`/`df`, long-running collection across restarts, and long-term retention. These are tracked as MON-LIVE.
WH-LIVE remains: real Git provider delivery/redelivery through an HTTPS proxy, private Git credentials, upgraded agent stack refresh and Docker deployment. See [WEBHOOKS.md](WEBHOOKS.md). The local Windows race detector was not run; Linux CI supplies the race check.

## Actions / scripting — 2026-10-04

- Rebased onto `main` 26bec2c, which includes Host management, monitoring and Git webhooks. That `main` does not compile because its merge dropped the `gitops` import from `internal/modules/api/spec.go`. This branch does not change that line. Verification temporarily added the import (not committed). With it, the complete Go suite passed against PostgreSQL 18.1 on Windows with Deno 2.9.7 (19 packages), as did `go vet ./...`, gofmt, the TypeScript check, the Vite production build and Swagger Parser validation (135 operations). Docker was unavailable, so neither the Docker image (Alpine's `deno` package) nor a Linux race-detector run was verified.
- `internal/modules/api`: the generated client covers every bearer-callable route with unique method names and excludes session, public and WebSocket routes. Real `deno check` compiled the generated declarations with a sample Action, including rejection of unknown operations and missing path parameters.
- `internal/server` `TestActionsRunWithDeno` ran real Deno through the full server: version and runtime reporting, validation, argument merging, an authenticated `listEnvironments` call, `wmi.run` output capture and echo, account-security routes rejected (403), API errors surfaced (404), the token hidden from the script environment and absent from output, credentials deleted after success, failure and cancellation, failing commands failing the run, one active run per Action (409), cancellation within seconds without the script finishing, stale-version rejection, listing a never-run Action, and audit records.
- `web/tests/actions.mjs` passed in headless Edge against the real server and Deno. It checked Monaco hover documentation and autocomplete for the generated client, a type error for an unknown operation, saving, a real run with per-run arguments showing API results and command output, run history, cancelling a long run from the run log, viewer UI/API restrictions and 390px mobile layout. Screenshots `actions.png`, `actions-run.png` and `actions-mobile.png` were visually reviewed.
- Fixed while verifying: null path-parameter lists broke generated client calls; listing failed for Actions that had never run; the editor's explicit `lib` setting hid `console`; the mobile editor overflowed; argument fields and buttons were oversized.
- Not verified: the Docker image build, Actions behind a TLS reverse proxy with `ACTIONS_API_URL`, Linux process-group cancellation in the container, and long-running scripts across Core restarts. These are tracked as ACT-LIVE.

## Command-line client — 2026-10-04

- Built on `main` 3cef079, which still did not compile: its merge had dropped the `gitops` import from `internal/modules/api/spec.go`. This branch restores that import because the CLI compiles the API catalog. The complete Go suite passed against PostgreSQL 18.1 on Windows with Deno 2.9.7, as did `go vet ./...`, gofmt and the OpenAPI freshness check. Docker was unavailable, so the image build (with `wmi` at `/usr/local/bin/wmi`), the CI cross-compilation job and a Linux race-detector run were not verified.
- `internal/cli` unit tests: flags accepted before, between and after arguments; streamed output stays correct after the server truncates a long log; every listed operation is callable with an API key, with unique names and matching path parameters.
- `internal/server` `TestCLIAgainstServer` ran `wmi` in-process against the full server and PostgreSQL:
  - sign-in: rejected malformed and unknown keys, then saved the configuration;
  - `whoami` and help;
  - operations: listing excluded session-only routes; description, filtering and generic calls with body, query and path-parameter validation; 404 errors surfaced;
  - shared values: create, update and delete; secrets read from stdin, never printed, including with `--json`;
  - stack deploys and Procedure runs queued while dispatch was paused, then shown, listed by state, interrupted (exit 130, execution left queued), cancelled and waited on (exit 1, then 409 on a second cancel);
  - real Deno Action runs: merged `--arg`/`--args` and defaults, an authenticated API call, streamed output, exit 0 and 1, detached runs followed with `jobs wait`;
  - an environment-variable viewer key overrode the saved key and got 403; logout;
  - database administration: promotion (idempotent), password reset from stdin with old and new sign-in checked, a generated password with MFA removal, session revocation and four `wmi-cli` audit records.
- Not verified: interactive no-echo prompts in a real terminal, the Core image's `docker compose exec app wmi …` path, a private CA through `WMI_CA_FILE`, and macOS or Linux binaries. These are tracked as CLI-LIVE.

## Browser terminals — 2026-10-05

- Built on `feature/cli` (MR !17, not yet merged), which restores the `gitops` import `main` is missing. The complete Go suite passed against PostgreSQL 18.1 on Windows (22 packages), with Git for Windows' `sh` behind the fake engine. `go vet ./...`, gofmt, OpenAPI freshness, Swagger Parser validation (143 operations), the TypeScript check and the Vite build also passed. Server, agent and `wmi` cross-compiled for Linux amd64/arm64 and macOS arm64. Docker was unavailable, so neither the image build nor a real engine was used, and the Linux race detector did not run.
- `internal/terminal` passed on Windows and, as a cross-compiled test binary, on Linux in WSL (Ubuntu 20.04):
  - container exec through a fake engine using Docker's real `exec/start` upgrade;
  - the agent bridge over a real WebSocket;
  - a real pseudo-terminal: TTY detection, size and resize, exit status, and a SIGHUP to the whole session that ends background jobs.
- `internal/agent` `TestTerminalsThroughAgent` exercised the outbound path through a real enrolled agent over TLS:
  - the poll delivers the terminal request and the agent dials back with a signed WebSocket;
  - container exec, resizing and exit status, plus engine errors;
  - five open terminals while ordinary engine calls still succeed;
  - the `-terminal` switch;
  - agent shutdown with terminals open.
- `internal/server` `TestTerminals` covered the API, the attach WebSocket and the CLI against the full server. It also ran three times in a row after the end-of-session race fix below.
- `web/tests/terminals.mjs` passed in headless Edge against the real server and an HTTPS Docker fixture:
  - opening a terminal from Containers, typing in xterm.js, and reconnecting after a reload with scrollback;
  - two administrators sharing a session, API command execution and the exit status;
  - the new-terminal dialog and disabling container terminals;
  - viewer UI/API restrictions and the 390px mobile layout.

  Screenshots `terminals.png` and `terminals-mobile.png` were reviewed.
- Fixed while verifying:
  - an agent kept waiting on a container stream after Core closed the terminal, which delayed shutdown;
  - a session ending at the same moment as output could be reported as a lagging viewer;
  - the mobile session list (and the Actions list, which shares the style) centred its text.
- Not verified:
  - host shells through a real agent: the agent tests ran on Windows, so the Linux pseudo-terminal was tested directly rather than through the agent;
  - real Docker engines, and the systemd drop-in;
  - TLS reverse-proxy WebSocket upgrades;
  - interactive `wmi ssh` in a real terminal.

  These are tracked as TERM-LIVE.

## Container registries — 2026-10-05

- Built on `feature/browser-terminals` (MR !18, which builds on !17). The complete Go suite passed against PostgreSQL 18.1 on Windows (23 packages). `go vet ./...`, gofmt, OpenAPI freshness, Swagger Parser validation (150 operations), the TypeScript check and the Vite build also passed. Server, agent and `wmi` cross-compiled for Linux amd64/arm64 and macOS arm64. Docker was unavailable: no real registry or engine was used, the image build was not run, and neither was the Linux race detector.
- `internal/modules/registries`:
  - AWS Signature Version 4 reproduces the published AWS IAM example signature.
  - `TestRegistries` covers:
    - validation, roles and write-only secrets and CA certificates;
    - scope conflicts and environment-specific precedence;
    - image-host matching, including Docker Hub aliases;
    - secret files, including an unreadable one;
    - the Compose `config.json` and versioned updates;
    - a TLS registry with a private CA: the token handshake, catalog pagination, tags, a missing repository and a wrong password;
    - a registry without a catalog, Docker Hub account listing with pages, Amazon ECR token exchange and repository pages;
    - versioned deletion and audit records.
- `internal/modules/containers`: pulls send the resolved credentials, fail when they cannot be resolved, and are otherwise anonymous.
- `internal/modules/stacks`: Compose reads a temporary `config.json` on Core. Core sends the credentials to agents in the versioned Compose task (legacy runs switch only when credentials apply). Agents write only what they receive and reject oversized credentials.
- `internal/agent` `TestRegistryAuthThroughAgent`: `X-Registry-Auth` crosses a real enrolled agent to the server's Docker engine. The agent test setup is now shared with `TestTerminalsThroughAgent`.
- `web/tests/registries.mjs` passed in headless Edge against the real server, with an HTTPS registry fixture (token authentication, private CA) and an HTTPS engine fixture. It covered:
  - provider presets, saving, and secrets absent from the API;
  - connection test success and failure;
  - repository and tag browsing;
  - pulling a tag, where the engine received the stored credentials;
  - environment scoping, the Containers pull dialog guidance, viewer restrictions, the 390px layout and deletion.

  `web/tests/terminals.mjs` was re-run after the shared radio-button style changed. Screenshots `registries.png` and `registries-mobile.png` were reviewed.
- Fixed while verifying:
  - radio buttons in option groups rendered oversized; this affected the new-terminal dialog too;
  - switching provider kept Google's `_json_key` user name.
- Not verified: real Docker Hub, GHCR, GitLab, Google, Azure and Amazon ECR accounts; pulls by real Docker engines and agents; Compose pulls through `config.json` with real registries. These are tracked as REG-LIVE.

## Docker image management — 2026-10-05

- Built on `feature/container-registries` (MR !19, after !17 and !18). The complete Go suite passed against PostgreSQL 18.1 on Windows (23 packages). `go vet ./...`, gofmt, OpenAPI freshness, Swagger Parser validation (156 operations), the TypeScript check and the Vite build also passed. No real Docker engine or registry was available.
- `internal/modules/registries`: image-reference parsing, and manifest digest lookups with stored credentials, anonymously, for a missing tag and for a private image without credentials.
- `internal/server` `TestImageManagement` ran the full server against TLS engine and registry fixtures:
  - listing order, tag and dangling handling, and usage counts;
  - viewer, operator and administrator boundaries;
  - layers and inspection;
  - removal: refused while in use (409), a foreign tag rejected, a forced untag and a forced removal, with the exact Docker calls;
  - dangling and all-unused prunes as jobs, with reclaimed space;
  - update statuses (current, available, local) using registry credentials;
  - audit records.
- `web/tests/images.mjs` passed in headless Edge against the real server with HTTPS fixtures:
  - listing, sizes and filters;
  - an update check, then pulling an update with the registry's credentials;
  - layers and inspection;
  - removal refused, then a forced untag;
  - pruning unused images, checked against the exact engine calls;
  - operator and viewer restrictions, and the 390px layout.

  Screenshots `images.png` and `images-mobile.png` were reviewed.
- Fixed while verifying:
  - header action rows overflowed at phone width when a page had three actions; they now wrap;
  - untagging sent repository slashes escaped, unlike the Docker CLI;
  - the update count was not pluralised correctly.
- Not verified: real engines, multi-architecture images on real registries, and large inventories. These are tracked as IMG-LIVE.

## GitOps deployment automation — 2026-10-06

- Built on `feature/image-management` (MR !20, after !17–!19). The complete Go suite passed against PostgreSQL 18.1 on Windows with Git 2.x (24 packages). `go vet ./...`, gofmt, OpenAPI freshness, Swagger Parser validation (160 operations), the TypeScript check and the Vite build also passed.
- `internal/modules/git`: `RemoteHead` read the branch head from a real `git http-backend` over HTTPS with Basic authentication and a private CA, after a push. It rejected a missing branch and a wrong token. `OpenTree` and fetches keep passing after the shared-runner refactor.
- `internal/modules/automation`: change-window evaluation (inclusive starts, exclusive ends, overnight windows, Europe/Berlin daylight time, invalid zones) and input validation.
- `internal/modules/webhooks`: a delivery outside a window is recorded as `deferred` without queuing work, and a redelivery inside the window is accepted.
- `internal/server` `TestGitOpsAutomation` ran the full server, job worker and a real Git server over HTTPS, with a controlled clock:
  - validation and duplicate-create conflicts;
  - polling: a first poll deploying the head, no early or repeated runs, and an "up to date" status;
  - Git-only refusal of the deployed Compose project, and an unrelated stack still allowed;
  - a new commit held outside a Europe/London window and deployed inside it, a manual run outside the window, and webhook deferral rules (deploys held, syncs not);
  - Resource Sync auto-apply creating a managed repository, then Git-only refusing edits and deletes;
  - scheduled reconciliation restoring a manually changed branch, then a no-op reconcile;
  - plan-only automation on a new commit;
  - removal lifting the lock, and audit records.
- `web/tests/automation.mjs` passed in headless Edge:
  - the target listing, and repository automation with polling, Git-only and an overnight window;
  - the saved owner and windows, the lock refusing a stack, and browser and server validation;
  - sync auto-apply with reconciliation, Run now with execution output, and removal lifting the lock;
  - viewer restrictions and the 390px layout.

  Screenshots `automation.png` and `automation-mobile.png` were reviewed.
- Fixed while verifying: the automation summary rendered in link colour.
- Not verified: real providers over long periods, real Docker redeploys and drift, windows across daylight-saving transitions in production, and several Core replicas. These are tracked as GA-LIVE.

## Container images and releases — 2026-10-08

- Built on `feature/volume-management` (MR !31).
- `go vet ./...`, gofmt and every Go package passed. `internal/modules/gitops` `TestResourceSyncLifecycle` hit its job deadline once under full-suite load, then passed twice alone.
- Both images built with Docker Desktop (engine 27.1.1) for linux/amd64, and for linux/arm64 under emulation. On amd64, `scripts/smoke-image.sh` passed for both. The server started against PostgreSQL 18, and `/healthz` reported the build's version. On arm64, the agent and the server's tools ran.
- `compose.yaml` deployment, with a generated secret and the built image, checked through the API:
  - the Docker socket (containers, volumes and networks);
  - a Compose stack deployed and taken down;
  - a Deno Action;
  - an inline image build with Buildx;
  - an HTTPS Git fetch from GitHub;
  - after a restart, the stored administrator still signed in.
- The agent image ran as a container with the Docker socket, behind a Caddy TLS proxy with a private CA. It checked:
  - enrolment;
  - listing containers through the agent;
  - a Compose stack deployed and taken down;
  - an image build with `-builds`;
  - reconnecting with its saved identity after restarts of the agent and Core;
  - running as UID 65532 with a read-only root filesystem and no capabilities, as in the Kubernetes manifest.
- `internal/release` and `cmd/release` tests passed. They covered:
  - commit classification and version planning;
  - the notes;
  - a scratch repository through 1.0.0, a docs-only change, 1.0.1, a breaking change on a branch, `RELEASE_BUMP`, 1.1.0, and a version already tagged by a newer pipeline;
  - publishing to a fake GitLab with the job token and `RELEASE_TOKEN`, a 409 and a 403.
- `release plan` on this repository's history planned 1.0.0 with every feature listed.
- Not verified: the pipeline on the GitLab instance itself (privileged runners, the job token's permission to create releases, registry pushes and container scanning). Watch the first default-branch pipeline after merging.

## Docker volume management — 2026-10-08

- Built on `feature/network-management` (MR !30). Checks that passed against PostgreSQL 18.1 on Windows:
  - `go vet ./...` and gofmt;
  - every Go package. Under full-suite load, alongside a browser run and a web build, `internal/modules/git`, `internal/modules/gitops` and `internal/modules/procedures` hit timing deadlines; each passed when run alone;
  - OpenAPI freshness and Swagger Parser validation (197 operations), the regenerated clients, the theme check, the TypeScript check and the Vite build.
- `internal/server` `TestVolumeManagement` used a TLS engine keeping volumes in memory. It checked:
  - listing with the containers using each volume, anonymous volumes last, and sizes from `/system/df` only when asked;
  - six validation failures, and creation with NFS options and labels as Docker received them;
  - a duplicate refused (409, where Docker would return the existing volume), inspection, a missing volume (404) and an invalid name (400);
  - attaching:
    - four validation failures, a missing volume or container (404), a taken target and an already-mounted volume (409);
    - a replacement job whose payload kept the existing mount and environment, added the read-only mount and carried the revision;
  - removal refused while in use (409), removal, and pruning anonymous then all unused volumes;
  - viewer refusals and six audit records.
- `web/tests/volumes.mjs` passed in headless Edge. It covered:
  - listing with users and measured sizes;
  - creating with a refused option line, NFS options and labels, and details;
  - browsing host files within the mountpoint. The host management endpoints were answered in the browser, because they need an agent;
  - attaching with a taken path refused, then a queued replacement;
  - a refused removal, removal, and both prunes;
  - viewer limits (no buttons, no host browsing, 403 from the API) and the 390px layout.
- Not verified: real engines and agents, NFS and plugin drivers, replacing a running container to attach a volume, and host browsing through a real agent. These are tracked as VOL-LIVE.

## Docker network management — 2026-10-08

- Built on `feature/image-builds` (MR !29). Checks that passed against PostgreSQL 18.1 on Windows:
  - `go vet ./...` and gofmt;
  - every Go package except one: `internal/terminal` `TestServeAndRemoteRoundTrip` failed intermittently with and without this change's PATH settings (2 of 4 runs), and this change does not touch it;
  - `internal/modules/git` hit a fetch deadline once under full-suite load and passed alone;
  - OpenAPI freshness and Swagger Parser validation (191 operations), the regenerated clients, the theme check, the TypeScript check and the Vite build.
- `internal/server` `TestNetworkManagement` used a TLS engine keeping networks in memory. It checked:
  - predefined networks with subnets and attached containers;
  - seven validation failures, and creation with the exact Docker request (subnet, gateway, IP range, options, labels, internal, attachable);
  - a duplicate (409), inspection and a missing network (404);
  - connecting with an alias and fixed address as Docker received it, an unknown container (404), an invalid address and action;
  - removal refused while attached (409), disconnecting with force, predefined networks refused, and removal;
  - pruning only unused networks, viewer refusals and six audit records.
- `web/tests/networks.mjs` passed in headless Edge. It covered:
  - creating with gateway validation, options and labels, and connecting with an alias and address;
  - a refused removal explained, details, disconnecting, removal and pruning;
  - viewer limits and the 390px layout.
- The engine client now returns `containers.EngineError` with Docker's status. Its message text is unchanged.
- Not verified: real engines, macvlan, ipvlan and IPv6 networks. These are tracked as NET-LIVE.

## Integrated Docker image builds — 2026-10-08

- Built on `main` after !25–!27. Checks that passed against PostgreSQL 18.1 on Windows:
  - the complete Go suite, `go vet ./...` and gofmt;
  - OpenAPI freshness and Swagger Parser validation (185 operations), and the regenerated clients (`TestClientsFresh`);
  - the theme check, the TypeScript check and the Vite build.
- No Docker daemon was available, so every test drives a stand-in docker process that records its arguments, working directory and environment.
- `internal/imagebuild` checked:
  - Buildx with push and secrets passed only through the environment (one occurrence, never in output);
  - the classic builder with BuildKit and per-tag pushes, and inline Dockerfiles;
  - exit statuses, and every validation rule.
- `internal/agent` `TestBuildsThroughAgent` used a real enrolled agent. It checked:
  - the disabled message;
  - the downloaded source extracted for the build, the server's socket, the registry config and secrets;
  - a context on the server, and mismatched sources refused.
- `internal/server` `TestImageBuilds` used a Git repository over HTTPS through `git http-backend` and the full server. It covered:
  - validation (reserved flags, tag templates, commit pins, traversal, image names, host contexts on TLS engines, empty secrets);
  - a Git build with branch, context, arguments, a secret, labels, extra flags, a pre-build command, push with registry credentials, and numbered and commit tags;
  - write-only secrets kept on edit, the classic builder pushing each tag, inline and host builds;
  - cancellation of a running build, a refused concurrent run, and a Procedure step;
  - a webhook push cancelled by a newer push that built the newest commit, the repository deletion guard, and Resources.
- `web/tests/builds.mjs` passed in headless Edge. It covered:
  - tag and reserved-flag validation, write-only secrets kept on edit, and the builder choice;
  - a run's progress, the Procedure action, Resources, the 390px layout and deletion.

  `web/tests/smoke.mjs` passed on a second run; the first timed out in its TOTP step, which this change does not touch.
- Not verified: real builds, pushes and multi-platform Buildx, BuildKit secret mounts and provider webhook bursts. These are tracked as BUILD-LIVE.

## Client libraries / integrations — 2026-10-08

- Built on `feature/image-update-monitoring`. Checks that passed against PostgreSQL 18.1 on Windows:
  - the complete Go suite, `go vet ./...` and gofmt, including `TestClientsFresh`, `internal/migrate` and the `wmi import` test;
  - OpenAPI freshness (180 operations).
- TypeScript client: `npm test` passed (5 mock-server tests). `test/live.mjs` passed against a Windows Core, covering identity, environments, stacks, resources, search, an execution and errors.
- Rust client: the Windows GNU toolchain could not link `windows-sys` without an assembler, so it was built and tested in WSL Ubuntu, with Zig as the C compiler and linker and the `rustls` feature. Unit, mock-server and documentation tests passed, and `examples/live.rs` passed against a Linux Core. The default `native-tls` build was not compiled here; CI builds it.
- Terraform provider (Terraform 1.16.5): `TestAcceptance` passed against a Windows Core. It covered:
  - apply, then a plan with no changes;
  - an update in place (stack version 2, new tags);
  - recreating a stack deleted outside Terraform;
  - import, then a plan with no changes, and destroy leaving nothing behind.
- Ansible collection (ansible-core 2.13, Python 3.8, WSL): `modules.yml` passed against a Linux Core on portable PostgreSQL 16. It covered:
  - idempotent environments and stacks, check mode without changes, tag and definition updates;
  - an awaited execution, clear errors with status, and removal.

  `role.yml` rendered the agent role into a scratch root with the expected files, options and modes, and a second run reported no changes. Syntax checks and `ansible-doc` passed for every module.
- The firewall blocked WSL from reaching a Windows-hosted Core, so the WSL runs used their own Linux build of Core.
- Not verified: published packages, real engines and agent hosts under Terraform and Ansible, and real Komodo and Portainer migrations. These are tracked as CLIENT-LIVE.

## Docker image update monitoring — 2026-10-08

- Built on `feature/repository-resources` (after !17–!23 and the checkouts branch). Checks that passed against PostgreSQL 18.1 on Windows:
  - the complete Go suite (24 packages), `go vet ./...` and gofmt;
  - OpenAPI freshness and Swagger Parser validation (180 operations);
  - the theme check, the TypeScript check and the Vite build.

  `internal/modules/jobs` `TestConcurrencyPauseAndSingleDispatcher` failed once in the full run, reporting another worker on the shared test database, and passed when run alone.
- `internal/server` `TestImageUpdates` used a TLS engine with a standalone container, a Compose project, a local build and a digest-pinned container, a private registry and a webhook receiver. It checked:
  - default settings (on, 6 hours), validation, version conflicts, and the webhook address hidden from listings;
  - states per reference, redeploy targets and outdated containers;
  - one notification for two new updates;
  - a captured container replacement with `pull` and the original environment and command, and a captured stack deploy of only the changed service with `pull`, the excluded service skipped;
  - a second check with no repeats, the scheduled check running when due as the administrator who saved the settings and moving the next run, and a Procedure step;
  - update now for every non-excluded service, summary counts, events, policy deletion and viewer refusals.
- `web/tests/updates.mjs` passed in headless Edge. It covered:
  - the default schedule and saving a webhook;
  - check now finding an update and a current image, and the webhook receiving one notification;
  - automatic updates for a container and for a stack with an excluded service, then update now and the activity list;
  - the dashboard card, the Procedure action, viewer limits and the 390px layout.

  `web/tests/smoke.mjs` and `web/tests/resources.mjs` passed again. The screenshot `image-updates.png` was reviewed.
- Fixed while verifying:
  - executions must run as an active administrator, so scheduled checks run as the settings' owner, and checks are administrator-only;
  - the automatic-update checkboxes in the browser test wait for the saved state.
- Not verified: real registries, multi-architecture images, real redeploys and chat webhooks. These are tracked as IMGUP-LIVE.

## Repository resources (checkouts) — 2026-10-08

- Built on `feature/resource-organization` (MR !23, after !17–!22). Checks that passed against PostgreSQL 18.1 on Windows, with Git for Windows providing `git` and `sh`:
  - the complete Go suite (24 packages), `go vet ./...` and gofmt;
  - OpenAPI freshness and Swagger Parser validation (174 operations);
  - the theme check, the TypeScript check and the Vite build.
- `internal/agent`:
  - `TestExtractCheckout` checked that traversal, absolute names and a forged manifest are skipped, and that links leaving the checkout or pointing at absolute paths fail.
  - `TestCheckoutsThroughAgent` ran a real enrolled agent with the archive downloaded from Core. It checked:
    - the disabled message;
    - clone with the on-clone script, environment and outputs;
    - pull removing a deleted file and keeping outputs;
    - a command failing with its status, removal, run after removal, and an invalid name.
- `internal/server` `TestCheckouts` ran a private repository over HTTPS through `git http-backend`, the full server over TLS and a real enrolled agent. It checked:
  - validation (names, a Docker engine instead of a server, unknown repositories, reserved variables), access and duplicate names;
  - run before clone, clone with the on-clone script, and saved and ad-hoc commands with variables and exit status;
  - pull to a new commit with the on-pull script, the repository deletion guard, a Procedure pulling by server tag then running, and the Resources catalog;
  - edits with version checks, removal from the server and deletion.
- `web/tests/checkouts.mjs` passed in headless Edge. It drove the agent binary behind a TLS proxy and a private repository served over HTTPS by `git http-backend`, and covered:
  - form validation;
  - clone, run and pull keeping build output;
  - Procedure steps, removal, deletion and the 390px layout.

  `web/tests/smoke.mjs` passed again. The screenshot `checkouts.png` was reviewed.
- Fixed while verifying:
  - mixed uuid and text parameters in the update query;
  - unstyled dialog buttons from the previous change;
  - the operation name in the resource organization docs (`searchWorkspace`).
- Not verified: Linux servers with the systemd drop-in and its sandbox, very large repositories, long builds, and reconnection during a transfer. These are tracked as CHK-LIVE.

## Resource organization/UI — 2026-10-07

- Built on `feature/connection-methods` (MR !22, after !17–!21). Checks that passed against PostgreSQL 18.1 on Windows:
  - the complete Go suite (25 packages), `go vet ./...` and gofmt;
  - OpenAPI freshness and Swagger Parser validation (169 operations);
  - the theme check, the TypeScript check and the Vite build.

  `internal/terminal` `TestServeAndRemoteRoundTrip` failed once under full-suite load and passed five consecutive isolated runs. This branch doesn't change that package.
- `internal/server` `TestResourceOrganization` drove the full server with a fake TLS engine. It checked:
  - details validation (unsafe link schemes, 21 tags, 501-character descriptions) and roles, including 403 for viewers and 404 for unknown kinds and IDs;
  - environment tags written to the environment;
  - catalog paging, sorting, tag, text and kind filters, with `%` treated literally;
  - viewer visibility, service and container search, and tag matches;
  - details removed with a deleted stack;
  - container paging, sorting by name and created time, and filters, with 400 for bad parameters;
  - summary groups by role, and activity paging.
- `web/tests/resources.mjs` passed in headless Edge. It covered:
  - the status summary;
  - search for a stack service (opening the stack filtered to it), a container (opening Containers filtered to it), pages and tags;
  - stack service search, and 60 containers paged 50 at a time and sorted by name;
  - the state filter with counts, details with tags and a quick link, and catalog filters and sorting;
  - environment details;
  - dark and high-contrast themes from Settings and the top bar, persisted across reload and following the system scheme;
  - viewer limits and the 390px layout.

  `web/tests/smoke.mjs` passed after its containers fixture moved to the paged endpoint. Screenshots (overview in high contrast and dark high contrast, Resources, mobile search) were reviewed.
- Theme contrast passed for every pair in all four themes. The dark chart palette passed the categorical palette checks on the dark card surface.
- Fixed while verifying:
  - CSS group headings leaked into search option names;
  - a delayed blur closed a reopened search list;
  - high-contrast light darkened sidebar text, so the sidebar now lightens its own.
- Not verified: very large real installations, screen readers and Windows high-contrast mode. These are tracked as RO-LIVE.

## Multiple connection methods — 2026-10-06

- Built on `feature/gitops-automation` (MR !21, after !17–!20). The complete Go suite passed against PostgreSQL 18.1 on Windows (25 packages), as did `go vet ./...` and gofmt. OpenAPI freshness and Swagger Parser validation (164 operations), the TypeScript check and the Vite build passed too. Server, agent and `wmi` cross-compiled for Linux amd64/arm64 and macOS arm64. No real Kubernetes cluster or Docker engine was available, so the Kubernetes API, Docker and the agent image were fakes or unbuilt.
- `internal/agent`:
  - `TestAsyncAgent` ran a real enrolled agent over TLS in async mode with one-second check-ins. It checked:
    - snapshots stored and reads answered while asleep without engine requests;
    - an interactive restart refused with the schedule, a wake requested, then the request reaching the engine live after the next check-in;
    - sleeping again after idle, an execution waiting for check-in, and the explicit wake.
  - `TestKubernetesAgent` ran a real enrolled agent in Kubernetes and async mode against a fake API server with a service account token and private CA. It checked:
    - enrollment as a Kubernetes environment;
    - the overview served from the snapshot with no API calls;
    - a live read refused outside executions but served inside one;
    - token rotation picked up, and a path-traversal request rejected as not read-only.
  - `TestKubernetesManifest` keeps `deploy/kubernetes-agent.yaml` read-only and consistent with the flags.
  - Existing terminal, registry and identity tests still pass with the shared helper.
- `internal/modules/kubernetes`: kubeconfig parsing with usable contexts and every refusal (insecure, file paths, exec plugins, basic auth, missing cluster), and Kubernetes quantity parsing.
- `internal/modules/monitoring`: asynchronous servers are not polled, their check-in samples are recorded, and invalid samples are ignored.
- `internal/server` `TestConnectionMethods`:
  - kubeconfig contexts and import, including a rejected token and a plugin context;
  - token connections with validation and secrets not listed, and the kind kept on update;
  - health (pods, CPUs, memory) and overview (sorted nodes, roles, readiness, namespaces, truncation);
  - Docker features and stacks refusing clusters;
  - an async server online within its window and asleep, fail-fast with a wake request, wake permissions, and audits.
- `web/tests/connections.mjs` passed in headless Edge:
  - token connection and cards;
  - kubeconfig import with a plugin context disabled and explained, and credentials absent from the API;
  - the cluster overview, the Containers selector excluding clusters, viewer access and the 390px layout.

  `web/tests/images.mjs` was re-run after the shared environment filtering changed. Screenshots `kubernetes.png` and `kubernetes-mobile.png` were reviewed.
- Fixed while verifying:
  - catalog entries from earlier work had been joined on one line;
  - pod phases were listed alphabetically rather than by count;
  - the monitoring test needed the agents schema.
- Not verified:
  - real clusters (k3s, EKS, GKE, AKS) and the agent image build;
  - async agents over real intermittent links;
  - host stats in async check-ins (collected on Linux only);
  - managed-provider kubeconfigs.

  These are tracked as CONN-LIVE.

## Shared configuration variables and secrets — 2026-10-08

- PostgreSQL-backed tests verify the shared API and legacy store, hidden secrets, visible variables, role restrictions, stale writes, literal overrides, duplicate references, encrypted queued container snapshots and missing-reference rejection after deletion.
- Container tests verify reference-only edit forms and labels, multiline secret handling, binding removal and replacement with rotated values. GitOps parsing retains references and rejects invalid bindings.
- Output tests cover every two-write split of an overlapping secret, concurrent writers, partial trailing values and masked errors preserving error identity. An agent Compose build fixture receives resolved values and `--build` while its output/errors are masked.
- `go test -p 1 ./...` with PostgreSQL and `go vet ./...` passed. The first concurrent full run hit timing failures in the existing jobs dispatcher and terminal resize tests; both packages passed in isolation and in the serialized full run.
- TypeScript checking and the Vite production build passed. OpenAPI validation passed for 183 operations; generated TypeScript/Rust clients were refreshed and freshness tests passed. Theme checks passed.
- `web/tests/stacks.mjs` passed against a fresh PostgreSQL workspace and TLS Docker fixture with execution paused: central variable/secret management, hidden secret reads, compatible Compose modal, Compose file/environment workflows, container binding submission, reload persistence and mobile overflow. Desktop and 390px mobile screenshots were visually reviewed.
- Real Linux engine/agent deployment and BuildKit secret consumption remain **SV-LIVE**. The build example uses the existing host-file Compose build path; no standalone Build resource or automatic rotation rollout is claimed.

## Backups, alerting, logs and container management — 2026-10-09

Run on Windows with Go 1.26.9 and PostgreSQL 18.6 (`TEST_DATABASE_URL`), Node 24 and Microsoft Edge for Playwright:

- `go vet ./...` and `go test -p 1 ./...` against PostgreSQL. New suites:
  - `internal/backup`: round trip, psql-compatible script, failed restores changing nothing, refused objects.
  - `internal/modules/alerts`: rules, every destination against local HTTP and SMTP servers, retry and backoff, poller transitions.
  - `internal/modules/containers`: run options and their replacement, log options, masking, exec stream decoding.
  - `internal/server`: `TestDatabaseBackups`, `TestAlertingAPI` and `TestWorkloadLogsInspectionAndCommands`. The last uses a TLS Docker fixture with multiplexed logs and exec streams.
- A snapshot written by `wmi admin database backup` was loaded with `gunzip -c | psql` into a fresh schema. The data digest, the sequence position and all four indexes matched.
- `npm run build`, `npm run test:openapi` and the TypeScript client tests pass. `go run ./cmd/openapi` and `go run ./cmd/clients` regenerated the contract and clients. The Rust client was not compiled here (no toolchain).
- `node tests/operations.mjs` against the built server and a fresh schema checks:
  - backups: snapshot, download, retention, the default Procedure and delete
  - a signed webhook Alerter: test, and an edit that keeps its secret
  - alert rendering and resolve
  - log and inspect settings
  - container log search, inspection reveal and command runs
  - docker run options in the editor
  - mobile layout

Not verified here: real Docker engines and agents (logs, exec and run options on live containers), delivery to real Slack, Discord, Telegram, ntfy, Gotify, Apprise and SMTP services, and backups of a large production database. These are tracked as BACKUP-LIVE, ALERT-LIVE and LOGS-LIVE. The other browser suites still wait for the pre-Graphite heading "A little more in control." and need updating separately.

## Import from Komodo or Portainer — 2026-10-09

- `go test ./internal/migrate` covers the Komodo TOML mapping of every resource type, a fake Komodo API (authentication headers, tokens, users, state, networks and volumes) and a fake Portainer API (environments, registries, users, settings, stacks, Docker proxy objects and container inspections).
- `internal/server` `TestImportFromKomodo` scans a fake Komodo against a TLS Docker fixture, applies every kind of item and checks PostgreSQL and the engine, then scans uploaded TOML and a fake Portainer.
- `node tests/imports.mjs` drives the Import page against the built server and a fake Komodo (Edge with Playwright).
- Not verified here: real Komodo 1.x/2.x and Portainer CE/BE instances, Edge environments, large inventories, and imports onto agent-managed servers (checkouts, host-file stacks). Tracked as IMPORT-LIVE.

## Moving workloads — 2026-10-09

- `internal/server` `TestMoveWorkloads` moves a stack (Compose, anonymous and NFS volumes, directory and socket binds, Compose and external networks) and a standalone container between two in-memory TLS Docker engines with real tar archives, and checks a failed start rolls back.
- `internal/agent` `TestOutboundAgentEngineAndIdentityPersistence` uploads a 4.8 MB archive to a real enrolled agent through the artifact channel.
- `internal/modules/stacks` checks the `create` action; `node tests/moves.mjs` drives the Move dialog.
- Not verified here: real Docker engines (archive behaviour of volumes and binds on created containers), agent-to-agent moves, very large volumes and real Compose `up --no-start`. Tracked as MOVE-LIVE.

## Backup policies — 2026-10-09

- `internal/agent` `TestBackupRun` runs restic 0.18.1 against two local repositories, one of which rejects the password. It covers:
  - paths with an exclusion
  - every volume from a Docker volume list on a Unix socket, with one left out and one not visible
  - a command source, pre and post hooks, and redaction
  - restic and hooks not receiving repository secrets
  - a failing command that saves nothing, and a failing pre hook
  - the -backups and -backup-commands refusals
  - restic's own CLI reading the snapshots
- `internal/server` `TestBackupPolicies` runs the full server over TLS with a real enrolled agent and restic. It covers:
  - repositories and their write-only secrets
  - validation and access
  - the source preview
  - a partial run, then a run reporting a new volume
  - the managed Procedure and Schedule, a scheduled run, disabling, clearing and deletion
- `node tests/backup-policies.mjs` drives the Backups tabs, the editors, the source check, history and Back up now; `tests/operations.mjs` covers the Core database tab.
- CI installs restic 0.18.1 (checksum-verified) for the Go tests; the agent image ships Alpine's restic and its smoke test requires 0.17 or later.
- Not verified here:
  - real S3, SFTP, REST-server and rclone backends
  - large volumes and long runs
  - agents in containers with host mounts
  - real database dumps

  These are tracked as BACKUP-POLICY-LIVE.

## Vulnerability discovery — 2026-10-09

- `internal/vulnscan`: Trivy report parsing from a real Debian report, alias merging, coverage and the offline database upload. `TestTrivy` ran locally against Trivy 0.74.0 and its database: image and root-filesystem SBOMs, an end-of-support Alpine release, Debian backports with DSA aliases, SPDX conversion and scans without a database. CI skips it (no 1.5 GB database there).
- `internal/agent` `TestPackages`: only package databases leave `-host-root`; the symbolic link case runs on Linux CI (Windows needs a privilege to create links).
- `internal/server` `TestVulnerabilities`: a TLS Docker engine and a real agent's packages, with a scanner whose advisories change. It covers the full findings lifecycle, coverage, staleness, disputes, SBOM import and download, the offline upload, settings, the watcher, Procedures and access.
- `node tests/vulnerabilities.mjs` drives the page.
- Not verified here:
  - real images on real engines and agents, and large images
  - rpm-based hosts
  - database downloads through mirrors
  - the server image's Trivy (checked by the image smoke test in CI)

  These are tracked as CVE-LIVE.

## Vulnerability prioritization and governance — 2026-10-10

- `internal/modules/vulnerabilities` `TestPrioritize`: scores, buckets, criticality and the rationale with its sources.
- `internal/modules/stacks` `TestDeployGate`: a gated deployment runs `compose pull --ignore-buildable --policy missing` and `compose config --images`, then `up` only when the gate passes; other actions are not gated.
- `internal/server` `TestVulnerabilityGovernance`, against a TLS Docker fixture and test KEV and EPSS feeds:
  - priorities from KEV, EPSS, exposure and criticality
  - coverage, the workflow rules (verified needs resolution, mitigated needs a note, accepted needs an exception), owners and due dates, and overdue findings
  - acceptances and suppressions with a second approver, re-evaluation when severity rises, expiry and revocation
  - image, Compose and build gates with a gate exception and recorded decisions
  - remediation plans (fixed image, mitigated, no fix) and review
  - offline feed uploads
- `node tests/vulnerabilities.mjs`: priorities, filters, workflow and exception requests, approval, plans, coverage, gate decisions and the policy.
- Not verified here:
  - the real CISA and EPSS feeds in CI (the formats were checked against the live feeds on 2026-10-10)
  - Compose pull and image listing on real engines and agents
  - gates on real deployments

  These are tracked as CVE-LIVE.

## Vulnerability remediation, recovery and reporting — 2026-10-10

- Complete Go suite (with real Trivy 0.74 and restic 0.18.1), `go vet`, gofmt, and Linux amd64 and arm64 builds. `TestComposeProcessCancellation` timed out once while browser tests ran alongside; it passed alone five times and in a rerun of its package.
- `internal/server` `TestRemediationLifecycle`, against a TLS Docker fixture whose images, tags and container health change, a scanner with known-vulnerable and fixed versions, a real agent and a local fake of the Messages API:
  - mitigation exceptions with residual risk, kept unfixed in reports, and a denied approval
  - runs refused for draft plans and outside maintenance windows, an override with its reason, and scheduled runs starting in their window
  - a failed backup gate that changes nothing, and the backup run recorded as evidence
  - a redeploy with before and after states, a rescan, verified findings with evidence, and reopening when the vulnerable image returns
  - rollback to the previous image IDs when a workload turns unhealthy, and a failed rollback
  - every report in JSON, CSV and Markdown, viewer limits, sending to the Alerters as a `vulnerability_report` event
  - AI drafts built from allowlisted, redacted evidence (a backup repository password, an account password and the API key never appear in the request bodies), review, and access by role and scope
  - server-scoped access for findings, SBOMs, downloads, exceptions, plans, runs and reports, and retention pruning
- `internal/agent` `TestOSUpdate`: apt, apk, dnf and zypper commands, chroot under `-host-root`, `-os-updates` required, package name validation.
- `internal/modules/vulnerabilities` `TestWindow` and `TestRedact`.
- Browser: `vulnerabilities.mjs` (mitigation requests, the plan review gate, reports, downloads, sending, AI drafts, policy windows and limits, mobile layout), plus `backup-policies`, `operations`, `imports`, `moves` and `reading.cjs`. The policy panel was inspected in a screenshot.
- OpenAPI regenerated and validated (270 operations); TypeScript client tests pass. The Rust client was regenerated but not compiled here.
- Not verified here:
  - package upgrades on real hosts (apt, apk, dnf, zypper), and reboots
  - redeploys, rollbacks and rescans on real engines and agents, with private registries and changed tags and digests
  - restoring application data from the recorded backups
  - the real Anthropic API (a local fake was used)
  - delivery of reports to real Alerter destinations (delivery itself is covered by the alerting tests)
  - `-race` and the container images

  These are tracked as CVE-LIVE.

## Automation workspaces — 2026-10-10

- Complete Go suite (with real Deno 2.9.7, Trivy 0.74 and restic 0.18.1), `go vet`, gofmt, and Linux amd64 and arm64 builds. `TestRealGitHTTPSFetch` (unchanged module) timed out once fetching from GitHub during the full run and passed when rerun.
- `internal/server` `TestAutomationWorkspaces`:
  - the default workspace for existing and unplaced items, and names unique per workspace
  - invitations: wrong role, unknown and administrator accounts, declining, accepting, renewal and expiry
  - access by role, with 404 for outsiders
  - folders with member owners; owners manage but cannot delete a folder holding items
  - the catalog with kind, folder, tag and text filters, item details with runs, and run output for members (Executions stays administrator-only)
  - content search in scripts, definitions, descriptions and tags, limited to visible workspaces
  - moving items, with Schedules following their Procedure and name clashes refused
  - the trash: snapshot, restore with ID, folder and tags, a refused restore while the name is taken, Schedules restored disabled after their Procedure, purging and retention
  - deleting workspaces, refused for the default and non-empty ones
  - the co-editing relay: administrator-only, subprotocol, seeding, late joiners with presence, save and delete announcements, and compaction
- `TestActionsRunWithDeno` (real Deno) still passes with Actions in workspaces and deletion through the trash.
- The Core database snapshot test passes with the new tables; the schema adds no functions or triggers.
- Browser, against the real server:
  - `automation-workspaces.mjs`: creating a workspace, scoped Actions, folders, filters, content search, a read-only viewer accepting an invitation, two administrators co-editing an Action in separate browsers (presence, remote cursor, save notices, a version built on the announced one), trash and restore, the phone layout
  - `actions.mjs` (with Deno), `procedures.mjs` and `schedules.mjs`: their navigation now opens the Automation area, and their sign-in wait uses the Overview heading (the old heading was removed by the Graphite theme)
  - `vulnerabilities.mjs`, `workspaces.cjs` (product areas) and `reading.cjs`
  - Desktop and phone screenshots reviewed.
- OpenAPI regenerated and validated (297 operations); TypeScript client tests pass; prettier and theme checks pass; no production dependency vulnerabilities after adding yjs, y-monaco and y-protocols.
- Not verified here:
  - `-race` and the container images
  - the Rust client compile
  - more than two simultaneous editors, and co-editing through a reverse proxy
  - browser suites that still click sidebar buttons outside the current product area: `backup-policies`, `operations`, `imports`, `moves` and others, broken by the area navigation (!54) rather than this change

## Action runtimes — 2026-10-10

- Complete Go suite (real Deno, Trivy and restic), `go vet`, gofmt, and Linux amd64 and arm64 builds. `TestComposeProcessCancellation` (unchanged module) timed out once while browser tests ran alongside and passed when rerun.
- `internal/server` `TestActionRuntimes`, against a TLS Docker engine fixture that "runs" containers:
  - validation of runtimes, servers, images, commands, SQL databases, connections and shared-value bindings
  - a Python run: entrypoint and command, `/work` files and arguments, a shared secret as an environment variable, the image used without a pull when present, the API reached with the run's token, the token revoked afterwards, and the container labelled and removed
  - a non-zero exit failing the run
  - Ansible with an image pull, its inventory and command
  - the container runtime with an image and `sh -c` command
  - cancellation during a run, removing the container
- SQL in the same test:
  - real PostgreSQL: several statements with rows and affected counts, a parameter, a failing query
  - BigQuery and Snowflake against local fakes of their APIs, which verify the service-account OAuth assertion and the key-pair JWT (issuer fingerprint and signature)
  - MySQL, SQL Server and Oracle skipped without real servers
- Default images: every image and tag resolved in its registry (Docker Hub, GHCR, MCR) on 2026-10-10. Entrypoints and paths were read from the image configs: DuckDB's binary is `/duckdb`, and PowerShell images name `pwsh-preview`, so the command uses whichever exists.
- Browser:
  - `action-runtimes.mjs`: choosing runtimes swaps templates and highlighting, with no TypeScript errors on other languages; container settings save and reload; Ansible and container fields; a real SQL run against PostgreSQL; the phone layout
  - `actions.mjs` (real Deno), `automation-workspaces.mjs`, `procedures.mjs` and `schedules.mjs`
  - Screenshots reviewed.
- OpenAPI regenerated and validated (297 operations); TypeScript client tests, prettier and theme checks pass.
- Not verified here:
  - running the default images in real containers. Docker Desktop's WSL backend on this machine stopped responding during testing, and restarting it needs administrator rights.
  - MySQL, SQL Server and Oracle against real servers, and the real BigQuery and Snowflake services
  - agent-managed servers streaming container output
  - `-race`, the container images, and the Rust client compile

  These are tracked as RT-LIVE.

## Action inputs, drafts and results — 2026-10-10

- Complete Go suite with real Deno, Trivy, restic and the language interpreters below, `go vet`, gofmt, and Linux amd64 and arm64 builds. `TestAccountsRepositoriesAndExecution` (Git) and `TestStagesParallelAndSequential` (Procedures) timed out while browser tests ran alongside. Both passed when rerun on their own.
- `internal/modules/actions` unit tests:
  - parameters read in every supported language (TypeScript, Python, PHP, Ruby, Bash, PowerShell, Nushell, SQL comments)
  - scripts without `main`
  - schema validation, defaults, nested errors and secret inputs
  - merging customisations across signature changes
  - each language's entry point
  - a `main` without parameters (found by the browser test and fixed)
- `TestWrappers` ran the generated wrappers on real interpreters, passing inputs and reading `result.json`:
  - Node.js 24
  - Python 3.13.16
  - PHP 8.4.26
  - Ruby 3.4.11
  - PowerShell 7.6.6
  - Git Bash
  - All downloads were checksum-verified.
- `internal/server` `TestActionAuthoring`, real Deno and PostgreSQL:
  - inference on save through the API, customisation kept on later saves
  - validation errors (400), and a secret input whose decrypted value reaches the script without appearing in the output
  - stored results, including in the workspace run details
  - drafts and draft tests
  - deploy with a message, version history and detail
  - a stale draft rejected with 409
  - the call endpoint (200 with result)
  - a Procedure `action.run` step with inputs
  - SQL inputs declared in comments, with a result table
- `TestActionRuntimes` now also checks that a container run's `/work/result.json` is read back through the archive API before removal.
- Browser:
  - `action-authoring.mjs`: inputs read from `main()` and customised, the form preview, draft status, a test through the generated form with required-field errors, result tables, comparison, deploying with a message and history, running the deployed version with the form and JSON views, a sandboxed HTML result whose script cannot reach the app, and the phone layout
  - `actions.mjs` (real Deno), `action-runtimes.mjs`, `automation-workspaces.mjs` (a partner deploying a shared draft), `procedures.mjs`, `schedules.mjs`, `vulnerabilities.mjs`, `workspaces.cjs`, `reading.cjs`
  - Screenshots of the Inputs tab, test form, result table, comparison and HTML result reviewed. This fixed the Inputs hint shown before inference answers, and the row-count padding.
- OpenAPI regenerated and validated (306 operations), clients regenerated; TypeScript client tests, prettier, typecheck and theme checks pass.
- Not verified here:
  - wrappers inside the default container images. Docker Desktop's WSL backend is still unresponsive on this machine and needs a reboot or an administrator restart. The wrappers ran on the same interpreter versions outside containers.
  - Bun, Nushell and the browser-automation image's Python wrapper on their real runtimes
  - results from agent-managed servers

  These join RT-LIVE.

## Action dependencies and shared code — 2026-10-10

- Complete Go suite (real Deno, Trivy, restic, PostgreSQL and the interpreters below), `go vet` and gofmt.
- `internal/modules/actions`:
  - unit tests for import inference in every ecosystem, requirements blocks, dependency sets and manifest keys, registry configuration files, lockfile parsing, codebase checks and the `/work` archive, and shared-module references
  - `TestInstallers` ran each installer's real resolve and install scripts, then imported the installed packages from a separate run directory, as a run container does:
    - pip 26.2.1 on Python 3.13.16 (python.org's NuGet package, SHA-512 checked)
    - npm on Node.js 24
    - Bun 1.4.3
    - Go 1.26
    - Composer 2.10.3 on PHP 8.4.26
    - Bundler on Ruby 3.4.11
    - PSResourceGet on PowerShell 7.6.6
    - All downloads were checksum-verified, and the packages came from the public registries.
- `internal/s3` `TestClient`: put, head, get and delete on rclone 1.75.2's S3 server (checksum-verified), which checks Signature Version 4. A key with spaces and `+` is stored under its decoded name, and a wrong secret is refused with `SignatureDoesNotMatch`. This test found the client encoding keys twice. MinIO no longer publishes binaries (HTTP 410), so rclone stood in for it.
- `internal/server` `TestActionDependencies`, through a Docker engine that runs containers as local processes with the real tools:
  - a workspace default set, inference and a shared module
  - a codebase whose top-level module is not taken for a package
  - a private pip index that requires credentials (pip sent them)
  - the lock resolved on save, then the first run installing into a volume and copying it to S3
  - the second run reusing the volume
  - a second server restoring from S3 without installing
  - a lock adopted from `push` without resolving again
  - pruning an unused cache, removing a cache, refreshing a lock
  - Deno resolving bare imports through an import map, locked with `--frozen`, with a shared module
  - `wmi actions metadata` and `wmi actions push` with a codebase and deploy messages
- Browser:
  - `action-dependencies.mjs` (real Deno and npm): set validation, a default set, a private registry credential, the lock and lockfile in the editor, updating the lock, uploading a codebase, then deploying and running with it, and the phone layout
  - `actions`, `action-authoring`, `action-runtimes`, `automation-workspaces`, `procedures` and `schedules`
  - Screenshots of the settings page and the editor tab reviewed.
- OpenAPI and the clients regenerated; the contract, client freshness and Deno declaration tests pass.
- Not verified here:
  - installs inside the default images on real Docker engines and agents (Docker Desktop is still unavailable on this machine)
  - Cargo, NuGet, CRAN and Ansible Galaxy, which have no local toolchain here
  - private registries other than pip
  - S3 on AWS or other providers

  These are tracked as DEP-LIVE.

## Visual workflow orchestration — 2026-10-10

- Complete Go suite (real Deno, Trivy, restic, PostgreSQL and the interpreters), `go vet`, gofmt, and Linux amd64 and arm64 builds.
  - The schedules test caught a failed occurrence that showed the preparation error's text; that was reverted.
  - `TestRealGitHTTPSFetch` timed out reaching GitHub once and passed when rerun.
- `internal/modules/flows`:
  - expressions in goja: values, objects, template strings, errors and a runaway loop interrupted after a second
  - definition checks naming every problem
  - failure messages taken from a step's output
- `internal/server` `TestFlows`, with real Deno steps through the server:
  - inputs checked against the schema, an inline script, an Action step, and a parallel for loop with item and index
  - a conditional branch falling to its default, parallel branches, and a while loop ended by a stop condition
  - three attempts of a failing step with continue on error, and a one-second timeout
  - a cached result reused by the next run, a skipped step and a one-second sleep
  - a subflow, and early return through the call endpoint while the rest finished
  - a failure handler that receives the script's own error, and a top-level stop that marks the run skipped
  - mocks applied to test runs and ignored by saved runs
  - duplicate IDs, bad expressions, missing Actions and a flow that runs itself, all refused
  - YAML export and import
  - the workspace catalog, item detail, a run's steps for members, and a step's own execution
  - a Schedule that runs a Flow and blocks deleting it, and the trash and restore
- Browser:
  - `flows.mjs` (real Deno), building the flow through the UI:
    - insert points, a script typed into Monaco with its input inferred, an Action step and a loop
    - expression inputs
    - grouping and collapsing, duplicating, deleting and moving steps, and a Markdown note
    - saving, then a test run and a saved run with step states, loop counts and step results
    - OpenFlow YAML import with a branch and a subflow, and expanding the subflow
    - the workspace inspector's graph, the Schedules target list and the phone layout
  - `action-dependencies`, `actions`, `action-authoring`, `action-runtimes`, `automation-workspaces`, `procedures`, `schedules` (its expected wording updated), `openapi` (332 operations), `workspaces.cjs` and `reading.cjs`
  - Screenshots of the editor and a run reviewed. This led to notes that no longer cover steps on narrow canvases, export buttons, a runs list that follows the watched run, and an editor that fits phone width.
- OpenAPI and the clients regenerated; the contract, client freshness and Deno declaration tests, the TypeScript client tests, prettier and the theme check pass.
- Not verified here:
  - container-runtime steps on real Docker engines and agents (Docker Desktop is still unavailable on this machine)
  - long runs near the execution timeout and across a Core restart
  - large parallel loops under load
  - documents exported from Windmill itself

  These are tracked as FLOW-LIVE.

## Durable workflows as code — 2026-10-10

- Complete Go suite (real Deno, Node.js, Python, Trivy, restic, PostgreSQL and the interpreters), `go vet`, gofmt, and Linux amd64 and arm64 builds.
  - The suite caught a stale OpenAPI document and clients after the runtime info gained the workflow helpers; they were regenerated.
  - `TestRealGitHTTPSFetch` timed out reaching GitHub once and passed when rerun.
- `internal/modules/actions` `TestWorkflowReplay`, with real Node.js and Python running the SDKs replay by replay:
  - a recorded step, two tasks registered together, a sleep, and an Action call that fails and is caught
  - recorded results returned on replay, and a changed call order refused
- `internal/server` `TestWorkflows`, through the full server:
  - a Deno workflow with a step, parallel tasks, an Action call, a Flow call, a two-second sleep and a caught failing Action, finishing in six replays
  - no active executions while the run sleeps
  - the call endpoint waiting for the whole run, cancelling a sleeping run (then 409), and a failing workflow's error
  - Flow steps refusing a workflow Action
  - a Python workflow in containers through the local engine fixture
- Browser:
  - `workflows.mjs` (real Deno):
    - the editor resolving the `./workflow.ts` import with no type errors, and the durable workflow marker
    - a run's live diagram with a step, two parallel tasks, an Action call and a sleep
    - a call's result and execution, the run's result, and the workflow runs table
    - cancelling a sleeping run, and the phone layout
  - `flows`, `actions`, `action-authoring`, `action-dependencies`, `action-runtimes`, `automation-workspaces`, `schedules`, `procedures`, `openapi` (335 operations), `workspaces.cjs` and `reading.cjs`
  - Screenshots of a run reviewed on desktop and phone. This led to node text for steps and sleeps instead of the Flow wording.
- TypeScript client tests and Prettier.
- Not verified here, because Docker Desktop is unresponsive:
  - container runtimes on real Docker servers and agents
  - Bun workflows
  - sleeps of hours across Core restarts
  - runs with hundreds of parallel tasks

  These are tracked as WFC-LIVE.

## Approvals, schedules and HTTP routes — 2026-10-11

- Complete Go suite (real Deno, Node.js, Python, Trivy, restic, PostgreSQL and the interpreters), `go vet`, gofmt, and Linux amd64 and arm64 builds.
- `internal/server` `TestApprovals`, with real Deno:
  - workspace groups (members only, unique names)
  - a workflow approval with a form, a group and no self-approval:
    - its starter is refused
    - anonymous resume links are refused
    - a bad form response is rejected
    - a group member approves, and the response reaches the workflow
  - links built inside the workflow match the server's
  - resume and cancel links answering approvals open to anyone, with a caught rejection
  - an approval that expires and fails its run
  - a Flow that waits inside a parallel branch:
    - it holds no execution while it waits
    - it resumes on a new execution after approval
    - finished steps (including the other branch) do not run again
    - the response reaches a later step through `resume`
  - cancelling a waiting Flow closes its approval
- `internal/server` `TestScheduleRunnables`, with real Deno:
  - a one-time Action Schedule with its own arguments, disabled after it ran
  - primary Schedules, one per Action
  - an error handler after a failed run, and a recovery handler after the next success
  - a polling check starting one run per item, then skipping on its kept state
  - a durable workflow followed to its end
  - the timeline of past and upcoming runs
  - the existing schedules tests still pass
- `internal/server` `TestHTTPRoutes`, with real Deno:
  - path checks and conflicts
  - a sync route behind a route-scoped token, with path parameters, query and body as arguments, and input checks
  - a preprocessor, the whole request as one argument, and a raw response
  - an async route with HMAC signatures, and a route for signed-in users
  - a streaming route with output, `WMI_EVENT` events and the result
  - static files in a sandbox
  - Action and Flow webhook endpoints with scopes and input checks
  - job and Flow run event streams
  - token use and revocation
- Browser:
  - `approvals.mjs`:
    - a group made in workspace settings
    - a workflow approval its starter cannot give, answered by the group member from the inbox
    - a Flow approval step built in the editor and answered in the run view
    - the public approval page on a phone
  - `http-routes.mjs`:
    - a token-protected route and a scoped token created and used
    - a streaming route
    - a static route with uploaded files
    - a signing secret
    - the phone layout
  - `schedule-runnables.mjs`:
    - the frequency builder
    - an Action with arguments from its inputs
    - the primary Schedule and a failure handler
    - a one-time run, the timeline, the Action's Schedules
    - the phone layout
  - `schedules`, `workflows`, `flows`, `actions`, `action-authoring`, `action-dependencies`, `action-runtimes`, `automation-workspaces`, `procedures`, `openapi` (358 operations), `workspaces.cjs` and `reading.cjs`
  - The `webhooks` suite needs its own harness and was not run.
  - Screenshots reviewed. They led to:
    - prompts that work inside the Flow editor (no nested forms)
    - a confirmation after answering in the inbox
    - one "Now" marker on the timeline
    - spacing between run links
- The OpenAPI document now describes raw JSON fields (results, forms, payloads) as any JSON value; the clients were regenerated and their tests pass. Prettier passes.
- Not verified here, because Docker Desktop is unresponsive:
  - container runtimes on real Docker servers and agents
  - public URLs behind a reverse proxy
  - waits of days across restarts
  - real external providers

  These are tracked as TRG-LIVE.

## Full-code internal applications — 2026-10-11

- Complete Go suite (real Deno, Node.js, Python, Trivy, restic, PostgreSQL and the interpreters), `go vet`, gofmt, and Linux amd64 and arm64 builds.
  - `TestConcurrencyPauseAndSingleDispatcher` failed once while the browser suites' server held the jobs lock on the same database, and passed when rerun alone.
- `internal/appbuild` `TestBuildTemplates` builds the React, Svelte and TypeScript templates:
  - React, ReactDOM and Svelte installed from npm by Deno
  - Svelte compiled by the app's own compiler, with its styles
  - the wmi module bundled in, and the stylesheet linked
  - build errors that name the file, path checks, and the generated declarations
  - Deno installs packages through directory junctions on Windows; a resolver plugin finds packages without `exports` there.
- `internal/server` `TestApps`:
  - a React app from its template, with a second backend and a PostgreSQL table, deployed through a real build
  - the sandboxed files: CSP, framing and content types, and unknown builds refused
  - backends called by a workspace viewer, run as the publisher, with input checks and request protection
  - allowed table operations and columns, refusals for other columns, unsafe identifiers, unfiltered updates and forbidden deletes
  - a preview of unsaved files for administrators only, the CLI's backend test endpoint, the viewer policy, anonymous publishing behind the setting, the workspace catalog, builds and the trash
- `internal/server` `TestAppsCLI`:
  - `wmi apps new` for Svelte, then `push --deploy` with a real build, `list` and `pull`
  - `wmi apps dev` serving the shell and the app, running a backend from the local file on Core, writing `wmi.d.ts`, and rebuilding after an edit
  - Builds first ran under DATA_DIR inside the OneDrive-synced repository, where the Svelte compile hung; builds now use the system's temporary directory.
- Browser:
  - `apps.mjs`, with real Deno and npm:
    - a React app created in the page and edited in Monaco, with no type errors for the wmi module and the app's own imports
    - the backends tab, a preview in a frame, and a deploy
    - a workspace member using the app in its sandbox (no `allow-same-origin`), with a typed backend call
    - sign-in for visitors on a phone, the builds table, and the editor's phone layout
    - The run found and fixed:
      - JSX handlers that needed contextual types without React's own
      - pages under /apps/ that the security headers kept out of frames
      - module scripts blocked in the opaque-origin sandbox, fixed with the server's origin in the CSP and CORS on build files
  - `actions`, `action-authoring`, `action-dependencies`, `action-runtimes` (the shared code editor changed), `flows`, `workflows`, `approvals`, `http-routes`, `schedule-runnables`, `schedules`, `automation-workspaces`, `procedures`, `openapi` (371 operations), `workspaces.cjs` and `reading.cjs`
  - Screenshots of the editor, a running app and the phone layouts reviewed.
- TypeScript client tests and Prettier.
- Not verified here, because Docker Desktop is unresponsive:
  - Linux builds with private registries
  - Python backends on Docker servers
  - MySQL tables
  - anonymous apps on a public URL

  These are tracked as APP-LIVE.

## Triggers, workers, run history and delivery — 2026-10-11

- Complete Go suite (real Deno, PostgreSQL with `wal_level=logical`, Git and the interpreters), `go vet`, gofmt, and builds of the server, `wmi` and `wmi-worker` for Linux amd64 and arm64, macOS arm64 and Windows amd64.
  - In the full parallel run, `TestRealGitHTTPSFetch` (its 30-second deadline) and `TestComposeProcessCancellation` (its promptness check) timed out under load; both passed when rerun alone.
  - Two tests asserted old limits (four concurrent jobs, nineteen runtimes) and were updated.
- `internal/server` `TestEventTriggers` (11 s), every source against an embedded broker or a stand-in for its API:
  - Event Grid's validation handshake, a wrong token, deliveries, and a disabled trigger answering 503
  - email over Core's SMTP receiver (wrong tokens refused with 550) and over IMAP (`go-imap`'s in-memory server; older messages skipped)
  - a WebSocket server with initial messages and an Authorization header, and a source that cannot be reached showing its error
  - MQTT (`mochi-mqtt`), Kafka in a consumer group from the beginning (`kfake`), NATS in a queue group (an embedded `nats-server`)
  - PostgreSQL logical replication: inserts, updates and deletes once the slot is active, typed values, the event count, version-checked deletion and the slot dropped with the trigger
  - SQS with Signature Version 4 recomputed by the stand-in, and messages deleted once queued
  - Pub/Sub with a service account key (a JWT exchanged at the key's token URI), acknowledged
  - Google Drive changes and Calendar sync tokens, and Nextcloud activity filtered by type
  - The signer also matches AWS's `get-vanilla` test vector, and email parsing covers multipart, quoted-printable, encoded headers and attachments.
- `internal/server` `TestWorkers` and `TestFlowControls` (from the earlier part of this branch), rerun in the suite:
  - an in-process worker running Deno, Python and PowerShell; priority, debounce, cancellation, the initialization script and autoscaling; a lost worker
  - SSH against an in-process server; service logs; run history filters, output search, resolution, deletion after use and retention
  - Flow steps deleted after use, step priorities, and restarts from a step with the latest version
- `internal/modules/git` `TestCommitAndFiles` and `TestProviderTokens`:
  - commits to a real HTTPS repository (Git's `http-backend` behind TLS): creating the branch, replacing only the owned directory, no commit when nothing changed, the author, and a refused token
  - GitHub App JWTs checked by the stand-in's RSA verification, with cached installation tokens; GitLab project access tokens created, rotated when near expiry, and saved
- `internal/server` `TestDelivery` (21 s):
  - versions with messages, diffs, redeploys, unchanged saves keeping no version, and variable history with secrets shown only as fingerprints
  - definitions as files, and problems reported with their lines
  - protection refusing direct changes, bypass users audited, protected rules, apps open to anyone and forks refused
  - a test Action named by its comment running on deployment
  - a promotion bringing a route's Flow and Action, gated by an approval from someone other than the requester, applied as the chosen identity, with versions in the target; a failing test and drift blocking the next one, a refresh, and a bypass apply
  - run links shared, read publicly, revoked, and refused where the workspace restricts them
  - a fork with its prefix and disabled route, fork and parent changes, an update from the parent, and a conflict
  - Git sync committing a deployment and deploying an edit and a new Flow pushed to the repository through the webhook, without committing back
  - a promotion to a second instance with its API key
- `internal/server` `TestMCP`: initialize, a notification, tools listed with an Action's input schema, an Action and a Flow run as tools, a Flow validated, saved, read back, versioned and deleted, an invalid Flow refused, protection refusing a save, and unknown tools and methods.
- `internal/server` `TestCLIDelivery`: `wmi init`, `lint` with file and line, `sync diff`, `push` with an environment's variables (and a second push that changes nothing), `flows list|run`, `triggers list`, `versions list`, `sync pull` removing stale definitions but not other files, and `promote request|apply`.
- `internal/definitions`: files round trip (scripts beside their YAML, App files, variables), lint, the diff, and the VS Code schemas' freshness.
- Python client (`unittest`, Python 3.13 and 3.8) and VS Code extension (`node --test`: pull, push with problems, running an Action, and activation registering every command, against local servers); TypeScript client tests; Prettier.
- Browser:
  - `delivery.mjs`, with real Deno:
    - an Event Grid trigger made in the page, run by a delivery to its endpoint
    - executions searched by output, with inputs, result and peak memory; a public link read in a fresh browser; a failure marked resolved and filtered out
    - a worker group and its token
    - versions compared (removed and added lines) and redeployed
    - pairing, a path prefix and a test in Delivery settings; production protection refusing a direct save
    - a promotion requested from the paired workspace and applied, with the production banner
    - service logs searched, and the phone layout
  - Regression suites: `actions`, `action-authoring`, `action-dependencies`, `action-runtimes` (the runtime fields changed), `flows` (the step editor changed), `workflows`, `approvals`, `http-routes`, `schedule-runnables`, `schedules`, `automation-workspaces`, `procedures`, `apps`, `openapi` (424 operations), `workspaces.cjs` and `reading.cjs`
  - Screenshots of the trigger editor, executions with filters, versions, a promotion and the phone layout reviewed.
- Not verified here: real brokers and cloud services (AMQP has no embedded broker, so it was not run at all), workers on other machines and operating systems, autoscaling through a cloud API, real GitHub Apps and GitLab tokens, TLS between instances, VS Code itself and MCP from AI clients. These are tracked as OPS-LIVE.

## Backup and recovery — 2026-10-11

- Complete Go suite (real restic 0.18, rclone serving S3, SFTP and REST, PostgreSQL, and a real enrolled agent over mutual TLS), `go vet`, gofmt, and builds of the server, `wmi`, `wmi-worker` and the agent for Linux amd64 and arm64, macOS arm64 and Windows amd64.
  - The first full run ran out of disk space on the build drive (the Go build cache had reached 8 GB): `TestObscure` failed when rclone could not run, and the `internal/server` package exceeded Go's default 10-minute test timeout. After clearing the cache, the run with `-timeout 60m` passed everything except `TestImageUpdates`.
  - `TestImageUpdates` hit 409 because an automatic update queued by the scheduled check (guarded since WMI-1087, so it watches health before finishing) was still running under load when the test asked to update now. The test now waits for queued updates first; it passed four times alone before the change and twice after.
- Repository destinations (`TestBackupS3Repositories`, `TestBackupSFTPRepositories`, `TestBackupRESTRepositories`, `TestBackupRcloneRepositories`, `TestBackupRepositoryChecks`, `TestBackupRepositorySecrets`, `TestBackupRepositoryImport`, `TestBackupRepositoryMeasure`, `TestBackupRepositoryImmutability`, `TestBackupMounts`):
  - backups and restores through rclone's S3 server with endpoint, bucket, prefix and region; SFTP with a password and with a key, refused on a wrong pinned host key; REST with a private CA, including an append-only server
  - rclone backends with plain and obscured options (`TestObscure` checks the obscuring against `rclone reveal`)
  - connection tests reporting ready, empty, wrong password and unreachable; disabled repositories refused by policies
  - passwords and credentials from shared values; one record per repository location
  - an existing repository imported with its snapshots and provenance; size measured as serialized maintenance
  - append-only and object-locked repositories never forgotten or pruned, refused by Core and by the agent
  - host paths through authorized `-backup-mount` mounts, Windows drive letters translated, read-only and missing mounts refused before writes
- Execution and snapshots (`TestBackupRecoveryHandlers`, `TestBackupRepositoryQueue`, `TestBackupInterruptedRecovery`, `TestBackupCatalogSync`, `TestBackupSnapshotList`, `TestBackupSnapshotRecordRemoval`, `TestBackupHistoryAfterDeletion`, `TestBackupDashboard`): retention after backups, integrity checks and restores as executions; one job per repository with waiting reasons and deadlines; opt-in retry after a lost agent connection while restores keep the no-replay rule; catalog reconciliation after runs, on request and periodically; filtered, paged snapshot lists; catalog-record removal with typed confirmation; history kept after deleting a policy, server or repository and reattached when the repository returns; dashboard totals and trends.
- Integrity, browsing and recovery (`TestBackupRepositoryVerifyModes`, `TestBackupSnapshotBrowse`, `TestBackupSnapshotDownload`, `TestBackupReviewedRestore`, `TestBackupRestoreInPlace`, `TestBackupRestoreGuards`, `TestBackupVolumeRestoreGuard`, `TestBackupRestoreTest(s)`, `TestBackupRecoveryEvidence`): metadata, sampled and full checks naming damaged packs after a pack was corrupted on disk; browsing through a replacement agent; single-use one-minute download tickets for files and ZIP directories with path boundaries; reviewed restores refused when the destination changed after review; in-place restores skipping paths running containers use; restore tests reading recovered data back; recovery validation with database checks and measured time.
- Coverage and safe change (`TestBackupCoverage`, `TestHostStatus`, `TestProxmoxDiscovery`, `TestHostUpdateCheck`, `TestImageUpdates`, `TestBackupGate`, `TestHostPackageUpdates`, `TestProxmoxGuestUpdates`): the coverage map with stale and unprotected resources; uptime and restart needs read only by administrators; Proxmox inventory from a stand-in that checks the token header and pinned certificate; pending OS updates from real package-manager output (apt, dnf, apk, zypper fixtures); floating-tag flags; warn and block gates on snapshot age, copies and verification; image updates rolled back when the health check fails, with the data decision held; OS package runs inside maintenance windows with a reboot through the agent; Proxmox guest updates with a second approver, snapshot and rollback.
- Keys, limits and platform backups (`TestBackupBandwidthLimits`, `TestLimitRestic`, `TestBackupKeyRotation`, `TestDisasterRecoveryDrill`, `TestProxmoxBackups`, `TestKubernetesVolumeProtection`): effective bandwidth limits passed to restic and rclone; repository keys added, rotated and removed with snapshots still readable by the new key and not the old; key reveal needing a recent sign-in; a full-Core recovery drill restoring the database dump, data directory and master key into a fresh installation that the existing agent reattaches to; vzdump backup, verify and restore against a Proxmox stand-in; CSI snapshot plans, quiesce hooks, restore drills and restores against a Kubernetes API stand-in.
- Notifications and operations (`TestBackupNotifications`, `TestNotificationInbox`, `TestAlertDeliveries`, `TestBackupHealthchecks`, `TestNotificationExamples`, `TestPasswordReset`, `TestProbes`, `TestRetentionBySeverity`, `TestVersions`, `TestTelemetry`, `TestBackupCLI`, `TestBackupSafety`, `TestAdminMFAReset`, `TestDisplayName`):
  - backup and maintenance events to Alerters with context; a per-user inbox with unread counts
  - deliveries retried with bounded backoff to exhaustion; Healthchecks.io start, log, fail and success pings carrying the run ID
  - documented webhook payloads matched against the payloads Core sends, with signatures checked by the example verification script
  - password reset by email through an SMTP stand-in: rate limits, expiry, single use and sessions ended
  - `/livez` and `/readyz` with a stopped scheduler and database
  - separate retention for informational and problem runs; version and update display from a release-feed stand-in; telemetry off by default and its bounded payload
  - `wmi backup-policies` and `wmi repositories`
  - the safety risks: encryption, partial multi-destination failure, retention isolation, locks, cancellation and disconnection
  - administrator MFA resets ending sessions; display names separate from the login
- Agent packaging (`TestBundledTools`, `scripts/package-agents.sh`): the Windows archive was built and its agent enrolled and backed up with the bundled restic, with no restic on PATH. WSL was unavailable, so the Linux armv7 and MIPS archives were built but not run.
- Helm 3.16.4: `helm lint deploy/helm/wemanageit` passes; `helm template` renders the Deployment, Service, PersistentVolumeClaim and Secret with `/livez` and `/readyz` probes, and refuses to render without a database setting.
- Browser (`backup-policies.mjs`, against the real server): repositories of each kind with connection tests, policies, snapshots, browsing, downloads and reviewed restores, the dashboard, coverage, gates, keys, bandwidth, notification inbox, deliveries, Healthchecks, mail server and password reset forms, version display, telemetry, the installable app's manifest and service worker, authenticator QR codes, MFA resets and display names. The other browser suites were not run: about ten of them already failed before this branch on navigation that has since changed.
- Containers and whole machines (`internal/agent` `TestContainer*` and `TestMachine*`, `internal/server` `TestBackupContainerRecovery` and `TestBackupMachineRecovery`, browser `recovery.mjs`): container captures with pause and exec consistency and image snapshots, restores alongside, in place and as tests against a fake Docker engine; machine images of a fake host root with real restic, layouts from faked disk tools, bare-metal plans and a rebuild whose disk commands are checked in order; the recovery API through Core with an enrolled agent; and the Recovery wizard in a browser against the real server with agent answers as fixtures. Real disks, bootloaders, live systems and engines are `MACHINE-LIVE` and `CONTAINER-RESTORE-LIVE`.

Not covered here: real cloud storage (AWS S3, B2, R2, Google Drive, OneDrive, Azure), Proxmox VE and Kubernetes clusters, host package managers on real distributions, agent platforms other than Windows, real mail and chat services, and the Helm chart in a cluster. These are tracked by BK-LIVE, BACKUP-POLICY-LIVE, PROXMOX-LIVE, K8S-PROTECT-LIVE, HOSTPKG-LIVE, IMGUP-LIVE, NOTIFY-LIVE, AGENT-PLATFORM-LIVE and HELM-LIVE.

## Pangolin integration — 2026-10-12

Superseded: Pangolin is now a plugin (see Plugin API 3 and the Pangolin plugin, 2026-10-14); these Go tests and `pangolin.mjs` were removed with it.

- Complete Go suite with `-timeout 60m`, `go vet`, gofmt, regenerated OpenAPI document and clients (no changes), and builds of the server, `wmi`, `wmi-worker` and the agent for Linux amd64 and arm64, macOS arm64 and Windows amd64.
  - Under the load of the full run, `TestRealGitHTTPSFetch` and `TestCommitAndFiles` (`internal/modules/git`) hit context deadlines and `TestComposeProcessCancellation` (`internal/modules/stacks`) was not cancelled in time. Both packages are unchanged on this branch and passed when rerun on their own.
- Every Pangolin test runs against `pangolintest`, a stand-in that enforces Pangolin 1.24.0's published OpenAPI contract on every request (routes, query parameters and body schemas) and fails the test on any violation. Enforcing it found three request-shape defects, which are fixed: target updates now send the whole target, resource updates no longer send a mode, and roles are paged by `pageSize`.
- Connections and adapter (`TestPangolinConnections`, `TestPangolinAdapter`, `TestPangolinOlderRelease`): organization and root keys, private CAs, read-only tests, redaction, `/public-resource` and older `/resource`-only route families, permission and edition discovery, bounded retries and undo of partial operations; the main workflows against an older release.
- Inventory, exposure and publishing (`TestPangolinInventory`, `TestPangolinWorkloadAccess`, `TestPangolinVulnerabilityExposure`, `TestPangolinPublish`): imports mapped to containers listed through a real enrolled agent, ambiguous and stale evidence, ingress in vulnerability priorities and reports, reviewed publish plans with conflicts, idempotent applies, partial failures and unpublishing.
- Sites, GitOps and changes (`TestPangolinSites`, `TestReplaceNow`, `TestPangolinBlueprints`, `TestPangolinChanges`, `TestBehindPangolin`): site provisioning, adoption, credential rotation and connector updates through a real agent; blueprints in resource syncs with drift and single ownership; approved target and access changes in maintenance windows with rollback and Procedure steps; Core behind a Pangolin-like proxy with WebSockets, CLI tokens and OIDC callbacks, never trusting identity headers.
- Containment, recovery and protection (`TestPangolinContainment`, `TestPangolinRecovery`, `TestPangolinProtection`): reviewed restrictions that reconcilers cannot undo, restored on revoke, fix and expiry; drills and recoveries from a real restic backup through a real agent with isolation, readiness, target switching and rollback; the self-hosted protection recipe run by a real agent with real restic, the backup gate and evidence export.
- Events (`TestPangolinEvents`): health alerts raised and resolved, polled and streamed events caught up without gaps, deduplication, redaction, audit, retention, edition limits and staleness.
- Unit tests for workload matching, Docker parsing, label keys, component images, blueprints, redaction, refusal classification, API addresses and the contract checker.
- Browser (`pangolin.mjs`, against the real server and the stand-in): connections, capabilities, inventory, site links, workload access, publishing, sites, changes, recoveries, protection, events and containment fields.

Not covered here: real Pangolin installations (Community, Enterprise and Cloud), real Newt connectors and tunnels, and Pangolin's own event streaming. These are tracked by PANGOLIN-LIVE.

## Plugin API 3 and the Pangolin plugin — 2026-10-14

Branch `claude/pangolin-plugin-migration-7b3d7f` (on `claude/plugin-core-access`), and wemanageit-plugins branch `pangolin`.

- **Go:** `go build ./...`, `go vet` and gofmt; the OpenAPI document and clients regenerated. `internal/pluginkit`, `internal/modules/plugins`, `procedures`, `gitops`, `alerts`, `vulnerabilities`, `auth`, `api`, `internal/definitions` and `internal/cli` pass against PostgreSQL and Deno.
- **`internal/pluginkit`:** API 3 manifests: named connections, host functions, schedules (1 minute to 24 hours), start-up and install handlers, hooks, every contribution, `certificate` and `sharedValue` fields, `optionsFrom`, job handlers with timeouts and `view` sections; each rule has a failing case.
- **`internal/modules/plugins`** (`TestHostFunctions`, end to end in Deno with two named connections): storage with compare-and-set, secrets kept hidden, a job's log in its Execution, alerts of declared types only, audit (caller and external actor), identity grants that never reach administrator and revoke only their own, legacy tables only for official plugins, the install step recreating a connection under its old ID once (and failing without legacy access while the plugin stays installed), schedules and start-up per connection claimed once, hooks authenticated by the plugin, and every contribution adapter.
- **`internal/modules/procedures`** (`TestPangolinStepsBecomePluginSteps`, `TestSignatureAndDefinitionValidation`): saved `pangolin.change`/`pangolin.recovery` steps become the plugin's with `<connection>|<id>` targets, unknown targets are dropped and other steps are untouched; plugin targets are validated.
- **`internal/modules/gitops`** (`TestPluginSyncKinds`): plugin tables in Resource Sync, typos still refused.
- **`internal/server`**, complete with `-timeout 60m -parallel 4`: everything passes except `TestActionsRunWithDeno` ("running Action should hold one credential, found 0"), which fails the same way on the base commit 49416cb. In an earlier run `TestWebsites` timed out under load and passed alone.
- **Web:** `tsc --noEmit`.
- **wemanageit-plugins:** `deno task check` (fmt, lint, type check), `scripts/catalog.ts check` for every plugin, and `deno task test` (44 tests). The Pangolin plugin's handlers run against a stand-in that enforces Pangolin 1.24.0's OpenAPI document on every request, covering connections, inventory, publishing, sites, blueprints, changes and containment, recoveries, events, identity alignment, carrying over the built-in integration's tables, and rendering every page. Packing both catalog channels was dry-run: `stable` holds Mailcow and Cloudflare, `v2` all three.

Not covered here: browser suites against the plugin's pages and contributions, a real upgrade of an installation that used the built-in integration, and real Pangolin installations (PANGOLIN-LIVE).

## Plugin API 4 — 2026-10-15

Branch `claude/plugin-api-4` (on main after plugin API 3), on Windows with PostgreSQL 18 and Deno 2.

- **Go:** `go build ./...`, `go vet` and gofmt; the OpenAPI document and clients regenerated. Every package outside `internal/server` passes, as does the API contract test.
- **`internal/pluginkit`** (`TestAPI4Example`, `TestAPI4Problems`, `TestAPI4Gates`, `TestPins`):
  - the example manifest;
  - a failing case for every API 4 rule: charts, details (no nesting), events, sources, webhooks, Flow steps, outputs, pins, and pin with via;
  - `billing`, `support` and charts refused below API 4.
- **`internal/modules/plugins`** (`TestAPI4`): the example plugin with two named connections.
  - Files: bytes and text become checked downloads, and each is audited.
  - Polling: events per connection with a cursor, alerts raised and resolved with their keys, and triggers fired with connection names. A second poll repeats nothing, and each event is in Activity.
  - Webhooks: 404 until a secret exists, then a wrong signature gets 401 (counted and audited once). An accepted delivery is recorded once, a critical alert comes from a webhook, and the handler can answer itself. Source states never include the secret.
  - Flow steps: inputs coerced, refused when required, outside the options, the wrong type or undeclared; the connection by name; handler errors returned; only active administrators; calls audited.
  - Contributions (Flow steps, events, event alerts), one extracted bundle copy, and cleanup when a connection is removed or the plugin uninstalled.
- **`internal/modules/plugins`** (`TestPinnedHost`, `TestCheckRoutes`, `TestNormalizeFile`, `TestVerifyWebhook`, `TestStepOutputs`):
  - a self-signed `httptest` server reached only through Core with the right fingerprint, entered with colons; a different fingerprint refused; without a pin, Deno refuses the certificate;
  - pin and agent together refused;
  - file names, types and limits;
  - HMAC, bearer, named-header and query verification;
  - output types.
- **`internal/modules/flows`, `internal/modules/triggers`, `internal/cli`** (`TestEgressDescription`) pass. `internal/server -run 'Plugin|Flow|Trigger|Procedure|Alert|Contract|Marketplace'` passes except `TestEventTriggers` at its PostgreSQL step: the local cluster runs `wal_level=replica`, so no replication slot can be made. That step is unchanged by this branch.
- **Browser** (`web/tests/plugins-api4.mjs`, Microsoft Edge): against the real server, it covers:
  - charts with whole-number ticks;
  - a client's detail with only that client's invoices, and its PDF downloaded with `%PDF` bytes;
  - a ticket reply refreshing the detail;
  - polled events raising alerts;
  - a webhook secret, shown once (with step-up when the sign-in is not recent);
  - a signed webhook starting a Flow of two plugin steps through a Plugin event trigger, with a wrong signature refused and a repeat deduplicated;
  - the Flow editor's plugin step;
  - the review of events and Flow steps.
- **By hand:** chart rendering and dates across time zones, the Events tab, the Billing shelf and the "Lands in" preview of a chart.
- **Timing:** a handler call takes about 0.25 s with or without the extracted-bundle cache. Process start-up dominates, so a warm pool is the only further gain (not built).

Not covered here: a real WHMCS or other service's webhooks behind a reverse proxy, the Linux Core image, and pinned certificates on real appliances (PLUGIN-LIVE).

## Plugin core access and agent relays — 2026-10-14

Branch `claude/plugin-core-access`.

- **Go:** gofmt; the OpenAPI document and clients regenerated. `internal/pluginkit`, `internal/modules/plugins`, `internal/modules/api`, `internal/modules/auth` and `internal/agent` pass, against PostgreSQL and Deno 2.9.
- **`internal/pluginkit`** (`TestAPI2`): API 2 manifests with permissions, agent fields and `via` egress; route resolution, including a direct route when the agent field is empty; and refusals: duplicate or malformed operation names, `via` naming a non-agent or unknown field, agent fields outside the connection, and API 2 features in an API 1 manifest.
- **`internal/modules/plugins`** (`TestCoreAccess`, `TestPathMatches`):
  - reserved (plugin management) and unknown operations are flagged in the review and refused at install;
  - an agent field accepts only an agent-managed server;
  - a call's token allows its declared operations and the relay only, and stops working once revoked; a plugin that acts in WeManageIt does not run without an administrator;
  - end to end in Deno: `ctx.wmi.listEnvironments` reaches a stand-in Core through `VerifyToken` as the administrator; `fetch` to the relayed host goes through the relay to the agent with its method, header and body; undeclared operations are absent; no token remains after the call.
- **`internal/agent`** (`TestOutboundAgentEngineAndIdentityPersistence`, through a real Core module and enrolled agent): a relay is refused until the agent has `-plugin-relay`, then returns the status, headers and body from a local service, does not follow redirects, and refuses non-HTTP addresses.
- **Browser** (`plugins.mjs`): the fixture plugin is now API 2. The review lists its operation and "Acts as you", and its connection test shows a count it read from WeManageIt through `ctx.wmi`.

Not covered here: a relay through a real Linux agent on another host, and a handler calling a write operation on the Linux Core image. These are tracked by PLUGIN-LIVE.

## Plugins and the Marketplace — 2026-10-13

Branch `claude/marketplace-plugin-architecture-d33a15`.

- **Go:** `go vet` and gofmt; the OpenAPI document and clients regenerated. `internal/pluginkit`, `internal/modules/plugins`, `internal/modules/api` and `internal/cli` pass.
- **`internal/pluginkit`:** manifest validation (every rule has a failing case), deterministic packing, refusal of unsafe bundles (path traversal, absolute paths, missing manifest), egress resolution, and signing and verification of catalogs (changed index, wrong key, malformed key).
- **`internal/modules/plugins`**, against PostgreSQL and Deno 2.9:
  - `TestCatalogInstall`: a catalog served over loopback HTTP; a wrong key is refused; an unreviewed digest is refused; a tampered bundle installs nothing; the connection is encrypted at rest, secrets are never returned, a stale revision is refused, an update keeps the connection, and uninstalling and the audit trail work.
  - `TestUploadInstall`: staging and installing a bundle.
  - `TestSandbox`: a handler reaches its declared host; an undeclared host, environment variables and a file outside the plugin are refused; console output does not corrupt results.
  - `TestOfficialCatalog`: the official catalog without this build's key or a token explains itself; a wrong token is refused; the token is never returned and never sent to another host; offers, installs with the token, cannot be removed, and reserves its IDs.
- **wemanageit-plugins** (moved out of this repository): Deno tests of every Mailcow and Cloudflare handler against stubbed APIs, and that every manifest's handlers exist; `wmi plugin check`, `pack` and `index` on both plugins. That signed catalog, served behind a deploy token as Core's official catalog, installed Mailcow, passed its connection test and listed mailboxes from the mailcow stand-in.
- **Browser** (`plugins.mjs`, against the real server and Deno, with an official catalog the test signs and serves behind a deploy token and a fixture plugin): the official catalog needing and then using a token, search and empty states; a reviewed install that adds an Integrations page; setup with a failing then a passing test; tabs with links, search, conditional row actions and confirmations; a read form; audited changes; uninstall; and the phone layout with no horizontal overflow. Writing it found that a failed connection test left the setup panel, which is fixed.
- `workspaces.mjs` still waits for a "Backups" heading that the Graphite evolution renamed; that predates this work.

Not covered here: a real mailcow or Cloudflare account, and a catalog over public HTTPS. These are tracked by PLUGIN-LIVE.

## Graphite evolution — 2026-10-12

Branch `feature/graphite-evolution`, merge request !70. Covers stages A–F of [the Graphite evolution design](design/graphite-evolution/IMPLEMENTATION.md).

- **Go:** `go vet` and gofmt; OpenAPI document and clients regenerated. The packages these stages touched pass: `internal/modules/auth`, `api`, `actions`, `delivery`, `backuppolicies`, `pbs`, `agent`, `cli`. Targeted `internal/server` runs with `-timeout 60m` pass for backups, PBS, vulnerabilities, attention, stack source, Kubernetes, recovery, replication, Actions, delivery, promotions, workers, approvals, flows, routes, the spec and authentication.
  - `TestAccountsRepositoriesAndExecution` (git) and `TestStagesParallelAndSequential` (procedures) failed once while running in parallel with the full suite, with C: nearly full. Both pass when rerun alone.
- **New and extended tests:**
  - Identity: `TestDecide` and `TestRoleMappingsOverOIDC`. They cover exact matching, explicit administrator grants, ownership, last-administrator protection, simulation, reconciliation, manual roles, access explanations, and session listing and revocation against a signed OIDC stand-in.
  - Actions: `TestActionAuthoring` covers the fixed language on save and draft, and the language matrix.
  - Promotions: `TestMockedStepsGate`.
  - Backups and PBS: `TestBackupRetentionHolds`, `TestBackupReplication`, `TestCopyEnv`, `TestProxmoxBackupServer`, plus recovery points and attention in `TestBackupRecoveryEvidence` and `TestResourceOrganization`.
  - Vulnerabilities: the image filter in `TestVulnerabilities`.
- **Browser suites passing** (with Deno where needed): action-authoring, actions, action-dependencies, action-runtimes, automation-workspaces, approvals, workflows, delivery, flows, backup-policies, operations, moves, pangolin and connections.
  - Several suites still waited for headings and navigation that earlier redesigns had changed. They were corrected, and `delivery.mjs` no longer races the initial workspace load.
  - `smoke.mjs` predates the workspace-area switcher and the account menu. It now passes through authentication, sessions and Identity & access. It still stops later, at environment setup, on older selectors unrelated to this work.
- **Visual evidence:** `web/tests/graphite.mjs` captured 64 shots in one final run. The same fixture produced the before set at the start of the branch.
  - Viewports and settings: 1440, 1920, 1024, 390 and 320 CSS pixels; dark, light and high contrast; Compact spacing; the largest reading size (28 px).
  - No shot has horizontal page overflow or page errors.
  - Browser-mocked data is listed per shot in `report.json`: backup pages without an agent-managed server, promotions without a second workspace, and a role-mapping simulation without a real OIDC sign-in.
- **Accessibility checks** in the suites and captures: named regions and tabs with arrow-key movement, status shown as icon plus text, a 3:1 boundary on controls, focus restored after dialogs, and logs that pause while being read.
  - Not covered: a full screen-reader pass and Windows high-contrast mode. These remain with RO-LIVE.
- **Design finish review:** an independent review against the direction contract found 8 material issues, all fixed and re-captured:
  - the overview read "nothing open" while an engine was unreachable;
  - backups claimed success with no policies, and showed an overdue run as plain "2 hours ago";
  - the server page lacked recovery and vulnerability links;
  - the estate table hid its state column on phones and showed raw engine errors;
  - the Action editor was cramped and used Monaco's stock theme;
  - some views had more than one primary button;
  - status chips were inconsistent;
  - Identity tables and navigation broke the shared patterns.
  DESIGN.md was then rewritten from the shipped code. After the fixes, action-authoring, actions, action-runtimes, delivery, backup-policies and operations pass again. resources.mjs still fails at the earlier area-navigation step, which predates this work.

Not covered here: a real Proxmox Backup Server (PBS-LIVE), real identity providers reporting groups (IAM-LIVE), and Pangolin role mapping, which is proposed and not built.

## TLS and environment restrictions — 2026-10-12

Verified locally on Windows with Go 1.26.9, PostgreSQL in disposable schemas, Node.js and headless Microsoft Edge.

- `internal/modules/certificates`: generated certificates from a persistent local authority served over a real TLS listener and trusted by a client holding only the authority; restart keeps the certificate; keys stored only sealed; uploads refused when expired, mismatched, out of order, weak (RSA 1024) or not PEM; stale versions refused; uploaded and wildcard certificates served to new connections without a restart; hostname warnings; renewal near expiry; certificate files reloaded on change, a broken file keeping the last good certificate; role checks and the authority download.
- `internal/server` `TestHTTPSListeners`: the loopback-only listener, HTTP-to-HTTPS redirects (301/308, IPv6, ports) and HSTS.
- `internal/modules/environments`: container create bodies and Compose files (overrides, short and long volume syntax, interpolation including defaults and `$$`) against each restriction.
- `internal/server` `TestEnvironmentRestrictions`: administrator-only changes, 403s for each restricted container setting, an allowed named volume, an unrestricted second environment, refused exec and terminals, a Compose deployment failing before Compose runs, and lifting restrictions.
- The complete `internal/server` suite passed (795 s) with these changes.
- A built Core with `TLS=on` served HTTPS with a certificate issued by its local authority, answered health checks on the loopback listener and redirected plain HTTP. The Settings panel and the restrictions dialog were captured at 1440 px and 390 px without horizontal overflow; one batch of fixes (checkbox sizing, link colour, issuer name) was confirmed in a second capture.

Not covered here (`TLS-LIVE`): browsers and phones trusting the authority, public-CA certificates, certbot renewals, and restrictions on real Docker engines and agents.

## Builders — 2026-10-12

- `internal/modules/builders`: server pools spreading simultaneous runs, waiting for and reusing a freed slot, freeing slots of ended executions, cancelled waits, slots per server and agent-only pools; EC2 against a fake endpoint that checks SigV4 signatures: Spot refused then on-demand, launch parameters and the first-boot script, the instance limit, teardown (terminate, forget, revoke), a boot timeout that still terminates, the reaper, the dry-run check and secrets kept out of listings.
- `internal/server` `TestImageBuilds`: two builds at once on a pool of two engines ran on different engines and pushed; validation of Builder builds; Builders in Resources; deletion refused while in use.
- `internal/server` `TestCheckouts`: a checkout on a Builder through a real enrolled agent (fresh clone, command, directory removed), validation of pools without agents, and a GitLab push webhook running the saved command at the pushed commit.
- The Builders page, Builder form and build form with a Builder were captured at 1440 px and 390 px without horizontal overflow; disabled source options were restyled after the review.
- The Image builds page was not rendered on main (its route was lost in a merge); it is restored.

Not covered here (`BUILDER-LIVE`): real EC2 launches and Spot interruptions, first boot on real AMIs, and real build servers under load.

## Docker and Podman — 2026-10-12

- `internal/server` `TestContainerOperations` (fixture engine over mutual TLS): kill with and without signals, invalid signals and roles; statistics for one container (CPU, memory without cache, network, cgroup v2 block I/O, processes) and all running containers with a failing sample reported; duplicating with the full configuration (memory limit, user, environment, labels, restart policy, volumes) without Compose labels or host ports, with kept ports, and refused by environment restrictions; an engine answering as Podman 5.2 (health, predefined `podman` network), an old Podman refused, Podman and rootless sockets accepted and other socket paths refused; Git repositories with repository files refused on a remote engine and saved for a local one.
- `internal/modules/stacks` `TestRepositoryFiles`: Compose runs in the project directory with the Compose file's directory as working directory, files rewritten in place (same inode), files deleted upstream removed, container files kept, and refusals (no projects directory, missing or escaping file, remote engine, restrictions read with the project's `.env`).
- `internal/agent` `TestComposeTreeThroughAgent`: a real agent refuses without `-projects`, then syncs the commit into its projects directory; invalid project names and file paths are refused. Agent checkouts pass after moving their extraction into `internal/treesync`.
- `internal/imagebuild` `TestLegacyBuild`: builds without BuildKit for Podman, pushing afterwards, and refusing secrets.
- `internal/modules/aci` `TestContainerInstances`: fake Azure sign-in and Resource Manager (see [AZURE-CONTAINERS.md](AZURE-CONTAINERS.md#verification)).
- Screens (server and container statistics, duplicate and kill dialogs, Azure containers, a Podman environment card) were captured at 1440 px and 390 px against a scratch Core with engine and Azure answers mocked in the browser, since no engine or subscription exists here; one batch of fixes (totals before rates, a full-width interface table, toolbar wrapping, the Podman header) was confirmed in a second capture.

Not covered here: `PODMAN-LIVE`, `ACI-LIVE` and `PROJECTS-LIVE`.

## Identity and access management — 2026-10-12

Branch `claude/identity-access-management-c92f85`, merge request !74. Covers WMI-1145–1168 in [Authentication](AUTHENTICATION.md) and Pangolin identity and role alignment (now part of the Pangolin plugin; see [Pangolin](PANGOLIN.md)).

- **Go:** `go vet` and gofmt; OpenAPI document and clients regenerated. `internal/modules/auth`, `api`, `alerts` and `pangolin` pass against PostgreSQL. The full `internal/server` suite, with `WMI_TEST_RESTIC` set so backup and Pangolin tests run instead of skipping, passed except `TestBackupReplication`: its backup succeeded but the job hit its execution timeout while the browser suite ran alongside. It passes alone. Earlier full runs (parts 1 and 3) passed; `TestWebsites` once timed out publishing under load and passes alone.
- **New tests** (all against PostgreSQL and a signed OIDC stand-in that issues whatever claims a test registers):
  - Providers: `TestProviderPolicyAndProvisioning` (order, icons, default, domain routing and conflicts, tenants, JIT and invitation-only provisioning, local and provider-bound invitations, contractor expiry and its maintenance, SSO enforcement against passwords and other linked providers, lockout protection, emergency exemption), `TestProviderTestingAndRotation` (connection checks, test sign-ins while disabled with redacted claims and no account or session, health and warnings, staged secrets that must pass a test, promotion and rollback), `TestProviderMigration` (explicit subjects, conflicts, all-or-nothing apply, role transfer and rollback).
  - Mappings: `TestEvaluatePrecedenceAndConditions` (deny over allow, ceilings, pending rules, nested claim paths, type mismatches, incomplete and overflowing group claims, rule validation) and `TestScopedMappingsOverOIDC` (workspace grants, untouched manual memberships, incomplete evidence, deny and no-access sign-in refusal, two-administrator approval, simulation with real recorded claims and drafts, history and restore, the access inspector, stale-entitlement expiry).
  - Lifecycle: `TestAccountStatesOwnersAndReports`, `TestAccessReviews`, `TestBulkOffboarding` (impact preview, all-or-nothing, ownership transfer found through owner columns, job cancellation, terminals, deliberate reactivation) and `TestIdentityOffboardingAndTombstones`.
  - Assurance: `TestStepUpProofs` (operation and session binding, single use, rotation), `TestAssurancePolicyAndSessions` (held sessions, step-up with a code, lifetimes and idle sign-out, token rotation with its one-minute grace, admin session revocation, suspicious sign-in alerts, policy history), `TestElevationAndEmergencyAccess`, `TestBackchannelLogoutAndProviderAssurance` (trusted and stale provider MFA claims; logout tokens without the event, with a nonce, stale, or replayed), `TestPasswordlessPolicy`.
  - WMI-1168 boundaries: `TestMultiProviderCollisionsAndLinking`, `TestPrivilegeEscalationBoundaries`, `TestAssuranceBypassAttempts` (keys minted by weak sessions, keys made before a policy, expired and foreign proofs), `TestEmergencyRecoveryDuringProviderOutage`.
  - Pangolin: `TestPangolinRoleAlignment` and `TestPangolinRoleAlignmentBoundaries` run against the stand-in, whose pinned contract gained the org-user and role-membership routes from the published Integration API (their responses are untyped there, so both role shapes are parsed). They cover verified-provider and approved correspondence, collisions, the three binding modes and their conflicts, reviewed plans that refuse to apply after a change, revocation with timing, organization membership removal that keeps the global account, single-role editions, renamed and deleted roles, organization isolation, and partial runs with three attempts.
- **Found while testing:** a session below its role's factor requirement could still create API keys through self-service and use them to bypass the policy. Keys now record the creating session's assurance and are refused for roles that need more. Rotating a session token signed out a browser's parallel requests; the replaced token is now honoured for one minute. `newBackupFixture` silently skips (including every Pangolin server test) without `WMI_TEST_RESTIC`; these runs set it.
- **Browser:** `smoke.mjs` in headless Edge passes setup, authentication, registration and approval, sessions and Identity & access (the new user list, a role change through the step-up dialog, sign-out everywhere), then stops at environment setup on area-navigation selectors, as recorded for Graphite evolution. The new pages were also checked by hand at 1440 and 375 pixels in the in-app browser: no horizontal overflow; a stale session changing a role got the step-up dialog, confirmed with the password and retried the request. One round of fixes followed (checkbox sizing, double-indented notes, the rule form grid, the default provider first).
- **Not covered:** real identity providers, directories, hardware passkeys (the passwordless ceremony is covered up to the server's options and refusals; registration and assertion with a real authenticator remain), Pangolin releases other than the stand-in, SCIM (WMI-0936), and Pangolin session revocation, which the Integration API does not offer. These remain under IAM-LIVE.

## Proxmox Backup Server as a plugin, and the backup workspace — 2026-10-17

Branch `claude/pbs-to-plugin-f432e0`, with the plugin on wemanageit-plugins branch `pbs-plugin`. Run natively on Windows and in WSL (Ubuntu 20.04) with Go 1.26.9, PostgreSQL 18.6 (portable build on a random port), Deno 2.9.7, restic 0.18.1, Node.js 24 and headless Edge. Docker was not used.

- **Plugin repository:** the `check` job on a clean LF export passes: `deno fmt --check`, `deno lint`, `deno check`, 72 tests (18 new in `tests/pbs_test.ts` against a PBS stand-in) and `catalog.ts check` for every plugin. The publish job's `build` and `channel` steps put `wemanageit.pbs-1.0.0` in `v2` and leave it out of `stable`.
- **Hand-over:** `TestLegacyPBS` passes with its fixture and, with `WMI_TEST_PBS_PLUGIN`, with the real plugin: Core's pluginkit accepts the full manifest and its install step recreates the saved server under its old ID with its secret and fingerprint, once.
- **Go:** `go vet ./...` and gofmt are clean; OpenAPI and clients regenerated. `internal/modules/plugins`, `api`, `auth`, `cli`, `pluginkit` and `TestBackupRecoveryEvidence` (run history) pass. Without a C compiler in WSL the tests ran without `-race`. Failing here and identically on unmodified `main` (the environment, not this change): git 2.25 lacks `init -b` and the HTTPS fetches the git tests use (`internal/modules/git`, `TestGitOpsAutomation`, `TestImageBuilds`, `TestCheckouts`, `TestWebsites`), and restic's read-only pack files cannot be damaged without root (`TestBackupRestoreTest`, `TestBackupRestoreTests`, `TestBackupRepositoryVerifyModes`).
- **Other jobs:** web-build (`test:openapi`, build), typescript-client, vscode-extension, python-client (Python 3.8), terraform-provider, cli-build, release-tool and agent-build pass.
- **Browser:** `backup-policies.mjs` passes in headless Edge, including the verdict, run history, repository capacity and the hand-over notice. The workspace was checked against a seeded Core at 1440, 390 and 320 px in dark and light, plus loading, empty and error states: no horizontal page overflow.
- **Not run here:** `images`, `sast` and `secret_detection` (Docker), `rust-client` (no Rust toolchain or linker), `ansible-collection` (no pip), and `operations.mjs` past its webhook notification step. A real Proxmox Backup Server is PBS-LIVE.

## Status: uptime monitoring engine and workspace — 2026-10-18

Branch `claude/status-engine` (phase a of [the design](design/status-monitoring.md)). Run in WSL (Ubuntu 20.04) with Go 1.26.9, PostgreSQL 18.6 on a random port with its own data directory, Deno 2.9.7, and Node.js 24 on Windows. Docker was not used.

- **Go:** gofmt and `go vet` are clean for the changed packages, including `GOOS=windows` and `GOOS=darwin` builds of `internal/probe`. `internal/probe` (every checker against in-process fakes; GameDig in real Deno), `internal/modules/uptime`, `internal/modules/api` (contract, OpenAPI and clients regenerated), `internal/modules/auth`, `internal/modules/swarm` and `TestUptime`, `TestWebViews` and `TestPermissions` in `internal/server` pass. Without a C compiler in WSL the tests ran without `-race`. `TestPingLoopback` is skipped where unprivileged ICMP sockets are not allowed.
- **Full `internal/server` run:** the first attempt in WSL was cut short when the machine's system drive filled. The whole package then passed natively on Windows (Go 1.26.9, PostgreSQL 18.6 from G:, `go test ./internal/server/ -count=1 -p 1`, 494 s, no failures).
- **Review:** a read-only review of `internal/probe` found ten defects, all fixed with tests: a local Chromium exposed DevTools on a loopback port (now a pipe), unbounded GameDig processes, an MQTT client leaked on a late CONNACK, profile directories left behind, the GameDig bundle cached past its deletion, Core's environment passed to Deno, unbounded reads from Redis, SMTP and SIP servers, unauthenticated SNMPv3 replies accepted, an Oracle password missed by redaction, and browser teardown running past the deadline.
- **Web:** `tsc -b`, Prettier and the production build pass. The Status overview, Monitors (groups, tags, beat bars), a monitor page (metric strip, beat bar, response chart), the editor (type picker, container picker, sections) and the Maintenance and Status settings pages were checked against a seeded Core (`TLS=off`) in the desktop app's browser at 800 px, dark theme; that check found and fixed an empty beat bar on the monitor page, repeated axis labels and redundant type labels. No Playwright browser is installed here, so there is no scripted browser test for Status yet.
- **Not run here:** `images`, `sast` and `secret_detection` (Docker); the other CI jobs (clients, CLI, agent builds) were not affected beyond the regenerated clients. Real targets of every type, ICMP from the image, a real Chromium and a load run with thousands of monitors are UPTIME-LIVE.

## Status: notifications — 2026-10-18

Branch `claude/status-notifications` (phase b), on top of phase a. Run natively on Windows (no WSL, no Docker) with Go 1.26.9 and PostgreSQL 18.6 from G:, Node.js 24 and the desktop app's browser.

- **Go:** gofmt and `go vet` are clean. `internal/modules/alerts` (37 native kinds, the template webhook and 60 presets against local servers standing in for each provider: method, path, authentication, body, dedup keys closing incidents, provider errors in 200 responses, secrets kept out of errors, and the registry's own checks), `internal/modules/uptime` (expiry warning days, RDAP against a stand-in registry), `internal/modules/api` (OpenAPI and clients regenerated) and, in `internal/server`, `TestUptimeNotifications` (routing to chosen Alerters, rules otherwise, defaults, apply-to-all, metrics, kinds), `TestUptime`, `TestAlertingAPI` and `TestNotificationExamples` pass.
- **Web:** `tsc -b`, Prettier and the build pass. The monitor editor's Notifications section and the Alerter form with a registered kind (PagerDuty) were checked against a local Core (`TLS=off`); that check added the uptime alert types to the Alerter's type list.
- **Not verified:** deliveries to the real services (NOTIFY-LIVE). Several presets' docs links could not be fetched from here (AlertNow, VK), and Jira Service Management's default endpoint and the SMS Gateway preset's API are as Uptime Kuma uses them, unconfirmed with live accounts. Web Push is not built (WMI-1260).

## Status: public status pages — 2026-10-18

Branch `claude/status-pages` (phase c), on top of phase b. Run natively on Windows with Go 1.26.9 and PostgreSQL 18.6 from G:, Node.js 24 and the desktop app's browser.

- **Go:** gofmt and `go vet` are clean. `internal/modules/uptime` (renderer: escaping, Markdown safety, verdicts, beat and day shapes; badges; feeds; Kuma JSON; the CSS sanitizer's cases), `FuzzSanitizeCSS` for two minutes (about 1.5 million inputs: the output can never close `<style>`, open a comment, import or load an unlisted URL, and parses as one style element), `internal/modules/api`, `internal/modules/auth` and, in `internal/server`, `TestStatusPages` (API to public page, every security header and style hash, unpublished pages, files, feeds, JSON, badges including not-shown monitors, no cookies, private routes refusing anonymous requests), `TestUptime` and `TestPermissions` pass.
- **Web:** `tsc -b`, Prettier and the build pass. A seeded page (two groups, a down monitor, an open incident) was checked at `/status/<slug>` and in the page editor and Incidents screens against a local Core (`TLS=off`); the renderer was checked at 320 px and in both themes.
- **Not verified:** analytics snippets against the real providers; feeds in real readers; badges in a real README. The admin incident list shows update text unrendered.

## Status: custom domains and certificates — 2026-10-18

Branch `claude/status-domains` (phase d), on top of phase c. Run natively on Windows with Go 1.26.9 and PostgreSQL 18.6 from G:.

- **Go:** gofmt and `go vet ./...` are clean. Tests that pass:
  - `internal/modules/certificates`: `TestNames` covers local-authority certificates for registered names past the on-demand rules, the ACME host policy for registered and removed names, proxy names, and `TLS=off`.
  - `internal/modules/uptime`: hostname and IDNA checks, Cloudflare ranges, advice, DNS against a stand-in server, the routing proof including a redirect to self-signed HTTPS, and host routing.
  - `api` and `alerts`.
  - In `internal/server`: `TestStatusDomains` (API, routing proof, certificate registration, the page on its host, private routes refused there, removal), `TestPlainHTTPStatusProof`, `TestPlainHTTPOnTLSPort`, `TestHTTPSListeners`, `TestHTTPRoutes`, `TestStatusPages`, `TestUptime`, `TestPermissions` and `TestAlertingAPI`.
- **Live DNS:** Check DNS against the real `status.wehostit.org` reported its Cloudflare-proxied answers from all three resolvers and a failed routing proof (the name does not route to the test Core), with advice.
- **Web:** `tsc -b` and the build pass. The Domains section was checked in the page editor; that check fixed an overflowing panel and record targets.
- **Not verified:** a real Let's Encrypt certificate for a status name, through Cloudflare and Traefik on the four example domains (UPTIME-LIVE).

## Status: design editor and templates — 2026-10-18

Branch `claude/status-editor` (phase e), on top of phase d. Run natively on Windows with Go 1.26.9 and PostgreSQL 18.6 from G:, Node.js 24 and the desktop app's browser.

- **Go:** gofmt and `go vet` are clean. Tests that pass:
  - `internal/modules/uptime`: `TestSanitizeTemplate` and `TestSanitizeTemplateFindings` (allowlist, URLs, SVG, findings by line), `TestSlots`, `TestSlotFindings`, `TestTemplateCannotScript`, `TestStarters` (every starter renders clean), `TestDesignReference` and `TestDrawChart`.
  - `FuzzSanitizeTemplate` for two minutes (about 890,000 inputs): the output never holds script, event handlers, unlisted URLs or elements outside the allowlist, and is stable when cleaned again.
  - `api`, `auth`, `certificates` and `alerts`.
  - In `internal/server`: `TestStatusDesign` (permissions, drafts, previews that save nothing, files inlined and the page's CSP in the preview, the theme, publishing to the public page, stale-draft conflicts, versions and restore, the preview rate limit), with `TestStatusPages`, `TestStatusDomains`, `TestUptime`, `TestPermissions` and `TestPlainHTTPStatusProof`.
- **Web:** `tsc -b` and the build pass. Against a local Core (`TLS=off`) with a seeded page: Start from (Classic), autosave across a reload, a hostile line (`<script>`, `onclick`, an external image) reported by line and absent from the frame, the frame's empty sandbox and `<meta>` policy, Dark theme and phone width, Publish, History and the Reference. The public page then had the template, the dark theme, no script, and the preview's style hashes.
- **Fixed by that check:** the editor and Core disagreed on what a design's theme is (a colour theme against a starter's ID), so every preview failed. A design's theme is now the page's colour theme, which publishing sets.


## Status: Docker socket proxy — 2026-10-19

Branch `claude/status-socket-proxy` (phase f), on the Status engine. Run natively on Windows with Go 1.26.9 and PostgreSQL 18.6 from G:, Node.js 24 and the desktop app's browser.

- **Go:** gofmt and `go vet ./...` are clean. Tests that pass:
  - `internal/modules/uptime`: `TestDockerAllowlist` (allowed paths with and without `/v1.xx` arrive at a recording server; 25 refused requests, including other methods, paths, encoded slashes, `..`, query strings, bodies and another host, never reach it), `TestDockerNoRedirects`, `TestDockerInspect`, `TestDockerHostTest` (a proxy that refuses with 403, one that passes the POST and answers 404, one that passes every read, and one that is down), `TestDockerURL` and `TestPrivateHost`; the rest of the package.
  - `api` (OpenAPI and clients regenerated), `auth` and `encryption`.
  - In `internal/server`: `TestStatusDockerHosts` (administrators only; validation; write-only certificate, key and CA, kept on save and cleared on request; Test connection over TLS with a client certificate and against a proxy passing writes; the picker's container list; container monitors up and down through the fake with only allowlisted requests sent; delete refused while monitors use the host; the plain row on Settings → Encryption; the audit trail without certificates). The whole `internal/server` package passes.
- **Web:** Prettier, `tsc -b` and the build pass. Checked in the browser against a local Core (`TLS=off`) and two fake proxies (one read-only, one passing writes): the Docker sockets list with stored results and step details, Add host with the snippets, the TLS fields and Save and test, the container picker listing a socket host's containers, a monitor created from it going up, Add environment's socket-proxy entry opening Docker sockets, and the Encryption report's row. The phone width scrolls the table, as the other Status tables do. That check fixed the row's action layout and an empty server group in the picker.
- **Not run here:** `internal/modules/{agents,git,jobs,procedures,stacks}` and `internal/probe` have failures on this Windows machine (timing, `connectex` wording and process cancellation) in tests this phase does not touch.
- **Not verified:** a real `tecnativa/docker-socket-proxy` or `linuxserver/socket-proxy`, real Traefik or stunnel with client certificates, and Docker API versions other than the fakes' (UPTIME-LIVE). No Playwright test was added for the screen.
## Status: agent-verified checks — 2026-10-19

Branch `claude/status-vantage` (phase g). Run natively on Windows with Go 1.26.9 and PostgreSQL 18.6 from G:, Node.js 24 and the desktop app's browser.

- **Go:** gofmt and `go vet ./...` are clean. Tests that pass:
  - `internal/agent`: `TestUptimePlanSealedAndPersisted` (sealed file, mode 0600 off Windows, reload after restart, refusing another agent's plan, a wrong digest and an older version, sealing again after a key change), `TestUptimeSchedule` (intervals, spread, skipped turns while running, schedules kept across plans, a real probe), `TestUptimeRingAndLateUpload` (2,500 buffered results uploaded late in chunks of 1,000 after the fresh ones, heartbeats, the ring's bounds), `TestWatcherStagger` (3 minutes, the 2-minute stagger, the other watchers' address, 6-hour resend, one recovery message, all with a fake clock); and the package's existing tests.
  - `internal/modules/uptime`: `TestConsensus` (every row of the design's table for each quorum, and agents-only monitors), `TestEffectiveVantage` (defaults, chosen agents, tags, spreading, types only Core or only agents run, validation), `TestDegradedMode` (canaries, the 30 % / 5 rule within a minute, two clean minutes, with a fake clock).
  - `agents`, `alerts` and `api` (catalog contract).
  - In `internal/server`: `TestStatusVantage` with a real agent started with `-uptime` against Core over TLS: registration, plan delivery, results, an on-demand probe when Core's path fails (up, with an `uptime_path` warning), a down verified by both points, an agents-only monitor, late results, watchers, defaults, canaries and the install option. Also `TestUptime`, `TestUptimeNotifications`, `TestStatusPages`, `TestStatusDomains`, `TestStatusDesign` and `TestCheckouts`.
- **Web:** `tsc -b`, Prettier and the build pass. Against a local Core (`TLS=off`) with two agents seeded in the database: the Vantage points page (agents fresh and stale, canaries, defaults, the watchers editor saving a watcher with an ntfy Alerter), the monitor editor's Vantage points section (saving chosen servers) and the monitor page's Checks tab. That check fixed a stray separator in the agent list and spacing in the editor.
- **Not verified:** `internal/probe` has Windows-only failures unrelated to this phase (connection-refused wording, a Tailscale timeout and GameDig's timeout text). Left to CI on Linux: the gateway canary (`/proc/net/route` and ICMP ping), system service and PM2 checks on a real host, the plan file's mode. Not live: a real Core outage watched by two agents with real deliveries (UPTIME-LIVE).
## Status: Uptime Kuma import and export — 2026-10-19

Branch `claude/status-kuma-import` (phase h, WMI-1259). Run natively on Windows with Go 1.26.9 and PostgreSQL 18.6 from G:, Node.js 24 and the desktop app's browser. The migration is `schemaImport`; it runs as version 6 here because phases f and g are not in this branch.

- **Go:** gofmt and `go vet ./...` are clean. Tests that pass:
  - `internal/kuma`: the 1.x backup fixture (27 monitors, 20 notifications, a proxy), key reading across camelCase and snake_case, and the Socket.IO client against the in-process Kuma (`kumafake`): handshake and pings, the lists, tags, maintenance links, status pages, 7 days of beats, a wrong password, a required and a wrong 2FA code, closed, wrong and silent addresses. MariaDB: missing settings, a closed port and a server that hangs up.
  - `internal/modules/uptime`: `TestKumaMonitors1x`, `TestKumaMonitors2x`, `TestJSONPathToJSONata`, `TestKumaProvidersMatchKinds` (every provider maps to a registered Alerter kind and field), `TestKumaNotifications` (including the export round trip) and `TestKumaWindowsAndPages`, with the module's other tests.
  - `api` (catalog, OpenAPI and clients regenerated), `auth` and `alerts`.
  - In `internal/server`: `TestStatusKumaImport` (admin only, the backup plan and statuses, Docker host and Apprise mapping, apply with a result per item, group, proxy, Alerters, tags and sealed secrets, a push with Kuma's token, a re-run that skips everything, an update, a live 2.x read with 2FA and history applied paused, beats and statistics, the page with groups and CSS, the pending domain, the incident, maintenance, and the export without and with secrets read back as a plan where everything exists), with `TestUptime`, `TestStatusPages`, `TestStatusDomains`, `TestStatusDesign`, `TestImportFromKomodo`, `TestHTTPRoutes` and `TestAlertingAPI`.
- **Web:** `tsc -b`, Prettier and the build pass. Against a local Core (`TLS=off`) and the fake Kuma 2.x: a wrong password (Kuma's refusal shown), a read with history, the plan with its Docker host, statuses, notes and attention reasons, applying paused with history (the execution lines), and the plan read again with every item already here. The Export dialog opened; the download itself was not clicked. That check fixed stretched source radios, the action selects' width and the Docker host note.
- **Not verified:** a real Uptime Kuma 1.x or 2.x (live, SQLite through the live connection, or MariaDB), real Kuma payloads beyond fixtures written from its known shapes (the Kuma source available here held only provider files), the MariaDB path against a real server, Kuma importing WeManageIt's export, and the screen at phone width (IMPORT-LIVE).

## Websites: Compose releases, previews, side by side and browser tests — 2026-10-21

Merge requests !146 (WMI-1190), !171 (WMI-1182), !176 (WMI-1181, WMI-1183) and the browser-test MR (WMI-1189), stacked on `websites/master` (!140). Run natively on Windows with Go 1.26.9, PostgreSQL 18.6 on G: and Node.js 24, using headless Edge and the desktop app's browser. Docker was not available.

- **Go:**
  - gofmt and `go vet` are clean; OpenAPI, clients and CLI operations are regenerated.
  - `TestWebsites` passes: Compose and standalone releases, the HTTP check and its rollbacks; previews, the preview host's isolation and the bridge (stand-ins for the registry, engine, agent build, container and relay).
  - Also passing: `internal/modules/websites` (`TestOverlay`, `TestPreviewLabelsAndPolicy`, `TestBridgeInjection`), `internal/agent` (`TestPreviewRequest`) and `internal/modules/api`.
  - `internal/modules/stacks`: `TestComposeProcessCancellation` failed once while the machine was loaded and passed 3 times alone; the only stacks change is a lookup query.
- **Web:**
  - `tsc -b`, Prettier and the build pass.
  - `websites.mjs` and `websites-preview.mjs` pass in headless Edge against the real server, with fresh databases.
  - The Preview page, Side by side and the Sites settings were checked by eye at 1440 and 375–390 px, with no horizontal page overflow. Fixes from that check: preview links in cyan, the Stop icon, the phone toolbar, the hidden-frame region count, and long preview addresses.
- **Not verified (WEBSITES-LIVE):**
  - a real Compose project redeployed on an engine;
  - a real agent building and running previews and joining `wmi-previews` from its container;
  - a wildcard preview domain and certificate in front of Core;
  - real sites' own Content-Security-Policies against the bridge.

## Web engineering: lazy pages, visibility-aware polling, request IDs, web checks in CI — 2026-12-01

Branch `claude/web-engineering`. Web only (Core's request IDs and `POST /api/client-errors` were built on another branch at the same time). Run natively on Windows with Node.js 24. No browser was used and no Core was running.

- **Bundle:** the main bundle went from 3,903 kB (1,104 kB gzip) to 244 kB (78 kB gzip), plus a 258 kB (82 kB gzip) shared chunk that loads with it; every other page loads on first use.
- **Web:** `scripts/themes.mjs --check`, `search-static`, `tsc -b`, Prettier (`src tests scripts vite.config.ts`), `test:unit` (59 files, including the new `lib/poll`, `lib/report` and request ID tests), `test:search`, `test:docs-bundle` and `npm run build` pass.
- **CI:** the new `web-checks` job runs Prettier, `test:unit`, `test:search` and `test:docs-bundle`; it has not run on GitLab yet. Five files that were not Prettier-formatted on `main` were formatted; `web/.prettierignore` leaves out `src/generated/` and `tests/fixtures/`.
- **Not verified:** any page in a browser (loading skeletons, New Version Available after a deploy, polling pausing in a hidden tab, the Request ID line and Copy), and reports reaching a Core with the endpoint.