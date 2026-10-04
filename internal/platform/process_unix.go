//go:build !windows

package platform

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// IsolateCommand makes cancellation terminate the CLI and its Compose plugin together.
func IsolateCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}
