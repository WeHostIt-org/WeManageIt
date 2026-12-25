package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/changes"
	"wemanageit/internal/modules/inventory"
	"wemanageit/internal/platform"
)

// TestChangeTimeline covers the change timeline through the API: every
// source in one list by reference, no value of what changed, one line for
// a change two records tell of, filters and pages, the rights of people
// who may read only some of it, another tenant's changes staying out,
// ranking by the service map, the settings, notifications, and a trail
// with many other entries.
func TestChangeTimeline(t *testing.T) {
	incidentFixtureFor = 12 * time.Minute
	t.Cleanup(func() { incidentFixtureFor = 4 * time.Minute })
	f := newIncidentFixture(t)
	db, ctx := f.app.Changes.DB, f.ctx
	const secret = "hunter2-value-of-the-setting"
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	stackID := func(name string) string {
		var s struct{ ID string }
		f.decode(f.call(f.admin, "POST", "/api/stacks", map[string]any{"environmentId": f.env, "name": name, "definition": "services: {}\n"}, 200), &s)
		return s.ID
	}
	shop, billing := stackID("shop"), stackID("billing")
	var adminID string
	if err := db.QueryRow(ctx, `SELECT id::text FROM users WHERE username='inc-admin'`).Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	// Everything the fixture did itself is older than what is read below.
	// Background collection may not have seen the Server yet, and would
	// record it as added in the middle of the test.
	if err := f.app.Inventory.CollectAll(ctx); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE audit SET created_at=created_at-interval '3 days'`)
	exec(`UPDATE inventory_changes SET at=at-interval '3 days'`)

	problem := time.Now().UTC().Truncate(time.Millisecond)
	ago := func(minutes int) time.Time { return problem.Add(-time.Duration(minutes) * time.Minute) }
	audit := func(at time.Time, actor, actorID, action, resource, category string, tenant int) {
		t.Helper()
		exec(`INSERT INTO audit(actor,actor_id,action,resource,outcome,category,details,created_at,tenant_id) VALUES($1,$2,$3,$4,'success',$5,$6::jsonb,$7,$8)`,
			actor, actorID, action, resource, category, `{"after":{"note":"`+secret+`"}}`, at, tenant)
	}
	// The ledger's deploy and the audit trail's entry of the same one.
	exec(`INSERT INTO change_events(id,at,kind,class,label,resource,servers,stacks,actor_id,actor,origin,decision,state) VALUES
 ($1,$2,'compose.deploy','deploys','shop · prod','compose:x:shop',$3::uuid[],$4::uuid[],$5,'inc-admin','manual','allowed','succeeded')`, platform.ID(), ago(10), []string{f.env}, []string{shop}, adminID)
	audit(ago(10).Add(2*time.Second), "inc-admin", adminID, "stack.deploy", "stack:"+shop, "change", 1)
	// A refused deploy changed nothing.
	exec(`INSERT INTO change_events(id,at,kind,class,label,resource,servers,stacks,actor_id,actor,origin,decision) VALUES
 ($1,$2,'compose.deploy','deploys','refused','x',$3::uuid[],$4::uuid[],$5,'inc-admin','manual','blocked')`, platform.ID(), ago(9), []string{f.env}, []string{shop}, adminID)
	audit(ago(20), "inc-admin", adminID, "stack.save", billing, "", 1)
	audit(ago(30), "inc-admin", adminID, "container.restart", "container:"+f.env+"/web", "change", 1)
	audit(ago(40), "inc-admin", adminID, "secret.rotate", "secret:"+platform.ID(), "change", 1)
	audit(ago(45), "inc-operator", f.ids["inc-operator"], "firewall.rule.create", "firewall:edge", "change", 1)
	audit(ago(46), "inc-admin", adminID, "secret.reveal", "secret:"+platform.ID(), "change", 1)
	audit(ago(47), "inc-admin", adminID, "POST /api/stacks", "stack:"+shop, "request", 1)
	audit(ago(50), "eve", "", "stack.save", "stack:"+shop, "change", 2)
	exec(`INSERT INTO version_upgrades(id,kind,target,name,from_version,to_version,status,requested_by,started_at,finished_at) VALUES($1,'core','core','','1.0.0','1.1.0','succeeded','inc-admin',$2,$2)`, platform.ID(), ago(60))
	exec(`INSERT INTO jobs(id,kind,resource,label,actor_id,actor,payload,state,created_at,finished_at) VALUES($1,'backup.run',$2,'Nightly',$3,'inc-admin','','failed',$4,$4)`, platform.ID(), "backup-policy:"+platform.ID(), adminID, ago(70))

	list := func(c *http.Client, query string) changes.Page {
		t.Helper()
		var p changes.Page
		raw := f.call(c, "GET", "/api/changes/timeline?"+query, nil, 200)
		if strings.Contains(string(raw), secret) || strings.Contains(string(raw), "details") {
			t.Fatalf("a value that changed is in the timeline: %s", raw)
		}
		f.decode(raw, &p)
		return p
	}
	summaries := func(p changes.Page) string {
		out := []string{}
		for _, c := range p.Changes {
			out = append(out, c.Summary)
		}
		return strings.Join(out, "|")
	}
	const everything = "Compose deployed: shop · prod|Stack saved|Container restarted|Secret rotated|Firewall rule created|Core upgraded to 1.1.0 (from 1.0.0)|Backup run: Nightly"
	all := list(f.admin, "")
	if got := summaries(all); got != everything || all.Hidden != 0 || all.Next != "" {
		t.Fatalf("timeline %q hidden %d next %q", got, all.Hidden, all.Next)
	}
	if d := all.Changes[0]; d.Source != "ledger" || len(d.Objects) != 2 || d.Objects[0].Name != "shop" || d.Objects[1].Name != "prod" || d.State != "succeeded" {
		t.Fatalf("deploy %+v", d)
	}
	if c := all.Changes[2]; c.Objects[0].Name != "web" || c.Area != changes.AreaRestarts {
		t.Fatalf("restart %+v", c)
	}
	if b := all.Changes[6]; b.Area != changes.AreaBackups || b.State != "failed" {
		t.Fatalf("backup %+v", b)
	}

	// Filters, and pages that neither repeat nor skip.
	for query, want := range map[string]string{
		"areas=restarts,upgrades": "Container restarted|Core upgraded to 1.1.0 (from 1.0.0)",
		"actor=OPERATOR":          "Firewall rule created",
		"q=rotated":               "Secret rotated",
		"stack=billing":           "Stack saved",
		"stack=" + shop:           "Compose deployed: shop · prod",
		"server=" + f.env:         "Compose deployed: shop · prod|Container restarted",
		"container=web":           "Container restarted",
		"to=" + url.QueryEscape(ago(55).Format(time.RFC3339Nano)): "Core upgraded to 1.1.0 (from 1.0.0)|Backup run: Nightly",
	} {
		if got := summaries(list(f.admin, query)); got != want {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}
	paged, before := []string{}, ""
	for range 10 {
		p := list(f.admin, "limit=2&before="+url.QueryEscape(before))
		if s := summaries(p); s != "" {
			paged = append(paged, s)
		}
		if before = p.Next; before == "" {
			break
		}
	}
	if got := strings.Join(paged, "|"); got != everything {
		t.Fatalf("pages %q", got)
	}
	for _, bad := range []string{"areas=nonsense", "limit=0", "limit=501", "server=x", "before=x", "from=x", "from=2020-01-01&to=2020-12-01"} {
		f.call(f.admin, "GET", "/api/changes/timeline?"+bad, nil, 400)
	}

	// Another tenant's changes are in no list, whoever reads.
	if n := len(list(f.admin, "actor=eve").Changes); n != 0 {
		t.Fatalf("%d changes of another tenant", n)
	}

	// In resource mode people see changes to what they may read, and their
	// own; the rest is a number, and only where nothing was asked for.
	var access map[string]any
	f.decode(f.call(f.admin, "GET", "/api/iam/settings", nil, 200), &access)
	access["mode"] = "resources"
	f.call(f.admin, "PUT", "/api/iam/settings", access, 200)
	// Up to the problem: what follows changes access, which counts too.
	until := "to=" + url.QueryEscape(problem.Format(time.RFC3339Nano))
	if p := list(f.viewer, until); len(p.Changes) != 0 || p.Hidden != 7 {
		t.Fatalf("a viewer without permissions sees %q, %d hidden", summaries(p), p.Hidden)
	}
	if got := summaries(list(f.operator, until)); got != "Firewall rule created" {
		t.Fatalf("their own: %q", got)
	}
	f.call(f.viewer, "GET", "/api/changes/timeline?server="+f.env, nil, 404)
	f.call(f.viewer, "GET", "/api/changes/related?object=stack:"+billing, nil, 404)
	f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + f.ids["inc-viewer"], "kind": "stack", "target": billing, "level": "read"}, 200)
	p := list(f.viewer, until)
	if got := summaries(p); got != "Stack saved" || p.Hidden != 6 {
		t.Fatalf("a viewer of one Stack sees %q, %d hidden", got, p.Hidden)
	}
	if p = list(f.viewer, "q=secret"); len(p.Changes) != 0 || p.Hidden != 0 {
		t.Fatalf("a filter tells of hidden changes: %+v", p)
	}

	// What Changed: the service map places the Server's other things near
	// the Stack that has a problem.
	inv := f.app.Inventory
	inv.AddSource(inventory.Source{Name: "test:map", Collect: func(context.Context) (inventory.Batch, error) {
		return inventory.Batch{Complete: true, Assets: []inventory.Asset{
			{Key: "stack:" + shop, Kind: "stack", Name: "shop", PermKind: "stack", PermID: shop}, {Key: "stack:" + billing, Kind: "stack", Name: "billing", PermKind: "stack", PermID: billing},
			{Key: "website:shop", Kind: "website", Name: "shop site", PermKind: "manual"},
		}, Edges: []inventory.Edge{{From: "stack:" + shop, To: "stack:" + billing, Type: inventory.DependsOn}, {From: "website:shop", To: "stack:" + shop, Type: inventory.RoutesTo}}}, nil
	}})
	if err := inv.CollectAll(ctx); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE inventory_changes SET at=at-interval '3 days'`)
	at := url.QueryEscape(problem.Format(time.RFC3339Nano))
	related := func(c *http.Client, query string) changes.Related {
		t.Helper()
		var r changes.Related
		f.decode(f.call(c, "GET", "/api/changes/related?at="+at+"&"+query, nil, 200), &r)
		return r
	}
	r := related(f.admin, "object=stack:"+shop)
	if !r.Mapped || r.Minutes != 120 || len(r.Changes) < 2 || r.Changes[0].Summary != "Compose deployed: shop · prod" || r.Changes[0].Distance != 0 || r.Changes[0].MinutesBefore != 10 {
		t.Fatalf("related %+v", r)
	}
	if i := slices.IndexFunc(r.Changes, func(c changes.RelatedChange) bool { return c.Summary == "Stack saved" }); i < 1 || r.Changes[i].Distance != 1 || r.Changes[i].Why != "1 step away on the service map, 20 minutes before" {
		t.Fatalf("the Stack it depends on: %+v", r.Changes)
	}
	if slices.ContainsFunc(r.Changes, func(c changes.RelatedChange) bool {
		return c.Area == changes.AreaSecrets || c.Area == changes.AreaFirewall
	}) || r.Others < 2 {
		t.Fatalf("changes elsewhere are called near: %+v", r)
	}
	if r = related(f.admin, "minutes=15&object=stack:"+shop); len(r.Changes) != 1 {
		t.Fatalf("15 minutes: %+v", r.Changes)
	}
	// The viewer reads billing: its own change, and a count for the deploy
	// of the Stack that depends on it.
	if r = related(f.viewer, "object=stack:"+billing+"&object=stack:"+shop); len(r.Changes) != 1 || r.Changes[0].Summary != "Stack saved" || r.Hidden < 1 {
		t.Fatalf("a viewer's related changes: %+v", r)
	}
	for _, bad := range []string{"", "object=stack", "object=secret:" + shop, "object=stack:" + shop + "&minutes=1", "object=stack:" + shop + "&at=x"} {
		f.call(f.admin, "GET", "/api/changes/related?"+bad, nil, 400)
	}

	// Chart markers read the same view, as the person.
	marks := func(c *http.Client) string {
		return string(f.call(c, "POST", "/api/observe/query", map[string]any{"from": "now-2h", "to": "now", "queries": []any{map[string]any{"refId": "A",
			"datasource": map[string]string{"uid": "wmi-annotations"}, "type": "changes", "stack": "billing"}}}, 200))
	}
	if got := marks(f.admin); !strings.Contains(got, "Stack saved") || strings.Contains(got, "shop") || strings.Contains(got, secret) {
		t.Fatalf("markers %s", got)
	}

	// Settings: read by everyone, changed by administrators, audited.
	settings := changes.TimelineSettings{}
	f.decode(f.call(f.viewer, "GET", "/api/changes/timeline/settings", nil, 200), &settings)
	if settings.LookbackMinutes != 120 || settings.Notify {
		t.Fatalf("defaults %+v", settings)
	}
	f.call(f.viewer, "PUT", "/api/changes/timeline/settings", settings, 403)
	for _, bad := range []changes.TimelineSettings{{LookbackMinutes: 4, Depth: 2, NotifyCount: 3}, {LookbackMinutes: 60, Depth: 5, NotifyCount: 3}, {LookbackMinutes: 60, Depth: 2, NotifyCount: 9}} {
		f.call(f.admin, "PUT", "/api/changes/timeline/settings", bad, 400)
	}

	// Notifications add the top changes only when the settings say so.
	got := make(chan string, 10)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- string(b)
	}))
	defer hook.Close()
	f.call(f.admin, "POST", "/api/alerters", map[string]any{"name": "chat", "kind": "slack", "enabled": true, "destination": map[string]any{"url": hook.URL}, "types": []string{}, "minLevel": "info"}, 200)
	raise := func(key string) string {
		t.Helper()
		if err := f.app.Alerts.Raise(ctx, alerts.Event{Key: key, Type: alerts.StackState, Level: "critical", EnvironmentID: f.env, ResourceKind: "stack", ResourceID: shop, ResourceName: "shop", Title: key + " is down"}); err != nil {
			t.Fatal(err)
		}
		if err := f.app.Alerts.Deliver(ctx); err != nil {
			t.Fatal(err)
		}
		for {
			select {
			case b := <-got:
				if strings.Contains(b, key+" is down") {
					var m struct{ Text string }
					_ = json.Unmarshal([]byte(b), &m)
					return m.Text
				}
			case <-time.After(10 * time.Second):
				t.Fatal("no notification")
			}
		}
	}
	if text := raise("first"); strings.Contains(text, "related changes") {
		t.Fatalf("changes without being asked for: %s", text)
	}
	f.call(f.admin, "PUT", "/api/changes/timeline/settings", changes.TimelineSettings{LookbackMinutes: 120, Depth: 2, Notify: true, NotifyCount: 1}, 200)
	text := raise("second")
	if !strings.Contains(text, "Likely related changes:\n- Compose deployed: shop · prod (on this object, ") || strings.Contains(text, "Stack saved") || strings.Contains(text, secret) {
		t.Fatalf("notification %s", text)
	}
	var audited int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='change.timeline.settings'`).Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("settings audited %d times: %v", audited, err)
	}
	// A person is told only what they may read, a channel never what only
	// administrators see.
	objects := []string{"stack:" + shop, "stack:" + billing}
	if top := f.app.Changes.Top(ctx, f.ids["inc-viewer"], objects, problem); len(top) != 1 || !strings.HasPrefix(top[0], "Stack saved") {
		t.Fatalf("the viewer is told %q", top)
	}
	if top := f.app.Changes.Top(ctx, platform.ID(), objects, problem); len(top) != 0 {
		t.Fatalf("an unknown person is told %q", top)
	}

	// A large trail: most of it is not changes, and the page still reads
	// through the index of the ones that are.
	exec(`INSERT INTO audit(actor,action,resource,outcome,category,created_at) SELECT 'load','GET /api/things','x','success','request',now()-make_interval(secs => n) FROM generate_series(1,60000) n`)
	exec(`INSERT INTO audit(actor,action,resource,outcome,category,created_at) SELECT 'load','stack.save','stack:'||$1::text,'success','change',now()-interval '2 days'-make_interval(secs => n) FROM generate_series(1,3000) n`, shop)
	exec(`ANALYZE audit`)
	plan := ""
	rows, err := db.Query(ctx, `EXPLAIN `+changes.AuditQuery, ago(180), problem, 1, 401)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var line string
		if err = rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan += line + "\n"
	}
	rows.Close()
	if !strings.Contains(plan, "audit_changes") || strings.Contains(plan, "Seq Scan") {
		t.Fatalf("the timeline reads the whole trail:\n%s", plan)
	}
	// Pages move on through more changes than one read covers, each a
	// bounded number of queries.
	seen, before := 0, ""
	from := url.QueryEscape(time.Now().Add(-72 * time.Hour).UTC().Format(time.RFC3339))
	for range 20 {
		reads := f.app.Changes.SourceReads.Load()
		p := list(f.admin, "limit=500&actor=load&from="+from+"&before="+url.QueryEscape(before))
		if n := f.app.Changes.SourceReads.Load() - reads; n > changes.MaxReads {
			t.Fatalf("one page took %d reads, more than %d", n, changes.MaxReads)
		}
		seen += len(p.Changes)
		if before = p.Next; before == "" {
			break
		}
	}
	if seen != 3000 {
		t.Fatalf("read %d of 3000 changes", seen)
	}
}
