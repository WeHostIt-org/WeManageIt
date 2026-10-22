package metrics

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// process reads CPU time, resident memory and file descriptors from /proc.
func process() []Sample {
	var out []Sample
	if b, err := os.ReadFile("/proc/self/stat"); err == nil {
		// Fields after the command name, which is in parentheses and may
		// contain spaces: utime and stime are the 12th and 13th of them.
		if i := strings.LastIndexByte(string(b), ')'); i > 0 {
			f := strings.Fields(string(b[i+1:]))
			if len(f) > 21 {
				utime, _ := strconv.ParseFloat(f[11], 64)
				stime, _ := strconv.ParseFloat(f[12], 64)
				// Linux reports clock ticks of 1/100 s (USER_HZ) to user space.
				out = append(out, Sample{Name: "process_cpu_seconds_total", Help: "Total user and system CPU time spent in seconds.", Kind: "counter", Value: (utime + stime) / 100})
				if rss, err := strconv.ParseFloat(f[21], 64); err == nil {
					out = append(out, Sample{Name: "process_resident_memory_bytes", Help: "Resident memory size in bytes.", Value: rss * float64(os.Getpagesize())})
				}
			}
		}
	}
	if fds, err := os.ReadDir("/proc/self/fd"); err == nil {
		out = append(out, Sample{Name: "process_open_fds", Help: "Number of open file descriptors.", Value: float64(len(fds))})
	}
	var l syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_NOFILE, &l) == nil {
		out = append(out, Sample{Name: "process_max_fds", Help: "Maximum number of open file descriptors.", Value: float64(l.Cur)})
	}
	return out
}
