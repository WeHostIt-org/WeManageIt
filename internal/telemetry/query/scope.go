// Package query is the observability query layer: it turns a person's
// access into a scope, runs queries against WeManageIt's own stores and
// external data sources, and serves Search's log provider
// (docs/design/observability-workspace.md §6).
package query

import (
	"context"
	"net/http"
	"slices"
	"sort"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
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

// ScopeOf builds a scope from a Reach and a user. Inside a tenant other
// than the platform it is that tenant's scope, whatever the reach and the
// role (TenantScope).
func ScopeOf(ctx context.Context, db *pgxpool.Pool, reach platform.Reach, u platform.User) (promql.Scope, error) {
	if t := tenant.Of(ctx); t != tenant.Platform {
		return TenantScope(ctx, db, t)
	}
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

// TenantScope is the scope of work inside tenant t (TN5, docs/TENANCY.md
// "Logs and metrics"): only the servers offered to t (shared, or dedicated
// to t), and on them only series and lines of t's own containers, which
// carry the owner Core stamped from the agent's record of the container
// (wmi_owner). Host metrics, the node's own logs and other tenants' and
// the platform's containers carry no such owner, so they are out of reach.
// It is built here from the request's tenant, never from anything the
// client sends, and every selector of a query gets its matchers.
func TenantScope(ctx context.Context, db *pgxpool.Pool, t tenant.ID) (promql.Scope, error) {
	sc := promql.Scope{Owner: t.String(), Environments: []string{}}
	only, limited := tenant.Servers(ctx)
	rows, err := db.Query(tenant.AsPlatform(ctx), `SELECT environment_id::text FROM tenant_nodes WHERE mode='shared' OR (mode='dedicated' AND tenant_id=$1) ORDER BY 1`, int64(t))
	if err != nil {
		return sc, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return sc, err
		}
		// A person whose groups open some servers only reads those.
		if limited && !slices.Contains(only, id) {
			continue
		}
		sc.Environments = append(sc.Environments, id)
	}
	return sc, rows.Err()
}
