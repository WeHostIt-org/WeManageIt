package server

import (
	"encoding/json"
	"os"
	"path/filepath"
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
