package work

import (
	"slices"
	"strings"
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
	// Pinned details stay when a save leaves them out.
	pins := []string{"Due Date", "Priority"}
	h.call(reader, "PUT", "/api/work/preferences", WorkPreferences{Columns: []string{"due"}, View: "split", PinnedFields: pins}, 200)
	h.call(reader, "PUT", "/api/work/preferences", map[string]any{"columns": []string{"due"}, "view": "split"}, 200)
	if d := prefs(reader); !slices.Equal(d.PinnedFields, pins) {
		t.Fatalf("pinned %+v", d)
	}
	// How an issue opens stays as it is when a client leaves it out.
	h.call(reader, "PUT", "/api/work/preferences", WorkPreferences{View: "split", IssueOpens: "window"}, 400)
	h.call(reader, "PUT", "/api/work/preferences", WorkPreferences{View: "split", IssueOpens: "popup"}, 200)
	h.call(reader, "PUT", "/api/work/preferences", WorkPreferences{View: "split"}, 200)
	if p, err := h.m.preferences(h.ctx, reader.id); err != nil || p.IssueOpens != "popup" {
		t.Fatalf("how an issue opens: %+v %v", p, err)
	}
	h.call(reader, "PUT", "/api/work/preferences", WorkPreferences{View: "split", PinnedFields: []string{strings.Repeat("x", 101)}}, 400)
	h.call(reader, "PUT", "/api/work/preferences", WorkPreferences{View: "split", PinnedFields: []string{}}, 200)
	if d := prefs(reader); len(d.PinnedFields) != 0 || len(prefs(admin).PinnedFields) != 0 {
		t.Fatalf("unpinned %+v", d)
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
	voters := "/api/work/issues/" + a.Key + "/voters"
	if got := decode[[]Watcher](t, h.call(reader, "GET", voters, nil, 200)); len(got) != 0 {
		t.Fatalf("voters before a vote %+v", got)
	}
	h.call(reader, "POST", "/api/work/issues/"+a.Key+"/vote", nil, 200)
	if got := decode[[]Watcher](t, h.call(admin, "GET", voters, nil, 200)); len(got) != 1 || got[0].UserID != reader.id {
		t.Fatalf("voters %+v", got)
	}
	h.call(stranger, "GET", voters, nil, 404)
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

	// Groups come before the order, in the list and in a search.
	h.call(admin, "PUT", "/api/work/issues/"+b.Key, map[string]any{"revision": b.Revision, "priority": "low"}, 200)
	c := add("Gamma", "2026-12-31", 0)
	for _, g := range append(slices.Clone(groupFields), "nonsense") {
		list(reader, "/api/work/issues?project=ONE&sort=due&dir=asc&group="+g)
	}
	grouped := func(rows []IssueRow) {
		t.Helper()
		if len(rows) != 3 || rows[0].Key != c.Key || rows[1].Key != a.Key || rows[2].Key != b.Key {
			t.Fatalf("grouped %+v", rows)
		}
	}
	grouped(list(reader, "/api/work/issues?project=ONE&sort=due&dir=asc&group=priority"))
	grouped(decode[IssuePage](t, h.call(reader, "POST", "/api/work/search", SearchInput{WQL: "project = ONE", Sort: "due", Dir: "asc", Group: "priority"}, 200)).Items)

	// A filter saved from a list keeps how the list showed it.
	view := &FilterView{Project: "one", Query: "group=priority&sort=due"}
	saved := decode[Filter](t, h.call(admin, "POST", "/api/work/filters", FilterInput{Name: "By Priority", WQL: "project = ONE", Shares: []Share{{Kind: "everyone"}}, View: view}, 201))
	if saved.View == nil || saved.View.Project != "ONE" || saved.View.Query != view.Query {
		t.Fatalf("saved view %+v", saved.View)
	}
	saved = decode[Filter](t, h.call(admin, "PUT", "/api/work/filters/"+saved.ID, FilterInput{Name: "By Priority", WQL: "project = ONE", Shares: []Share{{Kind: "everyone"}}, Version: saved.Version}, 200))
	if saved.View == nil || saved.View.Query != view.Query {
		t.Fatalf("a change without a view dropped it: %+v", saved.View)
	}
	if got := decode[Filter](t, h.call(reader, "GET", "/api/work/filters/"+saved.ID, nil, 200)); got.View == nil {
		t.Fatal("a shared view came without its list")
	}
	h.call(admin, "POST", "/api/work/filters", FilterInput{Name: "Bad", WQL: "project = ONE", View: &FilterView{Project: "no key"}}, 400)

	// The timeline goes by date, or by rank.
	onTimeline := func(order string) (keys []string) {
		t.Helper()
		for _, i := range decode[Timeline](t, h.call(reader, "GET", "/api/work/timeline?from=2026-12-01&to=2027-03-01&level=0&projects=ONE"+order, nil, 200)).Items {
			keys = append(keys, i.Key)
		}
		return keys
	}
	if got := onTimeline(""); !slices.Equal(got, []string{c.Key, b.Key, a.Key}) {
		t.Fatalf("by date %v", got)
	}
	if got := onTimeline("&order=rank"); !slices.Equal(got, []string{a.Key, b.Key, c.Key}) {
		t.Fatalf("by rank %v", got)
	}

	// It names the dated sprints that touch its days, to who may browse them.
	var board Board
	for _, x := range decode[[]Board](t, h.call(admin, "GET", "/api/work/boards", nil, 200)) {
		if x.Kind == "scrum" {
			board = x
		}
	}
	day := func(s string) *string { return &s }
	h.call(admin, "POST", "/api/work/boards/"+board.ID+"/sprints", SprintInput{Name: "Near", StartsOn: day("2026-12-20"), EndsOn: day("2027-01-03")}, 201)
	h.call(admin, "POST", "/api/work/boards/"+board.ID+"/sprints", SprintInput{Name: "Far", StartsOn: day("2027-06-01"), EndsOn: day("2027-06-14")}, 201)
	during := decode[Timeline](t, h.call(reader, "GET", "/api/work/timeline?from=2026-12-01&to=2027-03-01&projects=ONE", nil, 200)).Sprints
	if len(during) != 1 || during[0].Title != "Near" || during[0].End != "2027-01-03" {
		t.Fatalf("sprints %+v", during)
	}
	if got := decode[Timeline](t, h.call(stranger, "GET", "/api/work/timeline?from=2026-12-01&to=2027-03-01&projects=ONE", nil, 200)).Sprints; got == nil || len(got) != 0 {
		t.Fatalf("a stranger's sprints %+v", got)
	}
}
