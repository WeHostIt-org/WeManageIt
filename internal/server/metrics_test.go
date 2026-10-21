package server

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestPrometheusMetrics serves nothing at /metrics until an administrator
// turns metrics on, then only with the scrape token (or from this machine,
// when allowed and not forwarded), only from allowed networks; and it
// exposes requests, executions, agents, workers, backups, the database
// pool and the runtime.
func TestPrometheusMetrics(t *testing.T) {
	f := newInfraFixture(t, "metrics", nil)
	db := f.app.Metrics.DB
	scrape := func(token string, header map[string]string, want int) string {
		t.Helper()
		req, _ := http.NewRequestWithContext(f.ctx, "GET", f.srv.URL+"/metrics", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		for k, v := range header {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("scrape: %d %s", res.StatusCode, b)
		}
		if want == 200 && !strings.HasPrefix(res.Header.Get("Content-Type"), "text/plain; version=0.0.4") {
			t.Fatalf("content type %q", res.Header.Get("Content-Type"))
		}
		return string(b)
	}
	type settings struct {
		Enabled, Loopback, HasToken bool
		Networks                    []string
		LastScrape                  *time.Time
		LastScrapeFrom              string
		Version                     int
	}
	var s settings
	f.decode(f.call(f.admin, "GET", "/api/metrics/settings", nil, 200), &s)
	if s.Enabled || s.HasToken || s.Loopback {
		t.Fatalf("defaults %+v", s)
	}
	// Off: /metrics looks like any unknown path.
	scrape("", nil, 404)
	f.call(f.admin, "PUT", "/api/metrics/settings", map[string]any{"enabled": true, "loopback": false, "networks": []string{}, "version": s.Version}, 400)
	f.call(f.admin, "PUT", "/api/metrics/settings", map[string]any{"enabled": false, "loopback": false, "networks": []string{"not-a-network"}, "version": s.Version}, 400)
	var issued struct {
		Token    string
		Settings settings
	}
	f.decode(f.call(f.admin, "POST", "/api/metrics/token", nil, 200), &issued)
	if !strings.HasPrefix(issued.Token, "wmm_") || !issued.Settings.HasToken {
		t.Fatalf("token %+v", issued)
	}
	var stored string
	db.QueryRow(f.ctx, `SELECT value::text FROM settings WHERE key='metrics'`).Scan(&stored)
	if strings.Contains(stored, issued.Token) {
		t.Fatal("token stored in the clear")
	}
	f.decode(f.call(f.admin, "PUT", "/api/metrics/settings", map[string]any{"enabled": true, "loopback": false, "networks": []string{}, "version": issued.Settings.Version}, 200), &s)
	f.call(f.admin, "PUT", "/api/metrics/settings", map[string]any{"enabled": true, "loopback": false, "networks": []string{}, "version": issued.Settings.Version}, 409)
	scrape("", nil, 401)
	scrape("wmm_wrong", nil, 401)

	// What Core records as it works.
	env, agent := platform.ID(), platform.ID()
	if _, err := db.Exec(f.ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'edge-1',$2)`, env, "agent://"+env); err != nil {
		t.Fatal(err)
	}
	db.Exec(f.ctx, `INSERT INTO agents(id,last_seen) VALUES($1,now())`, env)
	db.Exec(f.ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'edge-2',$2)`, agent, "agent://"+agent)
	db.Exec(f.ctx, `INSERT INTO agents(id,last_seen) VALUES($1,now()-interval '1 hour')`, agent)
	if _, err := db.Exec(f.ctx, `INSERT INTO worker_groups(name,tags,concurrency) VALUES('gpu','{gpu}',3)`); err != nil {
		t.Fatal(err)
	}
	db.Exec(f.ctx, `INSERT INTO workers(id,group_name,name,running) VALUES($1,'gpu','gpu-1',2),($2,'gpu','gpu-2',0)`, platform.ID(), platform.ID())
	db.Exec(f.ctx, `UPDATE workers SET last_seen=now()-interval '10 minutes' WHERE name='gpu-2'`)
	f.app.Metrics.Execution("action.run", "succeeded", 1500*time.Millisecond, true)
	f.app.Metrics.Execution("plugin.install", "failed", -1, false)
	f.app.Policies.RunEnded("partial")
	f.call(f.admin, "GET", "/api/jobs", nil, 200)

	text := scrape(issued.Token, nil, 200)
	for _, want := range []string{
		`wmi_http_requests_total{route="GET /api/jobs",code="200"} 1`,
		`wmi_http_requests_total{route="PUT /api/metrics/settings",code="400"} 2`,
		`wmi_http_request_duration_seconds_count{route="GET /api/jobs"} 1`,
		`wmi_executions_finished_total{kind="action.run",state="succeeded",where="worker"} 1`,
		`wmi_execution_duration_seconds_bucket{kind="action.run",where="worker",le="2.5"} 1`,
		`wmi_executions_finished_total{kind="plugin.install",state="failed",where="core"} 1`,
		`wmi_backup_runs_total{outcome="partial"} 1`,
		`wmi_agent_up{agent="` + env + `",name="edge-1"} 1`,
		`wmi_agent_up{agent="` + agent + `",name="edge-2"} 0`,
		`wmi_agents{state="online",mode="standard"} 1`,
		`wmi_workers{group="gpu",state="alive"} 1`,
		`wmi_workers{group="gpu",state="lost"} 1`,
		`wmi_worker_running{group="gpu"} 2`,
		`wmi_worker_slots{group="gpu"} 3`,
		`# TYPE wmi_db_pool_connections gauge`,
		`wmi_db_pool_max_connections `,
		`# TYPE go_goroutines gauge`,
		`wmi_build_info{version=`,
		`wmi_metrics_scrapes_total{result="denied"} 2`,
	} {
		if !strings.Contains(text, want+"") {
			t.Fatalf("missing %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, `route="unmatched"`) && strings.Contains(text, `/api/jobs/`) {
		t.Fatal("paths leaked into labels")
	}
	// Executions waiting show their tag and age.
	if _, err := db.Exec(f.ctx, `INSERT INTO jobs(id,kind,resource,label,actor,actor_id,state,payload,tag,created_at) SELECT $1,'action.run','action:x','x',username,id,'pending','',
 'gpu',now()-interval '90 seconds' FROM users LIMIT 1`, platform.ID()); err != nil {
		t.Fatal(err)
	}
	text = scrape(issued.Token, nil, 200)
	if !strings.Contains(text, `wmi_executions{state="pending",tag="gpu",where=""} 1`) || !strings.Contains(text, `wmi_execution_oldest_pending_seconds{tag="gpu"} 9`) {
		t.Fatalf("pending executions missing:\n%s", text)
	}
	f.decode(f.call(f.admin, "GET", "/api/metrics/settings", nil, 200), &s)
	if s.LastScrape == nil || s.LastScrapeFrom != "127.0.0.1" {
		t.Fatalf("last scrape %+v", s)
	}

	// Networks limit scrapes even with the token.
	f.decode(f.call(f.admin, "PUT", "/api/metrics/settings", map[string]any{"enabled": true, "loopback": false, "networks": []string{"10.0.0.0/8", "192.0.2.7"}, "version": s.Version}, 200), &s)
	if len(s.Networks) != 2 || s.Networks[1] != "192.0.2.7/32" {
		t.Fatalf("networks %v", s.Networks)
	}
	scrape(issued.Token, nil, 401)
	f.decode(f.call(f.admin, "PUT", "/api/metrics/settings", map[string]any{"enabled": true, "loopback": true, "networks": []string{"127.0.0.0/8"}, "version": s.Version}, 200), &s)
	scrape(issued.Token, nil, 200)
	// From this machine without a token, unless a proxy forwarded it.
	scrape("", nil, 200)
	scrape("", map[string]string{"X-Forwarded-For": "203.0.113.9"}, 401)

	// Revoking the token keeps loopback scrapes; without them, metrics stop.
	f.decode(f.call(f.admin, "DELETE", "/api/metrics/token", nil, 200), &s)
	if s.HasToken || !s.Enabled {
		t.Fatalf("after revoke %+v", s)
	}
	scrape(issued.Token, map[string]string{"X-Forwarded-For": "203.0.113.9"}, 401)
	f.decode(f.call(f.admin, "PUT", "/api/metrics/settings", map[string]any{"enabled": false, "loopback": false, "networks": []string{}, "version": s.Version}, 200), &s)
	scrape("", nil, 404)

	// Only administrators see the settings and the preview.
	viewer := f.user("metrics-viewer", "viewer")
	f.call(viewer, "GET", "/api/metrics/settings", nil, 403)
	f.call(viewer, "GET", "/api/metrics/preview", nil, 403)
	if !strings.Contains(string(f.call(f.admin, "GET", "/api/metrics/preview", nil, 200)), "# TYPE wmi_http_requests_total counter") {
		t.Fatal("preview")
	}
	var audited int
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action IN ('metrics.settings','metrics.token.issue','metrics.token.revoke')`).Scan(&audited)
	if audited < 6 {
		t.Fatalf("%d audit entries", audited)
	}
}
