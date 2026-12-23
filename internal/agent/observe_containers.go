package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/tenancy/workload"
)

// Container metrics with cAdvisor's names and container logs, through the
// Docker-compatible API the agent already uses (Docker or Podman).

const (
	maxObservedContainers = 200
	composeProject        = "com.docker.compose.project"
	composeService        = "com.docker.compose.service"
)

type listedContainer struct {
	ID     string `json:"Id"`
	Names  []string
	Image  string
	Labels map[string]string
	State  string
}

func (lc listedContainer) name() string {
	if len(lc.Names) > 0 {
		return strings.TrimPrefix(lc.Names[0], "/")
	}
	return lc.ID[:min(12, len(lc.ID))]
}

// self reports whether a container is this agent's own, whose logs would
// feed back into themselves.
func (lc listedContainer) self() bool {
	return agentprotocol.Container != "" && agentprotocol.Container != "none" && strings.HasPrefix(lc.ID, agentprotocol.Container)
}

// runningContainers lists running containers, filtered by labels (k=v).
func (c *Client) runningContainers(ctx context.Context, labels []string) ([]listedContainer, error) {
	path := "/containers/json"
	if len(labels) > 0 {
		filters, _ := json.Marshal(map[string][]string{"label": labels})
		path += "?filters=" + url.QueryEscape(string(filters))
	}
	var list []listedContainer
	if err := c.dockerJSON(ctx, "GET", path, nil, &list); err != nil {
		return nil, err
	}
	if len(list) > maxObservedContainers {
		list = list[:maxObservedContainers]
	}
	return list, nil
}

// containerStats is the part of a stats answer the metrics use.
type containerStats struct {
	CPU struct {
		Usage struct {
			Total float64 `json:"total_usage"`
		} `json:"cpu_usage"`
		Throttling struct {
			Periods   float64 `json:"periods"`
			Throttled float64 `json:"throttled_periods"`
		} `json:"throttling_data"`
	} `json:"cpu_stats"`
	Memory struct {
		Usage float64            `json:"usage"`
		Stats map[string]float64 `json:"stats"`
	} `json:"memory_stats"`
	Networks map[string]struct {
		RX float64 `json:"rx_bytes"`
		TX float64 `json:"tx_bytes"`
	} `json:"networks"`
	Blkio struct {
		Bytes []struct {
			Op    string  `json:"op"`
			Value float64 `json:"value"`
		} `json:"io_service_bytes_recursive"`
	} `json:"blkio_stats"`
}

// containerLabels are the labels container metrics carry: cAdvisor's
// name and image and only the allowlisted container labels.
func containerLabels(lc listedContainer) []string {
	out := []string{"name", lc.name(), "image", lc.Image,
		"container_label_com_docker_compose_project", lc.Labels[composeProject],
		"container_label_com_docker_compose_service", lc.Labels[composeService]}
	if o := lc.owner(); o != "" {
		out = append(out, agentprotocol.OwnerLabel, o)
	}
	return out
}

// owner is the tenant a container belongs to, "" for the platform's: read
// from Docker's record of the container (its tenant label and its name
// together, workload.OwnerOf), never from anything the container emits, so
// Core can keep a tenant's logs and metrics to that tenant (TN5).
func (lc listedContainer) owner() string {
	name := ""
	if len(lc.Names) > 0 {
		name = lc.Names[0]
	}
	if t := workload.OwnerOf(lc.Labels[workload.Label], name); t > 0 {
		return strconv.FormatInt(t, 10)
	}
	return ""
}

// statsMetrics converts one stats answer.
func statsMetrics(lc listedContainer, s containerStats) []metric {
	l := containerLabels(lc)
	ws := s.Memory.Usage
	inactive, ok := s.Memory.Stats["inactive_file"] // cgroup v2
	if !ok {
		inactive = s.Memory.Stats["total_inactive_file"] // cgroup v1
	}
	if inactive < ws {
		ws -= inactive
	}
	var rx, tx, read, written float64
	for _, n := range s.Networks {
		rx += n.RX
		tx += n.TX
	}
	for _, b := range s.Blkio.Bytes {
		switch strings.ToLower(b.Op) {
		case "read":
			read += b.Value
		case "write":
			written += b.Value
		}
	}
	out := []metric{
		m1("container_cpu_usage_seconds_total", s.CPU.Usage.Total/1e9, l...),
		m1("container_memory_working_set_bytes", ws, l...),
		m1("container_memory_usage_bytes", s.Memory.Usage, l...),
		m1("container_network_receive_bytes_total", rx, l...),
		m1("container_network_transmit_bytes_total", tx, l...),
		m1("container_fs_reads_bytes_total", read, l...),
		m1("container_fs_writes_bytes_total", written, l...),
	}
	// Only a container with a CPU limit has periods.
	if t := s.CPU.Throttling; t.Periods > 0 {
		out = append(out, m1("container_cpu_cfs_periods_total", t.Periods, l...), m1("container_cpu_cfs_throttled_periods_total", t.Throttled, l...))
	}
	return out
}

// containerMetrics reads one stats sample of every running container.
func (c *Client) containerMetrics(ctx context.Context) []metric {
	if c.docker == nil {
		return nil
	}
	list, err := c.runningContainers(ctx, nil)
	if err != nil {
		return nil
	}
	now := time.Now()
	c.readOOM(ctx, list, now)
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	out := []metric{}
	for _, lc := range list {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			var s containerStats
			if c.dockerJSON(sctx, "GET", "/containers/"+url.PathEscape(lc.ID)+"/stats?stream=false&one-shot=true", nil, &s) != nil {
				return
			}
			ms := statsMetrics(lc, s)
			if f, ok := c.containerFacts(sctx, lc.ID, now); ok {
				ms = append(ms, c.limitMetrics(lc, f)...)
			}
			mu.Lock()
			out = append(out, ms...)
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

// containerLogs follows the logs of running containers that match the
// source's label filters, discovering new ones every telemetryFlush.
func (o *observer) containerLogs(ctx context.Context, src observeSource, redact bool) {
	var mu sync.Mutex
	following := map[string]bool{}
	var wg sync.WaitGroup
	defer wg.Wait()
	started := o.now()
	tick := time.NewTicker(telemetryFlush)
	defer tick.Stop()
	for {
		if list, err := o.c.runningContainers(ctx, src.Labels); err == nil {
			for _, lc := range list {
				mu.Lock()
				skip := following[lc.ID] || lc.self()
				if !skip {
					following[lc.ID] = true
				}
				mu.Unlock()
				if skip {
					continue
				}
				wg.Add(1)
				go func() {
					defer wg.Done()
					o.followContainer(ctx, lc, src.Mode, redact, started)
					mu.Lock()
					delete(following, lc.ID)
					mu.Unlock()
				}()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// followContainer streams one container's stdout and stderr from where
// collection stopped (or from when it started, for a container never
// followed) until the container stops.
func (o *observer) followContainer(ctx context.Context, lc listedContainer, mode string, redact bool, started time.Time) {
	var last int64
	o.pos.mu.Lock()
	last = o.pos.Containers[lc.ID]
	o.pos.mu.Unlock()
	if last == 0 {
		last = started.UnixNano()
	}
	tty := false
	if ct, err := o.c.inspectContainer(ctx, lc.ID); err == nil {
		var raw struct{ Config struct{ Tty bool } }
		_ = json.Unmarshal(ct.Raw, &raw)
		tty = raw.Config.Tty
	}
	since := fmt.Sprintf("%d.%09d", last/1e9, last%1e9)
	body, err := o.c.dockerStream(ctx, "GET", "/containers/"+url.PathEscape(lc.ID)+"/logs?follow=1&stdout=1&stderr=1&timestamps=1&since="+since, nil, "")
	if err != nil {
		return
	}
	defer body.Close()
	base := map[string]string{"source": "container", "container": lc.name(), "image": lc.Image,
		"compose_project": lc.Labels[composeProject], "compose_service": lc.Labels[composeService]}
	if o := lc.owner(); o != "" {
		base[agentprotocol.OwnerLabel] = o
	}
	emit := func(stream, line string) {
		ts, text, ok := strings.Cut(line, " ")
		t, err := time.Parse(time.RFC3339Nano, ts)
		if !ok || err != nil {
			t, text = o.now(), line
		}
		if t.UnixNano() <= last {
			return // Already sent before (since is inclusive).
		}
		last = t.UnixNano()
		o.pos.update(func(p *positions) { p.Containers[lc.ID] = last })
		labels := make(map[string]string, len(base)+1)
		for k, v := range base {
			if v != "" {
				labels[k] = v
			}
		}
		labels["stream"] = stream
		o.keepLog(mode, redact, agentprotocol.LogEntry{T: t.UnixNano(), Labels: labels, Body: text}, stream, -1)
	}
	if tty {
		scanLines(body, func(line string) { emit("stdout", line) })
		return
	}
	readMultiplexed(body, emit)
}

// readMultiplexed splits Docker's multiplexed log stream (8-byte frame
// headers: stream 1 stdout, 2 stderr) into lines.
func readMultiplexed(r io.Reader, emit func(stream, line string)) {
	header := make([]byte, 8)
	partial := map[byte]string{}
	for {
		if _, err := io.ReadFull(r, header); err != nil {
			return
		}
		n := binary.BigEndian.Uint32(header[4:])
		if n > 1<<20 {
			return
		}
		frame := make([]byte, n)
		if _, err := io.ReadFull(r, frame); err != nil {
			return
		}
		stream := "stdout"
		if header[0] == 2 {
			stream = "stderr"
		}
		text := partial[header[0]] + string(frame)
		for {
			line, rest, ok := strings.Cut(text, "\n")
			if !ok {
				break
			}
			emit(stream, strings.TrimSuffix(line, "\r"))
			text = rest
		}
		if len(text) > maxLogLine {
			emit(stream, text[:maxLogLine])
			text = ""
		}
		partial[header[0]] = text
	}
}

// scanLines calls f for each line of r, cutting lines at maxLogLine.
func scanLines(r io.Reader, f func(string)) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), maxLogLine)
	scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			return i + 1, data[:i], nil
		}
		if len(data) >= maxLogLine || (atEOF && len(data) > 0) {
			return len(data), data, nil
		}
		return 0, nil, nil
	})
	for scanner.Scan() {
		f(strings.TrimSuffix(scanner.Text(), "\r"))
	}
}
