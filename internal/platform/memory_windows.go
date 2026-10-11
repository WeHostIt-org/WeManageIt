package platform

import (
	"os/exec"
	"syscall"
	"unsafe"
)

var getProcessMemoryInfo = syscall.NewLazyDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

type processMemoryCounters struct {
	cb                         uint32
	pageFaultCount             uint32
	peakWorkingSetSize         uintptr
	workingSetSize             uintptr
	quotaPeakPagedPoolUsage    uintptr
	quotaPagedPoolUsage        uintptr
	quotaPeakNonPagedPoolUsage uintptr
	quotaNonPagedPoolUsage     uintptr
	pagefileUsage              uintptr
	peakPagefileUsage          uintptr
}

// TrackMemory measures a started process; the function it returns gives the
// process's peak working set in bytes once it has exited, or 0. The handle
// opened here keeps the exited process's counters readable.
func TrackMemory(cmd *exec.Cmd) func() int64 {
	if cmd.Process == nil {
		return func() int64 { return 0 }
	}
	const queryLimited = 0x1000
	h, err := syscall.OpenProcess(queryLimited|syscall.PROCESS_QUERY_INFORMATION, false, uint32(cmd.Process.Pid))
	if err != nil {
		return func() int64 { return 0 }
	}
	return func() int64 {
		defer syscall.CloseHandle(h)
		var c processMemoryCounters
		c.cb = uint32(unsafe.Sizeof(c))
		if ok, _, _ := getProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&c)), uintptr(c.cb)); ok == 0 {
			return 0
		}
		return int64(c.peakWorkingSetSize)
	}
}
