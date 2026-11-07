# Schedule

Schedule starts a run on a timetable: every few minutes, hours, days or months, on chosen days of the week, or by a cron expression, in a time zone you choose, until an optional end date. Use it for Flows that should run on their own, such as a nightly report or a cleanup every 15 minutes.

The node owns a [Schedule](../SCHEDULES.md#schedules-owned-by-flows). Saving the Flow creates or updates it, and deleting the node or the Flow removes it. A disabled node keeps its Schedule but turns it off. There is no separate switch: what is saved is what runs.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Repeat (`repeat`) | `interval`: the fields below. `cron`: a cron expression. | `interval` |
| Every (`interval`) | With `interval`: `minutes`, `hours`, `days`, `weeks` or `months`. | `days` |
| How many (`every`) | Every this many minutes (1–59), hours (1–23), days (1–31) or months (1–12). Weeks are always every week. | `1` |
| At minute (`minute`) | With `hours`: the minute past the hour, 0–59. | `0` |
| At time (`time`) | With `days`, `weeks` and `months`: the time of day, `HH:MM`. | `02:00` |
| On (`weekdays`) | With `weeks`: one or more of `sun`, `mon`, `tue`, `wed`, `thu`, `fri`, `sat`. | `["mon"]` |
| On day (`dayOfMonth`) | With `months`: the day of the month, 1–31. A month without that day is skipped. | `1` |
| Cron expression (`expression`) | With `cron`: five fields (minute, hour, day of month, month, day of week), as for [Schedules](../SCHEDULES.md#configuration). | `0 2 * * *` |
| Time zone (`timezone`) | An IANA name, such as `Europe/London`. A new node in the Builder starts with your browser's. | `UTC` |
| End date (`endAt`) | Optional. A local date and time in the node's time zone (`2026-12-31T23:59`), or an RFC 3339 time. Nothing runs after it, and the Schedule turns itself off. | none |
| Missed runs (`missed`) | `skip`: an occurrence missed while Core was down or jobs were paused is skipped. `once`: one run catches up. | `skip` |

Each interval is saved as a cron expression; the Schedule shows it. For example, every 15 minutes is `*/15 * * * *`, and Monday and Friday at 09:30 is `30 9 * * 1,5`.

In the Builder, the node's panel shows whether its Schedule is active, when it runs next and as whom, the next five runs, and a link to **Schedules**. The canvas shows a summary under the node, such as *Every day at 02:00 · Europe/London*.

## Who It Runs As

Runs act as whoever last saved the Flow, who needs run access to it ([Who a Run Acts As](../FLOWS.md#who-a-run-acts-as)). If they lose it, the occurrence is recorded as **Blocked**, the audit log records `flow.run.blocked`, and the node's panel says so. Saving the Flow again makes the person saving it the owner.

## Input and Output

- **Inputs:** none.
- **Outputs:** `main`, with one item for the occurrence:

| Field | Is |
|---|---|
| `scheduledFor` | When the occurrence was due, RFC 3339 in UTC. |
| `firedAt` | When the run was started, RFC 3339 in UTC. |
| `timezone` | The node's time zone. |
| `readable` | The due time in that zone, such as `Monday 7 January 2030, 02:00`. |
| `year`, `month`, `day`, `hour`, `minute` | The due time's parts in that zone. |
| `weekday` | The due day's name in English, such as `Monday`. |

A test run, or a run started from **Run**, gets an item for the current time.

## Example

A node with **Every** `weeks`, **On** `mon` and **At time** `07:00` in `Europe/London` gives each Monday's run:

```json
{"scheduledFor": "2030-01-07T07:00:00Z", "firedAt": "2030-01-07T07:00:02Z", "timezone": "Europe/London",
 "readable": "Monday 7 January 2030, 07:00", "year": 2030, "month": 1, "day": 7, "hour": 7, "minute": 0, "weekday": "Monday"}
```

## Limits

- The shortest interval is a minute, and runs start within a few seconds of the due time ([Execution behavior](../SCHEDULES.md#execution-behavior)).
- Overlaps are skipped: an occurrence due while the Flow is still running from the last one is recorded as skipped.
- A Flow can have several Schedule nodes; each has its own Schedule, named after the Flow and the node.
- Importing from n8n converts Schedule Trigger, Cron and Interval nodes to this node ([Import From n8n](../FLOWS.md#import-from-n8n)).
