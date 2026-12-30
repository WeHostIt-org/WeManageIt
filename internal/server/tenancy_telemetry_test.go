package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/observability"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/tenancy"
)

// TestTenantTelemetry covers a tenant's own limits, retention, export and
// deletion of logs and metrics, its session limit, and the fair share of
// Flow run slots.
func TestTenantTelemetry(t *testing.T) {
	f := tenancyFixture{newInfraFixture(t, "tenanttelemetry", nil)}
	db, obs := f.app.Auth.DB, f.app.Observability
	if _, err := db.Exec(f.ctx, `UPDATE tenancy_settings SET enabled=true`); err != nil {
		t.Fatal(err)
	}
	alpha, bravo := f.createTenant("alpha"), f.createTenant("bravo")
	f.accept(alpha.Invitation.Token, "ann")
	f.accept(bravo.Invitation.Token, "ben")
	ann, ben := f.login("ann", "alpha", 200), f.login("ben", "bravo", 200)
	f.accept(f.invite(ann, "viewer"), "vera")
	vera := f.login("vera", "alpha", 200)
	quota := func(id int64, limits map[string]int64) {
		out := map[string]any{}
		for k, v := range limits {
			out[k] = map[string]any{"soft": nil, "hard": v}
		}
		raw, _ := json.Marshal(out)
		if _, err := db.Exec(f.ctx, `INSERT INTO tenant_quotas(tenant_id,overrides) VALUES($1,$2) ON CONFLICT(tenant_id) DO UPDATE SET overrides=EXCLUDED.overrides`, id, raw); err != nil {
			t.Fatal(err)
		}
	}
	var env string
	if err := db.QueryRow(f.ctx, `INSERT INTO environments(id,name,endpoint,tags) VALUES(gen_random_uuid(),'shared','agent://x','{}') RETURNING id::text`).Scan(&env); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(f.ctx, `INSERT INTO tenant_nodes(environment_id,mode) VALUES($1::uuid,'shared')`, env); err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	f.decode(f.expect(f.admin, "GET", "/api/observe/settings", nil, nil, 200, ""), &settings)
	settings["enabled"] = true
	f.expect(f.admin, "PUT", "/api/observe/settings", settings, nil, 200, "")

	now := time.Now()
	send := func(owner int64, container string, at time.Time, bodies []string, metrics ...string) {
		p := observability.AgentPayload{}
		name := fmt.Sprintf("t%d-%s", owner, container)
		for i, b := range bodies {
			p.Logs = append(p.Logs, model.LogLine{T: at.UnixNano() + int64(i), Body: b, Labels: model.FromMap(map[string]string{"container": name, model.Owner: fmt.Sprint(owner)})})
		}
		for _, m := range metrics {
			p.Metrics = append(p.Metrics, model.Series{Labels: model.FromMap(map[string]string{model.MetricName: m, "name": name, model.Owner: fmt.Sprint(owner)}), Samples: []model.Sample{{T: at.UnixMilli(), V: 1}}})
		}
		raw, _ := json.Marshal(p)
		obs.AgentCheckin(context.Background(), env, raw)
	}
	sync := func() {
		t.Helper()
		if err := obs.Store.Flush(f.ctx); err != nil {
			t.Fatal(err)
		}
		if err := obs.SyncOwners(f.ctx, true); err != nil {
			t.Fatal(err)
		}
	}
	lines := func(c *http.Client) string {
		return string(f.expect(c, "GET", "/api/tenant/logs?from=now-6d&limit=1000", nil, nil, 200, ""))
	}
	state := func(c *http.Client) (out tenancy.TenantTelemetry) {
		f.decode(f.expect(c, "GET", "/api/tenant/telemetry", nil, nil, 200, ""), &out)
		return
	}

	// Limits: 100 bytes of logs a day and two series for alpha, none for
	// bravo.
	a, b := alpha.Tenant.ID, bravo.Tenant.ID
	quota(a, map[string]int64{"log_ingest": 100, "metric_series": 2, "log_retention": 5})
	sync()
	send(a, "web", now, []string{strings.Repeat("x", 60), strings.Repeat("y", 60), "alpha dropped"}, "alpha_one", "alpha_two", "alpha_three")
	send(b, "web", now, []string{strings.Repeat("z", 60), "bravo-secret", "bravo late"}, "bravo_one", "bravo_two", "bravo_three")
	sync()
	if got := lines(ann); strings.Contains(got, "alpha dropped") || !strings.Contains(got, "yyy") || strings.Contains(got, "bravo") {
		t.Fatalf("alpha's lines: %s", got)
	}
	if got := lines(ben); !strings.Contains(got, "bravo late") {
		t.Fatalf("alpha's limit held bravo's lines: %s", got)
	}
	s := state(ann)
	if !s.Available || s.LogBytes != 120 || s.LogDropped != 13 || s.Series != 2 || s.SeriesRefused != 1 || *s.LogLimit != 100 || s.Logs.Most != 5 || s.Logs.Kept != 5 || len(s.Top) != 2 || strings.Contains(s.Top[0].Metric, "bravo") {
		t.Fatalf("alpha's telemetry %+v", s)
	}
	if s := state(ben); s.Series != 3 || s.LogDropped != 0 {
		t.Fatalf("bravo's telemetry %+v", s)
	}
	// A series that is stored goes on when this Core has forgotten it.
	obs.Store.Forget()
	sync()
	send(a, "web", now.Add(time.Second), nil, "alpha_one", "alpha_new")
	sync()
	if s := state(ann); s.Series != 2 || s.SeriesRefused != 2 {
		t.Fatalf("after a restart %+v", s)
	}
	// The limits show on the Usage page and are told as limits reached.
	usage := string(f.expect(ann, "GET", "/api/tenant/usage", nil, nil, 200, ""))
	if !strings.Contains(usage, `"log_ingest"`) || strings.Contains(usage, `"log_retention"`) {
		t.Fatalf("usage %s", usage)
	}

	// Retention: Owners and Admins only, no longer than the plan allows,
	// and only the tenant's own data goes.
	f.expect(vera, "GET", "/api/tenant/telemetry", nil, nil, 403, "")
	f.expect(vera, "PUT", "/api/tenant/telemetry", map[string]any{"logDays": 1}, nil, 403, "")
	f.expect(ann, "PUT", "/api/tenant/telemetry", map[string]any{"logDays": 0, "metricDays": nil, "version": 0}, nil, 400, "Keep logs and metrics for 1 to 3650 days")
	quota(a, map[string]int64{"log_retention": 5})
	sync()
	old := now.Add(-50 * time.Hour)
	if err := obs.Store.EnsurePartitions(f.ctx, old); err != nil {
		t.Fatal(err)
	}
	send(a, "web", old, []string{"alpha old"})
	send(b, "web", old, []string{"bravo old"})
	sync()
	if !strings.Contains(lines(ann), "alpha old") {
		t.Fatal("alpha's old line is not there")
	}
	f.decode(f.expect(ann, "PUT", "/api/tenant/telemetry", map[string]any{"logDays": 2, "metricDays": nil, "version": 0}, nil, 200, ""), &s)
	if s.Logs.Kept != 2 || *s.Logs.Own != 2 || s.Metrics.Own != nil || s.Version != 1 {
		t.Fatalf("saved %+v", s)
	}
	f.expect(ann, "PUT", "/api/tenant/telemetry", map[string]any{"logDays": 3, "metricDays": nil, "version": 0}, nil, 409, "Someone else changed this; reload and try again")
	obs.ExpireOwners(f.ctx)
	if got := lines(ann); strings.Contains(got, "alpha old") || !strings.Contains(got, "yyy") {
		t.Fatalf("alpha after its retention: %s", got)
	}
	if !strings.Contains(lines(ben), "bravo old") {
		t.Fatal("alpha's retention deleted bravo's line")
	}

	// Export: the tenant's own, with an end that says it is complete.
	for _, signal := range []string{"logs", "metrics"} {
		body := string(f.expect(vera, "GET", "/api/tenant/telemetry/export?from=now-1h&signal="+signal, nil, nil, 200, ""))
		rows := strings.Split(strings.TrimSpace(body), "\n")
		if strings.Contains(body, "bravo") || strings.Contains(body, "wmi_owner") || len(rows) != 3 || !strings.Contains(rows[2], `"complete":true`) || !strings.Contains(rows[2], `"records":2`) {
			t.Fatalf("export of %s: %s", signal, body)
		}
	}
	f.expect(vera, "GET", "/api/tenant/telemetry/export?signal=traces", nil, nil, 400, "signal is logs or metrics")
	f.expect(vera, "GET", "/api/tenant/telemetry/export?signal=logs&server=00000000-0000-4000-8000-000000000000", nil, nil, 404, "Server not found")

	// Deletion: confirmed, one container, then everything.
	send(a, "db", now, []string{"alpha db line"}, "alpha_db")
	sync()
	f.expect(vera, "POST", "/api/tenant/telemetry/delete", map[string]any{"logs": true, "confirm": "alpha"}, nil, 403, "")
	f.expect(ann, "POST", "/api/tenant/telemetry/delete", map[string]any{"logs": true, "confirm": "bravo"}, nil, 400, "Type alpha to confirm")
	var gone struct{ Lines int64 }
	f.decode(f.expect(ann, "POST", "/api/tenant/telemetry/delete", map[string]any{"logs": true, "container": "db", "confirm": "alpha"}, nil, 200, ""), &gone)
	if got := lines(ann); gone.Lines != 1 || strings.Contains(got, "alpha db line") || !strings.Contains(got, "yyy") {
		t.Fatalf("after deleting db's: %d %s", gone.Lines, got)
	}
	f.expect(ann, "POST", "/api/tenant/telemetry/delete", map[string]any{"logs": true, "metrics": true, "confirm": "alpha"}, nil, 200, "")
	if got := lines(ann); strings.Contains(got, `"body"`) {
		t.Fatalf("alpha's lines after deleting everything: %s", got)
	}
	if body := string(f.expect(ann, "GET", "/api/tenant/telemetry/export?signal=metrics&from=now-1h", nil, nil, 200, "")); !strings.Contains(body, `"records":0`) {
		t.Fatalf("alpha's metrics after deleting everything: %s", body)
	}
	if !strings.Contains(lines(ben), "bravo old") || !strings.Contains(string(f.expect(ben, "GET", "/api/tenant/telemetry/export?signal=metrics&from=now-1h", nil, nil, 200, "")), `"records":3`) {
		t.Fatal("alpha's deletion touched bravo's")
	}
	if got := string(f.expect(ann, "GET", "/api/tenant/activity", nil, nil, 200, "")); !strings.Contains(got, "tenancy.telemetry.delete") || !strings.Contains(got, "tenancy.telemetry.retention") {
		t.Fatalf("activity %s", got)
	}

	// Sessions: a person's own oldest one makes room; someone who has none
	// here is refused; an Owner always gets in.
	quota(a, map[string]int64{"sessions": 2})
	f.login("vera", "alpha", 200)
	if code, _ := f.do(vera, "GET", "/api/tenant", nil, nil); code != 401 {
		t.Fatalf("vera's first session: %d", code)
	}
	var token string
	func() { token = f.invite(ann, "viewer") }()
	f.accept(token, "otto")
	f.expect(anonymous(), "POST", "/api/auth/login", map[string]string{"username": "otto", "password": "otto-long-password"}, nil, 403, "Your tenant has reached its limit of 2 signed-in sessions. Try again when someone has signed out, or ask a Tenant Owner")
	// AI tokens: this month's are used up for alpha, not for bravo.
	quota(a, map[string]int64{"ai_tokens": 100})
	quota(b, map[string]int64{"ai_tokens": 101})
	for _, id := range []int64{a, b} {
		if n := f.app.Flows.TenantTokens(f.ctx, tenant.ID(id)); n == nil || *n != 100+id-a {
			t.Fatalf("the AI token limit of %d: %v", id, n)
		}
	}
	quota(a, map[string]int64{"sessions": 0})
	f.login("ann", "alpha", 200)
	f.login("ben", "bravo", 200)
}

// TestTenantFairQueue: Flow runs of a tenant with many waiting do not hold
// up another's, and a tenant's limit of runs at once is kept.
func TestTenantFairQueue(t *testing.T) {
	f := tenancyFixture{newInfraFixture(t, "tenantfair", nil)}
	db := f.app.Auth.DB
	if _, err := db.Exec(f.ctx, `UPDATE tenancy_settings SET enabled=true`); err != nil {
		t.Fatal(err)
	}
	a, b := f.createTenant("alpha").Tenant.ID, f.createTenant("bravo").Tenant.ID
	var user struct{ ID, Name string }
	if err := db.QueryRow(f.ctx, `SELECT id::text,username FROM users WHERE username='infra-admin'`).Scan(&user.ID, &user.Name); err != nil {
		t.Fatal(err)
	}
	add := func(owner int64, n, priority int) {
		if _, err := db.Exec(f.ctx, `INSERT INTO jobs(id,kind,resource,label,actor_id,actor,payload,priority,tenant_id) SELECT gen_random_uuid(),'flow.run',gen_random_uuid()::text,'run',$1::uuid,$2,$3,$4,$5 FROM generate_series(1,$6)`,
			user.ID, user.Name, f.app.Auth.Vault.Seal("{}"), priority, owner, n); err != nil {
			t.Fatal(err)
		}
	}
	// This Core's own dispatcher stays out of it. Pausing would not do: a
	// poll that read the settings before still claims what is added after.
	// Core's scheduled work stops too, as it queues executions of its own.
	f.stopJobs()
	f.app.stopLeader()
	if _, err := db.Exec(f.ctx, `UPDATE jobs SET state='cancelled',finished_at=now() WHERE state IN ('pending','running')`); err != nil {
		t.Fatal(err)
	}
	add(a, 20, 5)
	add(b, 2, 0)
	add(1, 1, 0)
	claim := func(n int) map[tenant.ID]int {
		out := map[tenant.ID]int{}
		for range n {
			of, ok, err := f.app.Jobs.ClaimForTest(f.ctx, 8)
			if err != nil {
				t.Fatal(err)
			}
			if ok {
				out[of]++
			}
		}
		return out
	}
	if got := claim(5); got[tenant.ID(a)] != 2 || got[tenant.ID(b)] != 2 || got[tenant.Platform] != 1 {
		t.Fatalf("the first five slots %v", got)
	}
	if _, err := db.Exec(f.ctx, `INSERT INTO tenant_quotas(tenant_id,overrides) VALUES($1,'{"flow_runs_at_once":{"soft":null,"hard":3}}')`, a); err != nil {
		t.Fatal(err)
	}
	if got := claim(3); got[tenant.ID(a)] != 1 {
		t.Fatalf("over alpha's limit %v", got)
	}
	var id string
	if err := db.QueryRow(f.ctx, `SELECT id::text FROM jobs WHERE tenant_id=$1 AND state='pending' LIMIT 1`, a).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if w := f.app.Jobs.Why(f.ctx, jobs.Job{ID: id, Kind: "flow.run"}); !strings.Contains(w.Reason, "may run 3 Flows at once") {
		t.Fatalf("why it waits: %+v", w)
	}
}
