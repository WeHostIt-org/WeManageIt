# Screen contracts and annotated references

Read each screen's intent with its image. The numbered footer annotations connect each image to this file. The prototype sidebar lists **design screens across all areas for review**; production must retain contextual area navigation, not copy that gallery menu. Theme/spacing/annotation controls in the preview strip are review tools, not a proposed production toolbar. Mockups combine overview content to communicate relationships; production tabs contain their own scoped views.

All fixtures use fictional hosts, users, findings and endpoints. PNGs are rendered from index.html/studio.css/studio.js, not screenshots of a live deployed application. Existing foundations are identified below, but visual presentation changes are all proposed.

## 01 — Operations overview

Reference: [desktop](screenshots/01-overview.png), prototype `#overview`.

- **Composition:** a concise estate summary above an attention queue; recent work occupies a narrower contextual column; a resource health table anchors the bottom.
- **Behavior:** prioritize actionable issues by real policy/severity and recency; retain a reason for ordering. A row opens the canonical resource/finding/job. Show measured data freshness, partial inventory and unavailable sources.
- **Data/permissions:** aggregate only authorized resources; filtered totals never reveal hidden object names. Do not count an exception as remediated. Tie pending approval counts to actions this user may review.
- **States:** zero issues becomes “No issues requiring attention” with freshness, not fictional health; unavailable telemetry is distinct from empty inventory. Show failed/partial load without erasing successful sections.
- **Foundation:** current Overview, alerts, monitoring and global resources. New cross-domain aggregation may need APIs; do not compute inconsistent counts from unrelated sample endpoints.

## 02 — Server workspace

Reference: [desktop](screenshots/02-server.png), [light](screenshots/13-server-light.png), [high contrast](screenshots/14-server-contrast.png), [mobile](screenshots/server-mobile.png), prototype `#server`.

- **Composition:** breadcrumb and stable server identity; telemetry timestamp and runtime; compact metric strip; Overview/Containers/Metrics/Networking/Storage/Activity/Settings; chart alongside server facts; workload table below.
- **Behavior:** selecting commerce opens 03; selecting its API instance opens 04; scoped backup and vulnerability links preserve return context. Host terminal requires explicit connect and authorization. Server actions reveal supported capabilities, not assumed Docker operations on every host.
- **Data:** server/environment/agent IDs, runtime capability, CPU/memory/disk units, current sample age, workload parentage, policy/finding/endpoint links. Prefer real time-series downsampling and accessible table summaries.
- **States:** disconnected agent, stale metrics, partial inventory, unsupported metric, maintenance, access denied. CPU can be zero; unknown must never display as zero.
- **Mobile:** stack metrics in two columns, facts below chart, tab strip scrolls independently; workload identifiers/actions remain reachable. Production uses a drawer/menu for complete navigation, even though preview controls provide simplified navigation.
- **Foundation:** current Servers/Hosts/Environments and resource modules; unified detail route and data composition are new UI work.

### Kubernetes counterpart (required implementation adaptation)

Use the same hierarchy with Cluster → Namespace → Workload → Pod → Container. Cluster overview includes connection/control-plane status where available, nodes, schedulable resources, workload health and events. Workload detail shows desired/ready replicas, rollout revision, image digests, services/ingress and PVCs. Pod detail shows node, restart reasons, conditions/events, resource requests/limits and container selector. Logs/exec always display namespace/pod/container; support previous-instance logs only when the backend can provide them. Git/controller-managed manifests show ownership and drift; do not offer Compose settings or unrestricted edits to controller-owned resources.

## 03 — Stack workspace

Reference: [desktop](screenshots/03-stack.png), prototype `#stack`; Configuration, Logs, Networking, Storage, History and Settings are interactive examples.

- **Composition:** source ownership badge beside title, service/instance table in the main column and deployment source in a contextual panel. Resource trends and recovery/security/exposure context sit below.
- **Behavior:** API row opens 04; source change is a Git review when Git managed. Local mode replaces the Git panel with file path, owner and revision. Service-level and whole-stack actions are visibly separate. Preserve replica selection.
- **Config editor:** editable files tree, Compose and associated non-secret config, variable references, schema diagnostics, unsaved state, baseline revision and diff. Show which services change. Conflict produces a merge/reload decision rather than overwriting remote edits.
- **States:** deployment running/failed/partial, missing file, branch inaccessible, secrets unresolved, drift detected, externally managed source, stale image inventory. Job logs link to the exact deployment attempt.
- **Foundation:** existing Stacks/StackConfiguration, Git modules and service logs/terminal actions. Reviewed Git editing and ownership/conflict handling depend on actual backend support.

## 04 — Container workspace

Reference: [desktop](screenshots/04-container.png), [mobile](screenshots/container-mobile.png), prototype `#container` with interactive tabs.

- **Composition:** instance identity, parent stack/server and health; Overview/Logs/Terminal/Configuration/Networking/Storage; resource trend and runtime facts; live-output context; mounts, exposure and recovery links.
- **Behavior:** Open terminal switches to a clearly scoped connection screen; merely opening the page never executes a command. Logs have selected instance, timestamps/timezone, severity/search, follow/pause, redaction and export permissions. Restart is not recreation or image update.
- **Data:** image tag and digest, container ID, restart count, exit code/reason, start time, health details, limits versus measured usage, effective ports/mounts and managed source. Show writable-layer data limitations before recreation.
- **States:** stopped container without exec, shell absent, instance replaced, log retention exhausted, disconnected stream, no exec permission, command in progress. Refreshing telemetry must not terminate a session.
- **Foundation:** existing container editor, log viewer, terminal and monitoring modules. UI must preserve supported runtime differences.

## 05 — Script editor

Reference: [desktop](screenshots/05-script.png), prototype `#script`.

- **Composition:** Automation workspace/stage context; title/draft baseline and Compare/Test/Deploy actions; explorer, central editor and inputs/bindings inspector; result/log/timing drawer below.
- **Behavior:** existing Monaco/editor services, diagnostic navigation, dependency resolution and version controls; resizable keyboard-accessible panes. Test records exact draft/input/identity/binding; save does not deploy. Unknown package/dependency errors remain near their source.
- **Languages:** creation offers only executable runtime choices; changing language creates a draft copy with reviewed conversion, dependencies and schema. Add actual capability matrix rather than a decorative dropdown. A runnable version and its language cannot mutate silently under an existing run.
- **States:** loading dependencies, saving/save failed, concurrent edit, offline, diagnostics, queued/running/failed/cancelled test, output redacted/truncated. Keep draft recovery secure; never persist secret inputs indiscriminately.
- **Foundation:** main Actions and pending automation-workspaces enhancements. Pairing/promotion is future. Mock TypeScript is illustrative and is not an SDK contract.
- **Mobile:** Code/Inputs/Results full-width views; no three-column squeeze. Scope stays visible. Code editing retains editor accessibility/keyboard escape conventions.

## 06 — Flow editor

Reference: [desktop](screenshots/06-flow.png), prototype `#flow`.

- **Composition:** workspace/stage, path and draft controls; step library, canvas, selected-step inspector; runtime drawer when testing. Selected approval node has explicit accepted/rejected outcomes.
- **Behavior:** nodes use actual engine topology; same inputs/dependencies controls as scripts. Support outline selection, keyboard reordering and explicit drag alternatives. A selected node is not an executed node. Subflows have navigable ownership and scope.
- **States:** unsaved graph, invalid binding, cycle/unsupported construct, waiting approval, expiry, retry attempt, failed branch, skipped path and cancellation. Full run history includes all attempts.
- **Foundation:** Procedures plus pending work; inspect supported graph semantics rather than assuming parity with the mock. A graph image is not a working graph editor.

## 07 — Production review

Reference: [desktop](screenshots/07-promotion.png), prototype `#promotion`.

- **Composition:** explicit Development → Production source/target; selected item/dependency table and diffs; evidence and approval sidebar.
- **Behavior:** preserve immutable review candidate; show target bindings, role changes and secrets as references. After approval, revalidate destination revision before deployment. Separate Request approval, Approve, Deploy and Roll back actions with precise permission/state rules.
- **States:** tests missing, missing binding, dependency drift, destination changed, approval pending/expired/rejected, self-approval forbidden, execution failed/partial and rollback unsupported.
- **Dependency:** real workspace/stage pairing and promotion backend. Do not ship sample checks as green evidence. Existing deployment permissions remain authoritative.

## 08 — Backup operations

Reference: [desktop](screenshots/08-backup.png), prototype `#backup`.

- **Composition:** coverage/verification freshness/capacity/next-run summary; policy and recovery-point table; overdue work; repository capacity and maintenance schedule.
- **Behavior:** filter by source/policy/repository/job state; show all configured destinations and independent copy freshness. Policy editor uses structured full-page sections for complex work. Repository details show backend/version/capabilities before maintenance actions.
- **States:** backup succeeded but verification stale; lock/queue; source unreachable; repository unhealthy; destination copy missing; retention held; reclamation pending; unprotected workload. Avoid one generic “healthy” badge for different guarantees.
- **Foundation:** implemented restic backup configuration; recovery catalog/integrity/drills/copy UX varies by feature availability. Physical replication in the image is explicitly proposed.

## 09 — Recovery review

Reference: [desktop](screenshots/09-recovery.png), prototype `#recovery`.

- **Composition:** recovery point → target → review steps; source/target comparison; included objects and expected effects; validation plan.
- **Behavior:** isolated-target default for drills, explicit conflict handling for paths/volumes/databases/ports, credential rebinding and network isolation. Production overwrite gets impact review and appropriate approval. Keep restore plan immutable or revalidate after any input change.
- **States:** invalid target, missing encryption key, incomplete snapshot, incompatible backend/runtime, insufficient space, partial restore, failed application validation, cleanup pending. Integrity check can pass while application validation fails.
- **Dependency:** drill/restore capabilities are separate from existing configuration. Evidence must link to exact snapshot, target, version and job.

## 10 — Vulnerability triage

Reference: [desktop](screenshots/10-security.png), prototype `#security`; filter box filters sample rows.

- **Composition:** actionable counts and tabbed findings/inventory/remediation/governance/reports; dense findings table; selected finding context and remediation path.
- **Behavior:** filters include resource, image digest, scanner, freshness, severity, priority, fix and exception status. Finding detail includes evidence, uncertainty and affected instances. Infrastructure links reuse this view with filters rather than copying it.
- **States:** stale/missing scanner data, finding resolved/resurfaced, accepted exception with expiry, no fix, unverified reachability, scan partial and remediation rescan pending.
- **Foundation:** substantial current CVE implementation. Preserve its models/actions; backup/exposure links may need additional data. Example advisory labels are fictitious, deliberately not invented real CVE numbers.

## 11 — Identity and effective access

Reference: [desktop](screenshots/11-identity.png), [mobile](screenshots/identity-mobile.png), prototype `#identity`.

- **Composition:** provider table with status/provisioning; policy summary; mapping matrix; explanation of a user's effective permissions and membership provenance. The image combines several sections for design review; production separates Providers, Users/groups, Role mappings, Provisioning, Sessions/tokens, Policies and Audit.
- **Provider detail sections:** Overview/health; Connection & trust; Claims/groups; Provisioning; Sign-in policy; Credentials; Diagnostics/history. Show protocol-specific fields only where relevant; secret rotation has staged validation and recovery.
- **User/group detail:** identity linkage, memberships with sources, direct/inherited grants, denied operations, sessions, service-token ownership, lifecycle events and access review.
- **Mapping interaction:** select provider and stable claim/group, choose scoped role, preview added/removed grants using a test subject, resolve conflicts, save reviewed policy and track reconciliation. Domain/group-name similarity must not confer authority.
- **States:** provider outage, cert expiry, invalid claim, unmapped account, stale group sync, deactivated user, revoked session, policy lockout risk and partial offboarding. Provisioning does not automatically grant access.
- **Foundation:** existing multi-provider OIDC/OAuth/LDAP/AD/CA/sync/approval; check pending SAML/SCIM/mapping features. Pangolin mappings remain backend-dependent.

## 12 — Pangolin connection

Reference: [desktop](screenshots/12-pangolin.png), prototype `#pangolin`.

- **Composition:** connection identity and proposed integration badge; resource-to-workload table; organization/site/credential facts; desired-versus-observed diff and workload/access links.
- **Behavior:** read-only discovery first; preview create/update/delete and role effects before apply. Track remote IDs, managed ownership, manual grants, version/capability and the exact reconciliation job. Workload links select the same remote resource; policy links go to Security.
- **States:** credential expired, remote unavailable, incompatible API, duplicate name, orphaned endpoint, local/remote drift, stale review, partial apply and unsupported remote capability. No automatic deletion of resources/grants created by someone else.
- **Dependency:** roadmap connector and explicit access mapping backend. The entire screen is proposed, not a live integration.

## Shared state contracts

For every delivered screen, specify loading (retain context), empty (task-specific), permission denied (safe explanation), recoverable error (retry with preserved input), stale data (timestamp), partial success (per-item evidence), pending operation (job link), and success (confirmed result). Do not imply success on request submission. Focus returns to the invoking action after a drawer/dialog closes. Permission loss during an open editor stops submission without leaking inaccessible data.

The primary prototype journey is: choose Infrastructure → open commerce on edge-01 → select api → open Terminal → see explicit connection action → use breadcrumbs or browser Back. Stack Configuration demonstrates source ownership; no mutation occurs. Theme/density/annotations and preview screen navigation are inspection tools only.

## Approved workspace switcher refinement

Preserve the current WorkspaceSwitcher menu design from web/src/components/WorkspaceSwitcher.tsx and web/src/workspaces.css: icon-bearing trigger and chevron, raised dropdown with six icon/title/description rows, cyan selected background and selected checkmark. Keep the visible “Workspace area” text beside the trigger. Do not replace this with a native select or remove row descriptions. Retain disabled-role explanations, keyboard navigation, outside/Escape dismissal, focus restoration and mobile scrolling. On narrow screens allow the whole labeled group its own header row so the label and trigger remain together. The prototype and updated screenshots illustrate this decision; reuse the existing component in production.
