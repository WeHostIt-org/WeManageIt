package work

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestPlanning covers WK7: the timeline with rollups, dependencies and
// releases, rescheduling, teams with capacity and absences, plans with
// scenarios and risks, goals, the calendar and its feed, and that none of
// it shows what a person may not browse.
func TestPlanning(t *testing.T) {
	h := newHarness(t)
	h.m.Now = func() time.Time { return time.Date(2027, 3, 1, 9, 0, 0, 0, time.UTC) }
	admin := h.person("ada", "admin", "")
	lead := h.person("lena", "operator", "")
	viewer := h.person("vic", "viewer", "")
	outsider := h.person("sam", "operator", "")
	ty := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		ty[x.Name] = x.ID
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "ROAD", Name: "Roadmap", Template: "software", LeadID: lead.id}, 201)
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "SEC", Name: "Secret", Template: "software", LeadID: admin.id}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/ROAD/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/ROAD/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: viewer.id, Permissions: []string{"browse"}},
	}}, 200)
	day := func(s string) *string { return &s }
	est := func(n int) *int { return &n }
	newIssue := func(p person, in IssueInput) Issue {
		return decode[Issue](t, h.call(p, "POST", "/api/work/issues", in, 201))
	}
	e1 := newIssue(lead, IssueInput{ProjectID: "ROAD", TypeID: ty["Epic"], Summary: "Build the base", DueDate: day("2027-03-20")})
	e2 := newIssue(lead, IssueInput{ProjectID: "ROAD", TypeID: ty["Epic"], Summary: "Ship <b>it</b>", DueDate: day("2027-04-10")})
	newIssue(lead, IssueInput{ProjectID: "ROAD", TypeID: ty["Story"], Summary: "Story one", ParentID: e1.ID, AssigneeID: lead.id, DueDate: day("2027-03-05"), OriginalEstimate: est(600)})
	newIssue(lead, IssueInput{ProjectID: "ROAD", TypeID: ty["Story"], Summary: "Story two", ParentID: e1.ID})
	secret := newIssue(admin, IssueInput{ProjectID: "SEC", TypeID: ty["Epic"], Summary: "Hidden epic", DueDate: day("2027-03-15")})
	var blocks string
	for _, l := range decode[[]LinkType](t, h.call(admin, "GET", "/api/work/link-types", nil, 200)) {
		if l.Outward == "blocks" {
			blocks = l.ID
		}
	}
	h.call(lead, "POST", "/api/work/issues/"+e1.Key+"/links", LinkInput{TypeID: blocks, IssueID: e2.ID}, 201)
	h.call(lead, "POST", "/api/work/projects/ROAD/versions", VersionInput{Name: "1.0", ReleaseDate: day("2027-04-15")}, 201)

	// Rescheduling: edit rights, ordered dates, history and the audit.
	h.call(viewer, "PUT", "/api/work/issues/"+e2.Key+"/schedule", ScheduleInput{StartDate: day("2027-03-10")}, 403)
	h.call(outsider, "PUT", "/api/work/issues/"+e2.Key+"/schedule", ScheduleInput{StartDate: day("2027-03-10")}, 404)
	h.call(lead, "PUT", "/api/work/issues/"+e2.Key+"/schedule", ScheduleInput{StartDate: day("2027-05-01")}, 400)
	h.call(lead, "PUT", "/api/work/issues/"+e2.Key+"/schedule", ScheduleInput{StartDate: day("2027-03-10")}, 200)
	h.call(lead, "PUT", "/api/work/issues/"+e1.Key+"/schedule", ScheduleInput{StartDate: day("2027-03-01")}, 200)
	if is := decode[Issue](t, h.call(lead, "GET", "/api/work/issues/"+e2.Key, nil, 200)); is.StartDate != "2027-03-10" {
		t.Fatalf("start date not kept: %q", is.StartDate)
	}
	var moved int
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_history WHERE field='startDate' AND to_value='2027-03-10'`).Scan(&moved)
	if moved != 1 {
		t.Fatalf("no history for the new start date: %d", moved)
	}

	// The timeline: epics, rollups, a late dependency and the release.
	tl := decode[Timeline](t, h.call(viewer, "GET", "/api/work/timeline?projects=ROAD,SEC&from=2027-01-01&to=2027-12-31", nil, 200))
	find := func(items []TimelineItem, key string) *TimelineItem {
		for i := range items {
			if items[i].Key == key {
				return &items[i]
			}
		}
		return nil
	}
	if len(tl.Items) != 2 || find(tl.Items, secret.Key) != nil {
		t.Fatalf("the viewer's timeline: %+v", tl.Items)
	}
	x1, x2 := find(tl.Items, e1.Key), find(tl.Items, e2.Key)
	if x1.Children != 2 || x1.EstimateMinutes != 600 || x1.CanEdit {
		t.Fatalf("epic rollup for the viewer: %+v", x1)
	}
	if !slices.Contains(x2.BlockedBy, e1.ID) || !x2.Late {
		t.Fatalf("the dependency: %+v", x2)
	}
	if len(tl.Releases) != 1 || tl.Releases[0].Date != "2027-04-15" {
		t.Fatalf("releases: %+v", tl.Releases)
	}
	if all := decode[Timeline](t, h.call(admin, "GET", "/api/work/timeline?from=2027-01-01&to=2027-12-31", nil, 200)); find(all.Items, secret.Key) == nil {
		t.Fatalf("the admin's timeline misses a project: %+v", all.Items)
	}
	if out := decode[Timeline](t, h.call(outsider, "GET", "/api/work/timeline?projects=ROAD", nil, 200)); len(out.Items)+len(out.Releases) != 0 {
		t.Fatalf("an outsider sees the roadmap: %+v", out)
	}

	// Teams, absences and capacity.
	h.call(lead, "POST", "/api/work/teams", TeamInput{Name: "Core"}, 403)
	team := decode[Team](t, h.call(admin, "POST", "/api/work/teams", TeamInput{Name: "Core", Members: []TeamMember{{UserID: lead.id, HoursPerWeek: 40}}}, 201))
	h.call(admin, "POST", "/api/work/teams", TeamInput{Name: "Bad", Members: []TeamMember{{UserID: lead.id, HoursPerWeek: 90}}}, 400)
	h.call(viewer, "POST", "/api/work/absences", AbsenceInput{UserID: lead.id, From: "2027-03-03", To: "2027-03-04"}, 403)
	h.call(lead, "POST", "/api/work/absences", AbsenceInput{From: "2027-03-04", To: "2027-03-03"}, 400)
	ab := decode[Absence](t, h.call(lead, "POST", "/api/work/absences", AbsenceInput{From: "2027-03-03", To: "2027-03-04", Note: "Dentist and family"}, 201))
	// By default only the person, administrators and team mates see the
	// dates; with Everyone, others see them without the note.
	if seen := decode[[]Absence](t, h.call(viewer, "GET", "/api/work/absences?from=2027-03-01&to=2027-03-31", nil, 200)); len(seen) != 0 {
		t.Fatalf("an absence seen outside the team: %+v", seen)
	}
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE work_settings SET absence_visibility='everyone'`); err != nil {
		t.Fatal(err)
	}
	seen := decode[[]Absence](t, h.call(viewer, "GET", "/api/work/absences?from=2027-03-01&to=2027-03-31", nil, 200))
	if len(seen) != 1 || seen[0].Note != "" {
		t.Fatalf("another person's absence note: %+v", seen)
	}
	capa := decode[TeamCapacity](t, h.call(lead, "GET", "/api/work/teams/"+team.ID+"/capacity?from=2027-03-01&to=2027-03-12", nil, 200))
	c := capa.Members[0]
	if c.WorkingDays != 10 || c.AbsentDays != 2 || c.CapacityHours != 64 || c.AssignedHours != 10 || c.AssignedIssues != 1 {
		t.Fatalf("capacity: %+v", c)
	}
	if out := decode[TeamCapacity](t, h.call(outsider, "GET", "/api/work/teams/"+team.ID+"/capacity?from=2027-03-01&to=2027-03-12", nil, 200)); out.Members[0].AssignedIssues != 0 {
		t.Fatalf("an outsider sees the load of projects they cannot browse: %+v", out.Members[0])
	}
	h.call(viewer, "DELETE", "/api/work/absences/"+ab.ID, nil, 403)
	h.call(lead, "DELETE", "/api/work/absences/"+ab.ID, nil, 200)
	var kept int
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM work_absences WHERE removed_at IS NOT NULL`).Scan(&kept)
	if kept != 1 {
		t.Fatal("a removed absence was deleted")
	}

	// Plans: private by default, shared with those who browse a project.
	h.call(lead, "POST", "/api/work/plans", PlanInput{Name: "Spring", ProjectIDs: []string{"SEC"}}, 400)
	plan := decode[Plan](t, h.call(lead, "POST", "/api/work/plans", PlanInput{Name: "Spring", ProjectIDs: []string{"ROAD"}, TeamIDs: []string{team.ID}}, 201))
	h.call(viewer, "GET", "/api/work/plans/"+plan.ID, nil, 404)
	h.call(lead, "PUT", "/api/work/plans/"+plan.ID, PlanInput{Name: "Spring", ProjectIDs: []string{"ROAD"}, TeamIDs: []string{team.ID}, Shared: true}, 200)
	h.call(outsider, "GET", "/api/work/plans/"+plan.ID, nil, 404)
	if list := decode[[]Plan](t, h.call(outsider, "GET", "/api/work/plans", nil, 200)); len(list) != 0 {
		t.Fatalf("an outsider lists the plan: %+v", list)
	}
	pv := decode[PlanView](t, h.call(viewer, "GET", "/api/work/plans/"+plan.ID, nil, 200))
	if pv.Plan.CanEdit || pv.Rollup.Start != "2027-03-01" || pv.Rollup.End != "2027-04-10" || len(pv.Capacity) != 1 {
		t.Fatalf("the shared plan: %+v %+v", pv.Plan, pv.Rollup)
	}
	h.call(viewer, "PUT", "/api/work/plans/"+plan.ID, PlanInput{Name: "Mine"}, 403)
	sc := decode[Scenario](t, h.call(lead, "POST", "/api/work/plans/"+plan.ID+"/scenarios", ScenarioInput{Name: "Later"}, 201))
	h.call(lead, "PUT", "/api/work/plans/"+plan.ID+"/scenarios/"+sc.ID+"/moves/"+secret.Key, ScenarioMove{DueDate: "2027-05-01"}, 400)
	h.call(lead, "PUT", "/api/work/plans/"+plan.ID+"/scenarios/"+sc.ID+"/moves/"+e2.Key, ScenarioMove{StartDate: "2027-03-25", DueDate: "2027-04-20"}, 200)
	pv = decode[PlanView](t, h.call(lead, "GET", "/api/work/plans/"+plan.ID+"?scenario="+sc.ID, nil, 200))
	if x := find(pv.Timeline.Items, e2.Key); !x.Changed || x.Late || x.DueDate != "2027-04-20" {
		t.Fatalf("the scenario's dates: %+v", x)
	}
	if is := decode[Issue](t, h.call(lead, "GET", "/api/work/issues/"+e2.Key, nil, 200)); is.StartDate != "2027-03-10" {
		t.Fatal("a scenario changed the issue before it was applied")
	}
	h.call(lead, "POST", "/api/work/plans/"+plan.ID+"/scenarios/"+sc.ID+"/apply", ApplyInput{}, 400)
	res := decode[ApplyResult](t, h.call(lead, "POST", "/api/work/plans/"+plan.ID+"/scenarios/"+sc.ID+"/apply", ApplyInput{Confirm: true}, 200))
	if !slices.Equal(res.Applied, []string{e2.Key}) {
		t.Fatalf("apply: %+v", res)
	}
	if is := decode[Issue](t, h.call(lead, "GET", "/api/work/issues/"+e2.Key, nil, 200)); is.StartDate != "2027-03-25" || deref(is.DueDate) != "2027-04-20" {
		t.Fatalf("applied dates: %+v", is.StartDate)
	}
	h.call(lead, "POST", "/api/work/plans/"+plan.ID+"/risks", RiskInput{Title: "Leak", Likelihood: 2, Impact: 2, IssueKey: secret.Key}, 400)
	h.call(lead, "POST", "/api/work/plans/"+plan.ID+"/risks", RiskInput{Title: "Supplier late", Likelihood: 4, Impact: 5, IssueKey: e2.Key}, 201)
	if pv = decode[PlanView](t, h.call(viewer, "GET", "/api/work/plans/"+plan.ID, nil, 200)); len(pv.Risks) != 1 || pv.Risks[0].Score != 20 {
		t.Fatalf("risks: %+v", pv.Risks)
	}
	h.call(lead, "DELETE", "/api/work/plans/"+plan.ID+"/scenarios/"+sc.ID, nil, 200)

	// Goals: linked issues and progress only from what you may browse.
	h.call(lead, "POST", "/api/work/goals", GoalInput{Name: "Launch", IssueKeys: []string{secret.Key}}, 400)
	g := decode[Goal](t, h.call(admin, "POST", "/api/work/goals", GoalInput{Name: "Launch", IssueKeys: []string{e1.Key, secret.Key}}, 201))
	if len(g.Issues) != 2 {
		t.Fatalf("the admin's goal: %+v", g)
	}
	goals := decode[[]Goal](t, h.call(viewer, "GET", "/api/work/goals", nil, 200))
	if len(goals) != 1 || len(goals[0].Issues) != 1 || goals[0].Issues[0].Key != e1.Key || goals[0].CanEdit {
		t.Fatalf("the viewer's goals: %+v", goals)
	}
	h.call(lead, "PUT", "/api/work/goals/"+g.ID, GoalInput{Name: "Mine"}, 403)
	// An owner without SEC rights keeps the hidden link when saving.
	h.call(admin, "PUT", "/api/work/goals/"+g.ID, GoalInput{Name: "Launch", IssueKeys: []string{e1.Key, secret.Key}, Status: "at_risk"}, 200)

	// The calendar and its feed.
	cal := decode[WorkCalendar](t, h.call(viewer, "GET", "/api/work/calendar?from=2027-03-01&to=2027-04-30", nil, 200))
	kinds := map[string]int{}
	for _, e := range cal.Entries {
		kinds[e.Kind]++
		if e.Key == secret.Key {
			t.Fatal("the calendar shows a hidden issue")
		}
	}
	if kinds["due"] != 3 || kinds["release"] != 1 {
		t.Fatalf("calendar: %+v", cal.Entries)
	}
	h.call(viewer, "GET", "/api/work/calendar?from=2027-01-01&to=2027-12-31", nil, 400)
	h.m.ICal = ICal{Text: func(s string) string { return strings.ReplaceAll(s, ",", `\,`) }, Line: func(s string) string { return s + "\r\n" }}
	h.m.ActiveUser = func(_ context.Context, id string) (platform.User, bool) {
		if id == viewer.id {
			return platform.User{ID: viewer.id, Username: viewer.name, Role: viewer.role}, true
		}
		return platform.User{}, false
	}
	h.m.FeedOwner = func(_ context.Context, token string) (string, error) {
		switch token {
		case "wmical_viewer":
			return viewer.id, nil
		case "wmical_busy":
			return "", limitedErr{}
		}
		return "", errors.New("no")
	}
	h.m.FeedCan = func(_ context.Context, id string) bool { return id == viewer.id }
	pub := http.NewServeMux()
	h.m.RegisterPublic(pub)
	feed := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/work/calendar.ics?token="+token, nil)
		req = req.WithContext(tenant.With(req.Context(), tenant.Platform))
		rec := httptest.NewRecorder()
		pub.ServeHTTP(rec, req)
		return rec
	}
	if rec := feed("wmical_nobody"); rec.Code != 401 {
		t.Fatalf("a bad token: %d", rec.Code)
	}
	if rec := feed("wmical_busy"); rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("a spent token: %d", rec.Code)
	}
	rec := feed("wmical_viewer")
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "SUMMARY:"+e1.Key+" due: Build the base") || strings.Contains(body, "Hidden epic") || !strings.Contains(body, "DTSTART;VALUE=DATE:20270320") {
		t.Fatalf("the feed: %d %s", rec.Code, body)
	}
}

type limitedErr struct{}

func (limitedErr) Error() string             { return "too often" }
func (limitedErr) RetryAfter() time.Duration { return time.Minute }
