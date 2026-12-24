---
page_title: "wemanageit_monitor Resource"
description: "Uptime monitor"
---

<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->

# wemanageit_monitor

An uptime monitor of any type, journeys included. Put passwords, tokens, headers and bodies in secret_spec, never in spec.

## Arguments

| Name | Type | | Description |
|---|---|---|---|
| `name` | String | required | The monitor's name. |
| `type` | String | required | Such as http, port, ping, dns, journey or group. |
| `spec` | JSON string | optional | The type's settings, such as url. |
| `secret_spec_wo` | JSON string | optional, write-only | Settings merged into spec that are secret, such as headers or auth. |
| `secret_spec_wo_version` | Number | optional | Raise it to send `secret_spec_wo` again after changing it. |
| `description` | String | optional | A note. |
| `interval_seconds` | Number | optional, default `60` | Seconds between checks. |
| `retry_interval_seconds` | Number | optional, default `60` | Seconds between retries. |
| `max_retries` | Number | optional, default `1` | Failures in a row before it is down. |
| `resend_every` | Number | optional, default `0` | Remind after this many failed checks; 0 notifies once. |
| `active` | Bool | optional, default `true` | false pauses it. |
| `parent_id` | String | optional | The group it belongs to. |
| `proxy_id` | String | optional | The proxy it uses. |
| `alerters` | List of strings | optional | IDs of the Alerters it tells. |
| `tags` | JSON string | optional | Its tags: objects with id and value. |
| `resource` | JSON string | optional | For types that watch something WeManageIt runs: kind and id. |
| `vantage` | JSON string | optional | Where it is checked from: where, agents, any, tag and quorum. |
| `cert_expiry` | Bool | optional, default `true` | Warn before its certificate expires. |
| `domain_expiry` | Bool | optional, default `false` | Warn before its domain expires. |

## Attributes

- `id`: its ID.
- `version`: its version in WeManageIt, which guards against overwriting someone else's change.

## Import

The import ID is `<id>`:

```sh
terraform import wemanageit_monitor.example <id>
```
