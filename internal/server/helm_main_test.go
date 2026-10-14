package server

import (
	"os"
	"testing"

	"wemanageit/internal/modules/kubernetes/kubefake"
)

// TestMain lets the test binary stand in for the helm program: tests set
// WMI_FAKE_HELM=1 and point HelmBin at this binary.
func TestMain(m *testing.M) {
	if os.Getenv("WMI_FAKE_HELM") == "1" {
		os.Exit(kubefake.Helm(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}
