# TLS, encryption and environment security

Every WeManageIt connection is encrypted by default: Core serves HTTPS, agents connect over mutual TLS, and in Compose, Core reaches PostgreSQL through a Unix socket. **Settings → Security → Encryption** lists each connection and names the fix for anything that is not encrypted. Each Docker environment can also refuse risky container settings. These are administrator features. The design and its migration notes are in [design/encryption-in-transit.md](design/encryption-in-transit.md).

## Serving HTTPS

Core serves HTTPS on `LISTEN_ADDR` unless it is started with `TLS=off`. The same port also answers plain HTTP, so old `http://` links keep working:

- A request from this machine (health checks, Actions, plugin handlers) is served.
- A request from a reverse proxy that says it terminated HTTPS (`X-Forwarded-Proto: https` or `Forwarded: proto=https`) is served, so existing proxy setups keep working. Settings → Security → Encryption flags this hop, because it is plain HTTP.
- Anything else gets a redirect to `https://` at the same host and port the client used (301, or 308 for methods other than GET and HEAD).

| Variable | Meaning |
| --- | --- |
| `TLS=off` | Serve plain HTTP, only for an HTTPS reverse proxy in front (set `SECURE_COOKIES=true` there). Settings → Security → Encryption shows plain requests that reach Core directly. Setting `TLS_CERT_FILE` turns HTTPS on regardless. |
| `TLS_CERT_FILE`, `TLS_KEY_FILE` | Read the certificate (server certificate first, then intermediates) and key from these files. Replaced files are picked up within 30 seconds, so certbot or cert-manager can renew them. A file that cannot be read keeps the previous certificate and is reported in Settings. |
| `TLS_HOSTNAMES` | Comma-separated hostnames and IP addresses for the first generated certificate. Defaults to the machine's hostname, `localhost`, `127.0.0.1` and `::1`. Add the IP addresses clients use: browsers do not send an address in the handshake, so Core cannot issue one on demand. |
| `TLS_ACME_DOMAINS`, `TLS_ACME_EMAIL` | Get certificates for these public names from Let's Encrypt (see below). |
| `TLS_ACME_DIRECTORY` | Another ACME directory, such as Let's Encrypt's staging or a private ACME server (step-ca). |
| `LOCAL_ADDR` | A plain HTTP listener for health checks and Actions on the same machine (default `127.0.0.1:8081`). It must be a loopback address and refuses connections from anywhere else. |
| `HTTP_REDIRECT_ADDR` | Optional plain HTTP listener, such as `0.0.0.0:80`, that redirects to HTTPS and answers Let's Encrypt's http-01 challenges. |
| `TLS_HSTS` | Unset: send `Strict-Transport-Security` (a year) only with a certificate browsers trust for the requested name, so a local-authority certificate never locks browsers out. `true` always sends it over HTTPS; `false` never. |

With TLS on, `SECURE_COOKIES` defaults to `true`, HTTPS uses TLS 1.2 or later with HTTP/2, and Actions call Core back on `LOCAL_ADDR` unless `ACTIONS_API_URL` says otherwise. Core refuses to start when `ACTIONS_API_URL` is `https://` to a plain HTTP listener on this machine (`LOCAL_ADDR`, or `LISTEN_ADDR` with `TLS=off`): TLS clients would otherwise fail with protocol errors such as `InvalidContentType`. The Docker image's health check uses plain HTTP on loopback, which works in both modes.

## Certificates

**Settings → Security → HTTPS Certificate** shows where the certificate comes from, the names it is valid for, its issuer, expiry, SHA-256 fingerprint, whether browsers trust it and whether HSTS is on. It warns when the certificate expires within 14 days, does not cover a configured hostname, or is not trusted by browsers. A certificate expiring within 14 days also appears in the operations overview's attention queue.

The certificate is one of:

- **Let's Encrypt** (ACME) for public names. Set `TLS_ACME_DOMAINS`, or in the Let's Encrypt part of **Settings → Security → HTTPS Certificate** enter the **Public Names** (the public URL's host is suggested), accept the authority's terms and select **Get Certificates**. Core asks in the background and answers the tls-alpn-01 challenge on its HTTPS port and http-01 on plain HTTP, so the names must reach Core on port 443 or 80. It keeps serving its other certificate until one arrives, so a name the authority cannot reach never breaks access. Failures are shown with the next attempt and retried after an hour, doubling up to a day. Certificates renew 30 days before expiry. The account key and certificates are stored encrypted in PostgreSQL. Names without an ACME certificate keep the certificate below. `PUT /api/tls/acme`.
- **Generated** (the default). On first start, Core creates a local certificate authority (*WeManageIt local CA*, ECDSA P-256, five years) and issues a server certificate from it for `TLS_HOSTNAMES`. The authority carries name constraints: it can sign only Core's names (`TLS_HOSTNAMES`, the public URL's host, ACME names, names registered for it such as internal status-page domains), private suffixes (`localhost`, `local`, `lan`, `internal`, `home.arpa`, `localdomain`, `intranet`, `corp`, `private`, `test`) and private, loopback, CGNAT, link-local and ULA addresses. A client that asks for another such name gets a certificate for it from the same authority on demand (90 days, kept in memory, up to 100 names, the least recently used dropped first). Trusting the authority once on each device (**Download authority**, `GET /api/tls/authority`) therefore removes browser warnings for every name used to reach Core. **Generate a New Certificate** issues another for the hostnames and validity (1–825 days) you choose, and keeps the authority. Generated certificates renew themselves 30 days before they expire.
- **Custom.** **Upload a Certificate** takes a PEM certificate chain and its unencrypted PEM key (RSA of at least 2048 bits, ECDSA or Ed25519). The key must match, the chain must be in order, and the certificate must be valid now. Generating again later returns to the local authority.
- **Files**, from `TLS_CERT_FILE` and `TLS_KEY_FILE`.

Status pages' [custom domains](STATUS-PAGES.md#custom-domains) use the same machinery once their routing is proved: Let's Encrypt names join Core's ACME account (whether or not Core's own names use it), names on the local authority get its certificates without the on-demand limit, and names behind a proxy get nothing. Settings → Security → HTTPS Certificate lists them.

**Rotating the local authority.** Authorities created by older versions have no name constraints and last ten years; the panel warns about that until you rotate. `POST /api/tls/authority/rotate` with `{"action":"stage","version":N}` creates a new constrained authority that Core trusts beside the current one (`GET /api/tls/authority`, `/agent/v1/ca.pem` and the authority sent to agents carry both). Agents pick it up within a day, so wait at least that long before `activate`, which issues the served certificate from the new authority and drops the old one; `cancel` discards it. Devices then need the authority downloaded again. A name registered for the local authority after it was created also needs a rotation. See [security/12-agents-transport.md](security/12-agents-transport.md#local-certificate-authority).

Changes apply to new connections at once, without a restart. Private keys are stored encrypted with Core's master key and are never returned by the API. Uploads, generation and ACME changes are audited; a stale version answers 409.

Agents and install commands trust Core's own authority without copying files: see [Multi-server management](AGENT-SETUP.md). Before moving Core from its own authority to a publicly trusted certificate, tell agents with [Agent Trust](#agent-trust).

### Agent Trust

An agent that enrolled while Core served a certificate from its own authority (generated, or a private one) keeps that authority and, from 1.19 on, trusts **only** it for Core's certificate. That pin stops anyone with another certificate for Core's name, even a publicly trusted one, from impersonating Core, which signs the tasks agents run as root. It also means that when Core moves to a publicly trusted certificate (Let's Encrypt, or a proxy in front of Core), those agents refuse the new certificate, unless they were told first.

The **Agent Trust** card on Settings → Security does that. It lists each Server with what its agent trusts, and Core sends the choice to agents, which ask at start and every hour:

| Choice | Agents trust | Use |
|---|---|---|
| (not set) | Whatever each agent has: its pinned authority, or the system's authorities when it has none | Default |
| **Core Now Uses a Publicly Trusted Certificate** (`both`) | The pinned authority and the system's | Before changing Core's certificate |
| **Stop Trusting the Private Authority** (`public`) | The system's only (a `-ca` file given on the server stays) | After the change |
| **Trust Only Core's Authority** (`pinned`) | The pinned authority only | Back to a private certificate |

An agent takes a choice only when Core's current certificate verifies under it, so Core cannot cut agents off: asked for `public` while Core still serves its private certificate, an agent trusts both until it does not. New install commands follow the same choice: with `both` or `public`, or with no choice while the command's address has a publicly trusted certificate, they add `--system-roots` ([Agent Setup](AGENT-SETUP.md)). Changing the choice asks you to confirm it's you and is recorded in Activity (`agents.trust`).

To move Core to a publicly trusted certificate:

1. Upgrade agents to this release or later (agents from before 1.19 keep trusting the system's authorities after the upgrade, as they did).
2. On Settings → Security → Agent Trust, select **Core Now Uses a Publicly Trusted Certificate**, and wait until every Server shows *Pinned and system* (online agents take it within an hour; restarting an agent takes it at once).
3. Change Core's certificate (or the proxy's).
4. Optionally select **Stop Trusting the Private Authority**.

The card warns when Core's public address already presents a publicly trusted certificate while some agents trust only Core's authority. An agent that cannot verify Core's certificate says why in its log, for example that the certificate is issued by a publicly trusted authority it does not trust, and how to fix it. When the system's authorities would trust it, the agent also tells Core (a signed report, sent once every 15 minutes, which Core only displays), and the Server shows **Agent can't verify Core's certificate** until the agent reaches Core again.

An agent cut off this way cannot be told by Core. On its server, run:

```bash
curl -fsSL https://core.example.org/agent/v1/install.sh | sudo sh -s -- --update-options --system-roots <its other options>
```

or add `WMI_SYSTEM_ROOTS=true` to `/etc/wemanageit/agent.env` and restart the agent (`-system-roots` in a container's command). Both trust the system's authorities as well as the pinned one, whatever Core says; see [AGENT-SETUP.md](AGENT-SETUP.md#changing-an-agents-options).

## Encryption status

**Settings → Security → Encryption** (`GET /api/security/encryption`, administrators) checks each connection and gives it a state: *encrypted*, *on this machine* (loopback or a Unix socket, which never touch a network), *needs attention* or *not encrypted*. Anything that is not encrypted comes with the change that fixes it. While anything is not encrypted, the overview's attention queue says so.

| Connection | Encrypted when | Flagged when |
| --- | --- | --- |
| Browsers, CLI and API clients | Core serves HTTPS. The check says whether browsers trust the certificate and HSTS is on, and counts redirected plain requests. | `TLS=off` with plain requests from clients (not encrypted), or `TLS=off` at all (needs attention) |
| Reverse proxy to Core | The proxy connects to `https://` | It forwards plain HTTP to Core's HTTPS port |
| Agents | Mutual TLS | An agent connects in plain HTTP, through a proxy that forwards plain HTTP, or without mutual TLS (older agents) |
| Workers | HTTPS | Plain HTTP or a plain proxy hop. `wmi-worker` also logs plain `http://` addresses and `--insecure` as warnings and reports them to Core; use `--ca-file` for Core's own authority |
| Core to PostgreSQL | Unix socket, loopback, or TLS that verifies the server | TLS without verification (needs attention), or plain TCP |
| Actions and plugin handlers to Core | Loopback, or `https://` in `ACTIONS_API_URL` | `ACTIONS_API_URL` is plain HTTP to another host |
| Public URL (containers, workers, links) | `https://` | Not set (containers cannot reach loopback), or `http://` |
| Audit forwarding, alert destinations, plugin connections | `https://`, syslog over TLS, mail with STARTTLS or TLS | `http://` (other than loopback), syslog over UDP or TCP, mail with security *none* |

Git, registries, Kubernetes, Proxmox, single sign-on and LDAP refuse plain text and always verify certificates, so they are listed as encrypted.

### PostgreSQL

`compose.yaml` shares PostgreSQL's socket directory with Core through the `db-socket` volume (`DATABASE_HOST=/var/run/postgresql`) and turns the database's TCP listener off. For a database on another server:

| Variable | Meaning |
| --- | --- |
| `DATABASE_HOST` | `host:port`, or the directory of PostgreSQL's Unix socket (default `db:5432`) |
| `DATABASE_PASSWORD_FILE` | The file holding the `wmi` role's password (default `/run/secrets/db_password`) |
| `DATABASE_SSLMODE` | `disable`, `allow`, `prefer` (the default over TCP: TLS whenever the server offers it), `require`, `verify-ca` or `verify-full` (recommended). `disable` on a socket. |
| `DATABASE_SSLROOTCERT` | The CA file for `verify-ca` and `verify-full` |
| `DATABASE_MAX_CONNS` | Core's connection pool size, 4–1000. The default is 40. `pool_max_conns` in `DATABASE_URL` takes precedence. See [Connection limits](DEPLOYMENT.md#connection-limits). |

`DATABASE_URL` overrides all of these. Core logs "Database pool: all N connections have been in use…" when its pool stays full, and `/readyz` says so.

### Upgrading an existing installation

- With your old `compose.yaml`, Core keeps `TLS=off` and the database on TCP; Settings → Security → Encryption shows both, with the fix. The new `compose.yaml` turns on HTTPS on the same port (`http://` links redirect) and the socket; the database volume is unchanged.
- A reverse proxy that forwards `X-Forwarded-Proto: https` keeps working when TLS turns on. Point it at `https://` to encrypt that hop too.
- Agents keep working: older agents connect with signed requests over TLS as before and show as needing an update; updated agents switch to mutual TLS on their own.

## Other Core variables

Core reads its settings from its environment (a native installation also from `--env-file` or `WMI_ENV_FILE`, see [Native installation](NATIVE.md#settings)). Besides the TLS and database variables above:

| Variable | Meaning |
| --- | --- |
| `LISTEN_ADDR` | Address and port Core serves on. Default `127.0.0.1:8080`; the image sets `0.0.0.0:8080`. |
| `DATA_DIR` | The vault's `master.key`, database snapshots and caches. Default `data`; the image sets `/data`. |
| `MASTER_KEY_FILE` | Read the master key from this file instead of `DATA_DIR/master.key` (32 raw bytes, 64 hex digits or base64), such as a Docker or Kubernetes secret. It is never created: a missing file stops Core rather than starting with a new key. Core never writes to it, also when you [replace the key](MASTER-KEY.md). |
| `WEB_DIR` | The built web app. The image sets `/app/web`; a native installation finds `web/` next to the server. |
| `TRUSTED_PROXIES` | Reverse proxies whose `X-Forwarded-For` or `Forwarded` header Core believes: CIDRs or addresses, comma or space separated, plus `private` and `cloudflare`. More can be added in the authentication settings. |
| `WMI_LOG_LEVEL`, `WMI_LOG_FORMAT` | Core's own log: the least severe line written (`debug`, `info`, `warn`, `error`; default `info`) and `text` or `json` (default `text`). See [Core's own log](LOGS.md#cores-own-log). |
| `VALKEY_ADDR`, `VALKEY_URL`, `VALKEY_PASSWORD_FILE`, `VALKEY_PASSWORD`, `VALKEY_USERNAME`, `VALKEY_DB`, `VALKEY_TLS`, `VALKEY_TLS_CA_FILE`, `VALKEY_TLS_SERVER_NAME` | Core's Valkey, which it requires ([Configuration](CACHE.md#configuration)). |
| `WMI_HA`, `WMI_ADVERTISE_URL` | Several Cores on one database ([High availability](HIGH-AVAILABILITY.md)). |
| `WMI_EDITION`, `WMI_MODULES` | Which edition Core runs: `full` (default), `status`, `observe`, `vulnerabilities` or `backup`, and modules added to a standalone edition ([Editions](EDITIONS.md)). |
| `ACTIONS_API_URL` | The address Actions and plugin handlers call Core back on (see [Serving HTTPS](#serving-https)). |
| `WMI_SMTP_ADDR`, `WMI_SMTP_DOMAIN` | Receive email for event triggers, such as `:2525` ([Triggers](TRIGGERS.md)). |
| `DENO_BIN`, `HELM_BIN`, `KUBECTL_BIN`, `OMNICTL_BIN`, `TRIVY_BINARY`, `UPTIME_CHROMIUM` | Other paths for the tools Core runs. |
| `AGENT_DIR`, `WMI_AGENT_IMAGE` | Where Core finds the agent binaries it serves to install commands (the image sets `/app/agents`), and the agent image install commands use (default: the agent image at Core's version). |
| `WMI_STACK_DIRS` | Comma-separated directories adopted Git Stacks on Core's own engine may keep running in, as the agent's `-stack-dirs` ([Adopted Stacks](AGENT-SETUP.md#adopted-stacks-and-their-directories)). |
| `WMI_AGENT_IMAGE` | The agent image the install command for Docker names, when the build names no registry or you use a mirror ([Releases](RELEASES.md#where-a-build-comes-from)). |
| `WMI_GUIDED_TOUR` | `on` offers the [guided tour](TOUR.md). Off by default. |
| `WMI_OFFICIAL_CATALOG_URL`, `WMI_OFFICIAL_CATALOG_KEY` | Another address and signing key for the official plugin catalog ([Plugins](PLUGINS.md)). |
| `WMI_RUN_AS_ROOT`, `DOCKER_GID` | Image entrypoint only: keep running as root, or join this group for the Docker socket ([security/04-release-integrity.md](security/04-release-integrity.md)). |
| `WMI_SECRETS_DIR` | Image entrypoint only: where it keeps Core's private copies of secret files the `wmi` user cannot read (default `/dev/shm/wmi-secrets` on a tmpfs, else `/run/wmi-secrets`). |

## Environment security restrictions

On Environments, the shield button on a Docker environment opens its **security restrictions** (`PUT /api/environments/{id}/security`). Each one refuses something on that environment for everyone, administrators included:

| Restriction | Refuses |
| --- | --- |
| Bind mounts | Host paths mounted into containers (Docker `Binds` with a host path, `bind` mounts, Compose short-syntax paths starting with `/`, `.` or `~`, and long-syntax `type: bind`). Named volumes stay allowed. |
| Privileged containers | `--privileged` and Compose `privileged: true`. |
| Host namespaces | The host's network, PID, IPC, UTS or user namespace. |
| Host devices | Device mappings, device cgroup rules, GPUs and other device requests. |
| Added capabilities | `--cap-add`, security options (such as unconfined seccomp or AppArmor profiles) and sysctls. |
| Terminals and commands | Container and server terminals, and one-off container commands. |

Where they apply:

- **Containers:** the editor's create and replace answer 403 with the reason. Every container created through Core's Docker client is checked again when it is created, which covers queued executions, Procedures, Resource Syncs, moves and plugin deployments (such as Pangolin connectors).
- **Compose:** a deployment checks every Compose file it uses (the definition, extra files or host files), with the stack's env file and bound variables substituted, and fails before Compose runs. Each file is checked on its own, so an override cannot hide a setting in another file.
- **Terminals:** opening a terminal or running a command answers 403.

Existing containers keep running. Replacing one whose configuration breaks a restriction is refused until the restriction is lifted or the setting removed. Restrictions apply to Docker environments only; changing them is recorded in Activity.

Limits: Compose `extends` and `include` targets outside the checked files are not read, and variables that Compose would take from Core's own process environment are treated as unset.
