---
page_title: "wemanageit_alerter Resource"
description: "Alerter"
---

<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->

# wemanageit_alerter

Where alerts are sent. The destination can hold secrets, so it is write-only.

## Arguments

| Name | Type | | Description |
|---|---|---|---|
| `name` | String | required | A unique name. |
| `kind` | String | required | Such as slack, discord, email, ntfy or webhook. |
| `destination_wo` | JSON string | required, write-only | The kind's settings, such as url. |
| `destination_wo_version` | Number | optional | Raise it to send `destination_wo` again after changing it. |
| `enabled` | Bool | optional, default `true` | Whether it sends. |
| `min_level` | String | optional, default `"warning"` | The lowest level it sends. |
| `types` | List of strings | optional | Alert types it sends; all if left out. |
| `allow` | JSON string | optional | Only alerts about these: objects with kind and id. |
| `block` | JSON string | optional | No alerts about these. |
| `send_resolved` | Bool | optional, default `true` | Also tell when an alert is over. |
| `uptime_default` | Bool | optional, default `false` | Tick it on new uptime monitors. |
| `ai_digests` | Bool | optional, default `false` | Let people send their AI digests through it. |
| `technical_details` | Bool | optional | Put errors, addresses, server names and links into uptime messages. Left out, chat channels get plain messages that customers can read. |

## Attributes

- `id`: its ID.
- `version`: its version in WeManageIt, which guards against overwriting someone else's change.

## Import

The import ID is `<id>`:

```sh
terraform import wemanageit_alerter.example <id>
```
