# Summarize

Summarize groups items by the values of some fields and works out summaries for each group: counts, sums, averages, minimums, maximums, joined text and lists. It works like a pivot table. Use it for reports, such as open tickets per team.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Group by (`groupBy`) | The fields to group by, as a list or names separated by commas. Empty puts every item in one group. | none |
| Summaries (`aggregations`) | Required. Rows of **Operation** (`operation`), **Field** (`field`, required), **Output field** (`as`) and, for `concatenate`, **Separator** (`separator`, default `, `). | none |
| Output (`output`) | `items`: one item per group. `single`: one item with every group in a list, `groups`. | `items` |
| Ignore empty values (`skipEmpty`) | Leave out values that are missing, `null`, `""`, `[]` or `{}`. | on |

### Operations

| Operation | Gives |
|---|---|
| `count` | How many values. |
| `countUnique` | How many different values, compared as text. |
| `sum` | The total; 0 for no values. |
| `average` | The mean; `null` for no values. |
| `min`, `max` | The smallest or largest; `null` for no values. |
| `concatenate` | The values as text, joined by **Separator**. |
| `append` | The values as a list. |
| `appendUnique` | The values as a list, without repeats. |
| `first`, `last` | The group's first or last value. |

`sum`, `average`, `min` and `max` take numbers and numeric text.

**Output field** defaults to the operation and field, such as `sum_total`; dots in the field become underscores (`count_user_id`).

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`. Each group's item has the **Group by** fields and one field per summary, and is paired with the group's items. Groups come in the order their first item arrived. With `single`, the one item is paired with every input item.

Group values are compared as JSON, so `1` and `"1"` make different groups.

## Example

Items:

```json
[{"name": "Ana", "team": "ops", "age": 31}, {"name": "Bo", "team": "dev", "age": 25}, {"name": "Cy", "team": "ops", "age": 40}]
```

**Group by** `team`, with `count` of `name`, `average` of `age` as `avgAge`, `concatenate` of `name` with separator `+`, and `max` of `age`:

```json
[
  {"team": "ops", "count_name": 2, "avgAge": 35.5, "concatenate_name": "Ana+Cy", "max_age": 40},
  {"team": "dev", "count_name": 1, "avgAge": 25, "concatenate_name": "Bo", "max_age": 25}
]
```

No **Group by**, `sum` of `age`, **Output** `single`:

```json
{"groups": [{"sum_age": 96}]}
```

## Limits and Errors

- At least one summary, each with a field.
- A value that is not a number fails `sum`, `average`, `min` and `max`, naming the operation and field.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
