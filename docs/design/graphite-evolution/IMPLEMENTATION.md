# Graphite evolution: implementation and reconciliation

This records how the approved design ([PLAN](PLAN.md), [SCREENS](SCREENS.md), [ACCEPTANCE](ACCEPTANCE.md)) was implemented on `feature/graphite-evolution`, one commit per stage. It also records where the design was reconciled with features that already existed. The design is a refinement of the incumbent Graphite world: tokens, type and components were kept and extended, not replaced.

Status words used below:

- **Existing:** already shipped before this branch, kept and restyled.
- **Built:** new on this branch, with backend contracts and tests.
- **Proposed:** shown in the design but not built, because no real backend supports it yet.

## A — Shared foundations and the operations overview

- **Built:** `GET /api/attention`, a single attention queue. It covers open warning and critical alerts, approvals the caller may answer, actionable vulnerabilities in their scope and, for administrators, failed executions and expiring certificates. A source that cannot be read is named, never counted as zero.
- **Built:** the operations overview on that queue, with a metric strip, Continue working and estate health.
- **Built:** shared workspace components: breadcrumbs, resource header, metric strip (unknown values say "Unknown"), ARIA tabs with arrow keys, panels, facts, and status shown as icon plus text.
- **Built:** control boundaries raised to at least 3:1. Comfortable and Compact spacing work independently of text size. Dialogs are named and restore focus.
- **Existing:** reading preferences (eight text sizes, themes, contrast, reduced motion) and the workspace-area switcher.

## B — Server, stack and container workspaces; Kubernetes

- **Built:** linkable server, stack and container pages. The list stays mounted underneath, so Back restores filters, sort and scroll. Each tab reuses the existing module rather than a copy of it.
- **Built:** `GET /api/stacks/{id}/source`, which reports where a stack's definition lives: the editor, host files, a Resource Sync or a Git repository, with Git-only locks and drift.
- **Built:** `GET …/containers/{container}/summary`, the runtime identity without secrets plus a resource sample. Containers are followed by name, and a replaced instance is reported.
- **Built:** Kubernetes keeps its own hierarchy (cluster, namespace, workload, pod, container) instead of borrowing the Docker server page. Read-only namespace, workload, pod and pod-log endpoints were added. Manifests managed by controllers (Helm, Argo CD, Flux) are named as such.

## C — Backup and recovery; contextual vulnerabilities

- **Built:** recovery points (`GET /api/backup-recovery-points`). Each copy of a policy, per destination, has its own freshness, integrity check and restore test. "Integrity checked" is never presented as a proven restore.
- **Built:** the full-page policy editor with a Review step. Existing policies stay editable.
- **Built:** snapshot holds, with a reason and an expiry. Retention runs a dry run on the agent first; when the agent cannot preview, retention is skipped for that run and the run says so. A retention preview shows what the next prune would remove.
- **Built:** replication between repositories with `restic copy`, as a maintenance action and as a Procedure step.
- **Built:** a read-only Proxmox Backup Server connector (pinned TLS fingerprint, API token), covering datastores, usage, garbage collection, namespaces, snapshots, and verify, prune and sync jobs. Live acceptance is tracked by PBS-LIVE.
- **Built:** server, stack and container pages open the same canonical vulnerability findings, filtered by image. There is no second, contextual copy of the findings.

## D — Automation

**Reconciliation.** The design's script editor, flow editor and production review map onto existing features:

- **Script editor:** Actions, which already had drafts, tests, deploys, version history, live co-editing, 20 runtimes, dependencies and shared modules.
- **Flow editor:** Flows, which already had approvals, retries, mocks, branches and loops, a step inspector beside the canvas, and Move up/down as the keyboard alternative to dragging.
- **Production review:** Promotions, which already had reviews, CI gates, drift refusal and remote instances.

These were kept. The stage selector and workspace pairing beyond the existing promotion target remain **proposed**.

- **Built:** the Action editor layout from the screen contract:
  - a header with the name, the language and the draft state;
  - Script, Inputs, Dependencies, Settings and Compare tabs;
  - a Test inputs panel beside the code, showing who the test runs as and where;
  - a run panel below with state, timing, logs and result. Logs pause while you read them and offer Resume live.
- **Built:** the Actions list can be hidden for a wider editor; the browser remembers the choice.
- **Built:** a saved Action's language is fixed. Saves, drafts and deploys that change it return 409. **Copy in another language** keeps the original running and carries over the inputs and default arguments. Code is not converted automatically.
- **Built:** `GET /api/actions/languages`, a supported-language matrix derived from the shipped runtimes, Docker servers and live workers, with the tests behind each runtime. Runtimes without tests of their own say so. Only TypeScript on Deno claims type checking.
- **Built:** promotions show request, review and application as separate stages; approval is never shown as deployment. A new *partial* status covers mixed results, and rollback is stated as not automatic. Flows with steps mocked in tests are gated, and a mocked step result is no longer styled as a success.

## E — Identity and access

- **Built:** role mappings, an instance-role subset of WMI-1148–1151:
  - Providers can report groups through an OIDC groups claim or an LDAP/AD attribute.
  - Rules map a group's exact identifier to a role. Granting admin needs explicit confirmation.
  - Rules apply at sign-in and at directory sync, and can be simulated and applied on demand.
  - Each role records its source: manual, default or provider. Mappings change only roles they granted, never lower a manual one and never remove the last administrator.
- **Built:** Identity & access, a subset of WMI-1152 and WMI-1153. Each user's access is explained: the role's source in words, identities with their reported groups and matched rules, workspace memberships, sessions, API keys, second factors, and the operations the role cannot call. Roles can be changed there, and a user can be signed out everywhere.
- **Built:** sessions record when and how they started, their last activity, browser and address. Security lists your own sessions and can sign them out (a subset of WMI-1159).
- **Built later (WMI-1145–1168, MR !74):** Identity & access gained the sections the screen contract separates. Providers have their own page (health and diagnostics with redacted test sign-ins, sign-in policy, staged credential rotation, migration). Role mappings target workspace roles, deny, take claim conditions and need a second administrator for administrator grants. Invitations, access reviews, lifecycle reports, offboarding, elevation, all sessions, the security policy with findings, the access inspector and Pangolin roles follow. Step-up is an in-app dialog instead of signing out and in.
- **Proposed:** SAML and SCIM (WMI-0935, WMI-0936), teams (WMI-0232) and resource-level permissions (WMI-0235–0247).

## F — Evidence

- **Screenshots:** before and after, captured by `web/tests/graphite.mjs` with the same fixture, viewport and theme. Data mocked in the browser is listed per shot in `report.json`. Mocks were used only where the harness has no agent-managed server, no second workspace, or no real OIDC sign-in.
- **Matrix:** 1440, 1920, 1024, 390 and 320 CSS pixels; dark, light and high contrast; Compact spacing; the largest reading size. No shot has horizontal page overflow.
- **Results:** see [Verification](../../VERIFICATION.md#graphite-evolution--2026-10-12).
