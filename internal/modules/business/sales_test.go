package business

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform/tenant"
)

func (b *bench) person(name, account string) Person {
	b.t.Helper()
	var p Person
	b.ada("POST", "/people", map[string]string{"name": name, "userId": account}, 200, &p)
	return p
}

// visit is a stranger on the lead form.
func (b *bench) visit(method, address string, form url.Values) (int, string) {
	b.t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		b.t.Fatal(err)
	}
	mux := http.NewServeMux()
	b.m.RegisterPublic(mux)
	r := httptest.NewRequest(method, u.Path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func TestLeads(t *testing.T) {
	b := newBench(t)
	var told []string
	b.m.Tell = func(_ context.Context, account string, n Note) error {
		told = append(told, account+" "+n.Title)
		return nil
	}
	mo, pri := b.person("Morgan", ""), b.person("Priya", benID)
	var f LeadForm
	b.ada("GET", "/lead-form", nil, 200, &f)
	if f.URL != "" || f.Open || f.KeepDays != 90 {
		t.Fatalf("before anyone saved it: %+v", f)
	}
	set := LeadFormInput{Open: true, Title: "Ask <Us>", Share: "turns", People: []string{mo.ID, pri.ID}, KeepDays: 30}
	b.ada("PUT", "/lead-form", LeadFormInput{Title: "x", Share: "turns", KeepDays: 30}, 400, nil)
	b.ada("PUT", "/lead-form", set, 200, &f)
	first := f.URL
	if code, page := b.visit("GET", f.URL, nil); code != 200 || !strings.Contains(page, "Ask &lt;Us&gt;") || strings.Contains(page, "checked") {
		t.Fatalf("the form %d %s", code, page)
	}
	answer := func(message string, more ...string) (int, string) {
		b.m.visits.counts = nil
		v := url.Values{"person": {"Kim Aldana"}, "name": {"Marlow"}, "email": {"kim@marlow.example"}, "message": {message}}
		for i := 0; i < len(more); i += 2 {
			v.Set(more[i], more[i+1])
		}
		return b.visit("POST", f.URL, v)
	}
	leads := func(state string) (l LeadList) {
		b.ada("GET", "/leads?state="+state, nil, 200, &l)
		return
	}
	answer("We need hosting", "news", "yes")
	answer("And backups", "name", "")
	answer("One more")
	// Two that look like spam stay with nobody; a program's is not kept.
	answer("We bring 500 visitors a day")
	answer("https://a.example https://b.example www.c.example")
	answer("hello", "website", "x")
	l := leads("")
	if len(l.Leads) != 5 || l.Waiting != 3 || !l.Leads[3].Spam || l.Leads[4].OwnerID != "" {
		t.Fatalf("leads %+v", l)
	}
	if l.Leads[2].Owner != "Morgan" || l.Leads[1].Owner != "Priya" || l.Leads[0].Owner != "Morgan" || l.Leads[1].Name != "Kim Aldana" || l.Leads[2].NewsAt == nil || l.Leads[1].NewsAt != nil {
		t.Fatalf("taking turns %+v", l.Leads)
	}
	if len(told) != 1 || told[0] != benID+" New Lead: Kim Aldana" {
		t.Fatalf("told %q", told)
	}
	if code, page := answer("x", "email", "nonsense"); code != 400 || !strings.Contains(page, `role="alert"`) || !strings.Contains(page, "Kim Aldana") {
		t.Fatalf("a wrong address: %d", code)
	}
	b.m.visits.counts = nil
	last := 0
	for range leadsPerMinute + 1 {
		last, _ = b.visit("POST", f.URL, url.Values{"website": {"x"}})
	}
	if last != 429 {
		t.Fatalf("too many at once: %d", last)
	}

	// Rules look for words; nobody fits, nobody gets it.
	set.Share, set.Rules = "rules", []LeadRule{{Words: "hamilton, burlington", PersonID: pri.ID}}
	b.ada("PUT", "/lead-form", set, 200, &f)
	if f.URL != first {
		t.Fatal("saving changed the address")
	}
	var one Lead
	b.ada("POST", "/leads", LeadInput{Name: "Dockside", Message: "Two offices in Burlington"}, 200, &one)
	if one.Owner != "Priya" || one.Source != "added" {
		t.Fatalf("by rule %+v", one)
	}
	b.ada("POST", "/leads", LeadInput{Name: "Elsewhere"}, 200, &one)
	if one.OwnerID != "" {
		t.Fatalf("by rule %+v", one)
	}

	// A deal brings a prospect and a contact who agreed to news, once each.
	var d LeadDeal
	marlow := l.Leads[2]
	b.as("ben", "POST", "/leads/"+marlow.ID+"/deal", nil, 403, nil)
	b.ada("POST", "/leads/"+marlow.ID+"/deal", nil, 200, &d)
	b.ada("POST", "/leads/"+marlow.ID+"/deal", nil, 409, nil)
	var page CompanyPage
	b.ada("GET", "/companies/"+d.CompanyID, nil, 200, &page)
	if page.Kind != "prospect" || page.Owner != "Morgan" || len(page.People) != 1 || page.People[0].NewsAt == nil || page.People[0].Email != "kim@marlow.example" {
		t.Fatalf("company %+v", page)
	}
	b.ada("POST", "/leads/"+l.Leads[0].ID+"/deal", nil, 200, &d)
	b.ada("GET", "/companies/"+d.CompanyID, nil, 200, &page)
	if len(page.People) != 1 || page.People[0].NewsAt == nil {
		t.Fatalf("again %+v", page.People)
	}

	// One that is not a fit goes after its days, and not before.
	b.ada("PUT", "/leads/"+one.ID, LeadChange{State: "unfit"}, 200, nil)
	b.exec(`UPDATE business_leads SET closed_at='2026-12-02' WHERE id=$1`, one.ID)
	ctx := tenant.AsPlatform(context.Background())
	if err := b.m.minute(ctx); err != nil || len(leads("unfit").Leads) != 1 {
		t.Fatalf("too early: %v", err)
	}
	b.exec(`UPDATE business_leads SET closed_at='2026-11-30' WHERE id=$1`, one.ID)
	if err := b.m.minute(ctx); err != nil || len(leads("unfit").Leads) != 0 {
		t.Fatalf("not deleted: %v", err)
	}
	set.Open = false
	b.ada("PUT", "/lead-form", set, 200, nil)
	b.m.visits.counts = nil
	if code, _ := b.visit("GET", f.URL, nil); code != 404 {
		t.Fatalf("a closed form answers %d", code)
	}
	var leaked int
	if err := b.db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action LIKE 'business.lead.%' AND to_jsonb(audit)::text LIKE '%Burlington%'`).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("the audit trail holds what a lead wrote: %d %v", leaked, err)
	}
}

func TestUndoImport(t *testing.T) {
	b := newBench(t)
	send := func(kind, csv string) {
		t.Helper()
		b.ada("POST", "/"+kind+"/import", ImportInput{CSV: csv, Name: kind + ".csv", Apply: true}, 200, nil)
	}
	imports := func() []Import {
		var l ImportList
		b.ada("GET", "/imports", nil, 200, &l)
		return l.Imports
	}
	undo := func(id string) (u UndoResult) {
		t.Helper()
		b.ada("POST", "/imports/"+id+"/undo", nil, 200, &u)
		return
	}
	b.company("Harbour", "customer")
	send("companies", "Name,City\nHarbour,Halifax\nNorthgate,Ottawa\nWorked On,Toronto\nCalled,Toronto")
	b.ada("POST", "/companies/import", ImportInput{CSV: "Name\nOnly Looking"}, 200, nil)
	send("companies", "Name\nHarbour") // changes nothing, so there is nothing to undo
	list := imports()
	if len(list) != 1 || list[0].Created != 3 || list[0].Updated != 1 || !list[0].Undoable || list[0].Name != "companies.csv" {
		t.Fatalf("imports %+v", list)
	}
	for _, c := range b.companies("").Companies {
		switch c.Name {
		case "Worked On":
			c.CompanyInput.Phone = "1"
			b.ada("PUT", "/companies/"+c.ID, c.CompanyInput, 200, nil)
		case "Called":
			b.ada("POST", "/companies/"+c.ID+"/activities", map[string]string{"body": "x"}, 200, nil)
		}
	}
	b.as("ben", "POST", "/imports/"+list[0].ID+"/undo", nil, 404, nil)
	var look UndoResult
	b.ada("GET", "/imports/"+list[0].ID, nil, 200, &look)
	if len(b.companies("").Companies) != 4 {
		t.Fatal("looking changed something")
	}
	did := undo(list[0].ID)
	if did.Removed != 1 || did.Restored != 1 || len(did.Kept) != 2 || look.Removed != did.Removed || look.Restored != 1 || len(look.Kept) != 2 || did.UndoneAt == nil {
		t.Fatalf("looked %+v, did %+v", look, did)
	}
	left := b.companies("").Companies
	if len(left) != 3 || left[1].Name != "Harbour" || left[1].City != "" {
		t.Fatalf("left %+v", left)
	}
	b.ada("POST", "/imports/"+list[0].ID+"/undo", nil, 409, nil)

	// The one who was the main contact is again.
	h := left[1].ID
	b.ada("POST", "/companies/"+h+"/contacts", ContactInput{Name: "Noor", Main: true}, 200, nil)
	send("contacts", "Name,Company,Main\nAvery,Harbour,yes")
	if did = undo(imports()[0].ID); did.Removed != 1 || did.Restored != 1 || len(did.Kept) != 0 {
		t.Fatalf("contacts %+v", did)
	}
	var page CompanyPage
	b.ada("GET", "/companies/"+h, nil, 200, &page)
	if len(page.People) != 1 || !page.People[0].Main {
		t.Fatalf("contacts %+v", page.People)
	}

	// People and their managers, new and old.
	dana := b.person("Dana", "")
	send("people", "Name,Manager\nAlex,\nDana,Alex\nSam,Dana")
	if did = undo(imports()[0].ID); did.Removed != 2 || did.Restored != 1 || len(did.Kept) != 0 {
		t.Fatalf("people %+v", did)
	}
	var all People
	b.ada("GET", "/people", nil, 200, &all)
	if len(all.People) != 1 || all.People[0].ID != dana.ID || all.People[0].ManagerID != "" {
		t.Fatalf("people %+v", all.People)
	}
	// Two weeks on it is too late.
	send("people", "Name\nLate")
	b.exec(`UPDATE business_imports SET created_at='2026-12-10' WHERE undone_at IS NULL`)
	x := imports()
	b.ada("POST", "/imports/"+x[len(x)-1].ID+"/undo", nil, 409, nil)
}

// A customer at risk, or without a word for 90 days, starts playbooks once,
// and again only after it was better in between.
func TestWatch(t *testing.T) {
	b := newBench(t)
	var fired []string
	b.m.Event = func(_ context.Context, event, _, flow string, data map[string]any) int {
		fired = append(fired, strings.TrimPrefix(event, "business.")+" "+data["company"].(string)+" "+data["ownerId"].(string)+flow)
		return 1
	}
	p := b.person("Priya", benID)
	c := b.company("Tallpine", "prospect")
	c.OwnerID = p.ID
	b.ada("PUT", "/companies/"+c.ID, c.CompanyInput, 200, &c)
	var d Deal
	b.ada("POST", "/deals", DealInput{CompanyID: c.ID, Name: "x", ExpectedOn: "2027-02-01"}, 200, &d)
	d.Stage = "agreed"
	b.ada("PUT", "/deals/"+d.ID, d.DealInput, 200, nil)
	b.company("Harbour", "customer")
	b.ada("POST", "/companies/import", ImportInput{CSV: "Name\nMany", Apply: true}, 200, nil)
	b.exec(`UPDATE business_companies SET created_at='2026-12-30'`)

	waiting := 5
	b.m.Signals = func(context.Context, []string) (map[string]Signals, error) {
		return map[string]Signals{c.ID: {Requests: true, Waiting: waiting}}, nil
	}
	look := func() {
		t.Helper()
		if err := b.m.Snapshot(tenant.AsPlatform(context.Background())); err != nil {
			t.Fatal(err)
		}
	}
	look()
	look()
	waiting = 0
	look()
	waiting = 5
	look()
	waiting = 0
	b.exec(`UPDATE business_companies SET created_at='2026-01-01' WHERE id=$1`, c.ID)
	b.exec(`INSERT INTO work_issues(org_id,created_at) VALUES($1,'2026-12-01')`, orgID)
	look()
	look()
	want := []string{"customer.added Tallpine " + benID, "customer.added Harbour ", "health.dropped Tallpine " + benID, "health.dropped Tallpine " + benID, "customer.no_contact Tallpine " + benID}
	if strings.Join(fired, "|") != strings.Join(want, "|") {
		t.Fatalf("fired %q", fired)
	}

	b.m.Playbooks = func(context.Context) ([]Playbook, error) {
		return []Playbook{{ID: "f1", Name: "Call", ByHand: true}, {ID: "f2", Name: "Off", ByHand: true, Disabled: true}}, nil
	}
	b.ada("POST", "/companies/"+c.ID+"/playbooks/f1", nil, 200, nil)
	b.ada("POST", "/companies/"+c.ID+"/playbooks/f2", nil, 409, nil)
	b.ada("POST", "/companies/"+c.ID+"/playbooks/f3", nil, 404, nil)
	if fired[len(fired)-1] != "playbook.started Tallpine "+benID+"f1" {
		t.Fatalf("by hand %q", fired)
	}
}

func TestChances(t *testing.T) {
	b := newBench(t)
	c := b.company("Fairlead", "customer")
	var d Deal
	b.ada("POST", "/deals", DealInput{CompanyID: c.ID, Name: "x", ExpectedOn: "2027-13-01"}, 400, nil)
	for i := range 20 {
		b.ada("POST", "/deals", DealInput{CompanyID: c.ID, Name: "x"}, 200, &d)
		d.Stage = "talking"
		b.ada("PUT", "/deals/"+d.ID, d.DealInput, 200, &d)
		var l DealList
		if b.ada("GET", "/deals", nil, 200, &l); l.Suggested != nil {
			t.Fatal("too few deals to say anything")
		}
		if d.Stage = "lost"; i%4 == 0 {
			d.Stage = "agreed"
		}
		b.ada("PUT", "/deals/"+d.ID, d.DealInput, 200, nil)
	}
	var l DealList
	b.ada("GET", "/deals", nil, 200, &l)
	if l.Suggested == nil || *l.Suggested != (Chances{25, 25, 60, 95}) || l.Chances != usualChances {
		t.Fatalf("chances %+v %+v", l.Suggested, l.Chances)
	}
}

func TestFollowUpDay(t *testing.T) {
	at := time.Date(2027, 1, 5, 3, 0, 0, 0, time.UTC) // the evening of the 4th in Toronto
	for day, ok := range map[string]bool{"2027-01-04": true, "2027-01-05": true, "2027-01-06": false, "2027-01-02": false, "": false} {
		if err := (&FollowUpTime{At: at, Day: day}).check(at); (err == nil) != ok {
			t.Fatalf("%s: %v", day, err)
		}
	}
}
