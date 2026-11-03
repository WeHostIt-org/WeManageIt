package query

import (
	"context"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/pgstore"
	"wemanageit/internal/telemetry/promql"
)

// Exemplars reads the exemplars of every series selector in a PromQL
// expression, like Prometheus' query_exemplars: the expression is not
// evaluated, its selectors are, within the caller's scope. Exemplars live
// in the Postgres store only (an external metrics engine keeps its own).
func (e *Engine) Exemplars(ctx context.Context, expr string, scope promql.Scope, start, end time.Time) ([]pgstore.ExemplarSeries, error) {
	x, err := promql.Parse(expr)
	if err != nil {
		return nil, err
	}
	if err := promql.Restrict(x, scope); err != nil {
		return nil, err
	}
	if e.Store == nil {
		return nil, nil
	}
	if mb, _, _ := e.backends(); mb != nil {
		return nil, nil
	}
	var out []pgstore.ExemplarSeries
	seen := map[string]bool{}
	for _, vs := range promql.Selectors(x) {
		ss, err := e.Store.SelectExemplars(ctx, start.UnixMilli(), end.UnixMilli(), vs.Matchers)
		if err != nil {
			return nil, err
		}
		for _, s := range ss {
			if k := s.Labels.Key(); !seen[k] {
				seen[k] = true
				out = append(out, s)
			}
		}
	}
	return out, nil
}

// ExemplarFrame is exemplars as a frame the time series panel draws as
// points: Time, Value, the series labels and each exemplar label (trace_id
// links to the trace).
func ExemplarFrame(refID string, ss []pgstore.ExemplarSeries) model.Frame {
	names := []string{}
	have := map[string]bool{}
	for _, s := range ss {
		for _, e := range s.Exemplars {
			for _, l := range e.Labels {
				if !have[l.Name] {
					have[l.Name] = true
					names = append(names, l.Name)
				}
			}
		}
	}
	cols := append([]string{"Time", "Value", "series"}, names...)
	types := []model.FieldType{model.FieldTime, model.FieldNumber, model.FieldString}
	for range names {
		types = append(types, model.FieldString)
	}
	var rows [][]any
	for _, s := range ss {
		series := s.Labels.String()
		for _, e := range s.Exemplars {
			row := []any{e.T, model.Num(e.V), series}
			for _, n := range names {
				row = append(row, e.Labels.Get(n))
			}
			rows = append(rows, row)
		}
	}
	f := model.TableFrame(refID, cols, types, rows)
	f.Name = "exemplar"
	f.Meta.Type = "exemplar"
	return f
}
