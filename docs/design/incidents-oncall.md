# Incidents and on-call

> **Status:** Built (v1.20.0, merged in !198 with the other core features). User docs: [Incidents and on-call](../INCIDENTS.md).

Status: **approved 2026-10-22**. The user's answers to the open questions are recorded in [Decisions](#14-decisions) and are reflected throughout. Each phase in [Delivery](#11-phased-delivery) is its own commit series.

**Goal.** WeManageIt already knows when something breaks: alerts, uptime monitors, failed executions and vulnerability findings. It tells Alerters about them, but it cannot get a person to take ownership. This design adds the missing layer. **Incidents** collect related signals into one thing a person owns. **On-call schedules** and **escalation policies** decide who is paged, and when the page goes to the next person. **Post-incident reviews** close the loop. The result covers what most teams use PagerDuty, Opsgenie, Grafana OnCall or incident.io for. It lives inside Core, under the same permissions, audit trail and secret handling as everything else.

Four rules shape the design:

1. **Reuse before adding.** Alerts stay the signal store. Alerters and their kind registry (`internal/modules/alerts/kinds*.go`, `direct.go`) deliver every page. The uptime maintenance engine decides when paging is silenced. The approvals module gates what an automated responder may do. The audit trail stays the record of who did what. Incidents add ownership, paging and review on top. They never become a second alert store or a second notification stack.
2. **An incident is never less private than its signals.** A person sees an incident only if they could see every resource it names, or if they were paged for it. The rule is the same `platform.Reach` check that `alerts.scoped` applies today.
3. **Paging must survive the bad day.** Escalation runs on the database with `FOR UPDATE SKIP LOCKED`, so with several HA replicas a page goes out exactly once and is never lost when one replica dies. Every page is a delivery row with retries, and losing a channel never stops escalation. When Core itself is down, Core cannot page anyone, and this design does not pretend it can. The existing [watchers](../STATUS.md#watchers) and [dead-man's switch](../STATUS.md#notifications) remain the backstop (§8).
4. **Links in notifications grant one narrow thing.** An acknowledge link lets one person acknowledge one incident. It does not sign them in, does nothing on `GET`, expires, and is recorded in the audit trail (§6.4).

Sibling designs this one interlocks with, without duplicating them:

| Sibling | What it owns | What incidents take from it |
|---|---|---|
| [Service map and inventory](service-map-inventory.md) | **Inventory assets** (servers, stacks, containers, monitors, the manual `service` kind …), edges, ownership (`inventory_attributes.owner_group`), the optional **project** label, and impact analysis (`POST /api/inventory/impact`) | Assets as routing targets and "affected services", grouping across edges, the blast radius panel (§4.6). Incidents provides the adapters `Incidents(ctx, assetIDs)` and `OnCall(ctx, groupID)` back to it |
| [Compliance and drift](compliance-drift.md) | Findings, waivers and drift | Compliance opens incidents through the injected `OpenIncident(ctx, IncidentRequest)` and posts timeline events with `AddTimelineEvent`. It never closes incidents (§4.1) |
| [Search everything](search.md) | The global search index | An `incident` / `incident-update` record type with a tsvector GIN index added in this module's migration. ACL keys follow §7.1. Commands: *Declare incident*, *Acknowledge*, *Page on-call* |
| [Observability workspace](observability-workspace.md) | Metric and log alert rules, silences before raising, panels and annotations | Its rules raise ordinary alerts of type `observability_rule` (key `obs:<fingerprint>`, with labels, annotations and the generator URL in `Details`). Incidents takes them through alert rules, matching labels with `labelMatchers` (§4.2). Its panels show incidents as annotations through `GET /api/incidents?from=&to=` |
| [Dashboard workspace](dashboard-workspace.md) | The widget catalog | Four widgets: open incidents, on-call now, MTTA/MTTR, and my shifts (§5.4) |
| [Status monitoring](status-monitoring.md) | Monitors, maintenance windows and **public status page incidents** (`uptime_incidents`) | Monitor alerts as a source. The maintenance engine, extended in §3.6. Publishing to a status page (§4.8) |

---

## 1. Goals and scope

### In scope

- **Incidents** opened by rules from **alerts** (every alert type, including uptime monitors, plugin alerts and the Observability workspace's rules), **failed executions** (Actions, Flows, Procedures and Schedules in a workspace), **vulnerability findings**, an **inbound events API** (PagerDuty Events v2-shaped, with Alertmanager and Grafana payloads accepted), or **by hand**.
- **Severity** SEV1–SEV4 and an **urgency** (high or low) derived from it.
- The **state machine**: triggered → acknowledged → investigating → mitigated → resolved, with reopen.
- **Deduplication** by key, **grouping** of related alerts (by key template, time window and the service map), manual **merge**, and **assignment** (commander and responders).
- A **timeline** that merges the incident's own events (state changes, notes, pages, acknowledgements) with related alerts, executions, audit change entries, deployments, uptime events and drift changes.
- **On-call schedules**: layers, rotations, restrictions and overrides, with an ICS feed.
- **Escalation policies**: steps with delays, targets (people, schedules and groups), repeats, acknowledge timeouts and a fallback.
- **Notification routing**: per-person **contact methods** and **notification rules** using ntfy, Pushover, email, Slack, Discord, Teams, webhooks and SMS through a provider (Twilio and the existing SMS presets). Channel posts go to Alerters. People can acknowledge from a link in the notification.
- **Maintenance windows** that suppress paging, extending the existing uptime windows to services, servers and stacks.
- **Post-incident reviews**: notes, action items, and a link to the public status page incident.
- **Metrics**: MTTA, MTTR and time to mitigate, per service, team and severity. Also exported for Prometheus.
- **Runbook links per service**: URLs, wiki pages, or runnable Automation items.
- **Hooks** for a future AI incident responder (§9) and for the service map (§4.6).

### Out of scope (see the benchmark, §12)

- Voice calls, and acknowledging by replying to an SMS. Both are deferred to a later phase with a provider-specific inbound webhook.
- Interactive Slack and Teams apps, where buttons act inside the chat without opening a link. These are deferred too: they need an installed app per workspace, and link buttons cover the need first.
- Automatic grouping by machine learning. Stakeholder subscriptions and incident-wide chat channels created per incident (incident.io's Slack-first model). A mobile app: the web UI is built for phones, and push goes through ntfy or Pushover.
- The AI responder agent itself. Only its API surface is designed here (§9).

---

## 2. Concepts

| Concept | Meaning |
|---|---|
| **Signal** | Something that happened: an alert opening or resolving, a failed execution, a new finding, or an inbound event. Signals are stored where they already live (`alerts`, `jobs`, findings). Incidents link to them. |
| **Incident rule** | An ordered rule that matches signals and decides: ignore, or open or attach to an incident with a severity, a service, an escalation policy and a grouping key. |
| **Incident** | One problem that a person owns. It has a number (`INC-142`), severity, state, linked signals, affected resources and services, responders, a timeline and, after it resolves, a review. |
| **Service** | An **inventory asset** from the service map: usually the manual `service` kind, but any asset (a stack, a website) can be routed to. Incidents name zero or more assets. An asset's **incident settings** (escalation policy, default severity and runbooks) live in this module, keyed by the inventory asset ID. |
| **Team** | An existing IAM **group** ([Permissions](../PERMISSIONS.md#groups)). Schedules, escalation policies and paging providers may belong to a team, and that team's managers edit them. An asset's team is its inventory `owner_group`. No new team concept is added, and Automation workspaces do not own schedules (decision 5). |
| **Paging provider** | The email or SMS account that sends a team's (or a workspace's) pages, so a team can bring its own Twilio or mail account (decision 3, §6.2). |
| **Schedule** | Who is on call when: layers of rotations plus overrides, in an IANA time zone. |
| **Escalation policy** | Ordered steps. Each step pages its targets, then waits a delay for an acknowledgement before the next step. The steps repeat up to N times, then the fallback applies. |
| **Contact method** | A person's own destination: an ntfy topic, Pushover user key, email address, phone number for SMS, Slack or Discord webhook, Teams workflow URL, or a generic webhook. |
| **Notification rule** | A person's "for high urgency, push me at once, then SMS after 5 minutes". |
| **Page** | One delivery of one incident notification to one contact method or Alerter. It is a row with the same retry states as alert deliveries. |
| **Maintenance window** | The existing uptime window, extended to name services, servers and stacks, and to suppress paging. |

---

## 3. Data model

A new module, `internal/modules/incidents`, owns these tables. It migrates them the way every module does: a schema string per version, applied under `pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.incidents.schema'))` and recorded in `module_migrations` as `('incidents', n)`, as in `alerts.New`. Phase numbers in the version comments refer to §11.

All `version integer` columns use the existing optimistic-concurrency convention: updates take the current version and answer 409 when it has changed. Secrets are sealed with `Vault.SealFor` and declared in the module's `audit_secrets.go`, so their bodies are redacted in the audit trail (as in `alerts/audit_secrets.go`). They are never returned and never logged.

### 3.1 Incidents (version 1, phase A)

```sql
CREATE TABLE incident_settings(id integer PRIMARY KEY CHECK(id=1),
 group_minutes integer NOT NULL DEFAULT 5 CHECK(group_minutes BETWEEN 0 AND 1440),       -- default time window for grouping
 reopen_minutes integer NOT NULL DEFAULT 30 CHECK(reopen_minutes BETWEEN 0 AND 1440),    -- re-alert within this reopens instead of opening a new one
 link_hours integer NOT NULL DEFAULT 24 CHECK(link_hours BETWEEN 1 AND 168),             -- acknowledge link lifetime
 retention_days integer NOT NULL DEFAULT 730 CHECK(retention_days BETWEEN 90 AND 3650),
 timeline_audit_details boolean NOT NULL DEFAULT false,                                   -- see §7.4
 version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO incident_settings(id) VALUES(1);

CREATE SEQUENCE incident_number;
CREATE TABLE incidents(id uuid PRIMARY KEY, number bigint NOT NULL UNIQUE DEFAULT nextval('incident_number'),
 title text NOT NULL CHECK(length(title) BETWEEN 1 AND 200), summary text NOT NULL DEFAULT '',   -- Markdown, rendered sanitized
 severity smallint NOT NULL CHECK(severity BETWEEN 1 AND 4),
 urgency text NOT NULL CHECK(urgency IN ('high','low')),
 state text NOT NULL DEFAULT 'triggered' CHECK(state IN ('triggered','acknowledged','investigating','mitigated','resolved')),
 source text NOT NULL CHECK(source IN ('alert','execution','vulnerability','event','compliance','manual','agent')),
 dedup_key text NOT NULL DEFAULT '',
 rule_id uuid, integration_id uuid,
 escalation_policy_id uuid,                    -- FK added in version 3
 escalation_step integer NOT NULL DEFAULT 0, escalation_round integer NOT NULL DEFAULT 0,
 next_escalation_at timestamptz,               -- NULL when nothing is due (acknowledged, resolved, suppressed)
 ack_timeout_at timestamptz,                   -- re-trigger after acknowledgement, when the policy says so
 suppressed text NOT NULL DEFAULT '' CHECK(suppressed IN ('','maintenance','rule')),
 workspace_id uuid REFERENCES workspaces(id) ON DELETE SET NULL,  -- set for execution incidents
 signal_count integer NOT NULL DEFAULT 1, last_signal_at timestamptz NOT NULL DEFAULT now(),
 triggered_at timestamptz NOT NULL DEFAULT now(), acknowledged_at timestamptz, mitigated_at timestamptz, resolved_at timestamptz,
 acknowledged_by uuid REFERENCES users(id) ON DELETE SET NULL, resolved_by uuid REFERENCES users(id) ON DELETE SET NULL,
 resolve_reason text NOT NULL DEFAULT '' CHECK(resolve_reason IN ('','manual','signals','merged','timeout','agent')),
 merged_into uuid REFERENCES incidents(id) ON DELETE SET NULL,
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, created_by_name text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX incidents_open_key ON incidents(dedup_key) WHERE state<>'resolved' AND dedup_key<>'';
CREATE INDEX incidents_due ON incidents(next_escalation_at) WHERE next_escalation_at IS NOT NULL;
CREATE INDEX incidents_open ON incidents(severity, triggered_at DESC) WHERE state<>'resolved';
CREATE INDEX incidents_time ON incidents(triggered_at DESC);

-- What the incident is about. Visibility (§7.1) is decided from these rows.
CREATE TABLE incident_resources(incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 kind text NOT NULL,          -- a permission kind (server, stack, swarm, uptime-monitor, backup-policy …), workspace_item, or asset
 resource_id text NOT NULL, name text NOT NULL DEFAULT '', environment_id uuid,
 asset_id uuid,               -- the inventory asset, when known (§4.6); the service map's incident↔asset link
 PRIMARY KEY(incident_id, kind, resource_id));
CREATE INDEX incident_resources_lookup ON incident_resources(kind, resource_id);
CREATE INDEX incident_resources_asset ON incident_resources(asset_id) WHERE asset_id IS NOT NULL;

-- Signals attached to the incident. Exactly one of the references is set.
CREATE TABLE incident_signals(id bigserial PRIMARY KEY, incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 alert_id bigint REFERENCES alerts(id) ON DELETE SET NULL, job_id text, finding_id text, event_id bigint,
 how text NOT NULL CHECK(how IN ('rule','dedup','group','service','manual','merge','agent')),
 at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX incident_signals_alert ON incident_signals(alert_id) WHERE alert_id IS NOT NULL;   -- an alert belongs to one incident
CREATE INDEX incident_signals_incident ON incident_signals(incident_id, at);

CREATE TABLE incident_responders(incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 role text NOT NULL CHECK(role IN ('commander','responder','paged','subscriber')),
 added_by text NOT NULL DEFAULT '', added_at timestamptz NOT NULL DEFAULT now(), acknowledged_at timestamptz,
 PRIMARY KEY(incident_id, user_id));
CREATE UNIQUE INDEX incident_one_commander ON incident_responders(incident_id) WHERE role='commander';
CREATE INDEX incident_responders_user ON incident_responders(user_id);

-- The incident's own timeline. Related data from other modules is merged at read time (§4.5).
CREATE TABLE incident_events(id bigserial PRIMARY KEY, incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 at timestamptz NOT NULL DEFAULT now(),
 kind text NOT NULL,          -- state, severity, note, assign, page, ack, escalate, signal, merge, link, runbook, status_page, review, proposal, suppressed
 actor_kind text NOT NULL CHECK(actor_kind IN ('user','service_account','system','ack_link','integration')),
 actor_id text NOT NULL DEFAULT '', actor_name text NOT NULL DEFAULT '',
 body text NOT NULL DEFAULT '',          -- Markdown, notes only
 data jsonb NOT NULL DEFAULT '{}',       -- structured facts; never secrets or contact addresses
 pinned boolean NOT NULL DEFAULT false);
CREATE INDEX incident_events_incident ON incident_events(incident_id, at);

-- Signals waiting for rule evaluation (§4.1): written in the signal's own transaction, deleted once handled.
CREATE TABLE incident_signal_queue(id bigserial PRIMARY KEY,
 kind text NOT NULL CHECK(kind IN ('alert','execution','vulnerability','event')),
 ref text NOT NULL,                       -- alert ID, job ID, finding ID or incident_inbound ID
 event text NOT NULL CHECK(event IN ('open','escalate','resolve','fail','acknowledge')),
 at timestamptz NOT NULL DEFAULT now(), attempts integer NOT NULL DEFAULT 0, last_error text NOT NULL DEFAULT '');
```

`number` gives people a short handle such as `INC-142`. It is used in URLs (`#incident/142`), notifications and the CLI. IDs always work too.

### 3.2 Rules and inbound integrations (version 2, phases A and D)

```sql
CREATE TABLE incident_rules(id uuid PRIMARY KEY, name text NOT NULL UNIQUE, position integer NOT NULL, enabled boolean NOT NULL DEFAULT true,
 source text NOT NULL CHECK(source IN ('alert','execution','vulnerability','event','compliance')),
 conditions jsonb NOT NULL DEFAULT '{}',   -- §4.2
 action text NOT NULL CHECK(action IN ('incident','suppress','ignore')),
 severity smallint CHECK(severity BETWEEN 1 AND 4),   -- NULL: map from the signal's level
 asset_id uuid,                                       -- an inventory asset (usually kind service); NULL: resolve from resources
 escalation_policy_id uuid,                           -- NULL: from the service, else none (no paging)
 group_key text NOT NULL DEFAULT '',                  -- template; empty: the signal's own key
 group_minutes integer,                               -- NULL: settings default
 title text NOT NULL DEFAULT '',                      -- template; empty: the signal's title
 stop boolean NOT NULL DEFAULT true,                  -- stop at the first matching rule
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now());

CREATE TABLE incident_integrations(id uuid PRIMARY KEY, name text NOT NULL UNIQUE,
 format text NOT NULL CHECK(format IN ('events_v2','alertmanager','grafana','generic')),
 token_digest bytea NOT NULL,              -- SHA-256 of the 32-byte token; the token is shown once
 token_hint text NOT NULL DEFAULT '',      -- last 4 characters, to tell tokens apart
 enabled boolean NOT NULL DEFAULT true, default_severity smallint NOT NULL DEFAULT 3,
 asset_id uuid, escalation_policy_id uuid,
 last_event_at timestamptz, events_total bigint NOT NULL DEFAULT 0, last_error text NOT NULL DEFAULT '',
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, version integer NOT NULL DEFAULT 1, created_at timestamptz NOT NULL DEFAULT now());

-- Inbound events, kept like alerts so the timeline and dedup can point at them.
CREATE TABLE incident_inbound(id bigserial PRIMARY KEY, integration_id uuid NOT NULL REFERENCES incident_integrations(id) ON DELETE CASCADE,
 dedup_key text NOT NULL, action text NOT NULL CHECK(action IN ('trigger','acknowledge','resolve')),
 summary text NOT NULL, severity text NOT NULL DEFAULT '', source text NOT NULL DEFAULT '',
 details jsonb NOT NULL DEFAULT '{}', links jsonb NOT NULL DEFAULT '[]', received_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX incident_inbound_key ON incident_inbound(integration_id, dedup_key, received_at DESC);
```

A fresh installation gets **one rule, disabled**: *Critical alerts*. It matches every alert at critical level and opens a SEV2 incident with no escalation policy. Enabling it changes nothing for Alerters: alerts keep notifying them exactly as today. It stays off on upgrade, and the empty Incidents overview offers a one-click **Turn on** (decision 1).

### 3.3 Schedules (version 3, phase B)

```sql
CREATE TABLE oncall_schedules(id uuid PRIMARY KEY, name text NOT NULL UNIQUE, description text NOT NULL DEFAULT '',
 timezone text NOT NULL DEFAULT 'UTC', team_id uuid REFERENCES iam_groups(id) ON DELETE SET NULL,
 ics_token_digest bytea,                   -- private ICS feed; NULL when off
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now());

CREATE TABLE oncall_layers(id uuid PRIMARY KEY, schedule_id uuid NOT NULL REFERENCES oncall_schedules(id) ON DELETE CASCADE,
 position integer NOT NULL,                -- higher layers win where they have someone on call
 name text NOT NULL DEFAULT '',
 rotation text NOT NULL CHECK(rotation IN ('daily','weekly','custom')),
 shift_minutes integer NOT NULL CHECK(shift_minutes BETWEEN 60 AND 525600),   -- custom: the shift length
 handoff timestamptz NOT NULL,             -- the first handoff, in the schedule's zone; shifts follow wall-clock time across DST
 participants uuid[] NOT NULL,             -- users, in rotation order; a user may appear more than once
 restrictions jsonb NOT NULL DEFAULT '[]', -- [{days:[1..7], from:"09:00", to:"17:00"}]: on call only inside these
 starts timestamptz, ends timestamptz,
 UNIQUE(schedule_id, position));

CREATE TABLE oncall_overrides(id uuid PRIMARY KEY, schedule_id uuid NOT NULL REFERENCES oncall_schedules(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 starts timestamptz NOT NULL, ends timestamptz NOT NULL CHECK(ends > starts),
 replaces uuid REFERENCES users(id) ON DELETE SET NULL,  -- informational: whose shift it covers
 reason text NOT NULL DEFAULT '', created_by uuid REFERENCES users(id) ON DELETE SET NULL, created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX oncall_overrides_time ON oncall_overrides(schedule_id, starts, ends);
```

Shifts are **computed, not stored**. `oncall.At(schedule, t)` walks the layers from the top. The first layer whose rotation and restrictions put someone on call at `t` wins, and an override covering `t` wins over every layer. The function is pure. Its tests cover DST gaps and overlaps, restrictions that cross midnight, removed and disabled users (skipped, with a warning on the schedule), and `ends` in the past. A disabled or offboarded user drops out of `participants` through the existing offboarding impact list ([AUTHENTICATION.md](../AUTHENTICATION.md)). The schedule shows a gap warning wherever nobody is on call within the next 14 days.

### 3.4 Escalation policies (version 3, phase C)

```sql
CREATE TABLE escalation_policies(id uuid PRIMARY KEY, name text NOT NULL UNIQUE, description text NOT NULL DEFAULT '',
 team_id uuid REFERENCES iam_groups(id) ON DELETE SET NULL,
 repeats integer NOT NULL DEFAULT 0 CHECK(repeats BETWEEN 0 AND 9),        -- run the steps again this many times
 ack_timeout_minutes integer NOT NULL DEFAULT 0 CHECK(ack_timeout_minutes BETWEEN 0 AND 1440),  -- 0: an acknowledgement holds
 alerter_ids uuid[] NOT NULL DEFAULT '{}',  -- channel posts on trigger, acknowledge and resolve (Slack channel, Teams, ...)
 fallback text NOT NULL DEFAULT 'admins' CHECK(fallback IN ('admins','none')),
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now());

CREATE TABLE escalation_steps(policy_id uuid NOT NULL REFERENCES escalation_policies(id) ON DELETE CASCADE, position integer NOT NULL,
 delay_minutes integer NOT NULL CHECK(delay_minutes BETWEEN 1 AND 1440),   -- wait for an acknowledgement before the next step
 targets jsonb NOT NULL,                   -- [{kind:"user"|"schedule"|"group", id}] (1–10)
 PRIMARY KEY(policy_id, position));

ALTER TABLE incidents ADD CONSTRAINT incidents_policy FOREIGN KEY(escalation_policy_id) REFERENCES escalation_policies(id) ON DELETE SET NULL;
```

A policy that rules, integrations or service settings use cannot be deleted (409, listing the users). The same goes for a schedule that a policy uses.

### 3.5 Contact methods, notification rules and pages (version 4, phase C)

```sql
CREATE TABLE contact_methods(id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 kind text NOT NULL,                       -- an alerts kind that is page-capable (§6.2)
 label text NOT NULL CHECK(length(label) BETWEEN 1 AND 60),
 destination text NOT NULL,                -- Vault.SealFor("incidents.contact", user_id) of the kind's fields
 hint text NOT NULL DEFAULT '',            -- "ntfy.sh/…k3", "+44 ••• ••• 0142": shown, never the full value
 verified_at timestamptz, verify_digest bytea, verify_expires timestamptz, verify_attempts integer NOT NULL DEFAULT 0,
 version integer NOT NULL DEFAULT 1, created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX contact_methods_user ON contact_methods(user_id);

CREATE TABLE notification_rules(id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 urgency text NOT NULL CHECK(urgency IN ('high','low')),
 delay_minutes integer NOT NULL DEFAULT 0 CHECK(delay_minutes BETWEEN 0 AND 120),
 contact_method_id uuid NOT NULL REFERENCES contact_methods(id) ON DELETE CASCADE,
 UNIQUE(user_id, urgency, delay_minutes, contact_method_id));

CREATE TABLE incident_pages(id bigserial PRIMARY KEY, incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 user_id uuid REFERENCES users(id) ON DELETE CASCADE,                      -- personal page
 contact_method_id uuid REFERENCES contact_methods(id) ON DELETE SET NULL,
 alerter_id uuid REFERENCES alerters(id) ON DELETE CASCADE,                -- channel post
 event text NOT NULL CHECK(event IN ('trigger','escalate','reminder','acknowledge','resolve','test')),
 step integer NOT NULL DEFAULT 0, round integer NOT NULL DEFAULT 0,
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('scheduled','pending','failed','exhausted','sent','cancelled')),
 attempts integer NOT NULL DEFAULT 0, next_attempt timestamptz NOT NULL DEFAULT now(),
 last_error text NOT NULL DEFAULT '', sent_at timestamptz, created_at timestamptz NOT NULL DEFAULT now(),
 CHECK((user_id IS NULL) <> (alerter_id IS NULL)));
CREATE INDEX incident_pages_due ON incident_pages(next_attempt) WHERE state IN ('scheduled','pending','failed');
CREATE INDEX incident_pages_incident ON incident_pages(incident_id);

-- Acknowledge links: only digests are stored.
CREATE TABLE incident_links(token_digest bytea PRIMARY KEY, incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE, page_id bigint REFERENCES incident_pages(id) ON DELETE SET NULL,
 expires_at timestamptz NOT NULL, used_at timestamptz, used_from text NOT NULL DEFAULT '');   -- links only acknowledge (decision 7)
CREATE INDEX incident_links_expiry ON incident_links(expires_at);

-- Email and SMS accounts that send pages, per team or workspace (decision 3, §6.2).
CREATE TABLE incident_paging_providers(id uuid PRIMARY KEY, name text NOT NULL,
 scope text NOT NULL CHECK(scope IN ('instance','team','workspace')),
 scope_id uuid,                            -- iam_groups.id or workspaces.id; NULL for instance
 channel text NOT NULL CHECK(channel IN ('email','sms')),
 kind text NOT NULL,                       -- an alerts kind: email (SMTP), sendgrid, resend, brevo, twilio, the SMS presets …
 destination text NOT NULL,                -- Vault.SealFor("incidents.provider", id) of the kind's fields, without recipients
 enabled boolean NOT NULL DEFAULT true, last_sent_at timestamptz, last_error text NOT NULL DEFAULT '',
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now(),
 CHECK((scope='instance') = (scope_id IS NULL)));
CREATE UNIQUE INDEX incident_paging_providers_one ON incident_paging_providers(scope, coalesce(scope_id,'00000000-0000-0000-0000-000000000000'), channel) WHERE enabled;
ALTER TABLE incident_pages ADD COLUMN provider_id uuid REFERENCES incident_paging_providers(id) ON DELETE SET NULL;
```

Pages use the same backoff as `alerts/deliveries.go` (`backoff(attempts)`, 8 attempts). An admin can retry a page. **Scheduled** pages are the delayed steps of a person's notification rules. They are cancelled when the incident is acknowledged or resolved, so nobody gets an SMS for an incident a colleague already took.

### 3.6 Maintenance (uptime module, version n+1, phase C)

Maintenance stays **one concept with one editor**. The uptime module's `uptime_maintenance` gains a scope. Its strategies, time zones and occurrence calculations stay as they are:

```sql
ALTER TABLE uptime_maintenance
 ADD COLUMN targets jsonb NOT NULL DEFAULT '[]',          -- [{kind:"service"|"server"|"stack"|"incident_rule", id}], besides monitor_ids
 ADD COLUMN suppress_paging boolean NOT NULL DEFAULT true,
 ADD COLUMN page_after boolean NOT NULL DEFAULT true;     -- page for incidents still open when the window ends
```

The uptime module exports `ActiveWindows(ctx, at) []WindowTargets`. The incidents module calls it when a signal arrives and when an incident would escalate. Monitors keep today's behaviour: no checks, no alerts. For other targets, alerts are still raised and still reach Alerters. This keeps maintenance from hiding the record of what happened. But the incident opens with `suppressed='maintenance'`, nobody is paged, and the timeline says which window suppressed it. With `page_after`, an incident still open when the window ends is paged then. Otherwise it waits for someone to look at it.

### 3.7 Services, runbooks and reviews (version 5, phases E and F)

```sql
-- Incident settings of an inventory asset (the service map owns `inventory_assets`).
CREATE TABLE incident_asset_settings(asset_id uuid PRIMARY KEY,   -- REFERENCES inventory_assets(id) ON DELETE CASCADE once the inventory ships
 escalation_policy_id uuid REFERENCES escalation_policies(id) ON DELETE SET NULL,
 default_severity smallint CHECK(default_severity BETWEEN 1 AND 4),
 version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now());

CREATE TABLE asset_runbooks(id uuid PRIMARY KEY, asset_id uuid NOT NULL, position integer NOT NULL,
 title text NOT NULL CHECK(length(title) BETWEEN 1 AND 120),
 kind text NOT NULL CHECK(kind IN ('url','wiki','action','flow','procedure')),
 url text NOT NULL DEFAULT '',             -- https only (or the instance's own origin) for kind url
 ref_id text NOT NULL DEFAULT '',          -- wiki page or Automation item ID
 alert_types text[] NOT NULL DEFAULT '{}', -- show for incidents from these alert types only; empty = always
 UNIQUE(asset_id, position));

CREATE TABLE incident_reviews(incident_id uuid PRIMARY KEY REFERENCES incidents(id) ON DELETE CASCADE,
 state text NOT NULL DEFAULT 'draft' CHECK(state IN ('draft','in_review','published')),
 owner_id uuid REFERENCES users(id) ON DELETE SET NULL, due_at timestamptz,
 sections jsonb NOT NULL DEFAULT '{}',     -- {summary, impact, rootCause, trigger, resolution, wentWell, wentBadly, lucky}: Markdown
 status_page_incident_id uuid REFERENCES uptime_incidents(id) ON DELETE SET NULL,
 published_at timestamptz, published_by uuid REFERENCES users(id) ON DELETE SET NULL,
 version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now());

CREATE TABLE incident_action_items(id uuid PRIMARY KEY, incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 title text NOT NULL CHECK(length(title) BETWEEN 1 AND 200), owner_id uuid REFERENCES users(id) ON DELETE SET NULL,
 due_on date, state text NOT NULL DEFAULT 'open' CHECK(state IN ('open','done','wontfix')),
 external_url text NOT NULL DEFAULT '', priority text NOT NULL DEFAULT 'normal' CHECK(priority IN ('high','normal','low')),
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, created_at timestamptz NOT NULL DEFAULT now(), done_at timestamptz,
 version integer NOT NULL DEFAULT 1);
CREATE INDEX incident_action_items_owner ON incident_action_items(owner_id) WHERE state='open';
```

`asset_id` (here, in `incident_rules`, `incident_integrations` and `incident_resources`) stays a soft reference until the inventory's `inventory_assets` table exists. The foreign keys are added by a migration that checks for the table at start, so the two features can land in either order. A removed asset (`state='removed'`) keeps its settings for 30 days, then they are pruned.

### 3.8 Changes to other modules' tables

| Module | Change | Phase |
|---|---|---|
| `uptime` | §3.6 maintenance scope | C |
| `approvals` | `kind` CHECK gains `'incident'`; `run_id` holds the incident ID and `key` the proposal ID (§9) | G |
| `auth` (API keys, service accounts) | `auth_api_keys.scopes text[] NOT NULL DEFAULT '{}'` (empty = the key's role, as today). §9.1 | G |
| `alerts` | `Notification` gains `Links []Link` (label, URL, kind `open`/`acknowledge`) that kinds render as buttons where their format allows (§6.3); no table change | C |

---

## 4. Engine

### 4.1 From signal to incident

```
alerts.Raise / Resolve ──┐
jobs failure sweep ──────┤                         ┌─ attach (dedup / group / reopen)
vulnerabilities finding ─┼─► incidents.Observe ──► rules ─┼─ open (paging starts, §6)
inbound events API ──────┤      (same tx where     │      ├─ suppress (recorded, not paged)
compliance drift ────────┘       possible)         └─ ignore
```

- **Alerts.** `alerts.Raise` and `alerts.Resolve` call a hook, `alerts.OnChange(func(ctx, tx, Alert, event))`, inside the transaction that writes the alert. The incidents module registers it. It records a **signal job** in `incident_signal_queue` and does not evaluate rules inline, so a slow rule can never block an alert. A worker picks queued signals up with `SKIP LOCKED`. Alerts and Alerters behave exactly as today. Uptime monitors, plugins, backups, Swarm, instance health and the Observability workspace's rules all arrive this way, because they all raise alerts.
- **Failed executions.** The workspace error-handler sweep already finds each failed run **once**, even across Cores (`TestWorkspaceErrorHandler`). It gains a second consumer: execution incident rules, whose conditions name a workspace and optionally items, folders or tags. The incident gets `workspace_id` and a `workspace_item` resource. Test runs are excluded, as for the handler.
- **Vulnerability findings.** The vulnerabilities module emits `FindingOpened(finding)` for new findings above a severity, after triage rules and exceptions apply. Rules may match on CVSS, on KEV listing (known exploited) and on whether a fix is available. The default is no rule: findings are not incidents unless someone asks for that.
- **Inbound events.** §5.3.
- **Compliance findings and drift.** The compliance module decides which findings deserve an incident, using its own settings and a 15-minute window per asset. It then calls the injected `OpenIncident(ctx, IncidentRequest) (id string, err error)`, which this module exports as `incidents.Open`. The request carries title, severity, asset IDs, resources and a dedup key (`compliance:<asset>`), and passes through `source='compliance'` rules, so a rule can still route or suppress it. Compliance posts later facts (rescanned, waived) with `incidents.AddTimelineEvent(ctx, id, Event)` and never closes an incident.
- **Observability rules.** These are ordinary alerts of type `observability_rule`, with the rule's labels in `Details`, matched with `labelMatchers`.

`incident_signal_queue(id bigserial, kind, ref, event, at)` is a small work queue: one row per signal, deleted once handled. It survives restarts and lets several replicas share the work.

### 4.2 Rules

Rules are evaluated in `position` order. The first rule that matches decides, unless it has `stop=false`.

`conditions` is a small, closed vocabulary. It deliberately has no expression language, so a rule cannot be made to read data its author could not:

| Field | Applies to | Meaning |
|---|---|---|
| `types` | alert | Alert types (`uptime_monitor`, `container`, `backup_run`, plugin types ...) |
| `minLevel` | alert | info, warning, critical |
| `environments`, `stacks`, `monitors`, `monitorTags`, `assets` | alert, event | The resource is, or is on, one of these |
| `projects`, `stages`, `owners` | alert, event, execution | The resource's inventory asset carries one of these project labels (service map decision 2), stages or owner groups. Ignored until the inventory ships |
| `labelMatchers` | alert, event | `[{label, op, value}]` with `op` one of `=`, `!=`, `=~`, `!~` (RE2, anchored, at most 256 characters, compiled once on save) over alert `Details` (observability labels) or event custom details. All must match. A missing label is the empty string, as in Prometheus |
| `workspace`, `items`, `folders`, `tags` | execution | Which failures |
| `minCvss`, `kev`, `fixAvailable` | vulnerability | Which findings |
| `integrations`, `minSeverity`, `sourceMatches` (exact or prefix) | event | Which inbound events |
| `detailEquals` | alert, event | `{key: value}` on alert details or event custom details, exact |

**Severity.** When a rule sets none, it comes from the signal: critical → SEV2, warning → SEV3, info → SEV4. Events map `critical/error/warning/info` the same way, and executions default to SEV3. SEV1 is never automatic unless a rule sets it. Urgency is **high for SEV1–2, low for SEV3–4**, and people can raise or lower it per incident.

**Templates** for `title` and `group_key` use the alerts module's guarded `text/template` (`tmplCompile`, `tmplGuard`) over `{{.Type}} {{.Level}} {{.Resource}} {{.Environment}} {{.Service}} {{.Details.x}}`, so there is one template engine with one set of limits.

**Asset and policy resolution.** The rule's asset is used if it has one. Otherwise the inventory resolves the signal's resources to assets by key (`server:<id>`, `stack:<id>`, `monitor:<id>` …), and the assets' `part-of` edges lead to their `service` assets (§4.6). The escalation policy is the rule's, else the first resolved asset's incident settings (the service before its parts), else the policy of the asset's owner team when that team has exactly one, else none. An incident with no policy pages nobody: it is listed, it reaches inboxes, and its channel posts go nowhere. The incident page says so: "Not paged: no escalation policy".

### 4.3 Deduplication and grouping

Applied in order:

1. **Deduplication.** The incident's key is the rule's `group_key` rendered for the signal, or by default `alert:<alert key>`, `event:<integration>:<dedup_key>`, `job:<item>` or `finding:<id>`. While an incident with that key is open, a new signal attaches to it (`how='dedup'`). `signal_count` goes up, and nobody is paged again. The partial unique index `incidents_open_key` makes this race-free across replicas: two replicas that try to open the same key both run `INSERT ... ON CONFLICT DO NOTHING`, and the loser attaches.
2. **Reopen.** When the key's last incident resolved less than `reopen_minutes` ago, it **reopens** (`state='triggered'`, escalation from step 0, timeline "Reopened: shop is down again") instead of opening a new incident. This is flap protection.
3. **Time window.** With `group_minutes` above 0, a signal whose resolved **service** already has an incident opened within the window attaches to it (`how='group'`), even under a different key. An example: a stack down and its containers stopped, within five minutes.
4. **Service map.** When the service map is available, an incident opened for a service whose upstream dependency (within two hops) already has an open incident gets a **"Probably caused by INC-141"** suggestion with a one-click merge. It is never auto-merged. Auto-merging across services hides real second failures, which is a known PagerDuty and Opsgenie complaint.
5. **Manual merge.** `POST /api/incidents/{id}/merge {into}` moves signals, resources and responders to the target. It resolves the source with `resolve_reason='merged'` and `merged_into`, and writes timeline entries on both. Merged incidents are excluded from MTTA and MTTR (§4.9).

**Auto-resolve.** An incident opened from alerts resolves on its own (`resolve_reason='signals'`) when **every** attached alert has resolved and the rule's `autoResolve` is on (the default for alerts). Inbound `resolve` events resolve the key's incident. Executions and findings never auto-resolve.

### 4.4 State machine

```
             ┌──────────── reopen (re-alert within reopen window) ─────────────┐
             ▼                                                                 │
        triggered ──ack──► acknowledged ──► investigating ──► mitigated ──► resolved
             ▲                 │  ▲               │               │
             └──ack timeout────┘  └─── any earlier state, by hand (not from resolved) ──┘
```

| Transition | Who | Effect |
|---|---|---|
| → acknowledged | A responder, a paged person (also via link), an operator who can read it | Stops escalation, cancels scheduled pages, sets `acknowledged_at` (first time only) and `acknowledged_by`, posts "acknowledged by kim" to the policy's Alerters, and starts the `ack_timeout` if the policy has one |
| → investigating | The same people | Optional. Marks that someone is working on it; no paging effect |
| → mitigated | The same people | Impact stopped, cause not fixed. Sets `mitigated_at`; signals that resolve now do not auto-resolve it unless `autoResolve` is on |
| → resolved | The same people; auto-resolve; inbound resolve; merge | Cancels every pending page, posts the resolution to Alerters and paged people whose rules ask for it, and opens a draft review for SEV1–2 (§4.8) |
| ack timeout → triggered | System | The acknowledgement lapsed (the policy's `ack_timeout_minutes`): escalation restarts at the current step |
| resolved → triggered | System, within the reopen window; by hand within 7 days | Reopen, recorded on the timeline. `resolved_at` is cleared, but the first resolution is kept in the event, and MTTR uses the final resolution |

Skipping states is allowed: you can go from triggered straight to resolved. Every transition is an `incident_events` row with `kind='state'` and an audit `change` entry (`incident.acknowledge`, `incident.resolve` ...), written in the same transaction through `platform.AuditTx`.

### 4.5 Timeline

`GET /api/incidents/{id}/timeline` merges, newest first, with a cursor (`before`), `sources=` and at most 200 per page:

| Source | Read from | Window | Shown to |
|---|---|---|---|
| Incident events | `incident_events` | All | Anyone who can read the incident |
| Signals | `alerts` (opened, level changes, resolved, deliveries summary), `incident_inbound`, `jobs`, findings | Attached ones | As above, each still filtered by its own module's reach |
| Executions | `jobs` on the incident's resources (server, stack, workspace items) | From `triggered_at − 2h` to `resolved_at + 30m` (or now) | People who could read those executions in Jobs |
| Deployments and changes | Audit trail `change` and `execution` entries whose resource is one of the incident's resources or their server (`stack.deploy`, `container.*`, `gitops.apply`, `websites.deploy`, `release.*`, `host.update` ...) | Same window | Everyone who can read the incident sees **action, resource, actor, time and outcome**; the details need the Auditing right (§7.4) |
| Uptime events | Monitor state changes of affected monitors | Same window | Monitor readers |
| Drift and service changes | The compliance and service-map siblings' change feeds, when present | Same window | Under their own rules |

The merge is done in Go across per-source queries. Each source uses its own module's exported reader, called with the viewer's `Reach`. This is the same pattern the dashboard workspace uses for widgets, so the timeline can never show what the viewer's own pages would hide. People can **pin** an event or note ("Root cause identified"). Pinned events seed the review's timeline.

### 4.6 Service map hooks

The two designs meet through small functions that `server.go` wires, so each module builds and tests without the other ([service-map-inventory.md §13](service-map-inventory.md#13-interlocks-with-sibling-designs)):

| Direction | Hook | Used for |
|---|---|---|
| Inventory → Incidents | Asset lookup by key (`server:<id>`, `stack:<id>`, `container:<env>/<name>`, `monitor:<id>` …) and each asset's `owner_group`, stage and project | Routing (§4.2), `incident_resources.asset_id`, team visibility (§7.1), filters and reports |
| Inventory → Incidents | `POST /api/inventory/impact` (in process, operation `down`), called with the viewer's reach | The incident page's **Blast radius** panel: affected assets, their owners and on-call, open incidents, maintenance and recent changes, plus "+ N more you cannot see" with no names (service map decision 3). Also the grouping suggestion (§4.3 step 4) |
| Inventory → Incidents | `GET /api/inventory/graph?focus=<asset>&depth=2` | The map tab on the incident page, using the inventory's `GraphView` |
| Inventory → Incidents | `inventory.asset.*` and `inventory.health.changed` events, and the asset timeline | Timeline entries ("checkout now depends on payments-v2") |
| Incidents → Inventory | `Incidents(ctx, assetIDs) map[assetID][]IncidentRef` | Open incidents per asset, for the health overlay, impact context and asset timeline |
| Incidents → Inventory | `OnCall(ctx, groupID) []Person` | Who is on call for an owner team, for impact's people and the asset page |

Until the inventory ships, every asset-dependent feature is hidden. That covers rules naming assets, projects or stages, asset incident settings, runbooks and blast radius. Incidents still work by resources, rules and policies. The incident page's **Affected** panel lists resources. With the inventory, it groups them by service asset and adds what impact says is downstream, marked *possibly affected*.

### 4.7 Runbooks

An asset's runbooks appear on every incident naming that asset, or an asset that is `part-of` it. Runbooks whose `alert_types` match the incident's signals are listed first.

- **URL.** Opened in a new tab with `rel=noopener noreferrer`. Only `https:` URLs are saved, or paths on the instance's own origin. `javascript:`, `data:` and other schemes are refused at save time.
- **Wiki.** A page of the existing wiki module, shown inline in a drawer.
- **Action, Flow, Procedure.** **Run** opens the item's normal run dialog, prefilled with `incident`, `incidentNumber`, `service` and `resources` arguments. It runs as the person, under their own workspace permissions. The run links back to the incident's timeline (`kind='runbook'`). Nothing runs without a person pressing Run, or an approved proposal (§9).

### 4.8 Post-incident review and status page

- **Reviews.** Resolving a SEV1 or SEV2 incident creates a **draft review** owned by the commander, due in 5 business days by default. SEV3–4 get one on request. The review editor has the sections from §3.7, prefilled from the incident: a summary from the title and summary; impact from the duration, affected services and the status page incident; a timeline from the pinned events. Sections are Markdown, rendered through Core's sanitizer (the one status pages use). A review moves **draft → in review → published**. Publishing freezes it (a new version then needs **Reopen review**). Everyone who can read the incident can read the published review.
- **Action items.** Title, owner, due date, priority, state and an optional external link (an issue in GitLab, Jira or another tracker; only `https:` links). **My action items** lists open items per person. Overdue items show on the Incidents overview. Creating issues in trackers is left to plugins and Flows: a Flow triggered on `incident.action_item.created` (§5.5) can file one.
- **Status page.** **Publish to status page** from an incident creates an `uptime_incidents` entry, or links an existing one, with the incident's affected monitors and the pages the operator picks. The public text is **written separately**, because internal titles and notes never go public automatically. State changes offer to post an update with the mapped public state (investigating → *investigating*, mitigated → *monitoring*, resolved → *resolved*), but only after the operator confirms the text. The link is stored on the review (`status_page_incident_id`) and appears on both sides. This needs operator access and the status page editor rights the uptime module already enforces.

### 4.9 Metrics

Per incident, computed and stored at transition time: **time to acknowledge** (`acknowledged_at − triggered_at`), **time to mitigate** (`mitigated_at − triggered_at`, or resolve when there was no mitigation) and **time to resolve** (`resolved_at − triggered_at`).

- **MTTA** and **MTTR** are means over a period. Medians and p90 are shown beside them, because means hide the long tail.
- Excluded: merged incidents, incidents suppressed for their whole life, and incidents with `source='manual'` that were opened already resolved (a retroactive record).
- **Reports** (`GET /api/incidents/reports`) group by service, team, severity, source and week. They include counts, MTTA, MTTR, the time to mitigate, the share acknowledged within 5 minutes, pages per person, and **off-hours pages** (outside 08:00–20:00 in each person's own time zone), which measure on-call load.
- Prometheus (added to [METRICS.md](../METRICS.md)): `wmi_incidents_open{severity}`, `wmi_incidents_total{severity,source}`, `wmi_incident_ack_seconds` and `wmi_incident_resolve_seconds` histograms, `wmi_incident_pages_total{channel,state}` and `wmi_incident_escalation_lag_seconds` (how late the engine ran a due escalation: the health signal for the engine itself).

---

## 5. HTTP API

All routes are under the existing session, API key and CSRF handling. Changes follow `platform.AuditTx`. Access uses the catalog's vocabulary (`public`, `user`, `operator`, `admin`, `session`, `session-admin`). Finer checks (visibility, responders, team managers and the **Incident management** right) are made in the module, as uptime does for resource permissions. Writes that would leak a hidden incident answer 404, like reads.

### 5.1 Routes

| Method | Path | Access | Does |
|---|---|---|---|
| GET | `/api/incidents` | user | List, filtered: `state=open\|resolved\|all`, `severity`, `service`, `team`, `mine`, `q`, `from`, `to`, `before` (cursor), `limit` ≤ 200 |
| POST | `/api/incidents` | operator | Open by hand: title, summary, severity, resources, services, policy, responders |
| GET | `/api/incidents/{id}` | user | One incident, by ID or number, with responders, resources, services, runbooks, pages summary and `can` (what the viewer may do) |
| PATCH | `/api/incidents/{id}` | user* | Title, summary, severity, urgency, services, policy. Takes the current `version` |
| POST | `/api/incidents/{id}/acknowledge` · `/investigate` · `/mitigate` · `/resolve` · `/reopen` | user* | State transitions (§4.4); `{message}` optional |
| POST | `/api/incidents/{id}/escalate` | user* | Page the next step now, or `{step}` |
| POST | `/api/incidents/{id}/responders` · DELETE `…/responders/{user}` | user* | Add a commander, responder or subscriber, and page them (`{page:true}`) |
| POST | `/api/incidents/{id}/notes` · PATCH/DELETE `…/notes/{event}` | user* | Markdown notes. Only the author edits a note, within 24 hours; deletions leave a tombstone |
| POST | `/api/incidents/{id}/events/{event}/pin` | user* | Pin or unpin a timeline event |
| GET | `/api/incidents/{id}/timeline` | user | §4.5 |
| POST | `/api/incidents/{id}/merge` | operator* | `{into}` |
| POST | `/api/incidents/{id}/signals` · DELETE `…/signals/{signal}` | operator* | Attach or detach an alert by hand |
| GET | `/api/incidents/{id}/pages` | user* | Pages with state, channel kind and hint, never the address |
| POST | `/api/incidents/{id}/status-page` | operator | Link or create a status page incident (§4.8) |
| GET, PUT | `/api/incidents/{id}/review` | user* | The review |
| POST | `/api/incidents/{id}/review/publish` · `/reopen` | user* | Commander, review owner or Incident management |
| GET, POST | `/api/incidents/{id}/action-items` · PATCH/DELETE `…/{item}` | user* | Action items |
| GET | `/api/action-items?owner=me&state=open` | user | Across incidents, filtered by visibility |
| GET | `/api/incidents/reports` | user | §4.9, over visible incidents |
| GET | `/api/incidents/{id}/context` | user | The responder bundle (§9.2) |
| GET, POST | `/api/incidents/{id}/proposals` · POST `…/proposals/{p}/withdraw` | user*, scope | §9.3 |
| GET, POST | `/api/incident-rules` · PUT/DELETE `…/{id}` · POST `/api/incident-rules/reorder` · POST `/api/incident-rules/test` | admin† | Rules. `test` evaluates a sample or a recent alert and shows which rule matches and what it would do |
| GET, POST | `/api/incident-integrations` · PUT/DELETE `…/{id}` · POST `…/{id}/token` | admin† | Inbound integrations. The token is shown once. Rotating needs step-up |
| GET, POST | `/api/oncall/schedules` · GET/PUT/DELETE `…/{id}` | user / team† | Schedules (read: everyone; change: Incident management or the team's managers) |
| GET | `/api/oncall/schedules/{id}/shifts?from=&to=` | user | Computed shifts, layers and final, at most 93 days |
| GET, POST | `/api/oncall/schedules/{id}/overrides` · DELETE `…/{override}` | user‡ | Overrides |
| POST | `/api/oncall/schedules/{id}/ics` · DELETE | team† | Turn the private ICS feed on (token shown once) or off |
| GET | `/hooks/oncall/{schedule}.ics?token=` | public | The ICS feed: names and times only |
| GET | `/api/oncall/now?schedule=&policy=&service=` | user | Who is on call now, and who is next |
| GET, POST | `/api/escalation-policies` · GET/PUT/DELETE `…/{id}` | user / team† | Policies |
| GET, PUT | `/api/incident-assets/{asset}` · GET, PUT `…/{asset}/runbooks` | user / team† | An asset's incident settings and runbooks |
| GET, POST | `/api/me/contact-methods` · PUT/DELETE `…/{id}` · POST `…/{id}/verify` · POST `…/{id}/test` | session | Your contact methods. Adding a phone or email sends a 6-digit code; `verify` checks it |
| GET, PUT | `/api/me/notification-rules` | session | Your rules, both urgencies |
| GET | `/api/me/oncall` | user | Your upcoming shifts, open incidents paged to you, and your action items |
| GET | `/api/users/{id}/contact-summary` | admin | Kinds, verification and last page result: no addresses. Used for the "can this person be paged?" check |
| GET, POST | `/api/incident-providers` · PUT/DELETE `…/{id}` · POST `…/{id}/test` | user (scoped) | Paging providers you may manage (§6.2). Secrets are never returned. Deleting needs step-up |
| GET, PUT | `/api/incidents/settings` | admin† | §3.1 settings |
| POST | `/api/incident-pages/{id}/retry` | admin | Retry an exhausted page |
| POST | `/hooks/incidents/events/{integration}` | public (token) | Inbound events (§5.3) |
| GET | `/hooks/incidents/ack/{token}` | public | The acknowledge page (renders, changes nothing) |
| POST | `/hooks/incidents/ack/{token}` | public | Acknowledge. Links never resolve (decision 7). Also the target of ntfy's `http` action |

\* The person must be able to read the incident, and be an operator, a responder, a person paged for it, or a holder of Incident management (§7.2). They are raised through `serveAs` with the reason recorded.
† Admins, or holders of the new **Incident management** right. Team-owned schedules, policies and services are also editable by the IAM group's managers.
‡ A participant may add an override for themselves on their schedule ("take this shift"). Team managers and Incident management may add one for anyone.

### 5.2 Catalog entries (`internal/modules/api/spec.go`)

Added to `catalog` in the order above. Schemas reuse the module's exported wire types through `typed(...)`, as the uptime entries do. These are the entries as they would be written:

```go
// incidents
{"GET", "/api/incidents", "List incidents", "", "IncidentPage", "user", 200, "state open (default), resolved or all; severity 1–4; service; team; mine=true (you are a responder or were paged); q (title and number); from and to (RFC 3339); before (cursor) and limit (1–200, default 50). Only incidents you may read: every resource they name must be readable to you, unless you are a responder."},
{"POST", "/api/incidents", "Open an incident", "IncidentInput", "Incident", "operator", 201, "title (1–200), severity 1–4, optional summary (Markdown), resources ([{kind,id}], each readable to you), services, escalationPolicyId (pages at once), responders ([{userId,role}]). source is manual."},
{"GET", "/api/incidents/{id}", "Read an incident", "", "Incident", "user", 200, "id is the UUID or the number. Includes responders, resources, services, runbooks, the latest pages summary and can (acknowledge, resolve, edit, merge, review). 404 when you may not read it."},
{"PATCH", "/api/incidents/{id}", "Change an incident", "IncidentPatch", "Incident", "user", 200, "Responders, operators and Incident management. title, summary, severity, urgency, services, escalationPolicyId. Current version required; 409 when it changed. Raising severity to 1 or 2 re-evaluates urgency and may page."},
{"POST", "/api/incidents/{id}/acknowledge", "Acknowledge an incident", "IncidentTransition", "Incident", "user", 200, "Stops escalation and cancels scheduled pages. Responders, people paged for it, operators. 409 when resolved."},
{"POST", "/api/incidents/{id}/investigate", "Mark an incident investigating", "IncidentTransition", "Incident", "user", 200, ""},
{"POST", "/api/incidents/{id}/mitigate", "Mark an incident mitigated", "IncidentTransition", "Incident", "user", 200, "Impact has stopped; the cause may remain."},
{"POST", "/api/incidents/{id}/resolve", "Resolve an incident", "IncidentTransition", "Incident", "user", 200, "Cancels pending pages, notifies channels and people whose rules ask for resolutions, and opens a draft review for SEV1–2."},
{"POST", "/api/incidents/{id}/reopen", "Reopen an incident", "IncidentTransition", "Incident", "user", 200, "Within 7 days of resolving. Escalation restarts at step 0."},
{"POST", "/api/incidents/{id}/escalate", "Escalate an incident now", "EscalateInput", "Incident", "user", 200, "Pages the next step, or step (0-based). Recorded on the timeline."},
{"POST", "/api/incidents/{id}/responders", "Add a responder", "ResponderInput", "Incident", "user", 200, "userId, role commander, responder or subscriber; page=true pages them by their high-urgency rules. The person must be able to read the incident's resources, or the request is refused (422) rather than granting them sight of it."},
{"DELETE", "/api/incidents/{id}/responders/{user}", "Remove a responder", "", "Incident", "user", 200, ""},
{"POST", "/api/incidents/{id}/notes", "Add a note", "NoteInput", "IncidentEvent", "user", 201, "body Markdown (1–20,000), pinned optional."},
{"PATCH", "/api/incidents/{id}/notes/{event}", "Edit a note", "NoteInput", "IncidentEvent", "user", 200, "Author only, within 24 hours."},
{"DELETE", "/api/incidents/{id}/notes/{event}", "Delete a note", "", "OK", "user", 200, "Author or Incident management; leaves a tombstone on the timeline."},
{"POST", "/api/incidents/{id}/events/{event}/pin", "Pin a timeline event", "PinInput", "OK", "user", 200, "pinned true or false. Pinned events seed the review."},
{"GET", "/api/incidents/{id}/timeline", "Read an incident's timeline", "", "TimelinePage", "user", 200, "Newest first, at most 200; before (cursor); sources (events, signals, executions, changes, uptime, drift, services). Each related entry is filtered by your access to it; change details need the Auditing right."},
{"POST", "/api/incidents/{id}/merge", "Merge an incident into another", "MergeInput", "Incident", "operator", 200, "into is the incident that remains; both must be readable and open. Signals, resources and responders move; this one resolves as merged."},
{"POST", "/api/incidents/{id}/signals", "Attach an alert", "SignalInput", "Incident", "operator", 200, "alertId; an alert belongs to one incident (409 when it is attached elsewhere, naming it if you may read it)."},
{"DELETE", "/api/incidents/{id}/signals/{signal}", "Detach a signal", "", "Incident", "operator", 200, ""},
{"GET", "/api/incidents/{id}/pages", "List an incident's pages", "", "IncidentPageDelivery[]", "user", 200, "Each page's person or Alerter, contact kind and hint, step, state, attempts and last error. Addresses are never returned."},
{"POST", "/api/incidents/{id}/status-page", "Link a status page incident", "StatusPageLink", "Incident", "operator", 200, "uptimeIncidentId links an existing one; otherwise title, body, pageIds and monitorIds create one. The public text is what you send, never the internal title or notes."},
{"GET", "/api/incidents/{id}/review", "Read a review", "", "IncidentReview", "user", 200, "404 when none exists yet."},
{"PUT", "/api/incidents/{id}/review", "Save a review", "IncidentReview", "IncidentReview", "user", 200, "Responders, the owner and Incident management. Current version required. Published reviews are read-only."},
{"POST", "/api/incidents/{id}/review/publish", "Publish a review", "Version", "IncidentReview", "user", 200, "Commander, owner or Incident management."},
{"POST", "/api/incidents/{id}/review/reopen", "Reopen a review", "Version", "IncidentReview", "user", 200, ""},
{"GET", "/api/incidents/{id}/action-items", "List action items", "", "ActionItem[]", "user", 200, ""},
{"POST", "/api/incidents/{id}/action-items", "Add an action item", "ActionItemInput", "ActionItem", "user", 201, "title, ownerId, dueOn, priority, externalUrl (https)."},
{"PATCH", "/api/incidents/{id}/action-items/{item}", "Change an action item", "ActionItemInput", "ActionItem", "user", 200, "Current version required."},
{"DELETE", "/api/incidents/{id}/action-items/{item}", "Delete an action item", "", "OK", "user", 200, ""},
{"GET", "/api/action-items", "List action items across incidents", "", "ActionItem[]", "user", 200, "owner (me or a user ID), state open, done, wontfix or all; only items of incidents you may read."},
{"GET", "/api/incidents/reports", "Incident metrics", "", "IncidentReport", "user", 200, "from and to (at most 400 days), groupBy service, team, severity, source or week. MTTA, MTTR, time to mitigate (mean, median, p90), counts, pages per person and off-hours pages, over incidents you may read."},
{"GET", "/api/incidents/{id}/context", "Read an incident's responder context", "", "IncidentContext", "user", 200, "One bundle for responders and automated agents: the incident, its signals, resources, services and blast radius, runbooks, on-call people, recent timeline and related changes; filtered like the separate reads."},
{"GET", "/api/incidents/{id}/proposals", "List proposals", "", "IncidentProposal[]", "user", 200, ""},
{"POST", "/api/incidents/{id}/proposals", "Propose an action", "ProposalInput", "IncidentProposal", "user", 201, "kind run (an Action, Flow or Procedure with arguments), transition, severity or note; rationale required. Creates an approval (kind incident) unless the proposer may do it directly and the scope allows it. See the design §9."},
{"POST", "/api/incidents/{id}/proposals/{p}/withdraw", "Withdraw a proposal", "", "IncidentProposal", "user", 200, "The proposer only; cancels its approval."},
// rules and integrations
{"GET", "/api/incident-rules", "List incident rules", "", "IncidentRule[]", "admin", 200, "In evaluation order. Also the Incident management right."},
{"POST", "/api/incident-rules", "Create an incident rule", "IncidentRuleInput", "IncidentRule", "admin", 201, "source alert, execution, vulnerability, event or compliance; conditions (closed vocabulary); action incident, suppress or ignore; severity, assetId, escalationPolicyId, groupKey and title (guarded templates), groupMinutes, stop."},
{"PUT", "/api/incident-rules/{id}", "Update an incident rule", "IncidentRuleInput", "IncidentRule", "admin", 200, "Current version required."},
{"DELETE", "/api/incident-rules/{id}", "Delete an incident rule", "Version", "OK", "admin", 200, "Open incidents it made stay."},
{"POST", "/api/incident-rules/reorder", "Reorder incident rules", "IDList", "IncidentRule[]", "admin", 200, "Every rule's ID, in the new order."},
{"POST", "/api/incident-rules/test", "Test incident rules", "RuleTest", "RuleTestResult", "admin", 200, "alertId or a sample signal; returns the matching rule, the incident it would open or join, its severity, policy and who would be paged now. Nothing is changed or sent."},
{"GET", "/api/incident-integrations", "List inbound integrations", "", "IncidentIntegration[]", "admin", 200, "Tokens are never returned; tokenHint is the last four characters."},
{"POST", "/api/incident-integrations", "Create an inbound integration", "IncidentIntegrationInput", "IncidentIntegrationCreated", "admin", 201, "format events_v2, alertmanager, grafana or generic. The token and endpoint are returned once."},
{"PUT", "/api/incident-integrations/{id}", "Update an inbound integration", "IncidentIntegrationInput", "IncidentIntegration", "admin", 200, "Current version required."},
{"DELETE", "/api/incident-integrations/{id}", "Delete an inbound integration", "Version", "OK", "admin", 200, "Step-up required."},
{"POST", "/api/incident-integrations/{id}/token", "Rotate an integration token", "Version", "IncidentIntegrationCreated", "admin", 200, "Step-up required. The old token stops at once."},
{"POST", "/hooks/incidents/events/{integration}", "Send an event to an integration", "InboundEvent", "InboundAccepted", "public", 202, "Authorization: Token <token>. events_v2: event_action trigger, acknowledge or resolve, dedup_key, payload {summary, source, severity critical|error|warning|info, custom_details}, links. alertmanager and grafana accept those systems' webhook bodies. At most 256 KiB; 60 events a minute per integration (burst 120); 429 beyond."},
// on-call
{"GET", "/api/oncall/schedules", "List schedules", "", "Schedule[]", "user", 200, "With who is on call now."},
{"POST", "/api/oncall/schedules", "Create a schedule", "ScheduleInput", "Schedule", "user", 201, "Incident management, or a manager of teamId. name, timezone (IANA), layers [{name, rotation daily|weekly|custom, shiftMinutes, handoff, participants, restrictions, starts, ends}]."},
{"GET", "/api/oncall/schedules/{id}", "Read a schedule", "", "Schedule", "user", 200, "Includes gap warnings for the next 14 days."},
{"PUT", "/api/oncall/schedules/{id}", "Update a schedule", "ScheduleInput", "Schedule", "user", 200, "Current version required."},
{"DELETE", "/api/oncall/schedules/{id}", "Delete a schedule", "Version", "OK", "user", 200, "Step-up required. 409 while an escalation policy uses it."},
{"GET", "/api/oncall/schedules/{id}/shifts", "List shifts", "", "ShiftList", "user", 200, "from and to (at most 93 days apart): each layer's shifts and the final schedule with overrides applied."},
{"GET", "/api/oncall/schedules/{id}/overrides", "List overrides", "", "Override[]", "user", 200, ""},
{"POST", "/api/oncall/schedules/{id}/overrides", "Add an override", "OverrideInput", "Override", "user", 201, "userId, starts, ends, reason. Participants may cover shifts themselves; managers and Incident management for anyone."},
{"DELETE", "/api/oncall/schedules/{id}/overrides/{override}", "Remove an override", "", "OK", "user", 200, "Its creator, the covered person, managers or Incident management."},
{"POST", "/api/oncall/schedules/{id}/ics", "Turn on the ICS feed", "", "ICSFeed", "user", 200, "Returns the feed URL with its token once; again rotates it."},
{"DELETE", "/api/oncall/schedules/{id}/ics", "Turn off the ICS feed", "", "OK", "user", 200, ""},
{"GET", "/hooks/oncall/{schedule}.ics", "Read a schedule as ICS", "", "", "public", 200, "token required. Shift times and people's display names only."},
{"GET", "/api/oncall/now", "Who is on call", "", "OnCallNow", "user", 200, "schedule, policy or service; each step's people now and the next handoff."},
{"GET", "/api/escalation-policies", "List escalation policies", "", "EscalationPolicy[]", "user", 200, ""},
{"POST", "/api/escalation-policies", "Create an escalation policy", "EscalationPolicyInput", "EscalationPolicy", "user", 201, "Incident management, or a manager of teamId. steps [{delayMinutes 1–1440, targets [{kind user|schedule|group, id}]}] (1–20), repeats 0–9, ackTimeoutMinutes 0–1440, alerterIds, fallback admins or none."},
{"GET", "/api/escalation-policies/{id}", "Read an escalation policy", "", "EscalationPolicy", "user", 200, "With who each step would page now, and warnings (a step nobody can be paged on)."},
{"PUT", "/api/escalation-policies/{id}", "Update an escalation policy", "EscalationPolicyInput", "EscalationPolicy", "user", 200, "Current version required. Open incidents continue from their current step under the new steps."},
{"DELETE", "/api/escalation-policies/{id}", "Delete an escalation policy", "Version", "OK", "user", 200, "Step-up required. 409 while rules, integrations or services use it."},
{"GET", "/api/incident-assets/{asset}", "Read an asset's incident settings", "", "IncidentAssetSettings", "user", 200, "Escalation policy, default severity and runbooks."},
{"PUT", "/api/incident-assets/{asset}", "Save an asset's incident settings", "IncidentAssetSettings", "IncidentAssetSettings", "user", 200, "Incident management, or a manager of the asset's owner group. 404 when you may not read the asset."},
{"GET", "/api/incident-assets/{asset}/runbooks", "List an asset's runbooks", "", "Runbook[]", "user", 200, ""},
{"PUT", "/api/incident-assets/{asset}/runbooks", "Replace an asset's runbooks", "RunbookList", "Runbook[]", "user", 200, "kind url (https or this instance), wiki, action, flow or procedure; alertTypes optional. At most 30."},
// personal
{"GET", "/api/me/contact-methods", "List your contact methods", "", "ContactMethod[]", "session", 200, "Kinds, labels, hints and verification; destinations are never returned."},
{"POST", "/api/me/contact-methods", "Add a contact method", "ContactMethodInput", "ContactMethod", "session", 201, "kind (ntfy, pushover, email, twilio and the SMS presets, slack, discord, teams, webhook …) and its fields. Email and SMS send a code to verify; others are verified by a test that succeeds. Outbound addresses pass the SSRF guard."},
{"PUT", "/api/me/contact-methods/{id}", "Update a contact method", "ContactMethodInput", "ContactMethod", "session", 200, "Leave secret fields empty to keep them. A changed destination needs verifying again."},
{"DELETE", "/api/me/contact-methods/{id}", "Remove a contact method", "", "OK", "session", 200, "Its notification rules go with it; removing your last high-urgency method while you have upcoming shifts is refused (409) with the shifts."},
{"POST", "/api/me/contact-methods/{id}/verify", "Verify a contact method", "VerifyInput", "ContactMethod", "session", 200, "code (6 digits); 5 attempts per code, codes last 15 minutes."},
{"POST", "/api/me/contact-methods/{id}/test", "Send a test page", "", "TestResult", "session", 200, "At most 5 an hour."},
{"GET", "/api/me/notification-rules", "Read your notification rules", "", "NotificationRules", "session", 200, ""},
{"PUT", "/api/me/notification-rules", "Save your notification rules", "NotificationRules", "NotificationRules", "session", 200, "high and low: [{delayMinutes 0–120, contactMethodId}]; high needs at least one verified method at 0 minutes when you are on any schedule."},
{"GET", "/api/me/oncall", "Your on-call", "", "MyOnCall", "user", 200, "Your shifts for 30 days, incidents paged to you that are open, and your open action items."},
{"GET", "/api/users/{id}/contact-summary", "Read whether a person can be paged", "", "ContactSummary", "admin", 200, "Kinds, verification and last result only."},
{"GET", "/api/incident-providers", "List paging providers", "", "PagingProvider[]", "user", 200, "The instance, team and workspace providers you may manage: administrators and Incident management see all; team managers their teams'; workspace admins their workspaces'. Secrets are never returned."},
{"POST", "/api/incident-providers", "Add a paging provider", "PagingProviderInput", "PagingProvider", "user", 201, "scope instance, team or workspace with scopeId; channel email or sms; kind (an alerts kind able to send that channel) and its fields without recipients. One enabled provider per scope and channel. Addresses pass the SSRF guard."},
{"PUT", "/api/incident-providers/{id}", "Update a paging provider", "PagingProviderInput", "PagingProvider", "user", 200, "Current version required. Leave secret fields empty to keep them; scope cannot change."},
{"DELETE", "/api/incident-providers/{id}", "Delete a paging provider", "Version", "OK", "user", 200, "Step-up required. Pages already sent keep their record."},
{"POST", "/api/incident-providers/{id}/test", "Test a paging provider", "", "TestResult", "user", 200, "Sends one message to your own verified method on its channel; at most 5 an hour."},
{"GET", "/api/incidents/settings", "Read incident settings", "", "IncidentSettings", "admin", 200, ""},
{"PUT", "/api/incidents/settings", "Save incident settings", "IncidentSettings", "IncidentSettings", "admin", 200, "groupMinutes, reopenMinutes, linkHours 1–168, retentionDays 90–3650 (default 730), timelineAuditDetails. Current version required."},
{"POST", "/api/incident-pages/{id}/retry", "Retry a page", "", "IncidentPageDelivery", "admin", 200, "A failed or exhausted page, with a fresh set of attempts; 409 when the incident is no longer open for a paging event."},
{"GET", "/hooks/incidents/ack/{token}", "Show an acknowledge page", "", "", "public", 200, "Renders the incident's number, title and state for the link's person and a button; changes nothing."},
{"POST", "/hooks/incidents/ack/{token}", "Acknowledge from a link", "", "AckLinkResult", "public", 200, "Acknowledges; links never resolve. Acts as the link's person, who must still be able to read the incident. 410 when expired or the incident resolved; 429 beyond 20 a minute per address."},
```

Route coverage tests (`spec_test.go`) fail until every handler has its entry, as today. `web/src/lib/api.ts` types come from `typescript.go`.

### 5.3 Inbound events

`POST /hooks/incidents/events/{integration}` is the way in for Prometheus Alertmanager, Grafana Alerting, Zabbix, CI pipelines and anything that can send a webhook.

- **Authentication.** `Authorization: Token <token>`. The token is never put in the URL, so it does not land in proxy logs. The integration ID in the path picks the digest to compare, in constant time. A wrong token is recorded as an `authentication` refusal with the existing per-address limit.
- **Formats.** `events_v2` takes PagerDuty Events API v2's body, so existing senders can switch by changing the URL. `alertmanager` takes Alertmanager's webhook (one event per alert in `alerts[]`, `fingerprint` as the dedup key, `status` firing or resolved). `grafana` takes Grafana unified alerting's webhook, in the same way. `generic` takes `{title, severity, dedupKey, action, details}`.
- **Processing.** Each event is stored in `incident_inbound`, then queued as a signal. The response is `202 {dedupKey, status:"queued"}`. Rules with `source='event'` decide what happens to it. With no matching rule, the integration's own service, policy and default severity open an incident.
- **Safety.** At most 256 KiB, and at most 100 alerts per Alertmanager body. `details` are stored as JSON and shown escaped, never as HTML. Links from senders are shown only if they are `https:`. Inbound acknowledge and resolve act as the integration (`actor_kind='integration'`).

### 5.4 Live updates and widgets

- The existing WebSocket API gains topics `incidents` (list changes the viewer may see) and `incident:<id>` (its timeline). Each message is filtered per subscriber with the same visibility check.
- Dashboard widgets (registered in the dashboard workspace's catalog): **Open incidents** (by severity, with your own highlighted), **On-call now** (for a schedule or policy), **MTTA / MTTR** (a period and a grouping) and **My shifts**. They read the same endpoints as the viewer.

### 5.5 Outbound events for automation

Incidents emit `incident.triggered`, `incident.acknowledged`, `incident.escalated`, `incident.mitigated`, `incident.resolved`, `incident.reopened`, `incident.note_added`, `incident.action_item.created` and `incident.review.published`. They are delivered in two ways:

- An **event trigger** kind `incident` ([TRIGGERS.md](../TRIGGERS.md)), with filters for severity, service and event. A Flow can file a ticket, open a chat channel or run diagnostics. The run executes as the administrator who saved the trigger, as triggers do today.
- The **plugin event bus**, so plugins (a ticketing plugin, a chat plugin) can subscribe through API 5's events.

The event payload carries IDs, number, title, severity, state, services and URLs. Notes' bodies are not included. Consumers fetch them through the API with their own access.

---

## 6. Paging

### 6.1 Escalation engine

`incidents.Run` starts on every Core replica. Each loop, every 2 seconds and at once when signalled (as `alerts.signal`), does three things:

1. `SELECT … FROM incidents WHERE next_escalation_at <= now() ORDER BY next_escalation_at FOR UPDATE SKIP LOCKED LIMIT 50`. For each row, in its own transaction:
   - Check maintenance (§3.6). If a window applies, set `suppressed`, clear `next_escalation_at`, and record it.
   - Resolve the current step's targets **at this moment**: a user is themselves; a schedule gives its on-call person from `oncall.At(now)`; a group gives its active members, at most 20.
   - For each person, insert pages from their notification rules for the incident's urgency: `pending` for delay 0, `scheduled` with `next_attempt = now + delay` for the others. Insert channel posts to the policy's Alerters (on trigger only).
   - Add the people as `paged` responders, write the timeline event and advance `escalation_step`. Set `next_escalation_at = now + step.delay`. After the last step, either begin the next round (`repeats`) or apply the fallback.
2. `SELECT … FROM incident_pages WHERE state IN ('scheduled','pending','failed') AND next_attempt <= now() FOR UPDATE SKIP LOCKED LIMIT 100`. Each page is sent through `alerts.Send` with the contact method's kind and unsealed destination (§6.2), and then marked `sent` or `failed` with backoff. Before a scheduled page is sent, the incident is re-read. If it was acknowledged or resolved meanwhile, the page becomes `cancelled`.
3. Ack timeouts: incidents whose `ack_timeout_at <= now()` return to `triggered`, with escalation at the current step.

**Edge cases, decided:**

- **Nobody to page at a step** (an empty schedule, a person with no verified method): the step is recorded as "nobody could be paged: payments-primary has no one on call" and the engine moves to the next step **at once**, without waiting the delay.
- **Every step empty**, or the rounds are used up without an acknowledgement: with fallback `admins`, the engine raises one critical alert of the new type `incident_unrouted` ("INC-142 was not acknowledged; nobody could be paged"). The alert goes to Alerters and every administrator's inbox and the [instance banner](../ALERTS.md#instance-health). With fallback `none`, the incident simply stays triggered.
- **A person paged by two steps** gets one page per step, never duplicates within one step.
- **A replica dies mid-step**: its transaction rolls back, the row unlocks and another replica runs the step. A page is only marked sent after the provider accepted it, so in the worst case a person gets the same page twice. That is the same at-least-once choice as alert deliveries: a duplicate page is acceptable, a lost one is not.
- **Lag** between `next_escalation_at` and when it ran is exported (`wmi_incident_escalation_lag_seconds`). The instance health checks gain **Incident escalation**, critical when due escalations are more than 60 seconds late, like the execution dispatcher check.

### 6.2 Contact methods

People add their own methods under **My on-call → Contact methods**. A contact method reuses an alerts **kind** from the registry. There is no second implementation of ntfy, Pushover or Twilio. Only kinds marked `Pageable` (a new field on `alerts.Kind`) are offered:

| Group | Kinds |
|---|---|
| Push | ntfy (priority 5 for high urgency, 3 for low, with an action button), Pushover (priority 1 for high; 2 "emergency" with retry and expire, when the person asks for it), Gotify, Bark |
| Email | SMTP through the instance's mail settings (the person gives only the address), SendGrid, Resend, Brevo |
| SMS | Twilio, and the SMS presets (46elks, Plivo, Telnyx, seven.io, ClickSend …), sent through the **paging provider** that applies to the page. The person gives only the number |
| Chat (direct) | Slack and Discord incoming webhooks, Teams workflow URLs, Telegram (bot plus chat ID), Matrix, Signal (signal-cli REST) |
| Other | Webhook and template webhook |

**Paging providers, per team or workspace** (decision 3). Email and SMS go out through a **paging provider**: an account with an SMTP server or SMS service, stored in `incident_paging_providers`. A person's contact method holds only the recipient, so people never handle provider keys. A team can bring its own Twilio or mail account and pay for its own messages:

- **Who manages them.** Instance providers: administrators and Incident management. Team providers: the IAM group's managers and Incident management. Workspace providers: that workspace's admins and Incident management. Credentials are sealed with `Vault.SealFor("incidents.provider", id)`, declared in `audit_secrets.go`, never returned (empty fields keep the stored value, as for Alerters), and their addresses pass the SSRF guard at save and at send. Changes are audited, and deleting a provider needs step-up.
- **Which provider sends a page.** For a page about incident *I* to person *P* by channel *c*, the engine takes the first enabled provider for *c* of: the team that owns *I*'s escalation policy; the owner team of *I*'s first asset; *I*'s workspace (execution incidents); the instance. The page records `provider_id`, and the **Pages** tab shows which provider sent it. Teams are never charged for other teams' incidents.
- **When none applies**, email falls back to the instance's mail settings (the ones password resets use). SMS has no fallback: the page is recorded as "no SMS provider for team Shop", the person's next notification rule still runs, and the policy shows a warning.
- **Test** sends one message to the tester's own verified method through the provider, at most five an hour.

**Verification.** Email and SMS send a 6-digit code. The code is stored as a digest for 15 minutes, with 5 attempts, and sends are rate-limited to 5 an hour. Push and chat methods count as verified after a test page succeeds. Unverified methods never receive pages.

**Secrets.** The destination fields are sealed with `Vault.SealFor("incidents.contact", userID)`, so a sealed value copied to another user's row does not unseal. They are declared in `audit_secrets.go`, so the audit body shows `[redacted]`. Only a `hint` is ever returned. Admins see kinds and verification, never addresses (`contact-summary`). Error messages go through the alerts module's existing scrubber, so a provider error that echoes the URL never stores the token.

**SSRF.** Every outbound URL a person can enter (ntfy server, webhook, Matrix homeserver, Signal REST) passes `internal/probe/guard.go` at save time **and** at send time through the alerts HTTP client, which already uses the guard. People who are not administrators cannot point a page at private addresses. This is stricter than Alerters, which administrators configure. An admin may allow a private ntfy server for everyone by listing it in Incident settings.

### 6.3 What a page says, and the links

A page carries: **number, severity, title, service, state, what triggered it** (the first signal's message), **who else is paged**, and three links:

- **Open**: `https://<public URL>/#incident/142`. Signing in is required.
- **Acknowledge**: `https://<public URL>/hooks/incidents/ack/<token>`.
- **Runbook**: the first matching runbook, if any.

Kinds render the links in their own way. Links are a new field on `alerts.Notification`, so Alerters' channel posts get them too:

| Kind | How the links appear |
|---|---|
| ntfy | `Actions: http, Acknowledge, <ack URL>, method=POST, clear=true; view, Open, <open URL>`. One tap acknowledges from the phone's notification |
| Pushover | `url` = acknowledge page, `url_title` = "Acknowledge"; open link in the message |
| Slack, Mattermost | Block Kit buttons with URLs (link buttons, no app needed) |
| Discord | Link buttons (components with URLs) |
| Teams | Adaptive Card `Action.OpenUrl` |
| Email | Buttons as links, plus the plain URLs in the text part |
| SMS | `INC-142 SEV2 Shop down. Ack: <short ack URL>`. Under 160 characters where possible: the short URL is `/a/<token>`, the same token |
| Webhook | `links: [{kind, url}]` in the JSON |

### 6.4 Acknowledge links

- **Token.** 32 random bytes, base64url. Only its SHA-256 is stored (`incident_links`). It is bound to one incident, one person and the actions allowed. It expires after `link_hours` (24 by default) or when the incident resolves.
- **GET changes nothing.** Chat apps and mail scanners open links to preview them. A `GET` therefore renders a small page from Core: number, title, state, "Acknowledge as Kim Lee" and a button. The page is served with `Cache-Control: no-store`, `Referrer-Policy: no-referrer`, a strict CSP and no session. The button `POST`s the same URL with a per-render nonce, which is checked to block cross-site posts. ntfy's action `POST`s directly, with the header `X-WMI-Ack: 1`.
- **POST acknowledges as the person.** The person must still be active and still able to read the incident (re-checked at use). The link does not sign them in and grants nothing else. The audit entry is `incident.acknowledge` with actor *Kim Lee (acknowledge link)*, the address and the user agent. The timeline shows "acknowledged by Kim Lee from a notification".
- **Repeated use** is harmless: acknowledging an acknowledged incident answers 200 "already acknowledged by …". Links only acknowledge. There are no resolve links (decision 7), so resolving always needs a signed-in session.
- **Limits.** 20 POSTs a minute per address, and failures are recorded as authentication refusals. A leaked link lets someone acknowledge one incident as that person for at most a day. That is the accepted trade-off, the same one PagerDuty's email links make. Admins can shorten the lifetime to 1 hour.

### 6.5 Channels

An escalation policy's `alerter_ids` are channel posts: a Slack or Teams channel, a Discord webhook, or any Alerter. They receive trigger, acknowledge and resolve, with the links. Plain alert notifications are unchanged: if an Alerter's rules also match the underlying alert, it gets both posts. The Alerter form gains **Only incident posts**, which silences its alert rules when someone wants channel posts without duplicates.

---

## 7. Permissions and workspace scoping

### 7.1 Who can see an incident

A person can read an incident when **any** of these holds:

1. They are an **administrator**.
2. They are a **responder** on it (commander, responder, paged or subscriber).
3. They are a member of the **team** that owns its escalation policy or one of its services.
4. **Every** resource in `incident_resources` passes their `Reach` at read level. This is the same check as `alerts.scoped`, applied to all resources rather than any of them, because the title and timeline may name each one. In roles mode `Reach` allows everything, so everyone sees every incident, just as everyone sees every alert today. An incident with no resources, opened by hand or by an event, is readable by everyone in roles mode. In resource mode it is readable only through rules 1–3, or 5.
5. For `workspace_id` incidents: they are a **member of that workspace** and may read the failed item (folder restrictions apply, as in [Workspaces](../WORKSPACES.md#folder-and-item-permissions)).

Hidden incidents answer **404**, in lists, numbers, merges, links and WebSocket topics, so their numbers and titles do not leak. Adding a responder who cannot see the incident's resources is refused (422) instead of silently granting them sight. The person adding them must ask an admin, or pick someone who can.

### 7.2 Who can do what

| | Viewers | Operators | Responders (any role) | Team managers | Incident management right | Administrators |
|---|---|---|---|---|---|---|
| See incidents (§7.1), timelines, schedules, policies, reports | Yes | Yes | Yes | Yes | Yes | Yes |
| Acknowledge, change state, notes, severity, responders | No | Yes | **Yes, on their incidents** | Their team's | Yes | Yes |
| Open by hand, merge, attach signals, status page link | No | Yes | No | Their team's | Yes | Yes |
| Reviews and action items | Read | Edit | Edit their incidents | Their team's | Yes | Yes |
| Overrides | Their own shifts | Their own shifts | — | Their schedules | Yes | Yes |
| Schedules, policies, asset incident settings, runbooks, paging providers | No | No | No | Their team's | Yes | Yes |
| Rules, integrations, settings, page retries | No | No | No | No | Yes (not settings) | Yes |
| Own contact methods and notification rules | Yes | Yes | Yes | Yes | Yes | Yes |

**Responders are raised, not promoted.** A viewer on call can acknowledge and resolve the incident they were paged for. The request goes through `serveAs` to operator for that one incident, with the reason `incident responder` recorded in the audit `delegation`, exactly as a resource permission raises today ([Permissions](../PERMISSIONS.md#what-a-permission-allows)). Nothing else gets raised. Running a runbook Action still needs the person's own right to run it.

**The new right.** **Incident management** is added to the rights catalog. It is given by a new built-in template, **Incident manager**, and also by the built-in **Deployment operator** and **DevOps** templates (decision 4). It covers rules, integrations, schedules, policies, paging providers, asset incident settings and runbooks across all teams. It never grants reading incidents the holder could not otherwise see: §7.1 still applies to them, except for metadata such as rule names.

**Step-up** ([AUTHENTICATION.md](../AUTHENTICATION.md)). These go into the default `stepUpOperations`: deleting schedules, policies and integrations, rotating an integration token, and changing incident settings. Acknowledging and resolving never need step-up: a 3 a.m. page must not stall on a passkey prompt. Contact-method changes need a recent sign-in (5 minutes), like API keys, because a contact method decides where pages about your infrastructure go.

### 7.3 Teams and workspaces

- **Teams are IAM groups.** A schedule, policy or service names one group. That group's **managers** edit it. Its members see it in **My team's on-call** and match rule 3 of §7.1.
- **Automation workspaces** are namespaces for Automation items. They do not own incidents in general. Execution incidents carry `workspace_id`, which gives that workspace's members sight of them (rule 5). A workspace's own **Error handler** keeps working beside execution rules: one runs the workspace's Action, the other opens an incident.
- Workspaces do not own schedules or policies (decision 5). Paging providers can be set per workspace (decision 3).

### 7.4 What the timeline reveals

Audit entries in the timeline show **action, resource, actor, time and outcome** to everyone who can read the incident and the resource. This is what a responder needs: "kim deployed shop at 14:02". Details and request bodies, which the audit trail already redacts, are shown only to holders of **Auditing**, or to everyone when the admin turns on `timeline_audit_details`. Audit reads made for the timeline are recorded as one `access` entry per timeline request, not per row.

---

## 8. Agents

**No changes to the agent binary or protocol.** Paging is entirely Core-side.

When Core is down, nothing in Core can page anyone. That case belongs to the existing **watchers**: trusted uptime agents that notify through Alerters when Core stops answering. They are documented in [STATUS.md](../STATUS.md#watchers), with the same trade-off of keeping a copy of the Alerter's credentials on the agent. To make the on-call person hear about it, the guidance (in INCIDENTS.md, written in phase C) is: give the watchers a dedicated ntfy topic or Pushover group, and subscribe the on-call phone to it. Watchers are deliberately **not** given people's contact methods. Those are personal secrets, and copying them to agent servers would widen exposure for every person on a schedule (decision 6: a dedicated ntfy or Pushover target only).

---

## 9. AI incident responder: API surface (hooks only)

The agent itself is not designed here. These are the surfaces it would need. They are built so that any automated client, such as a Flow, a plugin or an external system, gets the same narrow access.

### 9.1 Identity and scopes

- The agent is a **service account** ([Permissions](../PERMISSIONS.md#service-accounts)) with an accountable owner, a purpose and an expiry, and it authenticates with its keys or a trusted JWT issuer.
- **API key scopes** are one model for **every module** (decision 10), built in phase G before the responder hooks. They are described here because incidents are the first consumer.

**The model.**

- **Every catalog route has exactly one scope**, `<group>:<verb>`.
  - The **group** is the route's area. By default it is the first path segment after `/api/`, normalised through one alias table in `spec.go` (`me/contact-methods` → `incidents`, `oncall` → `incidents`, `incident-rules` → `incidents`, `alert-deliveries` → `alerts`, `flow-runs` → `flows` …). The table is the single place where groups are decided.
  - The **verb** is `read` for `GET`/`HEAD`, and `write` for everything else.
- **Finer verbs** are declared on the route where an area needs them, as an optional `scope` field on `route`. Incidents declares `incidents:acknowledge`, `incidents:note`, `incidents:triage`, `incidents:propose` and `incidents:resolve`. Other modules can add theirs later (`stacks:deploy`, for example) without changing the model.
- **A key's scopes** are a list in `auth_api_keys.scopes`. Each entry is one of:
  - an exact scope (`incidents:read`);
  - a group wildcard (`incidents:*`);
  - a verb wildcard (`*:read`).
  
  `write` implies every finer verb in its group except those marked **explicit**. Only `incidents:resolve` is explicit today, so `incidents:write` does not include it.
- **An empty list keeps today's meaning**: the key can do everything its role allows. Existing keys, Action run tokens, sessions and the CLI are unchanged.
- **Enforcement** is in the same middleware that checks roles, after authentication and before any module runs. A route outside the key's scopes answers 403 with `{"error":"scope","need":"incidents:resolve"}`, and is recorded as an `authorization` refusal.
- **Routes without a catalog entry.** WebSockets, hooks and agent routes are not callable by scoped keys, except the WebSocket API with `*:read`, `<group>:read` topics only.
- **Scopes never add access.** The key's role, the owner's permissions and each module's visibility rules (§7.1 here) still apply. A scope can only narrow a key.
- **Where they are set.** Keys created under **Account → API keys**, service-account keys and federation exchanges (`POST /api/auth/federation/token` with `scopes`, capped by the issuer rule's new optional `scopes`) take a scope list. The key list shows each key's scopes. `GET /api/auth/scopes` lists every group and verb from the catalog, so the UI and CLI never hard-code them.
- **Coverage.** `spec_test.go` fails if a route's group is not in the generated list, or if a finer scope is declared but never used.

**The incident scopes.**

| Scope | Allows |
|---|---|
| `incidents:read` | Read incidents, timeline, context, schedules, on-call now, runbooks, reports |
| `incidents:note` | Add notes (shown with an *automated* badge and the service account's name) |
| `incidents:acknowledge` | Acknowledge, investigate and mitigate |
| `incidents:triage` | Change severity and assets, attach signals, add responders |
| `incidents:propose` | Create and withdraw proposals (§9.3) |
| `incidents:resolve` | Resolve and reopen directly. Explicit: off unless the owner grants it |
| `incidents:write` | Everything above except `resolve`, plus rules, schedules, policies and providers when the role allows them |

Routes outside a key's scopes answer 403 `scope`.

### 9.2 Context in one read

`GET /api/incidents/{id}/context` returns one bundle sized for a model's context:

- the incident;
- its signals with their details;
- its resources with current state (container status, the last 5 uptime results, the latest CPU, memory and disk sample);
- services with blast radius and owners;
- runbooks, with wiki text inline (at most 20 KiB each);
- who is on call;
- the last 100 timeline entries;
- the last 20 executions and changes on its resources;
- similar past incidents, by the same dedup key or service in the last 90 days, with their reviews' summaries.

Every part is filtered exactly like the separate reads. The bundle never contains secrets, masked environment values or contact methods.

### 9.3 Proposals and approvals

Anything with side effects outside the incident record is a **proposal**:

```json
POST /api/incidents/142/proposals
{"kind":"run","target":{"kind":"action","id":"…"},"arguments":{"stack":"shop"},
 "rationale":"Container restart loop after deploy 14:02; runbook step 2 says restart the worker.","expiresMinutes":30}
```

- Kinds: `run` (an Action, Flow or Procedure, with arguments), `transition` (resolve or mitigate, when the key lacks `incidents:resolve`), `merge` and `severity`.
- A proposal creates an approval with **kind `incident`** in the existing approvals module. It requires sign-in and has **no self-approval**: the service account can never approve its own. Groups default to the incident's responders, else the team. It has no resume links. It shows in **Approvals**, on the incident page as a card ("Proposed by Responder bot: restart worker. Approve / Reject"), and in the paged person's notifications as a link to the incident.
- **Approving runs it as the approver**, not as the service account, under the approver's own permissions to run that item. The run records both: `approval.approved` by the approver, `job.queued` with `delegation: incident proposal <id> by <service account>`. Approving never borrows the agent's rights. If the approver cannot run the item, the approve button is disabled with the reason.
- The timeline records proposal, decision and run. Every agent request is in the audit trail as that service account, with its `scopes`.
- Limits: at most 10 open proposals per incident and 60 agent requests a minute per key. A proposal expires after 5–120 minutes, 30 by default.

### 9.4 Events in

The agent learns of incidents through the `incident` **event trigger** or plugin events (§5.5), or by subscribing to the WebSocket topic `incidents` with its key. It needs no polling and gets no special channel.

### 9.5 MCP

The existing MCP module ([MCP.md](../MCP.md)) exposes tools that map one-to-one onto the routes above: `incidents_list`, `incident_context`, `incident_note`, `incident_acknowledge`, `incident_propose` and `oncall_now`. They carry the same scopes. An MCP client is just another key.

---

## 10. UI

### 10.1 Where it lives

A new header area, **Incidents** ("Incidents, on-call and reviews"), assigned in `web/src/lib/workspaces.ts` like Status and Websites. Pages live in `web/src/modules/incidents/`, with styles in `incidents.css` under the prefix `inc-` and the Graphite components (see [DESIGN.md](../../DESIGN.md)). Alerts stay in Overview, and each alert row gains an **Incident INC-142** chip when it is attached. Status → Incidents (the public status page incidents) is renamed **Status page incidents** to avoid two things called "Incidents" (decision 2).

| Page | Route | Contents | Who |
|---|---|---|---|
| **Overview** | `#incidents` | Verdict line ("2 open: 1 SEV1"), open incidents by severity, **on call now** for your teams, unacknowledged and overdue action items, MTTA and MTTR for 30 days with sparkline | Everyone |
| **Incidents** | `#incidents/list` | Table: number, severity chip, title, state (icon plus text), service, commander, age, signals. Filters as the API, saved in the URL. Bulk acknowledge and resolve | Everyone (actions per role) |
| **Incident page** | `#incident/<number>/<tab>` | Resource-workspace layout: breadcrumb, severity and state as kind tags, a meta line (service, opened, by what); a state stepper (triggered → resolved) with the next action as the primary button; tabs **Overview** (summary, affected and blast radius, runbooks, responders, linked status page), **Timeline**, **Signals**, **Pages**, **Review**. Proposals appear as cards above the tabs | Readers |
| **On-call** | `#oncall` and `#oncall/<schedule>` | Schedules list with who is on now; schedule page with a timeline grid (layers and final row, 1 day, 1 week and 2 weeks, today marked), gap warnings, **Add override** by dragging a span or with a form, and **Take this shift** for participants | Everyone; editors |
| **Escalation policies** | `#oncall/policies/<id>` | Steps as a vertical list with delays between them ("after 10 min"), each target showing who it pages **now**, repeats, ack timeout, channels, and warnings | Everyone; editors |
| **Services** | `#incidents/services` | With the service map: each service's policy, default severity and runbooks (also a tab on the service map's own service page, rendered by this module) | Everyone; editors |
| **Rules** | `#incidents/rules` | Ordered list with drag reorder, editor, and **Test** with a recent alert showing the outcome | Incident management |
| **Integrations** | `#incidents/integrations` | Inbound endpoints, format, last event, token rotate, copy-paste snippets for Alertmanager and Grafana | Incident management |
| **Reports** | `#incidents/reports` | MTTA, MTTR and time to mitigate (mean, median, p90) over time, by service, team or severity; on-call load per person (pages, off-hours pages); table view for every chart | Everyone (visible incidents) |
| **My on-call** | `#oncall/me` | Your next shifts (with "add to calendar"), incidents paged to you, action items, **Contact methods** (add, verify, test) and **Notification rules** ("High urgency: push at once, SMS after 5 min, call after …" built from rows) | Everyone |
| **Settings** | `#incidents/settings` | §3.1 settings, and **Paging providers** (instance, team and workspace providers, with each one's last result) | Admins; providers also for team managers and workspace admins |

Maintenance stays under **Status → Maintenance**. Its form gains the scope picker (services, servers, stacks) and the paging switches, and the Incidents overview links there with "Maintenance now or within 7 days".

### 10.2 Conventions kept

- Severity is a chip with text ("SEV1") and colour. State is an icon plus text, never colour alone (DESIGN.md). Times are relative, with the absolute time on hover, in the viewer's time zone. Schedules show the schedule's zone and the viewer's when they differ.
- **Phone first for responders.** The incident page and the acknowledge page work at 360 px. The primary action is sticky at the bottom, and the timeline collapses to one column. The acknowledge page is standalone (no app shell) and readable without JavaScript.
- Notes and review sections use the shared Markdown editor with preview. Rendering uses Core's sanitizer, never the browser.
- Charts follow the dashboard and chart conventions: legend, crosshair tooltip and table view.
- The bell inbox gets incident notifications (paged, assigned, review due), and the header shows a small **On call** badge while you are on call.

---

## 11. Phased delivery

Each phase is one commit series on the build branch; the orchestrator combines the Core features into one MR. Each phase is usable on its own and documented as it lands: `docs/INCIDENTS.md`, `docs/ONCALL.md`, API.md, METRICS.md and FEATURE-CHECKLIST.md entries. Each includes its tests (§13).

| Phase | MR | Contents | Depends on |
|---|---|---|---|
| **A** | Incidents core | Module and migrations v1–2 (incidents, resources, signals, responders, events, rules). The alerts hook and signal queue, alert rules, dedup and reopen, state machine, manual incidents, notes, visibility (§7.1), responder raise, Incident management right, the catalog entries, the area with Overview, list and incident page (Overview, Timeline with own events and signals, Signals tabs), and WebSocket topics. No paging yet | — |
| **B** | On-call schedules | Schedules, layers, restrictions, overrides, the shift calculator with DST tests, **On-call** pages, **My on-call** shifts, ICS feed, `oncall/now`, offboarding impact | A (area) |
| **C** | Paging | Escalation policies, contact methods (verification, sealing, SSRF), paging providers per team and workspace, notification rules, the escalation engine and pages, `alerts.Kind.Pageable`, `Notification.Links` and each kind's link rendering, acknowledge links, channels, fallback, the `incident_unrouted` alert, the **Incident escalation** health check, maintenance scope (uptime migration), INCIDENTS.md guidance for Core-down | A, B |
| **D** | More sources | Execution rules (error-handler sweep), vulnerability rules, inbound integrations (events v2, Alertmanager, Grafana, generic), time-window grouping, merge, attach and detach, rule **Test** | C |
| **E** | Context | Timeline enrichment (executions, audit changes, deployments, uptime events), asset incident settings, runbooks (URL, wiki, runnable items), the inventory adapters (`Incidents`, `OnCall`), project, stage and owner conditions, grouping suggestions and blast radius, when the inventory has shipped (hidden otherwise) | A; service map for its parts |
| **F** | Learn | Reviews and action items, status page link and publish, reports with MTTA, MTTR and time to mitigate, Prometheus metrics, dashboard widgets, `incident` event trigger and plugin events, search provider (with the search sibling) | A–C |
| **G** | Responder hooks | The API key scope model for every module (§9.1), approvals kind `incident`, proposals, `/context`, MCP tools | A, F (events) |
| **H** (deferred, decision 9) | Interactive chat and voice | Slack and Teams apps with in-chat acknowledge, SMS reply acknowledgement, voice calls through Twilio, stakeholder subscriptions | User decision |

Phases A–C are the minimum that replaces a hosted pager. D–G follow once C has landed; G needs the scope model first. Phase H is deferred and not built.

---

## 12. Benchmark

The comparison is with PagerDuty, Opsgenie (Atlassian, now folding into Jira Service Management and Compass), Grafana OnCall (OSS) and incident.io. The decision column records what WeManageIt does: **Match** (in this design), **Defer** (phase H or later) or **Skip** (not planned).

| Capability | PD | OG | Grafana OnCall | incident.io | WeManageIt |
|---|---|---|---|---|---|
| Incidents from monitoring alerts | ✓ | ✓ | ✓ | ✓ | **Match**: rules over every alert type (§4.1) |
| Inbound events API, Alertmanager and Grafana webhooks | ✓ | ✓ | ✓ | ✓ | **Match**: events v2-shaped, plus both formats (§5.3) |
| Email-to-incident integration | ✓ | ✓ | ✓ | ✓ | **Defer**: the SMTP event trigger plus a Flow covers it now |
| Deduplication by key | ✓ | ✓ | ✓ | ✓ | **Match** |
| Time-based grouping | ✓ | ✓ | ✓ (templates) | ✓ | **Match** |
| Content and ML grouping ("intelligent alert grouping") | ✓ (AIOps) | ✓ | — | ✓ | **Skip**: service-map suggestions instead (§4.3) |
| Flap protection and reopen | ✓ | ✓ | ✓ | ✓ | **Match** |
| Severity and urgency | ✓ | ✓ (P1–P5) | ✓ | ✓ | **Match**: SEV1–4 with high and low urgency |
| Custom states and fields | ✓ | ✓ | — | ✓ | **Skip**: a fixed state machine keeps metrics comparable. Custom fields **Defer** |
| Commander and responder roles | ✓ | ✓ | — | ✓ | **Match**: commander, responder, subscriber. Custom roles **Skip** |
| Schedules with layers, restrictions and overrides | ✓ | ✓ | ✓ | ✓ | **Match** |
| Shift swaps and "take shift" | ✓ | ✓ | ✓ | ✓ | **Match**: as overrides |
| ICS export of schedules | ✓ | ✓ | ✓ | ✓ | **Match** |
| Import schedules from ICS or Google Calendar | — | — | ✓ | — | **Defer** |
| Follow-the-sun via layers | ✓ | ✓ | ✓ | ✓ | **Match** |
| Escalation policies with repeats | ✓ | ✓ | ✓ | ✓ | **Match** |
| Ack timeout (re-trigger) | ✓ | ✓ | — | ✓ | **Match** |
| Personal notification rules by urgency | ✓ | ✓ | ✓ | ✓ | **Match** |
| Push through own mobile app | ✓ | ✓ | ✓ | ✓ | **Skip**: ntfy and Pushover with one-tap acknowledge |
| SMS | ✓ | ✓ | ✓ (cloud) | ✓ | **Match**: through the instance's provider |
| Voice calls | ✓ | ✓ | ✓ (cloud) | ✓ | **Defer** (H) |
| Acknowledge from email or SMS link | ✓ | ✓ | ✓ | ✓ | **Match** |
| Acknowledge by SMS reply | ✓ | ✓ | ✓ | — | **Defer** (H) |
| Slack and Teams interactive (buttons act in chat) | ✓ | ✓ | ✓ | ✓ (core) | **Defer** (H); link buttons now |
| Incident chat channel per incident | ✓ | — | — | ✓ | **Skip**: a Flow on `incident.triggered` can create one |
| Maintenance windows | ✓ | ✓ | ✓ | ✓ | **Match**: one engine shared with Status |
| Event rules, routing and suppression | ✓ | ✓ | ✓ (routes) | ✓ | **Match**: closed condition set |
| Business services and dependencies, impact | ✓ | ✓ (Compass) | — | ✓ (catalog) | **Match**: through the service map sibling |
| Runbooks per service; runbook automation | ✓ (RBA, paid) | ✓ | — | ✓ (workflows) | **Match**: links and runnable Automation items |
| Timeline with changes and deploys | ✓ (change events) | ✓ | — | ✓ | **Match**: from audit and jobs, no extra integration |
| Status page from incident | ✓ | ✓ | — | ✓ | **Match**: the built-in status pages |
| Stakeholder subscriptions and updates | ✓ | ✓ | — | ✓ | **Defer** |
| Postmortems with templates and action items | ✓ | ✓ | — | ✓ | **Match**: one built-in template. Custom templates **Defer** |
| Follow-ups exported to Jira and Linear | ✓ | ✓ | — | ✓ | **Defer**: an event plus a Flow or plugin |
| MTTA and MTTR analytics | ✓ | ✓ | ✓ | ✓ | **Match**, plus p90 and on-call load |
| On-call compensation and pay reports | — | — | — | ✓ | **Skip** |
| AI summaries and SRE agent | ✓ | ✓ | — | ✓ | **Defer**: API hooks only (§9) |
| Heartbeat and dead-man monitoring | ✓ | ✓ | ✓ | — | **Match** already: push monitors and the dead-man's switch |
| Multi-tenant teams and RBAC | ✓ | ✓ | ✓ | ✓ | **Match**: IAM groups plus resource visibility |
| Audit trail of incident actions | ✓ | ✓ | partial | ✓ | **Match**: the chained audit trail |
| Self-hosted | — | — | ✓ | — | **Match** |

---

## 13. Test plan

Following the repository's practice: Go unit tests, PostgreSQL integration tests in `internal/server` (named `TestIncidents`, `TestOnCall`, `TestPaging`, `TestIncidentSources`, `TestIncidentReviews`, `TestIncidentResponderAPI`), and Playwright browser checks in `web/tests/incidents.mjs` and `web/tests/oncall.mjs` (`npm run test:incidents`). Docker is not needed. Providers are local HTTP and SMTP servers, as the alerts tests use.

**Unit**

- Schedule calculator: daily, weekly and custom rotations, handoffs across DST changes (Europe/London, America/New_York, Australia/Lord_Howe's half-hour shift), restrictions across midnight, layer precedence, overrides overlapping layers and each other, users removed mid-rotation, `starts` and `ends`, gap detection. Property test: at any instant at most one final person per schedule, and the final person is in some layer or an override.
- State machine: every allowed and refused transition, timestamps set once, reopen windows, ack timeout.
- Rules: each condition, order and `stop`, severity mapping, template guard limits (reusing `template_guard_test` patterns), service and policy resolution fallbacks.
- Dedup and grouping: the same key twice, reopen within and after the window, time-window grouping by service, merge moving everything, auto-resolve only when every alert resolved.
- Link tokens: digest storage, expiry, wrong person, resolve not allowed, GET has no effect, nonce required, repeated acknowledge.
- Link rendering per kind: ntfy action header, Slack and Discord buttons, Teams card, SMS length under 160 with the short URL.

**PostgreSQL integration**

- From alert to incident end to end. Alerts and Alerters behave exactly as before, with byte-identical deliveries for an Alerter that ignores incidents.
- **Two engines, one database**: two `incidents.Run` loops against the same database page each step once, and a killed transaction is retried by the other. Race test: 50 concurrent identical signals open exactly one incident.
- Escalation timing with a fake clock: steps, delays, repeats, empty steps skipped at once, fallback `incident_unrouted` raised once, scheduled pages cancelled on acknowledge, the health check firing when lag exceeds 60 seconds.
- Maintenance: a monitor window (no alert, as today), a service window (incident suppressed, timeline entry), `page_after` paging at the end of the window.
- **Visibility matrix** in roles mode and in resource mode: viewers, operators, responders, team members, workspace members, administrators. Hidden incidents answer 404 on every route, in lists, merges, numbers, links, WebSocket topics, reports and timelines. A responder who could not read a resource is refused (422).
- Responder raise: a viewer acknowledges a paged incident, the audit `delegation` says `incident responder`, and the viewer still cannot run a runbook Action they lack rights to.
- Secrets: contact destinations sealed per user (a row copied to another user does not unseal), never in responses, `[redacted]` in audit bodies, provider errors scrubbed. SSRF guard refusals for private ntfy and webhook addresses from non-admins, at save and at send.
- Inbound: token in the header only, constant-time compare, refusals recorded, size and rate limits, the Alertmanager and Grafana sample payloads (fixtures from their docs), resolve by dedup key.
- Execution and vulnerability sources: one incident per failure even with two sweepers, test runs excluded, finding conditions.
- Timeline: each source filtered by the viewer's reach; audit details only with Auditing; one `access` entry per request.
- Reviews and action items: draft creation on SEV1–2 resolve, publish freeze, status page link creating an `uptime_incidents` entry with only the given public text.
- Metrics: MTTA and MTTR exclusions (merged, suppressed, retroactive), off-hours calculation in each person's zone.
- Responder API: scoped keys refused outside scope (403 `scope`), proposals create approvals with no self-approval, approval runs as the approver with both recorded, limits enforced.
- Step-up on the listed operations. Recent sign-in for contact methods.

**Browser**

Open an incident from a test alert, acknowledge it from the incident page, add a note and pin it, resolve it, write and publish the review. Build a two-layer schedule and see the final row, drag an override, and take a shift as a participant. Build a policy and see "pages now". Add a webhook contact method, test it and verify it. Acknowledge from the link page at phone width with JavaScript off. Check the accessibility of the state stepper and severity chips (text, not colour alone).

**Live acceptance (tracked like ALERT-LIVE, as INC-LIVE)**

Real ntfy (one-tap acknowledge from Android and iOS), Pushover emergency priority, Twilio SMS, Slack, Discord and Teams buttons, email through a real relay, Alertmanager and Grafana sending to an integration, and an HA pair with one replica killed mid-escalation.

---

## 14. Decisions

The user answered every open question on 2026-10-22. Each answer below is reflected in the sections it names.

1. **Default rule.** *Critical alerts → SEV2 incident* ships **off** on upgrade. The empty Incidents overview offers a one-click **Turn on** (§3.2, §10.1).
2. **Navigation.** A new **Incidents** header area. Status's public incidents are renamed **Status page incidents** (§10.1).
3. **Paging providers, per team or workspace.** Teams can bring their own Twilio, SMS or mail account. The provider is chosen from the incident's team, then its asset's owner team, then its workspace, then the instance (§3.5, §6.2). *This differs from the recommendation.*
4. **Incident management** is given by the new *Incident manager* template **and** by *Deployment operator* and *DevOps* (§7.2).
5. **On-call ownership.** IAM groups are the teams. Workspaces do not own schedules for now (§2, §7.3).
6. **Core-down watchers** page a dedicated ntfy or Pushover target only. People's contact methods are never copied to agents (§8).
7. **Notification links acknowledge only.** There are no resolve links (§3.5, §6.4).
8. **Retention.** Incidents and their reviews are kept for **2 years** by default (90–3650 days), separately from alerts' 90 days (§3.1).
9. **Phase H is deferred.** No voice calls, SMS-reply acknowledgement, or Slack and Teams in-chat buttons (§11, §12).
10. **API key scopes.** One scope model for every module is built before phase G (§9.1). *This differs from the recommendation.*

Decisions from sibling designs that change this one:

- **`labelMatchers`** (observability decision 14): label conditions with `=`, `!=`, `=~` and `!~` over alert `Details` (§4.2).
- **Project label** (service map decision 2): rules, filters and reports can use the inventory's optional project label (§4.2).
- **Hidden impact** (service map decision 3): blast radius shows "+ N more you cannot see", without names (§4.6).
- **Observability alert type** (observability §3.4): one path, alerts of type `observability_rule` keyed `obs:<fingerprint>`. Silences before raising live in Observability, and mute timings are the shared maintenance windows (§4.1).
- **Grafana import** (observability): its importer maps notification policies to incident rules and escalation policies through this module's API. Incidents adds no importer.
- **Compliance** opens incidents through `incidents.Open` and posts with `AddTimelineEvent`. It never closes them (§4.1).
- **Zabbix write-back** (migration decision 6): acknowledgements, closes and notes made in WeManageIt are written back by the Zabbix plugin, which subscribes to the `incident.*` plugin events (§5.5). Incidents adds no Zabbix-specific code.
- **OVH support tickets** (cloud decision O2): plugins may offer actions on the incident page through plugin API 6. Incidents shows a plugin's incident actions next to its runbooks, and they run under the plugin's own approval rules.

## 15. Implementation notes

What the build does differently from the sections above, and what it has not built yet:

- **Rule templates** (§4.2) take placeholders only (`{{.Title}}`, `{{.Details.team}}` …), not Go templates. This is simpler and safe by construction.
- **Page-capable kinds** (§6.2) are listed in the incidents module. `alerts.Kind` has no `Pageable` field.
- **Links in notifications** (§6.3):
  - Every kind lists them in the text.
  - ntfy shows them as action buttons (acknowledge is a POST).
  - Webhooks receive them as `links`.
  - Slack Block Kit and Teams card buttons are not built yet.
- **Off-hours pages** in reports are counted against 08:00–20:00 UTC, not each person's own time zone.
- **Failed executions and vulnerability findings** (§4.1) are swept every 30 seconds rather than pushed by their modules. Each failed run or new finding is still claimed once. Neither path has an integration test yet.
- **Inventory hooks** (`Assets`, `AssetsByID`, `Impact`) are wired once the service map build merges. Until then, asset features are hidden, as §4.6 says.
- **API key scopes**:
  - Personal keys take them.
  - Service-account keys and federation exchanges do not yet.
  - Scoped keys cannot use the WebSocket API.
- **Not built yet**:
  - MCP tools (§9.5)
  - Prometheus incident metrics (§4.9)
  - dashboard widgets (§5.4)
  - the `incident` event trigger and plugin events (§5.5)
  - the search provider
  - adding the listed operations to the default step-up list (§7.2)
