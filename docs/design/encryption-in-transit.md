# Encryption in transit

> **Status:** Built (v1.17.2, merged in !106); the [follow-ups](#5-follow-ups-not-in-this-change) were not part of it. User docs: [Encryption status](../TLS.md#encryption-status).

Status: implemented in phases on `claude/encrypt-all-traffic-e47f7e` (see [Phases](#4-phases)).

**Goal.** Every network path WeManageIt uses is encrypted by default, without the person running it doing certificate work. Nobody should have to copy certificates, click past browser warnings that could be avoided, or answer extra prompts. Wherever something still travels in the clear, Core says so on a status card. It never falls back to plain text silently.

The rule for the whole design: **encrypted by default, insecure only by an explicit setting, and every insecure path visible.** Loopback traffic (a process on the same machine talking to Core through `127.0.0.1`) and Unix sockets never touch a network, so they count as protected.

## 1. Inventory (before this work)

Facts come from `main` at `c9d0a46`. *Trust* says how the client decides whom it is talking to.

### Into Core

| Path | Encrypted? | How | Trust |
|---|---|---|---|
| Browser → Core | **No by default.** `TLS` defaulted to `off`, and `compose.yaml` passed `TLS=${TLS:-off}`. | Plain HTTP on `LISTEN_ADDR`, unless `TLS=on`/`TLS_CERT_FILE` or an HTTPS reverse proxy is in front. | With `TLS=on`: a certificate from Core's local CA (each device has to trust it by hand), an uploaded one, or files. HSTS only with `TLS_HSTS=true`, set by hand. |
| Reverse proxy → Core | No. | The proxy terminates HTTPS and forwards plain HTTP (the Helm chart, and documented proxy setups). | n/a |
| Plain HTTP when TLS is on | Partly. | `HTTP_REDIRECT_ADDR` is an optional extra listener. A plain request on the HTTPS port failed with a TLS error. | n/a |
| Agent → Core | Yes. | The agent refuses `http://` (`agent.New`). It sends signed application requests (Ed25519 certificate from Core's agent CA, nonce, body hash) inside HTTPS. **No TLS client certificate.** | System roots, or `-ca` (added to the system roots). The identity file does not store Core's CA. A Core using its local CA needs `-ca` by hand, and the install script (`curl` with no CA) cannot download from it at all. |
| Agent terminal WebSocket, checkout downloads | Yes. | Same client and TLS settings as the agent's other requests. | Same. |
| `wmi` CLI → Core | Optional. | Accepts `http://` and only warns when the host is not loopback. `WMI_CA_FILE` adds a CA. | System roots + CA file. |
| `wmi-worker` → Core | Optional. | `--url` is not checked, so `http://` works silently. `--insecure` turns verification off. No CA file option. | System roots. |
| MCP clients, Terraform, Ansible, Rust/Python/TS clients | Optional. | Each accepts `http://`. Ansible can turn off `validate_certs`. | System roots + a CA option (most). |
| Public webhooks, SCIM, `/r/` routes, app files | Same as browser → Core. | | |
| Event trigger SMTP (`WMI_SMTP_ADDR`) | No. | Plain SMTP listener for incoming trigger mail. | n/a |

### Core's own services

| Path | Encrypted? | How | Trust |
|---|---|---|---|
| Core → PostgreSQL | **No.** | `DatabaseURL()` hard-codes `sslmode=disable` and has no socket form. Compose uses TCP `db:5432` on the project network. The Helm chart passes a user-supplied `DATABASE_URL`. | none |
| Cache / queue | n/a | None exist. The job queue is PostgreSQL. | |
| Core → Deno plugin handlers | Loopback. | Handler processes get `core.base` = `APIBase`, which is `http://127.0.0.1:<port>` (`LOCAL_ADDR` with TLS on), for API 2 operations and `/api/plugin-runtime/relay`. Host functions use stdin/stdout. | Loopback. |
| Core → local Deno Actions | Loopback. | `WMI_API_URL = APIBase`. | Loopback. |
| Container Actions, remote worker packages, workflow resumes | Depends on `public_url`. | They get `PublicURL`, which is `http://127.0.0.1:…` (unreachable from a container) when no public URL is set, or whatever scheme the admin typed. | System roots in the container. |
| `ACTIONS_API_URL` | Unchecked. | Overrides `APIBase` with any scheme, so `https://` to the plain `LOCAL_ADDR` listener was possible. That mismatch is what makes TLS clients fail with errors like rustls' `InvalidContentType`. | |
| In-process API calls (delivery, imports, MCP) | Never on the network. | `ServeHTTP` on an in-memory recorder. | |
| Core → Docker (local) | Unix socket. | | |
| Core → Docker (remote) | Yes. | Mutual TLS is required (`environments.TLSConfig`): client certificate, a CA that replaces the system roots, TLS 1.2+. | CA from the connection. |
| Core → agents' Docker/Kubernetes | Over the agent channel. | `agent://` uses the agents RoundTripper, so traffic rides the agent's HTTPS. | |
| Builders (AWS) → Core | Yes. | First-boot script runs the agent with `-core=https://…` and `-ca` when `CoreCA` is set. Non-https Core URLs are refused. | System roots or CA. |
| Agent ↔ agent | None. | Agents never listen. | |

### Egress to integrations

| Path | Plain HTTP allowed? | Verification | Notes |
|---|---|---|---|
| Alert destinations (webhook, Slack, Discord, ntfy, Gotify, Apprise, Telegram) | Yes | System roots, no skip | |
| Alert / password-reset email | `security: none` sends plaintext, with credentials | System roots | `starttls` fails closed if not offered |
| Audit HTTP destination | Yes | Optional CA (replaces roots), no skip | |
| Audit syslog | `udp` and `tcp` (the default) are plaintext | `tls` with optional CA | |
| Git (CLI, provider APIs) | No (`GIT_ALLOW_PROTOCOL=https`) | `http.sslVerify=true`, optional CA | |
| Registries | No | CA appended to roots | |
| Helm repositories | Yes for `localhost` **and any IP literal** | System roots | |
| S3, restic S3/REST, dependency mirrors | Yes | System roots / `RESTIC_CACERT` | rclone options can set `no_check_certificate` |
| Kubernetes direct / kubeconfig / managed / Omni | No | Verification cannot be turned off; `insecure-skip-tls-verify` refused | |
| Prometheus (cluster metrics) | Yes | Optional CA | |
| Proxmox VE (PBS was built in then; it is now a plugin, covered by plugin connections) | No | System roots or a SHA-256 leaf pin | |
| OIDC, SAML metadata, JWKS, LDAP | https (loopback http for SAML/JWKS); LDAP is `ldaps://` only | CA appended | |
| Plugin catalogs | https (http on loopback) | System roots | |
| Plugin egress (Deno) | Yes, per the plugin's connection URL | `DENO_CERT` = Core's trusted certificates | `--allow-net` is host-only, so any port |
| Plugin pinned egress | No | Leaf SHA-256 pin | |
| Plugin relay through an agent | Yes (agent relays `http` and `https`) | System roots on the agent | |
| Vulnerability feeds, AI base URLs | Yes (defaults are https) | System roots | |
| Version feed, telemetry, templates | No | System roots | |
| SQL Action runtimes | Whatever the DSN says (pgx `prefer`, MySQL plaintext by default) | Driver defaults | |
| Trigger sources (IMAP `none`, Kafka, MQTT, NATS, AMQP, Postgres) | Yes, by the user's choice | System roots | |
| Komodo / Portainer imports, promotion | Yes | System roots / CA | |

### Mailcow `InvalidContentType`

None of Core's request paths can produce this error. Core's internal URL (`core.base`) is always `http://` to a plain listener (or to the HTTPS port, which now also accepts plain HTTP), and the Go side never uses rustls. Deno is the only rustls client involved. The Mailcow plugin's mailbox-link handlers (`handlers/links.ts` → `Imap.open` in `handlers/imap.ts`) open `Deno.connectTls` whenever the connection URL is `https://`, on `imapPort` (default 993). If that port speaks plain IMAP (143, or a proxy that does not do IMAPS on 993), rustls reads the greeting `* OK …` as a TLS record and fails with `InvalidContentType`. The read path behaves the same way wherever the installed version checks links over IMAP. **The fix belongs in the plugin**: choose TLS from the IMAP port or an explicit setting, or use STARTTLS on 143, instead of using the web URL's scheme. Core now refuses the one Core-side mismatch it could cause, an `https://` `ACTIONS_API_URL` aimed at a plain loopback listener, at startup.

## 2. Design

### 2.1 Browser → Core: HTTPS by default, one port

- **`TLS` defaults to `on`.** `TLS=off` is the explicit opt-out for an HTTPS reverse proxy that must reach Core in plain HTTP. `compose.yaml` and the Helm chart default to on.
- **One port speaks both.** `server.Sniff` looks at each connection's first byte. A TLS handshake (`0x16`) is served as HTTPS (HTTP/2 or HTTP/1.1). Anything else is plain HTTP, which `server.PlainHTTP` handles:
  - loopback requests (health checks, Actions, plugin handlers) are served;
  - requests a reverse proxy forwarded after terminating HTTPS (`X-Forwarded-Proto: https` or `Forwarded: proto=https`) are served, so existing proxy setups keep working when TLS turns on;
  - everything else gets a 301/308 to `https://` at the **same host and port the client used**, which keeps mapped ports such as `9387` working.

  Old `http://` bookmarks and agents' `-core` settings keep working, and nobody sees a protocol error. A silent connection gets 10 seconds to send its first byte, in its own goroutine.
- **Certificates, in order:**
  1. **ACME** (Let's Encrypt, or any ACME directory through `TLS_ACME_DIRECTORY`, such as step-ca) for public names: set `TLS_ACME_DOMAINS`, or turn it on in **Settings → HTTPS** with one click (the public URL's host is suggested, and the CA's terms must be accepted there). Core answers `tls-alpn-01` on its HTTPS port and `http-01` on plain HTTP (the same port, or `HTTP_REDIRECT_ADDR`). It asks in the background, keeps serving the local certificate until one arrives, and backs off from 1 hour to 24 hours after failures to stay inside rate limits. The account key and certificates are stored sealed in PostgreSQL (`core_acme_cache`), and autocert renews 30 days before expiry.
  2. **Files** (`TLS_CERT_FILE`) or an **uploaded** certificate, unchanged.
  3. **Local CA** (default). Core generates a certificate for `TLS_HOSTNAMES`, and now also issues **on demand** for any other DNS name a client asks for by SNI (90 days, in memory, at most 100 names, only while the generated certificate is in use). Trusting the CA once on a device (**Download authority**) removes warnings for every name used to reach Core, not only the ones listed when the certificate was made.
- **HSTS automatically**, but only when the certificate served for the requested name chains to public roots (ACME, or an uploaded/file certificate from a public CA). A local-CA certificate never gets HSTS, so browsers can never be locked out. `TLS_HSTS=true` / `false` force it on or off.

### 2.2 Core ↔ agents: mutual TLS on the existing identity

The application-level signatures stay. They work through any reverse proxy, and every existing agent uses them. Two things are added:

- **Mutual TLS when the agent reaches Core directly.** Agents add the ALPN name `wmi-agent/1` to their handshake and present their identity certificate (the same Ed25519 certificate from enrolment, rotated automatically 7 days before expiry) as a TLS client certificate. When Core sees that ALPN name (`GetConfigForClient`), it requests and verifies a client certificate against the agent CA, and `agents.authenticate` then requires the TLS certificate to be the one the request is signed with. Browsers never offer that ALPN name, so they are never asked for a certificate and see no picker dialog. Through a TLS-terminating proxy, the signatures still authenticate the agent, and the status card shows that the agent's connection ends at a proxy.
- **Zero-touch trust in Core's certificate.** When Core's certificate is not publicly trusted, the generated install command carries the SHA-256 fingerprint of Core's CA. `install.sh` uses it to download the agent (`curl --pinnedpubkey` on Core's key) and passes `-ca-fingerprint` to the agent. On first contact, the agent accepts Core's chain only if it contains a CA certificate with that fingerprint and the server certificate verifies against that CA for Core's hostname. Enrolment and renewal responses carry Core's CA, which the agent stores in its identity file and trusts from then on, together with the system roots and `-ca`. No `-ca` file needs to be copied by hand.
- Core records each agent's transport (`mtls`, `tls`, `proxy`, `plain`) when it authenticates a request, and lists it on the Servers page and the status card.

**Older agents keep working**: they send no ALPN name, so Core does not ask them for a certificate, and their signed requests are accepted as before. They show as "TLS, no client certificate" until they are upgraded. Nothing about enrolment changes for them.

### 2.3 Core ↔ PostgreSQL

- **Co-located (compose): a Unix socket.** Core and the database share a socket volume (`/var/run/postgresql`), Core connects to `DATABASE_HOST=/var/run/postgresql`, and the database stops listening on TCP (`listen_addresses=''`). No network path is left to encrypt.
- **Remote: TLS.** `DATABASE_SSLMODE` (default `prefer` for TCP, `disable` for sockets) and `DATABASE_SSLROOTCERT`. `DATABASE_URL` still overrides everything.
- Core checks the live connection (`pg_stat_ssl`, and whether the server sees a client address). The status card shows `socket`, `TLS (verified)`, `TLS (not verified)` or `plain TCP`, with the fix for each.

### 2.4 Internal callbacks

- `APIBase` stays `http://` to loopback, which never touches a network. `ACTIONS_API_URL` is checked at startup, and an `https://` URL aimed at a plain listener on this machine is refused with the reason. Plain `http://` to the HTTPS port works through the sniffer.
- Container Actions, worker packages and workflow resumes use `PublicURL`. The status card flags a missing public URL (containers cannot reach loopback) or an `http://` one.

### 2.5 Egress: no silent downgrades

Outbound paths that allow `http://` stay allowed, because people point them at services on their own network. They are counted and named on the status card instead: alert destinations, audit destinations (HTTP and plaintext syslog), SMTP with `security: none`, image-update notify URLs, Helm repositories, S3/restic endpoints, plugin connection URLs, the public URL itself, and `wmi-worker`s connected over plain HTTP. Paths that already refuse plaintext (Git, registries, Kubernetes, Proxmox, OIDC, LDAP) are listed as encrypted.

### 2.6 Security status card

**Settings → Encryption** (and `GET /api/security/encryption`, administrators) lists every path in §1 that applies to this installation, grouped as *Browsers and clients*, *Agents*, *Core's services* and *Outbound*. Each shows a state (`encrypted`, `local` for loopback or socket, `warning`, `plain`), what protects it, and, when something is not encrypted, the one change that fixes it. The overview's attention queue gets one entry while anything is `plain`.

## 3. Migration

Nothing an existing installation does stops working on upgrade:

1. **Compose installs** that keep their old `compose.yaml` still pass `TLS=off`, so Core keeps serving plain HTTP, and the status card says so with the fix (remove `TLS=off`, or use the new `compose.yaml`). With the new `compose.yaml`, the same port starts serving HTTPS: `http://host:9387` redirects to `https://host:9387`, health checks keep working over loopback, and a reverse proxy that forwards `X-Forwarded-Proto: https` keeps working without changes.
2. **Database:** the new `compose.yaml` moves Core to the Unix socket. The data volume is unchanged; only the connection changes. An old `compose.yaml` keeps TCP and shows `plain TCP (private network)` as a warning.
3. **Agents** keep their identity, their `-core` URL and their `-ca`. They connect as before (signatures over TLS). Upgraded agents start using mutual TLS on their next connection and store Core's CA at their next certificate renewal. Agents enrolled against a Core that just switched to its local CA need that CA once: either `-ca`, or re-run the install command (which pins the fingerprint) with `--force`.
4. **Helm:** `core.tls` defaults to `true`. With ingress-nginx, `ingress.backendHTTPS` makes the controller connect over HTTPS. Other controllers keep connecting over plain HTTP with `X-Forwarded-Proto`, which Core still serves (and shows as a proxy hop) until they are configured.
5. **HSTS** turns itself on only with a publicly trusted certificate, so upgrading cannot lock browsers out of a local-CA installation.

## 4. Phases

1. HTTPS by default: one-port sniffing, on-demand local-CA certificates, ACME, automatic HSTS, callback checks, compose and Helm defaults.
2. Agents: mutual TLS through ALPN, Core's CA in the identity, fingerprint-pinned install, per-agent transport.
3. Database over a Unix socket or TLS, with live checks.
4. The encryption status card and API, with the egress findings and documentation.

## 5. Follow-ups (not in this change)

- Name constraints on a new local CA, and rotating the CA itself (it lasts ten years; rotating it would need a re-trust step).
- TLS for the trigger SMTP listener (`STARTTLS` with Core's certificate).
- `wmi-worker` CA file option and enrolment pinning like agents; deprecate `--insecure`.
- Refusing plaintext egress by policy (an administrator switch), once the status card has shown what would break.
- Plugin relay: carry a CA per connection to the agent.
- The Mailcow plugin's IMAP TLS choice (see above), in the plugins repository.
- Netboot recovery (`--method recovery` through iPXE): live-config fetches `/agent/v1/recovery-hook.sh` before any pinning can run, so it needs a publicly trusted certificate on Core. The install command's own recovery path (`install.sh --method recovery`) does pin and passes `-ca` to the recovery agent. Carry the CA digest on the kernel command line (`wmi.ca=`) and fetch the hook through a pinned step.
