package observability

// Collection behind error budgets: each minute the active Core counts the
// good and valid events of every objective into five-minute buckets, works
// out where it stands and records its burn. Metrics are read with the
// reach their editor had on saving; other sources are counted by hooks
// (internal/server/slos.go), on the one object the editor could read.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/query"
)

const (
	// sloLate is how far back each collection counts again, for checks
	// and samples that arrive late.
	sloLate = 20 * time.Minute
	// sloBacklog is how much of an objective's past one pass reads.
	sloBacklog = 4
	// sloFineDays is how long buckets stay five minutes wide; older ones
	// are merged into hours and kept for sloKeepDays (monthly reports).
	sloFineDays = 100
	sloKeepDays = 400
)

// SLOSpan is a time an exclusion covers.
type SLOSpan struct {
	From time.Time
	To   *time.Time // nil while it lasts
}

// SLOSources are the hooks an objective's data comes from, besides
// metrics.
type SLOSources struct {
	// Count counts the events of an SLI (never a metric one) in buckets
	// from from to to.
	Count func(ctx context.Context, s SLI, from, to time.Time) ([]SLOBucket, error)
	// Maintenance are the times planned windows are on between from and to.
	Maintenance func(ctx context.Context, windowIDs []string, from, to time.Time) ([]SLOSpan, error)
	// Incident is the time an incident lasted; ok is false once it is gone.
	Incident func(ctx context.Context, id string) (span SLOSpan, ok bool)
}

// collectSLOs is the loop of the active Core.
func (m *Module) collectSLOs(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	compact := time.Time{}
	for {
		if m.Current().Enabled {
			if lock, err := platform.LockConn(ctx, m.DB, ":wmi.observability.slo", false); err == nil && lock != nil {
				c, cancel := context.WithTimeout(ctx, 5*time.Minute)
				m.CollectSLOs(c, time.Now())
				if time.Since(compact) > time.Hour {
					if err := m.compactSLOs(c, time.Now()); err != nil {
						slog.WarnContext(c, "Observe: SLO history could not be compacted", "error", err)
					}
					compact = time.Now()
				}
				cancel()
				lock.Close(context.Background())
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// CollectSLOs brings every objective up to now.
func (m *Module) CollectSLOs(ctx context.Context, now time.Time) {
	list, err := m.loadSLOs(ctx, ``)
	if err != nil {
		slog.WarnContext(ctx, "Observe: SLOs could not be read", "error", err)
		return
	}
	for _, s := range list {
		if ctx.Err() != nil {
			return
		}
		// One objective's failure is kept on it and leaves the others alone.
		msg := ""
		if err := m.collectSLO(ctx, s, now); err != nil {
			if msg = err.Error(); len(msg) > 500 {
				msg = msg[:500]
			}
		}
		if msg != s.CollectError {
			_, _ = m.DB.Exec(ctx, `UPDATE obs_slos SET collect_error=$2 WHERE id::text=$1`, s.ID, msg)
			m.publishSoon("/observe/slos/" + s.ID)
		}
	}
}

// collectSLO counts one objective's new events and updates its standing.
func (m *Module) collectSLO(ctx context.Context, s SLO, now time.Time) error {
	if m.SLO.Incident != nil {
		m.followIncidents(ctx, s.ID)
	}
	from := now.AddDate(0, 0, -max(s.WindowDays, 31))
	if s.collectedTo != nil && s.collectedTo.Add(-sloLate).After(from) {
		from = s.collectedTo.Add(-sloLate)
	}
	from = from.Truncate(sloStep)
	chunk := 31 * 24 * time.Hour
	if s.SLI.metric() {
		chunk = 7 * 24 * time.Hour
	}
	var failed error
	for i := 0; i < sloBacklog && from.Before(now); i++ {
		to := from.Add(chunk)
		if to.After(now) {
			to = now
		}
		buckets, err := m.countSLO(ctx, s, from, to)
		if err != nil {
			failed = err
			break
		}
		if err := m.storeBuckets(ctx, s, from, to, buckets); err != nil {
			failed = err
			break
		}
		from = to.Truncate(sloStep)
		if !to.Before(now) {
			break
		}
	}
	// The standing is worked out even when counting failed: time passes.
	st, err := m.standSLO(ctx, s, now)
	if err != nil {
		return errors.Join(failed, err)
	}
	return errors.Join(failed, m.applyStanding(ctx, s, st))
}

// countSLO counts events in five-minute buckets and sets aside those
// during the objective's maintenance windows.
func (m *Module) countSLO(ctx context.Context, s SLO, from, to time.Time) ([]SLOBucket, error) {
	var out []SLOBucket
	var err error
	if s.SLI.metric() {
		out, err = m.countMetrics(ctx, s, from, to)
	} else if m.SLO.Count == nil {
		return nil, errors.New("this kind of SLO needs a part of WeManageIt that is not installed")
	} else {
		out, err = m.SLO.Count(ctx, s.SLI, from, to)
	}
	if err != nil || len(s.Exclusions.Maintenance) == 0 || m.SLO.Maintenance == nil {
		return out, err
	}
	spans, err := m.SLO.Maintenance(ctx, s.Exclusions.Maintenance, from.Add(-sloStep), to.Add(sloStep))
	if err != nil {
		return nil, err
	}
	excludeSpans(out, spans)
	return out, nil
}

// excludeSpans moves the events of every bucket a span touches out of the
// count.
func excludeSpans(buckets []SLOBucket, spans []SLOSpan) {
	for i := range buckets {
		b := &buckets[i]
		for _, sp := range spans {
			if sp.From.Before(b.At.Add(sloStep)) && (sp.To == nil || sp.To.After(b.At)) {
				b.XGood, b.XTotal = b.XGood+b.Good, b.XTotal+b.Total
				b.Good, b.Total = 0, 0
				break
			}
		}
	}
}

// sloCounts are the PromQL expressions of an SLI's events in five
// minutes: good and total for a ratio, the share of good time for a
// threshold.
func sloCounts(s SLI) (good, total string, scale float64, err error) {
	if s.Type == "threshold" {
		e, err := sloErrorExpr(s, "5m")
		return e, "", 1, err
	}
	if good, err = windowed(s.Good, "5m"); err != nil {
		return "", "", 0, err
	}
	if total, err = windowed(s.Total, "5m"); err != nil {
		return "", "", 0, err
	}
	// Several series count together.
	sum := func(e string) string {
		if _, err := promql.Parse("sum(" + e + ")"); err == nil {
			return "sum(" + e + ")"
		}
		return e
	}
	scale = 1
	if strings.Contains(total, "rate(") {
		scale = sloStep.Seconds()
	}
	return sum(good), sum(total), scale, nil
}

func (m *Module) countMetrics(ctx context.Context, s SLO, from, to time.Time) ([]SLOBucket, error) {
	if s.scope == nil {
		// Saved before budgets were counted: saving it again records the
		// reach of whoever does.
		return nil, errors.New("save this SLO again to start counting its error budget")
	}
	good, total, scale, err := sloCounts(s.SLI)
	if err != nil {
		return nil, err
	}
	// The value at t covers the five minutes before it.
	start, end := from.Add(sloStep), to.Truncate(sloStep)
	if end.Before(start) {
		return nil, nil
	}
	read := func(expr string) (map[int64]float64, error) {
		frames, err := m.Engine.Metrics(ctx, "A", query.MetricQuery{Expr: expr, Start: start, End: end, Step: sloStep, Scope: *s.scope})
		if err != nil {
			return nil, err
		}
		out := map[int64]float64{}
		if v := framesToValue(frames, end); len(v.Series) > 0 {
			for i, t := range v.Series[0].T {
				if x := v.Series[0].V[i]; !math.IsNaN(x) && !math.IsInf(x, 0) {
					out[t] = x
				}
			}
		}
		return out, nil
	}
	first, err := read(good)
	if err != nil {
		return nil, err
	}
	out := []SLOBucket{}
	if s.SLI.Type == "threshold" {
		for t, bad := range first {
			mins := sloStep.Minutes()
			out = append(out, SLOBucket{At: time.UnixMilli(t).Add(-sloStep), Good: clamp(1-bad, 0, 1) * mins, Total: mins})
		}
		return out, nil
	}
	totals, err := read(total)
	if err != nil {
		return nil, err
	}
	for t, n := range totals {
		if n > 0 {
			// Valid events without a good series are all bad.
			out = append(out, SLOBucket{At: time.UnixMilli(t).Add(-sloStep), Good: clamp(first[t], 0, n) * scale, Total: n * scale})
		}
	}
	return out, nil
}

func clamp(v, lo, hi float64) float64 { return math.Min(math.Max(v, lo), hi) }

// storeBuckets replaces the buckets from from to to.
func (m *Module) storeBuckets(ctx context.Context, s SLO, from, to time.Time, buckets []SLOBucket) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// The version guards against a save that started the count again.
	var version int
	if err := tx.QueryRow(ctx, `SELECT version FROM obs_slos WHERE id::text=$1 FOR UPDATE`, s.ID).Scan(&version); err != nil || version != s.Version {
		if errors.Is(err, pgx.ErrNoRows) || err == nil {
			return nil
		}
		return err
	}
	// What maintenance excluded when it was counted stays excluded, also
	// once the window was changed or, started by hand, ended.
	rows, err := tx.Query(ctx, `DELETE FROM obs_slo_buckets WHERE slo_id::text=$1 AND at>=$2 AND at<$3 RETURNING at,x_total`, s.ID, from, to)
	if err != nil {
		return err
	}
	excluded := map[int64]bool{}
	for rows.Next() {
		var at time.Time
		var x float64
		if err := rows.Scan(&at, &x); err != nil {
			rows.Close()
			return err
		}
		if x > 0 {
			excluded[at.Unix()] = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range buckets {
		if b := &buckets[i]; excluded[b.At.Unix()] {
			b.XGood, b.XTotal, b.Good, b.Total = b.XGood+b.Good, b.XTotal+b.Total, 0, 0
		}
	}
	var at []time.Time
	var good, total, xgood, xtotal []float64
	for _, b := range buckets {
		if b.At.Before(from) || !b.At.Before(to) || b.Total <= 0 && b.XTotal <= 0 {
			continue
		}
		at = append(at, b.At)
		good, total, xgood, xtotal = append(good, b.Good), append(total, b.Total), append(xgood, b.XGood), append(xtotal, b.XTotal)
	}
	if len(at) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO obs_slo_buckets(slo_id,at,good,total,x_good,x_total)
			SELECT $1::uuid,b.at,sum(b.g),sum(b.t),sum(b.xg),sum(b.xt) FROM unnest($2::timestamptz[],$3::float8[],$4::float8[],$5::float8[],$6::float8[]) b(at,g,t,xg,xt) GROUP BY b.at`,
			s.ID, at, good, total, xgood, xtotal); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE obs_slos SET collected_to=$2 WHERE id::text=$1`, s.ID, to); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// sloExcluded is true for a bucket b an exclusion of its SLO touches.
// Buckets past sloFineDays have their exclusions settled into them.
const sloExcluded = `(b.at>=now()-interval '100 days' AND EXISTS(SELECT 1 FROM obs_slo_exclusions x WHERE x.slo_id=b.slo_id AND x.starts_at<b.at+interval '5 minutes' AND (x.ends_at IS NULL OR x.ends_at>b.at)))`

// sloBuckets reads an objective's events between two times by the hour,
// with exclusions applied.
func (m *Module) sloBuckets(ctx context.Context, id string, from, to time.Time) ([]SLOBucket, error) {
	rows, err := m.DB.Query(ctx, `SELECT date_trunc('hour',at),
		coalesce(sum(good) FILTER (WHERE NOT ex),0),coalesce(sum(total) FILTER (WHERE NOT ex),0),
		sum(x_good)+coalesce(sum(good) FILTER (WHERE ex),0),sum(x_total)+coalesce(sum(total) FILTER (WHERE ex),0)
		FROM (SELECT b.*,`+sloExcluded+` ex FROM obs_slo_buckets b WHERE b.slo_id::text=$1 AND b.at>=$2 AND b.at<$3) q GROUP BY 1 ORDER BY 1`, id, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SLOBucket
	for rows.Next() {
		var b SLOBucket
		if err := rows.Scan(&b.At, &b.Good, &b.Total, &b.XGood, &b.XTotal); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// sloRatios are the error ratios over the burn windows; a window without
// valid events has none.
func (m *Module) sloRatios(ctx context.Context, id string, now time.Time) (map[string]float64, error) {
	cols := []string{}
	args := []any{id, now.Add(-73 * time.Hour), now}
	for _, w := range sloBurnWindows {
		args = append(args, now.Add(-sloWindowLength[w]).Truncate(sloStep))
		n := len(args)
		cols = append(cols, fmt.Sprintf(`coalesce(sum(total) FILTER (WHERE at>=$%d),0),coalesce(sum(total-good) FILTER (WHERE at>=$%d),0)`, n, n))
	}
	vals := make([]float64, 2*len(sloBurnWindows))
	dest := make([]any, len(vals))
	for i := range vals {
		dest[i] = &vals[i]
	}
	if err := m.DB.QueryRow(ctx, `SELECT `+strings.Join(cols, ",")+` FROM obs_slo_buckets b WHERE b.slo_id::text=$1 AND b.at>=$2 AND b.at<=$3 AND NOT `+sloExcluded, args...).Scan(dest...); err != nil {
		return nil, err
	}
	out := map[string]float64{}
	for i, w := range sloBurnWindows {
		if vals[2*i] > 0 {
			out[w] = vals[2*i+1] / vals[2*i]
		}
	}
	return out, nil
}

func (m *Module) standSLO(ctx context.Context, s SLO, now time.Time) (Standing, error) {
	w := s.windowAt(now)
	buckets, err := m.sloBuckets(ctx, s.ID, w.From, now)
	if err != nil {
		return Standing{}, err
	}
	ratios, err := m.sloRatios(ctx, s.ID, now)
	if err != nil {
		return Standing{}, err
	}
	return standingOf(s.SLOInput, w, buckets, ratios), nil
}

// applyStanding stores a standing, opens or closes the objective's breach
// and records the burn of a counted source for its alert rules.
func (m *Module) applyStanding(ctx context.Context, s SLO, st Standing) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tag, err := m.DB.Exec(ctx, `UPDATE obs_slos SET standing=$2 WHERE id::text=$1 AND version=$3`, s.ID, raw, s.Version)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	switch st.State {
	case "exhausted":
		_, err = m.DB.Exec(ctx, `INSERT INTO obs_slo_breaches(slo_id,started_at,worst) VALUES($1::uuid,$2,$3)
			ON CONFLICT(slo_id) WHERE ended_at IS NULL DO UPDATE SET worst=LEAST(obs_slo_breaches.worst,EXCLUDED.worst)`, s.ID, st.At, *st.BudgetRemaining)
	case "healthy", "low":
		_, err = m.DB.Exec(ctx, `UPDATE obs_slo_breaches SET ended_at=$2 WHERE slo_id::text=$1 AND ended_at IS NULL`, s.ID, st.At)
	}
	if err != nil {
		return err
	}
	if s.Standing == nil || s.Standing.State != st.State {
		m.publishSoon("/observe/slos")
	}
	m.publishSoon("/observe/slos/" + s.ID)
	if s.SLI.metric() {
		return nil
	}
	budget := 1 - s.Target
	var series []model.Series
	for w, burn := range st.BurnRates {
		if burn != nil {
			series = append(series, model.Series{Labels: model.FromMap(map[string]string{model.MetricName: sloRecordMetric + w, "slo": s.ID}),
				Samples: []model.Sample{{T: st.At.UnixMilli(), V: *burn * budget}}})
		}
	}
	if len(series) == 0 {
		return nil
	}
	return m.write(ctx, ingest.Sender{Source: "recording"}, ingest.Batch{Series: series})
}

// followIncidents ends the exclusions of incidents that were resolved
// since.
func (m *Module) followIncidents(ctx context.Context, id string) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,incident_id::text FROM obs_slo_exclusions WHERE slo_id::text=$1 AND incident_id IS NOT NULL AND ends_at IS NULL`, id)
	if err != nil {
		return
	}
	open := map[string]string{}
	for rows.Next() {
		var x, in string
		if rows.Scan(&x, &in) == nil {
			open[x] = in
		}
	}
	rows.Close()
	for x, in := range open {
		span, ok := m.SLO.Incident(ctx, in)
		if !ok {
			// A deleted incident excludes nothing more.
			now := time.Now()
			span.To = &now
		}
		if span.To != nil {
			_, _ = m.DB.Exec(ctx, `UPDATE obs_slo_exclusions SET ends_at=GREATEST($2,starts_at) WHERE id::text=$1`, x, *span.To)
		}
	}
}

// compactSLOs merges old buckets into hours and drops the oldest.
func (m *Module) compactSLOs(ctx context.Context, now time.Time) error {
	fine, keep := now.AddDate(0, 0, -sloFineDays).Truncate(time.Hour), now.AddDate(0, 0, -sloKeepDays)
	if _, err := m.DB.Exec(ctx, `DELETE FROM obs_slo_buckets WHERE at<$1`, keep); err != nil {
		return err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Exclusions are settled first: they cover five-minute buckets, which
	// an hour no longer has. Hours merged before hold none of those.
	if _, err := tx.Exec(ctx, `UPDATE obs_slo_buckets b SET x_good=b.x_good+b.good,x_total=b.x_total+b.total,good=0,total=0
		WHERE b.at<$1 AND b.at>=$1::timestamptz-interval '2 days' AND b.total>0 AND NOT b.merged AND EXISTS(SELECT 1 FROM obs_slo_exclusions x
			WHERE x.slo_id=b.slo_id AND x.starts_at<b.at+interval '5 minutes' AND (x.ends_at IS NULL OR x.ends_at>b.at))`, fine); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `WITH old AS (DELETE FROM obs_slo_buckets b WHERE b.at<$1 AND b.at<>date_trunc('hour',b.at) RETURNING b.*)
		INSERT INTO obs_slo_buckets(slo_id,at,good,total,x_good,x_total,merged) SELECT slo_id,date_trunc('hour',at),sum(good),sum(total),sum(x_good),sum(x_total),true FROM old GROUP BY 1,2
		ON CONFLICT(slo_id,at) DO UPDATE SET good=obs_slo_buckets.good+EXCLUDED.good,total=obs_slo_buckets.total+EXCLUDED.total,
			x_good=obs_slo_buckets.x_good+EXCLUDED.x_good,x_total=obs_slo_buckets.x_total+EXCLUDED.x_total,merged=true`, fine); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
