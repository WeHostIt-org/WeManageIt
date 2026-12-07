# Resource organization

WeManageIt helps you find and describe what you run as a workspace grows. It gives you:

- tags, descriptions and quick links on every resource;
- one search across the workspace;
- lists filtered, sorted and paged on the server;
- a status summary on the Overview;
- dark and high-contrast themes.

## Tags, descriptions and quick links

The **Resources** page was replaced by **Infrastructure → Inventory**, which lists every asset WeManageIt knows with its tags, owner, stage and health; the old `#Resources` link opens it. Inventory filters by text (tags included), kind, health, owner, project, stage and criticality, and adds tags to several assets at once. See [Inventory and service map](INVENTORY.md).

Each resource can carry three kinds of details:

- **Tags** (up to 20, 40 characters each): environment tags are the environment's own tags, which servers, onboarding keys and Procedure targets already use. Other kinds keep their own.
- **Description** (up to 500 characters): Procedures and Actions keep the description you edit with them.
- **Quick links** (up to 10 `http` or `https` addresses with titles): runbooks, dashboards or tickets. They open in a new tab with `noopener noreferrer`.

Details show in Inventory and beside environments, Compose stacks, Git repositories, Procedures, image builds, Build runners, checkouts and automation workspace items. Administrators edit them from those pages; other roles cannot edit. Inventory and these pages read and write the same details, which are removed when their resource is deleted.

## Search

The search box in the top bar (press `/` or Ctrl+K) searches everything WeManageIt knows and runs commands; Ctrl+Enter opens the full **Overview → Search** page. It has its own guide: [Search](SEARCH.md).

Until Core's search index has been built, the box falls back to the catalog search: pages by name; resources by name, location, description, tag or link; stack services by service name or image (administrators); and containers by name or image across Docker environments, each environment getting four seconds.

**Compose stacks** also has its own search across stack names, environments and service names and images, with matching services shown under each stack.

## Large installations

Lists that can grow large are filtered, sorted and paged by Core rather than the browser:

- **Containers**: 50 per page, with sortable name, state and created columns; search and the state filter (with counts per state) run on the server too.
- **Inventory**: 50 per page.
- **Activity**: 200 entries at a time, with **Load older activity**.
- **Executions**: already paged.

## Overview status

**Overview** (the Operations Overview) starts with a strip of counts:

| Cell | Shows |
|---|---|
| Environments | How many, with connected, unreachable and still-checking counts |
| Workloads | Containers on the engines that answered, running and stopped |
| Backups | Backup policies and how many need attention (when backup policies are in use; otherwise **Servers**, with offline counts) |
| Needs attention | Open items, with critical, unreachable and approvals awaiting your answer |

Below it, **Needs Attention** lists the items, critical first and then newest (approvals, vulnerabilities, failed executions, expiring certificates and the like), each opening the page where it can be handled. Administrator-only sources are left out for other roles. The page follows the workspace refresh interval; **Refresh** reloads it. **Infrastructure → Overview** is a separate, live view of Servers' usage (see [Monitoring](MONITORING.md)).

## Themes

**Accessibility** in the header (see [Help and accessibility](ACCESSIBILITY.md)), or **Appearance & Reading** in Settings and the account menu, chooses the theme (System, Light or Dark) and contrast (Device, Standard or High) for this browser, with text size and spacing. **Use Dark Theme** or **Use Light Theme** in the account menu switches between light and dark. **System** and **Device** follow `prefers-color-scheme` and `prefers-contrast`.

The chosen theme, contrast, text size and density apply before the page first draws, so it no longer opens briefly in the wrong theme. The browser's own bar (and an installed app's title bar) takes the chosen theme's background colour from that first draw too, not the operating system's.

The themes are generated rather than hand-written:

- **How they are generated:** `styles.css` names every colour by its role and light value, such as `var(--text-243633)`. `npm run themes` (`web/scripts/themes.mjs`) derives the dark, high-contrast and high-contrast dark value of each colour in OKLCH and writes `src/theme.css`:
  - text is lightened for dark surfaces;
  - light surfaces become dark, with raised cards lighter than the page;
  - borders are strengthened in high contrast;
  - the sidebar keeps light text.
- **How they are checked:** the script checks WCAG contrast for body, muted, accent, button and sidebar text in every theme. It requires at least 4.5:1, or 3:1 for muted text in the standard themes, and 7:1 in high contrast.
- **How the build enforces it:** `npm run build` fails when a raw colour is added to `styles.css`, when `theme.css` is stale, or when a contrast pair fails.
- **Elsewhere in the app:**
  - monitoring charts switch to their dark palette steps, validated on the dark card surface;
  - the Actions editor uses the matching Monaco theme;
  - high contrast also outlines badges and tags and thickens focus rings.

## Keyboard and screen readers

- **Skip To Content** is the first thing Tab reaches on every page. It appears while focused; Enter moves focus to the page, past the sidebar and top bar.
- On a narrow screen the menu button opens the sidebar and puts focus on its first item. The page behind it is dimmed and cannot be reached until it closes: **Tab** and **Shift+Tab** go round the sidebar's own items. **Escape**, or a click on the dimmed page, closes it and returns focus to the menu button.
- Rows of tabs take one Tab stop: the arrow keys, **Home** and **End** move between tabs and select them.
- A table that can scroll sideways takes a Tab stop of its own, named after the table or its section, so the arrow keys scroll it.
- A field that must be filled in says **Required** beside its label (fields whose label already says "optional" or "required" do not repeat it).
- Status colours are never the only signal: inbox items say **Critical** or **Warning**, run states are named for screen readers, and a warning, blocked or success notice starts with its own icon.
- The window title names the open page, then the instance, so browser tabs and history are told apart.
- A link to an address that names no page shows **Page Not Found** inside the usual sidebar and top bar, with the address it was given in the sentence (a very long one shortened, the whole address in its tooltip), **Go To Overview** (or **Go To Dashboard** when your dashboard is your start page) and **Search**; the window title reads "Page Not Found".
- **Minimal** motion, chosen under **Accessibility** in the header (or asked for by the device), also stops smooth scrolling, spinner animation and the sweep over loading placeholders.
- Before a delete, remove or other action that needs a second thought, the app asks in its own dialog: its title names the thing, the confirm button names the action (**Delete Rule**, **Remove Group**), and focus starts on **Cancel**. **Escape**, **Cancel**, **Close** or a click outside the dialog cancels; Tab stays inside the dialog, and focus returns to the button you pressed.
- A list or table still loading is a status named **Loading**, with grey placeholder rows under the real column headings.

## API

- `GET /api/resources`: the catalog (still served; Inventory uses `/api/inventory/…`, see [Inventory](INVENTORY.md#api)).
  - Query parameters: `q`, `kind`, `tag`, `sort` (`name`, `kind` or `context`), `order`, `limit` (1–500) and `offset`.
  - Returns `items`, `total`, `kinds` (counts per kind) and `tags` (every tag in use).
- `PUT /api/resources/{kind}/{id}` (administrators): replaces the `description`, `tags` and `links`.
- `GET /api/search?q=` (1–200 characters): the palette's grouped results and commands from the search index (see [Search](SEARCH.md)). While the index is empty, queries of 2–100 characters get the catalog search's `results`, `truncated` and `unreachable`.
- `GET /api/summary`: the dashboard counts. Administrator-only groups are left out for other roles.
- `GET /api/environments/{id}/containers/page`:
  - Query parameters: `q`, `state`, `sort` (`name`, `image`, `state` or `created`), `order`, `limit` (1–200) and `offset`.
  - Returns `items`, `total` and `states`.
  - The unpaged `GET /api/environments/{id}/containers` is unchanged.
- `GET /api/audit?before=<id>`: continues activity history.
- `GET /api/stacks`: each stack now includes the `services` it declares.

The new operations are also available in `wmi call` and the Actions client, for example `wmi call searchWorkspace -q q=redis`. See the [OpenAPI contract](openapi.json).

## Not included

- Fleet-wide tag policies. Environment groups are in [Fleets](FLEETS.md), and saved searches in [Search](SEARCH.md#saved-searches).
- Server-stored appearance preferences; appearance is saved per browser.
- Paging for images, Git repositories and other lists that stay small in practice.

## Verification

- `internal/server` `TestResourceOrganization` covers:
  - details: validation (links, tag and description limits), role checks, unknown kinds and IDs, environment tags written to the environment, and details removed with deleted resources;
  - the catalog: paging, sorting, tag, text and kind filters, literal `%`, viewer visibility and kind counts;
  - search: stack services, containers, tag matches and viewer limits;
  - containers: paging, sorting and filters;
  - the summary for viewers and administrators, and activity paging.
- `web/tests/resources.mjs` (`npm run test:resources`) covers:
  - search (services, containers, pages and tags) and stack service search;
  - 60 containers paged and sorted, and details on stacks and environments with the catalog filters;
  - dark and high-contrast themes from Settings, the top bar and the system scheme;
  - viewer limits and the 390px layout.
- `npm run build` runs the theme contrast check.

Live acceptance (`RO-LIVE`) still requires:

- large real installations with many engines and slow agents;
- review with screen readers and Windows high-contrast mode.
