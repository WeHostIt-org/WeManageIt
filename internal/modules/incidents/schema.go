package incidents

import "wemanageit/internal/modules/alerts"

// migrations are the module's schema versions, applied in order and
// recorded in module_migrations as ('incidents', n). See
// docs/design/incidents-oncall.md §3.
var migrations = []string{
	// 1: incidents, what they are about, their signals, responders and
	// timeline, the signal queue and the rules that open them.
	`CREATE TABLE incident_settings(id integer PRIMARY KEY CHECK(id=1),
 group_minutes integer NOT NULL DEFAULT 5 CHECK(group_minutes BETWEEN 0 AND 1440),
 reopen_minutes integer NOT NULL DEFAULT 30 CHECK(reopen_minutes BETWEEN 0 AND 1440),
 link_hours integer NOT NULL DEFAULT 24 CHECK(link_hours BETWEEN 1 AND 168),
 retention_days integer NOT NULL DEFAULT 730 CHECK(retention_days BETWEEN 90 AND 3650),
 timeline_audit_details boolean NOT NULL DEFAULT false,
 version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO incident_settings(id) VALUES(1);
CREATE SEQUENCE incident_number;
CREATE TABLE incidents(id uuid PRIMARY KEY, number bigint NOT NULL UNIQUE DEFAULT nextval('incident_number'),
 title text NOT NULL CHECK(length(title) BETWEEN 1 AND 200), summary text NOT NULL DEFAULT '',
 severity smallint NOT NULL CHECK(severity BETWEEN 1 AND 4),
 urgency text NOT NULL CHECK(urgency IN ('high','low')),
 state text NOT NULL DEFAULT 'triggered' CHECK(state IN ('triggered','acknowledged','investigating','mitigated','resolved')),
 source text NOT NULL CHECK(source IN ('alert','execution','vulnerability','event','compliance','manual','agent')),
 dedup_key text NOT NULL DEFAULT '',
 rule_id uuid, integration_id uuid, auto_resolve boolean NOT NULL DEFAULT false,
 escalation_policy_id uuid,
 escalation_step integer NOT NULL DEFAULT 0, escalation_round integer NOT NULL DEFAULT 0,
 next_escalation_at timestamptz, ack_timeout_at timestamptz,
 suppressed text NOT NULL DEFAULT '' CHECK(suppressed IN ('','maintenance','rule')),
 suppressed_window uuid,
 workspace_id uuid,
 signal_count integer NOT NULL DEFAULT 1, last_signal_at timestamptz NOT NULL DEFAULT now(),
 triggered_at timestamptz NOT NULL DEFAULT now(), acknowledged_at timestamptz, mitigated_at timestamptz, resolved_at timestamptz,
 acknowledged_by uuid REFERENCES users(id) ON DELETE SET NULL, resolved_by uuid REFERENCES users(id) ON DELETE SET NULL,
 resolve_reason text NOT NULL DEFAULT '' CHECK(resolve_reason IN ('','manual','signals','merged','timeout','agent','event')),
 merged_into uuid REFERENCES incidents(id) ON DELETE SET NULL,
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, created_by_name text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX incidents_open_key ON incidents(dedup_key) WHERE state<>'resolved' AND dedup_key<>'';
CREATE INDEX incidents_due ON incidents(next_escalation_at) WHERE next_escalation_at IS NOT NULL;
CREATE INDEX incidents_open ON incidents(severity, triggered_at DESC) WHERE state<>'resolved';
CREATE INDEX incidents_time ON incidents(triggered_at DESC);
CREATE INDEX incidents_key ON incidents(dedup_key, resolved_at DESC) WHERE dedup_key<>'';
CREATE INDEX incidents_fts ON incidents USING gin(to_tsvector('simple', title || ' ' || summary));
CREATE TABLE incident_resources(incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 kind text NOT NULL, resource_id text NOT NULL, name text NOT NULL DEFAULT '', environment_id uuid, asset_id uuid,
 PRIMARY KEY(incident_id, kind, resource_id));
CREATE INDEX incident_resources_lookup ON incident_resources(kind, resource_id);
CREATE INDEX incident_resources_asset ON incident_resources(asset_id) WHERE asset_id IS NOT NULL;
CREATE TABLE incident_signals(id bigserial PRIMARY KEY, incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 alert_id bigint REFERENCES alerts(id) ON DELETE SET NULL, job_id text, finding_id text, event_id bigint,
 how text NOT NULL CHECK(how IN ('rule','dedup','group','service','manual','merge','agent','compliance')),
 title text NOT NULL DEFAULT '', at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX incident_signals_alert ON incident_signals(alert_id) WHERE alert_id IS NOT NULL;
CREATE INDEX incident_signals_incident ON incident_signals(incident_id, at);
CREATE TABLE incident_responders(incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 role text NOT NULL CHECK(role IN ('commander','responder','paged','subscriber')),
 added_by text NOT NULL DEFAULT '', added_at timestamptz NOT NULL DEFAULT now(), acknowledged_at timestamptz,
 PRIMARY KEY(incident_id, user_id));
CREATE UNIQUE INDEX incident_one_commander ON incident_responders(incident_id) WHERE role='commander';
CREATE INDEX incident_responders_user ON incident_responders(user_id);
CREATE TABLE incident_events(id bigserial PRIMARY KEY, incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 at timestamptz NOT NULL DEFAULT now(), kind text NOT NULL,
 actor_kind text NOT NULL CHECK(actor_kind IN ('user','service_account','system','ack_link','integration')),
 actor_id text NOT NULL DEFAULT '', actor_name text NOT NULL DEFAULT '',
 body text NOT NULL DEFAULT '', data jsonb NOT NULL DEFAULT '{}', pinned boolean NOT NULL DEFAULT false,
 edited_at timestamptz, deleted boolean NOT NULL DEFAULT false);
CREATE INDEX incident_events_incident ON incident_events(incident_id, at);
CREATE INDEX incident_events_fts ON incident_events USING gin(to_tsvector('simple', body)) WHERE kind='note';
CREATE TABLE incident_signal_queue(id bigserial PRIMARY KEY,
 kind text NOT NULL CHECK(kind IN ('alert','execution','vulnerability','event')),
 ref text NOT NULL, event text NOT NULL CHECK(event IN ('open','escalate','resolve','fail','acknowledge')), level text NOT NULL DEFAULT '',
 at timestamptz NOT NULL DEFAULT now(), attempts integer NOT NULL DEFAULT 0, last_error text NOT NULL DEFAULT '', next_attempt timestamptz NOT NULL DEFAULT now());
CREATE TABLE incident_rules(id uuid PRIMARY KEY, name text NOT NULL UNIQUE, position integer NOT NULL, enabled boolean NOT NULL DEFAULT true,
 source text NOT NULL CHECK(source IN ('alert','execution','vulnerability','event','compliance')),
 conditions jsonb NOT NULL DEFAULT '{}',
 action text NOT NULL CHECK(action IN ('incident','suppress','ignore')),
 severity smallint CHECK(severity BETWEEN 1 AND 4),
 asset_id uuid, escalation_policy_id uuid,
 group_key text NOT NULL DEFAULT '', group_minutes integer CHECK(group_minutes BETWEEN 0 AND 1440),
 title text NOT NULL DEFAULT '', auto_resolve boolean NOT NULL DEFAULT true, stop boolean NOT NULL DEFAULT true,
 builtin text NOT NULL DEFAULT '',
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO incident_rules(id,name,position,enabled,source,conditions,action,severity,builtin)
 VALUES('00000000-0000-4000-8000-0000000001c1','Critical alerts',1,false,'alert','{"minLevel":"critical"}','incident',2,'critical-alerts');`,
	// 2: on-call schedules, their layers and overrides (phase B).
	`CREATE TABLE oncall_schedules(id uuid PRIMARY KEY, name text NOT NULL UNIQUE, description text NOT NULL DEFAULT '',
 timezone text NOT NULL DEFAULT 'UTC', team_id uuid REFERENCES iam_groups(id) ON DELETE SET NULL,
 ics_token_digest bytea,
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE oncall_layers(id uuid PRIMARY KEY, schedule_id uuid NOT NULL REFERENCES oncall_schedules(id) ON DELETE CASCADE,
 position integer NOT NULL, name text NOT NULL DEFAULT '',
 rotation text NOT NULL CHECK(rotation IN ('daily','weekly','custom')),
 shift_minutes integer NOT NULL CHECK(shift_minutes BETWEEN 60 AND 525600),
 handoff timestamptz NOT NULL, participants uuid[] NOT NULL,
 restrictions jsonb NOT NULL DEFAULT '[]', starts timestamptz, ends timestamptz,
 UNIQUE(schedule_id, position));
CREATE TABLE oncall_overrides(id uuid PRIMARY KEY, schedule_id uuid NOT NULL REFERENCES oncall_schedules(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 starts timestamptz NOT NULL, ends timestamptz NOT NULL CHECK(ends > starts),
 replaces uuid REFERENCES users(id) ON DELETE SET NULL,
 reason text NOT NULL DEFAULT '', created_by uuid REFERENCES users(id) ON DELETE SET NULL, created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX oncall_overrides_time ON oncall_overrides(schedule_id, starts, ends);
CREATE TABLE escalation_policies(id uuid PRIMARY KEY, name text NOT NULL UNIQUE, description text NOT NULL DEFAULT '',
 team_id uuid REFERENCES iam_groups(id) ON DELETE SET NULL,
 repeats integer NOT NULL DEFAULT 0 CHECK(repeats BETWEEN 0 AND 9),
 ack_timeout_minutes integer NOT NULL DEFAULT 0 CHECK(ack_timeout_minutes BETWEEN 0 AND 1440),
 alerter_ids uuid[] NOT NULL DEFAULT '{}',
 fallback text NOT NULL DEFAULT 'admins' CHECK(fallback IN ('admins','none')),
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE escalation_steps(policy_id uuid NOT NULL REFERENCES escalation_policies(id) ON DELETE CASCADE, position integer NOT NULL,
 delay_minutes integer NOT NULL CHECK(delay_minutes BETWEEN 1 AND 1440), targets jsonb NOT NULL,
 PRIMARY KEY(policy_id, position));
ALTER TABLE incidents ADD CONSTRAINT incidents_policy FOREIGN KEY(escalation_policy_id) REFERENCES escalation_policies(id) ON DELETE SET NULL;
CREATE TABLE incident_asset_settings(asset_id uuid PRIMARY KEY,
 escalation_policy_id uuid REFERENCES escalation_policies(id) ON DELETE SET NULL,
 default_severity smallint CHECK(default_severity BETWEEN 1 AND 4),
 version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE asset_runbooks(id uuid PRIMARY KEY, asset_id uuid NOT NULL, position integer NOT NULL,
 title text NOT NULL CHECK(length(title) BETWEEN 1 AND 120),
 kind text NOT NULL CHECK(kind IN ('url','wiki','action','flow','procedure')),
 url text NOT NULL DEFAULT '', ref_id text NOT NULL DEFAULT '', alert_types text[] NOT NULL DEFAULT '{}',
 UNIQUE(asset_id, position));`,
	// 3: paging (phase C): people's contact methods and notification rules,
	// pages, acknowledge links and paging providers per team or workspace.
	`ALTER TABLE incident_settings ADD COLUMN private_hosts text[] NOT NULL DEFAULT '{}';
CREATE TABLE contact_methods(id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 kind text NOT NULL, label text NOT NULL CHECK(length(label) BETWEEN 1 AND 60),
 destination text NOT NULL, hint text NOT NULL DEFAULT '',
 verified_at timestamptz, verify_digest bytea, verify_expires timestamptz, verify_attempts integer NOT NULL DEFAULT 0,
 last_result text NOT NULL DEFAULT '', last_sent_at timestamptz,
 version integer NOT NULL DEFAULT 1, created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX contact_methods_user ON contact_methods(user_id);
CREATE TABLE notification_rules(id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 urgency text NOT NULL CHECK(urgency IN ('high','low')),
 delay_minutes integer NOT NULL DEFAULT 0 CHECK(delay_minutes BETWEEN 0 AND 120),
 contact_method_id uuid NOT NULL REFERENCES contact_methods(id) ON DELETE CASCADE,
 UNIQUE(user_id, urgency, delay_minutes, contact_method_id));
CREATE TABLE incident_paging_providers(id uuid PRIMARY KEY, name text NOT NULL,
 scope text NOT NULL CHECK(scope IN ('instance','team','workspace')), scope_id uuid,
 channel text NOT NULL CHECK(channel IN ('email','sms')), kind text NOT NULL, destination text NOT NULL,
 enabled boolean NOT NULL DEFAULT true, last_sent_at timestamptz, last_error text NOT NULL DEFAULT '',
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now(),
 CHECK((scope='instance') = (scope_id IS NULL)));
CREATE UNIQUE INDEX incident_paging_providers_one ON incident_paging_providers(scope, coalesce(scope_id,'00000000-0000-0000-0000-000000000000'), channel) WHERE enabled;
CREATE TABLE incident_pages(id bigserial PRIMARY KEY, incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 user_id uuid REFERENCES users(id) ON DELETE CASCADE,
 contact_method_id uuid REFERENCES contact_methods(id) ON DELETE SET NULL,
 alerter_id uuid REFERENCES alerters(id) ON DELETE CASCADE,
 provider_id uuid REFERENCES incident_paging_providers(id) ON DELETE SET NULL,
 event text NOT NULL CHECK(event IN ('trigger','escalate','reminder','acknowledge','resolve','test')),
 step integer NOT NULL DEFAULT 0, round integer NOT NULL DEFAULT 0,
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('scheduled','pending','failed','exhausted','sent','cancelled')),
 attempts integer NOT NULL DEFAULT 0, next_attempt timestamptz NOT NULL DEFAULT now(),
 last_error text NOT NULL DEFAULT '', sent_at timestamptz, created_at timestamptz NOT NULL DEFAULT now(),
 CHECK((user_id IS NULL) <> (alerter_id IS NULL)));
CREATE INDEX incident_pages_due ON incident_pages(next_attempt) WHERE state IN ('scheduled','pending','failed');
CREATE INDEX incident_pages_incident ON incident_pages(incident_id);
CREATE TABLE incident_links(token_digest bytea PRIMARY KEY, incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE, page_id bigint REFERENCES incident_pages(id) ON DELETE SET NULL,
 expires_at timestamptz NOT NULL, used_at timestamptz, used_from text NOT NULL DEFAULT '');
CREATE INDEX incident_links_expiry ON incident_links(expires_at);
ALTER TABLE incidents ADD COLUMN page_after boolean NOT NULL DEFAULT true;
CREATE TABLE incident_contact_tests(id bigserial PRIMARY KEY, user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 contact_method_id uuid, at timestamptz NOT NULL DEFAULT now());
CREATE INDEX incident_contact_tests_user ON incident_contact_tests(user_id, at);
CREATE TABLE incident_integrations(id uuid PRIMARY KEY, name text NOT NULL UNIQUE,
 format text NOT NULL CHECK(format IN ('events_v2','alertmanager','grafana','generic')),
 token_digest bytea NOT NULL, token_hint text NOT NULL DEFAULT '',
 enabled boolean NOT NULL DEFAULT true, default_severity smallint NOT NULL DEFAULT 3 CHECK(default_severity BETWEEN 1 AND 4),
 asset_id uuid, escalation_policy_id uuid REFERENCES escalation_policies(id) ON DELETE SET NULL,
 last_event_at timestamptz, events_total bigint NOT NULL DEFAULT 0, last_error text NOT NULL DEFAULT '',
 created_by uuid REFERENCES users(id) ON DELETE SET NULL, version integer NOT NULL DEFAULT 1, created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE incident_inbound(id bigserial PRIMARY KEY, integration_id uuid NOT NULL REFERENCES incident_integrations(id) ON DELETE CASCADE,
 dedup_key text NOT NULL, action text NOT NULL CHECK(action IN ('trigger','acknowledge','resolve')),
 summary text NOT NULL, severity text NOT NULL DEFAULT '', source text NOT NULL DEFAULT '',
 details jsonb NOT NULL DEFAULT '{}', links jsonb NOT NULL DEFAULT '[]', received_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX incident_inbound_key ON incident_inbound(integration_id, dedup_key, received_at DESC);`,
	// 4: swept sources (phase D), reviews and action items (phase F), and
	// proposals from automated responders (phase G).
	`CREATE TABLE incident_source_seen(kind text NOT NULL, ref text NOT NULL, at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(kind, ref));
CREATE TABLE incident_reviews(incident_id uuid PRIMARY KEY REFERENCES incidents(id) ON DELETE CASCADE,
 state text NOT NULL DEFAULT 'draft' CHECK(state IN ('draft','in_review','published')),
 owner_id uuid REFERENCES users(id) ON DELETE SET NULL, due_at timestamptz,
 sections jsonb NOT NULL DEFAULT '{}',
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
CREATE TABLE incident_proposals(id uuid PRIMARY KEY, incident_id uuid NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK(kind IN ('run','transition','merge','severity')),
 target jsonb NOT NULL DEFAULT '{}', arguments jsonb NOT NULL DEFAULT '{}', rationale text NOT NULL,
 state text NOT NULL DEFAULT 'waiting' CHECK(state IN ('waiting','approved','rejected','withdrawn','expired','failed','done')),
 approval_id uuid, proposed_by uuid REFERENCES users(id) ON DELETE SET NULL, proposed_by_name text NOT NULL DEFAULT '',
 decided_by text NOT NULL DEFAULT '', result text NOT NULL DEFAULT '', job_id text NOT NULL DEFAULT '',
 expires_at timestamptz NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), decided_at timestamptz);
CREATE INDEX incident_proposals_incident ON incident_proposals(incident_id, created_at DESC);`,
	// 5: whether an administrator saved a paging provider, so its SMTP
	// connections may reach private addresses; others are checked when
	// they connect, not only when saved (audit 2026-11 L-12). Existing
	// providers count as their creator's.
	`ALTER TABLE incident_paging_providers ADD COLUMN admin_saved boolean NOT NULL DEFAULT false;
UPDATE incident_paging_providers p SET admin_saved=true FROM users u WHERE u.id=p.created_by AND u.role='admin';`,
	// 6: Notifications' external subscribers (people without accounts) own
	// contact methods too: a method belongs to a user or a subscriber.
	`ALTER TABLE contact_methods ADD COLUMN subscriber_id uuid, ALTER COLUMN user_id DROP NOT NULL,
 ADD CONSTRAINT contact_methods_owner CHECK((user_id IS NULL) <> (subscriber_id IS NULL));
CREATE INDEX contact_methods_subscriber ON contact_methods(subscriber_id) WHERE subscriber_id IS NOT NULL;
ALTER TABLE incident_contact_tests ADD COLUMN subscriber_id uuid, ALTER COLUMN user_id DROP NOT NULL;
CREATE INDEX incident_contact_tests_subscriber ON incident_contact_tests(subscriber_id, at) WHERE subscriber_id IS NOT NULL;`,
	// 7: Notifications' Escalate step opens and joins incidents with
	// notification events as signals, and names the route that opened one.
	`ALTER TABLE incident_signals ADD COLUMN notify_event_id bigint, ADD COLUMN resolved_at timestamptz;
CREATE INDEX incident_signals_notify ON incident_signals(notify_event_id) WHERE notify_event_id IS NOT NULL;
ALTER TABLE incidents ADD COLUMN notify_route text NOT NULL DEFAULT '';`,
	// 8: paging, push and escalation. Pages say when they arrived and were
	// acknowledged, and fall back to the next method (confirm.go); steps
	// choose methods and Alerters; people mark themselves unavailable, swap
	// shifts and leave handoff notes (oncall_people.go); reports use the
	// team's office hours.
	`ALTER TABLE incident_pages ADD COLUMN delivered_at timestamptz, ADD COLUMN acknowledged_at timestamptz,
 ADD COLUMN confirm_by timestamptz, ADD COLUMN fell_back boolean NOT NULL DEFAULT false, ADD COLUMN held boolean NOT NULL DEFAULT false;
CREATE INDEX incident_pages_confirm ON incident_pages(confirm_by) WHERE confirm_by IS NOT NULL;
ALTER TABLE escalation_steps ADD COLUMN methods text[] NOT NULL DEFAULT '{}', ADD COLUMN alerter_ids uuid[] NOT NULL DEFAULT '{}';
ALTER TABLE incident_settings ADD COLUMN push_confirm_seconds integer NOT NULL DEFAULT 60 CHECK(push_confirm_seconds BETWEEN 0 AND 900),
 ADD COLUMN hold_low_urgency boolean NOT NULL DEFAULT false,
 ADD COLUMN office_start text NOT NULL DEFAULT '08:00', ADD COLUMN office_end text NOT NULL DEFAULT '20:00',
 ADD COLUMN office_timezone text NOT NULL DEFAULT 'UTC', ADD COLUMN office_weekends boolean NOT NULL DEFAULT true;
ALTER TABLE oncall_schedules ADD COLUMN on_call_user uuid, ADD COLUMN on_call_since timestamptz;
CREATE TABLE oncall_unavailable(id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 starts timestamptz NOT NULL, ends timestamptz NOT NULL, reason text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(), CHECK(ends>starts));
CREATE INDEX oncall_unavailable_user ON oncall_unavailable(user_id, ends);
CREATE TABLE oncall_swaps(id uuid PRIMARY KEY, schedule_id uuid NOT NULL REFERENCES oncall_schedules(id) ON DELETE CASCADE,
 from_user uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE, to_user uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 starts timestamptz NOT NULL, ends timestamptz NOT NULL, return_starts timestamptz, return_ends timestamptz,
 note text NOT NULL DEFAULT '', state text NOT NULL DEFAULT 'requested' CHECK(state IN ('requested','accepted','declined','cancelled')),
 created_at timestamptz NOT NULL DEFAULT now(), decided_at timestamptz, CHECK(ends>starts), CHECK((return_starts IS NULL)=(return_ends IS NULL)));
CREATE INDEX oncall_swaps_schedule ON oncall_swaps(schedule_id, created_at DESC);
CREATE TABLE oncall_notes(id uuid PRIMARY KEY, schedule_id uuid NOT NULL REFERENCES oncall_schedules(id) ON DELETE CASCADE,
 body text NOT NULL CHECK(length(body) BETWEEN 1 AND 4000), created_by uuid REFERENCES users(id) ON DELETE SET NULL,
 created_by_name text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX oncall_notes_schedule ON oncall_notes(schedule_id, created_at DESC);`,
	// The usage alerts have a type each for CPU, memory and disk; rules and
	// runbooks about them together are about all three.
	alerts.SplitUsageTypes("incident_rules", "conditions", "") + `UPDATE asset_runbooks SET alert_types=array_remove(alert_types,'server_usage')||ARRAY['server_usage_cpu','server_usage_memory','server_usage_disk'] WHERE 'server_usage'=ANY(alert_types);`,
	// The workspace an incident was declared in, when not Incidents.
	`ALTER TABLE incidents ADD COLUMN made_in text NOT NULL DEFAULT '';`,
}

// tenantKeys make names, open incidents and settings unique in each tenant
// rather than on the instance. They run once the tables have tenant_id.
const tenantKeys = `ALTER TABLE incident_settings DROP CONSTRAINT IF EXISTS incident_settings_pkey, DROP CONSTRAINT IF EXISTS incident_settings_id_check;
CREATE UNIQUE INDEX IF NOT EXISTS incident_settings_tenant ON incident_settings(tenant_id);
ALTER TABLE incident_rules DROP CONSTRAINT IF EXISTS incident_rules_name_key;
CREATE UNIQUE INDEX IF NOT EXISTS incident_rules_tenant_name ON incident_rules(tenant_id,name);
ALTER TABLE oncall_schedules DROP CONSTRAINT IF EXISTS oncall_schedules_name_key;
CREATE UNIQUE INDEX IF NOT EXISTS oncall_schedules_tenant_name ON oncall_schedules(tenant_id,name);
ALTER TABLE escalation_policies DROP CONSTRAINT IF EXISTS escalation_policies_name_key;
CREATE UNIQUE INDEX IF NOT EXISTS escalation_policies_tenant_name ON escalation_policies(tenant_id,name);
ALTER TABLE incident_integrations DROP CONSTRAINT IF EXISTS incident_integrations_name_key;
CREATE UNIQUE INDEX IF NOT EXISTS incident_integrations_tenant_name ON incident_integrations(tenant_id,name);
DROP INDEX IF EXISTS incidents_open_key;
CREATE UNIQUE INDEX IF NOT EXISTS incidents_tenant_open_key ON incidents(tenant_id,dedup_key) WHERE state<>'resolved' AND dedup_key<>'';
DROP INDEX IF EXISTS incident_paging_providers_one;
CREATE UNIQUE INDEX IF NOT EXISTS incident_paging_providers_tenant_one ON incident_paging_providers(tenant_id, scope, coalesce(scope_id,'00000000-0000-0000-0000-000000000000'), channel) WHERE enabled;`
