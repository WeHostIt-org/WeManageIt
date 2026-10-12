package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"wemanageit/internal/platform"
)

// TestRetentionBySeverity keeps informational executions and those with
// warnings or errors for their own periods (0 keeps them), prunes on
// request, and keeps applying one period to both for older settings.
func TestRetentionBySeverity(t *testing.T) {
	f := newBackupFixture(t)
	f.app.Jobs.Handle("test.ok", func(context.Context, json.RawMessage, io.Writer) error { return nil })
	f.app.Jobs.Handle("test.bad", func(context.Context, json.RawMessage, io.Writer) error { return errors.New("broken") })
	var admin platform.User
	f.db.QueryRow(f.ctx, `SELECT id::text,username,role FROM users WHERE username='backup-admin'`).Scan(&admin.ID, &admin.Username, &admin.Role)
	run := func(kind string) string {
		j, err := f.app.Jobs.Enqueue(f.ctx, admin, kind, "retention:"+platform.ID(), kind, map[string]string{})
		if err != nil {
			t.Fatal(err)
		}
		f.wait([]byte(`{"id":"` + j.ID + `"}`))
		// Finished ten days ago.
		f.db.Exec(f.ctx, `UPDATE jobs SET finished_at=now()-interval '10 days' WHERE id::text=$1`, j.ID)
		return j.ID
	}
	ok1, bad1 := run("test.ok"), run("test.bad")
	exists := func(id string) bool {
		var n int
		f.db.QueryRow(f.ctx, `SELECT count(*) FROM jobs WHERE id::text=$1`, id).Scan(&n)
		return n == 1
	}
	var settings map[string]any
	json.Unmarshal(f.call("GET", "/api/jobs/settings", nil, 200), &settings)
	// Informational runs for 7 days; failures forever.
	settings["retentionDays"], settings["problemRetentionDays"] = 7, 0
	f.call("PUT", "/api/jobs/settings", settings, 200)
	settings["problemRetentionDays"] = 5000
	f.call("PUT", "/api/jobs/settings", settings, 400)
	settings["problemRetentionDays"] = 0
	var pruned struct{ Pruned int }
	json.Unmarshal(f.call("POST", "/api/jobs/prune", nil, 200), &pruned)
	if pruned.Pruned != 1 || exists(ok1) || !exists(bad1) {
		t.Fatalf("informational prune %d ok %v bad %v", pruned.Pruned, exists(ok1), exists(bad1))
	}
	// Failures for 30 days; the 10-day failure stays, an older one goes.
	settings["problemRetentionDays"] = 30
	f.call("PUT", "/api/jobs/settings", settings, 200)
	bad2 := run("test.bad")
	f.db.Exec(f.ctx, `UPDATE jobs SET finished_at=now()-interval '40 days' WHERE id::text=$1`, bad2)
	json.Unmarshal(f.call("POST", "/api/jobs/prune", nil, 200), &pruned)
	if pruned.Pruned != 1 || !exists(bad1) || exists(bad2) {
		t.Fatalf("problem prune %d bad1 %v bad2 %v", pruned.Pruned, exists(bad1), exists(bad2))
	}
	// Settings saved before the split apply one period to both.
	delete(settings, "problemRetentionDays")
	settings["retentionDays"] = 5
	f.call("PUT", "/api/jobs/settings", settings, 200)
	if n, err := f.app.Jobs.Prune(f.ctx); err != nil || n != 1 || exists(bad1) {
		t.Fatalf("one period %d %v", n, err)
	}
	f.call("GET", "/api/jobs/settings", nil, 200)
}
