package server

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/business"
	"wemanageit/internal/platform/tenant"
)

// staffAccounts are the accounts of people who work here: no customers,
// guests or service accounts, and nobody who only belongs to other tenants.
func staffAccounts(db *pgxpool.Pool) func(context.Context) ([]business.Account, error) {
	return func(ctx context.Context) ([]business.Account, error) {
		rows, err := db.Query(tenant.AsPlatform(ctx), `SELECT u.id::text,u.username,u.display_name,u.email FROM users u WHERE u.kind='person' AND u.status='active'
 AND NOT EXISTS(SELECT 1 FROM tenant_members t WHERE t.user_id=u.id AND t.tenant_id<>$1 AND t.removed_at IS NULL) ORDER BY lower(u.username) LIMIT 5000`, int64(tenant.Platform))
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowToStructByPos[business.Account])
	}
}
