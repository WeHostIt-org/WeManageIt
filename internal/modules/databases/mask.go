package databases

import (
	"strings"
	"unicode/utf8"
)

// Query text is sensitive: literals in it can be names, addresses,
// tokens or passwords (ALTER ROLE … PASSWORD '…'). People who may not see
// it raw get it masked: every string, number and comment replaced, and
// the rest cut short.
const (
	// rawQueryMax caps raw query text (Postgres itself keeps
	// track_activity_query_size bytes, 1024 by default).
	rawQueryMax = 2048
	// maskedQueryMax caps masked query text.
	maskedQueryMax = 200
)

func identByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// maskQuery replaces the literals of an SQL text with ?, drops comments,
// folds whitespace and cuts the result to maskedQueryMax characters.
// Parameters ($1) and quoted identifiers stay. An unterminated string or
// comment hides the rest of the text: masking errs on the side of hiding.
func maskQuery(q string) string {
	var b strings.Builder
	b.Grow(min(len(q), maskedQueryMax*2))
	n := len(q)
	prevIdent := func(i int) bool { return i > 0 && identByte(q[i-1]) }
	for i := 0; i < n; {
		c := q[i]
		switch {
		case c == '-' && i+1 < n && q[i+1] == '-':
			j := strings.IndexByte(q[i:], '\n')
			if j < 0 {
				i = n
			} else {
				i += j
			}
			b.WriteByte(' ')
		case c == '/' && i+1 < n && q[i+1] == '*':
			depth, j := 1, i+2
			for j < n && depth > 0 {
				switch {
				case q[j] == '/' && j+1 < n && q[j+1] == '*':
					depth++
					j += 2
				case q[j] == '*' && j+1 < n && q[j+1] == '/':
					depth--
					j += 2
				default:
					j++
				}
			}
			i = j
			b.WriteByte(' ')
		case c == '\'':
			// E'…' strings take backslash escapes; others double the quote.
			escapes := i > 0 && (q[i-1] == 'e' || q[i-1] == 'E') && !prevIdent(i-1)
			j := i + 1
			for j < n {
				if escapes && q[j] == '\\' {
					j += 2
					continue
				}
				if q[j] == '\'' {
					if j+1 < n && q[j+1] == '\'' {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			// A prefix (E, B, X, U&) is dropped with its string.
			out := b.String()
			if k := len(out); k > 0 && !prevIdent(i-1) && (out[k-1] == 'e' || out[k-1] == 'E' || out[k-1] == 'b' || out[k-1] == 'B' || out[k-1] == 'x' || out[k-1] == 'X') {
				b.Reset()
				b.WriteString(out[:k-1])
			} else if k > 1 && out[k-1] == '&' && (out[k-2] == 'u' || out[k-2] == 'U') {
				b.Reset()
				b.WriteString(out[:k-2])
			}
			b.WriteByte('?')
			i = min(j, n)
		case c == '"':
			j := i + 1
			for j < n {
				if q[j] == '"' {
					if j+1 < n && q[j+1] == '"' {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			b.WriteString(q[i:min(j, n)])
			i = min(j, n)
		case c == '$' && !prevIdent(i):
			// $1 is a parameter; $tag$…$tag$ and $$…$$ are strings.
			j := i + 1
			for j < n && identByte(q[j]) && q[j] != '$' {
				j++
			}
			tag := q[i:min(j+1, n)]
			if j < n && q[j] == '$' && (j == i+1 || !(q[i+1] >= '0' && q[i+1] <= '9')) {
				end := strings.Index(q[j+1:], tag)
				if end < 0 {
					i = n
				} else {
					i = j + 1 + end + len(tag)
				}
				b.WriteByte('?')
				continue
			}
			b.WriteString(q[i:j])
			i = j
		case c >= '0' && c <= '9' && !prevIdent(i), c == '.' && i+1 < n && q[i+1] >= '0' && q[i+1] <= '9' && !prevIdent(i):
			j := i
			for j < n && (identByte(q[j]) && q[j] != '$' || q[j] == '.' ||
				(q[j] == '+' || q[j] == '-') && j > i && (q[j-1] == 'e' || q[j-1] == 'E')) {
				j++
			}
			b.WriteByte('?')
			i = j
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			b.WriteByte(' ')
			i++
		default:
			b.WriteByte(c)
			i++
		}
	}
	return clip(strings.Join(strings.Fields(b.String()), " "), maskedQueryMax)
}

// clip cuts s to max characters, marking a cut with an ellipsis, and
// never splits a character.
func clip(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	n := 0
	for i := range s {
		if n == max {
			return strings.TrimRight(s[:i], " ") + "…"
		}
		n++
	}
	return s
}
