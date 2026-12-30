# Report Cloud Capacity

Report Cloud Capacity tells Cloud what only your panel or billing system knows: how full a server is, what it earns, or how many orders wait for a pool. A pool that keeps room for guests or orders decides with these reports, and Cloud's spend page shows a server's cost beside its revenue. The node changes nothing at a provider and asks for no Approval.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Report (`report`) | `server` (How Full a Server Is), `revenue` (What a Server Earns) or `queue` (Orders That Wait for a Pool). | `server` |
| Cloud Server (`server`) | For `server` and `revenue`: its name, its ID on the Cloud page, or its Server's ID. | none |
| Panel (`panel`) | What placed the guests, such as `pterodactyl`. | none |
| Memory for Guests (MB) (`memoryMb`), Memory Given Out (MB) (`usedMb`) | What guests may use on the server, and what they were given. | `0` |
| Free Allocations (`freePorts`), Guests (`guests`), Players (`players`) | A server with guests is never removed by its pool. | `0` |
| Takes No New Guests (`maintenance`) | The panel places nothing on it; it does not count as room. | off |
| Revenue a Month (`revenue`) | For `revenue`: in the connection's currency, such as `79.90`. | none |
| Pool (`pool`), Orders (`orders`), Memory They Need (MB) (`queuedMemoryMb`) | For `queue`: the pool, how many orders wait for room in it, and what they need together. | none, `0` |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: `{"reported": "server"}` for each input item.

## Limits and Errors

- A report about room or orders counts for 10 minutes. After that a pool that needs it does nothing, so run the Flow on a [Schedule](schedule.md) of 5 minutes or less.
- The person the run acts as needs the **Create Cloud Servers** right and must be able to read the server.
- A report that says a server holds more than it has is refused.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Cloud](../CLOUD.md)
