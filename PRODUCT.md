# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

- **WeHostIt's own staff**, running WeHostIt's hosting infrastructure day to day.
- **Self-hosters and homelab operators**, running it on their own servers as a free alternative to Komodo and Portainer.
- **Small IT and managed-service teams**, looking after many servers, often for several customers.
- **Website editors (Websites workspace):** non-technical staff, such as marketing or support, who keep an existing website's text, prices, images, promotions and pages current. They work in content forms and a live preview, not in code. A technical administrator connects the site, reviews code-level changes and approves publishing.

The first three are infrastructure operators working on real servers, containers, deployments, backups and automation; they own connections, credentials, deployments and approvals. Access is by role: administrators, operators and viewers, refined by groups and per-resource permissions, with server-enforced checks.

## Product Purpose

WeManageIt is a self-hosted platform for managing servers and containers (Go, React/TypeScript, PostgreSQL). It replaces Komodo and Portainer, and every feature of both is in scope. One Core server provides the web UI and API, and outbound agents run on the managed hosts. Success means an operator can deploy, observe, protect, recover and automate their infrastructure from one tool, safely: reviewed plans, explicit approvals, truthful job state and recoverable operations, without hand-editing configuration files.

The Websites workspace lets a team edit a website they already run in a WeManageIt-managed container, without rebuilding it in a template builder. Success: an editor changes a game's price, picture or description, previews the real site and requests publication, and the change reaches production as one reviewed Git commit and one redeployed image.

## Positioning

- **One place for everything:** containers and Compose stacks, inventory and the service map, monitoring, observability and alerts, incidents and on-call, uptime and status pages, backups and recovery, vulnerability scanning and remediation, compliance and drift, automation (Actions, Procedures, Flows, schedules, triggers, apps), GitOps, websites, and integrations such as Proxmox and Kubernetes, plus plugins and Core add-ons from the Marketplace (such as Pangolin, Mailcow and Cloudflare), in one tool instead of several.
- **Free with no tiers:** AGPL-3.0-only, with no paid features and nothing held back for an enterprise edition.
- **Websites keep their own source:** Git is the source of truth, and Docker only runs the built image. WeManageIt already owns the repositories, builds, registries, containers and redeploys, so an edit can go from form field to commit to running container under the same permissions and audit trail. Sites keep their framework, components and design; there is no conversion to a builder format.

## Operating Context

- Installed with Docker Compose and PostgreSQL by default; Docker Swarm, Kubernetes (Helm or manifests), AWS Fargate and native installs on Linux, Windows and macOS are also supported. It can also be installed in the browser as an app.
- Usually reached through an HTTPS reverse proxy (Pangolin is supported).
- Managed hosts connect outward to Core through agents with mutual TLS and per-host certificates.
- Work runs as queued jobs and executions with live logs.
- Risky changes go through reviewed plans, approvals, maintenance windows, rollback and audit history.
- Also usable through the `wmi` CLI, the OpenAPI API, client libraries, MCP and Git-backed definitions.
- **Websites:**
  - Source lives in Git (for example GitLab); CI builds an image and pushes it to a registry; WeManageIt redeploys the container. Releases should deploy by commit tag, not `latest`.
  - Many real sites hardcode their content in components. Onboarding therefore starts with a one-time **content extraction**: an AI model proposes moving text, prices, catalogs and image references into content files, as a branch or merge request with a readable summary. An administrator reviews the diff and a preview before merging. After that, no-code edits are small changes to those content files.
  - Previews come from a WeManageIt-built copy of the site, served from an isolated origin, never from the live production container.
  - It builds on existing modules: Git repositories and commits, checkouts, image builds, registries, image updates and redeploys, Approvals, sandboxed Apps serving, workspace membership, Yjs co-editing and the Monaco-based code editor.

## Capabilities and Constraints

- Every setting is configurable in the UI; operators should not need to hand-edit configuration files.
- Features are built as modules so the codebase stays easy to review.
- Roles: administrator, operator and viewer globally, refined by groups, per-resource permissions and role templates (docs/PERMISSIONS.md); admin, developer, operator and viewer per automation workspace. Checks are enforced on the server; the UI never grants what the API refuses.
- The workspace areas (Dashboard, Overview, Infrastructure, Automation, Backup & Recovery, Security & Access, Integrations, Websites, Web Views, Status, Incidents and Observe) and their pages are defined in `web/src/lib/workspaces.ts`; the UI shows page and area names in Title Case.
- Docker is the primary engine. Podman works through its Docker-compatible API with documented differences (docs/PODMAN.md); live Podman acceptance is outstanding.
- Websites v1 scope: Git + Docker sites only. Existing-CMS adapters and drag-and-drop layout editing are later.
- Displayed prices on a website are marketing content; they never change billing. A billing integration, if any, is a separate, later capability.
- Undecided: which AI provider or model powers content extraction and how it is configured; whether editors may publish low-risk changes without approval.
- Feature coverage and live-verification status are tracked in `docs/FEATURE-CHECKLIST.md` and `docs/VERIFICATION.md`. Live deployment testing is still outstanding for many features, so docs and UI must not claim live-verified support for them.

## Brand Commitments

- The name is **WeManageIt**, made by WeHostIt, with a text wordmark after the product's icon; Press Start 2P is used for the brand mark only. The README tagline is "Infrastructure, together."
- The interface is meant to be modern, friendly and usable. Visual authority is DESIGN.md (Graphite).

## Evidence on Hand

- No testimonials, customer names, usage numbers or public marketing site for WeManageIt exist yet. Never invent them.
- Real product evidence: feature documentation in `docs/`, screenshots in `docs/screenshots/`, design references in `docs/design/`, and the verification record in `docs/VERIFICATION.md`.
- First website target: WeHostIt's public website (https://www.wehostit.org), a Vite + React single-page app generated by Figma Make, served by Caddy, built by GitLab CI with Kaniko. Its repository is reference-only and must never be modified from this project.
- Real WeHostIt content usable in concepts: about 45 games with names, descriptions, categories and artwork paths under `/images/games/`; a RAM tier ladder from 2 GB at $5.99 to 48 GB at $143.99; spotlight games; FAQs; perks; footer links.
- Real drift found in that site: the ARK: Survival Evolved home card says $17.99 while its plans start at $23.99; the featured Hytale card says $23.99 while its plans start at $11.99; `/pricing` shows a different $5/$12/$25 set; the About page has placeholder team members.

## Product Principles

1. **Consolidate, don't fragment.** Extend existing modules (jobs, permissions, secrets, audit, alerts) rather than adding parallel systems.
2. **The UI is the configuration.** Every capability is reachable and settable in the interface.
3. **Safe change over fast change.** Show plans before acting, keep rollback paths, and never overstate certainty about state or verification. No fake success: previews, builds, publishes and failures show what actually happened.
4. **Free means complete.** No feature is held back or crippled.
5. **Keep the site; change how it's maintained.** Never require rebuilding a website in a builder or template.
6. **Git is the record.** Every published website change is a reviewable commit, and each release is one exact commit and image.
7. **The right depth for each person.** Editors get forms and preview; administrators get diffs, code and approvals, under server-enforced permissions.
8. **Reviewed automation.** AI and automation propose; people approve consequential changes.

## Accessibility & Inclusion

The target is WCAG 2.2 AA: contrast, visible focus, keyboard-complete workflows and screen-reader status announcements. Existing commitments to preserve:
- **Reading:** Comfortable, Compact and Larger text presets in rem units; browser zoom and font defaults are respected.
- **Contrast:** standard, high and device contrast, plus a high-contrast theme.
- **Motion:** a reduced-motion preference, with the OS setting always taking precedence.
- **Readability:** extra reading spacing and underlined links.
- **Keyboard:** navigation works throughout.
- **Tables:** stay scrollable at larger text sizes.
