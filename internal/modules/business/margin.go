package business

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Margin: what customers, projects and cost centres bring and cost. Time
// costs what the rates say. Pay is never read for it.

// Effort is time someone logged in Work. Company and Project are IDs, or
// empty.
type Effort struct {
	Account string
	Company string
	Project string
	Day     string
	Minutes int
}

// ServerCost is what an asset came to in a month, in hundredths. Asset is
// empty for what belongs to no asset, Centre is the cost centre the
// inventory names, and Expected is for the whole month.
type ServerCost struct {
	Asset, Centre  string
	Cost, Expected int64
}

// ServerCosts are a month's. Missing are currencies left out for want of a
// rate.
type ServerCosts struct {
	List    []ServerCost
	Missing []string
}

// Rate is what an hour costs and what it is billed at. Without a team and a
// person it is everyone's.
type Rate struct {
	Team     string `json:"team"`
	PersonID string `json:"personId"`
	// Cost and Price of 0 take those of the team, or of everyone.
	Cost  string `json:"cost"`
	Price string `json:"price"`
	// From is its first day, or empty for ever since.
	From string `json:"from"`
}

// RatesInput are new rates from a day on.
type RatesInput struct {
	From  string `json:"from"`
	Rates []Rate `json:"rates"`
}

// Rates are all that were ever set, the newest first.
type Rates struct {
	Rates    []Rate   `json:"rates"`
	Teams    []string `json:"teams"`
	People   []Ref    `json:"people"`
	Currency string   `json:"currency"`
}

// rateBook answers what an hour of someone costs and brings on a day.
type rateBook map[string][]Rate

func (b rateBook) at(person, team, day string) (cost, price int64) {
	keys := []string{""}
	if team != "" {
		keys = []string{"t" + team, ""}
	}
	if person != "" {
		keys = append([]string{"p" + person}, keys...)
	}
	for _, k := range keys {
		for _, r := range b[k] {
			if r.From > day {
				continue
			}
			if cost == 0 {
				cost = cash(r.Cost)
			}
			if price == 0 {
				price = cash(r.Price)
			}
			break
		}
	}
	return cost, price
}

func (m *Module) rates(ctx context.Context, q querier) ([]Rate, rateBook, error) {
	rows, err := q.Query(ctx, `SELECT team,COALESCE(person_id::text,''),cost::text,price::text,COALESCE(from_on::text,'') FROM business_rates WHERE tenant_id=$1 ORDER BY from_on DESC NULLS LAST,team,person_id`, owner(ctx))
	if err != nil {
		return nil, nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Rate])
	book := rateBook{}
	for _, r := range list {
		k := ""
		if r.PersonID != "" {
			k = "p" + r.PersonID
		} else if r.Team != "" {
			k = "t" + r.Team
		}
		book[k] = append(book[k], r)
	}
	return append([]Rate{}, list...), book, err
}

func (m *Module) teams(ctx context.Context, q querier) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT DISTINCT team FROM business_people WHERE tenant_id=$1 AND team<>'' ORDER BY team`, owner(ctx))
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return append([]string{}, list...), err
}

func (m *Module) staffRefs(ctx context.Context, q querier) ([]Ref, error) {
	return refs(ctx, q, `SELECT id::text,name FROM business_people WHERE tenant_id=$1 AND (left_on IS NULL OR left_on>=current_date) ORDER BY lower(name),id LIMIT 5000`)
}

func (m *Module) readRates(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	var out Rates
	var err error
	if out.Rates, _, err = m.rates(ctx, m.DB); err != nil {
		return nil, err
	}
	if out.Teams, err = m.teams(ctx, m.DB); err != nil {
		return nil, err
	}
	if out.People, err = m.staffRefs(ctx, m.DB); err != nil {
		return nil, err
	}
	out.Currency, err = m.currency(ctx, m.DB)
	return out, err
}

func (m *Module) saveRates(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[RatesInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := checkDay("The first day", in.From); err != nil {
		return nil, err
	}
	if len(in.Rates) > 2000 {
		return nil, bad("At most 2000 rates")
	}
	ctx := r.Context()
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema()||':business.rates'))`); err != nil {
			return err
		}
		seen := map[string]bool{}
		for i := range in.Rates {
			x := &in.Rates[i]
			if x.From = in.From; x.Team != "" && x.PersonID != "" {
				return bad("A rate is a team's or a person's")
			}
			if err := tidyAll(tidy{"The team", &x.Team, 120}); err != nil {
				return err
			}
			if x.PersonID != "" {
				if _, err := m.personByID(ctx, tx, x.PersonID); err != nil {
					return err
				}
			}
			if k := x.Team + "/" + x.PersonID; seen[k] {
				return bad("Everyone has one rate a day")
			} else {
				seen[k] = true
			}
			for label, s := range map[string]*string{"What an hour costs": &x.Cost, "What an hour is billed at": &x.Price} {
				if _, err := amount(label, s); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, `DELETE FROM business_rates WHERE tenant_id=$1 AND team=$2 AND COALESCE(person_id::text,'')=$3 AND from_on IS NOT DISTINCT FROM NULLIF($4,'')::date`, owner(ctx), x.Team, x.PersonID, x.From); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO business_rates(tenant_id,id,team,person_id,from_on,cost,price,created_by) VALUES($1,$2,$3,NULLIF($4,'')::uuid,NULLIF($5,'')::date,$6::text::numeric,$7::text::numeric,$8)`, owner(ctx), platform.ID(), x.Team, x.PersonID, x.From, x.Cost, x.Price, who(r)); err != nil {
				return err
			}
		}
		return audit(ctx, tx, r, "business.rates.save", cmp.Or(in.From, "always"), nil, in)
	})
	if err != nil {
		return nil, err
	}
	return m.readRates(w, r)
}

// worked is time with who did it and what it cost and brings an hour.
type worked struct {
	Effort
	person, team string
	cost, price  int64
}

// effort is all time in some days: logged in Work, and by hand here. projects
// leaves all others out.
func (m *Module) effort(ctx context.Context, q querier, from, until string, projects []string) ([]worked, error) {
	_, book, err := m.rates(ctx, q)
	if err != nil {
		return nil, err
	}
	people, err := m.people(ctx, q, "")
	if err != nil {
		return nil, err
	}
	of := map[string]Person{}
	for _, p := range people {
		if of[p.ID] = p; p.UserID != "" {
			of["u"+p.UserID] = p
		}
	}
	out := []worked{}
	add := func(e Effort, p Person) {
		w := worked{Effort: e, person: p.ID, team: p.Team}
		w.cost, w.price = book.at(p.ID, p.Team, e.Day)
		out = append(out, w)
	}
	if m.Effort != nil {
		list, err := m.Effort(ctx, from, until, projects)
		if err != nil {
			return nil, err
		}
		for _, e := range list {
			add(e, of["u"+e.Account])
		}
	}
	if projects != nil {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT person_id::text,COALESCE(company_id::text,''),day::text,sum(minutes)::int FROM business_hours WHERE tenant_id=$1 AND day BETWEEN $2::date AND $3::date GROUP BY 1,2,3 ORDER BY 3,1,2`, owner(ctx), from, until)
	if err != nil {
		return nil, err
	}
	var id string
	var e Effort
	_, err = pgx.ForEachRow(rows, []any{&id, &e.Company, &e.Day, &e.Minutes}, func() error { add(e, of[id]); return nil })
	return out, err
}

// timeCost is what minutes cost, in hundredths.
func (w worked) timeCost() int64 { return (w.cost*int64(w.Minutes) + 30) / 60 }
func (w worked) timeSold() int64 { return (w.price*int64(w.Minutes) + 30) / 60 }

// --- Customers -----------------------------------------------------------

// CompanyMargin is what a customer brings and costs in a month.
type CompanyMargin struct {
	CompanyID string `json:"companyId"`
	Company   string `json:"company"`
	// Income is before tax. A twelfth of what is billed yearly counts.
	Income string `json:"income"`
	// Servers is what the customer's servers cost, from Costs. Services is
	// the cost price of what the contracts sell, without servers whose cost
	// is known.
	Servers  string `json:"servers"`
	Services string `json:"services"`
	// Other are parts used for them, purchases and expenses.
	Other string `json:"other"`
	// Staff is the time logged, at its rates.
	Staff   string `json:"staff"`
	Minutes int    `json:"minutes"`
	Left    string `json:"left"`
	// Percent is what is left of the income, nil without income.
	Percent *int `json:"percent"`
}

// CompanyMargins is a month.
type CompanyMargins struct {
	Month     string          `json:"month"`
	Companies []CompanyMargin `json:"companies"`
	Income    string          `json:"income"`
	Cost      string          `json:"cost"`
	Left      string          `json:"left"`
	// Unlinked is what servers cost that no customer is linked to.
	Unlinked string `json:"unlinked"`
	// Missing are currencies in Costs that have no exchange rate.
	Missing  []string `json:"missing"`
	Currency string   `json:"currency"`
	// Rates says that rates were set; without them time costs nothing.
	Rates bool `json:"rates"`
	// Costs says that Costs is here.
	Costs bool `json:"costs"`
}

func percentLeft(part, whole int64) *int {
	if whole <= 0 {
		return nil
	}
	n := int((part*200 + whole) / (whole * 2))
	if part < 0 {
		n = -int((-part*200 + whole) / (whole * 2))
	}
	return &n
}

func (m *Module) serverCosts(ctx context.Context, month time.Time, currency string) (ServerCosts, error) {
	if m.ServerCosts == nil {
		return ServerCosts{}, nil
	}
	return m.ServerCosts(ctx, month, currency)
}

func (m *Module) readCompanyMargins(_ http.ResponseWriter, r *http.Request) (any, error) {
	month, err := m.monthOf(r.URL.Query().Get("month"))
	if err != nil {
		return nil, err
	}
	return m.companyMargins(r.Context(), month)
}

func (m *Module) companyMargins(ctx context.Context, month time.Time) (CompanyMargins, error) {
	out := CompanyMargins{Month: month.Format("2006-01"), Companies: []CompanyMargin{}, Missing: []string{}, Costs: m.ServerCosts != nil}
	var err error
	if out.Currency, err = m.currency(ctx, m.DB); err != nil {
		return out, err
	}
	rates, _, err := m.rates(ctx, m.DB)
	if err != nil {
		return out, err
	}
	out.Rates = len(rates) > 0
	first, last := month.Format(time.DateOnly), lastDay(month).Format(time.DateOnly)
	type sums struct {
		income, servers, services, other, staff int64
		minutes                                 int
		known                                   bool
	}
	of := map[string]*sums{}
	get := func(id string) *sums {
		if of[id] == nil {
			of[id] = &sums{}
		}
		return of[id]
	}
	income, _, err := m.billable(ctx, m.DB, month, month, "", true)
	if err != nil {
		return out, err
	}
	for id, x := range income {
		for _, l := range x.Lines {
			get(id).income += signed(l.Amount)
		}
	}
	// Servers, shared by the companies they are linked to.
	costs, err := m.serverCosts(ctx, month, out.Currency)
	if err != nil {
		return out, err
	}
	out.Missing = append(out.Missing, costs.Missing...)
	rows, err := m.DB.Query(ctx, `SELECT asset_id::text,array_agg(company_id::text ORDER BY company_id) FROM business_links WHERE tenant_id=$1 GROUP BY 1`, owner(ctx))
	if err != nil {
		return out, err
	}
	links := map[string][]string{}
	var asset string
	var ids []string
	if _, err = pgx.ForEachRow(rows, []any{&asset, &ids}, func() error { links[asset] = slices.Clone(ids); return nil }); err != nil {
		return out, err
	}
	var unlinked int64
	for _, c := range costs.List {
		to := links[c.Asset]
		if c.Asset == "" || len(to) == 0 {
			unlinked += c.Cost
			continue
		}
		for i, id := range to {
			x := get(id)
			x.known = true
			if x.servers += c.Cost / int64(len(to)); i == 0 {
				x.servers += c.Cost % int64(len(to))
			}
		}
	}
	// What contracts sell, at its cost price.
	contracts, err := m.contracts(ctx, m.DB, `AND c.starts_on<=$4::date AND (c.ends_on IS NULL OR c.ends_on>=$5::date)`, last, first)
	if err != nil {
		return out, err
	}
	for _, c := range contracts {
		x := get(c.CompanyID)
		cost := c
		cost.Discount, cost.Lines = "0", slices.Clone(c.Lines)
		for i := range cost.Lines {
			l := &cost.Lines[i]
			if l.Price = l.Cost; l.Servers && x.known {
				l.Price = "0"
			}
		}
		for _, l := range contractLines(cost, month, true) {
			x.services += cash(l.Amount)
		}
	}
	projects, err := m.projects(ctx, m.DB)
	if err != nil {
		return out, err
	}
	forWhom := map[string]string{}
	for _, p := range projects {
		forWhom[p.ID] = p.CompanyID
	}
	time, err := m.effort(ctx, m.DB, first, last, nil)
	if err != nil {
		return out, err
	}
	for _, w := range time {
		id := w.Company
		if to := forWhom[w.Project]; to != "" {
			id = to
		}
		if id != "" {
			x := get(id)
			x.minutes += w.Minutes
			x.staff += w.timeCost()
		}
	}
	for _, sql := range []string{
		`SELECT company_id::text,sum(round(-change*price*100))::bigint FROM business_part_log WHERE tenant_id=$1 AND company_id IS NOT NULL AND what='used' AND (at AT TIME ZONE 'UTC')::date BETWEEN $2::date AND $3::date GROUP BY 1`,
		`SELECT p.company_id::text,sum(o.total*100)::bigint FROM business_orders o JOIN business_projects p ON p.project_id=o.project_id AND p.tenant_id=$1 WHERE o.tenant_id=$1 AND p.company_id IS NOT NULL AND o.state IN ('ordered','received') AND o.ordered_on BETWEEN $2::date AND $3::date GROUP BY 1`,
		`SELECT COALESCE(e.company_id,p.company_id)::text,sum(e.amount*100)::bigint FROM business_expenses e LEFT JOIN business_projects p ON p.project_id=e.project_id AND p.tenant_id=$1 WHERE e.tenant_id=$1 AND COALESCE(e.company_id,p.company_id) IS NOT NULL AND e.state IN ('approved','paid') AND (COALESCE(e.decided_at,e.created_at) AT TIME ZONE 'UTC')::date BETWEEN $2::date AND $3::date GROUP BY 1`,
	} {
		rows, err := m.DB.Query(ctx, sql, owner(ctx), first, last)
		if err != nil {
			return out, err
		}
		var id string
		var n int64
		if _, err = pgx.ForEachRow(rows, []any{&id, &n}, func() error { get(id).other += n; return nil }); err != nil {
			return out, err
		}
	}
	names, err := refs(ctx, m.DB, `SELECT id::text,name FROM business_companies WHERE tenant_id=$1 ORDER BY lower(name),id`)
	if err != nil {
		return out, err
	}
	var in, cost int64
	for _, c := range names {
		x := of[c.ID]
		if x == nil {
			continue
		}
		spent := x.servers + x.services + x.other + x.staff
		if x.income == 0 && spent == 0 && x.minutes == 0 {
			continue
		}
		in, cost = in+x.income, cost+spent
		out.Companies = append(out.Companies, CompanyMargin{c.ID, c.Name, cents(x.income), cents(x.servers), cents(x.services), cents(x.other), cents(x.staff), x.minutes, cents(x.income - spent), percentLeft(x.income-spent, x.income)})
	}
	out.Income, out.Cost, out.Left, out.Unlinked = cents(in), cents(cost), cents(in-cost), cents(unlinked)
	return out, nil
}

// --- Projects ------------------------------------------------------------

// ProjectInput says how a project of Work is billed.
type ProjectInput struct {
	CompanyID string `json:"companyId"`
	// Billing is none, hours or fixed.
	Billing string `json:"billing"`
	// Price is a fixed price, and BillOn a day of the month it is billed in.
	Price  string `json:"price"`
	BillOn string `json:"billOn"`
	// Done keeps it out of the choices for purchases and expenses.
	Done     bool `json:"done"`
	Revision int  `json:"revision"`
}

// Project is a project of Work with what it cost up to now.
type Project struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	ProjectInput
	Company string `json:"company"`
	Minutes int    `json:"minutes"`
	// Bills is what it brings, Time what the hours cost, and Purchases those
	// and expenses.
	Bills     string `json:"bills"`
	Time      string `json:"time"`
	Purchases string `json:"purchases"`
	Left      string `json:"left"`
	Percent   *int   `json:"percent"`
}

// ProjectList are the projects that were set up here.
type ProjectList struct {
	Projects []Project `json:"projects"`
	// Others are the projects of Work that were not.
	Others   []Ref  `json:"others"`
	Currency string `json:"currency"`
	Rates    bool   `json:"rates"`
}

func (m *Module) projects(ctx context.Context, q querier) ([]Project, error) {
	rows, err := q.Query(ctx, `SELECT p.project_id,p.name,COALESCE(p.company_id::text,''),COALESCE(c.name,''),p.billing,p.price::text,COALESCE(p.bill_on::text,''),p.done,p.revision FROM business_projects p LEFT JOIN business_companies c ON c.id=p.company_id WHERE p.tenant_id=$1 ORDER BY p.done,lower(p.name),p.project_id`, owner(ctx))
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (p Project, err error) {
		return p, row.Scan(&p.ID, &p.Name, &p.CompanyID, &p.Company, &p.Billing, &p.Price, &p.BillOn, &p.Done, &p.Revision)
	})
	return append([]Project{}, list...), err
}

// projectCosts are purchases and expenses by project, in some days or, with
// empty ones, ever.
func (m *Module) projectCosts(ctx context.Context, q querier, from, until string) (map[string]int64, error) {
	rows, err := q.Query(ctx, `SELECT id,sum(n)::bigint FROM (
 SELECT project_id id,total*100 n FROM business_orders WHERE tenant_id=$1 AND project_id<>'' AND state IN ('ordered','received') AND ($2='' OR ordered_on BETWEEN NULLIF($2,'')::date AND NULLIF($3,'')::date)
 UNION ALL SELECT project_id,amount*100 FROM business_expenses WHERE tenant_id=$1 AND project_id<>'' AND state IN ('approved','paid') AND ($2='' OR spent_on BETWEEN NULLIF($2,'')::date AND NULLIF($3,'')::date)) x GROUP BY id`, owner(ctx), from, until)
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	var id string
	var n int64
	_, err = pgx.ForEachRow(rows, []any{&id, &n}, func() error { out[id] = n; return nil })
	return out, err
}

func (m *Module) readProjects(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	out := ProjectList{Others: []Ref{}}
	var err error
	if out.Currency, err = m.currency(ctx, m.DB); err != nil {
		return nil, err
	}
	rates, _, err := m.rates(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	out.Rates = len(rates) > 0
	if out.Projects, err = m.projects(ctx, m.DB); err != nil {
		return nil, err
	}
	ids, known := []string{}, map[string]bool{}
	for _, p := range out.Projects {
		ids, known[p.ID] = append(ids, p.ID), true
	}
	if m.WorkProjects != nil {
		all, err := m.WorkProjects(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range all {
			if !known[p.ID] {
				out.Others = append(out.Others, p)
			}
		}
	}
	spent, err := m.projectCosts(ctx, m.DB, "", "")
	if err != nil {
		return nil, err
	}
	list, err := m.effort(ctx, m.DB, "2000-01-01", m.today(), ids)
	if err != nil {
		return nil, err
	}
	minutes, cost, sold := map[string]int{}, map[string]int64{}, map[string]int64{}
	for _, w := range list {
		minutes[w.Project] += w.Minutes
		cost[w.Project] += w.timeCost()
		sold[w.Project] += w.timeSold()
	}
	for i := range out.Projects {
		p := &out.Projects[i]
		var bills int64
		switch p.Billing {
		case "fixed":
			bills = cash(p.Price)
		case "hours":
			bills = sold[p.ID]
		}
		left := bills - cost[p.ID] - spent[p.ID]
		p.Minutes, p.Bills, p.Time, p.Purchases, p.Left, p.Percent = minutes[p.ID], cents(bills), cents(cost[p.ID]), cents(spent[p.ID]), cents(left), percentLeft(left, bills)
	}
	return out, nil
}

func (m *Module) saveProject(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[ProjectInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if !slices.Contains([]string{"none", "hours", "fixed"}, in.Billing) {
		return nil, bad("billing is none, hours or fixed")
	}
	price, err := amount("The price", &in.Price)
	if err != nil {
		return nil, err
	}
	if err = checkDay("The day to bill it", in.BillOn); err != nil {
		return nil, err
	}
	switch {
	case in.Billing != "none" && in.CompanyID == "":
		return nil, bad("Choose the customer who pays for it")
	case in.Billing == "fixed" && price == 0:
		return nil, bad("Write the price")
	case in.Billing != "fixed":
		in.Price, in.BillOn = "0.00", ""
	}
	ctx, id := r.Context(), r.PathValue("project")
	if m.WorkProjects == nil {
		return nil, conflict("Projects are in Work, which is not here")
	}
	all, err := m.WorkProjects(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(all, func(p Ref) bool { return p.ID == id })
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if in.CompanyID != "" {
			if _, err := companyByID(ctx, tx, in.CompanyID); err != nil {
				return err
			}
		}
		var name string
		var revision int
		err := tx.QueryRow(ctx, `SELECT name,revision FROM business_projects WHERE tenant_id=$1 AND project_id=$2 FOR UPDATE`, owner(ctx), id).Scan(&name, &revision)
		if err != nil && err != pgx.ErrNoRows {
			return err
		}
		if revision != in.Revision {
			return errChanged
		}
		if i >= 0 {
			name = all[i].Name
		} else if name == "" {
			return &refusal{404, "Project not found"}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO business_projects AS p(tenant_id,project_id,name,company_id,billing,price,bill_on,done,created_by,updated_by) VALUES($1,$2,$3,NULLIF($4,'')::uuid,$5,$6::text::numeric,NULLIF($7,'')::date,$8,$9,$9)
 ON CONFLICT(project_id) DO UPDATE SET name=excluded.name,company_id=excluded.company_id,billing=excluded.billing,price=excluded.price,bill_on=excluded.bill_on,done=excluded.done,updated_by=excluded.updated_by,updated_at=now(),revision=p.revision+1`, owner(ctx), id, name, in.CompanyID, in.Billing, in.Price, in.BillOn, in.Done, who(r)); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.project.save", name, nil, in)
	})
}

// purposes are what a purchase or a claim can be for.
func (m *Module) purposes(ctx context.Context, q querier) (projects, centres []Ref, err error) {
	if projects, err = refs(ctx, q, `SELECT project_id,name FROM business_projects WHERE tenant_id=$1 AND NOT done ORDER BY lower(name),project_id`); err != nil {
		return nil, nil, err
	}
	centres, err = refs(ctx, q, `SELECT id::text,name FROM business_centres WHERE tenant_id=$1 AND archived_at IS NULL ORDER BY lower(name),id`)
	return projects, centres, err
}

func (m *Module) purpose(ctx context.Context, q querier, project, centre string) error {
	var p, c bool
	if err := q.QueryRow(ctx, `SELECT $2='' OR EXISTS(SELECT 1 FROM business_projects WHERE tenant_id=$1 AND project_id=$2),$3='' OR EXISTS(SELECT 1 FROM business_centres WHERE tenant_id=$1 AND id::text=$3)`, owner(ctx), project, centre).Scan(&p, &c); err != nil {
		return err
	}
	if !p || !c {
		return bad("The project or the cost centre was not found")
	}
	return nil
}

// --- Cost centres ----------------------------------------------------------

// CentreShare is how much of a team or a person counts for a cost centre.
type CentreShare struct {
	Team     string `json:"team"`
	PersonID string `json:"personId"`
	// Person is their name, in answers.
	Person  string `json:"person"`
	Percent int    `json:"percent"`
}

// CentreInput is a cost centre.
type CentreInput struct {
	Name string `json:"name"`
	// Number is the one your accounting uses, or empty. Servers count for it
	// when the inventory names it or the name.
	Number string `json:"number"`
	// PersonID answers for it.
	PersonID string        `json:"personId"`
	Shares   []CentreShare `json:"shares"`
	Revision int           `json:"revision"`
}

// Centre is a cost centre with a month's costs. Without an ID it is what
// counts for none.
type Centre struct {
	ID string `json:"id"`
	CentreInput
	Person string `json:"person"`
	People int    `json:"people"`
	// Staff are working hours at their rates; Other are purchases, expenses
	// and servers.
	Staff string `json:"staff"`
	Other string `json:"other"`
	Total string `json:"total"`
}

// CentreList is a month.
type CentreList struct {
	Month    string   `json:"month"`
	Centres  []Centre `json:"centres"`
	Teams    []string `json:"teams"`
	People   []Ref    `json:"people"`
	Currency string   `json:"currency"`
	Rates    bool     `json:"rates"`
	Missing  []string `json:"missing"`
}

func (m *Module) centres(ctx context.Context, q querier, id string) ([]Centre, error) {
	rows, err := q.Query(ctx, `SELECT c.id::text,c.name,c.number,COALESCE(c.person_id::text,''),COALESCE(p.name,''),c.shares,c.revision FROM business_centres c LEFT JOIN business_people p ON p.id=c.person_id WHERE c.tenant_id=$1 AND c.archived_at IS NULL AND ($2='' OR c.id::text=$2) ORDER BY c.number,lower(c.name),c.id`, owner(ctx), id)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (c Centre, err error) {
		return c, row.Scan(&c.ID, &c.Name, &c.Number, &c.PersonID, &c.Person, &c.Shares, &c.Revision)
	})
	return append([]Centre{}, list...), err
}

// sharesOf splits a person over cost centres, in hundredths of a percent: their own
// shares,
// and what they leave open by those of their team. "" gets the rest.
func sharesOf(list []Centre, person, team string) map[string]int64 {
	out, left := map[string]int64{}, int64(100)
	for _, c := range list {
		for _, s := range c.Shares {
			if person != "" && s.PersonID == person {
				out[c.ID] += int64(s.Percent) * 100
				left -= int64(s.Percent)
			}
		}
	}
	open := left * 100
	for _, c := range list {
		for _, s := range c.Shares {
			if s.PersonID == "" && team != "" && s.Team == team && left > 0 {
				out[c.ID] += left * int64(s.Percent)
				open -= left * int64(s.Percent)
			}
		}
	}
	if open > 0 {
		out[""] = open
	}
	return out
}

type centreCost struct {
	staff, other int64
	people       map[string]bool
}

// centreCosts are what cost centres came to in some days. Staff costs every
// working day of someone, away or not.
func (m *Module) centreCosts(ctx context.Context, q querier, list []Centre, from, until, currency string) (map[string]*centreCost, []string, error) {
	out := map[string]*centreCost{}
	get := func(id string) *centreCost {
		if out[id] == nil {
			out[id] = &centreCost{people: map[string]bool{}}
		}
		return out[id]
	}
	if from > until {
		return out, nil, nil
	}
	_, book, err := m.rates(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	s, err := m.peopleSettings(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	people, err := m.people(ctx, q, "")
	if err != nil {
		return nil, nil, err
	}
	// split puts an amount where shares say, and what does not divide on one.
	split := func(shares map[string]int64, n int64, put func(c *centreCost, n int64)) {
		left, last := n, ""
		ids := []string{}
		for id := range shares {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			part := n * shares[id] / 10000
			put(get(id), part)
			left, last = left-part, id
		}
		put(get(last), left)
	}
	of := map[string]map[string]int64{}
	hours := int64(s.Hours*100 + 0.5)
	days := map[string][]string{}
	for _, p := range people {
		shares := sharesOf(list, p.ID, p.Team)
		of[p.ID] = shares
		if days[p.Location] == nil {
			days[p.Location], _ = s.place(p.Location).workdays(from, until)
		}
		var sum int64
		there := false
		for _, d := range days[p.Location] {
			if p.StartedOn != "" && d < p.StartedOn || p.LeftOn != "" && d > p.LeftOn {
				continue
			}
			there = true
			cost, _ := book.at(p.ID, p.Team, d)
			sum += times(cost, hours)
		}
		if !there {
			continue
		}
		for id := range shares {
			get(id).people[p.ID] = true
		}
		split(shares, sum, func(c *centreCost, n int64) { c.staff += n })
	}
	known := map[string]bool{}
	for _, c := range list {
		known[c.ID] = true
	}
	rows, err := q.Query(ctx, `SELECT COALESCE(centre_id::text,''),COALESCE(person_id::text,''),(total*100)::bigint FROM business_orders WHERE tenant_id=$1 AND state IN ('ordered','received') AND ordered_on BETWEEN $2::date AND $3::date
 UNION ALL SELECT COALESCE(centre_id::text,''),COALESCE(person_id::text,''),(amount*100)::bigint FROM business_expenses WHERE tenant_id=$1 AND state IN ('approved','paid') AND spent_on BETWEEN $2::date AND $3::date`, owner(ctx), from, until)
	if err != nil {
		return nil, nil, err
	}
	var centre, person string
	var n int64
	put := func(c *centreCost, n int64) { c.other += n }
	if _, err = pgx.ForEachRow(rows, []any{&centre, &person, &n}, func() error {
		if known[centre] {
			put(get(centre), n)
		} else if shares := of[person]; shares != nil {
			split(shares, n, put)
		} else {
			put(get(""), n)
		}
		return nil
	}); err != nil {
		return nil, nil, err
	}
	missing := []string{}
	start, _ := time.Parse(time.DateOnly, from[:8]+"01")
	for month := start; month.Format(time.DateOnly) <= until; month = month.AddDate(0, 1, 0) {
		costs, err := m.serverCosts(ctx, month, currency)
		if err != nil {
			return nil, nil, err
		}
		missing = append(missing, costs.Missing...)
		for _, x := range costs.List {
			id := ""
			for _, c := range list {
				if x.Centre != "" && (strings.EqualFold(x.Centre, c.Number) || strings.EqualFold(x.Centre, c.Name)) {
					id = c.ID
				}
			}
			put(get(id), x.Cost)
		}
	}
	slices.Sort(missing)
	return out, slices.Compact(missing), nil
}

func (m *Module) readCentres(_ http.ResponseWriter, r *http.Request) (any, error) {
	month, err := m.monthOf(r.URL.Query().Get("month"))
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	out := CentreList{Month: month.Format("2006-01")}
	if out.Currency, err = m.currency(ctx, m.DB); err != nil {
		return nil, err
	}
	if out.Centres, err = m.centres(ctx, m.DB, ""); err != nil {
		return nil, err
	}
	if out.Teams, err = m.teams(ctx, m.DB); err != nil {
		return nil, err
	}
	if out.People, err = m.staffRefs(ctx, m.DB); err != nil {
		return nil, err
	}
	rates, _, err := m.rates(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	out.Rates = len(rates) > 0
	names, err := refs(ctx, m.DB, `SELECT id::text,name FROM business_people WHERE tenant_id=$1`)
	if err != nil {
		return nil, err
	}
	costs, missing, err := m.centreCosts(ctx, m.DB, out.Centres, month.Format(time.DateOnly), min(lastDay(month).Format(time.DateOnly), m.today()), out.Currency)
	if err != nil {
		return nil, err
	}
	out.Missing = append([]string{}, missing...)
	if costs[""] != nil {
		out.Centres = append(out.Centres, Centre{CentreInput: CentreInput{Shares: []CentreShare{}}})
	}
	for i := range out.Centres {
		c := &out.Centres[i]
		c.Shares = slices.DeleteFunc(c.Shares, func(s CentreShare) bool {
			return s.PersonID != "" && !slices.ContainsFunc(names, func(p Ref) bool { return p.ID == s.PersonID })
		})
		for j := range c.Shares {
			if k := slices.IndexFunc(names, func(p Ref) bool { return p.ID == c.Shares[j].PersonID }); k >= 0 {
				c.Shares[j].Person = names[k].Name
			}
		}
		x := costs[c.ID]
		if x == nil {
			x = &centreCost{}
		}
		c.People, c.Staff, c.Other, c.Total = len(x.people), cents(x.staff), cents(x.other), cents(x.staff+x.other)
	}
	return out, nil
}

func (m *Module) saveCentre(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[CentreInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The name", &in.Name, 120}, tidy{"The number", &in.Number, 40}); err != nil {
		return nil, err
	}
	if in.Name == "" {
		return nil, bad("Give it a name")
	}
	if len(in.Shares) > 500 {
		return nil, bad("At most 500 shares")
	}
	if in.Shares == nil {
		in.Shares = []CentreShare{}
	}
	ctx, id := r.Context(), r.PathValue("centre")
	var out Centre
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema()||':business.centres'))`); err != nil {
			return err
		}
		all, err := m.centres(ctx, tx, "")
		if err != nil {
			return err
		}
		taken := map[string]int{}
		var before any
		for _, c := range all {
			if c.ID == id {
				if before = c; c.Revision != in.Revision {
					return errChanged
				}
				continue
			}
			if strings.EqualFold(c.Name, in.Name) || in.Number != "" && strings.EqualFold(c.Number, in.Number) {
				return conflict("There is a cost centre with this name or number")
			}
			for _, s := range c.Shares {
				taken[s.Team+"/"+s.PersonID] += s.Percent
			}
		}
		if id != "" && before == nil {
			return &refusal{404, "Cost centre not found"}
		}
		if in.PersonID != "" {
			if _, err = m.personByID(ctx, tx, in.PersonID); err != nil {
				return err
			}
		}
		for i := range in.Shares {
			s := &in.Shares[i]
			if err = tidyAll(tidy{"The team", &s.Team, 120}); err != nil {
				return err
			}
			who := s.Team
			if s.PersonID != "" {
				p, err := m.personByID(ctx, tx, s.PersonID)
				if err != nil {
					return err
				}
				who = p.Name
			}
			if (s.Team == "") == (s.PersonID == "") || s.Percent < 1 || s.Percent > 100 {
				return bad("A share is a team's or a person's, 1 to 100 percent")
			}
			s.Person = ""
			if taken[s.Team+"/"+s.PersonID] += s.Percent; taken[s.Team+"/"+s.PersonID] > 100 {
				return bad("%s would count for more than 100%%, with the other cost centres", who)
			}
		}
		if id == "" {
			id = platform.ID()
			if _, err = tx.Exec(ctx, `INSERT INTO business_centres(tenant_id,id,name,created_by,revision) VALUES($1,$2::uuid,$3,$4,0)`, owner(ctx), id, in.Name, who(r)); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE business_centres SET name=$3,number=$4,person_id=NULLIF($5,'')::uuid,shares=$6,updated_by=$7,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id::text=$2`, owner(ctx), id, in.Name, in.Number, in.PersonID, in.Shares, who(r)); err != nil {
			return err
		}
		list, err := m.centres(ctx, tx, id)
		if err != nil || len(list) == 0 {
			return err
		}
		out = list[0]
		out.Staff, out.Other, out.Total = "0.00", "0.00", "0.00"
		return audit(ctx, tx, r, "business.centre.save", in.Name, before, out)
	})
}

// archiveCentre takes a cost centre out of use. What counted for it counts
// for whoever asked again.
func (m *Module) archiveCentre(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, `UPDATE business_centres SET archived_at=now(),updated_by=$3,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id::text=$2 AND archived_at IS NULL RETURNING name`, owner(ctx), r.PathValue("centre"), who(r)).Scan(&name); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.centre.archive", name, nil, nil)
	})
}

func percentText(n int) string { return strconv.Itoa(n) + "%" }
