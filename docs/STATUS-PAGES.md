# Status pages

A status page tells your users how your services are doing, without signing in: chosen [uptime monitors](STATUS.md) in groups, their uptime and recent checks, open incidents with their updates, and planned maintenance. Pages are built in **Status → Status pages** and served by Core at `https://<core>/status/<slug>`.

> **What is built.** Pages, incidents, the base themes, custom CSS, feeds, badges and Uptime Kuma's status-page JSON (phase c of [the design](design/status-monitoring.md)), and custom domains with automatic certificates (phase d). The template editor with live preview (phase e) is next; see [FEATURE-CHECKLIST.md](FEATURE-CHECKLIST.md#status).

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

## Custom domains

A page can answer on any number of your own names, such as `status.wehostit.org`, `status.wemanageit.org`, `status.ayzybot.com` and `status.gfgevents.org`. Each name belongs to one page. Add them in the page editor's **Domains** section.

1. **Add the name** and choose how its certificate is made:
   - **Automatic certificate (Let's Encrypt):** Core asks the ACME authority it already uses for its own names. That is Let's Encrypt, or `TLS_ACME_DIRECTORY`.
   - **WeManageIt's own authority:** for names that are not public (`status.lan`), or proxies that trust Core's authority.
   - **My reverse proxy:** the proxy in front terminates TLS with its own certificate, and Core requests nothing. With `TLS=off` every name works this way.
2. **Point DNS at WeManageIt:** a `CNAME` from the name to Core's public host, or `A`/`AAAA` records to its addresses. Status settings can name other targets (**Domains should point at**), for example a load balancer.
3. **Check DNS.** Core looks the name up through this machine's resolver and through 1.1.1.1 and 8.8.8.8, says what each sees, and recognises Cloudflare's proxy. It then proves the routing: it requests `http://<name>/.well-known/wemanageit-status/<token>` and expects this domain's token back. That proves requests for the name reach *this* WeManageIt, through whatever proxies are in between. A name is **verified** only after this proof, and only verified names get certificates. So a typo never spends Let's Encrypt's rate limits: 50 certificates per registered domain each week, and 300 new orders per account every 3 hours.
4. **Optional:** to show the name is yours before you move traffic, add a `TXT` record `_wemanageit-status.<name>` with the token. The editor shows the exact record.

Pending names are checked again every 10 minutes and verified ones every day. A name that stops reaching Core is marked failed and stops serving the page until a check proves it again; its certificate is kept. Each name's certificate state and expiry show beside it, and Let's Encrypt names are also listed under Settings → HTTPS with Core's own, renewing 30 days before expiry. To be warned about a certificate, add an HTTP monitor of the name: monitors warn before certificates expire.

**On a status domain, Core serves only the page:** `/` is the page, with its files, feeds, badges and status JSON. Everything else answers 404 there: the app, `/api/` (except the public status routes), `/agent/v1/`, `/r/`, SCIM and webhooks. A status name can never become a way into WeManageIt. The sign-in cookie is host-only, so status names never receive it. Sibling names on the same registrable domain still cannot act for someone signed in: every change needs WeManageIt's request header and a matching origin, and Core never allows that cross-origin.

### Status base domain

**Status settings → Custom domains → Status base domain** serves every published page at `<slug>.<base domain>` too. For example, `wehostit.status.example.org`. Point a wildcard record (`*.status.example.org`) at WeManageIt. Each page's name is proved and gets its certificate like any other domain, using the base domain's certificate mode. A wildcard certificate needs DNS validation, which WeManageIt does not do: use **My reverse proxy** with a wildcard certificate on the proxy if you prefer one.

### Behind Traefik

Every status name must reach Core with its `Host` header unchanged. Either:

- **Traefik terminates TLS** (choose **My reverse proxy**): one router per name, or one catch-all router of low priority to WeManageIt's service:

  ```yaml
  labels:
    - traefik.http.routers.status.rule=HostRegexp(`{host:.+}`)
    - traefik.http.routers.status.priority=1
    - traefik.http.routers.status.tls.certresolver=letsencrypt
    - traefik.http.routers.status.service=wemanageit
  ```

  Traefik's resolver then needs each name (or a wildcard) for its own certificates.
- **Core terminates TLS** (choose **Automatic certificate**): pass TLS through untouched with a TCP router, so Let's Encrypt's tls-alpn-01 challenge reaches Core, and forward port 80 for http-01:

  ```yaml
  labels:
    - traefik.tcp.routers.status.rule=HostSNI(`status.example.org`) || HostSNI(`status.example.com`)
    - traefik.tcp.routers.status.tls.passthrough=true
    - traefik.tcp.routers.status.service=wemanageit-tls
  ```

Keep `/.well-known/` unauthenticated on these routers (no forward-auth or login middleware).

### Behind Cloudflare

- **DNS:** a `CNAME status → <Core's public host>`, proxied (orange) or DNS only (grey). Apex names work with Cloudflare's CNAME flattening, or A/AAAA records.
- **Proxied names:** use SSL/TLS mode **Full (strict)**, so Cloudflare checks Core's certificate. With **Automatic certificate**, Let's Encrypt's http-01 challenge passes through Cloudflare. tls-alpn-01 does not, so keep port 80 reachable or Always Use HTTPS on; Core answers the challenge over HTTPS too. **My reverse proxy** with a Cloudflare Origin Certificate on your proxy also works.
- **Error 1014 (CNAME cross-user banned):** a proxied CNAME into a hostname in *another* Cloudflare account is refused. Make the record DNS only, keep both zones in one account, or use Cloudflare for SaaS.
- **Security rules:** WAF rules, Under Attack mode and bot challenges must not block `/.well-known/`, or verification and certificates fail.

### HTTPS by default

Core serves HTTPS on its port by default (see [TLS.md](TLS.md)):

- **Plain HTTP:** status names share Core's listener. Plain HTTP for them redirects to HTTPS, except the two `/.well-known/` paths.
- **Behind a TLS-terminating proxy:** requests the proxy marks as HTTPS (`X-Forwarded-Proto: https`) are served as they are.
- **HSTS:** sent only for names with a publicly trusted certificate.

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
- **A separate origin.** On Core's own address, pages are served with the CSP `sandbox` directive, so even a mistake in Core's rendering could not act as the signed-in person: the page is an opaque origin with no cookies and no same-origin API access. [Custom domains](#custom-domains) are separate origins, where Core serves nothing but the page.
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
