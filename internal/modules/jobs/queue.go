package jobs

import (
	"context"
	"fmt"
	"time"
)

// CoreQueue is what Core's own dispatcher has waiting and running now.
type CoreQueue struct {
	// Pending executions Core could start now: every kind but Actions, and
	// Actions with a worker tag Core runs.
	Pending       int     `json:"pending"`
	OldestSeconds float64 `json:"oldestSeconds"`
	// Running counts executions in the shared slots; Concurrency is how
	// many there are. Procedure and Flow runs and plugin installs have
	// slots of their own (OwnRunning): four each, and flowSlots for Flows.
	Running     int      `json:"running"`
	OwnRunning  int      `json:"ownRunning"`
	Concurrency int      `json:"concurrency"`
	Paused      bool     `json:"paused"`
	Tags        []string `json:"tags"`
	// Waiting counts every pending execution that could start now,
	// wherever it would run, and WaitingSeconds the oldest one's wait.
	Waiting        int     `json:"waiting"`
	WaitingSeconds float64 `json:"waitingSeconds"`
}

// TagQueue is the Action executions waiting for one worker tag ("" is
// untagged).
type TagQueue struct {
	Tag           string  `json:"tag"`
	Pending       int     `json:"pending"`
	OldestSeconds float64 `json:"oldestSeconds"`
}

// pendingReady is a pending execution that may start now: its delay has
// passed and its parent, if any, is running.
const pendingReady = `state='pending' AND (run_after IS NULL OR run_after<=now())
 AND (parent_id IS NULL OR EXISTS(SELECT 1 FROM jobs p WHERE p.id=jobs.parent_id AND p.state='running' AND NOT p.cancel_requested))`

// Queue reads Core's queue and the Action executions waiting per tag.
func (m *Module) Queue(ctx context.Context) (CoreQueue, []TagQueue, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	config, err := m.Configuration(ctx)
	if err != nil {
		return CoreQueue{}, nil, err
	}
	q := CoreQueue{Concurrency: config.Concurrency, Paused: config.Paused, Tags: config.tags()}
	err = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE `+pendingReady+` AND (kind<>'action.run' OR tag=ANY($1))),
 COALESCE(EXTRACT(EPOCH FROM now()-min(GREATEST(created_at,COALESCE(run_after,created_at))) FILTER (WHERE `+pendingReady+` AND (kind<>'action.run' OR tag=ANY($1)))),0),
 count(*) FILTER (WHERE state='running' AND NOT remote AND kind NOT IN (`+ownSlots+`)),
 count(*) FILTER (WHERE state='running' AND kind IN (`+ownSlots+`)),
 count(*) FILTER (WHERE `+pendingReady+`),
 COALESCE(EXTRACT(EPOCH FROM now()-min(GREATEST(created_at,COALESCE(run_after,created_at))) FILTER (WHERE `+pendingReady+`)),0)
 FROM jobs WHERE state IN ('pending','running')`, q.Tags).Scan(&q.Pending, &q.OldestSeconds, &q.Running, &q.OwnRunning, &q.Waiting, &q.WaitingSeconds)
	if err != nil {
		return q, nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT tag,count(*),COALESCE(EXTRACT(EPOCH FROM now()-min(GREATEST(created_at,COALESCE(run_after,created_at)))),0)
 FROM jobs WHERE kind='action.run' AND `+pendingReady+` GROUP BY tag ORDER BY tag`)
	if err != nil {
		return q, nil, err
	}
	defer rows.Close()
	tags := []TagQueue{}
	for rows.Next() {
		var t TagQueue
		if err = rows.Scan(&t.Tag, &t.Pending, &t.OldestSeconds); err != nil {
			return q, nil, err
		}
		tags = append(tags, t)
	}
	return q, tags, rows.Err()
}

// DelayPoint is how long executions that started in one interval waited
// to start, on Core or on workers: from when they could first start (when
// queued, or when their delay ended) to when one began running them.
type DelayPoint struct {
	At      time.Time `json:"at"`
	Where   string    `json:"where"`
	Started int       `json:"started"`
	P50     float64   `json:"p50"`
	P95     float64   `json:"p95"`
	Max     float64   `json:"max"`
}

// StartDelays groups executions that started since since into buckets
// of bucket, by where they ran.
func (m *Module) StartDelays(ctx context.Context, since time.Time, bucket time.Duration) ([]DelayPoint, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// created_at is indexed; an execution that waited more than a day to
	// start is left out of the history.
	rows, err := m.DB.Query(ctx, `SELECT date_bin($2::interval,started_at,$1::timestamptz),remote,count(*),
 percentile_cont(0.5) WITHIN GROUP (ORDER BY d),percentile_cont(0.95) WITHIN GROUP (ORDER BY d),max(d)
 FROM (SELECT started_at,remote,GREATEST(EXTRACT(EPOCH FROM started_at-GREATEST(created_at,COALESCE(run_after,created_at))),0) d
 FROM jobs WHERE created_at>=$1::timestamptz-interval '1 day' AND started_at>=$1::timestamptz) s GROUP BY 1,2 ORDER BY 1,2`,
		since, fmt.Sprintf("%d seconds", int(bucket.Seconds())))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DelayPoint{}
	for rows.Next() {
		var p DelayPoint
		var remote bool
		if err = rows.Scan(&p.At, &remote, &p.Started, &p.P50, &p.P95, &p.Max); err != nil {
			return nil, err
		}
		p.Where = "core"
		if remote {
			p.Where = "workers"
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
