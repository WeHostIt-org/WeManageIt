package metrics

import (
	"context"
	"strings"
	"testing"
)

// TestWrite writes counters, histograms and collected samples in the
// Prometheus text format: one HELP and TYPE per family, families in name
// order, cumulative buckets with +Inf, _sum and _count, and escaped labels.
func TestWrite(t *testing.T) {
	r := New()
	c := r.Counter("wmi_test_total", "Things counted.", "kind")
	c.Inc("a")
	c.Add(2, "a")
	c.Inc(`b"\` + "\n")
	c.Add(-5, "a") // ignored: counters never go down
	h := r.Histogram("wmi_test_seconds", "Durations.", []float64{1, 0.1}, "route")
	h.Observe(0.05, "GET /x")
	h.Observe(0.5, "GET /x")
	h.Observe(5, "GET /x")
	r.Collect(func(context.Context) []Sample {
		return []Sample{
			{Name: "wmi_gauge", Help: "A gauge.\nTwo lines.", Labels: []string{"x", "1"}, Value: 3},
			{Name: "wmi_gauge", Labels: []string{"x", "2"}, Value: 4.5},
			{Name: "bad name", Value: 1},
		}
	})
	var b strings.Builder
	if err := r.Write(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	want := `# HELP wmi_gauge A gauge.\nTwo lines.
# TYPE wmi_gauge gauge
wmi_gauge{x="1"} 3
wmi_gauge{x="2"} 4.5
# HELP wmi_test_seconds Durations.
# TYPE wmi_test_seconds histogram
wmi_test_seconds_bucket{route="GET /x",le="0.1"} 1
wmi_test_seconds_bucket{route="GET /x",le="1"} 2
wmi_test_seconds_bucket{route="GET /x",le="+Inf"} 3
wmi_test_seconds_sum{route="GET /x"} 5.55
wmi_test_seconds_count{route="GET /x"} 3
# HELP wmi_test_total Things counted.
# TYPE wmi_test_total counter
wmi_test_total{kind="a"} 3
wmi_test_total{kind="b\"\\\n"} 1
`
	if b.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", b.String(), want)
	}
}

// TestSeriesLimit folds label combinations beyond MaxSeries into "other",
// so an unbounded label cannot grow memory without bound.
func TestSeriesLimit(t *testing.T) {
	r := New()
	c := r.Counter("wmi_many_total", "Many.", "id")
	for i := range MaxSeries + 50 {
		c.Inc(strings.Repeat("x", i%7) + string(rune('a'+i%26)) + strings.Repeat("y", i/26))
	}
	var b strings.Builder
	r.Write(context.Background(), &b)
	if n := strings.Count(b.String(), "\nwmi_many_total{"); n != MaxSeries+1 {
		t.Fatalf("%d series", n)
	}
	if !strings.Contains(b.String(), `wmi_many_total{id="other"} 50`) {
		t.Fatal("no other series")
	}
}

// TestRuntime reports the Go runtime under the client library's names.
func TestRuntime(t *testing.T) {
	names := map[string]bool{}
	for _, s := range Runtime(context.Background()) {
		names[s.Name] = true
	}
	for _, n := range []string{"go_goroutines", "go_memstats_alloc_bytes", "go_gc_cycles_total", "process_start_time_seconds"} {
		if !names[n] {
			t.Fatalf("missing %s in %v", n, names)
		}
	}
}

// A collector's histogram samples form one family under the base name.
func TestCollectedHistogram(t *testing.T) {
	r := New()
	r.Collect(func(context.Context) []Sample {
		return []Sample{
			{Name: "x_seconds_bucket", Help: "X.", Kind: "histogram", Labels: []string{"le", "1"}, Value: 1},
			{Name: "x_seconds_bucket", Help: "X.", Kind: "histogram", Labels: []string{"le", "+Inf"}, Value: 2},
			{Name: "x_seconds_sum", Help: "X.", Kind: "histogram", Value: 3.5},
			{Name: "x_seconds_count", Help: "X.", Kind: "histogram", Value: 2},
		}
	})
	var b strings.Builder
	if err := r.Write(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	want := "# HELP x_seconds X.\n# TYPE x_seconds histogram\nx_seconds_bucket{le=\"1\"} 1\nx_seconds_bucket{le=\"+Inf\"} 2\nx_seconds_sum 3.5\nx_seconds_count 2\n"
	if !strings.Contains(b.String(), want) {
		t.Fatalf("got\n%s", b.String())
	}
}
