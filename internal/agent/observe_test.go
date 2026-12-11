package agent

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

func TestLogSeverityClassifier(t *testing.T) {
	cases := []struct {
		body, stream string
		priority     int
		want         string
		keep         bool // in errors mode
	}{
		{"GET /index.html 200", "stdout", -1, "", false},
		{`level=error msg="connection refused"`, "stdout", -1, "error", true},
		{`time=2024 level=warn msg=slow`, "stdout", -1, "warn", true},
		{`level=info msg="no error here"`, "stderr", -1, "info", false},
		{`{"level":"error","msg":"boom"}`, "stdout", -1, "error", true},
		{`{"ts":1,"level":"WARN","msg":"x"}`, "stdout", -1, "warn", true},
		{`{"level":"info","msg":"failed is a word"}`, "stderr", -1, "info", false},
		{"2024-01-01 12:00:00 ERROR something broke", "stdout", -1, "error", true},
		{"WARN deprecated flag", "stdout", -1, "warn", true},
		{"INFO started", "stdout", -1, "info", false},
		{`2024/01/01 12:00:00 [error] 12#12: *1 open() failed`, "stderr", -1, "error", true},
		{"java.lang.NullPointerException: null", "stdout", -1, "error", true},
		{"Traceback (most recent call last):", "stderr", -1, "error", true},
		{"panic: runtime error: index out of range", "stderr", -1, "fatal", true},
		{"FATAL:  password authentication failed", "stdout", -1, "fatal", true},
		{"E1023 10:00:00.000000 1 controller.go:1] sync failed", "stderr", -1, "error", true},
		{"connection failed, retrying", "stderr", -1, "error", true},
		{"connection failed, retrying", "stdout", -1, "", false},
		{"warning: low disk", "stderr", -1, "warn", true},
		{"0 errors found", "stdout", -1, "", false},
		{"plain message", "", 3, "error", true},
		{"plain message", "", 4, "warn", true},
		{"plain message", "", 6, "info", false},
		{"ERROR from a unit logging at info", "", 6, "error", true},
		{"plain message", "", 2, "error", true},
		{"plain message", "", 0, "fatal", true},
	}
	for _, c := range cases {
		got := logSeverity(c.body, c.stream, c.priority)
		if got != c.want || keepSeverity("errors", got) != c.keep {
			t.Errorf("%q (%s, %d): got %q keep %v, want %q keep %v", c.body, c.stream, c.priority, got, keepSeverity("errors", got), c.want, c.keep)
		}
	}
	if !keepSeverity("all", "") || keepSeverity("off", "fatal") {
		t.Fatal("modes")
	}
}

func TestRedactSecrets(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Authorization: Bearer abc.def.ghi", "Authorization: [REDACTED]"},
		{"curl -H 'authorization: Basic dXNlcjpwYXNz'", "curl -H 'authorization: [REDACTED]'"},
		{"sending bearer eyJhbGciOi.payload.sig to api", "sending bearer [REDACTED] to api"},
		{"login password=hunter2 user=bob", "login password=[REDACTED] user=bob"},
		{"db passwd: s3cret ok", "db passwd: [REDACTED] ok"},
		{`{"user":"bob","password":"hunter2"}`, `{"user":"bob","password":"[REDACTED]"}`},
		{"client_secret=abc123&grant=x", "client_secret=[REDACTED]&grant=x"},
		{"GITHUB_TOKEN=ghp_xxxxxxxx", "GITHUB_TOKEN=[REDACTED]"},
		{"key AKIAIOSFODNN7EXAMPLE used", "key [REDACTED] used"},
		{"aws_secret_access_key=wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "aws_secret_access_key=[REDACTED]"},
		{"connect postgres://app:pa55word@db:5432/app", "connect postgres://app:[REDACTED]@db:5432/app"},
		{"-----BEGIN RSA PRIVATE KEY-----\nMIIEow\nabc\n-----END RSA PRIVATE KEY----- done", "-----BEGIN RSA PRIVATE KEY-----[REDACTED]-----END RSA PRIVATE KEY----- done"},
		{"-----BEGIN PRIVATE KEY-----\ntruncated", "-----BEGIN PRIVATE KEY-----[REDACTED]-----END PRIVATE KEY-----"},
		{"nothing secret here: 42 items", "nothing secret here: 42 items"},
		{"https://example.com/path?q=1", "https://example.com/path?q=1"},
	}
	for _, c := range cases {
		if got := redactSecrets(c.in); got != c.want {
			t.Errorf("redact(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

// metricMap indexes metrics by name and their labels.
func metricMap(ms []metric) map[string]float64 {
	out := map[string]float64{}
	for _, m := range ms {
		out[seriesKey(m.labels)] = m.value
	}
	return out
}

func value(t *testing.T, got map[string]float64, name string, kv ...string) float64 {
	t.Helper()
	labels := map[string]string{"__name__": name}
	for i := 0; i+1 < len(kv); i += 2 {
		labels[kv[i]] = kv[i+1]
	}
	v, ok := got[seriesKey(labels)]
	if !ok {
		t.Fatalf("missing %s%v", name, kv)
	}
	return v
}

func TestHostMetricsFromFixture(t *testing.T) {
	old := fsSpace
	defer func() { fsSpace = old }()
	fsSpace = func(p string) (float64, float64, float64, float64, float64, error) {
		return 1000, 400, 300, 50, 20, nil
	}
	c := &Client{procRoot: filepath.Join("testdata", "observe-root"), goos: "linux"}
	got := metricMap(c.hostMetrics(context.Background(), time.Unix(1700000100, 0)))
	checks := []struct {
		name string
		kv   []string
		want float64
	}{
		{"node_cpu_seconds_total", []string{"cpu", "0", "mode", "user"}, 100},
		{"node_cpu_seconds_total", []string{"cpu", "1", "mode", "idle"}, 4500},
		{"node_cpu_seconds_total", []string{"cpu", "1", "mode", "softirq"}, 1},
		{"node_context_switches_total", nil, 987654321},
		{"node_boot_time_seconds", nil, 1700000000},
		{"node_procs_running", nil, 3},
		{"node_procs_blocked", nil, 1},
		{"node_load1", nil, 0.52},
		{"node_load15", nil, 0.40},
		{"node_memory_MemTotal_bytes", nil, 8000000 * 1024},
		{"node_memory_MemAvailable_bytes", nil, 5000000 * 1024},
		{"node_memory_SwapFree_bytes", nil, 1500000 * 1024},
		{"node_memory_Active_anon_bytes", nil, 100000 * 1024},
		{"node_memory_HugePages_Total", nil, 0},
		{"node_disk_read_bytes_total", []string{"device", "sda"}, 20000 * 512},
		{"node_disk_written_bytes_total", []string{"device", "sda"}, 40000 * 512},
		{"node_disk_io_time_seconds_total", []string{"device", "sda"}, 3},
		{"node_disk_reads_completed_total", []string{"device", "nvme0n1"}, 10},
		{"node_network_receive_bytes_total", []string{"device", "eth0"}, 123456},
		{"node_network_transmit_drop_total", []string{"device", "eth0"}, 4},
		{"node_network_receive_errs_total", []string{"device", "eth0"}, 1},
		{"node_filesystem_size_bytes", []string{"mountpoint", "/", "fstype", "ext4", "device", "/dev/sda1"}, 1000},
		{"node_filesystem_avail_bytes", []string{"mountpoint", "/mnt/my disk", "fstype", "xfs", "device", "/dev/sdb1"}, 300},
		{"node_filesystem_free_bytes", []string{"mountpoint", "/", "fstype", "ext4", "device", "/dev/sda1"}, 400},
		{"node_time_seconds", nil, 1700000100},
	}
	for _, ch := range checks {
		if v := value(t, got, ch.name, ch.kv...); v != ch.want {
			t.Errorf("%s%v = %v, want %v", ch.name, ch.kv, v, ch.want)
		}
	}
	for key := range got {
		for _, skipped := range []string{"\x00loop0\x00", "\x00ram0\x00", "\x00sda1\x00", "\x00nvme0n1p1\x00", "\x00lo\x00", "/var/lib/docker", "\x00/proc\x00"} {
			if strings.Contains(key, skipped) {
				t.Errorf("unexpected series %q", key)
			}
		}
	}
	value(t, got, "node_uname_info", "sysname", "Linux", "release", "6.8.0-45-generic", "version", "", "machine", unameMachine(runtime.GOARCH), "nodename", "web-01", "domainname", "")
	value(t, got, "node_os_info", "id", "ubuntu", "id_like", "", "name", "Ubuntu", "pretty_name", "Ubuntu 24.04.1 LTS", "version", "", "version_id", "24.04", "version_codename", "")
}

func TestContainerStatsAndLogStream(t *testing.T) {
	lc := listedContainer{ID: "abc", Names: []string{"/shop-web-1"}, Image: "nginx:1.27", Labels: map[string]string{composeProject: "shop", composeService: "web", "secret.label": "x"}}
	var s containerStats
	s.CPU.Usage.Total = 2.5e9
	s.Memory.Usage = 1000
	s.Memory.Stats = map[string]float64{"inactive_file": 300}
	got := metricMap(statsMetrics(lc, s))
	kv := []string{"name", "shop-web-1", "image", "nginx:1.27", "container_label_com_docker_compose_project", "shop", "container_label_com_docker_compose_service", "web"}
	if value(t, got, "container_cpu_usage_seconds_total", kv...) != 2.5 || value(t, got, "container_memory_working_set_bytes", kv...) != 700 {
		t.Fatal(got)
	}
	var stream bytes.Buffer
	frame := func(kind byte, text string) {
		h := make([]byte, 8)
		h[0] = kind
		binary.BigEndian.PutUint32(h[4:], uint32(len(text)))
		stream.Write(h)
		stream.WriteString(text)
	}
	frame(1, "2024-01-01T00:00:00.000000001Z hello\n2024-01-01T00:00:00.000000002Z par")
	frame(1, "tial\n")
	frame(2, "2024-01-01T00:00:00.000000003Z boom\n")
	var lines []string
	readMultiplexed(&stream, func(s, l string) { lines = append(lines, s+"|"+l) })
	want := []string{"stdout|2024-01-01T00:00:00.000000001Z hello", "stdout|2024-01-01T00:00:00.000000002Z partial", "stderr|2024-01-01T00:00:00.000000003Z boom"}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("%q", lines)
	}
}

// TestContainerOwnerLabel: a container's telemetry names its tenant only
// when Docker's record carries the tenant label and the tenant's name form
// together; a platform container that sets the label, or a tenant-like name
// without it, stays the platform's.
func TestContainerOwnerLabel(t *testing.T) {
	for name, tc := range map[string]struct {
		names  []string
		labels map[string]string
		want   string
	}{
		"tenant":            {[]string{"/t7-web"}, map[string]string{"io.wemanageit.tenant": "7"}, "7"},
		"label only":        {[]string{"/web"}, map[string]string{"io.wemanageit.tenant": "7"}, ""},
		"name only":         {[]string{"/t7-web"}, nil, ""},
		"other tenant name": {[]string{"/t8-web"}, map[string]string{"io.wemanageit.tenant": "7"}, ""},
		"platform label":    {[]string{"/t1-web"}, map[string]string{"io.wemanageit.tenant": "1"}, ""},
		"padded":            {[]string{"/t7-web"}, map[string]string{"io.wemanageit.tenant": "07"}, ""},
		"no name":           {nil, map[string]string{"io.wemanageit.tenant": "7"}, ""},
	} {
		lc := listedContainer{ID: "abc", Names: tc.names, Image: "nginx", Labels: tc.labels}
		if got := lc.owner(); got != tc.want {
			t.Errorf("%s: owner %q, want %q", name, got, tc.want)
		}
		labels := containerLabels(lc)
		has := slices.Contains(labels, agentprotocol.OwnerLabel)
		if has != (tc.want != "") {
			t.Errorf("%s: owner label present=%v in %v", name, has, labels)
		}
	}
}

func TestParseJournal(t *testing.T) {
	line := []byte(`{"__CURSOR":"s=abc;i=1","__REALTIME_TIMESTAMP":"1700000000123456","PRIORITY":"3","_SYSTEMD_UNIT":"nginx.service","SYSLOG_IDENTIFIER":"nginx","_PID":"42","MESSAGE":[104,105]}`)
	e, priority, cursor, ok := parseJournal(line)
	if !ok || priority != 3 || cursor != "s=abc;i=1" || e.Body != "hi" || e.T != 1700000000123456000 || e.Labels["unit"] != "nginx.service" || e.Attrs["pid"] != "42" {
		t.Fatalf("%+v %d %q", e, priority, cursor)
	}
	args := strings.Join(journalArgs("s=abc", []string{"nginx.service", "--evil"}, ""), " ")
	if args != "--output=json --follow --no-pager --quiet --after-cursor=s=abc --unit=nginx.service" {
		t.Fatal(args)
	}
	if !strings.Contains(strings.Join(journalArgs("", nil, "/host/var/log/journal"), " "), "--lines=0 --directory=/host/var/log/journal") {
		t.Fatal("no cursor starts now")
	}
}

func TestAllowedLogPath(t *testing.T) {
	allow := []string{"/var/log", "/srv/app/*.log", "/"}
	for p, want := range map[string]bool{
		"/var/log/syslog":                               true,
		"/srv/app/web.log":                              true,
		"/etc/shadow":                                   false,
		"/etc/gshadow":                                  false,
		"/etc/ssh/ssh_host_rsa_key":                     false,
		"/root/.ssh/id_rsa":                             false,
		"/home/bob/.ssh/known":                          false,
		"/etc/ssl/private/key.pem":                      false,
		"/var/lib/wmi-agent/id":                         false,
		"/proc/self/environ":                            false,
		"/root/notes.log":                               false,
		"/var/lib/docker/containers/abc/config.v2.json": false,
		"/var/lib/wemanageit-agent/identity.json":       false,
	} {
		if got := allowedLogPath(p, allow, []string{"/var/lib/wmi-agent"}); got != want {
			t.Errorf("%s: %v", p, got)
		}
	}
	if allowedLogPath("/etc/passwd", []string{"/var/log"}, nil) || allowedLogPath("/var/logs/x", []string{"/var/log"}, nil) {
		t.Fatal("outside the allowlist")
	}
}

func testObserver(t *testing.T) *observer {
	c := &Client{config: Config{StateFile: filepath.Join(t.TempDir(), "state", "identity.json")}}
	return c.observer()
}

func logBodies(o *observer) []string {
	o.buf.mu.Lock()
	defer o.buf.mu.Unlock()
	out := []string{}
	for _, l := range o.buf.logs {
		out = append(out, l.Body)
	}
	o.buf.logs, o.buf.logBytes = nil, 0
	return out
}

func TestFileTailingWithRotation(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "app.log")
	os.WriteFile(file, []byte("old ERROR before start\n"), 0600)
	o := testObserver(t)
	tail := o.newFileTailer(observeSource{Kind: "file", Paths: []string{filepath.Join(dir, "*.log")}, Mode: "errors"}, []string{dir}, true)
	defer tail.close()
	tail.scan(true)
	tail.poll()
	if got := logBodies(o); len(got) != 0 {
		t.Fatalf("history read on first scan: %q", got)
	}
	appendTo := func(p, s string) {
		f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0600)
		f.WriteString(s)
		f.Close()
	}
	appendTo(file, "INFO fine\nERROR one password=x\nWARN par")
	tail.poll()
	appendTo(file, "tial\n")
	tail.poll()
	if got := strings.Join(logBodies(o), "|"); got != "ERROR one password=[REDACTED]|WARN partial" {
		t.Fatalf("%q", got)
	}
	// copytruncate: the file is emptied in place.
	os.Truncate(file, 0)
	appendTo(file, "ERROR after truncate\n")
	tail.poll()
	if got := strings.Join(logBodies(o), "|"); got != "ERROR after truncate" {
		t.Fatalf("%q", got)
	}
	if runtime.GOOS != "windows" { // Windows cannot rename a file that is open.
		appendTo(file, "ERROR last of old\n")
		os.Rename(file, file+".1")
		appendTo(file, "ERROR first of new\n")
		tail.poll()
		if got := strings.Join(logBodies(o), "|"); got != "ERROR last of old|ERROR first of new" {
			t.Fatalf("rotation: %q", got)
		}
	}
	// A file created later is read from its start; a stored position is kept.
	other := filepath.Join(dir, "late.log")
	appendTo(other, "ERROR late\n")
	tail.scan(false)
	tail.poll()
	if got := strings.Join(logBodies(o), "|"); got != "ERROR late" {
		t.Fatalf("%q", got)
	}
	if pos := o.pos.Files[slashPath(other)]; pos.Offset != int64(len("ERROR late\n")) {
		t.Fatalf("position %+v", pos)
	}
	// Multiline entries join continuation lines.
	ml := o.newFileTailer(observeSource{Kind: "file", Paths: []string{filepath.Join(dir, "trace.txt")}, Mode: "all", Pattern: `^\d{4}-`}, []string{dir}, false)
	defer ml.close()
	appendTo(filepath.Join(dir, "trace.txt"), "2024-01-01 ERROR boom\n  at a()\n  at b()\n2024-01-01 INFO next\n")
	ml.scan(false)
	ml.poll()
	ml.poll()
	if got := strings.Join(logBodies(o), "|"); got != "2024-01-01 ERROR boom\n  at a()\n  at b()|2024-01-01 INFO next" {
		t.Fatalf("%q", got)
	}
	// Nothing outside the allowlist or in the agent's state is read.
	state := filepath.Dir(o.c.config.StateFile)
	os.MkdirAll(state, 0700)
	os.WriteFile(filepath.Join(state, "identity.log"), []byte("x\n"), 0600)
	denied := o.newFileTailer(observeSource{Kind: "file", Paths: []string{filepath.Join(state, "*.log"), filepath.Join(dir, "*.log")}, Mode: "all"}, []string{state, filepath.Join(dir, "nothing")}, false)
	denied.scan(false)
	if len(denied.files) != 0 {
		t.Fatalf("denied files opened: %v", denied.files)
	}
}

func TestScrapeTargetAllowlist(t *testing.T) {
	_, bridge, _ := net.ParseCIDR("172.17.0.0/16")
	nets := &scrapeNets{docker: func(context.Context) []*net.IPNet { return []*net.IPNet{bridge} }}
	allowed := nets.allowed(context.Background())
	for ip, want := range map[string]bool{"127.0.0.1": true, "::1": true, "172.17.0.5": true, "192.0.2.10": false, "169.254.169.254": false, "0.0.0.0": false, "8.8.8.8": false} {
		if scrapeAllowed(net.ParseIP(ip), allowed) != want {
			t.Errorf("%s: want %v", ip, want)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/metrics" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte("up 1\n"))
	}))
	defer srv.Close()
	client := scrapeClient(nets)
	target := strings.TrimPrefix(srv.URL, "http://")
	r := scrape(context.Background(), client, observeScrape{Job: "app"}, target, time.Now())
	if r.Error != "" || r.Text != "up 1\n" || r.Instance != target || r.Job != "app" {
		t.Fatalf("%+v", r)
	}
	r = scrape(context.Background(), client, observeScrape{Job: "app"}, "192.0.2.10:9100", time.Now())
	if !strings.Contains(r.Error, "not on this server") {
		t.Fatalf("remote target: %+v", r)
	}
	if _, err := scrapeURL(observeScrape{Scheme: "file"}, "x:1"); err == nil {
		t.Fatal("scheme")
	}
	if _, err := scrapeURL(observeScrape{}, "user@evil:1"); err == nil {
		t.Fatal("target with credentials")
	}
	// Core sends a full URL when relabelling gave a target its own scheme,
	// path or parameters.
	if u, err := scrapeURL(observeScrape{Scheme: "http", Path: "/metrics"}, "https://172.17.0.2:8443/stats?format=prom"); err != nil || u != "https://172.17.0.2:8443/stats?format=prom" {
		t.Fatalf("full URL: %q %v", u, err)
	}
	for _, bad := range []string{"ftp://h:1/x", "http://u:p@h:1/x", "http://h:1/x#f", "http://:1/x", "http://h:1"} {
		if _, err := scrapeURL(observeScrape{}, bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestTelemetryBufferBounds(t *testing.T) {
	var b telemetryBuffer
	now := time.Now()
	b.addMetrics(now.Add(-11*time.Minute), []metric{m1("node_load1", 1)})
	b.addMetrics(now, []metric{m1("node_load1", 2), m1("node_load5", 3)})
	b.prune(now)
	tel, restore := b.take(1 << 20)
	if len(tel.Metrics) != 2 {
		t.Fatalf("%+v", tel.Metrics)
	}
	for _, s := range tel.Metrics {
		if len(s.Samples) != 1 {
			t.Fatalf("old sample kept: %+v", s)
		}
	}
	restore()
	if b.samples != 2 || len(b.series) != 2 {
		t.Fatal("restore", b.samples)
	}
	big := strings.Repeat("x", 1<<20)
	for i := 0; i < 70; i++ {
		b.addLog(agentprotocol.LogEntry{Body: big})
	}
	if b.logBytes > logsKeep || b.dropped < 6 {
		t.Fatalf("log buffer %d dropped %v", b.logBytes, b.dropped)
	}
	tel, _ = b.take(4 << 20)
	if len(tel.Logs) != 3 {
		t.Fatalf("chunk took %d lines", len(tel.Logs))
	}
}

// TestObserveConfig: settings apply only from a task Core signed for this
// agent, and settings that turn everything off start nothing.
func TestObserveConfig(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	c := &Client{config: Config{StateFile: filepath.Join(t.TempDir(), "identity.json")}}
	c.identity = agentprotocol.Identity{ID: "agent-1", TaskKey: base64.StdEncoding.EncodeToString(pub)}
	defer c.stopObserving()
	body := []byte(`{"metricsIntervalSeconds":0,"logs":"off","redact":true}`)
	task := agentprotocol.Task{ID: "t1", Kind: agentprotocol.ObserveConfigTask, Body: body, Deadline: time.Now().Add(time.Minute)}
	if _, err := c.applyObserveTask(task); err == nil {
		t.Fatal("unsigned settings applied")
	}
	if c.observeDigest() != agentprotocol.NoObserveConfig {
		t.Fatal("digest before settings")
	}
	agentprotocol.SignTask("agent-2", &task, key)
	if _, err := c.applyObserveTask(task); err == nil {
		t.Fatal("settings for another agent applied")
	}
	agentprotocol.SignTask("agent-1", &task, key)
	digest, err := c.applyObserveTask(task)
	if err != nil || digest != agentprotocol.ObserveDigest(body) || c.observeDigest() != digest {
		t.Fatal(digest, err)
	}
	if c.obs.cancel != nil || c.obs.started {
		t.Fatal("collection started with everything off")
	}
	cfg, err := parseObserveConfig([]byte(`{"metricsIntervalSeconds":1,"logs":"errors"}`))
	if err != nil || cfg.MetricsIntervalS != 5 || len(cfg.Sources) != 2 || cfg.Sources[0].Mode != "errors" {
		t.Fatalf("%+v %v", cfg, err)
	}
	// Telemetry is posted as often as it is collected, from 5 s to 10 s.
	o := &observer{}
	for _, c := range []struct {
		cfg  observeConfig
		want time.Duration
	}{
		{observeConfig{MetricsIntervalS: 15}, telemetryFlush},
		{observeConfig{MetricsIntervalS: 5}, 5 * time.Second},
		{observeConfig{Scrapes: []observeScrape{{Interval: 7}}}, 7 * time.Second},
		{observeConfig{MetricsIntervalS: 1}, 5 * time.Second},
	} {
		o.cfg = c.cfg
		if got := o.flushEvery(); got != c.want {
			t.Errorf("%+v: posts every %v, want %v", c.cfg, got, c.want)
		}
	}
	if _, err = parseObserveConfig([]byte(`{"logs":"verbose"}`)); err == nil {
		t.Fatal("unknown mode")
	}
}

// TestFileTailingReopenChecksLinks (Security 18, M-11): when a followed log
// is replaced by a link to a file outside the allowlist, the reopen after
// "rotation" refuses it, as the first open does.
func TestFileTailingReopenChecksLinks(t *testing.T) {
	dir, secret := t.TempDir(), filepath.Join(t.TempDir(), "shadow")
	os.WriteFile(secret, []byte("root:$6$hash\n"), 0600)
	file := filepath.Join(dir, "app.log")
	os.WriteFile(file, []byte("ERROR before\n"), 0600)
	if err := os.Symlink(secret, filepath.Join(dir, "probe.log")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	os.Remove(filepath.Join(dir, "probe.log"))
	o := testObserver(t)
	tail := o.newFileTailer(observeSource{Kind: "file", Paths: []string{filepath.Join(dir, "*.log")}, Mode: "all"}, []string{dir}, false)
	defer tail.close()
	tail.scan(true)
	if len(tail.files) != 1 {
		t.Fatalf("followed %d files", len(tail.files))
	}
	host := tail.host(file)
	if runtime.GOOS != "windows" { // Windows cannot replace a file that is open.
		os.Rename(file, file+".1")
		if err := os.Symlink(secret, file); err != nil {
			t.Fatal(err)
		}
		tail.poll()
		tail.poll()
		for _, b := range logBodies(o) {
			if strings.Contains(b, "root:") {
				t.Fatalf("read the link target after rotation: %q", b)
			}
		}
		if tail.files[host] != nil {
			t.Fatal("followed a link out of the allowlist after rotation")
		}
	}
	// The reopen itself refuses a link out of the allowlist.
	link := filepath.Join(dir, "other.log")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	if tail.open(tail.host(link), link, false) != nil {
		t.Fatal("open followed a link out of the allowlist")
	}
	// A hard link to a file elsewhere is refused too.
	hard := filepath.Join(dir, "hard.log")
	if os.Link(secret, hard) == nil && runtime.GOOS != "windows" {
		if tail.open(tail.host(hard), hard, false) != nil {
			t.Fatal("open followed a hard link")
		}
	}
}
