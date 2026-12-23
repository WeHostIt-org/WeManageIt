---
page_title: "wemanageit_tenant_quota Resource"
description: "Tenant quota"
---

<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->

# wemanageit_tenant_quota

A tenant's plan and its own limits. Destroying it removes both, so the tenant falls back to the defaults.

## Arguments

| Name | Type | | Description |
|---|---|---|---|
| `tenant_id` | String | required, replaces | The tenant's ID. |
| `plan_id` | Number | optional | The ID of its plan. |
| `overrides` | JSON string | optional | Limits that differ from the plan: for each kind, such as servers, a soft (warning) and a hard limit. |

## Attributes

- `id`: its ID.
- `version`: its version in WeManageIt, which guards against overwriting someone else's change.

## Import

The import ID is `<tenant_id>`:

```sh
terraform import wemanageit_tenant_quota.example <tenant_id>
```
