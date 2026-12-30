package observability

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/snmp"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
)

// Ingest bodies are limited before and after decompression.
const (
	maxIngestBody   = 16 << 20
	maxDecompressed = 64 << 20
)

func (m *Module) registerIngest(private, public *http.ServeMux) {
	// Token-authenticated, outside /api/ (no session, no CSRF header).
	public.HandleFunc("POST /otlp/v1/metrics", m.otlp("metrics"))
	public.HandleFunc("POST /otlp/v1/logs", m.otlp("logs"))
	public.HandleFunc("POST /otlp/v1/traces", m.otlp("traces"))
	public.HandleFunc("POST /ingest/v1/write", m.remoteWrite)
	public.HandleFunc("POST /ingest/v1/import/prometheus", m.importText)

	private.HandleFunc("GET /api/observe/ingest-tokens", m.listTokens)
	private.HandleFunc("POST /api/observe/ingest-tokens", m.createToken)
	private.HandleFunc("DELETE /api/observe/ingest-tokens/{id}", m.revokeToken)
	private.HandleFunc("GET /api/observe/ingest/stats", m.ingestStats)
	private.HandleFunc("GET /api/observe/agent-logs", m.listAgentLogs)
	private.HandleFunc("PUT /api/observe/agent-logs/{environmentId}", m.putAgentLogs)
	private.HandleFunc("GET /api/observe/scrape-jobs", m.listScrapeJobs)
	private.HandleFunc("POST /api/observe/scrape-jobs", m.createScrapeJob)
	private.HandleFunc("PUT /api/observe/scrape-jobs/{id}", m.updateScrapeJob)
	private.HandleFunc("DELETE /api/observe/scrape-jobs/{id}", m.deleteScrapeJob)
	private.HandleFunc("GET /api/observe/scrape-jobs/{id}/targets", m.scrapeTargets)
}

// authIngest checks the bearer token for a signal and returns the sender.
// A gateway listener's token is refused: it is for remote write only.
func (m *Module) authIngest(w http.ResponseWriter, r *http.Request, signal string) (*IngestToken, bool) {
	t, ok := m.authIngestAny(w, r, signal)
	if ok && refuseListenerToken(w, t) {
		return nil, false
	}
	return t, ok
}

// listenerToken says whether a token was issued to a gateway's StatsD or
// Graphite listener.
func listenerToken(t *IngestToken) bool { return strings.HasPrefix(t.ManagedBy, "listener:") }

// refuseListenerToken writes a 403 for a listener's token outside remote
// write, where its listener definition (on or off) would not apply.
func refuseListenerToken(w http.ResponseWriter, t *IngestToken) bool {
	if !listenerToken(t) {
		return false
	}
	http.Error(w, "this token is a gateway listener's; it sends only remote write", http.StatusForbidden)
	return true
}

func (m *Module) authIngestAny(w http.ResponseWriter, r *http.Request, signal string) (*IngestToken, bool) {
	if !m.Current().Enabled {
		http.Error(w, "observability is turned off", http.StatusServiceUnavailable)
		return nil, false
	}
	raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	t, err := m.lookupToken(r.Context(), raw)
	if err != nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="wemanageit-ingest"`)
		http.Error(w, "a valid ingest token is required", http.StatusUnauthorized)
		return nil, false
	}
	for _, s := range t.Signals {
		if s == signal {
			return t, true
		}
	}
	http.Error(w, "this token may not send "+signal, http.StatusForbidden)
	return nil, false
}

func (m *Module) readBody(w http.ResponseWriter, r *http.Request, t *IngestToken, snappy bool) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxIngestBody))
	if err != nil {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return nil, false
	}
	if !m.tokens.allow(t, len(body)) {
		w.Header().Set("Retry-After", "5")
		http.Error(w, "rate limit exceeded for this token", http.StatusTooManyRequests)
		return nil, false
	}
	if !snappy && strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			http.Error(w, "invalid gzip body", http.StatusBadRequest)
			return nil, false
		}
		body, err = io.ReadAll(io.LimitReader(zr, maxDecompressed+1))
		if err != nil || len(body) > maxDecompressed {
			http.Error(w, "decompressed body too large", http.StatusRequestEntityTooLarge)
			return nil, false
		}
	}
	return body, true
}

func sender(t *IngestToken, source string) ingest.Sender {
	return ingest.Sender{Environment: t.EnvironmentID, Tenant: t.WorkspaceID, Source: source, FixedLabels: t.FixedLabels, SeriesLimit: t.SeriesLimit}
}

func (m *Module) store(w http.ResponseWriter, r *http.Request, from ingest.Sender, b ingest.Batch) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := m.write(ctx, from, b); err != nil {
		w.Header().Set("Retry-After", "10")
		http.Error(w, "storage is unavailable; retry", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (m *Module) otlp(signal string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t, ok := m.authIngest(w, r, signal)
		if !ok {
			return
		}
		body, ok := m.readBody(w, r, t, false)
		if !ok {
			return
		}
		ct := r.Header.Get("Content-Type")
		var b ingest.Batch
		var err error
		switch signal {
		case "metrics":
			b, err = ingest.DecodeOTLPMetricsWith(m.delta.For(t.ID), ct, "", body)
		case "logs":
			b, err = ingest.DecodeOTLPLogs(ct, "", body)
		case "traces":
			b, err = ingest.DecodeOTLPTraces(ct, "", body)
		}
		if err != nil {
			http.Error(w, "invalid OTLP payload: "+err.Error(), http.StatusBadRequest)
			return
		}
		m.store(w, r, sender(t, "otlp"), b)
	}
}

func (m *Module) remoteWrite(w http.ResponseWriter, r *http.Request) {
	t, ok := m.authIngestAny(w, r, "metrics")
	if !ok {
		return
	}
	body, ok := m.readBody(w, r, t, true)
	if !ok {
		return
	}
	b, err := ingest.DecodeRemoteWrite(body)
	if err != nil {
		http.Error(w, "invalid remote write payload: "+err.Error(), http.StatusBadRequest)
		return
	}
	// A gateway's StatsD or Graphite listener sends with a token of its
	// own: the listener definition turns it on and off, and counts it.
	if src := m.listenerSource(r.Context(), t); src != nil {
		if !src.Enabled {
			http.Error(w, "this listener is turned off", http.StatusForbidden)
			return
		}
		// The gateway's copy lives only as long as the definition's token.
		if !src.TokenActive {
			http.Error(w, "this listener's token was revoked or has expired", http.StatusForbidden)
			return
		}
		var rep ingest.PushReport
		rep.Accept(b)
		p := pushRequest{token: t, source: src}
		if m.storePush(w, r.Context(), p, src.Protocol, b, &rep) {
			w.WriteHeader(http.StatusOK)
		}
		return
	}
	m.store(w, r, sender(t, "remote_write"), b)
}

func (m *Module) importText(w http.ResponseWriter, r *http.Request) {
	t, ok := m.authIngest(w, r, "metrics")
	if !ok {
		return
	}
	body, ok := m.readBody(w, r, t, false)
	if !ok {
		return
	}
	b, err := ingest.ParseExposition(r.Header.Get("Content-Type"), body, time.Now().UnixMilli())
	if err != nil {
		http.Error(w, "invalid exposition text: "+err.Error(), http.StatusBadRequest)
		return
	}
	m.store(w, r, sender(t, "import"), b)
}

// AgentPayload is what agents send with their check-in when metrics or
// log collection is on.
type AgentPayload struct {
	Metrics []model.Series  `json:"metrics"`
	Logs    []model.LogLine `json:"logs"`
	// Exposition is Prometheus text from agent-side scrapes, by job.
	Scrapes []AgentScrape `json:"scrapes"`
}

// AgentScrape is one agent-side scrape result.
type AgentScrape struct {
	Job      string `json:"job"`
	Instance string `json:"instance"`
	Text     string `json:"text"`
	Error    string `json:"error"`
	Millis   int64  `json:"millis"`
	// Notes say what an SNMP device lacks (snmp.go).
	Notes []string `json:"notes,omitempty"`
}

// AgentCheckin stores telemetry an agent sent for its server. The agent's
// identity (environment) comes from its authenticated connection.
func (m *Module) AgentCheckin(ctx context.Context, environmentID string, raw []byte) {
	if len(raw) == 0 || !m.Current().Enabled {
		return
	}
	var p AgentPayload
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	from := ingest.Sender{Environment: environmentID, Source: "agent", Agent: environmentID}
	// Lines and series of a tenant's container carry its owner, which the
	// agent read from Docker's record of the container (agents.agentLabels
	// keeps only that); each owner's are written with it as the sender's
	// owner, so Stamp puts it back after dropping every reserved label a
	// payload carried. Scrapes (text a container serves) are the platform's.
	owned := map[string]*ingest.Batch{}
	b := ingest.Batch{}
	pick := func(owner string) *ingest.Batch {
		if t, err := strconv.ParseInt(owner, 10, 64); err != nil || t <= 1 || strconv.FormatInt(t, 10) != owner {
			return &b
		}
		if owned[owner] == nil {
			owned[owner] = &ingest.Batch{}
		}
		return owned[owner]
	}
	for _, s := range p.Metrics {
		x := pick(s.Labels.Get(model.Owner))
		x.Series = append(x.Series, s)
	}
	for _, l := range p.Logs {
		x := pick(l.Labels.Get(model.Owner))
		x.Logs = append(x.Logs, l)
	}
	for owner, ob := range owned {
		// Only a tenant this server is offered to can own containers on
		// it; anything else an agent claims stays the platform's.
		if !m.offeredTo(ctx, environmentID, owner) {
			b.Series = append(b.Series, ob.Series...)
			b.Logs = append(b.Logs, ob.Logs...)
			continue
		}
		of := from
		of.Owner = owner
		// One tenant's series never use up what the server's own may have.
		of.Source = "tenant:" + owner
		ob.Logs = m.owners.admit(owner, ob.Logs, time.Now())
		_ = m.write(ctx, of, *ob)
	}
	for _, s := range p.Scrapes {
		if strings.HasPrefix(s.Job, agentprotocol.SNMPJob) {
			m.agentSNMP(ctx, environmentID, s)
			continue
		}
		if s.Error != "" {
			continue
		}
		sb, err := ingest.ParseExposition("text/plain", []byte(s.Text), time.Now().UnixMilli())
		if err != nil {
			continue
		}
		// The target's labels after relabelling, and the job's metric
		// relabel rules, as for a scrape Core makes itself.
		labels := map[string]string{"job": s.Job, "instance": s.Instance}
		st, known := m.agentJob(ctx, environmentID, s.Job)
		if known {
			if tl, ok := st.targets[s.Instance]; ok {
				labels = tl
			}
		}
		sb = ingest.ApplyTarget(sb, labels, st.honor, st.metric)
		b.Series = append(b.Series, sb.Series...)
	}
	_ = m.write(ctx, from, b)
}

// AgentConfig is what Core tells an agent to collect (sent signed with
// check-in replies).
type AgentConfig struct {
	MetricsIntervalS int              `json:"metricsIntervalSeconds"`
	Logs             string           `json:"logs"` // all, errors, off
	Sources          []AgentLogSource `json:"sources"`
	AllowPaths       []string         `json:"allowPaths"`
	Redact           bool             `json:"redact"`
	Scrapes          []AgentScrapeJob `json:"scrapes"`
	// SNMP are the devices it reads, with their secrets.
	SNMP []snmp.Device `json:"snmp,omitempty"`
	// The host collectors (hostcollect.go); absent when none are on.
	Host           []agentprotocol.HostCollect `json:"host,omitempty"`
	HostCPUPercent int                         `json:"hostCpuPercent,omitempty"`
	CertPaths      []string                    `json:"certPaths,omitempty"`
}

// eventChannelRe is a Windows Event Log channel's name.
var eventChannelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._()/-]{0,254}$`)

// AgentLogSource is a log source on a server.
type AgentLogSource struct {
	Kind  string   `json:"kind"` // journald, file, containers, eventlog
	Units []string `json:"units,omitempty"`
	// Channels are the Windows Event Log's; none is System and Application.
	Channels []string `json:"channels,omitempty"`
	Paths    []string `json:"paths,omitempty"`
	Labels   []string `json:"labels,omitempty"` // container label filters k=v
	Mode     string   `json:"mode,omitempty"`   // overrides the server's mode
	Pattern  string   `json:"multilineStart,omitempty"`
}

// AgentScrapeJob is a scrape an agent runs on its own network.
type AgentScrapeJob struct {
	Job      string   `json:"job"`
	Targets  []string `json:"targets"`
	Path     string   `json:"path"`
	Scheme   string   `json:"scheme"`
	Interval int      `json:"intervalSeconds"`
}

// forbiddenPaths may never be read by agent log collection, whoever asks:
// secret stores, root's home, the agent's own state, and Docker's container
// directories, whose config.v2.json holds every container's environment
// (Security 18; container logs come from the containers source instead).
var forbiddenPaths = []string{"/etc/shadow", "/etc/gshadow", "/root", "/home/*/.ssh", "/home/*/.docker", "/etc/ssl/private", "/etc/docker", "/var/lib/docker/containers", "/run/secrets",
	"/var/lib/wemanageit", "/var/lib/wemanageit-agent", "/etc/wemanageit", "/proc", "/sys"}

// defaultAllowPaths is where log files may be read when a server's settings
// name no allowed paths, and what a server's writers may allow themselves;
// other paths need an administrator (Security 18).
var defaultAllowPaths = []string{"/var/log"}

// writerMayAllow reports whether p is inside the default allowlist, which
// a server's writers may allow without an administrator.
func writerMayAllow(p string) bool { return pathAllowed(p, defaultAllowPaths) }

func forbiddenPath(p string) bool {
	p = "/" + strings.Trim(p, "/")
	for _, f := range forbiddenPaths {
		if i := strings.Index(f, "*"); i >= 0 {
			pre, post := f[:i], f[i+1:]
			if strings.HasPrefix(p, pre) {
				rest := p[len(pre):]
				if j := strings.Index(rest, "/"); j >= 0 && (rest[j:] == post || strings.HasPrefix(rest[j:], post+"/")) {
					return true
				}
			}
		} else if p == f || strings.HasPrefix(p, f+"/") {
			return true
		}
		// A parent of a forbidden path (/, /etc) would include it.
		parent := strings.TrimRight(strings.SplitN(f, "*", 2)[0], "/") + "/"
		if strings.HasPrefix(parent, strings.TrimRight(p, "/")+"/") {
			return true
		}
	}
	return false
}

// pathAllowed: not forbidden, and under one of the allowed directories.
func pathAllowed(p string, allow []string) bool {
	if strings.Contains(p, "..") || !strings.HasPrefix(p, "/") {
		return false
	}
	for _, a := range allow {
		a = strings.TrimRight(a, "/")
		if (p == a || strings.HasPrefix(p, a+"/")) && !forbiddenPath(a) && !forbiddenPath(p) {
			return true
		}
	}
	return false
}

// AgentConfigFor returns the collection settings for a server.
func (m *Module) AgentConfigFor(ctx context.Context, environmentID string) AgentConfig {
	s := m.Current()
	cfg := AgentConfig{MetricsIntervalS: s.interval(), Logs: s.AgentLogs, Redact: true}
	if !s.Enabled {
		cfg.Logs, cfg.MetricsIntervalS = "off", 0
		return cfg
	}
	var sourcesRaw []byte
	err := m.DB.QueryRow(ctx, `SELECT mode, sources, allow_paths, redact, metrics_interval_s FROM obs_agent_logs WHERE environment_id::text=$1`, environmentID).
		Scan(&cfg.Logs, &sourcesRaw, &cfg.AllowPaths, &cfg.Redact, &cfg.MetricsIntervalS)
	if cfg.MetricsIntervalS <= 0 {
		// 0 follows the instance default.
		cfg.MetricsIntervalS = s.interval()
	}
	if err == nil {
		_ = json.Unmarshal(sourcesRaw, &cfg.Sources)
	} else {
		// Default: containers and the journal, errors only (decision 11).
		cfg.Sources = []AgentLogSource{{Kind: "containers"}, {Kind: "journald"}}
	}
	if len(cfg.AllowPaths) == 0 {
		cfg.AllowPaths = defaultAllowPaths
	}
	cfg.Scrapes = m.agentScrapes(ctx, environmentID)
	cfg.SNMP = m.agentDevices(ctx, environmentID)
	m.addHostCollectors(ctx, environmentID, &cfg)
	return cfg
}

// AgentLogSettings are a server's log collection settings.
type AgentLogSettings struct {
	EnvironmentID string           `json:"environmentId"`
	Name          string           `json:"name"`
	Mode          string           `json:"mode"`
	Sources       []AgentLogSource `json:"sources"`
	AllowPaths    []string         `json:"allowPaths"`
	Redact        bool             `json:"redact"`
	// MetricsIntervalS is the server's own interval; 0 follows the instance
	// default, and EffectiveIntervalS is what the agent uses.
	MetricsIntervalS   int  `json:"metricsIntervalSeconds"`
	EffectiveIntervalS int  `json:"effectiveIntervalSeconds"`
	Default            bool `json:"default"`
	// ActiveSeries counts the server's agent series seen in the last hour,
	// for the samples-per-second estimate beside the interval.
	ActiveSeries int64 `json:"activeSeries"`
	Version      int   `json:"version"`
}

func (m *Module) listAgentLogs(w http.ResponseWriter, r *http.Request) {
	series := m.activeSeriesBy(r.Context(), "agent")
	rows, err := m.DB.Query(r.Context(), `SELECT e.id::text, e.name, coalesce(l.mode,''), coalesce(l.sources,'[]'), coalesce(l.allow_paths,'{}'),
		coalesce(l.redact,true), coalesce(l.metrics_interval_s,0), l.environment_id IS NULL, coalesce(l.version,0)
		FROM environments e LEFT JOIN obs_agent_logs l ON l.environment_id=e.id ORDER BY e.name`)
	if err != nil {
		platform.Error(w, 500, "Servers could not be read")
		return
	}
	defer rows.Close()
	reach := platform.Reaching(r, "read")
	cur := m.Current()
	def := cur.AgentLogs
	out := []AgentLogSettings{}
	for rows.Next() {
		var a AgentLogSettings
		var src []byte
		if err := rows.Scan(&a.EnvironmentID, &a.Name, &a.Mode, &src, &a.AllowPaths, &a.Redact, &a.MetricsIntervalS, &a.Default, &a.Version); err != nil {
			continue
		}
		if !reach("server", a.EnvironmentID) {
			continue
		}
		a.EffectiveIntervalS = a.MetricsIntervalS
		if a.EffectiveIntervalS <= 0 {
			a.EffectiveIntervalS = cur.interval()
		}
		a.ActiveSeries = series[a.EnvironmentID]
		_ = json.Unmarshal(src, &a.Sources)
		if a.Default {
			a.Mode = def
			a.Sources = []AgentLogSource{{Kind: "containers"}, {Kind: "journald"}}
		}
		out = append(out, a)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) putAgentLogs(w http.ResponseWriter, r *http.Request) {
	env := r.PathValue("environmentId")
	if _, err := uuid.Parse(env); err != nil {
		platform.Error(w, 404, "Server not found")
		return
	}
	if !isAdmin(r) && !platform.Reaching(r, "write")("server", env) {
		platform.Error(w, 403, "You need write access to this server")
		return
	}
	var in AgentLogSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	switch in.Mode {
	case "all", "errors", "off":
	default:
		platform.Error(w, 400, "mode: all, errors or off")
		return
	}
	// 0 follows the instance default (Telemetry Storage, Live Data).
	if in.MetricsIntervalS != 0 && (in.MetricsIntervalS < minCollectSeconds || in.MetricsIntervalS > maxCollectSeconds) {
		platform.Error(w, 400, "metricsIntervalSeconds: 0 for the default, or 5 to 300")
		return
	}
	// Paths outside /var/log need an administrator: a server's writers could
	// otherwise have the root agent ship any host file to Core. Paths an
	// administrator allowed earlier may stay.
	if in.AllowPaths == nil {
		in.AllowPaths = []string{}
	}
	var stored []string
	var storedSources []byte
	_ = m.DB.QueryRow(r.Context(), `SELECT allow_paths, sources FROM obs_agent_logs WHERE environment_id=$1`, env).Scan(&stored, &storedSources)
	allowed := []string{"System", "Application", "Setup"}
	var was []AgentLogSource
	_ = json.Unmarshal(storedSources, &was)
	for _, s := range was {
		allowed = append(allowed, s.Channels...)
	}
	for _, p := range in.AllowPaths {
		if !isAdmin(r) && !writerMayAllow(p) && !slices.Contains(stored, p) {
			platform.Error(w, 403, "allowPaths: only an administrator may allow paths outside /var/log ("+p+")")
			return
		}
		if !strings.HasPrefix(p, "/") || strings.Contains(p, "..") {
			platform.Error(w, 400, "allowPaths: absolute paths without ..")
			return
		}
		if !pathAllowed(p, []string{p}) {
			platform.Error(w, 400, "allowPaths: "+p+" is never readable by log collection")
			return
		}
	}
	for _, s := range in.Sources {
		switch s.Kind {
		case "journald", "containers":
		case "eventlog":
			if len(s.Channels) > 64 {
				platform.Error(w, 400, "sources: at most 64 channels")
				return
			}
			for _, ch := range s.Channels {
				if !eventChannelRe.MatchString(ch) {
					platform.Error(w, 400, "sources: "+ch+" is not a Windows Event Log channel, such as Security")
					return
				}
				// Security and the applications' own logs tell more than a
				// server's writers may see on it.
				if !isAdmin(r) && !slices.ContainsFunc(allowed, func(a string) bool { return strings.EqualFold(a, ch) }) {
					platform.Error(w, 403, "sources: only an administrator may add the Windows Event Log channel "+ch)
					return
				}
			}
		case "file":
			allow := in.AllowPaths
			if len(allow) == 0 {
				allow = defaultAllowPaths
			}
			for _, p := range s.Paths {
				if !pathAllowed(p, allow) {
					platform.Error(w, 400, "sources: "+p+" is outside the allowed paths")
					return
				}
			}
		default:
			platform.Error(w, 400, "sources: kind is journald, file, containers or eventlog")
			return
		}
	}
	src, _ := json.Marshal(in.Sources)
	ct, err := m.DB.Exec(r.Context(), `INSERT INTO obs_agent_logs(environment_id, mode, sources, allow_paths, redact, metrics_interval_s, updated_by)
		VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (environment_id) DO UPDATE SET mode=excluded.mode, sources=excluded.sources, allow_paths=excluded.allow_paths,
		redact=excluded.redact, metrics_interval_s=excluded.metrics_interval_s, updated_by=excluded.updated_by, updated_at=now(), version=obs_agent_logs.version+1
		WHERE obs_agent_logs.version=$8`, env, in.Mode, src, in.AllowPaths, in.Redact, in.MetricsIntervalS, user(r).Username, in.Version)
	if err != nil {
		platform.Error(w, 400, "The settings could not be saved")
		return
	}
	if ct.RowsAffected() == 0 {
		platform.Error(w, 409, "The settings changed elsewhere; reload and try again")
		return
	}
	m.audit(r, "observability.agent_logs.update", "server:"+env, "success", map[string]any{"mode": in.Mode, "sources": len(in.Sources), "redact": in.Redact})
	if m.PushAgentConfig != nil {
		_ = m.PushAgentConfig(r.Context(), env)
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) listTokens(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text, name, prefix, signals, coalesce(environment_id::text,''), coalesce(workspace_id::text,''), fixed_labels,
		series_limit, bytes_per_s, created_by, created_at, last_used_at, expires_at, revoked_at, managed_by FROM obs_ingest_tokens ORDER BY created_at DESC`)
	if err != nil {
		platform.Error(w, 500, "Tokens could not be read")
		return
	}
	defer rows.Close()
	out := []IngestToken{}
	for rows.Next() {
		var t IngestToken
		var labels []byte
		if err := rows.Scan(&t.ID, &t.Name, &t.Prefix, &t.Signals, &t.EnvironmentID, &t.WorkspaceID, &labels, &t.SeriesLimit, &t.BytesPerS, &t.CreatedBy, &t.CreatedAt,
			&t.LastUsedAt, &t.ExpiresAt, &t.RevokedAt, &t.ManagedBy); err == nil {
			_ = json.Unmarshal(labels, &t.FixedLabels)
			out = append(out, t)
		}
	}
	platform.JSON(w, 200, out)
}

// TokenInput creates an ingest token.
type TokenInput struct {
	Name          string            `json:"name"`
	Signals       []string          `json:"signals"`
	EnvironmentID string            `json:"environmentId"`
	WorkspaceID   string            `json:"workspaceId"`
	FixedLabels   map[string]string `json:"fixedLabels"`
	SeriesLimit   int               `json:"seriesLimit"`
	BytesPerS     int               `json:"bytesPerSecond"`
	ExpiresInDays int               `json:"expiresInDays"`
}

func (m *Module) createToken(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var in TokenInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		platform.Error(w, 400, "name: 1–80 characters")
		return
	}
	if len(in.Signals) == 0 {
		platform.Error(w, 400, "signals: at least one of metrics, logs, traces, profiles")
		return
	}
	for _, s := range in.Signals {
		if s != "metrics" && s != "logs" && s != "traces" && s != "profiles" {
			platform.Error(w, 400, "signals: metrics, logs, traces or profiles")
			return
		}
	}
	for k := range in.FixedLabels {
		if model.Reserved(k) || !labelName(k) {
			platform.Error(w, 400, "fixedLabels: "+k+" is not a label you can set")
			return
		}
	}
	if !m.stepUp(w, r) {
		return
	}
	tok, d := newToken()
	id := uuid.NewString()
	labels, _ := json.Marshal(in.FixedLabels)
	var expires *time.Time
	if in.ExpiresInDays > 0 {
		t := time.Now().AddDate(0, 0, in.ExpiresInDays)
		expires = &t
	}
	_, err := m.DB.Exec(r.Context(), `INSERT INTO obs_ingest_tokens(id,name,digest,prefix,signals,environment_id,workspace_id,fixed_labels,series_limit,bytes_per_s,created_by,expires_at)
		VALUES($1,$2,$3,$4,$5,nullif($6,'')::uuid,nullif($7,'')::uuid,$8,$9,$10,$11,$12)`,
		id, in.Name, d, tok[:len(tokenPrefix)+4], in.Signals, in.EnvironmentID, in.WorkspaceID, labels, in.SeriesLimit, in.BytesPerS, user(r).Username, expires)
	if err != nil {
		platform.Error(w, 400, "The token could not be created (check the server and workspace)")
		return
	}
	m.audit(r, "observability.ingest_token.create", "ingest-token:"+id, "success", map[string]any{"name": in.Name, "signals": in.Signals, "environmentId": in.EnvironmentID})
	platform.JSON(w, 201, map[string]string{"id": id, "token": tok})
}

func labelName(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for i, c := range s {
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return !strings.HasPrefix(s, "__")
}

func (m *Module) revokeToken(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	ct, err := m.DB.Exec(r.Context(), `UPDATE obs_ingest_tokens SET revoked_at=now() WHERE id::text=$1 AND revoked_at IS NULL`, r.PathValue("id"))
	if err != nil || ct.RowsAffected() == 0 {
		platform.Error(w, 404, "Token not found")
		return
	}
	m.tokens.forget()
	m.audit(r, "observability.ingest_token.revoke", "ingest-token:"+r.PathValue("id"), "success", nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) ingestStats(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	type src struct {
		Source string `json:"source"`
		Series int64  `json:"series"`
	}
	rows, err := m.Store.DB.Query(r.Context(), `SELECT coalesce(labels->>'wmi_source',''), count(*) FROM obs_series WHERE last_seen > now() - interval '1 hour' GROUP BY 1 ORDER BY 2 DESC`)
	if err != nil {
		platform.Error(w, 500, "Statistics could not be read")
		return
	}
	defer rows.Close()
	var bySource []src
	for rows.Next() {
		var s src
		if rows.Scan(&s.Source, &s.Series) == nil {
			bySource = append(bySource, s)
		}
	}
	// Push protocols: accepted and rejected by protocol since Core started.
	protocolOf := map[string]string{}
	if rows, err := m.DB.Query(r.Context(), `SELECT id::text, protocol FROM obs_ingest_sources`); err == nil {
		for rows.Next() {
			var id, p string
			if rows.Scan(&id, &p) == nil {
				protocolOf[id] = p
			}
		}
		rows.Close()
	}
	platform.JSON(w, 200, map[string]any{"counters": m.Stats(), "bySource": bySource, "pushes": m.pushes.totals(protocolOf)})
}

var errDisabled = errors.New("observability is turned off")

var _ = fmt.Sprint

// offeredTo reports whether the server is offered to the tenant owner
// (shared, or dedicated to it): only then can a container on it be that
// tenant's (TN5).
func (m *Module) offeredTo(ctx context.Context, environmentID, owner string) bool {
	if m.DB == nil {
		return false
	}
	var ok bool
	err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT EXISTS(SELECT 1 FROM tenant_nodes n JOIN tenants t ON t.id=$2::bigint
		WHERE n.environment_id::text=$1 AND t.id<>1 AND (n.mode='shared' OR (n.mode='dedicated' AND n.tenant_id=$2::bigint)))`, environmentID, owner).Scan(&ok)
	return err == nil && ok
}
