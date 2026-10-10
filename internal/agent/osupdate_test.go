package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"wemanageit/internal/agentprotocol"
)

// TestOSUpdate upgrades packages with the distribution's package manager,
// through chroot into -host-root, only with -os-updates.
func TestOSUpdate(t *testing.T) {
	var ran []string
	c := &Client{config: Config{HostRoot: "/host", OSUpdates: true}, osCommand: func(ctx context.Context, name string, args ...string) *exec.Cmd {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
	}}
	task := func(family string, packages ...string) agentprotocol.Task {
		body, _ := json.Marshal(agentprotocol.OSUpdate{Family: family, Packages: packages})
		return agentprotocol.Task{Kind: "os-update", Body: body}
	}
	var out bytes.Buffer
	if err := c.osUpdate(context.Background(), task("debian", "libssl3", "openssl"), &out); err != nil {
		t.Fatal(err, out.String())
	}
	want := []string{"chroot /host apt-get update", "chroot /host apt-get install -y --only-upgrade libssl3 openssl"}
	if strings.Join(ran, "\n") != strings.Join(want, "\n") {
		t.Fatalf("ran %q", ran)
	}
	ran = nil
	c.config.HostRoot = "/"
	if err := c.osUpdate(context.Background(), task("rocky", "openssl-libs"), &out); err != nil || len(ran) != 1 || ran[0] != "dnf -y upgrade openssl-libs" {
		t.Fatalf("rocky %q %v", ran, err)
	}
	for _, bad := range []agentprotocol.Task{task("debian", "libssl3; rm -rf /"), task("gentoo", "openssl"), task("debian")} {
		if err := c.osUpdate(context.Background(), bad, &out); err == nil {
			t.Fatalf("accepted %s", bad.Body)
		}
	}
	c.config.OSUpdates = false
	if err := c.osUpdate(context.Background(), task("debian", "bash"), &out); err == nil || !strings.Contains(err.Error(), "-os-updates") {
		t.Fatalf("not refused: %v", err)
	}
}
