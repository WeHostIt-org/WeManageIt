package secanalytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/compliance"
	"wemanageit/internal/platform"
)

// fakeAssessor stands in for the compliance module: each run records the
// packs asked for, and results come from a table the test fills.
type fakeAssessor struct {
	mu      sync.Mutex
	runs    [][]string
	results map[string][]compliance.PackCheck
	fail    error
	waivers []compliance.AssessmentWaiverInput
}

func (a *fakeAssessor) AssessServer(_ context.Context, _ string, packs []string, out io.Writer) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.runs = append(a.runs, packs)
	fmt.Fprintln(out, "assessed")
	return a.fail
}

func (a *fakeAssessor) PackResults(_ context.Context, _ string, packs []string) ([]compliance.PackResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []compliance.PackResult{}
	for _, p := range packs {
		checks := a.results[p]
		if checks == nil {
			checks = []compliance.PackCheck{}
		}
		out = append(out, compliance.PackResult{Pack: p, Name: p, Status: "done", Checks: checks})
	}
	return out, nil
}

func (a *fakeAssessor) RequestAssessmentWaiver(_ *http.Request, in compliance.AssessmentWaiverInput) (compliance.Waiver, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if in.Reason == "" {
		return compliance.Waiver{}, errors.New("A waiver needs a reason of up to 4000 characters")
	}
	a.waivers = append(a.waivers, in)
	return compliance.Waiver{ID: platform.ID(), Status: "active", Reason: in.Reason}, nil
}

func (a *fakeAssessor) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.runs)
}

func assessFixture(t *testing.T) (*fixture, *fakeAssessor) {
	f := newFixture(t)
	a := &fakeAssessor{results: map[string][]compliance.PackCheck{
		"sca-ssh": {
			{Check: "linux.ssh.password-auth", Severity: "high", Status: "fail", FindingState: "open"},
			{Check: "linux.ssh.ciphers", Severity: "medium", Status: "pass"},
			{Check: "linux.ssh.kex", Severity: "medium", Status: "fail", FindingState: "waived"},
			{Check: "linux.ssh.log-level", Severity: "low", Status: "na"},
		},
		"sca-audit": {
			{Check: "linux.audit.identity", Severity: "medium", Status: "error", Evidence: map[string]any{"error": "The agent is too old to collect audit; upgrade it"}},
			{Check: "linux.audit.auditd", Severity: "critical", Status: "fail", FindingState: "open"},
		},
	}}
	f.m.Assess = a
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO host_management(environment_id,enabled) VALUES($1,true)`, f.envA); err != nil {
		t.Fatal(err)
	}
	return f, a
}

// TestAssessTally: the score is Compliance's effective score, weighted by
// severity, with waived failures and checks that do not apply left out.
func TestAssessTally(t *testing.T) {
	tl := tally([]compliance.PackResult{{Checks: []compliance.PackCheck{
		{Severity: "high", Status: "fail"}, {Severity: "medium", Status: "pass"}, {Severity: "medium", Status: "fail", FindingState: "waived"},
		{Severity: "low", Status: "na"}, {Severity: "critical", Status: "warn"}, {Severity: "medium", Status: "error"},
	}}})
	if tl.Passed != 1 || tl.Failed != 2 || tl.Waived != 1 || tl.Errors != 1 || tl.NotApplicable != 1 || tl.FailedCritical != 1 || tl.FailedHigh != 1 {
		t.Fatalf("%+v", tl)
	}
	// 3 of 3+5+10.
	if tl.Score == nil || *tl.Score != 16.7 {
		t.Fatalf("score %v", tl.Score)
	}
	if empty := tally(nil); empty.Score != nil {
		t.Fatal("nothing counted has no score")
	}
}

// TestRankServer: known exploited vulnerabilities and P1s weigh most, an
// open high exposure finding multiplies, and nothing known is unknown.
func TestRankServer(t *testing.T) {
	r := ServerRisk{}
	rankServer(&r)
	if r.Level != "unknown" || r.Rank != 0 || r.Reasons == nil {
		t.Fatalf("%+v", r)
	}
	r = ServerRisk{Vulns: &VulnCounts{KEV: 1, P1: 2, P2: 1}, Config: &Tally{FailedCritical: 1}, Exposure: ExposureCounts{Open: 2, High: 1}}
	rankServer(&r)
	// (25 + 20 + 3 + 10) × 1.5 = 87.
	if r.Rank != 87 || r.Level != "act-now" || len(r.Reasons) != 5 {
		t.Fatalf("%+v", r)
	}
	r = ServerRisk{Vulns: &VulnCounts{P1: 9, P2: 9, KEV: 3, Overdue: 9}, Config: &Tally{FailedCritical: 5}, Exposure: ExposureCounts{High: 1}}
	rankServer(&r)
	if r.Rank != 100 {
		t.Fatalf("capped rank %d", r.Rank)
	}
	r = ServerRisk{Vulns: &VulnCounts{P2: 2}, Config: &Tally{FailedHigh: 1}, Exposure: ExposureCounts{Open: 1}}
	rankServer(&r)
	// (6 + 5) × 1.25 = 13.75.
	if r.Rank != 14 || r.Level != "watch" {
		t.Fatalf("%+v", r)
	}
}

// TestAssessConfig: off by default, the right or an administrator turns it
// on, only on a Server managed through its agent, with version checks and
// an audit entry; a viewer without the right is refused.
func TestAssessConfig(t *testing.T) {
	f, _ := assessFixture(t)
	var c AssessConfig
	f.admin("GET", "/api/environments/"+f.envA+"/assessment", nil, &c)
	if c.Enabled || c.EveryHours != 24 || len(c.Packs) != 0 || c.Version != 0 {
		t.Fatalf("default %+v", c)
	}
	c.Enabled, c.Packs = true, []string{"sca-ssh", "sca-audit", "sca-ssh"}
	if code, b := f.call("viewer-1", "viewer", "PUT", "/api/environments/"+f.envA+"/assessment", c); code != 403 {
		t.Fatalf("viewer %d %s", code, b)
	}
	f.rights["op-1|"+AssessRight] = true
	// The right alone does not reach a Server its holder may not change.
	f.rights["holder-1|"+AssessRight] = true
	for _, req := range [][2]string{{"PUT", "/api/environments/" + f.envA + "/assessment"}, {"POST", "/api/environments/" + f.envA + "/assessment/run"}} {
		if code, b := f.call("holder-1", "viewer", req[0], req[1], c); code != 403 || !strings.Contains(string(b), "write access") {
			t.Fatalf("%s %s with the right but without write access: %d %s", req[0], req[1], code, b)
		}
	}
	code, b := f.call("op-1", "operator", "PUT", "/api/environments/"+f.envA+"/assessment", c)
	if code != 200 {
		t.Fatalf("with the right %d %s", code, b)
	}
	_ = json.Unmarshal(b, &c)
	if c.Version != 1 || strings.Join(c.Packs, ",") != "sca-audit,sca-ssh" || c.UpdatedBy != "op-1" {
		t.Fatalf("saved %+v", c)
	}
	// Stale version, unknown pack, bad interval, Server without an agent.
	stale := c
	stale.Version = 0
	if code, _ := f.call("op-1", "operator", "PUT", "/api/environments/"+f.envA+"/assessment", stale); code != 409 {
		t.Fatalf("stale %d", code)
	}
	bad := c
	bad.Packs = []string{"sca-nope"}
	if code, _ := f.call("op-1", "operator", "PUT", "/api/environments/"+f.envA+"/assessment", bad); code != 400 {
		t.Fatalf("unknown pack %d", code)
	}
	bad = c
	bad.EveryHours = 500
	if code, _ := f.call("op-1", "operator", "PUT", "/api/environments/"+f.envA+"/assessment", bad); code != 400 {
		t.Fatalf("interval %d", code)
	}
	if code, _ := f.call("admin-1", "admin", "PUT", "/api/environments/"+f.envB+"/assessment", AssessConfig{Enabled: true}); code != 409 {
		t.Fatalf("no host management %d", code)
	}
	// A body over the limit is refused.
	if code, _ := f.call("admin-1", "admin", "PUT", "/api/environments/"+f.envA+"/assessment", []byte(`{"packs":["`+strings.Repeat("x", 9<<10)+`"]}`)); code != 400 {
		t.Fatalf("large body %d", code)
	}
	var audits int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='assessment.configure'`).Scan(&audits)
	if audits != 1 {
		t.Fatalf("%d audit entries", audits)
	}
}

// TestAssessRun: a run asks for the chosen packs, records the summary and
// the day's score; the kill switch and a Server turned off refuse it.
func TestAssessRun(t *testing.T) {
	f, a := assessFixture(t)
	if code, _ := f.call("admin-1", "admin", "POST", "/api/environments/"+f.envA+"/assessment/run", nil); code != 409 {
		t.Fatalf("off %d", code)
	}
	f.admin("PUT", "/api/environments/"+f.envA+"/assessment", AssessConfig{Enabled: true, Packs: []string{"sca-ssh", "sca-audit"}}, &AssessConfig{})
	tl, err := f.m.assessOne(f.ctx, f.envA)
	if err != nil {
		t.Fatal(err)
	}
	if a.count() != 1 || strings.Join(a.runs[0], ",") != "sca-audit,sca-ssh" {
		t.Fatalf("runs %v", a.runs)
	}
	if tl.Failed != 2 || tl.Waived != 1 || tl.Errors != 1 || tl.FailedCritical != 1 {
		t.Fatalf("%+v", tl)
	}
	var o AssessOverview
	f.admin("GET", "/api/assessments", nil, &o)
	if len(o.Servers) != 2 || !o.Available || !o.CanRun || !o.CanSettings || len(o.Packs) != len(compliance.AssessmentPacks) {
		t.Fatalf("overview %+v", o)
	}
	s := o.Servers[1]
	if s.Name != "web-1" || s.State != "partial" || s.Score == nil || s.Failed != 2 || s.CheckedAt == nil {
		t.Fatalf("server %+v", s)
	}
	var res AssessResults
	f.admin("GET", "/api/environments/"+f.envA+"/assessment/results", nil, &res)
	if len(res.Packs) != 2 || len(res.History) != 1 || res.History[0].Failed != 2 {
		t.Fatalf("results %+v", res)
	}
	// The kill switch stops runs by hand and on schedule.
	var st AssessSettings
	f.admin("GET", "/api/assessments/settings", nil, &st)
	st.Stopped = true
	f.admin("PUT", "/api/assessments/settings", st, &st)
	if code, _ := f.call("admin-1", "admin", "POST", "/api/environments/"+f.envA+"/assessment/run", nil); code != 409 {
		t.Fatalf("stopped %d", code)
	}
	f.advance(48 * time.Hour)
	f.m.assessDue(f.ctx)
	time.Sleep(50 * time.Millisecond)
	if a.count() != 1 {
		t.Fatal("a stopped installation assessed a Server")
	}
	if code, _ := f.call("op-1", "operator", "PUT", "/api/assessments/settings", st); code != 403 {
		t.Fatalf("operator settings %d", code)
	}
	st.Stopped = false
	f.admin("PUT", "/api/assessments/settings", st, &st)
	f.m.assessDue(f.ctx)
	deadline := time.Now().Add(5 * time.Second)
	for a.count() < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if a.count() != 2 {
		t.Fatal("a due Server was not assessed")
	}
	// A failed run keeps the last results and says why.
	for _, busy := 0, true; busy && time.Now().Before(deadline); _, busy = f.m.assessing.Load(f.envA) {
		time.Sleep(10 * time.Millisecond)
	}
	a.mu.Lock()
	a.fail = errors.New("the agent did not answer")
	a.mu.Unlock()
	if _, err := f.m.assessOne(f.ctx, f.envA); err != nil {
		t.Fatal(err)
	}
	var state, msg string
	f.m.DB.QueryRow(f.ctx, `SELECT state,message FROM sec_assess_hosts WHERE environment_id=$1`, f.envA).Scan(&state, &msg)
	if state != "failed" || !strings.Contains(msg, "did not answer") {
		t.Fatalf("%s %s", state, msg)
	}
}

// TestAssessScope: readers see only the Servers they may read, lists are
// [] when empty, and exceptions go to Compliance only for those Servers.
func TestAssessScope(t *testing.T) {
	f, a := assessFixture(t)
	code, b := f.call("reader-a1", "viewer", "GET", "/api/assessments", nil)
	var o AssessOverview
	if code != 200 || json.Unmarshal(b, &o) != nil || len(o.Servers) != 1 || o.Servers[0].EnvironmentID != f.envA || o.CanRun || o.CanException || o.CanSettings {
		t.Fatalf("reader %d %s", code, b)
	}
	code, b = f.call("nobody", "viewer", "GET", "/api/assessments/risk", nil)
	if code != 200 || strings.TrimSpace(string(b)) != "[]" {
		t.Fatalf("empty risk %d %s", code, b)
	}
	code, b = f.call("nobody", "viewer", "GET", "/api/assessments", nil)
	if code != 200 || !strings.Contains(string(b), `"servers":[]`) {
		t.Fatalf("empty overview %d %s", code, b)
	}
	in := compliance.AssessmentWaiverInput{EnvironmentID: f.envB, Checks: []string{"linux.ssh.password-auth"}, Reason: "Bastion", Kind: "accept", ExpiresAt: f.now.Add(30 * 24 * time.Hour)}
	if code, _ := f.call("viewer-1", "viewer", "POST", "/api/assessments/exceptions", in); code != 403 {
		t.Fatalf("viewer exception %d", code)
	}
	if code, _ := f.call("reader-a1", "operator", "POST", "/api/assessments/exceptions", in); code != 404 {
		t.Fatalf("unreadable Server %d", code)
	}
	in.EnvironmentID = f.envA
	if code, b := f.call("reader-a1", "operator", "POST", "/api/assessments/exceptions", in); code != 201 {
		t.Fatalf("exception %d %s", code, b)
	}
	in.Reason = ""
	if code, _ := f.call("reader-a1", "operator", "POST", "/api/assessments/exceptions", in); code != 400 {
		t.Fatalf("no reason %d", code)
	}
	if len(a.waivers) != 1 {
		t.Fatalf("%d waivers", len(a.waivers))
	}
}

// TestAssessRisk: the risk view joins configuration, vulnerabilities (as
// the reader may see them) and exposure, most at risk first.
func TestAssessRisk(t *testing.T) {
	f, _ := assessFixture(t)
	f.admin("PUT", "/api/environments/"+f.envA+"/assessment", AssessConfig{Enabled: true, Packs: []string{"sca-ssh"}}, &AssessConfig{})
	if _, err := f.m.assessOne(f.ctx, f.envA); err != nil {
		t.Fatal(err)
	}
	scanned := f.now
	f.m.VulnCounts = func(_ context.Context, u platform.User, envs []string) (map[string]VulnCounts, error) {
		out := map[string]VulnCounts{}
		for _, e := range envs {
			if e == f.envB {
				out[e] = VulnCounts{Open: 9, KEV: 1, P1: 3, ScannedAt: &scanned}
			}
		}
		return out, nil
	}
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO sec_exposure_findings(id,environment_id,kind,key,severity,title,first_seen,last_seen) VALUES($1,$2,'unexpected_port','tcp/5432','high','Port 5432 open',now(),now())`,
		platform.ID(), f.envB); err != nil {
		t.Fatal(err)
	}
	var risk []ServerRisk
	f.admin("GET", "/api/assessments/risk", nil, &risk)
	if len(risk) != 2 || risk[0].Name != "db-1" || risk[0].Level != "act-now" || risk[0].Exposure.High != 1 || risk[0].Config != nil {
		t.Fatalf("risk %+v", risk)
	}
	if risk[1].Name != "web-1" || risk[1].Config == nil || risk[1].Vulns != nil || risk[1].Rank != 5 {
		t.Fatalf("web-1 %+v", risk[1])
	}
}
