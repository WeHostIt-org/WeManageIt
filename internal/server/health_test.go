package server

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// TestInstanceHealth raises Instance health alerts for a worker group
// with work waiting and no live workers (after two minutes), tags no pool
// runs, a stopped dispatcher and interrupted executions; resolves them
// when they clear; and lets each administrator acknowledge them.
func TestInstanceHealth(t *testing.T) {
	f := newInfraFixture(t, "health", nil)
	h := f.app.Health
	db := h.DB
	now := time.Now()
	h.Now = func() time.Time { return now }
	type report struct {
		CheckedAt time.Time
		Checks    []struct {
			Key, Title, Level, Detail string
			OK                        bool
		}
		Alerts []struct {
			ID             int64
			Check          string
			Level, Title   string
			Acknowledged   bool
			AcknowledgedBy []string
		}
	}
	var actor string
	db.QueryRow(f.ctx, `SELECT id::text FROM users LIMIT 1`).Scan(&actor)
	pending := func(tag string, age time.Duration) {
		t.Helper()
		id := platform.ID()
		if _, err := db.Exec(f.ctx, `INSERT INTO jobs(id,kind,resource,label,actor,actor_id,state,payload,tag,created_at) VALUES($1,'action.run',$2,'x','health-admin',$3,'pending','',$4,$5)`,
			id, "r:"+id, actor, tag, time.Now().Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	f.call(f.admin, "POST", "/api/worker-groups", map[string]any{"name": "gpu", "tags": []string{"gpu"}}, 200)
	pending("gpu", time.Minute)
	pending("arm", 10*time.Minute)
	pending("risc", time.Minute)

	// The dispatcher has looked for work once, however slow the database is.
	for i := 0; i < 300 && h.Jobs.Heartbeat().IsZero(); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	checks := h.Evaluate(f.ctx)
	open := func() map[string]string {
		rows, _ := db.Query(f.ctx, `SELECT key,level FROM alerts WHERE type='instance_health' AND resolved_at IS NULL`)
		defer rows.Close()
		out := map[string]string{}
		for rows.Next() {
			var k, l string
			rows.Scan(&k, &l)
			out[k] = l
		}
		return out
	}
	// The unserved tag that waited five minutes is raised at once; the
	// group without workers waits two minutes; the young tag waits.
	if o := open(); len(o) != 1 || o["health:unserved:arm"] != "critical" {
		t.Fatalf("first evaluation %v %+v", o, checks)
	}
	now = now.Add(3 * time.Minute)
	h.Evaluate(f.ctx)
	if o := open(); len(o) != 2 || o["health:workers:gpu"] != "critical" {
		t.Fatalf("after two minutes %v", o)
	}

	// A dispatcher that is not running is critical once Core has run two
	// minutes.
	stopped, err := jobs.New(f.ctx, db, nil)
	if err != nil {
		t.Fatal(err)
	}
	running := h.Jobs
	h.Jobs = stopped
	h.Evaluate(f.ctx)
	if o := open(); o["health:dispatcher"] != "critical" {
		t.Fatalf("dispatcher %v", o)
	}
	h.Jobs = running

	var r report
	f.decode(f.call(f.admin, "GET", "/api/health/instance", nil, 200), &r)
	if len(r.Alerts) != 3 || r.Alerts[0].Level != "critical" || r.Alerts[0].Acknowledged {
		t.Fatalf("report %+v", r)
	}
	bad := 0
	for _, c := range r.Checks {
		if !c.OK {
			bad++
		}
	}
	if bad != 3 || r.Checks[0].OK {
		t.Fatalf("checks %+v", r.Checks)
	}
	// Every alert names the check that raised it, so the banner shows what
	// the check reads now and when, not what it read when the alert opened.
	pending("arm", 20*time.Minute)
	now = now.Add(time.Minute)
	h.Evaluate(f.ctx)
	var later report
	f.decode(f.call(f.admin, "GET", "/api/health/instance", nil, 200), &later)
	if !later.CheckedAt.After(r.CheckedAt) {
		t.Fatalf("check time %v after %v", later.CheckedAt, r.CheckedAt)
	}
	current := map[string]string{}
	for _, c := range later.Checks {
		current[c.Key] = c.Title + ": " + c.Detail
	}
	for _, a := range later.Alerts {
		if current[a.Check] == "" {
			t.Fatalf("alert %q names no check in the report", a.Title)
		}
		if a.Check == "health:unserved:arm" && (a.Title == current[a.Check] || !strings.Contains(current[a.Check], "2 executions")) {
			t.Fatalf("alert %q, current reading %q", a.Title, current[a.Check])
		}
	}
	// Acknowledging hides an alert from one administrator only.
	// The dispatcher's alert has resolved since the first report.
	id := strconv.FormatInt(later.Alerts[0].ID, 10)
	f.decode(f.call(f.admin, "POST", "/api/health/instance/alerts/"+id+"/acknowledge", nil, 200), &r)
	for _, a := range r.Alerts {
		if strconv.FormatInt(a.ID, 10) == id && (!a.Acknowledged || len(a.AcknowledgedBy) != 1 || a.AcknowledgedBy[0] != "infra-admin") {
			t.Fatalf("acknowledged %+v", a)
		}
	}
	f.call(f.admin, "POST", "/api/users", map[string]string{"username": "health-second", "password": "health-second-password", "role": "admin"}, 201)
	second := f.user("health-viewer", "viewer")
	f.call(second, "GET", "/api/health/instance", nil, 403)
	f.call(second, "POST", "/api/health/instance/alerts/"+id+"/acknowledge", nil, 403)

	// Cleared conditions resolve their alerts.
	db.Exec(f.ctx, `DELETE FROM jobs WHERE state='pending'`)
	h.Evaluate(f.ctx)
	if o := open(); len(o) != 0 {
		t.Fatalf("still open %v", o)
	}
	f.call(f.admin, "POST", "/api/health/instance/alerts/"+id+"/acknowledge", nil, 404)

	// Interrupted executions are reported once.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	jid := platform.ID()
	db.Exec(ctx, `INSERT INTO jobs(id,kind,resource,label,actor,actor_id,state,payload,interrupted,finished_at) VALUES($1,'stack.deploy',$2,'x','health-admin',$3,'failed','',true,now())`,
		jid, "r:"+jid, actor)
	h.Evaluate(f.ctx)
	h.Evaluate(f.ctx)
	var reported int
	db.QueryRow(ctx, `SELECT count(*) FROM alerts WHERE type='instance_health' AND title='1 execution was interrupted'`).Scan(&reported)
	if reported != 1 {
		t.Fatalf("interrupted reported %d times", reported)
	}
	var audited int
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='health.acknowledge'`).Scan(&audited)
	if audited != 1 {
		t.Fatalf("%d audit entries", audited)
	}
}
