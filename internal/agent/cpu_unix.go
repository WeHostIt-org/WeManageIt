//go:build unix

package agent

import (
	"syscall"
	"time"
)

// processCPU is the agent process's user and system CPU time so far.
func processCPU() time.Duration {
	var u syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &u) != nil {
		return 0
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}
