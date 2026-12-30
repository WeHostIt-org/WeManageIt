package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// What a pool weighs beyond its thresholds: room for guests (game servers
// or anything else a panel places on its nodes), orders that wait,
// scheduled demand, what it may spend and when it may act. Cloud asks no
// panel and no billing system: a Flow reports what they say
// (hostreport.go), and a report counts for reportFresh.

const (
	reportFresh  = 10 * time.Minute
	maxWaitHours = 24 * 14
	maxHoldHours = 24 * 30
	maxWindows   = 50
)

// PoolPolicy is the part of a pool's policy that is not a threshold.
type PoolPolicy struct {
	Extras
	// Headroom is room for this many guests of GuestMemoryMB, always free;
	// MinFreePorts the fewest free allocations over the whole pool.
	Headroom      int `json:"headroom"`
	GuestMemoryMB int `json:"guestMemoryMb"`
	MinFreePorts  int `json:"minFreePorts"`
	// DayCap and MonthCap are the most the pool's servers may cost in a
	// day and a calendar month (UTC), in the connection's currency; empty
	// for none beside the connection's own rails.
	DayCap   string `json:"dayCap"`
	MonthCap string `json:"monthCap"`
	// FromHour to ToHour, on Days (0 is Sunday; none means every day), in
	// Timezone, is when the pool acts on what it measures. Equal hours mean
	// the whole day. Its least servers and scheduled capacity are kept at
	// any hour.
	FromHour int    `json:"fromHour"`
	ToHour   int    `json:"toHour"`
	Days     []int  `json:"days"`
	Timezone string `json:"timezone"`
	// WaitHours lets the pool set aside a server that still has guests, and
	// is how long it waits for the last one to leave. With 0 it only ever
	// chooses servers that are already empty.
	WaitHours int `json:"waitHours"`
	// FinalSnapshot takes a snapshot of each server before it is destroyed.
	FinalSnapshot bool `json:"finalSnapshot"`
	// FlowBy is who chose the Flow; its runs act as them.
	FlowBy string `json:"flowBy"`
}

// empty lists read as [] rather than null.
func (x *PoolPolicy) fill() {
	if x.Days == nil {
		x.Days = []int{}
	}
	if x.SSHKeys == nil {
		x.SSHKeys = []string{}
	}
	if x.Tags == nil {
		x.Tags = map[string]string{}
	}
	if x.Timezone == "" {
		x.Timezone = "UTC"
	}
}

func (x *PoolPolicy) check(metric string, finalAllowed bool) error {
	x.fill()
	if err := x.Extras.clean(); err != nil {
		return err
	}
	for _, c := range []*string{&x.DayCap, &x.MonthCap} {
		if *c = strings.TrimSpace(*c); *c == "" {
			continue
		}
		v, err := parseMicros(*c)
		if err != nil || v <= 0 || v > 1_000_000*1_000_000 {
			return errors.New("A spend cap is an amount such as 20 or 12.50; leave it empty for none")
		}
	}
	if _, err := time.LoadLocation(x.Timezone); err != nil || len(x.Timezone) > 60 || x.Timezone == "Local" {
		return errors.New("Choose a time zone such as Europe/Berlin")
	}
	slices.Sort(x.Days)
	x.Days = slices.Compact(x.Days)
	switch {
	case x.Headroom < 0 || x.Headroom > 1000 || x.MinFreePorts < 0 || x.MinFreePorts > 100000:
		return errors.New("Keep room for up to 1000 guests and 100000 free allocations")
	case x.GuestMemoryMB != 0 && (x.GuestMemoryMB < 128 || x.GuestMemoryMB > 1<<20):
		return errors.New("A guest's memory is 128 MB to 1 TB")
	case (x.Headroom > 0 || metric == "capacity") && x.GuestMemoryMB == 0:
		return errors.New("Say how much memory one guest takes, so the pool can count how many fit")
	case x.FromHour < 0 || x.FromHour > 23 || x.ToHour < 0 || x.ToHour > 23:
		return errors.New("The hours are 0 to 23")
	case len(x.Days) > 0 && (x.Days[0] < 0 || x.Days[len(x.Days)-1] > 6):
		return errors.New("The days are Sunday to Saturday")
	case x.WaitHours < 0 || x.WaitHours > maxWaitHours:
		return errors.New("Wait up to 14 days for a server's guests to leave")
	case x.FinalSnapshot && !finalAllowed:
		return errors.New("This provider has no snapshots in its API")
	}
	return nil
}

// open says whether the policy lets the pool act now.
func (x PoolPolicy) open(now time.Time) bool {
	loc, err := time.LoadLocation(x.Timezone)
	if err != nil {
		loc = time.UTC
	}
	t := now.In(loc)
	day, h := int(t.Weekday()), t.Hour()
	if x.FromHour != x.ToHour {
		if x.FromHour < x.ToHour {
			if h < x.FromHour || h >= x.ToHour {
				return false
			}
		} else if h < x.ToHour {
			// Past midnight: the night belongs to the day it began on.
			day = (day + 6) % 7
		} else if h < x.FromHour {
			return false
		}
	}
	return len(x.Days) == 0 || slices.Contains(x.Days, day)
}

// Window is scheduled capacity: at least Servers while it lasts.
type Window struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	StartsAt time.Time `json:"startsAt"`
	EndsAt   time.Time `json:"endsAt"`
	Servers  int       `json:"servers"`
	// Repeats is none, daily or weekly, at the same local time in Timezone.
	Repeats   string `json:"repeats"`
	Timezone  string `json:"timezone"`
	CreatedBy string `json:"createdBy"`
	Active    bool   `json:"active"`
}

// active says whether a window is under way.
func (x Window) active(now time.Time) bool {
	length := x.EndsAt.Sub(x.StartsAt)
	if now.Before(x.StartsAt) {
		return false
	}
	if x.Repeats == "none" {
		return now.Before(x.EndsAt)
	}
	loc, err := time.LoadLocation(x.Timezone)
	if err != nil {
		loc = time.UTC
	}
	first, today := x.StartsAt.In(loc), now.In(loc)
	step := 1
	if x.Repeats == "weekly" {
		step = 7
	}
	for back := 0; back <= 8; back++ {
		at := time.Date(today.Year(), today.Month(), today.Day()-back, first.Hour(), first.Minute(), 0, 0, loc)
		if step == 7 && at.Weekday() != first.Weekday() {
			continue
		}
		if !at.Before(x.StartsAt.Truncate(time.Minute)) && !now.Before(at) && now.Before(at.Add(length)) {
			return true
		}
	}
	return false
}

func (m *Module) windows(ctx context.Context, pool string) ([]Window, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,starts_at,ends_at,servers,repeats,timezone,created_by FROM cloud_pool_windows WHERE pool_id::text=$1 ORDER BY starts_at,id`, pool)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Window{}
	for rows.Next() {
		var x Window
		if err := rows.Scan(&x.ID, &x.Name, &x.StartsAt, &x.EndsAt, &x.Servers, &x.Repeats, &x.Timezone, &x.CreatedBy); err != nil {
			return nil, err
		}
		x.Active = x.active(m.now())
		out = append(out, x)
	}
	return out, rows.Err()
}

// held says whether a person holds the pool at a size.
func (p Pool) held(now time.Time) bool {
	return p.HoldSize != nil && p.HoldUntil != nil && now.Before(*p.HoldUntil)
}

// least is the fewest servers a pool has now, with why when it is not
// simply its own least.
func (m *Module) least(ctx context.Context, p Pool, now time.Time) (int, string, error) {
	if p.held(now) {
		return *p.HoldSize, fmt.Sprintf("%s holds it at %d servers until %s", p.HoldBy, *p.HoldSize, p.HoldUntil.UTC().Format("2 Jan 15:04 UTC")), nil
	}
	n, why := p.MinSize, ""
	list, err := m.windows(ctx, p.ID)
	if err != nil {
		return 0, "", err
	}
	for _, x := range list {
		if x.Active && x.Servers > n {
			n, why = x.Servers, "the scheduled capacity "+x.Name+fmt.Sprintf(" asks for %d servers", x.Servers)
		}
	}
	return min(n, p.MaxSize), why, nil
}

// room is what a pool's guests leave free.
type room struct {
	// counts says the pool weighs its room at all; ok that every server has
	// a fresh report, and why not otherwise.
	counts, ok bool
	why        string
	// free is how many guests fit, need how many must.
	free, need int
	ports      int
	text       string
	per        int
	by         map[string]int
	portsBy    map[string]int
}

// roomOf reads a pool's room from what its servers' panel reported.
func (m *Module) roomOf(ctx context.Context, p Pool, list []member, now time.Time) room {
	x := p.Policy
	r := room{ok: true, by: map[string]int{}, portsBy: map[string]int{}}
	orders := 0
	if p.QueuedAt != nil && now.Sub(*p.QueuedAt) <= reportFresh {
		orders = p.QueuedOrders
		if x.GuestMemoryMB > 0 {
			orders = max(orders, (p.QueuedMemoryMB+x.GuestMemoryMB-1)/x.GuestMemoryMB)
		}
	}
	r.need = x.Headroom + orders
	r.counts = p.Metric == "capacity" || x.Headroom > 0 || x.MinFreePorts > 0 || orders > 0 && x.GuestMemoryMB > 0
	if !r.counts {
		return r
	}
	_, _, memory, _ := m.priceOf(ctx, m.DB, p.ProviderID, p.Type, p.Location)
	guest := max(x.GuestMemoryMB, 1)
	r.per = max(memory/guest, 1)
	n := 0
	for _, s := range list {
		if s.state != "enrolled" || s.drainAt != nil {
			continue
		}
		n++
		if s.host == nil || now.Sub(s.host.At) > reportFresh {
			r.ok, r.why = false, "Nothing reported how full "+s.name+" is in the last 10 minutes"
			continue
		}
		if s.host.Maintenance {
			continue
		}
		fit := max(s.host.MemoryMB-s.host.UsedMB, 0) / guest
		if x.MinFreePorts > 0 || s.host.FreePorts > 0 {
			// A guest needs an allocation as well.
			fit = min(fit, s.host.FreePorts)
		}
		r.free += fit
		r.ports += s.host.FreePorts
		r.by[s.id], r.portsBy[s.id] = fit, s.host.FreePorts
	}
	r.text = fmt.Sprintf("Room for %d guests on %d Servers, %d needed", r.free, n, r.need)
	if orders > 0 {
		r.text += fmt.Sprintf(" (%d orders wait)", orders)
	}
	if x.MinFreePorts > 0 {
		r.text += fmt.Sprintf(", %d free allocations", r.ports)
	}
	return r
}

// short is how many servers the pool lacks for its guests.
func (r room) short(p Pool) int {
	n := 0
	if r.free < r.need {
		n = (r.need - r.free + r.per - 1) / r.per
	}
	if r.ports < p.Policy.MinFreePorts {
		n = max(n, 1)
	}
	return n
}

// spare says whether the pool still has the room it needs without one of
// its servers, and one guest more, so it does not flap.
func (r room) spare(p Pool, server string) bool {
	return !r.counts || r.ok && r.free-r.by[server] > r.need && r.ports-r.portsBy[server] >= p.Policy.MinFreePorts
}

// overCap says why n more servers would pass the pool's own spend caps, or
// "": what the pool cost since the day or month began, and what its
// servers and the new ones cost until it ends.
func (m *Module) overCap(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, p Pool, more int64, now time.Time) string {
	if p.Policy.DayCap == "" && p.Policy.MonthCap == "" {
		return ""
	}
	now = now.UTC()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	var today, soFar, rate int64
	if err := q.QueryRow(ctx, `SELECT COALESCE(sum(amount) FILTER (WHERE day=$2::date),0)::bigint,COALESCE(sum(amount),0)::bigint,
 (SELECT COALESCE(sum(monthly),0) FROM cloud_servers WHERE pool_id::text=$1 AND state = ANY($4))::bigint FROM cloud_cost_days WHERE pool_id::text=$1 AND day>=$3::date`, p.ID, day, month, liveStates).Scan(&today, &soFar, &rate); err != nil {
		return "Could not read what the pool has cost"
	}
	until := func(end time.Time) int64 { return int64(float64(rate+more) / hoursPerMonth * end.Sub(now).Hours()) }
	if most, err := parseMicros(p.Policy.DayCap); err == nil && today+until(day.AddDate(0, 0, 1)) > most {
		return fmt.Sprintf("Today would cost %s %s, above the pool's cap of %s a day", formatMicros(today+until(day.AddDate(0, 0, 1))), p.Currency, p.Policy.DayCap)
	}
	if most, err := parseMicros(p.Policy.MonthCap); err == nil && soFar+until(month.AddDate(0, 1, 0)) > most {
		return fmt.Sprintf("This month would cost %s %s, above the pool's cap of %s", formatMicros(soFar+until(month.AddDate(0, 1, 0))), p.Currency, p.Policy.MonthCap)
	}
	return ""
}

// PauseInput pauses a pool, or lets it go on.
type PauseInput struct {
	Paused bool `json:"paused"`
}

// pausePool is a pool's own pause switch: nothing is decided, and any
// drain ends. Going on asks for a recent sign-in; pausing never waits.
func (m *Module) pausePool(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	var in PauseInput
	if !platform.Decode(w, r, &in) {
		return
	}
	m.overridePool(w, r, func(p Pool, u platform.User) (string, string, string, []any) {
		if p.Paused == in.Paused {
			return "", "The pool is already " + map[bool]string{true: "paused", false: "running"}[in.Paused], "", nil
		}
		if !in.Paused && m.StepUp != nil && !m.StepUp(w, r) {
			return "", "", "", nil
		}
		reason := "Paused by " + u.Username
		if !in.Paused {
			reason = "Let go on by " + u.Username
		}
		return `paused=$2,paused_by=$3`, "", reason, []any{in.Paused, map[bool]string{true: u.Username, false: ""}[in.Paused]}
	}, in.Paused)
}

// HoldInput holds a pool at a size for some hours; Hours 0 ends the hold.
type HoldInput struct {
	Servers int `json:"servers"`
	Hours   int `json:"hours"`
}

// holdPool is the manual override: until it ends, the pool goes to this
// size and stays there whatever it measures, inside its own maximum, the
// rails and every other check.
func (m *Module) holdPool(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	var in HoldInput
	if !platform.Decode(w, r, &in) {
		return
	}
	m.overridePool(w, r, func(p Pool, u platform.User) (string, string, string, []any) {
		if in.Hours == 0 {
			return `hold_size=NULL,hold_until=NULL,hold_by=$2`, "", "Hold ended by " + u.Username, []any{""}
		}
		if in.Hours < 0 || in.Hours > maxHoldHours || in.Servers < 0 || in.Servers > p.MaxSize {
			return "", fmt.Sprintf("Hold the pool at 0 to %d servers for 1 hour to 30 days", p.MaxSize), "", nil
		}
		if p.Backend == "iac" {
			return "", "An IaC pool is sized by its environment; change the variable there", "", nil
		}
		if m.StepUp != nil && !m.StepUp(w, r) {
			return "", "", "", nil
		}
		return `hold_size=$2,hold_until=$3,hold_by=$4`, "", fmt.Sprintf("Held at %d servers for %d hours by %s", in.Servers, in.Hours, u.Username),
			[]any{in.Servers, m.now().UTC().Add(time.Duration(in.Hours) * time.Hour), u.Username}
	}, false)
}

// overridePool applies a pause or a hold with its decision and its audit
// entry. change answers the columns to set, or why not; both empty when it
// already answered the request.
func (m *Module) overridePool(w http.ResponseWriter, r *http.Request, change func(Pool, platform.User) (set, problem, reason string, args []any), undrain bool) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	p, err := m.pool(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "There is no such pool")
		return
	}
	set, problem, reason, args := change(p, u)
	if problem != "" {
		platform.Error(w, 409, problem)
		return
	}
	if set == "" {
		return
	}
	const failed = "Could not change the pool"
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, failed)
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE cloud_pools SET `+set+`,evaluated_at=NULL,version=version+1 WHERE id::text=$1`, append([]any{p.ID}, args...)...); err != nil {
		platform.Error(w, 500, failed)
		return
	}
	if undrain {
		_, _ = tx.Exec(ctx, `UPDATE cloud_servers SET drain_at=NULL,drain_empty_at=NULL WHERE pool_id::text=$1 AND drain_at IS NOT NULL`, p.ID)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO cloud_scale_events(pool_id,at,mode,action,size,target,reason,actor) VALUES($1::uuid,$2,$3,'change',$4,$4,$5,$6)`, p.ID, m.now().UTC(), p.Mode, p.Size, reason, u.Username); err != nil {
		platform.Error(w, 500, failed)
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "cloud.pool.override", p.ID, "success", nil, map[string]string{"name": p.Name, "change": reason}); err != nil {
		platform.Error(w, 500, failed)
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, failed)
		return
	}
	m.syncSoon("")
	out, _ := m.pool(ctx, m.DB, p.ID)
	platform.JSON(w, 200, out)
}

func (m *Module) listWindows(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.viewerOf(w, r); !ok {
		return
	}
	list, err := m.windows(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not read the scheduled capacity")
		return
	}
	platform.JSON(w, 200, list)
}

// WindowInput schedules capacity.
type WindowInput struct {
	Name     string    `json:"name"`
	StartsAt time.Time `json:"startsAt"`
	EndsAt   time.Time `json:"endsAt"`
	Servers  int       `json:"servers"`
	Repeats  string    `json:"repeats"`
	Timezone string    `json:"timezone"`
}

func (in *WindowInput) check(p Pool, now time.Time) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Repeats == "" {
		in.Repeats = "none"
	}
	if in.Timezone == "" {
		in.Timezone = "UTC"
	}
	length := in.EndsAt.Sub(in.StartsAt)
	if _, err := time.LoadLocation(in.Timezone); err != nil || len(in.Timezone) > 60 || in.Timezone == "Local" {
		return errors.New("Choose a time zone such as Europe/Berlin")
	}
	switch {
	case in.Name == "" || len(in.Name) > 80 || !nameRE.MatchString(in.Name):
		return errors.New("Name the event, in up to 80 letters, digits, spaces and simple punctuation")
	case in.Servers < 1 || in.Servers > p.MaxSize:
		return fmt.Errorf("Ask for 1 to %d servers, the pool's most", p.MaxSize)
	case length < 15*time.Minute || length > 31*24*time.Hour:
		return errors.New("Scheduled capacity lasts 15 minutes to 31 days")
	case in.Repeats == "none" && !in.EndsAt.After(now):
		return errors.New("The event is already over")
	case in.Repeats == "daily" && length > 24*time.Hour || in.Repeats == "weekly" && length > 7*24*time.Hour:
		return errors.New("An event that repeats ends before it begins again")
	case !slicesContains([]string{"none", "daily", "weekly"}, in.Repeats):
		return errors.New("Repeat never, every day or every week")
	}
	return nil
}

func (m *Module) addWindow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var in WindowInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	p, err := m.pool(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "There is no such pool")
		return
	}
	if err := in.check(p, m.now()); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if p.Backend == "iac" {
		platform.Error(w, 409, "An IaC pool is sized by its environment; change the variable there")
		return
	}
	var n int
	if m.DB.QueryRow(ctx, `SELECT count(*) FROM cloud_pool_windows WHERE pool_id::text=$1`, p.ID).Scan(&n) != nil || n >= maxWindows {
		platform.Error(w, 409, fmt.Sprintf("A pool has at most %d scheduled events; remove old ones", maxWindows))
		return
	}
	// It may start servers by itself, as a larger minimum does.
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	id := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO cloud_pool_windows(id,pool_id,name,starts_at,ends_at,servers,repeats,timezone,created_by,created_at) VALUES($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10)`,
		id, p.ID, in.Name, in.StartsAt.UTC(), in.EndsAt.UTC(), in.Servers, in.Repeats, in.Timezone, u.Username, m.now().UTC()); err != nil {
		platform.Error(w, 500, "Could not schedule the capacity")
		return
	}
	_ = platform.AuditTx(r.Context(), m.DB, r, "cloud.pool.schedule", p.ID, "success", nil, map[string]any{"pool": p.Name, "name": in.Name, "servers": in.Servers, "startsAt": in.StartsAt, "endsAt": in.EndsAt, "repeats": in.Repeats})
	_ = live.Publish(ctx, m.DB, "/cloud")
	list, _ := m.windows(ctx, p.ID)
	platform.JSON(w, 201, list)
}

func (m *Module) removeWindow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	var name string
	if m.DB.QueryRow(ctx, `DELETE FROM cloud_pool_windows WHERE id::text=$1 AND pool_id::text=$2 RETURNING name`, r.PathValue("window"), id).Scan(&name) != nil {
		platform.Error(w, 404, "There is no such scheduled capacity")
		return
	}
	_ = platform.AuditTx(r.Context(), m.DB, r, "cloud.pool.unschedule", id, "success", nil, map[string]string{"name": name})
	_ = live.Publish(ctx, m.DB, "/cloud")
	w.WriteHeader(204)
}

// policyEmpty says a policy asks for nothing.
func policyEmpty(x PoolPolicy) bool {
	none := PoolPolicy{}
	none.fill()
	return string(policyJSON(x)) == string(policyJSON(none))
}

func policyJSON(x PoolPolicy) []byte { b, _ := json.Marshal(x); return b }
