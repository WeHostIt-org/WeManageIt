# Change Calendar

The Change Calendar shows every change WeManageIt made and every change it plans to make, next to the windows that govern them. **Freeze windows** hold changes back during busy or risky periods: they block them, hold them for an [Approval](APPROVALS.md), or let them through with a warning. An **emergency override** lifts a freeze for a while, with a reason, and is audited.

It lives in **Automation → Change Calendar**, with four tabs: **Calendar**, **Freeze Windows**, **Change Requests** and **Overrides**. Everything on it updates live.

## What counts as a change

Every execution WeManageIt starts passes one gate, whatever started it: a person, the API or CLI, a [Schedule](SCHEDULES.md), [GitOps automation](GITOPS-AUTOMATION.md), [vulnerability remediation](VULNERABILITIES.md), package updates or a [Runbook](RUNBOOKS.md). Each execution kind belongs to a class:

| Class | Examples |
| --- | --- |
| Deploys | Stack deploy, start, stop, restart, down and Pull Images; Swarm and Git deploys; GitOps and infrastructure-as-code apply; container create and replace |
| Updates | Package updates, Proxmox updates, image pulls and prunes, plugin installs, CrowdSec hub upgrades |
| Remediation | Vulnerability and compliance remediation |
| Restores | Backup restores and recoveries, Proxmox and Kubernetes restores, CrowdSec restores |
| Automation | Actions, Procedures, Flows, Pipelines, edge jobs, container exec |
| Runbooks | Runbook steps marked as making a change, done by hand |
| Other | Proxmox operations, CrowdSec plans that install or remove hub items or change its configuration, routes plugins make for Docs public sites (`docs.site.route`, [Route Through](DOCS-WORKSPACE.md#route-through)), and anything new not yet classified |

Freeze windows and rules on **Updates** therefore also hold CrowdSec hub upgrades (the **Update Hub** request and plans that only upgrade hub items); CrowdSec plans that install or remove items are **Other**.

Scans, checks, validations, backups, restore tests and plans (GitOps and infrastructure-as-code plans) are not changes and are never held. An Action can be marked as not making changes (`PUT /api/changes/actions/{id}`); its runs are never held either.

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

## Quiet times from plugins

A [plugin](PLUGINS.md#quiet-times-api-26) can say when Servers are to be left alone, such as while an event is live. Nothing is held back until an administrator, or someone with the **Change management** right, turns it on under **Rules** on the plugin's Quiet Times page:

- **Servers**: the ones to leave alone.
- **Start Before The Event**: when it starts, 2 hours before by default.
- **Holds Back**: every change, or automatic changes only. Restores are never held back.
- **Hours Without An Answer**: if the service cannot be reached, a quiet time that is on ends this many hours after its last answer (6 by default), but not before its planned end. While the service keeps answering that it is on, it stays on, however long that is: the calendar and the alert of the freeze say since when.
- **Let Someone Override It With A Reason**: an [emergency override](#emergency-overrides) of up to 2 hours. Without it, restarts and fixes by hand are blocked too until the quiet time ends or you change these rules.

Each quiet time is a freeze window that blocks, and automatic changes wait. The service is asked every five minutes, and the freeze windows follow its answer. Turning quiet times off, and changes of the Servers, of what is held back and of overriding, count at once, also while the service cannot be reached. They are listed with the others but cannot be edited, turned off or archived there. Removing or disconnecting the plugin ends its quiet times, and uninstalling it also forgets the rules and the Servers chosen for it.

## When a change is refused

A refused change answers **423** (`code: frozen`) when blocked, or **409** (`code: approval-required`) when it needs an approval, with the `decision`: the outcome, the freezes, when they end, the reason, whether the person may override, and the change itself. Anywhere in the app, a refusal opens a dialog that says why and offers what the freeze allows:

- **Request Approval** opens a change request with a reason (10 characters or more). Once approved in [Approvals](APPROVALS.md), the same change may be started **once** within the freeze's pass time.
- **Override Freeze** opens an emergency override for this change's Servers and Stacks and starts the change again.

Confirm dialogs for Stack actions show the freeze before you confirm, and Servers and Stacks show a **Frozen** chip while a freeze holds deploys to them. A banner across the app says when a freeze is on.

`POST /api/changes/check` previews the decision for a change without recording anything.

## Emergency overrides

An override lifts the blocking freezes it names (or every blocking freeze on now that overlaps its scope) for up to the freezes' longest override, 2 hours by default. It needs a reason, redacted like all text that may hold secrets, and an incident when a freeze requires one. Every override is audited, raised as a warning alert of type `change_freeze`, noted on the incident's timeline, and listed under **Overrides** with the changes made under it. Revoking it ends it at once.

Administrators open overrides, unless duties are separated: then only people with the **Freeze override** right may, administrators included.

## Scripts on Server hosts

A [Script on Server hosts](ACTIONS.md#approval-and-run-without-approval) is an Automation change on every Server it targets. The gate is asked when the run starts, before its Approval opens, so a freeze refuses it before anyone is asked, and again when the Approval is given, so a freeze that began while it waited still applies (the run then fails with the freeze's reason). **Run Without Approval** skips the Approval, never the gate.

## Runbooks

Starting a Runbook run is refused only by blocking freezes. A step done by hand that makes a change asks the gate when it is marked done; Run Action, Run Procedure and Run Flow steps are held by the gate when their execution starts, so an approval is asked for once.

## Remote Access

[Access policies](REMOTE-ACCESS.md#access-policies) can use the calendar in two ways. **Open During These Windows** names freeze windows during which the policy's connections may be opened, as their hours. **Close Connections During Change Freezes** keeps the connections closed while a freeze in block, approval or defer mode covers their Server (Remote Access asks the gate as the change kind `remote.session.open`, class Other), and ends open sessions at the next live check; only break-glass passes. On a Server's own connection this covers every way onto the Server (terminals from the Terminals page, the CLI, the desktop app, API keys, and container and pod terminals), and one-off container and pod commands and Kubernetes consoles, which cannot be ended when a freeze starts, are refused while a policy uses freezes or windows. Remote Access only asks: opening a session is not written to the change ledger.

## The calendar

The calendar has **Month**, **Week**, **Day** and **Agenda** views, filtered by class, and shows:

- past changes from the ledger, with who made them and whether they were allowed, warned, approved, overridden, blocked, deferred or skipped, linked to their execution or Runbook run;
- planned changes: Schedules, package and remediation runs waiting for a window, waiting GitOps automations, open Runbook runs, [Work](WORK.md#releases) versions due for release and open Work [change requests](WORK.md#problems-and-changes) with a date (both for administrators only), each with what a freeze will do to it;
- freeze occurrences, and the maintenance and allow windows of package updates, Proxmox updates, vulnerability remediation, GitOps automation and planned maintenance;
- change requests and overrides.

Change requests and overrides are numbered across the instance: a request is `CHG-<n>` in Approvals and an override `OVR-<n>` in its alert, and both show as `#<n>` on their tabs.

Changes touching Servers or Stacks you cannot read are left out. The ledger outlives execution retention.

## Subscribe in a calendar app

**Subscribe** on the Change Calendar page gives you a private calendar address (an iCal feed) that calendar apps subscribe to, so freezes and planned changes show next to your meetings. The feed is read only.

**The address is a secret.** Calendar apps cannot sign in, so the address itself is the key: anyone who has it can read the feed as you. It can end up in calendar app and proxy logs. Do not paste it in chats or tickets, and revoke it if it leaks.

1. Open **Automation → Change Calendar** and choose **Subscribe**.
2. Under **Show**, keep what you want in the feed: **Freeze Windows**, **Planned Changes**, **Maintenance Windows**, **Change Requests** and **Emergency Overrides**. You can also keep only some classes, Servers or Stacks.
3. Choose **Create Address**. The address is shown **once**: WeManageIt keeps only a hash of it. Choose **Copy**. Filters you change while the address is shown are added to it.
4. Add it to your calendar app as a subscription (below).

**Regenerate** makes a new address and stops the old one at once; **Revoke** stops it without a new one. The dialog shows when your address was made and last used. Each person has one address; making a new one replaces the old one.

### Calendar apps

- **Google Calendar** (on the web): **Other calendars → + → From URL**, paste the address, **Add calendar**. Google refreshes subscribed calendars on its own schedule, often only every few hours.
- **Outlook** (on the web and the new Outlook): **Calendar → Add calendar → Subscribe from web**, paste the address, name it, **Import**. Classic Outlook for Windows: **Home → Add Calendar → From Internet**.
- **Apple Calendar** on a Mac: **File → New Calendar Subscription**, paste the address, **Subscribe**, then choose how often it refreshes (every 15 minutes works well). On iPhone and iPad: **Settings → Apps → Calendar → Calendar Accounts → Add Account → Other → Add Subscribed Calendar**.
- **Thunderbird**: **Calendar → New Calendar → On the Network**, paste the address in **Location**, leave the user name empty, **Find Calendars**, then **Subscribe**.

Menus change between versions; look for "subscribe", "from URL" or "from internet". Use the address as given (`https://…`); some apps also accept it with `webcal://` in place of `https://`.

### What the feed holds

- **Freeze windows**, each occurrence from 30 days back to 180 days ahead, with their mode. Freezes that cover whole days in their time zone are all-day events.
- **Planned changes**: Schedules, runs waiting for a window, waiting GitOps automations and open Runbook runs, saying when a freeze holds them.
- **Maintenance and allow windows**.
- **Change requests** (`CHG-<n>`) and **emergency overrides** (`OVR-<n>`), with their state.

It is built as you, every time your calendar app reads it, with what you may read **now**: changes touching Servers or Stacks you cannot read are left out, as on the page. If your account is turned off or you may no longer read the Change Calendar, the address stops working.

Titles and descriptions are generic: the freeze title, the kind of change, its class and state, and a link back to WeManageIt. Reasons, labels, descriptions and commit messages are never put in the feed, since they may hold secrets.

The feed asks calendar apps to refresh every 15 minutes and is cached for 5 minutes. Each address may be read 30 times in 15 minutes; more answers 429.

### Administrators

Administrators see **Everyone's Subscriptions** in the Subscribe dialog, with each address's last four characters and when it was last used, and can **Revoke** any of them. Making, regenerating and revoking addresses are audited (`change.ical_token.create`, `change.ical_token.regenerate`, `change.ical_token.revoke`); the address itself is never recorded.

### CLI

```sh
wmi changes ical-token create [--kinds freezes,planned] [--classes deploys] [--servers ID,ID] [--stacks ID]
wmi changes ical-token show
wmi changes ical-token revoke
```

`create` prints the address once (and revokes the one you had); `show` says whether you have one and when it was last used.

## API

| Method and path | What it does |
| --- | --- |
| `GET /api/changes/freezes` | Freeze windows (`archived=true` for archived ones), with `on`, `current` and `next` |
| `GET /api/changes/freezes/active` | Freezes on now that reach what you may read |
| `GET /api/changes/freezes/{id}` | One freeze window |
| `POST /api/changes/freezes`, `PUT /api/changes/freezes/{id}` | Create and save (version required) |
| `POST /api/changes/freezes/{id}/archive`, `/restore` | Archive and restore |
| `GET /api/changes/quiet`, `PUT /api/changes/quiet` | The quiet times of a plugin connection (`plugin`, `connection`): its rule, the times and what waits; save the rule |
| `POST /api/changes/check` | Preview a decision |
| `GET /api/changes/calendar` | The calendar for `from` to `to` (at most 92 days) |
| `GET /api/changes/events` | The ledger, newest first |
| `GET /api/changes/requests`, `POST /api/changes/requests`, `POST /api/changes/requests/{id}/cancel` | Change requests |
| `GET /api/changes/overrides`, `POST /api/changes/overrides`, `POST /api/changes/overrides/{id}/revoke` | Overrides |
| `PUT /api/changes/actions/{id}` | Whether an Action makes changes |
| `GET /api/changes/ical-token`, `POST /api/changes/ical-token`, `POST /api/changes/ical-token/revoke` | Your calendar subscription: read it (hint, made, last used), make or regenerate it (address shown once), revoke it |
| `GET /api/changes/ical-tokens`, `POST /api/changes/ical-tokens/{id}/revoke` | Administrators: everyone's subscriptions, and revoking one |
| `GET /api/changes/calendar.ics?token=…` | The iCal feed, for calendar apps; no session. `kinds` (`freezes`, `planned`, `windows`, `requests`, `overrides`), `classes`, `servers` and `stacks` filter (comma-separated). 401 for an unknown or revoked address |

## Not included yet

- Freezes managed by workspace members for their own workspace.
