# Stack

Stack deploys, pulls, starts, stops or takes down a Stack, or some of its services, and by default waits for it; or reads the Stack's status. Use it to roll out a new version from a Flow, or to check a Stack's health before the next step.

Every operation except `status` is an [infrastructure node](../FLOWS-WMI-NODES.md#approvals-on-every-run) operation: each run asks for an Approval first. `status` asks nothing.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Operation (`operation`) | `deploy`, `pull`, `start`, `stop`, `down` or `status`. Can be an expression. | `status` |
| Stack (`stack`) | The Stack, by name or ID. | none |
| Services (`services`) | Only these services, as a list or names separated by commas. Empty is all. | none |
| Pull images first (`pullFirst`) | With `deploy`: pull the images before deploying. | off |
| Wait until it finishes (`wait`) | Follow the Stack's execution to its end. Off carries on once it is queued. | on |
| Approvers (`approvers`) | The groups who may approve each run. Empty is the workspace admins. | none |
| Wait for approval (seconds) (`approvalTimeout`) | How long the Approval waits, from 60 seconds to 30 days. | `86400` (24 hours) |
| Not whoever started the run (`approverNotStarter`) | The person the run acts as may not approve it. | on |
| Require Recent Sign-In (`requireRecentSignIn`) | The approver must have signed in within the last five minutes, or confirm it's them, before approving. This node changes infrastructure, so the switch is always on and locked. | on (locked) |

The parameters are evaluated for each input item, so one run can change several Stacks.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item per input item, paired with it.

A change gives:

```json
{"job": "<execution ID>", "state": "succeeded", "label": "...", "log": "...", "seconds": 18, "stack": {"id": "...", "name": "web", "environmentId": "..."}, "operation": "deploy"}
```

`status` gives the Stack's state from `GET /api/stacks/status` (`unknown` when it has none), its `services`, and `stack`.

All the node's changes share one Approval, titled for example *Deploy Stack web*, *Pull images and deploy Stack web (api, worker)*, or *Change &lt;n&gt; Stacks*. Each change is audited as `flow.node.stack.<operation>`. The change calendar check uses the Stack and its Server.

## Limits and Errors

- An unknown operation fails the node, naming the item.
- A Stack name that matches none the run's owner can see, or more than one, fails the node before it asks.
- The node fails before asking when the owner may not do the operation, or the change calendar blocks it now.
- A rejected or expired Approval fails the node, and so does an execution that fails while the node waits for it.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Flows](../FLOWS.md)
