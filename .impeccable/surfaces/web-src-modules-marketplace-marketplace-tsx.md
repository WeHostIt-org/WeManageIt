---
version: 1
slug: "web-src-modules-marketplace-marketplace-tsx"
primary_target: "web/src/modules/marketplace/Marketplace.tsx"
related_targets: ["web/src/modules/marketplace"]
---

# Marketplace (Integrations)

Mode: Operate. Administrators find, evaluate and install integration plugins. The page is the first one in the Integrations area; installed plugins appear as their own Integrations pages (e.g. Mailcow with tabs).

Audience: operators and administrators. Job: discover an integration, judge trust and permissions, start a reviewed install. Constraint: no plugin backend exists yet, so the catalog is labelled sample data and Install stops at the permission review with an honest "not available yet" state. Never claim installs, counts or ratings as live.

Unresolved: catalog sources, signing and the install job are later backend work.

## Direction contract

THESIS: A storefront you can trust: one spotlight and a shelf per category, where every card says who made it, how far it is trusted, and where it will land in WeManageIt. It refuses the anonymous tile wall of "APP" boxes.

OWN-WORLD: Graphite unchanged: charcoal canvas and panels, cyan for selection and the one primary; no magenta outside the wordmark, no eyebrow labels. Plugin monograms on raised tiles; trust written as icon + words.

STORY: The operator sees what is featured, scans categories, opens a plugin, reads what it adds and what it can reach, and reviews permissions before anything installs.

FIRST VIEWPORT: Page header with title, sample-catalog note and a wide search at right. Left page rail (Discover, Installed, Updates, Categories with counts, Trust). Main: spotlight panel, text and primary "Review & install" on the left, a live miniature of the Integrations page the plugin adds on the right; category shelves of three cards below (four left an orphan card in the 1440 column).

FORM: Spotlight and shelves, position 3 of 7 on my ordered list, seed key cb6d2dd2. Signature move: the "Lands in Integrations › Mailcow" miniature, which previews the page a plugin adds, in the spotlight and the detail view.

FINISH: unreviewed and undocumented is unfinished; this build ends with the finish review, the verdict, DESIGN.md, and every shipping raster carrying its provenance
