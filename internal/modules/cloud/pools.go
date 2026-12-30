package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// schemaV3 is CP3 to CP5: pools of servers of one size on one connection,
// their autoscaling policy and the record of every decision the autoscaler
// takes (including deciding not to act).
//
// A server belongs to a pool only by cloud_servers.pool_id, written when the
// pool itself asked for the server. The wmi-pool tag at the provider is
// informative: anyone with the provider's console can edit it, so it never
// decides anything. bound says how the record learned the provider's ID:
// "answer" from the create's own answer, "tag" when it was recovered by its
// tags after the answer was lost. Only "answer" servers are ever chosen for
// scale-in.
const schemaV3 = `
CREATE TABLE cloud_pools(
 id uuid PRIMARY KEY, name text NOT NULL, provider_id uuid NOT NULL REFERENCES cloud_providers(id),
 type text NOT NULL, location text NOT NULL, image text NOT NULL, unit_monthly bigint NOT NULL DEFAULT 0,
 min_size integer NOT NULL DEFAULT 0 CHECK(min_size BETWEEN 0 AND 100),
 max_size integer NOT NULL DEFAULT 1 CHECK(max_size BETWEEN 1 AND 100 AND max_size >= min_size),
 mode text NOT NULL DEFAULT 'off' CHECK(mode IN ('off','simulate','propose','act')),
 metric text NOT NULL DEFAULT 'cpu' CHECK(metric IN ('cpu','memory')),
 out_above integer NOT NULL DEFAULT 75 CHECK(out_above BETWEEN 1 AND 100),
 in_below integer NOT NULL DEFAULT 25 CHECK(in_below BETWEEN 0 AND 99),
 sustain_minutes integer NOT NULL DEFAULT 10 CHECK(sustain_minutes BETWEEN 5 AND 60),
 cooldown_out_minutes integer NOT NULL DEFAULT 15 CHECK(cooldown_out_minutes BETWEEN 5 AND 1440),
 cooldown_in_minutes integer NOT NULL DEFAULT 60 CHECK(cooldown_in_minutes BETWEEN 15 AND 1440),
 max_step integer NOT NULL DEFAULT 1 CHECK(max_step BETWEEN 1 AND 5),
 scale_in boolean NOT NULL DEFAULT false,
 drain_minutes integer NOT NULL DEFAULT 15 CHECK(drain_minutes BETWEEN 5 AND 1440),
 state text NOT NULL DEFAULT 'ok' CHECK(state IN ('ok','stopped')), stop_reason text NOT NULL DEFAULT '', stopped_at timestamptz,
 errors integer NOT NULL DEFAULT 0, backoff_until timestamptz,
 last_out_at timestamptz, last_in_at timestamptz, evaluated_at timestamptz,
 decision text NOT NULL DEFAULT '', signal text NOT NULL DEFAULT '', target integer NOT NULL DEFAULT 0,
 version integer NOT NULL DEFAULT 1, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz, archived_at timestamptz);
CREATE UNIQUE INDEX cloud_pools_name ON cloud_pools(lower(name)) WHERE archived_at IS NULL;
CREATE TABLE cloud_scale_events(
 id bigserial PRIMARY KEY, pool_id uuid NOT NULL REFERENCES cloud_pools(id), at timestamptz NOT NULL,
 mode text NOT NULL DEFAULT '', action text NOT NULL CHECK(action IN ('none','out','in','drain','undrain','stop','resume','change')),
 count integer NOT NULL DEFAULT 0, size integer NOT NULL DEFAULT 0, target integer NOT NULL DEFAULT 0,
 signal text NOT NULL DEFAULT '', reason text NOT NULL, actor text NOT NULL DEFAULT 'autoscaler', operations text[] NOT NULL DEFAULT '{}');
CREATE INDEX cloud_scale_events_pool ON cloud_scale_events(pool_id, at DESC);
ALTER TABLE cloud_servers ADD COLUMN pool_id uuid REFERENCES cloud_pools(id), ADD COLUMN bound text NOT NULL DEFAULT '', ADD COLUMN drain_at timestamptz;
CREATE INDEX cloud_servers_pool ON cloud_servers(pool_id) WHERE pool_id IS NOT NULL;
INSERT INTO module_migrations VALUES('cloud',3);`

// Pool modes, from safest: off (nothing is evaluated), simulate (decisions
// are recorded, nothing is asked), notify (an alert says what the pool
// would do), propose (each change waits in
// Approvals) and act (changes run within the rails without an approval).
var poolModes = []string{"off", "simulate", "notify", "propose", "act"}

func modeRank(m string) int {
	for i, x := range poolModes {
		if x == m {
			return i
		}
	}
	return 0
}

// poolName is a pool's name: its servers are named after it with a short
// suffix, so it is a host name prefix.
var poolName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)

// Pool is a group of servers of one size on one connection, with its
// autoscaling policy and what the autoscaler last decided.
type Pool struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	ProviderID string `json:"providerId"`
	Connection string `json:"connection"`
	Currency   string `json:"currency"`
	Type       string `json:"type"`
	Location   string `json:"location"`
	Image      string `json:"image"`
	MinSize    int    `json:"minSize"`
	MaxSize    int    `json:"maxSize"`
	// Mode is off, simulate, propose or act.
	Mode string `json:"mode"`
	// Metric is cpu or memory: the pool's average use, in percent.
	Metric string `json:"metric"`
	// OutAbove and InBelow are the thresholds; they are at least 20 points
	// apart so the pool cannot flap between them.
	OutAbove           int  `json:"outAbove"`
	InBelow            int  `json:"inBelow"`
	SustainMinutes     int  `json:"sustainMinutes"`
	CooldownOutMinutes int  `json:"cooldownOutMinutes"`
	CooldownInMinutes  int  `json:"cooldownInMinutes"`
	MaxStep            int  `json:"maxStep"`
	ScaleIn            bool `json:"scaleIn"`
	DrainMinutes       int  `json:"drainMinutes"`
	// State is ok, or stopped by a safety brake with StopReason; an
	// administrator resumes it.
	State        string     `json:"state"`
	StopReason   string     `json:"stopReason"`
	StoppedAt    *time.Time `json:"stoppedAt"`
	Errors       int        `json:"errors"`
	BackoffUntil *time.Time `json:"backoffUntil"`
	LastOutAt    *time.Time `json:"lastOutAt"`
	LastInAt     *time.Time `json:"lastInAt"`
	EvaluatedAt  *time.Time `json:"evaluatedAt"`
	Decision     string     `json:"decision"`
	Signal       string     `json:"signal"`
	Target       int        `json:"target"`
	// Size counts the pool's servers that are not certainly gone (asked
	// for, booting, enrolled, failed to enrol, lost or being destroyed);
	// Enrolled, Pending (asked for or booting) and Draining are parts of it.
	Size     int `json:"size"`
	Enrolled int `json:"enrolled"`
	Pending  int `json:"pending"`
	Draining int `json:"draining"`
	// UnitMonthly is one server's estimated monthly cost, AtMax the pool's
	// at its maximum, Monthly what its servers cost now.
	UnitMonthly string     `json:"unitMonthly"`
	AtMax       string     `json:"atMax"`
	Monthly     string     `json:"monthly"`
	Version     int        `json:"version"`
	CreatedBy   string     `json:"createdBy"`
	UpdatedBy   string     `json:"updatedBy"`
	UpdatedAt   *time.Time `json:"updatedAt"`
	// Backend is cloud (the pool creates and destroys servers) or iac (it
	// asks an IaC environment for a plan with IacVariable set to the new
	// size; see iacpool.go). IacTarget names the environment; IacPending
	// says an autoscale plan of it waits for review or apply.
	Backend          string `json:"backend"`
	IacEnvironmentID string `json:"iacEnvironmentId"`
	IacVariable      string `json:"iacVariable"`
	IacTarget        string `json:"iacTarget"`
	IacPending       bool   `json:"iacPending"`
	// Policy is what the pool weighs and gives its servers beside its
	// thresholds; Least is its fewest servers at this moment, with a hold
	// and scheduled capacity.
	Policy PoolPolicy `json:"policy"`
	Least  int        `json:"least"`
	// Paused is the pool's own pause switch. HoldSize keeps it at one size
	// until HoldUntil.
	Paused    bool       `json:"paused"`
	PausedBy  string     `json:"pausedBy"`
	HoldSize  *int       `json:"holdSize"`
	HoldUntil *time.Time `json:"holdUntil"`
	HoldBy    string     `json:"holdBy"`
	// QueuedOrders wait for a server, as a Flow last reported at QueuedAt.
	QueuedOrders   int        `json:"queuedOrders"`
	QueuedMemoryMB int        `json:"queuedMemoryMb"`
	QueuedAt       *time.Time `json:"queuedAt"`
	// iacBy is who set the IaC backend up; plans act as them.
	iacBy string
}

const poolColumns = `l.id::text,l.name,l.provider_id::text,p.name,p.currency,l.type,l.location,l.image,l.min_size,l.max_size,l.mode,l.metric,l.out_above,l.in_below,
 l.sustain_minutes,l.cooldown_out_minutes,l.cooldown_in_minutes,l.max_step,l.scale_in,l.drain_minutes,l.state,l.stop_reason,l.stopped_at,l.errors,l.backoff_until,
 l.last_out_at,l.last_in_at,l.evaluated_at,l.decision,l.signal,l.target,l.unit_monthly,l.version,l.created_by,l.updated_by,l.updated_at,
 (SELECT count(*) FROM cloud_servers s WHERE s.pool_id=l.id AND s.state = ANY($1)),
 (SELECT count(*) FROM cloud_servers s WHERE s.pool_id=l.id AND s.state='enrolled'),
 (SELECT count(*) FROM cloud_servers s WHERE s.pool_id=l.id AND s.state IN ('requested','creating','booting')),
 (SELECT count(*) FROM cloud_servers s WHERE s.pool_id=l.id AND s.drain_at IS NOT NULL AND s.state = ANY($1)),
 (SELECT COALESCE(sum(s.monthly),0) FROM cloud_servers s WHERE s.pool_id=l.id AND s.state = ANY($1)),
 l.backend,l.iac_environment_id,l.iac_variable,l.iac_target,l.iac_by_id,
 l.policy,l.paused,l.paused_by,l.hold_size,l.hold_until,l.hold_by,l.queued_orders,l.queued_memory_mb,l.queued_at`

func scanPool(row pgx.Row) (Pool, error) {
	var p Pool
	var unit, monthly int64
	var policy []byte
	err := row.Scan(&p.ID, &p.Name, &p.ProviderID, &p.Connection, &p.Currency, &p.Type, &p.Location, &p.Image, &p.MinSize, &p.MaxSize, &p.Mode, &p.Metric, &p.OutAbove, &p.InBelow,
		&p.SustainMinutes, &p.CooldownOutMinutes, &p.CooldownInMinutes, &p.MaxStep, &p.ScaleIn, &p.DrainMinutes, &p.State, &p.StopReason, &p.StoppedAt, &p.Errors, &p.BackoffUntil,
		&p.LastOutAt, &p.LastInAt, &p.EvaluatedAt, &p.Decision, &p.Signal, &p.Target, &unit, &p.Version, &p.CreatedBy, &p.UpdatedBy, &p.UpdatedAt,
		&p.Size, &p.Enrolled, &p.Pending, &p.Draining, &monthly,
		&p.Backend, &p.IacEnvironmentID, &p.IacVariable, &p.IacTarget, &p.iacBy,
		&policy, &p.Paused, &p.PausedBy, &p.HoldSize, &p.HoldUntil, &p.HoldBy, &p.QueuedOrders, &p.QueuedMemoryMB, &p.QueuedAt)
	_ = json.Unmarshal(policy, &p.Policy)
	p.Policy.fill()
	p.UnitMonthly, p.AtMax, p.Monthly = formatMicros(unit), formatMicros(unit*int64(p.MaxSize)), formatMicros(monthly)
	return p, err
}

func (m *Module) pools(ctx context.Context) ([]Pool, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+poolColumns+` FROM cloud_pools l JOIN cloud_providers p ON p.id=l.provider_id WHERE l.archived_at IS NULL ORDER BY lower(l.name)`, liveStates)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Pool{}
	for rows.Next() {
		p, err := scanPool(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		m.fillIac(ctx, &out[i])
		out[i].Least, _, _ = m.least(ctx, out[i], m.now())
	}
	return out, nil
}

func (m *Module) pool(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id string) (Pool, error) {
	p, err := scanPool(q.QueryRow(ctx, `SELECT `+poolColumns+` FROM cloud_pools l JOIN cloud_providers p ON p.id=l.provider_id WHERE l.id::text=$2 AND l.archived_at IS NULL`, liveStates, id))
	if err == nil {
		m.fillIac(ctx, &p)
		p.Least, _, _ = m.least(ctx, p, m.now())
	}
	return p, err
}

// PoolInput adds or changes a pool.
type PoolInput struct {
	Name               string `json:"name"`
	Connection         string `json:"connection"`
	Type               string `json:"type"`
	Location           string `json:"location"`
	Image              string `json:"image"`
	MinSize            int    `json:"minSize"`
	MaxSize            int    `json:"maxSize"`
	Mode               string `json:"mode"`
	Metric             string `json:"metric"`
	OutAbove           int    `json:"outAbove"`
	InBelow            int    `json:"inBelow"`
	SustainMinutes     int    `json:"sustainMinutes"`
	CooldownOutMinutes int    `json:"cooldownOutMinutes"`
	CooldownInMinutes  int    `json:"cooldownInMinutes"`
	MaxStep            int    `json:"maxStep"`
	ScaleIn            bool   `json:"scaleIn"`
	DrainMinutes       int    `json:"drainMinutes"`
	Version            int    `json:"version"`
	// Backend is cloud (the default) or iac, with the IaC environment and
	// the Terraform variable that holds the server count.
	Backend          string `json:"backend"`
	IacEnvironmentID string `json:"iacEnvironmentId"`
	IacVariable      string `json:"iacVariable"`
	// Policy is left as it is when a client does not send it.
	Policy *PoolPolicy `json:"policy"`
}

// check validates a pool's own fields; the rails are checked by budget.
func (in *PoolInput) check() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Mode == "" {
		in.Mode = "off"
	}
	if in.Metric == "" {
		in.Metric = "cpu"
	}
	if in.Backend == "" {
		in.Backend = "cloud"
	}
	in.IacVariable = strings.TrimSpace(in.IacVariable)
	switch {
	case in.Backend != "cloud" && in.Backend != "iac":
		return errors.New("The pool scales through Cloud or through IaC")
	case in.Backend == "cloud":
		in.IacEnvironmentID, in.IacVariable = "", ""
	case in.IacEnvironmentID == "" || in.IacVariable == "":
		return errors.New("Choose the IaC environment and the variable that holds the number of servers")
	}
	switch {
	case !poolName.MatchString(in.Name):
		return errors.New("The name is 1 to 32 lower-case letters, digits and hyphens; the pool's servers are named after it")
	case in.Type == "" || in.Location == "" || in.Image == "" || len(in.Type) > 100 || len(in.Location) > 100 || len(in.Image) > 200:
		return errors.New("Choose a size, a location and an image from the connection's catalog")
	case in.MaxSize < 1 || in.MaxSize > 100 || in.MinSize < 0 || in.MinSize > in.MaxSize:
		return errors.New("The pool has 0 to 100 servers at least, and 1 to 100 at most, no fewer than its least")
	case modeRank(in.Mode) == 0 && in.Mode != "off":
		return errors.New("The mode is Off, Simulate, Notify, Propose or Act")
	case in.Metric != "cpu" && in.Metric != "memory" && in.Metric != "capacity":
		return errors.New("Scale on CPU, memory or the room for guests")
	case in.Metric == "capacity" && in.Backend == "iac":
		return errors.New("An IaC pool scales on CPU or memory")
	case in.OutAbove < 1 || in.OutAbove > 100 || in.InBelow < 0 || in.InBelow > 99:
		return errors.New("The thresholds are percentages")
	case in.OutAbove-in.InBelow < 20:
		// Hysteresis: a pool between the two thresholds does nothing, so a
		// change that moves the average a little cannot undo itself.
		return errors.New("Keep the scale-out threshold at least 20 points above the scale-in threshold")
	case in.SustainMinutes < 5 || in.SustainMinutes > 60:
		return errors.New("A signal must last 5 to 60 minutes")
	case in.CooldownOutMinutes < 5 || in.CooldownOutMinutes > 1440 || in.CooldownInMinutes < 15 || in.CooldownInMinutes > 1440:
		return errors.New("Wait 5 minutes to a day between scale-outs, and 15 minutes to a day before a scale-in")
	case in.MaxStep < 1 || in.MaxStep > 5:
		return errors.New("Add 1 to 5 servers at a time")
	case in.DrainMinutes < 5 || in.DrainMinutes > 1440:
		return errors.New("Drain a server for 5 minutes to a day before it is destroyed")
	}
	return nil
}

// PoolBudget is what a pool at its maximum would cost and whether the
// connection's rails allow it, together with the connection's other pools
// and the servers WeManageIt created outside pools.
type PoolBudget struct {
	Currency    string `json:"currency"`
	UnitMonthly string `json:"unitMonthly"`
	AtMax       string `json:"atMax"`
	// Others is what the connection's other pools (at their maximum) and
	// the servers outside pools already take of the rails.
	OthersServers int    `json:"othersServers"`
	OthersMonthly string `json:"othersMonthly"`
	MaxServers    int    `json:"maxServers"`
	MaxMonthly    string `json:"maxMonthly"`
	// Problem says why the rails refuse it; empty when they allow it.
	Problem string `json:"problem"`
}

// budget checks a pool at its maximum against its connection's rails. q is
// a transaction holding the connection's lock when saving.
func (m *Module) budget(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, c Connection, in PoolInput, poolID string) (PoolBudget, int64) {
	b := PoolBudget{Currency: c.Currency, MaxServers: c.MaxServers, MaxMonthly: c.MaxMonthly}
	price, vcpus, memoryMB, known := m.priceOf(ctx, q, c.ID, in.Type, in.Location)
	if !known {
		b.Problem = "The price of " + in.Type + " at " + in.Location + " is not known; read the catalog again"
		return b, 0
	}
	var readAt time.Time
	if err := q.QueryRow(ctx, `SELECT read_at FROM cloud_catalog_cache WHERE provider_id::text=$1 AND kind='type' AND item=$2`, c.ID, in.Type).Scan(&readAt); err != nil || m.now().Sub(readAt) > catalogMaxAge {
		b.Problem = "The catalog's prices were last read more than a day ago; read the catalog again"
		return b, price
	}
	b.UnitMonthly, b.AtMax = formatMicros(price), formatMicros(price*int64(in.MaxSize))
	if vcpus > c.MaxVCPUs || memoryMB > c.MaxMemoryGB*1024 {
		b.Problem = fmt.Sprintf("%s is larger than the connection allows (%d vCPU, %d GB)", in.Type, c.MaxVCPUs, c.MaxMemoryGB)
		return b, price
	}
	// Every other pool on the connection is counted at its maximum (or at
	// its size, when it has more servers than that), and every server
	// WeManageIt created outside a pool as it is.
	var poolsN, outsideN int
	var poolsM, outsideM int64
	if err := q.QueryRow(ctx, `SELECT COALESCE(sum(GREATEST(l.max_size,(SELECT count(*) FROM cloud_servers s WHERE s.pool_id=l.id AND s.state = ANY($3)))),0),
 COALESCE(sum(GREATEST(l.max_size*l.unit_monthly,(SELECT COALESCE(sum(s.monthly),0) FROM cloud_servers s WHERE s.pool_id=l.id AND s.state = ANY($3)))),0)
 FROM cloud_pools l WHERE l.provider_id::text=$1 AND l.archived_at IS NULL AND l.id::text<>$2`, c.ID, poolID, liveStates).Scan(&poolsN, &poolsM); err != nil {
		b.Problem = "Could not read the connection's other pools"
		return b, price
	}
	if err := q.QueryRow(ctx, `SELECT count(*),COALESCE(sum(monthly),0) FROM cloud_servers WHERE provider_id::text=$1 AND origin='created' AND state = ANY($2)
 AND (pool_id IS NULL OR pool_id NOT IN (SELECT id FROM cloud_pools WHERE archived_at IS NULL))`, c.ID, liveStates).Scan(&outsideN, &outsideM); err != nil {
		b.Problem = "Could not read the connection's servers"
		return b, price
	}
	// This pool's own servers beyond its maximum still count.
	var ownN int
	var ownM int64
	_ = q.QueryRow(ctx, `SELECT count(*),COALESCE(sum(monthly),0) FROM cloud_servers WHERE pool_id::text=$1 AND state = ANY($2)`, poolID, liveStates).Scan(&ownN, &ownM)
	n, total := max(in.MaxSize, ownN), max(price*int64(in.MaxSize), ownM)
	b.OthersServers, b.OthersMonthly = poolsN+outsideN, formatMicros(poolsM+outsideM)
	limit, _ := parseMicros(c.MaxMonthly)
	switch {
	case b.OthersServers+n > c.MaxServers:
		b.Problem = fmt.Sprintf("At its maximum the pool would bring the connection to %d servers, above its rail of %d", b.OthersServers+n, c.MaxServers)
	case poolsM+outsideM+total > limit:
		b.Problem = fmt.Sprintf("At its maximum the pool would bring the connection's estimated monthly cost to %s %s, above its rail of %s", formatMicros(poolsM+outsideM+total), c.Currency, c.MaxMonthly)
	}
	return b, price
}

func (m *Module) listPools(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.viewerOf(w, r); !ok {
		return
	}
	list, err := m.pools(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the pools")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) getPool(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.viewerOf(w, r); !ok {
		return
	}
	p, err := m.pool(r.Context(), m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "There is no such pool")
		return
	}
	platform.JSON(w, 200, p)
}

// estimatePool shows what a pool would cost at its maximum, before it is
// saved.
func (m *Module) estimatePool(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var in PoolInput
	if !platform.Decode(w, r, &in) {
		return
	}
	// pool names the pool being changed, whose own reservation is not
	// counted twice.
	poolID := r.URL.Query().Get("pool")
	if poolID != "" {
		p, err := m.pool(r.Context(), m.DB, poolID)
		if err != nil {
			platform.Error(w, 404, "There is no such pool")
			return
		}
		in.Connection = p.ProviderID
	}
	c, err := m.connection(r.Context(), in.Connection)
	if err != nil {
		platform.Error(w, 404, "There is no such provider connection")
		return
	}
	if in.MaxSize < 1 || in.MaxSize > 100 {
		platform.Error(w, 400, "The pool has 1 to 100 servers at most")
		return
	}
	b, _ := m.budget(r.Context(), m.DB, c, in, poolID)
	platform.JSON(w, 200, b)
}

func (m *Module) addPool(w http.ResponseWriter, r *http.Request) {
	m.savePool(w, r, "")
}

func (m *Module) changePool(w http.ResponseWriter, r *http.Request) {
	m.savePool(w, r, r.PathValue("id"))
}

// savePool adds (id empty) or changes a pool. Only administrators do;
// anything that lets the pool spend more or act on its own (a higher mode,
// scale-in on, a larger maximum or minimum) asks for a recent sign-in.
func (m *Module) savePool(w http.ResponseWriter, r *http.Request, id string) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var in PoolInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	var before *Pool
	if id != "" {
		p, err := m.pool(ctx, m.DB, id)
		if err != nil {
			platform.Error(w, 404, "There is no such pool")
			return
		}
		if p.Version != in.Version {
			platform.Error(w, 409, "The pool changed since you opened it; reload and try again")
			return
		}
		// A pool stays on its connection: its servers' records are there.
		in.Connection = p.ProviderID
		if p.Backend != in.Backend {
			platform.Error(w, 409, "A pool keeps how it scales; add another pool to scale the other way")
			return
		}
		before = &p
	}
	c, err := m.connection(ctx, in.Connection)
	if err != nil {
		platform.Error(w, 404, "There is no such provider connection")
		return
	}
	info, _ := providerInfo(c.Provider)
	policy := PoolPolicy{}
	if before != nil {
		policy = before.Policy
	}
	if in.Policy != nil {
		by := policy.FlowBy
		was := policy.FlowID
		policy = *in.Policy
		// Its runs act as who chose it, whatever the request says.
		if policy.FlowBy = by; policy.FlowID != was {
			policy.FlowBy = u.ID
		}
	}
	if err := policy.check(in.Metric, slicesContains(info.Abilities, "snapshot")); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.Backend == "iac" && !policyEmpty(policy) {
		platform.Error(w, 400, "An IaC pool's servers are described in its environment; it takes no policy beside its thresholds")
		return
	}
	if err := m.fields(ctx, c, in.Location, policy.FlowBy, policy.Extras, map[string]string{}); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	in.Policy = &policy
	for kind, item := range map[string]string{"location": in.Location, "image": in.Image} {
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cloud_catalog_cache WHERE provider_id::text=$1 AND kind=$2 AND item=$3)`, c.ID, kind, item).Scan(&ok)
		if !ok {
			platform.Error(w, 400, "Choose a "+kind+" from the connection's catalog")
			return
		}
	}
	// An IaC pool changes nothing through the connection: IaC's applies do,
	// with IaC's Approvals. It is checked as the person saving it, whom its
	// plans act as.
	iacTarget := ""
	if in.Backend == "iac" {
		if m.Iac.Target == nil {
			platform.Error(w, 400, "IaC is not available in this edition")
			return
		}
		if iacTarget, err = m.Iac.Target(ctx, u.ID, in.IacEnvironmentID, in.IacVariable); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	if in.Backend == "cloud" && modeRank(in.Mode) >= modeRank("propose") && !c.Actions {
		platform.Error(w, 409, "The connection does not allow changes; an administrator turns them on before a pool may propose or act")
		return
	}
	if in.ScaleIn && !c.Destroy {
		platform.Error(w, 409, "The connection does not allow destroying servers, so the pool cannot scale in")
		return
	}
	// Turning scale-in on lets the pool destroy servers: only an
	// administrator who also holds the separated Destroy right may.
	if in.ScaleIn && (before == nil || !before.ScaleIn) && !m.may(ctx, u, DestroyRight) {
		platform.Error(w, 403, "Turning scale-in on needs the Destroy Cloud Servers right")
		return
	}
	if poolLoosens(before, in) && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the pool")
		return
	}
	defer tx.Rollback(ctx)
	if err = m.lockProvider(ctx, tx, c.ID); err != nil {
		platform.Error(w, 500, "Could not save the pool")
		return
	}
	b, price := m.budget(ctx, tx, c, in, id)
	if b.Problem != "" {
		platform.Error(w, 409, b.Problem)
		return
	}
	now := m.now().UTC()
	action := "cloud.pool.change"
	if id == "" {
		id, action = platform.ID(), "cloud.pool.add"
		_, err = tx.Exec(ctx, `INSERT INTO cloud_pools(id,name,provider_id,type,location,image,unit_monthly,min_size,max_size,mode,metric,out_above,in_below,sustain_minutes,
 cooldown_out_minutes,cooldown_in_minutes,max_step,scale_in,drain_minutes,created_by,updated_by,updated_at,backend,iac_environment_id,iac_variable,iac_target,iac_by_id,policy)
 VALUES($1::uuid,$2,$3::uuid,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$20,$21,$22,$23,$24,$25,$26,$27)`,
			id, in.Name, c.ID, in.Type, in.Location, in.Image, price, in.MinSize, in.MaxSize, in.Mode, in.Metric, in.OutAbove, in.InBelow, in.SustainMinutes,
			in.CooldownOutMinutes, in.CooldownInMinutes, in.MaxStep, in.ScaleIn, in.DrainMinutes, u.Username, now, in.Backend, in.IacEnvironmentID, in.IacVariable, iacTarget, iacBy(in, u.ID), policyJSON(policy))
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = tx.Exec(ctx, `UPDATE cloud_pools SET name=$2,type=$3,location=$4,image=$5,unit_monthly=$6,min_size=$7,max_size=$8,mode=$9,metric=$10,out_above=$11,in_below=$12,
 sustain_minutes=$13,cooldown_out_minutes=$14,cooldown_in_minutes=$15,max_step=$16,scale_in=$17,drain_minutes=$18,updated_by=$19,updated_at=$20,version=version+1,
 iac_environment_id=$22,iac_variable=$23,iac_target=$24,iac_by_id=$25,policy=$26
 WHERE id::text=$1 AND version=$21 AND archived_at IS NULL`,
			id, in.Name, in.Type, in.Location, in.Image, price, in.MinSize, in.MaxSize, in.Mode, in.Metric, in.OutAbove, in.InBelow,
			in.SustainMinutes, in.CooldownOutMinutes, in.CooldownInMinutes, in.MaxStep, in.ScaleIn, in.DrainMinutes, u.Username, now, in.Version,
			in.IacEnvironmentID, in.IacVariable, iacTarget, iacBy(in, u.ID), policyJSON(policy))
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The pool changed since you opened it; reload and try again")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "cloud_pools_name") {
			platform.Error(w, 409, "Another pool has this name")
			return
		}
		platform.Error(w, 500, "Could not save the pool")
		return
	}
	if !in.ScaleIn || modeRank(in.Mode) < modeRank("propose") {
		// Turning scale-in off, or the pool to Off or Simulate, ends any
		// drain at once: nothing is destroyed, and a drain nobody watched
		// while the pool was off never resumes where it stopped.
		_, _ = tx.Exec(ctx, `UPDATE cloud_servers SET drain_at=NULL,drain_empty_at=NULL WHERE pool_id::text=$1 AND drain_at IS NOT NULL`, id)
	}
	reason := "Changed by " + u.Username
	if before == nil {
		reason = "Added by " + u.Username
	}
	if _, err = tx.Exec(ctx, `INSERT INTO cloud_scale_events(pool_id,at,mode,action,reason,actor) VALUES($1::uuid,$2,$3,'change',$4,$5)`, id, now, in.Mode, reason, u.Username); err != nil {
		platform.Error(w, 500, "Could not save the pool")
		return
	}
	var old any
	if before != nil {
		old = auditPool(*before)
	}
	after := auditPoolInput(in, c.Name)
	after["atMax"] = b.AtMax + " " + c.Currency
	if err = platform.AuditTx(ctx, tx, r, action, id, "success", old, after); err != nil {
		platform.Error(w, 500, "Could not save the pool")
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the pool")
		return
	}
	p, _ := m.pool(ctx, m.DB, id)
	code := 200
	if before == nil {
		code = 201
	}
	platform.JSON(w, code, p)
}

// poolLoosens says whether a change lets the pool spend more, act sooner
// or more often, or act on its own: a new pool that proposes, acts or
// scales in; a higher mode from Propose up; scale-in turned on; more
// servers at most or at least, or more at once; another size, location or
// image (new servers unlike the old) or metric; a lower scale-out or
// higher scale-in threshold; a shorter signal, cooldown or drain. Each
// needs a recent sign-in.
func poolLoosens(before *Pool, in PoolInput) bool {
	if before == nil {
		return modeRank(in.Mode) >= modeRank("propose") || in.ScaleIn
	}
	b := before
	return modeRank(in.Mode) > modeRank(b.Mode) && modeRank(in.Mode) >= modeRank("propose") ||
		(in.ScaleIn && !b.ScaleIn) || in.MaxSize > b.MaxSize || in.MinSize > b.MinSize || in.MaxStep > b.MaxStep ||
		in.Type != b.Type || in.Location != b.Location || in.Image != b.Image || in.Metric != b.Metric ||
		in.OutAbove < b.OutAbove || in.InBelow > b.InBelow || in.SustainMinutes < b.SustainMinutes ||
		in.CooldownOutMinutes < b.CooldownOutMinutes || in.CooldownInMinutes < b.CooldownInMinutes || in.DrainMinutes < b.DrainMinutes ||
		// A policy says what is spent, when, and what runs on new servers.
		in.Policy != nil && string(policyJSON(*in.Policy)) != string(policyJSON(b.Policy)) ||
		in.IacEnvironmentID != b.IacEnvironmentID || in.IacVariable != b.IacVariable
}

func auditPool(p Pool) map[string]any {
	return map[string]any{"name": p.Name, "connection": p.Connection, "type": p.Type, "location": p.Location, "image": p.Image, "minSize": p.MinSize, "maxSize": p.MaxSize,
		"mode": p.Mode, "metric": p.Metric, "outAbove": p.OutAbove, "inBelow": p.InBelow, "sustainMinutes": p.SustainMinutes, "cooldownOutMinutes": p.CooldownOutMinutes,
		"cooldownInMinutes": p.CooldownInMinutes, "maxStep": p.MaxStep, "scaleIn": p.ScaleIn, "drainMinutes": p.DrainMinutes, "policy": p.Policy}
}

func auditPoolInput(in PoolInput, connection string) map[string]any {
	return map[string]any{"name": in.Name, "connection": connection, "type": in.Type, "location": in.Location, "image": in.Image, "minSize": in.MinSize, "maxSize": in.MaxSize,
		"mode": in.Mode, "metric": in.Metric, "outAbove": in.OutAbove, "inBelow": in.InBelow, "sustainMinutes": in.SustainMinutes, "cooldownOutMinutes": in.CooldownOutMinutes,
		"cooldownInMinutes": in.CooldownInMinutes, "maxStep": in.MaxStep, "scaleIn": in.ScaleIn, "drainMinutes": in.DrainMinutes,
		"backend": in.Backend, "iacEnvironmentId": in.IacEnvironmentID, "iacVariable": in.IacVariable, "policy": in.Policy}
}

// archivePool retires a pool. While it still has servers, archiving is
// refused, so they are never left without the record that names their pool.
func (m *Module) archivePool(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	p, err := m.pool(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "There is no such pool")
		return
	}
	if p.Size > 0 {
		platform.Error(w, 409, "The pool still has servers; destroy them, or wait until they are gone, first")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not archive the pool")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE cloud_pools SET archived_at=$2,mode='off',scale_in=false WHERE id::text=$1 AND archived_at IS NULL
 AND NOT EXISTS(SELECT 1 FROM cloud_servers s WHERE s.pool_id=cloud_pools.id AND s.state = ANY($3))`, p.ID, m.now().UTC(), liveStates)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The pool still has servers; destroy them, or wait until they are gone, first")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "cloud.pool.archive", p.ID, "success", map[string]string{"name": p.Name}, nil); err != nil {
		platform.Error(w, 500, "Could not archive the pool")
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not archive the pool")
		return
	}
	w.WriteHeader(204)
}

// ScaleEvent is one decision of a pool's autoscaler, or a change to the
// pool.
type ScaleEvent struct {
	ID         int64     `json:"id"`
	At         time.Time `json:"at"`
	Mode       string    `json:"mode"`
	Action     string    `json:"action"`
	Count      int       `json:"count"`
	Size       int       `json:"size"`
	Target     int       `json:"target"`
	Signal     string    `json:"signal"`
	Reason     string    `json:"reason"`
	Actor      string    `json:"actor"`
	Operations []string  `json:"operations"`
}

func (m *Module) poolEvents(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.viewerOf(w, r); !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id,at,mode,action,count,size,target,signal,reason,actor,operations FROM cloud_scale_events WHERE pool_id::text=$1 ORDER BY at DESC,id DESC LIMIT 200`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not read the pool's decisions")
		return
	}
	defer rows.Close()
	out := []ScaleEvent{}
	for rows.Next() {
		var e ScaleEvent
		if err := rows.Scan(&e.ID, &e.At, &e.Mode, &e.Action, &e.Count, &e.Size, &e.Target, &e.Signal, &e.Reason, &e.Actor, &e.Operations); err != nil {
			platform.Error(w, 500, "Could not read the pool's decisions")
			return
		}
		if e.Operations == nil {
			e.Operations = []string{}
		}
		out = append(out, e)
	}
	platform.JSON(w, 200, out)
}
