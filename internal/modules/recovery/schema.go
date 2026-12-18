package recovery

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/tenancy"
)

// tenantColumn is the tenant column every Recovery table starts with: the
// tenant of the work that writes a row (docs/TENANCY.md). It is part of
// every unique key, so two tenants never collide on a name or a service.
const tenantColumn = `tenant_id bigint NOT NULL DEFAULT COALESCE(NULLIF(current_setting('app.tenant_id',true),'')::bigint,1)`

// schemaV1 is phase RO1: objectives and coverage. Settings say what is in
// scope and how strict the judgement is; objectives hold each service's
// RTO and RPO; facts are the last collection of what protects each
// service, which every page judges again against the current objectives.
const schemaV1 = `
CREATE TABLE recovery_settings(
 ` + tenantColumn + ` PRIMARY KEY,
 kinds text[] NOT NULL DEFAULT '{server,stack,database,proxmox-guest,k8s-namespace}',
 interval_minutes integer NOT NULL DEFAULT 30 CHECK(interval_minutes BETWEEN 5 AND 1440),
 test_days integer NOT NULL DEFAULT 90 CHECK(test_days BETWEEN 1 AND 3650),
 alert_rpo boolean NOT NULL DEFAULT true,
 alert_untested boolean NOT NULL DEFAULT true,
 location_sites jsonb NOT NULL DEFAULT '{}',
 version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE recovery_objectives(
 id uuid PRIMARY KEY,
 ` + tenantColumn + `,
 service_key text NOT NULL CHECK(length(service_key) BETWEEN 3 AND 300),
 rto_minutes integer CHECK(rto_minutes BETWEEN 1 AND 525600),
 rpo_minutes integer CHECK(rpo_minutes BETWEEN 1 AND 525600),
 site text NOT NULL DEFAULT '' CHECK(length(site)<=100),
 notes text NOT NULL DEFAULT '' CHECK(length(notes)<=2000),
 excluded boolean NOT NULL DEFAULT false,
 version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(tenant_id,service_key));
CREATE TABLE recovery_facts(
 ` + tenantColumn + ` PRIMARY KEY,
 collected_at timestamptz NOT NULL,
 took_ms integer NOT NULL DEFAULT 0,
 facts jsonb NOT NULL);
INSERT INTO module_migrations VALUES('recovery',1);`

// schemaV2 is phase RO2: recovery plans. A plan's draft and each published
// version hold the whole definition (stages, steps, variables and
// environments) as JSON, so a run (RO3) copies one version and is never
// changed by a later edit. Published versions are never changed or
// deleted; plans are archived and restored, never deleted. A plan waiting
// for an Approval keeps the definition it asked to publish. Names may
// repeat: a unique name would tell someone that a plan they may not see
// exists. The hashes, refs and counts are kept on every write, so a list
// reads no definitions: refs are the references of the draft, the waiting
// definition and the published one, which decide who may see the plan.
const schemaV2 = `
ALTER TABLE recovery_settings ADD COLUMN publish_approval boolean NOT NULL DEFAULT false,
 ADD COLUMN approval_groups text[] NOT NULL DEFAULT '{}',
 ADD COLUMN self_approval boolean NOT NULL DEFAULT false,
 ADD COLUMN max_plans integer NOT NULL DEFAULT 500 CHECK(max_plans BETWEEN 1 AND 10000);
CREATE TABLE recovery_plans(
 id uuid PRIMARY KEY,
 ` + tenantColumn + `,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 120),
 description text NOT NULL DEFAULT '' CHECK(length(description)<=2000),
 draft jsonb NOT NULL,
 published_version integer NOT NULL DEFAULT 0,
 pending_definition jsonb,
 pending_note text NOT NULL DEFAULT '',
 pending_by text NOT NULL DEFAULT '',
 pending_by_id text NOT NULL DEFAULT '',
 pending_approval uuid,
 pending_hash text NOT NULL DEFAULT '',
 draft_hash text NOT NULL DEFAULT '',
 draft_by_id text NOT NULL DEFAULT '',
 published_hash text NOT NULL DEFAULT '',
 refs text[] NOT NULL DEFAULT '{}',
 stages integer NOT NULL DEFAULT 0,
 steps integer NOT NULL DEFAULT 0,
 archived_at timestamptz,
 archived_by text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(tenant_id,id));
CREATE INDEX recovery_plans_name ON recovery_plans(tenant_id,lower(name));
CREATE TABLE recovery_plan_versions(
 ` + tenantColumn + `,
 plan_id uuid NOT NULL,
 version integer NOT NULL CHECK(version>0),
 definition jsonb NOT NULL,
 change_note text NOT NULL DEFAULT '' CHECK(length(change_note)<=1000),
 published_by text NOT NULL DEFAULT '',
 approved_by text NOT NULL DEFAULT '',
 published_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id,plan_id,version),
 FOREIGN KEY(tenant_id,plan_id) REFERENCES recovery_plans(tenant_id,id));
INSERT INTO module_migrations VALUES('recovery',2);`

// schemaV3 is phase RO3: running plans. A run copies the published version
// it runs (with its hash, checked on every pass) and the values of its
// environment, so archiving the plan or publishing a new version never
// changes it. Each step of a run has one row: the engine claims a step by
// raising its fence, and every write about that claim names the fence, so
// two Cores never both act on one step. A plan has at most one active run
// unless it allows more (exclusive false). Events are the run's
// append-only record: rows are added, never changed.
const schemaV3 = `
ALTER TABLE recovery_settings ADD COLUMN run_approval boolean NOT NULL DEFAULT false,
 ADD COLUMN max_active_runs integer NOT NULL DEFAULT 20 CHECK(max_active_runs BETWEEN 1 AND 200),
 ADD COLUMN notify_runs boolean NOT NULL DEFAULT true;
CREATE TABLE recovery_runs(
 id uuid PRIMARY KEY,
 ` + tenantColumn + `,
 plan_id uuid NOT NULL,
 plan_version integer NOT NULL,
 plan_name text NOT NULL,
 definition jsonb NOT NULL,
 definition_hash text NOT NULL,
 environment text NOT NULL DEFAULT '',
 vals jsonb NOT NULL DEFAULT '{}',
 refs text[] NOT NULL DEFAULT '{}',
 state text NOT NULL CHECK(state IN ('approval','running','paused','attention','succeeded','finished_skipped','cancelled','rolled_back','failed','rejected')),
 mode text NOT NULL DEFAULT 'forward' CHECK(mode IN ('forward','rollback')),
 exclusive boolean NOT NULL DEFAULT true,
 reason text NOT NULL CHECK(length(reason) BETWEEN 1 AND 1000),
 break_glass boolean NOT NULL DEFAULT false,
 approval_id uuid,
 started_by text NOT NULL,
 started_by_id text NOT NULL,
 started_role text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 started_at timestamptz,
 finished_at timestamptz,
 outcome text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(tenant_id,id),
 FOREIGN KEY(tenant_id,plan_id,plan_version) REFERENCES recovery_plan_versions(tenant_id,plan_id,version));
CREATE UNIQUE INDEX recovery_runs_one_active ON recovery_runs(tenant_id,plan_id) WHERE exclusive AND state IN ('approval','running','paused','attention');
CREATE INDEX recovery_runs_active ON recovery_runs(tenant_id,updated_at) WHERE state IN ('approval','running','paused','attention');
CREATE INDEX recovery_runs_list ON recovery_runs(tenant_id,created_at DESC,id);
CREATE TABLE recovery_run_steps(
 ` + tenantColumn + `,
 run_id uuid NOT NULL,
 step_id text NOT NULL,
 stage_index integer NOT NULL,
 step_index integer NOT NULL,
 type text NOT NULL,
 rollback boolean NOT NULL DEFAULT false,
 state text NOT NULL CHECK(state IN ('pending','starting','running','waiting','succeeded','failed','skipped','cancelled','decision')),
 attempt integer NOT NULL DEFAULT 0,
 not_before timestamptz,
 lease_owner text NOT NULL DEFAULT '',
 lease_until timestamptz,
 fence bigint NOT NULL DEFAULT 0,
 ref_kind text NOT NULL DEFAULT '',
 ref text NOT NULL DEFAULT '',
 link text NOT NULL DEFAULT '',
 started_at timestamptz,
 finished_at timestamptz,
 deadline timestamptz,
 message text NOT NULL DEFAULT '',
 done_by text NOT NULL DEFAULT '',
 skip_by text NOT NULL DEFAULT '' CHECK(skip_by IN ('','engine','condition','person')),
 snapshot text NOT NULL DEFAULT '',
 snapshot_label text NOT NULL DEFAULT '',
 loose_ref text NOT NULL DEFAULT '',
 evidence jsonb NOT NULL DEFAULT '[]',
 PRIMARY KEY(tenant_id,run_id,step_id),
 FOREIGN KEY(tenant_id,run_id) REFERENCES recovery_runs(tenant_id,id));
CREATE TABLE recovery_run_events(
 ` + tenantColumn + `,
 id bigint GENERATED ALWAYS AS IDENTITY,
 run_id uuid NOT NULL,
 at timestamptz NOT NULL DEFAULT now(),
 actor text NOT NULL DEFAULT '',
 actor_id text NOT NULL DEFAULT '',
 kind text NOT NULL,
 step_id text NOT NULL DEFAULT '',
 message text NOT NULL DEFAULT '' CHECK(length(message)<=4000),
 PRIMARY KEY(tenant_id,id),
 FOREIGN KEY(tenant_id,run_id) REFERENCES recovery_runs(tenant_id,id));
CREATE INDEX recovery_run_events_run ON recovery_run_events(tenant_id,run_id,id);
CREATE OR REPLACE FUNCTION recovery_run_events_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF current_setting('wmi.recovery_purge', true) = 'on' AND TG_OP = 'DELETE' THEN RETURN OLD; END IF;
 RAISE EXCEPTION 'recovery run events are append-only';
END $$;
CREATE TRIGGER recovery_run_events_append_only BEFORE UPDATE OR DELETE ON recovery_run_events FOR EACH ROW EXECUTE FUNCTION recovery_run_events_append_only();
CREATE TRIGGER recovery_run_events_no_truncate BEFORE TRUNCATE ON recovery_run_events FOR EACH STATEMENT EXECUTE FUNCTION recovery_run_events_append_only();
CREATE TABLE recovery_run_starts(
 ` + tenantColumn + `,
 run_id uuid NOT NULL,
 step_id text NOT NULL,
 attempt integer NOT NULL,
 phase text NOT NULL,
 ref text NOT NULL DEFAULT '',
 at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id,run_id,step_id,attempt,phase),
 FOREIGN KEY(tenant_id,run_id) REFERENCES recovery_runs(tenant_id,id));
ALTER TABLE recovery_plan_versions ADD COLUMN definition_hash text NOT NULL DEFAULT '',
 ADD COLUMN signature text NOT NULL DEFAULT '';
CREATE OR REPLACE FUNCTION recovery_plan_versions_fixed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF current_setting('wmi.recovery_purge', true) = 'on' AND TG_OP = 'DELETE' THEN RETURN OLD; END IF;
 IF TG_OP = 'UPDATE' AND OLD.definition_hash = '' AND NEW.definition IS NOT DISTINCT FROM OLD.definition
  AND NEW.version = OLD.version AND NEW.plan_id = OLD.plan_id AND NEW.tenant_id = OLD.tenant_id
  AND NEW.change_note IS NOT DISTINCT FROM OLD.change_note AND NEW.published_by IS NOT DISTINCT FROM OLD.published_by
  AND NEW.approved_by IS NOT DISTINCT FROM OLD.approved_by AND NEW.published_at IS NOT DISTINCT FROM OLD.published_at THEN
  RETURN NEW;
 END IF;
 RAISE EXCEPTION 'published recovery plan versions never change';
END $$;
CREATE TRIGGER recovery_plan_versions_fixed BEFORE UPDATE OR DELETE ON recovery_plan_versions FOR EACH ROW EXECUTE FUNCTION recovery_plan_versions_fixed();
CREATE TRIGGER recovery_plan_versions_no_truncate BEFORE TRUNCATE ON recovery_plan_versions FOR EACH STATEMENT EXECUTE FUNCTION recovery_plan_versions_fixed();
INSERT INTO module_migrations VALUES('recovery',3);`

// schemaV4 is phase RO4: drills. A drill is a run of kind drill against a
// drill target, a Server set apart for rehearsals; it records the target
// and its isolation, is cleaned up when it ends (leftovers are kept as
// text), and its measured times are kept per service with how they were
// measured. Schedules start drills as a named person.
const schemaV4 = `
ALTER TABLE recovery_settings ADD COLUMN drill_tag text NOT NULL DEFAULT 'recovery-drill' CHECK(length(drill_tag) BETWEEN 1 AND 100),
 ADD COLUMN max_drill_minutes integer NOT NULL DEFAULT 240 CHECK(max_drill_minutes BETWEEN 10 AND 2880),
 ADD COLUMN notify_drills boolean NOT NULL DEFAULT true;
CREATE TABLE recovery_drill_targets(
 id uuid PRIMARY KEY,
 ` + tenantColumn + `,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 100),
 server_id text NOT NULL,
 enabled boolean NOT NULL DEFAULT true,
 created_by text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now(),
 version integer NOT NULL DEFAULT 1,
 UNIQUE(tenant_id,id),
 UNIQUE(tenant_id,name));
CREATE TABLE recovery_drill_schedules(
 id uuid PRIMARY KEY,
 ` + tenantColumn + `,
 plan_id uuid NOT NULL,
 target_id uuid NOT NULL,
 environment text NOT NULL DEFAULT '',
 every_days integer NOT NULL CHECK(every_days BETWEEN 1 AND 366),
 next_at timestamptz NOT NULL,
 enabled boolean NOT NULL DEFAULT true,
 paused_reason text NOT NULL DEFAULT '',
 run_as text NOT NULL,
 run_as_id text NOT NULL,
 run_as_role text NOT NULL,
 last_run uuid,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now(),
 version integer NOT NULL DEFAULT 1,
 UNIQUE(tenant_id,id),
 FOREIGN KEY(tenant_id,target_id) REFERENCES recovery_drill_targets(tenant_id,id));
CREATE INDEX recovery_drill_schedules_due ON recovery_drill_schedules(tenant_id,next_at) WHERE enabled;
ALTER TABLE recovery_runs ADD COLUMN kind text NOT NULL DEFAULT 'live' CHECK(kind IN ('live','drill')),
 ADD COLUMN drill_target uuid,
 ADD COLUMN drill_server text NOT NULL DEFAULT '',
 ADD COLUMN schedule_id uuid,
 ADD COLUMN cleanup text NOT NULL DEFAULT '' CHECK(cleanup IN ('','pending','cleaned','leftovers')),
 ADD COLUMN leftovers jsonb NOT NULL DEFAULT '[]';
CREATE UNIQUE INDEX recovery_runs_one_drill ON recovery_runs(tenant_id,drill_target) WHERE kind='drill' AND state IN ('approval','running','paused','attention');
CREATE INDEX recovery_runs_cleanup ON recovery_runs(tenant_id,updated_at) WHERE cleanup='pending';
ALTER TABLE recovery_run_steps ADD COLUMN snapshot_at timestamptz,
 ADD COLUMN cleaned boolean NOT NULL DEFAULT false;
CREATE TABLE recovery_drill_results(
 ` + tenantColumn + `,
 run_id uuid NOT NULL,
 service text NOT NULL,
 name text NOT NULL DEFAULT '',
 counted boolean NOT NULL,
 why text NOT NULL DEFAULT '',
 rto_minutes integer NOT NULL DEFAULT 0,
 rto_seconds bigint,
 rpo_minutes integer NOT NULL DEFAULT 0,
 rpo_seconds bigint,
 method text NOT NULL,
 at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id,run_id,service),
 FOREIGN KEY(tenant_id,run_id) REFERENCES recovery_runs(tenant_id,id));
INSERT INTO module_migrations VALUES('recovery',4);`

// schemaV5 is RO5: cutover state per step (the records it changes, the
// values they held when the run started, when they were changed and put
// back) and the DNS servers that check a cutover from outside.
const schemaV5 = `ALTER TABLE recovery_run_steps ADD COLUMN cutover jsonb NOT NULL DEFAULT '{}';
ALTER TABLE recovery_settings ADD COLUMN cutover_resolvers jsonb NOT NULL DEFAULT '["1.1.1.1","8.8.8.8","9.9.9.9"]';
INSERT INTO module_migrations VALUES('recovery',5);`

// tables are Recovery's tables, each tenant-owned (tenancy.Registry).
var tables = []string{"recovery_settings", "recovery_objectives", "recovery_facts", "recovery_plans", "recovery_plan_versions",
	"recovery_runs", "recovery_run_steps", "recovery_run_events", "recovery_run_starts",
	"recovery_drill_targets", "recovery_drill_schedules", "recovery_drill_results"}

// migrations are applied in order; the index is the version minus one.
var migrations = []string{schemaV1, schemaV2, schemaV3, schemaV4, schemaV5}

// migrate applies Recovery's migrations under its advisory lock and gives
// each table its tenant policies (tenancy.Own).
func migrate(ctx context.Context, db *pgxpool.Pool) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.recovery.schema'))`); err != nil {
		return err
	}
	for i, sql := range migrations {
		var applied bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='recovery' AND version=$1)`, i+1).Scan(&applied); err != nil {
			return err
		}
		if !applied {
			if _, err := tx.Exec(ctx, sql); err != nil {
				return err
			}
		}
	}
	for _, t := range tables {
		if err := own(ctx, tx, t); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func own(ctx context.Context, tx pgx.Tx, table string) error { return tenancy.Own(ctx, tx, table) }
