package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// TestCloudReadsOnly reads Cloud with GET requests only, and prints what a
// provider named without its control characters.
func TestCloudReadsOnly(t *testing.T) {
	methods, saved := []string{}, ""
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
		case "/api/cloud/resources":
			w.Write([]byte(`{"resources":[{"kind":"volume","name":"data\u001b[2J","connection":"Main","sizeGb":50,"monthly":"2.20","currency":"EUR","origin":"found"}],"restricted":false}`))
		case "/api/cloud/spend":
			w.Write([]byte(`{"month":"2026-12","by":"customer","since":"2026-12-01","totals":[{"currency":"EUR","servers":2,"spent":"5.10","forecast":"7.58"}],"rows":[{"label":"Acme","currency":"EUR","servers":1,"spent":"2.50","forecast":"3.79","revenue":"12.50","margin":"8.71"}]}`))
		case "/api/cloud/quotas":
			w.Write([]byte(`[{"connection":"Main","name":"Servers","used":9,"most":10,"percent":90}]`))
		case "/api/cloud/providers/c1/catalog":
			w.Write([]byte(`{"currency":"EUR","types":[{"id":"cx32","vcpus":4,"memoryMb":8192,"diskGb":80,"prices":{"nbg1":"6.80"}},{"id":"cx22","vcpus":2,"memoryMb":4096,"diskGb":40,"prices":{"nbg1":"3.79"},"allowed":true},{"id":"old","prices":{"nbg1":"1.00"},"deprecated":true}]}`))
		case "/api/cloud/settings":
			if r.Method == "PUT" {
				in, _ := io.ReadAll(r.Body)
				saved = string(in)
			}
			w.Write([]byte(`{"paused":false,"approveCreate":true,"version":3}`))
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
		{[]string{"cloud", "resources", "--kind", "volume"}, "50 GB"},
		{[]string{"cloud", "spend", "--by", "customer"}, "8.71"},
		{[]string{"cloud", "limits"}, "9 of 10"},
		{[]string{"cloud", "prices", "--connection", "main", "--json"}, "\"type\": \"cx22\""},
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
	// The kill switch is the one thing it changes, and only on.
	if code, _ := run("cloud", "stop-all"); code != 2 || saved != "" {
		t.Fatal("stopped without a reason:", code, saved)
	}
	if code, out := run("cloud", "stop-all", "--reason", "Runaway pool"); code != 0 || !strings.Contains(saved, `"paused":true`) || !strings.Contains(saved, `"pauseReason":"Runaway pool"`) || !strings.Contains(saved, `"version":3`) || !strings.Contains(saved, `"approveCreate":true`) {
		t.Fatalf("stop-all: %d %q %q", code, out, saved)
	}
}
