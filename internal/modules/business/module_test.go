package business

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

const (
	adaID = "00000000-0000-0000-0000-0000000000a1"
	benID = "00000000-0000-0000-0000-0000000000b1"
	cusID = "00000000-0000-0000-0000-0000000000c1"
	orgID = "00000000-0000-0000-0000-0000000000d1"
)

type bench struct {
	t      *testing.T
	m      *Module
	db     *pgxpool.Pool
	mux    *http.ServeMux
	rights map[string]bool
}

func newBench(t *testing.T) *bench {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "business_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	b := &bench{t: t, db: db, mux: http.NewServeMux(), rights: map[string]bool{}}
	b.exec(`ALTER TABLE users DROP CONSTRAINT IF EXISTS users_status_check,ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'person',ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active',
 ADD COLUMN IF NOT EXISTS display_name text NOT NULL DEFAULT '',ADD COLUMN IF NOT EXISTS email text NOT NULL DEFAULT ''`)
	b.exec(`CREATE TABLE work_orgs(id uuid PRIMARY KEY,tenant_id bigint NOT NULL DEFAULT 1,name text NOT NULL);
 CREATE TABLE work_issues(id uuid,tenant_id bigint NOT NULL DEFAULT 1,org_id uuid,summary text,assignee_id text,created_at timestamptz,resolved_at timestamptz,deleted_at timestamptz);
 CREATE TABLE work_org_members(id bigserial PRIMARY KEY,tenant_id bigint NOT NULL DEFAULT 1,org_id uuid NOT NULL,user_id text NOT NULL)`)
	b.exec(`INSERT INTO users(id,username,password_hash,role,kind,display_name,email) VALUES($1,'ada','x','admin','person','Ada Park','ada@example.com'),($2,'ben','x','viewer','person','','ben@example.com'),($3,'riley','x','viewer','customer','Riley Stone','riley@tallpine.example')`, adaID, benID, cusID)
	for range 2 { // the schema is repeatable
		if b.m, err = New(ctx, db, true); err != nil {
			t.Fatal(err)
		}
	}
	b.m.now = func() time.Time { return time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC) }
	b.m.HoldsRight = func(r *http.Request, right string) bool {
		return platform.CurrentUser(r).ID == benID && b.rights[right]
	}
	b.m.Staff = func(context.Context) ([]Account, error) {
		return []Account{{adaID, "ada", "Ada Park", "ada@example.com"}, {benID, "ben", "", "ben@example.com"}}, nil
	}
	b.m.Register(b.mux)
	return b
}

func (b *bench) exec(sql string, args ...any) {
	b.t.Helper()
	if _, err := b.db.Exec(tenant.AsPlatform(context.Background()), sql, args...); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) adopt() {
	b.t.Helper()
	if err := b.m.Adopt(tenant.AsPlatform(context.Background())); err != nil {
		b.t.Fatal(err)
	}
}

// as makes a request as ada (an administrator) or ben (who has rights).
func (b *bench) as(who, method, path string, body any, status int, into any) string {
	b.t.Helper()
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "/api/business"+path, bytes.NewReader(raw))
	u := platform.User{ID: adaID, Username: "ada", Role: "admin"}
	if who == "ben" {
		u = platform.User{ID: benID, Username: "ben", Role: "viewer"}
	}
	w := httptest.NewRecorder()
	b.mux.ServeHTTP(w, r.WithContext(tenant.AsPlatform(platform.WithUser(r.Context(), u))))
	if w.Code != status {
		b.t.Fatalf("%s %s: %d, want %d: %s", method, path, w.Code, status, w.Body)
	}
	if into != nil {
		if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
			b.t.Fatal(err)
		}
	}
	return w.Body.String()
}

func (b *bench) ada(method, path string, body any, status int, into any) string {
	b.t.Helper()
	return b.as("ada", method, path, body, status, into)
}

func (b *bench) companies(query string) CompanyList {
	b.t.Helper()
	var l CompanyList
	b.ada("GET", "/companies"+query, nil, 200, &l)
	return l
}

func TestRights(t *testing.T) {
	b := newBench(t)
	var o Overview
	b.as("ben", "GET", "", nil, 200, &o)
	if o.Customers != "" || o.People != "" || len(o.Owners) != 0 {
		t.Fatalf("without rights: %+v", o)
	}
	b.as("ben", "GET", "/companies", nil, 403, nil)
	b.as("ben", "GET", "/people", nil, 403, nil)

	b.rights[CustomersRead] = true
	b.as("ben", "GET", "/companies", nil, 200, nil)
	b.as("ben", "POST", "/companies", CompanyInput{Name: "X"}, 403, nil)
	b.as("ben", "GET", "/people", nil, 403, nil)

	// Managing includes reading, of its own area only.
	b.rights = map[string]bool{PeopleManage: true}
	b.as("ben", "GET", "/people", nil, 200, nil)
	b.as("ben", "GET", "/people/accounts", nil, 200, nil)
	b.as("ben", "GET", "/companies", nil, 403, nil)
	b.as("ben", "POST", "/companies/import", ImportInput{CSV: "Name\nX"}, 403, nil)
	b.as("ben", "GET", "", nil, 200, &o)
	if o.People != "manage" || o.Customers != "" {
		t.Fatalf("overview %+v", o)
	}
}

func TestCompanies(t *testing.T) {
	b := newBench(t)
	var p Person
	b.ada("POST", "/people", PersonInput{Name: "Morgan Ellis"}, 200, &p)
	var c Company
	b.ada("POST", "/companies", CompanyInput{Name: "  Harbour   Dental ", Website: "harbour.example", Kind: "customer", Since: "2024-03-01", OwnerID: p.ID}, 200, &c)
	if c.Name != "Harbour Dental" || c.Website != "https://harbour.example" || c.Owner != "Morgan Ellis" || c.Since != "2024-03-01" || c.Revision != 1 {
		t.Fatalf("company %+v", c)
	}
	for _, in := range []CompanyInput{{}, {Name: "harbour dental"}, {Name: "A", Kind: "friend"}, {Name: "A", Website: "javascript:alert(1)"}, {Name: "A", Email: "x"}, {Name: "A", Since: "2024-02-30"}, {Name: "A", OwnerID: adaID}, {Name: strings.Repeat("a", 121)}} {
		status := 400
		if in.Name == "harbour dental" {
			status = 409
		}
		b.ada("POST", "/companies", in, status, nil)
	}
	in := c.CompanyInput
	in.City = "Halifax"
	b.ada("PUT", "/companies/"+c.ID, in, 200, nil)
	b.ada("PUT", "/companies/"+c.ID, in, 409, nil) // from an older copy
	b.ada("PUT", "/companies/nothing", in, 404, nil)

	var k, k2 Contact
	b.ada("POST", "/companies/"+c.ID+"/contacts", ContactInput{Name: "Avery Lin", Email: "avery@harbour.example", Main: true}, 200, &k)
	b.ada("POST", "/companies/"+c.ID+"/contacts", ContactInput{Name: "Noor Haddad", Main: true}, 200, &k2)
	var page CompanyPage
	b.ada("GET", "/companies/"+c.ID, nil, 200, &page)
	if len(page.People) != 2 || page.People[0].Name != "Noor Haddad" || page.People[1].Main || page.Contacts != 2 {
		t.Fatalf("one main contact, first: %+v", page.People)
	}
	b.ada("PUT", "/contacts/"+k2.ID, ContactInput{Name: "Noor Haddad", Title: "Owner", Revision: 1}, 200, &k2)
	if k2.Title != "Owner" || k2.Main {
		t.Fatalf("contact %+v", k2)
	}
	b.ada("DELETE", "/contacts/"+k2.ID, nil, 200, nil)
	b.ada("DELETE", "/contacts/"+k2.ID, nil, 404, nil)

	b.ada("POST", "/companies", CompanyInput{Name: "100% Cotton", Kind: "supplier"}, 200, nil)
	for q, want := range map[string]int{"": 2, "?q=avery": 1, "?q=halifax": 1, "?q=%25": 1, "?kind=supplier": 1, "?owner=" + p.ID: 1, "?archived=true": 0, "?limit=1": 1, "?limit=1&offset=2": 0} {
		if got := len(b.companies(q).Companies); got != want {
			t.Errorf("%q lists %d, want %d", q, got, want)
		}
	}
	if b.companies("?limit=1").Total != 2 {
		t.Error("the total counts every page")
	}
	b.ada("GET", "/companies?kind=friend", nil, 400, nil)

	b.ada("PUT", "/companies/"+c.ID+"/archived", ArchiveInput{true}, 200, nil)
	if len(b.companies("").Companies) != 1 || len(b.companies("?archived=true").Companies) != 1 {
		t.Error("an archived company is listed apart")
	}
	b.ada("PUT", "/companies/"+c.ID+"/archived", ArchiveInput{false}, 200, nil)
	b.ada("DELETE", "/people/"+p.ID, nil, 200, nil)
	b.ada("GET", "/companies/"+c.ID, nil, 200, &page)
	if page.Owner != "" || page.OwnerID != "" {
		t.Errorf("a removed person looks after nobody: %+v", page.Company)
	}
	b.ada("DELETE", "/companies/"+c.ID, nil, 200, nil)
	var left, audited int
	if err := b.db.QueryRow(tenant.AsPlatform(context.Background()), `SELECT (SELECT count(*) FROM business_contacts),(SELECT count(*) FROM audit WHERE action LIKE 'business.%')`).Scan(&left, &audited); err != nil {
		t.Fatal(err)
	}
	if left != 0 || audited != 12 {
		t.Errorf("%d contacts left, %d changes audited", left, audited)
	}
}

// Organisations of Work are companies: one name, and members are contacts.
func TestOrganisations(t *testing.T) {
	b := newBench(t)
	// Added here before Work had it, with the same person.
	var mine Company
	b.ada("POST", "/companies", CompanyInput{Name: "tallpine outfitters", City: "Ottawa"}, 200, &mine)
	b.ada("POST", "/companies/"+mine.ID+"/contacts", ContactInput{Name: "R. Stone", Email: "Riley@tallpine.example", Phone: "555 0100"}, 200, nil)
	b.exec(`INSERT INTO work_orgs(id,name) VALUES($1,'Tallpine Outfitters'),(gen_random_uuid(),'Twin'),(gen_random_uuid(),'Twin')`, orgID)
	b.exec(`INSERT INTO work_org_members(org_id,user_id) VALUES($1,$2)`, orgID, cusID)
	b.exec(`INSERT INTO work_orgs(id,tenant_id,name) VALUES(gen_random_uuid(),7,'Of a Tenant')`)
	b.adopt()
	b.adopt() // nothing twice
	if got := b.companies(""); got.Total != 3 {
		t.Fatalf("companies %+v", got)
	}
	var page CompanyPage
	b.ada("GET", "/companies/"+mine.ID, nil, 200, &page)
	if page.OrgID != orgID || page.Name != "Tallpine Outfitters" || page.City != "Ottawa" || len(page.People) != 1 {
		t.Fatalf("not the same company: %+v", page)
	}
	if k := page.People[0]; k.Account != "riley" || !k.Member || k.Name != "Riley Stone" || k.Phone != "555 0100" {
		t.Fatalf("not the same person: %+v", k)
	}
	// Adopting is not a change by the person who had it open: they load again.
	in := page.CompanyInput
	in.Name = "Tallpine"
	b.ada("PUT", "/companies/"+mine.ID, in, 200, nil)
	var name string
	if err := b.db.QueryRow(context.Background(), `SELECT name FROM work_orgs WHERE id=$1`, orgID).Scan(&name); err != nil || name != "Tallpine" {
		t.Fatalf("the organisation is called %q (%v)", name, err)
	}
	b.ada("DELETE", "/companies/"+mine.ID, nil, 409, nil)
	b.ada("DELETE", "/contacts/"+page.People[0].ID, nil, 409, nil)
	b.exec(`DELETE FROM work_org_members`)
	b.ada("DELETE", "/contacts/"+page.People[0].ID, nil, 200, nil)
	b.adopt()
	b.ada("GET", "/companies/"+mine.ID, nil, 200, &page)
	if len(page.People) != 0 {
		t.Error("someone who left the organisation came back")
	}
}

func TestPeople(t *testing.T) {
	b := newBench(t)
	var alex, dana, sam Person
	b.ada("POST", "/people", PersonInput{Name: "Alex Morgan", StartedOn: "2020-01-01"}, 200, &alex)
	b.ada("POST", "/people", PersonInput{Name: "Dana Reyes", ManagerID: alex.ID, StartedOn: "2027-01-11"}, 200, &dana)
	b.ada("POST", "/people", PersonInput{Name: "Sam Okafor", ManagerID: dana.ID, LeftOn: "2026-12-31", UserID: benID}, 200, &sam)
	if alex.State != "working" || dana.State != "starting" || sam.State != "leaving" || sam.Account != "ben" || sam.Manager != "Dana Reyes" {
		t.Fatalf("%+v %+v %+v", alex, dana, sam)
	}
	in := sam.PersonInput
	in.LeftOn = "2026-12-30"
	b.ada("PUT", "/people/"+sam.ID, in, 200, &sam)
	if sam.State != "left" {
		t.Errorf("the day after the last one: %s", sam.State)
	}
	// Nobody reports to themselves, however far round.
	for _, boss := range []string{alex.ID, dana.ID, sam.ID} {
		in = alex.PersonInput
		in.ManagerID = boss
		b.ada("PUT", "/people/"+alex.ID, in, 409, nil)
	}
	in.ManagerID = benID
	b.ada("PUT", "/people/"+alex.ID, in, 400, nil)
	b.ada("POST", "/people", PersonInput{Name: "Other", UserID: benID}, 409, nil)
	b.ada("POST", "/people", PersonInput{Name: "Other", UserID: cusID}, 400, nil)
	b.ada("POST", "/people", PersonInput{Name: "Other", StartedOn: "2027-01-02", LeftOn: "2027-01-01"}, 400, nil)

	var free []Account
	b.ada("GET", "/people/accounts", nil, 200, &free)
	if len(free) != 1 || free[0].Username != "ada" {
		t.Fatalf("free accounts %+v", free)
	}
	// The account's owner is here already, by address.
	in = alex.PersonInput
	in.Email = "ADA@example.com"
	b.ada("PUT", "/people/"+alex.ID, in, 200, nil)
	var added AccountsAdded
	b.ada("POST", "/people/accounts", AccountsInput{IDs: []string{adaID, benID}}, 200, &added)
	b.ada("POST", "/people/accounts", AccountsInput{IDs: []string{adaID}}, 409, nil)
	b.ada("DELETE", "/people/"+dana.ID, nil, 200, nil)
	var all People
	b.ada("GET", "/people", nil, 200, &all)
	if added.Added != 1 || len(all.People) != 2 || all.People[0].Account != "ada" || all.People[0].Name != "Alex Morgan" || all.People[1].ManagerID != "" {
		t.Fatalf("%+v %+v", added, all)
	}
	// An account that is gone leaves the person.
	b.exec(`UPDATE users SET status='deleted' WHERE id=$1`, benID)
	b.ada("GET", "/people", nil, 200, &all)
	if len(all.People) != 2 || all.People[1].Account != "" || all.People[1].Name != "Sam Okafor" {
		t.Fatalf("after the account went: %+v", all)
	}
	in = all.People[1].PersonInput
	in.Title = "Engineer"
	b.ada("PUT", "/people/"+sam.ID, in, 200, nil)
}

func TestImports(t *testing.T) {
	b := newBench(t)
	send := func(kind, csv string, apply bool) ImportResult {
		t.Helper()
		var out ImportResult
		b.ada("POST", "/"+kind+"/import", ImportInput{CSV: csv, Apply: apply}, 200, &out)
		return out
	}
	// A manager can come after the people who report to them.
	people := "Full Name;Department;Reports To;Work Email;Start Date;Shoe Size\nSam Okafor;Infrastructure;dana@example.com;sam@example.com;2022-01-10;43\nDana Reyes;Infrastructure;Nobody Known;dana@example.com;;\n;x;;;;\nLee Chen;Support;Lee Chen;lee@example.com;31/01/2022;\n\n"
	out := send("people", people, false)
	if out.Create != 2 || out.Errors != 2 || out.Applied || out.Columns[5].Field != "" || out.Columns[2].Field != "manager" {
		t.Fatalf("looking %+v", out)
	}
	if out.Rows[1].Message == "" || out.Rows[2].Line != 4 || out.Rows[2].Action != "error" {
		t.Fatalf("rows %+v", out.Rows)
	}
	var all People
	b.ada("GET", "/people", nil, 200, &all)
	if len(all.People) != 0 {
		t.Fatal("looking changed something")
	}
	send("people", people, true)
	b.ada("GET", "/people", nil, 200, &all)
	if len(all.People) != 2 || all.People[1].Manager != "Dana Reyes" || all.People[1].StartedOn != "2022-01-10" {
		t.Fatalf("people %+v", all)
	}
	// Again: nothing new. Then only a manager changes.
	if out = send("people", "name,email,team\nSam Okafor,sam@example.com,\nDana Reyes,dana@example.com,Infrastructure", true); out.Same != 2 {
		t.Fatalf("again %+v", out)
	}
	if out = send("people", "name,manager\nDana Reyes,Sam Okafor", true); out.Same != 1 || !strings.Contains(out.Rows[0].Message, "report to themselves") {
		t.Fatalf("a circle %+v", out)
	}
	send("people", "name\nAlex Morgan", true)
	if out = send("people", "name,manager\nDana Reyes,Alex Morgan", true); out.Update != 1 {
		t.Fatalf("a manager %+v", out)
	}

	if out = send("companies", "\ufeffCompany,Type,Website,Account Manager\nHarbour Dental,Customers,harbour.example,Sam Okafor\nharbour dental,,,\nNorthgate,Supplier,,Nobody\n", true); out.Create != 1 || out.Same != 1 || out.Errors != 1 {
		t.Fatalf("companies %+v", out)
	}
	if out = send("companies", "Name,City\nHarbour Dental,Halifax", true); out.Update != 1 {
		t.Fatalf("a city %+v", out)
	}
	c := b.companies("").Companies
	if len(c) != 1 || c[0].City != "Halifax" || c[0].Owner != "Sam Okafor" || c[0].Website != "https://harbour.example" {
		t.Fatalf("company %+v", c)
	}
	if out = send("contacts", "Name,Company,Email,Primary\nAvery Lin,Harbour Dental,avery@harbour.example,yes\nNoor,harbour dental,,yes\nX,Missing,,\nAvery L.,Harbour Dental,AVERY@harbour.example,\n", true); out.Create != 2 || out.Update != 1 || out.Errors != 1 {
		t.Fatalf("contacts %+v", out)
	}
	var page CompanyPage
	b.ada("GET", "/companies/"+c[0].ID, nil, 200, &page)
	if len(page.People) != 2 || page.People[0].Name != "Noor" || page.People[1].Name != "Avery L." || page.People[1].Main {
		t.Fatalf("contacts %+v", page.People)
	}
	for _, csv := range []string{"", "City\nOttawa", "Name", "Name\n\"open", "Name\n" + strings.Repeat("x\n", mostRows+1)} {
		b.ada("POST", "/companies/import", ImportInput{CSV: csv}, 400, nil)
	}
}
