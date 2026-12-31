# Incidents and on-call

**Incidents** turn alerts and other signals into problems a person owns. Each one has a severity, a state, responders and a timeline. **On-call schedules** and **escalation policies** decide who is paged, and when the page moves on to the next person. **Reviews** close the loop afterwards. The design and its decisions are in [design/incidents-oncall.md](design/incidents-oncall.md).

Alerts stay as they are. Alerters keep notifying, and incidents are added on top.

## Where it lives

The **Incidents** workspace area has these pages:

- **Incidents Overview**: open incidents, who is on call now, and the mean time to acknowledge (MTTA) and to resolve (MTTR) over the last 30 days, with the dates and how many incidents each comes from. A time that no incident contributed to reads **No Data**. When no rule is on yet, it offers **Turn On**.
- **Incidents**: the list, with filters, and **Declare Incident**. Each incident has its own page, `#incident/<number>/<tab>`, with Overview, Timeline, Review, Pages and Proposals tabs.
- **On-Call**: schedules, their overrides, swaps, handoff notes and who is unavailable, and **Page On-Call**.
- **Escalation Policies**: the policies, with who each step would page now, an editor and a test for each step.
- **My On-Call**: your shifts for the next 30 days, the incidents you are on, when you are unavailable, your shift swaps, push notifications, your contact methods and your notification rules.
- **Incident Reports**: time to acknowledge and resolve, and on-call load.
- **Incident Rules**: the rules in order, each with a switch and up and down buttons, and **Test the Rules**, which shows what a sample alert (type, level and title) would do.
- **Inbound Integrations**: endpoints for Alertmanager, Grafana and other systems, the escalation policy each one pages, and **New Token** and **Delete**. A new integration shows its endpoint and token once.
- **Incident Settings**: the grouping window (5 minutes by default), the reopen window (30 minutes), how long acknowledge links last (24 hours, at most 168), how long resolved incidents and reviews are kept (730 days, 90 to 3650), the private hosts people may page through, whether everyone who can read an incident sees audit details on its timeline, how long a push page waits for its device (60 seconds), whether low-urgency pages wait for the end of a person's quiet hours, and the office hours reports count with.

Incident Rules, Inbound Integrations and Incident Settings are for administrators and the Incident management right.

Status's public incidents are now **Status Page Incidents**, in the Status area ([Status pages](STATUS-PAGES.md#incidents)). How monitors, alerts, incidents and paging fit together is in [Alerts](ALERTS.md#from-a-check-to-a-page).

### In other workspaces

Infrastructure, Status, Observe and Security & Access can have an **Incidents** tab of their own under [Related Activity](WORKSPACE-SWITCHER.md#related-activity). It lists the incidents that belong to the workspace, and **All Workspaces** lists the rest with a **Workspace** column. An incident belongs to every workspace that one of these names:

- where it was declared, when that was in a workspace's tab;
- the resources and inventory assets it names, by their kind;
- its alerts, by their type;
- Security & Access, for incidents opened from vulnerabilities or compliance.

Who may read an incident does not change.

## Where incidents come from

| Source | How |
|---|---|
| Alerts | Every alert, of any type, goes through the incident rules. That covers uptime monitors, containers, backups, plugins, compliance and [Observe alert rules](OBSERVABILITY.md#alerting). The built-in rule *Critical alerts* (critical alerts become SEV2 incidents) ships off. |
| Inbound events | `POST /hooks/incidents/events/<integration>` with `Authorization: Token <token>`. Accepts PagerDuty Events v2 bodies, Alertmanager and Grafana webhooks, or `{title, severity, dedupKey, action, details}`. |
| Failed executions | Execution rules: root runs of Actions and Flows that fail, in the workspaces, items, folders or tags a rule names. |
| Vulnerability findings | Vulnerability rules: new findings, with conditions on CVSS, known exploitation (KEV) and whether a fix is available. |
| Compliance | The compliance module opens incidents through `incidents.Open`. |
| Service desks | A desk's **Escalation Policy** opens one for new requests of chosen types and for missed SLAs ([Work](WORK.md#on-call)). |
| By hand | **Declare Incident** (operators). |

Rules are evaluated in order, and the first that matches decides. A rule can open an incident, suppress one (record it but page nobody) or ignore the signal. Conditions include types, levels, servers, stacks, monitors and tags, inventory assets, projects and stages, and **label matchers** (`=`, `!=`, `=~`, `!~` over alert details, such as `label.team` on Observe alert rules).

- **Deduplication.** One incident per key is open at a time.
- **Reopen.** A signal arriving within the reopen window (30 minutes by default) reopens the incident that resolved.
- **Grouping.** Signals about the same service asset, within the grouping window, join one incident.
- **Auto-resolve.** An incident resolves on its own when every alert it came from has resolved.

## States

**Triggered → Acknowledged → Investigating → Mitigated → Resolved.**

- Acknowledging stops escalation.
- An escalation policy can let an acknowledgement lapse after a set time.
- Resolving opens a draft review for SEV1 and SEV2.
- An incident resolved within the last 7 days can be reopened.

## Who sees and acts

- **Seeing an incident.** You see it when you can read every resource it names (as for alerts), when you are a responder on it, or when you are on its policy's team. In roles mode, everyone sees incidents. In resource mode, incidents are filtered.
- **Acting on it.** Responders can acknowledge and resolve their own incidents even as viewers; the audit trail records "incident responder".
- **Operators** act on every incident they can see.
- **Incident management.** This right covers rules, integrations, schedules, policies, providers and runbooks. It comes with the Incident manager, Deployment operator and DevOps templates.

## Paging

- **Schedules.** A schedule has layers (daily, weekly or custom rotations) with time-of-day restrictions, plus overrides. Daily and weekly handoffs follow the wall clock across daylight saving changes. Participants can cover shifts themselves, and a private ICS feed is available.
- **From Notifications.** A Notifications route's [Escalate step](NOTIFICATIONS.md#escalate) opens an incident with a policy, or joins the one it opened for the same group. The incident's page names the route and links each event; acknowledging it marks the route's runs acknowledged, and with Resolve the Incident When the Event Resolves it resolves once every event has.
- **Escalation policies.** Each step pages someone, then waits for an acknowledgement. Steps nobody can be paged on are skipped. The steps can repeat up to 9 times. When nobody acknowledges, administrators get an **incident_unrouted** alert, which closes once someone takes the incident. That alert never opens an incident itself, whatever your rules say.
  - A step's targets are who is **On Call Now** on a schedule, who is **Next On Call** after them, a **Person**, **Everyone in a Group** or **A Group's Managers**, up to 10.
  - A step can choose its methods: push, SMS, email or chat. Someone who has none of them is paged through their own rules. With none ticked, everyone's own rules decide.
  - A step can also post to up to 5 Alerters, such as a service that makes voice calls. Administrators choose them.
  - **Test** on a step sends a message marked as a test to whoever it would page now and says how each went. No incident opens. Each person can send 3 in 10 minutes.
- **Page On-Call.** Operators page a policy, whoever is on call on a schedule, or one person, from the On-Call page, `POST /api/oncall/page` or the [Page On-Call](flow-nodes/page-on-call.md) Flow node. It opens an incident. With a `key`, a second page about the same thing joins the open incident and pages nobody again. One person or key opens at most 20 new pages in 10 minutes.
- **Contact methods.** These are your own: a browser or phone with [push notifications](NOTIFICATIONS.md#push-notifications) on, email, SMS, ntfy, Pushover, Slack, Discord, Teams, Telegram, Matrix, Apprise or a webhook.
  - They are stored sealed, and only a hint is ever shown. The audit trail never keeps their fields.
  - Addresses on private networks are refused unless an administrator allows the host.
  - **Apprise** reaches any service Apprise supports (`matrix://`, `signal://`, `msteams://`, `gotify://` and over 100 more) through an Apprise API server: the [Apprise add-on](ADDONS.md#apprise) or your own. Enter its address with a saved configuration's key (`http://user:password@apprise:8000/notify/<key>`), optionally with a tag. Or enter `/notify` with your own Apprise URLs. Pages carry the title, the body with the incident's links, and a type that follows the severity. Apprise URLs whose hosts are private addresses are refused too, because the Apprise server would reach them for you.
  - Email and SMS are verified with a code; the others by a test that succeeds.
- **Notification rules** say which method is paged at once and which after a delay, for each urgency. Pages not sent yet are cancelled once someone acknowledges.
- **Paging providers.** Email and SMS go out through a paging provider. That is the incident's team's provider, then its asset owner's, then its workspace's, then the instance's. Email falls back to the instance mail settings.
- **Acknowledge links.** Every page carries an acknowledge link, and push notifications and ntfy show it as a button. Opening the link changes nothing until you press **Acknowledge**. Links only ever acknowledge, never resolve. Each works once, for the person who was paged; an incident that is triggered again needs the link of its next page. They expire after 24 hours by default.
- **Maintenance windows** (Status → Maintenance) can cover servers, stacks, services and incident rules as well as monitors. Incidents about them still open, but nobody is paged. When the window ends, incidents still open are paged, unless the window says not to. The Maintenance page picks monitors only; the other targets (`targets`), and the switches `suppressPaging` and `pageAfter` (both on by default), are set through `/api/uptime/maintenance`.
- **When Core itself is down**, Core cannot page anyone. Give the uptime **watchers** a dedicated ntfy topic or Pushover group, and subscribe the on-call phone to it. Watchers never receive people's contact methods.

### Delivery and fallback

The Pages tab of an incident shows the stage of each page:

| Stage | Means |
|---|---|
| **Queued** | Waiting for its time in the person's rules |
| **Held for Quiet Hours** | A low-urgency page waiting for the person's quiet hours to end |
| **Retrying** | The last try failed; another follows |
| **Sent** | The service took it |
| **Delivered** | The device showed it. Only push notifications report this |
| **Acknowledged** | The person acknowledged through this page |
| **Failed** | No try worked |
| **Cancelled** | Someone acknowledged before it went out |

A push page that its device does not confirm in time (Incident Settings, 60 seconds by default), and any page that fails for good, falls back once to the person's next method: the next one in their rules, or else another verified method. When there is none and nobody else at the step can be reached, the policy moves to its next step at once. Someone reached by several targets of a step gets one page, and a method with a page of the incident still waiting gets no second one.

### Unavailable, swaps and handoff notes

- **I Am Unavailable** on My On-Call takes you off call for up to 93 days. The next person of each rotation covers you, and policy steps pass over you. Colleagues see when, and only you see the reason. You are warned about schedules that nobody else covers.
- **Swap a Shift** on the On-Call page asks another participant to take one of your coming shifts, optionally for one of theirs. The shift stays yours until they accept; accepting makes the overrides. You can ask at most 20 times in an hour.
- **Handoff notes** belong to a schedule. Its participants and managers read and write them, and whoever comes on call next gets the latest one with the notice that their shift has started.

Asking for a swap, its answer and the start of a shift reach people through their own [preferences](NOTIFICATIONS.md#preferences), as `oncall.swap` and `oncall.shift.started`.

### Rooms in chat

[ChatOps](CHATOPS.md#incident-rooms) can open a room for each new incident: a thread or a channel in Discord, Slack or another chat app. The bot posts the changes there, people write notes on the timeline from it, and it ends with a summary.

## Reviews, metrics and the timeline

- **The timeline** merges the incident's own events and notes with its alerts. It also shows executions, audited changes and deployments, and uptime state changes on the incident's resources, within its window. For audited changes it shows only the action, actor and outcome.
- **Reviews** have Markdown sections. A review is published by the commander, its owner or Incident management, and stays read-only until reopened.
- **Action items** have an owner, a due date and an optional https ticket link.
- **Publishing to a status page** creates or links a status page incident. The public text is written separately.
- **Search.** `in:oncall` searches incidents' text in [Search](SEARCH.md#logs-executions-and-history), with the same visibility as the Incidents list.
- **Reports** show MTTA, MTTR and time to mitigate (mean, median and p90), the share acknowledged within five minutes, and the load on each person: pages, incidents, how many of each came off-hours, pages acknowledged, the median time to acknowledge, and failed pages. Office hours are 08:00–20:00 UTC on weekdays until an administrator changes them in Incident Settings. Merged, wholly suppressed and retroactive incidents are left out.

- **Runbooks.** An incident's page suggests [Runbooks](RUNBOOKS.md#where-runbooks-are-offered) linked to its alert types, Servers, Stacks, assets and tags, and lists runs started from it. Their steps appear on the timeline, and the commander and responders may do a run's manual steps. Incident notifications link to the best match.
- **Change freezes.** An [emergency override](CHANGE-CALENDAR.md#emergency-overrides) of a freeze can name the incident it is for (by number or ID), and some freezes require one. The override, `OVR-<n>`, is noted on the incident's timeline with its freezes, end time and reason.

**What Changed**, on the incident's **Overview**, lists the changes in the two hours before it was triggered, to what it affects or near it on the service map. They are likely related, not the cause. An administrator can have pages list the top ones, for each person only what they may read. See [Recent Changes](CHANGE-TIMELINE.md#what-changed).

## Automated responders

- **Scoped keys.** API keys can carry **scopes**: one model for every route, `group:verb`. The verb is read for GET and write otherwise, or a finer verb. `GET /api/auth/scopes` lists them. The incident scopes are:
  - `incidents:read`
  - `incidents:note`
  - `incidents:acknowledge`
  - `incidents:triage`
  - `incidents:propose`
  - `incidents:resolve`, which is only granted by name, never by a wildcard.
- **Proposals.** A responder with a scoped key proposes an action: run an Action or Flow, resolve, change severity, or merge. The proposal waits as an approval, and the proposer can never approve it. Approving carries it out **as the approver**.
- **Context.** `GET /api/incidents/{id}/context` returns everything a responder needs in one read. It never includes secrets or contact methods.

## Inside a Tenant

A [tenant](TENANTS.md) has incidents and on-call of its own under **On-Call** in its sidebar. The platform's incidents are never shown there, and the platform's lists never show a tenant's. The page has these tabs:

- **Overview**: who is on call now, open incidents, the latest incidents, the coming shifts, and whom a page goes to next when nobody answers.
- **Incidents**, **Schedules**, **Escalation** and **Reports**, as described above. Only the tenant's members can be on a schedule, be paged or own an action item, and an escalation step can page one of the tenant's [groups](TENANTS.md#groups).
- **You**: your shifts, swaps, contact methods and notification rules. Contact methods belong to you, not to the tenant, and are the same in every tenant you are in. Nobody else in the tenant can see an address.
- **Set Up** (Owners and Admins): inbound integrations, each with the policy it pages; **Email and SMS**, the mail server or SMS service pages go out through; and the tenant's own incident settings.

Every member reads incidents. Operators, and people with a custom role that has **On-Call**, open them and page people. Whoever is paged or named as a responder can acknowledge, whatever their role. Owners and Admins set up schedules, policies and integrations.

What differs from the platform:

- Incidents come from the tenant's integrations and from people. The platform's alerts, monitors and findings open none, so rules (through the API) are about events only, and incidents name no Servers, Stacks or assets.
- There are no Alerters, teams, maintenance windows, Runbook suggestions or proposals. Flows, ChatOps rooms and Notifications routes do not run on a tenant's incidents.
- When nobody can be paged, the tenant's Owners and Admins are told in **Notifications**. No alert opens on the platform.
- Pages by email and SMS need the tenant's own provider; the platform's is never used. Its passwords are sealed with the tenant's own [data key](TENANCY.md). Pages reach only the outgoing addresses the platform allows the tenant, and never a private address.
- A tenant's pages go out beside everyone else's. One whose receiver does not answer delays its own pages only.
- Integrations, acknowledge links and calendars stop with the tenant when it is archived. Incident numbers are shared by the whole instance, so a tenant's own have gaps.

## API

See the [OpenAPI contract](openapi.json): `/api/incidents…`, `/api/incident-rules…`, `/api/incident-integrations…`, `/api/oncall/…`, `/api/escalation-policies…`, `/api/me/oncall…`, `/api/me/push…`, `/api/me/contact-methods…`, `/api/me/notification-rules`, `/api/incident-providers…`, `/api/incident-assets/…`, `/api/action-items` and `/api/auth/scopes`.

## Verification

- `internal/modules/incidents` unit tests cover the shift calculator (daylight saving in London, restrictions past midnight, layer precedence, overrides, inactive people), rule matching with label matchers, and templates.
- `internal/server` tests:
  - **TestIncidentsCore**: rules, dedup, auto-resolve, reopen, the state machine and roles, notes, merge, the timeline, and resource-mode visibility with responders.
  - **TestOnCallAndPaging**: schedules, overrides, the ICS feed, contact methods behind the SSRF guard, escalation with a fake clock, the unrouted alert, and acknowledge links (GET does nothing, forged forms are refused).
  - **TestIncidentSourcesAndResponders**: Alertmanager and Events v2 integrations, reviews and action items, reports, runbook validation, scoped API keys, proposals answered through approvals, and the context bundle.
  - **TestOnCallPush**: push pages confirmed by the device, fallback and escalation without a confirmation, acknowledging from the notification, joined pages, policy tests and the report.
  - **TestOnCallPeople**: unavailable people, swaps, handoff notes and shift notices, with who may do what.
  - **TestTenantOnCall**: incidents and on-call inside tenants. Every route is tried on another tenant's and the platform's IDs, and a page goes the whole way from an event to its acknowledge link while another tenant's receiver hangs.
- `web/tests/tenant-oncall.mjs` covers the tenant's page: a schedule, a policy, an integration, an SMS service, an incident from an event, and what a Viewer sees on a phone.
- Live checks against real ntfy, Pushover, Twilio, Slack, Teams and Alertmanager are tracked as INC-LIVE.
