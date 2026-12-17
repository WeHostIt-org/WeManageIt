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

// tables are Recovery's tables, each tenant-owned (tenancy.Registry).
var tables = []string{"recovery_settings", "recovery_objectives", "recovery_facts", "recovery_plans", "recovery_plan_versions"}

// migrations are applied in order; the index is the version minus one.
var migrations = []string{schemaV1, schemaV2}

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
