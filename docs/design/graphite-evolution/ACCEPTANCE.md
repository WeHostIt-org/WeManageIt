# Audit, accessibility and implementation acceptance

## Source-backed issues versus unverified visual reports

Baseline source review: origin/main 524413c. Line numbers are orientation only; locate the selectors/components in the current branch before editing.

| Finding | Evidence | Required correction or verification |
| --- | --- | --- |
| Dialog accessible name missing | components/ui.tsx Modal renders native dialog and visible h2 without aria-label/aria-labelledby | Generate stable heading ID and connect aria-labelledby. Preserve native modal focus semantics and Close label. Verify accessible name and focus restoration. |
| Possible bright side rails | styles.css .procedure-stage (~1945), .status-card (~2950), .segmented button + button (~2324) | Inspect computed border/outline/shadow in actual theme/state before changing. Existing dark tokens remap legacy borders; source does not prove a white-line defect. |
| Status rail carries meaning | .status-card uses semantic variants and a 4px rail | Replace unnecessary emphasis with clear text/icon status where appropriate, retaining status meaning. Do not remove all borders or focus outlines. |
| Long conditional policy form | backups/Policies.tsx modal contains sources/destinations/schedules/hooks | Prefer full-page sectional editing. Test focus visibility, errors, scroll and reachable actions at maximum reading size. |
| Modal width/height constraints | styles.css .modal (~1044), 540/950px widths with viewport max and 90vh max-height | Verify at zoom and text spacing; source has responsive max already, so do not label all dialogs broken. Sticky actions must not obscure focused fields. |
| Narrow layout stress | .stack-file-heading .field min-width180; mobile search min-width170; monitor tooltip160–190 | Wrap or adapt based on content; check long paths, multiple controls and tooltip boundaries. |
| Disconnected server navigation | Servers currently routes users to containers/cluster views | Consolidate via stable detail context and preserve existing routes/actions. |
| Inconsistent spacing/cascade risk | Multiple legacy and Graphite/reading layers | Audit computed padding/line-height, overrides and density across controls, tables, tabs and validation messages. Avoid local overrides that cancel reading settings. |

The user-reported white lines and spacing defects remain production visual-audit targets. This package reviewed the new concept renders and current source; it did not claim a complete authenticated visual audit of the latest live application. Capture actual reproduction routes/states and computed styles when implementing fixes.

## WCAG 2.2 AA target

Conformance applies to complete pages and processes, not isolated screenshots. Use [the normative standard](https://www.w3.org/TR/WCAG22/) and manual assistive-technology checks alongside automated tools. Passing the following list alone is not certification.

- Text contrast at least 4.5:1 for normal text and 3:1 for qualifying large text. Required non-text control/state/focus differentiation meets applicable 3:1 requirements. Verify dark, light, high contrast and selected/hover/error/disabled distinctions. Do not infer contrast from a PNG thumbnail.
- Text/icon/shape distinguishes status; charts have units, time range and text/table equivalent. Do not encode success or branch execution only through color.
- Semantic landmarks, ordered headings, named inputs/buttons/regions/dialogs, real table headers, helpful error text and field associations. Use correct tab/listbox/combobox semantics only when their keyboard contracts are implemented.
- Entire task flows work by keyboard; visible focus is not obscured by sticky headers, dialogs or drawers. Focus order follows reading/task order. Restore focus after dismissal; no keyboard trap in editors/terminals.
- Target sizes satisfy 2.5.8 (24×24 CSS pixels or its spacing/exceptions), with a preferred 44px control hit area. Compact table actions retain sufficient target spacing. No hover-only actions or drag-only graph operation.
- Reflow at a 320 CSS-pixel-equivalent viewport where applicable; intentional two-dimensional tables/editors may have scoped scrolling under the standard's exceptions. Verify text resize to 200%, browser zoom, all eight reading sizes and combined large-text cases. No missing labels/actions due to clipping.
- Apply text-spacing stress: line height1.5, paragraph spacing2× font, letter spacing.12em, word spacing.16em. Content and controls remain available. Do not disable zoom or impose fixed text heights.
- Honor reduced motion and pause/stop moving/live content where required. Log streams announce state transitions instead of every line. Charts must not animate continually without controls.
- Accessible authentication: support password managers/paste, avoid unnecessary cognitive tests, provide appropriate alternatives for MFA flows and clear timeout/recovery behavior. Preserve equivalent help placement and avoid redundant entry.
- Screen-reader checks with a supported browser/reader combination cover navigation, dialogs, tables, validation, asynchronous job status and editor escape/focus. Test forced colours on Windows and high-contrast operating settings.

## Visual review matrix for Claude

Minimum viewports: 1440×900, 1920×1080, 1024×768, 390×844; add 320 CSS-pixel reflow and 200% zoom checks. Test dark/light/high contrast, comfortable/compact spacing, default/max reading size, additional text spacing and reduced motion. Choose representative complex surfaces for the cross-product combinations instead of taking redundant screenshots of every permutation.

Capture existing and proposed states using the same fixture, viewport, theme, time range and route. Include one realistic populated state, one empty, one error/denied, one long-content case per surface family. Automation also needs save conflicts, stale baselines, missing resources, dependency failures, failed/retried/waiting runs and partial promotion. Infrastructure needs disconnected/stopped/replaced resources and configuration drift. Identity needs revoked access and failed provisioning; backup needs stale verification and partial restore.

The bounded Impeccable cycle is: complete a stage → one batched visual inspection → one batch of corrections → at most one confirmation pass. Record remaining blockers and their owners rather than silently lowering the requirements or continuing unbounded polishing.

## Behavior acceptance journeys

| Journey | Pass condition |
| --- | --- |
| Server → stack → container → Back | Correct stable resource IDs and inherited context; filters/scroll preserved; direct URL opens same resource |
| Container terminal/logs | Correct instance selected, explicit connection, permission enforcement, disconnect/replacement handled; no commands sent by viewing |
| Git-managed change | Draft/review/commit/impact tracked; protected source not overwritten; stale revision rejected; drift visible |
| Local Compose edit | Validation and diff precede apply; variables/secrets preserved; job outcome and failures accessible |
| Kubernetes drill-down | Namespace/pod/container distinction maintained; controller-managed edits are explicit |
| Script language/test | Only supported runtimes selectable; copy preserves original; dependency/schema diagnostics; exact draft and binding recorded |
| Flow approval | Keyboard alternative available; waiting/rejected/expired not marked successful; evidence corresponds to exact step/run |
| Production promotion | Independent scopes; immutable review; target drift/revocation blocks writes; approval not misreported as deployment |
| Restore/drill | Exact snapshot/target/overwrites/network scope reviewed; integrity and app verification separate; partial failure visible |
| CVE remediation | Same canonical findings from all entry points; exceptions expire; rescan provides real resolution evidence |
| IdP role simulation | Effective grants and provenance shown before apply; administrator escalation is explicit; offboarding failure recorded |
| Pangolin reconcile | Desired/observed diff; manual grants preserved; exact remote IDs and ownership; partial/retry behavior safe |

Backend and authorization tests are independent gates: visual checks cannot establish enforcement. Use repository-prescribed formatting/type/build checks and relevant existing tests. Add meaningful tests for new routing/state/security behavior. Do not add tests that merely duplicate arbitrary CSS values.

## Evidence bundle and completion

Each implementation stage delivers:

1. Baseline and resulting commit, changed route/component list and feature/dependency mapping.
2. Before/after images linked to this package's numbered reference, with route, state, fixture, viewport, theme and reading settings.
3. Commands/results for build and behavior checks; keyboard/screen-reader/contrast findings with reproduction steps.
4. Intentional deviations and reasons, remaining defects and backend blockers.
5. No fake production data, leaked secrets or future-success placeholders; existing functions and old links preserved.

Do not mark feature-list items complete on visual appearance alone. Do not claim full Windmill/Portainer/PBS parity or WCAG certification without the necessary implementation and process evidence.

## This package's verification scope

The concept set was rendered locally in headless Edge at 1600×1100 plus 390×844 mobile, with light and high-contrast server variants. The complete screenshot set received a batched visual review; primary server/editor/identity/flow views were inspected individually. The script parser and browser runtime were checked, the server → stack → container → terminal-preview journey was exercised, and the captured mobile pages were checked for document-level overflow. A readability correction increased supporting table/metadata type before the confirmation render.

These are prototype checks, not the full production matrix above. Full keyboard/screen-reader conformance, all text-size combinations, authenticated application behavior and live providers remain implementation acceptance work. See preview-checks.json for machine-recorded preview checks; it does not certify the application.
