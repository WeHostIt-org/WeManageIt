# 13. Public data and probe SSRF

Fixes from the October 2026 audit for what status pages publish and where uptime probes may connect.

## Status pages and their JSON

- **Generic failure words.** Pages and Uptime Kuma's heartbeat JSON show *timed out*, *connection refused*, *connection reset*, *certificate error*, *name not found*, *unreachable*, *unexpected content*, *unexpected status 503*, *check failed* (or *check failing*, *under maintenance*). They never show a probe's or driver's raw text, which can name internal addresses, database users, agents and parts of a response. A new page option, **Show check details** (`options.showDetails`), is off by default and shows the raw messages.
- **Up beats carry no message**, with or without details.
- **Groups:** with details on, a group's `Down: a, b` lists only members shown on the same page, by their display names.
- **Show URL** drops the credentials, query string and fragment. The Prometheus `monitor_url` label is redacted the same way.
- **Analytics:** scripts load only from the provider's own hosts (Google Tag Manager, `plausible.io`, `cloud.umami.is` / `analytics.umami.is`, `*.matomo.cloud`). A self-hosted server needs `analytics.integrity`, the script's SRI hash (`sha256-`, `sha384-` or `sha512-`). It is added as `integrity` and `crossorigin`, and to the script that Matomo's snippet inserts. Pages saved earlier with a self-hosted server and no hash load no script until one is given. With a script, the sandbox drops `allow-popups-to-escape-sandbox`.
- **Feeds** build their links from the verified status domain they were requested on, or from Core's public URL. Without one, links are relative. The `Host` header is never used.

## Custom domains

- A domain is **verified** only when the routing proof passes *and* the name is shown to be the owner's, by a `TXT` record `_wemanageit-status.<name>` holding the token or by DNS pointing at the configured targets. A catch-all proxy that answers every name no longer verifies a name it doesn't own. The advice says which proof is missing.
- A name under Core's own registrable domain (same-site with Core) is refused unless the request says `"sameSite": true`. The editor asks for confirmation.

## Probes

- **Metadata endpoints** (169.254.169.254, fd00:ec2::254, 100.100.100.200) are blocked for every check that dials through the probe's dialer, unless the monitor sets `allowMetadata`. The check runs on the address the connection actually reaches: in `net.Dialer.Control`, after resolution, or by the remote address when an agent or test replaces the dial function. DNS rebinding cannot get around it.
- **Redirects:** once an HTTP check that started at a public address follows a redirect, it can't connect to a private, loopback, link-local or CGNAT address. Every redirect hop is checked in the dialer. Through a proxy, which resolves names itself, literal-address redirects are checked in `CheckRedirect`.
- **Response fragments** are no longer copied into messages: a failed keyword check reports `keyword "x" not found` (HTTP, real browser, gRPC). Saved error responses still keep the body for the monitor's owners.
- **Real browser:** every request the page makes (redirects and subresources included) is held with the DevTools `Fetch` domain and checked the same way before it continues. A local Chromium no longer starts as root: there is no `--no-sandbox`, and a root service has to use a remote browser. The **Chromium** setting accepts only standard browser paths (`/usr/bin/chromium`, `/usr/bin/google-chrome`, …) or the path in `UPTIME_CHROMIUM`, so the settings API can't start an arbitrary program.
- `http.DefaultClient` and `ProxyFromEnvironment` are gone from the remote-browser and Steam API clients. They use the guarded dialer, use no environment proxy, and refuse redirects (both URLs can carry a token).

## Monitor secrets

`proxy.password` is now a sealed secret path. The credentials in `url` and in `rabbitmq.nodes` are sealed too, as `url@` / `rabbitmq.nodes@` (`userinfo@host`). The spec keeps the address without them, and they are put back for the check only while the address still names the same host. Specs saved earlier are redacted when read.

## Core

- `/healthz` answers only `{"status":"ok"}` (or `{"status":"unavailable"}` with 503). The version is no longer public. `scripts/smoke-image.sh` checks it with `wmi version`.
- The app shell sends `Cross-Origin-Opener-Policy: same-origin` (not `/apps/` or `/api/`), and every response sends a `Permissions-Policy` that turns off camera, microphone, geolocation, payment, USB, serial, HID, Bluetooth, MIDI, display capture and sensors. Passkeys are unaffected.
- **Web views:** the standard sandbox drops `allow-popups-to-escape-sandbox`. Pages on Core's own host are recognised whatever their case, trailing dot or loopback spelling, and are always isolated.
- **Apps:** the CSP of an app's files names Core's configured public URL, not the request's `Host`. Without a public URL, a plain request host is used.

## API changes

- `StatusPage.options.showDetails` (boolean, default false).
- `StatusPage.options.analytics.integrity` (string; required for self-hosted Umami, Plausible and Matomo).
- `POST /api/uptime/pages/{id}/domains` accepts `sameSite` (boolean).
- Monitor `spec.allowMetadata` (boolean).
- Monitor `secrets` may list `proxy.password`, `url@` and `rabbitmq.nodes@`, and `clearSecrets` accepts them.
- `GET /healthz` no longer returns `version`.
- `PUT /api/uptime/settings` refuses a `chromium` path that isn't a standard browser path or `UPTIME_CHROMIUM`.
