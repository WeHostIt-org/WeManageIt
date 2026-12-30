// Package observebench measures a dashboard under load: it fills a fresh
// Core with metrics, keeps sending more, opens a 60-panel dashboard as
// several viewers at once, each refreshing over a panel stream as the
// browser does, and reports what they waited and what the server spent
// (docs/OBSERVABILITY.md, "Live data"). cmd/observebench runs it.
package observebench

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	password = "observebench-password-2026"
	refresh  = 5 * time.Second
	collect  = 15 * time.Second
	marker   = "observebench_sent_ms" // its value is when it was sent
)

// Options is what to measure. Core must be fresh and disposable: a run
// creates users, a token and data.
type Options struct {
	URL, SetupToken string
	Servers         int           // servers that send metrics, 250 series each; at least 20
	History         time.Duration // how much is written before measuring
	Settle          time.Duration // between writing the history and measuring
	Phase           time.Duration // how long each number of viewers is measured
	Viewers         []int         // one measurement for each
	Cgroup          string        // version 1 control group of the measured processes, for their processor time and memory
}

// Result is one measurement.
type Result struct {
	Viewers int
	// Own is whether each viewer looked at a time range of their own, so
	// that no two could share a read.
	Own            bool
	First          []time.Duration // until all panels were drawn, by viewer
	Refresh        []time.Duration // from the start of a refresh to its last panel
	Age            []time.Duration // the newest sample's, when it arrived
	Missed         int             // refreshes that did not come
	BytesPerSecond float64         // to each viewer
	Processor      float64         // processors used
	Memory         int64
}

// Run measures every number of viewers, first with everybody looking at the
// same time range and then each at their own, and calls report after each.
func Run(ctx context.Context, o Options, report func(Result)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	b := &bench{base: strings.TrimRight(o.URL, "/"), servers: max(20, o.Servers), cgroup: o.Cgroup}
	admin, err := b.signIn(ctx, "/api/auth/setup", map[string]string{"username": "bench-admin", "password": password, "setupToken": o.SetupToken})
	if err != nil {
		return fmt.Errorf("setting up Core: %w", err)
	}
	var token struct{ Token string }
	if err := b.call(ctx, admin, "POST", "/api/observe/ingest-tokens", map[string]any{"name": "observebench", "signals": []string{"metrics"}, "seriesLimit": 1000000, "bytesPerSecond": 1 << 30}, &token); err != nil {
		return fmt.Errorf("creating an ingest token: %w", err)
	}
	b.token = token.Token
	// Everybody signs in first: adding people needs a recent sign-in.
	people := []*http.Client{admin}
	for len(people) < slices.Max(o.Viewers) {
		name := fmt.Sprintf("bench-%02d", len(people))
		if err := b.call(ctx, admin, "POST", "/api/users", map[string]string{"username": name, "password": password, "role": "admin"}, nil); err != nil {
			return fmt.Errorf("creating a viewer: %w", err)
		}
		p, err := b.signIn(ctx, "/api/auth/login", map[string]string{"username": name, "password": password})
		if err != nil {
			return fmt.Errorf("signing a viewer in: %w", err)
		}
		people = append(people, p)
	}
	started := time.Now()
	n, err := b.history(ctx, o.History)
	if err != nil {
		return fmt.Errorf("writing the history: %w", err)
	}
	slog.Info("History written", "samples", n, "took", time.Since(started).Round(time.Millisecond))
	b.send(ctx)
	pause(ctx, o.Settle)
	for _, own := range []bool{false, true} {
		for _, viewers := range o.Viewers {
			if own && viewers == 1 {
				continue // nobody to share with either way
			}
			r, err := b.measure(ctx, people[:viewers], own, o.Phase)
			if err != nil {
				return fmt.Errorf("%d viewers: %w", viewers, err)
			}
			report(r)
		}
	}
	return nil
}

// pause waits, and reports whether there is reason to go on.
func pause(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

type bench struct {
	base, token, cgroup string
	servers             int
}

func (b *bench) signIn(ctx context.Context, path string, body any) (*http.Client, error) {
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	for {
		err := b.call(ctx, c, "POST", path, body, nil)
		// Core allows an address so many sign-ins a minute.
		if err == nil || !strings.Contains(err.Error(), ": 429 ") || !pause(ctx, 20*time.Second) {
			return c, err
		}
	}
}

func (b *bench) call(ctx context.Context, c *http.Client, method, path string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, b.base+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-WMI-Request", "1")
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s: %d %s", method, path, res.StatusCode, answer)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(answer, out)
}

// names are one server's series: what a host and one web application on it
// expose, 250 in all.
var names = sync.OnceValue(func() []string {
	out := []string{}
	for cpu := range 8 {
		for _, mode := range []string{"user", "system", "iowait", "idle", "steal"} {
			out = append(out, fmt.Sprintf(`node_cpu_seconds_total{cpu="%d",mode="%s",`, cpu, mode))
		}
	}
	for _, n := range []string{"MemTotal", "MemAvailable", "Cached", "SwapTotal", "SwapFree"} {
		out = append(out, "node_memory_"+n+"_bytes{")
	}
	for _, d := range []string{"/", "/data", "/backup"} {
		out = append(out, `node_filesystem_size_bytes{mountpoint="`+d+`",`, `node_filesystem_avail_bytes{mountpoint="`+d+`",`)
	}
	for _, d := range []string{"eth0", "eth1", "docker0", "wg0"} {
		out = append(out, `node_network_receive_bytes_total{device="`+d+`",`, `node_network_transmit_bytes_total{device="`+d+`",`)
	}
	for _, d := range []string{"sda", "sdb", "sdc", "nvme0n1"} {
		out = append(out, `node_disk_read_bytes_total{device="`+d+`",`, `node_disk_written_bytes_total{device="`+d+`",`)
	}
	for route := range 20 {
		for _, status := range []string{"200", "404", "500"} {
			out = append(out, fmt.Sprintf(`http_requests_total{route="/r%d",status="%s",`, route, status))
		}
	}
	for route := range 10 {
		for _, le := range []string{"0.005", "0.01", "0.025", "0.05", "0.1", "0.25", "0.5", "1", "2.5", "5", "10", "+Inf"} {
			out = append(out, fmt.Sprintf(`http_request_duration_seconds_bucket{route="/r%d",le="%s",`, route, le))
		}
	}
	return append(out, "process_resident_memory_bytes{", "process_open_fds{", "node_load1{")
})

// text is one collection of a server as Prometheus text.
func text(w *bytes.Buffer, server int, at time.Time) {
	seconds := float64(at.Unix() % 1e7)
	for i, n := range names() {
		v := 1e9 * (1 + math.Sin(seconds/600+float64(i+server))/4)
		if strings.Contains(n, "_total{") || strings.Contains(n, "_bucket{") {
			v = math.Floor(seconds * float64(1+(i*7+server)%50))
		}
		if at := strings.Index(n, `le="`); at >= 0 { // buckets grow with le
			v = math.Floor(seconds * float64(1+i%12) * 3)
		}
		fmt.Fprintf(w, "%sserver=\"srv-%02d\"} %g %d\n", n, server, v, at.UnixMilli())
	}
}

func (b *bench) push(ctx context.Context, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, "POST", b.base+"/ingest/v1/import/prometheus", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+b.token)
	req.Header.Set("Content-Type", "text/plain")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(res.Body, 4<<10))
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("%d %s", res.StatusCode, answer)
	}
	return nil
}

func (b *bench) history(ctx context.Context, length time.Duration) (int, error) {
	const per = 20 // collections in one request
	end := time.Now().Truncate(collect)
	var samples atomic.Int64
	var failed atomic.Pointer[error]
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for start := end.Add(-length); start.Before(end) && failed.Load() == nil; start = start.Add(per * collect) {
		for s := range b.servers {
			sem <- struct{}{}
			wg.Go(func() {
				defer func() { <-sem }()
				var w bytes.Buffer
				n := 0
				for i := range per {
					if at := start.Add(time.Duration(i) * collect); at.Before(end) {
						text(&w, s+1, at)
						n += len(names())
					}
				}
				var err error
				for try := range 10 {
					if err = b.push(ctx, w.Bytes()); err == nil {
						samples.Add(int64(n))
						return
					}
					time.Sleep(time.Duration(try+1) * 200 * time.Millisecond)
				}
				failed.Store(&err)
			})
		}
		wg.Wait() // in order of time
	}
	if err := failed.Load(); err != nil {
		return 0, *err
	}
	return int(samples.Load()), nil
}

// send keeps every server sending, spread over the interval as agents are,
// and the marker every second, until ctx ends.
func (b *bench) send(ctx context.Context) {
	for s := range b.servers {
		go func() {
			for wait := time.Duration(rand.Int64N(int64(collect))); pause(ctx, wait); wait = collect {
				var w bytes.Buffer
				text(&w, s+1, time.Now())
				if err := b.push(ctx, w.Bytes()); err != nil && ctx.Err() == nil {
					slog.Warn("A collection was not accepted", "error", err)
				}
			}
		}()
	}
	go func() {
		for pause(ctx, time.Second) {
			if err := b.push(ctx, fmt.Appendf(nil, "%s %d\n", marker, time.Now().UnixMilli())); err != nil && ctx.Err() == nil {
				slog.Warn("The marker was not accepted", "error", err)
			}
		}
	}()
}

// panels are five rows of twelve: one row per group of servers. The last
// one is the marker, which tells how old the newest sample on screen is.
var panels = sync.OnceValue(func() []map[string]any {
	exprs := []string{
		`avg by (server) (1 - rate(node_cpu_seconds_total{mode="idle",$S}[5m]))`,
		`sum by (mode) (rate(node_cpu_seconds_total{$S}[5m]))`,
		`1 - node_memory_MemAvailable_bytes{$S} / node_memory_MemTotal_bytes{$S}`,
		`1 - node_filesystem_avail_bytes{$S} / node_filesystem_size_bytes{$S}`,
		`sum by (server) (rate(node_network_receive_bytes_total{$S}[5m]))`,
		`sum by (server) (rate(node_network_transmit_bytes_total{$S}[5m]))`,
		`sum by (server) (rate(node_disk_read_bytes_total{$S}[5m]) + rate(node_disk_written_bytes_total{$S}[5m]))`,
		`sum by (status) (rate(http_requests_total{$S}[5m]))`,
		`sum(rate(http_requests_total{status="500",$S}[5m])) / sum(rate(http_requests_total{$S}[5m]))`,
		`topk(5, sum by (route) (rate(http_requests_total{$S}[5m])))`,
		`histogram_quantile(0.95, sum by (le) (rate(http_request_duration_seconds_bucket{$S}[5m])))`,
		`node_load1{$S}`,
	}
	out := []map[string]any{}
	for row := range 5 {
		for i, e := range exprs {
			q := map[string]any{"refId": "A", "expr": strings.ReplaceAll(e, "$S", fmt.Sprintf(`server=~"srv-(%02d|%02d|%02d|%02d)"`, row*4+1, row*4+2, row*4+3, row*4+4))}
			if row == 4 && i == len(exprs)-1 {
				q = map[string]any{"refId": "A", "expr": marker, "instant": true}
			}
			out = append(out, map[string]any{"id": fmt.Sprintf("%d-%d", row, i), "queries": []any{q}, "maxDataPoints": 400})
		}
	}
	return out
})

// seen is what one viewer measured.
type seen struct {
	first   time.Duration
	refresh []time.Duration
	age     []time.Duration
	bytes   int64
	missed  int
	failed  string
}

// ErrSlow says a viewer's dashboard had not loaded when the phase ended.
var ErrSlow = errors.New("the dashboard did not load in time")

// watch opens the dashboard as one viewer until ctx ends.
func (b *bench) watch(ctx context.Context, c *http.Client, from string) (seen, error) {
	var out seen
	raw, _ := json.Marshal(map[string]any{"from": from, "to": "now", "panels": panels(), "refreshMs": refresh.Milliseconds()})
	req, err := http.NewRequestWithContext(ctx, "POST", b.base+"/api/observe/stream", bytes.NewReader(raw))
	if err != nil {
		return out, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-WMI-Request", "1")
	start := time.Now()
	res, err := c.Do(req)
	if err != nil {
		return out, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 1<<10))
		return out, fmt.Errorf("%d %s", res.StatusCode, msg)
	}
	r := bufio.NewReaderSize(res.Body, 1<<20)
	name, opened, runs, loaded := "", time.Time{}, 0, map[string]bool{}
	var tick int             // the refresh being received
	var latest time.Duration // how far into it the newest panel arrived
	for {
		line, err := r.ReadBytes('\n')
		now := time.Now()
		out.bytes += int64(len(line))
		if err != nil {
			if ctx.Err() != nil {
				return out, nil
			}
			return out, err
		}
		if n, ok := bytes.CutPrefix(line, []byte("event: ")); ok {
			name = string(bytes.TrimSpace(n))
			continue
		}
		data, ok := bytes.CutPrefix(line, []byte("data: "))
		if !ok {
			continue
		}
		switch name {
		case "open":
			opened = now
		case "end":
			return out, errors.New("the stream ended: " + string(data))
		case "replace", "append":
			var e struct {
				Panel   string
				Results map[string]struct {
					Error  string
					Frames json.RawMessage
				}
			}
			if err := json.Unmarshal(data, &e); err != nil {
				return out, err
			}
			for _, x := range e.Results {
				if x.Error != "" {
					return out, errors.New(e.Panel + ": " + x.Error)
				}
				if !loaded[e.Panel] && !bytes.Contains(x.Frames, []byte(`"fields"`)) {
					return out, errors.New(e.Panel + " shows no data")
				}
			}
			// Core runs the panels every interval from when it opened the
			// stream, so what is left over is how long the run has taken.
			since := now.Sub(opened)
			if t := int(since / refresh); t != tick {
				if tick > 0 {
					out.refresh = append(out.refresh, latest)
				}
				tick = t
			}
			latest = since % refresh
			if loaded[e.Panel] = true; len(loaded) == len(panels()) && out.first == 0 {
				out.first = now.Sub(start)
			}
			if e.Panel != "4-11" {
				continue
			}
			if sent, ok := lastNumber(e.Results["A"].Frames); ok {
				out.age = append(out.age, now.Sub(time.UnixMilli(int64(sent))))
			}
			if runs > 0 {
				out.missed += max(0, tick-runs)
				runs = max(runs, tick)
			}
			runs++
		}
	}
}

// lastNumber is the marker's value: the largest number in its frames.
func lastNumber(raw json.RawMessage) (float64, bool) {
	best := 0.0
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case float64:
			best = max(best, x)
		case []any:
			for _, y := range x {
				walk(y)
			}
		case map[string]any:
			walk(x["values"])
			walk(x["fields"])
			walk(x["data"])
		}
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return 0, false
	}
	walk(v)
	return best, best > 1e12
}

// measure has everybody watch at once. With own, each looks at a range of
// their own, so no two share a read.
func (b *bench) measure(ctx context.Context, people []*http.Client, own bool, length time.Duration) (Result, error) {
	out := Result{Viewers: len(people), Own: own}
	ctx, cancel := context.WithTimeout(ctx, length)
	defer cancel()
	cpu, at := b.processor(), time.Now()
	peak, stop := b.memory(ctx)
	results, problems := make([]seen, len(people)), make([]error, len(people))
	var wg sync.WaitGroup
	for i, c := range people {
		wg.Go(func() {
			// People do not open a page in the same instant.
			time.Sleep(time.Duration(rand.Int64N(int64(refresh))))
			from := "now-1h"
			if own {
				from = fmt.Sprintf("now-%dm", 60-i)
			}
			results[i], problems[i] = b.watch(ctx, c, from)
		})
	}
	wg.Wait()
	stop()
	if err := errors.Join(problems...); err != nil {
		return out, err
	}
	var sent int64
	for _, r := range results {
		if r.first == 0 {
			return out, ErrSlow
		}
		out.First, out.Refresh, out.Age = append(out.First, r.first), append(out.Refresh, r.refresh...), append(out.Age, r.age...)
		out.Missed += r.missed
		sent += r.bytes
	}
	out.BytesPerSecond = float64(sent) / float64(len(people)) / length.Seconds()
	out.Processor = float64(b.processor()-cpu) / float64(time.Since(at))
	out.Memory = peak.Load()
	return out, nil
}

// Quantile is the q'th of the durations, such as 0.5 for the median.
func Quantile(d []time.Duration, q float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	d = slices.Sorted(slices.Values(d))
	return d[min(len(d)-1, int(q*float64(len(d))))]
}

func (b *bench) read(controller, file string) int64 {
	raw, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", controller, b.cgroup, file))
	if err != nil {
		return 0
	}
	if file == "memory.stat" {
		for line := range strings.Lines(string(raw)) {
			if v, ok := strings.CutPrefix(line, "total_rss "); ok {
				raw = []byte(v)
			}
		}
	}
	n, _ := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	return n
}

// processor is the group's processor time so far.
func (b *bench) processor() time.Duration {
	if b.cgroup == "" {
		return 0
	}
	return time.Duration(b.read("cpuacct", "cpuacct.usage"))
}

// memory follows the most memory the group's processes held, without the
// system's file cache.
func (b *bench) memory(ctx context.Context) (*atomic.Int64, func()) {
	var peak atomic.Int64
	ctx, cancel := context.WithCancel(ctx)
	if b.cgroup == "" {
		return &peak, cancel
	}
	go func() {
		for ctx.Err() == nil {
			peak.Store(max(peak.Load(), b.read("memory", "memory.stat")))
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}()
	return &peak, cancel
}
