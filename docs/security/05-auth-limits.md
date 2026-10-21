# Security 5: sign-in rate limiting and authentication hardening

Fixes audit finding **H9** (the sign-in limiter behind a reverse proxy) and the authentication Mediums and Lows.

## Trusted proxies

Behind Traefik, nginx or Cloudflare every request arrives from the proxy, so the old limiter saw one client: ten bad passwords a minute locked everyone out. Core now reads the client from `X-Forwarded-For` (or `Forwarded`), but **only** when the connecting peer is a trusted proxy. Anyone else could write those headers.

- Set `TRUSTED_PROXIES` (comma or space separated), or **Identity & access → Sign-in settings → Trusted proxies**. Entries are addresses or CIDRs, plus `private` (loopback, RFC 1918, unique-local IPv6; for a proxy on the same host or Docker network) and `cloudflare` (Cloudflare's published edge ranges). `0.0.0.0/0` is refused.
- Hops are read from the right. The first one that is not itself a trusted proxy is the client, so a client cannot spoof its address by adding hops.
- When requests carry forwarding headers but Core trusts no proxy (or not this one), administrators see a warning in sign-in settings and in the security summary, and one identity alert is raised.
- The client address is used by every sign-in limiter, the session list and the audit trail (`platform.ClientAddress`).

Example for the usual Traefik-in-Docker-behind-Cloudflare setup: `TRUSTED_PROXIES=private,cloudflare`.

## The address limiter

- IPv6 clients are limited per /64.
- Each key keeps its own window, so the one-minute sign-in keys no longer wipe the 15-minute reset keys.
- At 20,000 tracked keys, the least recently used key is forgotten. Previously, more than 10,000 keys refused everyone.

## Per-account throttling

Failures are counted in Postgres (`auth_failures`), so they are shared by every replica and every address:

| Factor | Counted per |
| --- | --- |
| Password | the username as typed, lowercased, so an unknown name behaves exactly like a real one |
| Second factor (TOTP, recovery code, passkey) | account |
| Step-up | account |

After 5 failures in a row (each within an hour of the last), the factor locks for 30 seconds. The lock doubles with each further failure, up to 15 minutes. While locked, Core answers `429` with `Retry-After`. The first lock raises an identity alert, and the security summary counts locked factors. A success clears the count. Starting a step-up is limited to 30 per account every 15 minutes.

## Sign-in order and SSO enforcement

- Password sign-in checks SSO enforcement **before** the password. An enforced account gets the same `403` whether or not the password was right.
- When a session's access changes (a role change, or an elevation becoming active), Core checks SSO enforcement again. Enforcement now counts active elevation roles too. A session that did not come through the required provider ends.
- Policy step-up operations accept only a sign-in within five minutes or a proof bound to that operation. A step-up done for anything else no longer opens them for five minutes.

## Password reset

`POST /api/auth/password-reset` answers immediately, the same way every time. The account lookup and the mail happen afterwards. The username (case-insensitive) is matched first, then the email address. If a name is one account's username and another account's address, the request is refused and audited.

## Providers

- OpenID discovery and key sets are cached per provider version, issuer and CA, for an hour.
- Back-channel logout is limited per client address and per provider.
- Provider health keeps only fixed failure reasons. Callbacks are anonymous, so error parameters and assertion details are never stored there.
- SAML metadata, OpenID discovery for trusted issuers, and JWKS are fetched over HTTPS only. Redirects are followed only within the same host and never down to `http`.

## Cookies

With secure cookies, the cookies are named `__Host-wmi_session`, `__Host-wmi_oauth` and `__Host-wmi_challenge`, so a sibling subdomain cannot plant them. A session issued before the change is accepted once under its old name and moved to the new one (`sessions.host_cookie`). After that the old name is refused. Plain-HTTP setups keep the old names.

## Usernames

- Usernames are unique regardless of case. A trigger enforces it, backed by a unique index where existing names allow one; existing case-only duplicates keep working. Sign-in matches the name in any case.
- Control, text-direction and invisible characters are refused. So are the reserved prefixes `scim:`, `provider:`, `federation`, `elevation` and `linked-user:`. Names taken from provider claims are cleaned the same way.
- Elevation approvals are counted per account ID, so a renamed approver cannot approve twice.
