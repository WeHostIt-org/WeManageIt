package flows

import (
	"context"
	"math"
	"net/http"
	"time"

	"wemanageit/internal/metrics"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Insights count each production run once, after it ends, into an hourly
// rollup per Flow (flow_insights): runs by state, running time and time
// saved. The Flows list's summary reads the rollup, and Core's metrics
// export its lifetime totals (wmi_flow_*).

// schemaInsights keeps the rollup. counted marks the runs already in it;
// rollup rows are never deleted, and outlive their Flow and its runs.
const schemaInsights = `
ALTER TABLE flows ADD COLUMN IF NOT EXISTS saved_seconds integer;
ALTER TABLE flow_runs ADD COLUMN IF NOT EXISTS counted boolean NOT NULL DEFAULT false;
CREATE INDEX IF NOT EXISTS flow_runs_uncounted ON flow_runs(job_id) WHERE NOT counted;
CREATE TABLE IF NOT EXISTS flow_insights (
 flow_id uuid NOT NULL, hour timestamptz NOT NULL, workspace_id uuid NOT NULL, kind text NOT NULL DEFAULT 'openflow',
 succeeded integer NOT NULL DEFAULT 0, failed integer NOT NULL DEFAULT 0, cancelled integer NOT NULL DEFAULT 0,
 timed integer NOT NULL DEFAULT 0, seconds double precision NOT NULL DEFAULT 0, buckets bigint[] NOT NULL DEFAULT '{}',
 saved_seconds double precision NOT NULL DEFAULT 0,
 PRIMARY KEY(flow_id,hour)
);
CREATE INDEX IF NOT EXISTS flow_insights_workspace ON flow_insights(workspace_id,hour);
`

// DurationBuckets are the rollup's run time buckets (upper bounds, in
// seconds), the same as Core's other duration histograms.
var DurationBuckets = metrics.DurationBuckets

// maxSavedMinutes is the most time one run may save: a week.
const maxSavedMinutes = 7 * 24 * 60

// countBatch is how many ended runs one pass counts.
const countBatch = 1000

// RunInsights counts ended runs into the rollup every few seconds, until
// ctx ends. Every replica may run it: each run is counted once.
func (m *Module) RunInsights(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		for {
			n, err := m.countRuns(ctx)
			if err != nil || n < countBatch {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// insightKey is one rollup row.
type insightKey struct {
	flow string
	hour time.Time
}

type insightRow struct {
	workspace, kind              string
	succeeded, failed, cancelled int
	timed                        int
	seconds, saved               float64
	buckets                      []int64
}

// bucketOf is the index of the first bucket that holds a run time, or
// len(DurationBuckets) for one above them all (only +Inf holds it).
func bucketOf(seconds float64) int {
	for i, b := range DurationBuckets {
		if seconds <= b {
			return i
		}
	}
	return len(DurationBuckets)
}

// add counts one ended run into a row.
func (row *insightRow) add(state string, seconds *float64, saved float64) {
	switch state {
	case "succeeded":
		row.succeeded++
		row.saved += saved
	case "failed":
		row.failed++
	case "cancelled":
		row.cancelled++
	}
	if seconds != nil {
		row.timed++
		row.seconds += *seconds
		if row.buckets == nil {
			row.buckets = make([]int64, len(DurationBuckets))
		}
		if i := bucketOf(*seconds); i < len(row.buckets) {
			row.buckets[i]++
		}
	}
}

// countRuns counts up to countBatch ended production runs, and returns how
// many runs it marked. A run's state and end are read as the run list
// reads them; its running time is the sum of its executions (the first,
// and each one that resumed it after an Approval), so waits are left out.
func (m *Module) countRuns(ctx context.Context) (int, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	tests, err := tx.Exec(ctx, `UPDATE flow_runs SET counted=true WHERE job_id IN (SELECT job_id FROM flow_runs WHERE NOT counted AND test LIMIT $1 FOR UPDATE SKIP LOCKED)`, countBatch)
	if err != nil {
		return 0, err
	}
	rows, err := tx.Query(ctx, `SELECT fr.job_id::text,fr.flow_id::text,fr.kind,COALESCE(f.workspace_id::text,''),COALESCE(f.saved_seconds,0),
 `+runState+`,date_trunc('hour',`+runFinished+`),
 (SELECT sum(EXTRACT(EPOCH FROM x.finished_at-x.started_at))::float8 FROM jobs x
  WHERE (x.id=fr.job_id OR x.resource='flow-resume:'||fr.job_id::text) AND x.started_at IS NOT NULL AND x.finished_at IS NOT NULL)
 FROM flow_runs fr JOIN jobs j ON j.id=fr.job_id LEFT JOIN jobs cj ON cj.id=fr.current_job LEFT JOIN flows f ON f.id=fr.flow_id
 WHERE NOT fr.counted AND NOT fr.test AND `+runState+` IN ('succeeded','failed','cancelled') AND `+runFinished+` IS NOT NULL
 ORDER BY fr.job_id LIMIT $1 FOR UPDATE OF fr SKIP LOCKED`, countBatch)
	if err != nil {
		return 0, err
	}
	var ids []string
	sums := map[insightKey]*insightRow{}
	for rows.Next() {
		var id, flow, kind, workspace, state string
		var saved int
		var hour time.Time
		var seconds *float64
		if err := rows.Scan(&id, &flow, &kind, &workspace, &saved, &state, &hour, &seconds); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
		// A run of a deleted Flow has no workspace left to count it in.
		if workspace == "" {
			continue
		}
		k := insightKey{flow, hour.UTC()}
		row := sums[k]
		if row == nil {
			row = &insightRow{workspace: workspace, kind: kind}
			sums[k] = row
		}
		row.add(state, seconds, float64(saved))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for k, row := range sums {
		buckets := row.buckets
		if buckets == nil {
			buckets = []int64{}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO flow_insights(flow_id,hour,workspace_id,kind,succeeded,failed,cancelled,timed,seconds,buckets,saved_seconds)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
 ON CONFLICT(flow_id,hour) DO UPDATE SET workspace_id=EXCLUDED.workspace_id,kind=EXCLUDED.kind,
  succeeded=flow_insights.succeeded+EXCLUDED.succeeded,failed=flow_insights.failed+EXCLUDED.failed,cancelled=flow_insights.cancelled+EXCLUDED.cancelled,
  timed=flow_insights.timed+EXCLUDED.timed,seconds=flow_insights.seconds+EXCLUDED.seconds,saved_seconds=flow_insights.saved_seconds+EXCLUDED.saved_seconds,
  buckets=ARRAY(SELECT COALESCE(a,0)+COALESCE(b,0) FROM unnest(flow_insights.buckets,EXCLUDED.buckets) AS t(a,b))`,
			k.flow, k.hour, row.workspace, row.kind, row.succeeded, row.failed, row.cancelled, row.timed, row.seconds, buckets, row.saved); err != nil {
			return 0, err
		}
	}
	if len(ids) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE flow_runs SET counted=true WHERE job_id=ANY($1::uuid[])`, ids); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return len(ids) + int(tests.RowsAffected()), nil
}

// InsightTotals are one period's numbers.
type InsightTotals struct {
	Runs      int `json:"runs"`
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
	Cancelled int `json:"cancelled"`
	// AverageSeconds is the mean running time of the timed runs (0 with
	// none).
	AverageSeconds float64 `json:"averageSeconds"`
	SavedSeconds   float64 `json:"savedSeconds"`
}

// FlowInsight is one Flow's numbers for the period.
type FlowInsight struct {
	FlowID string `json:"flowId"`
	InsightTotals
}

// Insights summarizes a workspace's production runs over a period, and the
// period before it.
type Insights struct {
	Period   string        `json:"period"`
	Since    time.Time     `json:"since"`
	Current  InsightTotals `json:"current"`
	Previous InsightTotals `json:"previous"`
	// Flows has a row for each Flow that ran in the period.
	Flows []FlowInsight `json:"flows"`
	// SavedSet says whether any of the Flows has a time saved per run.
	SavedSet bool `json:"savedSet"`
}

// periods are the summary's periods.
var periods = map[string]time.Duration{"24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour}

func (m *Module) insights(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	period := r.URL.Query().Get("period")
	if period == "" {
		period = "7d"
	}
	span, ok := periods[period]
	if !ok {
		platform.Error(w, 400, "period must be 24h, 7d or 30d")
		return
	}
	workspace := r.URL.Query().Get("workspace")
	ctx := r.Context()
	// Runs that ended since the last pass count now, so the summary agrees
	// with the run list.
	c, cancel := context.WithTimeout(ctx, 3*time.Second)
	_, _ = m.countRuns(c)
	cancel()
	now := time.Now().UTC()
	since := now.Add(-span).Truncate(time.Hour)
	out := Insights{Period: period, Since: since, Flows: []FlowInsight{}}
	// Workspace members see only the Flows they can read; administrators
	// see every Flow (all is true).
	all, readable := m.readableFlows(ctx, workspace)
	rows, err := m.DB.Query(ctx, `SELECT i.flow_id::text,i.hour>=$2,sum(i.succeeded)::int,sum(i.failed)::int,sum(i.cancelled)::int,sum(i.timed)::int,sum(i.seconds)::float8,sum(i.saved_seconds)::float8
 FROM flow_insights i WHERE ($1='' OR i.workspace_id::text=$1) AND i.hour>=$3 AND ($4 OR i.flow_id::text=ANY($5)) GROUP BY 1,2`, workspace, since, since.Add(-span), all, readable)
	if err != nil {
		platform.Error(w, 500, "Could not load Flow insights")
		return
	}
	defer rows.Close()
	type sum struct {
		t     InsightTotals
		timed int
		secs  float64
	}
	var cur, prev sum
	flows := map[string]*sum{}
	for rows.Next() {
		var flow string
		var current bool
		var s sum
		if err := rows.Scan(&flow, &current, &s.t.Succeeded, &s.t.Failed, &s.t.Cancelled, &s.timed, &s.secs, &s.t.SavedSeconds); err != nil {
			platform.Error(w, 500, "Could not read Flow insights")
			return
		}
		into := []*sum{&prev}
		if current {
			if flows[flow] == nil {
				flows[flow] = &sum{}
			}
			into = []*sum{&cur, flows[flow]}
		}
		for _, t := range into {
			t.t.Succeeded += s.t.Succeeded
			t.t.Failed += s.t.Failed
			t.t.Cancelled += s.t.Cancelled
			t.t.SavedSeconds += s.t.SavedSeconds
			t.timed += s.timed
			t.secs += s.secs
		}
	}
	if err := rows.Err(); err != nil {
		platform.Error(w, 500, "Could not read Flow insights")
		return
	}
	finish := func(s sum) InsightTotals {
		t := s.t
		t.Runs = t.Succeeded + t.Failed + t.Cancelled
		if s.timed > 0 {
			t.AverageSeconds = s.secs / float64(s.timed)
		}
		return t
	}
	out.Current, out.Previous = finish(cur), finish(prev)
	for id, s := range flows {
		out.Flows = append(out.Flows, FlowInsight{FlowID: id, InsightTotals: finish(*s)})
	}
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM flows WHERE ($1='' OR workspace_id::text=$1) AND saved_seconds>0 AND ($2 OR id::text=ANY($3)))`, workspace, all, readable).Scan(&out.SavedSet)
	platform.JSON(w, 200, out)
}

// readableFlows are the Flows the caller may read, of one workspace or
// all; all is true for callers who may read every Flow (administrators).
func (m *Module) readableFlows(ctx context.Context, workspace string) (all bool, ids []string) {
	ids = []string{}
	if !workspaces.Delegated(ctx) {
		return true, ids
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM flows WHERE $1='' OR workspace_id::text=$1`, workspace)
	if err != nil {
		return false, ids
	}
	var list []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			list = append(list, id)
		}
	}
	rows.Close()
	for _, id := range list {
		if level, _ := workspaces.CallerItemLevel(ctx, m.DB, "flow", id); level >= 1 {
			ids = append(ids, id)
		}
	}
	return false, ids
}

// SavedInput sets a Flow's time saved per run; null clears it.
type SavedInput struct {
	SavedMinutes *float64 `json:"savedMinutes"`
}

// savedSeconds checks a time saved per run in minutes: 0 to a week, in
// tenths of a minute.
func savedSeconds(minutes *float64) (*int, bool) {
	if minutes == nil {
		return nil, true
	}
	v := *minutes
	if math.IsNaN(v) || v < 0 || v > maxSavedMinutes || math.Abs(v*10-math.Round(v*10)) > 1e-6 {
		return nil, false
	}
	s := int(math.Round(v * 60))
	return &s, true
}

// savedMinutes is the stored value as minutes.
func savedMinutes(seconds *int) *float64 {
	if seconds == nil {
		return nil
	}
	v := math.Round(float64(*seconds)/6) / 10
	return &v
}

// setSaved sets a Flow's time saved per run. It is not part of a version:
// it changes no definition, and counts from the next run that ends.
func (m *Module) setSaved(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in SavedInput
	if !platform.Decode(w, r, &in) {
		return
	}
	seconds, ok := savedSeconds(in.SavedMinutes)
	if !ok {
		platform.Error(w, 400, "Time saved per run must be 0 to 10,080 minutes, in tenths of a minute")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE flows SET saved_seconds=$2 WHERE id::text=$1`, r.PathValue("id"), seconds)
	if err != nil {
		platform.Error(w, 500, "Could not save the time saved")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Flow not found")
		return
	}
	platform.Audit(m.DB, r, "flow.insights.update", r.PathValue("id"), "success")
	platform.JSON(w, 200, SavedInput{SavedMinutes: savedMinutes(seconds)})
}
