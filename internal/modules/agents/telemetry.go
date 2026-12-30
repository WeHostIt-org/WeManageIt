package agents

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/model"
)

// Observability on agents: Core sends each agent its collection settings as
// a signed "observe.config" task (from TelemetryConfig) and passes what the
// agent sends (POST /agent/v1/telemetry, or Snapshot["observability"] of
// an asynchronous check-in) to OnTelemetry. The environment is always the
// authenticated agent's; nothing in a payload names it.

const (
	// telemetryRate bounds telemetry posts per agent per second.
	telemetryRate = 2
	// observeRecheck is how long Core trusts that an agent runs the
	// settings it last confirmed before asking TelemetryConfig again, so
	// a change made on another Core reaches it too.
	observeRecheck = 5 * time.Minute
	// observeRetry spaces failed deliveries to one agent.
	observeRetry = 30 * time.Second
)

// observeState tracks collection settings per agent on this Core.
type observeState struct {
	mu sync.Mutex
	// confirmed is the digest an agent runs, as Core last confirmed it, and
	// when; reported the digest it last reported.
	confirmed map[string]observeConfirmed
	reported  map[string]string
	pushing   map[string]bool
	tried     map[string]time.Time
	limit     *limiter
}

type observeConfirmed struct {
	digest string
	at     time.Time
}

func (m *Module) observeLocked() *observeState {
	if m.observe.confirmed == nil {
		m.observe.confirmed = map[string]observeConfirmed{}
		m.observe.reported = map[string]string{}
		m.observe.pushing = map[string]bool{}
		m.observe.tried = map[string]time.Time{}
		m.observe.limit = newLimiter(telemetryRate, time.Second)
	}
	return &m.observe
}

// PushTelemetryConfig sends a server's agent its collection settings again
// (the observability module calls it after they change). An agent that is
// offline or asleep gets them when it next connects.
func (m *Module) PushTelemetryConfig(ctx context.Context, environmentID string) error {
	if m.TelemetryConfig == nil {
		return errors.New("telemetry configuration is not wired")
	}
	m.observe.mu.Lock()
	s := m.observeLocked()
	delete(s.confirmed, environmentID)
	delete(s.tried, environmentID)
	reported := s.reported[environmentID]
	m.observe.mu.Unlock()
	if reported != "" && m.Online(ctx, environmentID) && !m.Asleep(ctx, environmentID) {
		m.observeCheck(environmentID, reported)
	}
	return nil
}

// observeCheck starts delivering the collection settings to an agent that
// reported digest (in a poll or a check-in) when Core has not confirmed it
// runs the current ones. It reports whether a delivery started. Agents
// predating observability report nothing and are left alone.
func (m *Module) observeCheck(id, digest string) bool {
	if m.TelemetryConfig == nil || digest == "" || len(digest) > 64 {
		return false
	}
	m.observe.mu.Lock()
	defer m.observe.mu.Unlock()
	s := m.observeLocked()
	s.reported[id] = digest
	if c, ok := s.confirmed[id]; ok && c.digest == digest && time.Since(c.at) < observeRecheck {
		return false
	}
	if s.pushing[id] || time.Since(s.tried[id]) < observeRetry {
		return false
	}
	s.pushing[id], s.tried[id] = true, time.Now()
	go m.pushConfig(id, digest)
	return true
}

func (m *Module) pushConfig(id, reported string) {
	defer func() {
		m.observe.mu.Lock()
		delete(m.observe.pushing, id)
		m.observe.mu.Unlock()
	}()
	// Long enough for an asynchronous agent to connect after its check-in.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	body, err := m.TelemetryConfig(ctx, id)
	if err != nil {
		slog.ErrorContext(ctx, "Agent telemetry settings could not be prepared", "agent_id", id, "error", err)
		return
	}
	personal, err := m.personal(ctx, id)
	if err != nil {
		return // Retried later.
	}
	if personal {
		body = nil
	}
	if len(body) == 0 {
		if reported == agentprotocol.NoObserveConfig {
			m.confirm(id, reported)
			return
		}
		// Collection was turned off: tell the agent to stop.
		body = []byte(agentprotocol.ObserveOff)
	}
	digest := agentprotocol.ObserveDigest(body)
	if digest == reported {
		m.confirm(id, digest)
		return
	}
	if err = m.deliver(ctx, id, agentprotocol.Task{Kind: agentprotocol.ObserveConfigTask, Body: body}); err != nil {
		return // Offline, waiting for approval or refused: retried later.
	}
	m.confirm(id, digest)
}

func (m *Module) confirm(id, digest string) {
	m.observe.mu.Lock()
	m.observeLocked().confirmed[id] = observeConfirmed{digest, time.Now()}
	m.observe.mu.Unlock()
}

// deliver queues a task and waits for the agent to finish it, without the
// live-request check stream makes: an asynchronous agent that has just
// checked in picks it up once it connects.
func (m *Module) deliver(ctx context.Context, id string, task agentprotocol.Task) error {
	p, err := m.start(ctx, id, task)
	if err != nil {
		return err
	}
	defer p.cancel()
	for {
		select {
		case r := <-p.results:
			if r.Error != "" {
				return errors.New(r.Error)
			}
			if r.Status >= 400 {
				return errors.New("the agent refused the task")
			}
			if r.Done {
				return nil
			}
		case <-p.ctx.Done():
			return failed(p.ctx)
		}
	}
}

// telemetry serves POST /agent/v1/telemetry for an authenticated agent.
func (m *Module) telemetry(w http.ResponseWriter, r *http.Request, id string, body []byte) {
	m.observe.mu.Lock()
	limit := m.observeLocked().limit
	m.observe.mu.Unlock()
	if !limit.allow(id, time.Now()) {
		w.Header().Set("Retry-After", "1")
		platform.Error(w, 429, "Too many telemetry posts")
		return
	}
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			platform.Error(w, 400, "Invalid gzip body")
			return
		}
		body, err = io.ReadAll(io.LimitReader(zr, agentprotocol.MaxTelemetryDecoded+1))
		if err != nil || len(body) > agentprotocol.MaxTelemetryDecoded {
			platform.Error(w, 413, "Telemetry too large")
			return
		}
	}
	if err := m.handleTelemetry(r.Context(), id, body); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// handleTelemetry converts an agent's Telemetry document to the
// observability module's AgentPayload and hands it to OnTelemetry.
func (m *Module) handleTelemetry(ctx context.Context, id string, body []byte) error {
	var in agentprotocol.Telemetry
	if err := json.Unmarshal(body, &in); err != nil {
		return errors.New("Invalid telemetry")
	}
	// Servers waiting for approval are never sent collection settings, and
	// what they send is dropped.
	if m.OnTelemetry == nil || !m.Approved(ctx, id) {
		return nil
	}
	if personal, err := m.personal(ctx, id); personal || err != nil {
		return err
	}
	raw, err := json.Marshal(telemetryPayload(in))
	if err != nil {
		return errors.New("Invalid telemetry")
	}
	m.OnTelemetry(ctx, id, raw)
	return nil
}

// agentPayload mirrors observability.AgentPayload's JSON.
type agentPayload struct {
	Metrics []model.Series  `json:"metrics"`
	Logs    []model.LogLine `json:"logs"`
	Scrapes []agentScrape   `json:"scrapes"`
}

type agentScrape struct {
	Job      string   `json:"job"`
	Instance string   `json:"instance"`
	Text     string   `json:"text"`
	Error    string   `json:"error"`
	Millis   int64    `json:"millis"`
	Notes    []string `json:"notes,omitempty"`
}

// labels drops the labels only Core sets; the writer overwrites them too.
func labels(in map[string]string) model.Labels {
	for k := range in {
		if model.Reserved(k) {
			delete(in, k)
		}
	}
	return model.FromMap(in)
}

// agentLabels are the labels of a series or line the agent built itself
// (its container logs and statistics): the reserved labels dropped, and the
// owner the agent read from Docker's record of the container kept, when it
// names a tenant other than the platform. Scrapes, whose text a container
// serves, never carry it.
func agentLabels(in map[string]string) model.Labels {
	owner := in[agentprotocol.OwnerLabel]
	ls := labels(in)
	if t, err := strconv.ParseInt(owner, 10, 64); err == nil && t > 1 && strconv.FormatInt(t, 10) == owner {
		ls = ls.With(model.Owner, owner)
	}
	return ls
}

func telemetryPayload(in agentprotocol.Telemetry) agentPayload {
	out := agentPayload{Metrics: make([]model.Series, 0, len(in.Metrics)), Logs: make([]model.LogLine, 0, len(in.Logs)), Scrapes: make([]agentScrape, 0, len(in.Scrapes))}
	for _, s := range in.Metrics {
		if s.Labels[model.MetricName] == "" || len(s.Samples) == 0 {
			continue
		}
		series := model.Series{Labels: agentLabels(s.Labels), Samples: make([]model.Sample, 0, len(s.Samples))}
		for _, p := range s.Samples {
			if p[0] <= 0 || math.IsInf(p[1], 0) || math.IsNaN(p[1]) {
				continue
			}
			series.Samples = append(series.Samples, model.Sample{T: int64(p[0]), V: p[1]})
		}
		if len(series.Samples) > 0 {
			out.Metrics = append(out.Metrics, series)
		}
	}
	for _, l := range in.Logs {
		out.Logs = append(out.Logs, model.LogLine{T: l.T, Labels: agentLabels(l.Labels), Severity: l.Severity, Body: l.Body, Attrs: l.Attrs})
	}
	for _, s := range in.Scrapes {
		out.Scrapes = append(out.Scrapes, agentScrape{Job: s.Job, Instance: s.Instance, Text: s.Text, Error: s.Error, Millis: s.Millis, Notes: s.Notes})
	}
	return out
}
