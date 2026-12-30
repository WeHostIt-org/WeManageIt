package cloud

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// What the accounts cost. Every ten minutes the active Core adds what each
// server, snapshot, volume and unused address cost since the last time, by
// its estimated monthly price, to a day's row, with the pool, customer and
// game it had then: a server that changes customer in the middle of a
// month is split between them. The Cost page stays the place for actual
// bills and budgets over everything (docs/COST.md); this page answers what
// Cloud's own servers cost while the month runs, and what they earn.

// hoursPerMonth turns a monthly price into an hourly one, as providers do.
const hoursPerMonth = float64(hoursInMonth)

const costEvery = 10 * time.Minute

// quotaWarn is the share of a limit at which an alert is raised.
const quotaWarn = 80

// countCosts adds what everything cost since the last count. The count's
// own row is locked, so two Cores never count the same minutes twice. The
// time a Core was off is counted when it is back: the servers ran on.
func (m *Module) countCosts(ctx context.Context) {
	now := m.now().UTC()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO cloud_cost_state(id,counted_to) VALUES(true,$1) ON CONFLICT(id) DO NOTHING`, now); err != nil {
		return
	}
	var from time.Time
	if err = tx.QueryRow(ctx, `SELECT counted_to FROM cloud_cost_state WHERE id FOR UPDATE`).Scan(&from); err != nil {
		return
	}
	if now.Sub(from) < costEvery {
		// The first time, this keeps the moment counting began.
		_ = tx.Commit(ctx)
		return
	}
	const add = `INSERT INTO cloud_cost_days(day,provider_id,kind,item_id,pool_id,customer,game,amount,revenue)
 SELECT d::date,x.provider_id,x.kind,x.id,x.pool_id,x.customer,x.game,round(x.monthly*h.n/730),round(x.revenue*h.n/730)
 FROM (%) x CROSS JOIN LATERAL generate_series(date_trunc('day',$1::timestamptz AT TIME ZONE 'UTC'),$2::timestamptz AT TIME ZONE 'UTC',interval '1 day') d
 CROSS JOIN LATERAL (SELECT extract(epoch FROM LEAST(d+interval '1 day',x.til AT TIME ZONE 'UTC')-GREATEST(d,x.since AT TIME ZONE 'UTC'))::float8/3600 AS n) h
 WHERE h.n>0 AND (x.monthly>0 OR x.revenue>0)
 ON CONFLICT(day,item_id,customer,game) DO UPDATE SET amount=cloud_cost_days.amount+EXCLUDED.amount,revenue=cloud_cost_days.revenue+EXCLUDED.revenue,pool_id=EXCLUDED.pool_id`
	for _, items := range []string{
		`SELECT s.id,s.provider_id,'server' AS kind,s.pool_id,s.customer,s.game,s.monthly,s.revenue,GREATEST($1::timestamptz,COALESCE(s.provider_created,s.created_at)) AS since,LEAST($2::timestamptz,COALESCE(s.gone_at,$2::timestamptz)) AS til
 FROM cloud_servers s JOIN cloud_providers p ON p.id=s.provider_id WHERE s.external_id<>'' AND p.archived_at IS NULL AND (s.gone_at IS NULL OR s.gone_at>$1)`,
		`SELECT r.id,r.provider_id,r.kind,s.pool_id,COALESCE(s.customer,'') AS customer,COALESCE(s.game,'') AS game,r.monthly,0::bigint AS revenue,GREATEST($1::timestamptz,COALESCE(r.provider_created,r.first_seen)) AS since,LEAST($2::timestamptz,COALESCE(r.gone_at,$2::timestamptz)) AS til
 FROM cloud_resources r JOIN cloud_providers p ON p.id=r.provider_id LEFT JOIN cloud_servers s ON s.id=r.server_id WHERE p.archived_at IS NULL AND (r.gone_at IS NULL OR r.gone_at>$1)`} {
		if _, err = tx.Exec(ctx, strings.Replace(add, "%", items, 1), from, now); err != nil {
			return
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE cloud_cost_state SET counted_to=$1`, now); err != nil {
		return
	}
	_ = tx.Commit(ctx)
}

// SpendRow is one group of a month's spend: a connection, a pool, a tag's
// value, a customer, a game, a role or a server.
type SpendRow struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Currency string `json:"currency"`
	Servers  int    `json:"servers"`
	Spent    string `json:"spent"`
	// Forecast is the month's end if everything there now stays.
	Forecast string `json:"forecast"`
	// Budget is a connection's monthly rail or a pool's monthly cap; Percent
	// how much of it the forecast takes.
	Budget  string `json:"budget"`
	Percent int    `json:"percent"`
	// Revenue and Margin are for the servers a billing Flow reported on;
	// Margin leaves the others' costs out. Both empty when it reported none.
	Revenue string `json:"revenue"`
	Margin  string `json:"margin"`

	spent, rate, revenue, earned, budget int64
	known                                bool
	servers                              map[string]bool
}

// SpendDay is one day's cost in one currency.
type SpendDay struct {
	Day      string `json:"day"`
	Currency string `json:"currency"`
	Amount   string `json:"amount"`
}

// Spend is a month's spend.
type Spend struct {
	Month string `json:"month"`
	By    string `json:"by"`
	// Totals has one row per currency, Rows one per group.
	Totals []SpendRow `json:"totals"`
	Rows   []SpendRow `json:"rows"`
	Days   []SpendDay `json:"days"`
	// Tags are the tag names servers carry, to group by.
	Tags []string `json:"tags"`
	// Since is the first day counted.
	Since      string `json:"since"`
	Restricted bool   `json:"restricted"`
}

var spendGroups = []string{"provider", "pool", "tag", "customer", "game", "role", "kind", "server"}

func (m *Module) spend(ctx context.Context, month time.Time, by, tag string, readable []string) (Spend, error) {
	now := m.now().UTC()
	end := month.AddDate(0, 1, 0)
	out := Spend{Month: month.Format("2006-01"), By: by, Totals: []SpendRow{}, Rows: []SpendRow{}, Days: []SpendDay{}, Tags: []string{}, Restricted: readable != nil}
	var first *time.Time
	_ = m.DB.QueryRow(ctx, `SELECT min(day)::timestamptz FROM cloud_cost_days`).Scan(&first)
	if first != nil {
		out.Since = first.UTC().Format(time.DateOnly)
	}
	// What the servers cost now, for the forecast of the running month.
	q := `SELECT c.day::text,c.provider_id::text,p.name,p.currency,p.max_monthly,c.kind,c.item_id::text,COALESCE(l.id::text,''),COALESCE(l.name,''),COALESCE(l.policy->>'monthCap',''),c.customer,c.game,c.amount,c.revenue,
 COALESCE(s.id::text,''),COALESCE(s.name,''),COALESCE(s.role,''),COALESCE(s.tags,'{}'::jsonb),COALESCE(r.name,''),
 CASE WHEN c.kind='server' THEN (CASE WHEN s.gone_at IS NULL THEN s.monthly ELSE 0 END) ELSE (CASE WHEN r.gone_at IS NULL THEN r.monthly ELSE 0 END) END,
 CASE WHEN c.kind='server' THEN COALESCE(s.customer,'')=c.customer AND COALESCE(s.game,'')=c.game ELSE true END
 FROM cloud_cost_days c JOIN cloud_providers p ON p.id=c.provider_id LEFT JOIN cloud_pools l ON l.id=c.pool_id
 LEFT JOIN cloud_resources r ON r.id=c.item_id AND c.kind<>'server' LEFT JOIN cloud_servers s ON s.id=CASE WHEN c.kind='server' THEN c.item_id ELSE r.server_id END
 WHERE c.day>=$1::date AND c.day<$2::date`
	args := []any{month, end}
	if readable != nil {
		q += ` AND s.environment_id::text = ANY($3)`
		args = append(args, readable)
	}
	rows, err := m.DB.Query(ctx, q+` ORDER BY c.day`, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	groups, totals, days := map[string]*SpendRow{}, map[string]*SpendRow{}, map[[2]string]int64{}
	rated := map[string]bool{}
	tagNames := map[string]bool{}
	for rows.Next() {
		var day, provider, conn, currency, kind, item, pool, poolName, poolCap, customer, game, server, serverName, role, resource string
		var budget, amount, revenue, monthly int64
		var now2 bool
		var raw []byte
		if err := rows.Scan(&day, &provider, &conn, &currency, &budget, &kind, &item, &pool, &poolName, &poolCap, &customer, &game, &amount, &revenue, &server, &serverName, &role, &raw, &resource, &monthly, &now2); err != nil {
			return out, err
		}
		tags := map[string]string{}
		_ = json.Unmarshal(raw, &tags)
		for k := range tags {
			if !strings.HasPrefix(k, "wmi-") {
				tagNames[k] = true
			}
		}
		key, label := provider, conn
		var most int64
		switch by {
		case "provider":
			most = budget
		case "pool":
			key, label = pool, poolName
			most, _ = parseMicros(poolCap)
		case "tag":
			key, label = tags[tag], tags[tag]
		case "customer":
			key, label = customer, customer
		case "game":
			key, label = game, game
		case "role":
			key, label = role, role
		case "kind":
			key, label = kind, kind
		case "server":
			key, label = server, serverName
			if server == "" {
				key, label = item, resource
			}
		}
		add := func(set map[string]*SpendRow, key, label string, most int64) {
			g := set[key+"\x00"+currency]
			if g == nil {
				g = &SpendRow{Key: key, Label: label, Currency: currency, budget: most, servers: map[string]bool{}}
				set[key+"\x00"+currency] = g
			}
			g.spent += amount
			if server != "" {
				g.servers[server] = true
			}
			if revenue > 0 {
				g.known = true
				g.revenue += revenue
				g.earned += revenue - amount
			}
			if now2 && !rated[item] {
				g.rate += monthly
			}
		}
		add(groups, key, label, most)
		add(totals, "", "", 0)
		if now2 {
			rated[item] = true
		}
		days[[2]string{day, currency}] += amount
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	left := 0.0
	if now.Before(end) && !now.Before(month) {
		left = end.Sub(now).Hours() / hoursPerMonth
	}
	finish := func(set map[string]*SpendRow) []SpendRow {
		list := []SpendRow{}
		for _, g := range set {
			forecast := g.spent + int64(math.Round(float64(g.rate)*left))
			g.Servers, g.Spent, g.Forecast = len(g.servers), formatMicros(g.spent), formatMicros(forecast)
			if g.budget > 0 {
				g.Budget, g.Percent = formatMicros(g.budget), int(math.Round(float64(forecast)/float64(g.budget)*100))
			}
			if g.known {
				g.Revenue, g.Margin = formatMicros(g.revenue), formatMicros(g.earned)
			}
			list = append(list, *g)
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].spent != list[j].spent {
				return list[i].spent > list[j].spent
			}
			return list[i].Label+list[i].Key < list[j].Label+list[j].Key
		})
		return list
	}
	out.Totals, out.Rows = finish(totals), finish(groups)
	for k, v := range days {
		out.Days = append(out.Days, SpendDay{Day: k[0], Currency: k[1], Amount: formatMicros(v)})
	}
	sort.Slice(out.Days, func(i, j int) bool {
		return out.Days[i].Day+out.Days[i].Currency < out.Days[j].Day+out.Days[j].Currency
	})
	for k := range tagNames {
		out.Tags = append(out.Tags, k)
	}
	sort.Strings(out.Tags)
	return out, nil
}

func monthOf(s string, now time.Time) (time.Time, bool) {
	if s == "" {
		now = now.UTC()
		return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC), true
	}
	t, err := time.Parse("2006-01", s)
	return t, err == nil && t.Year() >= 2000 && t.Year() <= 2100
}

func (m *Module) getSpend(w http.ResponseWriter, r *http.Request) {
	v, ok := m.viewerOf(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	month, ok := monthOf(q.Get("month"), m.now())
	by := firstNonEmpty(q.Get("by"), "provider")
	if !ok || !slicesContains(spendGroups, by) || by == "tag" && q.Get("tag") == "" {
		platform.Error(w, 400, "Give a month such as 2026-01, and group by provider, pool, tag (with a tag's name), customer, game, role, kind or server")
		return
	}
	out, err := m.spend(r.Context(), month, by, q.Get("tag"), m.readable(r.Context(), v))
	if err != nil {
		platform.Error(w, 500, "Could not read the spend")
		return
	}
	platform.JSON(w, 200, out)
}

// QuotaView is one of an account's limits.
type QuotaView struct {
	ProviderID string    `json:"providerId"`
	Connection string    `json:"connection"`
	Name       string    `json:"name"`
	Used       int       `json:"used"`
	Most       int       `json:"most"`
	Percent    int       `json:"percent"`
	ReadAt     time.Time `json:"readAt"`
}

// storeQuotas keeps an account's limits and warns when one is nearly
// reached. Where the provider does not tell how many servers it allows, an
// administrator's own number counts.
func (m *Module) storeQuotas(ctx context.Context, id string, list []Quota) error {
	c, err := m.connection(ctx, id)
	if err != nil {
		return err
	}
	if c.ServerLimit > 0 {
		kept := []Quota{}
		for _, q := range list {
			if q.Name != "Servers" {
				kept = append(kept, q)
			}
		}
		list = append(kept, Quota{Name: "Servers", Used: c.Servers, Most: c.ServerLimit})
	}
	names := []string{}
	now := m.now().UTC()
	for _, q := range list {
		q.Name = clip(q.Name, 100)
		if q.Name == "" || q.Most <= 0 || q.Used < 0 || q.Most > 1<<30 || q.Used > 1<<30 {
			continue
		}
		names = append(names, q.Name)
		if _, err := m.DB.Exec(ctx, `INSERT INTO cloud_quotas(provider_id,name,used,most,read_at) VALUES($1::uuid,$2,$3,$4,$5) ON CONFLICT(provider_id,name) DO UPDATE SET used=EXCLUDED.used,most=EXCLUDED.most,read_at=EXCLUDED.read_at`,
			id, q.Name, q.Used, q.Most, now); err != nil {
			return err
		}
		key := "cloud-quota:" + id + ":" + q.Name
		switch pct := q.Used * 100 / q.Most; {
		case pct >= 100:
			m.alert(ctx, key, "critical", "Cloud account "+c.Name+" is at a limit", q.Name+": "+itoa(q.Used)+" of "+itoa(q.Most)+". The provider refuses more; ask it for a higher limit.")
		case pct >= quotaWarn:
			m.alert(ctx, key, "warning", "Cloud account "+c.Name+" is near a limit", q.Name+": "+itoa(q.Used)+" of "+itoa(q.Most)+". Ask the provider for a higher limit before it is reached.")
		case m.Resolve != nil:
			_ = m.Resolve(ctx, key, "Below the limit again")
		}
	}
	_, err = m.DB.Exec(ctx, `DELETE FROM cloud_quotas WHERE provider_id::text=$1 AND NOT (name = ANY($2))`, id, names)
	return err
}

func (m *Module) listQuotas(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.viewerOf(w, r); !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT q.provider_id::text,p.name,q.name,q.used,q.most,q.read_at FROM cloud_quotas q JOIN cloud_providers p ON p.id=q.provider_id WHERE p.archived_at IS NULL ORDER BY lower(p.name),q.used::float8/q.most DESC,q.name`)
	if err != nil {
		platform.Error(w, 500, "Could not read the accounts' limits")
		return
	}
	defer rows.Close()
	out := []QuotaView{}
	for rows.Next() {
		var q QuotaView
		if err := rows.Scan(&q.ProviderID, &q.Connection, &q.Name, &q.Used, &q.Most, &q.ReadAt); err != nil {
			platform.Error(w, 500, "Could not read the accounts' limits")
			return
		}
		q.Percent = q.Used * 100 / q.Most
		out = append(out, q)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) registerCosts(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/cloud/spend", m.getSpend)
	mux.HandleFunc("GET /api/cloud/quotas", m.listQuotas)
	mux.HandleFunc("GET /api/cloud/invoices", m.listInvoices)
	mux.HandleFunc("POST /api/cloud/invoices", m.importInvoice)
	mux.HandleFunc("GET /api/cloud/invoices/{id}", m.getInvoice)
	mux.HandleFunc("DELETE /api/cloud/invoices/{id}", m.removeInvoice)
}

func (m *Module) published(ctx context.Context) { _ = live.Publish(ctx, m.DB, "/cloud") }
