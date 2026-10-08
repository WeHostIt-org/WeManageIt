# Resource organization

WeManageIt helps you find and describe what you run as a workspace grows. It gives you:

- tags, descriptions and quick links on every resource;
- one search across the workspace;
- lists filtered, sorted and paged on the server;
- a status summary on the dashboard;
- dark and high-contrast themes.

## Resources, tags, descriptions and quick links

**Resources** lists everything in the workspace:

- environments and servers;
- Compose stacks;
- Git repositories, Resource Syncs and GitOps automations;
- Procedures, Actions and schedules;
- registries and Git webhooks.

Filter by text, kind or tag, and sort by name, kind or location. Each resource can carry three kinds of details:

- **Tags** (up to 20, 40 characters each): environment tags are the environment's own tags, which servers, onboarding keys and Procedure targets already use. Other kinds keep their own.
- **Description** (up to 500 characters): Procedures and Actions keep the description you edit with them.
- **Quick links** (up to 10 `http` or `https` addresses with titles): runbooks, dashboards or tickets. They open in a new tab with `noopener noreferrer`.

Details show on the Resources page and beside environments, Git repositories, Procedures and the selected Compose stack. Administrators edit them from any of those places; other roles see environments only and cannot edit. Details are removed when their resource is deleted.

## Search

The search box in the top bar (press `/` or Ctrl+K) finds:

- **pages** by name;
- **resources** by name, location, description, tag or link;
- **stack services** by service name or image (administrators). Choosing one opens the stack with its list filtered to that service;
- **containers** by name or image across Docker environments. Choosing one opens **Containers** for its environment, filtered to it. Each environment gets four seconds; slower ones are named under the results.

Results show up to 20 per kind. Use the arrow keys and Enter, or click.

**Compose stacks** also has its own search across stack names, environments and service names and images, with matching services shown under each stack.

## Large installations

Lists that can grow large are filtered, sorted and paged by Core rather than the browser:

- **Containers**: 50 per page, with sortable name, state and created columns; search and the state filter (with counts per state) run on the server too.
- **Resources**: 25 per page.
- **Activity**: 200 entries at a time, with **Load older activity**.
- **Executions**: already paged.

## Dashboard status

The overview shows status cards; each opens the page where the issue can be handled:

| Card | Shows | Who sees it |
|---|---|---|
| Servers | Online out of active, with offline and asleep counts | Everyone |
| Alerts | Open monitoring alerts, critical first | Everyone |
| Executions · 24h | Failed and succeeded in the last 24 hours, plus running and queued | Administrators |
| GitOps automation | Automations failing, or waiting for a change window | Administrators |
| Schedules | Enabled schedules and failed or blocked runs in 24 hours | Administrators |
| Certificates | Server certificates expiring within 14 days | Administrators |

Cards follow the workspace refresh interval.

## Themes

**Settings → Appearance** chooses the theme (System, Light or Dark) and contrast (System, Standard or High) for this browser. The moon and sun button in the top bar switches between light and dark. **System** follows `prefers-color-scheme` and `prefers-contrast`.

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

## API

- `GET /api/resources`: the catalog.
  - Query parameters: `q`, `kind`, `tag`, `sort` (`name`, `kind` or `context`), `order`, `limit` (1–500) and `offset`.
  - Returns `items`, `total`, `kinds` (counts per kind) and `tags` (every tag in use).
- `PUT /api/resources/{kind}/{id}` (administrators): replaces the `description`, `tags` and `links`.
- `GET /api/search?q=` (2–100 characters): returns `results`, `truncated` and `unreachable`.
- `GET /api/summary`: the dashboard counts. Administrator-only groups are left out for other roles.
- `GET /api/environments/{id}/containers/page`:
  - Query parameters: `q`, `state`, `sort` (`name`, `image`, `state` or `created`), `order`, `limit` (1–200) and `offset`.
  - Returns `items`, `total` and `states`.
  - The unpaged `GET /api/environments/{id}/containers` is unchanged.
- `GET /api/audit?before=<id>`: continues activity history.
- `GET /api/stacks`: each stack now includes the `services` it declares.

The new operations are also available in `wmi call` and the Actions client, for example `wmi call searchTheWorkspace -q q=redis`. See the [OpenAPI contract](openapi.json).

## Not included

- Environment groups (WMI-0317) and fleet-wide tag policies.
- Per-user saved searches or server-stored appearance preferences; appearance is saved per browser.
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
