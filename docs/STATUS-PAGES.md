# Status pages

A status page tells your users how your services are doing, without signing in: chosen [uptime monitors](STATUS.md) in groups, their uptime and recent checks, open incidents with their updates, and planned maintenance. Pages are built in **Status → Status Pages** and served by Core at `https://<core>/status/<slug>`.

> **What is built.** Pages, incidents, the base themes, custom CSS, feeds, badges and Uptime Kuma's status-page JSON (phase c of [the design](design/status-monitoring.md)), custom domains with automatic certificates (phase d), and the design editor with templates and a live preview (phase e). See [FEATURE-CHECKLIST.md](FEATURE-CHECKLIST.md#status).

## Building a page

**Status Pages → New Status Page** opens the editor:

| Section | What it sets |
|---|---|
| General | The title visitors see, an internal name, the address (`/status/<slug>`), a description and a footer (Markdown), and whether the page is published. Unpublished pages answer 404 |
| Monitors | Groups with a name, and in each the monitors to show, in order, each with an optional display name and whether its address is linked |
| Appearance | Theme (follow the visitor's system, dark or light), the logo, and files: images (PNG, JPEG, GIF, WebP, ICO, SVG) and fonts (WOFF, WOFF2) of up to 1 MiB, 50 per page |
| Custom CSS | Your own stylesheet over the theme (see [Styling a page](#styling-a-page)) |
| Options | Tags, "Powered by WeManageIt", certificate expiry, automatic refresh (20 seconds to 24 hours, or never), hiding the page from search engines, external images, how many days resolved incidents stay, embedding in other sites, check details, and analytics |

**Check details** is off by default. Failed checks then read as generic words on the page and in its JSON: *timed out*, *connection refused*, *certificate error*, *name not found*, *unexpected status 503*, *check failed*. A probe's own message can name internal addresses, database users, agents and parts of a response, so it is shown only when you turn this on. Successful checks never carry a message, and a group's "Down: …" lists only the members shown on the same page. **Show URL** links the address without its credentials, query string or fragment.

The page shows an overall verdict (*All systems operational*, *Partial outage*, *Major outage*, *Under maintenance*), each group's monitors with their state in words, a bar of recent checks drawn by shape, uptime over 24 hours and 90 days with a day-by-day strip (a key under each group says what its colours and shapes mean: up, degraded, down, maintenance or no data; **Day by day** lists each day in words), and, as chosen, response times, certificate expiry and tags. Below the verdict are two times: **Last check**, when the services were last checked, and **Page updated**, when the page was made. When the last check is older than **Mark status pages as out of date after (minutes)** in **Status Settings** (10 minutes unless changed), the page says that its results may be out of date. A page whose monitors all check less often than that waits for two of their intervals. Open incidents come first, then those resolved within the chosen days, and maintenance windows that are on or coming up for the page's monitors.

### Service Levels

Under **Service Levels** in the page's settings, choose up to 20 [SLOs](OBSERVABILITY.md#slos) to show. Only SLOs marked **Allow on Public Status Pages** are offered. The page shows each one's name, what it achieved, its target and its window, and whether the target is met: never the service, the numbers behind it or its error budget. Take the mark off an SLO, or delete it, and every page and badge stops showing it.

## Custom domains

A page can answer on any number of your own names, such as `status.example.com`, `status.example.org`, `status.acme.test` and `status.example.net`. Each name belongs to one page. Add them in the page editor's **Domains** section.

1. **Add the name** and choose how its certificate is made:
   - **Automatic certificate (Let's Encrypt):** Core asks the ACME authority it already uses for its own names. That is Let's Encrypt, or `TLS_ACME_DIRECTORY`.
   - **WeManageIt's own authority:** for names that are not public (`status.lan`), or proxies that trust Core's authority.
   - **My reverse proxy:** the proxy in front terminates TLS with its own certificate, and Core requests nothing. With `TLS=off` every name works this way.
2. **Point DNS at WeManageIt:** a `CNAME` from the name to Core's public host, or `A`/`AAAA` records to its addresses. Status Settings can name other targets (**Domains should point at**), for example a load balancer.
3. **Check DNS.** Core looks the name up through this machine's resolver and through 1.1.1.1 and 8.8.8.8, says what each sees, and recognises Cloudflare's proxy. It then proves the routing: it requests `http://<name>/.well-known/wemanageit-status/<token>` and expects this domain's token back. That proves requests for the name reach *this* WeManageIt, through whatever proxies are in between. Reaching Core is not enough on its own, since a catch-all proxy or shared host answers any name, so the name must also be shown to be yours: its DNS points at the targets (step 2), or a `TXT` record holds the token (step 4). A name is **verified** only with both proofs, and only verified names get certificates. So a typo never spends Let's Encrypt's rate limits: 50 certificates per registered domain each week, and 300 new orders per account every 3 hours.
4. **For names behind a proxy** whose DNS does not point at the targets (Cloudflare's proxy, for one), or to show the name is yours before you move traffic, add a `TXT` record `_wemanageit-status.<name>` with the token. The editor shows the exact record.

A name under WeManageIt's own registrable domain (`status.example.org` beside `wmi.example.org`) is same-site with WeManageIt, so the editor asks you to confirm it (`"sameSite": true` in the API). Prefer a separate domain when the page runs analytics.

Pending names are checked again every 10 minutes and verified ones every day. A name that stops reaching Core is marked failed and stops serving the page until a check proves it again; its certificate is kept. Each name's certificate state and expiry show beside it, and Let's Encrypt names are also listed under Settings → Security → HTTPS Certificate with Core's own, renewing 30 days before expiry. To be warned about a certificate, add an HTTP monitor of the name: monitors warn before certificates expire.

**On a status domain, Core serves only the page:** `/` is the page, with its files, feeds, badges and status JSON. Everything else answers 404 there: the app, `/api/` (except the public status routes), `/agent/v1/`, `/r/`, SCIM and webhooks. A status name can never become a way into WeManageIt. The sign-in cookie is host-only, so status names never receive it. Sibling names on the same registrable domain still cannot act for someone signed in: every change needs WeManageIt's request header and a matching origin, and Core never allows that cross-origin.

### Status base domain

**Status Settings → Custom Domains → Status base domain** serves every published page at `<slug>.<base domain>` too. For example, `acme.status.example.org`. Point a wildcard record (`*.status.example.org`) at WeManageIt. Each page's name is proved and gets its certificate like any other domain, using the base domain's certificate mode. A wildcard certificate needs DNS validation, which WeManageIt does not do: use **My reverse proxy** with a wildcard certificate on the proxy if you prefer one.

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

**Status → Status Page Incidents → New Incident** tells visitors what is going on. These public incidents are separate from the [Incidents](INCIDENTS.md) area, where people own problems and are paged; an incident there can be published to a status page, which creates or links a status page incident with its own public text. An incident has:

- **Title and style:** Uptime Kuma's info, warning, danger, primary, light and dark.
- **State:** investigating, identified, monitoring or resolved.
- **Where it shows:** the pages it appears on and the monitors it concerns.
- **Timeline:** updates in Markdown, newest first. **Post an Update** adds one and can change the state; resolving closes the incident.

On a monitor that is down, **Open an Incident** starts one already naming the monitor and its pages. Operators and administrators post incidents.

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

## Designing a page

For a page that looks entirely your own, open **Design** in the page editor. The design editor has three parts:

- **Template** (HTML) and **CSS**, edited in the same code editor as the rest of WeManageIt.
- A **live preview** as visitors would see the page, at desktop, tablet and phone widths.
- A **Reference** of everything you can use, with examples you can insert.

Changes are saved as a **draft** as you type, and visitors see nothing until you **Publish**. A design also has a **theme**: follow the visitor's system, light or dark. The preview is drawn in it, and publishing sets it on the page. Every published version is kept: **History** restores an earlier one into the draft.

### Templates and slots

A template is ordinary HTML with **slots**: `<wmi-…>` elements that WeManageIt fills with the page's live content, rendered and escaped by Core:

```html
<header class="hero">
  <wmi-logo></wmi-logo>
  <h1><wmi-text field="title"></wmi-text></h1>
  <wmi-overall></wmi-overall>
</header>
<wmi-incidents limit="5"></wmi-incidents>
<wmi-maintenance></wmi-maintenance>
<section class="services">
  <wmi-groups bars="90" uptime="30d"></wmi-groups>
</section>
<footer><wmi-text field="footer"></wmi-text> <wmi-feed-links></wmi-feed-links> <wmi-powered-by></wmi-powered-by></footer>
```

| Slot | Shows |
|---|---|
| `<wmi-overall>` | The overall verdict, in words and with an icon |
| `<wmi-groups>`, `<wmi-group name>`, `<wmi-monitor id\|name>` | Every group, one group, or one monitor, with state, recent checks, uptime, response time, tags and certificate as the page's options allow |
| `<wmi-uptime monitor range>`, `<wmi-status monitor>`, `<wmi-response monitor>` | One value, for your own layout |
| `<wmi-chart monitor range>` | A response-time chart drawn by Core, with no script |
| `<wmi-incidents limit state>`, `<wmi-maintenance>` | Incidents with their timelines; maintenance on now or coming up |
| `<wmi-slos>` | The page's service levels |
| `<wmi-text field>` | The title, description or footer |
| `<wmi-logo>`, `<wmi-updated>`, `<wmi-powered-by>`, `<wmi-feed-links>` | The logo, when the services were last checked and the page was made, the attribution and the feed links |

The Reference lists every slot's attributes and allowed values. Slot output carries the same classes and `data-state` attributes as the built-in layout, so [your CSS](#styling-a-page) can style it. There are no loops, conditions or expressions in templates: slots do the repeating, so there is nothing to evaluate. An empty template uses the built-in layout. The notice that results may be out of date shows above every design, your own included.

### What templates may contain

Templates are cleaned on save and again on every render. Anything removed is listed under the editor with its line, for example "Removed `<script>` (line 4): status pages run no script".

- **Allowed:** structural and text elements (sections, headings, paragraphs, lists, tables, links, images, `<details>`, `<time>`…), a safe subset of SVG, and the slots.
- **Removed with their content:** `<script>`, `<style>`, `<link>`, `<meta>`, `<base>`, `<iframe>`, `<object>`, `<embed>`, forms and inputs, `<template>` and `<noscript>`.
- **Attributes:** `class`, `id`, `title`, `lang`, `dir`, `role`, `aria-*`, `data-*` and the attributes each element needs. Event handlers (`on…`) and `style` attributes are removed; styling belongs in the CSS.
- **Links:** `http`, `https`, `mailto`, `#…` and relative links. They open with `rel="noopener noreferrer nofollow"`.
- **Images:** the page's own files (`assets/<id>`), inline PNG, JPEG, GIF and WebP images, and `https:` images when **External images** is on.

### Starter designs

**Start from** copies a starter's template, CSS and theme into the draft:

- **Graphite:** the built-in look, written with slots.
- **Graphite Light**
- **Minimal:** one quiet column.
- **Classic:** close to Uptime Kuma's layout, so moving from Kuma feels familiar.
- **Terminal:** monospace, with accessible contrast.

The Reference also has examples to insert: one big status light, a grid of service cards, and brand colours in CSS alone.

### The preview is isolated too

The preview is rendered by Core exactly as the public page would be, with the page's live data, and carries the page's own Content-Security-Policy. It is shown in a sandboxed frame with no scripts and no access to WeManageIt, so even a template you are still writing cannot act as you. The page's files are built into the preview, so images and fonts show before the page is published.

## Inside a Tenant

A [tenant](TENANTS.md) has one public status page of its own under **Observe → Status Page**, for its customers. It shows the tenant's logo, icon and accent colours from **Branding**, and "Powered by WeManageIt" stays at the bottom.

1. Select **Add Service** and give a web address, or `tcp://host:port` for anything else. For a web page you can also give a text it must hold. Core checks each service every minute; two failures in a row count as down.
2. Give the page a title, tick **Published** and select **Save Page**. Until then nobody outside the tenant can read it. **View Page** opens it.
3. When something is wrong, or before planned work, select **Post an Update**. Later updates add to the same timeline, and **Resolved** closes it.

The tenant's Owners and Admins get a notification when a service goes down and when it is back.

The address is `/status/<tenant>` on this WeManageIt. Owners and Admins can add up to five domains of their own with **Add Domain**. The page shows two records to create: a CNAME that brings the name here, and a TXT record that shows the name is yours. Both are needed, and **Check Now** looks at once. A name under WeManageIt's own domain, a name another page, tenant or Docs site uses, and a tenant's sign-in domain are refused.

Checks run from the platform, so they reach the public internet only: addresses on a private network are refused, also when a public name starts to point at one, and so is every host outside the [outgoing addresses](TENANTS.md#servers-for-tenants) the platform allows the tenant. A tenant has at most 100 services; platform staff set a lower number with the **Status Page Services** quota. The page stops when the platform archives the tenant or withholds the Status Page section, and stays up while the tenant is suspended.

| | Viewers | Operators | Owners and Admins |
|---|---|---|---|
| See the page's settings, services and updates | Yes | Yes | Yes |
| Add, change and remove services; post updates | No | Yes | Yes |
| Title, description, publishing and domains | No | No | Yes |

The platform's monitors, agents, templates, starter designs, maintenance windows and Uptime Kuma imports are not offered inside a tenant, and the platform's Status pages do not list a tenant's services. The API is `/api/tenant/status-page`.

## Safety

A status page is public and styled by you, so it is kept away from WeManageIt's own session in several ways:

- **Templates are cleaned** by an allowlist and fuzz-tested against known injection tricks; slots are filled by Core after cleaning, so your HTML is never trusted.
- **No script, unless you add analytics.** Without analytics, pages run no JavaScript (`script-src 'none'`). Automatic refresh uses `<meta http-equiv="refresh">`, which browsers only honour in a sandbox that allows scripts, so the sandbox carries `allow-scripts` then; the CSP still runs none. **With analytics, the page runs that provider's script**, which Core writes from its site ID; pasted code is never accepted. Scripts load only from the provider's own hosts (Google Tag Manager, `plausible.io`, `cloud.umami.is`, `*.matomo.cloud`); a self-hosted Umami, Plausible or Matomo needs the script's integrity hash (`sha384-…`), so its server cannot change what runs. With a script, links no longer open outside the sandbox (no `allow-popups-to-escape-sandbox`).
- **A strict Content-Security-Policy.** Nothing loads except the page's own styles (by hash), its own files and inline images; forms and `<base>` are refused; framing is refused unless **Embedding** is on.
- **A separate origin.** On Core's own address, pages are served with the CSP `sandbox` directive, so even a mistake in Core's rendering could not act as the signed-in person: the page is an opaque origin with no cookies and no same-origin API access. [Custom domains](#custom-domains) are separate origins, where Core serves nothing but the page.
- **Files are checked by their bytes**, served with `nosniff`, and SVG files may not hold scripts, event handlers or external links.
- **Search engines.** Status pages are the one thing Core serves that a search engine may list ([Search engines](DEPLOYMENT.md#search-engines)). A page with **Hide from search engines** on carries `X-Robots-Tag: noindex` and, on its own domain, a `/robots.txt` that turns every crawler away; with it off, the page may be listed. Badges and the page's JSON are never listed.

## Feeds, badges and JSON

- **Feeds:** `/status/<slug>/feed.rss` and `/status/<slug>/feed.atom` carry the page's incidents and updates. Their links use the verified status domain they were requested on, or Core's public URL, never the request's `Host` header.
- **Badges** follow Uptime Kuma's paths and parameters, so existing README badges only change their host:
  - **Paths:** `/api/badge/<monitor>/status`, `/uptime/<hours>`, `/ping/<hours>`, `/avg-response/<hours>`, `/cert-exp` and `/response`.
  - **Parameters:** `label`, `labelPrefix`, `labelSuffix`, `prefix`, `suffix`, `color`, `labelColor`, the per-state colours and `style` (flat, flat-square, plastic, for-the-badge, social).
  - **Which monitors:** only monitors shown on a published page have badges.
  - **Service levels:** `/api/badge/slo/<SLO>` shows what a [service level](#service-levels) achieved, green while its target is met, for SLOs a published page shows.
- **JSON:** `/api/status-page/<slug>` and `/api/status-page/heartbeat/<slug>` answer in Uptime Kuma's shapes, for tools built for Kuma.

## Who can do what

Everyone signed in can see pages and incidents. Operators and administrators open and update incidents. Administrators create, change and delete pages and their files. **Status pages** is also a [resource permission](PERMISSIONS.md) kind: write on one page lets someone who is not an administrator edit that page's content, design and files.

## API

See the [OpenAPI contract](openapi.json): `/api/uptime/pages`, `/api/uptime/pages/{id}`, `/api/uptime/pages/{id}/assets`, `/api/uptime/incidents` and the public `/api/status-page/…` and `/api/badge/…`.
