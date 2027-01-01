package business

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Budgets: what was planned, what was spent, and where a period will end.
// Purchases count on the day they are ordered, and expenses on the day the
// money was spent.

// BudgetInput is a budget.
type BudgetInput struct {
	Name string `json:"name"`
	// Kind is purchases, expenses, servers, project or centre.
	Kind string `json:"kind"`
	// Of is a team for purchases and expenses, or empty for all; and the ID
	// of the project or the cost centre.
	Of string `json:"of"`
	// Category is one of the expenses', or empty for all.
	Category string `json:"category"`
	// Per is month, quarter, year or once.
	Per    string `json:"per"`
	Amount string `json:"amount"`
	// Warn is the percent from which it warns, and Ahead warns too when the
	// period is expected to end over it.
	Warn  int  `json:"warn"`
	Ahead bool `json:"ahead"`
	// PersonID answers for it and gets the warnings.
	PersonID string `json:"personId"`
	Revision int    `json:"revision"`
}

// Budget is a budget with its period now.
type Budget struct {
	ID string `json:"id"`
	BudgetInput
	Person string `json:"person"`
	// OfName is the project's, the cost centre's or the team's name.
	OfName string `json:"ofName"`
	// From and Until are the period's days, empty for a budget once.
	From     string `json:"from"`
	Until    string `json:"until"`
	Spent    string `json:"spent"`
	Expected string `json:"expected"`
	Percent  int    `json:"percent"`
	// State is within, warn, ahead (it will go over) or over.
	State string `json:"state"`

	told string
}

// BudgetList is every budget, with what one can be for.
type BudgetList struct {
	Budgets    []Budget `json:"budgets"`
	Currency   string   `json:"currency"`
	Teams      []string `json:"teams"`
	People     []Ref    `json:"people"`
	Projects   []Ref    `json:"projects"`
	Centres    []Ref    `json:"centres"`
	Categories []string `json:"categories"`
	Missing    []string `json:"missing"`
	// Costs says that Costs is here, for budgets of servers.
	Costs bool `json:"costs"`
}

var (
	budgetKinds  = []string{"purchases", "expenses", "servers", "project", "centre"}
	budgetPers   = []string{"month", "quarter", "year", "once"}
	budgetStates = []string{"within", "warn", "ahead", "over"}
)

func (m *Module) budgets(ctx context.Context, q querier, where string, args ...any) ([]Budget, error) {
	rows, err := q.Query(ctx, `SELECT b.id::text,b.name,b.kind,b.of,b.category,b.per,b.amount::text,b.warn,b.ahead,COALESCE(b.person_id::text,''),COALESCE(p.name,''),b.revision,b.told,
 CASE b.kind WHEN 'project' THEN COALESCE((SELECT name FROM business_projects x WHERE x.tenant_id=$1 AND x.project_id=b.of),'') WHEN 'centre' THEN COALESCE((SELECT name FROM business_centres x WHERE x.tenant_id=$1 AND x.id::text=b.of),'') ELSE b.of END
 FROM business_budgets b LEFT JOIN business_people p ON p.id=b.person_id WHERE b.tenant_id=$1 AND b.archived_at IS NULL `+where+` ORDER BY lower(b.name),b.id`, append([]any{owner(ctx)}, args...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (b Budget, err error) {
		return b, row.Scan(&b.ID, &b.Name, &b.Kind, &b.Of, &b.Category, &b.Per, &b.Amount, &b.Warn, &b.Ahead, &b.PersonID, &b.Person, &b.Revision, &b.told, &b.OfName)
	})
	return append([]Budget{}, list...), err
}

// period is the first and the last day of a budget's period now.
func (b *Budget) period(now time.Time) (from, until time.Time) {
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	switch b.Per {
	case "month":
		return month, month.AddDate(0, 1, -1)
	case "quarter":
		from = month.AddDate(0, -(int(month.Month())-1)%3, 0)
		return from, from.AddDate(0, 3, -1)
	case "year":
		from = time.Date(now.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
		return from, from.AddDate(1, 0, -1)
	}
	return time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2200, 12, 31, 0, 0, 0, 0, time.UTC)
}

// budgetWork remembers what several budgets ask for.
type budgetWork struct {
	currency string
	centres  []Centre
	servers  map[string]ServerCosts
	missing  []string
}

func (m *Module) monthCosts(ctx context.Context, w *budgetWork, month time.Time) (ServerCosts, error) {
	k := month.Format("2006-01")
	if c, ok := w.servers[k]; ok {
		return c, nil
	}
	c, err := m.serverCosts(ctx, month, w.currency)
	if err == nil {
		w.servers[k] = c
		w.missing = append(w.missing, c.Missing...)
	}
	return c, err
}

// measure fills in what was spent, what is expected and the state.
func (m *Module) measure(ctx context.Context, q querier, b *Budget, w *budgetWork) error {
	now, _ := time.Parse(time.DateOnly, m.today())
	from, until := b.period(now)
	first, today := from.Format(time.DateOnly), m.today()
	var spent, expected int64
	known := false
	var err error
	switch b.Kind {
	case "purchases":
		err = q.QueryRow(ctx, `SELECT COALESCE(sum(o.total*100),0)::bigint FROM business_orders o LEFT JOIN business_people p ON p.id=o.person_id WHERE o.tenant_id=$1 AND o.state IN ('ordered','received') AND o.ordered_on BETWEEN $2::date AND $3::date AND ($4='' OR p.team=$4)`, owner(ctx), first, today, b.Of).Scan(&spent)
	case "expenses":
		err = q.QueryRow(ctx, `SELECT COALESCE(sum(e.amount*100),0)::bigint FROM business_expenses e LEFT JOIN business_people p ON p.id=e.person_id WHERE e.tenant_id=$1 AND e.state IN ('approved','paid') AND e.spent_on BETWEEN $2::date AND $3::date AND ($4='' OR p.team=$4) AND ($5='' OR e.category=$5)`, owner(ctx), first, today, b.Of, b.Category).Scan(&spent)
	case "servers":
		var month int64
		this := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		start := from
		if b.Per == "once" {
			start = this
		}
		for at := start; !at.After(this); at = at.AddDate(0, 1, 0) {
			costs, err := m.monthCosts(ctx, w, at)
			if err != nil {
				return err
			}
			month = 0
			for _, c := range costs.List {
				spent += c.Cost
				if month += c.Expected; !at.Equal(this) {
					expected += c.Cost
				}
			}
		}
		// The months to come are taken to be like this one.
		for at := this; !at.After(until) && b.Per != "once"; at = at.AddDate(0, 1, 0) {
			expected += month
		}
		known = b.Per != "once"
	case "project":
		var costs map[string]int64
		if costs, err = m.projectCosts(ctx, q, first, today); err != nil {
			return err
		}
		spent = costs[b.Of]
		var list []worked
		if list, err = m.effort(ctx, q, first, today, []string{b.Of}); err != nil {
			return err
		}
		for _, x := range list {
			spent += x.timeCost()
		}
	case "centre":
		if w.centres == nil {
			if w.centres, err = m.centres(ctx, q, ""); err != nil {
				return err
			}
		}
		costs, missing, e := m.centreCosts(ctx, q, w.centres, first, today, w.currency)
		if err = e; err != nil {
			return err
		}
		w.missing = append(w.missing, missing...)
		if c := costs[b.Of]; c != nil {
			spent = c.staff + c.other
		}
	}
	if err != nil {
		return err
	}
	if !known {
		// Early in a period one purchase says little about the rest of it.
		expected = spent
		all, gone := int64(until.Sub(from).Hours()/24)+1, int64(now.Sub(from).Hours()/24)+1
		if b.Per != "once" && gone*5 >= all {
			expected = spent * all / gone
		}
	}
	most := cash(b.Amount)
	b.Spent, b.Expected = cents(spent), cents(expected)
	if n := percentLeft(spent, most); n != nil {
		b.Percent = *n
	}
	if b.Per != "once" {
		b.From, b.Until = first, until.Format(time.DateOnly)
	}
	switch b.State = "within"; {
	case spent > most:
		b.State = "over"
	case b.Ahead && expected > most:
		b.State = "ahead"
	case spent*100 >= most*int64(b.Warn):
		b.State = "warn"
	}
	return nil
}

func (m *Module) newBudgetWork(ctx context.Context, q querier) (*budgetWork, error) {
	currency, err := m.currency(ctx, q)
	return &budgetWork{currency: currency, servers: map[string]ServerCosts{}}, err
}

func (m *Module) readBudgets(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	w, err := m.newBudgetWork(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	out := BudgetList{Currency: w.currency, Categories: []string{}, Costs: m.ServerCosts != nil}
	if out.Budgets, err = m.budgets(ctx, m.DB, ""); err != nil {
		return nil, err
	}
	for i := range out.Budgets {
		if err = m.measure(ctx, m.DB, &out.Budgets[i], w); err != nil {
			return nil, err
		}
	}
	slices.Sort(w.missing)
	out.Missing = append([]string{}, slices.Compact(w.missing)...)
	if out.Teams, err = m.teams(ctx, m.DB); err != nil {
		return nil, err
	}
	if out.People, err = m.staffRefs(ctx, m.DB); err != nil {
		return nil, err
	}
	if out.Projects, out.Centres, err = m.purposes(ctx, m.DB); err != nil {
		return nil, err
	}
	s, err := m.spending(ctx, m.DB)
	for _, l := range s.Limits {
		out.Categories = append(out.Categories, l.Category)
	}
	return out, err
}

func (m *Module) saveBudget(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[BudgetInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The name", &in.Name, 120}, tidy{"The team", &in.Of, 200}, tidy{"The category", &in.Category, 120}); err != nil {
		return nil, err
	}
	if in.Name == "" {
		return nil, bad("Give it a name")
	}
	if !slices.Contains(budgetKinds, in.Kind) || !slices.Contains(budgetPers, in.Per) {
		return nil, bad("Choose what counts, and for how long")
	}
	n, err := amount("The amount", &in.Amount)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, bad("Write the amount")
	}
	if in.Warn < 1 || in.Warn > 100 {
		return nil, bad("It warns from 1 to 100 percent")
	}
	if in.Kind != "expenses" {
		in.Category = ""
	}
	switch {
	case in.Kind == "servers" && in.Per == "once":
		return nil, bad("Servers cost something every month: choose a month, a quarter or a year")
	case in.Kind == "servers":
		in.Of = ""
	case (in.Kind == "project" || in.Kind == "centre") && in.Of == "":
		return nil, bad("Choose the project or the cost centre")
	}
	ctx, id := r.Context(), r.PathValue("budget")
	var out Budget
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		project, centre := "", ""
		if in.Kind == "project" {
			project = in.Of
		} else if in.Kind == "centre" {
			centre = in.Of
		}
		if err := m.purpose(ctx, tx, project, centre); err != nil {
			return err
		}
		if in.PersonID != "" {
			if _, err := m.personByID(ctx, tx, in.PersonID); err != nil {
				return err
			}
		}
		var before any
		if id == "" {
			id = platform.ID()
			if _, err := tx.Exec(ctx, `INSERT INTO business_budgets(tenant_id,id,name,kind,per,amount,created_by,revision) VALUES($1,$2::uuid,$3,$4,$5,$6::text::numeric,$7,0)`, owner(ctx), id, in.Name, in.Kind, in.Per, in.Amount, who(r)); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(ctx, `SELECT 1 FROM business_budgets WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, owner(ctx), id); err != nil {
				return err
			}
			old, err := m.budgets(ctx, tx, `AND b.id::text=$2`, id)
			if err != nil {
				return err
			}
			if len(old) == 0 {
				return &refusal{404, "Budget not found"}
			}
			if old[0].Revision != in.Revision {
				return errChanged
			}
			before = old[0]
		}
		// A changed budget may warn again.
		if _, err := tx.Exec(ctx, `UPDATE business_budgets SET name=$3,kind=$4,of=$5,category=$6,per=$7,amount=$8::text::numeric,warn=$9,ahead=$10,person_id=NULLIF($11,'')::uuid,told='',updated_by=$12,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id::text=$2`,
			owner(ctx), id, in.Name, in.Kind, in.Of, in.Category, in.Per, in.Amount, in.Warn, in.Ahead, in.PersonID, who(r)); err != nil {
			return err
		}
		list, err := m.budgets(ctx, tx, `AND b.id::text=$2`, id)
		if err != nil || len(list) == 0 {
			return err
		}
		w, err := m.newBudgetWork(ctx, tx)
		if err != nil {
			return err
		}
		if err = m.measure(ctx, tx, &list[0], w); err != nil {
			return err
		}
		out = list[0]
		return audit(ctx, tx, r, "business.budget.save", in.Name, before, out)
	})
}

func (m *Module) archiveBudget(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, `UPDATE business_budgets SET archived_at=now(),updated_by=$3,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id::text=$2 AND archived_at IS NULL RETURNING name`, owner(ctx), r.PathValue("budget"), who(r)).Scan(&name); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.budget.archive", name, nil, nil)
	})
}

// overBudget names the budgets that something not yet bought or approved
// would go over.
func (m *Module) overBudget(ctx context.Context, q querier, kind, person, project, centre, category string, n int64) ([]string, error) {
	out := []string{}
	list, err := m.budgets(ctx, q, `AND (b.kind=$2 OR b.kind='project' AND b.of=$3 AND $3<>'' OR b.kind='centre')`, kind, project)
	if err != nil || len(list) == 0 {
		return out, err
	}
	team := ""
	if person != "" {
		if err = q.QueryRow(ctx, `SELECT team FROM business_people WHERE tenant_id=$1 AND id::text=$2`, owner(ctx), person).Scan(&team); err != nil && err != pgx.ErrNoRows {
			return nil, err
		}
	}
	w, err := m.newBudgetWork(ctx, q)
	if err != nil {
		return nil, err
	}
	if w.centres, err = m.centres(ctx, q, ""); err != nil {
		return nil, err
	}
	shares := map[string]int64{centre: 10000}
	if centre == "" {
		shares = sharesOf(w.centres, person, team)
	}
	for _, b := range list {
		add := n
		switch b.Kind {
		case "purchases", "expenses":
			if b.Of != "" && b.Of != team || b.Category != "" && b.Category != category {
				continue
			}
		case "centre":
			if add = n * shares[b.Of] / 10000; add == 0 {
				continue
			}
		}
		if err = m.measure(ctx, q, &b, w); err != nil {
			return nil, err
		}
		if cash(b.Spent)+add > cash(b.Amount) {
			out = append(out, b.Name+" by "+money(w.currency, cash(b.Spent)+add-cash(b.Amount)))
		}
	}
	return out, nil
}

// watchBudgets tells whoever answers for a budget once in a period about
// every step up: it warns, it will go over, it is over.
func (m *Module) watchBudgets(ctx context.Context) error {
	list, err := m.budgets(ctx, m.DB, `AND b.person_id IS NOT NULL`)
	if err != nil || len(list) == 0 {
		return err
	}
	w, err := m.newBudgetWork(ctx, m.DB)
	if err != nil {
		return err
	}
	for _, b := range list {
		if err = m.measure(ctx, m.DB, &b, w); err != nil {
			return err
		}
		period, before, _ := strings.Cut(b.told, "/")
		if period != b.From {
			before = "within"
		}
		if slices.Index(budgetStates, b.State) <= max(0, slices.Index(budgetStates, before)) {
			continue
		}
		tag, err := m.DB.Exec(ctx, `UPDATE business_budgets SET told=$3 WHERE tenant_id=$1 AND id=$2 AND told=$4`, owner(ctx), b.ID, b.From+"/"+b.State, b.told)
		if err != nil {
			return err
		}
		account, err := accountOf(ctx, m.DB, b.PersonID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 || account == "" {
			continue
		}
		title := map[string]string{"warn": "The budget " + b.Name + " is used by " + percentText(b.Percent), "ahead": "The budget " + b.Name + " will go over", "over": "The budget " + b.Name + " is over"}[b.State]
		m.tellAll(ctx, []string{account}, Note{"business.budget", title, money(w.currency, cash(b.Spent)) + " of " + money(w.currency, cash(b.Amount)) + " was spent. Expected at the end: " + money(w.currency, cash(b.Expected)) + ".", "/#Business%20budgets?budget=" + b.ID})
	}
	return nil
}
