package notify

import "wemanageit/internal/modules/alerts"

// schema (version 1) creates every table of the Notifications workspace at
// once, so the pieces built on it (sources, routes, templates, subscribers)
// can be built in parallel without competing for migration versions. Only
// events and event types are used by the engine foundation; the others stay
// empty until their features arrive. Secret columns (secret,
// secret_previous, poll_secret) hold values sealed for their source and are
// never returned by the API. Nothing here is deleted by the app: retired
// sources, routes, templates, audiences and external subscribers go to Trash
// (deleted_at) and can be restored.
const schema = `CREATE TABLE notify_sources(id uuid PRIMARY KEY,workspace_id uuid,slug text NOT NULL UNIQUE CHECK(slug ~ '^[a-z0-9][a-z0-9-]{1,62}$'),
 name text NOT NULL,description text NOT NULL DEFAULT '',kind text NOT NULL,mode text NOT NULL CHECK(mode IN ('webhook','poll','internal')),
 enabled boolean NOT NULL DEFAULT true,verification jsonb NOT NULL DEFAULT '{}',secret bytea,secret_previous bytea,secret_previous_until timestamptz,
 poll jsonb NOT NULL DEFAULT '{}',poll_secret bytea,poll_state jsonb NOT NULL DEFAULT '{}',mapping jsonb NOT NULL DEFAULT '{}',
 allow_cidrs cidr[] NOT NULL DEFAULT '{}',rate_per_min integer NOT NULL DEFAULT 60 CHECK(rate_per_min BETWEEN 1 AND 6000),
 last_event_at timestamptz,last_error text NOT NULL DEFAULT '',rejected_count bigint NOT NULL DEFAULT 0,version integer NOT NULL DEFAULT 1,
 created_by uuid,created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now(),deleted_at timestamptz);
CREATE TABLE notify_source_samples(id bigserial PRIMARY KEY,source_id uuid NOT NULL REFERENCES notify_sources(id) ON DELETE CASCADE,
 received_at timestamptz NOT NULL DEFAULT now(),headers jsonb NOT NULL DEFAULT '{}',body jsonb NOT NULL DEFAULT '{}');
CREATE INDEX notify_source_samples_source ON notify_source_samples(source_id,received_at DESC);
CREATE TABLE notify_source_rejects(id bigserial PRIMARY KEY,source_id uuid NOT NULL REFERENCES notify_sources(id) ON DELETE CASCADE,
 at timestamptz NOT NULL DEFAULT now(),reason text NOT NULL,address inet);
CREATE INDEX notify_source_rejects_source ON notify_source_rejects(source_id,at DESC);
CREATE TABLE notify_seen(source_id uuid NOT NULL REFERENCES notify_sources(id) ON DELETE CASCADE,delivery_id text NOT NULL,
 seen_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(source_id,delivery_id));
CREATE TABLE notify_event_types(key text PRIMARY KEY CHECK(length(key) BETWEEN 1 AND 200),label text NOT NULL,description text NOT NULL DEFAULT '',
 source_id uuid REFERENCES notify_sources(id) ON DELETE SET NULL,origin text NOT NULL CHECK(origin IN ('core','source','plugin','learned')),
 default_severity text NOT NULL DEFAULT 'info' CHECK(default_severity IN ('info','warning','critical')),fields jsonb NOT NULL DEFAULT '[]',
 example jsonb NOT NULL DEFAULT '{}',confirmed boolean NOT NULL DEFAULT true,created_at timestamptz NOT NULL DEFAULT now(),archived_at timestamptz);
CREATE TABLE notify_events(id bigserial PRIMARY KEY,type text NOT NULL,source_id uuid NOT NULL REFERENCES notify_sources(id),
 alert_id bigint REFERENCES alerts(id) ON DELETE SET NULL,severity text NOT NULL CHECK(severity IN ('info','warning','critical')),
 action text NOT NULL CHECK(action IN ('open','update','resolve','event')),title text NOT NULL,body text NOT NULL DEFAULT '',link text NOT NULL DEFAULT '',
 subject jsonb NOT NULL DEFAULT '{}',fields jsonb NOT NULL DEFAULT '{}',dedup_key text NOT NULL DEFAULT '',received_at timestamptz NOT NULL DEFAULT now(),
 payload_sample_id bigint REFERENCES notify_source_samples(id) ON DELETE SET NULL);
CREATE INDEX notify_events_time ON notify_events(received_at DESC);
CREATE INDEX notify_events_type ON notify_events(type,received_at DESC);
CREATE INDEX notify_events_source ON notify_events(source_id,received_at DESC);
CREATE INDEX notify_events_dedup ON notify_events(dedup_key) WHERE dedup_key<>'';
CREATE TABLE notify_routes(id uuid PRIMARY KEY,workspace_id uuid,name text NOT NULL,description text NOT NULL DEFAULT '',enabled boolean NOT NULL DEFAULT true,
 priority integer NOT NULL DEFAULT 100,stop boolean NOT NULL DEFAULT false,match jsonb NOT NULL DEFAULT '{}',steps jsonb NOT NULL DEFAULT '[]',
 seeded boolean NOT NULL DEFAULT false,version integer NOT NULL DEFAULT 1,created_by uuid,created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),deleted_at timestamptz);
CREATE TABLE notify_runs(id bigserial PRIMARY KEY,event_id bigint NOT NULL REFERENCES notify_events(id) ON DELETE CASCADE,
 route_id uuid NOT NULL REFERENCES notify_routes(id),route_version integer NOT NULL,
 state text NOT NULL CHECK(state IN ('running','waiting','done','cancelled','failed')),step integer NOT NULL DEFAULT 0,resume_at timestamptz,
 trace jsonb NOT NULL DEFAULT '[]',acknowledged_at timestamptz,acknowledged_by uuid,created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX notify_runs_due ON notify_runs(resume_at) WHERE state='waiting';
CREATE INDEX notify_runs_event ON notify_runs(event_id);
CREATE TABLE notify_digests(id bigserial PRIMARY KEY,route_id uuid NOT NULL REFERENCES notify_routes(id),step_id text NOT NULL,group_key text NOT NULL,
 subscriber_id uuid,opened_at timestamptz NOT NULL DEFAULT now(),flush_at timestamptz NOT NULL,event_ids bigint[] NOT NULL DEFAULT '{}',flushed_at timestamptz);
CREATE UNIQUE INDEX notify_digests_open ON notify_digests(route_id,step_id,group_key,coalesce(subscriber_id,'00000000-0000-0000-0000-000000000000')) WHERE flushed_at IS NULL;
CREATE INDEX notify_digests_due ON notify_digests(flush_at) WHERE flushed_at IS NULL;
CREATE TABLE notify_templates(id uuid PRIMARY KEY,event_type text NOT NULL,
 format text NOT NULL CHECK(format IN ('text','markdown','html','discord','slack','webhook','inbox')),subject text NOT NULL DEFAULT '',body text NOT NULL,
 version integer NOT NULL DEFAULT 1,updated_by uuid,updated_at timestamptz NOT NULL DEFAULT now(),deleted_at timestamptz);
CREATE UNIQUE INDEX notify_templates_one ON notify_templates(event_type,format) WHERE deleted_at IS NULL;
CREATE TABLE notify_subscribers(id uuid PRIMARY KEY,kind text NOT NULL CHECK(kind IN ('user','external')),
 user_id uuid UNIQUE REFERENCES users(id) ON DELETE CASCADE,name text NOT NULL DEFAULT '',reference text NOT NULL DEFAULT '',locale text NOT NULL DEFAULT '',
 timezone text NOT NULL DEFAULT '',created_by uuid,created_at timestamptz NOT NULL DEFAULT now(),deleted_at timestamptz,
 CHECK((kind='user')=(user_id IS NOT NULL)));
CREATE TABLE notify_audiences(id uuid PRIMARY KEY,name text NOT NULL,kind text NOT NULL CHECK(kind IN ('list','group','oncall','resource')),
 ref jsonb NOT NULL DEFAULT '{}',workspace_id uuid,created_by uuid,created_at timestamptz NOT NULL DEFAULT now(),deleted_at timestamptz);
CREATE TABLE notify_audience_members(audience_id uuid NOT NULL REFERENCES notify_audiences(id) ON DELETE CASCADE,
 subscriber_id uuid NOT NULL REFERENCES notify_subscribers(id) ON DELETE CASCADE,PRIMARY KEY(audience_id,subscriber_id));
CREATE TABLE notify_preferences(subscriber_id uuid NOT NULL REFERENCES notify_subscribers(id) ON DELETE CASCADE,event_type text NOT NULL,
 min_level text CHECK(min_level IN ('info','warning','critical')),formats text[],digest text CHECK(digest IN ('off','15m','1h','daily')),
 updated_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(subscriber_id,event_type));
CREATE TABLE notify_quiet_hours(subscriber_id uuid PRIMARY KEY REFERENCES notify_subscribers(id) ON DELETE CASCADE,timezone text NOT NULL DEFAULT 'UTC',
 days integer[] NOT NULL DEFAULT '{0,1,2,3,4,5,6}',start_min integer CHECK(start_min BETWEEN 0 AND 1439),end_min integer CHECK(end_min BETWEEN 0 AND 1439),
 muted_until timestamptz);
CREATE TABLE notify_unsubscribes(subscriber_id uuid NOT NULL REFERENCES notify_subscribers(id) ON DELETE CASCADE,contact_method_id uuid NOT NULL,
 event_type text NOT NULL DEFAULT '*',at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(subscriber_id,contact_method_id,event_type));
INSERT INTO notify_sources(id,slug,name,description,kind,mode) VALUES('` + InternalSource + `','wemanageit','WeManageIt',
 'Alerts and events from WeManageIt itself.','internal','internal');
INSERT INTO module_migrations VALUES('notify',1);`

// schemaSplitUsage (version 8) follows the usage alerts' split into CPU,
// memory and disk: routes, preferences and templates about them together
// become about all three, and recorded events get their own type.
var schemaSplitUsage = alerts.SplitUsageTypes("notify_routes", "match", "alert.") + `INSERT INTO notify_preferences(subscriber_id,event_type,min_level,formats,digest,updated_at)
 SELECT p.subscriber_id,t,p.min_level,p.formats,p.digest,p.updated_at FROM notify_preferences p,unnest(ARRAY['alert.server_usage_cpu','alert.server_usage_memory','alert.server_usage_disk']) t
 WHERE p.event_type='alert.server_usage' ON CONFLICT DO NOTHING;
DELETE FROM notify_preferences WHERE event_type='alert.server_usage';
INSERT INTO notify_templates(id,event_type,format,subject,body,version,updated_by,updated_at,deleted_at,origin)
 SELECT gen_random_uuid(),t,p.format,p.subject,p.body,p.version,p.updated_by,p.updated_at,p.deleted_at,p.origin FROM notify_templates p,unnest(ARRAY['alert.server_usage_memory','alert.server_usage_disk']) t
 WHERE p.event_type='alert.server_usage' ON CONFLICT DO NOTHING;
UPDATE notify_templates SET event_type='alert.server_usage_cpu' WHERE event_type='alert.server_usage';
UPDATE notify_events SET type='alert.server_usage_'||substring(dedup_key from '[^:]+$') WHERE type='alert.server_usage' AND dedup_key ~ ':(cpu|memory|disk)$';
DELETE FROM notify_event_types WHERE key='alert.server_usage';
INSERT INTO module_migrations VALUES('notify',8);`

// schemaRouting (version 2) marks which events routes have seen. Events
// recorded before routes existed count as routed, so turning routing on
// sends nothing about the past.
const schemaRouting = `ALTER TABLE notify_events ADD COLUMN routed_at timestamptz;
UPDATE notify_events SET routed_at=received_at;
CREATE INDEX notify_events_unrouted ON notify_events(id) WHERE routed_at IS NULL;
CREATE INDEX notify_runs_route ON notify_runs(route_id,created_at DESC);
INSERT INTO module_migrations VALUES('notify',2);`

// schemaAudiences (version 3) completes subscribers and audiences for
// editing, and adds the deliveries a subscriber's digest or quiet hours
// hold back (released by the worker; never deleted, so the trace stays
// complete).
const schemaAudiences = `ALTER TABLE notify_subscribers ADD COLUMN version integer NOT NULL DEFAULT 1,ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE notify_audiences ADD COLUMN description text NOT NULL DEFAULT '',ADD COLUMN version integer NOT NULL DEFAULT 1,
 ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();
CREATE TABLE notify_held(id bigserial PRIMARY KEY,subscriber_id uuid NOT NULL REFERENCES notify_subscribers(id) ON DELETE CASCADE,
 contact_method_id uuid NOT NULL,event_id bigint NOT NULL,run_id bigint NOT NULL,step_id text NOT NULL,
 reason text NOT NULL CHECK(reason IN ('digest','quiet')),release_at timestamptz NOT NULL,notification jsonb NOT NULL,
 target_name text NOT NULL DEFAULT '',target_kind text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),released_at timestamptz);
CREATE INDEX notify_held_due ON notify_held(release_at) WHERE released_at IS NULL;
CREATE INDEX notify_held_open ON notify_held(subscriber_id,contact_method_id) WHERE released_at IS NULL;
INSERT INTO module_migrations VALUES('notify',3);`
