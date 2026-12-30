package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/metrics"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// The autoscaler (CP4) runs on the active Core only, after each round of
// reads and changes. It evaluates every pool whose mode is not Off at most
// once a minute and records what it decided, including deciding not to act
// and why. Whatever it asks for goes through the same operations, rails,
// caps, kill switch, change calendar and executor as a person's change.
const (
	// evalEvery is how often a pool is evaluated.
	evalEvery = time.Minute
	// sampleFresh is the age of the newest sample of every Server for the
	// signal to count.
	sampleFresh = 3 * time.Minute
	// coverage is the share of the window's minutes that must have a
	// sample from every Server.
	coverage = 0.8
	// maxPoolErrors failed changes in a row stop a pool.
	maxPoolErrors = 3
	// anomalyChanges is the most servers a pool may add or remove in an
	// hour; reaching it stops the pool (the anomaly brake).
	anomalyChanges = 6
	// sendsPerRound bounds the changes every pool together asks for in one
	// round, so a fault cannot queue a flood.
	sendsPerRound = 5
	// createCap is the most creates per connection in an hour, manual and
	// automatic together, counted when they are sent.
	createCap = 10
)

// autoscaler is who the autoscaler's changes are audited and asked as.
var autoscaler = platform.User{ID: "autoscaler", Username: "autoscaler"}

// Sample is one host metrics reading of a Server: CPU and memory use, in
// percent.
type Sample struct {
	At     time.Time
	CPU    float64
	Memory float64
}

// Signal is what a pool's metrics say.
type Signal struct {
	// OK says the metrics can be trusted; when false, Reason says why and
	// nothing changes.
	OK bool
	// Dir is 1 (above the scale-out threshold for the whole window), -1
	// (below the scale-in threshold for the whole window) or 0.
	Dir    int
	Value  float64
	Reason string
	Text   string
}

// readSignal judges a pool's metrics. Missing, stale, out-of-range or
// all-zero samples are not trusted. The window is cut into minutes; a
// minute counts when every Server has a sample in it, and enough minutes
// must count. The pool scales only when every counted minute is past a
// threshold: a spike, or a dip, in a few minutes changes nothing.
func readSignal(p Pool, servers []string, samples map[string][]Sample, now time.Time) Signal {
	label := "CPU"
	if p.Metric == "memory" {
		label = "Memory"
	}
	if len(servers) == 0 {
		return Signal{Reason: "No enrolled Servers to measure"}
	}
	minutes := p.SustainMinutes
	from := now.Add(-time.Duration(minutes) * time.Minute)
	need := int(math.Ceil(coverage * float64(minutes)))
	sums := make([]float64, minutes)
	seen := make([]int, minutes)
	zero := true
	for _, id := range servers {
		var newest time.Time
		per := map[int][]float64{}
		n := 0
		for _, s := range samples[id] {
			if s.At.Before(from) || s.At.After(now) {
				continue
			}
			v := s.CPU
			if p.Metric == "memory" {
				v = s.Memory
			}
			if math.IsNaN(v) || v < 0 || v > 100 {
				return Signal{Reason: "A Server reported a value out of range; the metrics are not trusted"}
			}
			if v != 0 {
				zero = false
			}
			if s.At.After(newest) {
				newest = s.At
			}
			b := int(s.At.Sub(from) / time.Minute)
			if b >= minutes {
				b = minutes - 1
			}
			per[b] = append(per[b], v)
			n++
		}
		if n < need || now.Sub(newest) > sampleFresh {
			return Signal{Reason: "Not enough fresh samples from every Server"}
		}
		for b, vs := range per {
			t := 0.0
			for _, v := range vs {
				t += v
			}
			sums[b] += t / float64(len(vs))
			seen[b]++
		}
	}
	if zero {
		return Signal{Reason: "Every sample is zero; the metrics are not trusted"}
	}
	var counted []float64
	for b := range sums {
		if seen[b] == len(servers) {
			counted = append(counted, sums[b]/float64(len(servers)))
		}
	}
	if len(counted) < need {
		return Signal{Reason: "Not enough fresh samples from every Server"}
	}
	above, below, total := true, true, 0.0
	for _, v := range counted {
		total += v
		above = above && v > float64(p.OutAbove)
		below = below && v < float64(p.InBelow)
	}
	s := Signal{OK: true, Value: total / float64(len(counted))}
	s.Text = fmt.Sprintf("%s %.0f%% over %d minutes from %d Servers", label, s.Value, minutes, len(servers))
	switch {
	case above:
		s.Dir, s.Reason = 1, fmt.Sprintf("Use stayed above %d%%", p.OutAbove)
	case below:
		s.Dir, s.Reason = -1, fmt.Sprintf("Use stayed below %d%%", p.InBelow)
	default:
		s.Reason = "Use is not past a threshold for the whole window"
	}
	return s
}

// member is a pool's server as the autoscaler sees it.
type member struct {
	id, name, state, env, bound, ext string
	origin, ownership                string
	drainAt                          *time.Time
	protected                        bool
	volumes                          int
	createdAt                        time.Time
	// askedAt is when its create was asked for.
	askedAt *time.Time
	// emptyAt is when a draining server was first seen empty.
	emptyAt *time.Time
	// flow says a Flow finishes it; setup where that stands, for event.
	flow         bool
	setup, event string
	host         *HostReport
}

const memberColumns = `id::text,name,state,COALESCE(environment_id::text,''),bound,external_id,drain_at,protected OR provider_protected,volumes,created_at,origin,ownership,
 drain_empty_at,flow_id<>'',setup,setup_event,host_kind,host_memory_mb,host_used_mb,host_free_ports,host_guests,host_players,host_maintenance,host_at,
 (SELECT max(o.created_at) FROM cloud_operations o WHERE o.server_id=s.id AND o.kind='create')`

func scanMembers(rows pgx.Rows) ([]member, error) {
	defer rows.Close()
	var out []member
	for rows.Next() {
		var x member
		var h HostReport
		var at *time.Time
		if err := rows.Scan(&x.id, &x.name, &x.state, &x.env, &x.bound, &x.ext, &x.drainAt, &x.protected, &x.volumes, &x.createdAt, &x.origin, &x.ownership,
			&x.emptyAt, &x.flow, &x.setup, &x.event, &h.Kind, &h.MemoryMB, &h.UsedMB, &h.FreePorts, &h.Guests, &h.Players, &h.Maintenance, &at, &x.askedAt); err != nil {
			return nil, err
		}
		if at != nil {
			h.At = *at
			x.host = &h
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (m *Module) members(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, pool string) ([]member, error) {
	rows, err := q.Query(ctx, `SELECT `+memberColumns+` FROM cloud_servers s WHERE pool_id::text=$1 AND state = ANY($2) ORDER BY created_at DESC,id`, pool, liveStates)
	if err != nil {
		return nil, err
	}
	return scanMembers(rows)
}

// autoscale evaluates every pool that is not Off or stopped.
func (m *Module) autoscale(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM cloud_pools WHERE archived_at IS NULL AND mode<>'off' AND state='ok' ORDER BY created_at,id`)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	sends := sendsPerRound
	for _, id := range ids {
		c, cancel := context.WithTimeout(ctx, time.Minute)
		m.evaluatePool(c, id, &sends)
		cancel()
	}
}

// decision is what one evaluation found; server is the record a drain,
// an end of a drain or a scale-in is for.
type decision struct {
	action string
	server string
	count  int
	reason string
	signal string
	target int
	// empty says the server a drain is for has no guests already.
	empty bool
}

func none(reason, signal string, size int) decision {
	return decision{action: "none", reason: reason, signal: signal, target: size}
}

// evaluatePool decides for one pool and, unless it only simulates, asks
// for what it decided, in the same transaction that records the decision.
func (m *Module) evaluatePool(ctx context.Context, id string, sends *int) {
	p, err := m.pool(ctx, m.DB, id)
	if err != nil || p.Mode == "off" || p.State != "ok" {
		return
	}
	now := m.now().UTC()
	if p.EvaluatedAt != nil && now.Sub(*p.EvaluatedAt) < evalEvery {
		return
	}
	d, stop := m.decide(ctx, p, now)
	if stop != "" {
		m.stopPool(ctx, p, stop, "warning")
		return
	}
	switch {
	case d.action == "none" || dry(p.Mode):
		if d.action != "none" {
			d.reason = "Would " + d.reason
			if p.Mode == "notify" && d.reason != p.Decision && (d.action == "out" || d.action == "drain" || d.action == "in") {
				m.alert(ctx, "cloud-pool-notify:"+p.ID, "info", "Cloud pool "+p.Name+" would change", d.reason+". Its mode is Notify, so nothing was asked for. "+d.signal)
			}
		} else if p.Mode == "notify" && m.Resolve != nil && strings.HasPrefix(p.Decision, "Would ") {
			_ = m.Resolve(ctx, "cloud-pool-notify:"+p.ID, "The pool would no longer change")
		}
		m.record(ctx, p, now, d, nil)
	case p.Backend == "iac":
		m.iacScale(ctx, p, now, d)
	case d.action == "out":
		m.scaleOut(ctx, p, now, d, sends)
	case d.action == "drain" || d.action == "in" || d.action == "undrain":
		m.scaleIn(ctx, p, now, d, sends)
	}
}

// dry says a mode asks for nothing.
func dry(mode string) bool { return mode == "simulate" || mode == "notify" }

// decide works out what a pool should do now. A non-empty stop stops the
// pool instead.
func (m *Module) decide(ctx context.Context, p Pool, now time.Time) (d decision, stop string) {
	st, _, err := m.settings(ctx)
	if err != nil {
		return none("Could not read the Cloud settings", "", p.Size), ""
	}
	if st.Paused {
		return none("The kill switch is on", "", p.Size), ""
	}
	if p.Paused {
		return none("Paused by "+p.PausedBy, "", p.Size), ""
	}
	c, err := m.connection(ctx, p.ProviderID)
	if err != nil {
		return d, "The pool's connection is gone"
	}
	list, err := m.members(ctx, m.DB, p.ID)
	if p.Backend == "iac" {
		list, err = m.iacMembers(ctx, p)
	}
	if err != nil {
		return none("Could not read the pool's servers", "", p.Size), ""
	}
	size := len(list)
	// An administrator's audited resume acknowledges what stopped the pool:
	// a lost or not enrolled server asked for before it (which keeps
	// counting against the rails and the pool's size) and the changes
	// counted by the anomaly brake before it no longer stop it again.
	var resumed *time.Time
	_ = m.DB.QueryRow(ctx, `SELECT max(at) FROM cloud_scale_events WHERE pool_id=$1 AND action='resume'`, p.ID).Scan(&resumed)
	for _, x := range list {
		if resumed != nil && (x.askedAt == nil || !x.askedAt.After(*resumed)) {
			continue
		}
		switch x.state {
		case "lost":
			// Never created again and never destroyed for it.
			return d, "Creating " + x.name + " has an unknown outcome; check the provider account, then resume the pool"
		case "enrol_failed":
			return d, "The agent on " + x.name + " did not enrol; look at the server, then resume the pool"
		}
		if x.event == eventReady && x.setup == "failed" && p.Backend == "cloud" {
			return d, "The Flow that finishes " + x.name + " failed; look at its run, run it again, then resume the pool"
		}
	}
	var open int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM cloud_operations WHERE pool_id=$1 AND state IN ('approval','queued','sending','sent')`, p.ID).Scan(&open)
	if open > 0 {
		return none("Waiting for the pool's last change to finish", "", size), ""
	}
	for _, x := range list {
		if x.state == "requested" || x.state == "creating" || x.state == "booting" {
			return none("Waiting for new servers to enrol", "", size), ""
		}
		if x.event == eventReady && (x.setup == "waiting" || x.setup == "running") && p.Backend == "cloud" {
			return none("Waiting for the Flow that finishes "+x.name, "", size), ""
		}
	}
	if p.BackoffUntil != nil && now.Before(*p.BackoffUntil) {
		return none("Waiting after a failed change, until "+p.BackoffUntil.Format("15:04 UTC"), "", size), ""
	}
	from := now.Add(-time.Hour)
	if resumed != nil && resumed.After(from) {
		from = *resumed
	}
	var changed int
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(sum(count),0) FROM cloud_scale_events WHERE pool_id=$1 AND action IN ('out','in') AND mode NOT IN ('simulate','notify') AND at > $2`, p.ID, from).Scan(&changed)
	if changed >= anomalyChanges {
		return d, fmt.Sprintf("The pool changed by %d servers in the last hour, the most allowed; check what drives it, then resume the pool", changed)
	}
	if p.Backend == "iac" {
		return m.decideIac(ctx, p, c, list, now), ""
	}
	least, why, err := m.least(ctx, p, now)
	if err != nil {
		return none("Could not read the pool's scheduled capacity", "", size), ""
	}
	held := p.held(now)
	if d, ok := m.drainStep(ctx, p, c, list, least, now); ok {
		return d, ""
	}
	if size < least {
		n := min(least-size, p.MaxStep)
		return decision{action: "out", count: n, target: size + n, reason: fmt.Sprintf("add %d: %s", n, firstNonEmpty(why, fmt.Sprintf("the pool has fewer than its least servers (%d)", least)))}, ""
	}
	if held {
		if size > least {
			return m.inStep(ctx, p, c, list, Signal{Text: "Held at " + fmt.Sprint(least) + " servers"}, room{}, least, "", now), ""
		}
		return none("Held: "+why, "", size), ""
	}
	if !p.Policy.open(now) {
		return none("Outside the hours this pool acts in", "", size), ""
	}
	// Room for guests comes first: orders that wait cannot wait for the
	// processors to be busy.
	free := m.roomOf(ctx, p, list, now)
	if free.counts && free.ok {
		if n := free.short(p); n > 0 {
			return m.outStep(ctx, p, size, n, "The pool has too little room for its guests", free.text, now), ""
		}
	}
	if p.Metric == "capacity" {
		if !free.ok {
			return none(free.why, free.text, size), ""
		}
		return m.inStep(ctx, p, c, list, Signal{Text: free.text}, free, least, "it has more room than it needs", now), ""
	}
	var enrolled []string
	for _, x := range list {
		if x.state == "enrolled" && x.env != "" && x.drainAt == nil {
			enrolled = append(enrolled, x.env)
		}
	}
	if m.Samples == nil {
		return none("Host metrics are not available in this edition", "", size), ""
	}
	since := now.Add(-time.Duration(p.SustainMinutes) * time.Minute)
	samples, err := m.Samples(ctx, enrolled, since)
	if err != nil {
		return none("Could not read the host metrics", "", size), ""
	}
	sig := readSignal(p, enrolled, samples, now)
	if !sig.OK || sig.Dir == 0 {
		return none(sig.Reason, sig.Text, size), ""
	}
	if sig.Dir > 0 {
		return m.outStep(ctx, p, size, p.MaxStep, sig.Reason, sig.Text, now), ""
	}
	return m.inStep(ctx, p, c, list, sig, free, least, fmt.Sprintf("use stayed below %d%%", p.InBelow), now), ""
}

// outStep adds up to n servers for a reason, inside the pool's most, its
// cooldown and its own spend caps.
func (m *Module) outStep(ctx context.Context, p Pool, size, n int, reason, text string, now time.Time) decision {
	lower := strings.ToLower(reason[:1]) + reason[1:]
	if size >= p.MaxSize {
		m.alert(ctx, "cloud-pool-max:"+p.ID, "warning", "Cloud pool "+p.Name+" is at its most servers", reason+" ("+text+"), but the pool already has "+fmt.Sprint(p.MaxSize)+" servers.")
		return none("At the most servers: "+lower, text, size)
	}
	if p.LastOutAt != nil && now.Sub(*p.LastOutAt) < time.Duration(p.CooldownOutMinutes)*time.Minute {
		return none("Waiting after the last scale-out", text, size)
	}
	n = min(n, p.MaxStep, p.MaxSize-size)
	return decision{action: "out", count: n, target: size + n, signal: text, reason: fmt.Sprintf("add %d: %s", n, lower)}
}

// record writes a decision that asks for nothing on the pool and, when it
// differs from the last one, in its decisions.
func (m *Module) record(ctx context.Context, p Pool, now time.Time, d decision, ops []string) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	if ok, err := m.claimEvaluation(ctx, tx, p); err != nil || !ok {
		return
	}
	if err := m.writeDecision(ctx, tx, p, now, d, ops); err != nil {
		return
	}
	_ = live.Publish(ctx, tx, "/cloud")
	_ = tx.Commit(ctx)
}

// claimEvaluation locks the pool's row and checks that no other Core
// evaluated it since it was read: during a leader handover two Cores may
// both run a round, and only the first one's decision counts.
func (m *Module) claimEvaluation(ctx context.Context, tx pgx.Tx, p Pool) (bool, error) {
	var at *time.Time
	var mode, state string
	if err := tx.QueryRow(ctx, `SELECT evaluated_at,mode,state FROM cloud_pools WHERE id::text=$1 AND archived_at IS NULL FOR UPDATE`, p.ID).Scan(&at, &mode, &state); err != nil {
		return false, err
	}
	same := (at == nil && p.EvaluatedAt == nil) || (at != nil && p.EvaluatedAt != nil && at.Equal(*p.EvaluatedAt))
	return same && mode == p.Mode && state == "ok", nil
}

func (m *Module) writeDecision(ctx context.Context, tx pgx.Tx, p Pool, now time.Time, d decision, ops []string) error {
	d.reason, d.signal = clip(d.reason, 300), clip(d.signal, 200)
	// The cooldowns run from a scale-out, and from the start of a drain
	// (the scale-in decision).
	set := ``
	if d.action == "out" {
		set = `,last_out_at=$2`
	} else if d.action == "in" || d.action == "drain" {
		set = `,last_in_at=$2`
	}
	if _, err := tx.Exec(ctx, `UPDATE cloud_pools SET evaluated_at=$2,decision=$3,signal=$4,target=$5`+set+` WHERE id::text=$1`, p.ID, now, d.reason, d.signal, d.target); err != nil {
		return err
	}
	// A decision that asks for nothing (not to act, or what a simulation
	// would do) is kept once, until the reason changes.
	if (d.action == "none" || dry(p.Mode)) && d.reason == p.Decision {
		return nil
	}
	if ops == nil {
		ops = []string{}
	}
	_, err := tx.Exec(ctx, `INSERT INTO cloud_scale_events(pool_id,at,mode,action,count,size,target,signal,reason,operations) VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		p.ID, now, p.Mode, d.action, d.count, p.Size, d.target, d.signal, d.reason, ops)
	return err
}

// scaleOut asks for new servers for a pool: under the connection's lock,
// checked against the rails one by one, recorded with the decision in one
// transaction. In Propose each waits in Approvals; in Act it is queued for
// the executor, which checks everything again before it sends anything.
func (m *Module) scaleOut(ctx context.Context, p Pool, now time.Time, d decision, sends *int) {
	c, err := m.connection(ctx, p.ProviderID)
	if err != nil {
		return
	}
	if !c.Actions {
		m.record(ctx, p, now, none("The connection does not allow changes", d.signal, p.Size), nil)
		return
	}
	if *sends <= 0 {
		m.record(ctx, p, now, none("Other pools used this round's changes; next round", d.signal, p.Size), nil)
		return
	}
	label := fmt.Sprintf("Add %d servers to cloud pool %s on %s", d.count, p.Name, c.Name)
	if err := m.gate(ctx, autoscaler, "cloud.server.create", label, nil, true); err != nil {
		m.record(ctx, p, now, none("The change calendar refuses it now: "+clip(err.Error(), 200), d.signal, p.Size), nil)
		return
	}
	st, _, err := m.settings(ctx)
	if err != nil || st.Paused {
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	if err = m.lockProvider(ctx, tx, c.ID); err != nil {
		return
	}
	if ok, err := m.claimEvaluation(ctx, tx, p); err != nil || !ok {
		return
	}
	// Again under the lock: a change asked for since is never doubled.
	var open int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM cloud_operations WHERE pool_id=$1 AND state IN ('approval','queued','sending','sent')`, p.ID).Scan(&open); err != nil || open > 0 {
		return
	}
	n := min(d.count, *sends)
	var ops []string
	unit, _, _, _ := m.priceOf(ctx, tx, c.ID, p.Type, p.Location)
	hold := func(why string) {
		_ = tx.Rollback(ctx)
		m.alert(ctx, "cloud-pool-cap:"+p.ID, "warning", "Cloud pool "+p.Name+" cannot add servers", why)
		m.record(ctx, p, now, none(why, d.signal, p.Size), nil)
	}
	extra := map[string]string{}
	if err := m.fields(ctx, c, p.Location, p.Policy.FlowBy, p.Policy.Extras, extra); err != nil {
		hold("What the pool gives its servers is no longer there: " + err.Error())
		return
	}
	for i := 0; i < n; i++ {
		// Servers asked for in this step are in the pool already.
		if why := m.overCap(ctx, tx, p, unit, now); why != "" {
			if len(ops) == 0 {
				hold(why)
				return
			}
			break
		}
		monthly, vcpus, memoryMB, err := m.checkRails(ctx, tx, c, p.Type, p.Location, "")
		if err != nil {
			var re railError
			if !errors.As(err, &re) {
				return
			}
			if re.price {
				_ = tx.Rollback(ctx)
				m.stopPool(ctx, p, "The price of "+p.Type+" at "+p.Location+" is not known or too old: "+re.msg, "warning")
				return
			}
			if len(ops) == 0 {
				_ = tx.Rollback(ctx)
				m.alert(ctx, "cloud-pool-rails:"+p.ID, "warning", "Cloud pool "+p.Name+" is held by its connection's rails", re.msg)
				m.record(ctx, p, now, none("The connection's rails refuse more: "+re.msg, d.signal, p.Size), nil)
				return
			}
			break
		}
		serverID, opID := platform.ID(), platform.ID()
		name := p.Name + "-" + strings.ReplaceAll(serverID, "-", "")[:6]
		var taken bool
		_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE lower(name)=$1) OR EXISTS(SELECT 1 FROM cloud_servers WHERE lower(name)=$1 AND state = ANY($2))`, name, liveStates).Scan(&taken)
		if taken {
			continue
		}
		// Propose always asks; Act asks too when Settings ask for an
		// approval of every create.
		state := "queued"
		if p.Mode == "propose" || st.ApproveCreate {
			state = "approval"
		}
		fields := map[string]string{"name": name, "type": p.Type, "location": p.Location, "image": p.Image, "pool": p.Name}
		for k, v := range extra {
			fields[k] = v
		}
		req, _ := json.Marshal(fields)
		if _, err = tx.Exec(ctx, `INSERT INTO cloud_servers(id,provider_id,name,origin,ownership,state,status,type,location,image,vcpus,memory_mb,monthly,created_by,pool_id)
 VALUES($1::uuid,$2::uuid,$3,'created','this','requested','unknown',$4,$5,$6,$7,$8,$9,'autoscaler',$10::uuid)`, serverID, c.ID, name, p.Type, p.Location, p.Image, vcpus, memoryMB, monthly, p.ID); err != nil {
			return
		}
		if _, err = tx.Exec(ctx, labelsSQL, labelArgs(serverID, fields)...); err != nil {
			return
		}
		if _, err = tx.Exec(ctx, `INSERT INTO cloud_operations(id,provider_id,server_id,kind,origin,state,request,monthly,requested_by,requested_by_id,created_at,pool_id)
 VALUES($1::uuid,$2::uuid,$3::uuid,'create','autoscale',$4,$5,$6,'autoscaler','autoscaler',$7,$8)`, opID, c.ID, serverID, state, req, monthly, now, p.ID); err != nil {
			return
		}
		if state == "approval" {
			if err := m.openApproval(ctx, tx, st, autoscaler, opID, "Add "+name+" to cloud pool "+p.Name,
				fmt.Sprintf("The autoscaler asks to create %s (%s, %s, %s) on %s for pool %s, about %s %s a month: %s.", name, p.Type, p.Location, p.Image, c.Name, p.Name, formatMicros(monthly), c.Currency, d.reason)); err != nil {
				return
			}
		}
		ops = append(ops, opID)
	}
	if len(ops) == 0 {
		return
	}
	d.count, d.target = len(ops), p.Size+len(ops)
	if p.Mode == "propose" || st.ApproveCreate {
		d.reason = "Asked to " + d.reason + "; waiting in Approvals"
	} else {
		d.reason = "Asked to " + d.reason
	}
	if err = m.writeDecision(ctx, tx, p, now, d, ops); err != nil {
		return
	}
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: autoscaler.Username, ActorID: autoscaler.ID, Action: "cloud.pool.scale_out", Resource: p.ID, Outcome: "success",
		Details: map[string]any{"pool": p.Name, "mode": p.Mode, "count": len(ops), "operations": ops, "reason": d.reason, "signal": d.signal}}); err != nil {
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		return
	}
	*sends -= len(ops)
	m.syncSoon("")
}

// poolMayCreate is checked, for a create the autoscaler asked for, under
// the connection's lock just before it is sent: the pool still exists,
// still proposes or acts and is not stopped, still asks for servers of
// this size, location and image, and is still below its most servers
// without this one. An approval answered long after it was asked cannot
// grow a pool someone has since turned off or shrunk.
func (m *Module) poolMayCreate(ctx context.Context, tx pgx.Tx, o opRow) string {
	var typ, location, image, mode, state string
	var maxSize int
	var paused bool
	var raw []byte
	if err := tx.QueryRow(ctx, `SELECT type,location,image,mode,state,max_size,paused,policy FROM cloud_pools WHERE id::text=$1 AND archived_at IS NULL FOR SHARE`, o.poolID).
		Scan(&typ, &location, &image, &mode, &state, &maxSize, &paused, &raw); err != nil {
		return "The pool is gone"
	}
	p := Pool{ID: o.poolID}
	_ = json.Unmarshal(raw, &p.Policy)
	_ = tx.QueryRow(ctx, `SELECT currency FROM cloud_providers WHERE id::text=$1`, o.provider).Scan(&p.Currency)
	switch {
	case mode != "propose" && mode != "act":
		return "The pool's autoscaling is no longer on"
	case state != "ok":
		return "The pool's autoscaling stopped"
	case typ != o.request["type"] || location != o.request["location"] || image != o.request["image"]:
		return "The pool now asks for another size, location or image"
	case paused:
		return "The pool is paused"
	case p.Policy.FirewallTemplate != o.request["firewallTemplate"] || p.Policy.FlowID != o.request["flowId"]:
		return "The pool now asks for another firewall or Flow"
	}
	// The server itself is already in the pool's cost.
	if why := m.overCap(ctx, tx, p, 0, m.now()); why != "" {
		return why
	}
	var others int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM cloud_servers WHERE pool_id::text=$1 AND id::text<>$2 AND state = ANY($3)`, o.poolID, o.server, liveStates).Scan(&others); err != nil {
		return "Could not read the pool's servers"
	}
	if others >= maxSize {
		return fmt.Sprintf("The pool already has its most servers (%d)", maxSize)
	}
	return ""
}

// stopPool stops a pool's autoscaling until an administrator resumes it,
// ends its drains and raises an alert.
func (m *Module) stopPool(ctx context.Context, p Pool, reason, level string) {
	now := m.now().UTC()
	reason = clip(reason, 300)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE cloud_pools SET state='stopped',stop_reason=$2,stopped_at=$3,decision=$2,evaluated_at=$3 WHERE id::text=$1 AND state='ok'`, p.ID, reason, now)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	_, _ = tx.Exec(ctx, `UPDATE cloud_servers SET drain_at=NULL,drain_empty_at=NULL WHERE pool_id::text=$1 AND drain_at IS NOT NULL`, p.ID)
	if _, err = tx.Exec(ctx, `INSERT INTO cloud_scale_events(pool_id,at,mode,action,size,target,reason) VALUES($1::uuid,$2,$3,'stop',$4,$4,$5)`, p.ID, now, p.Mode, p.Size, reason); err != nil {
		return
	}
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: autoscaler.Username, ActorID: autoscaler.ID, Action: "cloud.pool.stop", Resource: p.ID, Outcome: "failure",
		Details: map[string]any{"pool": p.Name, "reason": reason}}); err != nil {
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		return
	}
	m.alert(ctx, "cloud-pool:"+p.ID, level, "Cloud pool "+p.Name+" stopped autoscaling", reason)
}

// poolOutcome follows a pool's finished change: a success clears its
// errors; a failure counts, backs off and, after maxPoolErrors in a row,
// stops the pool; an unknown outcome stops it at once.
func (m *Module) poolOutcome(ctx context.Context, o opRow, state, message string) {
	if o.poolID == "" {
		return
	}
	p, err := m.pool(ctx, m.DB, o.poolID)
	if err != nil {
		return
	}
	now := m.now().UTC()
	switch state {
	case "done":
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_pools SET errors=0,backoff_until=NULL WHERE id::text=$1`, p.ID)
	case "unknown":
		m.stopPool(ctx, p, "Creating "+o.request["name"]+" has an unknown outcome; check the provider account, then resume the pool", "critical")
	case "failed":
		var errs int
		if m.DB.QueryRow(ctx, `UPDATE cloud_pools SET errors=errors+1 WHERE id::text=$1 RETURNING errors`, p.ID).Scan(&errs) != nil {
			return
		}
		wait := min(5*time.Minute<<min(errs-1, 7), 6*time.Hour)
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_pools SET backoff_until=$2 WHERE id::text=$1`, p.ID, now.Add(wait))
		if errs >= maxPoolErrors {
			m.stopPool(ctx, p, fmt.Sprintf("%d changes in a row failed; the last: %s", errs, clip(message, 200)), "warning")
		}
	}
}

// resumePool lets a stopped pool's autoscaler run again.
func (m *Module) resumePool(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	p, err := m.pool(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "There is no such pool")
		return
	}
	if p.State != "stopped" {
		platform.Error(w, 409, "The pool is not stopped")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	now := m.now().UTC()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not resume the pool")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE cloud_pools SET state='ok',stop_reason='',stopped_at=NULL,errors=0,backoff_until=NULL,decision='',evaluated_at=NULL,version=version+1 WHERE id::text=$1 AND state='stopped'`, p.ID)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The pool is not stopped")
		return
	}
	if _, err = tx.Exec(ctx, `INSERT INTO cloud_scale_events(pool_id,at,mode,action,size,target,reason,actor) VALUES($1::uuid,$2,$3,'resume',$4,$4,$5,$6)`,
		p.ID, now, p.Mode, p.Size, "Resumed by "+u.Username+" after: "+p.StopReason, u.Username); err != nil {
		platform.Error(w, 500, "Could not resume the pool")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "cloud.pool.resume", p.ID, "success", map[string]string{"name": p.Name, "stopReason": p.StopReason}, nil); err != nil {
		platform.Error(w, 500, "Could not resume the pool")
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not resume the pool")
		return
	}
	if m.Resolve != nil {
		_ = m.Resolve(ctx, "cloud-pool:"+p.ID, "Resumed by "+u.Username)
	}
	out, _ := m.pool(ctx, m.DB, p.ID)
	platform.JSON(w, 200, out)
}

// ObserveSamples are the pools' metrics for Observe: wmi_pool_size,
// wmi_pool_target, wmi_pool_max and wmi_pool_cost_per_hour.
func (m *Module) ObserveSamples(ctx context.Context) []metrics.Sample {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	list, err := m.pools(ctx)
	if err != nil {
		return nil
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	var out []metrics.Sample
	for _, p := range list {
		l := []string{"pool", p.Name, "connection", p.Connection, "mode", p.Mode}
		monthly, _ := parseMicros(p.Monthly)
		out = append(out,
			metrics.Sample{Name: "wmi_pool_size", Help: "Servers in a cloud pool that are not certainly gone.", Labels: l, Value: float64(p.Size)},
			metrics.Sample{Name: "wmi_pool_target", Help: "The size the cloud pool's autoscaler last aimed for.", Labels: l, Value: float64(p.Target)},
			metrics.Sample{Name: "wmi_pool_max", Help: "The most servers a cloud pool may have.", Labels: l, Value: float64(p.MaxSize)},
			metrics.Sample{Name: "wmi_pool_cost_per_hour", Help: "Estimated cost per hour of a cloud pool's servers, in the connection's currency (monthly over 730 hours).", Labels: append(l, "currency", p.Currency), Value: float64(monthly) / 1e6 / 730})
	}
	return out
}
