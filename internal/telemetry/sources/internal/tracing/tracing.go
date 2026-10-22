// Package tracing holds what the external trace sources (Jaeger, Tempo)
// share: the trace frame, the search result table and target parsing.
package tracing

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"sort"
	"strings"

	"wemanageit/internal/telemetry/model"
)

// KV is a tag as the trace view expects it.
type KV struct {
	Key   string `json:"key"`
	Value any    `json:"value"`
}

// Log is a span event.
type Log struct {
	Timestamp float64 `json:"timestamp"` // ms
	Name      string  `json:"name,omitempty"`
	Fields    []KV    `json:"fields"`
}

// Span is one span of a trace frame.
type Span struct {
	TraceID       string
	SpanID        string
	ParentSpanID  string
	OperationName string
	ServiceName   string
	StartTime     float64 // ms
	Duration      float64 // ms
	Tags          []KV
	Logs          []Log
	ServiceTags   []KV
	Kind          string
	StatusCode    int
}

// Target is a trace query target.
type Target struct {
	QueryType   string `json:"queryType"` // traceId, search, traceql
	Query       string `json:"query"`
	Service     string `json:"service"`
	Operation   string `json:"operation"`
	Tags        string `json:"tags"`
	MinDuration string `json:"minDuration"`
	MaxDuration string `json:"maxDuration"`
	Limit       int    `json:"limit"`
}

var traceID = regexp.MustCompile(`^[0-9a-fA-F]{1,32}$`)

// TraceID validates and normalizes a trace ID (hex, at most 32 digits).
func TraceID(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !traceID.MatchString(s) {
		return "", errors.New("a trace ID is 1 to 32 hexadecimal digits")
	}
	return strings.ToLower(s), nil
}

// IsTraceID reports whether s looks like a trace ID.
func IsTraceID(s string) bool { return traceID.MatchString(strings.TrimSpace(s)) }

// SearchLimit returns the search limit: 20 by default, at most 1000.
func (t Target) SearchLimit() int {
	switch {
	case t.Limit <= 0:
		return 20
	case t.Limit > 1000:
		return 1000
	}
	return t.Limit
}

// ParseTags reads "k=v k2=\"v 2\"" (logfmt-like) into a map.
func ParseTags(s string) map[string]string {
	out := map[string]string{}
	s = strings.TrimSpace(s)
	for len(s) > 0 {
		eq := strings.IndexByte(s, '=')
		if eq <= 0 {
			break
		}
		key := strings.TrimSpace(s[:eq])
		rest := s[eq+1:]
		var val string
		if strings.HasPrefix(rest, `"`) {
			end := strings.IndexByte(rest[1:], '"')
			if end < 0 {
				val, s = rest[1:], ""
			} else {
				val, s = rest[1:end+1], rest[end+2:]
			}
		} else {
			end := strings.IndexAny(rest, " \t")
			if end < 0 {
				val, s = rest, ""
			} else {
				val, s = rest[:end], rest[end:]
			}
		}
		out[key] = val
		s = strings.TrimSpace(s)
	}
	return out
}

// HexID converts an ID that may be base64 (OTLP JSON) to hex.
func HexID(s string) string {
	if s == "" {
		return ""
	}
	if IsTraceID(s) && (len(s) == 16 || len(s) == 32) {
		return strings.ToLower(s)
	}
	if b, err := base64.StdEncoding.DecodeString(s); err == nil {
		return hex.EncodeToString(b)
	}
	return strings.ToLower(s)
}

// Frame builds the trace frame the trace view reads.
func Frame(refID string, spans []Span) model.Frame {
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].StartTime < spans[j].StartTime })
	n := len(spans)
	cols := map[string][]any{}
	names := []string{"traceID", "spanID", "parentSpanID", "operationName", "serviceName", "serviceTags", "startTime", "duration", "logs", "tags", "kind", "statusCode"}
	for _, c := range names {
		cols[c] = make([]any, n)
	}
	for i, s := range spans {
		cols["traceID"][i] = s.TraceID
		cols["spanID"][i] = s.SpanID
		cols["parentSpanID"][i] = s.ParentSpanID
		cols["operationName"][i] = s.OperationName
		cols["serviceName"][i] = s.ServiceName
		cols["serviceTags"][i] = nonNil(s.ServiceTags)
		cols["startTime"][i] = s.StartTime
		cols["duration"][i] = s.Duration
		logs := s.Logs
		if logs == nil {
			logs = []Log{}
		}
		cols["logs"][i] = logs
		cols["tags"][i] = nonNil(s.Tags)
		cols["kind"][i] = s.Kind
		cols["statusCode"][i] = float64(s.StatusCode)
	}
	types := map[string]model.FieldType{"startTime": model.FieldNumber, "duration": model.FieldNumber, "statusCode": model.FieldNumber,
		"serviceTags": model.FieldOther, "logs": model.FieldOther, "tags": model.FieldOther}
	f := model.Frame{RefID: refID, Name: "Trace", Meta: model.FrameMeta{Type: "trace", PreferredVisual: "trace"}}
	for _, c := range names {
		t, ok := types[c]
		if !ok {
			t = model.FieldString
		}
		f.Fields = append(f.Fields, model.Field{Name: c, Type: t, Values: cols[c]})
	}
	return f
}

func nonNil(kv []KV) []KV {
	if kv == nil {
		return []KV{}
	}
	return kv
}

// Summary is one search hit.
type Summary struct {
	TraceID   string
	Name      string // root service: root operation
	Service   string
	StartTime int64 // ms
	Duration  float64
}

// SearchFrame lists search hits as a table.
func SearchFrame(refID string, hits []Summary) model.Frame {
	rows := make([][]any, len(hits))
	for i, h := range hits {
		rows[i] = []any{h.TraceID, h.Service, h.Name, h.StartTime, h.Duration}
	}
	f := model.TableFrame(refID, []string{"traceID", "traceService", "traceName", "startTime", "duration"},
		[]model.FieldType{model.FieldString, model.FieldString, model.FieldString, model.FieldTime, model.FieldNumber}, rows)
	f.Name = "Traces"
	f.Fields[4].Config = map[string]any{"unit": "ms"}
	return f
}
