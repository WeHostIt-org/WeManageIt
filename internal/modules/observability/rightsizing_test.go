package observability

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"wemanageit/internal/modules/rightsizing"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
)

// TestRightSizingQueries: right-sizing's expressions read what agents send,
// through the real engine and store.
func TestRightSizingQueries(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	ctx := context.Background()
	rs, err := rightsizing.New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	rs.Vector = func(ctx context.Context, expr string, at time.Time) ([]rightsizing.Sample, error) {
		list, err := m.Vector(ctx, expr, at)
		out := []rightsizing.Sample{}
		for _, s := range list {
			out = append(out, rightsizing.Sample{Labels: s.Labels, Value: s.Value})
		}
		return out, err
	}
	rs.Range = func(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]rightsizing.Points, error) {
		list, err := m.Range(ctx, expr, start, end, step)
		out := []rightsizing.Points{}
		for _, p := range list {
			out = append(out, rightsizing.Points{Labels: p.Labels, Values: p.Values})
		}
		return out, err
	}
	const minutes = 5
	const steps = 12 * 24 * 14
	end := time.Now().Truncate(time.Minute)
	var batch ingest.Batch
	add := func(name string, value func(i int) float64, kv ...string) {
		l := map[string]string{"__name__": name}
		for i := 0; i < len(kv); i += 2 {
			l[kv[i]] = kv[i+1]
		}
		s := model.Series{Labels: model.FromMap(l)}
		for i := range steps {
			s.Samples = append(s.Samples, model.Sample{T: end.Add(-time.Duration(steps-1-i) * minutes * time.Minute).UnixMilli(), V: value(i)})
		}
		batch.Series = append(batch.Series, s)
	}
	is := func(v float64) func(int) float64 { return func(int) float64 { return v } }
	// grows is a counter that rises by perSecond.
	grows := func(perSecond float64) func(int) float64 {
		return func(i int) float64 { return float64(i) * minutes * 60 * perSecond }
	}
	const gib = 1 << 30
	for _, cpu := range []string{"0", "1", "2", "3"} {
		add("node_cpu_seconds_total", grows(.8), "cpu", cpu, "mode", "idle")
		add("node_cpu_seconds_total", grows(.15), "cpu", cpu, "mode", "user")
		add("node_cpu_seconds_total", grows(.05), "cpu", cpu, "mode", "system")
	}
	add("node_memory_MemTotal_bytes", is(16*gib))
	add("node_memory_MemAvailable_bytes", is(13*gib))
	add("node_uname_info", is(1), "machine", "x86_64", "release", "6.8.0")
	web := []string{"name", "shop-web-1", "image", "example/web:1", "container_label_com_docker_compose_project", "shop", "container_label_com_docker_compose_service", "web"}
	add("container_cpu_usage_seconds_total", grows(.4), web...)
	add("container_memory_working_set_bytes", is(gib/4), web...)
	add("container_spec_memory_limit_bytes", is(gib), web...)
	add("container_spec_cpu_quota", is(50_000), web...)
	add("container_spec_cpu_period", is(100_000), web...)
	add("container_cpu_cfs_periods_total", grows(10), web...)
	add("container_cpu_cfs_throttled_periods_total", grows(2), web...)
	add("container_oom_events_total", func(i int) float64 { return float64(i / 2000) }, web...)
	add("wmi_container_restarts_total", is(4), web...)
	add("container_cpu_usage_seconds_total", grows(.01), "name", "cache")
	add("container_memory_working_set_bytes", is(gib/16), "name", "cache")
	if err := m.write(ctx, ingest.Sender{Environment: envA, Source: "agent", Agent: envA}, batch); err != nil {
		t.Fatal(err)
	}
	if err := rs.Compute(ctx); err != nil {
		t.Fatal(err)
	}
	near := func(got, want float64) bool { return got > want*.97 && got < want*1.03 }
	var raw []byte
	var s rightsizing.Server
	if err := db.QueryRow(ctx, `SELECT value FROM rightsizing_items WHERE server_id=$1 AND kind='server'`, envA).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(raw, &s)
	if s.Cores != 4 || s.Machine != "x86_64" || !near(s.CPUUsage.P95, .8) || !near(s.MemoryUsage.P95, 3*gib) || s.Evidence.Confidence != "high" || s.Verdict != "smaller" {
		t.Fatalf("%+v", s)
	}
	got := map[string]rightsizing.Container{}
	rows, err := db.Query(ctx, `SELECT value FROM rightsizing_items WHERE kind='container'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var c rightsizing.Container
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal(raw, &c)
		got[c.Name] = c
	}
	c := got["shop-web-1"]
	if len(got) != 2 || c.Stack != "shop" || c.Service != "web" || !near(c.CPU.Usage.P99, .4) || !near(c.Memory.Usage.Peak, gib/4) {
		t.Fatalf("%+v", got)
	}
	if c.CPU.Limit == nil || *c.CPU.Limit != .5 || c.Memory.Limit == nil || *c.Memory.Limit != gib || c.Throttled == nil || !near(*c.Throttled, 20) ||
		c.OutOfMemory == nil || !near(*c.OutOfMemory, 2) || c.Restarts == nil || *c.Restarts != 0 || c.Evidence.Confidence != "high" {
		t.Fatalf("%+v", c)
	}
	// An agent that sends no limits yet leaves them unknown.
	if c := got["cache"]; c.CPU.Limit != nil || c.Memory.Limit != nil || c.Verdict != "unknown" {
		t.Fatalf("%+v", c)
	}
}
