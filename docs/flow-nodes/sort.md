# Sort

Sort puts items in order: by one or more fields, by a key an expression gives, or at random. Use it before [Limit](limit.md) to take the newest, largest or first items.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Sort (`type`) | `fields`, `expression` or `random`. | `fields` |
| Fields (`sortFields`) | With `fields`: rows of **Field** (`field`, a dotted path such as `customer.name`) and **Order** (`order`, `ascending` or `descending`). Ties on the first field are sorted by the next. | none |
| Sort key (`key`) | With `expression`: an expression giving each item's key, such as `{{ $json.name.toLowerCase() }}`. | none |
| Descending (`descending`) | With `expression`: sort keys from highest to lowest. | off |
| Ignore case (`ignoreCase`) | With `fields`: compare text without regard to case. | off |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: the same items in the new order, each paired with its input item.

Values of different types sort in this order: numbers, text, `true`/`false`, lists, objects, then missing values. Missing values come last in both orders. Text is compared character by character, so upper-case letters come before lower-case ones unless **Ignore case** is on. Items with equal values keep their input order.

## Examples

Items:

```json
[{"name": "Ana", "age": 31}, {"name": "bo", "age": 25}, {"name": "Cy", "age": 40}]
```

| Sort | Order |
|---|---|
| `age`, `descending` | Cy, Ana, bo |
| `name`, `ascending` | Ana, Cy, bo |
| `name`, `ascending`, **Ignore case** | Ana, bo, Cy |
| Sort key `{{ -$json.age }}` | Cy, Ana, bo |

## Limits and Errors

- `fields` needs at least one field.
- A sort key expression that fails for an item fails the node, naming the item.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
