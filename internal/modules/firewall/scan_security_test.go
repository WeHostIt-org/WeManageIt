package firewall

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// TestScanKeepsOnlyAskedResults: what the vantage agent answers is kept
// only for the addresses and ports Core asked about, and what scanned
// services chose to say (banners, certificate fields) is made printable and
// bounded before it is stored or shown.
func TestScanKeepsOnlyAskedResults(t *testing.T) {
	f := newExposureFixture(t)
	scan := platform.ID()
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO fw_scans(id,state,vantage_name,created_at) VALUES($1,'running','scanner',$2)`, scan, f.now); err != nil {
		t.Fatal(err)
	}
	req := agentprotocol.ExposureScanRequest{Targets: []agentprotocol.ScanTarget{{Address: "100.24.0.11", Ports: []int{22, 443}}}}
	names := make([]string, 40)
	for i := range names {
		names[i] = "n.example.com"
	}
	res := agentprotocol.ExposureScanResult{State: agentprotocol.ExposureOK, Skipped: -5, Ports: []agentprotocol.ScanPort{
		{Address: "100.24.0.11", Port: 22, State: agentprotocol.PortOpen, Banner: "SSH-2.0\x1b]0;pwned\x07\u202eevil"},
		{Address: "::ffff:100.24.0.11", Port: 443, State: agentprotocol.PortOpen, TLS: &agentprotocol.ScanTLS{Subject: "a\x1b[31mred\u2066" + strings.Repeat("x", 5000), Issuer: "ok", DNSNames: names, NotAfter: f.now.Add(time.Hour)}},
		// Not asked: another address, and another port of the asked one.
		{Address: "8.8.8.8", Port: 53, State: agentprotocol.PortOpen},
		{Address: "100.24.0.11", Port: 3389, State: agentprotocol.PortOpen},
		// Twice the same port: the first answer counts.
		{Address: "100.24.0.11", Port: 22, State: agentprotocol.PortClosed},
	}}
	if err := f.m.keepResults(f.ctx, scan, f.env, req, res); err != nil {
		t.Fatal(err)
	}
	_, body := f.call("admin", "GET", "/api/firewall/exposure/scans/"+scan, nil)
	var run ScanRun
	if err := json.Unmarshal(body, &run); err != nil {
		t.Fatal(err)
	}
	if len(run.Results) != 2 || run.Skipped != 0 {
		t.Fatalf("kept %+v (skipped %d): only the asked address and ports", run.Results, run.Skipped)
	}
	for _, r := range run.Results {
		if r.Address != "100.24.0.11" {
			t.Fatalf("address %s", r.Address)
		}
		switch r.Port {
		case 22:
			if r.State != agentprotocol.PortOpen || r.Banner != "SSH-2.0]0;pwnedevil" {
				t.Fatalf("banner %q (%s)", r.Banner, r.State)
			}
		case 443:
			if r.TLS == nil || len(r.TLS.Subject) > 200 || strings.ContainsAny(r.TLS.Subject, "\x1b\u2066") || len(r.TLS.DNSNames) != 20 {
				t.Fatalf("certificate %+v", r.TLS)
			}
		default:
			t.Fatalf("port %d", r.Port)
		}
	}
}

// startScan previews and starts a scan of the fixture's Server on port 22,
// confirming every address, and returns it.
func (f *exposureFixture) startScan(t *testing.T) (ScanPlan, ScanRun) {
	t.Helper()
	in := ScanInput{EnvironmentIDs: []string{f.env}, Profile: "custom", Ports: []int{22}}
	code, body := f.call("admin", "POST", "/api/firewall/exposure/scans/preview", in)
	var p ScanPlan
	if code != 200 || json.Unmarshal(body, &p) != nil {
		t.Fatalf("preview %d %s", code, body)
	}
	in.Digest = p.Digest
	for _, tg := range p.Targets {
		in.Confirm = append(in.Confirm, tg.Address)
	}
	code, body = f.call("admin", "POST", "/api/firewall/exposure/scans", in)
	var run ScanRun
	if code != 202 || json.Unmarshal(body, &run) != nil {
		t.Fatalf("start %d %s", code, body)
	}
	return p, run
}

func (f *exposureFixture) setInterfaces(addrs ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	l := f.listen["agent-1"]
	l.Addresses = []agentprotocol.InterfaceAddress{}
	for _, a := range addrs {
		l.Addresses = append(l.Addresses, agentprotocol.InterfaceAddress{Interface: "eth0", Address: a})
	}
	f.listen["agent-1"] = l
}

// TestScanConnectionOnlyWaitsForApproval: an address proven only by where
// the agent connects from may be a NAT gateway or load balancer that other
// hosts share, so even with the policy set to never, the scan waits for
// approval. On an interface as well, it does not.
func TestScanConnectionOnlyWaitsForApproval(t *testing.T) {
	f := newExposureFixture(t)
	f.setInterfaces()
	f.collect()
	f.setSettings(func(s *Settings) { s.ExposureScans, s.ScanVantage, s.ScanApproval = true, f.vantage, "never" })
	p, run := f.startScan(t)
	if len(p.Targets) != 1 || p.Targets[0].Address != "100.24.0.11" || !p.NeedsApproval || run.State != "approval" {
		t.Fatalf("connection only: %+v %s", p, run.State)
	}
	f.m.stop(f.ctx, run.ID, "test")
	f.setInterfaces("100.24.0.11")
	f.collect()
	if p, run := f.startScan(t); p.NeedsApproval || run.State != "queued" {
		t.Fatalf("proven both ways: %+v %s", p, run.State)
	}
}

// TestScanRunNeedsEveryPlannedProof: a scan that skipped approval because
// its address was proven both ways does not run on one proof alone; an
// interface proof must come from a read at run time, not an older one; and
// the pace is the previewed one, not what the settings say later.
func TestScanRunNeedsEveryPlannedProof(t *testing.T) {
	f := newExposureFixture(t)
	f.setInterfaces("100.24.0.11")
	f.collect()
	f.setSettings(func(s *Settings) {
		s.ExposureScans, s.ScanVantage, s.ScanApproval, s.ScanRate = true, f.vantage, "never", 5
	})
	_, run := f.startScan(t)
	if run.State != "queued" {
		t.Fatalf("state %s", run.State)
	}
	// The address leaves the interface; the agent still connects from it
	// (as through a NAT gateway). The settings' pace changes meanwhile.
	f.setInterfaces()
	f.setSettings(func(s *Settings) { s.ScanRate = 20 })
	if err := f.m.runScan(f.ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if len(f.scans) != 0 {
		t.Fatalf("scanned on the connection alone: %+v", f.scans)
	}

	// Proven both ways again, but the Server cannot be read at run time:
	// the interface proof from the earlier read does not count.
	f.setInterfaces("100.24.0.11")
	f.collect()
	f.setSettings(func(s *Settings) { s.ScanRate = 5 })
	_, run = f.startScan(t)
	f.mu.Lock()
	saved := f.listen["agent-1"]
	delete(f.listen, "agent-1")
	f.mu.Unlock()
	f.setSettings(func(s *Settings) { s.ScanRate = 20 })
	if err := f.m.runScan(f.ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if len(f.scans) != 0 {
		t.Fatalf("scanned on a stale interface read: %+v", f.scans)
	}

	// Readable again: it runs, at the previewed pace.
	f.mu.Lock()
	f.listen["agent-1"] = saved
	f.mu.Unlock()
	f.collect()
	f.setSettings(func(s *Settings) { s.ScanRate = 5 })
	_, run = f.startScan(t)
	f.setSettings(func(s *Settings) { s.ScanRate = 20 })
	if err := f.m.runScan(f.ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if len(f.scans) != 1 || f.scans[0].RatePerSecond != 5 || f.scans[0].Targets[0].Address != "100.24.0.11" {
		t.Fatalf("scans %+v", f.scans)
	}
}

// TestScanApprovalAnswerers: a scan's approval needs signing in (no resume
// link answers it), and only someone who may run things on every Server it
// covers and on the vantage point may answer it.
func TestScanApprovalAnswerers(t *testing.T) {
	f := newExposureFixture(t)
	f.collect()
	f.setSettings(func(s *Settings) { s.ExposureScans, s.ScanVantage = true, f.vantage })
	_, run := f.startScan(t)
	if run.State != "approval" || f.approval == nil || !f.approval.RequireAuth {
		t.Fatalf("approval %+v (%s)", f.approval, run.State)
	}
	a := approvals.Approval{ID: "approval-1", RunID: run.ID, Kind: ScanApprovalKind}
	f.m.CanExecute = func(_ context.Context, user, _, id string) bool { return user == "lee" || id == f.vantage }
	if ok, _ := f.m.ApprovalPermit(f.ctx, a, platform.User{ID: "sam", Role: "operator"}); ok {
		t.Fatal("an operator who may not run things on the target answered")
	}
	if ok, why := f.m.ApprovalPermit(f.ctx, a, platform.User{ID: "lee", Role: "operator"}); !ok {
		t.Fatal(why)
	}
	if ok, _ := f.m.ApprovalPermit(f.ctx, approvals.Approval{RunID: platform.ID()}, platform.User{ID: "lee", Role: "admin"}); ok {
		t.Fatal("an unknown scan")
	}
}

// TestHoldDoesNotHideWorse: suppressing a port that only listened does not
// hide it once the scan finds it open from outside (a higher severity):
// the finding opens again.
func TestHoldDoesNotHideWorse(t *testing.T) {
	f := newExposureFixture(t)
	f.collect()
	pg := f.findings("admin")["unexpected_port|tcp/5432"]
	if pg.Severity != "medium" {
		t.Fatalf("listening %+v", pg)
	}
	until := f.now.Add(30 * 24 * time.Hour)
	if code, body := f.call("admin", "PUT", "/api/firewall/exposure/findings/"+pg.ID, FindingInput{Status: StatusSuppressed, Until: &until, Version: pg.Version}); code != 200 {
		t.Fatalf("suppress %d %s", code, body)
	}
	f.collect()
	if x := f.findings("admin")["unexpected_port|tcp/5432"]; x.Status != StatusSuppressed {
		t.Fatalf("held while the same %+v", x)
	}
	scan := platform.ID()
	f.m.DB.Exec(f.ctx, `INSERT INTO fw_scans(id,state,vantage_name,created_at) VALUES($1,'done','scanner',$2)`, scan, f.now)
	if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO fw_scan_results VALUES($1,$2,'100.24.0.11',5432,'open','',NULL,$3)`, scan, f.env, f.now); err != nil {
		t.Fatal(err)
	}
	f.m.evaluateAll(f.ctx)
	if x := f.findings("admin")["unexpected_port|tcp/5432"]; x.Status != StatusOpen || x.Severity != "high" || x.Until != nil {
		t.Fatalf("open from outside, still held: %+v", x)
	}
}

// TestHideConflicts: a Server claiming the same address is named only to
// someone who may read it.
func TestHideConflicts(t *testing.T) {
	list := []OwnedAddress{{Address: "100.24.0.10", Conflict: "secret-db", conflictEnv: "e2"}, {Address: "100.24.0.11", Conflict: "web-2", conflictEnv: "e3"}}
	hideConflicts(list, func(id string) bool { return id == "e3" })
	if list[0].Conflict != "another Server" || list[1].Conflict != "web-2" {
		t.Fatalf("%+v", list)
	}
}

func TestPrintable(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                 "plain",
		"a\x1b[2Jb":             "a[2Jb",
		"tab\there\nline":       "tab here line",
		"\u202egnp.exe":         "gnp.exe",
		"caf\xc3":               "caf\uFFFD",
		"zero\u200bwidth\ufeff": "zerowidth",
	} {
		if got := printable(in, 100); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
	if got := printable(strings.Repeat("é", 10), 5); got != "éé" {
		t.Fatalf("cut inside a character: %q", got)
	}
}
