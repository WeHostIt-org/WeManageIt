package readiness

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/tenancy"
)

// tenantColumn is the tenant column every table here starts with
// (docs/TENANCY.md).
const tenantColumn = `tenant_id bigint NOT NULL DEFAULT COALESCE(NULLIF(current_setting('app.tenant_id',true),'')::bigint,1)`

// schemaV1: settings, each service's last facts and daily scores,
// exemptions, custom checks with their last answers, and rules. Services
// are inventory assets; their IDs are kept without a foreign key, because
// the inventory has its own life cycle, and what a removed service left is
// cleaned up by the collection.
const schemaV1 = `
CREATE TABLE readiness_settings(
 ` + tenantColumn + ` PRIMARY KEY,
 spec jsonb NOT NULL,
 version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE readiness_services(
 ` + tenantColumn + `,
 service_id uuid NOT NULL,
 facts jsonb NOT NULL,
 collected_at timestamptz NOT NULL,
 PRIMARY KEY(tenant_id,service_id));
CREATE TABLE readiness_history(
 ` + tenantColumn + `,
 service_id uuid NOT NULL,
 day date NOT NULL,
 score smallint NOT NULL,
 rank smallint NOT NULL,
 level text NOT NULL DEFAULT '',
 failing text[] NOT NULL DEFAULT '{}',
 PRIMARY KEY(tenant_id,service_id,day));
CREATE INDEX readiness_history_day ON readiness_history(tenant_id,day);
CREATE TABLE readiness_exemptions(
 id uuid PRIMARY KEY,
 ` + tenantColumn + `,
 service_id uuid NOT NULL,
 check_key text NOT NULL CHECK(length(check_key) BETWEEN 1 AND 80),
 reason text NOT NULL CHECK(length(reason) BETWEEN 1 AND 1000),
 expires_at timestamptz NOT NULL,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 ended_at timestamptz,
 ended_by text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX readiness_exemptions_open ON readiness_exemptions(tenant_id,service_id,check_key) WHERE ended_at IS NULL;
CREATE TABLE readiness_checks(
 id uuid PRIMARY KEY,
 ` + tenantColumn + `,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 80),
 kind text NOT NULL CHECK(kind IN ('inventory','flow')),
 spec jsonb NOT NULL,
 weight smallint NOT NULL CHECK(weight BETWEEN 0 AND 100),
 enabled boolean NOT NULL DEFAULT true,
 run_as text NOT NULL DEFAULT '',
 run_id text NOT NULL DEFAULT '',
 run_at timestamptz,
 answers jsonb NOT NULL DEFAULT '{}',
 answered_at timestamptz,
 error text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX readiness_checks_name ON readiness_checks(tenant_id,lower(name));
CREATE TABLE readiness_rules(
 id uuid PRIMARY KEY,
 ` + tenantColumn + `,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 120),
 tiers smallint[] NOT NULL,
 level_id text NOT NULL,
 alert boolean NOT NULL DEFAULT false,
 block boolean NOT NULL DEFAULT false,
 enabled boolean NOT NULL DEFAULT true,
 version integer NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX readiness_rules_name ON readiness_rules(tenant_id,lower(name));
INSERT INTO module_migrations VALUES('readiness',1);`

var migrations = []string{schemaV1}

var tables = []string{"readiness_settings", "readiness_services", "readiness_history", "readiness_exemptions", "readiness_checks", "readiness_rules"}

func migrate(ctx context.Context, db *pgxpool.Pool) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.readiness.schema'))`); err != nil {
		return err
	}
	for i, sql := range migrations {
		var applied bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='readiness' AND version=$1)`, i+1).Scan(&applied); err != nil {
			return err
		}
		if !applied {
			if _, err := tx.Exec(ctx, sql); err != nil {
				return err
			}
		}
	}
	for _, t := range tables {
		if err := tenancy.Own(ctx, tx, t); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
