package platform

import (
	"context"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform/tenant"
)

// RowQuerier is a pool, connection or transaction.
type RowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// TenantArchived reports whether tenant t is archived (stage 8,
// docs/TENANTS.md "Archive"): its work does not run, whatever starts it.
// The platform is never archived and no query is made for it. A failed
// read counts as archived, so work errs toward not running.
func TenantArchived(ctx context.Context, q RowQuerier, t tenant.ID) bool {
	if !t.Valid() || t == tenant.Platform {
		return false
	}
	var archived bool
	if q.QueryRow(tenant.AsPlatform(ctx), tenant.ArchivedQuery, int64(t)).Scan(&archived) != nil {
		return true
	}
	return archived
}
