# Websites workspace concept

> **Status:** Built (v1.10.0, merged in !72; Compose redeploys, previews and Compare added in v1.19.0 through !140 and !190). User docs: [Websites](../../WEBSITES.md).

Interactive design concept for a proposed seventh workspace area, **Websites**: editing a site the team already runs in a WeManageIt-managed container. Git holds the source; Docker runs the built image. Product context is in [PRODUCT.md](../../../PRODUCT.md); the visual system is unchanged Graphite ([DESIGN.md](../../../DESIGN.md)).

Open `index.html` from a local static server rooted at the repository (the wordmark font loads from `web/public/fonts`). Game artwork loads from the public wehostit.org image URLs and needs network access.

## What it shows

- **Editor: Live beside Draft.** The live site and the draft preview render side by side and scroll together. Changed regions are outlined in cyan on Draft and dashed on Live, each tagged with old → new prices. Click any region to edit it in the inspector. Content and Code modes share one draft; Code is locked for editors.
- **Price drift.** WeHostIt's real hardcoded prices disagree (the ARK home card says $17.99, its plans start at $23.99; the featured Hytale banner says $23.99, its plans start at $11.99). Extraction kept them as overrides so nothing changed for visitors, and the editor flags them with a one-click "Use tier price".
- **Content.** The 48-game catalog with tiers, a single editable price ladder, home sections, FAQ and About.
- **Assets.** Game artwork with usage and a local-file replace that previews in Draft.
- **Changes.** Field-level diff by file, commit message, editor "Request review" and administrator "Approve and publish". Publishing runs commit → CI build → image → redeploy by commit tag → health check, with a log and an optional simulated build failure.
- **Releases, Onboarding report, Connection.** Release history with redeploy (warning on releases that predate content files), the onboarding findings and the AI-proposed, human-reviewed content extraction, and how the site builds and runs.

Use the account menu to switch between Administrator and Editor, and between Graphite and Light.

## Truthfulness

The WeHostIt catalog, descriptions, tiers, price ladder, FAQ and perks come from the public WeHostIt source and are used read-only. Commits, SHAs, pipelines, previews, deployments, the extraction merge request and its rendering check are simulated. Nothing connects to wehostit.org or its repository.

## Files

`index.html`, `websites.css`, `websites.js`, and `catalog.js` (the catalog as it would look after extraction).
