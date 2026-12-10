package secanalytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// fimFixture turns host management and file integrity on for web-1 and
// answers scans from the queue.
func fimFixture(t *testing.T) (*fixture, *[]agentprotocol.FIMScan, *atomic.Int32) {
	f := newFixture(t)
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO host_management(environment_id,enabled) VALUES($1,true)`, f.envA); err != nil {
		t.Fatal(err)
	}
	queue := &[]agentprotocol.FIMScan{}
	calls := &atomic.Int32{}
	f.m.FIMScan = func(_ context.Context, agent string, in agentprotocol.FIMScanRequest) (agentprotocol.FIMScan, error) {
		calls.Add(1)
		if agent != "x" || len(in.Paths) == 0 {
			return agentprotocol.FIMScan{}, fmt.Errorf("bad request to %q: %+v", agent, in)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(*queue) == 0 {
			return agentprotocol.FIMScan{}, errors.New("no scan queued")
		}
		res := (*queue)[0]
		*queue = (*queue)[1:]
		return res, nil
	}
	var c FIMConfig
	f.admin("GET", "/api/environments/"+f.envA+"/fim", nil, &c)
	if c.Enabled || c.Version != 0 || len(c.Paths) == 0 {
		t.Fatalf("default config = %+v", c)
	}
	c.Enabled = true
	f.admin("PUT", "/api/environments/"+f.envA+"/fim", c, &c)
	return f, queue, calls
}

func file(p, sha string, mode uint32, ctime int64) agentprotocol.FIMEntry {
	return agentprotocol.FIMEntry{Path: p, Kind: agentprotocol.FIMFile, Size: 10, Mode: mode, SHA256: sha, MTime: ctime, CTime: ctime}
}

func (f *fixture) scan(queue *[]agentprotocol.FIMScan, res agentprotocol.FIMScan) fimResult {
	f.t.Helper()
	res.State = agentprotocol.FirewallOK
	f.mu.Lock()
	*queue = append(*queue, res)
	f.mu.Unlock()
	out, err := f.m.scanOne(f.ctx, f.envA, "x")
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f *fixture) changes(user, role, query string) []FIMChange {
	f.t.Helper()
	code, b := f.call(user, role, "GET", "/api/fim/changes"+query, nil)
	if code != 200 {
		f.t.Fatalf("changes %d %s", code, b)
	}
	var out []FIMChange
	if err := json.Unmarshal(b, &out); err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f *fixture) enableStarter(key string) {
	f.t.Helper()
	var id string
	var version int
	if err := f.m.DB.QueryRow(f.ctx, `SELECT id::text,version FROM sec_rules WHERE starter_key=$1`, key).Scan(&id, &version); err != nil {
		f.t.Fatal(key, err)
	}
	var r Rule
	f.admin("POST", "/api/detections/rules/"+id+"/status", StatusInput{Status: "enabled", Version: version}, &r)
}

// TestFIMBaselineAndChanges takes a baseline, then records additions,
// changes, metadata changes and removals (only from complete scans), marks
// changes made during a package update, and turns them into hits through
// the starter rules, seen only by readers of the Server.
func TestFIMBaselineAndChanges(t *testing.T) {
	f, queue, _ := fimFixture(t)
	f.enableStarter("fim-binary-changed")
	f.enableStarter("fim-new-account")
	f.enableStarter("fim-ssh-keys")
	now := f.now.Unix()
	base := []agentprotocol.FIMEntry{
		{Path: "/etc", Kind: agentprotocol.FIMDir, Mode: 0o755},
		file("/etc/hosts", "h1", 0o644, now-86400), file("/usr/local/bin/tool", "t1", 0o755, now-86400),
		file("/root/.ssh/authorized_keys", "k1", 0o600, now-86400),
		{Path: "/etc/shadow", Kind: agentprotocol.FIMFile, Size: 900, Mode: 0o640, MTime: now - 86400, CTime: now - 86400, Skipped: agentprotocol.FIMSkipSecret},
	}
	users := []agentprotocol.FIMSensor{{Kind: "user", Name: "root", Detail: "uid=0"}, {Kind: "group", Name: "sudo", Detail: "gid=27 members="}}
	if out := f.scan(queue, agentprotocol.FIMScan{Entries: base, Sensors: users, Complete: true, PackageDigest: "p1"}); !out.Baseline || out.Changes != 0 {
		t.Fatalf("first scan = %+v", out)
	}
	if got := f.changes("admin-1", "admin", ""); len(got) != 0 {
		t.Fatalf("a baseline recorded changes: %+v", got)
	}
	// Second scan: hosts changed, the tool removed, a new binary, the keys'
	// permissions, the shadow file's size (no hash: it is never read), a
	// new user and a new kernel module.
	f.advance(time.Minute)
	second := []agentprotocol.FIMEntry{base[0], file("/etc/hosts", "h2", 0o644, now), file("/usr/local/bin/evil", "e1", 0o755, now),
		file("/root/.ssh/authorized_keys", "k1", 0o644, now-86400),
		{Path: "/etc/shadow", Kind: agentprotocol.FIMFile, Size: 950, Mode: 0o640, MTime: now, CTime: now, Skipped: agentprotocol.FIMSkipSecret}}
	sensors := append(users, agentprotocol.FIMSensor{Kind: "user", Name: "mallory", Detail: "uid=1002"}, agentprotocol.FIMSensor{Kind: "module", Name: "rootkit"})
	if out := f.scan(queue, agentprotocol.FIMScan{Entries: second, Sensors: sensors, Complete: true, PackageDigest: "p1"}); out.Baseline || out.Changes != 7 {
		t.Fatalf("second scan = %+v", out)
	}
	byPath := map[string]FIMChange{}
	for _, c := range f.changes("admin-1", "admin", "") {
		byPath[c.Path] = c
	}
	for p, want := range map[string]string{"/etc/hosts": "modified/config", "/usr/local/bin/tool": "removed/binary", "/usr/local/bin/evil": "added/binary",
		"/root/.ssh/authorized_keys": "metadata/ssh_keys", "/etc/shadow": "modified/account", "user:mallory": "added/account", "module:rootkit": "added/kernel_module"} {
		c, ok := byPath[p]
		if !ok || c.Change+"/"+c.Category != want || c.DuringUpdate {
			t.Fatalf("%s = %+v, want %s", p, c, want)
		}
	}
	if c := byPath["/etc/hosts"]; c.Before.SHA256 != "h1" || c.After.SHA256 != "h2" {
		t.Fatalf("hashes = %+v %+v", c.Before, c.After)
	}
	if c := byPath["/etc/shadow"]; c.Before.SHA256 != "" || c.After.Skipped != agentprotocol.FIMSkipSecret || c.After.Size != 950 {
		t.Fatalf("secret = %+v", c.After)
	}
	if c := byPath["/root/.ssh/authorized_keys"]; c.Before.Mode != "0600" || c.After.Mode != "0644" {
		t.Fatalf("mode = %+v %+v", c.Before, c.After)
	}
	// Third scan: the package database changed, and evil changed with it;
	// the scan stopped early, so the missing hosts file is not removed.
	f.advance(time.Minute)
	third := []agentprotocol.FIMEntry{base[0], file("/usr/local/bin/evil", "e2", 0o755, now+60)}
	out := f.scan(queue, agentprotocol.FIMScan{Entries: third, Sensors: sensors, Complete: false, Stopped: "files", PackageDigest: "p2", PackageChangedAt: f.now})
	if out.Changes != 1 {
		t.Fatalf("third scan = %+v", out)
	}
	got := f.changes("admin-1", "admin", "?updates=hide")
	if len(got) != 7 {
		t.Fatalf("hiding updates: %d changes", len(got))
	}
	if all := f.changes("admin-1", "admin", "?change=modified"); len(all) != 3 || !all[0].DuringUpdate {
		t.Fatalf("modified = %+v", all)
	}
	// Only readers of web-1 see its changes.
	if n := len(f.changes("reader-a1", "viewer", "")); n != 8 {
		t.Fatalf("reader of web-1 sees %d", n)
	}
	if n := len(f.changes("reader-b1", "viewer", "")); n != 0 {
		t.Fatalf("reader of nothing sees %d", n)
	}
	var ov FIMOverview
	code, b := f.call("reader-b1", "viewer", "GET", "/api/fim", nil)
	if code != 200 || json.Unmarshal(b, &ov) != nil || len(ov.Servers) != 0 || ov.CanCollect {
		t.Fatalf("overview for a reader of nothing: %d %s", code, b)
	}
	f.admin("GET", "/api/fim", nil, &ov)
	if len(ov.Servers) != 2 || !ov.Servers[1].Enabled || ov.Servers[1].Complete || ov.Servers[1].Stopped != "files" || ov.Changes24h != 8 {
		t.Fatalf("overview = %+v", ov)
	}
	// Rules: the new binary, the new user and the keys' permissions are
	// hits; the change made during the package update is not.
	f.run()
	hits := f.hits("admin-1", "admin", "")
	keys := map[string]int{}
	for _, h := range hits {
		keys[h.RuleName+" "+h.Group["path"]]++
		if h.EnvironmentID != f.envA {
			t.Fatalf("hit on %s", h.EnvironmentID)
		}
	}
	if len(hits) != 3 || keys["System Binary Changed Outside a Package Update /usr/local/bin/evil"] != 1 || keys["New User or Group user:mallory"] != 1 ||
		keys["SSH Authorized Keys Changed /root/.ssh/authorized_keys"] != 1 {
		t.Fatalf("hits = %v", keys)
	}
	if n := len(f.hits("reader-b1", "viewer", "")); n != 0 {
		t.Fatalf("reader of nothing sees %d hits", n)
	}
	// The baseline lists metadata and hashes; the secret has no hash.
	var bl []FIMBaselineEntry
	f.admin("GET", "/api/environments/"+f.envA+"/fim/baseline?prefix=/etc/", nil, &bl)
	if len(bl) != 2 || bl[1].Path != "/etc/shadow" || bl[1].State.SHA256 != "" {
		t.Fatalf("baseline = %+v", bl)
	}
}

// TestFIMConfigRights checks who may change what is watched, what may be
// watched, and that new paths start a new baseline.
func TestFIMConfigRights(t *testing.T) {
	f, queue, _ := fimFixture(t)
	var c FIMConfig
	f.admin("GET", "/api/environments/"+f.envA+"/fim", nil, &c)
	if code, _ := f.call("op-1", "operator", "PUT", "/api/environments/"+f.envA+"/fim", c); code != 403 {
		t.Fatalf("without the right: %d", code)
	}
	f.mu.Lock()
	f.rights["op-1|"+FIMRight] = true
	f.rights["holder-1|"+FIMRight] = true
	f.mu.Unlock()
	// The right alone does not reach a Server the holder may not change:
	// the gateway serves a right's route without the Server's check.
	for _, req := range [][2]string{{"PUT", "/api/environments/" + f.envA + "/fim"}, {"POST", "/api/environments/" + f.envA + "/fim/scan"}} {
		if code, b := f.call("holder-1", "viewer", req[0], req[1], c); code != 403 || !strings.Contains(string(b), "write access") {
			t.Fatalf("%s %s with the right but without write access: %d %s", req[0], req[1], code, b)
		}
	}
	for _, bad := range []func(*FIMConfig){
		func(c *FIMConfig) { c.Paths = []string{"/var/lib/docker"} },
		func(c *FIMConfig) { c.Paths = []string{"/etc/../root"} },
		func(c *FIMConfig) { c.Paths = []string{"/home/a*/.ssh"} },
		func(c *FIMConfig) { c.Exclude = []string{"a b"} },
		func(c *FIMConfig) { c.CPUPercent = 90 },
		func(c *FIMConfig) { c.MaxFiles = 1 << 30 },
		func(c *FIMConfig) { c.EveryMinutes = 1 },
	} {
		x := c
		x.Paths, x.Exclude = append([]string{}, c.Paths...), append([]string{}, c.Exclude...)
		bad(&x)
		if code, b := f.call("op-1", "operator", "PUT", "/api/environments/"+f.envA+"/fim", x); code != 400 {
			t.Fatalf("%+v accepted: %d %s", x, code, b)
		}
	}
	if code, _ := f.call("op-1", "operator", "PUT", "/api/environments/"+f.envB+"/fim", c); code != 409 {
		t.Fatalf("a Server without host management: %d", code)
	}
	stale := c
	stale.Version = 0
	if code, _ := f.call("op-1", "operator", "PUT", "/api/environments/"+f.envA+"/fim", stale); code != 409 {
		t.Fatalf("a stale version: %d", code)
	}
	f.scan(queue, agentprotocol.FIMScan{Entries: []agentprotocol.FIMEntry{file("/etc/hosts", "h1", 0o644, 1)}, Complete: true})
	c.Paths = []string{"/etc/ssh"}
	code, b := f.call("op-1", "operator", "PUT", "/api/environments/"+f.envA+"/fim", c)
	if code != 200 {
		t.Fatalf("with the right: %d %s", code, b)
	}
	var n int
	var baselineAt *time.Time
	f.m.DB.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM fim_baselines),baseline_at FROM fim_hosts`).Scan(&n, &baselineAt)
	if n != 0 || baselineAt != nil {
		t.Fatalf("new paths kept the old baseline: %d %v", n, baselineAt)
	}
	var audits int
	f.m.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='fim.collect'`).Scan(&audits)
	if audits != 2 {
		t.Fatalf("%d audit rows", audits)
	}
}

// TestFIMKillSwitchAndOldAgents stops every scan with the kill switch, and
// tells an old agent to upgrade.
func TestFIMKillSwitchAndOldAgents(t *testing.T) {
	f, _, calls := fimFixture(t)
	var s FIMSettings
	f.admin("GET", "/api/fim/settings", nil, &s)
	if code, _ := f.call("op-1", "operator", "PUT", "/api/fim/settings", s); code != 403 {
		t.Fatalf("an operator changed the kill switch: %d", code)
	}
	s.Stopped = true
	f.admin("PUT", "/api/fim/settings", s, &s)
	f.m.scanDue(f.ctx)
	if code, _ := f.call("admin-1", "admin", "POST", "/api/environments/"+f.envA+"/fim/scan", nil); code != 409 {
		t.Fatalf("scan now with the kill switch on: %d", code)
	}
	time.Sleep(100 * time.Millisecond)
	if calls.Load() != 0 {
		t.Fatal("a Server was scanned with the kill switch on")
	}
	s.Stopped = false
	f.admin("PUT", "/api/fim/settings", s, &s)
	f.m.FIMScan = func(context.Context, string, agentprotocol.FIMScanRequest) (agentprotocol.FIMScan, error) {
		return agentprotocol.FIMScan{}, errors.New("This Server's agent predates file integrity monitoring; upgrade it")
	}
	f.m.scanDue(f.ctx)
	deadline := time.Now().Add(5 * time.Second)
	var ov FIMOverview
	for time.Now().Before(deadline) {
		f.admin("GET", "/api/fim", nil, &ov)
		if ov.Servers[1].State != "" && !ov.Servers[1].Scanning {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if ov.Servers[1].State != "old_agent" || ov.Servers[1].Message == "" {
		t.Fatalf("old agent = %+v", ov.Servers[1])
	}
}

// TestStarterPerTenant gives every tenant its own starter rules, once.
func TestStarterPerTenant(t *testing.T) {
	f := newFixture(t)
	db := f.m.DB
	if _, err := db.Exec(f.ctx, `CREATE TABLE tenants(id bigint PRIMARY KEY, status text NOT NULL DEFAULT 'active');
 INSERT INTO tenants(id) VALUES(1),(2); INSERT INTO tenants(id,status) VALUES(3,'archived')`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := f.m.ensureStarter(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	for tenantID, want := range map[int]int{1: len(Starter), 2: len(Starter), 3: 0} {
		var n, versions int
		db.QueryRow(f.ctx, `SELECT count(*),(SELECT count(*) FROM sec_rule_versions v WHERE v.tenant_id=$1) FROM sec_rules WHERE tenant_id=$1 AND starter_key IS NOT NULL`, tenantID).Scan(&n, &versions)
		if n != want || versions != want {
			t.Fatalf("tenant %d has %d starter rules and %d versions, want %d", tenantID, n, versions, want)
		}
	}
	// The key is unique within a tenant.
	if _, err := db.Exec(f.ctx, `INSERT INTO sec_rules(id,name,severity,status,definition,starter_key,tenant_id) VALUES($1,'x','low','draft','{}','ssh-brute-force',2)`,
		"aaaaaaaa-0000-4000-8000-000000000009"); err == nil {
		t.Fatal("a starter key was installed twice for a tenant")
	}
}

// TestFIMApplyBudget compares and records a scan of 50,000 files with a
// hundred changes within its budget.
func TestFIMApplyBudget(t *testing.T) {
	f, _, _ := fimFixture(t)
	entries := make([]agentprotocol.FIMEntry, 50000)
	for i := range entries {
		entries[i] = file(fmt.Sprintf("/usr/lib/x/%06d", i), fmt.Sprintf("%064d", i), 0o644, 1000)
	}
	cfg, _ := readFIM(f.ctx, f.m.DB, f.envA)
	start := time.Now()
	if _, err := f.m.applyScan(f.ctx, f.envA, cfg, agentprotocol.FIMScan{Entries: entries, Complete: true}); err != nil {
		t.Fatal(err)
	}
	baseline := time.Since(start)
	for i := 0; i < 100; i++ {
		entries[i*500].SHA256 = "changed"
	}
	start = time.Now()
	out, err := f.m.applyScan(f.ctx, f.envA, cfg, agentprotocol.FIMScan{Entries: entries, Complete: true})
	took := time.Since(start)
	if err != nil || out.Changes != 100 {
		t.Fatalf("%+v %v", out, err)
	}
	budget(t, "Taking a baseline of 50,000 files", baseline, 5*time.Second)
	budget(t, "Comparing a scan of 50,000 files with 100 changes", took, 5*time.Second)
}
