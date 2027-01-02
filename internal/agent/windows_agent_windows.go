package agent

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"

	"wemanageit/internal/winagent"
)

// keepPrivate closes the identity file to everybody but SYSTEM,
// Administrators and the agent's own user. File modes do not do that on
// Windows, and an agent set up by hand kept its identity where every user
// of the computer could read it. A file that belongs to somebody else is
// refused: they decide what is in it.
func keepPrivate(path string) error {
	if _, err := os.Lstat(path); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	open := winagent.CheckPrivate(path)
	if open == nil {
		return nil
	}
	if err := winagent.MakePrivate(path); err != nil {
		return fmt.Errorf("%w, and it could not be closed: %v", open, err)
	}
	if err := winagent.CheckPrivate(path); err != nil {
		return err
	}
	slog.Warn("Closed the identity file to other users of this computer", "was", open)
	return nil
}

// windowsService says whether this process is the service the installer
// made, which can replace its own program.
func windowsService() bool {
	if !winagent.IsService() {
		return false
	}
	p, err := winagent.DefaultPaths()
	if err != nil {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	a, aerr := os.Stat(exe)
	b, berr := os.Stat(p.Exe)
	return aerr == nil && berr == nil && os.SameFile(a, b)
}

// startWindowsHelper starts the upgrade helper as a process of its own,
// which goes on when the service stops, with what it says in log.
func startWindowsHelper(_ context.Context, exe string, args []string, log string) error {
	f, err := os.OpenFile(log, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	cmd := exec.Command(exe, args...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = filepath.Dir(exe), f, f
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func restartWindowsService() error { return winagent.Restart() }

// realPath is the path as it is: the service's program is no link, and Go's
// EvalSymlinks fails on some Windows volumes.
func realPath(p string) (string, error) { return filepath.Abs(p) }

func replaceProgram(src, dst string) error { return winagent.Replace(src, dst) }
