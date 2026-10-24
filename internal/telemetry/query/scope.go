// Package query is the observability query layer: it turns a person's
// access into a scope, runs queries against WeManageIt's own stores and
// external data sources, and serves Search's log provider
// (docs/design/observability-workspace.md §6).
package query

import (
	"context"
	"net/http"
	"sort"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/promql"
)

// ScopeFor builds the scope of the person making r. Logs need the logs
// specific permission on each server, as container logs do.
func ScopeFor(r *http.Request, db *pgxpool.Pool, logs bool) (promql.Scope, error) {
	level := "read"
	if logs {
		level = "read:logs"
	}
	reach := platform.Reaching(r, level)
	u := platform.CurrentUser(r)
	return ScopeOf(r.Context(), db, reach, u)
}

// ScopeOf builds a scope from a Reach and a user.
func ScopeOf(ctx context.Context, db *pgxpool.Pool, reach platform.Reach, u platform.User) (promql.Scope, error) {
	var sc promql.Scope
	if platform.Everything(reach) {
		sc.All, sc.Instance = true, true
	} else {
		rows, err := db.Query(ctx, `SELECT id::text FROM environments`)
		if err != nil {
			return sc, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return sc, err
			}
			if reach("server", id) {
				sc.Environments = append(sc.Environments, id)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return sc, err
		}
		sort.Strings(sc.Environments)
	}
	if u.Role == "admin" {
		return sc, nil
	}
	// Workspace-owned telemetry is for the workspace's members; instance
	// data ("") is for everyone in scope.
	tenants := []string{""}
	rows, err := db.Query(ctx, `SELECT workspace_id::text FROM workspace_members WHERE user_id::text = $1`, u.ID)
	if err == nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				tenants = append(tenants, id)
			}
		}
		rows.Close()
	}
	sc.Tenants = tenants
	return sc, nil
}
