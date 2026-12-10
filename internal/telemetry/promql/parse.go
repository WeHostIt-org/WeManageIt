package promql

import (
	"math"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
)

var aggregators = map[string]bool{
	"sum": true, "avg": true, "min": true, "max": true, "count": true, "group": true,
	"stddev": true, "stdvar": true, "topk": true, "bottomk": true, "quantile": true, "count_values": true,
	"limitk": true, "limit_ratio": true,
}

// unsupportedAggregators fail with a clear message (none at present).
var unsupportedAggregators = map[string]bool{}

var precedence = map[string]int{
	"or": 1, "and": 2, "unless": 2,
	"==": 3, "!=": 3, "<=": 3, "<": 3, ">=": 3, ">": 3,
	"+": 4, "-": 4, "*": 5, "/": 5, "%": 5, "atan2": 5, "^": 6,
}

func isComparison(op string) bool {
	switch op {
	case "==", "!=", "<=", "<", ">=", ">":
		return true
	}
	return false
}

func isSetOp(op string) bool { return op == "and" || op == "or" || op == "unless" }

type parser struct {
	toks []token
	i    int
}

// Parse parses a PromQL expression.
func Parse(input string) (Expr, error) {
	toks, err := lex(input)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	e, err := p.expr(0)
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tEOF {
		return nil, errf(p.peek().pos, "unexpected %q", p.peek().val)
	}
	return e, nil
}

func (p *parser) peek() token { return p.toks[p.i] }
func (p *parser) next() token {
	t := p.toks[p.i]
	if p.i < len(p.toks)-1 {
		p.i++
	}
	return t
}

func (p *parser) expect(k tokKind, what string) (token, error) {
	t := p.next()
	if t.kind != k {
		if t.kind == tEOF {
			return t, errf(t.pos, "unexpected end of input, expected %s", what)
		}
		return t, errf(t.pos, "unexpected %q, expected %s", t.val, what)
	}
	return t, nil
}

// binaryOp returns the operator at the cursor, if any.
func (p *parser) binaryOp() (string, bool) {
	t := p.peek()
	if t.kind == tOp && t.val != "=" && t.val != "=~" && t.val != "!~" {
		return t.val, true
	}
	if t.kind == tIdent {
		switch strings.ToLower(t.val) {
		case "and", "or", "unless", "atan2":
			return strings.ToLower(t.val), true
		}
	}
	return "", false
}

func (p *parser) expr(minPrec int) (Expr, error) {
	lhs, err := p.unary()
	if err != nil {
		return nil, err
	}
	for {
		op, ok := p.binaryOp()
		if !ok {
			return lhs, nil
		}
		prec := precedence[op]
		if prec < minPrec || prec == 0 {
			return lhs, nil
		}
		opTok := p.next()
		be := &BinaryExpr{Op: op}
		if p.peek().kind == tIdent && strings.ToLower(p.peek().val) == "bool" {
			p.next()
			if !isComparison(op) {
				return nil, errf(opTok.pos, "bool modifier can only be used on comparison operators")
			}
			be.ReturnBool = true
		}
		if m, err := p.matching(op); err != nil {
			return nil, err
		} else {
			be.Matching = m
		}
		next := prec + 1
		if op == "^" {
			next = prec // right associative
		}
		rhs, err := p.expr(next)
		if err != nil {
			return nil, err
		}
		be.LHS, be.RHS = lhs, rhs
		if err := checkBinary(be, opTok.pos); err != nil {
			return nil, err
		}
		lhs = be
	}
}

func (p *parser) matching(op string) (*VectorMatching, error) {
	m := &VectorMatching{Card: "one-to-one"}
	if isSetOp(op) {
		m.Card = "many-to-many"
	}
	t := p.peek()
	if t.kind != tIdent {
		return m, nil
	}
	switch strings.ToLower(t.val) {
	case "on", "ignoring":
		p.next()
		m.On = strings.ToLower(t.val) == "on"
		m.HasMatch = true
		ls, err := p.labelList()
		if err != nil {
			return nil, err
		}
		m.Labels = ls
	default:
		return m, nil
	}
	t = p.peek()
	if t.kind == tIdent {
		switch strings.ToLower(t.val) {
		case "group_left", "group_right":
			if isSetOp(op) {
				return nil, errf(t.pos, "no grouping allowed for %q operation", op)
			}
			p.next()
			if strings.ToLower(t.val) == "group_left" {
				m.Card = "many-to-one"
			} else {
				m.Card = "one-to-many"
			}
			if p.peek().kind == tLParen {
				ls, err := p.labelList()
				if err != nil {
					return nil, err
				}
				m.Include = ls
			}
		}
	}
	return m, nil
}

func (p *parser) labelList() ([]string, error) {
	if _, err := p.expect(tLParen, `"("`); err != nil {
		return nil, err
	}
	var out []string
	for p.peek().kind != tRParen {
		t := p.next()
		switch t.kind {
		case tIdent:
			out = append(out, t.val)
		case tString:
			out = append(out, t.val)
		default:
			return nil, errf(t.pos, "unexpected %q in label list", t.val)
		}
		if p.peek().kind == tComma {
			p.next()
			continue
		}
		if p.peek().kind != tRParen {
			return nil, errf(p.peek().pos, `expected "," or ")" in label list`)
		}
	}
	p.next()
	return out, nil
}

func (p *parser) unary() (Expr, error) {
	t := p.peek()
	if t.kind == tOp && (t.val == "-" || t.val == "+") {
		p.next()
		e, err := p.expr(precedence["^"])
		if err != nil {
			return nil, err
		}
		if e.Type() != TypeScalar && e.Type() != TypeVector {
			return nil, errf(t.pos, "unary expression only allowed on expressions of type scalar or instant vector, got %s", e.Type())
		}
		if t.val == "+" {
			return e, nil
		}
		if n, ok := e.(*NumberLiteral); ok {
			return &NumberLiteral{-n.Val}, nil
		}
		return &UnaryExpr{Op: "-", Expr: e}, nil
	}
	e, err := p.primary()
	if err != nil {
		return nil, err
	}
	return p.postfix(e)
}

func (p *parser) postfix(e Expr) (Expr, error) {
	for {
		t := p.peek()
		switch {
		case t.kind == tLBracket:
			p.next()
			rt, err := p.expect(tDuration, "duration")
			if err != nil {
				return nil, err
			}
			rng, err := ParseDuration(rt.val)
			if err != nil {
				return nil, errf(rt.pos, "%v", err)
			}
			if p.peek().kind == tColon {
				p.next()
				var step time.Duration
				if p.peek().kind == tDuration {
					st := p.next()
					if step, err = ParseDuration(st.val); err != nil {
						return nil, errf(st.pos, "%v", err)
					}
				}
				if _, err := p.expect(tRBracket, `"]"`); err != nil {
					return nil, err
				}
				if e.Type() != TypeVector {
					return nil, errf(t.pos, "subquery is only allowed on instant vector, got %s", e.Type())
				}
				e = &SubqueryExpr{Expr: e, Range: rng, Step: step}
				continue
			}
			if _, err := p.expect(tRBracket, `"]"`); err != nil {
				return nil, err
			}
			vs, ok := e.(*VectorSelector)
			if !ok {
				return nil, errf(t.pos, "ranges only allowed for vector selectors")
			}
			if vs.Offset != 0 || vs.At.Kind != "" {
				return nil, errf(t.pos, "offset and @ must follow the range")
			}
			e = &MatrixSelector{Selector: vs, Range: rng}
		case t.kind == tIdent && strings.ToLower(t.val) == "offset":
			p.next()
			neg := false
			if p.peek().kind == tOp && p.peek().val == "-" {
				p.next()
				neg = true
			}
			dt, err := p.expect(tDuration, "duration")
			if err != nil {
				return nil, err
			}
			d, err := ParseDuration(dt.val)
			if err != nil {
				return nil, errf(dt.pos, "%v", err)
			}
			if neg {
				d = -d
			}
			if err := setOffset(e, d, t.pos); err != nil {
				return nil, err
			}
		case t.kind == tAt:
			p.next()
			var at At
			nt := p.next()
			switch {
			case nt.kind == tNumber:
				f, err := parseNumber(nt.val)
				if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
					return nil, errf(nt.pos, "invalid @ time %q", nt.val)
				}
				at = At{Kind: "time", T: int64(math.Round(f * 1000))}
			case nt.kind == tIdent && (nt.val == "start" || nt.val == "end"):
				if _, err := p.expect(tLParen, `"("`); err != nil {
					return nil, err
				}
				if _, err := p.expect(tRParen, `")"`); err != nil {
					return nil, err
				}
				at = At{Kind: nt.val}
			default:
				return nil, errf(nt.pos, "unexpected %q after @", nt.val)
			}
			if err := setAt(e, at, t.pos); err != nil {
				return nil, err
			}
		default:
			return e, nil
		}
	}
}

func setOffset(e Expr, d time.Duration, pos int) error {
	switch n := e.(type) {
	case *VectorSelector:
		if n.Offset != 0 {
			return errf(pos, "offset may not be set multiple times")
		}
		n.Offset = d
	case *MatrixSelector:
		if n.Selector.Offset != 0 {
			return errf(pos, "offset may not be set multiple times")
		}
		n.Selector.Offset = d
	case *SubqueryExpr:
		if n.Offset != 0 {
			return errf(pos, "offset may not be set multiple times")
		}
		n.Offset = d
	default:
		return errf(pos, "offset modifier must be preceded by an instant vector selector or range vector selector or a subquery")
	}
	return nil
}

func setAt(e Expr, at At, pos int) error {
	switch n := e.(type) {
	case *VectorSelector:
		if n.At.Kind != "" {
			return errf(pos, "@ may not be set multiple times")
		}
		n.At = at
	case *MatrixSelector:
		if n.Selector.At.Kind != "" {
			return errf(pos, "@ may not be set multiple times")
		}
		n.Selector.At = at
	case *SubqueryExpr:
		if n.At.Kind != "" {
			return errf(pos, "@ may not be set multiple times")
		}
		n.At = at
	default:
		return errf(pos, "@ modifier must be preceded by an instant vector selector or range vector selector or a subquery")
	}
	return nil
}

func parseNumber(s string) (float64, error) {
	switch strings.ToLower(s) {
	case "inf", "+inf":
		return math.Inf(1), nil
	case "-inf":
		return math.Inf(-1), nil
	case "nan":
		return math.NaN(), nil
	}
	if strings.HasPrefix(strings.ToLower(s), "0x") {
		u, err := strconv.ParseUint(s[2:], 16, 64)
		return float64(u), err
	}
	return strconv.ParseFloat(s, 64)
}

func (p *parser) primary() (Expr, error) {
	t := p.next()
	switch t.kind {
	case tNumber:
		f, err := parseNumber(t.val)
		if err != nil {
			return nil, errf(t.pos, "invalid number %q", t.val)
		}
		return &NumberLiteral{f}, nil
	case tDuration:
		// A bare duration as a number of seconds (Prometheus 3 allows this).
		d, err := ParseDuration(t.val)
		if err != nil {
			return nil, errf(t.pos, "%v", err)
		}
		return &NumberLiteral{d.Seconds()}, nil
	case tString:
		return &StringLiteral{t.val}, nil
	case tLParen:
		e, err := p.expr(0)
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tRParen, `")"`); err != nil {
			return nil, err
		}
		return &ParenExpr{e}, nil
	case tLBrace:
		p.i--
		return p.selector("", t.pos)
	case tIdent:
		lw := strings.ToLower(t.val)
		if aggregators[lw] {
			return p.aggregate(lw, t.pos)
		}
		if unsupportedAggregators[lw] {
			return nil, errf(t.pos, "%s is not supported by WeManageIt's PromQL; enable VictoriaMetrics or rewrite the query", lw)
		}
		if p.peek().kind == tLParen {
			return p.call(t)
		}
		switch lw {
		case "by", "without", "on", "ignoring", "group_left", "group_right", "bool", "offset":
			return nil, errf(t.pos, "unexpected keyword %q", t.val)
		}
		return p.selector(t.val, t.pos)
	case tEOF:
		return nil, errf(t.pos, "unexpected end of input")
	}
	return nil, errf(t.pos, "unexpected %q", t.val)
}

func (p *parser) selector(name string, pos int) (Expr, error) {
	vs := &VectorSelector{Name: name}
	if name != "" {
		vs.Matchers = append(vs.Matchers, MustMatcher(MatchEqual, model.MetricName, name))
	}
	if p.peek().kind == tLBrace {
		p.next()
		for p.peek().kind != tRBrace {
			lt := p.next()
			if lt.kind != tIdent && lt.kind != tString {
				return nil, errf(lt.pos, "unexpected %q in label matching, expected label name", lt.val)
			}
			// A bare quoted name is a metric name ({"metric.name"}).
			if lt.kind == tString && (p.peek().kind == tComma || p.peek().kind == tRBrace) {
				if vs.Name != "" {
					return nil, errf(lt.pos, "metric name must not be set twice")
				}
				vs.Name = lt.val
				vs.Matchers = append(vs.Matchers, MustMatcher(MatchEqual, model.MetricName, lt.val))
			} else {
				ot := p.next()
				if ot.kind != tOp || (ot.val != "=" && ot.val != "!=" && ot.val != "=~" && ot.val != "!~") {
					return nil, errf(ot.pos, "unexpected %q in label matching, expected one of \"=\", \"!=\", \"=~\" or \"!~\"", ot.val)
				}
				vt, err := p.expect(tString, "string")
				if err != nil {
					return nil, err
				}
				m, err := NewMatcher(MatchType(ot.val), lt.val, vt.val)
				if err != nil {
					return nil, errf(vt.pos, "%v", err)
				}
				if m.Name == model.MetricName && vs.Name != "" {
					return nil, errf(lt.pos, "metric name must not be set twice")
				}
				vs.Matchers = append(vs.Matchers, m)
			}
			if p.peek().kind == tComma {
				p.next()
				continue
			}
			if p.peek().kind != tRBrace {
				return nil, errf(p.peek().pos, `unexpected %q in label matching, expected "," or "}"`, p.peek().val)
			}
		}
		p.next()
	}
	empty := true
	for _, m := range vs.Matchers {
		if !m.MatchesEmpty() {
			empty = false
		}
	}
	if empty {
		return nil, errf(pos, "vector selector must contain at least one non-empty matcher")
	}
	return vs, nil
}

func (p *parser) aggregate(op string, pos int) (Expr, error) {
	ag := &AggregateExpr{Op: op}
	readGrouping := func() error {
		t := p.peek()
		if t.kind == tIdent && (strings.ToLower(t.val) == "by" || strings.ToLower(t.val) == "without") {
			p.next()
			ag.Without = strings.ToLower(t.val) == "without"
			ls, err := p.labelList()
			if err != nil {
				return err
			}
			ag.Grouping = ls
		}
		return nil
	}
	if err := readGrouping(); err != nil {
		return nil, err
	}
	if _, err := p.expect(tLParen, `"("`); err != nil {
		return nil, err
	}
	var args []Expr
	for p.peek().kind != tRParen {
		e, err := p.expr(0)
		if err != nil {
			return nil, err
		}
		args = append(args, e)
		if p.peek().kind == tComma {
			p.next()
			continue
		}
		if p.peek().kind != tRParen {
			return nil, errf(p.peek().pos, `expected "," or ")"`)
		}
	}
	p.next()
	if ag.Grouping == nil && !ag.Without {
		if err := readGrouping(); err != nil {
			return nil, err
		}
	}
	needParam := op == "topk" || op == "bottomk" || op == "quantile" || op == "count_values" || op == "limitk" || op == "limit_ratio"
	switch {
	case needParam && len(args) != 2:
		return nil, errf(pos, "wrong number of arguments for aggregate expression provided, expected 2, got %d", len(args))
	case !needParam && len(args) != 1:
		return nil, errf(pos, "wrong number of arguments for aggregate expression provided, expected 1, got %d", len(args))
	}
	if needParam {
		ag.Param, ag.Expr = args[0], args[1]
		want := TypeScalar
		if op == "count_values" {
			want = TypeString
		}
		if ag.Param.Type() != want {
			return nil, errf(pos, "expected type %s in aggregation parameter, got %s", want, ag.Param.Type())
		}
	} else {
		ag.Expr = args[0]
	}
	if ag.Expr.Type() != TypeVector {
		return nil, errf(pos, "expected type instant vector in aggregation expression, got %s", ag.Expr.Type())
	}
	return ag, nil
}

func (p *parser) call(name token) (Expr, error) {
	f, ok := functions[name.val]
	if !ok {
		if msg, unsupported := unsupportedFunctions[name.val]; unsupported {
			return nil, errf(name.pos, "%s() is not supported by WeManageIt's PromQL (%s); enable VictoriaMetrics or rewrite the query", name.val, msg)
		}
		return nil, errf(name.pos, "unknown function with name %q", name.val)
	}
	p.next() // (
	var args []Expr
	for p.peek().kind != tRParen {
		e, err := p.expr(0)
		if err != nil {
			return nil, err
		}
		args = append(args, e)
		if p.peek().kind == tComma {
			p.next()
			continue
		}
		if p.peek().kind != tRParen {
			return nil, errf(p.peek().pos, `expected "," or ")" in function call`)
		}
	}
	p.next()
	if err := checkArgs(f, args, name.pos); err != nil {
		return nil, err
	}
	return &Call{Func: f, Args: args}, nil
}

func checkArgs(f *Function, args []Expr, pos int) error {
	min := len(f.Args) - f.Optional
	if f.Variadic {
		min = len(f.Args) - 1
	}
	if len(args) < min || (!f.Variadic && len(args) > len(f.Args)) {
		return errf(pos, "wrong number of arguments for function %s(), got %d", f.Name, len(args))
	}
	for i, a := range args {
		want := f.Args[len(f.Args)-1]
		if i < len(f.Args) {
			want = f.Args[i]
		}
		got := a.Type()
		if got != want {
			return errf(pos, "expected type %s in call to function %s(), got %s", typeName(want), f.Name, typeName(got))
		}
	}
	return nil
}

func typeName(t ValueType) string {
	switch t {
	case TypeVector:
		return "instant vector"
	case TypeMatrix:
		return "range vector"
	}
	return string(t)
}

func checkBinary(b *BinaryExpr, pos int) error {
	lt, rt := b.LHS.Type(), b.RHS.Type()
	for _, t := range []ValueType{lt, rt} {
		if t != TypeScalar && t != TypeVector {
			return errf(pos, "binary expression must contain only scalar and instant vector types")
		}
	}
	if isSetOp(b.Op) && (lt == TypeScalar || rt == TypeScalar) {
		return errf(pos, "set operator %q not allowed in binary scalar expression", b.Op)
	}
	if isComparison(b.Op) && lt == TypeScalar && rt == TypeScalar && !b.ReturnBool {
		return errf(pos, "comparisons between scalars must use BOOL modifier")
	}
	if b.Matching != nil && b.Matching.HasMatch && (lt == TypeScalar || rt == TypeScalar) {
		return errf(pos, "vector matching only allowed between instant vectors")
	}
	if b.Matching != nil {
		for _, inc := range b.Matching.Include {
			for _, l := range b.Matching.Labels {
				if b.Matching.On && inc == l {
					return errf(pos, "label %q must not occur in ON and GROUP clause at once", l)
				}
			}
		}
	}
	return nil
}
