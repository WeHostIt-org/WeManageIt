// Package zipkin is the Zipkin data source: trace lookup by ID and trace
// search through Zipkin's v2 HTTP API (Zipkin itself, and servers that
// serve the same API).
package zipkin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
	"wemanageit/internal/telemetry/sources/internal/tracing"
)

func init() {
	sources.Register(sources.Kind{
		ID:            "zipkin",
		Name:          "Zipkin",
		Description:   "Look up a trace by its ID or search traces by service, span name, tags and duration in Zipkin.",
		Caps:          sources.Capabilities{Traces: true, Tables: true},
		QueryLanguage: "traceql",
		SecretFields:  sourceutil.AuthSecrets(),
		SettingFields: append([]sources.SettingField{
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30."},
		}, sourceutil.AuthSettings()...),
		URLRequired: true,
		New: func(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
			c := sourceutil.NewClient(cfg, deps)
			c.Timeout = sourceutil.Timeout(cfg)
			return &Source{c: c}, nil
		},
	})
}

// Source is a Zipkin data source.
type Source struct {
	c *sourceutil.Client
}

type endpoint struct {
	ServiceName string `json:"serviceName"`
	IPv4        string `json:"ipv4"`
	IPv6        string `json:"ipv6"`
	Port        int    `json:"port"`
}

// Span is a Zipkin v2 span.
type Span struct {
	TraceID        string    `json:"traceId"`
	ID             string    `json:"id"`
	ParentID       string    `json:"parentId"`
	Name           string    `json:"name"`
	Kind           string    `json:"kind"`
	Timestamp      int64     `json:"timestamp"` // µs
	Duration       int64     `json:"duration"`  // µs
	LocalEndpoint  *endpoint `json:"localEndpoint"`
	RemoteEndpoint *endpoint `json:"remoteEndpoint"`
	Annotations    []struct {
		Timestamp int64  `json:"timestamp"`
		Value     string `json:"value"`
	} `json:"annotations"`
	Tags map[string]string `json:"tags"`
}

// Query runs every visible target.
func (s *Source) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var frames []model.Frame
	for _, q := range sourceutil.Visible(req.Queries) {
		f, err := s.query(ctx, req, q)
		if err != nil {
			return nil, s.c.Scrub(fmt.Errorf("query %s: %w", sourceutil.RefID(q), err))
		}
		frames = append(frames, f)
	}
	return frames, nil
}

func (s *Source) query(ctx context.Context, req sources.Request, q sources.Query) (model.Frame, error) {
	var t tracing.Target
	if err := sourceutil.Decode(q, &t); err != nil {
		return model.Frame{}, err
	}
	refID := sourceutil.RefID(q)
	qt := strings.ToLower(t.QueryType)
	if qt == "traceid" || qt == "" && strings.TrimSpace(t.Query) != "" {
		id, err := tracing.TraceID(t.Query)
		if err != nil {
			return model.Frame{}, err
		}
		var spans []Span
		if err := s.c.JSON(ctx, http.MethodGet, "api/v2/trace/"+id, nil, nil, &spans); err != nil {
			var he *sourceutil.HTTPError
			if errors.As(err, &he) && he.Status == http.StatusNotFound {
				return model.Frame{}, errors.New("trace not found")
			}
			return model.Frame{}, err
		}
		if len(spans) == 0 {
			return model.Frame{}, errors.New("trace not found")
		}
		f := tracing.Frame(refID, Spans(spans))
		f.Meta.ExecutedQuery = id
		return f, nil
	}
	if t.Service == "" {
		return model.Frame{}, errors.New("choose a service to search")
	}
	lookback := req.To.Sub(req.From)
	if lookback <= 0 {
		lookback = time.Hour
	}
	p := url.Values{"serviceName": {t.Service}, "limit": {strconv.Itoa(t.SearchLimit())},
		"endTs": {strconv.FormatInt(req.To.UnixMilli(), 10)}, "lookback": {strconv.FormatInt(lookback.Milliseconds(), 10)}}
	if t.Operation != "" {
		p.Set("spanName", t.Operation)
	}
	if tags := tracing.ParseTags(t.Tags); len(tags) > 0 {
		keys := make([]string, 0, len(tags))
		for k := range tags {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			if tags[k] == "" {
				parts = append(parts, k)
			} else {
				parts = append(parts, k+"="+tags[k])
			}
		}
		p.Set("annotationQuery", strings.Join(parts, " and "))
	}
	for name, v := range map[string]string{"minDuration": t.MinDuration, "maxDuration": t.MaxDuration} {
		if v = strings.TrimSpace(v); v != "" {
			d, err := parseDuration(v)
			if err != nil {
				return model.Frame{}, fmt.Errorf("%s %q is not a duration", name, v)
			}
			p.Set(name, strconv.FormatInt(d.Microseconds(), 10))
		}
	}
	var traces [][]Span
	if err := s.c.JSON(ctx, http.MethodGet, "api/v2/traces", p, nil, &traces); err != nil {
		return model.Frame{}, err
	}
	hits := make([]tracing.Summary, 0, len(traces))
	for _, tr := range traces {
		if len(tr) > 0 {
			hits = append(hits, summarize(tr))
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].StartTime > hits[j].StartTime })
	f := tracing.SearchFrame(refID, hits)
	f.Meta.ExecutedQuery = p.Encode()
	return f, nil
}

func parseDuration(v string) (time.Duration, error) {
	if d, err := time.ParseDuration(v); err == nil {
		return d, nil
	}
	return promql.ParseDuration(v)
}

func service(e *endpoint) string {
	if e == nil {
		return ""
	}
	return e.ServiceName
}

// Spans converts Zipkin spans into trace frame spans. Shared spans (the
// client and server halves with one ID) are kept as two spans, the server
// half below the client half.
func Spans(in []Span) []tracing.Span {
	out := make([]tracing.Span, 0, len(in))
	seen := map[string]bool{}
	for _, sp := range in {
		id := sp.ID
		parent := sp.ParentID
		if seen[id] && strings.EqualFold(sp.Kind, "SERVER") {
			parent, id = sp.ID, sp.ID+"-server"
		}
		seen[sp.ID] = true
		s := tracing.Span{TraceID: tracing.HexID(sp.TraceID), SpanID: id, ParentSpanID: parent, OperationName: sp.Name,
			ServiceName: service(sp.LocalEndpoint), StartTime: float64(sp.Timestamp) / 1000, Duration: float64(sp.Duration) / 1000,
			Kind: strings.ToLower(sp.Kind)}
		keys := make([]string, 0, len(sp.Tags))
		for k := range sp.Tags {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			s.Tags = append(s.Tags, tracing.KV{Key: k, Value: sp.Tags[k]})
			if k == "error" {
				s.StatusCode = 2
			}
		}
		if sp.LocalEndpoint != nil {
			if sp.LocalEndpoint.IPv4 != "" {
				s.ServiceTags = append(s.ServiceTags, tracing.KV{Key: "ipv4", Value: sp.LocalEndpoint.IPv4})
			}
			if sp.LocalEndpoint.Port != 0 {
				s.ServiceTags = append(s.ServiceTags, tracing.KV{Key: "port", Value: sp.LocalEndpoint.Port})
			}
		}
		if r := service(sp.RemoteEndpoint); r != "" {
			s.Tags = append(s.Tags, tracing.KV{Key: "remote.service", Value: r})
		}
		for _, a := range sp.Annotations {
			s.Logs = append(s.Logs, tracing.Log{Timestamp: float64(a.Timestamp) / 1000, Name: a.Value, Fields: []tracing.KV{{Key: "annotation", Value: a.Value}}})
		}
		out = append(out, s)
	}
	return out
}

func summarize(tr []Span) tracing.Summary {
	h := tracing.Summary{TraceID: tracing.HexID(tr[0].TraceID)}
	var start, end int64
	for i, sp := range tr {
		if i == 0 || sp.Timestamp < start {
			start = sp.Timestamp
		}
		if e := sp.Timestamp + sp.Duration; e > end {
			end = e
		}
		if sp.ParentID == "" && h.Name == "" {
			h.Name, h.Service = sp.Name, service(sp.LocalEndpoint)
		}
	}
	if h.Name == "" {
		h.Name, h.Service = tr[0].Name, service(tr[0].LocalEndpoint)
	}
	h.StartTime = start / 1000
	h.Duration = float64(end-start) / 1000
	return h
}

// Metadata lists services, and span names of Params["service"] (or Label).
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	var out []string
	var err error
	switch req.What {
	case "services":
		err = s.c.JSON(ctx, http.MethodGet, "api/v2/services", nil, nil, &out)
	case "operations", "spans":
		svc := req.Params["service"]
		if svc == "" {
			svc = req.Label
		}
		if svc == "" {
			return nil, errors.New("choose a service")
		}
		err = s.c.JSON(ctx, http.MethodGet, "api/v2/spans", url.Values{"serviceName": {svc}}, nil, &out)
	default:
		return nil, fmt.Errorf("unknown metadata %q", req.What)
	}
	if err != nil {
		return nil, s.c.Scrub(err)
	}
	sort.Strings(out)
	return out, nil
}

// Health lists services.
func (s *Source) Health(ctx context.Context) error {
	var out []string
	return s.c.Scrub(s.c.JSON(ctx, http.MethodGet, "api/v2/services", nil, nil, &out))
}
