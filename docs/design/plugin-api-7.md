# Plugin API 7: Nodes

> **Status:** Built (Automation v2 MR 12), not yet released. Kyle approved the design; departures are listed under "As built" at the end. User docs: [Plugins](../PLUGINS.md#flow-builder-nodes-api-7).

API 1–6 let plugins draw pages, reach their service and take part in Core. API 7 lets them add **nodes** to the Flow
Builder: integration nodes with operations, trigger nodes, and credential types, described mostly as data so that most
integrations need no handler code. It is the base for MR 13 (the first 15 SaaS integration plugins). Sources: report
§2.5 and §4.5 (`docs/Automation v2 Architecture/`), decisions 4, 5 and 8 in §9.

Plugins written for API 1–6 keep working unchanged. Every field below needs `"api": 7`; an API 6 Core leaves API 7
catalog entries out (`pluginkit.Verify` already skips a newer API).

## 1. What a plugin can add

| Manifest field | What it adds | Code needed |
| --- | --- | --- |
| `icon` | The plugin's icon: an SVG in the bundle | No |
| `credentials` | Credential types, listed under **Credentials** with Core's built-in types | No |
| `nodes` | Builder nodes, each with operations grouped by resource | No (declarative) or a handler |
| `nodes[].trigger` | Trigger nodes: polling, webhook, or one of the plugin's API 4 events | No, or a handler |

**For free, with no manifest change:** every installed API 4–6 plugin's `contributes.flowSteps` become nodes (one per
step, its `inputs` as parameters, the plugin's connection as its credential), and its `events` become one trigger node,
"On *Plugin* Event". The generic **Plugin Step** node (`plugin.step`) stays, so saved Flows that use it still run.

## 2. Example: a declarative node

```jsonc
{
  "id": "wemanageit.example", "api": 7, "icon": "icons/example.svg",
  "egress": ["api.example.com"],
  "credentials": [{
    "id": "apiKey", "title": "Example API Key",
    "fields": [{ "id": "key", "label": "API key", "type": "secret", "required": true }],
    "hosts": ["api.example.com"],
    "auth": [{ "host": "api.example.com", "type": "bearer", "token": "{key}" }],
    "test": { "method": "GET", "url": "https://api.example.com/v1/me" }
  }],
  "nodes": [{
    "id": "ticket", "version": 1, "title": "Example", "description": "Tickets in Example.",
    "credentials": [{ "name": "auth", "types": ["apiKey"], "required": true }],
    "request": { "baseUrl": "https://api.example.com/v1", "headers": { "Accept": "application/json" } },
    "operations": [
      { "id": "list", "resource": "Ticket", "title": "List Tickets", "action": "read",
        "parameters": [
          { "name": "project", "label": "Project", "type": "options", "required": true,
            "optionsFrom": { "request": { "method": "GET", "url": "/projects" },
                             "items": "body.projects", "value": "{{ $item.id }}", "label": "{{ $item.name }}" },
            "search": true },
          { "name": "status", "label": "Status", "type": "options", "options": ["open", "closed"],
            "send": { "in": "query", "name": "status" } },
          { "name": "returnAll", "label": "Return all", "type": "boolean", "default": false }
        ],
        "request": { "method": "GET", "url": "/projects/{{ $parameter.project }}/tickets" },
        "response": { "items": "body.tickets",
          "pagination": { "type": "cursor", "cursor": "body.next", "send": { "in": "query", "name": "after" },
                          "while": "{{ $parameter.returnAll }}", "max": 50 } } },
      { "id": "create", "resource": "Ticket", "title": "Create Ticket", "action": "write",
        "parameters": [
          { "name": "title", "label": "Title", "type": "string", "required": true, "send": { "in": "body" } },
          { "name": "priority", "label": "Priority", "type": "options", "options": ["low", "high"],
            "send": { "in": "body" }, "showWhen": { "advanced": [true] } }
        ],
        "request": { "method": "POST", "url": "/tickets" } }
    ]
  }]
}
```

## 3. Nodes

A node is one entry in the node panel ("Example") with one or more **operations**, grouped by `resource`. In node
details the user picks a Resource, then an Operation, and sees only that operation's parameters. The node panel's
search also lists each operation on its own ("Example: Create Ticket"), so typing "create ticket" finds it.

- **Type name** in the graph: `plugin:<pluginId>:<nodeId>`, the same scheme as Flow step references. The node stores its
  `version`; when a plugin raises it, the Builder marks the node "Updated: review parameters" and Check reports what the
  new version needs. A plugin keeps old parameter names working or raises the version.
- **Fields:** `id`, `version`, `title` (Title Case), `description`, `icon` (an SVG in the bundle or `lucide:<name>`;
  default the plugin's icon), `group` (a sub-heading under the plugin in the node panel), `credentials` (slots),
  `request` (defaults for every operation), `parameters` (shared by every operation), `operations` (1–100), `trigger`.
- **Operation fields:** `id`, `resource`, `title`, `description`, `action` (`read`, `write` or `infra`; see §7),
  `parameters`, then either `request` and `response` (declarative) or `handler` (a handler with `mode: "node"`), plus
  `mode` (`perItem`, the default, or `once`) and the API 6 `approval` and `workspaceRole`.
- **Limits:** up to 50 nodes, 100 operations per node and 100 parameters per operation; a manifest stays under 1 MiB.

### Parameters

A parameter is Core's existing `ParamSpec` (what the Builder already renders), plus what plugins need:

| Field | Meaning |
| --- | --- |
| `name`, `label`, `type`, `description`, `required`, `default`, `placeholder` | As Core nodes. Types: `string`, `number`, `boolean`, `options`, `multiOptions`, `json`, `code`, `list` (rows of `fields`), `keyValues`, `dateTime`, `color` |
| `options` | Fixed choices: strings, or `{value, label, description}` |
| `optionsFrom` | Choices only the service knows: a read `handler` returning `[{value, label, description?}]`, or a declarative `request` with `items`, `value` and `label`. The dropdown loads them as the user, with the node's credential and the parameters it depends on (`dependsOn`) |
| `search` | The dropdown searches as you type (`$search` reaches the handler or request) and pages with `$cursor` |
| `showWhen` | `displayOptions`-style conditional fields: shown only while each named parameter has one of the listed values (Core nodes already use this) |
| `advanced` | Shown under **Options** in node details, collapsed, and left out of requests while empty |
| `send` | Where the value goes in a declarative request: `{ "in": "query" \| "body" \| "header" \| "path", "name"?, "type"? }`. Empty optional values are not sent |

Every parameter accepts expressions (`{{ }}`, Expressions v2), as Core nodes do.

## 4. Declarative requests

Core runs declarative operations itself, in Go, with no Deno process. For each item (or once, for `mode: "once"`):

1. Evaluate `request` with Expressions v2: `$parameter` (this item's resolved parameters), `$json` and `$item` (the
   input item), `$credential` (the Credential's **non-secret** fields only, such as a URL or region), `$node` and
   `$execution`. Secret fields are never readable; only `auth` templates use them, at egress.
2. Merge the node's `request`, the operation's `request`, and every parameter's `send`. `url` is joined to `baseUrl`;
   `body` is JSON by default, or `bodyType: "form"`; path values are URL-escaped.
3. Send it through the credential (§6), limited to the plugin's `egress` hosts **and** the Credential's hosts, with
   Core's guarded egress client (no redirect to another host, no private addresses unless egress names one, a 30 s
   timeout per request, at most 4 concurrent requests per node unless `batch` says fewer, and `batch.interval` for rate
   limits).
4. Map the response with `response`: `items` (a path such as `body.tickets`, or an expression; a list becomes one item
   per element, anything else one item), optional `map` (an expression per output item), `errors` (`when` and
   `message` expressions, beyond the default of non-2xx failing), `pagination` (`offset`, `page`, `cursor`, `nextUrl` or
   `linkHeader`, with `while` and a hard `max` of pages), and `pairedItem` back to the input item.

Responses are capped at 16 MiB per request and 1 MiB per item, as Core's HTTP Request node is. **Continue on Fail**,
**Retry on Fail**, pin data and per-node run records work as for every node.

## 5. Handler nodes

When data can't describe an operation, it names a handler with `"mode": "node"`. Core calls it **once per node run**
with every item (in batches of 100), not once per item, so a Deno process starts once:

```ts
import type { NodeInput, NodeContext, NodeOutput } from "./wmi-plugin.d.ts";

export async function createTicket(input: NodeInput, ctx: NodeContext): Promise<NodeOutput> {
  const out = [];
  for (const it of input.items) {           // it.json, it.parameters (resolved per item), it.index
    const r = await ctx.fetch("https://api.example.com/v1/tickets", { method: "POST", body: JSON.stringify(it.parameters) });
    out.push({ json: await r.json(), pairedItem: it.index });
  }
  return { items: out };                    // or { outputs: [[...], [...]] } for several outputs
}
```

- `ctx.fetch` and plain `fetch` reach only the plugin's egress hosts. Requests to the Credential's hosts go through Core,
  which adds the secret (as API 6 Core-held credentials do), so the handler never sees it.
- `ctx` keeps API 6's `store`, `log`, `audit` and `wmi`, plus `node` (`{type, operation, name}`), `execution` (`{id,
  flow}`), `credential` (non-secret fields) and `continueOnFail`. A thrown error fails the node, or becomes an error item
  under Continue on Fail.
- Handlers for `optionsFrom` are ordinary read handlers that get `{ parameters, search, cursor }` and return
  `{ options, cursor? }`.

## 6. Credentials

A node's credential slot names the kinds it takes in `types`:

- **A plugin credential type** (`credentials[].id`): Core registers it in the credential catalogue as
  `plugin.<pluginId>.<id>`, beside API Key, Bearer, Basic, Header and OAuth2. The **Credentials** page draws its form from
  `fields`. `hosts` (templates such as `{url}` or `api.github.com`) are its allowed hosts, set by the plugin, not typed
  by the user. `auth` entries reuse API 6's `Auth` (`bearer`, `header`, `basic`, `query`, `oauth2-client-credentials`)
  plus `oauth2` (authorization code with PKCE, where the manifest fixes `authUrl`, `tokenUrl` and `scopes` and the user
  brings a client ID and secret). `test` is a declarative request or a read handler the **Test** button runs.
- **A built-in type** (`api_key`, `bearer_token`, `basic_auth`, `header_auth`, `oauth2`): for services where a generic
  credential fits.
- **`connection`**: the plugin's own connection, set up by an administrator under Integrations. This is how API 4–6
  plugins' nodes work. A run may use a connection only when it is owned by or bound to the Flow's workspace (API 6
  workspaces), the handler's `workspaceRole` allows the run's owner, and, for a global connection, the owner is an
  administrator (today's rule for Flow steps).

Credentials are workspace Connection Resources, so sharing, use access, audit per node run and secret masking are
Credentials v2's, unchanged. Uninstalling a plugin keeps its Credentials (never deleted); nodes that need them report
"the plugin is not installed".

## 7. Triggers

A node with `trigger` is a trigger node (no input, one output):

- **`poll`**: Core calls a declarative `request` or a read handler every `every` (default 5 minutes, at least 1 minute,
  which the user may raise). It gets `{ parameters, state, first }` and returns `{ items, state }`; Core keeps `state`
  per Flow node and starts a run when `items` is not empty. A declarative poll can instead set `dedupe` (a key path; Core
  remembers the last 10,000 keys) or `since` (a timestamp field; Core keeps the newest).
- **`webhook`**: Core gives each trigger node its own URL under `/hooks/plugins/<flow>/<node>` with a secret Core holds,
  verified as API 4–6 webhooks are (`hmac-sha256`, `timestamped-hmac-sha256`, `token`, `query`). Optional `subscribe`
  and `unsubscribe` handlers register the URL with the service when the Flow is activated and remove it when it is
  deactivated or the node is deleted; a `handler` may reshape the body into items.
- **`event`**: one of the plugin's API 4 `events`, which the plugin's `sources` already deliver. No code at all.

Trigger runs act as whoever last saved the Flow (MR 9's rule for Webhook, Form and WeManageIt Event triggers).

## 8. Permissions and approvals (decision 5)

Each operation declares `action`:

- **`read`** and **`write`**: any workspace Developer may add the node; the run's owner needs use access to the
  Credential. `write` operations are recorded in Activity as `plugin.node`.
- **`infra`**: operations that change infrastructure (servers, networks, DNS, firewalls, identity). They behave like
  WeManageIt's own infrastructure nodes: Core adds the Approval parameters (Approvers, wait, not the starter) and asks
  for an Approval on **every run**, and the owner needs the same rights as for infrastructure nodes.
- A handler's API 6 `approval` and `workspaceRole` still apply on top.

Core decides the default from the plugin's category (`network`, `security`, `infrastructure`, `cloud`, `storage`
default `write` operations to `infra`), and `wmi plugin check` warns when a plugin in those categories marks a write
`write`.

## 9. The node catalogue

- `GET /api/flows/node-types` returns Core's nodes plus the nodes of every enabled, installed plugin. A `NodeSpec` gains
  `plugin` (`{id, name, version}`), `icon` (a Lucide name or `/api/plugins/{id}/icons/{file}`), `operations`
  (`{id, resource, title, description, action}`) and per-parameter `optionsFrom`, `search`, `dependsOn`, `advanced`.
- The catalogue is built when a plugin is installed, updated, enabled, disabled or removed, and pushed live over
  `useLive`, so an open Builder updates without a reload.
- `POST /api/flows/node-options` loads a dropdown's choices: `{type, operation, parameter, credential, parameters,
  search, cursor}`, run as the user, read-only, rate-limited, never cached across users.
- Icons are checked when a plugin is packed and installed (SVG only, at most 64 KiB, no scripts, event handlers,
  `foreignObject` or external references) and served as `image/svg+xml` with a sandboxing CSP, drawn with `<img>`.

## 10. SDK and templates

- **`wmi-plugin.d.ts`** gains `NodeInput`, `NodeContext`, `NodeOutput`, `Item`, `PollInput`, `PollOutput` and
  `OptionsInput`, for API 7.
- **`plugin.schema.json`**: a JSON Schema of the whole manifest, which `wmi plugin init` references through `$schema`,
  so editors complete and check declarative nodes while you type.
- **`wmi plugin init --template <name>`**: `page` (today's scaffold, the default), `node` (a declarative node with list,
  get and create operations, a credential type and a test), `node-handler` (a handler node and an `optionsFrom`
  handler) and `trigger` (a poll and a webhook trigger).
- **`wmi plugin check`** checks nodes: unique IDs, operations' requests and `send` targets against `egress`, expression
  syntax, no expression reading a secret field, `showWhen` naming real parameters, handler modes, icon safety.
- **`wmi plugin node <dir> <node> <operation>`** runs one operation locally against a JSON file of parameters, items
  and credential values, printing the request it would send (secrets redacted) and, with `--send`, the items it returns.
- **wemanageit-plugins:** `scripts/catalog.ts` learns API 7 (it mirrors `pluginkit`'s rules), its tests and the Deno
  test helpers gain a node runner, `docs/` gains "Writing node plugins", and the README lists which plugins have nodes.

## 11. Builder (UI, for approval)

Only the existing Builder parts change; no new pages:

- **Node panel:** a **Plugins** group with one entry per plugin node, showing the plugin's icon; search also matches
  operations. Uninstalled plugins' nodes in saved Flows show a "Plugin not installed" state on the canvas.
- **Node details:** Resource and Operation selects at the top; `optionsFrom` parameters as searchable dropdowns that
  load as you type, with a reload button; `advanced` parameters under a collapsed **Options** section; the credential
  picker lists Credentials of the slot's types and, for `connection`, the plugin's connections in this workspace, with
  **New Credential**.
- All in Graphite tokens, Title Case for the selects' titles and sentence case for labels.

## 12. Compatibility and tests

- API 1–6 manifests validate and run as before; `pluginkit` tests for each API stay, and new tests check that an API 6
  manifest with `nodes` is rejected and an API 7 one is accepted.
- An API 6 plugin's Flow steps and events appear as nodes and run; the legacy `plugin.step` node still runs saved Flows.
- Go tests cover the declarative runner (parameter routing, pagination, error mapping, host limits, secret redaction),
  handler nodes, triggers (poll state, webhook verification, subscribe), credential types and the catalogue.
- Web tests cover the node panel, operation selects, `optionsFrom` and the credential picker.
- The plugins repo's catalog check and tests pass with an example API 7 plugin.

## 13. Not in this MR

Binary data in plugin nodes (MR 17's store, later); AI tools from plugin nodes (MR 10 can expose them later); the SaaS
integrations themselves (MR 13); npm-style community nodes (catalogs stay the only source).

## 14. Questions for Kyle

1. **Example plugin.** Should MR 12 convert one existing plugin to declarative nodes as the reference (Cloudflare DNS
   records and cache purge is small and useful), or leave all real nodes to MR 13?
2. **`infra` default.** Is defaulting write operations of network, security, infrastructure, cloud and storage plugins
   to "Approval on every run" right, or too strict for things like a Cloudflare cache purge?
3. **Free nodes for API 4–6 plugins.** Show every existing plugin's Flow steps and events as nodes straight away (yes
   in this design), or only for plugins that opt in with API 7?

## As built

Kyle approved the design with the defaults: no real plugin converted (a fixture plugin, `internal/pluginkit/testdata/nodes`, is used); `infra` as designed; API 4–6 Flow steps and events become nodes automatically.

Where the build goes beyond or differs from the text above:

- **Webhook address panel.** A saved webhook trigger node shows its address and subscription state in its details. Making a new secret needs a recent sign-in, is audited as `flow.hook.rotate`, and shows the secret once, as API 4 webhook sources do.
- **Connection picker.** A node slot that takes `connection` lists the plugin's connections the Flow's workspace may use (`GET /api/plugins/{id}/node-connections`).
- **Body type `text`.** A request may set `bodyType: text` as well as `json` and `form`. A text body is sent as it is (a string unchanged, anything else as JSON text) with `text/plain; charset=utf-8`. With any body type, a `Content-Type` the request's `headers` set wins, so AWS's `application/x-amz-json-1.1` or an upload's `application/octet-stream` can be sent.
- **Not done.** Hooks of a deleted Flow stay subscribed until the service drops them. A `{{ }}` in a request path is not URL-escaped; a parameter sent with `send: path` is.
- **More credential auth (later MR).** A credential type's `auth` may also use `body`, `token-exchange`, `hmac`, `jwt`, `aws-sigv4`, `azure-shared-key` and `snowflake-jwt`; query names may hold underscores and Basic auth may leave the username empty. Its `oauth2` may build `authUrl`, `tokenUrl` and `scopes` from the credential's fields and set a `tokenPrefix`, a `tokenHeader` and fixed `tokenParams`, and its `hosts` may name a data-centre field. Egress may list `*.domain` (any depth) for the requests Core sends; handlers never reach those hosts. Webhook triggers may verify with `hmac-sha1`. See "How a credential type is sent" in docs/PLUGINS.md.
