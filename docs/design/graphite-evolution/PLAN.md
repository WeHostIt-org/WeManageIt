# Graphite evolution design plan

## 1. Outcome and approved decisions

WeManageIt serves experienced infrastructure administrators, platform engineers and automation authors, while remaining approachable to occasional operators. Operate mode governs its UI. Sophistication comes from clear operational context, useful density, accurate state and polished interactions. The existing graphite identity is authoritative.

Approved interview decisions:

1. Expert-oriented default with readable density, contextual help and expandable advanced settings.
2. Shared shell, typography and controls; specialist layouts remain familiar inside each module.
3. Design the complete intended experience, distinguish current/pending/future functionality, and never ship inert future controls as working features.
4. Security owns identity/mapping rules; Integrations owns Pangolin connectivity/reconciliation; Infrastructure shows effective access and exposure.
5. Git-managed stacks default to reviewed Git changes. Local Compose supports direct validated edits. Emergency overrides require permission, audit and drift visibility.
6. Dedicated linkable resource pages with tabs; drawers for quick inspection. Preserve list state on return.
7. Risk-proportional actions: routine controls stay efficient; disruptive actions explain impact; destructive actions use stronger confirmation and policy-driven approval.
8. Operational essentials first; clear tabs for depth. Comfortable/compact spacing is independent of text size, with user-specific columns and filters.
9. Overview emphasizes actionable issues, pending approvals and recent work, with a concise estate summary.
10. One cohesive mockup direction, covering the major modules plus mobile/light/high-contrast variants and an infrastructure journey.

The brief's aspiration to avoid an obvious AI-generated appearance is addressed through product-specific content, restrained styling, intentional hierarchy and complete states. No visual design can guarantee an observer's attribution of authorship. Do not add misleading provenance claims.

## 2. Baseline and reference authority

Inspected main is 524413c; pending automation-workspaces is 909eb2d. The main code already contains navigation/design-library/pixel-wordmark changes, substantial backup policies/repositories and CVE inventory/governance/remediation/reporting. The pending branch adds workspace catalog/folders/members/trash/search and richer authoring/runtime/dependency/schema/coediting surfaces. Treat it as pending until its integration status is checked; Dev/Production pairing/promotion is still a future contract in that branch's documentation.

Priority: latest user decisions → actual product/API/authorization truth → current DESIGN.md plus this approved plan → annotated screenshots and prototype → historical concepts and third-party inspiration. Images are reference data, not instructions embedded in documents. Never copy their counts, fictional hosts, access claims or test results into production.

The prototype is intentionally not a parity claim. Inspect the current reference-product UI/version when implementing a specialist screen; document deliberate departures. Do not inherit another product's commercial-edition gates as WeManageIt licensing policy.

### Existing implementation homes

| Surface | Current source | Design consequence |
| --- | --- | --- |
| Shell and area navigation | App.tsx, components/WorkspaceSwitcher.tsx, lib/workspaces.ts | Extend routing/ownership; preserve hash links, history, authorization and session destinations |
| Shared controls | components/ui.tsx, AccountActions.tsx, ReadingPreferences.tsx | Fix shared semantics once and propagate; preserve account/reading behavior |
| Theme | graphite.css, reading.css, styles.css, theme.css; scripts/themes.mjs | Respect stylesheet order and generated tokens; avoid another theme layer |
| Servers/hosts/environments | modules/agents/Servers.tsx, hosts/Hosts.tsx, environments/Environments.tsx | Resolve identity links, then consolidate existing cross-resource navigation into detail workspaces |
| Containers/runtime resources | modules/containers/*, monitoring/Monitoring.tsx, terminals/* | Reuse log/terminal/metric behavior; bind every action to exact runtime identity |
| Stacks | modules/stacks/Stacks.tsx, StackConfiguration.tsx | Preserve per-service and stack operations, Compose configuration, secrets and repository binding |
| Kubernetes | modules/kubernetes/Kubernetes.tsx | Native cluster/namespace/workload/pod detail; do not force Compose semantics |
| Backups | modules/backups/Backups.tsx, Policies.tsx, Repositories.tsx, Variables.tsx | Reorganize real restic policy/repository features; reduce long modal complexity |
| CVE | modules/vulnerabilities/Vulnerabilities.tsx, Inventory.tsx, Governance.tsx, Remediation.tsx, Reports.tsx | Preserve the existing workflow and data; add scoped entry points rather than duplicate finding stores |
| Identity | modules/auth/Auth.tsx, Providers.tsx, Security.tsx | Preserve existing multi-provider, OIDC/OAuth, LDAP/AD, sync, CA and approval functionality |
| Automation | modules/actions/*, procedures/*, jobs/*, schedules/*, gitops/* plus pending branch | Reconcile new workspace/editor work before designing replacements |
| Integrations | modules/git/*, webhooks/*, registries/*, imports/*, API explorer, shared configuration | Reuse credential and job systems; Pangolin remains a proposed connector |

Paths in this table are relative to web/src unless noted. They are an inspection map, not permission to replace entire files. Inventory all routes, dialogs and role variants at implementation time; screen coverage does not end with this table.

## 3. Domain boundaries and navigation

Keep six product areas: Overview, Infrastructure, Automation, Backup & recovery, Security & access, Integrations. Use one canonical page owner and contextual links elsewhere.

Distinguish: a connection/environment identifies a runtime access scope; a server/host identifies infrastructure; a container is a running/stopped instance of an image; an image is an immutable artifact/version; a Compose service may have multiple container instances; a stack is a deployment grouping; a Kubernetes workload is not a Compose stack. Do not merge server/host records by display name. Use stable identifiers and explicit association rules before consolidating detail pages.

Automation workspace is content/membership scope; Development/Production is a real paired backing scope, not a cosmetic filter or a Docker environment. Repository ownership (Git/local/imported/external controller) controls which edits are valid. A Pangolin resource is an exposure/access object linked to a workload, not that workload itself. Authentication, provisioning and authorization are separate concerns. Integrity verification, snapshot completion and application restore validation are separate recovery evidence.

Proposed resource URLs should encode resource ID, context and tab; adapt them to current routing rather than breaking existing hash links. Compatibility resolution must preserve old links. Breadcrumbs give a stable path back to the parent. Browser Back restores list search, filters, columns, sorting, pagination and scroll. Quick drawers never replace linkable full pages. Opening tabs must not disconnect terminal sessions or discard unsaved edits.

The header keeps area selection/search, alerts and far-right account. Add environment appears only where relevant and permitted, between alerts and account. Each area has its own landing task, not a duplicate wall of identical metrics. Global search respects permission and labels result scope; editor-local search remains distinct. Mobile exposes area and navigation through accessible controls; the prototype's compressed shell is an illustration, not a reason to remove product navigation.

## 4. Visual system and layout

Graphite is an evolution, not a replacement palette. Dark canvas #0f1215, panels #171b1f, raised surfaces #20262c, neutral borders around #30373f, main text #f3f5f7 and readable secondary #c3ccd5. Cyan #00cbea marks selected navigation/focus/actions. Magenta #f331c5 remains a restrained brand/chart accent. Preserve semantic status colors and their text/icon equivalents. For light mode use existing semantic cyan/magenta values; do not reuse luminous dark-theme foregrounds blindly.

Introduce a semantic distinction between decorative dividers and interactive control boundaries. Quiet panel borders need not dominate, but controls/focus must remain discoverable and meet applicable contrast requirements. High contrast intentionally uses stronger borders; do not remove meaningful boundaries in the name of eliminating white lines.

Use the existing font stack and roles: body/control 1rem, data .9375rem, detail .875rem, with a 16px browser-default comfortable baseline. Prefer 24–28px equivalent detail-page headings and 16–18px pane headings. Keep the eight-step reading scale, browser zoom, line/letter/word spacing preferences, link underlining and reduced motion. Pixel Press Start 2P remains self-hosted and reserved for the sidebar WeManageIt wordmark. Never use it for operating controls or code.

Spacing scale: 4/8/12/16/24/32px equivalents, using rem where text-sensitive. Use 24–32px page insets, 16–24px panel padding, 16–24px section gaps, at least 8–12px between adjacent actions. Comfortable rows start around 52–60px; compact rows around 40–44px, grow with wrapping/text scale and keep adequate interactive targets. Compact changes padding, not font size. Use 1.5 body line height; metadata must not be crowded into a single compressed line. Outer panels use the established roughly 12px corners; nested editor panes are separated with flat dividers.

Desktop sidebar approximately 238–258px, contextual inspector 300–360px, optional file explorer 200–240px. Preserve useful editor width before showing every pane. Use one strong primary action per task. Do not add giant numerical hero cards, decorative charts, glow, glass, gradients, oversized whitespace or repeated nested cards. Charts require labeled axes, units/time ranges, data freshness and textual summaries; dashed series supplement color. Use real Lucide assets in implementation; prototype inline SVGs are illustrative.

At around 1280px collapse optional explorer; at tablet sizes use inspector drawer/tabs. At phone sizes prioritise status, approval and inspection; Code/Inputs/Results become separate full-width views and flows gain an outline. Tables can scroll inside named regions where necessary; avoid page-wide overflow and make primary identifiers/actions available without hunting across a wide table.

## 5. Infrastructure and configuration workflows

Server pages combine identity/connection freshness, health, resource metrics, workloads, storage/networks and operational context. Keep engine capability badges (Docker/Podman) and target-specific actions. Unavailable metrics show unknown/stale with timestamp, never zero. A failed agent connection does not imply all containers stopped. Kubernetes uses cluster summary, nodes, namespaces, workloads, pods/containers, services/ingress and PVCs; logs/exec select namespace, pod and container explicitly, including previous/restarted instance where supported.

Stack pages have service rows and separate stack-wide actions. Show image tag plus digest, replicas/instances, health, usage, ports and resource bindings. Per-service logs/terminal route to a selected runtime container. Source panel identifies repository, branch/ref, commit, Compose paths, environment/config references and drift. Imported/unmanaged source gets honest edit restrictions with an explanation.

Git edit journey: inspect source → edit branch/draft → validate Compose/config → see diff and affected services → create review/change request using supported Git integration → deploy reviewed commit. Do not silently write to a protected branch. Local edit journey: versioned draft → validation → diff/impact → apply → follow real job/health outcome. Handle concurrent edits and changed source revision. Mask secret values; show references and access boundaries. Override journey is separately permitted, audited, explicitly divergent and provides a reconciliation path.

Restart/stop/recreate/update/scale/remove are distinct. Impact previews show workload count, host/environment, persistent data effects, downtime expectations when known, approval requirements and backup gates. Confirmation intensity follows risk; do not add typing challenges to every routine task. Destructive data removal names the specific volume/target and recovery limitations. No terminal auto-connect or command execution from simply viewing a page.

## 6. Automation

Retain the existing Automation design plan and reconcile pending workspace code. Separate Scripts/Flows/Apps and operational Runs/Schedules/Triggers/Approvals. Editor layout uses explorer, authoring pane, input/binding inspector and test result drawer. Persist pane arrangements per user/workspace. Draft save, test, deploy and promote are distinct; their actors, target scopes and versions are visible.

Language selector appears at script creation. Existing scripts use Create a copy in another language; preserve the original and input/output contracts, revalidate dependencies and test before deployment. Build an executable capability matrix from current Windmill docs and actual WeManageIt runtimes: language/runtime version, worker capability, package handling, schema, editor support and verification evidence. Never claim language parity based on syntax highlighting.

Flows support the real engine's branch/loop/parallel/approval/retry/error semantics with a selected-step inspector and run overlays. Provide keyboard/outline alternatives to dragging. Exact attempt inputs/output/logs remain available. Mocks are explicitly marked and gated from accidental production promotion. Logs pause scrolling when inspected and offer Resume live.

Production pairing requires real scope IDs and bindings. Compare includes version/dependency closure, secrets referenced in the target rather than copied, role changes, exact test evidence, destination drift, approvals and deployment identity. Saving/testing/context switching must not cause a production write. Approval is not deployment completion. Stale review, partial deployment and rollback eligibility are explicit states. Full-code/apps/data/AI/worker surfaces reuse the same shell as corresponding features become available.

## 7. Backup & recovery and candidate additions

Use Arkeep's policy/source/destination clarity with PBS-inspired datastore maintenance and recovery evidence. Existing restic policies, hooks, exclusions, repositories, schedules and variables must remain functional. Replace a long conditional policy modal with a full-page editor when the task has multiple substantive sections: Sources, Destinations, Schedule/retention, Hooks/consistency, Review. Small edits may stay in named dialogs. Surface hooks' impact and credentials without exposing secrets.

Recovery workflow: select snapshot → inspect contents/consistency/verification → choose isolated or in-place target → review mapping/conflicts/network exposure → approve/run → validate application and record evidence. Integrity verification does not establish application consistency. Isolated restore is the recommended drill default; production overwrite is explicit. Show RPO freshness and measured drill recovery time separately; targets are not promises.

Reconcile rather than duplicate the feature checklist:

| Proposal | Existing scope / disposition | Backend and UI implication |
| --- | --- | --- |
| Recovery catalog, content browse, download and restore | Reuse WMI-1070, 1075–1078 | Same snapshot identity across browse/restore; target mapping and job evidence |
| Integrity freshness and restore drills | Reuse WMI-1074, 1079–1081 | Distinguish checksum/integrity, latest successful copy and application validation |
| Immutability-aware operations | Reuse WMI-1064 | Capability/state from storage provider; never imply UI toggle creates WORM guarantees |
| Pre-update recovery gate | Reuse WMI-1086 | Exact resource coverage, freshness, verified destination copies and override policy |
| Bandwidth and workload-specific recovery | Reuse WMI-1090, 1093, 1094 | Runtime/backend-specific VM/LXC/PVC/application semantics |
| PBS connector and capability inventory | Candidate gap; validate before assigning new ID | Datastore/namespace inventory, API scopes, trust, version/capability detection, read-only onboarding first |
| Physical repository replication | Candidate gap; distinct from WMI-1069 catalog sync | Direction, source ownership, bandwidth, deletion propagation, interrupted/resumed sync and destination freshness |
| Retention preview and reclamation lifecycle | Candidate gap in backend maintenance UX; WMI-0293 already covers Core snapshot retention | Show what will be retained/removed and what space is merely pending; PBS GC semantics are not generic restic behavior |
| Protected snapshots / retention holds | Candidate gap; distinct from provider WORM | Retention protection permissions, audit, expiry/hold ownership and backend enforcement |
| Offline/tape archive | Optional later exploration, not a required first delivery | Connector capability, media/restore latency, offsite custody; no generic promise across backends |

These additions are design proposals informed by PBS. They were checked against source/checklist terminology, not marked implemented or automatically added as duplicate checklist entries. Claude must establish technical feasibility and canonical IDs before backend work. Native PBS policies must not be translated into unsupported restic flags.

## 8. Security, identity and Pangolin

CVE triage remains canonical in Security & access. Show severity separately from actionable priority, scanner/database freshness, affected image digest/package/workload, evidence uncertainty, exposure, fix availability, exception owner/expiry and remediation history. Contextual infrastructure links open the same finding set filtered by resource. Recovery readiness can support remediation planning but does not reduce vulnerability severity. Pangolin protection is not evidence that an exploit is impossible.

Identity information architecture: Providers; Users/groups; Role mappings; Provisioning; Authentication policies; Sessions/tokens; Audit; Emergency access. Preserve current OAuth/OIDC, LDAP/AD, sync, private CA and account-approval capabilities. SAML, SCIM, granular mappings and other gaps stay labeled according to actual capability. Reuse WMI-1145–1162 and existing WMI-0936 rather than inventing a competing backlog.

Provider settings cover connection/trust, supported discovery/claims, group source, onboarding/approval, login policy, provisioning ownership and diagnostics. Separate secret entry/rotation from safe diagnostic output. Test connection, test sign-in and simulate authorization have different meanings. Avoid lockout: show policy impact before saving, validate emergency recovery, keep a controlled rollback path. Sessions, MFA/step-up, service identities and tokens have separate lifecycles. Offboarding reconciles grants and revokes access according to policy; display partial failures.

Mapping editor shows external immutable group/claim identity → WeManageIt grant → optional Pangolin grant with target organization/resource, ownership and precedence. Simulator shows before/after permissions, explanation and denied actions using a safe test identity. User detail answers why access exists. Never assign administrator merely because an external name resembles admin. Manual, provider-managed and synchronized grants remain distinguishable; removal semantics apply only to owned grants.

Pangolin connection workspace includes organization/site/resource inventory, least-privilege credentials, TLS trust, health, capabilities/version, desired/observed state, reconciliation plan, drift, audit and partial failure. Reuse WMI-1130–1144 and 1163–1168. Match stable remote IDs, not names. Handle orphaned workloads/resources, deletion previews, credential expiry, remote API incompatibility and reconciliation locks. Infrastructure exposure tab links to these same objects. Role rules remain in Security; connectivity settings remain in Integrations.

## 9. Implementation sequence and review gates

| Phase | Scope | Required exit evidence |
| --- | --- | --- |
| A | Baseline inventory, shared tokens/control semantics, shell and reading/density consistency | Every current route/dialog accounted for; shared accessibility and theme defects fixed without behavior regression |
| B | Server/stack/container detail topology, Kubernetes adaptation, source-aware editing | Connected drill-down/back journey, exact target actions, preserved list state, config diff/conflict handling |
| C | Backup workflow restructuring and CVE contextual links | Existing policies remain editable; restore/verification states honest; same canonical findings everywhere |
| D | Reconcile pending Automation authoring; improve script/flow/run surfaces | Actual draft/test/version behavior and supported-language matrix; unsupported promotion controls not shipped |
| E | Identity organization/effective access and capability-backed Pangolin work | Provider tests, mapping preview, lockout/revocation cases; backend ownership enforced |
| F | Cross-product consistency and final evidence | Matching before/after references, theme/mobile/keyboard/readability evidence and resolved acceptance blockers |

A backend-dependent screen may be documented before its implementation phase; it must not block styling of existing features or masquerade as live functionality. For production pairing, PBS connector or Pangolin integration, settle data/authorization/operation contracts before building a polished fake UI. Do not redesign unrelated APIs merely to fit prototype markup.

## 10. Reference sources

Primary sources consulted for this design direction (2026-10-10); source products may change:

- [Portainer environment dashboard](https://docs.portainer.io/user/docker/dashboard): runtime context and resource inventory.
- [Portainer containers](https://docs.portainer.io/user/docker/containers): detail/log/console/stat workflows.
- [Portainer Kubernetes inspection](https://docs.portainer.io/user/kubernetes/applications/inspect): native workload and pod context.
- [Komodo resources](https://komo.do/docs/resources) and [Compose](https://komo.do/docs/deploy/compose): source-managed deployment and server relationships.
- [Windmill flow editor components](https://www.windmill.dev/docs/flows/editor_components), [code editor](https://www.windmill.dev/docs/code_editor), [workspace settings](https://www.windmill.dev/docs/core_concepts/workspace_settings): specialist editor structure and scope.
- [Arkeep repository](https://github.com/arkeep-io/arkeep): policy/agent/repository and recovery-oriented operations.
- [PBS maintenance](https://pbs.proxmox.com/docs/maintenance.html) and [remotes/sync](https://pbs.proxmox.com/docs/managing-remotes.html): retention/verification/reclamation and physical copy management.
- [Pangolin model](https://docs.pangolin.net/about/how-pangolin-works) and [resource grants API](https://docs.pangolin.net/manage/common-api-routes): identity, resource roles and explicit grants.
- [GitLab deployment approvals](https://docs.gitlab.com/ci/environments/deployment_approvals/): review evidence and protected environment workflows.
- [WCAG 2.2](https://www.w3.org/TR/WCAG22/): normative accessibility target.

These sources inform proposed WeManageIt interactions; the document does not claim exact feature parity or a live authenticated visual audit of every source product.

## Approved workspace switcher refinement

Preserve the current WorkspaceSwitcher menu design from web/src/components/WorkspaceSwitcher.tsx and web/src/workspaces.css: icon-bearing trigger and chevron, raised dropdown with six icon/title/description rows, cyan selected background and selected checkmark. Keep the visible “Workspace area” text beside the trigger. Do not replace this with a native select or remove row descriptions. Retain disabled-role explanations, keyboard navigation, outside/Escape dismissal, focus restoration and mobile scrolling. On narrow screens allow the whole labeled group its own header row so the label and trigger remain together. The prototype and updated screenshots illustrate this decision; reuse the existing component in production.
