# Get Readiness

Get Readiness reads a service's [readiness scorecard](../READINESS.md) and sends each item on by the answer. Use it to ask for an approval before a deployment of a service that is not ready for production.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Service (`service`) | The ID or exact name of the service in the inventory. Required. | none |
| Score Needed (`minimum`) | The score it must have, 0 to 100. | `0` |
| Level Needed (`level`) | The name of the level it must have reached. Empty asks for none. | none |

## Input and Output

- **Inputs:** `main`.
- **Outputs:**
  - `ready`: the service has the score and the level.
  - `notReady`: it misses one of them.
  - `unknown`: the service has not been evaluated yet, or no check applies to it.

Each item goes out once, with `readiness` added:

| Field | What It Holds |
|---|---|
| `readiness.id`, `readiness.name` | Which service. |
| `readiness.team`, `readiness.tier` | Its owner team, and its tier (`0` when it has none). |
| `readiness.score`, `readiness.level` | The score, and the level's name (`null` when it has none). |
| `readiness.missing` | The checks it does not meet, each with `key`, `name` and `state` (`fail` or `unknown`). |
| `readiness.belowRules` | The names of the readiness rules it falls short of. |
| `readiness.collectedAt` | When it was evaluated. |

The node runs once per input item by default.

## Example

To ask before deploying a service below your second level, set **Level Needed** to that level's name, connect `ready` to the Stack node, and connect `notReady` and `unknown` to an Approval.

## Limits and Errors

- The node reads the scorecard as the person or identity the Flow runs as. A service that they cannot see is not found.
- A name that several services share is refused; use the ID.
- A level name that does not exist is an error, so a renamed level does not pass unnoticed.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Readiness](../READINESS.md)
