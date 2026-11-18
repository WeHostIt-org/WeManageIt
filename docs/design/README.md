# Design library

Versioned design references for WeManageIt. Start with [DESIGN.md](../../DESIGN.md) for the shared visual system and the [Automation design plan](../AUTOMATION-DESIGN-PLAN.md), which the Automation workspace was built from.

The designs are history: each records what was planned when it was approved. The status line under each title says whether it is built, in which release, and where the user documentation is.

Download or clone the repository and open the HTML prototypes directly in a browser. They are self-contained; no installation, backend, credentials or build is required. GitLab may display source instead of running HTML. Never enter real credentials or secrets into a preview.

## Status at a glance

| Design | Status | User docs |
|---|---|---|
| [Graphite evolution](graphite-evolution/README.md) | Built (v1.10.1) | [DESIGN.md](../../DESIGN.md) |
| [Automation design notes](automation/README.md) | Partly built: resources, storage, data tables and pipelines (v1.19.0); low-code apps, AI and the component catalog not built | [Automation workspaces](../WORKSPACES.md) |
| [Websites editor](websites/README.md) | Built (v1.10.0, extended in v1.19.0) | [Websites](../WEBSITES.md) |
| [Status monitoring](status-monitoring.md) | Built (v1.18.0 to v1.18.5), except Web Push | [Status](../STATUS.md) |
| [Dashboard workspace](dashboard-workspace.md) | Built (v1.19.0) | [Dashboards](../DASHBOARDS.md) |
| [Vulnerability remediation](vulnerability-remediation.md) | Built (v1.18.0 and v1.18.1) | [Vulnerabilities](../VULNERABILITIES.md#fixes-for-findings) |
| [Platform](platform.md) | Built (v1.19.0) | [Deploying Core](../DEPLOYMENT.md) |
| [Backup sources and restore](backup-sources-and-restore.md) | Built (v1.17.2) | [Backup policies](../BACKUP-POLICIES.md#containers-and-whole-machines) |
| [Encryption in transit](encryption-in-transit.md) | Built (v1.17.2) | [TLS](../TLS.md#encryption-status) |
| [Plugin API 3](plugin-api-3.md) | Built (v1.15.0) | [Plugins](../PLUGINS.md#extending-wemanageit-api-3) |
| [Plugin API 4](plugin-api-4.md) | Built (v1.15.0) | [Plugins](../PLUGINS.md#large-integrations-api-4) |
| [Plugin API 5](plugin-api-5.md) | Built (v1.17.2) | [Plugins](../PLUGINS.md#richer-forms-and-large-directories-api-5) |
| [Plugin API 6](plugin-api-6.md) | Partly built (v1.20.0); items marked *later* are not | [Plugins](../PLUGINS.md#plugins-inside-core-api-6) |
| [Plugin API 7](plugin-api-7.md) | Built (Automation v2 MR 12), not yet released | [Plugins](../PLUGINS.md#flow-builder-nodes-api-7) |
| [Incidents and on-call](incidents-oncall.md) | Built (v1.20.0) | [Incidents](../INCIDENTS.md) |
| [Service map and inventory](service-map-inventory.md) | Built (v1.20.0) | [Inventory](../INVENTORY.md) |
| [Search](search.md) | Built (v1.20.0) | [Search](../SEARCH.md) |
| [Compliance and drift](compliance-drift.md) | Built (v1.20.0) | [Compliance](../COMPLIANCE.md) |
| [Git Stack drift](git-stack-drift.md) | Built (v1.22.0) | [Compliance](../COMPLIANCE.md#git-stacks) |
| [Observability](observability-workspace.md) | Built (v1.20.0) | [Observability](../OBSERVABILITY.md) |
| [Observe collectors and Grafana parity](observe-collectors.md) | C1, C6 (Pyroscope) and F1–F3 built (v1.22.0); C2–C5, C7, C8 and G1–G11 planned | [Observability](../OBSERVABILITY.md#collectors) |
| [OpenBao](openbao.md) | Built (v1.22.0, parts a to c); phase (d) not built | [Core add-ons › OpenBao](../ADDONS.md#openbao) |
| [step-ca](step-ca.md) | Built (v1.22.0) | [Core add-ons › step-ca](../ADDONS.md#step-ca) |
| [Teleport](teleport.md) | Built (v1.22.0), except T5 | [Teleport](../TELEPORT.md) |
| [File Sharing](file-sharing.md) | Approved (2026-11-17); F1 (streaming file channel) built, not yet released; F2 onward built on `claude/file-sharing-f2-11`, not yet released; [mockups](file-sharing/index.html) approved | [Files](../FILES.md#via-agent) (F1), [File sharing](../FILE-SHARING.md) |

## Approved Graphite evolution

Start with the [Graphite evolution package](graphite-evolution/README.md) for the expanded six-area design, [Claude implementation prompt](graphite-evolution/CLAUDE-PROMPT.md), [interactive prototype](graphite-evolution/index.html), and [annotated screenshot gallery](graphite-evolution/GALLERY.md). This package records the approved direction and distinguishes current, pending and proposed functionality.

## Automation: Windmill parity

[Automation design notes](automation/README.md) record, one note per section, how the remaining Automation checklist sections (low-code apps, AI, data, storage, resources and the component catalog) are built.

## Websites editor

The [Websites editor concept](websites/README.md) and its [interactive prototype](websites/index.html) (serve it from the repository root so fonts load) cover the Websites area.

## Status: uptime monitoring and status pages

[status-monitoring.md](status-monitoring.md) designs the built-in replacement for Uptime Kuma: the Status workspace, checks from Core and agents with consensus, public status pages with sanitized templates and CSS, custom domains with automatic certificates, the Docker socket proxy and the Uptime Kuma import, with a feature-by-feature checklist and the phase plan.

## Dashboard workspace

[dashboard-workspace.md](dashboard-workspace.md) designs the customizable **Dashboard** area: a widget catalog covering every module and the plugins, a grid engine with layouts per screen size, themes and widget styles within Graphite, sharing with people and teams, JSON import and export, templates, one batched request and one live stream per dashboard, and the phase plan.

## Vulnerability remediation

[Vulnerability remediation](vulnerability-remediation.md) designs fix candidates for findings (newer images, app and plugin releases, distribution packages) and the patch plans that apply them, with approvals, dry runs, rollback and verification.

## Platform: deployment, hosting and observability

[platform.md](platform.md) plans the remaining Platform items: container platforms and native packages, replicas and high availability, instance administration, declarative configuration and the Kubernetes operator; and Prometheus metrics, queue delay, tracing and OpenTelemetry, log archives, workspace error handlers and critical alerts.

## Backup sources and restore

[backup-sources-and-restore.md](backup-sources-and-restore.md) adds container and whole-machine sources to backup policies, with restore alongside, in place, on another server and bare-metal.

## Encryption in transit

[encryption-in-transit.md](encryption-in-transit.md) makes every network path WeManageIt uses encrypted by default, with the Encryption status card for anything still in the clear.

## Plugin APIs 3 to 6

[Plugin API 3](plugin-api-3.md) lets plugins extend Core (storage, schedules, hooks, host functions, contributions), [API 4](plugin-api-4.md) adds what large business integrations need, and [API 5](plugin-api-5.md) adds richer forms and large directories.

[plugin-api-6.md](plugin-api-6.md) merges the API 6 needs of the network, storage, cloud, security and migration plugin designs and of the service map, search, dashboard, observability and compliance designs into one numbered list: workspace-owned connections and scopes, approval-gated handlers, credentials Core holds, pinned WebSockets, the Core-to-plugin call path, import providers, and plugin assets, search documents, facts and alerts for Core's own features, with the security model and the phase plan.

## Core features: incidents, inventory, search, compliance, observability

- [Incidents and on-call](incidents-oncall.md): incidents that group alerts, on-call schedules, escalation policies, paging and post-incident reviews.
- [Service map and inventory](service-map-inventory.md): one inventory of every asset, relationships, ownership, hardware lifecycle, the service map and blast radius.
- [Search](search.md): the Ctrl+K box, the search page, saved searches and search across logs and history.
- [Compliance and drift](compliance-drift.md): benchmarks, policies at deploy time, drift, waivers, remediation and reports.
- [Git Stack drift](git-stack-drift.md): Git Stacks compared with their repository: behind origin, files and env changed on the Server, diffs and Redeploy from Git.
- [Observability](observability-workspace.md): the Observe area with Explore, alert rules, silences, SLOs, data sources, ingestion and telemetry storage, and Grafana-compatible dashboard panels.
- [Observe collectors and Grafana parity](observe-collectors.md): Grafana Alloy as a Core-managed collector (the Alloy Gateway, then edge collectors), a gap analysis against Grafana, and the roadmap including Pyroscope.
- [Teleport](teleport.md): an optional access path: Server terminals through Teleport, Teleport nodes matched to Servers, access requests answered in Approvals and Teleport's audit log in Audit and Observe.

## File Sharing

[file-sharing.md](file-sharing.md) designs the File Sharing workspace (approved 2026-11-17; phase F1 built, not yet released): shares of agent folders, mounts, Docker volumes and remote locations; Share Users and their File Share page; SFTP, SCP, WebDAV and FTPS servers on Core and SMB and NFS through LAN connectors; public links; client connections and Transfer Jobs; and the streaming file channel between Core and agents that comes first.

## Maintenance

Keep editable HTML beside its PNG exports and update them together. Use relative links so the library works after cloning; do not reference temporary files or developer-machine paths. Keep previews separate from production routes and from the actual application screenshots in ../screenshots. Sample data must stay fictional and actions must remain simulated.

Earlier concept studies (the Automation studio, product-area navigation, reading clarity and the first Graphite theme screenshots) were removed once their designs shipped or were superseded by the Graphite evolution package; they remain in Git history.

When a design ships, add or update its status line under the title and its row in [Status at a glance](#status-at-a-glance).
