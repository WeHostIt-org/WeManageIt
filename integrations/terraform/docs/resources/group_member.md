---
page_title: "wemanageit_group_member Resource"
description: "Group member"
---

<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->

# wemanageit_group_member

One person or service account in a group. Needs the key of a service account that manages access, which holds everything the group gives.

## Arguments

| Name | Type | | Description |
|---|---|---|---|
| `group_id` | String | required, replaces | The group's ID. |
| `user_id` | String | required, replaces | The account's ID. |

## Attributes

- `id`: its ID.
- `version`: its version in WeManageIt, which guards against overwriting someone else's change.

## Import

The import ID is `<group_id>/<user_id>`:

```sh
terraform import wemanageit_group_member.example <group_id>/<user_id>
```
