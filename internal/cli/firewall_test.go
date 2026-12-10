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
