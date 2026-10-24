package promql

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/telemetry/model"
)

// ValueType is what an expression evaluates to.
type ValueType string

const (
	TypeScalar ValueType = "scalar"
	TypeVector ValueType = "vector"
	TypeMatrix ValueType = "matrix"
	TypeString ValueType = "string"
)

// Expr is a node of the syntax tree.
type Expr interface {
	Type() ValueType
	String() string
}

// MatchType is a label matcher's operator.
type MatchType string

const (
	MatchEqual     MatchType = "="
	MatchNotEqual  MatchType = "!="
	MatchRegexp    MatchType = "=~"
	MatchNotRegexp MatchType = "!~"
)

// Matcher selects series by one label.
type Matcher struct {
	Name  string
	Type  MatchType
	Value string
	re    *regexp.Regexp
}

// NewMatcher builds a matcher; regular expressions are anchored.
func NewMatcher(t MatchType, name, value string) (*Matcher, error) {
	m := &Matcher{Name: name, Type: t, Value: value}
	if t == MatchRegexp || t == MatchNotRegexp {
		re, err := regexp.Compile("^(?s:" + value + ")$")
		if err != nil {
			return nil, fmt.Errorf("invalid regular expression %q: %v", value, err)
		}
		m.re = re
	}
	return m, nil
}

// MustMatcher is NewMatcher that panics; for literals in code.
func MustMatcher(t MatchType, name, value string) *Matcher {
	m, err := NewMatcher(t, name, value)
	if err != nil {
		panic(err)
	}
	return m
}

// Matches tests one label value ("" when the label is absent).
func (m *Matcher) Matches(v string) bool {
	switch m.Type {
	case MatchEqual:
		return v == m.Value
	case MatchNotEqual:
		return v != m.Value
	case MatchRegexp:
		return m.re.MatchString(v)
	case MatchNotRegexp:
		return !m.re.MatchString(v)
	}
	return false
}

// MatchesEmpty reports whether the matcher accepts a missing label.
func (m *Matcher) MatchesEmpty() bool { return m.Matches("") }

func (m *Matcher) String() string {
	return m.Name + string(m.Type) + strconv.Quote(m.Value)
}

// MatchLabels tests a label set against every matcher.
func MatchLabels(ms []*Matcher, ls model.Labels) bool {
	for _, m := range ms {
		if !m.Matches(ls.Get(m.Name)) {
			return false
		}
	}
	return true
}

// At is the @ modifier: a fixed time, or the query's start or end.
type At struct {
	Kind string // "", "time", "start", "end"
	T    int64  // ms, for "time"
}

func (a At) String() string {
	switch a.Kind {
	case "time":
		return " @ " + strconv.FormatFloat(float64(a.T)/1000, 'f', -1, 64)
	case "start":
		return " @ start()"
	case "end":
		return " @ end()"
	}
	return ""
}

// VectorSelector is metric{labels}.
type VectorSelector struct {
	Name     string
	Matchers []*Matcher
	Offset   time.Duration
	At       At
}

func (*VectorSelector) Type() ValueType { return TypeVector }
func (v *VectorSelector) String() string {
	var b strings.Builder
	b.WriteString(v.Name)
	var ms []string
	for _, m := range v.Matchers {
		if m.Name == model.MetricName && m.Type == MatchEqual && v.Name != "" {
			continue
		}
		ms = append(ms, m.String())
	}
	if len(ms) > 0 || v.Name == "" {
		b.WriteString("{" + strings.Join(ms, ", ") + "}")
	}
	b.WriteString(modifiers(v.Offset, v.At))
	return b.String()
}

func modifiers(off time.Duration, at At) string {
	s := ""
	if off != 0 {
		s += " offset " + FormatDuration(off)
	}
	return s + at.String()
}

// MatrixSelector is a vector selector with a range: metric[5m].
type MatrixSelector struct {
	Selector *VectorSelector
	Range    time.Duration
}

func (*MatrixSelector) Type() ValueType { return TypeMatrix }
func (m *MatrixSelector) String() string {
	vs := *m.Selector
	vs.Offset, vs.At = 0, At{}
	return vs.String() + "[" + FormatDuration(m.Range) + "]" + modifiers(m.Selector.Offset, m.Selector.At)
}

// SubqueryExpr is expr[range:step].
type SubqueryExpr struct {
	Expr   Expr
	Range  time.Duration
	Step   time.Duration
	Offset time.Duration
	At     At
}

func (*SubqueryExpr) Type() ValueType { return TypeMatrix }
func (s *SubqueryExpr) String() string {
	step := ""
	if s.Step > 0 {
		step = FormatDuration(s.Step)
	}
	return s.Expr.String() + "[" + FormatDuration(s.Range) + ":" + step + "]" + modifiers(s.Offset, s.At)
}

// NumberLiteral is a number.
type NumberLiteral struct{ Val float64 }

func (*NumberLiteral) Type() ValueType { return TypeScalar }
func (n *NumberLiteral) String() string {
	return strconv.FormatFloat(n.Val, 'g', -1, 64)
}

// StringLiteral is a string.
type StringLiteral struct{ Val string }

func (*StringLiteral) Type() ValueType  { return TypeString }
func (s *StringLiteral) String() string { return strconv.Quote(s.Val) }

// ParenExpr is (expr).
type ParenExpr struct{ Expr Expr }

func (p *ParenExpr) Type() ValueType { return p.Expr.Type() }
func (p *ParenExpr) String() string  { return "(" + p.Expr.String() + ")" }

// UnaryExpr is -expr or +expr.
type UnaryExpr struct {
	Op   string
	Expr Expr
}

func (u *UnaryExpr) Type() ValueType { return u.Expr.Type() }
func (u *UnaryExpr) String() string  { return u.Op + u.Expr.String() }

// VectorMatching says how binary operations pair series.
type VectorMatching struct {
	Card     string // one-to-one, many-to-one, one-to-many
	On       bool
	Labels   []string
	Include  []string // group_left/right extra labels
	HasMatch bool     // on/ignoring written
}

// BinaryExpr is lhs op rhs.
type BinaryExpr struct {
	Op         string
	LHS, RHS   Expr
	ReturnBool bool
	Matching   *VectorMatching
}

func (b *BinaryExpr) Type() ValueType {
	if b.LHS.Type() == TypeScalar && b.RHS.Type() == TypeScalar {
		return TypeScalar
	}
	return TypeVector
}

func (b *BinaryExpr) String() string {
	s := b.LHS.String() + " " + b.Op
	if b.ReturnBool {
		s += " bool"
	}
	if m := b.Matching; m != nil && m.HasMatch {
		kw := "ignoring"
		if m.On {
			kw = "on"
		}
		s += " " + kw + "(" + strings.Join(m.Labels, ", ") + ")"
		switch m.Card {
		case "many-to-one":
			s += " group_left(" + strings.Join(m.Include, ", ") + ")"
		case "one-to-many":
			s += " group_right(" + strings.Join(m.Include, ", ") + ")"
		}
	}
	return s + " " + b.RHS.String()
}

// AggregateExpr is sum by (x) (expr) and the like.
type AggregateExpr struct {
	Op       string
	Expr     Expr
	Param    Expr
	Grouping []string
	Without  bool
}

func (*AggregateExpr) Type() ValueType { return TypeVector }
func (a *AggregateExpr) String() string {
	s := a.Op
	if a.Without || len(a.Grouping) > 0 {
		kw := "by"
		if a.Without {
			kw = "without"
		}
		s += " " + kw + " (" + strings.Join(a.Grouping, ", ") + ")"
	}
	s += " ("
	if a.Param != nil {
		s += a.Param.String() + ", "
	}
	return s + a.Expr.String() + ")"
}

// Call is a function call.
type Call struct {
	Func *Function
	Args []Expr
}

func (c *Call) Type() ValueType { return c.Func.Return }
func (c *Call) String() string {
	args := make([]string, len(c.Args))
	for i, a := range c.Args {
		args[i] = a.String()
	}
	return c.Func.Name + "(" + strings.Join(args, ", ") + ")"
}

// Walk visits every node depth first; returning false stops descent.
func Walk(e Expr, f func(Expr) bool) {
	if e == nil || !f(e) {
		return
	}
	switch n := e.(type) {
	case *MatrixSelector:
		Walk(n.Selector, f)
	case *SubqueryExpr:
		Walk(n.Expr, f)
	case *ParenExpr:
		Walk(n.Expr, f)
	case *UnaryExpr:
		Walk(n.Expr, f)
	case *BinaryExpr:
		Walk(n.LHS, f)
		Walk(n.RHS, f)
	case *AggregateExpr:
		if n.Param != nil {
			Walk(n.Param, f)
		}
		Walk(n.Expr, f)
	case *Call:
		for _, a := range n.Args {
			Walk(a, f)
		}
	}
}

// Selectors returns every vector selector in the tree.
func Selectors(e Expr) []*VectorSelector {
	var out []*VectorSelector
	Walk(e, func(n Expr) bool {
		if vs, ok := n.(*VectorSelector); ok {
			out = append(out, vs)
		}
		return true
	})
	return out
}

// MetricNames lists the metric names a query reads, sorted.
func MetricNames(e Expr) []string {
	set := map[string]bool{}
	for _, s := range Selectors(e) {
		if s.Name != "" {
			set[s.Name] = true
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
