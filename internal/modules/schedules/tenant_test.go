package schedules

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestSchedulesFireAsTheirTenant (TN5, docs/TENANCY.md "Background work"):
// the poller runs as the platform, but a Schedule's occurrence, the check
// it runs, the runs the check's result starts and the handlers a failure
// starts are all its own tenant's work: they carry its tenant in their
// context (so agent work passes the tenant gate as that tenant) and the
// executions they queue belong to it. A platform Schedule stays the
// platform's.
func TestSchedulesFireAsTheirTenant(t *testing.T) {
	m, h, u, p := fixture(t)
	ctx := context.Background()
	var mu sync.Mutex
	var started []tenant.ID
	// The check (an Action, stubbed) records the tenant it starts as and
	// queues an execution, which the stubbed Follow reports done.
	m.PrepareAction = func(ctx context.Context, id string, args map[string]any, unique bool) (Starter, int, error) {
		return func(ctx context.Context, tx pgx.Tx, u platform.User, unique bool) (string, string, error) {
			mu.Lock()
			started = append(started, tenant.Of(ctx))
			mu.Unlock()
			j, err := m.Jobs.EnqueueTx(ctx, tx, u, "procedure.run", "check:"+platform.ID(), "Check", map[string]string{})
			return j.ID, "job:" + j.ID, err
		}, 1, nil
	}
	m.Follow = func(context.Context, string) (string, string) { return "succeeded", "" }
	m.Result = func(context.Context, string) (json.RawMessage, error) { return json.RawMessage(`true`), nil }
	now := time.Now().UTC().Truncate(time.Minute).Add(10 * time.Second)
	// One Procedure each, so their runs do not overlap.
	procedure := func() string {
		id := platform.ID()
		if _, err := m.DB.Exec(ctx, `INSERT INTO procedures(id,name,description,definition,owner_id) VALUES($1,$2,'','[]',$3)`, id, "Workflow "+id, u.ID); err != nil {
			t.Fatal(err)
		}
		return id
	}
	// The platform's tenants table, as much of it as the poller reads:
	// tenant 9 is archived (stage 8).
	if _, err := m.DB.Exec(ctx, `CREATE TABLE IF NOT EXISTS tenants(id bigint PRIMARY KEY,status text NOT NULL DEFAULT 'active')`); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO tenants(id,status) VALUES(1,'active'),(7,'active'),(9,'archived') ON CONFLICT (id) DO UPDATE SET status=excluded.status`); err != nil {
		t.Fatal(err)
	}
	plain := add(t, m, h, u, p, "once", now.Add(-time.Minute))
	checked := add(t, m, h, u, procedure(), "once", now.Add(-time.Minute))
	platformOwned := add(t, m, h, u, procedure(), "once", now.Add(-time.Minute))
	archived := add(t, m, h, u, procedure(), "once", now.Add(-time.Minute))
	if _, err := m.DB.Exec(ctx, `UPDATE schedules SET tenant_id=7 WHERE id=ANY($1::uuid[])`, []string{plain, checked}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ctx, `UPDATE schedules SET tenant_id=9 WHERE id=$1`, archived); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ctx, `UPDATE schedules SET check_action_id=$2 WHERE id=$1`, checked, platform.ID()); err != nil {
		t.Fatal(err)
	}
	// The poller's own context is the platform's.
	tick(t, m, now)
	// The second tick follows the check up: its result starts the run.
	tick(t, m, now)
	jobsOf := func(id string) map[int64]int {
		rows, err := m.DB.Query(ctx, `SELECT j.tenant_id FROM schedule_occurrences o JOIN jobs j ON j.id=ANY(o.jobs || o.check_job) WHERE o.schedule_id=$1`, id)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[int64]int{}
		for rows.Next() {
			var of int64
			if err := rows.Scan(&of); err != nil {
				t.Fatal(err)
			}
			out[of]++
		}
		return out
	}
	if got := jobsOf(plain); got[7] != 1 || len(got) != 1 {
		t.Errorf("a tenant's Schedule queued executions of tenants %v, want one of tenant 7", got)
	}
	if got := jobsOf(checked); got[7] != 2 || len(got) != 1 {
		t.Errorf("a tenant's checked Schedule queued executions of tenants %v, want its check and its run, both tenant 7", got)
	}
	if got := jobsOf(platformOwned); got[1] != 1 || len(got) != 1 {
		t.Errorf("the platform's Schedule queued executions of tenants %v, want one of the platform", got)
	}
	// An archived tenant's Schedule does not fire: its occurrence is
	// recorded as skipped and nothing is queued.
	if got := jobsOf(archived); len(got) != 0 {
		t.Errorf("an archived tenant's Schedule queued executions: %v", got)
	}
	var outcome string
	if err := m.DB.QueryRow(ctx, `SELECT outcome FROM schedule_occurrences WHERE schedule_id=$1`, archived).Scan(&outcome); err != nil || outcome != "skipped" {
		t.Errorf("an archived tenant's occurrence: %q %v", outcome, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(started) != 1 || started[0] != 7 {
		t.Errorf("the check started as tenants %v, want [7]", started)
	}
}
