package tenancy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Plans, quotas and usage as platform staff and a tenant's own members see
// them (phase TN4). Platform routes need the tenants.quotas right; a
// tenant's own usage is for its Owners, Admins and Billing members, and only
// ever reads that tenant's rows.

// Meter is one kind's usage against its limits.
type Meter struct {
	Kind     string `json:"kind"`
	Label    string `json:"label"`
	Unit     string `json:"unit"`
	Period   string `json:"period"`
	Enforced bool   `json:"enforced"`
	Used     int64  `json:"used"`
	// Customers is the part of Used that is a reseller's customers'.
	Customers int64  `json:"customers,omitempty"`
	Soft      *int64 `json:"soft"`
	Hard      *int64 `json:"hard"`
	// State is ok, near (at or past the warning level), at (at the limit)
	// or over (past it, after the limit was lowered).
	State string `json:"state"`
}

func meterState(used int64, l Limit) string {
	switch {
	case l.Hard != nil && used > *l.Hard:
		return "over"
	case l.Hard != nil && used >= *l.Hard:
		return "at"
	case l.Soft != nil && used >= *l.Soft:
		return "near"
	}
	return "ok"
}

// meters builds the meters of the kinds this Core has.
func (m *Module) meters(used map[string]int64, limits Limits) []Meter {
	out := []Meter{}
	for _, k := range Kinds {
		if !m.has(k.Key) || k.unmetered() {
			continue
		}
		l := limits[k.Key]
		out = append(out, Meter{Kind: k.Key, Label: k.Label, Unit: k.Unit, Period: k.Period, Enforced: k.refuses(),
			Used: used[k.Key], Soft: l.Soft, Hard: l.Hard, State: meterState(used[k.Key], l)})
	}
	return out
}

// has reports whether this Core meters a kind. The API rate is always
// there; table kinds need their tables.
func (m *Module) has(key string) bool { return key == "api_requests" || m.kinds[key] }

// usage counts one tenant's usage of every kind, from its rows, in one
// round trip, with a time limit.
func (m *Module) usage(ctx context.Context, id tenant.ID) (map[string]int64, error) {
	var cols []string
	var keys []string
	for _, k := range Kinds {
		if k.Used != "" && m.has(k.Key) {
			cols = append(cols, k.usedSQL("$1"))
			keys = append(keys, k.Key)
		}
	}
	out := map[string]int64{"api_requests": m.rates.current(id, time.Now())}
	if len(cols) == 0 {
		return out, nil
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL statement_timeout='10s'`); err != nil {
		return nil, err
	}
	vals := make([]int64, len(cols))
	dest := make([]any, len(cols))
	for i := range vals {
		dest[i] = &vals[i]
	}
	if err = tx.QueryRow(ctx, `SELECT `+strings.Join(cols, ",")+``, int64(id)).Scan(dest...); err != nil {
		return nil, err
	}
	for i, k := range keys {
		out[k] = vals[i]
	}
	return out, nil
}

// Quota is a tenant's plan, overrides and effective limits, with its
// usage.
type Quota struct {
	TenantID  int64      `json:"tenantId"`
	PlanID    *int64     `json:"planId"`
	PlanName  string     `json:"planName"`
	Overrides Limits     `json:"overrides"`
	Limits    Limits     `json:"limits"`
	Usage     []Meter    `json:"usage"`
	Version   int        `json:"version"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
	UpdatedBy string     `json:"updatedBy"`
}

// readQuota reads a tenant's plan and overrides. Version 0 means the
// tenant never had any.
func readQuota(ctx context.Context, q querier, id tenant.ID) (Quota, Limits, error) {
	out := Quota{TenantID: int64(id), Overrides: Limits{}}
	plan := Limits{}
	var overrides, limits []byte
	err := q.QueryRow(ctx, `SELECT q.plan_id,COALESCE(p.name,''),q.overrides,COALESCE(p.limits,'{}'),q.version,q.updated_at,q.updated_by
 FROM tenant_quotas q LEFT JOIN tenant_plans p ON p.id=q.plan_id WHERE q.tenant_id=$1`, int64(id)).Scan(&out.PlanID, &out.PlanName, &overrides, &limits, &out.Version, &out.UpdatedAt, &out.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		out.Limits = Limits{}
		return out, plan, nil
	}
	if err != nil {
		return out, plan, err
	}
	_ = json.Unmarshal(overrides, &out.Overrides)
	_ = json.Unmarshal(limits, &plan)
	if out.Overrides == nil {
		out.Overrides = Limits{}
	}
	out.Limits = effective(plan, out.Overrides)
	return out, plan, nil
}

// quotaStaff is platformStaff for the tenants.quotas right.
func (m *Module) quotaStaff(w http.ResponseWriter, r *http.Request) bool {
	return m.platformStaff(w, r, "tenants.quotas")
}

func (m *Module) GetQuota(w http.ResponseWriter, r *http.Request) {
	if !m.quotaStaff(w, r) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok || !m.exists(w, r, id) {
		return
	}
	q, err := m.quota(r.Context(), id)
	if err != nil {
		platform.Error(w, 500, "Could not load the quota")
		return
	}
	platform.JSON(w, 200, q)
}

func (m *Module) quota(ctx context.Context, id tenant.ID) (Quota, error) {
	q, _, err := readQuota(ctx, m.DB, id)
	if err != nil {
		return q, err
	}
	used, err := m.usage(ctx, id)
	if err != nil {
		return q, err
	}
	// What a reseller's customers use counts towards its limits.
	mine, err := m.customerIDs(ctx, id)
	if err != nil {
		return q, err
	}
	theirs := map[string]int64{}
	for _, c := range mine {
		add, err := m.usage(ctx, c)
		if err != nil {
			return q, err
		}
		delete(add, "api_requests") // counted for both already (access.go)
		for k, v := range add {
			used[k] += v
			theirs[k] += v
		}
	}
	q.Usage = m.meters(used, q.Limits)
	for i := range q.Usage {
		q.Usage[i].Customers = theirs[q.Usage[i].Kind]
	}
	return q, nil
}

// QuotaInput sets a tenant's plan (null for none) and overrides. Version is
// the quota's current version, 0 when it never had one.
type QuotaInput struct {
	PlanID    *int64 `json:"planId"`
	Overrides Limits `json:"overrides"`
	Version   int    `json:"version"`
}

// QuotaSaved is the saved quota and, when a limit is now below what the
// tenant uses, which: nothing is removed or stopped, only new ones are
// refused.
type QuotaSaved struct {
	Quota
	Below []string `json:"below"`
}

func (m *Module) PutQuota(w http.ResponseWriter, r *http.Request) {
	if !m.quotaStaff(w, r) || !m.stepUp(w, r, false) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok || !m.exists(w, r, id) {
		return
	}
	var in QuotaInput
	if !platform.Decode(w, r, &in) {
		return
	}
	overrides, problem := in.Overrides.clean()
	if problem != "" {
		platform.Error(w, 400, problem)
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	before, _, err := readQuota(ctx, tx, id)
	if err != nil {
		platform.Error(w, 500, "Could not save the quota")
		return
	}
	if in.PlanID != nil {
		var archived bool
		err := tx.QueryRow(ctx, `SELECT archived FROM tenant_plans WHERE id=$1`, *in.PlanID).Scan(&archived)
		if err != nil {
			platform.Error(w, 400, "That plan does not exist")
			return
		}
		if archived && (before.PlanID == nil || *before.PlanID != *in.PlanID) {
			platform.Error(w, 400, "That plan is archived; choose another")
			return
		}
	}
	raw, _ := json.Marshal(overrides)
	by := platform.CurrentUser(r).Username
	var tag interface{ RowsAffected() int64 }
	if in.Version == 0 {
		tag, err = tx.Exec(ctx, `INSERT INTO tenant_quotas(tenant_id,plan_id,overrides,updated_by) VALUES($1,$2,$3::jsonb,$4) ON CONFLICT(tenant_id) DO NOTHING`, int64(id), in.PlanID, string(raw), by)
	} else {
		tag, err = tx.Exec(ctx, `UPDATE tenant_quotas SET plan_id=$2,overrides=$3::jsonb,updated_by=$4,updated_at=now(),version=version+1 WHERE tenant_id=$1 AND version=$5`, int64(id), in.PlanID, string(raw), by, in.Version)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the quota")
		return
	}
	if tag.RowsAffected() != 1 {
		platform.Error(w, 409, "This tenant's quota changed since you opened it; reload and try again")
		return
	}
	after, _, err := readQuota(ctx, tx, id)
	if err == nil {
		err = both(ctx, tx, id, platform.Entry(r, "tenancy.quota.update", id.String(), "success", map[string]any{
			"before": map[string]any{"plan": before.PlanName, "limits": before.Limits},
			"after":  map[string]any{"plan": after.PlanName, "limits": after.Limits}}))
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the quota")
		return
	}
	q, err := m.quota(ctx, id)
	if err != nil {
		platform.Error(w, 500, "Could not load the quota")
		return
	}
	out := QuotaSaved{Quota: q, Below: []string{}}
	for _, u := range q.Usage {
		if u.State == "over" {
			out.Below = append(out.Below, u.Kind)
		}
	}
	platform.JSON(w, 200, out)
}

// Plan is a named set of limits.
type Plan struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Limits      Limits    `json:"limits"`
	Archived    bool      `json:"archived"`
	Version     int       `json:"version"`
	Tenants     int       `json:"tenants"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	UpdatedBy   string    `json:"updatedBy"`
}

const planColumns = `p.id,p.name,p.description,p.limits,p.archived,p.version,
 (SELECT count(*) FROM tenant_quotas q JOIN tenants t ON t.id=q.tenant_id WHERE q.plan_id=p.id AND t.status<>'archived'),p.created_at,p.updated_at,p.updated_by`

func scanPlan(row pgx.Row) (Plan, error) {
	var p Plan
	var raw []byte
	err := row.Scan(&p.ID, &p.Name, &p.Description, &raw, &p.Archived, &p.Version, &p.Tenants, &p.CreatedAt, &p.UpdatedAt, &p.UpdatedBy)
	p.Limits = Limits{}
	_ = json.Unmarshal(raw, &p.Limits)
	return p, err
}

func (m *Module) ListPlans(w http.ResponseWriter, r *http.Request) {
	if !m.quotaStaff(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+planColumns+` FROM tenant_plans p ORDER BY p.archived, lower(p.name), p.id`)
	if err != nil {
		platform.Error(w, 500, "Could not load plans")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Plan, error) { return scanPlan(row) })
	if err != nil {
		platform.Error(w, 500, "Could not load plans")
		return
	}
	if out == nil {
		out = []Plan{}
	}
	platform.JSON(w, 200, out)
}

// PlanInput creates or changes a plan. Version is required to change one.
type PlanInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Limits      Limits `json:"limits"`
	Archived    bool   `json:"archived"`
	Version     int    `json:"version"`
}

func (in *PlanInput) clean() string {
	var ok bool
	if in.Name, ok = cleanText(in.Name, 100); !ok || in.Name == "" {
		return "Use a name of 1 to 100 characters on one line"
	}
	if in.Description, ok = cleanText(in.Description, 500); !ok {
		return "Use a description of up to 500 characters on one line"
	}
	limits, problem := in.Limits.clean()
	in.Limits = limits
	return problem
}

func (m *Module) CreatePlan(w http.ResponseWriter, r *http.Request) {
	if !m.quotaStaff(w, r) || !m.stepUp(w, r, false) {
		return
	}
	var in PlanInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if p := in.clean(); p != "" {
		platform.Error(w, 400, p)
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	raw, _ := json.Marshal(in.Limits)
	by := platform.CurrentUser(r).Username
	var id int64
	err = tx.QueryRow(ctx, `INSERT INTO tenant_plans(name,description,limits,created_by,updated_by) VALUES($1,$2,$3::jsonb,$4,$4) RETURNING id`, in.Name, in.Description, string(raw), by).Scan(&id)
	if uniqueViolation(err) {
		platform.Error(w, 409, "A plan with that name exists; choose another")
		return
	}
	if err == nil {
		err = entry(ctx, tx, tenant.Platform, platform.Entry(r, "tenancy.plan.create", strconv.FormatInt(id, 10), "success", map[string]any{"name": in.Name, "limits": in.Limits}))
	}
	var p Plan
	if err == nil {
		p, err = scanPlan(tx.QueryRow(ctx, `SELECT `+planColumns+` FROM tenant_plans p WHERE p.id=$1`, id))
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not create the plan")
		return
	}
	platform.JSON(w, 201, p)
}

// UpdatePlan changes a plan; every tenant on it gets the new limits at
// once, and an entry in its Activity.
func (m *Module) UpdatePlan(w http.ResponseWriter, r *http.Request) {
	if !m.quotaStaff(w, r) || !m.stepUp(w, r, false) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("plan"), 10, 64)
	if err != nil || id <= 0 {
		platform.Error(w, 404, "Plan not found")
		return
	}
	var in PlanInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if p := in.clean(); p != "" {
		platform.Error(w, 400, p)
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	before, err := scanPlan(tx.QueryRow(ctx, `SELECT `+planColumns+` FROM tenant_plans p WHERE p.id=$1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Plan not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the plan")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "This plan changed since you opened it; reload and try again")
		return
	}
	raw, _ := json.Marshal(in.Limits)
	by := platform.CurrentUser(r).Username
	_, err = tx.Exec(ctx, `UPDATE tenant_plans SET name=$2,description=$3,limits=$4::jsonb,archived=$5,updated_by=$6,updated_at=now(),version=version+1 WHERE id=$1`, id, in.Name, in.Description, string(raw), in.Archived, by)
	if uniqueViolation(err) {
		platform.Error(w, 409, "A plan with that name exists; choose another")
		return
	}
	if err == nil {
		err = entry(ctx, tx, tenant.Platform, platform.Entry(r, "tenancy.plan.update", strconv.FormatInt(id, 10), "success", map[string]any{
			"before": map[string]any{"name": before.Name, "limits": before.Limits, "archived": before.Archived},
			"after":  map[string]any{"name": in.Name, "limits": in.Limits, "archived": in.Archived}}))
	}
	// Each tenant on the plan reads in its own Activity that its limits
	// changed, with its plan's limits only.
	var onPlan []int64
	if err == nil {
		var rows pgx.Rows
		if rows, err = tx.Query(ctx, `SELECT tenant_id FROM tenant_quotas WHERE plan_id=$1`, id); err == nil {
			onPlan, err = pgx.CollectRows(rows, pgx.RowTo[int64])
		}
	}
	for _, t := range onPlan {
		if err == nil && !limitsEqual(before.Limits, in.Limits) {
			err = entry(ctx, tx, tenant.ID(t), platform.Entry(r, "tenancy.quota.plan", strconv.FormatInt(t, 10), "success", map[string]any{"plan": in.Name, "before": before.Limits, "after": in.Limits}))
		}
	}
	var p Plan
	if err == nil {
		p, err = scanPlan(tx.QueryRow(ctx, `SELECT `+planColumns+` FROM tenant_plans p WHERE p.id=$1`, id))
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the plan")
		return
	}
	platform.JSON(w, 200, p)
}

func limitsEqual(a, b Limits) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// Consumer is one tenant's usage of one kind, for the platform's overview.
type Consumer struct {
	TenantID int64  `json:"tenantId"`
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Plan     string `json:"plan"`
	Meter
}

// Overview is the platform's view of every tenant's usage: per kind, the
// tenants using most, with their limits.
type Overview struct {
	Kinds     []Kind     `json:"kinds"`
	Consumers []Consumer `json:"consumers"`
}

// groupUsage counts every tenant's usage of every kind but the platform's,
// one scan per kind, each with a time limit; a kind that fails is left
// out and logged by the caller.
func (m *Module) groupUsage(ctx context.Context) (map[tenant.ID]map[string]int64, []string, error) {
	out := map[tenant.ID]map[string]int64{}
	var failed []string
	add := func(id tenant.ID, kind string, v int64) {
		if out[id] == nil {
			out[id] = map[string]int64{}
		}
		out[id][kind] = v
	}
	for _, k := range Kinds {
		if k.Group == "" || !m.has(k.Key) {
			continue
		}
		err := func() error {
			tx, err := m.DB.Begin(ctx)
			if err != nil {
				return err
			}
			defer tx.Rollback(ctx)
			if _, err = tx.Exec(ctx, `SET LOCAL statement_timeout='15s'`); err != nil {
				return err
			}
			rows, err := tx.Query(ctx, k.Group)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var id int64
				var v *int64
				if err := rows.Scan(&id, &v); err != nil {
					return err
				}
				if v != nil {
					add(tenant.ID(id), k.Key, *v)
				}
			}
			return rows.Err()
		}()
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			failed = append(failed, k.Key)
		}
	}
	// A month's Flow runs: the larger of the runs kept and the days recorded.
	if m.has("flow_runs") {
		rows, err := m.DB.Query(ctx, `SELECT tenant_id,sum(value)::bigint FROM tenant_usage_daily WHERE kind='flow_runs' AND day>=`+monthDay+` GROUP BY 1`)
		if err == nil {
			for rows.Next() {
				var id, v int64
				if rows.Scan(&id, &v) == nil && v > out[tenant.ID(id)]["flow_runs"] {
					add(tenant.ID(id), "flow_runs", v)
				}
			}
			rows.Close()
		}
	}
	return out, failed, nil
}

// tenantLimits are every open tenant's effective limits and plan name.
type tenantLimits struct {
	id                 tenant.ID
	slug, name, status string
	plan               string
	limits             Limits
}

func (m *Module) allLimits(ctx context.Context) ([]tenantLimits, error) {
	rows, err := m.DB.Query(ctx, `SELECT t.id,t.slug,t.name,t.status,COALESCE(p.name,''),COALESCE(q.overrides,'{}'),COALESCE(p.limits,'{}')
 FROM tenants t LEFT JOIN tenant_quotas q ON q.tenant_id=t.id LEFT JOIN tenant_plans p ON p.id=q.plan_id
 WHERE t.id<>1 AND t.status<>'archived' ORDER BY t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []tenantLimits
	for rows.Next() {
		var t tenantLimits
		var over, plan []byte
		if err := rows.Scan(&t.id, &t.slug, &t.name, &t.status, &t.plan, &over, &plan); err != nil {
			return nil, err
		}
		o, p := Limits{}, Limits{}
		_ = json.Unmarshal(over, &o)
		_ = json.Unmarshal(plan, &p)
		t.limits = effective(p, o)
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetOverview lists the top consumers: for each kind, the 20 tenants using
// most (by share of their limit, then by use). Platform staff only.
func (m *Module) GetOverview(w http.ResponseWriter, r *http.Request) {
	if !m.quotaStaff(w, r) {
		return
	}
	ctx := r.Context()
	tenants, err := m.allLimits(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load usage")
		return
	}
	used, _, err := m.groupUsage(ctx)
	if err == nil {
		used, err = m.withCustomers(ctx, used)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load usage")
		return
	}
	out := Overview{Kinds: []Kind{}, Consumers: []Consumer{}}
	for _, k := range Kinds {
		if !m.has(k.Key) || k.Period == "minute" || k.unmetered() {
			continue
		}
		k.Enforced = k.refuses()
		out.Kinds = append(out.Kinds, k)
		var list []Consumer
		for _, t := range tenants {
			v := used[t.id][k.Key]
			l := t.limits[k.Key]
			if v == 0 && l.Hard == nil && l.Soft == nil {
				continue
			}
			list = append(list, Consumer{TenantID: int64(t.id), Slug: t.slug, Name: t.name, Status: t.status, Plan: t.plan,
				Meter: Meter{Kind: k.Key, Label: k.Label, Unit: k.Unit, Period: k.Period, Enforced: k.refuses(), Used: v, Soft: l.Soft, Hard: l.Hard, State: meterState(v, l)}})
		}
		sort.SliceStable(list, func(i, j int) bool {
			si, sj := share(list[i].Meter), share(list[j].Meter)
			if si != sj {
				return si > sj
			}
			return list[i].Used > list[j].Used
		})
		if len(list) > 20 {
			list = list[:20]
		}
		out.Consumers = append(out.Consumers, list...)
	}
	platform.JSON(w, 200, out)
}

// share is use as a share of the hard limit, or -1 with none.
func share(m Meter) float64 {
	if m.Hard == nil {
		return -1
	}
	if *m.Hard == 0 {
		if m.Used > 0 {
			return 1e18
		}
		return 0
	}
	return float64(m.Used) / float64(*m.Hard)
}

// UsageRow is one tenant's usage of one kind on one day (UTC): for counts,
// the highest seen that day; for Flow runs, the runs started that day; for
// monthly kinds, the month's total so far.
type UsageRow struct {
	TenantID int64  `json:"tenantId"`
	Slug     string `json:"slug"`
	Day      string `json:"day"`
	Kind     string `json:"kind"`
	Value    int64  `json:"value"`
}

// dayRange reads ?from= and ?to= (YYYY-MM-DD, UTC), the last 31 days by
// default, at most 366 days.
func dayRange(r *http.Request) (time.Time, time.Time, string) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	to, from := today, today.AddDate(0, 0, -30)
	var err error
	if v := r.URL.Query().Get("to"); v != "" {
		if to, err = time.Parse(time.DateOnly, v); err != nil {
			return from, to, "to must be a date (YYYY-MM-DD)"
		}
	}
	if v := r.URL.Query().Get("from"); v != "" {
		if from, err = time.Parse(time.DateOnly, v); err != nil {
			return from, to, "from must be a date (YYYY-MM-DD)"
		}
	} else if r.URL.Query().Get("to") != "" {
		from = to.AddDate(0, 0, -30)
	}
	if to.Before(from) || to.Sub(from) > 366*24*time.Hour {
		return from, to, "Choose up to 366 days, from before to"
	}
	return from, to, ""
}

// GetDailyUsage is the usage API for billing and reports: one row per
// tenant, kind and day. Platform staff only; ?tenant=<id> for one tenant.
func (m *Module) GetDailyUsage(w http.ResponseWriter, r *http.Request) {
	if !m.quotaStaff(w, r) {
		return
	}
	from, to, problem := dayRange(r)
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
	rows, err := m.DB.Query(r.Context(), `SELECT u.tenant_id,t.slug,u.day::text,u.kind,u.value FROM tenant_usage_daily u JOIN tenants t ON t.id=u.tenant_id
 WHERE u.day BETWEEN $1 AND $2 AND ($3=0 OR u.tenant_id=$3) AND u.tenant_id<>1 ORDER BY u.day,u.tenant_id,u.kind LIMIT 100000`, from, to, only)
	if err != nil {
		platform.Error(w, 500, "Could not load usage")
		return
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[UsageRow])
	if err != nil {
		platform.Error(w, 500, "Could not load usage")
		return
	}
	if out == nil {
		out = []UsageRow{}
	}
	platform.JSON(w, 200, out)
}

// UsageDay is one day of a tenant's own usage history.
type UsageDay struct {
	Day    string           `json:"day"`
	Values map[string]int64 `json:"values"`
}

// TenantUsage is a tenant's own usage page: its plan's name, each kind's
// use against its limits, and the last 90 days.
type TenantUsage struct {
	Plan    string     `json:"plan"`
	Usage   []Meter    `json:"usage"`
	History []UsageDay `json:"history"`
}

// OwnUsage is a tenant's usage for its Owners, Admins and Billing members.
// Every figure comes from the tenant's own rows.
func (m *Module) OwnUsage(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	if !seesUsage(a.Role) {
		platform.Error(w, 403, "Only Tenant Owners, Tenant Admins and Billing members can see usage")
		return
	}
	ctx := r.Context()
	q, err := m.quota(ctx, a.Tenant)
	if err != nil {
		platform.Error(w, 500, "Could not load usage")
		return
	}
	out := TenantUsage{Plan: q.PlanName, Usage: q.Usage, History: []UsageDay{}}
	rows, err := m.DB.Query(ctx, `SELECT day::text,kind,value FROM tenant_usage_daily WHERE tenant_id=$1 AND tenant_id<>1 AND day>(now() AT TIME ZONE 'UTC')::date-90 ORDER BY day DESC,kind`, int64(a.Tenant))
	if err != nil {
		platform.Error(w, 500, "Could not load usage")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var day, kind string
		var v int64
		if err := rows.Scan(&day, &kind, &v); err != nil {
			platform.Error(w, 500, "Could not load usage")
			return
		}
		if n := len(out.History); n == 0 || out.History[n-1].Day != day {
			out.History = append(out.History, UsageDay{Day: day, Values: map[string]int64{}})
		}
		out.History[len(out.History)-1].Values[kind] = v
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not load usage")
		return
	}
	platform.JSON(w, 200, out)
}

// seesUsage reports the tenant roles that see usage and limits.
func seesUsage(role string) bool { return role == "owner" || role == "admin" || role == "billing" }
