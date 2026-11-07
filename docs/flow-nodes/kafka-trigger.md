# Kafka Trigger

Kafka Trigger starts its Flow for each record on Kafka topics, reading them as a consumer group. It is a [listener trigger](../FLOWS.md#listener-triggers): once the Flow is saved, Core keeps a consumer connected to the cluster.

The cluster is a `kafka` Connection Resource, as for the [Kafka](kafka.md) node.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Kafka (slot `credential`) | Required. A `kafka` Connection Resource. | none |
| Topics (`topics`) | Required. The topics to read. | none |
| Consumer group (`group`) | Required. The group the trigger reads as. Kafka keeps the group's committed offsets; other consumers in the same group share the topics' partitions with it. | none |
| Start from (`startFrom`) | Where a group with no committed offset starts: `latest` (new records only) or `earliest` (the oldest record the topic keeps). | `latest` |
| Parse JSON (`parseJSON`) | Read records that hold JSON as JSON, rather than as text. | on |

## Input and Output

- **Inputs:** none.
- **Outputs:** `main`, with one item for each record: `{"topic", "partition", "offset", "key", "headers", "timestamp", "payload"}`. `key` is `null` for a record without one, `headers` maps each header's name to its value, and `timestamp` is in ISO form. A payload that is not UTF-8 text is `{"base64": "…"}`; one larger than 1 MiB is left out, with `payloadTooLarge: true` and its size in `payloadBytes`.

A test run from the Builder does not wait for a record: it gives one empty item. [Pin](../FLOWS-BUILDER.md) a sample record on the trigger to test the nodes after it.

## Delivery

The trigger commits a record's offset once its run is queued, one record at a time, so a record is run at least once. A record whose run could not be queued is not committed: the next connection reads it again. A run queued just before Core stops, whose commit did not reach the cluster, can run a second time; make the Flow safe to run twice for the same record where that matters, such as by keying on `topic`, `partition` and `offset`.

While all of the Flow's run slots are taken the trigger waits before starting the next run, and the records wait in Kafka. The trigger reads at most 4 MiB from a partition at a time.

Two Flows with the same consumer group share the topics' partitions, each getting some of the records. Give each Flow its own group to have each one get every record.

## Credentials, Permissions and Audit

- The consumer connects as whoever last saved the Flow, who needs **use** access to the resource and run access to the Flow. Each connection's use of the resource is audited once, as `credential.use`, and each run it starts writes `flow.run.start`.
- Core dials the brokers through its egress guard, as the Kafka node does, and hides the resource's password.

## Limits and Errors

- At least one topic, and a consumer group: letters, digits, `.`, `_` and `-`.
- The trigger starts at most 20 runs a second. A connection that fails, or a partition that reports an error, is opened again after a pause that doubles from one second to five minutes. Its state is at `GET /api/flows/{id}/nodes/{node}/listener`.

---

[Flow Nodes](README.md) · [Kafka](kafka.md) · [Listener Triggers](../FLOWS.md#listener-triggers)
