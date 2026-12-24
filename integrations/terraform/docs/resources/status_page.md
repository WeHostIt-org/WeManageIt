---
page_title: "wemanageit_status_page Resource"
description: "Status page"
---

<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->

# wemanageit_status_page

A status page with its groups of monitors.

## Arguments

| Name | Type | | Description |
|---|---|---|---|
| `slug` | String | required | Its address below /status/. |
| `title` | String | required | The title visitors see. |
| `name` | String | optional | Its name inside WeManageIt; the title if left out. |
| `description` | String | optional | A text below the title. |
| `footer` | String | optional | A text at the bottom. |
| `theme` | String | optional | auto, light or dark. |
| `published` | Bool | optional, default `false` | Show it to visitors. |
| `options` | JSON string | optional | What it shows, as the API names it. |
| `css` | String | optional | Extra CSS. |
| `groups` | JSON string | optional | Groups with name and monitors, each with a monitorId. |

## Attributes

- `id`: its ID.
- `version`: its version in WeManageIt, which guards against overwriting someone else's change.

## Import

The import ID is `<id>`:

```sh
terraform import wemanageit_status_page.example <id>
```
