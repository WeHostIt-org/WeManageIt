package firewall

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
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
