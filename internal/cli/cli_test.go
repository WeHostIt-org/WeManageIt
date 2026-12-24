package cli

import (
	"bytes"
	"context"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"wemanageit/internal/modules/api"
)

func TestParseAcceptsInterleavedFlags(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	detach := fs.Bool("detach", false, "")
	var pairs multi
	fs.Var(&pairs, "arg", "")
	rest, err := parse(fs, []string{"run", "--arg", "a=1", "report", "--detach", "--arg=b=2"})
	if err != nil || !reflect.DeepEqual(rest, []string{"run", "report"}) || !*detach || !reflect.DeepEqual([]string(pairs), []string{"a=1", "b=2"}) {
		t.Fatalf("rest=%v detach=%v pairs=%v err=%v", rest, *detach, pairs, err)
	}
	if _, err = parse(fs, []string{"--unknown"}); err == nil {
		t.Fatal("unknown flag accepted")
	}
}

func TestParseStopsAtDashes(t *testing.T) {
	for _, c := range []struct{ args, rest, name string }{
		{"check --name x -- --detach -f", "check --detach -f", "x"},
		{"check -- a --name y", "check a --name y", ""},
		{"--name -- file --detach", "file", "--"},
		{"--detach -- --", "--", ""},
	} {
		fs := flag.NewFlagSet("t", flag.ContinueOnError)
		fs.Bool("detach", false, "")
		name := fs.String("name", "", "")
		rest, err := parse(fs, strings.Fields(c.args))
		if err != nil || strings.Join(rest, " ") != c.rest || *name != c.name {
			t.Errorf("%s: rest %q, name %q, %v", c.args, rest, *name, err)
		}
	}
}

func TestNewOutputFollowsTruncatedTail(t *testing.T) {
	if got := newOutput("one\n", "one\ntwo\n"); got != "two\n" {
		t.Fatalf("append: %q", got)
	}
	printed := strings.Repeat("a", 1000) + "marker-line\n"
	next := "[Earlier output truncated; showing the latest 64 KiB]\n" + printed[300:] + "new\n"
	if got := newOutput(printed, next); got != "new\n" {
		t.Fatalf("truncated: %q", got)
	}
	if got := newOutput("gone", "fresh"); got != "\nfresh" {
		t.Fatalf("unrelated: %q", got)
	}
}

func TestOperationsMatchActionsClient(t *testing.T) {
	names := map[string]bool{}
	for _, op := range api.Operations() {
		if names[op.Name] {
			t.Fatalf("duplicate operation %s", op.Name)
		}
		names[op.Name] = true
		if strings.HasPrefix(op.Access, "session") || op.Access == "public" || op.Status == 101 {
			t.Fatalf("%s is not callable with an API key", op.Name)
		}
		if strings.Count(op.Path, "{") != len(op.Params) {
			t.Fatalf("%s parameters %v", op.Path, op.Params)
		}
	}
	for _, n := range []string{"listEnvironments", "runAction", "queueComposeAction", "queueProcedure", "cancelExecution"} {
		if !names[n] {
			t.Fatalf("missing %s", n)
		}
	}
}

// TestChangesTimeline lists what changed and what changed before a problem.
func TestChangesTimeline(t *testing.T) {
	calls := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.String())
		w.Write([]byte(`{"minutes":120,"hidden":2,"next":"c1","changes":[{"at":"2026-12-01T10:00:00Z","area":"restarts","summary":"Container restarted","actor":"ada","state":"succeeded","why":"On this object, 5 minutes before"}]}`))
	}))
	defer srv.Close()
	run := func(args ...string) (int, string, string) {
		env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(t.TempDir(), "c.json")}
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		return c.Run(context.Background(), args), stdout.String(), stderr.String()
	}
	code, out, errs := run("changes", "list", "--areas", "restarts", "--search", "web", "--limit", "5")
	if code != 0 || !strings.Contains(out, "restarts\tContainer restarted\tada\tsucceeded") || !strings.Contains(errs, "2 more you may not read") || !strings.Contains(errs, "older ones") {
		t.Fatalf("list %d %q %q", code, out, errs)
	}
	code, out, errs = run("changes", "related", "stack:x", "--minutes", "30")
	if code != 0 || !strings.Contains(out, "On this object, 5 minutes before") || !strings.Contains(errs, "not known to be the cause") {
		t.Fatalf("related %d %q %q", code, out, errs)
	}
	if len(calls) != 2 || calls[0] != "/api/changes/timeline?areas=restarts&limit=5&q=web" || calls[1] != "/api/changes/related?minutes=30&object=stack%3Ax" {
		t.Fatalf("calls %q", calls)
	}
	for _, bad := range [][]string{{"changes", "related"}, {"changes", "related", "stack"}, {"changes", "list", "extra"}} {
		if code, _, _ = run(bad...); code != 2 {
			t.Fatalf("%v: %d", bad, code)
		}
	}
}

// TestSLO lists SLOs, reads one, its breaches and a report.
func TestSLO(t *testing.T) {
	calls := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.String())
		one := `{"id":"s1","name":"Shop","serviceName":"Checkout","target":0.999,"standing":{"state":"low","achieved":0.9992,"budgetRemaining":0.2,"remainingMinutes":8.6,"burnRates":{"1h":2.5,"6h":null}}}`
		switch {
		case r.URL.Path == "/api/observe/slos":
			w.Write([]byte("[" + one + `,{"id":"s2","name":"Secret","target":0.9,"hidden":true,"standing":null}]`))
		case r.URL.Path == "/api/observe/slos/s1":
			w.Write([]byte(one))
		case r.URL.Path == "/api/observe/slo-breaches":
			w.Write([]byte(`[{"slo":"Shop","startedAt":"2026-11-01T10:00:00Z","endedAt":null,"worst":-0.5}]`))
		case r.URL.Query().Get("format") == "csv":
			w.Write([]byte("SLO,Target\nShop,99.9%\n"))
		case r.URL.Query().Get("format") == "pdf":
			w.Write([]byte("%PDF-1.3"))
		default:
			w.Write([]byte(`{"period":"2026-11","items":[]}`))
		}
	}))
	defer srv.Close()
	run := func(args ...string) (int, string, string) {
		env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(t.TempDir(), "c.json")}
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		return c.Run(context.Background(), args), stdout.String(), stderr.String()
	}
	file := filepath.Join(t.TempDir(), "report.pdf")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"slo", "list", "--state", "low"}, "Shop\tlow\ttarget 99.900%\tachieved 99.920%\tbudget left 20.000%\tCheckout"},
		{[]string{"slo", "list"}, "Secret\thidden\ttarget 90.000%\tachieved -"},
		{[]string{"slo", "show", "s1"}, "Burn rate 1h\t2.50x"},
		{[]string{"slo", "show", "s1", "--json"}, `"budgetRemaining"`},
		{[]string{"slo", "breaches", "--open"}, "still going on\tShop\tworst -50.000%"},
		{[]string{"slo", "report", "--month", "2026-11"}, `"period"`},
		{[]string{"slo", "report", "--format", "csv"}, "Shop,99.9%"},
		{[]string{"slo", "report", "--format", "pdf", "--out", file}, ""},
	} {
		if code, out, errs := run(c.args...); code != 0 || !strings.Contains(out, c.want) {
			t.Fatalf("%v: %d %q %q", c.args, code, out, errs)
		}
	}
	if b, err := os.ReadFile(file); err != nil || !strings.HasPrefix(string(b), "%PDF") {
		t.Fatalf("%q %v", b, err)
	}
	if calls[0] != "GET /api/observe/slos?state=low" || calls[4] != "GET /api/observe/slo-breaches?open=1" || calls[5] != "GET /api/observe/slo-reports?month=2026-11" {
		t.Fatalf("calls %q", calls)
	}
	for _, bad := range [][]string{{"slo"}, {"slo", "delete", "s1"}, {"slo", "show"}, {"slo", "list", "extra"}, {"slo", "report", "--format", "xml"}, {"slo", "report", "--format", "pdf"}} {
		if code, _, _ := run(bad...); code != 2 {
			t.Fatalf("%v: %d", bad, code)
		}
	}
}

// TestReadiness lists scorecards, reads one and the overview, exports and
// evaluates.
func TestReadiness(t *testing.T) {
	calls := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.String())
		one := `{"id":"s1","name":"Shop","ownerName":"Payments","tier":1,"score":55,"change":-12,"level":{"id":"level-1","name":"Started"},"checks":[{"name":"Runbook","state":"fail","detail":"None","fix":"Attach one"},{"name":"Owner","state":"pass"}],"shortfalls":[{"rule":"Tier 1","level":"Ready","blocks":true}]}`
		switch r.URL.Path {
		case "/api/readiness/services":
			w.Write([]byte("[" + one + `,{"id":"s2","name":"Blog","score":0,"level":null,"checks":[],"shortfalls":[]}]`))
		case "/api/readiness/services/s1":
			w.Write([]byte(one))
		case "/api/readiness/export":
			w.Write([]byte("Service,Score\nShop,55\n"))
		case "/api/readiness/evaluate":
			w.Write([]byte(`{"evaluatedAt":"2026-12-20T10:00:00Z"}`))
		default:
			w.Write([]byte(`{"services":2,"score":27,"below":1,"gaps":[{"name":"Runbook","services":1,"applies":2}],"slipped":[{"name":"Shop","from":67,"to":55,"lost":["Runbook"]}]}`))
		}
	}))
	defer srv.Close()
	run := func(args ...string) (int, string, string) {
		env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(t.TempDir(), "c.json")}
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		return c.Run(context.Background(), args), stdout.String(), stderr.String()
	}
	file := filepath.Join(t.TempDir(), "readiness.csv")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"readiness", "list", "--tier", "1", "--below"}, "s1\tShop\t55\tStarted\ttier 1\tPayments\t1 not met\tbelow Tier 1"},
		{[]string{"readiness", "list"}, "s2\tBlog\t0\tno level\tno tier"},
		{[]string{"readiness", "show", "s1"}, "fail\tRunbook\tNone\tAttach one"},
		{[]string{"readiness", "show", "s1", "--json"}, `"score"`},
		{[]string{"readiness", "overview"}, "Slipped this week\tShop\t67 to 55\tRunbook"},
		{[]string{"readiness", "export"}, "Shop,55"},
		{[]string{"readiness", "export", "--format", "json", "--out", file}, ""},
		{[]string{"readiness", "evaluate"}, ""},
	} {
		if code, out, errs := run(c.args...); code != 0 || !strings.Contains(out, c.want) {
			t.Fatalf("%v: %d %q %q", c.args, code, out, errs)
		}
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
	if calls[0] != "GET /api/readiness/services?below=1&tier=1" || calls[6] != "GET /api/readiness/export?format=json" || calls[7] != "POST /api/readiness/evaluate" {
		t.Fatalf("calls %q", calls)
	}
	for _, bad := range [][]string{{"readiness"}, {"readiness", "delete"}, {"readiness", "show"}, {"readiness", "list", "extra"}, {"readiness", "export", "--format", "pdf"}} {
		if code, _, _ := run(bad...); code != 2 {
			t.Fatalf("%v: %d", bad, code)
		}
	}
}

// TestChangesICalToken makes, shows and revokes the feed address.
func TestChangesICalToken(t *testing.T) {
	calls := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch r.Method + " " + r.URL.Path {
		case "POST /api/changes/ical-token":
			w.WriteHeader(201)
			w.Write([]byte(`{"url":"https://wmi.test/api/changes/calendar.ics?token=wmical_x","hint":"_x"}`))
		case "GET /api/changes/ical-token":
			w.Write([]byte(`{"active":true,"token":{"hint":"_x","createdAt":"2026-12-09T10:00:00Z"}}`))
		case "POST /api/changes/ical-token/revoke":
			w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(t.TempDir(), "c.json")}
	run := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		return c.Run(context.Background(), args), stdout.String(), stderr.String()
	}
	code, out, errs := run("changes", "ical-token", "create", "--kinds", "freezes,planned")
	if code != 0 || !strings.Contains(out, "token=wmical_x&kinds=freezes%2Cplanned") || !strings.Contains(errs, "keep it secret") {
		t.Fatalf("create %d %q %q", code, out, errs)
	}
	if code, out, _ = run("changes", "ical-token", "show"); code != 0 || !strings.Contains(out, "ending _x") || !strings.Contains(out, "never") {
		t.Fatalf("show %d %q", code, out)
	}
	if code, out, _ = run("changes", "ical-token", "revoke"); code != 0 || !strings.Contains(out, "Revoked") {
		t.Fatalf("revoke %d %q", code, out)
	}
	if code, _, _ = run("changes", "ical-token"); code != 2 {
		t.Fatalf("usage %d", code)
	}
	if len(calls) != 3 {
		t.Fatalf("calls %v", calls)
	}
}

// TestImportKomodo converts a file to Resource Sync TOML and reports what
// needs attention, without contacting any server.
func TestImportKomodo(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "komodo.toml"), filepath.Join(dir, "sync.toml")
	os.WriteFile(in, []byte("[[stack]]\nname = \"web\"\n[stack.config]\nserver = \"old\"\nfile_contents = \"services: {}\"\n\n[[procedure]]\nname = \"p\"\n"), 0600)
	var stdout, stderr bytes.Buffer
	c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr}
	if code := c.Run(context.Background(), []string{"import", "komodo", in, "--map", "old=production", "--out", out}); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	b, _ := os.ReadFile(out)
	if !strings.Contains(string(b), `environment = "production"`) || !strings.Contains(stderr.String(), "Converted 1 stack(s)") || !strings.Contains(stderr.String(), "1 procedure resource(s)") {
		t.Fatalf("output %s\nreport %s", b, stderr.String())
	}
	if code := c.Run(context.Background(), []string{"import", "portainer", "--url", "https://p"}); code == 0 {
		t.Fatal("portainer without a token succeeded")
	}
}
