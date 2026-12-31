package business

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// people makes a bench with a manager (ada), someone below them (ben) and
// what People needs around it. Notes to accounts are kept in told.
func staffBench(t *testing.T) (b *bench, ada, ben Person, told *[]string) {
	b = newBench(t)
	told = &[]string{}
	var err error
	if b.m.Vault, err = platform.NewVault(bytes.Repeat([]byte{7}, 32)); err != nil {
		t.Fatal(err)
	}
	b.m.Tell = func(_ context.Context, account string, n Note) error {
		*told = append(*told, map[string]string{adaID: "ada", benID: "ben"}[account]+": "+n.Title)
		return nil
	}
	b.m.Can = func(_ context.Context, account, right string) bool {
		return account == adaID && right == PeopleManage || account == benID && b.rights[right]
	}
	ada = b.person("Ada Park", adaID)
	b.ada("POST", "/people", PersonInput{Name: "Ben Ode", UserID: benID, ManagerID: ada.ID, Title: "Engineer", StartedOn: "2024-03-04"}, 200, &ben)
	return
}

func (b *bench) tick() {
	b.t.Helper()
	ctx := tenant.AsPlatform(context.Background())
	if err := b.m.startJobs(ctx); err != nil {
		b.t.Fatal(err)
	}
	if err := b.m.remindDocuments(ctx); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) on(day string) {
	t, _ := time.Parse(time.DateOnly, day)
	b.m.now = func() time.Time { return t.Add(12 * time.Hour) }
}

func (b *bench) read(id string) (p Person) {
	b.t.Helper()
	var l People
	b.ada("GET", "/people", nil, 200, &l)
	return l.People[slices.IndexFunc(l.People, func(p Person) bool { return p.ID == id })]
}

func TestJobs(t *testing.T) {
	b, ada, ben, _ := staffBench(t)
	var l Jobs
	b.ada("GET", "/people/"+ben.ID+"/jobs", nil, 200, &l)
	if len(l.Jobs) != 1 || l.Jobs[0].Title != "Engineer" || l.Jobs[0].From != "2024-03-04" || l.Jobs[0].State != "now" {
		t.Fatalf("the first job %+v", l)
	}
	// A change in the directory is a job, and two on a day are one.
	for _, title := range []string{"Lead", "Team Lead"} {
		in := b.read(ben.ID).PersonInput
		in.Title = title
		b.ada("PUT", "/people/"+ben.ID, in, 200, nil)
	}
	l = Jobs{}
	b.ada("GET", "/people/"+ben.ID+"/jobs", nil, 200, &l)
	if len(l.Jobs) != 2 || l.Jobs[0].Title != "Team Lead" || l.Jobs[0].From != "2026-12-31" || l.Jobs[1].State != "before" {
		t.Fatalf("after a change %+v", l)
	}
	// A planned one changes nothing until its day.
	in := JobInput{Kind: "change", From: "2027-02-01", Title: "Head", ManagerID: ada.ID, Pay: &Pay{"90000.50", "CAD", "year"}}
	b.ada("POST", "/people/"+ben.ID+"/jobs", in, 403, nil) // pay needs HR records
	in.Pay = nil
	b.ada("POST", "/people/"+ben.ID+"/jobs", in, 200, &l)
	if l.Jobs[0].State != "planned" || b.read(ben.ID).Title != "Team Lead" {
		t.Fatalf("a planned job %+v", l)
	}
	b.ada("POST", "/people/"+ben.ID+"/jobs", JobInput{Kind: "second", From: "2026-01-01", Title: "Trainer", Until: "2027-01-31"}, 200, nil)
	b.on("2027-02-01")
	b.tick()
	b.tick()
	if p := b.read(ben.ID); p.Title != "Head" || p.ManagerID != ada.ID {
		t.Fatalf("on its day %+v", p)
	}
	b.ada("POST", "/people/"+ada.ID+"/jobs", JobInput{Kind: "change", From: "2027-03-01", ManagerID: ben.ID}, 409, nil)
	// Someone who left comes back.
	b.ada("POST", "/people/"+ben.ID+"/jobs", JobInput{Kind: "back", From: "2027-03-01"}, 409, nil)
	p := b.read(ben.ID).PersonInput
	p.LeftOn = "2027-02-10"
	b.ada("PUT", "/people/"+ben.ID, p, 200, nil)
	b.ada("POST", "/people/"+ben.ID+"/jobs", JobInput{Kind: "back", From: "2027-06-01", Title: "Adviser"}, 200, nil)
	b.on("2027-05-01")
	b.tick()
	if p := b.read(ben.ID); p.State != "left" {
		t.Fatalf("before they are back %+v", p)
	}
	b.on("2027-06-01")
	b.tick()
	if p := b.read(ben.ID); p.State != "working" || p.Title != "Adviser" || p.StartedOn != "2027-06-01" {
		t.Fatalf("back %+v", p)
	}
	l = Jobs{}
	b.ada("GET", "/people/"+ben.ID+"/jobs", nil, 200, &l)
	b.ada("DELETE", "/jobs/"+l.Jobs[0].ID, nil, 409, nil)
	first := l.Jobs[len(l.Jobs)-1]
	b.ada("DELETE", "/jobs/"+first.ID, nil, 409, nil)
}

func TestPrivate(t *testing.T) {
	b, _, ben, told := staffBench(t)
	url := "/people/" + ben.ID + "/private"
	// An administrator does not have the right by being one.
	b.ada("POST", url+"/open", OpenInput{"to look"}, 403, nil)
	var d Private
	b.as("ben", "PUT", "/me/private", PrivateInput{Address: "1 Elm Street", Birthday: "1990-02-03", Notes: "mine"}, 200, &d)
	if d.Address != "1 Elm Street" || d.Notes != "" || d.Revision != 1 {
		t.Fatalf("own details %+v", d)
	}
	b.as("ben", "PUT", "/me/private", PrivateInput{Address: "2 Elm Street"}, 409, nil)
	d.Bank = Bank{"Ben Ode", "First", "CA00 1234"}
	b.as("ben", "PUT", "/me/private", d.PrivateInput, 200, &d)
	if d.Bank.Number != "" || d.NewBank == nil || d.NewBank.Number != "CA00 1234" {
		t.Fatalf("new bank details do not wait: %+v", d)
	}
	var stored string
	if err := b.db.QueryRow(tenant.AsPlatform(t.Context()), `SELECT details||bank||COALESCE((SELECT string_agg(details::text,'') FROM audit),'') FROM business_private`).Scan(&stored); err == nil && (strings.Contains(stored, "Elm") || strings.Contains(stored, "1234")) {
		t.Fatal("private details are stored or audited in the clear")
	} else if err != nil {
		t.Fatal(err)
	}
	b.rights[HRRecords] = true
	b.as("ben", "POST", url+"/bank", BankAnswer{true}, 403, nil) // not their own
	b.m.HoldsRight = func(*http.Request, string) bool { return true }
	b.ada("POST", url+"/open", OpenInput{""}, 400, nil)
	b.ada("POST", url+"/open", OpenInput{"Payroll set-up"}, 200, &d)
	b.ada("POST", url+"/bank", BankAnswer{true}, 200, nil)
	b.ada("POST", url+"/bank", BankAnswer{true}, 409, nil)
	b.ada("POST", "/people/"+ben.ID+"/jobs", JobInput{Kind: "change", From: "2026-12-31", Title: "Engineer", Pay: &Pay{"90000.50", "CAD", "year"}}, 200, nil)
	var me Me
	b.as("ben", "GET", "/me", nil, 200, &me)
	if len(me.Views) != 1 || me.Views[0].By != "ada" || me.Views[0].Reason != "Payroll set-up" {
		t.Fatalf("views %+v", me.Views)
	}
	d = Private{}
	b.as("ben", "GET", "/me/private", nil, 200, &d)
	if d.Bank.Number != "CA00 1234" || d.NewBank != nil || len(d.Pay) != 1 {
		t.Fatalf("after the check %+v", d)
	}
	if !slices.Contains(*told, "ben: Your new bank details were accepted") {
		t.Fatalf("told %v", *told)
	}
}

func TestDocuments(t *testing.T) {
	b, _, ben, told := staffBench(t)
	b.m.HoldsRight = func(r *http.Request, _ string) bool { return platform.CurrentUser(r).ID == adaID }
	b.m.Can = func(_ context.Context, account, _ string) bool { return account == adaID }
	file := []byte("%PDF secret terms")
	url := "/people/" + ben.ID + "/documents"
	b.as("ben", "GET", url, nil, 403, nil)
	b.ada("POST", url, DocumentInput{Name: "Contract", FileName: "c.exe", File: file}, 400, nil)
	b.ada("POST", url, DocumentInput{Name: "Contract", FileName: "c.pdf", File: file, Signing: true}, 400, nil)
	var d, hidden Document
	b.ada("POST", url, DocumentInput{Name: "Contract", FileName: "c.pdf", File: file, Signing: true, Visible: true, EndsOn: "2027-02-20"}, 200, &d)
	b.ada("POST", url, DocumentInput{Name: "Warning", FileName: "w.txt", File: file}, 200, &hidden)
	var body []byte
	if err := b.db.QueryRow(tenant.AsPlatform(t.Context()), `SELECT body FROM business_documents LIMIT 1`).Scan(&body); err != nil || bytes.Contains(body, []byte("secret")) {
		t.Fatalf("a document is stored in the clear: %v", err)
	}
	var me Me
	b.as("ben", "GET", "/me", nil, 200, &me)
	if len(me.Documents) != 1 || len(me.Views) != 0 {
		t.Fatalf("own documents %+v", me)
	}
	if got := b.as("ben", "GET", "/documents/"+d.ID+"/file", nil, 200, nil); got != string(file) {
		t.Fatalf("file %q", got)
	}
	b.as("ben", "GET", "/documents/"+hidden.ID+"/file", nil, 404, nil)
	b.as("ben", "POST", "/documents/"+d.ID+"/sign", SignInput{"Ben", d.Digest}, 400, nil)
	b.as("ben", "POST", "/documents/"+d.ID+"/sign", SignInput{"Ben Ode", "0"}, 409, nil)
	b.as("ben", "POST", "/documents/"+d.ID+"/sign", SignInput{"ben ode", d.Digest}, 200, nil)
	b.as("ben", "POST", "/documents/"+d.ID+"/sign", SignInput{"Ben Ode", d.Digest}, 409, nil)
	b.ada("PUT", "/documents/"+d.ID, DocumentInput{Name: "Contract", FileName: "c.pdf", File: file, Signing: true, Visible: true}, 409, nil)
	b.ada("GET", "/documents/"+d.ID+"/file", nil, 200, nil)
	b.as("ben", "GET", "/me", nil, 200, &me)
	if len(me.Views) != 1 {
		t.Fatalf("HR read a file: %+v", me.Views)
	}
	*told = nil
	b.tick() // 51 days before
	b.tick()
	if want := "ada: Contract of Ben Ode ends in 51 days,ben: Your Contract ends in 51 days"; strings.Join(*told, ",") != want {
		t.Fatalf("told %v", *told)
	}
	b.on("2027-02-20")
	b.tick()
	if len(*told) != 4 || (*told)[2] != "ada: Contract of Ben Ode ends today" {
		t.Fatalf("told %v", *told)
	}
	b.ada("DELETE", "/documents/"+hidden.ID, nil, 200, nil)
}

func (b *bench) balance(who, query, kind string) Balance {
	b.t.Helper()
	var l PersonLeave
	b.as(who, "GET", "/leave"+query, nil, 200, &l)
	for _, x := range l.Balances {
		if x.Kind == kind {
			return x
		}
	}
	b.t.Fatalf("no %s in %+v", kind, l)
	return Balance{}
}

func TestLeave(t *testing.T) {
	b, ada, ben, told := staffBench(t)
	away := map[string]string{}
	b.m.Away = func(_ context.Context, _ pgx.Tx, account, _, from, until, _ string) (string, error) {
		away[from] = until
		return from, nil
	}
	b.m.Back = func(_ context.Context, _ pgx.Tx, id string) error { delete(away, id); return nil }
	var s PeopleSettings
	b.ada("GET", "/people/settings", nil, 200, &s)
	s.Places[0].Holidays = "CA-ON"
	s.Places = append(s.Places, LeavePlace{Location: "Lyon", Weekdays: []int{1, 2, 3, 4, 5}, Days: map[string]float64{"vacation": 25}})
	b.ada("PUT", "/people/settings", s, 200, &s)
	b.ada("PUT", "/people/settings", PeopleSettings{Kinds: s.Kinds, Places: s.Places}, 409, nil)

	ask := LeaveInput{Kind: "vacation", From: "2027-03-24", Until: "2027-03-29"}
	var c LeaveCheck
	b.as("ben", "POST", "/leave/check", ask, 200, &c)
	// Wednesday to Monday: Good Friday and a weekend in between. Of 15 days
	// and nothing carried from 2026, where 15 were unused: at most 5.
	if c.Days != 3 || c.Skipped != 3 || c.To != "Ada Park" || c.Problem != "" || len(c.Left) != 1 || c.Left[0].Left != 17 {
		t.Fatalf("check %+v", c)
	}
	var l Leave
	b.as("ben", "POST", "/leave", ask, 200, &l)
	b.as("ben", "POST", "/leave", ask, 409, nil)
	b.as("ben", "POST", "/leave/"+l.ID+"/answer", LeaveAnswer{Approve: true}, 404, nil)
	b.as("ben", "POST", "/leave", LeaveInput{Kind: "vacation", From: "2027-04-01", Until: "2027-06-30"}, 409, nil)
	b.as("ben", "POST", "/leave", LeaveInput{PersonID: ada.ID, Kind: "vacation", From: "2027-04-01", Until: "2027-04-01"}, 404, nil)
	if l.State != "asked" || (*told)[0] != "ada: Ben Ode asks for leave: 2027-03-24 to 2027-03-29" {
		t.Fatalf("asked %+v %v", l, *told)
	}
	var w Waiting
	b.ada("GET", "/leave/waiting", nil, 200, &w)
	if len(w.Leave) != 1 || w.Leave[0].Left != 17 {
		t.Fatalf("waiting %+v", w)
	}
	b.ada("POST", "/leave/"+l.ID+"/answer", LeaveAnswer{Approve: true, Answer: "Enjoy"}, 200, &l)
	b.ada("POST", "/leave/"+l.ID+"/answer", LeaveAnswer{}, 409, nil)
	if away["2027-03-24"] != "2027-03-29" {
		t.Fatalf("away in Work %v", away)
	}
	if x := b.balance("ben", "?year=2027", "vacation"); x.Left != 17 || x.Booked != 3 || x.Carried != 5 {
		t.Fatalf("balance %+v", x)
	}
	// Sick leave needs no answer, and only HR and the person see what it is.
	b.as("ben", "POST", "/leave", LeaveInput{Kind: "sick", From: "2026-12-31", Half: true, Note: "Flu"}, 200, &l)
	if l.State != "approved" || l.Days != .5 {
		t.Fatalf("sick %+v", l)
	}
	b.exec(`UPDATE users SET role='viewer'`)
	var cal LeaveCalendar
	b.as("ben", "GET", "/leave/calendar?from=2026-12-01&until=2026-12-31", nil, 200, &cal)
	if len(cal.People) != 2 || len(cal.Leave) != 1 || cal.Leave[0].Kind != "sick" || !slices.Equal(cal.Holidays, []string{"2026-12-25", "2026-12-28"}) {
		t.Fatalf("calendar %+v", cal)
	}
	// Ada asks too: nobody is above, so whoever else manages people answers;
	// without anyone it is approved at once.
	b.ada("POST", "/leave", LeaveInput{Kind: "vacation", From: "2027-01-04", Until: "2027-01-08"}, 200, &l)
	if l.State != "approved" {
		t.Fatalf("nobody to ask %+v", l)
	}
	cal = LeaveCalendar{}
	b.as("ben", "GET", "/leave/calendar?from=2027-01-01&until=2027-01-31", nil, 200, &cal)
	if len(cal.Leave) != 1 || cal.Leave[0].Kind != "" || cal.Leave[0].Person != "Ada Park" {
		t.Fatalf("a colleague sees %+v", cal.Leave)
	}
	b.ada("POST", "/leave/"+l.ID+"/cancel", nil, 200, nil)
	if len(away) != 2 {
		t.Fatalf("a cancelled absence stays: %v", away)
	}
	b.ada("POST", "/leave/changes", LeaveChange{ben.ID, "vacation", 2027, 2.5, "Worked on a holiday"}, 200, nil)
	b.ada("POST", "/leave/changes", LeaveChange{ben.ID, "vacation", 2027, .3, "x"}, 400, nil)
	if x := b.balance("ada", "?year=2027&person="+ben.ID, "vacation"); x.Left != 19.5 {
		t.Fatalf("corrected %+v", x)
	}
	s.Kinds = s.Kinds[1:]
	b.ada("PUT", "/people/settings", s, 409, nil)
}

func TestStandIns(t *testing.T) {
	b, ada, ben, told := staffBench(t)
	var cal Person
	b.ada("POST", "/people", PersonInput{Name: "Cal Fry", ManagerID: ada.ID}, 200, &cal)
	b.as("ben", "GET", "/leave?person="+cal.ID, nil, 404, nil)
	b.ada("PUT", "/me/stand-in", StandIn{PersonID: cal.ID, From: "2026-12-30", Until: "2027-01-10"}, 400, nil)
	b.ada("PUT", "/me/stand-in", StandIn{PersonID: ben.ID, From: "2026-12-30", Until: "2027-01-10"}, 200, nil)
	b.exec(`INSERT INTO business_leave(id,person_id,kind,from_on,until_on,days,state) VALUES('00000000-0000-4000-8000-000000000001',$1,'vacation','2027-01-05','2027-01-05','{"2027-01-05":1}','asked')`, cal.ID)
	var w Waiting
	b.as("ben", "GET", "/leave/waiting", nil, 200, &w)
	if len(w.Leave) != 1 || w.Leave[0].For != "Ada Park" {
		t.Fatalf("waiting for the stand-in %+v", w)
	}
	// Ben's own request does not come to Ben, who stands in for Ada.
	*told = nil
	b.as("ben", "POST", "/leave", LeaveInput{Kind: "vacation", From: "2027-01-06"}, 200, nil)
	if len(*told) != 1 || !strings.HasPrefix((*told)[0], "ada: Ben Ode asks") {
		t.Fatalf("told %v", *told)
	}
	var l Leave
	b.as("ben", "POST", "/leave/00000000-0000-4000-8000-000000000001/answer", LeaveAnswer{Approve: true}, 200, &l)
	if l.DecidedBy != "ben" || l.DecidedFor != "Ada Park" {
		t.Fatalf("answered %+v", l)
	}
	b.on("2027-01-11")
	b.as("ben", "GET", "/leave?person="+cal.ID, nil, 404, nil)
	var o Overview
	b.ada("GET", "", nil, 200, &o)
	if o.Self != ada.ID || !o.Leads || o.HR {
		t.Fatalf("overview %+v", o)
	}
	b.ada("GET", "/me/team/"+cal.ID, nil, 200, nil)
	b.as("ben", "GET", "/me/team/"+cal.ID, nil, 404, nil)
}

func TestHolidays(t *testing.T) {
	for _, c := range []struct {
		calendar string
		year     int
		want     string
	}{
		{"CA-ON", 2027, "2027-01-01 2027-02-15 2027-03-26 2027-05-24 2027-07-01 2027-09-06 2027-10-11 2027-12-27 2027-12-28"},
		{"US", 2026, "2026-01-01 2026-01-19 2026-02-16 2026-05-25 2026-06-19 2026-07-03 2026-09-07 2026-10-12 2026-11-11 2026-11-26 2026-12-25"},
		{"US", 2027, "2027-01-01 2027-01-18 2027-02-15 2027-05-31 2027-06-18 2027-07-05 2027-09-06 2027-10-11 2027-11-11 2027-11-25 2027-12-24 2027-12-31"},
		{"GB", 2026, "2026-01-01 2026-04-03 2026-04-06 2026-05-04 2026-05-25 2026-08-31 2026-12-25 2026-12-28"},
		{"", 2026, ""},
	} {
		if got := strings.Join(holidays(c.calendar, c.year), " "); got != c.want {
			t.Errorf("%s %d: %s", c.calendar, c.year, got)
		}
	}
	raw, _ := json.Marshal(usualPeople())
	if !bytes.Contains(raw, []byte("Vacation")) {
		t.Fatal(string(raw))
	}
}

func platformContext() context.Context { return tenant.AsPlatform(context.Background()) }
