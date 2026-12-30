package server

import (
	"context"
	"time"

	"wemanageit/internal/modules/plugins"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// tenantPluginCalls puts a running handler's own calls into Core in the
// tenant it runs for, as a key of its person's made there: no more than the
// role the run has, and nothing outside that tenant. The person passed the
// tenant's address, session and second factor rules to start it.
func tenantPluginCalls(m *plugins.Module) func(context.Context, string) context.Context {
	return func(ctx context.Context, token string) context.Context {
		id, role := m.TokenTenant(ctx, token)
		if id <= tenant.Platform {
			return ctx
		}
		return tenancy.AsRun(tenant.WithKey(ctx, tenant.Key{Tenant: id, Role: role, SecondFactor: true, Created: time.Now()}))
	}
}
