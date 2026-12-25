package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Connection modes. Standard agents hold a long poll, so operations reach them
// at once. Asynchronous agents check in on an interval with a snapshot and
// stay connected only when Core has work for them.

// AsleepError reports that an asynchronous server cannot answer live until
// its next check-in. Core has already asked it to stay connected then.
type AsleepError struct {
	Name     string
	Interval time.Duration
	Next     time.Time
}

func (e *AsleepError) Error() string {
	return fmt.Sprintf("%s is an asynchronous server that checks in every %s. It will stay connected after its next check-in (expected by %s UTC); try again then. Executions wait for it automatically.", e.Name, e.Interval, e.Next.UTC().Format("15:04"))
}

type connection struct {
	name     string
	mode     string
	interval time.Duration
	seen     time.Time
}

func (m *Module) connection(ctx context.Context, id string) (connection, error) {
	var c connection
	var seconds int
	err := m.DB.QueryRow(ctx, `SELECT e.name,a.mode,a.checkin_seconds,a.last_seen FROM agents a JOIN environments e ON e.id=a.id WHERE a.id=$1`, id).Scan(&c.name, &c.mode, &seconds, &c.seen)
	c.interval = time.Duration(seconds) * time.Second
	return c, err
}

func (m *Module) awakeGrace() time.Duration {
	if m.AwakeGrace > 0 {
		return m.AwakeGrace
	}
	return 25 * time.Second
}

func (m *Module) idleSleep() time.Duration {
	if m.IdleSleep > 0 {
		return m.IdleSleep
	}
	return 2 * time.Minute
}

// asleep reports whether an asynchronous agent is between check-ins: awake
// agents long-poll, so a poll waiting now, or a recent one, means it can
// answer now.
func (m *Module) asleep(c connection, id string) bool {
	if c.mode != "async" {
		return false
	}
	m.mu.Lock()
	last, open := m.polls[id], m.open[id]
	m.mu.Unlock()
	return open == 0 && time.Since(last) > m.awakeGrace()
}

func (m *Module) busy(id string) {
	m.mu.Lock()
	m.activity[id] = time.Now()
	m.mu.Unlock()
}

// Online reports whether a server's agent is connected: not revoked, and
// seen recently for its mode.
func (m *Module) Online(ctx context.Context, id string) bool {
	var online bool
	err := m.DB.QueryRow(ctx, `SELECT NOT revoked AND last_seen>now()-CASE WHEN mode='async' THEN make_interval(secs => checkin_seconds*2+60) ELSE interval '60 seconds' END FROM agents WHERE id::text=$1`, id).Scan(&online)
	return err == nil && online
}

// Wake asks an asynchronous agent to stay connected after its next check-in.
func (m *Module) Wake(ctx context.Context, id string) error {
	_, err := m.DB.Exec(ctx, `UPDATE agents SET wake=true WHERE id=$1 AND mode='async'`, id)
	m.busy(id)
	return err
}

// reachable fails fast for live requests to a sleeping agent, after asking
// it to wake. Executions instead wait: their tasks stay queued until it does.
func (m *Module) reachable(ctx context.Context, id string) error {
	c, err := m.connection(ctx, id)
	if err != nil || !m.asleep(c, id) {
		return nil
	}
	if err = m.Wake(ctx, id); err != nil {
		return err
	}
	if jobs.Current(ctx) != "" {
		return nil
	}
	return &AsleepError{Name: c.name, Interval: c.interval, Next: c.seen.Add(c.interval)}
}

// Await blocks an execution until an asynchronous agent is connected, so the
// following requests run live within their usual timeouts.
func (m *Module) Await(ctx context.Context, id string) error {
	c, err := m.connection(ctx, id)
	if err != nil || !m.asleep(c, id) {
		return nil
	}
	// While the execution waits, Core has work for the agent (working): it
	// is not sent to sleep, even when its poll starts after the idle time,
	// as on a busy server. Counted before asking it to wake, so the wake
	// is never spent on a check-in that is sent back to sleep at once.
	m.mu.Lock()
	m.waiting[id]++
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if m.waiting[id]--; m.waiting[id] <= 0 {
			delete(m.waiting, id)
		}
		// The execution's requests follow; idle time counts from here.
		m.activity[id] = time.Now()
		m.mu.Unlock()
	}()
	if err = m.Wake(ctx, id); err != nil {
		return err
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for m.asleep(c, id) {
		select {
		case <-ctx.Done():
			return fmt.Errorf("Waiting for %s to check in: %w", c.name, ctx.Err())
		case <-ticker.C:
		}
	}
	return nil
}

// snapshot returns one saved response from an asynchronous agent's last check-in.
func (m *Module) snapshot(ctx context.Context, id, key string) ([]byte, time.Time, bool) {
	var sealed string
	var at *time.Time
	if m.DB.QueryRow(ctx, `SELECT snapshot,snapshot_at FROM agents WHERE id=$1`, id).Scan(&sealed, &at) != nil || sealed == "" || at == nil {
		return nil, time.Time{}, false
	}
	raw, err := m.Vault.Open(sealed)
	if err != nil {
		return nil, time.Time{}, false
	}
	var all map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &all) != nil {
		return nil, time.Time{}, false
	}
	body, ok := all[key]
	return body, *at, ok
}

func snapshotResponse(body []byte, at time.Time) *http.Response {
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	h.Set("X-WMI-Snapshot-At", at.UTC().Format(time.RFC3339))
	return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body))}
}

var apiVersion = regexp.MustCompile(`^/v1\.\d+/`)

// fromSnapshot answers a read for a sleeping asynchronous agent.
func (m *Module) fromSnapshot(ctx context.Context, id, kind, path string) (*http.Response, bool) {
	// A snapshot is the whole server's; tenant work always goes to the
	// agent, through the workload policy (tenantwork.go).
	if _, ok := tenantWork(ctx); ok {
		return nil, false
	}
	c, err := m.connection(ctx, id)
	if err != nil || !m.asleep(c, id) {
		return nil, false
	}
	body, at, ok := m.snapshot(ctx, id, kind+":"+path)
	if !ok {
		return nil, false
	}
	return snapshotResponse(body, at), true
}

func knownSnapshot(key string) bool {
	if key == "stats" {
		return true
	}
	kind, path, _ := strings.Cut(key, ":")
	list := agentprotocol.DockerSnapshot
	if kind == "kubernetes" {
		list = agentprotocol.KubernetesSnapshot
	} else if kind != "docker" {
		return false
	}
	for _, p := range list {
		if p == path {
			return true
		}
	}
	return false
}

// checkin stores an asynchronous agent's snapshot and tells it whether to
// stay connected.
func (m *Module) checkin(w http.ResponseWriter, r *http.Request, id string, body []byte) {
	var in agentprotocol.Checkin
	if json.Unmarshal(body, &in) != nil || in.Mode != "async" || in.Interval < 1 || in.Interval > 86400 {
		platform.Error(w, 400, "Invalid check-in")
		return
	}
	// What the agent collected since its last check-in goes to
	// Observability, not into the snapshot.
	if raw, ok := in.Snapshot[agentprotocol.TelemetrySnapshot]; ok {
		delete(in.Snapshot, agentprotocol.TelemetrySnapshot)
		if err := m.handleTelemetry(r.Context(), id, raw); err != nil {
			slog.ErrorContext(r.Context(), "Agent check-in telemetry failed", "agent_id", id, "request_id", platform.RequestID(r.Context()), "error", err)
		}
	}
	personal, err := m.personal(r.Context(), id)
	if err != nil {
		platform.Error(w, 503, "Core is busy; try again")
		return
	}
	kept := map[string]json.RawMessage{}
	for key, value := range in.Snapshot {
		if personal && key != "stats" {
			continue
		}
		if knownSnapshot(key) && len(value) <= 4<<20 && json.Valid(value) {
			kept[key] = value
		}
	}
	raw, _ := json.Marshal(kept)
	var wake bool
	err = m.DB.QueryRow(r.Context(), `UPDATE agents a SET mode='async',checkin_seconds=$2,snapshot=$3,snapshot_at=now(),wake=false
 FROM (SELECT wake FROM agents WHERE id=$1 FOR UPDATE) old WHERE a.id=$1 RETURNING old.wake`, id, in.Interval, m.Vault.Seal(string(raw))).Scan(&wake)
	if err != nil {
		platform.Error(w, 500, "Could not record check-in")
		return
	}
	m.keepSecretRoot(r.Context(), id, in.SecretFiles)
	// New collection settings wait for the agent to connect.
	if m.observeCheck(id, in.Observe) {
		wake = true
	}
	if wake {
		m.busy(id)
	}
	if m.OnCheckin != nil {
		m.OnCheckin(r.Context(), id, time.Now().UTC(), kept)
	}
	platform.JSON(w, 200, agentprotocol.CheckinReply{Wake: wake})
}

// Kubernetes performs a read-only Kubernetes API request through an agent
// running in the cluster, or answers it from the last check-in while an
// asynchronous agent sleeps.
func (m *Module) Kubernetes(ctx context.Context, id, path string) (*http.Response, error) {
	if res, ok := m.fromSnapshot(ctx, id, "kubernetes", path); ok {
		return res, nil
	}
	return m.stream(ctx, id, agentprotocol.Task{Kind: "kubernetes", Method: "GET", Path: path})
}

func (m *Module) wake(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator") {
		return
	}
	c, err := m.connection(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Server not found")
		return
	}
	if c.mode != "async" {
		platform.Error(w, 400, "Only asynchronous servers sleep between check-ins")
		return
	}
	if err = m.Wake(r.Context(), r.PathValue("id")); err != nil {
		platform.Error(w, 500, "Could not wake the server")
		return
	}
	platform.Audit(m.DB, r, "agent.wake", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]any{"ok": true, "next": c.seen.Add(c.interval)})
}

// AsleepIn is Asleep for an agent whose mode the caller already read, as
// the Servers list does for every Server at once.
func (m *Module) AsleepIn(id, mode string) bool {
	return m.asleep(connection{mode: mode}, id)
}

// Asleep reports whether an asynchronous agent is between check-ins.
func (m *Module) Asleep(ctx context.Context, id string) bool {
	c, err := m.connection(ctx, id)
	return err == nil && m.asleep(c, id)
}
