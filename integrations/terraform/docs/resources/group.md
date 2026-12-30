---
page_title: "wemanageit_group Resource"
description: "Group"
---

<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->

# wemanageit_group

A group of people and service accounts. Needs the key of a service account that manages access. Groups that grant administrator are changed in WeManageIt only, and so are the members a sign-in provider or SCIM adds.

## Arguments

| Name | Type | | Description |
|---|---|---|---|
| `name` | String | required | Its name, unique in WeManageIt. |
| `description` | String | optional | What it is for. |
| `role` | String | optional | Raises its members to at least this role, up to the role of the key's service account. Left out, it grants no role. |
| `managers` | List of strings | optional | The IDs of accounts that may change its members, up to 20. |

## Attributes

- `id`: its ID.
- `version`: its version in WeManageIt, which guards against overwriting someone else's change.

## Import

The import ID is `<id>`:

```sh
terraform import wemanageit_group.example <id>
```
