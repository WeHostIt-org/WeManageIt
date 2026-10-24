package server

import (
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// TestGrantsDoNotRevealTheServer covers resource mode for someone holding
// permissions on a stack, a backup policy, a build, a checkout and a
// monitor, but not on the server they are on: no response names that
// server or gives its ID.
func TestGrantsDoNotRevealTheServer(t *testing.T) {
	f := newInfraFixture(t, "serverleak", newFakeEngine())
	const canary = "canary-hidden-web-01"
	hidden := f.addEngine(canary, f.engine.URL)
	db := f.app.Jobs.DB

	var stack struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/stacks", map[string]any{"environmentId": hidden, "name": "shop", "definition": "services:\n  web:\n    image: nginx:1.27\n"}, 200), &stack)
	var monitor struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/uptime/monitors", map[string]any{"name": "web up", "type": "server", "intervalSeconds": 60,
		"resource": map[string]any{"kind": "server", "environmentId": hidden, "label": canary}}, 200), &monitor)

	viewer := f.user("leak-viewer", "viewer")
	var users []struct{ ID, Username string }
	f.decode(f.call(f.admin, "GET", "/api/users", nil, 200), &users)
	var viewerID, adminID string
	for _, u := range users {
		switch u.Username {
		case "leak-viewer":
			viewerID = u.ID
		case "infra-admin":
			adminID = u.ID
		}
	}
	policy, build, checkout, repository := platform.ID(), platform.ID(), platform.ID(), platform.ID()
	for _, seed := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO backup_policies(id,name,environment_id,enabled,definition,owner_id) VALUES($1,'shop nightly',$2,true,'{}',$3)`, []any{policy, hidden, adminID}},
		{`INSERT INTO builds(id,name,environment_id,source,image,owner_id) VALUES($1,'shop-image',$2,'inline','shop',$3)`, []any{build, hidden, adminID}},
		{`INSERT INTO git_repositories(id,name,url,provider,branch,commit_pin,compose_path,project,owner_id) VALUES($1,'infra','https://git.example.com/infra.git','generic','main','','','',$2)`, []any{repository, adminID}},
		{`INSERT INTO checkouts(id,name,repository_id,environment_id,owner_id) VALUES($1,'shop-src',$2,$3,$4)`, []any{checkout, repository, hidden, adminID}},
		{`INSERT INTO alerts(key,type,level,environment_id,resource_kind,resource_id,resource_name,title,started_at) VALUES
 ('stack:leak','stack_state','warning',$1,'stack',$2,'shop','Stack shop is partly down on '||$3,now())`, []any{hidden, stack.ID, canary}},
		{`INSERT INTO monitoring_alerts(environment_id,resource,level,value,threshold) VALUES($1,'cpu','critical',99,90)`, []any{hidden}},
	} {
		if _, err := db.Exec(f.ctx, seed.sql, seed.args...); err != nil {
			t.Fatal(err)
		}
	}

	var settings map[string]any
	f.decode(f.call(f.admin, "GET", "/api/iam/settings", nil, 200), &settings)
	settings["mode"] = "resources"
	f.call(f.admin, "PUT", "/api/iam/settings", settings, 200)
	for kind, target := range map[string]string{"stack": stack.ID, "backup-policy": policy, "build": build, "checkout": checkout, "uptime-monitor": monitor.ID} {
		level := "read"
		if kind == "stack" {
			level = "execute"
		}
		f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + viewerID, "kind": kind, "target": target, "level": level}, 200)
	}

	clean := func(what string, body []byte, mustContain string) {
		t.Helper()
		if !strings.Contains(string(body), mustContain) {
			t.Errorf("%s does not list %q: %.300s", what, mustContain, body)
		}
		if strings.Contains(string(body), canary) || strings.Contains(string(body), hidden) {
			t.Errorf("%s reveals the server: %.300s", what, body)
		}
	}
	clean("stacks", f.call(viewer, "GET", "/api/stacks", nil, 200), stack.ID)
	clean("stack run", f.call(viewer, "POST", "/api/stacks/"+stack.ID+"/validate", nil, 202), `"label":"shop"`)
	clean("backup policies", f.call(viewer, "GET", "/api/backup-policies", nil, 200), policy)
	clean("backup policy", f.call(viewer, "GET", "/api/backup-policies/"+policy, nil, 200), policy)
	clean("builds", f.call(viewer, "GET", "/api/builds", nil, 200), build)
	clean("checkouts", f.call(viewer, "GET", "/api/checkouts", nil, 200), checkout)
	clean("monitors", f.call(viewer, "GET", "/api/uptime/monitors", nil, 200), monitor.ID)
	clean("monitor", f.call(viewer, "GET", "/api/uptime/monitors/"+monitor.ID, nil, 200), monitor.ID)
	clean("vantage points", f.call(viewer, "GET", "/api/uptime/monitors/"+monitor.ID+"/vantage", nil, 200), "points")
	clean("attention", f.call(viewer, "GET", "/api/attention", nil, 200), "items")
	// Search answers from its index once it is built.
	if err := f.app.Search.Rebuild(f.ctx); err != nil {
		t.Fatal(err)
	}
	clean("search", f.call(viewer, "GET", "/api/search?q=canary", nil, 200), `"groups"`)
	clean("catalog", f.call(viewer, "GET", "/api/resources", nil, 200), "items")

	// Administrators, and anyone who may read the server, still see it.
	if body := f.call(f.admin, "GET", "/api/stacks", nil, 200); !strings.Contains(string(body), hidden) {
		t.Fatalf("admin stacks %s", body)
	}
	if body := f.call(f.admin, "GET", "/api/search?q=canary", nil, 200); !strings.Contains(string(body), canary) {
		t.Fatalf("admin search %s", body)
	}
	if body := f.call(f.admin, "GET", "/api/attention", nil, 200); !strings.Contains(string(body), canary) {
		t.Fatalf("admin attention %s", body)
	}
	f.call(f.admin, "POST", "/api/iam/permissions", map[string]any{"principal": "user:" + viewerID, "kind": "server", "target": hidden, "level": "read"}, 200)
	for path, want := range map[string]string{"/api/stacks": hidden, "/api/backup-policies": canary, "/api/builds": canary, "/api/checkouts": canary, "/api/uptime/monitors": canary, "/api/attention": canary} {
		if body := f.call(viewer, "GET", path, nil, 200); !strings.Contains(string(body), want) {
			t.Fatalf("%s with server read lacks %s: %s", path, want, body)
		}
	}
}
