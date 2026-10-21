package jobs

import (
	"context"
	"net/http"
	"time"

	"wemanageit/internal/platform"
)

// Summary is the queue at a glance, for the Executions page: what runs
// and waits now, how the last day went, and why waiting work waits.
type Summary struct {
	Running int `json:"running"`
	Pending int `json:"pending"`
	// OldestPendingAt is when the longest-waiting execution was queued.
	OldestPendingAt *time.Time `json:"oldestPendingAt,omitempty"`
	Paused          bool       `json:"paused"`
	// Slots are the shared execution slots on Core: work other than
	// Procedure runs, Flow runs and plugin installs, which have their own.
	Slots      Slots            `json:"slots"`
	Day        Day              `json:"day"`
	Dispatcher DispatcherStatus `json:"dispatcher"`
	// Unresolved counts failed executions nobody has marked resolved.
	Unresolved int `json:"unresolved"`
	// Waiting says why pending executions have not started, by ID, for the
	// first 25 in line.
	Waiting map[string]Waiting `json:"waiting"`
	// Kinds, People and Tags seen in the last 30 days, for filters.
	Kinds  []string `json:"kinds"`
	People []string `json:"people"`
	Tags   []string `json:"tags"`
}

type Slots struct {
	Busy  int `json:"busy"`
	Total int `json:"total"`
	// Stuck are handlers recorded as failed that have not returned yet;
	// they still hold a slot.
	Stuck int `json:"stuck"`
}

// Day is the last 24 hours of finished work.
type Day struct {
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
	Cancelled int `json:"cancelled"`
	// SuccessRate is succeeded over succeeded and failed, from 0 to 1;
	// absent with nothing finished.
	SuccessRate *float64 `json:"successRate,omitempty"`
	// P95Seconds is the 95th percentile duration of runs that finished.
	P95Seconds *float64 `json:"p95Seconds,omitempty"`
}

func (m *Module) summary(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.Summarize(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not summarize executions")
		return
	}
	platform.JSON(w, 200, s)
}

// Summarize reads the queue's state, the last day's outcomes and why
// pending executions wait.
func (m *Module) Summarize(ctx context.Context) (Summary, error) {
	config, err := m.Configuration(ctx)
	if err != nil {
		return Summary{}, err
	}
	s := Summary{Paused: config.Paused, Waiting: map[string]Waiting{}, Kinds: []string{}, People: []string{}, Tags: []string{}}
	s.Slots.Total = config.Concurrency
	s.Slots.Stuck = int(m.stuck.Load())
	s.Dispatcher = m.Status(m.stale())

	// Active work through the state index.
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state='running'),count(*) FILTER (WHERE state='pending'),min(created_at) FILTER (WHERE state='pending'),
 count(*) FILTER (WHERE state='running' AND NOT remote AND kind NOT IN (`+ownSlots+`)),count(*) FILTER (WHERE state='failed' AND resolved_at IS NULL)
 FROM jobs WHERE state IN ('pending','running','failed')`).Scan(&s.Running, &s.Pending, &s.OldestPendingAt, &s.Slots.Busy, &s.Unresolved); err != nil {
		return s, err
	}
	// The last day, through the creation index: nothing waits or runs for
	// a week, so a run that finished today was created within one.
	var rate, p95 *float64
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state='succeeded'),count(*) FILTER (WHERE state='failed'),count(*) FILTER (WHERE state='cancelled'),
 percentile_cont(0.95) WITHIN GROUP (ORDER BY extract(epoch FROM finished_at-started_at)) FILTER (WHERE state IN ('succeeded','failed') AND started_at IS NOT NULL)
 FROM jobs WHERE created_at>now()-interval '7 days' AND finished_at>now()-interval '24 hours'`).Scan(&s.Day.Succeeded, &s.Day.Failed, &s.Day.Cancelled, &p95); err != nil {
		return s, err
	}
	if done := s.Day.Succeeded + s.Day.Failed; done > 0 {
		v := float64(s.Day.Succeeded) / float64(done)
		rate = &v
	}
	s.Day.SuccessRate, s.Day.P95Seconds = rate, p95
	for _, f := range []struct {
		column string
		into   *[]string
	}{{"kind", &s.Kinds}, {"actor", &s.People}, {"tag", &s.Tags}} {
		rows, err := m.DB.Query(ctx, `SELECT DISTINCT `+f.column+` FROM jobs WHERE created_at>now()-interval '30 days' AND `+f.column+`<>'' ORDER BY 1 LIMIT 100`)
		if err != nil {
			return s, err
		}
		for rows.Next() {
			var v string
			if rows.Scan(&v) == nil {
				*f.into = append(*f.into, v)
			}
		}
		rows.Close()
	}
	if s.Pending > 0 {
		if err = m.explain(ctx, &s); err != nil {
			return s, err
		}
	}
	return s, nil
}

// explained is how many pending executions, first in line, the summary
// explains: each takes a few queries.
const explained = 25

// explain says why each of the first pending executions in line waits.
func (m *Module) explain(ctx context.Context, s *Summary) error {
	rows, err := m.DB.Query(ctx, `SELECT `+columns+` FROM jobs WHERE state='pending' ORDER BY priority DESC,sequence LIMIT $1`, explained)
	if err != nil {
		return err
	}
	var pending []Job
	for rows.Next() {
		j, err := scan(rows)
		if err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, j)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, j := range pending {
		s.Waiting[j.ID] = m.Why(ctx, j)
	}
	return nil
}
