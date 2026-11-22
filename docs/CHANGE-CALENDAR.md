# Change Calendar

The Change Calendar shows every change WeManageIt made and every change it plans to make, next to the windows that govern them. **Freeze windows** hold changes back during busy or risky periods: they block them, hold them for an [Approval](APPROVALS.md), or let them through with a warning. An **emergency override** lifts a freeze for a while, with a reason, and is audited.

It lives in **Automation → Change Calendar**, with four tabs: **Calendar**, **Freeze Windows**, **Change Requests** and **Overrides**. Everything on it updates live.

## What counts as a change

Every execution WeManageIt starts passes one gate, whatever started it: a person, the API or CLI, a [Schedule](SCHEDULES.md), [GitOps automation](GITOPS-AUTOMATION.md), [vulnerability remediation](VULNERABILITIES.md), package updates or a [Runbook](RUNBOOKS.md). Each execution kind belongs to a class:

| Class | Examples |
| --- | --- |
| Deploys | Stack deploy, start, stop, down and Pull Images; Swarm and Git deploys; GitOps apply; container create and replace |
| Updates | Package updates, Proxmox updates, image pulls and prunes, plugin installs |
| Remediation | Vulnerability and compliance remediation |
| Restores | Backup restores and recoveries, Proxmox and Kubernetes restores |
| Automation | Actions, Procedures, Flows, Pipelines, edge jobs, container exec |
| Runbooks | Runbook steps marked as making a change, done by hand |
| Other | Proxmox operations and anything new not yet classified |

Scans, checks, validations, backups, restore tests and plans are not changes and are never held. An Action can be marked as not making changes (`PUT /api/changes/actions/{id}`); its runs are never held either.

What a change touches is worked out from the execution: the Stacks and Servers it names, the Server each Stack runs on, and the tags of those Servers.

## Freeze windows

A freeze window has:

- **When**: the same schedule as [planned maintenance](STATUS.md): once between two times, every week or month on chosen days, every few days, on a cron schedule, or on until turned off, in a time zone.
- **Scope**: everything, or chosen Servers, Stacks, Server tags and environments. An environment is a Server tag of the form `env:<name>`, so the environment `prod` covers Servers tagged `env:prod`.
- **Changes it holds**: the classes above. New freezes leave Restores out, so recovering from an incident is never blocked by accident.
- **Applies to**: every change, or automatic changes only (Schedules, automation, remediation, package runs), so people can still deploy by hand.
- **Mode**: **Block**, **Require Approval** or **Warn**. When several freezes hold a change, the strictest wins.
- **Automatic changes**: **Wait** until the freeze ends (the default) or **Skip** them. A waiting Schedule keeps its occurrence and runs once the freeze ends; package and remediation runs move to the next allowed window; a GitOps automation shows as waiting.
- **Approval**: who approves (roles, workspace groups), whether requesters may approve their own changes, how long a request waits and how long an approved change has to start.
- **Emergency override**: whether overrides are allowed, for how long at most, and whether they need an incident.

Administrators, and people with the **Change management** right, create, change, turn off, archive and restore freezes. Freezes are never deleted: archiving keeps them so the ledger keeps naming them.

When a freeze starts, an info alert of type `change_freeze` is raised and sent to Alerters; it resolves when the freeze ends.

## When a change is refused

A refused change answers **423** (`code: frozen`) when blocked, or **409** (`code: approval-required`) when it needs an approval, with the `decision`: the outcome, the freezes, when they end, the reason, whether the person may override, and the change itself. Anywhere in the app, a refusal opens a dialog that says why and offers what the freeze allows:

- **Request Approval** opens a change request with a reason (10 characters or more). Once approved in [Approvals](APPROVALS.md), the same change may be started **once** within the freeze's pass time.
- **Override Freeze** opens an emergency override for this change's Servers and Stacks and starts the change again.

Confirm dialogs for Stack actions show the freeze before you confirm, and Servers and Stacks show a **Frozen** chip while a freeze holds deploys to them. A banner across the app says when a freeze is on.

`POST /api/changes/check` previews the decision for a change without recording anything.

## Emergency overrides

An override lifts the blocking freezes it names (or every blocking freeze on now that overlaps its scope) for up to the freezes' longest override, 60 minutes by default. It needs a reason, redacted like all text that may hold secrets, and an incident when a freeze requires one. Every override is audited, raised as a warning alert of type `change_freeze`, noted on the incident's timeline, and listed under **Overrides** with the changes made under it. Revoking it ends it at once.

Administrators open overrides, unless duties are separated: then only people with the **Freeze override** right may, administrators included.

## Scripts on Server hosts

A [Script on Server hosts](ACTIONS.md#approval-and-run-without-approval) is an Automation change on every Server it targets. The gate is asked when the run starts, before its Approval opens, so a freeze refuses it before anyone is asked, and again when the Approval is given, so a freeze that began while it waited still applies (the run then fails with the freeze's reason). **Run Without Approval** skips the Approval, never the gate.

## Runbooks

Starting a Runbook run is refused only by blocking freezes. A step done by hand that makes a change asks the gate when it is marked done; Run Action, Run Procedure and Run Flow steps are held by the gate when their execution starts, so an approval is asked for once.

## The calendar

The calendar has **Month**, **Week**, **Day** and **Agenda** views, filtered by class, and shows:

- past changes from the ledger, with who made them and whether they were allowed, warned, approved, overridden, blocked, deferred or skipped, linked to their execution or Runbook run;
- planned changes: Schedules, package and remediation runs waiting for a window, waiting GitOps automations and open Runbook runs, each with what a freeze will do to it;
- freeze occurrences, and the maintenance and allow windows of package updates, Proxmox updates, vulnerability remediation, GitOps automation and planned maintenance;
- change requests and overrides.

Change requests and overrides are numbered across the instance: a request is `CHG-<n>` in Approvals and an override `OVR-<n>` in its alert, and both show as `#<n>` on their tabs.

Changes touching Servers or Stacks you cannot read are left out. The ledger outlives execution retention.

## API

| Method and path | What it does |
| --- | --- |
| `GET /api/changes/freezes` | Freeze windows (`archived=true` for archived ones), with `on`, `current` and `next` |
| `GET /api/changes/freezes/active` | Freezes on now that reach what you may read |
| `GET /api/changes/freezes/{id}` | One freeze window |
| `POST /api/changes/freezes`, `PUT /api/changes/freezes/{id}` | Create and save (version required) |
| `POST /api/changes/freezes/{id}/archive`, `/restore` | Archive and restore |
| `POST /api/changes/check` | Preview a decision |
| `GET /api/changes/calendar` | The calendar for `from` to `to` (at most 92 days) |
| `GET /api/changes/events` | The ledger, newest first |
| `GET /api/changes/requests`, `POST /api/changes/requests`, `POST /api/changes/requests/{id}/cancel` | Change requests |
| `GET /api/changes/overrides`, `POST /api/changes/overrides`, `POST /api/changes/overrides/{id}/revoke` | Overrides |
| `PUT /api/changes/actions/{id}` | Whether an Action makes changes |

## Not included yet

- An iCal feed of the calendar.
- Freezes managed by workspace members for their own workspace.
