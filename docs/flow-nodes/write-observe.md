# Write to Observe

Write to Observe stores a metric sample or a log line in Observe, written with the run's own identity. Use it to record what a Flow did (how long a backup took, how many records it moved) so you can chart it and alert on it beside your other data.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Write (`kind`) | `metric` (one sample) or `log` (one log line). | `metric` |
| Server (`environment`) | The Server's ID. The data is labelled with this Server. The run must have write access to it. Empty writes instance-level data, which needs an administrator. | none |
| Metric name (`name`) | With `metric`: a valid metric name, such as `backup_duration_seconds`. | none |
| Value (`value`) | With `metric`: the number. | none |
| Counter (`counter`) | With `metric`: store it as a counter instead of a gauge. | off |
| Log line (`body`) | With `log`: the text. | none |
| Level (`level`) | With `log`: `debug`, `info`, `warn` or `error`; `auto` finds it in the line. | `auto` |
| Labels (`labels`) | Label names and values, such as `{"job": "nightly"}`. | none |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`.

Each input item passes through with `observe.accepted` added (1 when the value was stored). The node runs once per input item, so a list of items writes one value each.

## Limits and Errors

- The data is always labelled with the Server you chose and `wmi_source="automation"`. The labels `wmi_environment`, `wmi_tenant`, `wmi_source` and `wmi_agent` cannot be set, and a value that names one is refused.
- Without write access to the Server the node fails with Observe's message. Instance-level data needs an administrator.
- Actions and Procedures write the same way with `wmi.writeTelemetry({ environmentId, metrics, logs })`: up to 1,000 metrics and 1,000 log lines per call. See [Observability](../OBSERVABILITY.md#write-from-automation).

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Observability](../OBSERVABILITY.md)
