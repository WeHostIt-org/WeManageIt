package logql

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// template is the small text template line_format and label_format use:
// {{.label}}, {{__line__}}, {{__timestamp__}}, quoted strings and numbers,
// pipes ({{ .level | ToUpper }}) and function calls ({{ printf "%s %s" .a
// .b }}). It reads only the entry's labels, line and time; there are no
// variables, conditions or functions that reach files, the environment or
// the network.
type template struct {
	parts []tplPart
}

type tplPart struct {
	lit  string
	cmds []tplCmd // a pipeline; nil for literal text
}

// tplCmd is one command: a function with arguments, or a lone operand.
type tplCmd struct {
	fn   string
	args []tplArg
}

type tplArg struct {
	kind string // field, line, time, str, num
	val  string
}

// maxRendered caps a rendered line or label.
const maxRendered = 64 << 10

// tplFuncs are the functions, with their argument counts (the piped value
// counts as the last argument).
var tplFuncs = map[string]int{
	"ToUpper": 1, "upper": 1, "ToLower": 1, "lower": 1, "TrimSpace": 1, "trim": 1, "title": 1,
	"default": 2, "replace": 3, "trunc": 2, "trimPrefix": 2, "trimSuffix": 2, "trimAll": 2,
	"substr": 3, "alignLeft": 2, "alignRight": 2, "regexReplaceAll": 3, "regexReplaceAllLiteral": 3,
	"date": 2, "unixEpoch": 1, "unixEpochMillis": 1, "unixEpochNanos": 1, "printf": -1,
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
		inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(s[i+2:i+j], "-"), "-"))
		cmds, err := parseAction(inner)
		if err != nil {
			return nil, err
		}
		t.parts = append(t.parts, tplPart{cmds: cmds})
		s = s[i+j+2:]
	}
	return t, nil
}

// tokens splits an action into words and quoted strings, keeping |.
func tokens(s string) ([]string, error) {
	var out []string
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t':
			i++
		case c == '|':
			out = append(out, "|")
			i++
		case c == '"' || c == '`':
			j := i + 1
			for j < len(s) && s[j] != c {
				if c == '"' && s[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(s) {
				return nil, fmt.Errorf("unterminated string in template")
			}
			out = append(out, s[i:j+1])
			i = j + 1
		case c == '(' || c == ')':
			return nil, fmt.Errorf("parentheses are not supported in templates")
		default:
			j := i
			for j < len(s) && s[j] != ' ' && s[j] != '\t' && s[j] != '|' {
				j++
			}
			out = append(out, s[i:j])
			i = j
		}
	}
	return out, nil
}

func operand(tok string) (tplArg, bool, error) {
	switch {
	case tok == "__line__":
		return tplArg{kind: "line"}, true, nil
	case tok == "__timestamp__":
		return tplArg{kind: "time"}, true, nil
	case strings.HasPrefix(tok, "."):
		name := tok[1:]
		if name == "" || strings.ContainsAny(name, ".$") {
			return tplArg{}, false, fmt.Errorf("unsupported field %q in template; use {{.label}}", tok)
		}
		return tplArg{kind: "field", val: name}, true, nil
	case strings.HasPrefix(tok, `"`):
		v, err := strconv.Unquote(tok)
		if err != nil {
			return tplArg{}, false, fmt.Errorf("invalid string %s in template", tok)
		}
		return tplArg{kind: "str", val: v}, true, nil
	case strings.HasPrefix(tok, "`"):
		return tplArg{kind: "str", val: strings.Trim(tok, "`")}, true, nil
	}
	if _, err := strconv.ParseFloat(tok, 64); err == nil {
		return tplArg{kind: "num", val: tok}, true, nil
	}
	return tplArg{}, false, nil
}

func parseAction(inner string) ([]tplCmd, error) {
	toks, err := tokens(inner)
	if err != nil {
		return nil, err
	}
	if len(toks) == 0 {
		return nil, fmt.Errorf("empty {{ }} in template")
	}
	var cmds []tplCmd
	var cur []string
	flush := func() error {
		if len(cur) == 0 {
			return fmt.Errorf("empty command in template pipeline")
		}
		cmd := tplCmd{}
		first := cur[0]
		if a, ok, err := operand(first); err != nil {
			return err
		} else if ok {
			if len(cur) > 1 || len(cmds) > 0 {
				return fmt.Errorf("unexpected %q in template", strings.Join(cur, " "))
			}
			cmd.args = []tplArg{a}
		} else {
			n, known := tplFuncs[first]
			if !known {
				return fmt.Errorf("unsupported template function %q", first)
			}
			cmd.fn = first
			for _, x := range cur[1:] {
				a, ok, err := operand(x)
				if err != nil {
					return err
				}
				if !ok {
					return fmt.Errorf("unsupported argument %q to %s in template", x, first)
				}
				cmd.args = append(cmd.args, a)
			}
			got := len(cmd.args)
			if len(cmds) > 0 {
				got++ // the piped value
			}
			if n >= 0 && got != n || n < 0 && got < 1 {
				return fmt.Errorf("%s takes %d arguments in a template, got %d", first, n, got)
			}
		}
		cmds = append(cmds, cmd)
		cur = nil
		return nil
	}
	for _, tk := range toks {
		if tk == "|" {
			if err := flush(); err != nil {
				return nil, err
			}
			continue
		}
		cur = append(cur, tk)
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return cmds, nil
}

func (t *template) render(e *Entry) string {
	var b strings.Builder
	for _, p := range t.parts {
		if p.cmds == nil {
			b.WriteString(p.lit)
		} else {
			b.WriteString(runPipeline(p.cmds, e))
		}
		if b.Len() > maxRendered {
			return truncUTF8(b.String(), maxRendered)
		}
	}
	return b.String()
}

func truncUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func argValue(a tplArg, e *Entry) string {
	switch a.kind {
	case "line":
		return e.Line
	case "time":
		if e.T == 0 {
			return ""
		}
		return time.Unix(0, e.T).UTC().Format(time.RFC3339Nano)
	case "field":
		return e.Labels[a.val]
	}
	return a.val
}

func runPipeline(cmds []tplCmd, e *Entry) string {
	var piped *string
	for _, c := range cmds {
		args := make([]string, 0, len(c.args)+1)
		for _, a := range c.args {
			args = append(args, argValue(a, e))
		}
		if piped != nil {
			args = append(args, *piped)
		}
		var v string
		if c.fn == "" {
			v = args[0]
		} else {
			v = callTpl(c.fn, args)
		}
		piped = &v
	}
	return truncUTF8(*piped, maxRendered)
}

func atoi(s string) int {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	if f > maxRendered {
		f = maxRendered
	}
	if f < -maxRendered {
		f = -maxRendered
	}
	return int(f)
}

func callTpl(fn string, a []string) string {
	last := a[len(a)-1]
	switch fn {
	case "ToUpper", "upper":
		return strings.ToUpper(last)
	case "ToLower", "lower":
		return strings.ToLower(last)
	case "TrimSpace", "trim":
		return strings.TrimSpace(last)
	case "title":
		prev := ' '
		return strings.Map(func(r rune) rune {
			out := r
			if unicode.IsSpace(prev) || prev == '-' || prev == '_' {
				out = unicode.ToTitle(r)
			}
			prev = r
			return out
		}, last)
	case "default":
		if last == "" {
			return a[0]
		}
		return last
	case "replace":
		return strings.ReplaceAll(a[2], a[0], a[1])
	case "trunc":
		n := atoi(a[0])
		r := []rune(last)
		switch {
		case n >= 0 && n < len(r):
			return string(r[:n])
		case n < 0 && -n < len(r):
			return string(r[len(r)+n:])
		}
		return last
	case "trimPrefix":
		return strings.TrimPrefix(last, a[0])
	case "trimSuffix":
		return strings.TrimSuffix(last, a[0])
	case "trimAll":
		return strings.Trim(last, a[0])
	case "substr":
		r := []rune(last)
		s, e := atoi(a[0]), atoi(a[1])
		if s < 0 {
			s = 0
		}
		if e < 0 || e > len(r) {
			e = len(r)
		}
		if s > e {
			return ""
		}
		return string(r[s:e])
	case "alignLeft", "alignRight":
		n := atoi(a[0])
		r := []rune(last)
		if n <= len(r) {
			if n < 0 {
				return last
			}
			return string(r[:n])
		}
		pad := strings.Repeat(" ", n-len(r))
		if fn == "alignLeft" {
			return last + pad
		}
		return pad + last
	case "regexReplaceAll", "regexReplaceAllLiteral":
		re, err := cachedRegexp(a[0])
		if err != nil {
			return a[1]
		}
		if fn == "regexReplaceAllLiteral" {
			return re.ReplaceAllLiteralString(a[1], a[2])
		}
		return re.ReplaceAllString(a[1], a[2])
	case "date":
		t, ok := parseTime(last)
		if !ok {
			return last
		}
		return t.Format(a[0])
	case "unixEpoch", "unixEpochMillis", "unixEpochNanos":
		t, ok := parseTime(last)
		if !ok {
			return ""
		}
		switch fn {
		case "unixEpochMillis":
			return strconv.FormatInt(t.UnixMilli(), 10)
		case "unixEpochNanos":
			return strconv.FormatInt(t.UnixNano(), 10)
		}
		return strconv.FormatInt(t.Unix(), 10)
	case "printf":
		vals := make([]any, len(a)-1)
		for i, x := range a[1:] {
			vals[i] = x
		}
		return fmt.Sprintf(a[0], vals...)
	}
	return last
}

func parseTime(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		switch {
		case n > 1e17:
			return time.Unix(0, n).UTC(), true
		case n > 1e11:
			return time.UnixMilli(n).UTC(), true
		}
		return time.Unix(n, 0).UTC(), true
	}
	return time.Time{}, false
}

var reCache = map[string]*regexp.Regexp{}

func cachedRegexp(s string) (*regexp.Regexp, error) {
	if re, ok := reCache[s]; ok {
		return re, nil
	}
	re, err := regexp.Compile(s)
	if err == nil && len(reCache) < 256 {
		reCache[s] = re
	}
	return re, err
}
