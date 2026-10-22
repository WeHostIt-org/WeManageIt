// Package promql parses and evaluates the subset of PromQL that real
// dashboards use (see docs/design/observability-workspace.md §6.1). It is
// written for WeManageIt rather than imported, so Core does not carry the
// Prometheus module tree. Anything outside the subset fails with an error
// that names the feature.
package promql

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type tokKind int

const (
	tEOF tokKind = iota
	tIdent
	tNumber
	tDuration
	tString
	tLParen
	tRParen
	tLBrace
	tRBrace
	tLBracket
	tRBracket
	tComma
	tColon
	tAt
	tOp // + - * / % ^ == != <= >= < > = =~ !~
)

type token struct {
	kind tokKind
	val  string
	pos  int
}

// Error is a parse or evaluation error.
type Error struct {
	Pos int
	Msg string
}

func (e *Error) Error() string {
	if e.Pos >= 0 {
		return fmt.Sprintf("%s (at character %d)", e.Msg, e.Pos+1)
	}
	return e.Msg
}

func errf(pos int, format string, args ...any) error {
	return &Error{Pos: pos, Msg: fmt.Sprintf(format, args...)}
}

type lexer struct {
	in   string
	pos  int
	toks []token
}

func lex(in string) ([]token, error) {
	l := &lexer{in: in}
	// Inside [...] a number followed by a unit is a duration.
	bracket := 0
	for {
		l.skipSpace()
		if l.pos >= len(l.in) {
			l.toks = append(l.toks, token{tEOF, "", l.pos})
			return l.toks, nil
		}
		start := l.pos
		c := l.in[l.pos]
		switch {
		case c == '(':
			l.emit(tLParen, start, 1)
		case c == ')':
			l.emit(tRParen, start, 1)
		case c == '{':
			l.emit(tLBrace, start, 1)
		case c == '}':
			l.emit(tRBrace, start, 1)
		case c == '[':
			bracket++
			l.emit(tLBracket, start, 1)
		case c == ']':
			bracket--
			l.emit(tRBracket, start, 1)
		case c == ',':
			l.emit(tComma, start, 1)
		case c == ':':
			l.emit(tColon, start, 1)
		case c == '@':
			l.emit(tAt, start, 1)
		case c == '"' || c == '\'' || c == '`':
			s, err := l.str(c)
			if err != nil {
				return nil, err
			}
			l.toks = append(l.toks, token{tString, s, start})
		case c == '=' || c == '!' || c == '<' || c == '>':
			if l.pos+1 < len(l.in) {
				two := l.in[l.pos : l.pos+2]
				if two == "==" || two == "!=" || two == "<=" || two == ">=" || two == "=~" || two == "!~" {
					l.emit(tOp, start, 2)
					continue
				}
			}
			if c == '!' {
				return nil, errf(start, `unexpected character "!"`)
			}
			l.emit(tOp, start, 1)
		case strings.IndexByte("+-*/%^", c) >= 0:
			l.emit(tOp, start, 1)
		case c >= '0' && c <= '9' || c == '.' && l.pos+1 < len(l.in) && isDigit(l.in[l.pos+1]):
			if err := l.number(); err != nil {
				return nil, err
			}
		case c == '_' || unicode.IsLetter(rune(c)):
			for l.pos < len(l.in) && (isIdent(l.in[l.pos]) || l.in[l.pos] == ':') {
				l.pos++
			}
			word := l.in[start:l.pos]
			lw := strings.ToLower(word)
			if lw == "inf" || lw == "nan" {
				l.toks = append(l.toks, token{tNumber, word, start})
				continue
			}
			l.toks = append(l.toks, token{tIdent, word, start})
		case c == '#':
			for l.pos < len(l.in) && l.in[l.pos] != '\n' {
				l.pos++
			}
		default:
			r, _ := utf8.DecodeRuneInString(l.in[l.pos:])
			return nil, errf(start, "unexpected character %q", r)
		}
		_ = bracket
	}
}

func (l *lexer) emit(k tokKind, start, n int) {
	l.pos += n
	l.toks = append(l.toks, token{k, l.in[start:l.pos], start})
}

func (l *lexer) skipSpace() {
	for l.pos < len(l.in) {
		switch l.in[l.pos] {
		case ' ', '\t', '\n', '\r':
			l.pos++
		default:
			return
		}
	}
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || isDigit(c)
}

func (l *lexer) str(q byte) (string, error) {
	start := l.pos
	l.pos++
	if q == '`' {
		end := strings.IndexByte(l.in[l.pos:], '`')
		if end < 0 {
			return "", errf(start, "unterminated raw string")
		}
		s := l.in[l.pos : l.pos+end]
		l.pos += end + 1
		return s, nil
	}
	for l.pos < len(l.in) {
		c := l.in[l.pos]
		if c == '\\' {
			l.pos += 2
			continue
		}
		if c == q {
			raw := l.in[start : l.pos+1]
			l.pos++
			if q == '\'' {
				// Go's unquote wants double quotes.
				body := raw[1 : len(raw)-1]
				body = strings.ReplaceAll(body, `\'`, `'`)
				body = strings.ReplaceAll(body, `"`, `\"`)
				raw = `"` + body + `"`
			}
			s, err := strconv.Unquote(raw)
			if err != nil {
				return "", errf(start, "invalid string %s", raw)
			}
			return s, nil
		}
		if c == '\n' {
			break
		}
		l.pos++
	}
	return "", errf(start, "unterminated string")
}

// number reads a number, or a duration when units follow (5m, 1h30m).
func (l *lexer) number() error {
	start := l.pos
	if strings.HasPrefix(l.in[l.pos:], "0x") || strings.HasPrefix(l.in[l.pos:], "0X") {
		l.pos += 2
		for l.pos < len(l.in) && strings.IndexByte("0123456789abcdefABCDEF", l.in[l.pos]) >= 0 {
			l.pos++
		}
		l.toks = append(l.toks, token{tNumber, l.in[start:l.pos], start})
		return nil
	}
	for l.pos < len(l.in) && (isDigit(l.in[l.pos]) || l.in[l.pos] == '.') {
		l.pos++
	}
	// Exponent.
	if l.pos < len(l.in) && (l.in[l.pos] == 'e' || l.in[l.pos] == 'E') {
		p := l.pos + 1
		if p < len(l.in) && (l.in[p] == '+' || l.in[p] == '-') {
			p++
		}
		if p < len(l.in) && isDigit(l.in[p]) {
			l.pos = p
			for l.pos < len(l.in) && isDigit(l.in[l.pos]) {
				l.pos++
			}
			l.toks = append(l.toks, token{tNumber, l.in[start:l.pos], start})
			return nil
		}
	}
	// Duration units.
	if l.pos < len(l.in) && strings.IndexByte("smhdwy", l.in[l.pos]) >= 0 {
		for l.pos < len(l.in) && (isDigit(l.in[l.pos]) || strings.IndexByte("smhdwy", l.in[l.pos]) >= 0) {
			l.pos++
		}
		if l.pos < len(l.in) && isIdent(l.in[l.pos]) {
			return errf(start, "invalid duration %q", l.in[start:l.pos+1])
		}
		l.toks = append(l.toks, token{tDuration, l.in[start:l.pos], start})
		return nil
	}
	if l.pos < len(l.in) && isIdent(l.in[l.pos]) {
		return errf(start, "invalid number %q", l.in[start:l.pos+1])
	}
	l.toks = append(l.toks, token{tNumber, l.in[start:l.pos], start})
	return nil
}

// ParseDuration parses a Prometheus duration (1h30m, 5m, 500ms, 2d, 1w, 1y).
func ParseDuration(s string) (time.Duration, error) {
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	units := map[string]time.Duration{"ms": time.Millisecond, "s": time.Second, "m": time.Minute, "h": time.Hour,
		"d": 24 * time.Hour, "w": 7 * 24 * time.Hour, "y": 365 * 24 * time.Hour}
	var total time.Duration
	i := 0
	for i < len(s) {
		j := i
		for j < len(s) && isDigit(s[j]) {
			j++
		}
		if j == i {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		n, err := strconv.ParseInt(s[i:j], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		k := j
		for k < len(s) && !isDigit(s[k]) {
			k++
		}
		u, ok := units[s[j:k]]
		if !ok {
			return 0, fmt.Errorf("invalid duration unit in %q", s)
		}
		total += time.Duration(n) * u
		i = k
	}
	return total, nil
}

// FormatDuration renders a duration the way PromQL writes it.
func FormatDuration(d time.Duration) string {
	if d == 0 {
		return "0s"
	}
	ms := d.Milliseconds()
	var b strings.Builder
	if ms < 0 {
		b.WriteByte('-')
		ms = -ms
	}
	for _, u := range []struct {
		n int64
		s string
	}{{365 * 86400000, "y"}, {7 * 86400000, "w"}, {86400000, "d"}, {3600000, "h"}, {60000, "m"}, {1000, "s"}, {1, "ms"}} {
		if ms >= u.n {
			fmt.Fprintf(&b, "%d%s", ms/u.n, u.s)
			ms %= u.n
		}
	}
	return b.String()
}
