# 3. HTTP routes

Fixes from the 2026-10-20 audit for `internal/modules/routes` and the HTTP routes page.

## H6: raw responses ran unsandboxed on Core's origin

A sync route with **The result sets the response** could return HTML and JS served on Core's own origin, with nearly any header (`Service-Worker-Allowed`, `Clear-Site-Data`, `Refresh`, `Link`, `X-Frame-Options`…). A page could call `/api/*` as the visitor and register a persistent service worker.

- Every `/r` and `/hooks` response now carries `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups; default-src 'self' 'unsafe-inline' data: blob:; form-action 'none'; base-uri 'none'; frame-ancestors 'self'` (no `allow-same-origin`), `X-Content-Type-Options: nosniff`, `X-Frame-Options: SAMEORIGIN` and `Referrer-Policy: no-referrer`. The sandbox is set again after a raw response's headers, so a result cannot replace it.
- A raw response may set only `Content-Type`, `Content-Disposition`, `Content-Language`, `Cache-Control`, `Expires`, `Location`, `ETag`, `Last-Modified`, `Vary`, `Retry-After` and custom `X-` headers. `X-` headers that browsers or proxies act on are refused (`X-Frame-Options`, `X-Content-Type-Options`, `X-Accel-*`, `X-Sendfile`, `X-Forwarded-*`, `X-WMI-*`…), as are values with line breaks.
- A string body is always sent as `text/plain` unless the result sets `Content-Type`.

Static routes keep their sandbox and gain `form-action 'self'` and `base-uri 'none'`.

## Signed-in user routes ran as the admin owner

Routes with auth *signed-in user or API key* ran the target as the route's administrator owner, with inputs the caller chose. They now run as the caller:

- administrators run as themselves;
- anyone else needs run access to the Action or Flow (`workspaces.ItemLevel` ≥ run: a workspace operator, developer or admin, a folder owner, or a run/write permission), and to the preprocessor when there is one, or gets 403. The run is raised for the job with the delegation `action:<id>:execute` (or `flow:`) recorded, which the jobs worker re-checks before it runs, like other raised requests.

## Rate and concurrency limits

Each route has `rateLimit` (requests a minute, token bucket holding a minute's worth; default 120) and `maxConcurrent` (requests served at once; default 10); 0 is no limit. They apply to every route kind and auth mode, before authentication, per Core replica (in memory). Over a limit: 429 with `Retry-After`. Existing routes get the defaults.

The editor warns when a route has no authentication and a sync or stream response, and the list marks such routes "Public, returns results".

## Signed routes: replay and unsigned arguments

The HMAC covered only the body, so captured requests could be replayed, and the unsigned query and path were merged into the arguments. Signed routes now check:

```
X-WMI-Timestamp: <unix seconds, within ±5 minutes>
X-WMI-Delivery:  <unique ID, 1–128 of A-Z a-z 0-9 . _ : ->
X-WMI-Signature: sha256=<hex HMAC-SHA256(secret, timestamp "." delivery "." METHOD "." path?query "." body)>
```

`path?query` is the request URI as sent (`/r/orders/7?page=2`), so the query and path parameters that are merged into the arguments are signed. The delivery ID is signed too: dedupe on an unsigned ID would let a replay pick a fresh one. Each delivery is accepted once per route (409 `This delivery was already received`). Deliveries are kept for 15 minutes, past the window, in `http_route_deliveries`.

Compatibility: routes that were signed before the migration are set to `legacySignature` (shown as *Legacy signature (insecure)*). They also accept the old body-only HMAC in `X-WMI-Signature` or `X-Hub-Signature-256` (GitHub), with the old argument merging. A request that sends `X-WMI-Timestamp` is always checked with the new scheme. Turn the flag off once senders have moved over. New signed routes are strict.

## Webhook tokens were bound to a username

`/hooks/*` ran as the user whose **username** matched the token's `created_by`, so a renamed and then reused username inherited the token. Tokens now carry `created_by_id`, and the endpoint joins on it. The migration binds existing tokens by username only to an account created no later than the token. A token whose username now belongs to a newer account stays unbound and gets 503 until it is replaced. The token list shows such tokens as `<name> (unbound)`. Deleting the account deletes its tokens.

## Migration (routes v2)

`http_routes`: `legacy_signature` (true for existing `auth='signature'` routes), `rate_limit` (120) and `max_concurrent` (10); new table `http_route_deliveries`; `webhook_tokens.created_by_id`.

## API changes

- `Route` adds `legacySignature` (bool), `rateLimit` (int) and `maxConcurrent` (int).
- `RouteInput` adds optional `legacySignature`, `rateLimit` and `maxConcurrent`. When absent, a new route gets false, 120 and 10, and an update keeps the saved value.
- `/r/…`: new 429 (limits) and 409 (replayed delivery), and 403 for signed-in routes without run access. Signed routes need the new headers.

## Follow-ups

- **A separate origin for `/r`** (and `/hooks`), so route content never shares Core's origin even unsandboxed. Out of scope here.
- Capped API keys: a capped key calling a signed-in route is checked against its account's workspace level. The cap is private to `auth` (`keyCapped`), and Permits ignores it too.
- Limits are per replica; a shared limiter (Postgres or Redis) would make them global.
