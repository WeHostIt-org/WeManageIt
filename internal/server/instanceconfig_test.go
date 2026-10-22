package server

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/cli"
)

// TestInstanceConfiguration exports the instance and worker configuration
// as YAML, plans and applies documents through the same API as the UI
// (settings merged, worker groups created, updated, kept or pruned), says
// why a document or a change is refused, and drives it all from wmi.
func TestInstanceConfiguration(t *testing.T) {
	f := newInfraFixture(t, "instancecfg", nil)
	var key struct{ Key string }
	f.decode(f.call(f.admin, "POST", "/api/me/api-keys", map[string]any{"name": "config", "role": "admin", "days": 1}, 201), &key)
	f.call(f.admin, "POST", "/api/worker-groups", map[string]any{"name": "legacy", "tags": []string{"old"}}, 200)
	var exp struct{ Document string }
	f.decode(f.call(f.admin, "GET", "/api/instance/config", nil, 200), &exp)
	for _, want := range []string{"apiVersion: wemanageit.io/v1", "kind: Instance", "executions:", "concurrency: 2", "serviceLogs:", "monitoring:", "general:", "workerGroups:", "- name: legacy"} {
		if !strings.Contains(exp.Document, want) {
			t.Fatalf("export lacks %q:\n%s", want, exp.Document)
		}
	}
	if strings.Contains(exp.Document, "token") || strings.Contains(exp.Document, "version") {
		t.Fatalf("export carries tokens or versions:\n%s", exp.Document)
	}

	env := map[string]string{"WMI_CONFIG": filepath.Join(t.TempDir(), "cli.json"), "WMI_URL": f.srv.URL, "WMI_API_KEY": key.Key}
	wmi := func(args ...string) (int, string, string) {
		t.Helper()
		var out, errs bytes.Buffer
		c := &cli.CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs, Getenv: func(k string) string { return env[k] }, PollInterval: 50 * time.Millisecond}
		ctx, cancel := context.WithTimeout(f.ctx, time.Minute)
		defer cancel()
		code := c.Run(ctx, args)
		return code, out.String(), errs.String()
	}
	dir := t.TempDir()
	if code, _, errs := wmi("instance", "export", "--out", filepath.Join(dir, "current.yaml")); code != 0 {
		t.Fatalf("export: %d %s", code, errs)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "current.yaml")); string(b) != exp.Document {
		t.Fatal("exported files differ")
	}
	// Applying the export changes nothing.
	if code, out, _ := wmi("instance", "plan", "-f", filepath.Join(dir, "current.yaml")); code != 0 || !strings.Contains(out, "No changes") {
		t.Fatalf("plan of the export: %d %s", code, out)
	}

	doc := `apiVersion: wemanageit.io/v1
kind: Instance
spec:
  executions:
    concurrency: 4
    coreTags: ["", "core"]
  serviceLogs:
    retentionDays: 14
  workerGroups:
    - name: gpu
      description: GPU machines
      tags: [gpu]
      concurrency: 3
`
	file := filepath.Join(dir, "instance.yaml")
	os.WriteFile(file, []byte(doc), 0o600)
	code, out, _ := wmi("instance", "plan", "-f", file)
	if code != 0 || !strings.Contains(out, "update  executions") || !strings.Contains(out, "concurrency: 2 → 4") || !strings.Contains(out, "create  worker group gpu") ||
		!strings.Contains(out, "keep    worker group legacy") || !strings.Contains(out, "3 changes.") {
		t.Fatalf("plan %d:\n%s", code, out)
	}
	// apply without --yes shows the plan and changes nothing.
	if code, _, errs := wmi("instance", "apply", "-f", file); code != 1 || !strings.Contains(errs, "--yes") {
		t.Fatalf("apply without --yes: %d %s", code, errs)
	}
	var jobs struct{ Concurrency int }
	f.decode(f.call(f.admin, "GET", "/api/jobs/settings", nil, 200), &jobs)
	if jobs.Concurrency != 2 {
		t.Fatal("changed without --yes")
	}
	if code, out, errs := wmi("instance", "apply", "-f", file, "--prune", "--yes"); code != 0 || !strings.Contains(out, "Applied 4 changes.") || !strings.Contains(out, "delete  worker group legacy") {
		t.Fatalf("apply: %d %s %s", code, out, errs)
	}
	var settings struct {
		Concurrency    int
		TimeoutMinutes int
		CoreTags       []string
	}
	f.decode(f.call(f.admin, "GET", "/api/jobs/settings", nil, 200), &settings)
	if settings.Concurrency != 4 || settings.TimeoutMinutes != 30 || len(settings.CoreTags) != 2 {
		t.Fatalf("settings %+v (fields left out must keep their values)", settings)
	}
	var groups []struct {
		Name        string
		Concurrency int
		Description string
	}
	f.decode(f.call(f.admin, "GET", "/api/worker-groups", nil, 200), &groups)
	if len(groups) != 1 || groups[0].Name != "gpu" || groups[0].Concurrency != 3 {
		t.Fatalf("groups %+v", groups)
	}
	if code, out, _ := wmi("instance", "plan", "-f", file, "--prune"); code != 0 || !strings.Contains(out, "No changes") {
		t.Fatalf("after apply: %d %s", code, out)
	}

	// An update merges over the group; a refused change is reported and
	// the others still apply.
	os.WriteFile(file, []byte(strings.Replace(doc, "concurrency: 3", "concurrency: 99", 1)+"  monitoring:\n    intervalSeconds: 120\n"), 0o600)
	code, out, _ = wmi("instance", "apply", "-f", file, "--yes")
	if code != 1 || !strings.Contains(out, "failed: Each worker runs 1–64 executions at once") {
		t.Fatalf("refused change: %d %s", code, out)
	}
	var mon struct{ IntervalSeconds int }
	f.decode(f.call(f.admin, "GET", "/api/monitoring/settings", nil, 200), &mon)
	if mon.IntervalSeconds != 120 {
		t.Fatalf("the other change did not apply: %+v", mon)
	}

	// Invalid documents are refused with every problem.
	var plan struct{ Problems []string }
	f.decode(f.call(f.admin, "POST", "/api/instance/config/plan", map[string]any{"document": "apiVersion: v0\nkind: Instance\nspec:\n  executions:\n    workers: 3\n  colours: {}\n  workerGroups:\n    - tags: [x]\n"}, 400), &plan)
	if len(plan.Problems) != 4 {
		t.Fatalf("problems %v", plan.Problems)
	}
	f.call(f.admin, "POST", "/api/instance/config/plan", map[string]any{"document": "spec: [unclosed"}, 400)
	viewer := f.user("cfg-viewer", "viewer")
	f.call(viewer, "GET", "/api/instance/config", nil, 403)
	f.call(viewer, "POST", "/api/instance/config/apply", map[string]any{"document": doc}, 403)
	var audited int
	f.app.Jobs.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='instance.config.apply'`).Scan(&audited)
	if audited != 2 {
		t.Fatalf("%d audit entries", audited)
	}
}
