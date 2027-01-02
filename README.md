<div align="center">

<a href="https://wemanageit.dev"><img src="docs/readme/banner.svg" alt="WeManageIt. Infrastructure, together." width="880"></a>

<br><br>

<a href="https://wemanageit.dev"><img src="docs/readme/button-wemanageit.svg" alt="WeManageIt, Infrastructure Together: wemanageit.dev" height="54"></a>

<br><br>

[![Status: Stable, Actively Maintained](docs/readme/badge-status.svg)](#project)
[![License: AGPL-3.0](docs/readme/badge-license.svg)](LICENSE)
[![Price: Free, No Paid Tiers](docs/readme/badge-price.svg)](#project)

[![Go 1.26](docs/readme/badge-go.svg)](go.mod)
[![Web: React and TypeScript](docs/readme/badge-web.svg)](web)
[![Database: PostgreSQL 18](docs/readme/badge-database.svg)](compose.yaml)
[![Desktop: Rust and Slint](docs/readme/badge-desktop.svg)](desktop)

**[Live Demo](#live-demo)** · **[Quick Start](#quick-start)** · **[Apps](#wemanageit-apps)** · **[Features](#features)** · **[Documentation](#documentation)** · **[Contributing](CONTRIBUTING.md)** · **[Changelog](CHANGELOG.md)**

</div>

---

> [!WARNING]
> ### AI Disclaimer: AI Is Heavily Used In This Project
>
> WeManageIt is developed with heavy use of AI tools:
>
> - **Primarily:** Claude Code
> - **Minor Usage:** ChatGPT Codex and Google Gemini

WeManageIt runs your servers, containers, Compose stacks, clusters, automation, backups, security and monitoring from one self-hosted tool: one Core server, and outbound agents on the Linux and Windows hosts it manages. It is built with Go, React/TypeScript and PostgreSQL, licensed AGPL-3.0, and has no paid feature tiers. It aims to replace Komodo and Portainer; what is implemented, what remains and what is not planned is tracked in the [feature checklist](docs/FEATURE-CHECKLIST.md).

## Live Demo

<div align="center">

<a href="https://demo.wemanageit.dev"><img src="docs/readme/demo.svg" alt="Live demo: try WeManageIt in your browser at demo.wemanageit.dev" width="880"></a>

**No Sign-In** · **Sample Data** · **Read-Only** · **Starts Afresh Every 6 Hours**

</div>

The [live demo](https://demo.wemanageit.dev) runs an invented online shop on five servers, with its Stacks, monitors, incidents, backups and costs. Look around freely: nothing you click can change it. New here? Choose **Take The Tour** at the top. To host a demo of your own, see [Running a public demo](docs/DEMO.md).

## Project

| | |
|---|---|
| **Maintained By** | The WeManageIt project and its [contributors](CONTRIBUTING.md) |
| **Status** | Stable and actively maintained: fixes and new features are released continuously, each as a signed, versioned release. |
| **Website** | [wemanageit.dev](https://wemanageit.dev), with the [documentation](https://www.wemanageit.dev/docs) of the latest release |
| **Releases** | [Changelog](CHANGELOG.md) · [How Releases Work](docs/RELEASES.md) |
| **Contributing** | [Contribution guide](CONTRIBUTING.md): changes go to the `staging` branch, which merges into `main` once it is stable. |
| **Security** | Report a vulnerability as a [confidential issue](SECURITY.md). Past reviews are in [docs/security](docs/security/README.md). |
| **License** | [AGPL-3.0-only](LICENSE), with every feature included |

## At A Glance

| Feature Modules | API Operations | Guides | Workspace Areas | Standalone Apps | Image Platforms |
|:---:|:---:|:---:|:---:|:---:|:---:|
| **110+** | **4,200+** | **210+** | **21** | **4** | **amd64, arm64** |

```mermaid
flowchart LR
    people["Browser, Desktop App,<br>wmi CLI and API Clients"] -->|HTTPS| core
    subgraph install["Your WeManageIt Installation"]
        core["Core<br>Web App and API"]
        db[("PostgreSQL")]
        workers["Runner and Workers<br>Scripts, Flows, Builds"]
        core --- db
        core --- workers
    end
    agent1["Agent<br>on a Host"] -->|"Outbound, Mutual TLS"| core
    agent2["Agent<br>on a Host"] -->|"Outbound, Mutual TLS"| core
    agent1 --- engines1["Docker, Compose,<br>Swarm, Podman"]
    agent2 --- engines2["Files, Backups,<br>Metrics, Scans"]
    core -->|API| platforms["Kubernetes, Proxmox,<br>Registries, Git"]
```

## WeManageIt Apps

WeManageIt also comes as four standalone apps. Each is an edition of the same Core: one binary and one database schema, released with the same version and the same signed manifest. Start with one app, and move up to the full WeManageIt on the same database without losing data. See [Editions](docs/EDITIONS.md).

| App | What It Does | Image | Start It | Guide |
|---|---|---|---|---|
| **WeManageIt** | Everything | `server` | `sh scripts/start.sh` | [Quick Start](#quick-start) |
| **WeMonitorIt** | Uptime monitors, status pages and vantage points | `wemonitorit` | `docker compose -f compose.status.yaml up -d` | [Installing WeMonitorIt](docs/WEMONITORIT.md) |
| **WeObserveIt** | Metrics, logs and traces, with dashboards, alert rules and external data sources | `weobserveit` | `docker compose -f compose.observe.yaml up -d` | [Installing WeObserveIt](docs/WEOBSERVEIT.md) |
| **WeSecureIt** | Vulnerability scans of servers, containers and registries, the software inventory and remediation | `wesecureit` | `docker compose -f compose.vulnerabilities.yaml up -d` | [Installing WeSecureIt](docs/WESECUREIT.md) |
| **WeRecoverIt** | Backup policies, repositories and restores of your servers' data | `werecoverit` | `docker compose -f compose.backup.yaml up -d` | [Installing WeRecoverIt](docs/WERECOVERIT.md) |

Every app includes sign-in, users and security, the audit trail, settings, executions with Procedures and Schedules, alerts and notification channels, upgrades and the API. Each guide has the app's full installation steps.

## Quick Start

Requires Git, Docker Engine and the Docker Compose plugin, or Docker Desktop using Linux containers. Get WeManageIt from its [public GitHub repository](https://github.com/WeHostIt-org/WeManageIt):

```sh
git clone https://github.com/WeHostIt-org/WeManageIt.git
cd WeManageIt
```

Name the registry the images are in, in a `.env` file beside `compose.yaml`. This one is public and needs no login:

```sh
echo 'WMI_REGISTRY=registry.wehostit.org/wehostit_staff/wemanageit' >> .env
```

In Windows PowerShell, use `Add-Content .env 'WMI_REGISTRY=registry.wehostit.org/wehostit_staff/wemanageit'` instead.

When the image names in your registry start with a prefix (`<registry>/wemanageit-server` instead of `<registry>/server`), also set `WMI_IMAGE_PREFIX`, here to `wemanageit-`.

Only this machine can open WeManageIt then. Add `WMI_BIND=` and this host's address (or `0.0.0.0` for all of them) to let other machines and agents in.

Linux / macOS:

```sh
sh scripts/start.sh
```

Windows PowerShell:

```powershell
.\scripts\start.ps1
```

The script generates a random database password locally (`.secrets/db_password`), pulls the images and starts Core, PostgreSQL and the runner (which runs scripts that need no Server; see [Workers](docs/WORKERS.md#the-bundled-runner)) from `compose.yaml`. Open **https://localhost:9387** (`http://` redirects there; Core listens on port 8080 inside the container). Get the first-run setup token from `docker compose logs app`, create your administrator account, then connect a server with **Add Environment**. Core does not touch this host's own Docker engine unless you add `COMPOSE_FILE=compose.yaml:compose.docker.yaml` to `.env`, which is as much as root on this host; `unix:///var/run/docker.sock` is its address then. The setup token changes on restart until setup is complete.

Every connection is encrypted by default: Core serves HTTPS with a certificate from its own authority (trust it once per device from **Settings → Security → HTTPS Certificate**, add the names you use with `TLS_HOSTNAMES`, or get one from Let's Encrypt with `TLS_ACME_DOMAINS` or one switch in Settings), agents connect over mutual TLS, and Compose connects Core to PostgreSQL through a Unix socket. **Settings → Security → Encryption** shows each connection and flags anything that is not encrypted. Behind an HTTPS reverse proxy, point the proxy at `https://` on Core's port, or set `TLS=off` and `SECURE_COOKIES=true`. See [TLS and encryption](docs/TLS.md). Publishing ports, mounting storage, and the initial database connection are installation concerns; supported day-to-day settings are in the UI.

Core runs as the unprivileged `wmi` user (uid 10001) and joins the Docker socket's group by itself (set `DOCKER_GID` when that fails, for example with a socket proxy). Process sandboxes for Actions, app builds and plugins need user namespaces; `compose.yaml` explains the three `security_opt` lines that allow them.

To manage other Docker hosts, run an agent on each with `compose.agent.yaml` and an onboarding key from **Servers** (see [Agent setup](docs/AGENT-SETUP.md)). Docker Swarm, Kubernetes (Helm or plain manifests) and AWS Fargate deployments of Core are in [Deploying Core](docs/DEPLOYMENT.md), and installing Core without containers on Linux, Windows or macOS is in [Native installation](docs/NATIVE.md). Several Cores can share one database for [high availability](docs/HIGH-AVAILABILITY.md).

### Upgrade

`compose.yaml` runs `server:latest` from the registry in `WMI_REGISTRY` (with `WMI_IMAGE_PREFIX` before the name, when set), and `compose.agent.yaml` the matching `agent:latest`. On `:latest`, and with `compose.docker.yaml`, administrators see **Update available** in the header and upgrade Core, then agents, from **Settings → Updates & Platform → Versions**: Core backs up its database first, replaces itself with the signed image and puts the old container back if the new one does not become healthy. To upgrade by hand, back up the database, then run `docker compose pull app && docker compose up -d app`; to pin a version, set `WMI_TAG=1.4.0` in `.env`. Upgrade Core before agents. See [Upgrades](docs/UPGRADES.md).

### Install It As An App

Served over HTTPS (or on localhost), WeManageIt can be installed as an app from the browser: **Install app** in Chrome or Edge, **Add to Home Screen** on iOS and Android. It opens in its own window with the same desktop and mobile layouts and the same sign-in. A service worker (`/sw.js`) keeps the page, scripts, styles and icons so the app starts even when Core cannot be reached, and then says so; it never stores API responses, sign-in pages, agent, webhook or app traffic, so nothing a signed-in person sees is kept on the device, and signing out still ends the session. The manifest is `/manifest.webmanifest`; each edition answers it and `/icons/` with its own name and icons ([Editions](docs/EDITIONS.md#in-the-web-app)). `web/scripts/icons.mjs` renders every size from the two drawings of each product in `web/public/icons/`. A device that installed the app before keeps its old icon until the browser refreshes it, or until you install the app again.

### Released Images

GitLab CI publishes versioned images of the server, the agent, the runner and each standalone app (`<registry>/<project>/server:<version>`, `…/agent:<version>`, `…/wemonitorit:<version>` and so on, for amd64 and arm64), signed with cosign, and a GitLab release with a changelog whenever a change to shipped code reaches the default branch. Each release also updates [CHANGELOG.md](CHANGELOG.md). Versions follow semantic versioning. CI also packs native server archives for Linux, Windows and macOS, and WeManageIt Desktop's installers. See [Releases and images](docs/RELEASES.md).

## Features

The workspace button in the header opens every workspace you may use. A link to something that lives in another workspace opens where you are, with a way to move there ([Header and workspace switcher](docs/WORKSPACE-SWITCHER.md)). Settings and your account stay global, and **Ctrl+K** searches everything you may open. Open an area below for what it includes.

<details>
<summary><b>Everywhere</b>: The Wiki, search and settings, on every page</summary>

- Wiki: the book button beside the notifications bell opens this documentation inside the app, built from `docs/` with each release: a card for each section, full-text search, page outlines and links between pages, and the page about where you are one click away. Notes for the people building WeManageIt (the feature checklist, verification log, design plans and SAST triage) stay in the repository.
- Search everything: one index of servers, containers, stacks and their services, workspace items, websites, monitors, people, plugins and settings, plus the audit trail, alerts, incidents, execution output and logs, with a query language, saved searches and commands. Every result is limited to what you may open. See [Search](docs/SEARCH.md).
- Settings in ten categories (General, Your Account, People & Access, Security, Notifications, Flows, Observability, Search, Updates & Platform, and About), each with its own link, a filter that finds any setting, and links to the settings that live on other pages; reading preferences, dark and high-contrast themes.

</details>

<details>
<summary><b>Dashboard</b>: Dashboards you build from widgets</summary>

- Dashboards: your own grids of widgets (servers, alerts, monitors, approvals, notes, bookmarks, clocks, observability panels and more), dragged and resized on a snapping grid with a layout for each screen width, and fully usable from the keyboard. Every widget reads its data as you, so it shows only what you may see. See [Dashboards](docs/DASHBOARDS.md).

</details>

<details>
<summary><b>Overview</b>: What needs attention, the Start page, activity, alerts and cost</summary>

- **Overview**: counts of environments, workloads and backups, and one queue of what needs attention, critical first. **Search** is the full search page. **Activity** is the history of configuration changes and recorded engine and Compose operations; **Service Logs** are Core's and its workers' searchable logs; **Alerts** lists open and past alerts.
- Start page: a launcher of your apps and links with live widgets, also as a wall screen, and a first-run checklist and tours. See [Start page](docs/START-PAGE.md) and [Onboarding](docs/ONBOARDING.md).
- Cost: what Servers, Stacks, providers, tags and Environments cost, from provider plugins and manual costs, with a forecast, a 13-month trend, budgets that alert through Alerters, and each Server's cost split over its Stacks by what they use. See [Cost](docs/COST.md).
- Resource organization: tags, descriptions and quick links on every resource, server-side paging and sorting for large installations, and dark and high-contrast themes. See [Resource organization](docs/RESOURCES.md).

</details>

<details>
<summary><b>Infrastructure</b>: Servers, Windows computers, containers, stacks, Swarm, Kubernetes, Proxmox, cloud and databases</summary>

- Infrastructure Overview: every Server with live CPU, memory and disk against its thresholds (sampled every 10 seconds while the page is open), agent state, and what needs attention across servers, containers, stacks, Swarms, image updates and deployments. See [Monitoring](docs/MONITORING.md#infrastructure-overview).
- Inventory, Service Map and Hardware: one inventory of every asset WeManageIt knows (servers, clusters, Proxmox guests, stacks, containers, volumes, websites, endpoints, certificates, backups, monitors, automation items, plugin assets and assets added by hand), with typed relationships, owners, projects, criticality and stage, change history, the impact of a disruptive action before you confirm it, a service map, hardware lifecycle and warranties, and Backstage catalog import. Inventory replaces the former Resources page. See [Inventory and service map](docs/INVENTORY.md).
- Environment creation/editing/removal, tags, local socket and remote mutual-TLS Docker connections.
- Multi-server management: outbound agents, reusable onboarding keys, per-host certificates with automatic renewal/revocation, online status, tags and remote container/Compose execution. See [Agent setup](docs/AGENT-SETUP.md).
- Connection methods: standard and asynchronous (Edge Async) agents with check-in snapshots and wake-on-demand, Kubernetes clusters connected by token, kubeconfig import or an in-cluster read-only agent, and a cluster overview. See [Connection methods](docs/CONNECTIONS.md) and [Kubernetes](docs/KUBERNETES.md).
- Engine health and inventory, searchable container list and state filters.
- Host/server monitoring: CPU, memory and disk usage from agent-managed servers on a configurable interval, multi-server history charts with configurable retention, and per-server warning/critical thresholds with an alert log. See [Monitoring](docs/MONITORING.md).
- Host management: hostname, OS/kernel, CPU/RAM, engine version, storage/logging drivers, root directory and plugins for every engine; opt-in, administrator-only filesystem browsing/downloads, PCI devices and physical disks on agent-managed servers. See [Hosts](docs/HOSTS.md). A Files tab uploads, edits, renames and deletes files through the agent (behind Allow File Changes) or over SFTP for servers without one. See [Files](docs/FILES.md). File shares give chosen people, and groups, access to a folder, disk or Docker volume on a server through the File Share page, with levels, expiry, address limits, quotas and Activity. See [File sharing](docs/FILE-SHARING.md). Agent-managed hosts also report uptime and whether they need a restart.
- Proxmox VE: clusters' health, nodes, virtual machines, LXC containers and storage polled in the background with a scoped API token; Guests started, stopped, migrated, snapshotted, backed up and restored, and updated with approvals, maintenance windows and health checks; alerts for nodes, quorum and storage. See [Proxmox](docs/PROXMOX.md).
- Queued container creation and edit/redeploy: image pull/start options, restart policy, TCP/UDP ports, named/bind mounts, one network, environment, labels and command arguments; preserved advanced settings, stopped backups and bounded recovery. See [Container deployments](docs/CONTAINERS.md).
- Start, stop, restart, pause/unpause, and guarded removal without deleting volumes.
- Public image pulls; searchable container and Compose service logs (tail, time range, stream, substring or regular expression); inspection with masked environment values; configurable roles for logs and inspection. See [Logs and inspection](docs/LOGS.md).
- One-off commands in containers as executions, additional `docker run` options (limits, capabilities, devices, health checks, logging and more), and deployments from saved image builds. See [Container deployments](docs/CONTAINERS.md).
- Compose stack management: encrypted multi-file definitions/uploads, host files, stack `.env`, shared variables/secrets, validated CLI options, service views/health exclusions, individual service operations and existing-project import. See [Stacks](docs/STACKS.md).
- Git Stacks: a saved Git repository as a Compose Stack's source, with a branch or pinned commit, a run directory and several Compose files, env files written for each deploy, pre-pull, pre-build and destroy-before-deploy steps, automatic image updates, Git polling with automatic deploys, and per-Stack GitHub or GitLab webhooks. **Convert to Git Stack** turns an existing Git repository deployment into one. See [Git Stacks](docs/STACKS.md#git-stacks).
- Move a Compose stack, Git deployment or standalone container to another server with its configuration and data: stop, recreate, copy volumes and bind mounts, start, health check, with rollback. See [Moves](docs/MOVES.md).
- Docker image management: per-environment image inventory with usage, sizes and dangling images, layers and inspection, removal and untagging, pruning as executions, and on-demand registry checks for newer images. See [Images](docs/IMAGES.md).
- [Update proposals](docs/UPDATE-PROPOSALS.md): newer image versions as merge or pull requests in GitLab, GitHub, Gitea and Forgejo, or as changes to review for Stacks and containers, with known vulnerabilities before and after, freeze windows and rollback
- [Network Inventory](docs/NETWORK-INVENTORY.md): prefixes and addresses with the next free one, VLANs, sites, racks, devices, cables and a map, compared with what agents see and with your DNS records
- [Devices](docs/DEVICES.md): servers and workstations with their inventory, policies, patch runs in groups and warranties, and remote assistance on Linux that the person at the device agrees to
- [Windows computers](docs/WINDOWS.md): Windows 10, 11 and Windows Server 2019, 2022 and 2025 through an agent that runs as a Windows service: updates, services, tasks, event logs, PowerShell, files, Remote Desktop, backups, Windows Firewall, a security baseline, server roles and Docker
- [Supply Chain](docs/SUPPLY-CHAIN.md): search for a component across everything that runs, component lists from build pipelines, image signatures and build provenance with deployment rules, licence rules, VEX statements and base images that no longer get updates
- App catalog: self-hosted apps installed as Stacks, with their domain, monitor, backup policy and Start page tile set up and kept in order. See [App catalog](docs/APP-CATALOG.md).
- Databases: PostgreSQL, Valkey and Redis servers live, with sessions, locks, slow statements and memory, read only. See [Databases](docs/DATABASES.md).
- Cloud: Hetzner Cloud, DigitalOcean and OVHcloud accounts next to the Servers WeManageIt manages: creating, resizing and snapshotting servers, pools that scale within spending caps, costs, and a kill switch. See [Cloud](docs/CLOUD.md).
- Readiness and right-sizing: a production scorecard for each service, and advice on memory and CPU limits from what containers really use. See [Readiness](docs/READINESS.md) and [Rightsizing](docs/RIGHT-SIZING.md).
- Image updates: a scheduled check (on by default) of the images containers run against their registries, a notification webhook, automatic container and Compose stack redeploys with excluded services, update now and a Procedure step. See [Image updates](docs/IMAGE-UPDATES.md).
- Docker volumes: list with the containers using them and sizes, inspect, create (driver options such as NFS, labels), remove and prune volumes, attach them to containers, and browse their files when host management is on. See [Volumes](docs/VOLUMES.md).
- Docker networks: list, inspect, create (driver, subnets, options, labels), remove and prune networks, and connect or disconnect containers with aliases and fixed addresses. See [Networks](docs/NETWORKS.md).
- Docker Swarm: connect several Swarms through one or more manager servers each, with failover between them; health (nodes, manager quorum, services below their desired tasks) with alerts; nodes with availability, role and labels, and join commands; services with placement, resources and rollout policies, scaling, restarts and rollbacks, tasks across services, and searchable service logs; stacks deployed with `docker stack deploy` (including through agents) with encrypted variables, and containers deployed as services; configs and secrets with labels and template drivers, attached to services as files and rotated onto the services that use them; overlay networks and CSI cluster volumes. See [Docker Swarm](docs/SWARM.md).
- Podman engines through their Docker-compatible API (see [Podman](docs/PODMAN.md)), and Azure Container Instances container groups (see [Azure containers](docs/AZURE-CONTAINERS.md)).
- Fleets: environment groups by stage, customer, site or business unit and Edge groups of agent-managed servers, with group-wide access; fleet deployments that render one Compose definition per environment with group and device variables, inline or from Git with automatic reconciliation; Edge jobs run across servers on demand or on a schedule; governance policies for registries, Docker and Kubernetes setup with enforcement, drift detection and remediation. See [Fleets](docs/FLEETS.md).
- Application templates: built-in, community (Portainer-format lists) and custom templates for Compose stacks and Kubernetes manifests, with typed parameters substituted safely inside YAML values and predefined values people cannot see or change; published catalogs for self-service deployment by operators of a group's environments, within policy guardrails and optional approval. See [Application templates](docs/TEMPLATES.md).
- Browser terminals: persistent, shareable host shells on agent-managed servers and shells in containers or stack services, with scrollback on reconnect, a default shell, idle timeout, global switches, API command execution and `wmi ssh`/`wmi exec`. See [Terminals](docs/TERMINALS.md).

</details>

<details>
<summary><b>Automation</b>: Scripts, Flows, Procedures, schedules, apps, CI pipelines, builds and GitOps</summary>

- Persistent Jobs & Executions: queued Compose operations and image pulls, encrypted live output, history, cancellation, resource locks, restart recovery, and browser-managed worker settings. See [Jobs & Executions](docs/JOBS.md).
- Actions (shown as **Scripts** in the sidebar): TypeScript automation run with Deno through Jobs & Executions, a browser editor with autocomplete and inline API docs, an API client authenticated per run without embedded keys, command execution with captured output, and cancellation. See [Actions](docs/ACTIONS.md).
- Action runtimes: scripts in Bun, Node.js, Python, Go, Rust, PHP, C#, Java, Ruby, R, Bash, POSIX Shell, Perl, Lua, PowerShell and Nushell, DuckDB SQL, Ansible playbooks, Chromium browser automation and any container image, run in short-lived containers on a chosen server; SQL on Core against PostgreSQL, MySQL, SQL Server, Oracle, BigQuery and Snowflake with connections from shared secrets. See [Actions](docs/ACTIONS.md#runtimes).
- Action inputs and results: inputs read from each language's `main` function and customised into generated forms with validation, pickers and secret values; one shared draft per Action with test runs, comparison, deploy messages and version history; rich results (tables, HTML, Markdown, images, files); Actions as Procedure steps and a synchronous call endpoint. See [Actions](docs/ACTIONS.md#inputs-and-main-functions).
- Action dependencies: packages read from each language's imports (pip, npm, Bun, Composer, Bundler, Go modules, Cargo, NuGet, PowerShell Gallery, CRAN, Galaxy and Deno), locked with each installer's own lockfile on deploy, installed into per-server cache volumes shared through S3, workspace dependency sets, private registries with credentials from shared secrets, imports of other Actions in the workspace, uploaded codebases, and `wmi actions metadata` and `push` for local development. See [Actions](docs/ACTIONS.md#dependencies).
- Script isolation: process sandboxes (bubblewrap namespaces with Deno permissions) on Core and Linux workers, and hardened container sandboxes (no capabilities, optional read-only root, gVisor or another runtime, resource limits), with network off or a Deno host allowlist, extra readable and writable paths, an instance default and an optional requirement. See [Script isolation](docs/SCRIPT-ISOLATION.md).
- Flows: visual workflows in the OpenFlow format, with steps in any Action runtime, Actions and subflows, for and while loops, conditional and parallel branches, inputs from expressions over earlier results, retries, timeouts, caching, sleeps, mocks for tests, early return and failure handlers. The editor groups, notes, duplicates and moves steps, and runs show each step's state. Schedules and webhooks start Flows. See [Flows](docs/FLOWS.md).
- Durable workflows as code: TypeScript and Python Actions that import the workflow helpers run tasks, Actions and Flows, in parallel or in turn, and sleep without holding a worker. Runs replay from recorded results, and their calls show as a live diagram. See [Durable workflows](docs/ACTIONS.md#durable-workflows).
- Approvals: workflows and Flows wait, holding no worker, for an approval with a form, limited to signed-in members, workspace groups or anyone but the starter, answered in the app, an approval page or a resume link. See [Approvals](docs/APPROVALS.md).
- Procedures and Schedules of Procedures, Flows and Actions: a visual frequency builder, one-time runs, arguments per Schedule, a primary Schedule per item, checks that skip or poll for new items, error and recovery handlers, and a timeline of past and upcoming runs. See [Procedures](docs/PROCEDURES.md) and [Schedules](docs/SCHEDULES.md).
- Runbooks: step-by-step checklists people work through (instructions, checks, recorded answers and steps that run an Action, Procedure or Flow), with every run kept with who did each step. See [Runbooks](docs/RUNBOOKS.md).
- Change Calendar: every change WeManageIt made or plans to make, next to freeze windows that block a change, hold it for an Approval or let it through with a warning, and audited emergency overrides. See [Change Calendar](docs/CHANGE-CALENDAR.md).
- HTTP routes and webhooks: your own methods and paths that run Actions and Flows asynchronously, synchronously or as streams, with preprocessors, signatures and scoped webhook tokens; static sites; webhook endpoints for each Action and Flow; and server-sent events of any execution. See [HTTP routes](docs/HTTP-ROUTES.md).
- Event triggers: email (a built-in SMTP receiver or IMAP), WebSockets, PostgreSQL logical replication, MQTT, Kafka, NATS, AMQP/RabbitMQ, AWS SQS, Google Pub/Sub, Azure Event Grid, Nextcloud, Google Drive and Google Calendar start Actions and Flows, acknowledging events once their runs are queued. See [Triggers](docs/TRIGGERS.md).
- Apps: internal applications with React, Svelte or TypeScript frontends edited in the browser or developed locally with hot reload, typed backends that run on your workers, permitted database tables, previews and deploys built on Core, and a sandbox that keeps app code away from the viewer's session. See [Apps](docs/APPS.md).
- Connection resources: typed databases, buckets and APIs of an automation workspace that Actions, Flows and apps use by name, with custom types in JSON Schema, secrets sealed per workspace and hidden in run output. See [Connection resources](docs/AUTOMATION-RESOURCES.md).
- Workspace storage: large files for runs, flows and apps in Amazon S3, R2, MinIO, Azure Blob Storage or Google Cloud Storage, passed on as file references and tracked with the runs that wrote and read them. See [Workspace storage](docs/AUTOMATION-STORAGE.md).
- Data tables: each workspace's PostgreSQL tables, queried from runs with parameterized SQL and explored, edited and changed in Database Studio, with each table's reads and writes recorded. See [Data tables](docs/AUTOMATION-DATA-TABLES.md).
- Pipelines: SQL models in a folder built into the data tables in dependency order, with data tests and contracts before publishing, versions with rollback, SCD2, partitions and backfills, column lineage, freshness with automatic refresh, and a semantic layer of measures. See [Pipelines](docs/AUTOMATION-PIPELINES.md).
- Workers: tagged worker groups of outbound `wmi-worker` processes on Linux, macOS or Windows that run Actions and Flow steps natively, with initialization and periodic scripts, dedicated groups and autoscaling through an Action; SSH hosts; priorities and debounce; peak memory, progress, resolution, output search, retention and public run links in run history; and searchable service logs. See [Workers](docs/WORKERS.md) and [Jobs & Executions](docs/JOBS.md#run-history).
- Automation workspaces: Actions, Flows, Procedures and Schedules organized into workspaces with members and invitations, folders with shared owners, a catalog with tags and filters, content search across scripts and definitions, a trash with restore and retention, and live co-editing of Actions. See [Workspaces](docs/WORKSPACES.md).
- Delivery: versions of every deployment with diffs and redeploys, variable history, Git sync of workspace definitions in both directions (with GitHub App and managed GitLab project tokens), forks with conflict detection, reviewed and tested promotion between workspaces and instances with drift checks and execution identity, production protection with bypass users, CI tests, and `wmi init|lint|sync|versions|promote`, a Python client, a VS Code extension and an MCP server for AI tools. See [Delivery](docs/DELIVERY.md) and [MCP](docs/MCP.md).
- Image builds: Docker images from Git (branch or pinned commit), a Dockerfile written in the UI or a context on a server, with Buildx or `docker build`, build arguments, write-only secrets, labels, flags, pre-build commands, tag templates and registry pushes; run manually, from Procedures or by Git webhooks that cancel superseded builds. See [Image builds](docs/BUILDS.md).
- Builders: run builds and checkouts on a pool of servers, spread by load, or on temporary AWS EC2 instances (on-demand or Spot) that are terminated after each run. See [Builders](docs/BUILDERS.md).
- Checkouts: Git repositories kept on agent-managed servers, with on-clone and on-pull scripts, saved and ad-hoc commands and Procedure steps; Core fetches each commit so servers need neither Git nor credentials. See [Checkouts](docs/CHECKOUTS.md).
- AI Sessions, the Agent Library and the Component Catalog: scripts, Flows and apps written with AI beside a live preview, saved agents with versions, and ready-made parts to start from. See [AI Sessions](docs/AI-SESSIONS.md), [Agent Library](docs/AGENT-LIBRARY.md) and [Component Catalog](docs/COMPONENT-CATALOG.md).
- CI Pipelines: the pipelines of every connected GitLab, GitHub, Gitea and Forgejo project in one live view, to retry, cancel and approve. See [CI Pipelines](docs/CI-PIPELINES.md).
- Recent Changes and Delivery Metrics: what changed, where and by whom, and how often and how well you deploy. See [Recent Changes](docs/CHANGE-TIMELINE.md) and [Delivery Metrics](docs/DELIVERY-METRICS.md).
- Resource syncs (declarative configuration / GitOps): repositories, Compose stacks and container deployments defined in TOML in Git, a reviewed plan with per-resource diffs, ordered cross-server apply using `after`, source repositories synced before dependent stacks, deploy-on-change, ownership and optional pruning, TOML export and a JSON Schema for editors. See [Resource syncs](docs/GITOPS.md).
- GitOps automation: polling Git repositories and Resource Syncs for new commits, scheduled reconciliation that corrects drift, optional automatic apply, change windows that also hold webhook deployments, and Git-only locks on managed stacks, containers and repositories. See [GitOps automation](docs/GITOPS-AUTOMATION.md).

</details>

<details>
<summary><b>Backup &amp; Recovery</b>: Encrypted restic backups, database snapshots, recovery plans and drills</summary>

- Backup policies: servers' files, Docker volumes (including volumes added later) and streamed database dumps backed up by the agent with restic. Snapshots are deduplicated, incremental and encrypted on the server, restorable with restic alone. Policies have hooks, exclusions, write-only variables with redaction, prioritized repositories with per-repository results, and cron schedules through Procedures. See [Backup policies](docs/BACKUP-POLICIES.md). Deploying and administering backups with systemd, Compose or Helm, from the UI, API or CLI: [Backup administration](docs/BACKUP-ADMINISTRATION.md).
- Database backups: scheduled gzip SQL snapshots of Core's database with retention, a default daily Procedure, downloads, a Procedure step, and CLI backup, restore and copy. See [Backups](docs/BACKUPS.md) and the tested [disaster-recovery runbook](docs/DISASTER-RECOVERY.md).
- Recovery: how ready each service is to come back after a failure, targets for it, plans that bring it back step by step, and drills that prove them. See [Recovery](docs/RECOVERY.md).
- Kubernetes volume snapshots, restore drills and restores: [Kubernetes volume protection](docs/KUBERNETES-PROTECTION.md). Proxmox Backup Server is an official plugin: [Proxmox Backup Server](docs/PBS.md).

</details>

<details>
<summary><b>Security &amp; Access</b>: Sign-in, permissions, tenants, firewall, vulnerabilities, detections, compliance and secrets</summary>

- **Security** (also **Account & Security** in the account menu): your own sign-in: authenticator app, passkeys, recovery codes, linked login methods, local password, API keys and signed-in sessions.
- Vulnerabilities: CycloneDX SBOMs of every image (by image ID and platform) and of agent servers' packages, matched with Trivy against advisory data with distribution backports. Findings carry aliases, evidence and history, uncertainty flags and disputes, with automatic scans when images change, offline database uploads and SBOM import/export (CycloneDX and SPDX). Priorities combine CVSS, CISA KEV, EPSS, exposure and server criticality, with their rationale. Findings have owners, due dates and workflow states, and risk acceptances, suppressions and gate exceptions with approval and automatic re-evaluation. Deployment and build gates and reviewed remediation plans complete it. Reviewed plans run in maintenance windows with backup gates, canary batches, health checks, rollback and verification by rescanning; compensating mitigations record their residual risk. Reports go out through the UI, API, CLI and Alerters, with optional reviewed AI drafts, server-scoped access and retention. See [Vulnerabilities](docs/VULNERABILITIES.md).
- Software inventory: every package found by scans, on each Server's and Stack's **Software** tab and across the fleet on the **Software** page, searchable by name, version, ecosystem and license, with CycloneDX and SPDX exports. See [Software inventory](docs/VULNERABILITIES.md#software-inventory).
- Supply chain and Deploy Policies: component lists, signatures, provenance and licences of what runs, and rules that warn, ask or block before a deployment. See [Supply Chain](docs/SUPPLY-CHAIN.md) and [Deploy Policies](docs/DEPLOY-POLICIES.md).
- Firewall: the host firewall of every Server, blocked addresses, attacks and exposed ports in one place, and rule sets that are previewed, confirmed and rolled back by themselves when a change cuts a Server off. See [Firewall](docs/FIREWALL.md) and [CrowdSec](docs/CROWDSEC.md).
- Detections, Hunt and Cases: rules over security events, sign-ins, file changes and logs, searches for what no rule asks yet, and investigations with a timeline. See [Detections](docs/DETECTIONS.md), [Hunt](docs/HUNTING.md) and [Cases](docs/CASES.md).
- File Integrity and Assessments: what changed on your Servers, and how they are set up against hardening packs, with a score and a trend. See [File Integrity](docs/FILE-INTEGRITY.md) and [Assessments](docs/ASSESSMENTS.md).
- Secrets: every password, key and token WeManageIt keeps or refers to, what uses it, what is old or about to expire, and a scanner for secrets that end up in logs. See [Secrets](docs/SECRETS.md) and [Secret Scanning](docs/SECRET-SCANNING.md).
- Tenants: several customers or teams on one installation, each with its own people, sign-in, roles, limits, branding and audit trail. Off until you turn it on. See [Tenants](docs/TENANTS.md).
- Kill Switches: stop AI, automations and agent jobs, one by one or all at once. See [Kill Switches](docs/KILL-SWITCHES.md).
- Fail2ban: each agent-managed Server's jails, banned addresses and ban history, **Ban** and **Unban** on one Server or across the fleet, and alerts when bans spike or a protected address is banned. See [Fail2ban](docs/FAIL2BAN.md).
- Teleport (optional): Server terminals through Teleport's proxy as the signed-in person's own Teleport user, Teleport nodes, sessions and recordings on Servers, access requests answered in Approvals, and Teleport's audit log in Audit and Observe. See [Teleport](docs/TELEPORT.md).
- Compliance and drift: servers, containers, clusters and TLS endpoints scored against hardening benchmarks (with Lynis, OpenSCAP and kube-bench through agents) and policies written in CEL; configuration drift detection; admission policies that warn, require approval or block a change; waivers with owners and expiry dates; reviewed remediation plans; and reports for auditors. See [Compliance and drift](docs/COMPLIANCE.md).
- Authentication: local accounts, OAuth/OIDC, SAML 2.0, LDAP/Active Directory with scheduled synchronization, SCIM 2.0 provisioning of accounts and groups, TOTP/passkey second factors, linked identities, API keys and registration approval. See [Authentication setup](docs/AUTHENTICATION.md). Other programs can sign people in with WeManageIt: [Connected Apps](docs/CONNECTED-APPS.md).
- One-time protected setup, local login/logout, 12-hour sessions, password changes and session revocation.
- Administrators, operators, viewers; UI-based user creation and server-enforced role checks.
- Permissions and roles (**Identity & Access → Groups & Permissions**): groups with provenance, managers and instance roles, per-resource, type-wide and name-pattern permissions (read, execute, write, plus logs, inspect, terminal, attach and processes), Everyone defaults, an optional resource mode with transparent reads, feature rights with separation of duties, reusable role templates, super administrators and DevOps; workspace developer and operator roles with folder and item permissions; service accounts with key rotation, trusted JWT issuers and GitHub Actions and GitLab CI token exchange. See [Permissions](docs/PERMISSIONS.md).
- Audit trail: every API operation recorded before it runs, sensitive reads, failed sign-ins and refused requests, configuration changes with before and after values, a tamper-evident hash chain, filters and exports, and forwarding to syslog (RFC 5424, CEF) and SIEM collectors (JSON lines, Splunk HEC). See [Audit trail](docs/AUDIT.md).
- Security reviews and their fixes are recorded in [docs/security](docs/security/README.md).

</details>

<details>
<summary><b>Integrations</b>: Plugins, add-ons, the API, the CLI, registries and Git</summary>

- Plugins and the Marketplace: integrations that add their own Integrations page, such as the official Pangolin, Mailcow, Cloudflare and Proxmox Backup Server plugins from the wemanageit-plugins repository, installed after a review from the official catalog, other signed catalogs or uploaded bundles, with handlers sandboxed to the hosts they declare. Plugins can take part in Core itself: automation workspaces, approvals, search, Inventory, compliance, notifications and Work, and a plugin of a whole product can have a workspace of its own. See [Plugins](docs/PLUGINS.md).
- Core add-ons: optional services WeManageIt deploys and uses itself, listed apart from plugins in the Marketplace: VictoriaMetrics, VictoriaLogs, VictoriaTraces, Jaeger, Alloy Gateway, Pyroscope and Alloy Profiler for Observe; ntfy and Apprise API for Alerters and on-call; OpenBao for secrets read by `bao://` reference; step-ca for agent certificates and SSH Logins; and Garage, PgBouncer, guacd, Ollama, CrowdSec, Meilisearch, Suricata, Zeek, a page renderer and a private container registry. Each is pinned by digest and shows its footprint, its status and the Core features that use it. The Valkey add-on is retired, since Valkey is built into Core. See [Core add-ons](docs/ADDONS.md).
- Pangolin: the Pangolin plugin links a Pangolin organization's routing and access to the containers, services and servers WeManageIt manages, and WeManageIt runs behind Pangolin without a plugin. See [Pangolin](docs/PANGOLIN.md).
- Traefik: the Traefik plugin shows where requests go and which workload answers, and changes middlewares, routers and services through plans that are checked and taken back when Traefik does not run them. See [Traefik](docs/TRAEFIK.md).
- API: complete OpenAPI 3.1 management contract, interactive explorer, role-limited bearer-key integrations, WebSocket resource requests and live job snapshots. See [API integration](docs/API-INTEGRATION.md).
- Container registries: Docker Hub, GHCR, GitLab, Quay, Google, Azure, Amazon ECR and self-hosted registries, with encrypted or file-based credentials scoped to all or chosen environments or environment groups and applied automatically to image pulls and Compose stacks (also on agents); connection tests, repository and tag browsing, and pulling tags. See [Registries](docs/REGISTRIES.md).
- Git integration: multiple HTTPS repositories/accounts/server addresses, encrypted tokens/custom CA trust, branches and commit pins, queued sync and Compose deployment from a single file or the whole repository, authenticated push webhooks and optional automatic deployment. See [Git integration](docs/GIT.md).
- Git webhooks: configurable authenticated push triggers for repository fetch/deploy, saved-stack refresh, reviewed Resource Sync operations and Procedures; per-trigger secrets, deduplication and delivery history. See [Git webhooks](docs/WEBHOOKS.md).
- Shared variables and secrets are managed centrally under **Shared Configuration** and reused in container environments, Compose and host-file builds. See [shared configuration documentation](docs/SHARED-CONFIGURATION.md).
- Import from Komodo or Portainer: read either over its API (or Komodo TOML), map its servers to environments, review a plan, and import registries, Git accounts and repositories, shared values, stacks, containers, networks, volumes, builds, Actions, Procedures with schedules, Alerters, users and settings. See [Import](docs/IMPORT.md).
- Command-line client `wmi`: API-key sign-in, stack deploys, Action and Procedure runs with streamed output and exit codes, execution control, shared variables, every API operation by name, and on-Core password reset and administrator promotion. See [CLI](docs/CLI.md).
- Client libraries and integrations: official TypeScript and Rust clients generated from the API catalog, a Terraform and OpenTofu provider, an Ansible collection with an inventory and an agent-installing role, GitLab CI components, and `wmi import` for migrating Komodo and Portainer configuration. See [Client libraries and integrations](docs/CLIENTS.md).

</details>

<details>
<summary><b>Websites</b>: Edit the sites your team already runs</summary>

- Websites: edit websites your team already runs, with Git holding the source and a WeManageIt-managed container running the image built from it. Editors change content through forms with a live preview; changes are reviewed and published as one commit and one redeployed image. Sites keep their own framework and design. See [Websites](docs/WEBSITES.md).

</details>

<details>
<summary><b>Web Views</b>: Boards of your tools’ web pages</summary>

- Web views: boards of embedded web pages, as a resizable, reorderable grid or as tabs. Add any address, or the web interfaces WeManageIt finds on your containers from published ports, Traefik, Caddy and Homepage labels and Pangolin routes. Pages run sandboxed; pages that refuse framing say so, with a link to open them in their own tab. Administrators set an embed policy. See [Web views](docs/WEB-VIEWS.md).

</details>

<details>
<summary><b>Status</b>: Uptime monitors and public status pages</summary>

- Status: built-in uptime monitoring, replacing Uptime Kuma. Every Kuma monitor type (HTTP with keywords and JSON queries, ports, ping, DNS, databases, brokers, gRPC, game servers, real browsers and more), [journeys](docs/JOURNEYS.md) of several requests or browser steps, plus the containers, stacks, servers, Kubernetes workloads and Swarm services WeManageIt runs; Kuma's retry rules and push URLs, maintenance windows, uptime and response-time history, checks verified by agents as vantage points, Docker hosts outside WeManageIt watched through a read-only socket proxy, and Uptime Kuma import. See [Status](docs/STATUS.md). Public [status pages](docs/STATUS-PAGES.md) show chosen monitors, incidents and maintenance with your own CSS, Kuma-compatible badges and JSON, served sandboxed with no script.

</details>

<details>
<summary><b>Incidents</b>: Incidents, on-call and paging</summary>

- Incidents and on-call: alerts, failed executions, vulnerability and compliance findings and inbound events (PagerDuty Events v2, Alertmanager and Grafana webhooks) become incidents a person owns, through ordered rules with deduplication, grouping and auto-resolve. On-call schedules with layers and overrides, escalation policies, personal contact methods and notification rules decide who is paged; reviews with action items, reports of MTTA and MTTR, and scoped keys for automated responders whose proposals wait for approval. See [Incidents and on-call](docs/INCIDENTS.md).

</details>

<details>
<summary><b>Notifications</b>: Alerts to people, channels and team chat</summary>

- Alerting: server usage, offline servers, stopped or unhealthy containers, unhealthy stacks, image updates, backups, certificates, security findings and more. Channels deliver to Slack, Mattermost, Discord, Telegram, ntfy, Gotify, Apprise, email, signed webhooks and many other services, each with its own types, levels, allowlists and blocklists. See [Alerts](docs/ALERTS.md).
- Routes, templates, subscribers and quiet hours for events of any source, an inbox for everyone, and push notifications to browsers and phones. See [Notifications](docs/NOTIFICATIONS.md).
- ChatOps: status, alerts, approvals, incidents, restarts, deployments and your own commands from Discord, Slack, Microsoft Teams, Google Chat, Telegram, Matrix and Mattermost, always with the rights of the person who asks. See [ChatOps](docs/CHATOPS.md).

</details>

<details>
<summary><b>Observe</b>: Metrics, logs, traces, errors, web analytics and network quality</summary>

- Observability: WeManageIt keeps its own metrics, logs and traces (in PostgreSQL, or in the VictoriaMetrics, VictoriaLogs and VictoriaTraces add-ons), reads the monitoring systems you already run as data sources, and imports Grafana dashboards. **Explore**, **Metrics Browser**, **Logs Browser** and **Traces** query them; **Alert Rules** and **Silences** raise WeManageIt alerts; **Profiles** shows flame graphs from the Pyroscope add-on; **SLOs**, **Correlations** and **Snapshots** complete it; **Data Sources**, **Ingestion** (agents, OpenTelemetry, Prometheus scrape and remote write) and **Telemetry Storage** configure it. See [Observability](docs/OBSERVABILITY.md), [Metrics](docs/METRICS.md) and [Tracing](docs/TRACING.md).
- Errors: the errors your applications report, grouped by cause, with the release they started in. See [Errors](docs/ERROR-TRACKING.md).
- Web Analytics: visits to your own websites, without cookies and without anything that says who someone is. See [Web Analytics](docs/WEB-ANALYTICS.md).
- Network Quality: latency, packet loss and jitter between your Servers, measured by their agents. See [Network Quality](docs/NETWORK-QUALITY.md).

</details>

<details>
<summary><b>Remote Access</b>: Terminals and desktops in the browser</summary>

- Remote Access: one catalogue of the servers and hosts you connect to, with SSH terminals, RDP and VNC desktops, port forwards from the command line, access policies, approvals and session recordings. See [Remote access](docs/REMOTE-ACCESS.md).

</details>

<details>
<summary><b>File Sharing</b>: Folders, disks and volumes for chosen people</summary>

- File sharing: folders, disks and Docker volumes on your servers shared with people and groups, in the browser and over SFTP, FTPS, WebDAV and NFS, with public links, quotas, remote locations and transfer jobs. See [File sharing](docs/FILE-SHARING.md).

</details>

<details>
<summary><b>Work</b>: Issues, boards, sprints and a service desk</summary>

- Work: projects with issues, boards, backlogs, sprints, timelines, calendars, custom fields and workflows, forms, automation rules, reports and a service desk with SLAs. See [Work](docs/WORK.md).
- Boards for initiatives and epics beside a project's board, and Find Duplicates to clean up issues that were imported twice.
- Issues link to the servers, stacks, alerts and incidents they are about. Jira and GitLab issues can be imported. See [Moving from Jira](docs/MIGRATING-FROM-JIRA.md).

</details>

<details>
<summary><b>Docs</b>: Pages your team writes</summary>

- Docs: spaces of Markdown pages with rights, comments, templates, versions and a trash, and public documentation sites on your own domain. See [Docs workspace](docs/DOCS-WORKSPACE.md).

</details>

<details>
<summary><b>Artificial Intelligence</b>: Providers, permissions and the assistant</summary>

- Artificial Intelligence: which model providers may be used, by whom and with whose key, what AI may read or do on each page, with budgets, evaluations and local models. Nothing reaches a cloud provider until an administrator allows it. See [Artificial Intelligence](docs/AI.md).
- The assistant answers about the page you are on, proposes changes for review and acts only through Approvals, or for a limited time in [YOLO Mode](docs/YOLO-MODE.md) where an administrator allows it. See [AI assistant](docs/AI-ASSISTANT.md) and [Instructions and Memory](docs/AI-MEMORY.md).
- AI clients such as Claude, Cursor and VS Code connect over MCP. See [MCP](docs/MCP.md).

</details>

<details>
<summary><b>Infrastructure As Code</b>: OpenTofu, Terraform and Ansible runs</summary>

- Infrastructure as code: plans of OpenTofu and Terraform configuration from Git in isolated containers, applies of exactly the plan that was approved, drift, policies, cost estimates, and Ansible playbooks. See [Infrastructure as code](docs/IAC.md).

</details>

<details>
<summary><b>Advertising</b>: Ads at Meta, Google and TikTok (hidden until you show it)</summary>

- Advertising: make, publish and measure ads at Meta, Google Ads and TikTok. Everything is published paused, behind spending limits and approvals. See [Advertising](docs/ADVERTISING.md).

</details>

<details>
<summary><b>Business</b>: Customers, people, purchasing and invoices (hidden until you show it)</summary>

- Business: companies, contacts and deals, quotes and contracts, purchases and spare parts, leave, time sheets and documents, and invoices handed to QuickBooks or Xero, next to the servers and requests they belong to. See [Business](docs/BUSINESS.md).

</details>

<details>
<summary><b>Platform</b>: Deployment, license and CI</summary>

- Docker deployment, AGPL-3.0 license, modular feature directories, GitLab CI.

</details>

## Limits And Safety Notes

<details>
<summary><b>Access, Compose, executions and the Docker socket</b>: read before connecting production engines</summary>

A compatible Docker API does not establish Podman support.

Access is by role (administrators, operators and viewers), refined by groups and per-resource permissions ([Permissions](docs/PERMISSIONS.md)). Without resource permissions, environments are visible to all workspace users; only administrators create workloads or change configuration, operators may operate existing containers and read logs, and viewers see inventory and health. Inspect data and Compose definitions can contain secrets and are administrator-only. Container inventory can still expose names, image names, ports and labels.

Compose operates through the Docker CLI in Core for direct connections, or on the managed host for agent connections. Editor/uploaded stacks support ordered YAML files, explicit `.env` contents and shared-value bindings. Host-file stacks require an upgraded agent or Core’s local socket, and resolve companion files/build contexts from the first host file’s directory; mount the required directory into a containerized Core. Host files are read at execution time and implicit host `.env` files are not loaded. Git repository deployments use a single self-contained Compose file, or the whole repository when repository files are turned on; Git Stacks write the commit's files to a project directory on the server (agents need `-projects`) and are refused on remote TLS connections. Absolute bind paths refer to the managed engine’s host. Deployments and imports use the exact project name and may adopt existing projects. `down` preserves named volumes; `forget` only deletes the saved definition. See [Stacks](docs/STACKS.md) for limits and supported arguments.

Git sync/deploy, resource sync plan/apply, container creation/replacement, Compose operations and image pulls return HTTP 202 with a persistent job ID. They continue after the browser disconnects. Open **Executions** to inspect progress/history, cancel work, pause the queue, configure 1–32 concurrent workers (default 2), and set a 1–1,440 minute execution timeout (default 30). Running jobs keep their original time limit.

Each job captures an encrypted snapshot of its input and connection credentials. Revoking/deleting an agent environment invalidates agent access, including accepted job snapshots. For direct connections, editing or forgetting a saved definition/environment does not modify or cancel an accepted job; cancel it explicitly in Executions. Git jobs additionally reject repository settings changed before or during fetch; deployments already underway may finish. A database-enforced lock rejects another pending/running job for the same Compose endpoint/project or image endpoint/reference. Container deployments lock the whole endpoint against another container deployment or direct lifecycle/removal action. Compose jobs, external Docker clients and endpoint aliases are outside that container lock scope.

Pending work resumes on startup. Work that was running when the server stopped becomes failed/interrupted and is never automatically replayed. Cancellation and timeout stop local work but cannot guarantee that an engine-side operation has stopped. Container replacement attempts bounded recovery on handled failures; shared data changes cannot be undone, and a process crash requires manual reconciliation. Inspect the engine before retrying. Only one Core runs executions: a database advisory lock rejects a second dispatcher, and with `WMI_HA=on` further Cores are standbys that forward requests and take over when the active one stops ([High availability](docs/HIGH-AVAILABILITY.md)). This is not an exactly-once execution design. See [Jobs & Executions](docs/JOBS.md).

The default installation does not mount the Docker socket. With `compose.docker.yaml` it does, and Core joins its group. This grants host-level Docker control. Only connect engines you intend this workspace to administer. Remote Docker endpoints require HTTPS and client certificates; private keys are encrypted in PostgreSQL and never returned by environment APIs.

</details>

## Data And Recovery

Persist **both** the PostgreSQL volume and the application `/data` volume. `/data/master.key` encrypts TLS credentials and Compose definitions. It also encrypts agent CA keys and existing job/Git secrets. Losing it makes these values unrecoverable. Keep `.secrets/db_password` with installation backups. Do not commit any of these files. Core backs up its own database on a schedule (**Backup & Recovery → Backups → Core Database**); keep copies and `master.key` off Core. See [Backups](docs/BACKUPS.md) and the [disaster-recovery runbook](docs/DISASTER-RECOVERY.md).

Job transitions and cancellation requests are recorded in the same database transaction as their state changes. Every API operation, failed sign-in and refused request is recorded in the tamper-evident [audit trail](docs/AUDIT.md), with retention, exports and forwarding.

## Development

Use Go 1.26+, Node.js 24+, PostgreSQL 18, Git, and Docker CLI with Compose for stack operations. Actions, plugins and apps need Deno 2.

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

The pipeline in `.gitlab-ci.yml` tests every branch and releases images from the default branch; its runner must allow privileged Docker-in-Docker. Merge requests target `staging`. See [Contributing](CONTRIBUTING.md) and [Releases and images](docs/RELEASES.md).

### Module Layout

```text
cmd/server/                  Core: the application entry point
cmd/agent/, cmd/worker/      The agent for managed servers and the wmi-worker process
cmd/wmi/                     Command-line client
internal/platform/           Database schema, encryption, HTTP helpers
internal/server/             Routing, request protection, integration tests
internal/modules/<feature>/  One package per feature, with its own routes and migrations, for example:
  api/                       OpenAPI contract, WebSocket RPC and execution subscriptions
  auth/                      Accounts, sessions, MFA, API keys, SSO, groups and permissions
  environments/              Connections and encrypted TLS credentials
  containers/                Docker API, lifecycle, image pulls, logs
  stacks/                    Encrypted definitions and Compose execution
  jobs/                      Durable queue, workers, history, cancellation, resource leases, migrations
  git/, gitops/              Git repositories and webhooks; Resource Syncs
  inventory/, search/        Inventory and service map; search everything
  incidents/, compliance/    Incidents and on-call; compliance and drift
  observability/             The Observe area's metrics, logs, traces and rules
  addons/, plugins/          Core add-ons; plugins and the Marketplace
  settings/                  Workspace settings and activity history
internal/telemetry/          Telemetry storage, PromQL and LogQL, external data sources
web/src/modules/             Corresponding feature UI
web/src/components/          Shared accessible UI components
docs/                        Feature guides, API, design notes and verification
```

Modules register their own routes. Shared platform code does not know individual feature behavior. Docker operations use a bounded, negotiated version of the Engine HTTP API rather than exposing an unrestricted proxy. See [Architecture](docs/ARCHITECTURE.md).

## Documentation

- **Install and run:** [Deploying Core](docs/DEPLOYMENT.md), [Native installation](docs/NATIVE.md), [Upgrades](docs/UPGRADES.md), [Releases and images](docs/RELEASES.md), [TLS and encryption](docs/TLS.md), [Configuration](docs/CONFIGURATION.md), [High availability](docs/HIGH-AVAILABILITY.md), [Agent setup](docs/AGENT-SETUP.md), [Backups](docs/BACKUPS.md), [Recovery](docs/RECOVERY.md), [Disaster recovery](docs/DISASTER-RECOVERY.md).
- **Infrastructure:** [Monitoring](docs/MONITORING.md), [Inventory and service map](docs/INVENTORY.md), [Readiness](docs/READINESS.md), [Connection methods](docs/CONNECTIONS.md), [Hosts](docs/HOSTS.md), [Devices](docs/DEVICES.md), [Windows computers](docs/WINDOWS.md), [Host health](docs/HOST-HEALTH.md), [Rightsizing](docs/RIGHT-SIZING.md), [Files](docs/FILES.md), [File sharing](docs/FILE-SHARING.md), [Containers](docs/CONTAINERS.md), [Stacks](docs/STACKS.md), [Deploy Policies](docs/DEPLOY-POLICIES.md), [Images](docs/IMAGES.md), [Volumes](docs/VOLUMES.md), [Networks](docs/NETWORKS.md), [Docker Swarm](docs/SWARM.md), [Kubernetes](docs/KUBERNETES.md), [Proxmox](docs/PROXMOX.md), [Fleets](docs/FLEETS.md), [App catalog](docs/APP-CATALOG.md), [Templates](docs/TEMPLATES.md), [Cloud](docs/CLOUD.md), [Databases](docs/DATABASES.md), [Terminals](docs/TERMINALS.md), [Remote access](docs/REMOTE-ACCESS.md).
- **Automation:** [Jobs & Executions](docs/JOBS.md), [Actions](docs/ACTIONS.md), [Flows](docs/FLOWS.md) ([Getting Started with the Builder](docs/FLOWS-BUILDER.md)), [Procedures](docs/PROCEDURES.md), [Runbooks](docs/RUNBOOKS.md), [Change Calendar](docs/CHANGE-CALENDAR.md), [Recent Changes](docs/CHANGE-TIMELINE.md), [Schedules](docs/SCHEDULES.md), [AI Sessions](docs/AI-SESSIONS.md), [Agent Library](docs/AGENT-LIBRARY.md), [Component Catalog](docs/COMPONENT-CATALOG.md), [Workspaces](docs/WORKSPACES.md), [Workers](docs/WORKERS.md), [CI Pipelines](docs/CI-PIPELINES.md), [Delivery](docs/DELIVERY.md), [GitOps](docs/GITOPS.md).
- **Security & Access:** [Authentication](docs/AUTHENTICATION.md), [Permissions](docs/PERMISSIONS.md), [Audit trail](docs/AUDIT.md), [Vulnerabilities](docs/VULNERABILITIES.md), [Supply Chain](docs/SUPPLY-CHAIN.md), [Compliance and drift](docs/COMPLIANCE.md), [Firewall](docs/FIREWALL.md), [Detections](docs/DETECTIONS.md), [Secrets](docs/SECRETS.md), [Tenants](docs/TENANTS.md), [Kill Switches](docs/KILL-SWITCHES.md), [Fail2ban](docs/FAIL2BAN.md), [Teleport](docs/TELEPORT.md), [Security reviews](docs/security/README.md).
- **Integrations:** [Plugins](docs/PLUGINS.md), [Core add-ons](docs/ADDONS.md), [API integration](docs/API-INTEGRATION.md), [API reference](docs/API.md), [CLI](docs/CLI.md), [MCP](docs/MCP.md), [Client libraries](docs/CLIENTS.md), [Manage from code](docs/MANAGE-FROM-CODE.md), [Import](docs/IMPORT.md).
- **Other areas:** [Dashboards](docs/DASHBOARDS.md), [Search](docs/SEARCH.md), [Websites](docs/WEBSITES.md), [Web views](docs/WEB-VIEWS.md), [Status](docs/STATUS.md), [Journeys](docs/JOURNEYS.md), [Status pages](docs/STATUS-PAGES.md), [Incidents and on-call](docs/INCIDENTS.md), [Alerts](docs/ALERTS.md), [Notifications](docs/NOTIFICATIONS.md), [ChatOps](docs/CHATOPS.md), [Cost](docs/COST.md), [Observability](docs/OBSERVABILITY.md), [Errors](docs/ERROR-TRACKING.md), [Web Analytics](docs/WEB-ANALYTICS.md), [Work](docs/WORK.md), [Docs workspace](docs/DOCS-WORKSPACE.md), [Artificial Intelligence](docs/AI.md), [Infrastructure as code](docs/IAC.md), [Advertising](docs/ADVERTISING.md), [Business](docs/BUSINESS.md).
- **For contributors:** [Contributing](CONTRIBUTING.md), [Changelog](CHANGELOG.md), [Architecture](docs/ARCHITECTURE.md), [Feature checklist](docs/FEATURE-CHECKLIST.md), [Verification](docs/VERIFICATION.md), [design library](docs/design/README.md).

## License

Copyright (c) 2026 WeManageIt contributors. Licensed under the GNU Affero General Public License, version 3 only (`AGPL-3.0-only`); see [LICENSE](LICENSE). If you run a modified version for users over a network, the AGPL requires offering those users its source code.

Third-party dependencies, the bundled font and the scanners in the images retain their own licenses.
