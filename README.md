# WeManageIt

**Infrastructure, together.** An AGPL-3.0-licensed, self-hosted container management platform built with Go, React/TypeScript, and PostgreSQL.

This repository is the first Docker/Compose milestone, not full Komodo or Portainer parity. What is implemented, what remains and what is not planned is tracked in the [feature checklist](docs/FEATURE-CHECKLIST.md). There are no paid feature tiers.

## Start with Docker

Requires Docker Engine and the Docker Compose plugin, or Docker Desktop using Linux containers. The images are in the private GitLab registry, so log in first with a token that has `read_registry`:

```sh
docker login registry.wehostit.org
```

Linux / macOS:

```sh
sh scripts/start.sh
```

Windows PowerShell:

```powershell
.\scripts\start.ps1
```

The script generates a random database password locally, pulls the server image and starts the application and PostgreSQL from `compose.yaml`. Open **https://localhost:9387** (`http://` redirects there). Get the first-run setup token from `docker compose logs app`, create your administrator account, then connect `unix:///var/run/docker.sock` in **Environments**. The setup token changes on restart until setup is complete.

Every connection is encrypted by default: Core serves HTTPS with a certificate from its own authority (trust it once per device from **Settings → HTTPS**, or get one from Let's Encrypt with `TLS_ACME_DOMAINS` or one switch in Settings), agents connect over mutual TLS, and Compose connects Core to PostgreSQL through a Unix socket. **Settings → Encryption** shows each connection and flags anything that is not encrypted. Behind an HTTPS reverse proxy, point the proxy at `https://` on Core's port, or set `TLS=off` and `SECURE_COOKIES=true`. See [TLS and encryption](docs/TLS.md). Publishing ports, mounting storage, and the initial database connection are installation concerns; supported day-to-day settings are in the UI.

### Install it as an app

Served over HTTPS (or on localhost), WeManageIt can be installed as an app from the browser: **Install app** in Chrome or Edge, **Add to Home Screen** on iOS and Android. It opens in its own window with the same desktop and mobile layouts and the same sign-in. A service worker (`/sw.js`) keeps the page, scripts, styles and icons so the app starts even when Core cannot be reached, and then says so; it never stores API responses, sign-in pages, agent, webhook or app traffic, so nothing a signed-in person sees is kept on the device, and signing out still ends the session. The manifest is `/manifest.webmanifest`; `web/scripts/icons.mjs` renders the icons from `web/public/icons/icon.svg`.

### Released images

GitLab CI publishes versioned server and agent images (`<registry>/<project>/server:<version>` and `…/agent:<version>`, for amd64 and arm64) and a GitLab release with a changelog whenever a change to shipped code reaches the default branch. Versions start at 1.0.0 and follow semantic versioning. `compose.yaml` runs Core (`registry.wehostit.org/wehostit_staff/wemanageit/server:1`) with PostgreSQL, and `compose.agent.yaml` runs an agent on another Docker host. To pin another tag, set `WEMANAGEIT_IMAGE` and run `docker compose pull app && docker compose up -d`. See [Releases and images](docs/RELEASES.md).

## Implemented

- Wiki: the book button beside the notifications bell opens this documentation inside the app, built from `docs/` with each release: an index by workspace area, full-text search, page outlines and links between pages, and the page about where you are one click away. Notes for the people building WeManageIt (the feature checklist, verification log, design plans and SAST triage) stay in the repository.
- Dashboards: your own grids of widgets (servers, alerts, monitors, approvals, notes, bookmarks, clocks and more), dragged and resized on a snapping grid with a layout for each screen width, and fully usable from the keyboard. Every widget reads its data as you, so it shows only what you may see. See [Dashboards](docs/DASHBOARDS.md).
- Web views: boards of embedded web pages, as a resizable, reorderable grid or as tabs. Add any address, or the web interfaces WeManageIt finds on your containers from published ports, Traefik, Caddy and Homepage labels and Pangolin routes. Pages run sandboxed; pages that refuse framing say so, with a link to open them in their own tab. Administrators set an embed policy. See [Web views](docs/WEB-VIEWS.md).
- Status: built-in uptime monitoring, replacing Uptime Kuma. Every Kuma monitor type (HTTP with keywords and JSON queries, ports, ping, DNS, databases, brokers, gRPC, game servers, real browsers and more), plus the containers, stacks, servers, Kubernetes workloads and Swarm services WeManageIt runs; Kuma's retry rules and push URLs, maintenance windows, and uptime and response-time history. See [Status](docs/STATUS.md). Public [status pages](docs/STATUS-PAGES.md) show chosen monitors, incidents and maintenance with your own CSS, Kuma-compatible badges and JSON, served sandboxed with no script.
- API: complete OpenAPI 3.1 management contract, interactive explorer, role-limited bearer-key integrations, WebSocket resource requests and live job snapshots. See [API integration](docs/API-INTEGRATION.md).

- One-time protected setup, local login/logout, 12-hour sessions, password changes and session revocation.
- Administrators, operators, viewers; UI-based user creation and server-enforced role checks.
- Environment creation/editing/removal, tags, local socket and remote mutual-TLS Docker connections.
- Multi-server management: outbound Linux agents, reusable onboarding keys, per-host certificates with automatic renewal/revocation, online status, tags and remote container/Compose execution. See [Agent setup](docs/AGENT-SETUP.md).
- Engine health and inventory, searchable container list and state filters.
- Host/server monitoring: CPU, memory and disk usage from agent-managed servers on a configurable interval, multi-server history charts with configurable retention, and per-server warning/critical thresholds with an alert log. See [Monitoring](docs/MONITORING.md).
- Host management: hostname, OS/kernel, CPU/RAM, engine version, storage/logging drivers, root directory and plugins for every engine; opt-in, administrator-only, read-only filesystem browsing/downloads, PCI devices and physical disks on agent-managed servers. See [Hosts](docs/HOSTS.md). Agent-managed hosts also report uptime and whether they need a restart.
- Proxmox VE: nodes, virtual machines, LXC containers and storage, with which guests live on which storage, discovered with a read-only API token. See [Proxmox](docs/PROXMOX.md).
- Pangolin: organizations connected through the Integration API with least-privilege keys, read-only connection tests and write-only credentials. See [Pangolin](docs/PANGOLIN.md).
- Plugins and the Marketplace: integrations that add their own Integrations page, such as the official Mailcow and Cloudflare plugins from [wemanageit-plugins](https://git.wehostit.org/wehostit_public/wemanageit-plugins), installed after a review from the official catalog, other signed catalogs or uploaded bundles, with handlers sandboxed to the hosts they declare. See [Plugins](docs/PLUGINS.md).
- Core add-ons: optional services WeManageIt deploys and uses itself, listed apart from plugins in the Marketplace: VictoriaMetrics, VictoriaLogs, VictoriaTraces, ntfy, Garage, PgBouncer, guacd, Ollama, CrowdSec and Meilisearch, each pinned by digest, with its footprint, its status and the Core features that use it. See [Core add-ons](docs/ADDONS.md).
- Queued container creation and edit/redeploy: image pull/start options, restart policy, TCP/UDP ports, named/bind mounts, one network, environment, labels and command arguments; preserved advanced settings, stopped backups and bounded recovery. See [Container deployments](docs/CONTAINERS.md).
- Start, stop, restart, pause/unpause, and guarded removal without deleting volumes.
- Public image pulls; searchable container and Compose service logs (tail, time range, stream, substring or regular expression); inspection with masked environment values; configurable roles for logs and inspection. See [Logs and inspection](docs/LOGS.md).
- One-off commands in containers as executions, additional `docker run` options (limits, capabilities, devices, health checks, logging and more), and deployments from saved image builds. See [Container deployments](docs/CONTAINERS.md).
- Alerting: server usage, offline servers, stopped or unhealthy containers, unhealthy stacks and image updates. Alerters deliver to Slack, Mattermost, Discord, Telegram, ntfy, Gotify, Apprise, email or signed webhooks, each with its own types, levels, allowlists and blocklists. See [Alerts](docs/ALERTS.md).
- Import from Komodo or Portainer: read either over its API (or Komodo TOML), map its servers to environments, review a plan, and import registries, Git accounts and repositories, shared values, stacks, containers, networks, volumes, builds, Actions, Procedures with schedules, Alerters, users and settings. See [Import](docs/IMPORT.md).
- Move a Compose stack, Git deployment or standalone container to another server with its configuration and data: stop, recreate, copy volumes and bind mounts, start, health check, with rollback. See [Moves](docs/MOVES.md).
- Vulnerabilities: CycloneDX SBOMs of every image (by image ID and platform) and of agent servers' packages, matched with Trivy against advisory data with distribution backports. Findings carry aliases, evidence and history, uncertainty flags and disputes, with automatic scans when images change, offline database uploads and SBOM import/export (CycloneDX and SPDX). Priorities combine CVSS, CISA KEV, EPSS, exposure and server criticality, with their rationale. Findings have owners, due dates and workflow states, and risk acceptances, suppressions and gate exceptions with approval and automatic re-evaluation. Deployment and build gates and reviewed remediation plans complete it. Reviewed plans run in maintenance windows with backup gates, canary batches, health checks, rollback and verification by rescanning; compensating mitigations record their residual risk. Reports go out through the UI, API, CLI and Alerters, with optional reviewed AI drafts, server-scoped access and retention. See [Vulnerabilities](docs/VULNERABILITIES.md).
- Backup policies: servers' files, Docker volumes (including volumes added later) and streamed database dumps backed up by the agent with restic. Snapshots are deduplicated, incremental and encrypted on the server, restorable with restic alone. Policies have hooks, exclusions, write-only variables with redaction, prioritized repositories with per-repository results, and cron schedules through Procedures. See [Backup policies](docs/BACKUP-POLICIES.md). Deploying and administering backups with systemd, Compose or Helm, from the UI, API or CLI: [Backup administration](docs/BACKUP-ADMINISTRATION.md).
- Database backups: scheduled gzip SQL snapshots with retention, a default daily Procedure, downloads, a Procedure step, and CLI backup, restore and copy. See [Backups](docs/BACKUPS.md) and the tested [disaster-recovery runbook](docs/DISASTER-RECOVERY.md).
- Compose stack management: encrypted multi-file definitions/uploads, host files, stack `.env`, shared variables/secrets, validated CLI options, service views/health exclusions, individual service operations and existing-project import. See [Stacks](docs/STACKS.md).
- Persistent Jobs & Executions: queued Compose operations and image pulls, encrypted live output, history, cancellation, resource locks, restart recovery, and browser-managed worker settings.
- Authentication: local accounts, OAuth/OIDC, SAML 2.0, LDAP/Active Directory with scheduled synchronization, SCIM 2.0 provisioning of accounts and groups, TOTP/passkey second factors, linked identities, API keys and registration approval. See [Authentication setup](docs/AUTHENTICATION.md).
- Permissions and roles: groups with provenance, managers and instance roles, per-resource, type-wide and name-pattern permissions (read, execute, write, plus logs, inspect, terminal, attach and processes), Everyone defaults, an optional resource mode with transparent reads, feature rights with separation of duties, reusable role templates, super administrators and DevOps; workspace developer and operator roles with folder and item permissions; service accounts with key rotation, trusted JWT issuers and GitHub Actions and GitLab CI token exchange. See [Permissions](docs/PERMISSIONS.md).
- Audit trail: every API operation recorded before it runs, sensitive reads, failed sign-ins and refused requests, configuration changes with before and after values, a tamper-evident hash chain, filters and exports, and forwarding to syslog (RFC 5424, CEF) and SIEM collectors (JSON lines, Splunk HEC). See [Audit trail](docs/AUDIT.md).
- Git integration: multiple HTTPS repositories/accounts/server addresses, encrypted tokens/custom CA trust, branches and commit pins, queued sync and single-file Compose deployment, authenticated push webhooks and optional automatic deployment. See [Git integration](docs/GIT.md).
- Git webhooks: configurable authenticated push triggers for repository fetch/deploy, saved-stack refresh, reviewed Resource Sync operations and Procedures; per-trigger secrets, deduplication and delivery history. See [Git webhooks](docs/WEBHOOKS.md).
- Action runtimes: scripts in Bun, Node.js, Python, Go, Rust, PHP, C#, Java, Ruby, R, Bash, PowerShell and Nushell, DuckDB SQL, Ansible playbooks, Chromium browser automation and any container image, run in short-lived containers on a chosen server; SQL on Core against PostgreSQL, MySQL, SQL Server, Oracle, BigQuery and Snowflake with connections from shared secrets. See [Actions](docs/ACTIONS.md#runtimes).
- Actions: TypeScript automation run with Deno through Jobs & Executions, a browser editor with autocomplete and inline API docs, an API client authenticated per run without embedded keys, command execution with captured output, and cancellation. See [Actions](docs/ACTIONS.md).
- Flows: visual workflows in the OpenFlow format, with steps in any Action runtime, Actions and subflows, for and while loops, conditional and parallel branches, inputs from expressions over earlier results, retries, timeouts, caching, sleeps, mocks for tests, early return and failure handlers. The editor groups, notes, duplicates and moves steps, and runs show each step's state. Schedules and webhooks start Flows. See [Flows](docs/FLOWS.md).
- Durable workflows as code: TypeScript and Python Actions that import the workflow helpers run tasks, Actions and Flows, in parallel or in turn, and sleep without holding a worker. Runs replay from recorded results, and their calls show as a live diagram. See [Durable workflows](docs/ACTIONS.md#durable-workflows).
- Approvals: workflows and Flows wait, holding no worker, for an approval with a form, limited to signed-in members, workspace groups or anyone but the starter, answered in the app, an approval page or a resume link. See [Approvals](docs/APPROVALS.md).
- Schedules of Procedures, Flows and Actions: a visual frequency builder, one-time runs, arguments per Schedule, a primary Schedule per item, checks that skip or poll for new items, error and recovery handlers, and a timeline of past and upcoming runs. See [Schedules](docs/SCHEDULES.md).
- HTTP routes and webhooks: your own methods and paths that run Actions and Flows asynchronously, synchronously or as streams, with preprocessors, signatures and scoped webhook tokens; static sites; webhook endpoints for each Action and Flow; and server-sent events of any execution. See [HTTP routes](docs/HTTP-ROUTES.md).
- Apps: internal applications with React, Svelte or TypeScript frontends edited in the browser or developed locally with hot reload, typed backends that run on your workers, permitted database tables, previews and deploys built on Core, and a sandbox that keeps app code away from the viewer's session. See [Apps](docs/APPS.md).
- Connection resources: typed databases, buckets and APIs of an automation workspace that Actions, Flows and apps use by name, with custom types in JSON Schema, secrets sealed per workspace and hidden in run output. See [Connection resources](docs/AUTOMATION-RESOURCES.md).
- Workspace storage: large files for runs, flows and apps in Amazon S3, R2, MinIO, Azure Blob Storage or Google Cloud Storage, passed on as file references and tracked with the runs that wrote and read them. See [Workspace storage](docs/AUTOMATION-STORAGE.md).
- Data tables: each workspace's PostgreSQL tables, queried from runs with parameterized SQL and explored, edited and changed in Database Studio, with each table's reads and writes recorded. See [Data tables](docs/AUTOMATION-DATA-TABLES.md).
- Pipelines: SQL models in a folder built into the data tables in dependency order, with data tests and contracts before publishing, versions with rollback, SCD2, partitions and backfills, column lineage, freshness with automatic refresh, and a semantic layer of measures. See [Pipelines](docs/AUTOMATION-PIPELINES.md).
- Action dependencies: packages read from each language's imports (pip, npm, Bun, Composer, Bundler, Go modules, Cargo, NuGet, PowerShell Gallery, CRAN, Galaxy and Deno), locked with each installer's own lockfile on deploy, installed into per-server cache volumes shared through S3, workspace dependency sets, private registries with credentials from shared secrets, imports of other Actions in the workspace, uploaded codebases, and `wmi actions metadata` and `push` for local development. See [Actions](docs/ACTIONS.md#dependencies).
- Action inputs and results: inputs read from each language's `main` function and customised into generated forms with validation, pickers and secret values; one shared draft per Action with test runs, comparison, deploy messages and version history; rich results (tables, HTML, Markdown, images, files); Actions as Procedure steps and a synchronous call endpoint. See [Actions](docs/ACTIONS.md#inputs-and-main-functions).
- Event triggers: email (a built-in SMTP receiver or IMAP), WebSockets, PostgreSQL logical replication, MQTT, Kafka, NATS, AMQP/RabbitMQ, AWS SQS, Google Pub/Sub, Azure Event Grid, Nextcloud, Google Drive and Google Calendar start Actions and Flows, acknowledging events once their runs are queued. See [Triggers](docs/TRIGGERS.md).
- Workers: tagged worker groups of outbound `wmi-worker` processes on Linux, macOS or Windows that run Actions and Flow steps natively, with initialization and periodic scripts, dedicated groups and autoscaling through an Action; SSH hosts; priorities and debounce; peak memory, progress, resolution, output search, retention and public run links in run history; and searchable service logs. See [Workers](docs/WORKERS.md) and [Jobs & Executions](docs/JOBS.md#run-history).
- Delivery: versions of every deployment with diffs and redeploys, variable history, Git sync of workspace definitions in both directions (with GitHub App and managed GitLab project tokens), forks with conflict detection, reviewed and tested promotion between workspaces and instances with drift checks and execution identity, production protection with bypass users, CI tests, and `wmi init|lint|sync|versions|promote`, a Python client, a VS Code extension and an MCP server for AI tools. See [Delivery](docs/DELIVERY.md) and [MCP](docs/MCP.md).
- Command-line client `wmi`: API-key sign-in, stack deploys, Action and Procedure runs with streamed output and exit codes, execution control, shared variables, every API operation by name, and on-Core password reset and administrator promotion. See [CLI](docs/CLI.md).
- Browser terminals: persistent, shareable host shells on agent-managed servers and shells in containers or stack services, with scrollback on reconnect, a default shell, idle timeout, global switches, API command execution and `wmi ssh`/`wmi exec`. See [Terminals](docs/TERMINALS.md).
- Container registries: Docker Hub, GHCR, GitLab, Quay, Google, Azure, Amazon ECR and self-hosted registries, with encrypted or file-based credentials scoped to all or chosen environments or environment groups and applied automatically to image pulls and Compose stacks (also on agents); connection tests, repository and tag browsing, and pulling tags. See [Registries](docs/REGISTRIES.md).
- Fleets: environment groups by stage, customer, site or business unit and Edge groups of agent-managed servers, with group-wide access; fleet deployments that render one Compose definition per environment with group and device variables, inline or from Git with automatic reconciliation; Edge jobs run across servers on demand or on a schedule; governance policies for registries, Docker and Kubernetes setup with enforcement, drift detection and remediation. See [Fleets](docs/FLEETS.md).
- Application templates: built-in, community (Portainer-format lists) and custom templates for Compose stacks and Kubernetes manifests, with typed parameters substituted safely inside YAML values and predefined values people cannot see or change; published catalogs for self-service deployment by operators of a group's environments, within policy guardrails and optional approval. See [Application templates](docs/TEMPLATES.md).
- Script isolation: process sandboxes (bubblewrap namespaces with Deno permissions) on Core and Linux workers, and hardened container sandboxes (no capabilities, optional read-only root, gVisor or another runtime, resource limits), with network off or a Deno host allowlist, extra readable and writable paths, an instance default and an optional requirement. See [Script isolation](docs/SCRIPT-ISOLATION.md).
- Docker image management: per-environment image inventory with usage, sizes and dangling images, layers and inspection, removal and untagging, pruning as executions, and on-demand registry checks for newer images. See [Images](docs/IMAGES.md).
- GitOps automation: polling Git repositories and Resource Syncs for new commits, scheduled reconciliation that corrects drift, optional automatic apply, change windows that also hold webhook deployments, and Git-only locks on managed stacks, containers and repositories. See [GitOps automation](docs/GITOPS-AUTOMATION.md).
- Connection methods: standard and asynchronous (Edge Async) agents with check-in snapshots and wake-on-demand, Kubernetes clusters connected by token, kubeconfig import or an in-cluster read-only agent, and a cluster overview. See [Connection methods](docs/CONNECTIONS.md).
- Docker volumes: list with the containers using them and sizes, inspect, create (driver options such as NFS, labels), remove and prune volumes, attach them to containers, and browse their files when host management is on. See [Volumes](docs/VOLUMES.md).
- Docker networks: list, inspect, create (driver, subnets, options, labels), remove and prune networks, and connect or disconnect containers with aliases and fixed addresses. See [Networks](docs/NETWORKS.md).
- Docker Swarm: connect several Swarms through one or more manager servers each, with failover between them; health (nodes, manager quorum, services below their desired tasks) with alerts; nodes with availability, role and labels, and join commands; services with placement, resources and rollout policies, scaling, restarts and rollbacks, tasks across services, and searchable service logs; stacks deployed with `docker stack deploy` (including through agents) with encrypted variables, and containers deployed as services; configs and secrets with labels and template drivers, attached to services as files and rotated onto the services that use them; overlay networks and CSI cluster volumes. See [Docker Swarm](docs/SWARM.md).
- Image builds: Docker images from Git (branch or pinned commit), a Dockerfile written in the UI or a context on a server, with Buildx or `docker build`, build arguments, write-only secrets, labels, flags, pre-build commands, tag templates and registry pushes; run manually, from Procedures or by Git webhooks that cancel superseded builds. See [Image builds](docs/BUILDS.md).
- Podman engines through their Docker-compatible API (see [Podman](docs/PODMAN.md)), and Azure Container Instances container groups (see [Azure containers](docs/AZURE-CONTAINERS.md)).
- Builders: run builds and checkouts on a pool of servers, spread by load, or on temporary AWS EC2 instances (on-demand or Spot) that are terminated after each run. See [Builders](docs/BUILDERS.md).
- Client libraries and integrations: official TypeScript and Rust clients generated from the API catalog, a Terraform provider, an Ansible collection with an agent-installing role, and `wmi import` for migrating Komodo and Portainer configuration. See [Client libraries and integrations](docs/CLIENTS.md).
- Image updates: a scheduled check (on by default) of the images containers run against their registries, a notification webhook, automatic container and Compose stack redeploys with excluded services, update now and a Procedure step. See [Image updates](docs/IMAGE-UPDATES.md).
- Checkouts: Git repositories kept on agent-managed servers, with on-clone and on-pull scripts, saved and ad-hoc commands and Procedure steps; Core fetches each commit so servers need neither Git nor credentials. See [Checkouts](docs/CHECKOUTS.md).
- Automation workspaces: Actions, Procedures and Schedules organized into workspaces with members, invitations and read-only access for non-administrators, folders with shared owners, a catalog with tags and filters, content search across scripts and definitions, a trash with restore and retention, and live co-editing of Actions. See [Workspaces](docs/WORKSPACES.md).
- Resource organization: tags, descriptions and quick links on every resource, a Resources catalog, global search across pages, resources, stack services and containers, server-side paging and sorting for large installations, a dashboard status summary, and dark and high-contrast themes. See [Resource organization](docs/RESOURCES.md).
- Resource syncs (declarative configuration / GitOps): repositories, Compose stacks and container deployments defined in TOML in Git, a reviewed plan with per-resource diffs, ordered cross-server apply using `after`, source repositories synced before dependent stacks, deploy-on-change, ownership and optional pruning, TOML export and a JSON Schema for editors. See [Resource syncs](docs/GITOPS.md).
- Workspace name, refresh interval, and container-removal setting in the UI.
- Activity history for successful configuration changes and recorded engine/Compose operations.
- Docker deployment, AGPL-3.0 license, modular feature directories, GitLab CI.

## Deliberate first-release boundaries

This is an early implementation for evaluation on non-critical environments. Kubernetes, Podman-specific compatibility, notification delivery for monitoring alerts, private registry credentials, terminals, automatic/scheduled GitOps reconciliation and drift detection, builds, schedules, SSO/MFA, backups, granular resource permissions, and the broader requirements remain planned. A compatible Docker API does not establish Podman support.

All environments are visible to all workspace users. Only administrators create workloads or change configuration; operators may operate existing containers and read logs; viewers see inventory and health. Inspect data and Compose definitions can contain secrets and are administrator-only. Container inventory can still expose names, image names, ports and labels. There is no per-environment tenancy yet.

Compose operates through the Docker CLI in Core for direct connections, or on the managed host for agent connections. Editor/uploaded stacks support ordered YAML files, explicit `.env` contents and shared-value bindings. Host-file stacks require an upgraded agent or Core’s local socket, and resolve companion files/build contexts from the first host file’s directory; mount the required directory into a containerized Core. Host files are read at execution time and implicit host `.env` files are not loaded. Git integration still fetches a single self-contained Compose file. Absolute bind paths refer to the managed engine’s host. Deployments and imports use the exact project name and may adopt existing projects. `down` preserves named volumes; `forget` only deletes the saved definition. See [Stacks](docs/STACKS.md) for limits and supported arguments.

Git sync/deploy, resource sync plan/apply, container creation/replacement, Compose operations and image pulls return HTTP 202 with a persistent job ID. They continue after the browser disconnects. Open **Executions** to inspect progress/history, cancel work, pause the queue, configure 1–4 concurrent workers, and set a 1–120 minute execution timeout (default 30). Running jobs keep their original time limit.

Each job captures an encrypted snapshot of its input and connection credentials. Revoking/deleting an agent environment invalidates agent access, including accepted job snapshots. For direct connections, editing or forgetting a saved definition/environment does not modify or cancel an accepted job; cancel it explicitly in Executions. Git jobs additionally reject repository settings changed before or during fetch; deployments already underway may finish. A database-enforced lock rejects another pending/running job for the same Compose endpoint/project or image endpoint/reference. Container deployments lock the whole endpoint against another container deployment or direct lifecycle/removal action. Compose jobs, external Docker clients and endpoint aliases are outside that container lock scope.

Pending work resumes on startup. Work that was running when the server stopped becomes failed/interrupted and is never automatically replayed. Cancellation and timeout stop local work but cannot guarantee that an engine-side operation has stopped. Container replacement attempts bounded recovery on handled failures; shared data changes cannot be undone, and a process crash requires manual reconciliation. Inspect the engine before retrying. Run one server replica; a database advisory lock rejects a second dispatcher, but this is not a high-availability or exactly-once execution design. See [Jobs & Executions](docs/JOBS.md).

The default installation mounts the Docker socket and runs the application as root to access it. This grants host-level Docker control. Only connect engines you intend this workspace to administer. Remote Docker endpoints require HTTPS and client certificates; private keys are encrypted in PostgreSQL and never returned by environment APIs.

## Data and recovery

Persist **both** the PostgreSQL volume and the application `/data` volume. `/data/master.key` encrypts TLS credentials and Compose definitions. It also encrypts agent CA keys and existing job/Git secrets. Losing it makes these values unrecoverable. Keep `.secrets/db_password` with installation backups. Do not commit any of these files. Automated backup/restore is not yet implemented.

Job transitions and cancellation requests are recorded in the same database transaction as their state changes. Other audit storage is currently best-effort; this is not a tamper-evident compliance log. Failed authentication and rejected authorization attempts are not yet included. Retention, exports and exhaustive failure logging remain planned.

## Development

Use Go 1.26+, Node.js 24+, PostgreSQL 18, Git, and Docker CLI with Compose for stack operations.

```sh
export DATABASE_URL='postgres://USER:PASSWORD@localhost:5432/wemanageit?sslmode=disable'
go run ./cmd/server
```

In a second terminal:

```sh
cd web
npm ci
npm run dev
```

Vite proxies API requests to localhost:8080. For a production web build, run `npm run build` from `web`. On Windows sandboxes that block esbuild's parent-directory lookup, `npm run build -- --configLoader native` uses Node's configuration loader.

```sh
go test ./...
go vet ./...
# Include real PostgreSQL integration tests:
TEST_DATABASE_URL='postgres://USER:PASSWORD@localhost:5432/TEST_DB?sslmode=disable' go test ./...
```

Integration tests create and clean up an isolated schema. Use a dedicated test database with schema-creation permission. Never point tests at production. Linux CI also runs Go's race detector.

## Module layout

```text
cmd/server/                  Application entry point
internal/platform/           Database schema, encryption, HTTP helpers
internal/server/             Routing, request protection, integration tests
internal/modules/api/        OpenAPI contract, WebSocket RPC and execution subscriptions
internal/modules/auth/       Accounts, sessions, MFA, API keys, OIDC and directory sync
internal/modules/environments/  Connections and encrypted TLS credentials
internal/modules/containers/    Docker API, lifecycle, image pulls, logs
internal/modules/stacks/        Encrypted definitions and Compose execution
internal/modules/jobs/          Durable queue, workers, history, cancellation, resource leases, migrations
internal/modules/git/           Git accounts, repositories, isolated fetches, webhooks
internal/modules/gitops/        Resource syncs: TOML definitions, plans, ordered apply, JSON Schema
internal/modules/settings/      Workspace settings and activity history
web/src/modules/             Corresponding feature UI
web/src/components/          Shared accessible UI components
docs/                        Feature checklist, feature guides, API and verification
```

Modules register their own routes. Shared platform code does not know individual feature behavior. Docker operations use a bounded, negotiated version of the Engine HTTP API rather than exposing an unrestricted proxy.

## Move to GitLab

This directory is a standalone Git repository. Move the entire directory, including `.git`, to your preferred location, create a GitLab project, add its URL as the `origin` remote and push `main`. No remote, publication, or push is configured automatically. The pipeline in `.gitlab-ci.yml` tests every branch and releases images from the default branch; its runner must allow privileged Docker-in-Docker. See [Releases and images](docs/RELEASES.md).

## License

Copyright (c) 2026 WeManageIt contributors. Licensed under the GNU Affero General Public License, version 3 only (`AGPL-3.0-only`); see [LICENSE](LICENSE). If you run a modified version for users over a network, the AGPL requires offering those users its source code.

Original implementation; no Komodo or Portainer source was copied. Third-party dependencies, the bundled font and the scanners in the images retain their own licenses.

Shared variables and secrets are managed centrally under **Shared configuration** and reused in container environments, Compose and host-file builds. See [shared configuration documentation](docs/SHARED-CONFIGURATION.md).
