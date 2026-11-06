# Incident

Incident creates, updates, moves along, reads or lists incidents, as the person the run acts as. Use it to open an incident when a check fails, add what a Flow found, or resolve the incident once a fix has run.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Operation (`operation`) | `create`, `update`, `acknowledge`, `investigate`, `mitigate`, `resolve`, `reopen`, `get` or `list`. | `create` |
| Incident (`incident`) | The incident's ID, number or reference such as `INC-142`. Not for `create` or `list`. | none |
| Title (`title`) | With `create` (required) and `update`. | none |
| Summary (`summary`) | Markdown, with `create` and `update`. | none |
| Severity (`severity`) | 1 (most severe) to 4. With `create` (3 when empty), `update` and `list`. | none |
| Affected resources (`resources`) | With `create`: a list of `{kind, id, name}`. | none |
| Inventory assets (`assetIds`) | With `create` and `update`: Inventory asset IDs. | none |
| Message (`message`) | With `acknowledge`, `investigate`, `mitigate`, `resolve` and `reopen`: the note recorded with the change. | none |
| State (`state`) | With `list`: `open`, `resolved` or `all`. | none |
| Search (`search`) | With `list`: text in the title, or `INC-n`. | none |
| Limit (`limit`) | With `list`: the most incidents, up to 200. | `50` |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: the incident, as the API returns it, or with `list` one item per incident.

The node runs once per input item by default. `update` changes only the fields that are set, at the incident's current version.

## Limits and Errors

- **Title** is required for `create`, and **Incident** for every operation except `create` and `list`.
- A severity outside 1 to 4 is refused at save.
- What the person may not do, or an incident that does not exist, fails the node with the API's error.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Incidents](../INCIDENTS.md)
