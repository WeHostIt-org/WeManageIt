# Automation workspace design plan

> **Status:** Largely built. The Automation workspace this plan describes (workspaces with their catalog and folders, Scripts, Flows, runs and approvals, versions and promotion, full-code apps, workers, resources, storage, data tables and pipelines) shipped from v1.9.0 (!62) to v1.19.0 (!137 through !190). Not built: the low-code drag-and-drop app builder, AI sessions and AI agents, and the component catalog (see [Remaining](FEATURE-CHECKLIST.md#remaining)). The "proposed" status line below records the plan as written on 2026-10-09. User docs: [Automation workspaces](WORKSPACES.md).

Status: proposed design contract for future implementation; no runtime features are introduced by this document.
Owner: Codex — interaction architecture, Graphite visual system and design review. Claude — feature/module implementation and automated verification. Reviewed 2026-10-09.

## 1. Outcome and reference fidelity

Mode: Operate. Serve developers authoring scripts/flows/apps, operators running and diagnosing them, and reviewers approving production changes. A Windmill user should recognize the author → test → compare → deploy → inspect loop without learning a different interaction model. WeManageIt's visual identity and authorization boundaries remain authoritative.

Match Windmill's information hierarchy, path/folder organization, separate authoring surfaces, editor/test proximity, structured inputs/results, run drill-down and version/promotion workflows. Use WeManageIt's names, components, colours and integrations. Sophistication is measured by task completion and state fidelity, not the number of buttons on screen.

Reference baseline: current official Windmill documentation linked in section 12. This is a documentation-based design plan, not a claim of a live authenticated UI audit or pixel parity. Before implementing each editor, capture the relevant Windmill reference with its version/date, compare its key interactions, and record intentional differences. Current docs include workspace forks and paired dev/prod workflows; do not hard-code an older single-workspace mental model. Source-product Enterprise labels do not automatically impose WeManageIt licensing gates.

## 2. Three separate navigation concepts

| Concept | Purpose | UI placement |
| --- | --- | --- |
| Product area | Overview, Infrastructure, Automation, Backup & recovery, Security & access, Integrations | Existing global area dropdown |
| Automation workspace | Content namespace, membership, permissions and configuration; e.g. Platform Operations | Selector at top of Automation sidebar |
| Stage / fork context | Development, optional Staging, Production, or a named development fork | Persistent context bar above the automation content |

Development and Production must be real isolated backing scopes with stable IDs and explicit pairing, not cosmetic filters over the same resources. A workspace family may group those scopes for presentation; backend implementation must preserve distinct membership, bindings, deployed versions and execution identities. Production is protected by default in the proposed paired setup. Pairing is configured, never inferred from names. Production stage is not a Docker environment or Git branch; show each explicitly when relevant.

Global header: area dropdown, global search, notifications and account. Automation context bar: workspace/fork breadcrumb, stage selector, sync/protection state and current task actions. Avoid placing three similar unlabeled dropdowns in one row. Keep the workspace selector in the sidebar and stage in the context bar, with visible labels.

Global search remains global, with workspace/stage/type shown on every result. Automation search defaults to the current scope with an explicit All workspaces option respecting permissions. A deep link identifies workspace, stage/backing scope, item, version/draft and selected run; switching contexts never retargets a running job or unsaved editor silently. Store pane sizes, filters and last destinations per user and workspace. Preserve browser back/forward and old Action/Procedure links.

## 3. Sidebar and module homes

Use collapsible groups, remember their state, and offer pinned items. Hide unimplemented modules in production; show planned modules only in clearly labeled design previews. Permission-denied capabilities use concise explanations when discoverability helps; never leak names of inaccessible resources.

| Group | Destinations | Feature-list coverage |
| --- | --- | --- |
| Workspace | Home, All items, Folders, Recent, Favorites | WMI-0678–0686 |
| Build | Scripts, Flows, Apps | WMI-0687–0754, full-code apps and legacy low-code sections |
| Operate | Runs, Schedules, Triggers, Approvals | WMI-0755–0790 and existing executions/schedules; verify exact per-feature IDs during implementation |
| Data & connections | Typed resources, Variables & secrets, Data tables, Storage, Pipelines, dbt | Data tables, pipelines, dbt, storage and resources checklist sections |
| AI | Agents, Evaluations, Sessions, Sandboxes | AI checklist sections; retain beta/alpha designations where applicable |
| Delivery | Changes & promotion, Versions, Git sync | WMI-0942–0966 |
| Administration | Workers & queues, Audit, Workspace settings, Trash | WMI-0684, WMI-0990–1026 and workspace settings |

A typed automation resource is a configured connection used by scripts; distinguish it from Infrastructure inventory. Integration-provider setup stays in the global Integrations area. Automation shows bindings and usage in the selected workspace, linking to the same canonical provider instead of duplicating credentials. Identity and Pangolin policy administration remain in Security & access; automation shows effective workspace access and execution identity.

The existing Actions and Procedures are migration inputs, not permission to relabel unfinished functionality as full Scripts and Flows. Preserve their IDs, URLs, capabilities and history. Introduce compatibility adapters and explicit migration previews. Keep GitOps automation, image builds, checkouts and resource sync accessible through Delivery or execution-target tools; their infrastructure behavior must not disappear when the richer workspace launches.

## 4. Screen contracts

### Workspace home and item explorer

Home emphasizes Continue editing, recent failures, pending approvals and upcoming schedules. Avoid a dashboard of giant statistic cards. All items is a dense, filterable table with type, path/name, language, draft/deployed state, owner, modified time and last run. Separate Scripts/Flows/Apps destinations are saved type views over the same canonical catalog. Folders provide an optional tree pane with permission inheritance visible in details.

Creation uses a labeled New menu: Script, Flow, App, Folder and supported types. Script creation asks for path, runtime and template; do not force connection or deployment decisions before they are needed. Support search, breadcrumbs, sorting, multi-select, safe bulk actions and a details inspector. Preserve selection/filter state when returning from an item. Explain empty workspace, empty folder, no search results and no permission separately.

### Script editor

Desktop topology:

```text
Automation / Platform Operations       [Development v]   Saved draft
Scripts / operations / rotate_logs     [Compare] [Test] [Deploy to Development]
+----------------+--------------------------------+-----------------------+
| Folder / files | Code · Inputs · Dependencies   | Test inputs           |
|                | Monaco editor                  | Resource bindings     |
|                |                                | Run as / worker       |
+----------------+--------------------------------+-----------------------+
| Test run: queued/running/failed/succeeded · Logs · Result · Timing       |
+------------------------------------------------------------------------+
```

Resizable/collapsible explorer, editor, test inspector and results drawer; an editor-focus mode restores the previous pane arrangement on exit. Use Monaco already present in WeManageIt. Keep runtime/language, path, version and scope visible. Generated input forms and raw JSON are synchronized views, with nested validation, resource pickers, defaults and secret redaction. Output supports table/JSON/text/image and sandboxed rich displays; never render returned HTML with application privileges.

Draft state is explicit: Editing, Saving, Saved draft, Save failed, Conflict, Deployed. Saving a draft never deploys it. Test runs are labeled and record exact draft/version and bindings; Test may have real side effects, so do not imply sandbox safety unless the runtime guarantees it. Sensitive bindings and execution identity are visible before running. Compare shows the deployed baseline and dependencies. Deploy creates an auditable version with a message. Handle concurrent drafts, stale baselines, dependency-resolution failure and disconnected autosave without losing work or storing secrets in browser persistence.

### Flow editor

Use a graph-first workspace with a collapsible step library, central canvas, selected-step inspector and bottom test/run drawer. Selected nodes expose inputs, expressions, retry/timeout, caching, error handling and worker routing in consistent inspector tabs. Show typed outputs and provenance from upstream steps. Inline code uses the same script editor controls; reusable scripts/subflows retain navigable references.

Support branches, loops, parallel paths, approvals, pauses, mocks, grouped nodes and subflow inspection as the corresponding features ship. Show mocks prominently in testing and block accidental promotion of test-only configuration. Flow code/serialized views must round-trip without losing settings. Provide keyboard node navigation and a structured outline alternative to the canvas. Runtime overlays distinguish queued, running, waiting for approval, skipped, retrying, failed and complete with icons/text as well as colour. Never portray an unexecuted branch as successful.

### Runs and approvals

Reuse Jobs & Executions as the execution record. Runs adds workspace/stage, runnable/version, actor/execution identity, trigger, status, queue delay, start time and duration. Saved filters, shareable permitted URLs, live updates and virtualization serve heavy usage. Do not steal scroll position as logs arrive; offer Resume live output. Selecting a flow run opens the executed graph with step attempts, redacted inputs/results and timings.

Retry, resume from node, rerun latest and rerun exact version are different actions with explicit semantics and side-effect warnings. Approval inbox shows requested action, affected scope, evidence, requester, expiry and approval authority. Failure-resolution status does not rewrite execution outcome. Export, retention expiration, cancellation in progress and unavailable worker states are first-class.

### Promotion and production

A dedicated compare-and-promote page shows source → destination, selected items, dependency closure, version diffs, test results, access changes, target resource bindings and approval/protection gates. Detect destination drift after review and revalidate before apply. Allow exclusions only where dependency validity is preserved. Secrets are referenced/rebound in the target, not copied automatically from development. Schedules, triggers, workers and external side effects need explicit target treatment; a fork should not activate production triggers by accident.

Production context uses a persistent lock icon and the word Production; reserve red for failures/destructive actions. Editing a protected production item offers Open in Development or Create development fork. Emergency edits require a visible audited exception. Promotion is distinct from deploying a draft within Development. After promotion, show exact deployed versions, job results, bindings and any partial failure. Rollback selects a version and checks compatibility; it is not a promise to reverse database migrations or external side effects.

### Apps, AI, data and workers

Full-code apps: file tree/editor/preview with responsive viewport controls, backend query/run inspector, permissions and publish review. Legacy low-code: component tree/canvas/properties with the same bindings, draft/test/deploy and history controls. Distinguish internal preview from published guest access.

AI: sessions expose proposed changes/diffs before deployment; agents show tools and resource permissions; evaluations compare datasets/runs/scores; sandboxes show lifetime, filesystem and network boundaries. Never give generated recommendations automatic production authority.

Data: tables use query/results/schema panes; pipelines show lineage, dependencies, materialization history and partition/backfill scope; dbt exposes model/run evidence; storage provides a scoped browser and transfer states. Worker views show queues, health, capabilities, concurrency and workload routing with drill-down to the same runs. Apply consistent empty/error/loading and capability-unavailable patterns across all these surfaces.

## 5. Graphite fidelity and density

Use shared semantic tokens and reading preferences, not a second theme inside Automation:

- Dark canvas #0f1215; panels #171b1f; raised surfaces #20262c; borders #30373f; foreground #f3f5f7; readable secondary #c3ccd5 in the current reading layer.
- Cyan #00cbea for primary actions, focus, selection and active navigation. Magenta #f331c5 remains a restrained brand/chart accent. Semantic health/warning/error tokens retain their meanings. All variants use corresponding light/high-contrast tokens rather than hardcoded dark overrides.
- Segoe UI for interface copy; Cascadia Code/Consolas for code and structured technical values. Respect the existing eight-step text-size, contrast, spacing, underline and reduced-motion choices. Baseline body/control 16px, data 15px, supporting text 14px; scale in rem. Density adjusts spacing, not readability by shrinking text.
- Main content headings 24–28px in authoring surfaces, pane headings 16–18px, clear 500/600 weights. Avoid oversized dashboard headings inside editors.
- Outer panels use the existing 12px corners. Pane dividers and adjoining editor surfaces are flat and precise; do not wrap every editor tab or field in another rounded card.
- Use Lucide icons consistently, visible labels on important actions, text/icon status indicators and tabular numbers. One primary action per local task, with Test visually distinct from Deploy/Promote.

Desktop starting dimensions (adapt to content and text scaling): Automation sidebar 232–258px; optional folder tree 200–240px; inspector 320–400px; results drawer 220–320px. At approximately 1440px, code should retain at least 560px with secondary panes collapsed as needed. Panes have keyboard-operable splitters, restore controls and bounded minimum sizes. Persist layout per user, not globally. No viewport-fixed dimensions that clip enlarged text.

## 6. Responsive and accessible operation

At 1280px collapse optional explorer before squeezing code. At 1024px use a drawer/tab for the inspector and a single major editing pane. On mobile prioritize runs, approvals, triggers, status and lightweight edits; make code/inputs/results switchable full-width tabs. Provide a flow outline rather than requiring tiny canvas gestures. Keep production context and action target visible in all modes.

Verify keyboard-only operation, focus restoration, named landmarks, accessible editor controls, announcements for save/run state (without announcing every log line), and no drag-only interaction. Support 200% browser zoom plus existing maximum text size, Windows forced colours and reduced motion. Tables/canvases may scroll within named regions; the whole page must not gain accidental horizontal overflow. Escape dismisses transient UI without discarding work. Switching stage/workspace asks what to do with unsaved changes and keeps runs associated with their original scope.

## 7. Shared implementation contracts for Claude

Build reusable AutomationShell, WorkspaceContextBar, ItemExplorer, ItemHeader, EditorLayout, InputSchemaForm, ResourceBindingPicker, RunInspector, VersionDiff, PromotionReview and CapabilityState components. These are proposed component names, not existing APIs. Reuse current theme, global search, secret store, jobs, schedules, identity and notification systems. Shared front-end contracts should carry workspace/scope IDs, item path/type/version, draft revision, permissions, save state, run identity, target bindings and capability availability explicitly.

Backend authorization determines every editor/run/promote action; hidden buttons are not enforcement. Context switching cancels obsolete reads and clears scope-specific caches. Use revision checks to prevent overwriting another user's changes. Stream logs/results with bounded rendering, virtualize large lists and lazy-load heavy editors; avoid downloading app builders or graph editors on workspace home.

Do not ship polished controls backed by fabricated results, unsupported language choices or inert buttons. Fixtures belong to previews/tests only. Unsupported capabilities are absent or explained, with no success indication. Preserve production APIs and existing feature status until backend acceptance is established.

## 8. Delivery sequence and design checkpoints

| Stage | Claude builds | Codex design deliverable/review | Exit evidence |
| --- | --- | --- | --- |
| A — foundation | Workspace/stage model, routing, catalog/folders and migration adapters | Context-bar and library prototypes; terminology and scope review | Correct deep links, scoped permission fixtures, no context ambiguity |
| B — script loop | Drafts, schema inputs, test/results, dependencies and versions | Script editor and conflict/recovery state specs | Author/test/compare/deploy journey preserves draft and exact version |
| C — production | Pairing, bindings, changes, approvals and promotion | Production lock and promotion review designs | Wrong-target/missing-binding/stale-review flows blocked correctly |
| D — flows & operations | Graph/outline, triggers, schedules, run inspector, approvals | Flow canvas/inspector/run overlays and keyboard review | Complete branch/retry/approval/error journey with diagnostic evidence |
| E — platform breadth | Apps, data, AI, workers, local/Git workflows | Per-family screen specs using the common shell | Feature-list coverage and complete cross-module journeys |

The checklist remains the source of functional scope; this plan governs presentation and interactions. Feature IDs cited here are references, not a new competing checklist. Before each stage Claude supplies routes/components, API states and representative fixtures; Codex supplies or reviews a concrete screen/state spec. A stage is not visually accepted merely because it compiles or resembles a screenshot.

## 9. Design acceptance and review protocol

For each stage, collect a single batched review set, fix findings together, then perform at most one confirmation round. Record unresolved issues instead of entering an unlimited polish loop.

Required fixtures: empty workspace; realistic 50-item library; 10,000-item virtualized library; long paths and localized text; nested input schema; missing resource; failed dependency resolution; save conflict; expired session; forbidden production action; offline stream; cancelled/failed/retried runs; 30-node and 100-node flows; pending/expired approval; promotion conflict and partial failure. These are design stress targets, not promised capacity limits.

Capture matching routes/states at 1440×900, 1920×1080, 1024×768 and 390×844; include light, dark, high contrast, 200% zoom and maximum reading size. Keep example data identical for comparable screenshots. Capture editor, flow, run and promotion surfaces, not just the home screen. Record reference Windmill version/date and the WeManageIt commit in the evidence bundle.

Acceptance scorecard (all required, no averaging away a blocker):

1. A user can identify area, workspace, stage and draft/deployed status without opening a menu.
2. Scripts, flows, apps, runs and deployment history have predictable separate homes; shared resources remain linked rather than copied.
3. Author → test → inspect → compare → deploy/promote is complete with explicit identity, target and version.
4. Production never receives a write as a side effect of saving, testing, switching context or forking.
5. Pane resizing, navigation, errors and permissions work at the tested sizes with keyboard and assistive technology.
6. Graphite tokens, typography and user reading settings apply to every normal, selected, disabled and failure state.
7. No clipped action labels, nested-card clutter, unreadable graph labels or colour-only state cues.
8. Visual fixtures do not establish live execution/security correctness; backend and real-provider acceptance remain separate gates.

Use the test journeys: create/test a script with a resource binding; compose a flow with approval and retry; diagnose a failed run; promote Development to protected Production; recover a save conflict; revoke permission during an open editor. Track detours and context mistakes, then compare against the reference workflow. Target zero ambiguous production actions and no lost drafts. Do not claim full Windmill parity until each relevant feature-list surface has implementation and design evidence.

## 10. Decisions and ownership

Established decisions: Windmill-like authoring workflow, separate Scripts/Flows/Apps, development/production separation, Graphite theme, existing area switcher and reading preferences, reusable current services, Codex design ownership and Claude implementation ownership.

Proposed defaults to confirm during the first concrete prototype: paired Development/Production with optional Staging, production protected by default, Flow as the visual-editor noun, user-scoped drafts, and an overview/library landing page for Automation. Backend workspace/fork identity, migration semantics, collaboration model and credential binding must be settled before Stage A implementation; Claude must not fabricate those contracts from UI labels.

Codex review occurs when the implementation and evidence are brought to this chat or explicitly delegated. This document does not establish automatic monitoring or authorize messaging another chat. No implementation modules are changed by this design plan.

## 11. Feature coverage map

The Windmill-derived feature-list sections map to screen families as follows: platform/workspaces → shell/catalog; languages/dependencies/schema/results → script editor; visual and code-defined orchestration → flow editor and run graph; human approvals/schedules/webhooks/events → Operate; full-code and legacy apps → app editors; AI development/agents/evaluations/sandboxes → AI; tables/pipelines/dbt/storage → Data; resources/secrets → scoped bindings; identity/permissions → workspace access with Security & access links; versions/Git/promotion/governance → Delivery; CLI/local/API/MCP → editor connection and integration settings; jobs/workers/observability/audit/isolation → Runs and Administration; hosting/hub/branding → instance administration and template picker. This accounts for all current section families without pretending every feature shares one editor.

## 12. Reference sources

- [Windmill core concepts](https://www.windmill.dev/docs/core_concepts): reference navigation and feature families.
- [Script editor](https://www.windmill.dev/docs/script_editor): reference editor workflow; inspect current visual examples before Stage B.
- [Flow editor](https://www.windmill.dev/docs/flows/flow_editor): reference graph and step configuration.
- [Draft and deploy](https://www.windmill.dev/docs/core_concepts/draft_and_deploy): separate saved drafts, deployed artifacts and conflict handling.
- [Deploy to production](https://www.windmill.dev/docs/advanced/deploy_to_prod): paired workspaces, forks and promotion models.
- [Canonical deployment setups](https://www.windmill.dev/docs/advanced/canonical_deployment_setups): development and collaboration patterns.
- [Workspace-specific items](https://www.windmill.dev/docs/advanced/cli/environment-specific-items): environment-dependent definitions.
- [Roles and permissions](https://www.windmill.dev/docs/core_concepts/roles_and_permissions): workspace/path scope reference; preserve WeManageIt's own security policy.
- [Local development](https://www.windmill.dev/docs/advanced/local_development): local edit/preview/Git workflow reference.

The screen contracts, measurements, stages and acceptance criteria above are WeManageIt design proposals informed by these references, not claims that Windmill uses every specified layout or default.

## 13. Interactive design evidence

The [design library](design/README.md) contains the [Graphite evolution prototype](design/graphite-evolution/index.html), whose script, flow and promotion screens extend this plan. The earlier Automation studio prototype is in Git history. These are illustrative screen studies, not shipped functionality or proof of acceptance. Use the screen contracts and accessibility requirements above when implementing behavior that the preview simplifies.
