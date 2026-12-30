---
page_title: "wemanageit_role_assignment Resource"
description: "Role assignment"
---

<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->

# wemanageit_role_assignment

A role template given to a person, service account or group. Needs the key of a service account that manages access, which holds everything the template gives. Assignments with an expiry are made in WeManageIt.

## Arguments

| Name | Type | | Description |
|---|---|---|---|
| `role_id` | String | required, replaces | The role template's ID. |
| `principal` | String | required, replaces | Who gets it: user:<ID> or group:<ID>. |

## Attributes

- `id`: its ID.
- `version`: its version in WeManageIt, which guards against overwriting someone else's change.

## Import

The import ID is `<role_id>/<principal>`:

```sh
terraform import wemanageit_role_assignment.example <role_id>/<principal>
```
