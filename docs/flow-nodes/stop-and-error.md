# Stop and Error

Stop and Error fails the run on purpose, with a message or an error object. Use it when the data shows the run cannot go on, such as an order with no address, so that the run is marked failed and the failure handling runs.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Error (`errorType`) | `message` or `object`. | `message` |
| Message (`message`) | With `message`: the error, such as `Order {{ $json.id }} has no address`. | none |
| Error object (`object`) | With `object`: an expression giving an object with a `message`, such as `{{ { message: 'Out of stock', code: 409 } }}`. | none |

Expressions are evaluated for the first input item.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** none.

The run fails with the message. With an error object, the message is its `message` field, or the whole object as JSON when it has none. An expression that does not give an object is used as the message.

Failure handling runs as for any failure: the [On Failure](on-failure.md) trigger gets `{"error": {"message": "<the message>", "node": "<this node's name>"}}`.

## Example

Before it, an [If](if.md) tests `{{ $json.address }}` with `string:empty`; its `true` output goes to Stop and Error with the message `Order {{ $json.id }} has no address`. For the item `{"id": 7}`, the run fails with *Order 7 has no address*.

## Limits and Errors

- **Message** must not be empty, and **Error object** must be an expression.

---

[Flow Nodes](README.md) · [Flows](../FLOWS.md)
