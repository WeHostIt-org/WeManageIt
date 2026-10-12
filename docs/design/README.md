# Design library

Versioned design references for WeManageIt. Start with [DESIGN.md](../../DESIGN.md) for the shared visual system and the [Automation design plan](../AUTOMATION-DESIGN-PLAN.md) for future workspace implementation.

## Approved Graphite evolution

Start with the [Graphite evolution package](graphite-evolution/README.md) for the expanded six-area design, [Claude implementation prompt](graphite-evolution/CLAUDE-PROMPT.md), [interactive prototype](graphite-evolution/index.html), and [annotated screenshot gallery](graphite-evolution/GALLERY.md). This newer package records the approved direction and distinguishes current, pending and proposed functionality.

## Interactive concepts

Download or clone the repository and open these HTML files directly in a browser. They are self-contained previews; no installation, backend, credentials or build is required. GitLab may display source instead of running HTML. Never enter real credentials or secrets into a preview.

| Concept | Interactive preview | Screenshots |
| --- | --- | --- |
| Websites editor (proposed area) | [Open HTML](websites/index.html), served from the repository root so fonts load | [Notes](websites/README.md) |
| Automation studio | [Open HTML](automation/automation-studio.html) | [Script editor](automation/automation-script.png), [Flow editor](automation/automation-flow.png), [Production promotion](automation/automation-promotion.png), [Mobile](automation/automation-mobile.png) |
| Product-area navigation | [Open HTML](workspace-navigation/area-navigation.html) | [Infrastructure](workspace-navigation/area-infrastructure.png), [Automation](workspace-navigation/area-automation.png), [Backup & recovery](workspace-navigation/area-backups.png), [Mobile](workspace-navigation/area-mobile.png) |
| Reading clarity exploration | [Open HTML](reading/text-clarity.html) | [Comparison](reading/text-clarity.png) |

Automation demonstrates screen switching, Development/Production context and simulated test/approval feedback. Code, SDK names, inputs, execution results and deployment checks are illustrative. The graph and code are presentation examples, not working editors. No runs or deployments are performed.

Navigation and reading previews record earlier design explorations. They are not an inventory of shipped features. The six-area implementation was submitted separately in merge request !54; this library does not include its application changes. The Automation plan is the implementation contract when a preview simplifies behavior or differs in typography, spacing, accessibility, stage protection or responsiveness. These prototypes do not implement the complete reading-preference system.

## Graphite implementation references

Historical screenshots captured during the earlier theme work, not new automation mockups:

- [Desktop](theme/graphite-desktop.png)
- [Dialog](theme/graphite-dialog.png)
- [Mobile](theme/graphite-mobile.png)
- [Light mobile](theme/graphite-light-mobile.png)

The source attachments and third-party product screenshots shown in the conversation are inspiration, not redistributed product assets. This library preserves the available local HTML concepts and their screenshot exports plus the locally captured Graphite references.

## Provenance and maintenance

Archived on 2026-10-09 from this design session. Automation preview and plan: 2026-10-09. Navigation and reading concepts: preceding iterations in the same session. Historical screenshots do not have a verified capture commit and must not be treated as current regression baselines.

Keep editable HTML beside its PNG exports and update them together. Use relative links so the library works after cloning; do not reference temporary files or developer-machine paths. Keep previews separate from production routes and from the actual application screenshots in ../screenshots. Sample data must stay fictional and actions must remain simulated.

Validation: all three HTML previews were loaded from repository files in headless Edge; Automation screen selection and simulated actions were checked. Desktop and mobile Automation layouts received visual review. This is design-preview validation, not feature, authorization or accessibility certification.
