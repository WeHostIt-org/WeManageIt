# If

If tests each item and sends it to its `true` or its `false` output. Use it to take different paths for different items, such as open and closed tickets. For more than two paths, use [Switch](switch.md); to drop the items that fail, use [Filter](filter.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Test with (`mode`) | `conditions`, or `expression`. | `conditions` |
| Conditions (`conditions`) | With `conditions`: what each item is tested with; see [Conditions](#conditions). | none |
| Condition (`condition`) | With `expression`: an expression that is true or false for each item, such as `{{ $json.count > 0 }}`. | none |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `true` and `false`. Each input item goes to one of them, unchanged and in its order.

With `expression`, the value is read as JavaScript reads it in an `if`: `false`, `0`, `""`, `null` and nothing are false; anything else, including `[]` and `{}`, is true.

When an output gets no items, the nodes after it are skipped.

## Conditions

If, [Filter](filter.md) and [Switch](switch.md) test items with conditions. Each condition compares a left value with a right value using an operator. Both values can be expressions, evaluated for each item, such as `{{ $json.status }}`.

A conditions value looks like this:

```json
{
  "combinator": "and",
  "ignoreCase": false,
  "looseTypes": false,
  "conditions": [
    {"left": "{{ $json.status }}", "operator": "string:equals", "right": "open"},
    {"left": "{{ $json.age }}", "operator": "number:gte", "right": 18}
  ]
}
```

- `combinator`: `and` (all conditions hold) or `or` (any holds). `all` and `any` mean the same.
- `ignoreCase`: text comparisons ignore upper and lower case, regular expressions included.
- `looseTypes`: values of another type are converted rather than refused (below).
- `conditions`: 1 to 100 conditions, each with `left`, `operator` and, for most operators, `right`.

### Operators

Operators are `type:operation`.

| Type | Operations |
|---|---|
| `string` | `equals`, `notEquals`, `contains`, `notContains`, `startsWith`, `notStartsWith`, `endsWith`, `notEndsWith`, `regex`, `notRegex`, `empty`, `notEmpty` |
| `number` | `equals`, `notEquals`, `gt`, `gte`, `lt`, `lte`, `empty`, `notEmpty` |
| `date` | `equals`, `notEquals`, `before`, `beforeOrEqual`, `after`, `afterOrEqual`, `empty`, `notEmpty` |
| `boolean` | `true`, `false`, `equals`, `notEquals`, `empty`, `notEmpty` |
| `array` | `contains`, `notContains`, `lengthEquals`, `lengthNotEquals`, `lengthGt`, `lengthGte`, `lengthLt`, `lengthLte`, `empty`, `notEmpty` |
| `object` | `empty`, `notEmpty` |
| `any` | `exists`, `notExists` |

`empty`, `notEmpty`, `true`, `false`, `exists` and `notExists` take no right value.

- **Empty:** nothing, `null`, `""`, `[]` and `{}` are empty.
- **Exists:** the left value is there and not `null`. A field set to `null` does not exist.
- **Text:** nothing counts as `""`. Other types are refused unless `looseTypes` is on, which writes them as text (objects and lists as JSON).
- **Numbers:** only numbers. With `looseTypes`, numeric text and `true`/`false` (1 and 0) are converted. A missing value is an error either way; test it with `any:exists` first.
- **True/false:** only `true` and `false`. With `looseTypes`, `true`, `1`, `yes`, `on` and `false`, `0`, `no`, `off` and `""` are converted, in any case.
- **Dates:** ISO 8601 text (`2026-11-03T10:00:00Z`), a date alone (`2026-11-04`), `2026-11-04 10:00`, RFC 1123 text, or a number of Unix milliseconds. Text without an offset is read as UTC.
- **Lists:** a missing value is an empty list. `contains` compares entries as text, so `1` matches `"1"`; `ignoreCase` applies. The length operations take a number on the right, numeric text included.
- **Regular expressions** use RE2 syntax (as in Go): no look-ahead or back-references. A regular expression that does not compile is a save problem, or an error when it comes from an expression.

A condition whose values cannot be compared (such as `number:gt` on text, without `looseTypes`) fails the node and names the condition and the item.

## Example

Items:

```json
[{"name": "Ana", "team": "ops"}, {"name": "Bo", "team": "dev"}, {"name": "Cy", "team": "ops"}]
```

Conditions: `{{ $json.team }}` `string:equals` `ops`.

- `true`: Ana and Cy.
- `false`: Bo.

The same with an expression: **Test with** `expression`, **Condition** `{{ $json.team === "ops" }}`.

## Limits and Errors

- 1 to 100 conditions.
- An expression or condition that fails for an item fails the node, naming the item (`item 2: ...`).
- An If saved before conditions existed, with only **Condition**, keeps testing with its expression.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
