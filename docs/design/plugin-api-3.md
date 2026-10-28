# Plugin API 3: plugins that extend Core

> **Status:** Built (v1.15.0, merged in !94). User docs: [Extending WeManageIt (API 3)](../PLUGINS.md#extending-wemanageit-api-3).

Status: implemented. The reference is [PLUGINS.md](../PLUGINS.md#extending-wemanageit-api-3); this records the design.

Plugin API 2 lets handlers call WeManageIt's API (`ctx.wmi`) and reach services through an agent. API 3 adds what an
integration as deep as Pangolin needs to live entirely in a plugin, so Core keeps no Pangolin code. Everything here is
generic: Pangolin is the first plugin to use it, not a special case.

Plugins still never run code in the browser. Every screen is drawn by Core from the manifest or from **blocks** that
handlers return.

## Manifest additions (`"api": 3`)

| Field | Does |
| --- | --- |
| `connection.multiple` | Several named connections (for example one per Pangolin organization). Handlers get the chosen one; the page has a connection picker; schedules and hooks run per connection. |
| field type `certificate` | A PEM CA bundle. Requests from handlers trust it in addition to the public roots (Deno `DENO_CERT`). |
| field type `sharedValue` | The name of a WeManageIt shared value. Core resolves it at call time; the handler receives the value, never the name's storage. |
| handler `mode: "job"` | Runs as an Execution (`plugin.job`) with streamed logs (`ctx.log`), a `timeout` of up to 3600 seconds, and the result recorded. |
| handler `stepUp: true` | Core requires a recent sign-in or step-up before calling it. |
| `host` | Host functions the plugin may use beyond its own storage (below). Shown in the install review as wider access. |
| `schedules` | `{ "handler", "every": "15m" }`: run a read or job handler on an interval, per connection. |
| `startup` | A handler run once when Core starts, per connection (for example to mark interrupted operations undoable). |
| `hooks` | `{ "id", "handler" }`: public ingress at `POST /hooks/plugins/<plugin>/<hook>/<connection>`. The handler receives the body and headers and authenticates the caller itself (with `ctx.secrets`). |
| `contributes` | Places outside the plugin's page (below). |
| section type `view` | A section whose read handler returns blocks. |

### Contributions

| `contributes.` | Where it appears | Handlers |
| --- | --- | --- |
| `alerts` | Alert types: `{ "type", "label" }`, raised with `ctx.alerts` | — |
| `containerPanel` | A panel on every container (Containers → container → its plugin panel) | `source` (view) gets `{ environmentId, container, project, service }` |
| `identityTab` | A tab under Identity & access | `source` (view) |
| `procedureSteps` | Procedure step types `plugin:<id>:<step>` | `targets` (read: `[{ id, name }]`), `run` (job, gets `{ target }`) |
| `syncKinds` | Resource Sync tables, such as `[[pangolin_blueprint]]` | `plan` (read), `apply` (job), `release` (write) |
| `exposure` | Ingress evidence for vulnerability priorities | `source` (read: `{ workloads, incomplete }`) |
| `containment` | A network-access mitigation for vulnerability exceptions | `validate` (read), `apply` and `release` (write), with `fields` |

## Handler context

```ts
type Ctx = {
  connection: Record<string, unknown>; // the chosen connection's values
  connectionId: string;                // "" unless connection.multiple
  handler: string;
  caller: { id: string; username: string; role: string } | null; // null for schedules, startup and hooks
  wmi: Wmi;                            // API 2: WeManageIt's API
  store: Store;                        // the plugin's storage
  secrets: Secrets;                    // the plugin's encrypted secrets
  log(text: string): void;             // a job's Execution log; otherwise the handler's logs
  hookUrl(hook: string): string;       // the public address of a hook for this connection
  alerts: Alerts;                      // host "alerts"
  audit(entry: AuditEntry): Promise<void>;     // host "audit"
  exposureChanged(): Promise<void>;    // host "exposure"
  identity: Identity;                  // host "identity.read" / "identity.roles"
};
```

Host functions travel over the handler's stdin/stdout as JSON lines (one request, one answer), after the call's first
line. They need no network access and work in schedules and hooks.

- **Store**: `get(key)`, `put(key, value, { version? })` (compare-and-set: refused when `version` is stale),
  `delete(key)`, `list(prefix, { limit, after })`. Keys are up to 200 characters; values up to 1 MiB; 64 MiB per plugin.
  Uninstalling deletes the store.
- **Secrets**: `get(name)`, `put(name, value)`, `delete(name)`. Encrypted with Core's vault, never returned to the
  browser.
- **Alerts**: `raise({ key, type, title, message, environmentId? })`, `resolve(key, message)`. `type` must be declared
  in `contributes.alerts`.
- **Audit**: `{ action, target, outcome, actor? }`. The action is prefixed with the plugin's ID. An `actor` is recorded
  as `<plugin>:<actor>` with outcome `external`, for events the service reports.
- **Identity**: `users()` (id, username, role, role source, status, identity-provider subjects and groups),
  `providers()`, and with `identity.roles`, `grant(userId, role, owner)` and `revoke(userId, owner)`. Grants are viewer
  or operator, never administrator; the role source is `plugin:<id>:<owner>`, and a revoke only removes a role the same
  owner granted.

## Blocks

A `view` section's handler returns `{ blocks: Block[] }`. Blocks are data, drawn by Core:

`heading`, `text`, `callout` (tone), `facts`, `table` (columns, rows, row actions), `list` (items with tone and detail),
`steps`, `code`, `badges`, `actions` (buttons), `form`, `group` (titled, collapsible), `tabs`, `link` (to a WeManageIt
page or an address the plugin's egress allows).

An action names a handler, its `args`, optional `fields`, `confirm`, `danger`, and `then`: `refresh` (default) or
`open` (show the returned blocks in a dialog, such as a plan to review). A result `{ download: { name, type, content } }`
is offered as a file.

## Core changes

- `internal/pluginkit`: API 3 manifest types and checks (`contributes.go`).
- `internal/modules/plugins`: host RPC (`host.go`), store and secrets (`store.go`), named connections, jobs, schedules,
  startup, hooks, and adapters that plug contributions into alerts, vulnerabilities, procedures, Resource Sync and
  identity.
- Alerts accept plugin-declared types; procedures accept `plugin:` steps; Resource Sync accepts tables a plugin
  declares; vulnerabilities take ingress evidence and containment from plugins; identity accepts `plugin:` role
  sources.
- Web: the blocks renderer, connection picker, container panels, the identity tab, procedure step choices,
  containment fields and plugin alert types.

## Pangolin

`wemanageit.pangolin` in wemanageit-plugins carries every feature of the former built-in integration. Core's
`internal/modules/pangolin`, its routes, jobs, web pages and tests are removed; `docs/PANGOLIN.md` keeps only running
WeManageIt behind Pangolin. Core's former Pangolin tables are left in the database, not dropped. The plugin's `install`
handler reads them through the `legacy` host function and recreates each connection under its old ID, so Procedure
steps (migrated to `plugin:wemanageit.pangolin:change|recovery` with `<connection>|<id>` targets), alerts, role
sources and mitigations, which Core's migrations rename, keep pointing at them.
