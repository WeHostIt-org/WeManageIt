package secanalytics

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/behave"
)

// scanCorpus writes a synthetic port scan of web-1 (30 ports from one
// address in a minute) and an hour of ordinary traffic from db-1.
func scanCorpus(t *testing.T, f *fixture, at time.Time, source string) {
	t.Helper()
	for p := 1; p <= 30; p++ {
		if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO sec_flows(environment_id,at,direction,proto,remote,port,connections,bytes_in)
 VALUES($1,$2,'in','tcp',$3::inet,$4,1,60) ON CONFLICT DO NOTHING`, f.envA, at.Add(time.Duration(p)*time.Second), source, 1000+p); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 6 {
		if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO sec_flows(environment_id,at,direction,proto,remote,port,connections,bytes_out)
 VALUES($1,$2,'out','tcp','192.0.2.80',443,3,4000) ON CONFLICT DO NOTHING`, f.envB, at.Add(time.Duration(i)*7*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
}

// TestBehaviourPass runs the detectors over a synthetic corpus in Core:
// one finding per key, kept on a second pass, alerts once, scoped to the
// Servers a person may read, closed findings stay closed, exclusions and
// switched-off detectors find nothing, and old findings lose their
// addresses.
func TestBehaviourPass(t *testing.T) {
	f := newFixture(t)
	scanCorpus(t, f, f.now.Add(-30*time.Minute), "198.51.100.99")
	if err := f.m.BehaviourOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	var v BehaviourView
	f.admin("GET", "/api/detections/behaviour", nil, &v)
	if len(v.Findings) != 1 || v.Findings[0].Finding.Detector != "scanning" || v.Findings[0].EnvironmentID != f.envA || v.Findings[0].Server != "web-1" {
		t.Fatalf("findings %+v", v.Findings)
	}
	if v.Findings[0].Finding.Severity != behave.Medium || !v.Findings[0].Finding.Capped || v.Findings[0].Finding.Evidence != nil {
		t.Fatalf("scan finding must be capped at medium and the list leaves evidence out: %+v", v.Findings[0].Finding)
	}
	if v.LastRun == nil || v.LastRun.Error != "" || v.Warmup != 7 || len(v.Detectors) != len(behave.Detectors) {
		t.Fatalf("view %+v", v)
	}
	if len(f.raised) != 1 || !strings.HasPrefix(f.raised[0].Key, "behaviour:") || f.raised[0].EnvironmentID != f.envA {
		t.Fatalf("alerts %+v", f.raised)
	}
	id := v.Findings[0].ID

	// A second pass over the same window updates the same finding.
	f.advance(time.Minute)
	if err := f.m.BehaviourOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	var b BehaviourFinding
	f.admin("GET", "/api/detections/behaviour/"+id, nil, &b)
	if b.Seen != 2 || len(b.Finding.Evidence) == 0 || len(f.raised) != 1 {
		t.Fatalf("second pass: seen %d, evidence %d, alerts %d", b.Seen, len(b.Finding.Evidence), len(f.raised))
	}

	// Scope: reader-a reads web-1; nobody else but administrators.
	if code, body := f.call("reader-a1", "viewer", "GET", "/api/detections/behaviour", nil); code != 200 || !strings.Contains(string(body), id) {
		t.Fatalf("reader of web-1: %d", code)
	}
	if code, body := f.call("reader-b1", "viewer", "GET", "/api/detections/behaviour", nil); code != 200 || strings.Contains(string(body), id) {
		t.Fatalf("reader of nothing sees the finding: %d", code)
	}
	if code, _ := f.call("reader-b1", "viewer", "GET", "/api/detections/behaviour/"+id, nil); code != 404 {
		t.Fatalf("reader of nothing reads the finding: %d", code)
	}

	// Exports carry the schema version.
	code, raw := f.call("admin-1", "admin", "GET", "/api/detections/behaviour/"+id+"/export", nil)
	var exp map[string]any
	if code != 200 || json.Unmarshal(raw, &exp) != nil || exp["schema_version"] == nil {
		t.Fatalf("json export %d %.200s", code, raw)
	}
	if code, raw = f.call("admin-1", "admin", "GET", "/api/detections/behaviour/"+id+"/export?format=csv", nil); code != 200 || !strings.Contains(string(raw), "198.51.100.99") {
		t.Fatalf("csv export %d %.200s", code, raw)
	}

	// Closing needs the Detection Rules right; a false positive stays closed.
	if code, _ := f.call("reader-a1", "viewer", "POST", "/api/detections/behaviour/"+id+"/close", map[string]any{"falsePositive": true}); code != 403 {
		t.Fatalf("viewer closed a finding: %d", code)
	}
	if code, _ := f.call("admin-1", "admin", "POST", "/api/detections/behaviour/"+id+"/close", map[string]any{"falsePositive": true, "note": "Our own scanner"}); code != 200 {
		t.Fatalf("close %d", code)
	}
	f.advance(time.Minute)
	scanCorpus(t, f, f.now.Add(-5*time.Minute), "198.51.100.99")
	if err := f.m.BehaviourOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.admin("GET", "/api/detections/behaviour/"+id, nil, &b)
	if b.Open || !b.FalsePositive {
		t.Fatalf("a false positive opened again: %+v", b)
	}

	// Settings: administrators only, validated, versioned.
	var s BehaviourSettings
	f.admin("GET", "/api/detections/behaviour/settings", nil, &s)
	if !s.Enabled || s.BaselineDays != 14 || s.Detectors["dns-rare-tld"].On || !s.Detectors["scanning"].On {
		t.Fatalf("defaults %+v", s)
	}
	if code, _ := f.call("op-1", "operator", "PUT", "/api/detections/behaviour/settings", s); code != 403 {
		t.Fatalf("operator saved settings: %d", code)
	}
	for _, bad := range []func(*BehaviourSettings){
		func(x *BehaviourSettings) { x.BaselineDays = 3 },
		func(x *BehaviourSettings) { x.WindowHours = 500 },
		func(x *BehaviourSettings) { x.AlertSeverity = "critical" },
		func(x *BehaviourSettings) { x.ExcludeNetworks = []string{"not a network"} },
		func(x *BehaviourSettings) { x.ExcludeServers = []string{"aaaaaaaa-aaaa-aaaa-zzzz-zzzzzzzzzzzz"} },
		func(x *BehaviourSettings) { x.Detectors = map[string]DetectorSetting{"no-such": {On: true}} },
	} {
		x := s
		x.Detectors = map[string]DetectorSetting{}
		for k, d := range s.Detectors {
			x.Detectors[k] = d
		}
		bad(&x)
		if code, _ := f.call("admin-1", "admin", "PUT", "/api/detections/behaviour/settings", x); code != 400 {
			t.Fatalf("bad settings %+v: %d", x, code)
		}
	}
	s.ExcludeNetworks = []string{"203.0.113.0/24"}
	f.admin("PUT", "/api/detections/behaviour/settings", s, &s)
	if code, _ := f.call("admin-1", "admin", "PUT", "/api/detections/behaviour/settings", BehaviourSettings{Enabled: true, WindowHours: 24, BaselineDays: 14, AlertSeverity: "medium"}); code != 409 {
		t.Fatalf("stale version saved: %d", code)
	}

	// An excluded network finds nothing.
	f.advance(time.Minute)
	scanCorpus(t, f, f.now.Add(-4*time.Minute), "203.0.113.7")
	if err := f.m.BehaviourOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_behaviour_findings WHERE subject='203.0.113.7'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("excluded network found %d (%v)", n, err)
	}
	// A detector switched off, or on for another group only, finds nothing.
	groupTable(t, f, "6f1c2d3e-4b5a-4c6d-8e7f-9a0b1c2d3e4f", f.envB)
	sc := s.Detectors["scanning"]
	sc.Groups = []string{"6f1c2d3e-4b5a-4c6d-8e7f-9a0b1c2d3e4f"}
	s.Detectors["scanning"] = sc
	f.admin("PUT", "/api/detections/behaviour/settings", s, &s)
	f.advance(time.Minute)
	scanCorpus(t, f, f.now.Add(-3*time.Minute), "198.51.100.44")
	if err := f.m.BehaviourOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_behaviour_findings WHERE subject='198.51.100.44'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("scanning outside its groups found %d (%v)", n, err)
	}

	// Past the full-address period the addresses are cut and the evidence
	// dropped; past retention the finding goes.
	if _, err := f.m.DB.Exec(f.ctx, `UPDATE sec_behaviour_findings SET last_at=$1,updated_at=$1`, f.now.Add(-60*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := f.m.Upkeep(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.admin("GET", "/api/detections/behaviour/"+id, nil, &b)
	if !b.Truncated || len(b.Finding.Evidence) != 0 {
		t.Fatalf("not truncated: %+v", b)
	}
	if err := f.m.DB.QueryRow(f.ctx, `SELECT subject FROM sec_behaviour_findings WHERE id::text=$1`, id).Scan(&b.Note); err != nil || b.Note != "198.51.100.0/24" {
		t.Fatalf("subject %q (%v)", b.Note, err)
	}
	// Past retention closed findings go; open ones stay, as detection hits do.
	if _, err := f.m.DB.Exec(f.ctx, `UPDATE sec_behaviour_findings SET updated_at=$1`, f.now.Add(-400*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var open int
	_ = f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_behaviour_findings WHERE open`).Scan(&open)
	if err := f.m.Upkeep(f.ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM sec_behaviour_findings`).Scan(&n); err != nil || n != open {
		t.Fatalf("kept %d past retention, %d open (%v)", n, open, err)
	}
}

// groupTable makes a one-Server environment group (the fixture has no
// fleet module).
func groupTable(t *testing.T, f *fixture, id, env string) {
	t.Helper()
	if _, err := f.m.DB.Exec(f.ctx, `CREATE TABLE IF NOT EXISTS fleet_groups(id uuid PRIMARY KEY,kind text NOT NULL,environment_ids uuid[] NOT NULL DEFAULT '{}',match_tags text[] NOT NULL DEFAULT '{}',match_mode text NOT NULL DEFAULT 'any');
ALTER TABLE environments ADD COLUMN IF NOT EXISTS tags text[] NOT NULL DEFAULT '{}'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO fleet_groups(id,kind,environment_ids) VALUES($1,'environment',ARRAY[$2::uuid]) ON CONFLICT DO NOTHING`, id, env); err != nil {
		t.Fatal(err)
	}
}

// TestFlowReplay is read-only, scoped and bounded.
func TestFlowReplay(t *testing.T) {
	f := newFixture(t)
	scanCorpus(t, f, f.now.Add(-30*time.Minute), "198.51.100.99")
	var r FlowReplay
	f.admin("GET", "/api/hunt/flow-replay?server="+f.envA, nil, &r)
	peers := 0
	for _, s := range r.Slots {
		if len(s.Peers) > 25 {
			t.Fatalf("slot over 25 peers: %d", len(s.Peers))
		}
		peers += len(s.Peers)
	}
	if peers == 0 || r.SlotMins < 1 {
		t.Fatalf("replay %+v", r)
	}
	f.admin("GET", "/api/hunt/flow-replay?server="+f.envA+"&peer=192.0.2.80", nil, &r)
	if len(r.Slots) != 0 {
		t.Fatalf("peer filter: %+v", r.Slots)
	}
	if code, _ := f.call("reader-a1", "viewer", "GET", "/api/hunt/flow-replay?server="+f.envB, nil); code != 404 {
		t.Fatalf("reader of web-1 replayed db-1: %d", code)
	}
	for _, q := range []string{"&peer=not-an-address%27--", "&from=2026-01-01T00:00:00Z&to=2026-02-01T00:00:00Z", "&to=yesterday"} {
		if code, _ := f.call("admin-1", "admin", "GET", "/api/hunt/flow-replay?server="+f.envA+q, nil); code != 400 {
			t.Fatalf("%s: %d", q, code)
		}
	}
}
