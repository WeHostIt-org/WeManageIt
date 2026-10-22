// Package query parses the search query language: words, "phrases",
// field:value terms, prefixes (word*), regular expressions (/re/), ranges
// ([a TO b], a..b) and comparisons (>v, >=v, <v, <=v), combined with AND,
// OR, NOT (or a leading -) and parentheses. Juxtaposed terms mean AND.
//
// The parser only builds a tree; what a field means, and whether an
// operator applies to it, is decided by whoever compiles the tree.
package query

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits on a query.
const (
	MaxLength  = 2000
	MaxClauses = 32
	MaxDepth   = 6
	MaxRegex   = 256
)

// Op is how a term matches its value.
type Op int

const (
	// Match is a plain word: the compiler decides between exact, prefix
	// and similar matches.
	Match Op = iota
	Prefix
	Phrase
	Regex
	Greater
	GreaterEqual
	Less
	LessEqual
	Range
)

func (o Op) String() string {
	return [...]string{"match", "prefix", "phrase", "regex", ">", ">=", "<", "<=", "range"}[o]
}

// Node is a node of a parsed query: *Term, *And, *Or or *Not.
type Node interface{ node() }

// Term is one condition. Field is "" for free text.
type Term struct {
	Field string
	Op    Op
	// Value is the word, phrase, pattern or lower bound; To is the upper
	// bound of a Range ("*" when open).
	Value, To string
	// At is the byte offset of the term in the query, for errors.
	At int
}

type And struct{ Nodes []Node }
type Or struct{ Nodes []Node }
type Not struct{ Node Node }

func (*Term) node() {}
func (*And) node()  {}
func (*Or) node()   {}
func (*Not) node()  {}

// Error is a parse error at a byte offset.
type Error struct {
	Message string
	At      int
}

func (e *Error) Error() string { return fmt.Sprintf("%s (at %d)", e.Message, e.At) }

// Errorf returns an Error at a position, for compilers reporting on a term.
func Errorf(at int, format string, args ...any) *Error {
	return &Error{Message: fmt.Sprintf(format, args...), At: at}
}

// Parse parses a query. An empty query parses to nil.
func Parse(s string) (Node, error) {
	if len(s) > MaxLength {
		return nil, &Error{Message: fmt.Sprintf("Queries are limited to %d characters", MaxLength), At: MaxLength}
	}
	if !utf8.ValidString(s) {
		return nil, &Error{Message: "The query is not valid text"}
	}
	p := &parser{src: s}
	if err := p.lex(); err != nil {
		return nil, err
	}
	if len(p.toks) == 0 {
		return nil, nil
	}
	n, err := p.or(0)
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.toks) {
		t := p.toks[p.pos]
		if t.kind == tokClose {
			return nil, &Error{Message: "Unmatched )", At: t.at}
		}
		return nil, &Error{Message: "Unexpected " + t.text, At: t.at}
	}
	if c := Count(n); c > MaxClauses {
		return nil, &Error{Message: fmt.Sprintf("Queries are limited to %d terms", MaxClauses), At: len(s)}
	}
	return n, nil
}

// Count is the number of terms in a tree.
func Count(n Node) int {
	switch n := n.(type) {
	case *Term:
		return 1
	case *Not:
		return Count(n.Node)
	case *And:
		c := 0
		for _, x := range n.Nodes {
			c += Count(x)
		}
		return c
	case *Or:
		c := 0
		for _, x := range n.Nodes {
			c += Count(x)
		}
		return c
	}
	return 0
}

// Walk calls f for every term, with whether it sits under a NOT.
func Walk(n Node, f func(t *Term, negated bool)) {
	var walk func(Node, bool)
	walk = func(n Node, neg bool) {
		switch n := n.(type) {
		case *Term:
			f(n, neg)
		case *Not:
			walk(n.Node, !neg)
		case *And:
			for _, x := range n.Nodes {
				walk(x, neg)
			}
		case *Or:
			for _, x := range n.Nodes {
				walk(x, neg)
			}
		}
	}
	if n != nil {
		walk(n, false)
	}
}

// Fields returns the values a field takes in positive terms, in order.
func Fields(n Node, field string) []string {
	var out []string
	Walk(n, func(t *Term, neg bool) {
		if !neg && t.Field == field {
			out = append(out, t.Value)
		}
	})
	return out
}

// Without returns the tree without the terms on the given fields (for
// example in:, which selects a corpus rather than filtering it). It returns
// nil when nothing is left.
func Without(n Node, fields ...string) Node {
	drop := map[string]bool{}
	for _, f := range fields {
		drop[f] = true
	}
	var strip func(Node) Node
	strip = func(n Node) Node {
		switch n := n.(type) {
		case *Term:
			if drop[n.Field] {
				return nil
			}
			return n
		case *Not:
			if x := strip(n.Node); x != nil {
				return &Not{Node: x}
			}
			return nil
		case *And:
			var out []Node
			for _, x := range n.Nodes {
				if y := strip(x); y != nil {
					out = append(out, y)
				}
			}
			return group(out, false)
		case *Or:
			var out []Node
			for _, x := range n.Nodes {
				if y := strip(x); y != nil {
					out = append(out, y)
				}
			}
			return group(out, true)
		}
		return nil
	}
	if n == nil {
		return nil
	}
	return strip(n)
}

func group(nodes []Node, or bool) Node {
	switch len(nodes) {
	case 0:
		return nil
	case 1:
		return nodes[0]
	}
	if or {
		return &Or{Nodes: nodes}
	}
	return &And{Nodes: nodes}
}

// String renders a tree back as query text (normalized).
func String(n Node) string {
	switch n := n.(type) {
	case nil:
		return ""
	case *Term:
		v := quote(n.Value)
		switch n.Op {
		case Prefix:
			v = n.Value + "*"
		case Phrase:
			v = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(n.Value) + `"`
		case Regex:
			v = "/" + strings.ReplaceAll(n.Value, "/", `\/`) + "/"
		case Greater, GreaterEqual, Less, LessEqual:
			v = n.Op.String() + n.Value
		case Range:
			v = "[" + n.Value + " TO " + n.To + "]"
		}
		if n.Field != "" {
			return n.Field + ":" + v
		}
		return v
	case *Not:
		return "NOT " + paren(n.Node)
	case *And:
		parts := make([]string, len(n.Nodes))
		for i, x := range n.Nodes {
			parts[i] = paren(x)
		}
		return strings.Join(parts, " ")
	case *Or:
		parts := make([]string, len(n.Nodes))
		for i, x := range n.Nodes {
			parts[i] = paren(x)
		}
		return strings.Join(parts, " OR ")
	}
	return ""
}

func paren(n Node) string {
	switch n.(type) {
	case *And, *Or:
		return "(" + String(n) + ")"
	}
	return String(n)
}

func quote(s string) string {
	if s == "" || strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(`"()`, r) }) || isKeyword(s) {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
	}
	return s
}

func isKeyword(s string) bool { return s == "AND" || s == "OR" || s == "NOT" }

type tokKind int

const (
	tokTerm tokKind = iota
	tokOpen
	tokClose
	tokAnd
	tokOr
	tokNot
)

type token struct {
	kind tokKind
	text string
	at   int
	term *Term
}

type parser struct {
	src  string
	toks []token
	pos  int
}

func (p *parser) lex() error {
	s := p.src
	i := 0
	for i < len(s) {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case unicode.IsSpace(r):
			i += size
		case r == '(':
			p.toks = append(p.toks, token{kind: tokOpen, text: "(", at: i})
			i++
		case r == ')':
			p.toks = append(p.toks, token{kind: tokClose, text: ")", at: i})
			i++
		case r == '-' && i+1 < len(s) && !unicode.IsSpace(rune(s[i+1])) && s[i+1] != ')' && s[i+1] != '-':
			p.toks = append(p.toks, token{kind: tokNot, text: "-", at: i})
			i++
		default:
			t, n, err := p.term(i)
			if err != nil {
				return err
			}
			switch {
			case t.Field == "" && t.Op == Match && t.Value == "AND":
				p.toks = append(p.toks, token{kind: tokAnd, text: "AND", at: i})
			case t.Field == "" && t.Op == Match && t.Value == "OR":
				p.toks = append(p.toks, token{kind: tokOr, text: "OR", at: i})
			case t.Field == "" && t.Op == Match && t.Value == "NOT":
				p.toks = append(p.toks, token{kind: tokNot, text: "NOT", at: i})
			default:
				p.toks = append(p.toks, token{kind: tokTerm, text: s[i : i+n], at: i, term: t})
			}
			i += n
		}
	}
	return nil
}

// term reads one term at i and returns it with its length.
func (p *parser) term(i int) (*Term, int, error) {
	s := p.src
	start := i
	t := &Term{At: i}
	// field:
	j := i
	for j < len(s) && isFieldByte(s[j]) {
		j++
	}
	if j > i && j < len(s) && s[j] == ':' && j+1 < len(s) && !isSpaceByte(s[j+1]) && s[j+1] != ')' {
		t.Field = strings.ToLower(s[i:j])
		i = j + 1
	}
	if i >= len(s) {
		return nil, 0, &Error{Message: "Missing value after " + t.Field + ":", At: start}
	}
	switch s[i] {
	case '"':
		v, n, err := quoted(s, i, '"')
		if err != nil {
			return nil, 0, err
		}
		t.Op, t.Value = Phrase, v
		return t, i + n - start, nil
	case '/':
		v, n, err := quoted(s, i, '/')
		if err != nil {
			return nil, 0, err
		}
		if len(v) > MaxRegex {
			return nil, 0, &Error{Message: fmt.Sprintf("Regular expressions are limited to %d characters", MaxRegex), At: i}
		}
		if v == "" {
			return nil, 0, &Error{Message: "Empty regular expression", At: i}
		}
		if strings.HasSuffix(v, `\`) && !strings.HasSuffix(v, `\\`) {
			return nil, 0, &Error{Message: "A regular expression cannot end with a lone backslash", At: i}
		}
		t.Op, t.Value = Regex, v
		return t, i + n - start, nil
	case '[':
		end := strings.IndexByte(s[i:], ']')
		if end < 0 {
			return nil, 0, &Error{Message: "Unclosed [ in a range", At: i}
		}
		lo, hi, ok := strings.Cut(s[i+1:i+end], " TO ")
		lo, hi = strings.TrimSpace(lo), strings.TrimSpace(hi)
		if !ok || lo == "" || hi == "" {
			return nil, 0, &Error{Message: "Write a range as [from TO to]", At: i}
		}
		if strings.ContainsAny(lo+hi, "\"[] \t") {
			return nil, 0, &Error{Message: "Range bounds are single values such as 80, 2026-10-01 or -7d", At: i}
		}
		t.Op, t.Value, t.To = Range, lo, hi
		return t, i + end + 1 - start, nil
	case '>', '<':
		op := s[i]
		i++
		eq := i < len(s) && s[i] == '='
		if eq {
			i++
		}
		v, n, err := bare(s, i)
		if err != nil {
			return nil, 0, err
		}
		if v == "" {
			return nil, 0, &Error{Message: "Missing value after " + string(op), At: i}
		}
		switch {
		case op == '>' && eq:
			t.Op = GreaterEqual
		case op == '>':
			t.Op = Greater
		case eq:
			t.Op = LessEqual
		default:
			t.Op = Less
		}
		t.Value = v
		return t, i + n - start, nil
	}
	v, n, err := bare(s, i)
	if err != nil {
		return nil, 0, err
	}
	if v == "" {
		return nil, 0, &Error{Message: "Unexpected " + string(s[i]), At: i}
	}
	if f, ok := strings.CutSuffix(v, ":"); ok && t.Field == "" && f != "" && !strings.ContainsFunc(f, func(r rune) bool { return r > 127 || !isFieldByte(byte(r)) }) {
		return nil, 0, &Error{Message: "Missing value after " + v, At: start}
	}
	switch {
	case strings.Contains(v, "..") && t.Field != "":
		lo, hi, _ := strings.Cut(v, "..")
		if lo == "" {
			lo = "*"
		}
		if hi == "" {
			hi = "*"
		}
		if strings.ContainsAny(lo+hi, "[]") || strings.Contains(hi, "..") {
			return nil, 0, &Error{Message: "Range bounds are single values such as 80, 2026-10-01 or -7d", At: start}
		}
		t.Op, t.Value, t.To = Range, lo, hi
	case strings.HasSuffix(v, "*") && len(v) > 1:
		t.Op, t.Value = Prefix, strings.TrimRight(v, "*")
		if t.Value == "" {
			return nil, 0, &Error{Message: "A lone * matches nothing; remove it", At: start}
		}
		if strings.Contains(t.Value, "*") {
			return nil, 0, &Error{Message: "Only a trailing * is supported", At: start}
		}
	case v == "*":
		return nil, 0, &Error{Message: "A lone * matches nothing; remove it", At: start}
	default:
		t.Op, t.Value = Match, v
	}
	if strings.HasPrefix(t.Value, "*") {
		return nil, 0, &Error{Message: "Leading wildcards are not supported; a word already matches inside names", At: start}
	}
	return t, i + n - start, nil
}

func isFieldByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-' || b == '.'
}

func isSpaceByte(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }

// bare reads an unquoted value up to a space or parenthesis.
func bare(s string, i int) (string, int, error) {
	j := i
	for j < len(s) {
		r, size := utf8.DecodeRuneInString(s[j:])
		if unicode.IsSpace(r) || r == '(' || r == ')' {
			break
		}
		if r == '"' {
			return "", 0, &Error{Message: "Put quotes around the whole value", At: j}
		}
		j += size
	}
	return s[i:j], j - i, nil
}

// quoted reads a value between delimiters, with backslash escapes for the
// delimiter only (other backslashes are kept, for regular expressions).
func quoted(s string, i int, delim byte) (string, int, error) {
	var b strings.Builder
	j := i + 1
	for j < len(s) {
		c := s[j]
		if c == '\\' && j+1 < len(s) && (s[j+1] == delim || delim == '"' && s[j+1] == '\\') {
			b.WriteByte(s[j+1])
			j += 2
			continue
		}
		if c == delim {
			return b.String(), j + 1 - i, nil
		}
		b.WriteByte(c)
		j++
	}
	what := "quote"
	if delim == '/' {
		what = "/ of a regular expression"
	}
	return "", 0, &Error{Message: "Unclosed " + what, At: i}
}

func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}

func (p *parser) peek() *token {
	if p.pos < len(p.toks) {
		return &p.toks[p.pos]
	}
	return nil
}

func (p *parser) or(depth int) (Node, error) {
	first, err := p.and(depth)
	if err != nil {
		return nil, err
	}
	nodes := []Node{first}
	for t := p.peek(); t != nil && t.kind == tokOr; t = p.peek() {
		p.pos++
		if p.peek() == nil {
			return nil, &Error{Message: "Missing a term after OR", At: t.at}
		}
		n, err := p.and(depth)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, n)
	}
	return group(nodes, true), nil
}

func (p *parser) and(depth int) (Node, error) {
	var nodes []Node
	for {
		t := p.peek()
		if t == nil || t.kind == tokOr || t.kind == tokClose {
			break
		}
		if t.kind == tokAnd {
			if len(nodes) == 0 {
				return nil, &Error{Message: "AND needs a term before it", At: t.at}
			}
			p.pos++
			if n := p.peek(); n == nil || n.kind == tokOr || n.kind == tokClose || n.kind == tokAnd {
				return nil, &Error{Message: "Missing a term after AND", At: t.at}
			}
			continue
		}
		n, err := p.unary(depth)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, n)
	}
	if len(nodes) == 0 {
		at := len(p.src)
		if t := p.peek(); t != nil {
			at = t.at
		}
		return nil, &Error{Message: "Missing a term", At: at}
	}
	return group(nodes, false), nil
}

func (p *parser) unary(depth int) (Node, error) {
	t := p.peek()
	if t.kind == tokNot {
		p.pos++
		if p.peek() == nil {
			return nil, &Error{Message: "Missing a term after " + t.text, At: t.at}
		}
		n, err := p.unary(depth)
		if err != nil {
			return nil, err
		}
		if inner, ok := n.(*Not); ok {
			return inner.Node, nil
		}
		return &Not{Node: n}, nil
	}
	return p.primary(depth)
}

func (p *parser) primary(depth int) (Node, error) {
	t := p.peek()
	switch t.kind {
	case tokOpen:
		if depth+1 > MaxDepth {
			return nil, &Error{Message: fmt.Sprintf("Queries nest at most %d levels", MaxDepth), At: t.at}
		}
		p.pos++
		n, err := p.or(depth + 1)
		if err != nil {
			return nil, err
		}
		c := p.peek()
		if c == nil || c.kind != tokClose {
			return nil, &Error{Message: "Unclosed (", At: t.at}
		}
		p.pos++
		return n, nil
	case tokTerm:
		p.pos++
		return t.term, nil
	}
	return nil, &Error{Message: "Unexpected " + t.text, At: t.at}
}
