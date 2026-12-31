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
var Tables = []string{"business_people", "business_companies", "business_contacts", "business_links", "business_activities", "business_deals", "business_health", "business_settings",
	"business_states", "business_leads", "business_lead_form", "business_followups", "business_imports", "business_import_rows", "business_fields", "business_lists", "business_report_mail",
	"business_people_settings", "business_jobs", "business_private", "business_views", "business_documents", "business_leave", "business_leave_changes", "business_standins",
	"business_equipment", "business_equipment_log", "business_checklists", "business_hours", "business_sheets", "business_policies", "business_policy_texts", "business_policy_accepts", "business_news", "business_letters", "business_data_requests", "business_holds", "business_guests",
	"business_sales_settings", "business_spending_settings", "business_series", "business_services", "business_contracts", "business_quotes", "business_quote_talk", "business_parts", "business_orders", "business_part_log", "business_bills", "business_price_requests", "business_price_answers", "business_expenses", "business_files",
	"business_money_settings", "business_books", "business_books_signins", "business_books_refs", "business_books_bills", "business_invoices", "business_invoice_reminders", "business_invoice_pages", "business_centres", "business_rates", "business_projects", "business_budgets"}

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
CREATE TABLE IF NOT EXISTS business_links(
 company_id uuid NOT NULL REFERENCES business_companies(id) ON DELETE CASCADE, asset_id uuid NOT NULL,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(company_id,asset_id));
CREATE TABLE IF NOT EXISTS business_activities(
 id uuid PRIMARY KEY, company_id uuid NOT NULL REFERENCES business_companies(id) ON DELETE CASCADE, kind text NOT NULL CHECK(kind IN ('call','meeting','email','note')),
 contact_id uuid REFERENCES business_contacts(id) ON DELETE SET NULL, body text NOT NULL, happened_at timestamptz NOT NULL DEFAULT now(), revision integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_deals(
 id uuid PRIMARY KEY, company_id uuid NOT NULL REFERENCES business_companies(id) ON DELETE CASCADE, name text NOT NULL,
 stage text NOT NULL DEFAULT 'new' CHECK(stage IN ('new','talking','quote','agreed','lost')), value numeric(14,2) NOT NULL DEFAULT 0 CHECK(value>=0),
 per text NOT NULL DEFAULT 'month' CHECK(per IN ('month','year','once')), next_step text NOT NULL DEFAULT '', owner_id uuid REFERENCES business_people(id) ON DELETE SET NULL,
 notes text NOT NULL DEFAULT '', closed_at timestamptz, revision integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_health(
 company_id uuid NOT NULL REFERENCES business_companies(id) ON DELETE CASCADE, day date NOT NULL, score smallint NOT NULL, PRIMARY KEY(company_id,day));
CREATE TABLE IF NOT EXISTS business_settings(
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), currency text NOT NULL DEFAULT 'USD', weights jsonb NOT NULL DEFAULT '{}',
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
ALTER TABLE business_settings ADD COLUMN IF NOT EXISTS chances jsonb NOT NULL DEFAULT '{"new":10,"talking":30,"quote":60,"agreed":95}';
ALTER TABLE business_settings ADD COLUMN IF NOT EXISTS task_project text NOT NULL DEFAULT '';
ALTER TABLE business_deals ADD COLUMN IF NOT EXISTS expected_on date;
ALTER TABLE business_deals ADD COLUMN IF NOT EXISTS reached text[] NOT NULL DEFAULT '{}';
ALTER TABLE business_contacts ADD COLUMN IF NOT EXISTS news_at timestamptz;
CREATE TABLE IF NOT EXISTS business_states(
 company_id uuid NOT NULL REFERENCES business_companies(id) ON DELETE CASCADE, state text NOT NULL, since timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(company_id,state));
CREATE TABLE IF NOT EXISTS business_leads(
 id uuid PRIMARY KEY, name text NOT NULL, person text NOT NULL DEFAULT '', email text NOT NULL DEFAULT '', phone text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '',
 source text NOT NULL CHECK(source IN ('form','added')), news_at timestamptz, spam boolean NOT NULL DEFAULT false, owner_id uuid REFERENCES business_people(id) ON DELETE SET NULL,
 state text NOT NULL DEFAULT 'new' CHECK(state IN ('new','deal','unfit')), deal_id uuid REFERENCES business_deals(id) ON DELETE SET NULL, closed_at timestamptz,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_lead_form(
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), form_key text NOT NULL UNIQUE, is_open boolean NOT NULL DEFAULT false, title text NOT NULL, thanks text NOT NULL DEFAULT '',
 share text NOT NULL DEFAULT 'nobody' CHECK(share IN ('turns','rules','nobody')), people uuid[] NOT NULL DEFAULT '{}', rules jsonb NOT NULL DEFAULT '[]', last_person uuid, keep_days integer NOT NULL DEFAULT 90,
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_followups(
 issue_id uuid PRIMARY KEY, company_id uuid NOT NULL REFERENCES business_companies(id) ON DELETE CASCADE, kind text NOT NULL CHECK(kind IN ('call','meeting','task')),
 at timestamptz NOT NULL, remind_at timestamptz, reminded_at timestamptz, done_at timestamptz,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_imports(
 id uuid PRIMARY KEY, kind text NOT NULL, name text NOT NULL DEFAULT '', created integer NOT NULL, updated integer NOT NULL,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), undone_at timestamptz, undone_by text NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS business_import_rows(
 import_id uuid NOT NULL REFERENCES business_imports(id) ON DELETE CASCADE, record_id uuid NOT NULL, revision integer NOT NULL, before jsonb, PRIMARY KEY(import_id,record_id));
CREATE TABLE IF NOT EXISTS business_fields(
 id uuid PRIMARY KEY, target text NOT NULL CHECK(target IN ('company','contact','deal','person')), name text NOT NULL,
 kind text NOT NULL CHECK(kind IN ('text','number','date','yesno','one','many','link','person')), choices jsonb NOT NULL DEFAULT '[]', in_table boolean NOT NULL DEFAULT false, required boolean NOT NULL DEFAULT false,
 revision integer NOT NULL DEFAULT 1, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_lists(
 id uuid PRIMARY KEY, name text NOT NULL, query text NOT NULL DEFAULT '', owner text NOT NULL DEFAULT '', revision integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_report_mail(
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), account text NOT NULL, every text NOT NULL CHECK(every IN ('week','month')), at text NOT NULL, zone text NOT NULL,
 everyone boolean NOT NULL DEFAULT false, next_at timestamptz NOT NULL, created_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
ALTER TABLE business_companies ADD COLUMN IF NOT EXISTS fields jsonb NOT NULL DEFAULT '{}';
ALTER TABLE business_companies ADD COLUMN IF NOT EXISTS billing jsonb NOT NULL DEFAULT '{}';
ALTER TABLE business_contacts ADD COLUMN IF NOT EXISTS fields jsonb NOT NULL DEFAULT '{}';
ALTER TABLE business_deals ADD COLUMN IF NOT EXISTS fields jsonb NOT NULL DEFAULT '{}';
ALTER TABLE business_people ADD COLUMN IF NOT EXISTS fields jsonb NOT NULL DEFAULT '{}';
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
CREATE INDEX IF NOT EXISTS business_links_asset ON business_links(asset_id);
CREATE INDEX IF NOT EXISTS business_activities_company ON business_activities(company_id,happened_at DESC);
CREATE INDEX IF NOT EXISTS business_deals_company ON business_deals(company_id);
CREATE INDEX IF NOT EXISTS business_deals_stage ON business_deals(tenant_id,stage);
CREATE UNIQUE INDEX IF NOT EXISTS business_settings_one ON business_settings(tenant_id);
CREATE UNIQUE INDEX IF NOT EXISTS business_lead_form_one ON business_lead_form(tenant_id);
CREATE INDEX IF NOT EXISTS business_leads_state ON business_leads(tenant_id,state,created_at DESC);
CREATE INDEX IF NOT EXISTS business_followups_company ON business_followups(company_id);
CREATE INDEX IF NOT EXISTS business_followups_remind ON business_followups(remind_at) WHERE reminded_at IS NULL AND done_at IS NULL;
CREATE INDEX IF NOT EXISTS business_imports_at ON business_imports(tenant_id,created_at DESC);
CREATE INDEX IF NOT EXISTS business_fields_target ON business_fields(tenant_id,target);
CREATE INDEX IF NOT EXISTS business_lists_owner ON business_lists(tenant_id,owner);
CREATE UNIQUE INDEX IF NOT EXISTS business_report_mail_one ON business_report_mail(tenant_id,account);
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
	// Assets are those of the inventory's assets that the request's person
	// may see.
	Assets func(r *http.Request, ids []string) ([]Asset, error)
	// Incidents answers with a page of the incidents of these assets and of
	// what runs on them, as far as the request's person may read them.
	Incidents http.HandlerFunc
	// Signals is what WeManageIt measures about companies, by company.
	Signals func(ctx context.Context, companies []string) (map[string]Signals, error)

	// Playbooks are the Flows that start on Business's events.
	Playbooks func(ctx context.Context) ([]Playbook, error)
	// Event starts the Flows that listen, or only flow, and says how many.
	Event func(ctx context.Context, event, company, flow string, data map[string]any) int
	// Tell sends someone's account a note, with their own preferences.
	Tell func(ctx context.Context, account string, n Note) error
	// API answers WeManageIt's own API as the request's person: follow-ups
	// are made, moved and finished in Work with the rights they have there.
	API http.Handler
	// Calendar makes and reads private calendar addresses; nil without them.
	Calendar *Calendar
	// Support is what Work measured about the requests of companies, in
	// each of the periods; all says every company.
	Support func(ctx context.Context, companies []string, periods []Period) (SupportNumbers, error)
	// Can says whether an account holds a right, now.
	Can func(ctx context.Context, account, right string) bool
	// Mail sends an email with a file, and HasMail says that it can.
	Mail    func(ctx context.Context, to, subject, body, name string, file []byte) error
	HasMail func(ctx context.Context) bool
	// TaxURL and TaxClient stand in for the EU's service in tests.
	TaxURL    string
	TaxClient *http.Client
	// Vault seals private details, pay and documents.
	Vault *platform.Vault
	// Away records an absence in Work, and Back takes it away again.
	Away func(ctx context.Context, tx pgx.Tx, account, name, from, until, by string) (string, error)
	Back func(ctx context.Context, tx pgx.Tx, id string) error
	// Accounts switches the accounts of people on and off.
	Accounts *Accounts
	// Hours are the minutes people logged on work, by day and company.
	Hours func(ctx context.Context, accounts []string, from, until string) ([]Logged, error)
	// Worked are the minutes logged for companies in a time, by company.
	Worked func(ctx context.Context, companies []string, from, until string) (map[string]int, error)
	// Devices are assets of the inventory that can be handed out, as far as
	// the request's person may see them.
	Devices func(r *http.Request) ([]Device, error)
	// Base is WeManageIt's public address, or empty.
	Base func(ctx context.Context) string
	// ActiveUser is an account that may sign in now: whoever connects the
	// accounting system comes back from it without a page of WeManageIt.
	ActiveUser func(ctx context.Context, id string) (platform.User, bool)
	// BooksClient stands in for the accounting systems in tests.
	BooksClient *http.Client
	booksPlaces map[string]booksPlaces
	// Effort is the time logged in Work, all of it or that of some projects,
	// and WorkProjects are Work's projects.
	Effort       func(ctx context.Context, from, until string, projects []string) ([]Effort, error)
	WorkProjects func(ctx context.Context) ([]Ref, error)
	// ServerCosts is what everything in Costs came to in a month, in a
	// currency.
	ServerCosts func(ctx context.Context, month time.Time, currency string) (ServerCosts, error)

	work   bool
	now    func() time.Time
	visits visits
}

// Note is a note to one person.
type Note struct{ Type, Title, Body, Link string }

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
		if _, err := tx.Exec(ctx, schema+staffSchema+moneySchema+booksSchema); err != nil {
			return err
		}
		for _, t := range Tables {
			if err := tenancy.Own(ctx, tx, t); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, indexes+staffIndexes+moneyIndexes+booksIndexes)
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
	mux.HandleFunc("POST /api/business/companies/bulk", m.at(CustomersManage, m.bulkCompanies))
	mux.HandleFunc("POST /api/business/companies/{id}/tax-check", m.at(CustomersManage, m.checkTax))
	mux.HandleFunc("GET /api/business/fields", m.at("", m.listFields))
	mux.HandleFunc("POST /api/business/fields", m.at("", m.saveField))
	mux.HandleFunc("PUT /api/business/fields/{field}", m.at("", m.saveField))
	mux.HandleFunc("DELETE /api/business/fields/{field}", m.at("", m.deleteField))
	mux.HandleFunc("GET /api/business/lists", m.at(CustomersRead, m.listLists))
	mux.HandleFunc("POST /api/business/lists", m.at(CustomersRead, m.saveList))
	mux.HandleFunc("PUT /api/business/lists/{list}", m.at(CustomersRead, m.saveList))
	mux.HandleFunc("DELETE /api/business/lists/{list}", m.at(CustomersRead, m.deleteList))
	mux.HandleFunc("GET /api/business/reports", m.at("", m.readReports))
	mux.HandleFunc("GET /api/business/reports.csv", m.at("", m.csvReports))
	mux.HandleFunc("GET /api/business/reports/mail", m.at("", m.readReportMail))
	mux.HandleFunc("PUT /api/business/reports/mail", m.at("", m.saveReportMail))
	mux.HandleFunc("GET /api/business/export", m.at("", m.exportCounts))
	mux.HandleFunc("POST /api/business/export", m.at("", m.export))
	mux.HandleFunc("GET /api/business/companies/{id}", m.at(CustomersRead, m.readCompany))
	mux.HandleFunc("PUT /api/business/companies/{id}", m.at(CustomersManage, m.saveCompany))
	mux.HandleFunc("DELETE /api/business/companies/{id}", m.at(CustomersManage, m.deleteCompany))
	mux.HandleFunc("PUT /api/business/companies/{id}/archived", m.at(CustomersManage, m.archiveCompany))
	mux.HandleFunc("POST /api/business/companies/{id}/contacts", m.at(CustomersManage, m.saveContact))
	mux.HandleFunc("POST /api/business/contacts/import", m.at(CustomersManage, m.importing(importContacts)))
	mux.HandleFunc("PUT /api/business/contacts/{contact}", m.at(CustomersManage, m.saveContact))
	mux.HandleFunc("DELETE /api/business/contacts/{contact}", m.at(CustomersManage, m.deleteContact))
	mux.HandleFunc("GET /api/business/companies/{id}/links", m.at(CustomersRead, m.listLinks))
	mux.HandleFunc("PUT /api/business/companies/{id}/links/{asset}", m.at(CustomersManage, m.addLink))
	mux.HandleFunc("DELETE /api/business/companies/{id}/links/{asset}", m.at(CustomersManage, m.removeLink))
	mux.HandleFunc("GET /api/business/companies/{id}/activities", m.at(CustomersRead, m.listActivities))
	mux.HandleFunc("POST /api/business/companies/{id}/activities", m.at(CustomersManage, m.saveActivity))
	mux.HandleFunc("PUT /api/business/activities/{activity}", m.at(CustomersManage, m.saveActivity))
	mux.HandleFunc("DELETE /api/business/activities/{activity}", m.at(CustomersManage, m.deleteActivity))
	mux.HandleFunc("GET /api/business/incidents", m.at(CustomersRead, m.incidents))
	mux.HandleFunc("GET /api/business/links", m.at(CustomersRead, m.allLinks))
	mux.HandleFunc("GET /api/business/deals", m.at(CustomersRead, m.listDeals))
	mux.HandleFunc("POST /api/business/deals", m.at(CustomersManage, m.saveDeal))
	mux.HandleFunc("PUT /api/business/deals/{deal}", m.at(CustomersManage, m.saveDeal))
	mux.HandleFunc("DELETE /api/business/deals/{deal}", m.at(CustomersManage, m.deleteDeal))
	mux.HandleFunc("GET /api/business/health", m.at(CustomersRead, m.listHealth))
	mux.HandleFunc("GET /api/business/settings", m.at(CustomersRead, m.readSettings))
	mux.HandleFunc("PUT /api/business/settings", m.at(CustomersManage, m.saveSettings))
	mux.HandleFunc("GET /api/business/playbooks", m.at(CustomersRead, m.listPlaybooks))
	mux.HandleFunc("POST /api/business/companies/{id}/playbooks/{playbook}", m.at(CustomersManage, m.startPlaybook))
	mux.HandleFunc("GET /api/business/leads", m.at(CustomersRead, m.listLeads))
	mux.HandleFunc("POST /api/business/leads", m.at(CustomersManage, m.addLead))
	mux.HandleFunc("PUT /api/business/leads/{lead}", m.at(CustomersManage, m.changeLead))
	mux.HandleFunc("DELETE /api/business/leads/{lead}", m.at(CustomersManage, m.deleteLead))
	mux.HandleFunc("POST /api/business/leads/{lead}/deal", m.at(CustomersManage, m.leadToDeal))
	mux.HandleFunc("GET /api/business/lead-form", m.at(CustomersRead, m.readLeadForm))
	mux.HandleFunc("PUT /api/business/lead-form", m.at(CustomersManage, m.saveLeadForm))
	mux.HandleFunc("GET /api/business/follow-ups", m.at(CustomersRead, m.listFollowUps))
	mux.HandleFunc("POST /api/business/follow-ups", m.at(CustomersManage, m.addFollowUp))
	mux.HandleFunc("PUT /api/business/follow-ups/{issue}", m.at(CustomersManage, m.moveFollowUp))
	mux.HandleFunc("POST /api/business/follow-ups/{issue}/done", m.at(CustomersManage, m.finishFollowUp))
	mux.HandleFunc("GET /api/business/calendar", m.at("", m.calendarStatus))
	mux.HandleFunc("POST /api/business/calendar", m.at("", m.makeCalendar))
	mux.HandleFunc("GET /api/business/imports", m.at("", m.listImports))
	mux.HandleFunc("GET /api/business/imports/{import}", m.at("", m.readImport))
	mux.HandleFunc("POST /api/business/imports/{import}/undo", m.at("", m.undoImport))
	mux.HandleFunc("GET /api/business/people", m.at(PeopleRead, m.listPeople))
	mux.HandleFunc("POST /api/business/people", m.at(PeopleManage, m.savePerson))
	mux.HandleFunc("POST /api/business/people/import", m.at(PeopleManage, m.importing(importPeople)))
	mux.HandleFunc("GET /api/business/people/accounts", m.at(PeopleManage, m.listAccounts))
	mux.HandleFunc("POST /api/business/people/accounts", m.at(PeopleManage, m.addAccounts))
	mux.HandleFunc("PUT /api/business/people/{id}", m.at(PeopleManage, m.savePerson))
	mux.HandleFunc("DELETE /api/business/people/{id}", m.at(PeopleManage, m.deletePerson))
	mux.HandleFunc("GET /api/business/people/settings", m.at(PeopleRead, m.readPeopleSettings))
	mux.HandleFunc("PUT /api/business/people/settings", m.at(PeopleManage, m.savePeopleSettings))
	mux.HandleFunc("GET /api/business/people/documents", m.at(HRRecords, m.listEnding))
	mux.HandleFunc("GET /api/business/people/{id}/jobs", m.at(PeopleRead, m.listJobs))
	mux.HandleFunc("POST /api/business/people/{id}/jobs", m.at(PeopleManage, m.saveJob))
	mux.HandleFunc("POST /api/business/people/{id}/private/open", m.at(HRRecords, m.openPrivate))
	mux.HandleFunc("PUT /api/business/people/{id}/private", m.at(HRRecords, m.savePrivate))
	mux.HandleFunc("POST /api/business/people/{id}/private/bank", m.at(HRRecords, m.answerBank))
	mux.HandleFunc("GET /api/business/people/{id}/private/views", m.at(HRRecords, m.listViews))
	mux.HandleFunc("GET /api/business/people/{id}/documents", m.at(HRRecords, m.listDocuments))
	mux.HandleFunc("POST /api/business/people/{id}/documents", m.at(HRRecords, m.saveDocument))
	mux.HandleFunc("PUT /api/business/jobs/{job}", m.at(PeopleManage, m.saveJob))
	mux.HandleFunc("DELETE /api/business/jobs/{job}", m.at(PeopleManage, m.deleteJob))
	mux.HandleFunc("PUT /api/business/documents/{document}", m.at(HRRecords, m.saveDocument))
	mux.HandleFunc("DELETE /api/business/documents/{document}", m.at(HRRecords, m.deleteDocument))
	mux.HandleFunc("GET /api/business/documents/{document}/file", m.at("", m.sendDocument))
	mux.HandleFunc("POST /api/business/documents/{document}/sign", m.at("", m.signDocument))
	mux.HandleFunc("GET /api/business/checklists", m.at("", m.listChecklists))
	mux.HandleFunc("POST /api/business/checklists", m.at(PeopleManage, m.startChecklist))
	mux.HandleFunc("PUT /api/business/checklists/{checklist}", m.at(PeopleManage, m.saveChecklist))
	mux.HandleFunc("DELETE /api/business/checklists/{checklist}", m.at(PeopleManage, m.closeChecklist))
	mux.HandleFunc("POST /api/business/checklists/{checklist}/steps/{step}", m.at("", m.tickStep))
	mux.HandleFunc("GET /api/business/equipment", m.at("", m.listEquipment))
	mux.HandleFunc("POST /api/business/equipment", m.at(PeopleManage, m.saveEquipment))
	mux.HandleFunc("GET /api/business/equipment/devices", m.at(PeopleManage, m.listDevices))
	mux.HandleFunc("GET /api/business/equipment/{item}", m.at(PeopleManage, m.readEquipment))
	mux.HandleFunc("PUT /api/business/equipment/{item}", m.at(PeopleManage, m.saveEquipment))
	mux.HandleFunc("DELETE /api/business/equipment/{item}", m.at(PeopleManage, m.deleteEquipment))
	mux.HandleFunc("POST /api/business/equipment/{item}/hand", m.at(PeopleManage, m.handEquipment))
	mux.HandleFunc("POST /api/business/equipment/{item}/return", m.at(PeopleManage, m.returnEquipment))
	mux.HandleFunc("POST /api/business/equipment/{item}/confirm", m.at("", m.confirmEquipment))
	mux.HandleFunc("GET /api/business/time", m.at("", m.readTime))
	mux.HandleFunc("GET /api/business/time/team", m.at("", m.teamTime))
	mux.HandleFunc("POST /api/business/time/hours", m.at("", m.addHours))
	mux.HandleFunc("DELETE /api/business/time/hours/{hours}", m.at("", m.deleteHours))
	mux.HandleFunc("POST /api/business/time/{week}/send", m.at("", m.sendSheet))
	mux.HandleFunc("POST /api/business/time/{week}/answer", m.at("", m.answerSheet))
	mux.HandleFunc("GET /api/business/time/payroll.csv", m.at(PeopleManage, m.payroll))
	mux.HandleFunc("GET /api/business/policies", m.at("", m.listPolicies))
	mux.HandleFunc("POST /api/business/policies", m.at(PeopleManage, m.savePolicy))
	mux.HandleFunc("GET /api/business/policies/{policy}", m.at("", m.readPolicy))
	mux.HandleFunc("PUT /api/business/policies/{policy}", m.at(PeopleManage, m.savePolicy))
	mux.HandleFunc("DELETE /api/business/policies/{policy}", m.at(PeopleManage, m.archivePolicy))
	mux.HandleFunc("POST /api/business/policies/{policy}/accept", m.at("", m.acceptPolicy))
	mux.HandleFunc("POST /api/business/policies/{policy}/remind", m.at(PeopleManage, m.remindPolicy))
	mux.HandleFunc("GET /api/business/news", m.at("", m.listNews))
	mux.HandleFunc("POST /api/business/news", m.at(PeopleManage, m.saveNews))
	mux.HandleFunc("PUT /api/business/news/{news}", m.at(PeopleManage, m.saveNews))
	mux.HandleFunc("DELETE /api/business/news/{news}", m.at(PeopleManage, m.deleteNews))
	mux.HandleFunc("GET /api/business/letters", m.at(HRRecords, m.listLetters))
	mux.HandleFunc("POST /api/business/letters", m.at(HRRecords, m.saveLetter))
	mux.HandleFunc("PUT /api/business/letters/{letter}", m.at(HRRecords, m.saveLetter))
	mux.HandleFunc("DELETE /api/business/letters/{letter}", m.at(HRRecords, m.deleteLetter))
	mux.HandleFunc("POST /api/business/people/{id}/letters/{letter}/preview", m.at(HRRecords, m.previewLetter))
	mux.HandleFunc("POST /api/business/people/{id}/letters", m.at(HRRecords, m.writeLetter))
	mux.HandleFunc("GET /api/business/personal-data", m.at(HRRecords, m.readPersonalData))
	mux.HandleFunc("POST /api/business/personal-data/requests", m.at(HRRecords, m.addDataRequest))
	mux.HandleFunc("POST /api/business/personal-data/requests/{request}/finish", m.at(HRRecords, m.finishDataRequest))
	mux.HandleFunc("GET /api/business/people/{id}/copy", m.at(HRRecords, m.copyPerson))
	mux.HandleFunc("PUT /api/business/people/{id}/hold", m.at(HRRecords, m.saveHold))
	mux.HandleFunc("POST /api/business/people/{id}/guest", m.at(HRRecords, m.inviteGuest))
	mux.HandleFunc("DELETE /api/business/people/{id}/guest", m.at(HRRecords, m.endGuest))
	mux.HandleFunc("GET /api/business/me", m.at("", m.readMe))
	mux.HandleFunc("GET /api/business/me/private", m.at("", m.readMyPrivate))
	mux.HandleFunc("PUT /api/business/me/private", m.at("", m.saveMyPrivate))
	mux.HandleFunc("GET /api/business/me/stand-in", m.at("", m.readStandIn))
	mux.HandleFunc("PUT /api/business/me/stand-in", m.at("", m.saveStandIn))
	mux.HandleFunc("GET /api/business/me/team/{id}", m.at("", m.readManaged))
	mux.HandleFunc("GET /api/business/leave", m.at("", m.readLeave))
	mux.HandleFunc("POST /api/business/leave", m.at("", m.askLeave))
	mux.HandleFunc("POST /api/business/leave/check", m.at("", m.checkLeave))
	mux.HandleFunc("GET /api/business/leave/calendar", m.at("", m.leaveCalendar))
	mux.HandleFunc("GET /api/business/leave/waiting", m.at("", m.waitingLeave))
	mux.HandleFunc("POST /api/business/leave/changes", m.at(PeopleManage, m.changeLeave))
	mux.HandleFunc("POST /api/business/leave/{leave}/answer", m.at("", m.decideLeave))
	mux.HandleFunc("POST /api/business/leave/{leave}/cancel", m.at("", m.cancelLeave))
	mux.HandleFunc("GET /api/business/services", m.at(ContractsRead, m.listServices))
	mux.HandleFunc("POST /api/business/services", m.at(ContractsManage, m.saveService))
	mux.HandleFunc("PUT /api/business/services/{service}", m.at(ContractsManage, m.saveService))
	mux.HandleFunc("DELETE /api/business/services/{service}", m.at(ContractsManage, m.archiveService))
	mux.HandleFunc("GET /api/business/contracts", m.at(ContractsRead, m.listContracts))
	mux.HandleFunc("POST /api/business/contracts", m.at(ContractsManage, m.saveContract))
	mux.HandleFunc("GET /api/business/contracts/{contract}", m.at(ContractsRead, m.readContract))
	mux.HandleFunc("PUT /api/business/contracts/{contract}", m.at(ContractsManage, m.saveContract))
	mux.HandleFunc("DELETE /api/business/contracts/{contract}", m.at(ContractsManage, m.deleteContract))
	mux.HandleFunc("POST /api/business/contracts/{contract}/files", m.at(ContractsManage, m.addRecordFile("contract_id", "contract", func(ctx context.Context, tx pgx.Tx, _ *http.Request, id string) (string, error) {
		c, err := m.contract(ctx, tx, id)
		return c.Company + "/" + c.Name, err
	})))
	mux.HandleFunc("GET /api/business/quotes", m.at(ContractsRead, m.listQuotes))
	mux.HandleFunc("POST /api/business/quotes", m.at(ContractsManage, m.saveQuote))
	mux.HandleFunc("GET /api/business/quotes/settings", m.at(ContractsRead, m.readSalesSettings))
	mux.HandleFunc("PUT /api/business/quotes/settings", m.at(ContractsManage, m.saveSalesSettings))
	mux.HandleFunc("GET /api/business/quotes/{quote}", m.at("", m.readQuote))
	mux.HandleFunc("PUT /api/business/quotes/{quote}", m.at(ContractsManage, m.saveQuote))
	mux.HandleFunc("DELETE /api/business/quotes/{quote}", m.at(ContractsManage, m.deleteQuote))
	mux.HandleFunc("POST /api/business/quotes/{quote}/copy", m.at(ContractsManage, m.copyQuote))
	mux.HandleFunc("POST /api/business/quotes/{quote}/ask", m.at(ContractsManage, m.askQuote))
	mux.HandleFunc("POST /api/business/quotes/{quote}/answer", m.at("", m.answerQuote))
	mux.HandleFunc("POST /api/business/quotes/{quote}/send", m.at(ContractsManage, m.sendQuote))
	mux.HandleFunc("POST /api/business/quotes/{quote}/close", m.at(ContractsManage, m.closeQuote))
	mux.HandleFunc("POST /api/business/quotes/{quote}/reply", m.at(ContractsManage, m.replyQuote))
	mux.HandleFunc("GET /api/business/quotes/{quote}/pdf", m.at(ContractsRead, m.quotePDF))
	mux.HandleFunc("GET /api/business/spending", m.at("", m.readSpending))
	mux.HandleFunc("PUT /api/business/spending", m.at(PurchasingManage, m.saveSpending))
	mux.HandleFunc("GET /api/business/orders", m.at("", m.listOrders))
	mux.HandleFunc("POST /api/business/orders", m.at("", m.saveOrder))
	mux.HandleFunc("PUT /api/business/orders/{order}", m.at("", m.saveOrder))
	mux.HandleFunc("POST /api/business/orders/{order}/answer", m.at("", m.answerOrder))
	mux.HandleFunc("POST /api/business/orders/{order}/place", m.at(PurchasingManage, m.placeOrder))
	mux.HandleFunc("POST /api/business/orders/{order}/receive", m.at(PurchasingManage, m.receiveOrder))
	mux.HandleFunc("POST /api/business/orders/{order}/cancel", m.at("", m.cancelOrder))
	mux.HandleFunc("GET /api/business/orders/{order}/pdf", m.at(PurchasingRead, m.orderPDF))
	mux.HandleFunc("GET /api/business/suppliers", m.at(PurchasingRead, m.listSuppliers))
	mux.HandleFunc("GET /api/business/bills", m.at(PurchasingRead, m.listBills))
	mux.HandleFunc("POST /api/business/bills", m.at(PurchasingManage, m.saveBill))
	mux.HandleFunc("PUT /api/business/bills/{bill}", m.at(PurchasingManage, m.saveBill))
	mux.HandleFunc("POST /api/business/bills/{bill}/answer", m.at(PurchasingManage, m.answerBill))
	mux.HandleFunc("POST /api/business/bills/{bill}/files", m.at(PurchasingManage, m.addRecordFile("bill_id", "bill", func(ctx context.Context, tx pgx.Tx, _ *http.Request, id string) (string, error) {
		b, err := m.bill(ctx, tx, id, "")
		return b.Supplier + "/" + b.Number, err
	})))
	mux.HandleFunc("GET /api/business/price-requests", m.at(PurchasingRead, m.listPriceRequests))
	mux.HandleFunc("POST /api/business/price-requests", m.at(PurchasingManage, m.askPrices))
	mux.HandleFunc("POST /api/business/price-requests/{request}/prices", m.at(PurchasingManage, m.typePrices))
	mux.HandleFunc("POST /api/business/price-requests/{request}/order", m.at(PurchasingManage, m.orderPrices))
	mux.HandleFunc("POST /api/business/price-requests/{request}/close", m.at(PurchasingManage, m.closePrices))
	mux.HandleFunc("GET /api/business/parts", m.at(PurchasingRead, m.listParts))
	mux.HandleFunc("POST /api/business/parts", m.at(PurchasingManage, m.savePart))
	mux.HandleFunc("POST /api/business/parts/count", m.at(PurchasingManage, m.countParts))
	mux.HandleFunc("GET /api/business/parts/{part}", m.at(PurchasingRead, m.readPart))
	mux.HandleFunc("PUT /api/business/parts/{part}", m.at(PurchasingManage, m.savePart))
	mux.HandleFunc("DELETE /api/business/parts/{part}", m.at(PurchasingManage, m.archivePart))
	mux.HandleFunc("POST /api/business/parts/{part}/use", m.at(PurchasingManage, m.usePart))
	mux.HandleFunc("GET /api/business/expenses", m.at("", m.listExpenses))
	mux.HandleFunc("POST /api/business/expenses", m.at("", m.saveExpense))
	mux.HandleFunc("GET /api/business/expenses.csv", m.at(PurchasingManage, m.csvExpenses))
	mux.HandleFunc("POST /api/business/expenses/paid", m.at(PurchasingManage, m.payExpenses))
	mux.HandleFunc("PUT /api/business/expenses/{expense}", m.at("", m.saveExpense))
	mux.HandleFunc("DELETE /api/business/expenses/{expense}", m.at("", m.deleteExpense))
	mux.HandleFunc("POST /api/business/expenses/{expense}/answer", m.at("", m.answerExpense))
	mux.HandleFunc("GET /api/business/books", m.at(MoneyRead, m.readBooks))
	mux.HandleFunc("PUT /api/business/books/settings", m.at(MoneyManage, m.saveMoneySettings))
	mux.HandleFunc("PUT /api/business/books/app", m.at(MoneyManage, m.saveBooksApp))
	mux.HandleFunc("POST /api/business/books/sign-in", m.at(MoneyManage, m.startBooks))
	mux.HandleFunc("GET /api/business/books/choices", m.at(MoneyManage, m.readBooksChoices))
	mux.HandleFunc("DELETE /api/business/books", m.at(MoneyManage, m.disconnectBooks))
	mux.HandleFunc("GET /api/business/invoices", m.at(MoneyRead, m.listInvoices))
	mux.HandleFunc("GET /api/business/invoices.csv", m.at(MoneyRead, m.csvInvoices))
	mux.HandleFunc("GET /api/business/invoices/drafts", m.at(MoneyRead, m.listDrafts))
	mux.HandleFunc("PUT /api/business/invoices/drafts", m.at(MoneyManage, m.saveDraft))
	mux.HandleFunc("POST /api/business/invoices/send", m.at(MoneyManage, m.sendInvoices))
	mux.HandleFunc("POST /api/business/invoices/read", m.at(MoneyManage, m.readNow))
	mux.HandleFunc("DELETE /api/business/invoices/{invoice}", m.at(MoneyManage, m.resetDraft))
	mux.HandleFunc("PUT /api/business/invoices/{invoice}/paid", m.at(MoneyManage, m.markInvoice))
	mux.HandleFunc("GET /api/business/invoices/{invoice}/reminder", m.at(MoneyManage, m.readReminder))
	mux.HandleFunc("POST /api/business/invoices/{invoice}/reminder", m.at(MoneyManage, m.sendReminder))
	mux.HandleFunc("GET /api/business/companies/{id}/invoice-page", m.at(MoneyManage, m.readInvoicePage))
	mux.HandleFunc("POST /api/business/companies/{id}/invoice-page", m.at(MoneyManage, m.makeInvoicePage))
	mux.HandleFunc("DELETE /api/business/companies/{id}/invoice-page", m.at(MoneyManage, m.endInvoicePage))
	mux.HandleFunc("GET /api/business/margin", m.at(MoneyRead, m.readCompanyMargins))
	mux.HandleFunc("GET /api/business/projects", m.at(MoneyRead, m.readProjects))
	mux.HandleFunc("PUT /api/business/projects/{project}", m.at(MoneyManage, m.saveProject))
	mux.HandleFunc("GET /api/business/centres", m.at(MoneyRead, m.readCentres))
	mux.HandleFunc("POST /api/business/centres", m.at(MoneyManage, m.saveCentre))
	mux.HandleFunc("PUT /api/business/centres/{centre}", m.at(MoneyManage, m.saveCentre))
	mux.HandleFunc("DELETE /api/business/centres/{centre}", m.at(MoneyManage, m.archiveCentre))
	mux.HandleFunc("GET /api/business/rates", m.at(MoneyRead, m.readRates))
	mux.HandleFunc("PUT /api/business/rates", m.at(MoneyManage, m.saveRates))
	mux.HandleFunc("GET /api/business/budgets", m.at(MoneyRead, m.readBudgets))
	mux.HandleFunc("POST /api/business/budgets", m.at(MoneyManage, m.saveBudget))
	mux.HandleFunc("PUT /api/business/budgets/{budget}", m.at(MoneyManage, m.saveBudget))
	mux.HandleFunc("DELETE /api/business/budgets/{budget}", m.at(MoneyManage, m.archiveBudget))
	mux.HandleFunc("GET /api/business/files/{file}", m.at("", m.sendRecordFile))
	mux.HandleFunc("DELETE /api/business/files/{file}", m.at("", m.deleteRecordFile))
}

// RegisterPublic adds what needs no session: the lead form, and the
// calendar address, whose token is its key. The form is outside /api, whose
// browser protection refuses what a form on another site sends.
func (m *Module) RegisterPublic(mux *http.ServeMux) {
	mux.HandleFunc("GET /public/leads/{key}", m.leadPage)
	mux.HandleFunc("POST /public/leads/{key}", m.takeLead)
	mux.HandleFunc("GET /api/business/follow-ups.ics", m.icsFeed)
	mux.HandleFunc("GET /api/business/leave.ics", m.leaveFeed)
	mux.HandleFunc("GET /public/start/{key}", m.guestPage)
	mux.HandleFunc("POST /public/start/{key}", m.guestSend)
	mux.HandleFunc("GET /public/start/{key}/{document}", m.guestDocument)
	mux.HandleFunc("GET /public/quote/{key}", m.quoteOpen)
	mux.HandleFunc("POST /public/quote/{key}", m.quoteAnswer)
	mux.HandleFunc("GET /public/quote/{key}/pdf", m.quoteOpenPDF)
	mux.HandleFunc("GET /public/prices/{key}", m.pricePage)
	mux.HandleFunc("GET /public/invoices/{key}", m.invoicesOpen)
	mux.HandleFunc("GET "+booksPath, m.booksReturn)
	mux.HandleFunc("POST /public/prices/{key}", m.pricePage)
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
	if right == HRRecords { // separated: being an administrator is not enough
		return m.holds(r, right)
	}
	if platform.CurrentUser(r).Role == "admin" || m.holds(r, right) {
		return true
	}
	switch right {
	case CustomersRead:
		return m.holds(r, CustomersManage)
	case PeopleRead:
		return m.holds(r, PeopleManage)
	case ContractsRead:
		return m.holds(r, ContractsManage)
	case PurchasingRead:
		return m.holds(r, PurchasingManage)
	case MoneyRead:
		return m.holds(r, MoneyManage)
	}
	return false
}

func (m *Module) holds(r *http.Request, right string) bool {
	return m.HoldsRight != nil && m.HoldsRight(r, right)
}

var labels = map[string]string{CustomersRead: "Read customers", CustomersManage: "Manage customers", PeopleRead: "Read the people directory", PeopleManage: "Manage the people directory", HRRecords: "HR records",
	ContractsRead: "Read contracts and quotes", ContractsManage: "Manage contracts and quotes", PurchasingRead: "Read purchasing", PurchasingManage: "Manage purchasing",
	MoneyRead: "Read invoices, margin and budgets", MoneyManage: "Manage invoices, margin and budgets"}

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
		switch {
		case errors.As(err, &no):
			platform.Error(w, no.status, no.message)
		case errors.Is(err, pgx.ErrNoRows):
			platform.Error(w, 404, "Not found")
		case unique(err):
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
	// Contracts are the catalogue, contracts and quotes, and Purchasing is
	// purchases, bills, stock and everyone's expenses; the same levels.
	Contracts  string `json:"contracts"`
	Purchasing string `json:"purchasing"`
	// Money is invoices, margin and budgets; the same levels.
	Money string `json:"money"`
	// Work says that companies can be linked to organisations in Work.
	Work bool `json:"work"`
	// Owners are the people who can look after a company.
	Owners []Owner `json:"owners"`
	// Build says that they may make and change playbooks, which are Flows.
	Build bool `json:"build"`
	// HR says that they may open private details, pay and documents.
	HR bool `json:"hr"`
	// Self is the reader in the directory, or empty; Leads says that others
	// report to them, or that they stand in for someone.
	Self  string `json:"self"`
	Leads bool   `json:"leads"`
}

// Owner is someone who can look after a company; Account is their account's
// ID, or empty.
type Owner struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Account string `json:"account"`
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
	o := Overview{Customers: m.level(r, CustomersRead, CustomersManage), People: m.level(r, PeopleRead, PeopleManage), Work: m.work, Owners: []Owner{}, Build: m.Playbooks != nil && m.work && platform.CurrentUser(r).Role == "admin"}
	o.HR = m.may(r, HRRecords)
	o.Contracts, o.Purchasing = m.level(r, ContractsRead, ContractsManage), m.level(r, PurchasingRead, PurchasingManage)
	o.Money = m.level(r, MoneyRead, MoneyManage)
	err := m.DB.QueryRow(r.Context(), `SELECT p.id::text,EXISTS(SELECT 1 FROM business_people b WHERE b.manager_id=p.id) OR EXISTS(SELECT 1 FROM business_standins s WHERE s.standin_id=p.id AND $3::date BETWEEN s.from_on AND s.until_on) FROM business_people p WHERE p.tenant_id=$1 AND p.user_id=$2`, owner(r.Context()), platform.CurrentUser(r).ID, m.today()).Scan(&o.Self, &o.Leads)
	if err != nil && err != pgx.ErrNoRows {
		return nil, err
	}
	if o.Customers == "" && o.Contracts == "" && o.Purchasing == "" && o.Money == "" {
		return o, nil
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,name,COALESCE(user_id,'') FROM business_people WHERE tenant_id=$1 AND (left_on IS NULL OR left_on>=$2) ORDER BY lower(name),id LIMIT 5000`, owner(r.Context()), m.today())
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Owner])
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

// unique says that a write met a row that is there already.
func unique(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}
