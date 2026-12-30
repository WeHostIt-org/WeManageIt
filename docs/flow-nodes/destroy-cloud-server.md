# Destroy Cloud Server

Destroy Cloud Server destroys a server WeManageIt created at a provider, as **Destroy Server** on the Cloud page does. This cannot be undone.

Destroy Cloud Server is an [infrastructure node](../FLOWS-WMI-NODES.md#approvals-on-every-run): every run asks for an Approval first. Its Approval is fixed, whatever the Flow says: only an administrator who did not start the run approves, with a recent sign-in, because it stands in for the sign-in Cloud asks a person for. It also stands in for Cloud's own approval, unless Cloud's settings name approver groups: those are then asked too.

The person the run acts as needs the **Destroy Cloud Servers** right, which administrators do not hold by default.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Cloud Server (`server`) | Its name or ID on the Cloud page. | none |
| Take a Last Snapshot (`snapshot`) | Nothing is destroyed until the snapshot is finished. Its price must be within the cap in Cloud settings. | off |
| Wait until it finishes (`wait`) | Follow the change to its end. | on |
| Wait for approval (seconds) (`approvalTimeout`) | How long the Approval waits, from 60 seconds to 30 days. There is no Approvers or Not whoever started the run setting: see above. | `86400` (24 hours) |
| Require Recent Sign-In (`requireRecentSignIn`) | Always on and locked: the approver signs in again before approving. | on, locked |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item per input item, `{"operation": {…}, "server": {"id": "…", "name": "node-1"}}`.

Before asking, the node has Cloud check the change without making it. The Approval shows what Cloud answered, with the price. Once approved, Cloud checks everything again and refuses if what it would do, or its price, is no longer what was approved: run the Flow again for a new Approval.

## Limits and Errors

- Only a server WeManageIt created, whose tags at the provider prove it, on a connection that allows destroying. Never one it found in the account, a protected one, or one with data volumes ([Destroying a server](../CLOUD.md#destroying-a-server)).
- The server is chosen when the node first looks. If its name later belongs to another server, that one is not touched.
- When the server has a Flow of its own, that Flow is told first, and a run of it that fails keeps the server and fails this node.
- Two items may not name the same server.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Cloud](../CLOUD.md)
