package tenancy

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// The usage export (phase TN7) is what an outside billing system invoices
// from: per tenant, for one period, each metered kind summed up from the
// daily usage the meter records (tenant_usage_daily). It holds ids and
// numbers only: the tenant's ID, its billing link and references, its
// plan's ID, and counts. Never a name, an address, a price or a total in
// money; Core computes no money at all.

// ExportKind is one kind's usage in the period.
type ExportKind struct {
	Kind string `json:"kind"`
	Unit string `json:"unit"`
	// Days is how many days of the period have a record.
	Days int64 `json:"days"`
	// Max is the highest daily value; Last the value of the last day with
	// a record; DaySum the sum of the daily values (for counts, unit-days:
	// 3 servers for 10 days is 30).
	Max    int64 `json:"max"`
	Last   int64 `json:"last"`
	DaySum int64 `json:"daySum"`
	// Total is set for kinds counted per month: Flow runs (the runs started
	// in the period) and AI tokens (each calendar month's highest
	// month-to-date figure, summed; exact when the period is whole months).
	Total *int64 `json:"total"`
}

// ExportTenant is one tenant's usage in the period.
type ExportTenant struct {
	TenantID        int64        `json:"tenantId"`
	Link            string       `json:"link"`
	CustomerRef     string       `json:"customerRef"`
	SubscriptionRef string       `json:"subscriptionRef"`
	PlanID          *int64       `json:"planId"`
	BillingStatus   string       `json:"billingStatus"`
	Usage           []ExportKind `json:"usage"`
}

// UsageExport is the usage of every tenant (or one) for a period.
type UsageExport struct {
	From        string         `json:"from"`
	To          string         `json:"to"`
	GeneratedAt time.Time      `json:"generatedAt"`
	Tenants     []ExportTenant `json:"tenants"`
	// Next is the after of the next page, null on the last: a page covers
	// up to limit tenants by ascending ID, and lists those of them with
	// usage in the period.
	Next *int64 `json:"next"`
}

// Export pages: tenants per page by default and at most. With at most 366
// days and a few dozen kinds, a page reads a bounded number of rows
// through tenant_usage_daily's primary key (tenant, day, kind).
const (
	exportPage    = 100
	exportPageMax = 200
)

// exportRange reads ?month=YYYY-MM, or ?from= and ?to= as the usage API
// does (dayRange).
func exportRange(r *http.Request) (time.Time, time.Time, string) {
	if v := r.URL.Query().Get("month"); v != "" {
		if r.URL.Query().Get("from") != "" || r.URL.Query().Get("to") != "" {
			return time.Time{}, time.Time{}, "Give month, or from and to, not both"
		}
		m, err := time.Parse("2006-01", v)
		if err != nil {
			return time.Time{}, time.Time{}, "month must be a month (YYYY-MM)"
		}
		return m, m.AddDate(0, 1, -1), ""
	}
	return dayRange(r)
}

// ExportUsage answers the usage export. Platform staff with
// tenants.billing, or their API key.
func (m *Module) ExportUsage(w http.ResponseWriter, r *http.Request) {
	if !m.billingStaff(w, r) {
		return
	}
	from, to, problem := exportRange(r)
	if problem != "" {
		platform.Error(w, 400, problem)
		return
	}
	var only int64
	if v := r.URL.Query().Get("tenant"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 1 {
			platform.Error(w, 400, "tenant must be a tenant's ID")
			return
		}
		only = id
	}
	var after int64
	if v := r.URL.Query().Get("after"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id < 0 {
			platform.Error(w, 400, "after must be the next of the page before")
			return
		}
		after = id
	}
	limit := exportPage
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > exportPageMax {
			platform.Error(w, 400, "limit is 1 to "+strconv.Itoa(exportPageMax)+" tenants")
			return
		}
		limit = n
	}
	out, err := m.usageExport(r.Context(), from, to, only, after, limit)
	if err != nil {
		platform.Error(w, 500, "Could not export usage")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) usageExport(ctx context.Context, from, to time.Time, only, after int64, limit int) (UsageExport, error) {
	out := UsageExport{From: from.Format(time.DateOnly), To: to.Format(time.DateOnly), GeneratedAt: time.Now().UTC(), Tenants: []ExportTenant{}}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY`); err != nil {
		return out, err
	}
	if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout='15s'`); err != nil {
		return out, err
	}
	// The page: up to limit tenants after after, by ID.
	rows, err := tx.Query(ctx, `SELECT id FROM tenants WHERE id>$1 AND id<>1 AND ($2::bigint=0 OR id=$2) ORDER BY id LIMIT $3`, after, only, limit)
	if err != nil {
		return out, err
	}
	page, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return out, err
	}
	if len(page) == limit {
		out.Next = &page[len(page)-1]
	}
	if len(page) == 0 {
		return out, tx.Commit(ctx)
	}
	// One row per tenant, kind and calendar month of the period.
	rows, err = tx.Query(ctx, `SELECT u.tenant_id,u.kind,count(*),max(u.value),sum(u.value)::bigint,(array_agg(u.value ORDER BY u.day DESC))[1]
 FROM tenant_usage_daily u WHERE u.tenant_id=ANY($3) AND u.day BETWEEN $1 AND $2
 GROUP BY u.tenant_id,u.kind,date_trunc('month',u.day) ORDER BY u.tenant_id,u.kind,date_trunc('month',u.day)`, from, to, page)
	if err != nil {
		return out, err
	}
	type month struct {
		Tenant               int64
		Kind                 string
		Days, Max, Sum, Last int64
	}
	months, err := pgx.CollectRows(rows, pgx.RowToStructByPos[month])
	if err != nil {
		return out, err
	}
	index := map[int64]int{}
	var ids []int64
	for _, mo := range months {
		i, seen := index[mo.Tenant]
		if !seen {
			i = len(out.Tenants)
			index[mo.Tenant] = i
			ids = append(ids, mo.Tenant)
			out.Tenants = append(out.Tenants, ExportTenant{TenantID: mo.Tenant, BillingStatus: "none", Usage: []ExportKind{}})
		}
		t := &out.Tenants[i]
		n := len(t.Usage)
		if n == 0 || t.Usage[n-1].Kind != mo.Kind {
			unit := "count"
			for _, k := range Kinds {
				if k.Key == mo.Kind {
					unit = k.Unit
				}
			}
			t.Usage = append(t.Usage, ExportKind{Kind: mo.Kind, Unit: unit})
			n++
		}
		k := &t.Usage[n-1]
		k.Days += mo.Days
		k.DaySum += mo.Sum
		k.Last = mo.Last
		if mo.Max > k.Max {
			k.Max = mo.Max
		}
		switch mo.Kind {
		case "flow_runs", "log_ingest":
			k.Total = add(k.Total, mo.Sum)
		case "ai_tokens", "web_events", "error_events":
			k.Total = add(k.Total, mo.Max)
		}
	}
	if len(ids) == 0 {
		return out, tx.Commit(ctx)
	}
	rows, err = tx.Query(ctx, `SELECT t.id,COALESCE(l.link,''),COALESCE(l.customer_ref,''),COALESCE(l.subscription_ref,''),q.plan_id,COALESCE(l.status,'none')
 FROM tenants t LEFT JOIN tenant_billing_links l ON l.tenant_id=t.id LEFT JOIN tenant_quotas q ON q.tenant_id=t.id WHERE t.id=ANY($1)`, ids)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var link, customer, subscription, status string
		var plan *int64
		if err := rows.Scan(&id, &link, &customer, &subscription, &plan, &status); err != nil {
			return out, err
		}
		t := &out.Tenants[index[id]]
		t.Link, t.CustomerRef, t.SubscriptionRef, t.PlanID, t.BillingStatus = link, customer, subscription, plan, status
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	return out, tx.Commit(ctx)
}

func add(p *int64, v int64) *int64 {
	if p == nil {
		return &v
	}
	s := *p + v
	return &s
}
