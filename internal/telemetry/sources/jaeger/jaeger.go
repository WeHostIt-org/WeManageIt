// Package jaeger is the Jaeger data source: trace lookup by ID and trace
// search through the Jaeger query service's HTTP API.
package jaeger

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
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
	"wemanageit/internal/telemetry/sources/internal/tracing"
)

func init() {
	sources.Register(sources.Kind{
		ID:            "jaeger",
		Name:          "Jaeger",
		Description:   "Look up a trace by its ID or search traces by service, operation, tags and duration in a Jaeger query service.",
		Caps:          sources.Capabilities{Traces: true, Tables: true},
		QueryLanguage: "traceql",
		SecretFields:  sourceutil.AuthSecrets(),
		SettingFields: append([]sources.SettingField{
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30."},
		}, sourceutil.AuthSettings()...),
		URLRequired: true,
		New:         New,
	})
}

// Source is a Jaeger data source.
type Source struct {
	c *sourceutil.Client
}

// New builds a Jaeger source.
func New(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
	c := sourceutil.NewClient(cfg, deps)
	c.Timeout = sourceutil.Timeout(cfg)
	return &Source{c: c}, nil
}

type kv struct {
	Key   string `json:"key"`
	Type  string `json:"type"`
	Value any    `json:"value"`
}

type trace struct {
	TraceID string `json:"traceID"`
	Spans   []struct {
		TraceID       string `json:"traceID"`
		SpanID        string `json:"spanID"`
		OperationName string `json:"operationName"`
		References    []struct {
			RefType string `json:"refType"`
			TraceID string `json:"traceID"`
			SpanID  string `json:"spanID"`
		} `json:"references"`
		StartTime int64 `json:"startTime"` // µs
		Duration  int64 `json:"duration"`  // µs
		Tags      []kv  `json:"tags"`
		Logs      []struct {
			Timestamp int64 `json:"timestamp"`
			Fields    []kv  `json:"fields"`
		} `json:"logs"`
		ProcessID string `json:"processID"`
	} `json:"spans"`
	Processes map[string]struct {
		ServiceName string `json:"serviceName"`
		Tags        []kv   `json:"tags"`
	} `json:"processes"`
}

type envelope struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	} `json:"errors"`
}

func (s *Source) get(ctx context.Context, path string, q url.Values, out any) error {
	var env envelope
	if err := s.c.JSON(ctx, http.MethodGet, path, q, nil, &env); err != nil {
		return err
	}
	if len(env.Errors) > 0 {
		return errors.New(s.c.Redact(env.Errors[0].Msg))
	}
	if out != nil && len(env.Data) > 0 {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return errors.New("Jaeger's answer could not be read")
		}
	}
	return nil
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
	if t.QueryType == "traceId" || t.QueryType == "" && strings.TrimSpace(t.Query) != "" {
		id, err := tracing.TraceID(t.Query)
		if err != nil {
			return model.Frame{}, err
		}
		var traces []trace
		if err := s.get(ctx, "api/traces/"+id, nil, &traces); err != nil {
			var he *sourceutil.HTTPError
			if errors.As(err, &he) && he.Status == http.StatusNotFound {
				return model.Frame{}, errors.New("trace not found")
			}
			return model.Frame{}, err
		}
		if len(traces) == 0 {
			return model.Frame{}, errors.New("trace not found")
		}
		f := tracing.Frame(refID, Spans(traces[0]))
		f.Meta.ExecutedQuery = id
		return f, nil
	}
	if t.Service == "" {
		return model.Frame{}, errors.New("choose a service to search")
	}
	p := url.Values{"service": {t.Service}, "limit": {strconv.Itoa(t.SearchLimit())},
		"start": {strconv.FormatInt(req.From.UnixMicro(), 10)}, "end": {strconv.FormatInt(req.To.UnixMicro(), 10)}}
	if t.Operation != "" {
		p.Set("operation", t.Operation)
	}
	if tags := tracing.ParseTags(t.Tags); len(tags) > 0 {
		b, _ := json.Marshal(tags)
		p.Set("tags", string(b))
	}
	for name, v := range map[string]string{"minDuration": t.MinDuration, "maxDuration": t.MaxDuration} {
		if v = strings.TrimSpace(v); v != "" {
			if _, err := time.ParseDuration(v); err != nil {
				if _, perr := promql.ParseDuration(v); perr != nil {
					return model.Frame{}, fmt.Errorf("%s %q is not a duration", name, v)
				}
			}
			p.Set(name, v)
		}
	}
	var traces []trace
	if err := s.get(ctx, "api/traces", p, &traces); err != nil {
		return model.Frame{}, err
	}
	hits := make([]tracing.Summary, 0, len(traces))
	for _, tr := range traces {
		hits = append(hits, summarize(tr))
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].StartTime > hits[j].StartTime })
	f := tracing.SearchFrame(refID, hits)
	f.Meta.ExecutedQuery = p.Encode()
	return f, nil
}

func tags(kvs []kv) []tracing.KV {
	out := make([]tracing.KV, len(kvs))
	for i, k := range kvs {
		out[i] = tracing.KV{Key: k.Key, Value: k.Value}
	}
	return out
}

// Spans converts a Jaeger trace into trace frame spans.
func Spans(tr trace) []tracing.Span {
	out := make([]tracing.Span, 0, len(tr.Spans))
	for _, sp := range tr.Spans {
		s := tracing.Span{TraceID: sp.TraceID, SpanID: sp.SpanID, OperationName: sp.OperationName,
			StartTime: float64(sp.StartTime) / 1000, Duration: float64(sp.Duration) / 1000, Tags: tags(sp.Tags)}
		for _, r := range sp.References {
			if r.RefType == "CHILD_OF" || s.ParentSpanID == "" {
				s.ParentSpanID = r.SpanID
			}
		}
		if p, ok := tr.Processes[sp.ProcessID]; ok {
			s.ServiceName = p.ServiceName
			s.ServiceTags = tags(p.Tags)
		}
		for _, l := range sp.Logs {
			s.Logs = append(s.Logs, tracing.Log{Timestamp: float64(l.Timestamp) / 1000, Fields: tags(l.Fields)})
		}
		for _, t := range sp.Tags {
			switch t.Key {
			case "span.kind":
				s.Kind, _ = t.Value.(string)
			case "error":
				if b, _ := t.Value.(bool); b {
					s.StatusCode = 2
				}
			}
		}
		out = append(out, s)
	}
	return out
}

func summarize(tr trace) tracing.Summary {
	h := tracing.Summary{TraceID: tr.TraceID}
	var start, end int64
	for i, sp := range tr.Spans {
		if i == 0 || sp.StartTime < start {
			start = sp.StartTime
		}
		if e := sp.StartTime + sp.Duration; e > end {
			end = e
		}
		if len(sp.References) == 0 {
			h.Name = sp.OperationName
			if p, ok := tr.Processes[sp.ProcessID]; ok {
				h.Service = p.ServiceName
			}
		}
	}
	if h.Name == "" && len(tr.Spans) > 0 {
		h.Name = tr.Spans[0].OperationName
	}
	h.StartTime = start / 1000
	h.Duration = float64(end-start) / 1000
	return h
}

// Metadata lists services, and operations of Params["service"] (or Label).
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	var out []string
	var err error
	switch req.What {
	case "services":
		err = s.get(ctx, "api/services", nil, &out)
	case "operations":
		svc := req.Params["service"]
		if svc == "" {
			svc = req.Label
		}
		if svc == "" {
			return nil, errors.New("choose a service")
		}
		err = s.get(ctx, "api/services/"+url.PathEscape(svc)+"/operations", nil, &out)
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
	return s.c.Scrub(s.get(ctx, "api/services", nil, nil))
}
