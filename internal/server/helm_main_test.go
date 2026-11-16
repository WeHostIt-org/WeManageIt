package server

import (
	"os"
	"testing"

	"golang.org/x/crypto/bcrypt"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/kubernetes"
	"wemanageit/internal/modules/kubernetes/kubefake"
)

// TestMain lets the test binary stand in for the helm and kubectl
// programs: tests set WMI_FAKE_HELM=1 or WMI_FAKE_KUBECTL=1 and point
// HelmBin or KubectlBin at this binary. Passwords are hashed at the
// lowest bcrypt cost, since most fixtures run first-run setup.
func TestMain(m *testing.M) {
	// Helm's post-renderer is Core's binary, here this one; it runs from
	// the stand-in helm, so it comes first.
	if len(os.Args) > 1 && os.Args[1] == kubernetes.PostRenderCommand {
		os.Exit(kubernetes.PostRender(os.Args[2:], os.Stdin, os.Stdout))
	}
	if os.Getenv("WMI_FAKE_OMNI") == "1" {
		os.Exit(kubefake.Omnictl(os.Args[1:], os.Stdout, os.Stderr))
	}
	if os.Getenv("WMI_FAKE_KUBECTL") == "1" {
		os.Exit(kubefake.Kubectl(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	if os.Getenv("WMI_FAKE_HELM") == "1" {
		os.Exit(kubefake.Helm(os.Args[1:], os.Stdout, os.Stderr))
	}
	auth.PasswordCost = bcrypt.MinCost
	os.Exit(m.Run())
}
