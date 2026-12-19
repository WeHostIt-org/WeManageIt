# Run Procedure

Run Procedure runs a Procedure, by default waiting for it to finish, after an Approval. Use it to run a saved maintenance or deployment Procedure as one step of a Flow.

Run Procedure is an [infrastructure node](../FLOWS-WMI-NODES.md#approvals-on-every-run): every run asks for an Approval first.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Procedure (`procedure`) | The Procedure, by name or ID. Can be an expression. | none |
| Wait until it finishes (`wait`) | Follow the Procedure's execution to its end. Off carries on once it is queued. | on |
| Approvers (`approvers`) | The groups who may approve each run, as a list or names separated by commas. Empty is the workspace admins. | none |
| Wait for approval (seconds) (`approvalTimeout`) | How long the Approval waits, from 60 seconds to 30 days. | `86400` (24 hours) |
| Not whoever started the run (`approverNotStarter`) | The person the run acts as may not approve it. | on |
| Require Recent Sign-In (`requireRecentSignIn`) | The approver must have signed in within the last five minutes, or confirm it's them, before approving. This node changes infrastructure, so the switch is always on and locked. | on (locked) |

**Procedure** and **Wait until it finishes** are evaluated for each input item, so one run can start a Procedure per item.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item per input item, paired with it:

```json
{"job": "<execution ID>", "kind": "...", "state": "succeeded", "label": "...", "log": "...", "seconds": 42, "procedure": {"id": "...", "name": "patch-hosts"}}
```

`log` is the last 4,000 bytes of the execution's output. Without waiting, the item has only `job`, `state` and `label`, as they were when the Procedure was queued, and `procedure`.

All the node's items share one Approval, titled *Run Procedure &lt;name&gt;*, or *Run &lt;n&gt; Procedures*. Each run is audited as `flow.node.procedure.run`. A resumed run follows a Procedure it already started rather than starting it again.

## Limits and Errors

- A name that matches no Procedure the run's owner can see fails the node with *no Procedure &lt;name&gt;, or you may not see it*; a name that matches more than one asks for the ID.
- The node fails before asking when the owner may not run the Procedure, or the change calendar blocks it now.
- A rejected or expired Approval fails the node, and so does a Procedure that fails while the node waits for it.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Flows](../FLOWS.md)
