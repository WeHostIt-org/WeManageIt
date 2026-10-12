package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agent"
)

// TestHostStatus reads a server's uptime and restart needs through its
// agent's host root, on request and in its host details.
func TestHostStatus(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0755)
		os.WriteFile(filepath.Join(root, name), []byte(content), 0644)
	}
	write("proc/uptime", "86400.00 1.00\n")
	write("proc/sys/kernel/osrelease", "6.8.0-45-generic\n")
	write("run/reboot-required", "*** System restart required ***\n")
	write("run/reboot-required.pkgs", "linux-image-6.8.0-47-generic\n")
	f := newBackupFixture(t, func(c *agent.Config) { c.HostRoot = root })
	// Host management is off until it is turned on.
	f.call("GET", "/api/environments/"+f.server+"/host/status", nil, 403)
	f.call("PUT", "/api/environments/"+f.server+"/host/settings", map[string]any{"enabled": true}, 200)
	type status struct {
		UptimeSeconds  float64
		BootTime       time.Time
		RunningKernel  string
		RebootRequired bool
		RebootReasons  []string
		RebootPackages []string
	}
	var s status
	json.Unmarshal(f.call("GET", "/api/environments/"+f.server+"/host/status", nil, 200), &s)
	if s.UptimeSeconds != 86400 || time.Since(s.BootTime) < 23*time.Hour || s.RunningKernel != "6.8.0-45-generic" || !s.RebootRequired ||
		len(s.RebootPackages) != 1 || s.RebootPackages[0] != "linux-image-6.8.0-47-generic" {
		t.Fatalf("status %+v", s)
	}
	var details struct {
		Kernel string
		Status *status
	}
	json.Unmarshal(f.call("GET", "/api/environments/"+f.server+"/host", nil, 200), &details)
	if details.Status == nil || !details.Status.RebootRequired || details.Status.UptimeSeconds != 86400 {
		t.Fatalf("details %+v", details)
	}
}

// TestHostUpdateCheck checks a server's pending package updates through
// its agent and keeps the result with its freshness.
func TestHostUpdateCheck(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0755)
		os.WriteFile(filepath.Join(root, name), []byte(content), 0644)
	}
	write("etc/os-release", "ID=ubuntu\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\n")
	write("var/lib/apt/lists/archive_Packages", "metadata")
	stamp := time.Now().Add(-72 * time.Hour).Truncate(time.Second)
	os.Chtimes(filepath.Join(root, "var/lib/apt/lists/archive_Packages"), stamp, stamp)
	write("run/reboot-required", "")
	f := newBackupFixture(t, func(c *agent.Config) { c.HostRoot = root })
	f.call("POST", "/api/environments/"+f.server+"/host/updates/check", nil, 403)
	f.call("GET", "/api/environments/"+f.server+"/host/updates", nil, 404)
	f.call("PUT", "/api/environments/"+f.server+"/host/settings", map[string]any{"enabled": true}, 200)
	type check struct {
		Distribution, Manager, Command, Error string
		RebootRequired                        bool
		MetadataAt                            *time.Time
		CheckedAt                             time.Time
	}
	var c check
	json.Unmarshal(f.call("POST", "/api/environments/"+f.server+"/host/updates/check", nil, 200), &c)
	// The package manager itself cannot run in this test (no chroot into
	// the fake root), which the check reports; detection, freshness and
	// restart needs come from the host's files.
	if c.Distribution != "Ubuntu 24.04.1 LTS" || c.Manager != "apt" || !strings.Contains(c.Command, "apt list --upgradable") || c.Error == "" ||
		!c.RebootRequired || c.MetadataAt == nil || !c.MetadataAt.Equal(stamp.UTC()) {
		t.Fatalf("check %+v", c)
	}
	var kept check
	json.Unmarshal(f.call("GET", "/api/environments/"+f.server+"/host/updates", nil, 200), &kept)
	if kept.Manager != "apt" || !kept.CheckedAt.Equal(c.CheckedAt) {
		t.Fatalf("kept %+v", kept)
	}
}
