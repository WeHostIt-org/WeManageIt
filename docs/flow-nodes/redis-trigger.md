# Redis Trigger

Redis Trigger starts its Flow for each message published on Redis or Valkey channels. It is a [listener trigger](../FLOWS.md#listener-triggers): once the Flow is saved, Core keeps a subscription open to the server.

The server is a `redis` Connection Resource, as for the [Redis](redis.md) node.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Redis (slot `credential`) | Required. A `redis` Connection Resource. | none |
| Channels (`channels`) | Required. The channels to subscribe to. A name with `*`, `?` or `[` is a pattern (`PSUBSCRIBE`), such as `orders.*`. | none |
| Parse JSON (`parseJSON`) | Read messages that hold JSON as JSON, rather than as text. | on |

## Input and Output

- **Inputs:** none.
- **Outputs:** `main`, with one item for each message: `{"channel", "payload"}`, and `pattern` when it came through a pattern. A payload that is not UTF-8 text is `{"base64": "…"}`; one larger than 1 MiB is left out, with `payloadTooLarge: true` and its size in `payloadBytes`.

A test run from the Builder does not wait for a message: it gives one empty item. [Pin](../FLOWS-BUILDER.md) a sample message on the trigger to test the nodes after it.

## Delivery

Redis publish and subscribe keeps no messages: a message published while the trigger is not subscribed, such as while it reconnects or Core restarts, is not delivered. While all of the Flow's run slots are taken the trigger waits before reading the next message, and the server holds the messages that arrive meanwhile, up to its `client-output-buffer-limit` for subscribers; past that it closes the connection and the trigger subscribes again. For messages that must not be lost, use a list or stream your Flow reads, or a broker that keeps messages, with [Kafka Trigger](kafka-trigger.md) or [RabbitMQ Trigger](rabbitmq-trigger.md).

## Credentials, Permissions and Audit

- The subscription connects as whoever last saved the Flow, who needs **use** access to the resource and run access to the Flow. Each connection's use of the resource is audited once, as `credential.use`, and each run it starts writes `flow.run.start`.
- Core dials the server through its egress guard, as the Redis node does, and hides the resource's password.

## Limits and Errors

- At least one channel.
- The trigger starts at most 20 runs a second. A connection that fails is opened again after a pause that doubles from one second to five minutes. Its state is at `GET /api/flows/{id}/nodes/{node}/listener`.

---

[Flow Nodes](README.md) · [Redis](redis.md) · [Listener Triggers](../FLOWS.md#listener-triggers)
