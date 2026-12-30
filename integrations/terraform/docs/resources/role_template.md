---
page_title: "wemanageit_role_template Resource"
description: "Role template"
---

<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->

# wemanageit_role_template

Rights and permissions given together. Needs the key of a service account that manages access, which holds all of them itself. Built-in templates, and those with identity administration or the authentication policy, are not changed from here.

## Arguments

| Name | Type | | Description |
|---|---|---|---|
| `name` | String | required | Its name, unique in WeManageIt. |
| `description` | String | optional | What it is for. |
| `rights` | List of strings | optional | Rights from the catalog, such as backup.operate. |
| `permissions` | JSON string | optional | Up to 50 permissions, each with kind, target, level and specific. |

## Attributes

- `id`: its ID.
- `version`: its version in WeManageIt, which guards against overwriting someone else's change.

## Import

The import ID is `<id>`:

```sh
terraform import wemanageit_role_template.example <id>
```
