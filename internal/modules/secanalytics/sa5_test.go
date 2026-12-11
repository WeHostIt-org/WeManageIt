package secanalytics

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
)

// fakeLogs serves lines to the module like Observe would.
func (f *fixture) fakeLogs(lines *[]LogLine) {
	f.m.Logs = func(_ context.Context, envs []string, all bool, from, to time.Time, limit int) ([]LogLine, bool, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var out []LogLine
		for _, l := range *lines {
			ok := all && l.Env == ""
			for _, e := range envs {
				ok = ok || e == l.Env
			}
			if ok && !l.At.Before(from) && (to.IsZero() || l.At.Before(to)) {
				out = append(out, l)
			}
		}
		more := len(out) > limit
		if more {
			out = out[:limit]
		}
		return out, more, nil
	}
}

// TestHunt runs hunts in the reader's scope, with facets, the period
// before, exports and the audit trail kept for administrators.
func TestHunt(t *testing.T) {
	f := newFixture(t)
	var events []any
	for i := 0; i < 6; i++ {
		f.ingest("crowdsec", f.failure(f.envA, "203.0.113.9", time.Duration(i+1)*time.Minute))
	}
	f.ingest("crowdsec", f.failure(f.envB, "198.51.100.7", time.Minute), f.failure(f.envA, "203.0.113.10", 2*time.Minute))
	f.ingest("crowdsec", f.failure(f.envA, "203.0.113.9", 30*time.Hour))
	_ = events

	run := func(user, role string, in HuntRun) (int, HuntResult) {
		code, b := f.call(user, role, "POST", "/api/hunt/run", in)
		var r HuntResult
		if code == 200 {
			if err := json.Unmarshal(b, &r); err != nil {
				t.Fatal(err)
			}
		} else {
			t.Logf("%s: %d %s", user, code, b)
		}
		return code, r
	}
	code, all := run("admin-1", "admin", HuntRun{Source: "events", Where: `action = "auth_failed"`, Compare: true, Facets: []string{"srcIp"}})
	if csvCell("=1+1") != "'=1+1" || csvCell("-2") != "'-2" || csvCell("web-1") != "web-1" {
		t.Fatal("csv cells are not guarded against formulas")
	}
	if code != 200 || all.Matched != 8 || all.PreviousMatched != 1 || len(all.Buckets) != huntBuckets || !all.Compared {
		t.Fatalf("admin hunt %d %+v", code, all)
	}
	if fc := all.Facets[0]; fc.Field != "srcIp" || fc.Values[0].Value != "203.0.113.9" || fc.Values[0].Count != 6 {
		t.Fatalf("facet %+v", fc)
	}
	// A reader of web-1 sees only web-1.
	_, mine := run("reader-a1", "viewer", HuntRun{Source: "events", Where: `srcIp = "198.51.100.7"`})
	if mine.Matched != 0 {
		t.Fatalf("reader saw another Server: %+v", mine.Records)
	}
	_, mine = run("reader-a1", "viewer", HuntRun{Source: "events"})
	for _, r := range mine.Records {
		if r.EnvironmentID != f.envA {
			t.Fatalf("reader saw %s", r.EnvironmentID)
		}
	}
	if code, _ := run("reader-a1", "viewer", HuntRun{Source: "events", Server: f.envB}); code != 404 {
		t.Fatalf("unreadable Server: %d", code)
	}
	if code, _ := run("reader-a1", "viewer", HuntRun{Source: "audit"}); code != 403 {
		t.Fatalf("audit for a viewer: %d", code)
	}
	if code, _ := run("admin-1", "admin", HuntRun{Source: "events", Where: "nonsense = = ="}); code != 400 {
		t.Fatalf("bad condition: %d", code)
	}
	if code, _ := run("admin-1", "admin", HuntRun{Source: "events", Hours: 500}); code != 400 {
		t.Fatalf("500 hours: %d", code)
	}
	if code, _ := run("admin-1", "admin", HuntRun{Source: "logs"}); code != 409 {
		t.Fatalf("logs without Observe: %d", code)
	}
	// All hunt slots taken: the next one waits its turn.
	for i := 0; i < maxHunts; i++ {
		f.m.hunts <- struct{}{}
	}
	if code, _ := run("admin-1", "admin", HuntRun{Source: "events"}); code != 429 {
		t.Fatalf("busy: %d", code)
	}
	for i := 0; i < maxHunts; i++ {
		<-f.m.hunts
	}

	code, b := f.call("admin-1", "admin", "POST", "/api/hunt/export?format=csv", HuntRun{Source: "events"})
	if code != 200 || !strings.HasPrefix(string(b), "at,server,") || strings.Count(string(b), "\n") != 9 {
		t.Fatalf("csv %d %s", code, b)
	}
	code, b = f.call("reader-a1", "viewer", "POST", "/api/hunt/export?format=json", HuntRun{Source: "events"})
	if code != 200 || strings.Contains(string(b), "198.51.100.7") {
		t.Fatalf("json export %d %s", code, b)
	}
}

// TestHuntQueries keeps queries per person; sharing needs the Detection
// Rules right, and only the owner or an administrator changes one.
func TestHuntQueries(t *testing.T) {
	f := newFixture(t)
	in := HuntQueryInput{Name: "Failed Logins", Source: "events", Where: `action = "auth_failed"`, Hours: 24, Facets: []string{"srcIp"}}
	code, b := f.call("op-1", "operator", "POST", "/api/hunt/queries", in)
	if code != 201 {
		t.Fatalf("create %d %s", code, b)
	}
	var q HuntQuery
	_ = json.Unmarshal(b, &q)
	in.Shared = true
	if code, _ := f.call("op-1", "operator", "POST", "/api/hunt/queries", in); code != 403 {
		t.Fatalf("shared without the right: %d", code)
	}
	f.rights["op-1"] = true
	code, b = f.call("op-1", "operator", "POST", "/api/hunt/queries", in)
	if code != 201 {
		t.Fatalf("shared %d %s", code, b)
	}
	var shared HuntQuery
	_ = json.Unmarshal(b, &shared)
	var list []HuntQuery
	code, b = f.call("reader-a1", "viewer", "GET", "/api/hunt/queries", nil)
	_ = json.Unmarshal(b, &list)
	if code != 200 || len(list) != 1 || list[0].ID != shared.ID || list[0].CanEdit || list[0].Mine {
		t.Fatalf("reader list %d %s", code, b)
	}
	if code, _ := f.call("reader-a1", "viewer", "DELETE", "/api/hunt/queries/"+shared.ID, nil); code != 403 {
		t.Fatalf("delete another's query: %d", code)
	}
	if code, _ := f.call("reader-a1", "viewer", "DELETE", "/api/hunt/queries/"+q.ID, nil); code != 404 {
		t.Fatalf("delete an unshared query: %d", code)
	}
	// Keeping it shared needs no right; a stale version is refused.
	delete(f.rights, "op-1")
	in.Name, in.Version = "Failed Logins (All)", shared.Version
	code, b = f.call("op-1", "operator", "PUT", "/api/hunt/queries/"+shared.ID, in)
	if code != 200 {
		t.Fatalf("save %d %s", code, b)
	}
	if code, _ := f.call("op-1", "operator", "PUT", "/api/hunt/queries/"+shared.ID, in); code != 409 {
		t.Fatalf("stale save: %d", code)
	}
	if code, _ := f.call("admin-1", "admin", "DELETE", "/api/hunt/queries/"+shared.ID, nil); code != 204 {
		t.Fatalf("admin delete: %d", code)
	}
	in.Source, in.Where, in.Shared = "audit", "", false
	if code, _ := f.call("op-1", "operator", "POST", "/api/hunt/queries", in); code != 403 {
		t.Fatalf("audit query by an operator: %d", code)
	}
}

// TestCoverage maps the rules' ATT&CK tags to the matrix.
func TestCoverage(t *testing.T) {
	f := newFixture(t)
	var c Coverage
	f.admin("GET", "/api/detections/coverage", nil, &c)
	if c.Totals.Covered != 0 || c.Totals.Drafted == 0 || c.Totals.Techniques < 60 {
		t.Fatalf("starter drafts %+v", c.Totals)
	}
	r := f.rule(RuleInput{Name: "Elevation", Severity: "high", Tags: []string{"attack.t1548.003", "attack.t9999"}, Definition: Definition{Source: "events", Kind: "match", Where: `action = "auth_failed"`}})
	f.admin("POST", "/api/detections/rules/"+r.ID+"/status", StatusInput{Status: "enabled", Version: r.Version}, &r)
	f.admin("GET", "/api/detections/coverage", nil, &c)
	var elev, other *CoverageTechnique
	for _, ta := range c.Tactics {
		for i, te := range ta.Techniques {
			if te.ID == "T1548" && ta.Name == "Privilege Escalation" {
				elev = &ta.Techniques[i]
			}
		}
	}
	for i := range c.Other {
		if c.Other[i].ID == "T9999" {
			other = &c.Other[i]
		}
	}
	if elev == nil || elev.Status != "covered" || elev.Enabled != 1 || other == nil {
		t.Fatalf("coverage %+v %+v", elev, c.Other)
	}
	if !strings.Contains(fmt.Sprint(elev.Rules), "T1548.003") {
		t.Fatalf("sub-technique tag %+v", elev.Rules)
	}
}

// TestSecretScanning records secrets seen in logs without their values,
// alerts within the day's cap, keeps findings to readable Servers and lets
// triagers close them.
func TestSecretScanning(t *testing.T) {
	f := newFixture(t)
	var lines []LogLine
	f.fakeLogs(&lines)
	add := func(env, key, body string) {
		f.mu.Lock()
		lines = append(lines, LogLine{At: f.now.Add(-time.Second), Env: env, Key: key, Body: body, Labels: map[string]string{"container": "api"}})
		f.mu.Unlock()
	}
	add(f.envA, "a1", "boot with DB_PASSWORD=hunter2hunter ok")
	add(f.envA, "a2", "aws key AKIAIOSFODNN7EXAMPLE loaded")
	add(f.envB, "b1", "token ghp_aBcDeFgHiJkLmNoPqRsTuVwXyZ0123456789 set")
	add(f.envB, "b2", "nothing to see")

	// Off by default: nothing is read.
	if err := f.m.ScanSecretsOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	var s SecretSettings
	f.admin("GET", "/api/secret-scanning/settings", nil, &s)
	if s.Enabled || s.MaskAtIngest || s.AlertsPerDay != 20 {
		t.Fatalf("defaults %+v", s)
	}
	if code, _ := f.call("op-1", "operator", "PUT", "/api/secret-scanning/settings", s); code != 403 {
		t.Fatalf("settings by an operator: %d", code)
	}
	s.Enabled, s.AlertsPerDay = true, 2
	f.admin("PUT", "/api/secret-scanning/settings", s, &s)
	if err := f.m.ScanSecretsOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	if f.m.secrets.found != 3 || !strings.Contains(f.m.secrets.note, "the most the settings allow") {
		t.Fatalf("first scan %+v", f.m.secrets)
	}
	// The same lines read again add nothing.
	if err := f.m.ScanSecretsOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	var all []SecretFinding
	f.admin("GET", "/api/secret-scanning/findings", nil, &all)
	if len(all) != 3 {
		t.Fatalf("findings %+v", all)
	}
	raw, _ := json.Marshal(all)
	for _, v := range []string{"hunter2hunter", "AKIAIOSFODNN7EXAMPLE", "ghp_aBcD"} {
		if strings.Contains(string(raw), v) {
			t.Fatalf("a secret is in the findings: %s", raw)
		}
	}
	f.mu.Lock()
	raisedN := len(f.raised)
	for _, e := range f.raised {
		if e.Type != alerts.SecuritySecretLeak || strings.Contains(e.Message, "hunter2") {
			t.Errorf("alert %+v", e)
		}
	}
	f.mu.Unlock()
	if raisedN != 2 {
		t.Fatalf("alerts past the cap: %d", raisedN)
	}
	var o SecretOverview
	f.admin("GET", "/api/secret-scanning", nil, &o)
	if o.Open != 3 || o.Scan.LastRunAt == nil || len(o.ByKind) != 3 {
		t.Fatalf("overview %+v", o)
	}

	// A reader of web-1 sees web-1's findings only.
	code, b := f.call("reader-a1", "viewer", "GET", "/api/secret-scanning/findings", nil)
	var mine []SecretFinding
	_ = json.Unmarshal(b, &mine)
	if code != 200 || len(mine) != 2 {
		t.Fatalf("reader findings %d %s", code, b)
	}
	var onB SecretFinding
	for _, x := range all {
		if x.EnvironmentID == f.envB {
			onB = x
		}
	}
	path := fmt.Sprintf("/api/secret-scanning/findings/%d/status", onB.ID)
	if code, _ := f.call("reader-a1", "viewer", "POST", path, SecretStatusInput{Status: "resolved"}); code != 403 {
		t.Fatalf("viewer triage: %d", code)
	}
	f.rights["reader-a1|security.analyze"] = true
	if code, _ := f.call("reader-a1", "viewer", "POST", path, SecretStatusInput{Status: "resolved"}); code != 404 {
		t.Fatalf("triage on an unreadable Server: %d", code)
	}
	if code, b := f.call("admin-1", "admin", "POST", path, SecretStatusInput{Status: "resolved", Note: "rotated, old was DB_PASSWORD=hunter2hunter"}); code != 200 || strings.Contains(string(b), "hunter2hunter") {
		t.Fatalf("resolve %d %s", code, b)
	}
	// Seen again after it was resolved: open again.
	add(f.envB, "b3", "token ghp_aBcDeFgHiJkLmNoPqRsTuVwXyZ0123456789 again")
	f.advance(time.Minute)
	if err := f.m.ScanSecretsOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.admin("GET", "/api/secret-scanning/findings?status=open", nil, &all)
	if len(all) != 3 {
		t.Fatalf("reopened %+v", all)
	}

	// Masking at ingest keeps the fingerprint, so the scanner still counts
	// the same secret.
	if got := f.m.MaskLog(f.ctx, "AKIAIOSFODNN7EXAMPLE"); got != "AKIAIOSFODNN7EXAMPLE" {
		t.Fatalf("masked while off: %s", got)
	}
	s.MaskAtIngest = true
	f.admin("PUT", "/api/secret-scanning/settings", s, &s)
	masked := f.m.MaskLog(f.ctx, "aws key AKIAIOSFODNN7EXAMPLE loaded")
	if strings.Contains(masked, "AKIA") || !strings.Contains(masked, "[redacted:cloud_key:") {
		t.Fatalf("masked %q", masked)
	}
	add(f.envA, "a3", masked)
	f.advance(time.Minute)
	if err := f.m.ScanSecretsOnce(f.ctx); err != nil {
		t.Fatal(err)
	}
	f.admin("GET", "/api/secret-scanning/findings?kind=cloud_key", nil, &all)
	if len(all) != 1 || all[0].Count != 2 {
		t.Fatalf("masked line not matched to its finding: %+v", all)
	}

	// Upkeep truncates addresses in old excerpts.
	if _, err := f.m.DB.Exec(f.ctx, `UPDATE sec_secret_findings SET excerpt='from 203.0.113.77 [redacted]', last_at=$1`, f.now.Add(-60*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	p, err := f.m.periods(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.m.secretUpkeep(f.ctx, p); err != nil {
		t.Fatal(err)
	}
	f.admin("GET", "/api/secret-scanning/findings?status=all", nil, &all)
	for _, x := range all {
		if strings.Contains(x.Excerpt, "203.0.113.77") || !x.Truncated {
			t.Fatalf("excerpt kept the address: %+v", x)
		}
	}
}

// TestSecurityDigest builds the digest in the reader's scope and sends it
// on schedule.
func TestSecurityDigest(t *testing.T) {
	f := newFixture(t)
	r := f.rule(RuleInput{Name: "Failures", Severity: "high", Definition: Definition{Source: "events", Kind: "match", Where: `action = "auth_failed"`}})
	f.admin("POST", "/api/detections/rules/"+r.ID+"/status", StatusInput{Status: "enabled", Version: r.Version}, &r)
	f.run()
	f.ingest("crowdsec", f.failure(f.envA, "203.0.113.9", time.Second), f.failure(f.envB, "198.51.100.7", time.Second))
	f.advance(time.Minute)
	f.run()
	var d SecurityDigest
	f.admin("GET", "/api/security-reports/digest?days=7", nil, &d)
	if d.Hits.Total != 2 || len(d.TopRules) != 1 || d.TopRules[0].Name != "Failures" || d.Vulnerabilities != nil {
		t.Fatalf("admin digest %+v", d)
	}
	code, b := f.call("reader-a1", "viewer", "GET", "/api/security-reports/digest", nil)
	_ = json.Unmarshal(b, &d)
	if code != 200 || d.Hits.Total != 1 {
		t.Fatalf("reader digest %d %s", code, b)
	}
	code, b = f.call("reader-a1", "viewer", "GET", "/api/security-reports/digest?format=md", nil)
	if code != 200 || !strings.Contains(string(b), "# Security Digest, Last 7 Days") || !strings.Contains(string(b), "| Failures | High | 1 | 0 |") {
		t.Fatalf("markdown %d %s", code, b)
	}
	code, b = f.call("admin-1", "admin", "GET", "/api/security-reports/digest?format=csv&days=30", nil)
	if code != 200 || !strings.HasPrefix(string(b), "section,metric,value") {
		t.Fatalf("csv %d %s", code, b)
	}
	if code, _ := f.call("admin-1", "admin", "GET", "/api/security-reports/digest?days=9", nil); code != 400 {
		t.Fatalf("9 days: %d", code)
	}

	var sent []string
	f.m.Notify = func(_ context.Context, key, title, message string) error {
		sent = append(sent, title+"\n"+message)
		return nil
	}
	if code, _ := f.call("op-1", "operator", "POST", "/api/security-reports/send", SendInput{Days: 7}); code != 403 {
		t.Fatalf("send by an operator: %d", code)
	}
	if code, b := f.call("admin-1", "admin", "POST", "/api/security-reports/send", SendInput{Days: 7}); code != 200 || len(sent) != 1 || !strings.Contains(sent[0], "2 hits") {
		t.Fatalf("send %d %s %v", code, b, sent)
	}
	if code, _ := f.call("admin-1", "admin", "POST", "/api/security-reports/send", SendInput{Days: 7}); code != 429 {
		t.Fatalf("second send in a minute: %d", code)
	}

	// The weekly digest is off by default, then sent once on its day.
	f.m.reportDue(f.ctx)
	if len(sent) != 1 {
		t.Fatal("sent without a schedule")
	}
	var rs ReportSettings
	f.admin("GET", "/api/security-reports/settings", nil, &rs)
	rs.Weekly, rs.Day, rs.Hour, rs.Timezone = true, int(f.now.Weekday()), 0, "UTC"
	f.admin("PUT", "/api/security-reports/settings", rs, &rs)
	f.m.reportDue(f.ctx)
	f.m.reportDue(f.ctx)
	if len(sent) != 2 {
		t.Fatalf("weekly sends %d", len(sent))
	}
	var del []ReportDelivery
	f.admin("GET", "/api/security-reports/deliveries", nil, &del)
	if len(del) != 2 || (del[0].Actor != "schedule" && del[1].Actor != "schedule") {
		t.Fatalf("deliveries %+v", del)
	}
}

func TestWeeklyDue(t *testing.T) {
	mon := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	s := ReportSettings{Weekly: true, Day: 1, Hour: 8, Timezone: "UTC"}
	last := mon.Add(-7 * 24 * time.Hour)
	recent := mon.Add(-time.Hour)
	for _, c := range []struct {
		s    ReportSettings
		now  time.Time
		last *time.Time
		want bool
	}{
		{s, mon, nil, true},
		{s, mon, &last, true},
		{s, mon, &recent, false},
		{s, mon.Add(-2 * time.Hour), nil, false},
		{s, mon.Add(24 * time.Hour), nil, false},
		{ReportSettings{Weekly: true, Day: 1, Hour: 8, Timezone: "Pacific/Auckland"}, mon.Add(11 * time.Hour), nil, false},
		{ReportSettings{Weekly: true, Day: 1, Hour: 8, Timezone: "Pacific/Auckland"}, mon.Add(-6 * time.Hour), nil, true},
		{ReportSettings{Day: 1, Hour: 8, Timezone: "UTC"}, mon, nil, false},
	} {
		if got := weeklyDue(c.s, c.now, c.last); got != c.want {
			t.Errorf("%+v at %s: %v", c.s, c.now, got)
		}
	}
}
