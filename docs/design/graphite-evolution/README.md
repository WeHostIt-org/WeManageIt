# Graphite evolution — approved design package

> **Status:** Built (v1.10.1, merged in !70): the Graphite UI and workspace areas follow this package; capabilities it marks as pending or proposed are tracked in the [feature checklist](../../FEATURE-CHECKLIST.md). User docs: [Design system](../../../DESIGN.md).

Prepared 2026-10-10. The direction and ten interview decisions were approved in this design session. These are implementation references, not a shipped UI or proof that proposed capabilities exist.

## Start here

1. Give Claude [the implementation prompt](CLAUDE-PROMPT.md), [the design plan](PLAN.md), [screen contracts](SCREENS.md), and [the acceptance/audit guide](ACCEPTANCE.md), with access to this entire directory.
2. Open [the interactive prototype](index.html) locally in a browser. It requires no server, dependencies, sign-in or network connection. Keep its CSS, JavaScript and assets beside it. The included font is licensed in [assets/OFL.txt](assets/OFL.txt).
3. Read [the screenshot gallery](GALLERY.md) alongside the screen contracts. Annotations below each mockup identify design intent; the document specifies behavior the image cannot show.
4. Preserve the existing Automation plan from the design-library work. This package extends it across the product and updates its repository baseline. Earlier concepts are in Git history.

## Included

- 12 desktop reference screens, 2 theme variants, 4 mobile examples and a workspace-menu detail.
- A connected server → stack → container journey, working infrastructure detail tabs, area navigation, theme and density selectors, annotations toggle, and sample table filtering.
- A design/implementation boundary, source-backed feature inventory, proposed additions reconciled with the checklist, UI audit targets and WCAG 2.2 AA acceptance requirements.
- Reproducible HTML/CSS/JS sources. All screenshot data is invented and all operations are simulated.

Prototype limits: search, account, mutation buttons, non-infrastructure tabs, editor fields and flow nodes are illustrative. Demo buttons show explanatory feedback. There is no editor engine, graph engine, live metrics, authorization enforcement, provider connection, execution or deployment. Production selection is contextual illustration, not an enforcement implementation. The mobile Automation editor interaction is specified in the plan, not implemented in this prototype. Do not copy prototype code into production as a finished feature.

## Repository provenance

- Inspected main: `origin/main` at `524413c`.
- Inspected pending Automation branch: `origin/feature/automation-workspaces` at `909eb2d61e30cbebb527152313a566720583d70e`.
- The local checkout remained on `codex/pixel-wordmark`; main and pending source were read using Git without overwriting unrelated work.
- Main now includes the six-area navigation, design library, pixel wordmark, backup policies/repositories and CVE surfaces. Earlier handoff prerequisites referring to these as unmerged are obsolete at this inspected main baseline.
- Recheck these statuses before implementation; a design artifact is not an instruction to reset or merge branches.

The package does not mark roadmap features complete. Its only application edit is the subsequently requested loading/sign-in gate wordmark CSS fix. This package is submitted independently on codex/graphite-evolution-design against main; it initially contained no application runtime changes. A subsequent user-requested CSS fix aligns the loading/sign-in gate wordmark with the main app.

## Using this alongside the pending Automation buildout

At submission, origin/feature/automation-workspaces had advanced to 4c6ced6 (Move visual workflow orchestration to completed features). The design review predates that commit. Historical capability classifications in this package must be reconciled against the current feature branch before implementation; do not remove or rebuild newer working features to match an older mockup.

Prefer merging this documentation-only merge request into main first. Claude can then read the package from an updated main checkout or a separate reference worktree while continuing its existing feature branch. If the design MR is still pending, fetch codex/graphite-evolution-design and inspect its docs in a separate checkout/worktree. There is no need to merge or cherry-pick the design branch into the Windmill feature branch merely to read references. Do not reset, rebase, push to or merge that feature branch as a side effect of obtaining the references.

Start with CLAUDE-PROMPT.md, then PLAN.md, SCREENS.md and ACCEPTANCE.md. Open the PNGs and prototype rather than relying only on source text. Ask Claude to first map the latest implemented features to the design and identify differences, then apply the presentation changes while preserving current behavior. Choose the implementation branch separately from this design-only MR.
