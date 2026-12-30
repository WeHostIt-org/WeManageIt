package server

import (
	"context"

	"wemanageit/internal/modules/agents"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// tenantEnrolment lets tenants connect servers of their own through the
// agents module.
type tenantEnrolment struct{ agents *agents.Module }

func (e tenantEnrolment) Command(ctx context.Context, actor platform.User, t tenant.ID, name string, hours int) (tenancy.EnrolCommand, error) {
	// The tenancy module has checked that the person manages the tenant and
	// that the platform lets it connect servers. The key makes one server,
	// for that tenant only, with none of the agent's options that reach the
	// host; the person runs it on a machine of their own, so nobody else
	// has to approve it.
	actor.Role = "admin"
	out, err := e.agents.InstallFor(tenant.AsPlatform(ctx), actor, agents.InstallRequest{Name: name, Method: "systemd", Hours: hours, AutoApprove: true, ForTenant: int64(t)})
	return tenancy.EnrolCommand{ID: out.KeyID, Command: out.Command, ExpiresAt: out.ExpiresAt}, err
}

func (e tenantEnrolment) Pending(ctx context.Context, t tenant.ID) ([]tenancy.PendingServer, error) {
	keys, err := e.agents.TenantKeys(ctx, int64(t))
	out := make([]tenancy.PendingServer, len(keys))
	for i, k := range keys {
		out[i] = tenancy.PendingServer(k)
	}
	return out, err
}

func (e tenantEnrolment) Cancel(ctx context.Context, t tenant.ID, id string) error {
	return e.agents.RevokeTenantKey(ctx, int64(t), id)
}

func (e tenantEnrolment) Revoke(ctx context.Context, id string) error {
	return e.agents.Revoke(tenant.AsPlatform(ctx), id)
}
