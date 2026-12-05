package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestWorkspaceRolesAndItemPermissions covers workspace admin, developer,
// operator and viewer roles on Actions, restricted folders, and folder and
// item permissions, through the real authorization of the API.
func TestWorkspaceRolesAndItemPermissions(t *testing.T) {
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
	schema := "wsroles_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{12}, 32))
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
	call := func(c *http.Client, method, path string, body any, want int) []byte {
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
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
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
	people := map[string]*http.Client{}
	ids := map[string]string{}
	for _, name := range []string{"dana", "oscar", "vic", "wes"} {
		ids[name] = id(call(admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password-1", "role": "viewer"}, 201))
		people[name] = client()
		call(people[name], "POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-password-1"}, 200)
	}
	ws := id(call(admin, "POST", "/api/workspaces", map[string]any{"name": "Runbooks"}, 200))
	join := func(name, role string) {
		t.Helper()
		call(admin, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": name, "role": role}, 200)
		var invites []struct{ ID string }
		json.Unmarshal(call(people[name], "GET", "/api/invitations", nil, 200), &invites)
		call(people[name], "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	}
	join("dana", "developer")
	join("oscar", "operator")
	join("vic", "viewer")
	call(admin, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": "wes", "role": "owner"}, 400)
	dana, oscar, vic, wes := people["dana"], people["oscar"], people["vic"], people["wes"]

	// Developers create and edit Actions in their workspace; others do not.
	body := map[string]any{"workspaceId": ws, "name": "rotate", "description": "Rotates logs", "script": "export async function main() { return 1 }\n"}
	call(oscar, "POST", "/api/actions", body, 403)
	call(wes, "POST", "/api/actions", body, 403)
	rotate := id(call(dana, "POST", "/api/actions", body, 200))
	var action struct{ Version int }
	json.Unmarshal(call(dana, "GET", "/api/actions/"+rotate, nil, 200), &action)
	edit := map[string]any{"name": "rotate", "description": "Rotates more logs", "script": "export async function main() { return 2 }\n", "version": action.Version}
	call(oscar, "PUT", "/api/actions/"+rotate, edit, 403)
	call(dana, "PUT", "/api/actions/"+rotate, edit, 200)
	json.Unmarshal(call(dana, "GET", "/api/actions/"+rotate, nil, 200), &action)
	run := map[string]any{"version": action.Version}
	// Operators run; viewers only read; outsiders see nothing.
	call(vic, "POST", "/api/actions/"+rotate+"/run", run, 403)
	var job struct{ ID string }
	json.Unmarshal(call(oscar, "POST", "/api/actions/"+rotate+"/run", run, 202), &job)
	var delegation string
	db.QueryRow(ctx, `SELECT delegation FROM jobs WHERE id=$1`, job.ID).Scan(&delegation)
	if delegation != "action:"+rotate+":execute" {
		t.Fatalf("delegation %q", delegation)
	}
	if ok, err := app.Jobs.Permitted(ctx, job.ID); err != nil || !ok {
		t.Fatalf("operator's run not permitted: %v %v", ok, err)
	}
	call(vic, "GET", "/api/actions/"+rotate, nil, 200)
	call(wes, "GET", "/api/actions/"+rotate, nil, 403)
	var listed []struct{ ID string }
	json.Unmarshal(call(vic, "GET", "/api/actions", nil, 200), &listed)
	if len(listed) != 1 || listed[0].ID != rotate {
		t.Fatalf("viewer list %+v", listed)
	}
	// A restricted folder hides its items from members who are not named.
	var folder struct{ ID string }
	json.Unmarshal(call(admin, "POST", "/api/workspaces/"+ws+"/folders", map[string]any{"name": "Secrets", "restricted": true}, 200), &folder)
	call(dana, "PUT", "/api/workspaces/"+ws+"/items/action/"+rotate+"/folder", map[string]any{"folderId": folder.ID}, 200)
	call(vic, "GET", "/api/actions/"+rotate, nil, 403)
	call(vic, "GET", "/api/workspaces/"+ws+"/items/action/"+rotate, nil, 404)
	call(oscar, "POST", "/api/actions/"+rotate+"/run", run, 403)
	if ok, _ := app.Jobs.Permitted(ctx, job.ID); ok {
		t.Fatal("run still permitted after its folder was restricted")
	}
	var items []struct{ ID string }
	json.Unmarshal(call(vic, "GET", "/api/workspaces/"+ws+"/items", nil, 200), &items)
	if len(items) != 0 {
		t.Fatalf("restricted items listed %+v", items)
	}
	// Folder permissions open it again: run for the operator, read for the
	// viewer through a workspace group.
	call(dana, "POST", "/api/workspaces/"+ws+"/permissions", map[string]any{"targetKind": "folder", "targetId": folder.ID, "principal": "user:" + ids["oscar"], "level": "run"}, 403)
	call(admin, "POST", "/api/workspaces/"+ws+"/permissions", map[string]any{"targetKind": "folder", "targetId": folder.ID, "principal": "user:" + ids["oscar"], "level": "run"}, 200)
	// No worker runs here: finish the first run so the next can queue.
	db.Exec(ctx, `UPDATE jobs SET state='failed',finished_at=now() WHERE id=$1`, job.ID)
	call(oscar, "POST", "/api/actions/"+rotate+"/run", run, 202)
	call(oscar, "PUT", "/api/actions/"+rotate, edit, 403)
	group := id(call(admin, "POST", "/api/workspaces/"+ws+"/groups", map[string]any{"name": "Readers", "members": []string{ids["vic"]}}, 200))
	call(admin, "POST", "/api/workspaces/"+ws+"/permissions", map[string]any{"targetKind": "action", "targetId": rotate, "principal": "group:" + group, "level": "read"}, 200)
	call(vic, "GET", "/api/actions/"+rotate, nil, 200)
	call(admin, "POST", "/api/workspaces/"+ws+"/permissions", map[string]any{"targetKind": "action", "targetId": rotate, "principal": "user:" + ids["wes"], "level": "read"}, 400)
	var perms []struct{ ID, TargetName, PrincipalName, Level string }
	json.Unmarshal(call(vic, "GET", "/api/workspaces/"+ws+"/permissions", nil, 200), &perms)
	if len(perms) != 2 || perms[0].TargetName != "Secrets" || perms[0].PrincipalName != "oscar" || perms[1].PrincipalName != "Readers" {
		t.Fatalf("%+v", perms)
	}
	call(admin, "DELETE", "/api/workspaces/"+ws+"/permissions/"+perms[1].ID, nil, 200)
	call(vic, "GET", "/api/actions/"+rotate, nil, 403)
	// Folder owners share their folder without administering the workspace.
	call(admin, "PUT", "/api/workspaces/"+ws+"/folders/"+folder.ID, map[string]any{"name": "Secrets", "restricted": true, "owners": []string{ids["dana"]}, "version": 1}, 200)
	call(dana, "POST", "/api/workspaces/"+ws+"/permissions", map[string]any{"targetKind": "folder", "targetId": folder.ID, "principal": "user:" + ids["vic"], "level": "read"}, 200)
	call(vic, "GET", "/api/actions/"+rotate, nil, 200)
}
