# Aggregate

Aggregate gathers every input item into one item: all their JSON as one list, or the values of chosen fields as one list per field. Use it to send many items to an API in one request, or to finish a [Split Out](split-out.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Aggregate (`mode`) | `all`: every item's JSON in one list. `fields`: each chosen field's values in a list. | `all` |
| Put the list in (`field`) | With `all`: the field for the list. | `items` |
| Fields (`fields`) | With `fields`: rows of **Field** (`field`, required; a dotted path such as `user.email`) and **Rename to** (`as`, the output field; the field's own name when empty). | none |
| Keep empty values (`keepEmpty`) | With `fields`: include items where the field is missing or empty, as `null`. | off |
| Merge lists (`mergeLists`) | With `fields`: when a field holds a list, add its entries rather than the list itself. | off |

Empty values are `null`, `""`, `[]` and `{}`.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item, paired with every input item.

## Examples

Items:

```json
[{"name": "Ana", "tags": ["a"]}, {"name": "Bo"}, {"name": "Cy"}]
```

`all`:

```json
{"items": [{"name": "Ana", "tags": ["a"]}, {"name": "Bo"}, {"name": "Cy"}]}
```

`fields` with `name` renamed to `names`, and `tags`, with **Merge lists** on:

```json
{"names": ["Ana", "Bo", "Cy"], "tags": ["a"]}
```

## Limits and Errors

- `fields` needs at least one field, and every row a field name.
- The output item is at most 1 MiB, like every item.
- With no input items, the node is skipped like any other.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
