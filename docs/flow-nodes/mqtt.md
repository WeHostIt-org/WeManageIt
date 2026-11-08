# MQTT

MQTT publishes each item as a message to a topic of an MQTT broker, such as Mosquitto, EMQX or HiveMQ. Use it to send commands and state to devices and the systems that follow them. To start a Flow for each message on a topic, use [MQTT Trigger](mqtt-trigger.md).

The broker is a Connection Resource of the workspace, of type `mqtt`: host, port, user, password and TLS. Pick it in the node's **MQTT broker** slot. See [Connection Resources](../AUTOMATION-RESOURCES.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| MQTT broker (slot `credential`) | Required. An `mqtt` Connection Resource you may use. | none |
| Topic (`topic`) | Required. The topic, such as `sites/{{ $json.site }}/status`. No wildcards: `+` and `#` are for subscribing. | none |
| Message (`message`) | Text is sent as it is, other values as JSON, and `{"base64": "…"}` as its bytes. Empty sends the item as JSON. | none |
| QoS (`qos`) | `0` (at most once), `1` (at least once) or `2` (exactly once). | `1` |
| Retain (`retain`) | The broker keeps the message as the topic's last, and sends it to each new subscriber. | off |
| Timeout (seconds) (`timeout`) | For the whole node run, 1 to 300. | `30` |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`, with one item for each message: `{"topic", "qos", "retained"}`, paired with the input item it came from.

The node publishes one message for each input item, on one connection with a clean session, and waits until the broker acknowledges each one at QoS 1 and 2; a QoS 0 message is done once sent. With no input items it publishes one message of an empty item. A message is at most 1 MiB.

## Credentials, Permissions and Audit

- Core opens the resource for the run as whoever the run acts as (see [Who a Run Acts As](../FLOWS.md#who-a-run-acts-as)), who needs **use** access to it.
- It connects with MQTT 3.1.1, with the resource's user and password when it has a user. With **TLS** on, it connects over TLS 1.2 or later and checks the broker's certificate; brokers usually listen for TLS on port 8883.
- Core dials the broker through its egress guard: cloud metadata addresses are always refused, and private, loopback and link-local addresses unless an instance administrator saved the resource or allowed the host in **Settings → Flows**.
- The resource's password is hidden in the run's records and output, and never reaches items or expressions. The node's client ID is `wmi-` and random letters.
- Each node run's use of the resource is audited once, as `credential.use`, and writes `flow.node.mqtt.publish`, with the resource and how many messages were published and failed.
- [Evaluations](../FLOW-EVALUATIONS.md) never run the node: it reaches a broker outside WeManageIt.

## Limits and Errors

- A message the broker does not acknowledge in time fails the node, saying how many were published.
- MQTT 3.1.1 brokers do not tell a client that they dropped a message it may not publish: check the broker's access rules when nothing arrives.

## Examples

**Switch a device.** **Topic** `devices/{{ $json.device }}/set`, **Message** `{"power": "off"}` as JSON, **QoS** `1`.

**Publish a site's status.** **Topic** `sites/{{ $json.site }}/status`, **Message** empty, **Retain** on. New dashboards that subscribe get the last status at once.

---

[Flow Nodes](README.md) · [MQTT Trigger](mqtt-trigger.md) · [Flows](../FLOWS.md)
