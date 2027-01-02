package winps

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func init() {
	if f := os.Getenv("WMI_TEST_RAN"); f != "" {
		_ = os.WriteFile(f, nil, 0o600)
		os.Exit(0)
	}
}

// TestNothingRunsOnWindows: a test once restarted the computer it ran on.
func TestNothingRunsOnWindows(t *testing.T) {
	if !UnderTest() {
		t.Fatal("a test binary is not known as one")
	}
	if !refused("windows", true) || refused("windows", false) || refused("linux", true) {
		t.Fatal("what is refused")
	}
	if runtime.GOOS != "windows" {
		return
	}
	// A program that would leave a file behind.
	old, ran := Shell, filepath.Join(t.TempDir(), "ran")
	t.Setenv("WMI_TEST_RAN", ran)
	Shell = os.Args[0]
	t.Cleanup(func() { Shell = old })
	for _, script := range []string{"restart", "updates", "updatepolicy", "firewall", "extrachange", "inventory"} {
		if err := Run(context.Background(), script, nil, nil); !errors.Is(err, ErrTest) {
			t.Errorf("%s: %v", script, err)
		}
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("something was started")
	}
}
