// Package traceql parses and evaluates WeManageIt's TraceQL: span set
// filters with conditions joined by &&, || and !, span set operators
// (&&, ||, >>, >, <<, <, ~) and pipelines with count(), avg(), min(), max(),
// sum(), by() and further filters. A query runs in two steps: Hint narrows
// the store search to candidate traces, and Match evaluates the whole query
// over each candidate's spans.
package traceql

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
)

// Query is a parsed TraceQL query.
type Query struct {
	Expr     SetExpr
	Pipeline []Stage
}

// SetExpr yields a span set from a trace.
type SetExpr interface{ String() string }

// Filter is { conditions }.
type Filter struct{ Cond Cond }

// SetOp combines two span set expressions.
type SetOp struct {
	Op   string // && || >> > << < ~
	L, R SetExpr
}

// Cond is a condition on one span.
type Cond interface{ String() string }

// And, Or and Not combine conditions.
type And struct{ L, R Cond }
type Or struct{ L, R Cond }
type Not struct{ C Cond }

// True matches every span ({ } or { true }).
type True struct{}

// Compare is attribute op value.
type Compare struct {
	Attr  string
	Op    string // = != =~ !~ > >= < <=
	Value Literal
	re    *regexp.Regexp
}

// Literal is a typed value in a query.
type Literal struct {
	Kind string // string, number, duration, bool, status, kind, nil
	Str  string
	Num  float64 // numbers; durations in nanoseconds
}

// Stage is a pipeline stage.
type Stage interface{ String() string }

// Aggregate is count() > 2, avg(duration) > 1s and the like.
type Aggregate struct {
	Fn    string // count avg min max sum
	Attr  string
	Op    string
	Value Literal
}

// By groups the span set by an attribute.
type By struct{ Attr string }

// FilterStage keeps the spans of the set that match.
type FilterStage struct{ Cond Cond }

func (f *Filter) String() string {
	if _, ok := f.Cond.(True); ok {
		return "{ }"
	}
	return "{ " + f.Cond.String() + " }"
}
// setPrec and condPrec order operators for printing: || binds loosest.
func setPrec(e SetExpr) int {
	if s, ok := e.(*SetOp); ok {
		switch s.Op {
		case "||":
			return 1
		case "&&":
			return 2
		}
		return 3
	}
	return 4
}

func condPrec(c Cond) int {
	switch c.(type) {
	case *Or:
		return 1
	case *And:
		return 2
	}
	return 3
}

func paren(s string, inner, outer int) string {
	if inner < outer {
		return "(" + s + ")"
	}
	return s
}

func (s *SetOp) String() string {
	p := setPrec(s)
	// Operators group to the left, so a right operand of equal rank needs
	// parentheses.
	return paren(s.L.String(), setPrec(s.L), p) + " " + s.Op + " " + paren(s.R.String(), setPrec(s.R), p+1)
}
func (a *And) String() string {
	return paren(a.L.String(), condPrec(a.L), 2) + " && " + paren(a.R.String(), condPrec(a.R), 3)
}
func (o *Or) String() string {
	return paren(o.L.String(), condPrec(o.L), 1) + " || " + paren(o.R.String(), condPrec(o.R), 2)
}
func (n *Not) String() string { return "!" + paren(n.C.String(), condPrec(n.C), 3) }
func (True) String() string     { return "true" }
func (c *Compare) String() string {
	return c.Attr + " " + c.Op + " " + c.Value.String()
}
func (l Literal) String() string {
	switch l.Kind {
	case "string":
		return strconv.Quote(l.Str)
	case "number":
		return strconv.FormatFloat(l.Num, 'f', -1, 64)
	case "duration":
		return time.Duration(l.Num).String()
	}
	return l.Str
}
func (a *Aggregate) String() string {
	return a.Fn + "(" + a.Attr + ") " + a.Op + " " + a.Value.String()
}
func (b *By) String() string          { return "by(" + b.Attr + ")" }
func (f *FilterStage) String() string { return (&Filter{f.Cond}).String() }

func (q *Query) String() string {
	s := q.Expr.String()
	for _, st := range q.Pipeline {
		s += " | " + st.String()
	}
	return s
}

// Limits keep one query's work bounded.
const (
	MaxCandidates = 500
	MaxSpans      = 200_000
	maxQueryLen   = 16 << 10
)

// intrinsics are the span and trace fields a condition can name.
var intrinsics = map[string]string{
	"name": "name", "span:name": "name",
	"status": "status", "span:status": "status",
	"statusMessage": "statusMessage", "span:statusMessage": "statusMessage",
	"duration": "duration", "span:duration": "duration",
	"kind": "kind", "span:kind": "kind",
	"traceDuration": "traceDuration", "trace:duration": "traceDuration",
	"rootName": "rootName", "trace:rootName": "rootName",
	"rootServiceName": "rootServiceName", "trace:rootService": "rootServiceName",
	"span:id": "spanID", "trace:id": "traceID", "span:parentID": "parentID",
}

var kinds = []string{"unspecified", "internal", "server", "client", "producer", "consumer"}

// ---- parser ----

type parser struct {
	in  string
	pos int
}

// Parse reads a TraceQL query.
func Parse(s string) (*Query, error) {
	if len(s) > maxQueryLen {
		return nil, fmt.Errorf("the query is longer than %d characters", maxQueryLen)
	}
	p := &parser{in: s}
	e, err := p.setOr()
	if err != nil {
		return nil, err
	}
	q := &Query{Expr: e}
	for {
		p.space()
		if p.eof() {
			break
		}
		if !p.eat("|") {
			return nil, p.errf("unexpected %q", p.rest(12))
		}
		st, err := p.stage()
		if err != nil {
			return nil, err
		}
		q.Pipeline = append(q.Pipeline, st)
	}
	return q, nil
}

// Error is a parse error with its position (0-based byte offset).
type Error struct {
	Pos int
	Msg string
}

func (e *Error) Error() string { return fmt.Sprintf("%s (at character %d)", e.Msg, e.Pos+1) }

func (p *parser) errf(f string, a ...any) error {
	return &Error{Pos: p.pos, Msg: fmt.Sprintf(f, a...)}
}
func (p *parser) eof() bool { return p.pos >= len(p.in) }
func (p *parser) rest(n int) string {
	r := p.in[p.pos:]
	if len(r) > n {
		r = r[:n]
	}
	return r
}
func (p *parser) space() {
	for !p.eof() && strings.ContainsRune(" \t\r\n", rune(p.in[p.pos])) {
		p.pos++
	}
}
func (p *parser) peek(s string) bool { p.space(); return strings.HasPrefix(p.in[p.pos:], s) }
func (p *parser) eat(s string) bool {
	if p.peek(s) {
		p.pos += len(s)
		return true
	}
	return false
}

// Span set precedence: || lowest, then &&, then structural operators.
func (p *parser) setOr() (SetExpr, error) {
	l, err := p.setAnd()
	if err != nil {
		return nil, err
	}
	for p.eat("||") {
		r, err := p.setAnd()
		if err != nil {
			return nil, err
		}
		l = &SetOp{Op: "||", L: l, R: r}
	}
	return l, nil
}

func (p *parser) setAnd() (SetExpr, error) {
	l, err := p.setStruct()
	if err != nil {
		return nil, err
	}
	for p.eat("&&") {
		r, err := p.setStruct()
		if err != nil {
			return nil, err
		}
		l = &SetOp{Op: "&&", L: l, R: r}
	}
	return l, nil
}

func (p *parser) setStruct() (SetExpr, error) {
	l, err := p.setTerm()
	if err != nil {
		return nil, err
	}
	for {
		p.space()
		var op string
		for _, o := range []string{">>", "<<", ">", "<", "~"} {
			if strings.HasPrefix(p.in[p.pos:], o) {
				op = o
				break
			}
		}
		if op == "" {
			if p.peek("!>") || p.peek("!<") || p.peek("!~") || p.peek("&>") || p.peek("&<") || p.peek("&~") {
				return nil, p.errf("negated and union structural operators are not supported by WeManageIt's TraceQL")
			}
			return l, nil
		}
		p.pos += len(op)
		r, err := p.setTerm()
		if err != nil {
			return nil, err
		}
		l = &SetOp{Op: op, L: l, R: r}
	}
}

func (p *parser) setTerm() (SetExpr, error) {
	switch {
	case p.eat("("):
		e, err := p.setOr()
		if err != nil {
			return nil, err
		}
		if !p.eat(")") {
			return nil, p.errf("expected )")
		}
		return e, nil
	case p.eat("{"):
		c, err := p.filterBody()
		if err != nil {
			return nil, err
		}
		return &Filter{Cond: c}, nil
	}
	if p.eof() {
		return nil, p.errf(`unexpected end of query; TraceQL queries look like { resource.service.name = "web" && duration > 500ms }`)
	}
	return nil, p.errf(`expected { or (; TraceQL queries look like { resource.service.name = "web" && duration > 500ms }`)
}

func (p *parser) filterBody() (Cond, error) {
	if p.eat("}") {
		return True{}, nil
	}
	c, err := p.condOr()
	if err != nil {
		return nil, err
	}
	if !p.eat("}") {
		return nil, p.errf("expected } or a condition operator")
	}
	return c, nil
}

func (p *parser) condOr() (Cond, error) {
	l, err := p.condAnd()
	if err != nil {
		return nil, err
	}
	for p.eat("||") {
		r, err := p.condAnd()
		if err != nil {
			return nil, err
		}
		l = &Or{l, r}
	}
	return l, nil
}

func (p *parser) condAnd() (Cond, error) {
	l, err := p.condUnary()
	if err != nil {
		return nil, err
	}
	for p.eat("&&") {
		r, err := p.condUnary()
		if err != nil {
			return nil, err
		}
		l = &And{l, r}
	}
	return l, nil
}

func (p *parser) condUnary() (Cond, error) {
	if p.peek("!") && !p.peek("!=") && !p.peek("!~") {
		p.pos++
		c, err := p.condUnary()
		if err != nil {
			return nil, err
		}
		return &Not{c}, nil
	}
	if p.eat("(") {
		c, err := p.condOr()
		if err != nil {
			return nil, err
		}
		if !p.eat(")") {
			return nil, p.errf("expected )")
		}
		return c, nil
	}
	return p.compare()
}

var attrRe = regexp.MustCompile(`^(?:resource\.|span\.|\.|(?:span|trace):)?[A-Za-z_][A-Za-z0-9_.\-/]*`)

func (p *parser) attr() (string, error) {
	p.space()
	if p.peek(`.`) || p.peek("resource.") || p.peek("span.") {
		// A quoted attribute name: span."name with spaces".
		for _, pre := range []string{"resource.", "span.", "."} {
			if strings.HasPrefix(p.in[p.pos:], pre+`"`) {
				p.pos += len(pre)
				s, err := p.str()
				if err != nil {
					return "", err
				}
				return pre + s, nil
			}
		}
	}
	m := attrRe.FindString(p.in[p.pos:])
	if m == "" {
		return "", p.errf("expected an attribute such as duration, name, status, resource.service.name or .http.route")
	}
	start := p.pos
	p.pos += len(m)
	switch {
	case strings.HasPrefix(m, "resource.") || strings.HasPrefix(m, "span.") || strings.HasPrefix(m, "."):
		return m, nil
	case m == "true" || m == "false":
		p.pos = start
		return "", nil
	}
	if _, ok := intrinsics[m]; !ok {
		if strings.HasPrefix(m, "event") || strings.HasPrefix(m, "link") || strings.HasPrefix(m, "instrumentation") || strings.HasPrefix(m, "parent.") {
			return "", &Error{Pos: start, Msg: fmt.Sprintf("%s is not supported by WeManageIt's TraceQL", m)}
		}
		return "", &Error{Pos: start, Msg: fmt.Sprintf("unknown attribute %q; scope it as resource.%s, span.%s or .%s", m, m, m, m)}
	}
	return m, nil
}

func (p *parser) compare() (Cond, error) {
	p.space()
	if p.peek("true") {
		p.pos += 4
		return True{}, nil
	}
	if p.peek("false") {
		p.pos += 5
		return &Not{True{}}, nil
	}
	attr, err := p.attr()
	if err != nil {
		return nil, err
	}
	p.space()
	var op string
	for _, o := range []string{"=~", "!~", "!=", ">=", "<=", "=", ">", "<"} {
		if strings.HasPrefix(p.in[p.pos:], o) {
			op = o
			break
		}
	}
	if op == "" {
		// A bare attribute is true when it is set to true.
		return &Compare{Attr: attr, Op: "=", Value: Literal{Kind: "bool", Str: "true"}}, nil
	}
	p.pos += len(op)
	lit, err := p.literal()
	if err != nil {
		return nil, err
	}
	c := &Compare{Attr: attr, Op: op, Value: lit}
	if op == "=~" || op == "!~" {
		if lit.Kind != "string" {
			return nil, p.errf("%s needs a quoted regular expression", op)
		}
		re, err := regexp.Compile("^(?:" + lit.Str + ")$")
		if err != nil {
			return nil, p.errf("invalid regular expression %q: %v", lit.Str, err)
		}
		c.re = re
	}
	switch intrinsics[attr] {
	case "duration", "traceDuration":
		if lit.Kind != "duration" && !(lit.Kind == "number" && lit.Num == 0) {
			return nil, p.errf("%s compares with a duration such as 500ms", attr)
		}
	case "status":
		if lit.Kind != "status" || (op != "=" && op != "!=") {
			return nil, p.errf("status compares with = or != to ok, error or unset")
		}
	case "kind":
		if lit.Kind != "kind" || (op != "=" && op != "!=") {
			return nil, p.errf("kind compares with = or != to server, client, producer, consumer, internal or unspecified")
		}
	}
	return c, nil
}

func (p *parser) str() (string, error) {
	p.space()
	if p.eof() || (p.in[p.pos] != '"' && p.in[p.pos] != '`') {
		return "", p.errf("expected a quoted string")
	}
	q := p.in[p.pos]
	j := p.pos + 1
	for j < len(p.in) && p.in[j] != q {
		if q == '"' && p.in[j] == '\\' {
			j++
		}
		j++
	}
	if j >= len(p.in) {
		return "", p.errf("unterminated string")
	}
	raw := p.in[p.pos : j+1]
	p.pos = j + 1
	if q == '`' {
		return raw[1 : len(raw)-1], nil
	}
	s, err := strconv.Unquote(raw)
	if err != nil {
		return "", p.errf("invalid string %s", raw)
	}
	return s, nil
}

var numRe = regexp.MustCompile(`^-?(?:\d+\.?\d*|\.\d+)(?:[eE][-+]?\d+)?((?:ns|us|µs|ms|s|m|h)+)?`)

func (p *parser) literal() (Literal, error) {
	p.space()
	if p.eof() {
		return Literal{}, p.errf("expected a value")
	}
	if c := p.in[p.pos]; c == '"' || c == '`' {
		s, err := p.str()
		return Literal{Kind: "string", Str: s}, err
	}
	if m := numRe.FindStringSubmatch(p.in[p.pos:]); m != nil {
		p.pos += len(m[0])
		if m[1] != "" {
			d, err := time.ParseDuration(m[0])
			if err != nil {
				return Literal{}, p.errf("invalid duration %q", m[0])
			}
			return Literal{Kind: "duration", Num: float64(d)}, nil
		}
		f, _ := strconv.ParseFloat(m[0], 64)
		return Literal{Kind: "number", Num: f}, nil
	}
	start := p.pos
	for !p.eof() && (p.in[p.pos] >= 'a' && p.in[p.pos] <= 'z' || p.in[p.pos] == '_') {
		p.pos++
	}
	w := p.in[start:p.pos]
	switch w {
	case "true", "false":
		return Literal{Kind: "bool", Str: w}, nil
	case "ok", "error", "unset":
		return Literal{Kind: "status", Str: w}, nil
	case "nil":
		return Literal{Kind: "nil", Str: w}, nil
	}
	for _, k := range kinds {
		if w == k {
			return Literal{Kind: "kind", Str: w}, nil
		}
	}
	p.pos = start
	return Literal{}, p.errf("expected a value: a quoted string, number, duration, true, false, ok, error, unset or a span kind")
}

func (p *parser) stage() (Stage, error) {
	p.space()
	if p.eat("{") {
		c, err := p.filterBody()
		if err != nil {
			return nil, err
		}
		return &FilterStage{c}, nil
	}
	start := p.pos
	for !p.eof() && (p.in[p.pos] >= 'a' && p.in[p.pos] <= 'z') {
		p.pos++
	}
	fn := p.in[start:p.pos]
	switch fn {
	case "by":
		if !p.eat("(") {
			return nil, p.errf("expected ( after by")
		}
		a, err := p.attr()
		if err != nil {
			return nil, err
		}
		if a == "" {
			return nil, p.errf("by() needs an attribute")
		}
		if !p.eat(")") {
			return nil, p.errf("expected )")
		}
		return &By{a}, nil
	case "count", "avg", "min", "max", "sum":
		if !p.eat("(") {
			return nil, p.errf("expected ( after %s", fn)
		}
		ag := &Aggregate{Fn: fn}
		if fn != "count" {
			a, err := p.attr()
			if err != nil {
				return nil, err
			}
			if a == "" {
				return nil, p.errf("%s() needs an attribute", fn)
			}
			ag.Attr = a
		}
		if !p.eat(")") {
			return nil, p.errf("expected )")
		}
		p.space()
		for _, o := range []string{">=", "<=", "!=", "=", ">", "<"} {
			if strings.HasPrefix(p.in[p.pos:], o) {
				ag.Op = o
				break
			}
		}
		if ag.Op == "" {
			return nil, p.errf("%s() needs a comparison such as > 2", fn)
		}
		p.pos += len(ag.Op)
		lit, err := p.literal()
		if err != nil {
			return nil, err
		}
		if lit.Kind != "number" && lit.Kind != "duration" {
			return nil, p.errf("%s() compares with a number or a duration", fn)
		}
		ag.Value = lit
		return ag, nil
	case "select", "coalesce", "quantile_over_time", "rate", "count_over_time", "histogram_over_time", "compare", "avg_over_time", "min_over_time", "max_over_time", "sum_over_time":
		return nil, &Error{Pos: start, Msg: fmt.Sprintf("%s() is not supported by WeManageIt's TraceQL", fn)}
	}
	return nil, &Error{Pos: start, Msg: "expected a pipeline stage: count(), avg(), min(), max(), sum(), by() or { conditions }"}
}

// ---- evaluation ----

// trace is a trace's spans with the indexes Match needs.
type trace struct {
	spans    []model.Span
	byID     map[string]int
	children map[string][]int
	root     int
	dur      float64
}

func newTrace(spans []model.Span) *trace {
	t := &trace{spans: spans, byID: map[string]int{}, children: map[string][]int{}, root: -1}
	var lo, hi int64
	for i, s := range spans {
		t.byID[s.SpanID] = i
		if s.ParentSpanID == "" && t.root < 0 {
			t.root = i
		}
		if i == 0 || s.Start < lo {
			lo = s.Start
		}
		if e := s.Start + s.Duration; i == 0 || e > hi {
			hi = e
		}
	}
	for i, s := range spans {
		if s.ParentSpanID != "" {
			t.children[s.ParentSpanID] = append(t.children[s.ParentSpanID], i)
		}
	}
	t.dur = float64(hi - lo)
	return t
}

// set is a span set: indexes into the trace's spans, in order.
type set []int

func union(a, b set) set {
	seen := make(map[int]bool, len(a)+len(b))
	var out set
	for _, x := range append(append(set{}, a...), b...) {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// Match evaluates the query over one trace's spans and returns the spans of
// the result span sets (none when the trace does not match).
func (q *Query) Match(spans []model.Span) []model.Span {
	if len(spans) == 0 {
		return nil
	}
	t := newTrace(spans)
	s := t.eval(q.Expr)
	if len(s) == 0 {
		return nil
	}
	groups := []set{s}
	for _, st := range q.Pipeline {
		var next []set
		switch x := st.(type) {
		case *By:
			for _, g := range groups {
				idx := map[string]int{}
				var parts []set
				for _, i := range g {
					v, _ := t.value(i, x.Attr)
					k := v.Kind + "\x00" + v.Str + "\x00" + strconv.FormatFloat(v.Num, 'g', -1, 64)
					j, ok := idx[k]
					if !ok {
						j = len(parts)
						idx[k] = j
						parts = append(parts, nil)
					}
					parts[j] = append(parts[j], i)
				}
				next = append(next, parts...)
			}
		case *FilterStage:
			for _, g := range groups {
				var kept set
				for _, i := range g {
					if t.test(i, x.Cond) {
						kept = append(kept, i)
					}
				}
				if len(kept) > 0 {
					next = append(next, kept)
				}
			}
		case *Aggregate:
			for _, g := range groups {
				v, ok := t.aggregate(g, x)
				if ok && cmpNum(v, x.Op, x.Value.Num) {
					next = append(next, g)
				}
			}
		}
		groups = next
		if len(groups) == 0 {
			return nil
		}
	}
	var all set
	for _, g := range groups {
		all = union(all, g)
	}
	out := make([]model.Span, len(all))
	for i, x := range all {
		out[i] = spans[x]
	}
	return out
}

func (t *trace) eval(e SetExpr) set {
	switch x := e.(type) {
	case *Filter:
		var out set
		for i := range t.spans {
			if t.test(i, x.Cond) {
				out = append(out, i)
			}
		}
		return out
	case *SetOp:
		l := t.eval(x.L)
		if x.Op == "&&" && len(l) == 0 {
			return nil
		}
		r := t.eval(x.R)
		switch x.Op {
		case "||":
			return union(l, r)
		case "&&":
			if len(r) == 0 {
				return nil
			}
			return union(l, r)
		}
		in := map[int]bool{}
		for _, i := range l {
			in[i] = true
		}
		var out set
		for _, j := range r {
			if t.related(x.Op, in, j) {
				out = append(out, j)
			}
		}
		return out
	}
	return nil
}

// related reports whether span j stands in the structural relation op to
// some span of left: >> j descends from one, > j is a child of one, <<
// j is an ancestor of one, < j is the parent of one, ~ j is a sibling.
func (t *trace) related(op string, left map[int]bool, j int) bool {
	sp := t.spans[j]
	switch op {
	case ">", ">>":
		p := sp.ParentSpanID
		for depth := 0; p != "" && depth < 10000; depth++ {
			k, ok := t.byID[p]
			if !ok {
				return false
			}
			if left[k] {
				return true
			}
			if op == ">" {
				return false
			}
			p = t.spans[k].ParentSpanID
		}
	case "<":
		for _, c := range t.children[sp.SpanID] {
			if left[c] {
				return true
			}
		}
	case "<<":
		stack := append([]int(nil), t.children[sp.SpanID]...)
		for n := 0; len(stack) > 0 && n < len(t.spans); n++ {
			c := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if left[c] {
				return true
			}
			stack = append(stack, t.children[t.spans[c].SpanID]...)
		}
	case "~":
		if sp.ParentSpanID == "" {
			return false
		}
		for _, c := range t.children[sp.ParentSpanID] {
			if c != j && left[c] {
				return true
			}
		}
	}
	return false
}

func (t *trace) test(i int, c Cond) bool {
	switch x := c.(type) {
	case True:
		return true
	case *And:
		return t.test(i, x.L) && t.test(i, x.R)
	case *Or:
		return t.test(i, x.L) || t.test(i, x.R)
	case *Not:
		return !t.test(i, x.C)
	case *Compare:
		v, ok := t.value(i, x.Attr)
		return compare(v, ok, x)
	}
	return false
}

// value reads an attribute of span i as a typed value.
func (t *trace) value(i int, attr string) (Literal, bool) {
	sp := t.spans[i]
	if in, ok := intrinsics[attr]; ok {
		switch in {
		case "name":
			return Literal{Kind: "string", Str: sp.Name}, true
		case "statusMessage":
			return Literal{Kind: "string", Str: sp.StatusText}, true
		case "duration":
			return Literal{Kind: "duration", Num: float64(sp.Duration)}, true
		case "traceDuration":
			return Literal{Kind: "duration", Num: t.dur}, true
		case "status":
			return Literal{Kind: "status", Str: [...]string{"unset", "ok", "error"}[max(0, min(sp.Status, 2))]}, true
		case "kind":
			k := "unspecified"
			if sp.Kind >= 0 && sp.Kind < len(kinds) {
				k = kinds[sp.Kind]
			}
			return Literal{Kind: "kind", Str: k}, true
		case "rootName", "rootServiceName":
			if t.root < 0 {
				return Literal{}, false
			}
			r := t.spans[t.root]
			if in == "rootName" {
				return Literal{Kind: "string", Str: r.Name}, true
			}
			return Literal{Kind: "string", Str: r.Service}, true
		case "spanID":
			return Literal{Kind: "string", Str: sp.SpanID}, true
		case "traceID":
			return Literal{Kind: "string", Str: sp.TraceID}, true
		case "parentID":
			return Literal{Kind: "string", Str: sp.ParentSpanID}, true
		}
	}
	var v string
	var ok bool
	switch {
	case strings.HasPrefix(attr, "resource."):
		v, ok = resourceAttr(sp, strings.TrimPrefix(attr, "resource."))
	case strings.HasPrefix(attr, "span."):
		v, ok = sp.Attrs[strings.TrimPrefix(attr, "span.")]
	case strings.HasPrefix(attr, "."):
		k := attr[1:]
		if v, ok = sp.Attrs[k]; !ok {
			v, ok = resourceAttr(sp, k)
		}
	}
	if !ok {
		return Literal{}, false
	}
	return Literal{Kind: "string", Str: v}, true
}

func resourceAttr(sp model.Span, k string) (string, bool) {
	switch k {
	case "service.name":
		if sp.Service != "" {
			return sp.Service, true
		}
	case model.Environment:
		if env := sp.Labels.Get(model.Environment); env != "" {
			return env, true
		}
	}
	v, ok := sp.Resource[k]
	return v, ok
}

func compare(v Literal, ok bool, c *Compare) bool {
	if c.Value.Kind == "nil" {
		switch c.Op {
		case "=":
			return !ok
		case "!=":
			return ok
		}
		return false
	}
	if !ok {
		return false
	}
	switch c.Op {
	case "=~":
		return c.re.MatchString(v.Str)
	case "!~":
		return !c.re.MatchString(v.Str)
	}
	switch c.Value.Kind {
	case "number", "duration":
		f := v.Num
		if v.Kind == "string" {
			var err error
			s := v.Str
			if c.Value.Kind == "duration" {
				d, derr := time.ParseDuration(s)
				f, err = float64(d), derr
			} else {
				f, err = strconv.ParseFloat(s, 64)
			}
			if err != nil {
				return c.Op == "!="
			}
		}
		return cmpNum(f, c.Op, c.Value.Num)
	}
	a, b := v.Str, c.Value.Str
	switch c.Op {
	case "=":
		return a == b
	case "!=":
		return a != b
	case ">":
		return a > b
	case ">=":
		return a >= b
	case "<":
		return a < b
	case "<=":
		return a <= b
	}
	return false
}

func cmpNum(a float64, op string, b float64) bool {
	switch op {
	case "=":
		return a == b
	case "!=":
		return a != b
	case ">":
		return a > b
	case ">=":
		return a >= b
	case "<":
		return a < b
	case "<=":
		return a <= b
	}
	return false
}

func (t *trace) aggregate(g set, a *Aggregate) (float64, bool) {
	if a.Fn == "count" {
		return float64(len(g)), true
	}
	var vals []float64
	for _, i := range g {
		v, ok := t.value(i, a.Attr)
		if !ok {
			continue
		}
		f := v.Num
		if v.Kind == "string" {
			var err error
			if a.Value.Kind == "duration" {
				var d time.Duration
				d, err = time.ParseDuration(v.Str)
				f = float64(d)
			} else {
				f, err = strconv.ParseFloat(v.Str, 64)
			}
			if err != nil {
				continue
			}
		}
		vals = append(vals, f)
	}
	if len(vals) == 0 {
		return 0, false
	}
	out := vals[0]
	switch a.Fn {
	case "sum", "avg":
		out = 0
		for _, v := range vals {
			out += v
		}
		if a.Fn == "avg" {
			out /= float64(len(vals))
		}
	case "min":
		for _, v := range vals {
			out = math.Min(out, v)
		}
	case "max":
		for _, v := range vals {
			out = math.Max(out, v)
		}
	}
	return out, true
}
