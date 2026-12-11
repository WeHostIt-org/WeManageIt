// Package model holds the shapes shared by WeManageIt's telemetry: label
// sets, samples, series, log lines, spans and data frames (the result shape
// every data source returns, modelled on Grafana's so field configuration and
// transformations line up).
package model

import (
	"crypto/sha256"
	"math"
	"sort"
	"strings"
)

// Reserved labels are set by Core from the authenticated sender, never from
// a payload (see ingest).
const (
	MetricName  = "__name__"
	Environment = "wmi_environment"
	Tenant      = "wmi_tenant"
	Source      = "wmi_source"
	Agent       = "wmi_agent"
	// Owner is the tenant (platform tenancy, TN5) whose container a log
	// line or series came from: set by Core from the agent's record of the
	// container's ownership, never from a payload. Tenant above is a
	// workspace.
	Owner = "wmi_owner"
)

// Reserved reports whether name is a label only Core may set.
func Reserved(name string) bool {
	return name == Environment || name == Tenant || name == Source || name == Agent || name == Owner
}

// Label is one name and value.
type Label struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Labels is a label set sorted by name, with no empty values.
type Labels []Label

// FromMap builds a sorted label set, dropping empty values.
func FromMap(m map[string]string) Labels {
	ls := make(Labels, 0, len(m))
	for k, v := range m {
		if v != "" {
			ls = append(ls, Label{k, v})
		}
	}
	sort.Slice(ls, func(i, j int) bool { return ls[i].Name < ls[j].Name })
	return ls
}

// Map returns the labels as a map.
func (ls Labels) Map() map[string]string {
	m := make(map[string]string, len(ls))
	for _, l := range ls {
		m[l.Name] = l.Value
	}
	return m
}

// Get returns a label's value, or "".
func (ls Labels) Get(name string) string {
	for _, l := range ls {
		if l.Name == name {
			return l.Value
		}
	}
	return ""
}

// Has reports whether the label is present.
func (ls Labels) Has(name string) bool {
	for _, l := range ls {
		if l.Name == name {
			return true
		}
	}
	return false
}

// Copy returns an independent copy.
func (ls Labels) Copy() Labels { return append(Labels(nil), ls...) }

// With returns a copy with name set to value (removed when value is "").
func (ls Labels) With(name, value string) Labels {
	out := make(Labels, 0, len(ls)+1)
	done := false
	for _, l := range ls {
		if l.Name == name {
			if value != "" {
				out = append(out, Label{name, value})
			}
			done = true
			continue
		}
		if !done && l.Name > name {
			if value != "" {
				out = append(out, Label{name, value})
			}
			done = true
		}
		out = append(out, l)
	}
	if !done && value != "" {
		out = append(out, Label{name, value})
	}
	return out
}

// Without returns a copy without the named labels.
func (ls Labels) Without(names ...string) Labels {
	out := make(Labels, 0, len(ls))
outer:
	for _, l := range ls {
		for _, n := range names {
			if l.Name == n {
				continue outer
			}
		}
		out = append(out, l)
	}
	return out
}

// Only returns a copy with only the named labels.
func (ls Labels) Only(names ...string) Labels {
	out := make(Labels, 0, len(names))
	for _, l := range ls {
		for _, n := range names {
			if l.Name == n {
				out = append(out, l)
				break
			}
		}
	}
	return out
}

// String renders the set as {a="1", b="2"}, with the metric name in front.
func (ls Labels) String() string {
	var b strings.Builder
	name := ls.Get(MetricName)
	b.WriteString(name)
	b.WriteByte('{')
	first := true
	for _, l := range ls {
		if l.Name == MetricName {
			continue
		}
		if !first {
			b.WriteString(", ")
		}
		first = false
		b.WriteString(l.Name)
		b.WriteString(`="`)
		b.WriteString(strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(l.Value))
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String()
}

// Key is a stable identity for the set, usable as a map key.
func (ls Labels) Key() string {
	var b strings.Builder
	for _, l := range ls {
		b.WriteString(l.Name)
		b.WriteByte(0xff)
		b.WriteString(l.Value)
		b.WriteByte(0xfe)
	}
	return b.String()
}

// Hash is the 16-byte identity stored with a series.
func (ls Labels) Hash() []byte {
	h := sha256.Sum256([]byte(ls.Key()))
	return h[:16]
}

// Equal compares two sorted sets.
func (ls Labels) Equal(o Labels) bool {
	if len(ls) != len(o) {
		return false
	}
	for i := range ls {
		if ls[i] != o[i] {
			return false
		}
	}
	return true
}

// Sample is one value at a time in milliseconds since the epoch.
type Sample struct {
	T int64   `json:"t"`
	V float64 `json:"v"`
}

// StaleNaN marks a series as ended (Prometheus' staleness marker).
var StaleNaN = math.Float64frombits(0x7ff0000000000002)

// IsStale reports whether v is the staleness marker.
func IsStale(v float64) bool { return math.Float64bits(v) == 0x7ff0000000000002 }

// Series is a label set and its samples in time order.
type Series struct {
	Labels  Labels   `json:"labels"`
	Samples []Sample `json:"samples"`
}

// Exemplar links a sample to a trace.
type Exemplar struct {
	Labels Labels  `json:"labels"`
	T      int64   `json:"t"`
	V      float64 `json:"v"`
}

// LogLine is one log record.
type LogLine struct {
	T        int64             `json:"t"` // nanoseconds since the epoch
	Labels   Labels            `json:"labels"`
	Severity string            `json:"severity"`
	Body     string            `json:"body"`
	Attrs    map[string]string `json:"attrs,omitempty"`
	TraceID  string            `json:"traceId,omitempty"`
	SpanID   string            `json:"spanId,omitempty"`
	// Matches are byte offsets of the line filters' matches in Body.
	Matches []Match `json:"matches,omitempty"`
}

// Match is a highlighted range [Start, End) of a log body.
type Match struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Severity numbers follow OpenTelemetry's ranges.
var severities = []string{"trace", "debug", "info", "warn", "error", "fatal"}

// SeverityNumber maps a level word to OpenTelemetry's severity number base.
func SeverityNumber(level string) int {
	switch strings.ToLower(level) {
	case "trace":
		return 1
	case "debug":
		return 5
	case "info", "information", "notice":
		return 9
	case "warn", "warning":
		return 13
	case "error", "err", "critical", "crit", "alert", "emerg":
		return 17
	case "fatal", "panic":
		return 21
	}
	return 0
}

// SeverityText maps an OpenTelemetry severity number to a level word.
func SeverityText(n int) string {
	if n <= 0 {
		return ""
	}
	i := (n - 1) / 4
	if i >= len(severities) {
		i = len(severities) - 1
	}
	return severities[i]
}

// Span is one trace span.
type Span struct {
	TraceID      string            `json:"traceId"`
	SpanID       string            `json:"spanId"`
	ParentSpanID string            `json:"parentSpanId,omitempty"`
	Service      string            `json:"service"`
	Name         string            `json:"name"`
	Kind         int               `json:"kind"`
	Start        int64             `json:"start"`    // ns since epoch
	Duration     int64             `json:"duration"` // ns
	Status       int               `json:"status"`   // 0 unset, 1 ok, 2 error
	StatusText   string            `json:"statusMessage,omitempty"`
	Attrs        map[string]string `json:"attributes,omitempty"`
	Resource     map[string]string `json:"resource,omitempty"`
	Events       []SpanEvent       `json:"events,omitempty"`
	Links        []SpanLink        `json:"links,omitempty"`
	Labels       Labels            `json:"-"` // reserved scope labels
}

// SpanEvent is a timed event inside a span.
type SpanEvent struct {
	T     int64             `json:"t"`
	Name  string            `json:"name"`
	Attrs map[string]string `json:"attributes,omitempty"`
}

// SpanLink points to another span.
type SpanLink struct {
	TraceID string `json:"traceId"`
	SpanID  string `json:"spanId"`
}
