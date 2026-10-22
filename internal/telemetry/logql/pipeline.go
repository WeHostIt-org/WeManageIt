package logql

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
)

// Entry is a line moving through a pipeline, with its extracted labels.
type Entry struct {
	Line   string
	Labels map[string]string
	// Value is set by unwrap.
	Value float64
	// Err names a parser failure (__error__), as Loki does.
	Err string
}

// matchOffsets returns the byte ranges in line matched by the positive line
// filters, for highlighting.
func matchOffsets(filters []*LineFilter, line string) []model.Match {
	var out []model.Match
	for _, f := range filters {
		switch f.Op {
		case "|=":
			for _, v := range f.Values {
				if v == "" {
					continue
				}
				i := 0
				for {
					j := strings.Index(line[i:], v)
					if j < 0 {
						break
					}
					out = append(out, model.Match{Start: i + j, End: i + j + len(v)})
					i += j + len(v)
					if len(out) > 64 {
						break
					}
				}
			}
		case "|~":
			for _, re := range f.res {
				for _, m := range re.FindAllStringIndex(line, 64) {
					if m[1] > m[0] {
						out = append(out, model.Match{Start: m[0], End: m[1]})
					}
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	// Merge overlaps.
	merged := out[:0]
	for _, m := range out {
		if n := len(merged); n > 0 && m.Start <= merged[n-1].End {
			if m.End > merged[n-1].End {
				merged[n-1].End = m.End
			}
			continue
		}
		merged = append(merged, m)
	}
	return merged
}

func (f *LineFilter) keep(line string) bool {
	any := false
	switch f.Op {
	case "|=", "!=":
		for _, v := range f.Values {
			if strings.Contains(line, v) {
				any = true
				break
			}
		}
		return any == (f.Op == "|=")
	default:
		for _, re := range f.res {
			if re.MatchString(line) {
				any = true
				break
			}
		}
		return any == (f.Op == "|~")
	}
}

// LineFilters returns the line filters before the first parser; stores can
// push these down.
func (l *LogExpr) LineFilters() []*LineFilter {
	var out []*LineFilter
	for _, s := range l.Pipeline {
		f, ok := s.(*LineFilter)
		if !ok {
			break
		}
		out = append(out, f)
	}
	return out
}

// AllLineFilters returns every line filter of the pipeline.
func (l *LogExpr) AllLineFilters() []*LineFilter {
	var out []*LineFilter
	for _, s := range l.Pipeline {
		if f, ok := s.(*LineFilter); ok {
			out = append(out, f)
		}
	}
	return out
}

// Process runs the pipeline over one line; false drops it.
func (l *LogExpr) Process(e *Entry) bool {
	for _, s := range l.Pipeline {
		switch st := s.(type) {
		case *LineFilter:
			if !st.keep(e.Line) {
				return false
			}
		case *Parser:
			st.parse(e)
		case *LabelFilter:
			if !st.test(e) {
				return false
			}
		case *LineFormat:
			e.Line = st.tpl.render(e)
		case *LabelFormat:
			for _, it := range st.Items {
				if it.Tpl != nil {
					e.Labels[it.Dst] = it.Tpl.render(e)
				} else {
					v := e.Labels[it.Src]
					delete(e.Labels, it.Src)
					e.Labels[it.Dst] = v
				}
			}
		case *DropKeep:
			if st.Keep {
				keep := map[string]bool{}
				for _, n := range st.Names {
					keep[n] = true
				}
				for k := range e.Labels {
					if !keep[k] && !model.Reserved(k) {
						delete(e.Labels, k)
					}
				}
			} else {
				for _, n := range st.Names {
					if !model.Reserved(n) {
						delete(e.Labels, n)
					}
				}
			}
		case *Unwrap:
			raw, ok := e.Labels[st.Label]
			if !ok {
				return false
			}
			v, err := convert(raw, st.Conv)
			if err != nil {
				e.Err = "SampleExtractionErr"
				return false
			}
			e.Value = v
		case Decolorize:
			e.Line = ansi.ReplaceAllString(e.Line, "")
		}
	}
	return true
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

func convert(raw, conv string) (float64, error) {
	switch conv {
	case "duration", "duration_seconds":
		d, err := time.ParseDuration(raw)
		return d.Seconds(), err
	case "bytes":
		if f, err := strconv.ParseFloat(raw, 64); err == nil {
			return f, nil
		}
		return parseBytes(raw)
	}
	return strconv.ParseFloat(raw, 64)
}

func (p *Parser) parse(e *Entry) {
	set := func(k, v string) {
		k = sanitize(k)
		if k == "" || model.Reserved(k) {
			return
		}
		// Stream labels win; a clash gets the _extracted suffix.
		if _, exists := e.Labels[k]; exists {
			k += "_extracted"
		}
		e.Labels[k] = v
	}
	switch p.Kind {
	case "json", "unpack":
		var v any
		if err := json.Unmarshal([]byte(e.Line), &v); err != nil {
			e.Labels["__error__"] = "JSONParserErr"
			return
		}
		obj, ok := v.(map[string]any)
		if !ok {
			e.Labels["__error__"] = "JSONParserErr"
			return
		}
		if p.Kind == "unpack" {
			for k, x := range obj {
				if k == "_entry" {
					if s, ok := x.(string); ok {
						e.Line = s
					}
					continue
				}
				if s, ok := x.(string); ok {
					set(k, s)
				}
			}
			return
		}
		flatten("", obj, set)
	case "logfmt":
		for k, v := range logfmt(e.Line) {
			set(k, v)
		}
	case "regexp":
		m := p.re.FindStringSubmatch(e.Line)
		if m == nil {
			return
		}
		for i, name := range p.re.SubexpNames() {
			if i > 0 && name != "" {
				set(name, m[i])
			}
		}
	case "pattern":
		for k, v := range p.pat.match(e.Line) {
			set(k, v)
		}
	}
}

func flatten(prefix string, obj map[string]any, set func(k, v string)) {
	for k, v := range obj {
		key := k
		if prefix != "" {
			key = prefix + "_" + k
		}
		switch x := v.(type) {
		case map[string]any:
			flatten(key, x, set)
		case string:
			set(key, x)
		case float64:
			set(key, strconv.FormatFloat(x, 'f', -1, 64))
		case bool:
			set(key, strconv.FormatBool(x))
		case nil:
			set(key, "")
		default:
			b, _ := json.Marshal(x)
			set(key, string(b))
		}
	}
}

func sanitize(k string) string {
	var b strings.Builder
	for i, r := range k {
		switch {
		case r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			if i == 0 {
				b.WriteByte('_')
			}
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// logfmt parses key=value pairs, with "quoted values".
func logfmt(line string) map[string]string {
	out := map[string]string{}
	i := 0
	for i < len(line) {
		for i < len(line) && line[i] == ' ' {
			i++
		}
		ks := i
		for i < len(line) && line[i] != '=' && line[i] != ' ' {
			i++
		}
		key := line[ks:i]
		if i >= len(line) || line[i] != '=' {
			if key != "" {
				out[key] = "true"
			}
			continue
		}
		i++
		var val string
		if i < len(line) && line[i] == '"' {
			j := i + 1
			for j < len(line) && line[j] != '"' {
				if line[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(line) {
				j = len(line) - 1
			}
			if v, err := strconv.Unquote(line[i : j+1]); err == nil {
				val = v
			} else {
				val = strings.Trim(line[i:j+1], `"`)
			}
			i = j + 1
		} else {
			vs := i
			for i < len(line) && line[i] != ' ' {
				i++
			}
			val = line[vs:i]
		}
		if key != "" {
			out[key] = val
		}
	}
	return out
}

func (f *LabelFilter) test(e *Entry) bool {
	if len(f.And) > 0 {
		for _, x := range f.And {
			if !x.test(e) {
				return false
			}
		}
		return true
	}
	if len(f.Or) > 0 {
		for _, x := range f.Or {
			if x.test(e) {
				return true
			}
		}
		return false
	}
	v, present := e.Labels[f.Name]
	if f.Name == "__error__" {
		v, present = e.Labels["__error__"], true
	}
	switch f.kind {
	case "string":
		switch f.Op {
		case "=":
			return v == f.Value
		case "!=":
			return v != f.Value
		case "=~":
			return f.re.MatchString(v)
		case "!~":
			return !f.re.MatchString(v)
		}
	default:
		if !present {
			return false
		}
		var x float64
		var err error
		switch f.kind {
		case "duration":
			var d time.Duration
			d, err = time.ParseDuration(v)
			x = d.Seconds()
		case "bytes":
			x, err = convert(v, "bytes")
		default:
			x, err = strconv.ParseFloat(v, 64)
		}
		if err != nil {
			e.Labels["__error__"] = "LabelFilterErr"
			return false
		}
		switch f.Op {
		case "==":
			return x == f.num
		case "!=":
			return x != f.num
		case ">":
			return x > f.num
		case ">=":
			return x >= f.num
		case "<":
			return x < f.num
		case "<=":
			return x <= f.num
		}
	}
	return false
}

// pattern is Loki's pattern parser: literals and <name> captures; <_> skips.
type pattern struct {
	parts []patternPart
}

type patternPart struct {
	literal string
	capture string // "" for literal, "_" for skip
}

func compilePattern(s string) (*pattern, error) {
	p := &pattern{}
	for len(s) > 0 {
		i := strings.IndexByte(s, '<')
		if i < 0 {
			p.parts = append(p.parts, patternPart{literal: s})
			break
		}
		j := strings.IndexByte(s[i:], '>')
		if j < 0 {
			p.parts = append(p.parts, patternPart{literal: s})
			break
		}
		name := s[i+1 : i+j]
		if name != "_" && !regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`).MatchString(name) {
			p.parts = append(p.parts, patternPart{literal: s[:i+j+1]})
			s = s[i+j+1:]
			continue
		}
		if i > 0 {
			p.parts = append(p.parts, patternPart{literal: s[:i]})
		}
		if n := len(p.parts); n > 0 && p.parts[n-1].capture != "" {
			return nil, fmt.Errorf("pattern has two captures in a row without a literal between them")
		}
		p.parts = append(p.parts, patternPart{capture: name})
		s = s[i+j+1:]
	}
	captures := 0
	for _, pp := range p.parts {
		if pp.capture != "" && pp.capture != "_" {
			captures++
		}
	}
	if captures == 0 {
		return nil, fmt.Errorf("pattern needs at least one named capture")
	}
	return p, nil
}

func (p *pattern) match(line string) map[string]string {
	out := map[string]string{}
	rest := line
	for i, pp := range p.parts {
		if pp.capture == "" {
			j := strings.Index(rest, pp.literal)
			if j < 0 {
				return nil
			}
			if i == 0 && j != 0 {
				return nil
			}
			rest = rest[j+len(pp.literal):]
			continue
		}
		// Capture up to the next literal (or the end).
		var val string
		if i+1 < len(p.parts) {
			j := strings.Index(rest, p.parts[i+1].literal)
			if j < 0 {
				return nil
			}
			val, rest = rest[:j], rest[j:]
		} else {
			val, rest = rest, ""
		}
		if pp.capture != "_" {
			out[pp.capture] = val
		}
	}
	return out
}

// template is a small text template: {{.name}}, {{ .name }}, {{__line__}},
// {{__timestamp__}} and the pipes | ToUpper, | ToLower, | TrimSpace. It
// reads only the entry's labels and line; nothing else is reachable.
type template struct {
	parts []tplPart
}

type tplPart struct {
	lit   string
	field string
	pipes []string
}

func compileTemplate(s string) (*template, error) {
	t := &template{}
	for len(s) > 0 {
		i := strings.Index(s, "{{")
		if i < 0 {
			t.parts = append(t.parts, tplPart{lit: s})
			break
		}
		j := strings.Index(s[i:], "}}")
		if j < 0 {
			return nil, fmt.Errorf("unclosed {{ in template")
		}
		if i > 0 {
			t.parts = append(t.parts, tplPart{lit: s[:i]})
		}
		inner := strings.TrimSpace(s[i+2 : i+j])
		segs := strings.Split(inner, "|")
		field := strings.TrimSpace(segs[0])
		switch {
		case strings.HasPrefix(field, "."):
			field = field[1:]
		case field == "__line__" || field == "__timestamp__":
		default:
			return nil, fmt.Errorf("unsupported template expression {{%s}}; use {{.label}}, {{__line__}} or {{__timestamp__}}", inner)
		}
		var pipes []string
		for _, pp := range segs[1:] {
			pp = strings.TrimSpace(pp)
			switch pp {
			case "ToUpper", "ToLower", "TrimSpace", "upper", "lower", "trim":
				pipes = append(pipes, pp)
			default:
				return nil, fmt.Errorf("unsupported template function %q", pp)
			}
		}
		t.parts = append(t.parts, tplPart{field: field, pipes: pipes})
		s = s[i+j+2:]
	}
	return t, nil
}

func (t *template) render(e *Entry) string {
	var b strings.Builder
	for _, p := range t.parts {
		if p.field == "" {
			b.WriteString(p.lit)
			continue
		}
		var v string
		switch p.field {
		case "__line__":
			v = e.Line
		case "__timestamp__":
			v = ""
		default:
			v = e.Labels[p.field]
		}
		for _, pp := range p.pipes {
			switch pp {
			case "ToUpper", "upper":
				v = strings.ToUpper(v)
			case "ToLower", "lower":
				v = strings.ToLower(v)
			case "TrimSpace", "trim":
				v = strings.TrimSpace(v)
			}
		}
		b.WriteString(v)
	}
	return b.String()
}

// rangeValue computes a range aggregation over the entries of one window.
func rangeValue(op string, param float64, rangeSec float64, entries []windowEntry) (float64, bool) {
	if len(entries) == 0 {
		return 0, false
	}
	switch op {
	case "count_over_time":
		return float64(len(entries)), true
	case "rate":
		return float64(len(entries)) / rangeSec, true
	case "bytes_over_time":
		var n float64
		for _, e := range entries {
			n += float64(e.bytes)
		}
		return n, true
	case "bytes_rate":
		var n float64
		for _, e := range entries {
			n += float64(e.bytes)
		}
		return n / rangeSec, true
	case "sum_over_time":
		var s float64
		for _, e := range entries {
			s += e.value
		}
		return s, true
	case "avg_over_time":
		var s float64
		for _, e := range entries {
			s += e.value
		}
		return s / float64(len(entries)), true
	case "min_over_time":
		m := math.Inf(1)
		for _, e := range entries {
			m = math.Min(m, e.value)
		}
		return m, true
	case "max_over_time":
		m := math.Inf(-1)
		for _, e := range entries {
			m = math.Max(m, e.value)
		}
		return m, true
	case "first_over_time":
		return entries[0].value, true
	case "last_over_time":
		return entries[len(entries)-1].value, true
	case "stddev_over_time", "stdvar_over_time":
		var mean, m2 float64
		for i, e := range entries {
			d := e.value - mean
			mean += d / float64(i+1)
			m2 += d * (e.value - mean)
		}
		v := m2 / float64(len(entries))
		if op == "stddev_over_time" {
			v = math.Sqrt(v)
		}
		return v, true
	case "quantile_over_time":
		vs := make([]float64, len(entries))
		for i, e := range entries {
			vs[i] = e.value
		}
		sort.Float64s(vs)
		if param < 0 {
			return math.Inf(-1), true
		}
		if param > 1 {
			return math.Inf(1), true
		}
		rank := param * float64(len(vs)-1)
		lo := math.Floor(rank)
		hi := math.Min(float64(len(vs)-1), lo+1)
		w := rank - lo
		return vs[int(lo)]*(1-w) + vs[int(hi)]*w, true
	case "rate_counter":
		if len(entries) < 2 {
			return 0, false
		}
		var inc float64
		for i := 1; i < len(entries); i++ {
			d := entries[i].value - entries[i-1].value
			if d < 0 {
				d = entries[i].value
			}
			inc += d
		}
		return inc / rangeSec, true
	}
	return 0, false
}

type windowEntry struct {
	t     int64 // ns
	value float64
	bytes int
}
