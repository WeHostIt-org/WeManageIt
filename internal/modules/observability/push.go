package observability

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
)

// Push protocols at Core's address, token-authenticated outside /api/:
//
//	POST /loki/api/v1/push                Loki push (logs)
//	POST /ingest/influx/api/v2/write      InfluxDB 2 line protocol (metrics)
//	POST /ingest/influx/write             InfluxDB 1 line protocol
//	POST /ingest/elastic/_bulk            Elasticsearch bulk (logs)
//	POST /ingest/v1/http/{slug}           a user-defined HTTP endpoint
//
// The token may come as Authorization: Bearer, Token (InfluxDB 2) or
// Basic (InfluxDB 1 and bulk senders: the token is the password), and on
// an HTTP endpoint also as X-Gitlab-Token, or replaced by a signature
// (X-Hub-Signature-256) made with the endpoint's signing secret.

func (m *Module) registerPush(public *http.ServeMux) {
	public.HandleFunc("POST /loki/api/v1/push", m.lokiPush)
	public.HandleFunc("POST /ingest/influx/api/v2/write", m.influxWrite(2))
	public.HandleFunc("POST /ingest/influx/write", m.influxWrite(1))
	public.HandleFunc("GET /ingest/influx/ping", influxPing)
	public.HandleFunc("GET /ingest/influx/health", influxPing)
	public.HandleFunc("POST /ingest/influx/query", m.influxQuery)
	public.HandleFunc("POST /ingest/elastic/_bulk", m.bulkPush)
	public.HandleFunc("PUT /ingest/elastic/_bulk", m.bulkPush)
	public.HandleFunc("POST /ingest/elastic/{index}/_bulk", m.bulkPush)
	public.HandleFunc("GET /ingest/elastic/{$}", esInfo)
	m.registerDatadog(public)
	public.HandleFunc("POST /ingest/v1/http/{slug}", m.httpPush)
	public.HandleFunc("PUT /ingest/v1/http/{slug}", m.httpPush)
}

// credential reads an ingest token from the request's headers.
func credential(r *http.Request, extra ...string) string {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	switch {
	case strings.HasPrefix(h, "Bearer "):
		return strings.TrimSpace(h[7:])
	case strings.HasPrefix(h, "Token "):
		return strings.TrimSpace(h[6:])
	case strings.HasPrefix(h, "Basic "):
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(h[6:]))
		if err != nil {
			return ""
		}
		u, p, _ := strings.Cut(string(raw), ":")
		if strings.HasPrefix(p, tokenPrefix) {
			return p
		}
		return u
	}
	for _, name := range extra {
		if v := strings.TrimSpace(r.Header.Get(name)); v != "" {
			return v
		}
	}
	return ""
}

// pushRequest is an authenticated push, its source (nil for defaults)
// and its body.
type pushRequest struct {
	token  *IngestToken
	source *IngestSource
	body   []byte
}

func (p pushRequest) statsKey(protocol string) string {
	if p.source != nil {
		return "src:" + p.source.ID
	}
	return protocol
}

// sourceLabel is wmi_source for a push.
func (p pushRequest) sourceLabel(protocol string) string {
	if p.source != nil && p.source.Protocol == "http" {
		return "http:" + p.source.Slug
	}
	return protocol
}

// acceptPush authenticates a push for a protocol and signal, finds its
// source and reads the body within the source's limits. It writes the
// error itself.
func (m *Module) acceptPush(w http.ResponseWriter, r *http.Request, protocol, signal string, snappy bool) (pushRequest, bool) {
	var p pushRequest
	if !m.Current().Enabled {
		http.Error(w, "observability is turned off", http.StatusServiceUnavailable)
		return p, false
	}
	var extra []string
	refused := http.StatusUnauthorized
	if protocol == "datadog" {
		// Its agent keeps retrying a 401, but drops and reports a 403.
		extra, refused = []string{"DD-API-KEY"}, http.StatusForbidden
	}
	t, err := m.lookupToken(r.Context(), credential(r, extra...))
	if err != nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="wemanageit-ingest"`)
		http.Error(w, "a valid ingest token is required", refused)
		return p, false
	}
	if !containsStr(t.Signals, signal) {
		http.Error(w, "this token may not send "+signal, http.StatusForbidden)
		return p, false
	}
	if refuseListenerToken(w, t) {
		return p, false
	}
	p.token = t
	p.source = m.sourceFor(r.Context(), t.ID, protocol, "")
	if p.source != nil && !p.source.Enabled {
		http.Error(w, "this ingest source is turned off", http.StatusForbidden)
		return p, false
	}
	body, ok := m.readPushBody(w, r, t, p.source, snappy)
	p.body = body
	return p, ok
}

// readPushBody reads a body within the token's and source's limits.
func (m *Module) readPushBody(w http.ResponseWriter, r *http.Request, t *IngestToken, src *IngestSource, snappy bool) ([]byte, bool) {
	body, ok := readRawPush(w, r, src)
	if !ok {
		return nil, false
	}
	return m.admitPushBody(w, r, t, src, body, snappy)
}

// readRawPush reads a body as sent, within the source's size limit.
func readRawPush(w http.ResponseWriter, r *http.Request, src *IngestSource) ([]byte, bool) {
	limit := int64(maxIngestBody)
	if src != nil && src.MaxBody > 0 && int64(src.MaxBody) < limit {
		limit = int64(src.MaxBody)
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		http.Error(w, "request body too large (at most "+strconv.FormatInt(limit, 10)+" bytes)", http.StatusRequestEntityTooLarge)
		return nil, false
	}
	return body, true
}

// admitPushBody spends an authenticated body from the token's and
// source's rates and unpacks it.
func (m *Module) admitPushBody(w http.ResponseWriter, r *http.Request, t *IngestToken, src *IngestSource, body []byte, snappy bool) ([]byte, bool) {
	if !m.tokens.allow(t, len(body)) || (src != nil && !m.tokens.allow(&IngestToken{ID: "src:" + src.ID, BytesPerS: src.BytesPerS}, len(body))) {
		w.Header().Set("Retry-After", "5")
		http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
		return nil, false
	}
	if snappy {
		return body, true
	}
	var zr io.Reader
	var err error
	encoding := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding")))
	switch encoding {
	case "gzip":
		zr, err = gzip.NewReader(bytes.NewReader(body))
	case "deflate":
		zr, err = zlib.NewReader(bytes.NewReader(body))
	case "zstd":
		var d *zstd.Decoder
		if d, err = zstd.NewReader(bytes.NewReader(body), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(maxZstdWindow)); err == nil {
			defer d.Close()
			zr = d
		}
	default:
		return body, true
	}
	if err != nil {
		http.Error(w, "invalid "+encoding+" body", http.StatusBadRequest)
		return nil, false
	}
	body, err = io.ReadAll(io.LimitReader(zr, maxDecompressed+1))
	if len(body) > maxDecompressed {
		http.Error(w, "decompressed body too large", http.StatusRequestEntityTooLarge)
		return nil, false
	}
	if err != nil {
		http.Error(w, "invalid "+encoding+" body", http.StatusBadRequest)
		return nil, false
	}
	return body, true
}

// maxZstdWindow is the most memory a zstd body may ask for its window.
const maxZstdWindow = 8 << 20

// relabelBatch applies a source's relabelling to every series and stream.
func relabelBatch(b *ingest.Batch, cfgs []ingest.RelabelConfig, rep *ingest.PushReport) {
	if len(cfgs) == 0 {
		return
	}
	series := b.Series[:0]
	for _, s := range b.Series {
		if ls, keep := ingest.Relabel(s.Labels, cfgs); keep && ls.Get(model.MetricName) != "" {
			s.Labels = ls
			series = append(series, s)
		} else {
			rep.Accepted -= len(s.Samples)
			rep.Drop("relabelling", len(s.Samples))
		}
	}
	b.Series = series
	b.Exemplars = nil
	logs := b.Logs[:0]
	for _, l := range b.Logs {
		if ls, keep := ingest.Relabel(l.Labels, cfgs); keep {
			l.Labels = ls
			logs = append(logs, l)
		} else {
			rep.Accepted--
			rep.Drop("relabelling", 1)
		}
	}
	b.Logs = logs
}

// storePush relabels, writes and counts a decoded push. It returns false
// (having written a 503) when storage failed.
func (m *Module) storePush(w http.ResponseWriter, ctx context.Context, p pushRequest, protocol string, b ingest.Batch, rep *ingest.PushReport) bool {
	if p.source != nil {
		relabelBatch(&b, p.source.Relabel, rep)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if len(b.Series) > 0 || len(b.Logs) > 0 {
		if err := m.write(ctx, sender(p.token, p.sourceLabel(protocol)), b); err != nil {
			if w != nil {
				w.Header().Set("Retry-After", "10")
				http.Error(w, "storage is unavailable; retry", http.StatusServiceUnavailable)
			}
			return false
		}
	}
	m.pushes.record(p.statsKey(protocol), *rep)
	return true
}

func (m *Module) lokiPush(w http.ResponseWriter, r *http.Request) {
	ct := r.Header.Get("Content-Type")
	isJSON := strings.Contains(strings.ToLower(ct), "json")
	p, ok := m.acceptPush(w, r, "loki", "logs", !isJSON)
	if !ok {
		return
	}
	// X-Scope-OrgID is ignored: the token decides where the data goes.
	b, rep, err := ingest.DecodeLokiPush(ct, p.body)
	if err != nil {
		m.pushes.record(p.statsKey("loki"), ingest.PushReport{Rejected: 1, Rejections: []ingest.Rejection{{Reason: err.Error()}}})
		http.Error(w, "invalid push: "+err.Error(), http.StatusBadRequest)
		return
	}
	if !m.storePush(w, r.Context(), p, "loki", b, &rep) {
		return
	}
	if rep.Rejected > 0 {
		// Loki answers 400 for invalid streams after keeping the valid ones;
		// senders drop the batch instead of retrying it.
		http.Error(w, rep.Summary(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func influxPing(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("X-Influxdb-Version", "wemanageit")
	w.WriteHeader(http.StatusNoContent)
}

// influxQuery answers InfluxDB 1 clients that create their database
// before writing (CREATE DATABASE): nothing to do, so an empty result.
func (m *Module) influxQuery(w http.ResponseWriter, r *http.Request) {
	if _, err := m.lookupToken(r.Context(), credential(r)); err != nil {
		http.Error(w, `{"error":"a valid ingest token is required"}`, http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"results":[{"statement_id":0}]}`))
}

func (m *Module) influxWrite(version int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fail := func(code int, msg string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			if version == 2 {
				kind := "invalid"
				if code == http.StatusRequestEntityTooLarge {
					kind = "request too large"
				}
				_ = json.NewEncoder(w).Encode(map[string]string{"code": kind, "message": msg})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
		}
		unit, err := ingest.InfluxPrecision(r.URL.Query().Get("precision"))
		if err != nil {
			fail(400, err.Error())
			return
		}
		p, ok := m.acceptPush(w, r, "influx", "metrics", false)
		if !ok {
			return
		}
		rules := ingest.InfluxRules{}
		if p.source != nil {
			rules = ingest.InfluxRules{Counters: p.source.Config.Counters, BoolAsNumber: p.source.Config.BoolAsNumber}
		}
		b, rep := ingest.ParseLineProtocol(p.body, unit, time.Now(), rules)
		if !m.storePush(w, r.Context(), p, "influx", b, &rep) {
			return
		}
		if rep.Rejected > 0 {
			// The valid lines are kept; the answer names each refused one.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(influxPartial(version, rep))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// maxLineErrors is how many refused lines a partial write's message names.
const maxLineErrors = 10

// influxLineError is a refused line as InfluxDB 3 reports it.
type influxLineError struct {
	Line     int    `json:"line_number"`
	Reason   string `json:"error_message"`
	Original string `json:"original_line"`
}

// influxPartial answers a write of which some lines were refused. Every
// reason is in the message, which Telegraf logs, and in data, one entry
// for each line.
func influxPartial(version int, rep ingest.PushReport) map[string]any {
	var msg strings.Builder
	msg.WriteString("partial write: " + strconv.Itoa(rep.Accepted) + " values stored, " + strconv.Itoa(rep.Rejected) + " lines refused")
	data := []influxLineError{}
	for i, x := range rep.Rejections {
		if i < maxLineErrors {
			msg.WriteString("; line " + strconv.Itoa(x.Line) + ": " + x.Reason)
		}
		data = append(data, influxLineError{x.Line, x.Reason, x.Text})
	}
	if more := rep.Rejected - maxLineErrors; more > 0 {
		msg.WriteString("; and " + strconv.Itoa(more) + " more")
	}
	if version == 2 {
		return map[string]any{"code": "invalid", "message": msg.String(), "line": rep.Rejections[0].Line, "data": data}
	}
	return map[string]any{"error": msg.String(), "data": data}
}

func esInfo(w http.ResponseWriter, _ *http.Request) {
	// Bulk senders that check the server's version first read this.
	platform.JSON(w, 200, map[string]any{"name": "wemanageit", "version": map[string]string{"number": "8.0.0", "build_flavor": "default"}, "tagline": "WeManageIt bulk intake"})
}

func (m *Module) bulkPush(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	p, ok := m.acceptPush(w, r, "elastic", "logs", false)
	if !ok {
		return
	}
	index := r.PathValue("index")
	if index == "" && p.source != nil {
		index = p.source.Config.Index
	}
	b, rep, results := ingest.DecodeBulk(p.body, index, time.Now())
	if !m.storePush(w, r.Context(), p, "elastic", b, &rep) {
		return
	}
	items := make([]map[string]any, 0, len(results))
	for _, x := range results {
		res := map[string]any{"status": x.Status, "_index": index}
		if x.Status >= 400 {
			res["error"] = map[string]string{"type": "illegal_argument_exception", "reason": x.Reason}
		} else {
			res["result"] = "created"
		}
		items = append(items, map[string]any{x.Action: res})
	}
	platform.JSON(w, 200, map[string]any{"took": time.Since(start).Milliseconds(), "errors": rep.Rejected > 0, "items": items})
}

// httpPush receives a user-defined endpoint's body.
func (m *Module) httpPush(w http.ResponseWriter, r *http.Request) {
	if !m.Current().Enabled {
		http.Error(w, "observability is turned off", http.StatusServiceUnavailable)
		return
	}
	// Only a well-formed slug is looked up (and cached).
	slug := r.PathValue("slug")
	if !slugRE.MatchString(slug) {
		http.Error(w, "no such ingest endpoint", http.StatusNotFound)
		return
	}
	src := m.sourceFor(r.Context(), "", "http", slug)
	if src == nil || src.Config.Mapping == nil {
		http.Error(w, "no such ingest endpoint", http.StatusNotFound)
		return
	}
	if !src.Enabled {
		http.Error(w, "this ingest endpoint is turned off", http.StatusForbidden)
		return
	}
	var t *IngestToken
	sig := r.Header.Get("X-Hub-Signature-256")
	if raw := credential(r, "X-Gitlab-Token"); raw != "" {
		tok, err := m.lookupToken(r.Context(), raw)
		if err != nil || tok.ID != src.TokenID {
			w.Header().Set("WWW-Authenticate", `Bearer realm="wemanageit-ingest"`)
			http.Error(w, "this endpoint's ingest token is required", http.StatusUnauthorized)
			return
		}
		t = tok
	} else if sig != "" && src.signingSeal != "" {
		tok, err := m.tokenByID(r.Context(), src.TokenID)
		if err != nil {
			http.Error(w, "this endpoint's token was revoked", http.StatusUnauthorized)
			return
		}
		t = tok
	} else {
		w.Header().Set("WWW-Authenticate", `Bearer realm="wemanageit-ingest"`)
		http.Error(w, "this endpoint's ingest token is required", http.StatusUnauthorized)
		return
	}
	signal := src.Config.Mapping.Signal
	if !containsStr(t.Signals, signal) {
		http.Error(w, "this token may not send "+signal, http.StatusForbidden)
		return
	}
	raw, ok := readRawPush(w, r, src)
	if !ok {
		return
	}
	// A signature covers the body as sent, and is checked before the body
	// spends the token's rate or is unpacked: an unsigned request may not
	// use up the endpoint's budget.
	if sig != "" && credential(r, "X-Gitlab-Token") == "" {
		secret, _, err := m.Vault.OpenFor(signingPurpose, src.ID, src.signingSeal)
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(raw)
		want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		if err != nil || !hmac.Equal([]byte(want), []byte(sig)) {
			http.Error(w, "the signature does not match", http.StatusUnauthorized)
			return
		}
	}
	body, ok := m.admitPushBody(w, r, t, src, raw, false)
	if !ok {
		return
	}
	p := pushRequest{token: t, source: src}
	b, rep, err := src.Config.Mapping.Apply(body, r.Header.Get("Content-Type"), time.Now())
	if err != nil {
		m.pushes.record(p.statsKey("http"), ingest.PushReport{Rejected: 1, Rejections: []ingest.Rejection{{Reason: err.Error()}}})
		platform.JSON(w, 400, map[string]any{"accepted": 0, "rejected": 1, "rejections": []ingest.Rejection{{Reason: err.Error()}}})
		return
	}
	if !m.storePush(w, r.Context(), p, "http", b, &rep) {
		return
	}
	code := 200
	if rep.Accepted == 0 && rep.Rejected > 0 {
		code = 400
	}
	if rep.Rejections == nil {
		rep.Rejections = []ingest.Rejection{}
	}
	platform.JSON(w, code, rep)
}

// --- Preview and test data --------------------------------------------------

// PreviewInput asks what a sample would store, without storing it.
type PreviewInput struct {
	Protocol  string                 `json:"protocol"`
	Config    SourceConfig           `json:"config"`
	Relabel   []ingest.RelabelConfig `json:"relabel"`
	Body      string                 `json:"body"`
	Precision string                 `json:"precision"`
	// ContentType: for Loki, application/json (the only shape a sample can
	// be pasted in).
	ContentType string `json:"contentType"`
}

// PreviewRow is one sample or log line a preview would store.
type PreviewRow struct {
	Metric string            `json:"metric,omitempty"`
	Labels map[string]string `json:"labels"`
	Time   time.Time         `json:"time"`
	Value  *float64          `json:"value,omitempty"`
	Level  string            `json:"level,omitempty"`
	Body   string            `json:"body,omitempty"`
}

// PreviewResult is what a sample maps to.
type PreviewResult struct {
	Report ingest.PushReport   `json:"report"`
	Rows   []PreviewRow        `json:"rows"`
	Lines  []ingest.MappedLine `json:"lines,omitempty"`
	// Written says whether test data was stored (Send Test Data).
	Written bool   `json:"written"`
	Note    string `json:"note,omitempty"`
}

const maxPreviewRows = 100

// decodeSample decodes a body the way the protocol's endpoint would.
func decodeSample(protocol string, cfg SourceConfig, body []byte, contentType, precision string, now time.Time) (ingest.Batch, ingest.PushReport, error) {
	switch protocol {
	case "loki":
		if contentType == "" {
			contentType = "application/json"
		}
		return ingest.DecodeLokiPush(contentType, body)
	case "influx":
		unit, err := ingest.InfluxPrecision(precision)
		if err != nil {
			return ingest.Batch{}, ingest.PushReport{}, err
		}
		b, rep := ingest.ParseLineProtocol(body, unit, now, ingest.InfluxRules{Counters: cfg.Counters, BoolAsNumber: cfg.BoolAsNumber})
		return b, rep, nil
	case "elastic":
		b, rep, _ := ingest.DecodeBulk(body, cfg.Index, now)
		return b, rep, nil
	case "datadog":
		// Counts start from nothing: a sample must not add to real ones.
		return ingest.DecodeDatadogSample(ingest.NewDeltaConverter(0), body, now)
	case "http":
		if cfg.Mapping == nil {
			return ingest.Batch{}, ingest.PushReport{}, fmt.Errorf("an HTTP endpoint needs a mapping")
		}
		if err := cfg.Mapping.Check(); err != nil {
			return ingest.Batch{}, ingest.PushReport{}, err
		}
		return cfg.Mapping.Apply(body, contentType, now)
	}
	return ingest.Batch{}, ingest.PushReport{}, fmt.Errorf("unknown protocol")
}

func previewRows(b ingest.Batch) []PreviewRow {
	rows := []PreviewRow{}
	for _, s := range b.Series {
		labels := s.Labels.Without(model.MetricName).Map()
		for _, x := range s.Samples {
			v := x.V
			rows = append(rows, PreviewRow{Metric: s.Labels.Get(model.MetricName), Labels: labels, Time: time.UnixMilli(x.T).UTC(), Value: &v})
			if len(rows) >= maxPreviewRows {
				return rows
			}
		}
	}
	for _, l := range b.Logs {
		rows = append(rows, PreviewRow{Labels: l.Labels.Map(), Time: time.Unix(0, l.T).UTC(), Level: l.Severity, Body: l.Body})
		if len(rows) >= maxPreviewRows {
			break
		}
	}
	return rows
}

func previewListener(protocol string, cfg SourceConfig, body string) PreviewResult {
	var lines []ingest.MappedLine
	var rep ingest.PushReport
	if protocol == "statsd" {
		q := cfg.Quantiles
		if len(q) == 0 {
			q = ingest.DefaultQuantiles
		}
		lines, rep = ingest.PreviewStatsD(body, cfg.Templates, q)
	} else {
		lines, rep = ingest.PreviewGraphite(body, cfg.Templates)
	}
	if lines == nil {
		lines = []ingest.MappedLine{}
	}
	if rep.Rejections == nil {
		rep.Rejections = []ingest.Rejection{}
	}
	return PreviewResult{Report: rep, Rows: []PreviewRow{}, Lines: lines}
}

func (m *Module) previewSource(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var in PreviewInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Body) > 1<<20 {
		platform.Error(w, 413, "body: a sample of up to 1 MiB")
		return
	}
	if _, ok := pushProtocols[in.Protocol]; !ok {
		platform.Error(w, 400, "protocol: loki, influx, elastic, datadog, http, statsd or graphite")
		return
	}
	if listenerProtocol(in.Protocol) {
		if err := ingest.CheckTemplates(in.Config.Templates); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		platform.JSON(w, 200, previewListener(in.Protocol, in.Config, in.Body))
		return
	}
	if err := ingest.ValidateRelabel(in.Relabel); err != nil {
		platform.Error(w, 400, "relabel: "+err.Error())
		return
	}
	b, rep, err := decodeSample(in.Protocol, in.Config, []byte(in.Body), in.ContentType, in.Precision, time.Now())
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	relabelBatch(&b, in.Relabel, &rep)
	if rep.Rejections == nil {
		rep.Rejections = []ingest.Rejection{}
	}
	platform.JSON(w, 200, PreviewResult{Report: rep, Rows: previewRows(b)})
}

// sampleBody is test data for a protocol, stamped now.
func sampleBody(protocol string, now time.Time) (string, string) {
	ns := strconv.FormatInt(now.UnixNano(), 10)
	switch protocol {
	case "loki":
		return `{"streams":[{"stream":{"app":"wemanageit-test"},"values":[["` + ns + `","level=info msg=\"test data from WeManageIt\""]]}]}`, "application/json"
	case "influx":
		return "wmi_test,app=wemanageit-test value=1 " + ns + "\n", "text/plain"
	case "elastic":
		return `{"index":{}}` + "\n" + `{"@timestamp":"` + now.UTC().Format(time.RFC3339Nano) + `","message":"test data from WeManageIt","log.level":"info"}` + "\n", "application/x-ndjson"
	case "datadog":
		return `{"series":[{"metric":"wmi.test.value","type":"gauge","points":[[` + strconv.FormatInt(now.Unix(), 10) + `,1]],"tags":["app:wemanageit-test"]}]}`, "application/json"
	case "statsd":
		return "wmi.test.requests:1|c|#app:wemanageit-test\nwmi.test.latency:12|ms", "text/plain"
	case "graphite":
		return "wmi.test.value 1 " + strconv.FormatInt(now.Unix(), 10), "text/plain"
	}
	return "", ""
}

// TestInput is Send Test Data: an optional body (an HTTP endpoint needs
// one: its pasted sample, or a CSV file to upload once).
type TestInput struct {
	Body        string `json:"body"`
	ContentType string `json:"contentType"`
}

func (m *Module) testIngestSource(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var in TestInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	src, err := scanSource(m.DB.QueryRow(ctx, `SELECT `+sourceColumns+` FROM obs_ingest_sources s LEFT JOIN obs_ingest_tokens t ON t.id=s.token_id WHERE s.id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Source not found")
		return
	}
	now := time.Now()
	body, ct := in.Body, in.ContentType
	if body == "" {
		body, ct = sampleBody(src.Protocol, now)
	}
	if body == "" {
		platform.Error(w, 400, "body: paste a sample for this endpoint first")
		return
	}
	if listenerProtocol(src.Protocol) {
		// StatsD and Graphite arrive at the gateway; Core shows the mapping
		// and whether data has arrived.
		res := previewListener(src.Protocol, src.Config, body)
		res.Note = "Not sent: StatsD and Graphite arrive at the Alloy Gateway. Send the sample with the snippet, then check Last Data."
		if len(src.Gateways) == 0 {
			res.Note = "Not sent: no Alloy Gateway runs this listener yet."
		}
		platform.JSON(w, 200, res)
		return
	}
	if !src.Enabled {
		platform.Error(w, 409, "Turn the source on first")
		return
	}
	t, err := m.tokenByID(ctx, src.TokenID)
	if err != nil {
		platform.Error(w, 409, "The source's token was revoked or has expired")
		return
	}
	if len(body) > maxIngestBody {
		platform.Error(w, 413, "body: at most 16 MiB")
		return
	}
	b, rep, err := decodeSample(src.Protocol, src.Config, []byte(body), ct, "", now)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	p := pushRequest{token: t, source: src}
	if !m.storePush(nil, ctx, p, src.Protocol, b, &rep) {
		platform.Error(w, 503, "Storage is unavailable; try again")
		return
	}
	if rep.Rejections == nil {
		rep.Rejections = []ingest.Rejection{}
	}
	m.audit(r, "observability.ingest_source.test", "ingest-source:"+src.ID, "success", map[string]any{"accepted": rep.Accepted, "rejected": rep.Rejected, "bytes": len(body)})
	platform.JSON(w, 200, PreviewResult{Report: rep, Rows: previewRows(b), Written: true})
}

// --- Automation -------------------------------------------------------------

// WriteInput is telemetry an Action, Procedure or Flow writes with its
// run's own identity (wmi.writeTelemetry, the Write to Observe node).
type WriteInput struct {
	// EnvironmentID labels the data with a server the caller may change;
	// empty writes instance-level data (administrators only).
	EnvironmentID string        `json:"environmentId"`
	Metrics       []WriteMetric `json:"metrics"`
	Logs          []WriteLog    `json:"logs"`
}

// WriteMetric is one sample.
type WriteMetric struct {
	Name   string            `json:"name"`
	Value  float64           `json:"value"`
	Labels map[string]string `json:"labels"`
	// Time is RFC 3339; empty is now.
	Time string `json:"time"`
	// Type is gauge (default) or counter.
	Type string `json:"type"`
}

// WriteLog is one log line.
type WriteLog struct {
	Body   string            `json:"body"`
	Level  string            `json:"level"`
	Labels map[string]string `json:"labels"`
	Time   string            `json:"time"`
}

const maxAutomationItems = 1000

func (m *Module) automationWrite(w http.ResponseWriter, r *http.Request) {
	if !m.Current().Enabled {
		platform.Error(w, 409, "Observability is turned off")
		return
	}
	var in WriteInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Metrics)+len(in.Logs) == 0 || len(in.Metrics) > maxAutomationItems || len(in.Logs) > maxAutomationItems {
		platform.Error(w, 400, "metrics and logs: 1 to 1000 of each")
		return
	}
	// Rights: write access to the server named, or an administrator for
	// instance-level data. The data is labelled with that server and
	// wmi_source=automation whatever the labels say.
	if in.EnvironmentID == "" {
		if !isAdmin(r) {
			platform.Error(w, 403, "environmentId: name a server you can change; instance-level data needs an administrator")
			return
		}
	} else if !isAdmin(r) && !platform.Reaching(r, "write")("server", in.EnvironmentID) {
		platform.Error(w, 403, "You need write access to this server")
		return
	}
	now := time.Now()
	var rep ingest.PushReport
	at := func(s string) (time.Time, bool) {
		if s == "" {
			return now, true
		}
		t, err := time.Parse(time.RFC3339Nano, s)
		return t, err == nil
	}
	labelsOK := func(ls map[string]string) bool {
		for k := range ls {
			if !labelName(k) || model.Reserved(k) {
				return false
			}
		}
		return len(ls) <= 30
	}
	var b ingest.Batch
	types := map[string]string{}
	for i, x := range in.Metrics {
		t, ok := at(x.Time)
		switch {
		case !ok:
			rep.Reject(i+1, "metrics: time is RFC 3339", x.Time)
		case x.Name == "" || !validMetricName(x.Name):
			rep.Reject(i+1, "metrics: invalid name", x.Name)
		case !labelsOK(x.Labels):
			rep.Reject(i+1, "metrics: invalid or reserved label", x.Name)
		case x.Type != "" && x.Type != "gauge" && x.Type != "counter":
			rep.Reject(i+1, "metrics: type is gauge or counter", x.Type)
		default:
			ls := model.FromMap(x.Labels).With(model.MetricName, x.Name)
			b.Series = append(b.Series, model.Series{Labels: ls, Samples: []model.Sample{{T: t.UnixMilli(), V: x.Value}}})
			if x.Type == "" {
				x.Type = "gauge"
			}
			types[x.Name] = x.Type
		}
	}
	for name, t := range types {
		b.Metadata = append(b.Metadata, ingest.Metadata{Metric: name, Type: t})
	}
	for i, x := range in.Logs {
		t, ok := at(x.Time)
		switch {
		case !ok:
			rep.Reject(i+1, "logs: time is RFC 3339", x.Time)
		case strings.TrimSpace(x.Body) == "" || len(x.Body) > 64<<10:
			rep.Reject(i+1, "logs: body of 1 byte to 64 KiB", "")
		case !labelsOK(x.Labels):
			rep.Reject(i+1, "logs: invalid or reserved label", "")
		default:
			lv := ingest.DetectLevel("level=" + x.Level)
			if x.Level == "" {
				lv = ingest.DetectLevel(x.Body)
			}
			b.Logs = append(b.Logs, model.LogLine{T: t.UnixNano(), Labels: model.FromMap(x.Labels), Severity: lv, Body: x.Body})
		}
	}
	rep.Accept(b)
	if len(b.Series)+len(b.Logs) > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if err := m.write(ctx, ingest.Sender{Environment: in.EnvironmentID, Source: "automation"}, b); err != nil {
			platform.Error(w, 503, "Storage is unavailable; try again")
			return
		}
	}
	m.pushes.record("automation", rep)
	if rep.Rejections == nil {
		rep.Rejections = []ingest.Rejection{}
	}
	platform.JSON(w, 200, rep)
}

func validMetricName(s string) bool {
	if len(s) > 200 {
		return false
	}
	for i, c := range s {
		if !(c == '_' || c == ':' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return !strings.HasPrefix(s, "__")
}
