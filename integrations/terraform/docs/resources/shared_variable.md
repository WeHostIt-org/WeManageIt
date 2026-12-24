---
page_title: "wemanageit_shared_variable Resource"
description: "Shared Configuration variable"
---

<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->

# wemanageit_shared_variable

A variable of Shared Configuration that stacks can use. Give a secret through secret_value, which never reaches the state.

## Arguments

| Name | Type | | Description |
|---|---|---|---|
| `name` | String | required, replaces | The variable's name. |
| `value` | String | optional | A value anyone who may read the settings can see, or a bao:// reference. |
| `secret_value_wo` | String | optional, write-only | A secret value. Set secret to true with it. |
| `secret_value_wo_version` | Number | optional | Raise it to send `secret_value_wo` again after changing it. |
| `secret` | Bool | optional, default `false` | Never show the value again. |
| `reference` | Bool | optional, default `false` | The value is a bao:// reference. |

## Attributes

- `id`: its ID.
- `version`: its version in WeManageIt, which guards against overwriting someone else's change.

## Import

The import ID is `<name>`:

```sh
terraform import wemanageit_shared_variable.example <name>
```
