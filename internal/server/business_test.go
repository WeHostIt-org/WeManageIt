package server

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/business"
	"wemanageit/internal/modules/work"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Business arrives hidden, its rights reach it through the whole of Core,
// and a customers' organisation made in Work is a company at once.
func TestBusiness(t *testing.T) {
	f := newInfraFixture(t, "business", nil)
	ben := f.user("ben", "viewer")
	var v struct {
		Locks map[string]struct{ Mode string }
	}
	f.decode(f.call(ben, "GET", "/api/me/sections", nil, 200), &v)
	if v.Locks["business"].Mode != "hidden" {
		t.Fatalf("a new workspace is not hidden: %+v", v.Locks)
	}
	f.call(ben, "GET", "/api/business", nil, 200)
	f.call(ben, "GET", "/api/business/companies", nil, 403)
	f.call(ben, "GET", "/api/business/people", nil, 403)

	var org struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/work/orgs", map[string]string{"name": "Tallpine"}, 201), &org)
	var list business.CompanyList
	f.decode(f.call(f.admin, "GET", "/api/business/companies", nil, 200), &list)
	if len(list.Companies) != 1 || list.Companies[0].OrgID != org.ID {
		t.Fatalf("companies %+v", list)
	}
	var free []business.Account
	f.decode(f.call(f.admin, "GET", "/api/business/people/accounts", nil, 200), &free)
	if len(free) < 2 {
		t.Fatalf("accounts of people who work here: %+v", free)
	}

	var me, role struct{ ID string }
	f.decode(f.call(ben, "GET", "/api/me", nil, 200), &me)
	f.decode(f.call(f.admin, "POST", "/api/iam/roles", map[string]any{"name": "Success", "rights": []string{business.CustomersManage}}, 200), &role)
	f.call(f.admin, "POST", "/api/iam/roles/"+role.ID+"/assignments", map[string]string{"principal": "user:" + me.ID}, 200)
	f.call(ben, "POST", "/api/business/companies", map[string]string{"name": "Harbour Dental"}, 200)
	f.call(ben, "POST", "/api/business/lists", map[string]any{"name": "Mine", "query": "kind=customer"}, 200)
	f.call(ben, "POST", "/api/business/export", map[string]any{"parts": []string{"companies"}, "format": "csv"}, 200)
	f.call(ben, "POST", "/api/business/export", map[string]any{"parts": []string{"people"}, "format": "csv"}, 403)
	f.call(ben, "GET", "/api/business/reports.csv", nil, 200)
	f.call(ben, "POST", "/api/business/companies/import", map[string]any{"csv": "Name\nNorthgate", "apply": true}, 200)
	f.call(ben, "GET", "/api/business/people", nil, 403)
}

// The health score reads what Work and uptime monitoring measured, and a
// company's servers come from the inventory.
func TestBusinessSignals(t *testing.T) {
	f := newInfraFixture(t, "bizsignals", nil)
	ctx := tenant.AsPlatform(context.Background())
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.app.Incidents.DB.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	var org struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/work/orgs", map[string]string{"name": "Tallpine"}, 201), &org)
	var list business.CompanyList
	f.decode(f.call(f.admin, "GET", "/api/business/companies", nil, 200), &list)
	c := list.Companies[0]

	server, monitor, watch := platform.ID(), platform.ID(), platform.ID()
	exec(`INSERT INTO uptime_monitors(id,name,type) VALUES($1,'tall','http')`, watch)
	exec(`INSERT INTO uptime_stats(monitor_id,period,bucket,up,down) VALUES($1,'h',now()-interval '1 day',99,1),($1,'h',now()-interval '40 days',0,500),($1,'m',now()-interval '1 day',0,500)`, watch)
	exec(`INSERT INTO inventory_assets(id,key,kind,source,name,fingerprint) VALUES($1,'server:x','server','test','tall-1','\x00'),($2,$3,'uptime-monitor','test','tall','\x00')`, server, monitor, "uptime-monitor:"+watch)
	exec(`INSERT INTO inventory_edges(id,from_id,to_id,type,origin) VALUES($1,$2,$3,'monitored-by','discovered')`, platform.ID(), server, monitor)

	// The monitor is linked itself too, and still counts once.
	f.call(f.admin, "PUT", "/api/business/companies/"+c.ID+"/links/"+server, nil, 200)
	f.call(f.admin, "PUT", "/api/business/companies/"+c.ID+"/links/"+monitor, nil, 200)
	var links business.Links
	f.decode(f.call(f.admin, "GET", "/api/business/companies/"+c.ID+"/links", nil, 200), &links)
	if len(links.Assets) != 2 || links.Hidden != 0 {
		t.Fatalf("links %+v", links)
	}
	// Three requests: one waits, one missed its goal, one was answered in
	// time and rated.
	f.call(f.admin, "POST", "/api/work/projects", map[string]any{"key": "SUP", "name": "Support", "template": "servicedesk"}, 201)
	base := "/api/work/projects/SUP"
	var types []work.IssueType
	f.decode(f.call(f.admin, "GET", "/api/work/issue-types", nil, 200), &types)
	i := slices.IndexFunc(types, func(x work.IssueType) bool { return x.Name == "Task" })
	var rt work.RequestType
	f.decode(f.call(f.admin, "POST", base+"/request-types", work.RequestType{Name: "Help", TypeID: types[i].ID}, 201), &rt)
	var desk work.Desk
	f.decode(f.call(f.admin, "GET", base+"/desk", nil, 200), &desk)
	desk.Enabled = true
	f.call(f.admin, "PUT", base+"/desk", desk, 200)
	for _, s := range []string{"waits", "late", "fine", "someone else's"} {
		f.call(f.admin, "POST", "/portal-api/desks/SUP/requests", work.PortalRequestInput{RequestTypeID: rt.ID, Summary: s}, 201)
	}
	exec(`UPDATE work_issues SET org_id=$1 WHERE summary IN ('waits','late','fine')`, org.ID)
	exec(`UPDATE work_issues SET created_at=now()-interval '9 days' WHERE summary='waits'`)
	exec(`UPDATE work_issues SET resolved_at=now() WHERE summary='fine'`)
	exec(`DELETE FROM work_sla_timers`)
	exec(`DELETE FROM work_slas`)
	exec(`INSERT INTO work_slas(tenant_id,id,project_id,name,metric,target_minutes) SELECT 1,gen_random_uuid(),id,'Reply','first_response',60 FROM work_projects WHERE key='SUP'`)
	exec(`INSERT INTO work_sla_timers(tenant_id,issue_id,sla_id,stopped_at,breached_at) SELECT 1,i.id,s.id,now(),CASE WHEN i.summary='late' THEN now() END FROM work_issues i,work_slas s WHERE i.summary IN ('late','fine')`)
	exec(`INSERT INTO work_csat(tenant_id,issue_id,rating,user_id) SELECT 1,id,4,'x' FROM work_issues WHERE summary='fine'`)
	var h business.HealthList
	f.decode(f.call(f.admin, "GET", "/api/business/health?company="+c.ID, nil, 200), &h)
	if len(h.Health) != 1 {
		t.Fatalf("health %+v", h)
	}
	parts := h.Health[0].Parts
	if !parts[0].Measured || parts[0].Value != 99 || parts[1].Value != 50 || parts[1].Count != 2 || parts[2].Value != 4 || parts[3].Count != 2 || parts[3].Value != 1 {
		t.Fatalf("parts %+v", parts)
	}

	var reports business.Reports
	f.decode(f.call(f.admin, "GET", "/api/business/reports", nil, 200), &reports)
	i = slices.IndexFunc(reports.Reports, func(r business.Report) bool { return r.Report == "support" })
	raised := 0
	for _, v := range reports.Reports[i].Values {
		n, _ := strconv.Atoi(v)
		raised += n
	}
	if x := reports.Reports[i].Metrics; raised != 3 || x[0].Value != "50" || x[1].Value != "" || x[2].Value != "4" {
		t.Fatalf("support %+v", reports.Reports[i])
	}

	// Incidents of what runs on its server are its incidents too.
	env := platform.ID()
	exec(`UPDATE inventory_assets SET source_ref=$2 WHERE id=$1`, server, env)
	for _, on := range []string{env, platform.ID()} {
		id := platform.ID()
		exec(`INSERT INTO incidents(id,title,severity,urgency,source) VALUES($1,'Down',2,'high','manual')`, id)
		exec(`INSERT INTO incident_resources(incident_id,kind,resource_id,environment_id) VALUES($1,'container','c',$2)`, id, on)
	}
	var found struct{ Items []struct{ Title string } }
	f.decode(f.call(f.admin, "GET", "/api/business/incidents?company="+c.ID, nil, 200), &found)
	if len(found.Items) != 1 {
		t.Fatalf("incidents %+v", found)
	}
}

// A follow-up is a task in Work: made, moved, finished and read with the
// person's rights there. A playbook is a Flow that a new customer starts.
func TestBusinessWork(t *testing.T) {
	f := newInfraFixture(t, "bizwork", nil)
	db, ctx := f.app.Incidents.DB, tenant.AsPlatform(context.Background())
	var me struct{ ID string }
	f.decode(f.call(f.admin, "GET", "/api/me", nil, 200), &me)
	var types []work.IssueType
	f.decode(f.call(f.admin, "GET", "/api/work/issue-types", nil, 200), &types)
	f.call(f.admin, "POST", "/api/work/projects", map[string]any{"key": "CUS", "name": "Customers", "template": "kanban"}, 201)
	node := func(id, typ string, p map[string]any) map[string]any {
		return map[string]any{"id": strings.ToLower(id), "name": id, "type": typ, "typeVersion": 1, "position": []int{0, 0}, "parameters": p, "settings": map[string]any{}}
	}
	f.call(f.admin, "POST", "/api/flows", map[string]any{"name": "New Customer", "kind": "graph", "graph": map[string]any{"nodes": []any{
		node("When", "trigger.wmi", map[string]any{"events": []string{"business.customer.added", "business.playbook.started"}}),
		node("Plan", "wmi.work", map[string]any{"operation": "create", "project": "CUS", "summary": "Welcome {{ $('When').item.json.company }}", "assignee": "{{ $('When').item.json.ownerId }}", "labels": []string{"playbook"}, "due": "+14"}),
		node("Step", "wmi.work", map[string]any{"operation": "create", "project": "CUS", "type": "Sub-task", "parent": "{{ $('Plan').item.json.key }}", "summary": "Call {{ $('When').item.json.company }}"}),
	}, "edges": []any{map[string]any{"id": "a", "source": "when", "target": "plan"}, map[string]any{"id": "b", "source": "plan", "target": "step"}}, "settings": map[string]any{}}}, 200)
	var books business.PlaybookList
	f.decode(f.call(f.admin, "GET", "/api/business/playbooks", nil, 200), &books)
	if len(books.Playbooks) != 1 || !books.Playbooks[0].ByHand || books.Playbooks[0].Disabled {
		t.Fatalf("playbooks %+v", books)
	}
	var p business.Person
	f.decode(f.call(f.admin, "POST", "/api/business/people", map[string]string{"name": "Ada", "userId": me.ID}, 200), &p)
	var c business.Company
	f.decode(f.call(f.admin, "POST", "/api/business/companies", map[string]string{"name": "Tallpine", "kind": "customer", "ownerId": p.ID}, 200), &c)
	steps := func(want int) {
		t.Helper()
		n := 0
		for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline) && n < want; time.Sleep(100 * time.Millisecond) {
			if err := db.QueryRow(ctx, `SELECT count(*) FROM work_issues i JOIN work_issues x ON x.id=i.parent_id WHERE i.summary='Call Tallpine' AND x.summary='Welcome Tallpine' AND x.assignee_id=$1 AND x.due_date IS NOT NULL AND 'playbook'=ANY(x.labels)`, me.ID).Scan(&n); err != nil {
				t.Fatal(err)
			}
		}
		if n != want {
			t.Fatalf("%d of %d playbooks ran", n, want)
		}
	}
	steps(1)
	f.call(f.admin, "POST", "/api/business/companies/"+c.ID+"/playbooks/"+books.Playbooks[0].ID, nil, 200)
	steps(2)

	at := time.Now().UTC().AddDate(0, 0, 3).Truncate(time.Hour)
	in := map[string]any{"kind": "call", "companyId": c.ID, "about": "Renewal, and terms", "at": at, "day": at.Format(time.DateOnly), "remindAt": time.Now().Add(-time.Minute)}
	f.call(f.admin, "POST", "/api/business/follow-ups", in, 409) // no project yet
	var set business.Settings
	f.decode(f.call(f.admin, "GET", "/api/business/settings", nil, 200), &set)
	set.TaskProject = "CUS"
	f.call(f.admin, "PUT", "/api/business/settings", set, 200)
	var one business.FollowUp
	f.decode(f.call(f.admin, "POST", "/api/business/follow-ups", in, 200), &one)
	list := func(who *http.Client) []business.FollowUp {
		t.Helper()
		var l business.FollowUpList
		f.decode(f.call(who, "GET", "/api/business/follow-ups", nil, 200), &l)
		return l.FollowUps
	}
	if l := list(f.admin); len(l) != 1 || l[0].About != "Renewal, and terms" || l[0].Account != me.ID || l[0].Day != at.Format(time.DateOnly) || l[0].Key != one.Key {
		t.Fatalf("follow-ups %+v", l)
	}
	// The reminder reaches the person once, in their inbox.
	n := 0
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline) && n == 0; time.Sleep(time.Second) {
		if err := db.QueryRow(ctx, `SELECT count(*) FROM notify_events WHERE type='business.follow_up'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
	}
	if n != 1 {
		t.Fatalf("%d reminders", n)
	}
	later := at.AddDate(0, 0, 7)
	f.call(f.admin, "PUT", "/api/business/follow-ups/"+one.Issue, map[string]any{"at": later, "day": later.Format(time.DateOnly)}, 200)
	if l := list(f.admin); len(l) != 1 || l[0].Day != later.Format(time.DateOnly) || !l[0].At.Equal(later) {
		t.Fatalf("moved %+v", l)
	}
	var cal business.CalendarStatus
	f.decode(f.call(f.admin, "POST", "/api/business/calendar", nil, 200), &cal)
	u, err := url.Parse(cal.URL)
	if err != nil {
		t.Fatal(err)
	}
	if body := string(f.call(http.DefaultClient, "GET", u.RequestURI(), nil, 200)); !strings.Contains(body, "SUMMARY:Renewal\\, and terms (Tallpine)") || !strings.Contains(body, "DTSTART:"+later.Format("20060102T150405Z")) {
		t.Fatalf("calendar %s", body)
	}
	f.call(http.DefaultClient, "GET", u.Path+"?token=wrong", nil, 401)

	f.call(f.admin, "POST", "/api/business/follow-ups/"+one.Issue+"/done", nil, 200)
	f.call(f.admin, "POST", "/api/business/follow-ups/"+one.Issue+"/done", nil, 404)
	var issue struct{ StatusCategory string }
	f.decode(f.call(f.admin, "GET", "/api/work/issues/"+one.Key, nil, 200), &issue)
	var log business.ActivityList
	f.decode(f.call(f.admin, "GET", "/api/business/companies/"+c.ID+"/activities", nil, 200), &log)
	if len(list(f.admin)) != 0 || issue.StatusCategory != "done" || len(log.Activities) != 1 || log.Activities[0].Kind != "call" {
		t.Fatalf("finished: %+v %+v", issue, log)
	}
}

// People see and ask for their own; work logs are hours; absences reach
// Work; and an account ends on the last day once an administrator let it.
func TestBusinessPeople(t *testing.T) {
	f := newInfraFixture(t, "bizpeople", nil)
	db, ctx := f.app.Incidents.DB, tenant.AsPlatform(context.Background())
	ben, dana := f.user("ben", "operator"), f.user("dana", "viewer")
	id := func(c *http.Client) string {
		var me struct{ ID string }
		f.decode(f.call(c, "GET", "/api/me", nil, 200), &me)
		return me.ID
	}
	person := func(name, account, manager string) (p business.Person) {
		f.decode(f.call(f.admin, "POST", "/api/business/people", map[string]string{"name": name, "userId": account, "managerId": manager, "startedOn": "2020-01-01"}, 200), &p)
		return p
	}
	f.call(ben, "GET", "/api/business/me", nil, 404)
	d := person("Dana", id(dana), "")
	b := person("Ben", id(ben), d.ID)
	person("Ada", id(f.admin), "")

	// Without a right: one's own page, and nobody else's.
	f.call(ben, "GET", "/api/business/me", nil, 200)
	for path, want := range map[string]int{
		"people/settings": 403, "people/" + d.ID + "/documents": 403, "people/" + d.ID + "/copy": 403, "personal-data": 403, "letters": 403,
		"time/payroll.csv?from=2027-01-01&until=2027-01-31": 403, "me/team/" + d.ID: 404, "leave?person=" + d.ID: 404,
	} {
		f.call(ben, "GET", "/api/business/"+path, nil, want)
	}
	f.call(dana, "GET", "/api/business/me/team/"+b.ID, nil, 200)

	// Leave that a manager approves is an absence in Work.
	first := time.Now().UTC().AddDate(0, 0, 10)
	for first.Weekday() != time.Monday {
		first = first.AddDate(0, 0, 1)
	}
	var l business.Leave
	f.decode(f.call(ben, "POST", "/api/business/leave", map[string]any{"personId": b.ID, "kind": "vacation", "from": first.Format(time.DateOnly), "until": first.AddDate(0, 0, 1).Format(time.DateOnly)}, 200), &l)
	f.call(ben, "POST", "/api/business/leave/"+l.ID+"/answer", map[string]any{"approve": true}, 404)
	f.call(dana, "POST", "/api/business/leave/"+l.ID+"/answer", map[string]any{"approve": true}, 200)
	n := 0
	if err := db.QueryRow(ctx, `SELECT count(*) FROM work_absences WHERE user_id=$1`, b.UserID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d absences: %v", n, err)
	}

	// A work log is hours of its day.
	f.call(f.admin, "POST", "/api/work/projects", map[string]any{"key": "OPS", "name": "Operations", "template": "kanban"}, 201)
	var types []work.IssueType
	f.decode(f.call(f.admin, "GET", "/api/work/issue-types", nil, 200), &types)
	task := types[slices.IndexFunc(types, func(x work.IssueType) bool { return x.Name == "Task" })]
	var issue struct{ Key string }
	f.decode(f.call(f.admin, "POST", "/api/work/issues", map[string]any{"projectId": "OPS", "typeId": task.ID, "summary": "Patch"}, 201), &issue)
	f.call(f.admin, "POST", "/api/work/issues/"+issue.Key+"/worklogs", map[string]any{"minutes": 90, "startedAt": time.Now().UTC()}, 201)
	var sheet business.Sheet
	f.decode(f.call(f.admin, "GET", "/api/business/time", nil, 200), &sheet)
	if sheet.Total != 90 || len(sheet.Lines) != 1 || sheet.Lines[0].About != "Operations" {
		t.Fatalf("sheet %+v", sheet)
	}

	// The page of a new starter opens without an account.
	var link business.GuestLink
	f.decode(f.call(f.admin, "POST", "/api/business/people/"+d.ID+"/guest", map[string]string{"untilOn": time.Now().UTC().AddDate(0, 0, 5).Format(time.DateOnly)}, 200), &link)
	at, err := url.Parse(link.URL)
	if err != nil {
		t.Fatal(err)
	}
	if r := f.raw(&http.Client{}, "GET", at.Path); !strings.Contains(r, "Dana") {
		t.Fatalf("a starter's page: %.200s", r)
	}

	// The last day was yesterday: the account ends within the minute, once
	// an administrator let it, and not before.
	var c business.Checklist
	f.decode(f.call(f.admin, "POST", "/api/business/checklists", map[string]string{"personId": b.ID, "kind": "leaving", "day": time.Now().UTC().AddDate(0, 0, -1).Format(time.DateOnly)}, 200), &c)
	step := c.Steps[slices.IndexFunc(c.Steps, func(s business.Step) bool { return s.Auto != "" })]
	f.call(dana, "POST", "/api/business/checklists/"+c.ID+"/steps/"+step.ID, map[string]bool{"let": true}, 404)
	f.call(ben, "GET", "/api/me", nil, 200)
	f.call(f.admin, "POST", "/api/business/checklists/"+c.ID+"/steps/"+step.ID, map[string]bool{"let": true}, 200)
	status := ""
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline) && status != "suspended"; time.Sleep(time.Second) {
		if err := db.QueryRow(ctx, `SELECT status FROM users WHERE id=$1`, b.UserID).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status != "active" {
			break
		}
	}
	if status == "active" {
		t.Fatal("the account did not end")
	}
	f.call(ben, "GET", "/api/me", nil, 401)
	t.Log(status)
}

// TestBusinessMoney follows a quote and a purchase through the whole server:
// the private pages open without an account, an accepted quote makes the
// contract, and the time logged in Work counts against its hours.
func TestBusinessMoney(t *testing.T) {
	f := newInfraFixture(t, "bizmoney", nil)
	ben := f.user("ben", "operator")
	var me struct{ ID string }
	f.decode(f.call(ben, "GET", "/api/me", nil, 200), &me)
	f.call(f.admin, "POST", "/api/business/people", map[string]string{"name": "Ben", "userId": me.ID, "startedOn": "2020-01-01"}, 200)

	// Without a right: one's own purchases and expenses, and nothing else.
	f.call(ben, "GET", "/api/business/orders", nil, 200)
	f.call(ben, "GET", "/api/business/expenses", nil, 200)
	for _, path := range []string{"services", "contracts", "quotes", "quotes/settings", "suppliers", "bills", "price-requests", "parts", "expenses.csv"} {
		f.call(ben, "GET", "/api/business/"+path, nil, 403)
	}

	// The customer is an organisation in Work, with hours added for it. Only
	// someone in the directory has hours.
	var admin struct{ ID string }
	f.decode(f.call(f.admin, "GET", "/api/me", nil, 200), &admin)
	f.call(f.admin, "POST", "/api/business/people", map[string]string{"name": "Ada", "userId": admin.ID, "startedOn": "2020-01-01"}, 200)
	f.call(f.admin, "POST", "/api/work/orgs", map[string]string{"name": "Tallpine Outfitters"}, 201)
	var companies business.CompanyList
	f.decode(f.call(f.admin, "GET", "/api/business/companies", nil, 200), &companies)
	customer := companies.Companies[0]
	f.call(f.admin, "POST", "/api/business/time/hours", map[string]any{"day": time.Now().UTC().Format(time.DateOnly), "minutes": 90, "about": "Moved a site", "companyId": customer.ID}, 200)

	var settings business.SalesSettings
	f.decode(f.call(f.admin, "GET", "/api/business/quotes/settings", nil, 200), &settings)
	settings.Sender = "Cedar Loop Hosting"
	f.call(f.admin, "PUT", "/api/business/quotes/settings", settings, 200)
	var quote business.QuotePage
	f.decode(f.call(f.admin, "POST", "/api/business/quotes", map[string]any{"companyId": customer.ID, "name": "Managed hosting", "startsOn": time.Now().UTC().Format(time.DateOnly), "months": 12, "hours": 1,
		"lines": []map[string]any{{"name": "Managed Server", "billed": "month", "quantity": "2", "price": "149", "cost": "61"}}}, 200), &quote)
	var sent business.QuoteSent
	f.decode(f.call(f.admin, "POST", "/api/business/quotes/"+quote.ID+"/send", map[string]string{}, 200), &sent)
	at, err := url.Parse(sent.URL)
	if err != nil {
		t.Fatal(err)
	}
	page := f.raw(&http.Client{}, "GET", at.Path)
	if !strings.Contains(page, "Managed Server") || strings.Contains(page, "61.00") {
		t.Fatalf("the customer's page: %.400s", page)
	}
	digest := regexp.MustCompile(`name="digest" value="([0-9a-f]+)"`).FindStringSubmatch(page)
	if digest == nil {
		t.Fatalf("no form: %.400s", page)
	}
	form := url.Values{"what": {"accept"}, "digest": {digest[1]}, "name": {"Riley Stone"}, "may": {"yes"}}
	resp, err := http.PostForm(f.srv.URL+at.Path, form)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	f.decode(f.call(f.admin, "GET", "/api/business/quotes/"+quote.ID, nil, 200), &quote)
	if quote.State != "accepted" || quote.ContractID == "" {
		t.Fatalf("answer %d, quote %+v", resp.StatusCode, quote.Quote)
	}
	var contract business.ContractPage
	f.decode(f.call(f.admin, "GET", "/api/business/contracts/"+quote.ContractID, nil, 200), &contract)
	if contract.Monthly != "298.00" || contract.UsedMinutes == nil || *contract.UsedMinutes != 90 || len(contract.Files) != 1 {
		t.Fatalf("contract %+v", contract)
	}

	// Ben asks for a purchase, and somebody else approves it.
	var order business.Order
	f.decode(f.call(ben, "POST", "/api/business/orders", map[string]any{"why": "Spare disks", "lines": []map[string]any{{"name": "NVMe Disk", "quantity": 4, "price": "412"}}}, 200), &order)
	if order.State != "asked" {
		t.Fatalf("order %+v", order)
	}
	f.call(ben, "POST", "/api/business/orders/"+order.ID+"/answer", map[string]any{"approve": true}, 403)
	f.call(ben, "POST", "/api/business/orders/"+order.ID+"/place", map[string]any{}, 403)
	f.decode(f.call(f.admin, "POST", "/api/business/orders/"+order.ID+"/answer", map[string]any{"approve": true}, 200), &order)
	if order.State != "approved" {
		t.Fatalf("order %+v", order)
	}
}
