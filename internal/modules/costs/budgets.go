package costs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"wemanageit/internal/modules/alerts"
)

// Budget is a monthly budget over a scope: everything, a provider, a
// source, a Server, a Stack (<server>/<name>), a tag or an Environment.
type Budget struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	ScopeKind  string     `json:"scopeKind"`
	Scope      string     `json:"scope"`
	Amount     Money      `json:"amount"`
	WarnAt     int        `json:"warnAt"`
	AlertAt    int        `json:"alertAt"`
	OnForecast bool       `json:"onForecast"`
	Enabled    bool       `json:"enabled"`
	ArchivedAt *time.Time `json:"archivedAt"`
	Version    int        `json:"version"`
}

// BudgetState is a budget's month: spent and forecast in the reporting
// currency, as percentages of the budget, and the level they reach.
type BudgetState struct {
	Budget          Budget         `json:"budget"`
	ScopeLabel      string         `json:"scopeLabel"`
	Month           string         `json:"month"`
	Spent           Money          `json:"spent"`
	Forecast        Money          `json:"forecast"`
	Limit           Money          `json:"limit"`
	Percent         *int           `json:"percent"`
	ForecastPercent *int           `json:"forecastPercent"`
	Level           string         `json:"level"`
	History         []BudgetResult `json:"history"`
}

// BudgetResult is a past month's level.
type BudgetResult struct {
	Month   string `json:"month"`
	Level   string `json:"level"`
	Percent *int   `json:"percent"`
}

var scopeKinds = map[string]bool{"all": true, "provider": true, "source": true, "server": true, "stack": true, "tag": true, "environment": true}

func (b *Budget) validate() error {
	b.Name = strings.TrimSpace(b.Name)
	b.Scope = strings.TrimSpace(b.Scope)
	if b.Name == "" || len(b.Name) > 100 {
		return errors.New("Give the budget a name of up to 100 characters")
	}
	if !scopeKinds[b.ScopeKind] {
		return errors.New("Scope is all, provider, source, server, stack, tag or environment")
	}
	if b.ScopeKind == "all" {
		b.Scope = ""
	} else if b.Scope == "" || len(b.Scope) > 300 {
		return errors.New("Choose what the budget covers")
	}
	if (b.ScopeKind == "server" && !uuidText.MatchString(b.Scope)) || (b.ScopeKind == "stack" && !uuidText.MatchString(strings.SplitN(b.Scope, "/", 2)[0])) {
		return errors.New("Choose a Server or Stack")
	}
	n, err := parseMicros(b.Amount.Amount)
	if err != nil || n <= 0 {
		return errors.New("The budget is a positive amount a month")
	}
	b.Amount.Amount = decimal(n)
	b.Amount.Currency = strings.ToUpper(b.Amount.Currency)
	if !currencyCode.MatchString(b.Amount.Currency) {
		return errors.New("Choose a three-letter currency")
	}
	if b.WarnAt == 0 {
		b.WarnAt = 80
	}
	if b.AlertAt == 0 {
		b.AlertAt = 100
	}
	if b.WarnAt < 1 || b.WarnAt > 1000 || b.AlertAt < 1 || b.AlertAt > 1000 || b.WarnAt > b.AlertAt {
		return errors.New("Warn At and Alert At are percentages, Warn At no higher than Alert At")
	}
	return nil
}

const budgetColumns = `id::text,name,scope_kind,scope,amount::text,currency,warn_at,alert_at,on_forecast,enabled,archived_at,version`

func (m *Module) budgets(ctx context.Context, archived bool) ([]Budget, error) {
	q := `SELECT ` + budgetColumns + ` FROM cost_budgets WHERE archived_at IS NULL ORDER BY name`
	if archived {
		q = `SELECT ` + budgetColumns + ` FROM cost_budgets ORDER BY archived_at IS NOT NULL, name`
	}
	rows, err := m.DB.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Budget{}
	for rows.Next() {
		var b Budget
		if err := rows.Scan(&b.ID, &b.Name, &b.ScopeKind, &b.Scope, &b.Amount.Amount, &b.Amount.Currency, &b.WarnAt, &b.AlertAt, &b.OnForecast, &b.Enabled, &b.ArchivedAt, &b.Version); err != nil {
			return nil, err
		}
		n, _ := parseMicros(b.Amount.Amount)
		b.Amount.Amount = decimal(n)
		out = append(out, b)
	}
	return out, rows.Err()
}

// matcher says whether an entry falls in a budget's scope.
func matcher(b Budget, n names, s Settings) func(entry) bool {
	return func(e entry) bool {
		switch b.ScopeKind {
		case "all":
			return true
		case "provider":
			return e.Provider == b.Scope
		case "source":
			return e.Source == b.Scope
		case "server":
			return e.ServerID == b.Scope
		case "stack":
			return e.ServerID+"/"+e.Stack == b.Scope
		case "tag":
			return e.ServerID != "" && contains(n.servers[e.ServerID].Tags, b.Scope)
		case "environment":
			return e.ServerID != "" && environmentOf(n.servers[e.ServerID].Tags, s.EnvironmentTag) == b.Scope
		}
		return false
	}
}

func scopeLabel(b Budget, n names) string {
	switch b.ScopeKind {
	case "all":
		return "Everything"
	case "provider":
		return "Provider " + providerLabel(b.Scope)
	case "server":
		return "Server " + n.server(b.Scope)
	case "stack":
		server, name, _ := strings.Cut(b.Scope, "/")
		return "Stack " + name + " on " + n.server(server)
	case "tag":
		return "Tag " + b.Scope
	case "environment":
		return "Environment " + b.Scope
	}
	return "Source " + b.Scope
}

// level is a budget's level from its percentages: exceeded at Alert At,
// warning at Warn At or when the forecast passes Alert At.
func level(b Budget, pct, fpct *int) string {
	switch {
	case pct != nil && *pct >= b.AlertAt:
		return "exceeded"
	case pct != nil && *pct >= b.WarnAt, b.OnForecast && fpct != nil && *fpct >= b.AlertAt:
		return "warning"
	}
	return "ok"
}

func percentOf(a, b int64) *int {
	if b <= 0 {
		return nil
	}
	p := int(a * 100 / b)
	return &p
}

// state works out a budget's month from the ledger.
func (m *Module) state(b Budget, lg *ledger, n names, s Settings) BudgetState {
	t := total(pick(lg.Entries, matcher(b, n, s)))
	amount, _ := parseMicros(b.Amount.Amount)
	limit, ok := lg.Rates.convert(amount, b.Amount.Currency, s.Currency)
	st := BudgetState{Budget: b, ScopeLabel: scopeLabel(b, n), Month: monthLabel(lg.Month), Spent: money(t.spend, s.Currency), Forecast: money(t.forecast, s.Currency),
		Limit: money(limit, s.Currency), History: []BudgetResult{}}
	if !ok {
		st.Level = "unknown"
		return st
	}
	st.Percent, st.ForecastPercent = percentOf(t.spend, limit), percentOf(t.forecast, limit)
	if !lg.Current {
		st.ForecastPercent = st.Percent
	}
	st.Level = level(b, st.Percent, st.ForecastPercent)
	return st
}

// checkBudgets works out every budget's current and previous month,
// stores them and raises or resolves its alert.
func (m *Module) checkBudgets(ctx context.Context) {
	s, err := m.settings(ctx)
	if err != nil {
		return
	}
	list, err := m.budgets(ctx, false)
	if err != nil || len(list) == 0 {
		return
	}
	n, err := m.names(ctx)
	if err != nil {
		return
	}
	this := monthStart(m.now())
	for _, month := range []time.Time{this.AddDate(0, -1, 0), this} {
		lg, err := m.month(ctx, month, s)
		if err != nil {
			return
		}
		for _, b := range list {
			st := m.state(b, lg, n, s)
			if st.Level == "unknown" {
				continue
			}
			_, _ = m.DB.Exec(ctx, `INSERT INTO cost_budget_months(budget_id,month,spent,forecast,currency,percent,forecast_percent,level,checked_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,now()) ON CONFLICT(budget_id,month) DO UPDATE SET spent=$3,forecast=$4,currency=$5,percent=$6,forecast_percent=$7,level=$8,checked_at=now()`,
				b.ID, month, st.Spent.Amount, st.Forecast.Amount, s.Currency, st.Percent, st.ForecastPercent, st.Level)
			key := "cost_budget:" + b.ID + ":" + monthLabel(month)
			if !month.Equal(this) || !b.Enabled || st.Level == "ok" {
				if m.Resolve != nil {
					_ = m.Resolve(ctx, key, "Budget "+b.Name+" is within its limits")
				}
				continue
			}
			if m.Raise != nil {
				_ = m.Raise(ctx, budgetAlert(key, b, st, s.AlertAmounts))
			}
		}
	}
}

// budgetAlert is the alert of a budget at warning or past its limit.
// Everyone can see alerts, so amounts are left out unless the settings
// allow them.
func budgetAlert(key string, b Budget, st BudgetState, amounts bool) alerts.Event {
	pct := func(p *int) string {
		if p == nil {
			return "?"
		}
		return fmt.Sprintf("%d %%", *p)
	}
	lvl, title := "warning", "Budget "+b.Name+" is at "+pct(st.Percent)
	if st.Level == "exceeded" {
		lvl, title = "critical", "Budget "+b.Name+" is over its limit"
	}
	msg := fmt.Sprintf("Budget %s (%s) is at %s of its monthly budget for %s, forecast %s.", b.Name, st.ScopeLabel, pct(st.Percent), st.Month, pct(st.ForecastPercent))
	details := map[string]string{"budget": b.Name, "scope": st.ScopeLabel, "month": st.Month, "percent": pct(st.Percent), "forecast": pct(st.ForecastPercent)}
	if amounts {
		msg += fmt.Sprintf(" Spent %s %s of %s %s.", st.Spent.Amount, st.Spent.Currency, st.Limit.Amount, st.Limit.Currency)
		details["spent"] = st.Spent.Amount + " " + st.Spent.Currency
		details["limit"] = st.Limit.Amount + " " + st.Limit.Currency
	}
	return alerts.Event{Key: key, Type: alerts.CostBudget, Level: lvl, Title: title, Message: msg, Details: details}
}

// budgetsFor lists the states of budgets a view shows: for people who see
// only some Servers, budgets on a Server or Stack they can read.
func (m *Module) budgetsFor(ctx context.Context, v *viewer, keep func(Budget) bool) ([]BudgetState, error) {
	s, err := m.settings(ctx)
	if err != nil {
		return nil, err
	}
	list, err := m.budgets(ctx, false)
	if err != nil {
		return nil, err
	}
	n, err := m.names(ctx)
	if err != nil {
		return nil, err
	}
	lg, err := m.month(ctx, monthStart(m.now()), s)
	if err != nil {
		return nil, err
	}
	out := []BudgetState{}
	for _, b := range list {
		if keep != nil && !keep(b) {
			continue
		}
		if !v.full {
			server, _, _ := strings.Cut(b.Scope, "/")
			if (b.ScopeKind != "server" && b.ScopeKind != "stack") || !v.server(server) {
				continue
			}
		}
		st := m.state(b, lg, n, s)
		st.History, err = m.history(ctx, b.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

func (m *Module) history(ctx context.Context, id string) ([]BudgetResult, error) {
	rows, err := m.DB.Query(ctx, `SELECT to_char(month,'YYYY-MM'),level,percent FROM cost_budget_months WHERE budget_id=$1 ORDER BY month DESC LIMIT 6`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BudgetResult{}
	for rows.Next() {
		var r BudgetResult
		if err := rows.Scan(&r.Month, &r.Level, &r.Percent); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (m *Module) budgetCounts(ctx context.Context, v *viewer, month time.Time) (BudgetCounts, error) {
	states, err := m.budgetsFor(ctx, v, nil)
	if err != nil {
		return BudgetCounts{}, err
	}
	var c BudgetCounts
	for _, st := range states {
		c.Total++
		switch st.Level {
		case "warning":
			c.Warning++
		case "exceeded":
			c.Exceeded++
		}
	}
	return c, nil
}
