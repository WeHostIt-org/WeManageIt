package agent

import (
	"context"
	"crypto/x509"
	"encoding/csv"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/hostinfo"
)

func sysText(dir string, parts ...string) string {
	return strings.TrimSpace(string(readProc(dir, parts...)))
}

func sysNumber(dir string, parts ...string) (float64, bool) {
	v, err := strconv.ParseFloat(sysText(dir, parts...), 64)
	return v, err == nil
}

var cpuDir = regexp.MustCompile(`^cpu(\d+)$`)

func collectCPU(o *observer, _ context.Context, h *hostCollectState) ([]metric, error) {
	if err := o.linuxOnly(); err != nil {
		return nil, err
	}
	base := filepath.Join(h.root, "sys", "devices", "system", "cpu")
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil, hostReadable(base)
	}
	out := []metric{}
	var throttled float64
	counted := false
	for _, e := range entries {
		m := cpuDir.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		dir := filepath.Join(base, e.Name())
		if v, ok := sysNumber(dir, "cpufreq", "scaling_cur_freq"); ok && len(out) < 256 {
			out = append(out, m1("wmi_host_cpu_frequency_hertz", v*1000, "cpu", m[1]))
		}
		if v, ok := sysNumber(dir, "thermal_throttle", "core_throttle_count"); ok {
			throttled += v
			counted = true
		}
	}
	if counted {
		out = append(out, m1("wmi_host_cpu_thermal_throttles_total", throttled))
	}
	if len(out) == 0 {
		return nil, errNothing
	}
	return out, nil
}

var sensorInput = regexp.MustCompile(`^(temp|fan|power)(\d+)_(input|average)$`)

func collectSensors(o *observer, _ context.Context, h *hostCollectState) ([]metric, error) {
	if err := o.linuxOnly(); err != nil {
		return nil, err
	}
	base := filepath.Join(h.root, "sys", "class", "hwmon")
	chips, err := os.ReadDir(base)
	if err != nil {
		return nil, hostReadable(base)
	}
	out := []metric{}
	seen := map[string]bool{}
	for _, c := range chips {
		dir := filepath.Join(base, c.Name())
		files, _ := os.ReadDir(dir)
		chip := labelText(firstNonEmpty(sysText(dir, "name"), c.Name()), 40)
		for _, f := range files {
			m := sensorInput.FindStringSubmatch(f.Name())
			if m == nil {
				continue
			}
			v, ok := sysNumber(dir, f.Name())
			if !ok {
				continue
			}
			sensor := labelText(firstNonEmpty(sysText(dir, m[1]+m[2]+"_label"), m[1]+m[2]), 60)
			name, limit := "", 0.0
			switch m[1] {
			case "temp":
				name, v = "wmi_host_temperature_celsius", v/1000
				if crit, ok := sysNumber(dir, m[1]+m[2]+"_crit"); ok {
					limit = crit / 1000
				}
			case "fan":
				name = "wmi_host_fan_rpm"
			case "power":
				name, v = "wmi_host_power_watts", v/1e6
			}
			// Two chips of one kind (two CPUs, two disks) share a name.
			key := name + chip + "\x00" + sensor
			label := chip
			if seen[key] {
				label = chip + " " + c.Name()
			}
			seen[key] = true
			out = append(out, m1(name, v, "chip", label, "sensor", sensor))
			if limit > 0 && limit < 200 {
				out = append(out, m1("wmi_host_temperature_limit_celsius", limit, "chip", label, "sensor", sensor))
			}
		}
	}
	if len(out) == 0 {
		return nil, errNothing
	}
	return out, nil
}

func collectMemory(o *observer, _ context.Context, h *hostCollectState) ([]metric, error) {
	if err := o.linuxOnly(); err != nil {
		return nil, err
	}
	raw := readProc(h.root, "proc", "vmstat")
	if len(raw) == 0 {
		return nil, errNoAccess
	}
	out := []metric{}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		switch f[0] {
		case "oom_kill":
			out = append(out, m1("wmi_host_oom_kills_total", number(f[1])))
		case "pswpin":
			out = append(out, m1("wmi_host_swap_in_bytes_total", number(f[1])*float64(os.Getpagesize())))
		case "pswpout":
			out = append(out, m1("wmi_host_swap_out_bytes_total", number(f[1])*float64(os.Getpagesize())))
		}
	}
	return out, nil
}

// virtualLink matches the host's side of containers' and guests' network
// links, which come and go.
var virtualLink = regexp.MustCompile(`^(veth|tap|vnet|fwln|fwpr|cali|lxc|cni)`)

func collectNetwork(o *observer, _ context.Context, h *hostCollectState) ([]metric, error) {
	if err := o.linuxOnly(); err != nil {
		return nil, err
	}
	out := []metric{}
	base := filepath.Join(h.root, "sys", "class", "net")
	links, _ := os.ReadDir(base)
	n := 0
	for _, l := range links {
		name := l.Name()
		if name == "lo" || virtualLink.MatchString(name) || n >= 64 {
			continue
		}
		dir := filepath.Join(base, name)
		state := sysText(dir, "operstate")
		if state == "" {
			continue
		}
		n++
		up := 0.0
		// Tunnels and bridges without a carrier say "unknown".
		if state == "up" || state == "unknown" {
			up = 1
		}
		out = append(out, m1("wmi_host_network_up", up, "device", name))
		if v, ok := sysNumber(dir, "speed"); ok && v > 0 {
			out = append(out, m1("wmi_host_network_speed_bits_per_second", v*1e6, "device", name))
		}
	}
	if v, ok := sysNumber(h.root, "proc", "sys", "net", "netfilter", "nf_conntrack_count"); ok {
		out = append(out, m1("wmi_host_conntrack_entries", v))
	}
	if v, ok := sysNumber(h.root, "proc", "sys", "net", "netfilter", "nf_conntrack_max"); ok {
		out = append(out, m1("wmi_host_conntrack_limit", v))
	}
	if len(out) == 0 {
		return nil, errNothing
	}
	return out, nil
}

type unitState struct {
	active   string
	restarts float64
}

// parseUnits reads the blocks of `systemctl show`.
func parseUnits(raw string) map[string]unitState {
	out := map[string]unitState{}
	for _, block := range strings.Split(raw, "\n\n") {
		id, u := "", unitState{}
		for _, line := range strings.Split(block, "\n") {
			k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
			switch k {
			case "Id":
				id = labelText(v, 120)
			case "ActiveState":
				u.active = v
			case "NRestarts":
				u.restarts = number(v)
			}
		}
		if id != "" && u.active != "" {
			out[id] = u
		}
	}
	return out
}

func collectSystemd(o *observer, ctx context.Context, h *hostCollectState) ([]metric, error) {
	if err := o.linuxOnly(); err != nil {
		return nil, err
	}
	raw, _, err := h.run(ctx, o.c, "systemctl", "show", "--type=service", "--type=timer", "--type=mount", "--type=socket", "--property=Id,ActiveState,NRestarts", "*")
	if err != nil {
		return nil, err
	}
	units := parseUnits(string(raw))
	if len(units) == 0 {
		return nil, errNothing
	}
	names := make([]string, 0, len(units))
	counts := map[string]float64{"active": 0, "inactive": 0, "failed": 0, "activating": 0, "deactivating": 0}
	for name, u := range units {
		names = append(names, name)
		if _, ok := counts[u.active]; ok {
			counts[u.active]++
		}
	}
	slices.Sort(names)
	out := []metric{}
	for _, state := range []string{"active", "inactive", "failed", "activating", "deactivating"} {
		out = append(out, m1("wmi_host_units", counts[state], "state", state))
	}
	failed, restarted := 0, 0
	for _, name := range names {
		u := units[name]
		if u.active == "failed" && failed < 50 {
			failed++
			out = append(out, m1("wmi_host_unit_failed", 1, "unit", name))
		}
		if u.restarts > 0 && restarted < 200 {
			restarted++
			out = append(out, m1("wmi_host_unit_restarts_total", u.restarts, "unit", name))
		}
	}
	o.unitEvents(h.units, units, names)
	h.units = units
	return out, nil
}

// unitEvents sends units that failed, recovered or restarted since the last
// reading as log lines, at most 100 a reading.
func (o *observer) unitEvents(before, now map[string]unitState, names []string) {
	if before == nil {
		return
	}
	sent := 0
	for _, name := range names {
		old, known := before[name]
		u := now[name]
		severity, body := "", ""
		switch {
		case u.active == "failed" && old.active != "failed":
			severity, body = "error", name+" failed"
		case known && old.active == "failed" && u.active != "failed":
			severity, body = "info", name+" is "+u.active+" again after it failed"
		case known && u.restarts > old.restarts:
			severity, body = "warn", name+" restarted "+strconv.Itoa(int(u.restarts-old.restarts))+" times since the last reading"
			if u.restarts-old.restarts == 1 {
				body = name + " restarted"
			}
		}
		if body == "" || sent >= 100 {
			continue
		}
		sent++
		o.buf.addLog(agentprotocol.LogEntry{T: o.now().UnixNano(), Labels: map[string]string{"source": "systemd-units", "unit": name}, Severity: severity, Body: body})
	}
}

// clockState is replaced in tests.
var clockState = readClock

func collectTimeSync(o *observer, _ context.Context, _ *hostCollectState) ([]metric, error) {
	if err := o.linuxOnly(); err != nil {
		return nil, err
	}
	synced, offset, maxError, err := clockState()
	if err != nil {
		return nil, err
	}
	v := 0.0
	if synced {
		v = 1
	}
	return []metric{m1("wmi_host_time_synchronized", v), m1("wmi_host_time_offset_seconds", offset), m1("wmi_host_time_max_error_seconds", maxError)}, nil
}

func collectUpdates(o *observer, ctx context.Context, h *hostCollectState) ([]metric, error) {
	if err := o.linuxOnly(); err != nil {
		return nil, err
	}
	if h.host == "" {
		return nil, errNoAccess
	}
	out := []metric{}
	if s, err := hostinfo.HostStatus(h.host, o.now()); err == nil {
		v := 0.0
		if s.RebootRequired {
			v = 1
		}
		out = append(out, m1("wmi_host_reboot_required", v))
	}
	manager := packageManager(osRelease(h.host))
	args, metadata := checkCommand(manager)
	if args == nil {
		return out, nil
	}
	raw, code, err := h.run(ctx, o.c, args[0], args[1:]...)
	// dnf exits 100 when there are updates, pacman 1 when there are none.
	if err != nil || code != 0 && !(manager == "dnf" && code == 100) && !(manager == "pacman" && code == 1) {
		return out, errors.Join(err, errors.New("the package manager failed"))
	}
	pending, security := parseUpdates(manager, string(raw)), 0.0
	for _, u := range pending {
		if u.Security {
			security++
		}
	}
	out = append(out, m1("wmi_host_updates_pending", float64(len(pending))), m1("wmi_host_security_updates_pending", security))
	for _, p := range metadata {
		if t := newestTime(filepath.Join(h.host, filepath.FromSlash(p))); t != nil {
			out = append(out, m1("wmi_host_package_lists_age_seconds", max(0, o.now().Sub(*t).Seconds())))
			break
		}
	}
	return out, nil
}

// processSample is the last reading of every process.
type processSample struct {
	at   time.Time
	pids map[string]processUse
}

type processUse struct {
	start     string
	ticks, io float64
}

type processGroup struct {
	name, container, owner string
	cpu, memory, io, count float64
	hasIO                  bool
}

var cgroupContainer = regexp.MustCompile(`[0-9a-f]{64}`)

// parseStat reads /proc/<pid>/stat: the name (which may hold spaces and
// brackets), the CPU ticks, the start time and the resident pages.
func parseStat(raw string) (name, start string, ticks, pages float64, ok bool) {
	open, end := strings.IndexByte(raw, '('), strings.LastIndexByte(raw, ')')
	if open < 0 || end < open {
		return
	}
	f := strings.Fields(raw[end+1:])
	if len(f) < 22 {
		return
	}
	return raw[open+1 : end], f[19], number(f[11]) + number(f[12]), number(f[21]), true
}

const (
	// topProcesses is how many are sent for each of CPU, memory and disk.
	topProcesses = 10
	// maxProcessNames is how many different names one reading sends,
	// maxDailyNames how many a day, and maxProcessGroups how many a reading
	// keeps apart. A program may call itself anything, and something else
	// each time, so the rest are counted together as "other".
	maxProcessNames  = 20
	maxDailyNames    = 200
	maxProcessGroups = 2000
	otherProcesses   = "other"
)

// processName makes a program's name, which it chooses itself, fit for a
// label: plain characters only, and numbers that make each one different
// (worker-1234, kworker/3:1) as one #.
func processName(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', strings.ContainsRune(" ._-+/:()@", r):
			return r
		}
		return '_'
	}, labelText(s, 40))
	if s = longNumber.ReplaceAllString(s, "#"); s == "" {
		return "unnamed"
	}
	return s
}

var longNumber = regexp.MustCompile(`[0-9]{3,}|[0-9]+(:[0-9]+)+`)

func collectProcesses(o *observer, ctx context.Context, h *hostCollectState) ([]metric, error) {
	if err := o.linuxOnly(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Join(h.root, "proc"))
	if err != nil {
		return nil, err
	}
	containers := map[string]listedContainer{}
	if o.c.docker != nil && !o.c.config.Kubernetes {
		if list, err := o.c.runningContainers(ctx, nil); err == nil {
			for _, lc := range list {
				containers[lc.ID] = lc
			}
		}
	}
	now, next := o.now(), map[string]processUse{}
	elapsed := now.Sub(h.processes.at).Seconds()
	groups := map[string]*processGroup{}
	for _, e := range entries {
		pid := e.Name()
		if pid[0] < '0' || pid[0] > '9' || ctx.Err() != nil {
			continue
		}
		dir := filepath.Join(h.root, "proc", pid)
		name, start, ticks, pages, ok := parseStat(string(readProc(dir, "stat")))
		if !ok {
			continue
		}
		use, readIO := processUse{start: start, ticks: ticks}, false
		for _, line := range strings.Split(string(readProc(dir, "io")), "\n") {
			if k, v, ok := strings.Cut(line, ":"); ok && (k == "read_bytes" || k == "write_bytes") {
				use.io += number(v)
				readIO = true
			}
		}
		next[pid] = use
		g := processGroup{name: processName(name)}
		if id := cgroupContainer.FindString(string(readProc(dir, "cgroup"))); id != "" {
			g.container = id[:12]
			if lc, ok := containers[id]; ok {
				g.container, g.owner = lc.name(), lc.owner()
			}
		}
		key := g.name + "\x00" + g.container
		if groups[key] == nil && len(groups) >= maxProcessGroups {
			// Its container stays: it says whose the process is.
			g.name = otherProcesses
			key = g.name + "\x00" + g.container
		}
		if groups[key] == nil {
			groups[key] = &g
		}
		p := groups[key]
		p.count++
		p.memory += pages * float64(os.Getpagesize())
		if old, ok := h.processes.pids[pid]; ok && old.start == start && elapsed > 0 {
			p.cpu += max(0, ticks-old.ticks) / userHZ / elapsed * 100
			if readIO {
				p.io += max(0, use.io-old.io) / elapsed
				p.hasIO = true
			}
		}
	}
	first := h.processes.pids == nil
	h.processes = processSample{at: now, pids: next}
	if len(groups) == 0 {
		return nil, errNoAccess
	}
	all := make([]*processGroup, 0, len(groups))
	for _, g := range groups {
		all = append(all, g)
	}
	chosen := map[*processGroup]bool{}
	for _, by := range []func(*processGroup) float64{func(g *processGroup) float64 { return g.cpu }, func(g *processGroup) float64 { return g.memory }, func(g *processGroup) float64 { return g.io }} {
		sort.Slice(all, func(i, j int) bool {
			if a, b := by(all[i]), by(all[j]); a != b {
				return a > b
			}
			return all[i].name+all[i].container < all[j].name+all[j].container
		})
		for _, g := range all[:min(topProcesses, len(all))] {
			if by(g) > 0 {
				chosen[g] = true
			}
		}
	}
	// The last order is by disk, so names are kept in the order of memory:
	// it is what every process uses.
	sort.SliceStable(all, func(i, j int) bool { return all[i].memory > all[j].memory })
	for name, sent := range h.names {
		if now.Sub(sent) > 24*time.Hour {
			delete(h.names, name)
		}
	}
	if h.names == nil {
		h.names = map[string]time.Time{}
	}
	send, others, names := []*processGroup{}, map[string]*processGroup{}, map[string]bool{otherProcesses: true}
	for _, g := range all {
		if !chosen[g] {
			continue
		}
		_, known := h.names[g.name]
		if g.name != otherProcesses && (names[g.name] || len(names) <= maxProcessNames && (known || len(h.names) < maxDailyNames)) {
			names[g.name], h.names[g.name] = true, now
			send = append(send, g)
			continue
		}
		// One "other" for each owner: a tenant's stays the tenant's.
		o := others[g.owner]
		if o == nil {
			o = &processGroup{name: otherProcesses, owner: g.owner}
			others[g.owner] = o
			send = append(send, o)
		}
		o.cpu, o.memory, o.io, o.count, o.hasIO = o.cpu+g.cpu, o.memory+g.memory, o.io+g.io, o.count+g.count, o.hasIO || g.hasIO
	}
	out := []metric{}
	for _, g := range send {
		l := []string{"process", g.name, "container", g.container}
		if g.owner != "" {
			l = append(l, agentprotocol.OwnerLabel, g.owner)
		}
		out = append(out, m1("wmi_host_process_memory_bytes", g.memory, l...), m1("wmi_host_process_count", g.count, l...))
		if !first {
			out = append(out, m1("wmi_host_process_cpu_percent", g.cpu, l...))
			if g.hasIO {
				out = append(out, m1("wmi_host_process_io_bytes_per_second", g.io, l...))
			}
		}
	}
	return out, nil
}

// maxCertificateFile is the largest file read for certificates.
const maxCertificateFile = 1 << 20

func collectCertificates(o *observer, ctx context.Context, h *hostCollectState) ([]metric, error) {
	if h.host == "" {
		return nil, errNoAccess
	}
	if len(h.certPaths) == 0 {
		return nil, errNothing
	}
	out := []metric{}
	files := 0
	for _, folder := range h.certPaths {
		base := filepath.Join(h.host, filepath.FromSlash(folder))
		_ = filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
			rel, _ := filepath.Rel(base, p)
			if err != nil || ctx.Err() != nil || files >= 5000 || len(out) >= 200 {
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if strings.Count(filepath.ToSlash(rel), "/") >= 4 {
					return filepath.SkipDir
				}
				return nil
			}
			files++
			switch strings.ToLower(filepath.Ext(p)) {
			case ".pem", ".crt", ".cer", ".cert":
			default:
				return nil
			}
			if strings.HasPrefix(d.Name(), "chain") || strings.HasPrefix(d.Name(), "privkey") {
				return nil
			}
			info, err := os.Stat(p)
			if err != nil || !info.Mode().IsRegular() || info.Size() > maxCertificateFile {
				return nil
			}
			f, err := os.Open(p)
			if err != nil {
				return nil
			}
			raw, _ := io.ReadAll(io.LimitReader(f, maxCertificateFile))
			f.Close()
			if cert := firstCertificate(raw); cert != nil {
				name := cert.Subject.CommonName
				if name == "" && len(cert.DNSNames) > 0 {
					name = cert.DNSNames[0]
				}
				out = append(out, m1("wmi_host_certificate_expiry_timestamp_seconds", float64(cert.NotAfter.Unix()),
					"path", labelText(filepath.ToSlash(filepath.Join(folder, rel)), 200), "name", labelText(name, 120)))
			}
			return nil
		})
	}
	if len(out) == 0 {
		return nil, errNothing
	}
	return out, nil
}

// firstCertificate is a PEM file's first certificate: the leaf of a chain.
// Other blocks, such as private keys, are skipped.
func firstCertificate(raw []byte) *x509.Certificate {
	for {
		var block *pem.Block
		if block, raw = pem.Decode(raw); block == nil {
			return nil
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil
		}
		return cert
	}
}

// parseIPMI reads `ipmitool -c sdr list`: name,value,unit,status.
func parseIPMI(raw string) []metric {
	out := []metric{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Split(strings.TrimSpace(line), ",")
		if len(f) < 4 || f[3] == "ns" { // no reading
			continue
		}
		l := []string{"chip", "ipmi", "sensor", labelText(f[0], 60)}
		if v, err := strconv.ParseFloat(f[1], 64); err == nil {
			switch f[2] {
			case "degrees C":
				out = append(out, m1("wmi_host_temperature_celsius", v, l...))
			case "RPM":
				out = append(out, m1("wmi_host_fan_rpm", v, l...))
			case "Watts":
				out = append(out, m1("wmi_host_power_watts", v, l...))
			}
		}
		ok := 0.0
		if f[3] == "ok" {
			ok = 1
		}
		out = append(out, m1("wmi_host_hardware_sensor_ok", ok, "sensor", labelText(f[0], 60)))
	}
	return out
}

func collectIPMI(o *observer, ctx context.Context, h *hostCollectState) ([]metric, error) {
	raw, code, err := h.run(ctx, o.c, "ipmitool", "-c", "sdr", "list")
	if err != nil {
		return nil, err
	}
	out := parseIPMI(string(raw))
	if len(out) == 0 {
		if code != 0 {
			return nil, errNoAccess
		}
		return nil, errNothing
	}
	return out, nil
}

// parseGPUs reads nvidia-smi's CSV: index, name, use, memory used and total
// (MiB), temperature, power. "[N/A]" values are left out.
func parseGPUs(raw string) []metric {
	rows := csv.NewReader(strings.NewReader(raw))
	rows.TrimLeadingSpace, rows.FieldsPerRecord = true, -1
	all, _ := rows.ReadAll()
	names := []struct {
		metric string
		scale  float64
	}{{"wmi_host_gpu_utilization_percent", 1}, {"wmi_host_gpu_memory_used_bytes", 1 << 20}, {"wmi_host_gpu_memory_total_bytes", 1 << 20}, {"wmi_host_gpu_temperature_celsius", 1}, {"wmi_host_gpu_power_watts", 1}}
	out := []metric{}
	for i, f := range all {
		if len(f) < 7 || i >= 16 {
			continue
		}
		for j, n := range names {
			if v, err := strconv.ParseFloat(strings.TrimSpace(f[j+2]), 64); err == nil {
				out = append(out, m1(n.metric, v*n.scale, "gpu", labelText(f[0], 10), "name", labelText(f[1], 60)))
			}
		}
	}
	return out
}

func collectGPU(o *observer, ctx context.Context, h *hostCollectState) ([]metric, error) {
	raw, code, err := h.run(ctx, o.c, "nvidia-smi", "--query-gpu=index,name,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw", "--format=csv,noheader,nounits")
	if err != nil {
		return nil, err
	}
	if out := parseGPUs(string(raw)); len(out) > 0 {
		return out, nil
	}
	if code != 0 {
		return nil, errNoAccess
	}
	return nil, errNothing
}
