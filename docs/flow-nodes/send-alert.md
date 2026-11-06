# Send Alert

Send Alert sends an alert through the alert routing rules, or straight to chosen Alerters of any kind (Slack, Teams, PagerDuty, Opsgenie, ntfy, email, webhook and every other kind). It can also raise an alert that stays open until a later Send Alert resolves it. Use it to tell people what a Flow found, or to page someone while a problem lasts.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Send (`mode`) | `notify` sends once (recorded as resolved), `raise` opens an alert until a `resolve` with the same key closes it, `resolve` closes one. | `notify` |
| Alerters (`alerters`) | Enabled Alerters to send to, by ID or name. Empty uses the routing rules. | none |
| Level (`level`) | `info`, `warning` or `critical`. | `warning` |
| Title (`title`) | Up to 200 characters. Required unless resolving. | none |
| Message (`message`) | Markdown, under 10,000 characters. | none |
| Key (`key`) | Names a raised alert, so a later `resolve` closes it. Empty is the Flow and node. | none |
| Details (`details`) | Up to 50 fields, sent as text. | none |

## Input and Output

- **Inputs:** `main`.
- **Outputs:** `main`, one item per input item:

```json
{"mode": "raise", "key": "flow:disk-full-web", "alerters": [], "routed": true}
```

`alerters` lists the Alerters it went to straight, and `routed` is true when the routing rules chose them.

The node runs once per input item by default. Alerts from Flows have the type `flow`, so routing rules can select them. Their keys are kept under `flow:`, so a Flow can resolve only alerts Flows raised. Each alert carries the Flow, run and node as its source.

The alert API is for instance administrators, but a Flow run's own calls are let through, so the node sends whoever owns the run. When the owner is not an administrator, the keys are also kept under that Flow, so it can resolve only alerts it raised itself.

## Example

A Schedule-started Flow checks disk space. Below 10% free, Send Alert with **Send** `raise`, **Key** `disk-{{ $json.server }}`, **Level** `critical`; once space is back, another Send Alert with **Send** `resolve` and the same key closes it.

## Limits and Errors

- **Title** is required for `notify` and `raise`, at most 200 characters; keys are at most 400 characters.
- An Alerter that is not enabled, or does not exist, fails the node with *No enabled Alerter &lt;name&gt;*.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Alerts](../ALERTS.md)
