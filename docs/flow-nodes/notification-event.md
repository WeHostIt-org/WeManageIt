# Notification Event

Notification Event starts its Flow when a [notification route](../NOTIFICATIONS.md#run-flow)'s **Run Flow** step names the Flow. Use it for what a route cannot express on its own: open a ticket in another system, run a Procedure for a failed backup, or enrich an event before sending it on.

## Parameters

None. The route chooses which events reach the Flow, with its Match and steps.

## Input and Output

- **Inputs:** none.
- **Outputs:** `main`, with one item: the event as route templates read it, `type`, `severity` (`info`, `warning` or `critical`), `action` (`open`, `update`, `resolve` or `event`), `title`, `body`, `link`, `dedupKey`, `subject` (`kind`, `id`, `name`, `environmentId`), `fields`, `source` (`id`, `name`) and `receivedAt`, with `at` (when the Flow started, in UTC) added.

The Flow's saved version is what starts; save the Flow for a change to take effect. The run acts as whoever last saved the Flow, who must still be active with run access to it; otherwise the step is marked failed on the event's trace.

## Limits and Errors

- The trigger's panel in the builder lists the routes whose Run Flow step starts the Flow (**Used by**).
- A Flow needs one enabled Notification Event trigger; a Run Flow step naming a Flow without one fails on the trace.
- Events a Flow's run raised (its alerts and its own executions ending) do not start Flows, and Run Flow steps start one Flow at most 30 times a minute.

---

[Flow Nodes](README.md) · [Notifications](../NOTIFICATIONS.md#run-flow) · [Flows](../FLOWS.md)
