// Package logql parses and evaluates the subset of LogQL WeManageIt
// supports (docs/design/observability-workspace.md §6.3): stream selectors,
// line filters, parsers, label filters, formatting, drop and keep, and
// metric queries over logs. Metric queries reuse the PromQL engine for
// aggregations and arithmetic.
package logql

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/promql"
)

// LogExpr is a stream selector with a pipeline.
type LogExpr struct {
	Matchers []*promql.Matcher
	Pipeline []Stage
}

func (l *LogExpr) String() string {
	var b strings.Builder
	b.WriteByte('{')
	for i, m := range l.Matchers {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(m.String())
	}
	b.WriteByte('}')
	for _, s := range l.Pipeline {
		b.WriteByte(' ')
		b.WriteString(s.String())
	}
	return b.String()
}

// Stage is one pipeline step.
type Stage interface{ String() string }

// LineFilter keeps or drops lines by text. Values are alternatives (or).
type LineFilter struct {
	Op     string // |= != |~ !~ |> !>
	Values []string
	// IP is set for |= ip("…") and != ip("…"): Values hold the ranges.
	IP   bool
	res  []*regexp.Regexp
	pats []*pattern
	nets []ipRange
}

func (f *LineFilter) String() string {
	var parts []string
	for _, v := range f.Values {
		if f.IP {
			parts = append(parts, "ip("+strconv.Quote(v)+")")
			continue
		}
		parts = append(parts, strconv.Quote(v))
	}
	return f.Op + " " + strings.Join(parts, " or ")
}

// Parser extracts labels from the line.
type Parser struct {
	Kind  string // json, logfmt, regexp, pattern, unpack
	Param string
	// Extract lists the labels json and logfmt take (label="path"), when
	// only some are wanted.
	Extract []Extraction
	// Flags are logfmt's --strict and --keep-empty.
	Flags []string
	re    *regexp.Regexp
	pat   *pattern
}

// Extraction is one label a parser extracts, from a path (json) or a key
// (logfmt); Path "" means the label's own name.
type Extraction struct {
	Label, Path string
	path        []string
}

func (p *Parser) String() string {
	if p.Param != "" {
		return "| " + p.Kind + " " + strconv.Quote(p.Param)
	}
	s := "| " + p.Kind
	for _, f := range p.Flags {
		s += " " + f
	}
	var ex []string
	for _, e := range p.Extract {
		if e.Path == "" {
			ex = append(ex, e.Label)
		} else {
			ex = append(ex, e.Label+"="+strconv.Quote(e.Path))
		}
	}
	if len(ex) > 0 {
		s += " " + strings.Join(ex, ", ")
	}
	return s
}

// LabelFilter tests extracted or stream labels. Either a single comparison
// or a conjunction/disjunction of filters.
type LabelFilter struct {
	Name  string
	Op    string // = != =~ !~ > >= < <= ==
	Value string
	num   float64
	kind  string // string, number, duration, bytes, ip
	re    *regexp.Regexp
	ipnet ipRange
	And   []*LabelFilter
	Or    []*LabelFilter
}

func (f *LabelFilter) String() string { return "| " + f.expr() }

func (f *LabelFilter) expr() string {
	if len(f.And) > 0 {
		var p []string
		for _, x := range f.And {
			p = append(p, x.expr())
		}
		return strings.Join(p, " and ")
	}
	if len(f.Or) > 0 {
		var p []string
		for _, x := range f.Or {
			p = append(p, x.expr())
		}
		return "(" + strings.Join(p, " or ") + ")"
	}
	switch f.kind {
	case "string":
		return f.Name + f.Op + strconv.Quote(f.Value)
	case "ip":
		return f.Name + f.Op + "ip(" + strconv.Quote(f.Value) + ")"
	}
	return f.Name + f.Op + f.Value
}

// LineFormat rewrites the line from a template.
type LineFormat struct {
	Template string
	tpl      *template
}

func (f *LineFormat) String() string { return "| line_format " + strconv.Quote(f.Template) }

// LabelFormat renames or sets labels.
type LabelFormat struct {
	Items []LabelFormatItem
}

// LabelFormatItem is dst=src (rename) or dst="template".
type LabelFormatItem struct {
	Dst, Src string
	Tpl      *template
	Raw      string
}

func (f *LabelFormat) String() string {
	var p []string
	for _, it := range f.Items {
		if it.Tpl != nil {
			p = append(p, it.Dst+"="+strconv.Quote(it.Raw))
		} else {
			p = append(p, it.Dst+"="+it.Src)
		}
	}
	return "| label_format " + strings.Join(p, ", ")
}

// DropKeep drops or keeps labels.
type DropKeep struct {
	Keep  bool
	Names []string
}

func (d *DropKeep) String() string {
	kw := "drop"
	if d.Keep {
		kw = "keep"
	}
	return "| " + kw + " " + strings.Join(d.Names, ", ")
}

// Unwrap turns a label into the sample value of metric queries.
type Unwrap struct {
	Label string
	Conv  string // "", duration, duration_seconds, bytes
}

func (u *Unwrap) String() string {
	if u.Conv != "" {
		return "| unwrap " + u.Conv + "(" + u.Label + ")"
	}
	return "| unwrap " + u.Label
}

// Decolorize strips ANSI colour codes.
type Decolorize struct{}

func (Decolorize) String() string { return "| decolorize" }

// RangeAgg is a range aggregation over a log query: count_over_time({..}[5m]).
type RangeAgg struct {
	Op       string
	Param    float64 // quantile_over_time
	Log      *LogExpr
	Range    time.Duration
	Offset   time.Duration
	Grouping []string
	Without  bool
	HasGroup bool
}

// Query is a parsed LogQL query: either a log query or a metric query.
type Query struct {
	Log *LogExpr
	// Metric queries: the PromQL tree with placeholders __logql_N for each
	// range aggregation in Aggs.
	Metric promql.Expr
	Aggs   []*RangeAgg
}

// IsMetric reports whether the query returns numbers rather than lines.
func (q *Query) IsMetric() bool { return q.Metric != nil }

var rangeOps = map[string]bool{
	"count_over_time": true, "rate": true, "bytes_over_time": true, "bytes_rate": true, "absent_over_time": true,
	"sum_over_time": true, "avg_over_time": true, "min_over_time": true, "max_over_time": true,
	"first_over_time": true, "last_over_time": true, "stddev_over_time": true, "stdvar_over_time": true,
	"quantile_over_time": true, "rate_counter": true,
}

var unwrapOps = map[string]bool{
	"sum_over_time": true, "avg_over_time": true, "min_over_time": true, "max_over_time": true,
	"first_over_time": true, "last_over_time": true, "stddev_over_time": true, "stdvar_over_time": true,
	"quantile_over_time": true, "rate_counter": true,
}

// Parse parses a LogQL query.
func Parse(input string) (*Query, error) {
	s := strings.TrimSpace(input)
	if strings.HasPrefix(s, "{") {
		p := &parser{in: s}
		le, err := p.logExpr()
		if err != nil {
			return nil, err
		}
		p.space()
		if p.pos < len(p.in) {
			return nil, fmt.Errorf("unexpected %q at character %d", p.in[p.pos:], p.pos+1)
		}
		return &Query{Log: le}, nil
	}
	// A metric query: lift every range aggregation out, then parse the rest
	// as PromQL over placeholders.
	q := &Query{}
	var out strings.Builder
	i := 0
	for i < len(s) {
		j := i
		for j < len(s) && (isIdent(s[j])) {
			j++
		}
		word := s[i:j]
		if j > i && rangeOps[word] && (i == 0 || !isIdent(s[i-1])) {
			k := skipSpace(s, j)
			if k < len(s) && s[k] == '(' {
				p := &parser{in: s, pos: k + 1}
				ra, err := p.rangeAgg(word)
				if err != nil {
					return nil, err
				}
				fmt.Fprintf(&out, "__logql_%d", len(q.Aggs))
				q.Aggs = append(q.Aggs, ra)
				i = p.pos
				continue
			}
		}
		if j > i {
			out.WriteString(word)
			i = j
			continue
		}
		// Strings are copied whole so their contents are not scanned.
		if s[i] == '"' || s[i] == '`' {
			p := &parser{in: s, pos: i}
			if _, err := p.str(); err != nil {
				return nil, err
			}
			out.WriteString(s[i:p.pos])
			i = p.pos
			continue
		}
		out.WriteByte(s[i])
		i++
	}
	if len(q.Aggs) == 0 {
		return nil, fmt.Errorf("a LogQL query must start with a stream selector {…} or use a range aggregation such as count_over_time")
	}
	e, err := promql.Parse(out.String())
	if err != nil {
		return nil, fmt.Errorf("invalid metric query: %v", err)
	}
	q.Metric = e
	return q, nil
}

type parser struct {
	in  string
	pos int
}

func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func skipSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	return i
}

func (p *parser) space() { p.pos = skipSpace(p.in, p.pos) }

func (p *parser) errf(format string, a ...any) error {
	return fmt.Errorf("%s (at character %d)", fmt.Sprintf(format, a...), p.pos+1)
}

func (p *parser) peekStr(s string) bool { return strings.HasPrefix(p.in[p.pos:], s) }

func (p *parser) ident() string {
	start := p.pos
	for p.pos < len(p.in) && (isIdent(p.in[p.pos]) || p.in[p.pos] == '.') {
		p.pos++
	}
	return p.in[start:p.pos]
}

func (p *parser) str() (string, error) {
	if p.pos >= len(p.in) {
		return "", p.errf("expected a string")
	}
	q := p.in[p.pos]
	if q == '`' {
		end := strings.IndexByte(p.in[p.pos+1:], '`')
		if end < 0 {
			return "", p.errf("unterminated string")
		}
		v := p.in[p.pos+1 : p.pos+1+end]
		p.pos += end + 2
		return v, nil
	}
	if q != '"' {
		return "", p.errf("expected a string")
	}
	i := p.pos + 1
	for i < len(p.in) {
		if p.in[i] == '\\' {
			i += 2
			continue
		}
		if p.in[i] == '"' {
			v, err := strconv.Unquote(p.in[p.pos : i+1])
			if err != nil {
				return "", p.errf("invalid string")
			}
			p.pos = i + 1
			return v, nil
		}
		i++
	}
	return "", p.errf("unterminated string")
}

func (p *parser) logExpr() (*LogExpr, error) {
	p.space()
	if !p.peekStr("{") {
		return nil, p.errf("expected a stream selector {…}")
	}
	p.pos++
	le := &LogExpr{}
	for {
		p.space()
		if p.peekStr("}") {
			p.pos++
			break
		}
		name := p.ident()
		if name == "" {
			return nil, p.errf("expected a label name")
		}
		p.space()
		var op promql.MatchType
		switch {
		case p.peekStr("=~"):
			op = promql.MatchRegexp
		case p.peekStr("!~"):
			op = promql.MatchNotRegexp
		case p.peekStr("!="):
			op = promql.MatchNotEqual
		case p.peekStr("="):
			op = promql.MatchEqual
		default:
			return nil, p.errf("expected =, !=, =~ or !~")
		}
		p.pos += len(op)
		p.space()
		v, err := p.str()
		if err != nil {
			return nil, err
		}
		m, err := promql.NewMatcher(op, name, v)
		if err != nil {
			return nil, p.errf("%v", err)
		}
		le.Matchers = append(le.Matchers, m)
		p.space()
		if p.peekStr(",") {
			p.pos++
		}
	}
	nonEmpty := false
	for _, m := range le.Matchers {
		if !m.MatchesEmpty() {
			nonEmpty = true
		}
	}
	if !nonEmpty {
		return nil, p.errf("a stream selector needs at least one matcher that does not match empty values")
	}
	for {
		p.space()
		switch {
		case p.peekStr("|="), p.peekStr("|~"), p.peekStr("!="), p.peekStr("!~"), p.peekStr("|>"), p.peekStr("!>"):
			op := p.in[p.pos : p.pos+2]
			p.pos += 2
			f := &LineFilter{Op: op}
			for {
				p.space()
				if (op == "|=" || op == "!=") && p.peekStr("ip(") {
					p.pos += 3
					p.space()
					v, err := p.str()
					if err != nil {
						return nil, err
					}
					r, err := parseIPRange(v)
					if err != nil {
						return nil, p.errf("%v", err)
					}
					p.space()
					if !p.peekStr(")") {
						return nil, p.errf("expected ) after ip(…)")
					}
					p.pos++
					if len(f.Values) > 0 && !f.IP {
						return nil, p.errf("ip() cannot be mixed with text in one line filter")
					}
					f.IP = true
					f.Values = append(f.Values, v)
					f.nets = append(f.nets, r)
				} else {
					if f.IP {
						return nil, p.errf("ip() cannot be mixed with text in one line filter")
					}
					v, err := p.str()
					if err != nil {
						return nil, err
					}
					f.Values = append(f.Values, v)
					if op == "|>" || op == "!>" {
						pt, err := compileLinePattern(v)
						if err != nil {
							return nil, p.errf("%v", err)
						}
						f.pats = append(f.pats, pt)
					}
				}
				save := p.pos
				p.space()
				if p.peekStr("or ") || p.peekStr("or\t") {
					p.pos += 2
					continue
				}
				p.pos = save
				break
			}
			if op == "|~" || op == "!~" {
				for _, v := range f.Values {
					re, err := regexp.Compile(v)
					if err != nil {
						return nil, p.errf("invalid regular expression %q: %v", v, err)
					}
					f.res = append(f.res, re)
				}
			}
			le.Pipeline = append(le.Pipeline, f)
		case p.peekStr("|"):
			p.pos++
			p.space()
			st, err := p.stage()
			if err != nil {
				return nil, err
			}
			le.Pipeline = append(le.Pipeline, st)
		default:
			return le, nil
		}
	}
}

func (p *parser) stage() (Stage, error) {
	start := p.pos
	word := p.ident()
	switch word {
	case "json", "logfmt", "unpack":
		ps := &Parser{Kind: word}
		for {
			p.space()
			if !p.peekStr("--") {
				break
			}
			p.pos += 2
			flag := "--" + p.ident()
			if word != "logfmt" || (flag != "--strict" && flag != "--keep-empty") {
				return nil, p.errf("unknown flag %s for %s", flag, word)
			}
			ps.Flags = append(ps.Flags, flag)
		}
		if word == "unpack" {
			return ps, nil
		}
		// Optional extractions: label, or label="path" (json) / "key" (logfmt).
		for {
			save := p.pos
			p.space()
			name := p.ident()
			if name == "" || strings.Contains(name, ".") {
				p.pos = save
				break
			}
			p.space()
			ex := Extraction{Label: name}
			if p.peekStr("=") && !p.peekStr("==") {
				p.pos++
				p.space()
				v, err := p.str()
				if err != nil {
					return nil, err
				}
				ex.Path = v
			} else if p.peekStr("=") || p.peekStr("!") || p.peekStr(">") || p.peekStr("<") {
				// Not an extraction: a label filter written without a pipe.
				p.pos = save
				break
			}
			if word == "json" {
				path, err := parseJSONPath(ex.Path, ex.Label)
				if err != nil {
					return nil, p.errf("%v", err)
				}
				ex.path = path
			}
			ps.Extract = append(ps.Extract, ex)
			p.space()
			if p.peekStr(",") {
				p.pos++
				continue
			}
			break
		}
		return ps, nil
	case "regexp":
		p.space()
		v, err := p.str()
		if err != nil {
			return nil, err
		}
		re, err := regexp.Compile(v)
		if err != nil {
			return nil, p.errf("invalid regular expression: %v", err)
		}
		return &Parser{Kind: word, Param: v, re: re}, nil
	case "pattern":
		p.space()
		v, err := p.str()
		if err != nil {
			return nil, err
		}
		pt, err := compilePattern(v)
		if err != nil {
			return nil, p.errf("%v", err)
		}
		return &Parser{Kind: word, Param: v, pat: pt}, nil
	case "line_format":
		p.space()
		v, err := p.str()
		if err != nil {
			return nil, err
		}
		t, err := compileTemplate(v)
		if err != nil {
			return nil, p.errf("%v", err)
		}
		return &LineFormat{Template: v, tpl: t}, nil
	case "label_format":
		lf := &LabelFormat{}
		for {
			p.space()
			dst := p.ident()
			if dst == "" {
				return nil, p.errf("expected a label name in label_format")
			}
			p.space()
			if !p.peekStr("=") {
				return nil, p.errf("expected = in label_format")
			}
			p.pos++
			p.space()
			if p.peekStr(`"`) || p.peekStr("`") {
				v, err := p.str()
				if err != nil {
					return nil, err
				}
				t, err := compileTemplate(v)
				if err != nil {
					return nil, p.errf("%v", err)
				}
				lf.Items = append(lf.Items, LabelFormatItem{Dst: dst, Tpl: t, Raw: v})
			} else {
				lf.Items = append(lf.Items, LabelFormatItem{Dst: dst, Src: p.ident()})
			}
			p.space()
			if p.peekStr(",") {
				p.pos++
				continue
			}
			return lf, nil
		}
	case "drop", "keep":
		dk := &DropKeep{Keep: word == "keep"}
		for {
			p.space()
			n := p.ident()
			if n == "" {
				return nil, p.errf("expected a label name")
			}
			dk.Names = append(dk.Names, n)
			p.space()
			if p.peekStr(",") {
				p.pos++
				continue
			}
			return dk, nil
		}
	case "unwrap":
		p.space()
		n := p.ident()
		u := &Unwrap{Label: n}
		p.space()
		if (n == "duration" || n == "duration_seconds" || n == "bytes") && p.peekStr("(") {
			p.pos++
			p.space()
			u.Conv, u.Label = n, p.ident()
			p.space()
			if !p.peekStr(")") {
				return nil, p.errf("expected )")
			}
			p.pos++
		}
		if u.Label == "" {
			return nil, p.errf("unwrap needs a label")
		}
		return u, nil
	case "decolorize":
		return Decolorize{}, nil
	case "line_format_json", "distinct":
		return nil, p.errf("%s is not supported", word)
	}
	p.pos = start
	f, err := p.labelFilterOr()
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (p *parser) labelFilterOr() (*LabelFilter, error) {
	first, err := p.labelFilterAnd()
	if err != nil {
		return nil, err
	}
	or := []*LabelFilter{first}
	for {
		save := p.pos
		p.space()
		if p.peekStr("or ") {
			p.pos += 2
			next, err := p.labelFilterAnd()
			if err != nil {
				return nil, err
			}
			or = append(or, next)
			continue
		}
		p.pos = save
		break
	}
	if len(or) == 1 {
		return first, nil
	}
	return &LabelFilter{Or: or}, nil
}

func (p *parser) labelFilterAnd() (*LabelFilter, error) {
	first, err := p.labelFilterOne()
	if err != nil {
		return nil, err
	}
	and := []*LabelFilter{first}
	for {
		save := p.pos
		p.space()
		if p.peekStr("and ") {
			p.pos += 3
		} else if p.peekStr(",") {
			p.pos++
		} else {
			p.pos = save
			break
		}
		next, err := p.labelFilterOne()
		if err != nil {
			return nil, err
		}
		and = append(and, next)
	}
	if len(and) == 1 {
		return first, nil
	}
	return &LabelFilter{And: and}, nil
}

func (p *parser) labelFilterOne() (*LabelFilter, error) {
	p.space()
	if p.peekStr("(") {
		p.pos++
		f, err := p.labelFilterOr()
		if err != nil {
			return nil, err
		}
		p.space()
		if !p.peekStr(")") {
			return nil, p.errf("expected )")
		}
		p.pos++
		return f, nil
	}
	name := p.ident()
	if name == "" {
		return nil, p.errf("unknown pipeline stage")
	}
	p.space()
	var op string
	for _, o := range []string{"=~", "!~", "==", "!=", ">=", "<=", "=", ">", "<"} {
		if p.peekStr(o) {
			op = o
			break
		}
	}
	if op == "" {
		return nil, p.errf("expected a comparison after %q", name)
	}
	p.pos += len(op)
	p.space()
	f := &LabelFilter{Name: name, Op: op}
	if p.peekStr("ip(") {
		if op != "=" && op != "!=" {
			return nil, p.errf("ip() works with = and != only")
		}
		p.pos += 3
		p.space()
		v, err := p.str()
		if err != nil {
			return nil, err
		}
		r, err := parseIPRange(v)
		if err != nil {
			return nil, p.errf("%v", err)
		}
		p.space()
		if !p.peekStr(")") {
			return nil, p.errf("expected ) after ip(…)")
		}
		p.pos++
		f.Value, f.kind, f.ipnet = v, "ip", r
		return f, nil
	}
	if p.peekStr(`"`) || p.peekStr("`") {
		v, err := p.str()
		if err != nil {
			return nil, err
		}
		f.Value, f.kind = v, "string"
		if op == "=~" || op == "!~" {
			re, err := regexp.Compile("^(?s:" + v + ")$")
			if err != nil {
				return nil, p.errf("invalid regular expression: %v", err)
			}
			f.re = re
		} else if op != "=" && op != "!=" {
			return nil, p.errf("%s compares numbers, not strings", op)
		}
		return f, nil
	}
	start := p.pos
	for p.pos < len(p.in) && (isIdent(p.in[p.pos]) || p.in[p.pos] == '.' || p.in[p.pos] == '-' || p.in[p.pos] == '+') {
		p.pos++
	}
	raw := p.in[start:p.pos]
	f.Value = raw
	if n, err := strconv.ParseFloat(raw, 64); err == nil {
		f.num, f.kind = n, "number"
	} else if d, err := time.ParseDuration(raw); err == nil {
		f.num, f.kind = d.Seconds(), "duration"
	} else if b, err := parseBytes(raw); err == nil {
		f.num, f.kind = b, "bytes"
	} else {
		return nil, p.errf("invalid value %q in label filter", raw)
	}
	if op == "=~" || op == "!~" {
		return nil, p.errf("%s needs a string", op)
	}
	if op == "=" {
		f.Op = "=="
	}
	return f, nil
}

func parseBytes(s string) (float64, error) {
	units := []struct {
		suffix string
		mult   float64
	}{{"KiB", 1 << 10}, {"MiB", 1 << 20}, {"GiB", 1 << 30}, {"TiB", 1 << 40}, {"KB", 1e3}, {"MB", 1e6}, {"GB", 1e9}, {"TB", 1e12}, {"kB", 1e3}, {"B", 1}}
	for _, u := range units {
		if strings.HasSuffix(s, u.suffix) {
			n, err := strconv.ParseFloat(strings.TrimSuffix(s, u.suffix), 64)
			if err != nil {
				return 0, err
			}
			return n * u.mult, nil
		}
	}
	return 0, fmt.Errorf("not bytes")
}

// rangeAgg parses the inside of op( ... ) and an optional grouping after.
func (p *parser) rangeAgg(op string) (*RangeAgg, error) {
	ra := &RangeAgg{Op: op}
	p.space()
	if op == "quantile_over_time" {
		start := p.pos
		for p.pos < len(p.in) && p.in[p.pos] != ',' {
			p.pos++
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(p.in[start:p.pos]), 64)
		if err != nil {
			return nil, p.errf("quantile_over_time needs a number first")
		}
		ra.Param = v
		p.pos++
	}
	le, err := p.logExpr()
	if err != nil {
		return nil, err
	}
	ra.Log = le
	p.space()
	if !p.peekStr("[") {
		return nil, p.errf("expected a range [5m] after the log query")
	}
	p.pos++
	end := strings.IndexByte(p.in[p.pos:], ']')
	if end < 0 {
		return nil, p.errf("expected ]")
	}
	d, err := promql.ParseDuration(strings.TrimSpace(p.in[p.pos : p.pos+end]))
	if err != nil {
		return nil, p.errf("%v", err)
	}
	ra.Range = d
	p.pos += end + 1
	p.space()
	if strings.HasPrefix(p.in[p.pos:], "offset ") {
		p.pos += len("offset ")
		p.space()
		start := p.pos
		for p.pos < len(p.in) && isIdent(p.in[p.pos]) {
			p.pos++
		}
		if ra.Offset, err = promql.ParseDuration(p.in[start:p.pos]); err != nil {
			return nil, p.errf("%v", err)
		}
		p.space()
	}
	if !p.peekStr(")") {
		return nil, p.errf("expected ) to close %s", op)
	}
	p.pos++
	save := p.pos
	p.space()
	for _, kw := range []string{"by", "without"} {
		if strings.HasPrefix(p.in[p.pos:], kw) && p.pos+len(kw) < len(p.in) && !isIdent(p.in[p.pos+len(kw)]) {
			k := skipSpace(p.in, p.pos+len(kw))
			if k < len(p.in) && p.in[k] == '(' {
				close := strings.IndexByte(p.in[k:], ')')
				if close < 0 {
					return nil, p.errf("expected )")
				}
				for _, n := range strings.Split(p.in[k+1:k+close], ",") {
					if n = strings.TrimSpace(n); n != "" {
						ra.Grouping = append(ra.Grouping, n)
					}
				}
				ra.Without, ra.HasGroup = kw == "without", true
				p.pos = k + close + 1
				return ra, ra.validate()
			}
		}
	}
	p.pos = save
	return ra, ra.validate()
}

func (ra *RangeAgg) validate() error {
	hasUnwrap := false
	for _, s := range ra.Log.Pipeline {
		if _, ok := s.(*Unwrap); ok {
			hasUnwrap = true
		}
	}
	if unwrapOps[ra.Op] && !hasUnwrap {
		return fmt.Errorf("%s needs | unwrap <label> in its log query", ra.Op)
	}
	if !unwrapOps[ra.Op] && hasUnwrap {
		return fmt.Errorf("%s does not use | unwrap", ra.Op)
	}
	if ra.HasGroup && !unwrapOps[ra.Op] {
		return fmt.Errorf("grouping after %s is only allowed for unwrapped range aggregations", ra.Op)
	}
	return nil
}
