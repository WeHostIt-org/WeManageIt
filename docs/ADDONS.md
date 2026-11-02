# Core add-ons

Core add-ons are optional services that WeManageIt can deploy and use directly, such as VictoriaMetrics for long-term metrics or ntfy for push notifications to phones. A fresh install needs nothing beyond Postgres. Add-ons are for instances that outgrow it, or that want a feature only a dedicated service gives. Redis, Elasticsearch and OpenSearch are not add-ons and are never required.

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

A plugin can depend on an add-on. For example, the Guacamole and Authentik RAC plugins are planned to use an installed **guacd** instead of each shipping their own.

## The catalog

| Add-on | What it improves | Footprint (approx.) | Core uses it |
|---|---|---|---|
| [VictoriaMetrics](https://victoriametrics.com/products/open-source/) | Long-term metrics and PromQL | 0.5 vCPU, 150–500 MB | **Today**: the metrics store under **Observe → Telemetry Storage** ([Observability](OBSERVABILITY.md)), for dashboards and metric alert rules over long ranges |
| [VictoriaLogs](https://docs.victoriametrics.com/victorialogs/) | Log search at scale; a lightweight alternative to Elasticsearch or OpenSearch | 0.5 vCPU, 200–500 MB | **Today**: the log store under **Observe → Telemetry Storage**, read by Explore, log panels, log alert rules and [Search](SEARCH.md); Core's own logs through OpenTelemetry export |
| [VictoriaTraces](https://docs.victoriametrics.com/victoriatraces/) | Trace storage, with a Jaeger-compatible query API | 0.5 vCPU, 200–500 MB | **Today**: the trace store under **Observe → Telemetry Storage** (experimental; Jaeger is the stable choice); Core's own traces through OpenTelemetry export |
| [Jaeger](https://www.jaegertracing.io/) | Trace storage (Jaeger v2 with local Badger storage) beyond what Postgres keeps comfortably | 0.5 vCPU, 200–600 MB | **Today**: the stable trace store under **Observe → Telemetry Storage**, and a Jaeger data source |
| [ntfy](https://ntfy.sh/) | Phone push for alerts and on-call | 0.1 vCPU, 30–100 MB | **Today**: the ntfy Alerter kind, and personal on-call contact methods whose pages carry an Acknowledge button ([Incidents and on-call](INCIDENTS.md#paging)) |
| [Garage](https://garagehq.deuxfleurs.fr/) | A local S3 target for backups, the log archive and Automation object storage | 0.25 vCPU, 100–300 MB | **Today**: every S3 setting in Core takes a custom endpoint |
| [PgBouncer](https://www.pgbouncer.org/) | Postgres connection pooling for HA and many workers | 0.1 vCPU, 10–50 MB | **Today**: in **session** mode, by pointing `DATABASE_URL` at it |
| [guacd](https://guacamole.apache.org/) | A browser RDP and VNC gateway | 0.25 vCPU, plus 50–150 MB per desktop | **Planned**: Guacamole and Authentik RAC plugins |
| [Ollama](https://ollama.com/) | Local AI models for future AI features | 4+ vCPU or a GPU, 8–16 GB. **Heavy and opt-in** | **Planned**: no design yet |
| [CrowdSec Traefik bouncer](https://www.crowdsec.net/) | Protects WeManageIt's sign-in and API in front of Core | 0.25 vCPU, 100–250 MB | **Today**: as a ForwardAuth middleware on the Traefik router that serves WeManageIt |
| [Meilisearch](https://www.meilisearch.com/) | An optional search engine, only if Postgres full-text search is not enough | 0.5 vCPU, 256 MB–2 GB. **Opt-in** | **No**: the [search design](design/search.md) keeps search in Postgres and rejects a Meilisearch backend |
| [OpenBao](https://openbao.org/) | Keeps secrets out of WeManageIt, read by reference | 0.25 vCPU, 100–300 MB | **Today**: the default backend for `bao://` references in Shared Values, Stack env, Action and Procedure inputs, plugin settings and connection resources ([OpenBao](#openbao)) |

Each card shows its integration state honestly:

- **Used by Core today**: the add-on works with Core now.
- **Partly used by Core**: some features use it now, and more are planned.
- **Core integration planned**: no Core feature uses it yet. The card links the design.
- **Not used by Core**: install it only for your own use.

An add-on's page lists the Core features that use it under **Used By**, each marked **Today** or **Planned**. Under **Connect It** are the steps and addresses that point Core at an installation. For Garage that is the S3 endpoint, region and path-style addressing. For the VictoriaMetrics, VictoriaLogs, Jaeger and VictoriaTraces stores it is choosing the installation under **Observe → Telemetry Storage**; VictoriaLogs and VictoriaTraces also give the endpoint for **Settings → OpenTelemetry**.

## Installing

Administrators install an add-on from its page:

1. Choose a Docker server.
2. Choose a stack name (default `wmi-<id>`).
3. Fill in the settings.

Every add-on publishes its ports on `127.0.0.1` by default. Nothing is exposed until you choose an address, and the server's private address is usually right.

The install is an ordinary application deployment. It uses the same path as a template ([TEMPLATES.md](TEMPLATES.md)):

- **Rendering**: values are substituted inside YAML scalars, so a value cannot change the document's structure.
- **Governance**: enforced policies of the server's groups check the rendered definition. A blocked install fails with the policy's findings.
- **Secrets**: the values are sealed with the vault in the deployment, and the stack definition is sealed too. Secrets left empty are generated: random hex, for example Garage's RPC secret and admin token, Meilisearch's master key and CrowdSec's bouncer key. They are never returned by the API or shown in the browser. The audit trail's copy of the request redacts `values`.
- **Execution**: the deployment runs as a stack execution, visible in **Executions**. The stack appears in **Compose Stacks** like any other.
- **Audit**: installs are audited as `addon.install` and uninstalls as `addon.uninstall`.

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

## Uninstalling

**Uninstall** takes the stack down (Compose down) and forgets it. Volumes are kept, so installing again with the same stack name picks up the data. Core features you pointed at the add-on stop working until you point them elsewhere.

## OpenBao

[OpenBao](https://openbao.org/) is the community fork of HashiCorp Vault. Installed as an add-on, it becomes the default place for secrets that WeManageIt reads by reference, `bao://<mount>/<path>#<key>`, instead of storing them. The design and its decisions are in [design/openbao.md](design/openbao.md).

### Setting it up

1. Install it on a Docker server. **Listen address** and **Address Core uses** default to `127.0.0.1`. When Core runs on another machine, use the server's private address. Core generates a TLS certificate for that address, mounts it into the container and pins it: Core trusts only that certificate for this backend.
2. When the installation is running, choose **Initialise OpenBao** in its panel on the add-on page. Core then does the following:
   - Initialises OpenBao with 5 unseal keys, any 3 of which unseal it, and stores them sealed with Core's master key before anything else.
   - Unseals OpenBao.
   - Enables a KV version 2 store at `secret/`, AppRole sign-in and an audit log to the container's output.
   - Writes the `wmi-core` policy (create and read under `secret/`, never update or delete) and creates Core's AppRole.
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

Each unseal is audited as `addon.openbao.unseal`, by the actor `WeManageIt`. If an installation stays sealed or unreachable for 5 minutes, Core raises a critical alert of type **OpenBao sealed or unreachable**. The alert resolves when the installation is unsealed again.

If Core's keys cannot unseal OpenBao, for example after a restore onto another Core, use **Unseal with the recovery kit** in the panel. Enter one key at a time. Each key goes to OpenBao and is never stored; the panel shows how many of the 3 have been given.

Reads **fail closed**. A deploy or run that needs a sealed or unreachable OpenBao fails with an error that names the backend and where to unseal it. It never goes on with an empty value.

### Backup and restore

**Protect With Backups** in the panel creates a backup policy. The policy's container source runs `bao operator raft snapshot save` inside the OpenBao container, using the snapshot token, and then backs up the container's data, snapshot included. Choose a repository and a schedule: every hour, every 6 hours or daily.

Snapshots are encrypted by OpenBao. A restore needs both the snapshot and the unseal keys. Core keeps the keys of each installation, by server and Stack name, even after an uninstall, and the recovery kit is your copy.

To restore:

1. Restore the backup in place from **Backups → Recovery**, onto the same server and Stack name.
2. Start the Stack. If this Core initialised it, the watcher unseals it. Otherwise, unseal it with the recovery kit.
3. If OpenBao does not start cleanly from the copied data, restore from the snapshot inside it:
   - Generate a temporary root token with the recovery kit: `bao operator generate-root`.
   - Run `bao operator raft snapshot restore -force /openbao/file/snapshots/wmi.snap` in the container.
   - Revoke the temporary token.

### Uninstalling OpenBao

Uninstalling removes its Secret Backend, so `bao://` references fail until it is back. The data volume and Core's copy of the keys are kept. Installing again on the same server with the same Stack name brings the secrets back, and Core unseals them.

## API

| Method | Path | |
|---|---|---|
| GET | `/api/addons` | The catalog with its version, each entry's installations and status |
| GET | `/api/addons/{id}` | One entry |
| POST | `/api/addons/{id}/install` | `{environmentId, name, values}` → the installation (202) |
| DELETE | `/api/addons/{id}/installations/{installation}` | Uninstall |
| GET | `/api/addons/openbao/installations/{installation}/status` | An OpenBao installation's state, keys, backend and snapshot source |
| POST | `/api/addons/openbao/installations/{installation}/init` | Initialise; answers with the recovery kit, once |
| POST | `/api/addons/openbao/installations/{installation}/unseal` | `{}` for Unseal Now with Core's keys, or `{share}` for one recovery-kit key |

All of these are for administrators. Unseal keys are redacted from the audit trail. See [openapi.json](openapi.json).

## Adding an add-on

An entry is a folder in `internal/modules/addons/catalog/<id>/` that holds two files:

- `addon.json`: name, summary, what it improves, footprint, upstream and source links, license, version, integration, connect steps, parameters, and the password parameters to generate.
- `compose.yaml`: the Compose definition.

List the id in `catalog/index.json` and raise its `version`.

Core refuses to start, and the unit tests fail, when an entry has any of these problems:

- An image is not pinned as `name:tag@sha256:<digest>`.
- A link is not https.
- A planned integration names no features.
- A generated secret is not a password parameter.
- The definition does not render with its defaults.

Resolve digests from the registry for the multi-architecture index, not one platform's manifest.
