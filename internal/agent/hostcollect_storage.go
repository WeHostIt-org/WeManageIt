package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// smartReport is the part of smartctl's JSON the metrics use.
type smartReport struct {
	Device struct {
		Name     string `json:"name"`
		Protocol string `json:"protocol"`
	} `json:"device"`
	ModelName string `json:"model_name"`
	SCSIModel string `json:"scsi_model_name"`
	Status    *struct {
		Passed bool `json:"passed"`
	} `json:"smart_status"`
	Temperature *struct {
		Current float64 `json:"current"`
	} `json:"temperature"`
	PowerOn *struct {
		Hours float64 `json:"hours"`
	} `json:"power_on_time"`
	NVMe *struct {
		CriticalWarning float64  `json:"critical_warning"`
		PercentageUsed  *float64 `json:"percentage_used"`
		AvailableSpare  *float64 `json:"available_spare"`
		MediaErrors     float64  `json:"media_errors"`
	} `json:"nvme_smart_health_information_log"`
	ATA *struct {
		Table []struct {
			ID    int     `json:"id"`
			Value float64 `json:"value"`
			Raw   struct {
				Value float64 `json:"value"`
			} `json:"raw"`
		} `json:"table"`
	} `json:"ata_smart_attributes"`
	SCSIGrown *float64 `json:"scsi_grown_defect_list"`
}

// wearAttributes are the ATA attributes whose normalized value counts down
// from 100 as an SSD wears, in order of preference.
var wearAttributes = []int{231, 233, 202, 177, 173}

// smartMetrics converts one disk's report; nil when it holds no health
// (the disk sleeps, or does not report any).
func smartMetrics(device string, r smartReport) []metric {
	if r.Status == nil && r.NVMe == nil {
		return nil
	}
	l := []string{"device", device}
	out := []metric{m1("wmi_host_disk_info", 1, "device", device, "model", labelText(firstNonEmpty(r.ModelName, r.SCSIModel), 80), "protocol", labelText(r.Device.Protocol, 20))}
	healthy := 1.0
	if r.Status != nil && !r.Status.Passed || r.NVMe != nil && r.NVMe.CriticalWarning != 0 {
		healthy = 0
	}
	out = append(out, m1("wmi_host_disk_healthy", healthy, l...))
	if r.Temperature != nil && r.Temperature.Current > 0 {
		out = append(out, m1("wmi_host_disk_temperature_celsius", r.Temperature.Current, l...))
	}
	if r.PowerOn != nil {
		out = append(out, m1("wmi_host_disk_power_on_hours", r.PowerOn.Hours, l...))
	}
	if n := r.NVMe; n != nil {
		if n.PercentageUsed != nil {
			out = append(out, m1("wmi_host_disk_wear_percent", *n.PercentageUsed, l...))
		}
		if n.AvailableSpare != nil {
			out = append(out, m1("wmi_host_disk_spare_percent", *n.AvailableSpare, l...))
		}
		out = append(out, m1("wmi_host_disk_media_errors_total", n.MediaErrors, l...))
	}
	if r.SCSIGrown != nil {
		out = append(out, m1("wmi_host_disk_reallocated_sectors", *r.SCSIGrown, l...))
	}
	if r.ATA != nil {
		wear := map[int]float64{}
		for _, a := range r.ATA.Table {
			switch a.ID {
			case 5:
				out = append(out, m1("wmi_host_disk_reallocated_sectors", a.Raw.Value, l...))
			case 197:
				out = append(out, m1("wmi_host_disk_pending_sectors", a.Raw.Value, l...))
			case 198:
				out = append(out, m1("wmi_host_disk_media_errors_total", a.Raw.Value, l...))
			}
			if slices.Contains(wearAttributes, a.ID) {
				wear[a.ID] = a.Value
			}
		}
		for _, id := range wearAttributes {
			if v, ok := wear[id]; ok && v <= 100 {
				out = append(out, m1("wmi_host_disk_wear_percent", 100-v, l...))
				break
			}
		}
	}
	return out
}

func collectSMART(o *observer, ctx context.Context, h *hostCollectState) ([]metric, error) {
	raw, _, err := h.run(ctx, o.c, "smartctl", "--scan", "--json")
	if err != nil {
		return nil, err
	}
	var scan struct {
		Devices []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(raw, &scan); err != nil {
		return nil, err
	}
	if len(scan.Devices) == 0 {
		return nil, errNothing
	}
	out, kept := []metric{}, map[string][]metric{}
	for i, d := range scan.Devices {
		// The names come from smartctl; only device paths go back to it.
		if i >= 64 || !strings.HasPrefix(d.Name, "/dev/") || strings.ContainsAny(d.Name, " \t\n") || strings.HasPrefix(d.Type, "-") {
			continue
		}
		args := []string{"--json", "--info", "--health", "--attributes", "--nocheck=standby"}
		if d.Type != "" {
			args = append(args, "--device="+d.Type)
		}
		raw, _, err := h.run(ctx, o.c, "smartctl", append(args, d.Name)...)
		if err != nil {
			return nil, err
		}
		name := strings.TrimPrefix(d.Name, "/dev/")
		if _, ok := kept[name]; ok {
			// Several disks behind one controller share its device.
			name += ":" + labelText(d.Type, 40)
		}
		var r smartReport
		_ = json.Unmarshal(raw, &r)
		ms := smartMetrics(name, r)
		if ms == nil {
			ms = h.smart[name]
		}
		kept[name] = ms
		out = append(out, ms...)
	}
	h.smart = kept
	if len(out) == 0 {
		return nil, errNoAccess
	}
	return out, nil
}

// arrayMetrics describes one array.
func arrayMetrics(kind, name, state string, healthy bool, extra ...metric) []metric {
	ok := 0.0
	if healthy {
		ok = 1
	}
	out := []metric{m1("wmi_host_array_state", 1, "array", name, "kind", kind, "state", labelText(strings.ToLower(state), 40)), m1("wmi_host_array_healthy", ok, "array", name, "kind", kind)}
	return append(out, extra...)
}

var (
	mdCounts = regexp.MustCompile(`\[(\d+)/(\d+)\]`)
	mdSync   = regexp.MustCompile(`(resync|recovery|reshape|check)\s*=\s*([\d.]+)%`)
)

// parseMDStat reads /proc/mdstat.
func parseMDStat(raw string) []metric {
	out := []metric{}
	lines := strings.Split(raw, "\n")
	for i := 0; i < len(lines); i++ {
		name, rest, ok := strings.Cut(lines[i], " : ")
		if !ok || !strings.HasPrefix(name, "md") {
			continue
		}
		f := strings.Fields(rest)
		if len(f) == 0 {
			continue
		}
		state, healthy := f[0], f[0] == "active"
		failed := strings.Count(rest, "(F)")
		block := ""
		for i+1 < len(lines) && strings.HasPrefix(lines[i+1], " ") {
			i++
			block += lines[i] + "\n"
		}
		l := []string{"array", name, "kind", "mdraid"}
		extra := []metric{}
		if m := mdCounts.FindStringSubmatch(block); m != nil {
			want, _ := strconv.ParseFloat(m[1], 64)
			have, _ := strconv.ParseFloat(m[2], 64)
			extra = append(extra, m1("wmi_host_array_devices", want, l...), m1("wmi_host_array_devices_missing", want-have, l...))
			if have < want {
				state, healthy = "degraded", false
			}
		}
		if failed > 0 {
			state, healthy = "degraded", false
		}
		if m := mdSync.FindStringSubmatch(block); m != nil {
			if v, err := strconv.ParseFloat(m[2], 64); err == nil {
				extra = append(extra, m1("wmi_host_array_sync_percent", v, l...))
			}
			if healthy {
				state = m[1]
			}
		}
		out = append(out, arrayMetrics("mdraid", name, state, healthy, extra...)...)
	}
	return out
}

func number(s string) float64 { v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64); return v }

// parseZpools reads `zpool list -Hp -o name,size,allocated,free,health`.
func parseZpools(raw string) []metric {
	out := []metric{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) < 5 {
			continue
		}
		pool := labelText(f[0], 80)
		out = append(out, arrayMetrics("zfs", pool, f[4], f[4] == "ONLINE",
			m1("wmi_host_pool_size_bytes", number(f[1]), "pool", pool, "kind", "zfs"), m1("wmi_host_pool_used_bytes", number(f[2]), "pool", pool, "kind", "zfs"))...)
	}
	return out
}

// parseDatasets reads `zfs list -Hp -d 1 -o name,used,available`, at most 50.
func parseDatasets(raw string) []metric {
	out := []metric{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) < 3 || !strings.Contains(f[0], "/") || len(out) >= 100 {
			continue
		}
		l := []string{"dataset", labelText(f[0], 120)}
		out = append(out, m1("wmi_host_dataset_used_bytes", number(f[1]), l...), m1("wmi_host_dataset_available_bytes", number(f[2]), l...))
	}
	return out
}

// btrfsMetrics reads every mounted Btrfs filesystem from sysfs: missing
// devices and the device error counters.
func btrfsMetrics(root string) []metric {
	base := filepath.Join(root, "sys", "fs", "btrfs")
	entries, _ := os.ReadDir(base)
	out := []metric{}
	for _, e := range entries {
		if len(e.Name()) != 36 { // a filesystem's UUID
			continue
		}
		dir := filepath.Join(base, e.Name())
		name := labelText(string(readProc(dir, "label")), 60)
		if name == "" {
			name = e.Name()
		}
		devices, _ := os.ReadDir(filepath.Join(dir, "devinfo"))
		var missing, errs float64
		for _, d := range devices {
			if strings.TrimSpace(string(readProc(dir, "devinfo", d.Name(), "missing"))) == "1" {
				missing++
			}
			for _, line := range strings.Split(string(readProc(dir, "devinfo", d.Name(), "error_stats")), "\n") {
				if f := strings.Fields(line); len(f) == 2 {
					errs += number(f[1])
				}
			}
		}
		state := "online"
		if missing > 0 {
			state = "degraded"
		}
		l := []string{"array", name, "kind", "btrfs"}
		out = append(out, arrayMetrics("btrfs", name, state, missing == 0, m1("wmi_host_array_devices", float64(len(devices)), l...),
			m1("wmi_host_array_devices_missing", missing, l...), m1("wmi_host_array_errors_total", errs, l...))...)
	}
	return out
}

// parseINI reads Unraid's state files: key="value" lines under ["name"]
// headings. Values are only compared and parsed as numbers here, and the
// files' other settings are not kept.
func parseINI(raw string) (order []string, sections map[string]map[string]string) {
	sections = map[string]map[string]string{}
	name := ""
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			name = strings.Trim(line, `[]"`)
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if sections[name] == nil {
			sections[name] = map[string]string{}
			order = append(order, name)
		}
		sections[name][k] = strings.Trim(v, `"`)
	}
	return order, sections
}

// unraidMetrics reads the Unraid array, parity and cache from emhttp's
// state files.
func unraidMetrics(host string) []metric {
	_, all := parseINI(string(readProc(host, "var", "local", "emhttp", "var.ini")))
	v := all[""]
	if v == nil || v["mdState"] == "" {
		return nil
	}
	l := []string{"array", "unraid", "kind", "unraid"}
	missing := number(v["mdNumDisabled"]) + number(v["mdNumInvalid"]) + number(v["mdNumMissing"])
	started := v["mdState"] == "STARTED"
	state := v["mdState"]
	if started && missing > 0 {
		state = "degraded"
	}
	extra := []metric{m1("wmi_host_array_started", 0, l...), m1("wmi_host_array_devices", number(v["mdNumDisks"]), l...), m1("wmi_host_array_devices_missing", missing, l...),
		m1("wmi_host_array_errors_total", number(v["sbSyncErrs"]), l...)}
	if started {
		extra[0].value = 1
	}
	if size := number(v["mdResyncSize"]); size > 0 && number(v["mdResyncPos"]) > 0 {
		extra = append(extra, m1("wmi_host_array_sync_percent", 100*number(v["mdResyncPos"])/size, l...))
		if started && missing == 0 {
			state = "check"
		}
	}
	out := arrayMetrics("unraid", "unraid", state, started && missing == 0, extra...)
	order, disks := parseINI(string(readProc(host, "var", "local", "emhttp", "disks.ini")))
	for i, name := range order {
		d := disks[name]
		if i >= 60 || name == "" || strings.HasPrefix(d["status"], "DISK_NP") {
			continue // not present
		}
		dl := []string{"array", "unraid", "disk", labelText(name, 40), "role", labelText(strings.ToLower(d["type"]), 20)}
		ok := 0.0
		if d["status"] == "DISK_OK" {
			ok = 1
		}
		out = append(out, m1("wmi_host_array_disk_healthy", ok, dl...), m1("wmi_host_array_disk_errors_total", number(d["numErrors"]), dl...))
		if t := number(d["temp"]); t > 0 {
			out = append(out, m1("wmi_host_array_disk_temperature_celsius", t, dl...))
		}
	}
	return out
}

func collectStorage(o *observer, ctx context.Context, h *hostCollectState) ([]metric, error) {
	if err := o.linuxOnly(); err != nil {
		return nil, err
	}
	out := parseMDStat(string(readProc(h.root, "proc", "mdstat")))
	out = append(out, btrfsMetrics(h.root)...)
	if h.host != "" {
		out = append(out, unraidMetrics(h.host)...)
	}
	raw, code, err := h.run(ctx, o.c, "zpool", "list", "-Hp", "-o", "name,size,allocated,free,health")
	switch {
	case err == nil && code == 0:
		pools := parseZpools(string(raw))
		out = append(out, pools...)
		if len(pools) > 0 {
			if raw, code, err := h.run(ctx, o.c, "zfs", "list", "-Hp", "-d", "1", "-o", "name,used,available"); err == nil && code == 0 {
				out = append(out, parseDatasets(string(raw))...)
			}
		}
	case err != nil && !errors.Is(err, errNotInstalled) && !errors.Is(err, errNoAccess):
		return out, err
	}
	if len(out) == 0 {
		return nil, errNothing
	}
	return out, nil
}

// skippedFstab are entries that are not expected to be mounted all the
// time, or have no mount point.
func skippedFstab(f []string) bool {
	if len(f) < 4 || !strings.HasPrefix(f[1], "/") || f[2] == "swap" {
		return true
	}
	for _, o := range strings.Split(f[3], ",") {
		if o == "noauto" || o == "x-systemd.automount" {
			return true
		}
	}
	return false
}

func collectMounts(o *observer, _ context.Context, h *hostCollectState) ([]metric, error) {
	if err := o.linuxOnly(); err != nil {
		return nil, err
	}
	// PID 1's mounts are the host's, also when the agent runs in its own
	// mount namespace, whose root is read-only on purpose.
	raw := readProc(h.root, "proc", "1", "mounts")
	if len(raw) == 0 {
		raw = readProc(h.root, "proc", "mounts")
	}
	if len(raw) == 0 {
		return nil, errNoAccess
	}
	mounted, wantRO, seen := map[string]bool{}, map[string]bool{}, map[string]bool{}
	fstab := strings.Split(string(readProc(firstNonEmpty(h.host, h.root), "etc", "fstab")), "\n")
	for _, line := range fstab {
		if f := strings.Fields(line); len(f) >= 4 && slices.Contains(strings.Split(f[3], ","), "ro") {
			wantRO[unescapeMount(f[1])] = true
		}
	}
	out := []metric{}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		at := unescapeMount(f[1])
		mounted[at] = true
		if !observedFilesystems[f[2]] || seen[f[0]] || wantRO[at] || len(out) >= 100 {
			continue
		}
		seen[f[0]] = true
		ro := 0.0
		if slices.Contains(strings.Split(f[3], ","), "ro") {
			ro = 1
		}
		out = append(out, m1("wmi_host_mount_read_only", ro, "mountpoint", labelText(at, 200), "fstype", f[2]))
	}
	for _, line := range fstab {
		f := strings.Fields(line)
		if strings.HasPrefix(strings.TrimSpace(line), "#") || skippedFstab(f) || len(out) >= 200 {
			continue
		}
		missing, at := 0.0, unescapeMount(f[1])
		if len(at) > 1 {
			at = strings.TrimRight(at, "/")
		}
		if !mounted[at] {
			missing = 1
		}
		out = append(out, m1("wmi_host_mount_missing", missing, "mountpoint", labelText(at, 200), "fstype", labelText(f[2], 20)))
	}
	return out, nil
}

// hostReadable tells a missing folder from one the agent may not read.
func hostReadable(dir string) error {
	_, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return errNothing
	}
	return err
}
