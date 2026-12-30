package server

import (
	"context"
	"log/slog"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/flows"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// tenantFlowNote says at most once an hour that a Flow fails, however often
// it does.
const tenantFlowNote = `SELECT EXISTS(SELECT 1 FROM user_notifications WHERE user_id::text=$1 AND tenant_id=$2 AND context=$3 AND created_at>now()-interval '1 hour')`

// tenantFlows is what Flows inside tenants need of the tenancy module and
// the inbox (flows/tenanted.go).
func tenantFlows(t *tenancy.Module, inbox *alerts.Module) flows.TenantGate {
	return flows.TenantGate{
		Operates: func(ctx context.Context, id tenant.ID, userID string) bool {
			return t.Operates(ctx, id, userID, "tenant/flows")
		},
		Slug: t.Slug, Egress: t.EgressHosts, Secret: t.UseSecret, Call: tenancy.AsRun,
		Failed: func(ctx context.Context, id tenant.ID, userID, _, flow, reason string) {
			wide, about := tenant.AsPlatform(ctx), "Flow: "+flow
			var said bool
			if inbox.DB.QueryRow(wide, tenantFlowNote, userID, int64(id), about).Scan(&said) == nil && said {
				return
			}
			if err := inbox.TenantNote(tenant.With(wide, id), userID, "Flow failed: "+flow, reason, "/", "warning", about); err != nil {
				slog.Warn("tenant flow note", "tenant", int64(id), "error", err)
			}
		},
	}
}
