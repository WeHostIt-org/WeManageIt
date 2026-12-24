# Page On-Call

Page On-Call pages people about something a Flow found, as the person the run acts as, and opens the incident they are paged about. Use it when a check fails and someone must act now; use [Send Alert](send-alert.md) when a message is enough.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Page (`target`) | `policy` follows an escalation policy's steps until someone acknowledges; `schedule` pages whoever is on call on a schedule, once; `person` pages one person, once. | `policy` |
| Policy, schedule or person (`id`) | The ID of what `target` names. | none |
| Title (`title`) | What happened, up to 200 characters. It is the incident's title. | none |
| Summary (`summary`) | Markdown for the incident. | none |
| Severity (`severity`) | 1 (most severe) to 4. 1 and 2 page with high urgency. | `2` |
| Key (`key`) | Names what the page is about, such as `checkout-latency`. While an incident with the same key is open, another page joins it, adds a note and pages nobody again. | none |
| Affected resources (`resources`) | A list of `{kind, id, name}` the person may read. | none |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: `incident`, as the API returns it, and `joined`, which is true when an incident with the same key was already open.

The node runs once per input item by default. Set a **Key** when a schedule runs the Flow, so a lasting problem pages once.

## Limits and Errors

- The person needs the Operator role or higher.
- A page nobody can get fails the node: nobody is on call, or the person has no verified contact method.
- The node does not wait for an acknowledgement. Start another Flow on the `incident.acknowledged` event for that ([WeManageIt Event](../FLOWS-WMI-NODES.md)).

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Incidents](../INCIDENTS.md)
