# WeManageIt Event

WeManageIt Event starts its Flow when one of the events it lists happens in WeManageIt, such as an incident opening, an alert resolving or a Stack deploying. Use it to react to WeManageIt itself: page someone, open a Runbook run, or record what changed.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Events (`events`) | The events that start the Flow; see the list in [WeManageIt Nodes](../FLOWS-WMI-NODES.md#wemanageit-event-trigger). | none |
| Severity at most (`severity`) | Incidents only: start only for incidents this severe or more, where 1 is the most severe. | none |
| Only when (`match`) | Fields the event must have, such as `{"stack": "web*"}`. A trailing `*` matches any ending. | none |
| Condition (`condition`) | An expression on the event's item; the Flow starts only when it is true, such as `{{ $json.level === "critical" }}`. | none |

## Input and Output

- **Inputs:** none.
- **Outputs:** `main`, with one item: the event's fields, with `event` (its type) and `at` (when it was passed to the Flow, in UTC) added. With **Severity at most** set, an event without a severity does not start the Flow.

The Flow's saved version is what listens; save the Flow for a change to take effect. The run acts as whoever last saved the Flow, who must still be active with run access to it and able to read what the event is about; otherwise the event is skipped.

## Limits and Errors

- At least one event, from the list; **Only when** must be fields and values, and **Condition** a valid expression.
- An event that a Flow's run caused does not start that Flow again. Chains of Flows starting each other stop after 5 runs, and each Flow takes at most 20 events a second.

---

[Flow Nodes](README.md) · [WeManageIt Nodes](../FLOWS-WMI-NODES.md) · [Flows](../FLOWS.md)
