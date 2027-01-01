package business

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform/tenant"
)

func (b *bench) firm(in CompanyInput) Company {
	b.t.Helper()
	var c Company
	b.ada("POST", "/companies", in, 200, &c)
	return c
}

// fresh reads a company into a new one: reading into an old one would keep
// fields that are gone.
func (b *bench) fresh(id string) (c Company) {
	b.t.Helper()
	b.ada("GET", "/companies/"+id, nil, 200, &c)
	return
}

func (b *bench) names(query string) string {
	b.t.Helper()
	var l CompanyList
	b.ada("GET", "/companies?"+query, nil, 200, &l)
	out := []string{}
	for _, c := range l.Companies {
		out = append(out, c.Name)
	}
	if l.Total != len(out) {
		b.t.Fatalf("total %d of %v", l.Total, out)
	}
	return strings.Join(out, ",")
}

func (b *bench) field(in FieldInput) Field {
	b.t.Helper()
	var f Field
	b.ada("POST", "/fields", in, 200, &f)
	return f
}

func TestFields(t *testing.T) {
	b := newBench(t)
	mo := b.person("Morgan", "")
	b.ada("POST", "/fields", FieldInput{Target: "company", Name: "City", Kind: "text"}, 409, nil)
	b.ada("POST", "/fields", FieldInput{Target: "company", Name: "Account Manager", Kind: "text"}, 409, nil)
	b.ada("POST", "/fields", FieldInput{Target: "company", Name: "Industry", Kind: "one"}, 400, nil)
	b.ada("POST", "/fields", FieldInput{Target: "company", Name: "Industry", Kind: "one", Choices: []Choice{{Name: "Games"}, {Name: "games"}}}, 400, nil)
	ind := b.field(FieldInput{Target: "company", Name: "Industry", Kind: "one", Choices: []Choice{{Name: "Games"}, {Name: "Health"}, {Name: "Art"}}, InTable: true})
	tags := b.field(FieldInput{Target: "company", Name: "Tags", Kind: "many", Choices: []Choice{{Name: "Loud"}, {Name: "Big"}}})
	seats := b.field(FieldInput{Target: "company", Name: "Seats", Kind: "number"})
	visit := b.field(FieldInput{Target: "company", Name: "Last Visit", Kind: "date"})
	guide := b.field(FieldInput{Target: "company", Name: "Guide", Kind: "person"})
	vip := b.field(FieldInput{Target: "company", Name: "VIP", Kind: "yesno"})
	b.ada("POST", "/fields", FieldInput{Target: "company", Name: "industry", Kind: "text"}, 409, nil)
	games, health, art := ind.Choices[0].ID, ind.Choices[1].ID, ind.Choices[2].ID

	for id, v := range map[string]string{ind.ID: "nope", seats.ID: "many", visit.ID: "2026-02-31", guide.ID: orgID, vip.ID: "maybe", tags.ID: "a,b"} {
		b.ada("POST", "/companies", CompanyInput{Name: "Wrong", Fields: Values{id: v}}, 400, nil)
	}
	n := b.firm(CompanyInput{Name: "Northwind", Fields: Values{ind.ID: games, seats.ID: "12", visit.ID: "2026-10-14", guide.ID: mo.ID, vip.ID: "yes", tags.ID: tags.Choices[1].ID + "," + tags.Choices[0].ID, "unknown": "x"}})
	if len(n.Fields) != 6 || n.Fields[vip.ID] != "true" || n.Fields[tags.ID] != tags.Choices[0].ID+","+tags.Choices[1].ID {
		t.Fatalf("fields %+v", n.Fields)
	}
	h := b.firm(CompanyInput{Name: "Harbour", Fields: Values{ind.ID: health, seats.ID: "100"}})
	b.firm(CompanyInput{Name: "Alder"})
	for query, want := range map[string]string{
		"field." + ind.ID + "=" + games:                                 "Northwind",
		"field." + ind.ID + "=-":                                        "Alder",
		"field." + seats.ID + "=20..":                                   "Harbour",
		"field." + seats.ID + "=12":                                     "Northwind",
		"field." + visit.ID + "=2026-01-01..":                           "Northwind",
		"field." + visit.ID + "=..2026-01-01":                           "",
		"field." + tags.ID + "=" + tags.Choices[1].ID:                   "Northwind",
		"field." + guide.ID + "=" + mo.ID:                               "Northwind",
		"field." + vip.ID + "=true":                                     "Northwind",
		"field." + vip.ID + "=false":                                    "Alder,Harbour",
		"sort=-field." + seats.ID:                                       "Harbour,Northwind,Alder",
		"sort=field." + ind.ID:                                          "Northwind,Harbour,Alder",
		"sort=field." + guide.ID + "&q=n":                               "Northwind",
		"sort=-name":                                                    "Northwind,Harbour,Alder",
		"sort=since&kind=customer":                                      "Alder,Harbour,Northwind",
		"sort=field." + ind.ID + "&owner=-&field." + ind.ID + "=" + art: "",
	} {
		if got := b.names(query); got != want {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}
	b.ada("GET", "/companies?field."+orgID+"=x", nil, 400, nil)
	b.ada("GET", "/companies?sort=what", nil, 400, nil)
	b.ada("GET", "/companies?field."+seats.ID+"=many", nil, 400, nil)

	// A form that knows nothing of own fields leaves them.
	in := n.CompanyInput
	in.Fields, in.City = nil, "Guelph"
	b.ada("PUT", "/companies/"+n.ID, in, 200, nil)
	n = b.fresh(n.ID)
	if len(n.Fields) != 6 {
		t.Fatalf("fields went: %+v", n.Fields)
	}

	// A choice that goes, goes from the records and the lists.
	var l List
	b.ada("POST", "/lists", ListInput{Name: "Games", Query: "field." + ind.ID + "=" + games + "&sort=-since"}, 200, &l)
	edit := ind.FieldInput
	edit.Choices, edit.Required = []Choice{{ID: health, Name: "Care"}, {Name: "New"}}, true
	b.ada("PUT", "/fields/"+ind.ID, edit, 200, &ind)
	if ind.Choices[0].Name != "Care" || ind.Choices[1].ID == "" || ind.Used != 1 {
		t.Fatalf("field %+v", ind)
	}
	var ls Lists
	b.ada("GET", "/lists", nil, 200, &ls)
	if ls.Lists[0].Query != "sort=-since" || ls.Lists[0].Total != 3 || ls.All != 3 {
		t.Fatalf("lists %+v", ls)
	}
	edit.Kind = "text"
	b.ada("PUT", "/fields/"+ind.ID, edit, 409, nil)
	// It has to be filled in now, by a form that has it.
	b.ada("PUT", "/companies/"+n.ID, n.CompanyInput, 400, nil)
	n = b.fresh(n.ID)
	if _, still := n.Fields[ind.ID]; still || len(n.Fields) != 5 {
		t.Fatalf("a choice stayed: %+v", n.Fields)
	}

	// Files: by name, with choices and people by name.
	var did ImportResult
	b.ada("POST", "/companies/import", ImportInput{CSV: "Name,Industry,Guide,Tags,Seats,Payment Terms,Tax Numbers\nHarbour,New,Morgan,Big; Loud,,45,eu-de DE123456789\nAlder,Nope,,,,,", Apply: true, Name: "x.csv"}, 200, &did)
	if did.Update != 1 || did.Errors != 1 {
		t.Fatalf("import %+v", did)
	}
	h = b.fresh(h.ID)
	if h.Fields[ind.ID] != ind.Choices[1].ID || h.Fields[guide.ID] != mo.ID || h.Fields[seats.ID] != "100" || h.Billing.Terms != 45 || h.Billing.TaxNumbers[0].Number != "123456789" {
		t.Fatalf("imported %+v %+v", h.Fields, h.Billing)
	}
	b.ada("POST", "/companies/import", ImportInput{CSV: "Name,Industry,Payment Terms\nHarbour,New,45", Apply: true}, 200, &did)
	if did.Same != 1 {
		t.Fatalf("the same again: %+v", did)
	}
	// Undoing puts back what still fits: the field that went stays gone.
	b.ada("DELETE", "/fields/"+seats.ID, nil, 200, nil)
	var past ImportList
	b.ada("GET", "/imports", nil, 200, &past)
	var undone UndoResult
	b.ada("POST", "/imports/"+past.Imports[0].ID+"/undo", nil, 200, &undone)
	h = b.fresh(h.ID)
	if undone.Restored != 1 || len(h.Fields) != 1 || h.Fields[ind.ID] != health || h.Billing.Terms != 30 || len(h.Billing.TaxNumbers) != 0 {
		t.Fatalf("undone %+v %+v %+v", undone, h.Fields, h.Billing)
	}

	// Someone who is deleted is named by nothing.
	b.ada("DELETE", "/people/"+mo.ID, nil, 200, nil)
	n = b.fresh(n.ID)
	if n.Fields[guide.ID] != "" {
		t.Fatal("a field names someone who was deleted")
	}

	// The other records have fields too, and people's need their right.
	shirt := b.field(FieldInput{Target: "person", Name: "Shirt", Kind: "text"})
	french := b.field(FieldInput{Target: "contact", Name: "Speaks French", Kind: "yesno"})
	window := b.field(FieldInput{Target: "deal", Name: "Window", Kind: "link"})
	var p Person
	b.ada("POST", "/people", PersonInput{Name: "Sam", Fields: Values{shirt.ID: " M "}}, 200, &p)
	var k Contact
	b.ada("POST", "/companies/"+n.ID+"/contacts", ContactInput{Name: "Ari", Fields: Values{french.ID: "true"}}, 200, &k)
	var d Deal
	b.ada("POST", "/deals", DealInput{CompanyID: n.ID, Name: "Hosting", Fields: Values{window.ID: "example.com/a"}}, 200, &d)
	d.Stage = "talking"
	b.ada("PUT", "/deals/"+d.ID, d.DealInput, 200, &d)
	if p.Fields[shirt.ID] != "M" || k.Fields[french.ID] != "true" || d.Fields[window.ID] != "https://example.com/a" {
		t.Fatalf("%+v %+v %+v", p.Fields, k.Fields, d.Fields)
	}
	b.rights[CustomersManage] = true
	var fl FieldList
	b.as("ben", "GET", "/fields", nil, 200, &fl)
	if len(fl.Fields) != 7 || slices.ContainsFunc(fl.Fields, func(f Field) bool { return f.Target == "person" }) {
		t.Fatalf("ben sees %+v", fl.Fields)
	}
	b.as("ben", "POST", "/fields", FieldInput{Target: "person", Name: "Pay", Kind: "number"}, 403, nil)
	b.as("ben", "DELETE", "/fields/"+shirt.ID, nil, 404, nil)
}

func TestLists(t *testing.T) {
	b := newBench(t)
	a := b.firm(CompanyInput{Name: "Alder"})
	b.firm(CompanyInput{Name: "Birch", Kind: "supplier"})
	b.exec(`INSERT INTO business_health(tenant_id,company_id,day,score) VALUES(1,$1,'2026-12-01',90),(1,$1,'2026-12-31',41)`, a.ID)
	b.rights[CustomersRead] = true
	var mine, all List
	b.as("ben", "POST", "/lists", ListInput{Name: "Mine", Query: "kind=supplier&limit=5&q="}, 200, &mine)
	if mine.Query != "kind=supplier" || mine.Total != 1 || !mine.Mine {
		t.Fatalf("list %+v", mine)
	}
	b.as("ben", "POST", "/lists", ListInput{Name: "For All", Shared: true}, 403, nil)
	b.as("ben", "POST", "/lists", ListInput{Name: "Bad", Query: "kind=x"}, 400, nil)
	b.ada("POST", "/lists", ListInput{Name: "At Risk Now", Query: "health=risk", Shared: true}, 200, &all)
	var got Lists
	b.ada("GET", "/lists", nil, 200, &got)
	if len(got.Lists) != 1 || got.Lists[0].Total != 1 || got.AtRisk != 1 || got.All != 2 {
		t.Fatalf("ada sees %+v", got)
	}
	b.as("ben", "GET", "/lists", nil, 200, &got)
	if len(got.Lists) != 2 || got.Lists[0].Mine || !got.Lists[1].Mine {
		t.Fatalf("ben sees %+v", got)
	}
	b.as("ben", "PUT", "/lists/"+all.ID, ListInput{Name: "Mine Now", Revision: 1}, 404, nil)
	b.as("ben", "DELETE", "/lists/"+all.ID, nil, 404, nil)
	b.ada("PUT", "/lists/"+mine.ID, mine.ListInput, 404, nil)
	mine.Name = "Suppliers"
	b.as("ben", "PUT", "/lists/"+mine.ID, mine.ListInput, 200, &mine)
	b.as("ben", "DELETE", "/lists/"+mine.ID, nil, 200, nil)
}

func TestBulk(t *testing.T) {
	b := newBench(t)
	fired := 0
	b.m.Event = func(_ context.Context, event, _, _ string, _ map[string]any) int {
		if event == EventCustomer {
			fired++
		}
		return 1
	}
	mo := b.person("Morgan", "")
	a, c := b.firm(CompanyInput{Name: "Alder", Kind: "prospect", Notes: "x"}), b.firm(CompanyInput{Name: "Cedar", Kind: "prospect", OwnerID: mo.ID})
	f := b.field(FieldInput{Target: "company", Name: "Size", Kind: "one", Choices: []Choice{{Name: "S"}, {Name: "L"}}})
	ids := []string{a.ID, c.ID}
	bulk := func(field, value string, apply bool) (r BulkResult) {
		t.Helper()
		b.ada("POST", "/companies/bulk", BulkInput{IDs: ids, Field: field, Value: value, Apply: apply}, 200, &r)
		return
	}
	if r := bulk("owner", mo.ID, false); r.Change != 1 || r.Same != 1 || r.Rows[0].After != mo.ID || r.Rows[1].Action != "same" || r.Applied {
		t.Fatalf("looking: %+v", r)
	}
	if b.names("owner="+mo.ID) != "Cedar" {
		t.Fatal("looking changed something")
	}
	bulk("owner", mo.ID, true)
	c = b.fresh(c.ID)
	if b.names("owner="+mo.ID) != "Alder,Cedar" || c.Revision != 1 {
		t.Fatalf("changed: %+v", c)
	}
	var past ImportList
	b.ada("GET", "/imports", nil, 200, &past)
	if len(past.Imports) != 1 || past.Imports[0].Name != "Changed Looked After By" || past.Imports[0].Updated != 1 {
		t.Fatalf("past %+v", past)
	}
	b.ada("POST", "/imports/"+past.Imports[0].ID+"/undo", nil, 200, nil)
	if b.names("owner="+mo.ID) != "Cedar" {
		t.Fatal("it was not undone")
	}
	bulk("terms", "60", true)
	bulk(f.ID, f.Choices[1].ID, true)
	fired = 0
	bulk("kind", "customer", true)
	if fired != 2 {
		t.Fatalf("%d playbooks heard of a new customer", fired)
	}
	bulk("archived", "true", true)
	if b.names("archived=true&kind=customer&field."+f.ID+"="+f.Choices[1].ID) != "Alder,Cedar" {
		t.Fatal("not all changes are there")
	}
	a = b.fresh(a.ID)
	if a.Billing.Terms != 60 || a.Notes != "x" {
		t.Fatalf("a %+v", a)
	}
	for field, value := range map[string]string{"kind": "friend", "owner": orgID, "since": "soon", "terms": "x", f.ID: "XL", "name": "y"} {
		b.ada("POST", "/companies/bulk", BulkInput{IDs: ids, Field: field, Value: value, Apply: true}, 400, nil)
	}
	b.ada("POST", "/companies/bulk", BulkInput{Field: "kind", Value: "customer"}, 400, nil)
}

func TestTaxNumbers(t *testing.T) {
	for _, x := range []struct{ scheme, in, out string }{
		{"ca-gst", "123456782 RT 0001", "123456782RT0001"}, {"ca-gst", "123456789RT0001", ""}, {"ca-gst", "123456782", ""},
		{"ca-qst", "1234567890 tq 0001", "1234567890TQ0001"}, {"gb-vat", "GB 980 7806 84", "980780684"}, {"gb-vat", "980780685", ""},
		{"us-ein", "123456789", "12-3456789"}, {"us-ein", "12-345", ""}, {"eu-de", "DE 123 456 789", "123456789"}, {"eu-de", "12345678", ""},
		{"eu-nl", "NL123456789B01", "123456789B01"}, {"eu-at", "ATU12345678", "U12345678"}, {"eu-us", "1", ""}, {"other", " A 1 ", "A 1"}, {"other", "", ""}, {"", "1", ""},
	} {
		n := TaxNumber{Scheme: x.scheme, Number: x.in}
		if err := n.written(); (err == nil) != (x.out != "") || err == nil && n.Number != x.out {
			t.Errorf("%s %s: %s %v", x.scheme, x.in, n.Number, err)
		}
	}
}

func TestBilling(t *testing.T) {
	b := newBench(t)
	answer, asked, status := `{"valid":true,"userError":"VALID"}`, "", 200
	eu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		asked = string(raw)
		w.WriteHeader(status)
		io.WriteString(w, answer)
	}))
	defer eu.Close()
	b.m.TaxURL, b.m.TaxClient = eu.URL, eu.Client()
	c := b.firm(CompanyInput{Name: "Orchard"})
	if c.Billing == nil || c.Billing.Terms != 30 || c.Billing.TaxNumbers == nil {
		t.Fatalf("billing of a new company: %+v", c.Billing)
	}
	at := time.Now()
	in := c.CompanyInput
	in.Billing = &Billing{LegalName: "Orchard Board", Terms: 60, OrderNumber: true, Email: "pay@orchard.example", TaxNumbers: []TaxNumber{{Scheme: "eu-de", Number: "DE123456789", CheckedAt: &at, Registered: true}}}
	b.ada("PUT", "/companies/"+c.ID, in, 200, nil)
	c = b.fresh(c.ID)
	if n := c.Billing.TaxNumbers[0]; n.Registered || n.CheckedAt != nil {
		t.Fatal("a caller said that the EU confirmed a number")
	}
	b.ada("POST", "/companies/"+c.ID+"/tax-check", TaxCheckInput{"eu-fr"}, 400, nil)
	b.ada("POST", "/companies/"+c.ID+"/tax-check", TaxCheckInput{"eu-de"}, 200, nil)
	c = b.fresh(c.ID)
	if n := c.Billing.TaxNumbers[0]; !n.Registered || n.CheckedAt == nil || asked != `{"countryCode":"DE","vatNumber":"123456789"}` {
		t.Fatalf("checked %+v, asked %s", n, asked)
	}
	// It stays confirmed until the number changes, and an office that is
	// down says nothing about it.
	in = c.CompanyInput
	in.Billing.Terms = 15
	b.ada("PUT", "/companies/"+c.ID, in, 200, nil)
	c = b.fresh(c.ID)
	answer = `{"valid":false,"userError":"MS_UNAVAILABLE"}`
	b.ada("POST", "/companies/"+c.ID+"/tax-check", TaxCheckInput{"eu-de"}, 503, nil)
	status = 500
	b.ada("POST", "/companies/"+c.ID+"/tax-check", TaxCheckInput{"eu-de"}, 503, nil)
	c = b.fresh(c.ID)
	if !c.Billing.TaxNumbers[0].Registered || c.Billing.Terms != 15 {
		t.Fatalf("after: %+v", c.Billing)
	}
	in = c.CompanyInput
	in.Billing.TaxNumbers[0].Number = "987654321"
	b.ada("PUT", "/companies/"+c.ID, in, 200, nil)
	c = b.fresh(c.ID)
	if c.Billing.TaxNumbers[0].Registered {
		t.Fatal("another number is still confirmed")
	}
	for _, bad := range []Billing{{Exempt: true}, {Terms: -1}, {Email: "x"}, {TaxNumbers: []TaxNumber{{Scheme: "eu-de", Number: "1"}}}} {
		in.Billing, in.Revision = &bad, c.Revision
		b.ada("PUT", "/companies/"+c.ID, in, 400, nil)
	}

	// Whoever looks after it hears of a certificate that ends, once.
	var told []string
	b.m.Tell = func(_ context.Context, account string, n Note) error {
		told = append(told, account+" "+n.Title)
		return nil
	}
	pri := b.person("Priya", benID)
	in.OwnerID, in.Billing = pri.ID, &Billing{Exempt: true, ExemptReason: "School", ExemptUntil: "2027-01-20", Terms: 60}
	b.ada("PUT", "/companies/"+c.ID, in, 200, nil)
	c = b.fresh(c.ID)
	ctx := tenant.AsPlatform(context.Background())
	for range 2 {
		if err := b.m.remindExempt(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(told) != 1 || told[0] != benID+" A Tax Certificate Ends Soon: Orchard" {
		t.Fatalf("told %v", told)
	}
	in.Billing.ExemptUntil, in.Revision = "2028-01-20", c.Revision
	b.ada("PUT", "/companies/"+c.ID, in, 200, nil)
	c = b.fresh(c.ID)
	if err := b.m.remindExempt(ctx); err != nil || len(told) != 1 {
		t.Fatal(err, told)
	}
}

func TestPeriods(t *testing.T) {
	day := func(s string) time.Time { d, _ := time.Parse(time.DateOnly, s); return d }
	for _, x := range []struct {
		since, until, step string
		n                  int
		first, last        Period
	}{
		{"2026-01-01", "2026-12-31", "month", 12, Period{"2026-01-01", "2026-01-31"}, Period{"2026-12-01", "2026-12-31"}},
		{"2026-01-15", "2026-05-02", "month", 5, Period{"2026-01-15", "2026-01-31"}, Period{"2026-05-01", "2026-05-02"}},
		{"2026-10-01", "2026-12-31", "week", 14, Period{"2026-10-01", "2026-10-04"}, Period{"2026-12-28", "2026-12-31"}},
		{"2026-12-31", "2026-12-31", "day", 1, Period{"2026-12-31", "2026-12-31"}, Period{"2026-12-31", "2026-12-31"}},
	} {
		step, p := reportAsk{since: day(x.since), until: day(x.until)}.periods()
		if step != x.step || len(p) != x.n || p[0] != x.first || p[len(p)-1] != x.last {
			t.Errorf("%s to %s: %s %v", x.since, x.until, step, p)
		}
	}
	at := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	for every, want := range map[string]string{"week": "2027-01-04T13:00:00Z", "month": "2027-01-01T13:00:00Z"} {
		if d, err := nextMail(every, "08:00", "America/Toronto", at); err != nil || d.Format(time.RFC3339) != want {
			t.Errorf("%s: %v %v", every, d, err)
		}
	}
}

func TestReports(t *testing.T) {
	b := newBench(t)
	pri := b.person("Priya", benID)
	a := b.firm(CompanyInput{Name: "Alder", Since: "2026-02-10", OwnerID: pri.ID})
	c := b.firm(CompanyInput{Name: "Cedar", Since: "2020-01-01"})
	b.exec(`UPDATE business_companies SET archived_at='2026-06-15' WHERE id=$1`, c.ID)
	b.exec(`INSERT INTO business_health(tenant_id,company_id,day,score) VALUES(1,$1,'2026-12-30',80)`, a.ID)
	deal := func(company, name, value, per, stage, closed string) {
		b.ada("POST", "/deals", DealInput{CompanyID: company, Name: name, Value: value, Per: per, Stage: stage}, 200, nil)
		b.exec(`UPDATE business_deals SET closed_at=$2::text::timestamptz,created_at=$2::text::timestamptz-interval '10 days' WHERE name=$1`, name, closed)
	}
	deal(a.ID, "one", "100", "month", "agreed", "2026-03-31T23:30:00Z")
	deal(a.ID, "two", "100", "year", "agreed", "2026-03-02T00:00:00Z")
	deal(a.ID, "three", "500", "once", "agreed", "2026-12-01T00:00:00Z")
	deal(c.ID, "four", "900", "month", "lost", "2026-12-01T00:00:00Z")
	b.exec(`UPDATE business_people SET started_on='2024-12-31'`)
	b.m.Support = func(_ context.Context, ids []string, p []Period) (SupportNumbers, error) {
		return SupportNumbers{Raised: make([]int, len(p)), ReplyMet: 7, ReplyMissed: 1, Ratings: len(ids), Rating: 4.36}, nil
	}
	report := func(who, query string) (Reports, map[string]string) {
		t.Helper()
		var r Reports
		b.as(who, "GET", "/reports?"+query, nil, 200, &r)
		got := map[string]string{}
		for _, x := range r.Reports {
			got[x.Report] = strings.Join(x.Values, " ")
			for _, m := range x.Metrics {
				got[x.Report+"."+m.Metric] = m.Value + "/" + m.Of
			}
			if len(x.Values) != len(r.Periods) {
				t.Fatalf("%s has %d values for %d periods", x.Report, len(x.Values), len(r.Periods))
			}
		}
		return r, got
	}
	_, got := report("ada", "")
	for k, want := range map[string]string{
		"sales": "0.00 0.00 108.33 0.00 0.00 0.00 0.00 0.00 0.00 0.00 0.00 0.00", "sales.agreed": "3/4", "sales.won": "75/", "sales.days": "10/", "sales.once": "500.00/",
		"customers": "1 2 2 2 2 1 1 1 1 1 1 1", "customers.joined": "1/", "customers.left": "1/", "customers.health": "80/",
		"support.reply": "88/", "support.solve": "/", "support.rating": "/", "people": "1 1 1 1 1 1 1 1 1 1 1 1", "people.stay": "2/",
	} {
		if got[k] != want {
			t.Errorf("%s: %q, want %q", k, got[k], want)
		}
	}
	if _, got = report("ada", "owner="+pri.ID+"&since=2026-12-01&until=2026-12-31"); got["sales.agreed"] != "0/0" || got["customers.joined"] != "0/" || got["support.rating"] != "4.4/5" {
		t.Errorf("of one owner: %v", got)
	}
	var l List
	b.ada("POST", "/lists", ListInput{Name: "A", Query: "q=alder"}, 200, &l)
	if _, got = report("ada", "list="+l.ID); got["sales.agreed"] != "3/3" || got["customers.left"] != "0/" {
		t.Errorf("of a list: %v", got)
	}
	b.as("ben", "GET", "/reports", nil, 403, nil)
	b.rights[PeopleRead] = true
	if r, _ := report("ben", ""); len(r.Reports) != 1 || r.Reports[0].Report != "people" {
		t.Errorf("ben sees %+v", r.Reports)
	}
	b.ada("GET", "/reports?since=2026-12-01&until=2026-01-01", nil, 400, nil)
	if s := b.ada("GET", "/reports.csv", nil, 200, nil); !strings.Contains(s, "Sales,Deals agreed,2026-01-01,2026-12-31,3,4,") {
		t.Errorf("csv %s", s)
	}

	// By email, to each what they may read.
	mails := map[string]string{}
	b.ada("PUT", "/reports/mail", ReportMail{Active: true, Every: "month", At: "08:00", Zone: "UTC"}, 409, nil)
	b.m.HasMail = func(context.Context) bool { return true }
	b.m.Mail = func(_ context.Context, to, subject, body, name string, file []byte) error {
		mails[to] += subject + body + name
		return nil
	}
	b.m.Can = func(_ context.Context, account, right string) bool {
		return account == adaID || right == PeopleRead || right == CustomersManage && b.rights[right]
	}
	var set ReportMail
	b.ada("PUT", "/reports/mail", ReportMail{Active: true, Every: "month", At: "08:00", Zone: "Nowhere"}, 400, nil)
	b.as("ben", "PUT", "/reports/mail", ReportMail{Active: true, Every: "month", At: "08:00", Zone: "UTC", Everyone: true}, 403, nil)
	b.as("ben", "PUT", "/reports/mail", ReportMail{Active: true, Every: "month", At: "08:00", Zone: "UTC"}, 200, nil)
	b.ada("PUT", "/reports/mail", ReportMail{Active: true, Every: "month", At: "08:00", Zone: "UTC", Everyone: true}, 200, &set)
	if !set.Active || set.NextAt == nil || set.NextAt.Format(time.RFC3339) != "2027-01-01T08:00:00Z" {
		t.Fatalf("set %+v", set)
	}
	ctx := tenant.AsPlatform(context.Background())
	send := func() {
		t.Helper()
		if err := b.m.mailReports(ctx); err != nil {
			t.Fatal(err)
		}
	}
	send()
	if len(mails) != 0 {
		t.Fatal("sent too early")
	}
	b.m.now = func() time.Time { return time.Date(2027, 1, 1, 8, 1, 0, 0, time.UTC) }
	send()
	send()
	if len(mails) != 2 || strings.Count(mails["ada@example.com"], "Business Reports, December 2026") != 1 || !strings.Contains(mails["ada@example.com"], "SALES") ||
		strings.Contains(mails["ben@example.com"], "SALES") || !strings.Contains(mails["ben@example.com"], "PEOPLE") {
		t.Fatalf("mails %v", mails)
	}
	b.ada("PUT", "/reports/mail", ReportMail{}, 200, &set)
	if set.Active {
		t.Fatal("it did not stop")
	}
}

func TestExport(t *testing.T) {
	b := newBench(t)
	size := b.field(FieldInput{Target: "company", Name: "Size", Kind: "one", Choices: []Choice{{Name: "Large"}}})
	mo := b.person("Morgan", "")
	a := b.firm(CompanyInput{Name: "Alder", OwnerID: mo.ID, Phone: "+1 555 0100", Notes: "=1+1\nline", Fields: Values{size.ID: size.Choices[0].ID}, Billing: &Billing{LegalName: "Alder Ltd.", Terms: 15, TaxNumbers: []TaxNumber{{Scheme: "ca-gst", Number: "123456782RT0001"}, {Scheme: "other", Number: "A B"}}}})
	b.firm(CompanyInput{Name: "Birch"})
	b.ada("POST", "/companies/"+a.ID+"/contacts", ContactInput{Name: "Ari", Main: true}, 200, nil)
	b.ada("POST", "/companies/"+a.ID+"/activities", map[string]string{"body": "Hello", "kind": "call"}, 200, nil)
	b.ada("POST", "/deals", DealInput{CompanyID: a.ID, Name: "Hosting"}, 200, nil)
	b.ada("POST", "/leads", LeadInput{Name: "Kim"}, 200, nil)
	var n ExportCounts
	b.ada("GET", "/export", nil, 200, &n)
	if n != (ExportCounts{Companies: 2, Contacts: 1, Activities: 1, Deals: 1, Leads: 1, People: 1}) {
		t.Fatalf("counts %+v", n)
	}
	open := func(parts ...string) map[string]string {
		t.Helper()
		raw := b.ada("POST", "/export", ExportInput{Parts: parts, Format: "csv"}, 200, nil)
		z, err := zip.NewReader(bytes.NewReader([]byte(raw)), int64(len(raw)))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, f := range z.File {
			r, _ := f.Open()
			s, _ := io.ReadAll(r)
			out[f.Name] = string(s)
		}
		return out
	}
	files := open("companies", "timeline", "deals", "people")
	if len(files) != 6 || !strings.Contains(files["timeline.csv"], "call,Alder,,Hello,ada") || !strings.Contains(files["deals.csv"], "Hosting,Alder") {
		t.Fatalf("files %v", files)
	}
	// The files change nothing when they are imported again, and bring
	// back what was deleted.
	for kind, file := range map[string]string{"companies": "companies.csv", "contacts": "contacts.csv", "people": "people.csv"} {
		var did ImportResult
		b.ada("POST", "/"+kind+"/import", ImportInput{CSV: files[file]}, 200, &did)
		if did.Same != len(did.Rows) {
			t.Errorf("%s again: %+v", file, did)
		}
	}
	b.ada("DELETE", "/companies/"+a.ID, nil, 200, nil)
	b.ada("POST", "/companies/import", ImportInput{CSV: files["companies.csv"], Apply: true}, 200, nil)
	var l CompanyList
	b.ada("GET", "/companies?q=alder", nil, 200, &l)
	if c := l.Companies[0]; c.OwnerID != mo.ID || c.Phone != a.Phone || c.Notes != a.Notes || c.Fields[size.ID] != size.Choices[0].ID || !same(c.Billing, a.Billing) {
		t.Fatalf("back: %+v %+v", c, c.Billing)
	}
	var x Export
	if err := json.Unmarshal([]byte(b.ada("POST", "/export", ExportInput{Parts: []string{"people"}, Format: "json"}, 200, nil)), &x); err != nil || len(x.People) != 1 || x.Companies != nil || len(x.Fields) != 0 {
		t.Fatalf("json %v %+v", err, x)
	}
	if s := b.ada("POST", "/export", ExportInput{IDs: []string{l.Companies[0].ID}}, 200, nil); !strings.Contains(s, "Alder") || strings.Contains(s, "Birch") {
		t.Fatalf("chosen ones: %s", s)
	}
	b.rights[CustomersManage] = true
	b.as("ben", "POST", "/export", ExportInput{Parts: []string{"companies", "people"}, Format: "csv"}, 403, nil)
	b.as("ben", "POST", "/export", ExportInput{Parts: []string{"companies"}, Format: "csv"}, 200, nil)
}
