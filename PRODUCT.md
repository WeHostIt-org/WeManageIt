# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

- **WeHostIt's own staff**, running WeHostIt's hosting infrastructure day to day.
- **Self-hosters and homelab operators**, running it on their own servers as a free alternative to Komodo and Portainer.
- **Small IT and managed-service teams**, looking after many servers, often for several customers.

All of them are infrastructure operators working on real servers, containers, deployments, backups and automation. Access is by role: administrators, operators and viewers, with server-enforced checks.

## Product Purpose

WeManageIt is a self-hosted platform for managing servers and containers. It replaces Komodo and Portainer, and every feature of both is in scope. One Core server provides the web UI and API, and outbound agents run on the managed hosts. Success means an operator can deploy, observe, protect, recover and automate their infrastructure from one tool, without hand-editing configuration files.

## Positioning

- **One place for everything:** containers and Compose stacks, monitoring and alerts, backups and recovery, vulnerability scanning and remediation, automation (Actions, Procedures, Flows, schedules, triggers, apps), GitOps, and integrations such as Proxmox, Kubernetes and Pangolin, in one tool instead of several.
- **Free with no tiers:** AGPL-3.0-only, with no paid features and nothing held back for an enterprise edition.

## Operating Context

- Installed with Docker Compose and PostgreSQL. It can also be installed in the browser as an app.
- Usually reached through an HTTPS reverse proxy (Pangolin is supported).
- Managed hosts connect outward to Core through agents with mutual TLS and per-host certificates.
- Work runs as queued jobs and executions with live logs.
- Risky changes go through reviewed plans, approvals, maintenance windows, rollback and audit history.
- Also usable through the `wmi` CLI, the OpenAPI API, client libraries, MCP and Git-backed definitions.

## Capabilities and Constraints

- Every setting is configurable in the UI; operators should not need to hand-edit configuration files.
- Features are built as modules so the codebase stays easy to review.
- Docker is the primary engine. Podman compatibility is not established.
- Feature coverage and live-verification status are tracked in `docs/FEATURE-CHECKLIST.md` and `docs/VERIFICATION.md`. Live deployment testing is still outstanding for many features, so docs and UI must not claim live-verified support for them.

## Brand Commitments

- The name is **WeManageIt**, made by WeHostIt. The README tagline is "Infrastructure, together."
- The interface is meant to be modern, friendly and usable.

## Evidence on Hand

- No testimonials, customer names, usage numbers or public marketing site exist yet. Never invent them.
- Real product evidence: feature documentation in `docs/`, screenshots in `docs/screenshots/`, design references in `docs/design/`, and the verification record in `docs/VERIFICATION.md`.

## Product Principles

1. **Consolidate, don't fragment.** Extend existing modules (jobs, permissions, secrets, audit, alerts) rather than adding parallel systems.
2. **The UI is the configuration.** Every capability is reachable and settable in the interface.
3. **Safe change over fast change.** Show plans before acting, keep rollback paths, and never overstate certainty about state or verification.
4. **Free means complete.** No feature is held back or crippled.

## Accessibility & Inclusion

Existing commitments to preserve:
- **Reading:** Comfortable, Compact and Larger text presets in rem units; browser zoom and font defaults are respected.
- **Contrast:** standard, high and device contrast, plus a high-contrast theme.
- **Motion:** a reduced-motion preference, with the OS setting always taking precedence.
- **Readability:** extra reading spacing and underlined links.
- **Keyboard:** navigation works throughout.
- **Tables:** stay scrollable at larger text sizes.
