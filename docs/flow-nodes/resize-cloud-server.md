# Resize Cloud Server

Resize Cloud Server gives a server WeManageIt created another size, as **Resize Server** on the Cloud page does. The server is down meanwhile.

Resize Cloud Server is an [infrastructure node](../FLOWS-WMI-NODES.md#approvals-on-every-run): every run asks for an Approval first. Its Approval is fixed, whatever the Flow says: only an administrator who did not start the run approves, with a recent sign-in, because it stands in for the sign-in Cloud asks a person for. It also stands in for Cloud's own approval, unless Cloud's settings name approver groups: those are then asked too.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Cloud Server (`server`) | Its name or ID on the Cloud page. | none |
| New Size (`type`) | Such as `cx32`. [Get Cloud Prices](get-cloud-prices.md) lists the sizes. | none |
| Stop It First and Start It Again (`restart`) | Stops the server, resizes it and starts it, in one Approval. Off needs the server stopped already, and leaves it stopped. | on |
| Wait until it finishes (`wait`) | Follow the last step to its end; the steps before it are always followed. | on |
| Wait for approval (seconds) (`approvalTimeout`) | How long the Approval waits, from 60 seconds to 30 days. There is no Approvers or Not whoever started the run setting: see above. | `86400` (24 hours) |
| Require Recent Sign-In (`requireRecentSignIn`) | Always on and locked: the approver signs in again before approving. | on, locked |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item per input item, `{"operation": {…}, "server": {"id": "…", "name": "node-1"}}` with the last step.

Before asking, the node has Cloud check the change without making it. The Approval shows what Cloud answered, with the price. Once approved, Cloud checks everything again and refuses if what it would do, or its price, is no longer what was approved: run the Flow again for a new Approval.

## Limits and Errors

- The disk keeps its size, so the server can be resized back.
- The rails are checked with the new price in place of the old. A pool's servers are never resized: change the pool.
- If the resize fails after the stop, the node fails and **the server stays stopped**. Start it on the Cloud page once you have looked at why.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Cloud](../CLOUD.md)
