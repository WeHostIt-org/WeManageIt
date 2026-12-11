package observability

import (
	"testing"
	"time"

	"wemanageit/internal/telemetry/promql"
)

// TestTenantQueryWork: a tenant's metrics query whose range functions or
// subqueries would walk too many points is refused before it runs, whatever
// it reads (vector() reads nothing and still costs Core time); ordinary
// dashboard queries pass.
func TestTenantQueryWork(t *testing.T) {
	week := 7 * 24 * time.Hour
	day := 24 * time.Hour
	for _, c := range []struct {
		q          string
		span, step time.Duration
		ok         bool
	}{
		{`rate(container_cpu_usage_seconds_total[5m])`, week, week / 250, true},
		{`rate(container_cpu_usage_seconds_total[5m])`, week, week / 11000, true},
		{`sum by (name) (container_memory_usage_bytes)`, week, week / 11000, true},
		{`max_over_time(container_memory_usage_bytes[1d])`, week, week / 250, true},
		{`avg_over_time(rate(container_cpu_usage_seconds_total[5m])[1h:1m])`, day, day / 250, true},
		// A week-long window at the finest step.
		{`sum_over_time(container_memory_usage_bytes[7d])`, week, week / 11000, false},
		// A subquery that reads nothing but walks a week at one second.
		{`sum_over_time(vector(1)[7d:1s])`, time.Hour, time.Hour / 250, false},
		{`count_over_time(vector(1)[1w:1s] @ end())`, time.Hour, time.Second, false},
		// Nested subqueries multiply.
		{`max_over_time(sum_over_time(vector(1)[1d:1s])[1d:1m])`, time.Hour, time.Minute, false},
		// Overflow is refused, not wrapped.
		{`sum_over_time(vector(1)[100000w:1ms])`, week, time.Second, false},
	} {
		e, err := promql.Parse(c.q)
		if err != nil {
			t.Fatalf("%s: %v", c.q, err)
		}
		if err := tenantWork(e, c.span, c.step); (err == nil) != c.ok {
			t.Errorf("%s over %s every %s: %v, want allowed=%v (work %d)", c.q, c.span, c.step, err, c.ok, queryWork(e, c.span, c.step))
		}
	}
	if tenantTimeout(0) != 30*time.Second || tenantTimeout(600) != 30*time.Second || tenantTimeout(5) != 5*time.Second {
		t.Fatal("the tenant's query timeout is not bounded")
	}
}
