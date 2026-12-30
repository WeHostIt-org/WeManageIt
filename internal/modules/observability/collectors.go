package observability

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/collector"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/query"
)

// Collectors: the Alloy Gateway Core add-on, whose configuration and token
// Core provides at install, OTLP over gRPC at Core's address (passed to the
// gateway), and configuration for collectors people run themselves.

// CollectorState is an installed collector add-on, as the add-ons module
// reports it. Config is the configuration Core rendered (no secrets);
// Values are its shown settings.
type CollectorState struct {
	ID       string
	Name     string
	Server   string
	ServerID string
	Status   string
	Detail   string
	GRPC     string
	HTTP     string
	Config   string
	Values   map[string]string
}

// maxProvided is the most a provided parameter holds (its maxLength;
// Core's authority is checked against the same size).
const maxProvided = 16384

// maxCA is the most Core's authority may be: an ordinary parameter.
const maxCA = 4096

// gatewayLabel marks a collector's own data (syslog and its metrics).
const gatewayLabel = "collector"

func (m *Module) registerCollectors(private, public *http.ServeMux) {
	private.HandleFunc("GET /api/observe/collectors", m.listCollectors)
	private.HandleFunc("GET /api/observe/collectors/{id}/config", m.collectorConfig)
	private.HandleFunc("POST /api/observe/collectors/render", m.renderCollector)
	// OTLP over gRPC at Core's address, token-authenticated like /otlp.
	for path, signal := range grpcPaths {
		public.HandleFunc("POST "+path, m.grpcExport(signal))
	}
}

func (m *Module) coreURL(ctx context.Context) string {
	if m.CoreURL == nil {
		return ""
	}
	return strings.TrimRight(m.CoreURL(ctx), "/")
}

// coreCA is Core's own authority, when collectors must be told to trust it.
func (m *Module) coreCA(ctx context.Context, core string) string {
	if m.CoreCA == nil || !strings.HasPrefix(core, "https://") {
		return ""
	}
	return m.CoreCA(ctx)
}

// ProvisionGateway fills in an Alloy Gateway's provided parameters at
// install: the configuration Core renders, a token issued for it, and
// Core's authority. The token sends only the gateway's own data (syslog and
// its metrics), labelled with the installation's name; applications'
// OTLP keeps each sender's own token. installed binds the token to the
// deployment; failed deletes it.
func (m *Module) ProvisionGateway(ctx context.Context, name string, values map[string]string) (map[string]string, func(context.Context, string), func(context.Context), error) {
	core := m.coreURL(ctx)
	if core == "" {
		return nil, nil, nil, errors.New("Set Core's public address (Settings › Authentication) first: the gateway sends to it")
	}
	ca := m.coreCA(ctx, core)
	if len(ca) > maxCA {
		return nil, nil, nil, errors.New("Core's certificate authority is too long to hand to the gateway")
	}
	syslog := values["SYSLOG"]
	if syslog == "off" {
		syslog = ""
	}
	plan := collector.Plan{Name: name, Core: core, CA: ca != "", Signals: []string{"metrics", "logs", "traces"}, Passthrough: true, Syslog: syslog, SelfMetrics: true, Profiles: true}
	// StatsD and Graphite listeners, each from its definition (Ingestion ›
	// Push Sources), with a token of its own in the definition's scope.
	listeners, err := m.gatewayListeners(ctx, name, values, &plan)
	if err != nil {
		return nil, nil, nil, err
	}
	cfg, err := collector.Alloy(plan)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(cfg) > maxProvided {
		return nil, nil, nil, errors.New("The gateway's configuration is too long")
	}
	tok, d := newToken()
	id := uuid.NewString()
	labels, _ := json.Marshal(map[string]string{gatewayLabel: name})
	if _, err := m.DB.Exec(ctx, `INSERT INTO obs_ingest_tokens(id,name,digest,prefix,signals,fixed_labels,created_by,managed_by) VALUES($1,$2,$3,$4,$5,$6,'WeManageIt','addon:')`,
		id, "Alloy Gateway "+name, d, tok[:len(tokenPrefix)+4], []string{"metrics", "logs", "profiles", signalPprof}, labels); err != nil {
		listeners.failed(ctx)
		return nil, nil, nil, errors.New("The gateway's ingest token could not be created")
	}
	installed := func(ctx context.Context, deployment string) {
		_, _ = m.DB.Exec(ctx, `UPDATE obs_ingest_tokens SET managed_by=$2 WHERE id=$1`, id, "addon:"+deployment)
		listeners.installed(ctx, deployment)
		m.gateways.reset()
	}
	failed := func(ctx context.Context) {
		_, _ = m.DB.Exec(ctx, `DELETE FROM obs_ingest_tokens WHERE id=$1`, id)
		listeners.failed(ctx)
	}
	out := map[string]string{"ALLOY_CONFIG": cfg, "WMI_INGEST_TOKEN": tok, "CORE_CA": ca, "ALLOY_STABILITY": plan.Stability()}
	for k, v := range listeners.values {
		out[k] = v
	}
	return out, installed, failed, nil
}

// gatewayListeners holds what a gateway's listeners add at install.
type gatewayListeners struct {
	values map[string]string
	tokens []string // token IDs, managed_by "listener:<source>@" until installed
	m      *Module
}

func (g *gatewayListeners) installed(ctx context.Context, deployment string) {
	for _, id := range g.tokens {
		_, _ = g.m.DB.Exec(ctx, `UPDATE obs_ingest_tokens SET managed_by=managed_by||$2 WHERE id=$1`, id, deployment)
	}
}

func (g *gatewayListeners) failed(ctx context.Context) {
	for _, id := range g.tokens {
		_, _ = g.m.DB.Exec(ctx, `DELETE FROM obs_ingest_tokens WHERE id=$1`, id)
	}
}

// gatewayListeners resolves the gateway's StatsD and Graphite settings
// (STATSD_LISTENER, GRAPHITE_LISTENER: a listener definition's name, empty
// for off) into the plan, mapping files and tokens. A listener's token
// copies its definition's token scope (server or workspace, fixed labels,
// series limit), so the gateway never holds a token people created.
func (m *Module) gatewayListeners(ctx context.Context, gateway string, values map[string]string, plan *collector.Plan) (*gatewayListeners, error) {
	g := &gatewayListeners{m: m, values: map[string]string{
		"STATSD_MAPPING": ingest.MappingYAML(nil, ingest.DefaultQuantiles, true), "GRAPHITE_MAPPING": ingest.MappingYAML(nil, nil, false),
		// Off: the Graphite receiver listens only inside its container.
		"GRAPHITE_LISTEN": "127.0.0.1:" + strconv.Itoa(collector.GraphitePort), "WMI_STATSD_TOKEN": "", "WMI_GRAPHITE_TOKEN": "",
		// Off: the set counter listens only inside its container.
		"SETS_CONFIG": setsConfig(nil, 0, "127.0.0.1"),
	}}
	for _, protocol := range []string{"statsd", "graphite"} {
		want := strings.TrimSpace(values[listenerParam(protocol)])
		if want == "" {
			continue
		}
		src, err := scanSource(m.DB.QueryRow(ctx, `SELECT `+sourceColumns+` FROM obs_ingest_sources s LEFT JOIN obs_ingest_tokens t ON t.id=s.token_id WHERE s.protocol=$1 AND lower(s.name)=lower($2)`, protocol, want))
		if err != nil {
			g.failed(ctx)
			return nil, errors.New("No " + strings.ToUpper(protocol[:1]) + protocol[1:] + " listener is named " + strconv.Quote(want) + " (Observe › Ingestion › Push Sources)")
		}
		scope, err := m.tokenByID(ctx, src.TokenID)
		if err != nil {
			g.failed(ctx)
			return nil, errors.New("The token of listener " + strconv.Quote(src.Name) + " was revoked or has expired")
		}
		tok, d := newToken()
		id := uuid.NewString()
		labels, _ := json.Marshal(scope.FixedLabels)
		// The copy keeps the definition token's rate and expiry too, so it is
		// never broader than that token.
		if _, err := m.DB.Exec(ctx, `INSERT INTO obs_ingest_tokens(id,name,digest,prefix,signals,environment_id,workspace_id,fixed_labels,series_limit,bytes_per_s,expires_at,created_by,managed_by)
			VALUES($1,$2,$3,$4,$5,nullif($6,'')::uuid,nullif($7,'')::uuid,$8,$9,$10,$11,'WeManageIt',$12)`,
			id, "Alloy Gateway "+gateway+" "+protocol, d, tok[:len(tokenPrefix)+4], []string{"metrics"}, scope.EnvironmentID, scope.WorkspaceID, labels, scope.SeriesLimit,
			scope.BytesPerS, scope.ExpiresAt, "listener:"+src.ID+"@"); err != nil {
			g.failed(ctx)
			return nil, errors.New("The listener's ingest token could not be created")
		}
		g.tokens = append(g.tokens, id)
		l := &collector.Listener{FlushSeconds: src.Config.FlushSeconds}
		if protocol == "statsd" {
			q := src.Config.Quantiles
			if len(q) == 0 {
				q = ingest.DefaultQuantiles
			}
			plan.StatsD = l
			g.values["STATSD_MAPPING"] = ingest.MappingYAML(src.Config.Templates, q, true)
			g.values["SETS_CONFIG"] = setsConfig(src.Config.Templates, src.Config.FlushSeconds, "0.0.0.0")
			g.values["WMI_STATSD_TOKEN"] = tok
		} else {
			plan.Graphite = l
			g.values["GRAPHITE_MAPPING"] = ingest.MappingYAML(src.Config.Templates, nil, false)
			g.values["GRAPHITE_LISTEN"] = ":" + strconv.Itoa(collector.GraphitePort)
			g.values["WMI_GRAPHITE_TOKEN"] = tok
		}
	}
	for _, k := range []string{"STATSD_MAPPING", "GRAPHITE_MAPPING", "SETS_CONFIG"} {
		if len(g.values[k]) > maxProvided {
			g.failed(ctx)
			return nil, errors.New("A listener's templates are too long for the gateway")
		}
	}
	return g, nil
}

// setsConfig is the set counter's configuration, listening on host.
func setsConfig(ts []ingest.Template, flush int, host string) string {
	if flush == 0 {
		flush = collector.DefaultFlushSecs
	}
	return ingest.SetsConfig(ts, flush, host+":"+strconv.Itoa(collector.SetsPort), host+":"+strconv.Itoa(collector.SetsWebPort))
}

// SupersededGrace is how long a collector's old tokens keep working after
// an in-place update made new ones: long enough for the redeploy to put the
// new ones in place, never longer.
const SupersededGrace = 15 * time.Minute

// CollectorSuperseded is CollectorRemoved for an in-place update: the
// tokens the running collector holds expire after SupersededGrace instead
// of at once, so it keeps sending until the redeploy replaces it, and they
// stop then even if the redeploy fails. Call it before the new tokens are
// bound to the deployment.
func (m *Module) CollectorSuperseded(ctx context.Context, deployment string) {
	grace := time.Now().Add(SupersededGrace)
	_, _ = m.DB.Exec(ctx, `UPDATE obs_ingest_tokens SET expires_at=LEAST(coalesce(expires_at,$2),$2) WHERE managed_by=$1 AND revoked_at IS NULL`, "addon:"+deployment, grace)
	_, _ = m.DB.Exec(ctx, `UPDATE obs_ingest_tokens SET expires_at=LEAST(coalesce(expires_at,$2),$2) WHERE managed_by LIKE 'listener:%@' || $1 AND revoked_at IS NULL`, deployment, grace)
	m.tokens.forget()
	m.gateways.reset()
}

// CollectorRemoved revokes the token of a removed collector.
func (m *Module) CollectorRemoved(ctx context.Context, deployment string) {
	_, _ = m.DB.Exec(ctx, `UPDATE obs_ingest_tokens SET revoked_at=now() WHERE managed_by=$1 AND revoked_at IS NULL`, "addon:"+deployment)
	_, _ = m.DB.Exec(ctx, `UPDATE obs_ingest_tokens SET revoked_at=now() WHERE managed_by LIKE 'listener:%@' || $1 AND revoked_at IS NULL`, deployment)
	m.tokens.forget()
	m.gateways.reset()
	m.publishNow("/observe/profiles")
}

// Flow is a collector's throughput for one signal, per second over five
// minutes: accepted and refused by its receivers, failed sending to Core.
type Flow struct {
	Accepted *float64 `json:"accepted"`
	Refused  *float64 `json:"refused"`
	Failed   *float64 `json:"failed"`
}

// CollectorView is a collector on the Collectors page.
type CollectorView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Server string `json:"server"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	GRPC   string `json:"grpcUrl,omitempty"`
	HTTP   string `json:"httpUrl,omitempty"`
	// ConfigHash is the SHA-256 of the configuration Core rendered;
	// Reported is the one the collector says it runs, when it says.
	ConfigHash   string            `json:"configHash"`
	Reported     string            `json:"reportedHash,omitempty"`
	ConfigLoaded *bool             `json:"configLoaded"`
	Version      string            `json:"version,omitempty"`
	MemoryBytes  *float64          `json:"memoryBytes"`
	MemoryLimit  string            `json:"memoryLimit,omitempty"`
	Settings     map[string]string `json:"settings"`
	Token        string            `json:"tokenPrefix,omitempty"`
	LastSeen     *time.Time        `json:"lastSeen"`
	Flows        map[string]Flow   `json:"flows"`
}

// CollectorsView is the Collectors page.
type CollectorsView struct {
	// Core is the address collectors send to.
	Core string `json:"core"`
	// GRPC says whether OTLP over gRPC at Core's address reaches a gateway.
	GRPC       bool            `json:"grpc"`
	Collectors []CollectorView `json:"collectors"`
}

func configHash(cfg string) string {
	if cfg == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(cfg))
	return hex.EncodeToString(sum[:])
}

func (m *Module) collectorStates(ctx context.Context) []CollectorState {
	if m.Collectors == nil {
		return nil
	}
	return m.Collectors(ctx)
}

func (m *Module) listCollectors(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	ctx := r.Context()
	out := CollectorsView{Core: m.coreURL(ctx), Collectors: []CollectorView{}}
	states := m.collectorStates(ctx)
	tokens := map[string]struct {
		prefix string
		seen   *time.Time
	}{}
	rows, err := m.DB.Query(ctx, `SELECT managed_by, prefix, last_used_at FROM obs_ingest_tokens WHERE managed_by LIKE 'addon:_%' AND revoked_at IS NULL
		AND (expires_at IS NULL OR expires_at > now()) ORDER BY created_at`) // the newest token wins during an update's grace
	if err == nil {
		for rows.Next() {
			var by, prefix string
			var seen *time.Time
			if rows.Scan(&by, &prefix, &seen) == nil {
				tokens[strings.TrimPrefix(by, "addon:")] = struct {
					prefix string
					seen   *time.Time
				}{prefix, seen}
			}
		}
		rows.Close()
	}
	stats := m.collectorStats(ctx)
	for _, s := range states {
		v := CollectorView{ID: s.ID, Name: s.Name, Server: s.Server, Status: s.Status, Detail: s.Detail, GRPC: s.GRPC, HTTP: s.HTTP,
			ConfigHash: configHash(s.Config), MemoryLimit: s.Values["MEMORY_LIMIT"], Settings: s.Values, Flows: map[string]Flow{}}
		if v.Settings == nil {
			v.Settings = map[string]string{}
		}
		if t, ok := tokens[s.ID]; ok {
			v.Token, v.LastSeen = t.prefix, t.seen
		}
		if st, ok := stats[s.Name]; ok {
			v.Version, v.Reported, v.ConfigLoaded, v.MemoryBytes, v.Flows = st.version, st.hash, st.loaded, st.memory, st.flows
		}
		if s.Status == "running" && s.GRPC != "" {
			out.GRPC = true
		}
		out.Collectors = append(out.Collectors, v)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) collectorConfig(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	for _, s := range m.collectorStates(r.Context()) {
		if s.ID == r.PathValue("id") {
			platform.JSON(w, 200, map[string]string{"format": "alloy", "config": s.Config, "hash": configHash(s.Config)})
			return
		}
	}
	platform.Error(w, 404, "Collector not found")
}

// RenderInput asks for configuration for a collector people run
// themselves.
type RenderInput struct {
	Format  string   `json:"format"` // alloy or otelcol
	Signals []string `json:"signals"`
	Syslog  string   `json:"syslog"` // "", rfc5424, rfc3164 or raw
}

func (m *Module) renderCollector(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var in RenderInput
	if !platform.Decode(w, r, &in) {
		return
	}
	core := m.coreURL(r.Context())
	if core == "" {
		platform.Error(w, 400, "Set Core's public address (Settings › Authentication) first")
		return
	}
	p := collector.Plan{Name: "your collector", Core: core, CA: m.coreCA(r.Context(), core) != "", Signals: in.Signals, Syslog: in.Syslog}
	var cfg string
	var err error
	switch in.Format {
	case "alloy":
		cfg, err = collector.Alloy(p)
	case "otelcol":
		cfg, err = collector.OTel(p)
	default:
		err = errors.New("format must be alloy or otelcol")
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.JSON(w, 200, map[string]any{"format": in.Format, "config": cfg, "core": core, "ca": p.CA})
}

// collectorStat is what a collector's own metrics say.
type collectorStat struct {
	version string
	hash    string
	loaded  *bool
	memory  *float64
	flows   map[string]Flow
}

// sample is one instant value with its labels.
type sample struct {
	labels map[string]string
	value  float64
}

// instant runs an instant query over the instance's data.
func (m *Module) instant(ctx context.Context, expr string) []sample {
	now := time.Now()
	frames, err := m.Engine.Metrics(ctx, "A", query.MetricQuery{Expr: expr, Instant: true, Start: now, End: now, Scope: promql.Scope{All: true, Instance: true}})
	if err != nil {
		return nil
	}
	var out []sample
	for _, f := range frames {
		for _, fl := range f.Fields {
			if fl.Type != model.FieldNumber {
				continue
			}
			for i := len(fl.Values) - 1; i >= 0; i-- {
				switch v := fl.Values[i].(type) {
				case float64:
					out = append(out, sample{labels: fl.Labels, value: v})
				case *float64:
					if v == nil {
						continue
					}
					out = append(out, sample{labels: fl.Labels, value: *v})
				default:
					continue
				}
				break
			}
		}
	}
	return out
}

// otelNames are the collector's internal counters per signal.
var otelNames = map[string]string{"metrics": "metric_points", "logs": "log_records", "traces": "spans"}

// collectorStats reads the collectors' own metrics, by collector name.
func (m *Module) collectorStats(ctx context.Context) map[string]*collectorStat {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out := map[string]*collectorStat{}
	get := func(name string) *collectorStat {
		s := out[name]
		if s == nil {
			s = &collectorStat{flows: map[string]Flow{}}
			out[name] = s
		}
		return s
	}
	for _, s := range m.instant(ctx, `max by (collector, version) (alloy_build_info{collector!=""})`) {
		get(s.labels[gatewayLabel]).version = s.labels["version"]
	}
	for _, s := range m.instant(ctx, `max by (collector, sha256) (alloy_config_hash{collector!=""})`) {
		get(s.labels[gatewayLabel]).hash = s.labels["sha256"]
	}
	for _, s := range m.instant(ctx, `min by (collector) (alloy_config_last_load_successful{collector!=""})`) {
		ok := s.value == 1
		get(s.labels[gatewayLabel]).loaded = &ok
	}
	for _, s := range m.instant(ctx, `max by (collector) (process_resident_memory_bytes{collector!=""})`) {
		v := s.value
		get(s.labels[gatewayLabel]).memory = &v
	}
	for signal, unit := range otelNames {
		for kind, metric := range map[string]string{"accepted": "otelcol_receiver_accepted_" + unit, "refused": "otelcol_receiver_refused_" + unit, "failed": "otelcol_exporter_send_failed_" + unit} {
			for _, s := range m.instant(ctx, `sum by (collector) (rate({__name__=~"`+metric+`(_total)?", collector!=""}[5m]))`) {
				st := get(s.labels[gatewayLabel])
				f := st.flows[signal]
				v := s.value
				switch kind {
				case "accepted":
					f.Accepted = &v
				case "refused":
					f.Refused = &v
				default:
					f.Failed = &v
				}
				st.flows[signal] = f
			}
		}
	}
	return out
}

// OTLP over gRPC: Core checks the sender's token, then passes the call to a
// running Alloy Gateway over HTTP/2 without TLS, on its private address.
// The gateway forwards it to Core's OTLP/HTTP with the same token, where it
// is checked again and scopes the data.
var grpcPaths = map[string]string{
	"/opentelemetry.proto.collector.metrics.v1.MetricsService/Export": "metrics",
	"/opentelemetry.proto.collector.logs.v1.LogsService/Export":       "logs",
	"/opentelemetry.proto.collector.trace.v1.TraceService/Export":     "traces",
}

// gRPC status codes used here.
const (
	grpcPermissionDenied = 7
	grpcUnavailable      = 14
	grpcUnauthenticated  = 16
)

// grpcError answers a gRPC call with only a status (a trailers-only
// response).
func grpcError(w http.ResponseWriter, code int, message string) {
	h := w.Header()
	h.Set("Content-Type", "application/grpc")
	h.Set("Grpc-Status", strconv.Itoa(code))
	h.Set("Grpc-Message", url.PathEscape(message))
	w.WriteHeader(http.StatusOK)
}

func (m *Module) grpcExport(signal string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
			http.Error(w, "send OTLP over gRPC (application/grpc), or use /otlp/v1/"+signal+" for OTLP/HTTP", http.StatusUnsupportedMediaType)
			return
		}
		if r.ProtoMajor != 2 {
			http.Error(w, "gRPC needs HTTP/2", http.StatusHTTPVersionNotSupported)
			return
		}
		if !m.Current().Enabled {
			grpcError(w, grpcUnavailable, "observability is turned off")
			return
		}
		// Without the Alloy Gateway add-on there is nowhere to pass it.
		if !m.enginesIncluded() {
			grpcError(w, grpcUnavailable, grpcNotIncluded(signal))
			return
		}
		t, err := m.lookupToken(r.Context(), strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if err != nil {
			grpcError(w, grpcUnauthenticated, "a valid ingest token is required")
			return
		}
		if !slices.Contains(t.Signals, signal) {
			grpcError(w, grpcPermissionDenied, "this token may not send "+signal)
			return
		}
		proxy := m.gateways.proxy(r.Context(), m.collectorStates)
		if proxy == nil {
			grpcError(w, grpcUnavailable, "install the Alloy Gateway Core add-on to send OTLP over gRPC")
			return
		}
		proxy.ServeHTTP(w, r)
	}
}

// gatewayCache keeps the gRPC proxy to a running gateway for 15 seconds,
// since finding one reads every installation's containers.
type gatewayCache struct {
	mu      sync.Mutex
	at      time.Time
	target  string
	proxies map[string]*httputil.ReverseProxy
}

func (c *gatewayCache) reset() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}

func (c *gatewayCache) proxy(ctx context.Context, states func(context.Context) []CollectorState) *httputil.ReverseProxy {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.at) > 15*time.Second {
		c.target = ""
		for _, s := range states(ctx) {
			if s.Status == "running" && s.GRPC != "" {
				c.target = s.GRPC
				break
			}
		}
		c.at = time.Now()
	}
	if c.target == "" {
		return nil
	}
	if p := c.proxies[c.target]; p != nil {
		return p
	}
	u, err := url.Parse(c.target)
	if err != nil {
		return nil
	}
	if c.proxies == nil {
		c.proxies = map[string]*httputil.ReverseProxy{}
	}
	p := gatewayProxy(u)
	c.proxies[c.target] = p
	return p
}

// gatewayProxy passes gRPC calls to a gateway over HTTP/2 without TLS.
func gatewayProxy(target *url.URL) *httputil.ReverseProxy {
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	transport := &http.Transport{
		Protocols:             &protocols,
		DialContext:           netguard.Guard(&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ResponseHeaderTimeout: 30 * time.Second,
		IdleConnTimeout:       90 * time.Second,
	}
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = target.Host
		},
		Transport:     transport,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			grpcError(w, grpcUnavailable, "the Alloy Gateway is not reachable")
		},
	}
}
