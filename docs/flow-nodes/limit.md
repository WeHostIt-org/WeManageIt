# Limit

Limit keeps the first or the last items, up to a number, and drops the rest. Use it to work on a sample, or with [Sort](sort.md) to take the top items.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Max items (`maxItems`) | Required. How many items to keep, 0 or more. It can be an expression, evaluated for the first item. | `1` |
| Keep (`keep`) | `first` or `last`. | `first` |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: the kept items, in their order, each paired with its input item.

When there are fewer items than **Max items**, all of them pass.

## Example

Items `[{"n": 1}, {"n": 2}, {"n": 3}]` with **Max items** `2`:

- `first`: `[{"n": 1}, {"n": 2}]`
- `last`: `[{"n": 2}, {"n": 3}]`

## Limits and Errors

- **Max items** must be a whole number, 0 or more. A value from an expression that is not a number fails the node.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
