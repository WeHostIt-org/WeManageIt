package business

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// ExportInput says what to put in a copy of Business.
type ExportInput struct {
	// Parts are companies (with their contacts), timeline, deals (with
	// leads), followUps and people. Without any, the file has only the
	// companies that ids or query name.
	Parts []string `json:"parts"`
	// Format is csv, one file for each kind of record in a ZIP, or json.
	Format string `json:"format"`
	// IDs are companies, and Query is what the list of companies takes.
	IDs   []string `json:"ids"`
	Query string   `json:"query"`
}

// ExportCounts is how many records each part has now.
type ExportCounts struct {
	Companies  int `json:"companies"`
	Contacts   int `json:"contacts"`
	Activities int `json:"activities"`
	Deals      int `json:"deals"`
	Leads      int `json:"leads"`
	FollowUps  int `json:"followUps"`
	People     int `json:"people"`
}

// Export is a copy of Business as JSON. Parts that were not chosen are
// left out.
type Export struct {
	MadeAt     time.Time  `json:"madeAt"`
	MadeBy     string     `json:"madeBy"`
	Currency   string     `json:"currency"`
	Fields     []Field    `json:"fields"`
	Companies  []Company  `json:"companies,omitempty"`
	Contacts   []Contact  `json:"contacts,omitempty"`
	Activities []Activity `json:"activities,omitempty"`
	Deals      []Deal     `json:"deals,omitempty"`
	Leads      []Lead     `json:"leads,omitempty"`
	FollowUps  []FollowUp `json:"followUps,omitempty"`
	People     []Person   `json:"people,omitempty"`
	// companies are names by ID, for the timeline.
	companies map[string]string
}

var exportParts = []string{"companies", "timeline", "deals", "followUps", "people"}

func (m *Module) exportCounts(_ http.ResponseWriter, r *http.Request) (any, error) {
	var n ExportCounts
	customers, people := m.may(r, CustomersManage), m.may(r, PeopleManage)
	if !customers && !people {
		return nil, &refusal{403, "An export needs the right to manage customers or people"}
	}
	err := m.DB.QueryRow(r.Context(), `SELECT (SELECT count(*) FROM business_companies WHERE tenant_id=$1),(SELECT count(*) FROM business_contacts WHERE tenant_id=$1),(SELECT count(*) FROM business_activities WHERE tenant_id=$1),
 (SELECT count(*) FROM business_deals WHERE tenant_id=$1),(SELECT count(*) FROM business_leads WHERE tenant_id=$1),(SELECT count(*) FROM business_followups WHERE tenant_id=$1),(SELECT count(*) FROM business_people WHERE tenant_id=$1)`, owner(r.Context())).
		Scan(&n.Companies, &n.Contacts, &n.Activities, &n.Deals, &n.Leads, &n.FollowUps, &n.People)
	if !customers {
		n = ExportCounts{People: n.People}
	}
	if !people {
		n.People = 0
	}
	return n, err
}

func (m *Module) export(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[ExportInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if len(in.Parts) == 0 {
		return m.exportCompanies(w, r, in)
	}
	if in.Format != "csv" && in.Format != "json" {
		return nil, bad("format is csv or json")
	}
	for _, p := range in.Parts {
		if !slices.Contains(exportParts, p) {
			return nil, bad("parts are companies, timeline, deals, followUps and people")
		}
		right := CustomersManage
		if p == "people" {
			right = PeopleManage
		}
		if !m.may(r, right) {
			return nil, &refusal{403, "This needs the " + labels[right] + " right"}
		}
	}
	ctx := r.Context()
	x, err := m.copyOf(r, in.Parts)
	if err != nil {
		return nil, err
	}
	names, err := m.names(ctx)
	if err != nil {
		return nil, err
	}
	name, kind, file := "business-"+m.today(), "application/zip", []byte(nil)
	if in.Format == "json" {
		if file, err = json.MarshalIndent(x, "", " "); err != nil {
			return nil, err
		}
		name, kind = name+".json", "application/json"
	} else {
		if file, err = x.zip(in.Parts, names); err != nil {
			return nil, err
		}
		name += ".zip"
	}
	// Written down before anyone has the file.
	if err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		return audit(ctx, tx, r, "business.export", name, nil, map[string]any{"parts": in.Parts, "format": in.Format})
	}); err != nil {
		return nil, err
	}
	return sendFile(w, name, kind, file)
}

// exportCompanies is a table of companies someone sees, as a file.
func (m *Module) exportCompanies(w http.ResponseWriter, r *http.Request, in ExportInput) (any, error) {
	if !m.may(r, CustomersRead) {
		return nil, &refusal{403, "This needs the " + labels[CustomersRead] + " right"}
	}
	ctx := r.Context()
	v, err := url.ParseQuery(in.Query)
	if err != nil {
		return nil, bad("query is what the list of companies takes")
	}
	q, err := companyQuestion(ctx, m.DB, v)
	if err != nil {
		return nil, err
	}
	if len(in.IDs) > 0 {
		q.where += ` AND c.id::text=ANY(` + q.arg(in.IDs) + `)`
	}
	list, err := q.read(ctx, m.DB, 0, 0)
	if err != nil {
		return nil, err
	}
	own, err := fields(ctx, m.DB, "company")
	if err != nil {
		return nil, err
	}
	names, err := m.names(ctx)
	if err != nil {
		return nil, err
	}
	if err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		return audit(ctx, tx, r, "business.company.export", strconv.Itoa(len(list))+" companies", nil, nil)
	}); err != nil {
		return nil, err
	}
	return sendFile(w, "companies-"+m.today()+".csv", "text/csv; charset=utf-8", companyFile(list, own, names))
}

// names are the people a field can name. A name that two people share is
// their address, so that an import finds them again.
func (m *Module) names(ctx context.Context) (map[string]string, error) {
	list, err := m.people(ctx, m.DB, "")
	n, out := map[string]int{}, map[string]string{}
	for _, p := range list {
		n[key(p.Name)]++
	}
	for _, p := range list {
		if out[p.ID] = p.Name; n[key(p.Name)] > 1 && p.Email != "" {
			out[p.ID] = p.Email
		}
	}
	return out, err
}

func collect[T any](ctx context.Context, q querier, sql string, scan pgx.RowToFunc[T], args ...any) ([]T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scan)
}

func (m *Module) copyOf(r *http.Request, parts []string) (Export, error) {
	ctx, t := r.Context(), owner(r.Context())
	has := func(p string) bool { return slices.Contains(parts, p) }
	out := Export{MadeAt: m.now().UTC(), MadeBy: who(r), Fields: []Field{}}
	set, err := settings(ctx, m.DB)
	if err != nil {
		return out, err
	}
	out.Currency = set.Currency
	own, err := fields(ctx, m.DB, "")
	if err != nil {
		return out, err
	}
	for _, f := range own {
		if has(map[string]string{"company": "companies", "contact": "companies", "deal": "deals", "person": "people"}[f.Target]) {
			out.Fields = append(out.Fields, f)
		}
	}
	if has("companies") {
		if out.Companies, err = collect(ctx, m.DB, `SELECT `+companyColumns+companyFrom+` ORDER BY lower(c.name),c.id`, scanCompany, t); err != nil {
			return out, err
		}
		if out.Contacts, err = collect(ctx, m.DB, `SELECT `+m.contactColumns()+contactFrom+` ORDER BY lower(c.name),k.main DESC,lower(k.name),k.id`, scanContact, t); err != nil {
			return out, err
		}
	}
	if has("timeline") {
		out.companies = map[string]string{}
		list, err := collect(ctx, m.DB, `SELECT id::text,name FROM business_companies WHERE tenant_id=$1`, pgx.RowToStructByPos[Ref], t)
		if err != nil {
			return out, err
		}
		for _, c := range list {
			out.companies[c.ID] = c.Name
		}
		if out.Activities, err = collect(ctx, m.DB, activitySelect+` ORDER BY a.happened_at,a.id`, pgx.RowToStructByPos[Activity], t); err != nil {
			return out, err
		}
	}
	if has("deals") {
		if out.Deals, err = collect(ctx, m.DB, dealSelect+` ORDER BY d.created_at,d.id`, scanDeal, t); err != nil {
			return out, err
		}
		if out.Leads, err = collect(ctx, m.DB, leadSelect+` ORDER BY l.created_at,l.id`, scanLead, t); err != nil {
			return out, err
		}
	}
	if has("followUps") && m.work {
		if out.FollowUps, err = m.followUps(r, "", true); err != nil {
			return out, err
		}
	}
	if has("people") {
		out.People, err = m.people(ctx, m.DB, "")
	}
	return out, err
}

// ownColumns are the columns of a target's own fields in a file.
func ownColumns(list []Field, target string) (heads []string, cells func(Values, map[string]string) []string) {
	mine := []Field{}
	for _, f := range list {
		if f.Target == target {
			mine, heads = append(mine, f), append(heads, f.Name)
		}
	}
	return heads, func(v Values, names map[string]string) []string {
		out := []string{}
		for _, f := range mine {
			out = append(out, f.shown(v[f.ID], names))
		}
		return out
	}
}

func yes(b bool) string {
	if b {
		return "Yes"
	}
	return "No"
}

func moment(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func companyFile(list []Company, own []Field, names map[string]string) []byte {
	heads, cells := ownColumns(own, "company")
	rows := [][]string{append([]string{"Name", "Kind", "Website", "Email", "Phone", "Address", "City", "Country", "Owner", "Since", "Notes", "Legal Name", "Tax Numbers", "Payment Terms", "Invoice Email", "Order Number Needed", "Pays No Tax", "Tax Certificate Until", "Archived"}, heads...)}
	for _, c := range list {
		b := c.Billing
		rows = append(rows, append([]string{c.Name, c.Kind, c.Website, c.Email, c.Phone, c.Address, c.City, c.Country, names[c.OwnerID], c.Since, c.Notes, b.LegalName, taxText(b.TaxNumbers), strconv.Itoa(b.Terms), b.Email, yes(b.OrderNumber), b.ExemptReason, b.ExemptUntil, yes(c.Archived)}, cells(c.Fields, names)...))
	}
	return csvFile(rows)
}

// zip is the parts as CSV files. Companies, contacts and people can be
// imported again.
func (x Export) zip(parts []string, names map[string]string) ([]byte, error) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	add := func(name string, file []byte) error {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: x.MadeAt})
		if err == nil {
			_, err = w.Write(file)
		}
		return err
	}
	for _, p := range parts {
		var err error
		switch p {
		case "companies":
			if err = add("companies.csv", companyFile(x.Companies, x.Fields, names)); err != nil {
				return nil, err
			}
			heads, cells := ownColumns(x.Fields, "contact")
			rows := [][]string{append([]string{"Name", "Company", "Role", "Email", "Phone", "Main", "Notes", "Agreed to News"}, heads...)}
			for _, k := range x.Contacts {
				rows = append(rows, append([]string{k.Name, k.Company, k.Title, k.Email, k.Phone, yes(k.Main), k.Notes, moment(k.NewsAt)}, cells(k.Fields, names)...))
			}
			err = add("contacts.csv", csvFile(rows))
		case "timeline":
			rows := [][]string{{"At", "Kind", "Company", "Contact", "Text", "By"}}
			for _, a := range x.Activities {
				rows = append(rows, []string{moment(&a.At), a.Kind, x.companies[a.CompanyID], a.Contact, a.Body, a.By})
			}
			err = add("timeline.csv", csvFile(rows))
		case "deals":
			heads, cells := ownColumns(x.Fields, "deal")
			rows := [][]string{append([]string{"Name", "Company", "Stage", "Value", "Per", "Currency", "Next Step", "Owner", "Expected On", "Notes", "Closed At"}, heads...)}
			for _, d := range x.Deals {
				rows = append(rows, append([]string{d.Name, d.Company, d.Stage, d.Value, d.Per, x.Currency, d.NextStep, d.Owner, d.ExpectedOn, d.Notes, moment(d.ClosedAt)}, cells(d.Fields, names)...))
			}
			if err = add("deals.csv", csvFile(rows)); err != nil {
				return nil, err
			}
			rows = [][]string{{"Name", "Person", "Email", "Phone", "Message", "Owner", "Source", "State", "Looks Like Spam", "Agreed to News", "Arrived At"}}
			for _, l := range x.Leads {
				rows = append(rows, []string{l.Name, l.Person, l.Email, l.Phone, l.Message, l.Owner, l.Source, l.State, yes(l.Spam), moment(l.NewsAt), moment(&l.CreatedAt)})
			}
			err = add("leads.csv", csvFile(rows))
		case "followUps":
			rows := [][]string{{"At", "Kind", "Company", "About", "Assignee", "Task in Work", "Done At"}}
			for _, f := range x.FollowUps {
				rows = append(rows, []string{moment(&f.At), f.Kind, f.Company, f.About, f.Assignee, f.Key, moment(f.DoneAt)})
			}
			err = add("follow-ups.csv", csvFile(rows))
		case "people":
			heads, cells := ownColumns(x.Fields, "person")
			rows := [][]string{append([]string{"Name", "Role", "Team", "Manager", "Location", "Email", "Phone", "First Day", "Last Day", "Account"}, heads...)}
			for _, p := range x.People {
				rows = append(rows, append([]string{p.Name, p.Title, p.Team, names[p.ManagerID], p.Location, p.Email, p.Phone, p.StartedOn, p.LeftOn, p.Account}, cells(p.Fields, names)...))
			}
			err = add("people.csv", csvFile(rows))
		}
		if err != nil {
			return nil, err
		}
	}
	err := z.Close()
	return b.Bytes(), err
}
