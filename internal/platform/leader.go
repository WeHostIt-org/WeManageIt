package platform

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Several Cores can share one database for high availability: one is
// active and runs the execution dispatcher, the background loops and the
// agents' connections; the others are standbys that take over within
// seconds when the active Core stops or loses the database.

// Roles of a Core.
const (
	RoleActive  = "active"
	RoleStandby = "standby"
)

// LeaderLock is the advisory lock the active Core holds.
const LeaderLock = ":wmi.core.leader"

// Lead runs lead while this process holds the leader lock, on a
// connection of its own (see LockConn), and waits as a standby otherwise,
// trying again every retry; role learns each change of role. lead gets a
// context that ends when ctx ends or the lock's connection fails (the
// database restarted or failed over), and must return once it has
// stopped everything it started; then the lock is released and this Core
// becomes a standby again.
func Lead(ctx context.Context, db *pgxpool.Pool, retry time.Duration, role func(string), lead func(ctx context.Context)) {
	role(RoleStandby)
	for ctx.Err() == nil {
		conn, err := LockConn(ctx, db, LeaderLock, false)
		if err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Standby: could not reach the database to take over", "error", err)
		}
		if conn == nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(retry):
			}
			continue
		}
		slog.InfoContext(ctx, "This Core is now the active Core")
		role(RoleActive)
		lctx, cancel := context.WithCancel(ctx)
		watched := make(chan struct{})
		go func() {
			defer close(watched)
			t := time.NewTicker(5 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-lctx.Done():
					return
				case <-t.C:
				}
				pctx, pcancel := context.WithTimeout(lctx, 3*time.Second)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil && lctx.Err() == nil {
					slog.ErrorContext(lctx, "The active Core lost its database connection; stepping down", "error", err)
					cancel()
					return
				}
			}
		}()
		lead(lctx)
		cancel()
		<-watched
		c, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = conn.Close(c)
		ccancel()
		if ctx.Err() != nil {
			return
		}
		role(RoleStandby)
		slog.InfoContext(ctx, "This Core is a standby again")
	}
}
