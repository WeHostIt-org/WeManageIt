package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestInventoryRestrictedFolders: a workspace item in a restricted folder
// is not in any Inventory response for a member who may not read it (the
// list, an asset, lookup, health, relationships and the service map of a
// visible neighbour, impact and the exports), and is for one who may.
func TestInventoryRestrictedFolders(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	core := newInstance(t, ctx, raw, "", "invfolders", 53)
	call, db := core.call, core.db
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	call(root, "POST", "/api/users", map[string]string{"username": "vera", "password": "vera-password", "role": "viewer"}, 201)
	vera := core.login(t, "vera")
	var veraID, rootID string
	db.QueryRow(ctx, `SELECT id::text FROM users WHERE username='vera'`).Scan(&veraID)
	db.QueryRow(ctx, `SELECT id::text FROM users WHERE username='root'`).Scan(&rootID)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	// Every canary name is something vera must never see.
	canary := "cnry" + strings.ReplaceAll(platform.ID(), "-", "")[:8]
	team, folder := platform.ID(), platform.ID()
	exec(`INSERT INTO workspaces(id,name) VALUES($1,'Team')`, team)
	exec(`INSERT INTO workspace_members(workspace_id,user_id,role,added_by) VALUES($1,$2,'viewer','root')`, team, veraID)
	exec(`INSERT INTO workspace_folders(id,workspace_id,name,restricted) VALUES($1,$2,'Locked',true)`, folder, team)
	open, locked, resource, route := platform.ID(), platform.ID(), platform.ID(), platform.ID()
	exec(`INSERT INTO actions(id,name,script,workspace_id) VALUES($1,'open-action','',$2)`, open, team)
	exec(`INSERT INTO actions(id,name,script,workspace_id,folder_id) VALUES($1,$2,'',$3,$4)`, locked, canary+"-action", team, folder)
	exec(`INSERT INTO connection_resources(id,workspace_id,folder_id,name,type) VALUES($1,$2,$3,$4,'postgres')`, resource, team, folder, canary+"-resource")
	// A route vera can read runs the hidden Action: its relationships and
	// the service map must not name it.
	exec(`INSERT INTO http_routes(id,workspace_id,name,method,path,kind,action_id,owner_id) VALUES($1,$2,'open-route','POST','/hooks/open','run',$3,$4)`, route, team, locked, rootID)
	if err := core.app.Inventory.CollectAll(ctx); err != nil {
		t.Fatal(err)
	}
	var routeID, lockedID string
	db.QueryRow(ctx, `SELECT id::text FROM inventory_assets WHERE key=$1`, "http-route:"+route).Scan(&routeID)
	db.QueryRow(ctx, `SELECT id::text FROM inventory_assets WHERE key=$1`, "action:"+locked).Scan(&lockedID)
	if routeID == "" || lockedID == "" {
		t.Fatal("the route or the Action was not collected")
	}
	var edge bool
	db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM inventory_edges WHERE from_id::text=$1 AND to_id::text=$2 AND state='active')`, routeID, lockedID).Scan(&edge)
	if !edge {
		t.Fatal("the route's edge to its Action was not collected")
	}

	reads := []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/inventory/assets", nil},
		{"GET", "/api/inventory/assets?state=any", nil},
		{"GET", "/api/inventory/assets?q=" + canary, nil},
		{"GET", "/api/inventory/assets/" + routeID, nil},
		{"GET", "/api/inventory/assets/" + routeID + "/relationships?depth=4", nil},
		{"GET", "/api/inventory/assets/" + routeID + "/relationships?depth=2&direction=out", nil},
		{"GET", "/api/inventory/assets/" + routeID + "/history", nil},
		{"GET", "/api/inventory/assets/" + routeID + "/timeline", nil},
		{"GET", "/api/inventory/graph", nil},
		{"GET", "/api/inventory/graph?focus=" + routeID + "&depth=4", nil},
		{"GET", "/api/inventory/health?ids=" + routeID + "," + lockedID, nil},
		{"POST", "/api/inventory/impact", map[string]any{"targets": []string{routeID}, "operation": "delete"}},
		{"GET", "/api/inventory/export?format=json", nil},
		{"GET", "/api/inventory/export?format=json&what=graph", nil},
		{"GET", "/api/inventory/export?format=csv", nil},
	}
	body := func(c *http.Client, method, p string, in any) string {
		t.Helper()
		return string(call(c, method, p, in, 200))
	}
	// Root sees both hidden items, so the check below means something.
	all := ""
	for _, r := range reads {
		all += body(root, r.method, r.path, r.body)
	}
	for _, want := range []string{canary + "-action", canary + "-resource"} {
		if !strings.Contains(all, want) {
			t.Fatalf("root does not see %s", want)
		}
	}
	for _, r := range reads {
		if got := body(vera, r.method, r.path, r.body); strings.Contains(got, canary) || strings.Contains(got, lockedID) || strings.Contains(got, locked) {
			t.Errorf("%s %s shows vera a hidden item: %s", r.method, r.path, got)
		}
	}
	if got := body(vera, "GET", "/api/inventory/assets/"+routeID, nil); !strings.Contains(got, "open-route") {
		t.Fatalf("vera cannot read the route: %s", got)
	}
	for _, p := range []string{"/api/inventory/assets/" + lockedID, "/api/inventory/assets/action:" + locked, "/api/inventory/lookup?key=" + url.QueryEscape("action:"+locked),
		"/api/inventory/assets/" + lockedID + "/relationships", "/api/inventory/assets/" + lockedID + "/history"} {
		call(vera, "GET", p, nil, 404)
	}
	var page struct {
		Items []struct{ Name string }
	}
	json.Unmarshal(call(vera, "GET", "/api/inventory/assets", nil, 200), &page)
	seen := map[string]bool{}
	for _, a := range page.Items {
		seen[a.Name] = true
	}
	if !seen["open-action"] {
		t.Fatalf("vera does not see her workspace's Action: %v", seen)
	}

	// A permission on the folder lets her read them again.
	exec(`INSERT INTO workspace_permissions(id,workspace_id,target_kind,target_id,principal,level,created_by) VALUES($1,$2,'folder',$3,$4,'read','root')`,
		platform.ID(), team, folder, "user:"+veraID)
	got := body(vera, "GET", "/api/inventory/assets", nil)
	for _, want := range []string{canary + "-action", canary + "-resource"} {
		if !strings.Contains(got, want) {
			t.Fatalf("vera, granted the folder, does not see %s", want)
		}
	}
	call(vera, "GET", "/api/inventory/assets/"+lockedID, nil, 200)
}
