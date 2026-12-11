# Data sources from plugins (design note)

Status: evaluated in O17, not built. This note answers the last O17 item: a way for others to add data sources without changing Core.

## Why not catalog plugins

Grafana's catalog data source plugins ship a frontend bundle that runs inside the signed-in app, and often a backend binary. Running either would hand third-party code the session of whoever opens a dashboard, or a process on Core. Both are skipped by design, as for panel plugins (see the matrix in [observability-workspace.md](observability-workspace.md)).

## What already exists

- **Plugins** ([PLUGINS.md](../PLUGINS.md)) run small TypeScript handlers in a sandbox. A handler reaches only the hosts its manifest declares, through Core's outbound guard, with credentials WeManageIt holds (`connection.auth`) and never sees in plain text.
- **Plugin credentials for data sources** (plugin API 6): a built-in data source kind can already borrow a plugin connection's credential at query time (Zabbix, AWS).
- **The data source interface** (`internal/telemetry/sources`): `Query`, `Metadata` and `Health`, returning data frames. Every built-in kind implements it, so a plugin kind only needs an adapter.

## Proposal

A plugin declares data source kinds in its manifest:

```json
"datasources": [{
  "id": "acme-metrics",
  "name": "Acme Metrics",
  "capabilities": ["metrics", "tables"],
  "queryLanguage": "json",
  "settings": [{ "name": "region", "label": "Region", "type": "select", "options": ["eu", "us"] }],
  "handlers": { "query": "dsQuery", "metadata": "dsMetadata", "health": "dsHealth" }
}]
```

- Core registers a kind `plugin:<plugin>:<id>` whose `Query`, `Metadata` and `Health` call the named handlers in the existing sandbox, with the request (time range, step, targets with variables already interpolated, the source's settings) and a deadline. Handlers return frames as JSON; Core checks their shape and limits (series, rows, bytes) before the panel sees them.
- Credentials stay in the plugin connection; handlers call out with `connection.auth` as they do today. The data source never stores secrets of its own.
- Permissions are unchanged: the data source's access list and workspace decide who may query it, in Core, before a handler runs. A handler never learns who is asking beyond what the request carries.
- The query editor is the JSON editor, seeded from an example target in the manifest. A visual editor would need plugin UI in the app, which stays out of scope.
- Grafana import maps a Grafana plugin ID to a plugin kind when the manifest names it (`"grafanaPluginIds": ["acme-datasource"]`).
- Alerting works when the manifest says `alerting`; alert evaluation runs the same handler without a viewer.

## Costs and limits

- Sandbox start-up per query: handlers already run warm per plugin; measure p95 before turning the feature on for dashboards with many panels.
- Frames from a handler are bounded like external sources (2000 series, 50 000 rows, the response size limit).
- Live streaming and logs volume are out of scope for plugin kinds.

## Decision

Build this as its own phase after O17, behind a plugin API version bump (API 8), once a real plugin needs it. Until then new sources are added in Core behind the same interface, as O17 did.
