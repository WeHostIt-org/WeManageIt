package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestFirewallCommands prints status and blocks, and watch prints events
// newer than the first read until it is stopped.
func TestFirewallCommands(t *testing.T) {
	var reads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("%s %s changes something", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/firewall":
			reads.Add(1)
			if r.URL.Query().Get("live") == "1" && r.URL.Query().Get("max") != "1" {
				t.Errorf("watch asked for %s", r.URL.RawQuery)
			}
			w.Write([]byte(`{"servers":[{"environmentId":"e1","name":"web-1","state":"ok","controlling":"ufw","rules":12,"conflicts":["x"],"checkedAt":"` + time.Now().UTC().Format(time.RFC3339) + `"}]}`))
		case "/api/firewall/blocks":
			if r.URL.Query().Get("q") != "203.0.113.0/24" {
				t.Errorf("blocks query %s", r.URL.RawQuery)
			}
			w.Write([]byte(`{"blocks":[{"address":"203.0.113.9","sources":["fail2ban","host_fw"],"servers":2,"geo":"NL"}],"more":false}`))
		case "/api/firewall/events":
			if r.URL.Query().Get("environment") != "e1" {
				t.Errorf("events query %s", r.URL.RawQuery)
			}
			if reads.Load() < 2 {
				w.Write([]byte(`[{"id":5,"at":"2026-12-01T12:00:00Z","source":"host_fw","action":"block","srcIp":"198.51.100.1","weight":1}]`))
				return
			}
			w.Write([]byte(`[{"id":7,"at":"2026-12-01T12:00:02Z","source":"host_fw","action":"block","srcIp":"203.0.113.77","port":23,"proto":"TCP","rule":"UFW BLOCK","server":"web-1","weight":3},{"id":5,"at":"2026-12-01T12:00:00Z","source":"host_fw","action":"block","srcIp":"198.51.100.1","weight":1}]`))
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	}))
	defer srv.Close()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test"}
	run := func(ctx context.Context, args ...string) string {
		var out, errOut bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Getenv: func(k string) string { return env[k] }}
		if code := c.Run(ctx, args); code != 0 {
			t.Fatalf("%v: exit %d: %s", args, code, errOut.String())
		}
		return out.String()
	}
	if out := run(context.Background(), "firewall", "status"); !strings.Contains(out, "web-1") || !strings.Contains(out, "ok (1 conflicts)") || !strings.Contains(out, "ufw") {
		t.Fatalf("status:\n%s", out)
	}
	if out := run(context.Background(), "firewall", "blocks", "203.0.113.0/24"); !strings.Contains(out, "203.0.113.9") || !strings.Contains(out, "fail2ban,host_fw") {
		t.Fatalf("blocks:\n%s", out)
	}
	reads.Store(0)
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	out := run(ctx, "firewall", "watch", "--server", "web-1", "--interval", "1")
	if strings.Contains(out, "198.51.100.1") || !strings.Contains(out, "203.0.113.77 port 23/tcp (x3)  UFW BLOCK") {
		t.Fatalf("watch:\n%s", out)
	}
}

// TestFirewallTraffic prints totals per Server and the top talkers for one
// Server named on the command line.
func TestFirewallTraffic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/firewall/traffic" {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
		if r.URL.Query().Get("hours") != "24" {
			t.Errorf("hours %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("server") == "" {
			w.Write([]byte(`{"servers":[{"environmentId":"e1","name":"web-1","state":"ok"},{"environmentId":"e2","name":"db-1","state":"off"}]}`))
			return
		}
		if r.URL.Query().Get("server") != "e1" {
			t.Errorf("server %s", r.URL.RawQuery)
		}
		w.Write([]byte(`{"servers":[{"environmentId":"e1","name":"web-1","state":"ok","totals":{"bytesIn":2048,"bytesOut":10}},{"environmentId":"e2","name":"db-1","state":"off"}],"totals":{"bytesIn":2048,"bytesOut":10,"connections":3},"remotes":1,"talkers":[{"address":"93.184.216.34","names":["www.example.com"],"geo":"US","ports":[443],"bytesIn":2048,"bytesOut":10}]}`))
	}))
	defer srv.Close()
	var out, errOut bytes.Buffer
	c := &CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Getenv: func(k string) string {
		return map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test"}[k]
	}}
	if code := c.Run(context.Background(), []string{"firewall", "traffic", "--server", "web-1", "--hours", "24"}); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	s := out.String()
	for _, want := range []string{"not collected", "2.0 KiB", "www.example.com", "443", "3 new connections"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q:\n%s", want, s)
		}
	}
	out.Reset()
	if code := c.Run(context.Background(), []string{"firewall", "traffic", "--hours", "2"}); code == 0 {
		t.Fatal("accepted --hours 2")
	}
}

// TestFirewallExposure prints a Server's ports declared against observed,
// and the findings of the Server named on the command line.
func TestFirewallExposure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/firewall/exposure":
			w.Write([]byte(`{"servers":[{"environmentId":"e1","name":"web-1","state":"ok","addresses":[{"address":"100.24.0.10","proofs":["connection"]}],"ports":[{"proto":"tcp","port":5432,"binds":["0.0.0.0"],"process":"postgres","observed":["Listening"],"declared":[],"status":"observed","scan":"open"}]},{"environmentId":"e2","name":"db-1","state":"ok","addresses":[],"ports":[]}],"open":1,"high":1}`))
		case "/api/firewall/exposure/findings":
			if r.URL.Query().Get("server") != "e1" || r.URL.Query().Get("status") != "open" {
				t.Errorf("query %s", r.URL.RawQuery)
			}
			w.Write([]byte(`[{"server":"web-1","kind":"unexpected_port","key":"tcp/5432","severity":"high","title":"Unexpected Open Port","status":"open","ownerName":""}]`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
	}))
	defer srv.Close()
	var out, errOut bytes.Buffer
	c := &CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Getenv: func(k string) string {
		return map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test"}[k]
	}}
	if code := c.Run(context.Background(), []string{"firewall", "exposure", "--server", "web-1"}); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	s := out.String()
	for _, want := range []string{"100.24.0.10 (connection)", "5432/tcp", "Observed only", "postgres", "1 open findings"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "db-1") {
		t.Fatal("printed another Server")
	}
	out.Reset()
	if code := c.Run(context.Background(), []string{"firewall", "findings", "--server", "web-1", "--status", "open"}); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Unexpected Open Port") {
		t.Fatalf("findings:\n%s", out.String())
	}
}

// TestFirewallRuleSets prints rule sets with their Servers' drift, and the
// changes of the Server named on the command line; it only reads.
func TestFirewallRuleSets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != "GET" {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
		switch r.URL.Path {
		case "/api/firewall/rulesets":
			w.Write([]byte(`[{"name":"Web Servers","version":3,"rules":[{"id":"ssh","text":"Allow incoming TCP on 22"}],"servers":[{"name":"web-1","drift":"in_sync"}]}]`))
		case "/api/firewall":
			w.Write([]byte(`{"servers":[{"environmentId":"e1","name":"web-1","state":"ok"}],"recent":[]}`))
		case "/api/firewall/changes":
			if r.URL.Query().Get("server") != "e1" {
				t.Errorf("query %s", r.URL.RawQuery)
			}
			w.Write([]byte(`[{"server":"web-1","kind":"apply","ruleSetName":"Web Servers","state":"rolled_back","message":"Core did not confirm within 120 seconds","requestedByName":"kim","createdAt":"2026-12-10T12:00:00Z"}]`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
	}))
	defer srv.Close()
	var out, errOut bytes.Buffer
	c := &CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Getenv: func(k string) string {
		return map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test"}[k]
	}}
	if code := c.Run(context.Background(), []string{"firewall", "rulesets"}); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "web-1 (in sync)") || !strings.Contains(out.String(), "Web Servers") {
		t.Fatalf("rulesets:\n%s", out.String())
	}
	out.Reset()
	if code := c.Run(context.Background(), []string{"firewall", "changes", "--server", "web-1"}); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "rolled back: Core did not confirm") {
		t.Fatalf("changes:\n%s", out.String())
	}
}

// TestFirewallFeedsAndResponses prints threat intel feeds, and active
// response rules and responses of the rule named; it only reads.
func TestFirewallFeedsAndResponses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != "GET" {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
		switch r.URL.Path {
		case "/api/firewall/threat-intel":
			w.Write([]byte(`{"feeds":[{"name":"Spamhaus DROP","kind":"spamhaus_drop","enabled":true,"action":"block","confidence":95,"state":"ok","entries":1200,"matched24h":3,"syncedAt":"2026-12-10T12:00:00Z"}],"matches":[]}`))
		case "/api/firewall/response":
			rules := `[{"id":"r1","name":"SSH Brute Force","mode":"dry_run","text":"20 refusals within 10 minutes: ban for 4 hours by CrowdSec","bans24h":0,"dryRuns24h":2}]`
			responses := `[]`
			if r.URL.Query().Get("rule") == "r1" {
				responses = `[{"ruleName":"SSH Brute Force","address":"203.0.113.10","state":"dry_run","events":24,"createdAt":"2026-12-10T12:00:00Z","expiresAt":"2026-12-10T16:00:00Z"}]`
			}
			w.Write([]byte(`{"on":false,"rules":` + rules + `,"responses":` + responses + `}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
	}))
	defer srv.Close()
	var out, errOut bytes.Buffer
	c := &CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Getenv: func(k string) string {
		return map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test"}[k]
	}}
	if code := c.Run(context.Background(), []string{"firewall", "feeds"}); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Spamhaus DROP") || !strings.Contains(out.String(), "spamhaus drop") {
		t.Fatalf("feeds:\n%s", out.String())
	}
	out.Reset()
	if code := c.Run(context.Background(), []string{"firewall", "responses", "--rule", "ssh brute force"}); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	s := out.String()
	for _, want := range []string{"Active response is off", "dry run", "203.0.113.10", "ban for 4 hours"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q:\n%s", want, s)
		}
	}
	if code := c.Run(context.Background(), []string{"firewall", "responses", "--rule", "nope"}); code == 0 {
		t.Fatal("an unknown rule was accepted")
	}
}

func TestFirewallIDS(t *testing.T) {
	var hours string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != "GET" || r.URL.Path != "/api/firewall/ids" {
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
		hours = r.URL.Query().Get("hours")
		w.Write([]byte(`{"servers":[{"name":"web-1","state":"ok","engines":[{"engine":"suricata","state":"running","mode":"ids"}],"ruleSetName":"Web Servers","drift":"none"}],
"totals":{"alerts":3,"high":1,"medium":2,"low":0},"signatures":[{"sid":2001219,"signature":"ET SCAN Potential SSH Scan","severity":1,"alerts":3,"sources":2}],"coverage":"Suricata blocks nothing."}`))
	}))
	defer srv.Close()
	var out, errOut bytes.Buffer
	c := &CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut, Getenv: func(k string) string {
		return map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test"}[k]
	}}
	if code := c.Run(context.Background(), []string{"firewall", "ids"}); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	s := out.String()
	for _, want := range []string{"web-1", "suricata running ids", "Web Servers", "3 alerts in 24 hours: 1 high", "2001219", "blocks nothing"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q:\n%s", want, s)
		}
	}
	if hours != "24" {
		t.Fatalf("hours %q", hours)
	}
	if code := c.Run(context.Background(), []string{"firewall", "ids", "--hours", "5"}); code == 0 {
		t.Fatal("--hours 5 was accepted")
	}
}
