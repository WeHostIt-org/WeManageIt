# Edit Fields

Edit Fields sets fields on each item, by name and value or from a JSON expression, and keeps all, some or none of the item's other fields. Use it to rename, reshape, add computed values, or trim items before they go to an API.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Mode (`mode`) | `manual`: set fields one by one. `json`: set them from one expression giving an object. | `manual` |
| Fields to set (`fields`) | With `manual`: rows of **Name** (`name`), **Type** (`type`) and **Value** (`value`). A name such as `data.total` sets a nested field. | none |
| JSON (`json`) | With `json`: an expression giving an object, such as `{{ { id: $json.id, total: $json.a + $json.b } }}`. JSON text that reads as an object also works. | none |
| Keep other fields (`include`) | `all`, `none`, `selected` (only the fields named below) or `except` (all but those). | `all` |
| Fields (`includeFields`) | With `selected` and `except`: the fields, as a list or names separated by commas. | none |
| Read dots as nested fields (`dotNotation`) | Read `a.b` as field `b` inside `a`. Off, `a.b` is one field name with a dot in it. | on |
| Keep binary data (`keepBinary`) | Keep each item's binary data. | on |

### Types

| Type | The Value Becomes |
|---|---|
| `auto` | The value as it is. A value that is one expression keeps the expression's type; text with expressions in it is text. |
| `string` | Text. Numbers are written plainly; objects and lists as JSON. |
| `number` | A number. Numeric text and `true`/`false` (1 and 0) are converted; an empty value becomes `null`. |
| `boolean` | `true` or `false`. `true`, `1`, `yes`, `on` and `false`, `0`, `no`, `off` and empty text are converted. |
| `array` | A list; JSON text is parsed. |
| `object` | An object; JSON text is parsed. |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`, one item per input item, paired with it.

The node first keeps the other fields **Keep other fields** asks for, then sets the fields. Values are evaluated for each item. Input items are not changed, so other nodes reading them still see the original.

## Examples

Input item:

```json
{"name": "Ana", "team": "ops", "age": 31, "tags": ["a"]}
```

| Name | Type | Value |
|---|---|---|
| `label` | `auto` | `{{ $json.name }} ({{ $json.team }})` |
| `meta.age` | `string` | `{{ $json.age }}` |
| `n` | `number` | `7` |
| `list` | `array` | `[1,2]` |

With **Keep other fields** `none`:

```json
{"label": "Ana (ops)", "meta": {"age": "31"}, "n": 7, "list": [1, 2]}
```

With `except` and **Fields** `tags, age`, and no fields to set:

```json
{"name": "Ana", "team": "ops"}
```

In `json` mode, `{{ { id: $json.name, older: $json.age + 1 } }}` with `all` gives the item with `id` and `older` added.

## Limits and Errors

- A value that does not convert to its type fails the node, naming the item and the field, such as `seven` as a number.
- In `json` mode, a value that is not an object fails the node.
- Every field to set needs a name.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
