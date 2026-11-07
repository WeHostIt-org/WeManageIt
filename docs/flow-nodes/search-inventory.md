# Search Inventory

Search Inventory searches Inventory's assets, reads one asset or its relationships, or says what an operation on assets would affect. Use it to find the Servers of a team, or to check the impact of a reboot before a Flow does it.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Operation (`operation`) | `search`, `get`, `relationships` or `impact`. | `search` |
| Search (`search`) | With `search`: text to find. | none |
| Kinds (`kind`) | With `search`: asset kinds. | none |
| Tag (`tag`) | With `search`: a tag. | none |
| More filters (`filters`) | With `search`: more filters by name, such as `owner`, `project`, `health` or `criticality`. | none |
| Asset (`asset`) | With `get` and `relationships`: the asset's ID or key. With `impact`: a list of them. | none |
| Depth (`depth`) | With `relationships`: how far to follow, 1 to 4. | `1` |
| Operation to assess (`impactOperation`) | With `impact`: `stop`, `reboot`, `delete`, `scale-down`, `disconnect`, `down`, `restart`, `upgrade` or `restore`. | none |
| Limit (`limit`) | With `search`: the most assets, up to 500. | `50` |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`:
  - `search`: one item per asset.
  - `get`: the asset.
  - `relationships`: one item per relationship, with `fromAsset` and `toAsset` added.
  - `impact`: one item with what the operation would affect.

The node runs once per input item by default.

## Limits and Errors

- **Asset** is required for every operation except `search`, and **Operation to assess** for `impact`.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Inventory](../INVENTORY.md)
