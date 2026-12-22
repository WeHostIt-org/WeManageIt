package agent

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Host collectors (docs/HOST-HEALTH.md): readings beyond the basic metrics,
// each turned on or off by the signed collection settings. They run one at
// a time in one goroutine, only read, and share a CPU budget: a collector
// that used more than its share waits longer before it runs again.

// Collector results other than readings.
var (
	errNotInstalled = errors.New("not installed")
	errNoAccess     = errors.New("no access")
	errNothing      = errors.New("nothing to read")
)

const (
	// maxHostOutput bounds one program's output; more is cut off.
	maxHostOutput = 4 << 20
	hostTimeout   = time.Minute
)

// hostCollector reads one collector's series.
type hostCollector func(o *observer, ctx context.Context, h *hostCollectState) ([]metric, error)

var hostCollectors = map[string]hostCollector{
	"smart": collectSMART, "storage": collectStorage, "mounts": collectMounts, "cpu": collectCPU, "sensors": collectSensors,
	"memory": collectMemory, "network": collectNetwork, "systemd": collectSystemd, "timesync": collectTimeSync, "updates": collectUpdates,
	"processes": collectProcesses, "certificates": collectCertificates, "ipmi": collectIPMI, "gpu": collectGPU,
}

// hostCollectState is what the collectors remember between runs.
type hostCollectState struct {
	root, host string // the parent of /proc, and the host's root or ""
	certPaths  []string
	// children is the CPU time of the programs run since it was last reset.
	children time.Duration

	smart     map[string][]metric // by device, kept while the disk sleeps
	processes processSample
	names     map[string]time.Time // process names sent, and when last
	units     map[string]unitState
}

// collected is a collector's latest result.
type collected struct {
	next    time.Time
	state   string
	series  []metric
	dropped int
	cpu     time.Duration
	took    time.Duration
}

// hostLoop runs the collectors that are due and sends every collector's
// latest values each HostSampleS, so they stay current between readings.
func (o *observer) hostLoop(ctx context.Context, cfg observeConfig) {
	h := &hostCollectState{root: firstNonEmpty(o.c.procRoot, "/"), host: o.c.config.HostRoot, certPaths: cfg.CertPaths, smart: map[string][]metric{}}
	results := map[string]*collected{}
	tick := time.NewTicker(agentprotocol.HostSampleS * time.Second)
	defer tick.Stop()
	for {
		out := o.collectHost(ctx, cfg, h, results)
		if ctx.Err() != nil {
			return
		}
		o.buf.addMetrics(o.now(), out)
		o.notify()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// collectHost runs the due collectors and returns the latest values of all.
func (o *observer) collectHost(ctx context.Context, cfg observeConfig, h *hostCollectState, results map[string]*collected) []metric {
	out := []metric{}
	for _, hc := range cfg.Host {
		def, ok := agentprotocol.HostCollectorNamed(hc.Name)
		run := hostCollectors[hc.Name]
		if !ok || run == nil || ctx.Err() != nil {
			continue
		}
		r := results[hc.Name]
		if r == nil {
			r = &collected{}
			results[hc.Name] = r
		}
		// Half a tick early counts as due, so a reading is not skipped
		// because a tick came a moment too soon.
		if now := o.now(); !now.Add(agentprotocol.HostSampleS * time.Second / 2).Before(r.next) {
			o.runCollector(ctx, cfg, hc, def, run, h, r)
			r.next = now.Add(max(time.Duration(hc.Interval)*time.Second, r.cpu*100/time.Duration(cfg.HostCPUPercent)))
		}
		out = append(out, r.series...)
		out = append(out, m1("wmi_host_collector_state", 1, "collector", hc.Name, "state", r.state),
			m1("wmi_host_collector_cpu_seconds", r.cpu.Seconds(), "collector", hc.Name),
			m1("wmi_host_collector_duration_seconds", r.took.Seconds(), "collector", hc.Name),
			m1("wmi_host_collector_dropped_series", float64(r.dropped), "collector", hc.Name))
	}
	// The server's host name, so rules and dashboards can say which one it
	// is. A tenant's own series do not tell the tenant.
	if host := labelText(firstNonEmpty(string(readProc(h.host, "etc", "hostname")), string(readProc(h.root, "proc", "sys", "kernel", "hostname"))), 80); host != "" {
		for _, m := range out {
			if m.labels[agentprotocol.OwnerLabel] == "" {
				m.labels["host"] = host
			}
		}
	}
	return out
}

func (o *observer) runCollector(ctx context.Context, cfg observeConfig, hc agentprotocol.HostCollect, def agentprotocol.HostCollector, run hostCollector, h *hostCollectState, r *collected) {
	h.children = 0
	start, before := time.Now(), processCPU()
	series, err := func() (ms []metric, err error) {
		// A reading that cannot be parsed must not stop the agent.
		defer func() {
			if p := recover(); p != nil {
				slog.Error("Host collector failed", "collector", hc.Name, "panic", p)
				ms, err = nil, errors.New("panic")
			}
		}()
		return run(o, ctx, h)
	}()
	r.took, r.cpu = time.Since(start), max(0, processCPU()-before)+h.children
	r.dropped = 0
	if len(series) > def.MaxSeries {
		r.dropped = len(series) - def.MaxSeries
		series = series[:def.MaxSeries]
	}
	r.series = series
	switch {
	case err == nil:
		r.state = agentprotocol.CollectorOK
	case errors.Is(err, errNotInstalled):
		r.state = agentprotocol.CollectorNotInstalled
	case errors.Is(err, errNoAccess), errors.Is(err, fs.ErrPermission):
		r.state = agentprotocol.CollectorNoAccess
	case errors.Is(err, errNothing):
		r.state = agentprotocol.CollectorNothing
	default:
		r.state = agentprotocol.CollectorError
		slog.Debug("Host collector", "collector", hc.Name, "error", err)
	}
}

// hostDirs are where a server keeps its programs.
var hostDirs = []string{"/usr/sbin", "/usr/bin", "/sbin", "/bin", "/usr/local/sbin", "/usr/local/bin"}

// hostProgram returns a program's path on the host, "" when it is missing.
func hostProgram(root, name string) string {
	for _, dir := range hostDirs {
		// Lstat: a link's target is relative to the host's root, not ours.
		if info, err := os.Lstat(filepath.Join(root, dir, name)); err == nil && !info.IsDir() {
			return path.Join(dir, name)
		}
	}
	return ""
}

// hostEnviron is all a host's program is given: the agent's own environment
// holds its settings and may hold secrets. Windows programs do not start
// without SystemRoot; the tests run there too.
func hostEnviron() []string {
	env := []string{"PATH=" + strings.Join(hostDirs, ":"), "HOME=/", "LANG=C", "LC_ALL=C", "SYSTEMD_IGNORE_CHROOT=1", "SYSTEMD_PAGER=", "SYSTEMD_COLORS=0"}
	if runtime.GOOS == "windows" {
		env = append(env, "SystemRoot="+os.Getenv("SystemRoot"))
	}
	return env
}

// run runs a program of the host, read only by its arguments, and returns
// its output and exit status. Its standard error is not kept.
func (h *hostCollectState) run(ctx context.Context, c *Client, name string, args ...string) ([]byte, int, error) {
	if h.host == "" {
		return nil, 0, errNoAccess
	}
	program := hostProgram(h.host, name)
	if program == "" {
		return nil, 0, errNotInstalled
	}
	argv := append([]string{program}, args...)
	if h.host != "/" {
		argv = append([]string{"chroot", h.host}, argv...)
	}
	start := c.osCommand
	if start == nil {
		start = exec.CommandContext
	}
	ctx, cancel := context.WithTimeout(ctx, hostTimeout)
	defer cancel()
	cmd := start(ctx, argv[0], argv[1:]...)
	platform.IsolateCommand(cmd)
	// systemctl refuses to read inside a chroot unless told that it may.
	cmd.Env = hostEnviron()
	out := limitedOutput{limit: maxHostOutput}
	cmd.Stdout = &out
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if s := cmd.ProcessState; s != nil {
		h.children += s.UserTime() + s.SystemTime()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && ctx.Err() == nil {
		return out.buf.Bytes(), exit.ExitCode(), nil
	}
	return out.buf.Bytes(), 0, err
}

// limitedOutput keeps the first bytes written to it.
type limitedOutput struct {
	buf   bytes.Buffer
	limit int
}

func (l *limitedOutput) Write(p []byte) (int, error) {
	if room := l.limit - l.buf.Len(); room > 0 {
		l.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// linuxOnly refuses other systems, whose /proc and /sys differ.
func (o *observer) linuxOnly() error {
	if goos := firstNonEmpty(o.c.goos, runtime.GOOS); goos != "linux" {
		return errNothing
	}
	return nil
}

// labelText makes text read on the server safe as a label value.
func labelText(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
	if r := []rune(strings.TrimSpace(s)); len(r) > limit {
		return string(r[:limit])
	}
	return strings.TrimSpace(s)
}

// checkHostConfig validates the collector settings and fills defaults.
func checkHostConfig(cfg *observeConfig) error {
	if len(cfg.Host) > len(agentprotocol.HostCollectors) || len(cfg.CertPaths) > agentprotocol.MaxCertificatePaths {
		return errors.New("Too many host collectors or certificate folders")
	}
	seen := []string{}
	for i, hc := range cfg.Host {
		def, ok := agentprotocol.HostCollectorNamed(hc.Name)
		if !ok || slices.Contains(seen, hc.Name) {
			return errors.New("Unknown host collector")
		}
		seen = append(seen, hc.Name)
		if hc.Interval <= 0 {
			hc.Interval = def.IntervalS
		}
		cfg.Host[i].Interval = min(max(hc.Interval, def.MinIntervalS), agentprotocol.MaxHostIntervalS)
	}
	for _, p := range cfg.CertPaths {
		if !strings.HasPrefix(p, "/") || path.Clean(p) != p || p == "/" {
			return errors.New("Certificate folders must be absolute paths")
		}
	}
	if cfg.HostCPUPercent <= 0 {
		cfg.HostCPUPercent = agentprotocol.DefaultHostCPUPercent
	}
	cfg.HostCPUPercent = min(cfg.HostCPUPercent, agentprotocol.MaxHostCPUPercent)
	return nil
}
