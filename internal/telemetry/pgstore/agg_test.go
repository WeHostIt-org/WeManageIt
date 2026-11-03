package pgstore

import (
	"context"
	"math"
	"testing"
	"time"

	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

// TestRollupAggregates: reads over rolled-up ranges can ask for each
// bucket's minimum, maximum, sum or count instead of its last value.
func TestRollupAggregates(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	now := base.Add(5 * time.Hour)
	st := New(db)
	st.Now = func() time.Time { return now }
	if err := st.Load(ctx); err != nil {
		t.Fatal(err)
	}
	// Four hours every 15 s: 20 samples per 5-minute bucket, a sawtooth
	// shifted up by 100 each bucket.
	s := model.Series{Labels: labels("__name__", "load", "host", "a")}
	type agg struct{ min, max, sum, count, last float64 }
	want := make([]agg, 48)
	for i := 0; i < 4*3600/15; i++ {
		v := float64(i%7) + float64(i/20)*100
		s.Samples = append(s.Samples, model.Sample{T: base.UnixMilli() + int64(i)*15000, V: v})
		b := &want[i/20]
		if b.count == 0 || v < b.min {
			b.min = v
		}
		b.max = math.Max(b.max, v)
		b.sum += v
		b.count++
		b.last = v
	}
	if err := st.Write(ctx, ingest.Sender{Source: "test"}, ingest.Batch{Series: []model.Series{s}}); err != nil {
		t.Fatal(err)
	}
	if err := st.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Compact(ctx); err != nil {
		t.Fatal(err)
	}
	ms := []*promql.Matcher{promql.MustMatcher(promql.MatchEqual, "__name__", "load")}
	old := Retention{Raw: time.Hour, FiveMin: 90 * 24 * time.Hour, Hour: 400 * 24 * time.Hour}
	for name, pick := range map[string]func(agg) float64{
		"":              func(a agg) float64 { return a.last },
		promql.AggMin:   func(a agg) float64 { return a.min },
		promql.AggMax:   func(a agg) float64 { return a.max },
		promql.AggSum:   func(a agg) float64 { return a.sum },
		promql.AggCount: func(a agg) float64 { return a.count },
	} {
		got, err := st.SelectAggWith(ctx, base.UnixMilli(), now.UnixMilli(), ms, old, 0, name)
		if err != nil || len(got) != 1 || len(got[0].Samples) != 48 {
			t.Fatalf("agg %q: %+v %v", name, got, err)
		}
		for k, p := range got[0].Samples {
			if p.V != pick(want[k]) {
				t.Errorf("agg %q bucket %d = %v, want %v", name, k, p.V, pick(want[k]))
				break
			}
		}
	}
	if _, err := st.SelectAggWith(ctx, base.UnixMilli(), now.UnixMilli(), ms, old, 0, "median"); err == nil {
		t.Error("unknown aggregate accepted")
	}
	// Raw reads (recent ranges) count each sample once.
	recent := Retention{Raw: 400 * 24 * time.Hour, FiveMin: 400 * 24 * time.Hour, Hour: 400 * 24 * time.Hour}
	got, err := st.SelectAggWith(ctx, base.UnixMilli(), base.Add(10*time.Minute).UnixMilli(), ms, recent, 0, promql.AggCount)
	if err != nil || len(got) != 1 {
		t.Fatalf("raw count: %v", err)
	}
	for _, p := range got[0].Samples {
		if p.V != 1 {
			t.Fatalf("raw sample counted %v", p.V)
		}
	}
}

// TestSelectExemplars: exemplars are read back for matching series, before
// and after they are flushed.
func TestSelectExemplars(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	st := New(db)
	if err := st.Load(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	ss := []model.Series{
		{Labels: labels("__name__", "lat_bucket", "le", "0.5"), Samples: []model.Sample{{T: now - 2000, V: 1}, {T: now - 1000, V: 2}}},
		{Labels: labels("__name__", "other"), Samples: []model.Sample{{T: now - 1000, V: 1}}},
	}
	ex := map[int][]model.Exemplar{
		0: {{Labels: labels("trace_id", "t2"), T: now - 1000, V: 0.3}, {Labels: labels("trace_id", "t1"), T: now - 2000, V: 0.2}},
		1: {{Labels: labels("trace_id", "x"), T: now - 1000, V: 9}},
	}
	if err := st.Write(ctx, ingest.Sender{Source: "test"}, ingest.Batch{Series: ss, Exemplars: ex}); err != nil {
		t.Fatal(err)
	}
	ms := []*promql.Matcher{promql.MustMatcher(promql.MatchEqual, "__name__", "lat_bucket")}
	for _, flush := range []bool{false, true} {
		if flush {
			if err := st.Flush(ctx); err != nil {
				t.Fatal(err)
			}
		}
		got, err := st.SelectExemplars(ctx, now-time.Minute.Milliseconds(), now, ms)
		if err != nil || len(got) != 1 || len(got[0].Exemplars) != 2 {
			t.Fatalf("flushed=%v: %+v %v", flush, got, err)
		}
		if got[0].Exemplars[0].Labels.Get("trace_id") != "t1" || got[0].Exemplars[1].V != 0.3 {
			t.Errorf("flushed=%v: not in time order: %+v", flush, got[0].Exemplars)
		}
		// Outside the range nothing comes back.
		if got, _ := st.SelectExemplars(ctx, now-time.Hour.Milliseconds(), now-time.Minute.Milliseconds(), ms); len(got) != 0 && len(got[0].Exemplars) != 0 {
			t.Errorf("flushed=%v: out-of-range exemplars %+v", flush, got)
		}
	}
}
