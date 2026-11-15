# Notifications

The **Notifications** workspace connects any source of events to any receiver. Sources include WeManageIt itself, GitLab, Authentik, Pterodactyl, your website and any webhook. Receivers include Discord, Telegram, SMS, email, webhooks and the in-app inbox. It is built on [Alerts](ALERTS.md): Alerters are its channels, and their delivery queue, retries and inbox are its delivery.

The workspace is being built in steps. This page describes what exists now. The approved design (sources, routes, templates, channels, subscribers, preferences, inbox and delivery log) is tracked in the build plan.

## The workspace

**Notifications** has its own entry in the workspace switcher, for operators and administrators. Its sidebar is:

| Page | What it holds now |
|---|---|
| **Overview** | Events in the last 24 hours, critical and warning counts, and the newest events. Administrators also see deliveries retrying or given up, and a **Needs Attention** list of Channels that are failing. |
| **Channels** (administrators) | The Alerters, now called Channels: each one's provider, state (**Healthy**, **Failing** while it has deliveries retrying or given up, or **Paused**), direct rules and last delivery. **Add Channel**, edit, send a test and delete work as they did on the Alerts page. |
| **Deliveries** (administrators) | The delivery queue: waiting, retrying, given up and sent, with **Retry Now**. |
| Events, Sources, Routes, Event Types, Templates, Subscribers, Add-Ons, Settings | Placeholders that say what each page will hold. They are filled in by later steps of the build. |

Channels and Deliveries used to be tabs of the Alerts page, which now lists alerts only. Old links still work: `#Alerters` and `#Alerts?tab=alerters` open Channels, and `#Alert deliveries` and `#Alerts?tab=deliveries` open Deliveries.

A Channel's saved destination (its address, tokens and passwords) is encrypted for that Channel alone. A destination copied into another Channel's row does not open. Destinations saved before this change are re-encrypted this way when Core starts.

## Events

Every change to an alert is also recorded as a notification **event** from the built-in **WeManageIt** source, in the same transaction as the alert, so nothing is lost or recorded twice:

| Alert change | Event action |
|---|---|
| An alert opens | `open` |
| Its level changes (up or down) | `update` |
| It resolves | `resolve` |
| A one-time event, such as an image update or a report | `event` |

An event has:

- an **event type**: `alert.<alert type>`, such as `alert.backup_run`, or `alert.plugin:<plugin>:<type>` for a plugin's alerts;
- a **severity**: `info`, `warning` or `critical`;
- a title and body, and the **subject** it is about (kind, ID, name and server);
- **fields**: the alert's details, such as `Policy` and `Error` for backups;
- a **deduplication key**: `alert:<alert key>`, the same for every event of one alert.

Alert test notifications are not recorded. Events are kept for **30 days**; the alerts themselves keep their own 90-day history.

Recording events changes nothing about delivery. Alerters, the inbox, incident rules and Flow triggers work exactly as before.

## Event types

The catalogue lists every event type routes and templates can select. It holds:

- **WeManageIt's own**: one per alert type, labelled as on the Alerts page;
- **plugins'**: added the first time a plugin raises an alert of a new type.

Event types are never removed. One that stops being raised simply receives no more events.

## Who can see it

| Who | Access |
|---|---|
| Operators and administrators | The overview, event types and events |
| Anyone with the **Read notifications** right | The same, without the operator role |
| Everyone | Their own inbox under the bell (see [Alerts](ALERTS.md#notification-inbox)) |

Events about a server, stack, Swarm or uptime monitor are shown only to people who can read it. Events about no resource (Core itself) are shown to everyone who can open the workspace.

## API

| Method | Path | Access |
|---|---|---|
| GET | `/api/notify/overview`: events in the last 24 hours by severity, counts, the 10 newest events | operator, or Read notifications |
| GET | `/api/notify/event-types` | operator, or Read notifications |
| GET | `/api/notify/events?type=&source=&severity=&limit=&before=` (`type` may be a prefix glob such as `alert.*`; continue with `before=nextBefore`) | operator, or Read notifications |
| GET | `/api/notify/events/{id}` | operator, or Read notifications |

`/api/notifications` remains your inbox (see [Alerts](ALERTS.md#api)).

## Verification

`internal/modules/notify` `TestAlertsBecomeEvents` runs on PostgreSQL. It raises, escalates, re-raises at the same level, resolves and notifies alerts, and checks that exactly the expected events are recorded with their types, actions, severities, details and deduplication keys. It also covers:

- the catalogue, including a plugin type added on first sight;
- listing, filtering by type glob and severity, paging, and reading one event;
- hiding events about resources the person cannot read;
- refusing viewers;
- the overview;
- pruning after 30 days, which leaves alerts in place.

`internal/modules/alerts` `TestDestinationsBoundToRow` checks that Channel destinations saved the old way still open, are re-encrypted for their row when Core starts (once), and stop opening when copied to another Channel. `internal/modules/encryption` `TestReport` reads both kinds.
