# Notifications

The **Notifications** workspace connects any source of events to any receiver. Sources include WeManageIt itself, GitLab, Authentik, Pterodactyl, your website and any webhook. Receivers include Discord, Telegram, SMS, email, webhooks and the in-app inbox. It is built on [Alerts](ALERTS.md): Alerters are its channels, and their delivery queue, retries and inbox are its delivery.

The workspace is being built in steps. This page describes what exists now. The approved design (sources, routes, templates, channels, subscribers, preferences, inbox and delivery log) is tracked in the build plan.

## The workspace

**Notifications** has its own entry in the workspace switcher, for operators and administrators. Its sidebar is:

| Page | What it holds now |
|---|---|
| **Overview** | Events in the last 24 hours, critical and warning counts, and the newest events. Administrators also see deliveries retrying or given up, and a **Needs Attention** list of Channels that are failing. |
| **Channels** (administrators) | The Alerters, now called Channels: each one's provider, state (**Healthy**, **Failing** while it has deliveries retrying or given up, or **Paused**), direct rules and last delivery. **Add Channel**, edit, send a test and delete work as they did on the Alerts page. |
| **ChatOps** | Connections to team chat, linked chat accounts and commands that wait for a confirmation. Everyone can open it. See [ChatOps](CHATOPS.md). |
| **Deliveries** (administrators) | The delivery queue: waiting, retrying, given up and sent, with **Retry Now**. |
| **Sources** | Every source, with its kind, mode, state and events in the last 24 hours, and each source's page. See [Sources](#the-sources-page). |
| **Events** | Every event from every source, newest first, and each event's page with its trace. See [The Events page](#the-events-page). |
| **Routes** | Every route in the order they are tried, and the Route Editor with Simulate. See [The Routes page](#the-routes-page). |
| **Templates** | What Channels receive for each event type and format, with a preview drawn the way each destination shows it. See [The Templates page](#the-templates-page). |
| **Add-Ons** | Installed plugins that add to Notifications (plugin API 8), with what each adds (Source Kinds, Channel Kinds, Event Types, Templates), how many sources and Channels made from it are in use and whether the Marketplace has a newer version; and the Core add-ons that run a notification service (Apprise, ntfy) with their state. Installing, updating and removing stay in the Marketplace. |
| **Subscribers** | People and external subscribers with their contact methods, preferences and deliveries, and the audiences Send steps reach. See [The Subscribers page](#the-subscribers-page). |
| **Settings** | Retention, digests, inbound limits and the public sender name. See [Settings](#settings). |
| **Event Types** | Every event type, where it comes from, its default level and the routes that take it. See [Event types](#event-types). |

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

WeManageIt's other events come from the same source, each recorded once it has happened:

| Event types | When | Deduplication key |
|---|---|---|
| `job.failed`, `job.succeeded` | An execution ends: failed (or canceled) is a warning, succeeded resolves the last failure of the same kind and resource | `job/<kind>/<resource>` |
| `backup.succeeded`, `backup.partial`, `backup.failed`, `backup.interrupted` | A backup policy's run ends; failed is critical, succeeded resolves | `backup/<policy>` |
| `firewall.report` | A scheduled [firewall report](FIREWALL.md#scheduled-reports) is built, with counts only, never addresses (info) | none |
| `recovery.run.started`, `recovery.run.attention`, `recovery.run.finished`, `recovery.step.waiting` | A [recovery run](RECOVERY.md#run-notifications) started, needs someone (a failed step or a decision), finished or was cancelled or rolled back (warning, critical, info), or a manual step waits for its owner (warning, with the owner's user name as the field `owner`); none names a plan, step or service | `recovery-run/<id>` |
| `recovery.notify` | A notify step of a recovery plan sent its message (info) | `recovery-run/<id>` |
| `update.available` | An image update check finds a newer image for running containers, once per new image | none |
| `incident.*`, `stack.*`, `procedure.*`, `runbook.*`, `approval.*` | The events Flows' WeManageIt Event trigger starts on ([WeManageIt nodes](FLOWS-WMI-NODES.md#wemanageit-event-trigger)), with the trigger's item as fields | `incident/<id>` (resolved resolves; an incident opening, reopening or escalating is critical at SEV1–2, warning at SEV3, info at SEV4), `stack/<id>` (a deploy or pull resolves a failure), `procedure/<id>` |

Their links open WeManageIt's own page (the execution, Backups or Image Updates) at its public address.

Alert test notifications are not recorded. Events are kept for **30 days** unless [Settings](#settings) say otherwise (7 to 90); the alerts themselves keep their own 90-day history.

Recording events changes nothing about how alerts were already delivered. Alerters, the inbox, incident rules and Flow triggers work exactly as before; [routes](#routes) add to them.

### The Events page

Events of the same type about the same subject are one row, with how many there are and when the first and the last came; opening it lists each event. Rows whose latest event is still a problem come first, critical first among them, then those that resolved. **Group Repeats** switches this off, for every event newest first, and the choice is saved to your account. The events of one digest are never grouped.

Each row shows its **level** (or **Resolved**), title, type and source, how many **routes** took it and how many deliveries were **sent**; for a group, those of its latest event. Filter by **Event Type** (a type or a prefix glob such as `gitlab.*`), **Source** and **Level**; Ungrouped, **Load Older** goes further back, as far as events are kept.

Each event's page has these tabs, with **Facts** beside them (event type, source, subject, deduplication key, alert and link):

| Tab | Shows |
|---|---|
| **Trace** | The way from the event to each delivery. Every route that took it comes first, with each step's decision. A Send step names the **text** it used (a template, the step's own, or the standard text), then every Channel and person it sent to with their delivery's result (**Waiting**, **Retrying**, **Given Up** with the last error, or **Sent** with when), and those who got none, with why: held, suppressed or skipped. Then every enabled route that did not take it, with why. A run waiting in a Delay or Quiet Hours step has **Cancel Run** (operators); deliveries it already queued still go out. |
| **Payload** | The event as recorded: title, body, action, subject, when it was received, and its fields. The raw request stays with the source, as a sample on its Mapping tab. |
| **Deliveries** | What routes sent for the event: each Channel, the route, where it stands (**Waiting**, **Retrying** with the next try, **Given Up** or **Sent**), attempts and when it was sent. **Retry Now** stays on the Deliveries page. |

## Event types

The catalogue lists every event type routes and templates can select. It holds:

- **WeManageIt's own**: one per alert type, labelled as on the Alerts page, and the [other events](#events) above;
- **plugins'**: added the first time a plugin raises an alert of a new type;
- **sources'**: the types a preset sends (GitLab and Authentik), added when the first source of that preset is created;
- **learned** ones: added, unconfirmed, the first time a webhook source sends a type nobody has listed (see [Sources](#sources)).

The **Event Types** page lists them all, read only, with where each comes from, its default level and every route that takes it: those that name the type, those whose glob covers it and those that take every type. Beside a route is what else it asks for, such as a level or a source, and whether it is off. Search, or filter by origin or by whether an enabled route takes the type.

Event types are never removed. One that stops being raised simply receives no more events.

Personal notices, such as Work's `work.issue.<event>` notices (see [Work](WORK.md#notifications)), are not in the catalogue: they go to one person through their own preferences, never through routes.

## Sources

A **source** is where events come from. **WeManageIt** is built in and cannot be changed or removed. Every other source is a **webhook**: senders post to `https://<Core>/hooks/notify/<slug>`, and Core checks the request, maps the payload to an event and records it. They are managed on the [Sources page](#the-sources-page) or through the [API](#api).

Installed plugins (plugin API 8) add kinds of source of their own: webhooks with the plugin's verification and mapping, or **poll** sources, which take no requests. Core runs the plugin's poll handler on its interval with the source's settings and records the events it returns. A poll source's Setup tab shows the plugin's guide, its settings (a secret left empty keeps the saved one) and its checks: how often, the last check, the last event and the last error. Without its plugin, a source says **Plugin Not Installed** and is kept as it was; a poll source whose last check failed reads **Failing**. Plugins also add their event types to the catalog, Channel kinds to Add Channel and default templates; see [PLUGINS.md](PLUGINS.md#notifications-api-8).

### Creating a source

Pick a **preset**, which fills in how the sender proves itself and how its payload maps to an event:

| Preset | For | Verification | Event types |
|---|---|---|---|
| **Generic Webhook** | Any sender | HMAC-SHA256 of the body in `X-Signature: sha256=<hex>`; change it to suit the sender | The payload's `type`, or `webhook.received` |
| **GitLab** | A project or group webhook | The secret as GitLab's Secret Token, in `X-Gitlab-Token`, with `X-Gitlab-Event-UUID` against replays | `gitlab.push`, `gitlab.merge_request.{opened,merged,closed,approved}`, `gitlab.pipeline.{failed,succeeded,canceled}`, `gitlab.deployment.{success,failed}`, `gitlab.issue.{opened,closed}`, `gitlab.note`, `gitlab.release`, `gitlab.member` |
| **Authentik** | A notification rule's generic webhook transport | The secret in `X-Authentik-Token`, with `X-Authentik-Delivery` (the Authentik event's ID) against replays, both set by the header mapping | `authentik.login.{failed,succeeded}`, `authentik.password.changed`, `authentik.policy.exception`, `authentik.configuration.error`, `authentik.update.available`, `authentik.model.{created,updated,deleted}`, other actions as `authentik.<action>`, and `authentik.notification` without an action |

**A sender that signs a timestamp.** For your own application, such as a shop that reports orders, contact forms and payment problems, use **Generic Webhook** and set its verification to a signature with a timestamp and a delivery header: for example the signature in `X-Signature: sha256=<hex>`, the timestamp in `X-Timestamp` within 5 minutes, and `X-Delivery-Id` against replays. The sender signs `<timestamp>.<body>` with the source's secret. With a mapping that also reads `{{.body.key}}` as the deduplication key and `body.fields` as the fields, the application posts:

```json
{"type": "shop.order.created", "title": "New order #1042", "message": "Two items", "severity": "info",
 "url": "https://example.com/orders/1042", "key": "optional deduplication key", "fields": {"order": "1042", "total": "49.00"}}
```

A source keeps its own verification and mapping. If a later release removes the built-in preset a source was made from, the source goes on receiving events as before and is shown and edited as a Generic Webhook source.

The GitLab and Authentik presets add their event types to the [catalogue](#event-types) when their first source is created, with labels, descriptions and default severities; a second source of the same preset leaves them with the first.

**GitLab.** Add a webhook under the project's (or group's) **Settings → Webhooks** with the endpoint as URL and the secret as **Secret Token**, and tick Push, Merge Request, Pipeline, Deployment, Issues, Comments, Releases and, for a group, Member events. The mapping:

- drops what has no event type: pipelines and deployments between start and finish, merge request updates and unapprovals, issue updates, release updates and deletions, branch deletions (pushes of no commits), job events and other kinds;
- titles events such as "Pipeline failed on main in group/project" or "Merge request !12 merged: Fix sign-in", links to the pipeline, job, merge request, issue, comment, release or branch commits, and gives the project as the subject with `project`, `ref`, `user` and `status` fields;
- keeps a failed pipeline open per project and ref (`gitlab:pipeline:<project>:<ref>`), and a failed deployment per project and environment (`gitlab:deploy:<project>:<environment>`), until the next success resolves it. Failures default to warning, everything else to info.

**Authentik.** Authentik's webhook transport sends a fixed body unless given a **Webhook Mapping**, so the setup guide gives two to paste under **Customization → Property Mappings**. The body mapping:

```python
event = notification.event
return {
    "action": event.action if event else "",
    "severity": notification.severity,
    "body": notification.body,
    "user": (event.user or {}).get("username", "") if event else "",
    "client_ip": (event.client_ip or "") if event else "",
    "context": event.context if event else {},
}
```

The header mapping returns `X-Authentik-Token` (the source's secret, pasted in) and `X-Authentik-Delivery` (`str(notification.event.pk)`). A **Notification Transport** in mode **Webhook (generic)** sends to the endpoint with both mappings, and a **Notification Rule** with the transport, a group and event matcher policies chooses what is sent. Authentik sends once per member of the rule's group; the delivery header makes that one event. The event type comes from the action, the severity from the rule (notice is info, warning is warning, alert is critical), the subject is the user, and the context's flat values become fields, without values whose keys look secret. Without the body mapping, events arrive as `authentik.notification` with Authentik's own text.

Creating a source returns its **secret** and endpoint **once**. Copy them into the sender; afterwards only "a secret is set" is shown. **Rotate Secret** makes a new one, and the old one keeps working for **24 hours** so the sender can be updated without losing events. The slug comes from the name (a second "Shop" becomes `shop-2`) and can be changed, which changes the endpoint.

### The Sources page

The list shows each source's **kind** (its preset, or Built In), **mode**, **state** and **events in the last 24 hours**. A source is **Receiving** with an event in the last day, **Rejecting** while its last request was refused, **Idle** otherwise, and **Paused** when paused. The **State** filter's **Trash** choice lists sources in Trash, with **Restore**.

**Add Source** (administrators) picks a preset (only presets Core has are offered), then asks for a name, the address (filled in from the name) and a description. Generic Webhook also asks how the sender proves itself. The last step shows the endpoint and secret **once**, with Copy buttons, and **Open Source** goes on to the Mapping tab.

Each source's page has **Send Test** (sends the selected sample through the source), **Pause** or **Resume**, **Move to Trash** and these tabs:

| Tab | Shows |
|---|---|
| **Setup** | The endpoint, verification and replay guard (editable for Generic Webhook), **Rotate Secret**, the preset's setup guide, and the limits: allowed addresses and rate limit |
| **Mapping** | A captured sample (or a pasted one) beside the event it becomes, updated as the mapping is edited; **More Settings** holds the body, link, subject, Resolve When, Fields From and fields. Facts list the preset, endpoint, verification and fields. |
| **Event Types** | The event types learned from or listed for the source |
| **Events** | The source's latest 50 events |
| **Rejected** | The last 50 refused requests: when, why and from where |

The built-in WeManageIt source has only Event Types and Events. People who are not administrators see Setup and Mapping read-only, without the live preview, even with the Manage notifications right, which still works through the [API](#api).

### How senders prove themselves

| Method | The request carries |
|---|---|
| `hmac` | A header (default `X-Signature`) with an optional prefix (such as `sha256=`) and the HMAC-SHA256 of the raw body with the secret, as hex or base64. With a **timestamp header**, the HMAC covers `<timestamp>.<body>` and the timestamp (unix seconds or milliseconds, or RFC 3339) must be within the tolerance, 5 minutes by default. |
| `token` | The secret itself in a header (default `X-Webhook-Token`), as GitLab's `X-Gitlab-Token` does |
| `bearer` | `Authorization: Bearer <secret>` |
| `basic` | `Authorization: Basic` with the source's username and the secret as password |
| `path` | The secret as the last part of the address, `/hooks/notify/<slug>/<secret>`, for senders that cannot set headers. It is weaker: addresses end up in logs. |

Every source also has:

- **Allowed addresses**: optional CIDR ranges or single addresses; others are refused.
- **Replay protection**: name a **delivery header** (such as `X-Gitlab-Event-UUID`) and a delivery ID seen in the last 24 hours is answered `duplicate` without being recorded again.
- **A rate limit**: 60 requests a minute by default (1–6000), per Core replica. Requests over it get `429` with `Retry-After`.
- **A 1 MiB body limit**.

Refused requests are answered `401`, `403`, `404`, `413` or `429`. Each is recorded with its time, reason and the sender's address, never the body; the last 50 are kept. **Ten refusals within 15 minutes** raise a `notify_source` warning alert ("Notification source … is rejecting requests"), which the next accepted request resolves. Refusals of verification are also audited as `notify.hook.reject`.

### Mapping

A mapping turns a payload into an event. Each setting is a Go template, run by the same engine as [Template webhook](ALERTS.md) Channels, with `json`, `urlquery`, `pathescape`, `truncate`, `upper`, `lower`, `trim`, `default`, `snake` (`"Pipeline Hook"` → `pipeline_hook`), `replace`, `hasPrefix`, `trimSuffix`, `split`, `submatch`, `formatTime`, `unix`, `printf` and `eq`. Templates read:

| Value | Holds |
|---|---|
| `.body` | The payload: parsed JSON, form fields, or `{"text": ...}` for anything else |
| `.headers` | Request headers, lowercased with `-` as `_`: `{{.headers.x_gitlab_event}}` |
| `.query` | Query parameters |
| `.source` | The source's `slug` and `name` |

| Setting | Gives |
|---|---|
| **Type** (required) | The event type, such as `website.{{.body.kind}}`: lowercase letters, digits and `. _ : -` |
| **Title**, **Body**, **Link** | The event's text and an http(s) link. An empty title becomes the type. |
| **Severity** | `info`, `warning` or `critical`; `error`, `high` and `fatal` read as critical, `warn` and `medium` as warning. Empty takes the event type's default. |
| **Subject Kind**, **ID**, **Name** | What the event is about, for allow and block lists |
| **Deduplication Key** | Events with the same key are one story: the first is recorded as `open`, later ones as `update`, until one resolves it |
| **Resolve When** | A template that renders `true` for a resolution, such as `{{eq (.body.status \| default "") "paid"}}` |
| **Drop When** | A template that renders `true` for noise to ignore |
| **Fields From** | A flat object to copy into the fields, such as `body.fields`. Keys that look secret are left out. |
| **Fields** | Up to 30 named values |

A missing value renders empty; use `default` where a function needs a value. Templates cannot define other templates, range only over `list` (route templates and [templates](#templates) also over `.fields`), and stop after 1 second or 64 KiB.

The **latest 5 payloads** a source accepted are kept as **samples**, with values whose keys look secret (passwords, tokens, API keys, signatures, cookies) and the source's own proof header masked. **Map Preview** runs a mapping, saved or being edited, on a sample or a pasted payload without recording anything; **Test** records the event as a delivery would. When a payload cannot be mapped, the sender still gets `200` (status `failed`), since it cannot fix the mapping, and the source's **last error** says why.

Moving a source to **Trash** stops its endpoint; its events stay, and it keeps its slug until it is restored.

## Routes

A **route** decides what happens to events: which ones it takes, and the steps they go through before reaching Channels. Routes are tried in **priority** order (lowest first). **Every route that matches runs**, unless an earlier matching route is marked **Stop Here**. Administrators edit them on the [Routes page](#the-routes-page) or through the [API](#api).

Routes add to Channels' **Direct Rules**, which keep working as before. A Channel whose direct rules select an alert still receives it directly, and also from any route that sends it there. Give a Channel direct rules that select nothing it should only hear about from routes.

### Match

| Setting | Selects |
|---|---|
| **Event Types** | Types or globs: `alert.backup_run`, `gitlab.pipeline.*`, `*`. Empty selects every type. |
| **Sources** | Sources by ID. Empty selects every source. |
| **Minimum Level** | `info` (default), `warning` or `critical` |
| **Actions** | `open`, `update`, `resolve` and `event`. Empty selects all, so resolutions are sent too. |
| **Allow** and **Block** | Subjects as `{kind, id}`: `environment` matches the event's server, other kinds (`stack`, `container`, `monitor`, or a kind a source maps) match the subject |
| **Filter** | A template that must render `true`, such as `{{eq .fields.branch "main"}}` |

Route templates read `.type`, `.severity`, `.action`, `.title`, `.body`, `.link`, `.dedupKey`, `.subject` (`kind`, `id`, `name`, `environmentId`), `.fields` and `.source` (`id`, `name`), with the same functions and limits as [mappings](#mapping).

### Steps

| Step | What it does |
|---|---|
| **Filter** | Goes on only if its expression renders `true`. After a delay it can ask "is this still a problem?" |
| **Delay** | Waits 5 seconds to 24 hours. With **Cancel If Resolved**, an event with the same deduplication key that resolves it during the wait ends the run, so flapping pages nobody. |
| **Throttle** | Lets at most **Limit** events through per **Window** (1 minute to 24 hours) for each group: by default the event type and subject, or a **Group By** template. The rest stop here. |
| **Quiet Hours** | Holds events during a schedule (time zone, days, start and end; an end before the start crosses midnight) and lets them through when it ends. **Critical Overrides Quiet Hours** is on by default. |
| **[Digest](#digest)** | Collects events for a window and sends one message listing them. One per route. |
| **Send** | Queues the event for up to 20 Channels and up to 20 [audiences](#subscribers-and-audiences). A Channel that is disabled, in Trash or gone is skipped, and the trace says so. Audiences reach each subscriber once, through their own contact methods, as their [preferences](#preferences) say; **Required** sends past their minimum level and mute, for notices such as security warnings. Its optional **Subject** and **Body** replace any [template](#templates). |
| **[Escalate](#escalate)** | Opens an incident with an escalation policy, or joins the one open for the same group, and Incidents pages on-call until someone acknowledges. |
| **[Run Flow](#run-flow)** | Starts a Flow with the event as its input, for anything a route cannot express. |

Sends go on the same delivery queue as alerts, with the same retries, and appear on the **Deliveries** page with the event's title. A Channel receives the event as it would an alert: type, severity, title, body, subject, fields and link, in the standard text or a [template](#templates). Providers that group by key (PagerDuty, Opsgenie) receive the alert's own key for alert events, one key per deduplication key for source events, and one per event otherwise.

### Digest

A **Digest** step collects the events that reach it for a **Window** (5, 15 or 30 minutes, 1, 4, 12 or 24 hours) and, when the window closes, runs the steps after it **once**, with one event listing them all: a Send after it sends one message, such as "New Orders · 4 events in the last hour", listing the events newest first (at most 20, then "and 12 more"), at the highest level among them, with a link to the Events page showing just those events. The window opens with the first event and closes on time however many arrive. With only one event collected, the steps after it see that event as it is.

- **Group By** keeps a digest per group: by default the event type and subject, or a template such as `{{.fields.project}}`.
- **Critical Events Skip The Digest** (on by default): a critical event goes on at once, on its own, and is not listed again.
- **Leave Out Resolved Events**: an event resolved before the digest goes out is left out, and resolutions are not collected. If every event resolved, nothing is sent.
- **Per Subscriber**: Channels still get the route's digest, but each event goes on at once to the people the Send steps reach, into each person's own digest: after their own Digest [preference](#preferences) when they set one, otherwise after the step's window.

A digest listing several events uses the standard text, or the Send step's own **Subject** and **Body**, which can read `.events` (each with the fields above) and `.count`; per-type [templates](#templates) are for single events. A collected event's trace says which digest it went into and when that was sent; the digest's own run, on the first event, has the deliveries. Without a Digest step, people who set a Digest preference still get their own digests from any Send.

### Escalate

An **Escalate** step hands the event to [Incidents](INCIDENTS.md): it opens an incident with the chosen **Escalation Policy**, or joins the incident it opened for the same group within **Join An Open Incident Within** (60 minutes by default; Never opens one each time). Incidents then pages on-call by the policy until someone acknowledges, as for any incident.

- **Severity**: by default from the event's level (critical SEV2, warning SEV3, info SEV4, as the built-in Incidents rule does), or SEV1 to SEV4.
- **Incident Title**: a template over the event; the event's title by default.
- **Group By**: as for a Digest; by default the event type and subject.
- **Resolve The Incident When The Event Resolves**: once every event that opened or joined it has resolved (an event with the same deduplication key that resolves it).
- **Wait For Acknowledgement**: holds the steps after it until the incident is acknowledged, then runs them, for example a Send telling the team who has it. If it resolves first, the run ends there.

Acknowledging the incident (or taking it to Investigating or Mitigated) marks every run that opened or joined it **acknowledged**, with by whom. The incident's page names the route that opened it and links each event. Resolutions do not open incidents, and neither do Incidents' own alerts (an incident opened, or one nobody could be paged for), so a route matching every event cannot open an incident about an incident. If the step's policy no longer exists, the incident opens with none, nobody is paged, and the trace says so. The Events list shows an event **In Digest** until its digest goes out, **Waiting For Acknowledgement** while an incident a route opened for it is open and unacknowledged, and **Acknowledged** after.

### Run Flow

A **Run Flow** step starts a graph [Flow](FLOWS.md) at its **[Notification Event](flow-nodes/notification-event.md)** trigger, with the event as the run's one item: `type`, `severity`, `action`, `title`, `body`, `link`, `dedupKey`, `subject`, `fields`, `source` and `receivedAt`, as templates read them, with `at` added. The run acts as whoever last saved the Flow, as WeManageIt Event triggers' runs do, and appears under the Flow's executions; the trace names the execution. The route goes on to its next step either way.

If the Flow is gone, has no enabled Notification Event trigger, or its last saver can no longer run it, the step is marked failed on the trace with why. So a Flow cannot start itself over and over, events a Flow's run raised (its alerts and its own executions ending) do not start Flows, and Run Flow steps start one Flow at most 30 times a minute. Simulating a route says which Flow it would start.

In the Route Editor the step's **Flow** picker lists Flows by name and says whom the chosen one runs as; a Flow without an enabled Notification Event trigger is marked **No Notification Event Trigger**, and the route can still be saved. On an event's Trace, **Open Execution** opens the run the step started.

### Runs and traces

Core routes new events within about 2 seconds, on the leader. Each matching route starts a **run**, which records every decision in its **trace**: matched, passed, stopped, waiting, held, throttled, digested, escalated, waiting-ack, acknowledged, sent, skipped, template-failed, cancelled or failed. Opening an event (`/api/notify/events/{id}`) shows its runs, its deliveries, and the enabled routes that do not take it, with why. Events recorded before routes existed are not routed.

A run waiting in a route that is changed, disabled or moved to Trash is **cancelled** when it resumes, rather than carried on with steps it did not start with. Operators can cancel a waiting run; deliveries it already queued still go out. Runs are kept with their event.

**Simulate** shows what the routes, or one route, saved or being edited, would do with a recorded or made-up event, without sending or recording anything. Waits are noted and passed over.

### The Routes page

The list shows routes in the order they are tried, with what each **matches**, its **steps**, its **recipients** (how many Channels and audiences its Send steps name, such as "1 Channel · 3 audiences"; hover for their names), deliveries **sent in the last 7 days** and its state (**On** or **Off**). **Reorder** (administrators) turns the list into handles to drag, with Move Up and Move Down buttons, until **Save Order**. The **State** filter's **Trash** choice lists routes in Trash, with **Restore**.

**Add Route** and each route open the **Route Editor**: the **Match** card, then the steps in order, with **+ Add Step** between them offering Filter, Delay, Throttle, Quiet Hours, Digest (once per route), Send, Escalate and Run Flow. Clicking a card opens its settings in place, one at a time; a Send step's **+ Add Audience** lists audiences by kind with how many each reaches now, and its **Required** box sends past subscribers' minimum level and mute; a step's ⋯ menu moves it up or down or removes it. The Match card also holds the route's name, description and **Stop Here**; Allow and Block are folded away. Nothing applies until **Save Route**, and leaving with unsaved changes asks first. The header has **Disable** (or **Enable**) and **Move to Trash**: a route in Trash takes no events, its waiting runs are cancelled, and **Restore** brings it back disabled.

**Simulate**, beside the steps, runs one of the latest 25 events through the route as it is being edited and shows each decision. Nothing is sent while simulating. People who are not administrators see routes read-only.

## Templates

A **template** sets the title (**Subject**) and text (**Body**) Channels receive for an event type, in one **format**. Without templates, Channels receive the standard text, exactly as they receive alerts. Administrators edit them on the [Templates page](#the-templates-page) or through the [API](#api).

| Format | Channels |
|---|---|
| `slack`, `discord`, `webhook` | Those kinds |
| `html` | Email |
| `markdown` | Chat services such as Telegram, Teams and Mattermost |
| `webhook` | Also automation kinds |
| `text` | Every other kind, and the fallback for every format |
| `inbox` | Kept for the in-app inbox, which receives events in a later step |

**Event Type** is a type such as `alert.backup_run` or a glob such as `alert.*` or `*`, and each type and format has one live template. For each Channel a Send step uses the first of:

1. the Send step's own **Subject** and **Body**;
2. the template for the Channel's format: the exact event type, then the most specific glob (the one with the most literal characters);
3. the `text` template, chosen the same way;
4. the standard text.

A part left empty keeps the standard one, so a template can change only the subject. Templates read what [route templates](#match) read, plus `.receivedAt`, with the [mapping](#mapping) functions and these:

| Function | Gives |
|---|---|
| `markdownEscape` | Text with Markdown characters escaped |
| `severityIcon` | 🔵, 🟡 or 🔴 for info, warning and critical |
| `ago` | How long ago a time was, such as `5m`, `3h` or `2d`: `{{ago .receivedAt}}` |
| `list` | A list to range over: `{{range list "a" "b"}}` |
| `table` | Fields as sorted `name: value` lines |

A template that fails when it runs does not stop the send: the Channel receives the standard text, and the run's trace says **template-failed** with the error. A template that ran is **templated** in the trace, which names it. **Preview** shows what a Channel of a format would receive for a recorded or made-up event: with the template being edited, a Send step's text, or the template that applies. It counts characters and SMS segments, and warns past Discord's 2000 characters, Telegram's 4096 and a Slack block's 3000. Some structured kinds (Teams cards and the incident tools) still build their own message from the title and text.

### The Templates page

The list on the left holds every event type and glob with a template, tagged with its formats. **Show Trash** lists templates in Trash, with **Restore** (refused while another template has the same event type and format).

The editor has a tab per format: **Text**, **Markdown**, **Email**, **Discord**, **Slack**, **Webhook** and **Inbox**. Each tab names the Channels that receive that format. A format with no template says what those Channels get instead (a glob's template, the Text template, or the standard text) and offers to write one, such as **Write Discord Template**. A template is a **Subject** and a **Body**; **Insert Field** adds a field of the preview event where the cursor is.

Beside the editor, the **preview** runs the template, as it is being edited, on one of the latest events of that type (or any event, or a made-up one when there are none). It is drawn as its destinations show it: a message bubble for Text with the SMS segment count, an email with its subject, a chat message for Markdown, Discord, Slack and Inbox, and the `title` and `body` of the JSON a webhook receives. It counts characters against Discord's, Telegram's and Slack's limits. A template that fails shows its error and the standard text, as it would be sent.

**Add Template** (administrators) asks for an event type or glob and a format, then opens it empty; nothing is saved until **Save Template**. **Move to Trash** removes the open format's template, and Channels then get the next one that applies. Leaving with unsaved changes asks first. Others see templates and previews read-only. Send Test is not offered yet; Channels' own Send Test still sends their current text.

## Subscribers and audiences

A **subscriber** is someone notifications reach through their own contact methods:

- **People** with an account are subscribers automatically, named by their username. They keep their own contact methods under My on-call, as for incident pages, and set their own preferences on My Notifications.
- **External subscribers** are people without accounts, such as customers. Those who manage notifications add them with a name, an optional **reference** (their ID elsewhere, such as a customer number), a locale and a time zone, and keep their contact methods and preferences. They never sign in. Moving one to Trash stops every route reaching them; **Restore** brings them back.

External subscribers' contact methods are the same kinds as people's (email, SMS, ntfy, Gotify, Pushover, Slack, Discord, Teams, Telegram, Matrix, Apprise and webhooks), stored the same way: write-only, sealed, shown only as a hint. Email and SMS are verified with a 6-digit code sent to the address itself, which the subscriber passes on to whoever added it; other kinds are verified by a test that succeeds. Only verified methods are used. Email and SMS go out through the paging provider for the instance, or the instance's mail settings, as people's pages do.

An **audience** is who a Send step reaches:

| Kind | Reaches |
|---|---|
| **List** | Hand-picked subscribers, people and external ones (up to 1000) |
| **Group** | The members of an IAM group |
| **On call** | Whoever an on-call schedule puts on call at the time of sending |
| **Resource** | The people given a permission on one resource (a stack, server and so on), directly or through a group; not grants to Everyone or to every resource of the kind |

Audiences leave out people who are not active and subscribers in Trash, and reach each subscriber once however many audiences of a step name them. **Resolve** shows who an audience reaches now and how. An audience in Trash is skipped, and the trace says so.

### Preferences

Each subscriber has a **default** and rows for event types or globs (such as `gitlab.*`; the most specific row wins, and empty settings take the default's):

| Setting | Means |
|---|---|
| **Minimum level** | `info`, `warning` or `critical`: quieter events are suppressed |
| **Formats** | Which contact methods are used: `email`, `sms`, `chat` (Slack, Discord, Teams, Telegram, Matrix, Apprise, webhooks), `push` (browsers and phones with [push notifications](#push-notifications) on, ntfy, Gotify, Pushover) and `inbox` |
| **Digest** | `off`, `15m`, `1h` or `daily` (at 08:00 in the subscriber's time zone): events are collected and sent as one message listing them |

In the preferences table, each row's **Minimum Level** and **Digest** share one column, the level above the digest, so the table fits beside Contact Methods without scrolling sideways.

Without saved preferences, people get warnings and above by inbox, email, chat and push (not SMS), and external subscribers get everything by email, chat, push and SMS. Subscribers can also have **quiet hours** (a time zone, days and a start and end; an end before the start crosses midnight), which hold their messages until the stretch ends, and a **mute** until a time, which suppresses them. Critical events are never held for quiet hours or a digest. A Required Send step passes the minimum level and the mute, but not the choice of formats or an unsubscribe.

People who hid the section an event comes from ([Sidebar and sections](SECTIONS.md#notifications)) get only its critical events, unless an on-call audience reaches them or the step is Required. The trace shows the others as **suppressed**.

What preferences hold back is released by the worker when it is due; a digest of several events is one message titled, for example, "3 notifications". Every decision is in the run's trace: **suppressed** (with whose level or mute), **held** (until when, and why), **skipped** (no verified method for the formats) or **sent** to the subscriber's method. People's **inbox** format puts events in their inbox under the bell straight away: the inbox is quiet, so it is never held for quiet hours or a digest, and it needs no contact method.

### The inbox and My Notifications

Everyone's inbox under the bell holds alerts and the events routes send them, newest first, and updates live. Its tabs are **All** (not archived or snoozed), **Unread** and **Archived**, and each can be filtered by severity and type. **Unread** keeps **Needs Attention** apart from **Everything Else**: a notification needs attention while its alert is still open at warning or critical, or when it is a critical one-time event. **Mark Read** beside Everything Else clears only that part, and with a filter on, **Mark Matching Read** marks only what the filter chooses. The badge on the bell stops at 99+; the panel and the bell's accessible name give the same exact number. Each item can be marked read or unread, **snoozed** for an hour (it leaves the list and comes back unread) or **archived**; nothing is deleted. An event's item says where it came from (its source and route) and opens the event's page for those who can read Notifications. Alerts about a server or resource someone cannot read are left out of their inbox, as on the Alerts page. Alerts and events below critical from a section the person hid are left out too, and are not counted as unread.

Which alerts reach an inbox is decided by the person's preferences, as event type `alert.<type>` (such as `alert.backup_run`). The bell's old settings are kept in them: the minimum level is the default's, and choosing alert types moves the inbox from the default to one row per type. Upgrading carries existing settings over this way.

**My Notifications** (from the bell) is everyone's own page: their contact methods (the same ones as My On-call), their preferences, quiet hours, and **Mute**, which suppresses everything but Required routes until a time up to 31 days ahead and applies at once. Muted notifications are not sent later. While a mute is in force the bell is drawn crossed out. The inbox's footer opens My Notifications and the events page, or Alerts for viewers. My Notifications is also in the Notifications sidebar for everyone.

Buttons above the table's help set a category apart in one click, each as a row of its own: **Alerts** (`alert.*`), **Approvals Waiting** (`approval.waiting`), **Assigned Work** (`work.*`), **On-Call** (`oncall.*`) and **Change Events** (`alert.change_freeze`). A category's Minimum Level sets which alerts reach you by severity. Pages about incidents follow your rules on My On-Call instead, not these preferences; quiet hours hold only low-urgency pages, and only when Incident Settings says so.

### Push notifications

A browser or a phone can show notifications while WeManageIt is closed. Nothing has to be installed or signed up for: Core makes its own keys on its first start and sends straight to the push service of the browser's vendor. Each message is encrypted for that one browser, so the service cannot read it. Core needs to reach that service over HTTPS.

Open **My Notifications** (or **My On-Call**) on the device and choose **Turn On in This Browser**, allow notifications when the browser asks, then press **Test**. You can turn on up to 10 devices. Each one is a verified contact method, so preferences, quiet hours, digests and paging rules apply to it.

| Where | What it needs |
|---|---|
| Android | Chrome, Edge, Firefox or another current browser |
| iPhone and iPad | iOS or iPadOS 16.4 or newer. Open the app in Safari, choose **Share**, then **Add to Home Screen**, and turn push on in the app opened from there |
| Windows, macOS and Linux | Chrome, Edge, Firefox or Safari 16 or newer. Most browsers must be running, in the background at least |

Every browser needs WeManageIt over HTTPS with a certificate it trusts. A phone's battery saver or Do Not Disturb can delay notifications: let the browser through on a phone that is on call.

- **What the lock screen shows.** At first only what kind of notification waits, such as "Critical Alert" or "On-Call Page", and an incident's number. **Show Details** on a device adds titles and text, which can name hosts.
- **On-call pages** have an **Acknowledge** button. It works once and only acknowledges. Where a browser shows no buttons (iPhone and iPad), open the notification and acknowledge there. The device confirms that it showed the page, and without that confirmation the page [falls back](INCIDENTS.md#delivery-and-fallback) to your next method.
- **Approvals** open the approval, where you decide.
- **When a device ends.** **Turn Off** removes it, and so does signing out in that browser, being signed out everywhere, or losing the account. Core also removes a device whose browser no longer accepts messages, or that was unused for 180 days, and says so in your inbox. The last way to page someone who is on a schedule cannot be turned off.
- **Inside a tenant**, a device turned on there gets what lands in your inbox in that tenant, and nothing from elsewhere.

Administrators turn push on or off for everyone in [Settings](#settings), set a contact address for push services, and can **Replace Keys**, which ends every device. The private key is stored sealed and is never shown. A browser whose push service is on a private address is refused, unless an administrator allows the host in Incident Settings under **Private hosts people may page through**.

### Unsubscribing

Every message to an external subscriber carries an **Unsubscribe** link, `https://<Core>/u/<token>`, signed for that subscriber and contact method; it does not expire. Unsubscribing stops every notification to that method, and is audited as `notify.unsubscribe`. The link opens a small page that names the contact method by its kind and hint (never the full address) and asks first: opening it changes nothing, and **Unsubscribe** does. A used link shows that it is done; a forged link, or one for a removed method, says it is not valid. Only an administrator can turn an unsubscribed method back on, with **Resubscribe** on the subscriber's page; it is audited as `notify.resubscribe`. Scripts can `POST /u/<token>` directly.

The page and the email From name use the **Public Sender Name** from [Settings](#settings), or "WeManageIt" when it is empty.

### The Subscribers page

**Subscribers** has two tabs.

**People** lists every subscriber, people and external ones, with their **Kind** (Person or External), the kinds of their verified **contact methods** (with how many are unsubscribed), quiet hours, audiences and **State**: **Receiving**, **Muted Until** a time, **Unreachable** (no verified contact method still sent to; people are still reached by their inbox) or **In Trash**. Search finds a name or reference; filter by Kind and State, where **In Trash** lists trashed subscribers with **Restore**. **Add External Subscriber** asks for a name, an optional reference, language and time zone, and lists to add them to.

Each subscriber's page has **Contact Methods**, **Preferences** and **Deliveries** tabs beside a **Details** panel:

- An external subscriber's contact methods show their kind, a masked hint (never the full address), whether they are verified or unsubscribed (and when) and when they were last sent to. Administrators add one, **Verify** it (a code goes to the address; the subscriber passes it on), **Send Test**, **Resubscribe** an unsubscribed one (after confirming) and **Remove** one. A person's contact methods are shown read-only, to administrators only: the person manages them on My Notifications and My On-call.
- Preferences are the same table as on My Notifications, without the Inbox column for external subscribers. Administrators change an external subscriber's, with **Add Row**, quiet hours and one **Save**; leaving with unsaved changes asks first. A person's preferences are read-only here.
- Deliveries lists the last 200 messages to the subscriber's contact methods, with the event, where each went and its state. Inbox messages stay on the person's bell.

The header has **Edit** and **Move to Trash** for an external subscriber (or **Restore** when trashed), and **Open User** for a person.

**Audiences** lists audiences with their kind, what they **follow** (a group, a schedule, a resource, or Hand-made for a list), whom they **reach now** and the routes whose Send steps **use** them. Click how many an audience reaches to see **who it reaches now**: each person or external subscriber with the contact methods that are used, those that are not and why (off in their preferences, or unsubscribed), the lowest level they get, their quiet hours, and whether they are muted, in quiet hours or unreachable at this moment. It goes by their preferences for every type, and says when they have others for some types. Filter by kind and state; **In Trash** lists trashed audiences with **Restore**. Administrators add an audience with **Add Audience** (a name, a kind and what it follows: members for a list, a group, a schedule, or a resource kind and resource ID) and click one to edit it or move it to Trash, which warns which routes use it. The Route Editor's **+ Add Audience** menu links here.

Operators and those with the Read notifications right see both tabs read-only.

## Settings

**Settings** holds the workspace's own settings. Administrators (and those with Manage notifications) change them with one **Save**, which asks before leaving with unsaved changes; others see them read-only. Saving is audited as `notify.settings.update`, and two people saving at once get a conflict rather than overwriting each other.

| Setting | Default | What it changes |
|---|---|---|
| **Keep Events And Their Traces** | 30 days (7 to 90) | How long events, their runs and traces are kept. Alerts are kept separately. |
| **Keep Sent Messages** | 7 days (1 to 30) | How long the rendered text of each route delivery is kept; after that the delivery record stays without it. |
| **Keep Delivery Records** | 90 days (30 to 365) | How long finished route deliveries (sent, given up, cancelled, suppressed) are kept. Alert deliveries stay with their alert. |
| **New Digest Steps Start At** | 1 hour | The window a newly added Digest step has. Existing steps keep theirs. |
| **Daily Digests Go Out At** | 08:00 | When daily digests go out, in each subscriber's own time zone. |
| **New Sources Accept Up To** | 60 a minute (1 to 6000) | The rate limit a newly added source starts with. Each source can change its own. |
| **Public Sender Name** | WeManageIt | Shown to external subscribers: the email From name and the Unsubscribe page's title. Up to 80 characters, without line breaks, `<`, `>`, `"` or `@`. |

Email and SMS to subscribers go out through the instance's mail server and the SMS provider in Incident Settings.

Below them, administrators have the **Push Notifications** settings, saved on their own: whether people may turn on [push](#push-notifications), the contact address given to push services, and **Replace Keys**.

## Who can see it

| Who | Access |
|---|---|
| Operators and administrators | The overview, event types, events with their runs and deliveries, sources, their samples and refused requests (never secrets), routes and templates, simulating routes and previewing templates. Operators can also cancel waiting runs. |
| Anyone with the **Read notifications** right | The same, without the operator role, except cancelling runs |
| Anyone with the **Retry notifications** right | Cancelling waiting runs |
| Administrators, and anyone with the **Manage notifications** right | Creating, changing, testing and trashing sources, routes, templates, audiences and external subscribers (with their contact methods and preferences), resubscribing contact methods, changing Settings, rotating secrets, previewing mappings and ordering routes |
| Everyone | Their own inbox under the bell (see [Alerts](ALERTS.md#notification-inbox)) |

Events about a server, stack, Swarm or uptime monitor are shown only to people who can read it. Events about no resource (Core itself) are shown to everyone who can open the workspace.

## API

| Method | Path | Access |
|---|---|---|
| GET | `/api/notify/overview`: events in the last 24 hours by severity, counts, the 10 newest events | operator, or Read notifications |
| GET | `/api/notify/event-types` | operator, or Read notifications |
| GET | `/api/notify/events?type=&source=&severity=&limit=&before=` (`type` may be a prefix glob such as `alert.*`; continue with `before=nextBefore`) | operator, or Read notifications |
| GET | `/api/notify/events/{id}` (with runs, deliveries and the routes that do not take it) | operator, or Read notifications |
| GET | `/api/notify/source-presets` | operator, or Read notifications |
| GET | `/api/notify/sources` (`trash=true` for Trash), `/api/notify/sources/{id}` | operator, or Read notifications |
| GET | `/api/notify/sources/{id}/samples`, `/api/notify/sources/{id}/rejects` | operator, or Read notifications |
| POST | `/api/notify/sources` (returns the secret once) | administrator, or Manage notifications |
| PUT, DELETE | `/api/notify/sources/{id}` (DELETE moves it to Trash) | administrator, or Manage notifications |
| POST | `/api/notify/sources/{id}/restore`, `/rotate-secret`, `/map-preview`, `/test` | administrator, or Manage notifications |
| GET | `/api/notify/routes` (`trash=true` for Trash), `/api/notify/routes/{id}` | operator, or Read notifications |
| POST | `/api/notify/routes/simulate`, `/api/notify/routes/{id}/simulate` | operator, or Read notifications |
| POST | `/api/notify/routes`, `/api/notify/routes/order`, `/api/notify/routes/{id}/restore` | administrator, or Manage notifications |
| PUT, DELETE | `/api/notify/routes/{id}` (DELETE moves it to Trash) | administrator, or Manage notifications |
| GET | `/api/notify/templates` (`trash=true` for Trash), `/api/notify/templates/{id}`, `/api/notify/templates/formats` (each format with the Channels that receive it) | operator, or Read notifications |
| POST | `/api/notify/templates/preview` | operator, or Read notifications |
| POST | `/api/notify/templates`, `/api/notify/templates/{id}/restore` | administrator, or Manage notifications |
| PUT, DELETE | `/api/notify/templates/{id}` (DELETE moves it to Trash) | administrator, or Manage notifications |
| GET | `/api/notify/subscribers` (`kind=`, `q=`, `trash=1`), `/api/notify/subscribers/{id}`, `/{id}/preferences`, `/{id}/contact-methods` | operator, or Read notifications |
| POST | `/api/notify/subscribers`, `/{id}/restore`, `/{id}/contact-methods`, `/{id}/contact-methods/{cid}/verify`, `/{id}/contact-methods/{cid}/test` | administrator, or Manage notifications |
| PUT, DELETE | `/api/notify/subscribers/{id}` (DELETE moves it to Trash), `/{id}/preferences` (PUT), `/{id}/contact-methods/{cid}` | administrator, or Manage notifications |
| GET | `/api/notify/subscriber-summaries` (each subscriber's verified contact kinds, unsubscribes, quiet hours, mute, audiences and whether they are reachable), `/api/notify/subscribers/{id}/unsubscribes`, `/{id}/deliveries` (the last 200) | operator, or Read notifications |
| POST | `/api/notify/subscribers/{id}/unsubscribes/{cid}/undo` (resubscribe an external subscriber's contact method) | administrator, or Manage notifications |
| GET | `/api/notify/settings` | operator, or Read notifications |
| PUT | `/api/notify/settings` (with the `version` read; a stale one is refused with 409) | administrator, or Manage notifications |
| GET | `/api/notify/audiences` (`trash=1`), `/api/notify/audiences/{id}`, `/{id}/resolve` | operator, or Read notifications |
| POST | `/api/notify/audiences`, `/api/notify/audiences/{id}/restore` | administrator, or Manage notifications |
| PUT, DELETE | `/api/notify/audiences/{id}` (DELETE moves it to Trash) | administrator, or Manage notifications |
| POST | `/api/notify/runs/{id}/cancel` | operator, or Retry notifications |
| GET, PUT | `/api/me/notify/preferences` (yours; PUT keeps the mute) | any role |
| PUT | `/api/me/notify/mute` (`until`, or null to unmute) | any role |
| POST | `/hooks/notify/{slug}`, `/hooks/notify/{slug}/{token}` | the sender, verified as the source requires |
| GET, POST | `/u/{token}` (the unsubscribe page, and unsubscribing) | anyone with the signed link |

`/api/notifications` remains your inbox (see [Alerts](ALERTS.md#api)).

## Verification

`internal/modules/notify` `TestAlertsBecomeEvents` runs on PostgreSQL. It raises, escalates, re-raises at the same level, resolves and notifies alerts, and checks that exactly the expected events are recorded with their types, actions, severities, details and deduplication keys. It also covers:

- the catalogue, including a plugin type added on first sight;
- listing, filtering by type glob and severity, paging, and reading one event;
- hiding events about resources the person cannot read;
- refusing viewers;
- the overview;
- pruning after the kept days, which leaves alerts in place.

Sources are covered on PostgreSQL by:

- `TestSignedWebhookSource`: a Generic Webhook source signed with a timestamped HMAC end to end, including slugs, secrets never listed, signed deliveries, learned types, replays, stale timestamps, wrong secrets, recorded refusals, masked samples, rotation with its 24-hour overlap, deduplication (open, update, dropped, resolve), a failing mapping, Map Preview with the template guard, Trash and restore, the built-in source refusing changes, and a preset that does not exist being refused.
- `TestRemovedPresetSource`: a source whose built-in preset a later release removed is still listed, verifies, maps and deduplicates deliveries with its own settings, and can still be edited.
- `TestGitLabPreset` and `TestAuthentikPreset`: the presets' mappings on recorded payloads in each sender's documented shapes (`internal/modules/notify/testdata`), checking types, titles, bodies, links, subjects, severity, deduplication, resolution, fields, secret-looking context left out, and what is dropped.
- `TestPresetSource`: a GitLab source adds its event types once, refuses a wrong token, answers a repeated `X-Gitlab-Event-UUID` as a duplicate, drops a running pipeline, and resolves a failed pipeline with the next success.
- `TestSourceVerificationMethods`: token, bearer, basic, base64 HMAC and path verification, each with a right and a wrong secret.
- `TestSourceLimits`: allowed addresses, the 1 MiB limit, the rate limit with `Retry-After`, the failure alert and its resolution, and refused settings.
- `internal/server` `TestNotifySourceHook`: the public endpoint through the whole server, and who may read and change sources.

Routes are covered on PostgreSQL by `TestRoutes`, which sends events from a webhook source through real routes to local webhook Channels and delivers them:

- priority order, Stop Here, a filter step, and a disabled Channel skipped;
- the event's runs, deliveries and unmatched routes, and route sends on the Deliveries page;
- a delay cancelled by a resolution, and one that sends after it;
- throttling;
- quiet hours holding a warning until they end, while a critical event passes;
- simulating saved and unsaved routes, which sends nothing;
- cancelling a waiting run, a run cancelled because its route changed, ordering, Trash, and refused settings.

`TestQuietUntil` checks schedules that cross midnight and skip days.

Digest and Escalate are covered on PostgreSQL by `TestDigestAndEscalate`, with a stand-in for Incidents: one Digest per route and refused settings; a critical event skipping the digest; three events and a resolved one collected, the list's In Digest state, simulation, and one message listing the three after the window, with the collected runs' traces and the Events filter by digest; an Escalate step opening and joining an incident, waiting for acknowledgement, going on once acknowledged, the list's states, resolutions passed on to Incidents, and an incident resolved before anyone acknowledged it. `TestPerSubscriberDigest` checks how Per Subscriber splits Channels and people. `internal/server` `TestNotifyEscalate` runs the step against Incidents itself: the incident's severity, policy and route, a second event joining it, acknowledgement carried back to the runs, and the incident resolving only once both events have.

`internal/modules/alerts` `TestDestinationsBoundToRow` checks that Channel destinations saved the old way still open, are re-encrypted for their row when Core starts (once), and stop opening when copied to another Channel. `internal/modules/encryption` `TestReport` reads both kinds.
- `TestRecipientPreview`: how a recipient is reached: an unsubscribed method, a format they do not take, quiet hours and a mute, at a fixed time.
- `TestSubscribersAndAudiences`: people as automatic subscribers, external subscribers with versions, Trash and restore, contact methods passed to incidents (refused for people), preference checks, audiences of every kind and whom they reach, and a route sending to audiences: minimum levels, mute and Required, one unsubscribe link per message, a forged token refused, an unsubscribed method left out, quiet hours holding and releasing, critical events passing, and an hourly digest sent as one message with its unsubscribe link.
- `TestNotifySettings`: defaults, refused values, saving with versions and a conflict, the sender name, a new source's rate limit, the daily digest time in a subscriber's zone, pruning by the kept days, the Subscribers page's summaries, unsubscribes, resubscribing (refused for a method that is not unsubscribed, and audited) and deliveries.
- `TestPreferenceRows`: the most specific preference row wins, and contact kinds fall under their formats.
- `TestInbox`: old inbox settings carried over on upgrade and kept in preferences, alerts reaching inboxes by preferences, a route reaching a person's inbox without a contact method (with its source, route and link), snooze, archive, unarchive and unread, mute (kept when preferences are saved) and Required routes passing it.
