// Package hoststats reads aggregate CPU, memory and filesystem usage on the
// agent's Linux host for Core's monitoring collector.
package hoststats

import (
	"bufio"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const maxDisks = 64

type Disk struct {
	Mount  string `json:"mount"`
	Device string `json:"device"`
	FSType string `json:"fsType"`
	Total  int64  `json:"total"`
	Used   int64  `json:"used"`
}
type Sample struct {
	CPUPercent  float64 `json:"cpuPercent"`
	MemoryTotal int64   `json:"memoryTotal"`
	MemoryUsed  int64   `json:"memoryUsed"`
	DiskTotal   int64   `json:"diskTotal"`
	DiskUsed    int64   `json:"diskUsed"`
	Disks       []Disk  `json:"disks"`
}

// Statfs returns usable capacity (used + available to unprivileged users, as
// df reports it) and used bytes for a mount point.
var Statfs = statfs

// Collect samples /proc under root twice, interval apart, to compute CPU usage.
func Collect(ctx context.Context, root string, interval time.Duration) (*Sample, error) {
	busy1, total1, err := cpuTimes(root)
	if err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(interval):
	}
	busy2, total2, err := cpuTimes(root)
	if err != nil {
		return nil, err
	}
	s := &Sample{Disks: []Disk{}}
	if total2 > total1 && busy2 >= busy1 {
		s.CPUPercent = float64(busy2-busy1) / float64(total2-total1) * 100
	}
	if s.MemoryTotal, s.MemoryUsed, err = memory(root); err != nil {
		return nil, err
	}
	for _, d := range mounts(root) {
		total, used, err := Statfs(d.Mount)
		if err != nil || total <= 0 {
			continue // Hidden by systemd sandboxing, stale or inaccessible.
		}
		d.Total, d.Used = total, used
		s.DiskTotal += total
		s.DiskUsed += used
		s.Disks = append(s.Disks, d)
	}
	return s, nil
}

// cpuTimes returns busy and total jiffies from the aggregate cpu line.
func cpuTimes(root string) (uint64, uint64, error) {
	b, err := os.ReadFile(filepath.Join(root, "proc", "stat"))
	if err != nil {
		return 0, 0, err
	}
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 || fields[0] != "cpu" {
			continue
		}
		var values [8]uint64
		for i := 0; i < 8 && i+1 < len(fields); i++ {
			if values[i], err = strconv.ParseUint(fields[i+1], 10, 64); err != nil {
				return 0, 0, errors.New("invalid /proc/stat")
			}
		}
		var total uint64
		for _, v := range values {
			total += v
		}
		idle := values[3] + values[4] // idle + iowait
		return total - idle, total, nil
	}
	return 0, 0, errors.New("invalid /proc/stat")
}

func memory(root string) (int64, int64, error) {
	f, err := os.Open(filepath.Join(root, "proc", "meminfo"))
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	values := map[string]int64{}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 {
			n, err := strconv.ParseInt(fields[1], 10, 64)
			if err == nil {
				values[strings.TrimSuffix(fields[0], ":")] = n * 1024
			}
		}
	}
	total, ok := values["MemTotal"]
	available, hasAvailable := values["MemAvailable"]
	if !ok || total <= 0 {
		return 0, 0, errors.New("invalid /proc/meminfo")
	}
	if !hasAvailable { // Kernels before 3.14.
		available = values["MemFree"] + values["Buffers"] + values["Cached"]
	}
	return total, max(0, total-available), nil
}

var filesystems = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true, "f2fs": true, "vfat": true, "exfat": true, "ntfs": true, "ntfs3": true, "reiserfs": true, "jfs": true, "bcachefs": true}

// mounts lists one mount point per real filesystem device. Bind mounts and
// subvolumes of the same device would otherwise be counted repeatedly.
func mounts(root string) []Disk {
	b, err := os.ReadFile(filepath.Join(root, "proc", "mounts"))
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	out := []Disk{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || !filesystems[f[2]] || (f[2] != "zfs" && !strings.HasPrefix(f[0], "/dev/")) || seen[f[0]] || len(out) >= maxDisks {
			continue
		}
		seen[f[0]] = true
		out = append(out, Disk{Mount: unescape(f[1]), Device: unescape(f[0]), FSType: f[2]})
	}
	return out
}

// unescape decodes the octal escapes /proc/mounts uses for spaces and tabs.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
