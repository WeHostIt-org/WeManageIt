package costs

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// entry is one amount of a month, in the reporting currency, attributed
// as far as it goes: a Server, then a Stack and container by allocation.
type entry struct {
	Source, SourceLabel, Provider string
	ServerID, Stack               string
	Service                       string
	// Ref names what an unattached entry is for (an asset, a Guest, a
	// manual cost); Account marks account-level costs no Server can have.
	Ref     string
	Label   string
	Account bool
	// Manual is the manual cost's ID; Pinned entries (a manual cost on a
	// Stack) are not split again.
	Manual string
	Pinned bool
	Spend  int64
	// Forecast is what the entry is expected to reach by the month's end.
	Forecast int64
}

// ledger is a month's entries with how they were converted.
type ledger struct {
	Month    time.Time
	Current  bool
	Currency string
	Rates    Rates
	Entries  []entry
	// Missing are currencies left out of totals for want of a rate.
	Missing []string
	// Splits are each Server's split over Stacks, and Containers each
	// Stack's over its containers.
	Splits     map[string]split
	Containers map[string]map[string]map[string]float64
}

func monthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func daysIn(month time.Time) int { return month.AddDate(0, 1, -1).Day() }

// progress is how much of the month has passed (1 for a past month).
func progress(month, now time.Time) float64 {
	end := month.AddDate(0, 1, 0)
	if !now.Before(end) {
		return 1
	}
	if now.Before(month) {
		return 0
	}
	p := now.Sub(month).Hours() / end.Sub(month).Hours()
	if p < 1.0/float64(24*daysIn(month)) {
		p = 1.0 / float64(24*daysIn(month))
	}
	return p
}

func providerOf(plugin string) string {
	if i := strings.LastIndex(plugin, "."); i >= 0 {
		return plugin[i+1:]
	}
	return plugin
}

// build reads a month's entries: plugin lines and manual costs, converted
// into the reporting currency, then split over Stacks.
func (m *Module) build(ctx context.Context, month time.Time, s Settings) (*ledger, error) {
	now := m.now()
	month = monthStart(month)
	lg := &ledger{Month: month, Current: monthStart(now).Equal(month), Currency: s.Currency}
	var err error
	if lg.Rates, err = m.ratesFor(ctx, month, now, s.Overrides); err != nil {
		return nil, err
	}
	missing := map[string]bool{}
	conv := func(n int64, cur string) (int64, bool) {
		v, ok := lg.Rates.convert(n, cur, s.Currency)
		if !ok {
			missing[cur] = true
		}
		return v, ok
	}
	if err := m.lineEntries(ctx, lg, s, now, conv); err != nil {
		return nil, err
	}
	if err := m.manualEntries(ctx, lg, now, conv); err != nil {
		return nil, err
	}
	for c := range missing {
		lg.Missing = append(lg.Missing, c)
	}
	sort.Strings(lg.Missing)
	if err := m.allocate(ctx, lg, s, now); err != nil {
		return nil, err
	}
	return lg, nil
}

func (m *Module) lineEntries(ctx context.Context, lg *ledger, s Settings, now time.Time, conv func(int64, string) (int64, bool)) error {
	rows, err := m.DB.Query(ctx, `SELECT l.source_id,s.label,s.plugin,l.provider,COALESCE(l.server_id::text,''),l.kind,l.service,l.ref_kind,l.ref_id,l.description,
 l.amount::text,l.currency,COALESCE(l.tax::text,''),l.attributed
FROM cost_lines l JOIN cost_sources s ON s.id=l.source_id WHERE l.month=$1 AND NOT l.superseded`, lg.Month)
	if err != nil {
		return err
	}
	defer rows.Close()
	type raw struct {
		e    entry
		kind string
	}
	var all []raw
	forecasts := map[string]bool{}
	for rows.Next() {
		var r raw
		var plugin, refKind, refID, desc, amount, cur, tax, attributed string
		if err := rows.Scan(&r.e.Source, &r.e.SourceLabel, &plugin, &r.e.Provider, &r.e.ServerID, &r.kind, &r.e.Service, &refKind, &refID, &desc, &amount, &cur, &tax, &attributed); err != nil {
			return err
		}
		if r.e.Provider == "" {
			r.e.Provider = providerOf(plugin)
		}
		n, _ := parseMicros(amount)
		if s.IncludeTax && tax != "" {
			t, _ := parseMicros(tax)
			n += t
		}
		v, ok := conv(n, cur)
		if !ok {
			continue
		}
		r.e.Account = attributed == "account"
		r.e.Label = desc
		if refKind != "" {
			r.e.Ref = refKind + "/" + refID
		}
		if r.kind == "forecast" {
			r.e.Forecast = v
			forecasts[r.e.Source] = true
		} else {
			r.e.Spend = v
		}
		all = append(all, r)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// A source that forecasts sends forecast lines; for the others the
	// month's estimates run on at their rate so far, and invoiced amounts
	// stand. Past months' forecast is what they cost.
	p := progress(lg.Month, now)
	for _, r := range all {
		e := r.e
		switch {
		case r.kind == "forecast":
			if !lg.Current {
				continue
			}
		case !lg.Current:
			e.Forecast = e.Spend
		case forecasts[e.Source]:
		case r.kind == "estimate" && p > 0:
			e.Forecast = int64(float64(e.Spend) / p)
		default:
			e.Forecast = e.Spend
		}
		lg.Entries = append(lg.Entries, e)
	}
	return nil
}

// manualCost is a manual cost as stored.
type manualCost struct {
	ID, Name, Category, TargetKind, Target string
	Amount                                 int64
	Currency, Cadence                      string
	Starts                                 time.Time
	Ends                                   *time.Time
	Split                                  string
}

// monthly is what a manual cost adds to a month: a monthly cost each
// month it runs, a yearly one a twelfth, a one-off cost in its month.
func (c manualCost) monthly(month time.Time) int64 {
	start := monthStart(c.Starts)
	if month.Before(start) || (c.Ends != nil && month.After(monthStart(*c.Ends))) {
		return 0
	}
	switch c.Cadence {
	case "yearly":
		return c.Amount / 12
	case "once":
		if month.Equal(start) {
			return c.Amount
		}
		return 0
	}
	return c.Amount
}

func (m *Module) manualCosts(ctx context.Context) ([]manualCost, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,category,target_kind,target,amount::text,currency,cadence,starts,ends,split FROM cost_manual ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []manualCost
	for rows.Next() {
		var c manualCost
		var amount string
		if err := rows.Scan(&c.ID, &c.Name, &c.Category, &c.TargetKind, &c.Target, &amount, &c.Currency, &c.Cadence, &c.Starts, &c.Ends, &c.Split); err != nil {
			return nil, err
		}
		c.Amount, _ = parseMicros(amount)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (m *Module) manualEntries(ctx context.Context, lg *ledger, now time.Time, conv func(int64, string) (int64, bool)) error {
	list, err := m.manualCosts(ctx)
	if err != nil {
		return err
	}
	p := progress(lg.Month, now)
	for _, c := range list {
		full := c.monthly(lg.Month)
		if full == 0 {
			continue
		}
		v, ok := conv(full, c.Currency)
		if !ok {
			continue
		}
		spend := v
		if lg.Current && c.Cadence != "once" {
			spend = fraction(v, p)
		}
		base := entry{Source: "manual", SourceLabel: "Manual Costs", Provider: "manual", Service: strings.ToLower(c.Category), Manual: c.ID, Label: c.Name, Ref: "manual/" + c.ID}
		add := func(e entry, share float64) {
			e.Spend, e.Forecast = fraction(spend, share), fraction(v, share)
			lg.Entries = append(lg.Entries, e)
		}
		switch c.TargetKind {
		case "server":
			e := base
			e.ServerID = c.Target
			add(e, 1)
		case "stack":
			e := base
			e.ServerID, e.Stack, _ = strings.Cut(c.Target, "/")
			e.Pinned = true
			add(e, 1)
		case "tag":
			shares, err := m.tagShares(ctx, c.Target, c.Split, lg.Month)
			if err != nil {
				return err
			}
			if len(shares) == 0 {
				e := base
				e.Label = c.Name + " (no Server has tag " + c.Target + ")"
				add(e, 1)
			}
			for id, sh := range shares {
				e := base
				e.ServerID = id
				add(e, sh)
			}
		case "proxmox-node":
			base.Provider = "proxmox"
			guests, err := m.nodeGuests(ctx, c.Target, c.Split)
			if err != nil {
				return err
			}
			if len(guests) == 0 {
				e := base
				e.Label = c.Name + " (no Guests on " + c.Target + ")"
				add(e, 1)
			}
			for _, g := range guests {
				e := base
				e.ServerID = g.Server
				if g.Server == "" {
					e.Label = c.Name + ": Guest " + g.Name + " (no Server)"
					e.Ref = "proxmox-guest/" + g.Key
				}
				add(e, g.Share)
			}
		default:
			e := base
			e.Account = true
			add(e, 1)
		}
	}
	return nil
}

// tagShares splits a tag's cost over the Servers carrying the tag: evenly,
// or by their CPU or memory capacity.
func (m *Module) tagShares(ctx context.Context, tag, basis string, month time.Time) (map[string]float64, error) {
	rows, err := m.DB.Query(ctx, `SELECT e.id::text, COALESCE(c.cpu_cores,0), COALESCE(c.mem_gib,0) FROM environments e
LEFT JOIN LATERAL (SELECT cpu_cores, mem_gib FROM cost_capacity_daily WHERE server_id=e.id AND day < $2 ORDER BY day DESC LIMIT 1) c ON true
WHERE $1 = ANY(e.tags)`, tag, month.AddDate(0, 1, 0))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	w := map[string]float64{}
	for rows.Next() {
		var id string
		var cpu, mem float64
		if err := rows.Scan(&id, &cpu, &mem); err != nil {
			return nil, err
		}
		switch basis {
		case "cpu":
			w[id] = cpu
		case "memory":
			w[id] = mem
		default:
			w[id] = 1
		}
	}
	if err := rows.Err(); err != nil || len(w) == 0 {
		return nil, err
	}
	return weights(w), nil
}

// guest is a Proxmox Guest's part of its node's cost.
type guest struct {
	Key, Name, Server string
	Share             float64
}

// nodeGuests splits a Proxmox node ("<integration>/<node>") over its
// Guests (templates aside) by their configured vCPUs, memory or evenly,
// each tied to the Server the inventory merged it with.
func (m *Module) nodeGuests(ctx context.Context, node, basis string) ([]guest, error) {
	rows, err := m.DB.Query(ctx, `SELECT g.key, g.name, g.facts,
 COALESCE((SELECT s.perm_id FROM inventory_assets s WHERE s.kind='server' AND s.perm_kind='server' AND s.state<>'removed'
   AND (s.id=COALESCE(g.merged_into,g.id) OR s.merged_into=COALESCE(g.merged_into,g.id)) LIMIT 1),'')
FROM inventory_edges e JOIN inventory_assets n ON n.id=e.to_id JOIN inventory_assets g ON g.id=e.from_id
WHERE n.key=$1 AND e.type='runs-on' AND e.state='active' AND g.kind='proxmox-guest' AND g.state<>'removed'
ORDER BY g.name`, "proxmox-node:"+node)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []guest
	w := map[string]float64{}
	for rows.Next() {
		var g guest
		var raw []byte
		if err := rows.Scan(&g.Key, &g.Name, &raw, &g.Server); err != nil {
			return nil, err
		}
		var f struct {
			CPUs     float64 `json:"cpus"`
			Memory   float64 `json:"memory"`
			Template bool    `json:"template"`
		}
		_ = json.Unmarshal(raw, &f)
		if f.Template {
			continue
		}
		switch basis {
		case "cpu":
			w[g.Key] = f.CPUs
		case "memory":
			w[g.Key] = f.Memory
		default:
			w[g.Key] = 1
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	shares := weights(w)
	for i := range out {
		out[i].Share = shares[out[i].Key]
	}
	return out, nil
}

// allocate splits each Server's entries over its Stacks for the month.
func (m *Module) allocate(ctx context.Context, lg *ledger, s Settings, now time.Time) error {
	last := lg.Month.AddDate(0, 1, -1)
	if lg.Current {
		last = now.Truncate(24 * time.Hour)
	}
	var all []string
	for d := lg.Month; !d.After(last); d = d.AddDate(0, 0, 1) {
		all = append(all, d.Format("2006-01-02"))
	}
	usage, containers, err := m.usage(ctx, lg.Month, last)
	if err != nil {
		return err
	}
	lg.Splits = map[string]split{}
	lg.Containers = containers
	var out []entry
	for _, e := range lg.Entries {
		if e.ServerID == "" || e.Pinned || e.Stack != "" {
			out = append(out, e)
			continue
		}
		sp, ok := lg.Splits[e.ServerID]
		if !ok {
			basis := s.Allocation
			if b := s.ServerAllocation[e.ServerID]; b != "" {
				basis = b
			}
			sp = splitMonth(usage[e.ServerID], all, basis, s.Idle == "show")
			lg.Splits[e.ServerID] = sp
		}
		if len(sp.Shares) == 0 {
			out = append(out, e)
			continue
		}
		spend, forecast := divide(e.Spend, sp.Shares), divide(e.Forecast, sp.Shares)
		for stack := range sp.Shares {
			x := e
			x.Stack = stack
			x.Spend, x.Forecast = spend[stack], forecast[stack]
			out = append(out, x)
		}
	}
	lg.Entries = out
	return nil
}

// usage reads the month's daily use per Server and Stack, and each
// Stack's split over its containers (core-hours and GiB-hours, half each).
func (m *Module) usage(ctx context.Context, from, to time.Time) (map[string]map[string]day, map[string]map[string]map[string]float64, error) {
	rows, err := m.DB.Query(ctx, `SELECT day::text,server_id::text,stack,container,cpu_core_hours,mem_gib_hours FROM cost_usage_daily WHERE day BETWEEN $1 AND $2`, from, to)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := map[string]map[string]day{}
	ctr := map[string]map[string]map[string]use{}
	for rows.Next() {
		var date, server, stack, container string
		var u use
		if err := rows.Scan(&date, &server, &stack, &container, &u.CPU, &u.Mem); err != nil {
			return nil, nil, err
		}
		if out[server] == nil {
			out[server] = map[string]day{}
		}
		d := out[server][date]
		if d.Stacks == nil {
			d.Stacks = map[string]use{}
		}
		su := d.Stacks[stack]
		su.CPU += u.CPU
		su.Mem += u.Mem
		d.Stacks[stack] = su
		out[server][date] = d
		if ctr[server] == nil {
			ctr[server] = map[string]map[string]use{}
		}
		if ctr[server][stack] == nil {
			ctr[server][stack] = map[string]use{}
		}
		cu := ctr[server][stack][container]
		cu.CPU += u.CPU
		cu.Mem += u.Mem
		ctr[server][stack][container] = cu
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	caps, err := m.DB.Query(ctx, `SELECT day::text,server_id::text,cpu_cores,mem_gib FROM cost_capacity_daily WHERE day BETWEEN $1 AND $2`, from, to)
	if err != nil {
		return nil, nil, err
	}
	defer caps.Close()
	for caps.Next() {
		var date, server string
		var cpu, mem float64
		if err := caps.Scan(&date, &server, &cpu, &mem); err != nil {
			return nil, nil, err
		}
		if d, ok := out[server][date]; ok {
			d.Capacity = use{CPU: cpu * 24, Mem: mem * 24}
			out[server][date] = d
		}
	}
	shares := map[string]map[string]map[string]float64{}
	for server, stacks := range ctr {
		shares[server] = map[string]map[string]float64{}
		for stack, cs := range stacks {
			var cpu, mem float64
			for _, u := range cs {
				cpu += u.CPU
				mem += u.Mem
			}
			sh := map[string]float64{}
			for c, u := range cs {
				a, b := 1/float64(len(cs)), 1/float64(len(cs))
				if cpu > 0 {
					a = u.CPU / cpu
				}
				if mem > 0 {
					b = u.Mem / mem
				}
				sh[c] = (a + b) / 2
			}
			shares[server][stack] = sh
		}
	}
	return out, shares, caps.Err()
}

func monthLabel(t time.Time) string { return t.Format("2006-01") }

func parseMonth(s string, now time.Time) (time.Time, error) {
	if s == "" {
		return monthStart(now), nil
	}
	t, err := time.Parse("2006-01", s)
	if err != nil {
		return time.Time{}, fmt.Errorf("month is YYYY-MM")
	}
	return t, nil
}
