# RabbitMQ

RabbitMQ publishes each item as a message to an exchange of a RabbitMQ broker, or any AMQP 0-9-1 broker, and waits for the broker to confirm it. To start a Flow for each message on a queue, use [RabbitMQ Trigger](rabbitmq-trigger.md).

The broker is a Connection Resource of the workspace, of type `amqp`: host, port, virtual host, user, password and TLS. Pick it in the node's **RabbitMQ** slot. See [Connection Resources](../AUTOMATION-RESOURCES.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| RabbitMQ (slot `credential`) | Required. An `amqp` Connection Resource you may use. | none |
| Exchange (`exchange`) | The exchange, such as `orders`. Empty publishes to the default exchange, which routes a message to the queue its routing key names. | none |
| Routing key (`routingKey`) | The routing key, such as `{{ $json.region }}`. With the default exchange, the queue's name. | none |
| Message (`message`) | Text is sent as it is, other values as JSON, and `{"base64": "…"}` as its bytes. Empty sends the item as JSON. | none |
| Headers (`headers`) | Rows of `{name, value}`, sent as the message's headers. | none |
| Content type (`contentType`) | The message's content type. Empty sends `application/json`, or `text/plain` for a text message. | none |
| Persistent (`persistent`) | Send the message as persistent, so a durable queue keeps it when the broker restarts. | on |
| Fail when unrouted (`mandatory`) | Fail the node when no queue takes a message. Off, such messages are dropped. | on |
| Timeout (seconds) (`timeout`) | For the whole node run, 1 to 300. | `30` |

At least one of **Exchange** and **Routing key** is needed.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`, with one item for each message: `{"exchange", "routingKey"}`, paired with the input item it came from.

The node publishes one message for each input item, on one connection, and waits until the broker confirms all of them (publisher confirms). With no input items it publishes one message of an empty item. A message is at most 1 MiB.

## Credentials, Permissions and Audit

- Core opens the resource for the run as whoever the run acts as (see [Who a Run Acts As](../FLOWS.md#who-a-run-acts-as)), who needs **use** access to it.
- It signs in with the resource's user and password (`PLAIN`), or as `guest` without a user, on the resource's virtual host (`/` when empty). With **TLS** on, it connects over TLS 1.2 or later and checks the broker's certificate; RabbitMQ listens for TLS on port 5671.
- Core dials the broker through its egress guard: cloud metadata addresses are always refused, and private, loopback and link-local addresses unless an instance administrator saved the resource or allowed the host in **Settings → Flows**.
- The resource's password is hidden in the run's records and output, and never reaches items or expressions. The connection shows as `WeManageIt Flows` in the broker's management UI.
- Each node run's use of the resource is audited once, as `credential.use`, and writes `flow.node.rabbitmq.publish`, with the resource and how many messages were published and unrouted.
- [Evaluations](../FLOW-EVALUATIONS.md) never run the node: it reaches a broker outside WeManageIt.

## Limits and Errors

- An exchange or routing key is at most 255 bytes.
- An exchange that does not exist, or a message the broker refuses, fails the node; messages before it may have been published.

## Examples

**A job queue.** **Exchange** empty, **Routing key** `jobs`, **Message** empty. Each item goes to the `jobs` queue as JSON.

**Topic routing.** **Exchange** `events`, **Routing key** `order.{{ $json.status }}`. Queues bound with `order.*` get every order event.

---

[Flow Nodes](README.md) · [RabbitMQ Trigger](rabbitmq-trigger.md) · [Flows](../FLOWS.md)
