# Feature checklist

Every WeManageIt feature requirement and its status: what is built, what remains, and what is not planned. Each feature's own document describes how it works; this file only tracks status.

- `[x]` — implemented, with automated tests, or the document it asks for.
- `[ ]` — not built yet.
- IDs are permanent and never reused. Gaps in the numbering are duplicates that were merged into another item; see [Retired IDs](#retired-ids).
- A third-party product named in an item is one WeManageIt works with: a plugin, an integration, an import or a compatible format or API. WeManageIt has no paid tiers.

## Summary

The number of items in each area is counted, not written here: every branch that adds an item would change the same lines. To see the counts, run `npm run docs:health` in `web/`, or open the log of a pipeline's `web-checks` job.

Some items are [not planned](#not-planned).

## Implemented

### Infrastructure

#### Servers and agents

[Agent setup](AGENT-SETUP.md)

- [x] MS-001 — Enrol multiple Linux hosts over outbound HTTPS without inbound host ports or a configured host-count limit.
- [x] MS-002 — Manage reusable onboarding keys with default tags, expiry, transactional use limits, one-time secret display and revocation.
- [x] MS-003 — Issue separate Ed25519 certificate identities, persist host keys, rotate leaf keys/certificates automatically and revoke server access.
- [x] MS-004 — Verify request signatures, expiry and persisted replay nonces inside verified HTTPS; encrypt the Core CA key at rest.
- [x] MS-005 — Display online/offline/revoked servers, timestamps, names and searchable/editable tags with server-enforced role checks.
- [x] MS-006 — Route existing Docker and Compose/Git deployment workflows through the selected agent with bounded streaming, concurrency and cancellation.
- [x] MS-007 — Provide Linux amd64/arm64 builds, a systemd service and installation/recovery documentation.
- [x] MS-008 — Test outbound TLS enrolment, identity persistence, concurrent key limits, renewal/revocation, routing, streaming failures, permissions and desktop/mobile browser workflows.

#### Connection methods

[Connection methods](CONNECTIONS.md)

- [x] WMI-0316 — Mix different environment types in the same UI (Docker and Kubernetes environments).
- [x] WMI-0320 — Edge Agent Standard (always-connected outbound agent, now an explicit mode).
- [x] WMI-0321 — Edge Agent Async (`-async`: interval check-ins with snapshots, wake on demand).
- [x] WMI-0324 — Kubernetes Agent (in-cluster, read-only service account, `deploy/kubernetes-agent.yaml`).
- [x] WMI-0325 — Kubeconfig-based Kubernetes import.

#### Host management

[Hosts](HOSTS.md)

- [x] WMI-0400 — View hostname.
- [x] WMI-0401 — OS/kernel information.
- [x] WMI-0402 — CPU count.
- [x] WMI-0403 — RAM capacity.
- [x] WMI-0404 — Docker/Podman engine version.
- [x] WMI-0405 — Storage driver.
- [x] WMI-0406 — Logging driver.
- [x] WMI-0407 — Docker root directory.
- [x] WMI-0408 — Installed volume/network plugins.
- [x] WMI-0409 — Browse the host filesystem when the agent is started with `-host-root`.
- [x] WMI-0410 — View PCI devices.
- [x] WMI-0411 — View physical disks.
- [x] WMI-0412 — Host-management features can be disabled for security (disabled by default per environment and per agent).

#### Files

[Files](FILES.md)

- [x] WMI-1303 — Upload, edit, rename, move, chmod and delete server files through the agent, behind a second switch (Allow File Changes) that needs step-up.
- [x] WMI-1304 — Edits refuse to overwrite a file that changed since it was opened.
- [x] WMI-1305 — SSH Servers: browse, download and change files over SFTP with an SSH Credential, without an agent.
- [x] WMI-1306 — Every file change and download is recorded in Activity; deletes are permanent and folders need their name typed.

#### Host monitoring

[Monitoring](MONITORING.md)

- [x] WMI-0008 — CPU monitoring.
- [x] WMI-0009 — RAM monitoring.
- [x] WMI-0010 — Disk utilization monitoring.
- [x] WMI-0011 — Historical system metrics.
- [x] WMI-0012 — Configurable retention/pruning of historical statistics.
- [x] WMI-0013 — Per-server warning and critical alert thresholds (recorded as alerts; notification delivery is WMI-0213 onwards).
- [x] WMI-0014 — Top-level statistics view with multi-server charts.

#### Host health

[Host health](HOST-HEALTH.md)

- [x] WMI-3420 — Disk health from SMART: failing disks, wear, temperature and error counts, without waking sleeping disks and without serial numbers.
- [x] WMI-3421 — Software RAID, ZFS pools and datasets, Btrfs devices and the Unraid array, with degraded and syncing states.
- [x] WMI-3422 — Read-only filesystems, entries of the mount table that are not mounted, inode use, and latency, queue and throughput per disk.
- [x] WMI-3423 — Use, steal and speed per CPU, load, slowdowns because of heat, swapping, and processes stopped because memory ran out.
- [x] WMI-3424 — Temperatures, fans and power from the kernel, and from the management controller when turned on.
- [x] WMI-3425 — State, speed, errors and drops per network interface, and how full the connection tracking table is.
- [x] WMI-3426 — Failed systemd units and service restarts, with each change also sent as a log line.
- [x] WMI-3427 — Clock synchronization and offset, pending updates and security updates, and whether a restart is needed.
- [x] WMI-3428 — Kernel drift: servers that run an older kernel than others with the same operating system.
- [x] WMI-3429 — Top processes with their container, off by default and never with command lines.
- [x] WMI-3430 — Expiry dates of certificate files in folders an administrator lists, never with private keys.
- [x] WMI-3431 — NVIDIA GPU use, memory, temperature and power, off by default.
- [x] WMI-3432 — Collectors turned on or off per server with their own interval and a shared CPU limit, labelled with what each one reads, and audited.
- [x] WMI-3433 — Host metrics under one name prefix, with a limit of series per collector and a count of what was left out.
- [x] WMI-3434 — The Host Health panel on Hosts and the list of all servers on Ingestion, with the problems found, worst first.
- [x] WMI-3435 — Ready-made alert rules for host health: failing and worn disks, degraded arrays, read-only filesystems, heat, memory, clock, services, restarts and certificates.
- [x] WMI-3436 — A Host Health dashboard template for one server or all.

#### Rightsizing

[Rightsizing](RIGHT-SIZING.md)

- [x] WMI-3440 — Recommended CPU and memory limits per container and Stack from observed use (50th, 95th and 99th percentile and peak over 7, 14 or 30 days), with a headroom policy and signals from out-of-memory stops, throttling and restarts.
- [x] WMI-3441 — Server recommendations: oversized and too small Servers, candidates to combine, and the expected monthly saving for people who may see costs.
- [x] WMI-3442 — Each recommendation shown as a proposal with its confidence, evidence window and readings, never applied by itself.
- [x] WMI-3443 — A container's recommendation applied on request, after an Approval by default, as an audited replacement made as the person who asked; Compose limits to copy for a container in a Stack; and a report of what applied changes took back.

#### Alerting

[Alerts](ALERTS.md)

- [x] WMI-0213 — **Alerter** resource type.
- [x] WMI-0214 — Server resource usage alerts (monitoring thresholds).
- [x] WMI-0215 — Server connectivity/health alerts (agents missing check-ins, engines failing checks).
- [x] WMI-0216 — Deployment/container state change alerts.
- [x] WMI-0217 — Stack state alerts.
- [x] WMI-0219 — Docker image update alerts.
- [x] WMI-0220 — Rules per Alerter.
- [x] WMI-0221 — Resource allowlists.
- [x] WMI-0222 — Resource blocklists.
- [x] WMI-0223 — Alert-type filtering (and a minimum level).
- [x] WMI-0224 — Custom Alerter implementations (signed JSON webhooks with custom headers).
- [x] WMI-0225 — Integrations: Discord, Telegram, ntfy, Gotify, Apprise and email, plus Slack and Mattermost.
- [x] WMI-4581 — CPU, memory and disk usage are separate alert types. Tests: `internal/server` TestUsageAlertTypesSplit.
- [x] WMI-4582 — Uptime messages in plain words for people outside the team, chosen per Channel. Tests: `internal/modules/alerts` TestPlainMessages, TestDetailedDefault.

#### Containers

[Container deployments](CONTAINERS.md)

- [x] CD-001 — Queue container creation with optional public-image pull and startup through Jobs & Executions.
- [x] CD-002 — Configure restart policy, environment, TCP/UDP ports and host address, named/bind mounts, read-only storage, one existing network, labels and command arguments in the UI.
- [x] CD-003 — Load and review existing standalone configuration with revision checks and explicit replacement confirmation.
- [x] CD-004 — Preserve unedited advanced configuration and reuse existing anonymous/named volumes.
- [x] CD-005 — Stage replacement, retain the original as a stopped backup with restart disabled, and report container identities in progress output.
- [x] CD-006 — Attempt bounded recovery on handled failure/cancellation; surface manual recovery needs and preserve volumes.
- [x] CD-007 — Exclude overlapping container deployments and direct lifecycle actions on the same endpoint within the single-server architecture.
- [x] CD-008 — Enforce admin access, encrypted job snapshots, transactional job audits and stale-configuration rejection.
- [x] CD-009 — Cover configuration preservation, recovery, cancellation, conflicts, permissions, encryption, UI creation/editing and mobile layout with automated tests.
- [x] WMI-0023 — Exec into containers: interactive terminals (WMI-0187) and one-off commands as executions with streamed output and exit status.
- [x] WMI-0032 — Additional `docker run` options, translated into the Engine API: resources, process, health, security, devices, DNS and logging. Options with their own field point to it, and unknown options are refused rather than dropped.
- [x] WMI-0034 — Deploy directly from a saved image build, redeploying its newest image.
- [x] WMI-0348 — Configure runtime/resource limits, through the same options.

#### Docker and Podman

[Containers](CONTAINERS.md) · [Podman](PODMAN.md) · [Azure containers](AZURE-CONTAINERS.md)

- [x] WMI-0007 — Podman through its Docker-compatible API: engine identified and shown, Podman and rootless local sockets, the `podman` default network predefined, builds without BuildKit on Podman (secrets refused with a reason), and documented differences and limits.
- [x] WMI-0315 — Azure Container Instances: service-principal connections (encrypted secret, access check), container groups across a subscription with state, address and containers, create (CPU, memory, ports, public IP and DNS label, variables and secure variables, private registry), start, stop, restart, delete, events and logs.
- [x] WMI-0332 — Kill containers with SIGKILL or a chosen signal.
- [x] WMI-0334 — Duplicate a container with its full configuration under a new name, shared named volumes, out of its Compose project, with or without its host ports.
- [x] WMI-0339 — Container statistics: CPU, memory, network and disk I/O rates, processes and per-interface counters per container, and every running container on a server at once.
- [x] WMI-0363 — Git-backed stacks deployed with the repository's files in a persistent project directory (agent `-projects` or Core's local engine), so relative mounts, env_file, configs, includes and build contexts resolve; files update in place and container data is kept.

#### Logs and inspection

[Logs](LOGS.md)

- [x] WMI-0199 — Docker container logs: tail, time range, stream, timestamps, follow and download.
- [x] WMI-0200 — Compose service logs, merged in time order, for a stack or one service.
- [x] WMI-0202 — Search/grep: substring or regular expression, case-insensitive and inverted, with highlighting.
- [x] WMI-0203 — Docker inspect support.
- [x] WMI-0204 — Permission controls for logs and inspect data (minimum roles in Settings, enforced by the server).
- [x] WMI-0205 — Inspections mask environment values; administrators may reveal them unless Settings forbid it, and reveals are audited.

#### Compose stacks

[Stacks](STACKS.md)

- [x] WMI-0038 — Deploy Compose files already stored on the host.
- [x] WMI-0040 — Use more than one Compose file together with multiple `-f` files.
- [x] WMI-0042 — Define stack-level environment variables / `.env` contents.
- [x] WMI-0043 — Interpolate shared variables and secrets into Compose configuration.
- [x] WMI-0044 — Pass additional Compose CLI arguments.
- [x] WMI-0045 — Ignore selected services during stack health evaluation.
- [x] WMI-0046 — View individual services within stacks.
- [x] WMI-0047 — Deploy individual stack services.
- [x] WMI-0048 — Import/manage existing Compose projects by matching project name.
- [x] WMI-0351 — Upload Compose definitions.
- [x] WMI-0357 — Start/stop services.
- [x] WMI-1285 — Git Stacks: a saved Git repository as a Compose Stack's source, with a branch or pinned commit, a run directory, 1–8 Compose files, reclone, an environment written to the env file and additional env files, and deploy steps (pre pull, pre build, destroy before deploy); files reach agents (`-projects`) or Core's local engine.
- [x] WMI-1286 — Git Stack updates: auto update on new images (changed services or the full Stack, with ignored services), Git polling with optional automatic deploys, and per-Stack deploy and refresh webhooks with deduplicated deliveries.
- [x] WMI-1287 — **Convert to Git Stack** for Git repository deployments, adopting a saved Stack of the same project; Komodo imports create Git Stacks for Komodo's Git stacks.
- [x] WMI-3126 — Relocate Stack: move a Stack that runs in another tool's directory into its Server's projects directory, on agents and Core's own engine, starting it again from the original directory when anything fails.
- [x] WMI-3127 — Relocate Stack preview: data size and free space, containers that stop, expected downtime, mounts that move or stay, and what is in the way, without changing anything.
- [x] WMI-3128 — Relocate Stack options: checksum verification and keeping the Stack stopped after the move, and Relocate Stacks for one Server, one Stack after another.
- [x] WMI-3129 — The old directory is kept after a move and removed only on request, by typing its path, and never while a Stack, container, volume or link still uses it.
- [x] WMI-4080 — Compose Stacks shows the saved list or an empty state first; an editor for a new Stack opens only from New Compose Stack.
- [x] WMI-4081 — Colour a Stack's .env contents in the script editor (keys, values, quotes, comments, variables, references), at AA contrast in both themes, labelled for screen readers and with Tab moving on.
- [x] WMI-4082 — A compact row per service of an open Stack, with its containers when opened; a search on long lists; no sideways scrolling at 320px or 200% text.
- [x] WMI-4200 — A service's row has its name with its uptime and state at the end, and under it its container (a link), image and ports with Deploy, Pull, Restart or Start, Stop and More (Ignore for Health, Logs) at the end.
- [x] WMI-4201 — A service's buttons keep only their icons where the list is narrow, with their names for screen readers and as tooltips.
- [x] WMI-4202 — The open Compose Stack is in the page's address: links, reload, Back and Forward keep it, unsaved changes are asked about first, and a link to a Stack that is gone shows the list and says so.
- [x] WMI-4083 — Restart a Stack or one of its services as a tracked execution, with the rights, change windows, locks, queue and audit of Stop and Deploy; services the Stack does not have are refused.
- [x] WMI-4084 — One Review Git Differences link per drifted Stack, on the Stack; the list keeps a marker.
- [x] WMI-4086 — A dialog's buttons sit in a foot that runs edge to edge in the dialog's own colour, in every kind of dialog, and an impact lists each running thing once (a Stack's service or a found database stands behind its container).
- [x] WMI-4316 — One bar of actions for a Compose Stack, on the list and on its page, that asks before unsaved edits are left
- [x] WMI-4317 — Git drift compares with what a deploy would run, so an override file, a variable or another way to write a port is not drift

#### Images

[Images](IMAGES.md)

- [x] WMI-0051 — Show update-available indicators (on demand here; scheduled under Image updates).
- [x] WMI-0379 — Browse local images (tags, size, age, containers using each, dangling images).
- [x] WMI-0381 — Remove images (or untag one tag; forced removal when in use).
- [x] WMI-0382 — Inspect image details.
- [x] WMI-0383 — View image layers/history.
- [x] WMI-0385 — Identify newer-image availability (on-demand registry digest check).
- [x] WMI-0386 — Image-pruning/cleanup operations (dangling or all unused, as executions).

#### Image updates

[Image updates](IMAGE-UPDATES.md)

- [x] WMI-0050 — Poll registries for changed image digests even when the tag is unchanged.
- [x] WMI-0052 — Send alerts when newer images are detected (activity, dashboard card and a notification webhook).
- [x] WMI-0053 — Automatically redeploy containers when an updated image digest is found.
- [x] WMI-0054 — Automatically redeploy Compose stacks when images change (only the changed services, pulling first).
- [x] WMI-0055 — Exclude individual Compose services from automatic updates.
- [x] WMI-0056 — Global scheduled automatic-update check is provided by default.
- [x] WMI-0057 — Automatic update checks can be incorporated into your own procedures.

#### Update proposals

[Update proposals](UPDATE-PROPOSALS.md)

- [x] WMI-3500 — Find pinned images in the repositories you choose: Compose files, Dockerfiles, Kubernetes manifests and Helm values, with the file and line.
- [x] WMI-3501 — Follow saved Compose Stacks and Servers' own containers the same way, without Git.
- [x] WMI-3502 — Understand version tags with and without semantic versions, variants and digests, and never propose a pre-release for a release or follow a moving tag by default.
- [x] WMI-3503 — Policy per source and rules per image: patch, minor, major or none, digest pinning and allowed tags.
- [x] WMI-3504 — Ignore an image or one version, with a reason and an end date.
- [x] WMI-3505 — Group updates per image, per file, together or by named group, with major updates kept apart.
- [x] WMI-3506 — Limits on open and new proposals, and days and hours when new ones may open.
- [x] WMI-3507 — Merge or pull requests at GitLab, GitHub, Gitea and Forgejo, with branch prefix, title and commit message templates, labels and reviewers.
- [x] WMI-3508 — Evidence in each proposal: version change, source link, known vulnerabilities before and after, image policy, affected Stacks with open alerts, monitors, expected interruption and rollback steps.
- [x] WMI-3509 — Requests stay current in place, and a branch someone else committed to is never written over.
- [x] WMI-3510 — Apply an update to a Stack or container with a health check, and put the previous version back when it fails or on request.
- [x] WMI-3511 — Automatic applying per source, off by default, limited by the size of the change, passed checks and a schedule window.
- [x] WMI-3512 — Change freezes, image policies, the backup gate and open data decisions hold updates back, with the reason shown.
- [x] WMI-3513 — Watch the affected Stacks after a merge, and propose a revert when one turns unhealthy.
- [x] WMI-3514 — Numbers for images behind by size, age and severity, the backlog and the mean time to update.
- [x] WMI-3515 — Alerts for opened, applied, held back and failed proposals, routed like every other alert.
- [x] WMI-3519 — The text of release notes inside a proposal, not only the link.
- [x] WMI-3520 — Reviewers chosen from who owns the affected Stacks.
- [x] WMI-3521 — Deploy policy results and a service readiness level in a proposal, once WeManageIt has them.
- [x] WMI-3516 — Only saved registries, and public ones on a list you control, are asked for versions.
- [x] WMI-3517 — Update proposals through the API, `wmi updates` and a read-only MCP tool.
- [x] WMI-3518 — Update proposals for Servers' containers in WeSecureIt.

#### Networks

[Networks](NETWORKS.md)

- [x] WMI-0387 — View networks.
- [x] WMI-0388 — Create networks.
- [x] WMI-0389 — Remove networks.
- [x] WMI-0390 — Inspect network configuration.
- [x] WMI-0391 — Connect containers to networks.
- [x] WMI-0392 — Configure Docker network drivers and options where supported.

#### Volumes

[Volumes](VOLUMES.md)

- [x] WMI-0393 — View volumes.
- [x] WMI-0394 — Create volumes.
- [x] WMI-0395 — Remove volumes.
- [x] WMI-0396 — Inspect volume information.
- [x] WMI-0397 — Attach volumes to workloads.
- [x] WMI-0398 — Restrict volume management for non-admin users.
- [x] WMI-0399 — Browse applicable host storage when Host Management is enabled.

#### Docker Swarm

[Docker Swarm](SWARM.md)

- [x] WMI-0063 — Connect multiple Docker Swarms.
- [x] WMI-0064 — Configure one or more manager nodes used to manage each Swarm.
- [x] WMI-0065 — View Swarm health.
- [x] WMI-0066 — View/manage Swarm nodes.
- [x] WMI-0067 — List Swarm services and inspect service configuration; create/update/remove is WMI-0421.
- [x] WMI-0069 — View task counts and desired/running/completed state across Swarm services.
- [x] WMI-0071 — View/search service logs.
- [x] WMI-0073 — Deploy container deployments as Swarm services.
- [x] WMI-0074 — Deploy Compose-based stacks through `docker stack deploy`.
- [x] WMI-0075 — View services/tasks belonging to a Swarm stack.
- [x] WMI-0076 — Manage Swarm configs.
- [x] WMI-0077 — Manage Swarm secrets.
- [x] WMI-0078 — Create configs and secrets with labels.
- [x] WMI-0079 — Use optional template drivers.
- [x] WMI-0080 — Rotate immutable Swarm configs/secrets automatically while updating dependent services.
- [x] WMI-0081 — Attach Swarm configs/secrets to services.
- [x] WMI-0082 — Alert when Swarm health becomes unhealthy/down.
- [x] WMI-0421 — Create, update and remove Swarm services.
- [x] WMI-0422 — Scale Swarm service replica counts.
- [x] WMI-0425 — Manage Swarm overlay networks.
- [x] WMI-0426 — Manage Swarm volumes.
- [x] WMI-0430 — Manage Swarm service placement and resource configuration.

#### Registries

[Registries](REGISTRIES.md)

- [x] WMI-0035 — Use private registry credentials (container create, redeploy and pulls).
- [x] WMI-0108 — Pull private images.
- [x] WMI-0109 — Centrally store registry account credentials.
- [x] WMI-0110 — Configure credentials globally or per server (per environment, with environment-specific precedence).
- [x] WMI-0111 — Custom/self-hosted registry domains (with optional private CA for browsing).
- [x] WMI-0112 — Credentials consumed by Deployments, Stacks and implemented image Builds.
- [x] WMI-0113 — Tokens configured in files cannot be retrieved through the UI/API (secret files on Core; stored secrets are write-only too).
- [x] WMI-0384 — Search/pull from configured registries (repository filter, tags and pull to an environment).
- [x] WMI-0431 — Configure Docker Hub.
- [x] WMI-0432 — Private Docker registries.
- [x] WMI-0433 — GitHub Container Registry and other OCI-compatible services (GitLab, Quay, self-hosted).
- [x] WMI-0434 — Cloud registries (Amazon ECR with automatic token exchange, Azure Container Registry, Google Artifact Registry/GCR).
- [x] WMI-0435 — Associate credentials with registries.
- [x] WMI-0436 — Use registry credentials during deployments (containers, Compose stacks, Procedures, Resource Syncs, Git deployments).

#### Image builds

[Image builds](BUILDS.md)

- [x] WMI-0083 — Build Docker images directly from WeManageIt.
- [x] WMI-0084 — Build from Git repositories.
- [x] WMI-0085 — Define a Dockerfile directly in the UI.
- [x] WMI-0086 — Build using Dockerfiles and contexts already stored on a server.
- [x] WMI-0087 — Select Git branch.
- [x] WMI-0088 — Pin a specific Git commit.
- [x] WMI-0089 — Configure build context.
- [x] WMI-0090 — Configure Dockerfile path.
- [x] WMI-0091 — Docker Buildx support.
- [x] WMI-0092 — Standard `docker build` support.
- [x] WMI-0093 — Configure regular build arguments.
- [x] WMI-0094 — Configure Docker build secrets.
- [x] WMI-0095 — Run pre-build commands.
- [x] WMI-0096 — Add image labels.
- [x] WMI-0097 — Add arbitrary Docker build flags.
- [x] WMI-0098 — Cancel running builds.
- [x] WMI-0099 — Automatically cancel builds when rapid consecutive webhooks arrive (the newest commit is built).
- [x] WMI-0100 — Push produced images to configured registries.
- [x] WMI-0136 — Git webhooks trigger image Builds.

#### Builders

[Builders](BUILDERS.md)

- [x] WMI-0101 — Use an existing managed server (Docker engine or agent server) as a Builder.
- [x] WMI-0102 — Assign multiple servers to a Builder pool, with runs per server.
- [x] WMI-0103 — Distribute simultaneous builds and checkouts across the pool: the least busy online server with a free slot, waiting while all are busy, with slots freed when executions end.
- [x] WMI-0104 — Launch temporary AWS EC2 build instances that bootstrap Docker and the agent with a one-time onboarding key, with an instance limit, a dry-run access check and recent instance history.
- [x] WMI-0105 — AWS Spot instances with an optional maximum price and on-demand fallback when capacity is refused.
- [x] WMI-0106 — Tear down temporary instances after each run (terminate, forget the server, revoke the key), reap instances of ended executions, and self-terminate at a time limit.
- [x] WMI-0130 — Run checkouts on Builders: each pull or run clones afresh on a chosen agent server, runs its scripts and removes the directory.
- [x] WMI-0139 — Git webhook `checkout.pull` action, which on a Builder clones the pushed commit and runs the saved command.

#### Checkouts

[Checkouts](CHECKOUTS.md)

- [x] WMI-0125 — Clone repositories onto managed servers.
- [x] WMI-0126 — Pull repository updates (deleted files removed, script outputs kept).
- [x] WMI-0127 — Store scripts/tools in repositories.
- [x] WMI-0128 — Execute repository-based scripts (on-clone, on-pull, saved and ad-hoc commands; Procedure steps).
- [x] WMI-0129 — Execute scripts on a selected server.
- [x] WMI-0131 — Use repos for arbitrary automation, compilation or binary generation in addition to Docker images.

#### Terminals

[Terminals](TERMINALS.md)

- [x] WMI-0186 — Persistent interactive server terminals (agent-managed servers started with `-terminal`).
- [x] WMI-0187 — Container exec terminals.
- [x] WMI-0188 — Stack service terminals.
- [x] WMI-0189 — Deployment terminals (any running container, from Containers).
- [x] WMI-0190 — Multiple named terminal sessions.
- [x] WMI-0191 — Reconnect to existing sessions, with scrollback (for as long as Core runs).
- [x] WMI-0192 — Shared access where permissions permit (administrators can attach to any session at once).
- [x] WMI-0193 — Configure default shell.
- [x] WMI-0194 — Execute commands programmatically through the API.
- [x] WMI-0195 — Execute through the TypeScript client (the Actions client and the published-source npm client at WMI-0282).
- [x] WMI-0196 — CLI `wmi ssh`.
- [x] WMI-0197 — CLI container exec/attach (`wmi exec`, `wmi terminals attach`).
- [x] WMI-0198 — Globally disable server or container terminals when desired.

#### Moving workloads

[Moves](MOVES.md)

- [x] MOVE-001 — Plan a move against both environments: containers, data copied or not with reasons, networks, ports, warnings and blockers (conflicts, Git locks, unsupported network modes).
- [x] MOVE-002 — Move saved Compose stacks and Git deployments: `docker compose up --no-start` on the destination, data copied into the created containers, then started.
- [x] MOVE-003 — Move standalone containers with their full configuration (limits, capabilities, devices, health check, logging, aliases), images pulled with registry credentials.
- [x] MOVE-004 — Copy named and anonymous volumes and directory bind mounts with owners and permissions; recreate volumes with their drivers, options and labels and external networks with their settings; leave shared storage and system paths in place.
- [x] MOVE-005 — Stream data to direct engines and to agent-managed servers through a downloaded archive, without the agent task size limit.
- [x] MOVE-006 — Verify the workload runs and is healthy on the destination, then remove the source's containers or keep them stopped without restarts; always keep the source's volumes.
- [x] MOVE-007 — Keep the saved stack's or deployment's ID and move its image update policies and Alerter rules, so Procedures and schedules follow.
- [x] MOVE-008 — Roll back on failure: remove what was created on the destination, restore the record and restart the source.

#### Resource organization

[Resources](RESOURCES.md)

- [x] WMI-0300 — Tags on every resource kind: environments (their existing tags), Compose stacks, Git repositories, Resource Syncs, GitOps automations, Procedures, Actions, schedules, registries and Git webhooks.
- [x] WMI-0301 — Resource descriptions (Procedures and Actions keep their own).
- [x] WMI-0302 — Quick links (up to 10 http/https links per resource).
- [x] WMI-0303 — Global search in the top bar (`/` or Ctrl+K): pages, resources by name, description, tag or link, stack services and containers across environments.
- [x] WMI-0304 — Search stack services by name or image, on the Compose stacks page and in global search.
- [x] WMI-0305 — Server-side pagination: the resource catalog, containers and activity history (executions already had it).
- [x] WMI-0306 — Server-side sorting for the resource catalog and containers.
- [x] WMI-0307 — Dashboard status summary: servers, alerts, executions, GitOps automation, schedules and expiring certificates.
- [x] WMI-0309 — Dark and high-contrast themes, following the system or chosen per browser, with checked contrast.

#### Operations overview and resource workspaces

[Graphite evolution](design/graphite-evolution/IMPLEMENTATION.md)

- [x] WMI-1191 — Attention queue across alerts, approvals, actionable vulnerabilities, failed executions and expiring certificates (`GET /api/attention`), naming unreadable sources, with the operations overview built on it.
- [x] WMI-1192 — Linkable server, stack and container workspaces that keep the list underneath, with stack source and ownership (`/api/stacks/{id}/source`) and container runtime summaries.
- [x] WMI-1193 — Kubernetes cluster, namespace, workload, pod and container hierarchy with read-only endpoints, pod logs and controller ownership.

#### Fleets, Edge and environment groups

[Fleets](FLEETS.md)

- [x] WMI-0317 — Environment groups for stage (dev/staging/prod), customer, site, business unit or other segmentation, by chosen environments and matching tags (any or all), with encrypted group variables; tags remain a separate feature.
- [x] WMI-0439 — Centralized registry access control: registries limited to environment groups as well as environments, with environment, then group, then global precedence and one scope per address.
- [x] WMI-0440 — Registry governance policies across fleets: allowed registry hosts, digest pinning and no latest tag, reported or enforced on Compose deploys and container pulls of a group's environments.
- [x] WMI-0584 — Fleet governance policies targeting groups: combined strictest rules, report-only or enforced, scheduled and on-demand checks of saved stacks and cluster workloads, drift detection against fleet deployments and manual or automatic remediation.
- [x] WMI-0587 — Docker setup policies: privileged mode and security profiles, host namespaces, bind mounts outside allowed paths, devices, capabilities, sysctls, restart policy, memory limit and required labels.
- [x] WMI-0588 — Kubernetes setup policies for manifests and running workloads: namespaces, privileged containers and escalation, host namespaces, hostPath, resource limits, non-root, Service types and required labels.
- [x] WMI-0619 — Per-group and per-device Git-managed configuration: groups/<group>.env and devices/<environment>.env in fleet deployments' and Resource syncs' configuration directories, layered over saved group and device variables.
- [x] WMI-0620 — Fleet deployments: one Compose definition rendered per environment with variables, reviewed per environment (create, update with diff, unchanged, blocked) and deployed as one execution per environment, including asynchronous Edge agents.
- [x] WMI-0621 — Edge groups of agent-managed servers only, and targeting of groups or selected environments by fleet deployments, Edge jobs and policies.
- [x] WMI-0623 — Distributed stacks from Git: fleet deployments from a repository with automatic reconciliation when the branch moves or a target drifts, and Resource sync stacks targeting a group.
- [x] WMI-0626 — Edge jobs: a script run across selected servers in a short-lived container or on the host (privileged, chrooted), one execution per server with output and exit status.
- [x] WMI-0628 — Scheduled Edge jobs with cron schedules and time zones, pause, run history, skipped servers with reasons and cancellation of unfinished runs.
- [x] WMI-0637 — Group-wide access: viewer or operator grants on every environment of a group, letting operators deploy fleet deployments and run Edge jobs there.

#### Application templates

[Application templates](TEMPLATES.md)

- [x] WMI-0441 — Built-in Compose and Kubernetes application templates, and community templates imported from Portainer-format template lists (URL or pasted), with skipped entries and their reasons.
- [x] WMI-0443 — Parameterized custom Docker/Compose templates (text, number, yes/no, password and choice parameters), substituted inside parsed YAML values so values cannot change the file's structure, deployed as Compose stacks.
- [x] WMI-0444 — Parameterized custom Kubernetes templates deployed with server-side apply into a chosen namespace created when missing, and removed by deleting the applied objects.
- [x] WMI-0445 — Predefined parameter values, on templates and per catalog entry, that people deploying can neither see nor change.
- [x] WMI-0446 — Published internal catalogs of templates with predefined values, limited to environment groups.
- [x] WMI-0447 — Self-service deployment from published catalogs by operators of a group's environments, with their own deployments listed, followed and removed.
- [x] WMI-0599 — Self-service guardrails from governance policies: disable, allowed catalogs, name prefix, per-person limit and administrator approval, plus enforced policy checks of rendered definitions.

#### App catalog

[App catalog](APP-CATALOG.md)

- [x] WMI-3760 — A versioned YAML app format with a strict validator: unknown settings, YAML anchors, tags and repeated keys refused, values put into the parsed Compose file so they cannot add settings.
- [x] WMI-3761 — An official catalog of twenty-two self-hosted apps, built in, every image pinned by version and digest, none asking for a risk to accept.
- [x] WMI-3762 — Catalogs from a Git repository or an https address, read every six hours, with invalid apps left out and named, and the last good apps kept when a read fails.
- [x] WMI-3763 — Optional Ed25519 signatures for catalogs: with a public key, an unsigned or changed catalog is refused.
- [x] WMI-3764 — An install form with a review before anything runs: name, settings, ports in use, free memory and disk, governance policies, image pinning and required apps.
- [x] WMI-3765 — Risks accepted one by one: host paths, the engine socket, privileged mode, host networking, capabilities, devices and other tools' labels install only after an administrator accepts each, with a confirmed sign-in and an audit entry.
- [x] WMI-3766 — A domain for an app through a proxy plugin's route or through Traefik labels, with host names used once.
- [x] WMI-3767 — An uptime monitor and a backup policy, with database dumps, made for an app through the modules that own them.
- [x] WMI-3768 — Generated and entered secrets kept sealed, redacted in the audit trail and executions, and shown only after a confirmed sign-in.
- [x] WMI-3769 — Single sign-on instructions per app with the exact redirect addresses to register.
- [x] WMI-3770 — A failed install takes its containers down and leaves no Stack, monitor or policy behind.
- [x] WMI-3771 — An installed app's page with everything set up for it, drift found against what was made, and a repair that makes only what is missing.
- [x] WMI-3772 — Updates to the catalog's version with its notes, an optional backup first, a health check and automatic return to the version before.
- [x] WMI-3773 — Settings of an installed app changed in place, with its route and monitor following a new port or address.
- [x] WMI-3774 — Uninstalling with choices for data, monitor and backup policy, reviewed first; deleting data needs the app's name and a confirmed sign-in.
- [x] WMI-3775 — Export of an installed app without its secrets.
- [x] WMI-3776 — Converting Portainer templates and CasaOS, Runtipi and Umbrel app definitions that you paste or give the address of, with a report of what was kept, changed and lost. Imported templates only come from public addresses.
- [x] WMI-3777 — Apps for tenants: none, the official ones or a list, per tenant or for all, installed as the tenant's own Stacks inside its limits, never an app that needs a risk accepted.
- [x] WMI-3778 — `wmi catalog` checks, indexes and signs a catalog and converts other formats without an instance, for a catalog's CI.
- [x] WMI-3779 — App installs, updates, repairs and uninstalls follow the change calendar.
- [x] WMI-3780 — Register an app with the identity provider automatically and fill in its single sign-on settings.
- [x] WMI-3781 — One database server shared by several apps, with a user and database for each.
- [x] WMI-3799 — An install or update runs only what was reviewed: the review's digests of the manifest and the plan go back with it, and a changed app is refused.
- [x] WMI-3800 — Risks accepted with their content: every label, proxy host name and mount mode is listed, and a version that changes one asks again.
- [x] WMI-3801 — Signed or not signed shown for every app, with a warning on the review, and unsigned apps kept from tenants unless the platform allows them.
- [x] WMI-3802 — A serial and date inside a catalog's signed index, with older serials refused.
- [x] WMI-3803 — Git catalogs over https only, with a limit on their files and size.
- [x] WMI-3804 — Updates, repairs and uninstalls refuse a Stack or containers that do not carry the app's own label.
- [x] WMI-3805 — A host name for an app is refused when anything WeManageIt knows of already answers to it.

#### Kubernetes

[Kubernetes](KUBERNETES.md)

**Kubernetes dashboard**

- [x] WMI-0457 — Cluster-wide workload overview of Deployments, StatefulSets, DaemonSets, Jobs and CronJobs with a rollout state (healthy, progressing, failing, idle), health counts, CronJob runs and application rollout health grouped by app.kubernetes.io labels.
- [x] WMI-0458 — Service overview across namespaces: type, ports, cluster and external addresses, and ready endpoints from EndpointSlices, with services lacking ready endpoints called out.
- [x] WMI-0459 — Ingress overview: class, host and path routes to Services, TLS hosts and load balancer addresses.
- [x] WMI-0460 — ConfigMap overview with key names, sizes, immutability and managing controller, never values.
- [x] WMI-0461 — Secret overview with type, key names and sizes, never values.
- [x] WMI-0462 — Volume overview: claims with bound and requested size, class, access modes and the pods mounting them, and PersistentVolumes with their claim and reclaim policy.

**Kubernetes RBAC / tenancy**

- [x] WMI-0538 — Kubernetes access model: instance administrators administer every cluster; others get a cluster role from access entries, server permissions on the cluster (read helpdesk, execute operator, write administrator) or, unless the cluster is restricted, their instance role.
- [x] WMI-0540 — Environment-scoped cluster administrator role: namespaces, quotas, access, settings and Secret values in one cluster.
- [x] WMI-0541 — Environment-scoped operator role: reading, logs, commands in containers and day-2 operations (restart, scale) in its namespaces.
- [x] WMI-0542 — Environment-scoped user role: operator, plus deploying and changing applications, configuration, Services, claims and Ingresses in its namespaces.
- [x] WMI-0543 — Helpdesk role: reads everything in its namespaces, with logs, and changes nothing.
- [x] WMI-0544 — Roles mapped to cluster bindings: wemanageit:<role> ClusterRoles and bindings for groups impersonated requests carry (wemanageit:cluster:<role>, wemanageit:ns:<namespace>:<role>), previewed with stale bindings and applied on demand or whenever access changes.
- [x] WMI-0545 — Per-cluster roles for each person or group, with expiry; several sources add up and the highest role per namespace counts.
- [x] WMI-0547 — Cluster-level tenancy (a role across the whole cluster) and namespace-level tenancy (roles in chosen namespaces), with restricted clusters and lists, counts and namespaces filtered to what each person may read.

**Kubernetes namespaces**

- [x] WMI-0492 — Create namespaces with labels, a quota, container defaults and the people or groups who may use them.
- [x] WMI-0494 — Delete namespaces after typing the name, refusing system namespaces and removing the namespace from access entries.
- [x] WMI-0495 — Assign people and groups a helpdesk, operator or user role in a namespace, replaced as a whole from the namespace.
- [x] WMI-0496 — Per-namespace CPU, memory, storage and object-count quotas (ResourceQuota) and container defaults and maxima (LimitRange), with quota use, a capacity view of what quotas promise against node allocatable resources and namespaces left unbounded, and an overcommit limit that refuses quotas past it.
- [x] WMI-0498 — Keep the default namespace to cluster administrators: hidden from everyone else and left out of their role bindings.
- [x] WMI-0499 — Namespace-level tenancy: namespace-limited roles that filter what people see and are bound per namespace in the cluster.

**Kubernetes ConfigMaps**

- [x] WMI-0514 — View ConfigMaps with their values, binary keys, managing controller and the workloads using them, and how.
- [x] WMI-0515 — Filter ConfigMaps by namespace, or list every namespace the person may read.
- [x] WMI-0516 — Create ConfigMaps from a form: keys and values, labels and immutability.
- [x] WMI-0517 — Create ConfigMaps from YAML in the manifest editor, with a server-side dry run and per-object diff before applying.
- [x] WMI-0518 — Edit ConfigMaps (add, replace and remove keys with conflict detection), edit their YAML and delete them, with overrides for controller-managed ones.
- [x] WMI-0520 — Expose a ConfigMap to a workload's containers as environment variables: every key (with an optional prefix) or chosen keys as named variables.
- [x] WMI-0521 — Mount a ConfigMap into a workload's containers as read-only files, optionally only chosen keys.

**Kubernetes Secrets**

- [x] WMI-0522 — View and manage Secrets: keys, type, managing controller and users; values for those allowed; change keys without reading them; edit YAML; delete.
- [x] WMI-0523 — Create Secrets from forms: key-and-value, registry credentials, TLS certificate and key, basic authentication and SSH key types.
- [x] WMI-0524 — Create and edit Secrets through YAML manifests, with values masked in previews for people who may not read them.
- [x] WMI-0525 — Filter Secrets by namespace, or list every namespace the person may read, never with values.
- [x] WMI-0527 — Expose a Secret to a workload's containers as environment variables: every key (with a prefix) or chosen keys as named variables.
- [x] WMI-0528 — Mount a Secret into a workload's containers as read-only files, optionally only chosen keys.
- [x] WMI-0529 — Hide Secret values from everyone but cluster administrators unless the cluster lets users and operators read them; audit reads of values and never record Secret request bodies.

**Kubernetes networking**

- [x] WMI-0500 — Manage Services from forms (ClusterIP, NodePort, LoadBalancer, ExternalName; pod selector from a workload; named ports, target ports, protocols and node ports), YAML, changes and deletion.
- [x] WMI-0501 — Manage Ingresses from forms (class, host and path routes to Service ports, TLS with a namespace TLS Secret), YAML, changes and deletion.
- [x] WMI-0502 — Configure the ingress classes people may use, from the cluster's IngressClasses, with an Ingress without a class checked as the default class.
- [x] WMI-0503 — Permit or refuse external load balancers (and node ports) for people below cluster administrator.
- [x] WMI-0504 — Restrict creating and changing Ingresses to cluster administrators.
- [x] WMI-0505 — Configure Ingress availability per namespace: as the cluster allows, not available, or only chosen classes.

**Kubernetes storage**

- [x] WMI-0507 — View storage classes with provisioner, default, expansion, reclaim and binding behaviour, supported access modes (configured, annotated or known per provisioner) and the size their claims request.
- [x] WMI-0508 — Enable or disable storage classes for people below cluster administrator, hiding disabled ones from them.
- [x] WMI-0510 — Attach claims to workloads at a mount path (sub-path, read only, one container or all) and detach them, keeping the claim and its data.
- [x] WMI-0511 — Configure volume sizes: claims created with a size, grown later, and a largest size per claim per class.
- [x] WMI-0512 — Respect storage class capabilities: claims asking for unsupported access modes, growing without volume expansion and shrinking are refused, from forms, YAML and StatefulSet templates.
- [x] WMI-0513 — Resource overcommit controls: one overcommit limit for namespace CPU and memory quotas against node capacity and for claims of a class against its declared capacity.
- [x] WMI-0509 — Create persistent volume claims through application workflows: new volumes in the application form (claims, or StatefulSet claim templates) and claims from the Storage tab attached to workloads.

**Kubernetes application/workload deployment**

- [x] WMI-0464 — Create applications with a guided form: image, kind, replicas, stack, command, variables, ports, Service and Ingress, volumes, resources, health check and pull Secret, previewed as a dry run before applying.
- [x] WMI-0465 — Deploy raw YAML manifests, checked against roles, cluster rules and governance policies and previewed with a server-side dry run.
- [x] WMI-0466 — Web-based manifest editor with YAML highlighting, per-object diffs of a dry run and applying exactly what was previewed.
- [x] WMI-0469 — Edit applications in the form they were made with (kept on the workload), removing objects the form no longer has while keeping volume claims, or through YAML.
- [x] WMI-0470 — Inspect applications: state, kind, stack, image, addresses, how they were made, objects, pods, events and webhooks.
- [x] WMI-0471 — Inspect Helm releases from their release Secrets: status, chart and app versions, revision history, notes, objects and manifest, with values only for people who may read Secret values.
- [x] WMI-0472 — Remove applications with their Service, Ingress and webhooks, deleting volume claims only when chosen and confirmed.
- [x] WMI-0473 — Group applications into stacks (app.kubernetes.io/part-of), listed together and removable as a whole.
- [x] WMI-0474 — Configure environment variables as values or ConfigMap and Secret keys in the application form.
- [x] WMI-0475 — Attach ConfigMaps to applications: keys as variables, every key with a prefix, or keys as files.
- [x] WMI-0476 — Attach Secrets to applications: keys as variables, every key with a prefix, keys as files, or as an image pull Secret.
- [x] WMI-0477 — Persist folders through volumes: a new claim (one per replica for StatefulSets), an existing claim, or scratch space.
- [x] WMI-0478 — Webhook-triggered application operations: restart, or roll to a new image tag (any repository when allowed), with hashed tokens, the creator's re-checked role, audit and rate limiting.

**Helm support**

- [x] WMI-0479 — Browse configured Helm repositories: chart repositories over HTTPS (index.yaml, cached) and OCI registries, with sealed credentials and bearer-token registry sign-in.
- [x] WMI-0480 — Search charts by name and description across repositories, naming repositories that could not be read.
- [x] WMI-0481 — Select chart versions, newest first with app versions and deprecation, defaulting to the newest stable version.
- [x] WMI-0482 — View a chart version's default values.yaml (and README) from its archive.
- [x] WMI-0483 — Override Helm values in a YAML editor beside the chart's defaults, or keep the values a release was last deployed with.
- [x] WMI-0484 — Preview the generated manifest (helm template), with every rendered object checked against roles, cluster rules and governance policies.
- [x] WMI-0487 — Upgrade releases from the same form with their recorded source, and uninstall them.
- [x] WMI-0488 — Deploy Helm charts directly from a folder of a saved Git repository, at the branch head or a pinned commit, for people allowed to read the repository.
- [x] WMI-0489 — OCI-based Helm registries: chart versions from registry tags and charts from registry blobs, downloaded by WeManageIt so credentials never reach helm.
- [x] WMI-0490 — GitOps updates for Helm: releases follow new chart versions or commits, checked every 5 minutes and through a release webhook (token, GitLab token or GitHub-style signature).
- [x] WMI-0491 — Enforce Helm release compliance with source: drift against the rendered source and the cluster, re-applied automatically when kept in step.

**GitOps deployment**

- [x] WMI-0372 — Git-based Kubernetes manifests: a folder of a saved Git repository applied with server-side apply, checked like any manifest, following the branch (polling and webhooks), optionally re-applied at every check and pruning objects removed from Git, acting with the saver's re-checked role.
- [x] WMI-0373 — Install Helm releases from configured repositories or Git sources, recorded with their source and listed on the GitOps tab with how they follow and keep in step with it.

**Kubernetes metrics**

- [x] WMI-0530 — CPU charts for the cluster, nodes, namespaces and (with Prometheus) pods over 1 hour to 7 days, as a share of allocatable resources or quota.
- [x] WMI-0531 — Memory charts for the cluster, nodes, namespaces and (with Prometheus) pods, beside CPU on the same time axis.
- [x] WMI-0532 — Cluster and node resource information: readiness, cordoning, pressure conditions, taints, allocatable CPU, memory and pods, what running pods request and limit, and usage, with namespace totals.
- [x] WMI-0533 — Integration with the Kubernetes Metrics API (metrics-server): current usage and minute samples kept for 7 days, with unknown usage shown as unknown.
- [x] WMI-0534 — Prometheus-aware metrics: a cluster's Prometheus (sealed token, CA, checked before saving) supplies charts from cAdvisor metrics, with a fallback to the samples.

**Observability / day-2 operations**

- [x] WMI-0647 — Pod logs per container with search, tail, since and timestamps, the previous instance after a restart, and the logs role and namespace access checked.
- [x] WMI-0648 — Pod consoles: a shell in a running container from the pod page, behind a single-use ticket, the exec role in the namespace and the terminal settings, impersonating the person when the cluster keeps role bindings, with start and end audited.

**kubectl access**

- [x] WMI-0535 — A kubectl tab runs kubectl commands in the browser (with input for -f -), and an authenticated Kubernetes API proxy serves kubectl on people's own computers with a WeManageIt API key and a ready-made kubeconfig; both reach the cluster as the person.
- [x] WMI-0537 — WeManageIt permissions enforced by the cluster's own authorization: proxied and shell requests impersonate the person with groups bound to WeManageIt's ClusterRoles per cluster and namespace, callers' own credentials and impersonation are dropped, and whole-object writes also pass the cluster's rules and governance policies, with writes audited.

**Kubernetes admission/security policies**

- [x] WMI-0592 — Pod Security Standards: enforce, warn and record levels per namespace, a level for namespaces WeManageIt creates, and which running pods the baseline and restricted levels would refuse and why.
- [x] WMI-0593 — Admission controls on everything WeManageIt applies (forms, manifests, Helm, GitOps, kubectl): the namespace's enforced Pod Security level, required CPU and memory limits, pinned images and allowed registries, with the reason when refused.
- [x] WMI-0594 — Install, upgrade and remove OPA Gatekeeper from its pinned release manifest, verified against its checksum, with its controller and audit state.
- [x] WMI-0595 — Admission policy definitions from a rule catalog or custom YAML, enforced by the cluster as ValidatingAdmissionPolicies or Gatekeeper constraints (refuse, warn or record, per namespace), reconciled in the background: restored when changed in the cluster, removed when switched off or deleted, with Gatekeeper violation counts.

**Code-based deployment enforcement**

- [x] WMI-0600 — Code-only deployment for Kubernetes, for a cluster or chosen namespaces: GitOps deployments and Helm releases from Git folders keep working, while the application, Service, Ingress and claim forms, Helm charts from repositories and kubectl writes are refused, with an exemption for cluster administrators unless they are held to it too.
- [x] WMI-0601 — Form-based application creation and changes are hidden where namespaces deploy from Git only, and the Helm install starts on a Git folder.
- [x] WMI-0602 — An option keeps the YAML editor, with its preview, in code-only namespaces.
- [x] WMI-0603 — An option lets the organisation's own (custom) templates deploy to code-only namespaces; built-in and community templates stay refused.
- [x] WMI-0604 — Manifests can be applied from https URLs on the public internet (up to 1 MiB, audited with the URL), and an option permits them in code-only namespaces.

**Kubernetes environment management**

- [x] WMI-0451 — Management across managed-cloud and on-prem clusters: the platform detected from the nodes (EKS, AKS, GKE, Talos, k3s, RKE2, OpenShift), and cordoning, uncordoning and draining nodes through the Eviction API, respecting PodDisruptionBudgets, on any platform.
- [x] WMI-0452 — EKS, AKS and GKE connected with the provider's credentials and short-lived tokens (presigned STS, Entra ID, Google OAuth from a service account JWT), the provider's cluster state, versions, upgrades and node pools, and control plane and node pool upgrades.
- [x] WMI-0454 — Talos clusters provisioned through Sidero Omni: an Omni connection with a service account key, cluster templates from machine classes synced with omnictl, connection as a Kubernetes environment once Omni reports them ready, and deletion.

#### Inventory, service map and hardware

[Inventory](INVENTORY.md) · [design](design/service-map-inventory.md)

- [x] WMI-1261 — One inventory of every asset, read from the modules that own them (servers, engines and clusters, containers, stacks and workloads, Proxmox guests, websites, backups, monitors, connection resources) and from plugins, with ownership, projects, criticality, stage and tags, and one record for a machine seen several times.
- [x] WMI-1262 — Relationships discovered from existing data, manual edges, and suggested edges that wait for a person; the **Service Map** with a health overlay. Lists, the graph, history and export show only what the viewer may read.
- [x] WMI-1263 — Hardware lifecycle and warranty on the **Hardware** page.
- [x] WMI-1264 — Impact (blast radius) shown in the confirmations of disruptive actions, without replacing step-up or approvals.
- [x] WMI-1265 — Change history per asset, export, an API, Backstage import, and assets and relations from plugins (plugin API 6).

#### Infrastructure overview

[Graphite evolution](design/graphite-evolution/IMPLEMENTATION.md)

- [x] WMI-1266 — The Infrastructure workspace opens on an **Infrastructure Overview** (shown as **Overview**) with live CPU, memory and disk usage per Server against its warning and critical thresholds.

#### Databases

[Databases](DATABASES.md)

- [x] WMI-1308 — Discover database instances from running containers by image and port on each managed server, shown as found but not monitored until a login is added; administrators can also add an instance by address.
- [x] WMI-1309 — Core's own Postgres and Valkey appear automatically for administrators, with a check of what Core's database user may read and the exact grant that is missing.
- [x] WMI-1310 — Monitoring logins per instance: a sealed credential, TLS mode, optional connection through the server's agent, and copy-ready setup commands for a Postgres `pg_monitor` role and a read-only Valkey ACL user.
- [x] WMI-1311 — A `databases.view` right per instance through existing grants; query text and client addresses shown only to people allowed to see them.
- [x] WMI-1312 — One shared sampler per instance: every 1 to 5 seconds while someone watches, a background interval otherwise (default 15 s, from 5 s to 5 min), capped fast samplers and connections, and skipped samples instead of a queue.
- [x] WMI-1313 — Live delivery to the browser with capture times, "updated N s ago" and a clear stale state when sampling fails.
- [x] WMI-1314 — Rates computed on the server from counter deltas, with a gap instead of a negative spike after a counter reset.
- [x] WMI-1315 — Safety limits: read-only Postgres transactions with statement and lock timeouts and row limits; only read-only Valkey commands, never `MONITOR`, `KEYS`, `DEBUG` or a full keyspace scan; capped client and slow-log lists.
- [x] WMI-1316 — Core's Valkey client extended with only the read commands the page needs.
- [x] WMI-1317 — Postgres overview: version, uptime, primary or standby role, database size, and connections by state against `max_connections` with a near-limit state.
- [x] WMI-1318 — Transactions and rows per second, cache hit ratio, temp files, deadlocks and conflicts from `pg_stat_database` deltas.
- [x] WMI-1319 — Checkpoints, background writer, WAL rate and I/O by backend (`pg_stat_checkpointer`, `pg_stat_wal`, `pg_stat_io`), with fallbacks for older servers.
- [x] WMI-1320 — Autovacuum workers, transaction ID age against wraparound, and standby replication lag.
- [x] WMI-1322 — Live activity list from `pg_stat_activity`, with long-running and idle-in-transaction sessions labelled against configurable thresholds.
- [x] WMI-1323 — Blocking tree from `pg_locks` and `pg_blocking_pids`, and sessions grouped by application name so Core's own sessions stand out.
- [x] WMI-1324 — Raw query text for administrators, masked and truncated for others unless they hold the sensitive-data right; raw views are audited and query text is never stored in Observe.
- [x] WMI-1325 — Top statements by total time, mean time and calls from `pg_stat_statements`, or the setup steps when it is not installed.
- [x] WMI-1326 — Valkey overview: version, role, uptime, clients, used memory against `maxmemory` and its policy, fragmentation, keys per database, persistence and replication state.
- [x] WMI-1327 — Operations per second, network in and out, and hits against misses with the hit ratio.
- [x] WMI-1328 — Evicted and expired keys per second, and rejected connections.
- [x] WMI-1329 — Per-command calls and time per call from `commandstats`, sortable, with per-interval change.
- [x] WMI-1330 — Client list grouped by client name so Core's own connections stand out, with addresses only for people allowed to see them.
- [x] WMI-1331 — Slow log with its threshold, latency events, and pub/sub channel and subscriber counts.
- [x] WMI-1332 — Core's own Valkey shows used memory against `maxmemory` prominently, with a warning well before full and rejected-write counters for `noeviction`.
- [x] WMI-1336 — Starter Observe dashboards for Postgres and Valkey.
- [x] WMI-1337 — Starter alert rules: Postgres connections, idle-in-transaction and blocked sessions, replication lag and transaction ID age; Valkey memory at 80% and 90%, evictions or rejected writes, blocked clients and replication lag.
- [x] WMI-1338 — Core's database health failures link to the live view.
- [x] WMI-4087 — A name drawn as a link in a table or list shows an underline under the pointer, never a box behind the words.
- [x] WMI-1307 — Inventory kind `database` (Postgres, Valkey, Redis) with engine, version, role, server, container, address and Stack, shown in Inventory, search and the service map.
- [x] WMI-1321 — The database container's network traffic in and out from the agent's container metrics, labelled as container traffic.
- [x] WMI-1334 — Samples written to Observe as `wmi_postgres_*` and `wmi_valkey_*` series with instance and environment labels, kept 30 days, with a storage cost estimate.
- [x] WMI-1335 — An Observe tab on the database container page, with Open in Explore.
- [x] WMI-1339 — Each database linked to the Stacks that use it, as a service map overlay (stretch).
- [x] WMI-1341 — Databases guide with the monitoring login setup, what each panel means and the permission model.
- [x] WMI-1340 — Sampler load measured at 1 s and 5 s with one and many viewers, recorded in the docs.

#### Cloud provisioning and autoscaling

[Cloud](CLOUD.md)

- [x] WMI-1353 — Pools of servers with the same role and profile: minimum and maximum size, provider, location, type, image and bootstrap.
- [x] WMI-1354 — A Flow that finishes each server of a pool, with a template for game nodes: it creates the Pterodactyl node and its allocations, installs Wings, and removes the node before the server goes. Tests: `internal/modules/cloud` TestServerFlow; the Pterodactyl plugin tests.
- [x] WMI-1355 — Capacity signals: CPU and memory use, guests, memory and free allocations a game panel reports, orders that wait, and scheduled demand. Tests: `internal/modules/cloud` TestPoolRoom, TestReadSignal, TestPoolHoursHoldAndPause.
- [x] WMI-1356 — Pool policy: thresholds, room kept free for guests of a given size, waits, spend caps per day and month, allowed hours and days, and mode (simulate, notify, propose, act). Tests: `internal/modules/cloud` TestPoolRoom, TestPoolHoursHoldAndPause, TestPoolSpendCap; `web/tests/cloud-screens.mjs`.
- [x] WMI-1358 — Scale-up: create, enrol, then the pool's Flow sets up the node and registers it with the panel, so that waiting orders have room. Tests: `internal/modules/cloud` TestAutoscaleOut, TestAutoscalePropose, TestServerFlow, TestPoolRoom.
- [x] WMI-1359 — Scale-down only of drained, empty nodes: the Flow puts the node into maintenance, the pool waits for its servers to leave, takes a last snapshot when asked and destroys it once the Flow removed it from the panel; stops for new servers, players or a Change Calendar freeze. Tests: `internal/modules/cloud` TestScaleIn, TestScaleInNever, TestScaleInUndrain, TestScaleInRecheck, TestServerFlow, TestDestroyWithSnapshot, TestCalendarWhenRun.
- [x] WMI-1360 — Guard rails: minimum hosts, minimum free allocations, no scale-down soon after a scale-up, an anomaly brake, a pause switch and manual override. Tests: `internal/modules/cloud` TestAutoscaleGuards, TestAutoscaleStops, TestPoolGuards, TestPoolHoursHoldAndPause, TestPoolRoom.
- [x] WMI-1368 — Scheduled short-lived capacity for events, and documented multi-provider failover patterns. Tests: `internal/modules/cloud` TestWindowsAndHours, TestPoolHoursHoldAndPause; docs/CLOUD.md "More than one provider".
- [x] WMI-1357 — Autoscaling control loop producing proposals with reason, estimated cost and effect, in simulate, propose or act mode.
- [x] WMI-1361 — Every scaling decision audited, including decisions not to act.
- [x] WMI-2608 — Proxmox provisioning Step Library: typed, custom shell, cloud-init and integration steps with parameters (secret ones sealed), a check that makes each idempotent, operating system and role limits, and blank templates; a step whose module is not configured is disabled with the reason.
- [x] WMI-4167 — CrowdSec agent step for new guests: a machine login registered on a central Local API beforehand, written and checked on the guest, with the guest's own Local API turned off and CrowdSec's log lines in the result when it does not start.
- [x] WMI-4191 — CrowdSec agent step with an auto-registration token instead of a machine password: the guest registers itself on the central Local API once and keeps the login it was given.
- [x] WMI-2609 — Proxmox provisioning profiles: ordered steps, includes, variables as {{name}} with built-ins and a naming pattern, secrets masked everywhere but the guest's own script, a version per save, a diff, a dry run, and YAML export and import without secrets; administrators only, with a recent sign-in.
- [x] WMI-2610 — Bootstrap script per server with a one-time enrolment token (fetched once, 24 hours): checks before applies, a report per step, a checks-only mode, an address override for guests whose resolver does not work yet, and a one-line command for servers outside Proxmox.
- [x] WMI-4168 — A new guest keeps trying to fetch its bootstrap script while its network comes up, runs only a complete script, says on its console and in its log why it gave up, and runs each step on its own so one failing step never ends the rest.
- [x] WMI-4169 — A warning on a new Proxmox guest and in the list of creations when its bootstrap script was never fetched, could not be made (with the reason) or never finished.
- [x] WMI-2611 — Proxmox template builder: a cloud image downloaded on the node with its checksum, imported into a new virtual machine with a cloud-init drive and made a template, with its age and a rebuild.
- [x] WMI-2612 — Create wizard for Proxmox virtual machines and LXC containers: profile, template, node, storage, bridge and VLAN, size, tags, name from the pattern, DHCP, static or pool address, SSH keys and extra cloud-init, a dry-run plan and typed confirmation; first boot through a cloud-init snippet written by the node's agent, the QEMU guest agent, or pct exec.
- [x] WMI-2613 — Guest address registry: networks with gateway, DNS, reserved ranges and pools, no overlaps, the next free address, and addresses recorded by the create wizard.
- [x] WMI-2614 — Guest onboarding checklist from the bootstrap's reports; adopting an existing guest with a dry run, checks only, or applying the profile through its agent; unmanaged guests; drift and unmanaged-guest alerts, both off by default.
- [x] WMI-2615 — Break-glass password reveal for a provisioned guest: administrators only, with a recent sign-in and a written reason, recorded in Activity.
- [x] WMI-4192 — Console Login for a new Proxmox guest, off by default: a random password for its console, kept sealed as its break-glass password and shown only through the audited reveal, with the account it is for.
- [x] WMI-2619 — Proxmox guest configuration edited against Proxmox's digest: CPU, memory, ballooning, disks (add, grow, move, detach), network cards, boot order, CD/ISO, cloud-init, tags, description, start on boot, agent and protection; for containers resources, mount points, features and DNS. Changes that wait for a restart are shown; secrets are never sent back.
- [x] WMI-2620 — Clone a Proxmox guest (full or linked, to a node and storage), make a guest from a template, convert a stopped guest to a template, and create a virtual machine or container from scratch.
- [x] WMI-2621 — Delete a Proxmox guest with its typed name, a recent sign-in, the Change Calendar, refused while protected or running, and an optional second administrator who approves it.
- [x] WMI-4193 — Custom headers on a Proxmox cluster's connection, for one behind a reverse proxy that asks for its own token: up to 10, sent to the cluster's own address only, with values stored as secrets, never shown again, logged or written to Activity.
- [x] WMI-2622 — Proxmox guest console through Core, never exposing the token, falling back to the node's host agent; a terminal session that is audited and cannot run commands sent from outside.
- [x] WMI-2623 — Proxmox task list across nodes with each task's log.
- [x] WMI-2624 — Proxmox snapshot retention by kind (before updates, taken by people, other tools) with names never removed, a cluster snapshot list with age, kind, owner and chain, a clean-up with a preview and a schedule, each deletion recorded, and alerts for old snapshots and long chains.
- [x] WMI-2625 — Proxmox start order per guest (start on boot, order, delays) with dependencies shown as a graph; a planned node reboot that checks backups and health, shuts down in reverse order, can apply updates, reboots, waits for the node, starts guests in order and reports, stopping at a failed step; approval and the Change Calendar or a written reason; alerts held while the node is in maintenance.
- [x] WMI-2626 — Decommission a Proxmox guest with a checklist of what refers to it from each connected source, each kept or removed after the guest is gone with the result recorded, sources that are not connected listed as skipped; an orphan scan with a reviewed clean-up and an alert, off by default.
- [x] WMI-2628 — Proxmox storage per node with free space and content (ISO images, container templates, backups, snippets, import files); download from an https address with the publisher's checksum, upload streamed through Core, delete with a typed name (guest disks and protected backups refused), and storage definitions (directory, NFS, CIFS, LVM-thin, ZFS, Proxmox Backup Server) added and removed.
- [x] WMI-2629 — Proxmox node network (bridges, bonds, VLANs) staged in Proxmox's pending changes with apply and revert, the management path marked and guarded, hand-made bridges adopted unchanged, an outbound NAT check through the node's agent, and SDN with a Simple zone (SNAT and DHCP) for internal-only guests.
- [x] WMI-2630 — Proxmox VE firewall managed at the datacenter, node and guest levels (options, rules, security groups, IP sets, aliases) with a lockout guard that requires chosen allow rules before a firewall goes on, a dead-man switch run by the node's agent that restores the files unless Core confirms, and alerts for a firewall turned off, an accept policy, outside changes, logging off, guests without a firewall and network cards that bypass it.
- [x] WMI-2632 — Proxmox scheduled backup jobs listed, created, changed, run now and removed from WeManageIt: schedule, guests (chosen, a pool, or all but some), node, mode, a storage that holds backups, compression, retention, notes template and comment, with the job's ID typed to remove it.
- [x] WMI-2633 — Proxmox node administration: package updates with refresh and an agent-run upgrade after a configuration capture, services with typed confirmation for the ones the cluster needs, the system log, disks with health, wear, ZFS, LVM and SMART, certificates with upload and ACME ordering, DNS and time zone, and reboot or shutdown refused while guests run unless forced with a written reason.
- [x] WMI-2634 — Proxmox cluster administration: HA groups and resources, replication jobs and pools added and removed with typed names, PCI and USB resource mappings, join information, and datacenter options limited to a safe list.
- [x] WMI-2635 — Proxmox host configuration backups captured through each node's agent on a schedule, before changes and on demand, encrypted by default and kept 30 per node, with drift between captures, nodes not covered, an optional Git copy without secrets once an administrator picks a repository, file reads that need a recent sign-in and an audited written reason, restore drills, and a rebuild runbook drafted from a capture.
- [x] WMI-2636 — Proxmox notifications received through a webhook target and matcher WeManageIt installs with a sealed secret: backups, replication, fencing, package updates and system mail become alerts that resolve on success, unknown types are kept and marked, and delivery, refusals and recent notifications are shown.
- [x] WMI-2640 — Proxmox metrics recorded in Observe with each poll (nodes, guests, storage and ZFS pools, with cluster, node and guest labels), and a guest Metrics tab charting CPU, memory, network and disk throughput that opens in Explore.
- [x] WMI-2641 — Proxmox monitoring: node checks of pending updates, disk health, ZFS pools and certificate dates, and separate alert types for stopped guests, missing backups, waiting updates, disk health, certificates, template age and capacity, each with its threshold under Monitoring.
- [x] WMI-2642 — Proxmox capacity per node and storage: allocation against capacity with configurable overcommit limits, hourly samples kept 35 days with a forecast of when each fills, and rightsizing suggestions for review.
- [x] WMI-2643 — A will-it-fit check in the Proxmox create, clone and migrate dialogs: the node afterwards, the limits it would pass, and whether the guest fits.
- [x] WMI-2644 — Proxmox costs per guest: each node's monthly cost from Cost Tracking shared by allocated cores and memory, average use, equal or fixed shares, grouped by tag, pool or node, with idle and oversized guests marked and a CSV export.
- [x] WMI-2646 — Expose through the proxy on each Proxmox guest and in the create wizard: internal only by default, private behind the proxy's sign-in and groups, or public with a reason, published through a connected reverse proxy plugin with the rights of Proxmox, Network Paths and the proxy checked, the tunnel pickup shown, and the intent recorded in Network Paths.
- [x] WMI-2647 — An outbound path per provisioning profile, with a Network Paths finding when a guest's way out differs from its profile.
- [x] WMI-2652 — Change or remove a Proxmox guest's exposure: the proxy updates its resource in place or removes it, failed removals alert, exposures follow the guest's identity and are removed when the guest is gone, and queued requests expire after configurable hours.
- [x] WMI-2975 — Removing a Proxmox guest's exposure withdraws the Network Paths intent it recorded, and deleting a guest through WeManageIt marks and removes its exposures at once instead of waiting for the orphan scan.
- [x] WMI-2627 — Alert when a guest's snapshots use a large share of a storage: a percentage under Guest Settings, measured on ZFS and LVM-thin storage by each node Server's agent without changing anything.
- [x] WMI-2616 — Add a guest made by the create wizard to a Proxmox backup job as part of the creation (a job for every guest covers it already; a pool job gets a warning); its Server is linked by the inventory once it enrols.
- [x] WMI-2617 — Declare a new guest's exposure through the proxy at creation, or mark it internal only.
- [x] WMI-2618 — A Flow step (Create Proxmox Guest, after an Approval, internal only) and MCP read tools (plan a guest, list creations) for Proxmox provisioning.
- [x] WMI-2971 — Proxmox firewall screens for editing a rule (every field, typed confirmation), security groups (add, open as a level, delete when empty), IP sets (add, entries in and out, delete) and aliases (add, change address with typed confirmation, delete) at the datacenter and each guest.
- [x] WMI-2972 — MTU and VLAN-aware fields on the Proxmox node network form, with both shown in the interface list.
- [x] WMI-2973 — Proxmox notifications on the cluster's Overview for administrators: errors and warnings of the last 24 hours, the five latest, and a way to the full list or to install the webhook.
- [x] WMI-1344 — Existing cloud servers imported into Inventory with provider, location, type and price, linked to the agent host.
- [x] WMI-1342 — Provider connections with their own credentials for Hetzner Cloud, DigitalOcean and OVHcloud (project, user, password and regions). Tests: `internal/modules/cloud` TestAdapters, TestOVHSignIn, TestEndpointsFixed.
- [x] WMI-1343 — Common provider operations: servers (list, create, rebuild, resize, snapshot, delete), SSH keys, firewalls, networks, volumes, locations, server types with prices, images and IP addresses. Tests: `internal/modules/cloud` TestAdapters, TestResources, TestServerActions, TestStopResizeStart; `web/tests/cloud-screens.mjs`.
- [x] WMI-1346 — Cost model per server type, snapshot and volume, with costs by provider, tag, customer and game. Tests: `internal/modules/cloud` TestSpend, TestPoolRails, TestDestroyWithSnapshot; `web/tests/cloud-screens.mjs`.
- [x] WMI-1347 — Create Server on one page: provider, location, size, image, SSH keys, firewall template, network, tags, role and count, with a summary of cost and limits. Tests: `internal/modules/cloud` TestCreateSeveral, TestFirewallTemplates; `web/tests/cloud-screens.mjs`.
- [x] WMI-1348 — Generated cloud-init installs the agent with a single-use enrolment token, baseline hardening, time sync and firewall defaults, with a timeout and cleanup when enrolment fails. Tests: `internal/modules/cloud` TestUserData, TestBaseline, TestEnrolmentDeadline.
- [x] WMI-1349 — Optional steps after a server is ready, run by a Flow with templates: a DNS record through the Cloudflare plugin, a Pangolin route, an Ansible or IaC step; the server is in the Inventory once its agent enrols. Tests: `internal/modules/cloud` TestServerFlow; `internal/modules/flows` TestFlowTemplates; the Cloudflare and Pangolin plugin tests.
- [x] WMI-1350 — Lifecycle actions: power, reboot, rescue mode, rebuild, resize with a downtime warning, snapshot and backup schedule. Tests: `internal/modules/cloud` TestServerActions, TestStopResizeStart, TestSnapshotSchedule; `web/tests/cloud-screens.mjs`.
- [x] WMI-1351 — Destroy with a protection flag, deletion approvals and a cost-capped snapshot before delete. Tests: `internal/modules/cloud` TestDestroyWithSnapshot, TestDestroy, TestApprovals; `web/tests/cloud-screens.mjs`.
- [x] WMI-1352 — Flow nodes: Create Cloud Server, Wait For Agent, Destroy Cloud Server, Resize, Snapshot and Get Prices. Tests: `internal/modules/cloud` TestFlowSteps; `internal/modules/flows` TestCloudNodes; `internal/server` TestFlowCloud.
- [x] WMI-1367 — Ephemeral servers with a time to live and automatic destroy, for recovery drills and CI runners. Tests: `internal/modules/cloud` TestTimeToLive, TestDrillTeardownExempt; `internal/server` TestFlowCloud.
- [x] WMI-1345 — Unmanaged (no agent) and untagged cloud servers flagged.
- [x] WMI-1362 — `wmi_pool_*` metrics, and alerts for failed scale actions and pools at their maximum.
- [x] WMI-1363 — Spend by connection, provider, pool, tag, customer and game, month to date against its limit, with a forecast and the margin of each server from revenue a Flow reports. Tests: `internal/modules/cloud` TestSpend; `web/tests/cloud-screens.mjs`.
- [x] WMI-1364 — Orphan detection: billed resources not in Inventory or untagged, idle servers, snapshot and volume sprawl and unused IP addresses, with cleanup proposals through Approvals. Tests: `internal/modules/cloud` TestFindings, TestIdle, TestQuotasAndUnused, TestOneResourceDeletePath; `web/tests/cloud-screens.mjs`.
- [x] WMI-1365 — Provider quota monitoring and alerts. Tests: `internal/modules/cloud` TestQuotasAndUnused; `web/tests/cloud-screens.mjs`.
- [x] WMI-1366 — Invoice import (CSV or API) to reconcile cost estimates. Tests: `internal/modules/cloud` TestInvoices, TestBillAmount, TestGuessInvoiceColumns; `web/tests/cloud-screens.mjs`.
- [x] WMI-1369 — `wmi cloud` CLI, MCP read tools and propose-only assistant helpers. Tests: `internal/cli` TestCloudReadsOnly; `internal/modules/mcp` TestCloudToolsOnlyRead, TestCloudPropose.
- [x] WMI-4583 — Built-in steps that update a new Proxmox guest and install packages on it. Tests: `internal/modules/proxmox` TestBuiltinSteps, TestInstallPackages, TestSetupUpdateRestarts; `internal/server` TestProxmoxBuiltinSteps.
- [x] WMI-4584 — Proxmox guests without an agent can be onboarded. Tests: `internal/server` TestProxmoxOnboardWithoutAgent.

#### Traefik

[Traefik](TRAEFIK.md)

- [x] WMI-3600 — Traefik connections, one per instance: version 2 or 3 found from its API, reached directly or through a server's agent, a private address refused until allowed, sign-in kept and added by Core, and a connection test that tries each part.
- [x] WMI-3601 — Traefik explorer: HTTP, TCP and UDP routers, services, middlewares, entry points and providers, searched and filtered, with errors, server health and who keeps each object.
- [x] WMI-3602 — A router's path: each middleware in order with chains opened, the service, and the servers behind weighted, mirroring and failover services.
- [x] WMI-3603 — Traefik routes matched to containers by label, address, name and published port, on the container's page and in the exposure map; routers in the service map and in search.
- [x] WMI-3604 — Overview of what needs attention: errors, services with every server down, open routers, routers with the same rule, overrides out of date and certificates to renew.
- [x] WMI-3605 — Middleware templates shipped as YAML, from rate limits and allow lists to security headers, authentication, redirects, chains and error pages, with every setting checked before it is written.
- [x] WMI-3606 — Change plans for Traefik: several changes staged together, shown as a difference with secrets hidden, bound to a digest so a plan changed after review or approval is refused.
- [x] WMI-3607 — Applying a Traefik plan writes one file of WeManageIt's own, proves Traefik loaded that revision, and puts the earlier file back when an object has errors or a working router stops.
- [x] WMI-3608 — Outside edits of WeManageIt's Traefik file found before a plan is applied, one plan applied at a time, a backup beside the file, and undo with a new plan.
- [x] WMI-3609 — Traefik plans exported as YAML with a marker for each secret, and an export-only connection that marks a plan applied once Traefik runs it.
- [x] WMI-3610 — Opt-in import of a middleware from a hand-written Traefik file as a copy; files people wrote are never edited, and middlewares that may hold secrets are not imported.
- [x] WMI-3611 — Traefik routers and services: load balancer, weighted, mirroring and failover, health checks, sticky sessions, host name passing, and server transports with a warning when any certificate is taken.
- [x] WMI-3612 — Middlewares attached to a route kept elsewhere through an override that keeps every middleware it had, leaves the original alone, and is marked out of date when the original changes.
- [x] WMI-3613 — Rule tester for Traefik 2 and 3 rules: which router answers a request and why the others do not, ties and answers that depend on the client's address said, a new rule tried before it exists, and patterns matched in time that grows only with their size.
- [x] WMI-3614 — Traefik traffic from its metrics: request rate, server errors and answer times by router and service, with alerts on error rate and slow answers.
- [x] WMI-3615 — Traefik alerts for an instance that does not answer, router errors, services with every server down, certificates, overrides, and a file changed outside or not put back, kept while Traefik is away and resolved after.
- [x] WMI-3616 — Traefik plugins added, changed and removed in the static configuration at exact versions, from built-in entries or an operator's own list; only the changed lines move, and a file that cannot be changed safely is left alone.
- [x] WMI-3617 — Static Traefik changes run only in a set maintenance window, with their own right, switch and approval; Traefik is restarted and checked, and the earlier file is put back when a route is lost.

#### Addresses, networks and racks

[Network inventory](NETWORK-INVENTORY.md)

- [x] WMI-3530 — Prefixes with hierarchy, roles and status, and addresses that are assigned, reserved, in a DHCP range or free, for IPv4 and IPv6.
- [x] WMI-3531 — Routing domains, so tenants and networks may use overlapping prefixes.
- [x] WMI-3532 — The next free address of a prefix as a reservation, through an idempotent API for Flows, cloud pools and templates.
- [x] WMI-3533 — Rights per prefix and site, audited changes with before and after, and deletes that list what depends on them.
- [x] WMI-3534 — Agents report interfaces, addresses, routes and neighbours, which fill the address records.
- [x] WMI-3535 — Unknown addresses, duplicates, overlapping prefixes, stale records and assigned addresses nobody has seen are flagged.
- [x] WMI-3536 — Cloud servers register their addresses, and DHCP leases import through a plugin.
- [x] WMI-3537 — VLANs and VLAN groups.
- [x] WMI-3538 — Sites, racks and devices with role, type, serial and asset tag, on top of Inventory.
- [x] WMI-3539 — Interfaces, cables, links and power feeds.
- [x] WMI-3540 — Rack elevation view, prefix tree with use bars and VLAN map.
- [x] WMI-3541 — Forward and reverse DNS records through DNS plugins, with approvals and a drift report.
- [x] WMI-3542 — CSV and JSON import and export, and importers for NetBox and phpIPAM.
- [x] WMI-3543 — Topology map from discovered links and cables, and search by address, MAC and name.
- [x] WMI-3544 — Network pages in Inventory under Sections, with API, CLI and MCP.

#### Linux workstations and devices

[Devices](DEVICES.md)

- [x] WMI-3570 — Agent profiles for servers and workstations, chosen at enrolment, with time-limited codes and an approval queue.
- [x] WMI-3571 — Device inventory: hardware, system, packages, services, sessions, disk encryption, secure boot and restart needed, in a schema that is not tied to Linux.
- [x] WMI-3572 — Devices that are often offline catch up when they return.
- [x] WMI-3573 — Device groups with policies for scripts, baselines and software that must or must not be present.
- [x] WMI-3574 — Patch state per device, and ordered patch runs in maintenance windows with restart handling.
- [x] WMI-3575 — Approved scripts on devices and groups, through Actions, Procedures and Approvals.
- [x] WMI-3576 — Remote assistance for Linux desktops with a consent question, a visible session indicator, optional recording and audit.
- [x] WMI-3577 — Privacy defaults for personal devices, and a guide to what the agent can see.
- [x] WMI-3578 — Asset lifecycle: owner, purchase, warranty, status, cost centre, notes and documents, with expiring warranty reports.
- [x] WMI-3579 — Agent capability negotiation, a command schema independent of the shell, and a written plan for other operating systems.
- [x] WMI-3580 — Devices pages under Infrastructure and Sections, with API, CLI and MCP.

#### Windows computers

[Windows computers](WINDOWS.md)

Tested with stand-ins for Windows' own tools. Nothing here has been tried on a real Windows computer yet.

- [x] WMI-4560 — Windows 10, 11 and Windows Server 2019, 2022 and 2025 connect with a PowerShell command or an MSI, which check the signed release and set up the agent as a service. Tests: `internal/modules/agents` TestWindowsInstallerIsServed, TestWindowsInstallCommand, TestWindowsSignatureCheck; `internal/winagent` TestFlags, TestCode.
- [x] WMI-4561 — Windows hardware, drives, programs, services, protection and support dates on a device's page. Tests: `internal/agent` TestWindowsInventory, TestWindowsFacts; `internal/modules/devices` TestSupportOf.
- [x] WMI-4562 — Security policies that ask Windows for an up-to-date antivirus, a firewall on every network and a version that still gets updates. Tests: `internal/modules/devices` TestWindowsSecurityPolicy.
- [x] WMI-4563 — Windows updates checked, reviewed, installed and verified after a restart with the same plans and windows as Linux packages, and a group's choice of who decides when. Tests: `internal/server` TestWindowsUpdates; `internal/agent` TestWindowsUpdate, TestWindowsUpdatePolicyKeepsOffOthers; `internal/modules/devices` TestUpdatesByGroup.
- [x] WMI-4564 — Windows services, scheduled tasks, processes and event logs read and changed live. Tests: `internal/agent` TestWindowsLive; `internal/modules/devices` TestLive.
- [x] WMI-4565 — PowerShell and Command Prompt terminals, PowerShell scripts, a file manager that keeps protected folders closed, and the computer's own Remote Desktop, with no open port. Tests: `internal/hostinfo` TestWindowsProtected; `internal/server` TestRemoteAccessGraphical; on Windows only, `internal/terminal` TestConsole and `internal/agent` TestHostScriptJob.
- [x] WMI-4566 — Backups of Windows computers from a shadow copy, with restic fetched by the agent. Tests: `internal/agent` TestWindowsRestic, TestWindowsPaths, TestWindowsNoShadowCopy.
- [x] WMI-4567 — Windows Firewall read on the Firewall pages, and rule sets applied to it with preview, confirmation and automatic rollback. Tests: `internal/agent` TestWindowsFirewall, TestWindowsFirewallOff; `internal/fwrules` TestWindowsRulesKeepTheOrder, TestWindowsIsolation, TestWindowsRefuses.
- [x] WMI-4568 — Vulnerabilities of Windows, Edge and common programs, with the update that fixes each. Tests: `internal/server` TestWindowsVulnerabilities.
- [x] WMI-4569 — A Windows security baseline in Compliance and Assessments. Tests: `internal/modules/compliance` TestWindowsChecks.
- [x] WMI-4570 — Windows sign-ins and account changes sent to Observe in one language, for the starter detection rules. Tests: `internal/agent` TestWindowsSignIns, TestEventLog.
- [x] WMI-4571 — Local accounts, server roles, program updates, IIS, Hyper-V, Active Directory and SQL Server on a Windows device's page. Tests: `internal/agent` TestWindowsExtra.
- [x] WMI-4572 — Docker on Windows through the agent. Tests: on Windows only, `internal/agent` TestDockerPipe.
- [x] WMI-4573 — Proxmox guests made from a Windows template, with their name, address, disk, console password and agent. Tests: `internal/server` TestProxmoxWindowsGuest.

#### Production readiness

[Readiness](READINESS.md)

- [x] WMI-3227 — Readiness checks per service: owner, monitoring, routed alerts, runbook, recent backup, restore test, memory limit, health check, critical vulnerabilities, exposure, TLS, documentation, on-call and service level.
- [x] WMI-3260 — Readiness check for secret rotation, once WeManageIt manages a service's secrets.
- [x] WMI-3228 — Scorecards with weighted levels named by the operator, the trend, and what is missing with a link to fix it.
- [x] WMI-3229 — Readiness exemptions with a reason and an expiry.
- [x] WMI-3230 — **Readiness** page: a heatmap by team and tier, top gaps, services that slipped this week, and export.
- [x] WMI-3231 — Custom readiness checks from inventory fields or a Flow that answers pass or fail.
- [x] WMI-3232 — An optional rule that services of a tier must reach a level, which raises alerts (that Work can turn into tasks) or blocks deployments, approved ones too, only when chosen.
- [x] WMI-3233 — Readiness in the API, CLI and MCP, with rights, audit, a Flow node, a dashboard widget and tenant isolation.

### Automation

#### Jobs & Executions

[Jobs & Executions](JOBS.md)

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
- [x] WMI-0980 — Persist structured script/flow results and expose safe input inspection beyond existing encrypted job snapshots, state and logs.
- [x] WMI-0982 — Route scripts, flows and steps to tagged worker queues.
- [x] WMI-0984 — Expose structured application-defined progress events beyond existing streamed execution logs.
- [x] WMI-0986 — Debounce redundant pending jobs.
- [x] WMI-0987 — Prioritize workflow steps.
- [x] WMI-0988 — Restart deployed flows from selected nodes and versions.
- [x] WMI-0989 — Delete selected step arguments, logs and results after use.
- [x] WMI-1003 — Add runnable and date-range history filters beyond the existing status/type filters.
- [x] WMI-1004 — Inspect structured inputs/results for future workflow runtimes; existing executions already show output and failures.
- [x] WMI-1007 — Measure per-run peak memory usage alongside existing job duration.
- [x] WMI-1008 — Mark failed runs as resolved.
- [x] WMI-1009 — Inspect server and worker service logs in the UI.
- [x] WMI-1010 — Search job and service-log content.
- [x] WMI-1011 — Configure run-history retention with no edition limits; severity-based log retention is WMI-1102.
- [x] WMI-4085 — A header button counts, lists and reopens a person's own running and just finished executions, and a polite notice on any page says when one whose window is closed succeeded or failed.

#### Actions

[Actions](ACTIONS.md)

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
- [x] WMI-1199 — Action editor with a test-inputs panel and a run panel; a fixed language per saved Action with copies in another language; and a supported-language matrix with test evidence (`/api/actions/languages`).

#### Action runtimes

[Actions](ACTIONS.md#runtimes)

- [x] WMI-0687 — Add Bun and Node.js JavaScript/TypeScript runtimes; Deno TypeScript Actions are already implemented.
- [x] WMI-0688 — Execute Python scripts.
- [x] WMI-0689 — Execute Go scripts.
- [x] WMI-0690 — Execute Rust scripts.
- [x] WMI-0691 — Execute PHP scripts.
- [x] WMI-0692 — Execute C# scripts.
- [x] WMI-0693 — Execute Java scripts.
- [x] WMI-0694 — Execute Ruby scripts.
- [x] WMI-0695 — Execute R scripts.
- [x] WMI-0696 — Execute Bash scripts.
- [x] WMI-0697 — Execute PowerShell scripts.
- [x] WMI-0698 — Execute Nushell scripts.
- [x] WMI-0699 — Run SQL against PostgreSQL, MySQL, BigQuery and Snowflake.
- [x] WMI-0700 — Use DuckDB for analytical SQL.
- [x] WMI-0701 — Native Microsoft SQL Server and Oracle SQL runtimes.
- [x] WMI-0702 — Run Ansible playbooks.
- [x] WMI-0703 — Run container images as script workloads.
- [x] WMI-0705 — Run Chromium-based browser automation from scripts.

#### Action inputs, drafts and results

[Actions](ACTIONS.md#inputs-and-main-functions)

- [x] WMI-0707 — Infer runnable parameters from a script's main function.
- [x] WMI-0708 — Generate input forms automatically from script and flow schemas.
- [x] WMI-0709 — Customize input labels, descriptions, defaults and required fields.
- [x] WMI-0710 — Support typed and nested inputs through JSON Schema.
- [x] WMI-0711 — Select typed resources through generated input forms.
- [x] WMI-0712 — Preview and test scripts before deployment.
- [x] WMI-0713 — Save drafts separately from deployed scripts.
- [x] WMI-0714 — Render results as tables, images, HTML and other rich displays.
- [x] WMI-0715 — Use Actions as Procedure steps, app backends and Flow steps; `POST /api/actions/{id}/call` runs an Action and returns its result.

#### Action dependencies

[Actions](ACTIONS.md#dependencies)

- [x] WMI-0716 — Extend automatic dependency resolution beyond existing Deno/npm/jsr imports to the additional supported runtimes.
- [x] WMI-0717 — Generate dependency lockfiles with pinned versions for reproducible deployed scripts.
- [x] WMI-0719 — Add dependency caching for new worker runtimes; Core already caches Deno imports.
- [x] WMI-0720 — Manage shared dependency definitions at workspace level.
- [x] WMI-0721 — Import common logic from other workspace scripts.
- [x] WMI-0722 — Generate metadata and lockfiles during local development.
- [x] WMI-0723 — Install dependencies from private package registries.
- [x] WMI-0724 — Distribute dependency caches through S3.
- [x] WMI-0725 — Deploy bundled codebases.

#### Procedures

[Procedures](PROCEDURES.md)

- [x] WMI-0158 — Combine many actions into one workflow.
- [x] WMI-0159 — Compose deploy/lifecycle, Git sync/deploy, image pull, image build and database backup steps.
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

#### ChatOps

[ChatOps](CHATOPS.md)

- [x] WMI-3400 — Connections to Discord, Slack, Telegram, Matrix and Mattermost, each with its own bot, its tokens in the sealed store and never returned, and chat servers on private addresses only where an administrator allows it.
- [x] WMI-3401 — Every message from a chat platform verified before it is read: signatures, tokens and timestamps per platform, a replay window, and repeated deliveries ignored.
- [x] WMI-3402 — Chat accounts linked to WeManageIt accounts with a one-time code made in the app, never by display name, with unlinking by the person or an administrator.
- [x] WMI-3403 — A list of allowed channels per connection, with the groups of commands each channel may use and the Actions and Procedures it may run.
- [x] WMI-3404 — Commands run with the linked person's permissions, in the connection's tenant, and stop working when the account is disabled or loses access.
- [x] WMI-3405 — Commands for server and container status, open alerts, who is on call, and a small chart from Observe.
- [x] WMI-3406 — Acknowledge, silence and resolve alerts from chat, with commands or buttons.
- [x] WMI-3407 — Restart containers and run allowed Actions and Procedures with parameters from chat, after a confirmation in the app with a recent sign-in or, where the connection allows it, in the channel. Changes from Mattermost, which does not prove who asks, are always confirmed in the app.
- [x] WMI-3408 — Approve or deny Approvals from chat, with a confirmation, under the same rules as in the app.
- [x] WMI-3409 — Create Work issues from chat.
- [x] WMI-3224 — Acknowledge, resolve and page on-call by chat command.
- [x] WMI-3410 — Alert messages with buttons from the ChatOps Channel kind, updates in the message's thread, and the first message edited when the alert resolves.
- [x] WMI-3411 — Every command recorded in the ChatOps activity, and every change in the audit log as the person's with the chat platform, channel and account.
- [x] WMI-3412 — Rate limits per chat account, channel and connection, an optional list of source addresses, and secrets masked in everything sent to chat.
- [x] WMI-3413 — ChatOps inside tenants: a tenant's own connections on public addresses, kept apart from other tenants.
- [x] WMI-3414 — The ChatOps page: connections with setup steps, a test message, linked accounts, requests that wait for a confirmation, and activity.
- [x] WMI-4446 — Your own chat commands that run an Action, a Procedure or a Flow or post a saved reply, with typed inputs, channels, a WeManageIt group, a wait between uses and a choice of who sees the answer.
- [x] WMI-4447 — Drafts for ChatOps commands and messages, published with a recent sign-in, with kept versions that can be restored.
- [x] WMI-4448 — Designs for alerts, answers, confirmations and errors in chat, with a preview, a test message, and alert buttons that run your commands or start a Runbook.
- [x] WMI-4449 — Commands from chat confirmed by a second person.
- [x] WMI-4450 — Try a chat command as a linked person in a channel, step by step, without running it.
- [x] WMI-4451 — CI Pipelines: the pipelines of every connected GitLab, GitHub, Gitea and Forgejo project in one live view, by what is happening or by project.
- [x] WMI-4452 — Each person's own choice of CI projects and layout, with projects that join when the person starts a pipeline in them.
- [x] WMI-4453 — Retry, cancel and approve CI pipelines, and read the end of a job's log.
- [x] WMI-4454 — Suggestions while typing a chat command, and forms for what a command still needs, from what the person may see.
- [x] WMI-4455 — Chat commands for logs, starting and stopping containers, deploying, backing up, image updates, silences, incidents and Kill Switches.
- [x] WMI-4456 — Chart pictures in chat, for the chart command and for alerts about CPU, memory or disk.
- [x] WMI-4457 — Command packs, your own names for built-in commands, and chat commands exported to and read from a file.
- [x] WMI-4458 — The end of an execution told to whoever started it from chat, and a button that starts the Runbook linked to an alert.
- [x] WMI-4459 — Status boards in chat: one message kept up to date, with the servers, monitors, alerts, incidents and on-call people you choose.
- [x] WMI-4460 — Reports in chat every day, on weekdays, weekly or when the on-call shift changes.
- [x] WMI-4461 — A public status command for people without an account, which shows only what a public status page shows.
- [x] WMI-4462 — Private messages from the bot about your approvals, on-call shifts, failed executions and Work notices, chosen by each person.
- [x] WMI-4463 — A Work issue made from a chat message, from the message's menu on Discord and Slack.
- [x] WMI-4464 — Words people send that are no command, shown with a button to make one.
- [x] WMI-4494 — Questions to the AI Assistant from chat, answered as the linked person with what that person may see, reading only.
- [x] WMI-4495 — Discord roles that narrow who may use a chat command.
- [x] WMI-4496 — Connections to Discord and Slack that WeManageIt opens itself, so that chat works without a public address.
- [x] WMI-4497 — Incident rooms in chat: a thread or a channel for each incident, with its updates, notes written from chat, and a summary at the end.
- [x] WMI-4498 — Microsoft Teams as a chat platform, with an app package to upload, forms, buttons and answers only the person sees.
- [x] WMI-4499 — Google Chat as a chat platform, with forms, buttons and answers only the person sees.
- [x] WMI-4500 — A tenant's own bot, shaped by the tenant: its commands, message looks, boards and reports of its servers, and what each channel allows.

#### Schedules

[Schedules](SCHEDULES.md)

- [x] WMI-0170 — Run Procedures on persistent schedules.
- [x] WMI-0171 — Run Actions on schedules.
- [x] WMI-0172 — Five-field cron recurrence, next-run previews, enable/disable, atomic submission and linked history.
- [x] WMI-0174 — Configurable IANA timezone with embedded timezone data and DST tests.
- [x] WMI-0764 — Build schedules through a simplified visual interface.
- [x] WMI-0766 — Configure primary and additional schedules for a runnable.
- [x] WMI-0767 — Set distinct arguments for each schedule.
- [x] WMI-0769 — Queue one-time execution for a future date.
- [x] WMI-0770 — Poll external systems with scheduled trigger scripts.
- [x] WMI-0771 — Use validation scripts to dynamically skip scheduled runs.
- [x] WMI-0772 — Display a unified future-run timeline alongside existing past execution history.
- [x] WMI-0773 — Invoke schedule error handlers.
- [x] WMI-0774 — Invoke recovery handlers after scheduled failures recover.

#### Flows

[Flows](FLOWS.md)

- [x] WMI-0726 — Build workflows with a visual graph editor.
- [x] WMI-0727 — Combine steps written in different supported languages.
- [x] WMI-0728 — Pass flow inputs and previous step outputs into later steps.
- [x] WMI-0729 — Reuse nested flows as subflows.
- [x] WMI-0730 — Expand subflows for inspection and navigation.
- [x] WMI-0731 — Choose conditional branches.
- [x] WMI-0732 — Execute parallel branches.
- [x] WMI-0733 — Iterate steps with for loops.
- [x] WMI-0734 — Repeat steps with while loops.
- [x] WMI-0735 — Configure step retries.
- [x] WMI-0736 — Set individual step timeouts.
- [x] WMI-0737 — Handle failures through flow error handlers.
- [x] WMI-0738 — Stop or break execution conditionally.
- [x] WMI-0739 — Return a response early while subsequent steps continue asynchronously.
- [x] WMI-0740 — Suspend execution for timed delays.
- [x] WMI-0741 — Cache step results.
- [x] WMI-0742 — Mock steps with pinned results during testing.
- [x] WMI-0743 — Annotate workflows with Markdown sticky notes.
- [x] WMI-4320 — The Flow builder in full screen, node categories that fold and stay folded, and Ctrl-drag to select several nodes
- [x] WMI-0744 — Group and collapse related steps.
- [x] WMI-0745 — Move, duplicate and delete multiple selected nodes.
- [x] WMI-0746 — Represent workflows in the serializable OpenFlow format.

#### Durable workflows

[Actions](ACTIONS.md#durable-workflows)

- [x] WMI-0747 — Author orchestration in TypeScript.
- [x] WMI-0748 — Author orchestration in Python.
- [x] WMI-0749 — Use checkpoint/replay orchestration for durable execution.
- [x] WMI-0750 — Call scripts and workflows from code-defined orchestration.
- [x] WMI-0751 — Compose parallel work from code.
- [x] WMI-0752 — Inspect code-defined workflow execution in run history.
- [x] WMI-0753 — Generate a live workflow diagram from orchestration code.
- [x] WMI-0754 — Suspend durable sleeps and waits without occupying a worker.

#### Approvals

[Approvals](APPROVALS.md)

- [x] WMI-0755 — Pause workflows until an external approval or resume event.
- [x] WMI-0756 — Resume or cancel waiting workflow execution.
- [x] WMI-0757 — Pass approval responses into subsequent steps.
- [x] WMI-0758 — Collect structured data with approval forms.
- [x] WMI-0759 — Display interactive prompts during execution.
- [x] WMI-0760 — Require approvers to authenticate.
- [x] WMI-0761 — Disallow self-approval.
- [x] WMI-0762 — Restrict approvals to specified groups.
- [x] WMI-3040 — Rejecting an approval needs a person in the app with their own role, as approving does, for every kind (API keys, run and plugin tokens and AI clients refused wherever they could not approve); no recent sign-in, and the requester may still withdraw.
- [x] WMI-3041 — Require Recent Sign-In on Flow approval nodes, off by default; Run Action, Run Procedure, Stack, Run Command on Server and Create Proxmox Guest force it on and show it locked.
- [x] WMI-4190 — A Flow step, CrowdSec: Ban Address, that bans an address or range for a while and with a reason on chosen Servers and connections after an Approval, with the right, protected addresses, requests and audit of the CrowdSec page.
- [x] WMI-4194 — Ban Without an Approval on CrowdSec: Ban Address, off by default: turned on by an administrator after a recent sign-in, with limits on bans per hour, duration, types and ranges; bans outside them ask for an Approval, protected addresses and the CrowdSec approval policy still apply, and Activity names who allowed each ban.
- [x] WMI-3626 — An installation's only administrator may approve their own plugin action or guarded change with a recent sign-in, a written reason, an audit entry and a notice, once that is turned on under Approvals (off by default, and changing it is held the same way); a second administrator's approval stays required as soon as there is one.
- [x] WMI-3628 — The only administrator's own approval is refused for a set number of days (7 by default) after another administrator was suspended, demoted, deleted or otherwise removed by any means, needs an Alerter whose test notice arrived, and does not happen unless its audit entry and notice are kept first.

#### Delivery metrics

[Delivery Metrics](DELIVERY-METRICS.md)

- [x] WMI-3672 — Finished deployments of Stacks, GitOps syncs and containers taken from the change ledger, once each, with history from before the feature.
- [x] WMI-3673 — Webhook sources for GitLab, GitHub and any other pipeline, each with a sealed secret shown once and rotated in one step, checked in constant time, with limits on size and rate.
- [x] WMI-3674 — Deployment frequency, lead time for changes, change failure rate and time to restore, each against the same length of time before, by service, team and environment.
- [x] WMI-3675 — Definitions in the settings: kinds of execution, production environments, what makes a failed change, the time window for incidents and unhealthy Stacks, severity and time zone. They apply to the past too.
- [x] WMI-3676 — Rollbacks, hotfixes, incidents and unhealthy Stacks matched to the deployment before them, with late and repeated events counted correctly.
- [x] WMI-3677 — Trends by day, week or month in the chosen time zone, and the spread of lead and restore times.
- [x] WMI-3678 — Every number opens the deployments or incidents it is made of, with a CSV export.
- [x] WMI-3679 — Services renamed, given a team and an environment, and counted as one when a pipeline and a Stack deploy the same thing.
- [x] WMI-3680 — Reference ranges shown as guidance, only from five events on.
- [x] WMI-3681 — A Delivery metrics dashboard widget and a weekly report to the Alerters.
- [x] WMI-3682 — No person is stored or shown; numbers cover only services the caller may read, with a right to manage, audited changes, and the API, CLI, client library and read-only MCP operations.

#### Change Calendar

[Change Calendar](CHANGE-CALENDAR.md)

- [x] WMI-1300 — Change Calendar: past changes from a ledger and planned changes (Schedules, waiting package, remediation and GitOps runs, open Runbook runs) with freeze, maintenance and allow windows, in Month, Week, Day and Agenda views.
- [x] WMI-1301 — Freeze windows, one-off or recurring, scoped to Servers, Stacks, tags or environments and to classes of change, that block changes, require an approved change request or warn; automatic changes wait or are skipped.
- [x] WMI-1302 — Emergency freeze overrides with a reason and optional incident, audited, alerted and revocable.
- [x] WMI-1370 — A personal subscription URL per person, with a long random token stored hashed and shown once with Copy, Regenerate and Revoke; administrators can revoke tokens.
- [x] WMI-1371 — The feed is built with the token owner's rights on every request, leaving out changes on Servers or Stacks they cannot read.
- [x] WMI-1372 — Feed contents: freeze windows expanded into occurrences, planned changes, maintenance and allow windows, change requests and emergency overrides, filtered by class, scope and kind with a URL builder.
- [x] WMI-1373 — Valid RFC 5545 output with stable UIDs, sequences, time zones, all-day events and escaped, folded text; generic titles that never carry secret-bearing text, and a link back to the change.
- [x] WMI-1374 — Short caching with an ETag and refresh hint, a rate limit per token, and last-used time.
- [x] WMI-1375 — Token creation, regeneration and revocation audited.
- [x] WMI-1376 — A Subscribe button on the Change Calendar page, `wmi changes ical-token create|revoke` and the API.

#### HTTP routes and webhooks

[HTTP routes](HTTP-ROUTES.md)

- [x] WMI-0775 — Expose dedicated script/flow HTTP endpoints beyond the existing generic run API, with endpoint-level policy and input schemas.
- [x] WMI-0776 — Accept generic asynchronous webhook-triggered script/flow jobs; existing signed Git/Procedure webhooks already return executions.
- [x] WMI-0777 — Run webhooks synchronously and return the result.
- [x] WMI-0778 — Authenticate webhook calls with scoped tokens.
- [x] WMI-0779 — Define custom HTTP route paths and methods.
- [x] WMI-0780 — Map request payloads into runnable arguments.
- [x] WMI-0781 — Transform incoming requests with preprocessors.
- [x] WMI-0782 — Serve static content through HTTP routes.
- [x] WMI-0783 — Stream script output using server-sent events.
- [x] WMI-0784 — Stream structured flow progress and AI-agent token/tool events; ordinary execution logs already stream.

#### Event triggers

[Triggers](TRIGGERS.md)

- [x] WMI-0785 — Trigger execution from incoming email.
- [x] WMI-0786 — Trigger execution from WebSocket messages.
- [x] WMI-0787 — React to PostgreSQL inserts, updates and deletes through logical replication.
- [x] WMI-0788 — Consume MQTT messages.
- [x] WMI-0789 — Consume Kafka messages.
- [x] WMI-0790 — Consume NATS messages.
- [x] WMI-0791 — Consume AWS SQS messages.
- [x] WMI-0792 — Consume Google Cloud Pub/Sub messages.
- [x] WMI-0793 — React to Azure Event Grid events.
- [x] WMI-0794 — Consume AMQP 0-9-1 / RabbitMQ messages.
- [x] WMI-0795 — Use native Nextcloud event integrations.
- [x] WMI-0796 — Use native Google Drive and Google Calendar event integrations.

#### Apps

[Apps](APPS.md)

- [x] WMI-0797 — Build custom React frontends.
- [x] WMI-0798 — Build custom Svelte frontends.
- [x] WMI-0799 — Scaffold apps in the browser or CLI.
- [x] WMI-0800 — Edit app source in the browser.
- [x] WMI-0801 — Develop locally with hot reload.
- [x] WMI-0802 — Run app backend scripts on workers.
- [x] WMI-0803 — Call backends through generated typed frontend functions.
- [x] WMI-0804 — Bundle and serve deployed single-page applications.
- [x] WMI-0805 — Configure application execution policies.
- [x] WMI-0806 — Query permitted data tables from applications.
- [x] WMI-0807 — Configure custom application paths.
- [x] WMI-0808 — Publish applications with anonymous access when enabled.
- [x] WMI-0809 — Isolate browser-side app code from the viewer's session.
- [x] WMI-0810 — Style applications with custom CSS and frontend libraries.
- [x] WMI-0811 — Build internal interfaces by dragging 18 components onto a page, in a builder with the page, its settings and its data together. Tests: `TestVisualApps`, `engine.test.ts`, browser `app-builder`.
- [x] WMI-0812 — Move, resize and nest components in cards, tabs, forms and dialogs, with what is in the way moving down. Tests: `TestVisualApps`, `engine.test.ts`, browser `app-builder`.
- [x] WMI-0813 — Connect component inputs to other components' outputs with formulas, which follow a rename. Tests: `TestVisualApps`, `engine.test.ts`, browser `app-builder`.
- [x] WMI-0814 — Bind components to scripts and Flows through queries; the page can start only what was deployed, by name. Tests: `TestVisualApps`, `engine.test.ts`, browser `app-builder`.
- [x] WMI-0815 — Run background queries when the page opens, when inputs change or every few seconds, keeping only the newest answer. Tests: `TestVisualApps`, `engine.test.ts`, browser `app-builder`.
- [x] WMI-0816 — Manage client-side state with steps and scripts that run in the browser. Tests: `TestVisualApps`, `engine.test.ts`, browser `app-builder`.
- [x] WMI-0817 — Access user, workspace and URL context in apps. Tests: `TestVisualApps`, `engine.test.ts`, browser `app-builder`.
- [x] WMI-0818 — Inspect component state, query results and context while building. Tests: `TestVisualApps`, `engine.test.ts`, browser `app-builder`.
- [x] WMI-0819 — Style individual components, with settings and CSS of their own. Tests: `TestVisualApps`, `engine.test.ts`, browser `app-builder`.
- [x] WMI-0820 — Apply global app CSS, with light, dark or the device's theme. Tests: `TestVisualApps`, `engine.test.ts`, browser `app-builder`.
- [x] WMI-0821 — Import custom React components with their own settings, outputs and events. Tests: `TestVisualApps`, `engine.test.ts`, browser `app-builder`.
- [x] WMI-0822 — Deliver scheduled PNG and PDF app reports through Alerters, opened with the rights of who saved them. Tests: `TestVisualApps`.
- [x] WMI-0823 — Configure a workspace default app that viewers and operators start in. Tests: `TestVisualApps`, `engine.test.ts`, browser `app-builder`.

#### Connection resources and secrets

[Connection resources](AUTOMATION-RESOURCES.md)

- [x] WMI-0912 — Typed connection resources in automation workspaces (PostgreSQL, MySQL, SQL Server, S3, Azure Blob, Google Cloud Storage, AWS, HTTP, SMTP, Redis, MongoDB), with secret fields sealed by a per-workspace key and never returned, workspace roles, folders, item permissions, the catalog and the trash.
- [x] WMI-0913 — Custom resource types described with JSON Schema (the Action inputs subset; password-format fields are secret), with a field editor and form preview.
- [x] WMI-0914 — Reuse a resource's credentials across Actions, Flow steps and app backends by name (`$res:name` arguments and resource pickers), and as a SQL Action's connection, resolved as the run's user; resources refer to other resources and to the Shared configuration values allowed for the workspace.
- [x] WMI-0919 — Resolve resources from scripts: `wmi.getResource` in Deno, the run-token API for other runtimes, and the generated client libraries; refused outside running Actions.
- [x] WMI-0920 — Hide resolved secret values (resource secrets, secret Shared configuration, secret inputs, environment bindings, SQL connections and SSH hosts) in persisted run output, on Core and on workers.
- [x] WMI-0921 — A per-workspace encryption key for resource secrets: status by fingerprint, rotation by workspace admins that re-encrypts every sealed value (resources and trash) in one transaction, and key import for administrators.
- [x] WMI-0922 — HashiCorp Vault (KV version 2) as an external secret backend, with a token or AppRole, namespaces and fields, read by resources as `$secret:<backend>/<key>` for each run and failing closed.
- [x] WMI-0923 — Azure Key Vault as an external secret backend, with Entra ID client credentials and sovereign-cloud authority hosts.
- [x] WMI-0924 — AWS Secrets Manager as an external secret backend, signed with Signature Version 4, with JSON fields and custom endpoints.
- [x] WMI-0925 — Sign in to PostgreSQL and MySQL on RDS/Aurora with AWS IAM: an RDS authentication token (presigned `connect`, 15 minutes) from an aws resource for each connection, over TLS, in SQL Actions and connection tests.
- [x] WMI-0926 — Sign in to Azure Database for PostgreSQL/MySQL and Azure SQL/SQL Server with Entra ID: an access token from an entra_id resource's client credentials for each connection (SQL Server through its driver's token connector).

#### Data tables

[Data tables](AUTOMATION-DATA-TABLES.md)

- [x] WMI-0867 — Workspace data tables backed by PostgreSQL: a workspace admin chooses one of the workspace's PostgreSQL resources, used as them and checked each time.
- [x] WMI-0868 — Database credentials managed once, in the connection resource (sealed per workspace, rotatable, from secret backends or cloud identities), never in scripts.
- [x] WMI-0869 — Query data tables from Actions, Flow steps and app backends with the run's token, as runs of operators and above.
- [x] WMI-0870 — Parameterized queries through `wmi.datatable.query` and `exec` ($1, $2 …), one statement each with a timeout and a row limit.
- [x] WMI-0871 — Database Studio: the workspace's schemas, tables and views with columns, keys and row estimates, and rows browsed in key order.
- [x] WMI-0872 — Insert, edit and delete rows by primary key in Database Studio, changing exactly one row or nothing.
- [x] WMI-0873 — Create schemas and tables, add, rename and drop columns, and rename and drop tables from forms, each previewed as SQL before it runs.
- [x] WMI-0874 — Schemas as the workspace's search path, which scopes Database Studio and resolves unqualified names.
- [x] WMI-0875 — Tables tracked as assets: reads and writes through WeManageIt counted from each statement, with the last run or person.

#### Pipelines

[Pipelines](AUTOMATION-PIPELINES.md)

- [x] WMI-0876 — Pipelines built from a folder's SQL Actions annotated with `@model`, into the workspace's data tables, with scripts that are not models listed with the reason.
- [x] WMI-0881 — Transform datasets with DuckDB: scripts and pipeline models over the workspace's storage, data tables and macro libraries. Tests: TestDuckLake, TestDuckDBWorkspace, TestDuckDBModels, pipelines.mjs.
- [x] WMI-0882 — Materialize DuckLake tables with replace, merge or append behavior, tested and published in one transaction. Tests: TestDuckLake, TestLakeScripts, TestDuckDBWorkspace.
- [x] WMI-0877 — Execution order inferred from the tables each model reads (`FROM`/`JOIN`), with tables no model builds as the pipeline's sources.
- [x] WMI-0878 — Downstream models run when their inputs change: run with downstream, and runs started when a table a model reads is written through data tables.
- [x] WMI-0879 — The pipeline graph: sources and models in dependency order, each with its materialization, rows and freshness, and an inspector with tests, contract, lineage and partitions.
- [x] WMI-0883 — A version of each published table with its row count and columns, the last five kept.
- [x] WMI-0884 — Earlier versions queried and rolled back, a rollback publishing the old rows as a new version.
- [x] WMI-0885 — SCD2 models that keep each key's history with `valid_from`, `valid_to` and `is_current`.
- [x] WMI-0886 — Column-level lineage inferred from the SQL's select list through table aliases.
- [x] WMI-0887 — Data tests before publishing: unique, not null, accepted values and relationships, with failing row counts in each run.
- [x] WMI-0888 — Contracts: the columns and types a model publishes, and the columns it requires from the tables it reads, checked before publishing.
- [x] WMI-0889 — Models partitioned by day, month or key, with the partition passed to the SQL as parameters.
- [x] WMI-0890 — Backfills of up to 366 day or month partitions, with the downstream models.
- [x] WMI-0892 — A semantic layer of canonical measures and dimensions, queried by name in a read-only transaction.
- [x] WMI-0891 — Share reusable DuckDB macro libraries.
- [x] WMI-0896 — Import existing dbt projects, from Git or a folder, for execution on workers or Docker servers, by hand or on a schedule. Tests: TestDbtProjects, web/tests/dbt-projects.mjs.
- [x] WMI-0897 — Track dbt models and their lineage, with what the last build and its tests did. Tests: TestDbtProjects, web/tests/dbt-projects.mjs.
- [x] WMI-0898 — Refresh a dbt project's model graph from the editor, after changing its SQL. Tests: TestDbtProjects, web/tests/dbt-projects.mjs.
- [x] WMI-0893 — Freshness for each model (fresh, stale or not built yet) from `@freshness`.
- [x] WMI-0894 — Stale models refreshed automatically, as the person who last saved the pipeline, with their access checked at each run.
- [x] WMI-0895 — Publication in one transaction with staging, so a failing contract or data test keeps the previous version.

#### Object storage and files

[Workspace storage](AUTOMATION-STORAGE.md)

- [x] WMI-0903 — Workspace object storage: a workspace admin chooses one of the workspace's storage resources and a prefix; reads and writes use it as them, checked each time, with the credentials kept on Core.
- [x] WMI-0904 — Store large files (up to 512 MiB each) in Amazon S3, signed with Signature Version 4, browsed, uploaded, downloaded and deleted under Automation → Storage by workspace role.
- [x] WMI-0905 — S3-compatible stores such as Cloudflare R2 and MinIO, with custom endpoints and path-style addresses.
- [x] WMI-0906 — Azure Blob Storage containers, with Shared Key authentication.
- [x] WMI-0907 — Google Cloud Storage buckets, with a service account key.
- [x] WMI-0908 — File references (`{"s3": key}`) passed between runs, Flow steps and app backends, with `wmi.storage` read, write and list helpers and the API for other runtimes.
- [x] WMI-0909 — Binary inputs and outputs: file inputs uploaded from run forms into the workspace's storage and passed as references, and file results shown as downloads.
- [x] WMI-1041 — Discover reusable community scripts, flows, apps and connection types in the Component Catalog, from the set that comes with WeManageIt and from sources administrators add. Tests: TestComponentCatalog, component-catalog.mjs.
- [x] WMI-1043 — Operate a private catalog of approved internal components, reviewed version by version. Tests: TestComponentCatalog, component-catalog.mjs.
- [x] WMI-0901 — Stream native SQL results to the workspace's storage (S3, Azure Blob or Google Cloud) as JSON, JSON Lines or CSV, with a `-- s3` comment in the script. Tests: TestSQLFiles, TestRowFile, TestWarehouseResultFiles.
- [x] WMI-0902 — Pass files in the workspace's storage into native SQL scripts, as inputs declared `(file)`. Tests: TestSQLFiles, TestFileText.
- [x] WMI-0910 — Named volumes that persist a folder between runs of Deno Actions on Core: restored before each run and saved after a successful one, up to 1 GiB each.
- [x] WMI-0911 — Stored files tracked as assets: who and which run last wrote each, how often and by which run it was read.

#### Automation workspaces

[Workspaces](WORKSPACES.md)

- [x] WMI-0678 — Unified workspace for scripts, flows, apps, agents and data pipelines.
- [x] WMI-0679 — Multiple workspaces with separate membership and configuration.
- [x] WMI-0680 — Workspace invitations and member administration.
- [x] WMI-0681 — Organize reusable items into folders with shared ownership.
- [x] WMI-0682 — Extend existing labels/tags to new script, flow, app and trigger kinds as they are implemented; resource tagging already exists at WMI-0300.
- [x] WMI-0684 — Restore deleted workspace items from a trashbin.
- [x] WMI-0685 — Search within workspace content.
- [x] WMI-0686 — Collaborative multiplayer editing in the Web IDE.

#### Workers

[Workers](WORKERS.md)

- [x] WMI-0990 — Scale execution horizontally with additional workers.
- [x] WMI-0991 — Separate worker pools by workload and available hardware.
- [x] WMI-0992 — Route jobs to GPU or high-memory machines.
- [x] WMI-0993 — Customize worker images with required binaries.
- [x] WMI-0994 — Manage worker groups and tags through the UI.
- [x] WMI-0995 — Configure worker initialization and periodic scripts.
- [x] WMI-0996 — Dedicate workers to specific scripts for higher throughput.
- [x] WMI-0997 — Automatically scale workers.
- [x] WMI-0998 — Use agent workers for remote execution.
- [x] WMI-0999 — Run native Windows workers.
- [x] WMI-1000 — Execute scripts through configured SSH hosts.
- [x] WMI-1032 — Operate separate server and worker processes (`wmi-worker`).

#### Script isolation

[Script isolation](SCRIPT-ISOLATION.md)

- [x] WMI-1024 — Process sandboxes for Deno on Core and Deno and native runs on Linux workers: bubblewrap namespaces, Deno permissions without subprocesses, a minimal environment, and refusal (never a silent fallback) where unavailable, including on workers that predate sandboxes.
- [x] WMI-1025 — Sandbox filesystem and network configuration: extra read-only and writable host paths with sensitive paths refused, network off or a Deno host allowlist, memory, CPU and process limits, per Action or as an instance default, with an optional requirement.
- [x] WMI-1026 — Container sandboxes: container runtimes and Deno Actions in containers with capabilities dropped, no privilege escalation, optional read-only root filesystem, OCI runtime such as gVisor, non-root user, resource limits and network off.

#### Versions, Git sync and promotion

[Delivery](DELIVERY.md)

- [x] WMI-0942 — Retain deployment versions and messages.
- [x] WMI-0943 — Inspect differences between versions.
- [x] WMI-0944 — Redeploy an earlier version.
- [x] WMI-0945 — Track resource value changes with version history.
- [x] WMI-0946 — Extend Git synchronization to scripts, flows, apps and other workspace definitions beyond implemented repositories/Compose/container Resource Syncs.
- [x] WMI-0947 — Commit deployed changes back to Git.
- [x] WMI-0948 — Extend polling and webhook deployment to those additional workspace definitions; Docker/Compose GitOps is implemented.
- [x] WMI-0949 — Fork workspaces for isolated development.
- [x] WMI-0950 — Review and merge changes from workspace forks.
- [x] WMI-0951 — Promote selected items through staging and production in the UI.
- [x] WMI-0952 — Promote across WeManageIt instances.
- [x] WMI-0953 — Select the execution identity when promoting across workspaces.
- [x] WMI-0954 — Integrate through a GitHub App.
- [x] WMI-0955 — Use managed GitLab project access tokens.
- [x] WMI-0956 — Associate CI test scripts with deployed items.
- [x] WMI-0957 — Automatically trigger CI checks on deployment.
- [x] WMI-0958 — Inspect CI results before promotion.
- [x] WMI-0959 — Pair a development workspace with production.
- [x] WMI-0960 — Protect app/script/flow production deployments from direct changes; Docker/Compose Git-only protection is implemented.
- [x] WMI-0961 — Apply deployment protection rulesets.
- [x] WMI-0962 — Review deployment changes before approving promotion.
- [x] WMI-0963 — Restrict workspace forking.
- [x] WMI-0964 — Restrict anonymous and guest app publication.
- [x] WMI-0965 — Restrict public sharing of run links.
- [x] WMI-0966 — Allow designated users or groups to bypass protection rules.
- [x] WMI-1200 — Promotion review that separates request, approval and application, reports partial applies and the lack of automatic rollback, and gates Flows with steps mocked in tests.

#### Traefik

[Traefik](TRAEFIK.md)

- [x] WMI-3618 — Traefik in Flows: test a request, read a plan, and apply exactly that plan after an administrator's approval.

#### AI-assisted development

[AI in Flows](FLOWS-AI.md)

- [x] WMI-0825 — Generate and edit workflows with AI assistance.
- [x] WMI-0824 — Generate and edit scripts with AI assistance, on the AI Sessions page and in a panel of the script editor that proposes a change to accept. Tests: `TestAISessions`, browser `ai-sessions`.
- [x] WMI-0826 — Generate and edit full-code applications with AI assistance, on the AI Sessions page and in the app editor. Tests: `TestAISessions`, browser `ai-sessions`.
- [x] WMI-0827 — Pair an AI session with live previews: the app runs beside the conversation, a Flow is drawn and a script is tried. Tests: `TestAISessions`, browser `ai-sessions`.
- [x] WMI-0828 — Bind sessions to a workspace or workspace fork, also a fork made as the session starts. Test: `TestAISessions`.
- [x] WMI-0829 — Maintain multiple sessions and switch between them while they work. Tests: `TestAISessions`, browser `ai-sessions`.
- [x] WMI-0830 — Test generated work through background preview jobs of the unsaved draft. Tests: `TestAISessions`, browser `ai-sessions`.
- [x] WMI-0831 — Review AI-created drafts before deployment.
- [x] WMI-0832 — Attach images and text files to AI conversations. Tests: `TestAISessions`, browser `ai-sessions`.
- [x] WMI-0833 — Configure AI model providers and credentials.
- [x] WMI-0834 — Track AI usage and cost by user and model.
- [x] WMI-0835 — Provide workspace-specific tools, integrations and skills to AI: preview jobs, reading the workspace, web search, MCP servers with chosen tools, and skills. Tests: `TestAISessions`, browser `ai-sessions`.
- [x] WMI-0836 — Allow administrators to hide AI sessions for a workspace, with its page, editor panels and API. Tests: `TestAISessions`, browser `ai-sessions`.
- [x] WMI-4321 — AI model prices updated daily from a price list when turned on, with the source and date of each price, and the cost of a single request

#### AI agents

[AI in Flows](FLOWS-AI.md)

- [x] WMI-0837 — Add AI agent steps to workflows.
- [x] WMI-0838 — Select among supported hosted AI providers.
- [x] WMI-0839 — Use custom OpenAI-compatible model endpoints.
- [x] WMI-0840 — Configure system prompts and dynamic user messages.
- [x] WMI-0841 — Adjust reasoning effort for models that support it.
- [x] WMI-0842 — Expose inline and workspace scripts as agent tools.
- [x] WMI-0843 — Use nested agents as tools, at most four agents deep and never in a circle; a nested agent takes a task and returns its reply. Tests: `TestAgentAsATool`, `TestAgentNesting`.
- [x] WMI-0844 — Connect streamable HTTP MCP servers as tools.
- [x] WMI-0845 — Filter an MCP server's tools by inclusion or exclusion. Test: `TestMCPToolFilters`.
- [x] WMI-0846 — Choose an agent's enabled tools per run with an expression; tools not named are not offered. Test: `TestAgentEnabledTools`.
- [x] WMI-0847 — Use the provider's own web search with Anthropic, OpenAI, Google and xAI models, limited to or without chosen sites, with its sources and cost in the output. Tests: `TestAgentWebSearch`, `TestOpenAIWebSearch`, `TestGeminiWebSearch`, `TestAnthropicWebSearchStreams`.
- [x] WMI-0848 — Require structured output using JSON Schema.
- [x] WMI-0849 — Maintain automatic or caller-supplied conversation memory.
- [x] WMI-0850 — Stream tokens and tool execution events.
- [x] WMI-0851 — Generate images with OpenAI, Google and xAI models, kept as the run's files or in an S3 bucket. Tests: `TestGenerateImageNode`, `TestGenerateImages`.
- [x] WMI-0852 — Save reusable agent configurations: an agent's model, system prompt, limits and tools, with versions, for every Flow that chooses one. Tests: `TestAgentConfiguration`, `TestTryConfiguration`, `TestAgentLibrary`, `web/tests/agent-library.mjs`.
- [x] WMI-0853 — Attach evaluation datasets to reusable agents.
- [x] WMI-0854 — Maintain input cases and optional expected answers.
- [x] WMI-0855 — Score agent runs with AI judges.
- [x] WMI-0856 — Score agent runs with your own JavaScript, which returns a score and a reason. Tests: `TestScoreCode`, `TestAIBuildAndEvaluations`, `web/tests/ai-builder.mjs`.
- [x] WMI-0857 — Evaluate a saved version or the editor's unsaved changes, for a whole Flow or one agent with its tools and nested agents. Tests: `TestAIBuildAndEvaluations`, `web/tests/ai-builder.mjs`.
- [x] WMI-0861 — Execute filesystem-based coding agents inside isolated jobs: the Coding Agent step runs Claude Code or Codex CLI in a container that never holds the model's key. Tests: `TestAgentLibrary`, `TestCoderScriptCodex`, `TestAgentLogCodex`, `TestAgentMeter`.
- [x] WMI-0862 — Use sandbox templates from script and flow editors. Tests: `TestAgentLibrary`, `web/tests/agent-library.mjs`.
- [x] WMI-0863 — Mount persistent volumes for agent memory and sessions, one run at a time, with a size limit. Tests: `TestAgentLibrary`, `TestMountAndArtifactFolders`.
- [x] WMI-0864 — Synchronize generated artifacts to object storage: a run's artifacts folder, and a volume after each run. Tests: `TestAgentLibrary`, `TestUnpackKeepsFilesInside`.
- [x] WMI-0865 — Run agent SDKs, command-line tools or custom agent code, with the model reached through Core. Test: `TestAgentLibrary`.
- [x] WMI-0866 — Reuse sandboxed agent steps within larger workflows: a Flow with one runs as a step or tool of others, from shared templates and volumes. Test: `TestAgentLibrary`.
- [x] WMI-0858 — Retain evaluation run history.
- [x] WMI-0859 — Compare evaluation runs after agent changes.
- [x] WMI-0860 — Inspect per-case tool calls, errors, duration and token metrics.

#### Data tables and pipelines

[Data tables](AUTOMATION-DATA-TABLES.md)

- [x] WMI-0899 — Connect external SQL databases and warehouses through resources.
- [x] WMI-0900 — Use external NoSQL and key-value stores from scripts.

#### Change Calendar iCal feed

[Change Calendar](CHANGE-CALENDAR.md)

- [x] WMI-1377 — Subscribing instructions for Google Calendar, Outlook, Apple Calendar and Thunderbird.

### Git, GitOps and integrations

#### Git integration

[Git integration](GIT.md)

- [x] GI-001 — Manage multiple repositories and named accounts across multiple HTTPS server addresses, with a selected account per repository.
- [x] GI-002 — Encrypt access tokens and custom CA material; retain/rotate/clear credentials without exposing them in listing/edit responses.
- [x] GI-003 — Scope credentials to the configured host/port/path, verify TLS and disallow URL credentials, insecure/file/SSH transport and redirects.
- [x] GI-004 — Configure a branch or full commit pin and run cancellable Git sync through Jobs & Executions.
- [x] GI-005 — Save the resolved commit and encrypted optional Compose-file snapshot; reject stale repository configurations.
- [x] GI-006 — Deploy a fetched single-file Compose snapshot to a selected environment/project using the shared Compose execution lock.
- [x] GI-007 — Authenticate GitHub, GitLab, Gitea/Forgejo push webhooks, filter branches, ignore pinned/deleted branches and rotate per-repository secrets.
- [x] GI-008 — Atomically deduplicate accepted deliveries with queue insertion; enforce administrator ownership and optional automatic deployment.
- [x] GI-009 — Provide account/repository management, snapshots, execution progress, webhook setup and responsive UI.
- [x] GI-010 — Test PostgreSQL/API behavior, actual authenticated HTTPS Git fetches, signatures, concurrency, cancellation, deployment handoff and browser workflows.

#### Git webhooks

[Git webhooks](WEBHOOKS.md)

- [x] WMI-0137 — Trigger Repo pull through isolated snapshot refresh (no persistent host checkout).
- [x] WMI-0138 — Trigger Repo clone through initial isolated snapshot fetch (no persistent host checkout).
- [x] WMI-0141 — Trigger Stack refresh while preserving saved settings; no deployment.
- [x] WMI-0142 — Trigger Resource Sync apply for the exact reviewed commit and approved plan digest.
- [x] WMI-0143 — Trigger Resource Sync plan refresh from the pushed commit.
- [x] WMI-0144 — Trigger Procedures with their normal immutable target snapshots.
- [x] WMI-0145 — Trigger Actions directly from Git webhooks, once for each push, with the push's commit, branch and repository as inputs.

#### Resource syncs

[Resource syncs](GITOPS.md)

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

#### GitOps automation

[GitOps automation](GITOPS-AUTOMATION.md)

- [x] WMI-0366 — Poll repositories periodically for changes (Git repositories and Resource Syncs, `git ls-remote` without fetching).
- [x] WMI-0374 — Continuous reconciliation beyond webhook-triggered synchronization (scheduled redeploys, and Resource Sync plans applied automatically when they differ).
- [x] WMI-0375 — Enhanced GitOps functionality (polling, reconciliation with optional automatic apply, change windows and Git-only resources).
- [x] WMI-0376 — Change windows limiting when changes can be applied (automatic runs and deploy/apply webhooks).
- [x] WMI-0377 — Deployment governance/code-only deployment options (Git-only locks on managed stacks, containers and repositories).
- [x] WMI-0606 — Define time periods when GitOps changes may be applied.
- [x] WMI-0607 — Changes detected outside the permitted window wait until the window (polled, reconciled and webhook-delivered changes).
- [x] WMI-0608 — Align deployments with change-management processes (weekly windows per source, deferred deliveries and an audited manual override).

#### Shared configuration

[Shared configuration](SHARED-CONFIGURATION.md)

- [x] WMI-0206 — Global variables, encrypted at rest.
- [x] WMI-0207 — Global secrets with hidden reads, versioned writes and transactional auditing.
- [x] WMI-0208 — Bind shared values into container deployment environments, including GitOps references and image-update replacements.
- [x] WMI-0209 — Interpolate shared values into Compose files/environments using existing stack bindings.
- [x] WMI-0210 — Supply Dockerfile arguments and BuildKit secret mounts through host-file Compose build configuration.
- [x] WMI-0211 — Central management screen and API, preserving existing Compose/CLI compatibility.

#### API

[API integration](API-INTEGRATION.md)

- [x] WMI-0261 — Full REST-style/RPC HTTP API.
- [x] WMI-0262 — WebSocket API.
- [x] WMI-0263 — Full OpenAPI 3.x specification.
- [x] WMI-0264 — Interactive API documentation.
- [x] WMI-0283 — OpenAPI spec usable for other language generators.

#### CLI, local development and MCP

[CLI](CLI.md), [MCP](MCP.md)

- [x] WMI-0268 — Dedicated command-line client, `wmi`.
- [x] WMI-0269 — Deploy stacks (and start, stop, down, validate, selected services).
- [x] WMI-0270 — Run Actions, with arguments, streamed output and exit status.
- [x] WMI-0271 — Run Procedures and follow, show and cancel executions.
- [x] WMI-0272 — Modify resources (every API-key operation through `wmi call`, with versioned updates).
- [x] WMI-0273 — Update variables (shared stack values and secrets).
- [x] WMI-0277 — Reset user passwords (on Core, with optional second-factor removal).
- [x] WMI-0278 — Promote users to administrator (WeManageIt's highest role; a separate Super Administrator role is WMI-0233).
- [x] WMI-0967 — Extend wmi item-management commands to future scripts/flows/apps rather than introducing another CLI.
- [x] WMI-0968 — Pull and push workspace definitions.
- [x] WMI-0971 — Validate workspace definitions with CLI linting.
- [x] WMI-0972 — Manage environment-specific resource and variable definitions.
- [x] WMI-0973 — Develop scripts locally with editor tooling.
- [x] WMI-0974 — VS Code extension.
- [x] WMI-0976 — Add an official Python client; TypeScript and Rust clients already exist at WMI-0281–0282.
- [x] WMI-0977 — Expose scripts and flows to external AI clients through MCP.
- [x] WMI-0978 — Use MCP to develop and manage workspace items from compatible AI tools.

#### Client libraries and integrations

[Client libraries](CLIENTS.md)

- [x] WMI-0281 — Official Rust library (`clients/rust`, crate `wemanageit`).
- [x] WMI-0282 — Official TypeScript/NPM client (`clients/typescript`, `@wemanageit/client`).
- [x] WMI-0284 — Terraform provider (`integrations/terraform`: environments, stacks, environment lookup).
- [x] WMI-0285 — Ansible role and modules (`wemanageit.wemanageit`: agent role; environment, stack and call modules).
- [x] WMI-0286 — Third-party import/migration tooling (`wmi import komodo` and `wmi import portainer`).

#### Import from Komodo and Portainer

[Import](IMPORT.md)

- [x] IMP-001 — Read Komodo through its API (`ExportAllResourcesToToml` and read requests) or from uploaded resource TOML, and Portainer through its API and Docker proxy.
- [x] IMP-002 — Map source servers and environments to WeManageIt Docker environments, by name or by choice; keep unmapped servers' items waiting.
- [x] IMP-003 — Review a plan: new, already here, unmapped and unsupported items with details and notes, grouped by type, with per-item selection.
- [x] IMP-004 — Import environment tags, Git accounts (with tokens), registries, shared values (secret and plain) and the workspace name.
- [x] IMP-005 — Import Git repositories and checkouts with their clone and pull commands.
- [x] IMP-006 — Import Compose stacks: inline definitions with their environment, Git files as Git deployments, host files; adopt projects already running.
- [x] IMP-007 — Import containers (Komodo deployments and Portainer standalone containers) with ports, mounts, labels, run options and build images, and the networks and volumes they use; skip what the target engine already has.
- [x] IMP-008 — Import image builds, Actions, Procedures with their schedules, and Alerters with alert types and resource lists.
- [x] IMP-009 — Import users as disabled accounts with mapped roles, behind a recent sign-in.
- [x] IMP-010 — Optionally start containers and deploy stacks that ran at the source.
- [x] IMP-011 — Apply as an execution in dependency order with per-item results, repeatable, with notes for everything not carried over.

#### Pangolin

[Pangolin](PANGOLIN.md)

**Phase 1: Connection, inventory and exposure**

- [x] WMI-1130 — Add Settings → Integrations → Pangolin connections with API endpoint, organization, encrypted credential reference, read-only connection test and least-privilege organization-scoped permissions; require separate explicit configuration for server-wide operations and redact credentials from logs and exports.
- [x] WMI-1131 — Implement a versioned Pangolin Integration API adapter with compatibility checks, permission/capability discovery, actionable unsupported-operation errors, bounded retries and safe recovery from partial operations; distinguish Community, Enterprise and Cloud capabilities without assuming feature parity.
- [x] WMI-1132 — Import sites, public/private resources, targets, domains, access configuration and available health state; persist stable external identifiers and explicit links to WeManageIt environments, hosts, containers and Compose services. Show ambiguous/unmapped targets and evidence freshness instead of guessing ownership.
- [x] WMI-1133 — Add Networking & access to workload details, showing linked Pangolin domains, sites, targets, public/private exposure, authentication requirements, health and an Open in Pangolin link; apply existing resource permissions and retain the workload as the canonical inventory record.
- [x] WMI-1134 — Feed Pangolin exposure evidence into WMI-1115–1116 prioritization and reporting, correlated with exact running artifacts. Account for alternate published ports and ingress paths; stale, unknown or incomplete routing evidence must not imply isolation. Clearly identify public TCP/UDP resources as lacking Pangolin authentication.

**Phase 2: Publishing, site lifecycle and GitOps**

- [x] WMI-1135 — Publish an existing container or Compose service through Pangolin by selecting a site, target port/protocol, domain and supported access policy; provide a reviewed change plan, detect conflicts, validate target reachability and report partial provisioning failures through existing jobs. Make repeated applies idempotent and restrict cleanup to explicitly managed objects.
- [x] WMI-1136 — Associate environments with existing or newly provisioned Pangolin sites and deploy, monitor, rotate credentials and update supported site connectors through existing agents/deployments and secret storage. Support adoption of existing connectors without replacing their configuration or exposing additional resources by default.
- [x] WMI-1137 — Integrate Pangolin YAML blueprints and Compose container-label definitions with existing GitOps and Resource Sync workflows. Assign one configuration owner per managed object (WeManageIt/API or Git/blueprint), use stable identifiers, preview changes and detect drift; prevent competing reconcilers and route edits to the owning source.
- [x] WMI-1138 — Add Pangolin-specific Procedure operations for target and access-policy changes with supported health checks, maintenance windows, approval rules and rollback records. Gate traffic switching on verified readiness; do not treat an initially unknown target as healthy or a successful probe as proof of stateful failover safety.
- [x] WMI-1139 — Document and test protecting WeManageIt behind Pangolin, including external URLs, OIDC callbacks, WebSocket terminals/job streams and authenticated API/CLI access. Support a shared external OIDC provider where the Pangolin edition permits it; retain WeManageIt authorization and never infer administrator rights from proxy authentication or untrusted headers. Cross-system role mapping and grant ownership are tracked at WMI-1163–1167.

**Phase 3: Remediation, recovery and operational evidence**

- [x] WMI-1140 — Extend WMI-1121–1123 with reviewed Pangolin access restrictions during remediation, including scope, expiry, prior policy, residual risk and restoration conditions. Coordinate restrictions with WMI-1137 configuration ownership so reconciliation cannot silently undo containment; record mitigated rather than fixed until exact-artifact rescanning and workload checks succeed.
- [x] WMI-1141 — Extend backup/restore Procedures to recover an application to an alternate host/site, verify application data and readiness, then update its Pangolin targets with explicit rollback conditions. Preserve domain/access intent, record old/new mappings and backup IDs, and prevent premature exposure of isolated restore drills; reuse WMI-1053, WMI-1086 and WMI-1121–1123.
- [x] WMI-1142 — Add a self-hosted Pangolin protection recipe using WMI-1049–1053 and WMI-1086: consistent database backups, required configuration/secrets/certificate state, version-aware restoration and backup-gated updates of Pangolin and associated components. Treat API inventory exports as configuration evidence, not complete disaster-recovery backups; retain a tested administrative recovery path when Pangolin or its tunnels are unavailable.
- [x] WMI-1143 — Correlate Pangolin site/target health and supported access/admin events with existing monitoring, alerts and audit history. Use authenticated event ingestion where supported and permitted polling otherwise; detect duplicates, gaps and stale data, respect retention/redaction and expose edition limitations. Do not assume event streaming backfills historical logs or create a separate notification system.
- [x] WMI-1144 — Add connector contract and workflow tests for supported API versions, denied permissions, capability differences, identity mappings, repeated applies, partial failures, stale exposure, configuration-owner conflicts, containment expiry and recovery rollback; reuse existing backup/CVE fixtures and job/security test infrastructure.

#### Plugins and the Marketplace

[Plugins](PLUGINS.md)

- [x] WMI-1203 — Marketplace under Integrations: a spotlight and category shelves, search, Installed and Updates, trust filters, and plugin pages with an overview, a preview of the page a plugin adds, its permissions and what it adds.
- [x] WMI-1204 — Plugin manifest (plugin API 1), checked strictly: connection fields and test, declared egress hosts, read and write handlers, and an Integrations page of tabs made of tables (columns, formats, status tones, search, filters, toolbar and row actions with bound, fixed and asked inputs, conditions and confirmations), facts and forms.
- [x] WMI-1205 — Run plugin handlers in Deno with network access only to declared hosts, read access only to the plugin's own files, no environment, subprocesses or remote imports, time and output limits; keep each plugin's connection encrypted and never return secrets; record changes in Activity.
- [x] WMI-1206 — Draw installed plugins' pages under Integrations from their manifests: navigation entries, linkable tabs, a setup panel with a connection test that stays open on failure, tables, facts, action menus and dialogs, and forms with copyable and downloadable output.
- [x] WMI-1207 — Install, update and uninstall plugins as reviewed executions: the official catalog (published by the public wemanageit-plugins repository), ed25519-signed catalogs (community or private, optionally behind a token) with SHA-256-checked bundles, uploaded bundles; refuse an install whose manifest differs from the one reviewed; keep connections across updates and show what an update adds; reserve official IDs; read the official catalog's v3 channel, which keeps released earlier versions and offers the newest version this WeManageIt can run (64 MiB index limit), falling back to the frozen v2 channel only until v3 is first published, while v2 serves WeManageIt 1.15 to 1.35 and a stable channel serves plugin API 1 versions to earlier WeManageIt.
- [x] WMI-1208 — `wmi plugin init|check|pack|keygen|index|list|install|uninstall` to write, validate, bundle and sign plugins and catalogs, and to review and install them.
- [x] WMI-1209 — Official Mailcow plugin (in wemanageit-plugins): domains, DKIM keys, mailboxes, aliases, quarantine, mail queue, logs, Fail2ban and IMAP sync jobs, with CSV import and export and domain-wide quotas; from 1.2.0 (plugin API 2), optionally reached through a server's agent.
- [x] WMI-1210 — Official Cloudflare plugin (in wemanageit-plugins): zones, DNS records and cache purges; from 1.1.0 (plugin API 2), optionally reached through a server's agent.
- [x] WMI-1211 — Mailcow plugin (in wemanageit-plugins) mailbox links: show a mailbox's folders inside a master mailbox through IMAP ACLs and subscriptions (signed in through mailcow's Dovecot master user), with read-and-change or read-only access and optional send-as by merging the master's sender ACL; keep the link in mailcow's custom attributes; check, change, reconcile and unlink; from 1.1.0, and only when Core reaches mailcow directly (not through a server's agent).
- [x] WMI-1212 — Mailcow plugin (in wemanageit-plugins) routing and access: relayhosts and each domain's relayhost, transport, TLS policy, BCC and recipient maps, alias domains, a domain's allowed and blocked senders, and who a mailbox may send as (keeping linked addresses); from 1.1.0.
- [x] WMI-1213 — Mailcow plugin (in wemanageit-plugins) tools: a DNS check (MX, SPF against the relayhost, mailcow's DKIM key, DMARC, autodiscover/autoconfig wildcards, SRV, reverse DNS) over DNS-over-HTTPS, and an audited API console for any mailcow API call; from 1.1.0.
- [x] WMI-1214 — Plugin API 2: plugins call the WeManageIt API operations their manifest declares (`ctx.wmi`), through a token issued per handler call that acts as the calling administrator, allows only those operations and ends with the call; the review lists the operations as wider access and refuses ones this WeManageIt does not offer plugins, including managing plugins.
- [x] WMI-1215 — Plugins reach services only a server can reach: an agent connection field and `host via {field}` egress relay handlers' requests through that server's agent (the `http` agent task, opt-in with `-plugin-relay`), without following redirects and with size limits.
- [x] WMI-1217 — Plugin API 3: several named connections per plugin, compare-and-set storage and encrypted secrets, handlers run as Executions with logs (`job`), schedules, start-up and install steps, public hooks, step-up, CA certificate and shared-value fields, select options from handlers, and pages drawn from blocks handlers return. Host functions (alerts, audit, exposure, identity, containers, restores, legacy data) are declared and reviewed like operations. See [PLUGINS.md](PLUGINS.md#extending-wemanageit-api-3).
- [x] WMI-1218 — Plugins add to WeManageIt beyond their page: alert types, a panel on every container, an Identity & access tab, Procedure steps, Resource Sync tables, ingress evidence for vulnerability priorities and network-access containment for mitigations.
- [x] WMI-1219 — Pangolin moves out of Core into the official Pangolin plugin (wemanageit-plugins), with every feature of WMI-1135–1143 and WMI-1163–1168. Upgrades rename saved Procedure steps, alerts, role sources and mitigations, and installing the plugin carries over connections under their old IDs with their history. The official catalog publishes a `v2` channel for WeManageIt with plugin API 2 or later and keeps `stable` for earlier versions. See [PANGOLIN.md](PANGOLIN.md).
- [x] WMI-1220 — Plugin API 4 pages: chart sections and chart blocks (a line chart over time or a bar chart per category, one or two series, drawn as WeManageIt draws its own charts with a legend and the data), a detail dialog for one row of a table made of facts, tables, forms, charts and views bound to the row, block actions and forms that replace the open dialog's blocks, and the `billing` and `support` categories. See [PLUGINS.md](PLUGINS.md#large-integrations-api-4).
- [x] WMI-1221 — Plugins hand over files (bytes, base64 or text) from actions, forms, details and blocks, such as invoice PDFs and ticket attachments: Core limits them to 5 MiB, strips paths from names, sends types a browser could run as plain bytes, and records every file in Activity.
- [x] WMI-1222 — Plugin events: declared event types, polling sources with a cursor, and webhook sources per connection whose requests Core checks against a secret it generates and shows once (HMAC-SHA256, header token or query token) before the handler runs; each event recorded once by its ID, raising or resolving the alert its type declares, and recorded in Activity; rejected requests counted and audited; an Events tab with sources, webhook secrets and the latest events.
- [x] WMI-1223 — Plugin event triggers: a trigger of kind Plugin event starts an Action or Flow for an installed plugin's event, optionally for one connection, with the event as its input. See [TRIGGERS.md](TRIGGERS.md#plugin-events).
- [x] WMI-1224 — Plugin Flow steps: a plugin's read and write handlers as Flow steps for one of its connections, with inputs checked against declared fields and results against declared outputs, run as the administrator running the Flow and recorded in Activity; chosen in the Flow editor with their inputs and outputs. See [FLOWS.md](FLOWS.md).
- [x] WMI-1225 — Plugins reach services with self-signed certificates through a pinned SHA-256 fingerprint (`{url} pin {field}`, optionally with an agent route the connection chooses instead): Core makes the requests trusting only that certificate. Each plugin bundle is extracted once, so Deno's cache keeps compiled handlers.
- [x] WMI-4164 — The check of what Core's Deno can do is repeated with a growing pause when a busy server gives no answer in time, so a slow start never blocks plugins until Core restarts.
- [x] WMI-2050 — `optionsFrom` choices load everywhere a plugin's fields are drawn: table and chart filters, form sections, row details and action dialogs (with the row's bound values), and view blocks, for plugins of every API version.
- [x] WMI-2051 — Plugin API 5 fields: selects taking several values (a checklist with search, the handler searching long lists as people type), repeatable groups of fields with a minimum and maximum, code fields with line numbers (Python, YAML, JSON and more; JSON checked before submit), file fields read in the browser (up to 1 MiB), fields shown only while others have some values, and action dialogs and forms that start at a row's values or what a read handler returns; Flow step inputs checked as lists and objects. See [PLUGINS.md](PLUGINS.md#richer-forms-and-large-directories-api-5).
- [x] WMI-2052 — Plugin API 5 results and tables: table actions that open returned blocks (a typed "New …" flow picks the kind, then shows its form) or show text with Copy and Download, secrets shown once and recorded in Activity without their value, danger forms that confirm first, tables paged and searched by their source (pages or Load more), link columns, and a tab's forms and actions refreshing its other sections.
- [x] WMI-2053 — Plugin API 5 pages that follow the connected service: a capabilities handler per connection decides which tabs and sections show, deep links (`#plugin/<id>/<tab>?detail=<key>`) open one row's detail, and an event's alert level is read from its data (`alert.levelFrom` and `map`, or no alert).
- [x] WMI-1904 — Plugin API 10: a Core-held credential per API path (such as a panel's administration and user keys on one host), credentials sent only over the address's scheme and port and never through a redirect, and private addresses reached only while an administrator turns on the connection's private network switch. See [PLUGINS.md](PLUGINS.md#credentials-per-path-and-private-addresses-api-10).
- [x] WMI-1905 — Plugin API 11: guarded actions with the plugin's own rights, a connection switch that turns each kind of action on, Change Calendar checks, inputs audited by Core, bulk caps, typed confirmation, step-up and approval, enforced by Core on every call to a guarded handler. See [PLUGINS.md](PLUGINS.md#guarded-actions-api-11).
- [x] WMI-1906 — Plugin API 12: live consoles relayed through Core, so the browser gets plain lines and never the service's token, and guarded Flow node operations under the same guards. See [PLUGINS.md](PLUGINS.md#live-consoles-api-12).
- [x] WMI-2900 — Plugin API 15: up to 32 rights of a plugin's own, so each kind of change can have its own right.
- [x] WMI-2901 — Console ports chosen per connection among the ports a plugin declares; Core refuses any other port.
- [x] WMI-2902 — Guarded connection settings: changing a setting that decides what guarded actions send needs the connection's name typed, a recent sign-in and, where one of those actions needs an approval, another administrator's approval of exactly that change.
- [x] WMI-2903 — Plugin operations in Flows ask for one Approval per guarded node, answered by anyone who may approve the Flow's Approvals without needing the plugin's right, never by whoever started the run.
- [x] WMI-2904 — A guarded plugin action may ask for the calling person's own email address, with consent at install, so a test email goes only to them.
- [x] WMI-2905 — A plugin action's approval can hide chosen inputs, such as a typed email, from the approver while still binding the exact input.
- [x] WMI-2910 — Plugins may ship Flow templates (plugin API 17): they join the default workspace's template library archived and marked as from a plugin, are archived again when an update changes them and when the plugin is uninstalled, and nothing runs until someone makes a Flow of one.
- [x] WMI-2911 — Plugins may read backup coverage of servers (which hosts, volumes and containers are protected, with last copy and restore test) with consent at install, for administrators and background work, never for a workspace's connection.
- [x] WMI-2912 — A form-login credential type: Core signs in with a login form, keeps only the named session cookies sealed, sends them to the connection's host and signs in again when they expire or are refused.
- [x] WMI-2913 — Plugin tables can show rows from every connection with a Connection column, actions and details running on each row's connection, and live search runs on each connection with links that open the right one.
- [x] WMI-4585 — Plugin API 25: a plugin of a whole product can have a workspace of its own, and show pages of its service in a closed frame. Tests: `internal/pluginkit` TestOwnAreaAndFrames; `internal/modules/plugins` TestPluginArea.
- [x] WMI-4586 — Plugin API 26: a plugin can say when Servers are to be left alone. Tests: `internal/pluginkit` TestQuietTimesManifest; `internal/modules/changes` TestParseQuiet, TestQuietWindow.
- [x] WMI-4587 — Plugin API 27: a service can read how chosen Servers are doing. Tests: `internal/pluginkit` TestServersRead; `internal/modules/plugins` TestServerStateHost.
- [x] WMI-4588 — Plugin API 28: a plugin can show a panel on a person's page in Identity & Access. Tests: `internal/pluginkit` TestPersonPanelManifest; `internal/modules/plugins` TestPersonPanel.
- [x] WMI-4589 — Plugin catalogs are read again every six hours. Tests: `internal/modules/plugins` TestCatalogsRefreshOnSchedule.

#### Pterodactyl plugin

Lives in the plugins repository. [Plugins](PLUGINS.md#pterodactyl)

- [x] WMI-1382 — Servers list with filters and a summary, plus users, locations, nests and eggs, and allocation pools per node.
- [x] WMI-1383 — Polling with pagination, rate-limit awareness and a request budget per panel.
- [x] WMI-1384 — Inventory mapping: nodes as host assets matched by FQDN or IP, servers running on nodes, eggs as catalogue items and allocations as port records.
- [x] WMI-1385 — Global search for servers by name, UUID, short ID, owner and external ID.
- [x] WMI-1386 — Observe series for server CPU, memory, disk, network and uptime, node allocation and free allocations, sampling only running servers at adaptive intervals.
- [x] WMI-1390 — Power (start, stop, restart, kill), console command, suspend and unsuspend, and reinstall with confirmation, each with rights, audit and optional Approvals.
- [x] WMI-1389 — Alert rule templates an administrator can enable for a connection, each with a Runbook. Tests: `tests/pterodactyl_pt9_test.ts`.
- [x] WMI-1393 — Transfer a server to another node with a downtime estimate (on Pelican; Pterodactyl's API has no transfer, so there it gives the estimate and a link), and delete a server with Approvals, step-up and the typed name. Tests: `tests/pterodactyl_pt9_test.ts`, `tests/pterodactyl_actions_test.ts`.
- [x] WMI-1395 — Restart every running server on a node one at a time, with a health check after each, a stop on the first failure and Stop After This Server. Tests: `tests/pterodactyl_pt9_test.ts`.
- [x] WMI-1391 — Change limits, allocation, startup variables and Docker image.
- [x] WMI-1392 — Create, restore, delete and download backups, and run or enable schedules.
- [x] WMI-1398 — Flow templates: provision a game server, safe restart with announce, nightly restart and backup, crash auto-recover with escalation, suspend overdue then notify, and decommission.
- [x] WMI-1399 — Triggers from the plugin's events, panel webhooks where available and signed webhooks from the platform billing plugin.
- [x] WMI-1401 — Rightsizing proposals for servers far above or constantly near their memory limit, never applied automatically.
- [x] WMI-1402 — Port management: host firewall rules generated from allocations, with allocations lacking a rule and listeners lacking an allocation flagged.
- [x] WMI-1403 — Image and egg hygiene: outdated images, eggs that differ between nodes and orphaned servers.
- [x] WMI-1404 — Backup posture per server: coverage, last success, size trend and restore-test marker.
- [x] WMI-1405 — The Paymenter service ID kept in the server's external ID, with customer, plan, invoice status and next due date on the server detail from the platform billing plugin.
- [x] WMI-1406 — Actions for overdue handling: suspend on overdue, unsuspend on payment, and terminate after grace with Approvals.
- [x] WMI-1407 — Egg and server configuration import and export as YAML for GitOps, and a server template library.
- [x] WMI-1408 — Tags and labels kept in WeManageIt, with optional sync to panel descriptions.
- [x] WMI-1409 — Panel and Wings version drift detection with update guidance.
- [x] WMI-1410 — Several Pterodactyl panels, each with its own credentials.
- [x] WMI-1411 — A Pelican adapter behind the same API interface, chosen on the connection. Tests: `tests/pterodactyl_pt9_test.ts`.
- [x] WMI-1903 — An AMP plugin for game servers on AMP instances: targets, instances, players, events, metrics, guarded power, console, update and backup actions, and a Flow Builder node. Built from AMP's published clients; not run against a live AMP. Tests: `tests/amp_test.ts`.
- [x] WMI-1378 — `pterodactyl` credential type with the panel URL, Application API key, optional Client API key and Wings tokens, and a connection test that shows what each key allows.
- [x] WMI-1379 — Calls through the outbound guard to the connection's hosts only, through a server's agent for panels on a private network, and a key table with each key's age, rotation reminder and last error. Tests: `tests/pterodactyl_pt9_test.ts`.
- [x] WMI-1381 — Nodes list and detail: location, Wings version, heartbeat, maintenance mode, limits and over-allocation, servers and port allocation usage.
- [x] WMI-1380 — Overview: servers by state, nodes online, allocation against capacity per node and across the fleet, players online from linked game monitors, recent events and API health. Tests: `tests/pterodactyl_pt9_test.ts`.
- [x] WMI-1387 — Events: server crashed or offline unexpectedly, install failed, node offline, Wings outdated, disk or memory near limit, backup failed or missing, allocation pool low, API key expiring and unexpected suspension.
- [x] WMI-1388 — Crash-loop detection: N restarts in M minutes raise one grouped alert with the last console lines.
- [x] WMI-1394 — Live console relayed through Core from the panel's websocket, read-only by default with a send-command right and optional session recording; the Wings token never reaches the browser.
- [x] WMI-1396 — Flow-backed preset buttons for common game actions (save then stop, announce then restart).
- [x] WMI-1397 — Flow nodes: Get Server, List Servers, Create Server, Update Build or Startup, Power, Send Command, Suspend, Unsuspend, Reinstall, Delete, Create and Delete Backup, Create User, Assign Allocation, Transfer Server, Wait Until State, Get Node Capacity and Pick Node.
- [x] WMI-1400 — Capacity planner: headroom per node and location in servers of a given size, growth trend and days until full, feeding autoscaling.

#### Platform billing plugin (Paymenter)

Lives in the plugins repository. [Plugins](PLUGINS.md#official-plugins)

- [x] WMI-1413 — Credential type with base URL, API token and webhook secret, and a connection test.
- [x] WMI-1414 — Read-only Overview, Customers, Services and Invoices pages through the Paymenter API or a read-only adapter.
- [x] WMI-1415 — Inventory: a service asset per active Paymenter service linked to its server, and customers as lightweight references.
- [x] WMI-1416 — Search by customer email, service ID, domain and server name. Tests: `tests/hostingplatform_wp6_test.ts`.
- [x] WMI-1417 — Separate billing and server visibility rights, customer personal data masked in lists without the billing right, and audited access to customer records.
- [x] WMI-1418 — Signed webhook intake with HMAC signatures, timestamp tolerance, replay protection, idempotency keys and a deduplicated event store.
- [x] WMI-1419 — Events for Alerts and Flows: order created, invoice overdue, service mismatch and provision failed.
- [x] WMI-1420 — A small Paymenter extension that posts signed order, service, invoice, ticket and customer events, with install docs. Tests: `paymenter/tests/WeManageItEventsTest.php`.
- [x] WMI-1422 — Idempotent provisioning, so a repeated order event never creates a second server.
- [x] WMI-1423 — Flow template to provision a game server from an order: check the plan mapping, pick a node by capacity, create through the Pterodactyl plugin, set the external ID, take a baseline backup and notify through the billing site. Tests: `tests/hostingplatform_wp6_test.ts`.
- [x] WMI-1424 — Flow templates for suspend on overdue after grace, unsuspend on payment, terminate after grace with backup and approval, and a capacity shortfall that holds the order and asks the Cloud pool for a node. Tests: `tests/hostingplatform_wp6_test.ts`, `tests/pterodactyl_flows_test.ts`.
- [x] WMI-1425 — Plans and products page mapping each product to a versioned provisioning profile (egg, limits, node pool, location, backups, ports). Tests: `tests/hostingplatform_wp6_test.ts`.
- [x] WMI-1412 — A discovery document of the Paymenter setup (version, customisations, APIs, webhooks, provisioning path and data model), with an adapter so the plugin never depends on private tables where an API exists.
- [x] WMI-1421 — A versioned provisioning API for provision, suspend, unsuspend, terminate and status, with a narrow service credential, a rate limit and an OpenAPI contract.
- [x] WMI-1426 — Orders and provisioning queue with state, retry, manual provision and Flow run logs.
- [x] WMI-1427 — Dry-run mode and test orders that never reach the billing platform or a report. Tests: `tests/hostingplatform_wp6_test.ts`.
- [x] WMI-1428 — Nightly reconciliation of Paymenter services, Pterodactyl servers and Inventory, flagging mismatches (paid but suspended, unpaid but running, terminated but still present) with one-click fixes through Approvals.
- [x] WMI-1429 — Invoice board for overdue and unpaid services with grace timers and server actions; it never changes invoices or payments.
- [x] WMI-1432 — Tenants' game server pages, now that tenants exist: the Pterodactyl plugin (4.9.0) gives a tenant panel users, and its people see those users' servers as cards with a page for each (state, address, memory, CPU, disk, backups). What else they may do is chosen per connection, nothing at first: Operators start, stop, restart, back up and watch the console without typing; Owners and Admins restore, with the backup's name typed and a recent sign-in. Kill, commands, files and limits are never offered. Players online are not shown. Tests: pterodactyl_tenants_test.ts (plugins repository), TestTenantConsoles, TestTenantPlugins, tenant-plugins.mjs.
- [x] WMI-1430 — Reports: provisioning success rate and time, overdue outcomes, revenue per node and game, and churn indicators. Tests: `tests/hostingplatform_wp6_test.ts`, `tests/hostingplatform_reports_test.ts`.
- [x] WMI-1431 — Cost per customer and per game from cloud cost data, by the tags on the servers. Tests: `tests/hostingplatform_wp6_test.ts`.
- [x] WMI-1433 — The services a node's trouble affects, with a link to the status page. Tests: `tests/hostingplatform_wp6_test.ts`.
- [x] WMI-1434 — Read tickets, link them to servers, post internal notes and attach recent server events to new tickets. Tests: `tests/hostingplatform_wp6_test.ts`.
- [x] WMI-1435 — Send a ticket reply from an Action through the billing site's API, once. Tests: `tests/hostingplatform_wp6_test.ts`.
- [x] WMI-1436 — Customer maintenance and incident notices from templates, sent once through the billing site's mail path, with unsubscribe handling. Standard Paymenter has no mail request, so there it needs an extension that adds one. Tests: `tests/hostingplatform_wp6_test.ts`.

#### Vaultwarden plugin

Lives in the plugins repository. [Plugins](PLUGINS.md#official-plugins)

- [x] WMI-1437 — Admin token stored sealed, with handlers that stay defensive against admin interface changes between versions.
- [x] WMI-1438 — Overview: version and available update, admin page and SMTP status, user and organization counts, and the data volume's backup status through the inventory relation.
- [x] WMI-1440 — User actions: invite, disable, enable, deauthorize sessions, remove two-step login (reviewed), and delete with typed confirmation and an Approval.
- [x] WMI-1441 — Organizations with member counts, read only.
- [x] WMI-1442 — Diagnostics: version, database type, domain and SMTP checks, with Test SMTP.
- [x] WMI-1443 — Alerts: update available, admin page unreachable, sign-ups enabled against the expected setting, and a user deauthorized or deleted.
- [x] WMI-1444 — Never reads or requests vault items, passwords or keys, with secret-leak tests and audited calls.
- [x] WMI-2651 — Plugin API 14: reverse proxy plugins publish for Core's Expose step, with a right the person needs, mesh plugins report peers, routes and groups, and exposure evidence may name a proxy target and tunnel.
- [x] WMI-1439 — Users list with email, enabled state, two-step login, created and last active, and devices.

#### Infrastructure-as-code runner

[Infrastructure as code](IAC.md)

- [x] WMI-1445 — Projects from Git repositories (fetched with the repository's saved account) with a folder, the branch and an OpenTofu or Terraform tool image pinned by digest.
- [x] WMI-1446 — Environments with their own variables, state backend choice, runner, network, limits and Credential.
- [x] WMI-1447 — Runners as disposable containers on a chosen Docker Server or Build Runner pool, never Core's host, with an image per tool version, a network choice and proxy, resource and time limits and nothing left behind; Terraform only as a user-supplied image.
- [x] WMI-1448 — Plan runs from the UI, CLI or a webhook, with their output as they run.
- [x] WMI-1449 — Plan output parsed into a resource diff with add, change, destroy and import counts and masked sensitive values.
- [x] WMI-1450 — Plain and secret variables per project or environment, with secrets given to the run's container only and masked in output, errors and the diff.
- [x] WMI-2102 — Hostile repositories contained: links out of the repository, hard links, devices, size and file limits, CLI configuration dropped, module sources that read local files or reach internal or metadata addresses refused, hooks never run, and a required lock file installed read-only.
- [x] WMI-2103 — Plan files sealed, kept for a set number of hours, downloaded only with their own separated right, and every download audited.
- [x] WMI-2104 — Authenticated webhooks; plans of merge requests and of commits off the branch run without Credentials or sensitive variables, whatever the delivery says.
- [x] WMI-2105 — Runs of a project run one at a time; a Core restart ends running plans as interrupted, removes their containers and deletes expired plan files.
- [x] WMI-2106 — Project access lists with hidden projects answering as missing, four rights (read, plan, manage, plan files), and the area closed inside tenants with tenant-owned tables.
- [x] WMI-2107 — Runner Environment Variables Credential type, used as the person who starts the plan and never sent in a request by Core.
- [x] WMI-2108 — `wmi iac` commands for projects, runs, runner images, starting plans and stopping runs.
- [x] WMI-2109 — Merge request commits reviewed against the branch and approved after signing in again by someone who may plan and use the Credential, planning that exact commit with Credentials; push plans only for the branch head the Git host confirms; repeated deliveries ignored.
- [x] WMI-2110 — Execute rights on the runner's Server, or every Server of a pool, when an environment is saved and when each run starts; Core's own engine refused even through an agent; networks limited to those administrators allowed per Server, never a stack's, with untrusted plans kept off them unless allowed.
- [x] WMI-2111 — Variable references limited to the project's workspace for its members, Credentials to people who may use them, runner images approved by digest before runs with secrets, and webhooks paused after changes until someone confirms them.
- [x] WMI-2112 — Source checks that parse configuration as the tool does, check every file whole, resolve names, check provider sources and drop plugin folders, documented as a first check behind the container and its network.
- [x] WMI-2113 — Time limits inside the container, containers found by label, the next run waiting for the previous container, disk use watched, Git fetches limited in size and time and plan JSON streamed.
- [x] WMI-2114 — Masking of escaped, URL-encoded and base64 forms across interleaved output and in resource keys, addresses and names, Not Secret names for Credentials, and plans that never create a backend workspace.
- [x] WMI-1451 — Built-in encrypted state backend (HTTP backend protocol) with locking, versions, rollback, and outputs readable by right.
- [x] WMI-1452 — Import of existing state and guided migration from local or S3 backends.
- [x] WMI-1453 — Apply flow: plan, a review of the plan's changes, Approvals, apply of the exact saved plan, and recorded outputs; policy results come with policy checks (WMI-1463).
- [x] WMI-1454 — Change Calendar windows for apply, and applies approved by the person who asked only on environments marked safe.
- [x] WMI-1455 — Merge request integration: plan on a merge request with a summary comment and an apply asked for on merge by policy, with plans from forks off by default.
- [x] WMI-2180 — Applies wait for one or two Approvals from different people, never the person who asked outside safe environments, limited to approver groups; lowering an environment's approval policy needs an administrator.
- [x] WMI-2181 — An apply runs only the sealed plan it was approved for, once: the same commit, environment, variables, Credential, image digest and state version, or it fails and asks for a new plan; destroys confirmed by the environment's name; API keys and AI clients never ask for or approve an apply.
- [x] WMI-2182 — Interrupted applies end as Outcome Unknown with what is known, are never run again by themselves and keep the state locked until someone unlocks it.
- [x] WMI-2340 — State tokens with a set lifetime that renew and stop working when their creator loses the right, and the state of an interrupted apply read back from its stopped container and kept as a marked version.
- [x] WMI-1456 — Ansible dynamic inventory from WeManageIt Inventory, grouped by tag, kind and Stack, run over step-ca SSH certificates.
- [x] WMI-1457 — Playbook runs in check mode first, then apply, with host and tag limits per run; checks connect only as an optional Check Login or through an approved Check On Hosts, and diffs are an opt-in per environment.
- [x] WMI-1458 — Vault secrets through OpenBao or Shared Configuration.
- [x] WMI-1459 — Results per host and task, with failures grouped.
- [x] WMI-1460 — Schedules, and Flow nodes Run Playbook and Run Plan.
- [x] WMI-2101 — Plan schedules per environment.
- [x] WMI-2341 — Ansible runs reach only Servers the run's person may run commands on and log in to, with one short-lived SSH certificate per run; untrusted commits get a syntax check only, and schedules act as their owner and pause when the owner loses the right.
- [x] WMI-2183 — Built-in state refused for untrusted plans and unapproved images, repository backend overrides refused, and environments with state removed only by an administrator who confirms its name.
- [x] WMI-2184 — State tokens for the HTTP backend, shown once, with writes that need the lock, the lineage and a newer serial, audited use, and `wmi iac state` and `wmi iac outputs`.
- [x] WMI-1461 — Scheduled drift checks per environment with resource-level reports and `iac_drift_detected` alerts.
- [x] WMI-1462 — Reconcile or accept drift in one click.
- [x] WMI-1463 — Policy checks before apply with OPA (Rego) policies, policy sets per environment and waivers with expiry; tflint, Checkov and Trivy configuration scans are WMI-2540.
- [x] WMI-1464 — Optional cost estimate from user-supplied Infracost-compatible output.
- [x] WMI-2541 — Policies evaluated inside Core by a bounded evaluator (time and size limits, no network or runtime functions) on masked changes only; repository policies only add failures and are never waived.
- [x] WMI-2542 — Policy results checked when an apply is asked for and again when it starts; waivers by administrators only, audited and revocable, never by AI clients.
- [x] WMI-1465 — Resources created by IaC tagged and linked to assets, with a "managed by" badge and detection of unmanaged resources through the cloud plugins.
- [x] WMI-1466 — IaC usable as a backend for cloud provisioning.
- [x] WMI-1467 — `wmi_iac_run_*` metrics, audit, and the project README embedded in the Docs workspace.
- [x] WMI-1468 — `wmi iac` CLI and MCP read tools; starting plans and applies stays with people in the web app and CLI, never AI clients.
- [x] WMI-2560 — Managed resources indexed from built-in state (sensitive attributes never read), listed on IaC Resources and in Inventory as IaC Resource assets provisioned by their IaC Environment, and a `wmi_tags` variable on every run.
- [x] WMI-2561 — Cloud servers marked Managed by IaC with their project, environment and address, and a filter for servers no IaC environment manages (`wmi iac unmanaged`).
- [x] WMI-2562 — Cloud pools that scale through an IaC environment's count variable: a plan as the person who saved the pool, never applied by the pool, one at a time, sized by the servers the state manages.
- [x] WMI-2563 — A project's README read by trusted branch plans, shown on the project page and in an IaC Project live block in Docs, as text.
- [x] WMI-2564 — MCP read tools for IaC projects, runs, drift and resources, masked, with no tool that plans, applies or reads state, outputs or plan files.
- [x] WMI-2565 — Resource indexing never fails a state write (a savepoint, logged, and indexed again at start), and text from state, plans, policies and READMEs is stored without NUL or control characters, cut on character boundaries.
- [x] WMI-2566 — Cloud pools through IaC need built-in state, count servers that both state and the provider's wmi_environment_id label agree on, wait while a plan or apply is pending or a plan for the same count changed nothing, and flag plans that go the wrong way so they apply only with the environment's name typed.
- [x] WMI-2567 — IaC's inventory assets, the Managed by IaC badge, a pool's IaC target and metric names follow Read infrastructure as code and the project's Access list; identifiers from state suggest matches and never merge.
- [x] WMI-2543 — Drift reports and alerts resolve when a scheduled run finds nothing different, accepted drift opens again when it changes or its time ends, and drift alerts name only the project, environment and count.
- [x] WMI-2100 — Pulumi projects, with an image per version.
- [x] WMI-2540 — Optional tflint, Checkov and Trivy configuration scans as runner steps, with their findings shown as policy results.

#### Deploy policies

[Deploy policies](DEPLOY-POLICIES.md)

- [x] WMI-3234 — Deploy policy sets on one engine shared with the tenant workload policy, which operator policies can add to and never loosen.
- [x] WMI-3235 — Deploy policy rules for privileges, host namespaces, image tags and registries, limits, health checks, labels, mounts, capabilities, restart policy, ports and networks.
- [x] WMI-3236 — Modes per rule (off, warn, require approval, block), scopes by tenant, server group, label and Applies To, and exceptions with an owner and an expiry.
- [x] WMI-3237 — Deploy policies checked before stack deployments, container creation, GitOps syncs, imports, templates and Flow deployments, with a **Check Policy** dry run.
- [x] WMI-3238 — `wmi policy check` on a Compose file, for pipelines to fail early.
- [x] WMI-3239 — Violations page with links to the fix, notifications on new violations, and a report on what is already running.
- [x] WMI-3240 — Audited break-glass override of a deploy policy with a recent sign-in.
- [x] WMI-3241 — Generic policy packs for hardening, production and game servers, with rights, API, CLI and MCP.
- [x] WMI-4162 — Swarm stacks and services held to deploy policies, approvals, exceptions and blocking readiness rules before Docker is asked, whichever manager answers.
- [x] WMI-4163 — Kubernetes workloads held to deploy policies, approvals, exceptions and blocking readiness rules on every way WeManageIt sends them: forms, YAML, templates, Helm, GitOps, webhooks and kubectl, patches included.
- [x] WMI-4165 — Violations page lists the services of connected Swarms and the workloads of Kubernetes clusters that already run and break a deploy policy, each once, with a link and an exception that names it.
- [x] WMI-4166 — Check Policy and `wmi policy check` read Swarm stack files and Kubernetes manifests, as deploying them would.

#### WeManageIt as a deployment target

[Clients](CLIENTS.md)

- [x] WMI-3242 — Terraform and OpenTofu provider coverage of agent keys, Flows, alert rules, Alerters, monitors, status pages, tenants and quotas, plugin connections, Sections and Shared Configuration, with import and write-only secrets, and lookups of groups and roles.
- [x] WMI-3243 — Provider tests over the plugin protocol and against a throwaway Core, and release files as the Terraform and OpenTofu registries expect them.
- [x] WMI-3244 — GitLab CI components to deploy a stack, check policy, run a Flow, Action or Procedure, wait for a rollout, add a Change Calendar entry and run a restore test, signed in by token exchange.
- [x] WMI-3245 — Ansible modules for the same resources with check mode, and an inventory plugin for Servers and environments grouped by tag and kind.
- [x] WMI-3261 — Groups and roles changed from the provider and the Ansible modules, which needs a way to change access without a browser session.
- [x] WMI-3246 — A pipeline check that fails when a documented resource drifts from the API contract, and a table of provider and Core versions that work together.

### Backup & recovery

#### Core database backups

[Database backups](BACKUPS.md)

- [x] WMI-0173 — Schedules are used for database backups (image update checks keep their own schedule).
- [x] WMI-0274 — CLI: back up database.
- [x] WMI-0275 — CLI: restore database.
- [x] WMI-0276 — CLI: copy databases.
- [x] WMI-0287 — Scheduled Core database backups (Schedules running a Procedure with the backup step).
- [x] WMI-0288 — Default daily backup Procedure on newer installations (and once on upgraded ones; not recreated after deletion).
- [x] WMI-0289 — Gzip-compressed database snapshots.
- [x] WMI-0290 — Local backup storage (`$DATA_DIR/backups`).
- [x] WMI-0291 — Backup from remote systems through the CLI (`wmi backups create|download` with an API key, or `wmi admin database backup` with database access).
- [x] WMI-0292 — Configurable number of retained backups.
- [x] WMI-0293 — Automatic pruning of old backup snapshots.
- [x] WMI-0294 — Restore latest snapshot (`wmi admin database restore --latest`).
- [x] WMI-0295 — Restore a selected dated snapshot.
- [x] WMI-0296 — Database copy functionality through CLI (`wmi admin database copy --to`).
- [x] WMI-0297 — Backup action can be placed inside larger Procedures, such as before an application backup job.
- [x] WMI-0641 — Back up WeManageIt data.
- [x] WMI-0642 — Restore configuration (from the CLI while Core is stopped).
- [x] WMI-0643 — Scheduled backups.

#### Server backup policies

[Backup policies](BACKUP-POLICIES.md)

- [x] WMI-1049 — Integrate a Restic-compatible backup engine with content deduplication, incremental snapshots and client-side repository encryption; allow recovery using the standalone Restic CLI without Core.
- [x] WMI-1050 — Manage named backup policies with an assigned agent, multiple sources, enabled state, manual runs and cron schedules; show last/next execution and policy history through the existing scheduler.
- [x] WMI-1051 — Select files/directories and discovered Docker volumes as backup sources, resolving current mountpoints at execution time and detecting added/removed volumes without restarting agents.
- [x] WMI-1052 — Stream named command-source output directly into backup snapshots, including database dumps, without requiring an intermediate dump file; record each source separately.
- [x] WMI-1053 — Configure administrator-only pre/post backup hooks with arguments, deadlines and explicit failure/cleanup semantics for database dumps and application quiescing; redact credentials and isolate internal engine secrets.
- [x] WMI-1054 — Apply per-policy exclusion patterns, validate source paths and display exactly which sources are protected or skipped.
- [x] WMI-1055 — Attach multiple prioritized destinations to a policy for independent backup copies and 3-2-1 coverage; report partial failure per destination instead of calling the whole policy successful.

#### Repositories, restores and recovery

[Backup policies](BACKUP-POLICIES.md), [Backup administration](BACKUP-ADMINISTRATION.md), [Disaster recovery](DISASTER-RECOVERY.md), [Kubernetes protection](KUBERNETES-PROTECTION.md), [Proxmox](PROXMOX.md), [Notification recipes](NOTIFICATION-RECIPES.md), [Upgrades](UPGRADES.md)

**Repository destinations and credentials**

- [x] WMI-1056 — Back up to S3-compatible repositories, covering AWS S3, MinIO, Backblaze B2 and Cloudflare R2 with endpoint, bucket, prefix and credential configuration.
- [x] WMI-1057 — Back up to SFTP repositories with password or SSH private-key authentication and a bundled client. WeManageIt must also verify host keys.
- [x] WMI-1058 — Support authenticated Restic REST-server repositories, including append-only destination behavior.
- [x] WMI-1059 — Support Rclone destinations and their backend configuration, including Google Drive, OneDrive and Azure Blob, without making each provider a separate scheduler or policy engine.
- [x] WMI-1060 — Create/edit/disable repository destinations; test connectivity and distinguish an uninitialized repository from an existing repository that needs its password before accepting a policy.
- [x] WMI-1061 — Store repository passwords and backend credentials using the existing encrypted, write-only secret infrastructure; preserve credentials when editing masked fields and validate reuse of shared repositories.
- [x] WMI-1062 — Import existing Restic repositories and historical snapshots without requiring their original policy or agent; retain imported provenance and repository-access credentials.
- [x] WMI-1063 — Display deduplicated repository size, last measurement, attached-policy count and active maintenance job for each destination.
- [x] WMI-1064 — Recognize append-only/WORM/object-lock destinations and prevent incompatible forget/prune operations; this capability flag does not itself provision provider immutability policies.
- [x] WMI-1065 — Translate native host paths through explicitly authorized Docker-agent mounts, including Windows drive mappings; detect read-only mounts and unavailable host paths before writes.

**Backup execution and snapshot lifecycle**

- [x] WMI-1066 — Add backup, retention, integrity-check and restore execution handlers, exposing per-destination and per-command-source results, snapshot IDs, sizes and actionable failures through existing live job logs/cancellation.
- [x] WMI-1067 — Serialize jobs sharing a backup repository, expose waiting/busy reasons and configurable queue deadlines, and safely revalidate policy/destination changes before dispatch.
- [x] WMI-1068 — Add explicit opt-in interrupted-backup recovery on agent reconnection, bounded retry attempts and terminal failure reporting; do not change the existing no-replay rule for deployment or restore jobs.
- [x] WMI-1069 — Reconcile the snapshot catalog after backups and retention, and support manual/per-destination or periodic all-enabled-destination synchronization; import external snapshots and remove stale catalog records without mutating repository contents.
- [x] WMI-1070 — List/filter/paginate snapshots by policy, destination, agent, time and import status; expose snapshot paths, tags, source host, size and originating execution.
- [x] WMI-1071 — Remove a snapshot catalog record with explicit confirmation and audit, clearly distinguishing catalog removal from physical repository deletion/pruning (WMI-0293).
- [x] WMI-1072 — Retain recoverable snapshot history after deleting a policy, agent or destination; request replacement credentials and another authorized agent when required.
- [x] WMI-1073 — Add backup dashboard totals, success/failure trends, transferred-size history, recent jobs and drill-down links alongside existing infrastructure status.

**Integrity, browsing and recovery**

- [x] WMI-1074 — Run repository integrity checks manually or on independent destination schedules, with metadata-only, sampled-data and full-data modes; record the last result, affected packs and repair guidance.
- [x] WMI-1075 — Browse snapshot directories and metadata through an online agent with access to the repository, including an alternate agent when the original host is lost.
- [x] WMI-1076 — Stream individual files and ZIP directory downloads through Core without staging full copies; authorize short-lived single-use download tickets and enforce snapshot path boundaries.
- [x] WMI-1077 — Restore a complete snapshot or selected files/directories to the original location or an explicitly chosen target, on the original or a replacement agent, using reviewed restore jobs.
- [x] WMI-1078 — Guard in-place Docker volume restores against running containers and read-only mounts; identify every skipped source and partial result, and document the stop/restore/restart workflow.
- [x] WMI-1079 — Provide restore-test workflows using isolated target paths with cleanup and recorded outcomes. Acceptance must prove recovered data is readable rather than treating a restore exit code as sufficient.
- [x] WMI-1080 — Validate application-level recovery with database import/startup checks, file integrity/metadata checks and measured recovery time; retain evidence tied to the exact snapshot.
- [x] WMI-1232 — Back up a container whole as one recovery point: its volumes and bind mounts, `docker inspect` configuration, Compose files and labels, and optionally its image streamed without staging; consistent through a pause, a stop or commands run inside it, always undone.
- [x] WMI-1233 — Image a whole machine: every local file system with its disk layout (partition tables, file system UUIDs, LVM, boot mode and loader), or whole disks block by block through LVM snapshots; name layouts a bare-metal restore cannot rebuild.
- [x] WMI-1234 — Restore a container alongside the original or in its place (keeping the original), on the same or another server, from a reviewed dry-run plan that names the image source, volumes, bind targets, networks and conflicts.
- [x] WMI-1235 — Restore a machine bare-metal from a recovery environment (live system or netboot running the agent in recovery mode): map disks, review what is erased, confirm by host name, rebuild partitions, LVM and file systems with their UUIDs, restore and reinstall the bootloader.
- [x] WMI-1236 — Choose a container's or machine's recovery point by time (the newest at or before it), with a preview of what it holds.
- [x] WMI-1237 — Test container restores in temporary volumes without a network (running and healthy for a window, then removed) and machine images for bootability; count them in coverage and the backup gate.
- [x] WMI-1238 — Generate one-time recovery commands and iPXE netboot scripts for bare-metal restores.

**Coverage and safe change orchestration**

- [x] WMI-1081 — Map host/container/volume backup coverage to active policies, latest successful copies and latest successful verification, clearly showing unprotected or stale resources.
- [x] WMI-1082 — Add host uptime and reboot-pending inventory fields; reuse existing OS/kernel, hardware, container/image/digest/port and volume inventory rather than recreating it.
- [x] WMI-1083 — Discover Proxmox VM/LXC inventory, status, storage relationships and resource usage through scoped integration credentials.
- [x] WMI-1084 — Detect pending OS/package updates and reboot requirements by supported operating system, showing evidence and inventory freshness.
- [x] WMI-1085 — Flag risky floating/unversioned image references alongside existing current-versus-registry-digest update detection.
- [x] WMI-1086 — Enforce configurable warn/block pre-update backup gates based on exact resource coverage, snapshot age, required destination copies and successful verification; an unverified or unknown backup does not satisfy the gate.
- [x] WMI-1087 — Extend existing one-click/automatic Docker updates with application-health checks and bounded rollback to the previous image/configuration; require an explicit data-restore decision when shared data has changed.
- [x] WMI-1088 — Orchestrate reviewed OS package updates with maintenance windows, reboot handling and post-update verification through existing jobs and Procedures.
- [x] WMI-1089 — Orchestrate Proxmox VM/LXC updates with the same backup gates, approval rules, health verification and recovery reporting.
- [x] WMI-1090 — Apply bandwidth limits to backup, restore and repository transfers, with per-agent/policy/destination settings and visible effective limits.
- [x] WMI-1091 — Add bring-your-own backup encryption keys with versioned rotation, access restrictions, revocation and recovery procedures; distinguish repository data keys from existing Core credential encryption.
- [x] WMI-1092 — Provide a tested full-Core disaster-recovery runbook covering PostgreSQL, data/master.key, CA material, credentials, agent reattachment and independent repository recovery, including lost-host/lost-Core drills.
- [x] WMI-1093 — Support consistent Proxmox VM/LXC backups and restores, including native backup/snapshot integration and verification.
- [x] WMI-1094 — Support Kubernetes workload/PVC and application-aware database recovery with explicit consistency guarantees, namespace/cluster mapping and isolated restore drills; ordinary file copies of live databases are not verified application backups.

**Notifications, operations and platform gaps**

- [x] WMI-1095 — Emit backup success/failure and repository-maintenance events through shared notification channels with policy, job, destination and error context.
- [x] WMI-1096 — Persist per-user in-app notifications with unread count, mark-read and mark-all-read; the existing monitoring-alert badge alone does not satisfy this inbox.
- [x] WMI-1097 — Queue notification delivery with bounded exponential-backoff retries and administrator-visible pending/failed/exhausted outcomes.
- [x] WMI-1098 — Integrate Healthchecks.io-compatible hosted/self-hosted ping URLs per policy, including test/start/success/failure/cancellation, run IDs and summaries; handle interrupted-backup recovery without falsely reporting success.
- [x] WMI-1099 — Provide backup/CVE-specific webhook payload examples and tested recipes for Slack, Discord, n8n and Zapier through the shared outbound webhook channel.
- [x] WMI-1100 — Add rate-limited self-service email password reset for local accounts using configured SMTP and a trusted external base URL, expiring single-use tokens and session invalidation; existing administrator CLI resets remain.
- [x] WMI-1101 — Separate process liveness from readiness checks that verify the database and scheduler, exposing actionable health states to container/Kubernetes probes.
- [x] WMI-1102 — Configure job-log retention separately for informational and warning/error logs, with scheduled pruning, manual prune and a documented keep-forever option.
- [x] WMI-1103 — Package the UI as an installable PWA, preserving existing responsive desktop/mobile layouts and authentication boundaries.
- [x] WMI-1104 — Extend backup-agent support beyond existing Linux amd64/arm64 to Windows, macOS, Linux armv7 and supported MIPS variants; package matching backup tools and document platform limits and hardware acceptance.
- [x] WMI-1105 — Show server/agent versions and update availability, and document compatible rolling upgrades with pre-upgrade backup and readiness checks.
- [x] WMI-1106 — Support optional anonymous deployment telemetry with an explicit user-controlled enable/disable setting and a documented, bounded payload; no backup contents, secrets or vulnerability inventories may be included.
- [x] WMI-1107 — Publish backup administration and recovery documentation covering binary/systemd, Docker/Compose and Helm deployments; expose the same operations through the existing API/CLI rather than a separate wire protocol.
- [x] WMI-1108 — Add backup-specific unit/integration/browser coverage for encrypted repositories, partial multi-destination failures, retention isolation, locks, cancellation, disconnection recovery, tampered/corrupt data and authorized restores; run real-storage/platform acceptance separately.
- [x] WMI-1194 — Recovery points per destination copy, with freshness, integrity check and restore test kept distinct, and the full-page policy editor with review.
- [x] WMI-1195 — Snapshot holds with reason and expiry, retention that dry-runs on the agent and skips rather than guesses, and a retention preview.
- [x] WMI-1196 — Repository replication with `restic copy` as a maintenance action and a Procedure step.
- [x] WMI-1197 — Proxmox Backup Server connector with a pinned fingerprint: datastores, usage, garbage collection, namespaces, snapshots, and verify, prune and sync jobs. Moved into the official Proxmox Backup Server plugin (`wemanageit.pbs`) and back into Core with everything the plugin added (see PBS.md). Live check: `PBS-LIVE`.
- [x] WMI-2600 — Proxmox Backup Server built into the Proxmox area again, on Backup & Recovery → Proxmox Backup Server: every operation of the retired plugin under its name (datastores, snapshots, file downloads, jobs, tasks, remotes, traffic control, tape, access, notifications, certificates, subscription, the server and an API console), read-only until Allow changes, typed confirmation for what removes something, a recent sign-in for access, remotes, power and the console, the Change Calendar, and Activity as `proxmox.pbs.<operation>`.
- [x] WMI-2601 — The retired plugin's connections and the servers saved before it carried over under the same IDs when Core starts, with their token, fingerprint, Allow changes, agent, webhook secret and the events already seen; nothing of the plugin is deleted, and a page notice and `/api/proxmox-pbs-migration` say what waits.
- [x] WMI-2602 — The retired plugin's Flow steps, events, Plugin event triggers, alert names and webhook address keep working once the plugin is removed, answered by Core.
- [x] WMI-2974 — The official catalog retires the Proxmox Backup Server plugin (Retired: Built into Core): listed only while installed, no new installs, its last version kept for updates and uninstalling, its source moved aside rather than deleted.
- [x] WMI-2603 — Proxmox Backup Server health every five minutes (failed jobs and backups, full or unavailable datastores, expiring certificate) and its notifications webhook, each condition alerting once and resolving when it clears.
- [x] WMI-2604 — Which guests a cluster's linked Proxmox Backup Servers protect, with their snapshot count and latest backup, on the cluster's Backups tab.
- [x] WMI-2605 — The WeRecoverIt edition includes Proxmox Backup Server and Proxmox VE's vzdump backups.
- [x] WMI-2606 — Every connection to Proxmox VE and Proxmox Backup Server passes the outbound address guard: private addresses an administrator typed are allowed, cloud metadata never.
- [x] WMI-2607 — Proxmox Backup Server safety: typed confirmations name the datastore and namespace, API Console changes are confirmed as method and path and never touch WeManageIt's own token, downloads are recorded without their contents, moving a server or cluster needs its secret again, and a removed server is never carried over again.
- [x] WMI-2639 — Proxmox guest restore drills in rotation: every few days one guest's newest backup is restored to a temporary guest on a chosen drill storage, checked and removed, guests never drilled first, with alerts when a drill fails or none passed within the days set.

#### Recovery orchestration

[Recovery](RECOVERY.md)

**Recovery: RO1**

- [x] WMI-1469 — RTO and RPO per service and host (Servers, stacks, databases, Proxmox guests and Kubernetes namespaces), keyed by the inventory's service keys, with a site and an out-of-scope switch.
- [x] WMI-1470 — Coverage view: services with no backup, backups older than the RPO, backups never restore-tested, and a single copy or a single site; unknown is shown as unknown and counts as not ready.
- [x] WMI-1471 — Readiness score with an explanation of every point lost.
- [x] WMI-1472 — Alerts `recovery_rpo_breach` and `recovery_untested`.

**Recovery: RO2**

- [x] WMI-1473 — Recovery plans with ordered stages and steps in a visual stage builder, where every move is also a button and works by keyboard; plans are archived and restored, never deleted.
- [x] WMI-1474 — Step types that reuse what exists: restore from a backup policy, run an Action, Procedure, Flow or Runbook, check a service, wait, and manual tasks with instructions; unknown step types are refused.
- [x] WMI-1475 — Step dependencies suggested from the service map, applied with one button.
- [x] WMI-1476 — Variables, per-environment overrides and a dry run that checks Credentials, backups, targets and variables without running anything.
- [x] WMI-1477 — Plan versions with a diff, and an Approval to publish a plan where the settings ask for one.
- [x] WMI-1478 — Import from runbooks and from YAML, and export as YAML for GitOps.
- [x] WMI-1911 — Owners for plan stages and steps.
- [x] WMI-1941 — Approval and notify step types: a step that waits for an Approval from someone else, and a step that sends its message through Notifications.

**Recovery: RO3**

- [x] WMI-1479 — Resumable runs with per-step timeout, retry, abort, pauses for human steps and parallel branches.
- [x] WMI-1480 — Evidence capture: probe screenshots. A Check step can run an uptime monitor's check once and keeps the picture of the page, sealed, with the run.
- [x] WMI-1481 — Declare disaster: a gated action with Approvals, step-up and a reason that starts the plan, notifies channels and opens a timeline; only break-glass overrides a Change Calendar freeze.
- [x] WMI-1482 — Every step audited, with a post-run timeline for incident reviews.
- [x] WMI-1940 — Evidence on each step: log links and check results kept with the run, with secrets masked.
- [x] WMI-1942 — Step conditions (always, failed or a test on a plan variable), rollback stages and an optional parallel-runs switch per plan.
- [x] WMI-1943 — Live run view: the one next thing to do, the current step, the timeline, the run's append-only record and measured times against each service's RTO.
- [x] WMI-1944 — Runs kept in the database across Core restarts and several Cores: fenced step claims, and a step interrupted while starting waits for a person's decision unless it is safe to repeat.
- [x] WMI-1945 — Right `recovery.run`, with each step's rights checked again as it starts and never with a higher role than when the run started.

**Recovery: RO4**

- [x] WMI-1486 — Measured RTO and RPO compared with objectives, with failed drills raising tasks (a `recovery_drill_failed` alert).
- [x] WMI-1487 — Proxmox Backup Server restore verification and database integrity probes as standard verify steps. A plan's **Verify** step: a Proxmox guest's newest backup (Proxmox Backup Server datastores included) restored to a temporary guest in the drill storage and removed, or an SQLite, PostgreSQL dump, MySQL dump or PostgreSQL data directory probe in a restore test.
- [x] WMI-1483 — Drill targets on an ephemeral cloud server or an isolated Docker network on a chosen host. **Drills Run On** chooses a Server set apart, an ephemeral cloud server (asked of Cloud for each drill as the person it runs as, through the connection's rails, the Change Calendar and Cloud's Approvals, destroyed when the drill ends) or a Docker host (an internal network and a locked-down sandbox container from an image already on the host, made for each drill and removed after it). Drills wait for their server or sandbox for **Minutes to Prepare**, need a recent sign-in on these targets and run one at a time per target. Built to Cloud's and Docker's documented interfaces, tested against stand-ins.
- [x] WMI-1484 — Drill isolation at the network level from production dependencies, and production-only credentials refused in drills. Before a drill's first step, its Server's agent tries TCP connections (IP addresses only, nothing sent) to the plan's Servers on the target's ports and to listed production endpoints; any that opens, or none that can be tried, stops the drill. **Production-Only Credentials** (administrators, recent sign-in, audited) marks credentials and backup repositories a drill may never use or hand to its target. Built to documented interfaces, tested against stand-ins.
- [x] WMI-1485 — A cost cap for drills on paid targets. Cloud drill targets need a cap per drill and per calendar month; a drill whose estimate (catalog hourly price for every hour it may prepare and run) passes either, or whose price is unknown, is refused, and one whose server's cost so far reaches either stops and its server is destroyed. Each drill records its cost; the target shows the month's total. Built to documented interfaces, tested against stand-ins.
- [x] WMI-3042 — Recovery drill hardening. A drill's cloud server or Docker sandbox is removed even when step cleanup gives up, with removal retried past the hour, a critical alert naming the server and its cost, and the teardown exempt from the Change Calendar, the hourly destroy cap and a pause (audited). One drill per target, counting one still removing what it made. Each run records what it made and finds an unrecorded server by name. Proxmox verify guests are kept from booting and from the network. Production-only lists cover Proxmox integrations, Cloud connections and the chosen backup's own repository. SSH and SFTP Flow approvals always need a recent sign-in. Database probes are bounded and open SQLite read-only and immutable. Sandboxes run unprivileged. Weakening a drill target needs a recent sign-in.
- [x] WMI-2020 — Drill targets: a Server set apart by the drill tag of the Recovery settings, never deleted, only turned off.
- [x] WMI-2021 — Drill isolation shown when a drill starts and again before every step and engine pass: the target carries the drill tag, runs no service Recovery protects, has no objectives and is named by no step; a drill is refused or stops when it cannot be shown.
- [x] WMI-2022 — Drills act on their target only: restores run as restore tests into a temporary directory there, checks check the target, and notify steps are not sent.
- [x] WMI-2023 — Destructive steps, and Action, Procedure, Flow and Runbook steps, cannot be part of a drill.
- [x] WMI-2024 — Automatic cleanup when a drill ends, whatever its end, with leftovers reported and alerted, and a longest-drill time limit.
- [x] WMI-2025 — Scheduled drills that run as a named person whose account and drill right are checked again each time; losing either pauses the schedule and stops a drill under way.
- [x] WMI-2026 — Right `recovery.drill`; drills never hold back a live run and run one at a time per Server.

**Recovery: RO5**

- [x] WMI-1912 — Step type for DNS or route cutover.
- [x] WMI-1489 — Generated failback plans in reverse order, with data re-sync guidance.
- [x] WMI-2260 — Cutover contribution for plugins (API 12): a records handler, an apply handler that changes a record only while it holds its old value, and an optional maintenance page handler.
- [x] WMI-2261 — Cutover runs that show every record's old and new value before starting, need the run's Approval and an administrator, check the change through configurable public DNS servers within a TTL-based time, and revert in one step to the saved values.

**Recovery: RO6**

- [x] WMI-1490 — Quarterly reports of drills, measured RTO and RPO, gaps and trend, with PDF export for auditors.
- [x] WMI-1492 — Recovery plans and quarterly reports in the AI Knowledge store: each published plan with its steps and its last four quarters' drills and runs, opened again as the person who searches, without cutover values.
- [x] WMI-2500 — `wmi recovery` CLI and MCP read tools for readiness, plans, runs, drill results and the quarterly report.
- [x] WMI-2501 — A quarterly recovery report recorded as a Compliance control's evidence, and plan documentation linked to Docs workspace pages.
- [x] WMI-2502 — Each run's record sealed in the audit trail when it ends and with each person's action.
- [x] WMI-1488 — DNS and route cutover steps through the Cloudflare and Pangolin plugins with pre-checks, TTL guidance and rollback, plus a maintenance page step.

### Security & access

#### Authentication

[Authentication](AUTHENTICATION.md)

- [x] AU-001 — Local password authentication, registration policy and administrator approval/disablement.
- [x] AU-002 — GitHub OAuth, Google and generic/self-hosted OIDC with encrypted client credentials, PKCE, state and nonce validation.
- [x] AU-003 — Explicitly link multiple primary login methods to one account without automatic email matching.
- [x] AU-004 — TOTP and verified WebAuthn passkeys as second factors, with one-time recovery codes.
- [x] AU-005 — Expiring, revocable, hashed API keys with permissions capped by account and key roles.
- [x] AU-006 — Verified LDAPS authentication for LDAP/Active Directory, configurable immutable identities and explicit account linking.
- [x] AU-007 — Manual and scheduled directory synchronization, provisioning and disablement with approval and last-administrator safeguards.
- [x] AU-008 — Provider templates and centralized enterprise authentication without a licensing gate.
- [x] AU-009 — PostgreSQL/OIDC/LDAPS integration tests and desktop/mobile browser workflows, including virtual passkey ceremonies.
- [x] WMI-1128 — Add QR-code enrollment and administrator MFA-reset controls to the existing TOTP/recovery-code UI, with recent-authentication checks, session revocation and audit; underlying TOTP and CLI reset already exist.
- [x] WMI-1129 — Let users edit a profile display name independently of their immutable login identity; retain existing password-change and identity-provider boundaries.
- [x] WMI-1201 — Instance role mappings from exact provider group identifiers (OIDC claim, directory attribute), with explicit administrator grants, role-source ownership, last-administrator protection, simulation and on-demand apply. A subset of WMI-1148–1151.
- [x] WMI-1202 — Identity & access user detail explaining a role's source, identities and groups, workspaces, credentials and denied operations; manual role changes; and session listing and revocation. A subset of WMI-1152, WMI-1153 and WMI-1159.
- [x] WMI-4579 — Administrators can change a person's username. Tests: `internal/modules/auth` TestAdministratorRenamesAccounts, TestUsernameClaimPolicy.
- [x] WMI-4580 — [Connected Apps](CONNECTED-APPS.md): outside programs that people connect with one click and that act with that person's rights. Tests: `internal/modules/auth` TestConnectedAppLogin, TestConnectedAppCodes, TestConnectedAppRefresh, TestConnectedAppAdministration; `internal/server` TestConnectedAppWork; `web/tests/connected-apps.mjs`.

#### Identity and access management

[Authentication](AUTHENTICATION.md)

- [x] WMI-1145 — Expand existing multi-IdP administration with multiple tenants/realms of the same provider type, friendly names/icons/order, optional default selection and email-domain sign-in routing. Treat routing only as a convenience, not identity evidence; retain explicit issuer/provider namespaces and account linking without email-based merging.
- [x] WMI-1146 — Add per-provider invitation, registration/JIT provisioning, approval, allowed-tenant/organization and selected-team SSO-enforcement policies, with restricted initial access. Require proof through the configured provider; preserve separately controlled emergency access and prevent alternate linked login methods from bypassing policy.
- [x] WMI-1147 — Provide a test-before-enable provider flow, redacted claim diagnostics, health/last-success/sync status, known credential-expiry warnings and safe secret/certificate rotation. Support reviewed provider migration with explicit identity remapping, impact preview and rollback; never silently reinterpret existing subject identifiers.
- [x] WMI-1148 — Map trusted provider groups/claims and directory groups to existing WeManageIt teams, scoped roles and permissions using fixed assignments, a visual rule builder and optional bounded declarative expressions. Support claim-path/type validation, stable group IDs, provider-specific nested-group/overage handling and explicit deny/no-access defaults; no arbitrary executable mapping code. Teams do not exist yet (WMI-0232), so scoped targets are the instance role and automation workspace roles.
- [x] WMI-1149 — Define deterministic mapping precedence, combination/conflict rules, source-specific grant ownership and administrator-configured privilege ceilings. Require separate approval for identity-administration grants and prevent self-escalation through mapping edits, delegated administration or linking a weaker provider; never copy an external role named Admin into global administration implicitly.
- [x] WMI-1150 — Preview and simulate mappings against redacted real or synthetic claims, show matched rules and effective grants, validate missing targets and show the affected-user diff before apply. Version mapping policy with audit and rollback; a malformed or incomplete group result must not be mistaken for an authoritative empty membership set.
- [x] WMI-1151 — Reevaluate provider-managed grants at login and supported synchronization/revocation events with bounded entitlement freshness. Remove only grants owned by the authoritative source, preserve explicitly authorized manual grants, distinguish stale/unavailable evidence from verified removal and prevent stale privilege from surviving indefinitely; apply session/credential invalidation through WMI-1155/WMI-1159.
- [x] WMI-1152 — Add effective-access inspectors answering what a user can do and who can access a resource, with provider/team/rule/manual-grant provenance, scope, expiry and explicit restrictions. Reuse WMI-0235–0247 permissions and enforce the same decisions on HTTP, WebSocket, CLI and execution dispatch, not just hidden UI controls. Inspects the instance roles and workspace memberships that exist today; resource-level permissions follow with WMI-0235–0247.
- [x] WMI-1153 — Provide a unified user detail view for account state, owner, linked identities, teams, effective grants, MFA enrollment, sessions, API/service credentials and access history; distinguish pending, active, suspended, disabled and deleted states, and enforce scoped administrative visibility. Teams appear as automation workspace memberships until WMI-0232 adds teams; scoped visibility is administrators plus the account's owner.
- [x] WMI-1154 — Add expiring invitations with predefined scoped access, contractor expiry, dormant-account reporting and recurring owner/manager access reviews with auditable retain/revoke decisions. Reuse provider provisioning and SCIM instead of duplicating account creation.
- [x] WMI-1155 — Implement reviewed bulk suspension/offboarding with an impact preview, ownership transfer for schedules/repositories/automations, session/API-key/pending-login revocation and removal of delegated access. Define provider authority over one linked login versus the whole account, address active terminals/streams and queued/running jobs explicitly, and do not let another provider silently recreate or reactivate an offboarded account.
- [x] WMI-1156 — Extend WebAuthn from second factors to passwordless primary sign-in with discoverable credentials, user verification, multiple named authenticators, enrollment/removal policies and tested recovery; preserve RP-ID/origin binding and existing recent-authentication protections.
- [x] WMI-1157 — Enforce MFA/authentication-strength policies by team, role and sensitive action, including phishing-resistant methods for selected privileges. Interpret validated IdP acr/amr/auth_time only through an explicit per-provider trust policy; missing/untrusted assurance requires a local step-up or denial, never an assumption that SSO satisfied MFA.
- [x] WMI-1158 — Add in-app step-up authentication for authentication-policy edits, privileged grants, MFA/recovery changes, destructive restores and other configured sensitive operations. Bind a short-lived proof to the intended operation and reject stale/replayed proofs; replace the current full sign-out/sign-in requirement where safe.
- [x] WMI-1159 — Add user/admin session and device views, individual/all-session revocation, configurable idle/absolute lifetimes and session rotation after authentication or privilege changes. Integrate supported IdP logout/revocation signals with replay validation and bounded reauthentication when signals are unavailable; apply revoked grants to long-lived streams and cached authorization decisions. Every request re-reads the account (no cached decisions); terminals close on suspension, offboarding and elevation end, and other streams pick up changes when they reconnect.
- [x] WMI-1160 — Extend existing notifications and audit with new-factor/recovery/linking/privilege-change alerts, suspicious sign-in events and actionable identity-security summaries for excessive privilege, dormant accounts, missing MFA, stale sync and unused credentials. Record before/after policy and approval evidence with redaction and retention; do not create another notification pipeline.
- [x] WMI-1161 — Add scoped, time-limited privileged-access requests with justification, independent approval, step-up, automatic expiry and usage evidence; support two-person approval for configured critical operations, disallow self-approval and define expiry behavior for existing terminals, streams and queued/running work.
- [x] WMI-1162 — Define audited emergency local-account policy and provider-outage recovery with alerts on emergency use, tested credentials/factors and safeguards against removing the last recoverable administrator. Test recovery independently of Pangolin and the IdP; outages must never automatically disable authentication requirements. Reuse WMI-1100/WMI-1128 for password and MFA recovery controls.
- [x] WMI-1163 — Maintain reviewed, organization-scoped identity/role bindings between the upstream IdP, WeManageIt teams/scoped roles and Pangolin organization roles/resource grants. Prefer stable identifiers and explicitly verified subject correspondence; pairwise subjects may differ between clients, so require supported correlation or approved linking rather than email/name equality. Display network reachability separately from WeManageIt action permission.
- [x] WMI-1164 — Support capability-gated mapping modes: shared-IdP alignment with read-only drift reporting, Pangolin-authoritative role import through authenticated server-side API lookup, or explicit WeManageIt-managed Pangolin assignment. Select one owner per grant, constrain imported privileges and managed objects, and reject circular/bidirectional reconciliation that can recreate revoked access; integrate WMI-1131/WMI-1137. Built on the WMI-1131 adapter (capabilities, editions, retries). Blueprints (WMI-1137) define resources and their roles, not who holds a role, so managed assignments do not compete with blueprint owners.
- [x] WMI-1165 — Preview IdP claim/group → Pangolin organization/role → resource access alongside the corresponding WeManageIt grants. Validate existing target roles and exact role names, handle rename/delete and unmatched results explicitly, and gate multiple-role assignments on actual edition support. Do not silently broaden access or select an arbitrary role when a single-role edition cannot represent the mapping; offer a reviewed supported alternative or block apply.
- [x] WMI-1166 — Reconcile grants through existing jobs with before/after evidence, bounded retries and partial-failure reporting; distinguish Pangolin IdP mappings reevaluated at login from continuously refreshed entitlements. Coordinate membership removal, temporary elevation expiry and user suspension across systems, measure revocation delay and expose unsupported session/client revocation rather than claiming immediate termination. Removing one organization membership must not delete the global Pangolin user or unrelated memberships.
- [x] WMI-1167 — Restrict Pangolin role/resource-policy administration to explicitly authorized WeManageIt scopes and connector permissions; validate organization boundaries, cross-provider collisions, role-union expansion and raw TCP/UDP limitations. Never grant WeManageIt administration from a Pangolin login, same-named role, unvalidated claim or forwarded header; reconcile emergency containment with the configured IdP/blueprint owner so login or GitOps cannot undo it.
- [x] WMI-1168 — Extend authentication/authorization tests for multi-provider collisions/linking, privilege escalation, role precedence, nested/overage/missing claims, malformed mapping expressions, stale entitlement, SCIM replay/partial failure, offboarding, assurance bypass, step-up replay, session revocation, temporary-elevation expiry and emergency recovery. Add Pangolin contract tests for organization isolation, edition limits, missing/renamed roles, competing owners and partial cross-system revocation; reuse WMI-1144 connector fixtures. SCIM replay and partial-failure cases arrive with SCIM itself (WMI-0936); real providers and Pangolin editions remain under IAM-LIVE.

Sources: [Pangolin users and roles](https://docs.pangolin.net/manage/access-control/create-user), [Pangolin IdP provisioning and role mappings](https://docs.pangolin.net/manage/identity-providers/auto-provisioning), [Pangolin Integration API](https://docs.pangolin.net/manage/integration-api), [OIDC Core](https://openid.net/specs/openid-connect-core-1_0-18.html), [SCIM 2.0](https://www.rfc-editor.org/info/rfc7644/), [OWASP session management](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html), [OWASP MFA guidance](https://cheatsheetseries.owasp.org/cheatsheets/Multifactor_Authentication_Cheat_Sheet.html).

#### Vulnerabilities

[Vulnerabilities](VULNERABILITIES.md)

- [x] WMI-1109 — Correlate known CVEs with installed host packages and running container-image components, linking affected resources and versions to advisories.
- [x] WMI-1110 — Collect versioned OS/package and container-component inventories and generate/import SPDX or CycloneDX SBOMs; key image evidence by immutable digest and platform, not mutable tag alone.
- [x] WMI-1111 — Integrate maintained vulnerability scanners through versioned adapters, with on-demand, scheduled, image-build/pull/deploy and inventory-change scans; route execution through existing agents/jobs.
- [x] WMI-1112 — Refresh advisory databases with source provenance, timestamps and offline-cache support; display unsupported ecosystems, stale data and scanner errors distinctly from zero findings.
- [x] WMI-1113 — Normalize and deduplicate findings by advisory aliases, component/version, artifact identity and affected resource; preserve first/last-seen timestamps, scanner evidence and finding history.
- [x] WMI-1114 — Determine affected and fixed versions using ecosystem/distro advisories, including vendor backports; flag uncertainty and false-positive disputes without silently discarding evidence.
- [x] WMI-1115 — Prioritize findings using severity/CVSS, known exploitation, EPSS where available, fix availability, workload exposure and asset criticality, with transparent source timestamps and rationale.
- [x] WMI-1116 — Provide a vulnerability dashboard with search/filtering by CVE, package, image digest, host, owner, severity, status and overdue remediation; track coverage separately from finding counts.
- [x] WMI-1117 — Assign owners, due dates and states for investigation, fix pending, mitigated, accepted risk and verified closure; retain activity history and evidence.
- [x] WMI-1118 — Manage scoped, expiring risk acceptances and suppressions with justification, approver and automatic reevaluation when versions/advisories change.
- [x] WMI-1119 — Enforce configurable scan/approval gates for builds and deployments, including explicit handling of stale/failed/unsupported scans and audited exceptions; reuse granular RBAC and deployment-governance controls.
- [x] WMI-1120 — Generate a reviewed remediation plan linking each finding to available package upgrades, fixed image digests, rebuilds, configuration mitigations or a documented no-fix condition.
- [x] WMI-1121 — Execute approved remediation plans using existing image builds, updates, GitOps, Procedures and new OS update handlers; enforce backup gates, maintenance windows, canary/batch limits and explicit rollback conditions.
- [x] WMI-1122 — Support reviewed compensating mitigations when patches are unavailable, such as disabling vulnerable features or restricting network access; record residual risk and expiry instead of marking the CVE fixed.
- [x] WMI-1123 — Rescan exact deployed artifacts/packages after remediation and validate workload health before closing findings; reopen findings on recurrence and record before/after evidence, backup IDs and rollback results.
- [x] WMI-1124 — Provide optional AI-generated weekly infrastructure reports, CVE triage, update-risk explanations and draft runbooks grounded in collected evidence; recommendations require review before execution and never receive unrestricted secrets.
- [x] WMI-1125 — Export vulnerability, SBOM, backup-coverage and remediation reports through UI/API/CLI and shared notification channels; include evidence freshness, unresolved risk and recovery readiness.
- [x] WMI-1126 — Apply resource-level access control, credential redaction, audit attribution and data-retention rules to scan results, SBOMs, mitigation plans, backup catalogs and recovery downloads using the existing security framework.
- [x] WMI-1127 — Validate the full discovery-to-remediation lifecycle against known-vulnerable/fixed fixtures, distro backports, stale advisories, false-positive exceptions, denied approvals, failed backup gates and failed rollback; separately verify representative real hosts, registries and workloads.
- [x] WMI-1198 — Contextual vulnerability links: server, stack and container pages open the canonical findings filtered by image.
- [x] WMI-2054 — Fix candidates for image findings: newer digests of the same tag and newer tags on the same track, pulled by digest and scanned before they are offered, with a verdict and evidence per finding, findings they would add, fix states and recheck dates; plans update containers to the checked image with rollback and verification ([design](design/vulnerability-remediation.md), phase a).
- [x] WMI-2055 — Fixes through what owns the image: releases of apps plugins manage (plugin API 5 `apps`, such as Mailcow) applied as one step, plugin catalog versions (`images`), saved stacks' Compose files changed in place with rollback, and merge or pull requests to the repository that owns a stack (GitLab, GitHub, Gitea, Forgejo), verified once they run (phase b).
- [x] WMI-2056 — Fixes for servers' own packages through the agent: candidate versions from apt, dnf, apk, zypper and pacman compared with the fix by the distribution's rules, optional OSV notes, installs of the exact versions, restarts of services and containers still running replaced files, and server restarts in maintenance windows, with findings that wait for a restart verified after it (phase c).
- [x] WMI-2057 — Patch plans before they run: what each plan clears, probably clears and leaves with why, risk and estimated downtime; dry runs of every step (registry, Compose and Git diffs, package simulations, predicted restarts, windows and backup gates); approval through Approvals by administrators (remediation kind), automatic rules for the next window, out-of-date steps skipped, and mitigation suggestions with recheck dates for findings without a fix; the Fixes section, fix-state filter and Patching policy in the UI (phase d).

#### Software supply chain

[Supply Chain](SUPPLY-CHAIN.md)

- [x] WMI-3550 — CycloneDX and SPDX documents kept per image digest and per Stack, and taken in from CI through the API.
- [x] WMI-3551 — Search components by name, version, licence and package URL, with the services that run them.
- [x] WMI-3552 — Verify image signatures by key and by identity, with trust roots an administrator sets.
- [x] WMI-3553 — Read build provenance and other attestations, with results kept per digest.
- [x] WMI-3554 — Deploy rules for who signed an image and which repository built it.
- [x] WMI-3555 — Licence rules with allow and deny lists, exceptions that end, and reports.
- [x] WMI-3556 — Import and export VEX statements that mark a vulnerability as not affecting a product, with the reason.
- [x] WMI-3557 — Services on an old or retired base image, linked to an update proposal.
- [x] WMI-3524 — Deploy rules on the agent, for edge deployments it repeats while Core is away and for restarts of what exists already.
- [x] WMI-3558 — Retention and scanning for the registry add-on.
- [x] WMI-3525 — Deploy rules checked for Stacks, containers, Swarm and Kubernetes against the content that then runs, with a decision for images no rule covers.
- [x] WMI-3559 — Supply Chain pages under Security & Access and Sections, with API, CLI and MCP.

#### Docker security controls

[TLS and environment security](TLS.md#environment-security-restrictions)

- [x] WMI-0413 — Restrict bind mounts per environment. Delivered by WMI-0665; restrictions apply to everyone, and only administrators can create containers.
- [x] WMI-0414 — Restrict privileged mode per environment. Delivered by WMI-0665.
- [x] WMI-0415 — Restrict host namespaces, devices, added capabilities, security options and sysctls per environment. Delivered by WMI-0665.
- [x] WMI-0417 — Environment-level security options. Delivered by WMI-0665.

#### Audit

[Audit trail](AUDIT.md)

- [x] WMI-0226 — Comprehensive, transactional configuration-change auditing: every API operation that can change something is recorded before it runs and refused if its entry cannot be written, with its route, parameters and redacted JSON body, then completed with its outcome and status; configuration changes written with `platform.AuditTx` commit their entry, with redacted before and after values, in the same transaction as the change.
- [x] WMI-0227 — Execution auditing for all operations, not only jobs: direct container, stack, terminal and other operations get the same write-ahead entries, sensitive reads (logs, inspections, sources, file contents, downloads, exports, reveals) and WebSockets are recorded as access, and entries cut off by a restart become interrupted.
- [x] WMI-0572 — Failed-authentication and rejected-authorization logging: every 401 and 403 (invalid sessions, API keys and tokens, wrong factors, missing permissions, missing request protection, cross-origin) is recorded with the person when known, address, path, error and user agent, once per request and at most 20 a minute per address and kind, counting the ones skipped.
- [x] WMI-0574 — Comprehensive, tamper-evident administrative audit trail: entries are sealed in commit order into an HMAC-SHA-256 chain keyed from the master key; verification reports changed entries and missing sequence numbers, retention keeps an anchor, and exports and forwarded entries carry sequence numbers and digests for comparison with the head.
- [x] WMI-0575 — Export logs externally: JSON lines and CSV exports of filtered history (oldest first, up to 100,000, formula-safe CSV), and forwarding of the audit trail and Core and worker logs to external destinations with at-least-once delivery, cursors, backoff, lag and a test entry.
- [x] WMI-0576 — Syslog and SIEM integration: RFC 5424 syslog over UDP, TCP or TLS (RFC 6587 octet counting, custom CA) as JSON or CEF, and HTTP(S) collectors as JSON lines or Splunk HTTP Event Collector with a write-only header; per-destination categories and sources, and retention that waits for every destination.
- [x] WMI-1022 — Audit filtering by person, event (exact or prefix), resource, result, category, free text in the details and time range, with filter suggestions, paging and the same filters on exports.
- [x] WMI-4590 — Forwarded and exported audit entries name their format, `wemanageit.audit/1`, and their product. Tests: `internal/modules/audit` TestForwarding, TestSyslogFormats.

#### Permissions and roles

[Permissions](PERMISSIONS.md)

- [x] WMI-0232 — Groups (teams) with membership provenance (manual, provider role mappings, SCIM), delegated managers who change manual members, an optional instance role owned by the group, and shared resource permissions and role templates.
- [x] WMI-0233 — Super administrators: only they make administrators, change other administrators, make super administrators and hand out identity administration; the first account is one, upgrades promote existing administrators when none exists, one always remains, and `wmi admin promote` restores one.
- [x] WMI-0235 — Resource-specific permissions on one server, stack, build, repository, checkout, Procedure, registry or backup policy, enforced once per request for sessions, API keys, run tokens, the CLI and WebSockets, with executions re-checked when they start.
- [x] WMI-0236 — Resource-type-wide permissions (`*`) on every resource of a kind.
- [x] WMI-0237 — Regular-expression permissions (`re:<expression>`) matched against resource names and IDs.
- [x] WMI-0238 — Permission levels Read, Execute and Write, mapped from each operation's method and path; a permitted request runs with the role its operation needs, cannot point a resource at a server the person cannot run things on, and never reveals masked values.
- [x] WMI-0239 — Feature rights (identity, infrastructure, deployments, security analysis, backups, auditing, workers, settings, creating servers and builds) and built-in and custom role templates combining rights with scoped permissions; destructive restores, backup deletion, recovery-material export, remediation approval and the authentication policy are separated rights that, with separation of duties, administrators need too.
- [x] WMI-0240 — Separate Logs permission for container, service and pod logs.
- [x] WMI-0241 — Separate Inspect permission for container inspections and image history.
- [x] WMI-0242 — Separate Terminal permission for opening terminals, one-off commands and your own sessions.
- [x] WMI-0243 — Separate Attach permission for other people's terminals on a server.
- [x] WMI-0244 — Separate process-list permission, with a new container process list (`docker top`).
- [x] WMI-0245 — Create servers right for servers, enrollment keys and clusters.
- [x] WMI-0246 — Create builds right.
- [x] WMI-0247 — Default group permissions through the Everyone group's permissions and role templates.
- [x] WMI-0249 — Optional resource mode, where permissions are the boundary for non-administrators, with transparent mode giving everyone read access.
- [x] WMI-0927 — Manage super administrators and the built-in DevOps role (settings, audit and service logs read-only, workers) from each person's page.
- [x] WMI-0937 — Instance groups as role-mapping targets: provider groups and claims add people to groups through the shared mapping engine, with source ownership, ceilings, and confirmation plus a second administrator's approval for groups that grant administrator.
- [x] WMI-0928 — Workspace admin, developer, operator and viewer roles: developers create, edit, test, deploy and run items, operators run them, viewers read; requests are raised per item and runs carry the delegation, re-checked when they start and inherited by Flow and Procedure steps, with Action credentials acting with the person's own access.
- [x] WMI-0930 — Folder and item permissions (read, run, write) for members and workspace groups, shared by workspace admins and folder owners, and restricted folders that hide their items from members not named, in the catalog, details, search, item operations and queued runs.
- [x] WMI-0938 — Service accounts: automation identities that never sign in interactively, with an accountable owner, purpose, expiry, last use, independent suspension, keys capped at the account's role and rotation with a bounded overlap (0–168 hours); they take roles, groups and permissions like people, and every change is audited.
- [x] WMI-0939 — Trusted JWT issuers: signed tokens act as service accounts only for an exact issuer and audience, allowed algorithms, keys from a JWKS URL, OpenID discovery or a static set (with rotation by key ID), bounded lifetimes, subject and claim rules with role caps, and revocation by token or subject; sign-in ID tokens are refused by audience and nonce.
- [x] WMI-0941 — CI/CD workload federation: GitHub Actions and GitLab CI tokens restricted by repository, refs, environments and protected refs, with pull-request and merge-request pipelines (fork code) refused unless allowed, exchanged once each for a key lasting at most 60 minutes of the service account's scope.
- [x] WMI-0936 — SCIM 2.0 provisioning: per-connector bearer tokens that see only their own accounts and groups, stable externalIds, idempotent create (409 on reuse, never adopting accounts by name or email), atomic PUT and PATCH (Entra ID's string booleans), filters and paging, deactivation and deletion through the existing suspension or offboarding (never reactivating an offboarded account), groups with connector-owned memberships and roles, linking at first sign-in by a configured identity claim, drift reports and audit.
- [x] WMI-0935 — SAML 2.0 sign-in through the maintained crewjam/saml library: signed or encrypted assertions validated for signature, issuer, audience, destination, InResponseTo and time conditions, one-time assertion IDs, no IdP-initiated sign-in, a same-site finish step binding the browser, metadata from a URL refreshed daily or on demand for certificate rotation with expiry warnings, and the shared provisioning, SCIM linking, mapping, enforcement and assurance policies; tested end to end against the library's identity provider.
- [x] WMI-0940 — Identity-provider guests for apps: a provider policy turns new sign-ins into guest accounts (viewer, no password, untouched by role mappings and groups) limited to app traffic and their own account; apps admit guests from chosen providers and optionally groups, offer their sign-in buttons and return guests to the app; guests cannot use apps whose backends run as the viewer.

#### Compliance and drift

[Compliance](COMPLIANCE.md) · [design](design/compliance-drift.md)

- [x] WMI-1267 — Compliance scans against benchmarks, with evidence per check, scores per server, stack, container, cluster and workspace, and mappings to frameworks.
- [x] WMI-1268 — Policies checked before changes land, blocking or flagging them, with approvals recorded as time-limited waivers.
- [x] WMI-1269 — Drift findings for changes made outside WeManageIt and for definitions that differ from what was deployed.
- [x] WMI-1270 — Waivers with an owner and an expiry date, remediation through reviewed Procedures and Actions, `compliance` alerts that incident rules can pick up, and reports.

#### CrowdSec

[CrowdSec](CROWDSEC.md)

- [x] WMI-1493 — Read through the agent with fixed read-only `cscli` commands on the host or in the CrowdSec container: decisions, alerts, bouncers, machines, metrics, hub status and version, on a configurable interval with Refresh.
- [x] WMI-1494 — Optional central LAPI connection with a sealed read-only credential, through the outbound guard or an agent relay, for fleet-wide reads.
- [x] WMI-1495 — Fleet page: servers and LAPIs read, active decisions by scope, type and origin, alerts in the last 24 hours, bouncers and machines with last pull or heartbeat, top scenarios and source countries.
- [x] WMI-1496 — CrowdSec tab per Server with summary, decisions, alerts, bouncers, machines, hub status and history.
- [x] WMI-1497 — Decisions table with value, scope, type, origin as text, scenario, remaining duration and source server, with Unban per row.
- [x] WMI-1498 — Alerts table with scenario, source address, event count, time and the decisions produced.
- [x] WMI-1499 — Code shared with Fail2ban for protected addresses, requests, approvals and history, without changing Fail2ban's behaviour.
- [x] WMI-1500 — Ban and Unban an address, range or other scope with duration and reason on one server or through the LAPI, plus Ban Everywhere and Unban Everywhere.
- [x] WMI-1501 — The same guard rails as Fail2ban: protected addresses, WeManageIt's own address and the requester's address refused, Approvals when configured, step-up for multi-server changes, one request at a time, audited.
- [x] WMI-1502 — Allowlists: view, add and remove entries as reviewed changes.
- [x] WMI-1503 — Hub updates shown and applied as a reviewed Execution under maintenance window and Change Calendar rules.
- [x] WMI-1504 — Bouncer and machine management: create a bouncer key shown once, delete stale bouncers and machines, each reviewed and audited.
- [x] WMI-1505 — Docs state what WeManageIt changes in CrowdSec: hub items and configuration only through reviewed plans, never profiles, notification settings or credential files by hand.
- [x] WMI-1506 — Alerts (`crowdsec_*`): decision spike, protected address banned, LAPI unreachable, bouncer not pulling, machine heartbeat stopped, hub updates available and CrowdSec not answering.
- [x] WMI-1507 — Intrusion protection overview of everything blocked by Fail2ban and CrowdSec, with source, where it is banned, the shared Never Ban list and history; unban goes to the right engine.
- [x] WMI-1508 — `wmi_crowdsec_*` Observe series with a starter dashboard.
- [x] WMI-1509 — CrowdSec bouncers and machines contributed to Inventory.
- [x] WMI-1511 — Edition mapping documented.
- [x] WMI-2850 — Hub catalog per Server (collections, parsers, scenarios, postoverflows, contexts, AppSec configurations and rules) with installed and latest versions, local changes, filters and search.
- [x] WMI-2851 — Install, upgrade and remove hub items as a reviewed plan showing dependencies cscli adds or removes, the effect on detection, locally changed items it overwrites and warnings.
- [x] WMI-2852 — Plans bound to their own hash and to a hash of CrowdSec's state, expiring after a set time; a changed state makes the plan stale; applying needs the Server's name, a recent browser sign-in and the Change Calendar, with an optional second administrator (off by default).
- [x] WMI-2853 — Safe apply on the Server: backup first, state checked again, CrowdSec's configuration test before reload, health check after, and the previous files and items put back on any failure.
- [x] WMI-2854 — Hold hub items out of upgrades and hub update alerts, audited.
- [x] WMI-2855 — Read-only configuration view with secrets masked (credential files never read out), and acquisition templates for log files, the systemd journal and container logs written only to files WeManageIt owns.
- [x] WMI-2856 — Health findings for captcha remediation no bouncer can enforce, AppSec without a bouncer or acquisition, and an unreachable Local or online API, with what each bouncer can enforce.
- [x] WMI-2857 — Scheduled, on-demand and before-change backups of configuration, hub list, decisions, allowlists, registration names and the Local API database, sealed in the vault and bound to the Server and tenant, with restores as reviewed plans.
- [x] WMI-2858 — Registrations seen in 90 days, with missing bouncers and machines registered again and their credentials shown once.
- [x] WMI-2859 — Allowlist entries need a comment, and a range of /16 or wider (/32 for IPv6) needs an explicit acknowledgement.
- [x] WMI-2860 — Plans reach the agent as a signed task artifact, so a Local API database restore of any size up to the limit arrives; Core streams backups into the vault without extra copies.
- [x] WMI-2861 — Database restores replace the live database only after CrowdSec has stopped, keep the copy read after the stop, remove the old -wal and -shm files, and put back only what was actually written; database backups are copied with CrowdSec briefly stopped.
- [x] WMI-2862 — A change cut short is put back with CrowdSec started again: at once when the task is cancelled, otherwise from a root-only journal by the next CrowdSec task, which reports it; the Server's one-plan lock holds until the agent reports that no change runs.
- [x] WMI-2863 — Configuration view for administrators in a browser session only (no API keys, AI clients or delegated roles), with comments dropped, aliases resolved, addresses with credentials, paths or queries and connection strings masked whatever their key, notification files shown as keys only and credential fingerprints kept in Core.
- [x] WMI-2864 — Plans and backups pinned to where CrowdSec runs (the host or its container by ID); a backup of another CrowdSec restores configuration files only, never credentials or the database.
- [x] WMI-2865 — Plan expiry (1 to 72 hours, 4 by default), the Change Calendar and the plan's hash are checked again when a plan runs; a pending plan can be cancelled by its requester or an administrator and blocks other plans no longer than its expiry.
- [x] WMI-2866 — Holds expire after a set number of days (30 by default) and can be renewed, block upgrades through collections that include the held item, raise an information alert while held items have updates, and leave only the held items out of Update Hub.
- [x] WMI-2867 — Failed upgrades put back the previous hub files from a copy kept before the change; the health check waits for CrowdSec's log to confirm the reload; restored files keep their mode and owner and new notification files are private.
- [x] WMI-2868 — Database restore plans name the bouncers and machines that would come back with their old keys and can remove them again in the same plan; locally changed dependencies are shown and only acknowledged items are forced.
- [x] WMI-2869 — Scheduled backups run apart from polling, oldest attempt first, in the Server's tenant, retried after an hour, alert after repeated failures (3 by default) and report an outdated agent once; backups taken before changes are capped per Server (20 by default); hub upgrades alone are Updates in the Change Calendar.
- [x] WMI-2877 — Notification templates (HTTP and Slack webhooks) written only to files WeManageIt owns, as reviewed plans, with the webhook address and header read from secret Shared Values an administrator allowed for notifications, named with their role in the plan, approval and audit, bound to the values reviewed and never part of the plan; the files are always root-only.
- [x] WMI-2878 — Registering a bouncer or machine again can save its new credentials straight into a secret Shared Value for the stack or deployment that binds it, without showing them.
- [x] WMI-2879 — Copies of CrowdSec backups, still sealed, in an S3 Backup Repository; backups past the local count keep only the copy once it reads back exactly, missing copies are found daily and alerted, and restores read it back for their own Server and its tenant only.
- [x] WMI-2880 — Backup and restore of a Local API database kept in PostgreSQL with pg_dump and pg_restore, the password never on a command line, the current database kept first and put back on failure, bound to the database the backup came from and refused for a superuser role unless confirmed.

#### Firewall Management

[Firewall Management](FIREWALL.md)

- [x] WMI-1512 — Firewall Management sidebar entry in Security, with a tab shell, Sections keys and an Overview skeleton.
- [x] WMI-1513 — Engine adapter interface (detect, read state, read logs, stream, diff, validate, apply, rollback, ban and unban, capabilities), with the UI showing only what each engine supports.
- [x] WMI-1514 — Read-only adapters for nftables, UFW, iptables, firewalld, Docker chains, Fail2ban and CrowdSec, with nftables showing the effective ruleset beneath the others.
- [x] WMI-1515 — The active management stack detected per host, with conflict warnings (such as Docker published ports bypassing UFW) and one controlling engine per host.
- [x] WMI-1516 — A normalised rule model, and a normalised security event schema in Observe with one writer per source, back-pressure and sampling.
- [x] WMI-1517 — Live pipeline from agent to browser: pushed changes, counter snapshots at most 5 seconds apart, coalesced deltas, "updated N s ago" and a stale indicator with its reason.
- [x] WMI-1518 — Live update controls: an interval of 1 to 5 seconds per tab, Pause and Resume, pausing in hidden tabs with catch-up, collector budgets per host and a kill switch.
- [x] WMI-1519 — Blocks tab merging Fail2ban and CrowdSec bans per IP.
- [x] WMI-1520 — GeoIP and ASN enrichment from a freely licensed, updatable database.
- [x] WMI-1521 — `wmi firewall watch` streams the live feed.
- [x] WMI-1523 — Cloudflare firewall, bot and rate-limit events mapped into the event schema, with zone health.
- [x] WMI-1524 — Pangolin and proxy tab: access logs, denied requests, auth and SSO failures, top paths and user agents, per-resource rates and error spikes.
- [x] WMI-1525 — Cloudflare tab (read only): WAF events, rate-limit hits, bot scores, security level, country blocks, zone rules and a DNS audit.
- [x] WMI-1526 — Log input (syslog, CEF, JSON) with mapping templates for appliances that only send logs, such as Fortinet, Sophos and Palo Alto.
- [x] WMI-1527 — Agent flow collector from conntrack or nflog counters and the per-process socket table, with optional eBPF or packet sampling; off by default, opt-in per host or group, with CPU and rate caps.
- [x] WMI-1528 — Agent-side aggregation into 1-minute flow records with retention tiers and no payload capture.
- [x] WMI-1529 — Traffic tab: top talkers, per-container egress, protocols, ports, bytes, DNS names, country and ASN, a time scrubber and saved views.
- [x] WMI-1530 — New destination detection and a "what is this host talking to" page.
- [x] WMI-1531 — `wmi_flow_*` metrics.
- [x] WMI-1532 — Exposure map from listening sockets, published Docker ports, Traefik routers, Pangolin routes and Cloudflare DNS records, comparing declared with observed exposure.
- [x] WMI-1533 — Optional external scan from a designated agent, of the fleet's own public IP addresses only (they must be in Inventory), with TLS expiry and banner checks, rate limits and approval for broad scans.
- [x] WMI-1534 — Exposure findings: unexpected open port, service exposed outside Pangolin, certificate expiring and DNS bypassing Cloudflare, each with owner, status and an expiring suppression.
- [x] WMI-1535 — Write support for nftables, UFW, firewalld, iptables, CSF and APF, and for appliances and cloud firewalls (OPNsense, pfSense, MikroTik, OpenWrt, Hetzner Cloud, DigitalOcean, OVHcloud).
- [x] WMI-1536 — Rules tab: rules per host grouped and diffed across hosts, with engine-native rules flagged read-only.
- [x] WMI-1537 — Declarative rule sets bound to groups of Servers, rendered per engine, with rules for the ports Docker publishes through `DOCKER-USER` or WeManageIt's own forward chain.
- [x] WMI-1538 — Safety: dry run, diff preview, lockout check against the Core and administrator paths, and a commit-confirm timer with automatic rollback.
- [x] WMI-1539 — Approvals for broad changes, Change Calendar windows, and full audit with before and after.
- [x] WMI-1540 — Drift detection between observed and declared rules, with adopt observed or reapply declared.
- [x] WMI-1541 — Rule templates: default deny inbound, SSH from admin ranges, game port ranges, and Pangolin or NetBird only.
- [x] WMI-1542 — Game port ranges generated from Pterodactyl allocations.
- [x] WMI-1543 — Threat-intel feeds (CrowdSec blocklists, AbuseIPDB, Spamhaus DROP and ASN-DROP, Tor exit list, own feeds and lists) with scheduled sync, expiry, confidence and action.
- [x] WMI-1544 — Threat intel tab with IP, ASN and country reputation matched against traffic.
- [x] WMI-1545 — Active response rules across sources, with a preview of who is affected, Never Ban respected, and undo.
- [x] WMI-1546 — Cloudflare write actions (IP access rules, Under Attack mode) behind step-up and Approvals, with automatic expiry and tags on rules WeManageIt creates.
- [x] WMI-1547 — Optional path to push CrowdSec decisions to Cloudflare.
- [x] WMI-1548 — Suricata add-on on selected hosts with ET Open and custom rule sets, suppress and threshold, and alert ingestion.
- [x] WMI-1549 — Suricata flow records feeding the Traffic tab.
- [x] WMI-1550 — Optional Zeek add-on for DNS, HTTP and TLS protocol logs.
- [x] WMI-1551 — Pcap snippets on alerts with strict size, time and retention caps.
- [x] WMI-1552 — JA3 and JA4 fingerprints and DNS anomaly lists as enrichments.
- [x] WMI-1553 — Intrusion detection tab with alerts, signatures and rule-set management.
- [x] WMI-1554 — IP pages: first and last seen, hosts and services touched, events, bans, reputation, ASN, geo, reverse DNS, notes, linked cases and guarded actions.
- [x] WMI-1555 — Host pages: exposure, rules, flows, bans, IDS alerts and detections.
- [x] WMI-1556 — Investigations tab with timeline, notes and saved hunts.
- [x] WMI-1557 — Overview with posture score, blocked and allowed trends, top attackers and engine health; Alerts tab for `crowdsec_*`, `fail2ban_*` and `firewall_*`; Logs tab with unified search and saved queries.
- [x] WMI-1558 — Scheduled reports (weekly attack summary, exposure changes, ban statistics) and CSV or JSON export.
- [x] WMI-2631 — Proxmox VE firewall as a read-only engine: pve-firewall or the nftables-based proxmox-firewall detected with its version, datacenter, node and guest levels as scopes with groups expanded, IP sets and aliases, its log read with a cursor, logging off shown, and UFW on a Proxmox host flagged as a conflict.
- [x] WMI-2637 — Proxmox users, groups, permissions, realms and API tokens managed from WeManageIt, with tokens flagged for no expiry, expiry, root, full user rights and wide roles, a token secret shown once and never stored or audited, WeManageIt's own token protected from revocation, and a guarded rotation that copies its permissions, checks the new token and removes the old one, with a reminder to rotate.
- [x] WMI-2638 — Proxmox sign-in events read from each node's authentication log through its agent as a Firewall Management event source for detection rules and Active Response, with alerts for failed sign-ins from new addresses and sign-ins outside expected hours.
- [x] WMI-2645 — Network Paths: each listening service classed as proxy, proxy with sign-in, mesh, direct, local only or internal from agent, proxy, scan and Proxmox evidence, declared intents per service, Server or tag, findings with alerts and acceptance, outbound paths of agents and Proxmox guests, and CSV and JSON export.
- [x] WMI-2648 — Network Paths configured layer: host firewall engines and the Proxmox firewall in the firewall column, DNS records and the names the CDN proxies, direct links between Servers, and mesh peers, routes and groups with their access rules from mesh plugins.
- [x] WMI-2649 — Network Paths findings for a proxy target on a public address although a tunnel exists, mesh peers, routes or groups without access rules, and mesh routes unused for 30 days, with the last inbound traffic seen per service.
- [x] WMI-2653 — Network Paths mesh ranges from plugins count only once an administrator approves the exact set, public or over-wide ranges are refused as a finding, and the host firewall state shows its report time and a stale mark.
- [x] WMI-2650 — A Network Paths layer on the Service Map: path nodes joined to each Server with ports and findings, filtered by path class, Server, network and finding, also as a table.
- [x] WMI-1559 — Settings: engines, retention, IP truncation in long-term storage, GeoIP updates, thresholds and privacy options.
- [x] WMI-1561 — Load test at realistic event rates, with retention and downsampling jobs.
- [x] WMI-4160 — Threat feeds sync by themselves when their interval has passed, a failed one waiting for its next interval, without holding up the rest of the firewall's background work.
- [x] WMI-1522 — Traefik and Pangolin access logs parsed into denied, auth-failed and rate-limited events and `wmi_proxy_*` metrics.

#### Secrets management

[Secrets](SECRETS.md)

- [x] WMI-3130 — One inventory of every secret WeManageIt keeps or refers to: Shared Configuration, Credentials, backend references, API keys, webhook secrets, sign-in providers, registry, Git, cloud and backup passwords, and plugin secrets, with metadata only.
- [x] WMI-3131 — Each secret has an owner, purpose, sensitivity and expiry people set, and its created, last changed and last used times; a secret that disappears keeps its history.
- [x] WMI-3132 — Creating a secret in Shared Configuration from the Secrets page, with a generated value that is never shown.
- [x] WMI-3133 — Usage map of the Stacks, containers, Flows, Procedures, Schedules, Actions, apps, triggers, Credentials, connections, infrastructure code and backups that use each secret, filtered by Server; a container counts by Core's own record, and one that only carries the label is marked as not confirmed and gets no value.
- [x] WMI-3134 — Impact preview that scans again and says what needs a redeploy and what reads a new value on its next run.
- [x] WMI-3135 — Deleting a secret that is in use is refused, on every page, unless another administrator approves a forced delete.
- [x] WMI-3136 — Findings for unused, not rotated, expiring, expired, widely shared, weak and reused secrets, with reuse found by keyed fingerprints that never leave Core.
- [x] WMI-3137 — Alerts for expiring, not rotated and unused secrets that name the secret and never its value.
- [x] WMI-3138 — Revealing a secret needs an administrator in their own right, a recent sign-in and a written reason, is audited before the value is read, is rate limited and hides the value again after a set time.
- [x] WMI-3139 — Optional second administrator for every reveal and rotation, which one administrator cannot turn off alone; an approved reveal opens once, only for the person who asked and within a set time.
- [x] WMI-3140 — Automated leak tests over the API, audit trail, alerts, approvals, executions, search and the module's own tables.
- [x] WMI-3141 — The Secrets page in Security & Access of the full app and the security edition, controlled by Sections.
- [x] WMI-3142 — Usage map entries for GitOps repository files and plugin settings that name a secret.
- [x] WMI-3143 — Tenants keep their own secrets, use them in their Stacks by name and reveal them under their own administrators' rules, without seeing the platform's.
- [x] WMI-3145 — Rotation policy per secret: interval, on demand, how it is rotated, grace period, deployment batches, and approval on by default for rotations nobody started.
- [x] WMI-3146 — Rotators for a generated value and for a value a person supplies, keeping the rest of a connection string.
- [x] WMI-3147 — SSH key pair rotator that adds the new key with the old one's options, verifies it and removes the old one after the grace period.
- [x] WMI-3148 — PostgreSQL password rotator that sends only a SCRAM verifier and tests the new sign-in over verified TLS, refusing any sign-in that would show the password.
- [x] WMI-3149 — MySQL, MariaDB and Redis password rotators.
- [x] WMI-3150 — Provider API token rotation through plugins that can create, then revoke, a token, and a plugin API for more rotators.
- [x] WMI-3151 — Rotation of webhook signing secrets and of Credential fields, with the receiver updated.
- [x] WMI-3152 — Safe sequence: check, create, apply at the source, verify, update Shared Configuration, deploy again, verify again, then revoke after the grace period.
- [x] WMI-3153 — Stacks and containers that hold a copy are deployed again a few at a time, with a health check after each; stopped ones stay stopped.
- [x] WMI-3154 — Automatic rollback of the source, Shared Configuration and the consumers already deployed when any step fails.
- [x] WMI-3155 — Rotation of every secret a Server uses after an incident, with a plan shown first.
- [x] WMI-3156 — Rotation when the account of a secret's owner is disabled or deleted.
- [x] WMI-3157 — Rotations respect freeze windows of the Change Calendar.
- [x] WMI-3158 — Rotation history with each step, outcome, duration, who asked and who approved, without values.
- [x] WMI-3159 — Alerts for failed, rolled back and stuck rotations, repeated daily while one is stuck, a limit on how long it keeps its values, and a runbook with the actions that settle it.
- [x] WMI-3160 — `wmi secrets` commands to list secrets, show what uses them and list past rotations; starting one stays in the browser because it needs a recent sign-in.
- [x] WMI-3161 — Flow steps that rotate a secret and that give a reference to one.
- [x] WMI-3162 — MCP read tools for secret metadata and usage that never return a value.
- [x] WMI-3163 — Secrets owned by a group, project, host group or tenant, with rights to use, bind, reveal and manage that each have an Applies To.
- [x] WMI-3164 — People can bind and use a secret in an allowed place without being able to see its value.
- [x] WMI-3165 — A second approver for production secrets only, also for each place a value is saved to (one approval, one save of one content) and each Action, Flow, app table or plugin it is given to; a Stack asks again when its content, repository or branch changes, and a notification to the owner of a secret when it is revealed.
- [x] WMI-3166 — Access requests through Approvals that expire and do not tell whether a name exists, and a break-glass reveal with a loud audit entry and alert.
- [x] WMI-3167 — A Stack sees only the secrets bound to it, and bindings that are broader than needed are reported.
- [x] WMI-3168 — Creating, updating and deleting secrets in OpenBao from WeManageIt, with the backend as the store of record when chosen per secret.
- [x] WMI-3169 — Dynamic database credentials with lease renewal and revocation for Flows and database plugins.
- [x] WMI-3170 — Data keys wrapped by OpenBao transit, with key rotation without downtime.
- [x] WMI-3171 — Capability flags per backend (read, write, rotate, dynamic) for OpenBao, HashiCorp Vault, Azure Key Vault and AWS Secrets Manager.
- [x] WMI-3172 — Backend health, seal status and token expiry with alerts.
- [x] WMI-3173 — A setting per binding that delivers a secret as an environment variable, a file or a file in memory.
- [x] WMI-3174 — A warning on each container whose secrets are visible to Docker inspect.
- [x] WMI-3175 — Scanning of GitOps repositories, container environments and mounted files for values in the inventory.
- [x] WMI-3176 — A warning before a secret is saved in Docs or Work text.
- [x] WMI-3177 — Rotation of the master key without downtime, with a verification report, and a documented backup and recovery procedure.
- [x] WMI-3178 — Encrypted export and import of secret metadata, with values only after a recent sign-in and with a passphrase.
- [x] WMI-3179 — Reports for auditors on rotation compliance, access reviews, reveals and exceptions.
- [x] WMI-4220 — Scan of each new commit of Git repositories for values that look like secrets, by pattern and entropy, off by default, that starts after a push and never stores or shows a value.
- [x] WMI-4221 — Findings in commits can be marked rotated, not a secret or accepted and stay marked, with an alert per repository, and paths and repositories to leave out.
- [x] WMI-4222 — Search of Observe's new log lines for the values of the inventory, in the forms programs write them, off by default; findings do not name the secret, and Exposure does for administrators.
- [x] WMI-4223 — Creating, updating and deleting secrets in Azure Key Vault and AWS Secrets Manager from WeManageIt, with the backend as the store of record when chosen per secret, under the rules of a reveal.
- [x] WMI-4224 — `azurekv://` and `awssm://` references wherever `bao://` ones work, limited to the workspaces and path prefixes of the backend they name.
- [x] WMI-4225 — Core changes or deletes a value in a secret backend only when it created it there, or once another administrator agreed that it may.
- [x] WMI-4226 — Azure Key Vault and AWS Secrets Manager backends are read and written over https only, and in private networks only when an administrator allows it for the backend; link-local and metadata addresses never are, also not through a proxy.
- [x] WMI-4227 — Creating a secret in a backend is held to one request per place over all Cores, takes back a copy whose write was not confirmed, and says when somebody else could read the value.
- [x] WMI-3180 — Trees of configuration files per environment, where children inherit from their parent and may override it.
- [x] WMI-3181 — Templates that refer to secrets, rendered at delivery and never stored rendered; an unresolved reference fails the delivery and writes nothing.
- [x] WMI-3182 — Delivery to hosts into memory-backed storage by the agent, with atomic replace, a content hash and a reload hook; sensitive files go when the agent stops, also after a crash, and a Stack's files go when their approval is revoked.
- [x] WMI-3183 — Assignments of a tree to hosts, host groups or Stacks, cut off when access ends, with the last delivered version and drift per host.
- [x] WMI-3184 — Versions, named checkpoints, compare and restore of a tree, with approval for assignments marked production.
- [x] WMI-3185 — Time-limited and usage-limited onboarding keys that let hosts join a group.
- [x] WMI-3186 — Path allow-list, size limits and protection against symlinks and traversal for delivered files.
- [x] WMI-3187 — The Config Files tab, its API and its `wmi secrets files` commands.

#### Security analytics

[Security analytics](SECURITY-ANALYTICS.md)

- [x] WMI-1562 — Detection rules over Observe logs and security events, with Sigma YAML import and a native editor that tests against the last N hours.
- [x] WMI-1563 — Rule lifecycle: draft, enabled, tuned with expiring suppressions, disabled; severity, MITRE ATT&CK tags, references, hit counts and false-positive marks.
- [x] WMI-1564 — Starter host rules: SSH brute force and success after failures, new admin login from a new country or ASN, sudo anomalies, privileged containers, new listening ports, Docker socket access and rare outbound countries.
- [x] WMI-1565 — Starter platform rules: WeManageIt audit anomalies (mass delete, new API key, rights change, secret reveal), Pangolin auth failures and Cloudflare WAF spikes.
- [x] WMI-1566 — Hits become Alerts and can open or add to a Case.
- [x] WMI-1567 — Agent file integrity monitoring with default paths, baseline hashes with owner and mode, before and after hashes, and exclusions.
- [x] WMI-1568 — Changes from package updates suppressed, and rate caps.
- [x] WMI-1569 — Optional host sensors: new users and groups, `authorized_keys`, cron and systemd unit changes, kernel module loads and container escape indicators.
- [x] WMI-1570 — Opt-in per host or group with CPU and I/O budgets and a kill switch; file contents are never read beyond hashing, except opt-in diffs of allow-listed text paths with secrets masked.
- [x] WMI-1571 — Cases with severity, status, assignee, timeline, linked alerts, events, IPs, hosts and users, evidence, notes, tasks, MITRE tags and closure reason.
- [x] WMI-1575 — Configuration assessment packs as declarative YAML run by the agent (SSH, kernel sysctls, Docker daemon, sudoers, file permissions, time sync, auditd), extending the existing Compliance checks.
- [x] WMI-1576 — Assessment score per host, trend, and exceptions with expiry.
- [x] WMI-1579 — Findings ranked with exposure context from the Firewall Management Exposure tab.
- [x] WMI-1581 — Hunt workbench with saved queries over logs, events and flows, pivots, time compare, export and query to rule.
- [x] WMI-1582 — MITRE ATT&CK coverage matrix of rules, hits and gaps.
- [x] WMI-1583 — Secrets-in-logs scanner using patterns and entropy, with optional redaction at ingest and owner alerts.
- [x] WMI-1584 — Secret scanning of GitOps repositories through a Flow step.
- [x] WMI-1585 — Reports: weekly security digest, top rules, mean time to acknowledge, exposure delta and vulnerability burn-down.
- [x] WMI-1588 — Retention and performance tuning for high event volume, and edition packaging.
- [x] WMI-2870 — Behaviour detectors over flows, DNS records and sign-ins: beaconing, generated domain names, failed-lookup bursts, DNS tunnelling, rare top-level domains, blocked DNS, scanning, unusual outbound volume, success after failures, password spraying and sign-ins from new sources.
- [x] WMI-2871 — Timing- and volume-only findings capped at medium unless other evidence agrees, marked in the list, the finding and its alert.
- [x] WMI-2872 — Per-Server baselines (14 days by default, 7 to 90) with an honest warm-up state, and an exclusion list of networks, domains, Servers and accounts.
- [x] WMI-2873 — Noisy detectors off by default, each detector on for every Server or for chosen environment groups, with its noise level and state shown.
- [x] WMI-2874 — Findings with their evidence, review as reviewed or false positive, alerts from a chosen severity, and JSON and CSV exports carrying schema_version.
- [x] WMI-2875 — Read-only Flow Replay in Hunt: who a Server talked to, slot by slot, over up to 7 days.
- [x] WMI-2876 — Offline `wmi security hunt <path>` over network sensor, journal, syslog, DNS server and cloud audit log files, with TLS certificate, cloud audit and syslog detectors, as text, JSON, CSV or HTML.
- [x] WMI-1572 — Cases created from alerts or IP and host pages, merged, with SLA timers and PDF export.
- [x] WMI-1573 — Response actions from a case (ban an IP, isolate a host with commit-confirm, rotate a secret, disable a user) through Approvals and audit.
- [x] WMI-1574 — Links to Docs postmortem templates and recovery plans.
- [x] WMI-1577 — Host package vulnerabilities matched against OSV and distribution advisories from an offline feed, extending the existing Vulnerabilities features.
- [x] WMI-1578 — Container image scanning with Trivy as an add-on container.
- [x] WMI-1580 — Vulnerability workflow: owner, SLA, accepted risk with expiry, automatic close on fix and links to patch Flows.
- [x] WMI-1587 — "Explain this alert" assistant helper through the AI permission engine, with secrets and personal data redacted.

#### Remote Access

[Remote Access](REMOTE-ACCESS.md)

- [x] WMI-1589 — Connections: a target host or address through a chosen agent, a protocol (SSH, SFTP, RDP, VNC, optional Telnet) and a credential reference, never inline. SSH opens today; the other protocols are catalogued and open with RA4 and RA5. See [REMOTE-ACCESS.md](REMOTE-ACCESS.md).
- [x] WMI-1590 — An SSH connection created automatically for every host with an agent.
- [x] WMI-1591 — Folders, tags, favourites with Quick Access, search and Ctrl+K.
- [x] WMI-1592 — Jump chains through a chosen bastion agent: one hop through the agent (`-jump`, `-jump-ports`, `-jump-networks`).
- [x] WMI-1594 — A `remote.connect` right per connection or folder, with Applies To: Connect access for people and groups, on top of the Terminal permission on the connection's server.
- [x] WMI-1595 — SSH and terminal sessions recorded as timed event streams, output only by default, with input optional per policy: Off, On or Required, per connection Always Record, and optionally every terminal. See [REMOTE-ACCESS.md](REMOTE-ACCESS.md#recording).
- [x] WMI-1596 — Recordings compressed, encrypted at rest and hash-chained per session, with the chain's last MAC in the audit trail.
- [x] WMI-1597 — Replay with speed control, command search, markers, download and time-limited internal share links (per person, 1 to 168 hours).
- [x] WMI-1599 — Retention per policy, legal hold, export for audit and secret masking of stored text.
- [x] WMI-1600 — Audit events for session start, end and termination, and for recording view, export and delete.
- [x] WMI-1601 — Access policies: who (people and groups), what (connections, folders, tags), when (weekly hours in a time zone), how (protocols; clipboard and file transfer as separate rights, off by default, with size limits) and controls (recording required, recent sign-in, approval required, longest session, idle timeout), the strictest value winning.
- [x] WMI-1602 — Access requests for a connection for N minutes with a reason, answered through Approvals by the policy's approver groups and never by the person asking, giving time-boxed access that ends live sessions when it expires or is revoked.
- [x] WMI-1603 — Break-glass access with a required reason, an audit entry, a critical alert at once, a daily limit and a review by another administrator.
- [x] WMI-1604 — Periodic access reviews of standing Connect and Watch access, with grants due for review and unused grants flagged.
- [x] WMI-1980 — `wmi access` commands to list, ask for, cancel and break-glass access requests and to list access policies.
- [x] WMI-1981 — Alert type `remote_break_glass`, linked to Remote Access → Access Requests.
- [x] WMI-1983 — Access policies on a Server's own connection hold every terminal on that Server (Terminals page, CLI, desktop app, API keys, AI tools, container and pod terminals) with all their controls, and refuse one-off commands and consoles that cannot keep them; a refused terminal offers Request Access.
- [x] WMI-1984 — Access requests keep what was approved and need every set of approvers; approver groups by ID; break-glass only from a recent browser or desktop sign-in, never for Everyone or every connection, with its alert sent through an outbox; limits counted with the insert.
- [x] WMI-1606 — Core-side bridge from the guacd add-on to a browser canvas client, reading every Guacamole instruction both ways with size limits. See [REMOTE-ACCESS.md](REMOTE-ACCESS.md#graphical-sessions).
- [x] WMI-1607 — Browser RDP and VNC through the agent tunnel, with credentials injected server-side: guacd reaches the desktop through a one-time relay on Core and the Server's agent.
- [x] WMI-1608 — Clipboard, file transfer, drive mapping, sound and resizing as policy options, off by default, with size limits and an audit entry for each copy and file.
- [x] WMI-1609 — Graphical session recording with in-browser replay, under the same retention and hash chain, keeping the drawing only.
- [x] WMI-2140 — Graphical Gateway settings: the guacd add-on to use, the relay address, the one address guacd connects from and guacd's pinned TLS certificate; guacd on its own internal network, reached in the clear only on Core's own server.
- [x] WMI-2380 — RDP security per connection: NLA by default or TLS only, and the desktop's certificate verified, pinned, trusted on first use then pinned, or ignored by an administrator with an audit entry for each session.
- [x] WMI-2381 — VNC connections without a Credential only where every access policy allows it.
- [x] WMI-2141 — Remote Desktop Credential type for RDP and VNC connections, given to the gateway only and limited to its allowed hosts.
- [x] WMI-1598 — Administrators can watch and end live sessions, and a second user can type with the owner's consent: the owner chooses who may type (Watch access, able to open the connection, and shared typing allowed by every policy), everyone sees who may type, the recording marks who typed, and the owner or an administrator takes it back at once. See [REMOTE-ACCESS.md](REMOTE-ACCESS.md#typing-together).
- [x] WMI-1982 — Change Calendar windows as access policy hours, beside the weekly schedule.
- [x] WMI-1605 — Optional SSH command policy (allow, deny and alert patterns), documented as not a security boundary.
- [x] WMI-1611 — SFTP browser with every upload and download audited with path, size and hash, policy limits, blocked file types and an optional malware scan of downloads. See [REMOTE-ACCESS.md](REMOTE-ACCESS.md#files).
- [x] WMI-1612 — Temporary, approved port forwarding for databases and admin interfaces, reachable only by the requester through Core, from the CLI.
- [x] WMI-1613 — Teleport sessions shown on the Sessions page for platform administrators, opening in Teleport's player; importing Teleport recordings is not feasible, as they stay in Teleport's own format and storage.
- [x] WMI-1614 — `wmi remote` CLI (sessions, end, shared typing, files, forwards, Teleport) and MCP read tools for sessions and requests; no MCP tool opens, joins or ends a session or reads a recording's content, and no setting enables it.
- [x] WMI-1610 — Wake-on-LAN through an agent on the same network: a connection's MAC address, Wake Host and `wmi remote wake` with the same access as opening it, the packet sent by an agent with -jump to its own private networks' broadcast addresses only, one Wake every 30 seconds, audited.
- [x] WMI-2143 — Watching a live graphical session read only, like a terminal: the watcher joins the running desktop at the gateway with guacd's read-only setting and no Credential, Core passes only frame acknowledgements from the watcher, and the same Watch access, limits and audit apply.
- [x] WMI-2382 — Access policies can close connections while a change freeze covers their Server, ending open sessions; break-glass still opens them.
- [x] WMI-2383 — AI act tool to ask for Remote Access, approved by the person and then answered by the connection's approvers; never break-glass.
- [x] WMI-2384 — Remote Access edition mapping and the licences of what it runs, in the editions guide.

#### Traefik

[Traefik](TRAEFIK.md)

- [x] WMI-3619 — Client certificates for Traefik routes: TLS options with an own authority or the step-ca root, its expiry tracked, and a template for a certificate allow list plugin.
- [x] WMI-3620 — Security presets for many Traefik routers in one plan (public app, admin only, internal only, API with a rate limit), a list of open routers, and CrowdSec's bouncer and decisions.
- [x] WMI-3621 — Workspace views of a shared Traefik: only routes confined to the host names an administrator listed, with no addresses, middlewares or errors; every other handler refuses a view, and tenants do not see the plugin.
- [x] WMI-3622 — Traefik secrets kept in sealed storage and hidden in plans, differences, exports, lists and wherever Traefik's own API repeats them.

### Websites

#### Websites

[Websites](WEBSITES.md) · [Websites design](design/websites/README.md)

- [x] WMI-1169 — Websites is the seventh workspace area, with Content, Assets, Code (administrators), Changes, Releases, Onboarding report and Sites pages and a site picker; hash links name the page. Global search finds the sites a person can open by name, domain or repository.
- [x] WMI-1170 — Register a site from a saved Git repository with its branch, content and asset directories, server, container and image repository; versioned edits; disconnecting leaves the repository and container untouched, and a repository in use cannot be removed.
- [x] WMI-1171 — Per-site Editor and Publisher roles; administrators manage members, connections and code. Non-members get 404 on every site route, members below the needed role 403.
- [x] WMI-1172 — Onboarding report for the branch head: framework, build command, package manager, Dockerfile base images, CI and whether it tags images with the commit, content files, images and deployment target, stored per commit and rebuilt on request.
- [x] WMI-1173 — Content extraction proposals through the Claude API (administrator settings with a write-only, encrypted key; Claude Opus 5.5 by default). The proposal is read-only advice limited to files that were sent and new files in the content directory; administrators add it to the draft, where it is reviewed and published like any change. Proposals are not rendered on their own; added to the draft, Compare pages (WMI-1183) checks that they change nothing visible.
- [x] WMI-1174 — Consistency findings for placeholder text, overrides in use, empty text, duplicate record IDs and images that do not exist, each opening the field in Content.
- [x] WMI-1175 — Typed fields inferred from JSON content files, with `wmi.content.json` hints for labels, types, enums, help, record titles and read-only fields; invalid files are reported, not dropped.
- [x] WMI-1176 — Validated forms for content: record lists with add, remove and reorder, enums and image pickers. Derived values are kept as explicit overrides and reported, not computed.
- [x] WMI-1177 — Formatting-preserving JSON patches by pointer that rewrite only the changed bytes and refuse edits whose base value changed.
- [x] WMI-1178 — One shared draft per site with field operations, base values and commit, autosave, per-item discard, version checks and rebase when no edited value changed upstream.
- [x] WMI-1179 — Assets: browse images with the content that references them, add or replace with type and size checks, served inert, committed with the draft.
- [x] WMI-1180 — Administrator Code mode with the shared Monaco editor and per-file diffs in the same draft; a file is changed either in forms or as code.
- [x] WMI-1184 — Field-level review grouped by file: request, approve or reject with a note; any edit withdraws a request or approval.
- [x] WMI-1185 — Publish applies the draft to the branch head as one commit by the editor and refuses, never forces, when an edited value changed upstream. It runs in the Websites module and is followed on the release, because executions belong to administrators while publishers are site members.
- [x] WMI-1186 — Releases wait for CI's image tagged with the commit, replace the site's container with that image, wait for it to run and pass its health check, and record commit, image, digest, approver and outcome.
- [x] WMI-1187 — Release history with deploy again and go back to an earlier release.
- [x] WMI-1188 — Failures (no image, failed redeploy or health check, interrupted publish or deploy) are reported on the release, the draft is kept, and the previous image is restored.
- [x] WMI-1190 — Compose services are redeployed too: the release image is tagged as the service's image reference and the service is deployed from its saved stack, going back to the previous image ID on failure. After the container runs and is healthy, the site's check address (or first domain) must answer below 400 over HTTP, or the release goes back. [Websites](WEBSITES.md#releases)
- [x] WMI-1182 — Previews of the live commit or the draft are built from the site's own source with its Dockerfile, through the existing agent image build. They run as preview containers with a time-to-live (10–1440 minutes), with no production settings or secrets, on an internal network without a route out, with bounded resources. They are served only at random hosts below an administrator's preview domain: GET and HEAD, no cookies, a sandboxing CSP, and reached through an agent task that answers only for labelled previews. Build steps, output and failures are shown as they happen; interrupted builds are marked failed. [Websites](WEBSITES.md#previews)
- [x] WMI-1181 — Live and Draft (or any two ready builds) side by side in sandboxed frames, scrolling together and following each other's navigation, with changed regions outlined with old → new values (solid on the draft, dashed on live), device widths, zoom, and a Live/Draft switch on phones. A preview bridge that Core serves on preview hosts and adds to their pages reports only to the WeManageIt address that started the preview. [Websites](WEBSITES.md#side-by-side)
- [x] WMI-1183 — Preview regions map to content fields through `data-wmi-field="file#pointer"`, with the nearest containing field as a fallback; Find in Content opens a clicked region's field. Compare pages renders each listed route in two builds and compares visible text, images and links, ignoring content hashes and `data-wmi-ignore` regions, so extraction and other refactors can show they changed nothing visible. [Websites](WEBSITES.md#comparing-pages)
- [x] WMI-1189 — Browser tests for the Websites UI flows. `web/tests/websites.mjs` covers connecting a site with the server's validation, preview settings, members, autosaved content edits, review, approval and publishing, deploying a release again, the editor's limits, and every page at phone width. `web/tests/websites-preview.mjs` covers previews, side by side, outlines, Find in Content and Compare pages. The API, permissions, publishing, releases and extraction stay covered by `TestWebsites` and unit tests. [Websites](WEBSITES.md#tests)

### Advertising

#### Advertising

[Advertising](ADVERTISING.md)

- [x] WMI-4400 — Advertising is a workspace of its own, hidden until an administrator shows it to everyone, a group or a person
- [x] WMI-4401 — Sign in to Meta, Google Ads and TikTok with the installation's own app at each, bound to the browser and person that started it, with secrets and tokens encrypted and never shown
- [x] WMI-4402 — Choose which of a sign-in's ad accounts are read; an account left out is never read, and one that is dropped keeps its past numbers
- [x] WMI-4403 — A level per ad account for people and groups, from Viewer to Admin; accounts someone was not given do not exist for them
- [x] WMI-4404 — Campaigns, budgets, spend, impressions, clicks and results read every hour, with each network's request limits respected and longer waits after failures
- [x] WMI-4405 — An overview of spend per day and network beside the period before, one chart per currency, never adding currencies together
- [x] WMI-4406 — Campaigns of every network in one list with state, budget, spend, results and cost per result, searched and filtered
- [x] WMI-4407 — Needs You names sign-ins that ended or soon will, and accounts that cannot run ads, are no longer shared or could not be read
- [x] WMI-4408 — Disconnect withdraws access at the network and says when the network did not confirm it; Remove deletes the accounts and their numbers
- [x] WMI-4409 — MCP tools that read the overview and the campaigns, with names from the networks marked as data
- [x] WMI-4410 — Brands with voice, colors, font, logo, words they never use and small print; products with pictures and links; and customer profiles
- [x] WMI-4411 — One library of uploads, generated ads, imported ads and saved ads, with the sizes of one ad together, search, filters, grid and list, CSV, archive and bulk delete
- [x] WMI-4412 — Every file with its maker, revisions and history, details suggested by AI that a person confirms, and up to 32 tags of its own
- [x] WMI-4413 — Pictures, videos and sounds checked by their content, not their name, with small copies for lists and a storage limit
- [x] WMI-4414 — Image ads from a brand, product, profile, style, offer and mood in 1 to 10 versions and several sizes, with the price shown before they start where it is known
- [x] WMI-4415 — Ad texts written by AI, edited by hand, and redone one field at a time, with words the brand never uses named
- [x] WMI-4416 — Ad Remix: a winning ad's structure read apart from what it sells, and used for another product
- [x] WMI-4417 — Winning ads added one by one or from a zip file, with categories and filters
- [x] WMI-4418 — 14 ready ad styles and prompts with variables, plus one's own, and styles AI thinks of
- [x] WMI-4419 — Video ads put together in the browser from scenes, clips, voice, music and captions, one H.264 file for each size
- [x] WMI-4420 — Campaign builder on one page with a live preview, for Meta with ad sets, audiences, places, placements and ads with pictures or videos
- [x] WMI-4421 — Google Search campaigns with keywords and responsive search ads, and TikTok campaigns with ad groups and video ads
- [x] WMI-4422 — Pages, Instagram accounts, pixels, audiences, places and conversion actions chosen from what the network has
- [x] WMI-4423 — Pictures matched to ad sets one by one, evenly, by AI or by hand in a grid of ticks
- [x] WMI-4424 — Campaign presets, and tracking codes for every account or one
- [x] WMI-4425 — Checks before publishing: the network's rules, the brand's words, the spending limits, and whether the landing page answers
- [x] WMI-4426 — Everything is made paused; starting is a step of its own, now or on a chosen day
- [x] WMI-4427 — A publishing queue with steps, retry, cancel and hold, where a step the network did not answer is looked for before it is repeated, and a person settles what stays unsure
- [x] WMI-4428 — Requests kept within each network's allowance, with pace and retries that can be set
- [x] WMI-4429 — Start, pause, new budgets and negative keywords for running campaigns, with a second look above 50 percent
- [x] WMI-4430 — Ads made elsewhere listed, tied to a picture or brought into the library
- [x] WMI-4431 — Monthly spending limits per currency, network or account that nothing is published, started or raised past, and that can pause what runs
- [x] WMI-4432 — Approval by someone else before a campaign starts or a budget rises, for people, rules and AI alike
- [x] WMI-4433 — Pause All Ads on every page of the workspace and among the kill switches; lifting it starts nothing again
- [x] WMI-4434 — Alerts for ads a network refused, an account that spent far more than usual, failed changes and limits
- [x] WMI-4435 — Reports by ad, ad set, campaign or day with every column Ad Studio has, ready and saved views, search, any dates, CSV and scheduled sending
- [x] WMI-4436 — Patterns of winning ads by cost per result, return and click rate, compared within ad sets, with two levels of evidence and corrected for the number of patterns tried
- [x] WMI-4437 — Ads that are wearing out, by how often people saw them and how far the click rate fell
- [x] WMI-4438 — Results from Web Analytics goals or a webhook, traced to the ad by its click ID, counted once, and sent back to Meta, Google or TikTok without anyone's name or address
- [x] WMI-4439 — Research in Meta's official Ad Library by words or company, saved and repeated daily or weekly, with topics, followed companies, repeats joined, block lists and the requests used
- [x] WMI-4440 — Other companies' ads saved by hand with their address, text and picture
- [x] WMI-4441 — Rules that pause, change a budget, or suggest a new version, by numbers or when a landing page is down, with a dry run and a log, as their owner and under every limit
- [x] WMI-4442 — Experiments of 2 to 4 sides that end when one is clearly better or on their last day, and can pause the others
- [x] WMI-4443 — Reviews of a picture with pinned comments, approval by someone else and links to tasks in Work
- [x] WMI-4444 — A client's page inside its tenant with what ran for it, cost it and brought in, and nothing else
- [x] WMI-4445 — API for everything the pages do, eleven MCP tools that read, and one that asks a person to pause something or change a budget

### Business

#### Companies and people

[Business](BUSINESS.md)

- [x] WMI-4480 — Business is a workspace of its own, hidden until an administrator shows it, closed to tenants, with separate rights to read and manage customers and people
- [x] WMI-4481 — Companies (customers, prospects, suppliers, partners) with details, notes, who looks after them, search, filters, archive and delete
- [x] WMI-4482 — Contacts at each company without an account, one of them the main contact
- [x] WMI-4483 — Work's organisations and their members are companies and contacts, kept once and renamed together
- [x] WMI-4484 — A directory of the people who work here, with role, team, manager, location, first and last day, apart from accounts and linked to them
- [x] WMI-4485 — An org chart without people who left, and a refusal of managers who would report to themselves
- [x] WMI-4486 — CSV import of companies, contacts and people that shows what every row does before anything changes
- [x] WMI-4501 — A company's page with a timeline of calls, meetings, emails and notes, its requests and its incidents, newest first
- [x] WMI-4502 — Servers and monitors linked to companies, with every company's requests, servers and incidents in Business, limited to what each person may see
- [x] WMI-4503 — A health score for each customer from uptime, SLAs, ratings and open requests, with weights to change and what each part counted for
- [x] WMI-4504 — Deals on a board by stage, with their worth and next step, and a prospect that becomes a customer when a deal is agreed
- [x] WMI-4505 — A public lead form with consent to news, limits and a spam mark, leads shared out by turns or rules, and deals made of leads
- [x] WMI-4506 — A forecast by month from the chance of each stage, with chances suggested from closed deals
- [x] WMI-4507 — Follow-ups kept as tasks in Work, with reminders and a private calendar address
- [x] WMI-4508 — Playbooks: Flows that create tasks in Work when someone becomes a customer, a score drops, nobody was in touch, or someone starts one
- [x] WMI-4509 — Past imports to undo for 14 days, which keeps what someone has worked on since
- [x] WMI-4510 — Own fields of eight kinds on companies, contacts, deals and people, in forms, tables, filters, imports and exports
- [x] WMI-4511 — Lists of companies saved with their filters and order, private or shared
- [x] WMI-4512 — Changes to many companies at once that say first what happens to each, with an undo for 14 days
- [x] WMI-4513 — Billing details with tax numbers checked by country and with the EU's VIES service, tax exemptions with a reminder, and payment terms
- [x] WMI-4514 — Reports on sales, customers, support and people as charts, tables and CSV, narrowed by days, person or saved list
- [x] WMI-4515 — Reports sent by email each week or month, to those who may read them
- [x] WMI-4516 — An export of everything in Business as CSV files or JSON, which keeps no copy and is in the audit trail
- [x] WMI-4517 — My Page for everyone in the directory, without a right: policies to read, documents to sign, leave, hours, equipment, jobs and private details, and a page of each team member for managers
- [x] WMI-4518 — Jobs of a person over time with probation, second jobs and planned changes that happen on their day
- [x] WMI-4519 — Leave with balances counted from rules by location, public holidays, corrections and a check before it is sent
- [x] WMI-4520 — Leave answered by the manager or a stand-in, kept as an absence in Work, with a calendar of who is away that hides what quiet kinds are
- [x] WMI-4521 — Checklists for joining and leaving that switch an account on or end it on the day, once an administrator let them
- [x] WMI-4522 — A private page for new starters without an account, to sign, read policies and hand in details, which never shows saved details
- [x] WMI-4523 — Time sheets from work logs and added hours, approved by week, with a CSV file for payroll
- [x] WMI-4524 — Equipment from the inventory or on its own, handed out, confirmed and taken back, with who had it
- [x] WMI-4525 — Policies with versions that people accept, reminders, and news by team or location
- [x] WMI-4526 — Encrypted documents with reminders before they end and simple electronic signatures
- [x] WMI-4527 — Letters written from templates as PDF files
- [x] WMI-4528 — Encrypted private details and pay that open for a reason the person can read, with a second person's check of new bank accounts
- [x] WMI-4529 — Copies and deletion of personal data on request, how long each kind of record stays, and holds
- [x] WMI-4540 — A service catalogue with prices, costs and how each is billed, used by quotes and contracts
- [x] WMI-4541 — Quotes with a preview of what the customer sees, a PDF file, terms by version and numbers without gaps
- [x] WMI-4542 — A private page where a customer reads a quote, asks, accepts or declines, which makes or renews the contract
- [x] WMI-4543 — Discounts above a limit that need approval, and costs and margin only for those who may see them
- [x] WMI-4544 — Contracts with what a customer pays for, covered servers, promised levels against measured ones, included hours, documents and a renewal reminder
- [x] WMI-4545 — Contracts, quotes and what they pay shown on the company and the deal
- [x] WMI-4546 — Purchases that are asked for, approved above an amount, ordered with a number and a PDF file, and received in parts
- [x] WMI-4547 — Supplier bills compared with their order, with second copies found and a reason for paying more
- [x] WMI-4548 — Price requests that suppliers answer on a private page, compared side by side and made into an order
- [x] WMI-4549 — Suppliers with their terms, orders and spending
- [x] WMI-4550 — Stock with places, a least amount, counts, and parts used for a server and its customer
- [x] WMI-4551 — Expense claims with receipts and limits by category, answered by the manager, marked as paid and downloaded for payroll
- [x] WMI-4552 — A month's invoices worked out from contracts, hours over the included ones, projects and expenses, which a person can change or skip
- [x] WMI-4553 — Invoices go to QuickBooks Online or Xero as drafts, once each, with accounts and taxes chosen, or into a CSV file
- [x] WMI-4554 — Invoice numbers, dates and payments read back every hour, and approved suppliers' bills sent if wanted
- [x] WMI-4555 — Who owes what by how late it is, with reminders by hand or on set days
- [x] WMI-4556 — A private page where a customer sees open and paid invoices without an account
- [x] WMI-4557 — Margin by customer with server, service, time and other costs
- [x] WMI-4558 — Margin by project and cost centres, with rates that count from a day and never come from pay
- [x] WMI-4559 — Budgets for purchases, expenses, servers, projects and cost centres, with expected amounts and warnings to whoever answers for them

### Web views

#### Web views

[Web views](WEB-VIEWS.md)

- [x] WMI-1226 — Web views is the eighth workspace area, with Boards, Web apps and (administrators) Embed policy pages. Boards of embedded pages are private to their owner (404 to everyone else, administrators included), up to 50 per person and 48 pages each, ordered, versioned (409 on a stale save) and saved on every change; a first-run screen and empty boards suggest pages found on the servers.
- [x] WMI-1227 — Grid and tabs layouts: twelve-column tiles moved by dragging or the arrow keys and resized from a corner handle or the arrow keys, persisted; a single column on phones; tabs keep opened pages loaded. Each page has reload, open in a new tab, full screen, zoom (50–100%), automatic reload while visible, and editing of its title and address.
- [x] WMI-1228 — Container web interfaces found per server: published TCP ports at the server's address (saved, from the endpoint, or Core's own host for its local socket; loopback-bound and well-known non-web ports left out), Traefik router rules, Caddy and Homepage labels, a `wemanageit.web.url` label and public Pangolin routes from plugins' ingress evidence, with every container's state and health. Needs read access to the server; setting its address needs write access.
- [x] WMI-1229 — Quick-add picker: search containers by name, image, stack, server or address with state and health, one button per address with its source, running-only and server filters, unreadable servers named, the server address settable in place, and any pasted address. Pages from containers show the container's live state and open its page.
- [x] WMI-1230 — Page checks from Core: framing by `Content-Security-Policy` frame-ancestors and `X-Frame-Options`, the title and icon (stored as a data URI); never loopback, link-local, metadata or multicast addresses (also after DNS and redirects), three redirects, 30 checks a minute each. Pages that refuse framing, that the policy blocks or that are `http://` under `https://` show a card saying why with Open in a new tab, and Try embedding anyway for refused framing.
- [x] WMI-1231 — Embedding safety and policy: sandboxed frames (standard, or isolated without cookies, pop-ups or downloads; always isolated on WeManageIt's own host), no referrer, no device permissions, `frame-src` added to the app's Content-Security-Policy, http(s) addresses only and without credentials. Administrators choose who may embed any address, allowed hosts (with wildcards), plain HTTP and page checks; pages already on boards stay and show as blocked; changes are audited.

### Status

#### Uptime monitoring

[Status](STATUS.md) · [design](design/status-monitoring.md)

- [x] WMI-1239 — Status is the ninth workspace area (Uptime monitors, maintenance and status), separate from host Monitoring: Status overview (verdict, counts, uptime over 24 hours, attention list, maintenance, skipped checks), Monitors (search, state, type and tag filters, groups as a tree, bulk pause, resume and delete), linkable monitor pages (`#monitor/<id>/<tab>`: state, uptime over 24 hours, 30 days and a year, response-time chart from 1 hour to 1 year, events, settings), Maintenance and Status settings. Beat bars draw each check by shape, not colour alone.
- [x] WMI-1240 — Monitor types in a shared checker package (`internal/probe`) for Core and agents: HTTP(s), keyword, JSON query (JSONata), real browser (Chromium over a pipe, or a remote browser; screenshots), WebSocket upgrade, TCP port, ping, DNS, SMTP, SIP OPTIONS, SNMP v1/v2c/v3, RADIUS, NTP, SFTP, Globalping, PostgreSQL, MySQL/MariaDB, SQL Server, Oracle, MongoDB, Redis, Kafka producer, MQTT, RabbitMQ, gRPC, GameDig (sandboxed in Deno), Steam, Docker container, push, group and manual.
- [x] WMI-4161 — Real-browser checks reach the network only through the guarded proxy of browser journeys: the page, its redirects and all it loads are checked against the address really connected to, so a name that changes its address cannot lead a public page to a private or metadata address. See [STATUS.md](STATUS.md).
- [x] WMI-1241 — HTTP monitor settings: method, headers and body (JSON, form, XML, raw), accepted status codes and ranges, redirect limit, IPv4/IPv6 only, cache busting, ignoring TLS errors, an expected TLS alert, saving response bodies, retrying only on status failures, upside-down mode, and authentication by basic, bearer, NTLM, OAuth 2 client credentials and client certificates; certificates recorded with the earliest expiry in the chain.
- [x] WMI-1242 — Proxies for HTTP monitors (HTTP, HTTPS, SOCKS4, SOCKS5, SOCKS5h, with credentials), a default for new monitors and apply-to-all; tags with colours and per-monitor values.
- [x] WMI-1243 — Monitors of WeManageIt resources picked from lists the person may read: containers on any Docker server (agents included), Compose stacks, servers (agent liveness, engine or cluster answering), Kubernetes workloads (ready replicas) and Swarm services (running tasks), stored by ID.
- [x] WMI-1244 — Monitor state rules: retries with a retry interval to pending then down, important beats (first, up/down, pending→down, maintenance) recorded as events, resend counting while down, group monitors (down when a member is down), manual monitors set by operators with a note, and push monitors on an Uptime Kuma-compatible URL (`/api/push/<token>?status=&msg=&ping=`, GET or POST, 10 a second per token, digest-only tokens, replaceable, waiting one interval for the first push).
- [x] WMI-1245 — A scheduler for thousands of monitors: one Core at a time under an advisory lock, a timer heap with checks spread over each interval, bounded concurrency (configurable, per type and four per target), skipped-check counting, batched writes with state changes written at once, and a check-now action.
- [x] WMI-1246 — History: every check kept 1–365 days (default 14), minute, hour and day statistics kept 26 hours, 92 days and 5 years, uptime over 24 hours, 30 days and a year, bucketed charts for 1 hour to 1 year, event lists, clearing history, events or statistics, and hourly pruning in batches.
- [x] WMI-1247 — Maintenance windows with these strategies: manual, single, every week on chosen days, every month on chosen days or the last day, every few days, and cron with a duration, in IANA time zones, across midnight and within an optional date range; a group's window covers its members.
- [x] WMI-1248 — Uptime monitors are a resource-permission kind (read; execute for check, pause, resume and manual state; write for changes, deletion, cloning, push tokens and saved responses), filtered in lists in resource mode. Secret settings are sealed and never returned, kept when left empty and removable; saved responses are sealed; every change is audited.
- [x] WMI-1249 — Notifications for monitors through Alerters: down opens a critical `uptime_monitor` alert resolved when the monitor is up, reminders while down, Alerters chosen per monitor (delivering whatever their rules select, still applying minimum level and send-resolved), Alerters ticked on new monitors and added to every monitor, rules by type, monitor and monitor tag otherwise; certificate and RDAP domain-registration expiry warnings on the warning days (`uptime_certificate`).
- [x] WMI-1250 — Notification providers: a destination-kind registry with write-only settings and `GET /api/alerters/kinds`; 37 native kinds (Teams, Google Chat, Matrix, Rocket.Chat, Nextcloud Talk, Pumble, Zoho Cliq, Feishu, DingTalk, WeCom, LINE, Threema, Signal, KOOK, Bale, Stackfield, PagerDuty, Opsgenie, Jira Service Management, Splunk On-Call, Squadcast, GoAlert, Grafana OnCall, Alerta, SIGNL4, Keep, ClickUp, Home Assistant, Pushover, Pushbullet, Bark, Gorush, Twilio, SendGrid, Resend, Brevo, Alibaba Cloud SMS, Teltonika), incident tools closed on resolve; a template webhook kind and 60 presets for other providers; Nostr through Apprise.
- [x] WMI-1251 — Prometheus metrics for monitors with Uptime Kuma-compatible names (`/api/uptime/metrics`, API keys), and a dead-man's-switch heartbeat requested while Core schedules checks, with its last result shown.
- [x] WMI-1252 — Public status pages at `/status/<slug>`: groups of monitors with display names and links, an overall verdict, recent checks drawn by shape, 24-hour and 90-day uptime with a day strip, response time, certificate expiry and tags as chosen, incidents with update timelines and styles, maintenance, logos and files, light, dark and automatic Graphite themes, Markdown descriptions and footers, refresh, noindex, embedding and analytics IDs (Google, Umami, Plausible, Matomo); RSS and Atom feeds, Uptime Kuma's status-page and heartbeat JSON, and Kuma-compatible badges; the Status pages and Incidents screens.
- [x] WMI-1253 — Page CSS cleaned by a CSS tokenizer (no imports, scripts or outside URLs; fuzzed), and isolation: server-rendered pages with no script, a strict CSP with style hashes, `sandbox` on Core's host (an opaque origin), checked uploads (SVG without scripts) served with nosniff, and no private API without signing in.
- [x] WMI-1254 — Unlimited custom domains per status page: Check DNS through the system, Cloudflare and Google resolvers with Cloudflare detection and advice, a routing proof (`/.well-known/wemanageit-status/<token>`, also over plain HTTP) before a name is verified, an optional TXT ownership record, rechecks every 10 minutes (pending) and daily (verified), a status base domain (`<slug>.<base>`), host routing that serves only the page on status names, and certificates through the certificates module (Let's Encrypt on Core's ACME account, Core's local authority, or the reverse proxy), listed under Settings → HTTPS; Traefik and Cloudflare setups documented.
- [x] WMI-1255 — The status page design editor: templates with `wmi-*` slots (overall, groups, one group or monitor, single values, charts drawn by Core, incidents, maintenance, text, logo, feeds), cleaned by an allowlist sanitizer fuzzed for two minutes, Monaco editing with findings by line and a searchable slot reference with insertable examples, five starter designs (Graphite, Graphite Light, Minimal, Classic, Terminal), autosaved drafts, published versions with restore, a colour theme per design, and a live preview rendered by Core with the page's CSP in a sandboxed frame with no permissions.
- [x] WMI-1256 — Docker hosts outside WeManageIt through a read-only socket proxy ([STATUS.md](STATUS.md#docker-socket-proxy)): **Status → Docker sockets** (administrators) stores each host's `tcp://` or `https://` address with a sealed, write-only client certificate, key and CA, and every change and test is audited. The Add dialog gives a `tecnativa/docker-socket-proxy` Compose snippet (`PING=1 VERSION=1 INFO=1 CONTAINERS=1 POST=0`, everything else 0, bound to a private address; `linuxserver/socket-proxy` compatible), a Traefik TCP router and a stunnel configuration with client certificates. Core's transport sends only `GET` to `/_ping`, `/version`, `/info`, `/containers/json` and `/containers/{id}/json` (optionally `/v1.xx`), refusing anything else before it leaves Core, with hard timeouts and no redirects. **Test connection** checks ping, version (API 1.41–1.47), the container list, and that the proxy refuses `GET /secrets`, `GET /images/json` and `POST /containers/wmi-probe-does-not-exist/start` (a 404 is red: "This proxy allows writes; set POST=0"), and flags plain `tcp://` to a public address, which also counts as a plain path on Settings → Encryption. Container monitors can pick these hosts beside servers, and **Add environment** has a *Docker host through a read-only socket proxy* entry that leads to Status.
- [x] WMI-1257 — Agent vantage points: agents started with `-uptime` (and **Run uptime checks** in the install command) receive a versioned `uptime-plan` task over the signed, mutual-TLS channel (verified for agent, digest and version, kept sealed with a key derived from the identity key, mode 0600, and sealed again after renewal), run each monitor on its own schedule with `internal/probe` including system service, PM2 and Tailscale ping, post signed results every 5 seconds or at once on a change of state, buffer what Core cannot receive (24 hours or 50,000) and upload it later marked late, and answer `uptime-probe`; per-monitor vantage settings (core, agents or core+agents; chosen servers or any N by tag; all, majority or any), plans rebuilt on change and resent, asynchronous agents woken for them; the Vantage points screen, the monitor editor's Vantage points section and the monitor page's Checks tab.
- [x] WMI-1258 — Consensus across Core and agents as the design's table (fresh within 2 × interval + 30 s from online agents; Core's path failing raises an `uptime_path` warning once per outage; downs name the agreeing vantage points or say they were not verified; agents-only monitors go unknown without answers), on-demand verification waiting up to 15 seconds when Core's retries are used up, Core's canaries (gateway, 1.1.1.1:53, 9.9.9.9:53 and the public URL by default, configurable) and degraded mode (most canaries failing, or 30 % of checks, at least 5, failing in a minute while agents see up; Core-only downs held back, one `uptime_core` alert, two clean minutes to leave), and 1–3 watcher agents with plain-HTTPS Alerters that send directly when Core is unreachable for 3 minutes, staggered 2 minutes per priority after trying the other watchers' Core addresses, again every 6 hours and once on recovery.
- [x] WMI-1259 — Import from Uptime Kuma under Status → Uptime import (administrators): a 1.x backup file, a live connection to Kuma 1.x or 2.x (Engine.IO 4 / Socket.IO over a WebSocket with time limits, sign-in with a 2FA code, credentials used once; 2.x on SQLite read this way) or Kuma 2.x's MariaDB read-only; what is read is kept sealed. A plan maps monitors with every setting (JSONPath converted to JSONata, push tokens kept, Docker hosts mapped to environments), notifications to native Alerter kinds, template presets or Apprise, tags, proxies, maintenance, and status pages with groups, CSS, footer, the pinned incident and pending domains; each item is new, already here or needs attention with the reason, and is created, updated or skipped as chosen. Applying is an `uptime.import` execution with a result per item, optional history into checks and statistics, and monitors created paused if chosen; applying again skips what exists. `GET /api/uptime/export` writes a Kuma 1.x backup of monitors, Alerters, tags, proxies and Docker hosts, secrets only on request.
- [x] WMI-1260 — Web Push notifications to people's own browsers (VAPID), chosen from the notification inbox.

#### Journey checks

[Journeys](JOURNEYS.md)

- [x] WMI-3217 — HTTP journeys as a monitor type: ordered requests with variables taken from cookies, headers, JSON, patterns and page elements, assertions, retries, time per step, and secrets from Credentials.
- [x] WMI-3218 — Journey safety: the outbound guard and an egress allow-list on every step, secrets masked in results, separate cookies per run, and limits on rate, time and size.
- [x] WMI-3219 — Browser journeys through an optional runner add-on with a documented step format, screenshots on failure, timing, console errors and failed requests, and limits on CPU, memory and time.
- [x] WMI-3220 — Journey screenshots kept only by choice, with a short retention and a warning that they can show secrets.
- [x] WMI-3221 — Journeys from several vantage points, compared side by side, with a quorum before alerting.
- [x] WMI-3222 — Journey results as a step waterfall and history, as service level sources, and as status page components.
- [x] WMI-3223 — Journey checks in the API, CLI and MCP, with rights, audit, Sections, tenant isolation and example journeys in the docs.

### Dashboard

#### Dashboards

[Dashboards](DASHBOARDS.md) · [design](design/dashboard-workspace.md)

- [x] WMI-1274 — Customizable dashboards per person: several dashboards, a grid with drag, resize and a keyboard path, **Manage Dashboards**, dashboard settings, variables and versions.
- [x] WMI-1275 — Widgets for every module and for plugins, read as the viewer, with one batched request per dashboard instead of one per widget.
- [x] WMI-1276 — Sharing with people and teams, JSON import and export, templates, and import of Grafana dashboards (including from Grafana.com by ID).

#### Start page

[Start page](START-PAGE.md)

- [x] WMI-3783 — Start pages of tiles in groups that open apps and links, with a built-in, uploaded or fetched icon and comfortable or compact density.
- [x] WMI-3784 — Shared pages kept by administrators with Applies To for everyone, groups and people, and private pages of a person's own that administrators cannot read.
- [x] WMI-3785 — Tiles found from installed apps, web interfaces of containers and proxy routes, web views and monitors, and installed apps added by themselves.
- [x] WMI-3786 — The state of each tile from a monitor, chosen or matched by address, in words and an icon.
- [x] WMI-3787 — Widgets for announcements, services, open alerts, upcoming changes and backups, read with the viewer's rights.
- [x] WMI-3788 — Arranging tiles and groups by dragging and with the keyboard, with other people's changes never overwritten.
- [x] WMI-3789 — Icons fetched by Core through the web view guard and checked by their bytes; SVG refused.
- [x] WMI-3790 — Wall links that show a shared page without signing in: read-only, 1 to 90 days, addresses hidden unless allowed, removed at once.
- [x] WMI-3791 — A link check that names addresses that do not answer.
- [x] WMI-3792 — Start pages exported and imported as YAML.
- [x] WMI-3793 — The Start page as the first page after signing in, chosen by a person or by an administrator for everyone else.
- [x] WMI-3794 — Tiles in the global search.
- [x] WMI-3795 — Links and announcements for a tenant's members, kept by its Owners and Admins.
- [x] WMI-3796 — `wmi start` lists, shows, exports, imports and checks Start pages and makes wall links.
- [x] WMI-3798 — Start page widgets for gauges, a calendar and what is new in this version.
- [x] WMI-3806 — Limits on wall link requests and wrong links per address, link tokens kept out of the request log, and site icons fetched only for people who may change the page.

### Incidents

#### Incidents and on-call

[Incidents and on-call](INCIDENTS.md) · [design](design/incidents-oncall.md)

- [x] WMI-1277 — Incidents that group alerts, uptime monitors, compliance findings and inbound integrations through incident rules, with states, owners and a timeline; an incident is never visible to someone who could not see its signals unless they were paged for it.
- [x] WMI-1278 — On-call schedules, escalation policies and paging through Alerters, with acknowledgement links that grant one narrow action, **My On-Call**, and escalation that runs once across HA replicas.
- [x] WMI-1279 — Post-incident reviews, incident reports and automated responders that wait for an approval.

#### Paging and push

[Incidents and on-call](INCIDENTS.md#paging) · [Push notifications](NOTIFICATIONS.md#push-notifications)

- [x] WMI-3200 — Web Push to browsers with the open standard and no outside account: a key pair made per install, the private key sealed and never returned, encrypted messages within the size limit, and replacing the keys, which ends every device.
- [x] WMI-3201 — Push devices per person: turn on, test, show details, turn off, a last-result note, up to 10 devices, and removal on signing out, being signed out everywhere, expiry, a gone browser or 180 unused days.
- [x] WMI-3202 — Push messages that name nothing on the lock screen by default, details per device on request, and links that only ever open the app they came from.
- [x] WMI-3203 — Notification categories (alerts, approvals waiting, assigned work, on-call, change events) as one-click preference rows with their own level, formats and digest, under the person's quiet hours.
- [x] WMI-3204 — Push notifications inside a tenant: a browser turned on there gets that tenant's inbox entries only, with the platform's keys and settings out of reach.
- [x] WMI-3205 — Acknowledge an on-call page from the notification itself, once and nothing more, or open the incident when the browser shows no buttons.
- [x] WMI-3206 — Escalation steps that page who is on call, who is next on call, a person, a group or a group's managers, each with its own delay, methods (push, SMS, email, chat) and Alerters such as a voice call service, and a repeat count.
- [x] WMI-3207 — A policy editor with steps to add, move and remove, and a test page for one step that reports how each message went.
- [x] WMI-3208 — Delivery stages per page (queued, held, retrying, sent, delivered, acknowledged, failed, cancelled), with a push page counted as delivered only when its device confirms it.
- [x] WMI-3209 — Fallback to the person's next method when a push page is not confirmed in time or a page fails for good, and to the next step when nobody else can be reached.
- [x] WMI-3210 — One page per person when several targets of a step reach them, and no second page through a method that still has one waiting.
- [x] WMI-3211 — I Am Unavailable: rotations and escalation steps pass over the person, only they see the reason, and schedules nobody covers are named.
- [x] WMI-3212 — Shift swaps that a colleague accepts or declines, and handoff notes sent to whoever comes on call next.
- [x] WMI-3213 — Page On-Call from the On-Call page, the API and a Flow node, joining the open incident when the key is the same.
- [x] WMI-3214 — Low-urgency pages held until a person's quiet hours end, by an administrator's choice.
- [x] WMI-3215 — On-call report per person: pages, incidents, off-hours load by configurable office hours, acknowledgements, median time to acknowledge and failed pages.
- [x] WMI-3216 — Incidents, on-call schedules and paging in the monitoring edition.

### Observe

#### Observe workspace

[Observability](OBSERVABILITY.md) · [design](design/observability-workspace.md)

- [x] WMI-1280 — **Explore**, **Metrics Browser**, **Logs Browser** and **Traces** over WeManageIt's own telemetry and external data sources, with the viewer's reach injected into every query.
- [x] WMI-1281 — **Data Sources** for external systems (PromQL, LogQL, SQL, InfluxQL, Lucene, CloudWatch, Zabbix, JSON and TraceQL query languages), reached through the SSRF guard with sealed credentials; plugin connections as data sources.
- [x] WMI-1282 — **Alert Rules** that raise and resolve ordinary WeManageIt alerts, **Silences** and **SLOs**.
- [x] WMI-1283 — **Ingestion**, **Telemetry Storage** (Postgres by default, or VictoriaMetrics, VictoriaLogs and Jaeger run by Core), **Correlations**, **Snapshots**, and query panels as dashboard widgets.

#### Live data, ingestion and querying

[Observability](OBSERVABILITY.md)

- [x] WMI-1618 — Dashboard query cache never longer than the panel's refresh interval.
- [x] WMI-1615 — Data age measured per path (agent, scrape job, OTLP, remote write), with p50 and p95 data age on the Telemetry Storage page.
- [x] WMI-1616 — Collection interval per server, per scrape job and as an instance default, down to 5 seconds, with an estimate of the extra samples per second.
- [x] WMI-1617 — Samples queryable from the in-memory head as soon as they are accepted.
- [x] WMI-1619 — `$__interval`, `$__rate_interval`, min interval and max data points correct at a 5-second step, with a per-panel min interval.
- [x] WMI-1620 — Refresh scheduler that cancels or skips overlapping ticks, staggers panels, coalesces identical queries and pauses hidden tabs.
- [x] WMI-1621 — Panel freshness: "updated N s ago" and a clear stale state after a failed refresh.
- [x] WMI-1622 — An instance minimum refresh interval, with per-dashboard refresh lists inside it.
- [x] WMI-1623 — New points streamed to time series panels over SSE or WebSocket, falling back to polling (stretch).
- [x] WMI-1624 — Load test of a 60-panel dashboard refreshing every 5 seconds with several viewers, limited to 2 processors and 4 GiB of memory, with the results in the docs.
- [x] WMI-1625 — Storage threshold and VictoriaMetrics recommendation rechecked against the sample rate per collection interval.
- [x] WMI-1626 — A common ingest source definition (name, token, signal, limits, relabelling) reusing ingest tokens, series caps and Ingestion Stats.
- [x] WMI-1627 — A copy-ready client snippet and a Send test data button for each protocol.
- [x] WMI-1628 — Consistent reporting of rejected rows, with counters.
- [x] WMI-1629 — Security tests for each protocol: forged environment labels overwritten, bad tokens rejected and oversized bodies refused.
- [x] WMI-1630 — Loki push API (`/loki/api/v1/push`) with protobuf and snappy, JSON and gzip.
- [x] WMI-1631 — Stream labels and structured metadata kept, and level detection for lines without a level.
- [x] WMI-1632 — Bearer and basic auth with ingest tokens; `X-Scope-OrgID` ignored or mapped safely.
- [x] WMI-1633 — Compatibility with Promtail, Grafana Alloy, Fluent Bit, Vector and the Docker Loki logging driver.
- [x] WMI-1634 — InfluxDB line protocol on `/api/v2/write` and the v1 `/write` endpoint, with precision, gzip and database or bucket parameters.
- [x] WMI-1635 — Token and basic auth mapped to ingest tokens.
- [x] WMI-1636 — Visible, testable mapping of measurement and field to metric name, and of tags to labels.
- [x] WMI-1637 — Gauges by default with counter rules per source; string and boolean fields dropped with a counter.
- [x] WMI-1638 — Per-line errors on partial writes, tested with Telegraf.
- [x] WMI-1639 — StatsD, DogStatsD and Graphite plaintext listeners, each bound by token to one server or workspace and off by default, in Core or an add-on gateway.
- [x] WMI-1640 — StatsD counters, gauges, timers, histograms and sets, with a flush interval and timer percentiles.
- [x] WMI-1641 — DogStatsD tags as labels.
- [x] WMI-1652 — Datadog agent API compatibility.
- [x] WMI-1642 — Graphite dotted-name to label mapping templates, testable in the UI with a sample line.
- [x] WMI-1643 — User-defined HTTP ingest endpoints with their own URL and token and a field-mapping editor (timestamp, metric name, value and labels, or log body, level and labels, with JSONPath).
- [x] WMI-1644 — Preview of a pasted payload showing what would be stored and what would be rejected, and why.
- [x] WMI-1645 — NDJSON, CSV and form-encoded bodies, and one-off CSV upload from the UI.
- [x] WMI-1646 — Templates for common webhook shapes such as GitHub and GitLab.
- [x] WMI-1647 — A helper in Actions and a Flow node that write metrics and logs with the run's own token.
- [x] WMI-1648 — Rate and size limits per endpoint.
- [x] WMI-1649 — Elasticsearch `_bulk` compatibility for Beats, Logstash and Fluentd.
- [x] WMI-1650 — MQTT, Kafka and NATS subscriptions mapped to metrics or logs.
- [x] WMI-1651 — SNMP polling (versions 1, 2c and 3) of switches, routers, UPSs, printers and hosts by Core or an agent, and Windows Event Log collection by agents.
- [x] WMI-1653 — Microsoft SQL Server data source with read-only transactions, timeout and row limit.
- [x] WMI-1654 — Graphite data source (read).
- [x] WMI-1655 — ClickHouse data source.
- [x] WMI-1656 — Azure Monitor and Google Cloud Monitoring data sources.
- [x] WMI-1657 — Zipkin traces, and Zabbix logs or events.
- [x] WMI-1658 — SQLite and CSV files from a connected folder or URL, and Google Sheets.
- [x] WMI-1659 — A design note for third-party data sources through the Plugin API sandbox.
- [x] WMI-1660 — Every new source with guard and secret-leak tests, a health check, per-source permissions, variable queries and dashboard import mapping.
- [x] WMI-1661 — PromQL conformance report from the vendored `promqltest` cases, published in the docs.
- [x] WMI-1662 — PromQL gaps closed in order of use in the top-100 dashboard corpus, with a raised target.
- [x] WMI-1663 — LogQL metric-query and parser gaps filled, and TraceQL aggregates and structural operators.
- [x] WMI-1664 — Visual query builders for SQL sources, and improved LogQL and TraceQL builders.
- [x] WMI-1665 — Editor autocomplete from live metadata, inline docs, error positions and formatting.
- [x] WMI-1666 — Query library to save, name, tag and share queries.
- [x] WMI-1667 — Time shift and compare with the previous period, per panel and per query.
- [x] WMI-1668 — Per-panel query options: max data points, min interval, cache timeout and hide time info.
- [x] WMI-1669 — Log pattern detection in Explore.
- [x] WMI-1670 — Server-side expressions in panels.
- [x] WMI-1671 — An options report comparing the panel model with the Grafana panel schemas used by dashboard import, committed as the work list.
- [x] WMI-1672 — Missing options closed for time series, stat, table, bar chart and gauge panels first.
- [x] WMI-1673 — Canvas panel, keyboard usable and with text equivalents.
- [x] WMI-1674 — Candlestick, XY chart and Trend panels.
- [x] WMI-1675 — Sandboxed custom panels with a small data-in contract.
- [x] WMI-1676 — Panel buttons that run an existing Action, Procedure or Flow with permissions and Approvals (awaiting a decision).
- [x] WMI-1677 — User-defined units, suffixes, decimals and value formats.
- [x] WMI-1678 — Per-dashboard and per-panel colour overrides within the contrast rules, custom palettes, transparency and backgrounds.
- [x] WMI-1679 — Kiosk mode, playlists, controls hidden by URL parameter, custom quick ranges and a time zone per dashboard.
- [x] WMI-1680 — Annotation region and tag filtering.
- [x] WMI-1681 — Grafana comparison harness in CI: the same data and dashboards in both, numeric and screenshot comparison, and refresh behaviour at 5 seconds.
- [x] WMI-1682 — A comparison report page in the docs generated by the harness at every release.
- [x] WMI-1683 — UI for whole-instance Grafana migration and for fetching dashboards from grafana.com.
- [x] WMI-1684 — Recurring active and mute timings, and notification-policy routing trees.
- [x] WMI-1685 — Optional server-side PNG and PDF rendering container for scheduled reports, off by default.
- [x] WMI-1686 — Provisioning as code from files, Git and YAML checked complete, including read-only provisioned items.
- [x] WMI-1687 — In-place updates for the Alloy Gateway add-on.

#### Network quality

[Network Quality](NETWORK-QUALITY.md)

- [x] WMI-3660 — Agents measure latency, loss and jitter to each other with ICMP echo, TCP connect or a signed UDP echo, off until the agent's own option turns it on, with the interval, packets, size and timeout of each group.
- [x] WMI-3661 — Limits the agent keeps whatever Core asks: 100 packets a second, 500 links, 1,400 bytes, and no loopback, link-local, multicast or cloud metadata address; it stops when Core no longer confirms its plan.
- [x] WMI-3662 — Groups measured as a full mesh, hub and spoke or custom pairs, by Server or tag, with a preview of the links and traffic before saving.
- [x] WMI-3663 — Large meshes are sampled to a limit, always the same way and with every Server in the sample.
- [x] WMI-3664 — External targets by name or address, contacted only by agents.
- [x] WMI-3665 — An address for each Server behind NAT, and links that answer in one direction only shown as that.
- [x] WMI-3666 — Results from an agent are accepted only for its own links, limited in rate and size, and written to `wmi_netmesh_*` metrics and to a history by minute and hour with its own retention.
- [x] WMI-3667 — Matrix, map and link list, each window compared with the one before it.
- [x] WMI-3668 — Paths taken in both directions when a link degrades and recovers, compared hop by hop with a healthy path.
- [x] WMI-3669 — Alerts with default limits, held back until several rounds agree, one for a Server when most of its links are in trouble.
- [x] WMI-3670 — An SLO from a link in one step.
- [x] WMI-3671 — Network quality right, links shown only between Servers the caller may read, audited changes, and the API, CLI, client library and read-only MCP operations.

#### Errors

[Errors](ERROR-TRACKING.md)

- [x] WMI-3699 — Errors taken from standard open source error reporting client libraries by changing only the address they send to, as envelopes or single events, packed with gzip, deflate or zstd, for browsers, servers and apps.
- [x] WMI-3700 — A key per application that can only send, kept sealed, added and removed without a restart, and a list of the websites whose pages may send.
- [x] WMI-3701 — Events grouped into issues by error type and the calls in the application's own code, whatever the line, build or value, with rules and fingerprints for other groupings.
- [x] WMI-3702 — Issues merged by hand, with their later events, and split off again.
- [x] WMI-3703 — Stack traces with the code around each call, chained errors, folded library calls, what happened before, the request, tags and contexts, shown as text only.
- [x] WMI-3704 — Source maps uploaded for a release or by debug ID, so built scripts show the written code; the maps are never handed out.
- [x] WMI-3705 — Releases added by the first event, by hand or by a pipeline, with their commit, deployment, new issues and events.
- [x] WMI-3706 — Issues resolved, resolved in a release or the next one, ignored for a time or a number of events, assigned and reopened, and marked when a resolved one is back.
- [x] WMI-3707 — How often an issue happens and to how many people, over time and by environment, release and tag, without storing who they are.
- [x] WMI-3708 — Passwords, tokens, cookies, card numbers, email and IP addresses, request bodies and variables removed before anything is stored, with settings to keep some and to remove more.
- [x] WMI-3709 — Limits on size and rate, a share of events to keep, filters for local pages, crawlers, extensions, messages, releases and environments, and protection from sudden floods.
- [x] WMI-3710 — Alerts for new and returning issues, issues that happen often and floods, chosen by project.
- [x] WMI-3711 — An incident or a Work issue opened from an issue with its details, and a link to the trace of an event.
- [x] WMI-3712 — Retention chosen by project, 30 days by default, and at most 100 whole events of an issue a day while all are counted.
- [x] WMI-3713 — Open to tenants for their own applications, with a monthly event quota in plans.
- [x] WMI-3714 — Rights to read and to manage, audited changes, and the API, CLI, client library and read-only MCP operations.
- [x] WMI-3716 — Releases recorded by themselves when a Stack is deployed, and the configuration changes around an issue's start shown with it.
- [x] WMI-3715 — A dashboard widget of an application's latest issues.
- [x] WMI-3717 — Source maps uploaded for a whole folder in one command.
- [x] WMI-3718 — A Flow trigger for an application's new or returning errors.
- [x] WMI-3719 — Limits on what applications send at once and on the source maps each tenant keeps, changed by the platform's administrators and by a tenant's plan, with what is used shown.

#### Web analytics

[Web Analytics](WEB-ANALYTICS.md)

- [x] WMI-3683 — A small script for a website's pages that counts page views, also in pages that change without loading, outbound links, downloads and named events, and sets no cookie and stores nothing in the browser.
- [x] WMI-3684 — Visitors told apart for a day by a salted hash whose salt is deleted after the day; no address, full user agent or full referrer is stored, and Do Not Track and Global Privacy Control are respected.
- [x] WMI-3685 — Query parameters, email addresses, long numbers and tokens removed from page addresses before anything is stored, and crawlers left out.
- [x] WMI-3686 — Events sent by a site's own server with a sealed secret, shown once and rotated in one step.
- [x] WMI-3687 — Page views read from a Server's Traefik access log by the agent, for the site's domains only, chosen by administrators.
- [x] WMI-3688 — Visitors, visits, page views, bounce rate and visit duration against the period before, with a trend in the site's time zone.
- [x] WMI-3689 — Breakdowns by page, entry and exit page, source, referrer, campaign, country, device, browser, system, event, outbound link and download, each of which filters the report.
- [x] WMI-3690 — Goals by page or event, and saved views.
- [x] WMI-3691 — Live visitors, page views by minute and the pages open now.
- [x] WMI-3692 — Share links that show one site's report without signing in and expire, stored as a digest.
- [x] WMI-3693 — CSV and JSON export, and CSV import of earlier numbers without counting a day twice.
- [x] WMI-3694 — Weekly and monthly reports to Alerters, and a dashboard widget.
- [x] WMI-3695 — Open to tenants for their own sites, with a monthly event quota in plans.
- [x] WMI-3696 — Rights to read and to manage, limits on the size and rate of events, audited changes, and the API, CLI, client library and read-only MCP operations.
- [x] WMI-3697 — Funnels: the share of visits that go through several steps in order.
- [x] WMI-3698 — A site's visits shown with the matching website in Websites.
- [x] WMI-3720 — Query parameters that may sign someone in, by a list administrators change, and the fragment of an address never leave the visitor's browser.
- [x] WMI-3721 — Limits on events counted at once and on the imported rows each tenant keeps, changed by the platform's administrators and by a tenant's plan, with what is used shown.

#### Service level objectives

[Observability](OBSERVABILITY.md)

- [x] WMI-3247 — Service levels as good events out of valid events, from uptime monitors, two metric series or a query, Flow and Action results, backups and plugin metrics.
- [x] WMI-3248 — Objectives with a target, a rolling or calendar month window in a chosen time zone, a linked service, owner, tier, description and runbook.
- [x] WMI-3249 — Exclusions for planned maintenance and flagged incidents, each explained in the results.
- [x] WMI-3250 — Error budget view: what is left, burn rate, projected exhaustion, history, breaches, and an overview by service.
- [x] WMI-3251 — Burn-rate alerts over several windows with defaults that can be edited, through existing alerts, and linked to the service's on-call.
- [x] WMI-3252 — Service level badge on public status pages, chosen per page, and service level reports for a period as PDF, CSV and JSON.
- [x] WMI-3253 — Service levels in the API, CLI and MCP, with read and manage rights, audit, a Flow node and a dashboard widget, closed inside tenants because they measure the platform; nobody builds one on a series they cannot read.

#### What changed

[Change timeline](CHANGE-TIMELINE.md)

- [x] WMI-3254 — One view of changes from audit entries, deployments, container restarts, Flow and Action runs, firewall and secret changes, upgrades, backups, cloud servers, users and the Change Calendar, by reference and without copying values.
- [x] WMI-3255 — **Recent Changes** page with filters, showing only what the viewer may read and never a secret's value.
- [x] WMI-3256 — **What Changed** panel on alerts, incidents, monitors and services, ranked by time and by distance on the service map, marked as likely related and never as the cause.
- [x] WMI-3257 — Change markers on Observe charts, and the top changes in notifications by choice.
- [x] WMI-3258 — Change event types from plugins, with a documented contract.
- [x] WMI-3259 — Changes in the API, CLI and MCP, with tenant isolation and a query budget on large audit trails.

### Platform

#### Search

[Search](SEARCH.md) · [design](design/search.md)

- [x] WMI-1271 — Search everything: the Ctrl+K palette and the **Search** page find every resource kind, pages, commands, settings and docs, with the caller's scope applied before ranking, counts and facets.
- [x] WMI-1272 — A query language, saved searches, and search over service and container logs, execution output, the audit log and alert and incident history, with a live tail; sealed text is matched through a keyed blind index and never stored in plaintext.
- [x] WMI-1273 — Search administration (rebuilding the derived index) and searchable types from plugins.

#### Add-ons

[Add-ons](ADDONS.md)

- [x] WMI-1284 — Core add-ons that Core installs and manages: VictoriaMetrics, VictoriaLogs, VictoriaTraces, Jaeger, ntfy, Garage, PgBouncer, guacd, Ollama, the CrowdSec Traefik bouncer and Meilisearch, each with its integration state.

#### Documentation

[Introduction](../README.md)

- [x] WMI-1216 — A built-in Wiki, opened from the header beside the notifications bell: the operator documentation in `docs/` and the README, built into each release, with an index by workspace area, full-text search, page outlines, working links between pages, and the documentation of the current page offered first.

#### The Wiki

[The Wiki](ACCESSIBILITY.md#the-wiki)

- [x] WMI-4140 — Wiki home with one large search, a card for each section with its page count and a line about what it covers, and shortcuts to the guide of the page you came from and the last page you read.
- [x] WMI-4141 — Wiki sections and pages open in a reader: the section list on the left with one section open at a time, the page at a comfortable line width, and On This Page beside it.
- [x] WMI-4142 — Every Wiki section has its own page and link, listing its pages with their first sentence.
- [x] WMI-4143 — A Wiki breadcrumb of links (Wiki, section, page) in place of the text above the page that led nowhere.
- [x] WMI-4144 — The Wiki on a phone: the section list opens in a drawer that keeps and returns focus, and every page fits a 320 pixel screen without scrolling sideways.
- [x] WMI-4145 — Wiki links are underlined inside articles and on hover, not across cards, lists and outlines.
- [x] WMI-4146 — Wiki pages show no HTML tags as text: banners and comments are left out, folded sections read as headings, diagrams are drawn, and tables without headings have no empty bar.
- [x] WMI-4147 — A browser test of the Wiki that opens every section and page at 320 pixels and checks search, the keyboard, the drawer, links, copying code and closing.
- [x] WMI-4322 — A diagram viewer: a diagram opens larger with zoom, moving by mouse, touch and keys, and full screen
- [x] WMI-4323 — A question mark beside every page title that leads to the page's guide, larger than other help
- [x] WMI-4324 — Show Data under a chart as a table to search, sort and narrow to a date and time range, in a box with a height people set, with CSV export (#47). Tests: `web/src/lib/datatable.test.ts`, `web/tests/chart-data.mjs`.
- [x] WMI-4325 — A home page people arrange themselves, opened after sign-in, reset to a default administrators choose for everyone or a group, with widgets for AI use, costs, incidents, assigned work, Flow runs, schedules, backups and estate health (#54). Tests: `internal/modules/dashboards/homes_test.go`, `web/src/modules/dashboard/homefigures.test.ts`, `web/tests/home-page.mjs`
- [x] WMI-4326 — A click on a picture anywhere (attached images, screenshots, images in texts, dashboards and Flow results) enlarges it in a popup in the center of the screen, with zoom, moving and full screen. Tests: `web/tests/picture-viewer.mjs`, `web/tests/diagram-viewer.mjs`.

#### Deployment

[Backup administration](BACKUP-ADMINISTRATION.md)

- [x] WMI-0670 — Deploy Core and agents with a Helm chart (`deploy/helm/wemanageit`).

#### TLS

[TLS and environment security](TLS.md)

- [x] WMI-0660 — Native Core HTTPS (`TLS=on` or certificate files): TLS 1.2+ with HTTP/2, secure cookies by default, a loopback-only HTTP listener for health checks and Actions, an optional HTTP-to-HTTPS redirect and optional HSTS. Certificate changes apply without a restart.
- [x] WMI-0661 — Custom certificates: upload a PEM chain and key in Settings (chain order, key match, key strength and validity checked; key stored encrypted), or read certificate files that are reloaded when they change. Settings shows the source, names, issuer, expiry and fingerprint with warnings; expiry within 14 days reaches the attention queue.
- [x] WMI-0662 — Self-signed certificates from a persistent local certificate authority, generated on first start for configured hostnames, regenerated on demand (DNS names, wildcards, IP addresses; 1–825 days) and renewed 30 days before expiry; the authority downloads for trusting on devices.
- [x] WMI-0665 — Per-environment security restrictions on Docker environments, refusing bind mounts, privileged containers, host namespaces, host devices, added capabilities/security options/sysctls, and terminals for everyone. Enforced on container create and replace, in Core's Docker client for every created container, on Compose deployments (all files, with variables) and on terminals; audited.

#### Observability

[Tracing and OpenTelemetry](TRACING.md)

- [x] WMI-1014 — Trace outbound HTTP requests: client spans for requests through Go's default transport and the registry, Git provider and promotion clients, with redacted URLs and a W3C traceparent sent onward, nested under the request or execution that made them.
- [x] WMI-1015 — Export traces and logs through OpenTelemetry: OTLP/HTTP JSON export of request, execution and outbound spans and of service logs, with sealed collector headers, parent-based sampling, bounded buffers and a test button.
[Prometheus metrics](METRICS.md)

- [x] WMI-1013 — Export Prometheus counters/histograms for HTTP requests, job counts/duration, agent connectivity, runtime/process health and backup outcomes; document scrape access controls. Off by default; scrapes need a token shown once (stored as a digest), or come from this machine without forwarding headers when allowed, and only from listed networks when set.
[Automation workspaces: error handler](WORKSPACES.md#error-handler)

- [x] WMI-1017 — Configure workspace-wide error handlers: an Action of the workspace that runs once for each failed Action or Flow run (not Flow steps, its own failures, items left out or test runs unless included), as the administrator who set it, with the failure's details; recently handled failures listed with their handler runs.
[Alerting: instance health](ALERTS.md#instance-health)

- [x] WMI-1019 — Report critical instance and worker failures: a starved database pool, a stopped or blocked dispatcher, a nearly full data volume, worker groups with work waiting and no live workers or lost workers, unserved tags and interrupted executions raise Core or worker failure alerts to Alerters and inboxes, with a banner for administrators until each acknowledges it; they resolve when the check passes.
[Workers: archive to S3](WORKERS.md#archive-to-s3)

- [x] WMI-1016 — Archive service logs in S3: each complete hour as gzip-compressed JSON lines in S3-compatible storage, checked with a probe before it is turned on, with the secret key sealed; retention keeps lines not archived yet, failures are shown and caught up.
[Workers: queue and concurrency](WORKERS.md#queue-and-concurrency)

- [x] WMI-1012 — Monitor queue delay and worker concurrency: per pool (Core and each worker group) what waits, the oldest wait, slots in use and live workers; unserved tags; start delay percentiles on Core and workers; and a per-minute history kept 30 days.
#### Instance administration

[Automation workspaces: across the instance](WORKSPACES.md#across-the-instance)

- [x] WMI-1036 — Add instance-superadmin configuration across workspaces: every workspace's settings in one table, changes to many workspaces at once (trash retention, colour, members added, re-roled or removed) by super administrators, and defaults new workspaces start with (colour, retention, members).
#### Configuration as code

[Configuration as code](CONFIGURATION.md) · [Kubernetes operator](OPERATOR.md)

- [x] WMI-1037 — Declare instance and worker configuration as YAML: general settings, executions, service logs, monitoring and worker groups in one document (sections left out unmanaged, no secrets), exported and planned field by field; and a worker's own settings as a YAML file (`wmi-worker --config`).
- [x] WMI-1038 — Apply infrastructure configuration through the CLI: `wmi instance export|plan|apply` (with `--prune` and `--yes`), applied through the same validated and audited API operations as the UI.
- [x] WMI-1039 — Manage declarative configuration with a Kubernetes operator: `WeManageIt` custom resources (Core, API key Secret, configuration) applied by `wmi operator` on change and every resync, with the outcome in their status (CRD, RBAC and Deployment in `deploy/operator`).
#### Container platforms

[Deploying Core](DEPLOYMENT.md)

- [x] WMI-0668 — Deploy Core on Docker Swarm: a stack with PostgreSQL on an encrypted overlay network, one stop-first Core on labelled managers, the database password as an external secret (`deploy/swarm/stack.yaml`).
- [x] WMI-0671 — Deploy Core with plain Kubernetes YAML manifests: a recreated single replica as the unprivileged user with a read-only root and HTTPS probes, Service, Ingress and an optional PostgreSQL StatefulSet with a network policy, applied with kustomize (`deploy/kubernetes`).
- [x] WMI-1031 — Deploy on AWS container infrastructure such as Fargate: a CloudFormation template for an ECS Fargate service with encrypted EFS for `/data`, an HTTPS Application Load Balancer reaching Core over HTTPS, and `DATABASE_URL` from Secrets Manager (`deploy/aws/fargate.yaml`).
#### Native packages

[Native installation](NATIVE.md)

- [x] WMI-0672 — Package supported native server deployment for Linux, Windows and macOS: per-platform archives (amd64 and arm64) with the server, wmi and the web app; settings from `--env-file`; a hardened systemd unit, a Windows service (its own virtual account, restart on failure) and a launchd job. Backup-agent OS/architecture support is tracked separately at WMI-1104.
#### High availability

[High availability](HIGH-AVAILABILITY.md)

- [x] WMI-1034 — Scale server replicas independently of workers: Core runs as several replicas on one database (`WMI_HA=on`), one active and the others hot standbys that forward requests to it, while worker groups scale executions on their own; Settings lists the replicas with their role, version and heartbeat.
- [x] WMI-2970 — A Core that starts while another one serves retries its modules' table setup when it deadlocks with that Core's work, instead of failing to start.
- [x] WMI-1035 — Configure high availability with PostgreSQL replication and failover: a standby takes over within seconds through a PostgreSQL advisory lock when the active Core stops, and an active Core that loses its lock connection on a database failover steps down; multi-host `DATABASE_URL` with `target_session_attrs=read-write`, managed and operator-run PostgreSQL clusters documented; mismatched master keys refused.

#### Docs and registry checks

[Docs health](RELEASES.md#docs-health)

- [x] WMI-3444 — A pipeline check of the documentation: links, headings and pictures that exist, a title and a place in the Wiki for every document, and API routes, pages and Settings named in the text that exist in the app.
- [x] WMI-3445 — A pipeline check of the feature checklist: wrong, repeated or reused retired ids, built groups without a document, and counts written by hand. It prints the items implemented and remaining in each area.
- [x] WMI-3446 — A pipeline check that every page opens something and has a section of its own, and every section Core names is a page or a workspace.
- [x] WMI-3447 — A pipeline check that every right is described, documented and names routes in the API contract, and that every add-on in the catalog is documented.
- [x] WMI-3448 — The findings of the documentation checks shown on the merge request, each at its file and line.

#### Quick Access

[Quick Access](QUICK-ACCESS.md)

- [x] WMI-1688 — Favourites per account stored on the server: pages by stable page key and views by a validated in-app link, unique per user, with a configurable cap.
- [x] WMI-1689 — `/api/me/quick-access` endpoints to list, add, remove, rename and reorder your own entries, with OpenAPI, generated clients and `wmi quick-access` CLI.
- [x] WMI-1690 — Star toggle in every workspace page header, with an action name, `aria-pressed`, a filled or outline icon and an announcement on change.
- [x] WMI-1691 — Quick Access button in the global header opening a popover grouped by workspace, with search.
- [x] WMI-1692 — A Recent list of the last visited pages under the favourites (default 5).
- [x] WMI-1693 — Open, rename, remove and reorder entries by drag or keyboard, with an empty state that explains how to star a page.
- [x] WMI-1694 — Same-origin relative links only (absolute, `javascript:` and protocol-relative links rejected), and no secrets in labels or links.
- [x] WMI-1695 — Favourites block at the top of each workspace sidebar with that workspace's favourites, which also stay in their normal place.
- [x] WMI-1697 — One shared rule: a star beats a personal Sections hide, and an admin Always Hidden section removes it.
- [x] WMI-1698 — Unavailable entries dimmed with the text "Unavailable" and a remove action; a star never grants access.
- [x] WMI-1699 — Favourites listed first in the Ctrl+K palette.
- [x] WMI-1702 — Pinned views in the popover and sidebar block with a pin icon and a text label.
- [x] WMI-1703 — Default favourites seeded by admins with Applies To; entries a user removes stay removed, and admin changes are audited.
- [x] WMI-4203 — A star on each Compose Stack, container, Server, SSH server and website in its list, and on the pages of those that have one, keeps it in Quick Access as a favourite of its own.
- [x] WMI-1696 — Icons with tooltips in the collapsed rail, and the block at the top of the phone drawer.
- [x] WMI-1701 — Pin this view: save a deep link (Explore query, dashboard, server, container, database instance, filtered list) with an editable label.
- [x] WMI-1705 — Quick Access guide, with updates to the workspace and Sections docs.

#### Header and workspace switcher

[Header and workspace switcher](WORKSPACE-SWITCHER.md)

- [x] WMI-4100 — A switcher that fills most of the screen over the blurred page, with the workspaces a person can open in seven groups, each with a line about it.
- [x] WMI-4101 — Live lines under workspaces (servers offline, approvals waiting, backups failed, monitors down and more), as shape and text, read as the person and left out when there is no answer.
- [x] WMI-4102 — One search in the switcher for workspaces, pages, servers and other resources, commands and documentation, opened by Ctrl+K, / or the header.
- [x] WMI-4103 — Pinned workspaces, listed first and in their own group, saved to the account.
- [x] WMI-4104 — Jump Back In: the last pages opened in this browser.
- [x] WMI-4105 — Needs You, Running Now and Learn beside the workspaces.
- [x] WMI-4106 — The switcher's footer: account, Accessibility, theme, Settings, Sign Out and key hints.
- [x] WMI-4107 — Keyboard use of the switcher: arrow keys by row and column, Home, End, Enter, Esc in two steps, Tab kept inside and focus returned.
- [x] WMI-4108 — A new header with the wordmark, a workspace button, where the person is, one Search or Jump To box and the page's Add button.
- [x] WMI-4109 — Running executions in the header with Running Now and Just Finished.
- [x] WMI-4110 — A Needs You bell that counts approvals the person can answer and open incidents they may see, with the inbox below.
- [x] WMI-4111 — A Help menu with the documentation, help for the page, explanations, a tour, keyboard shortcuts, getting started (What's New, the welcome page, the setup checklist, page tours) and, for administrators, Version and Updates with the update notice.
- [x] WMI-4112 — An account menu with Account Settings, Sign-In and Security, Accessibility, theme, Use Classic Header and Sign Out.
- [x] WMI-4113 — Take the Tour in Help plays the app's main tour, with the header's parts that are on screen, and can be left at any time.
- [x] WMI-4114 — The header and the switcher at 320px and 200% text without sideways scrolling, with nothing lost to narrow windows.
- [x] WMI-4115 — One setting per person, saved to the account, that switches header and switcher between new and classic.
- [x] WMI-4116 — An instance default for header and switcher, set by administrators, for people who did not choose.
- [x] WMI-4490 — A link, search result or notification opens an item of another workspace in the current one, with a way back and an Open in button that moves there.
- [x] WMI-4491 — Reload, Back and Forward keep the workspace a page was open in, and a shared link opens in the item's own workspace.
- [x] WMI-4492 — A Related Activity group in the sidebar with Alerts and Recent Changes in the workspaces that need them, limited to that workspace, with All Workspaces one choice away.
- [x] WMI-4493 — Tabs in several workspaces hide one by one in Sections, and a page an administrator hid is hidden in all of them.
- [x] WMI-4530 — Executions of one workspace in its own Related Activity tab, for administrators, with every workspace one choice away.
- [x] WMI-4531 — Incidents in the workspaces they belong to: where they were declared, what they name, their alerts and their source.
- [x] WMI-4532 — Issues in the workspaces their project names, where they were created, or whose assets and alerts they link to.
- [x] WMI-4533 — Docs spaces in the workspaces their settings name.
- [x] WMI-4534 — Runbooks and their runs in the workspaces they are linked to, a workspace itself included.
- [x] WMI-4535 — Tabs of Executions, Incidents, Issues, Docs and Runbooks that are off until a person or an administrator turns them on, with Choose Tabs in the sidebar.
- [x] WMI-4318 — The new header can keep the classic workspace menu, All Workspaces folds away, and only what a person may open is offered
- [x] WMI-4319 — Favourites renamed in the sidebar

#### Welcome page and tours

[Welcome page and tours](ONBOARDING.md)

- [x] WMI-4020 — A welcome page that opens by itself once, at the first sign-in of an account made after it arrived, and stays at `/welcome` and under Help; a link to another page goes there instead.
- [x] WMI-4021 — An administrator's welcome page: what is healthy about this install (database, cache, web address, time zone, email and Core's own backup) read from its own state, goals that order the page, quick start cards that open the real forms, and theme, spacing and time zone.
- [x] WMI-4022 — An invited person's welcome page: what their role can do and where to start, naming only pages they are offered.
- [x] WMI-4023 — A setup checklist per role that ticks itself from what the server has, without items of modules or pages a person does not have; each person may mark, skip, dismiss and bring back.
- [x] WMI-4024 — The checklist on the Dashboard and as a progress ring in the sidebar until finished or dismissed, and one checklist component shared with a tenant's getting started list.
- [x] WMI-4025 — Onboarding state per account and tenant, deleted with the account, never sent anywhere.
- [x] WMI-4026 — A tour engine: tours as versioned data pointing at `data-tour` attributes, with steps left out by page, role, module or a target not on the screen, and a test that every target exists in the source.
- [x] WMI-4027 — The main tour, whose example page follows the person's goals.
- [x] WMI-4028 — Tours by keyboard and screen reader: focus kept in the step's card and returned at the end, arrow keys and Esc, each step announced, no motion when reduced, and a card that fits a 320 px window.
- [x] WMI-4029 — Tours of Flows, Firewall, Explore, Backups and Vulnerabilities, offered by a banner on the page until taken or dismissed in that version.
- [x] WMI-4030 — A Help menu in the top bar: welcome page, tours, checklist, What's New, documentation, keyboard shortcuts and help hints.
- [x] WMI-4031 — Tours, the welcome page, the checklist and What's New from Ctrl+K, and tours by link (`/tour/<id>`).
- [x] WMI-4032 — What's New: a side panel shown once after an upgrade with the changes to pages the person can use, from entries shipped with the release.
- [x] WMI-4033 — Administrator settings: what opens by itself, a plain-text welcome message, http or https links, hidden parts and checklist items, and the main tour at each sign-in until finished.
- [x] WMI-4034 — Start onboarding again for yourself, for one person or for everyone, the last two by administrators and audited, in Settings and with `wmi onboarding`.
- [x] WMI-4035 — In a tenant: a Welcome tab with the tenant's own message, links, tour and settings, apart from the platform's.
- [x] WMI-4036 — A plugin may ship a tour of its own page (plugin API 21): words only, pointing at the page's title or tabs.
- [x] WMI-4037 — Tours may carry translations by language and step, falling back to English.
- [x] WMI-4040 — The sample data switch on the welcome page working against the sample data sandbox; it stays hidden on servers without the sandbox.
- [x] WMI-4042 — Tour words in languages other than English: German, Spanish, French and Portuguese, by the browser's language.

#### Docs workspace

[Docs workspace](DOCS-WORKSPACE.md)

- [x] WMI-1749 — Spaces with owners, an icon and visibility (internal, group-restricted, public), and a page tree with drag reorder, slugs and redirects.
- [x] WMI-1750 — Markdown editor with live preview, a WYSIWYG toggle, tables, highlighted code, Mermaid diagrams, callouts, task lists, image paste and autosaved drafts.
- [x] WMI-1751 — Versions with diff and restore, page history, soft delete and trash.
- [x] WMI-1752 — Optimistic locking with a conflict view for concurrent edits.
- [x] WMI-1753 — Rights per space and page tree with Applies To, inheritance and explicit deny.
- [x] WMI-1754 — Rendered content sanitised under a strict CSP, with no scripts in pages.
- [x] WMI-1756 — Full-text search with PostgreSQL FTS weighted by title, tags and text in a chosen language, tag and space filters, highlighted matches and private recent searches, on a Docs Search page.
- [x] WMI-1757 — Attachments with a size and type policy (file types checked against their bytes, always downloaded), a ClamAV malware-scan hook through the outbound guard, per-tenant deduplication and image optimisation that keeps the original.
- [x] WMI-1758 — Diagrams as plain SVG pictures, cleaned of scripts, event handlers, foreign content and outside links, served sandboxed.
- [x] WMI-1759 — Backlinks (Linked From), a Check Links report, page aliases, an On This Page list from a set number of headings, and page properties (owner, review-by date, tags), none of which show pages the reader may not open.
- [x] WMI-1755 — The built-in wiki from repo `docs/` kept as a read-only Product space.
- [x] WMI-1960 — Optional semantic search over Docs pages with pgvector through the AI Knowledge store, with the same per-page rights as full-text search.
- [x] WMI-1760 — Live cards for Inventory assets, Observe charts and check status, runbooks, Action and Flow buttons and recovery plans, rendered with the viewer's rights and a safe fallback.
- [x] WMI-1761 — Create a runbook from a page, and link a page to a service so it shows on the service detail.
- [x] WMI-1762 — Templates: runbook, incident postmortem, server onboarding, change record and customer FAQ.
- [x] WMI-1965 — Live blocks show the same "not available" for items that are hidden, missing or failed to read, keep only a few fields of each item and never a secret, at most 20 a page, kept 30 seconds per reader and never stored with the page, its versions, search or exports.
- [x] WMI-1966 — Run a Runbook, Action or Flow from a page after confirming the version shown, as the reader through its own run path (rights, Approvals, change windows), refused when the item changed and never with inputs from the page.
- [x] WMI-1967 — Live blocks of every kind are left out of public sites.
- [x] WMI-1968 — Live blocks for Observe SLOs (target, achieved, error budget left) and uptime checks with a response-time chart described in words.
- [x] WMI-1763 — Wiki.js importer from Git storage, a Markdown export or the GraphQL API, keeping paths, titles, tags, authors, links and assets, with a dry run, an import report and a redirect map.
- [x] WMI-1764 — Two-way Git sync per space through the GitLab integration, as Markdown with front matter and conflict handling.
- [x] WMI-1765 — Exports as a Markdown zip, PDF per page or space, and static HTML.
- [x] WMI-1766 — "Migrating from Wiki.js" guide.
- [x] WMI-2070 — An import preview shows what will be created, updated or kept and what cannot be carried over, with every issue named per page; nothing is written before it starts.
- [x] WMI-2071 — Imported pages are never readable more widely than in the source: unknown rights and pages with possible secrets import as private, and secrets are reported by kind and line, never by value.
- [x] WMI-2072 — Imports can be repeated without duplicates, keep pages changed here since the last one, keep old addresses as aliases, and can be undone (created pages to the trash, updated pages back to their earlier text).
- [x] WMI-2073 — Large imports run as resumable background steps, at most three at once per tenant.
- [x] WMI-2074 — Uploaded archives are read as hostile: unsafe names, links, special files, nested archives and unpacking bombs are skipped and named, with caps on files, sizes and the total.
- [x] WMI-2075 — Git sync never runs hooks or follows links, never removes a page for a removed file, says which side won a conflict, and leaves restricted pages out unless an instance administrator types the space's key to include them.
- [x] WMI-2076 — Space and page exports hold only pages and files the person may read, leave scripts out of HTML, and import reports and redirect maps escape spreadsheet formulas.
- [x] WMI-1767 — Publish a space as a public docs site with a custom domain through a Pangolin route, theme, navigation, sitemap, robots, SEO metadata and search.
- [x] WMI-1768 — Stable and draft states, and an optional password or SSO gate.
- [x] WMI-1769 — Public Docs sites cached at Cloudflare and cleared when what readers see changes, with a bot check and rate limits in front.
- [x] WMI-1770 — Publish-time link audit so internal links never leak.
- [x] WMI-2300 — A public space's site at /pub/docs/<address>/, served by its own handler with no session and no API, a strict content policy and no scripts or HTML from pages.
- [x] WMI-2301 — A site's own host name, used only after its DNS TXT record proves it; on that name only the site answers.
- [x] WMI-2302 — Site title, accent colour from an accessible palette, footer, page navigation, search over published pages only, page descriptions, canonical addresses, and robots and sitemap listing only published pages.
- [x] WMI-2303 — Pages are published one by one as the revision reviewed; later edits stay drafts until published again, and unpublishing takes effect at once.
- [x] WMI-2304 — Optional password for a site, with a signed reader cookie, limited attempts, and every reader signed out by a new password.
- [x] WMI-2305 — Requests limited per client, conditional requests, and rendered pages cached by revision and rendered again after any publish, unpublish or rights change.
- [x] WMI-2306 — Files only from published pages and only when the malware scanner found them clean; pages in the trash, pages with a deny and spaces no longer public are never served.
- [x] WMI-2309 — A site's host name is served only once verified, for an online site of a Public space; a claim blocks no other site until verified and expires after a week; tenant domains, status pages, File Sharing and website previews keep their names and never take a verified one; verified names are checked again daily.
- [x] WMI-2310 — Site search reads only the text readers see; addresses and navigation use only published pages' address parts as published; only files the published revision shows are served; search results are never indexed.
- [x] WMI-1771 — Page owners and review-by dates, with reports of stale, orphaned and ownerless pages, pages that mention decommissioned hosts, and dead runbook links.
- [x] WMI-1772 — Weekly digest to page owners.
- [x] WMI-1773 — AI hooks within the AI permission engine: summarise a page, suggest a page from an incident, answer questions over docs and draft docs from a Flow or runbook, keeping restricted spaces from cloud models.
- [x] WMI-1774 — Comments, mentions and page watching through notifications.
- [x] WMI-2460 — Comments on pages with one level of answers, edited by their author and deleted by their author or the page's administrators, keeping the row.
- [x] WMI-2461 — @mentions and page watchers notified in the inbox only while they may read the page, with edits at most every 15 minutes.
- [x] WMI-2462 — Page Health per space for the pages the caller may read, checking hosts and runbooks through the API as the caller.
- [x] WMI-2463 — Wiki.js archive imports read from a stored file entry by entry instead of unpacking the whole archive in memory.
- [x] WMI-3000 — Wiki.js page history brought through the API as each new page's earlier versions, with authors and dates, links pointed at the imported pages and versions holding what looks like a secret left out.
- [x] WMI-2464 — Docs notifications sent by background work after commit, each recipient decided as the request gate would (tenant role, membership, groups), watchers paged through whole and comments to a watcher batched.
- [x] WMI-2465 — Comment edits keep their earlier text for page administrators, deletions show who deleted, and comment, mention and Page Health limits are kept in the database across Core nodes.

#### Tenancy

[Tenancy](TENANCY.md) · [Tenants](TENANTS.md)

- [x] WMI-1706 — Tenancy docs: how access works today, an inventory of platform-global, tenant-owned and shared-readable tables, and a threat model.
- [x] WMI-1707 — `tenants` and `tenant_members` tables and a `platform` tenant that holds all existing data, with no change for single-tenant installs.
- [x] WMI-1708 — `tenant_id` on tenant-owned tables through additive, batched migrations with indexes.
- [x] WMI-1709 — Request tenant context middleware setting `app.tenant_id` per transaction through one database helper.
- [x] WMI-1710 — Background jobs, schedulers, the event bus and Flow runs carry the tenant explicitly.
- [x] WMI-1711 — Row-Level Security in audit mode first, then enforced table by table, with a separate migration role and an app role without `BYPASSRLS`.
- [x] WMI-1712 — Isolation test suite in CI, generated from the OpenAPI spec so new routes are covered.
- [x] WMI-1713 — Tenancy capability switch, off by default.
- [x] WMI-1714 — Tenants platform page: list, create, suspend, archive, and delete with export and retention, plus quotas, usage, activity and support access.
- [x] WMI-1715 — Tenant signup by the operator, an invitation link or the API.
- [x] WMI-1716 — Per-tenant SSO (OIDC or SAML) beside or instead of the platform's shared sign-in, domain-to-tenant login routing and email domain verification. Tests: internal/server TestTenantSignIn, TestTenantSignInSAML; web/tests/tenant-sign-in.mjs.
- [x] WMI-1719 — Built-in tenant roles (Owner, Admin, Operator, Billing, Viewer) and custom roles from tenant-safe rights.
- [x] WMI-1722 — Authorisation checks take tenant, user, right and resource; groups and Applies To belong to a tenant.
- [x] WMI-1725 — API and MCP keys bound to a tenant, separate from clearly marked platform admin keys.
- [x] WMI-1727 — Quota profiles (plans and own limits): servers, containers, Stacks, Flow runs, storage, retention and ingest rate, API rates, members, AI usage and sessions, with soft and hard limits. Backup storage warns only, so a limit never costs a backup; plugin instances are counted with WMI-1735. Tests: internal/server TestTenancyQuotas, TestTenantTelemetry; internal/tenancy TestQuotaKinds.
- [x] WMI-1729 — Rate limiting and noisy-neighbour protection per tenant, with fair queueing for Flow runs.
- [x] WMI-1733 — Observe logs and metrics labelled by tenant, queries forced to the tenant, and per-tenant retention, export, deletion and cardinality controls.
- [x] WMI-1734 — Tenant-owned secrets with per-tenant data keys wrapped by the platform key, egress allow-lists and the SSRF guard.
- [x] WMI-3225 — On-call schedules, escalation policies and incidents inside a tenant, with the tenant's own contact methods and paging providers.
- [x] WMI-1724 — Search, Ctrl+K, Quick Access, notifications and activity feeds scoped to the tenant, with no cross-tenant autocomplete. Tests: TestTenantSearch, TestTenancyOpenModules.
- [x] WMI-1738 — Caches, search indexes, live streams, file paths and object storage keys namespaced by tenant.
- [x] WMI-1737 — Tenant-owned docs, runbooks, status pages and AI Knowledge.
- [x] WMI-1742 — Tenant documentation space and branded status page.
- [x] WMI-1743 — Notification emails and webhooks with the tenant's identity and sender options.
- [x] WMI-1739 — Per-tenant branding: name, logo, colours with enforced contrast, sign-in text, email look and wording, and the browser icon. No white-label option, by the owner's decision: WeManageIt's own name stays. Tests: internal/server TestTenantMail; internal/modules/alerts TestSenderMail; web/tests/tenant-email.mjs.
- [x] WMI-1736 — Flows run inside a tenant with the tenant's identity and limits: made by its Operators from an allow-list of nodes, acting as the member who last saved them, with their own Schedules and signed Webhooks, public addresses only and the tenant's Secrets. Container Actions and every other platform-only capability stay closed there; Code runs JavaScript in Core's sandbox. Tests: TestTenantFlows, TestTenantFlowWorkloads, TestTenantNodes, TestTenantSecretHeaders and web/tests/tenant-flows.mjs.
- [x] WMI-1735 — Plugin tenancy modes (platform only, tenant-instanced, shared with scoping) and tenant context in every plugin API call: the manifest names the mode and each handler's least tenant role, an administrator turns a plugin on per tenant and gives scopes, and a run has the tenant's own connection, storage, secrets, schedules and token. Tests: internal/server TestTenantPlugins, TestTenancyOpenModules; internal/pluginkit TestTenancyManifest, TestTenancyRoles; web/tests/tenant-plugins.mjs.
- [x] WMI-1744 — Reseller tenants with child tenants inside their own quota and allow-list, isolated from siblings and the parent: a Reseller tab for the platform, a Customers page for the reseller, shared limits, and support access. Tests: `TestTenantResellers`, `web/tests/tenant-resellers.mjs`.
- [x] WMI-1747 — Tenant health score out of 100 with what takes points off, signed exports of a tenant's Activity and of all its data, and erasure of an archived tenant with a signed report that nothing is left. Tests: `TestTenantData`, `TestHealthScore`, `web/tests/tenant-data.mjs`.
- [x] WMI-1748 — Tenant export and import for moving to a separate install: configuration as YAML, records and uploaded files in a signed zip, checked before anything is created. Data in volumes is not in it; it stays on the tenant's servers and in their backups. Tests: `TestTenantData`, `TestComposeWithoutSecrets`, `web/tests/tenant-data.mjs`.
- [x] WMI-1745 — Tenant to billing customer link, signed overdue, paid and cancelled signals, automatic suspension (read only, no data loss, with grace and reminder timers; deletion stays a decision of the platform), reinstatement on payment and a usage export per invoice period, with a Paymenter extension that sends the signals. Tests: `TestBillingSignals`, `TestBillingSuspension`, `TestUsageExport`, `TestTenancyBilling`; plugins repository `paymenter/tests/WeManageItEventsTest.php`.
- [x] WMI-1731 — Agent enrolment tokens and mTLS identities bound to a tenant.
- [x] WMI-1741 — First-login onboarding wizard: connect a first host or pick a starter template, invite users and set the MFA policy.
- [x] WMI-1900 — Image pulls in a tenant limited to the registries on the tenant's allow-list.
- [x] WMI-3522 — Newer versions shown to tenants for their own Stacks, once tenants may pull images.
- [x] WMI-1717 — Per-tenant security policy: MFA, session lifetime, IP allow-list, password rules and API key lifetime. Tests: `internal/server` TestTenantPolicyRules, TestTenancyIdentity; `web/tests/tenant-view.mjs`.
- [x] WMI-1718 — Invitations, role assignment, offboarding, and a tenant switcher for people in several tenants.
- [x] WMI-1721 — Every right flagged platform-only or tenant-safe and documented, with CI failing on a right without a flag.
- [x] WMI-1726 — Another tenant's IDs return 404, and errors never name other tenants.
- [x] WMI-1728 — Daily metering per tenant and a usage API for billing.
- [x] WMI-1730 — Tenant usage page and a platform view of the top consumers.
- [x] WMI-2950 — Servers offered to tenants are dedicated to one tenant by default; sharing a server between tenants needs an explicit Share Between Tenants choice.
- [x] WMI-2951 — Network fence for tenant work: the agent drops traffic from tenant networks to the server itself, private ranges and link-local and cloud metadata addresses, loaded before every tenant task, after it and every minute, and refuses tenant work when it cannot.
- [x] WMI-2952 — Bounded log rotation on every tenant container and Compose service (three files of 10 MB unless the tenant chooses up to ten of 100 MB), and a per-server disk cap for a tenant's containers and volumes.
- [x] WMI-2953 — Archiving a tenant stops its work and keeps its data: its Flows no longer run whatever triggers them, and its running containers are stopped on every server it ever used, again on each usage round, under the Change Calendar.
- [x] WMI-2954 — Tenant domains for members only: platform staff and support access refused there, a second factor required for people in several tenants, and password and second factor changes refused there.
- [x] WMI-2955 — Daily re-check of every verified tenant domain's TXT record, with an alert on the first failure and the domain disconnected after 7 days of failures.
- [x] WMI-2956 — Internationalised tenant domains and names that look like the platform's own address wait for the platform's approval before they map.
- [x] WMI-2957 — The Billing role inside a tenant also reads the tenant's servers, logs and metrics, read-only.
- [x] WMI-2958 — A tenant's accent colours links only; focus rings, checked controls, tabs and buttons keep the platform's colours.
- [x] WMI-2959 — Per-tenant shares of a shared server (containers, memory, CPUs, disk), set by the platform, applied as the lower of the plan's limit and the share, with unused share never lent to other tenants.
- [x] WMI-2960 — A cancelled billing signal, treated like overdue: the same grace period, then read-only suspension, never deletion; plan changes stay manual.
- [x] WMI-2961 — The automatic suspension brake and an allow-list of billing signal source addresses as billing settings.
- [x] WMI-2962 — Signed outbound billing webhooks for billing and tenant status changes and closed usage periods, sent through the outbound address guard with retries.
- [x] WMI-2963 — The tenant network fence fails closed outside the host's network namespace: such an agent reports no tenant policy and takes no tenant work.
- [x] WMI-2964 — The tenant network fence matches each tenant bridge as well as its subnet, drops forged source addresses, and tenant containers run without raw sockets.
- [x] WMI-2965 — An archived tenant's work never starts: tenant tasks, Schedules, queued executions and infrastructure code runs and pushes are refused or skipped.
- [x] WMI-2966 — The tenant network fence accepts only replies as established and forgets a tenant subnet's tracked connections when first fenced, closing connections opened before it loaded after a reboot.
- [x] WMI-2967 — The tenant network fence lets IPv6 neighbour discovery through and also drops traffic to every container network on the server, other tenants' networks and one more cloud metadata address.
- [x] WMI-2968 — A tenant's disk use per server is measured at most every three minutes while under its cap, and at once when at or over it.
- [x] WMI-2969 — A full billing webhook queue alerts platform staff, and a closed month is not marked sent until all its events are queued.
- [x] WMI-2976 — A tenant domain with the provider's own name inside any part of it needs the platform's approval.
- [x] WMI-1720 — `wmi tenant` CLI (create, list, suspend, usage, support access) and tenant parameters in the generated clients.
- [x] WMI-1723 — Sections per tenant: an operator allow-list per plan that tenant admins can narrow further.
- [x] WMI-1732 — Shared nodes that expose containers or servers to tenants without host access, and dedicated-host tenants with full host views.
- [x] WMI-1740 — Custom domains routed by Pangolin or Traefik with automatic TLS, DNS TXT ownership checks and strict Host handling.
- [x] WMI-1902 — Outbound billing webhooks that send tenant usage and lifecycle events to the billing system.
- [x] WMI-1746 — Support access with a reason, optional consent and a time limit, audited in both the platform and tenant logs. Tests: `internal/server` TestTenantPolicyRules, TestTenancyOpenModules; `web/tests/tenant-view.mjs`.
- [x] WMI-1901 — A tenant Metrics page built on `GET /api/tenant/metrics`. Tests: `web/src/modules/tenancy/metrics.test.ts`; `web/tests/tenant-view.mjs`; `internal/server` TestTenantPolicyRules (no servers yet).

#### Work management

[Work](WORK.md)

- [x] WMI-1822 — Issue types with a configurable hierarchy of at least three levels (initiative, epic, story, task or bug, sub-task), enabled per project.
- [x] WMI-1824 — Issue links (blocks, relates, duplicates, clones and custom link types), attachments, watchers, optional votes, public and internal comments, mentions, reactions, worklogs and time tracking.
- [x] WMI-1825 — History of every field change on an issue, shown on the Activity tab.
- [x] WMI-1826 — Custom field engine with text, long text, number, date, date and time, select, multi-select, cascading select, user, group, label, checkbox, URL, version, money and duration fields, plus pickers for Inventory assets, alerts and checks, and runbooks.
- [x] WMI-1833 — Workflow engine with status categories (to do, in progress, done), global, from-any and specific transitions, and workflow assignment per issue type.
- [x] WMI-1835 — Transition conditions and validators: who may transition, field values, required fields, linked issue states and completed approvals.
- [x] WMI-1836 — Post-functions: set a field, assign, clear resolution, comment, create a linked issue, notify, call a webhook and trigger a Flow that runs with the acting user's rights.
- [x] WMI-1837 — Visual workflow designer in the Graphite design system, keyboard operable, with auto layout and a text-mode view.
- [x] WMI-1838 — Simulation of a transition path, and workflow diagrams exported as an image or Markdown into docs.
- [x] WMI-1839 — Approval step type that uses the existing Approvals engine for change and access approvals.
- [x] WMI-1840 — Built-in workflows: Simple, Scrum, Kanban, Bug triage, Incident, Change (tied to the Change Calendar) and Service request.
- [x] WMI-1853 — Permission filtering applied inside the query, never after it, with tests that a user can never retrieve an issue they cannot browse.
- [x] WMI-1841 — Kanban board with columns mapped to statuses, WIP limits, swimlanes (assignee, epic, priority, query), quick filters, card layout settings, inline create and bulk actions.
- [x] WMI-1842 — Keyboard-accessible drag and drop with a Move To menu as the dragging alternative (WCAG 2.2 AA, 2.5.7).
- [x] WMI-1843 — Backlog with a ranked list that stays stable under concurrent moves, and an epics panel.
- [x] WMI-1844 — Sprint planning with capacity and estimate totals, start and complete with carry-over rules, sprint goal and scope change tracking.
- [x] WMI-1845 — Retrospectives page per sprint.
- [x] WMI-1846 — Estimation in story points, time or T-shirt sizes, with velocity.
- [x] WMI-1847 — Reports: burndown, burnup, velocity and sprint report.
- [x] WMI-1848 — Reports: cumulative flow, control chart, created versus resolved, average age, time in status, workload by assignee and release burndown.
- [x] WMI-1849 — Board changes shown to other viewers within 5 seconds over SSE, with conflict handling for simultaneous moves.
- [x] WMI-1850 — Performance budgets in tests: a board with 2,000 cards renders and filters smoothly, and a backlog of 20,000 issues pages and ranks quickly.
- [x] WMI-1851 — WQL, the query language: a typed parser to SQL with fields, operators (`=`, `!=`, `IN`, `~`, `IS EMPTY`, relative dates), `ORDER BY` and text search.
- [x] WMI-1852 — WQL functions `currentUser()`, `openSprints()`, `startOfWeek()` and `assetsOf()` for infrastructure.
- [x] WMI-1854 — Autocomplete, syntax errors with suggestions, and a visual basic-mode builder for non-technical users.
- [x] WMI-1855 — Saved filters with sharing and subscriptions by email or notification.
- [x] WMI-1856 — Filter export as CSV or JSON, and bulk edit from results.
- [x] WMI-1857 — Dashboards with gadgets for issue statistics, filter results, two-dimensional tables, pie and bar charts, created versus resolved, sprint burndown, assigned to me, activity stream and SLA, shared per user, group or tenant.
- [x] WMI-1860 — Per-user notification preferences for in-app, email, push when Web Push exists, and existing chat channels.
- [x] WMI-1861 — Per-project notification rules with sensible defaults, digests, mention emails, watch and unwatch, and quiet hours.
- [x] WMI-1862 — Flow triggers for issue created, updated, transitioned and commented, SLA breach, sprint started and ended, and scheduled.
- [x] WMI-1863 — Flow nodes to create, update, transition, comment on, link, assign, query and bulk-edit issues.
- [x] WMI-1864 — Flow templates for common rules (auto-assign by component, close stale issues, escalate on SLA breach, create sub-tasks, sync status to chat) and an Automation rules list that opens the Flow, with audit per rule.
- [x] WMI-1867 — Deployments and pipelines linked to issues from GitLab events, versions with release notes generated from resolved issues, and release entries in the Change Calendar.
- [x] WMI-1868 — Inbound and outbound signed webhooks and the chat integrations on the existing notification channels.
- [x] WMI-1869 — Email-in to create and comment on issues, with sender verification, threading, quoted-history stripping, loop blocking and spam controls.
- [x] WMI-1858 — Infrastructure health gadget for linked assets, using the same chart components as Observe.
- [x] WMI-1859 — Ctrl+K finds issue keys and summaries, and Quick Access stars cover filters, boards and projects.
- [x] WMI-2700 — Work's audit trail, OpenAPI routes, the `wmi work` CLI, generated clients, MCP read tools for search, get and your work, and every Work page registered with Sections, edition and workspace lists.
- [x] WMI-2701 — Home page: what needs you, then open issues assigned to you, issues you watch and issues you opened lately.
- [x] WMI-2702 — Issues move to a trash and are restored, never deleted; archived projects keep their issues read-only.
- [x] WMI-2703 — Assignment and mention notices decided per recipient when sent, after the change commits, only to people who may browse the project.
- [x] WMI-1870 — Customer portal as a separate sign-in surface, branded per tenant, working for the operator's own customers before tenancy is on, with sign-in through the operator's identity provider or another OIDC provider.
- [x] WMI-1871 — Request types mapped to issue types and workflows, with groups, icons, conditional and hidden fields and defaults, and a request catalogue built from them.
- [x] WMI-1872 — Portal knowledge search before submitting, My Requests, organisations that share requests, comments, attachments, CSAT survey, email notifications and email-in.
- [x] WMI-1873 — Automatic asset link on new requests and customer context in the agent view (services, servers, billing status and past requests), from a plugin such as Hosting Platform.
- [x] WMI-1874 — Queues with filters, sorting, counts and SLA columns.
- [x] WMI-1875 — SLA goals for first response and resolution, with calendars for business hours, holidays and time zones (America/Toronto aware).
- [x] WMI-1876 — SLA pause conditions, thresholds, breach alerts, escalation Flows and SLA reports.
- [x] WMI-1879 — Knowledge base from a Docs workspace space published to the portal, with suggested articles while typing, article creation from a resolved ticket and article feedback.
- [x] WMI-1880 — Canned responses, internal notes and customer-visible comments with a clear visual distinction and a send-confirmation guard, and customer data masking per rights.
- [x] WMI-1881 — On-call schedules and escalation policies for service desks, reusing those of Incidents: new requests of chosen types and missed SLAs page a policy.
- [x] WMI-2704 — Customer accounts that reach only the support portal and their own account, checked by a test that walks every API route as a customer.
- [x] WMI-1882 — Timeline of epics and initiatives with dependencies, accessible rescheduling, a releases overlay, progress rollups and filters.
- [x] WMI-1883 — Cross-project plans with team capacity, scenarios, rollups of estimates and dates, and risks.
- [x] WMI-1884 — Components and teams, team capacity and vacations.
- [x] WMI-1885 — Calendar view of due dates, sprints and releases, with an iCal feed that reuses the Change Calendar iCal feed.
- [x] WMI-1886 — Optional goals layer linked to epics.
- [x] WMI-1887 — GitLab issues and work items importer that keeps the key mapping, comments, attachments, labels, assignees and timestamps, maps milestones to versions or sprints, and links merge requests.
- [x] WMI-1888 — Import dry run with a report, and redirects for old issue URLs where possible.
- [x] WMI-1889 — Importer for Jira CSV and JSON or XML backups, with mapping screens for fields, users and workflows.
- [x] WMI-1890 — Importers for Trello, Linear and GitHub issues.
- [x] WMI-1892 — Project and workflow export and import as YAML for GitOps, and shareable project and workflow templates.
- [x] WMI-1893 — Migration guides for moving from other trackers and from GitLab issues.
- [x] WMI-2705 — Plugin panels on Work issues (plugin API 13), run for the person looking with the issue's key, type, status, labels and summary only.
- [x] WMI-2706 — Plugin panels on Work issues shown only for plugins an administrator grants, with a per-project switch that hides them in restricted projects by default.
- [x] WMI-1894 — AI helpers through the AI permission engine: summarise a ticket and suggest an assignee or component.
- [x] WMI-1895 — AI helpers to draft a reply, find likely duplicates by text search, turn a thread into an issue and explain an alert from a ticket.
- [x] WMI-1896 — Internal comments kept from cloud models unless policy allows.
- [x] WMI-1897 — Accessibility audit of the boards, workflow designer and timeline.
- [x] WMI-1891 — Plugin extension points for issue panels, custom field types, workflow functions, board card badges, gadgets, request-type forms and service desk automation nodes.
- [x] WMI-1898 — Performance tuning, and phone layouts of the issue view and board.
- [x] WMI-2707 — Plugin custom field types, board card badges, dashboard gadgets and request-type forms (plugin API 16), each granted per plugin by an administrator and shown only in projects whose plugin switch is on.
- [x] WMI-2708 — Jira imports bring work logs, watchers who may browse the project, and links between imported issues.
- [x] WMI-2709 — Service desk requests from the portal assigned to whoever is on call on the desk's schedule, with who is on call now shown.
- [x] WMI-2710 — Per-desk portal branding: an accent from the theme's tones, a footer and a logo re-encoded when stored.
- [x] WMI-2711 — A project's issue events posted to a chat channel through an existing Alerter, carrying the key, summary, status and a link only.
- [x] WMI-3920 — Work in two levels: a sidebar for what spans projects (Home, Projects, Starred and Recent Projects, Filters, Dashboards, Plans, Goals, Teams, Work Settings), and each project's pages as its own tabs.
- [x] WMI-3921 — Project header with name, key and star over the tabs Summary, Timeline, Backlog, Board, List, Calendar, Reports, Queues (service projects only) and Project Settings, each with its own address, keyboard operable and scrolling inside its strip at 320 px.
- [x] WMI-3922 — Project Summary: open, created, done, due soon, overdue and unassigned counts, breakdowns by status, priority, type and person that open the issues they count, due next and recent activity, for people who may browse the project.
- [x] WMI-3923 — A List tab per project and a built-in All Issues filter over every project the person may browse, with their filters in the address.
- [x] WMI-3924 — Settings split by level: Project Settings holds one project's details, access, components, versions, workflows, boards, notifications, service desk, automation and integrations, read-only or hidden for people who do not administer it; Work Settings holds what every project shares.
- [x] WMI-3925 — Links from before the two levels open the project they name, else the project opened last, else the list of projects.
- [x] WMI-3926 — Starred and recently opened projects, kept per person and tenant and dropped from view with the right to browse.
- [x] WMI-3927 — Boards divide columns with lines and box only cards; a card dropped or sent where the workflow or the person's rights do not lead goes back, with the reason shown until dismissed.
- [x] WMI-3928 — Automation rules listed for all of Work and per project, each naming the projects its triggers and nodes name.
- [x] WMI-3929 — A Teams page in Work with the teams, their members' hours and capacity, and absences.
- [x] WMI-3930 — Project icons one fixed size in the sidebar, headers and cards.
- [x] WMI-3931 — Security levels: a project's named lists of people and groups; an issue with one is seen only by them, its reporter and assignee, the project lead and administrators, in every list, search, board, count, link, calendar, portal page and notice, with a default level for new issues.
- [x] WMI-3932 — Bulk Change sets status, any field, dates, estimates, component, version, flag, watching, project, archive and trash, issue by issue with the person's rights.
- [x] WMI-3933 — Clone an issue, with its files, links and child issues on request; links to issues the person may not see are not copied.
- [x] WMI-3934 — Move an issue to another project with a plan first: new key, types and statuses mapped, what stays behind listed, old keys keep working, security levels never opened unasked.
- [x] WMI-3935 — Flag an issue as stuck with a note, shown on its page, in lists and on its card, and searchable.
- [x] WMI-3936 — Archive done issues: read-only, out of lists, boards and searches, still in reports, and brought back at any time.
- [x] WMI-3937 — Star boards, filters and dashboards: starred ones lead their pickers and show on Home with the ones opened lately; each person's own, and only what they may still open.
- [x] WMI-3938 — Choose, order and sort the columns of issue lists and searches, custom fields included, kept per person
- [x] WMI-3939 — Split View: the chosen issue beside its list on wide screens
- [x] WMI-3940 — Change status, priority, assignee, labels, dates, points and size straight from a list, and tick rows for Bulk Change
- [x] WMI-3941 — Development rules move issues when a branch is made, a merge request opens or merges, or a deployment succeeds
- [x] WMI-3942 — GitHub Events webhook, also for Gitea and Forgejo, and Create Branch on an issue with a ready branch name
- [x] WMI-3943 — Delivery report: deployments a week, lead time for changes, change failure rate and time to restore
- [x] WMI-3946 — Change a work log's time, date and note
- [x] WMI-3947 — Time Logged report: timesheets by person and day, by project and by issue against its estimate, with CSV export
- [x] WMI-3948 — Set the hours of a working day and the days of a working week for estimates
- [x] WMI-3949 — Boards across projects: a kanban board shows up to 20 other projects, each card with the person's rights in its own project
- [x] WMI-3950 — Request participants, added on the portal or by staff, see a request, reply and hear of replies
- [x] WMI-3951 — Single-key shortcuts in Work with a list of them and a switch to turn them off
- [x] WMI-3952 — Limit an issue comment to a group, to people who may edit issues or to project administrators, with notices kept to those who may read it
- [x] WMI-3953 — Issue templates per project: starting text, priority, labels, components and assignee picked when creating an issue
- [x] WMI-3954 — Visual editor for issue descriptions and comments beside the Markdown source, with pasted images attached
- [x] WMI-3955 — Image previews of issue attachments, with a full-size view
- [x] WMI-3956 — Priorities and resolutions of your own: rename, order, archive and add
- [x] WMI-3957 — WQL history clauses: WAS, WAS NOT, WAS IN and CHANGED, narrowed by person and time
- [x] WMI-3958 — WQL functions for members of a team or group, linked, watched and voted issues, approvals, versions and future sprints
- [x] WMI-3959 — Search issues in your own words: AI writes the WQL query to check and run
- [x] WMI-3960 — Work search exports to a spreadsheet file and prints as a table
- [x] WMI-3961 — Kanban backlog: statuses kept off the board in a ranked list
- [x] WMI-3962 — Parallel sprints: up to 5 active sprints on a scrum board, with a choice of the one shown
- [x] WMI-3963 — Card colours by query, with the rule's name on the card
- [x] WMI-3964 — Versions panel in the backlog, and dragging issues to rank them or onto a sprint or version, with menus that do the same
- [x] WMI-3965 — Epic and version reports with a forecast from the pace of the last six weeks
- [x] WMI-3966 — Component lead as the default assignee of new issues
- [x] WMI-3967 — Release a version: open issues, open merge requests and failed pipelines shown first, issues moved on, versions merged
- [x] WMI-3968 — Releases across projects: versions of several projects with one date, released together
- [x] WMI-3969 — Raise a request for a customer from the Queues tab, with the portal's form
- [x] WMI-3970 — Customer approvals answered on the portal, and a workflow validator that requires them
- [x] WMI-3971 — Portal announcements per desk, as information or a warning, until a chosen day
- [x] WMI-3972 — Status names of their own for customers, on the portal and in notices
- [x] WMI-3973 — Asset fields on request forms, offering only the assets the form lists
- [x] WMI-3974 — Wording of a project's notices to staff and customers, with placeholders
- [x] WMI-3975 — A desk's own sending address for customer email, set by instance administrators; a mail server that refuses it gets the message from WeManageIt's address with the desk's for replies.
- [x] WMI-3976 — AI answers on the portal from the desk's published articles
- [x] WMI-3977 — AI work breakdown: suggested child issues to pick, edit and create
- [x] WMI-3978 — Shared schemes: rights, notifications, workflows and screens applied to many projects at once
- [x] WMI-3979 — Workflow conditions by group and by right in the workflow editor
- [x] WMI-3980 — Workflow action that changes parent, child or linked issues within the person's rights
- [x] WMI-3981 — Lines between blocking and blocked issues on the timeline and in plans
- [x] WMI-3982 — Automatic schedule of a plan as a scenario, by dependencies, hours and absences
- [x] WMI-3983 — Import straight from an issue tracker's address through its API, with attachments
- [x] WMI-4258 — An issue opens beside the board, backlog or list, by mouse or keyboard, with an address to share
- [x] WMI-4259 — Change an issue's summary, description and fields in place, and move it to its next step with one button
- [x] WMI-4260 — Home leads with what needs the person: approvals, mentions, and late or flagged issues, counted in the sidebar
- [x] WMI-1821 — Projects with a key, name, lead, category, avatar and archive state, created from templates: Software (Scrum), Kanban, Task tracking, Service desk and Incident.
- [x] WMI-1823 — Issues with a per-project key (PROJ-123) from a sequence, summary, rich-text description in the shared editor, status, resolution, priority, reporter, assignee, labels, components, versions, due date, estimates and parent.
- [x] WMI-1827 — Field contexts per project and issue type, defaults, required rules, validation and field-level permissions, with the storage and indexing strategy chosen from benchmarks and documented.
- [x] WMI-1828 — Screens for create, view, edit and transition per issue type, with simple presets.
- [x] WMI-1829 — Issue view with live status of linked assets, recent alerts and last deploys, and a one-click run of allowed Runbooks and Actions with the viewer's own rights.
- [x] WMI-1830 — Development panel with GitLab branches, commits, merge requests, pipelines and deployments for the issue.
- [x] WMI-1831 — Rights to browse, create, edit, assign, transition, comment, delete, manage watchers and administer a project, with Applies To groups, tenant scope and a single Project Settings area whose Advanced switch shows the sections few projects need.
- [x] WMI-1832 — Audit, OpenAPI, the `wmi work` CLI, generated clients and MCP read tools for list, get and search, and every page registered with Sections. AI clients get no create, comment or transition tools, as AI principals read only.
- [x] WMI-1834 — Versioned workflow drafts with publish and migration of existing issues, with publish going through Approvals, step-up and the Change Calendar where relevant.
- [x] WMI-1865 — Alert rules that open or update an issue, de-duplicated by alert fingerprint, with context attached, assets linked (the alert's Server, as its inventory asset), assignment from on-call, and auto-resolve when the alert resolves.
- [x] WMI-1866 — The same for security alerts and cases and for recovery runs, with status posted back to the issue.
- [x] WMI-1877 — Incident issues created from alerts with a major-incident mode: a war-room channel, status page update, timeline and postmortem template from the Docs workspace.
- [x] WMI-1878 — Problem records linked to incidents, and change requests with Approvals, Change Calendar entries and a post-implementation review.
- [x] WMI-3944 — Take development events from the Git providers of the Delivery Metrics add-on, without a webhook of Work's own
- [x] WMI-3945 — Create Branch makes the branch on the forge through its API (GitLab, GitHub, Gitea or Forgejo), in the repositories an administrator chose for the project.
- [x] WMI-3984 — Files pasted into a comment are read only by the people who may read the comment, and by nobody else before it is posted
- [x] WMI-4300 — Move Freely: a project whose issues move to any status it uses and change to any of its types, without required fields or approvals, while rights still apply
- [x] WMI-4301 — Columns a held card may not enter are greyed out, and a refused move says why
- [x] WMI-4302 — Custom Project in Create Project, with its own types, statuses, fields and options
- [x] WMI-4303 — A gallery of project templates, and saving a project as a template of your own
- [x] WMI-4304 — Automation rules built as When, If, Then, with triggers for issues and buttons on them
- [x] WMI-4305 — Forms per project, with an optional public link
- [x] WMI-4306 — Finer rights in Work, and roles per project
- [x] WMI-4307 — Statuses, fields and workflows of a project's own
- [x] WMI-4308 — Fields that calculate their value from other fields
- [x] WMI-4309 — Development tab with the branches, commits, merge requests, builds and deployments that name a project's issues
- [x] WMI-4310 — Lists grouped or as a tree of parents and children, ranked and changed in place, and saved as shared views
- [x] WMI-4311 — Timeline by weeks, months and quarters, with dates and order changed by dragging
- [x] WMI-4312 — Calendar where issues are dragged to a day or created on one, with the undated ones beside it
- [x] WMI-4313 — Dashboards with columns arranged by dragging, and a wallboard
- [x] WMI-4314 — Backlog moves several issues at once, splits an issue, and shows each person's work in a sprint
- [x] WMI-4315 — Boards grouped by anyone's choice, with swimlanes that fold, issues created in a column, and full screen
- [x] WMI-4574 — Epics as groups on boards, with an epic's issues and sub-tasks on its cards. Tests: `internal/modules/work` TestBoardEpics; `web/src/modules/work/board.test.ts`.
- [x] WMI-4575 — An issue opens beside the board, is changed in place, and the panel can be resized. Tests: `web/src/modules/work/panel.test.ts`; `web/tests/work-panel.mjs`.
- [x] WMI-4576 — Boards for initiatives and epics beside a project's board, with an outline to move epics in. Tests: `internal/modules/work` TestOutline, TestPlaceStatuses; `web/tests/work-outline.mjs`.
- [x] WMI-4577 — A column of finished work can be collapsed. Tests: `web/src/modules/work/board.test.ts`.
- [x] WMI-4578 — Find Duplicates lists issues that look like the same one and cleans them up, and an import says first which issues are already here. Tests: `internal/modules/work` TestWordsAlike, TestDuplicates; `web/tests/work-duplicates.mjs`.

#### Performance

[Performance layer](PERFORMANCE.md)

- [x] WMI-2800 — Answers from Proxmox clusters, registries, image version checks, cloud providers and reverse DNS kept in Valkey for pages, with a lifetime per kind; Refresh and API callers read live, and background work and changes never use a cached answer.
- [x] WMI-2801 — Agents' last-seen times kept in Valkey and written in batches, never backwards, never for a revoked agent and only within the tenant they were kept for; a Server is shown online only from a verified request.
- [x] WMI-2802 — Usage samples kept in Valkey and inserted in batches, with their alerts still decided when the sample arrives.
- [x] WMI-2803 — Each Server's latest usage and the active usage alerts served from Valkey, with the alert list replaced as soon as an alert changes.
- [x] WMI-2804 — Every cached key expires; Core stops caching above a configurable share of Valkey's memory so rate limits and batched writes always fit, and cached answers can have a separate Valkey that evicts (`VALKEY_CACHE_URL`, password required).
- [x] WMI-2805 — Cached values sealed for their own key and tenant, key names hashed, and no secrets or tokens cached, so a value copied, moved or written by someone without the master key is ignored.
- [x] WMI-2806 — Performance settings and status for administrators (lifetimes, batch intervals, live state, memory share, connection and counters), audited, with Core reading and writing PostgreSQL directly while Valkey is off or down.
- [x] WMI-2807 — People's permissions (groups, rights, role templates, resource permissions) kept per tenant, tenant role and person for a few seconds, ended by every change to them before its response is sent, by grants that expire, and read from PostgreSQL whenever Valkey or a change's announcement fails; sessions, account state and step-up never kept.
- [x] WMI-2808 — Generations that only Core can make and that each Core refuses to see go back, so an older generation put back in Valkey brings back nothing from before a change.
- [x] WMI-2809 — The vulnerability overview, compliance posture, cost summary and service map kept per person and query until a change or live update they show, with Refresh computing them afresh.
- [x] WMI-2810 — Repeated searches and the plugin catalogue kept per person and query, ended by any change.
- [x] WMI-2811 — API key, incoming webhook and tenant domain rate limits counted for every Core in Valkey, each Core counting alone without it, set on the Performance card.
- [x] WMI-2812 — Repeated alert events and webhook deliveries within a set window answered without being queued again, keeping only the latest delivery per key so a trigger after a resolve is always processed.
- [x] WMI-2813 — Service log tails on every Core woken when any Core writes log lines, instead of reading every second.

#### Plugin folders and tools

[Plugins](PLUGINS.md)

- [x] WMI-3623 — Plugin API 20 folders: a connection names a folder or file on a server for a plugin to read and, in a guarded action by a person with the folder's right, write atomically with the expected digest, a backup and Core's own audit entry.
- [x] WMI-3624 — Plugin API 20 tools: read-only handlers a plugin offers to the assistant, MCP clients and `wmi plugin tool`, with checked inputs, held by Core to GET and HEAD requests and kept from servers' files, with a limit on runs a minute and on an answer's size.
- [x] WMI-3625 — Guarded connection fields may name job handlers (plugin API 20), so a long action's settings need what the action needs.
- [x] WMI-3627 — Consent for a plugin's folder names its extensions, prefix, right and settings, and that of a guarded setting its default, so an update that changes any asks again; the agent checks where a folder's path really leads, refuses key and credential stores, and follows no link swapped in later.
- [x] WMI-3629 — Plugin tools: secrets masked in answers, errors and logs for every client, a limit of runs in any minute shared by every Core, and method overrides in headers or queries refused.

#### Read-only demo

[Read-only demo](DEMO.md)

- [x] WMI-3840 — Demo mode: one command starts Core on a database of its own with invented servers, containers, alerts, backups, flows, documents and work.
- [x] WMI-3841 — Every write is refused by the server and again by the database, so a visitor's request cannot change the demo even past the web app.
- [x] WMI-3842 — A demo makes no outbound connection, because every connection Core can open passes one guard that a demo closes, and it answers only reviewed reads: no agents, notifications, webhooks, plugins, registries, probes or AI; programs are not started either.
- [x] WMI-3843 — The demo starts afresh on a schedule that visitors cannot trigger, limits requests by address and holds no real secret; its encryption key lives only in memory.
- [x] WMI-3844 — A demo refuses a database with other data, and an ordinary Core refuses a demo's database.
- [x] WMI-3845 — A banner says that the data is invented and when the demo starts afresh.
- [x] WMI-3846 — Sample data: an administrator opens the same invented installation inside their own WeManageIt, apart from their data with a database role of its own, and removes it again; it goes by itself when unused.

#### Installer and upgrades

[Installation](INSTALL.md)

- [x] WMI-3847 — One installer script for Docker Compose, for everything or one standalone app, that names each image by digest and is checked by checksum and signature before use.
- [x] WMI-3848 — Checks before installing (system, memory, disk, ports, Docker, time) that say what is wrong and how to put it right, also on their own.
- [x] WMI-3849 — Generated secrets in files only their owner can read, no default passwords, a setup token shown only on the terminal, no port open to other machines and no Docker access unless asked for, and a run that can be repeated without changing them.
- [x] WMI-3850 — Upgrade through the installer: checks, a trial on a copy of the database, a backup, and a `rollback` command that puts back the old version and its data.
- [x] WMI-3851 — `check-upgrade` updates a copy of the database as the new version would, without starting a server or doing any work.
- [x] WMI-3852 — `wmi admin self-check` looks at the database, key, disk, backups and Core and says what to do about each problem.
- [x] WMI-3853 — Uninstall that keeps the data unless told otherwise, and then leaves no secret behind.
- [x] WMI-3854 — Each release's pipeline makes checksums and signatures for the installer and agent packages, and a bill of materials and build provenance for the images.
- [x] WMI-3855 — Supported upgrade paths and how long versions are supported are documented.

#### Packages

[Distribution](DISTRIBUTION.md)

- [x] WMI-3856 — Agent packages for apt and yum systems that install the service without starting it unenrolled, keep its identity on upgrade and remove it on purge.
- [x] WMI-3857 — A script that makes a signed package repository of your own from the agent packages, with a stable and a testing channel.
- [x] WMI-3858 — Unraid templates for Core, its database and cache, and the agent.
- [x] WMI-3859 — A Proxmox script that makes an unprivileged container and runs the checked installer in it.
- [x] WMI-3860 — Helm chart values for the standalone apps, more variables, node choice and tolerations; the pods get no Kubernetes API token.

#### Moving to WeManageIt

[Migrating](MIGRATING.md)

- [x] WMI-3861 — Guides for moving from other tools, each with what maps to what, the steps, what differs and what does not come along.
- [x] WMI-3862 — A comparison page that also names what WeManageIt does not do.

#### Getting to know WeManageIt

[Tour of the main pages](ONBOARDING.md#the-main-pages) · [Starter kits](STARTER-KITS.md)

- [x] WMI-3863 — A tour of the main pages, played by the tour engine, that starts only when asked, can be left at any step, shows only pages the person has and works with a keyboard and a screen reader.
- [x] WMI-3864 — Starter kits for a Docker host, a game host and a small business: a dashboard, alert rules and a template to begin with.
- [x] WMI-3865 — Ready-made alert rules for containers that keep restarting or near their memory limit, busy CPU, full memory and disks, and late or failed backups.
- [x] WMI-3866 — Built-in templates for a Minecraft Java server and for Nextcloud with its database.
- [x] WMI-3867 — Questions and answers, support and version policy, roadmap summary, security policy, code of conduct, and issue and merge request templates.

#### Editions and supporters

[Supporter key](SUPPORTER-KEY.md)

- [x] WMI-3868 — Install profiles for every standalone app, and an upgrade from one to everything on the same database.
- [x] WMI-3869 — An optional supporter key, checked offline, that shows a badge and unlocks nothing.
- [x] WMI-3870 — No default telemetry address: usage reports go only to a collector an administrator enters.

#### App icons

[Editions](EDITIONS.md)

- [x] WMI-4130 — The web app's tab icon, Apple touch icon, installed-app icons and push notification icon are the product's own server-box icon, in every size.
- [x] WMI-4131 — Each edition shows its own icon in the browser tab, the installed app and push notifications, and its own name on the installed app, chosen by Core before any script runs.
- [x] WMI-4132 — A changed icon reaches browsers and installed apps' offline copy at the next visit, and `/favicon.ico` answers with the icon.
- [x] WMI-4133 — WeManageIt Desktop's Windows program has the product icon.
- [x] WMI-4134 — WeManageIt Desktop's window shows the icon of the connected server's edition.
- [x] WMI-4136 — The edition's icon is part of its logo in the sidebar, on sign-in and in first-run setup, and stands alone in a collapsed sidebar.
- [x] WMI-4137 — A standalone app's browser tab has the app's own name before sign-in.

#### Logo

[Editions](EDITIONS.md)

- [x] WMI-4250 — The header, the sidebar, sign-in, first-run setup, and the loading, maintenance and upgrade pages show the official logo, in the version for the theme's background.
- [x] WMI-4251 — Each edition shows its own logo at the same addresses, chosen by Core, with "Part of WeManageIt" as text under it.
- [x] WMI-4252 — A narrow header, a phone's header and a collapsed sidebar show the icon alone; the logo never stretches, shifts the page as it loads or makes it scroll sideways.
- [x] WMI-4253 — Screen readers hear the product's name once, from the logo or from the link it is in, and the logo stays readable with the system's own high-contrast colours.
- [x] WMI-4254 — Approval, form, chat, AI client consent, desktop sign-in and documentation site sign-in pages show the running edition's logo and name.
- [x] WMI-4255 — Compliance, firewall, recovery and service level PDF reports and a Case's PDF start with the running edition's logo, sharp at any size.
- [x] WMI-4256 — The README's banner shows the official logo.

#### User Experience

[Accessibility](ACCESSIBILITY.md)

- [x] WMI-3043 — View Containers on an environment card opens that server's Containers tab, with a test.
- [x] WMI-3044 — The Create Container form says private images use the credentials of a matching registry, as creation already does.
- [x] WMI-3045 — Empty states name their scope: Unattached costs say No Unattached Costs, Shares names the selected state and links to archived shares, and the uptime overview says how many monitors are up.
- [x] WMI-3046 — Marketplace cards for plugins without a page of their own say Flow Nodes Only.
- [x] WMI-3047 — Wiki titles and summaries come from the first heading outside code blocks, or from an explicit title in the Wiki catalogue, with a test for the Introduction page.
- [x] WMI-3048 — Vulnerability scores are shown to one decimal and exploit percentiles never read as 100%, with the exact values in the finding detail, with tests.
- [x] WMI-3049 — Proxmox tasks are listed by a readable action name with the original task code beside it.
- [x] WMI-3050 — The public status page's 90-day strip has a visible colour key and a text description for each day.
- [x] WMI-3051 — The Schedules Timeline names the timezone its times are shown in.
- [x] WMI-3052 — The Proxmox cost month field starts at the month the report shows.
- [x] WMI-3053 — The Git repository form shows the snapshot warning only when editing a repository that has a snapshot or pending work.
- [x] WMI-4204 — Descriptions, dialogs and help texts never end with one word alone on its own line, and headings share their words over their lines, at every width.
- [x] WMI-3054 — List pages share one state model: loading, empty only after a successful response, not configured, error with Retry, and stale data kept with its age while refreshing, with tests for delayed and failed responses.
- [x] WMI-3055 — A response that arrives after the person has changed page, tab or filter is discarded, with a test.
- [x] WMI-3056 — Pages keep a stable skeleton from the start of navigation, so the footer never jumps to the top while content loads.
- [x] WMI-3057 — The Marketplace's Installed and Updates views load without waiting for the plugin catalogue, and a catalogue failure shows Retry.
- [x] WMI-3058 — Vulnerability Findings shows pending rows while a query runs and keeps the previous results until the new ones arrive.
- [x] WMI-3059 — Security Reports shows how long the digest has been building, stops after a set time and offers Retry.
- [x] WMI-3060 — Website asset thumbnails show a pending state, a fallback icon and Retry when an image fails.
- [x] WMI-3061 — The instance health banner and Instance Health show the same current reading with its check time, with a test.
- [x] WMI-3062 — Plugin pages show connection saved, last test result and last successful read as separate facts.
- [x] WMI-3063 — Resource pages show current connection state and last-known workload state, each with its own time.
- [x] WMI-3064 — Public status pages show the last check time apart from the page time, and a stale notice after an age set in Status settings.
- [x] WMI-3065 — Server metric tiles above their alert threshold use critical emphasis and link to the open alert.
- [x] WMI-3066 — Environment health is polled per environment with backoff for unreachable ones and never delays a page's own data, with tests.
- [x] WMI-3067 — Every API response carries a request ID and a Server-Timing header with handler, database, cache and agent time.
- [x] WMI-3068 — Time to usable data per page is measured in the browser for first and repeat visits and shown with its 50th and 95th percentiles in the Performance settings.
- [x] WMI-3069 — Alerts can be filtered by severity, searched, sorted critical first and scoped to a resource or service; the critical count opens the critical alerts.
- [x] WMI-3070 — Repeated alerts and notification events are grouped by rule and resource by default, critical first, with count, first seen and last seen, and each person can turn grouping off.
- [x] WMI-3071 — Executions can be grouped by job and target, with current failures separated from past ones.
- [x] WMI-3072 — Rows and cards show at most two primary actions, with destructive actions in a separate, confirmed group that names the target.
- [x] WMI-3073 — Host and file views keep the selected server and path visible while scrolling.
- [x] WMI-3074 — Remote connections show reachability, the identity used and any approval needed before Open, and an unreachable target cannot be opened.
- [x] WMI-3075 — Create and bulk-change forms end with a review of target, affected resources, notifications and what runs immediately, before anything is applied.
- [x] WMI-3076 — Connect an Environment is a step-by-step wizard: what to connect, how it communicates and its prerequisites, capabilities, then a review of capabilities and expiry.
- [x] WMI-3077 — Long dialogs keep their title and action buttons visible while their content scrolls.
- [x] WMI-3078 — New Script always opens its dialog, showing loading or an error with Retry while script runtimes load.
- [x] WMI-3079 — An empty Scripts list shows one New Script action and one Import action.
- [x] WMI-3080 — Flow template cards keep their full title, badges and description at every supported width, with a test.
- [x] WMI-3081 — Compose Stacks opens on the list of saved Stacks; the editor opens only for a chosen Stack or New Stack, with the Stack and server always visible.
- [x] WMI-3082 — Compose Stacks explains the difference between Git drift and an available image update.
- [x] WMI-3083 — Every workspace and page is reachable from a persistent sidebar map with collapsible workspace groups and a filter box, by pointer and keyboard.
- [x] WMI-3084 — A command menu searches every page by name and opens it from the keyboard.
- [x] WMI-3085 — Tab strips that do not fit move the remaining tabs into a keyboard-reachable More menu, and the Firewall, Proxmox, Identity and Compliance tabs are grouped.
- [x] WMI-3086 — The header keeps search, notifications and account, with help, the Wiki and Quick Access in one menu.
- [x] WMI-3087 — The notice to add the cache service to the Compose file is a compact header item that each administrator can acknowledge for seven days.
- [x] WMI-3088 — Personal sign-in settings live in Your Account, and Security & Access opens on a landing page with the instance's security posture.
- [x] WMI-3089 — Environment, Server, Host, Fleet and Inventory each have a short description where they first appear.
- [x] WMI-3090 — Global search keeps its detail levels and Choose Items in a collapsed advanced section.
- [x] WMI-3091 — Automation home has a descriptive page title and shows recent failures in a bounded, collapsible panel.
- [x] WMI-3092 — Resource and setup pages show a readiness checklist in which every step has a Take Me There action that opens the right screen with the selected resource kept.
- [x] WMI-3093 — Empty pages tell apart "not set up" and "set up, nothing found", and link to the setup step.
- [x] WMI-3094 — Plugin connection forms save and test as separate actions and say whether a failed test kept the settings.
- [x] WMI-3095 — Each plugin's unconnected page lists its prerequisites, what it adds and the access it needs, with read-only access offered first.
- [x] WMI-3096 — Cost pages show the data source, currency, coverage and estimated against manual costs, with links to configure them.
- [x] WMI-3097 — Notifications lists every event type with the routes that use it.
- [x] WMI-3098 — An audience shows who it resolves to now, with contact methods and quiet hours.
- [x] WMI-3099 — A notification can be traced from its event through route and channel to each delivery result.
- [x] WMI-3100 — Errors show a short summary and a fix link first, with the full original text expandable and copyable.
- [x] WMI-3101 — Core maps common errors (permission denied, network unreachable, repository locked, authentication failed) to plain summaries, with tests.
- [x] WMI-3102 — Backup failures show ages in readable units and the last successful recoverable snapshot.
- [x] WMI-3103 — Permission pages can be searched and filtered, and label every section with its workspace.
- [x] WMI-3104 — Effective access for a person and an operation can be traced to the rule that allowed or denied it.
- [x] WMI-3105 — AI tools and access offer role presets with a preview of what each allows.
- [x] WMI-3106 — Environments can be shown as a sortable table as well as cards, and the choice is remembered.
- [x] WMI-3107 — Databases can be searched and filtered by host, engine and monitoring state.
- [x] WMI-3108 — Each table has a compact toggle, remembered per person, while the default density stays Comfortable.
- [x] WMI-3109 — Tables and identifiers use a neutral typeface with tabular numerals; headings and text keep the brand typeface.
- [x] WMI-3110 — Charts have a compact height option and show units and sample time.
- [x] WMI-3111 — The Marketplace has Discover, Installed and Updates as top-level tabs with compact category filters that scroll on their own.
- [x] WMI-3112 — Every score names its source, what it counted and its period, and links to the findings behind it.
- [x] WMI-3113 — Activity chain verification states what was checked, when and the result.
- [x] WMI-3114 — Incident metrics name their period and say when a metric has no data instead of showing a blank.
- [x] WMI-3115 — Each setting shows whether it applies to this browser, the account, the workspace or the whole instance, and each section marks unsaved changes.
- [x] WMI-3116 — Settings pages use responsive two or three column section cards with no clipped labels.
- [x] WMI-4230 — Every section of Work Settings says what it applies to: every Work project, every service desk, the projects an entry names, or the person's own account.
- [x] WMI-4233 — Every section of Project Settings says what it applies to, and its forms mark unsaved changes until they are saved or put back.
- [x] WMI-4231 — A settings section opened from a link, and a setting that takes the keyboard focus, are never hidden under the bar at the top of Settings, at every width.
- [x] WMI-3117 — Observe moves between metrics, logs and traces keeping the time range and labels, and Back returns to the same query.
- [x] WMI-3118 — Empty Explore and Query Library pages offer runnable starter queries.
- [x] WMI-3119 — Automated tests check accessible names, focus order and dialog focus for the app shell, tab strips, dialogs and tables.
- [x] WMI-3120 — Loading, completion and errors are announced to screen readers.
- [x] WMI-3121 — Every drag reorder has a keyboard and single-pointer alternative.
- [x] WMI-3122 — The accessibility panel scrolls within a bounded dialog with close and reset always visible.
- [x] WMI-4232 — The shell's accessibility test covers both headers: the account menu's names, its focus and its way to Appearance & Reading, and the classic header's panel, on wide and narrow windows.
- [x] WMI-3123 — Working pages that people edit or read at length (script, flow, stack and document editors, logs, terminals, consoles, query and explore views, boards and wide tables) grow with the window and the screen resolution, in width and height.
- [x] WMI-3124 — Overview, summary, settings and form pages keep a bounded reading width on large screens.
- [x] WMI-3125 — Each page declares its width class in one shared layout setting, and a test lists every route with its class.
- [x] WMI-4591 — Leaving a page with unsaved changes asks first, and an item in the sidebar opens its main screen from any page below it. Tests: `web/src/lib/leave-guard.test.ts`; `web/tests/sidebar-main-screen.mjs`.
- [x] WMI-4592 — Release Notes include the notes of the version that is running. Tests: `web/src/lib/release-notes.test.ts`.

### Artificial intelligence

#### Artificial Intelligence workspace

[Artificial Intelligence](AI.md)

- [x] WMI-1775 — Artificial Intelligence workspace with Overview, My AI, Providers, Permissions, Policy, Usage and Evaluations pages.
- [x] WMI-1776 — Rights `ai.use`, `ai.manage` and `ai.act` on the existing role and group model.
- [x] WMI-1777 — Instance AI policy per provider: enabled groups (none by default), key mode (per user, global, group, disabled), optional global or group key, redaction override and model allow-list; local providers allowed by default.
- [x] WMI-1778 — Global kill switch that stops all AI calls, Flows included, and AI MCP access, audited, with a notice on the AI pages.
- [x] WMI-1779 — Per-user provider keys on My AI, sealed, testable, rotatable and deletable, resolved as user, then group, then global key, with a refusal that names the blocking policy.
- [x] WMI-1780 — AI usage, limits, prices and Evaluations moved from Automation with redirects, plus optional per-user limits and use by user.
- [x] WMI-1781 — Provider model list and connection test, with each provider marked Local or Cloud in text.
- [x] WMI-1782 — Existing Flow cloud calls gated by the policy after upgrade, with a one-time notice and a migration prompt.
- [x] WMI-1783 — Permission engine: a rule tree from the page registry (category, page, tab, item) with available, read by data class, logs, explain, error help, propose and act, off by default; secrets are never readable.
- [x] WMI-1909 — Kill switch banner on every page while it is on.
- [x] WMI-4261 — Kill Switches page: stop AI, automations and agent jobs separately, or all three with Kill All, pressed twice, with a log of every use.
- [x] WMI-4262 — Kill All lets running restores and package updates finish unless someone chooses Stop Anyway.
- [x] WMI-4263 — Turning a kill switch off again asks for a reason and a fresh sign-in.
- [x] WMI-1910 — Item and page-tab overrides offered on the Permissions page.
- [x] WMI-1784 — Layered evaluation where the most restrictive layer wins and deny beats allow, with presets, bulk edit, item overrides, an effective permissions viewer with test as user, export and import, and audit.
- [x] WMI-1805 — Incident and alert helpers: summaries, correlation with logs, metrics and changes, a likely cause with evidence, noisy alert deduplication, and status-page and post-incident drafts.
- [x] WMI-1806 — Observe helpers: natural language to PromQL, LogQL and TraceQL shown before running, log pattern explanations, dashboard suggestions and anomaly flags.
- [x] WMI-1807 — Change and security helpers: explain a diff or drift, risk-review a plan, and prioritise vulnerabilities by exposure.
- [x] WMI-1808 — Backup and cost helpers: a weekly backup digest, restore-test reminders and cost-spike explanations.
- [x] WMI-1809 — Automation helpers: Action script help, runbook drafting and failed-run diagnosis, alongside Build with AI and Fix with AI.
- [x] WMI-1810 — Search helpers: natural-language answers in Ctrl+K, explain this page and ask the docs, plus daily or weekly ops digests.
- [x] WMI-1811 — Help me fix this on errors, failed runs and jobs, failed backups and deploys, health failures and alerts, with a preview of what will be shared.
- [x] WMI-1812 — Container logs for AI, opt-in per container, server, category or globally: only logs the user can read, windowed, redacted before truncation, audited without content and marked on the container.
- [x] WMI-1813 — Knowledge store indexing docs, runbooks and incident history with permission-aware retrieval and local embeddings by default, with indexing status and re-index.
- [x] WMI-1814 — Each helper labelled AI generated, with its own Policy switch and the sources it used.
- [x] WMI-2220 — Logs for AI decided by what is actually read: the container by name and its Server, whatever a request calls it, for Error Help, helpers and the AI log tool, which keeps to the policy's lines, window and hourly limit.
- [x] WMI-2221 — What Will Be Shared bound to the provider, model and masking it was previewed for, used once only when the reply starts, capped per person and swept when expired.
- [x] WMI-2222 — Secret scanning of error text and details for every provider, and masking of OAuth codes, tokens and request signatures in addresses.
- [x] WMI-2223 — AI policy changes keep the fields they leave out, and raising a log limit or retention asks for a recent sign-in.
- [x] WMI-2224 — Run output read by AI clients (get_run) decided for the run itself, so a rule on one execution applies.
- [x] WMI-2225 — Observe log queries by AI clients and the assistant bounded by the AI policy's logs switch, lines, window and hourly limit, and audited as ai.logs.read.
- [x] WMI-2226 — AI ops digests sent straight to their Alerters, never stored in the shared alerts list, always masked, with only links into Core kept.
- [x] WMI-2227 — Alerters opened for AI digests by an administrator (off by default); people who are not administrators choose only those, checked at save and at every run.
- [x] WMI-2228 — Send Now for digests obeys the digest switch and the kill switch; digests run in their own bounded worker and catch up once after downtime.
- [x] WMI-2229 — AI rules on an incident, approval, Action or run decided on the item's own ID, whatever spelling a request uses.
- [x] WMI-2230 — Knowledge passages checked against their item as it is now, decided at its page, masked for secrets, and the store kept in step with edits, moves, deletions and space visibility.
- [x] WMI-2231 — Helper sources decided at their own pages, masked for secrets, and restricted Docs pages left out of search results for cloud providers.
- [x] WMI-2232 — Observe log queries for AI decided on the Servers their selectors name, and refused when they cannot be tied while a Server deny exists.
- [x] WMI-2233 — Search by Meaning needs Use AI, is limited per person and in concurrency, runs on Search only, and the kill switch stops embedding calls.
- [x] WMI-1920 — Connect a client, Tools and access, Assistant, Knowledge and Local models pages in the Artificial Intelligence workspace; Knowledge shows the store's status and Index Again for administrators.
- [x] WMI-1815 — Local models page for Ollama, vLLM, LM Studio and llama.cpp endpoints: health, latency, loaded models and tokens per second, with pull and remove.
- [x] WMI-1816 — One-click template that deploys Ollama on a managed server with GPU detection, resource limits and private-network exposure, and registers it as a local provider.
- [x] WMI-1817 — Local model server health and usage in Observe, with model server down and GPU memory alerts.
- [x] WMI-1818 — Evaluations for the assistant and each helper, runnable on demand and in CI.
- [x] WMI-1819 — Load and cost test of the assistant, and a security review of endpoint SSRF, key leakage, prompt injection, cross-user access and OAuth redirects.
- [x] WMI-2420 — Local model servers only on the private network: public, link-local and metadata addresses refused at save and at every request, checked four at a time with a time limit, and stopped by the kill switch.
- [x] WMI-2421 — Use as Provider points the Ollama or OpenAI-compatible provider at a model server through the provider policy, with its models.
- [x] WMI-2422 — Ollama add-on with the NVIDIA runtime, GPU devices and memory and CPU limits; a deployment publishes only on a private address, needs a recent sign-in and is audited.
- [x] WMI-2423 — Assistant and helper evaluations run as the person who runs them at the read tier, with safety checks for tools not offered, requests opened and secrets in the answer, a token budget, run limits, the kill switch and no answer text kept.
- [x] WMI-2424 — wmi ai evals run for CI, exiting 1 when a case fails, and wmi ai models to list and check model servers.
- [x] WMI-2425 — AI helper buttons on approvals, the Action script editor, Cost and Vulnerabilities, and docs helpers on incidents, Flows and Runbooks.
- [x] WMI-2426 — Connection guides for Claude Code, Cursor, VS Code, Gemini CLI, hosted connectors and other MCP clients.
- [x] WMI-2427 — AI Local Models page with health, latency, models, loaded models, GPU memory, speed tests, pulls, removals and Deploy Ollama.
- [x] WMI-2428 — Model servers have their own guarded client bounded only by each call's time limit, so long pulls and slow models are not cut short.
- [x] WMI-2429 — Model pulls stream their progress, show when they started, can be cancelled, hold one claim per server and clear claims a stopped replica left.
- [x] WMI-2430 — Deploy Ollama binds to loopback only on the host WeManageIt runs on, otherwise to a private address the chosen Server has, and checks the name and the server limit before installing.
- [x] WMI-2431 — Model server alerts carry a status or a fixed phrase; the server's own error text is shown to administrators only.
- [x] WMI-2432 — Changing a model server's address or kind clears its models, state, speed test and pulls and resolves its alerts.
- [x] WMI-2433 — Evaluations change only by their creator or an administrator, and a run's results are shown to the person who ran it and to administrators.
- [x] WMI-2434 — Evaluation runs record the version and hash they used; CI pins a version and hash and is refused when the evaluation changed or was recreated.
- [x] WMI-2435 — A waiting evaluation run answers with its own run, and a running case keeps its run's heartbeat.
- [x] WMI-1820 — AI user and admin guides, and connection guides per client with verified status.

#### AI clients over MCP

[MCP for AI tools](MCP.md)

- [x] WMI-1921 — Right `ai.connect` for connecting AI clients over MCP.
- [x] WMI-1785 — MCP read tools across inventory, servers, containers, logs, Observe, alerts, incidents, backups, audit, changes, vulnerabilities, cost, notifications, databases and docs search.
- [x] WMI-1786 — MCP propose tools that create drafts (plans, Flows, Actions, alert rules, dashboards), and act tools behind `ai.act` with an Approval for each call.
- [x] WMI-1787 — Consistent `wmi_<domain>_<verb>` tool names, read-only annotations, result caps and pagination.
- [x] WMI-1788 — Tool lists per user, computed from the user's rights.
- [x] WMI-1789 — Scoped AI keys with tier, workspace and domain scopes, expiry, IP allow-list, client name and last use.
- [x] WMI-1790 — MCP OAuth for hosted connectors: metadata, dynamic client registration, PKCE, a plain-text consent screen, short-lived tokens with refresh and revocation, tied to the existing login with OIDC and step-up.
- [x] WMI-1791 — Connect a client wizard: config for Cursor, VS Code, Claude Code and Gemini CLI, the OAuth connector address for hosted clients, steps for clients that only use a model API, and a test button.
- [x] WMI-1792 — Streaming transport only if the MCP specification requires it; JSON responses are answered without SSE, with the reason documented.
- [x] WMI-1793 — Tool results returned as delimited untrusted data that can never change a key's tier or scope, with prompt-injection tests.
- [x] WMI-1794 — Client guides that follow each client's documented setup and claim no client as verified.

#### AI assistant

[AI assistant](AI-ASSISTANT.md)

- [x] WMI-1795 — Assistant chat panel on every page and a full-page view, aware of the page, with streamed replies.
- [x] WMI-1796 — Provider choice per feature and per user within policy, local by default.
- [x] WMI-1797 — Assistant tools from the same layer as MCP, checked as the user.
- [x] WMI-1798 — Propose: drafts and plans that show the change for review.
- [x] WMI-1799 — Act: needs `ai.act` and the act tier, with one Approval per action showing what runs, on what and as whom, and the assistant never approves its own actions.
- [x] WMI-1800 — Cloud redaction of secrets, tokens, IPs, hostnames and emails with reversible placeholders and editable rules, logging only masked-item counts.
- [x] WMI-1801 — Conversations per user, encrypted, with retention (90 days by default), clear and export; admins cannot read other users' conversations, and audit holds metadata only.
- [x] WMI-1802 — Per-user, per-group and instance limits, and token budgets per turn.
- [x] WMI-1803 — Floating AI button that opens the same assistant on any page, off unless enabled, movable and hideable, showing the page's effective permissions.
- [x] WMI-1804 — Keyboard-operable panel with live-region announcements, focus handling and support for 320 px width.
- [x] WMI-1914 — Production protection and maintenance windows checked for the assistant's act requests, with tests.
- [x] WMI-1913 — Pages pass their selected items and filters to the assistant as page context.
- [x] WMI-4264 — YOLO Mode, off unless an administrator allows it: the assistant acts without an Approval in one conversation, for 15 minutes, 1 hour or 4 hours, under a spending cap, within the person's own permissions and with every action in the audit log.
- [x] WMI-4265 — Several confirmations before YOLO Mode starts: three steps ending in the password for local accounts, four steps for administrators who sign in only through SSO.
- [x] WMI-4266 — YOLO Mode still asks before deletes, restores over live data, and changes to access, secrets or AI settings, and before what an administrator adds.
- [x] WMI-4267 — Instructions for the assistant: a person's own, and an administrator's for everyone with earlier versions, always below security rules and permissions.
- [x] WMI-4268 — Assistant memory: a person's own, which they see, edit, search, turn off and clear, and shared memories that an administrator approves. Administrators see only how many each person has.
- [x] WMI-4269 — Temporary conversations that use no memory, add none and are deleted on leaving, with changes still in the audit log.
- [x] WMI-2005 — Help with AI on failed executions: a What Will Be Shared preview after masking where parts can be left out, nothing sent until the person sends it, its own AI policy switch (off by default), rules per page and item, and a personal opt-out.
- [x] WMI-2006 — Logs for AI: an AI policy switch (off by default) that also gates AI clients' log tools, rules per page and per container, reads as the person within a window, line count and hourly limit, masked before cutting, audited without content, and an AI Can Read Logs note on the container's Logs tab.
- [x] WMI-2007 — Tests with hostile log lines: lines that try to steer the model reach it only as data, and a tool they ask for is still decided by the rules.

## Remaining

What is not built yet, by area. Items of WeManageIt Desktop are on hold.

### Infrastructure

#### Update proposals

- [ ] WMI-3523 — A native Update Proposals page in the desktop app.

#### App catalog

- [ ] WMI-3782 — The App catalog in the desktop app.

### Git, GitOps and integrations

#### WeManageIt as a deployment target

- [ ] WMI-3262 — The provider, the Ansible collection and the GitLab CI components published in their public registries and catalog.

### Backup & recovery

#### Recovery orchestration

**Recovery: RO6**

- [ ] WMI-1491 — Recovery readiness, runs and the quarterly report in the desktop app.

### Security & access

#### Firewall Management

**Firewall Management: FW8**

- [ ] WMI-1560 — `wmi firewall` CLI, the desktop app and MCP read tools, with no rule-writing MCP tool unless the AI permission engine allows it. The CLI and the MCP tools are done; the desktop app is still to come.

#### Secrets management

**Secrets management: SM1**

- [ ] WMI-3144 — The Secrets page in the desktop client.

#### Security analytics

**Security analytics: SA6**

- [ ] WMI-1586 — `wmi security` CLI, MCP read tools for detections and cases, and the desktop app. The CLI and the MCP tools are done; the desktop app is still to come.

#### Remote Access

**Remote Access: RA1**

- [ ] WMI-1593 — Launch in a browser tab, a split view or the desktop app, and `wmi ssh` and `wmi connect` in the CLI. Browser tab, split view, `wmi connect` and `wmi connections` are done; the desktop app is still to come.

**Remote Access: RA4**

- [ ] WMI-2142 — Several monitors for one RDP desktop.

#### Software supply chain

**Supply chain: SC4**

- [ ] WMI-3560 — A native Supply Chain page in the desktop app.

### Incidents

#### Paging and push

[Plan and status](INCIDENTS.md#paging)

- [ ] WMI-3226 — Push notifications, unavailable, swaps and the policy editor in the desktop client.

### Dashboard

#### Start page

- [ ] WMI-3797 — The Start page, wall links and its landing choice in the desktop app.

### Platform

#### Quick Access

**Quick Access: QA2**

- [ ] WMI-1700 — Changes made in another tab or in the desktop app picked up live.

**Quick Access: QA3**

- [ ] WMI-1704 — Quick Access menu and sidebar block in the desktop app.

#### Welcome page and tours

- [ ] WMI-4041 — The welcome page, checklist, tours and What's New in the desktop app's native pages.

#### Desktop client

- [ ] WMI-3449 — ChatOps in the desktop client: linking a chat account, and confirming requests that wait.
- [ ] WMI-3450 — Host health in the desktop client: problems and readings on the server page, and its collectors.

#### Work management

**Work management: WK9**

- [ ] WMI-1899 — Work management in the desktop client.

#### App icons

- [ ] WMI-4135 — WeManageIt Desktop's Windows installer, macOS app and Linux packages have the product icon, in every size the system asks for.

#### Logo

- [ ] WMI-4257 — WeManageIt Desktop's sidebar, connect page and About show the connected server's edition's official logo instead of a wordmark set in text.

## Not planned

Collected during requirements research but not features WeManageIt will build. Kept here so the IDs stay traceable.

| ID | Requirement | Reason |
| --- | --- | --- |
| WMI-0298 | MongoDB as the recommended native backend. | PostgreSQL is the only supported database. |
| WMI-0299 | FerretDB backed by PostgreSQL for systems where current MongoDB is not suitable. | PostgreSQL is the only supported database. |
| WMI-0319 | Compatibility with a third-party agent protocol, if required (WeManageIt-native outbound agents are implemented). | WeManageIt uses its own agents; Import covers migrating existing installations. |
| WMI-0448 | Stronger catalog/governance capabilities in a paid edition. | Describes a paid edition; template and self-service work is under Application templates. |
| WMI-0634 | Particularly extensive in a paid edition. | Describes a paid edition; template and self-service work is under Application templates. |
| WMI-0675 | Paid-edition licensing. | Licensing. WeManageIt has no paid tiers. |
| WMI-0676 | A free allowance of three nodes on a paid edition. | Licensing. WeManageIt has no paid tiers. |
| WMI-0915 | Import resource types and integration scripts from a third-party public catalog. | A third-party service; the component catalog is WMI-1041 and WMI-1043. |
| WMI-1028 | Use a third-party managed cloud service. | A third-party hosted service. |
| WMI-1042 | Publish reusable components to a third-party public catalog. | A third-party service; the component catalog is WMI-1041 and WMI-1043. |
| WMI-1044 | White-labelling under a commercial offering. | A third-party commercial offering. |
| WMI-1046 | Evaluate optional commercial onboarding/support offerings; enterprise licensing is source context, not a WeManageIt feature-paywall requirement. | A business decision, not a software feature. |
| WMI-1048 | Access a SOC 2 Type II report through a commercial offering. | A third-party compliance report. |
| WMI-1333 | The Valkey add-on page links to this view instead of keeping a separate status page. | The Valkey add-on, which this item links from, was retired. |
| WMI-1510 | Reuse of the CrowdSec plugin's connection when it is installed, and docs on when to use the plugin or the built-in module. | The CrowdSec plugin, whose connection this item reuses, was retired; CrowdSec is built in. |

## Retired IDs

These IDs duplicated another item and are tracked under it instead.

| Retired ID | Tracked as |
| --- | --- |
| GO-001 | GI-006 |
| GO-002 | GI-007, GI-008 |
| GO-003 | GI-009 |
| MS-PODMAN | WMI-0007 |
| WMI-0001–WMI-0006 | MS-001–MS-008 |
| WMI-0058 | WMI-0379, WMI-0381, WMI-0382, WMI-0383, WMI-0386 |
| WMI-0059 | WMI-0387, WMI-0388, WMI-0389, WMI-0390, WMI-0391, WMI-0392 |
| WMI-0060 | WMI-0393, WMI-0394, WMI-0395, WMI-0396, WMI-0397, WMI-0398, WMI-0399 |
| WMI-0061 | WMI-0305 |
| WMI-0062 | WMI-0306 |
| WMI-0068 | WMI-0069 |
| WMI-0070 | WMI-0067 |
| WMI-0072 | WMI-0071 |
| WMI-0107 | WMI-0100 |
| WMI-0147 | RS-001 |
| WMI-0148 | RS-001 |
| WMI-0149 | RS-002 |
| WMI-0150 | RS-004 |
| WMI-0151 | RS-004 |
| WMI-0152 | RS-005 |
| WMI-0153 | RS-005 |
| WMI-0154 | RS-006 |
| WMI-0155 | RS-007 |
| WMI-0156 | RS-010 |
| WMI-0157 | RS-010 |
| WMI-0201 | WMI-0071 |
| WMI-0212 | WMI-0273 |
| WMI-0218 | WMI-0082 |
| WMI-0279 | WMI-0196 |
| WMI-0280 | WMI-0197 |
| WMI-0312 | WMI-0063 |
| WMI-0313 | WMI-0464, WMI-0465, WMI-0479 |
| WMI-0314 | WMI-0007 |
| WMI-0326 | WMI-0321 |
| WMI-0338 | WMI-0187 |
| WMI-0353 | WMI-0443 |
| WMI-0354 | WMI-0042 |
| WMI-0355 | WMI-0042 |
| WMI-0360 | WMI-0046 |
| WMI-0364 | WMI-0040 |
| WMI-0378 | WMI-0619 |
| WMI-0416 | WMI-0398 |
| WMI-0418 | WMI-0063 |
| WMI-0419 | WMI-0066 |
| WMI-0420 | WMI-0421 |
| WMI-0423 | WMI-0069 |
| WMI-0424 | WMI-0074 |
| WMI-0427 | WMI-0076 |
| WMI-0428 | WMI-0077 |
| WMI-0429 | WMI-0066 |
| WMI-0437 | WMI-0384 |
| WMI-0438 | WMI-0440 |
| WMI-0442 | WMI-0443, WMI-0444 |
| WMI-0449 | [CONNECTIONS.md#kubernetes](CONNECTIONS.md#kubernetes) |
| WMI-0450 | WMI-0325 |
| WMI-0453 | WMI-0316 |
| WMI-0455 | [CONNECTIONS.md#kubernetes](CONNECTIONS.md#kubernetes) |
| WMI-0456 | [CONNECTIONS.md#kubernetes](CONNECTIONS.md#kubernetes) |
| WMI-0463 | [CONNECTIONS.md#kubernetes](CONNECTIONS.md#kubernetes) |
| WMI-0467 | WMI-0372 |
| WMI-0468 | WMI-0373 |
| WMI-0485 | WMI-0373 |
| WMI-0486 | WMI-0471 |
| WMI-0493 | [CONNECTIONS.md#kubernetes](CONNECTIONS.md#kubernetes) |
| WMI-0497 | WMI-0505 |
| WMI-0506 | WMI-0501 |
| WMI-0519 | WMI-0475 |
| WMI-0526 | WMI-0476 |
| WMI-0536 | WMI-0535 |
| WMI-0539 | WMI-0235, WMI-0544 |
| WMI-0546 | WMI-0495 |
| WMI-0548 | AU-001 |
| WMI-0549 | WMI-0232 |
| WMI-0550 | WMI-0232 |
| WMI-0551 | WMI-0545 |
| WMI-0552 | WMI-0495 |
| WMI-0553 | AU-001, AU-007 |
| WMI-0554 | WMI-0235 |
| WMI-0562 | WMI-0235 |
| WMI-0563 | WMI-0545 |
| WMI-0564 | WMI-0232 |
| WMI-0565 | WMI-0540 |
| WMI-0566 | WMI-0541 |
| WMI-0567 | WMI-0543 |
| WMI-0568 | WMI-0542 |
| WMI-0569 | WMI-0545 |
| WMI-0570 | WMI-0235, WMI-0544 |
| WMI-0571 | WMI-0544 |
| WMI-0573 | WMI-0227 |
| WMI-0577 | WMI-0317, WMI-0584, WMI-0620 |
| WMI-0578 | WMI-0317 |
| WMI-0579 | WMI-0621 |
| WMI-0580 | WMI-0300 |
| WMI-0581 | WMI-0584 |
| WMI-0582 | WMI-0317, WMI-0584, WMI-0620 |
| WMI-0583 | WMI-0584 |
| WMI-0585 | WMI-0584 |
| WMI-0586 | WMI-0584 |
| WMI-0589 | WMI-0440 |
| WMI-0590 | WMI-0235 |
| WMI-0591 | WMI-0584 |
| WMI-0596 | WMI-0496 |
| WMI-0597 | WMI-0496 |
| WMI-0598 | WMI-0496 |
| WMI-0605 | WMI-0600 |
| WMI-0609 | WMI-0320 |
| WMI-0610 | WMI-0321 |
| WMI-0611 | MS-001 |
| WMI-0612 | MS-006 |
| WMI-0613 | WMI-0321 |
| WMI-0614 | WMI-0621 |
| WMI-0615 | WMI-0620 |
| WMI-0616 | WMI-0626 |
| WMI-0617 | WMI-0619 |
| WMI-0618 | WMI-0623 |
| WMI-0622 | WMI-0623 |
| WMI-0624 | WMI-0619 |
| WMI-0625 | WMI-0620 |
| WMI-0627 | WMI-0626 |
| WMI-0629 | WMI-0447 |
| WMI-0630 | WMI-0445 |
| WMI-0631 | WMI-0446 |
| WMI-0632 | WMI-0479 |
| WMI-0633 | WMI-0599 |
| WMI-0635 | WMI-0317 |
| WMI-0636 | WMI-0300 |
| WMI-0638 | WMI-0584 |
| WMI-0639 | WMI-0621 |
| WMI-0640 | WMI-0317 |
| WMI-0644 | WMI-1056, WMI-1059 |
| WMI-0645 | WMI-1092 |
| WMI-0649 | WMI-0339 |
| WMI-0650 | WMI-0530, WMI-0531, WMI-0533 |
| WMI-0652 | WMI-0457 |
| WMI-0653 | WMI-0051 |
| WMI-0654 | WMI-1013 |
| WMI-0655 | WMI-0261 |
| WMI-0657 | WMI-0182 |
| WMI-0658 | WMI-0535 |
| WMI-0659 | WMI-0182 |
| WMI-0666 | WMI-0320, WMI-0321 |
| WMI-0667 | [README.md#quick-start](../README.md#quick-start) |
| WMI-0669 | WMI-0670, WMI-0671 |
| WMI-0673 | [README.md#quick-start](../README.md#quick-start) |
| WMI-0674 | WMI-1046 |
| WMI-0677 | [README.md](../README.md) |
| WMI-0683 | WMI-0303 |
| WMI-0704 | [ACTIONS.md](ACTIONS.md) |
| WMI-0706 | WMI-0179 |
| WMI-0718 | WMI-0717 |
| WMI-0763 | WMI-0170, WMI-0171 |
| WMI-0765 | WMI-0172 |
| WMI-0768 | WMI-0172 |
| WMI-0880 | WMI-0727 |
| WMI-0916 | WMI-0206 |
| WMI-0917 | WMI-0207 |
| WMI-0918 | WMI-0235 |
| WMI-0929 | WMI-0232, WMI-0235 |
| WMI-0931 | WMI-0238 |
| WMI-0932 | AU-002 |
| WMI-0933 | AU-005 |
| WMI-0934 | AU-002 |
| WMI-0969 | WMI-0270, WMI-0271 |
| WMI-0970 | WMI-0271 |
| WMI-0975 | WMI-0261, WMI-0263 |
| WMI-0979 | JE-002 |
| WMI-0981 | JE-005 |
| WMI-0983 | JE-009 |
| WMI-0985 | JE-009 |
| WMI-1001 | WMI-0186 |
| WMI-1002 | WMI-0772 |
| WMI-1005 | JE-004 |
| WMI-1006 | WMI-0160, WMI-0163 |
| WMI-1018 | WMI-0225 |
| WMI-1020 | WMI-0213 |
| WMI-1021 | WMI-0226, WMI-0227 |
| WMI-1023 | WMI-0575 |
| WMI-1027 | [README.md](../README.md) |
| WMI-1029 | [README.md#quick-start](../README.md#quick-start) |
| WMI-1030 | WMI-0670 |
| WMI-1033 | JE-001 |
| WMI-1040 | WMI-0287 |
| WMI-1045 | [README.md](../README.md) |
| WMI-1047 | WMI-1046 |
