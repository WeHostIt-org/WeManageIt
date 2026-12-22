# Scheduled automation

Administrators, and workspace Developers and admins for the Flows they can edit, schedule saved Procedures, [Flows](FLOWS.md) and [Actions](ACTIONS.md) from **Automation → Schedules**, repeating or once. A Flow can also schedule itself with a [Schedule node](flow-nodes/schedule.md). This implements WMI-0170, WMI-0172 and WMI-0174, and the Windmill schedules and polling section. [Image update](IMAGE-UPDATES.md) checks and [backup policies](BACKUP-POLICIES.md) have their own timing; backup policies and database backups create Procedures and Schedules for it.

A Schedule lives in its target's [automation workspace](WORKSPACES.md); **Schedules** offers the selected workspace's Procedures, Flows and Actions. Deleting a Schedule moves it to the trash; a restored Schedule comes back disabled.

## Flows and Actions

- **Arguments:** each Schedule of a Flow or Action has its own arguments, filled in a form generated from the target's inputs (or as JSON). Missing values take the inputs' defaults. A run whose arguments don't fit the inputs fails to start, and the occurrence is recorded as failed. Procedures take no arguments.
- **Primary Schedule:** one Schedule of a Flow or Action can be its primary one. The Action's page and the Flow's **Runs** tab list the item's Schedules, the primary one first, and add, edit and delete them there.
- **Durable workflows:** a Schedule of a [durable workflow](ACTIONS.md#durable-workflows) Action starts a workflow run, which is followed until it ends.
- **Scripts on Server hosts:** each occurrence of a Schedule of a [Script on Server hosts](ACTIONS.md#scripts-on-server-hosts) starts one run that fans out to its Servers. It waits for its own [Approval](APPROVALS.md#scripts-on-server-hosts) unless **Run Without Approval** covers the deployed version, and then starts on its Servers. The occurrence's history and the **Timeline** show how its Servers went (*5 Succeeded, 1 Failed, 1 Offline*, or *Waiting for Approval*); a Server that failed or stayed offline fails the occurrence and runs **On failure**. The owner must be an instance administrator with manage access to every target. The occurrence is recorded with the run in one transaction, so it starts once however many Cores poll; a run still waiting for its Approval does not hold back the next occurrence, while a Server still running the script from an earlier occurrence is skipped for it. HTTP routes, triggers and handlers that run such a script always wait for an Approval.

## Once

**Once** runs at a chosen date and time, then the Schedule is disabled. The missed-run policy applies when Core was down at that time.

## Checks and polling

**Check before running** names an Action that runs before each occurrence. It receives `state` (what it returned as its state last time, or null), `scheduledFor` and `schedule`, when its inputs declare them. Its result decides what happens:

| Result | Effect |
|---|---|
| `false` | The occurrence is skipped ("The check returned false"). |
| A list, or `{"items": [...], "state": ...}` | One run per item, up to 20, with the item's fields added to the arguments (or `item` for values that are not objects). An empty list skips. The state is kept for the next check (the list itself when no state is given). |
| Anything else | One run with the Schedule's arguments. |

This makes polling Schedules: the check reads an external system, returns only what is new since its state, and the target runs once per new item. A failed check counts as a failed occurrence. Editing the check resets the state.

## Error and recovery handlers

- **On failure** names an Action that runs after an occurrence fails: its run fails, a check fails, or it cannot start. It receives `error`, `failures` (in a row), `schedule`, `scheduleId`, `scheduledFor` and `jobs`, when declared.
- **On recovery** runs after the first success that follows failures, with `failures`.

Handlers run as the Schedule's owner and appear in the occurrence's history (**View Handler**). Schedules show how many occurrences failed in a row.

## Building a timetable

The editor builds the cron expression from a frequency: every few minutes, every hour at a minute, every day, chosen weekdays or a day of the month at a time. The expression stays visible and editable; editing it by hand switches to **Custom cron**, and expressions the builder can read switch back.

## Timeline

**Timeline** shows past occurrences with their outcomes and upcoming ones together, in time order and by day, for 24 hours, 3 days or 7 days before and after now. The line above the runs names the timezone their times are shown in: the one chosen in your [date and time settings](DATE-TIME.md), not each Schedule's own.

## Configuration

Choose a Procedure, Flow or Action, a five-field cron expression, an IANA timezone and a missed-run policy. The editor previews five upcoming occurrences with timezone offsets. Expressions support lists, ranges, steps and named months/weekdays using [robfig/cron](https://pkg.go.dev/github.com/robfig/cron/v3); seconds, descriptors such as `@daily`, embedded timezone prefixes and the machine-dependent `Local` timezone are rejected. `0 2 * * *` runs daily at 02:00 in the selected timezone. When both day-of-month and day-of-week are restricted, either matching field can trigger a run.

Timezone data is embedded in the server binary. Nonexistent local times during a spring DST transition are skipped. A repeated local time during the autumn transition can trigger twice, at different UTC instants. These are distinct occurrences, subject to the overlap policy.

The last person to save or enable a schedule becomes its execution owner, and its runs act as them ([Who a Run Acts As](FLOWS.md#who-a-run-acts-as)). Each occurrence checks that the owner is still active and may still run the target (and the check and handler Actions); an owner who is not an administrator is raised for that one item only (`flow:<id>:execute` or `action:<id>:execute`), which Jobs checks again before every execution. An owner who has lost access gets a **Blocked** occurrence, audited as `flow.run.blocked` for Flows; saving the schedule again makes the person saving it the owner.

## Who Can Schedule

| | Administrators | Workspace admins and Developers | Operators and Viewers |
|---|---|---|---|
| See the workspace's Schedules, their history and the timeline | Yes | Yes | Yes |
| Create, change, enable and delete Schedules of Flows | Yes | The Flows they can edit | No |
| Schedules of Actions | Yes | The Actions they can edit, with checks and handlers they can run | No |
| Schedules of Procedures | Yes | No | No |

People in no workspace get 403. In the app, **Schedules** shows in the sidebar for everyone in a workspace; below Developer it is read-only.

## Schedules Owned by Flows

A Flow's [Schedule nodes](flow-nodes/schedule.md) each own a Schedule, named after the Flow and the node (*Rotate Logs: Nightly*). Saving the Flow creates or updates them in the same transaction, with the saver as owner; a disabled node turns its Schedule off, an end date turns it off once passed, and removing the node or deleting the Flow removes it. They change only in the Flow: `PUT` and `DELETE` answer 409, and the list shows them with **Flow Trigger** and **Open in Flow** instead of Edit and Delete. `nodeId` and `endsAt` in the API mark them.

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
- A Schedule a Flow's Schedule node owns is removed with the node or the Flow; other Schedules keep the Flow from being deleted.
- Deleting a schedule removes its occurrence history; ordinary Jobs history remains. Disabling, editing or deleting a schedule does not cancel already accepted jobs. Cancel those in Executions. A referenced Procedure cannot be deleted until its schedules are deleted.

## API

Endpoints follow [Who Can Schedule](#who-can-schedule): lists, history, the timeline and previews for anyone in a workspace (filtered to what they may read), changes as above. Mutations require `X-WMI-Request: 1`.

| Route | Purpose |
| --- | --- |
| `GET /api/schedules` | Definitions, owner, version and next cursor; `workspace` filters, `target=action:<id>` (or `flow:`, `procedure:`) lists one item's, primary first |
| `POST /api/schedules` | Create a schedule |
| `PUT /api/schedules/{id}` | Update with the current version; resets cursor and owner |
| `DELETE /api/schedules/{id}` | Move to the workspace's trash with `{"version":1}` |
| `POST /api/schedules/preview` | Five upcoming times for `{"expression":"0 2 * * *","timezone":"America/Toronto"}` |
| `GET /api/schedules/{id}/history` | Latest 100 recorded occurrences with their runs, check, handler and how the runs ended (`runState`) |
| `GET /api/schedules/timeline?hours=24` | Past and upcoming occurrences of every enabled Schedule, in time order |

Create/update body:

```json
{
  "name": "Nightly refresh",
  "actionId": "EXISTING-ACTION-UUID",
  "kind": "cron",
  "expression": "0 2 * * *",
  "timezone": "America/Toronto",
  "missedPolicy": "skip",
  "enabled": true,
  "args": { "region": "eu-west" },
  "primary": true,
  "checkActionId": "",
  "errorHandlerId": "NOTIFY-ACTION-UUID",
  "recoveryHandlerId": "",
  "version": 1
}
```

Give one of `procedureId`, `flowId` or `actionId`. A one-time Schedule has `"kind": "once"` and `runAt` instead of an expression. The version is required to update; it is ignored on creation. History retains all occurrences in storage and exposes the latest 100; retention/pruning and history pagination are not included in this first version. Disabled schedules return their saved cursor, which is not an active execution promise.

## Verification

Go tests cover cron/DST semantics, concurrent polls, persistence, atomic rollback, missed runs, pause/resume, overlap, revoked/demoted owners, stale snapshots, encryption, validation and administrator-only APIs. `internal/server` `TestFlowScheduleNodes` covers Schedules owned by Flows, owner-scoped runs and who can schedule ([Flows: Verification](FLOWS.md#verification)). `internal/server` `TestScheduleRunnables` runs Schedules of Actions with real Deno: arguments, a one-time run, primary Schedules, a polling check with state, error and recovery handlers, a durable workflow and the timeline. `npm run test:schedule-runnables` covers the builder, arguments, primary Schedules, handlers, a one-time Schedule, the timeline and an Action's Schedules in the browser. The browser test `npm run test:schedules` covers creation, editing, preview validation, enable/disable, history, persistence after reload, deletion and desktop/mobile layout. It uses a disposable workspace with its queue paused and performs no live Docker work. Use the same environment variables as the Procedures browser test in [PROCEDURES.md](PROCEDURES.md).

Live acceptance remains SA-LIVE: run scheduled Procedures against real hosts, check application restart and pause/resume behavior, and confirm the selected timezone with deployed system clocks. See [VERIFICATION.md](VERIFICATION.md).

## Desktop app

The desktop app shows Schedules and the Timeline as the web does: New Schedule, Edit (with the cron builder and the next five runs), History and Enable or Disable are native. Deleting a schedule opens the browser.
