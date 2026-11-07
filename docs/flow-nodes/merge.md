# Merge

Merge joins the items of 2 to 10 inputs into one output. Use it where branches meet again, or to put together items from two sources: append them, combine them by position or by a matching field, make every combination, choose one input, or take whichever input arrives first.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Mode (`mode`) | `append`, `combineByPosition`, `combineByKey`, `allCombinations`, `chooseInput` or `firstArrived`; see below. | `append` |
| Inputs (`inputs`) | How many inputs the node has, 2 to 10. | `2` |
| Key on input 1 (`field1`) | With `combineByKey`: the field to match on the first input. A dotted path such as `customer.id` reads a nested field. | none |
| Key on input 2 (`field2`) | With `combineByKey`: the field to match on the second input; the first input's when empty. | none |
| Keep (`join`) | With `combineByKey` and `combineByPosition`: `inner` keeps matches only, `left` keeps all of the first input, `outer` keeps everything. | `inner` |
| Input (`choose`) | With `chooseInput`: which input to output, from 1. | `1` |

## Modes

| Mode | Output |
|---|---|
| `append` | Every input's items, input 1's first. |
| `combineByPosition` | The first items of each input combined into one, then the second items, and so on. `inner` stops at the shortest input, `left` at the length of input 1, `outer` at the longest. |
| `combineByKey` | Each item of input 1 combined with every item of input 2 whose key has the same value. `left` also keeps input 1's items without a match, and `outer` also keeps input 2's. |
| `allCombinations` | Each item of input 1 combined with each item of input 2. |
| `chooseInput` | The chosen input's items. |
| `firstArrived` | The items of the input that has items first. The node runs as soon as one input has items, without waiting for the others. |

Combining copies the fields of each item in input order, so a field in a later input replaces the same field from an earlier one. Binary data is combined the same way.

Keys are compared as text, so the number `2` matches the text `"2"`.

## Input and Output

- **Inputs:** `in0` to `in9`, shown as Input 1 to Input 10, as many as **Inputs** says.
- **Outputs:** `main`.

Each output item is paired with the items it came from, with their input. In other modes than `firstArrived`, the node runs once every connection into it has finished; an input whose branch was skipped counts as empty.

## Examples

Input 1:

```json
[{"id": 1, "a": "x"}, {"id": 2, "a": "y"}, {"id": 3, "a": "z"}]
```

Input 2:

```json
[{"id": 2, "b": "Y"}, {"id": 4, "b": "W"}]
```

| Mode and Keep | Output |
|---|---|
| `combineByKey` on `id`, `inner` | `[{"id": 2, "a": "y", "b": "Y"}]` |
| `combineByKey` on `id`, `left` | `[{"id": 1, "a": "x"}, {"id": 2, "a": "y", "b": "Y"}, {"id": 3, "a": "z"}]` |
| `combineByKey` on `id`, `outer` | the `left` output and `{"id": 4, "b": "W"}` |
| `combineByPosition`, `inner` | `[{"id": 2, "a": "x", "b": "Y"}, {"id": 4, "a": "y", "b": "W"}]` |
| `chooseInput`, Input `2` | input 2's items |

In `combineByPosition`, input 2's `id` replaces input 1's, because input 2 comes later.

## Limits and Errors

- `combineByKey` and `allCombinations` merge exactly two inputs, and `combineByKey` needs **Key on input 1**.
- `allCombinations` fails when it would make more than 10,000 items.
- **Input** must be one of the node's inputs.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
