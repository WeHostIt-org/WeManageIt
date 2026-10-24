//go:build !linux

package agent

import "errors"

// statfsSpace is Linux-only; other platforms report filesystems through
// hoststats.
func statfsSpace(string) (size, free, avail, files, filesFree float64, err error) {
	err = errors.New("not supported")
	return
}
