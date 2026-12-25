package netquality

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/netmesh"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
)

// Link states.
const (
	Unknown     = "unknown"
	OK          = "ok"
	Degraded    = "degraded"
	Down        = "down"
	Unreachable = "unreachable"
)

var states = []string{OK, Degraded, Down, Unreachable, Unknown}

// limiter bounds an agent's posts on each Core.
type limiter struct {
	mu   sync.Mutex
	seen map[string][]time.Time
}

const (
	postWindow     = 10 * time.Second
	postsPerWindow = 12
)

func (l *limiter) allow(agent string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen == nil || len(l.seen) > 10000 {
		l.seen = map[string][]time.Time{}
	}
	recent := l.seen[agent][:0]
	for _, t := range l.seen[agent] {
		if now.Sub(t) < postWindow {
			recent = append(recent, t)
		}
	}
	if len(recent) >= postsPerWindow {
		l.seen[agent] = recent
		return false
	}
	l.seen[agent] = append(recent, now)
	return true
}

// moment is a round as a link remembers it.
type moment struct {
	Sent     int `json:"s"`
	Received int `json:"r"`
	P50      int `json:"m"`
	P95      int `json:"p"`
	Jitter   int `json:"j"`
}

const (
	// kept is the rounds a link remembers, lossRounds those its loss is
	// judged over: one lost packet of one short round is not 20 percent.
	kept       = 20
	lossRounds = 10
	// judged is how old a round may be to change a link's state; older
	// ones, kept while Core was unreachable, only fill its history.
	judged = 5 * time.Minute
)

// limits are a group's thresholds.
type limits struct {
	rtt, loss, jitter    float64
	breaches, recoveries int
	capture              bool
}

// link is the state a round changes.
type link struct {
	id, state string
	answered  bool
	recent    []moment
	bad, good int
	since     time.Time
	last      *time.Time
	err       string
	pathDue   string
	minutes   map[time.Time]*bucket
}

// lossOf is the loss percent of the latest rounds.
func lossOf(recent []moment) float64 {
	sent, received := 0, 0
	for _, r := range recent[max(0, len(recent)-lossRounds):] {
		sent, received = sent+r.Sent, received+r.Received
	}
	if sent == 0 {
		return 0
	}
	return 100 * float64(sent-received) / float64(sent)
}

// judge takes a round and decides the link's state. States change after
// several rounds in a row, so one bad round is not an outage; only the
// first answer of a new link counts at once.
func (l *link) judge(r moment, lim limits, at time.Time) {
	if r.Received > 0 && len(l.recent) > 0 && l.recent[len(l.recent)-1].Received == 0 && (l.state == Down || l.state == Unreachable) {
		// The outage is over: its lost packets are not this path's loss.
		l.recent = nil
	}
	l.recent = append(l.recent, r)
	l.recent = l.recent[max(0, len(l.recent)-kept):]
	fine := r.Received > 0 && lossOf(l.recent) < lim.loss && (lim.rtt == 0 || float64(r.P95)/1000 <= lim.rtt) && (lim.jitter == 0 || float64(r.Jitter)/1000 <= lim.jitter)
	first := !l.answered && r.Received > 0
	l.answered = l.answered || r.Received > 0
	next := l.state
	if fine {
		l.good, l.bad = l.good+1, 0
		if l.state == Unknown || (first && l.state == Unreachable) || l.good >= lim.recoveries {
			next = OK
		}
	} else {
		l.good, l.bad = 0, l.bad+1
		if l.bad >= lim.breaches {
			silent := len(l.recent) >= lim.breaches
			for _, x := range l.recent[max(0, len(l.recent)-lim.breaches):] {
				silent = silent && x.Received == 0
			}
			switch {
			case silent && !l.answered:
				next = Unreachable
			case silent:
				next = Down
			case l.state != Down || r.Received > 0:
				next = Degraded
			}
		}
	}
	if next == l.state {
		return
	}
	if lim.capture {
		switch {
		case (next == Degraded || next == Down) && l.state != Degraded && l.state != Down:
			l.pathDue = "degraded"
		case next == OK && (l.state == Degraded || l.state == Down):
			l.pathDue = "recovered"
		}
	}
	l.state, l.since = next, at
}

// bucket adds rounds up. Percentiles cannot be added up exactly: a
// bucket's are the averages of its rounds', weighted by answers.
type bucket struct {
	sent, received, min, max int
	avg, p50, p95, jitter    float64
}

func (b *bucket) add(r agentprotocol.NetMeshRound) {
	b.sent += r.Sent
	if r.Received == 0 {
		return
	}
	if b.received == 0 || r.MinUs < b.min {
		b.min = r.MinUs
	}
	b.max = max(b.max, r.MaxUs)
	n, w := float64(b.received), float64(r.Received)
	mean := func(old float64, v int) float64 { return (old*n + float64(v)*w) / (n + w) }
	b.avg, b.p50, b.p95, b.jitter = mean(b.avg, r.AvgUs), mean(b.p50, r.P50Us), mean(b.p95, r.P95Us), mean(b.jitter, r.JitterUs)
	b.received += r.Received
}

// sane says a round's numbers can be true.
func sane(r agentprotocol.NetMeshRound) bool {
	if r.Sent < 1 || r.Sent > agentprotocol.NetMeshMaxCount || r.Received < 0 || r.Received > r.Sent {
		return false
	}
	const most = 60_000_000
	for _, v := range []int{r.MinUs, r.AvgUs, r.P50Us, r.P95Us, r.MaxUs, r.JitterUs} {
		if v < 0 || v > most {
			return false
		}
	}
	return r.Received == 0 || (r.MinUs <= r.P50Us && r.P50Us <= r.P95Us && r.P95Us <= r.MaxUs)
}

// AgentPost takes a network probe agent's rounds. It hears every approved
// agent, so servers can be chosen before they measure anything, but keeps
// only rounds of the links Core gave that agent.
func (m *Module) AgentPost(ctx context.Context, agentID, action string, body []byte) (any, int) {
	if action != "results" {
		return "Unknown network probe operation", 404
	}
	now := m.now()
	if !m.limiter.allow(agentID, now) {
		return "Too many network probe posts; try again shortly", 429
	}
	var in agentprotocol.NetMeshResults
	if err := json.Unmarshal(body, &in); err != nil || len(in.Rounds) > agentprotocol.NetMeshMaxResults || in.Plan < 0 || in.EchoPort < 0 || in.EchoPort > 65535 {
		return "Invalid network probe results", 400
	}
	addresses := []string{}
	for _, s := range in.Addresses[:min(len(in.Addresses), 20)] {
		if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" && netmesh.Refused(a) == "" {
			addresses = append(addresses, a.Unmap().String())
		}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "Could not record the results", 500
	}
	defer tx.Rollback(ctx)
	var version int
	err = tx.QueryRow(ctx, `INSERT INTO netmesh_hosts AS h(environment_id,addresses,echo_port,problem,running_plan,last_results)
 SELECT id,$2,$3,$4,$5,$6 FROM agents WHERE id=$1 AND approved AND NOT revoked
 ON CONFLICT(environment_id) DO UPDATE SET addresses=$2,echo_port=$3,problem=$4,running_plan=$5,last_results=$6 RETURNING plan_version`,
		agentID, addresses, in.EchoPort, clip(in.Problem, 300), in.Plan, now).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return "This server is not approved yet", 403
	}
	if err != nil {
		return "Could not record the results", 500
	}
	var series []model.Series
	if len(in.Rounds) > 0 {
		if series, err = m.store(ctx, tx, agentID, in, now); err != nil {
			return "Could not record the results", 500
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return "Could not record the results", 500
	}
	if m.History != nil && len(series) > 0 {
		_ = m.History(ctx, agentID, ingest.Batch{Series: series})
	}
	return agentprotocol.NetMeshResultsReply{Plan: version}, 200
}

// store keeps an agent's rounds and moves its links' states.
func (m *Module) store(ctx context.Context, tx pgx.Tx, agentID string, in agentprotocol.NetMeshResults, now time.Time) ([]model.Series, error) {
	ids := []string{}
	for _, r := range in.Rounds {
		if uuidText.MatchString(r.Link) {
			ids = append(ids, r.Link)
		}
	}
	rows, err := tx.Query(ctx, `SELECT l.id::text,l.state,l.answered,l.recent,l.bad,l.good,l.since,l.last_at,l.path_due,l.method,COALESCE(l.target::text,''),COALESCE(e.name,l.target_name),
 g.name,g.warn_rtt_ms,g.warn_loss,g.warn_jitter_ms,g.breaches,g.recoveries,g.capture_paths
 FROM netmesh_links l JOIN netmesh_groups g ON g.id=l.group_id LEFT JOIN environments e ON e.id=l.target
 WHERE l.source=$1 AND l.active AND l.problem='' AND l.id=ANY($2::text[]::uuid[]) ORDER BY l.id FOR UPDATE OF l`, agentID, ids)
	if err != nil {
		return nil, err
	}
	type known struct {
		link
		limits limits
		labels map[string]string
	}
	links := map[string]*known{}
	for rows.Next() {
		k := &known{labels: map[string]string{}}
		k.minutes = map[time.Time]*bucket{}
		var recent []byte
		var method, target, name, group string
		if err := rows.Scan(&k.id, &k.state, &k.answered, &recent, &k.bad, &k.good, &k.since, &k.last, &k.pathDue, &method, &target, &name, &group,
			&k.limits.rtt, &k.limits.loss, &k.limits.jitter, &k.limits.breaches, &k.limits.recoveries, &k.limits.capture); err != nil {
			rows.Close()
			return nil, err
		}
		_ = json.Unmarshal(recent, &k.recent)
		k.labels["link_id"], k.labels["group"], k.labels["target"], k.labels["method"] = k.id, group, name, method
		if target != "" {
			k.labels["target_id"] = target
		}
		links[k.id] = k
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// An agent whose clock is off is read by how far.
	var off time.Duration
	if !in.Now.IsZero() {
		if off = now.Sub(in.Now); off.Abs() < 2*time.Second {
			off = 0
		}
	}
	sort.SliceStable(in.Rounds, func(a, b int) bool { return in.Rounds[a].At.Before(in.Rounds[b].At) })
	var series []model.Series
	for _, r := range in.Rounds {
		k := links[r.Link]
		if k == nil {
			continue
		}
		at := r.At.Add(off).UTC()
		if at.After(now) {
			at = now.UTC()
		}
		if at.Before(now.Add(-agentprotocol.NetMeshKeep-time.Minute)) || (k.last != nil && !at.After(*k.last)) {
			continue
		}
		if r.Error != "" {
			k.err = clip(r.Error, 300)
			continue
		}
		if !sane(r) {
			continue
		}
		k.err, k.last = "", &at
		minute := at.Truncate(time.Minute)
		if k.minutes[minute] == nil {
			k.minutes[minute] = &bucket{}
		}
		k.minutes[minute].add(r)
		if now.Sub(at) <= judged {
			k.judge(moment{r.Sent, r.Received, r.P50Us, r.P95Us, r.JitterUs}, k.limits, at)
		}
		series = append(series, roundSeries(k.labels, r, at)...)
	}
	batch := &pgx.Batch{}
	for _, k := range links {
		recent, _ := json.Marshal(append([]moment{}, k.recent...))
		batch.Queue(`UPDATE netmesh_links SET state=$2,answered=$3,recent=$4,bad=$5,good=$6,since=$7,last_at=$8,path_due=$9,error=$10 WHERE id=$1`,
			k.id, k.state, k.answered, recent, k.bad, k.good, k.since, k.last, k.pathDue, k.err)
		if k.pathDue == "degraded" {
			// The way back may be the one that changed.
			batch.Queue(`UPDATE netmesh_links r SET path_due='degraded' FROM netmesh_links l WHERE l.id=$1 AND r.group_id=l.group_id AND r.source=l.target AND r.target=l.source AND r.active AND r.path_due=''`, k.id)
		}
		for at, b := range k.minutes {
			batch.Queue(`INSERT INTO netmesh_minutes AS o(link_id,at,sent,received,min_us,avg_us,p50_us,p95_us,max_us,jitter_us) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
 ON CONFLICT(link_id,at) DO UPDATE SET sent=o.sent+EXCLUDED.sent,received=o.received+EXCLUDED.received,
 min_us=CASE WHEN o.received=0 THEN EXCLUDED.min_us WHEN EXCLUDED.received=0 THEN o.min_us ELSE LEAST(o.min_us,EXCLUDED.min_us) END,max_us=GREATEST(o.max_us,EXCLUDED.max_us),
 avg_us=(o.avg_us::bigint*o.received+EXCLUDED.avg_us::bigint*EXCLUDED.received)/GREATEST(o.received+EXCLUDED.received,1),
 p50_us=(o.p50_us::bigint*o.received+EXCLUDED.p50_us::bigint*EXCLUDED.received)/GREATEST(o.received+EXCLUDED.received,1),
 p95_us=(o.p95_us::bigint*o.received+EXCLUDED.p95_us::bigint*EXCLUDED.received)/GREATEST(o.received+EXCLUDED.received,1),
 jitter_us=(o.jitter_us::bigint*o.received+EXCLUDED.jitter_us::bigint*EXCLUDED.received)/GREATEST(o.received+EXCLUDED.received,1)`,
				k.id, at, b.sent, b.received, b.min, int(b.avg), int(b.p50), int(b.p95), b.max, int(b.jitter))
		}
	}
	return series, tx.SendBatch(ctx, batch).Close()
}

// roundSeries is a round in Observe's metrics.
func roundSeries(labels map[string]string, r agentprotocol.NetMeshRound, at time.Time) []model.Series {
	var out []model.Series
	add := func(name string, v float64) {
		ls := map[string]string{model.MetricName: "wmi_netmesh_" + name}
		for k, x := range labels {
			ls[k] = x
		}
		out = append(out, model.Series{Labels: model.FromMap(ls), Samples: []model.Sample{{T: at.UnixMilli(), V: v}}})
	}
	up := 0.0
	if r.Received > 0 {
		up = 1
	}
	add("up", up)
	add("loss_ratio", float64(r.Sent-r.Received)/float64(r.Sent))
	if r.Received > 0 {
		add("rtt_p50_seconds", float64(r.P50Us)/1e6)
		add("rtt_p95_seconds", float64(r.P95Us)/1e6)
		add("jitter_seconds", float64(r.JitterUs)/1e6)
	}
	return out
}

// markSilent turns links nobody measured lately unknown: a server that
// stopped reporting says nothing about its network.
func (m *Module) markSilent(ctx context.Context) error {
	_, err := m.DB.Exec(ctx, `UPDATE netmesh_links SET state='unknown',since=now(),bad=0,good=0,recent='[]' WHERE active AND state<>'unknown'
 AND (last_at IS NULL OR last_at < $1::timestamptz - make_interval(secs => GREATEST(3*interval_s,90)))`, m.now())
	return err
}

// rollUp keeps hours from minutes and drops what the settings no longer
// keep, every ten minutes.
func (m *Module) rollUp(ctx context.Context) error {
	now := m.now()
	if now.Sub(m.purged) < 10*time.Minute {
		return nil
	}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return err
	}
	// Late rounds are at most an hour old, so the last hours are added up
	// again; after a pause it continues where it stopped.
	if _, err = m.DB.Exec(ctx, `INSERT INTO netmesh_hours(link_id,at,sent,received,min_us,avg_us,p50_us,p95_us,max_us,jitter_us)
 SELECT link_id,date_trunc('hour',at) AS hour,sum(sent),sum(received),COALESCE(min(min_us) FILTER (WHERE received>0),0),
 sum(avg_us::bigint*received)/GREATEST(sum(received),1),sum(p50_us::bigint*received)/GREATEST(sum(received),1),sum(p95_us::bigint*received)/GREATEST(sum(received),1),
 max(max_us),sum(jitter_us::bigint*received)/GREATEST(sum(received),1)
 FROM netmesh_minutes WHERE at >= COALESCE((SELECT max(at) FROM netmesh_hours),'-infinity') - interval '2 hours' GROUP BY 1,2
 ON CONFLICT(link_id,at) DO UPDATE SET sent=EXCLUDED.sent,received=EXCLUDED.received,min_us=EXCLUDED.min_us,avg_us=EXCLUDED.avg_us,p50_us=EXCLUDED.p50_us,p95_us=EXCLUDED.p95_us,
 max_us=EXCLUDED.max_us,jitter_us=EXCLUDED.jitter_us`); err != nil {
		return err
	}
	day := 24 * time.Hour
	raw, hours := now.Add(-time.Duration(s.RawDays)*day).Truncate(time.Hour), now.Add(-time.Duration(s.HourDays)*day)
	for _, x := range []struct {
		sql string
		at  time.Time
	}{{`DELETE FROM netmesh_minutes WHERE at < $1`, raw}, {`DELETE FROM netmesh_hours WHERE at < $1`, hours}, {`DELETE FROM netmesh_paths WHERE at < $1`, hours},
		{`DELETE FROM netmesh_links WHERE NOT active AND left_at < $1`, hours}} {
		if _, err = m.DB.Exec(ctx, x.sql, x.at); err != nil {
			return err
		}
	}
	m.purged = now
	return nil
}
