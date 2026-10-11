//go:build !windows

package platform

import (
	"os/exec"
	"runtime"
	"syscall"
)

// TrackMemory measures a started process; the function it returns gives the
// process's peak memory in bytes once it has exited, or 0.
func TrackMemory(cmd *exec.Cmd) func() int64 {
	return func() int64 {
		if cmd.ProcessState == nil {
			return 0
		}
		ru, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage)
		if !ok {
			return 0
		}
		// Linux reports kilobytes, macOS bytes.
		if runtime.GOOS == "darwin" {
			return int64(ru.Maxrss)
		}
		return int64(ru.Maxrss) * 1024
	}
}
