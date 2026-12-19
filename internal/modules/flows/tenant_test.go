package flows

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform/tenant"
)

// TestFlowRunsAsItsTenant (TN5): whatever starts a run of a saved Flow (a
// request, a Schedule, an event, a listener, a poll, a retry or a sub-Flow
// call, all through ownerContext or enqueueRun), the run is queued with the
// Flow's own tenant in its context; the platform may start a tenant's Flow,
// which then runs as that tenant; a tenant's work never reaches another
// tenant's Flow or the platform's (it answers as a missing Flow); and an
// execution whose tenant is not its Flow's is refused before it runs.
func TestFlowRunsAsItsTenant(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `CREATE TEMP TABLE flows(id uuid PRIMARY KEY, tenant_id bigint NOT NULL DEFAULT 1);
CREATE TEMP TABLE tenants(id bigint PRIMARY KEY, status text NOT NULL);
INSERT INTO tenants VALUES(1,'active'),(7,'active'),(8,'suspended'),(9,'archived');
INSERT INTO flows VALUES('00000000-0000-0000-0000-00000000000a',1),('00000000-0000-0000-0000-00000000000b',7),('00000000-0000-0000-0000-00000000000c',8),('00000000-0000-0000-0000-00000000000d',9)`); err != nil {
		t.Fatal(err)
	}
	const platformFlow, flow7, flow8, missing = "00000000-0000-0000-0000-00000000000a", "00000000-0000-0000-0000-00000000000b", "00000000-0000-0000-0000-00000000000c", "00000000-0000-0000-0000-0000000000ff"
	// Stage 8: an archived tenant's Flows stay but never run, whoever
	// starts them; a suspended tenant's Flows still run (above, flow8).
	const flow9 = "00000000-0000-0000-0000-00000000000d"
	for _, caller := range []context.Context{ctx, tenant.With(ctx, 9)} {
		if _, err := asFlowTenant(caller, tx, flow9); err == nil || err.Error() != errTenantArchived.Error() {
			t.Errorf("an archived tenant's Flow was queued: %v", err)
		}
	}
	if err := runsAsItsTenant(tenant.With(ctx, 9), tx, flow9); err == nil || err.Error() != errTenantArchived.Error() {
		t.Errorf("an archived tenant's Flow ran: %v", err)
	}
	if _, err := asFlowTenant(ctx, tx, flow8); err != nil {
		t.Errorf("a suspended tenant's Flow: %v", err)
	}
	as := func(id tenant.ID) context.Context { return tenant.With(ctx, id) }
	for _, c := range []struct {
		name   string
		caller context.Context
		flow   string
		want   tenant.ID
		err    bool
	}{
		{"the platform starts its own Flow", ctx, platformFlow, tenant.Platform, false},
		{"the platform starts a tenant's Flow", ctx, flow7, 7, false},
		{"a tenant starts its own Flow", as(7), flow7, 7, false},
		{"a tenant reaches another tenant's Flow", as(7), flow8, 0, true},
		{"a tenant reaches the platform's Flow", as(7), platformFlow, 0, true},
		{"a Flow that no longer exists", as(7), missing, 7, false},
	} {
		got, err := asFlowTenant(c.caller, tx, c.flow)
		if c.err {
			if err == nil || err.Error() != errFlowElsewhere.Error() {
				t.Errorf("%s: %v, want %q", c.name, err, errFlowElsewhere)
			}
			continue
		}
		if err != nil || tenant.Of(got) != c.want {
			t.Errorf("%s: runs as %d (%v), want %d", c.name, tenant.Of(got), err, c.want)
		}
	}
	for _, c := range []struct {
		name string
		run  context.Context
		flow string
		ok   bool
	}{
		{"a tenant's run of its Flow", as(7), flow7, true},
		{"the platform's run of its Flow", ctx, platformFlow, true},
		{"a tenant's Flow run as the platform", ctx, flow7, false},
		{"a tenant's Flow run as another tenant", as(8), flow7, false},
		{"the platform's Flow run as a tenant", as(7), platformFlow, false},
		{"an unsaved test run", as(7), "", true},
	} {
		if err := runsAsItsTenant(c.run, tx, c.flow); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}
