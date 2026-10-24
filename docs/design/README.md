# Design library

Versioned design references for WeManageIt. Start with [DESIGN.md](../../DESIGN.md) for the shared visual system and the [Automation design plan](../AUTOMATION-DESIGN-PLAN.md) for future workspace implementation.

Download or clone the repository and open the HTML prototypes directly in a browser. They are self-contained; no installation, backend, credentials or build is required. GitLab may display source instead of running HTML. Never enter real credentials or secrets into a preview.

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

## Maintenance

Keep editable HTML beside its PNG exports and update them together. Use relative links so the library works after cloning; do not reference temporary files or developer-machine paths. Keep previews separate from production routes and from the actual application screenshots in ../screenshots. Sample data must stay fictional and actions must remain simulated.

Earlier concept studies (the Automation studio, product-area navigation, reading clarity and the first Graphite theme screenshots) were removed once their designs shipped or were superseded by the Graphite evolution package; they remain in Git history.

## Plugin API 6

[plugin-api-6.md](plugin-api-6.md) merges the API 6 needs of the network, storage, cloud, security and migration plugin designs and of the service map, search, dashboard, observability and compliance designs into one numbered list: workspace-owned connections and scopes, approval-gated handlers, credentials Core holds, pinned WebSockets, the Core-to-plugin call path, import providers, and plugin assets, search documents, facts and alerts for Core's own features, with the security model and the phase plan.
