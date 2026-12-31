# Recent Changes

**Automation → Recent Changes** answers "what changed?" in one list: deploys, restarts, upgrades, firewall and secret changes, settings, users, backups, cloud servers, what the inventory saw appear, go or come back, and changes [plugins](PLUGINS.md#changes-a-plugin-reports-api-18) report. **What Changed** shows the part of it that matters for one problem.

The list is a view over records WeManageIt already keeps. It copies nothing: each line names the change, when it happened, who made it, what it touched and how it ended. It never shows a value, an old value or a request's contents, and a changed secret shows only that it changed.

| Read from | Changes |
| --- | --- |
| The [Change Calendar](CHANGE-CALENDAR.md)'s ledger | Deploys, updates, automation, restores and other runs. Runs a freeze refused changed nothing and are left out |
| The [audit trail](AUDIT.md) | Settings, firewall, secrets, users and access, containers and more. Reads, sign-ins and refused requests are left out |
| [Executions](JOBS.md) | Runs the ledger does not keep, such as backups |
| The [inventory](INVENTORY.md) | Assets that appeared, went or came back |
| [Upgrades](UPGRADES.md) | Core, agent and plugin versions |
| [Plugins](PLUGINS.md#changes-a-plugin-reports-api-18) | Event types that say they are changes |

A deploy that is both in the ledger and in the audit trail shows once.

## Find a Change

Filter by words, time (up to 90 days back), Server, who made it and area. **Load Earlier Changes** goes further back. The page's address keeps the filters, so you can share it.

Infrastructure, Backup & Recovery and Security & Access have a **Recent Changes** tab of their own under **Related Activity** in the sidebar: the same page, opened on the areas that belong to that workspace. **All Workspaces** at the top shows every change, with a **Workspace** column.

| Workspace | Areas |
|---|---|
| Infrastructure | Deployments, Restarts, Upgrades, Cloud, Inventory |
| Backup & Recovery | Backups |
| Security & Access | Firewall, Secrets, Users and Access |

## Who Sees What

You see a change when you may read everything it touched, or when you made it. Administrators and people who may read the audit trail see all of them. Changes that name nothing you could have a permission for, such as a changed secret or user, are only for them.

The list says how many changes it left out, never which. With a filter other than time it does not say how many, so that searching cannot reveal them.

In a [tenant](TENANCY.md), Recent Changes is not available: Servers, Stacks and the service map belong to the platform. Tenant members have **Activity**. The platform's list never shows a tenant's changes.

## What Changed

**What Changed** lists the changes shortly before a problem, to what it is about or near it on the [service map](INVENTORY.md):

- on an incident's **Overview**, before it was triggered, for everything it affects
- on each alert, under **What Changed**
- on a monitor's **Overview**, before its last change of state
- on a service's or other asset's page in Inventory, before now

Nearest and newest come first. A change to the object itself counts most, then changes one step away, and so on. A Stack's deploy counts for that Stack, not for everything on its Server. Core's own upgrades count for everything, but little.

**The list is likely related, not the cause.** It knows time and place, not why something broke.

When the service map does not know the object, only changes to the object itself are listed.

## Settings

Administrators open **Settings** on the page. Every change is audited.

| Setting | Default | |
| --- | --- | --- |
| Minutes Before a Problem | 120 | How far back What Changed looks, 5 to 1440 |
| Steps on the Service Map | 2 | How far away a change may be, 1 to 4 |
| Add the Top Changes to Notifications | Off | New [alerts](ALERTS.md) and [incident pages](INCIDENTS.md) list the top 1 to 5 as likely related |

A page to a person lists only what they may read. A Channel has no permissions of its own: its members may read names of things they cannot open in WeManageIt, so leave the setting off if that matters. Text messages, push notifications and notifications that hide details never list changes.

## Markers on Charts

On a Server's, Stack's or container's **Telemetry** tab, **Mark All Changes** adds other changes next to the deploys that are always marked. Your browser remembers the choice. Dashboards can use the Annotations data source with the type `changes`, filtered by `environment`, `stack` or `container`; each person sees only what they may read.

## API, CLI and MCP

- `GET /api/changes/timeline` lists changes, newest first. Pass a page's `next` as `before` for the one before it. A page reads a bounded number of rows from each record, so it can be short, or empty, and still have a `next`.
- `GET /api/changes/related?object=stack:<ID>&at=<time>` is What Changed. Repeat `object` for up to 20 objects.
- `GET` and `PUT /api/changes/timeline/settings` read and save the settings.
- `wmi changes list --areas deployments,firewall` and `wmi changes related stack:<ID> --at <time>` print the same.
- The [MCP](MCP.md) tools `wmi_changes_list` and `wmi_changes_related` read as the person who owns the key.
