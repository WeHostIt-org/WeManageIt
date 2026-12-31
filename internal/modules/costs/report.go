package costs

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
)

// viewer is who reads costs: administrators see everything; people with
// the View Costs right only the Servers (and their Stacks) they can read,
// and never account-level or unattached costs.
type viewer struct {
	ctx    context.Context
	m      *Module
	user   string
	full   bool
	mu     sync.Mutex
	can    map[string]bool
	limits bool
}

func (m *Module) viewerOf(r *http.Request) *viewer {
	u := platform.CurrentUser(r)
	role := u.Role
	if d, ok := platform.DelegationFrom(r.Context()); ok {
		role = d.Role
	}
	return &viewer{ctx: r.Context(), m: m, user: u.ID, full: role == "admin", can: map[string]bool{}}
}

func (v *viewer) server(id string) bool {
	if v.full {
		return true
	}
	if id == "" {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	ok, done := v.can[id]
	if !done {
		ok = v.m.CanRead != nil && v.m.CanRead(v.ctx, v.user, "server", id)
		v.can[id] = ok
	}
	if !ok {
		v.limits = true
	}
	return ok
}

func (v *viewer) filter(es []entry) []entry {
	if v.full {
		return es
	}
	out := make([]entry, 0, len(es))
	for _, e := range es {
		if v.server(e.ServerID) {
			out = append(out, e)
		} else {
			v.limits = true
		}
	}
	return out
}

// ledgers caches built months briefly; any change clears it.
type ledgerCache struct {
	mu   sync.Mutex
	at   map[string]time.Time
	data map[string]*ledger
}

var cache = ledgerCache{at: map[string]time.Time{}, data: map[string]*ledger{}}

func (c *ledgerCache) clear() {
	c.mu.Lock()
	c.at, c.data = map[string]time.Time{}, map[string]*ledger{}
	c.mu.Unlock()
}

func (m *Module) month(ctx context.Context, month time.Time, s Settings) (*ledger, error) {
	key := fmt.Sprintf("%s|%s|%d|%s|%s|%t", monthLabel(month), s.Currency, s.Version, s.Allocation, s.Idle, s.IncludeTax)
	cache.mu.Lock()
	if at, ok := cache.at[key]; ok && m.now().Sub(at) < time.Minute {
		lg := cache.data[key]
		cache.mu.Unlock()
		return lg, nil
	}
	cache.mu.Unlock()
	lg, err := m.build(ctx, month, s)
	if err != nil {
		return nil, err
	}
	cache.mu.Lock()
	cache.at[key], cache.data[key] = m.now(), lg
	cache.mu.Unlock()
	return lg, nil
}

// Forecasts returns what each Server is expected to cost this month, in the
// reporting currency (docs/RIGHT-SIZING.md).
func (m *Module) Forecasts(ctx context.Context) (map[string]float64, string, error) {
	s, err := m.settings(ctx)
	if err != nil {
		return nil, "", err
	}
	lg, err := m.month(ctx, monthStart(m.now()), s)
	if err != nil {
		return nil, "", err
	}
	out := map[string]float64{}
	for _, e := range lg.Entries {
		if e.ServerID != "" {
			out[e.ServerID] += float64(e.Forecast) / 1e6
		}
	}
	return out, s.Currency, nil
}

// ServerSpend is what a Server, or without an ID everything that belongs to
// none, came to in a month, in hundredths of a currency.
type ServerSpend struct {
	ServerID        string
	Spend, Forecast int64
}

// ByServer returns a month's costs by Server, in any currency there is a rate
// for (docs/BUSINESS.md). missing are currencies that were left out.
func (m *Module) ByServer(ctx context.Context, month time.Time, currency string) (list []ServerSpend, missing []string, err error) {
	s, err := m.settings(ctx)
	if err != nil {
		return nil, nil, err
	}
	lg, err := m.month(ctx, monthStart(month), s)
	if err != nil {
		return nil, nil, err
	}
	missing = slices.Clone(lg.Missing)
	at, sums := map[string]int{}, []ServerSpend{}
	for _, e := range lg.Entries {
		i, ok := at[e.ServerID]
		if !ok {
			i = len(sums)
			at[e.ServerID] = i
			sums = append(sums, ServerSpend{ServerID: e.ServerID})
		}
		sums[i].Spend += e.Spend
		sums[i].Forecast += e.Forecast
	}
	for _, x := range sums {
		var ok bool
		if x.Spend, ok = lg.Rates.convert(x.Spend, s.Currency, currency); !ok {
			return nil, append(missing, s.Currency), nil
		}
		x.Forecast, _ = lg.Rates.convert(x.Forecast, s.Currency, currency)
		x.Spend, x.Forecast = (x.Spend+5000)/10000, (x.Forecast+5000)/10000
		list = append(list, x)
	}
	return list, missing, nil
}

// servers are Server names and tags; stacks saved Stacks' IDs by
// <server>/<name>.
type names struct {
	servers map[string]serverInfo
	stacks  map[string]string
}

type serverInfo struct {
	Name string
	Tags []string
}

func (m *Module) names(ctx context.Context) (names, error) {
	n := names{servers: map[string]serverInfo{}, stacks: map[string]string{}}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,COALESCE(tags,'{}') FROM environments`)
	if err != nil {
		return n, err
	}
	for rows.Next() {
		var id string
		var s serverInfo
		if err := rows.Scan(&id, &s.Name, &s.Tags); err != nil {
			rows.Close()
			return n, err
		}
		n.servers[id] = s
	}
	rows.Close()
	if rows, err := m.DB.Query(ctx, `SELECT id::text,environment_id::text,name FROM stacks`); err == nil {
		for rows.Next() {
			var id, env, name string
			if rows.Scan(&id, &env, &name) == nil {
				n.stacks[env+"/"+name] = id
			}
		}
		rows.Close()
	}
	return n, nil
}

func (n names) server(id string) string {
	if s, ok := n.servers[id]; ok {
		return s.Name
	}
	if id == "" {
		return ""
	}
	return "Removed Server"
}

func stackLabel(s string) string {
	switch s {
	case noStack:
		return "No Stack"
	case idleStack:
		return "Idle"
	}
	return s
}

// environmentOf is a Server's Environment: the value of its tag
// <key>:<value> or <key>=<value>.
func environmentOf(tags []string, key string) string {
	if key == "" {
		return ""
	}
	for _, t := range tags {
		for _, sep := range []string{":", "="} {
			if v, ok := strings.CutPrefix(t, key+sep); ok && v != "" {
				return v
			}
		}
	}
	return ""
}

// Row is one line of a breakdown.
type Row struct {
	Key       string   `json:"key"`
	Label     string   `json:"label"`
	ServerID  string   `json:"serverId,omitempty"`
	StackID   string   `json:"stackId,omitempty"`
	Server    string   `json:"server,omitempty"`
	Spend     Money    `json:"spend"`
	Forecast  Money    `json:"forecast"`
	LastMonth Money    `json:"lastMonth"`
	Change    *float64 `json:"change"`
	// Trend is the spend of the last six months, oldest first.
	Trend []string `json:"trend"`
	// Account marks account-level costs; Source is where an unattached
	// cost comes from.
	Account bool   `json:"account,omitempty"`
	Source  string `json:"source,omitempty"`
}

// keyFn groups an entry under keys (several for tags) with labels.
type keyFn func(e entry) [][2]string

func (m *Module) dimension(by string, n names, s Settings) (keyFn, bool) {
	switch by {
	case "server":
		return func(e entry) [][2]string {
			if e.ServerID == "" {
				return nil
			}
			return [][2]string{{e.ServerID, n.server(e.ServerID)}}
		}, true
	case "stack":
		return func(e entry) [][2]string {
			if e.ServerID == "" || e.Stack == "" {
				return nil
			}
			return [][2]string{{e.ServerID + "/" + e.Stack, stackLabel(e.Stack)}}
		}, true
	case "provider":
		return func(e entry) [][2]string { return [][2]string{{e.Provider, providerLabel(e.Provider)}} }, true
	case "source":
		return func(e entry) [][2]string { return [][2]string{{e.Source, e.SourceLabel}} }, true
	case "service":
		return func(e entry) [][2]string {
			svc := e.Service
			if svc == "" {
				svc = "other"
			}
			return [][2]string{{svc, svc}}
		}, true
	case "tag":
		return func(e entry) [][2]string {
			var out [][2]string
			for _, t := range n.servers[e.ServerID].Tags {
				out = append(out, [2]string{t, t})
			}
			return out
		}, true
	case "environment":
		return func(e entry) [][2]string {
			if e.ServerID == "" {
				return nil
			}
			env := environmentOf(n.servers[e.ServerID].Tags, s.EnvironmentTag)
			if env == "" {
				return [][2]string{{"", "No Environment"}}
			}
			return [][2]string{{env, env}}
		}, true
	case "unattached":
		return func(e entry) [][2]string {
			if e.ServerID != "" {
				return nil
			}
			key := e.Source + "|" + e.Ref + "|" + e.Label
			label := e.Label
			if label == "" {
				label = e.Ref
			}
			return [][2]string{{key, label}}
		}, true
	}
	return nil, false
}

var providerLabels = map[string]string{"ovh": "OVHcloud", "hetzner": "Hetzner", "digitalocean": "DigitalOcean", "aws": "AWS", "manual": "Manual", "proxmox": "Proxmox"}

func providerLabel(p string) string {
	if l, ok := providerLabels[p]; ok {
		return l
	}
	return p
}

type sums struct{ spend, forecast int64 }

func group(es []entry, f keyFn) (map[string]*sums, map[string]string, map[string]entry) {
	out, labels, first := map[string]*sums{}, map[string]string{}, map[string]entry{}
	for _, e := range es {
		for _, k := range f(e) {
			if out[k[0]] == nil {
				out[k[0]] = &sums{}
				labels[k[0]] = k[1]
				first[k[0]] = e
			}
			out[k[0]].spend += e.Spend
			out[k[0]].forecast += e.Forecast
		}
	}
	return out, labels, first
}

// breakdown groups a month by a dimension, with last month and six months
// of trend per row.
func (m *Module) breakdown(ctx context.Context, v *viewer, by string, month time.Time, s Settings) ([]Row, error) {
	n, err := m.names(ctx)
	if err != nil {
		return nil, err
	}
	f, ok := m.dimension(by, n, s)
	if !ok {
		return nil, errBadDimension
	}
	// Unattached costs belong to no Server, so only people who see every
	// cost see them.
	if by == "unattached" && !v.full {
		return []Row{}, nil
	}
	months := make([]map[string]*sums, 6)
	var cur map[string]*sums
	var labels map[string]string
	var first map[string]entry
	for i := 0; i < 6; i++ {
		lg, err := m.month(ctx, month.AddDate(0, i-5, 0), s)
		if err != nil {
			return nil, err
		}
		g, l, fe := group(v.filter(lg.Entries), f)
		months[i] = g
		if i == 5 {
			cur, labels, first = g, l, fe
		}
	}
	prev := months[4]
	rows := []Row{}
	for k, sm := range cur {
		e := first[k]
		r := Row{Key: k, Label: labels[k], Spend: money(sm.spend, s.Currency), Forecast: money(sm.forecast, s.Currency), Trend: make([]string, 6)}
		var last int64
		if p := prev[k]; p != nil {
			last = p.spend
		}
		r.LastMonth = money(last, s.Currency)
		if last != 0 {
			basis := sm.spend
			if month.Equal(monthStart(m.now())) {
				basis = sm.forecast
			}
			c := float64(basis-last) / float64(abs(last)) * 100
			r.Change = &c
		}
		for i, g := range months {
			var n int64
			if x := g[k]; x != nil {
				n = x.spend
			}
			r.Trend[i] = decimal(n)
		}
		switch by {
		case "server":
			r.ServerID = k
		case "stack":
			r.ServerID = e.ServerID
			r.Server = n.server(e.ServerID)
			r.StackID = n.stacks[k]
		case "unattached":
			r.Account, r.Source = e.Account, e.SourceLabel
		}
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool {
		a, _ := parseMicros(rows[i].Spend.Amount)
		b, _ := parseMicros(rows[j].Spend.Amount)
		if a != b {
			return a > b
		}
		return rows[i].Label < rows[j].Label
	})
	return rows, nil
}

func abs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

func total(es []entry) sums {
	var t sums
	for _, e := range es {
		t.spend += e.Spend
		t.forecast += e.Forecast
	}
	return t
}
