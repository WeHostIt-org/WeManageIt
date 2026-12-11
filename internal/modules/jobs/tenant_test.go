package jobs

import (
	"context"
	"encoding/json"
	"io"
	"sync"
	"testing"

	"wemanageit/internal/platform/tenant"
)

// TestExecutionsRunAsTheirTenant (TN5, docs/TENANCY.md "Background work"):
// an execution keeps the tenant it was queued in and its handler runs with
// that tenant in its context, whatever the dispatcher's own context says,
// so agent work it sends passes the tenant gate as that tenant. Work a
// handler queues from its context keeps the tenant too, and the rows a
// handler writes default to it.
func TestExecutionsRunAsTheirTenant(t *testing.T) {
	m, u := fixture(t)
	var mu sync.Mutex
	seen := map[string]tenant.ID{}
	children := map[string]string{}
	m.Handle("tenant-probe", func(ctx context.Context, raw json.RawMessage, _ io.Writer) error {
		var p struct{ Name string }
		_ = json.Unmarshal(raw, &p)
		mu.Lock()
		seen[p.Name] = tenant.Of(ctx)
		mu.Unlock()
		if p.Name == "parent-7" {
			child, err := m.Enqueue(ctx, u, "tenant-probe", "child-of-7", "Child", map[string]string{"Name": "child-7"})
			if err != nil {
				return err
			}
			mu.Lock()
			children["child-7"] = child.ID
			mu.Unlock()
		}
		return nil
	})
	runWorker(t, m)
	ctx := context.Background()
	platformJob, err := m.Enqueue(ctx, u, "tenant-probe", "platform", "Platform", map[string]string{"Name": "platform"})
	if err != nil {
		t.Fatal(err)
	}
	tenantJob, err := m.Enqueue(tenant.With(ctx, 7), u, "tenant-probe", "tenant-7", "Tenant", map[string]string{"Name": "parent-7"})
	if err != nil {
		t.Fatal(err)
	}
	otherJob, err := m.Enqueue(tenant.With(ctx, 8), u, "tenant-probe", "tenant-8", "Tenant", map[string]string{"Name": "tenant-8"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{platformJob.ID, tenantJob.ID, otherJob.ID} {
		waitJob(t, m, id, "succeeded")
	}
	mu.Lock()
	childID := children["child-7"]
	mu.Unlock()
	if childID == "" {
		t.Fatal("the tenant's execution queued no child")
	}
	waitJob(t, m, childID, "succeeded")
	mu.Lock()
	defer mu.Unlock()
	for name, want := range map[string]tenant.ID{"platform": tenant.Platform, "parent-7": 7, "child-7": 7, "tenant-8": 8} {
		if seen[name] != want {
			t.Errorf("%s ran as tenant %d, want %d", name, seen[name], want)
		}
	}
	for id, want := range map[string]int64{platformJob.ID: 1, tenantJob.ID: 7, childID: 7, otherJob.ID: 8} {
		var got int64
		if err := m.DB.QueryRow(ctx, `SELECT tenant_id FROM jobs WHERE id::text=$1`, id).Scan(&got); err != nil || got != want {
			t.Errorf("execution %s belongs to tenant %d, want %d (%v)", id, got, want, err)
		}
	}
}
