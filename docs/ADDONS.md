# Core add-ons

Core add-ons are optional services that WeManageIt can deploy and use directly, such as VictoriaMetrics for long-term metrics or ntfy for push notifications to phones. A fresh install needs nothing beyond Postgres. Add-ons are for instances that outgrow it, or that want a feature only a dedicated service gives. Elasticsearch and OpenSearch are not add-ons, and no add-on is ever required. Valkey, once an add-on, is built into Core ([retired](#valkey-retired-built-into-core)).

They are listed in **Integrations → Marketplace → Core Add-Ons**, and in their own section at the end of **Discover**. That section is separate from the plugin shelves.

## Add-ons are not plugins

| | Plugin | Core add-on |
|---|---|---|
| What it is | Code that manages an **outside product**, such as Mailcow, Cloudflare or Proxmox Backup Server | A **service Core runs and uses itself**, such as a metrics store, a push server or an S3 store |
| What it adds | An Integrations page, actions, alerts and identity alignment for that product | A capability of Core: storage, notifications, pooling, protection |
| Where it runs | Handlers run in Core's sandbox. The product already exists somewhere | A Compose stack on one of your servers, deployed by Core |
| Where it comes from | Signed catalogs and uploaded bundles, reviewed before install | A catalog checked into WeManageIt itself (`internal/modules/addons/catalog`), versioned with Core |
| Trust | Official, private, community or local | Always part of Core: images pinned by digest and reviewed with each Core release |
| How it looks | Cyan cards with a trust badge and a publisher | Pink cards with a left edge and a **Core add-on** badge. Detail pages say "This is a Core add-on, not a plugin" |

A plugin can depend on an add-on. For example, Remote Access opens RDP and VNC desktops through an installed **guacd**, and the Guacamole and Authentik RAC plugins are planned to use it instead of each shipping their own. Core runs guacd without Linux capabilities and with no-new-privileges.

## The catalog

| Add-on | What it improves | Footprint (approx.) | Core uses it |
|---|---|---|---|
| [VictoriaMetrics](https://victoriametrics.com/products/open-source/) | Long-term metrics and PromQL | 0.5 vCPU, 150–500 MB | **Today**: the metrics store under **Observe → Telemetry Storage** ([Observability](OBSERVABILITY.md)), for dashboards and metric alert rules over long ranges |
| [VictoriaLogs](https://docs.victoriametrics.com/victorialogs/) | Log search at scale; a lightweight alternative to Elasticsearch or OpenSearch | 0.5 vCPU, 200–500 MB | **Today**: the log store under **Observe → Telemetry Storage**, read by Explore, log panels, log alert rules and [Search](SEARCH.md); Core's own logs through OpenTelemetry export |
| [VictoriaTraces](https://docs.victoriametrics.com/victoriatraces/) | Trace storage, with a Jaeger-compatible query API | 0.5 vCPU, 200–500 MB | **Today**: the trace store under **Observe → Telemetry Storage** (experimental; Jaeger is the stable choice); Core's own traces through OpenTelemetry export |
| [Jaeger](https://www.jaegertracing.io/) | Trace storage (Jaeger v2 with local Badger storage) beyond what Postgres keeps comfortably | 0.5 vCPU, 200–600 MB | **Today**: the stable trace store under **Observe → Telemetry Storage**, and a Jaeger data source |
| [Alloy Gateway](https://grafana.com/oss/alloy-opentelemetry-collector/) | OpenTelemetry over gRPC and HTTP, network syslog, and StatsD and Graphite listeners, into Observe, with batching and memory limits in front of Core | 0.25–1 vCPU, 100–400 MB | **Today**: WeManageIt writes its configuration and issues its token; **Observe → Ingestion → Collectors** shows it, and Core passes OTLP over gRPC at its own address to it; StatsD and Graphite listeners are defined under **Push Sources** and get their own tokens ([Observability](OBSERVABILITY.md#collectors)) |
| [Pyroscope](https://grafana.com/oss/pyroscope/) | Continuous profiling: flame graphs of where services spend CPU and memory | 0.25–1 vCPU, 300 MB–1 GB | **Today**: the profile store behind **Observe → Profiles** ([Observability](OBSERVABILITY.md#profiles)) |
| [Alloy Profiler](https://grafana.com/docs/alloy/latest/reference/components/pyroscope/pyroscope.ebpf/) | eBPF CPU profiles of every process on a Server, and pprof scrapes of labelled containers. **Privileged** | 0.1–0.5 vCPU, 100–256 MB | **Today**: WeManageIt writes its configuration and issues its Server-bound token ([Observability](OBSERVABILITY.md#profiles)) |
| [Renderer](https://github.com/chromedp/docker-headless-shell) | A headless Chromium that draws dashboards and panels as PNG and PDF | 0.5–2 vCPU while drawing, 200 MB–1 GB | **Today**: **Share → Image or PDF** on a dashboard or panel, when rendering is allowed ([Dashboards](DASHBOARDS.md#images-and-pdf)). Core lets the browser load only Core's own pages. **Browser Journeys** can use it as their [runner](JOURNEYS.md#browser-runner) |
| [ntfy](https://ntfy.sh/) | Phone push for alerts and on-call | 0.1 vCPU, 30–100 MB | **Today**: the ntfy Alerter kind, and personal on-call contact methods whose pages carry an Acknowledge button ([Incidents and on-call](INCIDENTS.md#paging)) |
| [Apprise API](https://appriseit.com/) | One gateway to over 100 notification services (Matrix, Signal, Teams, Gotify, Pushover, email and more) | 0.1 vCPU, 100–200 MB | **Today**: the Apprise Alerter kind, and personal Apprise contact methods for on-call pages ([Apprise](#apprise)) |
| [Garage](https://garagehq.deuxfleurs.fr/) | A local S3 target for backups, the log archive and Automation object storage | 0.25 vCPU, 100–300 MB | **Today**: every S3 setting in Core takes a custom endpoint |
| [PgBouncer](https://www.pgbouncer.org/) | Postgres connection pooling for HA and many workers | 0.1 vCPU, 10–50 MB | **Today**: in **session** mode, by pointing `DATABASE_URL` at it |
| [guacd](https://guacamole.apache.org/) | A browser RDP and VNC gateway | 0.25 vCPU, plus 50–150 MB per desktop | **Partial**: [Remote Access](REMOTE-ACCESS.md#graphical-sessions) opens RDP and VNC desktops through it; Guacamole and Authentik RAC plugins planned. Runs alone on an internal Docker network with no published port; install it on Core's own server |
| [Ollama](https://ollama.com/) | Local AI models for the assistant and Flows | 4+ vCPU or a GPU, 8–16 GB. **Heavy and opt-in** | **Today**: [AI Local Models](AI-LOCAL-MODELS.md#deploy-ollama) deploys it and uses it as a provider |
| [CrowdSec Traefik bouncer](https://www.crowdsec.net/) | Protects WeManageIt's sign-in and API in front of Core | 0.25 vCPU, 100–250 MB | **Today**: as a ForwardAuth middleware on the Traefik router that serves WeManageIt. To read and act on CrowdSec on your Servers, see [CrowdSec](CROWDSEC.md) |
| [Valkey](https://valkey.io/) | **Retired: built into Core.** Core runs its own Valkey ([CACHE.md](CACHE.md)) | Listed only while an older installation exists | **No**: it cannot be installed; existing installations keep running until you uninstall them ([below](#valkey-retired-built-into-core)) |
| [Meilisearch](https://www.meilisearch.com/) | An optional search engine, only if Postgres full-text search is not enough | 0.5 vCPU, 256 MB–2 GB. **Opt-in** | **No**: the [search design](design/search.md) keeps search in Postgres and rejects a Meilisearch backend |
| [OpenBao](https://openbao.org/) | Keeps secrets out of WeManageIt, read by reference | 0.25 vCPU, 100–300 MB | **Today**: the default backend for `bao://` references in Shared Values, Stack env, Action and Procedure inputs, plugin settings and connection resources ([OpenBao](#openbao)) |
| [step-ca](https://smallstep.com/docs/step-ca/) | Agent certificates from a dedicated authority, and SSH Logins with short-lived certificates | 0.1 vCPU, 30–80 MB | **Today**: agents' mTLS certificates and Terminals' SSH Login ([step-ca](#step-ca)) |
| [Suricata](https://suricata.io/) | A passive network sensor on one Server: alerts by signature, flows, DNS, TLS and HTTP records. **Privileged** (host network, NET_ADMIN and NET_RAW); it blocks nothing | 0.5–2 vCPU, 500 MB–1.5 GB | **Today**: the **Intrusion Detection** tab of [Firewall Management](FIREWALL.md#intrusion-detection), and rule sets applied through its guarded path |
| [Zeek](https://zeek.org/) | A passive network sensor on one Server: DNS, TLS and HTTP logs. **Privileged** (host network, NET_ADMIN and NET_RAW); it blocks nothing | 0.25–1 vCPU, 200–600 MB | **Today**: records, TLS fingerprints and DNS anomalies in the **Intrusion Detection** tab of [Firewall Management](FIREWALL.md#intrusion-detection) |
| [Registry](https://zotregistry.dev/) (zot) | A private container registry that cleans up old images and scans what it holds for known vulnerabilities | 0.1 vCPU, 1 vCPU while scanning, 100–300 MB, up to 2 GB while scanning | **Today**: saved under [Registries](REGISTRIES.md) by itself, for pulls, Stacks and image builds, with scan results beside its tags ([Registry](#registry)) |

Each card shows its integration state honestly:

- **Used by Core today**: the add-on works with Core now.
- **Partly used by Core**: some features use it now, and more are planned.
- **Core integration planned**: no Core feature uses it yet. The card links the design.
- **Not used by Core**: install it only for your own use.

An add-on's page lists the Core features that use it under **Used By**, each marked **Today** or **Planned**. Under **Connect It** are the steps and addresses that point Core at an installation. For Garage that is the S3 endpoint, region and path-style addressing. For the VictoriaMetrics, VictoriaLogs, Jaeger and VictoriaTraces stores it is choosing the installation under **Observe → Telemetry Storage**; VictoriaLogs and VictoriaTraces also give the endpoint for **Settings → Observability → OpenTelemetry**.

### Apprise

The Apprise add-on runs [Apprise API](https://github.com/caronc/apprise-api) 2.0.2 with authentication turned on. Its user is `wmi`, with a generated admin password you can read in the stack definition. Health checks sign in with it as well. Saved configurations stay in the `config` volume, attachments are off and Apprise does not follow redirects.

1. Open `http://<server>:8000/cfg/alerts`, sign in, and save your Apprise URLs under the key `alerts`. Tag them (`devops`, `oncall`) if different people or rules should reach different services.
2. In **Alerts → Alerters → New → Apprise**, enter the address `http://wmi:<password>@<server>:8000/notify/alerts`. Add a tag if you want to send to some of the saved URLs only.
3. People add their own Apprise contact method under **Incidents → My On-Call**, with the same kind of address (their own key, or a tag) or `/notify` with their own Apprise URLs. Contact methods refuse private addresses, so an administrator adds the server to the private hosts in **Incidents → Settings**.

You don't need the add-on to use Apprise. The Alerter and contact methods accept any Apprise API server's address, and the same address rules apply. See [Alerts](ALERTS.md#destinations) and [Incidents and on-call](INCIDENTS.md#paging).

### Registry

The Registry add-on runs [zot](https://zotregistry.dev/), a small registry for container images, on one of your Servers. Docker only pushes and pulls over https, so it needs an address of its own on your reverse proxy, such as `https://registry.example.com`, without a limit on the size of uploads.

Installing it saves the registry with its account (`wemanageit`, with a generated password) under **Integrations → Registries** for every Server, unless that address is saved there already. Uninstalling removes that entry again. Nobody can pull or push without signing in.

**Clean-up** is off until you choose it in the add-on's settings. zot then runs it every hour. A tag stays when any of these is true, and goes otherwise:

- it is one of the **Tags always kept** (`latest, stable, v*` by default; `*` stands for anything);
- it is among the **Newest tags kept** of its repository (10);
- it was pushed or pulled within the **Days a tag is kept** (90).

An image whose tag moved on to a newer one stays for the **Days an untagged image is kept** (7). Signatures, attestations and component lists do not count as tags, and signatures go with their image. Choose **Preview** first: the container's log then names each tag that would go (`"decision":"delete"`), and nothing is deleted. A deleted image cannot be brought back, so keep the tags your Stacks run among those that always stay.

**Scans** use the public [Trivy](https://trivy.dev/) database, which zot downloads once a day from `ghcr.io`. Nothing about your images leaves the Server. Browse the registry under Registries to see, beside each tag, the vulnerabilities found and the versions that fix them. An image shows as waiting until its first scan. This is separate from [Vulnerabilities](VULNERABILITIES.md), which looks at what your Servers run.

## Installing

Administrators install an add-on from its page:

1. Choose a Docker server.
2. Choose a stack name (default `wmi-<id>`).
3. Fill in the settings.

Every add-on publishes its ports on `127.0.0.1` by default. Nothing is exposed until you choose an address, and the server's private address is usually right.

**Resource limits.** Every add-on except Ollama caps each of its containers: **Memory limit** (such as `512m` or `1g`) and **CPU limit** (such as `0.5`) are settings you can change at install, and the number of processes is fixed. They become Compose `mem_limit`, `cpus` and `pids_limit`. The defaults sit above each add-on's footprint.

**Settings WeManageIt fills in.** Some add-ons take values only Core can make, such as the Alloy Gateway's configuration and ingest token. These are not shown in the form and cannot be entered; Core creates them at install and stores them sealed like any other value. If the install fails, what Core created is removed again.

**Privileged add-ons.** The Alloy Profiler runs privileged with the host's processes and network, because eBPF profiling needs it. Its page says so, and installing it asks you to confirm your sign-in.

The install is an ordinary application deployment. It uses the same path as a template ([TEMPLATES.md](TEMPLATES.md)):

- **Rendering**: values are substituted inside YAML scalars, so a value cannot change the document's structure.
- **Governance**: enforced policies of the server's groups check the rendered definition. A blocked install fails with the policy's findings.
- **Secrets**: the values are sealed with the vault in the deployment, and the stack definition is sealed too. Secrets left empty are generated: random hex, for example Garage's RPC secret and admin token, Meilisearch's master key and CrowdSec's bouncer key. They are never returned by the API or shown in the browser. The audit trail's copy of the request redacts `values`.
- **Execution**: the deployment runs as a stack execution, visible in **Executions**. The stack appears in **Compose Stacks** like any other.
- **Audit**: installs are audited as `addon.install`, in-place updates as `addon.update` (with the names of the settings changed) and uninstalls as `addon.uninstall`.

Add-on templates cannot be deployed through `POST /api/templates/deploy` or added to a template catalog. Operators therefore cannot self-serve them. Installing and uninstalling are for administrators only.

To require a step-up for installs, add `POST /api/addons/{id}/install` (and `DELETE /api/addons/{id}/installations/{installation}`) to the step-up operations in **Security & Access → Identity & Access → Security Policy → Step-Up**.

## Status

Each installation has a status:

| Status | Meaning |
|---|---|
| Installing | The deploy execution is queued or running, or containers are starting |
| Running | Every container is running and passes its health check |
| Unhealthy | The deploy execution failed, or a container is stopped, restarting or failing its health check |
| Installed | Deployed, but no containers are running, or the server could not be read |
| Waiting for approval | Reserved for deployments that need approval |

A card shows the most pressing status of its installations, or **Not installed**.

Status comes from the deploy execution and the stack's containers, read through the server's agent or Docker API for at most 5 seconds. Core makes no outbound health requests to the add-on's ports. A future check that does must go through the SSRF guard (`internal/probe/guard.go`).

## Valkey: retired, built into Core

The Valkey add-on is **retired**: Valkey is built into Core. Core requires a Valkey of its own, set with `VALKEY_ADDR` or `VALKEY_URL` and deployed beside it by every install path ([CACHE.md](CACHE.md)), and always uses it for the state its replicas share. The add-on can no longer be installed (`POST /api/addons/valkey/install` answers 410), and its page no longer has a **Use for Core** panel. **Infrastructure → Databases → Core's Own** shows Core's Valkey: its address, memory against the limit, clients and a live view ([DATABASES.md](DATABASES.md)).

### What Core uses Valkey for

| Area | With Valkey | While it is unreachable |
|---|---|---|
| Sign-in rate limits (the per-address limits on sign-in, passkeys, password reset, invitations, federation and step-up) | Counted once for every Core, in a sliding window on Valkey's clock. Each Core's own count still applies | Each Core counts alone. The per-account failure counter and lockout were already shared in Postgres |
| Live updates after API writes | Published through Valkey to every Core's open pages | Published with Postgres `NOTIFY` |
| Execution wake-ups | Queuing an execution wakes the dispatcher at once | The dispatcher finds it at its next poll |
| Each Server's last known state | The state cache ([CACHE.md](CACHE.md)) | Pages read Servers live |

Some state stays where it is:

- **Live updates from background writes** (executions, remediation plans and runs, findings) are still published by Postgres triggers, because `NOTIFY` is transactional: a rolled-back change publishes nothing.
- **Executions queued inside another module's transaction** (for example a webhook delivery recorded with its execution) wait for the dispatcher's next poll, since Core cannot publish after a transaction it does not own commits.
- **Other in-process limiters** (audit denials, trigger, web view and status preview limits, agent and plugin limits) are per Core.

Delivery through Valkey is at most once. Whenever a Core's subscription starts, stops or is down, that Core's open pages are told to refetch, so nothing they show stays stale. When any command to Valkey fails, the Core stops using it at once and checks again; it uses Valkey again once it answers and the subscription is back. Keys and channels start with `wmi:<schema>:`, so several WeManageIt instances can share one server.

### Existing installations

An installation made before the add-on was retired is not touched:

- It **keeps running**. The catalog still lists the add-on while it has an installation, marked **Retired: Built into Core**, and its page shows the installation with **Change Settings** and **Uninstall**.
- **Nothing is removed automatically.** Uninstalling stops the Stack and keeps its `data` volume, as for every add-on.
- **If Core uses it.** An earlier **Use for Core** setting no longer applies, because Core always uses its own Valkey. But if Core's `VALKEY_ADDR` (or `VALKEY_URL`) points at the add-on's installation, Core depends on it like on any Valkey: check the address under **Databases → Core's Own** first. To move Core to a Valkey of its own, add the `valkey` service from the Compose file of your install path (or let an in-app upgrade add one, [UPGRADES.md](UPGRADES.md#valkey-and-in-app-upgrades)), point `VALKEY_ADDR` and the password at it, and recreate Core. Then uninstall the add-on. Core's Valkey keeps nothing on disk, so nothing needs copying: the state cache and rate limit windows refill on their own.

A Core started without a Valkey of its own (only tests do this) still reads the stored **Use for Core** setting (`GET` and `PUT /api/addons/valkey/core`), so a setting saved before keeps working there.

## Retired add-ons

An add-on that WeManageIt no longer offers is **retired** rather than removed from the catalog, so installations made before stay manageable. Its entry carries `retired`, a short reason (such as `Built into Core`), and its integration state is **Not used by Core**. A retired add-on:

- cannot be installed (`410`);
- is listed only while it has installations, with a **Retired** mark on its card and page and no **Install** button;
- keeps its installations running until an administrator uninstalls them, and keeps their volumes after that.

Retired today: **Valkey** (built into Core).
## step-ca

[step-ca](https://smallstep.com/docs/step-ca/) gives WeManageIt its own certificate authority, apart from Core. Core uses it for two things:

- **Agent certificates.** Each Server's agent proves who it is to Core with a certificate. Without step-ca, Core's built-in authority issues them.
- **SSH Logins.** A Terminal can log in to a Server's sshd as a Unix user, with a certificate that lasts 5 minutes. Core is the SSH client, through the agent; the private key never leaves Core.

[Teleport](TELEPORT.md) is a separate, optional access path: it connects your own Teleport cluster and does not need step-ca.

### Setting it up

1. Install step-ca from **Marketplace → Core Add-Ons**. **Address** is the name or address Core reaches it at. Keep **Listen address** on 127.0.0.1 when Core reaches it through the Server's agent.
2. On its page, under **Set Up step-ca**, choose **Initialise**. Core reads the authority's certificates from the container, writes step-ca's configuration with Core's own two provisioners, and restarts it. It asks you to sign in again first.
3. Save the **Recovery Kit**. It is shown once: the password that unlocks the authority's keys in a backup of the add-on's volume, the root's fingerprint and the SSH authority keys. Back up the volume as well.
4. Under **Use For**, turn on **Agent certificates**, **SSH Logins** or both, and save. Saving asks you to sign in again too.

**Core Reaches step-ca** directly at its address, or **through the Server's agent**. The second needs the agent's `-tunnel` option (`install.sh --ssh-certificates` sets it).

If you rotate the intermediate inside step-ca, choose **Trust the New Intermediate** on its page. Core then trusts the new intermediate alongside the old one.

### Moving Servers to step-ca

Turning on agent certificates first makes Core trust step-ca's root and intermediate. Servers keep connecting with their current certificate. Each Server gets a step-ca certificate at its next renewal, once every Core has loaded the new authorities (within a minute). **Move All Servers** or **Move Servers by Tag** asks them to renew at their next hourly check. Agents older than this release renew only in their certificate's last 7 days.

**Settings → Security → Agent Certificates** lists the trusted authorities and how many Servers hold a certificate from each. Once no Server needs the built-in authority, **Retire** it. Core refuses while a Server still holds an unexpired certificate from it. After that, a renewal while step-ca is down fails and raises an alert; there is no fallback. **Trust Again** undoes a retirement.

Agent certificates last 30 days by default (14 to 30). **Renewal Grace** lets a Server that was switched off past its certificate's expiry renew with it for that many days, if it is not revoked and the certificate is its newest. It is off (0) by default.

Revoking or removing a Server refuses its certificates at once in Core, and Core reports them to step-ca too.

### SSH Logins

1. On each Server, run the installer with `--update-options --ssh-certificates` (and the Server's other options). sshd then trusts WeManageIt's SSH certificates, through `/etc/ssh/sshd_config.d/50-wemanageit.conf`. The installer checks the configuration with `sshd -t` and puts it back when sshd refuses it. The Server's own keys and `authorized_keys` keep working. New Servers can get it from **Add Server → SSH certificates**.
2. In **Terminals → SSH Logins**, add rules: a user, a group or a role may log in as given Unix users, on every Server or on Servers with given tags. `root` is allowed only where a rule names it. A rule can ask people to sign in again first.
3. On **Servers**, choose **SSH Certificates → Set Up SSH Certificates** for the Server. Core gets it a host certificate and writes the logins the rules allow there. Core renews host certificates with a third of their 30 days left, and writes rule changes within a minute.
4. **New Terminal → On the Server → Log In As** offers the logins you may use.

Core checks the Server's host certificate, and falls back to the host key it pinned at setup. The user certificate allows a terminal only (no forwarding) and only from the Server itself. Its key ID, `wmi:<user>:<terminal>`, appears in the Server's own sshd log.

**Require SSH Login** on a Server refuses host shells there, so every terminal runs as a Unix user a rule allows. Open host shells close.

### Alerts

Core raises Instance health alerts when:

- step-ca has not answered for 5 minutes (warning).
- A Server's agent certificate expires within 3 days (critical): renewals are failing.
- Host certificates expire within 3 days (warning).

## Changing settings in place

**Change Settings** on an installation redeploys the same stack with the settings you change and the add-on's current definition and pinned image, so a WeManageIt upgrade that moves an add-on to a newer image reaches it this way too. Fields left empty keep what the installation has; secrets WeManageIt generated stay. The stack restarts, so it misses data for a few seconds, and its volumes are kept. For the Alloy Gateway, WeManageIt writes its configuration again (for example with a new syslog setting or StatsD listener, or the profile collection a gateway installed before profiling lacks), issues it new tokens and lets the old ones expire 15 minutes later, so the running gateway keeps sending until the redeploy replaces it and the old tokens stop even if the redeploy fails. OpenBao has its own lifecycle and is not updated this way. API: `PUT /api/addons/{id}/installations/{installation}` with `values`.

## Uninstalling

**Uninstall** takes the stack down (Compose down) and forgets it. Volumes are kept, so installing again with the same stack name picks up the data. Core features you pointed at the add-on stop working until you point them elsewhere. What Core issued for the add-on, such as the Alloy Gateway's ingest token, is revoked.

## OpenBao

[OpenBao](https://openbao.org/) is the community fork of HashiCorp Vault. Installed as an add-on, it becomes the default place for secrets that WeManageIt reads by reference, `bao://<mount>/<path>#<key>`, instead of storing them. The design and its decisions are in [design/openbao.md](design/openbao.md).

### Setting it up

1. Install it on a Docker server. **Listen address** and **Address Core uses** default to `127.0.0.1`. When Core runs on another machine, use the server's private address. Core generates a TLS certificate for that address, mounts it into the container and pins it: Core trusts only that certificate for this backend.
2. When the installation is running, choose **Initialise OpenBao** in its panel on the add-on page. Core then does the following:
   - Initialises OpenBao with 5 unseal keys, any 3 of which unseal it, and stores them sealed with Core's master key before anything else.
   - Unseals OpenBao.
   - Enables a KV version 2 store at `secret/`, AppRole sign-in and an audit log to the container's output.
   - Writes the `wmi-core` policy (create, read, update and delete under `secret/`, so that [secrets can be kept there](SECRETS.md#where-a-secret-is-kept)) and creates Core's AppRole.
   - Creates a snapshot token that may only take raft snapshots.
   - Registers OpenBao as the Secret Backend `openbao`. It becomes the default unless another backend already is.
   - Revokes the root token.
3. Store the **recovery kit**. It is shown once: it lists the 5 unseal keys, hidden until you choose **Show Keys**, with **Copy** and **Download**. You must tick that you stored the keys before the dialog closes. Keep the kit offline, apart from WeManageIt's backups.
4. In **Integrations → Shared Configuration → Secret Backends**, choose which workspaces may use `openbao`. Each workspace can get a path prefix, such as `secret/team-a`. Administrators may always use it.

If something fails after OpenBao was initialised, the dialog still shows the kit, with a warning that says what to finish. The keys are never put in an error message.

### Sealed and unsealed

OpenBao starts **sealed** after every restart, so it cannot be read until it is unsealed. Core unseals it in three ways:

- **At once on a read.** When a deploy or run reads a sealed OpenBao, Core unseals it once and reads again.
- **From the watcher.** The leader Core checks every installation every 30 seconds and unseals any sealed one.
- **Unseal Now** in the panel.

Each unseal is audited as `addon.openbao.unseal`, by the actor `WeManageIt`. If an installation stays sealed or unreachable for 5 minutes, Core raises a critical alert of type **Secrets backend needs attention**. The alert resolves when the installation is unsealed again.

If Core's keys cannot unseal OpenBao, for example after a restore onto another Core, use **Unseal with the recovery kit** in the panel. Enter one key at a time. Each key goes to OpenBao and is never stored; the panel shows how many of the 3 have been given.

Reads **fail closed**. A deploy or run that needs a sealed or unreachable OpenBao fails with an error that names the backend and where to unseal it. It never goes on with an empty value.

### Backup and restore

**Protect with Backups** in the panel creates a backup policy. The policy's container source runs `bao operator raft snapshot save` inside the OpenBao container, using the snapshot token, and then backs up the container's data, snapshot included. Choose a repository and a schedule: every hour, every 6 hours or daily.

Snapshots are encrypted by OpenBao. A restore needs both the snapshot and the unseal keys. Core keeps the keys of each installation, by server and Stack name, even after an uninstall, and the recovery kit is your copy.

To restore:

1. Restore the backup in place from **Backups → Recovery**, onto the same server and Stack name.
2. Start the Stack. If this Core initialised it, the watcher unseals it. Otherwise, unseal it with the recovery kit.
3. If OpenBao does not start cleanly from the copied data, restore from the snapshot inside it:
   - Generate a temporary root token with the recovery kit: `bao operator generate-root`.
   - Run `bao operator raft snapshot restore -force /openbao/file/snapshots/wmi.snap` in the container.
   - Revoke the temporary token.

### Changing settings in place

**Change Settings** on an installation redeploys the same stack with the settings you change and the add-on's current definition and pinned image, so a WeManageIt upgrade that moves an add-on to a newer image reaches it this way too. Fields left empty keep what the installation has; secrets WeManageIt generated stay. The stack restarts, so it misses data for a few seconds, and its volumes are kept. For the Alloy Gateway, WeManageIt writes its configuration again (for example with a new syslog setting or StatsD listener, or the profile collection a gateway installed before profiling lacks), issues it new tokens and lets the old ones expire 15 minutes later, so the running gateway keeps sending until the redeploy replaces it and the old tokens stop even if the redeploy fails. OpenBao has its own lifecycle and is not updated this way. API: `PUT /api/addons/{id}/installations/{installation}` with `values`.

## Uninstalling OpenBao

Uninstalling removes its Secret Backend, so `bao://` references fail until it is back. The data volume and Core's copy of the keys are kept. Installing again on the same server with the same Stack name brings the secrets back, and Core unseals them.

## API

| Method | Path | |
|---|---|---|
| GET | `/api/addons` | The catalog with its version, each entry's installations and status |
| GET | `/api/addons/{id}` | One entry |
| POST | `/api/addons/{id}/install` | `{environmentId, name, values}` → the installation (202); 410 for a retired add-on |
| DELETE | `/api/addons/{id}/installations/{installation}` | Uninstall |
| GET | `/api/addons/valkey/core` | Core's Valkey: this Core's connection, memory and connected Cores (`configured: true`), and the retired add-on's stored setting |
| PUT | `/api/addons/valkey/core` | `{enabled, installation, address}`: the retired add-on's **Use for Core**, only for a Core without its own Valkey (otherwise 409) |
| GET | `/api/addons/openbao/installations/{installation}/status` | An OpenBao installation's state, keys, backend and snapshot source |
| POST | `/api/addons/openbao/installations/{installation}/init` | Initialise; answers with the recovery kit, once |
| POST | `/api/addons/openbao/installations/{installation}/unseal` | `{}` for Unseal Now with Core's keys, or `{share}` for one recovery-kit key |
| GET | `/api/addons/step-ca/status` | step-ca's state, authorities, SSH hosts and how many Servers have moved |
| POST | `/api/addons/step-ca/initialise` | Initialise; answers with the recovery kit, once |
| PUT | `/api/addons/step-ca/settings` | `{useAgents, useSsh, agentLifetimeDays, access, address}` |
| POST | `/api/addons/step-ca/intermediate` | Trust step-ca's new intermediate alongside the old one |

All of these are for administrators. Unseal keys are redacted from the audit trail. See [openapi.json](openapi.json).

## Adding an add-on

An entry is a folder in `internal/modules/addons/catalog/<id>/` that holds two files:

- `addon.json`: name, summary, what it improves, footprint, `limits` (memory, cpus, pids), upstream and source links, license, version, integration, connect steps, parameters, the password parameters to generate (`secrets`, with how many random bytes each gets), and the parameters Core provides (`provided`, filled in by a Core feature registered in `addons.Module.Provide`). Optional: `optIn` and `heavy` (not suggested by default), `privileged` (installing asks for a fresh sign-in), and `lifecycle` with `managed`, the setup Core runs after the install (such as `openbao`) and the parameters it fills.
- `compose.yaml`: the Compose definition.

List the id in `catalog/index.json` and raise its `version`.

Core refuses to start, and the unit tests fail, when an entry has any of these problems:

- An image is not pinned as `name:tag@sha256:<digest>`.
- A link is not https.
- A planned integration names no features.
- A generated secret is not a password parameter.
- Limits are out of range, or a provided parameter has a default or is required.
- The definition does not render with its defaults.

Resolve digests from the registry for the multi-architecture index, not one platform's manifest.
