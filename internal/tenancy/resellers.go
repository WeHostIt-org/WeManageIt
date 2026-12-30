package tenancy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/imageref"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Resellers (docs/TENANTS.md, "Resellers"). Platform staff may make a
// tenant a reseller: its Owners and Admins then create and look after
// tenants of their own, its customers, one level deep. A customer is a
// tenant like any other, apart from its siblings and its reseller:
//
//   - What the customers use counts towards the reseller's own limits too
//     (limitFunction, triggerFunction, hardLimit), and a customer has no
//     more than the reseller of what the platform allows: sections, own
//     servers, registries and outgoing addresses (within).
//   - The reseller sees each customer's name, status, plan, use and
//     members, never its data. It gets in only with support access, as
//     platform staff do: for a while, as a viewer, with a reason, in both
//     Activity logs, and only once the customer approves where its policy
//     asks for that. Such access ends with the person's own place as an
//     Owner or Admin of the reseller (tenant_reseller_managers).
//   - A reseller resumes only what it suspended itself; what the platform
//     or billing suspended stays so.

const resellerTables = `CREATE TABLE IF NOT EXISTS tenant_resellers(
 tenant_id bigint PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE CHECK(tenant_id<>1),
 enabled boolean NOT NULL DEFAULT false,
 most integer NOT NULL DEFAULT 25 CHECK(most BETWEEN 1 AND 1000),
 all_plans boolean NOT NULL DEFAULT false,
 plans bigint[] NOT NULL DEFAULT '{}' CHECK(cardinality(plans)<=200),
 version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '');
ALTER TABLE tenants ADD COLUMN IF NOT EXISTS held_by_reseller boolean NOT NULL DEFAULT false;
ALTER TABLE tenant_support_access ADD COLUMN IF NOT EXISTS via_reseller bigint REFERENCES tenants(id) ON DELETE CASCADE;
DO $$ BEGIN
 IF to_regclass('tenant_reseller_managers') IS NULL THEN
  CREATE VIEW tenant_reseller_managers AS SELECT c.id AS customer_id,p.id AS reseller_id,m.user_id AS manager_id
 FROM tenants c JOIN tenants p ON p.id=c.parent_tenant_id AND p.status='active' JOIN tenant_members m ON m.tenant_id=p.id AND m.removed_at IS NULL AND m.role IN ('owner','admin');
 END IF;
END $$`

const resellerSection = "tenant/customers"

// noHost is an allow-list that allows nothing: an empty one allows every
// public address, and .invalid never resolves (RFC 6761).
const noHost = "nothing.invalid"

// narrow keeps of own what limit covers, and of limit what own covers.
func narrow(own, limit []string, covers func(p, q string) bool) []string {
	out := []string{}
	for _, side := range [][2][]string{{own, limit}, {limit, own}} {
		for _, q := range side[0] {
			if !slices.Contains(out, q) && slices.ContainsFunc(side[1], func(p string) bool { return covers(p, q) }) {
				out = append(out, q)
			}
		}
	}
	return out
}

func registryCovers(p, q string) bool { return p == q || imageref.Glob(p, q) }

func hostCovers(p, q string) bool { return netguard.HostAllowed([]string{p}, q) }

// hostsWithin is a customer's outgoing addresses inside its reseller's.
func hostsWithin(own, limit []string) []string {
	switch {
	case len(limit) == 0:
		return own
	case len(own) == 0:
		return limit
	}
	if out := narrow(own, limit, hostCovers); len(out) > 0 {
		return out
	}
	return []string{noHost}
}

// reach is what tenant id may reach: its own settings, held to its
// reseller's.
func reach(ctx context.Context, q querier, id tenant.ID) (TenantLimits, error) {
	var l, p TenantLimits
	var customer bool
	err := q.QueryRow(tenant.AsPlatform(ctx), `SELECT t.private_sign_in,t.own_servers,t.pull_registries,t.egress_hosts,t.limits_version,p.id IS NOT NULL,
 COALESCE(p.private_sign_in,false),COALESCE(p.own_servers,false),COALESCE(p.pull_registries,'{}'),COALESCE(p.egress_hosts,'{}')
 FROM tenants t LEFT JOIN tenants p ON p.id=t.parent_tenant_id WHERE t.id=$1 AND t.id<>1`, int64(id)).
		Scan(&l.PrivateSignIn, &l.OwnServers, &l.PullRegistries, &l.EgressHosts, &l.Version, &customer, &p.PrivateSignIn, &p.OwnServers, &p.PullRegistries, &p.EgressHosts)
	if err != nil || !customer {
		return l, err
	}
	l.PrivateSignIn, l.OwnServers = l.PrivateSignIn && p.PrivateSignIn, l.OwnServers && p.OwnServers
	l.PullRegistries = narrow(l.PullRegistries, p.PullRegistries, registryCovers)
	l.EgressHosts = hostsWithin(l.EgressHosts, p.EgressHosts)
	return l, nil
}

// hardLimit is the most of a kind tenant id itself may have: its own limit,
// and for a reseller and its customers what the others leave of the
// reseller's. nil is no limit.
func hardLimit(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id tenant.ID, kind string) (*int64, error) {
	ctx = tenant.AsPlatform(ctx)
	k, _ := KindOf(kind)
	others := "0"
	if k.Used != "" {
		others = `COALESCE((SELECT sum(` + k.usedSQL("wmi_g.id") + `) FROM tenants wmi_g WHERE wmi_g.id<>$1::bigint AND (wmi_g.id=h.id OR wmi_g.parent_tenant_id=h.id)),0)`
	}
	var own, shared *int64
	err := q.QueryRow(ctx, `SELECT h.own,CASE WHEN h.shared IS NOT NULL THEN GREATEST(h.shared-`+others+`,0)::bigint END FROM (
 SELECT x.head AS id,wmi_quota_limit($1::bigint,$2,'hard') AS own,CASE WHEN EXISTS(SELECT 1 FROM tenants c WHERE c.parent_tenant_id=x.head) THEN wmi_quota_limit(x.head,$2,'hard') END AS shared
 FROM (SELECT COALESCE(parent_tenant_id,id) AS head FROM tenants WHERE id=$1::bigint) x OFFSET 0) h`, int64(id), kind).Scan(&own, &shared)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if own == nil || shared != nil && *shared < *own {
		own = shared
	}
	return own, err
}

// HardLimit is hardLimit for the modules that count for themselves.
func HardLimit(ctx context.Context, db *pgxpool.Pool, id tenant.ID, kind string) *int64 {
	most, err := hardLimit(ctx, db, id, kind)
	if err != nil {
		return nil
	}
	return most
}

// family is every customer's reseller.
func (m *Module) family(ctx context.Context) (map[tenant.ID]tenant.ID, error) {
	rows, err := m.DB.Query(tenant.AsPlatform(ctx), `SELECT id,parent_tenant_id FROM tenants WHERE parent_tenant_id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[tenant.ID]tenant.ID{}
	for rows.Next() {
		var id, parent int64
		if err := rows.Scan(&id, &parent); err != nil {
			return nil, err
		}
		out[tenant.ID(id)] = tenant.ID(parent)
	}
	return out, rows.Err()
}

func (m *Module) customerIDs(ctx context.Context, id tenant.ID) ([]tenant.ID, error) {
	rows, err := m.DB.Query(tenant.AsPlatform(ctx), `SELECT id FROM tenants WHERE parent_tenant_id=$1 ORDER BY id`, int64(id))
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	out := make([]tenant.ID, len(ids))
	for i, x := range ids {
		out[i] = tenant.ID(x)
	}
	return out, err
}

// sharing are the resellers with customers, and those customers.
func (m *Module) sharing(ctx context.Context) ([]tenant.ID, error) {
	parents, err := m.family(ctx)
	seen := map[tenant.ID]bool{}
	var out []tenant.ID
	for id, parent := range parents {
		for _, t := range []tenant.ID{id, parent} {
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	return out, err
}

// withCustomers adds the use of each reseller's customers to its own, in a
// copy.
func (m *Module) withCustomers(ctx context.Context, used map[tenant.ID]map[string]int64) (map[tenant.ID]map[string]int64, error) {
	parents, err := m.family(ctx)
	if err != nil || len(parents) == 0 {
		return used, err
	}
	out := make(map[tenant.ID]map[string]int64, len(used))
	for id, kinds := range used {
		for _, to := range []tenant.ID{id, parents[id]} {
			if to == 0 {
				continue
			}
			if out[to] == nil {
				out[to] = map[string]int64{}
			}
			for k, v := range kinds {
				out[to][k] += v
			}
		}
	}
	return out, nil
}

// Reseller is a tenant's reseller settings and customers, as platform
// staff see them.
type Reseller struct {
	Enabled bool `json:"enabled"`
	// Most is how many customers it may have, archived ones not counted.
	Most int `json:"most"`
	// AllPlans lets it give any plan, or none; otherwise Plans are the
	// ones it gives, and every customer has one.
	AllPlans bool    `json:"allPlans"`
	Plans    []int64 `json:"plans"`
	Version  int     `json:"version"`
	// Parent is the reseller this tenant is a customer of.
	Parent    *TenantName `json:"parent,omitempty"`
	Customers []Customer  `json:"customers"`
}

// TenantName names a tenant.
type TenantName struct {
	ID   int64  `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// Customer is a reseller's tenant as the reseller sees it.
type Customer struct {
	ID              int64      `json:"id"`
	Slug            string     `json:"slug"`
	Name            string     `json:"name"`
	OwnerContact    string     `json:"ownerContact"`
	Status          string     `json:"status"`
	StatusReason    string     `json:"statusReason"`
	StatusChangedAt *time.Time `json:"statusChangedAt,omitempty"`
	// Held is a suspension the reseller made, which it can end.
	Held        bool       `json:"held"`
	RetainUntil *time.Time `json:"retainUntil,omitempty"`
	PlanID      *int64     `json:"planId"`
	PlanName    string     `json:"planName"`
	Members     int        `json:"members"`
	Servers     int64      `json:"servers"`
	// Storage is the bytes of its backups and Docs files.
	Storage   int64     `json:"storage"`
	CreatedAt time.Time `json:"createdAt"`
	Version   int       `json:"version"`
}

func (m *Module) customers(ctx context.Context, q querier, parent tenant.ID, only int64) ([]Customer, error) {
	count := func(keys ...string) string {
		out := []string{"0"}
		for _, key := range keys {
			if k, ok := KindOf(key); ok && m.has(key) {
				out = append(out, k.usedSQL("t.id"))
			}
		}
		return "(" + strings.Join(out, "+") + ")::bigint"
	}
	rows, err := q.Query(tenant.AsPlatform(ctx), `SELECT t.id,t.slug,t.name,t.owner_contact,t.status,t.status_reason,t.status_changed_at,t.held_by_reseller AND t.status='suspended',t.retain_until,q.plan_id,COALESCE(p.name,''),
 (SELECT count(*) FROM tenant_members x WHERE x.tenant_id=t.id AND x.removed_at IS NULL),`+count("servers")+`,`+count("backup_storage", "docs_files")+`,t.created_at,t.version
 FROM tenants t LEFT JOIN tenant_quotas q ON q.tenant_id=t.id LEFT JOIN tenant_plans p ON p.id=q.plan_id
 WHERE t.parent_tenant_id=$1 AND ($2::bigint=0 OR t.id=$2) ORDER BY t.status='archived',lower(t.name),t.id`, int64(parent), only)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Customer{}
	for rows.Next() {
		var c Customer
		if err := rows.Scan(&c.ID, &c.Slug, &c.Name, &c.OwnerContact, &c.Status, &c.StatusReason, &c.StatusChangedAt, &c.Held, &c.RetainUntil, &c.PlanID, &c.PlanName, &c.Members, &c.Servers, &c.Storage, &c.CreatedAt, &c.Version); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func readReseller(ctx context.Context, q querier, id tenant.ID) (Reseller, error) {
	out := Reseller{Most: 25, Plans: []int64{}, Customers: []Customer{}}
	var parent, slug, name = (*int64)(nil), "", ""
	err := q.QueryRow(tenant.AsPlatform(ctx), `SELECT COALESCE(r.enabled,false),COALESCE(r.most,25),COALESCE(r.all_plans,false),COALESCE(r.plans,'{}'),COALESCE(r.version,0),p.id,COALESCE(p.slug,''),COALESCE(p.name,'')
 FROM tenants t LEFT JOIN tenant_resellers r ON r.tenant_id=t.id LEFT JOIN tenants p ON p.id=t.parent_tenant_id WHERE t.id=$1 AND t.id<>1`, int64(id)).
		Scan(&out.Enabled, &out.Most, &out.AllPlans, &out.Plans, &out.Version, &parent, &slug, &name)
	if parent != nil {
		out.Parent = &TenantName{*parent, slug, name}
	}
	return out, err
}

func (m *Module) GetReseller(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok || !m.exists(w, r, id) {
		return
	}
	m.showReseller(w, r, id)
}

func (m *Module) showReseller(w http.ResponseWriter, r *http.Request, id tenant.ID) {
	out, err := readReseller(r.Context(), m.DB, id)
	if err == nil {
		out.Customers, err = m.customers(r.Context(), m.DB, id, 0)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the reseller settings")
		return
	}
	platform.JSON(w, 200, out)
}

// ResellerInput changes a tenant's reseller settings.
type ResellerInput struct {
	Enabled  bool    `json:"enabled"`
	Most     int     `json:"most"`
	AllPlans bool    `json:"allPlans"`
	Plans    []int64 `json:"plans"`
	Version  int     `json:"version"`
}

// answer writes err: a refusal's own words, or what.
func answer(w http.ResponseWriter, err error, what string) {
	var no refusal
	if errors.As(err, &no) {
		platform.Error(w, no.status, no.text)
		return
	}
	platform.Error(w, 500, what)
}

// change runs do in a transaction; a refusal it returns is the answer. It
// reports whether the change was saved.
func (m *Module) change(w http.ResponseWriter, r *http.Request, what string, do func(ctx context.Context, tx pgx.Tx) error) bool {
	ctx := tenant.AsPlatform(r.Context())
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return false
	}
	defer tx.Rollback(ctx)
	if err = do(ctx, tx); err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		answer(w, err, what)
		return false
	}
	return true
}

func (m *Module) PutReseller(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok || !m.exists(w, r, id) {
		return
	}
	var in ResellerInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Most < 1 || in.Most > 1000 {
		platform.Error(w, 400, "A reseller has 1 to 1000 customers")
		return
	}
	slices.Sort(in.Plans)
	in.Plans = slices.Compact(in.Plans)
	if in.AllPlans || in.Plans == nil {
		in.Plans = []int64{}
	}
	if in.Enabled && !in.AllPlans && len(in.Plans) == 0 {
		platform.Error(w, 400, "Choose the plans the reseller may give, or all of them")
		return
	}
	if !m.change(w, r, "Could not save the reseller settings", func(ctx context.Context, tx pgx.Tx) error {
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM tenants WHERE id=$1 FOR UPDATE`, int64(id)).Scan(&status); err != nil {
			return err
		}
		if status == "archived" {
			return refusal{409, "This tenant is archived"}
		}
		before, err := readReseller(ctx, tx, id)
		if err != nil {
			return err
		}
		if before.Version != in.Version {
			return refusal{409, "The reseller settings changed since you opened them; reload and try again"}
		}
		var known, customers int
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM tenant_plans WHERE id=ANY($1)),(SELECT count(*) FROM tenants WHERE parent_tenant_id=$2)`, in.Plans, int64(id)).Scan(&known, &customers); err != nil {
			return err
		}
		switch {
		case known != len(in.Plans):
			return refusal{400, "One of those plans does not exist"}
		case in.Enabled && before.Parent != nil:
			return refusal{409, "A reseller's customer cannot be a reseller itself"}
		case !in.Enabled && customers > 0:
			return refusal{409, "This reseller has customers. Move them out first"}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tenant_resellers AS x(tenant_id,enabled,most,all_plans,plans,updated_by) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(tenant_id) DO UPDATE SET enabled=$2,most=$3,all_plans=$4,plans=$5,updated_by=$6,updated_at=now(),version=x.version+1`, int64(id), in.Enabled, in.Most, in.AllPlans, in.Plans, platform.CurrentUser(r).Username); err != nil {
			return err
		}
		return both(ctx, tx, id, platform.Entry(r, "tenancy.reseller.update", id.String(), "success", map[string]any{
			"before": map[string]any{"enabled": before.Enabled, "most": before.Most, "allPlans": before.AllPlans, "plans": before.Plans},
			"after":  map[string]any{"enabled": in.Enabled, "most": in.Most, "allPlans": in.AllPlans, "plans": in.Plans}}))
	}) {
		return
	}
	m.showReseller(w, r, id)
}

// ParentInput puts a tenant under a reseller, or on its own with null.
type ParentInput struct {
	ResellerID *int64 `json:"resellerId"`
}

// PutParent moves a tenant to a reseller or away from one. Support access
// the former reseller's people had ends at once.
func (m *Module) PutParent(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, false) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok || !m.exists(w, r, id) {
		return
	}
	var in ParentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !m.change(w, r, "Could not move the tenant", func(ctx context.Context, tx pgx.Tx) error {
		ids := []int64{int64(id)}
		if in.ResellerID != nil {
			ids = append(ids, *in.ResellerID)
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM tenants WHERE id=ANY($1) ORDER BY id FOR UPDATE`, ids); err != nil {
			return err
		}
		own, err := readReseller(ctx, tx, id)
		if err != nil {
			return err
		}
		if own.Enabled {
			return refusal{409, "A reseller cannot be another's customer"}
		}
		if in.ResellerID != nil {
			to, err := readReseller(ctx, tx, tenant.ID(*in.ResellerID))
			if errors.Is(err, pgx.ErrNoRows) || err == nil && !to.Enabled {
				return refusal{400, "That tenant is not a reseller"}
			}
			if err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE tenants SET parent_tenant_id=$2,held_by_reseller=false,version=version+1,updated_at=now() WHERE id=$1`, int64(id), in.ResellerID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE tenant_support_access SET ended_at=now(),ended_by=$2 WHERE tenant_id=$1 AND via_reseller IS NOT NULL AND ended_at IS NULL`, int64(id), platform.CurrentUser(r).Username+" (moved)"); err != nil {
			return err
		}
		e := platform.Entry(r, "tenancy.reseller.move", id.String(), "success", map[string]any{"from": own.Parent, "to": in.ResellerID})
		for _, to := range []*int64{in.ResellerID, parentID(own)} {
			if to != nil {
				if err := entry(ctx, tx, tenant.ID(*to), e); err != nil {
					return err
				}
			}
		}
		return both(ctx, tx, id, e)
	}) {
		return
	}
	m.refreshDomains(r.Context())
	m.showReseller(w, r, id)
}

func parentID(x Reseller) *int64 {
	if x.Parent == nil {
		return nil
	}
	return &x.Parent.ID
}

// reselling is managing for a reseller.
func (m *Module) reselling(w http.ResponseWriter, r *http.Request) (Access, Reseller, bool) {
	a, ok := managing(w, r)
	if !ok {
		return a, Reseller{}, false
	}
	own, err := readReseller(r.Context(), m.DB, a.Tenant)
	if err != nil {
		platform.Error(w, 500, "Could not load the customers")
		return a, own, false
	}
	if !own.Enabled {
		platform.Error(w, 404, "Not found")
		return a, own, false
	}
	return a, own, true
}

// customer is reselling for the customer the path names. Another
// reseller's customer, or any other tenant, is not found.
func (m *Module) customer(w http.ResponseWriter, r *http.Request) (Access, Reseller, Customer, bool) {
	a, own, ok := m.reselling(w, r)
	if !ok {
		return a, own, Customer{}, false
	}
	id, ok := pathTenant(w, r)
	if !ok {
		return a, own, Customer{}, false
	}
	list, err := m.customers(r.Context(), m.DB, a.Tenant, int64(id))
	if err != nil {
		platform.Error(w, 500, "Could not load the customer")
		return a, own, Customer{}, false
	}
	if len(list) != 1 {
		platform.Error(w, 404, "Tenant not found")
		return a, own, Customer{}, false
	}
	return a, own, list[0], true
}

// Customers is a reseller's own page.
type Customers struct {
	Most      int        `json:"most"`
	AllPlans  bool       `json:"allPlans"`
	Plans     []PlanName `json:"plans"`
	Customers []Customer `json:"customers"`
	// Access is what the reseller may reach, the most its customers may.
	Access CustomerAccess `json:"access"`
}

// PlanName names a plan the reseller may give.
type PlanName struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Limits      Limits `json:"limits"`
}

// CustomerAccess is what a customer may reach, within its reseller's own.
type CustomerAccess struct {
	OwnServers     bool     `json:"ownServers"`
	PullRegistries []string `json:"pullRegistries"`
	EgressHosts    []string `json:"egressHosts"`
}

func accessOf(l TenantLimits) CustomerAccess {
	return CustomerAccess{l.OwnServers, l.PullRegistries, l.EgressHosts}
}

func (m *Module) ListCustomers(w http.ResponseWriter, r *http.Request) {
	a, own, ok := m.reselling(w, r)
	if !ok {
		return
	}
	ctx := tenant.AsPlatform(r.Context())
	out := Customers{Most: own.Most, AllPlans: own.AllPlans, Plans: []PlanName{}}
	rows, err := m.DB.Query(ctx, `SELECT id,name,description,limits FROM tenant_plans WHERE NOT archived AND ($1 OR id=ANY($2)) ORDER BY lower(name),id`, own.AllPlans, own.Plans)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var p PlanName
			var raw []byte
			if err = rows.Scan(&p.ID, &p.Name, &p.Description, &raw); err != nil {
				break
			}
			_ = json.Unmarshal(raw, &p.Limits)
			out.Plans = append(out.Plans, p)
		}
		rows.Close()
		if err == nil {
			err = rows.Err()
		}
	}
	if err == nil {
		out.Customers, err = m.customers(ctx, m.DB, a.Tenant, 0)
	}
	var l TenantLimits
	if err == nil {
		l, err = reach(ctx, m.DB, a.Tenant)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the customers")
		return
	}
	out.Access = accessOf(l)
	platform.JSON(w, 200, out)
}

// CustomerDetail is one customer with its use and what it may reach.
type CustomerDetail struct {
	Customer Customer       `json:"customer"`
	Usage    []Meter        `json:"usage"`
	Access   CustomerAccess `json:"access"`
}

func (m *Module) showCustomer(w http.ResponseWriter, r *http.Request, status int, reseller tenant.ID, id int64) {
	ctx := tenant.AsPlatform(r.Context())
	list, err := m.customers(ctx, m.DB, reseller, id)
	var q Quota
	var l TenantLimits
	if err == nil && len(list) == 1 {
		if q, err = m.quota(ctx, tenant.ID(id)); err == nil {
			l, err = reach(ctx, m.DB, tenant.ID(id))
		}
	}
	if err != nil || len(list) != 1 {
		platform.Error(w, 500, "Could not load the customer")
		return
	}
	platform.JSON(w, status, CustomerDetail{list[0], q.Usage, accessOf(l)})
}

func (m *Module) GetCustomer(w http.ResponseWriter, r *http.Request) {
	if a, _, c, ok := m.customer(w, r); ok {
		m.showCustomer(w, r, 200, a.Tenant, c.ID)
	}
}

func (m *Module) CustomerMembers(w http.ResponseWriter, r *http.Request) {
	if _, _, c, ok := m.customer(w, r); ok {
		m.members(w, r.WithContext(tenant.AsPlatform(r.Context())), tenant.ID(c.ID))
	}
}

// CustomerInput creates or changes a customer. Slug counts only when
// creating.
type CustomerInput struct {
	Slug         string `json:"slug"`
	Name         string `json:"name"`
	OwnerContact string `json:"ownerContact"`
	PlanID       *int64 `json:"planId"`
	// Access may be left out: a new customer then gets the reseller's own.
	Access  *CustomerAccess `json:"access,omitempty"`
	Version int             `json:"version"`
}

// CreatedCustomer is a new customer and its first owner's invitation,
// whose link is shown this once.
type CreatedCustomer struct {
	Customer   Customer      `json:"customer"`
	Invitation NewInvitation `json:"invitation"`
}

// check cleans the input against what the reseller may give; current is
// the plan the customer has, which it may keep.
func (in *CustomerInput) check(ctx context.Context, tx pgx.Tx, own Reseller, most CustomerAccess, current *int64) error {
	if in.PlanID == nil {
		if !own.AllPlans {
			return refusal{400, "Choose a plan"}
		}
	} else if current == nil || *current != *in.PlanID {
		var open bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tenant_plans WHERE id=$1 AND NOT archived)`, *in.PlanID).Scan(&open); err != nil {
			return err
		}
		if !open || !own.AllPlans && !slices.Contains(own.Plans, *in.PlanID) {
			return refusal{400, "That plan is not one you may give"}
		}
	}
	if in.Access == nil {
		return nil
	}
	x := in.Access
	var problem string
	if x.PullRegistries, problem = cleanRegistries(x.PullRegistries); problem != "" {
		return refusal{400, problem}
	}
	if x.EgressHosts, problem = cleanHosts(x.EgressHosts); problem != "" {
		return refusal{400, problem}
	}
	if x.OwnServers && !most.OwnServers {
		return refusal{400, "Your provider does not let you connect servers, so your customers cannot either"}
	}
	for _, q := range x.PullRegistries {
		if !slices.ContainsFunc(most.PullRegistries, func(p string) bool { return registryCovers(p, q) }) {
			return refusal{400, "You may not pull images from " + q + " yourself, so your customers cannot either"}
		}
	}
	for _, q := range x.EgressHosts {
		if !netguard.HostAllowed(most.EgressHosts, q) {
			return refusal{400, "You may not reach " + q + " yourself, so your customers cannot either"}
		}
	}
	return nil
}

func setPlan(ctx context.Context, tx pgx.Tx, id int64, plan *int64, by string) error {
	_, err := tx.Exec(ctx, `INSERT INTO tenant_quotas AS q(tenant_id,plan_id,updated_by) VALUES($1,$2,$3)
 ON CONFLICT(tenant_id) DO UPDATE SET plan_id=$2,updated_by=$3,updated_at=now(),version=q.version+1 WHERE q.plan_id IS DISTINCT FROM $2`, id, plan, by)
	return err
}

func setAccess(ctx context.Context, tx pgx.Tx, id int64, x CustomerAccess) error {
	_, err := tx.Exec(ctx, `UPDATE tenants SET own_servers=$2,pull_registries=$3,egress_hosts=$4,limits_version=limits_version+1 WHERE id=$1`, id, x.OwnServers, x.PullRegistries, x.EgressHosts)
	return err
}

// record writes a reseller's change to the platform's Activity, its own
// and its customer's.
func record(ctx context.Context, tx pgx.Tx, reseller tenant.ID, customer int64, e platform.AuditEntry) error {
	if err := entry(ctx, tx, reseller, e); err != nil {
		return err
	}
	return both(ctx, tx, tenant.ID(customer), e)
}

func (m *Module) CreateCustomer(w http.ResponseWriter, r *http.Request) {
	a, _, ok := m.reselling(w, r)
	if !ok || !m.stepUp(w, r, false) {
		return
	}
	var in CustomerInput
	if !platform.Decode(w, r, &in) {
		return
	}
	t := TenantInput{Slug: in.Slug, Name: in.Name, OwnerContact: in.OwnerContact}
	if p := t.clean(true); p != "" {
		platform.Error(w, 400, p)
		return
	}
	var id int64
	var inv NewInvitation
	if !m.change(w, r, "Could not create the customer", func(ctx context.Context, tx pgx.Tx) error {
		// Two creations at once queue here, so both cannot take the last
		// place.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM tenants WHERE id=$1 FOR UPDATE`, int64(a.Tenant)); err != nil {
			return err
		}
		own, err := readReseller(ctx, tx, a.Tenant)
		if err != nil {
			return err
		}
		var have int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenants WHERE parent_tenant_id=$1 AND status<>'archived'`, int64(a.Tenant)).Scan(&have); err != nil {
			return err
		}
		if !own.Enabled || have >= own.Most {
			return refusal{409, "You have as many customers as your provider lets you have. Archive one, or ask for more"}
		}
		l, err := reach(ctx, tx, a.Tenant)
		if err != nil {
			return err
		}
		if err := in.check(ctx, tx, own, accessOf(l), nil); err != nil {
			return err
		}
		if in.Access == nil {
			x := accessOf(l)
			in.Access = &x
		}
		by := platform.CurrentUser(r).Username
		err = tx.QueryRow(ctx, `INSERT INTO tenants(slug,name,owner_contact,created_by,status_changed_at,status_changed_by,parent_tenant_id) VALUES($1,$2,$3,$4,now(),$4,$5) RETURNING id`,
			t.Slug, t.Name, t.OwnerContact, by, int64(a.Tenant)).Scan(&id)
		if uniqueViolation(err) {
			return refusal{409, "That slug is taken; choose another"}
		}
		if err == nil {
			err = setPlan(ctx, tx, id, in.PlanID, by)
		}
		if err == nil {
			err = setAccess(ctx, tx, id, *in.Access)
		}
		if err == nil {
			inv, err = m.invite(ctx, tx, tenant.ID(id), "owner", "First owner", t.InvitationDays, by)
		}
		if err != nil {
			return err
		}
		return record(ctx, tx, a.Tenant, id, platform.Entry(r, "tenancy.customer.create", t.Slug, "success", map[string]any{"name": t.Name, "plan": in.PlanID, "access": in.Access}))
	}) {
		return
	}
	list, err := m.customers(r.Context(), m.DB, a.Tenant, id)
	if err != nil || len(list) != 1 {
		platform.Error(w, 500, "The customer was created, but could not be read")
		return
	}
	platform.JSON(w, 201, CreatedCustomer{list[0], inv})
}

func (m *Module) UpdateCustomer(w http.ResponseWriter, r *http.Request) {
	a, own, c, ok := m.customer(w, r)
	if !ok || !m.stepUp(w, r, false) {
		return
	}
	var in CustomerInput
	if !platform.Decode(w, r, &in) {
		return
	}
	t := TenantInput{Name: in.Name, OwnerContact: in.OwnerContact}
	if p := t.clean(false); p != "" {
		platform.Error(w, 400, p)
		return
	}
	if in.Slug != "" && NormalizeSlug(in.Slug) != c.Slug {
		platform.Error(w, 400, "A tenant's slug never changes")
		return
	}
	if !m.change(w, r, "Could not save the customer", func(ctx context.Context, tx pgx.Tx) error {
		l, err := reach(ctx, tx, a.Tenant)
		if err != nil {
			return err
		}
		if err := in.check(ctx, tx, own, accessOf(l), c.PlanID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE tenants SET name=$2,owner_contact=$3,version=version+1,updated_at=now() WHERE id=$1 AND version=$4 AND parent_tenant_id=$5 AND status<>'archived'`,
			c.ID, t.Name, t.OwnerContact, in.Version, int64(a.Tenant))
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			if c.Status == "archived" {
				return refusal{409, "This tenant is archived"}
			}
			return refusal{409, "This tenant changed since you opened it; reload and try again"}
		}
		if err := setPlan(ctx, tx, c.ID, in.PlanID, platform.CurrentUser(r).Username); err != nil {
			return err
		}
		if in.Access != nil {
			if err := setAccess(ctx, tx, c.ID, *in.Access); err != nil {
				return err
			}
		}
		return record(ctx, tx, a.Tenant, c.ID, platform.Entry(r, "tenancy.customer.update", c.Slug, "success", map[string]any{
			"before": map[string]any{"name": c.Name, "plan": c.PlanID}, "after": map[string]any{"name": t.Name, "plan": in.PlanID, "access": in.Access}}))
	}) {
		return
	}
	m.showCustomer(w, r, 200, a.Tenant, c.ID)
}

// InviteCustomer makes a new link for the customer's first owner while it
// has no members; from then on its own Owners invite people.
func (m *Module) InviteCustomer(w http.ResponseWriter, r *http.Request) {
	a, _, c, ok := m.customer(w, r)
	if !ok || !m.stepUp(w, r, false) {
		return
	}
	var inv NewInvitation
	if !m.change(w, r, "Could not create the invitation", func(ctx context.Context, tx pgx.Tx) error {
		var status string
		var members int
		if err := tx.QueryRow(ctx, `SELECT status,(SELECT count(*) FROM tenant_members WHERE tenant_id=t.id) FROM tenants t WHERE id=$1 FOR UPDATE`, c.ID).Scan(&status, &members); err != nil {
			return err
		}
		if status != "active" {
			return refusal{409, "This tenant is " + status}
		}
		if members > 0 {
			return refusal{409, "This customer has members, who invite others themselves"}
		}
		by := platform.CurrentUser(r).Username
		if _, err := tx.Exec(ctx, `UPDATE tenant_invitations SET revoked_at=now(),revoked_by=$2 WHERE tenant_id=$1 AND accepted_at IS NULL AND revoked_at IS NULL`, c.ID, by); err != nil {
			return err
		}
		var err error
		if inv, err = m.invite(ctx, tx, tenant.ID(c.ID), "owner", "First owner", 7, by); err != nil {
			return err
		}
		return record(ctx, tx, a.Tenant, c.ID, platform.Entry(r, "tenancy.invitation.create", inv.ID, "success", map[string]any{"role": "owner", "days": 7, "note": "First owner"}))
	}) {
		return
	}
	platform.JSON(w, 201, inv)
}

// moved runs move for a reseller's customer, with the reseller's own
// Activity entry, and answers with the customer.
func (m *Module) moved(w http.ResponseWriter, r *http.Request, a Access, c Customer, from, to, reason, action string, details map[string]any, extra func(context.Context, pgx.Tx) error) {
	r = r.WithContext(tenant.AsPlatform(r.Context()))
	if _, ok := m.move(w, r, tenant.ID(c.ID), from, to, reason, action, details, func(tx pgx.Tx) error {
		if err := extra(r.Context(), tx); err != nil {
			return err
		}
		return entry(r.Context(), tx, a.Tenant, platform.Entry(r, action, c.Slug, "success", map[string]any{"reason": reason}))
	}); ok {
		m.showCustomer(w, r, 200, a.Tenant, c.ID)
	}
}

// ReasonInput says why.
type ReasonInput struct {
	Reason string `json:"reason"`
}

func (m *Module) SuspendCustomer(w http.ResponseWriter, r *http.Request) {
	a, _, c, ok := m.customer(w, r)
	if !ok || !m.stepUp(w, r, false) {
		return
	}
	var in ReasonInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, okText := cleanText(in.Reason, 500)
	if !okText || len(reason) < 5 {
		platform.Error(w, 400, "Give a reason of 5 to 500 characters on one line")
		return
	}
	m.moved(w, r, a, c, "active", "suspended", reason, "tenancy.tenant.suspend", nil, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE tenants SET held_by_reseller=true WHERE id=$1`, c.ID)
		return err
	})
}

func (m *Module) ResumeCustomer(w http.ResponseWriter, r *http.Request) {
	a, _, c, ok := m.customer(w, r)
	if !ok || !m.stepUp(w, r, false) {
		return
	}
	var in struct{}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	m.moved(w, r, a, c, "suspended", "active", "", "tenancy.tenant.resume", nil, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE tenants SET held_by_reseller=false WHERE id=$1 AND held_by_reseller`, c.ID)
		if err == nil && tag.RowsAffected() != 1 {
			return refusal{409, "Your provider suspended this customer, so only your provider can resume it"}
		}
		return err
	})
}

// ArchiveCustomerInput confirms with the customer's slug.
type ArchiveCustomerInput struct {
	Confirm string `json:"confirm"`
	Reason  string `json:"reason"`
}

// ArchiveCustomer closes a customer for good, keeping its data 90 days as
// the platform does by default.
func (m *Module) ArchiveCustomer(w http.ResponseWriter, r *http.Request) {
	a, _, c, ok := m.customer(w, r)
	if !ok || !m.stepUp(w, r, true) {
		return
	}
	var in ArchiveCustomerInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Confirm != c.Slug {
		platform.Error(w, 400, "Type the tenant's slug to confirm")
		return
	}
	reason, okText := cleanText(in.Reason, 500)
	if !okText {
		platform.Error(w, 400, "Use a reason of up to 500 characters on one line")
		return
	}
	const days = 90
	m.moved(w, r, a, c, "active,suspended,pending", "archived", reason, "tenancy.tenant.archive", map[string]any{"retentionDays": days}, func(ctx context.Context, tx pgx.Tx) error {
		return closeTenant(ctx, tx, tenant.ID(c.ID), days, platform.CurrentUser(r).Username)
	})
}

// SupportCustomer starts support access to a customer for the reseller's
// Owner or Admin who asks.
func (m *Module) SupportCustomer(w http.ResponseWriter, r *http.Request) {
	a, _, c, ok := m.customer(w, r)
	if !ok || !m.stepUp(w, r, true) {
		return
	}
	m.startSupport(w, r.WithContext(tenant.AsPlatform(r.Context())), tenant.ID(c.ID), a.Tenant)
}
