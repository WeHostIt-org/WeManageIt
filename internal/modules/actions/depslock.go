package actions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"wemanageit/internal/platform"
)

// depsLockWait bounds how long an install waits for another install of the
// same cache on the same server before giving up.
var depsLockWait = 10 * time.Minute

// depsLockKey names the advisory lock of one dependency cache on one
// server. platform.LockConn prefixes it with current_schema(), so
// instances (and tests) in different schemas of one database never share it.
func depsLockKey(environmentID, key string) string {
	return "wmi.deps:" + environmentID + ":" + key
}

// lockDeps takes the install lock of a dependency cache on a dedicated
// connection, outside the pool, waiting at most depsLockWait. The returned
// function releases it by closing that connection.
func (m *Module) lockDeps(ctx context.Context, lockKey string) (func(), error) {
	wctx, cancel := context.WithTimeout(ctx, depsLockWait)
	defer cancel()
	conn, err := platform.LockConn(wctx, m.DB, lockKey, true)
	if err != nil {
		if errors.Is(wctx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			return nil, fmt.Errorf("Another install of these dependencies has run for over %s; try again later", depsLockWait)
		}
		return nil, err
	}
	if conn == nil {
		return nil, errors.New("Could not take the dependency install lock")
	}
	return func() { _ = conn.Close(context.Background()) }, nil
}
