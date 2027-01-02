package hoststats

import (
	"context"
	"errors"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32       = windows.NewLazySystemDLL("kernel32.dll")
	getSystemTimes = kernel32.NewProc("GetSystemTimes")
	globalMemory   = kernel32.NewProc("GlobalMemoryStatusEx")
)

// Collect samples the processors twice, interval apart, and reads memory
// and the fixed drives from Windows. The root is for Linux.
func Collect(ctx context.Context, _ string, interval time.Duration) (*Sample, error) {
	before, err := CPU()
	if err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(interval):
	}
	after, err := CPU()
	if err != nil {
		return nil, err
	}
	s := &Sample{Disks: []Disk{}}
	if total := after.total() - before.total(); total > 0 {
		s.CPUPercent = min(max(float64(total-(after.Idle-before.Idle))/float64(total)*100, 0), 100)
	}
	if s.MemoryTotal, s.MemoryUsed, err = Memory(); err != nil {
		return nil, err
	}
	for _, d := range drives() {
		s.DiskTotal += d.Total
		s.DiskUsed += d.Used
		s.Disks = append(s.Disks, d)
	}
	return s, nil
}

// CPUTimes is the time all processors together have spent since Windows
// started.
type CPUTimes struct{ User, System, Idle time.Duration }

func (t CPUTimes) total() time.Duration { return t.User + t.System + t.Idle }

// CPU reads CPUTimes.
func CPU() (CPUTimes, error) {
	var idle, kernel, user windows.Filetime
	if ok, _, err := getSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user))); ok == 0 {
		return CPUTimes{}, err
	}
	span := func(f windows.Filetime) time.Duration {
		return time.Duration(int64(f.HighDateTime)<<32|int64(f.LowDateTime)) * 100
	}
	// Windows counts idle time as kernel time.
	return CPUTimes{User: span(user), System: max(span(kernel)-span(idle), 0), Idle: span(idle)}, nil
}

type memoryStatus struct {
	length, load                                                                     uint32
	totalPhys, availPhys, totalPage, availPage, totalVirtual, availVirtual, extended uint64
}

// Memory is the computer's memory and how much of it is in use.
func Memory() (total, used int64, err error) {
	m := memoryStatus{}
	m.length = uint32(unsafe.Sizeof(m))
	if ok, _, err := globalMemory.Call(uintptr(unsafe.Pointer(&m))); ok == 0 {
		return 0, 0, err
	}
	if m.totalPhys == 0 || m.availPhys > m.totalPhys {
		return 0, 0, errors.New("Windows gave no memory size")
	}
	return int64(m.totalPhys), int64(m.totalPhys - m.availPhys), nil
}

// drives lists the fixed drives with a letter. Removable, network and CD
// drives are left out, as on Linux; so is one that is locked or has no
// file system.
func drives() []Disk {
	out := []Disk{}
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return out
	}
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		name, _ := windows.UTF16PtrFromString(root)
		if windows.GetDriveType(name) != windows.DRIVE_FIXED {
			continue
		}
		var available, total, free uint64
		if windows.GetDiskFreeSpaceEx(name, &available, &total, &free) != nil || total == 0 || free > total {
			continue
		}
		kind := make([]uint16, 64)
		_ = windows.GetVolumeInformation(name, nil, 0, nil, nil, nil, &kind[0], uint32(len(kind)))
		out = append(out, Disk{Mount: root, Device: root[:2], FSType: windows.UTF16ToString(kind), Total: int64(total), Used: int64(total - free)})
	}
	return out
}
