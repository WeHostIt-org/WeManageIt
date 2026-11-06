# Query Observe

Query Observe runs a PromQL metrics query or a LogQL logs query on Observe, over a time range, and gives one item per series or log line. Use it to check a metric before a change, or to gather the log lines around an incident.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Source (`source`) | `metrics` (PromQL) or `logs` (LogQL). | `metrics` |
| Query (`query`) | The query, such as `rate(http_requests_total{job="web"}[5m])`. | none |
| From (`from`) | The start of the range, such as `now-1h` or a time. | `now-1h` |
| To (`to`) | The end of the range. | `now` |
| Latest value only (`instant`) | With `metrics`: one value per series, not a range. | off |
| Limit (`limit`) | The most series or log lines, up to 5,000. | `1000` |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`.

With `metrics`, one item per series:

```json
{"name": "...", "labels": {"job": "web"}, "points": [{"time": 1762430400000, "value": 0.42}], "value": 0.42}
```

`value` is the series' last value. With `logs`, one item per log line, with the line's fields. The node runs once per input item by default.

## Limits and Errors

- **Query** is required, and **Source** is `metrics` or `logs`.
- An error from the query fails the node with Observe's message.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Observability](../OBSERVABILITY.md)
