# Switch

Switch sends each item to one of several outputs: by rules, each with its own output, or by an expression that gives the output's number. Use it when items take more than two paths, such as one per priority or per team.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Route by (`mode`) | `rules`, or `expression`. | `rules` |
| Rules (`rules`) | With `rules`: 1 to 31 rules. Each has **Output name** (`name`), a label for its output, and **Conditions** (`conditions`); see [Conditions](if.md#conditions). | none |
| Send to every matching output (`matchAll`) | With `rules`: send an item to every rule it matches, not only the first. | off |
| Fallback output (`fallback`) | With `rules`: add a `fallback` output for items that match no rule. Off drops them. | on |
| Outputs (`outputs`) | With `expression`: how many outputs, 1 to 31. | `2` |
| Output number (`output`) | With `expression`: an expression that gives each item's output, from 0, such as `{{ $json.priority }}`. | none |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** with `rules`, `out0` to `outN` (one per rule, in order) and `fallback` when it is on. With `expression`, `out0` up to the number of **Outputs**.

Rules are tested in order. An item goes to the first rule it matches, or to every rule it matches with **Send to every matching output**. Items pass unchanged.

A rule saved with a `condition` expression instead of conditions is tested by that expression's truth.

## Examples

Items:

```json
[{"name": "Ana", "team": "ops", "age": 31}, {"name": "Bo", "team": "dev", "age": 25}, {"name": "Cy", "team": "ops", "age": 40}]
```

Rules:

1. `{{ $json.age }}` `number:gte` `40`
2. `{{ $json.team }}` `string:equals` `ops`

| Setting | `out0` | `out1` | `fallback` |
|---|---|---|---|
| First match | Cy | Ana | Bo |
| Send to every matching output | Cy | Ana, Cy | Bo |

By expression, with **Outputs** `2` and **Output number** `{{ $json.team === "ops" ? 0 : 1 }}`: Ana and Cy go to `out0`, Bo to `out1`.

## Limits and Errors

- 1 to 31 rules, or 1 to 31 outputs.
- With `expression`, a value that is not a whole number from 0 to one less than **Outputs** fails the node, naming the item and the value.
- A condition that fails for an item fails the node, naming the rule and the item.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
