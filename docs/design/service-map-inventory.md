# Service map and inventory

> **Status:** Built (v1.20.0, merged in !198 with the other core features). User docs: [Inventory](../INVENTORY.md).

Status: **approved 2026-10-22**, with the decisions in [§15](#15-decisions). Built in phases (see [§12](#12-phases-and-merge-requests)); the Core features of this round are combined into one merge request.

**Goal.** WeManageIt already knows most of what an operator runs: servers, engines and clusters; containers, stacks, Swarm and Kubernetes workloads; Proxmox nodes and guests; websites and their domains; backup policies and repositories; uptime monitors; connection resources; and, through plugins, network gear, NAS pools, cloud instances and more. That knowledge sits in separate modules and pages. This design adds one **inventory** of all of it (a CMDB-lite), a **relationship graph** between the assets, **ownership, tags and criticality**, **hardware lifecycle and warranty**, an interactive **service map** with a health overlay, **blast-radius analysis** before disruptive actions, **change history** per asset, and **export and an API**. Plugins get an API to contribute assets and relationships.

Five rules shape the design:

1. **The inventory is a projection, not a second source of truth.** Each module stays the owner of its data. The inventory reads it through adapters, keeps a snapshot for the graph, search, history and export, and adds only what no module has: ownership, criticality, lifecycle, manual assets and manual edges. Changing a stack still happens in Stacks.
2. **You see only what you may read.** Every asset carries the permission that guards it. Lists, the graph, impact, export and history are filtered through the same `platform.Reaching` decision as the rest of the API. An edge to an asset you cannot read is not drawn.
3. **Discovered first, manual where needed.** Relationships come from data WeManageIt already has (Compose labels, policy rows, monitor resources, Proxmox volumes). People add what cannot be discovered, and suggested edges wait for a person to confirm them.
4. **Impact is shown, not enforced.** Blast radius is added to the confirmations and plans that already exist. It never replaces step-up, approvals or the reviewed-digest checks. An optional policy can require a typed confirmation, but it is off by default.
5. **Reuse before adding.** That means the `resources` catalog and its `resource_metadata` tags, descriptions and links; `platform.Reaching` and the resource-mode permission kinds; the reviewed-plan pattern (`digest` + `run`); the `alerts` table's per-resource state; `uptime_monitors.resource`; the dashboard stream hub; the plugin runtime and the install review.

## Contents

1. [Scope](#1-scope)
2. [What exists today](#2-what-exists-today)
3. [Benchmark: NetBox, Snipe-IT, Backstage, Datadog](#3-benchmark-netbox-snipe-it-backstage-datadog)
4. [Concepts](#4-concepts)
5. [Data model and migrations](#5-data-model-and-migrations)
6. [Collection and discovery](#6-collection-and-discovery)
7. [Blast radius and impact analysis](#7-blast-radius-and-impact-analysis)
8. [API](#8-api)
9. [Plugin API 6: `contributes.assets`](#9-plugin-api-6-contributesassets)
10. [UI](#10-ui)
11. [Permissions, workspace scoping and security](#11-permissions-workspace-scoping-and-security)
12. [Phases and merge requests](#12-phases-and-merge-requests)
13. [Interlocks with sibling designs](#13-interlocks-with-sibling-designs)
14. [Test plan](#14-test-plan)
15. [Decisions](#15-decisions)

## 1. Scope

**In scope**

- One inventory of every asset kind in [§4.1](#41-asset-kinds), with a stable key, facts, health, tags, owner, criticality, stage and an optional **project**.
- A typed relationship graph with eight edge types: the six requested (**runs-on**, **depends-on**, **routes-to**, **backed-up-by**, **monitored-by**, **stores-on**) plus **part-of** for containment and **provisions** for the billing or provisioning system that created an asset (WHMCS → OVH server). Edges are discovered, contributed by plugins, suggested by inference or added by hand.
- Identity correlation: one machine seen as a Proxmox guest, a WeManageIt server and a cloud instance is shown as one asset.
- Hardware lifecycle and warranty, including manually recorded hardware.
- The **Inventory**, **Asset**, **Service map** and **Hardware** pages, plus a Relationships panel on existing detail pages.
- Impact analysis in existing confirmations and reviewed plans.
- Change history and a per-asset timeline.
- CSV and JSON export, CSV import of manual hardware, and a REST API with `spec.go` entries, MCP read tools and CLI.
- Plugin API 6 `contributes.assets`.
- A read-only import of Backstage `catalog-info.yaml` files from the Git repositories WeManageIt knows (phase H).
- Grouping and scoping by an optional **project** on any asset, infrastructure included.

**Out of scope** (see [§3](#3-benchmark-netbox-snipe-it-backstage-datadog) for the reasoning)

- IPAM, VLANs, cabling and rack elevations drawn to scale (NetBox's DCIM core).
- Check-out of assets to people, licences, consumables and depreciation (Snipe-IT's asset-management core).
- Writing catalog files back to Git, and a software-template scaffolder (Backstage).
- Two-way NetBox synchronisation in Core: it is a plugin in the plugins repository, planned after API 6 ([§12](#12-phases-and-merge-requests)).
- Request-level traffic edges from APM agents. Trace-derived edges come later, from the Observability workspace ([§13](#13-interlocks-with-sibling-designs)).
- Enforcing anything from the inventory. Compliance and drift rules belong to their own design.

## 2. What exists today

This is the result of reading the modules listed in the brief. Line references are to `main` at 4eea945.

| Module | What it holds | Persisted or live | Relationship data already there |
|---|---|---|---|
| `resources` | The catalog: a `UNION` over environments, stacks, repositories, checkouts, builds, builders, syncs, automations, procedures, actions, flows, schedules, registries and webhooks; `resource_metadata(kind,id,description,tags,links)`; `/api/resources`, `/api/search`, `/api/summary`, `/api/attention` | Persisted | `context` (a stack's environment) |
| `environments` (platform) | `environments(id,name,endpoint,tags,kind docker\|kubernetes)`; a server is an `agent://` environment | Persisted | Tags, which fleets and Procedures match on |
| `agents` | `agents(id → environments.id, last_seen, revoked)`, certificates, approval of new servers | Persisted | — |
| `hosts` | `host_management`, update checks, package plans and runs | Plans persisted; hostname, OS, kernel, CPUs and memory live from the engine | — |
| `internal/hostinfo` | PCI devices, disks with model, vendor and **serial**, host status | Reported by the agent | No system serial, vendor or SMBIOS UUID |
| `fleets` | `fleet_groups`, the `fleet_group_members(group_id, environment_id)` view, deployments, edge jobs, policies; `fleet_group_access` | Persisted | Membership is a ready **part-of** edge |
| `containers` | `Summary`: project and service (Compose labels), ports, networks, mounts, health, image | **Live** from Docker | `com.docker.compose.project` gives container → stack |
| `stacks` | `stacks(environment_id, definition)`; `DeclaredServices`; `Health()` | Persisted; health live | Stack → server; services and `depends_on` in the definition |
| `swarm` | `swarms(health)`, `swarm_managers(swarm_id, environment_id)`, `swarm_stacks` | Persisted; services and nodes live | Manager → server |
| `kubernetes` | Cluster = environment of kind kubernetes; `kube_access(principal, role, namespaces)`; Helm, syncs, policies | Settings persisted; workloads, nodes and namespaces live | ConfigMap `usedBy` |
| `proxmox` | `proxmox_integrations(inventory jsonb)`: nodes, guests (VMID, node, tags, volumes → storage), storage; `proxmox_update_plans(environment_id)` | Discovery snapshot | Guest → node, guest volume → storage, the only stored guest → server link in update plans |
| `routes` | `http_routes(workspace_id, method, path, action_id, flow_id)` | Persisted, **workspace-scoped** | Route → Action or Flow. These are Automation HTTP endpoints, not reverse-proxy routes |
| `certificates` | Core's own TLS (`core_tls`, ACME); monitored certificates are in `uptime_state.cert` | Persisted | Hostnames on Core's certificate |
| `websites` | `website_sites(domains, repository_id, environment_id, container, check_url)`, members, releases | Persisted, per-site members | Site → server, container, repository, domains |
| `backups` (policies) | `backup_repositories(url)`, `backup_policies(environment_id, procedure_id, schedule_id, definition)`, `backup_policy_repositories`, runs, snapshots | Persisted | Policy → server and volumes; policy → repositories |
| `storage` | `workspace_storage(workspace_id, resource_id)`, `storage_assets`; Docker volumes (live) | Mixed | Storage → connection resource |
| `registries` | `registries(address, environment_ids, group_ids)` | Persisted | Registry → servers |
| `connresources` | `connection_resources(workspace_id, type, value)`, secret backends | Persisted, **workspace-scoped**, values sealed | Values name hosts (never read for secrets, see [§11.4](#114-secrets-and-redaction)) |
| `uptime` | `uptime_monitors(resource jsonb, spec)`, `uptime_state(status, cert)`, pages, domains, maintenance | Persisted | `resource` = `{kind container\|stack\|server\|kubernetes\|swarm, environmentId, id}`: a ready **monitored-by** edge |
| `alerts` | `alerts(key, type, level, environment_id, resource_kind, resource_id, resolved_at)` | Persisted | Open alerts per resource feed the health overlay |
| `monitoring` | `host_metrics`, `monitoring_alerts(environment_id)` | Persisted | — |
| `vulnerabilities` | `vuln_links(artifact_id, environment_id, resource, running)` | Persisted | Image → container |
| `plugins` | API 3–5 contributions; `Exposure` (ingress evidence), `Apps` (Compose projects a plugin manages) | Manifest | Ingress evidence gives routes-to edges from Pangolin-style plugins |
| `dashboards` | Widgets read as the viewer; the stream hub with tiers and fingerprints (phase b) | Persisted | — |
| `auth` | `Impact` previews for user offboarding (`auth/lifecycle.go`), step-up (`X-WMI-Step-Up`), `serveAs` | — | The only impact preview today |

Two conclusions:

- **Most edges are already in the data.** The work is reading them consistently, not inventing them.
- **Several kinds are live only** (containers, Kubernetes workloads, Swarm services, Docker volumes). The inventory has to snapshot them to draw a graph, keep history and answer impact without calling every engine on every page view.

## 3. Benchmark: NetBox, Snipe-IT, Backstage, Datadog

Legend: **Match** means built in this design. **Defer** means a good fit, planned after the phases here. **Skip** means not planned, with the reason.

### 3.1 NetBox (DCIM and IPAM source of truth)

| NetBox feature | Verdict | Notes |
|---|---|---|
| Devices, device types, manufacturers, platforms | **Match** | Hardware assets with manufacturer, model and platform (OS from hosts) |
| Sites, locations, racks and rack units | **Match** (fields) / **Skip** (elevations) | `site`, `location`, `rack` and `rackUnit` attributes with grouping and filters. Drawing rack elevations is skipped |
| Virtual machines and clusters | **Match** | Proxmox, Kubernetes and Swarm clusters, guests, plus cloud instances from plugins |
| Interfaces, cables and connections | **Defer** | Plugins can contribute `depends-on via uplink` edges (UniFi). Full cable tracing is NetBox's job |
| IPAM: prefixes, IP addresses, VLANs, VRFs | **Skip** | Addresses are kept as identifiers for correlation only. WeManageIt is not an IPAM. The NetBox sync below covers people who run both |
| Tenancy | **Match** (as ownership) | Owner team plus stage. No separate tenant object |
| Custom fields | **Defer** | Typed custom fields per kind. Tags in `key:value` form cover the first need |
| Journal entries and change log | **Match** | Per-asset history and timeline ([§5.5](#54-history)); notes on the asset |
| Export templates (Jinja) | **Skip** | CSV and JSON export. Templates execute user code, so they are out |
| REST and GraphQL API, webhooks | **Match** (REST) / **Defer** (GraphQL) / **Match** (events via webhooks) | Changes are published as `inventory.*` events, which webhooks and Flows already consume |
| Plugins | **Match** | Plugin API 6 `contributes.assets` |
| Sync with NetBox | **Planned** (plugin) | A NetBox plugin in the plugins repository, on API 6: it contributes NetBox devices, VMs, sites and racks as assets with identifiers (serial, MAC, FQDN, IP) and cables as `depends-on via cable` relations. Core's correlation merges them with what it already knows. Not in Core |

### 3.2 Snipe-IT (IT asset management)

| Snipe-IT feature | Verdict | Notes |
|---|---|---|
| Asset tag, serial, model, manufacturer, supplier, order number, purchase date and cost | **Match** | Lifecycle attributes ([§5.4](#53-version-3-attributes-ownership-criticality-lifecycle)) |
| Warranty months and expiry, end of life | **Match** | `warrantyEnd`, `supportEnd` and `endOfLife`, with alerts at 90 and 30 days |
| Status labels (deployable, pending, archived) | **Match** | Lifecycle states: planned, ordered, in stock, deployed, maintenance, retired, disposed |
| Locations | **Match** | Site, location and rack fields |
| CSV import | **Match** | For manual hardware, with a dry run |
| Labels with QR codes | **Defer** | A printable label sheet with the asset tag and a QR code linking to `#inventory/asset/<id>` |
| Maintenance records | **Match** (via history) | A manual "maintenance" entry on the timeline |
| Check-in and check-out to people | **Skip** | WeManageIt manages infrastructure, not laptops given to staff |
| Licences, accessories, consumables, components | **Skip** | Same reason |
| Depreciation | **Skip** | Accounting, not operations |
| Audits (physical verification due dates) | **Defer** | A `lastVerified` date and a reminder fit later |
| Requestable assets and EULAs | **Skip** | — |

### 3.3 Backstage software catalog

| Backstage feature | Verdict | Notes |
|---|---|---|
| Entity kinds: Component, System, Domain, Resource, API, Group, User | **Match** (partly) | A manual **service** asset is Backstage's System or Component. Infrastructure assets are its Resources. Groups are WeManageIt's groups. API entities are skipped |
| Required owner | **Match** (encouraged) | Owner is optional, but the Inventory page lists "No owner" as a filter and attention item. An optional setting can require it for criticality 1 |
| Lifecycle (experimental, production, deprecated) | **Match** | As `stage` (production, staging, development, test) plus lifecycle |
| Relations: dependsOn, partOf, ownedBy, providesApi, consumesApi | **Match** (dependsOn, partOf, ownedBy) / **Skip** (API relations) | — |
| `catalog-info.yaml` in repositories, discovery processors | **Match** (phase H) | A read-only import from the Git repositories WeManageIt already knows: `Component` and `System` become `service` assets, `Resource` becomes `external` (or matches an asset by annotation), `spec.owner` maps to a group by name, `spec.lifecycle` to stage, `dependsOn` and `partOf` to edges (origin `import`). Nothing is written back |
| Catalog graph plugin | **Match** | The service map |
| Scorecards and Tech Insights | **Skip** here | The Compliance and drift design owns rule evaluation and attaches its findings to assets |
| TechDocs | **Skip** | Quick links on the asset cover runbooks |
| Software templates | **Skip** | WeManageIt has its own templates module |

### 3.4 Datadog service map and service catalog

| Datadog feature | Verdict | Notes |
|---|---|---|
| Map derived from APM traces | **Defer** | Trace-derived `depends-on via trace` edges arrive from the Observability workspace (`wmi_service_graph_*`) as an overlay. This design works without traces |
| Request rate, latency and error overlays on edges | **Defer** | Together with the trace edges |
| Health colour per node (monitors, incidents) | **Match** | Health overlay ([§10.3](#103-service-map)) from servers, containers, stacks, monitors, alerts, incidents, backups and certificates |
| Filter by environment and team, search, focus on a service | **Match** | Filters, grouping and focus with depth |
| Service catalog with owner, on-call, links, docs | **Match** | Owner team, the on-call rotation from Incidents, quick links |
| Dependency map for infrastructure (hosts, containers) | **Match** | The point of this design |
| Watchdog impact analysis | **Match** (rules, not ML) | Blast radius walks edges. No anomaly detection |
| Change tracking on the map | **Match** | Recent changes per asset from history, deployments and jobs |

## 4. Concepts

### 4.1 Asset kinds

An **asset** is anything in the inventory. Each has a **kind**, a **key** that stays the same across rediscovery, a **source**, and the **permission** that guards it.

| Category | Kind | Key | Source | Guarded by | Live? |
|---|---|---|---|---|---|
| Compute | `server` | `server:<environment id>` | environments (agent servers and Docker engines; `facts.engine` says which) + agents + hosts + hostinfo | `server` | Persisted |
| | `cluster` | `cluster:<environment id>` | environments (kind kubernetes) | `server` | Persisted |
| | `k8s-node` | `k8s-node:<env>/<name>` | kubernetes | `server` | Live → snapshot |
| | `swarm` | `swarm:<id>` | swarm | `swarm` | Persisted |
| | `swarm-node` | `swarm-node:<swarm>/<node id>` | swarm | `swarm` | Live → snapshot |
| | `proxmox-cluster`, `proxmox-node`, `proxmox-guest` | `proxmox-cluster:<integration>`, `proxmox-node:<integration>/<node>`, `proxmox-guest:<integration>/<vmid>` | proxmox inventory | Infrastructure administration ([§11.1](#111-who-sees-an-asset)) | Discovery snapshot |
| | `fleet` | `fleet:<group id>` | fleets | `fleet_group_access` | Persisted |
| Workloads | `stack` | `stack:<id>` | stacks | `stack` | Persisted |
| | `stack-service` | `stack-service:<stack>/<service>` | stacks (declared services) | `stack` | Persisted |
| | `container` | `container:<env>/<name>` | containers | `server` (its environment) | Live → snapshot |
| | `swarm-stack`, `swarm-service` | `swarm-stack:<id>`, `swarm-service:<swarm>/<name>` | swarm | `swarm` | Mixed |
| | `k8s-namespace`, `k8s-object` | `k8s-namespace:<env>/<ns>`, `k8s-object:<env>/<ns>/<Kind>/<name>` (workloads, Services, Ingresses; `facts.objectKind`) | kubernetes | `server` + the namespace list of `kube_access` | Live → snapshot |
| Web | `website` | `website:<id>` | websites | `website_members` | Persisted |
| | `domain` | `domain:<fqdn>` | websites, status page domains, Core TLS hostnames, plugins (Pangolin, Cloudflare) | Readable when any asset that names it is readable | Derived |
| | `endpoint` | `endpoint:<host>:<port>` (SNI name, normalised) | websites, status domains, uptime monitors with `https`/`tls`, Core TLS, Pangolin exposure, Kubernetes Ingress TLS hosts | As its domain | Derived |
| | `certificate` | `certificate:<sha256 of DER>` | Core TLS, status domain certificates, certificates seen by monitors (`uptime_state.cert`) | As its domain | Derived |
| | `http-route` | `http-route:<id>` | routes (Automation HTTP endpoints) | Its Automation workspace | Persisted |
| Data | `backup-policy` | `backup-policy:<id>` | backup policies | `backup-policy` | Persisted |
| | `backup-repository` | `backup-repository:<id>` | `backup_repositories` | Backup operations right, or a policy using it | Persisted |
| | `volume` | `volume:<env>/<name>` | Docker volumes | `server` | Live → snapshot |
| | `proxmox-storage` | `proxmox-storage:<integration>/<id>` | proxmox inventory | Infrastructure administration | Snapshot |
| | `object-storage` | `object-storage:<id>` | storage | Its Automation workspace | Persisted |
| | `registry` | `registry:<id>` | registries | `registry` | Persisted |
| Automation | `connection-resource` | `connection-resource:<id>` | connresources | Its Automation workspace | Persisted |
| | `action`, `flow`, `procedure`, `schedule` | as in the `resources` catalog | actions, flows, procedures, schedules | Workspace, and `procedure` in resource mode | Persisted (hidden on the map by default) |
| Delivery | `repository`, `build`, `checkout` | as in the `resources` catalog | git, builds, checkouts | `repository`, `build`, `checkout` | Persisted (hidden on the map by default) |
| Monitoring | `uptime-monitor`, `status-page` | `uptime-monitor:<id>`, `status-page:<id>` | uptime | `uptime-monitor`, `status-page` | Persisted |
| Plugins | `<plugin>:<type>` (for example `unifi:switch`, `hetzner:server`), with an optional shared `class` (`cloud.server`) | `<plugin>:<type>:<connection>/<external id>` | Plugin API 6 | Infrastructure administration, or a bound Core asset ([§9.4](#94-who-sees-plugin-assets)) | Collected |
| Manual | `service` | `service:<uuid>` | People, Backstage import | Owner team, or Inventory management | Persisted |
| | `hardware` | `hardware:<uuid>` | People, CSV import | Inventory management | Persisted |
| | `external` | `external:<uuid>` | People, Backstage import: SaaS and third parties (DNS provider, payment gateway, upstream API) | Inventory management | Persisted |

Key choices:

- **A key is `<kind>:<id>`**, the same form the Compliance and drift design uses for its assets, so a finding's asset is an inventory key. Two aliases are resolved too: `stack:<environment id>/<compose project>` finds the saved stack (or the containers of an unsaved project), and `environment:<id>` finds the server or cluster.
- **Containers are keyed by name, not by container ID.** Compose recreates containers on every deploy. The name (`<project>-<service>-<n>`) is stable, so ownership and history survive a redeploy. The container ID is a fact, and its change is recorded as "recreated".
- **Domains, endpoints and certificates are derived assets.** No module owns them today. They exist while something references them, so a domain on a website and on a status page is one asset. An endpoint is **part-of** its domain and **depends-on** its certificate.
- **Automation and delivery kinds are in the inventory but hidden on the map by default**, so the map stays about running infrastructure. One filter shows them.

### 4.2 Edge types

| Type | Meaning (from → to) | Examples | Impact direction |
|---|---|---|---|
| `runs-on` | The source executes on the target | container → server; stack → server; guest → Proxmox node; server → guest (via correlation); swarm-service → swarm; workload → cluster | Target down ⇒ source down |
| `part-of` | The source is a component of the target | container → stack; stack-service → stack; server → fleet; node → cluster; stack → service (manual) | Target is degraded when a part is |
| `depends-on` | The source needs the target to work | stack-service → stack-service (`depends_on`); container → registry; domain → certificate (`via: tls`); action → connection resource; anything → external | Target down ⇒ source at risk |
| `routes-to` | Traffic for the source is sent to the target | domain → website; domain → container (Pangolin, via ingress evidence); k8s-ingress → k8s-service → k8s-workload; http-route → action or flow | Target down ⇒ source fails |
| `backed-up-by` | The target protects the source | volume, container, server or guest → backup-policy; guest → Proxmox backup storage | Target broken ⇒ source unprotected (not down) |
| `monitored-by` | The target watches the source | container, stack, server, domain → uptime-monitor; host → Zabbix host (plugin) | Target broken ⇒ blind spot (not down) |
| `stores-on` | The source's data lives on the target | container → volume; guest → proxmox-storage; backup-policy → backup-repository; backup-repository → bucket (S3, Backblaze plugin); proxmox-storage → TrueNAS dataset (plugin) | Target down ⇒ source down or data at risk |
| `provisions` | The source created and bills the target | WHMCS service → OVH or Hetzner server (plugins); cloud account → instance | Not walked for outages. Shown as context ("provisioned by WHMCS service #4411"), and impact lists it when the target is deleted |

`part-of` and `provisions` are the two additions to the six requested types. Without `part-of`, "the containers of this stack" and "the nodes of this cluster" would have to be faked as `runs-on` or `depends-on`, and grouping and impact would be wrong. `provisions` records who pays for and created an asset, which a hosting provider (WHMCS selling OVH servers) needs on the map. Each edge also carries `via`, a free qualifier ("compose-depends-on", "tls", "uplink", "trace", "nfs", "image"), which the UI shows on hover and filters by. Plugin relations keep their own verb (`uplinks-to`, `attached-to`, `balances`) as the edge's `label`, mapped by the manifest to one of the eight types ([§9.2](#92-manifest)).

### 4.3 Edge origins and states

| Origin | Created by | Disappears when |
|---|---|---|
| `discovered` | A Core collector rule, with the rule ID and its evidence | Its evidence is gone for two collections in a row |
| `plugin` | A plugin's inventory handler | The plugin stops returning it, after two collections, or when the plugin is removed |
| `inferred` | A heuristic, with a confidence below 1 (for example, a container's environment names another container's host) | Never shown as fact: it stays **suggested** until someone confirms (it becomes `manual`) or rejects it (remembered, never suggested again) |
| `manual` | A person, with a reason | A person removes it. If an endpoint is removed, the edge is marked **stale** and listed for review, not deleted |
| `trace` | The Observability workspace (later) | Traffic stops for 7 days |
| `import` | A Backstage `catalog-info.yaml` import ([§6.6](#66-backstage-catalog-import)) | The file no longer declares it at the next import |

Edge state is `active`, `suggested`, `rejected` or `stale`.

### 4.4 Identity correlation

One machine often appears several times: as a Proxmox guest, as a WeManageIt server (its agent), as a Hetzner or AWS instance (plugin), as a Tailscale node and as a Zabbix host. Each source contributes **identifiers**:

| Scheme | Strength | Reported by |
|---|---|---|
| `smbios-uuid` | Strong | Agent (new: `/sys/class/dmi/id/product_uuid`, read as root), Proxmox guest config (`smbios1: uuid=`), cloud plugins |
| `machine-id` | Strong | Agent (`/etc/machine-id`) |
| `cloud-instance:<provider>` | Strong | Agent (cloud metadata, when the agent detects it), cloud plugins |
| `serial` | Strong for hardware | Agent DMI (`product_serial`), disks (`hostinfo`), plugins (UniFi, TrueNAS) |
| `docker-engine-id` | Strong | Docker engines, Core's Portainer import |
| `k8s-node-uid` | Strong | Kubernetes |
| `mac` | Medium (strong when two or more match) | Agent, Proxmox guest NICs, UniFi clients, cloud plugins |
| `zpool-guid`, `zfs-dataset`, `ceph-fsid`, `ceph-osd`, `rbd-pool`, `rbd-image`, `cephfs`, `iscsi-iqn`, `wwn` | Strong | Storage plugins (TrueNAS, Ceph), Proxmox storage configuration, agents |
| `nfs-export` (`host:/path`, normalised), `smb-share` (`//host/name`, case-insensitive) | Strong | Storage plugins, Proxmox storage, agent mounts |
| `s3-bucket` (`endpoint/bucket`, endpoint lower case, default port dropped, AWS regional and global forms unified), `s3-endpoint` | Strong | S3, Backblaze and cloud plugins, backup repository URLs |
| `provider-id:<provider>`, `arn` | Strong | Cloud plugins (volumes, load balancers, buckets) |
| `cidr`, `vlan` | Weak (grouping only, never merges) | Network plugins |
| `fqdn`, `hostname`, `ip` | Weak | Everyone |

Rules:

- **Two strong identifiers in common, or one strong and two medium, merge automatically; so does one strong identifier between a server and the guest or instance it runs as** (an agent server and its Proxmox guest share the SMBIOS UUID but often only one NIC). The merged asset keeps every source as a **facet** (the server facet, the Proxmox facet, the AWS facet). Its primary facet is chosen by precedence: agent server, then hypervisor guest, then cloud instance, then plugin.
- **Weak matches only suggest.** They appear under **Inventory → Matches** for someone to accept or reject. A rejected pair is never suggested again.
- **Only trusted reporters can claim strong identifiers.** A server that is not yet approved (security workstream 12), or whose agent is revoked, does not take part in merging, because an agent controls what it reports. If two approved sources claim the same strong identifier for different machines, nothing is merged, both assets are flagged, and an attention item is raised.
- **Merging is reversible.** **Split** separates the facets again and records it in history. Manual attributes stay on the primary facet.
- **Merge state is stored, not recomputed per request.** It lives in `inventory_assets.merged_into`, so a merge is a history event and does not flicker.

Edges attach to the facet that reported them and are shown on the merged asset.

### 4.5 Ownership, tags, criticality and stage

- **Owner**: a group (team) from Identity & access, and optionally a person. Plugins and discovery never set owners. A `service` asset passes its owner to its parts as the *effective* owner unless they have their own.
- **Tags**: the existing tags. For the kinds in today's `resources.Kinds` they stay in `resource_metadata`, and environment tags stay in `environments.tags`. Other kinds get `resource_metadata` rows keyed by their inventory kind and key. Tags in `key:value` form (`site:ams1`, `app:shop`) become groupable dimensions. No new tag store.
- **Criticality**: 1 (critical), 2 (high), 3 (medium), 4 (low) or unset. **Effective criticality** is the most critical of the asset's own value and that of everything that depends on it through `runs-on`, `part-of`, `routes-to`, `stores-on` and `depends-on`. A server hosting a criticality-1 service is effectively criticality 1. Both values are shown, and the effective one explains where it comes from.
- **Stage**: production, staging, development, test or unset. It is set by hand, or taken from a `stage:` or `env:` tag. This is the "environment" the brief means: in WeManageIt an *environment* is an engine or server, so the UI says **Stage** to avoid the clash. Environments get no new field (decision 1).
- **Project**: an optional label for grouping and scoping any asset, infrastructure included (decision 2). Projects are a small list (`inventory_projects`: name, description, owner group) managed under **Inventory → Projects**. An asset's **effective project** is its own, else the project of what it is **part-of** (a container takes its stack's), else of what it **runs-on** only when every asset on that host shares one project. Projects are filters and scopes: saved views, dashboard variables, exports, compliance policy scopes and scores, and incident routing can name a project. **They are not a permission boundary**: who may read an asset is still decided by resource mode and workspaces (§11.1). The function `inventory.ProjectOf(ctx, key)` is what other modules call.

### 4.6 Health

Health is computed when it is read, from signals the modules already keep. It is never stored per asset in the database.

| State | Shown as | From |
|---|---|---|
| `down` | Red, ✕ icon, "Down" | Server offline (not asleep); container exited or unhealthy; stack unhealthy; monitor down; swarm down; open critical alert on the resource |
| `degraded` | Amber, ! icon, "Degraded" | Stack starting or partly healthy; swarm degraded; open warning alert; backup policy failing; certificate expiring within 14 days; open incident affecting it; critical vulnerability findings that call for action; compliance findings at high severity (when that design ships) |
| `maintenance` | Blue, wrench icon | Uptime maintenance window covering its monitors; Status maintenance; a plan running on it (host update, Proxmox update) |
| `ok` | Green, ✓ icon | None of the above, and at least one signal says it is up |
| `unknown` | Grey, ? icon | No signal (no monitor, no agent), the engine was unreachable, or the server is asleep |

Two derived markers, shown as outlines and not as health:

- **At risk**: something it `runs-on`, `depends-on`, `stores-on` or is `routed-to` is down.
- **Unprotected** or **unwatched**: its `backed-up-by` or `monitored-by` target is broken or missing, for criticality 1 and 2 only.

State is always carried by an icon and text as well as colour (Graphite rule).

## 5. Data model and migrations

A new module, `internal/modules/inventory`, keeps its schema in `const` strings and applies them under `pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.inventory.schema'))` with `module_migrations('inventory', N)`, exactly as `resources.New` does. There are no triggers and no functions, so Core database snapshots keep working (see the case-insensitive username fix in !190). There are no partitions.

### 5.1 Version 1: assets, identifiers, edges, sources

```sql
CREATE TABLE inventory_assets(
  id uuid PRIMARY KEY,
  key text NOT NULL UNIQUE,                 -- §4.1, stable across rediscovery
  kind text NOT NULL,                       -- server, container, plugin:unifi:device, service …
  source text NOT NULL,                     -- core:stacks, plugin:unifi:<connection>, manual
  source_ref text NOT NULL DEFAULT '',      -- the owning module's ID
  name text NOT NULL,
  facts jsonb NOT NULL DEFAULT '{}',        -- allowlisted per kind (§6.3), never secrets
  fingerprint bytea NOT NULL,               -- sha256 of the tracked facts, to skip unchanged rows
  perm_kind text NOT NULL DEFAULT '',       -- server, stack, backup-policy … ('' = see §11.1)
  perm_id text NOT NULL DEFAULT '',
  workspace_id uuid,                        -- for Automation-scoped kinds
  merged_into uuid REFERENCES inventory_assets(id) ON DELETE SET NULL,
  state text NOT NULL DEFAULT 'present' CHECK (state IN ('present','missing','removed')),
  missed smallint NOT NULL DEFAULT 0,       -- collections in a row without it
  first_seen timestamptz NOT NULL DEFAULT now(),
  last_seen timestamptz NOT NULL DEFAULT now(),
  removed_at timestamptz,
  updated_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX inventory_assets_kind ON inventory_assets(kind) WHERE state <> 'removed';
CREATE INDEX inventory_assets_perm ON inventory_assets(perm_kind, perm_id);
CREATE INDEX inventory_assets_merged ON inventory_assets(merged_into) WHERE merged_into IS NOT NULL;
CREATE INDEX inventory_assets_name ON inventory_assets(lower(name));

CREATE TABLE inventory_identifiers(
  asset_id uuid NOT NULL REFERENCES inventory_assets(id) ON DELETE CASCADE,
  scheme text NOT NULL, value text NOT NULL,
  strength smallint NOT NULL,               -- 3 strong, 2 medium, 1 weak
  trusted boolean NOT NULL,                 -- false for unapproved or revoked agents
  PRIMARY KEY(scheme, value, asset_id));
CREATE INDEX inventory_identifiers_asset ON inventory_identifiers(asset_id);

CREATE TABLE inventory_edges(
  id uuid PRIMARY KEY,
  from_id uuid NOT NULL REFERENCES inventory_assets(id) ON DELETE CASCADE,
  to_id uuid NOT NULL REFERENCES inventory_assets(id) ON DELETE CASCADE,
  type text NOT NULL CHECK (type IN ('runs-on','part-of','depends-on','routes-to','backed-up-by','monitored-by','stores-on','provisions')),
  via text NOT NULL DEFAULT '',
  origin text NOT NULL CHECK (origin IN ('discovered','plugin','inferred','manual','trace','import')),
  source text NOT NULL DEFAULT '',          -- core:stacks/compose-depends-on, plugin:unifi:<conn>, user
  evidence jsonb NOT NULL DEFAULT '{}',     -- the rule's reason, e.g. {"label":"com.docker.compose.project","value":"shop"}
  confidence real NOT NULL DEFAULT 1,
  state text NOT NULL DEFAULT 'active' CHECK (state IN ('active','suggested','rejected','stale')),
  reason text NOT NULL DEFAULT '',          -- manual edges
  created_by text NOT NULL DEFAULT '',
  missed smallint NOT NULL DEFAULT 0,
  first_seen timestamptz NOT NULL DEFAULT now(),
  last_seen timestamptz NOT NULL DEFAULT now(),
  UNIQUE(from_id, to_id, type, via, origin),
  CHECK (from_id <> to_id));
CREATE INDEX inventory_edges_to ON inventory_edges(to_id, type) WHERE state = 'active';
CREATE INDEX inventory_edges_from ON inventory_edges(from_id, type) WHERE state = 'active';

CREATE TABLE inventory_matches(               -- suggested identity merges (§4.4)
  id uuid PRIMARY KEY, a uuid NOT NULL, b uuid NOT NULL,
  identifiers jsonb NOT NULL, state text NOT NULL DEFAULT 'suggested' CHECK (state IN ('suggested','accepted','rejected')),
  decided_by text NOT NULL DEFAULT '', decided_at timestamptz,
  UNIQUE(a, b));

CREATE TABLE inventory_sources(               -- collector status, one row per source
  source text PRIMARY KEY,                  -- core:containers, plugin:unifi:<connection>
  last_started timestamptz, last_finished timestamptz, duration_ms int,
  assets int NOT NULL DEFAULT 0, edges int NOT NULL DEFAULT 0,
  error text NOT NULL DEFAULT '', unreachable jsonb NOT NULL DEFAULT '[]', -- e.g. environments that timed out
  cursor jsonb NOT NULL DEFAULT '{}');
INSERT INTO module_migrations VALUES('inventory',1);
```

Removed assets are kept with `state='removed'` (and their edges marked stale) for the history retention period (the audit trail's), so a container that comes back under the same key keeps its ID, owner and history. A sweep deletes removed assets older than the retention period. Manual assets are only removed by a person.

### 5.2 Version 2: history

```sql
CREATE TABLE inventory_changes(
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  asset_id uuid NOT NULL,                   -- no FK: history outlives the asset row
  at timestamptz NOT NULL DEFAULT now(),
  actor_kind text NOT NULL CHECK (actor_kind IN ('discovery','plugin','user','api','system')),
  actor text NOT NULL DEFAULT '',           -- user ID, plugin ID or collector source
  change text NOT NULL,                     -- created, updated, removed, restored, recreated, merged, split,
                                            -- edge-added, edge-removed, edge-confirmed, attributes, note, maintenance
  diff jsonb NOT NULL DEFAULT '{}',         -- {"field": [old, new]} for tracked fields only
  edge_id uuid,
  audit_seq bigint);                        -- the audit entry for user changes
CREATE INDEX inventory_changes_asset ON inventory_changes(asset_id, at DESC);
CREATE INDEX inventory_changes_at ON inventory_changes(at);
INSERT INTO module_migrations VALUES('inventory',2);
```

### 5.3 Version 3: attributes (ownership, criticality, lifecycle)

```sql
CREATE TABLE inventory_projects(              -- optional grouping and scoping label (decision 2)
  id uuid PRIMARY KEY, name text NOT NULL, description text NOT NULL DEFAULT '',
  owner_group uuid, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX inventory_projects_name ON inventory_projects(lower(name));
CREATE TABLE inventory_attributes(
  asset_id uuid PRIMARY KEY REFERENCES inventory_assets(id) ON DELETE CASCADE,
  owner_group uuid, owner_user uuid,
  project_id uuid REFERENCES inventory_projects(id) ON DELETE SET NULL,
  criticality smallint CHECK (criticality BETWEEN 1 AND 4),
  stage text CHECK (stage IN ('production','staging','development','test')),
  lifecycle text CHECK (lifecycle IN ('planned','ordered','in-stock','deployed','maintenance','retired','disposed')),
  manufacturer text NOT NULL DEFAULT '', model text NOT NULL DEFAULT '', serial text NOT NULL DEFAULT '',
  asset_tag text NOT NULL DEFAULT '',
  supplier text NOT NULL DEFAULT '', order_ref text NOT NULL DEFAULT '',
  purchase_date date, cost numeric(12,2), currency char(3),
  warranty_end date, support_end date, end_of_life date,
  site text NOT NULL DEFAULT '', location text NOT NULL DEFAULT '', rack text NOT NULL DEFAULT '', rack_unit smallint,
  notes text NOT NULL DEFAULT '' CHECK (length(notes) <= 4000),
  overrides text[] NOT NULL DEFAULT '{}',   -- discovered fields a person has overridden (model, serial …)
  version int NOT NULL DEFAULT 1,           -- optimistic concurrency, 409 on mismatch
  updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX inventory_attributes_asset_tag ON inventory_attributes(asset_tag) WHERE asset_tag <> '';
CREATE INDEX inventory_attributes_owner ON inventory_attributes(owner_group);
CREATE INDEX inventory_attributes_project ON inventory_attributes(project_id);
CREATE INDEX inventory_attributes_warranty ON inventory_attributes(warranty_end) WHERE warranty_end IS NOT NULL;
INSERT INTO module_migrations VALUES('inventory',3);
```

Discovered hardware facts (manufacturer, model, serial from the agent's DMI or a plugin) fill these fields as long as the field is not in `overrides`. When a person edits such a field it joins `overrides`. When the discovered value later differs from the override, the asset page shows both, so a swapped board or a wrong serial is noticed.

Tags, descriptions and quick links are not here: they stay in `resource_metadata` (see [§4.5](#45-ownership-tags-criticality-and-stage)).

Incidents names services by ID. Core database snapshots cover tables only (which is why Fleets dropped its view), so there is no `services` view: the Go function `Services(ctx, ids)` returns `{ID, Name, OwnerTeamID, Tier}` for service assets, and Incidents keeps a soft reference to `inventory_assets(id)`.

### 5.4 History

`inventory_changes` records:

- **Discovery changes** to *tracked* facts only. Each kind declares which facts are tracked: image, version, OS, kernel, CPU and memory size, addresses, firmware, state. Churning facts (uptime, last seen, container ID) are not tracked, except that a new container ID with the same key records **recreated**.
- **Edge changes**: added, removed, confirmed, rejected, stale.
- **People's changes**: attributes, manual edges, merges, splits, notes and maintenance entries. Each also writes an audit entry (`inventory.attributes`, `inventory.edge`, `inventory.merge` …) with the same diff, linked by `audit_seq`.

The diff uses the same redaction as the audit trail (`platform.Entry` re-redacts known secret shapes), although facts are already allowlisted (§6.3). Retention follows the audit trail's retention setting (decision 12): history is swept with the same age as audit entries, so the two always cover the same period. The sweep runs as leader work.

The **timeline** on the asset page merges `inventory_changes` with records the asset's modules already keep, read through their own filtered APIs: jobs and executions that targeted it, deployments, alerts, incidents (sibling design), compliance findings (sibling design) and audit entries for its resource. Nothing is copied.

### 5.5 Version 4: saved views and settings

```sql
CREATE TABLE inventory_views(                 -- saved map and list views
  id uuid PRIMARY KEY, owner_kind text NOT NULL CHECK (owner_kind IN ('user','group','organization')),
  owner_id uuid, name text NOT NULL, kind text NOT NULL CHECK (kind IN ('map','list')),
  query jsonb NOT NULL,                      -- filters, grouping, focus, depth, layers, columns
  positions jsonb NOT NULL DEFAULT '{}',     -- pinned node positions for maps
  version int NOT NULL DEFAULT 1, created_by uuid, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE inventory_settings(
  id boolean PRIMARY KEY DEFAULT true CHECK (id),
  collect_seconds int NOT NULL DEFAULT 300,  -- Core sources; 60–3600
  inference boolean NOT NULL DEFAULT true,   -- suggested edges (network-based inference stays off)
  dns_enrichment boolean NOT NULL DEFAULT true, -- resolve domains through the probe guard's resolver (§11.5)
  warranty_alert_days int[] NOT NULL DEFAULT '{90,30}',
  impact_policy jsonb NOT NULL DEFAULT '{}', -- §7.5, off by default
  require_owner_for smallint);               -- criticality at or above which an owner is required; NULL = never
INSERT INTO inventory_settings DEFAULT VALUES;
INSERT INTO module_migrations VALUES('inventory',4);
```

Sharing a view reuses the dashboards model: owner `user`, `group` or `organization`. Data in a shared view is always read as the viewer.

### 5.6 Changes to other modules

| Module | Change | Migration |
|---|---|---|
| `internal/hostinfo` + agent | Read DMI: `sys_vendor`, `product_name`, `product_serial`, `product_uuid`, `board_*`, `bios_version`, `chassis_type`; `/etc/machine-id`; cloud instance ID when the agent's existing metadata probe finds one. Root-only files are read by the agent, which already runs as root. Reported with the host status the agent already sends: no new agent task, so nothing new to sign | None (agent report fields) |
| `proxmox` | Discovery also reads each guest's `smbios1` UUID and NIC MACs into the stored inventory | None (jsonb) |
| `uptime` | None: `uptime_monitors.resource` is read as is, and URL hosts are parsed from `spec` | — |
| `resources` | Its details cleanup only touches the catalog's own kinds, so `resource_metadata` rows the inventory keeps under asset keys survive; `Details.Validate` is exported. Inventory kinds are edited through `PUT /api/inventory/assets/{id}/attributes` | None |
| `stacks` | `Definitions(ctx, each)` hands each opened (sealed) definition to a callback, so the inventory reads structure without decrypting anything itself | None |
| `kubernetes` | `Inventory(ctx, env)` lists nodes and Ingresses as well as the governed kinds | None |
| Each source module | Exports an `Inventory(ctx) (inventory.Batch, error)` adapter and calls `inventory.Touch(source)` after its writes. The inventory imports none of them: `server.go` wires the adapters, as it does for `resources.Module`'s function fields | — |
| `alerts` | New alert types `inventory.warranty`, `inventory.identity-conflict`, `inventory.collector` | — |

## 6. Collection and discovery

### 6.1 Collectors

A **collector** is one source's adapter: `func(ctx) (Batch, error)`, where `Batch` is `{Assets []Asset; Edges []Edge; Complete bool; Unreachable []string}`. Collectors run as **leader work** (`leaderWork` in `cmd/server/main.go`, which !189 introduced), so a replica never collects twice.

- **Schedule**: every `collect_seconds` (default 5 minutes) for Core sources, and the manifest's `interval` (at least 5 minutes) for plugins.
- **Triggers**: `inventory.Touch(source)` after a module's own write (a stack saved, a policy changed, a monitor added) runs that source within 5 seconds, debounced.
- **Writes**: a collection compares each asset's fingerprint and writes only what changed, in one transaction per source. Assets or edges missing from a `Complete` batch get `missed+1`, and are marked removed at 2. A batch that is not complete (an engine timed out) never removes anything from the unreachable part: those assets keep their last facts and show **stale since …**.
- **Live sources** (containers, volumes, Kubernetes, Swarm services) go through the modules' existing functions, with the same 4-second budget per environment as search. Asleep servers (`Asleep`) are skipped and keep their last snapshot.
- **Budgets**: 50,000 assets and 250,000 edges per installation by default (a setting), 20,000 assets per plugin connection, 2 MiB of facts per collection batch page. A source over its budget is stopped and reported in `inventory_sources.error`. Nothing is truncated silently.
- **Events**: changes are published as `inventory.asset.created|updated|removed`, `inventory.edge.added|removed` and `inventory.health.changed`. Webhooks, Flow triggers, Search and Incidents consume them. Health events come from the health evaluator ([§6.5](#65-health-evaluation)), not from the database.

### 6.2 Discovery rules

Each rule has an ID (shown as the edge's evidence) and is unit-tested on its own.

| Rule | Edge | Evidence |
|---|---|---|
| `env.server` | server/engine/cluster facts; `k8s-node` → `cluster` **part-of** | environments, agents, hosts |
| `fleet.member` | server → fleet **part-of** | `fleet_group_members` |
| `compose.project` | container → stack **part-of**; container → server **runs-on** | Compose project label matching a saved stack on the same environment |
| `compose.service` | container → stack-service **part-of**; stack-service → stack **part-of**; stack → server **runs-on** | Compose service label; `DeclaredServices` |
| `compose.depends-on` | stack-service → stack-service **depends-on** (`via: compose`) | The stack definition's `depends_on` |
| `compose.volume` | container → volume **stores-on** | `Summary.Mounts` |
| `image.registry` | container and stack-service → registry **depends-on** (`via: image`) | The image reference's host matching `registries.address` |
| `swarm.manager` | swarm → server **runs-on** (`via: manager`) | `swarm_managers` |
| `swarm.service` | swarm-service → swarm-stack **part-of**; swarm-stack → swarm **runs-on** | Stack namespace label |
| `k8s.workload` | workload → namespace **part-of**; namespace → cluster **part-of** | Kubernetes API |
| `k8s.service` | k8s-service → workload **routes-to** | Selector matches pod template labels |
| `k8s.ingress` | k8s-ingress → k8s-service **routes-to**; domain → k8s-ingress **routes-to** | Ingress rules and hosts |
| `k8s.pvc` | workload → volume **stores-on** | PVC claims |
| `pve.guest` | guest → node **runs-on**; node → cluster **part-of** | Proxmox inventory |
| `pve.volume` | guest → proxmox-storage **stores-on** | Guest volumes |
| `pve.server` | server **is** guest (correlation, [§4.4](#44-identity-correlation)) | SMBIOS UUID, MACs; the `proxmox_update_plans.environment_id` link as a medium hint |
| `website.site` | website → server **runs-on**; website → container **routes-to** (`via: site`); website → repository **depends-on** (`via: source`); domain → website **routes-to** | `website_sites` |
| `status.domain` | domain → status-page **routes-to**; domain → certificate **depends-on** (`via: tls`) | `uptime_domains` and their certificates |
| `core.tls` | domain → certificate **depends-on** (`via: tls`) | `core_tls.hostnames` |
| `monitor.resource` | resource → monitor **monitored-by** | `uptime_monitors.resource` |
| `monitor.url` | domain → monitor **monitored-by**; domain → certificate **depends-on** (`via: tls`) | URL host in the monitor's spec; `uptime_state.cert` |
| `status.page` | status-page → monitor **depends-on** | `uptime_page_monitors` |
| `backup.policy` | server, volume or container → policy **backed-up-by** | `backup_policies.environment_id` and `definition` (volumes, databases, paths) |
| `backup.repository` | policy → repository **stores-on** | `backup_policy_repositories` |
| `backup.bucket` | repository → bucket (plugin asset) **stores-on** | Repository URL endpoint and bucket matching an S3 or Backblaze plugin asset's identifiers |
| `pve.backup` | guest → proxmox-storage **backed-up-by** (`via: vzdump`) | Proxmox backups on backup storages |
| `route.target` | http-route → action or flow **routes-to** | `http_routes.action_id`, `flow_id` |
| `storage.resource` | object-storage → connection-resource **depends-on** | `workspace_storage.resource_id` |
| `connres.host` | connection-resource → asset **depends-on** (suggested unless exact) | The resource's non-secret host field matching an identifier ([§11.4](#114-secrets-and-redaction)) |
| `plugin.app` | stack → plugin app **part-of** | `contributes.apps` Compose project match |
| `plugin.exposure` | domain → container **routes-to** (`via: <plugin>`) | `Exposure` ingress evidence (Pangolin) |
| `infer.env-host` | container → container **depends-on**, *suggested*, confidence 0.6 | An environment variable whose **name** ends in `_HOST`, `_URL`, `_ADDR` or `_DSN` names another container's service name or a known identifier. Only the host part is kept; the value is discarded and secret-looking names (`*PASSWORD*`, `*SECRET*`, `*TOKEN*`, `*KEY*`) are never read |
| `dns.resolve` | domain → server or container **routes-to** (`via: dns`) | On by default (decision 10). Each derived domain is resolved through the probe guard's resolver (`internal/probe/guard.go`), with no connection made, at most once per collection and 30 minutes per name; an address matching a trusted `ip` identifier of exactly one asset gives the edge. Private, loopback and link-local answers are matched but never connected to |
| `backup.sftp`, `proxmox.nfs`, `proxmox.iscsi`, `proxmox.rbd`, `mount.nfs` | repository, Proxmox storage or server → share, IQN, RBD pool or dataset **stores-on** | Storage identifiers (§4.4) from Proxmox storage configuration, backup repository URLs and agent-reported mounts, matched to storage plugins' assets (storage plugins design S4) |
| `portainer.import` | Portainer endpoints → servers; Portainer stacks → stacks (correlation by `docker-engine-id`) | Core's Portainer import (`imports` module), so nothing appears twice |
| `infer.network` | container → container **depends-on**, *suggested*, confidence 0.3, off by default | A shared user-defined network and a published port, when no other rule connects them |

### 6.3 Facts allowlist

Each kind has a Go struct for its facts. A collector fills that struct, and only its fields are stored. For example, container facts are image, image digest, state, health, ports, networks, created time and Compose project and service. Environment variables, labels other than Compose and Swarm ones, commands and mounts' host paths outside volumes are not stored. Plugin facts are limited to the fields the manifest declares ([§9.2](#92-manifest)). The facts struct is also the export column set, and the API schema generates from it.

### 6.4 Graph queries

- **Neighbourhood** (asset page, focus): a recursive CTE over `inventory_edges` in both directions, with `depth ≤ 4`, a 2,000-node cap and a cycle guard (`path` array). It is filtered by readability in SQL using the reach set computed for the request ([§11.1](#111-who-sees-an-asset)).
- **Whole map**: for more than 400 visible nodes, the server returns **groups** (by the chosen grouping) with counts and aggregated health, plus edges between groups. Expanding a group fetches its members. This keeps the browser under about 1,500 drawn nodes.
- **Impact**: [§7.2](#72-the-impact-walk).
- **Effective criticality and owner**: computed after each collection in Go, over the in-memory edge list of affected components, and cached in memory with the collection's version. Not stored.

### 6.5 Health evaluation

Health is computed by an in-memory **evaluator** (leader and followers each run one, read-only) from:

- the open `alerts` rows by `resource_kind`/`resource_id`;
- `uptime_state`;
- agent `last_seen` and `Asleep`;
- the snapshot's container, stack and swarm states;
- backup policy health (`Backups`);
- certificate expiry;
- open incidents and compliance findings through adapters ([§13](#13-interlocks-with-sibling-designs)).

It refreshes every 15 seconds from those tables (one query each, not per asset), and immediately on alert and monitor events. The service map's live updates use the dashboards stream hub (dashboards phase b): an `inventory.health` topic sends only assets whose state changed, filtered per subscriber by reach.

### 6.6 Backstage catalog import

A read-only import of Backstage descriptors (decision 11), run as a collector with source `import:backstage:<repository id>`:

- **Where**: the Git repositories WeManageIt already has (`git_repositories`), when an administrator turns on **Import catalog-info.yaml** for a repository and gives the paths (default `catalog-info.yaml`, exact paths inside the repository, up to 50 files). Files are read through the git module's existing repository access, never fetched from other URLs: `url:` locations and `$text`/`$json` substitutions are not followed.
- **Mapping**: `Component` and `System` become `service` assets (key `service:backstage:<namespace>/<name>`); `Resource` becomes an `external` asset unless its `wemanageit.io/asset` annotation names an inventory key, in which case it maps to that asset; `Domain` becomes a project; `spec.owner` maps to a group of the same name (unknown owners are listed, not created); `spec.lifecycle` maps to stage (`production`, `experimental` → development, `deprecated` keeps its stage and adds a `lifecycle:deprecated` tag); `spec.dependsOn`, `spec.partOf`, `spec.subcomponentOf` and `spec.system` become edges with origin `import`. API entities and `providesApis`/`consumesApis` are skipped.
- **Safety**: YAML is parsed with a size limit (256 KiB per file) and no aliases beyond depth 10; the import never runs anything from the repository. Attributes set by hand win over imported ones (they are overrides, as for discovered hardware fields).
- Each import records its result (entities, edges, errors per file) in `inventory_sources`.

## 7. Blast radius and impact analysis

### 7.1 Where it appears

Impact is computed for an **operation on targets**, and shown inside flows that already exist. No new approval step is invented.

| Flow today | Operation | Where impact is shown |
|---|---|---|
| Host package plan → run (`host_package_plans`, digest) | Host update, reboot | Plan review page; frozen into the plan; recomputed at run |
| Proxmox guest update plan → decision → run (`proxmox_update_plans`, second approver) | Guest update, snapshot, rollback | Plan review and the decision dialog the approver sees |
| Proxmox backup restore with `overwrite` | Guest restore | Confirmation |
| Kubernetes protection plans (`kube_protection_plans`) | Drain, cordon, workload delete | Plan review |
| Backup restore and recovery plans | Restore over a volume | Plan review |
| Vulnerability remediation plans (`vuln_plans`) | Image or package upgrades, restarts | Plan review and Approvals (remediation plans) |
| Container stop, restart, remove; stack down, redeploy, remove; Swarm service scale and remove; server restart from Hosts; agent upgrade | Direct actions | Their confirmation dialogs |
| Removing a backup repository, registry, uptime monitor, website or environment | Deletes | Their confirmation dialogs (today a 409 from `RESTRICT` foreign keys tells you afterwards) |
| Plugin table actions marked `disruptive` with an asset binding ([§9.3](#93-actions-on-assets)) | Plugin-defined (switch reboot, VM stop) | The plugin action's confirmation |
| Flow and Procedure steps that act on servers | Procedure targets | The run form, as a summary of targets |

An **operation registry** in the inventory module maps a catalog route (`POST /api/hosts/{id}/packages/plans`, `POST /api/environments/{id}/containers/{cid}/stop` …) to an operation (`reboot`, `stop`, `upgrade`, `delete`, `restore`, `scale-down`) and a target resolver. Modules register their own operations in their `Register`, so the inventory knows no routes itself.

### 7.2 The impact walk

From the targets, the engine walks **reverse** edges (who relies on the target), by edge type and operation:

| Edge into the target | Effect on the source | Continue walking? |
|---|---|---|
| `runs-on`, `part-of` (child → target) | **Down** for stop, reboot, delete; **interrupted** for upgrade and restart | Yes |
| `stores-on` | **Down** (data unavailable) for stop, reboot, delete; **data at risk** for restore over, delete | Yes |
| `routes-to` | **Fails** | Yes |
| `depends-on` | **At risk** | Yes, one more level only, as "possibly affected" |
| `backed-up-by` | **Unprotected** for the duration (backups will fail or skip) | No |
| `monitored-by` | **Will alert**: lists the monitors and alert rules that will fire, with a link to schedule Status maintenance | No |

**Redundancy** lowers the effect. A Swarm service with replicas on other nodes, a Kubernetes workload with ready pods on other nodes, a website with a preview, or Core replicas: the effect is **reduced capacity** rather than down, and the explanation says why ("2 of 3 replicas stay on node-b, node-c").

The result is grouped:

- **Directly affected**: the targets.
- **Down**, **interrupted**, **at risk**, **unprotected** and **will alert**, each sorted by effective criticality.
- **People**: owners of affected assets, and the on-call for each owner team from Incidents.
- **Context**: open incidents on any affected asset; maintenance windows now or soon; backups scheduled during the next hour that will be skipped; recent changes (last 24 hours) on the targets.
- **Hidden**: a count of affected assets the actor cannot read. Names are never shown (decision 3).

Depth is capped at 6 and nodes at 5,000. When a cap is hit, the result says it is incomplete.

### 7.3 Freezing impact into plans

Reviewed plans (host package, Proxmox update, Kubernetes protection, backup restore, vulnerability remediation) store an `impact jsonb` snapshot when the plan is made. It is in a new column on each plan table, added by that module's next migration version. It is **not** part of the plan's `digest`: the digest still covers only what will be executed. The approver sees the snapshot.

At run time the engine recomputes the impact. If it now includes assets of a higher effective criticality, or more than 20 % more down assets, the run's report records the difference. An interactive run shows the difference and asks to confirm again. An approved plan running unattended is not blocked by default. The policy in §7.5 can block it.

### 7.4 What the confirmation shows

```
Reboot server prod-db-1?
────────────────────────────────────────────────────
Impact                                  Criticality 1 involved
 ✕ Down (6)        shop/postgres, shop/api, shop/worker, …   [show all]
 ⟳ Interrupted (2) backup "nightly-db" (runs at 02:00, in 40 min)
 ! At risk (3)     domain shop.example.com, website Shop, status page Public
 👁 Will alert (4)  monitors: Shop API, Postgres TCP, …     [Schedule maintenance]
 + 2 more you cannot see
Owners: Team Shop (on call: kim) · Open incidents: none
Recent changes: shop/api redeployed 3 h ago
────────────────────────────────────────────────────
                              [Cancel]  [Reboot]
```

The panel is a shared component, `ImpactSummary`, used by each module's confirmation. It loads with the dialog: the request has a 2-second budget, after which the dialog shows "Impact unavailable" and lets the action continue. Missing impact never blocks an action unless policy says so.

### 7.5 Policy (off by default)

**Settings → Inventory → Impact policy**:

- **Typed confirmation** when impact includes effective criticality 1 (or ≤ N): the person types the target's name.
- **Block unattended runs** when the recomputed impact is worse than the approved snapshot.
- **Require a reason** (recorded in the audit entry) when anything of criticality 1 goes down.

The policy adds friction only. It never lowers step-up or approval requirements. Changing it is audited, and it is a step-up operation by default.

## 8. API

All routes go in the API catalog (`internal/modules/api/spec.go`), so they appear in `docs/openapi.json`, the API Explorer, the generated clients and `internal/cli/operations.json`. `TestContractCoversRegisteredManagementRoutes` keeps them in sync. Access `user` means any signed-in person, with every result filtered as described in §11. Writes check per asset on the server, as their notes say.

### 8.1 Routes

| Method and path | What it does |
|---|---|
| `GET /api/inventory/assets` | Paged list with filters, grouping counts and facets |
| `POST /api/inventory/assets` | Create a manual asset (service, hardware, external) |
| `GET /api/inventory/assets/{id}` | One asset with facets, identifiers, attributes, tags, health, effective criticality and owner |
| `DELETE /api/inventory/assets/{id}` | Remove a manual asset |
| `PUT /api/inventory/assets/{id}/attributes` | Owner, criticality, stage, lifecycle, hardware and warranty fields, notes |
| `GET /api/inventory/assets/{id}/relationships` | Edges in and out, to a depth |
| `GET /api/inventory/assets/{id}/history` | Inventory changes |
| `GET /api/inventory/assets/{id}/timeline` | History merged with jobs, alerts, deployments, incidents and findings |
| `POST /api/inventory/assets/{id}/notes` | A journal or maintenance entry |
| `POST /api/inventory/assets/{id}/split` | Undo a merge |
| `GET /api/inventory/lookup` | Find an asset by key or identifier (`serial:…`, `mac:…`) |
| `POST /api/inventory/edges` | Add a manual edge |
| `DELETE /api/inventory/edges/{id}` | Remove a manual edge |
| `POST /api/inventory/edges/{id}/decision` | Confirm or reject a suggested edge |
| `GET /api/inventory/matches` | Suggested identity merges |
| `POST /api/inventory/matches/{id}/decision` | Accept or reject a merge |
| `GET /api/inventory/graph` | Nodes, edges and groups for the map |
| `GET /api/inventory/health` | Health for a set of assets |
| `POST /api/inventory/impact` | Blast radius of an operation on targets |
| `GET /api/inventory/export` | CSV or JSON, assets or graph |
| `POST /api/inventory/import` | CSV import of manual hardware, with a dry run |
| `GET /api/inventory/kinds` | Kinds, edge types and plugin asset types, with their fact fields |
| `GET /api/inventory/sources` | Collector status |
| `POST /api/inventory/sources/{source}/collect` | Collect one source now |
| `GET`/`POST /api/inventory/views`, `PUT`/`DELETE /api/inventory/views/{id}` | Saved map and list views |
| `GET`/`POST /api/inventory/projects`, `PUT`/`DELETE /api/inventory/projects/{id}` | Projects |
| `GET`/`PUT /api/inventory/backstage` | Repositories and paths for the Backstage import |
| `GET`/`PUT /api/inventory/settings` | Intervals, inference, DNS enrichment, warranty alerts, impact policy |

### 8.2 `spec.go` entries

```go
{"GET", "/api/inventory/assets", "List inventory assets", "", "InventoryPage", "user", 200, "Assets the caller may read (resource mode, Automation workspaces and plugin asset rules apply), merged facets shown once. Filters: kind (repeatable), q (name, key, identifiers, tags, description), tag, project, owner, criticality, effectiveCriticality, stage, lifecycle, health, source, warrantyBefore, state (present by default; missing, removed). groupBy returns counts per kind, project, owner, stage, server, workspace, site or a tag key. sort name, kind, criticality, health, lastSeen. offset; limit up to 500."},
{"POST", "/api/inventory/assets", "Create a manual asset", "InventoryAssetInput", "InventoryAsset", "user", 201, "kind service, hardware or external. Needs Inventory management, or for a service the owner group's managers. name 1–120 characters; attributes as in PUT …/attributes."},
{"GET", "/api/inventory/assets/{id}", "Read an inventory asset", "", "InventoryAsset", "user", 200, "404 when the caller may not read it. Facets the caller may not read are left out (a merged server shows its Proxmox facet only with Infrastructure administration). Facts never contain secrets."},
{"DELETE", "/api/inventory/assets/{id}", "Remove a manual asset", "", "OK", "user", 200, "Manual assets only (409 for discovered ones); needs Inventory management. Its manual edges are removed; history is kept for the retention period."},
{"PUT", "/api/inventory/assets/{id}/attributes", "Update an asset's attributes", "InventoryAttributes", "InventoryAttributes", "user", 200, "Needs write on the asset's resource (resource-mode kinds), Infrastructure administration, or Inventory management; owner groups' managers may set criticality and stage on assets their group owns. version is required; 409 when it changed. Editing a discovered hardware field records it as an override. Audited as inventory.attributes with the diff."},
{"GET", "/api/inventory/assets/{id}/relationships", "List an asset's relationships", "", "InventoryRelationships", "user", 200, "direction in, out or both (default); depth 1–4 (default 1); types filters edge types; state active (default), suggested or stale. Edges to assets the caller may not read are left out."},
{"GET", "/api/inventory/assets/{id}/history", "Read an asset's change history", "", "InventoryChange[]", "user", 200, "Newest first, before (an ID) pages 200 at a time. Diffs cover tracked facts, attributes and edges."},
{"GET", "/api/inventory/assets/{id}/timeline", "Read an asset's timeline", "", "InventoryTimeline", "user", 200, "History merged with jobs, deployments, alerts, incidents, compliance findings and audit entries for the asset, each read through its own module's filtering. from and to bound it (default the last 30 days)."},
{"POST", "/api/inventory/assets/{id}/notes", "Add a note to an asset", "InventoryNoteInput", "InventoryChange", "user", 201, "kind note or maintenance; text up to 4,000 characters. Needs the same access as attributes."},
{"POST", "/api/inventory/assets/{id}/split", "Split a merged asset", "InventorySplitInput", "InventoryAsset[]", "user", 200, "Separates the named facets; the rejected pair is never merged again automatically. Needs Inventory management or Infrastructure administration."},
{"GET", "/api/inventory/lookup", "Find an asset by key or identifier", "", "InventoryAsset", "user", 200, "key, or identifier as scheme:value (serial, mac, smbios-uuid, machine-id, cloud-instance:<provider>, fqdn, ip). 404 when none the caller may read matches."},
{"POST", "/api/inventory/edges", "Add a relationship", "InventoryEdgeInput", "InventoryEdge", "user", 201, "type runs-on, part-of, depends-on, routes-to, backed-up-by, monitored-by, stores-on or provisions; via optional; reason required. Needs write (or Inventory management) on the from asset and read on the to asset. 409 for a cycle in runs-on or part-of. Audited."},
{"DELETE", "/api/inventory/edges/{id}", "Remove a relationship", "", "OK", "user", 200, "Manual edges only; discovered and plugin edges disappear with their evidence. Same access as adding."},
{"POST", "/api/inventory/edges/{id}/decision", "Confirm or reject a suggested relationship", "InventoryDecision", "InventoryEdge", "user", 200, "decision confirm (it becomes manual, keeping the evidence) or reject (never suggested again). Same access as adding."},
{"GET", "/api/inventory/matches", "List suggested identity matches", "", "InventoryMatch[]", "user", 200, "Pairs of assets that share weak identifiers, and conflicts between strong ones. Infrastructure administration or Inventory management."},
{"POST", "/api/inventory/matches/{id}/decision", "Accept or reject an identity match", "InventoryDecision", "InventoryMatch", "user", 200, "accept merges (the primary facet by precedence) or reject. Both assets must be readable. Audited as inventory.merge."},
{"GET", "/api/inventory/graph", "Read the service map", "", "InventoryGraph", "user", 200, "focus (an asset ID) with depth 1–4, or the whole visible inventory. kinds, types, tag, owner, stage, criticality and health filter; groupBy server, project, stage, owner, workspace, site, kind or a tag key. Over 400 nodes, returns groups with counts and aggregated health instead of members; expand names groups to open. layers adds health, incidents, findings, changes (last 24 h) or traffic (when Observability provides it)."},
{"GET", "/api/inventory/health", "Read asset health", "", "InventoryHealth[]", "user", 200, "ids (up to 500). State down, degraded, maintenance, ok or unknown, with the reasons (signal, level, since) and the at-risk, unprotected and unwatched markers."},
{"POST", "/api/inventory/impact", "Analyse the impact of an operation", "InventoryImpactInput", "InventoryImpact", "user", 200, "targets (asset IDs or keys) with operation (stop, restart, reboot, upgrade, delete, restore, scale-down, disconnect), or route (a catalog METHOD and path) with its path values, resolved through the operation registry. Down, interrupted, at risk, unprotected and will-alert groups, owners and on-call, incidents, maintenance, scheduled backups and recent changes. hidden counts affected assets the caller may not read, without naming them. incomplete when the depth or size cap was reached. Reads only; nothing is recorded."},
{"GET", "/api/inventory/export", "Export the inventory", "", "", "user", 200, "format csv or json; what assets (default) or graph (json only: nodes and edges). The same filters as the list. Only assets the caller may read; facts as declared per kind; never secrets. Streams up to 100,000 rows. Audited as inventory.export with the filters and the row count."},
{"POST", "/api/inventory/import", "Import manual hardware", "InventoryImportInput", "InventoryImportResult", "user", 200, "CSV (2 MiB) with a header row naming attribute fields; dryRun returns what would be created or updated (matched by assetTag or serial) and each row's errors. Inventory management. Audited."},
{"GET", "/api/inventory/kinds", "List asset kinds", "", "InventoryKinds", "user", 200, "Core and installed plugins' asset kinds with their fact fields, tracked fields, icons and categories, and the edge types."},
{"GET", "/api/inventory/sources", "List inventory sources", "", "InventorySource[]", "admin", 200, "Each collector's last run, duration, counts, error and unreachable environments or connections."},
{"POST", "/api/inventory/sources/{source}/collect", "Collect a source now", "", "Job", "admin", 202, "Runs the collector on the leader; 409 while it is running."},
{"GET", "/api/inventory/views", "List saved inventory views", "", "InventoryView[]", "user", 200, "The caller's own views and those shared with their groups or the organization. Data in a view is always read as the viewer."},
{"POST", "/api/inventory/views", "Save an inventory view", "InventoryViewInput", "InventoryView", "user", 201, "kind map or list; group and organization views need their managers or an administrator."},
{"PUT", "/api/inventory/views/{id}", "Update a saved inventory view", "InventoryViewInput", "InventoryView", "user", 200, "Owner or administrator; version required, 409 when it changed."},
{"DELETE", "/api/inventory/views/{id}", "Delete a saved inventory view", "", "OK", "user", 200, "Owner or administrator."},
{"GET", "/api/inventory/projects", "List projects", "", "InventoryProject[]", "user", 200, "Every project with its asset count among assets the caller may read."},
{"POST", "/api/inventory/projects", "Create a project", "InventoryProjectInput", "InventoryProject", "user", 201, "Inventory management. name 1–80 characters, unique ignoring case. Audited."},
{"PUT", "/api/inventory/projects/{id}", "Update a project", "InventoryProjectInput", "InventoryProject", "user", 200, "Inventory management. Audited."},
{"DELETE", "/api/inventory/projects/{id}", "Delete a project", "", "OK", "user", 200, "Inventory management. Assets keep everything else; their project is cleared. Audited."},
{"GET", "/api/inventory/backstage", "Read the Backstage import settings", "", "InventoryBackstage", "admin", 200, "Repositories with the import turned on, their paths and each one's last result."},
{"PUT", "/api/inventory/backstage", "Update the Backstage import settings", "InventoryBackstage", "InventoryBackstage", "admin", 200, "repositories: [{repositoryId, paths}] (up to 50 paths each). Read-only import of catalog-info.yaml; nothing is written to the repositories. Audited."},
{"GET", "/api/inventory/settings", "Read inventory settings", "", "InventorySettings", "admin", 200, "Collection interval, inference, DNS enrichment, warranty alert days, owner requirement and the impact policy. History retention follows the audit trail's."},
{"PUT", "/api/inventory/settings", "Update inventory settings", "InventorySettings", "InventorySettings", "admin", 200, "Changing the impact policy is a step-up operation by default. Audited."},
```

`PUT /api/resources/{kind}/{id}` keeps its entry. Its note gains "and inventory asset kinds (by key)", and the `kind` enum in `Specification()` adds the inventory kinds.

### 8.3 MCP, CLI and events

- **MCP read tools**: `inventory_search`, `inventory_asset`, `inventory_relationships`, `inventory_impact`. They let an assistant answer "what breaks if I reboot X". There are no MCP write tools in the first phases.
- **CLI**: `wmi inventory list|get|export|impact|import`.
- **Events**: [§6.1](#61-collectors). Each webhook delivery is filtered by the webhook owner's reach, like other event deliveries.

## 9. Plugin API 6: `contributes.assets`

Plugin API 6 is shared with the [dashboard design](dashboard-workspace.md#123-plugin-api-6-contributeswidgets) (`contributes.widgets`). Both land in the same API version, and Core's `API` becomes 6 when the first of them ships. Plugins written for API 1–5 are unchanged.

### 9.1 What a plugin can contribute

- **Asset types**, with declared facts, identifiers, tracked fields and a health mapping.
- **A collection handler** returning assets and edges, paged.
- **Edges** between its own assets, and to Core assets by **identifier** (never by Core's IDs, which plugins cannot read).
- **Disruptive actions** bound to its asset types, so impact shows before they run.
- **Prompt refresh** through an event, when the plugin learns of a change before the next collection.

### 9.2 Manifest

```json
"contributes": {
  "assets": {
    "types": [{
      "id": "device",
      "label": "UniFi device",
      "category": "network",             // compute, network, storage, data, web, security, monitoring, cloud, other
      "class": "network.switch",          // optional shared class across plugins (cloud.server, storage.bucket …)
      "icon": "router",
      "hardware": true,                   // shows lifecycle and warranty fields; lists on the Hardware page
      "facts": [
        {"key": "model", "label": "Model"},
        {"key": "firmware", "label": "Firmware", "track": true},
        {"key": "ip", "label": "Address", "track": true},
        {"key": "uptime", "label": "Uptime", "format": "duration"}
      ],
      "identifiers": ["mac", "serial"],   // schemes the handler may report for this type
      "hardwareFacts": {"manufacturer": "Ubiquiti", "model": "model", "serial": "serial"},
      "health": {"key": "state", "map": {"connected": "ok", "upgrading": "maintenance", "disconnected": "down"}, "default": "unknown"},
      "detail": "devices",                 // a tab with a detail table: the asset page links to #plugin/<id>/devices?detail=<external id>
      "bind": "server"                     // optional: these assets inherit the readability of the Core server they correlate with (§9.4)
    }],
    "source": "inventory",                 // a read handler
    "interval": "15m",                     // 5m–24h
    "relations": [                       // the plugin's own verbs, each mapped to a Core edge type
      {"id": "uplinks-to", "type": "depends-on", "label": "uplinks to"},
      {"id": "contains", "type": "part-of", "reverse": true, "label": "contains"},
      {"id": "runs-as", "type": "same-as", "label": "is"}
    ]
  },
  "actions": { "restart": { "file": "main.ts", "export": "restart", "mode": "job",
                            "asset": {"type": "device", "operation": "restart"} } }
}
```

The collection handler gets `{ cursor? }` and returns `{ assets, relations, removed?, cursor? }`, the shape the network, storage and cloud plugin designs use:

```json
{
  "assets": [{
    "type": "device", "id": "6650b2…", "name": "USW-24 rack A",
    "facts": {"model": "USW-24-PoE", "firmware": "7.1.66", "ip": "10.0.0.2", "state": "connected"},
    "identifiers": {"mac": ["74:ac:b9:…"], "serial": "F09F…"}
  }],
  "relations": [
    {"from": {"type": "device", "id": "ap-1"}, "to": {"type": "device", "id": "6650b2…"}, "relation": "uplinks-to", "detail": {"port": 7}},
    {"from": {"identifier": "mac:bc:24:11:…"}, "to": {"type": "device", "id": "6650b2…"}, "relation": "uplinks-to"}
  ],
  "removed": [{"type": "device", "id": "old-1"}],
  "complete": true,
  "cursor": null
}
```

Rules:

- **Facts are validated against the manifest.** Undeclared keys are dropped, values are capped at 1 KiB each, and fact values must be strings, numbers or booleans. The facts list appears in the install review: "Adds inventory asset types: UniFi device (model, firmware, address, uptime)".
- **Relations map to Core's types.** Each declared relation names one of the eight edge types, or `same-as` (a correlation hint: it merges only when Core's own rules on trusted identifiers agree, otherwise it becomes a suggested match). `reverse: true` swaps the direction ("site contains device" is stored as device part-of site). The verb is kept as the edge's label. The install review lists the relations: "Adds relations: uplinks to (depends-on), contains (part-of)".
- **`removed`** expires assets at once, without waiting for two missed collections.
- **Identifier edges are resolved by Core.** An endpoint given as `{"identifier": "mac:…"}` is resolved by Core against trusted identifiers. If nothing matches, the edge is kept as **unresolved** (not drawn) and listed on the plugin's source status. The plugin learns nothing about whether or what it matched.
- **Plugins cannot read the inventory.** There is no `ctx.wmi.inventory` read API in this phase. A plugin that needs Core data keeps using the `wmi` operations it declared (API 4), which run as the calling admin and are reviewed at install. This keeps a third-party plugin from mapping the whole estate.
- **`ctx.inventory.refresh(type?, id?)`**, in an event handler or action, asks Core to collect this plugin's source again soon (debounced to once a minute).
- **Budgets**: 20,000 assets and 100,000 edges per connection, pages of 1,000, 30 seconds per page, and the plugin runtime's existing egress allowlist and SSRF guard for every call the handler makes.
- **Removing a plugin or connection** marks its assets removed and its edges gone at the next sweep. Manual edges to them become stale.

### 9.3 Actions on assets

An action with `asset: {type, operation}` can be run from the asset page as well as the plugin's table. Before it runs, Core shows `ImpactSummary` for that asset and operation. `operation` is one of the operations in §7.2, and decides the walk. If the manifest marks the action `stepUp: true`, step-up is required as for any plugin action. The impact panel is added to it, not instead of it.

### 9.4 Who sees plugin assets

Plugins are administrator-only today. Plugin assets follow the same rule, with two widenings:

- **`bind: "server"`** (or `stack`, `swarm`): an asset that correlates with a Core asset of that kind (a Tailscale node with a server, a Portainer stack with a stack, a Zabbix host with a server) is readable by whoever can read the Core asset. The binding comes from correlation on trusted identifiers, never from a plugin's say-so.
- **Publishing**: an administrator publishes a plugin's asset types to groups under **Inventory settings → Plugin assets**. This reuses the dashboards design's `dashboard_plugin_publications` with a new `inventory:<type>` subject. Publishing is audited, and actions stay admin-only.

People with the **Infrastructure administration** right read all plugin assets.

### 9.5 Sibling plugin designs

Each plugin designs its own types. These are the shapes the inventory expects, so the plugin sessions can align:

| Plugin | Asset types | Identifiers | Edges |
|---|---|---|---|
| UniFi | device (switch, AP, gateway; hardware), client, network | mac, serial | AP/switch **depends-on** uplink device (`via: uplink`); client (by mac) **depends-on** device |
| Tailscale / Headscale | node, tailnet | hostname, ip (tailnet), machine key hash | node **part-of** tailnet; correlates with servers (`bind: server`) |
| TrueNAS | system (hardware), pool, dataset, share | serial, hostname | dataset **part-of** pool; share **part-of** dataset; Proxmox storage or Docker volume **stores-on** share (by NFS/SMB export path and host) |
| Ceph | cluster, pool, OSD, MON | fsid, hostname | OSD **runs-on** server (by hostname/machine-id); pool **part-of** cluster; Proxmox RBD storage **stores-on** pool |
| S3 / Backblaze | bucket | endpoint + bucket name | backup-repository **stores-on** bucket (rule `backup.bucket`) |
| Hetzner, OVH, DigitalOcean, AWS | server (class `cloud.server`), volume, load balancer, IP, network, firewall, bucket (class `storage.bucket`), region and scope pseudo-assets | provider-id, cloud-instance:<provider>, arn, mac, ip, s3-bucket | their relations (`in-scope`, `in-region` → part-of; `attached-to` → stores-on; `member-of` → part-of; `protected-by`, `resolves-to` → depends-on; `balances` → routes-to; `snapshot-of` → backed-up-by; `runs-as` → same-as; `stores-for` → stores-on, reversed) |
| CrowdSec | bouncer, machine (agent) | hostname | bouncer **runs-on** server; server **monitored-by** machine (`via: crowdsec`) |
| Guacamole, Authentik RDP | connection | hostname, ip | connection **depends-on** server (an access path; shows in impact as "remote access lost") |
| Vaultwarden | — (an app) | — | `contributes.apps` already ties it to its stack. No asset types needed |
| Portainer | endpoint, stack (a **Core** source, `core:portainer:<import>`) | docker-engine-id | Portainer is imported by Core's `imports` module (migration design, decision Q1), not a plugin. While an import's side-by-side sync is on, a Core collector reports its endpoints and stacks and binds them to Core's environments and stacks (`portainer.import`), so nothing appears twice. Its origin is `discovered`, not `plugin` |
| WHMCS | service (a hosting product) | provider-id of the provisioned server (OVH, Hetzner) | service **provisions** the OVH or Hetzner server (cloud design O4) |
| NetBox (planned) | device, VM, site, rack, cable | serial, mac, fqdn, ip | device **part-of** rack and site; cables as `uplinks-to` (depends-on via cable) |
| Zabbix (`wemanageit.zabbix`) | host, service | hostname, ip, serial, mac, zabbix-host-id (plugin-scoped) | `bind: server`; server **monitored-by** Zabbix host; service **part-of** host; open problems feed health as `degraded`/`down` |

## 10. UI

The pages follow [DESIGN.md](../../DESIGN.md) and the Graphite evolution contract: state by icon and text as well as colour, keyboard paths for everything, and no decoration.

### 10.1 Where it lives

Pages are added to the **Infrastructure** area in `web/src/lib/workspaces.ts` (`pageAreas`), with nav entries in `App.tsx`:

| Page | Hash | Who sees it |
|---|---|---|
| **Inventory** | `#inventory` | Everyone signed in (filtered) |
| **Service map** | `#inventory/map` (`?view=<id>`, `?focus=<asset id>`) | Everyone signed in (filtered) |
| **Asset** | `#inventory/asset/<id>` | Whoever can read the asset |
| **Hardware** | `#inventory/hardware` | Everyone with any hardware asset visible |
| **Matches** | `#inventory/matches` | Infrastructure administration, Inventory management |
| **Inventory settings** | Settings → Inventory | Administrators |

The existing **Resources** page is **replaced** by Inventory once phase B ships (decision 6): its nav entry goes, `#Resources` opens Inventory filtered to the catalog's kinds, and its tag, description and quick-link editing lives on the Asset page. `GET /api/resources` and `PUT /api/resources/{kind}/{id}` stay for API clients.

### 10.2 Inventory (list)

- **Columns**: health, name, kind, location (server, cluster or provider), owner, stage, criticality (effective, with the set value in brackets when different), tags, last seen. Column choice is saved per person (local) or in a saved view.
- **Filters**: text (name, key, serial, MAC, address, tag, description), kind and category, owner (including "No owner"), stage, criticality, health, source (Core module or plugin), lifecycle, warranty before, state (present, missing, removed).
- **Group by**: none, kind, server, stage, owner, Automation workspace, site, or a tag key.
- **Bulk actions** (for what the person may edit): set owner, criticality, stage, tags; export the selection.
- Server-side paging, 50 per page, as the containers list already does.
- An attention strip at the top: **criticality 1 without an owner**, **unprotected**, **unwatched**, **warranty ending in 90 days**, **suggested edges to review**, **identity conflicts**.

### 10.3 Service map

- **Layout**: a layered (left-to-right) layout. Entry points (domains, routes, services) are on the left, then workloads, then compute, then storage and data on the right. Edges are drawn as orthogonal lines with an arrow, with style by type: solid for runs-on and part-of, dashed for depends-on, dotted for suggested, and thin grey for monitored-by and backed-up-by, which are hidden behind a **Show protection** toggle.
- **Focus mode** (the default from an asset): the asset plus its neighbourhood to a depth of 1–4, upstream, downstream or both.
- **Overview mode**: groups as boxes (by the chosen grouping) with counts and aggregated health. Expand one or all.
- **Health overlay**: each node shows its state icon and label. The at-risk outline propagates along edges. Incidents (sibling design) add a badge with the incident number, compliance findings a badge with the count, and recent changes a dot with the time.
- **Side panel** on selection: facts, owner, criticality, health reasons, relationships with evidence ("discovered: Compose label com.docker.compose.project = shop"), recent changes, quick links, and the actions the person may run (open in its module, run impact, add edge).
- **Editing** (with permission): draw an edge from a node's handle, or **Add relationship** in the panel with a type and reason. Confirm or reject suggested edges inline.
- **Filters and layers**: the list filters (project included), plus edge types, layers (health, incidents, findings, changes, traffic) and **Hide automation and delivery** (on by default).
- **Saved views**: name, share with a group or the organization, pin node positions.
- **Keyboard**: Tab enters the graph. Arrow keys move along edges (with the edge type announced). Enter opens the side panel, `F` focuses, `+`/`-` changes depth, `/` filters. Every view has a **Table** toggle showing the same nodes and edges as an accessible list. That table is the screen-reader path, not the canvas.
- **Rendering**: SVG for up to about 1,500 nodes, laid out in a Web Worker so the page stays responsive. The layout engine is **elkjs** (EPL-2.0, layered algorithm), lazy-loaded in a Web Worker on this page only (decision 5). The renderer is a reusable `GraphView` component, which the Observability workspace's node graph and trace service graph use too.
- **Mobile**: the list and the table view. The canvas is view-only below 768 px.

### 10.4 Asset page

- **Header**: name, kind icon, health, effective criticality, owner, stage, tags. Actions: Open in module, Impact…, Edit attributes, Add relationship, Export.
- **Tabs**:
  - **Overview**: facts, by facet for merged assets ("Server", "Proxmox guest", "Hetzner instance").
  - **Relationships**: a small focus map plus a table of edges, with origin and evidence.
  - **Timeline**.
  - **Hardware** (for hardware assets and servers): lifecycle and warranty fields, with discovered and overridden values side by side.
  - **Identifiers**.
  - **Notes**.

### 10.5 Hardware page

Snipe-IT's daily view: hardware assets (servers with DMI facts, plugin hardware types, manual hardware) with manufacturer, model, serial, asset tag, site and rack, lifecycle, warranty end (sorted, with 90- and 30-day markers), and end of life. It offers CSV import and export. Alerts fire through the alerts module (`inventory.warranty`) at the configured days.

### 10.6 Panels on existing pages

- **Relationships panel**, added to the detail views of servers, stacks, containers, websites, backup policies, monitors, Proxmox guests and plugin detail rows (for plugin types with `detail`): upstream and downstream counts, owner and criticality, and a link to the map focused there.
- **`ImpactSummary`** in the confirmations and plan reviews of [§7.1](#71-where-it-appears).
- **Dashboard widgets** (dashboards phase d or later): **Service map** (a saved view), **Inventory counts**, **Warranty ending**, **Unprotected critical assets**.

## 11. Permissions, workspace scoping and security

### 11.1 Who sees an asset

Each asset row stores `perm_kind`/`perm_id` (and `workspace_id` where it applies). Reading follows the existing rules:

| Asset | Readable when |
|---|---|
| Kinds guarded by a resource-mode kind (`server`, `stack`, `swarm`, `registry`, `backup-policy`, `uptime-monitor`, `status-page`, `procedure`, `repository`, `build`, `checkout`) | `platform.Reaching(r, "read")(perm_kind, perm_id)`, exactly as the Resources catalog does |
| Containers, volumes, Kubernetes objects, engine-level assets | `read` on their server. Kubernetes objects are also limited to the namespaces of the person's `kube_access` |
| Websites | Website membership (`website_members`) or administrator |
| Fleets | `fleet_group_access` or administrator |
| Automation kinds (http-route, connection-resource, object-storage, action, flow, schedule) | Workspace membership, with restricted folders hiding items as in Workspaces. Non-members get 404 |
| Domains and certificates | Readable when at least one asset that references them is readable |
| Proxmox clusters, nodes, guests, storage; backup repositories | Administrator, Infrastructure administration (Proxmox), Backup operations (repositories), or through a merged or bound Core asset the person can read (they see the Core facet only) |
| Plugin assets | §9.4 |
| Manual assets | Everyone signed in reads `service` and `external` assets; `hardware` follows Inventory management, Infrastructure administration or a bound server. Owners always read their own |

The reach set is computed once per request: a `[]string` of readable keys or "everything", as `resources.scope` does, cached for the request. Graph and impact queries take it as a parameter. **Transparent mode** makes everything readable, as elsewhere.

Workspaces in WeManageIt are Automation namespaces. Infrastructure has no workspace, so "group by workspace" groups only Automation-scoped assets and puts the rest under **No workspace**. For infrastructure, the optional **project** (§4.5) is the grouping and scoping label. It narrows lists, maps, exports, compliance scopes and dashboards, but it never widens or grants access.

### 11.2 Who changes what

| Change | Allowed for |
|---|---|
| Attributes, notes and tags on an asset | `write` on its resource-mode kind; or Infrastructure administration (infrastructure kinds), Backup operations (backup kinds); or the new **Inventory management** right; criticality and stage also for managers of the owner group. Administrators always |
| Manual edges, confirming or rejecting suggestions | `write` (or Inventory management) on the *from* asset and `read` on the *to* asset |
| Projects | Inventory management or administrators |
| Manual assets, CSV import | Inventory management or administrators; `service` assets also for managers of their owner group |
| Merges, splits | Infrastructure administration, Inventory management or administrators; both assets must be readable |
| Settings, impact policy, publishing plugin asset types, collecting now | Administrators |

**Inventory management** is a new right in `auth` (`Rights`, beside Infrastructure administration and Backup operations). It covers manual assets, hardware and lifecycle fields, ownership, edges and imports. It grants no power over the resources themselves: it cannot restart a container or read a secret. It is meant for the asset-manager role that Snipe-IT serves.

Writes that go through `serveAs` keep its rules: a raised request is audited with the permission that allowed it, and never reveals masked values.

### 11.3 Audit and step-up

- **Audited** (`platform.Entry`): `inventory.asset.create|delete`, `inventory.attributes`, `inventory.note`, `inventory.edge.add|remove|confirm|reject`, `inventory.merge|split`, `inventory.import`, `inventory.export` (filters and row count, not the rows), `inventory.view.share`, `inventory.settings`, `inventory.plugin.publish`.
- **Step-up** (`X-WMI-Step-Up`, in the default `StepUpOperations`): `PUT /api/inventory/settings` when the impact policy changes, and `POST /api/inventory/import` without `dryRun`. Bulk export can be added by administrators through the existing policy. Reads stay free of step-up.
- **Impact is advisory.** `POST /api/inventory/impact` is a read and records nothing. The operations it describes keep their own step-up, approval and digest checks.

### 11.4 Secrets and redaction

- **Facts are allowlisted per kind** (§6.3). Collectors never store environment values, labels outside Compose and Swarm, connection resource values, plugin connection settings, registry credentials or anything sealed with `Vault.Seal`/`SealFor`.
- **Connection resources**: the `connres.host` rule reads only the resource type's **non-secret** fields that the type marks as an address (`host`, `endpoint`, `url` without credentials). The values are parsed in memory, and only the host is kept as evidence. Secret fields are never decrypted by the inventory. It calls `connresources` for a redacted view, not the database.
- **URLs** in facts and evidence (repository URLs, monitor URLs, backup repository URLs) are stored with credentials and query strings removed.
- **History and audit** run the existing redaction over diffs.
- **Logs**: collectors log counts and errors, never facts.

### 11.5 Outbound requests and the SSRF guard

The inventory makes **no outbound requests of its own**:

- Core collectors read the database or call the modules' existing functions, which already go through their transports (agents, engines, the Proxmox client with its pinned fingerprint).
- Plugin collection runs in the plugin runtime, under its egress allowlist and `internal/probe/guard.go`.
- **DNS enrichment is on by default** (decision 10). Domain assets are resolved through the guard's resolver to find the servers they point to (rule `dns.resolve`). Nothing connects to the answers. Lookups are rate-limited (one per name per 30 minutes, 200 per collection), and administrators can turn it off under Inventory settings.

### 11.6 Agents and trust

- DMI and machine-id are part of the host status the agent already reports over the authenticated agent channel. There is no new task and nothing new to sign.
- Identifiers from unapproved or revoked servers are stored with `trusted=false`. They are shown, but never used to merge, bind plugin assets or resolve plugin edges (§4.4). This keeps a newly enrolled agent from claiming an existing VM's SMBIOS UUID to take over its owner, criticality or plugin readability.
- Conflicting strong claims raise `inventory.identity-conflict` alerts.

## 12. Phases and merge requests

The phases are built in order on one branch, one commit series per phase, and the Core features of this round are combined into one merge request. Each phase includes:

- Go tests;
- browser tests (`npm run test:inventory`);
- `docs/INVENTORY.md` updated;
- the `spec.go` entries with regenerated `docs/openapi.json`, `docs/API.md`, clients and CLI operations;
- a check in the running app with `TLS=off`.

| Phase | Name | Contents | Depends on |
|---|---|---|---|
| **A** | Inventory foundation | The `inventory` module and migrations 1–2; the collector framework (leader work, fingerprints, budgets, `Touch`, events); collectors for servers and clusters, hosts, agents, fleets, stacks and stack services, containers and volumes, registries; identifiers (agent machine-id and DMI in `hostinfo`); merging on strong identifiers with the approval rule; history swept with the audit retention; `GET` assets, asset, lookup, kinds, sources, export (CSV/JSON); reach filtering (§11.1); the Inventory list and Asset page (Overview, Identifiers, Timeline with history only) | — |
| **B** | Relationships | Every rule in §6.2 not in A (Swarm, Kubernetes, Proxmox, websites, domains, endpoints and certificates, DNS enrichment, uptime and status pages, backups, routes, storage, connection resources, plugin apps and exposure, Portainer import); inferred edges and their review; manual edges; matches (weak identifiers, conflicts, split); relationships API; the Relationships tab and panel on existing pages; **Resources replaced by Inventory** | A |
| **C** | Ownership, projects and hardware | Migration 3 (attributes, projects, the `services` view); attributes API with overrides; effective criticality, owner and project; stage from tags; bulk edit; the Hardware page; CSV import; warranty alerts; Proxmox SMBIOS and MACs in discovery; the **Inventory management** right (in `auth`) | A |
| **D** | Service map | `GraphView` (elkjs in a worker, SVG, keyboard, table view); the graph API with grouping and expansion; health evaluator and `GET /health`; health overlay and live updates (the dashboards stream hub when present, otherwise polling every 15 seconds); migration 4 and saved views; layers for changes | B |
| **E** | Impact | The impact engine and operation registry; `POST /impact`; `ImpactSummary`; registrations by hosts, proxmox, containers, stacks, swarm, kubernetes, backups, registries, uptime, websites; `impact` snapshot columns on the plan tables (each module's next migration version) and recomputation at run; the impact policy and its settings; MCP `inventory_impact` | B, C (criticality) |
| **F** | Plugin API 6: assets | `contributes.assets` in `pluginkit` (validation, relations vocabulary, install review lines), the plugin collector, identifier edges, `bind` and publication, `ctx.inventory.refresh`, asset-bound actions with impact; the fixture plugin `web/tests/fixtures/plugin-api6-assets`; `docs/PLUGINS.md`. Coordinated with the other API 6 items (dashboard widgets, search, metrics, import providers, Core-to-plugin provisioning) in the Plugin API 6 work | A, B |
| **G** | Interlocks | The hooks for Incidents (`services` view, `ServicesFor`, `Impact`, `Changes`), Search (documents and change feed), Compliance (`Resolve`, `Relations`, `ProjectOf`, findings in health), Observability (trace edges overlay, `nodes`/`edges` frames); dashboard widgets; MCP read tools and CLI | D, E, and the sibling features as they land |
| **H** | Backstage import | §6.6: the read-only `catalog-info.yaml` import from known repositories | C |
| **Later** | NetBox plugin | In the plugins repository, on API 6 (§3.1, §9.5). Not part of this Core branch | F |
| **F1–Fn** | Plugin repository | One MR per plugin in `wemanageit-plugins`, following [§9.5](#95-sibling-plugin-designs), owned by each plugin's design | F |

## 13. Interlocks with sibling designs

These features were designed in parallel and approved together. This section states what the inventory **provides** and what it **expects**, without duplicating their designs. The Go hooks live in `internal/modules/inventory/hooks.go` and take the caller's `platform.Reach`, so no sibling can read more through them than through the API.

| Sibling | Inventory provides | Inventory expects |
|---|---|---|
| **[Incidents and on-call](incidents-oncall.md)** | Its §4.6 hooks as Go functions (no SQL view, §5.3): `Services(ctx, ids)` returning `{ID, Name, OwnerTeamID, Tier}`; `AssetsFor(ctx, keys)`; `ImpactFor(r, targets, op)`; `ServicesOf(ctx, asset)`; `ServicesFor(ctx, kind, id) []uuid` (the services an alert's resource is part of, through `part-of`, `runs-on` and `routes-to`, up to 4 hops); `Impact(ctx, serviceIDs, reach) {Upstream, Downstream, Depth}`; `Changes(ctx, serviceIDs, from, to, reach)` from `inventory_changes`. Owner groups for routing; the incident page's map from `GET /api/inventory/graph?focus=` | `inventory.Incidents` set by `server.go`: open incidents per asset, for health and impact context; `inventory.OnCall`: who is on call for an owner group, for impact's people |
| **[Search everything](search.md)** | The stored snapshot of containers, workloads, ports and images (its §13.1), so Search never queries agents live; `inventory.Documents(ctx, since)` and the `inventory.*` events as the change feed; `perm_kind`/`perm_id`/`workspace_id` on each row for ACL keys | Search owns the index and the top bar. Once Search ships, the Inventory filter box can send `q` through `/api/search/results?q=type:…` instead of its own syntax |
| **[Compliance and drift](compliance-drift.md)** | Asset keys of the same `kind:id` form (§4.1); `Resolve(ctx, key)` (with the `stack:<env>/<project>` and `environment:` aliases); `Relations(ctx, key, depth ≤ 2, reach)` for policy inputs; `ProjectOf(ctx, key)` for workspace and project scores (decision 2 and its Q2); owners for default waiver owners; tracked facts and history as drift evidence | `inventory.Findings` set by `server.go`: open findings per asset, for health and the asset page's Compliance panel (served by `GET /api/compliance/assets/{asset}`) |
| **[Observability workspace](observability-workspace.md)** | The `GraphView` renderer and the `nodes`/`edges` frames for its node graph; the `wmi-inventory` data source reads assets and edges through the API authorizer as the viewer | Trace-derived service-graph edges (`wmi_service_graph_*`) offered as `trace` edges with rate and errors for the **traffic** layer |
| **Dashboard** (approved) | Widgets in §10.6; Plugin API 6 shared | The stream hub and plugin publications, when present |
| **Status** (built) | Monitors as monitored-by edges; impact's "will alert" and **Schedule maintenance** link | — |
| **Plugin designs** (network, storage, cloud, security, migration) | `contributes.assets` with the relations vocabulary and identifier schemes of §4.4 and §9.2; `provisions` for WHMCS → OVH | Each plugin's asset types and relation mappings (§9.5) |

## 14. Test plan

The development machine has no Docker. As in the Status and Websites work, tests use the fake engines and fixtures the server tests already have, run against Postgres. Live acceptance on a real estate is listed separately.

**Go unit tests** (`internal/modules/inventory`):

- Each discovery rule in §6.2 against a fixture batch: edges, evidence and `via`.
- Fingerprints: unchanged facts write nothing; tracked changes write one history row; untracked changes write none; a new container ID with the same key records **recreated**.
- Removal: an incomplete batch removes nothing from unreachable environments; a complete one removes after two misses; rediscovery restores the same ID, attributes and history.
- Correlation: strong + strong merges; weak only suggests; rejected pairs stay rejected; split restores facets; **an unapproved server claiming a guest's SMBIOS UUID does not merge**; conflicting trusted claims flag both and raise an alert.
- Effective criticality and owner across chains and cycles.
- Health: each signal maps to its state; at-risk propagation; maintenance overrides down for planned work.
- Impact: each edge type's effect; redundancy (Swarm replicas, Kubernetes ready pods) lowers down to reduced capacity; depth and size caps report `incomplete`; hidden assets are counted and never named.
- Facts allowlist: environment variables, labels and connection secrets never reach `facts`, evidence, history, export or logs (seeded secrets searched for in every output).
- `infer.env-host` reads only names that match and never values of secret-looking names.

**Permissions** (`internal/server` tests, which go through `Auth` and `serveAs`):

- Roles mode, resource mode and transparent mode: the list, asset, relationships, graph, impact, history, timeline and export return only readable assets. Edges to unreadable assets are absent. Domains and certificates follow their referrers.
- Automation workspace members versus non-members (404), and restricted folders.
- Kubernetes namespace limits from `kube_access`.
- Plugin assets: admin only; `bind: server` follows server read; publication to a group.
- Writes: each row of §11.2, including the Inventory management right and owner-group managers; raised requests audited with the permission.
- Step-up required for import and impact policy changes.

**API contract**: `TestContractCoversRegisteredManagementRoutes`, `TestContractReferencesAndExport` and `TestClientsFresh` with the new entries; `web/tests/api.mjs` validates responses against the schemas.

**Migrations**: applying 1–4 twice is a no-op; two Cores starting together (advisory lock); a Core database snapshot succeeds (no triggers or functions).

**Replicas**: collectors run only on the leader; a follower serves reads and health; leader failover resumes collection without duplicate history (a `TakeOver` test like audit's).

**Plugin API 6** (`internal/modules/plugins` `TestAPI6Assets`, fixture plugin `plugin-api6-assets` using `ctx.store`): manifest validation errors; undeclared facts dropped; identifier edges resolved and unresolved; paging with `next`; budgets; removal of the plugin; asset-bound action shows impact; install review lines.

**Browser tests** (`web/tests/inventory.mjs`, `inventory-map.mjs`, against a fresh Core with `TLS=off`):

- List filters, grouping, bulk edit, export download.
- The asset page tabs.
- The map: focus, depth, grouping, expand, health badges, adding and confirming an edge, saved views, and the table toggle.
- Keyboard-only navigation of the map, and an axe check on every page.
- `ImpactSummary` in a container stop and a host package plan.
- The hardware CSV dry run and import.

**Performance**: a seeded installation with 50,000 assets and 200,000 edges. Collection of an unchanged source under 2 seconds; list page under 300 ms; focus graph (depth 3) under 500 ms; whole-map grouped view under 1 second; impact on a busy server under 1 second; layout of 1,500 nodes in the worker under 2 seconds on the CI runner's browser.

**Live acceptance (INVENTORY-LIVE, not in CI)**: a real estate with a Proxmox cluster and agent-enrolled guests (merge by SMBIOS UUID), a Swarm, a Kubernetes cluster, websites with domains, backup policies to S3, uptime monitors, and the UniFi and TrueNAS plugins once they implement API 6. Check the map against reality, reboot a guest through a host package plan, and compare the impact shown with what actually went down.

## 15. Decisions

The open questions were answered on 2026-10-22. The design above already reflects each answer.

1. **Stage naming.** "Stage" comes from tags or the attribute. Environments get no new field.
2. **Grouping and scoping.** An optional **project** label is added to every asset, infrastructure included (§4.5, §5.3). It groups and scopes lists, maps, exports, compliance and dashboards. It is not a permission boundary.
3. **Hidden impact.** The panel shows "+ N more you cannot see": a count, never names.
4. **Typed confirmation for criticality 1.** Off by default. The impact policy (§7.5) can turn it on.
5. **Graph layout.** elkjs, lazy-loaded in a Web Worker.
6. **The Resources page.** Replaced by Inventory, filtered to its kinds, once phase B ships. The API stays.
7. **`part-of`.** Added. `provisions` is added too, for WHMCS → OVH (cloud plugins design, O4).
8. **Inferred edges.** On, as suggestions only. Network-based inference stays off.
9. **Edit right.** A new **Inventory management** right.
10. **DNS enrichment.** On by default, through the probe guard's resolver, with no connections made.
11. **Imports.** Both are planned: the read-only Backstage `catalog-info.yaml` import in Core (phase H), and a NetBox plugin in the plugins repository (after API 6).
12. **History retention.** Follows the audit trail's retention setting.

Decisions from other designs that shape this one:

- **Portainer** is imported by Core's `imports` module, not a plugin (migration design, decision 10 Q1). The inventory correlates its endpoints and stacks.
- **Compliance** scopes and scores by project, falling back to `resource_metadata` until projects exist (its Q2).
- **Plugin API 6** carries `contributes.assets` beside widgets, search, metrics, fact collectors, import providers and Core-to-plugin provisioning, coordinated in one API version.
