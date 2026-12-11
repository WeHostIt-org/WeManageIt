package secanalytics

import (
	"testing"
	"time"
)

// TestRetentionSettings keeps each kind of data for its own period, administrators
// only, within bounds, and follows the event store by default.
func TestRetentionSettings(t *testing.T) {
	f := newFixture(t)
	var v RetentionView
	f.admin("GET", "/api/detections/retention", nil, &v)
	if v.DetectionDays != 0 || v.FileChangeDays != 0 || v.SecretFindingDays != 0 || v.AssessmentHistoryDays != 365 || v.ReportDays != 365 || v.EventDays != 90 || v.FullAddressDays == 0 {
		t.Fatalf("defaults %+v", v)
	}
	for _, who := range [][2]string{{"op-1", "operator"}, {"reader-a1", "viewer"}} {
		if code, _ := f.call(who[0], who[1], "GET", "/api/detections/retention", nil); code != 403 {
			t.Fatalf("read by %s: %d", who[0], code)
		}
		if code, _ := f.call(who[0], who[1], "PUT", "/api/detections/retention", v.RetentionSettings); code != 403 {
			t.Fatalf("save by %s: %d", who[0], code)
		}
	}
	for _, bad := range []RetentionSettings{{DetectionDays: 3}, {FileChangeDays: 731}, {SecretFindingDays: -1}, {AssessmentHistoryDays: 10}, {ReportDays: 2000}} {
		if code, _ := f.call("admin-1", "admin", "PUT", "/api/detections/retention", bad); code != 400 {
			t.Fatalf("%+v: %d", bad, code)
		}
	}

	day := 24 * time.Hour
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := f.m.DB.Exec(f.ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Ten days old: kept while every kind follows the 90-day event store.
	old := f.now.Add(-10 * day)
	exec(`INSERT INTO sec_detections(rule_id,rule_version,source,severity,group_key,first_at,last_at,detected_at,updated_at,count,open)
 SELECT id,1,'events','low','closed',$1,$1,$1,$1,1,false FROM sec_rules ORDER BY name LIMIT 1`, old)
	exec(`INSERT INTO sec_detections(rule_id,rule_version,source,severity,group_key,first_at,last_at,detected_at,updated_at,count,open)
 SELECT id,1,'events','low','open',$1,$1,$1,$1,1,true FROM sec_rules ORDER BY name LIMIT 1`, old)
	exec(`INSERT INTO fim_changes(environment_id,path,kind,change,category,detected_at) VALUES($1,'/etc/x','file','modified','config',$2)`, f.envA, old)
	exec(`INSERT INTO sec_reports(id,kind,days,at) VALUES(gen_random_uuid(),'digest',7,$1)`, f.now.Add(-40*day))
	exec(`INSERT INTO sec_assess_history(environment_id,day,score) VALUES($1,$2::date,80)`, f.envA, f.now.Add(-40*day).Format("2006-01-02"))
	exec(`INSERT INTO sec_secret_findings(environment_id,env_key,kind,fingerprint,first_at,last_at,updated_at,status) VALUES($1::uuid,$2,'password','x',$3,$3,$3,'resolved')`, f.envA, f.envA, old)
	count := func(table string) int {
		var n int
		if err := f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := f.m.Upkeep(f.ctx); err != nil {
		t.Fatal(err)
	}
	for table, want := range map[string]int{"sec_detections": 2, "fim_changes": 1, "sec_reports": 1, "sec_assess_history": 1, "sec_secret_findings": 1} {
		if n := count(table); n != want {
			t.Fatalf("%s kept %d, want %d", table, n, want)
		}
	}
	in := RetentionSettings{DetectionDays: 7, FileChangeDays: 7, SecretFindingDays: 7, AssessmentHistoryDays: 30, ReportDays: 30, Version: v.Version}
	f.admin("PUT", "/api/detections/retention", in, &v)
	if v.Version != 1 || v.DetectionDays != 7 {
		t.Fatalf("saved %+v", v)
	}
	if code, _ := f.call("admin-1", "admin", "PUT", "/api/detections/retention", in); code != 409 {
		t.Fatalf("stale save: %d", code)
	}
	if err := f.m.Upkeep(f.ctx); err != nil {
		t.Fatal(err)
	}
	// The open hit stays; every other old row is gone.
	for table, want := range map[string]int{"sec_detections": 1, "fim_changes": 0, "sec_reports": 0, "sec_assess_history": 0, "sec_secret_findings": 0} {
		if n := count(table); n != want {
			t.Fatalf("%s kept %d, want %d", table, n, want)
		}
	}
	var audited int
	if err := f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='security.retention'`).Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("audit %d %v", audited, err)
	}
	// A value edited out of bounds by hand falls back to the defaults.
	exec(`UPDATE settings SET value='{"detectionDays":1,"version":4}' WHERE key=$1`, retentionKey)
	s, err := f.m.retentionSettings(f.ctx, f.m.DB)
	if err != nil || s.DetectionDays != 0 || s.ReportDays != 365 || s.Version != 4 {
		t.Fatalf("out of bounds %+v %v", s, err)
	}
}
