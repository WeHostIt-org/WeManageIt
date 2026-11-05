# On Failure

On Failure runs the nodes after it when a node fails the run. Use it to send an alert, record the failure, or clean up.

A node fails the run when it errors and its `onError` setting is `stop` (the default). Nodes set to `continue`, or to send the failure to their `error` output (`errorOutput`), do not fail the run, so On Failure does not run for them. A [Stop and Error](stop-and-error.md) node fails the run on purpose.

## Parameters

This node has no parameters.

## Input and Output

- **Inputs:** none.
- **Outputs:** `main`, with one item:

```json
{"error": {"message": "<what went wrong>", "node": "<name of the node that failed>"}}
```

`node` is empty when the failure did not come from one node.

The nodes after On Failure run with the same run, so they can read the outputs of nodes that finished before the failure, such as `{{ $("Fetch").first().json.id }}`.

The run still fails after the failure handling. If a Flow has several On Failure nodes, each runs. If the failure handling fails too, the run's output says so.

## Example

An On Failure node followed by an HTTP Request node that posts to a chat webhook, with the JSON body:

```
{{ { text: "Flow " + $flow.name + " failed at " + $json.error.node + ": " + $json.error.message } }}
```

Converted OpenFlow Flows also see the failure as `error.message` and `error.step` in their expressions.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
