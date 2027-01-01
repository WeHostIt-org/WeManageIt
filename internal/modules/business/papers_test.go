package business

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

func (b *bench) hr() {
	b.m.HoldsRight = func(r *http.Request, _ string) bool { return platform.CurrentUser(r).ID == adaID }
	b.m.Can = func(_ context.Context, account, _ string) bool { return account == adaID }
}

func TestPolicies(t *testing.T) {
	b, _, _, told := staffBench(t)
	b.m.API = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/docs/pages/p1" {
			platform.Error(w, 404, "Page not found")
			return
		}
		platform.JSON(w, 200, map[string]any{"title": "On-Call Rules", "body": "Answer within 15 minutes.", "revision": 4, "other": 1})
	})
	var p Policy
	b.ada("POST", "/policies", PolicyInput{PageID: "p2"}, 404, nil)
	b.ada("POST", "/policies", PolicyInput{Title: "Empty"}, 400, nil)
	b.ada("POST", "/policies", PolicyInput{PageID: "p1", DueOn: "2027-01-15"}, 200, &p)
	if p.Title != "On-Call Rules" || p.For != 2 || len(p.Missing) != 2 || !slices.Contains(*told, "ben: Please read: On-Call Rules") {
		t.Fatalf("asked %+v %v", p, *told)
	}
	b.as("ben", "GET", "/policies/"+p.ID, nil, 200, &p)
	if p.Body != "Answer within 15 minutes." {
		t.Fatalf("its text %+v", p)
	}
	b.as("ben", "POST", "/policies/"+p.ID+"/accept", AcceptInput{2}, 409, nil)
	b.as("ben", "POST", "/policies/"+p.ID+"/accept", AcceptInput{1}, 200, nil)
	b.as("ben", "POST", "/policies/"+p.ID+"/accept", AcceptInput{1}, 200, nil)
	var me Me
	b.as("ben", "GET", "/me", nil, 200, &me)
	if len(me.Policies) != 0 {
		t.Fatalf("still to read %+v", me.Policies)
	}
	b.ada("PUT", "/policies/"+p.ID, PolicyInput{Title: "On-Call", PageID: "p1", Again: true}, 200, &p)
	if p.Version != 2 || p.Accepted != 0 {
		t.Fatalf("a new version %+v", p)
	}
	b.ada("PUT", "/policies/"+p.ID, PolicyInput{Title: "On-Call", PageID: "p1", Team: "Support"}, 200, &p)
	if p.For != 0 || p.Version != 2 {
		t.Fatalf("for a team %+v", p)
	}
	b.as("ben", "GET", "/policies/"+p.ID, nil, 404, nil)
	b.ada("DELETE", "/policies/"+p.ID, nil, 200, nil)

	*told = nil
	b.ada("POST", "/news", NewsInput{Title: "Office Closed", Body: "On January 1.", UntilOn: "2027-01-01", Notify: true}, 200, nil)
	b.as("ben", "GET", "/me", nil, 200, &me)
	if len(me.News) != 1 || len(*told) != 1 {
		t.Fatalf("news %+v %v", me.News, *told)
	}
	b.on("2027-01-02")
	var n NewsList
	b.as("ben", "GET", "/news", nil, 200, &n)
	if len(n.News) != 0 {
		t.Fatalf("old news %+v", n)
	}
}

func TestLetters(t *testing.T) {
	b, _, ben, _ := staffBench(t)
	b.ada("GET", "/letters", nil, 403, nil)
	b.hr()
	b.ada("POST", "/letters", LetterInput{"Proof", "{{name}} {{wage}}"}, 400, nil)
	var l Letter
	b.ada("POST", "/letters", LetterInput{"Proof of Employment", "{{name}} has worked for {{ Company }} as {{role}} since {{first day}}."}, 200, &l)
	var x LetterText
	b.ada("POST", "/people/"+ben.ID+"/letters/"+l.ID+"/preview", nil, 200, &x)
	if x.Body != "Ben Ode has worked for ________ as Engineer since March 4, 2024." || !slices.Equal(x.Empty, []string{"company"}) {
		t.Fatalf("preview %+v", x)
	}
	var d Document
	b.ada("POST", "/people/"+ben.ID+"/letters", LetterWrite{LetterID: l.ID, Name: x.Name, Body: x.Body, Signing: true}, 200, &d)
	if d.FileType != "application/pdf" || !d.Visible || !strings.HasPrefix(b.as("ben", "GET", "/documents/"+d.ID+"/file", nil, 200, nil), "%PDF") {
		t.Fatalf("letter %+v", d)
	}
	b.ada("POST", "/people/"+ben.ID+"/letters", LetterWrite{Name: "Zaświadczenie", Body: "Dzień dobry"}, 200, &d)
	if d.FileName != "Zaświadczenie.txt" {
		t.Fatalf("letters a PDF does not know %+v", d)
	}
}

func TestPersonalData(t *testing.T) {
	b, _, ben, _ := staffBench(t)
	b.hr()
	b.as("ben", "PUT", "/me/private", PrivateInput{Address: "1 Elm Street"}, 200, nil)
	b.as("ben", "POST", "/leave", LeaveInput{Kind: "sick", From: "2026-12-30"}, 200, nil)
	b.as("ben", "POST", "/time/hours", HoursInput{Day: "2026-12-30", Minutes: 60, About: "Desk"}, 200, nil)
	b.ada("POST", "/people/"+ben.ID+"/documents", DocumentInput{Name: "Contract", FileName: "c.txt", File: []byte("terms")}, 200, nil)
	raw := b.ada("GET", "/people/"+ben.ID+"/copy", nil, 200, nil)
	z, err := zip.NewReader(strings.NewReader(raw), int64(len(raw)))
	if err != nil || len(z.File) != 2 {
		t.Fatalf("copy: %v", err)
	}
	f, _ := z.Open("person.json")
	var text bytes.Buffer
	_, _ = text.ReadFrom(f)
	if !strings.Contains(text.String(), "1 Elm Street") || !strings.Contains(text.String(), "Desk") {
		t.Fatalf("copy %s", text.String())
	}
	var s PeopleSettings
	b.ada("GET", "/people/settings", nil, 200, &s)
	s.Keep = Keep{Hours: 3, Private: 1}
	b.ada("PUT", "/people/settings", s, 200, nil)
	var q DataRequest
	b.ada("POST", "/personal-data/requests", DataRequestInput{PersonID: ben.ID, Kind: "delete"}, 200, &q)
	if q.DueOn != "2027-01-30" {
		t.Fatalf("due %+v", q)
	}
	finish := "/personal-data/requests/" + q.ID + "/finish"
	b.ada("POST", finish, DataAnswer{"Ben Ode"}, 409, nil)
	in := b.read(ben.ID).PersonInput
	in.LeftOn = "2027-01-10"
	b.ada("PUT", "/people/"+ben.ID, in, 200, nil)
	b.on("2027-02-01")
	b.ada("PUT", "/people/"+ben.ID+"/hold", HoldInput{"Open case"}, 200, nil)
	b.ada("POST", finish, DataAnswer{"Ben"}, 400, nil)
	var e Erased
	b.ada("POST", finish, DataAnswer{"Ben Ode"}, 200, &e)
	if len(e.Removed) != 0 || len(e.Kept) != 4 || e.Kept[0].Until != "" {
		t.Fatalf("held %+v", e)
	}
	b.ada("PUT", "/people/"+ben.ID+"/hold", HoldInput{}, 200, nil)
	b.ada("POST", "/personal-data/requests", DataRequestInput{PersonID: ben.ID, Kind: "delete"}, 200, &q)
	e = Erased{}
	b.ada("POST", "/personal-data/requests/"+q.ID+"/finish", DataAnswer{"Ben Ode"}, 200, &e)
	if !slices.Equal(e.Removed, []string{"leave", "documents"}) || len(e.Kept) != 2 || e.Kept[0].Until != "2030-01-10" {
		t.Fatalf("erased %+v", e)
	}
	// The rest goes by itself when its time is over.
	left := func() (n int) {
		if err := b.db.QueryRow(platformContext(), `SELECT (SELECT count(*) FROM business_private)+(SELECT count(*) FROM business_hours)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return
	}
	b.on("2028-01-10")
	if err := b.m.prune(platformContext()); err != nil || left() != 2 {
		t.Fatalf("gone too early: %v", err)
	}
	b.on("2028-01-11")
	if err := b.m.prune(platformContext()); err != nil || left() != 1 {
		t.Fatalf("private details stay: %v", err)
	}
	b.on("2030-01-11")
	if err := b.m.prune(platformContext()); err != nil || left() != 0 {
		t.Fatalf("hours stay: %v", err)
	}
}

func TestGuests(t *testing.T) {
	b, _, _, told := staffBench(t)
	b.hr()
	public := http.NewServeMux()
	b.m.RegisterPublic(public)
	var cal Person
	b.ada("POST", "/people", PersonInput{Name: "Cal Fry", StartedOn: "2027-01-11"}, 200, &cal)
	b.ada("POST", "/people/"+cal.ID+"/guest", GuestInput{"2027-12-31"}, 400, nil)
	var link GuestLink
	b.ada("POST", "/people/"+cal.ID+"/guest", GuestInput{"2027-01-25"}, 200, &link)
	var d, hidden Document
	b.ada("POST", "/people/"+cal.ID+"/documents", DocumentInput{Name: "Contract", FileName: "c.txt", File: []byte("terms"), Visible: true, Signing: true}, 200, &d)
	b.ada("POST", "/people/"+cal.ID+"/documents", DocumentInput{Name: "Reference", FileName: "r.txt", File: []byte("private")}, 200, &hidden)
	var p Policy
	b.ada("POST", "/policies", PolicyInput{Title: "House Rules", Body: "Be <b>kind</b>"}, 200, &p)
	u, _ := url.Parse(link.URL)
	ask := func(method, path string, form url.Values) (int, string) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		public.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	code, page := ask("GET", u.Path, nil)
	if code != 200 || !strings.Contains(page, "Welcome, Cal Fry") || !strings.Contains(page, "January 11, 2027") || !strings.Contains(page, "Be &lt;b&gt;kind") || strings.Contains(page, "Reference") {
		t.Fatalf("the page %d %s", code, page)
	}
	if code, page = ask("GET", u.Path+"/"+d.ID, nil); code != 200 || page != "terms" {
		t.Fatalf("a document %d %s", code, page)
	}
	if code, _ = ask("GET", u.Path+"/"+hidden.ID, nil); code != 404 {
		t.Fatalf("a hidden document %d", code)
	}
	if code, _ = ask("GET", u.Path[:len(u.Path)-1]+"!", nil); code != 404 {
		t.Fatalf("another link %d", code)
	}
	for _, f := range []url.Values{{"what": {"sign"}, "id": {d.ID}, "digest": {d.Digest}, "name": {"Cal Fry"}}, {"what": {"policy"}, "id": {p.ID}, "version": {"1"}},
		{"what": {"details"}, "address": {"9 Oak Road"}, "bankNumber": {"CA11 22"}}} {
		if code, page = ask("POST", u.Path, f); code != 200 || !strings.Contains(page, `role="status"`) || strings.Contains(page, "Oak Road") {
			t.Fatalf("%v: %d %s", f, code, page)
		}
	}
	if code, _ = ask("POST", u.Path, url.Values{"what": {"details"}}); code != 400 {
		t.Fatalf("empty details %d", code)
	}
	var x Private
	b.ada("POST", "/people/"+cal.ID+"/private/open", OpenInput{"Check"}, 200, &x)
	if x.Address != "9 Oak Road" || x.NewBank == nil || x.Bank.Number != "" || !slices.ContainsFunc(*told, func(s string) bool { return strings.Contains(s, "changed their bank details") }) {
		t.Fatalf("details %+v %v", x, *told)
	}
	b.ada("DELETE", "/people/"+cal.ID+"/guest", nil, 200, nil)
	if code, _ = ask("GET", u.Path, nil); code != 404 {
		t.Fatalf("an ended link %d", code)
	}
}
