package observability

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/query"
)

// Host health (docs/HOST-HEALTH.md): a server's latest host metrics, read
// from the metrics store with the caller's reach, as one document, with the
// problems they show.

// HostProblem is something wrong on a server.
type HostProblem struct {
	Level  string `json:"level"` // critical, warning, info
	Area   string `json:"area"`  // disks, arrays, filesystems, cpu, memory, network, sensors, services, time, updates, certificates
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

// HostCollectorState is how a collector does on the server.
type HostCollectorState struct {
	Name          string  `json:"name"`
	State         string  `json:"state"` // ok, not_installed, no_access, nothing, error, or "" before it reported
	CPUSeconds    float64 `json:"cpuSeconds"`
	Seconds       float64 `json:"seconds"`
	DroppedSeries float64 `json:"droppedSeries"`
}

// HostDisk is one disk. Values the disk does not report are null.
type HostDisk struct {
	Device       string   `json:"device"`
	Model        string   `json:"model"`
	Healthy      *bool    `json:"healthy"`
	WearPercent  *float64 `json:"wearPercent"`
	Temperature  *float64 `json:"temperature"`
	PowerOnHours *float64 `json:"powerOnHours"`
	Reallocated  *float64 `json:"reallocatedSectors"`
	Pending      *float64 `json:"pendingSectors"`
	MediaErrors  *float64 `json:"mediaErrors"`
	LatencyMs    *float64 `json:"latencyMs"`
	Queue        *float64 `json:"queue"`
	BusyPercent  *float64 `json:"busyPercent"`
	ReadBps      *float64 `json:"readBytesPerSecond"`
	WriteBps     *float64 `json:"writeBytesPerSecond"`
}

// HostArrayDisk is a disk of an Unraid array.
type HostArrayDisk struct {
	Name        string   `json:"name"`
	Role        string   `json:"role"`
	Healthy     bool     `json:"healthy"`
	Errors      float64  `json:"errors"`
	Temperature *float64 `json:"temperature"`
}

// HostArray is a RAID array, pool or filesystem of several devices.
type HostArray struct {
	Name        string          `json:"name"`
	Kind        string          `json:"kind"` // mdraid, zfs, btrfs, unraid
	State       string          `json:"state"`
	Healthy     bool            `json:"healthy"`
	Devices     *float64        `json:"devices"`
	Missing     *float64        `json:"missing"`
	Errors      *float64        `json:"errors"`
	SyncPercent *float64        `json:"syncPercent"`
	SizeBytes   *float64        `json:"sizeBytes"`
	UsedBytes   *float64        `json:"usedBytes"`
	Disks       []HostArrayDisk `json:"disks"`
}

// HostDataset is a ZFS dataset.
type HostDataset struct {
	Name           string  `json:"name"`
	UsedBytes      float64 `json:"usedBytes"`
	AvailableBytes float64 `json:"availableBytes"`
}

// HostFilesystem is a mounted (or missing) filesystem.
type HostFilesystem struct {
	Mount          string   `json:"mount"`
	Type           string   `json:"type"`
	SizeBytes      *float64 `json:"sizeBytes"`
	AvailableBytes *float64 `json:"availableBytes"`
	Inodes         *float64 `json:"inodes"`
	InodesFree     *float64 `json:"inodesFree"`
	ReadOnly       bool     `json:"readOnly"`
	Missing        bool     `json:"missing"`
}

// HostCore is one CPU.
type HostCore struct {
	CPU     string   `json:"cpu"`
	Percent *float64 `json:"percent"`
	Steal   *float64 `json:"stealPercent"`
	Hertz   *float64 `json:"hertz"`
}

// HostCPU is the server's processor.
type HostCPU struct {
	Load1     *float64   `json:"load1"`
	Load5     *float64   `json:"load5"`
	Load15    *float64   `json:"load15"`
	Throttles *float64   `json:"thermalThrottles"`
	Cores     []HostCore `json:"cores"`
}

// HostMemory is where the memory goes.
type HostMemory struct {
	Total     *float64 `json:"totalBytes"`
	Available *float64 `json:"availableBytes"`
	Cached    *float64 `json:"cachedBytes"`
	Buffers   *float64 `json:"buffersBytes"`
	SwapTotal *float64 `json:"swapTotalBytes"`
	SwapFree  *float64 `json:"swapFreeBytes"`
	SwapInBps *float64 `json:"swapInBytesPerSecond"`
	SwapOut   *float64 `json:"swapOutBytesPerSecond"`
	OOMKills  *float64 `json:"oomKills"`
}

// HostLink is a network interface.
type HostLink struct {
	Device string   `json:"device"`
	Up     *bool    `json:"up"`
	Speed  *float64 `json:"bitsPerSecond"`
	Errors *float64 `json:"errorsPerSecond"`
	Drops  *float64 `json:"dropsPerSecond"`
}

// HostSensor is a temperature, fan or power reading.
type HostSensor struct {
	Kind   string   `json:"kind"` // temperature, fan, power
	Chip   string   `json:"chip"`
	Sensor string   `json:"sensor"`
	Value  float64  `json:"value"`
	Limit  *float64 `json:"limit"`
}

// HostCount is a name with a number.
type HostCount struct {
	Name  string  `json:"name"`
	Count float64 `json:"count"`
}

// HostProcess is what the processes of one name use together.
type HostProcess struct {
	Name        string   `json:"name"`
	Container   string   `json:"container"`
	Count       float64  `json:"count"`
	CPUPercent  *float64 `json:"cpuPercent"`
	MemoryBytes float64  `json:"memoryBytes"`
	DiskBps     *float64 `json:"diskBytesPerSecond"`
}

// HostCertificate is a certificate file.
type HostCertificate struct {
	Path    string    `json:"path"`
	Name    string    `json:"name"`
	Expires time.Time `json:"expires"`
}

// HostGPU is a graphics processor.
type HostGPU struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Percent     *float64 `json:"percent"`
	MemoryUsed  *float64 `json:"memoryUsedBytes"`
	MemoryTotal *float64 `json:"memoryTotalBytes"`
	Temperature *float64 `json:"temperature"`
	Watts       *float64 `json:"watts"`
}

// HostKernel is the running kernel against the fleet's.
type HostKernel struct {
	Release string `json:"release"`
	System  string `json:"system"`
	// Newest is the newest kernel among the servers in reach with the same
	// operating system, and Behind whether this one runs an older one.
	Newest string `json:"newest"`
	Behind bool   `json:"behind"`
}

// HostHealth is one server's health.
type HostHealth struct {
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	// At is the newest reading's time, null before the first.
	At              *time.Time           `json:"at"`
	Problems        []HostProblem        `json:"problems"`
	Collectors      []HostCollectorState `json:"collectors"`
	Disks           []HostDisk           `json:"disks"`
	Arrays          []HostArray          `json:"arrays"`
	Datasets        []HostDataset        `json:"datasets"`
	Filesystems     []HostFilesystem     `json:"filesystems"`
	CPU             HostCPU              `json:"cpu"`
	Memory          HostMemory           `json:"memory"`
	Links           []HostLink           `json:"links"`
	Conntrack       *float64             `json:"conntrackEntries"`
	ConntrackLimit  *float64             `json:"conntrackLimit"`
	Sensors         []HostSensor         `json:"sensors"`
	Units           []HostCount          `json:"units"`
	FailedUnits     []string             `json:"failedUnits"`
	RestartedUnits  []HostCount          `json:"restartedUnits"`
	TimeSynced      *bool                `json:"timeSynchronized"`
	TimeOffset      *float64             `json:"timeOffsetSeconds"`
	Updates         *float64             `json:"updatesPending"`
	SecurityUpdates *float64             `json:"securityUpdatesPending"`
	ListsAge        *float64             `json:"packageListsAgeSeconds"`
	RestartNeeded   *bool                `json:"restartNeeded"`
	Kernel          HostKernel           `json:"kernel"`
	Processes       []HostProcess        `json:"processes"`
	Certificates    []HostCertificate    `json:"certificates"`
	GPUs            []HostGPU            `json:"gpus"`
}

// HostSummary is one server in the fleet's list.
type HostSummary struct {
	EnvironmentID string        `json:"environmentId"`
	Name          string        `json:"name"`
	At            *time.Time    `json:"at"`
	Critical      int           `json:"critical"`
	Warnings      int           `json:"warnings"`
	Problems      []HostProblem `json:"problems"`
	Kernel        HostKernel    `json:"kernel"`
}

// hostMetricNames are the basic metrics health reads beside wmi_host_*.
const hostMetricNames = `node_cpu_seconds_total|node_load(1|5|15)|node_memory_(MemTotal|MemAvailable|Cached|Buffers|SwapTotal|SwapFree)_bytes|` +
	`node_disk_(reads_completed|writes_completed|read_time_seconds|write_time_seconds|io_time_seconds|io_time_weighted_seconds|read_bytes|written_bytes)_total|` +
	`node_network_(receive|transmit)_(errs|drop)_total|node_filesystem_(size_bytes|avail_bytes|files|files_free)|node_uname_info|node_os_info`

// hostCollectorNames are the host collectors' metrics, without the names
// monitoring's own samples answer for (query.Families).
const hostCollectorNames = `wmi_host_(collector|disk_(info|healthy|temperature|power|wear|spare|reallocated|pending|media)|array|pool|dataset|mount|cpu_(frequency|thermal)|` +
	`temperature|fan|power|hardware|oom|swap|network|conntrack|unit|time|updates|security|reboot|package|process|certificate|gpu).*`

// hostProblemNames are the metrics the fleet's list needs.
const hostProblemNames = `wmi_host_(disk_(healthy|wear_percent|pending_sectors)|array_(healthy|state|disk_healthy)|mount_(read_only|missing)|temperature_celsius|temperature_limit_celsius|` +
	`cpu_thermal_throttles_total|oom_kills_total|conntrack_entries|conntrack_limit|unit_failed|time_synchronized|time_offset_seconds|security_updates_pending|updates_pending|` +
	`reboot_required|certificate_expiry_timestamp_seconds|hardware_sensor_ok)|node_filesystem_(files|files_free)|node_uname_info|node_os_info`

// hostSeries is one series' first and last sample in the window.
type hostSeries struct {
	labels      model.Labels
	first, last model.Sample
}

func (s hostSeries) label(name string) string { return s.labels.Get(name) }

// rate is the series' increase per second over the window; nil with one
// sample, or when the counter went back.
func (s hostSeries) rate() *float64 {
	dt := float64(s.last.T-s.first.T) / 1000
	if dt <= 0 || s.last.V < s.first.V {
		return nil
	}
	v := (s.last.V - s.first.V) / dt
	return &v
}

// hostData is a server's series by metric name.
type hostData map[string][]hostSeries

// one returns the latest value of the first series of name whose labels
// match, or nil.
func (d hostData) one(name string, kv ...string) *float64 {
	if s := d.series(name, kv...); s != nil {
		v := s.last.V
		return &v
	}
	return nil
}

func (d hostData) series(name string, kv ...string) *hostSeries {
next:
	for i := range d[name] {
		for j := 0; j+1 < len(kv); j += 2 {
			if d[name][i].label(kv[j]) != kv[j+1] {
				continue next
			}
		}
		return &d[name][i]
	}
	return nil
}

func (d hostData) rate(name string, kv ...string) *float64 {
	if s := d.series(name, kv...); s != nil {
		return s.rate()
	}
	return nil
}

func (d hostData) flag(name string, kv ...string) *bool {
	v := d.one(name, kv...)
	if v == nil {
		return nil
	}
	b := *v != 0
	return &b
}

// readHosts reads metrics of the servers in the caller's reach, by server.
func (m *Module) readHosts(ctx context.Context, scope promql.Scope, names, environment string) (map[string]hostData, error) {
	name, err := promql.NewMatcher(promql.MatchRegexp, model.MetricName, names)
	if err != nil {
		return nil, err
	}
	source, _ := promql.NewMatcher(promql.MatchEqual, model.Source, "agent")
	ms := append([]*promql.Matcher{name, source}, scope.Matchers()...)
	if environment != "" {
		env, err := promql.NewMatcher(promql.MatchEqual, model.Environment, environment)
		if err != nil {
			return nil, err
		}
		ms = append(ms, env)
	}
	now := time.Now()
	list, err := m.Engine.Querier(0).Select(ctx, now.Add(-hostWindow).UnixMilli(), now.UnixMilli(), ms)
	if err != nil {
		return nil, err
	}
	out := map[string]hostData{}
	newest := map[string]int64{}
	for _, s := range list {
		env, metric := s.Labels.Get(model.Environment), s.Labels.Get(model.MetricName)
		if env == "" || len(s.Samples) == 0 {
			continue
		}
		if out[env] == nil {
			out[env] = hostData{}
		}
		x := hostSeries{labels: s.Labels, first: s.Samples[0], last: s.Samples[len(s.Samples)-1]}
		out[env][metric] = append(out[env][metric], x)
		newest[env] = max(newest[env], x.last.T)
	}
	// A series its server no longer sends is over, such as a unit that
	// recovered or an array's earlier state. Slow metrics intervals (up to
	// five minutes) still count as current for the basic metrics.
	for _, d := range out {
		for metric, series := range d {
			age := int64(6 * time.Minute / time.Millisecond)
			if strings.HasPrefix(metric, "wmi_host_") {
				age = int64(agentprotocol.HostSampleS * 1500)
			}
			var latest int64
			for _, s := range series {
				latest = max(latest, s.last.T)
			}
			if strings.HasPrefix(metric, "wmi_host_") {
				latest = max(latest, newestOf(d))
			}
			d[metric] = slices.DeleteFunc(series, func(s hostSeries) bool { return s.last.T < latest-age })
			slices.SortFunc(d[metric], func(a, b hostSeries) int { return cmp.Compare(a.labels.Key(), b.labels.Key()) })
		}
	}
	return out, nil
}

// newestOf is the time of the newest collector reading.
func newestOf(d hostData) int64 {
	var t int64
	for name, series := range d {
		if strings.HasPrefix(name, "wmi_host_") {
			for _, s := range series {
				t = max(t, s.last.T)
			}
		}
	}
	return t
}

// at is the newest reading's time.
func (d hostData) at() *time.Time {
	var t int64
	for _, series := range d {
		for _, s := range series {
			t = max(t, s.last.T)
		}
	}
	if t == 0 {
		return nil
	}
	at := time.UnixMilli(t).UTC()
	return &at
}

func below(v *float64, limit float64) bool { return v != nil && *v < limit }

// problems lists what is wrong, worst first.
func (d hostData) problems(now time.Time) []HostProblem {
	out := []HostProblem{}
	add := func(level, area, title, detail string) {
		out = append(out, HostProblem{Level: level, Area: area, Title: title, Detail: detail})
	}
	for _, s := range d["wmi_host_disk_healthy"] {
		if s.last.V == 0 {
			add("critical", "disks", "Disk "+s.label("device")+" is failing", "The disk reports that it may stop working soon. Copy its data and replace it.")
		}
	}
	for _, s := range d["wmi_host_disk_wear_percent"] {
		if s.last.V >= 90 {
			add("warning", "disks", "Disk "+s.label("device")+" is worn out", fmt.Sprintf("%.0f%% of its rated life is used.", s.last.V))
		}
	}
	for _, s := range d["wmi_host_disk_pending_sectors"] {
		if s.last.V > 0 {
			add("warning", "disks", "Disk "+s.label("device")+" has unreadable sectors", fmt.Sprintf("%.0f sectors wait to be replaced.", s.last.V))
		}
	}
	for _, s := range d["wmi_host_array_healthy"] {
		if s.last.V != 0 {
			continue
		}
		name, state := s.label("array"), "not healthy"
		if x := d.series("wmi_host_array_state", "array", name, "kind", s.label("kind")); x != nil {
			state = x.label("state")
		}
		if state == "stopped" {
			add("warning", "arrays", "The "+name+" array is stopped", "Its disks are not available until it is started.")
			continue
		}
		add("critical", "arrays", "Array "+name+" is "+state, "Another failed disk may lose data. Replace the failed device.")
	}
	for _, s := range d["wmi_host_array_disk_healthy"] {
		if s.last.V == 0 {
			add("critical", "arrays", "Disk "+s.label("disk")+" of "+s.label("array")+" is not healthy", "")
		}
	}
	for _, s := range d["wmi_host_mount_read_only"] {
		if s.last.V != 0 {
			add("critical", "filesystems", s.label("mountpoint")+" is read-only", "The kernel mounts a filesystem read-only after errors. Check the disk and the system log.")
		}
	}
	for _, s := range d["wmi_host_mount_missing"] {
		if s.last.V != 0 {
			add("warning", "filesystems", s.label("mountpoint")+" is not mounted", "It is listed in /etc/fstab.")
		}
	}
	for _, s := range d["node_filesystem_files"] {
		free := d.one("node_filesystem_files_free", "mountpoint", s.label("mountpoint"))
		if s.last.V > 0 && free != nil && *free/s.last.V < 0.05 {
			add("warning", "filesystems", s.label("mountpoint")+" is nearly out of inodes", "No new files can be made there once they run out, even with space left.")
		}
	}
	for _, s := range d["wmi_host_temperature_celsius"] {
		limit := d.one("wmi_host_temperature_limit_celsius", "chip", s.label("chip"), "sensor", s.label("sensor"))
		if limit != nil && s.last.V >= *limit {
			add("critical", "sensors", s.label("chip")+" "+s.label("sensor")+" is too hot", fmt.Sprintf("%.0f °C, with a limit of %.0f °C.", s.last.V, *limit))
		}
	}
	if s := d.series("wmi_host_cpu_thermal_throttles_total"); s != nil && s.last.V > s.first.V {
		add("warning", "cpu", "The CPU slows down because of heat", "Check the fans and the airflow.")
	}
	if s := d.series("wmi_host_oom_kills_total"); s != nil && s.last.V > s.first.V {
		add("warning", "memory", "Processes were stopped because memory ran out", fmt.Sprintf("%.0f in the last ten minutes.", s.last.V-s.first.V))
	}
	if n, limit := d.one("wmi_host_conntrack_entries"), d.one("wmi_host_conntrack_limit"); n != nil && limit != nil && *limit > 0 && *n / *limit >= 0.8 {
		add("warning", "network", "The connection tracking table is nearly full", "New connections are dropped once it is full.")
	}
	for _, s := range d["wmi_host_hardware_sensor_ok"] {
		if s.last.V == 0 {
			add("warning", "sensors", "Hardware sensor "+s.label("sensor")+" reports a problem", "")
		}
	}
	if failed := d["wmi_host_unit_failed"]; len(failed) > 0 {
		names := []string{}
		for _, s := range failed {
			names = append(names, s.label("unit"))
		}
		title := strconv.Itoa(len(names)) + " services failed"
		if len(names) == 1 {
			title = names[0] + " failed"
		}
		if len(names) > 5 {
			names = append(names[:5], fmt.Sprintf("and %d more", len(failed)-5))
		}
		add("warning", "services", title, strings.Join(names, ", "))
	}
	if below(d.one("wmi_host_time_synchronized"), 1) {
		add("warning", "time", "The clock is not synchronized", "Set up a time service, such as chrony or systemd-timesyncd.")
	} else if v := d.one("wmi_host_time_offset_seconds"); v != nil && *v >= 0.5 {
		add("warning", "time", "The clock is off", fmt.Sprintf("By %.1f seconds.", *v))
	}
	for _, s := range d["wmi_host_certificate_expiry_timestamp_seconds"] {
		left := time.Unix(int64(s.last.V), 0).Sub(now)
		switch {
		case left <= 0:
			add("critical", "certificates", "The certificate for "+s.label("name")+" has expired", s.label("path"))
		case left < 14*24*time.Hour:
			add("warning", "certificates", fmt.Sprintf("The certificate for %s expires in %d days", s.label("name"), int(left.Hours()/24)), s.label("path"))
		}
	}
	if v := d.one("wmi_host_security_updates_pending"); v != nil && *v > 0 {
		add("warning", "updates", fmt.Sprintf("%.0f security updates are pending", *v), "")
	}
	if v := d.one("wmi_host_reboot_required"); v != nil && *v > 0 {
		add("info", "updates", "The server needs a restart", "Updates take effect after it.")
	}
	order := map[string]int{"critical": 0, "warning": 1, "info": 2}
	slices.SortStableFunc(out, func(a, b HostProblem) int { return order[a.Level] - order[b.Level] })
	return out
}

var releaseNumbers = regexp.MustCompile(`\d+`)

// newerKernel reports whether kernel release a is newer than b, by their
// numbers in order.
func newerKernel(a, b string) bool {
	x, y := releaseNumbers.FindAllString(a, -1), releaseNumbers.FindAllString(b, -1)
	for i := range min(len(x), len(y)) {
		m, _ := strconv.ParseUint(x[i], 10, 64)
		n, _ := strconv.ParseUint(y[i], 10, 64)
		if m != n {
			return m > n
		}
	}
	return len(x) > len(y)
}

// kernels compares each server's kernel with the newest one of the servers
// that run the same operating system.
func kernels(all map[string]hostData) map[string]HostKernel {
	out, newest := map[string]HostKernel{}, map[string]string{}
	for env, d := range all {
		k := HostKernel{}
		if s := d.series("node_uname_info"); s != nil {
			k.Release = s.label("release")
		}
		if s := d.series("node_os_info"); s != nil {
			k.System = strings.TrimSpace(s.label("name") + " " + s.label("version_id"))
		}
		out[env] = k
		if k.System != "" && k.Release != "" && (newest[k.System] == "" || newerKernel(k.Release, newest[k.System])) {
			newest[k.System] = k.Release
		}
	}
	for env, k := range out {
		k.Newest = newest[k.System]
		k.Behind = k.Newest != "" && k.Release != "" && newerKernel(k.Newest, k.Release)
		out[env] = k
	}
	return out
}

func (m *Module) hostFleet(w http.ResponseWriter, r *http.Request) {
	scope, err := query.ScopeFor(r, m.DB, false)
	if err != nil {
		platform.Error(w, 500, "Servers could not be read")
		return
	}
	all, err := m.readHosts(r.Context(), scope, hostProblemNames, "")
	if err != nil {
		platform.Error(w, 500, "The host metrics could not be read")
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text, name FROM environments ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Servers could not be read")
		return
	}
	defer rows.Close()
	reach, ks, out := platform.Reaching(r, "read"), kernels(all), []HostSummary{}
	for rows.Next() {
		var s HostSummary
		if rows.Scan(&s.EnvironmentID, &s.Name) != nil || !reach("server", s.EnvironmentID) {
			continue
		}
		d := all[s.EnvironmentID]
		s.At, s.Problems, s.Kernel = d.at(), d.problems(time.Now()), ks[s.EnvironmentID]
		for _, p := range s.Problems {
			switch p.Level {
			case "critical":
				s.Critical++
			case "warning":
				s.Warnings++
			}
		}
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) hostHealth(w http.ResponseWriter, r *http.Request) {
	env := r.PathValue("environmentId")
	var name string
	if _, err := uuid.Parse(env); err != nil || !platform.Reaching(r, "read")("server", env) ||
		m.DB.QueryRow(r.Context(), `SELECT name FROM environments WHERE id=$1`, env).Scan(&name) != nil {
		platform.Error(w, 404, "Server not found")
		return
	}
	scope, err := query.ScopeFor(r, m.DB, false)
	if err != nil {
		platform.Error(w, 500, "The server could not be read")
		return
	}
	all, err := m.readHosts(r.Context(), scope, hostCollectorNames+"|"+hostMetricNames, env)
	if err != nil {
		platform.Error(w, 500, "The host metrics could not be read")
		return
	}
	fleet, err := m.readHosts(r.Context(), scope, `node_uname_info|node_os_info`, "")
	if err != nil {
		platform.Error(w, 500, "The host metrics could not be read")
		return
	}
	h := all[env].health(time.Now())
	h.EnvironmentID, h.Name, h.Kernel = env, name, kernels(fleet)[env]
	for _, c := range m.hostSettingsOf(r.Context(), env).Collectors {
		if !c.On {
			continue
		}
		st := HostCollectorState{Name: c.Name}
		if s := all[env].series("wmi_host_collector_state", "collector", c.Name); s != nil {
			st.State = s.label("state")
		}
		for v, metric := range map[*float64]string{&st.CPUSeconds: "wmi_host_collector_cpu_seconds", &st.Seconds: "wmi_host_collector_duration_seconds", &st.DroppedSeries: "wmi_host_collector_dropped_series"} {
			if x := all[env].one(metric, "collector", c.Name); x != nil {
				*v = *x
			}
		}
		h.Collectors = append(h.Collectors, st)
	}
	platform.JSON(w, 200, h)
}

func ratio(a, b *float64, scale float64) *float64 {
	if a == nil || b == nil || *b <= 0 {
		return nil
	}
	v := *a / *b * scale
	return &v
}

func sum(vs ...*float64) *float64 {
	var out *float64
	for _, v := range vs {
		if v == nil {
			continue
		}
		if out == nil {
			out = new(float64)
		}
		*out += *v
	}
	return out
}

func scaled(v *float64, by float64) *float64 {
	if v == nil {
		return nil
	}
	x := *v * by
	return &x
}

// health builds the document from the server's series.
func (d hostData) health(now time.Time) HostHealth {
	h := HostHealth{At: d.at(), Problems: d.problems(now), Collectors: []HostCollectorState{}, Disks: []HostDisk{}, Arrays: []HostArray{}, Datasets: []HostDataset{},
		Filesystems: []HostFilesystem{}, CPU: HostCPU{Cores: []HostCore{}}, Links: []HostLink{}, Sensors: []HostSensor{}, Units: []HostCount{}, FailedUnits: []string{},
		RestartedUnits: []HostCount{}, Processes: []HostProcess{}, Certificates: []HostCertificate{}, GPUs: []HostGPU{}}
	h.disks(d)
	h.storage(d)

	h.CPU.Load1, h.CPU.Load5, h.CPU.Load15, h.CPU.Throttles = d.one("node_load1"), d.one("node_load5"), d.one("node_load15"), d.one("wmi_host_cpu_thermal_throttles_total")
	for _, s := range d["node_cpu_seconds_total"] {
		if s.label("mode") != "idle" {
			continue
		}
		cpu := s.label("cpu")
		c := HostCore{CPU: cpu, Hertz: d.one("wmi_host_cpu_frequency_hertz", "cpu", cpu), Steal: scaled(d.rate("node_cpu_seconds_total", "cpu", cpu, "mode", "steal"), 100)}
		if idle := sum(s.rate(), d.rate("node_cpu_seconds_total", "cpu", cpu, "mode", "iowait")); idle != nil {
			v := math.Min(100, math.Max(0, 100-*idle*100))
			c.Percent = &v
		}
		h.CPU.Cores = append(h.CPU.Cores, c)
	}
	slices.SortFunc(h.CPU.Cores, func(a, b HostCore) int {
		x, _ := strconv.Atoi(a.CPU)
		y, _ := strconv.Atoi(b.CPU)
		return x - y
	})
	mem := func(field string) *float64 { return d.one("node_memory_" + field + "_bytes") }
	h.Memory = HostMemory{Total: mem("MemTotal"), Available: mem("MemAvailable"), Cached: mem("Cached"), Buffers: mem("Buffers"), SwapTotal: mem("SwapTotal"), SwapFree: mem("SwapFree"),
		SwapInBps: d.rate("wmi_host_swap_in_bytes_total"), SwapOut: d.rate("wmi_host_swap_out_bytes_total"), OOMKills: d.one("wmi_host_oom_kills_total")}
	for _, s := range d["wmi_host_network_up"] {
		dev := s.label("device")
		h.Links = append(h.Links, HostLink{Device: dev, Up: d.flag("wmi_host_network_up", "device", dev), Speed: d.one("wmi_host_network_speed_bits_per_second", "device", dev),
			Errors: sum(d.rate("node_network_receive_errs_total", "device", dev), d.rate("node_network_transmit_errs_total", "device", dev)),
			Drops:  sum(d.rate("node_network_receive_drop_total", "device", dev), d.rate("node_network_transmit_drop_total", "device", dev))})
	}
	h.Conntrack, h.ConntrackLimit = d.one("wmi_host_conntrack_entries"), d.one("wmi_host_conntrack_limit")
	for _, k := range [][2]string{{"temperature", "wmi_host_temperature_celsius"}, {"fan", "wmi_host_fan_rpm"}, {"power", "wmi_host_power_watts"}} {
		for _, s := range d[k[1]] {
			x := HostSensor{Kind: k[0], Chip: s.label("chip"), Sensor: s.label("sensor"), Value: s.last.V}
			if k[0] == "temperature" {
				x.Limit = d.one("wmi_host_temperature_limit_celsius", "chip", x.Chip, "sensor", x.Sensor)
			}
			h.Sensors = append(h.Sensors, x)
		}
	}
	for _, s := range d["wmi_host_units"] {
		h.Units = append(h.Units, HostCount{s.label("state"), s.last.V})
	}
	for _, s := range d["wmi_host_unit_failed"] {
		h.FailedUnits = append(h.FailedUnits, s.label("unit"))
	}
	for _, s := range d["wmi_host_unit_restarts_total"] {
		h.RestartedUnits = append(h.RestartedUnits, HostCount{s.label("unit"), s.last.V})
	}
	slices.SortStableFunc(h.RestartedUnits, func(a, b HostCount) int { return cmp.Compare(b.Count, a.Count) })
	h.TimeSynced, h.TimeOffset = d.flag("wmi_host_time_synchronized"), d.one("wmi_host_time_offset_seconds")
	h.Updates, h.SecurityUpdates, h.ListsAge = d.one("wmi_host_updates_pending"), d.one("wmi_host_security_updates_pending"), d.one("wmi_host_package_lists_age_seconds")
	h.RestartNeeded = d.flag("wmi_host_reboot_required")
	for _, s := range d["wmi_host_process_memory_bytes"] {
		l := []string{"process", s.label("process"), "container", s.label("container")}
		p := HostProcess{Name: l[1], Container: l[3], MemoryBytes: s.last.V, CPUPercent: d.one("wmi_host_process_cpu_percent", l...), DiskBps: d.one("wmi_host_process_io_bytes_per_second", l...)}
		if n := d.one("wmi_host_process_count", l...); n != nil {
			p.Count = *n
		}
		h.Processes = append(h.Processes, p)
	}
	slices.SortStableFunc(h.Processes, func(a, b HostProcess) int {
		var x, y float64
		if a.CPUPercent != nil {
			x = *a.CPUPercent
		}
		if b.CPUPercent != nil {
			y = *b.CPUPercent
		}
		return cmp.Or(cmp.Compare(y, x), cmp.Compare(b.MemoryBytes, a.MemoryBytes))
	})
	for _, s := range d["wmi_host_certificate_expiry_timestamp_seconds"] {
		h.Certificates = append(h.Certificates, HostCertificate{Path: s.label("path"), Name: s.label("name"), Expires: time.Unix(int64(s.last.V), 0).UTC()})
	}
	slices.SortStableFunc(h.Certificates, func(a, b HostCertificate) int { return a.Expires.Compare(b.Expires) })
	for _, s := range d["wmi_host_gpu_memory_total_bytes"] {
		id := s.label("gpu")
		h.GPUs = append(h.GPUs, HostGPU{ID: id, Name: s.label("name"), MemoryTotal: d.one("wmi_host_gpu_memory_total_bytes", "gpu", id), MemoryUsed: d.one("wmi_host_gpu_memory_used_bytes", "gpu", id),
			Percent: d.one("wmi_host_gpu_utilization_percent", "gpu", id), Temperature: d.one("wmi_host_gpu_temperature_celsius", "gpu", id), Watts: d.one("wmi_host_gpu_power_watts", "gpu", id)})
	}
	return h
}

func (h *HostHealth) disks(d hostData) {
	names := []string{}
	for _, s := range d["node_disk_reads_completed_total"] {
		names = append(names, s.label("device"))
	}
	// smartctl names an NVMe disk's controller (nvme0), the kernel its
	// namespace (nvme0n1).
	health := map[string]string{}
	for _, s := range d["wmi_host_disk_healthy"] {
		dev := s.label("device")
		i := slices.IndexFunc(names, func(n string) bool {
			return n == dev || strings.HasPrefix(dev, "nvme") && strings.HasPrefix(n, dev+"n")
		})
		if i >= 0 {
			health[names[i]] = dev
		} else {
			names = append(names, dev)
			health[dev] = dev
		}
	}
	for _, n := range names {
		// Device mapper and RAID devices have no health of their own; their
		// disks and arrays are listed.
		if health[n] == "" && (strings.HasPrefix(n, "dm-") || strings.HasPrefix(n, "md") || strings.HasPrefix(n, "sr") || strings.HasPrefix(n, "nbd")) {
			continue
		}
		l, s := []string{"device", n}, []string{"device", health[n]}
		x := HostDisk{Device: n}
		if health[n] != "" {
			if info := d.series("wmi_host_disk_info", s...); info != nil {
				x.Model = info.label("model")
			}
			x.Healthy, x.WearPercent, x.Temperature = d.flag("wmi_host_disk_healthy", s...), d.one("wmi_host_disk_wear_percent", s...), d.one("wmi_host_disk_temperature_celsius", s...)
			x.PowerOnHours, x.Reallocated, x.Pending = d.one("wmi_host_disk_power_on_hours", s...), d.one("wmi_host_disk_reallocated_sectors", s...), d.one("wmi_host_disk_pending_sectors", s...)
			x.MediaErrors = d.one("wmi_host_disk_media_errors_total", s...)
		}
		x.LatencyMs = ratio(sum(d.rate("node_disk_read_time_seconds_total", l...), d.rate("node_disk_write_time_seconds_total", l...)),
			sum(d.rate("node_disk_reads_completed_total", l...), d.rate("node_disk_writes_completed_total", l...)), 1000)
		x.Queue, x.BusyPercent = d.rate("node_disk_io_time_weighted_seconds_total", l...), scaled(d.rate("node_disk_io_time_seconds_total", l...), 100)
		x.ReadBps, x.WriteBps = d.rate("node_disk_read_bytes_total", l...), d.rate("node_disk_written_bytes_total", l...)
		h.Disks = append(h.Disks, x)
	}
	slices.SortStableFunc(h.Disks, func(a, b HostDisk) int { return cmp.Compare(a.Device, b.Device) })
}

func (h *HostHealth) storage(d hostData) {
	for _, s := range d["wmi_host_array_healthy"] {
		name, kind := s.label("array"), s.label("kind")
		l := []string{"array", name, "kind", kind}
		a := HostArray{Name: name, Kind: kind, Healthy: s.last.V != 0, Devices: d.one("wmi_host_array_devices", l...), Missing: d.one("wmi_host_array_devices_missing", l...),
			Errors: d.one("wmi_host_array_errors_total", l...), SyncPercent: d.one("wmi_host_array_sync_percent", l...),
			SizeBytes: d.one("wmi_host_pool_size_bytes", "pool", name, "kind", kind), UsedBytes: d.one("wmi_host_pool_used_bytes", "pool", name, "kind", kind), Disks: []HostArrayDisk{}}
		if x := d.series("wmi_host_array_state", l...); x != nil {
			a.State = x.label("state")
		}
		for _, x := range d["wmi_host_array_disk_healthy"] {
			if x.label("array") != name {
				continue
			}
			dl := []string{"array", name, "disk", x.label("disk")}
			disk := HostArrayDisk{Name: x.label("disk"), Role: x.label("role"), Healthy: x.last.V != 0, Temperature: d.one("wmi_host_array_disk_temperature_celsius", dl...)}
			if v := d.one("wmi_host_array_disk_errors_total", dl...); v != nil {
				disk.Errors = *v
			}
			a.Disks = append(a.Disks, disk)
		}
		h.Arrays = append(h.Arrays, a)
	}
	for _, s := range d["wmi_host_dataset_used_bytes"] {
		x := HostDataset{Name: s.label("dataset"), UsedBytes: s.last.V}
		if v := d.one("wmi_host_dataset_available_bytes", "dataset", x.Name); v != nil {
			x.AvailableBytes = *v
		}
		h.Datasets = append(h.Datasets, x)
	}
	index := map[string]int{}
	at := func(s hostSeries) *HostFilesystem {
		mount := s.label("mountpoint")
		i, ok := index[mount]
		if !ok {
			i = len(h.Filesystems)
			index[mount] = i
			h.Filesystems = append(h.Filesystems, HostFilesystem{Mount: mount, Type: s.label("fstype")})
		}
		return &h.Filesystems[i]
	}
	for _, s := range d["node_filesystem_size_bytes"] {
		f, mount := at(s), s.label("mountpoint")
		f.SizeBytes, f.AvailableBytes = d.one("node_filesystem_size_bytes", "mountpoint", mount), d.one("node_filesystem_avail_bytes", "mountpoint", mount)
		f.Inodes, f.InodesFree = d.one("node_filesystem_files", "mountpoint", mount), d.one("node_filesystem_files_free", "mountpoint", mount)
	}
	for _, s := range d["wmi_host_mount_read_only"] {
		if s.last.V != 0 {
			at(s).ReadOnly = true
		}
	}
	for _, s := range d["wmi_host_mount_missing"] {
		if s.last.V != 0 {
			at(s).Missing = true
		}
	}
	slices.SortStableFunc(h.Filesystems, func(a, b HostFilesystem) int { return cmp.Compare(a.Mount, b.Mount) })
}

// ---- starter alert rules ----

// HostStarter is a ready-made alert rule for host metrics.
type HostStarter struct {
	Key         string `json:"key"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Severity    string `json:"severity"`
	Expression  string `json:"expression"`
	// RuleUID is the rule made from it, "" when there is none.
	RuleUID string `json:"ruleUid"`

	op        string
	threshold float64
	wait      Duration
	// group is the rule group it goes into, Host Health when empty.
	group string
}

// starterLabel marks the rules made from a starter.
const starterLabel = "host_starter"

var hostStarterRules = []HostStarter{
	{Key: "disk-failing", Title: "Disk Failing", Description: "A disk reports that it may stop working soon.", Severity: "critical", Expression: `wmi_host_disk_healthy`, op: "lt", threshold: 1},
	{Key: "disk-worn", Title: "Disk Worn Out", Description: "An SSD has used 90% of its rated life.", Severity: "warning", Expression: `wmi_host_disk_wear_percent`, op: "ge", threshold: 90},
	{Key: "array-degraded", Title: "Array Degraded", Description: "A RAID array, pool or the Unraid array is not healthy.", Severity: "critical", Expression: `wmi_host_array_healthy`, op: "lt", threshold: 1, wait: 120},
	{Key: "filesystem-read-only", Title: "Filesystem Read-Only", Description: "A filesystem became read-only, usually after disk errors.", Severity: "critical", Expression: `wmi_host_mount_read_only`, op: "gt", threshold: 0, wait: 120},
	{Key: "thermal-throttling", Title: "Thermal Throttling", Description: "The CPU slowed down because of heat in the last ten minutes.", Severity: "warning", Expression: `increase(wmi_host_cpu_thermal_throttles_total[10m])`, op: "gt", threshold: 0, wait: 300},
	{Key: "out-of-memory", Title: "Out of Memory", Description: "The kernel stopped a process because memory ran out.", Severity: "warning", Expression: `increase(wmi_host_oom_kills_total[10m])`, op: "gt", threshold: 0},
	{Key: "time-drift", Title: "Clock Not Synchronized", Description: "The server's clock has not been synchronized for 15 minutes.", Severity: "warning", Expression: `wmi_host_time_synchronized`, op: "lt", threshold: 1, wait: 900},
	{Key: "service-failed", Title: "Service Failed", Description: "A systemd service has been failed for five minutes.", Severity: "warning", Expression: `wmi_host_unit_failed`, op: "gt", threshold: 0, wait: 300},
	{Key: "restart-needed", Title: "Restart Needed", Description: "The server has needed a restart for a day.", Severity: "info", Expression: `wmi_host_reboot_required`, op: "gt", threshold: 0, wait: 86400},
	{Key: "cpu-high", Title: "CPU Busy", Description: "A server has used 90% of its CPU for 15 minutes.", Severity: "warning", Expression: `wmi_host_cpu_percent`, op: "ge", threshold: 90, wait: 900},
	{Key: "memory-high", Title: "Memory Almost Full", Description: "A server has used 90% of its memory for ten minutes.", Severity: "warning", Expression: `wmi_host_memory_used_percent`, op: "ge", threshold: 90, wait: 600},
	{Key: "disk-full", Title: "Disk Space Almost Full", Description: "A server has used 90% of its disk space.", Severity: "critical", Expression: `wmi_host_disk_used_percent`, op: "ge", threshold: 90, wait: 600},
	{Key: "certificate-expiring", Title: "Certificate File Expiring", Description: "A certificate file expires within 14 days.", Severity: "warning", Expression: `(wmi_host_certificate_expiry_timestamp_seconds - time()) / 86400`, op: "lt", threshold: 14},
	{Key: "container-restarting", Title: "Container Keeps Restarting", Description: "Docker restarted a container more than three times in 15 minutes.", Severity: "critical", Expression: `increase(wmi_container_restarts_total[15m])`, op: "gt", threshold: 3, group: "Containers"},
	{Key: "container-memory", Title: "Container Near Its Memory Limit", Description: "A container has used 90% of its memory limit for ten minutes.", Severity: "warning", Expression: `100 * container_memory_working_set_bytes / (container_spec_memory_limit_bytes > 0)`, op: "ge", threshold: 90, wait: 600, group: "Containers"},
	{Key: "backup-failed", Title: "Backup Failed", Description: "The last run of a backup policy did not succeed.", Severity: "critical", Expression: `wmi_backup_last_run_succeeded`, op: "lt", threshold: 1, group: "Backup Policies"},
	{Key: "backup-late", Title: "Backup Late", Description: "A backup policy has not succeeded for two days.", Severity: "critical", Expression: `(time() - wmi_backup_last_success_timestamp_seconds) / 3600`, op: "ge", threshold: 48, group: "Backup Policies"},
}

// starters returns the starter rules with the rules made from them.
func (m *Module) starters(ctx context.Context) ([]HostStarter, error) {
	rows, err := m.DB.Query(ctx, `SELECT labels->>'`+starterLabel+`', uid FROM obs_rules WHERE labels ? '`+starterLabel+`'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	made := map[string]string{}
	for rows.Next() {
		var key, uid string
		if err := rows.Scan(&key, &uid); err != nil {
			return nil, err
		}
		made[key] = uid
	}
	out := slices.Clone(hostStarterRules)
	for i := range out {
		out[i].RuleUID = made[out[i].Key]
	}
	return out, rows.Err()
}

func (m *Module) hostStarters(w http.ResponseWriter, r *http.Request) {
	list, err := m.starters(r.Context())
	if err != nil {
		platform.Error(w, 500, "The alert rules could not be read")
		return
	}
	platform.JSON(w, 200, list)
}

// HostStartersInput chooses starter rules to add.
type HostStartersInput struct {
	Keys []string `json:"keys"`
}

// addHostStarters creates the chosen starter rules that do not exist yet.
// They are ordinary rules after that: anyone who may write rules can change
// or delete them. Each covers what its creator may read.
func (m *Module) addHostStarters(w http.ResponseWriter, r *http.Request) {
	if !canWriteRules(w, r) {
		return
	}
	var in HostStartersInput
	if !platform.Decode(w, r, &in) {
		return
	}
	list, err := m.starters(r.Context())
	if err != nil {
		platform.Error(w, 500, "The alert rules could not be read")
		return
	}
	for _, k := range in.Keys {
		i := slices.IndexFunc(list, func(s HostStarter) bool { return s.Key == k })
		if i < 0 {
			platform.Error(w, 400, "Unknown starter rule")
			return
		}
		s := &list[i]
		if s.RuleUID != "" {
			continue
		}
		q, _ := json.Marshal(map[string]any{"expr": s.Expression, "instant": true})
		rule, err := thresholdInput(ThresholdRule{Title: s.Title, Query: q, Op: s.op, Threshold: s.threshold, For: s.wait, Group: cmp.Or(s.group, "Host Health"),
			Labels: map[string]string{"severity": s.Severity, starterLabel: s.Key}, Annotations: map[string]string{"summary": s.Description}})
		if err == nil {
			// Servers without the collector have no data, which is not an alert.
			rule.NoDataState, rule.ExecErrState = "OK", "KeepLast"
			var made *Rule
			if made, err = m.saveRule(r, "", rule, saveOpts{}); err == nil {
				s.RuleUID = made.UID
			}
		}
		if err != nil {
			writeRuleErr(w, err)
			return
		}
	}
	platform.JSON(w, 200, list)
}
