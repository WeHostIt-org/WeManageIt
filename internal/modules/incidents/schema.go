package incidents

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
 ref text NOT NULL, event text NOT NULL CHECK(event IN ('open','escalate','resolve','fail','acknowledge')),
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
CREATE INDEX oncall_overrides_time ON oncall_overrides(schedule_id, starts, ends);`,
}
