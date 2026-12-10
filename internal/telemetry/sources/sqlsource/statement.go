package sqlsource

import (
	"errors"
	"strings"
)

// ErrMultipleStatements refuses a query with more than one statement.
var ErrMultipleStatements = errors.New("only one SQL statement can run per query; remove the semicolon between statements")

// ErrEmpty is returned for a query with no statement.
var ErrEmpty = errors.New("the query is empty")

// SingleStatement checks that sql holds one statement and returns it
// without its trailing semicolons, whitespace and comments. A semicolon
// counts only outside string literals, quoted identifiers, comments and
// (Postgres) dollar-quoted strings or (MySQL) backtick identifiers.
func SingleStatement(sql string, d Dialect) (string, error) {
	end := -1 // index of the first top-level semicolon
	lastCode := 0
	i := 0
	n := len(sql)
	for i < n {
		c := sql[i]
		switch {
		case c == '[' && (d == MSSQL || d == SQLite):
			j := i + 1
			for ; j < n; j++ {
				if sql[j] != ']' {
					continue
				}
				// ]] is an escaped bracket inside a T-SQL identifier.
				if d == MSSQL && j+1 < n && sql[j+1] == ']' {
					j++
					continue
				}
				break
			}
			if j >= n {
				return "", errors.New("the query has an unterminated quoted identifier")
			}
			if end >= 0 {
				return "", ErrMultipleStatements
			}
			i = j + 1
			lastCode = i
			continue
		case c == '\'' || c == '"' || (c == '`' && (d == MySQL || d == ClickHouse || d == SQLite)):
			backslash := (d == MySQL && c != '`') || d == ClickHouse
			if d == Postgres && c == '\'' && i > 0 && (sql[i-1] == 'E' || sql[i-1] == 'e') && (i < 2 || !isIdent(sql[i-2])) {
				backslash = true
			}
			k, err := skipQuoted(sql, i, c, backslash)
			if err != nil {
				return "", err
			}
			if end >= 0 {
				return "", ErrMultipleStatements
			}
			i = k
			lastCode = i
			continue
		case c == '-' && i+1 < n && sql[i+1] == '-' && (d != MySQL || i+2 >= n || isSpace(sql[i+2])):
			i = skipLine(sql, i)
			continue
		case c == '#' && (d == MySQL || d == ClickHouse):
			i = skipLine(sql, i)
			continue
		case c == '/' && i+1 < n && sql[i+1] == '*':
			if d == MySQL && i+2 < n && sql[i+2] == '!' {
				// MySQL runs the content of /*! … */ comments: treat it
				// as code.
				if end >= 0 {
					return "", ErrMultipleStatements
				}
				i += 3
				continue
			}
			k, err := skipBlock(sql, i, d == Postgres || d == MSSQL || d == ClickHouse)
			if err != nil {
				return "", err
			}
			i = k
			continue
		case c == '$' && d == Postgres && (i == 0 || !isIdent(sql[i-1])):
			if tag, ok := dollarTag(sql, i); ok {
				close := strings.Index(sql[i+len(tag):], tag)
				if close < 0 {
					return "", errors.New("the query has an unterminated dollar-quoted string")
				}
				if end >= 0 {
					return "", ErrMultipleStatements
				}
				i += len(tag) + close + len(tag)
				lastCode = i
				continue
			}
		case c == ';':
			if end < 0 {
				end = i
			}
			i++
			continue
		case isSpace(c):
			i++
			continue
		}
		if end >= 0 {
			return "", ErrMultipleStatements
		}
		i++
		lastCode = i
	}
	stmt := sql
	if end >= 0 {
		stmt = sql[:end]
	} else {
		stmt = sql[:lastCode]
	}
	if strings.TrimSpace(stmt) == "" {
		return "", ErrEmpty
	}
	return strings.TrimSpace(stmt), nil
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

func skipQuoted(s string, i int, q byte, backslash bool) (int, error) {
	for k := i + 1; k < len(s); k++ {
		switch s[k] {
		case '\\':
			if backslash {
				k++
			}
		case q:
			if k+1 < len(s) && s[k+1] == q {
				k++
				continue
			}
			return k + 1, nil
		}
	}
	switch q {
	case '\'':
		return 0, errors.New("the query has an unterminated string literal")
	case '`':
		return 0, errors.New("the query has an unterminated quoted identifier")
	}
	return 0, errors.New("the query has an unterminated quoted identifier or string")
}

func skipLine(s string, i int) int {
	k := strings.IndexByte(s[i:], '\n')
	if k < 0 {
		return len(s)
	}
	return i + k + 1
}

func skipBlock(s string, i int, nested bool) (int, error) {
	depth := 0
	for k := i; k < len(s)-1; k++ {
		if s[k] == '/' && s[k+1] == '*' {
			if depth == 0 || nested {
				depth++
			}
			k++
			continue
		}
		if s[k] == '*' && s[k+1] == '/' {
			depth--
			k++
			if depth == 0 {
				return k + 1, nil
			}
		}
	}
	return 0, errors.New("the query has an unterminated comment")
}

// dollarTag returns the $tag$ starting at i.
func dollarTag(s string, i int) (string, bool) {
	k := i + 1
	if k < len(s) && s[k] >= '0' && s[k] <= '9' {
		return "", false // a parameter such as $1
	}
	for k < len(s) && s[k] != '$' {
		c := s[k]
		if !(isIdent(c) || c >= 0x80) {
			return "", false
		}
		k++
	}
	if k >= len(s) {
		return "", false
	}
	return s[i : k+1], true
}
