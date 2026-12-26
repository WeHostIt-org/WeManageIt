package agent

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

// Regression: a host tool's output went around its limit. One byte past
// maxToolReport is kept, so that a report that is too large is refused
// rather than sent cut off.
func TestToolOutputLimit(t *testing.T) {
	if os.Getenv("WMI_TEST_TOOL") == "1" {
		_, _ = os.Stdout.Write(bytes.Repeat([]byte("x"), maxToolReport+(1<<20)))
		os.Exit(0)
	}
	c := &Client{config: Config{HostRoot: "/"}, osCommand: func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestToolOutputLimit$")
		cmd.Env = append(os.Environ(), "WMI_TEST_TOOL=1")
		return cmd
	}}
	out, stderr, err := c.runHost(context.Background(), 5*time.Minute, "tool")
	if err != nil || len(out) != maxToolReport+1 {
		t.Fatalf("kept %d bytes, %v %s", len(out), err, stderr)
	}
}
