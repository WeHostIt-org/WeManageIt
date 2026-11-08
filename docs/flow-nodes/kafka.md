# Kafka

Kafka sends each item as a record to a Kafka topic, with a key and headers. Use it to hand events to other systems that read the topic. To start a Flow for each record on a topic, use [Kafka Trigger](kafka-trigger.md).

The cluster is a Connection Resource of the workspace, of type `kafka`: its brokers, SASL mechanism, user, password and TLS. Pick it in the node's **Kafka** slot. See [Connection Resources](../AUTOMATION-RESOURCES.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Kafka (slot `credential`) | Required. A `kafka` Connection Resource you may use. | none |
| Topic (`topic`) | Required. The topic, such as `orders` or `{{ $json.topic }}`: letters, digits, `.`, `_` and `-`. | none |
| Message (`message`) | Text is sent as it is, other values as JSON, and `{"base64": "…"}` as its bytes. Empty sends the item as JSON. | none |
| Key (`key`) | The record's key, such as `{{ $json.customer }}`. Records with the same key go to the same partition, in order. Empty sends no key. | none |
| Headers (`headers`) | Rows of `{name, value}`, sent as the record's headers. | none |
| Timeout (seconds) (`timeout`) | For the whole node run, 1 to 300. | `30` |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`, with one item for each record sent: `{"topic", "partition", "offset"}`, paired with the input item it came from.

The node sends one record for each input item, all in one batch, and waits for every in-sync replica to acknowledge them (`acks=all`). With no input items it sends one record of an empty item. A record is at most about 1 MiB; brokers may set a lower `max.message.bytes`.

## Credentials, Permissions and Audit

- Core opens the resource for the run as whoever the run acts as (see [Who a Run Acts As](../FLOWS.md#who-a-run-acts-as)), who needs **use** access to it.
- **Brokers** is a list of `host:port`, separated by commas; a broker without a port uses `9092`. **SASL** is `none`, `plain`, `scram-sha-256` or `scram-sha-512`, with the resource's user and password. With **TLS** on, Core connects over TLS 1.2 or later and checks each broker's certificate.
- Core dials the brokers through its egress guard: cloud metadata addresses are always refused, and private, loopback and link-local addresses unless an instance administrator saved the resource or allowed every broker's host in **Settings → Flows**.
- The resource's password is hidden in the run's records and output, and never reaches items or expressions. Core connects with the client ID `wemanageit-flows`.
- Each node run's use of the resource is audited once, as `credential.use`, and writes `flow.node.kafka.produce`, with the resource and how many records were sent and failed.
- [Evaluations](../FLOW-EVALUATIONS.md) never run the node: it reaches a cluster outside WeManageIt.

## Limits and Errors

- A record the brokers refuse fails the node, saying how many of the records were sent; the others may have been sent.
- A topic that does not exist fails unless the brokers create topics on first use.

## Examples

**An event per order.** **Topic** `orders`, **Key** `{{ $json.id }}`, **Headers** `source` = `wemanageit`. Each order item becomes a JSON record keyed by its ID.

---

[Flow Nodes](README.md) · [Kafka Trigger](kafka-trigger.md) · [Flows](../FLOWS.md)
