# Custom panels in a sandbox

Status: accepted, built in phase O19.

A custom panel lets a dashboard editor draw a visualization of their own with HTML, CSS and JavaScript. That code is written by one person and run in every viewer's browser, so it must not be able to act as the viewer. The panel follows the same model as Apps (see [APPS.md](../APPS.md)): the code runs in an opaque origin with no session.

## Threat model

- **An editor attacks a viewer.** An editor writes script that tries to call `/api` with the viewer's cookie, read the parent page, steal tokens from storage, or send data elsewhere.
- **A data value attacks the panel.** A label or log line contains markup that the panel's own code puts into the page.
- **A viewer of a public dashboard.** The panel runs on the public page, where the visitor has no session anyway; the panel must not widen what the public route returns.

## Design

1. **Frame document.** Core serves one fixed document at `/panel-frame/v1`. It carries `Content-Security-Policy: sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline' 'unsafe-eval'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; connect-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'`, `X-Frame-Options: SAMEORIGIN` and `Cache-Control: no-store`.
2. **No same origin.** The iframe has `sandbox="allow-scripts"` and never `allow-same-origin`. The document's origin is opaque: no cookies are sent with its requests, it cannot read `localStorage` or the parent's DOM, and `connect-src 'none'` blocks `fetch`, `XMLHttpRequest`, WebSocket and `EventSource`. Images may only be `data:` or `blob:`, so data cannot leave by an image address either. No pop-ups, forms, top navigation or downloads are allowed.
3. **Data by message only.** The host posts one message, `{type: "render", html, css, script, frames, options, width, height, theme, timeZone}`, after the frame loads and again when the data, size or theme changes. Frames are the panel's query results after transformations: the same data the viewer could see in the panel's data table. Nothing else crosses.
4. **Messages back are few and checked.** The host accepts messages only when `event.source` is that panel's iframe window, and only these types: `size` (asks for a height between 40 and 2000 pixels), `summary` (a text equivalent, at most 2,000 characters, shown as plain text) and `error` (a message, at most 500 characters, shown as plain text). Anything else is ignored.
5. **Code limits.** HTML, CSS and script are stored in the panel's options and are each at most 64 KiB; Core rejects larger panels when the dashboard is saved. The script runs as `new Function("panel", script)` inside the frame; `panel` offers `root` (the element to draw in), `frames`, `options`, `width`, `height`, `theme`, `timeZone`, `onRender(callback)`, `setSummary(text)` and `requestHeight(px)`.
6. **Accessibility.** The host keeps the panel's figure, its text summary and the Show Data table, which work whatever the custom code does. The iframe has the panel's title as its `title`. A custom summary replaces the default "N series, M rows" summary when the code sends one.
7. **Public dashboards and snapshots.** The frame is a static document with no data of its own, so the public page may frame it. The public page's policy adds `frame-src 'self'` for it.

## Considered and not chosen

- **A separate origin per dashboard.** Stronger isolation between dashboards, but it needs a wildcard host name and certificate that most installs do not have. The opaque origin already denies the session, which is the risk that matters.
- **Running code in a Web Worker on Core's origin.** A worker on Core's origin can call `/api` with the session cookie. Rejected.
- **A plugin package format.** Grafana's plugins are signed bundles with a backend. Out of scope: data source plugins already exist (see `observe-plugin-data-sources.md`); this note covers drawing only.

## Tests

- `internal/modules/dashboards`: the frame route's policy contains `sandbox allow-scripts`, has no `allow-same-origin`, and has `connect-src 'none'`; dashboards with a custom panel larger than the limits are refused.
- `web`: the host ignores messages from any other window and clamps `size` requests.
