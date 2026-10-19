# Status pages

A status page tells your users how your services are doing, without signing in: chosen [uptime monitors](STATUS.md) in groups, their uptime and recent checks, open incidents with their updates, and planned maintenance. Pages are built in **Status → Status pages** and served by Core at `https://<core>/status/<slug>`.

> **What is built.** Pages, incidents, the base themes, custom CSS, feeds, badges and Uptime Kuma's status-page JSON (phase c of [the design](design/status-monitoring.md)). Custom domains with automatic certificates (phase d) and the template editor with live preview (phase e) are next; see [FEATURE-CHECKLIST.md](FEATURE-CHECKLIST.md#status).

## Building a page

**Status pages → New status page** opens the editor:

| Section | What it sets |
|---|---|
| General | The title visitors see, an internal name, the address (`/status/<slug>`), a description and a footer (Markdown), and whether the page is published. Unpublished pages answer 404 |
| Monitors | Groups with a name, and in each the monitors to show, in order, each with an optional display name and whether its address is linked |
| Appearance | Theme (follow the visitor's system, dark or light), the logo, and files: images (PNG, JPEG, GIF, WebP, ICO, SVG) and fonts (WOFF, WOFF2) of up to 1 MiB, 50 per page |
| Custom CSS | Your own stylesheet over the theme (see [Styling a page](#styling-a-page)) |
| Options | Tags, "Powered by WeManageIt", certificate expiry, automatic refresh (20 seconds to 24 hours, or never), hiding the page from search engines, external images, how many days resolved incidents stay, embedding in other sites, and analytics |

The page shows an overall verdict (*All systems operational*, *Partial outage*, *Major outage*, *Under maintenance*), each group's monitors with their state in words, a bar of recent checks drawn by shape, uptime over 24 hours and 90 days with a day-by-day strip, and, as chosen, response times, certificate expiry and tags. Open incidents come first, then those resolved within the chosen days, and maintenance windows that are on or coming up for the page's monitors.

## Incidents

**Status → Incidents → New incident** tells visitors what is going on. An incident has:

- **Title and style:** Uptime Kuma's info, warning, danger, primary, light and dark.
- **State:** investigating, identified, monitoring or resolved.
- **Where it shows:** the pages it appears on and the monitors it concerns.
- **Timeline:** updates in Markdown, newest first. **Post an update** adds one and can change the state; resolving closes the incident.

On a monitor that is down, **Open an incident** starts one already naming the monitor and its pages. Operators and administrators post incidents.

## Styling a page

Every part of a page has stable class names and `data-state` attributes (`up`, `down`, `pending`, `maintenance`, `paused`, `unknown` on monitors and checks; `operational`, `partial`, `major`, `maintenance`, `unchecked` on the verdict), listed at the top of the base stylesheet (`internal/modules/uptime/statuspage/base.css`). The base themes read CSS custom properties, so changing a few colours is a few lines:

```css
:root {
  --st-accent: #ff6a00;
  --st-surface: #101418;
}
.st-title { letter-spacing: -0.02em; }
.st-monitor[data-state="down"] .st-monitor-name { text-decoration: underline wavy; }
```

The CSS is cleaned when the page is saved:

- **Kept:** `@media`, `@supports`, `@font-face`, `@keyframes`, `@layer`, custom properties and nesting.
- **Refused:** `@import`, `@charset`, `@namespace`, `expression()`, `behavior`, `-moz-binding`, `javascript:`, and any `url()` that is not one of the page's own files (`assets/<id>`), an inline `data:` image or font, or, when **External images** is on, an `https:` image.

The editor says what was refused and on which line. External images are off by default, because they tell their host who views the page.

## Safety

A status page is public and styled by you, so it is kept away from WeManageIt's own session in several ways:

- **No script.** Pages run no JavaScript (`script-src 'none'`), apart from the snippet of a chosen analytics provider, which Core writes from its ID. Pasted code is never accepted. Automatic refresh uses `<meta http-equiv="refresh">`, which browsers only honour in a sandbox that allows scripts, so the sandbox carries `allow-scripts` then; the CSP still runs none.
- **A strict Content-Security-Policy.** Nothing loads except the page's own styles (by hash), its own files and inline images; forms and `<base>` are refused; framing is refused unless **Embedding** is on.
- **A separate origin.** On Core's own address, pages are served with the CSP `sandbox` directive, so even a mistake in Core's rendering could not act as the signed-in person: the page is an opaque origin with no cookies and no same-origin API access. Custom domains (next phase) are separate origins too.
- **Files are checked by their bytes**, served with `nosniff`, and SVG files may not hold scripts, event handlers or external links.

## Feeds, badges and JSON

- **Feeds:** `/status/<slug>/feed.rss` and `/status/<slug>/feed.atom` carry the page's incidents and updates.
- **Badges** follow Uptime Kuma's paths and parameters, so existing README badges only change their host:
  - **Paths:** `/api/badge/<monitor>/status`, `/uptime/<hours>`, `/ping/<hours>`, `/avg-response/<hours>`, `/cert-exp` and `/response`.
  - **Parameters:** `label`, `labelPrefix`, `labelSuffix`, `prefix`, `suffix`, `color`, `labelColor`, the per-state colours and `style` (flat, flat-square, plastic, for-the-badge, social).
  - **Which monitors:** only monitors shown on a published page have badges.
- **JSON:** `/api/status-page/<slug>` and `/api/status-page/heartbeat/<slug>` answer in Uptime Kuma's shapes, for tools built for Kuma.

## Who can do what

Everyone signed in can see pages and incidents. Operators and administrators open and update incidents. Administrators create, change and delete pages and their files. **Status pages** is also a [resource permission](PERMISSIONS.md) kind: write on one page lets someone who is not an administrator edit that page's content, design and files.

## API

See the [OpenAPI contract](openapi.json): `/api/uptime/pages`, `/api/uptime/pages/{id}`, `/api/uptime/pages/{id}/assets`, `/api/uptime/incidents` and the public `/api/status-page/…` and `/api/badge/…`.
