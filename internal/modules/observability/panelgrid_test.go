package observability

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestPanelGrid covers what the comparison with Grafana
// (docs/GRAFANA-COMPARISON.md) found: a panel's points lie on multiples of
// its step wherever its range begins, so a refresh does not move them, and
// $__rate_interval follows the query's own smallest step.
func TestPanelGrid(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	private, _ := mux(m)
	ask := func(from, to time.Time, interval string) (sent string, times []float64) {
		t.Helper()
		body := map[string]any{"from": from.Format(time.RFC3339), "to": to.Format(time.RFC3339), "panels": []map[string]any{{"id": "p", "maxDataPoints": 1000, "intervalMs": 15000,
			"queries": []map[string]any{{"refId": "A", "expr": "sum(count_over_time(node_load1[$__rate_interval])) * 0 + $__interval_ms", "interval": interval}}}}}
		w := call(t, private, "POST", "/api/observe/query", body, adminUser, nil)
		var res QueryResult
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		a := res.Panels["p"].Results["A"]
		if a.Error != "" || len(a.Frames) != 1 || len(a.Frames[0].Fields) != 2 {
			t.Fatalf("%s", w.Body)
		}
		for _, v := range a.Frames[0].Fields[0].Values {
			times = append(times, v.(float64))
		}
		return a.Frames[0].Meta.ExecutedQuery, times
	}
	now := time.Now().Truncate(time.Second)
	for _, c := range []struct{ interval, rate, every string }{
		{"", "[1m]", "15000"},
		{"5m", "[20m]", "300000"},
		{"$__interval", "[1m]", "15000"},
	} {
		seen := map[float64]bool{}
		for shift := range 3 {
			to := now.Add(time.Duration(shift) * time.Second)
			sent, times := ask(to.Add(-50*time.Minute), to, c.interval)
			if !strings.Contains(sent, c.rate) || !strings.HasSuffix(sent, c.every) {
				t.Errorf("interval %q ran %s, want %s every %s ms", c.interval, sent, c.rate, c.every)
			}
			step := 15000
			if c.interval == "5m" {
				step = 300000
			}
			for _, at := range times {
				if int64(at)%int64(step) != 0 {
					t.Fatalf("interval %q: a point at %v is not on the grid", c.interval, time.UnixMilli(int64(at)))
				}
				seen[at] = true
			}
		}
		if len(seen) == 0 {
			t.Errorf("interval %q: no points", c.interval)
		}
	}
}
