# Feature checklist

Completed module checklists appear first. The remaining-features sections contain only unfinished implementation work; completed features are not repeated there. Canonical WMI IDs are preserved; retired duplicate IDs resolve through [checklist reconciliation](FEATURE-RECONCILIATION.md), so gaps are intentional. Deployment verification remains tracked separately and is not implied by implementation completion. Product names identify the source requirements, not upstream protocol compatibility.

Implementation details and completed scope are documented in [README](../README.md), [Jobs & Executions](JOBS.md), [Container deployments](CONTAINERS.md), [Git integration](GIT.md), [Agent setup](AGENT-SETUP.md), [Authentication](AUTHENTICATION.md), [Procedures](PROCEDURES.md), [Host management](HOSTS.md), and [Monitoring](MONITORING.md). Git history retains the original comprehensive checklist.

## Graphite evolution — implementation complete

Implemented on 2026-10-12. See [Graphite evolution implementation](design/graphite-evolution/IMPLEMENTATION.md), [Server backup policies](BACKUP-POLICIES.md), [Proxmox Backup Server](PBS.md), [Actions](ACTIONS.md), [Delivery](DELIVERY.md) and [Authentication](AUTHENTICATION.md). These items deliver the approved Graphite evolution design and the backend contracts behind it. Live acceptance of the PBS connector is tracked by PBS-LIVE; that of identity providers by IAM-LIVE.

- [x] WMI-1190 — Attention queue across alerts, approvals, actionable vulnerabilities, failed executions and expiring certificates (`GET /api/attention`), naming unreadable sources, with the operations overview built on it.
- [x] WMI-1191 — Linkable server, stack and container workspaces that keep the list underneath, with stack source and ownership (`/api/stacks/{id}/source`) and container runtime summaries.
- [x] WMI-1192 — Kubernetes cluster, namespace, workload, pod and container hierarchy with read-only endpoints, pod logs and controller ownership.
- [x] WMI-1193 — Recovery points per destination copy, with freshness, integrity check and restore test kept distinct, and the full-page policy editor with review.
- [x] WMI-1194 — Snapshot holds with reason and expiry, retention that dry-runs on the agent and skips rather than guesses, and a retention preview.
- [x] WMI-1195 — Repository replication with `restic copy` as a maintenance action and a Procedure step.
- [x] WMI-1196 — Read-only Proxmox Backup Server connector with a pinned fingerprint: datastores, usage, garbage collection, namespaces, snapshots, and verify, prune and sync jobs.
- [x] WMI-1197 — Contextual vulnerability links: server, stack and container pages open the canonical findings filtered by image.
- [x] WMI-1198 — Action editor with a test-inputs panel and a run panel; a fixed language per saved Action with copies in another language; and a supported-language matrix with test evidence (`/api/actions/languages`).
- [x] WMI-1199 — Promotion review that separates request, approval and application, reports partial applies and the lack of automatic rollback, and gates Flows with steps mocked in tests.
- [x] WMI-1200 — Instance role mappings from exact provider group identifiers (OIDC claim, directory attribute), with explicit administrator grants, role-source ownership, last-administrator protection, simulation and on-demand apply. A subset of WMI-1148–1151.
- [x] WMI-1201 — Identity & access user detail explaining a role's source, identities and groups, workspaces, credentials and denied operations; manual role changes; and session listing and revocation. A subset of WMI-1152, WMI-1153 and WMI-1159.

## Pangolin integration — implementation complete

Implemented on 2026-10-12. See [Pangolin integration](PANGOLIN.md). Pangolin owns routing, tunnels and network access policies; WeManageIt connects through the Integration API and orchestrates workloads, backup/recovery and vulnerability workflows through its existing agents, inventory, secrets, Jobs & Executions, Procedures, GitOps, permissions, alerts and audit history. Tested against a stand-in that enforces Pangolin 1.24.0's published API contract; live verification is tracked by PANGOLIN-LIVE.

### Phase 1 — connection, inventory and exposure

- [x] WMI-1130 — Add Settings → Integrations → Pangolin connections with API endpoint, organization, encrypted credential reference, read-only connection test and least-privilege organization-scoped permissions; require separate explicit configuration for server-wide operations and redact credentials from logs and exports.
- [x] WMI-1131 — Implement a versioned Pangolin Integration API adapter with compatibility checks, permission/capability discovery, actionable unsupported-operation errors, bounded retries and safe recovery from partial operations; distinguish Community, Enterprise and Cloud capabilities without assuming feature parity.
- [x] WMI-1132 — Import sites, public/private resources, targets, domains, access configuration and available health state; persist stable external identifiers and explicit links to WeManageIt environments, hosts, containers and Compose services. Show ambiguous/unmapped targets and evidence freshness instead of guessing ownership.
- [x] WMI-1133 — Add Networking & access to workload details, showing linked Pangolin domains, sites, targets, public/private exposure, authentication requirements, health and an Open in Pangolin link; apply existing resource permissions and retain the workload as the canonical inventory record.
- [x] WMI-1134 — Feed Pangolin exposure evidence into WMI-1115–1116 prioritization and reporting, correlated with exact running artifacts. Account for alternate published ports and ingress paths; stale, unknown or incomplete routing evidence must not imply isolation. Clearly identify public TCP/UDP resources as lacking Pangolin authentication.

### Phase 2 — publishing, site lifecycle and GitOps

- [x] WMI-1135 — Publish an existing container or Compose service through Pangolin by selecting a site, target port/protocol, domain and supported access policy; provide a reviewed change plan, detect conflicts, validate target reachability and report partial provisioning failures through existing jobs. Make repeated applies idempotent and restrict cleanup to explicitly managed objects.
- [x] WMI-1136 — Associate environments with existing or newly provisioned Pangolin sites and deploy, monitor, rotate credentials and update supported site connectors through existing agents/deployments and secret storage. Support adoption of existing connectors without replacing their configuration or exposing additional resources by default.
- [x] WMI-1137 — Integrate Pangolin YAML blueprints and Compose container-label definitions with existing GitOps and Resource Sync workflows. Assign one configuration owner per managed object (WeManageIt/API or Git/blueprint), use stable identifiers, preview changes and detect drift; prevent competing reconcilers and route edits to the owning source.
- [x] WMI-1138 — Add Pangolin-specific Procedure operations for target and access-policy changes with supported health checks, maintenance windows, approval rules and rollback records. Gate traffic switching on verified readiness; do not treat an initially unknown target as healthy or a successful probe as proof of stateful failover safety.
- [x] WMI-1139 — Document and test protecting WeManageIt behind Pangolin, including external URLs, OIDC callbacks, WebSocket terminals/job streams and authenticated API/CLI access. Support a shared external OIDC provider where the Pangolin edition permits it; retain WeManageIt authorization and never infer administrator rights from proxy authentication or untrusted headers. Cross-system role mapping and grant ownership are tracked at WMI-1163–1167.

### Phase 3 — remediation, recovery and operational evidence

- [x] WMI-1140 — Extend WMI-1121–1123 with reviewed Pangolin access restrictions during remediation, including scope, expiry, prior policy, residual risk and restoration conditions. Coordinate restrictions with WMI-1137 configuration ownership so reconciliation cannot silently undo containment; record mitigated rather than fixed until exact-artifact rescanning and workload checks succeed.
- [x] WMI-1141 — Extend backup/restore Procedures to recover an application to an alternate host/site, verify application data and readiness, then update its Pangolin targets with explicit rollback conditions. Preserve domain/access intent, record old/new mappings and backup IDs, and prevent premature exposure of isolated restore drills; reuse WMI-1053, WMI-1086 and WMI-1121–1123.
- [x] WMI-1142 — Add a self-hosted Pangolin protection recipe using WMI-1049–1053 and WMI-1086: consistent database backups, required configuration/secrets/certificate state, version-aware restoration and backup-gated updates of Pangolin and associated components. Treat API inventory exports as configuration evidence, not complete disaster-recovery backups; retain a tested administrative recovery path when Pangolin or its tunnels are unavailable.
- [x] WMI-1143 — Correlate Pangolin site/target health and supported access/admin events with existing monitoring, alerts and audit history. Use authenticated event ingestion where supported and permitted polling otherwise; detect duplicates, gaps and stale data, respect retention/redaction and expose edition limitations. Do not assume event streaming backfills historical logs or create a separate notification system.
- [x] WMI-1144 — Add connector contract and workflow tests for supported API versions, denied permissions, capability differences, identity mappings, repeated applies, partial failures, stale exposure, configuration-owner conflicts, containment expiry and recovery rollback; reuse existing backup/CVE fixtures and job/security test infrastructure.

Sources: [Integration API](https://docs.pangolin.net/manage/integration-api), [common API routes](https://docs.pangolin.net/manage/common-api-routes), [blueprints and container labels](https://docs.pangolin.net/manage/blueprints), [resource types](https://docs.pangolin.net/manage/resources/understanding-resources), [site connectors](https://docs.pangolin.net/manage/sites/install-newt), [health checks and failover](https://docs.pangolin.net/manage/resources/public/healthchecks-failover), [event streaming](https://docs.pangolin.net/manage/analytics/streaming), [OIDC](https://docs.pangolin.net/manage/identity-providers/openid-connect), [Cloud and self-hosted editions](https://docs.pangolin.net/about/pangolin-cloud-vs-self-hosted).

## Backup and recovery — implementation complete

Implemented on 2026-10-11. See [Server backup policies](BACKUP-POLICIES.md), [Backup administration](BACKUP-ADMINISTRATION.md), [Disaster recovery](DISASTER-RECOVERY.md), [Kubernetes protection](KUBERNETES-PROTECTION.md), [Notification recipes](NOTIFICATION-RECIPES.md) and [Upgrades](UPGRADES.md). Derived from Arkeep commit [`e00713f`](https://github.com/arkeep-io/arkeep/tree/e00713feb7b636f2110282196937b8c835d09670) (see [source coverage and reconciliation](FEATURE-RECONCILIATION.md)). Backups go to local, S3-compatible, SFTP, REST-server and rclone repositories, with tested connections, shared-value credentials, imports, append-only protection and authorized host mounts. Retention, integrity checks, reviewed restores, restore tests and recovery validation run as executions serialized per repository, with a reconciled snapshot catalog, browsing, ticketed downloads and a dashboard. Coverage, host and Proxmox inventory, pending updates and backup gates guard image, OS package and Proxmox guest updates with rollback. Bandwidth limits, rotating repository keys, Proxmox vzdump and Kubernetes CSI snapshot protection, backup alerts, a notification inbox, retried deliveries, Healthchecks.io pings, password reset by email, readiness probes, separate run retention, an installable app, agent packages for more platforms, version and update display, optional telemetry, a Helm chart and CLI commands, MFA QR codes and resets, and display names complete the category. Live acceptance is tracked by BK-LIVE, BACKUP-POLICY-LIVE, PROXMOX-LIVE, K8S-PROTECT-LIVE, HOSTPKG-LIVE, IMGUP-LIVE, NOTIFY-LIVE, AGENT-PLATFORM-LIVE and HELM-LIVE.

### Repository destinations and credentials

- [x] WMI-1056 — Back up to S3-compatible repositories, covering AWS S3, MinIO, Backblaze B2 and Cloudflare R2 with endpoint, bucket, prefix and credential configuration.
- [x] WMI-1057 — Back up to SFTP repositories with password or SSH private-key authentication and a bundled client. WeManageIt must additionally verify host keys; upstream currently documents missing host-key verification.
- [x] WMI-1058 — Support authenticated Restic REST-server repositories, including append-only destination behavior.
- [x] WMI-1059 — Support Rclone destinations and their backend configuration, including Google Drive, OneDrive and Azure Blob, without making each provider a separate scheduler or policy engine.
- [x] WMI-1060 — Create/edit/disable repository destinations; test connectivity and distinguish an uninitialized repository from an existing repository that needs its password before accepting a policy.
- [x] WMI-1061 — Store repository passwords and backend credentials using the existing encrypted, write-only secret infrastructure; preserve credentials when editing masked fields and validate reuse of shared repositories.
- [x] WMI-1062 — Import existing Restic repositories and historical snapshots without requiring their original policy or agent; retain imported provenance and repository-access credentials.
- [x] WMI-1063 — Display deduplicated repository size, last measurement, attached-policy count and active maintenance job for each destination.
- [x] WMI-1064 — Recognize append-only/WORM/object-lock destinations and prevent incompatible forget/prune operations; this capability flag does not itself provision provider immutability policies.
- [x] WMI-1065 — Translate native host paths through explicitly authorized Docker-agent mounts, including Windows drive mappings; detect read-only mounts and unavailable host paths before writes.

### Backup execution and snapshot lifecycle

- [x] WMI-1066 — Add backup, retention, integrity-check and restore execution handlers, exposing per-destination and per-command-source results, snapshot IDs, sizes and actionable failures through existing live job logs/cancellation.
- [x] WMI-1067 — Serialize jobs sharing a backup repository, expose waiting/busy reasons and configurable queue deadlines, and safely revalidate policy/destination changes before dispatch.
- [x] WMI-1068 — Add explicit opt-in interrupted-backup recovery on agent reconnection, bounded retry attempts and terminal failure reporting; do not change the existing no-replay rule for deployment or restore jobs.
- [x] WMI-1069 — Reconcile the snapshot catalog after backups and retention, and support manual/per-destination or periodic all-enabled-destination synchronization; import external snapshots and remove stale catalog records without mutating repository contents.
- [x] WMI-1070 — List/filter/paginate snapshots by policy, destination, agent, time and import status; expose snapshot paths, tags, source host, size and originating execution.
- [x] WMI-1071 — Remove a snapshot catalog record with explicit confirmation and audit, clearly distinguishing catalog removal from physical repository deletion/pruning (WMI-0293).
- [x] WMI-1072 — Retain recoverable snapshot history after deleting a policy, agent or destination; request replacement credentials and another authorized agent when required.
- [x] WMI-1073 — Add backup dashboard totals, success/failure trends, transferred-size history, recent jobs and drill-down links alongside existing infrastructure status.

### Integrity, browsing and recovery

- [x] WMI-1074 — Run repository integrity checks manually or on independent destination schedules, with metadata-only, sampled-data and full-data modes; record the last result, affected packs and repair guidance.
- [x] WMI-1075 — Browse snapshot directories and metadata through an online agent with access to the repository, including an alternate agent when the original host is lost.
- [x] WMI-1076 — Stream individual files and ZIP directory downloads through Core without staging full copies; authorize short-lived single-use download tickets and enforce snapshot path boundaries.
- [x] WMI-1077 — Restore a complete snapshot or selected files/directories to the original location or an explicitly chosen target, on the original or a replacement agent, using reviewed restore jobs.
- [x] WMI-1078 — Guard in-place Docker volume restores against running containers and read-only mounts; identify every skipped source and partial result, and document the stop/restore/restart workflow.
- [x] WMI-1079 — Provide restore-test workflows using isolated target paths with cleanup and recorded outcomes. Arkeep advertises restore tests; WeManageIt acceptance must prove recovered data is readable rather than treating a restore exit code as sufficient.
- [x] WMI-1080 — WMI-extension: validate application-level recovery with database import/startup checks, file integrity/metadata checks and measured recovery time; retain evidence tied to the exact snapshot.

### Coverage and safe change orchestration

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
- [x] WMI-1092 — WMI-extension informed by Arkeep recovery guidance: provide a tested full-Core disaster-recovery runbook covering PostgreSQL, data/master.key, CA material, credentials, agent reattachment and independent repository recovery, including lost-host/lost-Core drills.
- [x] WMI-1093 — WMI-extension: support consistent Proxmox VM/LXC backups and restores, including native backup/snapshot integration and verification; upstream currently lists VM/LXC inventory and updates as roadmap items, not a shipped VM-backup feature.
- [x] WMI-1094 — WMI-extension: support Kubernetes workload/PVC and application-aware database recovery with explicit consistency guarantees, namespace/cluster mapping and isolated restore drills; ordinary file copies of live databases are not verified application backups.

### Notifications, operations and platform gaps

Use existing alert-channel items WMI-0213–0217 and WMI-0220–0225, auditing WMI-0226–0227, Prometheus WMI-1013 and deployment WMI-0670–0672; do not add a second copy of those features here.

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
- [x] WMI-1107 — Publish backup administration and recovery documentation covering binary/systemd, Docker/Compose and Helm deployments; expose the same operations through the existing API/CLI instead of copying Arkeep's wire protocol.
- [x] WMI-1108 — Add backup-specific unit/integration/browser coverage for encrypted repositories, partial multi-destination failures, retention isolation, locks, cancellation, disconnection recovery, tampered/corrupt data and authorized restores; run real-storage/platform acceptance separately.

### Account administration gaps

- [x] WMI-1128 — Add QR-code enrollment and administrator MFA-reset controls to the existing TOTP/recovery-code UI, with recent-authentication checks, session revocation and audit; underlying TOTP and CLI reset already exist.
- [x] WMI-1129 — Let users edit a profile display name independently of their immutable login identity; retain existing password-change and identity-provider boundaries.

## Event and message triggers — implementation complete

Implemented on 2026-10-11. See [Triggers](TRIGGERS.md). Triggers are workspace items that start an Action or Flow for each event, with the event as one argument or as the arguments. Email arrives through Core's own SMTP receiver (addresses with the trigger's token) or IMAP polling; WebSocket messages, PostgreSQL logical replication (pgoutput, with the trigger's own slot), MQTT, Kafka consumer groups, NATS, AMQP 0-9-1, SQS (signed with Signature Version 4), Google Pub/Sub, Nextcloud activity and Google Drive and Calendar changes are consumed by supervised listeners that restart with backoff, and Azure Event Grid pushes to an endpoint with its validation handshake. Acknowledging sources acknowledge only once a run is queued. Status, last error and event counts show in the UI, `wmi triggers list` and the API. Live acceptance is tracked by OPS-LIVE.

- [x] WMI-0785 — Trigger execution from incoming email.
- [x] WMI-0786 — Trigger execution from WebSocket messages.
- [x] WMI-0787 — React to PostgreSQL inserts, updates and deletes through logical replication.
- [x] WMI-0788 — Self-hosted: consume MQTT messages.
- [x] WMI-0789 — EE: consume Kafka messages.
- [x] WMI-0790 — EE: consume NATS messages.
- [x] WMI-0791 — EE: consume AWS SQS messages.
- [x] WMI-0792 — EE: consume Google Cloud Pub/Sub messages.
- [x] WMI-0793 — EE: react to Azure Event Grid events.
- [x] WMI-0794 — Self-hosted: consume AMQP 0-9-1 / RabbitMQ messages.
- [x] WMI-0795 — Use native Nextcloud event integrations.
- [x] WMI-0796 — Use native Google Drive and Google Calendar event integrations.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/triggers); [Edition comparison](https://www.windmill.dev/pricing); [Windmill documentation 3](https://www.windmill.dev/docs/triggers/amqp_triggers).

## Versioning, Git sync and environment promotion — implementation complete

Implemented on 2026-10-11. See [Delivery](DELIVERY.md). Every deployment of an Action, Flow, App, route, Schedule or Trigger, and every change of a shared variable, keeps a version with its message, compared as YAML and redeployable. Workspace definitions have one file format (items referenced by name, secrets by name only), committed to Git on deployment through Git plumbing and deployed from Git by polling or webhook, with prune. Forks copy a workspace with activations off and show three-way changes with conflicts. Promotions between workspaces or to other instances snapshot items with their dependencies, compare with the target, need approvals and tests, refuse drift and apply as a chosen administrator. Git accounts can be GitHub App installations or managed GitLab project access tokens. Live acceptance is tracked by OPS-LIVE.

- [x] WMI-0942 — Retain deployment versions and messages.
- [x] WMI-0943 — Inspect differences between versions.
- [x] WMI-0944 — Redeploy an earlier version.
- [x] WMI-0945 — Track resource value changes with version history.
- [x] WMI-0946 — Extend Git synchronization to scripts, flows, apps and other workspace definitions beyond implemented repositories/Compose/container Resource Syncs.
- [x] WMI-0947 — Commit deployed changes back to Git.
- [x] WMI-0948 — Extend polling and webhook deployment to those additional workspace definitions; Docker/Compose GitOps is implemented.
- [x] WMI-0949 — Self-hosted: fork workspaces for isolated development.
- [x] WMI-0950 — Review and merge changes from workspace forks.
- [x] WMI-0951 — EE: promote selected items through staging and production in the UI.
- [x] WMI-0952 — EE: promote across Windmill instances.
- [x] WMI-0953 — EE: select the execution identity when promoting across workspaces.
- [x] WMI-0954 — EE: integrate through a GitHub App.
- [x] WMI-0955 — EE: use managed GitLab project access tokens.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/advanced/git_sync); [Windmill documentation 2](https://www.windmill.dev/docs/core_concepts/versioning); [Windmill documentation 3](https://www.windmill.dev/docs/advanced/workspace_forks); [Windmill documentation 4](https://www.windmill.dev/docs/core_concepts/staging_prod).

## Deployment governance and CI — implementation complete

Implemented on 2026-10-11. See [Delivery](DELIVERY.md#protection-and-rules). Test Actions associated with items (by a `wmi:test` comment or the API) run after each deployment, and their results gate promotions by content hash. A development workspace pairs with its production one; protected workspaces refuse direct changes, which arrive only by promotion or Git, and rulesets require approvals and passing tests, and forbid forks, apps open to anyone and public run links. Bypass users and workspace groups may skip them, audited.

- [x] WMI-0956 — Associate CI test scripts with deployed items.
- [x] WMI-0957 — Automatically trigger CI checks on deployment.
- [x] WMI-0958 — Inspect CI results before promotion.
- [x] WMI-0959 — Self-hosted: pair a development workspace with production.
- [x] WMI-0960 — Protect app/script/flow production deployments from direct changes; Docker/Compose Git-only protection is implemented.
- [x] WMI-0961 — EE: apply deployment protection rulesets.
- [x] WMI-0962 — Review deployment changes before approving promotion.
- [x] WMI-0963 — EE: restrict workspace forking.
- [x] WMI-0964 — EE: restrict anonymous and guest app publication.
- [x] WMI-0965 — EE: restrict public sharing of run links.
- [x] WMI-0966 — EE: allow designated users or groups to bypass protection rules.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/core_concepts/protection_rulesets); [Windmill documentation 2](https://www.windmill.dev/docs/advanced/ci_tests); [Windmill documentation 3](https://www.windmill.dev/docs/advanced/dev_workspaces).

## CLI, local development, API and MCP — implementation complete

Implemented on 2026-10-11. See [CLI](CLI.md), [Delivery](DELIVERY.md#local-development), [Client libraries](CLIENTS.md) and [MCP](MCP.md). `wmi` gained flows, schedules, routes and triggers commands, `sync pull|push|diff` of definitions with environment-specific variable files, `lint` (offline with file and line, or against Core), `init` (editor schemas and Deno types), `versions` and `promote`. A Python client is generated from the API catalog with the TypeScript and Rust ones, a VS Code extension validates, pulls, deploys and runs Actions, and `/api/mcp` serves Actions and Flows as MCP tools with tools to develop and manage items.

- [x] WMI-0967 — Extend wmi item-management commands to future scripts/flows/apps rather than introducing another CLI.
- [x] WMI-0968 — Pull and push workspace definitions.
- [x] WMI-0971 — Validate Windmill YAML with CLI linting.
- [x] WMI-0972 — Manage environment-specific resource and variable definitions.
- [x] WMI-0973 — Develop scripts locally with editor tooling.
- [x] WMI-0974 — Use the Windmill VS Code extension.
- [x] WMI-0976 — Add an official Python client; TypeScript and Rust clients already exist at WMI-0281–0282.
- [x] WMI-0977 — Expose scripts and flows to external AI clients through MCP.
- [x] WMI-0978 — Use MCP to develop and manage workspace items from compatible AI tools.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/advanced/cli); [Windmill documentation 2](https://www.windmill.dev/docs/advanced/local_development); [Windmill documentation 3](https://www.windmill.dev/docs/core_concepts/mcp).

## Job execution and runtime controls — implementation complete

Implemented on 2026-10-11. See [Jobs & Executions](JOBS.md#run-history) and [Workers](WORKERS.md#queue-controls). Action runs keep inspectable inputs (secrets hidden) and structured results; scripts report progress with WMI_PROGRESS lines. Actions and Flow steps route to tagged worker groups and carry priorities; Actions debounce waiting runs. Flow runs restart from a chosen top-level step with the run's or the latest version, and steps can delete their arguments, output and result once used.

- [x] WMI-0980 — Persist structured script/flow results and expose safe input inspection beyond existing encrypted job snapshots, state and logs.
- [x] WMI-0982 — Route scripts, flows and steps to tagged worker queues.
- [x] WMI-0984 — Expose structured application-defined progress events beyond existing streamed execution logs.
- [x] WMI-0986 — EE: debounce redundant pending jobs.
- [x] WMI-0987 — Self-hosted EE: prioritize workflow steps.
- [x] WMI-0988 — EE: restart deployed flows from selected nodes and versions.
- [x] WMI-0989 — EE: delete selected step arguments, logs and results after use.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/core_concepts/jobs); [Windmill documentation 2](https://www.windmill.dev/docs/flows/flow_editor); [Windmill documentation 3](https://www.windmill.dev/docs/core_concepts/worker_groups).

## Workers, scaling and remote execution — implementation complete

Implemented on 2026-10-11. See [Workers](WORKERS.md). Worker groups of `wmi-worker` processes connect out to Core over HTTPS with a group token, claim work by tag (or for one dedicated Action), run Deno and container-runtime Actions natively on Linux, macOS and Windows, stream output, honour cancellation and report peak memory. Groups have initialization and periodic scripts, events, and autoscaling through an Action; lost workers fail their runs as interrupted. The SSH runtime runs scripts on configured hosts with pinned host keys. Live acceptance is tracked by OPS-LIVE.

- [x] WMI-0990 — Scale execution horizontally with additional workers.
- [x] WMI-0991 — Separate worker pools by workload and available hardware.
- [x] WMI-0992 — Route jobs to GPU or high-memory machines.
- [x] WMI-0993 — Customize worker images with required binaries.
- [x] WMI-0994 — EE: manage worker groups and tags through the UI.
- [x] WMI-0995 — EE: configure worker initialization and periodic scripts.
- [x] WMI-0996 — EE: dedicate workers to specific scripts for higher throughput.
- [x] WMI-0997 — Self-hosted EE: automatically scale workers.
- [x] WMI-0998 — EE: use agent workers for remote execution.
- [x] WMI-0999 — Self-hosted EE: run native Windows workers.
- [x] WMI-1000 — EE: execute scripts through configured SSH hosts.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/core_concepts/worker_groups); [Windmill documentation 2](https://www.windmill.dev/docs/advanced/scaling); [Windmill documentation 3](https://www.windmill.dev/docs/misc/windows_workers); [Windmill documentation 4](https://www.windmill.dev/docs/advanced/ssh_execution).

## Run history and operational visibility — implementation complete

Implemented on 2026-10-11. See [Jobs & Executions](JOBS.md#run-history) and [Workers](WORKERS.md#service-logs). Run history filters by kind, resource, tag, person, resolution and time range and searches runs' output; executions show duration, peak memory, inputs and results, can be marked resolved and shared by expiring public links. Core's and workers' service logs are searchable in the UI with their own retention, and run history has a configurable retention.

- [x] WMI-1003 — Add runnable and date-range history filters beyond the existing status/type filters.
- [x] WMI-1004 — Inspect structured inputs/results for future workflow runtimes; existing executions already show output and failures.
- [x] WMI-1007 — Measure per-run peak memory usage alongside existing job duration.
- [x] WMI-1008 — Mark failed runs as resolved.
- [x] WMI-1009 — Inspect server and worker service logs in the UI.
- [x] WMI-1010 — EE: search job and service-log content.
- [x] WMI-1011 — Configure run-history retention without upstream edition limits; severity-based log retention is WMI-1102.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/core_concepts/monitor_past_and_future_runs); [Windmill documentation 2](https://www.windmill.dev/docs/core_concepts/service_logs); [Windmill documentation 3](https://www.windmill.dev/docs/misc/full_text_search).

## Full-code internal applications — implementation complete

Implemented on 2026-10-11. See [Apps](APPS.md). Apps are workspace items with React, Svelte or plain TypeScript frontends, scaffolded from templates in the browser or with wmi apps new, edited in the browser with Monaco, or developed locally with wmi apps dev (hot reload, local backends run on Core, generated wmi.d.ts). Core builds them with esbuild (npm packages installed by Deno, Svelte compiled with the app's own compiler) and serves deployed single-page apps at custom paths under /apps. Backends in backend/ run as Actions on the workers, called through generated typed functions of the wmi module, with an execution policy (publisher or viewer); permitted tables allow chosen operations and columns over PostgreSQL and MySQL connections. Apps run in a sandboxed frame with an opaque origin, so their code never holds the viewer's session; anonymous publishing needs an administrator's setting. Live acceptance is tracked by APP-LIVE.

- [x] WMI-0797 — Build custom React frontends.
- [x] WMI-0798 — Build custom Svelte frontends.
- [x] WMI-0799 — Scaffold apps in the browser or CLI.
- [x] WMI-0800 — Edit app source in the browser.
- [x] WMI-0801 — Develop locally with hot reload.
- [x] WMI-0802 — Run app backend scripts on Windmill workers.
- [x] WMI-0803 — Call backends through generated typed frontend functions.
- [x] WMI-0804 — Bundle and serve deployed single-page applications.
- [x] WMI-0805 — Configure application execution policies.
- [x] WMI-0806 — Query permitted data tables from applications.
- [x] WMI-0807 — Configure custom application paths.
- [x] WMI-0808 — Publish applications with anonymous access when enabled.
- [x] WMI-0809 — Isolate browser-side app code from the viewer's Windmill session.
- [x] WMI-0810 — Style applications with custom CSS and frontend libraries.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/full_code_apps); [Windmill documentation 2](https://www.windmill.dev/docs/getting_started/full_code_apps_quickstart).

## Approvals and human interaction — implementation complete

Implemented on 2026-10-11. See [Approvals](APPROVALS.md). Durable workflows wait with approval() and Flows with approval steps (OpenFlow suspend), holding no worker: a waiting Flow ends its execution and resumes on a new one, reusing finished steps. Approvals have Markdown descriptions and forms checked on response, wait up to 30 days, and can require sign-in, forbid self-approval and limit responses to workspace groups (new in workspace settings). People answer in the Approvals inbox, inline in run views or on the approval page; other systems use HMAC resume and cancel links known before the run waits. Responses pass into later steps and calls. Live acceptance is tracked by TRG-LIVE.

- [x] WMI-0755 — Pause workflows until an external approval or resume event.
- [x] WMI-0756 — Resume or cancel waiting workflow execution.
- [x] WMI-0757 — Pass approval responses into subsequent steps.
- [x] WMI-0758 — EE: collect structured data with approval forms.
- [x] WMI-0759 — EE: display interactive prompts during execution.
- [x] WMI-0760 — EE: require approvers to authenticate.
- [x] WMI-0761 — EE: disallow self-approval.
- [x] WMI-0762 — EE: restrict approvals to specified groups.

Sources: [Windmill documentation](https://www.windmill.dev/docs/flows/flow_approval).

## Schedules and polling — implementation complete

Implemented on 2026-10-11. See [Schedules](SCHEDULES.md). Schedules run Actions as well as Procedures and Flows, with a visual frequency builder, one-time runs, arguments per Schedule and a primary Schedule per item listed on its page. A check Action skips occurrences or polls for new items with kept state, error and recovery handlers run after failures and the following success, and a timeline shows past and upcoming runs together. Live acceptance is tracked by TRG-LIVE.

- [x] WMI-0764 — Build schedules through a simplified visual interface.
- [x] WMI-0766 — Configure primary and additional schedules for a runnable.
- [x] WMI-0767 — Set distinct arguments for each schedule.
- [x] WMI-0769 — Queue one-time execution for a future date.
- [x] WMI-0770 — Poll external systems with scheduled trigger scripts.
- [x] WMI-0771 — Use validation scripts to dynamically skip scheduled runs.
- [x] WMI-0772 — Display a unified future-run timeline alongside existing past execution history.
- [x] WMI-0773 — EE: invoke schedule error handlers.
- [x] WMI-0774 — Invoke recovery handlers after scheduled failures recover.

Sources: [Windmill documentation](https://www.windmill.dev/docs/core_concepts/scheduling).

## Webhooks, HTTP APIs and streaming — implementation complete

Implemented on 2026-10-11. See [HTTP routes](HTTP-ROUTES.md). HTTP routes give Actions and Flows custom methods and paths under /r, answering asynchronously, synchronously (optionally with a raw response) or as server-sent event streams, with path parameters, request mapping, preprocessors, and authentication by scoped webhook tokens, HMAC signatures or signed-in users; static routes serve sandboxed files. Each Action and Flow has a webhook endpoint with input checks, and any execution or Flow run streams its output, structured WMI_EVENT events (tokens, tool calls) and step progress. Live acceptance is tracked by TRG-LIVE.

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

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/core_concepts/webhooks); [Windmill documentation 2](https://www.windmill.dev/docs/triggers/http_routing); [Windmill documentation 3](https://www.windmill.dev/docs/core_concepts/streaming).

## Durable workflows as code — implementation complete

Implemented on 2026-10-10. See [Durable workflows](ACTIONS.md#durable-workflows). An Action becomes a durable workflow when its TypeScript (Deno, Bun or Node.js) or Python script imports the workflow helpers. Workflows run tasks of their own script, other Actions and Flows, in turn or in parallel, record steps and sleep for up to 30 days. Each resume replays main from recorded results, and a replay that changes its calls fails. Replays and calls are ordinary executions; between them a run holds no worker. The Actions page lists workflow runs and shows each as a live diagram of its calls, with results, executions and cancellation. Live acceptance is tracked by WFC-LIVE.

- [x] WMI-0747 — Author orchestration in TypeScript.
- [x] WMI-0748 — Author orchestration in Python.
- [x] WMI-0749 — Use checkpoint/replay orchestration for durable execution.
- [x] WMI-0750 — Call scripts and workflows from code-defined orchestration.
- [x] WMI-0751 — Compose parallel work from code.
- [x] WMI-0752 — Inspect code-defined workflow execution through Windmill runs.
- [x] WMI-0753 — Generate a live workflow diagram from orchestration code.
- [x] WMI-0754 — Suspend durable sleeps and waits without occupying a worker.

Sources: [Windmill documentation](https://www.windmill.dev/docs/core_concepts/workflows_as_code).

## Visual workflow orchestration — implementation complete

Implemented on 2026-10-10. See [FLOWS.md](FLOWS.md). Flows are a new workspace item: graphs of steps in any Action runtime, Actions and subflows, with for and while loops, conditional and parallel branches, inputs from expressions over earlier results, retries, timeouts, caching, sleeps, mocks in test runs, early return, failure handlers and stop conditions. The editor inserts, groups, collapses, duplicates, moves and deletes steps, adds Markdown notes and expands subflows. Definitions use the OpenFlow format and export and import as JSON or YAML. Each run is one coordinating execution with its steps as child executions, and Schedules and webhooks can start Flows. Live acceptance is tracked by FLOW-LIVE.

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
- [x] WMI-0744 — Group and collapse related steps.
- [x] WMI-0745 — Move, duplicate and delete multiple selected nodes.
- [x] WMI-0746 — Represent workflows in the serializable OpenFlow format.

Sources: [Windmill documentation](https://www.windmill.dev/docs/flows/flow_editor).

## Dependencies and shared code — implementation complete

Implemented on 2026-10-10. See [ACTIONS.md](ACTIONS.md#dependencies). Actions install the packages their scripts import, read per ecosystem (pip, npm, Bun, Composer, Bundler, Go modules, Cargo, NuGet, PowerShell Gallery, CRAN, Ansible Galaxy and Deno's npm imports) or declared in a requirements block. Requirements resolve to the installer's own lockfile on deploy and install into per-server cache volumes, shared between servers through S3. Workspaces share dependency sets, scripts import other Actions as modules, and codebases deploy with Actions. Live acceptance is tracked by DEP-LIVE.

- [x] WMI-0716 — Extend automatic dependency resolution beyond existing Deno/npm/jsr imports to the additional supported runtimes.
- [x] WMI-0717 — Generate dependency lockfiles with pinned versions for reproducible deployed scripts.
- [x] WMI-0719 — Add dependency caching for new worker runtimes; Core already caches Deno imports.
- [x] WMI-0720 — Manage shared dependency definitions at workspace level.
- [x] WMI-0721 — Import common logic from other workspace scripts.
- [x] WMI-0722 — Generate metadata and lockfiles during local development.
- [x] WMI-0723 — EE: install dependencies from private package registries.
- [x] WMI-0724 — EE: distribute dependency caches through S3.
- [x] WMI-0725 — EE: deploy bundled codebases.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/advanced/imports); [Windmill documentation 2](https://www.windmill.dev/docs/core_concepts/workspace_dependencies); [Windmill documentation 3](https://www.windmill.dev/docs/advanced/sharing_common_logic).

## Script editor, input forms and results — implementation complete

Implemented on 2026-10-10. See [ACTIONS.md](ACTIONS.md#inputs-and-main-functions). Actions read their inputs from the script's `main` function, or from a PowerShell param block, Bash positional variables, a Nushell `def main` or SQL comments. The inputs become a JSON Schema that generates the run, test and Procedure forms, with customizations that survive signature changes. Each Action has one shared draft that can be tested, compared with any version and deployed with a message. Results are shown as tables, sandboxed HTML, Markdown, images, downloads and errors. Live acceptance in container images is tracked by RT-LIVE.

- [x] WMI-0707 — Infer runnable parameters from a script's main function.
- [x] WMI-0708 — Generate input forms automatically from script and flow schemas.
- [x] WMI-0709 — Customize input labels, descriptions, defaults and required fields.
- [x] WMI-0710 — Support typed and nested inputs through JSON Schema.
- [x] WMI-0711 — Select typed resources through generated input forms.
- [x] WMI-0712 — Preview and test scripts before deployment.
- [x] WMI-0713 — Save drafts separately from deployed scripts.
- [x] WMI-0714 — Render results as tables, images, HTML and other rich displays.
- [x] WMI-0715 — Use scripts as app backends and nested flow components. Procedures have a **Run an Action** step with validated inputs, and `POST /api/actions/{id}/call` runs an Action and returns its result for app backends; a WeManageIt app builder does not exist yet.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/script_editor); [Windmill documentation 2](https://www.windmill.dev/docs/core_concepts/auto_generated_uis); [Windmill documentation 3](https://www.windmill.dev/docs/core_concepts/rich_display_rendering).

## Script languages and execution targets — implementation complete

Implemented on 2026-10-10. See [ACTIONS.md](ACTIONS.md#runtimes). Actions choose a runtime. Bun, Node.js, Python, Go, Rust, PHP, C#, Java, Ruby, R, Bash, PowerShell, Nushell, DuckDB, Ansible playbooks, Chromium browser automation (Python Playwright) and any container image run in short-lived containers on a chosen Docker server, with pinned default images, a run-scoped API token, arguments, shared-secret environment variables, streamed output and guaranteed cleanup. SQL runs on Core against PostgreSQL, MySQL, Microsoft SQL Server and Oracle, and through the BigQuery and Snowflake APIs, with connections from shared secrets. Dependencies beyond each image are in the following sections. Live acceptance is tracked by RT-LIVE.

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
- [x] WMI-0701 — EE: native Microsoft SQL Server and Oracle SQL runtimes.
- [x] WMI-0702 — Run Ansible playbooks.
- [x] WMI-0703 — Run container images as script workloads.
- [x] WMI-0705 — Run Chromium-based browser automation from scripts.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/getting_started/scripts_quickstart); [Windmill documentation 2](https://www.windmill.dev/llms.txt); [Windmill documentation 3](https://www.windmill.dev/docs/advanced/browser_automation).

## Automation workspaces and organization — implementation complete

Implemented on 2026-10-10. See [WORKSPACES.md](WORKSPACES.md). Actions, Procedures and Schedules belong to automation workspaces with members, invitations to existing accounts, and roles. Non-administrators get read-only access; creating, editing, running and restoring stay with administrators. Workspaces also have folders with shared owners, a catalog with tags and filters, content search across scripts and definitions, a trash with restore and retention, and live co-editing of Actions. Existing items are in the default workspace and names are unique per workspace. The workspace is the container for every automation kind: scripts, flows, apps, agents and data pipelines join the same catalog, tags, search and trash as their own features are built. This covers stage A of the [Automation workspace design plan](AUTOMATION-DESIGN-PLAN.md) without Development/Production pairing.

- [x] WMI-0678 — Unified workspace for scripts, flows, apps, agents and data pipelines.
- [x] WMI-0679 — Multiple workspaces with separate membership and configuration.
- [x] WMI-0680 — Workspace invitations and member administration.
- [x] WMI-0681 — Organize reusable items into folders with shared ownership.
- [x] WMI-0682 — Extend existing labels/tags to new script, flow, app and trigger kinds as they are implemented; resource tagging already exists at WMI-0300.
- [x] WMI-0684 — Restore deleted workspace items from a trashbin.
- [x] WMI-0685 — EE: search within workspace content.
- [x] WMI-0686 — EE: collaborative multiplayer editing in the Web IDE.

Sources: [Windmill overview](https://www.windmill.dev/); [Windmill documentation 2](https://www.windmill.dev/docs/core_concepts/roles_and_permissions); [Windmill documentation 3](https://www.windmill.dev/docs/core_concepts/workspace_settings).

## CVE remediation, recovery and reporting — implementation complete

Implemented on 2026-10-10. See [VULNERABILITIES.md](VULNERABILITIES.md#remediation-runs). Reviewed plans run in maintenance windows behind backup gates, as a canary and batches with failure limits, through redeploys, builds, Procedures and the agent's new OS package upgrades. Each step checks health, rolls image updates back, rescans what runs and verifies findings with before and after evidence. Compensating mitigations record residual risk without marking findings fixed. Reports go out through the UI, API, CLI and Alerters; optional AI drafts are grounded in redacted evidence and reviewed; access can be limited by server, and retention applies. Live acceptance on real hosts, registries and workloads is tracked by CVE-LIVE.

- [x] WMI-1121 — Execute approved remediation plans using existing image builds, updates, GitOps, Procedures and new OS update handlers; enforce backup gates, maintenance windows, canary/batch limits and explicit rollback conditions.
- [x] WMI-1122 — Support reviewed compensating mitigations when patches are unavailable, such as disabling vulnerable features or restricting network access; record residual risk and expiry instead of marking the CVE fixed.
- [x] WMI-1123 — Rescan exact deployed artifacts/packages after remediation and validate workload health before closing findings; reopen findings on recurrence and record before/after evidence, backup IDs and rollback results.
- [x] WMI-1124 — AK-roadmap: provide optional AI-generated weekly infrastructure reports, CVE triage, update-risk explanations and draft runbooks grounded in collected evidence; recommendations require review before execution and never receive unrestricted secrets.
- [x] WMI-1125 — Export vulnerability, SBOM, backup-coverage and remediation reports through UI/API/CLI and shared notification channels; include evidence freshness, unresolved risk and recovery readiness.
- [x] WMI-1126 — Apply resource-level access control, credential redaction, audit attribution and data-retention rules to scan results, SBOMs, mitigation plans, backup catalogs and recovery downloads using the existing security framework.
- [x] WMI-1127 — Validate the full discovery-to-remediation lifecycle against known-vulnerable/fixed fixtures, distro backports, stale advisories, false-positive exceptions, denied approvals, failed backup gates and failed rollback; separately verify representative real hosts, registries and workloads.

## CVE prioritization and governance — implementation complete

Implemented on 2026-10-10. See [VULNERABILITIES.md](VULNERABILITIES.md#prioritization). Findings have transparent priorities from CVSS, CISA KEV, FIRST EPSS, fix availability, exposure and server criticality. They have owners, due dates and workflow states, and risk acceptances, suppressions and gate exceptions with approval and automatic re-evaluation. Deployment and build gates and reviewed remediation plans complete it. Live acceptance is tracked by CVE-LIVE.

- [x] WMI-1115 — Prioritize findings using severity/CVSS, known exploitation, EPSS where available, fix availability, workload exposure and asset criticality, with transparent source timestamps and rationale.
- [x] WMI-1116 — Provide a vulnerability dashboard with search/filtering by CVE, package, image digest, host, owner, severity, status and overdue remediation; track coverage separately from finding counts.
- [x] WMI-1117 — Assign owners, due dates and states for investigation, fix pending, mitigated, accepted risk and verified closure; retain activity history and evidence.
- [x] WMI-1118 — Manage scoped, expiring risk acceptances and suppressions with justification, approver and automatic reevaluation when versions/advisories change.
- [x] WMI-1119 — Enforce configurable scan/approval gates for builds and deployments, including explicit handling of stale/failed/unsupported scans and audited exceptions; reuse granular RBAC and deployment-governance controls.
- [x] WMI-1120 — Generate a reviewed remediation plan linking each finding to available package upgrades, fixed image digests, rebuilds, configuration mitigations or a documented no-fix condition.

## CVE discovery and evidence — implementation complete

Implemented on 2026-10-09. See [VULNERABILITIES.md](VULNERABILITIES.md). **Vulnerabilities** keeps CycloneDX SBOMs of every image (by image ID and platform) and of agent servers' packages, and matches them with Trivy through a versioned adapter. Each finding is kept with its aliases, evidence, history, uncertainty and disputes. Missing, stale and unsupported advisory data is shown distinctly from zero findings. Live acceptance is tracked by CVE-LIVE.

- [x] WMI-1109 — AK-roadmap: correlate known CVEs with installed host packages and running container-image components, linking affected resources and versions to advisories.
- [x] WMI-1110 — Collect versioned OS/package and container-component inventories and generate/import SPDX or CycloneDX SBOMs; key image evidence by immutable digest and platform, not mutable tag alone.
- [x] WMI-1111 — Integrate maintained vulnerability scanners through versioned adapters, with on-demand, scheduled, image-build/pull/deploy and inventory-change scans; route execution through existing agents/jobs.
- [x] WMI-1112 — Refresh advisory databases with source provenance, timestamps and offline-cache support; display unsupported ecosystems, stale data and scanner errors distinctly from zero findings.
- [x] WMI-1113 — Normalize and deduplicate findings by advisory aliases, component/version, artifact identity and affected resource; preserve first/last-seen timestamps, scanner evidence and finding history.
- [x] WMI-1114 — Determine affected and fixed versions using ecosystem/distro advisories, including vendor backports; flag uncertainty and false-positive disputes without silently discarding evidence.

## Backup engine, policies and sources — implementation complete

Implemented on 2026-10-09. See [BACKUP-POLICIES.md](BACKUP-POLICIES.md). **Backups → Server backups** runs restic on agent-managed servers. Policies back up paths, Docker volumes (one, or every volume found at run time) and streamed command output to prioritized repositories. They have hooks, exclusions and write-only variables, run on cron schedules through a managed Procedure and Schedule, and record per-repository results. Live acceptance is tracked by BACKUP-POLICY-LIVE.

- [x] WMI-1049 — Integrate a Restic-compatible backup engine with content deduplication, incremental snapshots and client-side repository encryption; allow recovery using the standalone Restic CLI without Core.
- [x] WMI-1050 — Manage named backup policies with an assigned agent, multiple sources, enabled state, manual runs and cron schedules; show last/next execution and policy history through the existing scheduler.
- [x] WMI-1051 — Select files/directories and discovered Docker volumes as backup sources, resolving current mountpoints at execution time and detecting added/removed volumes without restarting agents.
- [x] WMI-1052 — Stream named command-source output directly into backup snapshots, including database dumps, without requiring an intermediate dump file; record each source separately.
- [x] WMI-1053 — Configure administrator-only pre/post backup hooks with arguments, deadlines and explicit failure/cleanup semantics for database dumps and application quiescing; redact credentials and isolate internal engine secrets.
- [x] WMI-1054 — Apply per-policy exclusion patterns, validate source paths and display exactly which sources are protected or skipped.
- [x] WMI-1055 — Attach multiple prioritized destinations to a policy for independent backup copies and 3-2-1 coverage; report partial failure per destination instead of calling the whole policy successful.

## Moving workloads between servers — implementation complete

Implemented on 2026-10-09. See [MOVES.md](MOVES.md). A Compose stack, Git deployment or standalone container moves to another Docker environment with its configuration and data. It is stopped, created on the destination without starting, its volume and bind mount data is copied through Docker's archive API, then it is started and health-checked before the source is retired. Failures roll back. Live acceptance is tracked by MOVE-LIVE.

- [x] MOVE-001 — Plan a move against both environments: containers, data copied or not with reasons, networks, ports, warnings and blockers (conflicts, Git locks, unsupported network modes).
- [x] MOVE-002 — Move saved Compose stacks and Git deployments: `docker compose up --no-start` on the destination, data copied into the created containers, then started.
- [x] MOVE-003 — Move standalone containers with their full configuration (limits, capabilities, devices, health check, logging, aliases), images pulled with registry credentials.
- [x] MOVE-004 — Copy named and anonymous volumes and directory bind mounts with owners and permissions; recreate volumes with their drivers, options and labels and external networks with their settings; leave shared storage and system paths in place.
- [x] MOVE-005 — Stream data to direct engines and to agent-managed servers through a downloaded archive, without the agent task size limit.
- [x] MOVE-006 — Verify the workload runs and is healthy on the destination, then remove the source's containers or keep them stopped without restarts; always keep the source's volumes.
- [x] MOVE-007 — Keep the saved stack's or deployment's ID and move its image update policies and Alerter rules, so Procedures and schedules follow.
- [x] MOVE-008 — Roll back on failure: remove what was created on the destination, restore the record and restart the source.

## Import from Komodo and Portainer — implementation complete

Implemented on 2026-10-09. See [IMPORT.md](IMPORT.md). **Administration → Import** reads a Komodo installation (API key and secret, or resource TOML) or a Portainer instance (access token) into an encrypted scan. It maps their servers to WeManageIt environments and shows a plan with each item's status, then creates the selected items through WeManageIt's own API as the importing administrator. Existing resources are never changed. Live acceptance is tracked by IMPORT-LIVE.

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

## Database backup and restore — implementation complete

Implemented on 2026-10-09. See [BACKUPS.md](BACKUPS.md). Core writes gzip-compressed, psql-compatible SQL snapshots of its own schema without external tools. Snapshots are kept in `$DATA_DIR/backups` with a retention count. They are taken from the Backups page, as a Procedure step, or by a default daily Procedure and Schedule created once per installation. The CLI backs up remotely through the API, and backs up, restores and copies directly against the database. Restores are transactional and refuse to run under a live Core. Snapshots carry encrypted secrets; reading them on another installation needs `master.key`. Live acceptance is tracked by BACKUP-LIVE.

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
- [x] WMI-0274 — CLI: back up database.
- [x] WMI-0275 — CLI: restore database.
- [x] WMI-0276 — CLI: copy databases.
- [x] WMI-0173 — Schedules are used for database backups (image update checks keep their own schedule).
- [x] WMI-0641 — Data backup (Portainer).
- [x] WMI-0642 — Restore configuration (from the CLI while Core is stopped).
- [x] WMI-0643 — Scheduled backups (Portainer).

## Alerting — implementation complete

Implemented on 2026-10-09. See [ALERTS.md](ALERTS.md). Alerts open once per condition and resolve when it clears. Alerters deliver them through a stored queue with retries, and each has its own rules. Swarm alerts (WMI-0218) wait for Swarm support. Live delivery is tracked by ALERT-LIVE.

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

## Logs and inspection — implementation complete

Implemented on 2026-10-09. See [LOGS.md](LOGS.md). Swarm service logs (WMI-0201) wait for Swarm support. Live acceptance is tracked by LOGS-LIVE.

- [x] WMI-0199 — Docker container logs: tail, time range, stream, timestamps, follow and download.
- [x] WMI-0200 — Compose service logs, merged in time order, for a stack or one service.
- [x] WMI-0202 — Search/grep: substring or regular expression, case-insensitive and inverted, with highlighting.
- [x] WMI-0203 — Docker inspect support.
- [x] WMI-0204 — Permission controls for logs and inspect data (minimum roles in Settings, enforced by the server).
- [x] WMI-0205 — Inspections mask environment values; administrators may reveal them unless Settings forbid it, and reveals are audited.

## Docker container management — implementation complete

Implemented on 2026-10-09. See [CONTAINERS.md](CONTAINERS.md). Live acceptance is tracked by LOGS-LIVE.

- [x] WMI-0023 — Exec into containers: interactive terminals (WMI-0187) and one-off commands as executions with streamed output and exit status.
- [x] WMI-0032 — Additional `docker run` options, translated into the Engine API: resources, process, health, security, devices, DNS and logging. Options with their own field point to it, and unknown options are refused rather than dropped.
- [x] WMI-0034 — Deploy directly from a saved image build, redeploying its newest image.
- [x] WMI-0348 — Configure runtime/resource limits (Portainer), through the same options.

## Websites workspace — implemented features

Implemented on 2026-10-12. A Websites area edits websites a team already runs: Git keeps the source, a WeManageIt-managed container runs the image CI builds from it, and every published change is one reviewed commit and one redeployed image. Sites keep their own framework and styling. Tested against a Git fixture served by `git http-backend`, a stand-in registry and Docker engine, and a stand-in for the Claude Messages API. Preview builds and live onboarding of WeHostIt remain under Websites workspace — remaining features.

- [x] WMI-1169 — Websites is the seventh workspace area, with Content, Assets, Code (administrators), Changes, Releases, Onboarding report and Sites pages and a site picker; hash links name the page. Global search finds the sites a person can open by name, domain or repository.
- [x] WMI-1170 — Register a site from a saved Git repository with its branch, content and asset directories, server, container and image repository; versioned edits; disconnecting leaves the repository and container untouched, and a repository in use cannot be removed.
- [x] WMI-1171 — Per-site Editor and Publisher roles; administrators manage members, connections and code. Non-members get 404 on every site route, members below the needed role 403.
- [x] WMI-1172 — Onboarding report for the branch head: framework, build command, package manager, Dockerfile base images, CI and whether it tags images with the commit, content files, images and deployment target, stored per commit and rebuilt on request.
- [x] WMI-1173 — Content extraction proposals through the Claude API (administrator settings with a write-only, encrypted key; Claude Opus 5.5 by default). The proposal is read-only advice limited to files that were sent and new files in the content directory; administrators add it to the draft, where it is reviewed and published like any change. Proposals are not rendered: the rendering-equivalence check depends on WMI-1183.
- [x] WMI-1174 — Consistency findings for placeholder text, overrides in use, empty text, duplicate record IDs and images that do not exist, each opening the field in Content.
- [x] WMI-1175 — Typed fields inferred from JSON content files, with `wmi.content.json` hints for labels, types, enums, help, record titles and read-only fields; invalid files are reported, not dropped.
- [x] WMI-1176 — Validated forms for content: record lists with add, remove and reorder, enums and image pickers. Derived values are kept as explicit overrides and reported, not computed.
- [x] WMI-1177 — Formatting-preserving JSON patches by pointer that rewrite only the changed bytes and refuse edits whose base value changed.
- [x] WMI-1178 — One shared draft per site with field operations, base values and commit, autosave, per-item discard, version checks and rebase when no edited value changed upstream.
- [x] WMI-1179 — Assets: browse images with the content that references them, add or replace with type and size checks, served inert, committed with the draft.
- [x] WMI-1180 — Administrator Code mode with the shared Monaco editor and per-file diffs in the same draft; a file is changed either in forms or as code.
- [x] WMI-1184 — Field-level review grouped by file: request, approve or reject with a note; any edit withdraws a request or approval.
- [x] WMI-1185 — Publish applies the draft to the branch head as one commit by the editor and refuses, never forces, when an edited value changed upstream. It runs in the Websites module and is followed on the release, because executions belong to administrators while publishers are site members.
- [x] WMI-1186 — Releases wait for CI's image tagged with the commit, replace the site's container with that image, wait for it to run and pass its health check, and record commit, image, digest, approver and outcome. Standalone containers only; Compose services are not redeployed yet.
- [x] WMI-1187 — Release history with deploy again and go back to an earlier release.
- [x] WMI-1188 — Failures (no image, failed redeploy or health check, interrupted publish or deploy) are reported on the release, the draft is kept, and the previous image is restored.

## Shared configuration variables and secrets — implementation complete

Implemented on 2026-10-08. See [SHARED-CONFIGURATION.md](SHARED-CONFIGURATION.md) for supported interpolation, snapshot timing and security boundaries.

- [x] WMI-0206 — Global variables, encrypted at rest.
- [x] WMI-0207 — Global secrets with hidden reads, versioned writes and transactional auditing.
- [x] WMI-0208 — Bind shared values into container deployment environments, including GitOps references and image-update replacements.
- [x] WMI-0209 — Interpolate shared values into Compose files/environments using existing stack bindings.
- [x] WMI-0210 — Supply Dockerfile arguments and BuildKit secret mounts through host-file Compose build configuration.
- [x] WMI-0211 — Central management screen and API, preserving existing Compose/CLI compatibility.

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

The completed GitOps polling and reconciliation scope is tracked under GitOps deployment automation. Live-provider and Docker acceptance remains GI-LIVE.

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
- [x] WMI-0159 — Compose deploy/lifecycle, Git sync/deploy and public-image pull workflows; image builds are implemented; backup actions remain WMI-0297.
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
- [x] WMI-0357 — Start/stop services.

## API — implementation complete

Implemented on 2026-10-04 for the management modules in this checkout. See [API integration](API-INTEGRATION.md) and the [OpenAPI 3.1 contract](openapi.json). The authenticated explorer, role-limited bearer keys, HTTP resource operations, WebSocket RPC and job subscriptions support external integrations. Source product names identify requirements; this is not Komodo/Portainer wire compatibility. Kubernetes proxying remains WMI-0535; TypeScript and Rust SDKs are implemented in Client libraries.

- [x] WMI-0261 — Full REST-style/RPC HTTP API.
- [x] WMI-0262 — WebSocket API.
- [x] WMI-0263 — Full OpenAPI 3.x specification.
- [x] WMI-0264 — Interactive API documentation.
- [x] WMI-0283 — OpenAPI spec usable for other language generators.

## Git webhooks / continuous deployment — implementation complete

Implemented on 2026-10-04. See [Git webhooks](WEBHOOKS.md) for supported actions, provider setup, delivery semantics and scope. Build webhooks are implemented at WMI-0136; webhook-triggered Actions (WMI-0145) are not yet wired to the implemented Actions module; live acceptance is tracked by WH-LIVE.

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

Implemented on 2026-10-04. See [CLI.md](CLI.md). `wmi` uses role-limited API keys over the HTTP API, and its `admin` commands run on Core with direct database access for recovery. Go tests run the CLI in-process against the full server, PostgreSQL and real Deno Action runs. Database backup, restore and copy (WMI-0274–0276) are listed under Database backup and restore, and terminals/exec (WMI-0279–0280) under Browser terminals. Live acceptance is tracked by CLI-LIVE.

- [x] WMI-0268 — Dedicated command (`wmi`, the WeManageIt equivalent of `km`).
- [x] WMI-0269 — Deploy stacks (and start, stop, down, validate, selected services).
- [x] WMI-0270 — Run Actions, with arguments, streamed output and exit status.
- [x] WMI-0271 — Run Procedures and follow, show and cancel executions.
- [x] WMI-0272 — Modify resources (every API-key operation through `wmi call`, with versioned updates).
- [x] WMI-0273 — Update variables (shared stack values and secrets).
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
- [x] WMI-0195 — Execute through the TypeScript client (the Actions client and the published-source npm client at WMI-0282).
- [x] WMI-0196 — CLI `wmi ssh` (WeManageIt equivalent of `km ssh`).
- [x] WMI-0197 — CLI container exec/attach (`wmi exec`, `wmi terminals attach`).
- [x] WMI-0198 — Globally disable server or container terminals when desired.

## Container registries — implementation complete

Implemented on 2026-10-05. See [REGISTRIES.md](REGISTRIES.md). Registries are administrator-only and audited. Credentials are resolved when a pull or Compose run executes, never stored with jobs, and reach agent-managed servers per request. Go tests use a TLS registry fixture with token authentication, Docker Hub and Amazon ECR API fixtures, the AWS Signature Version 4 example, and a real enrolled agent. Browser checks use the real server with HTTPS registry and engine fixtures. Pushing is implemented at WMI-0100; Business Edition governance remains (WMI-0438–0440). Live acceptance is tracked by REG-LIVE.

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

## Docker image management — implementation complete

Implemented on 2026-10-05. See [IMAGES.md](IMAGES.md). Listing is open to everyone who can see an environment; inspection, layers, removal and pruning are administrator-only, and update checks need an operator. Works on socket, TLS and agent-managed engines. Go tests use TLS engine and registry fixtures through the full server; browser checks use HTTPS fixtures. Scheduled update checks, alerts and automatic redeploys followed in Docker image update monitoring; live acceptance is tracked by IMG-LIVE.

- [x] WMI-0379 — Browse local images (tags, size, age, containers using each, dangling images).
- [x] WMI-0381 — Remove images (or untag one tag; forced removal when in use).
- [x] WMI-0382 — Inspect image details.
- [x] WMI-0383 — View image layers/history.
- [x] WMI-0385 — Identify newer-image availability (on-demand registry digest check).
- [x] WMI-0386 — Image-pruning/cleanup operations (dangling or all unused, as executions).
- [x] WMI-0051 — Show update-available indicators (on demand here; scheduled under Image updates).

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
- [x] WMI-0316 — Mix different environment types in the same UI (Docker and Kubernetes environments).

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

## Integrated Docker image builds — implementation complete

Implemented on 2026-10-08. See [BUILDS.md](BUILDS.md). Builds from Git repositories (with branch and commit overrides), Dockerfiles written in WeManageIt or contexts on a server, with Buildx or `docker build`, arguments, write-only secrets, labels, extra flags, pre-build commands, tag templates and pushes with registry credentials. Core builds on directly connected engines; agents build on their servers when started with `-builds`. Builds are executions (cancellable), Procedure steps and webhook actions, where a newer push cancels an older build. Tests use a stand-in docker CLI; live acceptance is tracked by BUILD-LIVE. Builder pools (WMI-0101–0106) remain.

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

## Docker network management — implementation complete

Implemented on 2026-10-08. See [NETWORKS.md](NETWORKS.md). A Networks page and API list, inspect, create (driver, subnet, gateway, IP range, flags, driver options, labels), remove and prune networks, and connect and disconnect containers with aliases and fixed addresses, on socket, TLS and agent-managed engines. Go tests and browser checks use fake engines over TLS; live acceptance is tracked by NET-LIVE. Overlay networks (WMI-0425) stay with Swarm.

- [x] WMI-0387 — View networks.
- [x] WMI-0388 — Create networks.
- [x] WMI-0389 — Remove networks.
- [x] WMI-0390 — Inspect network configuration.
- [x] WMI-0391 — Connect containers to networks.
- [x] WMI-0392 — Configure Docker network drivers and options where supported.

## Docker volume management — implementation complete

Implemented on 2026-10-08. See [VOLUMES.md](VOLUMES.md). A Volumes page and API list volumes with the containers using them and optional sizes, inspect, create (driver, driver options such as NFS, labels), remove and prune them, and attach a volume to a container through the reviewed container replacement. Changes are for administrators only and audited. With host management enabled, administrators browse a local volume's files on the host. Go tests and browser checks use fake engines over TLS; live acceptance is tracked by VOL-LIVE.

- [x] WMI-0393 — View volumes.
- [x] WMI-0394 — Create volumes.
- [x] WMI-0395 — Remove volumes.
- [x] WMI-0396 — Inspect volume information.
- [x] WMI-0397 — Attach volumes to workloads.
- [x] WMI-0398 — Restrict volume management for non-admin users.
- [x] WMI-0399 — Browse applicable host storage when Host Management is enabled.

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

These are the canonical completion records for retired WMI-0147 through WMI-0157. Live-runtime acceptance remains RS-LIVE. Broader declarable resource kinds remain separate work; automatic reconciliation is implemented in GitOps deployment automation.

## Deployment verification still required

Removing a completed implementation from the backlog does not mark live deployment testing complete. See [Verification](VERIFICATION.md) for automated evidence and limitations.

- [ ] BACKUP-POLICY-LIVE — Run backup policies on real agent-managed servers (binary and container installs with host mounts) to local, S3-compatible (AWS, MinIO, B2, R2), SFTP, REST-server and rclone repositories, with large volumes, real database dumps (PostgreSQL, MySQL), hooks that quiesce applications, partial repository failures and restores with the standalone restic CLI.
- [ ] MOVE-LIVE — Move stacks, Git deployments and containers with large volumes between real Docker hosts and agent-managed servers (direct to agent, agent to agent), including databases, bind mounts, external networks, private registries, health checks and rollback after a failed start.
- [ ] IMPORT-LIVE — Import real Komodo (API and exported TOML) and Portainer CE/BE installations onto real Docker hosts and agent-managed servers, including Edge environments, private registries and Git accounts, large inventories, and deploying the imported workloads.
- [ ] BACKUP-LIVE — Back up and restore a production-sized database with the Docker image (scheduled Procedure, retention, download, `docker compose run` restore and `copy` to a new PostgreSQL server), and restore on a second installation with its master.key.
- [ ] ALERT-LIVE — Deliver alerts to real Slack, Mattermost, Discord, Telegram, ntfy, Gotify, Apprise and SMTP (STARTTLS and TLS) services; check container, stack and server alerts on real engines and with agents going offline.
- [ ] LOGS-LIVE — Verify logs, Compose service logs, inspection masking, one-off commands, docker run options (limits, GPUs, devices, health checks) and build deployments on real Docker engines and agent-managed servers.
- [ ] VOL-LIVE — Verify volume management on real Docker engines and agents, NFS and plugin volume drivers, attaching volumes to running containers, and browsing volume data through a real agent with host management.
- [ ] NET-LIVE — Verify network management on real Docker engines and agents, macvlan and ipvlan networks with real parent interfaces, IPv6 networks and connecting running containers.
- [ ] BUILD-LIVE — Run builds on real Docker engines and agent servers with Buildx multi-platform builds, BuildKit secrets and pushes to Docker Hub, GHCR and private registries, and webhook bursts from real providers.
- [ ] CLIENT-LIVE — Publish and install the npm package, crate, Terraform provider and Ansible collection from their registries; run Terraform and Ansible against a production-like workspace with real engines and agent hosts; import real Komodo exports and Portainer instances and apply them through Resource Syncs.
- [ ] IMGUP-LIVE — Verify scheduled checks against real registries (Docker Hub rate limits, GHCR, ECR) with multi-architecture images, automatic container and stack redeploys on real engines and upgraded agents, and notifications to real Slack, Mattermost and Discord webhooks; health-checked rollback to the previous image on real engines and agents, and held data decisions after a failed update.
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
- [ ] RT-LIVE — Run every Action runtime's default image on real local-socket, TLS and agent-managed Docker servers (including streamed output through agents, pulls from private registries and cancellation), browser automation against real sites, Ansible against real inventories, SQL against real MySQL, SQL Server, Oracle, BigQuery and Snowflake, and the input wrappers and results of every runtime inside its default image (including Bun, Nushell and browser automation), on local and agent-managed servers.
- [ ] DEP-LIVE — Resolve and install every ecosystem's packages inside the runtimes' default images on real local-socket, TLS and agent-managed Docker servers (including Cargo, NuGet, CRAN and Ansible Galaxy), from private registries of each kind with real credentials, and distribute caches through AWS S3 and another S3-compatible service between servers.
- [ ] FLOW-LIVE — Run Flows whose steps use container runtimes on real local-socket, TLS and agent-managed Docker servers; long runs near the execution timeout and across a Core restart; large parallel loops under the worker limit; and OpenFlow documents exported from Windmill.
- [ ] WFC-LIVE — Run durable workflows in container runtimes on real local-socket, TLS and agent-managed Docker servers, and with Bun; sleeps of hours and days across Core restarts; and runs with hundreds of parallel tasks under the worker limit.
- [ ] TRG-LIVE — Answer approval links behind a real public URL and reverse proxy, with waits of days across Core restarts; poll real external systems from Schedule checks and run their handlers; call routes and webhook endpoints from real providers (GitHub signatures, partner tokens) and stream through proxies that buffer; serve a full static site; and run all of these with container runtimes on real Docker servers and agents.
- [ ] APP-LIVE — Build and serve apps on Linux Core with real npm packages (including private registries) behind a reverse proxy and custom TLS; Python backends on real Docker servers and agents; MySQL tables; anonymous apps on a public URL; wmi apps dev on macOS and Linux with npm-installed node_modules; and large apps near the 5 MiB source limit.
- [ ] PBS-LIVE — Against real Proxmox Backup Server 3.x and 4.x installations with a scoped API token: datastores, namespaces, large snapshot lists, verify, prune and sync job states, tokens without some privileges, fingerprint changes after certificate renewal, and garbage collection while it runs.
- [ ] BK-LIVE — Verify encrypted backup/restore against real local, S3-compatible, SFTP, REST and representative Rclone repositories; exercise shared-repository retention, append-only restrictions, damaged packs, lost agents/Core, Windows paths and recoverability from the standalone backup CLI. Record RPO/RTO and application-level restore results.
- [ ] PROXMOX-LIVE — Against a real Proxmox VE cluster with a scoped API token: inventory of VMs and LXC containers, guest updates with a second approver, snapshot, upgrade, health checks and rollback, and vzdump backups to real storage verified and restored to a new guest ID.
- [ ] K8S-PROTECT-LIVE — In real clusters with CSI drivers (k3s with Longhorn, EKS EBS, GKE PD): snapshot plans, application quiescing, restore drills into isolated namespaces and restores of PVCs, with snapshot classes and retention.
- [ ] HOSTPKG-LIVE — Detect and apply reviewed OS package updates on real Debian/Ubuntu, RHEL-family, Alpine and SUSE agents inside maintenance windows, including reboots through the agent and post-update verification.
- [ ] NOTIFY-LIVE — Deliver backup and maintenance events to real Slack, Discord, n8n and Zapier endpoints from the documented recipes; ping hosted and self-hosted Healthchecks.io; send password-reset mail through real SMTP providers behind a public URL; and observe delivery retries against real outages.
- [ ] AGENT-PLATFORM-LIVE — Install and run the packaged agent with bundled restic and rclone on real Windows (service), macOS (launchd), Linux armv7 and MIPS devices, backing up and restoring on each.
- [ ] HELM-LIVE — Install, upgrade and roll back the Helm chart in real clusters with external PostgreSQL, persistent data and the readiness probes; restore Core from the disaster-recovery runbook on a fresh installation; check the release feed and the installable app over public TLS.
- [ ] PANGOLIN-LIVE — Verify supported self-hosted editions and Cloud capabilities against real Pangolin deployments: site onboarding/adoption, HTTP and raw TCP/UDP exposure, private-resource access, blueprint reconciliation, proxy authentication, API/CLI/WebSocket operation, interrupted provisioning, target failover and approved CVE containment. Exercise application restoration and self-hosted Pangolin recovery while the proxy is unavailable, record edition/version limits, and cross-reference BK-LIVE, CVE-LIVE, TERM-LIVE and API-LIVE rather than duplicating their acceptance criteria.
- [ ] OPS-LIVE — Run event triggers against real services: mail through a real MX relay and IMAP providers, RabbitMQ, Kafka, MQTT and NATS clusters, AWS SQS, Google Pub/Sub, Drive and Calendar, Azure Event Grid subscriptions and a Nextcloud server; workers on real Linux, macOS and Windows machines (GPU hosts, autoscaling through a cloud API, loss and reconnection); SSH hosts; Git sync with a real GitHub App and GitLab project access token rotation; promotion between instances over public TLS; the VS Code extension in VS Code; and MCP from Claude and other AI clients.
- [ ] WH-LIVE — Verify live provider signatures/delivery retries through HTTPS, private repository access, agent-managed stack refresh and real Docker deployment.
- [ ] API-LIVE — Verify HTTPS/WebSocket proxy upgrades, heartbeat/reconnect, a real external API-key client and live workload completion/cancellation.
- [ ] RS-LIVE — Apply Resource Sync stacks and deployments to real Docker hosts and agent-managed servers with cross-server ordering, a private Git provider and pruning.
- [ ] SV-LIVE — Verify shared-value rotation/removal, Docker runtime environments, Compose build arguments and BuildKit secret mounts on a real Linux host and upgraded agent.
- [ ] CS-LIVE — Verify host-file and multi-file stacks on an upgraded Linux agent, shared bindings, service-only actions, import, cancellation/restart and volume preservation.
- [ ] SA-LIVE — Verify scheduled multi-host Procedures, restart recovery, pause/resume and configured timezones in the deployed environment.
- [ ] PR-LIVE — Verify multi-host Procedures against real Docker/Compose/Git workloads, stage failures, cancellation, restart recovery and deployed signed-webhook callers.
- [ ] RELEASE-GATE — Verify the complete deployment against a live Docker engine and real Compose workloads. No Docker daemon was available locally.
- [ ] CD-LIVE — Verify live Docker create/edit/redeploy, storage persistence, backup behavior, cancellation and recovery during deployment testing.
- [ ] GI-LIVE - Verify real provider integrations and Git-backed Docker deployments in the deployed test environment.
- [ ] MS-LIVE — Verify two real Linux hosts, live Docker/Compose/Git operations, NAT/proxy reconnect, restart recovery and timed certificate renewal.
- [ ] MS-PODMAN — Verify and extend Podman API/Compose compatibility; a configurable socket alone does not establish support.

These advance WMI-0001–0006 with a WeManageIt-native agent, not the upstream Periphery protocol. Original acceptance boxes retain their live-runtime gates. Automatic PKI rotation covers leaf identities; ten-year root CA replacement is an operator migration.

## Komodo — remaining features

### Multi-server management
- [ ] WMI-0007 — Verify and extend Podman compatibility (Docker management is implemented).

### Docker Swarm management
- [ ] WMI-0063 — Connect multiple Docker Swarms.
- [ ] WMI-0064 — Configure one or more manager nodes used to manage each Swarm.
- [ ] WMI-0065 — View Swarm health.
- [ ] WMI-0066 — View/manage Swarm nodes.
- [ ] WMI-0067 — List Swarm services and inspect service configuration; create/update/remove is WMI-0421.
- [ ] WMI-0069 — View task counts and desired/running/completed state across Swarm services.
- [ ] WMI-0071 — View/search service logs.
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

### Build workers / Builders
- [ ] WMI-0101 — Use an existing managed Komodo server as a Builder.
- [ ] WMI-0102 — Assign multiple servers to a Builder pool.
- [ ] WMI-0103 — Distribute simultaneous builds across multiple attached build servers.
- [ ] WMI-0104 — Launch temporary AWS EC2 build instances.
- [ ] WMI-0105 — AWS Spot Instance support for elastic build capacity.
- [ ] WMI-0106 — Tear down temporary builders after builds complete.

### Repository resources — remaining Builder dependency
- [ ] WMI-0130 — Execute them via Builder infrastructure (checkouts run on the server that holds them until Builders exist).

### Git webhooks — remaining Build and Action dependencies
- [ ] WMI-0139 — Trigger Repo build.
- [ ] WMI-0145 — Trigger Actions.

### Scheduled automation
- [ ] WMI-0171 — Actions can run on schedules.

### Logs and inspection — remaining Swarm dependency
- [ ] WMI-0201 — Swarm service logs.

### Alerting — remaining Swarm dependency
- [ ] WMI-0218 — Swarm unhealthy alerts.

### Audit trail
- [ ] WMI-0226 — Make configuration-change auditing comprehensive and transactional (best-effort activity history exists).
- [ ] WMI-0227 — Extend transactional execution auditing beyond jobs to all operations.

### Granular RBAC
- [ ] WMI-0232 — Create user groups/teams, manage membership, and grant shared resource permissions; distinguish manual, IdP/directory and SCIM-managed memberships with provenance and delegated administration.
- [ ] WMI-0233 — Super Administrators.
- [ ] WMI-0235 — Resource-specific permissions.
- [ ] WMI-0236 — Resource-type-wide permissions.
- [ ] WMI-0237 — Regex-based resource permissions.
- [ ] WMI-0238 — Permission levels including Read, Execute and Write.
- [ ] WMI-0239 — Add feature-specific rights and reusable role templates for identity administration, infrastructure administration, deployment operations, security analysis, backup operations and auditing; separate destructive restores, backup deletion, recovery-material export, remediation approval and authentication-policy changes. Combine with WMI-0235–0238 scopes instead of granting global administrator access.
- [ ] WMI-0240 — Separate Logs permission.
- [ ] WMI-0241 — Separate Inspect permission.
- [ ] WMI-0242 — Separate Terminal permission.
- [ ] WMI-0243 — Separate Attach permission.
- [ ] WMI-0244 — Separate process-list permission.
- [ ] WMI-0245 — Control who may create servers.
- [ ] WMI-0246 — Control who may create builds.
- [ ] WMI-0247 — Default group permissions.
- [ ] WMI-0249 — Optional transparent/read-access mode.

### Database choices
- [ ] WMI-0298 — MongoDB as the recommended native backend.
- [ ] WMI-0299 — FerretDB backed by PostgreSQL for systems where current MongoDB is not suitable.

## Portainer — remaining features

### Centralized multi-environment management
- [ ] WMI-0315 — Azure Container Instances support.
- [ ] WMI-0317 — Create environment groups for dev/staging/prod, customer, site or business-unit segmentation; tags remain a separate implemented feature.

### Multiple connection methods — remaining Portainer Agent compatibility
- [ ] WMI-0319 — Add upstream Portainer Agent protocol compatibility, if required (WeManageIt-native outbound agents are implemented).

### Docker container management
- [ ] WMI-0332 — Kill.
- [ ] WMI-0334 — Add a duplicate-container workflow (editing/redeployment is implemented).
- [ ] WMI-0339 — View container statistics.

### Docker Compose / Stack management
- [ ] WMI-0363 — Relative-path support in Git-backed stacks where supported.

### GitOps deployment — remaining Kubernetes and Edge items
- [ ] WMI-0372 — Git-based Kubernetes manifests.
- [ ] WMI-0373 — Install Helm releases from configured repositories or Git sources; chart browsing, values editing and upgrades remain the detailed Helm items.

### Docker security controls
- [ ] WMI-0413 — Disable/restrict bind mounts for non-admin users.
- [ ] WMI-0414 — Restrict privileged-mode use.
- [ ] WMI-0415 — Restrict host namespace access and other high-risk Docker capabilities in supported policy/configuration surfaces.
- [ ] WMI-0417 — Environment-level setup/security options. [Portainer Docs](https://docs.portainer.io/user/docker/host/setup?utm_source=chatgpt.com)

### Docker Swarm management
- [ ] WMI-0421 — Create/update/remove services.
- [ ] WMI-0422 — Scale replica counts.
- [ ] WMI-0425 — Manage overlay networks.
- [ ] WMI-0426 — Manage volumes.
- [ ] WMI-0430 — Manage service placement/resource configuration.

### Container registries — remaining Business Edition governance
- [ ] WMI-0439 — BE: centralized registry access control.
- [ ] WMI-0440 — BE: registry governance policies across fleets. [Portainer](https://www.portainer.io/take-3?hsLang=en&utm_source=chatgpt.com)

### Application templates
- [ ] WMI-0441 — Built-in/community application templates.
- [ ] WMI-0443 — Create and deploy parameterized custom Docker/Compose application templates.
- [ ] WMI-0444 — Create and deploy parameterized custom Kubernetes application templates.
- [ ] WMI-0445 — Predefined parameters for users.
- [ ] WMI-0446 — Publish internal application catalogs.
- [ ] WMI-0447 — Self-service app deployment.
- [ ] WMI-0448 — BE adds stronger catalog/governance capabilities. [Portainer](https://portainer.io/solutions/enterprise-kubernetes-platform?utm_source=chatgpt.com)

### Kubernetes environment management
- [ ] WMI-0451 — Extend Kubernetes management operations across managed-cloud and on-prem environments; basic connections and read-only overview already exist.
- [ ] WMI-0452 — Add EKS/AKS/GKE-specific authentication and lifecycle support beyond current generic token/client-certificate connections; retain real-provider acceptance in CONN-LIVE.
- [ ] WMI-0454 — BE: provision Talos Kubernetes via Sidero Omni integration.

### Kubernetes dashboard
- [ ] WMI-0457 — Extend the pod-phase overview to Deployment, StatefulSet, DaemonSet, Job and application rollout health.
- [ ] WMI-0458 — Service overview.
- [ ] WMI-0459 — Ingress overview.
- [ ] WMI-0460 — ConfigMap overview.
- [ ] WMI-0461 — Secret overview.
- [ ] WMI-0462 — Volume overview.

### Kubernetes application/workload deployment
- [ ] WMI-0464 — Create applications using guided forms.
- [ ] WMI-0465 — Deploy raw YAML manifests.
- [ ] WMI-0466 — Web-based manifest editor.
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
- [ ] WMI-0487 — Upgrade/update releases.
- [ ] WMI-0488 — BE: deploy Helm charts sourced directly from Git.
- [ ] WMI-0489 — BE: OCI-based Helm registries where configured.
- [ ] WMI-0490 — BE: GitOps polling/webhook updates for Helm.
- [ ] WMI-0491 — BE: enforce Helm release compliance with source. [Portainer Docs](https://docs.portainer.io/user/kubernetes/applications/manifest?utm_source=chatgpt.com)

### Kubernetes namespaces
- [ ] WMI-0492 — Create namespaces.
- [ ] WMI-0494 — Delete namespaces.
- [ ] WMI-0495 — Assign user/team access.
- [ ] WMI-0496 — Configure and enforce CPU, memory and other resource quotas per namespace/team, with clear capacity and overcommit limits.
- [ ] WMI-0498 — Restrict access to default namespace.
- [ ] WMI-0499 — Namespace-level tenancy/RBAC.

### Kubernetes networking
- [ ] WMI-0500 — Manage Services.
- [ ] WMI-0501 — Manage Ingress resources.
- [ ] WMI-0502 — Configure allowed ingress controllers/classes.
- [ ] WMI-0503 — Permit/block external load balancers.
- [ ] WMI-0504 — Restrict ingress creation to administrators.
- [ ] WMI-0505 — Configure ingress availability per namespace.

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
- [ ] WMI-0516 — Create ConfigMaps via forms.
- [ ] WMI-0517 — Create via YAML manifests.
- [ ] WMI-0518 — Edit/manage them.
- [ ] WMI-0520 — Expose values as environment variables.
- [ ] WMI-0521 — Mount values into the filesystem. [Portainer Docs](https://docs.portainer.io/user/kubernetes/configurations?utm_source=chatgpt.com)

### Kubernetes Secrets
- [ ] WMI-0522 — View/manage Secrets.
- [ ] WMI-0523 — Create Kubernetes Secrets via forms.
- [ ] WMI-0524 — Create through manifests.
- [ ] WMI-0525 — Filter by namespace.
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
- [ ] WMI-0535 — Provide a browser Kubernetes shell and authenticated Kubernetes API proxy; apply the cluster/namespace authorization rules in WMI-0537.
- [ ] WMI-0537 — User permissions applied through the Portainer/Kubernetes authorization layer. [Portainer Learn](https://learn.portainer.io/?utm_source=chatgpt.com)

### Kubernetes RBAC / tenancy
- [ ] WMI-0538 — CE provides basic Admin/User Kubernetes access models.
- [ ] WMI-0540 — Add an environment-scoped administrator role.
- [ ] WMI-0541 — Add environment-scoped operator permissions; the workspace operator role already exists.
- [ ] WMI-0542 — Add environment-scoped user permissions; workspace-wide roles already exist.
- [ ] WMI-0543 — Helpdesk role.
- [ ] WMI-0544 — Roles mapped to appropriate Kubernetes cluster/namespace bindings.
- [ ] WMI-0545 — Allow different per-environment roles for each user or team.
- [ ] WMI-0547 — Cluster-level and environment-level tenancy. [Portainer Docs](https://docs.portainer.io/advanced/kubernetes-roles-and-bindings?utm_source=chatgpt.com)

### Activity/audit logs — Business Edition
- [ ] WMI-0572 — Add comprehensive failed-authentication and rejected-authorization logging (successful sign-ins are recorded).
- [ ] WMI-0574 — Make the administrative audit trail comprehensive and tamper-evident.
- [ ] WMI-0575 — Export logs externally.
- [ ] WMI-0576 — Syslog/SIEM integration. [Portainer Docs](https://docs.portainer.io/admin/logs?utm_source=chatgpt.com)

### Policy management — Business Edition
- [ ] WMI-0584 — Define fleet governance policies, target environment groups, apply consistent multi-environment configuration and detect/remediate policy drift; reuse implemented GitOps reconciliation where applicable.
- [ ] WMI-0587 — Docker setup policies.
- [ ] WMI-0588 — Kubernetes setup policies.

### Kubernetes admission/security policies — Business Edition
- [ ] WMI-0592 — Pod Security Standards.
- [ ] WMI-0593 — Admission controls.
- [ ] WMI-0594 — Portainer can deploy/manage OPA Gatekeeper for policy enforcement.
- [ ] WMI-0595 — Portainer manages policy definitions/reconciliation for administrators. [Portainer](https://portainer.io/solutions/enterprise-kubernetes-platform?utm_source=chatgpt.com)

### Resource quotas — Business Edition
- [ ] WMI-0599 — Guardrails for self-service deployments. [Portainer](https://www.portainer.io/features?utm_source=chatgpt.com)

### Code-based deployment enforcement — Business/advanced environments
- [ ] WMI-0600 — Extend Git-only deployment enforcement to Kubernetes manifests and Helm; Docker/Compose Git-only locks are implemented in WMI-0377.
- [ ] WMI-0601 — Hide form-based application creation.
- [ ] WMI-0602 — Optionally retain the web editor.
- [ ] WMI-0603 — Optionally allow custom templates.
- [ ] WMI-0604 — Optionally permit manifest URLs.

### Edge computing — remaining Edge groups, stacks, jobs and configurations
- [ ] WMI-0619 — Per-device/per-group Git-managed configuration in BE. [Portainer Docs](https://docs.portainer.io/user/edge/stacks/add?utm_source=chatgpt.com)

### Edge Stacks
- [ ] WMI-0620 — Deploy Compose/stack definitions to many Edge environments.
- [ ] WMI-0621 — Create Edge groups and target groups or selected environments for distributed workload deployment.
- [ ] WMI-0623 — Source distributed Edge stacks from Git and reconcile them through GitOps.

### Edge Jobs
- [ ] WMI-0626 — Execute jobs/scripts across selected Edge nodes.
- [ ] WMI-0628 — Scheduling/management features depending on edition.

### Templates / self-service
- [ ] WMI-0634 — Particularly extensive in BE. [Portainer](https://portainer.io/solutions/enterprise-kubernetes-platform?utm_source=chatgpt.com)

### Environment grouping
- [ ] WMI-0637 — Group-wide access.
- [ ] WMI-0638 — Group-wide policy application.
- [ ] WMI-0639 — Group-wide Edge workload targeting.
- [ ] WMI-0640 — Useful for dev/staging/prod, customer, location, or business-unit segmentation.

### Backups
- [ ] WMI-0644 — BE: automatic remote backup to supported object stores such as S3/Azure Blob depending on current configuration.
- [ ] WMI-0645 — Disaster recovery workflows. [Portainer Learn](https://learn.portainer.io/?utm_source=chatgpt.com)

### Observability / day-2 operations
- [ ] WMI-0647 — Pod logs.
- [ ] WMI-0648 — Exec/console sessions.
- [ ] WMI-0654 — Current enterprise product line includes integrated monitoring/alerting capabilities around Prometheus/Alertmanager. [Portainer Learn](https://learn.portainer.io/?utm_source=chatgpt.com)

### TLS/security
- [ ] WMI-0660 — Add native Core HTTPS serving beyond the existing supported TLS reverse-proxy deployment.
- [ ] WMI-0661 — Custom certificates.
- [ ] WMI-0662 — Self-signed certificate support.
- [ ] WMI-0665 — Environment-specific security restrictions.

### Deployment methods for Portainer itself
- [ ] WMI-0668 — Docker Swarm.
- [ ] WMI-0670 — Helm.
- [ ] WMI-0671 — Kubernetes YAML manifests.
- [ ] WMI-0672 — Package supported native server deployment for Linux, Windows and macOS; backup-agent OS/architecture support is tracked separately at WMI-1104.

### Business support / commercial features
- [ ] WMI-0675 — Business Edition licensing.
- [ ] WMI-0676 — First three BE nodes currently available under Portainer's free three-node offering.

## Windmill — remaining features

Researched on 2026-10-08 from [Windmill](https://www.windmill.dev/), its [documentation](https://www.windmill.dev/docs) and [edition comparison](https://www.windmill.dev/pricing). Reconciled against WeManageIt's completed modules on 2026-10-08. Existing capabilities and duplicate scopes have been removed or narrowed to their unfinished extensions; retired IDs are recorded in FEATURE-RECONCILIATION.md.

**Edition and maturity key:** `EE` identifies features documented for Enterprise (cloud availability can differ); `Self-hosted` identifies deployment-specific capabilities. Unmarked entries are not a promise of availability in every plan. Community quotas and commercial entitlements vary; consult the linked edition comparison. Alpha, beta and legacy labels reflect the current documentation. Categories cover documented product capabilities rather than every third-party integration, API method or configuration field.

### Low-code applications — legacy, still supported

- [ ] WMI-0811 — Build internal interfaces with drag-and-drop components.
- [ ] WMI-0812 — Move, resize and nest components in containers.
- [ ] WMI-0813 — Connect component inputs to other component outputs.
- [ ] WMI-0814 — Bind components to scripts and flows.
- [ ] WMI-0815 — Run background queries on refresh or input changes.
- [ ] WMI-0816 — Manage client-side state with frontend scripts.
- [ ] WMI-0817 — Access user, workspace and URL context in apps.
- [ ] WMI-0818 — Inspect component state and runnable outputs.
- [ ] WMI-0819 — Style individual components.
- [ ] WMI-0820 — EE: apply global app CSS.
- [ ] WMI-0821 — EE: import custom React components.
- [ ] WMI-0822 — EE: deliver scheduled PNG/PDF app reports.
- [ ] WMI-0823 — EE: configure a workspace default app.

Sources: [Windmill documentation](https://www.windmill.dev/docs/apps/app_editor).

### AI-assisted development and sessions — beta where indicated

- [ ] WMI-0824 — Generate and edit scripts with AI assistance.
- [ ] WMI-0825 — Generate and edit workflows with AI assistance.
- [ ] WMI-0826 — Generate and edit full-code applications with AI assistance.
- [ ] WMI-0827 — Beta: pair an AI session with live previews.
- [ ] WMI-0828 — Beta: bind sessions to a workspace or workspace fork.
- [ ] WMI-0829 — Beta: maintain multiple sessions and switch between them.
- [ ] WMI-0830 — Beta: test generated work through background preview jobs.
- [ ] WMI-0831 — Beta: review AI-created drafts before deployment.
- [ ] WMI-0832 — Attach images and text files to AI conversations.
- [ ] WMI-0833 — Configure AI model providers and credentials.
- [ ] WMI-0834 — Track AI usage and cost by user and model.
- [ ] WMI-0835 — Provide workspace-specific tools, integrations and skills to AI.
- [ ] WMI-0836 — Allow administrators to hide AI sessions for a workspace.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/core_concepts/ai_sessions); [Windmill overview](https://www.windmill.dev/).

### AI agents and model tools

- [ ] WMI-0837 — Add AI agent steps to workflows.
- [ ] WMI-0838 — Select among supported hosted AI providers.
- [ ] WMI-0839 — Use custom OpenAI-compatible model endpoints.
- [ ] WMI-0840 — Configure system prompts and dynamic user messages.
- [ ] WMI-0841 — Adjust reasoning effort for models that support it.
- [ ] WMI-0842 — Expose inline, workspace and Hub scripts as agent tools.
- [ ] WMI-0843 — Use nested agents as tools within the documented nesting limit.
- [ ] WMI-0844 — Connect streamable HTTP MCP servers as tools.
- [ ] WMI-0845 — Filter MCP tools by inclusion or exclusion.
- [ ] WMI-0846 — Choose enabled tools dynamically per run.
- [ ] WMI-0847 — Use provider-native web search where supported.
- [ ] WMI-0848 — Require structured output using JSON Schema.
- [ ] WMI-0849 — Maintain automatic or caller-supplied conversation memory.
- [ ] WMI-0850 — Stream tokens and tool execution events.
- [ ] WMI-0851 — Generate images on supported providers with configured storage.
- [ ] WMI-0852 — Save reusable agent configurations.

Sources: [Windmill documentation](https://www.windmill.dev/docs/core_concepts/ai_agents).

### AI agent evaluations — beta

- [ ] WMI-0853 — Attach evaluation datasets to reusable agents.
- [ ] WMI-0854 — Maintain input cases and optional expected answers.
- [ ] WMI-0855 — Score agent runs with AI judges.
- [ ] WMI-0856 — Score agent runs with custom code.
- [ ] WMI-0857 — Evaluate deployed agents or current editor changes.
- [ ] WMI-0858 — Retain evaluation run history.
- [ ] WMI-0859 — Compare evaluation runs after agent changes.
- [ ] WMI-0860 — Inspect per-case tool calls, errors, duration and token metrics.

Sources: [Windmill documentation](https://www.windmill.dev/docs/core_concepts/ai_agent_evals).

### AI sandboxes and persistent agent state

- [ ] WMI-0861 — Execute filesystem-based coding agents inside isolated jobs.
- [ ] WMI-0862 — Use sandbox templates from script and flow editors.
- [ ] WMI-0863 — Mount persistent volumes for agent memory and sessions.
- [ ] WMI-0864 — Synchronize generated artifacts to object storage.
- [ ] WMI-0865 — Run agent SDKs, command-line tools or custom agent code.
- [ ] WMI-0866 — Reuse sandboxed agent steps within larger workflows.

Sources: [Windmill documentation](https://www.windmill.dev/docs/core_concepts/ai_sandbox).

### Data tables and database tooling

- [ ] WMI-0867 — Configure workspace-scoped PostgreSQL-backed data tables.
- [ ] WMI-0868 — Manage database credentials centrally.
- [ ] WMI-0869 — Query data tables from scripts, flows and apps.
- [ ] WMI-0870 — Use parameterized queries through client helpers.
- [ ] WMI-0871 — Explore table schemas and data in Database Studio.
- [ ] WMI-0872 — Edit rows through Database Studio.
- [ ] WMI-0873 — Manage database schemas through the visual interface.
- [ ] WMI-0874 — Organize tables with schemas and configurable search paths.
- [ ] WMI-0875 — Track data-table reads and writes as assets.

Sources: [Windmill documentation](https://www.windmill.dev/platform/datatables).

### Data pipelines and asset orchestration — alpha

- [ ] WMI-0876 — Build pipelines from annotated scripts in a folder.
- [ ] WMI-0877 — Infer execution dependencies from asset reads and writes.
- [ ] WMI-0878 — Trigger downstream consumers when assets are produced.
- [ ] WMI-0879 — Visualize scripts, datasets and lineage as a pipeline graph.
- [ ] WMI-0881 — Transform datasets with DuckDB.
- [ ] WMI-0882 — Materialize DuckLake tables with replace, merge or append behavior.
- [ ] WMI-0883 — Capture materialization snapshots and row counts.
- [ ] WMI-0884 — Query earlier table snapshots and roll back data versions.
- [ ] WMI-0885 — Track historical row versions with SCD2.
- [ ] WMI-0886 — Infer column-level lineage from SQL.
- [ ] WMI-0887 — Validate data with uniqueness, null, value and relationship tests.
- [ ] WMI-0888 — Capture schemas and validate consumer contracts.
- [ ] WMI-0889 — Partition pipelines by time or key.
- [ ] WMI-0890 — EE: backfill ranges of partitions.
- [ ] WMI-0891 — Share reusable DuckDB macro libraries.
- [ ] WMI-0892 — Declare canonical measures and dimensions.
- [ ] WMI-0893 — Display asset freshness.
- [ ] WMI-0894 — EE: automatically refresh stale pipeline assets.
- [ ] WMI-0895 — EE: roll back materializations when publication data tests fail.

Sources: [Windmill documentation](https://www.windmill.dev/docs/core_concepts/pipelines).

### dbt and external data processing

- [ ] WMI-0896 — Import existing dbt projects for execution on workers.
- [ ] WMI-0897 — Track dbt models and their lineage.
- [ ] WMI-0898 — Refresh a dbt project's model graph from the editor.
- [ ] WMI-0899 — Connect external SQL databases and warehouses through resources.
- [ ] WMI-0900 — Use external NoSQL and key-value stores from scripts.
- [ ] WMI-0901 — EE: stream native SQL results to S3.
- [ ] WMI-0902 — EE: pass S3 files into native SQL scripts.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/getting_started/scripts_quickstart/dbt); [Windmill documentation 2](https://www.windmill.dev/docs/core_concepts/sql_to_s3_streaming); [Windmill documentation 3](https://www.windmill.dev/docs/core_concepts/persistent_storage/structured_databases); [Windmill documentation 4](https://www.windmill.dev/docs/core_concepts/persistent_storage/key_value_stores).

### Object storage, files and volumes

- [ ] WMI-0903 — Configure workspace object storage.
- [ ] WMI-0904 — Store large files in Amazon S3.
- [ ] WMI-0905 — Use S3-compatible stores such as R2 and MinIO.
- [ ] WMI-0906 — Use Azure Blob Storage.
- [ ] WMI-0907 — Use Google Cloud Storage.
- [ ] WMI-0908 — Pass file references between scripts, workflows and apps.
- [ ] WMI-0909 — Handle binary inputs and outputs.
- [ ] WMI-0910 — Persist files between jobs with named volumes.
- [ ] WMI-0911 — Track stored objects as assets.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/core_concepts/persistent_storage/large_data_files); [Windmill documentation 2](https://www.windmill.dev/docs/core_concepts/files_binary_data); [Windmill documentation 3](https://www.windmill.dev/docs/core_concepts/volumes).

### Resources, integrations and secrets

- [ ] WMI-0912 — Define reusable typed connection resources.
- [ ] WMI-0913 — Describe custom resource types with JSON Schema.
- [ ] WMI-0914 — Reuse integration credentials across scripts, flows and apps.
- [ ] WMI-0915 — Import resource types and integration scripts from Windmill Hub.
- [ ] WMI-0919 — Resolve resources and secrets through client libraries.
- [ ] WMI-0920 — Mask supported secret values in persisted job logs.
- [ ] WMI-0921 — Configure and rotate workspace encryption keys.
- [ ] WMI-0922 — EE: use HashiCorp Vault as an external secret backend.
- [ ] WMI-0923 — EE: use Azure Key Vault as an external secret backend.
- [ ] WMI-0924 — EE: use AWS Secrets Manager as an external secret backend.
- [ ] WMI-0925 — Self-hosted EE: authenticate to RDS/Aurora using AWS IAM.
- [ ] WMI-0926 — Self-hosted EE: authenticate to Azure PostgreSQL/MS SQL using Entra ID.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/core_concepts/resources_and_types); [Windmill documentation 2](https://www.windmill.dev/docs/core_concepts/variables_and_secrets); [Windmill documentation 3](https://www.windmill.dev/docs/core_concepts/workspace_secret_encryption).

### Identity, permissions and application access

- [ ] WMI-0927 — Manage instance superadmin and devops roles.
- [ ] WMI-0928 — Manage workspace admin, developer and operator roles.
- [ ] WMI-0930 — Apply granular folder and item permissions.
- [ ] WMI-0935 — Authenticate with SAML using maintained protocol libraries, validated signatures/issuer/audience/destination and bounded assertion replay protection, metadata/certificate rotation and compatibility tests; apply the shared provisioning, mapping and assurance policies. Source product labels this EE; no WeManageIt licensing gate is implied.
- [ ] WMI-0936 — Provision users and synchronize groups through SCIM 2.0 with scoped connector credentials, stable external IDs, idempotent create/update/PATCH, deactivation, pagination and reconciliation. Define attribute/membership ownership and partial-failure handling; reuse lifecycle revocation in WMI-1155 rather than creating a second offboarding path. Source product EE label does not imply a WeManageIt licensing gate.
- [ ] WMI-0937 — Assign instance roles through instance groups using the shared provider-to-team/role mapping engine (WMI-1148–1151); preserve privilege ceilings, explicit ownership and approval of administrative mappings. Source product EE label does not imply a WeManageIt licensing gate.
- [ ] WMI-0938 — Create scoped service accounts with an accountable owner, purpose, expiry, last-used metadata, independent suspension/revocation and credential rotation with bounded overlap; distinguish automation identities from personal accounts and apply existing secret/audit controls. Source product EE label does not imply a WeManageIt licensing gate.
- [ ] WMI-0939 — Authenticate external callers using explicitly trusted signed JWT issuers, algorithms, audience and subject constraints with bounded lifetimes and key rotation; never accept arbitrary IdP ID tokens as API credentials. Apply scoped authorization and revocation policy. Source product EE label does not imply a WeManageIt licensing gate.
- [ ] WMI-0940 — Support identity-provider-authenticated guest application users.
- [ ] WMI-0941 — Support short-lived OIDC workload federation for CI/CD with exact issuer/audience/subject restrictions and provider-specific repository, branch and environment conditions; prevent untrusted fork workflows from receiving privileged access and reuse WMI-0938 service-account scopes.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/core_concepts/roles_and_permissions); [Windmill documentation 2](https://www.windmill.dev/docs/advanced/setup_oauth); [Windmill documentation 3](https://www.windmill.dev/docs/advanced/saml_and_scim); [Windmill documentation 4](https://www.windmill.dev/docs/core_concepts/user_tokens); [Windmill documentation 5](https://www.windmill.dev/docs/advanced/external_auth_with_jwt); [Windmill documentation 6](https://www.windmill.dev/docs/core_concepts/oidc).

### Metrics, tracing, error handling and alerts

- [ ] WMI-1012 — EE: monitor queue delay and worker concurrency.
- [ ] WMI-1013 — Export Prometheus counters/histograms for HTTP requests, job counts/duration, agent connectivity, runtime/process health and backup outcomes; document scrape access controls.
- [ ] WMI-1014 — EE: trace outbound HTTP requests.
- [ ] WMI-1015 — EE: export traces and logs through OpenTelemetry.
- [ ] WMI-1016 — EE: archive service logs in S3.
- [ ] WMI-1017 — EE: configure workspace-wide error handlers.
- [ ] WMI-1019 — EE: report critical instance and worker failures.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/misc/guides/otel); [Windmill documentation 2](https://www.windmill.dev/docs/core_concepts/error_handling); [Windmill documentation 3](https://www.windmill.dev/docs/core_concepts/critical_alerts).

### Audit, isolation and security controls

- [ ] WMI-1022 — Extend audit filtering with actor, resource, event and time-range filters beyond existing paginated activity history.
- [ ] WMI-1024 — Isolate script execution with supported process sandboxing.
- [ ] WMI-1025 — Configure sandbox filesystem and network access.
- [ ] WMI-1026 — Run workloads inside configured container sandboxes.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/core_concepts/audit_logs); [Windmill documentation 2](https://www.windmill.dev/docs/advanced/security_isolation); [Windmill documentation 3](https://www.windmill.dev/docs/core_concepts/ai_sandbox).

### Hosting and infrastructure administration

- [ ] WMI-1028 — Use the managed Windmill Cloud service.
- [ ] WMI-1031 — Deploy on AWS container infrastructure such as Fargate.
- [ ] WMI-1032 — Operate separate server and worker processes.
- [ ] WMI-1034 — Scale server replicas independently of workers.
- [ ] WMI-1035 — Configure high availability with PostgreSQL replication and failover.
- [ ] WMI-1036 — Add instance-superadmin configuration across workspaces; single-workspace settings already exist.
- [ ] WMI-1037 — Declare instance and worker configuration as YAML.
- [ ] WMI-1038 — Apply infrastructure configuration through the CLI.
- [ ] WMI-1039 — Manage declarative configuration with a Kubernetes operator.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/advanced/self_host); [Windmill documentation 2](https://www.windmill.dev/docs/core_concepts/infrastructure_as_code); [Windmill documentation 3](https://www.windmill.dev/docs/advanced/high_availability).

### Hub, branding and commercial offerings

- [ ] WMI-1041 — Discover reusable community scripts, flows, apps and resource types.
- [ ] WMI-1042 — Publish reusable components to Windmill Hub.
- [ ] WMI-1043 — EE: operate a private Hub for approved internal components.
- [ ] WMI-1044 — EE: white-label Windmill, subject to the commercial offering.
- [ ] WMI-1046 — Evaluate optional commercial onboarding/support offerings; upstream Enterprise licensing is source context, not a WeManageIt feature-paywall requirement.
- [ ] WMI-1048 — Access Windmill's SOC 2 Type II report through its commercial offering.

Sources: [Windmill documentation 1](https://www.windmill.dev/docs/misc/share_on_hub); [Windmill documentation 2](https://www.windmill.dev/docs/core_concepts/private_hub); [Edition comparison](https://www.windmill.dev/pricing).

## Websites workspace — remaining features

Planned on 2026-10-12 from the [Websites design concept](design/websites/README.md) and [PRODUCT.md](../PRODUCT.md). A new Websites area lets a team edit a website they already run: Git holds the source, a WeManageIt-managed container runs the built image, and every published change is one reviewed commit and one redeployed image. Sites keep their own framework, components and styling; nothing is converted to a builder format, and WeManageIt never renders a site with its own templates. The first target is WeHostIt's public site (a Vite + React SPA built by GitLab CI). WMI-extension requirements; no upstream product parity is implied. Reuse the existing Git repositories and credentials, commits, image builds, registries, containers and Compose deployments, Jobs & Executions, approvals, workspaces and alerts rather than duplicating them.

- [ ] WMI-1186 — Redeploy Compose services, not only standalone containers, and check the site over HTTP as well as the container's health.

### Preview

- [ ] WMI-1181 — Show Live and Draft side by side: Live is a preview of the deployed commit and Draft a preview of the draft, both built from the site's own source. Scroll them together, outline changed regions with old → new values, zoom, and switch between them on phones.
- [ ] WMI-1182 — Build previews with the existing image builds on an agent and run them as short-lived preview containers with a time-to-live, no production secrets and an isolated preview origin without management cookies; show build progress and failures truthfully.
- [ ] WMI-1183 — Map preview regions to content fields through `data-wmi-field` attributes emitted by the site, and compare rendered routes between two builds so content extraction and other refactors can prove they changed nothing visible.

### Validation

- [ ] WMI-1189 — Add browser tests for the Websites UI flows (API, permissions, publishing, releases and extraction are covered by `TestWebsites` and unit tests).
- [ ] WEBSITES-LIVE — Onboard WeHostIt's public site end to end: extraction review, content and price edits, review, publish, CI image, redeploy by commit tag, release history and a failed-build path, without changing anything outside the reviewed changes.

## CVE discovery, prioritization and mitigation — remaining features

Arkeep's [roadmap](https://github.com/arkeep-io/arkeep/blob/e00713feb7b636f2110282196937b8c835d09670/README.md#roadmap) proposes CVE correlation and AI advice; it does not establish a shipped vulnerability scanner or remediation system. WMI-1109 and WMI-1124 carry that roadmap intent. The other items below are **WMI-extension** requirements for the complete solution requested here. A newer image digest, a successful redeploy, or this repository's CI SAST report is not proof that a managed workload's CVEs are fixed.

### Acceptance gates

- [ ] CVE-LIVE — Validate authorized scans and reviewed mitigation on real host/package and container ecosystems, including changed tags/digests, private registries, updates requiring reboot, restored application data and finding closure after rescanning.

## Identity, access management and Pangolin role mapping — remaining features

Planned expansion reviewed on 2026-10-09 against [current authentication](AUTHENTICATION.md) and the sources below. Multiple configured providers, explicit linked identities, OAuth/OIDC, LDAPS synchronization, TOTP, WebAuthn second factors, recovery codes and revocable API keys already exist; extend them rather than introducing duplicate authentication systems. All requirements below remain unfinished. Deliver provider mapping and scoped authorization first, lifecycle/session enforcement second, then temporary elevation and workload federation.

Canonical dependencies remain teams/RBAC WMI-0232–0247, role scopes WMI-0927–0930, SAML WMI-0935, SCIM WMI-0936, instance-group assignment WMI-0937, service accounts WMI-0938, JWT/workload federation WMI-0939/WMI-0941, password recovery WMI-1100, MFA administration WMI-1128 and audit WMI-0226–0227. These entries were expanded in place where appropriate. Source-product EE labels do not establish licensing restrictions for WeManageIt; actual Pangolin edition limits must still be respected.

### Provider administration and trustworthy mapping

- [ ] WMI-1145 — Expand existing multi-IdP administration with multiple tenants/realms of the same provider type, friendly names/icons/order, optional default selection and email-domain sign-in routing. Treat routing only as a convenience, not identity evidence; retain explicit issuer/provider namespaces and account linking without email-based merging.
- [ ] WMI-1146 — Add per-provider invitation, registration/JIT provisioning, approval, allowed-tenant/organization and selected-team SSO-enforcement policies, with restricted initial access. Require proof through the configured provider; preserve separately controlled emergency access and prevent alternate linked login methods from bypassing policy.
- [ ] WMI-1147 — Provide a test-before-enable provider flow, redacted claim diagnostics, health/last-success/sync status, known credential-expiry warnings and safe secret/certificate rotation. Support reviewed provider migration with explicit identity remapping, impact preview and rollback; never silently reinterpret existing subject identifiers.
- [ ] WMI-1148 — Map trusted provider groups/claims and directory groups to existing WeManageIt teams, scoped roles and permissions using fixed assignments, a visual rule builder and optional bounded declarative expressions. Support claim-path/type validation, stable group IDs, provider-specific nested-group/overage handling and explicit deny/no-access defaults; no arbitrary executable mapping code. (Instance roles from exact group identifiers are delivered by WMI-1200; teams, scoped roles and the visual rule builder remain.)
- [ ] WMI-1149 — Define deterministic mapping precedence, combination/conflict rules, source-specific grant ownership and administrator-configured privilege ceilings. Require separate approval for identity-administration grants and prevent self-escalation through mapping edits, delegated administration or linking a weaker provider; never copy an external role named Admin into global administration implicitly.
- [ ] WMI-1150 — Preview and simulate mappings against redacted real or synthetic claims, show matched rules and effective grants, validate missing targets and show the affected-user diff before apply. Version mapping policy with audit and rollback; a malformed or incomplete group result must not be mistaken for an authoritative empty membership set. (Simulation with synthetic groups and the affected-user diff are delivered by WMI-1200; redacted real-claim capture remains.)
- [ ] WMI-1151 — Reevaluate provider-managed grants at login and supported synchronization/revocation events with bounded entitlement freshness. Remove only grants owned by the authoritative source, preserve explicitly authorized manual grants, distinguish stale/unavailable evidence from verified removal and prevent stale privilege from surviving indefinitely; apply session/credential invalidation through WMI-1155/WMI-1159.
- [ ] WMI-1152 — Add effective-access inspectors answering what a user can do and who can access a resource, with provider/team/rule/manual-grant provenance, scope, expiry and explicit restrictions. Reuse WMI-0235–0247 permissions and enforce the same decisions on HTTP, WebSocket, CLI and execution dispatch, not just hidden UI controls. (Per-user explanations are delivered by WMI-1201; who-can-access-a-resource remains.)

### User lifecycle and delegated administration

- [ ] WMI-1153 — Provide a unified user detail view for account state, owner, linked identities, teams, effective grants, MFA enrollment, sessions, API/service credentials and access history; distinguish pending, active, suspended, disabled and deleted states, and enforce scoped administrative visibility.
- [ ] WMI-1154 — Add expiring invitations with predefined scoped access, contractor expiry, dormant-account reporting and recurring owner/manager access reviews with auditable retain/revoke decisions. Reuse provider provisioning and SCIM instead of duplicating account creation.
- [ ] WMI-1155 — Implement reviewed bulk suspension/offboarding with an impact preview, ownership transfer for schedules/repositories/automations, session/API-key/pending-login revocation and removal of delegated access. Define provider authority over one linked login versus the whole account, address active terminals/streams and queued/running jobs explicitly, and do not let another provider silently recreate or reactivate an offboarded account.

### Authentication assurance, sessions and recovery

- [ ] WMI-1156 — Extend WebAuthn from second factors to passwordless primary sign-in with discoverable credentials, user verification, multiple named authenticators, enrollment/removal policies and tested recovery; preserve RP-ID/origin binding and existing recent-authentication protections.
- [ ] WMI-1157 — Enforce MFA/authentication-strength policies by team, role and sensitive action, including phishing-resistant methods for selected privileges. Interpret validated IdP acr/amr/auth_time only through an explicit per-provider trust policy; missing/untrusted assurance requires a local step-up or denial, never an assumption that SSO satisfied MFA.
- [ ] WMI-1158 — Add in-app step-up authentication for authentication-policy edits, privileged grants, MFA/recovery changes, destructive restores and other configured sensitive operations. Bind a short-lived proof to the intended operation and reject stale/replayed proofs; replace the current full sign-out/sign-in requirement where safe.
- [ ] WMI-1159 — Add user/admin session and device views, individual/all-session revocation, configurable idle/absolute lifetimes and session rotation after authentication or privilege changes. Integrate supported IdP logout/revocation signals with replay validation and bounded reauthentication when signals are unavailable; apply revoked grants to long-lived streams and cached authorization decisions. (Session listing and revocation are delivered by WMI-1201; device views, configurable lifetimes and rotation remain.)
- [ ] WMI-1160 — Extend existing notifications and audit with new-factor/recovery/linking/privilege-change alerts, suspicious sign-in events and actionable identity-security summaries for excessive privilege, dormant accounts, missing MFA, stale sync and unused credentials. Record before/after policy and approval evidence with redaction and retention; do not create another notification pipeline.
- [ ] WMI-1161 — Add scoped, time-limited privileged-access requests with justification, independent approval, step-up, automatic expiry and usage evidence; support two-person approval for configured critical operations, disallow self-approval and define expiry behavior for existing terminals, streams and queued/running work.
- [ ] WMI-1162 — Define audited emergency local-account policy and provider-outage recovery with alerts on emergency use, tested credentials/factors and safeguards against removing the last recoverable administrator. Test recovery independently of Pangolin and the IdP; outages must never automatically disable authentication requirements. Reuse WMI-1100/WMI-1128 for password and MFA recovery controls.

### Pangolin organization and role alignment

Use a shared upstream IdP as the preferred identity authority, with independently enforced application and network permissions. Pangolin's own IdP mapping can remain authoritative. Direct Pangolin-role import or WeManageIt-managed export is an explicit connector mode requiring supported API operations; Pangolin is not assumed to issue OIDC identities or trusted authorization headers to WeManageIt.

- [ ] WMI-1163 — Maintain reviewed, organization-scoped identity/role bindings between the upstream IdP, WeManageIt teams/scoped roles and Pangolin organization roles/resource grants. Prefer stable identifiers and explicitly verified subject correspondence; pairwise subjects may differ between clients, so require supported correlation or approved linking rather than email/name equality. Display network reachability separately from WeManageIt action permission.
- [ ] WMI-1164 — Support capability-gated mapping modes: shared-IdP alignment with read-only drift reporting, Pangolin-authoritative role import through authenticated server-side API lookup, or explicit WeManageIt-managed Pangolin assignment. Select one owner per grant, constrain imported privileges and managed objects, and reject circular/bidirectional reconciliation that can recreate revoked access; integrate WMI-1131/WMI-1137.
- [ ] WMI-1165 — Preview IdP claim/group → Pangolin organization/role → resource access alongside the corresponding WeManageIt grants. Validate existing target roles and exact role names, handle rename/delete and unmatched results explicitly, and gate multiple-role assignments on actual edition support. Do not silently broaden access or select an arbitrary role when a single-role edition cannot represent the mapping; offer a reviewed supported alternative or block apply.
- [ ] WMI-1166 — Reconcile grants through existing jobs with before/after evidence, bounded retries and partial-failure reporting; distinguish Pangolin IdP mappings reevaluated at login from continuously refreshed entitlements. Coordinate membership removal, temporary elevation expiry and user suspension across systems, measure revocation delay and expose unsupported session/client revocation rather than claiming immediate termination. Removing one organization membership must not delete the global Pangolin user or unrelated memberships.
- [ ] WMI-1167 — Restrict Pangolin role/resource-policy administration to explicitly authorized WeManageIt scopes and connector permissions; validate organization boundaries, cross-provider collisions, role-union expansion and raw TCP/UDP limitations. Never grant WeManageIt administration from a Pangolin login, same-named role, unvalidated claim or forwarded header; reconcile emergency containment with the configured IdP/blueprint owner so login or GitOps cannot undo it.

### Validation and deployment acceptance

- [ ] WMI-1168 — Extend authentication/authorization tests for multi-provider collisions/linking, privilege escalation, role precedence, nested/overage/missing claims, malformed mapping expressions, stale entitlement, SCIM replay/partial failure, offboarding, assurance bypass, step-up replay, session revocation, temporary-elevation expiry and emergency recovery. Add Pangolin contract tests for organization isolation, edition limits, missing/renamed roles, competing owners and partial cross-system revocation; reuse WMI-1144 connector fixtures.
- [ ] IAM-LIVE — Verify representative real OIDC/SAML providers, LDAPS and SCIM, multiple tenants/providers, group removal and offboarding during active sessions, hardware passkeys, assurance claims, IdP outage, temporary elevation and recovery. Exercise supported Pangolin editions with shared-IdP, import/export ownership modes, role changes at login, network/application permission differences and measured revocation latency. Cross-reference existing authentication acceptance and PANGOLIN-LIVE; document unsupported provider/edition behavior without claiming fixture-only interoperability.

Sources: [Pangolin users and roles](https://docs.pangolin.net/manage/access-control/create-user), [Pangolin IdP provisioning and role mappings](https://docs.pangolin.net/manage/identity-providers/auto-provisioning), [Pangolin Integration API](https://docs.pangolin.net/manage/integration-api), [OIDC Core](https://openid.net/specs/openid-connect-core-1_0-18.html), [SCIM 2.0](https://www.rfc-editor.org/info/rfc7644/), [OWASP session management](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html), [OWASP MFA guidance](https://cheatsheetseries.owasp.org/cheatsheets/Multifactor_Authentication_Cheat_Sheet.html).
