# Web views

**Web Views** is a workspace area for the web pages you keep open next to WeManageIt: Grafana, a router, Uptime Kuma, a NAS, or the admin page of an app in one of your containers. You arrange them on **boards**, as a grid of tiles or as tabs. Pages come from two places:

- **Any address**, pasted or typed (`grafana.lan:3000` becomes `https://grafana.lan:3000/`; IP addresses and single names get `http://`).
- **Web interfaces found on your servers**, from the containers you can see (below).

Choose **Web Views** in the [workspace switcher](WORKSPACE-SWITCHER.md). It has three pages: **Boards**, **Web Apps** and, for administrators, **Embed Policy**.

## Boards

Each board belongs to the person who made it. Nobody else sees it, administrators included. You can keep up to 50 boards of up to 48 pages each. Boards remember their layout and save every change at once. Two windows changing the same board don't overwrite each other: the second save is refused and the board reloads.

- **New Board**, **Rename Board…**, **Move Board Earlier** or **Later** and **Delete Board…** are in the board strip and the board's **⋯** menu. Deleting a board removes its pages from WeManageIt; the pages and containers themselves are not touched.
- **Grid** places tiles on twelve columns.
  - Drag a tile by its grip to move it, or focus the grip and use the arrow keys, Home and End.
  - Drag the corner handle to resize it in columns and rows, or focus the handle and use the arrow keys.
  - The tile menu can also make a tile wider, narrower, taller or shorter, and move it.
  - Below 800 pixels, tiles stack in one column.
- **Tabs** shows one page at a time. Pages you have opened stay loaded, so switching tabs keeps their state. The arrow keys, Home and End move between tabs.
- Each page has **Reload**, **Open in a new tab**, **Full screen** and a menu with **Edit Page…** and **Remove From Board**.
- **Edit Page…** changes the title, the address, the width and height, the zoom (50–100%), automatic reloading (every 30 seconds to every hour, while the window is visible) and the sandbox.
- A page found on a container shows the container's state beside its title (Healthy, Running, Starting, Unhealthy, Stopped or Not found), refreshed every minute. Selecting it opens the container's page.

With no boards yet, Boards offers to create one and suggests web interfaces found on your servers; one click adds a suggestion to a new board. An empty board makes the same suggestions.

## Adding pages

**Add Page** opens a picker:

- Type to search the web interfaces found on your servers by name, container, image, stack, server or address. **Running only** is on by default. With several servers, a server filter appears.
- Each container shows its state and health, and one button per address, such as **Traefik grafana.example.com** or **Port 3000**. Ports that are not usual web ports are marked *maybe not web*. Addresses already on the board are ticked.
- Type or paste an address and press Enter, or select **Add This Page**, to add any page.
- A server that cannot be read is named ("Not checked: …"), not left out silently.

When a page is added, WeManageIt checks it (see [Page checks](#page-checks)) to take its title and icon. The picker stays open, so you can add several pages, and says how many you have added.

## Web apps

**Web Apps** lists every web interface found, server by server: the app, its state, each address with where it came from, and a menu to add it to one of your boards. Select an app to open its container.

WeManageIt finds web interfaces in each server's containers from:

| Source | Address |
| --- | --- |
| Published TCP ports | `http://<server address>:<port>/`, or `https://` for 443, 8443, 9443 and 8006. Ports bound to the loopback address and well-known database, mail, broker and SSH ports are left out. |
| Traefik labels | The `Host(…)` rules of each `traefik.http.routers.<name>.rule`, with its `PathPrefix`; `https://` when the router has TLS, a certificate resolver or a secure entry point. `HostRegexp` rules and `traefik.enable=false` are skipped. |
| Caddy labels | The site addresses in `caddy` and `caddy_<n>` (caddy-docker-proxy); wildcards are skipped. |
| Homepage labels | `homepage.href`, named by `homepage.name`. |
| Your own label | `wemanageit.web.url` (and `wemanageit.web.name`) name a container's address yourself. |
| Pangolin routes | Public HTTP resources of the [Pangolin plugin](PANGOLIN.md) linked to the container, from the plugin's ingress evidence. Raw TCP and UDP and private resources are left out. |

Apps are named from `wemanageit.web.name`, `homepage.name`, `org.opencontainers.image.title`, the Compose service or the container name.

Kubernetes clusters are not searched; add their Ingress addresses by URL.

### Server addresses

Published ports need the address that browsers use to reach the server. WeManageIt uses:

1. the address an administrator saved;
2. otherwise, the host of the server's `https://`, `tcp://` or `ssh://` endpoint;
3. for Core's local engine socket, the host you reached WeManageIt at.

Agent servers do not report an address. Until one is saved, their web ports are listed as needing it. Administrators, and people with write access to the server, set it under **Web Apps → Set Address**, or straight from the picker. The address is a host name or IP address, without a scheme or port. Leaving it empty goes back to the endpoint's host.

## Page checks

WeManageIt can fetch a page from its own network to read its title and icon, and to see whether the page allows being framed. The icon is stored on the board as a small image (up to 48 KiB), so boards load no images from other sites.

A page refuses framing when its `Content-Security-Policy` has a `frame-ancestors` directive that does not include WeManageIt's address, or, without one, when it sends `X-Frame-Options: DENY` or `SAMEORIGIN`. Instead of a blank tile, it shows a card that says so and why, for example "It sends X-Frame-Options: DENY", with:

- **Open in a new tab**;
- **Try Embedding Anyway**, for when Core's view is wrong (the browser may see a different page);
- **Check again**.

Results are kept for the browser session.

The same card appears, without the override, when:

- the embed policy no longer allows the address;
- the page is `http://` while WeManageIt is served over `https://`. Browsers block such mixed content, so it opens in its own tab.

Checks are advice. The browser loads the page itself, from its own network, which can differ from Core's. A page Core cannot reach is still framed.

To keep checks from being used to probe the network:

- Core never connects to loopback, link-local (including cloud metadata) or multicast addresses, also after DNS resolution and redirects.
- Private networks are allowed, since self-hosted apps live there.
- Checks follow at most three redirects, read only the headers, the page's `<head>` (up to 512 KiB) and its icon, and send no cookies or credentials.
- Each person may run 30 checks a minute.
- Checks need the same embed policy permission as the address itself.
- Administrators can turn checks off.

## Security

- **Sandbox.** Every page runs in a sandboxed `iframe`, with `referrerpolicy="no-referrer"` and no access to the camera, microphone, location or other device features (`allow` grants only full screen and clipboard writing).
  - **Standard** (the default) lets the page keep its own sign-in and storage and open pop-ups and downloads. As a different origin, it cannot read or control WeManageIt.
  - **Isolated** runs the page in an opaque origin without cookies, storage, pop-ups or downloads. Use it for pages you do not trust; many apps cannot sign in this way.
  - Pages on WeManageIt's own host always run isolated, whatever their port, because cookies do not tell ports apart. WeManageIt's own pages refuse framing anyway (`frame-ancestors 'none'`), and HTTP route and app pages are served with their own sandbox.
- **Frames.** WeManageIt's Content-Security-Policy allows `frame-src 'self' https: http:` so that pages can be framed. Scripts, styles, images and connections stay limited to WeManageIt itself.
- **Addresses.** Only `http://` and `https://` addresses are accepted, without user names or passwords, spaces or control characters, up to 2048 characters.
- **Permissions.** Boards need only a signed-in account. Finding web interfaces reads a server, so it follows [server permissions](PERMISSIONS.md): in resource mode it needs read access to that server. Setting a server's address needs write access to it, or administrator.

## Embed policy

Administrators set what people may embed under **Web Views → Embed Policy**:

| Setting | Default | Effect |
| --- | --- | --- |
| Who may embed any address | Everyone | Everyone, operators and administrators, or administrators only. Others may embed only the allowed hosts, your servers' own addresses (saved or from their endpoints) and WeManageIt's host. |
| Allowed hosts | None | `status.example.com`, or `*.example.com` for every host below it. Add your reverse proxy's domains here. |
| Allow plain http:// addresses | On | Many self-hosted apps have no certificate. |
| Let WeManageIt check pages | On | See [Page checks](#page-checks). |

The policy is checked when a page is added or its address is changed. Pages already on boards stay when the policy tightens; they show as blocked until it allows them again. Changes to the policy and to server addresses are audited.

## In the desktop app

The desktop app has a **Web Views** section with the same three pages. **Web Apps** and the **Embed Policy** are drawn by the app, laid out as in the browser: setting a Server's address, adding an app to a board and saving the policy all happen in the app, and an app's address opens in your browser. A board is web pages shown side by side, so **Boards** shows the browser's page inside the app's window, where pages are added, edited and arranged. See [WeManageIt Desktop](DESKTOP.md).

## API

| Route | Does |
| --- | --- |
| `GET /api/web-views/boards` | Your boards, in order, with their pages; `blocked` says why the policy no longer allows a page. |
| `POST /api/web-views/boards`, `GET/PUT/DELETE /api/web-views/boards/{id}` | Create, read, replace (with the current `version`) and delete a board. |
| `PUT /api/web-views/board-order` | Reorder your boards (`ids`). |
| `POST /api/web-views/probe` | Check a page (`url`, and `origin`, the browser's WeManageIt address). |
| `GET /api/web-views/settings`, `PUT` (administrators) | The embed policy. |
| `GET /api/environments/{id}/web-apps` | A server's web interfaces, with every container's state and health. |
| `PUT /api/environments/{id}/web-address` | A server's address for browsers. |

Full schemas are in [the OpenAPI document](openapi.json). Tests: `internal/modules/webviews` (discovery, framing, address and policy rules) and `TestWebViews` in `internal/server` (end to end, with server permissions), and `web/tests/web-views.mjs` in the browser (`npm run test:webviews`).
