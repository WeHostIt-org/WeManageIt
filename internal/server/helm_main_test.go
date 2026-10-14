package server

import (
	"os"
	"testing"

	"wemanageit/internal/modules/kubernetes/kubefake"
)

// TestMain lets the test binary stand in for the helm and kubectl
// programs: tests set WMI_FAKE_HELM=1 or WMI_FAKE_KUBECTL=1 and point
// HelmBin or KubectlBin at this binary.
func TestMain(m *testing.M) {
	if os.Getenv("WMI_FAKE_OMNI") == "1" {
		os.Exit(kubefake.Omnictl(os.Args[1:], os.Stdout, os.Stderr))
	}
	if os.Getenv("WMI_FAKE_KUBECTL") == "1" {
		os.Exit(kubefake.Kubectl(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	if os.Getenv("WMI_FAKE_HELM") == "1" {
		os.Exit(kubefake.Helm(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}
