// Package tenancy is the foundation of multi-tenancy (docs/TENANCY.md):
// the tenants and their members, the classification of every table, the
// tenant_id column and row-level security policies on tenant-owned
// tables, the database role the application will run as once policies are
// enforced, and the middleware that gives every request its tenant.
//
// Phase TN1 changes nothing anyone can see: the install is the platform
// tenant (ID 1), which owns every row; policies are in audit mode, so they
// never hide a row from Core; and the tenancy capability is off.
package tenancy

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// schemaV1 creates the tenants, their members, the record of adopted
// tables and the capability switch, with the platform tenant.
//
// tenants.id is a bigserial rather than an identity column: database
// snapshots (internal/backup) carry sequences but refuse identity columns.
// parent_tenant_id is for resellers; TN1 to TN6 keep the hierarchy at one
// level (the platform and its tenants), so it stays empty.
const schemaV1 = `
CREATE TABLE tenants(
 id bigserial PRIMARY KEY,
 slug text NOT NULL UNIQUE CHECK(slug ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$'),
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 200),
 status text NOT NULL DEFAULT 'active' CHECK(status IN ('active','suspended','pending','archived')),
 parent_tenant_id bigint REFERENCES tenants(id) ON DELETE RESTRICT CHECK(parent_tenant_id IS NULL OR parent_tenant_id<>id),
 external_ref text NOT NULL DEFAULT '',
 owner_contact text NOT NULL DEFAULT '',
 data_region text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX tenants_parent ON tenants(parent_tenant_id) WHERE parent_tenant_id IS NOT NULL;
INSERT INTO tenants(id,slug,name) VALUES(1,'platform','Platform');
SELECT setval(pg_get_serial_sequence('tenants','id'),1);
CREATE TABLE tenant_members(
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 role text NOT NULL DEFAULT 'viewer' CHECK(role IN ('owner','admin','operator','billing','viewer')),
 added_by text NOT NULL DEFAULT '',
 added_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(tenant_id,user_id));
CREATE INDEX tenant_members_user ON tenant_members(user_id);
CREATE TABLE tenancy_tables(
 name text PRIMARY KEY,
 class text NOT NULL CHECK(class IN ('tenant','shared')),
 mode text NOT NULL DEFAULT 'audit' CHECK(mode IN ('off','audit','enforce')),
 adopted_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE tenancy_settings(
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 enabled boolean NOT NULL DEFAULT false,
 app_role text NOT NULL DEFAULT '',
 app_role_ready boolean NOT NULL DEFAULT false,
 app_role_problem text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1);
INSERT INTO tenancy_settings(singleton) VALUES(true);
INSERT INTO module_migrations VALUES('tenancy',1);`

// migrate applies the tenancy module's versioned migrations.
func migrate(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.tenancy.schema'))`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`); err != nil {
		return err
	}
	var applied bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='tenancy' AND version=1)`).Scan(&applied); err != nil {
		return err
	}
	if !applied {
		if _, err := tx.Exec(ctx, schemaV1); err != nil {
			return err
		}
	}
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='tenancy' AND version=2)`).Scan(&applied); err != nil {
		return err
	}
	if !applied {
		if _, err := tx.Exec(ctx, schemaV2); err != nil {
			return err
		}
	}
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='tenancy' AND version=3)`).Scan(&applied); err != nil {
		return err
	}
	if !applied {
		if _, err := tx.Exec(ctx, schemaV3); err != nil {
			return err
		}
	}
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='tenancy' AND version=4)`).Scan(&applied); err != nil {
		return err
	}
	if !applied {
		if _, err := tx.Exec(ctx, schemaV4); err != nil {
			return err
		}
	}
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='tenancy' AND version=5)`).Scan(&applied); err != nil {
		return err
	}
	if !applied {
		if _, err := tx.Exec(ctx, schemaV5); err != nil {
			return err
		}
	}
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='tenancy' AND version=6)`).Scan(&applied); err != nil {
		return err
	}
	if !applied {
		if _, err := tx.Exec(ctx, schemaV6); err != nil {
			return err
		}
	}
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='tenancy' AND version=7)`).Scan(&applied); err != nil {
		return err
	}
	if !applied {
		if _, err := tx.Exec(ctx, schemaV7); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, billingColumns); err != nil {
		return err
	}
	// Outbound billing webhooks (stage 8, webhooks.go).
	if _, err := tx.Exec(ctx, webhookColumns); err != nil {
		return err
	}
	// The cancelled billing status (stage 8), when the CHECKs lack it.
	var cancelled bool
	if err := tx.QueryRow(ctx, billingCancelled).Scan(&cancelled); err != nil {
		return err
	}
	if !cancelled {
		if _, err := tx.Exec(ctx, billingStatuses); err != nil {
			return err
		}
	}
	// Sessions issued on a tenant's domain (TN6, domains.go), added after
	// TN6's first build: made when missing, so a database already at version
	// 6 gets it too.
	if _, err := tx.Exec(ctx, domainSessionsTable); err != nil {
		return err
	}
	// Stage 6 of the checklist work: the policy's password and API key
	// rules (passwords.go) and approved support access (support.go).
	for _, sql := range []string{policyColumns, supportColumns, limitTables, identityTables, roleTables, telemetryTables, mailTables, resellerTables, portabilityTables} {
		if _, err := tx.Exec(ctx, sql); err != nil {
			return err
		}
	}
	// Re-checks and approvals of tenant domains (stage 8, domaincheck.go).
	if _, err := tx.Exec(ctx, domainCheckColumns); err != nil {
		return err
	}
	// Shares of shared servers (stage 8, shares.go).
	if _, err := tx.Exec(ctx, sharesTable); err != nil {
		return err
	}
	// Tenants' own secrets (secrets.go).
	if _, err := tx.Exec(ctx, secretsTables); err != nil {
		return err
	}
	// Members' own Quick Access in each tenant (search.go).
	if _, err := tx.Exec(ctx, quickTable); err != nil {
		return err
	}
	// The quota limit lookup the triggers and the gate call (quota.go),
	// replaced on every start so it follows the code.
	var schema string
	if err := tx.QueryRow(ctx, `SELECT current_schema()`).Scan(&schema); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, limitFunction(schema))
	return err
}

// schemaV2 is phase TN2: tenant lifecycle and identity. Tenants record who
// changed their status and why, and an archived tenant's retention date;
// members are removed by marking them, never by deleting the row, so a
// person removed from their only tenant never falls back to platform
// access (see access.go); invitations, the tenant a browser session acts
// in, each tenant's security policy and support access get tables of
// their own. Every table here names its tenant explicitly and is
// platform-global in the registry: only the tenancy module writes them.
const schemaV2 = `
ALTER TABLE tenants ADD COLUMN status_reason text NOT NULL DEFAULT '' CHECK(length(status_reason)<=500),
 ADD COLUMN status_changed_at timestamptz,
 ADD COLUMN status_changed_by text NOT NULL DEFAULT '',
 ADD COLUMN archived_at timestamptz,
 ADD COLUMN retain_until timestamptz,
 ADD COLUMN created_by text NOT NULL DEFAULT '';
ALTER TABLE tenant_members ADD COLUMN removed_at timestamptz,
 ADD COLUMN removed_by text NOT NULL DEFAULT '',
 ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();
CREATE INDEX tenant_members_active ON tenant_members(tenant_id) WHERE removed_at IS NULL;
CREATE TABLE tenant_invitations(
 id uuid PRIMARY KEY,
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
 digest text NOT NULL UNIQUE,
 role text NOT NULL CHECK(role IN ('owner','admin','operator','billing','viewer')),
 note text NOT NULL DEFAULT '' CHECK(length(note)<=200),
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 expires_at timestamptz NOT NULL,
 accepted_at timestamptz,
 accepted_by uuid REFERENCES users(id) ON DELETE SET NULL,
 revoked_at timestamptz,
 revoked_by text NOT NULL DEFAULT '');
CREATE INDEX tenant_invitations_tenant ON tenant_invitations(tenant_id,created_at DESC);
-- The auth module gives sessions these (mappings.go); repeated here so the
-- tenancy package's own tests, which build only Core's base tables, work.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS id uuid NOT NULL DEFAULT gen_random_uuid();
CREATE UNIQUE INDEX IF NOT EXISTS sessions_id ON sessions(id);
CREATE TABLE tenant_sessions(
 session_id uuid PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
 chosen_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX tenant_sessions_tenant ON tenant_sessions(tenant_id);
CREATE TABLE tenant_policies(
 tenant_id bigint PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
 mfa_required boolean NOT NULL DEFAULT false,
 session_hours integer NOT NULL DEFAULT 0 CHECK(session_hours BETWEEN 0 AND 720),
 ip_allow cidr[] NOT NULL DEFAULT '{}' CHECK(cardinality(ip_allow)<=50),
 version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '');
CREATE TABLE tenant_support_access(
 id uuid PRIMARY KEY,
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT,
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 role text NOT NULL CHECK(role IN ('admin','viewer')),
 reason text NOT NULL CHECK(length(reason) BETWEEN 5 AND 500),
 started_at timestamptz NOT NULL DEFAULT now(),
 expires_at timestamptz NOT NULL,
 ended_at timestamptz,
 ended_by text NOT NULL DEFAULT '');
CREATE INDEX tenant_support_open ON tenant_support_access(user_id) WHERE ended_at IS NULL;
CREATE INDEX tenant_support_tenant ON tenant_support_access(tenant_id,started_at DESC);
INSERT INTO module_migrations VALUES('tenancy',2);`
