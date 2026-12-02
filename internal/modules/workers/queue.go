package workers

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// schemaQueue (version 2) keeps a sample of every pool's queue and
// concurrency each minute. The key makes a second sample of the same
// minute (from another Core) a no-op.
const schemaQueue = `CREATE TABLE queue_samples(at timestamptz NOT NULL,pool text NOT NULL,pending integer NOT NULL,running integer NOT NULL,
 slots integer NOT NULL,oldest_seconds double precision NOT NULL DEFAULT 0,PRIMARY KEY(at,pool));
INSERT INTO module_migrations VALUES('workers',2);`

// QueueRetention is how long queue samples are kept.
const QueueRetention = 30 * 24 * time.Hour

// Pool is one place executions run: Core itself or a worker group.
type Pool struct {
	Name string `json:"name"`
	// Kind is core or group.
	Kind string   `json:"kind"`
	Tags []string `json:"tags"`
	// Pending executions this pool could start now, and how long the
	// oldest has waited.
	Pending       int     `json:"pending"`
	OldestSeconds float64 `json:"oldestSeconds"`
	// Running and Slots are how many it runs and can run at once: Core's
	// shared slots, or live workers × runs at once per worker.
	Running int  `json:"running"`
	Slots   int  `json:"slots"`
	Workers int  `json:"workers"`
	Lost    int  `json:"lost"`
	Paused  bool `json:"paused,omitempty"`
	// Dedicated groups run one Action only.
	Dedicated string `json:"dedicated,omitempty"`
}

// Queue is the queue and concurrency now.
type Queue struct {
	At time.Time `json:"at"`
	// Waiting is every execution that could start now, wherever it would
	// run, and WaitingSeconds how long the oldest has waited.
	Waiting        int             `json:"waiting"`
	WaitingSeconds float64         `json:"waitingSeconds"`
	Pools          []Pool          `json:"pools"`
	Tags           []jobs.TagQueue `json:"tags"`
	// Unserved are tags with executions waiting that no pool runs: no
	// group has the tag, and Core does not run it.
	Unserved []string `json:"unserved"`
	// Delay summarizes start delays over the last hour, on Core and on
	// workers.
	Delay []jobs.DelayPoint `json:"delay"`
}

// QueueHistory is a range of queue samples and start delays.
type QueueHistory struct {
	Range         string            `json:"range"`
	BucketSeconds int               `json:"bucketSeconds"`
	From          time.Time         `json:"from"`
	To            time.Time         `json:"to"`
	Pools         []PoolHistory     `json:"pools"`
	Delay         []jobs.DelayPoint `json:"delay"`
}

// PoolHistory is one pool's samples, averaged (pending, slots) or at
// their peak (running) per bucket.
type PoolHistory struct {
	Name   string       `json:"name"`
	Points []QueuePoint `json:"points"`
}

// QueuePoint is one bucket of a pool's samples.
type QueuePoint struct {
	At            time.Time `json:"at"`
	Pending       float64   `json:"pending"`
	Running       int       `json:"running"`
	Slots         float64   `json:"slots"`
	OldestSeconds float64   `json:"oldestSeconds"`
}

// queueRanges are the history ranges and their bucket sizes, as in
// Monitoring: about 60–360 points each.
var queueRanges = map[string][2]time.Duration{
	"1h": {time.Hour, time.Minute}, "6h": {6 * time.Hour, 2 * time.Minute}, "24h": {24 * time.Hour, 5 * time.Minute},
	"7d": {7 * 24 * time.Hour, 30 * time.Minute}, "30d": {30 * 24 * time.Hour, 2 * time.Hour},
}

// Pools reads every pool's queue and concurrency now.
func (m *Module) Pools(ctx context.Context) (Queue, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	core, tags, err := m.Jobs.Queue(ctx)
	if err != nil {
		return Queue{}, err
	}
	q := Queue{At: time.Now().UTC(), Tags: tags, Unserved: []string{}, Waiting: core.Waiting, WaitingSeconds: core.WaitingSeconds}
	q.Pools = append(q.Pools, Pool{Name: "core", Kind: "core", Tags: core.Tags, Pending: core.Pending, OldestSeconds: core.OldestSeconds,
		Running: core.Running, Slots: core.Concurrency, Workers: 1, Paused: core.Paused})
	rows, err := m.DB.Query(ctx, `SELECT g.name,g.tags,g.dedicated,g.concurrency,
 count(w.id) FILTER (WHERE w.last_seen>now()-make_interval(secs=>$1)),count(w.id) FILTER (WHERE w.last_seen<=now()-make_interval(secs=>$1)),
 (SELECT count(*) FROM jobs j JOIN workers x ON x.id=j.worker_id WHERE j.state='running' AND j.remote AND x.group_name=g.name),
 (SELECT count(*) FROM jobs j WHERE j.kind='action.run' AND j.state='pending' AND j.tag=ANY(g.tags) AND (g.dedicated='' OR j.resource=g.dedicated)
  AND (j.run_after IS NULL OR j.run_after<=now())),
 COALESCE((SELECT EXTRACT(EPOCH FROM now()-min(GREATEST(j.created_at,COALESCE(j.run_after,j.created_at)))) FROM jobs j WHERE j.kind='action.run' AND j.state='pending'
  AND j.tag=ANY(g.tags) AND (g.dedicated='' OR j.resource=g.dedicated) AND (j.run_after IS NULL OR j.run_after<=now())),0)
 FROM worker_groups g LEFT JOIN workers w ON w.group_name=g.name GROUP BY g.name ORDER BY g.name`, m.live().Seconds())
	if err != nil {
		return q, err
	}
	for rows.Next() {
		p := Pool{Kind: "group"}
		var concurrency int
		if err = rows.Scan(&p.Name, &p.Tags, &p.Dedicated, &concurrency, &p.Workers, &p.Lost, &p.Running, &p.Pending, &p.OldestSeconds); err != nil {
			rows.Close()
			return q, err
		}
		p.Slots = p.Workers * concurrency
		q.Pools = append(q.Pools, p)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return q, err
	}
	served := map[string]bool{}
	for _, p := range q.Pools {
		for _, t := range p.Tags {
			served[t] = true
		}
	}
	for _, t := range tags {
		if !served[t.Tag] {
			q.Unserved = append(q.Unserved, t.Tag)
		}
	}
	q.Delay, err = m.Jobs.StartDelays(ctx, time.Now().Add(-time.Hour), time.Hour)
	return q, err
}

// Sample records every pool's queue for the current minute and forgets
// samples past their retention.
func (m *Module) Sample(ctx context.Context, prune bool) {
	q, err := m.Pools(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "Could not sample the execution queue", "error", err)
		}
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	at := time.Now().UTC().Truncate(time.Minute)
	for _, p := range q.Pools {
		pool := p.Name
		if p.Kind == "group" {
			pool = "group:" + p.Name
		}
		if _, err = m.DB.Exec(ctx, `INSERT INTO queue_samples(at,pool,pending,running,slots,oldest_seconds) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`,
			at, pool, p.Pending, p.Running, p.Slots, p.OldestSeconds); err != nil {
			return
		}
	}
	if prune {
		_, _ = m.DB.Exec(ctx, `DELETE FROM queue_samples WHERE at<$1`, time.Now().Add(-QueueRetention))
	}
}

// RunSamples samples the queue every minute until ctx ends.
func (m *Module) RunSamples(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for n := 0; ; n++ {
		m.Sample(ctx, n%60 == 0)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *Module) queue(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	q, err := m.Pools(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the execution queue")
		return
	}
	platform.JSON(w, 200, q)
}

func (m *Module) queueHistory(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	name := r.URL.Query().Get("range")
	if name == "" {
		name = "24h"
	}
	spec, ok := queueRanges[name]
	if !ok {
		platform.Error(w, 400, "range must be 1h, 6h, 24h, 7d or 30d")
		return
	}
	now := time.Now().UTC()
	from := now.Add(-spec[0]).Truncate(spec[1])
	out := QueueHistory{Range: name, BucketSeconds: int(spec[1].Seconds()), From: from, To: now, Pools: []PoolHistory{}}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	rows, err := m.DB.Query(ctx, `SELECT pool,date_bin(make_interval(secs=>$2),at,$1::timestamptz) b,avg(pending),max(running),avg(slots),max(oldest_seconds)
 FROM queue_samples WHERE at>=$1 GROUP BY pool,b ORDER BY pool,b`, from, spec[1].Seconds())
	if err != nil {
		platform.Error(w, 500, "Could not read the queue history")
		return
	}
	byPool := map[string]int{}
	for rows.Next() {
		var pool string
		var p QueuePoint
		if rows.Scan(&pool, &p.At, &p.Pending, &p.Running, &p.Slots, &p.OldestSeconds) != nil {
			continue
		}
		i, ok := byPool[pool]
		if !ok {
			i = len(out.Pools)
			byPool[pool] = i
			name := pool
			if len(pool) > 6 && pool[:6] == "group:" {
				name = pool[6:]
			}
			out.Pools = append(out.Pools, PoolHistory{Name: name, Points: []QueuePoint{}})
		}
		out.Pools[i].Points = append(out.Pools[i].Points, p)
	}
	rows.Close()
	if out.Delay, err = m.Jobs.StartDelays(ctx, from, spec[1]); err != nil {
		platform.Error(w, 500, "Could not read start delays")
		return
	}
	platform.JSON(w, 200, out)
}
