# Flows: WeManageIt Nodes

Graph Flows can use WeManageIt itself: run Actions and Procedures, change Stacks, run commands on Servers, work with incidents, send alerts, start Runbooks, check the change calendar, and query Observe and Inventory. A WeManageIt Event trigger starts a Flow when something happens in WeManageIt. The nodes are in the WeManageIt group of `GET /api/flows/node-types`. See [Flows](FLOWS.md) for graph Flows in general.

## How the Nodes Act

Each node calls WeManageIt's own API inside Core, as the person the run acts as. That is whoever started the run, or for a run the Flow's own triggers started (Webhook, Form or WeManageIt Event), whoever last saved the Flow. The run's owner needs run access to the Flow ([Flows: Who a Run Acts As](FLOWS.md#who-a-run-acts-as)). The call is checked exactly as the same request made in the app would be:

- **Permissions and resource rules:** the node can do only what that person can do. A delegation that let the run start does not carry over, so a node never runs with a raised role.
- **Stack locks** apply.
- **The change calendar** applies, with the change's origin recorded as an automation.
- **The audit trail:** each call is recorded as the person's request.

A disabled or removed person's runs can no longer use WeManageIt nodes.

## Approvals on Every Run

The **infrastructure nodes** are:
- Run Procedure
- Stack, for deploy, pull, start, stop and down
- Run Command on Server
- Run Action, for an Action that makes changes
- Create Proxmox Guest
- CrowdSec: Ban Address
- Create, Destroy and Resize Cloud Server

Actions make changes unless the change calendar's Action settings mark them otherwise.

Each run of an infrastructure node goes through these steps:

1. **Check.** The node works out its targets for all its items and checks two things: that the person may do each operation, and that the change calendar allows it now. If either fails, the node fails at once and asks nobody. A freeze that needs a change request fails the node too: get the change approved, then run the node again.
2. **Ask.** The node opens one Approval for the whole run, whatever its number of items. The Approval names the operation and every target, for example "Deploy Stack web" or "Run `systemctl restart nginx` on Server prod-1". Its description adds the Flow, the run, who it acts as, what started it, and any change calendar warnings. The run waits, without holding an execution, until someone answers or the wait ends.
3. **Run.** Once approved, the node runs each operation as the person. Permissions and the change calendar are checked again at this point.
4. **Audit.** The node writes `flow.node.<operation>` (for example `flow.node.stack.deploy`) with the Flow, run, node, target, approver and outcome.

The Approval is for exactly what it showed. If the node's targets come out differently when the run resumes, it fails rather than doing something nobody approved.

**Run Action** on an Action placed on [Server hosts](ACTIONS.md#scripts-on-server-hosts) asks twice: the node's Approval above, then the host run's own [Approval](APPROVALS.md#scripts-on-server-hosts) naming the script's SHA-256 and every Server. **Run Without Approval** never covers runs from a Flow. The person the run acts as must be an instance administrator, not raised by a permission, with manage access to every target. Inline scripts in a Flow cannot run on Server hosts.

**Settings on every infrastructure node:**

| Setting | Default | Notes |
|---|---|---|
| Approvers | workspace admins | The groups who may approve. |
| Wait for approval | 24 hours | A minute to 30 days. |
| Not whoever started the run | on | When on, the person who started the run can't approve it. |
| Require Recent Sign-In | on, locked | The approver signs in again within five minutes, or confirms it's them, before approving. These nodes change infrastructure, so it cannot be turned off; Flows saved before it existed ask for it too. |

**There is no way to turn the Approval off,** with one exception: [CrowdSec: Ban Address](flow-nodes/crowdsec-ban-address.md#ban-without-an-approval) can ban within limits that someone who may ban addresses has set. Test runs from the Builder ask too. Pinned data stands in for a node in test runs, so a pinned infrastructure node does nothing and asks nothing.

**If Core restarts mid-run,** a resumed run does not repeat an operation. It follows a job it already queued, or keeps a result it already had. A command on a Server whose outcome was lost is not run again; the node fails and asks you to check the Server. A failed operation is retried when the node retries.

## Nodes

| Node | Does | Items out |
|---|---|---|
| [Run Action](flow-nodes/run-action.md) | Runs an Action with inputs. | What the Action returns. |
| [Run Procedure](flow-nodes/run-procedure.md) | Runs a Procedure, by name or ID, and by default waits for it to finish. | `{job, state, label, log, seconds, procedure}` |
| [Create Proxmox Guest](flow-nodes/create-proxmox-guest.md) | Plans a Proxmox virtual machine or container from a profile or template, then creates it, internal only, and by default waits for it. | `{job, state, label, log, seconds, guest}` |
| [Create Cloud Server](flow-nodes/create-cloud-server.md) | Creates a server at a cloud provider with the agent on it, after an Approval of the server and its price. | `{operation, server}` |
| [Wait For Agent](flow-nodes/wait-for-agent.md) | Waits until the agent on a new cloud server has enrolled. | `{server}` |
| [Destroy Cloud Server](flow-nodes/destroy-cloud-server.md) | Destroys a server WeManageIt created, after an Approval. | `{operation, server}` |
| [Resize Cloud Server](flow-nodes/resize-cloud-server.md) | Stops, resizes and starts a cloud server, after an Approval of the new price. | `{operation, server}` |
| [Snapshot Cloud Server](flow-nodes/snapshot-cloud-server.md) | Takes a snapshot of a cloud server WeManageIt created. | `{operation, server}` |
| [Get Cloud Prices](flow-nodes/get-cloud-prices.md) | Lists the sizes provider connections offer, cheapest first. | one item per size and location: `{connection, type, location, vcpus, memoryMb, monthly, currency, …}` |
| [Report Cloud Capacity](flow-nodes/report-cloud-capacity.md) | Tells Cloud how full a server is, what it earns, or how many orders wait for a pool. | `{reported}` |
| [CrowdSec: Ban Address](flow-nodes/crowdsec-ban-address.md) | Bans an address or range with CrowdSec on chosen Servers and connections, for a while and with a reason. Never bans protected addresses. | `{ban}`: the request, with each place's result |
| [Stack](flow-nodes/stack.md) | Deploys (optionally pulling images first), pulls, starts, stops or takes down a Stack, or some of its services, and waits for it. Status reads its state, health and services without an Approval. | `{job, state, log, stack, operation}`, or the status |
| [Run Command on Server](flow-nodes/run-command-on-server.md) | Runs a one-line command (up to 4096 bytes, 1 to 600 seconds) on agent-managed Servers, in a terminal session of its own that closes afterwards. Fails on a non-zero exit code or a timeout unless told not to. At most 64 Servers at once. | One per Server: `{server, command, exitCode, output, timedOut}` |
| [Page On-Call](flow-nodes/page-on-call.md) | Page an escalation policy, whoever is on call on a schedule, or a person, with a key that keeps a lasting problem to one page. | The incident, and whether it was open already |
| [Incident](flow-nodes/incident.md) | Create, Update, Acknowledge, Investigate, Mitigate, Resolve, Reopen, Get, or List with filters (state, search, severity, limit). | The incident, or one per incident |
| [Stack or Container](flow-nodes/stack-or-container.md) | Inside a [tenant](FLOWS.md#inside-a-tenant) only: starts, stops, restarts, deploys or lists the tenant's own Stacks and containers. | What it acted on, or one per Stack or container |
| [Send Alert](flow-nodes/send-alert.md) | Notify (sent once), Raise (open until resolved) or Resolve, at info, warning or critical. It goes through the alert routing rules, or straight to chosen Alerters of any kind (Slack, Teams, PagerDuty, Opsgenie, ntfy, email, webhook and every other kind). | `{mode, key, alerters, routed}` |
| [Wait for Approval](flow-nodes/approval.md) | Waits for someone to approve, up to 30 days. | Its items, each with `approval` |
| [Start Runbook](flow-nodes/start-runbook.md) | Starts a Runbook run for people to work through, optionally on a Server or Stack and for an incident. The run's steps keep their own Approvals and gates. | `{run, link}` |
| [Check Change Calendar](flow-nodes/check-change-calendar.md) | Says whether a change to some Servers and Stacks may run now. | Its item, with `change` (the decision), on **allowed** or **blocked** |
| [Get Readiness](flow-nodes/get-readiness.md) | Reads a service's readiness scorecard, to ask before deploying one that is not ready. | Its item, with `readiness` (score, level, what is missing), on **ready**, **notReady** or **unknown** |
| [Get SLO Status](flow-nodes/get-slo-status.md) | Reads how much error budget an SLO has left, to hold risky work while it is nearly spent. | Its item, with `slo` (state, budget left, burn rate), on **enough**, **low** or **unknown** |
| [Query Observe](flow-nodes/query-observe.md) | A PromQL metrics query (range, or latest value only) or a LogQL logs query, over a time range such as `now-1h` to `now`. | One per series `{name, labels, points, value}`, or per log line |
| [Write to Observe](flow-nodes/write-observe.md) | Writes a metric sample or a log line to Observe, labelled with a Server the run may change. | Its items, each with `observe.accepted` |
| [Work Issue](flow-nodes/work-issue.md) | Create, Update, Transition, Comment, Link, Assign, Get, Search (WQL) or Bulk change Work issues, with the run actor's rights in each project. | The issue, one per found issue, or the bulk result |
| [Secret](flow-nodes/secret.md) | Gives a secret's reference, or asks for a rotation, which waits for an administrator unless its policy is automatic. Never a value. | `{name, reference}` or `{name, runId, state}` |
| [Search Inventory](flow-nodes/search-inventory.md) | Search assets (text, kinds, tag, other filters), Get one, its Relationships (to depth 4), or the Impact of an operation such as stop or reboot. | One per asset or relationship, or the impact |
| [Run Plan](flow-nodes/run-plan.md) | Starts a plan of an infrastructure-as-code environment as the Flow's owner. Never applies. | `{run, link}` |
| [Run Playbook](flow-nodes/run-playbook.md) | Starts a check (check mode) of an Ansible environment's playbook, optionally limited to hosts and tags; it connects to hosts only as the Check Login with Automatic Checks On Hosts. Never runs it for real. | `{run, link}` |

**Choosing targets.** Procedures, Stacks and Servers can be named by name or ID, and names can come from expressions. If a name matches more than one, the node fails and asks for the ID.

**Alerts sent by Flows** have the type `flow`, so routing rules can select them. Their keys are kept under `flow:`, so a Flow can resolve only alerts Flows raised. Without a key, a raised alert's key is the Flow and node.

The nodes use these endpoints:
- `POST /api/procedures/{id}/run`
- `POST /api/stacks/{id}/{action}` and `GET /api/stacks/status`
- `/api/terminals`
- `POST /api/crowdsec/ban`, `GET /api/crowdsec/connections` and `GET /api/crowdsec/requests`
- `/api/cloud/servers`, `/api/cloud/operations`, `/api/cloud/pools` and `GET /api/cloud/providers/{id}/catalog`
- `/api/incidents`
- `POST /api/alerts/send`
- `POST /api/runbooks/{id}/runs`
- `POST /api/changes/check`
- `POST /api/observe/query`
- `/api/inventory`
- `POST /api/iac/environments/{id}/plan`
- `/api/work/issues`, `/api/work/search` and `POST /api/work/bulk`

## Notification Event Trigger

A **[Notification Event](flow-nodes/notification-event.md)** trigger starts its Flow when a notification route's **Run Flow** step names it, with the event as the run's item ([Notifications](NOTIFICATIONS.md#run-flow)). The events below are notification events too, so a route can pick them, with their severity and subject, and start a Flow; Work events are the exception and only start Flows (see below).

## WeManageIt Event Trigger

A **[WeManageIt Event](flow-nodes/wemanageit-event.md)** trigger starts its Flow when one of the events it lists happens. The event comes in as the run's item, with `event` and `at` added.

| Group | Events |
|---|---|
| Incidents | `incident.triggered`, `incident.updated`, `incident.acknowledged`, `incident.investigating`, `incident.mitigated`, `incident.resolved`, `incident.reopened`, `incident.escalated`, `incident.note_added` |
| Alerts | `alert.opened`, `alert.escalated`, `alert.resolved` |
| Stacks | `stack.deployed`, `stack.pulled`, `stack.failed` |
| Procedures | `procedure.succeeded`, `procedure.failed` |
| Runbooks | `runbook.completed`, `runbook.failed`, `runbook.abandoned` (not test runs) |
| Approvals | `approval.approved`, `approval.rejected` |
| Errors | `error.new` (an application's first event of a new issue), `error.returned` (a resolved or ignored issue is back) |
| Business | `business.customer.added`, `business.health.dropped` (a customer's health score fell below 60), `business.customer.no_contact` (nothing logged for 90 days), `business.playbook.started` (someone started the Flow from a company's page) |
| Work | `work.issue.created`, `work.issue.updated`, `work.issue.transitioned`, `work.issue.resolved`, `work.issue.commented`, `work.issue.sla_breached` (an open issue passed its due date, once per due date), `work.issue.linked`, `work.issue.moved`, `work.issue.deleted`, `work.issue.work_logged`, `work.issue.button` (someone ran the rule from the issue), `work.sprint.started`, `work.sprint.ended`, `work.version.created`, `work.version.released` |
| Development, for each Work issue named | `work.code.branch_created`, `work.code.commit_pushed`, `work.code.merge_request_opened`, `work.code.merge_request_merged`, `work.code.build_succeeded`, `work.code.build_failed`, `work.code.deployment_succeeded`, `work.code.deployment_failed` |

Work events carry the issue's `id`, `key`, `summary`, `status`, `statusCategory`, `priority`, `assignee`, `assigneeId`, `reporter`, `reporterId`, `parentId`, `project`, `type`, `labels`, `components`, `dueDate`, `actor` and `link`, never comment or description text. Some say more: `work.issue.updated` names the fields that changed in `changed`, such as `priority`, `assignee`, `dueDate` or a custom field's name; `linked` has `linkedIssueId` and `linkType`, `moved` the `fromKey`, `work_logged` the `minutes`, and development events the `ref`, `title`, `url` and `environment`. Sprint and version events carry their `id` and `name` with the `project`, and a version its `releaseDate`. The person the run acts as must be able to browse the issue. They are not notification events, so no notification route sends them to its audience: people get their own Work notices through their [notification preferences](NOTIFICATIONS.md) instead ([Work](WORK.md#notifications)). For scheduled rules, use a Schedule trigger with a Work Issue search.

[Business](BUSINESS.md#playbooks) events carry the customer's `companyId`, `company` and `kind`, with its `owner` and `ownerId`, the account of whoever looks after it. The person the run acts as must be able to read customers. They are not notification events.

[Errors](ERROR-TRACKING.md#flows) events carry the issue's `id`, `number`, `title`, `culprit`, `level`, `environment`, `release` and `path`, with its `project` and `projectId`. The person the run acts as must be able to read errors. An application starts at most 10 of these a minute. The texts come from the application, and for a website from anyone who opens it, so treat them as untrusted. They are not notification events either: Errors sends its own alerts.

You can narrow which events start the Flow in three ways:
- **Severity at most:** for incidents, where 1 is the most severe.
- **Only when:** fields the event must have, where a trailing `*` matches any ending (`{"stack": "web*"}`).
- **Condition:** an expression on the event's item, such as `{{ $json.level === "critical" }}`.

**Who the run acts as.** An event-triggered run acts as whoever last saved the Flow. That person must still be an active user with run access to the Flow ([Who a Run Acts As](FLOWS.md#who-a-run-acts-as)), and must be able to read what the event is about; otherwise the event is skipped, Core's log says why, and a lost run access is audited as `flow.run.blocked`. Save the Flow again to take it over.

**Loop guard.** An event that a Flow's run caused does not start that Flow again. Chains of Flows starting each other stop after 5 runs, and each Flow takes at most 20 events a second. Every stop is logged.

**Ordering.** Events are delivered after their change is committed. Stack, Procedure, Runbook and approval events fire when the execution or run ends.

## Verification

- `go test ./internal/modules/flows/ -run 'WMI|EventTrigger|FrameItems'` covers:
  - the nodes' parameter checks and registry;
  - trigger matching;
  - target lookup and labels;
  - Observe frames.
- `go test ./internal/server/ -run TestWMINodes` (needs `TEST_DATABASE_URL` and `DENO_BIN`) runs Flows through the whole server:
  - Run Action and Run Procedure each wait for their own Approval, in turn, and are audited;
  - by default the starter can't approve;
  - a Stack that doesn't exist fails the node before it asks;
  - Incident, Send Alert (raise and resolve) and Check Change Calendar run as the actor;
  - bad parameters are refused on save;
  - a WeManageIt Event trigger starts a Flow on a matching incident and not on a filtered one, and the incident that Flow opens does not start it again.
