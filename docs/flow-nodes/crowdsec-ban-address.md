# CrowdSec: Ban Address

CrowdSec: Ban Address bans an address or a range with CrowdSec, the way **Ban Address** on the CrowdSec page does: for a while, with a reason, on the Servers and connections you choose. Use it to answer an alert or a webhook that names an attacker.

CrowdSec: Ban Address is an [infrastructure node](../FLOWS-WMI-NODES.md#approvals-on-every-run): every run asks for an Approval first, unless someone who may ban addresses let it [ban without one](#ban-without-an-approval).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Address (`address`) | The address, or a range (at most a /8 for IPv4 or a /16 for IPv6), often from an expression such as `{{ $json.fields.srcip }}`. | none |
| Servers (`servers`) | Servers that run CrowdSec, by name or ID. | none |
| Connections (`connections`) | CrowdSec connections with a machine login, by name or ID. Choose at least one Server or connection. | none |
| Duration (`duration`) | How long: `30m`, `4h` or `7d`, from 1 minute to 10 years. | `4h` |
| Type (`type`) | `ban`, `captcha` or `throttle`. | `ban` |
| Reason (`reason`) | One line of up to 200 characters, kept with the ban. | none |
| Wait until it finishes (`wait`) | Follow the ban to its end. Off carries on once it is asked for. | on |
| Ban Without an Approval (`unattended`) | Bans within the limits below run at once. See [Ban Without an Approval](#ban-without-an-approval). | off |
| Most Bans per Hour (`maxBansPerHour`) | From 1 to 1000, counted for this node over the last hour. Only with Ban Without an Approval, as the next three. | `10` |
| Longest Ban (`maxDuration`) | The longest ban allowed, from `1m` to `365d`. | `24h` |
| Allowed Types (`allowedTypes`) | One or more of `ban`, `captcha` and `throttle`. | `ban` |
| Allow Ranges (`allowRanges`) | Lets it ban ranges too. Off bans single addresses only. | off |
| Approvers (`approvers`) | The groups who may approve each run. | workspace admins |
| Wait for approval (seconds) (`approvalTimeout`) | From 60 seconds to 30 days. | `86400` (24 hours) |
| Not whoever started the run (`approverNotStarter`) | The person who started the run cannot approve it. | on |
| Require Recent Sign-In (`requireRecentSignIn`) | Always on and locked, as for every node that changes infrastructure. | on, locked |

Every parameter except Ban Without an Approval and its limits is evaluated for each input item, so one run can ban an address per item. Items that ask for the same ban share one.

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`: one item per input item, paired with it:

```json
{"ban": {"id": "<request ID>", "value": "203.0.113.7", "scope": "ip", "state": "done", "params": {"duration": "4h0m0s", "type": "ban", "reason": "Rule 5712"}, "steps": [{"kind": "connection", "id": "<ID>", "name": "Edge", "state": "done"}]}}
```

The Approval names every address, how long, where and why. Core checks each ban before asking, and bans only exactly what was approved. Each ban is a request on the CrowdSec page, audited as `crowdsec.ban` and `crowdsec.ban.run` like one made there, and each run as `flow.node.crowdsec.ban` with who approved it, or with `unattended` and who allowed it.

## Ban Without an Approval

By default a person approves every ban. When minutes matter, turn on **Ban Without an Approval** and set the limits. A ban within all of them runs at once. If any ban of a run is outside them, the whole node asks for an Approval as usual, and the run's log says why. So the settings for approvers still matter.

- **Who can turn it on.** An administrator in their own right: a role raised by delegation or a permission does not count, and AI clients and other Flows cannot save such a Flow. As any part of a Flow can change what it bans, that holds for every later save, and each save that changes the Flow's nodes or connections in any way needs a recent sign-in. Actions and sub-Flows it runs are saved on their own, so do not take the address from one that others can change. Activity records `flow.crowdsec.unattended.allow` with the limits, and `flow.crowdsec.unattended.stop` when it ends.
- **How long it lasts.** It covers the saved version of the Flow. A run that started before a newer save asks for an Approval, and so does every run once whoever last saved the Flow is disabled or loses the right. A Flow restored from the trash asks until someone saves it.
- **Where it applies.** Only in the Flow itself: test runs, calls by an AI Agent and runs as a sub-Flow always ask.
- **Your own address.** On the CrowdSec page, the address you are banning from is protected. A run has no such address, so nothing but the Never Ban list keeps your networks safe. The Builder warns when you turn this on while that list is empty: fill it first.
- **What still holds.** Protected addresses are never banned, the person the run acts as needs the same rights, and an approval of bans in the CrowdSec settings still comes before the ban.
- **How bans count.** A ban counts once, however many places it is made in and whether or not it succeeds. An hour's bans are counted for the node, so saving the Flow does not start over.

## Example: Ban the Source of an Alert

An alert that carries the attacker's address in its details, such as one a security plugin raises, can lead to a ban:

1. Make a Flow with a [Notification Event](notification-event.md) trigger.
2. Connect an [If](if.md) that goes on only when `{{ $json.action }}` is `open` and `{{ $json.fields.srcip }}` is not empty.
3. Connect **CrowdSec: Ban Address** to its true output: **Address** `{{ $json.fields.srcip }}`, **Reason** `{{ $json.title }}`, and the Servers or connections. The detail's name depends on what raised the alert; `srcip` is what the Wazuh plugin's **Wazuh Alert** uses.
4. In a [notification route](../NOTIFICATIONS.md#run-flow), match that alert type and add a **Run Flow** step with the Flow.

An attacker can choose what a log line says, and so what gets banned without an Approval. Match only rules whose address is the real other end of a connection, keep the duration short, and keep your own networks on the Never Ban list.

## Limits and Errors

- The person the run acts as needs the **Block and Unblock Addresses** right, and to be able to run things on each Server.
- The node fails before asking when an address is protected (the Never Ban list and WeManageIt's own addresses, or a range holding one), the address, duration or reason is not valid, or a chosen place cannot take the ban: CrowdSec does not run there, or the connection reads only. A run has no address of its own, so put yours on the Never Ban list.
- Banning in several places at once asks a person for a recent sign-in. The Approval, or whoever let the node ban without one, stands in for it, so that person must hold the **Block and Unblock Addresses** right too.
- When the CrowdSec settings ask for an approval of bans, that approval comes after the node's own: the node ends with `state` `approval`, and the ban runs once someone approves it.
- The node fails when the ban failed anywhere, naming where; other places keep it. It also fails while the same ban is still waiting or running.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [CrowdSec](../CROWDSEC.md#ban-and-unban)
