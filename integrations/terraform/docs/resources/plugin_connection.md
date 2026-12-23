---
page_title: "wemanageit_plugin_connection Resource"
description: "Plugin connection"
---

<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->

# wemanageit_plugin_connection

The settings of an installed plugin. Every value is write-only. Destroying it only forgets it here: the plugin keeps its settings until it is removed.

## Arguments

| Name | Type | | Description |
|---|---|---|---|
| `plugin_id` | String | required, replaces | The installed plugin's ID. |
| `values_wo` | JSON string | required, write-only | The plugin's fields by ID, each a string. |
| `values_wo_version` | Number | optional | Raise it to send `values_wo` again after changing it. |

## Attributes

- `id`: its ID.
- `version`: its version in WeManageIt, which guards against overwriting someone else's change.

## Import

The import ID is `<plugin_id>`:

```sh
terraform import wemanageit_plugin_connection.example <plugin_id>
```
