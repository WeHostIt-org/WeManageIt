package observability

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/query"
)

// readers may read server A but not change it.
var readers = platform.Reach(onlyA)

func decode[T any](t *testing.T, h http.Handler, method, path string, body any, u platform.User, reach platform.Reach, want int) T {
	t.Helper()
	w := call(t, h, method, path, body, u, reach)
	if w.Code != want {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	var out T
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func TestHostCollectorSettings(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	h, _ := mux(m)
	ctx := context.Background()
	pushed := []string{}
	m.PushAgentConfig = func(_ context.Context, id string) error { pushed = append(pushed, id); return nil }
	names := func() []string {
		out := []string{}
		for _, c := range m.AgentConfigFor(ctx, envA).Host {
			out = append(out, c.Name)
		}
		return out
	}
	// Without settings the default collectors run, and the sensitive ones
	// do not.
	if got := names(); !slices.Contains(got, "smart") || slices.Contains(got, "processes") || slices.Contains(got, "certificates") {
		t.Fatalf("%v", got)
	}
	list := decode[HostCollectorList](t, h, "GET", "/api/observe/host-collectors", nil, viewerUser, readers, 200)
	if len(list.Servers) != 1 || list.Servers[0].EnvironmentID != envA || !list.Servers[0].Default || len(list.Collectors) != len(agentprotocol.HostCollectors) {
		t.Fatalf("%+v", list)
	}
	in := HostCollectSettings{CPUPercent: 10, CertificatePaths: []string{"/etc/letsencrypt/live"},
		Collectors: []HostCollectorChoice{{"processes", true, 120}, {"smart", false, 0}, {"certificates", true, 0}}}
	path := "/api/observe/host-collectors/" + envA
	put := func(change func(*HostCollectSettings), u platform.User, want int) {
		t.Helper()
		c := in
		c.Collectors, c.CertificatePaths = slices.Clone(in.Collectors), slices.Clone(in.CertificatePaths)
		change(&c)
		decode[HostCollectSettings](t, h, "PUT", path, c, u, nil, want)
	}
	decode[any](t, h, "PUT", path, in, viewerUser, func(kind, id string) bool { return false }, 403)
	put(func(c *HostCollectSettings) { c.CPUPercent = 90 }, adminUser, 400)
	put(func(c *HostCollectSettings) { c.Collectors[0].Name = "shell" }, adminUser, 400)
	put(func(c *HostCollectSettings) { c.Collectors[0].IntervalS = 5 }, adminUser, 400)
	for _, p := range []string{"etc", "/etc/../root", "/etc/shadow", "/etc", "/root/.ssh", "/etc/ssl/private", "/"} {
		put(func(c *HostCollectSettings) { c.CertificatePaths = []string{p} }, adminUser, 400)
	}
	if len(pushed) != 0 {
		t.Fatal("a refused change was sent to the agent")
	}
	// A server's writer may choose collectors, but not where to look.
	writer := operatorUser
	put(func(*HostCollectSettings) {}, writer, 403)
	put(func(*HostCollectSettings) {}, adminUser, 200)
	put(func(*HostCollectSettings) {}, adminUser, 409)
	put(func(c *HostCollectSettings) { c.Version = 1; c.Collectors[0].IntervalS = 300 }, writer, 200)
	if !slices.Equal(pushed, []string{envA, envA}) {
		t.Fatalf("pushed %v", pushed)
	}
	cfg := m.AgentConfigFor(ctx, envA)
	if got := names(); slices.Contains(got, "smart") || !slices.Contains(got, "processes") || !slices.Contains(got, "storage") ||
		cfg.HostCPUPercent != 10 || !slices.Equal(cfg.CertPaths, in.CertificatePaths) {
		t.Fatalf("%+v", cfg)
	}
	if i := slices.IndexFunc(cfg.Host, func(c agentprotocol.HostCollect) bool { return c.Name == "processes" }); cfg.Host[i].Interval != 300 {
		t.Fatalf("%+v", cfg.Host)
	}
	// Collection off for the instance turns the collectors off too.
	m.mu.Lock()
	m.settings.Enabled = false
	m.mu.Unlock()
	if cfg := m.AgentConfigFor(ctx, envA); len(cfg.Host) != 0 {
		t.Fatalf("%+v", cfg.Host)
	}
}

// hostSamples writes agent metrics of a server, one sample per value, a
// minute apart and ending now.
func hostSamples(t *testing.T, m *Module, env, name string, labels map[string]string, values ...float64) {
	t.Helper()
	ls := map[string]string{"__name__": name}
	for k, v := range labels {
		ls[k] = v
	}
	s := model.Series{Labels: model.FromMap(ls)}
	now := time.Now()
	for i, v := range values {
		s.Samples = append(s.Samples, model.Sample{T: now.Add(-time.Duration(len(values)-1-i) * time.Minute).UnixMilli(), V: v})
	}
	if err := m.write(context.Background(), ingest.Sender{Environment: env, Source: "agent", Agent: env}, ingest.Batch{Series: []model.Series{s}}); err != nil {
		t.Fatal(err)
	}
}

func TestHostHealth(t *testing.T) {
	m, db := testModule(t)
	// The wmi_host_ family answers for monitoring's own names only: this
	// database has no monitoring tables, so asking it would fail.
	if f := m.Engine.Families; len(f) == 0 {
		m.Engine.Families = query.Families(db)
	}
	seed(t, m, db)
	h, _ := mux(m)
	l := func(kv ...string) map[string]string {
		out := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			out[kv[i]] = kv[i+1]
		}
		return out
	}
	w := func(name string, labels map[string]string, values ...float64) {
		t.Helper()
		hostSamples(t, m, envA, name, labels, values...)
	}
	w("wmi_host_collector_state", l("collector", "smart", "state", "ok"), 1)
	w("wmi_host_disk_info", l("device", "nvme0", "model", "Example NVMe"), 1)
	w("wmi_host_disk_healthy", l("device", "nvme0"), 0)
	w("wmi_host_disk_wear_percent", l("device", "nvme0"), 95)
	w("node_disk_reads_completed_total", l("device", "nvme0n1"), 100, 160)
	w("node_disk_read_time_seconds_total", l("device", "nvme0n1"), 1, 1.6)
	w("node_disk_io_time_seconds_total", l("device", "nvme0n1"), 0, 30)
	w("node_disk_reads_completed_total", l("device", "dm-0"), 1, 1)
	w("wmi_host_array_healthy", l("array", "md0", "kind", "mdraid"), 0)
	w("wmi_host_array_state", l("array", "md0", "kind", "mdraid", "state", "degraded"), 1)
	w("wmi_host_array_devices_missing", l("array", "md0", "kind", "mdraid"), 1)
	w("wmi_host_mount_read_only", l("mountpoint", "/data", "fstype", "ext4"), 1)
	w("wmi_host_mount_missing", l("mountpoint", "/backup", "fstype", "ext4"), 1)
	w("node_filesystem_size_bytes", l("mountpoint", "/data", "fstype", "ext4"), 1000)
	w("node_filesystem_files", l("mountpoint", "/data", "fstype", "ext4"), 100)
	w("node_filesystem_files_free", l("mountpoint", "/data", "fstype", "ext4"), 2)
	w("node_cpu_seconds_total", l("cpu", "0", "mode", "idle"), 0, 45)
	w("node_cpu_seconds_total", l("cpu", "0", "mode", "steal"), 0, 6)
	w("wmi_host_cpu_thermal_throttles_total", nil, 5, 9)
	w("wmi_host_oom_kills_total", nil, 1, 1)
	w("wmi_host_temperature_celsius", l("chip", "cpu", "sensor", "Package"), 101)
	w("wmi_host_temperature_limit_celsius", l("chip", "cpu", "sensor", "Package"), 100)
	w("wmi_host_conntrack_entries", nil, 90)
	w("wmi_host_conntrack_limit", nil, 100)
	w("wmi_host_network_up", l("device", "eth0"), 1)
	w("wmi_host_unit_failed", l("unit", "db.service"), 1)
	// A unit that recovered three minutes ago is no longer failed.
	w("wmi_host_unit_failed", l("unit", "old.service"), 1, 1)
	old := model.Series{Labels: model.FromMap(map[string]string{"__name__": "wmi_host_unit_failed", "unit": "gone.service"}),
		Samples: []model.Sample{{T: time.Now().Add(-4 * time.Minute).UnixMilli(), V: 1}}}
	if err := m.write(context.Background(), ingest.Sender{Environment: envA, Source: "agent"}, ingest.Batch{Series: []model.Series{old}}); err != nil {
		t.Fatal(err)
	}
	w("wmi_host_time_synchronized", nil, 0)
	w("wmi_host_security_updates_pending", nil, 3)
	w("wmi_host_reboot_required", nil, 1)
	w("wmi_host_certificate_expiry_timestamp_seconds", l("path", "/etc/example/a.pem", "name", "www.example.com"), float64(time.Now().Add(50*time.Hour).Unix()))
	w("wmi_host_process_memory_bytes", l("process", "web", "container", "shop"), 1000)
	w("node_uname_info", l("release", "6.8.0-40-generic"), 1)
	w("node_os_info", l("name", "Ubuntu", "version_id", "24.04"), 1)
	hostSamples(t, m, envB, "node_uname_info", l("release", "6.8.0-101-generic"), 1)
	hostSamples(t, m, envB, "node_os_info", l("name", "Ubuntu", "version_id", "24.04"), 1)
	if err := m.Store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}

	got := decode[HostHealth](t, h, "GET", "/api/observe/host-health/"+envA, nil, adminUser, nil, 200)
	titles := []string{}
	for _, p := range got.Problems {
		titles = append(titles, p.Title)
	}
	all := strings.Join(titles, "|")
	for _, want := range []string{"Disk nvme0 is failing", "Disk nvme0 is worn out", "Array md0 is degraded", "/data is read-only", "/backup is not mounted", "/data is nearly out of inodes",
		"cpu Package is too hot", "The CPU slows down because of heat", "The connection tracking table is nearly full", "2 services failed", "The clock is not synchronized",
		"The certificate for www.example.com expires in 2 days", "3 security updates are pending", "The server needs a restart"} {
		if !strings.Contains(all, want) {
			t.Errorf("%q is missing from %s", want, all)
		}
	}
	if strings.Contains(all, "memory ran out") || got.Problems[0].Level != "critical" || got.Problems[len(got.Problems)-1].Level != "info" {
		t.Fatalf("%+v", got.Problems)
	}
	if len(got.Disks) != 1 || got.Disks[0].Device != "nvme0n1" || got.Disks[0].Model != "Example NVMe" || *got.Disks[0].Healthy || *got.Disks[0].LatencyMs < 9.9 || *got.Disks[0].LatencyMs > 10.1 || *got.Disks[0].BusyPercent != 50 {
		t.Fatalf("%+v", got.Disks)
	}
	if len(got.Arrays) != 1 || got.Arrays[0].State != "degraded" || *got.Arrays[0].Missing != 1 {
		t.Fatalf("%+v", got.Arrays)
	}
	if len(got.Filesystems) != 2 || !got.Filesystems[0].Missing || !got.Filesystems[1].ReadOnly {
		t.Fatalf("%+v", got.Filesystems)
	}
	if len(got.CPU.Cores) != 1 || *got.CPU.Cores[0].Percent != 25 || *got.CPU.Cores[0].Steal != 10 {
		t.Fatalf("%+v", got.CPU)
	}
	if !slices.Equal(got.FailedUnits, []string{"db.service", "old.service"}) || len(got.Processes) != 1 || got.Processes[0].Container != "shop" {
		t.Fatalf("%v %+v", got.FailedUnits, got.Processes)
	}
	if !got.Kernel.Behind || got.Kernel.Newest != "6.8.0-101-generic" {
		t.Fatalf("%+v", got.Kernel)
	}
	if i := slices.IndexFunc(got.Collectors, func(c HostCollectorState) bool { return c.Name == "smart" }); got.Collectors[i].State != "ok" {
		t.Fatalf("%+v", got.Collectors)
	}

	// The list and one server keep to what the caller may read, and the
	// kernel of a server out of reach is not told.
	fleet := decode[[]HostSummary](t, h, "GET", "/api/observe/host-health", nil, adminUser, nil, 200)
	if len(fleet) != 2 || fleet[1].Critical != 4 || !fleet[1].Kernel.Behind || fleet[0].Kernel.Behind {
		t.Fatalf("%+v", fleet)
	}
	fleet = decode[[]HostSummary](t, h, "GET", "/api/observe/host-health", nil, viewerUser, readers, 200)
	if len(fleet) != 1 || fleet[0].EnvironmentID != envA || fleet[0].Kernel.Behind || strings.Contains(fleet[0].Kernel.Newest, "101") {
		t.Fatalf("%+v", fleet)
	}
	decode[any](t, h, "GET", "/api/observe/host-health/"+envB, nil, viewerUser, readers, 404)
	empty := decode[HostHealth](t, h, "GET", "/api/observe/host-health/"+envB, nil, adminUser, nil, 200)
	if len(empty.Problems) != 0 || empty.Disks == nil {
		t.Fatalf("%+v", empty)
	}
}

func TestNewerKernel(t *testing.T) {
	for _, c := range [][2]string{{"6.8.0-101-generic", "6.8.0-40-generic"}, {"6.10.1", "6.9.12"}, {"5.14.0-427.el9.x86_64", "5.14.0-362.8.1.el9_3.x86_64"}} {
		if !newerKernel(c[0], c[1]) || newerKernel(c[1], c[0]) || newerKernel(c[0], c[0]) {
			t.Errorf("%v", c)
		}
	}
}

func TestHostStarterRules(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	var log alertLog
	log.hook(m)
	h, _ := mux(m)
	const path = "/api/observe/rules/host-starters"
	list := decode[[]HostStarter](t, h, "GET", path, nil, viewerUser, nil, 200)
	keys := []string{}
	for _, s := range list {
		if s.RuleUID != "" {
			t.Fatalf("%+v", s)
		}
		keys = append(keys, s.Key)
	}
	decode[any](t, h, "POST", path, HostStartersInput{Keys: keys}, viewerUser, nil, 403)
	decode[any](t, h, "POST", path, HostStartersInput{Keys: []string{"nothing"}}, operatorUser, nil, 400)
	made := decode[[]HostStarter](t, h, "POST", path, HostStartersInput{Keys: keys}, operatorUser, nil, 200)
	again := decode[[]HostStarter](t, h, "POST", path, HostStartersInput{Keys: keys}, operatorUser, nil, 200)
	for i, s := range made {
		if s.RuleUID == "" || again[i].RuleUID != s.RuleUID {
			t.Fatalf("%+v %+v", s, again[i])
		}
	}
	// A failing disk raises, a healthy one and a server without the
	// collector do not.
	now := time.Now()
	hostSamples(t, m, envA, "wmi_host_disk_healthy", map[string]string{"device": "sda"}, 0)
	hostSamples(t, m, envA, "wmi_host_disk_healthy", map[string]string{"device": "sdb"}, 1)
	hostSamples(t, m, envA, "wmi_host_certificate_expiry_timestamp_seconds", map[string]string{"path": "/a.pem", "name": "www.example.com"}, float64(now.Add(5*24*time.Hour).Unix()))
	if err := m.Store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	rule, err := m.loadRule(context.Background(), made[0].RuleUID)
	if err != nil || rule.Group.Name != "Host Health" {
		t.Fatalf("%+v %v", rule, err)
	}
	if err := m.evalGroup(context.Background(), rule.Group.ID, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	titles := []string{}
	for _, e := range log.raised {
		if e.EnvironmentID != envA {
			t.Fatalf("%+v", e)
		}
		titles = append(titles, e.Details["label.alertname"]+" "+e.Details["label.device"])
	}
	slices.Sort(titles)
	if strings.Join(titles, "|") != "Certificate File Expiring |Disk Failing sda" {
		t.Fatalf("raised %v", titles)
	}
}

// The rules for containers and backup policies raise for the one that has
// the problem and stay quiet about the others.
func TestStarterRulesForContainersAndBackups(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	var log alertLog
	log.hook(m)
	h, _ := mux(m)
	keys := []string{"container-restarting", "container-memory", "backup-failed", "backup-late"}
	made := decode[[]HostStarter](t, h, "POST", "/api/observe/rules/host-starters", HostStartersInput{Keys: keys}, adminUser, nil, 200)
	now := time.Now()
	hostSamples(t, m, envA, "wmi_container_restarts_total", map[string]string{"name": "game-1"}, 0, 2, 4, 6, 8)
	hostSamples(t, m, envA, "wmi_container_restarts_total", map[string]string{"name": "web-1"}, 3, 3, 3, 3, 3)
	hostSamples(t, m, envA, "wmi_backup_last_run_succeeded", map[string]string{"policy": "files"}, 0)
	hostSamples(t, m, envA, "wmi_backup_last_run_succeeded", map[string]string{"policy": "mail"}, 1)
	hostSamples(t, m, envA, "wmi_backup_last_success_timestamp_seconds", map[string]string{"policy": "files"}, float64(now.Add(-72*time.Hour).Unix()))
	hostSamples(t, m, envA, "wmi_backup_last_success_timestamp_seconds", map[string]string{"policy": "mail"}, float64(now.Add(-time.Hour).Unix()))
	if err := m.Store.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	groups := map[string]string{}
	for _, s := range made {
		if !slices.Contains(keys, s.Key) {
			continue
		}
		rule, err := m.loadRule(context.Background(), s.RuleUID)
		if err != nil {
			t.Fatal(err)
		}
		groups[rule.Group.Name] = rule.Group.ID
	}
	if len(groups) != 2 || groups["Containers"] == "" || groups["Backup Policies"] == "" {
		t.Fatalf("groups %v", groups)
	}
	for _, id := range groups {
		if err := m.evalGroup(context.Background(), id, now.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	got := []string{}
	for _, e := range log.raised {
		got = append(got, e.Details["label.alertname"]+" "+e.Details["label.name"]+e.Details["label.policy"])
	}
	slices.Sort(got)
	if strings.Join(got, "|") != "Backup Failed files|Backup Late files|Container Keeps Restarting game-1" {
		t.Fatalf("raised %v", got)
	}
}
