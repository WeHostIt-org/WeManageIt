package promql

import (
	"context"
	"testing"
	"time"

	"wemanageit/internal/telemetry/model"
)

// rollups serves two 5-minute buckets of one gauge the way the store
// does: the last value by default, or a bucket aggregate when asked.
// Raw values: bucket 1 is 1, 9, 2; bucket 2 is 4, 4, 7, 1.
type rollups struct{ asked []string }

func (r *rollups) Select(ctx context.Context, mint, maxt int64, ms []*Matcher) ([]model.Series, error) {
	return r.SelectAgg(ctx, mint, maxt, ms, "")
}

func (r *rollups) SelectAgg(_ context.Context, mint, maxt int64, ms []*Matcher, agg string) ([]model.Series, error) {
	r.asked = append(r.asked, agg)
	by := map[string][2]float64{"": {2, 1}, AggMin: {1, 1}, AggMax: {9, 7}, AggSum: {12, 16}, AggCount: {3, 4}}
	v := by[agg]
	s := series(`load{host="a"}`, 300_000, 300_000, v[0], v[1])
	return memory{s}.Select(context.Background(), mint, maxt, ms)
}

func TestRangeAggregatesOverRollups(t *testing.T) {
	for q, want := range map[string]float64{
		`max_over_time(load[10m])`:   9,
		`min_over_time(load[10m])`:   1,
		`sum_over_time(load[10m])`:   28,
		`count_over_time(load[10m])`: 7,
		`avg_over_time(load[10m])`:   4,
		`last_over_time(load[10m])`:  1,
	} {
		e, err := Parse(q)
		if err != nil {
			t.Fatal(err)
		}
		r := &rollups{}
		res, err := (&Engine{}).Instant(context.Background(), r, e, (10 * time.Minute).Milliseconds())
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if len(res.Series) != 1 || !near(res.Series[0].Samples[0].V, want) {
			t.Errorf("%s = %v, want %v (asked %q)", q, res.Series, want, r.asked)
		}
	}
	// A subquery's points are evaluated values, never bucket aggregates.
	r := &rollups{}
	e, _ := Parse(`max_over_time((load * 1)[10m:5m])`)
	if _, err := (&Engine{}).Instant(context.Background(), r, e, (10 * time.Minute).Milliseconds()); err != nil {
		t.Fatal(err)
	}
	for _, a := range r.asked {
		if a != "" {
			t.Errorf("subquery asked for %q", a)
		}
	}
}

// TestRangeAggregatesRaw: over a plain Querier (raw samples) count and
// avg count samples, and stale markers are not counted.
func TestRangeAggregatesRaw(t *testing.T) {
	s := series(`load{host="a"}`, 15_000, 15_000, 1, 9, 2, 4, 4, 7, 1)
	s.Samples = append(s.Samples, model.Sample{T: 120_000, V: model.StaleNaN})
	for q, want := range map[string]float64{
		`count_over_time(load[10m])`: 7,
		`avg_over_time(load[10m])`:   4,
		`sum_over_time(load[10m])`:   28,
		`max_over_time(load[10m])`:   9,
	} {
		e, _ := Parse(q)
		res, err := (&Engine{}).Instant(context.Background(), memory{s}, e, (3 * time.Minute).Milliseconds())
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if len(res.Series) != 1 || !near(res.Series[0].Samples[0].V, want) {
			t.Errorf("%s = %v, want %v", q, res.Series, want)
		}
	}
}
