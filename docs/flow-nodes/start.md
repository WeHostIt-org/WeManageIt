# Start

Start is where a run begins when the Flow is run from the Builder, run from **Run**, started by a Schedule, called through the API, or run by another Flow's [Run Flow](run-flow.md) node. Its one item is the Flow's inputs.

Use it in every Flow that people or Schedules start. Flows that only answer requests can use a [Webhook](webhook.md) or [Form](form.md) node instead.

## Parameters

This node has no parameters. The Flow's inputs are defined on the Flow's **Inputs** tab.

## Input and Output

- **Inputs:** none.
- **Outputs:** `main`, with one item: the Flow's inputs as its JSON.

The inputs are checked against the Flow's input definition before the run starts: defaults are filled in and missing required inputs are refused.

When a Flow has no Start node, a run that is not started by a request starts at its first Webhook or Form node.

## Example

A Flow with the inputs `customer` and `count`, run with:

```json
{"customer": "acme", "count": 3}
```

gives Start one item:

```json
{"customer": "acme", "count": 3}
```

Later nodes read it as `{{ $json.customer }}` on the next node, or `{{ $("Start").first().json.customer }}` anywhere after it.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
