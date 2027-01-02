package agent

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/hoststats"
)

// Host metrics with node_exporter's names and labels (§5.1), read from
// /proc and /sys under the client's proc root, so dashboards made for
// node_exporter work unchanged. Other platforms send what hoststats reads.

// metricsLoop collects host and container metrics every interval.
func (o *observer) metricsLoop(ctx context.Context, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		at := o.now()
		ms := o.c.hostMetrics(ctx, at)
		if !o.c.config.Kubernetes {
			ms = append(ms, o.c.containerMetrics(ctx)...)
		}
		o.buf.addMetrics(at, ms)
		o.notify()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func m1(name string, value float64, kv ...string) metric {
	labels := make(map[string]string, len(kv)/2+1)
	labels["__name__"] = name
	for i := 0; i+1 < len(kv); i += 2 {
		labels[kv[i]] = kv[i+1]
	}
	return metric{labels: labels, value: value}
}

// hostMetrics reads one sample of every host metric.
func (c *Client) hostMetrics(ctx context.Context, at time.Time) []metric {
	root := c.procRoot
	if root == "" {
		root = "/"
	}
	out := []metric{m1("node_time_seconds", float64(at.UnixNano())/1e9)}
	goos := c.goos
	if goos == "" {
		goos = runtime.GOOS
	}
	if goos != "linux" {
		hostname, _ := os.Hostname()
		out = append(out, m1("node_uname_info", 1, "sysname", runtime.GOOS, "machine", unameMachine(runtime.GOARCH), "nodename", hostname, "release", windowsRelease()))
		out = append(out, windowsMetrics(at)...)
		if s, err := hoststats.Collect(ctx, root, 200*time.Millisecond); err == nil {
			out = append(out, m1("node_memory_MemTotal_bytes", float64(s.MemoryTotal)), m1("node_memory_MemAvailable_bytes", float64(s.MemoryTotal-s.MemoryUsed)))
			for _, d := range s.Disks {
				l := []string{"mountpoint", d.Mount, "fstype", d.FSType, "device", d.Device}
				out = append(out, m1("node_filesystem_size_bytes", float64(d.Total), l...), m1("node_filesystem_avail_bytes", float64(d.Total-d.Used), l...))
			}
		}
		return out
	}
	out = append(out, procStat(root)...)
	out = append(out, loadAvg(root)...)
	out = append(out, memInfo(root)...)
	out = append(out, diskStats(root)...)
	out = append(out, netDev(root)...)
	out = append(out, c.filesystems(root)...)
	out = append(out, uname(root)...)
	osRoot := c.config.HostRoot
	if osRoot == "" {
		osRoot = root
	}
	out = append(out, osInfo(osRoot)...)
	return out
}

func readProc(root string, parts ...string) []byte {
	b, _ := os.ReadFile(filepath.Join(append([]string{root}, parts...)...))
	return b
}

// userHZ is the kernel's clock tick for /proc/stat (100 on every Linux
// architecture Go supports).
const userHZ = 100

var cpuModes = []string{"user", "nice", "system", "idle", "iowait", "irq", "softirq", "steal"}

// procStat reads per-CPU times, context switches, forks, boot time and
// running and blocked processes from /proc/stat.
func procStat(root string) []metric {
	out := []metric{}
	for _, line := range strings.Split(string(readProc(root, "proc", "stat")), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch {
		case strings.HasPrefix(f[0], "cpu") && f[0] != "cpu":
			cpu := strings.TrimPrefix(f[0], "cpu")
			for i, mode := range cpuModes {
				if i+1 >= len(f) {
					break
				}
				if v, err := strconv.ParseFloat(f[i+1], 64); err == nil {
					out = append(out, m1("node_cpu_seconds_total", v/userHZ, "cpu", cpu, "mode", mode))
				}
			}
		case f[0] == "ctxt":
			out = appendFloat(out, "node_context_switches_total", f[1])
		case f[0] == "btime":
			out = appendFloat(out, "node_boot_time_seconds", f[1])
		case f[0] == "processes":
			out = appendFloat(out, "node_forks_total", f[1])
		case f[0] == "procs_running":
			out = appendFloat(out, "node_procs_running", f[1])
		case f[0] == "procs_blocked":
			out = appendFloat(out, "node_procs_blocked", f[1])
		}
	}
	return out
}

func appendFloat(out []metric, name, raw string, kv ...string) []metric {
	if v, err := strconv.ParseFloat(raw, 64); err == nil {
		out = append(out, m1(name, v, kv...))
	}
	return out
}

func loadAvg(root string) []metric {
	f := strings.Fields(string(readProc(root, "proc", "loadavg")))
	if len(f) < 3 {
		return nil
	}
	out := appendFloat(nil, "node_load1", f[0])
	out = appendFloat(out, "node_load5", f[1])
	return appendFloat(out, "node_load15", f[2])
}

// memInfo exports every /proc/meminfo field as node_exporter does:
// node_memory_<Field>_bytes for kB values, "Active(anon)" as Active_anon.
func memInfo(root string) []metric {
	out := []metric{}
	scanner := bufio.NewScanner(bytes.NewReader(readProc(root, "proc", "meminfo")))
	for scanner.Scan() {
		f := strings.Fields(scanner.Text())
		if len(f) < 2 {
			continue
		}
		name := strings.TrimSuffix(f[0], ":")
		name = strings.NewReplacer("(", "_", ")", "").Replace(name)
		v, err := strconv.ParseFloat(f[1], 64)
		if err != nil {
			continue
		}
		if len(f) == 3 && f[2] == "kB" {
			out = append(out, m1("node_memory_"+name+"_bytes", v*1024))
		} else {
			out = append(out, m1("node_memory_"+name, v))
		}
	}
	return out
}

// ignoredDisks are node_exporter's default: RAM, loop and floppy devices
// and partitions (the whole disk carries their I/O).
var ignoredDisks = regexp.MustCompile(`^(z?ram|loop|fd|(h|s|v|xv)d[a-z]+|nvme\d+n\d+p|mmcblk\d+p)\d+$`)

// diskStats reads /proc/diskstats.
func diskStats(root string) []metric {
	out := []metric{}
	for _, line := range strings.Split(string(readProc(root, "proc", "diskstats")), "\n") {
		f := strings.Fields(line)
		if len(f) < 14 || ignoredDisks.MatchString(f[2]) || strings.HasPrefix(f[2], "loop") || strings.HasPrefix(f[2], "ram") {
			continue
		}
		dev := f[2]
		num := func(i int) float64 { v, _ := strconv.ParseFloat(f[i], 64); return v }
		out = append(out,
			m1("node_disk_reads_completed_total", num(3), "device", dev),
			m1("node_disk_reads_merged_total", num(4), "device", dev),
			m1("node_disk_read_bytes_total", num(5)*512, "device", dev),
			m1("node_disk_read_time_seconds_total", num(6)/1000, "device", dev),
			m1("node_disk_writes_completed_total", num(7), "device", dev),
			m1("node_disk_writes_merged_total", num(8), "device", dev),
			m1("node_disk_written_bytes_total", num(9)*512, "device", dev),
			m1("node_disk_write_time_seconds_total", num(10)/1000, "device", dev),
			m1("node_disk_io_now", num(11), "device", dev),
			m1("node_disk_io_time_seconds_total", num(12)/1000, "device", dev),
			m1("node_disk_io_time_weighted_seconds_total", num(13)/1000, "device", dev))
	}
	return out
}

var netFields = []struct {
	index int
	name  string
}{{0, "receive_bytes_total"}, {1, "receive_packets_total"}, {2, "receive_errs_total"}, {3, "receive_drop_total"},
	{8, "transmit_bytes_total"}, {9, "transmit_packets_total"}, {10, "transmit_errs_total"}, {11, "transmit_drop_total"}}

// netDev reads the host's network counters: those of PID 1, whose
// namespace is the host's, when visible, else the agent's own.
func netDev(root string) []metric {
	raw := readProc(root, "proc", "1", "net", "dev")
	if len(raw) == 0 {
		raw = readProc(root, "proc", "net", "dev")
	}
	out := []metric{}
	for _, line := range strings.Split(string(raw), "\n") {
		name, rest, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !ok || name == "lo" || name == "" || strings.Contains(name, "|") {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 16 {
			continue
		}
		for _, nf := range netFields {
			out = appendFloat(out, "node_network_"+nf.name, f[nf.index], "device", name)
		}
	}
	return out
}

// observedFilesystems are the filesystems with space worth reporting (the
// same set hoststats reports).
var observedFilesystems = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true, "f2fs": true, "vfat": true, "exfat": true, "ntfs": true, "ntfs3": true, "reiserfs": true, "jfs": true, "bcachefs": true}

type mountInfo struct{ mount, device, fstype string }

// observedMounts lists one mount point per real filesystem device, as
// hoststats discovers them.
func observedMounts(root string) []mountInfo {
	seen := map[string]bool{}
	out := []mountInfo{}
	for _, line := range strings.Split(string(readProc(root, "proc", "mounts")), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || !observedFilesystems[f[2]] || (f[2] != "zfs" && !strings.HasPrefix(f[0], "/dev/")) || seen[f[0]] || len(out) >= 64 {
			continue
		}
		seen[f[0]] = true
		out = append(out, mountInfo{mount: unescapeMount(f[1]), device: unescapeMount(f[0]), fstype: f[2]})
	}
	return out
}

// fsSpace is replaced in tests.
var fsSpace = statfsSpace

func (c *Client) filesystems(root string) []metric {
	out := []metric{}
	for _, m := range observedMounts(root) {
		size, free, avail, files, filesFree, err := fsSpace(m.mount)
		if err != nil || size == 0 {
			continue
		}
		l := []string{"mountpoint", m.mount, "fstype", m.fstype, "device", m.device}
		out = append(out, m1("node_filesystem_size_bytes", size, l...), m1("node_filesystem_free_bytes", free, l...), m1("node_filesystem_avail_bytes", avail, l...),
			m1("node_filesystem_files", files, l...), m1("node_filesystem_files_free", filesFree, l...))
	}
	return out
}

func unameMachine(goarch string) string {
	switch goarch {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	case "386":
		return "i686"
	}
	return goarch
}

func uname(root string) []metric {
	read := func(name string) string {
		return strings.TrimSpace(string(readProc(root, "proc", "sys", "kernel", name)))
	}
	sysname := read("ostype")
	if sysname == "" {
		sysname = "Linux"
	}
	return []metric{m1("node_uname_info", 1, "sysname", sysname, "release", read("osrelease"), "version", read("version"), "machine", unameMachine(runtime.GOARCH), "nodename", read("hostname"), "domainname", read("domainname"))}
}

// osInfo reads os-release: /etc/os-release, else /usr/lib/os-release.
func osInfo(root string) []metric {
	raw := readProc(root, "etc", "os-release")
	if len(raw) == 0 {
		raw = readProc(root, "usr", "lib", "os-release")
	}
	if len(raw) == 0 {
		return nil
	}
	values := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		if u, err := strconv.Unquote(v); err == nil {
			v = u
		} else {
			v = strings.Trim(v, `"'`)
		}
		values[k] = v
	}
	return []metric{m1("node_os_info", 1, "id", values["ID"], "id_like", values["ID_LIKE"], "name", values["NAME"], "pretty_name", values["PRETTY_NAME"], "version", values["VERSION"], "version_id", values["VERSION_ID"], "version_codename", values["VERSION_CODENAME"])}
}
