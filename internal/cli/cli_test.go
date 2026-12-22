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
