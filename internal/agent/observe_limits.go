package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// Container limits, restarts and out-of-memory events, which a stats answer
// does not have: the engine is asked for them every few minutes and they go
// with the container's metrics (docs/RIGHT-SIZING.md).

// limitsEvery is how old a container's limits may get.
const limitsEvery = 5 * time.Minute

// containerFacts is what an inspect answers about a container.
type containerFacts struct {
	at                time.Time
	memory, cpu, runs float64
}

// containerWatch keeps what was last read of each running container.
type containerWatch struct {
	mu    sync.Mutex
	facts map[string]containerFacts
	// oom counts each container's out-of-memory events since the agent
	// started; polled is up to when they were read, zero before the engine
	// first answered.
	oom    map[string]float64
	polled time.Time
}

// containerFacts returns a container's limits, reading them when they are
// old. It answers false when they are not known.
func (c *Client) containerFacts(ctx context.Context, id string, now time.Time) (containerFacts, bool) {
	w := &c.containers
	w.mu.Lock()
	f, ok := w.facts[id]
	w.mu.Unlock()
	if ok && now.Sub(f.at) < limitsEvery {
		return f, true
	}
	var raw struct {
		RestartCount float64
		HostConfig   struct{ Memory, NanoCpus, CpuQuota, CpuPeriod float64 }
	}
	if c.dockerJSON(ctx, "GET", "/containers/"+url.PathEscape(id)+"/json", nil, &raw) != nil {
		return f, ok
	}
	f = containerFacts{at: now, memory: raw.HostConfig.Memory, runs: raw.RestartCount}
	switch h := raw.HostConfig; {
	case h.NanoCpus > 0:
		f.cpu = h.NanoCpus / 1e9
	case h.CpuQuota > 0 && h.CpuPeriod > 0:
		f.cpu = h.CpuQuota / h.CpuPeriod
	case h.CpuQuota > 0:
		f.cpu = h.CpuQuota / 100_000
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.facts == nil {
		w.facts = map[string]containerFacts{}
	}
	w.facts[id] = f
	return f, true
}

// readOOM adds the out-of-memory events since the last read, and forgets
// containers that no longer run.
func (c *Client) readOOM(ctx context.Context, running []listedContainer, now time.Time) {
	w := &c.containers
	w.mu.Lock()
	since := w.polled
	alive := make(map[string]bool, len(running))
	for _, lc := range running {
		alive[lc.ID] = true
	}
	for id := range w.facts {
		if !alive[id] {
			delete(w.facts, id)
		}
	}
	w.mu.Unlock()
	if !since.IsZero() && now.Sub(since) < limitsEvery {
		return
	}
	if since.IsZero() {
		since = now
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	filters := url.QueryEscape(`{"event":["oom"],"type":["container"]}`)
	body, err := c.dockerStream(ctx, "GET", "/events?since="+strconv.FormatInt(since.Unix(), 10)+"&until="+strconv.FormatInt(now.Unix(), 10)+"&filters="+filters, nil, "")
	if err != nil {
		return
	}
	defer body.Close()
	found := map[string]float64{}
	// The engine keeps a few hundred events at most.
	d := json.NewDecoder(io.LimitReader(body, 4<<20))
	for {
		var e struct {
			Action string
			Time   int64 `json:"time"`
			Actor  struct{ ID string }
		}
		if err := d.Decode(&e); err != nil {
			if err != io.EOF {
				return
			}
			break
		}
		// since and until are whole seconds and both included.
		if e.Action == "oom" && e.Time < now.Unix() {
			found[e.Actor.ID]++
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.oom == nil {
		w.oom = map[string]float64{}
	}
	// A restarted container keeps its ID, so counts of stopped ones stay;
	// they are few.
	for id, n := range found {
		w.oom[id] += n
	}
	w.polled = now
}

// limitMetrics are a container's limits and restarts with cAdvisor's names
// where it has them; a memory limit of 0 is none, and no quota is no CPU
// limit.
func (c *Client) limitMetrics(lc listedContainer, f containerFacts) []metric {
	l := containerLabels(lc)
	out := []metric{
		m1("container_spec_memory_limit_bytes", f.memory, l...),
		m1("wmi_container_restarts_total", f.runs, l...),
	}
	if f.cpu > 0 {
		out = append(out, m1("container_spec_cpu_quota", f.cpu*100_000, l...), m1("container_spec_cpu_period", 100_000, l...))
	}
	c.containers.mu.Lock()
	defer c.containers.mu.Unlock()
	if !c.containers.polled.IsZero() {
		out = append(out, m1("container_oom_events_total", c.containers.oom[lc.ID], l...))
	}
	return out
}
