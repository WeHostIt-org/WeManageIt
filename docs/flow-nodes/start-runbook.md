# Start Runbook

Start Runbook starts a Runbook run for people to work through, optionally on a Server or Stack and for an incident. Use it to hand a Flow's finding to the people who follow the Runbook, such as starting the disk-full Runbook when an alert opens.

The Runbook run's steps keep their own Approvals and gates; the node itself asks for no Approval and does not wait for the run.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Runbook (`runbook`) | The Runbook to start. | none |
| Run title (`title`) | The run's title. | none |
| Runs on (`subjectKind`) | Nothing, `environment` (a Server) or `stack`. | none |
| Server or Stack (`subject`) | With **Runs on**: the Server or Stack, by name or ID. | none |
| Incident (`incident`) | The incident the run is for, by ID or `INC-142`. | none |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`, one item per input item:

```json
{"run": {"number": 17, "...": "..."}, "link": "#runbook-run/17"}
```

`run` is the Runbook run as the API returns it, and `link` its address in the app. The node runs once per input item by default.

## Limits and Errors

- **Runbook** is required, and **Server or Stack** is required when **Runs on** is set.
- A Server or Stack name that matches none the run's owner can see, or more than one, fails the node.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Runbooks](../RUNBOOKS.md)
