// Package tracing records spans and log records and exports them to an
// OpenTelemetry collector over OTLP/HTTP with JSON encoding. It is a small
// replacement for the OpenTelemetry SDK, so Core carries no tracing
// dependency: W3C trace context in and out, parent-based ratio sampling,
// bounded buffers that drop rather than grow, and batched exports.
package tracing

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Kind is a span's role (OTLP SpanKind).
type Kind int

const (
	Internal Kind = 1
	Server   Kind = 2
	Client   Kind = 3
)

// Config is where and what to export. Headers carry the collector's
// credentials, such as an Authorization or API key header.
type Config struct {
	Enabled  bool
	Endpoint string
	Headers  map[string]string
	Service  string
	Version  string
	Instance string
	// Ratio is the share of new traces sampled (0–1); a trace started
	// elsewhere follows its caller's decision.
	Ratio  float64
	Traces bool
	Logs   bool
}

// Stats are what this process exported and dropped, and the last result.
type Stats struct {
	Spans        int64      `json:"spans"`
	Logs         int64      `json:"logs"`
	DroppedSpans int64      `json:"droppedSpans"`
	DroppedLogs  int64      `json:"droppedLogs"`
	LastExport   *time.Time `json:"lastExport"`
	LastError    string     `json:"lastError"`
}

// MaxBuffered bounds the spans and the log records waiting to be sent.
const MaxBuffered = 4096

// batch is the most records sent in one request.
const batch = 512

// Tracer buffers and exports. The zero value is not usable; use New.
type Tracer struct {
	cfg    atomic.Pointer[Config]
	mu     sync.Mutex
	spans  []*Span
	logs   []record
	client *http.Client
	wake   chan struct{}

	spansSent, logsSent, spansDropped, logsDropped atomic.Int64
	// local receives finished sampled spans for WeManageIt's own trace
	// store (SetLocal), whether or not export to a collector is on.
	local      atomic.Pointer[localSink]
	statsMu                                        sync.Mutex
	last                                           time.Time
	lastErr                                        string
}

// New makes a tracer that exports nothing until configured. client sends
// exports; it must not trace its own requests.
func New(client *http.Client) *Tracer {
	t := &Tracer{client: client, wake: make(chan struct{}, 1)}
	t.cfg.Store(&Config{})
	return t
}

// Configure replaces the configuration; it applies to new spans at once.
func (t *Tracer) Configure(c Config) {
	if c.Service == "" {
		c.Service = "wemanageit"
	}
	if c.Ratio < 0 {
		c.Ratio = 0
	}
	if c.Ratio > 1 {
		c.Ratio = 1
	}
	t.cfg.Store(&c)
}

func (t *Tracer) config() *Config { return t.cfg.Load() }

// LocalSpan is a finished span handed to the local sink.
type LocalSpan struct {
	TraceID, SpanID, ParentSpanID string
	Name                          string
	Kind                          int
	Start, End                    time.Time
	Attrs                         map[string]string
	Status                        int
	StatusMessage                 string
	Service                       string
}

type localSink struct {
	ratio float64
	fn    func([]LocalSpan)
}

// SetLocal sends sampled spans (at least ratio of new traces) to fn as
// well as to any collector; nil fn turns it off.
func (t *Tracer) SetLocal(ratio float64, fn func([]LocalSpan)) {
	if fn == nil {
		t.local.Store(nil)
		return
	}
	t.local.Store(&localSink{ratio: ratio, fn: fn})
}

// Stats reports this process's exports.
func (t *Tracer) Stats() Stats {
	t.statsMu.Lock()
	defer t.statsMu.Unlock()
	s := Stats{Spans: t.spansSent.Load(), Logs: t.logsSent.Load(), DroppedSpans: t.spansDropped.Load(), DroppedLogs: t.logsDropped.Load(), LastError: t.lastErr}
	if !t.last.IsZero() {
		at := t.last
		s.LastExport = &at
	}
	return s
}

// SpanContext identifies a span and whether its trace is sampled.
type SpanContext struct {
	Trace   [16]byte
	Span    [8]byte
	Sampled bool
}

// Valid reports a non-zero trace and span.
func (c SpanContext) Valid() bool { return c.Trace != [16]byte{} && c.Span != [8]byte{} }

// Traceparent is the W3C traceparent header value.
func (c SpanContext) Traceparent() string {
	flags := "00"
	if c.Sampled {
		flags = "01"
	}
	return "00-" + hex.EncodeToString(c.Trace[:]) + "-" + hex.EncodeToString(c.Span[:]) + "-" + flags
}

// Parse reads a W3C traceparent header.
func Parse(h string) (SpanContext, bool) {
	var c SpanContext
	parts := strings.Split(strings.TrimSpace(h), "-")
	if len(parts) != 4 || len(parts[0]) != 2 || parts[0] == "ff" || len(parts[1]) != 32 || len(parts[2]) != 16 || len(parts[3]) != 2 {
		return c, false
	}
	if _, err := hex.Decode(c.Trace[:], []byte(parts[1])); err != nil {
		return c, false
	}
	if _, err := hex.Decode(c.Span[:], []byte(parts[2])); err != nil {
		return c, false
	}
	flags, err := strconv.ParseUint(parts[3], 16, 8)
	if err != nil || !c.Valid() {
		return SpanContext{}, false
	}
	c.Sampled = flags&1 == 1
	return c, true
}

// Span is one timed operation.
type Span struct {
	t      *Tracer
	ctx    SpanContext
	parent [8]byte
	name   string
	kind   Kind
	start  time.Time
	end    time.Time
	mu     sync.Mutex
	attrs  []attr
	status int
	msg    string
	ended  atomic.Bool
	// export is set for sampled spans while trace export is on.
	export bool
}

type attr struct {
	key   string
	value any
}

type spanKey struct{}
type remoteKey struct{}

// FromContext is the span ctx carries, or nil.
func FromContext(ctx context.Context) *Span {
	s, _ := ctx.Value(spanKey{}).(*Span)
	return s
}

// WithRemote marks ctx as continuing a trace started elsewhere.
func WithRemote(ctx context.Context, c SpanContext) context.Context {
	return context.WithValue(ctx, remoteKey{}, c)
}

// Context is the span context of ctx's span, or of the remote caller.
func Context(ctx context.Context) (SpanContext, bool) {
	if s := FromContext(ctx); s != nil {
		return s.ctx, true
	}
	c, ok := ctx.Value(remoteKey{}).(SpanContext)
	return c, ok
}

func randomBytes(b []byte) {
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
}

// Start begins a span, a child of ctx's span or remote caller when there
// is one. Unsampled spans cost little and are never exported, but still
// carry the trace onward.
func (t *Tracer) Start(ctx context.Context, name string, kind Kind) (context.Context, *Span) {
	c := t.config()
	s := &Span{t: t, name: name, kind: kind, start: time.Now()}
	if parent, ok := Context(ctx); ok && parent.Valid() {
		s.ctx.Trace, s.parent, s.ctx.Sampled = parent.Trace, parent.Span, parent.Sampled
	} else {
		randomBytes(s.ctx.Trace[:])
		// The ratio applies to the trace ID, so every service that sees
		// the trace decides the same way.
		ratio := c.Ratio
		if l := t.local.Load(); l != nil && l.ratio > ratio {
			ratio = l.ratio
		}
		s.ctx.Sampled = float64(binary.BigEndian.Uint64(s.ctx.Trace[8:])>>11)/float64(1<<53) < ratio
	}
	randomBytes(s.ctx.Span[:])
	s.export = s.ctx.Sampled && (c.Enabled && c.Traces || t.local.Load() != nil)
	return context.WithValue(ctx, spanKey{}, s), s
}

// Force samples the span whatever the ratio, while trace export is on.
func (s *Span) Force() {
	c := s.t.config()
	s.ctx.Sampled = true
	s.export = c.Enabled && c.Traces || s.t.local.Load() != nil
}

// Context is the span's identity.
func (s *Span) Context() SpanContext { return s.ctx }

// Set adds an attribute: a string, bool, int, int64 or float64.
func (s *Span) Set(key string, value any) {
	if s == nil || !s.export {
		return
	}
	s.mu.Lock()
	s.attrs = append(s.attrs, attr{key, value})
	s.mu.Unlock()
}

// Fail marks the span as failed with a message.
func (s *Span) Fail(message string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.status, s.msg = 2, message
	s.mu.Unlock()
}

// End finishes the span and queues it for export when sampled.
func (s *Span) End() {
	if s == nil || s.ended.Swap(true) {
		return
	}
	s.end = time.Now()
	if !s.export {
		return
	}
	t := s.t
	t.mu.Lock()
	if len(t.spans) >= MaxBuffered {
		t.mu.Unlock()
		t.spansDropped.Add(1)
		return
	}
	t.spans = append(t.spans, s)
	full := len(t.spans) >= batch
	t.mu.Unlock()
	if full {
		t.poke()
	}
}

func (t *Tracer) poke() {
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

type record struct {
	at      time.Time
	level   string
	source  string
	message string
	ctx     SpanContext
}

// Log queues a log record for export when log export is on.
func (t *Tracer) Log(ctx context.Context, at time.Time, level, source, message string) {
	c := t.config()
	if !c.Enabled || !c.Logs {
		return
	}
	r := record{at: at, level: level, source: source, message: message}
	if ctx != nil {
		r.ctx, _ = Context(ctx)
	}
	t.mu.Lock()
	if len(t.logs) >= MaxBuffered {
		t.mu.Unlock()
		t.logsDropped.Add(1)
		return
	}
	t.logs = append(t.logs, r)
	full := len(t.logs) >= batch
	t.mu.Unlock()
	if full {
		t.poke()
	}
}

// Run exports buffered records every five seconds, or sooner when a batch
// fills, until ctx ends; then it sends what is left.
func (t *Tracer) Run(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = t.Flush(c)
			cancel()
			return
		case <-tick.C:
		case <-t.wake:
		}
		_ = t.Flush(ctx)
	}
}

// Flush sends everything buffered now. A failed batch is dropped, so a
// collector that is down never grows Core's memory.
func (t *Tracer) Flush(ctx context.Context) error {
	var first error
	for {
		t.mu.Lock()
		spans := t.spans[:min(len(t.spans), batch)]
		t.spans = t.spans[len(spans):]
		logs := t.logs[:min(len(t.logs), batch)]
		t.logs = t.logs[len(logs):]
		t.mu.Unlock()
		if len(spans) == 0 && len(logs) == 0 {
			return first
		}
		c := t.config()
		if l := t.local.Load(); l != nil && len(spans) > 0 {
			l.fn(t.localSpans(c, spans))
		}
		if len(spans) > 0 && c.Enabled && c.Traces {
			if err := t.send(ctx, c, "/v1/traces", t.tracesJSON(c, spans)); err != nil {
				t.spansDropped.Add(int64(len(spans)))
				first = errors.Join(first, err)
			} else {
				t.spansSent.Add(int64(len(spans)))
			}
		}
		if len(logs) > 0 {
			if err := t.send(ctx, c, "/v1/logs", t.logsJSON(c, logs)); err != nil {
				t.logsDropped.Add(int64(len(logs)))
				first = errors.Join(first, err)
			} else {
				t.logsSent.Add(int64(len(logs)))
			}
		}
		t.statsMu.Lock()
		t.last = time.Now().UTC()
		t.lastErr = ""
		if first != nil {
			t.lastErr = first.Error()
		}
		t.statsMu.Unlock()
	}
}

// send posts one OTLP/HTTP JSON request.
func (t *Tracer) send(ctx context.Context, c *Config, path string, body []byte) error {
	if !c.Enabled || c.Endpoint == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(c.Endpoint, "/")+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "WeManageIt")
	for k, v := range c.Headers {
		req.Header.Set(k, v)
	}
	res, err := t.client.Do(req)
	if err != nil {
		return fmt.Errorf("The collector did not answer: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return fmt.Errorf("The collector answered HTTP %d to %s: %s", res.StatusCode, path, strings.TrimSpace(string(b)))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	return nil
}

// OTLP JSON: IDs are hex, 64-bit numbers are strings, and attributes are
// typed values.
type kv struct {
	Key   string         `json:"key"`
	Value map[string]any `json:"value"`
}

func value(v any) map[string]any {
	switch x := v.(type) {
	case string:
		return map[string]any{"stringValue": x}
	case bool:
		return map[string]any{"boolValue": x}
	case int:
		return map[string]any{"intValue": strconv.Itoa(x)}
	case int64:
		return map[string]any{"intValue": strconv.FormatInt(x, 10)}
	case float64:
		return map[string]any{"doubleValue": x}
	}
	return map[string]any{"stringValue": fmt.Sprint(v)}
}

func (t *Tracer) resource(c *Config) map[string]any {
	attrs := []kv{{"service.name", value(c.Service)}}
	if c.Version != "" {
		attrs = append(attrs, kv{"service.version", value(c.Version)})
	}
	if c.Instance != "" {
		attrs = append(attrs, kv{"service.instance.id", value(c.Instance)})
	}
	return map[string]any{"attributes": attrs}
}

var scope = map[string]any{"name": "wemanageit"}

func nanos(t time.Time) string { return strconv.FormatInt(t.UnixNano(), 10) }

func (t *Tracer) tracesJSON(c *Config, spans []*Span) []byte {
	out := make([]map[string]any, 0, len(spans))
	for _, s := range spans {
		s.mu.Lock()
		attrs := make([]kv, 0, len(s.attrs))
		for _, a := range s.attrs {
			attrs = append(attrs, kv{a.key, value(a.value)})
		}
		span := map[string]any{"traceId": hex.EncodeToString(s.ctx.Trace[:]), "spanId": hex.EncodeToString(s.ctx.Span[:]), "name": s.name, "kind": int(s.kind),
			"startTimeUnixNano": nanos(s.start), "endTimeUnixNano": nanos(s.end), "attributes": attrs}
		if s.parent != [8]byte{} {
			span["parentSpanId"] = hex.EncodeToString(s.parent[:])
		}
		if s.status != 0 {
			span["status"] = map[string]any{"code": s.status, "message": s.msg}
		}
		s.mu.Unlock()
		out = append(out, span)
	}
	b, _ := json.Marshal(map[string]any{"resourceSpans": []any{map[string]any{"resource": t.resource(c), "scopeSpans": []any{map[string]any{"scope": scope, "spans": out}}}}})
	return b
}

// severity maps service log levels to OTLP severity numbers.
var severity = map[string]int{"info": 9, "warn": 13, "error": 17}

func (t *Tracer) logsJSON(c *Config, logs []record) []byte {
	out := make([]map[string]any, 0, len(logs))
	for _, r := range logs {
		n := severity[r.level]
		if n == 0 {
			n = 9
		}
		l := map[string]any{"timeUnixNano": nanos(r.at), "observedTimeUnixNano": nanos(r.at), "severityNumber": n, "severityText": strings.ToUpper(r.level),
			"body": value(r.message), "attributes": []kv{{"wmi.source", value(r.source)}}}
		if r.ctx.Valid() {
			l["traceId"], l["spanId"] = hex.EncodeToString(r.ctx.Trace[:]), hex.EncodeToString(r.ctx.Span[:])
		}
		out = append(out, l)
	}
	b, _ := json.Marshal(map[string]any{"resourceLogs": []any{map[string]any{"resource": t.resource(c), "scopeLogs": []any{map[string]any{"scope": scope, "logRecords": out}}}}})
	return b
}

// localSpans converts spans for the local sink.
func (t *Tracer) localSpans(c *Config, spans []*Span) []LocalSpan {
	out := make([]LocalSpan, 0, len(spans))
	for _, s := range spans {
		s.mu.Lock()
		attrs := make(map[string]string, len(s.attrs))
		for _, a := range s.attrs {
			attrs[a.key] = fmt.Sprint(a.value)
		}
		ls := LocalSpan{TraceID: hex.EncodeToString(s.ctx.Trace[:]), SpanID: hex.EncodeToString(s.ctx.Span[:]), Name: s.name, Kind: int(s.kind),
			Start: s.start, End: s.end, Attrs: attrs, Status: s.status, StatusMessage: s.msg, Service: c.Service}
		if s.parent != [8]byte{} {
			ls.ParentSpanID = hex.EncodeToString(s.parent[:])
		}
		s.mu.Unlock()
		if ls.Service == "" {
			ls.Service = "wemanageit"
		}
		out = append(out, ls)
	}
	return out
}
