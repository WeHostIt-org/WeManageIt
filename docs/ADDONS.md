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
| [Apprise API](https://appriseit.com/) | One gateway to over 100 notification services (Matrix, Signal, Teams, Gotify, Pushover, email and more) | 0.1 vCPU, 100–200 MB | **Today**: the Apprise Alerter kind, and personal Apprise contact methods for on-call pages ([Apprise](#apprise)) |
| [Garage](https://garagehq.deuxfleurs.fr/) | A local S3 target for backups, the log archive and Automation object storage | 0.25 vCPU, 100–300 MB | **Today**: every S3 setting in Core takes a custom endpoint |
| [PgBouncer](https://www.pgbouncer.org/) | Postgres connection pooling for HA and many workers | 0.1 vCPU, 10–50 MB | **Today**: in **session** mode, by pointing `DATABASE_URL` at it |
| [guacd](https://guacamole.apache.org/) | A browser RDP and VNC gateway | 0.25 vCPU, plus 50–150 MB per desktop | **Planned**: Guacamole and Authentik RAC plugins |
| [Ollama](https://ollama.com/) | Local AI models for future AI features | 4+ vCPU or a GPU, 8–16 GB. **Heavy and opt-in** | **Planned**: no design yet |
| [CrowdSec Traefik bouncer](https://www.crowdsec.net/) | Protects WeManageIt's sign-in and API in front of Core | 0.25 vCPU, 100–250 MB | **Today**: as a ForwardAuth middleware on the Traefik router that serves WeManageIt |
| [Meilisearch](https://www.meilisearch.com/) | An optional search engine, only if Postgres full-text search is not enough | 0.5 vCPU, 256 MB–2 GB. **Opt-in** | **No**: the [search design](design/search.md) keeps search in Postgres and rejects a Meilisearch backend |

Each card shows its integration state honestly:

- **Used by Core today**: the add-on works with Core now.
- **Partly used by Core**: some features use it now, and more are planned.
- **Core integration planned**: no Core feature uses it yet. The card links the design.
- **Not used by Core**: install it only for your own use.

An add-on's page lists the Core features that use it under **Used By**, each marked **Today** or **Planned**. Under **Connect It** are the steps and addresses that point Core at an installation. For Garage that is the S3 endpoint, region and path-style addressing. For the VictoriaMetrics, VictoriaLogs, Jaeger and VictoriaTraces stores it is choosing the installation under **Observe → Telemetry Storage**; VictoriaLogs and VictoriaTraces also give the endpoint for **Settings → OpenTelemetry**.

### Apprise

The Apprise add-on runs [Apprise API](https://github.com/caronc/apprise-api) 2.0.2 with authentication turned on. Its user is `wmi`, with a generated admin password you can read in the stack definition. Health checks sign in with it as well. Saved configurations stay in the `config` volume, attachments are off and Apprise does not follow redirects.

1. Open `http://<server>:8000/cfg/alerts`, sign in, and save your Apprise URLs under the key `alerts`. Tag them (`devops`, `oncall`) if different people or rules should reach different services.
2. In **Alerts → Alerters → New → Apprise**, enter the address `http://wmi:<password>@<server>:8000/notify/alerts`. Add a tag if you want to send to some of the saved URLs only.
3. People add their own Apprise contact method under **Incidents → My On-Call**, with the same kind of address (their own key, or a tag) or `/notify` with their own Apprise URLs. Contact methods refuse private addresses, so an administrator adds the server to the private hosts in **Incidents → Settings**.

You don't need the add-on to use Apprise. The Alerter and contact methods accept any Apprise API server's address, and the same address rules apply. See [Alerts](ALERTS.md#destinations) and [Incidents and on-call](INCIDENTS.md#paging).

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

## API

| Method | Path | |
|---|---|---|
| GET | `/api/addons` | The catalog with its version, each entry's installations and status |
| GET | `/api/addons/{id}` | One entry |
| POST | `/api/addons/{id}/install` | `{environmentId, name, values}` → the installation (202) |
| DELETE | `/api/addons/{id}/installations/{installation}` | Uninstall |

All four are for administrators. See [openapi.json](openapi.json).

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
