# Filter

Filter keeps the items that pass a test and drops the others, or sends them to a second output. Use it to remove items you do not want to work on, such as closed tickets or empty rows.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Test with (`mode`) | `conditions`, or `expression`. | `conditions` |
| Conditions (`conditions`) | With `conditions`: what each item is tested with; see [Conditions](if.md#conditions). | none |
| Condition (`condition`) | With `expression`: an expression that is true or false for each item, such as `{{ $json.count > 0 }}`. | none |
| Discarded output (`discarded`) | Send the items that fail to a second output, `discarded`, instead of dropping them. | off |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `kept`, and `discarded` when **Discarded output** is on.

Items keep their order and are paired with their input items. When items are dropped, the node's record notes how many were kept, such as *kept 2 of 3 items*.

An expression's value is true or false as in an `if` statement, as for [If](if.md#input-and-output).

## Example

Items:

```json
[{"name": "Ana", "team": "ops"}, {"name": "Bo", "team": "dev"}, {"name": "Cy", "team": "ops"}]
```

Conditions `{{ $json.team }}` `string:equals` `ops` keep Ana and Cy. With **Discarded output** on, Bo goes to `discarded`.

## Limits and Errors

- 1 to 100 conditions.
- A condition or expression that fails for an item fails the node, naming the item.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
