package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/snmp"
)

// Observability collection (docs/design/observability-workspace.md §5):
// host and container metrics, logs and local scrapes, configured only by a
// verified "observe.config" task from Core. Nothing runs before one
// arrives, and nothing runs while it turns everything off. What is
// collected waits in bounded memory buffers and is posted to
// /agent/v1/telemetry every telemetryFlush or once telemetryBatch is
// pending (gzip); asynchronous agents send it with their check-in instead.

const (
	telemetryFlush = 10 * time.Second
	telemetryBatch = 1 << 20
	// telemetryChunk bounds one post before compression.
	telemetryChunk = 4 << 20
	// metricsKeep and logsKeep bound what waits while Core is unreachable;
	// the oldest goes first, and dropped log lines are counted.
	metricsKeep = 10 * time.Minute
	logsKeep    = 64 << 20
	scrapesKeep = 64 << 20
	// snapshotTelemetry bounds the telemetry an asynchronous check-in carries.
	snapshotTelemetry = 6 << 20
	// maxLogLine bounds one log line.
	maxLogLine = 64 << 10
)

// observeConfig mirrors the observability module's AgentConfig.
type observeConfig struct {
	MetricsIntervalS int             `json:"metricsIntervalSeconds"`
	Logs             string          `json:"logs"`
	Sources          []observeSource `json:"sources"`
	AllowPaths       []string        `json:"allowPaths"`
	Redact           bool            `json:"redact"`
	Scrapes          []observeScrape `json:"scrapes"`
	SNMP             []snmp.Device   `json:"snmp"`
	// Host are the host collectors to run (hostcollect.go), HostCPUPercent
	// the share of one CPU they may use, and CertPaths the folders the
	// certificates collector looks in.
	Host           []agentprotocol.HostCollect `json:"host"`
	HostCPUPercent int                         `json:"hostCpuPercent"`
	CertPaths      []string                    `json:"certPaths"`
}

type observeSource struct {
	Kind  string   `json:"kind"` // journald, file, containers, eventlog
	Units []string `json:"units,omitempty"`
	// Channels are the Windows Event Log's; none is System and Application.
	Channels []string `json:"channels,omitempty"`
	Paths    []string `json:"paths,omitempty"`
	Labels   []string `json:"labels,omitempty"`
	Mode     string   `json:"mode,omitempty"`
	Pattern  string   `json:"multilineStart,omitempty"`
}

type observeScrape struct {
	Job      string   `json:"job"`
	Targets  []string `json:"targets"`
	Path     string   `json:"path"`
	Scheme   string   `json:"scheme"`
	Interval int      `json:"intervalSeconds"`
}

// parseObserveConfig validates collection settings and fills defaults: an
// interval of 5 s to 5 min (0 turns metrics off), a log mode of all,
// errors or off, and the journal and containers when logs are on without
// sources.
func parseObserveConfig(body []byte) (observeConfig, error) {
	var cfg observeConfig
	if err := json.Unmarshal(body, &cfg); err != nil {
		return cfg, errors.New("Invalid collection settings")
	}
	if cfg.MetricsIntervalS < 0 {
		cfg.MetricsIntervalS = 0
	}
	if cfg.MetricsIntervalS > 0 {
		cfg.MetricsIntervalS = max(5, min(300, cfg.MetricsIntervalS))
	}
	valid := func(mode string) bool { return mode == "all" || mode == "errors" || mode == "off" }
	if cfg.Logs == "" {
		cfg.Logs = "off"
	}
	if !valid(cfg.Logs) {
		return cfg, fmt.Errorf("Unknown log mode %q", cfg.Logs)
	}
	if len(cfg.Sources) > 64 || len(cfg.Scrapes) > 100 || len(cfg.AllowPaths) > 64 {
		return cfg, errors.New("Too many log sources, scrapes or allowed paths")
	}
	for i, s := range cfg.Sources {
		if s.Mode != "" && !valid(s.Mode) {
			return cfg, fmt.Errorf("Unknown log mode %q", s.Mode)
		}
		if s.Kind != "journald" && s.Kind != "file" && s.Kind != "containers" && s.Kind != "eventlog" {
			return cfg, fmt.Errorf("Unknown log source %q", s.Kind)
		}
		if len(s.Channels) > 64 {
			return cfg, errors.New("Too many Windows Event Log channels")
		}
		for _, ch := range s.Channels {
			if !eventChannelRe.MatchString(ch) {
				return cfg, fmt.Errorf("Invalid Windows Event Log channel %q", ch)
			}
		}
		if s.Pattern != "" {
			if _, err := regexp.Compile(s.Pattern); err != nil {
				return cfg, fmt.Errorf("Invalid multiline pattern: %v", err)
			}
		}
		if s.Mode == "" {
			cfg.Sources[i].Mode = cfg.Logs
		}
	}
	if len(cfg.Sources) == 0 && cfg.Logs != "off" {
		cfg.Sources = []observeSource{{Kind: "journald", Mode: cfg.Logs}, {Kind: "containers", Mode: cfg.Logs}}
	}
	for _, s := range cfg.Scrapes {
		if len(s.Targets) > 100 {
			return cfg, errors.New("Too many scrape targets")
		}
	}
	if len(cfg.SNMP) > maxSNMPDevices {
		return cfg, errors.New("Too many SNMP devices")
	}
	for i := range cfg.SNMP {
		if err := cfg.SNMP[i].Check(); err != nil {
			return cfg, fmt.Errorf("SNMP device %s: %w", cfg.SNMP[i].Address, err)
		}
	}
	if err := checkHostConfig(&cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// active reports whether the settings collect anything.
func (cfg observeConfig) active() bool {
	if cfg.MetricsIntervalS > 0 || len(cfg.Scrapes) > 0 || len(cfg.SNMP) > 0 || len(cfg.Host) > 0 {
		return true
	}
	for _, s := range cfg.Sources {
		if s.Mode != "off" {
			return true
		}
	}
	return false
}

type observer struct {
	c       *Client
	root    context.Context
	stopAll context.CancelFunc

	mu      sync.Mutex
	digest  string
	cfg     observeConfig
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	started bool // the sender
	sender  sync.WaitGroup

	buf  telemetryBuffer
	pos  *positions
	wake chan struct{}
	// now is replaced in tests.
	now func() time.Time
}

// observer returns the client's observer, creating it on first use.
func (c *Client) observer() *observer {
	c.obsOnce.Do(func() {
		root, stop := context.WithCancel(context.Background())
		o := &observer{c: c, root: root, stopAll: stop, digest: agentprotocol.NoObserveConfig, wake: make(chan struct{}, 1), now: time.Now}
		o.pos = loadPositions(filepath.Join(filepath.Dir(c.config.StateFile), "observe-positions.json"))
		c.obs = o
	})
	return c.obs
}

// observeDigest is the digest of the collection settings this agent runs.
func (c *Client) observeDigest() string {
	o := c.observer()
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.digest
}

// stopObserving ends collection when the agent stops.
func (c *Client) stopObserving() {
	if c.obs == nil {
		return
	}
	c.obs.stopAll()
	c.obs.wg.Wait()
	c.obs.sender.Wait()
	c.obs.pos.save()
}

// observeTask applies an "observe.config" task. The settings decide what
// this server reads and sends, so they are applied only from a task whose
// signature verified against Core's pinned key.
func (c *Client) observeTask(task agentprotocol.Task, out *resultWriter) error {
	digest, err := c.applyObserveTask(task)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"digest": digest})
	out.header.Set("Content-Type", "application/json")
	_, err = out.Write(body)
	return err
}

func (c *Client) applyObserveTask(task agentprotocol.Task) (string, error) {
	c.mu.RLock()
	id, encoded := c.identity.ID, c.identity.TaskKey
	c.mu.RUnlock()
	pub, _ := base64.StdEncoding.DecodeString(encoded)
	if encoded == "" || agentprotocol.VerifyTask(id, task, ed25519.PublicKey(pub), time.Now()) != nil {
		return "", errors.New("Collection settings must be signed by Core; re-enrol the server to pin Core's task key")
	}
	return c.observer().apply(task.Body)
}

// apply replaces the running collection with new settings.
func (o *observer) apply(body []byte) (string, error) {
	cfg, err := parseObserveConfig(body)
	if err != nil {
		return "", err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cancel != nil {
		o.cancel()
		o.wg.Wait()
		o.cancel = nil
	}
	o.cfg, o.digest = cfg, agentprotocol.ObserveDigest(body)
	if !cfg.active() || o.root.Err() != nil {
		return o.digest, nil
	}
	ctx, cancel := context.WithCancel(o.root)
	o.cancel = cancel
	run := func(f func(context.Context)) {
		o.wg.Add(1)
		go func() { defer o.wg.Done(); f(ctx) }()
	}
	if cfg.MetricsIntervalS > 0 {
		run(func(ctx context.Context) { o.metricsLoop(ctx, time.Duration(cfg.MetricsIntervalS)*time.Second) })
	}
	if len(cfg.Host) > 0 {
		run(func(ctx context.Context) { o.hostLoop(ctx, cfg) })
	}
	for _, s := range cfg.Sources {
		if s.Mode == "off" {
			continue
		}
		switch s.Kind {
		case "journald":
			if runtime.GOOS == "windows" {
				// A server without settings of its own is sent the journal;
				// this is what Windows has.
				run(func(ctx context.Context) { o.eventLogs(ctx, s, cfg.Redact) })
				if o.signInsToo(cfg) {
					run(func(ctx context.Context) {
						o.eventLogs(ctx, observeSource{Kind: signInSource, Channels: []string{"Security"}, Mode: "all"}, cfg.Redact)
					})
				}
				continue
			}
			run(func(ctx context.Context) { o.journal(ctx, s, cfg.Redact) })
		case "eventlog":
			run(func(ctx context.Context) { o.eventLogs(ctx, s, cfg.Redact) })
		case "file":
			run(func(ctx context.Context) { o.files(ctx, s, cfg.AllowPaths, cfg.Redact) })
		case "containers":
			if !o.c.config.Kubernetes {
				run(func(ctx context.Context) { o.containerLogs(ctx, s, cfg.Redact) })
			}
		}
	}
	for _, job := range cfg.Scrapes {
		run(func(ctx context.Context) { o.scrapeLoop(ctx, job) })
	}
	for _, d := range cfg.SNMP {
		run(func(ctx context.Context) { o.snmpLoop(ctx, d) })
	}
	if !o.started {
		o.started = true
		o.sender.Add(1)
		go func() { defer o.sender.Done(); o.sendLoop(o.root) }()
	}
	return o.digest, nil
}

// flushEvery is how often collected telemetry is posted: every
// telemetryFlush, or as often as metrics are collected or scraped when that
// is sooner (at least 5 s), so a 5 s interval reaches Core within about 5 s.
func (o *observer) flushEvery() time.Duration {
	o.mu.Lock()
	defer o.mu.Unlock()
	every := telemetryFlush
	if s := o.cfg.MetricsIntervalS; s > 0 {
		every = min(every, time.Duration(s)*time.Second)
	}
	for _, j := range o.cfg.Scrapes {
		if j.Interval > 0 {
			every = min(every, time.Duration(j.Interval)*time.Second)
		}
	}
	for _, d := range o.cfg.SNMP {
		every = min(every, time.Duration(d.Interval)*time.Second)
	}
	return max(every, 5*time.Second)
}

func (o *observer) logsOn() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, s := range o.cfg.Sources {
		if s.Mode != "off" {
			return true
		}
	}
	return false
}

// notify wakes the sender when a batch is ready.
func (o *observer) notify() {
	if o.buf.pending() >= telemetryBatch {
		select {
		case o.wake <- struct{}{}:
		default:
		}
	}
}

// sendLoop posts what was collected, backing off while Core fails.
// Asynchronous agents send with their check-in instead.
func (o *observer) sendLoop(ctx context.Context) {
	tick := time.NewTimer(o.flushEvery())
	defer tick.Stop()
	backoff, next := time.Duration(0), time.Time{}
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-o.wake:
			if !tick.Stop() {
				select {
				case <-tick.C:
				default:
				}
			}
		}
		tick.Reset(o.flushEvery())
		o.buf.prune(o.now())
		o.pos.save()
		if o.c.config.Async || o.now().Before(next) {
			continue
		}
		for chunk := 0; chunk < 8 && ctx.Err() == nil; chunk++ {
			t, restore := o.drain(telemetryChunk)
			if t == nil {
				break
			}
			status, err := o.post(ctx, t)
			if err != nil {
				restore()
				if status == http.StatusTooManyRequests {
					next = o.now().Add(time.Second)
					break
				}
				backoff = min(max(2*backoff, telemetryFlush), 5*time.Minute)
				next = o.now().Add(backoff)
				slog.WarnContext(ctx, "Telemetry upload failed; retrying", "retry_in", backoff, "error", err)
				break
			}
			backoff = 0
			if o.buf.pending() == 0 {
				break
			}
			// Core accepts two posts a second from one agent.
			select {
			case <-ctx.Done():
			case <-time.After(600 * time.Millisecond):
			}
		}
	}
}

// drain takes up to limit bytes of telemetry, with the dropped-lines
// counter while logs are collected, and a function that puts it back.
func (o *observer) drain(limit int) (*agentprotocol.Telemetry, func()) {
	t, restore := o.buf.take(limit)
	if o.logsOn() {
		dropped := o.buf.droppedTotal()
		if t == nil {
			t = &agentprotocol.Telemetry{}
		}
		t.Metrics = append(t.Metrics, agentprotocol.MetricSeries{Labels: map[string]string{"__name__": "wmi_agent_logs_dropped_total"}, Samples: [][2]float64{{float64(o.now().UnixMilli()), dropped}}})
	}
	if t == nil {
		return nil, restore
	}
	return t, restore
}

// post sends telemetry, gzip-compressed and signed like every agent request.
func (o *observer) post(ctx context.Context, t *agentprotocol.Telemetry) (int, error) {
	raw, err := json.Marshal(t)
	if err != nil {
		return 0, err
	}
	var zipped bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&zipped, gzip.BestSpeed)
	_, _ = zw.Write(raw)
	_ = zw.Close()
	if zipped.Len() > agentprotocol.MaxTelemetryBody {
		return 0, errors.New("telemetry batch too large")
	}
	c := o.c
	req, err := http.NewRequestWithContext(ctx, "POST", c.config.Core+"/agent/v1/telemetry", bytes.NewReader(zipped.Bytes()))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	c.mu.RLock()
	identity := c.identity
	c.mu.RUnlock()
	key, err := privateKey(identity)
	if err != nil {
		return 0, err
	}
	agentprotocol.Sign(req, zipped.Bytes(), identity.Certificate, key)
	res, err := c.http.Do(req)
	if err != nil {
		c.reached(0, err)
		return 0, err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	c.reached(res.StatusCode, nil)
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return res.StatusCode, fmt.Errorf("Core rejected telemetry (HTTP %d)", res.StatusCode)
	}
	return res.StatusCode, nil
}

// snapshotTelemetry takes what an asynchronous check-in carries, and a
// function that puts it back when the check-in fails.
func (c *Client) snapshotTelemetry() (json.RawMessage, func()) {
	if c.obs == nil {
		return nil, func() {}
	}
	o := c.obs
	o.buf.prune(o.now())
	t, restore := o.drain(snapshotTelemetry)
	if t == nil {
		return nil, restore
	}
	raw, err := json.Marshal(t)
	if err != nil {
		restore()
		return nil, func() {}
	}
	return raw, restore
}

// telemetryBuffer holds what waits to be sent: metric samples by series,
// log lines and scrape results, each bounded.
type telemetryBuffer struct {
	mu          sync.Mutex
	series      map[string]*agentprotocol.MetricSeries
	samples     int
	logs        []agentprotocol.LogEntry
	logBytes    int
	scrapes     []agentprotocol.ScrapeResult
	scrapeBytes int
	dropped     float64
}

// seriesKey identifies a label set.
func seriesKey(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte(0)
		b.WriteString(labels[k])
		b.WriteByte(0)
	}
	return b.String()
}

// metric is one sample of one series.
type metric struct {
	labels map[string]string
	value  float64
}

func (b *telemetryBuffer) addMetrics(at time.Time, ms []metric) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.series == nil {
		b.series = map[string]*agentprotocol.MetricSeries{}
	}
	t := float64(at.UnixMilli())
	for _, m := range ms {
		if m.value != m.value || m.value > 1e300 || m.value < -1e300 { // NaN, ±Inf: not JSON
			continue
		}
		k := seriesKey(m.labels)
		s := b.series[k]
		if s == nil {
			s = &agentprotocol.MetricSeries{Labels: m.labels}
			b.series[k] = s
		}
		s.Samples = append(s.Samples, [2]float64{t, m.value})
		b.samples++
	}
}

func logSize(e agentprotocol.LogEntry) int {
	n := len(e.Body) + 32
	for k, v := range e.Labels {
		n += len(k) + len(v) + 6
	}
	return n
}

func (b *telemetryBuffer) addLog(e agentprotocol.LogEntry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.logs = append(b.logs, e)
	b.logBytes += logSize(e)
	drop := 0
	for b.logBytes > logsKeep && drop < len(b.logs) {
		b.logBytes -= logSize(b.logs[drop])
		drop++
	}
	if drop > 0 {
		b.dropped += float64(drop)
		b.logs = append([]agentprotocol.LogEntry(nil), b.logs[drop:]...)
	}
}

func (b *telemetryBuffer) addScrape(s agentprotocol.ScrapeResult) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.scrapes = append(b.scrapes, s)
	b.scrapeBytes += len(s.Text) + len(s.Error)
	for b.scrapeBytes > scrapesKeep && len(b.scrapes) > 1 {
		b.scrapeBytes -= len(b.scrapes[0].Text) + len(b.scrapes[0].Error)
		b.scrapes = b.scrapes[1:]
	}
}

func (b *telemetryBuffer) droppedTotal() float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.dropped
}

// pending estimates the bytes waiting.
func (b *telemetryBuffer) pending() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.samples*24 + b.logBytes + b.scrapeBytes
}

// prune drops metric samples older than metricsKeep.
func (b *telemetryBuffer) prune(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	cutoff := float64(now.Add(-metricsKeep).UnixMilli())
	for k, s := range b.series {
		i := 0
		for i < len(s.Samples) && s.Samples[i][0] < cutoff {
			i++
		}
		if i > 0 {
			b.samples -= i
			s.Samples = s.Samples[i:]
		}
		if len(s.Samples) == 0 {
			delete(b.series, k)
		}
	}
}

// take removes up to about limit bytes: every metric sample first, then
// scrape results and log lines, oldest first. restore puts them back.
func (b *telemetryBuffer) take(limit int) (*agentprotocol.Telemetry, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := &agentprotocol.Telemetry{}
	size := 0
	for _, s := range b.series {
		t.Metrics = append(t.Metrics, *s)
		size += len(s.Samples) * 24
	}
	samples := b.samples
	b.series, b.samples = nil, 0
	n := 0
	for n < len(b.scrapes) && (n == 0 || size+len(b.scrapes[n].Text) <= limit) {
		size += len(b.scrapes[n].Text) + len(b.scrapes[n].Error)
		n++
	}
	t.Scrapes = append(t.Scrapes, b.scrapes[:n]...)
	scrapeBytes := 0
	for _, s := range t.Scrapes {
		scrapeBytes += len(s.Text) + len(s.Error)
	}
	b.scrapes = append([]agentprotocol.ScrapeResult(nil), b.scrapes[n:]...)
	b.scrapeBytes -= scrapeBytes
	n, logBytes := 0, 0
	for n < len(b.logs) && size+logSize(b.logs[n]) <= limit {
		size += logSize(b.logs[n])
		logBytes += logSize(b.logs[n])
		n++
	}
	t.Logs = append(t.Logs, b.logs[:n]...)
	b.logs = append([]agentprotocol.LogEntry(nil), b.logs[n:]...)
	b.logBytes -= logBytes
	if len(t.Metrics) == 0 && len(t.Logs) == 0 && len(t.Scrapes) == 0 {
		return nil, func() {}
	}
	return t, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.series == nil {
			b.series = map[string]*agentprotocol.MetricSeries{}
		}
		for _, s := range t.Metrics {
			k := seriesKey(s.Labels)
			if cur := b.series[k]; cur != nil {
				cur.Samples = append(append([][2]float64(nil), s.Samples...), cur.Samples...)
			} else {
				copied := s
				b.series[k] = &copied
			}
		}
		b.samples += samples
		b.scrapes = append(append([]agentprotocol.ScrapeResult(nil), t.Scrapes...), b.scrapes...)
		b.scrapeBytes += scrapeBytes
		b.logs = append(append([]agentprotocol.LogEntry(nil), t.Logs...), b.logs...)
		b.logBytes += logBytes
		for b.logBytes > logsKeep && len(b.logs) > 0 {
			b.logBytes -= logSize(b.logs[0])
			b.logs = b.logs[1:]
			b.dropped++
		}
	}
}

// positions remembers where log collection stopped (the journal cursor,
// file inodes and offsets, the last container line), in the agent's state
// directory.
type positions struct {
	mu         sync.Mutex
	file       string
	dirty      bool
	Journal    string             `json:"journal,omitempty"`
	Files      map[string]filePos `json:"files,omitempty"`
	Containers map[string]int64   `json:"containers,omitempty"`
	// Events is the last record read of each Windows Event Log channel.
	Events map[string]int64 `json:"events,omitempty"`
}

type filePos struct {
	Inode  uint64 `json:"inode"`
	Offset int64  `json:"offset"`
}

func loadPositions(file string) *positions {
	p := &positions{file: file, Files: map[string]filePos{}, Containers: map[string]int64{}}
	if raw, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(raw, p)
	}
	if p.Files == nil {
		p.Files = map[string]filePos{}
	}
	if p.Containers == nil {
		p.Containers = map[string]int64{}
	}
	return p
}

func (p *positions) update(f func(p *positions)) {
	p.mu.Lock()
	f(p)
	p.dirty = true
	p.mu.Unlock()
}

func (p *positions) save() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.dirty || p.file == "" || filepath.Dir(p.file) == "." {
		return
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return
	}
	tmp := p.file + ".tmp"
	if os.WriteFile(tmp, raw, 0600) == nil && os.Rename(tmp, p.file) == nil {
		p.dirty = false
	}
}
