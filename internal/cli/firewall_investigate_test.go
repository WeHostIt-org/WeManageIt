package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFirewallInvestigations prints an address, a Server, top attackers, a
// hunt and a report, and only reads.
func TestFirewallInvestigations(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("%s %s changes something", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query()
		switch r.URL.Path {
		case "/api/firewall":
			w.Write([]byte(`{"servers":[{"environmentId":"e1","name":"web-1","state":"ok"}]}`))
		case "/api/firewall/investigate/address":
			if q.Get("address") != "203.0.113.77" {
				t.Errorf("address %s", r.URL.RawQuery)
			}
			w.Write([]byte(`{"query":"203.0.113.77","geo":"NL","asn":64500,"asOrg":"Example","names":["scan.example.net"],"events":5,"bySource":[{"name":"host_fw","count":4}],"servers":[{"server":"web-1","events":5}],"blocks":[{"address":"203.0.113.77"}],"feedHits":[{"feed":"Spamhaus DROP","action":"block"}],"alerts":[],"truncated":2}`))
		case "/api/environments/e1/firewall/investigation":
			w.Write([]byte(`{"server":"web-1","state":"ok","controlling":"nftables","rules":12,"ruleSet":"Base","drift":"in_sync","findings":[{"severity":"high","title":"Port 5432 open"}],"events24h":40,"blocked24h":30,"attackers":[{"address":"203.0.113.77","events":9}]}`))
		case "/api/firewall/attackers":
			if q.Get("hours") != "168" {
				t.Errorf("attackers %s", r.URL.RawQuery)
			}
			w.Write([]byte(`[{"address":"203.0.113.77","events":9,"servers":1,"sources":["host_fw"],"lastSeen":"2026-12-01T12:00:00Z"}]`))
		case "/api/firewall/hunt":
			if q.Get("sources") != "host_fw,crowdsec" || q.Get("port") != "22" || q.Get("server") != "e1" || q.Get("hours") != "24" {
				t.Errorf("hunt %s", r.URL.RawQuery)
			}
			if q.Get("format") == "csv" {
				w.Write([]byte("Time,Source\n2026-12-01T12:00:00Z,host_fw\n"))
				return
			}
			w.Write([]byte(`{"events":[{"id":1,"at":"2026-12-01T12:00:00Z","source":"host_fw","action":"block","srcIp":"203.0.113.77","port":22,"server":"web-1"}],"more":true,"total":321}`))
		case "/api/firewall/hunts":
			w.Write([]byte(`[{"id":"h1","name":"SSH Scans","shared":true,"owner":"kim","query":{"sources":["host_fw"],"hours":24}}]`))
		case "/api/firewall/reports/hunt":
			if q.Get("hunt") != "h1" || q.Get("days") != "30" || q.Get("format") != "pdf" {
				t.Errorf("report %s", r.URL.RawQuery)
			}
			w.Write([]byte("%PDF-1.4 fake"))
		case "/api/firewall/reports/attacks":
			w.Write([]byte(`{"title":"Attacks, last 7 days","scope":"All Servers","summary":[{"label":"Events","value":"40"}],"tables":[{"name":"By Day","rows":[["2026-12-01","40","30"]]}]}`))
		case "/api/firewall/reports":
			w.Write([]byte(`{"schedules":[{"name":"Weekly","kind":"attacks","cadence":"weekly","enabled":true,"owner":"kim","nextAt":"2026-12-07T06:00:00Z","lastState":"done"}],"runs":[]}`))
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	}))
	defer srv.Close()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test"}
	run := func(args ...string) string {
		var out, errOut bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Getenv: func(k string) string { return env[k] }}
		if code := c.Run(context.Background(), args); code != 0 {
			t.Fatalf("%v: exit %d: %s", args, code, errOut.String())
		}
		return out.String()
	}
	if out := run("firewall", "ip", "203.0.113.77"); !strings.Contains(out, "AS64500 Example") || !strings.Contains(out, "Spamhaus DROP (block)") || !strings.Contains(out, "2 (kept as the network only)") {
		t.Fatalf("ip:\n%s", out)
	}
	if out := run("firewall", "host", "web-1"); !strings.Contains(out, "Base (in_sync)") || !strings.Contains(out, "high: Port 5432 open") || !strings.Contains(out, "40 (30 blocked)") {
		t.Fatalf("host:\n%s", out)
	}
	if out := run("firewall", "attackers", "--hours", "168"); !strings.Contains(out, "203.0.113.77") {
		t.Fatalf("attackers:\n%s", out)
	}
	if out := run("firewall", "hunt", "--source", "host_fw,crowdsec", "--port", "22", "--server", "web-1"); !strings.Contains(out, "321 events match") || !strings.Contains(out, "first 200") {
		t.Fatalf("hunt:\n%s", out)
	}
	if out := run("firewall", "hunt", "--source", "host_fw,crowdsec", "--port", "22", "--server", "web-1", "--format", "csv"); !strings.HasPrefix(out, "Time,Source") {
		t.Fatalf("hunt csv:\n%s", out)
	}
	if out := run("firewall", "hunts"); !strings.Contains(out, "SSH Scans") {
		t.Fatalf("hunts:\n%s", out)
	}
	file := filepath.Join(t.TempDir(), "r.pdf")
	if out := run("firewall", "report", "hunt", "--hunt", "ssh scans", "--days", "30", "--format", "pdf", "--out", file); !strings.Contains(out, "Saved") {
		t.Fatalf("report:\n%s", out)
	}
	if b, _ := os.ReadFile(file); !bytes.HasPrefix(b, []byte("%PDF")) {
		t.Fatalf("pdf %q", b)
	}
	if out := run("firewall", "report", "attacks"); !strings.Contains(out, "Attacks, last 7 days") || !strings.Contains(out, "1 rows") {
		t.Fatalf("report:\n%s", out)
	}
	if out := run("firewall", "reports"); !strings.Contains(out, "Weekly") {
		t.Fatalf("reports:\n%s", out)
	}
}

// TestTableIsTerminalSafe drops escape sequences and direction overrides
// that a log line or a source put in a cell, and keeps the columns.
func TestTableIsTerminalSafe(t *testing.T) {
	var out bytes.Buffer
	c := &CLI{Stdout: &out}
	c.table("A\tB", [][]string{{"\x1b]0;pwned\x07\x1b[31mred", "x\ty\nz" + string(rune(0x202e)) + "evil\u0085"}})
	s := out.String()
	if strings.ContainsAny(s, "\x1b\x07"+string(rune(0x202e))+"\u0085") || strings.Count(s, "\n") != 2 || !strings.Contains(s, "x y zevil") {
		t.Fatalf("%q", s)
	}
}
