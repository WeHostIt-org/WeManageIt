# Start page

**Overview → Start** opens the apps and links you use every day, with the state of each. Administrators keep pages for everyone, for groups or for people; everyone can also keep pages of their own.

## Pages

A page has groups of tiles, and widgets above them. When you have more than one page, choose one from the tabs; the browser remembers it.

- **Shared pages** are made and changed by administrators. **Applies To** says who sees each: everyone, or chosen groups and people. Administrators see all of them.
- **Your own pages** (up to 10) are seen by you alone, not by administrators. Administrators can stop people from making them in **More → Start Page Settings**; pages that are there stay.

Select **New Page** to make one. **Page Settings** changes its name, who it applies to, its density and its widgets.

Seeing a page gives nobody more rights. The state of a tile, installed apps and widgets are read with the rights of whoever looks, so two people can see different things on the same page.

## Tiles

Select **Edit Page**, then:

- **Find Apps** lists what WeManageIt already knows an address of: installed apps, web interfaces of containers and proxy routes, web views and monitors, as far as you may see them.
- **Add Link** adds any other address. It is an `http` or `https` address without a user name or password, or a page of WeManageIt such as `#Monitors`.

Drag a tile to move it, or use **Move Earlier**, **Move Later** and **Move To** in its menu. Groups move with **Move Up** and **Move Down**. Nothing changes for others until you select **Save**. When someone else saved the page first, yours is refused so that their changes are not lost.

Turn on **Add installed apps by themselves** to show every app from the [App catalog](APP-CATALOG.md) that has a tile and is not on the page yet.

A web address opens in a new tab and carries a mark that says so. The page it opens does not learn where it was opened from.

### Icons

A tile shows a built-in icon, an image, or the first letter of its title. **Get From Site** has Core fetch the site's own icon. That uses the same guard as [web views](WEB-VIEWS.md): addresses of this server and of cloud metadata are refused, and what the embed policy does not allow. It is for people who can change the page, up to 30 times a minute together with the checks of web views. You can also upload an image.

Icons are PNG, JPEG, GIF, WebP or ICO images of at most 32 KiB, and are kept with the page. SVG is refused because it can carry scripts. A browser never fetches an icon from the site itself.

### States

A tile shows the state of a [monitor](STATUS.md): **Up**, **Checking Again**, **Down**, **Maintenance** or **Not Known**. Choose the monitor under **State From**; with **Automatic**, a monitor that checks the same address is used. A tile without a monitor shows no state. States are read again every 10 seconds.

## Widgets

| Widget | Shows |
| --- | --- |
| Announcement | A text of yours |
| Services | How many monitors are up, and which are not |
| Open Alerts | Alerts that are open now |
| Upcoming Changes | Change freezes and planned changes of the next 7 days |
| Server Load | Processor, memory and disk of the four servers nearest to their limits, with the thresholds set in Monitoring |
| Calendar | This month, with planned changes and change freezes on their days, and what comes next. Days are in your own time zone |
| Backups | Policies whose last backup did not succeed |
| What's New | What changed in the version you run, and a link to the release notes |

A widget someone may not read says **Not available to you here**.

## Search

**Search** on the page filters its tiles. The global search (Ctrl+K) finds tiles of all your pages under **Start Page**.

## After You Sign In

WeManageIt opens on Overview. An administrator can make the Start page the first page instead: **More → Start Page Settings → After Signing In, Open**. Each person can choose for themselves in **Dashboard → Manage Dashboards → After You Sign In**, and their choice wins.

## Wall links

A wall link shows a shared page on a screen where nobody signs in. Administrators make one with **More → Wall Links** on the page: name the screen and choose 1 to 90 days. The link is shown once.

- It only reads. The link opens that page and nothing else, and the page is read again every 5 seconds.
- It shows what the administrator who made it may see. When that person is no longer an active administrator, the link stops working.
- Tiles show their name and state but not their address, unless you select **Include the tiles' addresses**.
- **Remove Link** stops every screen that uses the link at its next reading.

Anyone who has the link can open the page. Treat it like a key, and make one for each screen. The link never appears in WeManageIt's own request log, other sites cannot put the page in a frame, and an address that tries wrong links is stopped for a minute.

## Checking links

**More → Check Links** has Core open every address on the page and lists those that do not answer, or that answer 404, 410 or a server error. A sign-in page counts as an answer. Addresses the web view guard refuses are not checked. It is for administrators.

## Export and import

**More → Export** downloads the page as YAML, without who it applies to. **More → Import Page** adds a page from such a file. A shared page that was imported applies to nobody until you choose who sees it.

```yaml
schemaVersion: 1
name: Team
density: comfortable
groups:
  - name: Office
    tiles:
      - title: Wiki
        url: https://wiki.example.com
        icon: book
widgets:
  - kind: announcement
    text: Backups move on Friday.
```

Unknown fields, YAML anchors and aliases are refused.

## Tenants

A tenant has one page of links and announcements, on its **Overview**. Tenant Owners and Tenant Admins change it with **Edit Links**; every member sees it. It has no monitors, no found apps and no wall links, because those belong to the platform. See [Tenants](TENANTS.md).

## Command line and API

`wmi start` lists, shows, exports, imports and checks pages, and makes and removes wall links ([CLI](CLI.md)). The [API](API.md) is under `/api/start`, and `/api/tenant/start` for a tenant's page. Every change is in the audit trail as `start.*`.

The Start page is part of the full WeManageIt and of WeMonitorIt. WeMonitorIt has no app catalog and no web views, so there it finds monitors only, and icons are chosen or uploaded.
