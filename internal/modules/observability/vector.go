package observability

import (
	"context"
	"math"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/query"
)

// Sample is one series of an instant vector: its labels and value.
type Sample struct {
	Labels map[string]string
	Value  float64
}

// Vector evaluates a PromQL expression at one time over WeManageIt's own
// metrics, across every Server, for Core's own use (the Cost view's daily
// usage rollup). It never reaches a person: callers decide who sees what
// they derive from it.
func (m *Module) Vector(ctx context.Context, expr string, at time.Time) ([]Sample, error) {
	if m.Engine == nil {
		return nil, nil
	}
	frames, err := m.Engine.Metrics(ctx, "A", query.MetricQuery{Expr: expr, Instant: true, Start: at, End: at, Scope: promql.Scope{All: true}})
	if err != nil {
		return nil, err
	}
	return samples(frames), nil
}

// samples reads the last value of every number field of instant frames.
func samples(frames []model.Frame) []Sample {
	var out []Sample
	for _, f := range frames {
		for _, fd := range f.Fields {
			if fd.Type != model.FieldNumber || len(fd.Values) == 0 {
				continue
			}
			v, ok := number(fd.Values[len(fd.Values)-1])
			if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			out = append(out, Sample{Labels: fd.Labels, Value: v})
		}
	}
	return out
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case *float64:
		if x != nil {
			return *x, true
		}
	case float32:
		return float64(x), true
	case int64:
		return float64(x), true
	case int:
		return float64(x), true
	}
	return 0, false
}
