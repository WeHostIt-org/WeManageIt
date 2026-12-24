//go:build !unix && !probe_lean

package probe

import "os/exec"

func browserProcGroup(cmd *exec.Cmd) {}

// browserKill kills Chromium. A local Chromium is never started on
// Windows (see browserPipeSupported), so no Job Object is needed here.
func browserKill(cmd *exec.Cmd) {
	if cmd.Process != nil {
		cmd.Process.Kill()
	}
}
