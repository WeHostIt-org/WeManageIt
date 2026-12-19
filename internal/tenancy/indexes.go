package tenancy

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// tenantIndex is an index on a tenant-owned table that a quota trigger or
// the meter counts by tenant (TN4 review, phase TN5). Without it every
// limited row counts its tenant's rows with a full scan of the table.
type tenantIndex struct {
	Name, Table, Def string
}

// TenantIndexes are created online (CREATE INDEX CONCURRENTLY) at each
// start when missing, so no table is locked against writes while they are
// built. The Flow run index is partial: only Flow runs are counted. Other
// large tables' indexes that must not block writes are built here too.
var TenantIndexes = []tenantIndex{
	{"environments_tenant", "environments", "(tenant_id)"},
	{"stacks_tenant", "stacks", "(tenant_id)"},
	{"flows_tenant", "flows", "(tenant_id)"},
	{"auth_api_keys_tenant", "auth_api_keys", "(tenant_id,expires_at)"},
	{"jobs_tenant_flow_runs", "jobs", "(tenant_id,created_at) WHERE kind='flow.run'"},
	// The Work issue list newest first and by creation (WMI-1898): built
	// online, since work_issues can be large when they are added.
	{"work_issues_recent", "work_issues", "(tenant_id,updated_at DESC) WHERE deleted_at IS NULL"},
	{"work_issues_created", "work_issues", "(tenant_id,project_id,created_at DESC) WHERE deleted_at IS NULL"},
}

// ensureIndexes creates the tenant indexes that are missing, and rebuilds
// one an interrupted build left invalid. Each build waits at most 3
// seconds for a lock; one that cannot start is skipped, logged, and tried
// again on the next start. It returns the indexes it built.
func ensureIndexes(ctx context.Context, db *pgxpool.Pool) []string {
	conn, err := db.Acquire(ctx)
	if err != nil {
		return nil
	}
	defer conn.Release()
	// A connection of its own: CONCURRENTLY cannot run in a transaction,
	// and the timeouts must not leak to other work.
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `RESET lock_timeout`)
		_, _ = conn.Exec(context.WithoutCancel(ctx), `RESET statement_timeout`)
	}()
	if _, err := conn.Exec(ctx, `SET lock_timeout='3s'`); err != nil {
		return nil
	}
	if _, err := conn.Exec(ctx, `SET statement_timeout='15min'`); err != nil {
		return nil
	}
	var built []string
	for _, ix := range TenantIndexes {
		var tableExists, hasTenant bool
		var valid *bool
		err := conn.QueryRow(ctx, `SELECT to_regclass(quote_ident($1)) IS NOT NULL,
 EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid=to_regclass(quote_ident($1)) AND attname='tenant_id' AND NOT attisdropped),
 (SELECT i.indisvalid FROM pg_index i WHERE i.indexrelid=to_regclass(quote_ident($2)))`, ix.Table, ix.Name).Scan(&tableExists, &hasTenant, &valid)
		if err != nil || !tableExists || !hasTenant || (valid != nil && *valid) {
			continue
		}
		if valid != nil {
			if _, err := conn.Exec(ctx, `DROP INDEX CONCURRENTLY IF EXISTS `+pgx.Identifier{ix.Name}.Sanitize()); err != nil {
				slog.WarnContext(ctx, "Tenancy: an index was not rebuilt; Core tries again on its next start", "index", ix.Name, "error", err)
				continue
			}
		}
		if _, err := conn.Exec(ctx, `CREATE INDEX CONCURRENTLY IF NOT EXISTS `+pgx.Identifier{ix.Name}.Sanitize()+` ON `+pgx.Identifier{ix.Table}.Sanitize()+` `+ix.Def); err != nil {
			slog.WarnContext(ctx, "Tenancy: an index was not built; Core tries again on its next start", "index", ix.Name, "error", err)
			continue
		}
		built = append(built, ix.Name)
	}
	return built
}
