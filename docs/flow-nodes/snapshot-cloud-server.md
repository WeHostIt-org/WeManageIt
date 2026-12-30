# Snapshot Cloud Server

Snapshot Cloud Server takes a snapshot of a server WeManageIt created, for example before an upgrade. The server keeps running, so the node asks for no Approval of its own; Cloud's setting for approving changes still applies.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Cloud Server (`server`) | Its name or ID on the Cloud page. | none |
| Name (`name`) | Empty names it after the server and the day. | none |
| Wait until it finishes (`wait`) | Follow the change until the provider has the snapshot. | on |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item per input item, `{"operation": {…}, "server": {"id": "…", "name": "node-1"}}`.

## Limits and Errors

- A snapshot costs money for as long as it is kept, and its price counts against the connection's monthly rail. Remove old ones under **Cloud → Resources**, or let a server's snapshot schedule keep only the newest.
- A snapshot of a running server is like one taken after a power cut. Stop databases first when they matter, or use their own backups.
- When Cloud asks for its own approval, the node returns the change with the state `approval` and does not wait for the answer.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Cloud](../CLOUD.md)
