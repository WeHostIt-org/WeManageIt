package work

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"wemanageit/internal/platform/tenant"
)

// TestSearchFiltersDashboards covers WK4: search, export, quick lookup,
// bulk edits, saved filters with sharing and subscriptions, dashboards and
// board queries, each only ever showing what the person may browse.
func TestSearchFiltersDashboards(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	op := h.person("otto", "operator", "")
	pat := h.person("pat", "operator", "")
	ctxP := tenant.With(context.Background(), tenant.Platform)
	// Core's API as the caller, for bulk edits.
	api := http.NewServeMux()
	h.m.Register(api)
	h.m.API = api
	ty := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		ty[x.Name] = x.ID
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Operations", Template: "software"}, 201)
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "SEC", Name: "Security", Template: "software"}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/OPS/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/OPS/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: op.id, Permissions: []string{"browse", "create", "edit"}},
		{PrincipalKind: "user", PrincipalID: pat.id, Permissions: []string{"browse"}},
	}}, 200)
	mk := func(p person, project, summary string) Issue {
		return decode[Issue](t, h.call(p, "POST", "/api/work/issues", IssueInput{ProjectID: project, TypeID: ty["Task"], Summary: summary}, 201))
	}
	o1 := mk(op, "OPS", "Rotate the backup keys")
	mk(op, "OPS", "=HYPERLINK(\"http://example.com\")")
	s1 := mk(admin, "SEC", "Secret incident on the backup host")

	search := func(p person, wql string) IssuePage {
		t.Helper()
		return decode[IssuePage](t, h.call(p, "GET", "/api/work/search?wql="+url.QueryEscape(wql), nil, 200))
	}
	// Search never shows another project's issues, by words or by name.
	if got := search(op, `summary ~ backup`); got.Total != 1 || got.Items[0].Key != o1.Key {
		t.Fatalf("op found %+v", got)
	}
	if got := search(admin, `summary ~ backup`); got.Total != 2 {
		t.Fatalf("admin found %d", got.Total)
	}
	if got := search(op, `project = SEC`); got.Total != 0 {
		t.Fatalf("op saw %d issues of a project they may not browse", got.Total)
	}
	if got := search(op, `key = `+s1.Key); got.Total != 0 {
		t.Fatal("op found a hidden issue by key")
	}
	// A query error says where.
	bad := h.resp(op, "GET", "/api/work/search?wql="+url.QueryEscape(`statuss = Done`), nil)
	if bad.Code != 400 || !strings.Contains(bad.Body.String(), `"wql"`) {
		t.Fatalf("bad query: %d %s", bad.Code, bad.Body.String())
	}
	// Quick lookup for Ctrl+K.
	if got := decode[[]IssueRow](t, h.call(op, "GET", "/api/work/quick?q="+s1.Key, nil, 200)); len(got) != 0 {
		t.Fatal("quick lookup showed a hidden issue")
	}
	if got := decode[[]IssueRow](t, h.call(admin, "GET", "/api/work/quick?q="+s1.Key, nil, 200)); len(got) != 1 {
		t.Fatal("quick lookup missed an issue")
	}
	// Suggestions offer only the projects one may browse.
	sugg := string(h.call(op, "GET", "/api/work/wql/suggest?q="+url.QueryEscape("project = "), nil, 200))
	if strings.Contains(sugg, "SEC") || !strings.Contains(sugg, "OPS") {
		t.Fatalf("suggestions: %s", sugg)
	}
	// Export keeps spreadsheets from running formulas and is limited.
	csv := string(h.call(op, "GET", "/api/work/search/export?format=csv&wql="+url.QueryEscape("project = OPS"), nil, 200))
	if !strings.Contains(csv, `'=HYPERLINK`) || strings.Contains(csv, "Secret") {
		t.Fatalf("export: %s", csv)
	}
	// The limit counts by clock minute, which may turn while this runs: one
	// more than two minutes allow is refused at least once.
	limited := 0
	for i := 0; i < 2*exportsPerMinute+1; i++ {
		if h.resp(pat, "GET", "/api/work/search/export?format=json&wql=", nil).Code == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited == 0 {
		t.Fatal("exports are not limited")
	}
	// Bulk edits go issue by issue with the caller's rights.
	res := decode[BulkResult](t, h.call(op, "POST", "/api/work/bulk", BulkInput{Keys: []string{o1.Key, s1.Key}, Priority: "high"}, 200))
	if len(res.Changed) != 1 || res.Changed[0] != o1.Key || len(res.Failed) != 1 || res.Failed[0].Message != "Not found" {
		t.Fatalf("bulk: %+v", res)
	}
	res = decode[BulkResult](t, h.call(pat, "POST", "/api/work/bulk", BulkInput{Keys: []string{o1.Key}, Priority: "low"}, 200))
	if len(res.Changed) != 0 {
		t.Fatal("a person without Edit Issues changed an issue in bulk")
	}
	h.call(op, "POST", "/api/work/bulk", BulkInput{WQL: "project = OPS"}, 400)

	// Saved filters are private until shared.
	f := decode[Filter](t, h.call(op, "POST", "/api/work/filters", FilterInput{Name: "Backups", WQL: `summary ~ backup`}, 201))
	h.call(op, "POST", "/api/work/filters", FilterInput{Name: "backups", WQL: `summary ~ x`}, 409)
	h.call(op, "POST", "/api/work/filters", FilterInput{Name: "Broken", WQL: `summary ~`}, 400)
	h.call(pat, "GET", "/api/work/filters/"+f.ID, nil, 404)
	h.call(admin, "GET", "/api/work/filters/"+f.ID, nil, 404)
	if list := decode[[]Filter](t, h.call(pat, "GET", "/api/work/filters", nil, 200)); len(list) != 0 {
		t.Fatal("a private filter was listed")
	}
	f = decode[Filter](t, h.call(op, "PUT", "/api/work/filters/"+f.ID, FilterInput{Name: "Backups", WQL: `summary ~ backup`, Shares: []Share{{Kind: "user", ID: pat.id}}, Version: f.Version}, 200))
	h.call(op, "PUT", "/api/work/filters/"+f.ID, FilterInput{Name: "Backups", WQL: `summary ~ backup`, Version: 1}, 409)
	shared := decode[Filter](t, h.call(pat, "GET", "/api/work/filters/"+f.ID, nil, 200))
	if shared.Mine {
		t.Fatal("a shared filter says it is mine")
	}
	h.call(pat, "PUT", "/api/work/filters/"+f.ID, FilterInput{Name: "Mine now", WQL: "", Version: f.Version}, 403)
	h.call(pat, "DELETE", "/api/work/filters/"+f.ID, nil, 403)

	// Subscriptions run as the subscriber, with their rights, at send time.
	h.call(pat, "PUT", "/api/work/filters/"+f.ID+"/subscription", SubscriptionInput{Every: "day"}, 200)
	h.call(pat, "PUT", "/api/work/filters/"+f.ID+"/subscription", SubscriptionInput{Every: "minute"}, 400)
	due := func() {
		if _, err := h.m.DB.Exec(ctxP, `UPDATE work_filter_subscriptions SET next_at=now()-interval '1 minute'`); err != nil {
			t.Fatal(err)
		}
		h.mu.Lock()
		h.notice = nil
		h.mu.Unlock()
		h.m.SweepSubscriptions(context.Background())
	}
	due()
	h.mu.Lock()
	got := append([]Notice{}, h.notice...)
	h.mu.Unlock()
	if len(got) != 1 || got[0].UserID != pat.id || !strings.Contains(got[0].Body, o1.Key) || strings.Contains(got[0].Body, s1.Key) || strings.Contains(got[0].Body, "Secret") {
		t.Fatalf("subscription notices: %+v", got)
	}
	// Unshared, the subscription ends and nothing more is sent.
	h.call(op, "PUT", "/api/work/filters/"+f.ID, FilterInput{Name: "Backups", WQL: `summary ~ backup`, Version: shared.Version}, 200)
	due()
	if len(h.notice) != 0 {
		t.Fatal("an unshared filter was still sent")
	}
	var subs int
	_ = h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM work_filter_subscriptions`).Scan(&subs)
	if subs != 0 {
		t.Fatal("the subscription outlived the share")
	}

	// Dashboards: gadgets compute for the viewer.
	adminFilter := decode[Filter](t, h.call(admin, "POST", "/api/work/filters", FilterInput{Name: "All", WQL: `summary ~ backup`}, 201))
	d := decode[Dashboard](t, h.call(op, "POST", "/api/work/dashboards", DashboardInput{Name: "Team", Shares: []Share{{Kind: "everyone"}}, Gadgets: []Gadget{
		{Kind: "stats", Title: "By Status", WQL: "summary ~ backup", Field: "project"},
		{Kind: "results", Title: "Admin's", FilterID: adminFilter.ID},
		{Kind: "table", Title: "Grid", WQL: "", Field: "status", YField: "priority"},
		{Kind: "created-resolved", Days: 7},
		{Kind: "sla"},
		{Kind: "activity"},
		{Kind: "assigned"},
	}}, 201))
	h.call(op, "POST", "/api/work/dashboards", DashboardInput{Name: "Bad", Gadgets: []Gadget{{Kind: "stats", Field: "secret_column"}}}, 400)
	gadget := func(p person, i int) GadgetData {
		return decode[GadgetData](t, h.call(p, "GET", "/api/work/dashboards/"+d.ID+"/gadgets/"+d.Gadgets[i].ID, nil, 200))
	}
	if g := gadget(admin, 0); g.Total != 2 {
		t.Fatalf("admin's stats: %+v", g)
	}
	if g := gadget(pat, 0); g.Total != 1 || strings.Contains(strings.Join(g.Categories, ","), "SEC") {
		t.Fatalf("pat's stats: %+v", g)
	}
	if g := gadget(pat, 1); g.Note == "" || len(g.Items) != 0 {
		t.Fatalf("a filter pat may not open fed a gadget: %+v", g)
	}
	if g := gadget(admin, 1); len(g.Items) != 2 {
		t.Fatalf("admin's results: %+v", g)
	}
	for i := 2; i < len(d.Gadgets); i++ {
		gadget(pat, i)
	}
	if g := gadget(pat, 5); strings.Contains(strings.ToLower(jsonOf(g)), "secret") {
		t.Fatal("the activity stream showed a hidden issue")
	}
	h.call(pat, "PUT", "/api/work/dashboards/"+d.ID, DashboardInput{Name: "Mine", Version: d.Version}, 403)
	h.call(pat, "GET", "/api/work/dashboards/"+d.ID+"/gadgets/nope", nil, 404)
	private := decode[Dashboard](t, h.call(admin, "POST", "/api/work/dashboards", DashboardInput{Name: "Private"}, 201))
	h.call(pat, "GET", "/api/work/dashboards/"+private.ID, nil, 404)
	h.call(op, "DELETE", "/api/work/dashboards/"+d.ID, nil, 204)

	// A board's WQL filter and query swimlanes.
	board := decode[Board](t, h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "OPS", Name: "Flow", Kind: "kanban"}, 201))
	cfg := board.Config
	cfg.Filter = "summary ~ backup OR summary ~ HYPERLINK"
	cfg.Swimlane = "query"
	cfg.Lanes = []QueryLane{{Name: "Backups", WQL: "summary ~ backup"}}
	board = decode[Board](t, h.call(admin, "PUT", "/api/work/boards/"+board.ID, BoardInput{Name: "Flow", Config: &cfg, Version: board.Version}, 200))
	view := decode[BoardView](t, h.call(pat, "GET", "/api/work/boards/"+board.ID+"/cards", nil, 200))
	if len(view.Cards) != 2 {
		t.Fatalf("filtered board shows %d cards", len(view.Cards))
	}
	for _, c := range view.Cards {
		if want := map[bool]int{true: 0, false: 1}[c.Key == o1.Key]; c.Lane != want {
			t.Fatalf("%s in lane %d, want %d", c.Key, c.Lane, want)
		}
	}
	bad2 := cfg
	bad2.Lanes = nil
	h.call(admin, "PUT", "/api/work/boards/"+board.ID, BoardInput{Name: "Flow", Config: &bad2, Version: board.Version}, 400)
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
