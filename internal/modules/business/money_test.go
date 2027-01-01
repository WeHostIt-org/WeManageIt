package business

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform/tenant"
)

func TestAmounts(t *testing.T) {
	for in, want := range map[string]string{"1250": "1250.00", " 0.5 ": "0.50", "999999999.99": "999999999.99", "": "0.00", "1.": "", "1,5": "", "-1": "", ".5": "", "1.005": "", "1e3": "", "1000000000": ""} {
		s := in
		if _, err := amount("It", &s); (err != nil) != (want == "") || err == nil && s != want {
			t.Errorf("%q is %q, %v", in, s, err)
		}
	}
	if money("CAD", 123456789) != "CAD 1,234,567.89" || money("CAD", -5) != "CAD -0.05" || money("CAD", 99900) != "CAD 999.00" {
		t.Error(money("CAD", 123456789), money("CAD", -5))
	}
	// The most a quote can come to stays exact.
	most := SoldLine{Billed: "month", Quantity: "999999.99", Price: "999999999.99", Cost: "0.00"}
	if s := sumUp([]SoldLine{most}, "12.50"); s.Month != "874999991240625.00" && s.Month != cents(times(cash(most.Price), cash(most.Quantity))-off(times(cash(most.Price), cash(most.Quantity)), 1250)) {
		t.Error(s.Month)
	}
	s := sumUp([]SoldLine{{Billed: "month", Quantity: "3.00", Price: "49.99", Cost: "20.00"}, {Billed: "once", Quantity: "1.50", Price: "100.33"}, {Billed: "hour", Quantity: "9.00", Price: "150.00"}, {Billed: "year", Quantity: "1.00", Price: "12.00", Cost: "6.00"}}, "10.00")
	if s.Month != "134.97" || s.Once != "135.45" || s.Year != "10.80" || s.MonthCost != "60.00" || s.Margin != "55.47" {
		t.Errorf("sums %+v", s)
	}
	for from, want := range map[string]string{"2027-01-31": "2027-02-27", "2028-01-31": "2028-02-28", "2027-02-15": "2027-03-14"} {
		if got := dayAfter(from, 1, -1); got != want {
			t.Errorf("a month from %s ends on %s", from, got)
		}
	}
}

// stranger opens a page without an account; form sends it.
func (b *bench) stranger(path string, form url.Values, status int) string {
	b.t.Helper()
	mux := http.NewServeMux()
	b.m.RegisterPublic(mux)
	r := httptest.NewRequest("GET", path, nil)
	if form != nil {
		r = httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != status {
		b.t.Fatalf("%s: %d, want %d: %s", path, w.Code, status, w.Body)
	}
	return w.Body.String()
}

func pathOf(b *bench, link string) string {
	b.t.Helper()
	u, err := url.Parse(link)
	if err != nil || !strings.HasPrefix(u.Path, "/public/") {
		b.t.Fatalf("link %q", link)
	}
	return u.Path
}

type sentMail struct{ to, subject, body, name string }

func moneyBench(t *testing.T) (b *bench, ada, ben Person, told *[]string, mails *[]sentMail) {
	b, ada, ben, told = staffBench(t)
	mails = &[]sentMail{}
	b.m.Can = func(_ context.Context, account, right string) bool { return account == adaID || b.rights[right] }
	b.m.HasMail = func(context.Context) bool { return true }
	b.m.Mail = func(_ context.Context, to, subject, body, name string, _ []byte) error {
		*mails = append(*mails, sentMail{to, subject, body, name})
		return nil
	}
	return
}

func TestQuotes(t *testing.T) {
	b, _, _, told, mails := moneyBench(t)
	var c Company
	b.ada("POST", "/companies", CompanyInput{Name: "Tallpine Outfitters", Kind: "prospect", Billing: &Billing{TaxNumbers: []TaxNumber{}, Terms: 30, OrderNumber: true}}, 200, &c)
	var k Contact
	b.ada("POST", "/companies/"+c.ID+"/contacts", ContactInput{Name: "Riley Stone", Email: "riley@tallpine.example"}, 200, &k)
	var d Deal
	b.ada("POST", "/deals", DealInput{CompanyID: c.ID, Name: "Hosting", Value: "500"}, 200, &d)
	var hosting, setup Service
	b.ada("POST", "/services", ServiceInput{Name: "Managed Server", Billed: "month", Price: "149", Cost: "60", Servers: true}, 200, &hosting)
	b.ada("POST", "/services", ServiceInput{Name: "managed server", Billed: "month"}, 409, nil)
	b.ada("POST", "/services", ServiceInput{Name: "Setup", Billed: "once", Price: "400", Cost: "150"}, 200, &setup)

	b.rights[ContractsRead] = true
	var l ServiceList
	b.as("ben", "GET", "/services", nil, 200, &l)
	if len(l.Services) != 2 || l.Services[0].Cost != "" || l.Costs {
		t.Fatalf("Ben sees costs: %+v", l)
	}
	b.as("ben", "POST", "/quotes", QuoteInput{}, 403, nil)
	b.rights[ContractsManage] = true

	line := func(s Service, n string) SoldLine {
		return SoldLine{ServiceID: s.ID, Name: s.Name, Billed: s.Billed, Quantity: n, Price: s.Price, Cost: s.Cost, Servers: s.Servers}
	}
	in := QuoteInput{CompanyID: c.ID, ContactID: k.ID, DealID: d.ID, Name: "Managed Hosting", Intro: "Hosting for Zażółć gęślą.", Lines: []SoldLine{line(hosting, "4"), line(setup, "1")}, Discount: "15", StartsOn: "2027-02-01", Months: 12, Hours: 6}
	var q QuotePage
	b.as("ben", "POST", "/quotes", in, 200, &q)
	if q.State != "draft" || q.Number != "" || !q.Over || q.Sums.Month != "506.60" || q.Sums.MonthCost != "240.00" || q.Paper.ValidUntil != "2027-01-30" {
		t.Fatalf("draft %+v", q)
	}
	path := "/quotes/" + q.ID
	b.as("ben", "POST", path+"/send", QuoteSend{}, 409, nil) // the discount
	b.as("ben", "POST", path+"/ask", nil, 200, &q)
	if q.State != "asked" || q.Approver != "Ada Park" || q.CanAnswer || (*told)[len(*told)-1] != "ada: Approve a discount of 15% for Tallpine Outfitters" {
		t.Fatalf("asked %+v %v", q, *told)
	}
	b.as("ben", "POST", path+"/answer", AnswerInput{Approve: true}, 403, nil)
	b.ada("POST", path+"/answer", AnswerInput{}, 400, nil)
	b.ada("POST", path+"/answer", AnswerInput{Approve: true}, 200, nil)
	// A change takes the approval away.
	in.Revision = q.Revision
	b.as("ben", "PUT", path, in, 200, &q)
	b.as("ben", "POST", path+"/send", QuoteSend{}, 409, nil)
	in.Discount, in.Revision = "10", q.Revision
	b.as("ben", "PUT", path, in, 200, &q)

	b.as("ben", "POST", path+"/send", QuoteSend{Email: "riley@tallpine.example"}, 400, nil) // nobody sends it
	var s SalesSettings
	b.ada("GET", "/quotes/settings", nil, 200, &s)
	s.Sender, s.Series = "Cedar Loop Hosting", Series{"Q-", 1042}
	var policy Policy
	b.ada("POST", "/policies", PolicyInput{Title: "Managed Hosting Agreement", Body: "We host it."}, 200, &policy)
	s.TermsID = policy.ID
	b.ada("PUT", "/quotes/settings", s, 200, &s)
	b.ada("PUT", "/quotes/settings", s, 200, &s)
	s.Series.Next = 1041
	b.ada("PUT", "/quotes/settings", s, 400, nil)

	var sent QuoteSent
	b.as("ben", "POST", path+"/send", QuoteSend{Email: "riley@tallpine.example", Message: "As we spoke."}, 200, &sent)
	if len(*mails) != 1 || !sent.Mailed || !strings.Contains((*mails)[0].body, sent.URL) || (*mails)[0].name != "Quote Q-1042.pdf" {
		t.Fatalf("mails %+v", *mails)
	}
	b.as("ben", "GET", path, nil, 200, &q)
	if q.State != "sent" || q.Number != "Q-1042" || len(q.Digest) != 64 {
		t.Fatalf("sent %+v", q)
	}
	in.Revision = q.Revision
	b.as("ben", "PUT", path, in, 409, nil)
	b.as("ben", "DELETE", path, nil, 409, nil)

	// What was sent stays, whatever changes after it.
	hosting.Price = "999"
	b.ada("PUT", "/services/"+hosting.ID, hosting.ServiceInput, 200, nil)
	b.ada("POST", "/policies", PolicyInput{Title: "Other", Body: "x"}, 200, nil)
	link := pathOf(b, sent.URL)
	page := b.stranger(link, nil, 200)
	for _, want := range []string{"Quote Q-1042", "Cedar Loop Hosting", "Riley Stone", "149.00", "USD 536.40", "Managed Hosting Agreement, Version 1", "We host it.", "January 30, 2027", "12 months from February 1, 2027"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	for _, secret := range []string{"240.00", "150.00", "Margin"} {
		if strings.Contains(page, secret) {
			t.Errorf("the customer sees %q", secret)
		}
	}
	if pdf := b.stranger(link+"/pdf", nil, 200); !strings.HasPrefix(pdf, "%PDF") {
		t.Fatal("no PDF")
	} else if dir := os.Getenv("WMI_SHOTS"); dir != "" {
		_ = os.WriteFile(dir+"/quote.pdf", []byte(pdf), 0o600)
	}
	b.stranger("/public/quote/"+strings.Repeat("a", 43), nil, 404)
	b.stranger(link, url.Values{"what": {"ask"}, "name": {"Riley Stone"}, "body": {"Is <b>backup</b> included?"}}, 200)
	if strings.Contains(b.stranger(link, nil, 200), "<b>backup</b>") {
		t.Fatal("a question is written as HTML")
	}
	b.as("ben", "GET", path, nil, 200, &q)
	if !q.Asking || len(q.Talk) != 1 || (*told)[len(*told)-1] != "ben: Riley Stone asks about Q-1042" {
		t.Fatalf("asked %+v %v", q.Talk, *told)
	}
	now := b.m.now().Add(time.Minute)
	b.m.now = func() time.Time { return now }
	b.as("ben", "POST", path+"/reply", TalkInput{"Yes."}, 200, &q)
	if q.Asking || len(q.Talk) != 2 || q.Talk[1].Name != "Ben Ode" {
		t.Fatalf("answered %+v", q.Talk)
	}
	yes := url.Values{"what": {"accept"}, "name": {"Riley Stone"}, "digest": {q.Digest}, "order": {"4711"}}
	b.stranger(link, yes, 400) // the tick
	yes.Set("may", "yes")
	yes.Set("order", "")
	b.stranger(link, yes, 400) // they need an order number
	yes.Set("order", "4711")
	yes.Set("digest", "x")
	b.stranger(link, yes, 409)
	yes.Set("digest", q.Digest)
	if !strings.Contains(b.stranger(link, yes, 200), "You accepted this quote") {
		t.Fatal("not accepted")
	}
	b.stranger(link, yes, 409)
	b.as("ben", "GET", path, nil, 200, &q)
	if q.State != "accepted" || q.AnsweredBy != "Riley Stone" || q.OrderNumber != "4711" || q.ContractID == "" || q.AnsweredFrom == "" {
		t.Fatalf("accepted %+v", q)
	}
	var con ContractPage
	b.ada("GET", "/contracts/"+q.ContractID, nil, 200, &con)
	if con.EndsOn != "2028-01-31" || con.Monthly != "536.40" || con.State != "starting" || con.Hours != 6 || len(con.Files) != 1 || con.Quote != "Q-1042" || con.Paid != "4.00" {
		t.Fatalf("contract %+v", con)
	}
	if !strings.HasPrefix(b.ada("GET", "/files/"+con.Files[0].ID, nil, 200, nil), "%PDF") {
		t.Fatal("the quote is not with the contract")
	}
	b.ada("DELETE", "/contracts/"+con.ID, nil, 409, nil)
	b.ada("DELETE", "/companies/"+c.ID, nil, 409, nil)
	b.ada("GET", "/companies/"+c.ID, nil, 200, &c)
	var deals DealList
	b.ada("GET", "/deals", nil, 200, &deals)
	if c.Kind != "customer" || deals.Deals[0].Stage != "agreed" {
		t.Fatalf("company %s, deal %s", c.Kind, deals.Deals[0].Stage)
	}

	// A renewal ends the contract before it, and keeps what was promised.
	up := con.ContractInput
	up.Uptime, up.ReplyUrgent = "99.9", "1 hour"
	b.ada("PUT", "/contracts/"+con.ID, up, 200, &con)
	next := QuoteInput{CompanyID: c.ID, RenewsID: con.ID, Name: "Renewal", Lines: []SoldLine{line(hosting, "5")}, StartsOn: "2028-01-01", Months: 12}
	b.ada("POST", "/quotes", next, 200, &q)
	b.ada("POST", "/quotes/"+q.ID+"/send", QuoteSend{}, 200, &sent)
	old := pathOf(b, sent.URL)
	var fix QuotePage
	b.ada("POST", "/quotes/"+q.ID+"/copy", QuoteCopy{Correct: true}, 200, &fix)
	b.ada("POST", "/quotes/"+fix.ID+"/send", QuoteSend{}, 200, &sent)
	if !strings.Contains(b.stranger(old, nil, 200), "newer quote took the place") {
		t.Fatal("the first one can still be answered")
	}
	b.ada("POST", "/quotes/"+q.ID+"/close", QuoteClose{State: "accepted", Name: "Riley", Note: "Phone"}, 409, nil)
	b.ada("POST", "/quotes/"+fix.ID+"/close", QuoteClose{State: "accepted", Name: "Riley"}, 400, nil)
	b.ada("POST", "/quotes/"+fix.ID+"/close", QuoteClose{State: "accepted", Name: "Riley Stone", Note: "By phone"}, 200, &fix)
	if fix.Number != "Q-1044" || fix.ContractID == "" {
		t.Fatalf("closed %+v", fix)
	}
	var renewed ContractPage
	b.ada("GET", "/contracts/"+fix.ContractID, nil, 200, &renewed)
	b.ada("GET", "/contracts/"+con.ID, nil, 200, &con)
	if con.EndsOn != "2027-12-31" || con.Next != renewed.ID || renewed.Uptime != "99.9" || renewed.RenewsID != con.ID {
		t.Fatalf("renewed %+v from %+v", renewed, con)
	}

	// Quotes run out.
	b.ada("POST", "/quotes/"+q.ID+"/copy", QuoteCopy{}, 200, &q)
	b.ada("POST", "/quotes/"+q.ID+"/send", QuoteSend{}, 200, &sent)
	b.on("2027-02-01")
	if !strings.Contains(b.stranger(pathOf(b, sent.URL), nil, 200), "Ask Cedar Loop Hosting for a new one") {
		t.Fatal("it did not run out")
	}
	b.stranger(pathOf(b, sent.URL), url.Values{"what": {"decline"}, "name": {"Riley"}}, 409)
	b.ada("POST", "/quotes/"+q.ID+"/close", QuoteClose{State: "withdrawn"}, 200, nil)
	b.stranger(pathOf(b, sent.URL), nil, 404)
}

func TestContracts(t *testing.T) {
	b, ada, _, told, _ := moneyBench(t)
	var c Company
	b.ada("POST", "/companies", CompanyInput{Name: "Harbour Dental", OwnerID: ada.ID}, 200, &c)
	b.m.Worked = func(_ context.Context, ids []string, from, _ string) (map[string]int, error) {
		if from != "2026-12-01" {
			t.Errorf("from %s", from)
		}
		return map[string]int{ids[0]: 450}, nil
	}
	in := ContractInput{CompanyID: c.ID, Name: "Hosting", StartsOn: "2026-02-15", EndsOn: "2027-02-14", Hours: 6, Lines: []SoldLine{{Name: "Domain", Billed: "year", Quantity: "1", Price: "120"}}}
	var x ContractPage
	b.ada("POST", "/contracts", in, 200, &x)
	if x.State != "renewal" || x.Monthly != "10.00" || x.UsedMinutes == nil || *x.UsedMinutes != 450 {
		t.Fatalf("contract %+v", x)
	}
	for _, change := range []func(*ContractInput){func(c *ContractInput) { c.EndsOn = "2026-01-01" }, func(c *ContractInput) { c.Uptime = "101" }, func(c *ContractInput) { c.Covered = []string{adaID} }, func(c *ContractInput) { c.Discount = "101" }, func(c *ContractInput) { c.Lines[0].Billed = "week" }} {
		bad := x.ContractInput
		bad.Lines = append([]SoldLine{}, x.Lines...)
		change(&bad)
		b.ada("PUT", "/contracts/"+x.ID, bad, 400, nil)
	}
	ctx := tenant.AsPlatform(context.Background())
	for range 2 {
		if err := b.m.remindRenewals(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(*told) != 1 || (*told)[0] != "ada: The contract of Harbour Dental ends on February 14, 2027" {
		t.Fatalf("told %v", *told)
	}
	b.ada("POST", "/contracts/"+x.ID+"/files", FileInput{Name: "signed.exe", File: []byte("x")}, 400, nil)
	var f Files
	b.ada("POST", "/contracts/"+x.ID+"/files", FileInput{Name: "signed.txt", File: []byte("Signed")}, 200, &f)
	b.as("ben", "GET", "/files/"+f.Files[0].ID, nil, 404, nil)
	b.rights[ContractsRead] = true
	if b.as("ben", "GET", "/files/"+f.Files[0].ID, nil, 200, nil) != "Signed" {
		t.Fatal("the file")
	}
	b.as("ben", "DELETE", "/files/"+f.Files[0].ID, nil, 404, nil)
	var sealed []byte
	if err := b.db.QueryRow(ctx, `SELECT body FROM business_files`).Scan(&sealed); err != nil || bytes.Contains(sealed, []byte("Signed")) {
		t.Fatalf("the file is not sealed: %v", err)
	}
	b.ada("DELETE", "/files/"+f.Files[0].ID, nil, 200, nil)
	b.ada("DELETE", "/contracts/"+x.ID, nil, 200, nil)
	b.ada("DELETE", "/companies/"+c.ID, nil, 200, nil)
}

func TestPurchasing(t *testing.T) {
	b, _, _, told, mails := moneyBench(t)
	b.as("ben", "GET", "/suppliers", nil, 403, nil)
	var maple, north Company
	b.ada("POST", "/companies", CompanyInput{Name: "Maple IT Supply", Kind: "supplier"}, 200, &maple)
	b.ada("POST", "/companies", CompanyInput{Name: "Northgate Hardware", Kind: "supplier"}, 200, &north)
	var disk StockPartPage
	b.ada("POST", "/parts", StockPartInput{Name: "NVMe Disk 3.84 TB", Place: "Rack Room", Keep: 4, Count: 1, Price: "400"}, 200, &disk)
	b.ada("POST", "/parts", StockPartInput{Name: "nvme disk 3.84 tb", Place: "rack room"}, 409, nil)

	// A small purchase needs nobody; a large one the manager.
	var small, big Order
	b.as("ben", "POST", "/orders", OrderInput{Why: "Cables", Lines: []OrderLine{{Name: "Patch Cable", Quantity: 10, Price: "4.5"}}}, 200, &small)
	in := OrderInput{Why: "Two disks failed", SupplierID: maple.ID, Lines: []OrderLine{{PartID: disk.ID, Name: disk.Name, Quantity: 4, Price: "412"}}}
	b.as("ben", "POST", "/orders", in, 200, &big)
	if small.State != "approved" || small.Total != "45.00" || big.State != "asked" || big.Approver != "Ada Park" || big.Number != "" || (*told)[0] != "ada: Ben Ode wants to buy for USD 1,648.00" {
		t.Fatalf("%+v %+v %v", small, big, *told)
	}
	b.as("ben", "POST", "/orders/"+big.ID+"/answer", AnswerInput{Approve: true}, 403, nil)
	b.ada("POST", "/orders/"+big.ID+"/place", PlaceInput{}, 409, nil)
	b.ada("POST", "/orders/"+big.ID+"/answer", AnswerInput{Approve: true}, 200, &big)
	// Changing it to more asks again, to less does not.
	in.Revision, in.Lines[0].Quantity = big.Revision, 3
	b.as("ben", "PUT", "/orders/"+big.ID, in, 200, &big)
	if big.State != "approved" || big.DecidedBy != "ada" {
		t.Fatalf("less %+v", big)
	}
	in.Revision, in.Lines[0].Quantity = big.Revision, 5
	b.as("ben", "PUT", "/orders/"+big.ID, in, 200, &big)
	if big.State != "asked" || big.DecidedBy != "" {
		t.Fatalf("more %+v", big)
	}
	b.ada("POST", "/orders/"+big.ID+"/answer", AnswerInput{Approve: true}, 200, nil)
	b.as("ben", "POST", "/orders/"+big.ID+"/place", PlaceInput{}, 403, nil)
	b.ada("POST", "/orders/"+big.ID+"/place", PlaceInput{ExpectedOn: "2027-01-10"}, 200, &big)
	if big.Number != "PO-1" || big.State != "ordered" {
		t.Fatalf("ordered %+v", big)
	}
	if !strings.HasPrefix(b.ada("GET", "/orders/"+big.ID+"/pdf", nil, 200, nil), "%PDF") {
		t.Fatal("no PDF")
	}
	b.ada("GET", "/orders/"+small.ID+"/pdf", nil, 404, nil)
	b.ada("POST", "/orders/"+big.ID+"/receive", ReceiveInput{[]int{6}}, 400, nil)
	b.ada("POST", "/orders/"+big.ID+"/receive", ReceiveInput{[]int{2}}, 200, &big)
	if big.State != "ordered" {
		t.Fatalf("received some %+v", big)
	}
	b.ada("POST", "/orders/"+big.ID+"/cancel", nil, 409, nil)

	// Bills are checked against the order.
	bill := BillInput{SupplierID: maple.ID, OrderID: big.ID, Number: "MIT-88", Amount: "2060", Tax: "267.80", BilledOn: "2026-12-30", File: &FileInput{Name: "bill.pdf", File: []byte("%PDF")}}
	var early, copied, more, none Bill
	b.ada("POST", "/bills", bill, 200, &early)
	if early.Check != "early" || early.PayBy != "2027-01-29" || len(early.Files) != 1 {
		t.Fatalf("bill %+v", early)
	}
	b.ada("POST", "/orders/"+big.ID+"/receive", ReceiveInput{[]int{3}}, 200, &big)
	var bills BillList
	b.ada("GET", "/bills", nil, 200, &bills)
	if big.State != "received" || bills.Bills[0].Check != "match" {
		t.Fatalf("matched %+v", bills)
	}
	b.on("2027-01-02")
	bill.Number, bill.File = "mit 88", nil
	b.ada("POST", "/bills", bill, 200, &copied)
	b.ada("POST", "/bills/"+copied.ID+"/answer", BillAnswer{State: "approved", Reason: "x"}, 409, nil)
	b.ada("POST", "/bills/"+copied.ID+"/answer", BillAnswer{State: "aside"}, 200, nil)
	b.ada("POST", "/bills/"+early.ID+"/answer", BillAnswer{State: "approved"}, 200, nil)
	b.ada("POST", "/bills/"+early.ID+"/answer", BillAnswer{State: "rejected", Reason: "x"}, 409, nil)
	bill.Number, bill.Amount = "MIT-90", "50"
	b.ada("POST", "/bills", bill, 200, &more)
	if copied.Check != "copy" || copied.CopyOf != "2026-12-30" || more.Check != "more" || more.More != "50.00" {
		t.Fatalf("%+v %+v", copied, more)
	}
	b.ada("POST", "/bills/"+more.ID+"/answer", BillAnswer{State: "approved"}, 400, nil)
	bill.Number, bill.OrderID = "MIT-91", ""
	b.ada("POST", "/bills", bill, 200, &none)
	bill.OrderID = small.ID
	b.ada("POST", "/bills", bill, 400, nil)
	if none.Check != "none" {
		t.Fatalf("%+v", none)
	}

	// Stock.
	b.ada("GET", "/parts/"+disk.ID, nil, 200, &disk)
	if disk.Count != 6 || disk.Price != "412.00" || len(disk.Log) != 3 || disk.Low {
		t.Fatalf("disk %+v", disk)
	}
	b.ada("POST", "/parts/"+disk.ID+"/use", UseInput{Count: 7, Note: "x"}, 409, nil)
	b.ada("POST", "/parts/"+disk.ID+"/use", UseInput{Count: 1}, 400, nil)
	b.ada("POST", "/parts/"+disk.ID+"/use", UseInput{Count: 3, CompanyID: maple.ID}, 200, &disk)
	b.ada("POST", "/parts/count", CountInput{Counts: []PartCount{{disk.ID, 6, 2}}}, 409, nil)
	b.ada("POST", "/parts/count", CountInput{Counts: []PartCount{{disk.ID, 3, 2}}}, 200, nil)
	var parts StockParts
	b.ada("GET", "/parts", nil, 200, &parts)
	if parts.Low != 1 || parts.Value != "824.00" || parts.Parts[0].OrderID != "" {
		t.Fatalf("stock %+v", parts)
	}

	// Several suppliers' prices.
	ask := PriceAsk{Lines: []PriceLine{{disk.ID, disk.Name, 6}, {"", "Drive Caddy", 6}}, AnswerBy: "2027-01-08", Suppliers: []string{maple.ID, north.ID}, Emails: map[string]string{maple.ID: "sales@maple.example"}}
	var asked PriceAsked
	b.ada("POST", "/price-requests", ask, 200, &asked)
	if asked.Request.Number != "PR-1" || len(asked.Links) != 2 || len(*mails) != 1 {
		t.Fatalf("asked %+v", asked)
	}
	link := map[string]string{}
	for _, l := range asked.Links {
		link[l.SupplierID] = pathOf(b, l.URL)
	}
	page := b.stranger(link[maple.ID], nil, 200)
	if !strings.Contains(page, "Drive Caddy") || strings.Contains(page, "Northgate") {
		t.Fatal("a supplier sees who else was asked")
	}
	b.stranger(link[maple.ID], url.Values{"price": {"398", "x"}}, 400)
	b.stranger(link[maple.ID], url.Values{"price": {"398", "21"}, "days": {"9"}, "valid": {"2027-01-10"}}, 200)
	id := asked.Request.ID
	var pr PriceRequest
	b.ada("POST", "/price-requests/"+id+"/order", PriceChoice{north.ID}, 400, nil)
	b.ada("POST", "/price-requests/"+id+"/prices", PriceInput{SupplierID: north.ID, Prices: []string{"412", "18"}}, 200, &pr)
	if pr.Answers[0].Total != "2514.00" || !pr.Answers[0].Lowest || pr.Answers[1].Lowest || pr.Answers[1].AnsweredBy != "ada" {
		t.Fatalf("prices %+v", pr)
	}
	var made Order
	b.ada("POST", "/price-requests/"+id+"/order", PriceChoice{maple.ID}, 200, &made)
	if made.Total != "2514.00" || made.SupplierID != maple.ID || made.Lines[0].PartID != disk.ID {
		t.Fatalf("made %+v", made)
	}
	b.stranger(link[maple.ID], nil, 410)
	var sup SupplierList
	b.ada("GET", "/suppliers", nil, 200, &sup)
	if len(sup.Suppliers) != 2 || sup.Suppliers[0].Ordered != "2060.00" || sup.Suppliers[0].Orders != 1 {
		t.Fatalf("suppliers %+v", sup)
	}
	var mine OrderList
	b.as("ben", "GET", "/orders", nil, 200, &mine)
	if len(mine.Orders) != 2 || len(mine.Suppliers) != 2 || mine.Approver != "Ada Park" {
		t.Fatalf("Ben's purchases %+v", mine)
	}
}

func TestExpenses(t *testing.T) {
	b, _, ben, told, _ := moneyBench(t)
	in := ExpenseInput{Category: "Meals", About: "Lunch with Tallpine", Amount: "128.40", SpentOn: "2026-12-30", People: 2}
	b.as("ben", "POST", "/expenses", in, 400, nil) // a receipt
	in.Receipt = &FileInput{Name: "receipt.png", File: []byte("png")}
	var e Expense
	b.as("ben", "POST", "/expenses", in, 200, &e)
	if e.Over != "8.40" || e.State != "asked" || len(e.Files) != 1 || !e.Mine || (*told)[0] != "ada: Ben Ode claims USD 128.40" {
		t.Fatalf("claim %+v %v", e, *told)
	}
	for _, change := range []func(*ExpenseInput){func(x *ExpenseInput) { x.Category = "Yachts" }, func(x *ExpenseInput) { x.SpentOn = "2027-02-01" }, func(x *ExpenseInput) { x.Amount = "0" }} {
		bad := in
		change(&bad)
		b.as("ben", "POST", "/expenses", bad, 400, nil)
	}
	b.as("ben", "POST", "/expenses/"+e.ID+"/answer", AnswerInput{Approve: true}, 403, nil)
	b.ada("GET", "/files/"+e.Files[0].ID, nil, 200, nil)
	b.ada("DELETE", "/files/"+e.Files[0].ID, nil, 409, nil)
	b.ada("POST", "/expenses/"+e.ID+"/answer", AnswerInput{Note: "Which guests?"}, 200, nil)
	in.Receipt, in.About, in.Revision = nil, "Lunch with Riley Stone", e.Revision
	b.as("ben", "PUT", "/expenses/"+e.ID, in, 409, nil) // it was answered since
	in.Revision++
	b.as("ben", "PUT", "/expenses/"+e.ID, in, 200, &e)
	b.ada("POST", "/expenses/paid", ExpensesPaid{IDs: []string{e.ID}}, 409, nil)
	b.ada("POST", "/expenses/"+e.ID+"/answer", AnswerInput{Approve: true}, 200, nil)
	b.as("ben", "DELETE", "/expenses/"+e.ID, nil, 409, nil)
	b.as("ben", "GET", "/expenses.csv", nil, 403, nil)
	if csv := b.ada("GET", "/expenses.csv", nil, 200, nil); !regexp.MustCompile(`Ben Ode,2026-12-30,Meals,Lunch with Riley Stone,,128\.40,USD,ada`).MatchString(csv) {
		t.Fatal(csv)
	}
	b.ada("POST", "/expenses/paid", ExpensesPaid{IDs: []string{e.ID}}, 200, nil)
	var l ExpenseList
	b.as("ben", "GET", "/expenses", nil, 200, &l)
	if len(l.Expenses) != 1 || l.Expenses[0].PaidOn != "2026-12-31" || l.Approver != "Ada Park" || !l.Claims {
		t.Fatalf("list %+v", l)
	}
	// Ada reports to nobody and nobody else can answer.
	var own Expense
	b.ada("POST", "/expenses", ExpenseInput{Category: "Travel", About: "Taxi", Amount: "20", SpentOn: "2026-12-31"}, 200, &own)
	if own.State != "approved" || own.Answer == "" {
		t.Fatalf("Ada's %+v", own)
	}
	b.as("ben", "GET", "/files/"+adaID, nil, 404, nil)
	b.ada("DELETE", "/people/"+ben.ID, nil, 200, nil)
	b.ada("GET", "/expenses", nil, 200, &l)
	if len(l.Expenses) != 2 || l.Expenses[1].Person != "Ben Ode" {
		t.Fatalf("after Ben %+v", l)
	}
}
