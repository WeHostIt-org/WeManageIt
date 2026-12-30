# Wait For Agent

Wait For Agent waits until the agent on a new cloud server has enrolled, then passes on its Server. Put it after [Create Cloud Server](create-cloud-server.md), before the steps that use the machine. It only reads, and asks for no Approval.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Cloud Server (`server`) | Its name or ID on the Cloud page. | none |
| Wait at Most (Minutes) (`minutes`) | 1 to 120. | `20` |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item per input item:

```json
{"server": {"id": "<cloud server ID>", "name": "node-1", "serverId": "<Server ID>", "state": "enrolled", "ipv4": "203.0.113.10"}}
```

Use `serverId` in the nodes that act on a Server, such as [Run Command on Server](run-command-on-server.md).

## Limits and Errors

- The node fails when the agent does not enrol in time, and at once when Cloud already gave up on it (**Agent Did Not Enrol**), or the server failed or is gone. The server itself is left as it is.
- The run holds its place while it waits.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Cloud](../CLOUD.md)
