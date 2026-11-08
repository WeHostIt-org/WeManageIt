# Plugin API 6: plugins inside Core's security boundary

> **Status:** Partly built (v1.20.0, merged in !198) — the parts marked *later* or *Partial* in [the list](#the-list), such as metrics scrape handlers, `aws` credentials and some web dialogs, are not built. User docs: [Plugins inside Core (API 6)](../PLUGINS.md#plugins-inside-core-api-6).

Status: built in phases on `claude/plugin-api-6` (see [the list](#the-list) for each item). The reference is
[PLUGINS.md](../PLUGINS.md#plugins-inside-core-api-6); this records the design.

API 1–5 made plugins draw pages and reach their own service. API 6 lets them take part in Core: in workspaces, behind
approvals, without holding their own credentials, and as sources for the inventory, search, compliance, incidents and
observability. It merges the "API 6 needs" of five approved plugin designs and the plugin parts of five approved Core
designs into one list:

| Short name | Design | Where |
| --- | --- | --- |
| network | UniFi, Tailscale, Headscale (`network-plugins.md` §7, items 1–18) | wemanageit-plugins |
| storage | TrueNAS, Ceph, S3, Backblaze (`storage-plugins.md` §8, S1–S13) | wemanageit-plugins |
| cloud | Hetzner, OVHcloud, DigitalOcean, AWS (`cloud-provider-plugins.md` §9, 1–23) | wemanageit-plugins |
| security | CrowdSec, Guacamole, authentik RAC, Vaultwarden (`security-access-plugins.md` §9, N1–N16) | wemanageit-plugins |
| migration | Portainer and Zabbix (`migration-portainer-zabbix.md` §6, A1–A9) | wemanageit-plugins |
| service map | `service-map-inventory.md` §9; built intake `internal/modules/inventory/plugins.go` (`claude/service-map-build`) | Core |
| search | `search.md` §10; built `internal/pluginkit/search.go` (`claude/build-search`) | Core |
| dashboard | `dashboard-workspace.md` §12 (`contributes.widgets`) | Core |
| observability | `observability-workspace.md` §7.5; consumer on `claude/observability-build` | Core |
| compliance | `compliance-drift.md` §13.6 and Q11; consumer on `claude/compliance-drift-build` | Core |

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
- **Names.** Where a Core design or a Core build that consumes an item defines the shape, that shape wins: the service
  map's intake (item 5), Search's `contributes.search` (6), Observability's credential share (18) and log and metric
  writers (16, 7), and Compliance's fact and check contributions (51).
- **Conflicts resolved:**
  - *Who a gated handler runs as* (network 3: the requester; security N4: the approver plus the requester). It runs
    **as the requester**, re-checked at run time, and Activity records both. The approver vouches for the exact input;
    they do not lend their rights.
  - *Credential reuse by Core* (migration A9 `connection.share` and `plugins.SharedSecret`; observability §7.5
    `contributes.datasourceCredentials` and `ConnectionSecret`). Agreed with the Observability and Zabbix builds:
    `connection.share`, `SharedSecret`, and `ConnectionSecret` as the call Observability's `PluginSecret` makes.
  - *Metrics* (network 7: a scrape handler Core polls; security N6: `ctx.metrics.write`; storage S5: targets Core
    scrapes). `ctx.metrics.write` into Observability's writer is built; scrape handlers and targets come later, under
    the same caps.
  - *Wildcards in egress* (storage S2: `*.backblazeb2.com`; cloud 20: "without allowing wildcards"). Both are kept for
    what each needs: cloud 20 expands **bounded fields** (regions, any number of them), and S2 allows a **fixed public
    suffix** written in the manifest, never from a setup field, always through Core's guarded relay (later).
  - *Plugin-shipped scripts versus Core-shipped actions* (security N3 versus network 9). Both stay, as items 9 and 41.
  - *Approval conditions* (cloud 3's `when` read handler and cloud 23's price threshold). One `approval.when`, plus a
    threshold an administrator sets in Core that the plugin cannot lower (the threshold is later).

## Security model

Every item follows the rules of the 2026-10-20 audit's workstreams:

1. **Runtime hardening (security 9).** Handlers keep the Deno sandbox, `--deny-net` ranges, bubblewrap or `nobody`,
   the mutating-host-function rules and hooks that act for nobody. A read handler someone calls still changes nothing.
2. **Egress and SSRF (`internal/probe/guard.go`).** Every request **Core** makes for a plugin (pinned hosts,
   credentialed hosts, WebSockets, token exchanges) dials through the new `probe.GuardedDialer`: cloud metadata
   addresses are always refused; private, loopback and CGNAT addresses only when the host is one a connection names and
   that connection may reach private networks (always for instance connections, by permission for a workspace's, item
   1). Redirects are returned to the handler, never followed, so a credential never leaves its host.
3. **Sealed secrets (`Vault.Seal`).** Connection values, exchanged tokens, sessions, gated-call inputs and import scans
   are sealed at rest. Core opens a connection secret for itself only through `SharedSecret` (item 18) and the egress
   relay (item 11); neither returns it to a browser or a handler.
4. **Step-up and approvals.** `stepUp` handlers need a recent sign-in on every path that can reach them (item 42).
   Approval-gated handlers (item 3) need a second person who steps up to approve.
5. **Workspace scoping (security 15).** Authorization uses the caller's **own** role (`workspaces.Caller`), never a
   raised one. A workspace's connection never acts as the installing administrator: its background runs act for nobody
   (egress-only tokens, no `ctx.wmi`) and it never changes Core or its servers.
6. **Audit.** A call's secret fields are redacted by the manifest (item 54); every opening of a shared secret, every
   gated call and every Core-to-plugin call is audited.

## The list

**Built** (on this branch, with tests), **Partial** (the plugin side is built; a part named there is later),
**Later** (designed here, for a later minor version).

| # | Item | Sources | Status |
| --- | --- | --- | --- |
| 1 | Workspace-owned connections | network 1, storage 1, cloud 1, migration A6 | Built |
| 2 | Scopes within a connection | network 2, storage 2, cloud 2 | Built (label-derived scopes later) |
| 3 | Approval-gated handlers | network 3, security N4, cloud 3 and 23 | Built (price threshold and gated Flow steps later) |
| 4 | Alert and event fields for Incidents | network 4, cloud 4, storage 4, security N7, migration A4 | Built |
| 5 | Assets and relations | network 5, storage 5 and S4, cloud 5, migration A2, service map §9 | Built (wired to the inventory's intake) |
| 6 | Searchable types | network 6, search §10 | Built on `claude/build-search`, adopted |
| 7 | Metrics | network 7, security N6, storage S5, cloud 7 | Partial: `ctx.metrics.write` built; scrape handler and targets later |
| 8 | Backup sources | network 8, storage 8 | Later |
| 9 | Core-owned agent actions with sealed inputs | network 9 | Later |
| 10 | Secret Flow outputs | network 10 | Later |
| 11 | Core-held credentials | network 11, cloud 11, storage 11 | Built (static, OAuth 2 client credentials with mapped token URLs, session with base URL, when); `aws` and `ovh-signature` later |
| 12 | Core's egress address | network 12, cloud 12 | Later |
| 13 | Webhook verifiers | network 13, storage S10, cloud 13 | Built (prefix, base64, timestamped HMAC); `setSecret` and SNS later |
| 14 | Connection self-rotation | network 14, cloud 14 | Later |
| 15 | A `hujson` code language | network 15 | Built (validation; the web editor treats it as text) |
| 16 | Log streams | network 16, Observability | Built (`ctx.logs.write`) |
| 17 | Stack files under approval | network 17 | Later |
| 18 | Plugin connections as Core data sources | network 18, migration A9, observability §7.5 | Built |
| 19 | Per-connection egress rate limits | cloud 19 | Later |
| 20 | Egress patterns from bounded fields | cloud 20 | Built |
| 21 | Typed confirmation | cloud 21 | Built (server check; the web dialog later) |
| 22 | Console relay | cloud 22 | Later |
| 23 | Categories `cloud`, `security`, `access` | cloud 16, security N12 | Built |
| 24 | Cost model | cloud 17 | Later |
| 25 | DNS provider for ACME DNS-01 | cloud 18 | Later |
| 26 | WebSockets to pinned hosts | storage S1 | Built (pinned and credentialed hosts; through an agent later) |
| 27 | Provider-suffix egress | storage S2 | Later |
| 28 | Read-only view of Core's storage locations | storage S3 | Later |
| 29 | Protection evidence for Backups | storage S6 | Later |
| 30 | Core-generated repository credentials | storage S7 | Partial: the backup-repository consumer generates the restic password |
| 31 | `when` in connection fields | storage S8 | Built (server; the web panel later) |
| 32 | Large transfers | storage S9 | Later |
| 33 | Core-initiated connections | storage S11 | Built (Go API; the Garage add-on calls it) |
| 34 | List-typed connection field in egress | storage S12 | Built (server; the web panel later) |
| 35 | Core-to-plugin call path and provisioners | storage S13 | Built (backup-repository consumer) |
| 36 | Provider-managed backups, read-only | cloud 8b | Later |
| 37 | Enrolment for provisioned servers | cloud 9b | Later |
| 38 | Auto-approval of fully matched enrolments | cloud 9c | Later |
| 39 | Server panel and remote access | security N1, N11 | Later |
| 40 | Launch result | security N2 | Later |
| 41 | Plugin action templates run with approval | security N3 | Later |
| 42 | Step-up on every caller path | security N5, migration A7 | Built (N5); A7 later |
| 43 | Geo map section and widget | security N8 | Later |
| 44 | The caller's address | security N9 | Built |
| 45 | Core add-on bindings | security N10 | Later |
| 46 | CIDR fields | security N13 | Built (server check) |
| 47 | Secret backend for Automation | security N14 | Later (uses item 35's path) |
| 48 | Import providers | migration A1 | Built |
| 49 | Subscriptions to Core events | migration A3 | Later |
| 50 | Poll continuation | migration A5 | Built |
| 51 | Compliance fact collectors and check bundles | compliance Q11 | Built (CEL type-checked by the compliance module's hook) |
| 52 | Dashboard widgets and published reads | dashboard §12 | Later |
| 53 | Catalog rules for API 6 | migration A8 | Built in `pluginkit`; `catalog.ts` on `claude/catalog-api6-rules` |
| 54 | Redact a call's secret fields by the manifest | security N15 | Built |
| 55 | Read handlers refreshing their own session secrets | security N16 | Later (item 11's `session` covers most cases) |

---

### 1. Workspace-owned connections

A named connection (`connection.multiple`) belongs to a workspace, or to the instance as before.

- **Enabling.** An instance administrator acting as themselves enables a plugin for a workspace
  (`PUT /api/plugins/{id}/workspaces/{ws}` `{ privateNetworks }`, step-up, audited `plugin.workspace.enable`).
  `privateNetworks` lets that workspace's connections name hosts on private networks; this machine (loopback,
  `localhost`, link-local) never. Disabling (`DELETE`) hides the workspace's connections from everyone but instance
  administrators, stops their schedules and the inventory's collection.
- **Owning.** `POST /api/plugins/{id}/connections` takes `workspace`. That workspace's administrators (their own role)
  create, change, test and remove its connections; only instance administrators create instance connections. A
  connection never changes workspace. Agent fields of a workspace's connection need `Host.CanUseServer`.
- **Calling.** Instance administrators may call any connection. Anyone else needs a role in the connection's workspace,
  or the scope's (item 2):

  | Handler | Least workspace role |
  | --- | --- |
  | read | operator |
  | write or job with `"workspaceRole": "operator"` | operator |
  | other writes and jobs; `stepUp` and approval-gated handlers | admin |

  `workspaceRole` may raise a read to `admin` or lower a plain write to `operator`. `GET /api/plugins` and
  `GET /api/plugins/{id}` list the API 6 plugins enabled for the caller's workspaces, without instance values; the
  connections list shows values only to the connection's workspace administrators; handler logs only to administrators.
- **Inside the handler.** `ctx.workspace` is `{ id, role }`. `store` and `secrets` writes follow the handler's role;
  `identity.*`, `containers.*`, `backups.*` and `legacy.*` stay instance-administrator only and are refused on a
  workspace's connection. `ctx.wmi` runs as the caller.
- **Background runs** of a workspace's connection act for nobody: an egress-only token (relayed, pinned and
  credentialed hosts), no `ctx.wmi`, never as the installing administrator.
- **Records** (events, alerts, assets, facts, telemetry) carry `plugin.workspace`.

### 2. Scopes within a connection

```json
"connection": { "multiple": true, "scopes": { "label": "Site", "source": "sites" } }
```

- `source` is a read handler returning `[{ id, name }]` (up to 1,000), read when the connection is saved and on
  `POST /api/plugins/{id}/connections/{conn}/scopes/refresh`; kept in `plugin_scopes`.
- An instance administrator binds an instance connection's scopes to workspaces the plugin is enabled for
  (`PUT …/scopes` `{ bindings: { scope: workspace } }`, audited `plugin.scope.bind`).
- A call passes `scope`; Core refuses an unknown scope, or one bound to a workspace where the caller lacks the role,
  before Deno starts. `ctx.scope` is `{ id, name, workspace }`.
- **Later:** scopes derived from a label value (cloud 2).

### 3. Approval-gated handlers

```json
"destroy": { "file": "servers.ts", "export": "destroy", "mode": "write", "stepUp": true,
  "approval": { "approvers": "admins", "when": "needsApproval", "expires": "24h" } }
```

- `approvers`: `admins`, `workspace-admins` or `group:<name>`; `"approval": "required"` is `{ "approvers": "admins" }`.
  `expires` is 5m–720h (24h by default).
- `when` (a read handler) answers `{ required, reason }` for the call's input; not required runs at once.
- Otherwise Core keeps the exact input sealed with its digest (`plugin_approval_requests`) and opens an approval of kind
  `plugin` (approvals migration 4) that needs a signed-in person other than the requester; approving needs step-up.
  The description shows the input with secret-looking values hidden. The call answers 202.
- On approval Core runs the handler **as the requester**, after checking the requester is active and still allowed;
  jobs are queued as Executions. Rejected, expired or cancelled requests never reach the plugin. Activity has
  `plugin.approval.request`, `approval.approved` and `plugin.call` "approved by …"; a secret or file result is not kept.
- `GET /api/plugins/{id}/approvals` lists requests, states and results.
- **Later:** cloud 23's price threshold; gated Flow steps (cloud G5).

### 4. Alert and event fields for Incidents

`ctx.alerts.raise` and events from sources take:

| Field | Meaning |
| --- | --- |
| `resource` | `{ environmentId }`, or `{ identifier }` with `hostname:`, `fqdn:`, `ip:` or `environment:`, resolved by Core (`Host.ResolveServer`) |
| `asset`, `cause` | `{ type, id }` of the plugin's own assets |
| `scope` | a scope of the connection |
| `labels` | up to 32, 64-character keys, 256-character values |

Details: `plugin.connection`, `plugin.scope`, `plugin.workspace`, `plugin.asset`, `plugin.cause`, `plugin.identifier`,
`label.<key>`. The server's resolver matches an exact, unique server by name, endpoint host, or a reported public
address; the inventory's trusted identifiers replace it when the service map ships. **A workspace's connection never
attaches alerts to Core's servers** (the identifier stays in the details), so a plugin cannot put alerts on servers its
connection's workspace does not own. `ctx.alerts.acknowledge(key, { actor, message })` and `unacknowledge` record
Activity as `<Plugin>:<actor>` and call `Host.Acknowledge`, which Incidents registers.

### 5. Assets and relations

The manifest's `contributes.assets` is the service map's shape, mapped onto the inventory's built intake
(`internal/modules/inventory/plugins.go`):

```json
"contributes": { "assets": { "source": "inventory", "interval": "15m",
  "types": [{ "id": "device", "label": "UniFi device", "category": "network", "class": "network.switch",
              "facts": [{ "key": "firmware", "label": "Firmware", "track": true }], "identifiers": ["mac", "serial"],
              "health": { "key": "state", "map": { "connected": "ok" } }, "bind": "server" }],
  "relations": [{ "id": "uplink", "type": "depends-on", "label": "Uplink" }] } }
```

- At install Core calls `inventory.ValidateContribution` (`Host.Assets.ValidateAssets`); per connection
  `RegisterPlugin` with a `collect(ctx, cursor)` that runs the source handler; `UnregisterPlugin` on uninstall,
  connection removal and workspace disable. The inventory enforces its budgets (pages, 20,000 assets, 100,000
  relations, declared facts and schemes) and plugins never read it.
- The collection returns the inventory's `PluginReport`: `{ assets, relations: [{ from, to, relation, detail }],
  removed, complete, cursor }`, with ends as `{ type, id }` or `{ identifier: "scheme:value" }`.
- Identifier schemes: the service map's, `cidr`, storage S4's and plugin-scoped `x-<name>`.

### 6. Searchable types

Adopted unchanged from `claude/build-search` (`internal/pluginkit/search.go`, host `search`): `contributes.search:
[{ type, label, icon, fields: [{ name, kind, facet }], access: { kind: server|stack|uptime-monitor|backup-policy, from },
link: "route/{id}", mode: indexed|live, handler }]`, at most 10 types and 20 fields; `ctx.search.upsert(type, docs)`
(500 per call, 50,000 per plugin, 2 KiB bodies) and `ctx.search.remove(type, ids?)`; documents `plugin:<id>:<type>` in
`search_plugin_docs`; live types for administrators within 300 ms. Plugin API 6 does not define `contributes.search`
itself. In the combined Core branch, live search handlers join item 42's step-up rule, and documents written by a
workspace's connection carry its workspace (set by Core): only its members and administrators find them.

### 7. Metrics

Built: `ctx.metrics.write([{ name, type: gauge|counter, value, t, labels }])` (also `ctx.wmi.metrics.write`) with host
`metrics`: up to 2,000 samples per call, 20,000 a minute per plugin, names not starting `wmi_`, up to 16 labels, labels
`plugin` and `connection` set by Core, written through `Host.Telemetry` to `observability.Module.Write(ctx,
"plugin:"+id, ingest.Batch{Series})`. **Later:** declared series with cardinality caps, scrape handlers and S5 targets.

### 8–10, 12, 14, 17

Later, as designed by their sources: backup sources with `ctx.backups.write/read` (restore only from Core's restore
flow after approval); Core-shipped agent actions with sealed inputs; secret Flow outputs; `ctx.egress.source(host)`;
`ctx.connection.rotate(field, value)`; stack files under approval.

### 11. Core-held credentials

```json
"connection": { "fields": [{ "id": "url", "type": "url" }, { "id": "token", "type": "secret" }],
  "auth": [{ "host": "{url}", "type": "bearer", "token": "{token}" }] }
```

| `type` | Takes | Core adds |
| --- | --- | --- |
| `bearer` | `token` | `Authorization: Bearer …` |
| `header`, `query` | `name` (a parameter name may also hold underscores), `value` (a template such as `"Token {token}"`) | that header or parameter |
| `basic` | `username` (optional: empty when left out), `password` | `Authorization: Basic …` |
| `oauth2-client-credentials` | `tokenUrl`, `clientId`, `clientSecret`, `scopes`, `style` | a token Core exchanges and caches |
| `session` | `login` (a read handler), `ttl` | the login's headers and cookies |

- Fields an entry names are **held by Core**: left out of `ctx.connection`; only a session's login handler gets them.
- Requests to an auth host go through Core's relay; Core adds the credential, dials through the guard, never follows
  redirects, and retries once with a fresh token or session after a 401.
- `tokenUrl` is an https address, a `{url field}`, or `{ "field": "<select>", "map": { "<value>": "https://…" } }`
  (OVHcloud's regions); every mapped address must be on an egress host and every option mapped.
- `when` (as a field's) applies an entry only for some connection values; a host may have several entries when every
  one has a `when` (OVHcloud's OAuth 2 or application-key modes).
- A session's login may return `baseUrl` (an https address on an egress host, such as Backblaze B2's `apiUrl`):
  `ctx.session.baseUrl(host)` reads it and requests to it carry the session. A plugin with a session reaches all its
  hosts through Core.
- Exchanged tokens and sessions are sealed in `plugin_sessions` and dropped when the connection changes.
- **Later:** `aws` (SigV4 by Core, cloud 11b, so AWS keeps no long-lived keys in handlers) and `ovh-signature` (11c).

### 13. Webhook verifiers

Built: `hmac-sha256` with `prefix` and `encoding` (`hex`, `base64`); `timestamped-hmac-sha256` with `header`
and `format` (`t={t},v1={sig}`, signing `{t}.{body}`, five minutes' tolerance). **Later:** `ctx.webhooks.setSecret`, SNS.

### 15. `hujson`

`language: "hujson"` for code fields with `"api": 6`.

### 16. Log streams

Built: `ctx.logs.write([{ t, level, body, labels }])` (also `ctx.wmi.logs.write`) with host `logs`: up to 5,000 lines a
call and 20,000 a minute per plugin, bodies up to 16 KiB, labels as item 7, written through `Host.Telemetry` to
`observability.Module.Write(ctx, "plugin:"+id, ingest.Batch{Logs})` with labels `plugin=<id>` and `connection=<id>`.

### 18. Plugin connections as Core data sources

```json
"connection": { "share": { "kind": "zabbix", "fields": { "url": "url", "token": "token" } } }
```

- `fields` maps the data source's field (`url`, `token`, `pin`, `via`, …) to the connection field; `pin` must be a
  fingerprint, `via` an agent and `url` a url field. Listed in the review as `share:<kind>:<field>=<connection field>`.
- `plugins.CanUseConnection(ctx, userID, pluginID, connID)`: instance administrators, or the connection's workspace
  administrators while the plugin is enabled there. `SharedConnections(ctx, userID, kind)` lists
  `{ PluginID, ConnID, Name }` the user may link; `GET /api/plugins/shared-connections?kind=` serves the editor.
- `plugins.SharedSecret(ctx, pluginID, connID, kind, field)` and `ConnectionSecret(ctx, pluginID, connID, field,
  purpose)` (Observability's `PluginSecret`) check the share, the field, that a data source is linked
  (`Module.Links`, which Observability provides; without it they refuse), the plugin and, for a workspace's
  connection, that it is enabled there. **Every** opening is audited as `plugin.connection.secret` without the value.
- Removing the share, the field, the connection or the plugin breaks the link at the next query.

### 20. Egress patterns from bounded fields

`"egress": ["ec2.{regions}.amazonaws.com"]` with `regions` a connection select (single or `multiple`) whose options are
DNS labels; Core expands it to the chosen values. A pattern may sit anywhere inside a host
(`network.compute.{osRegions}.cloud.ovh.net`), names one or two fields, is never pinned, and each substituted value is
checked as one DNS label. Up to 200 options; the 20-entry limit counts manifest entries.

### 21. Typed confirmation

`"confirmText": "{name}"` on an action or form: the call carries `confirmed`, which must equal the text filled from
the call's input. Every action and form using the handler asks the same text.

### 23. Categories

`cloud`, `security` and `access`, with `"api": 6`.

### 26. WebSockets to pinned hosts

A handler's `new WebSocket("wss://<host>/…")` to a pinned or credentialed host goes to `/hooks/plugin-runtime/socket`
with the call's token as its sub-protocol; Core dials through the guard, trusts only the pinned certificate, adds the
credential and relays messages (8 MiB each, 64 MiB in all, until the token expires). **Later:** through an agent.

### 31, 34. `when`, lists and multiple selects in the connection

With `"api": 6` connection fields take `when` (hidden fields are neither required nor saved), `select` with `multiple`
(saved as a JSON list) and `list` (1–10 items of text, url, fingerprint, number, boolean or select fields, saved as
JSON; handlers get objects). Egress may name list items: `"{mgrs[].url} pin {mgrs[].pin} via {server}"`.

### 33. Core-initiated connections

`plugins.EnsureManagedConnection(ctx, actor, ManagedConnection{ Plugin, Name, Values, Meta, ManagedBy })` and
`RemoveManagedConnection(ctx, actor, plugin, managedBy)`: a Core feature (the Garage add-on, after its own stepped-up
confirmation) keeps a connection people cannot change or remove (409), audited for the person who confirmed it, with
`Meta` read by handlers as `ctx.connectionMeta`. An add-on's loopback admin port (Garage's `127.0.0.1:3903`) is reached
with `"{admin} via {server}"` egress and the agent field set to the add-on's server. Installing the plugin from the
official catalog as part of the add-on's install stays the add-on's call to the existing install flow.

### 35. Core-to-plugin call path and provisioners

- `Module.CallFor(ctx, CoreCall{ Plugin, Connection, Scope, Handler, Kind, Purpose, Actor, Args })` runs a handler
  declared for that contribution kind as an actor who may use the connection, audited `plugin.core-call`.
- `contributes.provisioners: [{ id, label, consumers, kind: s3|sftp, fields, handler }]`.
  `GET /api/plugins/provisioners?consumer=` lists them with usable connections;
  `POST /api/plugins/{id}/provisioners/{prov}` `{ connection, consumer, name, fields }` runs the handler with
  `{ consumer, name, fields }`. S3 results are `{ endpoint, region, bucket, prefix, pathStyle, immutability,
  credentials: { accessKeyId, secretAccessKey } }`; SFTP `{ host, port, path, username, hostKey, credentials:
  { password | privateKey } }`. They go to the consumer registered with `Module.RegisterConsumer` only; the response
  names what was created.
- The `backup-repository` consumer creates the repository through Core's API with a restic password **Core generates**,
  so the plugin never sees it. `log-archive` and `workspace-storage` register when their editors adopt it.

### 42. Step-up on every caller path

With `"api": 6`, a `stepUp` or approval-gated handler cannot be a schedule, poll, webhook or hook handler, start-up,
install or connection test handler, Flow or Procedure step, panel source, `optionsFrom`, `values`, capabilities, scope,
auth login, approval `when`, or anything Core runs by itself (exposure, containment, sync kinds, app releases, assets,
compliance facts). **Later:** step-up propagation into `ctx.wmi` (migration A7).

### 44. The caller's address

`ctx.caller.ip` on page calls of API 6 plugins.

### 46. CIDR fields

`"type": "cidr"` (with `multiple`) in dialogs, forms, filters and Flow step inputs; Core checks the values before the
handler runs; `0.0.0.0/0` and `::/0` need `"allowAll": true`.

### 48. Import providers

- `contributes.imports: [{ id, label, scan, fields }]`; `POST /api/plugins/{id}/imports/{imp}` `{ connection, fields }`
  queues the **job** handler as an Execution; fields travel once in the job and are not kept.
- The scan returns `{ items: [{ key, kind, name, status, detail, notes, body, refs }], notes, report }`, sealed in
  `plugin_imports`. `GET …/{importId}` is the plan: `apply`, `unsupported` (its module is not built: `user`,
  `thresholdAlert`, `observeRule`, `escalationPolicy`, `incidentRule`, `contactSuggestion`) or `invalid`.
- `POST …/{importId}/apply` `{ items, version }` creates `alerter`, `uptimeMonitor`, `group`, `maintenanceWindow` and
  `tag` items through Core's API as the applying administrator, in dependency order, replacing `{{ref:<key>}}`.

### 50. Poll continuation

`{ events, cursor, more: true }` runs the poll again at once, up to 10 times per tick.

### 51. Compliance fact collectors and check bundles

The Compliance build's shape:

```json
"contributes": {
  "complianceFacts": [{ "family": "<plugin>.tls", "assetKind": "endpoint", "handler": "tlsFacts",
                        "schema": { "type": "object", "properties": { "version": { "type": "string" } } }, "maxBytes": 65536 }],
  "complianceChecks": [{ "id": "<plugin>.tls13", "assetKind": "endpoint", "severity": "medium", "title": "TLS 1.3",
                         "facts": ["<plugin>.tls"], "expr": "facts.version == '1.3'", "fix": { "text": "…" },
                         "controls": ["cis-controls-v8 3.10 partial"] }],
  "complianceBenchmarks": [{ "id": "<plugin>.mail", "name": "Mail posture", "assetKind": "endpoint", "checks": ["<plugin>.tls13"] }] }
```

- `assetKind`: `domain`, `server`, `endpoint` or `plugin:<plugin>:<type>`. Families, checks and benchmarks are
  prefixed with the plugin's own ID; a check may only read its own plugin's families. `schema` is a JSON Schema subset
  (type, properties, required, additionalProperties, items, enum, minimum, maximum, maxLength, maxItems, pattern);
  `maxBytes` ≤ 1 MiB (64 KiB by default).
- At install Core calls `Host.ComplianceCheck` (the compliance module type-checks the CEL).
- `Plugins.ComplianceFacts(ctx, plugin, family, assetKey) (any, error)` runs the handler with `{ assetKey }` for each
  connection until one answers, checks the schema and size, and redacts secret-looking keys as agent facts are;
  `compliance.Module.PluginFacts` takes it through an interface.

### 53. Catalog rules

`pluginkit.API` is 6 and validates everything above. The plugins repository's `scripts/catalog.ts` mirrors it on
`claude/catalog-api6-rules`: `"api": 6`, the new categories, connection `scopes`, `auth`, `share`, list, multiple and
when; egress list and pattern entries; handler `approval` and `workspaceRole`; `confirmText`; `cidr`; `hujson`; hosts
`logs` and `metrics`; webhook `prefix`, `encoding`, `format`; `contributes.assets`, `provisioners`, `imports`,
`complianceFacts`, `complianceChecks`, `complianceBenchmarks`; the step-up rule of item 42.

### 54. Redact a call's secret fields by the manifest

The audit trail's record of `POST /api/plugins/{id}/call/{handler}` redacts `args.<id>` for every field of type
`secret` in the dialogs, forms and Flow steps calling that handler (`platform.AuditPaths`), whatever the field's name.

### 22, 24, 25, 27–30, 32, 36–41, 43, 45, 47, 49, 52, 55

Later, as their sources design them.

## Install review

`Grants()` gains `auth:<host>:<type>`, `scopes`, `approval:<handler>`, `assets`, `provisioner:<id>`, `import:<id>`,
`share:<kind>:<field>=<connection field>`, `compliance:<family>` and `compliance:checks`; the web Marketplace lists
them the same way, so an update that widens them asks again.

## Answers to the plugin builds

**Cloud (`claude/design-plugins-cloud-a8ee88` §9):**

1. *Field-mapped tokenUrl:* built. `"tokenUrl": { "field": "region", "map": { "eu": "https://www.ovh.com/auth/oauth2/token", … } }`;
   every option must be mapped and every mapped address must be https on an egress host.
2. *Conditional auth:* built. Auth entries take `when`; several entries for one host are allowed when each has one.
3. *11b and 11c:* on the Later list; AWS waits for `aws` so it keeps no long-lived keys in handlers.
4. *Mid-host patterns:* allowed (`network.compute.{osRegions}.cloud.ovh.net`); each substituted value is checked as
   one DNS label.
5. *Approval `when` and item 23:* `when` is built; the price threshold is Later.
6. *`ip:` identifiers:* resolved through `Host.ResolveServer` to an exact, unique server by endpoint host or reported
   public address; never for a workspace's connection. The inventory's identifier schemes (`ip`, `cloud-instance`)
   replace the resolver when the service map ships, through the same hook.

**Storage (`claude/storage-plugins-build`):**

1. *Item 33:* built (`EnsureManagedConnection`, `ctx.connectionMeta`, loopback through the add-on server's agent).
2. *Provisioner credentials:* `credentials: { accessKeyId, secretAccessKey }` confirmed; the backup-repository consumer
   generates and seals the restic password.
3. *Item 28:* Later, noted.
4. *Session base URL:* built (`baseUrl`, `ctx.session.baseUrl(host)`); the host must already be an egress host, so
   B2's `apiNNN.backblazeb2.com` needs item 27 (Later) or the cluster hosts listed.
5. *Item 26:* pinned WebSockets built; through an agent Later.
6. *Catalog rules:* on `claude/catalog-api6-rules` in the plugins repository.

## Cross-reference

| Source | Merged |
| --- | --- |
| network 1–18 | 1–18 |
| storage 1, 2, 3, 4, 5, 6, 7, 8, 11, 13 | as network |
| storage S1–S13 | 26, 27, 28, 5, 7, 29, 30, 31, 32, 13, 33, 34, 35 |
| cloud 1–14 | as network, with 8b → 36, 9b → 37, 9c → 38, 11b/11c → 11 |
| cloud 16–23 | 23, 24, 25, 19, 20, 21, 22, 3 |
| security N1–N16 | 39, 40, 41, 3, 42, 7, 4, 43, 44, 45, 39, 23, 46, 47, 54, 55 |
| migration A1–A9 | 48, 5, 49, 4, 50, 1, 42, 53, 18 |
| service map §9 | 5 |
| search §10 | 6 |
| dashboard §12 | 52 |
| observability §7.5 | 18 (and 16, 7) |
| compliance Q11 | 51 |
