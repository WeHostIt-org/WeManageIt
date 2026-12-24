---
page_title: "wemanageit_tenant Resource"
description: "Tenant"
---

<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->

# wemanageit_tenant

A tenant's record. Destroying it only forgets it here: suspending, archiving and deleting a tenant and its data are done in WeManageIt.

## Arguments

| Name | Type | | Description |
|---|---|---|---|
| `slug` | String | required, replaces | Its short name, which never changes. |
| `name` | String | required | Its name. |
| `owner_contact` | String | optional | Whom to reach. |
| `external_ref` | String | optional | Its ID in another system. |

## Attributes

- `id`: its ID.
- `version`: its version in WeManageIt, which guards against overwriting someone else's change.

## Import

The import ID is `<id>`:

```sh
terraform import wemanageit_tenant.example <id>
```
