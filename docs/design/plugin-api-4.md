# Plugin API 4: large integrations

> **Status:** Built (v1.15.0, merged in !97). User docs: [Large integrations (API 4)](../PLUGINS.md#large-integrations-api-4).

Status: implemented. The reference is [PLUGINS.md](../PLUGINS.md#large-integrations-api-4); this records the design.

Plugin API 3 ([design](plugin-api-3.md)) lets a plugin extend Core: storage, schedules, hooks, host functions, several
connections and contributions. API 4 adds what an integration with a whole business system needs, such as the planned
WHMCS plugin for clients, services, orders, invoices, domains and tickets. It builds on API 3 and changes nothing for
plugins written for API 1 to 3. Core's `API` is 4; Cores implementing API 3 or older leave API 4 catalog entries out.

## What API 3 already covered

| Need | API 3 |
| --- | --- |
| Several WHMCS or mailcow instances | `connection.multiple`, a connection picker, `ctx.connectionId` |
| A record opened in a dialog | `view` blocks and actions with `then: "open"` |
| Polling and inbound requests | `schedules` and `hooks` (the plugin authenticates callers) |
| Alerts | `contributes.alerts` with `ctx.alerts` |
| A private CA | `certificate` connection fields |
| Text downloads | `{ download: { name, type, content } }` |

API 4 adds what those leave out:
- declarative charts and row details;
- events Core authenticates, records and acts on;
- Flow steps;
- binary files;
- self-signed certificates;
- the `billing` and `support` categories.

## Manifest additions (`"api": 4`)

| Field | Does |
| --- | --- |
| section `chart` | `chart` (`line` over time, `bar` per category), `x`, one or two `series`, `unit`; rows from a read handler. A `chart` block takes `rows`. |
| table `detail` | `title`, `bind` (input to row key) and 1–10 `sections`, opened for one row in a dialog. No nested details. |
| `events` | `[{ id, label, fields?, alert? }]`: what the service reports. `alert.level` raises an alert per event. |
| `sources` | `[{ id, label?, poll + every }]` or `[{ id, label?, webhook: { handler, verify, header? } }]`. |
| `contributes.flowSteps` | `[{ id, label, description?, handler, inputs, outputs }]`: read or write handlers as Flow steps. |
| field type `fingerprint` | A certificate's SHA-256 fingerprint, for egress `"{url} pin {field}"`. |
| egress `pin` | `"{url} pin {fp}"`, optionally `" via {server}"` after it: Core makes the requests, trusting only that certificate. |
| table actions on read handlers | For downloads that change nothing. |
| categories | `billing`, `support`. |

Runtime additions that need no manifest field:
- `{ file: { name, type, bytes | base64 | text } }` results;
- `then: "replace"` for block actions and forms;
- `ctx.webhookUrl(source)`.

## Decisions

- **Core verifies webhooks.** API 3 hooks start a Deno process for every public request before anything is checked. A
  webhook source has a secret Core generates, seals and checks (HMAC-SHA256 of the body, a header token or `?token=`) in
  constant time before a handler runs. The secret is shown once to the administrator and never reaches a handler.
  Without a secret the address answers 404.
- **Events are recorded once.** Events carry an optional `id`; a unique index on plugin, connection and `id` makes
  polling idempotent. Core raises or resolves the event's alert (key: type, connection, `key`), fires plugin triggers,
  and writes `plugin.event` to Activity. Rejected webhook requests are counted and audited at most once a minute per
  source.
- **Triggers start Flows.** The triggers module gains the push kind `plugin` (`config.plugin`, `config.event`,
  optional `config.connection`). Runs act as the trigger's saved owner, as for every trigger, so the plugin cannot
  choose who it acts as.
- **Flow steps run in the coordinator.** A plugin step is a new OpenFlow type, `plugin` (`path: plugin:<id>:<step>`,
  `x-wmi-connection`). It runs synchronously as the run's actor, who must be an active administrator. Inputs are checked
  and coerced against the declared fields before the call; outputs are checked after. Job handlers are not Flow steps:
  their result is not returned to Core. A refused input never reaches the plugin and is not audited; every call that
  does is audited as `plugin.call` with the run and step.
- **Files are checked by Core.** They are at most 5 MiB, the name keeps only its base, and active types (HTML, SVG,
  XML, JavaScript) become `application/octet-stream`. The browser saves them. Every call returning a file is audited,
  reads included.
- **Details reuse sections.** A detail is the same section renderer with bound values in a context. Forms and writes
  in a detail refresh its sections.
- **Pinning goes through Core.** Deno (rustls) rejects a self-signed leaf as its own trust anchor
  (`CaUsedAsEndEntity`), and has no pinning. The wrapper already sends relayed hosts to Core, so a pinned host is
  relayed to Core itself, which checks the leaf's SHA-256 and sends the request without following redirects. Deno is
  not granted the host. One egress entry per host; pin and via cannot both be set on a connection.
- **No warm workers.** A long-lived Deno would carry module state between calls and callers. Its permissions, and the
  per-call token, are fixed when the process starts. Instead each bundle is extracted once, by content hash, so Deno's
  emit cache hits and stops growing per call. Measured on Windows, a call stays at about 0.25 s either way: process
  start-up dominates.

## Security review

| Capability | Who can turn it on | Review | Audit |
| --- | --- | --- | --- |
| Polling source | The manifest | "checks for events every …" | `plugin.event` per new event |
| Webhook source | The manifest, and an administrator making its secret (step-up) | "accepts webhooks …, which WeManageIt verifies (…)" | `plugin.webhook.secret`, `plugin.event`, `plugin.webhook.rejected` |
| Alerts from events | The manifest | "raises alerts: …" | `plugin.event` outcome |
| Triggers from events | An administrator saving a trigger | "its N events can start the Flows and Actions you connect to them" | `trigger.save`, `plugin.event` outcome |
| Flow steps | An administrator saving a Flow | "Flows may run these steps, as whoever runs the Flow" | `plugin.call` per call |
| Files | Any handler | — | `plugin.call` with the file |
| Pinned host | The manifest and the connection | "trusting only the certificate whose fingerprint is set as …" | as other calls |

Egress allow-listing is unchanged: pinned hosts are still only those the manifest declares. Secrets still never reach
the browser. Plugin tokens and declared WeManageIt operations are unchanged.

## Not included

- Alert channels from plugins.
- Job handlers as Flow steps.
- A warm worker pool.

## Example

`web/tests/fixtures/plugin-api4` ("Fixture Desk", category `billing`) uses every feature. It keeps its data in
`ctx.store`, so `internal/modules/plugins` `TestAPI4`, `web/tests/plugins-api4.mjs` and previews need no service.
