# RabbitMQ Trigger

RabbitMQ Trigger starts its Flow for each message on a RabbitMQ queue, or a queue of any AMQP 0-9-1 broker. It is a [listener trigger](../FLOWS.md#listener-triggers): once the Flow is saved, Core keeps a consumer connected to the broker.

The broker is an `amqp` Connection Resource, as for the [RabbitMQ](rabbitmq.md) node.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| RabbitMQ (slot `credential`) | Required. An `amqp` Connection Resource. | none |
| Queue (`queue`) | Required. The queue to consume. It must exist: the trigger does not declare it or bind it. | none |
| Prefetch (`prefetch`) | How many unacknowledged messages the broker sends ahead, 1 to 1,000. | `10` |
| Parse JSON (`parseJSON`) | Read messages that hold JSON as JSON, rather than as text. | on |

## Input and Output

- **Inputs:** none.
- **Outputs:** `main`, with one item for each message: `{"queue", "exchange", "routingKey", "payload", "headers", "contentType", "messageId", "correlationId", "replyTo", "timestamp", "redelivered"}`. `timestamp` is in ISO form, when the message has one; `redelivered` is `true` for a message the broker sent before. A payload that is not UTF-8 text is `{"base64": "…"}`; one larger than 1 MiB is left out, with `payloadTooLarge: true` and its size in `payloadBytes`.

A test run from the Builder does not wait for a message: it gives one empty item. [Pin](../FLOWS-BUILDER.md) a sample message on the trigger to test the nodes after it.

## Delivery

The trigger acknowledges a message once its run is queued, so a message is run at least once. A message whose run could not be queued is returned to the queue (`basic.nack` with requeue) and the trigger reconnects. Messages the broker sent ahead but the trigger had not taken go back to the queue when the connection closes. A run queued just before the connection broke, whose acknowledgement did not reach the broker, can run a second time, with `redelivered` set.

While all of the Flow's run slots are taken the trigger waits before starting the next run; the messages wait in the queue, with at most **Prefetch** sent ahead.

Several Flows consuming the same queue share its messages, each getting some of them. To have each Flow get every message, give each one its own queue bound to the exchange.

## Credentials, Permissions and Audit

- The consumer connects as whoever last saved the Flow, who needs **use** access to the resource and run access to the Flow. Each connection's use of the resource is audited once, as `credential.use`, and each run it starts writes `flow.run.start`.
- Core dials the broker through its egress guard, as the RabbitMQ node does, and hides the resource's password.

## Limits and Errors

- A queue name is at most 255 bytes. A queue that does not exist, or that the user may not read, ends the connection with the broker's reason.
- The trigger starts at most 20 runs a second. A connection that fails, or that the broker closes, is opened again after a pause that doubles from one second to five minutes. Its state is at `GET /api/flows/{id}/nodes/{node}/listener`.

---

[Flow Nodes](README.md) · [RabbitMQ](rabbitmq.md) · [Listener Triggers](../FLOWS.md#listener-triggers)
