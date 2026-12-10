# Quick Access

Quick Access keeps the pages you use most one click away. Star a page, and it appears in the **Quick Access** menu in the header on every page, grouped by workspace, together with the pages you opened most recently.

Your favourites are saved to your account, so they follow you to every browser. They are a shortcut, not a permission: a star never lets you open a page you could not open before.

## Star a page

Every workspace page has a star beside its title.

- Select the outline star to add the page. The star fills in.
- Select the filled star to remove it again.

The star is a toggle button. Screen readers read its action, for example **Add Servers to Quick Access**, and whether it is pressed, and announce the change when you use it. Whether a page is starred is shown by the shape of the star (filled or outline), not only by its colour.

Settings, plugin pages and resource pages (one server, one container) have no star yet. Pinning a single view, such as an Explore query or one server, is planned.

## The Quick Access menu

Select **Quick Access** in the header (the star button; on smaller screens only the icon shows). The menu lists:

- **Your favourites**, grouped by workspace in the order the workspace menu uses, and within each workspace in your own order. A workspace with no favourites is left out.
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
- The favourite you are on is marked as the current page, as in the page list.

To reorder or rename favourites, use the Quick Access menu; the block follows the same order.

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

You can keep up to 100 favourites. An administrator can change this for everyone under **Settings → Workspace → Quick Access Limit** (from 10 to 1000). When you reach the limit, the star says so and nothing is added until you remove a favourite.

Names are up to 80 characters on one line. Names and links must not contain API keys, tokens, passwords or other secrets; WeManageIt refuses them.

## For administrators

- **Quick Access Limit** is in **Settings → Workspace**, and in instance configuration as `general.quickAccessLimit` (see [Configuration as code](CONFIGURATION.md)). 0 or no value means 100.
- Favourites are personal preferences, like sections, so adding, renaming or removing one is not written to the audit trail. Changing the limit is, with the other workspace settings.
- An administrator cannot read or change another person's favourites.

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

Every route answers with the whole list.

A favourite has:

- `id`
- `kind`: `page`, or `view` for a pinned view (planned in the web app; the API accepts it already)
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
```

`wmi qa` is short for `wmi quick-access`. See [Command-line client](CLI.md).
