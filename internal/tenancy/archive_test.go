package tenancy

import (
	"context"
	"errors"
	"slices"
	"testing"

	"wemanageit/internal/platform/tenant"
)

// TestStopArchivedWork (stage 8): archiving a tenant stops its running
// containers on every server ever offered to tenants, as the platform, and
// keeps everything else: other tenants' containers, the platform's (a
// tenant label without the tenant's name is not the tenant's), stopped
// ones. A server that cannot be reached, or is frozen, is tried again.
func TestStopArchivedWork(t *testing.T) {
	m, db := billingModule(t)
	ctx := context.Background()
	const shared, back, offline = "00000000-0000-4000-8000-0000000000a1", "00000000-0000-4000-8000-0000000000a2", "00000000-0000-4000-8000-0000000000a3"
	if _, err := db.Exec(ctx, `INSERT INTO tenant_nodes(environment_id,mode) VALUES($1,'shared'),($2,'platform'),($3,'shared')`, shared, back, offline); err != nil {
		t.Fatal(err)
	}
	id := func(n byte) string { return string(slices.Repeat([]byte{n}, 64)) }
	on := map[string][]NodeContainer{
		shared: {
			{ID: id('a'), Name: "/t2-web", State: "running", Labels: map[string]string{"io.wemanageit.tenant": "2"}},
			{ID: id('b'), Name: "/t2-old", State: "exited", Labels: map[string]string{"io.wemanageit.tenant": "2"}},
			{ID: id('c'), Name: "/t3-api", State: "running", Labels: map[string]string{"io.wemanageit.tenant": "3"}},
			{ID: id('d'), Name: "/platform-db", State: "running", Labels: map[string]string{"io.wemanageit.tenant": "2"}},
		},
		// Taken back from tenants after acme's work started there.
		back: {{ID: id('e'), Name: "/t2-cache", State: "restarting", Labels: map[string]string{"io.wemanageit.tenant": "2"}}},
	}
	var stopped []string
	m.NodeContainers = func(ctx context.Context, server string) ([]NodeContainer, error) {
		if tenant.Of(ctx) != tenant.Platform {
			t.Fatal("containers listed as a tenant")
		}
		if server == offline {
			return nil, errors.New("offline")
		}
		return on[server], nil
	}
	m.StopContainer = func(ctx context.Context, server, cid string) error {
		stopped = append(stopped, server+"/"+cid[:1])
		return nil
	}
	// Nothing is archived: nothing is asked.
	if r, err := m.StopArchivedWork(ctx, 0); err != nil || len(stopped) != 0 || len(r.Pending) != 0 {
		t.Fatalf("with no archived tenant: %+v %v %v", r, stopped, err)
	}
	if _, err := db.Exec(ctx, `UPDATE tenants SET status='archived',archived_at=now() WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	// A freeze holds every stop on the server.
	m.ChangeAllowed = func(ctx context.Context, kind, server, label string) error {
		if kind != "container.stop" {
			t.Fatalf("change kind %s", kind)
		}
		if server == shared {
			return errors.New("frozen")
		}
		return nil
	}
	r, err := m.StopArchivedWork(ctx, 0)
	if err != nil || !slices.Equal(stopped, []string{back + "/e"}) || !slices.Equal(r.Pending, []string{shared, offline}) || r.Stopped[2] != 1 {
		t.Fatalf("under a freeze: %+v %v %v", r, stopped, err)
	}
	m.ChangeAllowed = nil
	stopped = nil
	r, err = m.StopArchivedWork(ctx, 2)
	if err != nil || !slices.Contains(stopped, shared+"/a") || len(stopped) != 2 || !slices.Equal(r.Pending, []string{offline}) {
		t.Fatalf("after the freeze: %+v %v %v", r, stopped, err)
	}
	// Only tenant 3 asked for: acme's work is not touched.
	stopped = nil
	if _, err := m.StopArchivedWork(ctx, 3); err != nil || len(stopped) != 0 {
		t.Fatalf("tenant 3 is not archived: %v %v", stopped, err)
	}
	var trail, own int
	if err := db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE tenant_id=1),count(*) FILTER (WHERE tenant_id=2) FROM audit WHERE action='tenancy.tenant.archive.stop'`).Scan(&trail, &own); err != nil {
		t.Fatal(err)
	}
	if trail != 3 || own != 3 {
		t.Fatalf("recorded %d in the platform's trail and %d in acme's", trail, own)
	}
}
