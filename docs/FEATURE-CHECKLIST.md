# Feature checklist

Completed module checklists appear first. The remaining-features sections contain only unfinished implementation work; completed features are not repeated there. Existing WMI IDs are preserved, so gaps are intentional. Deployment verification remains tracked separately and is not implied by implementation completion. Product names identify the source requirements, not upstream protocol compatibility.

Implementation details and completed scope are documented in [README](../README.md), [Jobs & Executions](JOBS.md), [Container deployments](CONTAINERS.md), [Git integration](GIT.md), [Agent setup](AGENT-SETUP.md), [Authentication](AUTHENTICATION.md), [Procedures](PROCEDURES.md), [Host management](HOSTS.md), and [Monitoring](MONITORING.md). Git history retains the original comprehensive checklist.
Implementation details and completed scope are documented in [README](../README.md), [Jobs & Executions](JOBS.md), [Container deployments](CONTAINERS.md), [Git integration](GIT.md), [Agent setup](AGENT-SETUP.md), [Authentication](AUTHENTICATION.md), and [Procedures](PROCEDURES.md), [Actions](ACTIONS.md). Git history retains the original comprehensive checklist.

## Jobs & Executions — completed

Requested foundational module, implemented and verified on 2026-09-28. Evidence: [JOBS.md](JOBS.md), [VERIFICATION.md](VERIFICATION.md), PostgreSQL integration tests, CLI/HTTPS fixtures, and browser smoke tests. These checks cover the execution system; they do not claim live Docker deployment verification or completion of future workflow/agent/build modules.

- [x] JE-001 — Persist jobs and pending/running/succeeded/failed/cancelled states in PostgreSQL.
- [x] JE-002 — Run accepted work independently of the submitting browser request.
- [x] JE-003 — Queue Compose validate/deploy/start/stop/down and public image pulls through the execution system.
- [x] JE-004 — Save bounded encrypted progress output, timestamps, actor, and paginated execution history; show these in the UI.
- [x] JE-005 — Cancel pending jobs and request cancellation of running handlers, keeping resource locks until finalization.
- [x] JE-006 — Reject overlapping queued/running operations on the same execution resource with a database-enforced lock.
- [x] JE-007 — Resume pending work after restart; mark interrupted running work failed, retain saved progress, and never replay it automatically.
- [x] JE-008 — Enforce administrator access, recheck the submitting account before execution, and audit job transitions transactionally.
- [x] JE-009 — Configure concurrency, execution deadlines, and queue pause/resume in the UI.
- [x] JE-010 — Test database races/recovery, permissions, cancellation, handler integration, browser reload persistence, and backward compatibility with existing modules.

## Container Create, Edit & Redeploy — implementation complete

Implemented on 2026-09-29. Scoped checks use Go/Docker API fixtures, PostgreSQL integration tests and browser checks; live functionality will be verified during the user's deployment testing. See [CONTAINERS.md](CONTAINERS.md).

- [x] CD-001 — Queue container creation with optional public-image pull and startup through Jobs & Executions.
- [x] CD-002 — Configure restart policy, environment, TCP/UDP ports and host address, named/bind mounts, read-only storage, one existing network, labels and command arguments in the UI.
- [x] CD-003 — Load and review existing standalone configuration with revision checks and explicit replacement confirmation.
- [x] CD-004 — Preserve unedited advanced configuration and reuse existing anonymous/named volumes.
- [x] CD-005 — Stage replacement, retain the original as a stopped backup with restart disabled, and report container identities in progress output.
- [x] CD-006 — Attempt bounded recovery on handled failure/cancellation; surface manual recovery needs and preserve volumes.
- [x] CD-007 — Exclude overlapping container deployments and direct lifecycle actions on the same endpoint within the single-server architecture.
- [x] CD-008 — Enforce admin access, encrypted job snapshots, transactional job audits and stale-configuration rejection.
- [x] CD-009 — Cover configuration preservation, recovery, cancellation, conflicts, permissions, encryption, UI creation/editing and mobile layout with automated tests.

## Git integration and webhook-driven GitOps - implementation complete

Implemented on 2026-09-29. Scoped automated checks cover the module; live-provider and Docker deployment acceptance remains for the user's deployment testing. See [GIT.md](GIT.md).

- [x] GI-001 - Manage multiple repositories and named accounts across multiple HTTPS server addresses, with a selected account per repository.
- [x] GI-002 - Encrypt access tokens and custom CA material; retain/rotate/clear credentials without exposing them in listing/edit responses.
- [x] GI-003 - Scope credentials to the configured host/port/path, verify TLS and disallow URL credentials, insecure/file/SSH transport and redirects.
- [x] GI-004 - Configure a branch or full commit pin and run cancellable Git sync through Jobs & Executions.
- [x] GI-005 - Save the resolved commit and encrypted optional Compose-file snapshot; reject stale repository configurations.
- [x] GI-006 - Deploy a fetched single-file Compose snapshot to a selected environment/project using the shared Compose execution lock.
- [x] GI-007 - Authenticate GitHub, GitLab, Gitea/Forgejo push webhooks, filter branches, ignore pinned/deleted branches and rotate per-repository secrets.
- [x] GI-008 - Atomically deduplicate accepted deliveries with queue insertion; enforce administrator ownership and optional automatic deployment.
- [x] GI-009 - Provide account/repository management, snapshots, execution progress, webhook setup and responsive UI.
- [x] GI-010 - Test PostgreSQL/API behavior, actual authenticated HTTPS Git fetches, signatures, concurrency, cancellation, deployment handoff and browser workflows.

Reviewed against the current source on 2026-10-03: `internal/modules/git`, its server registration, and `web/src/modules/git/GitIntegration.tsx` implement the Git-backed Compose workflow below. Existing automated evidence is recorded in [VERIFICATION.md](VERIFICATION.md); tests could not be rerun during this review because `go` was unavailable on PATH.

- [x] GO-001 - Deploy a configured branch or pinned commit as a single-file Compose stack through Jobs & Executions.
- [x] GO-002 - Authenticate matching push webhooks and optionally synchronize/redeploy automatically, with delivery deduplication and shared Compose project locking.
- [x] GO-003 - Expose repository configuration, saved snapshots, manual sync/deploy and webhook controls in the UI.

This section covers webhook-driven GitOps. Declarative Resource Sync (WMI-0147–0157) is completed on `feature/gitops` and tracked in its own completed section below. Periodic polling (WMI-0366) and continuous reconciliation (WMI-0374) remain unfinished. Live-provider and Docker acceptance remains tracked by GI-LIVE.

## Multi-server management — implementation complete

Implemented on 2026-10-01. Scoped automated checks cover the outbound agent module; deployment acceptance remains for real Linux/Docker hosts. See [AGENT-SETUP.md](AGENT-SETUP.md).

- [x] MS-001 — Enrol multiple Linux hosts over outbound HTTPS without inbound host ports or a configured host-count limit.
- [x] MS-002 — Manage reusable onboarding keys with default tags, expiry, transactional use limits, one-time secret display and revocation.
- [x] MS-003 — Issue separate Ed25519 certificate identities, persist host keys, rotate leaf keys/certificates automatically and revoke server access.
- [x] MS-004 — Verify request signatures, expiry and persisted replay nonces inside verified HTTPS; encrypt the Core CA key at rest.
- [x] MS-005 — Display online/offline/revoked servers, timestamps, names and searchable/editable tags with server-enforced role checks.
- [x] MS-006 — Route existing Docker and Compose/Git deployment workflows through the selected agent with bounded streaming, concurrency and cancellation.
- [x] MS-007 — Provide Linux amd64/arm64 builds, a systemd service and installation/recovery documentation.
- [x] MS-008 — Test outbound TLS enrolment, identity persistence, concurrent key limits, renewal/revocation, routing, streaming failures, permissions and desktop/mobile browser workflows.

## Authentication and Authentication / SSO — implementation complete

Implemented on 2026-10-01 for both requested sections (WMI-0250–0260 and WMI-0555–0561). See [AUTHENTICATION.md](AUTHENTICATION.md) for configuration, supported protocols and deployment acceptance.

- [x] AU-001 — Local password authentication, registration policy and administrator approval/disablement.
- [x] AU-002 — GitHub OAuth, Google and generic/self-hosted OIDC with encrypted client credentials, PKCE, state and nonce validation.
- [x] AU-003 — Explicitly link multiple primary login methods to one account without automatic email matching.
- [x] AU-004 — TOTP and verified WebAuthn passkeys as second factors, with one-time recovery codes.
- [x] AU-005 — Expiring, revocable, hashed API keys with permissions capped by account and key roles.
- [x] AU-006 — Verified LDAPS authentication for LDAP/Active Directory, configurable immutable identities and explicit account linking.
- [x] AU-007 — Manual and scheduled directory synchronization, provisioning and disablement with approval and last-administrator safeguards.
- [x] AU-008 — Provider templates and centralized enterprise authentication without a licensing gate.
- [x] AU-009 — PostgreSQL/OIDC/LDAPS integration tests and desktop/mobile browser workflows, including virtual passkey ceremonies.

## Procedures / workflow automation — implementation complete

Implemented on 2026-10-03. See [PROCEDURES.md](PROCEDURES.md) for supported actions, stage semantics, signed webhooks, limits and deployment acceptance. PostgreSQL tests cover orchestration and failure/recovery paths; browser checks cover desktop/mobile workflows. Live Docker/Compose acceptance remains PR-LIVE.

- [x] WMI-0158 — Combine many Komodo actions into one workflow.
- [x] WMI-0159 — Compose deploy/lifecycle, Git sync/deploy and public-image pull workflows; build and backup actions depend on their separate unfinished modules.
- [x] WMI-0160 — Organize executions into stages.
- [x] WMI-0161 — Executions within a stage run in parallel.
- [x] WMI-0162 — Stages execute sequentially.
- [x] WMI-0163 — Wait for a stage to finish before moving to the next.
- [x] WMI-0164 — Batch execution against multiple resources.
- [x] WMI-0165 — Filter batch targets by environment tags (inherited by stacks and deployment-linked repositories).
- [x] WMI-0166 — Run from the UI.
- [x] WMI-0167 — Run through the API.
- [x] WMI-0168 — Trigger through webhooks.
- [x] WMI-0169 — Cancel a running Procedure between stages.

## Scheduled automation — implementation complete

Implemented on 2026-10-03. See [SCHEDULES.md](SCHEDULES.md) for cron/timezone behavior, missed-run and overlap policies, ownership and acceptance checks.

- [x] WMI-0170 — Run Procedures on persistent schedules.
- [x] WMI-0172 — Five-field cron recurrence, next-run previews, enable/disable, atomic submission and linked history.
- [x] WMI-0174 — Configurable IANA timezone with embedded timezone data and DST tests.

## Docker Compose stack management — implementation complete

Implemented on 2026-10-04. See [STACKS.md](STACKS.md) for supported CLI options, host-file requirements, shared-value bindings, service health semantics and acceptance checks. Host-file paths are read at execution time; Git-backed relative contexts and custom templates remain separate work.

- [x] WMI-0038 — Deploy Compose files already stored on the host.
- [x] WMI-0040 — Use more than one Compose file together with multiple `-f` files.
- [x] WMI-0042 — Define stack-level environment variables / `.env` contents.
- [x] WMI-0043 — Interpolate Komodo variables and secrets into Compose configuration.
- [x] WMI-0044 — Pass additional Compose CLI arguments.
- [x] WMI-0045 — Ignore selected services during stack health evaluation.
- [x] WMI-0046 — View individual services within stacks.
- [x] WMI-0047 — Deploy individual stack services.
- [x] WMI-0048 — Import/manage existing Compose projects by matching project name.
- [x] WMI-0351 — Upload Compose definitions.
- [x] WMI-0354 — Environment variables.
- [x] WMI-0355 — `.env` support.
- [x] WMI-0357 — Start/stop services.
- [x] WMI-0360 — View services/containers belonging to stacks.
- [x] WMI-0364 — Multiple Compose/manifest files for applicable workflows. [Portainer Docs](https://docs.portainer.io/user/edge/stacks/add?utm_source=chatgpt.com)

## Declarative infrastructure configuration / GitOps — implementation complete

Implemented on `feature/gitops` (commit `96b51c1`). The completed Resource Sync scope covers repositories, Compose stacks and single-container deployments, with reviewed plans and ordered apply. See [Resource Sync documentation](https://git.wehostit.org/wehostit_staff/WeManageIt/-/blob/feature/gitops/docs/GITOPS.md). Live deployment acceptance is tracked separately by RS-LIVE; automatic reconciliation and additional resource kinds remain outside this scope.

- [x] WMI-0147 — **Resource Sync** lets you define Komodo infrastructure in TOML.
- [x] WMI-0148 — Store the resource definitions in Git.
- [x] WMI-0149 — Compare Git definitions against current Komodo configuration.
- [x] WMI-0150 — Apply configuration changes.
- [x] WMI-0151 — Create/update resources from Git.
- [x] WMI-0152 — Deploy Stacks when configuration changes.
- [x] WMI-0153 — Deploy Deployments when configuration changes.
- [x] WMI-0154 — Define cross-server dependency/deployment ordering using `after`.
- [x] WMI-0155 — Sync repositories before dependent resources.
- [x] WMI-0156 — JSON schema is available for TOML editor autocomplete/documentation.
- [x] WMI-0157 — Essentially allows the Komodo configuration itself to be Infrastructure as Code.

## API — implementation complete

Implemented on 2026-10-04 for the management modules in this checkout. See [API integration](API-INTEGRATION.md) and the [OpenAPI 3.1 contract](openapi.json). The authenticated explorer, role-limited bearer keys, HTTP resource operations, WebSocket RPC and job subscriptions support external integrations. Source product names identify requirements; this is not Komodo/Portainer wire compatibility. Kubernetes proxying and official language SDKs remain separate work.

- [x] WMI-0261 — Full REST-style/RPC HTTP API.
- [x] WMI-0262 — WebSocket API.
- [x] WMI-0263 — Full OpenAPI 3.x specification.
- [x] WMI-0264 — Interactive API documentation.
- [x] WMI-0283 — OpenAPI spec usable for other language generators.
- [x] WMI-0655 — Portainer HTTP API.
- [x] WMI-0657 — Integrate Portainer into external systems.
- [x] WMI-0659 — Machine-oriented management integration capabilities.

## Git webhooks / continuous deployment — implementation complete

Implemented on 2026-10-04. See [Git webhooks](WEBHOOKS.md) for supported actions, provider setup, delivery semantics and scope. Builds remain dependency-blocked below; webhook-triggered Actions (WMI-0145) are not yet wired to the implemented Actions module; live acceptance is tracked by WH-LIVE.

- [x] WMI-0137 — Trigger Repo pull through isolated snapshot refresh (no persistent host checkout).
- [x] WMI-0138 — Trigger Repo clone through initial isolated snapshot fetch (no persistent host checkout).
- [x] WMI-0141 — Trigger Stack refresh while preserving saved settings; no deployment.
- [x] WMI-0142 — Trigger Resource Sync apply for the exact reviewed commit and approved plan digest.
- [x] WMI-0143 — Trigger Resource Sync plan refresh from the pushed commit.
- [x] WMI-0144 — Trigger Procedures with their normal immutable target snapshots.

## Host management — implementation complete

Implemented on 2026-10-04. See [HOSTS.md](HOSTS.md). Engine details are available for every connection type. Filesystem, PCI device and disk access is read-only and administrator-only. It requires an agent-managed server started with `-host-root` and a per-environment Core switch, which is off by default. Go tests use fake sysfs trees, a real signed agent round trip and PostgreSQL. Browser checks use a Docker API fixture and UI fixtures for agent responses. Live host acceptance is tracked by HM-LIVE.

- [x] WMI-0400 — View hostname.
- [x] WMI-0401 — OS/kernel information.
- [x] WMI-0402 — CPU count.
- [x] WMI-0403 — RAM capacity.
- [x] WMI-0404 — Docker/Podman engine version.
- [x] WMI-0405 — Storage driver.
- [x] WMI-0406 — Logging driver.
- [x] WMI-0407 — Docker root directory.
- [x] WMI-0408 — Installed volume/network plugins.
- [x] WMI-0409 — Browse host filesystem when the agent is started with `-host-root` (WeManageIt equivalent of Agent with `/host`).
- [x] WMI-0410 — View PCI devices.
- [x] WMI-0411 — View physical disks.
- [x] WMI-0412 — Host-management features can be disabled for security (disabled by default per environment and per agent).

## Host/server monitoring — implementation complete

Implemented on 2026-10-04. See [MONITORING.md](MONITORING.md). Agent-managed servers report CPU, memory and disk usage on a configurable interval. Direct socket/TLS connections cannot report host usage. Go tests use `/proc` fixtures, a real signed agent round trip and PostgreSQL. Browser checks use the real settings API and UI fixtures for agent metrics. Alert notification delivery remains with the Alerting items, and live acceptance is tracked by MON-LIVE.

- [x] WMI-0008 — CPU monitoring.
- [x] WMI-0009 — RAM monitoring.
- [x] WMI-0010 — Disk utilization monitoring.
- [x] WMI-0011 — Historical system metrics.
- [x] WMI-0012 — Configurable retention/pruning of historical statistics.
- [x] WMI-0013 — Per-server warning and critical alert thresholds (recorded as alerts; notification delivery is WMI-0213 onwards).
- [x] WMI-0014 — Top-level statistics view with multi-server charts.

## Actions / scripting — implementation complete

Implemented on 2026-10-04. See [ACTIONS.md](ACTIONS.md). Actions are administrator-only, run on Core through Jobs & Executions, and use per-run credentials bound to the running job. Go tests run real Deno through the full server and type-check the generated client. Browser checks cover the Monaco editor and real runs. Running Actions from Procedures, schedules or webhooks remains with WMI-0171/WMI-0145; live acceptance is tracked by ACT-LIVE.

- [x] WMI-0175 — Write custom automation in TypeScript.
- [x] WMI-0176 — Runs using Deno.
- [x] WMI-0177 — Built-in WeManageIt API client already authenticated for the script.
- [x] WMI-0178 — No need to manually embed API keys in Actions (per-run credentials revoked when the run ends).
- [x] WMI-0179 — Browser TypeScript editor.
- [x] WMI-0180 — Type-aware autocomplete.
- [x] WMI-0181 — Inline API documentation.
- [x] WMI-0182 — Call essentially any supported API operation (every bearer-callable route; account-security routes need a browser session).
- [x] WMI-0183 — Execute terminal commands from Actions (on Core).
- [x] WMI-0184 — Capture command output.
- [x] WMI-0185 — Cancel running Actions.

## Command-line client — implementation complete

Implemented on 2026-10-04. See [CLI.md](CLI.md). `wmi` uses role-limited API keys over the HTTP API, and its `admin` commands run on Core with direct database access for recovery. Go tests run the CLI in-process against the full server, PostgreSQL and real Deno Action runs. Database backup/restore/copy (WMI-0274–0276) and terminals/exec (WMI-0279–0280) stay with the Database backup and Browser terminals features. Live acceptance is tracked by CLI-LIVE.

- [x] WMI-0268 — Dedicated command (`wmi`, the WeManageIt equivalent of `km`).
- [x] WMI-0269 — Deploy stacks (and start, stop, down, validate, selected services).
- [x] WMI-0270 — Run Actions, with arguments, streamed output and exit status.
- [x] WMI-0271 — Run Procedures and follow, show and cancel executions.
- [x] WMI-0272 — Modify resources (every API-key operation through `wmi call`, with versioned updates).
- [x] WMI-0273 — Update variables (shared stack values and secrets).
- [x] WMI-0212 — CLI can update variables programmatically (shared stack values; global variables remain WMI-0206).
- [x] WMI-0277 — Reset user passwords (on Core, with optional second-factor removal).
- [x] WMI-0278 — Promote users to administrator (WeManageIt's highest role; a separate Super Administrator role is WMI-0233).

## Browser terminals — implementation complete

Implemented on 2026-10-05. See [TERMINALS.md](TERMINALS.md). Terminals are administrator-only and audited. Sessions live in Core's memory: they survive browser disconnects, are shared between viewers, and end when Core restarts. Host shells need an agent-managed server started with `-terminal`. Go tests use a fake engine with Docker's real exec upgrade, a real enrolled agent over TLS and, on Linux, a real pseudo-terminal. Browser checks drive xterm.js against the real server. Per-resource terminal permissions remain with granular RBAC (WMI-0242–0243), and live acceptance is tracked by TERM-LIVE.

- [x] WMI-0186 — Persistent interactive server terminals (agent-managed servers started with `-terminal`).
- [x] WMI-0187 — Container exec terminals.
- [x] WMI-0188 — Stack service terminals.
- [x] WMI-0189 — Deployment terminals (any running container, from Containers).
- [x] WMI-0190 — Multiple named terminal sessions.
- [x] WMI-0191 — Reconnect to existing sessions, with scrollback (for as long as Core runs).
- [x] WMI-0192 — Shared access where permissions permit (administrators can attach to any session at once).
- [x] WMI-0193 — Configure default shell.
- [x] WMI-0194 — Execute commands programmatically through the API.
- [x] WMI-0195 — Execute through the TypeScript client (the Actions client; an npm package remains WMI-0282).
- [x] WMI-0196 — CLI `wmi ssh` (WeManageIt equivalent of `km ssh`).
- [x] WMI-0197 — CLI container exec/attach (`wmi exec`, `wmi terminals attach`).
- [x] WMI-0198 — Globally disable server or container terminals when desired.
- [x] WMI-0279 — SSH/open terminals through the CLI.
- [x] WMI-0280 — Exec into containers through the CLI.

## Container registries — implementation complete

Implemented on 2026-10-05. See [REGISTRIES.md](REGISTRIES.md). Registries are administrator-only and audited. Credentials are resolved when a pull or Compose run executes, never stored with jobs, and reach agent-managed servers per request. Go tests use a TLS registry fixture with token authentication, Docker Hub and Amazon ECR API fixtures, the AWS Signature Version 4 example, and a real enrolled agent. Browser checks use the real server with HTTPS registry and engine fixtures. Pushing (WMI-0107) waits for builds; Business Edition governance remains (WMI-0438–0440). Live acceptance is tracked by REG-LIVE.

- [x] WMI-0035 — Use private registry credentials (container create, redeploy and pulls).
- [x] WMI-0108 — Pull private images.
- [x] WMI-0109 — Centrally store registry account credentials.
- [x] WMI-0110 — Configure credentials globally or per server (per environment, with environment-specific precedence).
- [x] WMI-0111 — Custom/self-hosted registry domains (with optional private CA for browsing).
- [x] WMI-0112 — Credentials consumed by Deployments and Stacks (Builds are not implemented yet).
- [x] WMI-0113 — Tokens configured in files cannot be retrieved through the UI/API (secret files on Core; stored secrets are write-only too).
- [x] WMI-0384 — Search/pull from configured registries (repository filter, tags and pull to an environment).
- [x] WMI-0431 — Configure Docker Hub.
- [x] WMI-0432 — Private Docker registries.
- [x] WMI-0433 — GitHub Container Registry and other OCI-compatible services (GitLab, Quay, self-hosted).
- [x] WMI-0434 — Cloud registries (Amazon ECR with automatic token exchange, Azure Container Registry, Google Artifact Registry/GCR).
- [x] WMI-0435 — Associate credentials with registries.
- [x] WMI-0436 — Use registry credentials during deployments (containers, Compose stacks, Procedures, Resource Syncs, Git deployments).
- [x] WMI-0437 — Registry browsing/pulling.

## Docker image management — implementation complete

Implemented on 2026-10-05. See [IMAGES.md](IMAGES.md). Listing is open to everyone who can see an environment; inspection, layers, removal and pruning are administrator-only, and update checks need an operator. Works on socket, TLS and agent-managed engines. Go tests use TLS engine and registry fixtures through the full server; browser checks use HTTPS fixtures. Scheduled update checks, alerts and automatic redeploys followed in Docker image update monitoring; live acceptance is tracked by IMG-LIVE.

- [x] WMI-0058 — View/manage Docker images.
- [x] WMI-0379 — Browse local images (tags, size, age, containers using each, dangling images).
- [x] WMI-0381 — Remove images (or untag one tag; forced removal when in use).
- [x] WMI-0382 — Inspect image details.
- [x] WMI-0383 — View image layers/history.
- [x] WMI-0385 — Identify newer-image availability (on-demand registry digest check).
- [x] WMI-0386 — Image-pruning/cleanup operations (dangling or all unused, as executions).
- [x] WMI-0051 — Show update-available indicators (on demand here; scheduled under Image updates).
- [x] WMI-0653 — New-image indicators (the same on-demand check).

## GitOps deployment automation — implementation complete

Implemented on 2026-10-06. See [GITOPS-AUTOMATION.md](GITOPS-AUTOMATION.md). Administrator-only and audited; automatic runs are ordinary executions acting as the administrator who saved the automation. Go tests use a real Git server over HTTPS through the full server; browser checks cover the automation page. Kubernetes manifests, Helm (WMI-0372–0373) and Edge configuration (WMI-0378) remain; live acceptance is tracked by GA-LIVE.

- [x] WMI-0366 — Poll repositories periodically for changes (Git repositories and Resource Syncs, `git ls-remote` without fetching).
- [x] WMI-0374 — Continuous reconciliation beyond webhook-triggered synchronization (scheduled redeploys, and Resource Sync plans applied automatically when they differ).
- [x] WMI-0375 — Enhanced GitOps functionality (polling, reconciliation with optional automatic apply, change windows and Git-only resources).
- [x] WMI-0376 — Change windows limiting when changes can be applied (automatic runs and deploy/apply webhooks).
- [x] WMI-0377 — Deployment governance/code-only deployment options (Git-only locks on managed stacks, containers and repositories).
- [x] WMI-0606 — Define time periods when GitOps changes may be applied.
- [x] WMI-0607 — Changes detected outside the permitted window wait until the window (polled, reconciled and webhook-delivered changes).
- [x] WMI-0608 — Align deployments with change-management processes (weekly windows per source, deferred deliveries and an audited manual override).

## Multiple connection methods — implementation complete

Implemented on 2026-10-06. See [CONNECTIONS.md](CONNECTIONS.md). WeManageIt-native protocols, not Portainer agent compatibility (WMI-0319 remains). Go tests run real enrolled agents over TLS in async and Kubernetes modes against fake Docker and Kubernetes APIs, plus the full server; browser checks cover cluster connections. Kubernetes management beyond the cluster overview stays with the Kubernetes sections; live acceptance is tracked by CONN-LIVE.

- [x] WMI-0320 — Edge Agent Standard (always-connected outbound agent, now an explicit mode).
- [x] WMI-0321 — Edge Agent Async (`-async`: interval check-ins with snapshots, wake on demand).
- [x] WMI-0324 — Kubernetes Agent (in-cluster, read-only service account, `deploy/kubernetes-agent.yaml`).
- [x] WMI-0325 — kubeconfig-based Kubernetes import.
- [x] WMI-0326 — Async Edge mode for intermittently connected or outbound-only environments.
- [x] WMI-0316 — Mix different environment types in the same UI (Docker and Kubernetes environments).
- [x] WMI-0609 — Edge Agent Standard.
- [x] WMI-0610 — Edge Agent Async.
- [x] WMI-0611 — Useful for NAT/firewall-restricted sites (agents only connect out).
- [x] WMI-0612 — Remote Docker environments (through agents).
- [x] WMI-0613 — Intermittently connected environments (async snapshots; executions wait for check-in).

## Resource organization/UI — implementation complete

Implemented on 2026-10-07. See [RESOURCES.md](RESOURCES.md). Go tests drive the full server against PostgreSQL and a fake TLS engine; browser checks cover search, details, paging, the summary and themes. Live acceptance at scale is tracked by RO-LIVE.

- [x] WMI-0300 — Tags on every resource kind: environments (their existing tags), Compose stacks, Git repositories, Resource Syncs, GitOps automations, Procedures, Actions, schedules, registries and Git webhooks.
- [x] WMI-0301 — Resource descriptions (Procedures and Actions keep their own).
- [x] WMI-0302 — Quick links (up to 10 http/https links per resource).
- [x] WMI-0303 — Global search in the top bar (`/` or Ctrl+K): pages, resources by name, description, tag or link, stack services and containers across environments.
- [x] WMI-0304 — Search stack services by name or image, on the Compose stacks page and in global search.
- [x] WMI-0305 — Server-side pagination: the resource catalog, containers and activity history (executions already had it).
- [x] WMI-0306 — Server-side sorting for the resource catalog and containers.
- [x] WMI-0307 — Dashboard status summary: servers, alerts, executions, GitOps automation, schedules and expiring certificates.
- [x] WMI-0309 — Dark and high-contrast themes, following the system or chosen per browser, with checked contrast.
- [x] WMI-0061 — Pagination for large container inventories.
- [x] WMI-0062 — Server-side sorting for large installations.

## Repository resources — implementation complete

Implemented on 2026-10-08. See [CHECKOUTS.md](CHECKOUTS.md). Repository resources are **checkouts**: a Git repository kept on an agent-managed server, with on-clone and on-pull scripts and a saved command. Core fetches each commit with the repository's credentials and sends an archive, so servers need neither Git nor credentials. Go tests drive a private HTTPS repository, the full server and a real enrolled agent; browser checks drive the agent binary. Builder execution (WMI-0130) waits for Builders; live acceptance is tracked by CHK-LIVE.

- [x] WMI-0125 — Clone repositories onto managed servers.
- [x] WMI-0126 — Pull repository updates (deleted files removed, script outputs kept).
- [x] WMI-0127 — Store scripts/tools in repositories.
- [x] WMI-0128 — Execute repository-based scripts (on-clone, on-pull, saved and ad-hoc commands; Procedure steps).
- [x] WMI-0129 — Execute scripts on a selected server.
- [x] WMI-0131 — Use repos for arbitrary automation, compilation or binary generation in addition to Docker images.

## Docker image update monitoring — implementation complete

Implemented on 2026-10-08. See [IMAGE-UPDATES.md](IMAGE-UPDATES.md). A scheduled check (on by default, every 6 hours) compares the digest each container runs with the digest its registry serves for the tag, records results, notifies a webhook once per new digest and queues automatic updates where an administrator turned them on. Go tests use a TLS engine and private registry through the full server; browser checks use HTTPS fixtures and a webhook receiver. Live acceptance is tracked by IMGUP-LIVE.

- [x] WMI-0050 — Poll registries for changed image digests even when the tag is unchanged.
- [x] WMI-0052 — Send alerts when newer images are detected (activity, dashboard card and a notification webhook).
- [x] WMI-0053 — Automatically redeploy containers when an updated image digest is found.
- [x] WMI-0054 — Automatically redeploy Compose stacks when images change (only the changed services, pulling first).
- [x] WMI-0055 — Exclude individual Compose services from automatic updates.
- [x] WMI-0056 — Global scheduled automatic-update check is provided by default.
- [x] WMI-0057 — Automatic update checks can be incorporated into your own procedures.

## Client libraries / integrations — implementation complete

Implemented on 2026-10-08. See [CLIENTS.md](CLIENTS.md). The TypeScript and Rust clients are generated from the API catalog and kept current by a Go test; the Terraform provider and Ansible collection live in this repository rather than as community projects; `wmi import` converts Komodo and Portainer configuration into Resource Sync TOML for a reviewed apply. Live checks ran the clients, the Terraform CLI and ansible-playbook against real WeManageIt servers (Windows and Linux builds). Publishing to npm, crates.io, the Terraform Registry and Galaxy is not done yet; live acceptance is tracked by CLIENT-LIVE.

- [x] WMI-0281 — Official Rust library (`clients/rust`, crate `wemanageit`).
- [x] WMI-0282 — Official TypeScript/NPM client (`clients/typescript`, `@wemanageit/client`).
- [x] WMI-0284 — Terraform provider (`integrations/terraform`: environments, stacks, environment lookup).
- [x] WMI-0285 — Ansible role and modules (`wemanageit.wemanageit`: agent role; environment, stack and call modules).
- [x] WMI-0286 — Third-party import/migration tooling (`wmi import komodo` and `wmi import portainer`).

## Deployment verification still required

Removing a completed implementation from the backlog does not mark live deployment testing complete. See [Verification](VERIFICATION.md) for automated evidence and limitations.

- [ ] CLIENT-LIVE — Publish and install the npm package, crate, Terraform provider and Ansible collection from their registries; run Terraform and Ansible against a production-like workspace with real engines and agent hosts; import real Komodo exports and Portainer instances and apply them through Resource Syncs.
- [ ] IMGUP-LIVE — Verify scheduled checks against real registries (Docker Hub rate limits, GHCR, ECR) with multi-architecture images, automatic container and stack redeploys on real engines and upgraded agents, and notifications to real Slack, Mattermost and Discord webhooks.
- [ ] CHK-LIVE — Verify checkouts on real Linux servers with the systemd drop-in and its sandbox, large repositories near the archive limit, long-running builds, and agents reconnecting during a transfer.
- [ ] RO-LIVE — Verify search, paging and the summary on installations with thousands of resources and containers across many real engines and slow agents, and review the themes with screen readers and Windows high-contrast mode.
- [ ] CONN-LIVE — Verify async agents over real intermittent links, the Kubernetes agent image in real clusters (k3s, EKS, GKE, AKS) with rotating service account tokens, and kubeconfig files from managed providers.
- [ ] GA-LIVE — Verify polling against GitHub, GitLab and self-hosted providers over long periods, real Compose redeploys and drift correction, change windows across daylight-saving changes, deferred webhooks, and several Core replicas.
- [ ] IMG-LIVE — Verify image listing, layers, removal, pruning and update checks on real local-socket, TLS and agent engines, with multi-architecture images from Docker Hub and GHCR and large inventories.
- [ ] REG-LIVE — Verify private pulls from real Docker Hub, GHCR, GitLab, Google, Azure and Amazon ECR accounts on direct engines and upgraded agents, including Compose stacks, secret files and token rotation.
- [ ] TERM-LIVE — Verify host shells on a real Linux agent with the systemd drop-in, container terminals on real Docker engines through an agent and over TLS, browser terminals behind a TLS reverse proxy, and `wmi ssh`/`wmi exec` from Linux, macOS and Windows terminals.
- [ ] CLI-LIVE — Verify `wmi` from the Core image (`docker compose exec app wmi admin …`), Linux/macOS/Windows release binaries, interactive no-echo prompts, a private CA through WMI_CA_FILE and long executions followed over a TLS reverse proxy.
- [ ] MON-LIVE — Compare monitoring readings with top/free/df on real Linux agents under load, and verify collection across agent and Core restarts, threshold alerts and long-term retention/pruning.
- [ ] HM-LIVE — Verify host details, filesystem browsing/downloads, PCI devices and disks on a real Linux agent with `-host-root /`, systemd `ProtectHome` behaviour, older-agent upgrade messaging and both disable switches.
- [ ] ACT-LIVE — Verify Actions in the Docker image (Alpine Deno package), behind a TLS reverse proxy with ACTIONS_API_URL, with long-running scripts across Core restarts and cancellation of real workloads.
- [ ] WH-LIVE — Verify live provider signatures/delivery retries through HTTPS, private repository access, agent-managed stack refresh and real Docker deployment.
- [ ] API-LIVE — Verify HTTPS/WebSocket proxy upgrades, heartbeat/reconnect, a real external API-key client and live workload completion/cancellation.
- [ ] RS-LIVE — Apply Resource Sync stacks and deployments to real Docker hosts and agent-managed servers with cross-server ordering, a private Git provider and pruning.
- [ ] CS-LIVE — Verify host-file and multi-file stacks on an upgraded Linux agent, shared bindings, service-only actions, import, cancellation/restart and volume preservation.
- [ ] SA-LIVE — Verify scheduled multi-host Procedures, restart recovery, pause/resume and configured timezones in the deployed environment.
- [ ] PR-LIVE — Verify multi-host Procedures against real Docker/Compose/Git workloads, stage failures, cancellation, restart recovery and deployed signed-webhook callers.
- [ ] RELEASE-GATE — Verify the complete deployment against a live Docker engine and real Compose workloads. No Docker daemon was available locally.
- [ ] CD-LIVE — Verify live Docker create/edit/redeploy, storage persistence, backup behavior, cancellation and recovery during deployment testing.
- [ ] GI-LIVE - Verify real provider integrations and Git-backed Docker deployments in the deployed test environment.
- [ ] MS-LIVE — Verify two real Linux hosts, live Docker/Compose/Git operations, NAT/proxy reconnect, restart recovery and timed certificate renewal.
- [ ] MS-PODMAN — Verify and extend Podman API/Compose compatibility; a configurable socket alone does not establish support.

These advance WMI-0001–0006 with a WeManageIt-native agent, not the upstream Periphery protocol. Original acceptance boxes retain their live-runtime gates. Automatic PKI rotation covers leaf identities; ten-year root CA replacement is an operator migration.

## Resource syncs (declarative configuration / GitOps) — implementation complete

Implemented on 2026-10-01. Scoped automated and browser checks cover the module; live Docker/agent application remains for the user's deployment testing. See [GITOPS.md](GITOPS.md).

- [x] RS-001 — Define Git repositories, Compose stacks and single-container deployments in strictly validated TOML stored in Git, across one file or a directory of files.
- [x] RS-002 — Plan as a queued execution: fetch definitions, resolve environments/accounts/repositories by name and compare with current configuration without changing it.
- [x] RS-003 — Review each resource's action, target, deploy flag, dependencies, notes and line diff; store plans encrypted with a digest.
- [x] RS-004 — Apply only the reviewed digest: re-fetch the reviewed commits, reject any recomputed difference, then create/update resources and stop at the first failure.
- [x] RS-005 — Deploy stacks when their definition changes (unless `deploy = false`) and create or replace deployments when their declaration changes, reusing staged container replacement.
- [x] RS-006 — Order resources with `after` (including across servers), add implicit repository-before-stack dependencies, and reject unknown, ambiguous and cyclic references.
- [x] RS-007 — Sync source repositories before dependent stacks and record their commits/snapshots.
- [x] RS-008 — Track ownership per sync, adopt unmanaged resources visibly, reject cross-sync conflicts, and retain or prune undeclared resources without tearing down workloads.
- [x] RS-009 — Lease each changed Compose project or container endpoint through Jobs so applies cannot overlap other executions on those resources.
- [x] RS-010 — Serve a JSON Schema for editor autocomplete/validation, export current configuration as TOML, and provide responsive management/review UI.
- [x] RS-011 — Test parsing, ordering, schema parity, PostgreSQL plan/apply/staleness/ownership/pruning/permissions, leases, container convergence, real HTTPS Git trees and a browser workflow.
- [ ] RS-LIVE — Apply stacks and deployments to real Docker hosts and agent-managed servers with cross-server ordering, a private Git provider and pruning.

These advance WMI-0147 through WMI-0157 within the documented scope. Original acceptance boxes remain pending live-runtime verification, broader declarable resources (servers, builds, procedures, variables) and automatic reconciliation.

## Komodo — comprehensive feature list

### Multi-server management
- [ ] WMI-0007 — Verify and extend Podman compatibility (Docker management is implemented).

### Docker container management
- [ ] WMI-0023 — Exec into containers.
- [ ] WMI-0032 — Pass arbitrary additional `docker run` arguments.
- [ ] WMI-0034 — Deploy directly from a Komodo Build resource.

### Docker resource management
- [ ] WMI-0059 — View/manage Docker networks.
- [ ] WMI-0060 — View/manage Docker volumes.

### Docker Swarm management
- [ ] WMI-0063 — Connect multiple Docker Swarms.
- [ ] WMI-0064 — Configure one or more manager nodes used to manage each Swarm.
- [ ] WMI-0065 — View Swarm health.
- [ ] WMI-0066 — View/manage Swarm nodes.
- [ ] WMI-0067 — View/manage Swarm services.
- [ ] WMI-0068 — View task counts and task state.
- [ ] WMI-0069 — View desired/running/completed tasks.
- [ ] WMI-0070 — Inspect service configuration.
- [ ] WMI-0071 — View/search service logs.
- [ ] WMI-0072 — Grep service logs.
- [ ] WMI-0073 — Deploy normal Komodo Deployment resources as Swarm services.
- [ ] WMI-0074 — Deploy Compose-based stacks through `docker stack deploy`.
- [ ] WMI-0075 — View services/tasks belonging to a Swarm stack.
- [ ] WMI-0076 — Manage Swarm configs.
- [ ] WMI-0077 — Manage Swarm secrets.
- [ ] WMI-0078 — Create configs and secrets with labels.
- [ ] WMI-0079 — Use optional template drivers.
- [ ] WMI-0080 — Rotate immutable Swarm configs/secrets automatically while updating dependent services.
- [ ] WMI-0081 — Attach Swarm configs/secrets to services.
- [ ] WMI-0082 — Alert when Swarm health becomes unhealthy/down.

### Integrated Docker image builds
- [ ] WMI-0083 — Build Docker images directly from Komodo.
- [ ] WMI-0084 — Build from Git repositories.
- [ ] WMI-0085 — Define a Dockerfile directly in the Komodo UI.
- [ ] WMI-0086 — Build using Dockerfiles and contexts already stored on a server.
- [ ] WMI-0087 — Select Git branch.
- [ ] WMI-0088 — Pin a specific Git commit.
- [ ] WMI-0089 — Configure build context.
- [ ] WMI-0090 — Configure Dockerfile path.
- [ ] WMI-0091 — Docker Buildx support.
- [ ] WMI-0092 — Standard `docker build` support.
- [ ] WMI-0093 — Configure regular build arguments.
- [ ] WMI-0094 — Configure Docker build secrets.
- [ ] WMI-0095 — Run pre-build commands.
- [ ] WMI-0096 — Add image labels.
- [ ] WMI-0097 — Add arbitrary Docker build flags.
- [ ] WMI-0098 — Cancel running builds.
- [ ] WMI-0099 — Automatically cancel/restart builds when rapid consecutive webhooks arrive.
- [ ] WMI-0100 — Push produced images to configured registries.

### Build workers / Builders
- [ ] WMI-0101 — Use an existing managed Komodo server as a Builder.
- [ ] WMI-0102 — Assign multiple servers to a Builder pool.
- [ ] WMI-0103 — Distribute simultaneous builds across multiple attached build servers.
- [ ] WMI-0104 — Launch temporary AWS EC2 build instances.
- [ ] WMI-0105 — AWS Spot Instance support for elastic build capacity.
- [ ] WMI-0106 — Tear down temporary builders after builds complete.

### Container registry support — remaining build dependency
- [ ] WMI-0107 — Push builds to registries.

### Repository resources — remaining Builder dependency
- [ ] WMI-0130 — Execute them via Builder infrastructure (checkouts run on the server that holds them until Builders exist).

### Git webhooks — remaining Build and Action dependencies
- [ ] WMI-0136 — Trigger image Builds.
- [ ] WMI-0139 — Trigger Repo build.
- [ ] WMI-0145 — Trigger Actions.

### Scheduled automation
- [ ] WMI-0171 — Actions can run on schedules.
- [ ] WMI-0173 — Used internally for such tasks as image update checks and Komodo database backup.

### Logs and inspection
- [ ] WMI-0199 — Docker container logs.
- [ ] WMI-0200 — Compose service logs.
- [ ] WMI-0201 — Swarm service logs.
- [ ] WMI-0202 — Search/grep support in applicable log views.
- [ ] WMI-0203 — Docker inspect support.
- [ ] WMI-0204 — Permission controls specifically for logs and inspect data.
- [ ] WMI-0205 — Important because Docker inspection can expose container environment/secrets.

### Shared configuration variables and secrets
- [ ] WMI-0206 — Global variables.
- [ ] WMI-0207 — Global secrets.
- [ ] WMI-0208 — Interpolate values into Deployment configurations.
- [ ] WMI-0209 — Interpolate into Compose files/environments.
- [ ] WMI-0210 — Interpolate into Dockerfiles/build configuration.
- [ ] WMI-0211 — Centralized management so values do not need to be duplicated across resources.

### Alerting
- [ ] WMI-0213 — **Alerter** resource type.
- [ ] WMI-0214 — Server resource usage alerts.
- [ ] WMI-0215 — Server connectivity/health alerts.
- [ ] WMI-0216 — Deployment/container state change alerts.
- [ ] WMI-0217 — Stack state alerts.
- [ ] WMI-0218 — Swarm unhealthy alerts.
- [ ] WMI-0219 — Docker image update alerts.
- [ ] WMI-0220 — Rules per Alerter.
- [ ] WMI-0221 — Resource allowlists.
- [ ] WMI-0222 — Resource blocklists.
- [ ] WMI-0223 — Alert-type filtering.
- [ ] WMI-0224 — Custom Alerter implementations.
- [ ] WMI-0225 — Community integrations include Discord, Telegram, ntfy, Gotify, Apprise and email.

### Audit trail
- [ ] WMI-0226 — Make configuration-change auditing comprehensive and transactional (best-effort activity history exists).
- [ ] WMI-0227 — Extend transactional execution auditing beyond jobs to all operations.

### Granular RBAC
- [ ] WMI-0232 — User groups.
- [ ] WMI-0233 — Super Administrators.
- [ ] WMI-0235 — Resource-specific permissions.
- [ ] WMI-0236 — Resource-type-wide permissions.
- [ ] WMI-0237 — Regex-based resource permissions.
- [ ] WMI-0238 — Permission levels including Read, Execute and Write.
- [ ] WMI-0239 — Additional feature-specific rights.
- [ ] WMI-0240 — Separate Logs permission.
- [ ] WMI-0241 — Separate Inspect permission.
- [ ] WMI-0242 — Separate Terminal permission.
- [ ] WMI-0243 — Separate Attach permission.
- [ ] WMI-0244 — Separate process-list permission.
- [ ] WMI-0245 — Control who may create servers.
- [ ] WMI-0246 — Control who may create builds.
- [ ] WMI-0247 — Default group permissions.
- [ ] WMI-0249 — Optional transparent/read-access mode.

### CLI — remaining database backup dependencies
- [ ] WMI-0274 — Back up database.
- [ ] WMI-0275 — Restore database.
- [ ] WMI-0276 — Copy databases.

### Database backup and restore
- [ ] WMI-0287 — Scheduled Core database backups.
- [ ] WMI-0288 — Default daily backup Procedure on newer installations.
- [ ] WMI-0289 — Gzip-compressed database snapshots.
- [ ] WMI-0290 — Local backup storage.
- [ ] WMI-0291 — Backup from remote systems through the CLI.
- [ ] WMI-0292 — Configurable number of retained backups.
- [ ] WMI-0293 — Automatic pruning of old backup snapshots.
- [ ] WMI-0294 — Restore latest snapshot.
- [ ] WMI-0295 — Restore a selected dated snapshot.
- [ ] WMI-0296 — Database copy functionality through CLI.
- [ ] WMI-0297 — Backup action can be placed inside larger Procedures, such as before an application backup job.

### Database choices
- [ ] WMI-0298 — MongoDB as the recommended native backend.
- [ ] WMI-0299 — FerretDB backed by PostgreSQL for systems where current MongoDB is not suitable.

## Portainer — remaining features

### Centralized multi-environment management
- [ ] WMI-0312 — Docker Swarm.
- [ ] WMI-0313 — Kubernetes.
- [ ] WMI-0314 — Podman in supported configurations.
- [ ] WMI-0315 — Azure Container Instances support.
- [ ] WMI-0317 — Add environment groups (environment tags are implemented).

### Multiple connection methods — remaining Portainer Agent compatibility
- [ ] WMI-0319 — Add upstream Portainer Agent protocol compatibility, if required (WeManageIt-native outbound agents are implemented).

### Docker container management
- [ ] WMI-0332 — Kill.
- [ ] WMI-0334 — Add a duplicate-container workflow (editing/redeployment is implemented).
- [ ] WMI-0338 — Live/interactive console access.
- [ ] WMI-0339 — View container statistics.
- [ ] WMI-0348 — Configure runtime/resource limits.

### Docker Compose / Stack management
- [ ] WMI-0353 — Deploy using custom templates.
- [ ] WMI-0363 — Relative-path support in Git-backed stacks where supported.

### GitOps deployment — remaining Kubernetes and Edge items
- [ ] WMI-0372 — Git-based Kubernetes manifests.
- [ ] WMI-0373 — Git-based Helm deployments.
- [ ] WMI-0378 — BE: device-specific configuration with Edge GitOps. [Portainer](https://www.portainer.io/features?utm_source=chatgpt.com)

### Docker network management
- [ ] WMI-0387 — View networks.
- [ ] WMI-0388 — Create networks.
- [ ] WMI-0389 — Remove networks.
- [ ] WMI-0390 — Inspect network configuration.
- [ ] WMI-0391 — Connect containers to networks.
- [ ] WMI-0392 — Configure Docker network drivers and options where supported.

### Docker volume management
- [ ] WMI-0393 — View volumes.
- [ ] WMI-0394 — Create volumes.
- [ ] WMI-0395 — Remove volumes.
- [ ] WMI-0396 — Inspect volume information.
- [ ] WMI-0397 — Attach volumes to workloads.
- [ ] WMI-0398 — Restrict volume management for non-admin users.
- [ ] WMI-0399 — Browse applicable host storage when Host Management is enabled. [Portainer Docs](https://docs.portainer.io/user/docker/host/setup?utm_source=chatgpt.com)

### Docker security controls
- [ ] WMI-0413 — Disable/restrict bind mounts for non-admin users.
- [ ] WMI-0414 — Restrict privileged-mode use.
- [ ] WMI-0415 — Restrict host namespace access and other high-risk Docker capabilities in supported policy/configuration surfaces.
- [ ] WMI-0416 — Restrict volume management.
- [ ] WMI-0417 — Environment-level setup/security options. [Portainer Docs](https://docs.portainer.io/user/docker/host/setup?utm_source=chatgpt.com)

### Docker Swarm management
- [ ] WMI-0418 — Connect existing Swarms.
- [ ] WMI-0419 — View managers/workers.
- [ ] WMI-0420 — Manage Swarm services.
- [ ] WMI-0421 — Create/update/remove services.
- [ ] WMI-0422 — Scale replica counts.
- [ ] WMI-0423 — View service tasks.
- [ ] WMI-0424 — Manage Swarm stacks.
- [ ] WMI-0425 — Manage overlay networks.
- [ ] WMI-0426 — Manage volumes.
- [ ] WMI-0427 — Manage Docker configs.
- [ ] WMI-0428 — Manage Docker secrets.
- [ ] WMI-0429 — View cluster/node details.
- [ ] WMI-0430 — Manage service placement/resource configuration.

### Container registries — remaining Business Edition governance
- [ ] WMI-0438 — BE: private registry management/governance.
- [ ] WMI-0439 — BE: centralized registry access control.
- [ ] WMI-0440 — BE: registry governance policies across fleets. [Portainer](https://www.portainer.io/take-3?hsLang=en&utm_source=chatgpt.com)

### Application templates
- [ ] WMI-0441 — Built-in/community application templates.
- [ ] WMI-0442 — Custom templates.
- [ ] WMI-0443 — Docker/Compose templates.
- [ ] WMI-0444 — Kubernetes application templates.
- [ ] WMI-0445 — Predefined parameters for users.
- [ ] WMI-0446 — Publish internal application catalogs.
- [ ] WMI-0447 — Self-service app deployment.
- [ ] WMI-0448 — BE adds stronger catalog/governance capabilities. [Portainer](https://portainer.io/solutions/enterprise-kubernetes-platform?utm_source=chatgpt.com)

### Kubernetes environment management
- [ ] WMI-0449 — Connect existing Kubernetes clusters.
- [ ] WMI-0450 — Import through kubeconfig.
- [ ] WMI-0451 — Manage managed-cloud and on-prem Kubernetes environments.
- [ ] WMI-0452 — Support EKS, AKS, GKE and other distributions.
- [ ] WMI-0453 — Manage multiple Kubernetes clusters from one UI.
- [ ] WMI-0454 — BE: provision Talos Kubernetes via Sidero Omni integration.
- [ ] WMI-0455 — Cluster-level dashboard. [Portainer](https://www.portainer.io/features?utm_source=chatgpt.com)

### Kubernetes dashboard
- [ ] WMI-0456 — Namespace count/status.
- [ ] WMI-0457 — Application/workload overview.
- [ ] WMI-0458 — Service overview.
- [ ] WMI-0459 — Ingress overview.
- [ ] WMI-0460 — ConfigMap overview.
- [ ] WMI-0461 — Secret overview.
- [ ] WMI-0462 — Volume overview.
- [ ] WMI-0463 — Environment metadata. [Portainer Docs](https://docs.portainer.io/user/kubernetes/dashboard?utm_source=chatgpt.com)

### Kubernetes application/workload deployment
- [ ] WMI-0464 — Create applications using guided forms.
- [ ] WMI-0465 — Deploy raw YAML manifests.
- [ ] WMI-0466 — Web-based manifest editor.
- [ ] WMI-0467 — Deploy from Git.
- [ ] WMI-0468 — Deploy via Helm.
- [ ] WMI-0469 — Edit applications.
- [ ] WMI-0470 — Inspect applications.
- [ ] WMI-0471 — Inspect Helm releases.
- [ ] WMI-0472 — Remove applications.
- [ ] WMI-0473 — Group multiple applications into a stack.
- [ ] WMI-0474 — Configure environment variables.
- [ ] WMI-0475 — Attach ConfigMaps.
- [ ] WMI-0476 — Attach Secrets.
- [ ] WMI-0477 — Persist folders through volumes.
- [ ] WMI-0478 — Webhook-triggered application operations. [Portainer Docs](https://docs.portainer.io/user/kubernetes/applications?utm_source=chatgpt.com)

### Helm support
- [ ] WMI-0479 — Browse configured Helm repositories.
- [ ] WMI-0480 — Search charts.
- [ ] WMI-0481 — Select chart versions.
- [ ] WMI-0482 — View default `values.yaml`.
- [ ] WMI-0483 — Override Helm values.
- [ ] WMI-0484 — Preview generated manifest.
- [ ] WMI-0485 — Install releases.
- [ ] WMI-0486 — Inspect Helm releases.
- [ ] WMI-0487 — Upgrade/update releases.
- [ ] WMI-0488 — BE: deploy Helm charts sourced directly from Git.
- [ ] WMI-0489 — BE: OCI-based Helm registries where configured.
- [ ] WMI-0490 — BE: GitOps polling/webhook updates for Helm.
- [ ] WMI-0491 — BE: enforce Helm release compliance with source. [Portainer Docs](https://docs.portainer.io/user/kubernetes/applications/manifest?utm_source=chatgpt.com)

### Kubernetes namespaces
- [ ] WMI-0492 — Create namespaces.
- [ ] WMI-0493 — View namespaces.
- [ ] WMI-0494 — Delete namespaces.
- [ ] WMI-0495 — Assign user/team access.
- [ ] WMI-0496 — Apply resource quotas.
- [ ] WMI-0497 — Control ingress availability per namespace.
- [ ] WMI-0498 — Restrict access to default namespace.
- [ ] WMI-0499 — Namespace-level tenancy/RBAC.

### Kubernetes networking
- [ ] WMI-0500 — Manage Services.
- [ ] WMI-0501 — Manage Ingress resources.
- [ ] WMI-0502 — Configure allowed ingress controllers/classes.
- [ ] WMI-0503 — Permit/block external load balancers.
- [ ] WMI-0504 — Restrict ingress creation to administrators.
- [ ] WMI-0505 — Configure ingress availability per namespace.
- [ ] WMI-0506 — Create Ingress resources through forms or manifests. [Portainer Docs](https://docs.portainer.io/user/kubernetes/cluster/setup?utm_source=chatgpt.com)

### Kubernetes storage
- [ ] WMI-0507 — View storage classes.
- [ ] WMI-0508 — Enable/disable available storage options.
- [ ] WMI-0509 — Create persistent volumes/claims through application workflows.
- [ ] WMI-0510 — Attach/detach storage.
- [ ] WMI-0511 — Configure volume sizing.
- [ ] WMI-0512 — Respect expansion/access-mode capabilities exposed by storage classes.
- [ ] WMI-0513 — Resource overcommit controls. [Portainer Docs](https://docs.portainer.io/user/kubernetes/cluster/setup?utm_source=chatgpt.com)

### Kubernetes ConfigMaps
- [ ] WMI-0514 — View ConfigMaps.
- [ ] WMI-0515 — Filter by namespace.
- [ ] WMI-0516 — Create via forms.
- [ ] WMI-0517 — Create via YAML manifests.
- [ ] WMI-0518 — Edit/manage them.
- [ ] WMI-0519 — Attach them to applications.
- [ ] WMI-0520 — Expose values as environment variables.
- [ ] WMI-0521 — Mount values into the filesystem. [Portainer Docs](https://docs.portainer.io/user/kubernetes/configurations?utm_source=chatgpt.com)

### Kubernetes Secrets
- [ ] WMI-0522 — View/manage Secrets.
- [ ] WMI-0523 — Create via forms.
- [ ] WMI-0524 — Create through manifests.
- [ ] WMI-0525 — Filter by namespace.
- [ ] WMI-0526 — Attach to applications.
- [ ] WMI-0527 — Expose as environment variables.
- [ ] WMI-0528 — Mount as files.
- [ ] WMI-0529 — Optionally hide secret contents from non-admins in the Portainer UI. [Portainer Docs](https://docs.portainer.io/user/kubernetes/configurations?utm_source=chatgpt.com)

### Kubernetes metrics
- [ ] WMI-0530 — CPU charts.
- [ ] WMI-0531 — Memory charts.
- [ ] WMI-0532 — Cluster/node resource information.
- [ ] WMI-0533 — Integrates with Kubernetes Metrics API / metrics-server.
- [ ] WMI-0534 — Prometheus-aware metrics functionality in supported configurations. [Portainer Docs](https://docs.portainer.io/user/kubernetes/cluster/setup?utm_source=chatgpt.com)

### kubectl access
- [ ] WMI-0535 — Browser-accessible Kubernetes shell.
- [ ] WMI-0536 — Portainer acts as an authenticated Kubernetes API proxy in supported configurations.
- [ ] WMI-0537 — User permissions applied through the Portainer/Kubernetes authorization layer. [Portainer Learn](https://learn.portainer.io/?utm_source=chatgpt.com)

### Kubernetes RBAC / tenancy
- [ ] WMI-0538 — CE provides basic Admin/User Kubernetes access models.
- [ ] WMI-0539 — BE provides granular Portainer RBAC.
- [ ] WMI-0540 — Environment Administrator role.
- [ ] WMI-0541 — Operator role.
- [ ] WMI-0542 — User role.
- [ ] WMI-0543 — Helpdesk role.
- [ ] WMI-0544 — Roles mapped to appropriate Kubernetes cluster/namespace bindings.
- [ ] WMI-0545 — Different users/teams can receive different roles per environment.
- [ ] WMI-0546 — Namespace access control.
- [ ] WMI-0547 — Cluster-level and environment-level tenancy. [Portainer Docs](https://docs.portainer.io/advanced/kubernetes-roles-and-bindings?utm_source=chatgpt.com)

### User and team management
- [ ] WMI-0548 — Local users.
- [ ] WMI-0549 — Teams.
- [ ] WMI-0550 — Associate users with teams.
- [ ] WMI-0551 — Assign environment access.
- [ ] WMI-0552 — Assign namespace access.
- [ ] WMI-0553 — Centralized user management.
- [ ] WMI-0554 — BE: granular role-based access controls across resources/environments. [Portainer Docs](https://docs.portainer.io/admin/user/roles?utm_source=chatgpt.com)

### RBAC — Business Edition
- [ ] WMI-0562 — Fine-grained roles.
- [ ] WMI-0563 — Roles applied per environment.
- [ ] WMI-0564 — Add teams and team membership (individual users are implemented).
- [ ] WMI-0565 — Environment Administrator.
- [ ] WMI-0566 — Add environment-scoped Operator roles (a workspace-wide operator role exists).
- [ ] WMI-0567 — Helpdesk.
- [ ] WMI-0568 — Add environment-scoped user roles (workspace roles are implemented).
- [ ] WMI-0569 — Same person can hold different roles on different environments.
- [ ] WMI-0570 — Central RBAC over Docker/Kubernetes resources.
- [ ] WMI-0571 — Kubernetes bindings generated/managed by Portainer. [Portainer Docs](https://docs.portainer.io/admin/user/roles?utm_source=chatgpt.com)

### Activity/audit logs — Business Edition
- [ ] WMI-0572 — Add comprehensive failed-authentication and rejected-authorization logging (successful sign-ins are recorded).
- [ ] WMI-0573 — Extend activity logging to exhaustive user actions and failures.
- [ ] WMI-0574 — Make the administrative audit trail comprehensive and tamper-evident.
- [ ] WMI-0575 — Export logs externally.
- [ ] WMI-0576 — Syslog/SIEM integration. [Portainer Docs](https://docs.portainer.io/admin/logs?utm_source=chatgpt.com)

### Fleet management — Business Edition
- [ ] WMI-0577 — Manage large groups of clusters/hosts from one control plane.
- [ ] WMI-0578 — Environment groups.
- [ ] WMI-0579 — Edge groups.
- [ ] WMI-0580 — Tags.
- [ ] WMI-0581 — Apply configuration/policy across multiple environments.
- [ ] WMI-0582 — Docker, Kubernetes and edge fleet management.
- [ ] WMI-0583 — Governance at fleet/group scope. [Portainer](https://portainer.io/solutions/enterprise-kubernetes-platform?utm_source=chatgpt.com)

### Policy management — Business Edition
- [ ] WMI-0584 — Fleet governance policies.
- [ ] WMI-0585 — Apply policies to environment groups.
- [ ] WMI-0586 — Automatic reconciliation/remediation of policy drift.
- [ ] WMI-0587 — Docker setup policies.
- [ ] WMI-0588 — Kubernetes setup policies.
- [ ] WMI-0589 — Registry policies/governance.
- [ ] WMI-0590 — Resource/access policies.
- [ ] WMI-0591 — Consistent configuration across large fleets. [Portainer](https://www.portainer.io/features?utm_source=chatgpt.com)

### Kubernetes admission/security policies — Business Edition
- [ ] WMI-0592 — Pod Security Standards.
- [ ] WMI-0593 — Admission controls.
- [ ] WMI-0594 — Portainer can deploy/manage OPA Gatekeeper for policy enforcement.
- [ ] WMI-0595 — Portainer manages policy definitions/reconciliation for administrators. [Portainer](https://portainer.io/solutions/enterprise-kubernetes-platform?utm_source=chatgpt.com)

### Resource quotas — Business Edition
- [ ] WMI-0596 — Kubernetes resource quotas.
- [ ] WMI-0597 — Limit CPU/memory/resources per namespace/team.
- [ ] WMI-0598 — Quota enforcement.
- [ ] WMI-0599 — Guardrails for self-service deployments. [Portainer](https://www.portainer.io/features?utm_source=chatgpt.com)

### Code-based deployment enforcement — Business/advanced environments
- [ ] WMI-0600 — Enforce deployment from declarative code.
- [ ] WMI-0601 — Hide form-based application creation.
- [ ] WMI-0602 — Optionally retain the web editor.
- [ ] WMI-0603 — Optionally allow custom templates.
- [ ] WMI-0604 — Optionally permit manifest URLs.
- [ ] WMI-0605 — Helps establish Git/IaC as source of truth. [Portainer Docs](https://docs.portainer.io/user/kubernetes/cluster/setup?utm_source=chatgpt.com)

### Edge computing — remaining Edge groups, stacks, jobs and configurations
- [ ] WMI-0614 — Edge groups.
- [ ] WMI-0615 — Edge Stacks.
- [ ] WMI-0616 — Edge Jobs.
- [ ] WMI-0617 — Edge Configurations.
- [ ] WMI-0618 — GitOps-based Edge stacks.
- [ ] WMI-0619 — Per-device/per-group Git-managed configuration in BE. [Portainer Docs](https://docs.portainer.io/user/edge/stacks/add?utm_source=chatgpt.com)

### Edge Stacks
- [ ] WMI-0620 — Deploy Compose/stack definitions to many Edge environments.
- [ ] WMI-0621 — Target environment/edge groups.
- [ ] WMI-0622 — Git-based source.
- [ ] WMI-0623 — GitOps synchronization in BE.
- [ ] WMI-0624 — Environment-specific configuration.
- [ ] WMI-0625 — Apply workloads across a distributed fleet. [Portainer Docs](https://docs.portainer.io/user/edge/stacks/add?utm_source=chatgpt.com)

### Edge Jobs
- [ ] WMI-0626 — Execute jobs/scripts across selected Edge nodes.
- [ ] WMI-0627 — Centralized execution over remote infrastructure.
- [ ] WMI-0628 — Scheduling/management features depending on edition.

### Templates / self-service
- [ ] WMI-0629 — Allow non-platform teams to deploy pre-approved applications.
- [ ] WMI-0630 — Parameterized templates.
- [ ] WMI-0631 — Central app catalog.
- [ ] WMI-0632 — Helm catalog.
- [ ] WMI-0633 — Governance through quotas and access controls.
- [ ] WMI-0634 — Particularly extensive in BE. [Portainer](https://portainer.io/solutions/enterprise-kubernetes-platform?utm_source=chatgpt.com)

### Environment grouping
- [ ] WMI-0635 — Environment groups.
- [ ] WMI-0636 — Tags.
- [ ] WMI-0637 — Group-wide access.
- [ ] WMI-0638 — Group-wide policy application.
- [ ] WMI-0639 — Group-wide Edge workload targeting.
- [ ] WMI-0640 — Useful for dev/staging/prod, customer, location, or business-unit segmentation.

### Backups
- [ ] WMI-0641 — Portainer data backup.
- [ ] WMI-0642 — Restore Portainer configuration.
- [ ] WMI-0643 — BE: scheduled backups.
- [ ] WMI-0644 — BE: automatic remote backup to supported object stores such as S3/Azure Blob depending on current configuration.
- [ ] WMI-0645 — Disaster recovery workflows. [Portainer Learn](https://learn.portainer.io/?utm_source=chatgpt.com)

### Observability / day-2 operations
- [ ] WMI-0647 — Pod logs.
- [ ] WMI-0648 — Exec/console sessions.
- [ ] WMI-0649 — Container statistics.
- [ ] WMI-0650 — Kubernetes metrics.
- [ ] WMI-0652 — Workload/application status.
- [ ] WMI-0654 — Current enterprise product line includes integrated monitoring/alerting capabilities around Prometheus/Alertmanager. [Portainer Learn](https://learn.portainer.io/?utm_source=chatgpt.com)

### API

- [ ] WMI-0658 — Kubernetes API proxy functionality.

### TLS/security
- [ ] WMI-0660 — HTTPS for Portainer server.
- [ ] WMI-0661 — Custom certificates.
- [ ] WMI-0662 — Self-signed certificate support.
- [ ] WMI-0665 — Environment-specific security restrictions.
- [ ] WMI-0666 — Edge connections designed for remote/NAT environments. [Portainer Docs](https://docs.portainer.io/start/install/server/kubernetes/baremetal?utm_source=chatgpt.com)

### Deployment methods for Portainer itself
- [ ] WMI-0667 — Docker Standalone.
- [ ] WMI-0668 — Docker Swarm.
- [ ] WMI-0669 — Kubernetes.
- [ ] WMI-0670 — Helm.
- [ ] WMI-0671 — Kubernetes YAML manifests.
- [ ] WMI-0672 — Linux/Windows deployment options depending on runtime.
- [ ] WMI-0673 — Agent and Server can both run containerized. [Portainer Docs](https://docs.portainer.io/start/install/server/kubernetes/baremetal?utm_source=chatgpt.com)

### Business support / commercial features
- [ ] WMI-0674 — Commercial support.
- [ ] WMI-0675 — Business Edition licensing.
- [ ] WMI-0676 — First three BE nodes currently available under Portainer's free three-node offering.
- [ ] WMI-0677 — CE remains open-source and community-oriented. [Portainer](https://www.portainer.io/install?utm_source=chatgpt.com)
