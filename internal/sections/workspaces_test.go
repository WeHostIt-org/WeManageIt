package sections_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"wemanageit/internal/pluginkit"
	. "wemanageit/internal/sections"
)

// TestJobsHaveAWorkspace reads every kind of execution a module handles, so
// a new one cannot be left out of the Executions tab of its workspace.
func TestJobsHaveAWorkspace(t *testing.T) {
	handled := regexp.MustCompile(`[jJ]obs\.Handle(?:Long)?\("([^"]+)"`)
	seen := map[string]bool{}
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		b, err := os.ReadFile(path)
		for _, m := range handled.FindAllStringSubmatch(string(b), -1) {
			seen[m[1]] = true
		}
		return err
	})
	if err != nil || len(seen) < 50 {
		t.Fatalf("read %d kinds: %v", len(seen), err)
	}
	for kind := range seen {
		in := []string{}
		for _, ws := range pluginkit.Areas {
			if JobsIn(ws).Has(kind) {
				in = append(in, ws)
			}
		}
		if len(in) != 1 || in[0] != WorkspaceOfJob(kind) {
			t.Errorf("%s belongs to %v, WorkspaceOfJob says %q; name it in jobPrefixes or jobSections", kind, in, WorkspaceOfJob(kind))
		}
	}
}

// TestWorkspaceOf: narrower names win over their family, and what no
// mapping names belongs to no workspace.
func TestWorkspaceOf(t *testing.T) {
	for kind, want := range map[string]string{"compose.up": "infrastructure", "proxmox.guest": "infrastructure", "proxmox.backup": "backup-recovery",
		"git.sync": "integrations", "git.deploy": "infrastructure", "gitops.apply": "automation", "nothing.known": ""} {
		if got := WorkspaceOfJob(kind); got != want {
			t.Errorf("execution %s: %q, want %q", kind, got, want)
		}
		if want != "" && !JobsIn(want).Has(kind) || JobsIn("observe").Has(kind) {
			t.Errorf("execution %s is not listed in %q alone", kind, want)
		}
	}
	for kind, want := range map[string]string{"server": "infrastructure", "stack": "infrastructure", "backup-policy": "backup-recovery", "certificate": "websites", "uptime-monitor": "status", "external": "", "": ""} {
		if got := WorkspaceOfResource(kind); got != want {
			t.Errorf("resource %s: %q, want %q", kind, got, want)
		}
	}
	if WorkspaceOfSource("vulnerability") != "security-access" || WorkspaceOfSource("manual") != "" || len(SourcesIn("security-access")) != 2 || len(SourcesIn("observe")) != 0 {
		t.Error("sources")
	}
	// Every type of alert is found by the match of its workspace.
	for name := range EventSections() {
		if a, ok := strings.CutPrefix(name, "alert."); ok && !AlertsIn(WorkspaceOfAlert(a)).Has(a) {
			t.Errorf("alert %s is not in %s", a, WorkspaceOfAlert(a))
		}
	}
}

// TestAddedTabs: added tabs are checked and kept in order.
func TestAddedTabs(t *testing.T) {
	p, err := Prefs{Hidden: []string{}, Added: []string{"status/incidents", "infrastructure/issues", "status/incidents"}}.Normalize()
	if err != nil || strings.Join(p.Added, " ") != "infrastructure/issues status/incidents" {
		t.Fatalf("%+v %v", p.Added, err)
	}
	for _, bad := range []string{"infrastructure", "Infrastructure/Issues"} {
		if _, err = (Prefs{Added: []string{bad}}).Normalize(); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if p, _ = (Prefs{}).Normalize(); p.Added != nil {
		t.Error("left out became empty")
	}
}
