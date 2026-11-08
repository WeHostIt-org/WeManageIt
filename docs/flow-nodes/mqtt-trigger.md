# MQTT Trigger

MQTT Trigger starts its Flow for each message on MQTT topics. It is a [listener trigger](../FLOWS.md#listener-triggers): once the Flow is saved, Core keeps a subscription open to the broker.

The broker is an `mqtt` Connection Resource, as for the [MQTT](mqtt.md) node.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| MQTT broker (slot `credential`) | Required. An `mqtt` Connection Resource. | none |
| Topics (`topics`) | Required. Up to 50 topic filters. `+` stands for one level and `#`, as the last level, for all the levels below, such as `sensors/+/temperature` or `alerts/#`. | none |
| QoS (`qos`) | The most the broker uses to send the messages: `0`, `1` or `2`. A message comes at the lower of this and the QoS it was published with. | `1` |
| Parse JSON (`parseJSON`) | Read messages that hold JSON as JSON, rather than as text. | on |

## Input and Output

- **Inputs:** none.
- **Outputs:** `main`, with one item for each message: `{"topic", "payload", "qos", "retained", "duplicate"}`. `retained` is `true` for a topic's retained message, sent when the trigger subscribes; `duplicate` for a message the broker sent before. A payload that is not UTF-8 text is `{"base64": "…"}`; one larger than 1 MiB is left out, with `payloadTooLarge: true` and its size in `payloadBytes`.

A test run from the Builder does not wait for a message: it gives one empty item. [Pin](../FLOWS-BUILDER.md) a sample message on the trigger to test the nodes after it.

## Delivery

The trigger keeps a persistent session (a fixed client ID for the trigger node, without a clean session), so the broker keeps its subscriptions and its QoS 1 and 2 messages while the trigger is reconnecting or Core is restarting, as far as the broker's own limits allow. QoS 0 messages sent while it is away are lost. After **Topics** is edited, messages for filters the session still holds from before are acknowledged and dropped. A removed trigger's session stays on the broker until the broker expires it.

The trigger acknowledges a message once its run is queued, so a QoS 1 or 2 message is run at least once. A message whose run could not be queued is not acknowledged: the trigger reconnects and the broker sends it again. A run queued just before the connection broke can run a second time, with `duplicate` set.

While all of the Flow's run slots are taken the trigger waits before starting the next run. It holds up to 100 messages; past that it stops reading from the broker, which may close the connection when its keep-alive runs out, and the trigger reconnects.

## Credentials, Permissions and Audit

- The subscription connects as whoever last saved the Flow, who needs **use** access to the resource and run access to the Flow. Each connection's use of the resource is audited once, as `credential.use`, and each run it starts writes `flow.run.start`.
- Core dials the broker through its egress guard, as the MQTT node does, and hides the resource's password.

## Limits and Errors

- A filter the broker refuses, such as one its access rules deny, ends the connection with the broker's code.
- The trigger starts at most 20 runs a second. A connection that fails or is lost is opened again after a pause that doubles from one second to five minutes. Its state is at `GET /api/flows/{id}/nodes/{node}/listener`.

---

[Flow Nodes](README.md) · [MQTT](mqtt.md) · [Listener Triggers](../FLOWS.md#listener-triggers)
