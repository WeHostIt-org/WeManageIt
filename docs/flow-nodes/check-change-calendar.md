# Check Change Calendar

Check Change Calendar asks the change calendar whether a change to some Servers and Stacks may run now, and sends the item to its **allowed** or **blocked** output with the decision. Use it before a change of your own, such as a Code node or HTTP Request, to wait for or skip a freeze.

The infrastructure nodes check the change calendar themselves, so they need no Check Change Calendar in front of them.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Change (`kind`) | `compose.deploy`, `compose.pull`, `procedure.run`, `action.run` or `server.command`. | `compose.deploy` |
| Servers (`servers`) | The Servers the change touches, by ID. | none |
| Stacks (`stacks`) | The Stacks the change touches, by ID. | none |
| Describe the change (`label`) | What the change calendar records as the change. | none |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `allowed` and `blocked`. The input item goes to one of them, with a `change` field holding the change calendar's decision, such as `{"outcome": "allow", ...}`.

An outcome of `allow` or `warn` goes to **allowed**; anything else, such as `block`, `defer` or `approval`, goes to **blocked**. `server.command` is checked as an automation. The node runs once per input item by default.

## Limits and Errors

- **Change** is required.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Change Calendar](../CHANGE-CALENDAR.md)
