package work

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// fakeKnowledge is a public space "help" with one article and one private
// page, as Docs would hand them over (the private one never).
type fakeKnowledge struct{}

func (fakeKnowledge) Space(_ context.Context, ref string) (string, bool, error) {
	switch ref {
	case "help":
		return "space-help", true, nil
	case "internal":
		return "space-internal", false, nil
	}
	return "", false, errNotFound
}

func (fakeKnowledge) Search(_ context.Context, space, q string, _ int) ([]Article, error) {
	if space != "space-help" {
		return nil, errNotFound
	}
	if q != "" && !strings.Contains("reset your password", strings.ToLower(q)) {
		return []Article{}, nil
	}
	return []Article{{ID: "11111111-1111-1111-1111-111111111111", Title: "Reset Your Password", Excerpt: "Open the sign-in page"}}, nil
}

func (fakeKnowledge) Article(_ context.Context, space, id string) (Article, error) {
	if space != "space-help" || id != "11111111-1111-1111-1111-111111111111" {
		return Article{}, errNotFound
	}
	return Article{ID: id, Title: "Reset Your Password", Body: "Open the sign-in page."}, nil
}

func (fakeKnowledge) Draft(context.Context, *http.Request, string, string, string) (string, error) {
	return "", errNotFound
}

// TestServiceDesk covers WK6: desk settings, request types, the portal's
// access rules and views, organisations, SLAs, queues, canned responses,
// the customer panel and satisfaction.
func TestServiceDesk(t *testing.T) {
	h := newHarness(t)
	ctxP := tenant.With(context.Background(), tenant.Platform)
	for _, sql := range []string{
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'person'`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS email text NOT NULL DEFAULT ''`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS display_name text NOT NULL DEFAULT ''`,
	} {
		if _, err := h.m.DB.Exec(ctxP, sql); err != nil {
			t.Fatal(err)
		}
	}
	admin := h.person("ada", "admin", "")
	lead := h.person("lena", "operator", "")
	agent := h.person("otto", "operator", "")
	outsider := h.person("sam", "operator", "")
	customer := func(name, email string) person {
		p := h.person(name, "viewer", "")
		if _, err := h.m.DB.Exec(ctxP, `UPDATE users SET kind='customer',email=$2 WHERE id=$1`, p.id, email); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cara := customer("cara", "cara@example.com")
	cole := customer("cole", "cole@example.com")
	mona := customer("mona", "mona@example.org")
	h.m.Knowledge = fakeKnowledge{}
	api := http.NewServeMux()
	h.m.Register(api)
	h.m.API = api
	portalMux := http.NewServeMux()
	h.m.RegisterPortal(portalMux)
	portal := func(p person, method, path string, body any, want int) []byte {
		t.Helper()
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		req = req.WithContext(tenant.With(platform.WithUser(req.Context(), platform.User{ID: p.id, Username: p.name, Role: p.role}), tenant.Platform))
		rec := httptest.NewRecorder()
		portalMux.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s as %s: %d, want %d: %s", method, path, p.name, rec.Code, want, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	ty := map[string]string{}
	for _, x := range decode[[]IssueType](t, h.call(admin, "GET", "/api/work/issue-types", nil, 200)) {
		ty[x.Name] = x.ID
	}

	// A Service Desk project starts with its desk on; its rights name the
	// agent, never the customers.
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "HELP", Name: "Help Desk", Template: "servicedesk", LeadID: lead.id}, 201)
	h.call(admin, "POST", "/api/work/projects", ProjectInput{Key: "OPS", Name: "Operations", Template: "tasks", LeadID: lead.id}, 201)
	rules := decode[Rules](t, h.call(admin, "GET", "/api/work/projects/HELP/rules", nil, 200))
	h.call(admin, "PUT", "/api/work/projects/HELP/rules", RulesInput{Fingerprint: rules.Fingerprint, Rules: []Rule{
		{PrincipalKind: "user", PrincipalID: agent.id, Permissions: []string{"browse", "create", "edit", "comment", "transition"}},
	}}, 200)
	if d := decode[Desk](t, h.call(lead, "GET", "/api/work/projects/HELP/desk", nil, 200)); !d.Enabled {
		t.Fatal("the Service Desk template did not turn the desk on")
	}
	h.call(agent, "PUT", "/api/work/projects/HELP/desk", Desk{Enabled: true}, 403)
	h.call(lead, "PUT", "/api/work/projects/HELP/desk", Desk{Enabled: true, KnowledgeSpace: "internal"}, 400)
	h.call(lead, "PUT", "/api/work/projects/HELP/desk", Desk{Enabled: true, Name: "Example Support", Intro: "<b>Hi</b>", KnowledgeSpace: "help", CSAT: true}, 200)

	// Request types: fields of allowed kinds only; conditions point up.
	env := decode[map[string]string](t, h.call(admin, "POST", "/api/work/fields", FieldInput{Name: "Environment", Type: "select", Options: []Option{{Value: "Production"}, {Value: "Staging"}}}, 201))["id"]
	urgent := decode[map[string]string](t, h.call(admin, "POST", "/api/work/fields", FieldInput{Name: "Outage Details", Type: "longtext"}, 201))["id"]
	secret := decode[map[string]string](t, h.call(admin, "POST", "/api/work/fields", FieldInput{Name: "Channel", Type: "text"}, 201))["id"]
	people := decode[map[string]string](t, h.call(admin, "POST", "/api/work/fields", FieldInput{Name: "Approver", Type: "user"}, 201))["id"]
	var fields []Field
	for _, f := range decode[[]Field](t, h.call(admin, "GET", "/api/work/fields", nil, 200)) {
		fields = append(fields, f)
	}
	var prod string
	for _, f := range fields {
		if f.ID == env {
			prod = f.Options[0].ID
		}
	}
	h.call(lead, "POST", "/api/work/projects/HELP/request-types", RequestType{Name: "Bad", TypeID: ty["Bug"]}, 400)
	h.call(lead, "POST", "/api/work/projects/HELP/request-types", RequestType{Name: "Bad", TypeID: ty["Task"], Fields: []RequestField{{FieldID: people}}}, 400)
	h.call(lead, "POST", "/api/work/projects/HELP/request-types", RequestType{Name: "Bad", TypeID: ty["Task"], Fields: []RequestField{{FieldID: urgent, ShowWhen: &ShowWhen{FieldID: env, Equals: prod}}}}, 400)
	rt := decode[RequestType](t, h.call(lead, "POST", "/api/work/projects/HELP/request-types", RequestType{Name: "Get Help", Group: "General", Icon: "help", TypeID: ty["Task"], Fields: []RequestField{
		{FieldID: env, Label: "Where", Required: true},
		{FieldID: urgent, Required: true, ShowWhen: &ShowWhen{FieldID: env, Equals: prod}},
		{FieldID: secret, Hidden: true, Default: json.RawMessage(`"portal"`)},
	}}, 201))
	hiddenType := decode[RequestType](t, h.call(lead, "POST", "/api/work/projects/HELP/request-types", RequestType{Name: "Internal Only", TypeID: ty["Task"], Hidden: true}, 201))

	// Access: nobody but staff until the desk names them.
	portal(cara, "GET", "/portal-api/desks/HELP", nil, 404)
	portal(cara, "GET", "/portal-api/desks/OPS", nil, 404)
	if home := decode[PortalHome](t, portal(cara, "GET", "/portal-api/me", nil, 200)); len(home.Desks) != 0 || !home.Customer {
		t.Fatalf("a customer with no access: %+v", home)
	}
	org := decode[Org](t, h.call(admin, "POST", "/api/work/orgs", Org{Name: "Example Co"}, 201))
	h.call(lead, "POST", "/api/work/orgs", Org{Name: "x"}, 403)
	h.call(admin, "PUT", "/api/work/orgs/"+org.ID+"/members/"+cara.id, nil, 204)
	h.call(admin, "PUT", "/api/work/orgs/"+org.ID+"/members/"+cole.id, nil, 204)
	h.call(agent, "PUT", "/api/work/projects/HELP/desk-access", []DeskAccess{{Kind: "org", PrincipalID: org.ID}}, 403)
	h.call(lead, "PUT", "/api/work/projects/HELP/desk-access", []DeskAccess{{Kind: "org", PrincipalID: org.ID}}, 200)
	desk := decode[PortalDesk](t, portal(cara, "GET", "/portal-api/desks/help", nil, 200))
	if desk.Name != "Example Support" || len(desk.RequestTypes) != 1 || len(desk.RequestTypes[0].Fields) != 2 {
		t.Fatalf("the portal's desk: %+v", desk)
	}
	portal(mona, "GET", "/portal-api/desks/HELP", nil, 404)
	// Customers reach no project through the staff API.
	h.call(cara, "GET", "/api/work/projects/HELP", nil, 404)
	h.call(cara, "GET", "/api/work/projects/HELP/request-types", nil, 404)

	// Raising a request: required and conditional fields, hidden defaults.
	create := func(p person, in PortalRequestInput, want int) PortalRequest {
		return decode[PortalRequest](t, portal(p, "POST", "/portal-api/desks/HELP/requests", in, want))
	}
	portal(cara, "POST", "/portal-api/desks/HELP/requests", PortalRequestInput{RequestTypeID: hiddenType.ID, Summary: "x"}, 400)
	portal(cara, "POST", "/portal-api/desks/HELP/requests", PortalRequestInput{RequestTypeID: rt.ID, Summary: "x"}, 400)
	portal(cara, "POST", "/portal-api/desks/HELP/requests", PortalRequestInput{RequestTypeID: rt.ID, Summary: "x", Fields: map[string]json.RawMessage{env: json.RawMessage(`"` + prod + `"`)}}, 400)
	req := create(cara, PortalRequestInput{RequestTypeID: rt.ID, Summary: "Site down", Description: "<script>x</script>",
		Fields: map[string]json.RawMessage{env: json.RawMessage(`"` + prod + `"`), urgent: json.RawMessage(`"All pages 500"`), secret: json.RawMessage(`"forged"`)}}, 201)
	if !req.Mine || req.Desk != "Example Support" || req.Description != "<script>x</script>" {
		t.Fatalf("the new request: %+v", req)
	}
	var channel string
	_ = h.m.DB.QueryRow(ctxP, `SELECT v.text_value FROM work_field_values v JOIN work_issues i ON i.id=v.issue_id WHERE i.key=$1 AND v.field_id::text=$2`, req.Key, secret).Scan(&channel)
	if channel != "portal" {
		t.Fatalf("a hidden field took %q, not its default", channel)
	}
	// Agents see it as an issue, with the customer panel; the address is
	// masked for agents who do not administer the project.
	if c := decode[CustomerContext](t, h.call(agent, "GET", "/api/work/issues/"+req.Key+"/customer", nil, 200)); !c.Customer || !c.Masked || c.Email != "c***@example.com" {
		t.Fatalf("the agent's customer panel: %+v", c)
	}
	if c := decode[CustomerContext](t, h.call(lead, "GET", "/api/work/issues/"+req.Key+"/customer", nil, 200)); c.Masked || c.Email != "cara@example.com" {
		t.Fatalf("the lead's customer panel: %+v", c)
	}
	h.call(outsider, "GET", "/api/work/issues/"+req.Key+"/customer", nil, 404)

	// The portal shows public comments only; a colleague sees it only once
	// shared; others never.
	h.call(agent, "POST", "/api/work/issues/"+req.Key+"/comments", CommentInput{Body: "internal: VIP", Visibility: "internal"}, 201)
	h.mu.Lock()
	h.notice = nil
	h.mu.Unlock()
	h.call(agent, "POST", "/api/work/issues/"+req.Key+"/comments", CommentInput{Body: "Looking now", Visibility: "public"}, 201)
	view := decode[PortalRequest](t, portal(cara, "GET", "/portal-api/requests/"+req.Key, nil, 200))
	if len(view.Comments) != 1 || view.Comments[0].Body != "Looking now" || !view.Comments[0].Agent {
		t.Fatalf("the customer's comments: %+v", view.Comments)
	}
	h.mu.Lock()
	told := false
	for _, n := range h.notice {
		if n.UserID == cara.id && strings.HasPrefix(n.Link, "/support/") && !strings.Contains(n.Body, "VIP") {
			told = true
		}
	}
	h.mu.Unlock()
	if !told {
		t.Fatal("the customer did not hear of the public reply")
	}
	portal(cole, "GET", "/portal-api/requests/"+req.Key, nil, 404)
	portal(mona, "GET", "/portal-api/requests/"+req.Key, nil, 404)
	portal(cole, "PUT", "/portal-api/requests/"+req.Key+"/share", map[string]string{"orgId": org.ID}, 404)
	portal(cara, "PUT", "/portal-api/requests/"+req.Key+"/share", map[string]string{"orgId": org.ID}, 200)
	portal(cole, "GET", "/portal-api/requests/"+req.Key, nil, 200)
	if list := decode[[]PortalBrief](t, portal(cole, "GET", "/portal-api/requests?scope=org", nil, 200)); len(list) != 1 || list[0].Mine {
		t.Fatalf("the colleague's shared list: %+v", list)
	}
	portal(cole, "PUT", "/portal-api/requests/"+req.Key+"/share", map[string]string{"orgId": ""}, 403)
	portal(cole, "POST", "/portal-api/requests/"+req.Key+"/comments", CommentInput{Body: "Same here"}, 201)
	// Removing the organisation's access hides it again.
	h.call(lead, "PUT", "/api/work/projects/HELP/desk-access", []DeskAccess{{Kind: "user", PrincipalID: cara.id}}, 200)
	portal(cole, "GET", "/portal-api/requests/"+req.Key, nil, 404)
	portal(cara, "GET", "/portal-api/requests/"+req.Key, nil, 200)

	// Files: only those marked for the portal; customers' own uploads are.
	var internalFile string
	att := h.call(agent, "POST", "/api/work/issues/"+req.Key+"/attachments?name=notes.txt", []byte("internal notes"), 201)
	internalFile = decode[Attachment](t, att).ID
	portal(cara, "GET", "/portal-api/requests/"+req.Key+"/attachments/"+internalFile, nil, 404)
	h.call(agent, "PUT", "/api/work/attachments/"+internalFile+"/portal", map[string]bool{"portal": true}, 200)
	portal(cara, "GET", "/portal-api/requests/"+req.Key+"/attachments/"+internalFile, nil, 200)

	// Knowledge base: searched and read through the desk only.
	if list := decode[[]Article](t, portal(cara, "GET", "/portal-api/desks/HELP/articles?q=password", nil, 200)); len(list) != 1 {
		t.Fatalf("articles: %+v", list)
	}
	portal(cara, "GET", "/portal-api/desks/HELP/articles/22222222-2222-2222-2222-222222222222", nil, 404)
	portal(cara, "POST", "/portal-api/desks/HELP/articles/11111111-1111-1111-1111-111111111111/feedback", map[string]bool{"helpful": true}, 204)
	portal(mona, "GET", "/portal-api/desks/HELP/articles?q=password", nil, 404)
	if fb := decode[[]KBFeedback](t, h.call(lead, "GET", "/api/work/projects/HELP/kb-feedback", nil, 200)); len(fb) != 1 || fb[0].Helpful != 1 {
		t.Fatalf("article feedback: %+v", fb)
	}

	// Satisfaction: once, by the reporter, after it is resolved.
	portal(cara, "POST", "/portal-api/requests/"+req.Key+"/rating", CSATInput{Rating: 5}, 409)
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_issues SET resolved_at=now() WHERE key=$1`, req.Key); err != nil {
		t.Fatal(err)
	}
	portal(cara, "POST", "/portal-api/requests/"+req.Key+"/rating", CSATInput{Rating: 9}, 400)
	portal(cara, "POST", "/portal-api/requests/"+req.Key+"/rating", CSATInput{Rating: 4, Comment: "Quick"}, 200)
	portal(cara, "POST", "/portal-api/requests/"+req.Key+"/rating", CSATInput{Rating: 1}, 409)

	// SLAs: a wall-clock first-response goal breaches, warns first; a
	// resolution goal pauses in its pause status.
	var waiting string
	_ = h.m.DB.QueryRow(ctxP, `SELECT id::text FROM work_statuses WHERE category='in_progress' LIMIT 1`).Scan(&waiting)
	h.call(agent, "POST", "/api/work/projects/HELP/slas", SLA{Name: "Respond", Metric: "first_response", TargetMinutes: 60}, 403)
	h.call(lead, "POST", "/api/work/projects/HELP/slas", SLA{Name: "Bad", Metric: "never", TargetMinutes: 60}, 400)
	h.call(lead, "POST", "/api/work/projects/HELP/slas", SLA{Name: "Respond", Metric: "first_response", TargetMinutes: 60, WarnPercent: 50, Match: SLAMatch{RequestTypeIDs: []string{rt.ID}}}, 201)
	h.call(lead, "POST", "/api/work/projects/HELP/slas", SLA{Name: "Resolve", Metric: "resolution", TargetMinutes: 600, PauseStatusIDs: []string{waiting}}, 201)
	start := time.Now()
	h.m.Now = func() time.Time { return start }
	second := create(cara, PortalRequestInput{RequestTypeID: rt.ID, Summary: "Slow", Fields: map[string]json.RawMessage{env: json.RawMessage(`"x"`)}}, 400)
	_ = second
	var staging string
	for _, f := range fields {
		if f.ID == env {
			staging = f.Options[1].ID
		}
	}
	second = create(cara, PortalRequestInput{RequestTypeID: rt.ID, Summary: "Slow", Fields: map[string]json.RawMessage{env: json.RawMessage(`"` + staging + `"`)}}, 201)
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_issues SET created_at=$2 WHERE key=$1`, second.Key, start); err != nil {
		t.Fatal(err)
	}
	states := decode[[]SLAState](t, h.call(agent, "GET", "/api/work/issues/"+second.Key+"/sla", nil, 200))
	if len(states) != 2 {
		t.Fatalf("SLA timers: %+v", states)
	}
	h.mu.Lock()
	h.notice = nil
	h.mu.Unlock()
	h.m.Now = func() time.Time { return start.Add(40 * time.Minute) }
	h.m.SweepSLA(ctxP)
	h.m.Now = func() time.Time { return start.Add(2 * time.Hour) }
	h.m.SweepSLA(ctxP)
	h.m.SweepSLA(ctxP)
	h.mu.Lock()
	var risk, breach int
	for _, n := range h.notice {
		if strings.HasPrefix(n.Title, "SLA At Risk: "+second.Key) {
			risk++
		}
		if strings.HasPrefix(n.Title, "SLA Breached: "+second.Key) {
			breach++
		}
	}
	h.mu.Unlock()
	if risk == 0 || breach == 0 {
		t.Fatalf("SLA notices: %d at risk, %d breached", risk, breach)
	}
	byKey := decode[map[string][]SLAState](t, h.call(agent, "GET", "/api/work/projects/HELP/sla-status?issues="+second.Key+","+req.Key, nil, 200))
	if s := byKey[second.Key]; len(s) != 2 || s[1].Name != "Respond" || s[1].State != "breached" || s[0].State != "running" {
		t.Fatalf("queue SLA states: %+v", byKey)
	}
	h.call(outsider, "GET", "/api/work/projects/HELP/sla-status?issues="+second.Key, nil, 404)
	// The resolution goal pauses while waiting.
	var secondID string
	_ = h.m.DB.QueryRow(ctxP, `SELECT id::text FROM work_issues WHERE key=$1`, second.Key).Scan(&secondID)
	if _, err := h.m.DB.Exec(ctxP, `UPDATE work_issues SET status_id=$2 WHERE id::text=$1`, secondID, waiting); err != nil {
		t.Fatal(err)
	}
	h.m.slaSync(ctxP, secondID)
	h.m.Now = func() time.Time { return start.Add(5 * time.Hour) }
	for _, s := range decode[[]SLAState](t, h.call(agent, "GET", "/api/work/issues/"+second.Key+"/sla", nil, 200)) {
		if s.Name == "Resolve" && (s.State != "paused" || s.ElapsedMinutes != 120) {
			t.Fatalf("a paused resolution goal: %+v", s)
		}
	}
	report := decode[SLAReport](t, h.call(agent, "GET", "/api/work/projects/HELP/sla-report?days=7", nil, 200))
	if len(report.Goals) != 2 || report.CSAT.Count != 1 || report.CSAT.Average != 4 {
		t.Fatalf("the SLA report: %+v", report)
	}

	// Queues: WQL that compiles, known columns, administrators only.
	h.call(agent, "POST", "/api/work/projects/HELP/queues", Queue{Name: "Open"}, 403)
	h.call(lead, "POST", "/api/work/projects/HELP/queues", Queue{Name: "Bad", WQL: "nonsense ==="}, 400)
	h.call(lead, "POST", "/api/work/projects/HELP/queues", Queue{Name: "Bad", Columns: []string{"password"}}, 400)
	h.call(lead, "POST", "/api/work/projects/HELP/queues", Queue{Name: "Urgent", WQL: "priority = highest"}, 201)
	if list := decode[[]Queue](t, h.call(agent, "GET", "/api/work/projects/HELP/queues", nil, 200)); len(list) != 1 || len(list[0].Columns) == 0 {
		t.Fatalf("queues: %+v", list)
	}

	// Canned responses: one's own, and shared ones of desks one may browse.
	h.call(agent, "POST", "/api/work/canned", Canned{Name: "Hello", Body: "Thanks for writing."}, 201)
	h.call(agent, "POST", "/api/work/canned", Canned{Name: "Team", Body: "x", ProjectID: "HELP", Shared: true}, 403)
	h.call(lead, "POST", "/api/work/canned", Canned{Name: "Team", Body: "We are on it.", ProjectID: "HELP", Shared: true}, 201)
	if list := decode[[]Canned](t, h.call(agent, "GET", "/api/work/canned?project=HELP", nil, 200)); len(list) != 2 {
		t.Fatalf("the agent's canned responses: %+v", list)
	}
	if list := decode[[]Canned](t, h.call(outsider, "GET", "/api/work/canned", nil, 200)); len(list) != 0 {
		t.Fatalf("someone else's canned responses leaked: %+v", list)
	}
	h.call(cara, "GET", "/api/work/canned", nil, 403)

	// Customers: service desk administrators see those on their desks'
	// access lists, masked unless they are instance administrators; only
	// those create them.
	if list := decode[[]Customer](t, h.call(lead, "GET", "/api/work/customers", nil, 200)); len(list) == 0 || !list[0].Masked || slices.ContainsFunc(list, func(c Customer) bool { return c.ID == mona.id }) {
		t.Fatalf("the lead's customers: %+v", list)
	}
	h.call(agent, "GET", "/api/work/customers", nil, 403)
	h.call(lead, "POST", "/api/work/customers", CustomerInput{Username: "new"}, 403)
	if list := decode[[]Customer](t, h.call(admin, "GET", "/api/work/customers", nil, 200)); list[0].Masked {
		t.Fatal("an instance administrator saw a masked address")
	}
}

// TestBusinessTime counts working hours across a weekend, a holiday and a
// daylight saving change in America/Toronto.
func TestBusinessTime(t *testing.T) {
	c := SLACalendar{TimeZone: "America/Toronto", Holidays: []string{"2026-12-25"}}
	for d := 1; d <= 5; d++ {
		c.Hours = append(c.Hours, WorkHours{Day: d, Start: "09:00", End: "17:00"})
	}
	cal := c.compile()
	at := func(s string) time.Time {
		loc, _ := time.LoadLocation("America/Toronto")
		x, _ := time.ParseInLocation("2006-01-02 15:04", s, loc)
		return x
	}
	for _, x := range []struct {
		from, to string
		hours    float64
	}{
		{"2026-12-18 16:00", "2026-12-21 10:00", 2}, // Friday to Monday
		{"2026-12-24 16:00", "2026-12-28 10:00", 2}, // over Christmas Day
		{"2026-03-06 16:00", "2026-03-09 10:00", 2}, // over the spring change
		{"2026-12-19 10:00", "2026-12-20 10:00", 0}, // a weekend
		{"2026-12-21 08:00", "2026-12-21 18:00", 8},
	} {
		if got := float64(cal.seconds(at(x.from), at(x.to))) / 3600; got != x.hours {
			t.Errorf("%s to %s: %v hours, want %v", x.from, x.to, got, x.hours)
		}
	}
	var none *calendar
	if none.seconds(at("2026-12-19 10:00"), at("2026-12-19 11:30")) != 5400 {
		t.Error("wall-clock time without a calendar")
	}
	if _, err := checkCalendar(SLACalendar{Name: "x", TimeZone: "Mars/Base"}); err == nil {
		t.Error("an unknown time zone was taken")
	}
	if _, err := checkCalendar(SLACalendar{Name: "x", Hours: []WorkHours{{Day: 1, Start: "17:00", End: "09:00"}}}); err == nil {
		t.Error("hours ending before they start were taken")
	}
}
