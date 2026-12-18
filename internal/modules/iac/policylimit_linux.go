//go:build linux

package iac

import "golang.org/x/sys/unix"

// On Linux the evaluation process limits itself with resource limits: its
// data segment (the Go heap included), no file writes, no core dumps and,
// once its input is read, no new file descriptors (so no file or socket
// can be opened).

func limitsAvailable() bool { return true }

func limitProcess(memory int64) error {
	for _, l := range []struct {
		which int
		value uint64
	}{{unix.RLIMIT_DATA, uint64(memory)}, {unix.RLIMIT_FSIZE, 0}, {unix.RLIMIT_CORE, 0}} {
		if err := unix.Setrlimit(l.which, &unix.Rlimit{Cur: l.value, Max: l.value}); err != nil {
			return err
		}
	}
	return nil
}

func closeProcess() error {
	return unix.Setrlimit(unix.RLIMIT_NOFILE, &unix.Rlimit{Cur: 3, Max: 3})
}
