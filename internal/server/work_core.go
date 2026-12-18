package server

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/work"
	"wemanageit/internal/platform/tenant"
)

// workInbox puts Work's notices (assignments and mentions) in the
// person's notification inbox, in the tenant the change was made in, and
// tells their open pages. Work decides each recipient when it sends.
func workInbox(db *pgxpool.Pool) func(ctx context.Context, n work.Notice) error {
	return func(ctx context.Context, n work.Notice) error {
		return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO user_notifications(user_id,event_id,event,title,body,link,severity,context,tenant_id)
 SELECT u.id,0,'event',$2,$3,$4,'info','Work',$5 FROM users u WHERE u.id::text=$1 AND u.status='active'`,
				n.UserID, clip(n.Title, 500), clip(n.Body, 4000), n.Link, int64(tenant.Of(ctx))); err != nil {
				return err
			}
			return live.Publish(ctx, tx, "/notifications")
		})
	}
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
