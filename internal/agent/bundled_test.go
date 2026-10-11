package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestBundledTools prefers restic and rclone next to the agent's
// executable, unless others were configured.
func TestBundledTools(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	restic := filepath.Join(filepath.Dir(exe), "restic"+suffix)
	if _, err := os.Stat(restic); err == nil {
		t.Skip("a restic is already next to the test binary")
	}
	config := Config{Restic: "restic"}
	useBundled(&config)
	if config.Restic != "restic" || config.Rclone != "" {
		t.Fatalf("without bundled tools %+v", config)
	}
	os.WriteFile(restic, []byte("x"), 0755)
	defer os.Remove(restic)
	useBundled(&config)
	if config.Restic != restic || config.Rclone != "" {
		t.Fatalf("with a bundled restic %+v", config)
	}
	chosen := Config{Restic: "/opt/restic/restic"}
	useBundled(&chosen)
	if chosen.Restic != "/opt/restic/restic" {
		t.Fatalf("a configured restic was replaced: %+v", chosen)
	}
}
