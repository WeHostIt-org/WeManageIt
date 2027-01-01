package business

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

func monthDay(s string) time.Time { t, _ := time.Parse(time.DateOnly, s); return t }

func TestContractLines(t *testing.T) {
	c := Contract{ContractInput: ContractInput{StartsOn: "2027-01-17", EndsOn: "2028-01-16", Discount: "10.00", Lines: []SoldLine{
		{Name: "Hosting", Billed: "month", Quantity: "2.00", Price: "31.00"}, {Name: "Domain", Billed: "year", Quantity: "1.00", Price: "120.00"},
		{Name: "Set Up", Billed: "once", Quantity: "1.00", Price: "500.00"}, {Name: "Help", Billed: "hour", Quantity: "1.00", Price: "150.00"}}}}
	say := func(month string, spread bool) string {
		out := []string{}
		for _, l := range contractLines(c, monthDay(month), spread) {
			out = append(out, l.Name+"="+l.Quantity+"x"+l.Price+"="+l.Amount)
		}
		return strings.Join(out, "; ")
	}
	for month, want := range map[string]string{
		"2026-12-01": "",
		"2027-01-01": "Hosting, 15 of 31 days=0.97x31.00=30.07; Domain=1.00x120.00=120.00; Set Up=1.00x500.00=500.00; Discount of 10%=1.00x-65.01=-65.01",
		"2027-02-01": "Hosting=2.00x31.00=62.00; Discount of 10%=1.00x-6.20=-6.20",
		"2028-01-01": "Hosting, 16 of 31 days=1.03x31.00=31.93; Discount of 10%=1.00x-3.19=-3.19",
		"2028-02-01": "",
	} {
		if got := say(month, false); got != want {
			t.Errorf("%s: %s", month, got)
		}
	}
	if got := say("2027-02-01", true); got != "Hosting=2.00x31.00=62.00; Domain=1.00x10.00=10.00; Discount of 10%=1.00x-7.20=-7.20" {
		t.Error(got)
	}
}

func TestRates(t *testing.T) {
	b := rateBook{"": {{Cost: "60.00", Price: "140.00", From: "2027-01-01"}, {Cost: "50.00", Price: "120.00"}}, "tSupport": {{Cost: "45.00", Price: "0.00"}}, "pada": {{Cost: "0.00", Price: "200.00", From: "2027-02-01"}}}
	for _, x := range []struct {
		person, team, day string
		cost, price       int64
	}{{"", "", "2026-12-31", 5000, 12000}, {"", "", "2027-01-01", 6000, 14000}, {"ben", "Support", "2027-01-05", 4500, 14000}, {"ada", "Support", "2027-01-31", 4500, 14000}, {"ada", "", "2027-02-01", 6000, 20000}} {
		if c, p := b.at(x.person, x.team, x.day); c != x.cost || p != x.price {
			t.Errorf("%+v: %d %d", x, c, p)
		}
	}
	list := []Centre{{ID: "1", CentreInput: CentreInput{Shares: []CentreShare{{Team: "Support", Percent: 50}, {PersonID: "ada", Percent: 20}}}}, {ID: "2", CentreInput: CentreInput{Shares: []CentreShare{{Team: "Support", Percent: 25}}}}}
	if s := sharesOf(list, "ada", "Support"); s["1"] != 6000 || s["2"] != 2000 || s[""] != 2000 {
		t.Error(s)
	}
	if s := sharesOf(list, "ben", "Sales"); len(s) != 1 || s[""] != 10000 {
		t.Error(s)
	}
}

// standIn is an accounting system that remembers what it was sent.
type standIn struct {
	t        *testing.T
	provider string
	calls    []string
	// next answers the next post with this status instead.
	next     int
	invoices map[string]map[string]any
	keys     map[string]string
	open     string
	gone     bool
	refresh  int
}

func (s *standIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	s.calls = append(s.calls, r.Method+" "+r.URL.Path+" "+string(raw))
	answer := func(v any) { w.Header().Set("Content-Type", "application/json"); _ = json.NewEncoder(w).Encode(v) }
	if r.URL.Path == "/token" {
		if u, p, _ := r.BasicAuth(); u != "client" || p != "secret" {
			w.WriteHeader(401)
			return
		}
		f, _ := url.ParseQuery(string(raw))
		if f.Get("grant_type") == "authorization_code" && (f.Get("code") != "code1" || f.Get("redirect_uri") != "https://it.example.com/oauth/business") {
			w.WriteHeader(400)
			return
		}
		if s.gone {
			w.WriteHeader(400)
			answer(map[string]string{"error": "invalid_grant"})
			return
		}
		s.refresh++
		answer(map[string]any{"access_token": "access" + fmt.Sprint(s.refresh), "refresh_token": "refresh" + fmt.Sprint(s.refresh), "expires_in": 1800})
		return
	}
	if r.URL.Path == "/revoke" {
		return
	}
	if r.Header.Get("Authorization") != "Bearer access"+fmt.Sprint(s.refresh) {
		s.t.Errorf("%s with %s", r.URL.Path, r.Header.Get("Authorization"))
	}
	if r.Method == "POST" && s.next != 0 && strings.HasSuffix(strings.ToLower(r.URL.Path), "invoice"+map[bool]string{true: "s"}[s.provider == "xero"]) {
		n := s.next
		s.next = 0
		w.WriteHeader(n)
		if n == 400 {
			answer(map[string]any{"Fault": map[string]any{"Error": []any{map[string]string{"Message": "Bad account", "Detail": "The item is not active"}}}, "Message": "Bad account"})
		}
		return
	}
	if s.provider == "xero" {
		s.xero(w, r, raw, answer)
		return
	}
	switch path := strings.TrimPrefix(r.URL.Path, "/v3/77/"); path {
	case "query":
		q := r.URL.Query().Get("query")
		switch {
		case strings.Contains(q, "CompanyInfo"):
			answer(map[string]any{"QueryResponse": map[string]any{"CompanyInfo": []any{map[string]string{"CompanyName": "Cedar Loop", "Country": "CA"}}}})
		case strings.Contains(q, "from Invoice"):
			list := []any{}
			for id, x := range s.invoices {
				if strings.Contains(q, "'"+id+"'") {
					x["Balance"] = json.Number(s.open)
					list = append(list, x)
				}
			}
			answer(map[string]any{"QueryResponse": map[string]any{"Invoice": list}})
		default:
			answer(map[string]any{"QueryResponse": map[string]any{}})
		}
	case "customer":
		answer(map[string]any{"Customer": map[string]string{"Id": "9", "DisplayName": "Harbour Dental Ltd"}})
	case "vendor":
		answer(map[string]any{"Vendor": map[string]string{"Id": "12"}})
	case "bill":
		answer(map[string]any{"Bill": map[string]any{"Id": "501", "TotalAmt": 10}})
	case "invoice":
		key := r.URL.Query().Get("requestid")
		if id := s.keys[key]; id != "" {
			answer(map[string]any{"Invoice": s.invoices[id]})
			return
		}
		var in map[string]any
		_ = json.Unmarshal(raw, &in)
		id := fmt.Sprint(100 + len(s.invoices))
		x := map[string]any{"Id": id, "DocNumber": "INV-" + id, "TxnDate": in["TxnDate"], "DueDate": in["DueDate"], "TotalAmt": json.Number("113.00"), "Balance": json.Number("113.00"), "CustomerRef": map[string]string{"value": "9"}}
		s.invoices[id], s.keys[key] = x, id
		answer(map[string]any{"Invoice": x})
	default:
		s.t.Errorf("asked %s", path)
	}
}

func (s *standIn) xero(w http.ResponseWriter, r *http.Request, raw []byte, answer func(any)) {
	if r.URL.Path == "/connections" {
		answer([]map[string]string{{"tenantId": "org-1", "tenantName": "Cedar Loop", "tenantType": "ORGANISATION", "updatedDateUtc": "2026"}})
		return
	}
	if r.Header.Get("xero-tenant-id") != "org-1" {
		s.t.Error("no organisation")
	}
	switch r.URL.Path {
	case "/v3/Accounts":
		answer(map[string]any{"Accounts": []any{map[string]string{"Code": "200", "Name": "Sales", "Class": "REVENUE", "Status": "ACTIVE"}, map[string]string{"Code": "400", "Name": "Hosting", "Class": "EXPENSE", "Status": "ACTIVE"}, map[string]string{"Code": "9", "Name": "Old", "Class": "REVENUE", "Status": "ARCHIVED"}}})
	case "/v3/TaxRates":
		answer(map[string]any{"TaxRates": []any{map[string]string{"TaxType": "OUTPUT2", "Name": "HST", "Status": "ACTIVE"}}})
	case "/v3/Invoices":
		if r.Method == "POST" {
			var in struct{ Invoices []map[string]any }
			_ = json.Unmarshal(raw, &in)
			x := in.Invoices[0]
			id := fmt.Sprintf("inv-%d", len(s.invoices)+1)
			made := map[string]any{"InvoiceID": id, "InvoiceNumber": "X-1", "Status": x["Status"], "Type": x["Type"], "Reference": x["Reference"], "DateString": fmt.Sprint(x["Date"], "T00:00:00"), "DueDateString": fmt.Sprint(x["DueDate"], "T00:00:00"), "Total": 113, "AmountDue": 113, "Contact": map[string]string{"ContactID": "con-1"}}
			s.invoices[id] = made
			answer(map[string]any{"Invoices": []any{made}})
			return
		}
		list := []any{}
		for id, x := range s.invoices {
			if where := r.URL.Query().Get("where"); where != "" && strings.Contains(where, fmt.Sprintf(`"%s"`, x["Reference"])) || strings.Contains(r.URL.Query().Get("IDs"), id) {
				list = append(list, x)
			}
		}
		answer(map[string]any{"Invoices": list})
	default:
		s.t.Errorf("asked %s", r.URL.Path)
	}
}

// connect signs in to a stand-in of an accounting system.
func (b *bench) connect(provider string) *standIn {
	b.t.Helper()
	s := &standIn{t: b.t, provider: provider, invoices: map[string]map[string]any{}, keys: map[string]string{}, open: "113.00"}
	srv := httptest.NewServer(s)
	b.t.Cleanup(srv.Close)
	b.m.BooksClient = srv.Client()
	b.m.booksPlaces = map[string]booksPlaces{provider: {srv.URL + "/authorize", srv.URL + "/token", srv.URL + "/revoke", srv.URL + "/v3/", srv.URL + "/connections"}}
	b.m.Base = func(context.Context) string { return "https://it.example.com" }
	b.m.ActiveUser = func(_ context.Context, id string) (platform.User, bool) {
		return platform.User{ID: id, Username: "ada", Role: "admin"}, id == adaID
	}
	var now Books
	b.ada("GET", "/books", nil, 200, &now)
	b.ada("PUT", "/books/app", BooksApp{Provider: provider, ClientID: "client", ClientSecret: "secret", Revision: now.Revision}, 200, &now)
	if raw := b.ada("GET", "/books", nil, 200, nil); now.State != "off" || strings.Contains(raw, "secret") || now.RedirectURL != "https://it.example.com/oauth/business" {
		b.t.Fatalf("app %+v", now)
	}
	code, state, cookie := "code1", "", ""
	r := httptest.NewRequest("POST", "/api/business/books/sign-in", strings.NewReader("{}"))
	w := httptest.NewRecorder()
	b.mux.ServeHTTP(w, r.WithContext(platform.WithUser(platformContext(), platform.User{ID: adaID, Username: "ada", Role: "admin"})))
	var in BooksSignIn
	_ = json.Unmarshal(w.Body.Bytes(), &in)
	u, _ := url.Parse(in.URL)
	state, cookie = u.Query().Get("state"), strings.SplitN(w.Header().Get("Set-Cookie"), ";", 2)[0]
	back := func(cookie string) *httptest.ResponseRecorder {
		mux := http.NewServeMux()
		b.m.RegisterPublic(mux)
		r := httptest.NewRequest("GET", "/oauth/business?"+url.Values{"code": {code}, "state": {state}, "realmId": {"77"}}.Encode(), nil)
		r.Header.Set("Cookie", cookie)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := back(cookie); w.Code != 303 {
		b.t.Fatalf("back: %d %s", w.Code, w.Body)
	}
	if w := back(cookie); w.Code != 400 {
		b.t.Fatalf("the state worked twice: %d", w.Code)
	}
	b.ada("GET", "/books", nil, 200, &now)
	if now.State != "connected" || now.Org != "Cedar Loop" || now.Settings.Provider != provider {
		b.t.Fatalf("books %+v", now)
	}
	return s
}

func (b *bench) drafts(month string) InvoiceList {
	b.t.Helper()
	var l InvoiceList
	b.ada("GET", "/invoices/drafts?month="+month, nil, 200, &l)
	return l
}

func (b *bench) harbour() (c Company) {
	b.t.Helper()
	bill := usualBilling()
	bill.LegalName, bill.Email, bill.Terms = "Harbour Dental Ltd", "pay@harbour.example", 15
	b.ada("POST", "/companies", CompanyInput{Name: "Harbour Dental", Billing: bill}, 200, &c)
	b.ada("POST", "/contracts", ContractInput{CompanyID: c.ID, Name: "Hosting", StartsOn: "2026-02-01", Hours: 1, Lines: []SoldLine{{Name: "Hosting", Billed: "month", Quantity: "1", Price: "100", Cost: "30"}, {Name: "Help", Billed: "hour", Quantity: "1", Price: "150"}}}, 200, nil)
	return c
}

func (b *bench) settings(change func(*MoneySettings)) Books {
	b.t.Helper()
	var now Books
	b.ada("GET", "/books", nil, 200, &now)
	change(&now.Settings)
	b.ada("PUT", "/books/settings", now.Settings, 200, &now)
	return now
}

func TestInvoices(t *testing.T) {
	b, _, _, _, mails := moneyBench(t)
	c := b.harbour()
	minutes := 150
	b.m.Effort = func(_ context.Context, from, until string, projects []string) ([]Effort, error) {
		if from == "2026-12-01" && until == "2026-12-31" && projects == nil {
			return []Effort{{Account: adaID, Company: c.ID, Day: "2026-12-03", Minutes: minutes}}, nil
		}
		return nil, nil
	}
	l := b.drafts("2026-12")
	if len(l.Invoices) != 1 || l.Provider != "file" {
		t.Fatalf("drafts %+v", l)
	}
	d := l.Invoices[0]
	if d.ID != "" || d.Services != "100.00" || d.Extra != "225.00" || d.Total != "325.00" || d.Check != "hours" || d.Used != 150 || d.Included != 60 || d.Lines[1].Name != "Help, over the 1 included" || d.Lines[1].Quantity != "1.50" {
		t.Fatalf("draft %+v", d)
	}
	b.settings(func(s *MoneySettings) { s.Taxes = []TaxRate{{Name: "HST", Percent: "13"}, {Name: "GST", Percent: "5"}} })
	ref := func(d Invoice) InvoiceSend { return InvoiceSend{"2026-12", []InvoiceRef{{c.ID, d.Digest}}} }
	// More was logged since it was read.
	d = b.drafts("2026-12").Invoices[0]
	if d.WithTax != "367.25" || d.TaxName != "HST" {
		t.Fatalf("tax %+v", d)
	}
	minutes = 210
	b.ada("POST", "/invoices/send", ref(d), 409, nil)
	in := InvoiceInput{CompanyID: c.ID, Month: "2026-12", Lines: append(d.Lines[:1:1], InvoiceLine{Kind: "other", Name: "Goodwill", Quantity: "1", Price: "-20"}), OrderNumber: "PO 7"}
	b.ada("PUT", "/invoices/drafts", in, 200, &d)
	if d.ID == "" || d.Total != "80.00" || d.Revision != 1 || d.OrderNumber != "PO 7" {
		t.Fatalf("changed %+v", d)
	}
	b.ada("PUT", "/invoices/drafts", in, 409, nil)
	in.Revision, in.Skip = 1, true
	b.ada("PUT", "/invoices/drafts", in, 200, &d)
	b.ada("POST", "/invoices/send", ref(d), 409, nil)
	in.Revision, in.Skip = d.Revision, false
	b.ada("PUT", "/invoices/drafts", in, 200, &d)
	b.as("ben", "GET", "/invoices", nil, 403, nil)
	b.rights[MoneyRead] = true
	b.as("ben", "GET", "/invoices", nil, 200, nil)
	b.as("ben", "POST", "/invoices/send", ref(d), 403, nil)
	var sent InvoiceSent
	b.ada("POST", "/invoices/send", ref(d), 200, &sent)
	x := sent.Invoices[0]
	if x.State != "sent" || x.PayBy != "2027-01-15" || x.Amount != "90.40" || x.Open != "90.40" {
		t.Fatalf("sent %+v", x)
	}
	b.ada("POST", "/invoices/send", ref(d), 409, nil)
	if csv := b.ada("GET", "/invoices.csv?month=2026-12", nil, 200, nil); !strings.Contains(csv, "Harbour Dental Ltd,pay@harbour.example,2026-12-31,2027-01-15,PO 7,USD,Goodwill,1.00,") {
		t.Fatal(csv)
	}
	// The customer's page.
	b.m.Base = func(context.Context) string { return "https://it.example.com" }
	var page InvoicePage
	b.ada("POST", "/companies/"+c.ID+"/invoice-page", nil, 200, &page)
	if html := b.stranger(pathOf(b, page.URL), nil, 200); !strings.Contains(html, "USD 90.40") || !strings.Contains(html, "January 15, 2027") || strings.Contains(html, "Late") {
		t.Fatal(html)
	}
	old := page.URL
	b.ada("POST", "/companies/"+c.ID+"/invoice-page", nil, 200, &page)
	b.stranger(pathOf(b, old), nil, 404)
	// Reminders: by hand, then by themselves, each once.
	b.on("2027-01-25")
	var say ReminderInput
	b.ada("GET", "/invoices/"+x.ID+"/reminder", nil, 200, &say)
	if say.To != "pay@harbour.example" || !strings.Contains(say.Body, "USD 90.40 was due on January 15, 2027") {
		t.Fatalf("reminder %+v", say)
	}
	b.ada("POST", "/invoices/"+x.ID+"/reminder", say, 200, &x)
	if x.Reminders != 1 || x.Late != 10 || len(*mails) != 1 || !strings.Contains((*mails)[0].body, page.URL) {
		t.Fatalf("reminded %+v %v", x, *mails)
	}
	b.settings(func(s *MoneySettings) { s.Remind = true })
	for _, day := range []string{"2027-01-25", "2027-01-26", "2027-02-06", "2027-02-08"} { // the 6th is a Saturday
		b.on(day)
		for range 2 {
			if err := b.m.followMoney(platformContext()); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(*mails) != 3 || (*mails)[1].subject != "Invoice for 2026-12 is open" || (*mails)[2].subject != "Invoice for 2026-12 is 24 days late" {
		t.Fatalf("mails %v", *mails)
	}
	b.ada("GET", "/invoices?open=true", nil, 200, &l)
	x = l.Invoices[0]
	b.ada("PUT", "/invoices/"+x.ID+"/paid", InvoicePaid{Number: "1001", PayBy: x.PayBy, Amount: x.Amount, Open: "100", Revision: x.Revision}, 400, nil)
	b.ada("PUT", "/invoices/"+x.ID+"/paid", InvoicePaid{Number: "1001", PayBy: x.PayBy, Amount: x.Amount, Revision: x.Revision}, 200, &x)
	if x.PaidOn != "2027-02-08" || x.Late != 0 || x.Number != "1001" {
		t.Fatalf("paid %+v", x)
	}
	b.ada("DELETE", "/invoices/"+x.ID, nil, 409, nil)
	b.ada("DELETE", "/companies/"+c.ID, nil, 409, nil)
	b.ada("DELETE", "/companies/"+c.ID+"/invoice-page", nil, 200, nil)
	b.stranger(pathOf(b, page.URL), nil, 404)
}

func TestQuickBooks(t *testing.T) {
	b, _, _, _, _ := moneyBench(t)
	c := b.harbour()
	s := b.connect("quickbooks")
	d := b.drafts("2026-12").Invoices[0]
	ref := InvoiceSend{"2026-12", []InvoiceRef{{c.ID, d.Digest}}}
	b.ada("POST", "/invoices/send", ref, 409, nil) // no accounts chosen
	b.settings(func(s *MoneySettings) {
		s.Services, s.Hours, s.Other, s.Bills, s.SendBills = "1", "2", "3", "4", true
		s.Taxes = []TaxRate{{Name: "HST", Percent: "13", Code: "5"}}
	})
	ref.Invoices[0].Digest = b.drafts("2026-12").Invoices[0].Digest
	send := func(state string) Invoice {
		t.Helper()
		var out InvoiceSent
		b.ada("POST", "/invoices/send", ref, 200, &out)
		if out.Invoices[0].State != state {
			t.Fatalf("%s, want %s: %+v", out.Invoices[0].State, state, out.Invoices[0])
		}
		return out.Invoices[0]
	}
	s.next = 400
	if x := send("failed"); !strings.Contains(x.Message, "The item is not active") {
		t.Fatalf("refused %+v", x)
	}
	s.next = 502
	x := send("failed")
	b.ada("DELETE", "/invoices/"+x.ID, nil, 409, nil)
	x = send("sent")
	if x.Number != "INV-100" || x.Amount != "113.00" || len(s.invoices) != 1 {
		t.Fatalf("sent %+v", x)
	}
	if last := s.calls[len(s.calls)-1]; !strings.Contains(last, `"ItemRef":{"value":"1"}`) || !strings.Contains(last, `"TaxCodeRef":{"value":"5"}`) || !strings.Contains(last, `"GlobalTaxCalculation":"TaxExcluded"`) || !strings.Contains(last, `"DueDate":"2027-01-15"`) {
		t.Fatal(last)
	}
	b.ada("POST", "/invoices/send", ref, 409, nil)
	b.ada("DELETE", "/invoices/"+x.ID, nil, 409, nil)
	// An approved bill goes out once, and payments are read.
	var sup Company
	b.ada("POST", "/companies", CompanyInput{Name: "Maple", Kind: "supplier"}, 200, &sup)
	var bill Bill
	b.ada("POST", "/bills", BillInput{SupplierID: sup.ID, Number: "M-1", Amount: "10", BilledOn: "2026-12-30"}, 200, &bill)
	b.ada("POST", "/bills/"+bill.ID+"/answer", BillAnswer{State: "approved", Reason: "Agreed"}, 200, nil)
	b.exec(`UPDATE business_bills SET decided_at='2026-12-31 12:00Z'`)
	s.open = "0"
	for range 2 {
		b.ada("POST", "/invoices/read", nil, 200, nil)
	}
	bills := 0
	for _, x := range s.calls {
		if strings.HasPrefix(x, "POST /v3/77/bill ") {
			bills++
		}
	}
	var l InvoiceList
	b.ada("GET", "/invoices", nil, 200, &l)
	if x = l.Invoices[0]; bills != 1 || x.Open != "0.00" || x.PaidOn != "2026-12-31" || l.ReadAt == nil {
		t.Fatalf("read %d %+v", bills, x)
	}
	b.ada("PUT", "/invoices/"+x.ID+"/paid", InvoicePaid{PayBy: x.PayBy, Amount: "1", Revision: x.Revision}, 409, nil)
	// It was deleted there: the month can be billed again.
	clear(s.invoices)
	b.ada("POST", "/invoices/read", nil, 200, nil)
	if d = b.drafts("2026-12").Invoices[0]; d.State != "draft" || d.ID != "" {
		t.Fatalf("again %+v", d)
	}
	// The token is renewed, and a sign-in that ended is told.
	n := s.refresh
	b.on("2027-01-02")
	b.ada("POST", "/invoices/read", nil, 200, nil)
	if s.refresh != n+1 {
		t.Fatal("not renewed")
	}
	s.gone = true
	b.on("2027-01-03")
	b.ada("POST", "/invoices/read", nil, 409, nil)
	b.ada("GET", "/invoices", nil, 200, &l)
	if l.State != "signin" {
		t.Fatalf("state %+v", l)
	}
	var off Books
	b.ada("DELETE", "/books", nil, 200, &off)
	if off.State != "off" || off.Settings.Provider != "file" {
		t.Fatalf("off %+v", off)
	}
}

func TestXero(t *testing.T) {
	b, _, _, _, _ := moneyBench(t)
	c := b.harbour()
	s := b.connect("xero")
	var choices BooksChoices
	b.ada("GET", "/books/choices", nil, 200, &choices)
	if len(choices.Income) != 1 || choices.Income[0].Name != "200 Sales" || choices.Taxes[0].ID != "OUTPUT2" || choices.Expenses[0].ID != "400" {
		t.Fatalf("choices %+v", choices)
	}
	b.settings(func(s *MoneySettings) {
		s.Services, s.Hours, s.Other = "200", "200", "200"
		s.Taxes = []TaxRate{{Name: "HST", Percent: "13", Code: "OUTPUT2"}}
	})
	ref := InvoiceSend{"2026-12", []InvoiceRef{{c.ID, b.drafts("2026-12").Invoices[0].Digest}}}
	var out InvoiceSent
	b.ada("POST", "/invoices/send", ref, 200, &out)
	x := out.Invoices[0]
	if x.State != "sent" || x.Number != "X-1" || x.PayBy != "2027-01-15" || !strings.Contains(s.calls[len(s.calls)-1], `"TaxType":"OUTPUT2"`) {
		t.Fatalf("sent %+v %s", x, s.calls[len(s.calls)-1])
	}
	// An answer that was lost: the reference finds what was made.
	b.exec(`UPDATE business_invoices SET state='failed',remote_id=''`)
	b.ada("POST", "/invoices/send", ref, 200, &out)
	if out.Invoices[0].State != "sent" || len(s.invoices) != 1 {
		t.Fatalf("twice %+v", s.invoices)
	}
	for _, i := range s.invoices {
		i["Status"] = "VOIDED"
	}
	b.ada("POST", "/invoices/read", nil, 200, nil)
	var l InvoiceList
	b.ada("GET", "/invoices", nil, 200, &l)
	if l.Invoices[0].State != "void" {
		t.Fatalf("void %+v", l)
	}
}

func TestMargin(t *testing.T) {
	b, ada, ben, told, _ := moneyBench(t)
	c := b.harbour()
	server := platform.ID()
	b.exec(`INSERT INTO business_links(tenant_id,company_id,asset_id) VALUES(1,$1,$2)`, c.ID, server)
	b.m.ServerCosts = func(_ context.Context, month time.Time, currency string) (ServerCosts, error) {
		if currency != "USD" {
			t.Error(currency)
		}
		return ServerCosts{List: []ServerCost{{server, "", 2500, 4000}, {"", "100", 700, 1000}}, Missing: []string{"SEK"}}, nil
	}
	b.m.WorkProjects = func(context.Context) ([]Ref, error) { return []Ref{{"p1", "Move"}, {"p2", "Inside"}}, nil }
	b.m.Effort = func(_ context.Context, from, until string, projects []string) ([]Effort, error) {
		list := []Effort{{adaID, c.ID, "p1", "2026-12-03", 120}}
		if projects == nil {
			list = append(list, Effort{adaID, c.ID, "p2", "2026-12-04", 30})
		}
		return list, nil
	}
	var rates Rates
	b.ada("PUT", "/rates", RatesInput{Rates: []Rate{{Cost: "50", Price: "100"}, {PersonID: ada.ID, Cost: "80"}}}, 200, &rates)
	if len(rates.Rates) != 2 {
		t.Fatalf("rates %+v", rates)
	}
	b.ada("PUT", "/projects/p1", ProjectInput{Billing: "hours"}, 400, nil)
	b.ada("PUT", "/projects/p9", ProjectInput{Billing: "none"}, 404, nil)
	b.ada("PUT", "/projects/p1", ProjectInput{Billing: "hours", CompanyID: c.ID}, 200, nil)
	b.ada("PUT", "/projects/p1", ProjectInput{Billing: "hours", CompanyID: c.ID}, 409, nil)
	var centre Centre
	b.ada("POST", "/centres", CentreInput{Name: "Hosting", Number: "100", PersonID: ada.ID, Shares: []CentreShare{{PersonID: ada.ID, Percent: 60}}}, 200, &centre)
	b.ada("POST", "/centres", CentreInput{Name: "Support", Shares: []CentreShare{{PersonID: ada.ID, Percent: 50}}}, 400, nil)
	// A purchase for the project, over its budget.
	var budget Budget
	b.ada("POST", "/budgets", BudgetInput{Name: "Move", Kind: "project", Of: "p1", Per: "once", Amount: "200", Warn: 80, PersonID: ada.ID}, 200, &budget)
	if budget.Spent != "160.00" || budget.State != "warn" || budget.Percent != 80 {
		t.Fatalf("budget %+v", budget)
	}
	*told = nil
	var o Order
	b.as("ben", "POST", "/orders", OrderInput{Why: "Cables", Lines: []OrderLine{{Name: "Cable", Quantity: 1, Price: "900"}}, ProjectID: "p1"}, 200, &o)
	var list OrderList
	b.ada("GET", "/orders", nil, 200, &list)
	if len(list.Projects) != 1 || len(list.Centres) != 1 || o.State == "asked" && (len(list.Orders[0].OverBudget) != 1 || list.Orders[0].OverBudget[0] != "Move by USD 860.00") {
		t.Fatalf("orders %+v", list)
	}
	b.exec(`UPDATE business_orders SET state='ordered',ordered_on='2026-12-20'`)
	*told = nil
	for range 2 {
		if err := b.m.watchBudgets(platformContext()); err != nil {
			t.Fatal(err)
		}
	}
	if len(*told) != 1 || (*told)[0] != "ada: The budget Move is over" {
		t.Fatalf("told %v", *told)
	}
	var m CompanyMargins
	b.ada("GET", "/margin?month=2026-12", nil, 200, &m)
	x := m.Companies[0]
	// 100 of hosting and 2 hours at 100. Half an hour is within the contract.
	if x.Income != "300.00" || x.Servers != "25.00" || x.Services != "30.00" || x.Other != "900.00" || x.Staff != "200.00" || x.Minutes != 150 || x.Left != "-855.00" || *x.Percent != -285 || m.Unlinked != "7.00" || m.Missing[0] != "SEK" {
		t.Fatalf("margin %+v %d", x, *x.Percent)
	}
	var p ProjectList
	b.ada("GET", "/projects", nil, 200, &p)
	if len(p.Others) != 1 || p.Projects[0].Bills != "200.00" || p.Projects[0].Time != "160.00" || p.Projects[0].Purchases != "900.00" || p.Projects[0].Left != "-860.00" {
		t.Fatalf("projects %+v", p)
	}
	var cs CentreList
	b.ada("GET", "/centres?month=2026-12", nil, 200, &cs)
	// 23 working days of 8 hours at 80, of which 60 percent; servers name 100.
	if len(cs.Centres) != 2 || cs.Centres[0].Staff != "8832.00" || cs.Centres[0].Other != "7.00" || cs.Centres[0].People != 1 || cs.Centres[1].ID != "" || cs.Centres[1].Other != "925.00" {
		t.Fatalf("centres %+v", cs.Centres)
	}
	_ = ben
	for _, bad := range []BudgetInput{{Name: "A", Kind: "servers", Per: "once", Amount: "1", Warn: 80}, {Name: "A", Kind: "centre", Per: "month", Amount: "1", Warn: 80}, {Name: "A", Kind: "purchases", Per: "week", Amount: "1", Warn: 80}, {Name: "A", Kind: "purchases", Per: "month", Warn: 80}} {
		b.ada("POST", "/budgets", bad, 400, nil)
	}
	b.on("2026-12-15")
	for _, x := range []struct {
		in                     BudgetInput
		spent, expected, state string
	}{{BudgetInput{Name: "Servers", Kind: "servers", Per: "quarter", Amount: "100", Warn: 90, Ahead: true}, "96.00", "114.00", "ahead"}, {BudgetInput{Name: "Hosting", Kind: "centre", Of: centre.ID, Per: "month", Amount: "99999", Warn: 90}, "4231.00", "8744.06", "within"}} {
		var got Budget
		b.ada("POST", "/budgets", x.in, 200, &got)
		if got.Spent != x.spent || got.Expected != x.expected || got.State != x.state {
			t.Errorf("%s: %+v", x.in.Name, got)
		}
	}
	b.ada("DELETE", "/centres/"+centre.ID, nil, 200, nil)
	b.ada("DELETE", "/budgets/"+budget.ID, nil, 200, nil)
	var bs BudgetList
	b.ada("GET", "/budgets", nil, 200, &bs)
	if len(bs.Budgets) != 2 {
		t.Fatalf("budgets %+v", bs)
	}
}
