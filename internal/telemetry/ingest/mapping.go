package ingest

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/telemetry/model"
)

// Generic HTTP push: a user-defined mapping from JSON, NDJSON, CSV or
// form-encoded bodies to metrics or log lines. Paths are a small JSONPath
// subset: $ (the record), .name, ['name'], [n] and, in Records only, [*].
// A path may leave out the leading "$.". A CSV record's paths are its
// column names.

// Mapping is an HTTP ingest endpoint's field mapping.
type Mapping struct {
	// Format is json, ndjson, csv or form; or auto, for messages: JSON when
	// it is, else text, whose one path is $.
	Format string `json:"format"`
	// Signal is metrics or logs.
	Signal string `json:"signal"`
	// Records points at the list of records in a JSON body, such as
	// $.items[*]; empty takes the body itself (each element of a list, or
	// the one object).
	Records string `json:"records,omitempty"`
	// Time is the timestamp's path; empty uses the time of arrival.
	Time string `json:"time,omitempty"`
	// TimeFormat is auto, rfc3339, unix, unix_ms, unix_us or unix_ns.
	TimeFormat string `json:"timeFormat,omitempty"`
	// Metrics: one sample per entry and record.
	Metrics []MetricMap `json:"metrics,omitempty"`
	// Labels map label names to paths (for both signals).
	Labels map[string]string `json:"labels,omitempty"`
	// Body is the log line: a path, or text with {{path}} placeholders.
	Body string `json:"body,omitempty"`
	// Level is the path of the log level; empty detects it from the line.
	Level string `json:"level,omitempty"`
}

// MetricMap is one metric taken from each record.
type MetricMap struct {
	// Name is the metric name; NamePath takes it from the record instead.
	Name     string `json:"name,omitempty"`
	NamePath string `json:"namePath,omitempty"`
	// Value is the number's path.
	Value string `json:"value"`
	// Counter stores the metric as a counter rather than a gauge.
	Counter bool `json:"counter,omitempty"`
}

// MaxRecords caps the records one request may hold.
const MaxRecords = 50000

// Check validates a mapping.
func (m Mapping) Check() error {
	switch m.Format {
	case "json", "ndjson", "csv", "form", "auto":
	default:
		return errors.New("format: json, ndjson, csv, form or auto")
	}
	switch m.TimeFormat {
	case "", "auto", "rfc3339", "unix", "unix_ms", "unix_us", "unix_ns":
	default:
		return errors.New("timeFormat: auto, rfc3339, unix, unix_ms, unix_us or unix_ns")
	}
	paths := []string{m.Time, m.Level}
	switch m.Signal {
	case "metrics":
		if len(m.Metrics) == 0 {
			return errors.New("metrics: map at least one value")
		}
		if len(m.Metrics) > 100 {
			return errors.New("metrics: at most 100")
		}
		for _, x := range m.Metrics {
			if (x.Name == "") == (x.NamePath == "") {
				return errors.New("metrics: give each a name or a name path")
			}
			if x.Name != "" && sanitizeMetricName(x.Name) != x.Name {
				return fmt.Errorf("metrics: %q is not a valid metric name", x.Name)
			}
			if x.Value == "" {
				return errors.New("metrics: each needs a value path")
			}
			paths = append(paths, x.NamePath, x.Value)
		}
	case "logs":
		if m.Body == "" {
			return errors.New("body: give the log line's path")
		}
		if !strings.Contains(m.Body, "{{") {
			paths = append(paths, m.Body)
		}
	default:
		return errors.New("signal: metrics or logs")
	}
	if len(m.Labels) > 50 {
		return errors.New("labels: at most 50")
	}
	for k, p := range m.Labels {
		if !validLabelName(k) || model.Reserved(k) || k == model.MetricName {
			return fmt.Errorf("labels: %q is not a label you can set", k)
		}
		paths = append(paths, p)
	}
	for _, p := range paths {
		if p == "" {
			continue
		}
		if _, err := parsePath(p, false); err != nil {
			return fmt.Errorf("path %q: %w", p, err)
		}
	}
	if m.Records != "" {
		if _, err := parsePath(m.Records, true); err != nil {
			return fmt.Errorf("records %q: %w", m.Records, err)
		}
	}
	return nil
}

// pathStep is one step of a path: a key, an index, or every element.
type pathStep struct {
	key   string
	index int
	all   bool
	isKey bool
}

func parsePath(p string, allowAll bool) ([]pathStep, error) {
	p = strings.TrimSpace(p)
	switch {
	case p == "$" || p == "":
		return nil, nil
	case strings.HasPrefix(p, "$."):
		p = p[1:]
	case strings.HasPrefix(p, "$["):
		p = p[1:]
	case !strings.HasPrefix(p, ".") && !strings.HasPrefix(p, "["):
		p = "." + p
	}
	var steps []pathStep
	for p != "" {
		switch p[0] {
		case '.':
			p = p[1:]
			end := strings.IndexAny(p, ".[")
			if end < 0 {
				end = len(p)
			}
			if end == 0 {
				return nil, errors.New("empty name")
			}
			steps = append(steps, pathStep{key: p[:end], isKey: true})
			p = p[end:]
		case '[':
			end := strings.IndexByte(p, ']')
			if end < 0 {
				return nil, errors.New("missing ]")
			}
			in := p[1:end]
			p = p[end+1:]
			switch {
			case in == "*":
				if !allowAll {
					return nil, errors.New("[*] is only for records")
				}
				steps = append(steps, pathStep{all: true})
			case len(in) >= 2 && (in[0] == '\'' || in[0] == '"') && in[len(in)-1] == in[0]:
				steps = append(steps, pathStep{key: in[1 : len(in)-1], isKey: true})
			default:
				n, err := strconv.Atoi(in)
				if err != nil {
					return nil, errors.New("an index is a number, * or a quoted name")
				}
				steps = append(steps, pathStep{index: n})
			}
		default:
			return nil, errors.New("unexpected " + strconv.Quote(p[:1]))
		}
	}
	return steps, nil
}

// lookup follows a path and returns every value it reaches.
func lookup(v any, steps []pathStep) []any {
	cur := []any{v}
	for _, s := range steps {
		var next []any
		for _, c := range cur {
			switch {
			case s.all:
				if l, ok := c.([]any); ok {
					next = append(next, l...)
				}
			case s.isKey:
				if m, ok := c.(map[string]any); ok {
					if x, ok := m[s.key]; ok {
						next = append(next, x)
					}
				}
			default:
				if l, ok := c.([]any); ok {
					i := s.index
					if i < 0 {
						i += len(l)
					}
					if i >= 0 && i < len(l) {
						next = append(next, l[i])
					}
				}
			}
		}
		cur = next
	}
	return cur
}

// get returns the one value a path reaches, or nil.
func get(rec any, p string) any {
	if p == "" {
		return nil
	}
	steps, err := parsePath(p, false)
	if err != nil {
		return nil
	}
	if out := lookup(rec, steps); len(out) > 0 {
		return out[0]
	}
	return nil
}

func text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case float64:
		return x, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil && !math.IsNaN(f)
	}
	return 0, false
}

// parseTime reads a timestamp; ok is false when it cannot.
func parseTime(v any, format string) (time.Time, bool) {
	if v == nil {
		return time.Time{}, false
	}
	if format == "rfc3339" || format == "" || format == "auto" {
		if s, isText := v.(string); isText {
			for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05Z07:00", "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
				if t, err := time.Parse(layout, s); err == nil {
					return t, true
				}
			}
			if format == "rfc3339" {
				return time.Time{}, false
			}
		}
	}
	n, ok := number(v)
	if !ok {
		return time.Time{}, false
	}
	switch format {
	case "unix":
		return time.Unix(0, int64(n*1e9)), true
	case "unix_ms":
		return time.UnixMilli(int64(n)), true
	case "unix_us":
		return time.UnixMicro(int64(n)), true
	case "unix_ns":
		return time.Unix(0, int64(n)), true
	}
	// auto: by magnitude.
	switch a := math.Abs(n); {
	case a < 1e11:
		return time.Unix(0, int64(n*1e9)), true
	case a < 1e14:
		return time.UnixMilli(int64(n)), true
	case a < 1e17:
		return time.UnixMicro(int64(n)), true
	}
	return time.Unix(0, int64(n)), true
}

// Records splits a body into records for the mapping.
func (m Mapping) records(body []byte, contentType string) ([]any, error) {
	switch m.Format {
	case "auto":
		// The whole message as a log line stays as it was sent.
		if json.Valid(body) && (m.Signal != "logs" || strings.TrimSpace(m.Body) != "$") {
			m.Format = "json"
			return m.records(body, contentType)
		}
		if !utf8.Valid(body) {
			return nil, errors.New("the message is neither JSON nor text")
		}
		if json.Valid(body) {
			dec := json.NewDecoder(bytes.NewReader(body))
			dec.UseNumber()
			var doc any
			if err := dec.Decode(&doc); err == nil {
				return []any{whole{doc, string(body)}}, nil
			}
		}
		return []any{string(body)}, nil
	case "json":
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		var doc any
		if err := dec.Decode(&doc); err != nil {
			return nil, errors.New("the body is not JSON: " + err.Error())
		}
		if m.Records != "" {
			steps, err := parsePath(m.Records, true)
			if err != nil {
				return nil, err
			}
			out := lookup(doc, steps)
			if len(out) == 1 {
				if l, ok := out[0].([]any); ok {
					return l, nil
				}
			}
			return out, nil
		}
		if l, ok := doc.([]any); ok {
			return l, nil
		}
		return []any{doc}, nil
	case "ndjson":
		var out []any
		eachLine(body, func(n int, line []byte) bool {
			line = bytes.TrimSpace(line)
			if len(line) == 0 {
				return true
			}
			// Past MaxRecords the request is refused: stop reading.
			if len(out) > MaxRecords {
				return false
			}
			dec := json.NewDecoder(bytes.NewReader(line))
			dec.UseNumber()
			var doc any
			if err := dec.Decode(&doc); err != nil {
				out = append(out, lineError{n, "not JSON", clip(string(line[:min(len(line), maxRejectText+1)]))})
				return true
			}
			out = append(out, doc)
			return true
		})
		return out, nil
	case "csv":
		r := csv.NewReader(bytes.NewReader(body))
		r.FieldsPerRecord = -1
		r.TrimLeadingSpace = true
		header, err := r.Read()
		if err != nil {
			return nil, errors.New("the body needs a CSV header row")
		}
		var out []any
		for line := 2; len(out) <= MaxRecords; line++ {
			row, err := r.Read()
			if err == io.EOF {
				break
			}
			if err != nil {
				out = append(out, lineError{line, "invalid CSV", err.Error()})
				continue
			}
			rec := map[string]any{}
			for i, h := range header {
				if i < len(row) {
					rec[strings.TrimSpace(h)] = row[i]
				}
			}
			out = append(out, rec)
		}
		return out, nil
	case "form":
		vals, err := url.ParseQuery(string(body))
		if err != nil {
			return nil, errors.New("the body is not form-encoded")
		}
		rec := map[string]any{}
		for k, v := range vals {
			if len(v) > 0 {
				rec[k] = v[0]
			}
		}
		// A form field named payload holding JSON (a common webhook shape)
		// is read as the record.
		if p, ok := rec["payload"].(string); ok && strings.HasPrefix(strings.TrimSpace(p), "{") {
			dec := json.NewDecoder(strings.NewReader(p))
			dec.UseNumber()
			var doc any
			if dec.Decode(&doc) == nil {
				return []any{doc}, nil
			}
		}
		return []any{rec}, nil
	}
	return nil, errors.New("unknown format")
}

// whole is a record with the message it was read from.
type whole struct {
	doc  any
	text string
}

// lineError stands in for a record that could not be read.
type lineError struct {
	line   int
	reason string
	text   string
}

// Apply maps a body to a batch. now is the time of arrival.
func (m Mapping) Apply(body []byte, contentType string, now time.Time) (Batch, PushReport, error) {
	var rep PushReport
	recs, err := m.records(body, contentType)
	if err != nil {
		return Batch{}, rep, err
	}
	if len(recs) > MaxRecords {
		return Batch{}, rep, fmt.Errorf("at most %d records per request", MaxRecords)
	}
	sb := newSeriesBuilder()
	var logs []model.LogLine
	for i, rec := range recs {
		line := i + 1
		if le, ok := rec.(lineError); ok {
			rep.Reject(le.line, le.reason, le.text)
			continue
		}
		wholeText := ""
		if w, ok := rec.(whole); ok {
			rec, wholeText = w.doc, w.text
		}
		at := now
		if m.Time != "" {
			v := get(rec, m.Time)
			t, ok := parseTime(v, m.TimeFormat)
			if !ok {
				rep.Reject(line, "no readable timestamp at "+m.Time, text(v))
				continue
			}
			at = t
		}
		labels := map[string]string{}
		for k, p := range m.Labels {
			if v := text(get(rec, p)); v != "" {
				labels[k] = v
			}
		}
		if m.Signal == "logs" {
			bodyText := ""
			if strings.Contains(m.Body, "{{") {
				bodyText = fill(m.Body, rec)
			} else if wholeText != "" {
				bodyText = wholeText
			} else {
				bodyText = text(get(rec, m.Body))
			}
			if bodyText == "" {
				rep.Reject(line, "no log line at "+m.Body, "")
				continue
			}
			l := model.LogLine{T: at.UnixNano(), Labels: model.FromMap(labels), Body: bodyText}
			if m.Level != "" {
				l.Severity = normalLevel(text(get(rec, m.Level)))
			}
			if l.Severity == "" {
				l.Severity = DetectLevel(bodyText)
			}
			logs = append(logs, l)
			continue
		}
		for _, x := range m.Metrics {
			name := x.Name
			if x.NamePath != "" {
				name = sanitizeMetricName(text(get(rec, x.NamePath)))
				if name == "_" {
					rep.Reject(line, "no metric name at "+x.NamePath, "")
					continue
				}
			}
			raw := get(rec, x.Value)
			v, ok := number(raw)
			if !ok {
				rep.Reject(line, "no number at "+x.Value+" for "+name, text(raw))
				continue
			}
			sb.add(model.FromMap(labels).With(model.MetricName, name), model.Sample{T: at.UnixMilli(), V: v})
			t := "gauge"
			if x.Counter {
				t = "counter"
			}
			sb.metadata(Metadata{Metric: name, Type: t})
		}
	}
	b := sb.finish()
	b.Logs = logs
	rep.Accept(b)
	return b, rep, nil
}

// fill replaces {{path}} placeholders with the record's values.
func fill(tpl string, rec any) string {
	var b strings.Builder
	for {
		i := strings.Index(tpl, "{{")
		if i < 0 {
			b.WriteString(tpl)
			break
		}
		j := strings.Index(tpl[i:], "}}")
		if j < 0 {
			b.WriteString(tpl)
			break
		}
		b.WriteString(tpl[:i])
		b.WriteString(text(get(rec, strings.TrimSpace(tpl[i+2:i+j]))))
		tpl = tpl[i+j+2:]
	}
	return strings.TrimSpace(b.String())
}

// MappingTemplate is a ready-made mapping for a common body shape.
type MappingTemplate struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Mapping Mapping `json:"mapping"`
	// Sample is a body the mapping reads, for the preview.
	Sample string `json:"sample"`
	// Header is a request header the sender sets with the token, when it
	// cannot send Authorization.
	Header string `json:"header,omitempty"`
}

// MappingTemplates are the ready-made mappings offered on the Ingestion
// page. They stay generic: two webhook shapes from Git hosting, the rest
// plain JSON, NDJSON and CSV.
var MappingTemplates = []MappingTemplate{
	{ID: "json-metrics", Name: "JSON Metrics", Mapping: Mapping{Format: "json", Signal: "metrics", Records: "$.readings[*]", Time: "$.time",
		Metrics: []MetricMap{{Name: "temperature_celsius", Value: "$.temperature"}, {Name: "humidity_percent", Value: "$.humidity"}}, Labels: map[string]string{"sensor": "$.sensor"}},
		Sample: `{"readings":[{"sensor":"hall","time":"2026-12-10T09:00:00Z","temperature":21.5,"humidity":40},{"sensor":"roof","time":"2026-12-10T09:00:00Z","temperature":4.1,"humidity":"n/a"}]}`},
	{ID: "ndjson-logs", Name: "NDJSON Logs", Mapping: Mapping{Format: "ndjson", Signal: "logs", Time: "ts", Body: "msg", Level: "level", Labels: map[string]string{"app": "app"}},
		Sample: "{\"ts\":1796893200,\"app\":\"billing\",\"level\":\"error\",\"msg\":\"payment provider timed out\"}\n{\"ts\":1796893201,\"app\":\"billing\",\"level\":\"info\",\"msg\":\"retry succeeded\"}\n"},
	{ID: "csv-metrics", Name: "CSV Metrics", Mapping: Mapping{Format: "csv", Signal: "metrics", Time: "time", TimeFormat: "rfc3339",
		Metrics: []MetricMap{{Name: "meter_kwh", Value: "kwh", Counter: true}}, Labels: map[string]string{"meter": "meter"}},
		Sample: "time,meter,kwh\n2026-12-10T09:00:00Z,main,1520.5\n2026-12-10T09:00:00Z,annex,310\n"},
	{ID: "github-webhook", Name: "GitHub Webhook", Header: "X-Hub-Signature-256",
		Mapping: Mapping{Format: "json", Signal: "logs", Body: "{{repository.full_name}} {{workflow_run.name}} {{action}} {{workflow_run.conclusion}}",
			Labels: map[string]string{"repository": "repository.full_name", "event": "workflow_run.event", "conclusion": "workflow_run.conclusion"}},
		Sample: `{"action":"completed","workflow_run":{"name":"CI","event":"push","conclusion":"failure"},"repository":{"full_name":"example/app"}}`},
	{ID: "gitlab-webhook", Name: "GitLab Webhook", Header: "X-Gitlab-Token",
		Mapping: Mapping{Format: "json", Signal: "logs", Body: "{{project.path_with_namespace}} pipeline {{object_attributes.id}} {{object_attributes.status}}",
			Labels: map[string]string{"project": "project.path_with_namespace", "status": "object_attributes.status", "ref": "object_attributes.ref"}},
		Sample: `{"object_kind":"pipeline","object_attributes":{"id":31,"status":"failed","ref":"main"},"project":{"path_with_namespace":"example/app"}}`},
}
