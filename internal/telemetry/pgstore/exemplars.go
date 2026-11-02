package pgstore

import (
	"context"
	"encoding/json"
	"sort"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

// ExemplarSeries is one series' exemplars in a range.
type ExemplarSeries struct {
	Labels    model.Labels
	Exemplars []model.Exemplar
}

// maxExemplars bounds one read.
const maxExemplars = 10000

// SelectExemplars reads the exemplars of the series matching ms in
// [mint, maxt], oldest first, including those not flushed yet.
func (s *Store) SelectExemplars(ctx context.Context, mint, maxt int64, ms []*promql.Matcher) ([]ExemplarSeries, error) {
	found, err := s.FindSeries(ctx, ms, time.UnixMilli(mint).Add(-24*time.Hour))
	if err != nil || len(found) == 0 {
		return nil, err
	}
	ids := make([]int64, len(found))
	byID := make(map[int64]int, len(found))
	out := make([]ExemplarSeries, len(found))
	for i, f := range found {
		ids[i] = f.ID
		byID[f.ID] = i
		out[i].Labels = f.Labels
	}
	n := 0
	add := func(id, t int64, v float64, raw []byte) {
		i, ok := byID[id]
		if !ok || n >= maxExemplars {
			return
		}
		var m map[string]string
		if json.Unmarshal(raw, &m) != nil {
			return
		}
		out[i].Exemplars = append(out[i].Exemplars, model.Exemplar{Labels: model.FromMap(m), T: t, V: v})
		n++
	}
	rows, err := s.DB.Query(ctx, `SELECT series_id, ts_ms, value, labels FROM obs_exemplars WHERE series_id = ANY($1) AND ts_ms BETWEEN $2 AND $3 ORDER BY ts_ms LIMIT $4`,
		ids, mint, maxt, maxExemplars)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, t int64
		var v float64
		var raw []byte
		if err := rows.Scan(&id, &t, &v, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		add(id, t, v, raw)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	for _, e := range s.exemp {
		if e.t >= mint && e.t <= maxt {
			add(e.id, e.t, e.v, e.labels)
		}
	}
	s.mu.Unlock()
	res := out[:0]
	for _, es := range out {
		if len(es.Exemplars) > 0 {
			sort.SliceStable(es.Exemplars, func(a, b int) bool { return es.Exemplars[a].T < es.Exemplars[b].T })
			res = append(res, es)
		}
	}
	return res, nil
}
