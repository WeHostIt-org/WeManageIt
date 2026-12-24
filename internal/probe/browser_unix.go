//go:build unix && !probe_lean

package probe

import (
	"os/exec"
	"syscall"
)

// browserProcGroup starts Chromium in its own process group so its
// renderer and helper processes can be killed with it.
func browserProcGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// browserKill kills Chromium's process group.
func browserKill(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	cmd.Process.Kill()
}
