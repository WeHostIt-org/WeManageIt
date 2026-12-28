# Quick Access

Quick Access keeps the pages and items you use most one click away. Star a page, a Stack, a container or a Server, and it appears in the **Quick Access** menu in the header on every page, grouped by workspace, together with the pages you opened most recently.

Your favourites are saved to your account, so they follow you to every browser. They are a shortcut, not a permission: a star never lets you open a page you could not open before.

## Star a page

Every workspace page has a star beside its title.

- Select the outline star to add the page. The star fills in.
- Select the filled star to remove it again.

The star is a toggle button. Screen readers read its action, for example **Add Servers to Quick Access**, and whether it is pressed, and announce the change when you use it. Whether a page is starred is shown by the shape of the star (filled or outline), not only by its colour.

Settings and plugin pages have no star. To keep one item, star the item itself; to keep a query or a filtered list, pin the view.

## Star one item

These items have a star of their own, beside their name in their list and on their own page:

| Item | Where its star is | What the favourite opens |
|---|---|---|
| Compose Stack | Its row in **Compose Stacks**, beside its name once it is open there, and its page | Its page |
| Container | Its row in **Containers**, and its page | Its page |
| Server | Its card or row in **Environments** and **Servers**, and its page | Its page |
| SSH server | Its row under **Servers**, and its page | Its files |
| Website | Its row in **Sites** | Its content |
| Kubernetes workload | Its page | Its page |

The favourite has the item's name and shows with its page's icon under the item's workspace. It opens the item's first tab; to keep another tab, such as a container's logs, open that tab and pin the view. A container is kept by its name, so its star stays when the container is made again under the same name. The favourite of an item that was removed stays until you remove it, and its page says that the item cannot be found.

Pods have no star, because each is replaced by one with another name; pin the view while you need it. A Kubernetes cluster has no address of its own yet, so it has no star either.

## Pin a view

A pinned view keeps one particular view of a page: an Explore query, a saved dashboard, one container's logs or a filtered list. It appears in Quick Access like a favourite page, marked with a pin.

1. Open the view, for example run a query in Explore.
2. Select the pin button beside the page title (**Pin This View**).
3. Check the suggested **Label**, for example **Explore: Core Latency** or the server's name, and change it if you like.
4. Select **Pin View**.

The pin fills in once the view is pinned. Select the filled pin to remove the view from Quick Access again. Screen readers read **Pin This View** or **Remove This View from Quick Access**, and whether it is pressed.

A pinned view is the link you already have: WeManageIt keeps the address of the view as it was when you pinned it, and nothing else. Opening it later opens that address, so the view shows the data as it is then. Pinning never gives access: if you can no longer open the page, the pinned view shows as **Unavailable**.

### Pages you can pin

Pin This View shows only on pages that keep what they show in their address, and only once there is a particular view to keep:

| Page | What is pinned |
|---|---|
| Explore | The queries, data source, time range and split, once a query has text |
| Profiles | The chosen profile and its settings |
| Alert Rules | One open alert rule |
| Dashboards | One saved dashboard, with its variables |
| Environments, Compose Stacks, Containers, Servers (SSH), Kubernetes | One server, stack, container, SSH server or workload on a tab other than its first (its star keeps that one), or a pod |
| Inventory | One asset |
| Monitors, Status Pages, Incidents, Runbooks | One monitor, status page, incident or Runbook |
| Compose Stacks, Executions | The list with your filters, or the execution and log line you chose |

Other pages show only the star, because they keep what they show inside the page rather than in its address (for example the filters of the Inventory and Containers lists), or open an item once from a link and then drop it (Flows, Apps and Scripts), or have their own way to keep a view (Search has **Saved Searches**).

## The Quick Access menu

Select **Quick Access** in the header (the star button; on smaller screens only the icon shows), or in the **Help** menu. The menu lists:

- **Your favourites**, grouped by workspace in the order the workspace menu uses, and within each workspace in your own order. A workspace with no favourites is left out. Pinned views are listed with their page's favourites and marked with a pin; screen readers read **Pinned View** before the name. A starred Stack, container or Server is listed under Infrastructure, as a favourite.
- **Recent**: the pages and resources you opened last in this browser, the same list as **Continue Working** on the Overview. It shows five by default.

Type in the search box to filter both lists by name, page or workspace.

Each favourite has these actions:

| Action | What it does |
|---|---|
| Open | Select the name. It is a link, so you can also open it in a new tab. |
| Rename | Gives the favourite your own name. The page's title is shown under it. Save an empty name to go back to the page's title. |
| Move Up, Move Down | Moves the favourite within its workspace. You can also drag it by its grip. |
| Remove | Takes it out of Quick Access. The page itself is untouched, and you can star it again at any time. |

### Keyboard

- **Tab** moves through the search box, the favourites and their actions. Focus stays inside the menu while it is open.
- **Escape** closes the menu and returns focus to the **Quick Access** button. While you are renaming, **Escape** cancels the rename instead.
- **Enter** in the rename box saves the name.
- **Move Up** and **Move Down** keep focus on the same favourite after it moves, and the new position is announced.

On a phone the menu fills the screen, and it works from 320 pixels wide.

## Favourites in the sidebar

Each workspace's sidebar starts with a **Favourites** block: your favourites in that workspace, in your own order, above the usual page list. Only that workspace's favourites show there, and the block is left out when the workspace has none. A favourite page also stays in its usual place in the page list, so the list never shifts when you star something.

- **Collapsed sidebar:** the block shows as icons, with a line under it before the page icons. Each icon's name shows as a tooltip and is its accessible name, for example **Servers, Favourite**.
- **Phone:** the block sits at the top of the navigation drawer.
- Pinned views show with a pin icon, and their accessible name says **Pinned View**.
- The favourite you are on is marked as the current page, as in the page list. When a pinned view of the page is open, the pinned view is marked instead.

To rename a favourite, point at it and choose the pencil (**Rename**), type your own name and press **Enter**. **Escape** leaves it as it was, and an empty name goes back to the page's title. To reorder favourites, use the Quick Access menu; the block follows the same order.

## Favourites in search

Press **Ctrl+K** (or **/**) to open search. Your favourites come first, under **Favourites**, each marked with a filled star, ahead of every other result. With nothing typed, all of them are listed; as you type, the ones whose name, page or workspace matches. A starred page is not listed a second time under **Pages and Settings**. Favourites also come first when you search pages only (start with **#**).

### Unavailable favourites

A favourite shows **Unavailable** (in words, and dimmed) when its page no longer exists, when you can no longer open it (your role changed, or the edition does not include it), or when its link is not one the app opens. This is the same in the menu and in the sidebar block, where the icon also carries a small cross; each offers **Remove**. Unavailable favourites are never removed for you. Remove them yourself when you no longer need them. Search leaves them out, since they cannot be opened.

## Changes in other tabs

Quick Access follows your account. When you star a page, rename or reorder favourites in another tab, another browser or the command line, the open app updates its menu, stars and sidebar block within a moment, through the same live updates the rest of the app uses (see [Live updates](LIVE-UPDATES.md)). If live updates cannot connect, it checks again every 15 seconds while the tab is visible.

## Quick Access and sections

[Sections](SECTIONS.md) decide which workspaces and pages you see. Quick Access follows one rule:

- **Your own hiding never hides a favourite.** If you starred a page and later hide its section, the favourite stays in the Quick Access menu, the sidebar's Favourites block and search, so you can still reach it in one click. The page itself still leaves the page list.
- **An administrator's Always Hidden always wins.** A favourite in a section your administrator set to **Always Hidden** for you does not show in any of them. It is kept, not deleted, and comes back if the administrator changes the setting.

The menu, the sidebar block and search use one shared rule for this, so they always agree.

## Limits

You can keep up to 100 favourites. An administrator can change this for everyone under **Settings → General → Workspace → Quick Access Limit** (from 10 to 1000). When you reach the limit, the star says so and nothing is added until you remove a favourite.

Names are up to 80 characters on one line. Names and links must not contain API keys, tokens, passwords or other secrets; WeManageIt refuses them.

## For administrators

- **Quick Access Limit** is in **Settings → General → Workspace**, and in instance configuration as `general.quickAccessLimit` (see [Configuration as code](CONFIGURATION.md)). 0 or no value means 100.
- Favourites are personal preferences, like sections, so adding, renaming or removing one is not written to the audit trail. Changing the limit is, with the other workspace settings.
- An administrator cannot read or change another person's favourites.

### Default favourites

Administrators can start people with favourites. Open **Security & Access → Identity & Access → Sections**; **Default Favourites** is under the section settings.

1. Under **Applies To**, choose **Everyone (Instance Default)**, a group or one person, as for sections. The list shows the defaults already set for them.
2. Choose a **Page**. To give a pinned view instead, paste its **Link**: the part of the address from `#`, for example `#observe/explore?…`. It must be a link inside WeManageIt.
3. Optionally give it a **Label**.
4. Select **Add Default**.

How defaults reach people:

- Each person receives each default **once**, the next time they open WeManageIt (or their Quick Access is read). It is added at the end of its workspace in their Quick Access.
- A person can rename, move or remove a default like any favourite. **A default they removed is never added again**, even if you change other defaults.
- If they already have that page or view, nothing is added twice.
- If they are at their Quick Access limit, the default waits until they have room.
- Everyone's defaults come first, then their groups', then their own.
- Removing a default (the cross in its row) stops it reaching anyone new. People who already received it keep it.
- Up to 50 defaults per target. Defaults never give access: a default for a page someone cannot open shows as **Unavailable** for them, and one in a section that is **Always Hidden** for them does not show.

Adding and removing defaults is written to the audit trail as `settings.quick-access-defaults`, with the default and who it applies to.

## API

Every route works only on the signed-in person's own favourites; there is no way to name another person. API keys work too.

| Method and path | What it does |
|---|---|
| `GET /api/me/quick-access` | Your favourites, `limit` and `recent`. Also in `GET /api/me` as `quickAccess`. |
| `PUT /api/me/quick-access` | Replaces the whole list in the order given (a reorder), and sets `recent` (0 to 20). Entries named by `id` keep their creation time; entries left out are removed. |
| `POST /api/me/quick-access/items` | Adds a favourite at the end of its workspace. |
| `PUT /api/me/quick-access/items/{id}` | Renames it: `{"label": "…"}`. |
| `DELETE /api/me/quick-access/items/{id}` | Removes it. |
| `POST /api/me/quick-access/items/{id}/move` | Moves it to `position` (from 0) within its workspace. |

Every route answers with the whole list. Reading the list (or `GET /api/me`) first adds any [default favourites](#default-favourites) you have not received yet.

Administrators manage default favourites with these routes, each answering with every default:

| Method and path | What it does |
|---|---|
| `GET /api/quick-access/defaults` | Every default, with `scope` (`instance`, `group` or `user`), `scopeId`, `scopeName`, and the entry: `kind`, `pageKey`, `href`, `label`, `position`. |
| `POST /api/quick-access/defaults` | Adds one: `scope`, `scopeId` for a group or person, and an entry as for `POST /api/me/quick-access/items`. 404 for a group or person that does not exist, 409 when they already have it or have 50. |
| `DELETE /api/quick-access/defaults/{id}` | Removes it. People who received it keep it. |

A favourite has:

- `id`
- `kind`: `page`, or `view` for a pinned view or a starred item, which is the view with that item's link (for a Stack, `#stack/{id}/overview`). A view's `pageKey` is the page it belongs to (for one server, `infrastructure/environments`), so it is grouped with that workspace.
- `pageKey`: the page's section, `workspace/page`, for example `observe/alert-rules`. It is the same key [Sections](SECTIONS.md) use, so a favourite follows its page when the page is renamed.
- `href`: for a view only, a link inside WeManageIt. It must start with `#` or `/`. Absolute URLs, `//host` links, `javascript:` and other schemes, spaces, backslashes and query parameters named like secrets (`token`, `password`, `api_key` and similar) are refused.
- `label`: your own name, empty for the page's title
- `position`: its place within its workspace, from 0
- `hiddenByAdmin`: true when an administrator set its page or workspace to Always Hidden for you
- `createdAt`

Errors: 400 for an invalid entry (an unknown workspace, a key that is not `workspace/page`, a bad link or label), 404 for an entry that is not yours, and 409 when it is already in Quick Access or you have reached the limit.

The full contract is in the [API reference](API.md) (`docs/openapi.json`).

## Command line

```sh
wmi quick-access list                           # --json for JSON
wmi quick-access add observe/alert-rules --label "Rules"
wmi quick-access move observe/alert-rules 0     # position within its workspace, from 0
wmi quick-access remove observe/alert-rules     # or the entry's id
wmi quick-access add --view "#observe/explore?q=up" --page observe/explore --label "Up"

# Administrators: default favourites
wmi quick-access defaults list
wmi quick-access defaults add infrastructure/servers                 # for everyone
wmi quick-access defaults add incidents/on-call --group <group-id>   # for a group
wmi quick-access defaults add observe/explore --view "#observe/explore?q=up" --label "Up" --user <person-id>
wmi quick-access defaults remove <id>
```

`wmi qa` is short for `wmi quick-access`. See [Command-line client](CLI.md).

## Desktop app

The desktop app does not show Quick Access yet. Your favourites are kept on your account, so they will appear there once it does; pages the desktop opens from the web app show the stars and Pin This View as in the browser.
