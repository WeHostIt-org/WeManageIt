package databases

import (
	"context"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/telemetry/model"
)

func rate(v float64) *float64 { return &v }

func TestHistoryBatchWritesNumbersOnly(t *testing.T) {
	at := time.Unix(1_800_000_000, 0)
	s := Sample{At: at, OK: true, Engine: "valkey",
		Gauges: map[string]float64{"used_memory": 1024, "memory_used_ratio": 0.5},
		Rates:  map[string]*float64{"evicted_keys": rate(2), "hit_ratio": rate(0.9), "io|client backend|relation": rate(1), "expired_keys": nil},
		Info:   map[string]string{"maxmemory_policy": "noeviction"}}
	b := historyBatch(target{engine: "redis", name: "Cache", container: "cache-1"}, "id-1", s)
	got := map[string]float64{}
	for _, series := range b.Series {
		var name string
		for _, l := range series.Labels {
			if l.Name == model.MetricName {
				name = l.Value
			}
		}
		labels := series.Labels.String()
		if !strings.Contains(labels, `database_id="id-1"`) || !strings.Contains(labels, `database_name="Cache"`) || !strings.Contains(labels, `container="cache-1"`) {
			t.Fatalf("labels %s", labels)
		}
		if strings.Contains(labels, "noeviction") || len(series.Samples) != 1 || series.Samples[0].T != at.UnixMilli() {
			t.Fatalf("series %+v", series)
		}
		got[name] = series.Samples[0].V
	}
	want := map[string]float64{"wmi_valkey_up": 1, "wmi_valkey_used_memory": 1024, "wmi_valkey_memory_used_ratio": 0.5,
		"wmi_valkey_evicted_keys_per_second": 2, "wmi_valkey_hit_ratio": 0.9}
	if len(got) != len(want) {
		t.Fatalf("series %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s = %v, want %v (all %v)", k, got[k], v, got)
		}
	}
	failed := historyBatch(target{engine: "postgres", name: "Orders"}, "id-2", Sample{At: at, Engine: "postgres", Error: "refused"})
	if len(failed.Series) != 1 || failed.Series[0].Samples[0].V != 0 || !strings.Contains(failed.Series[0].Labels.String(), "wmi_postgres_up") {
		t.Fatalf("failed %+v", failed)
	}
}

func TestEvaluateRules(t *testing.T) {
	r := DefaultAlertRules()
	pg := Sample{OK: true, Gauges: map[string]float64{"connections_used_ratio": 0.9, "oldest_idle_in_transaction_seconds": 600,
		"oldest_lock_wait_seconds": 30, "replication_lag_bytes": 0, "xid_age_ratio": 0.8}}
	if firing, _ := evaluate(r, "postgres", pg); len(firing) != 0 {
		t.Fatalf("rules off fire: %+v", firing)
	}
	r.Connections, r.IdleTransaction, r.Blocked, r.Replication, r.XIDAge = true, true, true, true, true
	firing, rules := evaluate(r, "postgres", pg)
	levels := map[string]string{}
	for _, f := range firing {
		levels[f.rule] = f.level
	}
	if len(rules) != 5 || levels["connections"] != "warning" || levels["idle-transaction"] != "warning" || levels["xid-age"] != "critical" ||
		levels["blocked"] != "" || levels["replication"] != "" {
		t.Fatalf("postgres %v", levels)
	}
	pg.Gauges["connections_used_ratio"] = 0.97
	if firing, _ = evaluate(r, "postgres", pg); firing[0].level != "critical" {
		t.Fatalf("connections %+v", firing[0])
	}

	r.Memory, r.RejectedWrites = true, true
	vk := Sample{OK: true, Gauges: map[string]float64{"memory_used_ratio": 0.95}, Info: map[string]string{"maxmemory_policy": "noeviction"},
		Rates: map[string]*float64{"oom_rejections": rate(3)}}
	firing, _ = evaluate(r, "valkey", vk)
	if len(firing) != 2 || firing[0].level != "critical" || !strings.Contains(firing[0].message, "refuses writes") || firing[1].rule != "rejected-writes" {
		t.Fatalf("valkey %+v", firing)
	}
	if (AlertRules{ConnectionsPercent: 0}).check() == "" || DefaultAlertRules().check() != "" {
		t.Fatal("check")
	}
}

// TestStarterAlertFiresAndResolves is the acceptance check: a rule turned
// on raises a database alert for its condition and resolves it once.
func TestStarterAlertFiresAndResolves(t *testing.T) {
	var raised []alerts.Event
	var resolved []string
	m := &Module{
		Raise:      func(_ context.Context, e alerts.Event) error { raised = append(raised, e); return nil },
		Resolve:    func(_ context.Context, key, _ string) error { resolved = append(resolved, key); return nil },
		OpenAlerts: func(context.Context, string) ([]string, error) { return []string{"database:gone:memory"}, nil },
	}
	rules := DefaultAlertRules()
	rules.Memory = true
	m.rules.Store(&rules)
	tgt := target{engine: "valkey", name: "Cache", environmentID: "env-1"}
	full := Sample{OK: true, Gauges: map[string]float64{"memory_used_ratio": 0.85}, Info: map[string]string{"maxmemory_policy": "allkeys-lru"}}
	m.alert(context.Background(), "id-1", tgt, full)
	if len(raised) != 1 {
		t.Fatalf("raised %+v", raised)
	}
	e := raised[0]
	if e.Type != alerts.Database || e.Key != "database:id-1:memory" || e.Level != "warning" || e.ResourceKind != "database" || e.ResourceID != "id-1" ||
		e.EnvironmentID != "env-1" || e.Details["link"] != "#Databases?db=id-1" || !strings.Contains(e.Title, "Cache") || !alerts.KnownType(e.Type) {
		t.Fatalf("event %+v", e)
	}
	full.Gauges["memory_used_ratio"] = 0.3
	m.alert(context.Background(), "id-1", tgt, full)
	m.alert(context.Background(), "id-1", tgt, full)
	if len(resolved) != 1 || resolved[0] != "database:id-1:memory" {
		t.Fatalf("resolved %v", resolved)
	}
	// An alert open for an instance no longer monitored resolves.
	m.resolveGone(context.Background(), map[string]time.Duration{"id-1": time.Second})
	if len(resolved) != 2 || resolved[1] != "database:gone:memory" {
		t.Fatalf("gone %v", resolved)
	}
}
