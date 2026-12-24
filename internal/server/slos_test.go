package server

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/modules/observability"
	"wemanageit/internal/platform"
)

// TestSLOs covers SLOs over Core's own records through the API: what
// counts as a good event for monitors, Flows, Actions and backup policies;
// maintenance and incidents left out; who may change and see them; the
// Flow node's and dashboards' reads; the service's on-call; and what a
// public status page and its badge tell.
func TestSLOs(t *testing.T) {
	incidentFixtureFor = 12 * time.Minute
	t.Cleanup(func() { incidentFixtureFor = 4 * time.Minute })
	f := newIncidentFixture(t)
	db, ctx := f.app.Incidents.DB, f.ctx
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	idOf := func(b []byte) string {
		var v struct{ ID string }
		f.decode(b, &v)
		return v.ID
	}
	var adminID string
	if err := db.QueryRow(ctx, `SELECT id::text FROM users WHERE username='inc-admin'`).Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	// Databases order text by their own collation; this one puts $ before #.
	exec(`CREATE COLLATION dollar_first(provider=icu,locale='und-u-kr-currency-punct')`)
	exec(`ALTER TABLE jobs ALTER COLUMN resource TYPE text COLLATE dollar_first`)
	var before bool
	if err := db.QueryRow(ctx, `SELECT 'flow:a#2'<'flow:a$' COLLATE dollar_first`).Scan(&before); err != nil || before {
		t.Fatalf("the collation orders # before $: %v %v", before, err)
	}
	now := time.Now().UTC()
	hourAgo := now.Add(-time.Hour).Truncate(time.Hour)

	// A monitor with 20 checks: 15 fast, 3 slow, 1 failed and 1 during
	// maintenance; an agent's own point of view is not counted.
	monitor := idOf(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "Shop", "type": "manual"}, 200))
	exec(`DELETE FROM uptime_beats WHERE monitor_id=$1::uuid`, monitor)
	exec(`INSERT INTO uptime_beats(monitor_id,at,status,latency_ms,message,vantage,important)
 SELECT $1::uuid,$2::timestamptz+n*interval '1 minute',CASE WHEN n=18 THEN 0 WHEN n=19 THEN 3 ELSE 1 END,CASE WHEN n<15 THEN 100 WHEN n<18 THEN 900 END,'','core',false FROM generate_series(0,19) n`, monitor, hourAgo)
	exec(`INSERT INTO uptime_beats(monitor_id,at,status,latency_ms,message,vantage,important) VALUES($1,$2,0,NULL,'','agent:x',false)`, monitor, hourAgo)

	flow := idOf(f.call(f.admin, "POST", "/api/flows", map[string]any{"name": "Nightly", "kind": "graph", "graph": map[string]any{"nodes": []any{
		map[string]any{"id": "start", "name": "Start", "type": "trigger.manual", "position": []int{0, 0}, "parameters": map[string]any{}}}, "edges": []any{}}}, 200))
	action := idOf(f.call(f.admin, "POST", "/api/actions", map[string]any{"name": "probe", "script": "export function main() { return {}; }", "arguments": map[string]any{}}, 200))
	job := func(kind, resource, state string) {
		t.Helper()
		exec(`INSERT INTO jobs(id,kind,resource,label,actor_id,actor,payload,state,created_at,finished_at) VALUES($1,$2,$3,'x',$4,'inc-admin','',$5,$6,$6)`, platform.ID(), kind, resource, adminID, state, hourAgo)
	}
	for _, state := range []string{"succeeded", "succeeded", "succeeded", "failed", "cancelled"} {
		job("flow.run", "flow:"+flow, state)
		job("action.run", "action:"+action, state)
	}
	job("flow.run", "flow:"+flow+"#2", "succeeded")
	job("flow.run", "flow:"+platform.ID(), "failed")
	policy := platform.ID()
	exec(`INSERT INTO backup_policies(id,name,environment_id,enabled,definition,owner_id) VALUES($1,'Shop nightly',$2,true,'{}',$3)`, policy, f.env, adminID)
	for _, status := range []string{"succeeded", "succeeded", "partial"} {
		exec(`INSERT INTO backup_runs(id,policy_id,trigger,status,started_at,finished_at) VALUES($1,$2,'manual',$3,$4,$4)`, platform.ID(), policy, status, hourAgo)
	}

	service := idOf(f.call(f.admin, "POST", "/api/inventory/assets", map[string]any{"kind": "service", "name": "Checkout"}, 201))
	slo := func(name, source, ref string, more map[string]any) map[string]any {
		in := map[string]any{"name": name, "sli": map[string]any{"type": source, "ref": ref, "threshold": 500}, "target": 0.9, "windowDays": 7}
		for k, v := range more {
			in[k] = v
		}
		return in
	}
	create := func(in map[string]any) string {
		t.Helper()
		return idOf(f.call(f.admin, "POST", "/api/observe/slos", in, 201))
	}
	up := create(slo("Shop is up", "uptime", monitor, map[string]any{"serviceId": service, "public": true}))
	fast := create(slo("Shop is fast", "latency", monitor, nil))
	flows := create(slo("Nightly runs", "flow", flow, nil))
	actions := create(slo("Probe runs", "action", action, nil))
	backups := create(slo("Backups run", "backup", policy, nil))
	f.call(f.admin, "POST", "/api/observe/slos", slo("x", "uptime", platform.ID(), nil), 400)
	f.call(f.admin, "POST", "/api/observe/slos", slo("x", "backup", monitor, nil), 400)

	read := func(id string) observability.SLO {
		t.Helper()
		var s observability.SLO
		f.decode(f.call(f.admin, "GET", "/api/observe/slos/"+id, nil, 200), &s)
		if s.Standing == nil || s.CollectError != "" {
			t.Fatalf("%s is not measured: %+v", s.Name, s)
		}
		return s
	}
	f.app.Observability.CollectSLOs(ctx, now)
	for id, want := range map[string][2]float64{up: {18, 19}, fast: {15, 19}, flows: {4, 5}, actions: {3, 4}, backups: {2, 3}} {
		if s := read(id); s.Standing.Good != want[0] || s.Standing.Total != want[1] {
			t.Errorf("%s: %v of %v, want %v", s.Name, s.Standing.Good, s.Standing.Total, want)
		}
	}
	// The count is the same whenever it is taken: around midnight in UTC,
	// and across the ends of a month and a year.
	sources := sloSources{db: db}
	for _, at := range []string{"2026-10-05T00:00:00Z", "2026-10-05T00:03:00Z", "2026-10-05T12:00:00Z", "2026-10-05T21:55:00Z", "2026-10-05T23:59:59Z", "2026-11-01T00:30:00Z", "2027-01-01T00:10:00Z"} {
		at, err := time.Parse(time.RFC3339, at)
		if err != nil {
			t.Fatal(err)
		}
		other := platform.ID()
		for i, resource := range []string{"flow:" + other, "flow:" + other + "#1", "flow:" + other + "#12", "flow:" + other + "x", "flow:" + platform.ID() + "#1"} {
			exec(`INSERT INTO jobs(id,kind,resource,label,actor_id,actor,payload,state,created_at,finished_at) VALUES($1,'flow.run',$2,'x',$3,'inc-admin','',$4,$5,$5)`,
				platform.ID(), resource, adminID, map[bool]string{true: "succeeded", false: "failed"}[i != 1], at.Add(-time.Duration(i)*time.Hour-time.Second))
		}
		buckets, err := sources.count(ctx, observability.SLI{Type: "flow", Ref: other}, at.AddDate(0, 0, -7), at)
		if err != nil {
			t.Fatal(err)
		}
		var good, total float64
		for _, b := range buckets {
			good, total = good+b.Good, total+b.Total
		}
		if good != 2 || total != 3 {
			t.Errorf("at %s: %v of %v runs, want 2 of 3", at, good, total)
		}
	}
	if s := read(up); s.SLI.Name != "Shop" || s.ServiceName != "Checkout" || s.Standing.State != "healthy" || math.Abs(*s.Standing.BudgetRemaining-(1-(1.0/19)/0.1)) > 1e-9 {
		t.Fatalf("%+v %+v", s, s.Standing)
	}
	if s := read(backups); s.Standing.State != "exhausted" {
		t.Fatalf("%+v", s.Standing)
	}
	var breaches []observability.SLOBreach
	if f.decode(f.call(f.viewer, "GET", "/api/observe/slo-breaches?open=1", nil, 200), &breaches); len(breaches) == 0 {
		t.Fatal("no breach on record")
	}
	var some []observability.SLO
	if f.decode(f.call(f.viewer, "GET", "/api/observe/slos?serviceId="+service, nil, 200), &some); len(some) != 1 || some[0].ID != up {
		t.Fatalf("%+v", some)
	}

	// Viewers read; every change is refused.
	exclusions := "/api/observe/slos/" + up + "/exclusions"
	for _, c := range []struct{ method, path string }{{"POST", "/api/observe/slos"}, {"PUT", "/api/observe/slos/" + up}, {"DELETE", "/api/observe/slos/" + up}, {"POST", exclusions}, {"DELETE", exclusions + "/" + platform.ID()}} {
		f.call(f.viewer, c.method, c.path, slo("x", "uptime", monitor, nil), 403)
	}

	// Maintenance and an incident are left out.
	starts, ends := hourAgo.Add(15*time.Minute), hourAgo.Add(20*time.Minute)
	window := idOf(f.call(f.admin, "POST", "/api/uptime/maintenance", map[string]any{"title": "Database upgrade", "strategy": "single", "active": true, "starts": starts, "ends": ends, "monitorIds": []string{monitor}}, 200))
	f.call(f.admin, "PUT", "/api/observe/slos/"+up, slo("Shop is up", "uptime", monitor, map[string]any{"serviceId": service, "public": true, "exclusions": map[string]any{"maintenance": []string{window}}}), 200)
	f.app.Observability.CollectSLOs(ctx, now)
	if s := read(up); s.Standing.Good != 15 || s.Standing.Total != 15 || s.Standing.Excluded != 4 {
		t.Fatalf("with maintenance: %+v", s.Standing)
	}

	// Its alert opens an incident for the service, paging its on-call.
	pol := idOf(f.call(f.admin, "POST", "/api/escalation-policies", map[string]any{"name": "Checkout", "fallback": "admins",
		"steps": []any{map[string]any{"delayMinutes": 5, "targets": []any{map[string]any{"kind": "user", "id": f.ids["inc-operator"]}}}}}, 201))
	var asset map[string]any
	f.decode(f.call(f.admin, "GET", "/api/incident-assets/"+service, nil, 200), &asset)
	asset["escalationPolicyId"] = pol
	f.call(f.admin, "PUT", "/api/incident-assets/"+service, asset, 200)
	var rules []map[string]any
	f.decode(f.call(f.admin, "GET", "/api/incident-rules", nil, 200), &rules)
	rules[0]["enabled"] = true
	f.call(f.admin, "PUT", "/api/incident-rules/"+rules[0]["id"].(string), rules[0], 200)
	if err := f.app.Observability.Raise(ctx, observability.Event{Key: "slo-test", Type: "observability_rule", Level: "critical", Message: "Shop is up: fast burn", ServiceID: service, Service: "Checkout"}); err != nil {
		t.Fatal(err)
	}
	f.process()
	list := f.incidents(f.admin, "")
	if len(list) != 1 {
		t.Fatalf("%d incidents", len(list))
	}
	var detail incidents.Incident
	raw := f.call(f.admin, "GET", "/api/incidents/"+list[0].ID, nil, 200)
	f.decode(raw, &detail)
	if !strings.Contains(string(raw), `"kind":"service"`) || !strings.Contains(string(raw), service) || !strings.Contains(string(raw), pol) {
		t.Fatalf("the incident does not name its service or on-call: %s", raw)
	}
	f.call(f.admin, "POST", exclusions, map[string]any{"incidentId": platform.ID(), "reason": "Provider outage"}, 400)
	x := idOf(f.call(f.admin, "POST", exclusions, map[string]any{"incidentId": list[0].ID, "reason": "Provider outage"}, 201))
	var kept []observability.SLOExclusion
	if f.decode(f.call(f.admin, "GET", exclusions, nil, 200), &kept); len(kept) != 1 || !strings.Contains(kept[0].Title, "fast burn") || kept[0].Reason != "Provider outage" {
		t.Fatalf("%+v", kept)
	}
	f.call(f.admin, "DELETE", exclusions+"/"+x, nil, 200)

	// A status page shows only SLOs marked public.
	groups := []map[string]any{{"name": "Core", "monitors": []map[string]any{{"monitorId": monitor}}}}
	page := func(slos ...string) map[string]any {
		return map[string]any{"title": "Acme status", "slug": "acme", "published": true, "options": map[string]any{"slos": slos}, "groups": groups}
	}
	f.call(f.admin, "POST", "/api/uptime/pages", page(up, fast), 400)
	f.call(f.admin, "POST", "/api/uptime/pages", page("nope"), 400)
	badge := func(id string) string {
		t.Helper()
		res, err := http.Get(f.srv.URL + "/api/badge/slo/" + id)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "image/svg+xml") {
			t.Fatalf("badge: %d %s", res.StatusCode, b)
		}
		return string(b)
	}
	if b := badge(up); !strings.Contains(b, "N/A") || strings.Contains(b, "Shop") {
		t.Fatalf("a badge without a page: %s", b)
	}
	pageID := idOf(f.call(f.admin, "POST", "/api/uptime/pages", page(up), 200))
	if b := badge(up); !strings.Contains(b, "Shop is up") || !strings.Contains(b, "100%") {
		t.Fatalf("badge %s", b)
	}
	for _, id := range []string{fast, platform.ID(), "x'--"} {
		if b := badge(id); !strings.Contains(b, "N/A") {
			t.Fatalf("badge of %q: %s", id, b)
		}
	}
	status := func() string {
		t.Helper()
		res, err := http.Get(f.srv.URL + "/status/acme")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	body := status()
	for _, want := range []string{"Service Levels", "Shop is up", "100%", "Met"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	for _, never := range []string{"Shop is fast", service, "Checkout", up} {
		if strings.Contains(body, never) {
			t.Errorf("the page tells %q", never)
		}
	}
	// Taking it back is enough: the page and its badge stop telling.
	f.call(f.admin, "PUT", "/api/observe/slos/"+up, slo("Shop is up", "uptime", monitor, map[string]any{"serviceId": service}), 200)
	if b := badge(up); !strings.Contains(b, "N/A") {
		t.Fatalf("a private SLO's badge: %s", b)
	}
	var saved struct {
		Version int `json:"version"`
	}
	f.decode(f.call(f.admin, "GET", "/api/uptime/pages/"+pageID, nil, 200), &saved)
	again := page(up)
	again["version"], again["description"] = saved.Version, "Changed"
	f.call(f.admin, "PUT", "/api/uptime/pages/"+pageID, again, 200)
	if strings.Contains(status(), "Shop is up") {
		t.Fatal("the page still tells a private SLO")
	}

	// Every change is in the audit trail.
	for _, a := range []string{"observability.slo.create", "observability.slo.update", "observability.slo.exclude", "observability.slo.include"} {
		var n int
		if err := db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action=$1`, a).Scan(&n); err != nil || n == 0 {
			t.Errorf("%s is not audited (%v)", a, err)
		}
	}
	var report observability.ServiceLevelReport
	f.decode(f.call(f.viewer, "GET", "/api/observe/slo-reports?serviceId="+service, nil, 200), &report)
	if len(report.Items) != 1 {
		b, _ := json.Marshal(report)
		t.Fatalf("report %s", b)
	}
}
