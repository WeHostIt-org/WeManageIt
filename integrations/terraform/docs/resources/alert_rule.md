---
page_title: "wemanageit_alert_rule Resource"
description: "Alert rule"
---

<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->

# wemanageit_alert_rule

A rule that evaluates metric or log queries and raises alerts, or records a metric.

## Arguments

| Name | Type | | Description |
|---|---|---|---|
| `title` | String | required | The rule's title. |
| `kind` | String | optional, default `"alert"` | alert or record. |
| `group` | JSON string | required | The evaluation group: name and intervalSeconds. |
| `queries` | JSON string | required | The queries and expressions, each with a refId. |
| `condition` | String | optional | The refId that decides; the last query if left out. |
| `condition_mode` | String | optional | presence raises whenever a series exists. |
| `for` | String | optional, default `"0s"` | How long it must hold before it raises, such as 5m. |
| `keep_firing_for` | String | optional, default `"0s"` | How long it keeps firing after it stops holding, such as 10m. |
| `no_data_state` | String | optional, default `"NoData"` | NoData, Alerting, OK or KeepLast. |
| `exec_error_state` | String | optional, default `"Error"` | Error, Alerting, OK or KeepLast. |
| `labels` | JSON string | optional | Labels of its alerts, which Alerters can match. |
| `annotations` | JSON string | optional | Texts of its alerts, such as summary. |
| `record` | JSON string | optional | For a record rule: metric and from. |
| `mute_windows` | List of strings | optional | IDs of windows in which it stays quiet. |
| `paused` | Bool | optional, default `false` | Stop evaluating it. |

## Attributes

- `id`: its ID.
- `version`: its version in WeManageIt, which guards against overwriting someone else's change.

## Import

The import ID is `<id>`:

```sh
terraform import wemanageit_alert_rule.example <id>
```
