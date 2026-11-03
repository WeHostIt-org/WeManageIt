package costs

import (
	"context"
	"errors"
	"sort"
	"time"
)

var errBadDimension = errors.New("by is server, stack, provider, source, service, tag, environment or unattached")

// SourceView is a cost source's state, for administrators.
type SourceView struct {
	ID       string     `json:"id"`
	Kind     string     `json:"kind"`
	Label    string     `json:"label"`
	State    string     `json:"state"`
	LastRun  *time.Time `json:"lastRun"`
	LastOK   *time.Time `json:"lastOk"`
	Error    string     `json:"error"`
	Invalid  int        `json:"invalid"`
	Lines    int        `json:"lines"`
	Provider string     `json:"provider"`
}

// Summary is the Cost page's header and overview.
type Summary struct {
	Month     string `json:"month"`
	Current   bool   `json:"current"`
	Currency  string `json:"currency"`
	Spend     Money  `json:"spend"`
	Forecast  Money  `json:"forecast"`
	LastMonth Money  `json:"lastMonth"`
	// Rates says which rates converted the totals; Missing lists
	// currencies left out for want of a rate.
	Rates   string   `json:"rates"`
	Missing []string `json:"missing"`
	// Unattached is what no Server carries (administrators only).
	Unattached Money        `json:"unattached"`
	Sources    []SourceView `json:"sources"`
	Budgets    BudgetCounts `json:"budgets"`
	TopServers []Row        `json:"topServers"`
	TopStacks  []Row        `json:"topStacks"`
	Changes    []Row        `json:"changes"`
	// Restricted is set when the figures leave out what the person cannot
	// read.
	Restricted bool `json:"restricted"`
	CanManage  bool `json:"canManage"`
}

// BudgetCounts count budgets by this month's level.
type BudgetCounts struct {
	Total    int `json:"total"`
	Warning  int `json:"warning"`
	Exceeded int `json:"exceeded"`
}

func (m *Module) summary(ctx context.Context, v *viewer, month time.Time, s Settings) (Summary, error) {
	lg, err := m.month(ctx, month, s)
	if err != nil {
		return Summary{}, err
	}
	prev, err := m.month(ctx, month.AddDate(0, -1, 0), s)
	if err != nil {
		return Summary{}, err
	}
	es := v.filter(lg.Entries)
	t, p := total(es), total(v.filter(prev.Entries))
	out := Summary{Month: monthLabel(month), Current: lg.Current, Currency: s.Currency, Spend: money(t.spend, s.Currency), Forecast: money(t.forecast, s.Currency),
		LastMonth: money(p.spend, s.Currency), Rates: lg.Rates.Note, Missing: lg.Missing, Unattached: money(0, s.Currency), Sources: []SourceView{},
		TopServers: []Row{}, TopStacks: []Row{}, Changes: []Row{}, Restricted: v.limits, CanManage: v.full}
	if out.Missing == nil {
		out.Missing = []string{}
	}
	if v.full {
		var un int64
		for _, e := range es {
			if e.ServerID == "" {
				un += e.Spend
			}
		}
		out.Unattached = money(un, s.Currency)
		if out.Sources, err = m.sources(ctx); err != nil {
			return out, err
		}
	}
	servers, err := m.breakdown(ctx, v, "server", month, s)
	if err != nil {
		return out, err
	}
	stacks, err := m.breakdown(ctx, v, "stack", month, s)
	if err != nil {
		return out, err
	}
	out.TopServers, out.TopStacks = head(servers, 5), head(stacks, 5)
	changes := append([]Row(nil), servers...)
	sort.Slice(changes, func(i, j int) bool { return delta(changes[i]) > delta(changes[j]) })
	for _, r := range changes {
		if len(out.Changes) == 5 || delta(r) == 0 {
			break
		}
		out.Changes = append(out.Changes, r)
	}
	out.Budgets, err = m.budgetCounts(ctx, v, month)
	out.Restricted = v.limits
	return out, err
}

// delta is how far a row moved from last month, either way.
func delta(r Row) int64 {
	a, _ := parseMicros(r.Forecast.Amount)
	b, _ := parseMicros(r.LastMonth.Amount)
	return abs(a - b)
}

func head(rs []Row, n int) []Row {
	if len(rs) > n {
		return rs[:n]
	}
	return rs
}

func (m *Module) sources(ctx context.Context) ([]SourceView, error) {
	rows, err := m.DB.Query(ctx, `SELECT s.id,s.kind,s.label,s.state,s.last_run,s.last_ok,s.error,s.invalid,s.plugin,
 (SELECT count(*) FROM cost_lines l WHERE l.source_id=s.id) FROM cost_sources s ORDER BY s.kind DESC, s.label`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SourceView{}
	for rows.Next() {
		var sv SourceView
		var plugin string
		if err := rows.Scan(&sv.ID, &sv.Kind, &sv.Label, &sv.State, &sv.LastRun, &sv.LastOK, &sv.Error, &sv.Invalid, &plugin, &sv.Lines); err != nil {
			return nil, err
		}
		sv.Provider = providerLabel(providerOf(plugin))
		if sv.Kind == "manual" {
			sv.Provider = "Manual"
			sv.Lines = 0
		}
		out = append(out, sv)
	}
	return out, rows.Err()
}

// TrendMonth is one month of the trend.
type TrendMonth struct {
	Month    string           `json:"month"`
	Spend    Money            `json:"spend"`
	Forecast Money            `json:"forecast"`
	Parts    map[string]Money `json:"parts"`
}

// trend is the last months' spend, split by provider (or another
// dimension), for everything or one Server or Stack.
func (m *Module) trend(ctx context.Context, v *viewer, months int, by string, keep func(entry) bool, s Settings) ([]TrendMonth, error) {
	n, err := m.names(ctx)
	if err != nil {
		return nil, err
	}
	f, ok := m.dimension(by, n, s)
	if !ok {
		return nil, errBadDimension
	}
	this := monthStart(m.now())
	out := []TrendMonth{}
	for i := months - 1; i >= 0; i-- {
		lg, err := m.month(ctx, this.AddDate(0, -i, 0), s)
		if err != nil {
			return nil, err
		}
		var es []entry
		for _, e := range v.filter(lg.Entries) {
			if keep == nil || keep(e) {
				es = append(es, e)
			}
		}
		t := total(es)
		tm := TrendMonth{Month: monthLabel(lg.Month), Spend: money(t.spend, s.Currency), Forecast: money(t.forecast, s.Currency), Parts: map[string]Money{}}
		g, labels, _ := group(es, f)
		for k, x := range g {
			tm.Parts[labels[k]] = money(x.spend, s.Currency)
		}
		out = append(out, tm)
	}
	return out, nil
}

// Item is one cost of a Server or Stack: a provider line or manual cost,
// summed over the Stacks it was split over.
type Item struct {
	Source   string `json:"source"`
	Provider string `json:"provider"`
	Service  string `json:"service"`
	Label    string `json:"label"`
	Ref      string `json:"ref"`
	Manual   string `json:"manual,omitempty"`
	Spend    Money  `json:"spend"`
	Forecast Money  `json:"forecast"`
}

func items(es []entry, currency string) []Item {
	type k struct{ src, ref, label, svc, manual string }
	by := map[k]*sums{}
	prov := map[k]string{}
	var order []k
	for _, e := range es {
		key := k{e.SourceLabel, e.Ref, e.Label, e.Service, e.Manual}
		if by[key] == nil {
			by[key] = &sums{}
			prov[key] = providerLabel(e.Provider)
			order = append(order, key)
		}
		by[key].spend += e.Spend
		by[key].forecast += e.Forecast
	}
	out := []Item{}
	for _, key := range order {
		out = append(out, Item{Source: key.src, Provider: prov[key], Service: key.svc, Label: key.label, Ref: key.ref, Manual: key.manual,
			Spend: money(by[key].spend, currency), Forecast: money(by[key].forecast, currency)})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := parseMicros(out[i].Forecast.Amount)
		b, _ := parseMicros(out[j].Forecast.Amount)
		return a > b
	})
	return out
}

// Part is one Stack's or container's part of a Server's or Stack's cost.
type Part struct {
	Key      string  `json:"key"`
	Label    string  `json:"label"`
	StackID  string  `json:"stackId,omitempty"`
	Share    float64 `json:"share"`
	Spend    Money   `json:"spend"`
	Forecast Money   `json:"forecast"`
}

// ServerCost is a Server's Cost tab.
type ServerCost struct {
	ServerID  string `json:"serverId"`
	Name      string `json:"name"`
	Month     string `json:"month"`
	Current   bool   `json:"current"`
	Currency  string `json:"currency"`
	Spend     Money  `json:"spend"`
	Forecast  Money  `json:"forecast"`
	LastMonth Money  `json:"lastMonth"`
	Rates     string `json:"rates"`
	// Basis is how the cost is split over Stacks; EstimatedDays counts
	// days split evenly for want of usage data, out of Days.
	Basis         string        `json:"basis"`
	Idle          string        `json:"idle"`
	EstimatedDays int           `json:"estimatedDays"`
	Days          int           `json:"days"`
	Items         []Item        `json:"items"`
	Stacks        []Part        `json:"stacks"`
	Trend         []TrendMonth  `json:"trend"`
	Budgets       []BudgetState `json:"budgets"`
	CanManage     bool          `json:"canManage"`
}

func (m *Module) serverCost(ctx context.Context, v *viewer, id string, month time.Time, s Settings) (ServerCost, error) {
	n, err := m.names(ctx)
	if err != nil {
		return ServerCost{}, err
	}
	lg, err := m.month(ctx, month, s)
	if err != nil {
		return ServerCost{}, err
	}
	prev, err := m.month(ctx, month.AddDate(0, -1, 0), s)
	if err != nil {
		return ServerCost{}, err
	}
	mine := func(e entry) bool { return e.ServerID == id }
	es, ps := pick(lg.Entries, mine), pick(prev.Entries, mine)
	t, p := total(es), total(ps)
	basis := s.Allocation
	if b := s.ServerAllocation[id]; b != "" {
		basis = b
	}
	sp := lg.Splits[id]
	out := ServerCost{ServerID: id, Name: n.server(id), Month: monthLabel(month), Current: lg.Current, Currency: s.Currency,
		Spend: money(t.spend, s.Currency), Forecast: money(t.forecast, s.Currency), LastMonth: money(p.spend, s.Currency), Rates: lg.Rates.Note,
		Basis: basis, Idle: s.Idle, EstimatedDays: sp.Estimated, Days: sp.Days, Items: items(es, s.Currency), Stacks: []Part{}, CanManage: v.full}
	g, _, _ := group(es, func(e entry) [][2]string { return [][2]string{{e.Stack, stackLabel(e.Stack)}} })
	for stack, x := range g {
		if stack == "" {
			continue
		}
		share := 0.0
		if t.spend != 0 {
			share = float64(x.spend) / float64(t.spend)
		} else if t.forecast != 0 {
			share = float64(x.forecast) / float64(t.forecast)
		}
		out.Stacks = append(out.Stacks, Part{Key: stack, Label: stackLabel(stack), StackID: n.stacks[id+"/"+stack], Share: share,
			Spend: money(x.spend, s.Currency), Forecast: money(x.forecast, s.Currency)})
	}
	sortParts(out.Stacks)
	if out.Trend, err = m.trend(ctx, v, 13, "provider", mine, s); err != nil {
		return out, err
	}
	out.Budgets, err = m.budgetsFor(ctx, v, func(b Budget) bool {
		switch b.ScopeKind {
		case "all":
			return true
		case "server":
			return b.Scope == id
		case "tag":
			return contains(n.servers[id].Tags, b.Scope)
		case "environment":
			return environmentOf(n.servers[id].Tags, s.EnvironmentTag) == b.Scope
		}
		return false
	})
	return out, err
}

// StackCost is a Stack's Cost tab.
type StackCost struct {
	StackID       string        `json:"stackId"`
	Name          string        `json:"name"`
	ServerID      string        `json:"serverId"`
	Server        string        `json:"server"`
	Month         string        `json:"month"`
	Current       bool          `json:"current"`
	Currency      string        `json:"currency"`
	Spend         Money         `json:"spend"`
	Forecast      Money         `json:"forecast"`
	LastMonth     Money         `json:"lastMonth"`
	Rates         string        `json:"rates"`
	Share         float64       `json:"share"`
	Basis         string        `json:"basis"`
	EstimatedDays int           `json:"estimatedDays"`
	Days          int           `json:"days"`
	Containers    []Part        `json:"containers"`
	Items         []Item        `json:"items"`
	Trend         []TrendMonth  `json:"trend"`
	Budgets       []BudgetState `json:"budgets"`
}

func (m *Module) stackCost(ctx context.Context, v *viewer, server, name, stackID string, month time.Time, s Settings) (StackCost, error) {
	n, err := m.names(ctx)
	if err != nil {
		return StackCost{}, err
	}
	lg, err := m.month(ctx, month, s)
	if err != nil {
		return StackCost{}, err
	}
	prev, err := m.month(ctx, month.AddDate(0, -1, 0), s)
	if err != nil {
		return StackCost{}, err
	}
	mine := func(e entry) bool { return e.ServerID == server && e.Stack == name }
	es := pick(lg.Entries, mine)
	t, p := total(es), total(pick(prev.Entries, mine))
	st := total(pick(lg.Entries, func(e entry) bool { return e.ServerID == server }))
	basis := s.Allocation
	if b := s.ServerAllocation[server]; b != "" {
		basis = b
	}
	sp := lg.Splits[server]
	out := StackCost{StackID: stackID, Name: name, ServerID: server, Server: n.server(server), Month: monthLabel(month), Current: lg.Current, Currency: s.Currency,
		Spend: money(t.spend, s.Currency), Forecast: money(t.forecast, s.Currency), LastMonth: money(p.spend, s.Currency), Rates: lg.Rates.Note,
		Basis: basis, EstimatedDays: sp.Estimated, Days: sp.Days, Containers: []Part{}, Items: items(es, s.Currency)}
	if st.forecast != 0 {
		out.Share = float64(t.forecast) / float64(st.forecast)
	}
	shares := lg.Containers[server][name]
	if len(shares) > 0 {
		spend, forecast := divide(t.spend, shares), divide(t.forecast, shares)
		for c, sh := range shares {
			out.Containers = append(out.Containers, Part{Key: c, Label: c, Share: sh, Spend: money(spend[c], s.Currency), Forecast: money(forecast[c], s.Currency)})
		}
		sortParts(out.Containers)
	}
	if out.Trend, err = m.trend(ctx, v, 13, "provider", mine, s); err != nil {
		return out, err
	}
	out.Budgets, err = m.budgetsFor(ctx, v, func(b Budget) bool {
		switch b.ScopeKind {
		case "all":
			return true
		case "server":
			return b.Scope == server
		case "stack":
			return b.Scope == server+"/"+name
		case "tag":
			return contains(n.servers[server].Tags, b.Scope)
		case "environment":
			return environmentOf(n.servers[server].Tags, s.EnvironmentTag) == b.Scope
		}
		return false
	})
	return out, err
}

func pick(es []entry, keep func(entry) bool) []entry {
	var out []entry
	for _, e := range es {
		if keep(e) {
			out = append(out, e)
		}
	}
	return out
}

func sortParts(ps []Part) {
	sort.Slice(ps, func(i, j int) bool {
		if ps[i].Share != ps[j].Share {
			return ps[i].Share > ps[j].Share
		}
		return ps[i].Label < ps[j].Label
	})
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
