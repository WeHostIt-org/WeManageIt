---
page_title: "wemanageit_flow Resource"
description: "Flow"
---

<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->

# wemanageit_flow

A Flow with its steps. Values of Credentials are never part of a Flow: it refers to them by ID.

## Arguments

| Name | Type | | Description |
|---|---|---|---|
| `name` | String | required | The Flow's name. |
| `description` | String | optional | What it does. |
| `workspace_id` | String | optional, replaces | Its workspace; the default workspace if left out. |
| `kind` | String | optional, default `"graph"` | graph, or openflow for a list of steps. |
| `graph` | JSON string | optional | Nodes and edges of a graph Flow, as Export writes them. |
| `definition` | JSON string | optional | The steps of an openflow Flow. |

## Attributes

- `id`: its ID.
- `version`: its version in WeManageIt, which guards against overwriting someone else's change.

## Import

The import ID is `<id>`:

```sh
terraform import wemanageit_flow.example <id>
```
