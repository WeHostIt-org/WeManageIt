package compliance

import (
	"context"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

func assessDB(t *testing.T) (*Module, string) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "compliance_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS module_migrations(module text NOT NULL,version integer NOT NULL,PRIMARY KEY(module,version))`); err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	env := platform.ID()
	if _, err = db.Exec(ctx, `INSERT INTO environments(id,name,endpoint) VALUES($1,'web-1','agent://a1')`, env); err != nil {
		t.Fatal(err)
	}
	return m, env
}

// TestAssessServer runs packs through the agent's facts, stores them as
// compliance scans with findings, reads them back per pack, and takes an
// exception as a waiver that covers the finding.
func TestAssessServer(t *testing.T) {
	m, env := assessDB(t)
	ctx := context.Background()
	var asked []string
	m.Facts = func(_ context.Context, agent string, req agentprotocol.FactsRequest) (agentprotocol.Facts, error) {
		if agent != "a1" {
			t.Errorf("agent %s", agent)
		}
		asked = req.Families
		f := hardened()
		f["sshd"].(map[string]any)["ciphers"] = "aes128-cbc,aes128-ctr"
		f["sshd"].(map[string]any)["authorizedkeyscommanduser"] = "password=hunter2"
		delete(f, "audit")
		return agentprotocol.Facts{Facts: f, Errors: map[string]string{"audit": "unknown fact family"}, AgentVersion: "1.0.0"}, nil
	}
	var out strings.Builder
	if err := m.AssessServer(ctx, env, []string{"sca-ssh", "sca-audit"}, &out); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(asked, "sshd") || !slices.Contains(asked, "audit") || slices.Contains(asked, "docker") {
		t.Fatalf("families %v", asked)
	}
	if err := m.AssessServer(ctx, env, []string{"linux-l1"}, &out); err == nil {
		t.Fatal("a benchmark that is not a pack ran")
	}
	packs, err := m.PackResults(ctx, env, []string{"sca-ssh", "sca-audit"})
	if err != nil {
		t.Fatal(err)
	}
	if len(packs) != 2 || packs[0].Pack != "sca-ssh" || packs[1].Pack != "sca-audit" {
		t.Fatalf("packs %+v", packs)
	}
	var cipher PackCheck
	for _, c := range packs[0].Checks {
		if c.Check == "linux.ssh.ciphers" {
			cipher = c
		}
	}
	if cipher.Status != "fail" || cipher.FindingID == "" || cipher.FindingState != "open" || cipher.Fix == "" || packs[0].ScannedAt == nil {
		t.Fatalf("cipher %+v", cipher)
	}
	b, _ := mustPackOf(packs, "sca-ssh")
	if len(b.Checks) != len(mustPack(t, "sca-ssh").Checks) {
		t.Fatalf("%d checks", len(b.Checks))
	}
	for _, c := range packs[1].Checks {
		if c.Status != "error" && c.Check != "linux.audit.auditd" {
			t.Errorf("%s = %s on an old agent", c.Check, c.Status)
		}
	}
	// No secret value is stored or returned.
	var leaked bool
	m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM compliance_results WHERE evidence::text LIKE '%hunter2%')`).Scan(&leaked)
	if leaked {
		t.Fatal("a secret reached the results")
	}
	// An exception is a waiver of that finding.
	op := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'op-1','x','operator')`, op); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/assessments/exceptions", nil)
	r = r.WithContext(platform.WithUser(ctx, platform.User{ID: op, Username: "op-1", Role: "operator"}))
	wv, err := m.RequestAssessmentWaiver(r, AssessmentWaiverInput{EnvironmentID: env, Checks: []string{"linux.ssh.ciphers"}, Reason: "Old clients until March",
		Kind: "accept", ExpiresAt: time.Now().Add(30 * 24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if wv.Status != "active" {
		t.Fatalf("waiver %+v", wv)
	}
	if _, err := m.RequestAssessmentWaiver(r, AssessmentWaiverInput{EnvironmentID: env, Checks: []string{"linux.ssh.ciphers"}, Kind: "accept",
		ExpiresAt: time.Now().Add(24 * time.Hour)}); err == nil {
		t.Fatal("a waiver without a reason")
	}
	if _, err := m.RequestAssessmentWaiver(r, AssessmentWaiverInput{EnvironmentID: env, Checks: []string{"k8s.nope"}, Reason: "x", Kind: "accept",
		ExpiresAt: time.Now().Add(24 * time.Hour)}); err == nil {
		t.Fatal("a waiver of a check outside the packs")
	}
	packs, _ = m.PackResults(ctx, env, []string{"sca-ssh"})
	for _, c := range packs[0].Checks {
		if c.Check == "linux.ssh.ciphers" && (!c.Waived() || c.WaiverID != wv.ID || c.WaiverExpires == nil) {
			t.Fatalf("after the waiver %+v", c)
		}
	}
	// High and critical checks wait for an approval, and a critical one
	// keeps the critical expiry limit (90 days, not 365).
	bySeverity := map[string]string{}
	for _, id := range AssessmentPacks {
		b, _ := lookupBenchmark(id)
		for _, c := range b.Checks {
			if ch, ok := lookupCheck(c); ok && bySeverity[ch.Severity] == "" {
				bySeverity[ch.Severity] = c
			}
		}
	}
	for _, sev := range []string{"high", "critical"} {
		c := bySeverity[sev]
		if c == "" {
			continue
		}
		wv, err := m.RequestAssessmentWaiver(r, AssessmentWaiverInput{EnvironmentID: env, Checks: []string{c}, Reason: "Needs review", Kind: "accept",
			ExpiresAt: time.Now().Add(30 * 24 * time.Hour)})
		if err != nil || wv.Status != "pending" || wv.Severity != sev {
			t.Fatalf("%s waiver %+v %v", sev, wv, err)
		}
	}
	if c := bySeverity["critical"]; c != "" {
		if _, err := m.RequestAssessmentWaiver(r, AssessmentWaiverInput{EnvironmentID: env, Checks: []string{c}, Reason: "A year", Kind: "accept",
			ExpiresAt: time.Now().Add(200 * 24 * time.Hour)}); err == nil {
			t.Fatal("a critical waiver past the critical limit")
		}
	} else {
		t.Log("no critical check in the packs")
	}
}

func mustPackOf(packs []PackResult, id string) (PackResult, bool) {
	for _, p := range packs {
		if p.Pack == id {
			return p, true
		}
	}
	return PackResult{}, false
}

// TestSystems: a Windows computer gets the checks of Windows and no others,
// a Linux server all but those, and an older installation gets the Windows
// baseline once.
func TestSystems(t *testing.T) {
	m, env := assessDB(t)
	ctx := context.Background()
	for _, q := range []string{`CREATE TABLE IF NOT EXISTS agents(id uuid PRIMARY KEY,name text)`, `ALTER TABLE agents ADD COLUMN IF NOT EXISTS install text NOT NULL DEFAULT ''`} {
		if _, err := m.DB.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	agent := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO agents(id,name) VALUES($1,'web-1')`, agent); err != nil {
		t.Skip(err)
	}
	if _, err := m.DB.Exec(ctx, `UPDATE environments SET endpoint='agent://'||$1 WHERE id=$2`, agent, env); err != nil {
		t.Fatal(err)
	}
	get := func() string {
		out, _, err := m.benchmarksFor(ctx, AssetInfo{Key: ServerKey(env), Kind: "server", Environment: env}, []string{"linux-l1", "docker-host", "windows-l1", "lynis"})
		if err != nil {
			t.Fatal(err)
		}
		ids := []string{}
		for _, b := range out {
			ids = append(ids, b.ID)
		}
		slices.Sort(ids)
		return strings.Join(ids, " ")
	}
	if got := get(); strings.Contains(got, "windows") || !strings.Contains(got, "linux-l1") {
		t.Fatalf("Linux: %s", got)
	}
	if _, err := m.DB.Exec(ctx, `UPDATE agents SET install='windows'`); err != nil {
		t.Fatal(err)
	}
	if got := get(); got != "windows-l1" {
		t.Fatalf("Windows: %s", got)
	}
	count := func() (n int) {
		_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM compliance_assignments WHERE benchmark_id='windows-l1'`).Scan(&n)
		return
	}
	for _, q := range []string{`DELETE FROM compliance_assignments WHERE benchmark_id='windows-l1'`, `UPDATE compliance_settings SET settings=settings-'seededWindows'||'{"seeded":true}'`} {
		if _, err := m.DB.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := m.seedAssignments(ctx); err != nil {
			t.Fatal(err)
		}
		if count() != 1 {
			t.Fatalf("%d assignments", count())
		}
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM compliance_assignments WHERE benchmark_id='windows-l1'`); err != nil {
		t.Fatal(err)
	}
	if err := m.seedAssignments(ctx); err != nil || count() != 0 {
		t.Fatalf("a removed assignment came back: %d, %v", count(), err)
	}
}
