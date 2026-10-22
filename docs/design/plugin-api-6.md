# Plugin API 6: plugins inside Core's security boundary

Status: design merged from approved designs; built in phases (see [Phases](#phases)). The reference is
[PLUGINS.md](../PLUGINS.md#plugin-api-6); this records the design.

API 1–5 made plugins draw pages and reach their own service. API 6 lets them take part in Core: in workspaces, behind
approvals, without holding their own credentials, and as sources for the inventory, search, compliance, incidents and
observability. It merges the "API 6 needs" of five approved plugin designs and the plugin parts of five approved Core
designs into one list:

| Short name | Design | Where |
| --- | --- | --- |
| network | UniFi, Tailscale, Headscale (`network-plugins.md` §7, items 1–18) | wemanageit-plugins |
| storage | TrueNAS, Ceph, S3, Backblaze (`storage-plugins.md` §8, S1–S13) | wemanageit-plugins |
| cloud | Hetzner, OVHcloud, DigitalOcean, AWS (`cloud-provider-plugins.md` §9, 1–23) | wemanageit-plugins |
| security | CrowdSec, Guacamole, authentik RAC, Vaultwarden (`security-access-plugins.md` §9, N1–N14) | wemanageit-plugins |
| migration | Portainer and Zabbix (`migration-portainer-zabbix.md` §6, A1–A9) | wemanageit-plugins |
| service map | `service-map-inventory.md` §9 (`contributes.assets`) | Core |
| search | `search.md` §10 (`contributes.search`) | Core |
| dashboard | `dashboard-workspace.md` §12 (`contributes.widgets`) | Core |
| observability | `observability-workspace.md` §7.5 (reusing a connection's credential) | Core |
| compliance | `compliance-drift.md` §13.6 and decision Q11 (fact collectors, check bundles) | Core |

The user's decisions (2026-10-22) that shape it: workspace-scoped connections coordinated with security 15 (network
B1, migration Q7); credentials kept out of handlers (network B2); self-signed certificate pinning for connections before
TrueNAS (storage T1); a list-typed connection field in egress (storage C1); a Core-to-plugin call path as a new
contribution kind (storage A2); import providers (migration Q5); approvals for plugin actions; unlimited regions per
connection (cloud A1); scope binding first (cloud C1); plugin fact collectors and check bundles (compliance Q11); Core
data sources reusing a connection's sealed credential, audited and scoped (observability Q6); assets and relations for
the service map; searchable types; and alerts feeding Incidents.

Plugins written for API 1–5 are unchanged: every field below needs `"api": 6`, and an API 5 Core leaves API 6 catalog
entries out (`pluginkit.Verify` skips them). Plugins still never run code in the browser.

## How the list was merged

- **Numbering.** Items 1–18 keep the network design's numbers, which the storage and cloud designs already reuse, so
  their references stay valid. Items 19–22 keep the cloud design's numbers. Everything else is numbered from 23. Where
  two designs asked for the same thing, it is one item; the [cross-reference](#cross-reference) maps every source ID.
- **Names.** Where a Core design that is approved already defines a shape (service map §9, search §10, dashboard §12.3,
  observability §7.5), that shape wins. Otherwise the clearest name in the plugin designs is kept.
- **Conflicts resolved:**
  - *Who a gated handler runs as* (network 3: the requester; security N4: the approver plus the requester). It runs
    **as the requester**, re-checked at run time, and Activity records both. The approver vouches for the exact input;
    they do not lend their rights.
  - *Credential reuse by Core* (migration A9 `connection.share` and `plugins.SharedSecret`; observability §7.5
    `contributes.datasourceCredentials` and `plugins.ConnectionSecret`). The approved Core design's names win; A9's
    field list and "breaks at once" rules are kept.
  - *Metrics* (network 7: a scrape handler Core polls; security N6: `ctx.metrics.write` from schedules; storage S5:
    targets Core scrapes). One `contributes.metrics` with declared series and three ways in, all under the same caps.
  - *Wildcards in egress* (storage S2: `*.backblazeb2.com`; cloud 20: "without allowing wildcards"). Both are kept for
    what each needs: cloud 20 expands **bounded fields** (regions, any number of them), and S2 allows a **fixed public
    suffix** written in the manifest, never from a setup field, always through Core's guarded relay.
  - *Plugin-shipped scripts versus Core-shipped actions* (security N3 versus network 9). Both are needed and stay
    separate items (9 and 41): Core-shipped actions take only declared inputs; plugin scripts are reviewed in full at
    install and every run is approved.
  - *Approval conditions* (cloud 3's `when` read handler and cloud 23's price threshold). One `approval.when`, plus a
    threshold an administrator sets in Core that the plugin cannot lower.

## Security model

Every item follows the rules of the 2026-10-20 audit's workstreams. They are restated here because API 6 widens who
reaches plugins:

1. **Runtime hardening (security 9).** Handlers keep the Deno sandbox, `--deny-net` ranges, bubblewrap or `nobody`,
   the mutating-host-function rules and hooks that act for nobody. New host functions are classified as mutating or
   Core-changing in the same table (`host.go`), so a read handler someone calls still changes nothing.
2. **Egress and SSRF (`internal/probe/guard.go`).** Every request **Core** makes for a plugin (pinned hosts,
   credentialed hosts, WebSockets, token exchanges, suffix hosts) dials through `probe.GuardedDialer`: cloud metadata
   addresses are always refused; private, loopback and CGNAT addresses are refused unless the host is one an
   instance administrator's connection names (a workspace-owned connection needs the workspace's *private networks*
   permission, item 1). Redirects are returned to the handler, never followed, so a credential never leaves its host.
3. **Sealed secrets (`Vault.Seal`/`SealFor`).** Connection values, exchanged tokens, sessions, gated-call inputs and
   import scans are sealed at rest. Core opens a connection secret for itself only through `ConnectionSecret`
   (item 18) or the egress relay (item 11); neither returns it to a browser or a handler.
4. **Step-up and approvals.** `stepUp` handlers need a recent sign-in on every path that can reach them (item 42).
   Approval-gated handlers (item 3) need a second person who steps up to approve.
5. **Workspace scoping (security 15).** Authorization uses the caller's **own** role (`workspaces.Caller`), never the
   raised one. Records a plugin reports carry their connection and scope, and inherit that connection's workspace.

## The list

Status: **Planned** (in this series, by phase), **Planned (plugin side)** (the Core consumer ships with its own
module), **Later** (designed here, left for a later minor version).

| # | Item | Sources | Status |
| --- | --- | --- | --- |
| 1 | Workspace-owned connections | network 1, storage 1, cloud 1, migration A6 | Planned |
| 2 | Scopes within a connection | network 2, storage 2, cloud 2 | Planned |
| 3 | Approval-gated handlers | network 3, security N4, cloud 3 and 23 | Planned |
| 4 | Alert and event fields for Incidents | network 4, cloud 4, storage 4, security N7, migration A4 | Planned |
| 5 | Assets and relations | network 5, storage 5 and S4, cloud 5, migration A2, service map §9 | Planned (plugin side) |
| 6 | Searchable types | network 6, search §10 | Planned (plugin side) |
| 7 | Metrics | network 7, security N6, storage S5, cloud 7 | Later |
| 8 | Backup sources | network 8, storage 8 | Later |
| 9 | Core-owned agent actions with sealed inputs | network 9 | Later |
| 10 | Secret Flow outputs | network 10 | Later |
| 11 | Core-held credentials | network 11, cloud 11, storage 11 | Planned (static, OAuth 2 client credentials, session) |
| 12 | Core's egress address | network 12, cloud 12 | Later |
| 13 | Webhook verifiers | network 13, storage S10, cloud 13 | Planned (formats and timestamped HMAC) |
| 14 | Connection self-rotation | network 14, cloud 14 | Later |
| 15 | A `hujson` code language | network 15 | Planned |
| 16 | Log streams | network 16 | Later |
| 17 | Stack files under approval | network 17 | Later |
| 18 | Plugin connections as Core data sources | network 18, migration A9, observability §7.5 | Planned |
| 19 | Per-connection egress rate limits | cloud 19 | Later |
| 20 | Egress patterns from bounded fields | cloud 20 | Planned |
| 21 | Typed confirmation | cloud 21 | Planned |
| 22 | Console relay | cloud 22 | Later (later) |
| 23 | Categories `cloud`, `security`, `access` | cloud 16, security N12 | Planned |
| 24 | Cost model | cloud 17 | Later |
| 25 | DNS provider for ACME DNS-01 | cloud 18 | Later |
| 26 | WebSockets to pinned hosts | storage S1 | Planned (pinned and direct; through an agent not built) |
| 27 | Provider-suffix egress | storage S2 | Later |
| 28 | Read-only view of Core's storage locations | storage S3 | Later |
| 29 | Protection evidence for Backups | storage S6 | Later |
| 30 | Core-generated repository credentials | storage S7 | Later |
| 31 | `when` in connection fields | storage S8 | Planned |
| 32 | Large transfers | storage S9 | Later |
| 33 | Core-initiated connections | storage S11 | Later |
| 34 | List-typed connection field in egress | storage S12 | Planned |
| 35 | Core-to-plugin call path and provisioners | storage S13 | Planned |
| 36 | Provider-managed backups, read-only | cloud 8b | Later |
| 37 | Enrolment for provisioned servers | cloud 9b | Later |
| 38 | Auto-approval of fully matched enrolments | cloud 9c | Later |
| 39 | Server panel and remote access | security N1, N11 | Later |
| 40 | Launch result | security N2 | Later |
| 41 | Plugin action templates run with approval | security N3 | Later |
| 42 | Step-up on every caller path | security N5, migration A7 | Planned (N5); A7 not built |
| 43 | Geo map section and widget | security N8 | Later |
| 44 | The caller's address | security N9 | Planned |
| 45 | Core add-on bindings | security N10 | Later |
| 46 | CIDR fields | security N13 | Planned |
| 47 | Secret backend for Automation | security N14 | Later (shares item 35's path) |
| 48 | Import providers | migration A1 | Planned |
| 49 | Subscriptions to Core events | migration A3 | Later |
| 50 | Poll continuation | migration A5 | Planned |
| 51 | Compliance fact collectors and check bundles | compliance Q11 | Planned (plugin side) |
| 52 | Dashboard widgets and published reads | dashboard §12 | Later |
| 53 | Catalog rules for API 6 | migration A8 | Planned in Core; `catalog.ts` rules below |

The statuses are updated as the series lands; [Phases](#phases) lists the order.

---

### 1. Workspace-owned connections

A named connection (`connection.multiple`) belongs to a workspace, or to the instance as today.

- **Enabling.** An instance administrator enables a plugin for a workspace (`PUT /api/plugins/{id}/workspaces/{ws}`,
  step-up, audited `plugin.workspace.enable`), optionally with **private networks** (its connections may name hosts on
  private networks). Disabling it hides the workspace's connections from everyone but instance administrators and
  stops their schedules.
- **Owning.** `POST /api/plugins/{id}/connections` takes `workspace`. Workspace administrators (their own role, per
  `workspaces.CallerRole`) create, change, test and remove connections of a plugin enabled for their workspace. Only
  instance administrators create instance connections. A connection never changes workspace; a new one is made.
- **Calling.** A call names its connection. Instance administrators may call any connection. Anyone else needs a role
  in the connection's workspace (or the scope's, item 2):

  | Handler | Least workspace role |
  | --- | --- |
  | read | operator |
  | write or job with `"workspaceRole": "operator"` | operator |
  | other writes and jobs, `stepUp` and approval-gated handlers | admin |

  `workspaceRole` may raise a read to `admin` or lower a write to `operator`; never further.
- **Inside the handler.** `ctx.workspace` is `{ id, role }` for workspace callers. Host functions that change only the
  plugin's own data (`store`, `secrets`) follow the handler's role; those that change Core or its servers
  (`identity.*`, `containers.*`, `backups.*`, `legacy.*`) stay instance-administrator only. `ctx.wmi` still runs as
  the caller, so a workspace operator's token can do no more than they can.
- **Egress.** A workspace connection's own hosts get private address ranges only with the workspace's private networks
  permission. Loopback is always denied to them, and agent fields need execute access to the chosen server
  (`Host.CanUseServer`).
- **What follows the connection.** Events, alerts, assets, search documents, facts and imports carry the connection's
  workspace (`plugin.workspace` in alert details).
- **Security 15 alignment.** Raised requests are judged by the caller's own role; an administrator acting through a
  workspace role is a workspace administrator here.

### 2. Scopes within a connection

```json
"connection": { "multiple": true, "scopes": { "label": "Site", "source": "sites" } }
```

- `source` is a read handler returning `[{ id, name }]` (up to 1,000). Core reads it when the connection is saved,
  and on `POST /api/plugins/{id}/connections/{conn}/scopes/refresh`, and keeps the list in `plugin_scopes`.
- An instance administrator binds a scope of an **instance** connection to a workspace
  (`PUT /api/plugins/{id}/connections/{conn}/scopes`, audited `plugin.scope.bind`). That is how an MSP running one UniFi
  controller binds each site to its customer's workspace.
- A call passes `scope`. Core refuses, before Deno starts, a scope that is not listed, or one bound to a workspace where
  the caller lacks the role. Without a scope, only instance administrators (and, on a workspace connection, its
  workspace's members) may call. `ctx.scope` is `{ id, name }` or `null`.
- Records the plugin reports (events, alerts, assets, search documents, facts) carry `scope`; Core gives them the
  scope's workspace, else the connection's.
- This replaces plugin-side allow-lists (UniFi `sites`) as the security boundary.
- **Not built:** scopes derived from a label value (cloud 2's `wemanageit.workspace`); a later minor version.

### 3. Approval-gated handlers

```json
"handlers": { "destroy": { "file": "servers.ts", "export": "destroy", "mode": "write", "stepUp": true,
  "approval": { "approvers": "admins", "when": "needsApproval", "expires": "24h" } } }
```

- `approvers` is `admins` (instance administrators), `workspace-admins` (of the connection's workspace) or
  `group:<name>` (a group in that workspace). `"approval": "required"` is `{ "approvers": "admins" }`.
- `when` (optional) is a read handler called with the same input that answers `{ required, reason }`; calls it does not
  require run at once. An administrator's **price threshold** per connection (cloud 23) is not built.
- A page call validates the input, then opens a Core approval (kind `plugin`, require sign-in, no self-approval)
  holding the exact input, sealed, with its digest and the requester. The page shows "Waiting for approval".
- Approving needs step-up. Core then runs the handler **as the requester** with the stored input, after checking the
  requester still may call it. Rejected, expired or cancelled requests never reach the plugin. Activity records
  `plugin.approval.request`, `approval.approved` and `plugin.call` with "approved by <name>".
- `GET /api/plugins/{id}/approvals` lists a plugin's requests with their state and result.
- Gated handlers cannot be Flow steps, schedules, polls, hooks, start-up or install handlers (item 42). Gated Flow steps
  (cloud G5) wait for a later version.

### 4. Alert and event fields for Incidents

`ctx.alerts.raise` and events from sources take, besides API 3–5's fields:

| Field | Meaning |
| --- | --- |
| `resource` | `{ environmentId }`, or `{ identifier: "hostname:web1" }` (also `fqdn:`, `ip:`), which Core resolves to a server (`Host.ResolveServer`). Puts the alert on that server's page and in incident rules' `environments`. |
| `asset` | `{ type, id }` of the plugin's own asset (item 5). |
| `cause` | `{ type, id }` of the asset whose event probably caused this one. |
| `scope` | The scope (item 2). |
| `labels` | Up to 32 labels, 64-character keys, 256-character values, for incident rules and `labelMatchers`. |

Core puts them in the alert's details as `plugin.asset`, `plugin.cause`, `plugin.scope`, `plugin.workspace`,
`plugin.connection` and `label.<key>`. `ctx.alerts.acknowledge(key, { actor, message })` and `unacknowledge(key)` mark
the plugin's own alert as acknowledged by someone in the service (Zabbix); Core records Activity with the actor
`<Plugin>:<actor>` and calls `Host.Acknowledge`, which Incidents registers.

### 5. Assets and relations

The service map's §9 shape, unchanged: `contributes.assets { types, source, interval, edges }`, a collection handler
returning `{ assets, edges, complete, next }`, `ctx.inventory.refresh()`, and actions bound with `asset`.

- **Built in the plugin module:** validation and review lines; a collector that pages the source per connection on its
  interval with the budgets (20,000 assets and 100,000 edges per connection, pages of 1,000, 30 seconds per page);
  facts filtered to the declared ones (1 KiB each); identifiers limited to the declared schemes; assets not reported by
  a complete sweep marked removed; `plugin_assets` and `plugin_asset_edges`, each with connection, scope and
  workspace; `ctx.inventory.refresh` (debounced to a minute); `Module.Assets` for the inventory, and
  `GET /api/plugins/{id}/assets` (admin) for the source's status.
- **Identifier schemes:** the service map's (`smbios-uuid`, `machine-id`, `cloud-instance:<provider>`, `serial`,
  `docker-engine-id`, `k8s-node-uid`, `mac`, `fqdn`, `hostname`, `ip`), `cidr`, storage S4's (`zpool-guid`,
  `zfs-dataset`, `nfs-export`, `smb-share`, `iscsi-iqn`, `wwn`, `ceph-fsid`, `ceph-osd`, `rbd-pool`, `rbd-image`,
  `cephfs`, `s3-endpoint`, `s3-bucket`), and plugin-scoped `x-<name>` schemes (migration's `zabbix-host-id`), which
  never merge across plugins.
- Cloud 5's `class` is an asset fact. The service map module (its phase F) resolves identifier edges, merges facets and
  draws them; plugins cannot read the inventory.

### 6. Searchable types

The search design's §10 shape: `contributes.search: [{ type, label, icon, fields, access, link, mode }]`.

- **Indexed:** background handlers call `ctx.search.upsert(docs)` and `ctx.search.remove(ids)` (500 per call, 50,000
  per plugin, 2 KiB of body each). Fields are checked against the manifest and `access.from` mapped. Built in
  `plugin_search_docs` with a full-text index; `Module.SearchDocs` serves the Search module, which owns ranking.
- **Live:** a `source` read handler called with `{ query, limit }` within 300 ms, for admins or callers with the
  declared access, skipped for 5 minutes after repeated timeouts (`Module.LiveSearch`).
- `access` names an existing Core permission kind (`server`, `connection`) or `{ "admin": true }` (the default).
- `GET /api/plugins/search?q=` answers indexed and live plugin results until the Search module's palette replaces it.

### 7. Metrics (not built)

`contributes.metrics: { series: [{ name, type, unit, labels, help, maxValues }], scrape?, every?, targets? }`: a scrape
read handler (≥ 1 minute), `ctx.metrics.write` from schedules and polls, and targets the observability workspace
scrapes with a credential Core reads through item 18. Names start with the plugin's prefix; at most 8 labels, 100
values each and 2,000 series per connection; `currency` joins the units. Waits for the observability store.

### 8. Backup sources (not built)

`contributes.backups`: a job run by backup policies writing through `ctx.backups.write(name, chunk)` into the policy's
repository; an optional `restore` job reading `ctx.backups.read(name)`, run only from Core's restore flow after step-up
and approval (UniFi U4), with the plan the approver saw.

### 9. Core-owned agent actions (not built)

`ctx.agents.run(environmentId, action, inputs)` starts a Core-shipped action (`tailscale.join`, `tailscale.lock.sign`,
…) on a server the caller may manage. Inputs marked secret are injected into the agent's environment and redacted.
Plugins choose only the action and its declared inputs.

### 10. Secret Flow outputs (not built)

A Flow step output of type `secret`, sealed in the run, shown as "•••• (secret)", usable only by later steps and item 9.

### 11. Core-held credentials

```json
"connection": {
  "fields": [{ "id": "url", "type": "url" }, { "id": "token", "type": "secret" }],
  "auth": [{ "host": "{url}", "type": "bearer", "token": "{token}" }]
}
```

| `type` | Takes | Core adds |
| --- | --- | --- |
| `bearer` | `token` | `Authorization: Bearer <token>` |
| `header` | `name`, `value` (a template such as `"Token {token}"`) | that header |
| `basic` | `username`, `password` | `Authorization: Basic …` |
| `query` | `name`, `value` | a query parameter |
| `oauth2-client-credentials` | `tokenUrl`, `clientId`, `clientSecret`, `scopes`, `style` (`body` or `basic`) | `Authorization: Bearer <access token>`, exchanged and cached by Core |
| `session` | `login` (a read handler), `ttl` | the headers and cookies the login handler returned |

- Fields an `auth` entry names are **held by Core**: they are left out of `ctx.connection`, so a handler never sees
  them. Only a `session` login handler gets them, once per session.
- Requests to an `auth` host go through Core's relay (as pinned hosts do since API 4); Core adds the credential, dials
  through the guard and returns redirects without following them, so the credential reaches only its host.
- Exchanged tokens and sessions are sealed in `plugin_sessions`, keyed by the connection's revision, dropped when the
  connection changes and refreshed once after a `401`.
- **Not built:** `aws` (SigV4 by Core, 11b) and `ovh-signature` (11c). NetBird, authentik and Cloudflare move to
  `auth` in their own plugin releases (network B2).

### 12. Core's egress address (not built)

`ctx.egress.source(host)`: the address Core (or the relaying agent) reaches a host from, for lock-out checks.

### 13. Webhook verifiers

- `verify: "hmac-sha256"` gains `prefix` (such as `"v1="`) and `encoding` (`hex`, the default, or `base64`) (S10).
- `verify: "timestamped-hmac-sha256"` with `header`, `format` (`"t={t},v1={sig}"`), signed text `"{t}.{body}"` and a
  5-minute tolerance (network 13; Tailscale, Stripe-style).
- **Not built:** `ctx.webhooks.setSecret` and SNS signatures (cloud 13).

### 14. Connection self-rotation (not built)

`ctx.connection.rotate(field, value)` from a stepped-up write, after the handler checked the new value works; audited
`plugin.connection.rotate` without the value.

### 15. `hujson`

`language: "hujson"` for code fields: JSON with comments and trailing commas, not checked as strict JSON.

### 16. Log streams (not built)

`contributes.logs`: declared streams and a poll handler returning lines Core writes to the observability log store,
5,000 per poll, label caps as item 7.

### 17. Stack files under approval (not built)

`ctx.stacks.readFile(stack, path)` (declared sensitive keys redacted) and `ctx.stacks.planFile(stack, path, patch,
restart)`, applied only through item 3's approvals, on stacks an administrator bound to the connection.

### 18. Plugin connections as Core data sources

The observability design's §7.5 shape:

```json
"contributes": { "datasourceCredentials": [{ "kind": "zabbix", "fields": { "url": "url", "token": "token" } }] }
```

- `fields` maps the data source's field to the connection field shared; any other field is never shared. The install
  review lists it as wider access ("Lets WeManageIt data sources of kind zabbix use these connection fields: …").
- **Linking** is the consumer's action (Observability's data source editor). It calls
  `Module.LinkConnection(ctx, user, plugin, connection, kind, consumer)`, which checks that the plugin declares the kind,
  that the user may use the connection (instance administrator, or workspace administrator of its workspace, items
  1–2), and records `plugin_connection_links`, audited `plugin.connection.link`. The consumer requires step-up.
- **Unsealing** happens at query time only: `Module.ConnectionSecret(ctx, plugin, connection, field, purpose)` checks
  the declaration, that the field is shared, that the link for the purpose exists and the plugin is installed, and
  writes `plugin.connection.secret` at most once an hour per (purpose, connection) with a count. The value never
  enters the consumer's tables, the API or logs.
- Removing the connection, the plugin, the declaration or the field breaks the link at once (the next call fails).
- `GET /api/plugins/datasource-credentials?kind=` lists the connections the caller may link.

### 19. Per-connection egress rate limits (not built)

`rateLimits: [{ host, perMinute, perHour, headers }]` enforced by Core across a connection's concurrent runs.

### 20. Egress patterns from bounded fields

```json
"connection": { "fields": [{ "id": "regions", "type": "select", "multiple": true,
  "options": [{ "value": "eu-west-1", "label": "Ireland" }, { "value": "us-east-1", "label": "N. Virginia" }] }] },
"egress": ["ec2.{regions}.amazonaws.com", "sts.amazonaws.com"]
```

- A `{field}` inside a host names a connection `select` (single or `multiple`) whose options are in the manifest. Core
  expands the entry to the chosen values only; every option must be a DNS label. The review shows the pattern and the
  options. The 20-entry limit counts manifest entries, so any number of regions fits (up to 200 options).
- A pattern cannot name a url field and cannot be pinned (each expansion is a public provider host).

### 21. Typed confirmation

`"confirmText": "{name}"` on an action or form: the person types the bound row value before the danger button works,
and Core checks it again (`confirmed` in the call) against the row value the page sent before running the handler.

### 22. Console relay (later)

A Core-hosted noVNC viewer for a `wss://` URL a stepped-up handler returns, only to egress hosts.

### 23. Categories

`cloud`, `security` and `access` join the Marketplace categories, with `"api": 6`.

### 24. Cost model (not built)

`contributes.costs`: cost lines per scope and month, mapping rules to workspaces, budgets feeding Incidents, the rates
feed (cloud C3) through the guard, and cost widgets.

### 25. DNS provider (not built)

`contributes.dns { zones, present, cleanup }` for Core's ACME DNS-01, limited to zones an administrator ticks.

### 26. WebSockets to pinned hosts

- A handler's `new WebSocket("wss://<host>/…")` to a host whose egress is pinned (`{url} pin {fp}`) or credentialed
  (item 11) is carried by Core: the wrapper connects to `/api/plugin-runtime/socket` with the call's token as its
  sub-protocol, and Core dials the host through the guard, trusting only the pinned certificate, adds the credential
  to the upgrade request and relays frames.
- Limits: 8 MiB per message, 64 MiB per connection, and the handler's own time limit (the token's expiry).
- **Not built:** WebSockets through an agent (`via {server}`), which needs an agent protocol change.

### 27. Provider-suffix egress (not built)

`*.backblazeb2.com` for fixed public suffixes in the manifest only, through Core's guarded relay.

### 28. Read-only storage locations (not built)

`ctx.storage.locations()`: Core's S3 locations, without credentials, for background polls.

### 29. Protection evidence (not built)

`contributes.protection`: snapshots and replication shown read-only in Backups → Coverage.

### 30. Core-generated repository credentials (not built)

Core generates the SSH key or password for a repository a plugin creates, and returns only the public part.

### 31. `when` in connection fields

The API 5 field `when` works in the connection panel with `"api": 6`. A hidden field is neither required nor saved.

### 32. Large transfers (not built)

A Core-mediated upload and download stream to a presigned URL on an egress host.

### 33. Core-initiated connections (not built)

An internal API with which a Core feature (the Garage add-on) creates a `coreManaged` connection the browser never
sees, confirmed with step-up.

### 34. List-typed connection field in egress

```json
{ "id": "mgrs", "label": "Managers", "type": "list", "max": 5,
  "fields": [{ "id": "url", "label": "Address", "type": "url" }, { "id": "pin", "label": "Certificate", "type": "fingerprint" }] }
```

- A connection `list` (1–10 items by `max`, item fields of types text, url, fingerprint, number, boolean and select)
  is saved as JSON; handlers get an array of objects.
- Egress may name item fields: `"{mgrs[].url} pin {mgrs[].pin} via {server}"`. Each item is a host of its own, with
  its own pin, under the same guard and `--deny-net` rules as a url field.

### 35. Core-to-plugin call path and provisioners

The **Core-to-plugin call path** is how Core's own screens and modules run a plugin handler: `Module.CallFor(ctx,
CoreCall{ Plugin, Connection, Scope, Handler, Kind, Purpose, Actor, Args })`. It refuses a handler not declared for
that contribution kind, checks the actor may use the connection (items 1–2), runs with the actor as the caller, and
audits `plugin.core-call` with the purpose. Provisioners, import providers (48) and the secret backend (47) use it.

```json
"contributes": { "provisioners": [{ "id": "bucket", "label": "New bucket", "consumers": ["backup-repository"],
  "kind": "s3", "fields": [{ "id": "region", "label": "Region", "type": "text" }], "handler": "provisionBucket" }] }
```

- Core's editors list provisioners for a consumer (`GET /api/plugins/provisioners?consumer=backup-repository`) and
  offer **Create with <plugin> (<connection>)**.
- `POST /api/plugins/{id}/provisioners/{prov}` with `{ connection, consumer, name, fields }` runs the write handler with
  `{ consumer, name, fields }`. Its result `{ endpoint, region, bucket, prefix, pathStyle, immutability, credentials }`
  (S3) or `{ host, port, path, username, credentials }` (SFTP) goes **to Core only**: the consumer registered with
  `Module.RegisterConsumer` seals the credentials into what it creates, and the response carries only its ID. Both
  sides are audited.
- Built consumer: `backup-repository`. `log-archive` and `workspace-storage` register when their editors adopt it.

### 36. Provider-managed backups (not built)

`contributes.providerBackups`: read-only snapshots listed beside their server in Backups, never restored there.

### 37. Enrolment for provisioned servers (not built)

`ctx.agents.enrolment({ serverName, kind, ttlMinutes, tags, provenance })` mints a single-use key with auto-approval
off; `ctx.agents.status(keyId)`.

### 38. Auto-approval of fully matched enrolments (not built)

Per connection, off by default, step-up; Core approves only when provider ID, region and source address all match a
`verifyServer` answer, audited as `agent.approve` by `system` (agreed with security 12).

### 39. Server panel and remote access (not built)

`contributes.serverPanel` and `contributes.remoteAccess` with Core's Connect menu, and the `server.remote` permission.

### 40. Launch result (not built)

`{ launch: { url, target: "tab" } }` opened with `noopener,noreferrer`, never shown or logged, audited `plugin.launch`.

### 41. Plugin action templates (not built)

`contributes.actionTemplates` and `ctx.actions.request(...)`: bundle scripts reviewed at install, each run approved.

### 42. Step-up on every caller path

With `"api": 6`, a `stepUp` or approval-gated handler cannot be a schedule, poll, webhook or hook handler, start-up or
install handler, Flow or Procedure step, panel, tab or widget source, `optionsFrom`, `values`, capabilities, scope or
contribution handler Core runs by itself. Validation refuses it, so the manifest cannot expose it by accident.
**Not built:** step-up propagation into `ctx.wmi` (migration A7).

### 43. Geo map (not built)

A `map` section and widget from a bundled world outline, with a data table.

### 44. The caller's address

`ctx.caller.ip`: the caller's address as Core's trusted-proxy handling sees it, on page calls only.

### 45. Core add-on bindings (not built)

`ctx.addons.get(kind)` and `ctx.addons.configure(kind, values)` for the `guacd` and `crowdsec` add-ons' declared keys.

### 46. CIDR fields

`"type": "cidr"` (with `multiple` for a list) in dialogs, forms and Flow step inputs: an IPv4 or IPv6 prefix, checked in
the browser and again by Core before the handler runs; `0.0.0.0/0` and `::/0` need `"allowAll": true`.

### 47. Secret backend (not built)

`contributes.secretBackend { resolve, label }` resolved only by Core's secret resolver through item 35's path.

### 48. Import providers

```json
"contributes": { "imports": [{ "id": "zabbix", "label": "Zabbix", "scan": "scanImport", "fields": [] }] }
```

- `POST /api/plugins/{id}/imports/{imp}` with `{ connection, fields }` queues the **job** handler `scan` as an
  Execution. It returns `{ items: [{ key, kind, name, status, detail, notes, body, refs }], notes, report }`, which
  Core seals into `plugin_imports`. Secret fields are passed once and never stored.
- `kind` is Core-defined: each maps to the Core API operation that creates it (`alerter`, `uptimeMonitor`, `group`,
  `maintenanceWindow`, `tag`). Kinds whose module is not built yet (`user`, `thresholdAlert`, `observeRule`,
  `escalationPolicy`, `incidentRule`, `contactSuggestion`) are listed as unsupported until it ships.
- `GET /api/plugins/{id}/imports/{import}` is the plan: each item with its kind, whether Core can apply it and why
  not. `POST …/apply` with `{ items, version }` applies the chosen items as an Execution, as the applying administrator,
  through Core's own API in dependency order: `refs` name other items' keys, and `"{{ref:<key>}}"` inside a body is
  replaced with the ID Core created for it. The plugin needs no write operations.

### 49. Subscriptions (not built)

`contributes.subscriptions: [{ events, handler, notes }]` delivering Incidents events to the plugin at least once.

### 50. Poll continuation

A poll may return `{ events, cursor, more: true }`; Core runs it again at once with the new cursor, up to 10 times per
tick.

### 51. Compliance fact collectors and check bundles

```json
"contributes": { "compliance": {
  "facts": [{ "family": "mailcow", "asset": "endpoint", "source": "postureFacts", "every": "6h",
              "facts": [{ "key": "dmarcPolicy", "type": "string", "label": "DMARC policy" }] }],
  "checks": [{ "id": "dmarc-reject", "asset": "endpoint", "severity": "medium", "title": "DMARC rejects spoofed mail",
               "facts": ["mailcow.dmarcPolicy"], "expr": "facts.mailcow.dmarcPolicy == \"reject\"",
               "fix": { "text": "Publish p=reject." }, "controls": [{ "framework": "cis-controls-v8", "control": "9.5", "strength": "partial" }] }],
  "benchmarks": [{ "id": "mail", "name": "Mail posture", "asset": "endpoint", "checks": ["dmarc-reject"] }] } }
```

- A fact source is a read handler run per connection on its interval (1 hour to 7 days) returning
  `{ assets: [{ asset: "endpoint:mail.example.com:443", facts: { … } }] }`. Core keeps only declared facts (4 KiB each,
  500 assets per run) in `plugin_facts` with the connection, scope and workspace.
- Checks are data, never code: CEL over facts of the plugin's own families only, ids namespaced
  `plugin.<plugin>.<check>`, severities and controls as the compliance design's. Core validates their shape at install
  (the expression's syntax is checked by the compliance module when it loads them) and lists them in the review.
- `Module.ComplianceContent` and `Module.Facts` serve the compliance module, which evaluates and stores results.

### 52. Dashboard widgets and published reads (not built)

The dashboard design's §12: cached reads of sections, publishing to groups, and `contributes.widgets`.

### 53. Catalog rules

`pluginkit.API` is 6. Core validates API 6 manifests in `pluginkit` and Cores before API 6 skip them in catalogs.
The plugins repository's `scripts/catalog.ts` needs the same rules (owned by the session on `claude/catalog-api5-rules`):

- accept `"api": 6` and every field above, refusing them below API 6;
- the categories `cloud`, `security` and `access`;
- `connection.auth`, `connection.scopes`, connection `list`, `multiple`, `when`; egress `{list[].field}` and
  `{select}` patterns;
- handler `approval`, `workspaceRole`; action and form `confirmText`; field types `cidr`, language `hujson`;
- `contributes.assets`, `search`, `datasourceCredentials`, `provisioners`, `imports`, `compliance`;
- the step-up rule of item 42;
- publish API 6 plugins on a channel that API 5 Cores skip, as for earlier versions.

## Install review

`Grants()` gains keys, so updates that widen access ask again: `auth:<host>`, `scopes`, `approval:<handler>`,
`datasource:<kind>:<field>`, `provisioner:<id>`, `import:<id>`, `assets`, `search:<type>`, `compliance`. The review
lists Core-held credentials ("WeManageIt adds the token from setup field token to requests to …; the plugin never
sees it"), approvals, shared fields and contributions.

## Phases

Each phase is one commit series on `claude/plugin-api-6`, one series per item:

| Phase | Items |
| --- | --- |
| A. Scoping | 23, 53 (manifest version), 2, 1, 42 |
| B. Approvals | 3, 21 |
| C. Credentials and egress | 11, 26, 34, 20, 31 |
| D. Core calls plugins | 35, 18, 48 |
| E. Core features | 4, 50, 5, 6, 51 |
| F. Small fields | 13, 15, 44, 46 |
| Later | 7–10, 12, 14, 16, 17, 19, 22, 24, 25, 27–30, 32, 33, 36–41, 43, 45, 47, 49, 52 |

## Cross-reference

| Source | Merged |
| --- | --- |
| network 1–18 | 1–18 |
| storage 1, 2, 3, 4, 5, 6, 7, 8, 11, 13 | as network |
| storage S1, S2, S3, S4, S5, S6, S7, S8, S9, S10, S11, S12, S13 | 26, 27, 28, 5, 7, 29, 30, 31, 32, 13, 33, 34, 35 |
| cloud 1–14 | as network, with 8b → 36, 9b → 37, 9c → 38, 11b/11c → 11 |
| cloud 16, 17, 18, 19, 20, 21, 22, 23 | 23, 24, 25, 19, 20, 21, 22, 3 |
| security N1, N2, N3, N4, N5, N6, N7, N8, N9, N10, N11, N12, N13, N14 | 39, 40, 41, 3, 42, 7, 4, 43, 44, 45, 39, 23, 46, 47 |
| migration A1, A2, A3, A4, A5, A6, A7, A8, A9 | 48, 5, 49, 4, 50, 1, 42, 53, 18 |
| service map §9 | 5 |
| search §10 | 6 |
| dashboard §12 | 52 |
| observability §7.5 | 18 |
| compliance Q11 | 51 |
