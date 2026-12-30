package server

import (
	"context"
	"strconv"

	"wemanageit/internal/modules/observability"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/telemetry/pgstore"
	"wemanageit/internal/tenancy"
)

// Observe and the tenancy module know nothing of each other: Observe
// speaks of owners, the tenancy module of tenants.

type tenantOwners struct{ m *tenancy.Module }

func (t tenantOwners) TelemetryPolicies(ctx context.Context) (map[string]observability.OwnerPolicy, error) {
	in, err := t.m.TelemetryPolicies(ctx)
	out := map[string]observability.OwnerPolicy{}
	for id, p := range in {
		out[id.String()] = observability.OwnerPolicy(p)
	}
	return out, err
}

func (t tenantOwners) AddTelemetryUse(ctx context.Context, use []observability.OwnerUse) (map[string]int64, error) {
	in := make([]tenancy.TelemetryUse, 0, len(use))
	for _, u := range use {
		id, err := strconv.ParseInt(u.Owner, 10, 64)
		if err != nil {
			continue
		}
		in = append(in, tenancy.TelemetryUse{Tenant: tenant.ID(id), Day: u.Day, LogBytes: u.LogBytes, LogDropped: u.LogDropped, Series: u.Series, SeriesRefused: u.SeriesRefused})
	}
	totals, err := t.m.AddTelemetryUse(ctx, in)
	out := map[string]int64{}
	for id, n := range totals {
		out[id.String()] = n
	}
	return out, err
}

type tenantTelemetry struct{ m *observability.Module }

func (t tenantTelemetry) Describe(ctx context.Context, id tenant.ID) (bool, int, int, []tenancy.MetricSeries, error) {
	s, err := t.m.OwnerStore(ctx, id.String())
	top := []tenancy.MetricSeries{}
	for _, x := range s.Top {
		top = append(top, tenancy.MetricSeries(x))
	}
	return s.Here, s.LogDays, s.MetricDays, top, err
}

func (t tenantTelemetry) Delete(ctx context.Context, id tenant.ID, d tenancy.TelemetryDelete) (int64, error) {
	lines, _, err := t.m.DeleteOwner(ctx, id.String(), pgstore.Erase{Logs: d.Logs, Metrics: d.Metrics, Environment: d.Server, Container: d.Container, Before: d.Before, Series: d.Forget})
	return lines, err
}
