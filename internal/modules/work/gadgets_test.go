package work

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestDashboardGadgets: a dashboard's columns, and the gadgets on sprints,
// time, people and words.
func TestDashboardGadgets(t *testing.T) {
	h := newHarness(t)
	admin, op := h.person("root", "admin", ""), h.person("ada", "operator", "")
	outsider := h.person("eve", "operator", "")
	p := decode[Project](t, h.call(admin, "POST", "/api/work/projects", map[string]any{"key": "GAD", "name": "Gadgets", "template": "scrum"}, 201))
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/GAD/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/GAD/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: op.id, Permissions: []string{"browse", "create", "edit", "assign"}}}}, 200)
	types := decode[[]IssueType](t, h.call(op, "GET", "/api/work/issue-types", nil, 200))
	task := types[slices.IndexFunc(types, func(x IssueType) bool { return x.Name == "Task" })].ID
	points := 3.0
	issue := func(name string) Issue {
		return decode[Issue](t, h.call(op, "POST", "/api/work/issues", map[string]any{"projectId": p.ID, "typeId": task, "summary": name, "storyPoints": points, "originalEstimate": 90, "assigneeId": op.id}, 201))
	}
	a, b := issue("First"), issue("Second")
	boards := decode[[]Board](t, h.call(admin, "GET", "/api/work/boards", nil, 200))
	board := boards[slices.IndexFunc(boards, func(x Board) bool { return x.ProjectID == p.ID && x.Kind == "scrum" })]
	at := func(n int) *string { s := time.Now().UTC().AddDate(0, 0, n).Format(dateLayout); return &s }
	sp := decode[Sprint](t, h.call(admin, "POST", "/api/work/boards/"+board.ID+"/sprints", SprintInput{Name: "One", Goal: "Ship", StartsOn: at(-3), EndsOn: at(6)}, 201))
	h.call(admin, "POST", "/api/work/sprints/"+sp.ID+"/issues", SprintIssues{Add: []string{a.Key, b.Key}}, 200)
	sp = decode[Sprint](t, h.call(admin, "GET", "/api/work/sprints/"+sp.ID, nil, 200))
	h.call(admin, "POST", "/api/work/sprints/"+sp.ID+"/start", SprintInput{Version: sp.Version}, 200)
	h.call(op, "PUT", "/api/work/issues/"+a.Key+"/flag", map[string]any{"flagged": true}, 200)
	// The first was resolved after two days, one of them waiting.
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE work_issues SET created_at=now()-interval '2 days',resolved_at=now() WHERE id::text=$1`, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE work_status_log SET at=now()-interval '2 days'`); err != nil {
		t.Fatal(err)
	}

	in := DashboardInput{Name: "Wall", Layout: "right", Shares: []Share{{Kind: "everyone"}}, Gadgets: []Gadget{
		{Kind: "sprint-health", BoardID: board.ID, Column: 1},
		{Kind: "time-in-status"},
		{Kind: "resolution-time", Days: 14},
		{Kind: "workload", Column: 7},
		{Kind: "text", Text: "**Hello**", Links: []GadgetLink{{Label: "x", URL: "https://example.com"}}},
		{Kind: "links", Text: "dropped", Links: []GadgetLink{{URL: "https://example.com"}, {Label: "Boards", URL: "#Work boards"}}},
		{Kind: "stats", Field: "sprint", Chart: "donut"},
		{Kind: "table", Field: "reporter", YField: "status", Chart: "heat"},
	}}
	d := decode[Dashboard](t, h.call(admin, "POST", "/api/work/dashboards", in, 201))
	if d.Layout != "right" || d.Gadgets[0].Column != 1 || d.Gadgets[3].Column != 1 || len(d.Gadgets[4].Links) != 0 || d.Gadgets[5].Text != "" || d.Gadgets[5].Links[0].Label != "https://example.com" {
		t.Fatalf("saved %+v", d)
	}
	show := func(who person, i int) GadgetData {
		t.Helper()
		return decode[GadgetData](t, h.call(who, "GET", "/api/work/dashboards/"+d.ID+"/gadgets/"+d.Gadgets[i].ID, nil, 200))
	}
	g := show(op, 0)
	if len(g.Sprints) != 1 || g.Sprints[0].DaysLeft != 7 || g.Sprints[0].DaysTotal != 10 || g.Sprints[0].Flagged != 1 || g.Sprints[0].Total != 6 || g.Sprints[0].Committed != 6 {
		t.Fatalf("sprint %+v", g)
	}
	if g = show(outsider, 0); g.Note == "" || len(g.Sprints) != 0 {
		t.Fatalf("a stranger's sprint %+v", g)
	}
	if g = show(op, 1); len(g.Categories) != 1 || g.Bars[0].Values[0] != 2 {
		t.Fatalf("time in status %+v", g)
	}
	if g = show(op, 2); g.Total != 1 || !slices.Contains(g.Bars[0].Values, 2) {
		t.Fatalf("resolution time %+v", g)
	}
	if g = show(op, 3); len(g.Rows) != 1 || !slices.Equal(g.Cells[0], []float64{2, 6, 3}) {
		t.Fatalf("workload %+v", g)
	}
	if g = show(outsider, 3); len(g.Rows) != 0 {
		t.Fatalf("a stranger's workload %+v", g)
	}
	for i := 4; i < len(d.Gadgets); i++ {
		show(op, i)
	}
	if g = show(op, 6); !slices.Contains(g.Categories, "One") {
		t.Fatalf("by sprint %+v", g)
	}

	// What may not be kept.
	for says, bad := range map[string]DashboardInput{
		"layout is":        {Name: "Bad", Layout: "9"},
		"starts with":      {Name: "Bad", Gadgets: []Gadget{{Kind: "links", Links: []GadgetLink{{URL: "javascript:alert(1)"}}}}},
		"chart is":         {Name: "Bad", Gadgets: []Gadget{{Kind: "stats", Chart: "3d"}}},
		"Text is too long": {Name: "Bad", Gadgets: []Gadget{{Kind: "text", Text: strings.Repeat("x", maxGadgetText+1)}}},
	} {
		if got := string(h.call(admin, "POST", "/api/work/dashboards", bad, 400)); !strings.Contains(got, says) {
			t.Errorf("%s: %s", says, got)
		}
	}
}
