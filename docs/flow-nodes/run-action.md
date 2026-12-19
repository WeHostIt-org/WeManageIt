# Run Action

Run Action runs an Action of the workspace with inputs, as an execution of its own, and turns what the Action returns into items. Use it to reuse an Action you already have, such as a script that provisions a user or calls an internal tool.

An Action that makes changes asks for an Approval on every run, as the other [infrastructure nodes](../FLOWS-WMI-NODES.md#approvals-on-every-run) do. Actions make changes unless the change calendar's Action settings mark them otherwise.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Action (`action`) | The Action to run. | none |
| Inputs (`inputs`) | The Action's inputs, by name. Values can be expressions. | none |
| Approvers (`approvers`) | The groups who may approve each run, as a list or names separated by commas. Empty is the workspace admins. | none |
| Wait for approval (seconds) (`approvalTimeout`) | How long the Approval waits, from 60 seconds to 30 days. | `86400` (24 hours) |
| Not whoever started the run (`approverNotStarter`) | The person the run acts as may not approve it. | on |
| Require Recent Sign-In (`requireRecentSignIn`) | The approver must have signed in within the last five minutes, or confirm it's them, before approving. This node changes infrastructure, so the switch is always on and locked. | on (locked) |

The Approval settings apply only to an Action that makes changes.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: what the Action returns. An object becomes one item, a list of objects one item per entry, and anything else one item `{"result": <value>}`.

By default the node runs once, with **Inputs** evaluated for the first input item. Set the node to run once per item to run the Action for each item; the items then share one Approval.

The run's owner needs run access to the Action ([Who a Run Acts As](../FLOWS.md#who-a-run-acts-as)). A run of an Action that makes changes is audited as `flow.node.action.run`, with the approver.

## Limits and Errors

- **Action** is required, and input names must be valid input names.
- A rejected or expired Approval fails the node, as [Wait for Approval](approval.md#limits-and-errors) does.
- A failed Action execution fails the node with its error.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Flows](../FLOWS.md)
