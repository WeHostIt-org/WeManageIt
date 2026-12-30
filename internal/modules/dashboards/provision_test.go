package dashboards

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/bundle"
)

func actions(t *testing.T, list []bundle.Change) string {
	t.Helper()
	out := []string{}
	for _, c := range list {
		a := c.Action
		if c.Error != "" {
			a = "error(" + c.Error + ")"
		}
		out = append(out, c.Kind+" "+c.Name+" "+a)
	}
	return strings.Join(out, "; ")
}

func TestProvisionFoldersAndDashboards(t *testing.T) {
	m, h := testModule(t)
	ctx := context.Background()
	admin, viewer := addUser(t, m.DB, "ada", "admin"), addUser(t, m.DB, "vic", "viewer")
	group := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO iam_groups(id,name) VALUES($1,'Ops')`, group); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO iam_group_members VALUES($1,$2)`, group, viewer.ID); err != nil {
		t.Fatal(err)
	}
	const src = "git:infra/observe"
	body, _ := json.Marshal(clockDashboard("API"))
	text, _ := json.Marshal(string(body))
	graf := json.RawMessage(`{"uid":"graf","title":"From Grafana","schemaVersion":39,"panels":[{"id":1,"type":"text","title":"Hi","gridPos":{"x":0,"y":0,"w":12,"h":4},"options":{"mode":"markdown","content":"Hello"}}]}`)
	folders := []bundle.Folder{
		// The inner one first: order in the bundle does not matter.
		{UID: "team-api", Title: "API", Parent: "team"},
		{UID: "team", Title: "Team", Permissions: &[]bundle.Permission{{Group: "ops", Level: "view"}}},
	}
	dashes := []bundle.Dashboard{
		{UID: "api", Folder: "team-api", Dashboard: body},
		{UID: "api2", Folder: "team", Dashboard: text},
		{Folder: "team", Format: "grafana", Dashboard: graf},
	}
	run := func(source string, f []bundle.Folder, d []bundle.Dashboard, dry bool) (string, map[string]string) {
		t.Helper()
		list, ids, err := m.Provision(ctx, admin, source, f, d, dry)
		if err != nil {
			t.Fatal(err)
		}
		return actions(t, list), ids
	}
	want := "folder API create; folder Team create; dashboard API create; dashboard API create; dashboard From Grafana create"
	got, planned := run(src, folders, dashes, true)
	if got != want {
		t.Fatal(got)
	}
	var n int
	if err := m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM dashboards)+(SELECT count(*) FROM dashboard_folders)`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a plan made %d (%v)", n, err)
	}
	got, made := run(src, folders, dashes, false)
	if got != want || made["team"] != planned["team"] || made["team-api"] == "" {
		t.Fatal(got, made, planned)
	}
	if got, _ := run(src, folders, dashes, false); strings.Contains(got, "create") || strings.Contains(got, "update") || strings.Contains(got, "error") {
		t.Fatal("again: ", got)
	}

	// The group sees them, in the inner folder too, and cannot change them.
	code, out := call(t, h, viewer, "GET", "/api/dashboards/api", nil)
	d := must[Dashboard](t, code, out, 200)
	if d.ProvisionedFrom != src || d.CanEdit {
		t.Fatalf("%+v", d)
	}
	up := clockDashboard("Mine")
	up["version"] = d.Version
	for _, c := range [][2]string{{"PUT", "/api/dashboards/" + d.ID}, {"DELETE", "/api/dashboards/" + d.ID}, {"DELETE", "/api/dashboard-folders/" + made["team-api"]}} {
		if code, out := call(t, h, admin, c[0], c[1], up); code != 409 {
			t.Errorf("%s %s: %d %s", c[0], c[1], code, out)
		}
	}

	// Changes, and what the bundle drops.
	changed, _ := json.Marshal(clockDashboard("API Health"))
	next := []bundle.Dashboard{{UID: "api", Folder: "team", Dashboard: changed}}
	if got, _ := run(src, folders[1:], next, false); got != "folder Team unchanged; dashboard API Health update; dashboard API delete; dashboard From Grafana delete; folder API delete" {
		t.Fatal(got)
	}
	code, out = call(t, h, viewer, "GET", "/api/dashboards/api", nil)
	if d = must[Dashboard](t, code, out, 200); d.Name != "API Health" || d.FolderID != made["team"] || d.Version != 2 {
		t.Fatalf("%+v", d)
	}

	// Conflicts change nothing.
	for _, c := range []struct {
		name    string
		source  string
		folders []bundle.Folder
		dashes  []bundle.Dashboard
		want    string
	}{
		{"another source's folder", "git:b", folders[1:], nil, "is not from this source"},
		{"another source's dashboard", "git:b", []bundle.Folder{{UID: "b", Title: "B"}}, []bundle.Dashboard{{UID: "api", Folder: "b", Dashboard: body}}, "is not from this source"},
		{"no folder", src, folders[1:], []bundle.Dashboard{{UID: "api", Dashboard: body}}, "needs one"},
		{"no uid", src, folders[1:], []bundle.Dashboard{{Folder: "team", Dashboard: body}}, "needs a uid"},
		{"a loop", src, []bundle.Folder{{UID: "x", Title: "X", Parent: "y"}, {UID: "y", Title: "Y", Parent: "x"}}, nil, "never into themselves"},
		{"unknown group", src, []bundle.Folder{{UID: "x", Title: "X", Permissions: &[]bundle.Permission{{Group: "nobody", Level: "view"}}}}, nil, "no group named nobody"},
		{"unknown parent", src, []bundle.Folder{{UID: "x", Title: "X", Parent: "zzz"}}, nil, "no folder with the uid zzz"},
		{"twice", src, folders[1:], []bundle.Dashboard{next[0], next[0]}, "twice"},
	} {
		if got, _ := run(c.source, c.folders, c.dashes, false); !strings.Contains(got, c.want) {
			t.Errorf("%s: %s", c.name, got)
		}
	}
	if err := m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM dashboards)*10+(SELECT count(*) FROM dashboard_folders)`).Scan(&n); err != nil || n != 11 {
		t.Fatalf("after conflicts: %d (%v)", n, err)
	}

	// A folder that holds someone's dashboard stays, and says so.
	mine := clockDashboard("Mine")
	mine["folderId"] = made["team"]
	if code, out := call(t, h, admin, "POST", "/api/dashboards", mine); code != 201 {
		t.Fatalf("%d %s", code, out)
	}
	if got, _ := run(src, nil, nil, false); !strings.Contains(got, "move them first") {
		t.Fatal(got)
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM dashboards WHERE name='Mine'`); err != nil {
		t.Fatal(err)
	}
	if got, _ := run(src, nil, nil, false); got != "dashboard API Health delete; folder Team delete" {
		t.Fatal(got)
	}
}
