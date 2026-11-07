# Run Flow

Run Flow runs another Flow of the workspace, graph or OpenFlow, and turns its result into items. Use it to reuse a Flow in several others, or to split a large Flow into parts.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Flow (`flow`) | Required. The Flow to run. | none |
| Send (`source`) | `inputs`: the **Inputs** below. `items`: the **Inputs**, plus every input item's JSON as a list in the input `items`. | `inputs` |
| Inputs (`inputs`) | Named values for the Flow's inputs. Each can be an expression. | none |
| Wait for it to finish (`wait`) | On: run the Flow inside this run and wait for its result. Off: start it as a run of its own and carry on at once. | on |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: the Flow's result as items. An object is one item, a list of objects one item per entry, and anything else one item `{"result": value}`. With **Wait for it to finish** off, one item: `{"flowRunId": "...", "flow": "<name>"}`.

The Flow's inputs are checked against its input definition: defaults are filled in, and a missing required input fails the node.

By default the node runs once, with **Inputs** evaluated for the first item. To run the Flow once per item, set the node to run per item (`mode: perItem`); each item's run gets its own inputs, and its items pair with that item. To give the Flow every item in one run, use **Send** `items`.

### Waiting and Not Waiting

- **On:** a graph Flow runs inside this run, from its Start node. Its nodes are recorded with this run's, below the Run Flow node. An OpenFlow Flow runs its steps the same way. The result is that Flow's result: for a graph, the output of the node that finished last among those with no connections out.
- **Off:** the Flow starts as a separate run, with its own record in **Runs**. A test run starts a test run.

## Example

The Flow "Score" has a Start node, a [Split Out](split-out.md) on the field `items`, and a [Code](code.md) node that returns `{n: $json.n * 10, tag: $("Start").first().json.tag}` for each item.

A Run Flow node with **Flow** `Score`, **Send** `items`, and the input `tag` = `{{ $json.n }}`, given the items `[{"n": 1}, {"n": 2}]`, starts "Score" with:

```json
{"tag": 1, "items": [{"n": 1}, {"n": 2}]}
```

and outputs:

```json
[{"n": 10, "tag": 1}, {"n": 20, "tag": 1}]
```

## Limits and Errors

- The Flow must be in the same workspace.
- The run's owner needs run access to the Flow it runs ([Who a Run Acts As](../FLOWS.md#who-a-run-acts-as)); without it, the run is refused, and a trigger-started run is audited as `flow.run.blocked`.
- A graph Flow run this way needs a Start node.
- A failure in the Flow fails the node.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
