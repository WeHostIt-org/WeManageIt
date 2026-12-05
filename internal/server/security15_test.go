package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// TestWorkspaceAuthorization covers security workstream 15: a request
// raised by a workspace role runs as administrator, so the flow editor's
// check and test, shared values and Docker servers, app access and tables,
// what Schedules run as their owner, remediation approvals, approval
// groups and links, guest invitations, run output, flow restarts and the
// trash all check the caller's own access.
func TestWorkspaceAuthorization(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "sec15_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{15}, 32))
	app, err := New(db, vault, "setup", t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	client := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Jar: jar}
	}
	send := func(c *http.Client, method, path string, body any) (int, []byte) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		return res.StatusCode, data
	}
	call := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		status, data := send(c, method, path, body)
		if status != want {
			t.Fatalf("%s %s: %d %s", method, path, status, data)
		}
		return data
	}
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	admin := client()
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password-1", "setupToken": "setup"}, 200)
	people, ids := map[string]*http.Client{}, map[string]string{}
	for _, name := range []string{"dana", "eve", "oscar", "ada", "gina"} {
		ids[name] = id(call(admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password-1", "role": "viewer"}, 201))
	}
	// ada is an administrator without super administration; gina a guest.
	db.Exec(ctx, `UPDATE users SET role='admin' WHERE username='ada'`)
	db.Exec(ctx, `UPDATE users SET kind='guest' WHERE username='gina'`)
	for _, name := range []string{"dana", "eve", "oscar", "ada"} {
		people[name] = client()
		call(people[name], "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-password-1"}, 200)
	}
	dana, eve, oscar, ada := people["dana"], people["eve"], people["oscar"], people["ada"]
	wsA := id(call(admin, "POST", "/api/workspaces", map[string]any{"name": "Alpha"}, 200))
	wsB := id(call(admin, "POST", "/api/workspaces", map[string]any{"name": "Beta"}, 200))
	join := func(ws, name, role string) {
		t.Helper()
		call(admin, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": name, "role": role}, 200)
		var invites []struct{ ID string }
		json.Unmarshal(call(people[name], "GET", "/api/invitations", nil, 200), &invites)
		call(people[name], "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	}
	join(wsA, "dana", "developer")
	join(wsB, "eve", "developer")
	join(wsA, "oscar", "operator")
	// Guests use the apps that admit them; they never join workspaces.
	call(admin, "POST", "/api/workspaces/"+wsA+"/invitations", map[string]string{"username": "gina", "role": "viewer"}, 409)

	// --- C3: the flow editor's check and test take the caller's own role ---
	def := map[string]any{"value": map[string]any{"modules": []any{
		map[string]any{"id": "a", "value": map[string]any{"type": "rawscript", "language": "deno", "content": "export function main() { return 1; }"}}}}}
	call(eve, "POST", "/api/flows/test", map[string]any{"workspaceId": wsA, "definition": def}, 403)
	call(eve, "POST", "/api/flows/check", map[string]any{"workspaceId": wsA, "definition": def}, 403)
	call(oscar, "POST", "/api/flows/test", map[string]any{"workspaceId": wsA, "definition": def}, 403)
	flow := id(call(dana, "POST", "/api/flows", map[string]any{"workspaceId": wsA, "name": "pipe", "definition": def}, 200))
	call(eve, "POST", "/api/flows/test", map[string]any{"flowId": flow, "definition": def}, 403)
	call(eve, "POST", "/api/flows/test", map[string]any{"workspaceId": wsB, "flowId": flow, "definition": def}, 403)
	call(eve, "POST", "/api/flows/check", map[string]any{"workspaceId": wsB, "flowId": flow, "definition": def}, 403)
	call(dana, "POST", "/api/flows/check", map[string]any{"flowId": flow, "definition": def}, 200)
	testJob := id(call(dana, "POST", "/api/flows/test", map[string]any{"workspaceId": wsA, "definition": def}, 202))
	var delegation string
	db.QueryRow(ctx, `SELECT delegation FROM jobs WHERE id::text=$1`, testJob).Scan(&delegation)
	if delegation != "workspace:"+wsA+":developer" {
		t.Fatalf("test run delegation %q", delegation)
	}
	// A restricted folder keeps its flows from developers it does not name.
	folder := id(call(admin, "POST", "/api/workspaces/"+wsA+"/folders", map[string]any{"name": "Locked", "restricted": true}, 200))
	call(admin, "PUT", "/api/workspaces/"+wsA+"/items/flow/"+flow+"/folder", map[string]any{"folderId": folder}, 200)
	call(dana, "POST", "/api/flows/test", map[string]any{"flowId": flow, "definition": def}, 403)
	call(admin, "PUT", "/api/workspaces/"+wsA+"/items/flow/"+flow+"/folder", map[string]any{"folderId": nil}, 200)

	// --- H11: shared values are scoped to workspaces ---
	call(admin, "PUT", "/api/stack-values/DB_A", map[string]any{"value": "postgres://a", "secret": true}, 200)
	sqlAction := map[string]any{"workspaceId": wsA, "name": "query", "runtime": "sql", "settings": map[string]any{"connection": "DB_A", "dialect": "postgresql"}, "script": "SELECT 1"}
	if _, body := send(dana, "POST", "/api/actions", sqlAction); !strings.Contains(string(body), "may not use the shared value DB_A") {
		t.Fatalf("unscoped secret: %s", body)
	}
	var shared struct {
		Names   []string
		Version int
	}
	json.Unmarshal(call(dana, "GET", "/api/workspaces/"+wsA+"/shared-values", nil, 200), &shared)
	call(dana, "PUT", "/api/workspaces/"+wsA+"/shared-values", map[string]any{"names": []string{"DB_A"}, "version": shared.Version}, 403)
	call(admin, "PUT", "/api/workspaces/"+wsA+"/shared-values", map[string]any{"names": []string{"DB_A", "bad name"}, "version": shared.Version}, 400)
	call(admin, "PUT", "/api/workspaces/"+wsA+"/shared-values", map[string]any{"names": []string{"DB_A"}, "version": shared.Version}, 200)
	call(dana, "POST", "/api/actions", sqlAction, 200)
	sqlAction["workspaceId"] = wsB
	call(eve, "POST", "/api/actions", sqlAction, 400)
	// Administrators acting as themselves bind any shared value.
	call(admin, "POST", "/api/actions", sqlAction, 200)

	// --- H12: who may use an app is published by deploying it ---
	appIn := map[string]any{"workspaceId": wsA, "name": "Shop", "path": "shop", "framework": "react", "access": "anonymous"}
	call(dana, "POST", "/api/apps", appIn, 403)
	appIn["access"] = "members"
	var shop struct {
		ID      string
		Version int
	}
	json.Unmarshal(call(dana, "POST", "/api/apps", appIn, 200), &shop)
	edit := map[string]any{"name": "Shop", "path": "shop", "access": "anonymous", "version": shop.Version}
	call(dana, "PUT", "/api/apps/"+shop.ID, edit, 403)
	edit["access"] = "members"
	edit["tables"] = []map[string]any{{"name": "orders", "connection": "DB_B", "table": "orders"}}
	call(dana, "PUT", "/api/apps/"+shop.ID, edit, 403)
	edit["tables"] = []map[string]any{{"name": "orders", "connection": "DB_A", "table": "orders"}}
	json.Unmarshal(call(dana, "PUT", "/api/apps/"+shop.ID, edit, 200), &shop)
	json.Unmarshal(call(admin, "PUT", "/api/apps/"+shop.ID, map[string]any{"name": "Shop", "path": "shop", "access": "anonymous", "tables": edit["tables"], "version": shop.Version}, 200), &shop)
	call(admin, "PUT", "/api/apps/settings", map[string]any{"anonymous": true}, 200)
	// The deployed build still admits members only, and has no tables.
	build := platform.ID()
	db.Exec(ctx, `INSERT INTO app_builds(id,app_id,version,state,created_by,access,settings,tables) VALUES($1,$2,1,'succeeded','root','members','{}','[]')`, build, shop.ID)
	db.Exec(ctx, `UPDATE apps SET deployed_build=$2 WHERE id::text=$1`, shop.ID, build)
	call(&http.Client{}, "GET", "/app-api/shop/info", nil, 401)
	if _, body := send(dana, "POST", "/app-api/shop/tables/orders", map[string]any{"action": "select"}); !strings.Contains(string(body), "no table named orders") {
		t.Fatalf("tables not from the build: %s", body)
	}
	db.Exec(ctx, `UPDATE app_builds SET access='anonymous' WHERE id=$1`, build)
	call(&http.Client{}, "GET", "/app-api/shop/info", nil, 200)
	// With public apps restricted, guests are refused like anyone.
	var rules map[string]any
	json.Unmarshal(call(admin, "GET", "/api/workspaces/"+wsA+"/delivery", nil, 200), &rules)
	rules["restrictPublicApps"] = true
	call(admin, "PUT", "/api/workspaces/"+wsA+"/delivery", rules, 200)
	if _, body := send(admin, "PUT", "/api/apps/"+shop.ID, map[string]any{"name": "Shop", "path": "shop", "access": "guests", "settings": map[string]any{"guestProviders": []string{platform.ID()}}, "version": shop.Version}); !strings.Contains(string(body), "guests") {
		t.Fatalf("guests app in a restricted workspace: %s", body)
	}

	// --- H13: administrators' runs need administrators' code ---
	var root platform.User
	db.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE username='root'`).Scan(&root.ID, &root.Username, &root.Role)
	job := id(call(dana, "POST", "/api/actions", map[string]any{"workspaceId": wsA, "name": "nightly", "script": "export function main() { return 1; }\n"}, 200))
	starts := func(start actions.Starter) error {
		t.Helper()
		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		_, _, err = start(ctx, tx, root, true)
		return err
	}
	start, _, err := app.Actions.PrepareScheduled(ctx, job, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var unreviewed actions.UnreviewedError
	if err = starts(start); !errors.As(err, &unreviewed) || unreviewed.Editor != "dana" {
		t.Fatalf("dana's Action ran as root: %v", err)
	}
	flowStart, _, err := app.Flows.PrepareScheduled(ctx, flow, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = starts(flowStart); !errors.As(err, &unreviewed) {
		t.Fatalf("dana's Flow ran as root: %v", err)
	}
	var nightly struct{ Version int }
	json.Unmarshal(call(admin, "GET", "/api/actions/"+job, nil, 200), &nightly)
	call(admin, "PUT", "/api/actions/"+job, map[string]any{"name": "nightly", "script": "export function main() { return 1; }\n", "version": nightly.Version}, 200)
	if start, _, err = app.Actions.PrepareScheduled(ctx, job, nil, false); err != nil {
		t.Fatal(err)
	}
	if err = starts(start); err != nil {
		t.Fatalf("reviewed Action: %v", err)
	}

	// --- Approvals: separated remediation, groups kept, links withheld ---
	type approval struct {
		ID         string
		CanRespond bool
		Why        string
		URLs       *approvals.URLs
	}
	get := func(c *http.Client, id string) approval {
		t.Helper()
		var a approval
		json.Unmarshal(call(c, "GET", "/api/approvals/"+id, nil, 200), &a)
		return a
	}
	plan, err := app.Flows.Approvals.Open(ctx, approvals.Request{WorkspaceID: wsA, Kind: "remediation", RunID: platform.ID(), Key: "plan", Title: "Plan",
		RequireAuth: true, Roles: []string{"admin"}, StartedBy: root})
	if err != nil {
		t.Fatal(err)
	}
	if a := get(ada, plan.ID); !a.CanRespond {
		t.Fatalf("without separation ada answers: %+v", a)
	}
	db.Exec(ctx, `UPDATE iam_settings SET separate_duties=true`)
	// Access settings are cached for five seconds.
	time.Sleep(5100 * time.Millisecond)
	if a := get(ada, plan.ID); a.CanRespond || !strings.Contains(a.Why, "Remediation approval") {
		t.Fatalf("separated remediation approval: %+v", a)
	}
	call(ada, "POST", "/api/approvals/"+plan.ID+"/approve", map[string]any{}, 403)
	if a := get(admin, plan.ID); !a.CanRespond || a.URLs != nil {
		t.Fatalf("super administrator: %+v", a)
	}
	db.Exec(ctx, `UPDATE iam_settings SET separate_duties=false`)
	group := id(call(admin, "POST", "/api/workspaces/"+wsA+"/groups", map[string]any{"name": "release", "members": []string{ids["dana"]}}, 200))
	gate, err := app.Flows.Approvals.Open(ctx, approvals.Request{WorkspaceID: wsA, Kind: "flow", RunID: platform.ID(), Key: "gate", Groups: []string{"release"}, StartedBy: root})
	if err != nil {
		t.Fatal(err)
	}
	call(admin, "PUT", "/api/workspaces/"+wsA+"/groups/"+group, map[string]any{"name": "release", "members": []string{ids["dana"], ids["oscar"]}, "version": 1}, 200)
	if a := get(oscar, gate.ID); a.CanRespond {
		t.Fatalf("joined the group after it opened: %+v", a)
	}
	if a := get(dana, gate.ID); !a.CanRespond || a.URLs != nil {
		t.Fatalf("group member: %+v", a)
	}
	open, err := app.Flows.Approvals.Open(ctx, approvals.Request{WorkspaceID: wsA, Kind: "flow", RunID: platform.ID(), Key: "open", StartedBy: root})
	if err != nil {
		t.Fatal(err)
	}
	if a := get(dana, open.ID); a.URLs == nil || !strings.Contains(a.URLs.Resume, "token=") {
		t.Fatalf("token links of an open approval: %+v", a)
	}

	// --- Lows ---
	// Restarting a test run would run the editor's definition for real.
	db.Exec(ctx, `UPDATE jobs SET state='failed',finished_at=now() WHERE id::text=$1`, testJob)
	db.Exec(ctx, `INSERT INTO flow_runs(job_id,flow_id,test,definition) VALUES($1,$2,true,'')`, testJob, platform.ID())
	if _, body := send(admin, "POST", "/api/flow-runs/"+testJob+"/restart", map[string]any{"from": "a"}); !strings.Contains(string(body), "Test runs cannot be restarted") {
		t.Fatalf("restart of a test run: %s", body)
	}
	// A restricted folder's runs are hidden like its items.
	run := id(call(admin, "POST", "/api/actions/"+job+"/run", map[string]any{"version": nightly.Version + 1}, 202))
	call(oscar, "GET", "/api/workspaces/"+wsA+"/runs/"+run, nil, 200)
	call(admin, "PUT", "/api/workspaces/"+wsA+"/items/action/"+job+"/folder", map[string]any{"folderId": folder}, 200)
	call(oscar, "GET", "/api/workspaces/"+wsA+"/runs/"+run, nil, 404)
	// Restoring into a protected workspace goes through its protection.
	gone := id(call(admin, "POST", "/api/actions", map[string]any{"workspaceId": wsB, "name": "old", "script": "export function main() { return 1; }\n"}, 200))
	call(admin, "DELETE", "/api/actions/"+gone, map[string]any{"version": 1}, 200)
	var trash []struct{ ID string }
	json.Unmarshal(call(admin, "GET", "/api/workspaces/"+wsB+"/trash", nil, 200), &trash)
	json.Unmarshal(call(admin, "GET", "/api/workspaces/"+wsB+"/delivery", nil, 200), &rules)
	rules["protected"] = true
	call(admin, "PUT", "/api/workspaces/"+wsB+"/delivery", rules, 200)
	if len(trash) != 1 {
		t.Fatalf("trash %+v", trash)
	}
	call(admin, "POST", "/api/workspaces/"+wsB+"/trash/"+trash[0].ID+"/restore", nil, 403)
	call(admin, "DELETE", "/api/workspaces/"+wsB+"/trash/"+trash[0].ID, nil, 403)
}
