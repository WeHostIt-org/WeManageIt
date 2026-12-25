package work

import (
	"slices"
	"testing"
)

// TestLists: columns, sorting and preferences. A row's added columns follow
// the caller's rights, and preferences are each person's own.
func TestLists(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	reader := h.person("rita", "viewer", "")
	stranger := h.person("sven", "operator", "")
	other := h.person("tina", "admin", "2")
	p := decode[Project](t, h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "ONE", Name: "One", Template: "software"}, 201))
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/ONE/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/ONE/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{{PrincipalKind: "user", PrincipalID: reader.id, Permissions: []string{"browse"}}}}, 200)

	prefs := func(who person) WorkPreferences {
		t.Helper()
		return decode[WorkPreferences](t, h.call(who, "GET", "/api/work/preferences", nil, 200))
	}
	if d := prefs(reader); !slices.Equal(d.Columns, defaultListColumns) || d.View != "list" || !d.Shortcuts {
		t.Fatalf("defaults %+v", d)
	}
	h.call(reader, "PUT", "/api/work/preferences", WorkPreferences{Columns: []string{"secret"}, View: "list"}, 400)
	h.call(reader, "PUT", "/api/work/preferences", WorkPreferences{Columns: []string{}, View: "grid"}, 400)
	h.call(reader, "PUT", "/api/work/preferences", WorkPreferences{Columns: []string{"due", "status"}, View: "split"}, 200)
	if d := prefs(reader); !slices.Equal(d.Columns, []string{"due", "status"}) || d.View != "split" || d.Shortcuts {
		t.Fatalf("saved %+v", d)
	}
	if prefs(admin).View != "list" || prefs(other).View != "list" {
		t.Fatal("preferences reached someone else")
	}

	typeID := ""
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		if x.Name == "Task" && slices.Contains(p.IssueTypeIDs, x.ID) {
			typeID = x.ID
		}
	}
	add := func(summary, due string, estimate int) Issue {
		t.Helper()
		return decode[Issue](t, h.call(admin, "POST", "/api/work/issues", map[string]any{"projectId": p.ID, "typeId": typeID, "summary": summary, "dueDate": due, "originalEstimate": estimate}, 201))
	}
	a, b := add("Alpha", "2027-02-01", 60), add("Beta", "2027-01-01", 30)
	list := func(who person, path string) []IssueRow {
		t.Helper()
		return decode[IssuePage](t, h.call(who, "GET", path, nil, 200)).Items
	}
	rows := list(reader, "/api/work/issues?project=ONE&sort=due&dir=asc&columns=reporter,estimate,nonsense")
	if len(rows) != 2 || rows[0].Key != b.Key || rows[0].Extra["estimate"] != "30" || rows[0].Extra["reporter"] == "" || len(rows[0].Extra) != 2 || rows[0].Revision != b.Revision {
		t.Fatalf("ascending %+v", rows)
	}
	if rows = list(reader, "/api/work/issues?project=ONE&sort=due&dir=desc"); rows[0].Key != a.Key || rows[0].Extra != nil {
		t.Fatalf("descending %+v", rows)
	}
	for _, f := range orderFields {
		for _, dir := range []string{"asc", "desc"} {
			for _, path := range []string{"/api/work/issues?sort=" + f + "&dir=" + dir, "/api/work/search?wql=project+%3D+ONE+ORDER+BY+" + f + "+" + dir, "/api/work/search?wql=project+%3D+ONE&sort=" + f + "&dir=" + dir} {
				if len(list(reader, path)) != 2 {
					t.Fatal(path)
				}
			}
		}
	}
	// A chosen heading wins over the query's ORDER BY.
	if rows = list(reader, "/api/work/search?wql=project+%3D+ONE+ORDER+BY+summary+ASC&sort=summary&dir=desc&columns=estimate"); rows[0].Key != b.Key || rows[0].Extra["estimate"] != "30" {
		t.Fatalf("search %+v", rows)
	}

	// Custom fields: a restricted one shows only to who administers.
	for _, restricted := range []bool{false, true} {
		f := decode[Field](t, h.call(admin, "POST", "/api/work/fields", map[string]any{"name": map[bool]string{false: "Owner", true: "Cost"}[restricted], "type": map[bool]string{false: "user", true: "text"}[restricted], "viewAccess": map[bool]string{false: "", true: "administer"}[restricted]}, 201))
		value := any(reader.id)
		if restricted {
			value = "secret"
		}
		a = decode[Issue](t, h.call(admin, "PUT", "/api/work/issues/"+a.Key, map[string]any{"revision": a.Revision, "fields": map[string]any{f.ID: value}}, 200))
		path := "/api/work/issues?q=Alpha&columns=cf:" + f.ID
		if got := list(admin, path); len(got) != 1 || len(got[0].Custom) != 1 {
			t.Fatalf("the administrator's row %+v", got)
		}
		got := list(reader, path)
		if len(got) != 1 || restricted == (len(got[0].Custom) == 1) {
			t.Fatalf("restricted %v, the reader's row %+v", restricted, got)
		}
		if !restricted && string(got[0].Custom[f.ID]) != `"rita"` {
			t.Fatalf("a person's name %s", got[0].Custom[f.ID])
		}
	}
	for _, who := range []person{stranger, other} {
		if len(list(who, "/api/work/issues?columns=reporter,parent&sort=status&dir=asc")) != 0 {
			t.Fatal("an outsider sees issues")
		}
	}
}
