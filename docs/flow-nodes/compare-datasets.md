# Compare Datasets

Compare Datasets matches the items of two inputs by key fields and sends each to one of four outputs. Use it to see what drifted between two lists: Inventory and a hypervisor's VMs, a DNS zone and what it should hold, or yesterday's export and today's.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Match on (`fields`) | Required. Pairs of fields, **Field in A** (`fieldA`) and **Field in B** (`fieldB`), that say two items are the same thing, such as `id` and `uuid`. Dotted paths read nested fields. Every pair must match. | none |
| Leave out of the comparison (`skipFields`) | Top-level fields whose differences do not count, such as `updatedAt`. | none |
| Compare only (`onlyFields`) | Compare only these top-level fields. Empty compares every field. | empty |
| Loose types (`looseTypes`) | Count `1` and `"1"` as the same, in keys and in values. | off |
| Different items give (`resolve`) | `both` (the keys, the fields that are the same, and both versions of each difference), `a` (A's item), `b` (B's item) or `mix` (A's item with B's values for the fields that differ). | `both` |

## Input and Output

- **Inputs:** `in0` (**Input A**) and `in1` (**Input B**).
- **Outputs**, in this order:
  - `inA`: items only in A.
  - `same`: items in both with no differences (A's version).
  - `different`: items in both that differ, as **Different items give** says.
  - `inB`: items only in B.

Each A item matches at most one B item. When several B items have the same keys, they pair up in order and the rest are only in B. An item missing a key field is only in its own input. Items in both are paired with both their input items.

With `both`, a different item looks like:

```json
{"keys": {"id": 2, "uuid": 2},
 "same": {"name": "db"},
 "different": {"ip": {"inputA": "10.0.0.2", "inputB": "10.0.0.9"}}}
```

## Limits and Errors

- **Match on** needs at least one pair.
- Each output item is at most 1 MiB, and each output holds at most 10,000 items.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
