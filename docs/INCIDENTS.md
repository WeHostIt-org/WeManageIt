# Incidents and on-call

**Incidents** turn alerts and other signals into problems a person owns. Each one has a severity, a state, responders and a timeline. **On-call schedules** and **escalation policies** decide who is paged, and when the page moves on to the next person. **Reviews** close the loop afterwards. The design and its decisions are in [design/incidents-oncall.md](design/incidents-oncall.md).

Alerts stay as they are. Alerters keep notifying, and incidents are added on top.

## Where it lives

The **Incidents** header area has these pages:

- **Incidents overview**: open incidents, who is on call now, and MTTA and MTTR for 30 days. When no rule is on yet, it offers **Turn on**.
- **Incidents**: the list, with filters. Each incident has its own page, `#incident/<number>/<tab>`, with Overview, Timeline, Review, Pages and Proposals tabs.
- **On-call**: schedules and their overrides.
- **Escalation policies**: the policies, with who each step would page now.
- **My on-call**: your shifts and incidents, your contact methods and your notification rules.
- **Incident reports**: MTTA, MTTR and on-call load.
- **Incident rules**, **Inbound integrations** and **Incident settings**: administrators and the Incident management right.

Status's public incidents are now **Status page incidents**.

## Where incidents come from

| Source | How |
|---|---|
| Alerts | Every alert, of any type, goes through the incident rules. That covers uptime monitors, containers, backups, plugins and Observability rules. The built-in rule *Critical alerts* (critical alerts become SEV2 incidents) ships off. |
| Inbound events | `POST /hooks/incidents/events/<integration>` with `Authorization: Token <token>`. Accepts PagerDuty Events v2 bodies, Alertmanager and Grafana webhooks, or `{title, severity, dedupKey, action, details}`. |
| Failed executions | Execution rules: root runs of Actions and Flows that fail, in the workspaces, items, folders or tags a rule names. |
| Vulnerability findings | Vulnerability rules: new findings, with conditions on CVSS, known exploitation (KEV) and whether a fix is available. |
| Compliance | The compliance module opens incidents through `incidents.Open`. |
| By hand | **Declare incident** (operators). |

Rules are evaluated in order, and the first that matches decides. A rule can open an incident, suppress one (record it but page nobody) or ignore the signal. Conditions include types, levels, servers, stacks, monitors and tags, inventory assets, projects and stages, and **label matchers** (`=`, `!=`, `=~`, `!~` over alert details, such as `label.team` on Observability alerts).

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
- **Escalation policies.** Each step pages people, schedules or groups, then waits for an acknowledgement. Steps nobody can be paged on are skipped. When nobody acknowledges, administrators get an **incident_unrouted** alert, which closes once someone takes the incident.
- **Contact methods.** These are your own: email, SMS, ntfy, Pushover, Slack, Discord, Teams, Telegram, Matrix or a webhook.
  - They are stored sealed, and only a hint is ever shown.
  - Addresses on private networks are refused unless an administrator allows the host.
  - Email and SMS are verified with a code; the others by a test that succeeds.
- **Notification rules** say which method is paged at once and which after a delay, for each urgency. Pages not sent yet are cancelled once someone acknowledges.
- **Paging providers.** Email and SMS go out through a paging provider. That is the incident's team's provider, then its asset owner's, then its workspace's, then the instance's. Email falls back to the instance mail settings.
- **Acknowledge links.** Every page carries an acknowledge link, and ntfy shows it as a button. Opening the link changes nothing until you press **Acknowledge**. Links only ever acknowledge, never resolve. They expire after 24 hours by default.
- **Maintenance windows** (Status → Maintenance) can cover servers, stacks, services and incident rules. Incidents about them still open, but nobody is paged. When the window ends, incidents still open are paged, unless the window says not to.
- **When Core itself is down**, Core cannot page anyone. Give the uptime **watchers** a dedicated ntfy topic or Pushover group, and subscribe the on-call phone to it. Watchers never receive people's contact methods.

## Reviews, metrics and the timeline

- **The timeline** merges the incident's own events and notes with its alerts. It also shows executions, audited changes and deployments, and uptime state changes on the incident's resources, within its window. For audited changes it shows only the action, actor and outcome.
- **Reviews** have Markdown sections. A review is published by the commander, its owner or Incident management, and stays read-only until reopened.
- **Action items** have an owner, a due date and an optional https ticket link.
- **Publishing to a status page** creates or links a status page incident. The public text is written separately.
- **Reports** show MTTA, MTTR and time to mitigate (mean, median and p90), the share acknowledged within five minutes, and pages per person including those outside 08:00–20:00 UTC. Merged, wholly suppressed and retroactive incidents are left out.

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

## API

See the [OpenAPI contract](openapi.json): `/api/incidents…`, `/api/incident-rules…`, `/api/incident-integrations…`, `/api/oncall/…`, `/api/escalation-policies…`, `/api/me/contact-methods…`, `/api/me/notification-rules`, `/api/incident-providers…`, `/api/incident-assets/…`, `/api/action-items` and `/api/auth/scopes`.

## Verification

- `internal/modules/incidents` unit tests cover the shift calculator (daylight saving in London, restrictions past midnight, layer precedence, overrides, inactive people), rule matching with label matchers, and templates.
- `internal/server` tests:
  - **TestIncidentsCore**: rules, dedup, auto-resolve, reopen, the state machine and roles, notes, merge, the timeline, and resource-mode visibility with responders.
  - **TestOnCallAndPaging**: schedules, overrides, the ICS feed, contact methods behind the SSRF guard, escalation with a fake clock, the unrouted alert, and acknowledge links (GET does nothing, forged forms are refused).
  - **TestIncidentSourcesAndResponders**: Alertmanager and Events v2 integrations, reviews and action items, reports, runbook validation, scoped API keys, proposals answered through approvals, and the context bundle.
- Live checks against real ntfy, Pushover, Twilio, Slack, Teams and Alertmanager are tracked as INC-LIVE.
