# Split Out

Split Out turns a list into one item per entry. Use it when an API returns one item holding many records, so that the next nodes work on each record.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Field to split out (`field`) | The field that holds the list, such as `users` or `data.users`. | none |
| List (`list`) | Used when no field is named: an expression giving the list, such as `{{ $json.users }}`. | none |
| Include (`include`) | The input item's other fields to copy onto each new item: `none`, `all`, or `selected`. | `none` |
| Fields to include (`includeFields`) | With `selected`: the fields, as a list or names separated by commas. | none |
| Put values in (`as`) | The field for entries that are not objects. | `value` |
| Include the index (`withIndex`) | Make every item `{value, index}`, with the entry under **Put values in** and its position from 0. | off |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item per entry, for every input item in turn. Each is paired with the input item it came from.

- An entry that is an object becomes the item's fields.
- Any other entry goes under **Put values in**.
- With **Include the index**, every entry, objects too, goes under **Put values in**, and `index` is its position.
- With `all`, the other fields of the input item are copied first (without the split field), and the entry's fields are written over them.
- A named field that holds one value, not a list, gives one item. A missing or `null` field gives none.

## Examples

Input item:

```json
{"id": 1, "users": [{"u": "a"}, "b"]}
```

**Field to split out** `users`, **Include** `all`:

```json
[{"id": 1, "u": "a"}, {"id": 1, "value": "b"}]
```

**List** `{{ $json.users }}`, **Include the index** on:

```json
[{"value": {"u": "a"}, "index": 0}, {"value": "b", "index": 1}]
```

## Limits and Errors

- Name a field or give a list.
- A **List** expression whose value is not a list fails the node.
- At most 10,000 items come out.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
