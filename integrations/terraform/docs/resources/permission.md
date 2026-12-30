---
page_title: "wemanageit_permission Resource"
description: "Permission"
---

<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->

# wemanageit_permission

What a person, service account or group may do with one resource, or every resource of a kind. Needs the key of a service account that manages access, which holds the permission itself. Permissions with an expiry are granted in WeManageIt.

## Arguments

| Name | Type | | Description |
|---|---|---|---|
| `principal` | String | required, replaces | Who gets it: user:<ID> or group:<ID>. |
| `kind` | String | required, replaces | The kind of resource, such as server or stack. |
| `target` | String | required, replaces | The resource's ID, * for every one, or re: and a regular expression for its name or ID. |
| `level` | String | required, replaces | How much it allows. |
| `specific` | List of strings | optional, replaces | Specific permissions the kind supports, such as logs or terminal. |
| `note` | String | optional, replaces | Why it is given. |

## Attributes

- `id`: its ID.
- `version`: its version in WeManageIt, which guards against overwriting someone else's change.

## Import

The import ID is `<id>`:

```sh
terraform import wemanageit_permission.example <id>
```
