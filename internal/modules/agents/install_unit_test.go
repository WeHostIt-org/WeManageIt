package agents

import (
	"os"
	"strings"
	"testing"
)

// TestUnitDropsSecretFiles: an agent that crashed or was killed cannot
// remove its secret files, so systemd has it done.
func TestUnitDropsSecretFiles(t *testing.T) {
	for _, name := range []string{"install.sh", "../../../deploy/wemanageit-agent.service"} {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "\nExecStopPost=-/usr/local/bin/wemanageit-agent -drop-secret-files\n") {
			t.Errorf("%s: nothing removes the files after a crash", name)
		}
	}
}
