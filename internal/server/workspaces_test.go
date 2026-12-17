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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// TestAutomationWorkspaces covers workspaces end to end: the default
// workspace, names unique per workspace, invitations and roles, read-only
// members, folders with shared owners, the catalog with tags and runs,
// content search limited to visible workspaces, moving items, the trash
// with restore and retention, and co-editing an Action.
func TestAutomationWorkspaces(t *testing.T) {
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
	schema := "workspaces_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{11}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	// Without Deno, Action runs fail quickly; their records are what matter.
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
	}()
	client := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Jar: jar}
	}
	admin, operator, viewer, outsider := client(), client(), client(), client()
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
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "ws-admin", "password": "ws-admin-password", "setupToken": "setup"}, 200)
	users := map[string]string{}
	for _, name := range []string{"ws-operator", "ws-viewer", "ws-outsider"} {
		role := "viewer"
		if name == "ws-operator" {
			role = "operator"
		}
		users[name] = id(call(admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": role}, 201))
	}
	call(operator, "POST", "/api/auth/login", map[string]string{"username": "ws-operator", "password": "ws-operator-password"}, 200)
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "ws-viewer", "password": "ws-viewer-password"}, 200)
	call(outsider, "POST", "/api/auth/login", map[string]string{"username": "ws-outsider", "password": "ws-outsider-password"}, 200)

	type ws struct {
		ID, Name, Role    string
		Version, Items    int
		Default           bool
		TrashDays, Member int
	}
	list := func(c *http.Client) []ws {
		var out []ws
		json.Unmarshal(call(c, "GET", "/api/workspaces", nil, 200), &out)
		return out
	}
	if got := list(admin); len(got) != 1 || !got[0].Default || got[0].ID != workspaces.DefaultID || got[0].Role != "owner" {
		t.Fatalf("default workspace %+v", got)
	}
	if got := list(operator); len(got) != 0 {
		t.Fatalf("non-members see no workspaces: %+v", got)
	}

	// Items without a workspace land in the default one.
	script := func(word string) string {
		return "import { wmi } from \"wmi\";\n// " + word + " old logs\nawait wmi.get(\"/api/jobs\");\n"
	}
	action := func(c *http.Client, workspace, name, body string, want int) string {
		t.Helper()
		return id(call(c, "POST", "/api/actions", map[string]any{"workspaceId": workspace, "name": name, "description": "Keeps disks tidy", "script": body}, want))
	}
	legacy := action(admin, "", "cleanup", script("rotate"), 200)
	var a struct{ WorkspaceID string }
	json.Unmarshal(call(admin, "GET", "/api/actions/"+legacy, nil, 200), &a)
	if a.WorkspaceID != workspaces.DefaultID {
		t.Fatalf("legacy action workspace %q", a.WorkspaceID)
	}

	// A second workspace; names are unique per workspace.
	call(operator, "POST", "/api/workspaces", map[string]any{"name": "Platform Operations"}, 403)
	call(admin, "POST", "/api/workspaces", map[string]any{"name": "Bad/Name"}, 400)
	ops := id(call(admin, "POST", "/api/workspaces", map[string]any{"name": "Platform Operations", "description": "Runbooks", "color": "cyan"}, 200))
	call(admin, "POST", "/api/workspaces", map[string]any{"name": "platform operations"}, 409)
	cleanup := action(admin, ops, "cleanup", script("rotate"), 200)
	action(admin, ops, "cleanup", script("rotate"), 409)
	action(admin, platform.ID(), "elsewhere", script("x"), 400)
	stages := []map[string]any{{"name": "Pull", "steps": []map[string]any{{"action": "image.pull", "targets": []string{platform.ID()}, "image": "alpine:3"}}}}
	deploy := id(call(admin, "POST", "/api/procedures", map[string]any{"workspaceId": ops, "name": "deploy", "description": "Pulls base images", "stages": stages}, 200))
	nightly := id(call(admin, "POST", "/api/schedules", map[string]any{"name": "nightly", "procedureId": deploy, "expression": "0 3 * * *", "timezone": "UTC", "missedPolicy": "skip", "enabled": true}, 200))
	var sched []struct{ ID, WorkspaceID string }
	json.Unmarshal(call(admin, "GET", "/api/schedules?workspace="+ops, nil, 200), &sched)
	if len(sched) != 1 || sched[0].ID != nightly || sched[0].WorkspaceID != ops {
		t.Fatalf("schedules follow their procedure's workspace: %+v", sched)
	}
	var actions []struct{ ID string }
	json.Unmarshal(call(admin, "GET", "/api/actions?workspace="+ops, nil, 200), &actions)
	if len(actions) != 1 || actions[0].ID != cleanup {
		t.Fatalf("workspace filter %+v", actions)
	}

	// Invitations go to existing accounts by exact user name.
	call(viewer, "POST", "/api/workspaces/"+ops+"/invitations", map[string]string{"username": "ws-viewer", "role": "viewer"}, 404)
	call(admin, "POST", "/api/workspaces/"+ops+"/invitations", map[string]string{"username": "ws-admin", "role": "viewer"}, 409)
	call(admin, "POST", "/api/workspaces/"+ops+"/invitations", map[string]string{"username": "nobody", "role": "viewer"}, 404)
	call(admin, "POST", "/api/workspaces/"+ops+"/invitations", map[string]string{"username": "ws-operator", "role": "owner"}, 400)
	call(admin, "POST", "/api/workspaces/"+ops+"/invitations", map[string]string{"username": "ws-operator", "role": "admin"}, 200)
	call(admin, "POST", "/api/workspaces/"+ops+"/invitations", map[string]string{"username": "ws-viewer", "role": "viewer"}, 200)
	var invites []struct{ ID, Workspace, Role string }
	json.Unmarshal(call(viewer, "GET", "/api/invitations", nil, 200), &invites)
	if len(invites) != 1 || invites[0].Workspace != "Platform Operations" || invites[0].Role != "viewer" {
		t.Fatalf("viewer invitations %+v", invites)
	}
	call(outsider, "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 404)
	call(viewer, "POST", "/api/invitations/"+invites[0].ID+"/decline", nil, 200)
	if len(list(viewer)) != 0 {
		t.Fatal("declining does not join")
	}
	call(admin, "POST", "/api/workspaces/"+ops+"/invitations", map[string]string{"username": "ws-viewer", "role": "viewer"}, 200)
	json.Unmarshal(call(viewer, "GET", "/api/invitations", nil, 200), &invites)
	call(viewer, "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	json.Unmarshal(call(operator, "GET", "/api/invitations", nil, 200), &invites)
	call(operator, "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	if got := list(operator); len(got) != 1 || got[0].ID != ops || got[0].Role != "admin" {
		t.Fatalf("operator workspaces %+v", got)
	}
	// An expired invitation cannot be accepted.
	call(admin, "POST", "/api/workspaces/"+ops+"/invitations", map[string]string{"username": "ws-outsider", "role": "viewer"}, 200)
	db.Exec(ctx, `UPDATE workspace_invitations SET expires_at=now()-interval '1 minute'`)
	json.Unmarshal(call(outsider, "GET", "/api/invitations", nil, 200), &invites)
	if len(invites) != 0 {
		t.Fatalf("expired invitations are hidden: %+v", invites)
	}
	var members struct {
		Members     []struct{ UserID, Username, Role string }
		Invitations []struct{ ID string }
	}
	json.Unmarshal(call(viewer, "GET", "/api/workspaces/"+ops+"/members", nil, 200), &members)
	if len(members.Members) != 2 || len(members.Invitations) != 0 {
		t.Fatalf("members as a viewer %+v", members)
	}

	// Non-members cannot tell the workspace exists.
	call(outsider, "GET", "/api/workspaces/"+ops, nil, 404)
	call(outsider, "GET", "/api/workspaces/"+ops+"/items", nil, 404)
	call(outsider, "GET", "/api/workspaces/"+ops+"/items/action/"+cleanup, nil, 404)

	// Viewers read; workspace administrators organize; only administrators
	// change items.
	call(viewer, "POST", "/api/workspaces/"+ops+"/folders", map[string]any{"name": "maintenance"}, 403)
	call(operator, "POST", "/api/workspaces/"+ops+"/folders", map[string]any{"name": "maintenance", "owners": []string{users["ws-outsider"]}}, 400)
	var folder struct {
		ID      string
		Version int
		Owners  []struct{ ID, Username string }
	}
	json.Unmarshal(call(operator, "POST", "/api/workspaces/"+ops+"/folders", map[string]any{"name": "maintenance", "owners": []string{users["ws-viewer"]}}, 200), &folder)
	if len(folder.Owners) != 1 || folder.Owners[0].Username != "ws-viewer" {
		t.Fatalf("folder owners %+v", folder)
	}
	call(operator, "POST", "/api/workspaces/"+ops+"/folders", map[string]any{"name": "Maintenance"}, 409)
	call(viewer, "PUT", "/api/workspaces/"+ops+"/items/action/"+cleanup+"/folder", map[string]any{"folderId": folder.ID}, 403)
	call(operator, "PUT", "/api/workspaces/"+ops+"/items/action/"+cleanup+"/folder", map[string]any{"folderId": folder.ID}, 200)
	call(operator, "PUT", "/api/workspaces/"+ops+"/items/action/"+legacy+"/folder", map[string]any{"folderId": folder.ID}, 404)
	// The folder's owner manages it but cannot delete it while it holds items.
	json.Unmarshal(call(viewer, "PUT", "/api/workspaces/"+ops+"/folders/"+folder.ID, map[string]any{"name": "Maintenance jobs", "owners": []string{users["ws-viewer"], users["ws-operator"]}, "version": folder.Version}, 200), &folder)
	call(viewer, "DELETE", "/api/workspaces/"+ops+"/folders/"+folder.ID, map[string]int{"version": folder.Version}, 409)
	call(viewer, "PUT", "/api/workspaces/"+ops, map[string]any{"name": "Ops"}, 403)
	var opsWS ws
	json.Unmarshal(call(operator, "GET", "/api/workspaces/"+ops, nil, 200), &opsWS)
	json.Unmarshal(call(operator, "PUT", "/api/workspaces/"+ops, map[string]any{"name": "Platform Operations", "description": "Runbooks", "color": "violet", "trashDays": 7, "version": opsWS.Version}, 200), &opsWS)
	if opsWS.TrashDays != 7 || opsWS.Role != "admin" {
		t.Fatalf("settings %+v", opsWS)
	}
	call(operator, "POST", "/api/workspaces/"+ops+"/items/action/"+cleanup+"/move", map[string]any{"workspaceId": workspaces.DefaultID}, 403)
	// People outside the workspace cannot change items (workspace admins,
	// developers and folder owners can; see TestWorkspaceRolesAndItemPermissions).
	call(outsider, "PUT", "/api/actions/"+cleanup, map[string]any{"name": "cleanup", "script": "x", "version": 1}, 403)

	// The catalog with tags, filters and item details.
	call(admin, "PUT", "/api/resources/action/"+cleanup, map[string]any{"description": "", "tags": []string{"disk"}, "links": []any{}}, 200)
	type item struct {
		Kind, ID, Name, Folder, Detail string
		FolderID                       *string
		Tags                           []string
		LastRun                        *struct{ ID, State string }
	}
	items := func(c *http.Client, query string) []item {
		var out []item
		json.Unmarshal(call(c, "GET", "/api/workspaces/"+ops+"/items"+query, nil, 200), &out)
		return out
	}
	all := items(viewer, "")
	if len(all) != 3 || all[0].Name != "cleanup" || all[0].Folder != "Maintenance jobs" || !slices.Equal(all[0].Tags, []string{"disk"}) ||
		all[1].Kind != "procedure" || all[1].Detail != "1 stages" || all[2].Kind != "schedule" || !strings.HasPrefix(all[2].Detail, "0 3 * * * UTC") {
		t.Fatalf("catalog %+v", all)
	}
	if got := items(viewer, "?kind=schedule"); len(got) != 1 || got[0].ID != nightly {
		t.Fatalf("kind filter %+v", got)
	}
	if got := items(viewer, "?folder=none"); len(got) != 2 {
		t.Fatalf("folder filter %+v", got)
	}
	if got := items(viewer, "?tag=disk&q=tidy"); len(got) != 1 || got[0].ID != cleanup {
		t.Fatalf("tag and text filter %+v", got)
	}
	call(viewer, "GET", "/api/workspaces/"+ops+"/items/flow/"+cleanup, nil, 404)

	// Runs: members read them through the workspace, not Executions.
	var job struct{ ID string }
	json.Unmarshal(call(admin, "POST", "/api/actions/"+cleanup+"/run", map[string]any{"version": 1}, 202), &job)
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		var j struct{ State string }
		json.Unmarshal(call(admin, "GET", "/api/jobs/"+job.ID, nil, 200), &j)
		if j.State != "pending" && j.State != "running" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run did not finish")
		}
	}
	var detail struct {
		Script  string
		Version int
		Runs    []struct{ ID, State string }
	}
	json.Unmarshal(call(viewer, "GET", "/api/workspaces/"+ops+"/items/action/"+cleanup, nil, 200), &detail)
	if !strings.Contains(detail.Script, "rotate old logs") || len(detail.Runs) != 1 || detail.Runs[0].ID != job.ID {
		t.Fatalf("item detail %+v", detail)
	}
	var run struct{ ID, Output string }
	json.Unmarshal(call(viewer, "GET", "/api/workspaces/"+ops+"/runs/"+job.ID, nil, 200), &run)
	if run.ID != job.ID || run.Output == "" {
		t.Fatalf("run %+v", run)
	}
	call(viewer, "GET", "/api/jobs/"+job.ID, nil, 403)
	legacyJob := id(call(admin, "POST", "/api/actions/"+legacy+"/run", map[string]any{"version": 1}, 202))
	call(viewer, "GET", "/api/workspaces/"+ops+"/runs/"+legacyJob, nil, 404)
	var sdetail struct {
		Schedule struct{ Procedure, Owner string }
		Stages   []any
	}
	json.Unmarshal(call(viewer, "GET", "/api/workspaces/"+ops+"/items/schedule/"+nightly, nil, 200), &sdetail)
	if sdetail.Schedule.Procedure != "deploy" || sdetail.Schedule.Owner != "ws-admin" {
		t.Fatalf("schedule detail %+v", sdetail)
	}

	// Search reads content in the workspaces you can see.
	type hit struct {
		Workspace, Kind, Name string
		Matches               []struct {
			Field, Snippet string
			Line           int
		}
	}
	search := func(c *http.Client, query string, want int) []hit {
		var out []hit
		json.Unmarshal(call(c, "GET", "/api/workspaces/search?"+query, nil, want), &out)
		return out
	}
	if got := search(viewer, "q=ROTATE", 200); len(got) != 1 || got[0].Workspace != "Platform Operations" || got[0].Matches[0].Field != "script" || got[0].Matches[0].Line != 2 || got[0].Matches[0].Snippet != "// rotate old logs" {
		t.Fatalf("viewer search %+v", got)
	}
	if got := search(admin, "q=rotate", 200); len(got) != 2 {
		t.Fatalf("administrators search every workspace: %+v", got)
	}
	if got := search(admin, "q=alpine&workspace="+ops, 200); len(got) != 1 || got[0].Kind != "procedure" || got[0].Matches[0].Field != "definition" {
		t.Fatalf("definition search %+v", got)
	}
	if got := search(viewer, "q=disk", 200); len(got) != 1 || got[0].Matches[0].Field != "description" || got[0].Matches[1].Field != "tag" {
		t.Fatalf("tag search %+v", got)
	}
	search(viewer, "q=rotate&workspace="+workspaces.DefaultID, 404)
	search(viewer, "q=r", 400)
	if got := search(outsider, "q=rotate", 200); len(got) != 0 {
		t.Fatalf("outsiders find nothing: %+v", got)
	}

	// Moving: names must be free; a Schedule follows its Procedure.
	call(admin, "POST", "/api/workspaces/"+ops+"/items/action/"+cleanup+"/move", map[string]any{"workspaceId": workspaces.DefaultID}, 409)
	call(admin, "POST", "/api/workspaces/"+ops+"/items/schedule/"+nightly+"/move", map[string]any{"workspaceId": workspaces.DefaultID}, 409)
	var moved struct{ Moved []item }
	json.Unmarshal(call(admin, "POST", "/api/workspaces/"+ops+"/items/procedure/"+deploy+"/move", map[string]any{"workspaceId": workspaces.DefaultID}, 200), &moved)
	if len(moved.Moved) != 2 || moved.Moved[1].Kind != "schedule" {
		t.Fatalf("moved %+v", moved)
	}
	json.Unmarshal(call(admin, "POST", "/api/workspaces/"+workspaces.DefaultID+"/items/procedure/"+deploy+"/move", map[string]any{"workspaceId": ops}, 200), &moved)

	// The trash: delete, restore with ID, tags and folder, retention.
	call(admin, "DELETE", "/api/procedures/"+deploy, map[string]int{"version": 1}, 409)
	call(admin, "DELETE", "/api/actions/"+cleanup, map[string]int{"version": 1}, 200)
	type entry struct{ ID, Kind, ItemID, Name, Folder string }
	trash := func() []entry {
		var out []entry
		json.Unmarshal(call(viewer, "GET", "/api/workspaces/"+ops+"/trash", nil, 200), &out)
		return out
	}
	bin := trash()
	if len(bin) != 1 || bin[0].ItemID != cleanup || bin[0].Folder != "Maintenance jobs" {
		t.Fatalf("trash %+v", bin)
	}
	if len(items(viewer, "?kind=action")) != 0 {
		t.Fatal("a deleted action leaves the catalog")
	}
	call(viewer, "POST", "/api/workspaces/"+ops+"/trash/"+bin[0].ID+"/restore", nil, 403)
	call(operator, "POST", "/api/workspaces/"+ops+"/trash/"+bin[0].ID+"/restore", nil, 403)
	// A new Action took the name: restoring needs it back.
	taken := action(admin, ops, "cleanup", script("rotate"), 200)
	call(admin, "POST", "/api/workspaces/"+ops+"/trash/"+bin[0].ID+"/restore", nil, 409)
	call(admin, "PUT", "/api/resources/action/"+taken, map[string]any{"description": "", "tags": []string{"spare"}, "links": []any{}}, 200)
	call(admin, "DELETE", "/api/actions/"+taken, map[string]int{"version": 1}, 200)
	// A snapshot taken before tables had tenant_id (docs/TENANCY.md)
	// still restores, owned by the platform tenant.
	if _, err := db.Exec(ctx, `UPDATE workspace_trash SET data=data-'tenant_id',metadata=metadata-'tenant_id' WHERE id::text=$1`, bin[0].ID); err != nil {
		t.Fatal(err)
	}
	var restored item
	json.Unmarshal(call(admin, "POST", "/api/workspaces/"+ops+"/trash/"+bin[0].ID+"/restore", nil, 200), &restored)
	if restored.ID != cleanup || restored.Folder != "Maintenance jobs" || !slices.Equal(restored.Tags, []string{"disk"}) || restored.LastRun == nil {
		t.Fatalf("restored %+v", restored)
	}
	call(admin, "GET", "/api/actions/"+cleanup, nil, 200)
	var owner int64
	if err := db.QueryRow(ctx, `SELECT tenant_id FROM actions WHERE id::text=$1`, cleanup).Scan(&owner); err != nil || owner != 1 {
		t.Fatalf("restored action's tenant %d %v", owner, err)
	}
	// A Schedule comes back disabled, after its Procedure.
	call(admin, "DELETE", "/api/schedules/"+nightly, map[string]int{"version": 1}, 200)
	call(admin, "DELETE", "/api/procedures/"+deploy, map[string]int{"version": 1}, 200)
	bin = trash()
	find := func(kind string) entry {
		for _, e := range bin {
			if e.Kind == kind {
				return e
			}
		}
		t.Fatalf("no %s in the trash", kind)
		return entry{}
	}
	call(admin, "POST", "/api/workspaces/"+ops+"/trash/"+find("schedule").ID+"/restore", nil, 409)
	call(admin, "POST", "/api/workspaces/"+ops+"/trash/"+find("procedure").ID+"/restore", nil, 200)
	call(admin, "POST", "/api/workspaces/"+ops+"/trash/"+find("schedule").ID+"/restore", nil, 200)
	var enabled bool
	db.QueryRow(ctx, `SELECT enabled FROM schedules WHERE id=$1`, nightly).Scan(&enabled)
	if enabled {
		t.Fatal("restored schedules are disabled")
	}
	// Purging removes tags; retention expires old entries.
	bin = trash()
	call(admin, "DELETE", "/api/workspaces/"+ops+"/trash/"+find("action").ID, nil, 200)
	var tags int
	db.QueryRow(ctx, `SELECT count(*) FROM resource_metadata WHERE kind='action' AND id=$1`, taken).Scan(&tags)
	if tags != 0 {
		t.Fatal("purging removes tags")
	}
	call(admin, "DELETE", "/api/actions/"+cleanup, map[string]int{"version": 1}, 200)
	db.Exec(ctx, `UPDATE workspace_trash SET deleted_at=now()-interval '8 days'`)
	if bin = trash(); len(bin) != 0 {
		t.Fatalf("entries past retention expire: %+v", bin)
	}
	db.QueryRow(ctx, `SELECT count(*) FROM resource_metadata WHERE kind='action' AND id=$1`, cleanup).Scan(&tags)
	if tags != 0 {
		t.Fatal("expired entries lose their tags")
	}

	// Members leave; workspaces must be empty to delete.
	call(outsider, "DELETE", "/api/workspaces/"+ops+"/members/"+users["ws-viewer"], nil, 404)
	call(viewer, "PUT", "/api/workspaces/"+ops+"/members/"+users["ws-operator"], map[string]string{"role": "viewer"}, 403)
	call(operator, "PUT", "/api/workspaces/"+ops+"/members/"+users["ws-viewer"], map[string]string{"role": "admin"}, 200)
	call(viewer, "DELETE", "/api/workspaces/"+ops+"/members/"+users["ws-viewer"], nil, 200)
	json.Unmarshal(call(operator, "GET", "/api/workspaces/"+ops+"/folders", nil, 200), &[]any{})
	var folders []struct{ Owners []struct{ Username string } }
	json.Unmarshal(call(operator, "GET", "/api/workspaces/"+ops+"/folders", nil, 200), &folders)
	if len(folders) != 1 || len(folders[0].Owners) != 1 || folders[0].Owners[0].Username != "ws-operator" {
		t.Fatalf("leaving drops folder ownership: %+v", folders)
	}
	json.Unmarshal(call(admin, "GET", "/api/workspaces/"+ops, nil, 200), &opsWS)
	call(admin, "DELETE", "/api/workspaces/"+ops, map[string]int{"version": opsWS.Version}, 409)
	call(admin, "DELETE", "/api/workspaces/"+workspaces.DefaultID, map[string]int{"version": 1}, 409)
	spare := id(call(admin, "POST", "/api/workspaces", map[string]any{"name": "Spare"}, 200))
	call(admin, "DELETE", "/api/workspaces/"+spare, map[string]int{"version": 1}, 200)

	// Co-editing an Action: the first editor seeds, later ones receive the
	// room's updates, saves are announced, and old updates are compacted.
	dial := func(c *http.Client, protocol string) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/actions/"+legacy+"/collaborate", &websocket.DialOptions{
			HTTPClient: c, HTTPHeader: http.Header{"Origin": {srv.URL}}, Subprotocols: []string{protocol}})
	}
	if _, res, err := dial(viewer, workspaces.CollabProtocol); err == nil || res == nil || res.StatusCode != 403 {
		t.Fatalf("only administrators co-edit: %v", err)
	}
	if _, res, err := dial(admin, "other"); err == nil || res == nil || res.StatusCode != 400 {
		t.Fatalf("the subprotocol is required: %v", err)
	}
	type frame struct {
		text   map[string]any
		binary []byte
	}
	next := func(c *websocket.Conn) frame {
		t.Helper()
		rctx, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		kind, data, err := c.Read(rctx)
		if err != nil {
			t.Fatal(err)
		}
		if kind == websocket.MessageText {
			var m map[string]any
			json.Unmarshal(data, &m)
			return frame{text: m}
		}
		return frame{binary: data}
	}
	expect := func(c *websocket.Conn, kind string) frame {
		t.Helper()
		for {
			f := next(c)
			if f.text != nil && f.text["type"] == kind {
				return f
			}
			if f.text == nil && kind == "binary" {
				return f
			}
		}
	}
	first, _, err := dial(admin, workspaces.CollabProtocol)
	if err != nil {
		t.Fatal(err)
	}
	defer first.CloseNow()
	if hello := expect(first, "hello"); hello.text["seed"] != true {
		t.Fatalf("first editor seeds: %+v", hello.text)
	}
	expect(first, "synced")
	first.Write(ctx, websocket.MessageText, []byte(`{"type":"client","clientId":42}`))
	first.Write(ctx, websocket.MessageBinary, []byte{0, 1, 2, 3})
	first.Write(ctx, websocket.MessageBinary, []byte{1, 9, 9})
	second, _, err := dial(admin, workspaces.CollabProtocol)
	if err != nil {
		t.Fatal(err)
	}
	defer second.CloseNow()
	if hello := expect(second, "hello"); hello.text["seed"] != false || len(hello.text["peers"].([]any)) != 1 {
		t.Fatalf("second editor %+v", hello.text)
	}
	if f := next(second); !bytes.Equal(f.binary, []byte{0, 1, 2, 3}) {
		t.Fatalf("late joiners get the room's updates: %+v", f)
	}
	if f := next(second); !bytes.Equal(f.binary, []byte{1, 9, 9}) {
		t.Fatalf("and its presence: %+v", f)
	}
	expect(second, "synced")
	expect(first, "join")
	second.Write(ctx, websocket.MessageBinary, []byte{0, 4, 5})
	if f := expect(first, "binary"); !bytes.Equal(f.binary, []byte{0, 4, 5}) {
		t.Fatalf("updates relay: %+v", f)
	}
	call(admin, "PUT", "/api/actions/"+legacy, map[string]any{"name": "cleanup", "script": script("rotate"), "version": 1}, 200)
	if saved := expect(first, "saved"); saved.text["version"] != float64(2) || saved.text["by"] != "ws-admin" {
		t.Fatalf("saved %+v", saved.text)
	}
	expect(second, "saved")
	// Past the compaction threshold the sender is asked for a snapshot.
	for i := 0; i < 2000; i++ {
		first.Write(ctx, websocket.MessageBinary, []byte{0, 7})
	}
	expect(first, "compact")
	first.Write(ctx, websocket.MessageBinary, []byte{2, 8, 8})
	first.Write(ctx, websocket.MessageBinary, []byte{0, 6})
	time.Sleep(200 * time.Millisecond)
	third, _, err := dial(admin, workspaces.CollabProtocol)
	if err != nil {
		t.Fatal(err)
	}
	defer third.CloseNow()
	expect(third, "hello")
	if f := next(third); !bytes.Equal(f.binary, []byte{0, 8, 8}) {
		t.Fatalf("compacted log starts with the snapshot: %v", f.binary)
	}
	// Updates sent after Core asked for the snapshot stay after it.
	if f := next(third); !bytes.Equal(f.binary, []byte{0, 7}) {
		t.Fatalf("then updates after the request: %v", f.binary)
	}
	if f := next(third); !bytes.Equal(f.binary, []byte{0, 6}) {
		t.Fatalf("then later updates: %v", f.binary)
	}
	first.Close(websocket.StatusNormalClosure, "")
	if left := expect(second, "leave"); left.text["peer"].(map[string]any)["clientId"] != float64(42) {
		t.Fatalf("leave names the Yjs client: %+v", left.text)
	}
	var version int
	db.QueryRow(ctx, `SELECT version FROM actions WHERE id=$1`, legacy).Scan(&version)
	call(admin, "DELETE", "/api/actions/"+legacy, map[string]int{"version": version}, 200)
	expect(second, "deleted")
	if _, res, err := dial(admin, workspaces.CollabProtocol); err == nil || res == nil || res.StatusCode != 404 {
		t.Fatalf("deleted Actions have no room: %v", err)
	}
}
