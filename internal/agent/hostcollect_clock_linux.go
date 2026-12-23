package agent

import (
	"math"
	"syscall"
)

// readClock asks the kernel about its clock (adjtimex, reading only):
// whether a time service keeps it synchronized, its remaining offset and
// the largest error, in seconds.
func readClock() (synced bool, offset, maxError float64, err error) {
	var t syscall.Timex
	if _, err = syscall.Adjtimex(&t); err != nil {
		return
	}
	const unsynchronized, nanoseconds = 0x40, 0x2000
	scale := 1e6
	if t.Status&nanoseconds != 0 {
		scale = 1e9
	}
	return t.Status&unsynchronized == 0, math.Abs(float64(t.Offset)) / scale, float64(t.Maxerror) / 1e6, nil
}
