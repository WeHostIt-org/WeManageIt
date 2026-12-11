package secanalytics

import (
	"fmt"
	"net/netip"
	"testing"
	"time"
)

// budget fails a test past its budget, or logs under the race detector,
// which slows everything several times.
func budget(t *testing.T, what string, took, limit time.Duration) {
	t.Helper()
	t.Logf("%s took %v (budget %v)", what, took, limit)
	if took > limit && !raceEnabled {
		t.Errorf("%s took %v, over its %v budget", what, took, limit)
	}
}

func perfRecords(n int) []*Record {
	recs := make([]*Record, n)
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	actions := []string{"block", "allow", "auth_failed", "challenge"}
	for i := range recs {
		recs[i] = &Record{Key: fmt.Sprint(i), At: base.Add(time.Duration(i) * 10 * time.Millisecond), Env: fmt.Sprint("env-", i%20), Weight: 1, F: map[string]any{
			"source": "pangolin", "action": actions[i%4], "srcIp": netip.AddrFrom4([4]byte{203, 0, byte(i / 256 % 256), byte(i % 256)}),
			"port": int64(i % 1024), "path": fmt.Sprint("/api/v1/items/", i%500), "userAgent": "Mozilla/5.0", "geo": "NL"}}
	}
	return recs
}

// TestEvaluationBudget: one rule of each kind evaluates 100,000 records
// within 500 ms.
func TestEvaluationBudget(t *testing.T) {
	recs := perfRecords(100000)
	match, _ := compile(Definition{Source: "events", Where: `action in ("block", "challenge") and (path startswith "/api/v1/items/4" or userAgent like "*curl*") and not srcIp in (10.0.0.0/8)`, GroupBy: []string{"srcIp"}})
	thr, _ := compile(Definition{Source: "events", Kind: "threshold", Where: `action = "auth_failed"`, GroupBy: []string{"srcIp"}, WindowMinutes: 60,
		Thresholds: []Threshold{{Min: 3}, {Min: 2, Distinct: "port"}}})
	nv, _ := compile(Definition{Source: "events", Kind: "new_value", Where: `action = "allow"`, NewFields: []string{"srcIp", "port"}})
	start := time.Now()
	h1 := match.evalMatch(recs)
	h2 := thr.evalThreshold(recs, recs[0].At, recs[len(recs)-1].At.Add(time.Second))
	seen := map[string]bool{}
	h3 := nv.evalNewValue(recs, func(k string) bool { s := seen[k]; seen[k] = true; return s })
	budget(t, fmt.Sprintf("Evaluating 100,000 records with three rules (%d, %d, %d hits)", len(h1), len(h2), len(h3)), time.Since(start), 500*time.Millisecond)
}

// TestParseBudget: the largest allowed condition parses and compiles in
// 20 ms.
func TestParseBudget(t *testing.T) {
	src := `action = "block"`
	for len(src) < maxQueryBytes-60 {
		src += ` or path startswith "/x` + fmt.Sprint(len(src)) + `"`
	}
	start := time.Now()
	if _, _, err := CompileText("events", src); err != nil {
		t.Fatal(err)
	}
	budget(t, "Parsing a 4 KiB condition", time.Since(start), 20*time.Millisecond)
}

// TestRuleTestBudget: testing a threshold rule over 24 hours of 100,000
// stored events takes at most 5 seconds.
func TestRuleTestBudget(t *testing.T) {
	f := newFixture(t)
	// Written straight to the table: Ingest would sample a burst this size.
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO sec_events(at,source,action,src_ip,port,proto,environment_id,weight)
 SELECT $1::timestamptz - i * interval '800 milliseconds', 'pangolin', CASE WHEN i%2=0 THEN 'block' ELSE 'auth_failed' END,
  ('203.0.' || (i/256%256) || '.' || (i%256))::inet, i%1024, 'tcp', CASE WHEN i%2=0 THEN $2::uuid ELSE $3::uuid END, 1
 FROM generate_series(0, 99999) i`, f.now, f.envA, f.envB); err != nil {
		t.Fatal(err)
	}
	def := Definition{Source: "events", Kind: "threshold", Where: `source = "pangolin" and action = "auth_failed"`, GroupBy: []string{"srcIp"}, WindowMinutes: 60, Thresholds: []Threshold{{Min: 1}}}
	start := time.Now()
	var res TestResult
	f.admin("POST", "/api/detections/test", TestInput{Definition: def, Hours: 24}, &res)
	budget(t, fmt.Sprintf("Testing a rule over 24 hours (%d records read, %d hits)", res.Scanned, res.TotalHits), time.Since(start), 5*time.Second)
	if res.Scanned < 40000 {
		t.Fatalf("read %d records", res.Scanned)
	}
	// One engine run over the same backlog.
	f.rule(RuleInput{Name: "Perf", Severity: "low", Status: "enabled", Definition: def})
	start = time.Now()
	f.run()
	budget(t, "One engine run over a fresh rule", time.Since(start), 5*time.Second)
}
