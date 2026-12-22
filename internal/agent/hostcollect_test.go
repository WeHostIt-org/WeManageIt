package agent

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"flag"
	"fmt"
	"maps"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// TestHostProgramHelper stands in for a host's program: it prints the file
// named by its first argument and exits with the second.
func TestHostProgramHelper(t *testing.T) {
	if flag.NArg() != 3 || flag.Arg(0) != "host-program" {
		return
	}
	b, _ := os.ReadFile(flag.Arg(1))
	os.Stdout.Write(b)
	code, _ := strconv.Atoi(flag.Arg(2))
	os.Exit(code)
}

// hostRig is a server made of files, with programs that print set answers.
type hostRig struct {
	t       *testing.T
	root    string
	o       *observer
	h       *hostCollectState
	now     time.Time
	answers map[string]string // by a part of the command line
	codes   map[string]int
	ran     []string
	last    *exec.Cmd
}

func newHostRig(t *testing.T) *hostRig {
	r := &hostRig{t: t, root: t.TempDir(), now: time.Unix(1_760_000_000, 0), answers: map[string]string{}, codes: map[string]int{}}
	c := &Client{config: Config{StateFile: filepath.Join(t.TempDir(), "state", "identity.json"), HostRoot: r.root}, procRoot: r.root, goos: "linux"}
	c.osCommand = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		line := strings.TrimPrefix(name+" "+strings.Join(args, " "), "chroot "+r.root+" ")
		r.ran = append(r.ran, line)
		file := filepath.Join(t.TempDir(), "answer")
		code, best := 1, ""
		for part, answer := range r.answers {
			if strings.Contains(line, part) && len(part) > len(best) {
				best = part
				os.WriteFile(file, []byte(answer), 0600)
				code = r.codes[part]
			}
		}
		r.last = exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHostProgramHelper$", "host-program", file, strconv.Itoa(code))
		return r.last
	}
	r.o = c.observer()
	r.o.now = func() time.Time { return r.now }
	r.h = &hostCollectState{root: r.root, host: r.root, smart: map[string][]metric{}}
	return r
}

func (r *hostRig) file(name, content string) {
	r.t.Helper()
	p := filepath.Join(r.root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *hostRig) collect(name string) map[string]float64 {
	r.t.Helper()
	ms, err := hostCollectors[name](r.o, context.Background(), r.h)
	if err != nil {
		r.t.Fatalf("%s: %v", name, err)
	}
	return metricMap(ms)
}

func (r *hostRig) want(got map[string]float64, name string, want float64, kv ...string) {
	r.t.Helper()
	if v := value(r.t, got, name, kv...); v < want-0.01 || v > want+0.01 {
		r.t.Fatalf("%s%v = %v, want %v", name, kv, v, want)
	}
}

func without(t *testing.T, got map[string]float64, part string) {
	t.Helper()
	for k := range got {
		if strings.Contains(k, part) {
			t.Fatalf("%q is in %q", part, k)
		}
	}
}

// TestHostCollectorsCatalog: every collector of the shared list has code,
// limits and a plain description.
func TestHostCollectorsCatalog(t *testing.T) {
	names := []string{}
	for _, c := range agentprotocol.HostCollectors {
		names = append(names, c.Name)
		if hostCollectors[c.Name] == nil || c.Title == "" || c.Reads == "" || c.MaxSeries < 1 || c.MinIntervalS < agentprotocol.HostSampleS || c.IntervalS < c.MinIntervalS {
			t.Errorf("%+v", c)
		}
	}
	if len(names) != len(hostCollectors) {
		t.Fatalf("%v and %v", names, slices.Collect(maps.Keys(hostCollectors)))
	}
	for _, off := range []string{"processes", "certificates", "ipmi", "gpu"} {
		if c, _ := agentprotocol.HostCollectorNamed(off); c.DefaultOn {
			t.Errorf("%s is on by default", off)
		}
	}
}

func TestCollectSMART(t *testing.T) {
	r := newHostRig(t)
	if _, err := collectSMART(r.o, context.Background(), r.h); err != errNotInstalled || len(r.ran) != 0 {
		t.Fatalf("%v, ran %v", err, r.ran)
	}
	r.file("usr/sbin/smartctl", "")
	r.answers["--scan"] = `{"devices":[{"name":"/dev/sda","type":"sat"},{"name":"/dev/nvme0","type":"nvme"},{"name":"--evil","type":"x"}]}`
	r.answers["/dev/sda"] = `{"device":{"protocol":"ATA"},"model_name":"Example SSD","serial_number":"SECRET1","smart_status":{"passed":false},"temperature":{"current":41},"power_on_time":{"hours":1200},
 "ata_smart_attributes":{"table":[{"id":5,"value":90,"raw":{"value":8}},{"id":197,"value":100,"raw":{"value":2}},{"id":177,"value":80,"raw":{"value":300}}]}}`
	r.answers["/dev/nvme0"] = `{"device":{"protocol":"NVMe"},"model_name":"Example NVMe","smart_status":{"passed":true},"nvme_smart_health_information_log":{"critical_warning":0,"percentage_used":7,"available_spare":100,"media_errors":3}}`
	r.codes["/dev/sda"] = 8 // a failing disk is an exit status, not an error
	got := r.collect("smart")
	r.want(got, "wmi_host_disk_healthy", 0, "device", "sda")
	r.want(got, "wmi_host_disk_healthy", 1, "device", "nvme0")
	r.want(got, "wmi_host_disk_temperature_celsius", 41, "device", "sda")
	r.want(got, "wmi_host_disk_reallocated_sectors", 8, "device", "sda")
	r.want(got, "wmi_host_disk_pending_sectors", 2, "device", "sda")
	r.want(got, "wmi_host_disk_wear_percent", 20, "device", "sda")
	r.want(got, "wmi_host_disk_wear_percent", 7, "device", "nvme0")
	r.want(got, "wmi_host_disk_media_errors_total", 3, "device", "nvme0")
	without(t, got, "SECRET1")
	for _, line := range r.ran {
		if strings.Contains(line, "evil") || strings.Contains(line, "/dev/") && !strings.Contains(line, "--nocheck=standby") {
			t.Fatalf("ran %q", line)
		}
	}
	// A sleeping disk is not woken and keeps its last values.
	r.answers["/dev/sda"] = `{"device":{"protocol":"ATA"}}`
	r.want(r.collect("smart"), "wmi_host_disk_wear_percent", 20, "device", "sda")
	// Without the host's files nothing runs.
	ran := len(r.ran)
	r.h.host = ""
	if _, err := collectSMART(r.o, context.Background(), r.h); err != errNoAccess || len(r.ran) != ran {
		t.Fatalf("%v", err)
	}
}

func TestCollectStorage(t *testing.T) {
	r := newHostRig(t)
	if _, err := collectStorage(r.o, context.Background(), r.h); err != errNothing {
		t.Fatal(err)
	}
	r.file("proc/mdstat", `Personalities : [raid1] [raid6]
md0 : active raid1 sdb1[1] sda1[0]
      976630464 blocks super 1.2 [2/2] [UU]
      [=>...................]  check =  8.5% (83071744/976630464) finish=80.0min speed=186096K/sec

md1 : active raid5 sde1[3](F) sdd1[1] sdc1[0]
      1953260544 blocks super 1.2 level 5, 512k chunk, algorithm 2 [3/2] [UU_]

unused devices: <none>
`)
	r.file("usr/sbin/zpool", "")
	r.file("usr/sbin/zfs", "")
	r.answers["zpool list"] = "tank\t1000\t400\t600\tONLINE\nold\t500\t100\t400\tDEGRADED\n"
	r.answers["zfs list"] = "tank\t400\t600\ntank/home\t300\t600\n"
	fs := "sys/fs/btrfs/0b1c2d3e-0000-4000-8000-000000000001/"
	r.file(fs+"label", "data\n")
	r.file(fs+"devinfo/1/missing", "0\n")
	r.file(fs+"devinfo/1/error_stats", "write_errs 0\nread_errs 2\ncorruption_errs 1\n")
	r.file(fs+"devinfo/2/missing", "1\n")
	r.file("var/local/emhttp/var.ini", "mdState=\"STARTED\"\nmdNumDisks=\"3\"\nmdNumDisabled=\"0\"\nmdNumInvalid=\"0\"\nmdNumMissing=\"0\"\nmdResyncSize=\"200\"\nmdResyncPos=\"50\"\nsbSyncErrs=\"4\"\ncsrf_token=\"SECRET2\"\n")
	r.file("var/local/emhttp/disks.ini", "[\"parity\"]\nname=\"parity\"\ntype=\"Parity\"\nstatus=\"DISK_OK\"\ntemp=\"33\"\nnumErrors=\"0\"\n[\"cache\"]\ntype=\"Cache\"\nstatus=\"DISK_DSBL\"\ntemp=\"*\"\nnumErrors=\"5\"\n[\"disk9\"]\nstatus=\"DISK_NP\"\n")
	got := r.collect("storage")
	r.want(got, "wmi_host_array_state", 1, "array", "md0", "kind", "mdraid", "state", "check")
	r.want(got, "wmi_host_array_healthy", 1, "array", "md0", "kind", "mdraid")
	r.want(got, "wmi_host_array_sync_percent", 8.5, "array", "md0", "kind", "mdraid")
	r.want(got, "wmi_host_array_state", 1, "array", "md1", "kind", "mdraid", "state", "degraded")
	r.want(got, "wmi_host_array_devices_missing", 1, "array", "md1", "kind", "mdraid")
	r.want(got, "wmi_host_array_healthy", 0, "array", "old", "kind", "zfs")
	r.want(got, "wmi_host_pool_used_bytes", 400, "pool", "tank", "kind", "zfs")
	r.want(got, "wmi_host_dataset_used_bytes", 300, "dataset", "tank/home")
	r.want(got, "wmi_host_array_healthy", 0, "array", "data", "kind", "btrfs")
	r.want(got, "wmi_host_array_errors_total", 3, "array", "data", "kind", "btrfs")
	r.want(got, "wmi_host_array_state", 1, "array", "unraid", "kind", "unraid", "state", "check")
	r.want(got, "wmi_host_array_sync_percent", 25, "array", "unraid", "kind", "unraid")
	r.want(got, "wmi_host_array_disk_temperature_celsius", 33, "array", "unraid", "disk", "parity", "role", "parity")
	r.want(got, "wmi_host_array_disk_healthy", 0, "array", "unraid", "disk", "cache", "role", "cache")
	without(t, got, "SECRET2")
	without(t, got, "disk9")
	r.file("var/local/emhttp/var.ini", "mdState=\"STOPPED\"\n")
	got = r.collect("storage")
	r.want(got, "wmi_host_array_started", 0, "array", "unraid", "kind", "unraid")
	r.want(got, "wmi_host_array_healthy", 0, "array", "unraid", "kind", "unraid")
}

func TestCollectMounts(t *testing.T) {
	r := newHostRig(t)
	r.file("proc/1/mounts", "/dev/sda1 / ext4 rw,relatime 0 0\n/dev/sdb1 /data ext4 ro,relatime 0 0\n/dev/sdc1 /media/install vfat ro 0 0\nproc /proc proc rw 0 0\n")
	r.file("etc/fstab", "# comment\nUUID=1 / ext4 defaults 0 1\nUUID=2 /data ext4 defaults 0 2\nUUID=3 /backup ext4 defaults 0 2\nUUID=4 /usb ext4 noauto 0 0\nUUID=5 none swap sw 0 0\nUUID=6 /media/install vfat ro 0 0\n")
	got := r.collect("mounts")
	r.want(got, "wmi_host_mount_read_only", 0, "mountpoint", "/", "fstype", "ext4")
	r.want(got, "wmi_host_mount_read_only", 1, "mountpoint", "/data", "fstype", "ext4")
	r.want(got, "wmi_host_mount_missing", 1, "mountpoint", "/backup", "fstype", "ext4")
	r.want(got, "wmi_host_mount_missing", 0, "mountpoint", "/data", "fstype", "ext4")
	without(t, got, "/usb")
	if _, ok := got[seriesKey(map[string]string{"__name__": "wmi_host_mount_read_only", "mountpoint": "/media/install", "fstype": "vfat"})]; ok {
		t.Fatal("a mount meant to be read-only is reported")
	}
}

func TestCollectKernelReadings(t *testing.T) {
	r := newHostRig(t)
	r.file("sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq", "2400000\n")
	r.file("sys/devices/system/cpu/cpu0/thermal_throttle/core_throttle_count", "3\n")
	r.file("sys/devices/system/cpu/cpu1/thermal_throttle/core_throttle_count", "4\n")
	r.file("sys/devices/system/cpu/cpuidle/x", "")
	got := r.collect("cpu")
	r.want(got, "wmi_host_cpu_frequency_hertz", 2.4e9, "cpu", "0")
	r.want(got, "wmi_host_cpu_thermal_throttles_total", 7)

	r.file("sys/class/hwmon/hwmon0/name", "coretemp\n")
	r.file("sys/class/hwmon/hwmon0/temp1_input", "55000\n")
	r.file("sys/class/hwmon/hwmon0/temp1_label", "Package\n")
	r.file("sys/class/hwmon/hwmon0/temp1_crit", "100000\n")
	r.file("sys/class/hwmon/hwmon1/name", "coretemp\n")
	r.file("sys/class/hwmon/hwmon1/temp1_input", "60000\n")
	r.file("sys/class/hwmon/hwmon1/temp1_label", "Package\n")
	r.file("sys/class/hwmon/hwmon2/name", "board\n")
	r.file("sys/class/hwmon/hwmon2/fan2_input", "900\n")
	r.file("sys/class/hwmon/hwmon2/power1_average", "45000000\n")
	got = r.collect("sensors")
	r.want(got, "wmi_host_temperature_celsius", 55, "chip", "coretemp", "sensor", "Package")
	r.want(got, "wmi_host_temperature_limit_celsius", 100, "chip", "coretemp", "sensor", "Package")
	r.want(got, "wmi_host_temperature_celsius", 60, "chip", "coretemp hwmon1", "sensor", "Package")
	r.want(got, "wmi_host_fan_rpm", 900, "chip", "board", "sensor", "fan2")
	r.want(got, "wmi_host_power_watts", 45, "chip", "board", "sensor", "power1")

	r.file("proc/vmstat", "nr_free_pages 10\npswpin 2\npswpout 3\noom_kill 1\n")
	got = r.collect("memory")
	r.want(got, "wmi_host_oom_kills_total", 1)
	r.want(got, "wmi_host_swap_out_bytes_total", 3*float64(os.Getpagesize()))

	r.file("sys/class/net/eth0/operstate", "up\n")
	r.file("sys/class/net/eth0/speed", "1000\n")
	r.file("sys/class/net/eth1/operstate", "down\n")
	r.file("sys/class/net/eth1/speed", "-1\n")
	r.file("sys/class/net/veth12/operstate", "up\n")
	r.file("proc/sys/net/netfilter/nf_conntrack_count", "50\n")
	r.file("proc/sys/net/netfilter/nf_conntrack_max", "200\n")
	got = r.collect("network")
	r.want(got, "wmi_host_network_up", 1, "device", "eth0")
	r.want(got, "wmi_host_network_speed_bits_per_second", 1e9, "device", "eth0")
	r.want(got, "wmi_host_network_up", 0, "device", "eth1")
	r.want(got, "wmi_host_conntrack_entries", 50)
	r.want(got, "wmi_host_conntrack_limit", 200)
	without(t, got, "veth")

	old := clockState
	defer func() { clockState = old }()
	clockState = func() (bool, float64, float64, error) { return false, 0.7, 1.5, nil }
	got = r.collect("timesync")
	r.want(got, "wmi_host_time_synchronized", 0)
	r.want(got, "wmi_host_time_offset_seconds", 0.7)
}

func TestCollectSystemd(t *testing.T) {
	r := newHostRig(t)
	r.file("usr/bin/systemctl", "")
	r.answers["systemctl show"] = "Id=web.service\nActiveState=active\nNRestarts=2\n\nId=db.service\nActiveState=active\nNRestarts=0\n\nId=old.service\nActiveState=failed\nNRestarts=0\n"
	got := r.collect("systemd")
	r.want(got, "wmi_host_units", 2, "state", "active")
	r.want(got, "wmi_host_unit_failed", 1, "unit", "old.service")
	r.want(got, "wmi_host_unit_restarts_total", 2, "unit", "web.service")
	if logs := logBodies(r.o); len(logs) != 0 {
		t.Fatalf("the first reading sent %v", logs)
	}
	r.answers["systemctl show"] = "Id=web.service\nActiveState=active\nNRestarts=3\n\nId=db.service\nActiveState=failed\nNRestarts=0\n\nId=old.service\nActiveState=active\nNRestarts=0\n"
	r.collect("systemd")
	if got := strings.Join(logBodies(r.o), "|"); got != "db.service failed|old.service is active again after it failed|web.service restarted" {
		t.Fatal(got)
	}
}

func TestCollectUpdates(t *testing.T) {
	r := newHostRig(t)
	r.file("etc/os-release", "ID=ubuntu\n")
	r.file("usr/bin/apt", "")
	r.file("run/reboot-required", "")
	r.file("var/lib/apt/lists/x_Packages", "")
	stamp := r.now.Add(-2 * time.Hour)
	os.Chtimes(filepath.Join(r.root, "var/lib/apt/lists/x_Packages"), stamp, stamp)
	// More than a check's kept output, so every update is counted.
	var list strings.Builder
	for i := range 300 {
		fmt.Fprintf(&list, "package-with-a-long-name-%d/noble-updates,noble-security 2 amd64 [upgradable from: 1]\n", i)
	}
	list.WriteString("curl/noble-updates 2 amd64 [upgradable from: 1]\n")
	r.answers["apt list"] = list.String()
	got := r.collect("updates")
	r.want(got, "wmi_host_updates_pending", 301)
	r.want(got, "wmi_host_security_updates_pending", 300)
	r.want(got, "wmi_host_reboot_required", 1)
	r.want(got, "wmi_host_package_lists_age_seconds", 7200)
}

func TestCollectProcesses(t *testing.T) {
	r := newHostRig(t)
	id := strings.Repeat("ab", 32)
	stat := func(pid, name string, ticks, start, pages int) {
		r.file("proc/"+pid+"/stat", fmt.Sprintf("%s (%s) S 1 1 1 0 -1 0 0 0 0 0 %d 0 0 0 20 0 1 0 %d 1000 %d 0", pid, name, ticks, start, pages))
	}
	stat("10", "web (main)", 100, 5, 50)
	r.file("proc/10/cmdline", "web\x00--password=SECRET3\x00")
	r.file("proc/10/cgroup", "0::/system.slice/docker-"+id+".scope\n")
	r.file("proc/10/io", "rchar: 1\nread_bytes: 1000\nwrite_bytes: 0\n")
	stat("11", "web (main)", 0, 6, 50)
	r.file("proc/11/cgroup", "0::/system.slice/docker-"+id+".scope\n")
	for i := range 40 {
		stat(strconv.Itoa(100+i), "idle"+strconv.Itoa(i), 0, 5, 1)
	}
	first := r.collect("processes")
	l := []string{"process", "web (main)", "container", id[:12]}
	r.want(first, "wmi_host_process_memory_bytes", 100*float64(os.Getpagesize()), l...)
	r.want(first, "wmi_host_process_count", 2, l...)
	without(t, first, "cpu_percent")
	r.now = r.now.Add(10 * time.Second)
	stat("10", "web (main)", 600, 5, 50)
	r.file("proc/10/io", "read_bytes: 6000\nwrite_bytes: 5000\n")
	// Another process took the number 11: its time is not a difference.
	stat("11", "web (main)", 9000, 99, 50)
	got := r.collect("processes")
	r.want(got, "wmi_host_process_cpu_percent", 50, l...)
	r.want(got, "wmi_host_process_io_bytes_per_second", 1000, l...)
	without(t, got, "SECRET3")
	if len(got) > 4*3*topProcesses {
		t.Fatalf("%d series", len(got))
	}
}

// TestProcessNamesAreBounded: a program chooses its own name, so names are
// cleaned and limited, in one reading and over the day.
func TestProcessNamesAreBounded(t *testing.T) {
	for in, want := range map[string]string{"nginx": "nginx", "worker-12345": "worker-#", "kworker/3:1": "kworker/#", "a\"b{c}=\u202e\x01d": "a_b_c___d", "": "unnamed", "python3.11": "python3.11"} {
		if got := processName(in); got != want {
			t.Errorf("%q becomes %q, want %q", in, got, want)
		}
	}
	r := newHostRig(t)
	letters := func(i int) string { return string(rune('a'+i/26%26)) + string(rune('a'+i%26)) }
	write := func(round int) {
		for i := range 40 {
			// Thirty have the most memory or CPU, under a new name each time.
			ticks, pages := 0, 1000+i
			if i >= 30 {
				ticks, pages = 1000*round, 1
			}
			r.file("proc/"+strconv.Itoa(100+i)+"/stat", fmt.Sprintf("1 (evil %s %s) S 1 1 1 0 -1 0 0 0 0 0 %d 0 0 0 20 0 1 0 5 1000 %d 0", letters(round), letters(i), ticks, pages))
			r.file("proc/"+strconv.Itoa(100+i)+"/io", fmt.Sprintf("read_bytes: %d\n", (i%20)*1000*round))
		}
	}
	names := func() map[string]bool {
		t.Helper()
		ms, err := collectProcesses(r.o, context.Background(), r.h)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, m := range ms {
			out[m.labels["process"]] = true
		}
		return out
	}
	all := map[string]bool{}
	for round := range 30 {
		write(round)
		got := names()
		if len(got) > maxProcessNames+1 || round > 0 && !got[otherProcesses] {
			t.Fatalf("round %d sent %d names", round, len(got))
		}
		for n := range got {
			all[n] = true
		}
		r.now = r.now.Add(time.Minute)
	}
	if len(all) != maxDailyNames+1 {
		t.Fatalf("%d names in half an hour", len(all))
	}
	r.now = r.now.Add(25 * time.Hour)
	write(31)
	if got := names(); len(got) < 2 {
		t.Fatal("names are not sent again the next day")
	}
}

// TestHostProgramsGetNoSecrets: the agent's environment stays with it.
func TestHostProgramsGetNoSecrets(t *testing.T) {
	t.Setenv("WMI_ENROLLMENT_TOKEN", "do-not-show")
	r := newHostRig(t)
	r.file("usr/bin/tool", "")
	r.answers["tool"] = "ok"
	out, code, err := r.h.run(context.Background(), r.o.c, "tool", "--read")
	if err != nil || code != 0 || string(out) != "ok" {
		t.Fatalf("%q %d %v", out, code, err)
	}
	for _, e := range r.last.Env {
		name, _, _ := strings.Cut(e, "=")
		if !slices.Contains([]string{"PATH", "HOME", "LANG", "LC_ALL", "SYSTEMD_IGNORE_CHROOT", "SYSTEMD_PAGER", "SYSTEMD_COLORS", "SystemRoot"}, name) {
			t.Errorf("the program is given %s", name)
		}
	}
	if len(r.last.Env) == 0 {
		t.Fatal("no environment means the agent's own")
	}
}

func TestCollectCertificates(t *testing.T) {
	r := newHostRig(t)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	until := time.Unix(1_770_000_000, 0)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "www.example.com"}, NotBefore: until.Add(-time.Hour), NotAfter: until}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	private, _ := x509.MarshalECPrivateKey(key)
	var file bytes.Buffer
	pem.Encode(&file, &pem.Block{Type: "EC PRIVATE KEY", Bytes: private})
	pem.Encode(&file, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	r.file("etc/example/live/www/fullchain.pem", file.String())
	r.file("etc/example/live/www/notes.txt", file.String())
	r.file("etc/other/cert.pem", file.String())
	if _, err := collectCertificates(r.o, context.Background(), r.h); err != errNothing {
		t.Fatalf("no folders: %v", err)
	}
	r.h.certPaths = []string{"/etc/example"}
	got := r.collect("certificates")
	r.want(got, "wmi_host_certificate_expiry_timestamp_seconds", 1_770_000_000, "path", "/etc/example/live/www/fullchain.pem", "name", "www.example.com")
	if len(got) != 1 {
		t.Fatalf("%v", got)
	}
}

func TestCollectHardware(t *testing.T) {
	r := newHostRig(t)
	r.file("usr/bin/ipmitool", "")
	r.answers["ipmitool"] = "Inlet Temp,21,degrees C,ok\nFan1,4200,RPM,ok\nPSU1,,,cr\nCPU2 Temp,,degrees C,ns\n"
	got := r.collect("ipmi")
	r.want(got, "wmi_host_temperature_celsius", 21, "chip", "ipmi", "sensor", "Inlet Temp")
	r.want(got, "wmi_host_hardware_sensor_ok", 0, "sensor", "PSU1")
	without(t, got, "CPU2")
	r.file("usr/bin/nvidia-smi", "")
	r.answers["nvidia-smi"] = "0, Example GPU, 35, 1024, 8192, 60, [N/A]\n"
	got = r.collect("gpu")
	l := []string{"gpu", "0", "name", "Example GPU"}
	r.want(got, "wmi_host_gpu_utilization_percent", 35, l...)
	r.want(got, "wmi_host_gpu_memory_used_bytes", 1<<30, l...)
	without(t, got, "gpu_power")
}

// TestHostCollectLimits: only the chosen collectors run, on their
// intervals and within the CPU budget, with a bounded number of series and
// their latest values sent between readings.
func TestHostCollectLimits(t *testing.T) {
	r := newHostRig(t)
	cfg, err := parseObserveConfig([]byte(`{"host":[{"name":"memory","intervalSeconds":60},{"name":"network"}]}`))
	if err != nil || !cfg.active() || cfg.HostCPUPercent != agentprotocol.DefaultHostCPUPercent || cfg.Host[1].Interval != 60 {
		t.Fatalf("%+v %v", cfg, err)
	}
	for _, bad := range []string{`{"host":[{"name":"shell"}]}`, `{"host":[{"name":"cpu"},{"name":"cpu"}]}`, `{"certPaths":["etc"]}`, `{"certPaths":["/etc/../root"]}`, `{"certPaths":["/"]}`} {
		if _, err := parseObserveConfig([]byte(bad)); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	if cfg, _ := parseObserveConfig([]byte(`{"host":[{"name":"smart","intervalSeconds":1}],"hostCpuPercent":99}`)); cfg.Host[0].Interval != 300 || cfg.HostCPUPercent != 50 {
		t.Fatalf("%+v", cfg)
	}
	for i := range 100 {
		r.file(fmt.Sprintf("sys/class/net/eth%d/operstate", i), "up\n")
		r.file(fmt.Sprintf("sys/class/net/eth%d/speed", i), "1000\n")
	}
	results := map[string]*collected{}
	r.file("proc/vmstat", "oom_kill 1\n")
	got := metricMap(r.o.collectHost(context.Background(), cfg, r.h, results))
	r.want(got, "wmi_host_oom_kills_total", 1)
	r.want(got, "wmi_host_collector_state", 1, "collector", "memory", "state", "ok")
	def, _ := agentprotocol.HostCollectorNamed("network")
	if n := len(results["network"].series); n > def.MaxSeries || n == 0 {
		t.Fatalf("%d network series", n)
	}
	without(t, got, "smart")
	// Before it is due the last values are sent again.
	results["memory"].next = r.now.Add(time.Hour)
	r.file("proc/vmstat", "oom_kill 2\n")
	r.now = r.now.Add(time.Minute)
	r.want(metricMap(r.o.collectHost(context.Background(), cfg, r.h, results)), "wmi_host_oom_kills_total", 1)
	// A reading that used 30 seconds of CPU waits ten minutes at 5 percent.
	hostCollectors["memory"] = func(_ *observer, _ context.Context, h *hostCollectState) ([]metric, error) {
		h.children += 30 * time.Second
		out := []metric{}
		for i := range 50 {
			out = append(out, m1("wmi_host_test", 1, "n", strconv.Itoa(i)))
		}
		return out, nil
	}
	defer func() { hostCollectors["memory"] = collectMemory }()
	results["memory"].next = time.Time{}
	got = metricMap(r.o.collectHost(context.Background(), cfg, r.h, results))
	if wait := results["memory"].next.Sub(r.now); wait < 10*time.Minute || wait > 15*time.Minute {
		t.Fatalf("waits %v", wait)
	}
	r.want(got, "wmi_host_collector_dropped_series", 40, "collector", "memory")
	// A collector that breaks is reported, not fatal.
	hostCollectors["memory"] = func(*observer, context.Context, *hostCollectState) ([]metric, error) { panic("broken") }
	results["memory"].next = time.Time{}
	got = metricMap(r.o.collectHost(context.Background(), cfg, r.h, results))
	r.want(got, "wmi_host_collector_state", 1, "collector", "memory", "state", "error")
}
