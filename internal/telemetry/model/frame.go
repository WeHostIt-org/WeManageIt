package model

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"
)

// FieldType is a frame column's type.
type FieldType string

const (
	FieldTime    FieldType = "time"
	FieldNumber  FieldType = "number"
	FieldString  FieldType = "string"
	FieldBoolean FieldType = "boolean"
	FieldOther   FieldType = "other" // JSON values
)

// Frame is a table of equal-length columns: the result shape of every query.
type Frame struct {
	Name   string    `json:"name,omitempty"`
	RefID  string    `json:"refId,omitempty"`
	Meta   FrameMeta `json:"meta"`
	Fields []Field   `json:"fields"`
}

// FrameMeta describes how a frame was produced.
type FrameMeta struct {
	// Type is timeseries-multi, timeseries-wide, table, logs, trace,
	// node-graph-nodes, node-graph-edges or numeric.
	Type            string   `json:"type,omitempty"`
	ExecutedQuery   string   `json:"executedQueryString,omitempty"`
	Notices         []Notice `json:"notices,omitempty"`
	PreferredVisual string   `json:"preferredVisualisationType,omitempty"`
	Stats           []Stat   `json:"stats,omitempty"`
	Custom          any      `json:"custom,omitempty"`
}

// Notice is a message attached to a result.
type Notice struct {
	Severity string `json:"severity"` // info, warning, error
	Text     string `json:"text"`
}

// Stat is a figure about the query (rows, bytes scanned, time).
type Stat struct {
	DisplayName string  `json:"displayName"`
	Value       float64 `json:"value"`
	Unit        string  `json:"unit,omitempty"`
}

// Field is one column. Values hold int64 (time, ms), *float64 (number,
// nil for null), string, bool or any (other).
type Field struct {
	Name   string            `json:"name"`
	Type   FieldType         `json:"type"`
	Labels map[string]string `json:"labels,omitempty"`
	Config map[string]any    `json:"config,omitempty"`
	Values []any             `json:"values"`
}

// Len is the number of rows.
func (f *Frame) Len() int {
	if len(f.Fields) == 0 {
		return 0
	}
	return len(f.Fields[0].Values)
}

// Num wraps a float for a number column, mapping NaN and stale markers to
// null.
func Num(v float64) any {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		if math.IsInf(v, 1) {
			return math.Inf(1)
		}
		if math.IsInf(v, -1) {
			return math.Inf(-1)
		}
		return nil
	}
	return v
}

// SeriesFrame turns one series into a two-column time series frame.
func SeriesFrame(refID string, s Series, legend string) Frame {
	ts := make([]any, len(s.Samples))
	vs := make([]any, len(s.Samples))
	for i, p := range s.Samples {
		ts[i] = p.T
		vs[i] = Num(p.V)
	}
	labels := map[string]string{}
	for _, l := range s.Labels {
		if l.Name != MetricName {
			labels[l.Name] = l.Value
		}
	}
	name := s.Labels.Get(MetricName)
	vf := Field{Name: "Value", Type: FieldNumber, Labels: labels, Values: vs}
	if legend != "" {
		vf.Config = map[string]any{"displayNameFromDS": legend}
	}
	return Frame{Name: name, RefID: refID, Meta: FrameMeta{Type: "timeseries-multi"},
		Fields: []Field{{Name: "Time", Type: FieldTime, Values: ts}, vf}}
}

// Legend expands {{label}} references in a legend format.
func Legend(format string, ls Labels) string {
	if format == "" || format == "__auto" {
		return ""
	}
	out := []byte{}
	for i := 0; i < len(format); i++ {
		if i+1 < len(format) && format[i] == '{' && format[i+1] == '{' {
			end := -1
			for j := i + 2; j+1 < len(format); j++ {
				if format[j] == '}' && format[j+1] == '}' {
					end = j
					break
				}
			}
			if end > 0 {
				name := trimSpace(format[i+2 : end])
				out = append(out, ls.Get(name)...)
				i = end + 1
				continue
			}
		}
		out = append(out, format[i])
	}
	return string(out)
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t') {
		s = s[:len(s)-1]
	}
	return s
}

// LogsFrame turns log lines into a logs frame (time, body, severity, labels,
// trace id, match offsets).
func LogsFrame(refID string, lines []LogLine) Frame {
	n := len(lines)
	ts, body, sev, lab, tid, id, matches := make([]any, n), make([]any, n), make([]any, n), make([]any, n), make([]any, n), make([]any, n), make([]any, n)
	for i, l := range lines {
		ts[i] = l.T / int64(time.Millisecond)
		body[i] = l.Body
		sev[i] = l.Severity
		m := l.Labels.Map()
		for k, v := range l.Attrs {
			if _, ok := m[k]; !ok {
				m[k] = v
			}
		}
		lab[i] = m
		tid[i] = l.TraceID
		id[i] = strconv.FormatInt(l.T, 10) + "_" + fmt.Sprint(i)
		matches[i] = l.Matches
	}
	return Frame{RefID: refID, Meta: FrameMeta{Type: "logs", PreferredVisual: "logs"}, Fields: []Field{
		{Name: "timestamp", Type: FieldTime, Values: ts},
		{Name: "body", Type: FieldString, Values: body},
		{Name: "severity", Type: FieldString, Values: sev},
		{Name: "labels", Type: FieldOther, Values: lab},
		{Name: "traceId", Type: FieldString, Values: tid},
		{Name: "id", Type: FieldString, Values: id},
		{Name: "matches", Type: FieldOther, Values: matches},
	}}
}

// TableFrame builds a table from rows of named values in column order.
func TableFrame(refID string, columns []string, types []FieldType, rows [][]any) Frame {
	fields := make([]Field, len(columns))
	for i, c := range columns {
		fields[i] = Field{Name: c, Type: types[i], Values: make([]any, 0, len(rows))}
	}
	for _, r := range rows {
		for i := range fields {
			var v any
			if i < len(r) {
				v = r[i]
			}
			fields[i].Values = append(fields[i].Values, v)
		}
	}
	return Frame{RefID: refID, Meta: FrameMeta{Type: "table"}, Fields: fields}
}

// SortSeries orders series by their label sets for stable output.
func SortSeries(ss []Series) {
	sort.Slice(ss, func(i, j int) bool { return ss[i].Labels.Key() < ss[j].Labels.Key() })
}
