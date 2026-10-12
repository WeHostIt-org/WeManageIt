package agent

import (
	"os/exec"
	"strings"
	"testing"
)

// TestLimitRestic turns the limits in a restic command's environment into
// its global flags, ahead of the command's own arguments.
func TestLimitRestic(t *testing.T) {
	cmd := exec.Command("restic", "backup", "/data")
	cmd.Env = []string{"RESTIC_REPOSITORY=/r", limitUpload + "2048", limitDownload + "1024"}
	limitRestic(cmd)
	if got := strings.Join(cmd.Args, " "); got != "restic --limit-upload 2048 --limit-download 1024 backup /data" {
		t.Fatal(got)
	}
	plain := exec.Command("restic", "snapshots")
	plain.Env = []string{"RESTIC_REPOSITORY=/r"}
	limitRestic(plain)
	if got := strings.Join(plain.Args, " "); got != "restic snapshots" {
		t.Fatal(got)
	}
}
