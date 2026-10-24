package ingest

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"mime"
	"strconv"
	"strings"

	"wemanageit/internal/telemetry/model"
)

// Prometheus text exposition (0.0.4) and OpenMetrics 1.0 text parsing.
//
// Both: "# HELP", "# TYPE" and other comments; samples as
// name{label="value",...} value [timestamp]; label values escape \\, \"
// and \n; values may be NaN, +Inf or -Inf; the metric name may also be
// given as a quoted first entry in the braces ({"my.metric",a="b"}).
// Text 0.0.4: timestamps are integer milliseconds.
// OpenMetrics: timestamps are (fractional) seconds; "# UNIT"; "# EOF" ends
// the exposition; exemplars follow " # " as {labels} value [timestamp];
// _created series of counters, histograms and summaries are ignored.
// Samples without a timestamp get defaultTime (ms).

// Content types.
const (
	ContentTypeOpenMetrics = "application/openmetrics-text"
	ContentTypeText        = "text/plain"
)

var validTypes = map[string]string{
	"counter": "counter", "gauge": "gauge", "histogram": "histogram",
	"summary": "summary", "untyped": "unknown", "unknown": "unknown",
	"info": "info", "stateset": "stateset", "gaugehistogram": "gaugehistogram",
}

type expoFamily struct {
	name, typ, unit, help string
}

type expoParser struct {
	om    bool
	defT  int64
	fams  map[string]*expoFamily
	order []string
	sb    *seriesBuilder
}

// ParseExposition parses a scrape body. contentType selects OpenMetrics
// (application/openmetrics-text) or the Prometheus text format (anything
// else).
func ParseExposition(contentType string, body []byte, defaultTime int64) (Batch, error) {
	p := &expoParser{defT: defaultTime, fams: map[string]*expoFamily{}, sb: newSeriesBuilder()}
	if mt, _, err := mime.ParseMediaType(contentType); err == nil && mt == ContentTypeOpenMetrics {
		p.om = true
	}
	lineNo := 0
	for len(body) > 0 {
		var line []byte
		if i := bytes.IndexByte(body, '\n'); i >= 0 {
			line, body = body[:i], body[i+1:]
		} else {
			line, body = body, nil
		}
		lineNo++
		s := strings.Trim(string(line), " \t\r")
		if s == "" {
			continue
		}
		var err error
		if s[0] == '#' {
			var eof bool
			eof, err = p.comment(s)
			if eof {
				break
			}
		} else {
			err = p.sample(s)
		}
		if err != nil {
			return Batch{}, fmt.Errorf("ingest: exposition line %d: %w", lineNo, err)
		}
	}
	for _, name := range p.order {
		f := p.fams[name]
		typ := f.typ
		if typ == "" {
			typ = "unknown"
		}
		p.sb.metadata(Metadata{Metric: f.name, Type: typ, Unit: f.unit, Help: f.help})
	}
	return p.sb.finish(), nil
}

func (p *expoParser) family(name string) *expoFamily {
	f := p.fams[name]
	if f == nil {
		f = &expoFamily{name: name}
		p.fams[name] = f
		p.order = append(p.order, name)
	}
	return f
}

func cutWS(s string) (string, string) {
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		return s[:i], strings.TrimLeft(s[i+1:], " \t")
	}
	return s, ""
}

func (p *expoParser) comment(s string) (eof bool, err error) {
	rest := strings.TrimLeft(s[1:], " \t")
	if p.om && rest == "EOF" {
		return true, nil
	}
	kw, rest := cutWS(rest)
	if kw != "HELP" && kw != "TYPE" && kw != "UNIT" {
		return false, nil // an ordinary comment
	}
	var name string
	if strings.HasPrefix(rest, `"`) {
		var j int
		name, j, err = readQuoted(rest, 1)
		if err != nil {
			return false, err
		}
		rest = strings.TrimLeft(rest[j:], " \t")
	} else {
		name, rest = cutWS(rest)
	}
	if name == "" {
		return false, errors.New("metadata line without a metric name")
	}
	f := p.family(name)
	switch kw {
	case "HELP":
		f.help = unescapeHelp(rest, p.om)
	case "TYPE":
		t, ok := validTypes[strings.ToLower(strings.TrimSpace(rest))]
		if !ok {
			return false, fmt.Errorf("unknown metric type %q", rest)
		}
		f.typ = t
	case "UNIT":
		f.unit = strings.TrimSpace(rest)
	}
	return false, nil
}

func unescapeHelp(s string, om bool) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case '\\':
				b.WriteByte('\\')
				i++
				continue
			case 'n':
				b.WriteByte('\n')
				i++
				continue
			case '"':
				if om {
					b.WriteByte('"')
					i++
					continue
				}
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// readQuoted reads a quoted string whose opening quote is just before i,
// returning the unescaped value and the index after the closing quote.
func readQuoted(s string, i int) (string, int, error) {
	var b strings.Builder
	start := i
	escaped := false
	for i < len(s) {
		c := s[i]
		switch c {
		case '"':
			if !escaped {
				return s[start:i], i + 1, nil
			}
			return b.String(), i + 1, nil
		case '\\':
			if !escaped {
				escaped = true
				b.WriteString(s[start:i])
			}
			if i+1 >= len(s) {
				return "", i, errors.New("unterminated string")
			}
			switch s[i+1] {
			case '\\':
				b.WriteByte('\\')
			case '"':
				b.WriteByte('"')
			case 'n':
				b.WriteByte('\n')
			default:
				b.WriteByte('\\')
				b.WriteByte(s[i+1])
			}
			i += 2
			continue
		}
		if escaped {
			b.WriteByte(c)
		}
		i++
	}
	return "", i, errors.New("unterminated string")
}

func skipWS(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

// parseLabelSet parses labels after an opening brace at i-1 into lm and
// returns the index after the closing brace and, when allowed, a quoted
// metric name given as a bare entry.
func parseLabelSet(s string, i int, lm map[string]string, allowName bool) (int, string, error) {
	var qname string
	for {
		i = skipWS(s, i)
		if i >= len(s) {
			return i, "", errors.New("unterminated label set")
		}
		if s[i] == '}' {
			return i + 1, qname, nil
		}
		var lname string
		quoted := s[i] == '"'
		if quoted {
			v, j, err := readQuoted(s, i+1)
			if err != nil {
				return j, "", err
			}
			lname, i = v, j
		} else {
			j := i
			for j < len(s) && validNameChar(rune(s[j]), j == i, false) {
				j++
			}
			if j == i {
				return i, "", fmt.Errorf("invalid label name at %q", tail(s, i))
			}
			lname, i = s[i:j], j
		}
		i = skipWS(s, i)
		if quoted && i < len(s) && (s[i] == ',' || s[i] == '}') {
			if !allowName || qname != "" {
				return i, "", errors.New("unexpected quoted metric name")
			}
			qname = lname
			if s[i] == ',' {
				i++
			}
			continue
		}
		if i >= len(s) || s[i] != '=' {
			return i, "", fmt.Errorf("expected = after label %q", lname)
		}
		i = skipWS(s, i+1)
		if i >= len(s) || s[i] != '"' {
			return i, "", fmt.Errorf("expected a quoted value for label %q", lname)
		}
		v, j, err := readQuoted(s, i+1)
		if err != nil {
			return j, "", err
		}
		i = j
		if _, dup := lm[lname]; dup {
			return i, "", fmt.Errorf("duplicate label %q", lname)
		}
		lm[lname] = v
		i = skipWS(s, i)
		if i < len(s) && s[i] == ',' {
			i++
			continue
		}
		if i < len(s) && s[i] == '}' {
			return i + 1, qname, nil
		}
		return i, "", errors.New("expected , or } in label set")
	}
}

func tail(s string, i int) string {
	if i >= len(s) {
		return ""
	}
	if len(s)-i > 20 {
		return s[i:i+20] + "…"
	}
	return s[i:]
}

func (p *expoParser) timestamp(s string) (int64, error) {
	if !p.om {
		t, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid timestamp %q", s)
		}
		return t, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > 9e15 {
		return 0, fmt.Errorf("invalid timestamp %q", s)
	}
	return int64(math.Round(f * 1000)), nil
}

func parseValue(s string) (float64, error) {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid value %q", s)
	}
	return v, nil
}

func (p *expoParser) familyOf(name string) *expoFamily {
	if f := p.fams[name]; f != nil {
		return f
	}
	for _, suf := range []string{"_total", "_created", "_bucket", "_count", "_sum", "_gcount", "_gsum", "_info"} {
		if strings.HasSuffix(name, suf) {
			if f := p.fams[strings.TrimSuffix(name, suf)]; f != nil {
				return f
			}
		}
	}
	return nil
}

func (p *expoParser) sample(s string) error {
	i := 0
	var name string
	if s[0] != '{' {
		for i < len(s) && validNameChar(rune(s[i]), i == 0, true) {
			i++
		}
		if i == 0 {
			return fmt.Errorf("invalid metric name at %q", tail(s, 0))
		}
		name = s[:i]
	}
	i = skipWS(s, i)
	lm := map[string]string{}
	if i < len(s) && s[i] == '{' {
		j, qname, err := parseLabelSet(s, i+1, lm, name == "")
		if err != nil {
			return err
		}
		if qname != "" {
			name = qname
		}
		i = j
	}
	if name == "" {
		return errors.New("sample without a metric name")
	}
	rest := s[i:]
	var exPart string
	if k := strings.IndexByte(rest, '#'); k >= 0 {
		if !p.om {
			return errors.New("unexpected # after sample")
		}
		rest, exPart = rest[:k], strings.TrimSpace(rest[k+1:])
	}
	fields := strings.Fields(rest)
	if len(fields) < 1 || len(fields) > 2 {
		return fmt.Errorf("expected value and optional timestamp, got %q", strings.TrimSpace(rest))
	}
	v, err := parseValue(fields[0])
	if err != nil {
		return err
	}
	t := p.defT
	if len(fields) == 2 {
		if t, err = p.timestamp(fields[1]); err != nil {
			return err
		}
	}
	var ex *model.Exemplar
	if exPart != "" {
		if ex, err = p.exemplar(exPart, t); err != nil {
			return err
		}
	}
	if f := p.familyOf(name); f != nil && strings.HasSuffix(name, "_created") && name == f.name+"_created" {
		switch f.typ {
		case "counter", "histogram", "summary", "gaugehistogram":
			return nil
		}
	}
	lm[model.MetricName] = name
	idx := p.sb.add(model.FromMap(lm), model.Sample{T: t, V: v})
	if ex != nil {
		p.sb.exemplar(idx, *ex)
	}
	return nil
}

func (p *expoParser) exemplar(s string, sampleT int64) (*model.Exemplar, error) {
	if !strings.HasPrefix(s, "{") {
		return nil, errors.New("exemplar must start with {")
	}
	lm := map[string]string{}
	i, _, err := parseLabelSet(s, 1, lm, false)
	if err != nil {
		return nil, fmt.Errorf("exemplar: %w", err)
	}
	fields := strings.Fields(s[i:])
	if len(fields) < 1 || len(fields) > 2 {
		return nil, errors.New("exemplar: expected value and optional timestamp")
	}
	v, err := parseValue(fields[0])
	if err != nil {
		return nil, fmt.Errorf("exemplar: %w", err)
	}
	t := sampleT
	if len(fields) == 2 {
		if t, err = p.timestamp(fields[1]); err != nil {
			return nil, fmt.Errorf("exemplar: %w", err)
		}
	}
	return &model.Exemplar{Labels: model.FromMap(lm), T: t, V: v}, nil
}
