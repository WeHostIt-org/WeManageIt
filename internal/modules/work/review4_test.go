package work

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestWK4Review holds a regression test for each finding of the WK4
// security review.
func TestWK4Review(t *testing.T) {
	h := newHarness(t)
	admin := h.person("ada", "admin", "")
	op := h.person("otto", "operator", "")
	pat := h.person("pat", "operator", "")
	ctxP := tenant.With(context.Background(), tenant.Platform)
	ty := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		ty[x.Name] = x.ID
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Operations", Template: "software"}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/OPS/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/OPS/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: op.id, Permissions: []string{"browse", "create", "edit"}},
		{PrincipalKind: "user", PrincipalID: pat.id, Permissions: []string{"browse"}},
	}}, 200)
	mk := func(summary string, labels ...string) Issue {
		return decode[Issue](t, h.call(op, "POST", "/api/work/issues", IssueInput{ProjectID: "OPS", TypeID: ty["Task"], Summary: summary, Labels: labels}, 201))
	}
	mk("Rotate the backup keys", "storage", "keys")
	mk("Check the backup host", "storage")
	due := func() {
		t.Helper()
		if _, err := h.m.DB.Exec(ctxP, `UPDATE work_filter_subscriptions SET next_at=now()-interval '1 minute'`); err != nil {
			t.Fatal(err)
		}
		h.mu.Lock()
		h.notice = nil
		h.mu.Unlock()
		h.m.SweepSubscriptions(context.Background())
	}
	subs := func() int {
		var n int
		_ = h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM work_filter_subscriptions`).Scan(&n)
		return n
	}

	// 1. A subscriber who left the tenant gets nothing, and the
	// subscription ends.
	tina := h.person("tina", "operator", "2")
	tf := decode[Filter](t, h.call(tina, "POST", "/api/work/filters", FilterInput{Name: "Mine", WQL: ""}, 201))
	h.call(tina, "PUT", "/api/work/filters/"+tf.ID+"/subscription", SubscriptionInput{Every: "day"}, 200)
	if _, err := h.m.DB.Exec(ctxP, `UPDATE tenant_members SET removed_at=now() WHERE user_id::text=$1`, tina.id); err != nil {
		t.Fatal(err)
	}
	due()
	if len(h.notice) != 0 || subs() != 0 {
		t.Fatalf("a removed member: %d notices, %d subscriptions", len(h.notice), subs())
	}

	// 4. Editing a filter keeps the subscriptions of people who reach it
	// through a group.
	group := platform.ID()
	if _, err := h.m.DB.Exec(ctxP, `INSERT INTO iam_groups(id,name) VALUES($1,'Ops')`, group); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(ctxP, `INSERT INTO iam_group_members(group_id,user_id) VALUES($1,$2)`, group, pat.id); err != nil {
		t.Fatal(err)
	}
	gf := decode[Filter](t, h.call(op, "POST", "/api/work/filters", FilterInput{Name: "Backups", WQL: `summary ~ backup`, Shares: []Share{{Kind: "group", ID: group}}}, 201))
	h.call(pat, "PUT", "/api/work/filters/"+gf.ID+"/subscription", SubscriptionInput{Every: "day"}, 200)
	h.call(op, "PUT", "/api/work/filters/"+gf.ID, FilterInput{Name: "Backup Work", WQL: `summary ~ backup`, Shares: []Share{{Kind: "group", ID: group}}, Version: gf.Version}, 200)
	due()
	if subs() != 1 || len(h.notice) != 1 || h.notice[0].UserID != pat.id {
		t.Fatalf("group subscriber after an edit: %d subscriptions, notices %+v", subs(), h.notice)
	}

	// 7. Only the owner sees who a filter or dashboard is shared with.
	if got := decode[Filter](t, h.call(pat, "GET", "/api/work/filters/"+gf.ID, nil, 200)); len(got.Shares) != 0 {
		t.Fatalf("a non-owner saw the shares: %+v", got.Shares)
	}
	if got := decode[[]Filter](t, h.call(pat, "GET", "/api/work/filters", nil, 200)); len(got) != 1 || len(got[0].Shares) != 0 {
		t.Fatalf("listed for a non-owner: %+v", got)
	}
	if got := decode[Filter](t, h.call(op, "GET", "/api/work/filters/"+gf.ID, nil, 200)); len(got.Shares) != 1 {
		t.Fatal("the owner lost the shares")
	}
	dash := decode[Dashboard](t, h.call(op, "POST", "/api/work/dashboards", DashboardInput{Name: "Team", Shares: []Share{{Kind: "user", ID: pat.id}},
		Gadgets: []Gadget{{Kind: "stats", Title: "By Label", WQL: "summary ~ backup", Field: "labels"}}}, 201))
	if got := decode[Dashboard](t, h.call(pat, "GET", "/api/work/dashboards/"+dash.ID, nil, 200)); len(got.Shares) != 0 {
		t.Fatal("a non-owner saw a dashboard's shares")
	}
	// 9. Lists come from SQL: someone it is not shared with lists none.
	if got := decode[[]Dashboard](t, h.call(admin, "GET", "/api/work/dashboards", nil, 200)); len(got) != 0 {
		t.Fatalf("admin listed %d dashboards not shared with them", len(got))
	}

	// 9. Stats total every matching issue once and say labels double count.
	g := decode[GadgetData](t, h.call(op, "GET", "/api/work/dashboards/"+dash.ID+"/gadgets/"+dash.Gadgets[0].ID, nil, 200))
	var sum float64
	for _, v := range g.Bars[0].Values {
		sum += v
	}
	if g.Total != 2 || sum != 3 || g.Caveat == "" {
		t.Fatalf("stats: total %d, groups %v, caveat %q", g.Total, sum, g.Caveat)
	}

	// 6. Per-person limits hold under concurrent requests.
	for i := 0; i < maxFilters-3; i++ {
		if _, err := h.m.DB.Exec(ctxP, `INSERT INTO work_filters(tenant_id,id,owner_id,owner_name,name,wql) VALUES(1,$1,$2,'pat',$3,'')`, platform.ID(), pat.id, "f"+platform.ID()); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			h.resp(pat, "POST", "/api/work/filters", FilterInput{Name: "Race " + string(rune('a'+i))})
		}(i)
	}
	wg.Wait()
	var owned int
	_ = h.m.DB.QueryRow(ctxP, `SELECT count(*) FROM work_filters WHERE owner_id=$1`, pat.id).Scan(&owned)
	if owned != maxFilters {
		t.Fatalf("pat owns %d filters, the limit is %d", owned, maxFilters)
	}

	// 5. A field only administrators read is unknown to everyone else.
	h.call(admin, "POST", "/api/work/fields", FieldInput{Name: "Payroll Code", Type: "text", ViewAccess: "administer"}, 201)
	sugg := string(h.call(op, "GET", "/api/work/wql/suggest?q=Payr", nil, 200))
	if strings.Contains(sugg, "Payroll") {
		t.Fatal("suggestions offered an administrators' field")
	}
	if !strings.Contains(string(h.call(admin, "GET", "/api/work/wql/suggest?q=Payr", nil, 200)), "Payroll") {
		t.Fatal("an administrator was not offered their field")
	}
	bad := h.resp(op, "GET", "/api/work/search?wql="+url.QueryEscape(`"Payroll Cod" = x`), nil)
	if bad.Code != 400 || strings.Contains(bad.Body.String(), "Payroll Code") {
		t.Fatalf("a hint named an administrators' field: %s", bad.Body.String())
	}
	if bad := h.resp(op, "GET", "/api/work/search?wql="+url.QueryEscape(`"Payroll Code" = x`), nil); bad.Code != 400 {
		t.Fatalf("an operator searched an administrators' field: %d", bad.Code)
	}

	// 3. The suggester answers odd input instead of failing.
	for _, q := range []string{"(", "a = (", "x ~ \\", "\x00", "status = \"Do", "summary ~ 'x", "\xff\xfe", ")))", "project in (", "ORDER BY"} {
		if r := h.resp(op, "GET", "/api/work/wql/suggest?q="+url.QueryEscape(q)+"&pos=99", nil); r.Code != 200 {
			t.Fatalf("suggest %q: %d %s", q, r.Code, r.Body.String())
		}
	}

	// 2. Per-person search limits, stored in the database.
	// Twice at most: a new minute in between starts a new count.
	limited := false
	for range 2 {
		if _, err := h.m.DB.Exec(ctxP, `UPDATE work_rate SET count=$2 WHERE user_id=$1 AND kind='search'`, op.id, searchesPerMinute); err != nil {
			t.Fatal(err)
		}
		if limited = h.resp(op, "GET", "/api/work/search?wql=", nil).Code == 429; limited {
			break
		}
	}
	if !limited {
		t.Fatal("search past the limit was answered")
	}
	// Work's queries cannot write.
	err := h.m.readQuery(ctxP, func(q querier) error {
		_, err := q.Exec(ctxP, `UPDATE work_issues SET summary='x'`)
		return err
	})
	if err == nil {
		t.Fatal("a Work query wrote")
	}
	// At most 500 values, and three assetsOf() lookups, answered once each.
	var in []string
	for i := 0; i < 6; i++ {
		var vals []string
		for j := 0; j < 90; j++ {
			vals = append(vals, "a")
		}
		in = append(in, "summary IN ("+strings.Join(vals, ",")+")")
	}
	if _, err := ParseWQL(strings.Join(in, " OR ")); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("540 values: %v", err)
	}
	calls := 0
	scope := wqlScope{sees: Viewer{UserID: op.id}.sees, tenant: 1, userID: op.id, projects: []string{}, now: time.Now(), assets: func(context.Context, string) []string { calls++; return []string{"x"} }}
	if _, err := h.m.run(ctxP, scope, `asset = assetsOf("a") OR asset = assetsOf("a") OR asset = assetsOf("b") OR asset = assetsOf("c")`); err != nil || calls != 3 {
		t.Fatalf("assetsOf: %v, %d lookups", err, calls)
	}
	if _, err := h.m.run(ctxP, scope, `asset = assetsOf("a") OR asset = assetsOf("b") OR asset = assetsOf("c") OR asset = assetsOf("d")`); err == nil {
		t.Fatal("a fourth assetsOf() lookup ran")
	}

	// 8. Relative dates are bounded per unit, and days are calendar days.
	if _, err := h.m.run(ctxP, scope, `created > -99999d`); err == nil {
		t.Fatal("a relative date of 99999 days compiled")
	}
	if _, err := h.m.run(ctxP, scope, `created > -9999999m`); err == nil {
		t.Fatal("a relative date of 9999999 minutes compiled")
	}
	// WQL dates are UTC: days and weeks step whole calendar days.
	c := &compiler{m: h.m, ctx: ctxP, s: wqlScope{now: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)}}
	if got, err := c.date(wqlValue{text: "-1d"}); err != nil || !got.Equal(time.Date(2026, 2, 28, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("-1d: %v %v", got, err)
	}
	if got, err := c.date(wqlValue{text: "+522w"}); err != nil || got.Year() != 2036 {
		t.Fatalf("+522w: %v %v", got, err)
	}

	// 9. A board filter that no longer compiles: the board still loads, and
	// only its administrators see why.
	board := decode[Board](t, h.call(admin, "POST", "/api/work/boards", BoardInput{ProjectID: "OPS", Name: "Team", Kind: "kanban"}, 201))
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_boards SET config=jsonb_set(config,'{filter}','"statuss = Done"') WHERE id::text=$1`, board.ID); err != nil {
		t.Fatal(err)
	}
	view := decode[BoardView](t, h.call(admin, "GET", "/api/work/boards/"+board.ID+"/cards", nil, 200))
	if len(view.Cards) != 2 || len(view.Broken) != 1 {
		t.Fatalf("admin view of a broken board: %d cards, broken %v", len(view.Cards), view.Broken)
	}
	view = decode[BoardView](t, h.call(op, "GET", "/api/work/boards/"+board.ID+"/cards", nil, 200))
	if len(view.Cards) != 2 || len(view.Broken) != 0 {
		t.Fatalf("operator view of a broken board: %d cards, broken %v", len(view.Cards), view.Broken)
	}

	// 10. The CSV guard looks past leading whitespace.
	for _, s := range []string{" =1+1", "\t=1", "  @SUM(A1)", " -2"} {
		if !strings.HasPrefix(csvCell(s), "'") {
			t.Fatalf("csvCell(%q) = %q", s, csvCell(s))
		}
	}
}

// TestWQLOddInput: the parser and suggester never panic.
func TestWQLOddInput(t *testing.T) {
	seeds := []string{"", "(", ")", "\"", "'", "a = \"", "a IN (", "a IN (b,", "NOT", "NOT NOT (", "x ~ 'ab", "\x00\x01", "\xff", "ORDER BY ,",
		"created > -1d", "a = f(", "a = f(\"x", "a IS", "a IS NOT", "((((((((((", "a = b AND", "é = ü", "a=\"\\\"", "\"\"\"", "''''"}
	for _, s := range seeds {
		for pos := -1; pos <= len(s)+1; pos++ {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("suggestAt(%q, %d) panicked: %v", s, pos, r)
					}
				}()
				suggestAt(s, pos)
			}()
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("ParseWQL(%q) panicked: %v", s, r)
				}
			}()
			_, _ = ParseWQL(s)
		}()
	}
}

func FuzzSuggestAt(f *testing.F) {
	for _, s := range []string{"a = \"x", "status IN (", "x ~ 'a", "(", "\xff"} {
		f.Add(s, 3)
	}
	f.Fuzz(func(t *testing.T, s string, pos int) {
		if len(s) > maxWQL {
			return
		}
		kind, _, _, from := suggestAt(s, pos)
		if kind == "" || from < 0 || from > len(s) {
			t.Fatalf("suggestAt(%q, %d) = %q from %d", s, pos, kind, from)
		}
	})
}

func FuzzParseWQL(f *testing.F) {
	for _, s := range []string{"a = b", "x IN (1,2)", "created > -1d ORDER BY key", "NOT (a ~ \"b\")"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > maxWQL || !utf8.ValidString(s) {
			return
		}
		_, _ = ParseWQL(s)
	})
}
