---
page_title: "wemanageit_section_policy Resource"
description: "Section settings"
---

<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->

# wemanageit_section_policy

Which sections the instance, a group or a person sees. It manages only the sections it names; destroying it leaves those to each person's choice.

## Arguments

| Name | Type | | Description |
|---|---|---|---|
| `scope` | String | required, replaces | instance, group or user. |
| `scope_id` | String | optional, replaces | The group's or person's ID. |
| `modes` | JSON string | required | Section keys with shown, hidden or choice. |

## Attributes

- `id`: its ID.
- `version`: its version in WeManageIt, which guards against overwriting someone else's change.

## Import

The import ID is `instance` or `group/<group ID>`:

```sh
terraform import wemanageit_section_policy.example instance
```
