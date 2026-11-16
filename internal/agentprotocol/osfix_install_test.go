package agentprotocol

import (
	"slices"
	"strings"
	"testing"
)

// TestInstallCommandsNeverInstallOrDowngrade (Security 18, I-10): on Alpine
// and SUSE, package tasks act only on installed packages and never go below
// the version asked for.
func TestInstallCommandsNeverInstallOrDowngrade(t *testing.T) {
	versions := map[string]string{"openssl": "3.3.2-r0"}
	for _, family := range []string{"alpine", "opensuse-leap"} {
		for _, simulate := range []bool{false, true} {
			cmds, err := InstallCommands(family, []string{"openssl"}, versions, simulate)
			if err != nil {
				t.Fatal(err)
			}
			check := strings.Join(cmds[0], " ")
			if check != "apk info -e openssl" && check != "rpm -q openssl" {
				t.Errorf("%s: first command %q does not check the package is installed", family, check)
			}
			last := cmds[len(cmds)-1]
			if slices.Contains(last, "--oldpackage") || !slices.Contains(last, "openssl>=3.3.2-r0") {
				t.Errorf("%s: %v", family, last)
			}
		}
	}
	up, _ := UpgradeCommands("alpine", []string{"openssl"})
	if strings.Join(up[0], " ") != "apk info -e openssl" {
		t.Errorf("alpine upgrade: %v", up)
	}
}
