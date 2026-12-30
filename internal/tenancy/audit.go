package tenancy

import (
	"context"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform/tenant"
)

// Finding is an adopted table with rows that would change visibility
// when its policies are enforced.
type Finding struct {
	Table string `json:"table"`
	Mode  Mode   `json:"mode"`
	// Foreign rows belong to a tenant other than the platform: in TN1,
	// where nothing creates another tenant, any is a leak or a bug.
	Foreign int64 `json:"foreign"`
	// Orphaned rows name a tenant that does not exist; enforcement would
	// hide them from everyone.
	Orphaned int64 `json:"orphaned"`
}

// Check counts, for every adopted table, the rows enforcement would
// treat differently from today. It reads every row, so it is for tests,
// support and the switch to enforcement, never for a request or Core's
// start. With the connection counters (tenant.Stats), it is how audit
// mode's would-be violations are counted.
func Check(ctx context.Context, q querier) ([]Finding, error) {
	modes, err := tableModes(ctx, q)
	if err != nil {
		return nil, err
	}
	st, err := states(ctx, q, nil)
	if err != nil {
		return nil, err
	}
	out := []Finding{}
	for _, name := range Adopted() {
		s, ok := st[name]
		if !ok || s.columnType != "bigint" {
			continue
		}
		f := Finding{Table: name, Mode: modeOf(modes, name)}
		t := pgx.Identifier{name}.Sanitize()
		if err := q.QueryRow(ctx, `SELECT count(*) FILTER (WHERE `+Column+`<>`+tenant.Platform.String()+`),
 count(*) FILTER (WHERE NOT EXISTS(SELECT 1 FROM tenants x WHERE x.id=t.`+Column+`)) FROM `+t+` t`).Scan(&f.Foreign, &f.Orphaned); err != nil {
			return nil, err
		}
		if f.Foreign > 0 || f.Orphaned > 0 {
			out = append(out, f)
		}
	}
	return out, nil
}

// RollbackSQL undoes TN1 in one transaction: it drops the policies and
// tenant_id of every adopted table (tenancy_tables lists exactly those, so
// aci_connections' own tenant_id is never touched), turns row-level
// security off again and drops the tenancy tables, with the quota
// triggers and functions (TN4), the branding, domain and onboarding tables
// (TN6), the billing tables (TN7), and the search index's tenant column (TN5;
// search adds it again on every start). docs/TENANCY.md quotes
// it; TestTenancyUpgrade runs it. A table whose tenant_id is part of a
// key (a primary or unique key, a unique index, or a foreign key either
// way) keeps the column: its module created it with the table (Recovery,
// Docs and the like, made tenant-owned through Own), dropping it would
// take those keys with it and a later start would not put them back, and
// a foreign key from another table stops the drop altogether. An earlier
// Core never reads such tables. A Core of this version or later adopts
// the tables again when it next starts; an earlier Core never reads them.
// The application role is left in place: it is cluster-wide and harmless
// (DROP OWNED BY wemanageit_app; DROP ROLE wemanageit_app; removes it).
const RollbackSQL = `DO $$
DECLARE t record; p record;
BEGIN
 FOR p IN SELECT g.tgname, c.relname FROM pg_trigger g JOIN pg_class c ON c.oid=g.tgrelid WHERE c.relnamespace=current_schema()::regnamespace AND g.tgname LIKE 'wmi\_quota\_%' LOOP
  EXECUTE format('DROP TRIGGER %I ON %I', p.tgname, p.relname);
 END LOOP;
 FOR p IN SELECT o.oid::regprocedure AS f FROM pg_proc o WHERE o.pronamespace=current_schema()::regnamespace AND o.proname LIKE 'wmi\_quota\_%' LOOP
  EXECUTE format('DROP FUNCTION %s', p.f);
 END LOOP;
 FOR t IN SELECT unnest(ARRAY['flows','schedules','http_routes']) AS name LOOP
  EXECUTE format('ALTER TABLE IF EXISTS %I DROP COLUMN IF EXISTS platform_workspace', t.name);
 END LOOP;
 FOR t IN SELECT name FROM tenancy_tables LOOP
  IF to_regclass(quote_ident(t.name)) IS NULL THEN CONTINUE; END IF;
  FOR p IN SELECT polname FROM pg_policy WHERE polrelid=to_regclass(quote_ident(t.name)) AND polname LIKE 'tenant\_%' LOOP
   EXECUTE format('DROP POLICY %I ON %I', p.polname, t.name);
  END LOOP;
  EXECUTE format('ALTER TABLE %I NO FORCE ROW LEVEL SECURITY, DISABLE ROW LEVEL SECURITY', t.name);
  IF NOT EXISTS(SELECT 1 FROM pg_attribute a WHERE a.attrelid=to_regclass(quote_ident(t.name)) AND a.attname='tenant_id' AND NOT a.attisdropped
   AND (EXISTS(SELECT 1 FROM pg_index i WHERE i.indrelid=a.attrelid AND i.indisunique AND a.attnum=ANY(i.indkey::int2[]))
    OR EXISTS(SELECT 1 FROM pg_constraint c WHERE c.contype IN ('p','u','f','x') AND ((c.conrelid=a.attrelid AND a.attnum=ANY(c.conkey)) OR (c.confrelid=a.attrelid AND a.attnum=ANY(c.confkey)))))) THEN
   EXECUTE format('ALTER TABLE %I DROP COLUMN IF EXISTS tenant_id', t.name);
  END IF;
 END LOOP;
END $$;
DROP VIEW IF EXISTS tenant_reseller_managers;
DROP TABLE IF EXISTS tenant_export_parts, tenant_exports, tenant_erasures, tenant_health, tenant_resellers, tenant_quick_access, tenant_data_keys, tenant_secret_requests, tenant_secret_settings, tenant_secrets;
DROP TABLE IF EXISTS tenant_billing_events, tenant_billing_signals, tenant_billing_links, tenant_billing_settings;
DROP TABLE IF EXISTS tenant_domain_sessions, tenant_mail, tenant_branding, tenant_domains, tenant_onboarding;
DROP TABLE IF EXISTS tenant_node_shares, tenant_nodes, tenant_quota_states, tenant_usage_daily, tenant_quotas, tenant_plans;
DROP TABLE IF EXISTS tenant_telemetry_usage, tenant_telemetry, tenant_group_members, tenant_groups, tenant_roles, tenant_saml_assertions, tenant_identities, tenant_group_mappings, tenant_email_domains, tenant_identity_providers, tenant_password_checks, tenant_sessions, tenant_invitations, tenant_policies, tenant_support_access, tenant_sections;
DROP TABLE tenancy_tables, tenancy_settings, tenant_members, tenants;
ALTER TABLE IF EXISTS search_docs DROP COLUMN IF EXISTS tenant_id;
ALTER TABLE IF EXISTS search_blind DROP COLUMN IF EXISTS tenant_id;
DELETE FROM module_migrations WHERE module='tenancy';`
