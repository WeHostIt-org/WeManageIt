package business

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/netguard"
)

// QuickBooks Online and Xero. Their addresses are fixed here: nobody gives
// one, so a connection cannot be pointed anywhere else. Tests replace them.

var booksLabels = map[string]string{"quickbooks": "QuickBooks Online", "xero": "Xero"}

type booksPlaces struct{ signIn, token, revoke, api, orgs string }

var usualPlaces = map[string]booksPlaces{
	"quickbooks": {"https://appcenter.intuit.com/connect/oauth2", "https://oauth.platform.intuit.com/oauth2/v1/tokens/bearer", "https://developer.api.intuit.com/v2/oauth2/tokens/revoke", "https://quickbooks.api.intuit.com/v3/company/", ""},
	"xero":       {"https://login.xero.com/identity/connect/authorize", "https://identity.xero.com/connect/token", "https://identity.xero.com/connect/revocation", "https://api.xero.com/api.xro/2.0/", "https://api.xero.com/connections"},
}

type booksToken struct {
	access, refresh string
	expires         *time.Time
}

type booksOrg struct{ id, name, country string }

// booksParty is a customer or supplier there.
type booksParty struct{ remote, name, email string }

// booksLine is a line with where it belongs there.
type booksLine struct {
	name, quantity, price, amount, account string
}

// booksPaper is an invoice or a bill to be made there. key makes sure that
// trying again does not make it twice.
type booksPaper struct {
	key, reference, number, billedOn, payBy, tax, currency string
	taxed                                                  bool
	party                                                  booksParty
	lines                                                  []booksLine
}

// booksInvoice is an invoice as it is there now.
type booksInvoice struct {
	id, party, number, url, billedOn, payBy, paidOn string
	amount, open                                    int64
	void                                            bool
}

type bookkeeper interface {
	signIn(client, redirect, state, challenge string) string
	exchange(ctx context.Context, client, secret, redirect, code, verifier string) (booksToken, error)
	renew(ctx context.Context, client, secret, refresh string) (booksToken, error)
	revoke(ctx context.Context, client, secret, refresh string) error
	org(ctx context.Context, t booksToken, realm string) (booksOrg, error)
	choices(ctx context.Context, s booksSession) (BooksChoices, error)
	// invoice makes a draft, and bill a bill. party in the answer is the
	// customer's or supplier's ID there.
	invoice(ctx context.Context, s booksSession, p booksPaper) (booksInvoice, error)
	bill(ctx context.Context, s booksSession, p booksPaper) (booksInvoice, error)
	// read finds invoices by their IDs. One that is not in the answer is
	// not there any more.
	read(ctx context.Context, s booksSession, ids []string) ([]booksInvoice, error)
}

func (m *Module) bookkeeper(provider string) bookkeeper {
	p := usualPlaces[provider]
	if x, ok := m.booksPlaces[provider]; ok {
		p = x
	}
	c := booksCaller{m, provider, p}
	if provider == "xero" {
		return xero{c}
	}
	return quickbooks{c}
}

var errBooksSignIn = errors.New("the sign-in is no longer valid")

// booksError is what an accounting system answered. sure says that nothing
// was made there; without it, only trying again tells.
type booksError struct {
	provider, message string
	sure              bool
}

func (e *booksError) Error() string { return booksLabels[e.provider] + " " + e.message }

type booksCaller struct {
	m        *Module
	provider string
	at       booksPlaces
}

// booksClient refuses private addresses and redirects: neither is needed,
// and a redirect would carry the token away.
var booksClient = &http.Client{
	Timeout:       60 * time.Second,
	Transport:     &http.Transport{DialContext: netguard.GuardedDialer(false, 10*time.Second).DialContext, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 50 * time.Second, MaxIdleConnsPerHost: 2},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

const mostBooksAnswer = 16 << 20

func (c booksCaller) send(req *http.Request, to any) error {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "WeManageIt")
	client := c.m.BooksClient
	if client == nil {
		client = booksClient
	}
	res, err := client.Do(req)
	if err != nil {
		// The address says which company it is; the cause does not.
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return &booksError{c.provider, "could not be reached: " + clip(err.Error(), 200), false}
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, mostBooksAnswer+1))
	if err != nil || len(raw) > mostBooksAnswer {
		return &booksError{c.provider, "stopped answering", false}
	}
	switch {
	case res.StatusCode == 401:
		return errBooksSignIn
	case res.StatusCode == 429:
		return &booksError{c.provider, "is asked too much at the moment. Try again in a few minutes", true}
	case res.StatusCode >= 500:
		return &booksError{c.provider, "does not work at the moment (" + strconv.Itoa(res.StatusCode) + "). Try again later", false}
	case res.StatusCode >= 300:
		return &booksError{c.provider, "answered: " + problemIn(raw, res.StatusCode), true}
	}
	if to == nil {
		return nil
	}
	if json.Unmarshal(raw, to) != nil {
		return &booksError{c.provider, "answered something WeManageIt does not understand", false}
	}
	return nil
}

// problemIn finds the words for a person in a refusal.
func problemIn(raw []byte, status int) string {
	var a struct {
		Fault struct {
			Error []struct{ Message, Detail string }
		}
		Elements []struct {
			ValidationErrors []struct{ Message string }
		}
		Detail, Message string
		Error           string `json:"error"`
	}
	_ = json.Unmarshal(raw, &a)
	list := []string{}
	for _, e := range a.Fault.Error {
		if e.Detail != "" {
			e.Message = e.Detail
		}
		list = append(list, e.Message)
	}
	for _, e := range a.Elements {
		for _, v := range e.ValidationErrors {
			list = append(list, v.Message)
		}
	}
	for _, s := range []string{a.Detail, a.Message, a.Error} {
		if len(list) == 0 && s != "" {
			list = append(list, s)
		}
	}
	if len(list) == 0 {
		return "no (" + strconv.Itoa(status) + ")"
	}
	return clip(strings.Join(list, ". "), 300)
}

// clip makes text from outside printable and short.
func clip(s string, n int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r >= 0x7f && r < 0xa0 || r >= '\u2028' && r <= '\u202e' || r >= '\u2066' && r <= '\u2069' {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "")))
	if r := []rune(s); len(r) > n {
		s = string(r[:n])
	}
	return s
}

func (c booksCaller) token(ctx context.Context, client, secret string, form url.Values) (booksToken, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", c.at.token, strings.NewReader(form.Encode()))
	if err != nil {
		return booksToken{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(client+":"+secret)))
	var a struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Expires int64  `json:"expires_in"`
	}
	if err = c.send(req, &a); err != nil {
		var x *booksError
		if errors.As(err, &x) && x.sure && strings.Contains(x.message, "invalid_grant") {
			err = errBooksSignIn
		}
		return booksToken{}, err
	}
	if a.Access == "" || a.Refresh == "" || a.Expires <= 0 {
		return booksToken{}, &booksError{c.provider, "did not let WeManageIt in", true}
	}
	until := c.m.now().Add(time.Duration(min(a.Expires, 86400)) * time.Second)
	return booksToken{a.Access, a.Refresh, &until}, nil
}

func (c booksCaller) exchange(ctx context.Context, client, secret, redirect, code, verifier string) (booksToken, error) {
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}}
	if c.provider == "xero" {
		form.Set("code_verifier", verifier)
	}
	return c.token(ctx, client, secret, form)
}

func (c booksCaller) renew(ctx context.Context, client, secret, refresh string) (booksToken, error) {
	return c.token(ctx, client, secret, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
}

func (c booksCaller) revoke(ctx context.Context, client, secret, refresh string) error {
	req, err := http.NewRequestWithContext(ctx, "POST", c.at.revoke, strings.NewReader(url.Values{"token": {refresh}}.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(client+":"+secret)))
	return c.send(req, nil)
}

func (c booksCaller) call(ctx context.Context, method, address string, t booksToken, headers map[string]string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+t.access)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return c.send(req, out)
}

var remoteID = regexp.MustCompile(`^[0-9A-Za-z-]{1,60}$`)

// exact reads an amount as an accounting system writes it, to the cent.
func exact(n json.Number) int64 {
	s, neg := strings.CutPrefix(n.String(), "-")
	whole, part, _ := strings.Cut(s, ".")
	if strings.ContainsAny(s, "eE") {
		f, _ := n.Float64()
		return int64(f*100 + 0.5)
	}
	v, _ := strconv.ParseInt(whole+(part + "00")[:2], 10, 64)
	if neg {
		return -v
	}
	return v
}

// --- QuickBooks Online -------------------------------------------------

type quickbooks struct{ booksCaller }

func (k quickbooks) signIn(client, redirect, state, _ string) string {
	return k.at.signIn + "?" + url.Values{"client_id": {client}, "response_type": {"code"}, "scope": {"com.intuit.quickbooks.accounting"}, "redirect_uri": {redirect}, "state": {state}}.Encode()
}

func (k quickbooks) address(realm, path string, q url.Values) string {
	if q == nil {
		q = url.Values{}
	}
	q.Set("minorversion", "75")
	return k.at.api + realm + "/" + path + "?" + q.Encode()
}

func (k quickbooks) query(ctx context.Context, realm string, t booksToken, q string, out any) error {
	var a struct{ QueryResponse json.RawMessage }
	if err := k.call(ctx, "GET", k.address(realm, "query", url.Values{"query": {q}}), t, nil, nil, &a); err != nil {
		return err
	}
	if len(a.QueryResponse) == 0 || json.Unmarshal(a.QueryResponse, out) != nil {
		return &booksError{k.provider, "answered something WeManageIt does not understand", true}
	}
	return nil
}

func (k quickbooks) org(ctx context.Context, t booksToken, realm string) (booksOrg, error) {
	if !remoteID.MatchString(realm) {
		return booksOrg{}, &booksError{k.provider, "did not say which company you chose", true}
	}
	var a struct {
		CompanyInfo []struct{ CompanyName, Country string }
	}
	if err := k.query(ctx, realm, t, "select * from CompanyInfo", &a); err != nil {
		return booksOrg{}, err
	}
	if len(a.CompanyInfo) == 0 {
		return booksOrg{}, &booksError{k.provider, "did not say which company you chose", true}
	}
	return booksOrg{realm, clip(a.CompanyInfo[0].CompanyName, 200), strings.ToUpper(clip(a.CompanyInfo[0].Country, 2))}, nil
}

type quickName struct{ Id, Name, FullyQualifiedName, AccountType, Description string }

func (q quickName) choice() BooksChoice {
	n := q.FullyQualifiedName
	if n == "" {
		n = q.Name
	}
	return BooksChoice{q.Id, clip(n, 200)}
}

func (k quickbooks) choices(ctx context.Context, s booksSession) (c BooksChoices, err error) {
	var a struct{ Item, Account, TaxCode []quickName }
	if err = k.query(ctx, s.org, s.token, "select * from Item where Active = true maxresults 1000", &a); err != nil {
		return c, err
	}
	if err = k.query(ctx, s.org, s.token, "select * from Account where Active = true maxresults 1000", &a); err != nil {
		return c, err
	}
	if err = k.query(ctx, s.org, s.token, "select * from TaxCode maxresults 1000", &a); err != nil {
		return c, err
	}
	for _, x := range a.Item {
		c.Income = append(c.Income, x.choice())
	}
	for _, x := range a.Account {
		if strings.Contains(x.AccountType, "Expense") || x.AccountType == "Cost of Goods Sold" || x.AccountType == "Fixed Asset" {
			c.Expenses = append(c.Expenses, x.choice())
		}
	}
	for _, x := range a.TaxCode {
		c.Taxes = append(c.Taxes, x.choice())
	}
	return c, nil
}

// quoted is text inside a query.
func quoted(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

// party finds a customer or supplier by name, or adds them.
func (k quickbooks) party(ctx context.Context, s booksSession, kind string, p booksParty, key string) (string, error) {
	if p.remote != "" {
		return p.remote, nil
	}
	var a struct{ Customer, Vendor []quickName }
	if err := k.query(ctx, s.org, s.token, "select * from "+kind+" where DisplayName = "+quoted(p.name), &a); err != nil {
		return "", err
	}
	if l := append(a.Customer, a.Vendor...); len(l) > 0 {
		return l[0].Id, nil
	}
	in := map[string]any{"DisplayName": p.name, "CompanyName": p.name}
	if p.email != "" {
		in["PrimaryEmailAddr"] = map[string]string{"Address": p.email}
	}
	var made struct{ Customer, Vendor quickName }
	if err := k.call(ctx, "POST", k.address(s.org, strings.ToLower(kind), url.Values{"requestid": {key}}), s.token, nil, in, &made); err != nil {
		return "", err
	}
	if made.Customer.Id != "" {
		return made.Customer.Id, nil
	}
	return made.Vendor.Id, nil
}

type quickInvoice struct {
	Id, DocNumber, TxnDate, DueDate, InvoiceLink, PrivateNote string
	TotalAmt, Balance                                         json.Number
	CustomerRef                                               struct{ Value string }
}

func (q quickInvoice) invoice() booksInvoice {
	x := booksInvoice{id: q.Id, party: q.CustomerRef.Value, number: clip(q.DocNumber, 60), url: webURL(q.InvoiceLink), billedOn: dayOf(q.TxnDate), payBy: dayOf(q.DueDate), amount: exact(q.TotalAmt), open: exact(q.Balance)}
	// A voided invoice stays, with nothing on it.
	x.void = x.amount == 0 && strings.Contains(strings.ToLower(q.PrivateNote), "voided")
	return x
}

func webURL(s string) string {
	if u, err := url.Parse(s); err != nil || u.Scheme != "https" || len(s) > 2000 {
		return ""
	}
	return s
}

func dayOf(s string) string {
	if len(s) > 10 {
		s = s[:10]
	}
	if _, err := time.Parse(time.DateOnly, s); err != nil {
		return ""
	}
	return s
}

type ref struct {
	Value string `json:"value"`
}

func (k quickbooks) paper(p booksPaper, s booksSession) map[string]any {
	in := map[string]any{"TxnDate": p.billedOn, "PrivateNote": p.reference, "CurrencyRef": ref{p.currency}}
	if p.payBy != "" {
		in["DueDate"] = p.payBy
	}
	if s.country != "US" {
		in["GlobalTaxCalculation"] = "TaxExcluded"
	}
	return in
}

// taxOf is the code of a line: the United States only know taxed and not.
func (k quickbooks) taxOf(p booksPaper, s booksSession) map[string]any {
	if s.country == "US" {
		if p.taxed {
			return map[string]any{"TaxCodeRef": ref{"TAX"}}
		}
		return map[string]any{"TaxCodeRef": ref{"NON"}}
	}
	if p.tax == "" {
		return map[string]any{}
	}
	return map[string]any{"TaxCodeRef": ref{p.tax}}
}

func (k quickbooks) invoice(ctx context.Context, s booksSession, p booksPaper) (booksInvoice, error) {
	id, err := k.party(ctx, s, "Customer", p.party, p.key+"-c")
	if err != nil {
		return booksInvoice{}, err
	}
	in := k.paper(p, s)
	in["CustomerRef"] = ref{id}
	if p.party.email != "" {
		in["BillEmail"] = map[string]string{"Address": p.party.email}
	}
	if p.number != "" {
		in["CustomerMemo"] = ref{"Your order " + p.number}
	}
	lines := []map[string]any{}
	for _, l := range p.lines {
		d := k.taxOf(p, s)
		d["Qty"], d["UnitPrice"] = json.Number(l.quantity), json.Number(l.price)
		if l.account != "" {
			d["ItemRef"] = ref{l.account}
		}
		lines = append(lines, map[string]any{"DetailType": "SalesItemLineDetail", "Description": l.name, "Amount": json.Number(l.amount), "SalesItemLineDetail": d})
	}
	in["Line"] = lines
	var a struct{ Invoice quickInvoice }
	if err = k.call(ctx, "POST", k.address(s.org, "invoice", url.Values{"requestid": {p.key}}), s.token, nil, in, &a); err != nil {
		return booksInvoice{}, err
	}
	return k.made(a.Invoice, id)
}

func (k quickbooks) made(q quickInvoice, party string) (booksInvoice, error) {
	x := q.invoice()
	if x.party = party; !remoteID.MatchString(x.id) {
		return x, &booksError{k.provider, "did not say what it made", false}
	}
	return x, nil
}

func (k quickbooks) bill(ctx context.Context, s booksSession, p booksPaper) (booksInvoice, error) {
	id, err := k.party(ctx, s, "Vendor", p.party, p.key+"-v")
	if err != nil {
		return booksInvoice{}, err
	}
	in := k.paper(p, s)
	in["VendorRef"], in["DocNumber"] = ref{id}, clip(p.number, 21)
	lines := []map[string]any{}
	for _, l := range p.lines {
		d := map[string]any{"AccountRef": ref{l.account}}
		if s.country != "US" && p.tax != "" {
			d["TaxCodeRef"] = ref{p.tax}
		}
		lines = append(lines, map[string]any{"DetailType": "AccountBasedExpenseLineDetail", "Description": l.name, "Amount": json.Number(l.amount), "AccountBasedExpenseLineDetail": d})
	}
	in["Line"] = lines
	var a struct{ Bill quickInvoice }
	if err = k.call(ctx, "POST", k.address(s.org, "bill", url.Values{"requestid": {p.key}}), s.token, nil, in, &a); err != nil {
		return booksInvoice{}, err
	}
	return k.made(a.Bill, id)
}

func (k quickbooks) read(ctx context.Context, s booksSession, ids []string) (out []booksInvoice, err error) {
	ids = slices.Clone(ids)
	for i, id := range ids {
		if !remoteID.MatchString(id) {
			return nil, fmt.Errorf("business: %q is no ID", id)
		}
		ids[i] = quoted(id)
	}
	var a struct{ Invoice []quickInvoice }
	if err = k.query(ctx, s.org, s.token, "select * from Invoice where Id in ("+strings.Join(ids, ",")+") maxresults 1000", &a); err != nil {
		return nil, err
	}
	for _, x := range a.Invoice {
		out = append(out, x.invoice())
	}
	return out, nil
}

// --- Xero --------------------------------------------------------------

type xero struct{ booksCaller }

func (k xero) signIn(client, redirect, state, challenge string) string {
	return k.at.signIn + "?" + url.Values{"client_id": {client}, "response_type": {"code"}, "redirect_uri": {redirect}, "state": {state}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
		"scope": {"offline_access accounting.invoices accounting.contacts accounting.settings.read"}}.Encode()
}

func (k xero) org(ctx context.Context, t booksToken, _ string) (booksOrg, error) {
	var list []struct{ TenantId, TenantName, TenantType, UpdatedDateUtc string }
	if err := k.call(ctx, "GET", k.at.orgs, t, nil, nil, &list); err != nil {
		return booksOrg{}, err
	}
	// The one allowed last is the one just chosen.
	o, at := booksOrg{}, ""
	for _, x := range list {
		if x.TenantType == "ORGANISATION" && x.UpdatedDateUtc >= at && remoteID.MatchString(x.TenantId) {
			o, at = booksOrg{x.TenantId, clip(x.TenantName, 200), ""}, x.UpdatedDateUtc
		}
	}
	if o.id == "" {
		return o, &booksError{k.provider, "did not say which organisation you chose", true}
	}
	return o, nil
}

func (k xero) ask(ctx context.Context, s booksSession, method, path, key string, in, out any) error {
	h := map[string]string{"xero-tenant-id": s.org}
	if key != "" {
		h["Idempotency-Key"] = key
	}
	return k.call(ctx, method, k.at.api+path, s.token, h, in, out)
}

func (k xero) choices(ctx context.Context, s booksSession) (c BooksChoices, err error) {
	var a struct {
		Accounts []struct{ Code, Name, Class, Status string }
		TaxRates []struct{ TaxType, Name, Status string }
	}
	if err = k.ask(ctx, s, "GET", "Accounts", "", nil, &a); err != nil {
		return c, err
	}
	if err = k.ask(ctx, s, "GET", "TaxRates", "", nil, &a); err != nil {
		return c, err
	}
	for _, x := range a.Accounts {
		if x.Code == "" || x.Status != "ACTIVE" {
			continue
		}
		b := BooksChoice{x.Code, clip(x.Code+" "+x.Name, 200)}
		switch x.Class {
		case "REVENUE":
			c.Income = append(c.Income, b)
		case "EXPENSE", "ASSET":
			c.Expenses = append(c.Expenses, b)
		}
	}
	for _, x := range a.TaxRates {
		if x.Status == "ACTIVE" {
			c.Taxes = append(c.Taxes, BooksChoice{x.TaxType, clip(x.Name, 200)})
		}
	}
	return c, nil
}

type xeroInvoice struct {
	InvoiceID, InvoiceNumber, Status, DateString, DueDateString, Reference string
	Total, AmountDue                                                       json.Number
	Contact                                                                struct{ ContactID, Name string }
	Payments                                                               []struct{ Date string }
}

func (x xeroInvoice) invoice() booksInvoice {
	return booksInvoice{id: x.InvoiceID, party: x.Contact.ContactID, number: clip(x.InvoiceNumber, 60), billedOn: dayOf(x.DateString), payBy: dayOf(x.DueDateString), amount: exact(x.Total), open: exact(x.AmountDue), void: x.Status == "VOIDED" || x.Status == "DELETED"}
}

func (k xero) make(ctx context.Context, s booksSession, kind string, p booksPaper) (booksInvoice, error) {
	// An idempotency key is forgotten after some minutes. The reference
	// finds what an earlier try made, and the number a bill that is there.
	var a struct{ Invoices []xeroInvoice }
	where := `Reference=="` + p.reference + `" AND Type=="ACCREC"`
	if kind == "ACCPAY" {
		where = `InvoiceNumber=="` + strings.NewReplacer(`"`, "", `\`, "").Replace(p.number) + `" AND Type=="ACCPAY"`
	}
	if err := k.ask(ctx, s, "GET", "Invoices?"+url.Values{"where": {where}}.Encode(), "", nil, &a); err != nil {
		return booksInvoice{}, err
	}
	for _, x := range a.Invoices {
		if i := x.invoice(); !i.void && (kind == "ACCREC" || i.party == p.party.remote || strings.EqualFold(x.Contact.Name, p.party.name)) {
			return i, nil
		}
	}
	contact := map[string]any{"Name": p.party.name}
	if p.party.remote != "" {
		contact = map[string]any{"ContactID": p.party.remote}
	} else if p.party.email != "" {
		contact["EmailAddress"] = p.party.email
	}
	lines := []map[string]any{}
	for _, l := range p.lines {
		x := map[string]any{"Description": l.name, "Quantity": json.Number(l.quantity), "UnitAmount": json.Number(l.price), "LineAmount": json.Number(l.amount)}
		if l.account != "" {
			x["AccountCode"] = l.account
		}
		if p.tax != "" {
			x["TaxType"] = p.tax
		}
		lines = append(lines, x)
	}
	in := map[string]any{"Type": kind, "Contact": contact, "Date": p.billedOn, "Status": "DRAFT", "LineAmountTypes": "Exclusive", "CurrencyCode": p.currency, "LineItems": lines, "Reference": p.reference}
	if p.payBy != "" {
		in["DueDate"] = p.payBy
	}
	if kind == "ACCPAY" {
		in["InvoiceNumber"] = p.number
		delete(in, "Reference")
	}
	a.Invoices = nil
	if err := k.ask(ctx, s, "POST", "Invoices", p.key, map[string]any{"Invoices": []any{in}}, &a); err != nil {
		return booksInvoice{}, err
	}
	if len(a.Invoices) != 1 || !remoteID.MatchString(a.Invoices[0].InvoiceID) {
		return booksInvoice{}, &booksError{k.provider, "did not say what it made", false}
	}
	return a.Invoices[0].invoice(), nil
}

func (k xero) invoice(ctx context.Context, s booksSession, p booksPaper) (booksInvoice, error) {
	return k.make(ctx, s, "ACCREC", p)
}

func (k xero) bill(ctx context.Context, s booksSession, p booksPaper) (booksInvoice, error) {
	return k.make(ctx, s, "ACCPAY", p)
}

func (k xero) read(ctx context.Context, s booksSession, ids []string) (out []booksInvoice, err error) {
	var a struct{ Invoices []xeroInvoice }
	if err = k.ask(ctx, s, "GET", "Invoices?"+url.Values{"IDs": {strings.Join(ids, ",")}, "page": {"1"}, "pageSize": {"100"}}.Encode(), "", nil, &a); err != nil {
		return nil, err
	}
	for _, x := range a.Invoices {
		out = append(out, x.invoice())
	}
	return out, nil
}
