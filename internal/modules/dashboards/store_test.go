package dashboards

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/grafana"
)

// testDB opens a fresh schema with the platform tables and minimal IAM
// group tables, without running the dashboards migrations.
func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "dashboards_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version));
CREATE TABLE IF NOT EXISTS iam_groups(id uuid PRIMARY KEY,name text NOT NULL,everyone boolean NOT NULL DEFAULT false);
CREATE TABLE IF NOT EXISTS iam_group_members(group_id uuid NOT NULL REFERENCES iam_groups(id) ON DELETE CASCADE,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,PRIMARY KEY(group_id,user_id));`); err != nil {
		t.Fatal(err)
	}
	return db
}

func testModule(t *testing.T) (*Module, http.Handler) {
	t.Helper()
	m, err := New(context.Background(), testDB(t))
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m.Register(mux)
	return m, mux
}

func addUser(t *testing.T, db *pgxpool.Pool, name, role string) platform.User {
	t.Helper()
	u := platform.User{ID: platform.ID(), Username: name, Role: role}
	if _, err := db.Exec(context.Background(), `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x',$3)`, u.ID, name, role); err != nil {
		t.Fatal(err)
	}
	return u
}

func call(t *testing.T, h http.Handler, u platform.User, method, path string, body any) (int, []byte) {
	t.Helper()
	var b []byte
	switch v := body.(type) {
	case nil:
	case string:
		b = []byte(v)
	case []byte:
		b = v
	default:
		var err error
		if b, err = json.Marshal(v); err != nil {
			t.Fatal(err)
		}
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	r = r.WithContext(platform.WithUser(r.Context(), u))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Body.Bytes()
}

func must[T any](t *testing.T, code int, body []byte, want int) T {
	t.Helper()
	if code != want {
		t.Fatalf("status %d, want %d: %s", code, want, body)
	}
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return v
}

func clockDashboard(name string) map[string]any {
	return map[string]any{"name": name, "widgets": []Widget{widget("a", "clock", "")}, "layouts": Layouts{"lg": {{ID: "a", W: 3, H: 4}}}}
}

func TestMigrationsOnEmptyDatabase(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	for range 2 {
		if _, err := New(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM module_migrations WHERE module='dashboards'`).Scan(&n); err != nil || n != len(migrations) {
		t.Fatalf("%d migrations recorded (%v)", n, err)
	}
	for _, table := range []string{"dashboard_folders", "dashboard_folder_permissions", "dashboard_library_panels", "dashboard_versions"} {
		var ok bool
		if err := db.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&ok); err != nil || !ok {
			t.Fatalf("%s missing", table)
		}
	}
}

func TestMigrationKeepsPhaseADashboards(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if _, err := db.Exec(ctx, schema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO module_migrations VALUES('dashboards',1)`); err != nil {
		t.Fatal(err)
	}
	u := addUser(t, db, "alice", "viewer")
	id := platform.ID()
	widgets, _ := json.Marshal([]Widget{widget("a", "clock", "")})
	layouts, _ := json.Marshal(Layouts{"lg": {{ID: "a", W: 3, H: 4}}})
	if _, err := db.Exec(ctx, `INSERT INTO dashboards(id,owner_kind,owner_user,name,slug,widgets,layouts,version,created_by) VALUES($1,'user',$2,'Ops','ops',$3,$4,3,$2)`,
		id, u.ID, widgets, layouts); err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m.Register(mux)
	code, body := call(t, mux, u, "GET", "/api/dashboards/ops", nil)
	d := must[Dashboard](t, code, body, 200)
	if d.ID != id || d.UID != id || d.Columns != 12 || d.FolderID != "" || string(d.Time) != "{}" || string(d.Variables) != "[]" || len(d.Tags) != 0 || d.Access != "admin" {
		t.Fatalf("migrated dashboard %+v", d)
	}
	code, body = call(t, mux, u, "GET", "/api/dashboards/"+id+"/versions", nil)
	vs := must[[]DashboardVersion](t, code, body, 200)
	if len(vs) != 1 || vs[0].Version != 3 {
		t.Fatalf("backfilled versions %+v", vs)
	}
	// A phase-a client saves without the new fields; nothing else changes.
	code, body = call(t, mux, u, "PUT", "/api/dashboards/"+id, map[string]any{"name": "Ops 2", "widgets": d.Widgets, "layouts": d.Layouts, "version": 3})
	d = must[Dashboard](t, code, body, 200)
	if d.Version != 4 || d.Columns != 12 || d.Slug != "ops-2" {
		t.Fatalf("saved %+v", d)
	}
}

func TestVersionsAndRestore(t *testing.T) {
	m, mux := testModule(t)
	u := addUser(t, m.DB, "alice", "viewer")
	code, body := call(t, mux, u, "POST", "/api/dashboards", clockDashboard("First"))
	d := must[Dashboard](t, code, body, 201)
	for i := 2; i <= 3; i++ {
		in := clockDashboard("Name " + strconv.Itoa(i))
		in["version"], in["message"], in["tags"] = d.Version, "change "+strconv.Itoa(i), []string{"t" + strconv.Itoa(i)}
		code, body = call(t, mux, u, "PUT", "/api/dashboards/"+d.ID, in)
		d = must[Dashboard](t, code, body, 200)
	}
	code, body = call(t, mux, u, "GET", "/api/dashboards/"+d.ID+"/versions", nil)
	vs := must[[]DashboardVersion](t, code, body, 200)
	if len(vs) != 3 || vs[0].Version != 3 || vs[0].Message != "change 3" || vs[2].Message != "Created" || vs[0].CreatedByName != "alice" || vs[0].Data != nil {
		t.Fatalf("versions %+v", vs)
	}
	code, body = call(t, mux, u, "GET", "/api/dashboards/"+d.ID+"/versions/1", nil)
	v1 := must[DashboardVersion](t, code, body, 200)
	if !strings.Contains(string(v1.Data), `"name":"First"`) {
		t.Fatalf("version 1 data %s", v1.Data)
	}
	if code, _ := call(t, mux, u, "GET", "/api/dashboards/"+d.ID+"/versions/9", nil); code != 404 {
		t.Fatalf("missing version answered %d", code)
	}
	code, body = call(t, mux, u, "POST", "/api/dashboards/"+d.ID+"/versions/1/restore", nil)
	d = must[Dashboard](t, code, body, 200)
	if d.Name != "First" || d.Version != 4 || len(d.Tags) != 0 {
		t.Fatalf("restored %+v", d)
	}
	other := addUser(t, m.DB, "bob", "viewer")
	if code, _ := call(t, mux, other, "GET", "/api/dashboards/"+d.ID+"/versions", nil); code != 404 {
		t.Fatalf("an outsider read the versions: %d", code)
	}
	// Only the last 50 versions are kept.
	for range maxVersions + 3 {
		in := clockDashboard("Again")
		in["version"] = d.Version
		code, body = call(t, mux, u, "PUT", "/api/dashboards/"+d.ID, in)
		d = must[Dashboard](t, code, body, 200)
	}
	var n, low int
	if err := m.DB.QueryRow(context.Background(), `SELECT count(*),min(version) FROM dashboard_versions WHERE dashboard_id=$1`, d.ID).Scan(&n, &low); err != nil {
		t.Fatal(err)
	}
	if n != maxVersions || low != d.Version-maxVersions+1 {
		t.Fatalf("%d versions kept from %d (now %d)", n, low, d.Version)
	}
}

func TestFolderPermissions(t *testing.T) {
	m, mux := testModule(t)
	ctx := context.Background()
	owner := addUser(t, m.DB, "owner", "operator")
	viewer := addUser(t, m.DB, "viewer", "viewer")
	editor := addUser(t, m.DB, "editor", "viewer")
	folderAdmin := addUser(t, m.DB, "folderadmin", "viewer")
	outsider := addUser(t, m.DB, "outsider", "operator")
	admin := addUser(t, m.DB, "admin", "admin")
	group := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO iam_groups(id,name) VALUES($1,'Editors')`, group); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO iam_group_members VALUES($1,$2)`, group, editor.ID); err != nil {
		t.Fatal(err)
	}

	code, body := call(t, mux, owner, "POST", "/api/dashboard-folders", FolderInput{Title: "Production"})
	parent := must[Folder](t, code, body, 201)
	if parent.Access != "admin" || parent.UID == "" {
		t.Fatalf("folder %+v", parent)
	}
	if code, _ := call(t, mux, owner, "POST", "/api/dashboard-folders", FolderInput{Title: "production"}); code != 409 {
		t.Fatalf("duplicate folder name answered %d", code)
	}
	code, body = call(t, mux, owner, "POST", "/api/dashboard-folders", FolderInput{Title: "EU", ParentID: parent.ID})
	child := must[Folder](t, code, body, 201)
	if code, _ := call(t, mux, outsider, "POST", "/api/dashboard-folders", FolderInput{Title: "Mine", ParentID: parent.ID}); code != 404 {
		t.Fatalf("an outsider created a folder in another's folder: %d", code)
	}

	perms := FolderPermissions{Permissions: []FolderPermission{
		{PrincipalKind: "user", PrincipalID: viewer.ID, Level: "view"},
		{PrincipalKind: "group", PrincipalID: group, Level: "edit"},
		{PrincipalKind: "user", PrincipalID: folderAdmin.ID, Level: "admin"},
	}}
	code, body = call(t, mux, owner, "PUT", "/api/dashboard-folders/"+parent.ID+"/permissions", perms)
	got := must[FolderPermissions](t, code, body, 200)
	if len(got.Permissions) != 3 {
		t.Fatalf("permissions %+v", got)
	}
	for _, p := range got.Permissions {
		if p.Name == "" {
			t.Fatalf("permission without a name %+v", p)
		}
	}
	bad := FolderPermissions{Permissions: []FolderPermission{{PrincipalKind: "user", PrincipalID: platform.ID(), Level: "view"}}}
	if code, _ := call(t, mux, owner, "PUT", "/api/dashboard-folders/"+parent.ID+"/permissions", bad); code != 400 {
		t.Fatalf("an unknown user was accepted: %d", code)
	}
	if code, _ := call(t, mux, owner, "PUT", "/api/dashboard-folders/"+parent.ID+"/permissions", `{"permissions":[{"principalKind":"user","principalId":"`+viewer.ID+`","level":"owner"}]}`); code != 400 {
		t.Fatalf("an unknown level was accepted: %d", code)
	}
	if code, _ := call(t, mux, viewer, "GET", "/api/dashboard-folders/"+parent.ID+"/permissions", nil); code != 403 {
		t.Fatalf("a viewer read the permissions: %d", code)
	}
	if code, _ := call(t, mux, editor, "PUT", "/api/dashboard-folders/"+parent.ID+"/permissions", perms); code != 403 {
		t.Fatalf("an editor changed the permissions: %d", code)
	}

	// The dashboard sits in the child folder and inherits the parent's
	// permissions.
	in := clockDashboard("Shared")
	in["folderId"] = child.ID
	code, body = call(t, mux, owner, "POST", "/api/dashboards", in)
	d := must[Dashboard](t, code, body, 201)
	if d.FolderID != child.ID {
		t.Fatalf("folder %+v", d)
	}
	in["folderId"] = parent.ID
	if code, _ := call(t, mux, outsider, "POST", "/api/dashboards", in); code != 404 {
		t.Fatalf("an outsider created a dashboard in the folder: %d", code)
	}
	if code, _ := call(t, mux, viewer, "POST", "/api/dashboards", in); code != 403 {
		t.Fatalf("a viewer created a dashboard in the folder: %d", code)
	}

	read := func(u platform.User) (int, Dashboard) {
		code, body := call(t, mux, u, "GET", "/api/dashboards/"+d.ID, nil)
		var out Dashboard
		json.Unmarshal(body, &out)
		return code, out
	}
	for u, want := range map[string]string{owner.Username: "admin", viewer.Username: "view", editor.Username: "edit", folderAdmin.Username: "admin", admin.Username: "admin"} {
		usr := map[string]platform.User{owner.Username: owner, viewer.Username: viewer, editor.Username: editor, folderAdmin.Username: folderAdmin, admin.Username: admin}[u]
		code, got := read(usr)
		if code != 200 || got.Access != want || got.CanEdit != (want != "view") {
			t.Fatalf("%s: %d %s", u, code, got.Access)
		}
	}
	if code, _ := read(outsider); code != 404 {
		t.Fatalf("an outsider read the dashboard: %d", code)
	}
	if code, _ := call(t, mux, outsider, "GET", "/api/dashboards/"+d.ID+"/data", nil); code != 404 && code != 503 {
		t.Fatalf("an outsider read the data: %d", code)
	}

	lists := func(u platform.User) []Summary {
		code, body := call(t, mux, u, "GET", "/api/dashboards", nil)
		return must[[]Summary](t, code, body, 200)
	}
	if l := lists(viewer); len(l) != 1 || l[0].ID != d.ID || l[0].Access != "view" {
		t.Fatalf("viewer's list %+v", l)
	}
	if l := lists(outsider); len(l) != 0 {
		t.Fatalf("outsider's list %+v", l)
	}
	code, body = call(t, mux, viewer, "GET", "/api/dashboard-folders", nil)
	if fs := must[[]Folder](t, code, body, 200); len(fs) != 2 || fs[0].Access != "view" {
		t.Fatalf("viewer's folders %+v", fs)
	}
	code, body = call(t, mux, outsider, "GET", "/api/dashboard-folders", nil)
	if fs := must[[]Folder](t, code, body, 200); len(fs) != 0 {
		t.Fatalf("outsider's folders %+v", fs)
	}

	save := func(u platform.User, name string, extra map[string]any) (int, Dashboard) {
		_, cur := read(owner)
		in := clockDashboard(name)
		in["version"] = cur.Version
		for k, v := range extra {
			in[k] = v
		}
		code, body := call(t, mux, u, "PUT", "/api/dashboards/"+d.ID, in)
		var out Dashboard
		json.Unmarshal(body, &out)
		return code, out
	}
	if code, _ := save(viewer, "Viewer", nil); code != 403 {
		t.Fatalf("a viewer saved: %d", code)
	}
	if code, got := save(editor, "Edited", nil); code != 200 || got.Name != "Edited" || got.FolderID != child.ID || got.Slug != "edited" {
		t.Fatalf("editor save: %d %+v", code, got)
	}
	if code, _ := save(editor, "Moved", map[string]any{"folderId": ""}); code != 403 {
		t.Fatalf("an editor moved the dashboard: %d", code)
	}
	if code, _ := save(outsider, "Outsider", nil); code != 404 {
		t.Fatalf("an outsider saved: %d", code)
	}
	if code, _ := call(t, mux, editor, "DELETE", "/api/dashboards/"+d.ID, nil); code != 403 {
		t.Fatalf("an editor deleted the dashboard: %d", code)
	}
	if code, _ := call(t, mux, viewer, "DELETE", "/api/dashboard-folders/"+child.ID, nil); code != 403 {
		t.Fatalf("a viewer deleted the folder: %d", code)
	}
	if code, _ := call(t, mux, owner, "DELETE", "/api/dashboard-folders/"+child.ID, nil); code != 409 {
		t.Fatalf("a folder with a dashboard was deleted: %d", code)
	}
	// A folder cannot move into its own subfolder.
	if code, _ := call(t, mux, owner, "PUT", "/api/dashboard-folders/"+parent.ID, FolderInput{Title: "Production", ParentID: child.ID}); code != 400 {
		t.Fatalf("a folder moved into its child: %d", code)
	}
	code, body = call(t, mux, folderAdmin, "PUT", "/api/dashboard-folders/"+child.ID, FolderInput{Title: "Europe", ParentID: parent.ID, Version: child.Version})
	if f := must[Folder](t, code, body, 200); f.Title != "Europe" {
		t.Fatalf("renamed %+v", f)
	}
	if code, _ := call(t, mux, folderAdmin, "DELETE", "/api/dashboards/"+d.ID, nil); code != 200 {
		t.Fatalf("a folder admin could not delete the dashboard: %d", code)
	}
	if code, _ := call(t, mux, admin, "DELETE", "/api/dashboard-folders/"+child.ID, nil); code != 200 {
		t.Fatalf("an admin could not delete the empty folder: %d", code)
	}
}

func TestLibraryPanels(t *testing.T) {
	m, mux := testModule(t)
	u := addUser(t, m.DB, "alice", "viewer")
	other := addUser(t, m.DB, "bob", "viewer")
	model := json.RawMessage(`{"datasource":{"uid":"wmi-metrics"},"targets":[{"refId":"A","expr":"up"}],"fieldConfig":{"defaults":{"unit":"short"}}}`)
	code, body := call(t, mux, u, "POST", "/api/dashboard-library-panels", LibraryPanelInput{UID: "cpu-lib", Name: "CPU", Type: "obs.timeseries", Model: model})
	p := must[LibraryPanel](t, code, body, 201)
	if p.Version != 1 || p.Access != "admin" {
		t.Fatalf("library panel %+v", p)
	}
	if code, _ := call(t, mux, u, "POST", "/api/dashboard-library-panels", LibraryPanelInput{Name: "Row", Type: "obs.row"}); code != 400 {
		t.Fatalf("a row library panel was accepted: %d", code)
	}
	if code, _ := call(t, mux, u, "POST", "/api/dashboard-library-panels", LibraryPanelInput{Name: "Nested", Type: "obs.stat", Model: json.RawMessage(`{"library":"cpu-lib"}`)}); code != 400 {
		t.Fatalf("a library panel using a library panel was accepted: %d", code)
	}
	if code, _ := call(t, mux, other, "GET", "/api/dashboard-library-panels/cpu-lib", nil); code != 404 {
		t.Fatalf("another person read a personal library panel: %d", code)
	}

	in := map[string]any{"name": "Uses library", "columns": 24,
		"widgets": []Widget{widget("p1", "obs.timeseries", `{"library":"cpu-lib"}`), widget("p2", "obs.stat", `{"libraryPanel":{"uid":"cpu-lib","name":"CPU"}}`)},
		"layouts": Layouts{"lg": {{ID: "p1", W: 12, H: 8}, {ID: "p2", X: 12, W: 12, H: 8}}}}
	code, body = call(t, mux, u, "POST", "/api/dashboards", in)
	d := must[Dashboard](t, code, body, 201)
	in2 := map[string]any{"name": "Second", "widgets": []Widget{widget("g", "group", `{"children":[{"id":"x","type":"obs.stat","config":{"library":"cpu-lib"}}]}`)},
		"layouts": Layouts{"lg": {{ID: "g", W: 6, H: 8}}}}
	code, body = call(t, mux, u, "POST", "/api/dashboards", in2)
	must[Dashboard](t, code, body, 201)
	in["widgets"] = []Widget{widget("p1", "obs.timeseries", `{"library":"nope"}`)}
	in["layouts"] = Layouts{"lg": {{ID: "p1", W: 12, H: 8}}}
	if code, _ := call(t, mux, u, "POST", "/api/dashboards", in); code != 400 {
		t.Fatalf("a missing library panel was accepted: %d", code)
	}

	code, body = call(t, mux, u, "GET", "/api/dashboard-library-panels/cpu-lib/connections", nil)
	conn := must[LibraryConnections](t, code, body, 200)
	if conn.Count != 2 || len(conn.Dashboards) != 2 {
		t.Fatalf("connections %+v", conn)
	}
	code, body = call(t, mux, u, "PUT", "/api/dashboard-library-panels/cpu-lib", LibraryPanelInput{Name: "CPU busy", Type: "obs.timeseries", Model: model, Version: 1})
	if p = must[LibraryPanel](t, code, body, 200); p.Version != 2 || p.Name != "CPU busy" {
		t.Fatalf("updated %+v", p)
	}
	if code, _ := call(t, mux, u, "PUT", "/api/dashboard-library-panels/cpu-lib", LibraryPanelInput{Name: "Stale", Type: "obs.timeseries", Version: 1}); code != 409 {
		t.Fatalf("a stale version saved: %d", code)
	}
	code, body = call(t, mux, u, "GET", "/api/dashboard-library-panels", nil)
	if l := must[[]LibraryPanel](t, code, body, 200); len(l) != 1 {
		t.Fatalf("list %+v", l)
	}
	if code, _ := call(t, mux, u, "DELETE", "/api/dashboard-library-panels/cpu-lib", nil); code != 409 {
		t.Fatalf("a used library panel was deleted: %d", code)
	}
	if code, _ := call(t, mux, u, "DELETE", "/api/dashboards/"+d.ID, nil); code != 200 {
		t.Fatal("could not delete the dashboard")
	}
	code, body = call(t, mux, u, "GET", "/api/dashboard-library-panels/cpu-lib/connections", nil)
	if conn = must[LibraryConnections](t, code, body, 200); conn.Count != 1 {
		t.Fatalf("connections after delete %+v", conn)
	}
}

func TestPanelSettings(t *testing.T) {
	ok := []Widget{
		widget("a", "obs.timeseries", `{"datasource":{"uid":"wmi-metrics","type":"prometheus"},"targets":[{"refId":"A","expr":"up"},{"refId":"B","expr":"rate(x[5m])"}],
			"transformations":[{"id":"reduce","options":{}}],"fieldConfig":{"defaults":{"unit":"bytes"},"overrides":[]},"options":{"legend":{"showLegend":true}},
			"interval":"1m","maxDataPoints":500,"timeFrom":"1h","timeShift":null,"compareTo":"1d","cacheTimeout":"5m","repeat":"server","repeatDirection":"h","links":[{"title":"Docs","url":"/d/abc?${__url_time_range}"}]}`),
		widget("b", "obs.text", `{"options":{"mode":"html","content":"<script>kept as is</script>"}}`),
		widget("c", "obs.row", `{"title":"Hosts","collapsed":true,"panels":["a"]}`),
		widget("d", "obs.placeholder", `{"grafanaType":"canvas","original":{"type":"canvas"},"reason":"Canvas panels aren't supported yet."}`),
		widget("e", "obs.news", `{"url":"https://example.com/feed.xml","options":{"feedUrl":"https://example.com/feed.xml"}}`),
		widget("f", "obs.stat", ""),
		widget("g", "obs.logs", `{"datasource":null,"targets":[{"refId":"A","expr":"{job=\"x\"}","datasource":{"uid":"wmi-logs"}}],"library":"some-uid"}`),
	}
	for _, w := range ok {
		if err := checkWidget(&w, false); err != nil {
			t.Errorf("%s: %v", w.Type, err)
		}
	}
	targets := []string{}
	for i := range maxTargets + 1 {
		targets = append(targets, `{"refId":"R`+strconv.Itoa(i)+`"}`)
	}
	bad := map[string]Widget{
		"unknown top-level key": widget("a", "obs.timeseries", `{"datasource":{"uid":"x"},"legend":{"show":true}}`),
		"datasource as name":    widget("a", "obs.timeseries", `{"datasource":"Prometheus"}`),
		"datasource uid number": widget("a", "obs.timeseries", `{"datasource":{"uid":5}}`),
		"duplicate refId":       widget("a", "obs.stat", `{"targets":[{"refId":"A"},{"refId":"A"}]}`),
		"too many targets":      widget("a", "obs.stat", `{"targets":[`+strings.Join(targets, ",")+`]}`),
		"targets not a list":    widget("a", "obs.stat", `{"targets":{"refId":"A"}}`),
		"script link":           widget("a", "obs.table", `{"links":[{"url":"javascript:alert(1)"}]}`),
		"bad repeat direction":  widget("a", "obs.table", `{"repeatDirection":"diagonal"}`),
		"options not an object": widget("a", "obs.gauge", `{"options":[1]}`),
		"bad library uid":       widget("a", "obs.gauge", `{"library":"../x"}`),
		"row unknown key":       widget("a", "obs.row", `{"title":"x","targets":[]}`),
		"row bad child":         widget("a", "obs.row", `{"panels":["a b"]}`),
		"news script url":       widget("a", "obs.news", `{"url":"file:///etc/passwd"}`),
		"too large":             widget("a", "obs.text", `{"options":{"content":"`+strings.Repeat("x", maxPanelConfig)+`"}}`),
	}
	for name, w := range bad {
		if err := checkWidget(&w, false); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// Rows must list widgets on the dashboard, and not rows.
	rows := Input{Name: "x", Columns: 24, Widgets: []Widget{widget("r", "obs.row", `{"panels":["missing"]}`)}, Layouts: Layouts{"lg": {{ID: "r", W: 24, H: 1}}}}
	if validate(&rows) == nil {
		t.Error("a row holding a missing widget was accepted")
	}
	// A 24-column dashboard places panels on 24 columns and takes 2 MiB.
	wide := Input{Name: "x", Columns: 24, Widgets: []Widget{widget("p", "obs.stat", ""), widget("c", "clock", "")},
		Layouts: Layouts{"lg": {{ID: "p", X: 0, W: 1, H: 1}, {ID: "c", X: 18, W: 6, H: 4}}}}
	if err := validate(&wide); err != nil {
		t.Fatal(err)
	}
	wide.Layouts["lg"][1].W = 3 // a clock needs 2 of 12, so 4 of 24
	if validate(&wide) == nil {
		t.Error("a clock narrower than its minimum on 24 columns was accepted")
	}
	if validate(&Input{Name: "x", Columns: 16}) == nil {
		t.Error("16 columns were accepted")
	}
	if validate(&Input{Name: "x", Variables: json.RawMessage(`[{"name":"a"},{"name":"a"}]`)}) == nil {
		t.Error("duplicate variable names were accepted")
	}
	if validate(&Input{Name: "x", Links: json.RawMessage(`[{"url":"javascript:x"}]`)}) == nil {
		t.Error("a script dashboard link was accepted")
	}
	if validate(&Input{Name: "x", Time: json.RawMessage(`{"from":"now-1h","colour":"red"}`)}) == nil {
		t.Error("an unknown time setting was accepted")
	}
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../telemetry/grafana/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestGrafanaImportAndExport(t *testing.T) {
	m, mux := testModule(t)
	u := addUser(t, m.DB, "alice", "operator")
	raw := readFixture(t, "modern_all_panels.json")

	// A dry run lists the inputs and saves nothing.
	code, body := call(t, mux, u, "POST", "/api/dashboard-import/grafana?dryRun=1", map[string]any{"dashboard": json.RawMessage(raw)})
	dry := must[GrafanaImportResult](t, code, body, 200)
	if dry.Plan == nil || dry.Plan.Result == nil || len(dry.Plan.Inputs) == 0 || len(dry.Plan.Missing) == 0 || dry.Dashboard != nil {
		t.Fatalf("dry run %s", body)
	}
	if len(dry.Problems) > 0 {
		t.Fatalf("problems %v", dry.Problems)
	}
	var n int
	m.DB.QueryRow(context.Background(), `SELECT count(*) FROM dashboards`).Scan(&n)
	if n != 0 {
		t.Fatal("a dry run saved a dashboard")
	}
	if code, _ := call(t, mux, u, "POST", "/api/dashboard-import/grafana", map[string]any{"dashboard": json.RawMessage(raw)}); code != 400 {
		t.Fatalf("an import with unmapped inputs answered %d", code)
	}

	inputs := map[string]string{}
	for _, name := range dry.Plan.Missing {
		inputs[name] = "ext-" + strings.ToLower(name)
	}
	inputs["DS_PROMETHEUS"] = NativeMetricsUID
	code, body = call(t, mux, u, "POST", "/api/dashboard-folders", FolderInput{Title: "Imported"})
	folder := must[Folder](t, code, body, 201)
	code, body = call(t, mux, u, "POST", "/api/dashboard-import/grafana", map[string]any{"dashboard": json.RawMessage(raw), "inputs": inputs, "folderId": folder.ID})
	res := must[GrafanaImportResult](t, code, body, 200)
	d := res.Dashboard
	if d == nil || d.Columns != 24 || d.FolderID != folder.ID || len(d.Widgets) != len(res.Plan.Result.Widgets) || len(d.Layouts["lg"]) != len(d.Widgets) {
		t.Fatalf("imported %s", body)
	}
	if d.UID != res.Plan.UID || len(d.Tags) == 0 || string(d.Variables) == "[]" || !strings.Contains(string(d.Time), "from") {
		t.Fatalf("settings not carried over: uid %s tags %v vars %s time %s", d.UID, d.Tags, d.Variables, d.Time)
	}
	var prov map[string]any
	if json.Unmarshal(d.Provenance, &prov) != nil || prov["source"] != "grafana" || prov["report"] == nil || prov["uid"] != res.Plan.UID {
		t.Fatalf("provenance %s", d.Provenance)
	}
	types := map[string]bool{}
	for _, w := range d.Widgets {
		types[w.Type] = true
	}
	for _, want := range []string{"obs.timeseries", "obs.row", "obs.placeholder", "obs.news"} {
		if !types[want] {
			t.Errorf("no %s widget among %v", want, types)
		}
	}
	// Importing the same uid again gets a fresh uid.
	code, body = call(t, mux, u, "POST", "/api/dashboard-import/grafana", map[string]any{"dashboard": json.RawMessage(raw), "inputs": inputs})
	again := must[GrafanaImportResult](t, code, body, 200)
	if again.Dashboard.UID == d.UID || again.Dashboard.FolderID != "" {
		t.Fatalf("second import %+v", again.Dashboard)
	}

	// Export round trip: the exported JSON imports to the same widgets.
	code, body = call(t, mux, u, "GET", "/api/dashboards/"+d.ID+"/export?format=grafana", nil)
	if code != 200 {
		t.Fatalf("export %d %s", code, body)
	}
	plan, err := grafana.PlanImport(body, nil, nil, grafana.ConvertOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if plan.UID != d.UID || len(plan.Result.Widgets) != len(d.Widgets) {
		t.Fatalf("round trip: %d widgets, want %d", len(plan.Result.Widgets), len(d.Widgets))
	}
	back, _ := fromResult(plan.Result, nil)
	for i, w := range back.Widgets {
		if w.Type != d.Widgets[i].Type || w.ID != d.Widgets[i].ID {
			t.Errorf("widget %d: %s %s, want %s %s", i, w.ID, w.Type, d.Widgets[i].ID, d.Widgets[i].Type)
		}
	}
	if code, _ := call(t, mux, u, "GET", "/api/dashboards/"+d.ID+"/export?format=pdf", nil); code != 400 {
		t.Fatalf("an unknown format answered %d", code)
	}
	outsider := addUser(t, m.DB, "bob", "viewer")
	if code, _ := call(t, mux, outsider, "GET", "/api/dashboards/"+d.ID+"/export", nil); code != 404 {
		t.Fatalf("an outsider exported: %d", code)
	}

	// Legacy dashboards upgrade on the way in.
	code, body = call(t, mux, u, "POST", "/api/dashboard-import/grafana?dryRun=1", map[string]any{"dashboard": json.RawMessage(readFixture(t, "legacy_v16_rows.json"))})
	if legacy := must[GrafanaImportResult](t, code, body, 200); len(legacy.Problems) > 0 || len(legacy.Plan.Result.Widgets) == 0 {
		t.Fatalf("legacy dry run %s", body)
	}

	// grafana.com: off unless the fetcher is wired.
	code, body = call(t, mux, u, "POST", "/api/dashboard-import/grafana", map[string]any{"gnetId": 1860, "revision": 37})
	if code != 400 || !strings.Contains(string(body), "turned off") {
		t.Fatalf("gnetId without a fetcher: %d %s", code, body)
	}
	var asked [2]int
	m.FetchGrafanaCom = func(_ context.Context, id, revision int) ([]byte, error) {
		asked = [2]int{id, revision}
		return []byte(`{"uid":"gnet-1860","title":"Node Exporter Full","schemaVersion":39,"panels":[{"id":1,"type":"stat","title":"Up","gridPos":{"x":0,"y":0,"w":6,"h":4},"targets":[{"refId":"A","expr":"up"}]}]}`), nil
	}
	code, body = call(t, mux, u, "POST", "/api/dashboard-import/grafana", map[string]any{"gnetId": 1860, "revision": 37})
	gnet := must[GrafanaImportResult](t, code, body, 200)
	if asked != [2]int{1860, 37} || gnet.Dashboard == nil || !strings.Contains(string(gnet.Dashboard.Provenance), `"grafana.com"`) {
		t.Fatalf("gnet import %s", body)
	}
	if code, _ := call(t, mux, u, "POST", "/api/dashboard-import/grafana", map[string]any{"dashboard": json.RawMessage(raw), "gnetId": 1}); code != 400 {
		t.Fatalf("both sources answered %d", code)
	}
	if code, _ := call(t, mux, u, "POST", "/api/dashboard-import/grafana", map[string]any{"dashboard": json.RawMessage(`{"panels":"x"}`)}); code != 400 {
		t.Fatalf("a broken dashboard answered %d", code)
	}
}
