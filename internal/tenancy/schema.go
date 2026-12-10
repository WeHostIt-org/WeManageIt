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
	return nil
}
