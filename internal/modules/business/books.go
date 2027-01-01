package business

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// The accounting system. WeManageIt drafts invoices; the accounting system
// numbers them, sends them and knows what was paid. It is connected with an
// app of your own, and everything it is sent or asked is in bookscalls.go.

// Rights for invoices, margin and budgets. Manage includes Read.
const (
	MoneyRead   = "business.money.read"
	MoneyManage = "business.money.manage"
)

const (
	booksPath     = "/oauth/business"
	booksCookie   = "wmi_books_"
	booksLife     = 10 * time.Minute
	booksSecret   = "business.books.app"
	booksAccess   = "business.books.access"
	booksRefresh  = "business.books.refresh"
	booksVerifier = "business.books.verifier"
)

var _ = platform.AuditSecrets("PUT /api/business/books/app", "clientSecret")

const booksSchema = `
CREATE TABLE IF NOT EXISTS business_money_settings(
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), data jsonb NOT NULL DEFAULT '{}', revision integer NOT NULL DEFAULT 1, updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_books(
 id uuid PRIMARY KEY, provider text NOT NULL CHECK(provider IN ('quickbooks','xero')), client_id text NOT NULL, secret text NOT NULL, org_id text NOT NULL DEFAULT '', org_name text NOT NULL DEFAULT '', country text NOT NULL DEFAULT '',
 access text NOT NULL DEFAULT '', refresh text NOT NULL DEFAULT '', expires_at timestamptz, state text NOT NULL DEFAULT 'off' CHECK(state IN ('off','connected','signin')), message text NOT NULL DEFAULT '',
 connected_by text NOT NULL DEFAULT '', connected_at timestamptz, read_at timestamptz, revision integer NOT NULL DEFAULT 1, updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_books_signins(
 state_hash text PRIMARY KEY, browser_hash text NOT NULL, provider text NOT NULL, user_id text NOT NULL, verifier text NOT NULL, redirect text NOT NULL, expires_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS business_books_refs(
 company_id uuid NOT NULL REFERENCES business_companies(id) ON DELETE CASCADE, org_id text NOT NULL, kind text NOT NULL CHECK(kind IN ('customer','supplier')), remote_id text NOT NULL, PRIMARY KEY(company_id,org_id,kind));
CREATE TABLE IF NOT EXISTS business_books_bills(
 bill_id uuid PRIMARY KEY REFERENCES business_bills(id) ON DELETE CASCADE, org_id text NOT NULL, remote_id text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '', tries integer NOT NULL DEFAULT 0, at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_invoices(
 id uuid PRIMARY KEY, company_id uuid NOT NULL REFERENCES business_companies(id), month date NOT NULL, lines jsonb NOT NULL DEFAULT '[]', total numeric(14,2) NOT NULL DEFAULT 0, tax_name text NOT NULL DEFAULT '', tax numeric(5,2) NOT NULL DEFAULT 0, order_number text NOT NULL DEFAULT '', minutes integer NOT NULL DEFAULT 0,
 state text NOT NULL CHECK(state IN ('draft','skipped','sending','failed','sent','void')), message text NOT NULL DEFAULT '', provider text NOT NULL DEFAULT '', org_id text NOT NULL DEFAULT '', remote_id text NOT NULL DEFAULT '',
 number text NOT NULL DEFAULT '', url text NOT NULL DEFAULT '', billed_on date, pay_by date, amount numeric(14,2) NOT NULL DEFAULT 0, open numeric(14,2) NOT NULL DEFAULT 0, paid_on date, read_at timestamptz, refused integer NOT NULL DEFAULT 0, sent_by text NOT NULL DEFAULT '', sent_at timestamptz,
 revision integer NOT NULL DEFAULT 1, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_invoice_reminders(
 id uuid PRIMARY KEY, invoice_id uuid NOT NULL REFERENCES business_invoices(id) ON DELETE CASCADE, step integer, sent_to text NOT NULL, by_name text NOT NULL DEFAULT '', at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_invoice_pages(
 company_id uuid PRIMARY KEY REFERENCES business_companies(id) ON DELETE CASCADE, link text NOT NULL UNIQUE, sealed text NOT NULL, opened_at timestamptz, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_centres(
 id uuid PRIMARY KEY, name text NOT NULL, number text NOT NULL DEFAULT '', person_id uuid REFERENCES business_people(id) ON DELETE SET NULL, shares jsonb NOT NULL DEFAULT '[]', archived_at timestamptz, revision integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_rates(
 id uuid PRIMARY KEY, team text NOT NULL DEFAULT '', person_id uuid REFERENCES business_people(id) ON DELETE CASCADE, from_on date, cost numeric(11,2) NOT NULL DEFAULT 0, price numeric(11,2) NOT NULL DEFAULT 0,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), CHECK(team='' OR person_id IS NULL));
CREATE TABLE IF NOT EXISTS business_projects(
 project_id text PRIMARY KEY, name text NOT NULL, company_id uuid REFERENCES business_companies(id) ON DELETE SET NULL, billing text NOT NULL DEFAULT 'none' CHECK(billing IN ('none','hours','fixed')), price numeric(11,2) NOT NULL DEFAULT 0, bill_on date, done boolean NOT NULL DEFAULT false,
 revision integer NOT NULL DEFAULT 1, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_budgets(
 id uuid PRIMARY KEY, name text NOT NULL, kind text NOT NULL CHECK(kind IN ('purchases','expenses','servers','project','centre')), of text NOT NULL DEFAULT '', category text NOT NULL DEFAULT '', per text NOT NULL CHECK(per IN ('month','quarter','year','once')), amount numeric(14,2) NOT NULL CHECK(amount>0),
 warn integer NOT NULL DEFAULT 80, ahead boolean NOT NULL DEFAULT true, person_id uuid REFERENCES business_people(id) ON DELETE SET NULL, told text NOT NULL DEFAULT '', archived_at timestamptz, revision integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
ALTER TABLE business_orders ADD COLUMN IF NOT EXISTS project_id text NOT NULL DEFAULT '';
ALTER TABLE business_orders ADD COLUMN IF NOT EXISTS centre_id uuid REFERENCES business_centres(id) ON DELETE SET NULL;
ALTER TABLE business_expenses ADD COLUMN IF NOT EXISTS project_id text NOT NULL DEFAULT '';
ALTER TABLE business_expenses ADD COLUMN IF NOT EXISTS centre_id uuid REFERENCES business_centres(id) ON DELETE SET NULL;
`

const booksIndexes = `
CREATE UNIQUE INDEX IF NOT EXISTS business_money_settings_one ON business_money_settings(tenant_id);
CREATE UNIQUE INDEX IF NOT EXISTS business_books_one ON business_books(tenant_id);
CREATE UNIQUE INDEX IF NOT EXISTS business_invoices_month ON business_invoices(tenant_id,company_id,month) WHERE state<>'void';
CREATE INDEX IF NOT EXISTS business_invoices_company ON business_invoices(company_id,billed_on DESC);
CREATE INDEX IF NOT EXISTS business_invoices_open ON business_invoices(tenant_id,pay_by) WHERE state='sent' AND open>0;
CREATE INDEX IF NOT EXISTS business_invoice_reminders_invoice ON business_invoice_reminders(invoice_id,at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS business_centres_name ON business_centres(tenant_id,lower(name)) WHERE archived_at IS NULL;
CREATE INDEX IF NOT EXISTS business_rates_who ON business_rates(tenant_id,person_id,team,from_on);
CREATE INDEX IF NOT EXISTS business_budgets_name ON business_budgets(tenant_id,lower(name)) WHERE archived_at IS NULL;
`

// TaxRate is a tax put on invoices. The accounting system works out the
// real one; this is for the draft.
type TaxRate struct {
	Name    string `json:"name"`
	Percent string `json:"percent"`
	// Code is what the accounting system calls it, or empty.
	Code string `json:"code"`
}

// ReminderStep is an email about an invoice that is late by some days.
type ReminderStep struct {
	Days    int    `json:"days"`
	Subject string `json:"subject"`
	// Body can hold {company}, {invoice}, {amount}, {date} and {days}.
	Body string `json:"body"`
}

// MoneySettings are how invoices are drafted and followed up.
type MoneySettings struct {
	// Provider is quickbooks, xero, or file for a CSV file.
	Provider string `json:"provider"`
	// Ahead bills the services of the month after, together with the hours
	// of the month itself.
	Ahead bool `json:"ahead"`
	// Taxes are those to choose from; the first is the usual one.
	Taxes []TaxRate `json:"taxes"`
	// NoTax is the accounting system's code for customers who pay none.
	NoTax string `json:"noTax"`
	// Services, Hours and Other are where income goes in the accounting
	// system, and Bills where bills go.
	Services string `json:"services"`
	Hours    string `json:"hours"`
	Other    string `json:"other"`
	Bills    string `json:"bills"`
	// SendBills sends approved bills too, those approved from BillsFrom on.
	SendBills bool   `json:"sendBills"`
	BillsFrom string `json:"billsFrom"`
	// Remind sends the reminders by itself, on working days.
	Remind    bool           `json:"remind"`
	Reminders []ReminderStep `json:"reminders"`
	Revision  int            `json:"revision"`
}

// Books is the connection to the accounting system.
type Books struct {
	Settings MoneySettings `json:"settings"`
	// Provider is whose app is saved, or empty.
	Provider string `json:"provider"`
	ClientID string `json:"clientId"`
	// RedirectURL is the address the app has to allow, or empty while
	// WeManageIt has no public address.
	RedirectURL string `json:"redirectUrl"`
	// State is off, connected or signin (someone has to sign in again).
	State   string     `json:"state"`
	Org     string     `json:"org"`
	Message string     `json:"message"`
	ReadAt  *time.Time `json:"readAt"`
	// Mail says that emails can be sent.
	Mail     bool   `json:"mail"`
	Currency string `json:"currency"`
	Revision int    `json:"revision"`
}

// BooksApp is the app you made at the accounting system.
type BooksApp struct {
	Provider string `json:"provider"`
	ClientID string `json:"clientId"`
	// ClientSecret is kept sealed. Empty keeps the saved one.
	ClientSecret string `json:"clientSecret"`
	Revision     int    `json:"revision"`
}

// BooksSignIn is where to send the browser.
type BooksSignIn struct {
	URL string `json:"url"`
}

// BooksChoice is an account, an item or a tax of the accounting system.
type BooksChoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// BooksChoices is what there is to choose from.
type BooksChoices struct {
	Income   []BooksChoice `json:"income"`
	Expenses []BooksChoice `json:"expenses"`
	Taxes    []BooksChoice `json:"taxes"`
}

var usualReminders = []ReminderStep{
	{7, "Invoice {invoice} is open", "Hello,\n\nInvoice {invoice} for {amount} was due on {date} and is still open here. If you paid it in the last days, please ignore this.\n\nThank you"},
	{21, "Invoice {invoice} is {days} days late", "Hello,\n\nInvoice {invoice} for {amount} was due on {date} and is {days} days late. Could you tell us when you expect to pay it?\n\nThank you"},
	{45, "Last reminder for invoice {invoice}", "Hello,\n\nInvoice {invoice} for {amount} was due on {date} and is {days} days late. Please pay it this week, or call us if something is wrong with it.\n\nThank you"},
}

func (m *Module) moneySettings(ctx context.Context, q querier) (MoneySettings, error) {
	s := MoneySettings{Provider: "file", Taxes: []TaxRate{}, Reminders: slices.Clone(usualReminders)}
	return s, readData(ctx, q, "business_money_settings", &s, &s.Revision)
}

// bookRow is the saved connection.
type bookRow struct {
	id, provider, client, secret, org, orgName, country, access, refresh, state, message string
	expires, read                                                                        *time.Time
	revision                                                                             int
}

func (m *Module) bookRow(ctx context.Context, q querier, lock string) (b bookRow, err error) {
	err = q.QueryRow(ctx, `SELECT id::text,provider,client_id,secret,org_id,org_name,country,access,refresh,state,message,expires_at,read_at,revision FROM business_books WHERE tenant_id=$1 `+lock, owner(ctx)).
		Scan(&b.id, &b.provider, &b.client, &b.secret, &b.org, &b.orgName, &b.country, &b.access, &b.refresh, &b.state, &b.message, &b.expires, &b.read, &b.revision)
	return b, err
}

func (m *Module) booksRedirect(ctx context.Context) string {
	if m.Base == nil {
		return ""
	}
	base := strings.TrimRight(strings.TrimSpace(m.Base(ctx)), "/")
	if u, err := url.Parse(base); err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		return ""
	}
	return base + booksPath
}

func (m *Module) books(ctx context.Context) (Books, error) {
	out := Books{State: "off", RedirectURL: m.booksRedirect(ctx), Mail: m.HasMail != nil && m.HasMail(ctx)}
	var err error
	if out.Settings, err = m.moneySettings(ctx, m.DB); err != nil {
		return out, err
	}
	if out.Currency, err = m.currency(ctx, m.DB); err != nil {
		return out, err
	}
	b, err := m.bookRow(ctx, m.DB, "")
	if err == pgx.ErrNoRows {
		return out, nil
	}
	out.Provider, out.ClientID, out.State, out.Org, out.Message, out.ReadAt, out.Revision = b.provider, b.client, b.state, b.orgName, b.message, b.read, b.revision
	return out, err
}

func (m *Module) readBooks(_ http.ResponseWriter, r *http.Request) (any, error) {
	return m.books(r.Context())
}

func (s *MoneySettings) check() error {
	if !slices.Contains([]string{"quickbooks", "xero", "file"}, s.Provider) {
		return bad("provider is quickbooks, xero or file")
	}
	if len(s.Taxes) > 30 || len(s.Reminders) > 10 {
		return bad("At most 30 taxes and 10 reminders")
	}
	seen := map[string]bool{}
	for i := range s.Taxes {
		t := &s.Taxes[i]
		if err := tidyAll(tidy{"The name of a tax", &t.Name, 60}, tidy{"The code of a tax", &t.Code, 100}); err != nil {
			return err
		}
		if t.Name == "" || seen[strings.ToLower(t.Name)] {
			return bad("Give every tax a name of its own")
		}
		seen[strings.ToLower(t.Name)] = true
		var err error
		if t.Percent, err = percent("The tax "+t.Name, t.Percent); err != nil {
			return err
		}
	}
	days := map[int]bool{}
	for i := range s.Reminders {
		x := &s.Reminders[i]
		if x.Days < 1 || x.Days > 365 || days[x.Days] {
			return bad("Every reminder goes out on a day of its own, 1 to 365 days after the date to pay")
		}
		days[x.Days] = true
		if err := tidyAll(tidy{"The subject", &x.Subject, 200}); err != nil {
			return err
		}
		var err error
		if x.Body, err = block("The message", x.Body, 4000); err != nil {
			return err
		}
		if x.Subject == "" || x.Body == "" {
			return bad("Write a subject and a message for every reminder")
		}
	}
	slices.SortFunc(s.Reminders, func(a, b ReminderStep) int { return a.Days - b.Days })
	if s.Taxes == nil {
		s.Taxes = []TaxRate{}
	}
	if s.Reminders == nil {
		s.Reminders = []ReminderStep{}
	}
	return tidyAll(tidy{"The code for no tax", &s.NoTax, 100}, tidy{"The account for services", &s.Services, 100}, tidy{"The account for hours", &s.Hours, 100}, tidy{"The account for other income", &s.Other, 100}, tidy{"The account for bills", &s.Bills, 100})
}

func (m *Module) saveMoneySettings(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[MoneySettings](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx := r.Context()
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		before, err := m.moneySettings(ctx, tx)
		if err != nil {
			return err
		}
		if before.Revision != in.Revision {
			return errChanged
		}
		if in.Provider != "file" {
			b, err := m.bookRow(ctx, tx, "")
			if err == pgx.ErrNoRows || err == nil && (b.provider != in.Provider || b.state == "off") {
				return conflict("Connect %s first", booksLabels[in.Provider])
			}
			if err != nil {
				return err
			}
		}
		// Bills approved before this was switched on stay where they are.
		if in.BillsFrom = before.BillsFrom; in.SendBills && !before.SendBills {
			in.BillsFrom = m.today()
		}
		if err = writeData(ctx, tx, "business_money_settings", who(r), in, in.Revision+1); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.money.settings", "Accounting", before, in)
	})
	if err != nil {
		return nil, err
	}
	return m.books(ctx)
}

func visible(s string, most int) bool {
	return len(s) <= most && !strings.ContainsFunc(s, func(r rune) bool { return r <= 0x20 || r >= 0x7f })
}

func (m *Module) saveBooksApp(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[BooksApp](w, r)
	if !ok {
		return answered{}, nil
	}
	in.ClientID, in.ClientSecret = strings.TrimSpace(in.ClientID), strings.TrimSpace(in.ClientSecret)
	if booksLabels[in.Provider] == "" {
		return nil, bad("provider is quickbooks or xero")
	}
	if in.ClientID == "" || !visible(in.ClientID, 300) || !visible(in.ClientSecret, 500) {
		return nil, bad("Give the app's ID and secret as %s shows them, without spaces", booksLabels[in.Provider])
	}
	ctx := r.Context()
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		b, err := m.bookRow(ctx, tx, "FOR UPDATE")
		if err != nil && err != pgx.ErrNoRows {
			return err
		}
		if b.revision != in.Revision {
			return errChanged
		}
		if b.state == "connected" && (b.provider != in.Provider || b.client != in.ClientID) {
			return conflict("Disconnect %s first", b.orgName)
		}
		if in.ClientSecret == "" && (b.id == "" || b.provider != in.Provider || b.client != in.ClientID) {
			return bad("Give the app's secret")
		}
		id, secret := b.id, b.secret
		if id == "" {
			id = platform.ID()
		}
		if in.ClientSecret != "" {
			secret = m.Vault.SealBytesFor(booksSecret, id, []byte(in.ClientSecret))
		}
		if _, err = tx.Exec(ctx, `INSERT INTO business_books(tenant_id,id,provider,client_id,secret,updated_by) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(id) DO UPDATE SET provider=$3,client_id=$4,secret=$5,updated_by=$6,updated_at=now(),revision=business_books.revision+1`, owner(ctx), id, in.Provider, in.ClientID, secret, who(r)); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.books.app", booksLabels[in.Provider], map[string]any{"clientId": b.client}, map[string]any{"clientId": in.ClientID, "secretChanged": in.ClientSecret != ""})
	})
	if err != nil {
		return nil, err
	}
	return m.books(ctx)
}

func random() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (m *Module) startBooks(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	redirect := m.booksRedirect(ctx)
	if redirect == "" {
		return nil, conflict("Set the public address in the sign-in settings of Identity & Access first; the accounting system returns to it")
	}
	b, err := m.bookRow(ctx, m.DB, "")
	if err == pgx.ErrNoRows {
		return nil, conflict("Add the app first")
	}
	if err != nil {
		return nil, err
	}
	state, browser, verifier := random(), random(), random()
	hash := digestOf(state)
	if _, err = m.DB.Exec(ctx, `DELETE FROM business_books_signins WHERE expires_at<$1`, m.now()); err != nil {
		return nil, err
	}
	if _, err = m.DB.Exec(ctx, `INSERT INTO business_books_signins(tenant_id,state_hash,browser_hash,provider,user_id,verifier,redirect,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
		owner(ctx), hash, digestOf(browser), b.provider, platform.CurrentUser(r).ID, m.Vault.SealBytesFor(booksVerifier, hash, []byte(verifier)), redirect, m.now().Add(booksLife)); err != nil {
		return nil, err
	}
	http.SetCookie(w, &http.Cookie{Name: booksCookie + hash[:16], Value: browser, Path: booksPath, MaxAge: int(booksLife.Seconds()), HttpOnly: true, Secure: strings.HasPrefix(redirect, "https:"), SameSite: http.SameSiteLaxMode})
	sum := sha256.Sum256([]byte(verifier))
	return BooksSignIn{m.bookkeeper(b.provider).signIn(b.client, redirect, state, base64.RawURLEncoding.EncodeToString(sum[:]))}, nil
}

var booksFailed = template.Must(template.New("failed").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Not Connected</title>` + paperStyle + `</head>
<body><main><h1>Not Connected</h1><p>{{.}}</p><p><a class="file" href="/#Business%20invoices">Back to Invoices</a></p></main></body></html>`))

// booksReturn finishes a sign-in: the state, the browser and the person are
// checked before the code is used, and the state only works once.
func (m *Module) booksReturn(w http.ResponseWriter, r *http.Request) {
	ctx, q := tenant.AsPlatform(r.Context()), r.URL.Query()
	fail := func(status int, message string) {
		showPrivate(w, status, func() { _ = booksFailed.Execute(w, message) })
	}
	const again = "Start again from Accounting in Invoices."
	state := q.Get("state")
	if state == "" || len(state) > 200 {
		fail(400, "The accounting system did not say which sign-in this is. "+again)
		return
	}
	hash := digestOf(state)
	name := booksCookie + hash[:16]
	http.SetCookie(w, &http.Cookie{Name: name, Path: booksPath, MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	var browser, provider, userID, sealed, redirect string
	var expires time.Time
	var ten int64
	err := m.DB.QueryRow(ctx, `DELETE FROM business_books_signins WHERE state_hash=$1 RETURNING browser_hash,provider,user_id,verifier,redirect,expires_at,tenant_id`, hash).Scan(&browser, &provider, &userID, &sealed, &redirect, &expires, &ten)
	if err != nil || m.now().After(expires) {
		fail(400, "This sign-in has expired or was already used. "+again)
		return
	}
	cookie, err := r.Cookie(name)
	if err != nil || subtle.ConstantTimeCompare([]byte(digestOf(cookie.Value)), []byte(browser)) != 1 {
		fail(400, "Finish the sign-in in the browser that started it.")
		return
	}
	ctx = tenant.With(ctx, tenant.ID(ten))
	var u platform.User
	active := false
	if m.ActiveUser != nil {
		u, active = m.ActiveUser(ctx, userID)
	}
	if !active || u.Role != "admin" && (m.Can == nil || !m.Can(ctx, u.ID, MoneyManage)) {
		fail(403, "The account that started this sign-in may no longer connect the accounting system.")
		return
	}
	refused := func(status int, message string) {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "business.books.connect", Resource: booksLabels[provider], Outcome: "failure", Details: map[string]string{"reason": message}})
		fail(status, message)
	}
	if e := q.Get("error"); e != "" {
		refused(400, booksLabels[provider]+" answered: "+clip(e, 200))
		return
	}
	code := q.Get("code")
	if code == "" || len(code) > 4096 {
		refused(400, booksLabels[provider]+" returned without a code. "+again)
		return
	}
	b, err := m.bookRow(ctx, m.DB, "")
	var verifier, secret []byte
	if err == nil && b.provider != provider {
		err = pgx.ErrNoRows
	}
	if err == nil {
		verifier, err = m.Vault.OpenBytesFor(booksVerifier, hash, sealed)
	}
	if err == nil {
		secret, err = m.Vault.OpenBytesFor(booksSecret, b.id, b.secret)
	}
	if err != nil {
		refused(409, "The app was changed meanwhile. "+again)
		return
	}
	k := m.bookkeeper(provider)
	t, err := k.exchange(ctx, b.client, string(secret), redirect, code, string(verifier))
	var o booksOrg
	if err == nil {
		o, err = k.org(ctx, t, q.Get("realmId"))
	}
	if err != nil {
		slog.WarnContext(ctx, "Business: the accounting system was not connected", "provider", provider, "error", err)
		refused(502, sentence(err.Error()))
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE business_books SET access=$3,refresh=$4,expires_at=$5,org_id=$6,org_name=$7,country=$8,state='connected',message='',connected_by=$9,connected_at=$10,read_at=NULL,revision=revision+1 WHERE tenant_id=$1 AND id=$2`,
			owner(ctx), b.id, m.Vault.SealBytesFor(booksAccess, b.id, []byte(t.access)), m.Vault.SealBytesFor(booksRefresh, b.id, []byte(t.refresh)), t.expires, o.id, o.name, o.country, u.Username, m.now()); err != nil {
			return err
		}
		// Another company has other accounts, taxes and customers.
		if b.org != "" && b.org != o.id || b.org == "" {
			s, err := m.moneySettings(ctx, tx)
			if err != nil {
				return err
			}
			s.Provider, s.Services, s.Hours, s.Other, s.Bills, s.NoTax, s.SendBills = provider, "", "", "", "", "", false
			for i := range s.Taxes {
				s.Taxes[i].Code = ""
			}
			if err = writeData(ctx, tx, "business_money_settings", u.Username, s, s.Revision+1); err != nil {
				return err
			}
		}
		return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "business.books.connect", Resource: o.name, Outcome: "success", Details: map[string]string{"provider": provider}})
	})
	if err != nil {
		slog.ErrorContext(ctx, "Business: a sign-in to the accounting system was not kept", "error", err)
		refused(500, "Could not save the sign-in.")
		return
	}
	http.Redirect(w, r, "/#Business%20invoices?accounting=connected", http.StatusSeeOther)
}

func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func (m *Module) disconnectBooks(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	b, err := m.bookRow(ctx, m.DB, "")
	if err != nil {
		return nil, err
	}
	// Taking the access away there is polite; forgetting it here is what
	// counts.
	if b.refresh != "" {
		if refresh, e := m.Vault.OpenBytesFor(booksRefresh, b.id, b.refresh); e == nil {
			if secret, e := m.Vault.OpenBytesFor(booksSecret, b.id, b.secret); e == nil {
				if e = m.bookkeeper(b.provider).revoke(ctx, b.client, string(secret), string(refresh)); e != nil {
					slog.WarnContext(ctx, "Business: the accounting system did not take the access away", "error", e)
				}
			}
		}
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE business_books SET access='',refresh='',expires_at=NULL,state='off',message='',revision=revision+1,updated_by=$2,updated_at=now() WHERE tenant_id=$1`, owner(ctx), who(r)); err != nil {
			return err
		}
		s, err := m.moneySettings(ctx, tx)
		if err != nil {
			return err
		}
		s.Provider, s.SendBills = "file", false
		if err = writeData(ctx, tx, "business_money_settings", who(r), s, s.Revision+1); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.books.disconnect", b.orgName, nil, nil)
	})
	if err != nil {
		return nil, err
	}
	return m.books(ctx)
}

// booksSession is the connection, ready to be used.
type booksSession struct {
	bookRow
	keeper bookkeeper
	token  booksToken
}

var errBooksOff = conflict("The accounting system is not connected. Sign in to it again")

// openBooks readies the connection. The row is locked while its token is
// renewed: a refresh token works once, so two at a time would lose it.
func (m *Module) openBooks(ctx context.Context) (s booksSession, err error) {
	lost := false
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		b, err := m.bookRow(ctx, tx, "FOR UPDATE")
		if err == pgx.ErrNoRows || err == nil && b.state != "connected" {
			return errBooksOff
		}
		if err != nil {
			return err
		}
		s.bookRow, s.keeper = b, m.bookkeeper(b.provider)
		access, err := m.Vault.OpenBytesFor(booksAccess, b.id, b.access)
		if err != nil {
			return err
		}
		refresh, err := m.Vault.OpenBytesFor(booksRefresh, b.id, b.refresh)
		if err != nil {
			return err
		}
		s.token = booksToken{string(access), string(refresh), b.expires}
		if b.expires != nil && b.expires.After(m.now().Add(2*time.Minute)) {
			return nil
		}
		secret, err := m.Vault.OpenBytesFor(booksSecret, b.id, b.secret)
		if err != nil {
			return err
		}
		t, err := s.keeper.renew(ctx, b.client, string(secret), string(refresh))
		if errors.Is(err, errBooksSignIn) {
			lost = true
			_, err = tx.Exec(ctx, `UPDATE business_books SET state='signin',message='The sign-in is no longer valid' WHERE tenant_id=$1`, owner(ctx))
			return err
		}
		if err != nil {
			return err
		}
		s.token = t
		_, err = tx.Exec(ctx, `UPDATE business_books SET access=$2,refresh=$3,expires_at=$4 WHERE tenant_id=$1`, owner(ctx), m.Vault.SealBytesFor(booksAccess, b.id, []byte(t.access)), m.Vault.SealBytesFor(booksRefresh, b.id, []byte(t.refresh)), t.expires)
		return err
	})
	if err == nil && lost {
		m.tellHolders(ctx, MoneyManage, "", Note{"business.books", "Sign in to " + booksLabels[s.provider] + " again", "Invoices and payments wait until someone does.", "/#Business%20invoices"})
		err = errBooksOff
	}
	return s, err
}

func (m *Module) readBooksChoices(_ http.ResponseWriter, r *http.Request) (any, error) {
	s, err := m.openBooks(r.Context())
	if err != nil {
		return nil, booksAnswer(err)
	}
	c, err := s.keeper.choices(r.Context(), s)
	if c.Income == nil {
		c.Income = []BooksChoice{}
	}
	if c.Expenses == nil {
		c.Expenses = []BooksChoice{}
	}
	if c.Taxes == nil {
		c.Taxes = []BooksChoice{}
	}
	return c, booksAnswer(err)
}

// booksAnswer makes what an accounting system said something a person
// reads.
func booksAnswer(err error) error {
	var no *refusal
	if err == nil || errors.As(err, &no) {
		return err
	}
	var x *booksError
	if errors.As(err, &x) {
		return &refusal{502, x.Error()}
	}
	return err
}
