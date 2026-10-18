//go:build !unix

package probe

import "os/exec"

func browserProcGroup(cmd *exec.Cmd) {}

// browserKill kills Chromium; on Windows its helpers exit with it.
func browserKill(cmd *exec.Cmd) {
	if cmd.Process != nil {
		cmd.Process.Kill()
	}
}
