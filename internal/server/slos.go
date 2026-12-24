package server

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/observability"
	"wemanageit/internal/modules/uptime"
)

// sloSources count the events of SLOs that are not about metrics, in
// Core's own tables. Observe has already checked that whoever saved the
// SLO may read what it names.
type sloSources struct {
	db     *pgxpool.Pool
	uptime *uptime.Module
}

func (s sloSources) hooks() observability.SLOSources {
	return observability.SLOSources{Count: s.count, Maintenance: s.maintenance, Incident: s.incident}
}

// sloBin is the start of the five-minute bucket a time is in.
const sloBin = `date_bin('5 minutes',%s,'2000-01-01+00'::timestamptz)`

// count reads good and valid events by bucket. Checks during maintenance
// are not valid, and neither are runs that were cancelled or are not
// finished.
func (s sloSources) count(ctx context.Context, sli observability.SLI, from, to time.Time) ([]observability.SLOBucket, error) {
	var q string
	args := []any{sli.Ref, from, to}
	switch sli.Type {
	case "uptime":
		// A check waiting for its retries counts as up, as in the
		// monitor's own uptime. Checks older than Status keeps them come
		// from its hourly statistics.
		q = `WITH first AS (SELECT min(at) at FROM uptime_beats WHERE monitor_id=$1::uuid AND vantage IN ('core','agents'))
 SELECT ` + fmt.Sprintf(sloBin, "at") + `,count(*) FILTER (WHERE status IN (1,2)),count(*) FROM uptime_beats
 WHERE monitor_id=$1::uuid AND at>=$2 AND at<$3 AND vantage IN ('core','agents') AND status<>3 GROUP BY 1
 UNION ALL SELECT bucket,up,up+down FROM uptime_stats WHERE monitor_id=$1::uuid AND period='h' AND bucket>=$2 AND bucket<$3
 AND bucket+interval '1 hour'<=COALESCE((SELECT at FROM first),'infinity') AND up+down>0`
	case "latency":
		// A failed check is not fast, whatever it took.
		q = `SELECT ` + fmt.Sprintf(sloBin, "at") + `,count(*) FILTER (WHERE status IN (1,2) AND latency_ms<=$4),count(*) FROM uptime_beats
 WHERE monitor_id=$1::uuid AND at>=$2 AND at<$3 AND vantage IN ('core','agents') AND status<>3 AND (latency_ms IS NOT NULL OR status=0) GROUP BY 1`
		args = append(args, sli.Threshold)
	case "flow":
		// A Flow that may run several times at once has a resource per
		// slot, flow:<id>#<slot>. The id is cut out rather than compared as
		// a range of text, which each database's own collation orders.
		q = `SELECT ` + fmt.Sprintf(sloBin, "finished_at") + `,count(*) FILTER (WHERE state='succeeded'),count(*) FROM jobs
 WHERE kind='flow.run' AND split_part(resource,'#',1)='flow:'||$1 AND state IN ('succeeded','failed')
 AND finished_at>=$2 AND finished_at<$3 GROUP BY 1`
	case "action":
		q = `SELECT ` + fmt.Sprintf(sloBin, "finished_at") + `,count(*) FILTER (WHERE state='succeeded'),count(*) FROM jobs
 WHERE kind='action.run' AND resource='action:'||$1 AND state IN ('succeeded','failed') AND finished_at>=$2 AND finished_at<$3 GROUP BY 1`
	case "backup":
		// A partial backup is not a good one.
		q = `SELECT ` + fmt.Sprintf(sloBin, "finished_at") + `,count(*) FILTER (WHERE status='succeeded'),count(*) FROM backup_runs
 WHERE policy_id=$1::uuid AND status IN ('succeeded','partial','failed','interrupted') AND finished_at>=$2 AND finished_at<$3 GROUP BY 1`
	default:
		return nil, fmt.Errorf("unknown SLO source %q", sli.Type)
	}
	rows, err := s.db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []observability.SLOBucket{}
	for rows.Next() {
		var b observability.SLOBucket
		var good, total int64
		if err := rows.Scan(&b.At, &good, &total); err != nil {
			return nil, err
		}
		b.Good, b.Total = float64(good), float64(total)
		out = append(out, b)
	}
	return out, rows.Err()
}

// maintenance are the times the chosen windows are on. A window started
// by hand has no times: it is on now or not, and what it excluded while
// it was on stays excluded.
func (s sloSources) maintenance(ctx context.Context, ids []string, from, to time.Time) ([]observability.SLOSpan, error) {
	windows, err := s.uptime.Windows(ctx)
	if err != nil {
		return nil, err
	}
	out := []observability.SLOSpan{}
	now := time.Now()
	for _, w := range windows {
		if !slices.Contains(ids, w.ID) {
			continue
		}
		if w.Strategy == "manual" {
			if w.On(now) {
				out = append(out, observability.SLOSpan{From: now.Add(-time.Minute)})
			}
			continue
		}
		for _, o := range w.Schedule().Occurrences(from, to, 5000) {
			end := o.To
			out = append(out, observability.SLOSpan{From: o.From, To: &end})
		}
	}
	return out, nil
}

func (s sloSources) incident(ctx context.Context, id string) (observability.SLOSpan, bool) {
	var span observability.SLOSpan
	err := s.db.QueryRow(ctx, `SELECT triggered_at,resolved_at FROM incidents WHERE id::text=$1`, id).Scan(&span.From, &span.To)
	return span, err == nil
}

// publicSLOs are the SLOs a status page may show.
func publicSLOs(m *observability.Module) func(context.Context, []string) map[string]uptime.PublicSLO {
	return func(ctx context.Context, ids []string) map[string]uptime.PublicSLO {
		list, err := m.PublicSLOs(ctx, ids)
		if err != nil {
			return nil
		}
		out := make(map[string]uptime.PublicSLO, len(list))
		for id, s := range list {
			out[id] = uptime.PublicSLO{Name: s.Name, Window: s.Window, Target: s.Target, Achieved: s.Achieved}
		}
		return out
	}
}
