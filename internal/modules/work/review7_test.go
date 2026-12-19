package work

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

type fakeFeedTokens struct{ made int }

func (f *fakeFeedTokens) Active(context.Context, string) (bool, error) { return f.made > 0, nil }
func (f *fakeFeedTokens) Make(context.Context, *http.Request) (string, error) {
	f.made++
	return "wmical_new", nil
}

// TestPlanningReview covers the WK7 security review: the feed's route
// right, public links and desks; applying scenarios with conflicts; one
// move per call; the bounded, dated timeline; dates in order and in range;
// plan and goal visibility and caps; absence privacy; hidden risk links;
// capacity; and scheduling a trashed issue.
func TestPlanningReview(t *testing.T) {
	h := newHarness(t)
	h.m.Now = func() time.Time { return time.Date(2027, 3, 1, 9, 0, 0, 0, time.UTC) }
	admin := h.person("ada", "admin", "")
	lead := h.person("lena", "operator", "")
	viewer := h.person("vic", "viewer", "")
	mate := h.person("max", "operator", "")
	ty := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		ty[x.Name] = x.ID
	}
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "ROAD", Name: "Roadmap", Template: "software", LeadID: lead.id}, 201)
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "SEC", Name: "Secret", Template: "software", LeadID: admin.id}, 201)
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "HELP", Name: "Help", Template: "software", LeadID: lead.id}, 201)
	for _, key := range []string{"ROAD", "HELP"} {
		rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/"+key+"/rules", nil, 200))
		h.call(admin, "PUT", "/api/work/projects/"+key+"/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
			{PrincipalKind: "user", PrincipalID: viewer.id, Permissions: []string{"browse"}},
		}}, 200)
	}
	day := func(s string) *string { return &s }
	newIssue := func(p person, in IssueInput) Issue {
		return decode[Issue](t, h.call(p, "POST", "/api/work/issues", in, 201))
	}
	e1 := newIssue(lead, IssueInput{ProjectID: "ROAD", TypeID: ty["Epic"], Summary: "Late one", DueDate: day("2027-04-20")})
	e2 := newIssue(lead, IssueInput{ProjectID: "ROAD", TypeID: ty["Epic"], Summary: "Early one", DueDate: day("2027-03-10")})
	undated := newIssue(lead, IssueInput{ProjectID: "ROAD", TypeID: ty["Epic"], Summary: "No dates"})
	secret := newIssue(admin, IssueInput{ProjectID: "SEC", TypeID: ty["Epic"], Summary: "Hidden", DueDate: day("2027-03-12")})
	ticket := newIssue(lead, IssueInput{ProjectID: "HELP", TypeID: ty["Task"], Summary: "Customer ticket", DueDate: day("2027-03-15")})

	// 4. The timeline: a bounded window, dated issues only, by date.
	tl := decode[Timeline](t, h.call(viewer, "GET", "/api/work/timeline?projects=ROAD&from=2027-01-01&to=2027-12-31", nil, 200))
	if len(tl.Items) != 2 || tl.Items[0].Key != e2.Key || tl.Items[1].Key != e1.Key {
		t.Fatalf("the timeline is not dated issues by date: %+v", tl.Items)
	}
	h.call(viewer, "GET", "/api/work/timeline?from=2027-01-01&to=2030-01-01", nil, 400)
	_ = undated

	// 5 and 6. Start not after due on every path; dates within 1970 to 2200.
	is := decode[Issue](t, h.call(lead, "GET", "/api/work/issues/"+e1.Key, nil, 200))
	h.call(lead, "PUT", "/api/work/issues/"+e1.Key, IssueUpdate{Revision: is.Revision, StartDate: day("2027-05-01")}, 400)
	is = decode[Issue](t, h.call(lead, "PUT", "/api/work/issues/"+e1.Key, IssueUpdate{Revision: is.Revision, StartDate: day("2027-04-01")}, 200))
	if is.StartDate != "2027-04-01" {
		t.Fatalf("the update did not keep the start date: %q", is.StartDate)
	}
	h.call(lead, "PUT", "/api/work/issues/"+e1.Key, IssueUpdate{Revision: is.Revision, DueDate: day("2027-03-20")}, 400)
	h.call(lead, "PUT", "/api/work/issues/"+e1.Key, IssueUpdate{Revision: is.Revision, DueDate: day("1969-12-31")}, 400)
	h.call(lead, "PUT", "/api/work/issues/"+e2.Key+"/schedule", ScheduleInput{DueDate: day("2201-01-01")}, 400)
	h.call(lead, "POST", "/api/work/issues", IssueInput{ProjectID: "ROAD", TypeID: ty["Epic"], Summary: "Ancient", DueDate: day("1900-01-01")}, 400)

	// 10. A plan that is not shared is its owner's alone, administrators
	// included; 7. the list decides visibility in the query.
	plan := decode[Plan](t, h.call(lead, "POST", "/api/work/plans", PlanInput{Name: "Mine", ProjectIDs: []string{"ROAD"}}, 201))
	h.call(admin, "GET", "/api/work/plans/"+plan.ID, nil, 404)
	if list := decode[[]Plan](t, h.call(admin, "GET", "/api/work/plans", nil, 200)); len(list) != 0 {
		t.Fatalf("an administrator lists a private plan: %+v", list)
	}
	h.call(lead, "PUT", "/api/work/plans/"+plan.ID, PlanInput{Name: "Mine", ProjectIDs: []string{"ROAD"}, Shared: true}, 200)
	if pv := decode[PlanView](t, h.call(admin, "GET", "/api/work/plans/"+plan.ID, nil, 200)); !pv.Plan.CanEdit {
		t.Fatal("an administrator cannot edit a shared plan")
	}
	// Per-owner caps.
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO work_plans(tenant_id,id,name,owner_id) SELECT 1,gen_random_uuid(),'Filler '||g,$1 FROM generate_series(1,$2) g`, mate.id, plansPerOwner); err != nil {
		t.Fatal(err)
	}
	h.call(mate, "POST", "/api/work/plans", PlanInput{Name: "One too many"}, 409)

	// 3. Moves change one issue per call and a rename keeps them.
	sc := decode[Scenario](t, h.call(lead, "POST", "/api/work/plans/"+plan.ID+"/scenarios", ScenarioInput{Name: "Try"}, 201))
	moves := "/api/work/plans/" + plan.ID + "/scenarios/" + sc.ID + "/moves/"
	h.call(lead, "PUT", moves+e1.Key, ScenarioMove{DueDate: "2027-05-10"}, 200)
	h.call(lead, "PUT", moves+e2.Key, ScenarioMove{StartDate: "2027-03-05"}, 200)
	h.call(lead, "PUT", moves+e2.Key, ScenarioMove{StartDate: "2027-03-20"}, 400)
	h.call(lead, "PUT", "/api/work/plans/"+plan.ID+"/scenarios/"+sc.ID, ScenarioInput{Name: "Tried"}, 200)
	pv := decode[PlanView](t, h.call(lead, "GET", "/api/work/plans/"+plan.ID, nil, 200))
	if len(pv.Scenarios) != 1 || len(pv.Scenarios[0].Changes) != 2 {
		t.Fatalf("a rename dropped moves: %+v", pv.Scenarios)
	}

	// 2. Apply: confirmed on the server, only moved dates, an empty side
	// never clears, changed issues conflict.
	is = decode[Issue](t, h.call(lead, "GET", "/api/work/issues/"+e1.Key, nil, 200))
	h.call(lead, "PUT", "/api/work/issues/"+e1.Key, IssueUpdate{Revision: is.Revision, Summary: day("Late one, renamed")}, 200)
	h.call(lead, "POST", "/api/work/plans/"+plan.ID+"/scenarios/"+sc.ID+"/apply", ApplyInput{}, 400)
	res := decode[ApplyResult](t, h.call(lead, "POST", "/api/work/plans/"+plan.ID+"/scenarios/"+sc.ID+"/apply", ApplyInput{Confirm: true}, 200))
	if len(res.Applied) != 1 || res.Applied[0] != e2.Key || len(res.Conflicted) != 1 || res.Conflicted[0] != e1.Key {
		t.Fatalf("apply: %+v", res)
	}
	is = decode[Issue](t, h.call(lead, "GET", "/api/work/issues/"+e2.Key, nil, 200))
	if is.StartDate != "2027-03-05" || deref(is.DueDate) != "2027-03-10" {
		t.Fatalf("apply wrote more than the move: %q %q", is.StartDate, deref(is.DueDate))
	}
	if is = decode[Issue](t, h.call(lead, "GET", "/api/work/issues/"+e1.Key, nil, 200)); deref(is.DueDate) != "2027-04-20" {
		t.Fatal("a conflicted issue was moved")
	}
	h.call(lead, "PUT", "/api/work/plans/"+plan.ID, PlanInput{Name: "Mine", ProjectIDs: []string{"ROAD"}, Shared: true, Archived: true}, 200)
	h.call(lead, "POST", "/api/work/plans/"+plan.ID+"/scenarios/"+sc.ID+"/apply", ApplyInput{Confirm: true}, 409)
	h.call(lead, "PUT", "/api/work/plans/"+plan.ID, PlanInput{Name: "Mine", ProjectIDs: []string{"ROAD", "SEC"}, Shared: true}, 400)
	h.call(admin, "PUT", "/api/work/plans/"+plan.ID, PlanInput{Name: "Mine", ProjectIDs: []string{"ROAD", "SEC"}, Shared: true}, 200)

	// 11. Editing a risk keeps a linked issue the editor cannot see.
	risk := decode[Risk](t, h.call(admin, "POST", "/api/work/plans/"+plan.ID+"/risks", RiskInput{Title: "Leak", Likelihood: 2, Impact: 2, IssueKey: secret.Key}, 201))
	h.call(lead, "PUT", "/api/work/plans/"+plan.ID+"/risks/"+risk.ID, RiskInput{Title: "Leak, reworded", Likelihood: 3, Impact: 2}, 200)
	var linked string
	_ = h.m.DB.QueryRow(h.ctx, `SELECT COALESCE(issue_id::text,'') FROM work_plan_risks WHERE id::text=$1`, risk.ID).Scan(&linked)
	if linked != secret.ID {
		t.Fatal("an edit dropped a link the editor could not see")
	}

	// 9 and 12. Absences: team mates see dates, others only numbers;
	// overlapping absences count each day once.
	team := decode[Team](t, h.call(admin, "POST", "/api/work/teams", TeamInput{Name: "Core", Members: []TeamMember{{UserID: lead.id, HoursPerWeek: 40}, {UserID: mate.id, HoursPerWeek: 40}}}, 201))
	h.call(lead, "POST", "/api/work/absences", AbsenceInput{From: "2027-03-03", To: "2027-03-04"}, 201)
	h.call(lead, "POST", "/api/work/absences", AbsenceInput{From: "2027-03-04", To: "2027-03-05"}, 201)
	if seen := decode[[]Absence](t, h.call(mate, "GET", "/api/work/absences?from=2027-03-01&to=2027-03-31", nil, 200)); len(seen) != 2 || seen[0].Note != "" {
		t.Fatalf("a team mate's view: %+v", seen)
	}
	if seen := decode[[]Absence](t, h.call(viewer, "GET", "/api/work/absences?from=2027-03-01&to=2027-03-31", nil, 200)); len(seen) != 0 {
		t.Fatalf("an outsider sees absence dates: %+v", seen)
	}
	capa := decode[TeamCapacity](t, h.call(viewer, "GET", "/api/work/teams/"+team.ID+"/capacity?from=2027-03-01&to=2027-03-12", nil, 200))
	for _, c := range capa.Members {
		if c.UserID != "" || strings.Contains(c.Name, "lena") || strings.Contains(c.Name, "max") {
			t.Fatalf("capacity names people to an outsider: %+v", c)
		}
	}
	capa = decode[TeamCapacity](t, h.call(mate, "GET", "/api/work/teams/"+team.ID+"/capacity?from=2027-03-01&to=2027-03-12", nil, 200))
	for _, c := range capa.Members {
		if c.UserID == lead.id && c.AbsentDays != 3 {
			t.Fatalf("overlapping absences: %+v", c)
		}
	}

	// 13. A trashed issue is not rescheduled.
	h.call(lead, "DELETE", "/api/work/issues/"+e2.Key, nil, 200)
	h.call(lead, "PUT", "/api/work/issues/"+e2.Key+"/schedule", ScheduleInput{DueDate: day("2027-03-11")}, 409)

	// 1. The feed: the route right on every read, the public address,
	// desks left out unless chosen, and a Work route for the address.
	h.call(admin, "PUT", "/api/work/projects/HELP/desk", Desk{Enabled: true}, 200)
	h.m.ICal = ICal{Text: func(s string) string { return s }, Line: func(s string) string { return s + "\r\n" }}
	h.m.ActiveUser = func(_ context.Context, id string) (platform.User, bool) {
		return platform.User{ID: viewer.id, Username: viewer.name, Role: viewer.role}, id == viewer.id
	}
	h.m.FeedOwner = func(_ context.Context, token string) (string, error) { return viewer.id, nil }
	allowed := true
	h.m.FeedCan = func(context.Context, string) bool { return allowed }
	h.m.Base = func(context.Context) string { return "https://work.example.com" }
	pub := http.NewServeMux()
	h.m.RegisterPublic(pub)
	feed := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/work/calendar.ics?token=wmical_x", nil)
		req = req.WithContext(tenant.With(req.Context(), tenant.Platform))
		rec := httptest.NewRecorder()
		pub.ServeHTTP(rec, req)
		return rec
	}
	rec := feed()
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "URL:https://work.example.com/#work/") || strings.Contains(body, ticket.Key) {
		t.Fatalf("the feed: %d %s", rec.Code, body)
	}
	h.call(admin, "PUT", "/api/work/projects/HELP/desk", Desk{Enabled: true, InCalendarFeed: true}, 200)
	if body = feed().Body.String(); !strings.Contains(body, ticket.Key) {
		t.Fatal("a desk chosen for the feed is left out")
	}
	allowed = false
	if rec := feed(); rec.Code != 401 {
		t.Fatalf("a feed without the route right: %d", rec.Code)
	}
	tokens := &fakeFeedTokens{}
	h.m.FeedTokens = tokens
	made := decode[FeedTokenCreated](t, h.call(viewer, "POST", "/api/work/ical-token", nil, 201))
	if made.URL != "https://work.example.com/api/work/calendar.ics?token=wmical_new" {
		t.Fatalf("the Work feed address: %+v", made)
	}
	if st := decode[FeedTokenStatus](t, h.call(viewer, "GET", "/api/work/ical-token", nil, 200)); !st.Active {
		t.Fatal("the status does not show the address")
	}

	// 7. Goals are capped per owner.
	if _, err := h.m.DB.Exec(h.ctx, `INSERT INTO work_goals(tenant_id,id,name,owner_id) SELECT 1,gen_random_uuid(),'Goal '||g,$1 FROM generate_series(1,$2) g`, lead.id, goalsPerOwner); err != nil {
		t.Fatal(err)
	}
	h.call(lead, "POST", "/api/work/goals", GoalInput{Name: fmt.Sprintf("Goal %d", goalsPerOwner+1)}, 409)
}
