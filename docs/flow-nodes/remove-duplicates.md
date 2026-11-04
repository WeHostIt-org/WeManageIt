# Remove Duplicates

Remove Duplicates keeps the first of the items that are the same, and drops the others. Items can be compared on every field, on chosen fields, or on every field but some. Use it after joining lists that overlap, or before sending one message per address.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Compare (`compare`) | `all` fields, `selected` fields only, or all fields `except` some. | `all` |
| Fields (`fields`) | With `selected` and `except`: the fields, as a list or names separated by commas. Dotted paths such as `user.email` read nested fields. | none |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: the first item of each set of duplicates, in input order, each paired with its input item.

Values are compared as JSON: the order of an object's fields does not matter, but types do, so `1` and `"1"` are different. A field missing from both items counts as the same. When items are removed, the node's record notes how many.

Duplicates are found among one run's input items only, not across runs.

## Example

Items:

```json
[{"a": 1, "b": 1}, {"b": 1, "a": 1}, {"a": 1, "b": 2}]
```

| Compare | Output |
|---|---|
| `all` | `[{"a": 1, "b": 1}, {"a": 1, "b": 2}]` |
| `selected`, `a` | `[{"a": 1, "b": 1}]` |
| `except`, `b` | `[{"a": 1, "b": 1}]` |

## Limits and Errors

- `selected` and `except` need at least one field.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
