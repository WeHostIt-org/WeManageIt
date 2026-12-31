// Package business is the Business workspace (docs/BUSINESS.md): the
// companies someone works with, their contacts, and the people who work
// here. Later parts of the workspace (customers, HR, contracts, money) all
// point at these records, so they are kept once.
//
// What lives elsewhere stays there. A company whose customers use the
// service desk is linked to its organisation in Work: they share one name,
// and the organisation's members are contacts of the company. A person is
// not an account: someone can be here before their first day and after their
// account is gone.
package business

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
)

// Rights. Each Manage right includes its Read right.
const (
	CustomersRead   = "business.customers.read"
	CustomersManage = "business.customers.manage"
	PeopleRead      = "business.people.read"
	PeopleManage    = "business.people.manage"
)

// HiddenBy is who hid the workspace when it arrived, so that this does not
// count as an administrator's choice.
const HiddenBy = "WeManageIt"

// Tables are the module's tables. Every row belongs to a tenant.
var Tables = []string{"business_people", "business_companies", "business_contacts"}

const schema = `
CREATE TABLE IF NOT EXISTS business_people(
 id uuid PRIMARY KEY, user_id text, name text NOT NULL, title text NOT NULL DEFAULT '', team text NOT NULL DEFAULT '',
 manager_id uuid REFERENCES business_people(id) ON DELETE SET NULL, location text NOT NULL DEFAULT '', email text NOT NULL DEFAULT '', phone text NOT NULL DEFAULT '',
 started_on date, left_on date, revision integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(),
 CHECK(manager_id IS NULL OR manager_id<>id));
CREATE TABLE IF NOT EXISTS business_companies(
 id uuid PRIMARY KEY, name text NOT NULL, kind text NOT NULL DEFAULT 'customer' CHECK(kind IN ('customer','prospect','supplier','partner')),
 website text NOT NULL DEFAULT '', email text NOT NULL DEFAULT '', phone text NOT NULL DEFAULT '', address text NOT NULL DEFAULT '', city text NOT NULL DEFAULT '', country text NOT NULL DEFAULT '',
 owner_id uuid REFERENCES business_people(id) ON DELETE SET NULL, since date, notes text NOT NULL DEFAULT '', org_id uuid,
 archived_at timestamptz, revision integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_contacts(
 id uuid PRIMARY KEY, company_id uuid NOT NULL REFERENCES business_companies(id) ON DELETE CASCADE, user_id text, name text NOT NULL,
 title text NOT NULL DEFAULT '', email text NOT NULL DEFAULT '', phone text NOT NULL DEFAULT '', main boolean NOT NULL DEFAULT false, notes text NOT NULL DEFAULT '',
 revision integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
`

// indexes need the tenant column tenancy.Own adds.
const indexes = `
CREATE UNIQUE INDEX IF NOT EXISTS business_people_account ON business_people(tenant_id,user_id) WHERE user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS business_people_name ON business_people(tenant_id,lower(name));
CREATE INDEX IF NOT EXISTS business_people_manager ON business_people(manager_id);
CREATE UNIQUE INDEX IF NOT EXISTS business_companies_org ON business_companies(tenant_id,org_id) WHERE org_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS business_companies_name ON business_companies(tenant_id,lower(name));
CREATE INDEX IF NOT EXISTS business_companies_owner ON business_companies(owner_id);
CREATE UNIQUE INDEX IF NOT EXISTS business_contacts_account ON business_contacts(tenant_id,company_id,user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS business_contacts_main ON business_contacts(company_id) WHERE main;
`

// Account is an account of someone who works here.
type Account struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Email    string `json:"email"`
}

// Module is the Business workspace.
type Module struct {
	DB *pgxpool.Pool
	// HoldsRight checks a feature right of the request's person.
	HoldsRight func(r *http.Request, right string) bool
	// Staff lists the accounts of people who work here.
	Staff func(ctx context.Context) ([]Account, error)

	work bool
	now  func() time.Time
}

// New prepares the module's tables. work says whether Work is part of this
// edition, and its organisations are companies here.
func New(ctx context.Context, db *pgxpool.Pool, work bool) (*Module, error) {
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.business.schema'))`); err != nil {
			return err
		}
		// The workspace starts hidden, once: an administrator shows it under
		// Sections, to everyone, a group or a person.
		if _, err := tx.Exec(ctx, `DO $$ BEGIN IF to_regclass('business_companies') IS NULL AND to_regclass('section_policies') IS NOT NULL THEN
 INSERT INTO section_policies(scope,scope_id,section,mode,updated_by) VALUES('instance','','business','hidden','`+HiddenBy+`') ON CONFLICT DO NOTHING; END IF; END $$`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, schema); err != nil {
			return err
		}
		for _, t := range Tables {
			if err := tenancy.Own(ctx, tx, t); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, indexes)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &Module{DB: db, work: work, now: time.Now}, nil
}

// Register adds the module's routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/business", m.at("", m.overview))
	mux.HandleFunc("GET /api/business/companies", m.at(CustomersRead, m.listCompanies))
	mux.HandleFunc("POST /api/business/companies", m.at(CustomersManage, m.saveCompany))
	mux.HandleFunc("POST /api/business/companies/import", m.at(CustomersManage, m.importing(importCompanies)))
	mux.HandleFunc("GET /api/business/companies/{id}", m.at(CustomersRead, m.readCompany))
	mux.HandleFunc("PUT /api/business/companies/{id}", m.at(CustomersManage, m.saveCompany))
	mux.HandleFunc("DELETE /api/business/companies/{id}", m.at(CustomersManage, m.deleteCompany))
	mux.HandleFunc("PUT /api/business/companies/{id}/archived", m.at(CustomersManage, m.archiveCompany))
	mux.HandleFunc("POST /api/business/companies/{id}/contacts", m.at(CustomersManage, m.saveContact))
	mux.HandleFunc("POST /api/business/contacts/import", m.at(CustomersManage, m.importing(importContacts)))
	mux.HandleFunc("PUT /api/business/contacts/{contact}", m.at(CustomersManage, m.saveContact))
	mux.HandleFunc("DELETE /api/business/contacts/{contact}", m.at(CustomersManage, m.deleteContact))
	mux.HandleFunc("GET /api/business/people", m.at(PeopleRead, m.listPeople))
	mux.HandleFunc("POST /api/business/people", m.at(PeopleManage, m.savePerson))
	mux.HandleFunc("POST /api/business/people/import", m.at(PeopleManage, m.importing(importPeople)))
	mux.HandleFunc("GET /api/business/people/accounts", m.at(PeopleManage, m.listAccounts))
	mux.HandleFunc("POST /api/business/people/accounts", m.at(PeopleManage, m.addAccounts))
	mux.HandleFunc("PUT /api/business/people/{id}", m.at(PeopleManage, m.savePerson))
	mux.HandleFunc("DELETE /api/business/people/{id}", m.at(PeopleManage, m.deletePerson))
}

// refusal is an answer a person can act on.
type refusal struct {
	status  int
	message string
}

func (e *refusal) Error() string { return e.message }

func bad(format string, args ...any) error { return &refusal{400, fmt.Sprintf(format, args...)} }
func conflict(format string, args ...any) error {
	return &refusal{409, fmt.Sprintf(format, args...)}
}

// errChanged answers for a save made from an older copy.
var errChanged = &refusal{409, "Someone changed this meanwhile. Load it again, then make your change"}

func (m *Module) may(r *http.Request, right string) bool {
	if platform.CurrentUser(r).Role == "admin" || m.holds(r, right) {
		return true
	}
	switch right {
	case CustomersRead:
		return m.holds(r, CustomersManage)
	case PeopleRead:
		return m.holds(r, PeopleManage)
	}
	return false
}

func (m *Module) holds(r *http.Request, right string) bool {
	return m.HoldsRight != nil && m.HoldsRight(r, right)
}

var labels = map[string]string{CustomersRead: "Read customers", CustomersManage: "Manage customers", PeopleRead: "Read the people directory", PeopleManage: "Manage the people directory"}

type handler func(w http.ResponseWriter, r *http.Request) (any, error)

// answered is what a handler returns when it has written the answer itself.
type answered struct{}

// at makes a handler of a function that returns its answer, for people who
// hold right; "" needs none.
func (m *Module) at(right string, f handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if right != "" && !m.may(r, right) {
			platform.Error(w, 403, "This needs the "+labels[right]+" right")
			return
		}
		out, err := f(w, r)
		var no *refusal
		var pg *pgconn.PgError
		switch {
		case errors.As(err, &no):
			platform.Error(w, no.status, no.message)
		case errors.Is(err, pgx.ErrNoRows):
			platform.Error(w, 404, "Not found")
		case errors.As(err, &pg) && pg.Code == "23505":
			platform.Error(w, 409, "Someone added the same thing meanwhile. Load the page again")
		case err != nil:
			slog.ErrorContext(r.Context(), "Business: a request failed", "path", r.Pattern, "error", err)
			platform.Error(w, 500, "Something went wrong in WeManageIt")
		case out == nil:
			platform.JSON(w, 200, map[string]bool{"ok": true})
		case out != any(answered{}):
			platform.JSON(w, 200, out)
		}
	}
}

// Overview is what the person may do here, and what there is.
type Overview struct {
	// Customers and People are "", read or manage.
	Customers string `json:"customers"`
	People    string `json:"people"`
	// Work says that companies can be linked to organisations in Work.
	Work bool `json:"work"`
	// Owners are the people who can look after a company.
	Owners []Ref `json:"owners"`
}

// Ref names a record.
type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (m *Module) level(r *http.Request, read, manage string) string {
	switch {
	case m.may(r, manage):
		return "manage"
	case m.may(r, read):
		return "read"
	}
	return ""
}

func (m *Module) overview(_ http.ResponseWriter, r *http.Request) (any, error) {
	o := Overview{Customers: m.level(r, CustomersRead, CustomersManage), People: m.level(r, PeopleRead, PeopleManage), Work: m.work, Owners: []Ref{}}
	if o.Customers == "" {
		return o, nil
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,name FROM business_people WHERE tenant_id=$1 AND (left_on IS NULL OR left_on>=$2) ORDER BY lower(name),id LIMIT 5000`, owner(r.Context()), m.today())
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Ref])
	if list != nil {
		o.Owners = list
	}
	return o, err
}

func owner(ctx context.Context) int64 { return int64(tenant.Of(ctx)) }

func who(r *http.Request) string { return platform.CurrentUser(r).Username }

func (m *Module) today() string { return m.now().UTC().Format(time.DateOnly) }

// querier is a pool or a transaction.
type querier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

var uuidText = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// line is one line of text of at most n characters.
func line(label, s string, n int) (string, error) {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")), " ")
	if len([]rune(s)) > n {
		return "", bad("%s is at most %d characters", label, n)
	}
	return s, nil
}

// block is text that keeps its line breaks.
func block(label, s string, n int) (string, error) {
	s = strings.TrimSpace(strings.ToValidUTF8(strings.NewReplacer("\x00", "", "\r\n", "\n").Replace(s), ""))
	if len([]rune(s)) > n {
		return "", bad("%s is at most %d characters", label, n)
	}
	return s, nil
}

// tidy checks lines in place: label, value, most characters.
type tidy struct {
	label string
	value *string
	most  int
}

func tidyAll(list ...tidy) error {
	for _, t := range list {
		s, err := line(t.label, *t.value, t.most)
		if err != nil {
			return err
		}
		*t.value = s
	}
	return nil
}

func checkEmail(s string) error {
	if s == "" {
		return nil
	}
	if a, err := mail.ParseAddress(s); err != nil || a.Address != s {
		return bad("%s is not an email address", s)
	}
	return nil
}

// checkSite makes a website's address whole; https is meant when no scheme
// is named.
func checkSite(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || !strings.Contains(u.Hostname(), ".") || u.User != nil {
		return "", bad("The website is an address such as https://example.com")
	}
	return s, nil
}

func checkDay(label, s string) error {
	if s == "" {
		return nil
	}
	if d, err := time.Parse(time.DateOnly, s); err != nil || d.Year() < 1900 || d.Year() > 2200 {
		return bad("%s is a day such as 2027-01-31", label)
	}
	return nil
}

func number(r *http.Request, name string, usual, low, high int) (int, error) {
	s := r.URL.Query().Get(name)
	if s == "" {
		return usual, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < low || n > high {
		return 0, bad("%s is %d to %d", name, low, high)
	}
	return n, nil
}

// pattern finds text anywhere with ILIKE.
func pattern(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s) + "%"
}

func input[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var v T
	ok := platform.Decode(w, r, &v)
	return v, ok
}

// audit records a change with it: neither happens without the other.
func audit(ctx context.Context, tx pgx.Tx, r *http.Request, action, resource string, before, after any) error {
	return platform.AuditTx(ctx, tx, r, action, resource, "success", plain(before), plain(after))
}

func plain(v any) any {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return json.RawMessage(b)
}
