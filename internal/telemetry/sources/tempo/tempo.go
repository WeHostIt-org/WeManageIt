// Package tempo is the Grafana Tempo data source: trace lookup by ID,
// search by service, operation, tags and duration, and TraceQL passed
// through to /api/search.
package tempo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
	"wemanageit/internal/telemetry/sources/internal/tracing"
)

func init() {
	sources.Register(sources.Kind{
		ID:            "tempo",
		Name:          "Tempo",
		Description:   "Look up traces by ID in Grafana Tempo, search them by service, operation, tags and duration, or run a TraceQL query.",
		Caps:          sources.Capabilities{Traces: true, Tables: true},
		QueryLanguage: "traceql",
		SecretFields:  sourceutil.AuthSecrets(),
		SettingFields: append([]sources.SettingField{
			{Name: "orgID", Label: "Tenant (X-Scope-OrgID)", Type: "string", Help: "Sent as the X-Scope-OrgID header for multi-tenant Tempo."},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30."},
		}, sourceutil.AuthSettings()...),
		URLRequired: true,
		New:         New,
	})
}

// Source is a Tempo data source.
type Source struct {
	c *sourceutil.Client
}

// New builds a Tempo source.
func New(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
	c := sourceutil.NewClient(cfg, deps)
	c.Timeout = sourceutil.Timeout(cfg)
	if org := strings.TrimSpace(cfg.Setting("orgID")); org != "" {
		if strings.ContainsAny(org, "\r\n") {
			return nil, errors.New("the tenant must be a single line")
		}
		c.Headers = map[string]string{"X-Scope-OrgID": org}
	}
	return &Source{c: c}, nil
}

// otlpValue is an OTLP AnyValue.
type otlpValue struct {
	StringValue *string         `json:"stringValue"`
	IntValue    *flexInt        `json:"intValue"`
	DoubleValue *float64        `json:"doubleValue"`
	BoolValue   *bool           `json:"boolValue"`
	ArrayValue  json.RawMessage `json:"arrayValue"`
	KvlistValue json.RawMessage `json:"kvlistValue"`
	BytesValue  *string         `json:"bytesValue"`
}

// flexInt reads an int64 written as a JSON number or string.
type flexInt int64

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return err
	}
	*f = flexInt(n)
	return nil
}

type attr struct {
	Key   string    `json:"key"`
	Value otlpValue `json:"value"`
}

func (v otlpValue) any() any {
	switch {
	case v.StringValue != nil:
		return *v.StringValue
	case v.IntValue != nil:
		return int64(*v.IntValue)
	case v.DoubleValue != nil:
		return *v.DoubleValue
	case v.BoolValue != nil:
		return *v.BoolValue
	case v.BytesValue != nil:
		return *v.BytesValue
	case v.ArrayValue != nil:
		var x any
		_ = json.Unmarshal(v.ArrayValue, &x)
		return x
	case v.KvlistValue != nil:
		var x any
		_ = json.Unmarshal(v.KvlistValue, &x)
		return x
	}
	return nil
}

type otlpSpan struct {
	TraceID           string  `json:"traceId"`
	SpanID            string  `json:"spanId"`
	ParentSpanID      string  `json:"parentSpanId"`
	Name              string  `json:"name"`
	Kind              any     `json:"kind"`
	StartTimeUnixNano flexInt `json:"startTimeUnixNano"`
	EndTimeUnixNano   flexInt `json:"endTimeUnixNano"`
	Attributes        []attr  `json:"attributes"`
	Events            []struct {
		TimeUnixNano flexInt `json:"timeUnixNano"`
		Name         string  `json:"name"`
		Attributes   []attr  `json:"attributes"`
	} `json:"events"`
	Status struct {
		Code    any    `json:"code"`
		Message string `json:"message"`
	} `json:"status"`
}

type scopeSpans struct {
	Spans []otlpSpan `json:"spans"`
}

type resourceSpans struct {
	Resource struct {
		Attributes []attr `json:"attributes"`
	} `json:"resource"`
	ScopeSpans                  []scopeSpans `json:"scopeSpans"`
	InstrumentationLibrarySpans []scopeSpans `json:"instrumentationLibrarySpans"`
}

// traceBody is /api/traces/{id} (batches) or /api/v2/traces/{id}
// (trace.resourceSpans).
type traceBody struct {
	Batches       []resourceSpans `json:"batches"`
	ResourceSpans []resourceSpans `json:"resourceSpans"`
	Trace         *struct {
		ResourceSpans []resourceSpans `json:"resourceSpans"`
	} `json:"trace"`
}

func kvs(as []attr) []tracing.KV {
	out := make([]tracing.KV, 0, len(as))
	for _, a := range as {
		out = append(out, tracing.KV{Key: a.Key, Value: a.Value.any()})
	}
	return out
}

var kinds = map[string]string{"1": "internal", "2": "server", "3": "client", "4": "producer", "5": "consumer",
	"SPAN_KIND_INTERNAL": "internal", "SPAN_KIND_SERVER": "server", "SPAN_KIND_CLIENT": "client", "SPAN_KIND_PRODUCER": "producer", "SPAN_KIND_CONSUMER": "consumer"}

func enumText(v any) string {
	switch x := v.(type) {
	case float64:
		return strconv.Itoa(int(x))
	case string:
		return x
	}
	return ""
}

// Spans converts an OTLP JSON trace into trace frame spans.
func Spans(tb traceBody) []tracing.Span {
	batches := tb.Batches
	batches = append(batches, tb.ResourceSpans...)
	if tb.Trace != nil {
		batches = append(batches, tb.Trace.ResourceSpans...)
	}
	var out []tracing.Span
	for _, rs := range batches {
		service := ""
		for _, a := range rs.Resource.Attributes {
			if a.Key == "service.name" {
				service, _ = a.Value.any().(string)
			}
		}
		res := kvs(rs.Resource.Attributes)
		for _, ss := range append(rs.ScopeSpans, rs.InstrumentationLibrarySpans...) {
			for _, sp := range ss.Spans {
				s := tracing.Span{TraceID: tracing.HexID(sp.TraceID), SpanID: tracing.HexID(sp.SpanID), ParentSpanID: tracing.HexID(sp.ParentSpanID),
					OperationName: sp.Name, ServiceName: service, ServiceTags: res,
					StartTime: float64(sp.StartTimeUnixNano) / 1e6, Duration: float64(sp.EndTimeUnixNano-sp.StartTimeUnixNano) / 1e6,
					Tags: kvs(sp.Attributes), Kind: kinds[enumText(sp.Kind)]}
				switch enumText(sp.Status.Code) {
				case "1", "STATUS_CODE_OK":
					s.StatusCode = 1
				case "2", "STATUS_CODE_ERROR":
					s.StatusCode = 2
				}
				for _, e := range sp.Events {
					s.Logs = append(s.Logs, tracing.Log{Timestamp: float64(e.TimeUnixNano) / 1e6, Name: e.Name, Fields: kvs(e.Attributes)})
				}
				out = append(out, s)
			}
		}
	}
	return out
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
	query := strings.TrimSpace(t.Query)
	qt := t.QueryType
	if qt == "" {
		switch {
		case query == "":
			qt = "search"
		case tracing.IsTraceID(query):
			qt = "traceId"
		default:
			qt = "traceql"
		}
	}
	switch qt {
	case "traceId":
		id, err := tracing.TraceID(query)
		if err != nil {
			return model.Frame{}, err
		}
		var tb traceBody
		if err := s.c.JSON(ctx, http.MethodGet, "api/traces/"+id, nil, nil, &tb); err != nil {
			var he *sourceutil.HTTPError
			if errors.As(err, &he) && he.Status == http.StatusNotFound {
				return model.Frame{}, errors.New("trace not found")
			}
			return model.Frame{}, err
		}
		spans := Spans(tb)
		if len(spans) == 0 {
			return model.Frame{}, errors.New("trace not found")
		}
		f := tracing.Frame(refID, spans)
		f.Meta.ExecutedQuery = id
		return f, nil
	case "search", "traceql", "nativeSearch":
	default:
		return model.Frame{}, fmt.Errorf("unknown query type %q", qt)
	}
	p := url.Values{"limit": {strconv.Itoa(t.SearchLimit())},
		"start": {strconv.FormatInt(req.From.Unix(), 10)}, "end": {strconv.FormatInt(req.To.Unix(), 10)}}
	if qt == "traceql" {
		if query == "" {
			return model.Frame{}, errors.New("enter a TraceQL query")
		}
		p.Set("q", query)
	} else {
		tags := tracing.ParseTags(t.Tags)
		if t.Service != "" {
			tags["service.name"] = t.Service
		}
		if t.Operation != "" {
			tags["name"] = t.Operation
		}
		keys := make([]string, 0, len(tags))
		for k := range tags {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			v := tags[k]
			if strings.ContainsAny(v, " \"=") {
				v = strconv.Quote(v)
			}
			parts[i] = k + "=" + v
		}
		if len(parts) > 0 {
			p.Set("tags", strings.Join(parts, " "))
		}
		if t.MinDuration != "" {
			p.Set("minDuration", t.MinDuration)
		}
		if t.MaxDuration != "" {
			p.Set("maxDuration", t.MaxDuration)
		}
	}
	var res struct {
		Traces []struct {
			TraceID           string  `json:"traceID"`
			RootServiceName   string  `json:"rootServiceName"`
			RootTraceName     string  `json:"rootTraceName"`
			StartTimeUnixNano flexInt `json:"startTimeUnixNano"`
			DurationMs        float64 `json:"durationMs"`
		} `json:"traces"`
	}
	if err := s.c.JSON(ctx, http.MethodGet, "api/search", p, nil, &res); err != nil {
		return model.Frame{}, err
	}
	hits := make([]tracing.Summary, len(res.Traces))
	for i, tr := range res.Traces {
		hits[i] = tracing.Summary{TraceID: tr.TraceID, Service: tr.RootServiceName, Name: tr.RootTraceName,
			StartTime: int64(tr.StartTimeUnixNano) / 1e6, Duration: tr.DurationMs}
	}
	f := tracing.SearchFrame(refID, hits)
	f.Meta.ExecutedQuery = p.Get("q")
	if f.Meta.ExecutedQuery == "" {
		f.Meta.ExecutedQuery = p.Get("tags")
	}
	return f, nil
}

// Metadata lists services, operations (span names) and tags.
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	var path string
	switch req.What {
	case "services":
		path = "api/search/tag/service.name/values"
	case "operations":
		path = "api/search/tag/name/values"
	case "tags":
		path = "api/search/tags"
	case "values":
		if req.Label == "" {
			return nil, errors.New("choose a tag")
		}
		path = "api/search/tag/" + url.PathEscape(req.Label) + "/values"
	default:
		return nil, fmt.Errorf("unknown metadata %q", req.What)
	}
	var res struct {
		TagValues []string `json:"tagValues"`
		TagNames  []string `json:"tagNames"`
	}
	if err := s.c.JSON(ctx, http.MethodGet, path, nil, nil, &res); err != nil {
		return nil, s.c.Scrub(err)
	}
	out := append(res.TagValues, res.TagNames...)
	sort.Strings(out)
	return out, nil
}

// Health lists tags, which also checks authentication and the tenant.
func (s *Source) Health(ctx context.Context) error {
	return s.c.Scrub(s.c.JSON(ctx, http.MethodGet, "api/search/tags", nil, nil, nil))
}
