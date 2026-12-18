package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// TestIacPlanWait: wmi iac plan --wait queues a plan, follows the run and
// prints its changes; a failed plan exits non-zero.
func TestIacPlanWait(t *testing.T) {
	state, limit, tool := "planned", "", ""
	polls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/iac/environments/env1/plan":
			var in map[string]string
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in["commit"] != "" || in["limit"] != limit {
				t.Errorf("input %v", in)
			}
			w.WriteHeader(202)
			w.Write([]byte(`{"id":"run1","state":"queued"}`))
		case r.Method == "GET" && r.URL.Path == "/api/iac/runs/run1":
			polls++
			s := "running"
			if polls > 1 {
				s = state
			}
			json.NewEncoder(w).Encode(map[string]any{"id": "run1", "state": s, "output": "Plan: 1 to add\n",
				"summary": map[string]int{"add": 1}, "error": "init failed",
				"changes": []map[string]string{{"address": "fake_database.main", "action": "create"}}, "tool": tool,
				"hosts": []map[string]any{{"host": "web-1", "ok": 2, "changed": 1}},
				"tasks": []map[string]any{{"task": "Install nginx", "status": "changed", "hosts": []string{"web-1"}, "more": 2}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(t.TempDir(), "c.json")}
	run := func(args ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		return c.Run(context.Background(), args), stdout.String(), stderr.String()
	}
	if code, out, errs := run("iac", "plan", "env1"); code != 0 || !strings.Contains(out, "run1") {
		t.Fatalf("plan %d %q %q", code, out, errs)
	}
	code, out, errs := run("iac", "plan", "env1", "--wait")
	if code != 0 || !strings.Contains(out, "create   fake_database.main") || !strings.Contains(out, "planned: +1 ~0 -0") {
		t.Fatalf("wait %d %q %q", code, out, errs)
	}
	state, polls = "failed", 0
	if code, _, _ := run("iac", "plan", "env1", "--wait"); code == 0 {
		t.Fatal("a failed plan exited 0")
	}
	// An Ansible check on some hosts: counts per host and task.
	state, polls, limit, tool = "planned", 0, "web-1,tag_db", "ansible"
	code, out, errs = run("iac", "plan", "env1", "--limit", "web-1,tag_db", "--wait")
	if code != 0 || !strings.Contains(out, "ok=2 changed=1") || !strings.Contains(out, "Install nginx on web-1 and 2 more") || !strings.Contains(out, "planned: 0 changes expected") {
		t.Fatalf("check %d %q %q", code, out, errs)
	}
	if code, _, _ := run("iac", "nothing"); code == 0 {
		t.Fatal("an unknown iac command exited 0")
	}
}

// TestIacReview: wmi iac review prints the changed files and the diff, and
// says approving happens in the web app.
func TestIacReview(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/iac/runs/run1/review":
			json.NewEncoder(w).Encode(map[string]any{"commit": "abc", "branch": "main", "base": "def", "approvable": true, "diff": "+resource\n",
				"files": []map[string]any{{"path": "infra/main.tf", "status": "M", "shown": true}, {"path": "README.md", "status": "M"}}})
		case "/api/iac/networks":
			json.NewEncoder(w).Encode([]map[string]any{{"id": "n1", "server": "runner", "name": "iac-egress", "untrusted": true}})
		case "/api/iac/drift":
			if r.URL.Query().Get("state") != "open" {
				http.Error(w, "state", 400)
				return
			}
			json.NewEncoder(w).Encode([]map[string]any{{"id": "d1", "project": "network", "environment": "production", "state": "open", "changes": 3}})
		case "/api/iac/policies":
			json.NewEncoder(w).Encode([]map[string]any{{"id": "p1", "name": "No destroys", "enforcement": "deny", "environments": []string{}, "enabled": true},
				{"id": "p2", "name": "Tags", "enforcement": "warn", "environments": []string{"e1"}, "environmentNames": []string{"network / staging"}, "enabled": true}})
		case "/api/iac/resources":
			if r.URL.Query().Get("cloud") != "hetzner" {
				http.Error(w, "cloud", 400)
				return
			}
			json.NewEncoder(w).Encode([]map[string]any{{"project": "network", "environment": "production", "address": "hcloud_server.web[0]", "type": "hcloud_server", "externalId": "4711", "addresses": []string{"192.0.2.10"}}})
		case "/api/cloud/servers":
			if r.URL.Query().Get("iac") != "unmanaged" {
				http.Error(w, "iac", 400)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"servers": []map[string]any{{"name": "old-db", "connection": "Hetzner", "provider": "hetzner", "externalId": "99", "origin": "found"}}})
		case "/api/iac/waivers":
			json.NewEncoder(w).Encode([]map[string]any{{"id": "w1", "policy": "No destroys", "project": "network", "environment": "production", "expiresAt": "2027-01-01T00:00:00Z"}})
		case "/api/iac/runs/run1/policies":
			json.NewEncoder(w).Encode([]map[string]any{{"name": "No destroys", "source": "admin", "outcome": "fail", "messages": []string{"edge is destroyed"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(t.TempDir(), "c.json")}
	run := func(args ...string) (int, string) {
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		return c.Run(context.Background(), args), stdout.String()
	}
	if code, out := run("iac", "review", "run1"); code != 0 || !strings.Contains(out, "M README.md (not shown)") || !strings.Contains(out, "+resource") || !strings.Contains(out, "web app") {
		t.Fatalf("review %d %q", code, out)
	}
	if code, out := run("iac", "networks"); code != 0 || !strings.Contains(out, "iac-egress") || !strings.Contains(out, "yes") {
		t.Fatalf("networks %d %q", code, out)
	}
	if code, out := run("iac", "drift", "--state", "open"); code != 0 || !strings.Contains(out, "network · production") || !strings.Contains(out, "3") {
		t.Fatalf("drift %d %q", code, out)
	}
	if code, out := run("iac", "policies"); code != 0 || !strings.Contains(out, "No destroys") || !strings.Contains(out, "all") || !strings.Contains(out, "2027-01-01") {
		t.Fatalf("policies %d %q", code, out)
	}
	if code, out := run("iac", "policies"); code != 0 || !strings.Contains(out, "network / staging") {
		t.Fatalf("policy environments by name %d %q", code, out)
	}
	if code, out := run("iac", "resources", "--cloud", "hetzner"); code != 0 || !strings.Contains(out, "hcloud_server.web[0]") || !strings.Contains(out, "4711") || !strings.Contains(out, "192.0.2.10") {
		t.Fatalf("resources %d %q", code, out)
	}
	if code, out := run("iac", "unmanaged"); code != 0 || !strings.Contains(out, "old-db") || !strings.Contains(out, "found") {
		t.Fatalf("unmanaged %d %q", code, out)
	}
	if code, out := run("iac", "policy-results", "run1"); code != 0 || !strings.Contains(out, "fail") || !strings.Contains(out, "edge is destroyed") {
		t.Fatalf("policy results %d %q", code, out)
	}
}

// TestIacStateAndOutputs: wmi iac state lists versions and the lock; wmi
// iac outputs shows values and hides sensitive ones.
func TestIacStateAndOutputs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/iac/environments/env1/state":
			json.NewEncoder(w).Encode(map[string]any{"backend": "builtin", "lock": map[string]any{"holder": "token:laptop", "createdAt": "2026-12-01T10:00:00Z"},
				"versions": []map[string]any{{"id": "v2", "serial": 7, "bytes": 120, "source": "apply", "createdBy": "inc-admin", "createdAt": "2026-12-01T10:00:00Z"}}})
		case "/api/iac/environments/env1/outputs":
			json.NewEncoder(w).Encode(map[string]any{"values": []map[string]any{{"name": "endpoint", "value": "db.example.com"}, {"name": "password", "sensitive": true}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	env := map[string]string{"WMI_URL": srv.URL, "WMI_API_KEY": "wmi_test", "WMI_CONFIG": filepath.Join(t.TempDir(), "c.json")}
	run := func(args ...string) (int, string) {
		var stdout, stderr bytes.Buffer
		c := &CLI{Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Getenv: func(k string) string { return env[k] }}
		return c.Run(context.Background(), args), stdout.String()
	}
	if code, out := run("iac", "state", "env1"); code != 0 || !strings.Contains(out, "Locked by token:laptop") || !strings.Contains(out, "apply") || !strings.Contains(out, "7") {
		t.Fatalf("state %d %q", code, out)
	}
	if code, out := run("iac", "outputs", "env1"); code != 0 || !strings.Contains(out, "db.example.com") || !strings.Contains(out, "(sensitive)") {
		t.Fatalf("outputs %d %q", code, out)
	}
}
