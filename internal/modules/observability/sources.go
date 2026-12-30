package observability

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
)

// Ingest sources: one definition shared by every push protocol beyond OTLP
// and remote write. A source binds a protocol to an ingest token (which
// sets the server or workspace and fixed labels), and adds its own
// mapping, relabelling and limits. Pushes with a token that has no source
// for the protocol use the defaults; an HTTP endpoint always needs one,
// because its URL and mapping are the source. StatsD and Graphite sources
// are listener definitions for the Alloy Gateway add-on, which receives
// those protocols; Core never opens raw UDP or TCP listeners.

// Protocols with their signal (http: chosen per endpoint; datadog: both).
var pushProtocols = map[string]string{
	"loki": "logs", "influx": "metrics", "elastic": "logs", "datadog": "", "http": "", "statsd": "metrics", "graphite": "metrics",
}

// listenerProtocols run in the gateway, not in Core.
func listenerProtocol(p string) bool { return p == "statsd" || p == "graphite" }

// SourceConfig holds the protocol-specific settings.
type SourceConfig struct {
	// InfluxDB line protocol.
	Counters     []string `json:"counters,omitempty"`
	BoolAsNumber bool     `json:"boolAsNumber,omitempty"`
	// Generic HTTP endpoint.
	Mapping *ingest.Mapping `json:"mapping,omitempty"`
	// StatsD and Graphite listeners.
	Templates    []ingest.Template `json:"templates,omitempty"`
	FlushSeconds int               `json:"flushSeconds,omitempty"`
	Quantiles    []float64         `json:"quantiles,omitempty"`
	// Elasticsearch bulk: the index label when an action names none.
	Index string `json:"index,omitempty"`
}

// IngestSource is a push source as the Ingestion page shows it.
type IngestSource struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Signal   string `json:"signal"`
	// Slug is an HTTP endpoint's path: /ingest/v1/http/<slug>.
	Slug        string                 `json:"slug,omitempty"`
	TokenID     string                 `json:"tokenId"`
	TokenName   string                 `json:"tokenName"`
	TokenPrefix string                 `json:"tokenPrefix"`
	TokenActive bool                   `json:"tokenActive"`
	Environment string                 `json:"environmentId"`
	Workspace   string                 `json:"workspaceId"`
	Enabled     bool                   `json:"enabled"`
	Config      SourceConfig           `json:"config"`
	Relabel     []ingest.RelabelConfig `json:"relabel"`
	MaxBody     int                    `json:"maxBodyBytes"`
	BytesPerS   int                    `json:"bytesPerSecond"`
	Signing     bool                   `json:"signingSecret"`
	CreatedBy   string                 `json:"createdBy"`
	CreatedAt   time.Time              `json:"createdAt"`
	UpdatedAt   time.Time              `json:"updatedAt"`
	Version     int                    `json:"version"`
	Stats       PushStats              `json:"stats"`
	Gateways    []string               `json:"gateways,omitempty"`
	LastUsedAt  *time.Time             `json:"lastUsedAt"`
	signingSeal string
}

// PushStats are a source's counters since Core started.
type PushStats struct {
	Requests int64              `json:"requests"`
	Accepted int64              `json:"accepted"`
	Rejected int64              `json:"rejected"`
	Dropped  int64              `json:"dropped"`
	LastAt   *time.Time         `json:"lastAt"`
	Recent   []ingest.Rejection `json:"recent"`
}

// pushCounters keeps PushStats by source ID, and by protocol for pushes
// without a source.
type pushCounters struct {
	mu sync.Mutex
	by map[string]*PushStats
}

func (c *pushCounters) record(key string, rep ingest.PushReport) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.by == nil {
		c.by = map[string]*PushStats{}
	}
	s := c.by[key]
	if s == nil {
		s = &PushStats{}
		c.by[key] = s
	}
	now := time.Now()
	s.Requests++
	s.Accepted += int64(rep.Accepted)
	s.Rejected += int64(rep.Rejected)
	for _, n := range rep.Dropped {
		s.Dropped += int64(n)
	}
	s.LastAt = &now
	for _, x := range rep.Rejections {
		s.Recent = append(s.Recent, x)
	}
	if n := len(s.Recent); n > 10 {
		s.Recent = append([]ingest.Rejection(nil), s.Recent[n-10:]...)
	}
}

func (c *pushCounters) get(key string) PushStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.by[key]; s != nil {
		out := *s
		out.Recent = append([]ingest.Rejection{}, s.Recent...)
		return out
	}
	return PushStats{Recent: []ingest.Rejection{}}
}

// totals sums the counters by protocol, for the Stats tab.
func (c *pushCounters) totals(protocolOf map[string]string) map[string]PushStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]PushStats{}
	for k, s := range c.by {
		p := k
		if strings.HasPrefix(k, "src:") {
			p = protocolOf[strings.TrimPrefix(k, "src:")]
			if p == "" {
				continue
			}
		}
		t := out[p]
		t.Requests += s.Requests
		t.Accepted += s.Accepted
		t.Rejected += s.Rejected
		t.Dropped += s.Dropped
		if s.LastAt != nil && (t.LastAt == nil || s.LastAt.After(*t.LastAt)) {
			t.LastAt = s.LastAt
		}
		out[p] = t
	}
	return out
}

// sourceCache remembers source lookups for 5 s, like tokens.
type sourceCache struct {
	mu sync.Mutex
	at map[string]time.Time
	by map[string]*IngestSource
}

func (c *sourceCache) forget() {
	c.mu.Lock()
	c.at, c.by = nil, nil
	c.mu.Unlock()
}

const sourceColumns = `s.id::text, s.name, s.protocol, coalesce(s.slug,''), coalesce(s.token_id::text,''), coalesce(t.name,''), coalesce(t.prefix,''),
	coalesce(t.revoked_at IS NULL AND (t.expires_at IS NULL OR t.expires_at > now()), false), coalesce(t.environment_id::text,''), coalesce(t.workspace_id::text,''),
	s.enabled, s.config, s.relabel, s.max_body_bytes, s.bytes_per_s, s.signing_secret, s.created_by, s.created_at, s.updated_at, s.version, t.last_used_at`

type rowScanner interface{ Scan(...any) error }

func scanSource(row rowScanner) (*IngestSource, error) {
	var s IngestSource
	var cfg, relabel []byte
	if err := row.Scan(&s.ID, &s.Name, &s.Protocol, &s.Slug, &s.TokenID, &s.TokenName, &s.TokenPrefix, &s.TokenActive, &s.Environment, &s.Workspace,
		&s.Enabled, &cfg, &relabel, &s.MaxBody, &s.BytesPerS, &s.signingSeal, &s.CreatedBy, &s.CreatedAt, &s.UpdatedAt, &s.Version, &s.LastUsedAt); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(cfg, &s.Config)
	_ = json.Unmarshal(relabel, &s.Relabel)
	if s.Relabel == nil {
		s.Relabel = []ingest.RelabelConfig{}
	}
	s.Signing = s.signingSeal != ""
	s.Signal = pushProtocols[s.Protocol]
	if s.Protocol == "http" && s.Config.Mapping != nil {
		s.Signal = s.Config.Mapping.Signal
	}
	return &s, nil
}

// sourceFor finds the source for a token and protocol, or for an HTTP
// endpoint's slug (token ""), through the cache. nil when there is none.
func (m *Module) sourceFor(ctx context.Context, tokenID, protocol, slug string) *IngestSource {
	key := tokenID + "/" + protocol + "/" + slug
	c := &m.sources
	c.mu.Lock()
	if s, ok := c.by[key]; ok && time.Since(c.at[key]) < 5*time.Second {
		c.mu.Unlock()
		return s
	}
	c.mu.Unlock()
	var row rowScanner
	if slug != "" {
		row = m.DB.QueryRow(ctx, `SELECT `+sourceColumns+` FROM obs_ingest_sources s LEFT JOIN obs_ingest_tokens t ON t.id=s.token_id WHERE s.protocol='http' AND s.slug=$1`, slug)
	} else {
		row = m.DB.QueryRow(ctx, `SELECT `+sourceColumns+` FROM obs_ingest_sources s LEFT JOIN obs_ingest_tokens t ON t.id=s.token_id WHERE s.token_id::text=$1 AND s.protocol=$2`, tokenID, protocol)
	}
	s, err := scanSource(row)
	if err != nil {
		s = nil
	}
	c.put(key, s)
	return s
}

// maxCachedSources bounds the source cache: lookups of endpoints that do
// not exist are cached too, and anyone can ask for those.
const maxCachedSources = 1024

func (c *sourceCache) put(key string, s *IngestSource) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.by == nil || len(c.by) >= maxCachedSources {
		c.by, c.at = map[string]*IngestSource{}, map[string]time.Time{}
	}
	c.by[key], c.at[key] = s, time.Now()
}

// listenerSource is the listener definition a gateway's listener token
// was issued for ("listener:<source>@<deployment>"), or nil.
func (m *Module) listenerSource(ctx context.Context, t *IngestToken) *IngestSource {
	rest, ok := strings.CutPrefix(t.ManagedBy, "listener:")
	if !ok {
		return nil
	}
	id, _, _ := strings.Cut(rest, "@")
	key := "listener/" + id
	c := &m.sources
	c.mu.Lock()
	if s, ok := c.by[key]; ok && time.Since(c.at[key]) < 5*time.Second {
		c.mu.Unlock()
		return s
	}
	c.mu.Unlock()
	s, err := scanSource(m.DB.QueryRow(ctx, `SELECT `+sourceColumns+` FROM obs_ingest_sources s LEFT JOIN obs_ingest_tokens t ON t.id=s.token_id WHERE s.id::text=$1`, id))
	if err != nil {
		// The definition is gone: refuse rather than store unscoped.
		s = &IngestSource{ID: id, Protocol: "statsd"}
	}
	c.put(key, s)
	return s
}

// tokenByID reads a live token's scope by its ID (for signed webhooks and
// test data, where Core never sees the token's value).
func (m *Module) tokenByID(ctx context.Context, id string) (*IngestToken, error) {
	var t IngestToken
	var labels []byte
	var env, ws *string
	err := m.DB.QueryRow(ctx, `SELECT id::text, name, prefix, signals, environment_id::text, workspace_id::text, fixed_labels, series_limit, bytes_per_s, managed_by, expires_at
		FROM obs_ingest_tokens WHERE id::text=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())`, id).
		Scan(&t.ID, &t.Name, &t.Prefix, &t.Signals, &env, &ws, &labels, &t.SeriesLimit, &t.BytesPerS, &t.ManagedBy, &t.ExpiresAt)
	if err != nil {
		return nil, err
	}
	if env != nil {
		t.EnvironmentID = *env
	}
	if ws != nil {
		t.WorkspaceID = *ws
	}
	_ = json.Unmarshal(labels, &t.FixedLabels)
	return &t, nil
}

func (m *Module) registerSources(private *http.ServeMux) {
	private.HandleFunc("GET /api/observe/ingest-sources", m.listIngestSources)
	private.HandleFunc("POST /api/observe/ingest-sources", m.createIngestSource)
	private.HandleFunc("PUT /api/observe/ingest-sources/{id}", m.updateIngestSource)
	private.HandleFunc("DELETE /api/observe/ingest-sources/{id}", m.deleteIngestSource)
	private.HandleFunc("POST /api/observe/ingest-sources/preview", m.previewSource)
	private.HandleFunc("POST /api/observe/ingest-sources/{id}/test", m.testIngestSource)
	private.HandleFunc("POST /api/observe/write", m.automationWrite)
}

// SourcesView is the Push Sources tab.
type SourcesView struct {
	// Core is the address senders use.
	Core      string                   `json:"core"`
	Sources   []*IngestSource          `json:"sources"`
	Templates []ingest.MappingTemplate `json:"templates"`
	// Unbound counts pushes by protocol with a token that has no source.
	Unbound map[string]PushStats `json:"unbound"`
}

func (m *Module) listIngestSources(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT `+sourceColumns+` FROM obs_ingest_sources s LEFT JOIN obs_ingest_tokens t ON t.id=s.token_id ORDER BY s.name`)
	if err != nil {
		platform.Error(w, 500, "Sources could not be read")
		return
	}
	out := SourcesView{Core: m.coreURL(ctx), Sources: []*IngestSource{}, Templates: ingest.MappingTemplates, Unbound: map[string]PushStats{}}
	for rows.Next() {
		if s, err := scanSource(rows); err == nil {
			s.Stats = m.pushes.get("src:" + s.ID)
			out.Sources = append(out.Sources, s)
		}
	}
	rows.Close()
	// Which installed gateways run each listener.
	var gws []CollectorState
	for _, s := range out.Sources {
		if listenerProtocol(s.Protocol) {
			if gws == nil {
				gws = m.collectorStates(ctx)
			}
			for _, g := range gws {
				if strings.EqualFold(g.Values[listenerParam(s.Protocol)], s.Name) {
					s.Gateways = append(s.Gateways, g.Name+" ("+g.Status+")")
				}
			}
		}
	}
	for p := range pushProtocols {
		if st := m.pushes.get(p); st.Requests > 0 {
			out.Unbound[p] = st
		}
	}
	platform.JSON(w, 200, out)
}

// listenerParam is the gateway setting that names a listener definition.
func listenerParam(protocol string) string {
	if protocol == "statsd" {
		return "STATSD_LISTENER"
	}
	return "GRAPHITE_LISTENER"
}

// SourceInput creates or updates a source.
type SourceInput struct {
	Name     string                 `json:"name"`
	Protocol string                 `json:"protocol"`
	Slug     string                 `json:"slug"`
	TokenID  string                 `json:"tokenId"`
	Enabled  *bool                  `json:"enabled"`
	Config   SourceConfig           `json:"config"`
	Relabel  []ingest.RelabelConfig `json:"relabel"`
	MaxBody  int                    `json:"maxBodyBytes"`
	BytesPS  int                    `json:"bytesPerSecond"`
	// SigningSecret checks X-Hub-Signature-256 on an HTTP endpoint (for
	// senders that sign instead of sending a token). "" keeps it on update;
	// ClearSigning removes it.
	SigningSecret string `json:"signingSecret"`
	ClearSigning  bool   `json:"clearSigningSecret"`
	// NewToken creates a token for the source (scope from these fields)
	// instead of naming one.
	NewToken *TokenInput `json:"newToken"`
	Version  int         `json:"version"`
}

var slugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)

func (in *SourceInput) check() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		return errors.New("name: 1–80 characters")
	}
	if _, ok := pushProtocols[in.Protocol]; !ok {
		return errors.New("protocol: loki, influx, elastic, datadog, http, statsd or graphite")
	}
	if in.MaxBody < 0 || in.MaxBody > maxIngestBody {
		return errors.New("maxBodyBytes: 0 for the default (16 MiB), or up to 16 MiB")
	}
	if in.BytesPS < 0 {
		return errors.New("bytesPerSecond: 0 for no limit, or more")
	}
	if err := ingest.ValidateRelabel(in.Relabel); err != nil {
		return errors.New("relabel: " + err.Error())
	}
	c := &in.Config
	switch in.Protocol {
	case "http":
		if !slugRE.MatchString(in.Slug) {
			return errors.New("slug: 2–63 lower-case letters, digits and dashes")
		}
		if c.Mapping == nil {
			return errors.New("config.mapping: an HTTP endpoint needs a mapping")
		}
		if err := c.Mapping.Check(); err != nil {
			return errors.New("config.mapping: " + err.Error())
		}
	case "influx":
		if err := (ingest.InfluxRules{Counters: c.Counters}).Check(); err != nil {
			return err
		}
	case "statsd", "graphite":
		if err := ingest.CheckTemplates(c.Templates); err != nil {
			return err
		}
		if c.FlushSeconds == 0 {
			c.FlushSeconds = 15
		}
		if c.FlushSeconds < 5 || c.FlushSeconds > 300 {
			return errors.New("config.flushSeconds: 5 to 300")
		}
		if in.Protocol == "statsd" {
			if len(c.Quantiles) == 0 {
				c.Quantiles = ingest.DefaultQuantiles
			}
			if len(c.Quantiles) > 10 {
				return errors.New("config.quantiles: at most 10")
			}
			for _, q := range c.Quantiles {
				if q <= 0 || q >= 1 {
					return errors.New("config.quantiles: each between 0 and 1")
				}
			}
		} else {
			c.Quantiles = nil
		}
	case "elastic":
		if c.Index != "" && !labelValueOK(c.Index) {
			return errors.New("config.index: up to 128 characters")
		}
	}
	if in.Protocol != "http" {
		in.Slug = ""
		in.SigningSecret, c.Mapping = "", nil
	}
	if !listenerProtocol(in.Protocol) {
		c.Templates, c.FlushSeconds, c.Quantiles = nil, 0, nil
	}
	if in.Protocol != "influx" {
		c.Counters, c.BoolAsNumber = nil, false
	}
	if in.Protocol != "elastic" {
		c.Index = ""
	}
	if len(in.SigningSecret) > 256 {
		return errors.New("signingSecret: up to 256 characters")
	}
	return nil
}

func labelValueOK(s string) bool { return len(s) <= 128 && !strings.ContainsAny(s, "\n\r") }

// checkToken makes sure the token exists, may send the source's signal,
// and, for listeners, is bound to one server or workspace.
func (m *Module) checkSourceToken(ctx context.Context, in SourceInput, signal string) error {
	t, err := m.tokenByID(ctx, in.TokenID)
	if err != nil {
		return errors.New("tokenId: choose a live ingest token")
	}
	if signal != "" && !containsStr(t.Signals, signal) {
		return errors.New("tokenId: the token may not send " + signal)
	}
	if listenerProtocol(in.Protocol) && t.EnvironmentID == "" && t.WorkspaceID == "" {
		return errors.New("tokenId: a listener's token must be bound to a server or a workspace")
	}
	return nil
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func signalOf(in SourceInput) string {
	if in.Protocol == "http" && in.Config.Mapping != nil {
		return in.Config.Mapping.Signal
	}
	return pushProtocols[in.Protocol]
}

func (m *Module) createIngestSource(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var in SourceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	id := uuid.NewString()
	var token string
	if in.NewToken != nil {
		// A token of the source's own: the same rules and step-up as on the
		// Tokens tab.
		nt := *in.NewToken
		nt.Name = strings.TrimSpace(nt.Name)
		if nt.Name == "" {
			nt.Name = in.Name
		}
		nt.Signals = []string{signalOf(in)}
		for k := range nt.FixedLabels {
			if model.Reserved(k) || !labelName(k) {
				platform.Error(w, 400, "newToken.fixedLabels: "+k+" is not a label you can set")
				return
			}
		}
		if listenerProtocol(in.Protocol) && nt.EnvironmentID == "" && nt.WorkspaceID == "" {
			platform.Error(w, 400, "newToken: a listener's token must be bound to a server or a workspace")
			return
		}
		if !m.stepUp(w, r) {
			return
		}
		tok, d := newToken()
		tid := uuid.NewString()
		labels, _ := json.Marshal(nt.FixedLabels)
		var expires *time.Time
		if nt.ExpiresInDays > 0 {
			t := time.Now().AddDate(0, 0, nt.ExpiresInDays)
			expires = &t
		}
		if _, err := m.DB.Exec(ctx, `INSERT INTO obs_ingest_tokens(id,name,digest,prefix,signals,environment_id,workspace_id,fixed_labels,series_limit,bytes_per_s,created_by,expires_at)
			VALUES($1,$2,$3,$4,$5,nullif($6,'')::uuid,nullif($7,'')::uuid,$8,$9,$10,$11,$12)`,
			tid, nt.Name, d, tok[:len(tokenPrefix)+4], nt.Signals, nt.EnvironmentID, nt.WorkspaceID, labels, nt.SeriesLimit, nt.BytesPerS, user(r).Username, expires); err != nil {
			platform.Error(w, 400, "The token could not be created (check the server and workspace)")
			return
		}
		m.audit(r, "observability.ingest_token.create", "ingest-token:"+tid, "success", map[string]any{"name": nt.Name, "signals": nt.Signals, "source": in.Name})
		in.TokenID, token = tid, tok
	} else if err := m.checkSourceToken(ctx, in, signalOf(in)); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	// Listeners stay off until turned on: they accept unauthenticated
	// traffic at the gateway.
	if listenerProtocol(in.Protocol) && in.Enabled == nil {
		enabled = false
	}
	cfg, _ := json.Marshal(in.Config)
	relabel, _ := json.Marshal(nonNilRelabel(in.Relabel))
	seal := ""
	if in.SigningSecret != "" {
		seal = m.Vault.SealFor(signingPurpose, id, in.SigningSecret)
	}
	_, err := m.DB.Exec(ctx, `INSERT INTO obs_ingest_sources(id,name,protocol,slug,token_id,enabled,config,relabel,max_body_bytes,bytes_per_s,signing_secret,created_by)
		VALUES($1,$2,$3,nullif($4,''),$5::uuid,$6,$7,$8,$9,$10,$11,$12)`, id, in.Name, in.Protocol, in.Slug, in.TokenID, enabled, cfg, relabel, in.MaxBody, in.BytesPS, seal, user(r).Username)
	if err != nil {
		if token != "" {
			_, _ = m.DB.Exec(ctx, `UPDATE obs_ingest_tokens SET revoked_at=now() WHERE id=$1`, in.TokenID)
		}
		platform.Error(w, 409, "A source with this name, path or token and protocol exists")
		return
	}
	m.sources.forget()
	m.audit(r, "observability.ingest_source.create", "ingest-source:"+id, "success", map[string]any{"name": in.Name, "protocol": in.Protocol, "enabled": enabled, "signed": seal != ""})
	m.publishNow("/observe/ingest-sources")
	s, err := scanSource(m.DB.QueryRow(ctx, `SELECT `+sourceColumns+` FROM obs_ingest_sources s LEFT JOIN obs_ingest_tokens t ON t.id=s.token_id WHERE s.id=$1`, id))
	if err != nil {
		platform.Error(w, 500, "The source was saved but could not be read")
		return
	}
	s.Stats = PushStats{Recent: []ingest.Rejection{}}
	platform.JSON(w, 201, map[string]any{"source": s, "token": token})
}

const signingPurpose = "observe.ingest-source.signing"

func nonNilRelabel(r []ingest.RelabelConfig) []ingest.RelabelConfig {
	if r == nil {
		return []ingest.RelabelConfig{}
	}
	return r
}

func (m *Module) updateIngestSource(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	id := r.PathValue("id")
	if _, err := uuid.Parse(id); err != nil {
		platform.Error(w, 404, "Source not found")
		return
	}
	var in SourceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	var protocol string
	if err := m.DB.QueryRow(ctx, `SELECT protocol FROM obs_ingest_sources WHERE id=$1`, id).Scan(&protocol); err != nil {
		platform.Error(w, 404, "Source not found")
		return
	}
	if in.Protocol != "" && in.Protocol != protocol {
		platform.Error(w, 400, "protocol: a source's protocol cannot change; add a new source")
		return
	}
	in.Protocol = protocol
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if in.NewToken != nil {
		platform.Error(w, 400, "newToken: only when adding a source")
		return
	}
	if err := m.checkSourceToken(ctx, in, signalOf(in)); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	cfg, _ := json.Marshal(in.Config)
	relabel, _ := json.Marshal(nonNilRelabel(in.Relabel))
	setSeal, seal := in.ClearSigning || in.SigningSecret != "", ""
	if in.SigningSecret != "" {
		seal = m.Vault.SealFor(signingPurpose, id, in.SigningSecret)
	}
	ct, err := m.DB.Exec(ctx, `UPDATE obs_ingest_sources SET name=$2, slug=nullif($3,''), token_id=$4::uuid, enabled=$5, config=$6, relabel=$7, max_body_bytes=$8,
		bytes_per_s=$9, signing_secret=CASE WHEN $10 THEN $11 ELSE signing_secret END, updated_at=now(), version=version+1 WHERE id=$1 AND version=$12`,
		id, in.Name, in.Slug, in.TokenID, enabled, cfg, relabel, in.MaxBody, in.BytesPS, setSeal, seal, in.Version)
	if err != nil {
		platform.Error(w, 409, "A source with this name, path or token and protocol exists")
		return
	}
	if ct.RowsAffected() == 0 {
		platform.Error(w, 409, "The source changed elsewhere; reload and try again")
		return
	}
	m.sources.forget()
	m.audit(r, "observability.ingest_source.update", "ingest-source:"+id, "success", map[string]any{"name": in.Name, "protocol": protocol, "enabled": enabled, "signingChanged": setSeal})
	m.publishNow("/observe/ingest-sources")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) deleteIngestSource(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	id := r.PathValue("id")
	var name, protocol string
	if err := m.DB.QueryRow(r.Context(), `DELETE FROM obs_ingest_sources WHERE id::text=$1 RETURNING name, protocol`, id).Scan(&name, &protocol); err != nil {
		platform.Error(w, 404, "Source not found")
		return
	}
	// A listener's gateway tokens stop working with it.
	_, _ = m.DB.Exec(r.Context(), `UPDATE obs_ingest_tokens SET revoked_at=now() WHERE managed_by LIKE $1 AND revoked_at IS NULL`, "listener:"+id+"@%")
	m.tokens.forget()
	m.sources.forget()
	m.audit(r, "observability.ingest_source.delete", "ingest-source:"+id, "success", map[string]any{"name": name, "protocol": protocol})
	m.publishNow("/observe/ingest-sources")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
