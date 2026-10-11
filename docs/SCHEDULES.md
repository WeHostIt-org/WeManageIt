# Scheduled automation

Administrators can schedule saved Procedures and [Flows](FLOWS.md) from **Schedules**. This implements WMI-0170, WMI-0172 and WMI-0174. Scripting Actions, built-in image update checks and automated backups remain separate work (WMI-0171 and WMI-0173).

A Schedule lives in its Procedure's or Flow's [automation workspace](WORKSPACES.md); **Schedules** offers the selected workspace's Procedures and Flows. A Flow runs with its inputs' defaults, so a Flow with required inputs that have no default fails to start, and the occurrence is recorded as failed. Deleting a Schedule moves it to the trash; a restored Schedule comes back disabled.

## Configuration

Choose a Procedure or Flow, a five-field cron expression, an IANA timezone and a missed-run policy. The editor previews five upcoming occurrences with timezone offsets. Expressions support lists, ranges, steps and named months/weekdays using [robfig/cron](https://pkg.go.dev/github.com/robfig/cron/v3); seconds, descriptors such as `@daily`, embedded timezone prefixes and the machine-dependent `Local` timezone are rejected. `0 2 * * *` runs daily at 02:00 in the selected timezone. When both day-of-month and day-of-week are restricted, either matching field can trigger a run.

Timezone data is embedded in the server binary. Nonexistent local times during a spring DST transition are skipped. A repeated local time during the autumn transition can trigger twice, at different UTC instants. These are distinct occurrences, subject to the overlap policy.

The last administrator to save or enable a schedule becomes its execution owner. Each run checks that the owner is still active and an administrator; Jobs and Procedures also recheck authorization during execution. Another administrator can take ownership by saving the schedule.

## Execution behavior

- The scheduler checks persisted cursors every five seconds, up to 100 due schedules per poll. Each poll has a 30-second bound. This is not a real-time scheduling guarantee.
- **Skip missed runs** accepts occurrences less than one minute late. Older occurrences are recorded as skipped and the cursor advances to the next future time.
- **Run once to catch up** submits one run covering the missed interval, then advances to the next future time. It never replays every missed occurrence. History records the oldest unconsumed due time for the consolidated interval.
- **Skip overlaps** is fixed for this first version. A pending or running job for the same Procedure or Flow prevents submission, even if it came from another schedule, a manual run or a webhook. The skipped occurrence is recorded and is not retried. Child resource conflicts retain the existing Procedures behavior.
- Pausing the Jobs queue also pauses scheduled submission without advancing schedule cursors. Resuming applies each missed-run policy. Disabling a schedule prevents future submissions. Saving any edit or re-enabling it resets its cursor from the save time; it does not catch up the disabled interval.
- Each occurrence resolves the current Procedure definition, expands its targets and captures encrypted input snapshots through the existing Procedures/Jobs system. An edit during preparation is retried with a fresh snapshot; a Procedure edit after enqueue but before execution fails that queued run under existing stale-version rules.
- A database transaction records the job, occurrence, audit event and next cursor together. Row locking and unique occurrence constraints prevent duplicate submissions by concurrent pollers. A database failure rolls back all of these, allowing a later poll to retry. This guarantees atomic submission, not exactly-once external side effects.
- Preparation failures and blocked owners are recorded without exposing raw errors or credentials. They consume the occurrence and advance to the next future time. Fix the definition or owner before the next run.
- Restart preserves pending jobs and schedule cursors. Interrupted jobs follow the existing Jobs recovery rules and are never automatically replayed. An unsubmitted due occurrence uses the missed-run policy.
- Deleting a schedule removes its occurrence history; ordinary Jobs history remains. Disabling, editing or deleting a schedule does not cancel already accepted jobs. Cancel those in Executions. A referenced Procedure cannot be deleted until its schedules are deleted.

## API

All endpoints require an administrator session/API key. Mutations require `X-WMI-Request: 1`.

| Route | Purpose |
| --- | --- |
| `GET /api/schedules` | Definitions, owner, version and next cursor |
| `POST /api/schedules` | Create a schedule |
| `PUT /api/schedules/{id}` | Update with the current version; resets cursor and owner |
| `DELETE /api/schedules/{id}` | Move to the workspace's trash with `{"version":1}` |
| `POST /api/schedules/preview` | Five upcoming times for `{"expression":"0 2 * * *","timezone":"America/Toronto"}` |
| `GET /api/schedules/{id}/history` | Latest 100 recorded occurrences with linked job ID and current state |

Create/update body:

```json
{
  "name": "Nightly refresh",
  "procedureId": "EXISTING-PROCEDURE-UUID",
  "expression": "0 2 * * *",
  "timezone": "America/Toronto",
  "missedPolicy": "skip",
  "enabled": true,
  "version": 1
}
```

The version is required to update; it is ignored on creation. History retains all occurrences in storage and exposes the latest 100; retention/pruning and history pagination are not included in this first version. Disabled schedules return their saved cursor, which is not an active execution promise.

## Verification

Go tests cover cron/DST semantics, concurrent polls, persistence, atomic rollback, missed runs, pause/resume, overlap, revoked/demoted owners, stale snapshots, encryption, validation and administrator-only APIs. The browser test `npm run test:schedules` covers creation, editing, preview validation, enable/disable, history, persistence after reload, deletion and desktop/mobile layout. It uses a disposable workspace with its queue paused and performs no live Docker work. Use the same environment variables as the Procedures browser test in [PROCEDURES.md](PROCEDURES.md).

Live acceptance remains SA-LIVE: run scheduled Procedures against real hosts, check application restart and pause/resume behavior, and confirm the selected timezone with deployed system clocks. See [VERIFICATION.md](VERIFICATION.md).
