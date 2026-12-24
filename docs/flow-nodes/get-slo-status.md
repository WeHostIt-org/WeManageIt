# Get SLO Status

Get SLO Status reads how much error budget a Service Level Objective has left and sends each item on by the answer. Use it to hold a risky deployment while a service's budget is nearly spent.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| SLO (`slo`) | The SLO's ID or exact name. Required. | none |
| Budget Needed (`minimum`) | The percentage of the error budget that must be left, 0 to 100. | `0` |

## Input and Output

- **Inputs:** `main`.
- **Outputs:**
  - `enough`: more than **Budget Needed** is left.
  - `low`: that much or less is left.
  - `unknown`: nothing has been measured yet, or you may not read everything the SLO measures.

Each item goes out once, with `slo` added:

| Field | What It Holds |
|---|---|
| `slo.id`, `slo.name`, `slo.service` | Which SLO, and the service it is about. |
| `slo.state` | `healthy`, `low`, `exhausted` or `unknown`. |
| `slo.target`, `slo.achieved` | Ratios, such as `0.999`. |
| `slo.budgetRemaining` | The share of the budget left: `1` is all of it, below `0` is overspent. |
| `slo.remainingMinutes` | The budget left in minutes. |
| `slo.burnRate1h`, `slo.exhaustsAt` | How fast it burns, and when it is spent at this rate. |

The node runs once per input item by default.

## Example

To stop a deployment when a tenth of the budget or less is left, set **Budget Needed** to `10`, connect `enough` to the Stack node, and connect `low` and `unknown` to an Approval.

## Limits and Errors

- The node reads the SLO as the person or identity the Flow runs as. One that they cannot read is not found.
- An SLO name that several SLOs share is refused; use the ID.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Observability](../OBSERVABILITY.md)
