package ingest

import (
	"errors"
	"math"
	"path"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
)

// InfluxDB line protocol, as Telegraf and InfluxDB client libraries send it:
//
//	measurement[,tag=value…] field=value[,field=value…] [timestamp]
//
// Mapping: each field becomes a metric named <measurement>_<field>, with
// the tags as labels; names are made valid metric and label names (other
// characters become "_"). Numbers are stored as gauges unless a counter
// rule names the metric. String fields are dropped and counted; boolean
// fields are dropped too unless BoolAsNumber stores them as 1 and 0.

// InfluxRules are an ingest source's mapping choices.
type InfluxRules struct {
	// Counters are metric name patterns (path.Match: * and ?) stored as
	// counters rather than gauges.
	Counters []string `json:"counters,omitempty"`
	// BoolAsNumber stores true as 1 and false as 0 instead of dropping.
	BoolAsNumber bool `json:"boolAsNumber,omitempty"`
}

// Check validates the counter patterns.
func (r InfluxRules) Check() error {
	for _, c := range r.Counters {
		if _, err := path.Match(c, ""); err != nil || c == "" {
			return errors.New("counters: " + strconv.Quote(c) + " is not a valid pattern")
		}
	}
	return nil
}

func (r InfluxRules) counter(name string) bool {
	for _, c := range r.Counters {
		if ok, _ := path.Match(c, name); ok {
			return true
		}
	}
	return false
}

// InfluxPrecision converts a precision parameter (v2: ns, us, ms, s; v1
// also n, u, m, h) to nanoseconds per unit. Empty is nanoseconds.
func InfluxPrecision(p string) (int64, error) {
	switch p {
	case "", "ns", "n":
		return 1, nil
	case "us", "u", "µ":
		return 1e3, nil
	case "ms":
		return 1e6, nil
	case "s":
		return 1e9, nil
	case "m":
		return 60e9, nil
	case "h":
		return 3600e9, nil
	}
	return 0, errors.New("precision must be ns, us, ms or s")
}

// ParseLineProtocol parses a body of line protocol. now is used for lines
// without a timestamp; unit is nanoseconds per timestamp unit. Invalid
// lines are reported with their line number and the rest are kept.
func ParseLineProtocol(body []byte, unit int64, now time.Time, rules InfluxRules) (Batch, PushReport) {
	var rep PushReport
	sb := newSeriesBuilder()
	types := map[string]string{}
	nowMs := now.UnixMilli()
	for i, line := range strings.Split(string(body), "\n") {
		line = strings.TrimRight(line, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		p, err := parseInfluxLine(trimmed)
		if err != nil {
			rep.Reject(i+1, err.Error(), line)
			continue
		}
		ts := nowMs
		if p.ts != "" {
			n, err := strconv.ParseInt(p.ts, 10, 64)
			if err != nil {
				rep.Reject(i+1, "invalid timestamp", line)
				continue
			}
			if unit < 1e6 {
				ts = n / (1e6 / unit)
			} else {
				ts = n * (unit / 1e6)
			}
		}
		base := map[string]string{}
		for _, t := range p.tags {
			if l := sanitizeLabel(t[0]); l != "" && t[1] != "" && !model.Reserved(l) && l != model.MetricName {
				base[l] = t[1]
			}
		}
		for _, f := range p.fields {
			var v float64
			switch f.kind {
			case 's':
				rep.Drop("string field", 1)
				continue
			case 'b':
				if !rules.BoolAsNumber {
					rep.Drop("boolean field", 1)
					continue
				}
				if f.b {
					v = 1
				}
			default:
				v = f.num
			}
			name := sanitizeMetricName(p.measurement + "_" + f.key)
			ls := model.FromMap(base).With(model.MetricName, name)
			sb.add(ls, model.Sample{T: ts, V: v})
			if _, ok := types[name]; !ok {
				types[name] = "gauge"
				if rules.counter(name) {
					types[name] = "counter"
				}
			}
		}
	}
	b := sb.finish()
	for name, t := range types {
		b.Metadata = append(b.Metadata, Metadata{Metric: name, Type: t})
	}
	rep.Accept(b)
	return b, rep
}

type influxField struct {
	key  string
	kind byte // f number, s string, b boolean
	num  float64
	b    bool
}

type influxLine struct {
	measurement string
	tags        [][2]string
	fields      []influxField
	ts          string
}

// splitUnescaped splits s at sep where it is not escaped with a backslash
// and not inside double quotes (when quotes is true).
func splitUnescaped(s string, sep byte, quotes bool) []string {
	var out []string
	start, inQ := 0, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\\':
			i++
		case c == '"' && quotes:
			inQ = !inQ
		case c == sep && !inQ:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

func unescapeInflux(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && strings.IndexByte(`, ="\`, s[i+1]) >= 0 {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func parseInfluxLine(line string) (influxLine, error) {
	var p influxLine
	parts := splitUnescaped(line, ' ', true)
	// Several spaces between sections are allowed.
	var sections []string
	for _, s := range parts {
		if s != "" {
			sections = append(sections, s)
		}
	}
	if len(sections) < 2 {
		return p, errors.New("a line needs a measurement and at least one field")
	}
	if len(sections) > 3 {
		return p, errors.New("unexpected text after the timestamp")
	}
	key := splitUnescaped(sections[0], ',', false)
	p.measurement = unescapeInflux(key[0])
	if p.measurement == "" {
		return p, errors.New("missing measurement")
	}
	for _, t := range key[1:] {
		kv := splitUnescaped(t, '=', false)
		if len(kv) != 2 || kv[0] == "" || kv[1] == "" {
			return p, errors.New("tags must be key=value")
		}
		p.tags = append(p.tags, [2]string{unescapeInflux(kv[0]), unescapeInflux(kv[1])})
	}
	for _, f := range splitUnescaped(sections[1], ',', true) {
		eq := -1
		for i := 0; i < len(f); i++ {
			if f[i] == '\\' {
				i++
				continue
			}
			if f[i] == '=' {
				eq = i
				break
			}
		}
		if eq <= 0 {
			return p, errors.New("fields must be key=value")
		}
		fk, raw := unescapeInflux(f[:eq]), f[eq+1:]
		field, err := influxValue(raw)
		if err != nil {
			return p, errors.New("field " + strconv.Quote(fk) + ": " + err.Error())
		}
		field.key = fk
		p.fields = append(p.fields, field)
	}
	if len(sections) == 3 {
		p.ts = sections[2]
	}
	return p, nil
}

func influxValue(raw string) (influxField, error) {
	switch {
	case raw == "":
		return influxField{}, errors.New("missing value")
	case raw[0] == '"':
		if len(raw) < 2 || raw[len(raw)-1] != '"' {
			return influxField{}, errors.New("unterminated string")
		}
		return influxField{kind: 's'}, nil
	}
	switch raw {
	case "t", "T", "true", "True", "TRUE":
		return influxField{kind: 'b', b: true}, nil
	case "f", "F", "false", "False", "FALSE":
		return influxField{kind: 'b'}, nil
	}
	last := raw[len(raw)-1]
	if last == 'i' || last == 'u' {
		n, err := strconv.ParseFloat(raw[:len(raw)-1], 64)
		if err != nil || strings.ContainsAny(raw[:len(raw)-1], ".eE") {
			return influxField{}, errors.New("invalid integer")
		}
		return influxField{kind: 'f', num: n}, nil
	}
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return influxField{}, errors.New("invalid number")
	}
	return influxField{kind: 'f', num: n}, nil
}
