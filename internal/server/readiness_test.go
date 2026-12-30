package server

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/kubernetes"
	"wemanageit/internal/modules/moves"
	"wemanageit/internal/modules/readiness"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/modules/swarm"
	"wemanageit/internal/modules/updatebot"
	"wemanageit/internal/platform"
)

// TestReadiness covers scorecards over real records through the API: what
// each source adds to a card, who sees and changes what, exemptions,
// custom checks and their limits, history and what slipped, rules with
// their alerts and the deployment gate, the export, and the audit trail.
func TestReadiness(t *testing.T) {
	incidentFixtureFor = 15 * time.Minute
	t.Cleanup(func() { incidentFixtureFor = 4 * time.Minute })
	f := newIncidentFixture(t)
	db, ctx := f.app.Incidents.DB, f.ctx
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	one := func(q string, args ...any) (s string) {
		t.Helper()
		if err := db.QueryRow(ctx, q, args...).Scan(&s); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return s
	}
	idOf := func(b []byte) string {
		var v struct{ ID string }
		f.decode(b, &v)
		return v.ID
	}
	service := idOf(f.call(f.admin, "POST", "/api/inventory/assets", map[string]any{"kind": "service", "name": "Checkout"}, 201))
	stack := platform.ID()
	exec(`INSERT INTO stacks(id,environment_id,name,definition) VALUES($1,$2,'shop','')`, stack, f.env)
	// The inventory's own collector may add the same asset at any moment, so
	// one that is there already is taken over.
	asset := func(key, kind, scope, facts string) string {
		t.Helper()
		return one(`INSERT INTO inventory_assets(id,key,kind,source,name,fingerprint,perm_kind,perm_id,scope,facts) VALUES($1,$2,$3,'test',$2,'\x00','server',$4,$4,$5)
 ON CONFLICT(key) DO UPDATE SET kind=EXCLUDED.kind,source='test',name=EXCLUDED.name,fingerprint=EXCLUDED.fingerprint,perm_kind='server',perm_id=EXCLUDED.perm_id,scope=EXCLUDED.scope,facts=EXCLUDED.facts RETURNING id::text`, platform.ID(), key, kind, scope, facts)
	}
	edge := func(from, typ, to string) {
		t.Helper()
		exec(`INSERT INTO inventory_edges(id,from_id,to_id,type,origin,source) VALUES($1,$2,$3,$4,'manual','test')`, platform.ID(), from, to, typ)
	}
	// A stack with one service and its container, which stores a volume.
	exec(`DELETE FROM inventory_assets WHERE key=ANY($1)`, []string{"stack:" + stack, "server:" + f.env})
	stackAsset := asset("stack:"+stack, "stack", f.env, `{}`)
	unit := asset("stack-service:"+stack+"/web", "stack-service", f.env, `{"image":"shop:latest","limits":["memory"]}`)
	web := asset("container:"+f.env+"/shop-web-1", "container", f.env, `{"state":"running","health":"healthy","image":"shop:latest"}`)
	server := asset("server:"+f.env, "server", f.env, `{}`)
	edge(stackAsset, "part-of", service)
	edge(unit, "part-of", stackAsset)
	edge(web, "part-of", stackAsset)
	edge(web, "part-of", unit)
	edge(web, "runs-on", server)
	edge(asset("swarm-stack:"+f.env+"/shop", "swarm-stack", "", `{}`), "part-of", service)
	edge(asset("k8s-object:"+f.env+"/shop/Deployment/web", "k8s-object", f.env, `{}`), "part-of", service)
	monitor := idOf(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "Shop", "type": "manual"}, 200))
	exec(`DELETE FROM inventory_assets WHERE key=$1`, "uptime-monitor:"+monitor)
	edge(stackAsset, "monitored-by", asset("uptime-monitor:"+monitor, "uptime-monitor", "", `{}`))
	f.call(f.admin, "POST", "/api/alerters", map[string]any{"name": "Ops", "kind": "webhook", "enabled": true, "minLevel": "critical", "destination": map[string]any{"url": f.srv.URL + "/none"}}, 200)
	artifact := platform.ID()
	exec(`INSERT INTO vuln_artifacts(id,kind,identity,name,sbom,format,generator) VALUES($1,'image','sha256:1','shop','\x00','cyclonedx','test')`, artifact)
	exec(`INSERT INTO vuln_links(artifact_id,environment_id,kind,resource) VALUES($1,$2,'container','shop-web-1')`, artifact, f.env)
	finding := platform.ID()
	exec(`INSERT INTO vuln_findings(id,artifact_id,advisory,package,installed,status,severity) VALUES($1,$2,'CVE-2026-0001','openssl','1','fixed','critical')`, finding, artifact)
	exec(`INSERT INTO inventory_sources(source,last_finished) VALUES('test',now()) ON CONFLICT(source) DO UPDATE SET last_finished=now()`)
	// The team, its on-call and the tier; saving also makes the inventory
	// read the rows above.
	team := idOf(f.call(f.admin, "POST", "/api/iam/groups", map[string]any{"name": "Payments"}, 200))
	attributes := func(id string, tier int, owner string) {
		t.Helper()
		var a struct {
			Attributes map[string]any `json:"attributes"`
		}
		f.decode(f.call(f.admin, "GET", "/api/inventory/assets/"+id, nil, 200), &a)
		if a.Attributes == nil {
			a.Attributes = map[string]any{}
		}
		a.Attributes["criticality"], a.Attributes["ownerGroup"] = tier, owner
		f.call(f.admin, "PUT", "/api/inventory/assets/"+id+"/attributes", a.Attributes, 200)
	}
	attributes(service, 1, team)
	other := idOf(f.call(f.admin, "POST", "/api/inventory/assets", map[string]any{"kind": "service", "name": "=Blog"}, 201))

	evaluate := func() {
		t.Helper()
		f.call(f.admin, "POST", "/api/readiness/evaluate", nil, 200)
	}
	card := func() readiness.ServiceView {
		t.Helper()
		var c readiness.ServiceView
		f.decode(f.call(f.admin, "GET", "/api/readiness/services/"+service, nil, 200), &c)
		return c
	}
	state := func(c readiness.ServiceView, key string) string {
		for _, x := range c.Checks {
			if x.Key == key {
				return x.State + ": " + x.Detail
			}
		}
		return "missing"
	}
	evaluate()
	c := card()
	for key, want := range map[string]string{"owner": "pass", "monitoring": "pass: 1 active", "alerts": "pass", "limits": "pass", "health-check": "pass", "vulnerabilities": "fail: 1 open critical",
		"on-call": "fail", "runbook": "fail", "documentation": "fail", "slo": "fail", "exposure": "unknown", "secrets": "not-applicable", "tls": "not-applicable"} {
		if got := state(c, key); !strings.HasPrefix(got, want) {
			t.Errorf("%s: %q, want %q", key, got, want)
		}
	}
	if c.OwnerName != "Payments" || c.Tier != 1 || c.Score <= 0 || c.Score >= 100 || c.Next == nil || c.CollectedAt == nil || len(c.Trend) != 1 || !c.Manage {
		t.Fatalf("%+v", c)
	}
	// An update proposal for the Stack says who owns it, how ready its
	// service is, and what a deploy policy finds in a saved Stack once it is
	// updated.
	f.call(f.admin, "POST", "/api/deploy-policies", map[string]any{"name": "Pinned", "rules": []any{map[string]any{"rule": "image-tag", "mode": "warn", "values": []string{"latest"}}}}, 201)
	affected, bot := updatebot.Affected{Kind: updatebot.Stack, ID: stack, Name: "shop", EnvironmentID: f.env}, f.app.UpdateBot
	if id, name := bot.Owner(ctx, affected); id != team || name != "Payments" {
		t.Errorf("owner %q %q", id, name)
	}
	if l := bot.Readiness(ctx, affected); len(l) != 1 || l[0].Service != "Checkout" || l[0].Score != c.Score {
		t.Errorf("readiness %+v", l)
	}
	affected = updatebot.Affected{Kind: updatebot.Stack, Name: "blog", EnvironmentID: f.env,
		ID: idOf(f.call(f.admin, "POST", "/api/stacks", map[string]any{"environmentId": f.env, "name": "blog", "definition": "services:\n  web:\n    image: blog:1.0.0\n"}, 200))}
	for image, want := range map[string]int{"shop:latest": 1, "shop:1.4.0": 0} {
		got := bot.Rules(ctx, affected, func(path string) (string, bool) {
			return "services:\n  web:\n    image: " + image + "\n", path == updatebot.StackPath
		})
		if len(got) != want || want == 1 && (got[0].Mode != "warn" || !strings.HasPrefix(got[0].Message, "Pinned: ")) {
			t.Errorf("%s: %+v", image, got)
		}
	}
	// No detail names a part, an image or an advisory.
	raw := string(f.call(f.viewer, "GET", "/api/readiness/services/"+service, nil, 200))
	for _, never := range []string{"shop", "CVE-", "openssl", monitor, stack} {
		if strings.Contains(raw, never) {
			t.Errorf("a card tells %q", never)
		}
	}
	// Closing gaps shows at the next evaluation.
	exec(`UPDATE vuln_findings SET resolved_at=now() WHERE id=$1`, finding)
	exec(`INSERT INTO asset_runbooks(id,asset_id,position,title,kind,url) VALUES($1,$2,0,'Restart it','url','https://docs.example.com/shop')`, platform.ID(), service)
	exec(`INSERT INTO fw_exposure_hosts(environment_id,state,checked_at,ok_at) VALUES($1,'ok',now(),now()) ON CONFLICT(environment_id) DO UPDATE SET ok_at=now()`, f.env)
	before := c.Score
	evaluate()
	if c = card(); c.Score <= before || !strings.HasPrefix(state(c, "vulnerabilities"), "pass") || !strings.HasPrefix(state(c, "runbook"), "pass") || !strings.HasPrefix(state(c, "exposure"), "pass") {
		t.Fatalf("%d then %d: %+v", before, c.Score, c.Checks)
	}

	// Viewers and operators read; every change is refused.
	for _, x := range []struct{ method, path string }{{"POST", "/evaluate"}, {"POST", "/checks"}, {"POST", "/checks/preview"}, {"PUT", "/checks/" + platform.ID()}, {"DELETE", "/checks/" + platform.ID()},
		{"POST", "/exemptions"}, {"DELETE", "/exemptions/" + platform.ID()}, {"GET", "/rules"}, {"POST", "/rules"}, {"PUT", "/rules/" + platform.ID()}, {"DELETE", "/rules/" + platform.ID()}, {"GET", "/settings"}, {"PUT", "/settings"}} {
		f.call(f.viewer, x.method, "/api/readiness"+x.path, map[string]any{}, 403)
		f.call(f.operator, x.method, "/api/readiness"+x.path, map[string]any{}, 403)
	}

	// Exemptions: a reason and an end, and an end on request.
	exempt := func(check, reason string, until time.Time, want int) string {
		t.Helper()
		return idOf(f.call(f.admin, "POST", "/api/readiness/exemptions", map[string]any{"serviceId": service, "check": check, "reason": reason, "expiresAt": until}, want))
	}
	exempt("slo", "", time.Now().Add(time.Hour), 400)
	exempt("slo", "Too new", time.Now().Add(-time.Hour), 400)
	exempt("slo", "Too new", time.Now().AddDate(2, 0, 0), 400)
	exempt("nothing", "Too new", time.Now().Add(time.Hour), 400)
	before = c.Score
	first := exempt("slo", "Too new", time.Now().Add(time.Hour), 201)
	second := exempt("slo", "Still too new", time.Now().Add(2*time.Hour), 201)
	if c = card(); c.Score <= before || !strings.HasPrefix(state(c, "slo"), "exempt") || len(c.Exemptions) != 2 {
		t.Fatalf("%d then %d: %+v", before, c.Score, c.Exemptions)
	}
	f.call(f.admin, "DELETE", "/api/readiness/exemptions/"+first, nil, 409)
	exec(`UPDATE readiness_exemptions SET expires_at=now()-interval '1 second' WHERE id=$1`, second)
	if c = card(); c.Score != before || !strings.HasPrefix(state(c, "slo"), "fail") || c.Exemptions[0].State != "expired" {
		t.Fatalf("an expired exemption still counts: %+v", c)
	}
	third := exempt("slo", "Again", time.Now().Add(time.Hour), 201)
	f.call(f.admin, "DELETE", "/api/readiness/exemptions/"+third, nil, 200)
	if c = card(); !strings.HasPrefix(state(c, "slo"), "fail") {
		t.Fatal("an ended exemption still counts")
	}

	// A custom check over the inventory.
	query := map[string]any{"of": "parts", "partKind": "container", "need": "none", "conditions": []any{map[string]any{"field": "facts.image", "op": "matches", "value": ":latest$"}}}
	var preview readiness.PreviewResult
	f.decode(f.call(f.admin, "POST", "/api/readiness/checks/preview", map[string]any{"query": query}, 200), &preview)
	if len(preview.Services) != 2 {
		t.Fatalf("%+v", preview)
	}
	pinned := map[string]any{"name": "Pinned images", "kind": "inventory", "weight": 20, "enabled": true, "query": query, "fix": "Pin a version", "link": "#Containers"}
	bad := map[string]any{"name": "Bad", "kind": "inventory", "weight": 20, "enabled": true, "query": map[string]any{"of": "service", "conditions": []any{map[string]any{"field": "facts.x; DROP TABLE jobs", "op": "is", "value": "1"}}}}
	f.call(f.admin, "POST", "/api/readiness/checks", bad, 400)
	check := idOf(f.call(f.admin, "POST", "/api/readiness/checks", pinned, 201))
	f.call(f.admin, "POST", "/api/readiness/checks", pinned, 409)
	evaluate()
	if got := state(card(), "custom:"+check); got != "fail: 1 of 1 part meets the conditions" {
		t.Fatal(got)
	}
	pinned["version"] = 9
	f.call(f.admin, "PUT", "/api/readiness/checks/"+check, pinned, 409)

	// A Flow check runs once for all services, as the administrator who
	// saved it, and what it says is bounded.
	flow := idOf(f.call(f.admin, "POST", "/api/flows", map[string]any{"name": "Change records", "kind": "graph", "graph": map[string]any{"nodes": []any{
		map[string]any{"id": "start", "name": "Start", "type": "trigger.manual", "position": []int{0, 0}, "parameters": map[string]any{}},
		map[string]any{"id": "ask", "name": "Ask", "type": "wmi.readiness", "position": []int{200, 0}, "parameters": map[string]any{"service": "Checkout", "minimum": 1}},
	}, "edges": []any{map[string]any{"id": "e1", "source": "start", "target": "ask"}}}}, 200))
	f.call(f.admin, "POST", "/api/readiness/checks", map[string]any{"name": "Records", "kind": "flow", "weight": 5, "enabled": true, "flowId": platform.ID()}, 400)
	records := idOf(f.call(f.admin, "POST", "/api/readiness/checks", map[string]any{"name": "Records", "kind": "flow", "weight": 5, "enabled": true, "flowId": flow}, 201))
	// A worker for this run only: what the gate lets through further down
	// stays queued.
	workerCtx, stopWorker := context.WithCancel(ctx)
	defer stopWorker()
	workerDone := make(chan error, 1)
	go func() { workerDone <- f.app.Jobs.Run(workerCtx) }()
	run := ""
	until := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 240; i++ {
			if ok() {
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
		t.Fatalf("%s did not happen", what)
	}
	until("the Flow's run", func() bool {
		// The check forgets a run once it has read the answer.
		var st string
		if db.QueryRow(ctx, `SELECT j.id::text,j.state FROM flow_runs r JOIN jobs j ON j.id=r.job_id WHERE r.flow_id::text=$1`, flow).Scan(&run, &st) != nil {
			evaluate()
			return false
		}
		return st == "succeeded" || st == "failed"
	})
	stopWorker()
	<-workerDone
	evaluate()
	if n := one(`SELECT count(*)::text FROM flow_runs WHERE flow_id::text=$1`, flow); n != "1" {
		t.Fatalf("the Flow ran %s times within its hours", n)
	}
	if who := one(`SELECT actor FROM jobs WHERE id::text=$1`, run); who != "inc-admin" {
		t.Fatalf("the check ran as %s", who)
	}
	// The Get Readiness node read the scorecard as that administrator.
	ran1, err := f.app.Flows.Run(ctx, run)
	if err != nil || ran1.State != "succeeded" {
		t.Fatalf("%s %+v %v", ran1.State, ran1.Nodes, err)
	}
	for _, n := range ran1.Nodes {
		if n.NodeID == "ask" && (len(n.OutputCounts) != 3 || n.OutputCounts[0] != 1) {
			t.Errorf("Get Readiness %+v", n)
		}
	}
	result, _ := json.Marshal(map[string]any{"results": map[string]any{service: map[string]any{"pass": false, "detail": "No record\n<script>"}, platform.ID(): true}})
	exec(`UPDATE jobs SET state='succeeded' WHERE id::text=$1`, run)
	exec(`UPDATE flow_runs SET result=$2 WHERE job_id::text=$1`, run, result)
	exec(`UPDATE readiness_checks SET run_id=$2,error='' WHERE id::text=$1`, records, run)
	evaluate()
	if got := state(card(), "custom:"+records); got != "fail: No record <script>" {
		t.Fatal(got)
	}
	// Someone who is no longer an administrator runs nothing.
	exec(`UPDATE readiness_checks SET run_as=$2,run_id='',run_at=NULL WHERE id::text=$1`, records, f.ids["inc-operator"])
	evaluate()
	if e := one(`SELECT error FROM readiness_checks WHERE id::text=$1`, records); !strings.Contains(e, "may no longer run Flows") {
		t.Fatalf("error %q", e)
	}

	// Rules: off until chosen; an alert for administrators, and the gate.
	var settings readiness.Settings
	f.decode(f.call(f.admin, "GET", "/api/readiness/settings", nil, 200), &settings)
	gold := settings.Levels[2]
	rule := map[string]any{"name": "Tier 1 is Gold", "tiers": []int{1}, "levelId": gold.ID, "enabled": true}
	f.call(f.admin, "POST", "/api/readiness/rules", map[string]any{"name": "x", "tiers": []int{5}, "levelId": gold.ID}, 400)
	var saved readiness.Rule
	f.decode(f.call(f.admin, "POST", "/api/readiness/rules", rule, 201), &saved)
	if saved.Alert || saved.Block {
		t.Fatalf("a rule alerts or blocks by itself: %+v", saved)
	}
	sm, cm, mm := &stacks.Module{}, &containers.Module{}, &moves.Module{}
	wm, km := &swarm.Module{}, &kubernetes.Module{}
	m := f.app.Readiness
	src := readinessSources{db: db, auth: f.app.Auth, inventory: f.app.Inventory, flows: f.app.Flows, alerts: f.app.Alerts, vulns: f.app.Vulns, stacks: sm, containers: cm, swarm: wm, kubernetes: km, moves: mm, has: func(string) bool { return true }}
	src.gate(m)
	deploy := func(project string) error {
		return sm.Ready(ctx, environments.Environment{ID: f.env}, project)
	}
	replace := func() error {
		return cm.Gate(ctx, environments.Environment{ID: f.env}, "shop-web-1", "shop:2", io.Discard)
	}
	swarmed := func(stack, service string) error {
		return wm.Admit(ctx, swarm.Deployment{Swarm: swarm.Swarm{ID: f.env}, Stack: stack, Service: service}, io.Discard)
	}
	applied := func(kind, name string) error {
		return km.Admit(ctx, f.env, []map[string]any{{"kind": kind, "metadata": map[string]any{"namespace": "shop", "name": name}, "spec": map[string]any{"template": map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "a"}}}}}}}, io.Discard)
	}
	if km.Gated(ctx) || swarmed("shop", "") != nil || applied("Deployment", "web") != nil {
		t.Fatal("a rule that does not block held a cluster back")
	}
	if err := deploy("shop"); err != nil {
		t.Fatalf("a rule that does not block held a deployment back: %v", err)
	}
	rule["alert"], rule["block"], rule["version"] = true, true, saved.Version
	f.call(f.admin, "PUT", "/api/readiness/rules/"+saved.ID, rule, 200)
	if !km.Gated(ctx) || swarmed("blog", "") != nil || applied("Deployment", "other") != nil {
		t.Error("a Swarm stack or workload of no service is held back")
	}
	for name, err := range map[string]error{"stack": deploy("shop"), "Swarm stack": swarmed("shop", ""), "service of a Swarm stack": swarmed("shop", "shop_web"), "workload": applied("Deployment", "web"), "container": replace(), "move of the container": mm.Ready(ctx, "container", f.env+"/shop-web-1"),
		"move of the stack": mm.Ready(ctx, "stack", one(`SELECT id::text FROM stacks WHERE name='shop'`))} {
		if err == nil || !strings.Contains(err.Error(), "Tier 1 is Gold") || strings.Contains(err.Error(), "Checkout") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := deploy("another"); err != nil {
		t.Errorf("a stack of no service: %v", err)
	}
	// Not knowing is not a yes.
	exec(`ALTER TABLE stacks RENAME TO stacks_away`)
	err = deploy("shop")
	exec(`ALTER TABLE stacks_away RENAME TO stacks`)
	if err == nil || !strings.Contains(err.Error(), "Could not tell") {
		t.Errorf("without an answer about the stack: %v", err)
	}
	evaluate()
	key := alerts.ReadinessShortfall + ":" + saved.ID + ":" + service
	if n := one(`SELECT count(*)::text FROM alerts WHERE key=$1 AND resolved_at IS NULL`, key); n != "1" {
		t.Fatalf("%s alerts of %s; there are %s; below %+v", n, key, one(`SELECT COALESCE(string_agg(key||' '||(resolved_at IS NULL)::text,', '),'none') FROM alerts`), card().Shortfalls)
	}
	if b := string(f.call(f.admin, "GET", "/api/alerts", nil, 200)); !strings.Contains(b, "Checkout is below Gold") {
		t.Error("administrators do not see the alert")
	}
	if b := string(f.call(f.operator, "GET", "/api/alerts", nil, 200)); strings.Contains(b, "Checkout") {
		t.Error("an operator sees a readiness alert")
	}
	// A level a rule asks for cannot be taken away; renaming it is fine.
	settings.Levels = settings.Levels[:2]
	f.call(f.admin, "PUT", "/api/readiness/settings", settings, 409)
	gold.Name = "Ready"
	settings.Levels = append(settings.Levels, gold)
	settings.AlertSlipped = true
	f.call(f.admin, "PUT", "/api/readiness/settings", settings, 200)
	f.call(f.admin, "PUT", "/api/readiness/settings", settings, 409)
	if c = card(); c.Shortfalls[0].Level != "Ready" {
		t.Fatalf("%+v", c.Shortfalls)
	}

	// It was better a week ago: the overview says so, and an alert is
	// raised for the level it lost.
	exec(`INSERT INTO readiness_history(service_id,day,score,rank,level,failing) VALUES($1,current_date-8,97,3,'Gold','{slo}')`, service)
	evaluate()
	var o readiness.Overview
	f.decode(f.call(f.admin, "GET", "/api/readiness/overview", nil, 200), &o)
	if o.Services != 2 || o.Below != 1 || len(o.Slipped) != 1 || o.Slipped[0].From != 97 || len(o.Heatmap) != 2 || len(o.Gaps) == 0 || len(o.Trend) != 2 {
		b, _ := json.Marshal(o)
		t.Fatalf("%s", b)
	}
	for _, lost := range o.Slipped[0].Lost {
		if lost == "Service level" {
			t.Error("what was missing already is not lost")
		}
	}
	if n := one(`SELECT count(*)::text FROM alerts WHERE key=$1 AND resolved_at IS NULL`, alerts.ReadinessSlipped+":"+service); n != "1" {
		t.Errorf("%s alerts for a lost level", n)
	}
	// Without the rule and the setting the alerts resolve.
	f.call(f.admin, "DELETE", "/api/readiness/rules/"+saved.ID, nil, 200)
	exec(`UPDATE readiness_settings SET spec=spec||'{"alertSlipped":false}'`)
	evaluate()
	if n := one(`SELECT count(*)::text FROM alerts WHERE type LIKE 'readiness_%' AND resolved_at IS NULL`); n != "0" {
		t.Errorf("%s alerts stay open", n)
	}
	if err := deploy("shop"); err != nil {
		t.Errorf("without a rule: %v", err)
	}

	// Filters and the export.
	var list []readiness.Card
	if f.decode(f.call(f.viewer, "GET", "/api/readiness/services?tier=1&owner="+team, nil, 200), &list); len(list) != 1 || list[0].ID != service {
		t.Fatalf("%+v", list)
	}
	if f.decode(f.call(f.viewer, "GET", "/api/readiness/services?check=owner", nil, 200), &list); len(list) != 1 || list[0].ID != other {
		t.Fatalf("%+v", list)
	}
	f.call(f.viewer, "GET", "/api/readiness/services?tier=9", nil, 400)
	rows, err := csv.NewReader(strings.NewReader(string(f.call(f.viewer, "GET", "/api/readiness/export", nil, 200)))).ReadAll()
	if err != nil || len(rows) != 3 || rows[1][0] != "'=Blog" || rows[2][0] != "Checkout" {
		t.Fatalf("%v %v", rows, err)
	}

	// A person sees the services the inventory shows them, and no others;
	// what a check reads is hidden from people who may not read it.
	m.Viewer = func(context.Context, platform.User) readiness.Viewer {
		return readiness.Viewer{Service: func(id string) bool { return id == other }, Source: func(k string) bool { return k != "owner" }}
	}
	f.call(f.viewer, "GET", "/api/readiness/services/"+service, nil, 404)
	raw = string(f.call(f.viewer, "GET", "/api/readiness/overview", nil, 200)) + string(f.call(f.viewer, "GET", "/api/readiness/services", nil, 200)) +
		string(f.call(f.viewer, "GET", "/api/readiness/export?format=json", nil, 200)) + string(f.call(f.viewer, "GET", "/api/readiness/exemptions", nil, 200))
	for _, never := range []string{service, "Checkout", "No team owns it\"", "Payments"} {
		if strings.Contains(raw, never) {
			t.Errorf("someone who may not see it reads %q", never)
		}
	}
	if !strings.Contains(raw, `"state":"hidden"`) {
		t.Error("the check is not marked hidden")
	}

	for _, a := range []string{"readiness.evaluate", "readiness.settings.update", "readiness.check.create", "readiness.exemption.create", "readiness.exemption.end", "readiness.rule.create", "readiness.rule.update", "readiness.rule.delete", "readiness.export"} {
		if n := one(`SELECT count(*)::text FROM audit WHERE action=$1`, a); n == "0" {
			t.Errorf("%s is not audited", a)
		}
	}
}
