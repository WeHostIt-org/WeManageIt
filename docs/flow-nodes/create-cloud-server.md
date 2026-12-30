# Create Cloud Server

Create Cloud Server makes a server at a connected cloud provider, with the WeManageIt agent on it, the way **Create Server** on the Cloud page does. Use it to add capacity, a test machine or a runner as one step of a Flow. [Wait For Agent](wait-for-agent.md) after it goes on once the server is ready to use.

Create Cloud Server is an [infrastructure node](../FLOWS-WMI-NODES.md#approvals-on-every-run): every run asks for an Approval first. Its Approval is fixed, whatever the Flow says: only an administrator who did not start the run approves, with a recent sign-in, because it stands in for the sign-in Cloud asks a person for. It also stands in for Cloud's own approval, unless Cloud's settings name approver groups: those are then asked too.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Connection (`connection`) | The provider connection, by name or ID. It must allow changes. | none |
| Name (`name`) | A host name no other Server or cloud server has. | none |
| Size (`type`), Location (`location`), Image (`image`) | What to create, such as `cx22`, `nbg1` and `ubuntu-24.04`. [Get Cloud Prices](get-cloud-prices.md) lists the sizes. | none |
| Firewall Template (`firewallTemplate`) | A Cloud firewall template, by name or ID. | none |
| Time to Live (Hours) (`ttlHours`) | Destroys the server by itself after so many hours; 0 keeps it. | `0` |
| Tags (`tags`) | Written `name=value`, one per item. | none |
| Role (`role`), Customer (`customer`), Game (`game`) | What Cloud's spend is counted by. | none |
| Wait until it finishes (`wait`) | Follow the creation until the provider made the server. Off carries on once it is asked for. | on |
| Wait for approval (seconds) (`approvalTimeout`) | How long the Approval waits, from 60 seconds to 30 days. There is no Approvers or Not whoever started the run setting: see above. | `86400` (24 hours) |
| Require Recent Sign-In (`requireRecentSignIn`) | Always on and locked: the approver signs in again before approving. | on, locked |

Every parameter is evaluated for each input item, so one run can create a server per item, with one Approval for all of them.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item per input item, paired with it:

```json
{"operation": {"id": "<change ID>", "kind": "create", "state": "done", "monthly": "3.79", "currency": "EUR", "message": "Created server 1234"}, "server": {"id": "<cloud server ID>", "name": "node-1", "serverId": "", "state": "booting", "ipv4": "203.0.113.10", "type": "cx22", "location": "nbg1"}}
```

`serverId` is the ID of the WeManageIt Server, and is filled in once its agent has enrolled.

Before asking, the node has Cloud check the change without making it. The Approval shows what Cloud answered, with the price. Once approved, Cloud checks everything again and refuses if what it would do, or its price, is no longer what was approved: run the Flow again for a new Approval.

## Limits and Errors

- The connection's rails, the hourly limit, the kill switch and the change calendar hold as for a person. A server past a rail fails the node before anybody is asked.
- With several servers in one run, each is checked alone. When together they pass a rail, the later ones fail, and the earlier ones stay.
- A create whose outcome is **Unknown** fails the node: Cloud never sends a create twice, and looks the server up instead.
- When Cloud's own approver groups still have to answer, the node returns the change with the state `approval` and does not wait for it.
- A resumed run never creates a server again: it follows the change it already asked for.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Cloud](../CLOUD.md)
