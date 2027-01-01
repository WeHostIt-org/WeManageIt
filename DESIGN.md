---
name: WeManageIt
description: Graphite, an operator's workspace for servers, containers, backups and automation
colors:
  canvas: "#0f1215"
  panel: "#171b1f"
  panel-raised: "#20262c"
  edge: "#30373f"
  divider: "#262d34"
  control-edge: "#69747f"
  foreground: "#f3f5f7"
  secondary: "#c3ccd5"
  cyan: "#00cbea"
  action: "#00cbea"
  action-hover: "#52def2"
  action-ink: "#07181d"
  pink: "#f331c5"
  selected: "#12303a"
  status-good: "#79dfa0"
  status-warn: "#ffd17d"
  status-bad: "#ff9b98"
  canvas-light: "#f3f5f7"
  panel-light: "#ffffff"
  panel-raised-light: "#edf1f4"
  edge-light: "#cbd2d9"
  divider-light: "#dde3e8"
  control-edge-light: "#7d8995"
  foreground-light: "#172027"
  secondary-light: "#53606c"
  cyan-light: "#00788c"
  pink-light: "#b00089"
  selected-light: "#e0f4f7"
  status-good-light: "#196534"
  status-warn-light: "#795000"
  status-bad-light: "#a42d28"
typography:
  headline:
    fontSize: "1.75rem"
    fontWeight: 650
    letterSpacing: "-0.02em"
  metric:
    fontSize: "1.5rem"
    fontWeight: 650
    fontFeature: "tnum"
  title:
    fontSize: "1.0625rem"
    fontWeight: 650
  body:
    fontFamily: "Lexend, Segoe UI, system-ui, sans-serif"
    fontSize: "1rem"
  data:
    fontSize: "0.9375rem"
  label:
    fontSize: "0.875rem"
  mono:
    fontFamily: "Cascadia Code, Consolas, monospace"
    fontSize: "0.9375rem"
rounded:
  tag: "6px"
  control: "7px"
  inset: "8px"
  menu: "10px"
  panel: "12px"
  pill: "999px"
spacing:
  row-pad: "0.875rem"
  panel-pad: "1.25rem"
  gap: "1.25rem"
  row-pad-compact: "0.5rem"
  panel-pad-compact: "0.875rem"
  gap-compact: "0.875rem"
components:
  button-primary:
    backgroundColor: "{colors.action}"
    textColor: "{colors.action-ink}"
    rounded: "{rounded.control}"
  button-primary-hover:
    backgroundColor: "{colors.action-hover}"
    textColor: "{colors.action-ink}"
  panel:
    backgroundColor: "{colors.panel}"
    rounded: "{rounded.panel}"
    padding: "{spacing.panel-pad}"
  kind-tag:
    backgroundColor: "{colors.panel-raised}"
    textColor: "{colors.secondary}"
    rounded: "{rounded.tag}"
    padding: "0.125rem 0.5rem"
  tab-selected:
    textColor: "{colors.cyan}"
    height: "2.75rem"
  tab-badge:
    backgroundColor: "{colors.panel-raised}"
    textColor: "{colors.secondary}"
    rounded: "{rounded.pill}"
  action-menu:
    backgroundColor: "{colors.panel-raised}"
    rounded: "{rounded.menu}"
  run-log:
    backgroundColor: "{colors.canvas}"
    rounded: "{rounded.inset}"
    padding: "0.75rem"
---

# Design System: WeManageIt

## Overview

**Creative North Star: "Graphite: the resource is the anchor"**

The approved Graphite direction uses neutral charcoal surfaces, cyan primary actions and active navigation, and restrained magenta brand details. The wordmark is text: WeManageIt, or the edition's name. The edition's icon stands before it, 1.5rem high and with an empty alternative text, wherever `Brand` (`components/ui.tsx`) is used: the sidebar, sign-in, first-run setup and the loading screen; a collapsed sidebar shows the icon alone. Use `Brand`, never a copy of its markup. The product icons (a pixel-art server box and a small tile of its symbol, one pair per edition) are also the browser tab's, an installed app's, push notifications' and WeManageIt Desktop's. They have one drawing for both themes. The interface supports infrastructure operators managing real servers, containers, deployments, backups and automation.

The Graphite evolution (October 2026) refined this world rather than replacing it. Every server, stack and container has one linkable page that says what it is, how fresh that knowledge is, and what you may do to it; lists lead into those pages and Back returns you where you were. Measurements sit in a strip divided by rules, not in a wall of cards, and state is always written in words beside an icon. Quiet dividers that separate content are distinct from the stronger control boundaries that mark what you can operate.

Graphite is the dark theme. With no stored choice the page follows the operating system (light or dark, live); explicit light, dark and high-contrast preferences remain supported, and every token below has a light and a high-contrast value. Concept-image data is illustrative and must never ship as live data.

**Key Characteristics:**
- Charcoal canvas, panels and raised surfaces; depth comes from tone and thin borders, not shadow.
- Cyan for selection, focus, links and the one primary action; magenta only as brand note and second chart series.
- One interface sans family at three reading roles (body, data, detail); the name is always the official logo file, never set as text in its place.
- Resource workspaces: breadcrumb, resource header, metric strip, tabs, main panel with a facts panel beside it.
- Status is icon plus text; unknown is written "Unknown".
- Density (Comfortable, Compact) works independently of text size.

Where the tokens live: base surfaces and the primary button in web/src/graphite.css; reading roles in web/src/reading.css; dividers, control edges, status colours, density and the workspace components in web/src/evolution.css (loaded last, so its semantic tokens win over the legacy layers); shared React building blocks in web/src/components/workspace.tsx; editor themes in web/src/modules/actions/monacoTheme.ts. Existing feature colour tokens are generated by web/scripts/themes.mjs; regenerate theme.css after changing that generator.

Design concepts, interactive previews and historical visual references are indexed in [the design library](docs/design/README.md). The approved evolution package is [docs/design/graphite-evolution](docs/design/graphite-evolution/README.md); [IMPLEMENTATION.md](docs/design/graphite-evolution/IMPLEMENTATION.md) separates what was built from what remains proposed. Proposed items are not part of this system.

Future Automation modules follow [the Automation workspace design plan](docs/AUTOMATION-DESIGN-PLAN.md): Windmill-like authoring, test, run-inspection and promotion workflows within the existing Graphite system. Codex owns design review; Claude implements feature modules. The Action editor layout, the language matrix and staged promotions are now built (below); the stage selector, workspace pairing and the rest of the plan remain a proposed contract, not evidence of implemented features.

## Colors

A neutral charcoal ramp with one cyan accent, a restrained magenta, and three semantic status colours that are never the only carrier of meaning.

### Primary
- **Signal Cyan** (`cyan`, `action`): selection, focus outlines, links, selected tabs, breadcrumb links, row links, the current step in a sequence, the editor cursor, and the first chart series. In light mode the text/focus cyan deepens (`cyan-light`) while the primary button fill stays the bright `action` cyan with dark ink (`action-ink`).

### Secondary
- **Brand Magenta** (`pink`): the brand note in the wordmark and the second chart series, which is also dashed (6 4) so the series never depends on hue. Not used for actions or state.

### Neutral
- **Charcoal Canvas** (`canvas`): the page; also the inset behind run logs and output.
- **Panel** (`panel`): panels, editors, the sticky action bar.
- **Raised** (`panel-raised`): table header rows, kind tags, tab badges, hover on list rows, floating menus.
- **Edge** (`edge`): the outer border of panels and menus.
- **Divider** (`divider`): quiet rules between rows, metric cells, tabs and sections. Dividers separate content and never mark a control.
- **Control Edge** (`control-edge`): borders of inputs, selects, textareas and buttons; reaches at least 3:1 against the panel.
- **Foreground / Secondary** (`foreground`, `secondary`): text and supporting text. Dark-mode secondary is set by reading.css.
- **Selected** (`selected`): text selection and completed-step fill.

### Status
- **Good / Warning / Bad** (`status-good`, `status-warn`, `status-bad`): status text, inline errors, destructive menu items, trend bars and their keys, the admin-grant warning in role mappings.
- **State surface** (`.state-surface` in evolution.css, setting `--state`): a notice or card that carries a state has a 1px border in the state colour mixed 55% toward `edge` and a 9% tint of it over the panel, never a coloured left bar. A notice leads with `StateIcon` (warning triangle, blocked circle or check, in the state colour); dense repeated items (Flow steps, add-on cards) take the border and tint alone and name the state in words.

### Named Rules
**The One Cyan Primary Rule.** A view has at most one cyan-filled primary action. Everything else is a secondary button, a text button or a menu item.

**The Partial Is Warning Rule.** "Partial" (mixed results in backups, stacks, promotions and remediation) uses the warning tone everywhere in the product, never good and never bad.

**The Divider Is Not a Boundary Rule.** Content separation uses `divider`; anything operable uses `control-edge`. Never swap them to make a layout look lighter.

## Typography

**Interface Font:** the shared sans stack set in styles.css (Lexend, served by the app, then Segoe UI and the system sans; accessibility.css)
**Mono Font:** Cascadia Code (with Consolas, monospace) for code, logs, digests and identifiers
**Wordmark:** the name is a picture, not a font: the official logo files `web/public/icons/logo-light.svg` and `logo-dark.svg`, outlined letters and all (see The Official Logo Rule).

**Character:** one plain sans at three reading sizes; weight and colour, not new families, carry hierarchy.

### Hierarchy
- **Headline** (650, 1.75rem, letter-spacing -0.02em; 1.5rem below 800px): the resource title in the resource header. The Action editor title is 1.5rem.
- **Metric** (650, 1.5rem, tabular numerals): the value in a metric strip cell.
- **Title** (650, 1.0625rem): panel, inspector and run drawer headings.
- **Body** (1rem, `--text-body`): prose and controls.
- **Data** (0.9375rem, `--text-data`): table cells, status text, resource meta line, facts values, row headers.
- **Detail** (0.875rem, `--text-detail`): breadcrumbs, metric and fact labels, panel meta, tab badges, kind tags.
- **Small label** (600, 0.78125rem / 12.5px, its own colour): group headings in palettes and lists, facet headings, column heads in the Flow builder, the timeline's Now. Never uppercase or tracked; the words are Title Case in source.

Reading preferences live in Settings and are linked from the account menu. Comfortable (16px at the browser default) is the default; Compact and Larger presets set the same eight-step text scale (14–28px equivalent). Use rem for typography, with body/control, data and detail roles in reading.css. Preserve browser font defaults and zoom. Theme, standard/high/device contrast, extra reading spacing, underlined links and reduced motion are browser-local choices. Code editors and terminals follow text size without reconnecting sessions. OS reduced motion always takes precedence. Avoid fixed text-container heights and keep tables scrollable at larger sizes.

**First paint and the browser's colour.** The preference is parsed in one place (web/src/lib/appearance.ts). A small classic script built from web/src/boot/appearance.ts loads first in each page's head (Core's Content-Security-Policy allows no inline script) and sets `data-theme`, `data-contrast`, text size, density, reading options, reduced motion and `color-scheme` on `<html>` before the first paint; the app applies the same preference again when it starts. `<meta name="theme-color">` starts as a light/dark pair on the two canvas colours and then follows the theme in effect, read from the computed `--canvas`.

### Named Rules
**The Official Logo Rule.** Every place that shows the product's own mark uses the shared `Brand` (components/ui.tsx) with the official logo files, unchanged: no redrawn, recoloured or typed version. The file for light backgrounds shows in the light theme and the one for dark backgrounds in the dark theme; the sign-in story panel is dark in every theme and always uses the dark one. Heights: 32px in the header and on small pages, up to 43px in the sidebar, 64px on sign-in, loading, maintenance and upgrade pages; in px, so its pixels stay sharp, and never wider than its place. In a header under 80rem and in the collapsed sidebar the icon stands alone. Width and height are set before the file loads. The logo is read once: as the product's name, or, where it links home, by the link's own label. A standalone app has its own two files, with "Part of WeManageIt" as text under the logo; a tenant's logo stands beside it.

**The Row Headers Are Data Rule.** A row header (`th scope="row"`) names its row: data size, foreground colour, weight 600, no uppercase, no tracking, no fill. Column headers sit on the raised fill in secondary text without tracking.

**The Tabular Numbers Rule.** Numeric data, metric values and chart axes use tabular numerals.

## Layout

The persistent desktop sidebar (258px) groups navigation for the current workspace area. It follows the theme: a panel in the light theme, the darkest surface in the dark one. Its colours are the `--side-*` tokens on `.sidebar` (graphite.css), and everything in it uses them. The header places the area switcher and search first, then Update available (administrators, when a newer release is known), the Wiki book button, notifications, Add Environment (administrators only, Overview and Infrastructure only), and the account menu at the far right. Notifications open alerts and show the real open-alert count. The account menu contains Account & Security, theme switching, Appearance & Reading and Sign Out. Mobile uses a navigation drawer and a full-width search row; below 560px the area switcher takes its own row.

The header workspace-area switcher groups pages into Dashboard, Overview, Infrastructure, Automation, Backup & Recovery, Security & Access, Integrations, Websites, Web Views, Status, Incidents and Observe. Page ownership is defined in web/src/lib/workspaces.ts; page ids stay in sentence case, and navigation, breadcrumbs, headers and search show them in Title Case (`pageTitle`, `navTitle`, `areaTitle`). Settings and account controls stay global, and global search spans all permitted pages. Inaccessible areas are disabled with a role explanation. A link opens its page in the area the person is in (web/src/lib/place.ts): the history entry keeps the area, `GuestBar` over the page has the way back and Open in <Workspace>, and only the switcher, the sidebar and that button change the area. An address opened on its own selects the page's own area. An area may have its own tab of a page that lives elsewhere (`areaCopies`), in the sidebar's Related Activity group: the same page, narrowed by `workspace=<id>` in its address, with `WorkspaceScope` to show all workspaces; area switching remembers the last visited page during the signed-in session. The switcher supports Tab, arrow keys, Home/End, Escape, outside dismissal and a scrollable mobile list, and keeps its visible label beside the trigger. New feature pages must be assigned an area and retain existing authorization boundaries.

**Resource workspace.** Breadcrumbs; the resource header (title, kind tag, one meta line with environment, connection and data age; actions at the right); a metric strip; tabs; then a two-column body of the main panel and a facts panel (`minmax(18rem, 22rem)`), stacking into one column below 1100px. Each tab reuses the existing feature module, with the module's own title and environment picker hidden because the page already names them.

**Sectioned editors.** Long forms (the backup policy editor) use a 12rem sticky section index beside full-width sections, with a sticky action bar at the bottom that never covers the focused field; the index wraps above the form below 900px.

**Action editor.** Header, then the authoring pane beside a Test inputs inspector (16–20rem); the inspector moves under the editor when the shell is narrower than 1000px (container query), and the editor keeps at least 560px when side by side. The run drawer sits below, with logs and result side by side (3:2) above 900px. The Actions list can be hidden for a wider editor.

**Page width.** Every page declares one of three width classes in `web/src/lib/pagewidth.ts`, and the app shell puts the class on the page container (`.main-shell[data-width]`). The widths are tokens in evolution.css.

| Class | Token | For |
| --- | --- | --- |
| Bounded | `--page-bounded` (1800px) | Pages people read: overviews, summaries, card dashboards, settings, forms, wizards and documents. The default. |
| Wide | `--page-wide` (2200px) | Dense tables and lists, scanned across many columns. |
| Full | `--page-full` (the whole window) | Pages people work in: editors, logs, terminals, consoles, queries, boards, canvases, file browsers and comparisons. |

To declare a page, add it to `pageWidths` (a page missing there does not compile, and `pagewidth.test.ts` lists every route); a tab of a detail page goes in `detailWidths`. A view that opens in a page's place, such as an editor over its list, goes in `viewWidths` and draws `<OpenView name="…" />` beside itself, so the page is wide only while it shows. The wiki and Page Not Found are always bounded. Every Work page is full, whatever it shows: people switch between a project's tabs all the time, and the page must not change size under them.

- **Bounded pages:** AI Assistant, AI Evaluations, AI Knowledge, AI Local Models, AI Memory, AI Overview, AI Policy, AI Providers, AI Usage, Access Policies, App Catalog, App Templates, Approvals, Build Runners, Channels, ChatOps, Connect a Client, Connections, Correlations, Cost, Dashboard, Data Sources, Delivery Settings, Dependencies, Docker Sockets, Docs Search, Docs Settings, Docs Trash, Embed Policy, Escalation Policies, Event Types, Folders, GitOps Automation, Grafana Migration, IaC Overview, IaC Policies, IaC Runners, Import, Inbound Integrations, Incident Reports, Incident Rules, Incident Settings, Incidents Overview, Infrastructure Overview, Ingestion, Maintenance, Manage Dashboards, Marketplace, Monitoring, My AI, My Notifications, My On-Call, Notification Add-Ons, Notification Policies, Notification Settings, Notifications Overview, Onboarding Report, Overview, Preview, Protocols, Recovery, Recovery Drills, Recovery Plans, Recovery Reports, Registries, Releases, Rightsizing, Routes, Runbooks, Security, Security Reports, Settings, Shared Configuration, Sites, Snapshots, Sources, Spaces, Status Overview, Status Page Incidents, Status Pages, Status Settings, Telemetry Storage, Templates, Trash, Uptime Import, Vantage Points, Web Apps, Welcome, Workspace Home, Workspace Settings.
- **Wide pages:** AI Permissions, AI Tools and Access, API, Access Requests, Access Reviews, Activity, Advertising Brands, Advertising Campaigns, Advertising Connections, Advertising Create, Advertising Insights, Advertising Library, Advertising Overview, Advertising Queue, Advertising Reports, Advertising Research, Advertising Rules, Agent Library, Alert Rules, Alerts, Apps, Assessments, Assets, Azure Containers, Backups, Business Budgets, Business Companies, Business Contracts, Business Deals, Business Directory, Business Equipment, Business Expenses, Business Follow-Ups, Business Incidents, Business Invoices, Business Joining and Leaving, Business Leave, Business Margin, Business My Page, Business Personal Data, Business Playbooks, Business Policies and News, Business Purchasing, Business Quotes, Business Reports, Business Requests, Business Servers, Business Service Catalogue, Business Stock, Business Time Sheets, CI Pipelines, Cases, Change Calendar, Checkouts, Cloud, Compliance, Component Catalog, Containers, CrowdSec, Databases, Deliveries, Delivery Metrics, Deploy Policies, Detections, Devices, Docker Swarm, Environments, Errors, Executions, Fail2ban, File Connections, File Integrity, Firewall, Fleets, Flows, Git Repositories, Git Webhooks, HTTP Routes, Hardware, Hosts, IaC Drift, IaC Projects, IaC Resources, IaC Runs, Identity & Access, Image Builds, Image Updates, Images, Incidents, Intrusion Protection, Inventory, Kill Switches, Kubernetes, Monitors, Network Inventory, Network Quality, Networks, Notification Events, On-Call, Plugin, Procedures, Proxmox, Proxmox Backup Server, Query Library, Readiness, Recent Changes, Recovery Objectives, Recovery Runs, Remote Sessions, Resource Syncs, Resources, SLOs, Schedules, Search, Secret Scanning, Secrets, Servers, Session Recordings, Share Users, Shares, Silences, Software, Start, Subscribers, Supply Chain, Tenants, Triggers, Update Proposals, Volumes, Vulnerabilities, Web Analytics, Workers.
- **Full pages:** AI Sessions, Actions, Backlog, Boards, Changes, Changes & Promotion, Code, Compose Stacks, Content, Data Tables, Explore, Hunt, Issues, Logs Browser, Metrics Browser, Pipelines, Profiles, Remote Connections, Service Logs, Service Map, Storage, Terminals, Traces, Versions, Work Automation, Work Boards, Work Calendar, Work Dashboards, Work Development, Work Filters, Work Forms, Work Goals, Work Plans, Work Project Settings, Work Projects, Work Queues, Work Reports, Work Settings, Work Summary, Work Teams, Work Timeline, Your Work.
- **Wide detail tabs:** server (containers, networks, volumes, images, software, host, fail2ban, crowdsec); stack (software).
- **Full detail tabs:** stack (configuration, logs); container (logs); ssh (files); workload (logs); pod (logs, console). Other detail tabs are bounded.
- **Full views:** Apps: Builder, Dashboard: Panel Editor, Databases: Live Queries, Flows: Editor, Hosts: Files, Proxmox: Console, Remote sessions: Watch, Session recordings: Replay, Spaces: Editor, Status pages: Design, Workspace home: App.

**Working panes.** On a full page, the pane people work in also takes the window's remaining height: give it `ref={workPane}` (`web/src/lib/workpane.ts`), or `workPaneLeast` when it grows with its content, and set `--work-min` for its least height. Panes beside it have a share of the frame in percent with a floor in px, and a `Splitter` (`web/src/components/Splitter.tsx`) between them: drag it, or focus it and use the arrow keys (Shift for larger steps), Home and End. `usePane` saves each size to the person's account and to the browser. Both apply from 1101px; narrower windows keep each page's own stacking rules. Prose on wide and full pages keeps `--page-measure` (80ch) and forms `--page-form`; only working surfaces stretch.

**Density.** `--row-pad`, `--panel-pad` and `--gap` set row, panel and page rhythm; Compact (`data-density="compact"`) tightens all three without touching text size, and Roomy loosens them. Comfortable is the default. Page-level blocks (panels, card grids, a panel beside a panel, the panels of a settings form) are always `--gap` apart, never a fixed step, so the Spacing setting reaches every page; a page wrapper that stacks with `gap` joins the margin reset in evolution.css (as `.workspace-page` and `.tenancy-page` do) so margins do not add to the gap, and a tenant's own pages use the main area's padding (`--main-pad-y`, `--main-pad-x`). Summary tiles (`.update-summary`) are a card grid and use `--gap` too. In a filter row (`.toolbar`) a bare search box shares the line with its button and filters. Plugin fields keep the 18px field rhythm through their grid gap, not each field's margin, and a dialog's intro sits 18px above its first field. A panel that holds only a table draws it edge to edge, framed by the panel alone. A row's own buttons (`.row-actions`) sit in a row 8px apart. A heading after a fact list starts a new section (24px), groups of tick boxes in a form keep the 18px field rhythm, and a `.panel-note` outside a panel is a page block without the panel inset. A table that can be wider than a phone sits in a `.table-scroll` box.

**Spacing scale.** Fixed gaps, paddings and margins use `--space-2` … `--space-32` (evolution.css), rem steps named by their pixel size at the default text size: 2 (0.125rem), 4, 6, 8, 10, 12, 14, 16, 20, 24 and 32 (2rem). They grow with text size, as rem does; density uses the three tokens above instead. A value off the scale (any px spacing, which does not grow with text size, and odd rem steps) stays written out; never round a value to a step.

### Named Rules
**The List Stays Mounted Rule.** Detail pages open over their list, which stays mounted but hidden underneath, so browser Back restores filters, sort and scroll. Detail pages carry breadcrumbs back to the list.

**The No Horizontal Overflow Rule.** Pages never scroll sideways at 320px or at the largest reading size. List tables do not scroll sideways at 1280px and wider: they wrap and stack their values (Stacked Cells); only data grids, code and diagrams scroll inside their own container. `web/scripts/measure-scroll.mjs` measures every page.

## Elevation & Depth

Graphite is flat. Depth is tonal: canvas, panel and raised surfaces, separated by 1px edges and dividers. There is no glow, glass, gradient or coloured rail; nested content inside a panel is divided by rules, not lifted.

### Shadow Vocabulary
- **Floating menu** (`box-shadow: 0 12px 32px #0006`): the action menu and a Combobox's list only, fixed to the viewport so scrolling tables never clip them. No other surface casts a shadow.

### Named Rules
**The Meaning Is Not a Rail Rule.** State lives in text and icons. Sequences such as procedure stages use a neutral divider on the left edge, never a status-coloured bar.

## Shapes

Outer panels have gently rounded 12px corners; insets inside a panel (log output, language summary, promotion stages, simulation results, inline errors) use 8px; controls 7px; kind tags 6px; floating menus 10px; tab badges are pills; step markers are circles. Borders are 1px throughout; the selected tab is the only 2px line.

The radii are tokens in evolution.css: `--radius-tag` (6px), `--radius-control` (7px), `--radius-inset` (8px), `--radius-menu` (10px), `--radius-panel` (12px) and `--radius-pill` (999px). A rule whose radius is exactly one of these uses the token; other radii (circles at 50%, one 99px pill, and older 2–5px, 9px, 11px and 13–16px corners) stay written out.

## Motion

Motion is brief and functional: colour and border fades on hover, a sheet sliding in, loading indicators. Transition timings use `--duration-140`, `--duration-150` and `--duration-160` and the easing `--ease-out-expo` (`cubic-bezier(0.16, 1, 0.3, 1)`), in evolution.css; other timings (loading loops, one-off durations, the plain CSS easing keywords) stay written out. Reduced motion (the system setting, or Reduce motion in Appearance & Reading, `data-reduce-motion="true"`) shortens every animation and transition to 0.01ms in reading.css with `!important`, so durations set from these tokens stop too.

## Components

### Buttons
- **Shape:** 7px radius, 1px control-edge border.
- **Primary:** bright cyan fill with dark ink, weight 650; hover lightens the fill. One per view.
- **Text buttons, breadcrumb links, row links:** no fill or border, cyan text; hover underlines.
- **Disabled:** 50% opacity, not-allowed cursor.
- **Focus:** 2px cyan outline, 3px offset, on every focusable element.
- **Hover on touch:** decorative hover styles (fill, colour, border, shadow, transform) sit inside `@media (hover: hover)`, so a tap on a touch screen does not leave them stuck on. Focus styles (`:focus-visible`, `:focus-within`) stay outside it. Hover that reveals a control (row actions in the inbox, heading anchors in the Wiki, a web view tile's resize handle) is not wrapped; where one exists, a `@media (hover: none)` rule shows the control on touch screens.
- **Busy:** while the work a button started runs, a 14px spinner (a ring in the button's ink) comes before the label, or takes the place of its leading icon; the label changes to its in-progress wording where one is given ("Deploy Changes" → "Deploying…"), otherwise it stays. A busy button always says what it is doing: never a spinner alone, except on an icon-only button, where the spinner replaces the icon. It never gets narrower than at rest (its resting width becomes its minimum) and may grow to fit, to the right where the row allows; it keeps full strength (even when the page disables its siblings), ignores further clicks and sets `aria-busy="true"`.

### Loading States
One system, five pieces, in `web/src/components` and `web/src/lib/loading.ts`:

- **Top bar** (`TopProgress`): a 3px indeterminate cyan bar directly under the app header, over the top of the page. It shows while a page's code loads (`RouteLoading` as the `Suspense` fallback) or while a request someone started is in flight, after 150 ms (fast loads never flash it) and for at least 300 ms once shown. It is driven by one counter: `api()` counts a request as foreground when it starts within a second of a click, key press or navigation, or while other foreground work is pending. Live-update refreshes (`useLive`, run through `inBackground`) and timer polls away from any action never show it. `role="progressbar"`, named "Loading".
- **Busy button** (`Button` in `components/Button.tsx`): an `onClick` that returns a promise shows the busy state until it settles; `busy` and `busyLabel` cover work the caller tracks. Use `Button` for the in-progress wording. Plain `<button>`s get the spinner automatically, by this rule:
  - A request started while a button's click or a form's submit (Enter included) is handled belongs to that button, and so does every request its handler makes in a row (one starting while the button still has one in flight, or within 100 ms of the last answering).
  - A new click hands ownership to the new button, so a second button never marks the first. A busy button ignores further clicks while its request is in flight; once the request has answered (an error, say) it takes a retry at once, even while its spinner lingers for the handler's next step.
  - Buttons that switch or open things are never marked: tabs, toggles (`aria-pressed`, `aria-checked`, `role="switch"`), menu and disclosure buttons (`aria-haspopup`, `aria-expanded`), menu items and row-menu items, anything in a tab list, menu or `nav`, icon-only buttons, `.icon-button`, `.text-button`, `.link-button` and anything inside `[data-no-busy]`.
  - A button that opens a dialog is not marked when the dialog then loads; the dialog shows its own skeleton, and buttons inside it are marked as usual.
  - The busy state ends when the request answers or fails, or after 30 seconds at most (the top bar too), so a request that never settles cannot leave either stuck.
  - Busy never disables a button: `Button` keeps focus while busy. A plain button the page disables itself (`disabled={busy}`) still shows the spinner at full strength, but loses focus as any disabled button does; prefer `Button` there.
- **Skeleton** (`Skeleton`, `LoadingPlaceholder` in `components/Skeleton.tsx`): grey rounded shapes on the raised panel surface with a subtle sweep, in ready-made shapes: `table` (rows of bars at varied widths; `headers` shows the table's real column labels, `headers={false}` none when it sits under a table that already has its header), `list` (rows of a round mark and two lines, for lists and small cards), `card` (a title and facts), `cards` (a grid of cards), `stats` (tiles), `overview` (tiles over a table), `detail` (a detail pane) and `dialog` (form fields); `inset` drops the frame inside a panel. It is a `role="status"` region named by its label ("Loading Webhooks…"), announced once to screen readers. Use it wherever content is still loading, never bare "Loading…" text, and never show an empty state ("No … Yet", "All Clear") before the data has arrived. While a page's code loads, the skeleton holds its space from the start (`held`: laid out, not drawn) so the footer does not move.
- **Review step** (`ReviewStep`, `ReviewDialog`, `useReview` in `components/ReviewStep.tsx`; model in `lib/review.ts`): a create, bulk or recovery form ends with a review of the target, the changes, the prerequisites, the credentials by name and scope, who is notified, the approval and what happens, before anything is applied. Core works it out on a read-only `…/review` route, never the browser. Focus moves to its heading, **Back** keeps what was entered, and its button names the action. A dialog's title and its last `.form-actions` stay in view while it scrolls.
- **List state** (`ListState`, `ReadStatus`, `knownCount` in `components/ListState.tsx`; model in `lib/liststate.ts`): every list and count is loading, empty, not configured, loaded or in error, and may be updating or out of date. A failed read shows the error with a plain **Retry** button and keeps the last good data with its time. An unknown count is "…" while loading and "Unknown" after an error, never 0. See [List states](docs/LIVE-UPDATES.md#list-states).
- **Loaded image** (`LoadedImage` in `components/LoadedImage.tsx`): a skeleton while the image loads; an icon and "Image Not Loaded" when it fails, with **Retry** beside it.

With reduced motion (the system setting or the app's Reduce motion preference) nothing moves: the bar is a still full-width line, the spinner a still ring, the skeleton still grey shapes with no sweep. Short inline waits (a select's options, a small inline panel, a header's count) may say "Loading…" in words.

The desktop app draws the first three pieces (`desktop/app/ui/components/loading.slint`, decided in `desktop/app/src/loading.rs`): every task the app spawns counts for the top bar unless it was started as background work (the live connection, its refreshes, polling, followed runs and logs), with the same 150 ms, 300 ms and 30 s timings; its `Button` takes `busy` and `busy-text`; a table still loading shows skeleton rows under its headings and a form still loading shows the `dialog` shape. It has no reduced-motion setting yet, so these always move.

### Combobox
A box that searches or suggests, in `components/Combobox.tsx`, never the browser's `<datalist>`: `SuggestInput` takes any text and suggests values, `Choice` picks one option as a select does but can be searched, and `Combobox` is what both are made of. The list is as wide as its box, at least 280px, opens upward near the bottom of the window and sits above dialogs. An option has an optional mark, a label with the match in bold, and a quieter second line; the one chosen has a cyan tick, the one the arrow keys are on the selected fill. Enter chooses, Escape closes only the list, and an empty search says so in words.

### Confirm Dialog
Never the browser's `confirm()`. `await confirmAction({ title, body, confirmLabel, danger })` (components/ConfirmDialog.tsx; `ConfirmHost` is mounted once in main.tsx) resolves true or false. It is a `role="alertdialog"` on `Modal`, labelled by its title and described by its body. The title names the thing (`Delete Rule “cpu-high”?`); the body states the consequence in one sentence, only where it is known; the confirm button names the action in Title Case (never "OK"), with the danger style when destructive. Focus starts on Cancel; Escape, Close and a backdrop click cancel; Tab is trapped; focus returns to the opener.

A destructive question also says how much it affects and where. Build its title and that line from one `Target` (`lib/target.ts`): `targetTitle("Remove", t)` gives `Remove Container “web”?` or `Remove 3 Containers?`, and `confirmAction({ target })`, or `<TargetScope target>` in a dialog of its own, gives "Affects 3 containers on edge." The confirm button repeats the verb with the object ("Delete 2 Items"), never "Confirm".

### Action Group
What can be done to one thing, in a table row, on a card or in a page header (`components/ActionGroup.tsx`): at most **two labelled buttons**, the ones people come for, then one menu for the rest.

- **Order in the menu:** routine actions, a rule, then the destructive ones in the danger colour. `RowMenu` sorts them itself, so a caller only sets `danger`. A `danger` action given as a main one still goes to the menu.
- **What is destructive:** anything that deletes, stops, kills, restores over, rolls back, revokes, or cuts off something people use. Restart and Pause are routine: they are asked about but undo themselves.
- **Never an unlabelled icon for a destructive action**, and never one directly beside a routine icon.
- **Names:** a row's or card's buttons are named after their target ("Restart web"), the menu "More actions for web". A header's buttons are not, as the header names it.
- **Menu:** `role="menu"` with `menuitem`s. Arrow keys, Home and End move; Escape and Tab close; focus is back on the menu's button before the action runs, so a dialog returns it there. An unavailable action stays focusable with its reason.
- **Toolbars** whose buttons all show put the destructive ones last in a `DangerGroup`: after a rule, labelled, in the danger style, a `role="group"` named "Destructive actions".
- Every target is at least 24px; row buttons are 36px high.

### Sticky Context
On a long page the target stays named. `ResourceHeader` with a `kind` does it by itself: once the header has scrolled away, a 44px bar at the top of the window shows where the resource is, its name and its kind (`components/StickyContext.tsx`). `context` adds a place the breadcrumbs lack, such as a guest's node. A page without a resource header passes `StickyContext` the element to watch. The bar repeats the header, so it is hidden from screen readers, holds no controls and takes no room. Names are cut with an ellipsis and keep the whole name in their title. The Files Manager keeps its server, folder and selection actions in view the same way, under the bar.

### Empty States
`Empty` (components/ui.tsx) says why nothing shows and offers the next step: `action` is the page's own create, add or connect control (same handler, same Title Case label, same permission check, as a plain button so the header keeps the one cyan primary), or **Clear Filters** when a filter or search emptied the list; `secondary` holds the page's own docs link where it has one. No action is offered to someone who may not use it. The body says in one sentence what the thing is for. Show it only after a successful empty answer: use `ListState`.

### Resource Header
Title (headline) with a kind tag beside it, an optional secondary meta line (environment, connection, data age, using relative times that stay current and show the exact time on hover), and wrapping actions at the right.

### Metric Strip
A definition list of a few measurements, each cell divided from the next by a vertical rule and the strip closed by a bottom rule. Label in detail size, value in the metric style, optional detail line. Two columns below 800px. Values that are not known are passed as "Unknown", never as zero.

### Tabs
ARIA tabs: arrow keys, Home and End move and select; only the selected tab is in the Tab order. Tabs are text on a divider baseline, 2.75rem tall; the selected tab is cyan with a 2px cyan underline; hover raises text to foreground. Optional count badge.

### Panels
12px panel on the panel surface with a 1px edge; a header row (title, optional meta and action) over a divider; body padded by `--panel-pad`.

### Facts
A definition list in an auto-filling grid (9.5rem minimum): detail-size secondary labels, data-size values that wrap anywhere. Empty values render as an em dash.

### Status Text
Icon plus words, always: good (check), warning (triangle), bad (cross), neutral (minus), unknown (question). Icons are 16px and decorative; the words carry the state. Data size, weight 550, tone colour on the whole token; neutral and unknown use secondary text.

### Attention List
The operations queue: one row per item with a cyan icon, the item and its context, and an action at the right (moving under the text below 800px). Sources that cannot be read are named ("Not checked: …"), never counted as zero.

### Flush Tables
Tables inside panels sit in a scroll container with no padding and no outer border: the panel is the frame. Raised header row, divider between rows, none after the last, cells padded by `--row-pad` and 1.25rem, top-aligned. The first column is usually a row header with a cyan row link and a secondary detail line.

### Stacked Cells
Tables fit their panel instead of scrolling sideways. Cell text wraps at spaces and hyphens; numbers, badges, buttons, times and status stay on one line; paths, IDs, image references and code break anywhere (`tables.css`). Related values share one cell rather than a narrow column each, the Volumes table being the model: the main value leads (a name, a state badge) and the others sit under it as muted detail lines (`CellStack`, `CellLine` in `components/StackedCell.tsx`). Merge what is read together: name with its kind, ID or image; state with its status and created time; driver with its subnet; owner with project and stage; lifecycle with its dates. Each detail line carries a visually hidden label ("Image: …") so screen readers say what it is; a line whose text already names itself passes an empty label. A long line wraps by default; mark it `truncate` when it is rarely read in full (a description), and it is cut to the column's width with the full value on hover and keyboard focus (`Truncated`). A merged column that held sortable values gets a `StackedSortHeader`, one sort button per value, so each still orders the table. Never drop a value to save room: move it under another, or into the row's detail or expander. Data grids (`data-grid`: logs, matrices, metric tables), code and diagrams keep one line per value and scroll in their own box. Under 600px the phone card layout still applies, with detail lines under their main value in the card. In a card a status in words wraps, and a cell sized for a column (an actions cell's `width: 1%`) takes the card's width, so neither pushes the card past the screen.

### Run Drawer
A panel below the editor: heading, state and timing, actions at the right; logs in an 8px inset on the canvas surface (mono detail size, max 18rem, wrapping). Logs pause while the operator reads and offer Resume live.

### Language Summary and Matrix
The language summary is an 8px divider-bordered inset with a wrapping facts grid. The supported-language matrix is a flush table whose row headers are language names in data style, with a list of the tests behind each runtime.

### Promotion Stages
An 8px divider-bordered list showing request, review and application as separate lines, each with its own status text. Approval is never shown as deployment, and rollback is stated as not automatic.

### Identity Layouts
Identity & Access uses a one-column detail with a "why this person has access" list, two equal columns of linked identities and memberships (one column below 1000px), separated by dividers. Role-mapping rules lay out as identifier, role and source fields; granting admin shows a warning-tone confirmation line. Simulation results sit in an 8px divider-bordered inset.

### Charts
Line charts on divider gridlines with secondary tabular axis labels; series one cyan solid, series two magenta dashed; a legend, and a disclosure with the underlying data. Run-result trends use the status colours with square keys that are also labelled.

### Code Editor
Monaco uses the Graphite themes: the editor sits on the panel surface with a slightly lifted line highlight, secondary line numbers, the cyan cursor and a translucent cyan selection, and widgets on the raised tone with edge borders. High-contrast preference switches to Monaco's own high-contrast themes.

### Backup Workspace
Backup & Recovery → Backups follows how an operator works through backups: Overview, Policies, Snapshots, Recovery, Repositories, Coverage, Core Database (styles in web/src/modules/backups/backups.css, prefix `bk-`; shared pieces in web/src/modules/backups/layout).
- **Verdict:** one status line above the metric strip, in words: failing, then needs attention, then stale copies, then unchecked integrity; it only reads "fresh and checked" when none apply. A supporting sentence beside it in secondary text.
- **Run history:** each policy's last 14 runs as small marks, oldest first, drawn by shape so colour is never the only carrier: filled succeeded, half-filled partial, crossed failed, dashed running, dotted empty slot. A status-text summary in words sits under the marks; each mark names its time and result for assistive technology.
- **Repository capacity:** a divider-separated list inside a flush panel; each repository's share of everything measured as a thin cyan meter on the raised tone, with integrity as status text and compression, snapshots and policies in detail size. Free space is never guessed for restic repositories; an unmeasured one says "Not measured".
- **Hand-over notice:** when a former built-in integration's data waits for its plugin (Proxmox Backup Server), a quiet 8px divider-bordered inset with a cyan icon, the count in words and one text-button link; it is not an alert, because nothing is wrong or lost.

### Marketplace
Integrations → Marketplace is a storefront inside Graphite.
- **Header:** the title and a wide search.
- **Page rail** (13.5rem): Discover, Installed, Updates, Catalogs, then **Core Add-Ons** under a WeManageIt Core heading, categories and trust, each with a count pill. Below 900px it becomes rows of filter chips that scroll inside themselves.
- **Spotlight:** a 12px panel. The description and the one cyan primary sit on the left; on the right, on the canvas tone, is the **Lands in** preview: a miniature of the Integrations page the plugin adds: its first tabs, then one line per tab naming what it holds, taken from the manifest. The preview never shows invented data.
- **Category shelves:** three cards each, with **See all**. Categories with a single plugin share a **More plugins** shelf, and when no category has two, Discover shows one **All plugins** grid.
- **Cards:** a two-letter monogram on a raised tile, the name as a stretched link, trust as icon plus words and the publisher, the summary, and a footer naming where the plugin lands and what it adds.
- **Review dialog:** keeps its decision (the execution's state and the install button) in a sticky footer. Permissions are a divider-separated list with status text on the right.

### Plugin pages
Installed plugins' pages reuse the resource workspace: breadcrumbs, the header with a Plugin kind tag and connection state, and tabs. Core draws every section from the manifest:
- **Tables:** flush panels, with filters and search on a divider row and row actions in the floating action menu. Toolbar actions a plugin marks `danger` come last, after Refresh, in the danger group; one without a question of its own still asks.
- **Facts:** facts panels.
- **Forms:** panels whose output shows in an 8px canvas inset with Copy and Download.
- **Setup panel:** shown until a connection test passes, with a single cyan Save and test.
- **Unknown values:** shown as a dash.

### Web views
Boards of embedded pages (web/src/webviews.css, web/src/modules/webviews).
- **Board strip:** the person's boards as text tabs on a divider baseline with page-count pills, then **New board**. Below it, the resource header names the board, with a Grid/Tabs segmented control, the one cyan **Add page** and the board menu.
- **Tiles:** 12px panels on a twelve-column grid with 2.5rem rows.
  - The header row holds a grip, the page's icon (or a two-letter monogram on a raised tile), the title over the host, and the source container's state as status text. Reload, Open in a new tab, Full screen and the action menu sit at the right; on narrow tiles the host and these icons give way.
  - A corner handle resizes the tile and shows its size while dragging. The tile being dragged fades, and the drop target takes a cyan outline.
  - One column below 800px.
- **Frames:** the page sits on white until it paints its own background. A canvas veil with a spinner shows while it loads, and after 15 seconds it offers a new tab.
- **Fallback card:** on the canvas tone, centred: an icon in a raised circle, a heading that says what happened ("grafana.example.com does not allow embedding"), the reason in Core's words, a secondary **Open in a new tab** and text buttons (**Try embedding anyway**, **Check again**). Never a blank tile.
- **Tabs layout:** one panel; page tabs with icons on a divider baseline, the selected page's status and actions at the right, and the page filling the stage.
- **Picker:** a wide dialog led by a large search field that also takes an address. Results are grouped by server: a monogram, the app with its container and image, status text, and one chip per address with its source. Addresses already on the board are ticked on the selected fill.
- **First run:** a panel with a miniature board drawn in surfaces and edges, the headline, one cyan **Create a board**, and suggestions found on the servers.

### Status
Uptime monitors (web/src/status.css, prefix `st-`; web/src/modules/status).
- **Beat bar:** a monitor's latest checks as slim marks, oldest first, drawn by shape so colour never carries state alone: filled up, crossed down, half-filled pending, dashed-outline maintenance, a dot for a slot without a check. An `img` role names the counts; each mark's title gives time, result, response time and message. 30 marks in lists, 100 on the monitor page, on the panel surface; forced-colours mode draws them in CanvasText.
- **Verdict:** one status line above the metric strip (down, then retrying, then expiring certificates, then unchecked), in words; "Everything is up" only when nothing else applies.
- **Monitor list:** a flush table with filters on a divider row (search, state, type, tag) and a raised bulk-action row while monitors are selected. Groups list their members beneath them, indented 1.5rem per level. Tags are raised chips with a small square of the tag's own colour as a key, never coloured text.
- **Monitor page:** the resource workspace: breadcrumbs, the type as kind tag, a meta line with target, interval and last check; a metric strip of state, uptime over three ranges, average response and certificate; Overview, Events and Settings tabs. The response chart's range is a compact segmented control (1h to 1y) in the panel header.
- **Public status pages:** a calm, centred column in the same charcoal and light tokens (`internal/modules/uptime/statuspage/base.css`, classes `st-` and data-state documented at its top): the title and description, a verdict banner with an icon and words, incidents as panels whose state is a chip and whose timeline is a quiet list, then groups as panels of monitors, each with its state in words, a 90-day strip and the recent-check bar drawn by shape. No script, no web fonts; one column at 320 px.
- **Editor:** the sectioned editor (What to check, Settings, Timing, Request, Organize), with the type picker grouped by where the check reaches. WeManageIt resources are chosen in dependent selects (server, then container), never typed. Stored secrets show as a placeholder with a separate "Remove the stored value" check.

## Do's and Don'ts

### Do:
- **Do** keep one cyan primary per view.
- **Do** write status as icon plus text, and give "partial" the warning tone everywhere.
- **Do** write "Unknown" for values that are not known, in metrics, facts and sizes.
- **Do** keep integrity checked, fresh and restore tested as separate states for every backup copy; integrity checked is never presented as a proven restore.
- **Do** count an unreachable engine or unreadable source as attention: the queue never reads clear while an engine is unreachable.
- **Do** give detail pages breadcrumbs and keep the list mounted underneath.
- **Do** put tables inside panels in a flush scroll container.
- **Do** use `divider` between content and `control-edge` on anything operable.
- **Do** retain all existing permissions, operations, forms, empty/error states and responsive tables.

### Don't:
- **Don't** show unknown or unreadable values as 0.
- **Don't** convey state by colour alone, or with a coloured rail or bar.
- **Don't** add a border inside a panel around a table; the panel is the frame.
- **Don't** style row headers as uppercase, tracked column labels.
- **Don't** add glow, glass, gradients, or shadows beyond the floating menu.
- **Don't** set the product's name in a pixel font, or redraw, recolour or stretch the logo; use `Brand`.
- **Don't** show mocked or concept data as live data, and don't style a mocked step result as a success.
- **Don't** connect a terminal from viewing a page alone.
