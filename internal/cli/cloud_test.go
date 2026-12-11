package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// TestCloudReadsOnly reads Cloud with GET requests only, and prints what a
// provider named without its control characters.
func TestCloudReadsOnly(t *testing.T) {
	methods := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		switch r.URL.Path {
		case "/api/cloud":
			w.Write([]byte(`{"settings":{"paused":true,"pausedBy":"lee"},"connections":[{"name":"Main","provider":"hetzner","state":"ok","actions":true,"servers":2,"created":1,"maxServers":3,"currency":"EUR","createdMonthly":"3.79","maxMonthly":"30"}],"kinds":{"managed":1,"unmanaged":1},"monthly":{"EUR":"7.58"}}`))
		case "/api/cloud/providers":
			w.Write([]byte(`[{"id":"c1","name":"Main"}]`))
		case "/api/cloud/servers":
			w.Write([]byte(`{"servers":[{"name":"web-1\u001b[2J","connection":"Main","kind":"managed","status":"off","type":"cx22","location":"nbg1","monthly":"3.79","currency":"EUR"}],"restricted":true}`))
		case "/api/cloud/pools":
			w.Write([]byte(`[{"name":"game","connection":"Main","mode":"simulate","state":"stopped","stopReason":"Anomaly brake","size":1,"minSize":1,"maxSize":3,"type":"cx22","location":"nbg1"}]`))
		case "/api/cloud/operations":
			w.Write([]byte(`[{"kind":"resize","origin":"manual","serverName":"web-1","connection":"Main","state":"done","request":{"type":"cx32"},"requestedBy":"kim","createdAt":"2026-12-10T10:00:00Z"}]`))
		case "/api/cloud/findings":
			w.Write([]byte(`{"findings":[{"kind":"stopped","name":"web-1","connection":"Main","monthly":"3.79","currency":"EUR","reason":"Stopped; the provider still bills a stopped server"}],"monthly":{"EUR":"3.79"}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(t.TempDir(), "c.json")}
	run := func(args ...string) (int, string) {
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		return c.Run(context.Background(), args), stdout.String() + stderr.String()
	}
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"cloud", "overview"}, "stopped by the kill switch (lee)"},
		{[]string{"cloud", "servers", "--connection", "main", "--kind", "managed"}, "Only cloud servers linked"},
		{[]string{"cloud", "pools"}, "stopped: Anomaly brake"},
		{[]string{"cloud", "activity"}, "resize to cx32"},
		{[]string{"cloud", "findings"}, "Nothing is changed"},
		{[]string{"cloud", "findings", "--json"}, `"kind": "stopped"`},
	}
	for _, tc := range cases {
		code, out := run(tc.args...)
		if code != 0 || !strings.Contains(out, tc.want) {
			t.Fatalf("%v: %d %q", tc.args, code, out)
		}
		if strings.Contains(out, "\x1b") {
			t.Fatalf("%v printed a control character: %q", tc.args, out)
		}
	}
	if code, _ := run("cloud", "destroy", "web-1"); code != 2 {
		t.Fatal("an unknown subcommand is not a usage error:", code)
	}
	for _, m := range methods {
		if !strings.HasPrefix(m, "GET ") {
			t.Fatal("the CLI changed something:", m)
		}
	}
	if !strings.Contains(strings.Join(methods, " "), "provider=c1") {
		t.Fatal("the connection was not found by name:", methods)
	}
}
