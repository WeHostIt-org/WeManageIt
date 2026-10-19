package uptime

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The CSS sanitizer tokenizes a status page's stylesheet as CSS Syntax
// Level 3 describes and writes every token back in a canonical form.
// Because each token is rebuilt, nothing the author wrote reaches the page
// byte for byte: escapes are decoded before they are checked, strings and
// URLs are re-quoted with "<" and ">" escaped, and identifiers escape every
// character that is not a name character. The output therefore cannot
// close its <style> element or open an HTML comment, whatever the input.

// MaxCSS is the largest stylesheet a page may have.
const MaxCSS = 256 << 10

// SanitizeCSS checks a status page's CSS and rebuilds it. It refuses
// @import, @charset, @namespace and unknown at-rules, expression(),
// behavior, -moz-binding, javascript: and url()s other than the page's own
// files, data: images and fonts and (when external) https: images. The
// error names each refusal and its line.
func SanitizeCSS(css string, external bool) (string, error) {
	return sanitizeCSS(css, cssOptions{external: external})
}

type cssOptions struct {
	external bool
	// slug, when set, limits /status/<slug>/assets/ URLs to this page and
	// rewrites relative assets/<id> URLs to that absolute path.
	slug string
}

type tokenKind int

const (
	tkEOF tokenKind = iota
	tkWS
	tkComment
	tkIdent
	tkFunction
	tkAt
	tkHash
	tkString
	tkBadString
	tkURL
	tkBadURL
	tkDelim
	tkNumber
	tkPercent
	tkDimension
	tkCDO
	tkCDC
	tkColon
	tkSemicolon
	tkComma
	tkOpenSquare
	tkCloseSquare
	tkOpenParen
	tkCloseParen
	tkOpenCurly
	tkCloseCurly
)

type cssToken struct {
	kind tokenKind
	// value is the decoded name, string, URL or delimiter.
	value string
	// repr is a number's text as written (digits, sign, point, exponent).
	repr string
	unit string
	line int
	// newline marks whitespace that held a line break.
	newline bool
}

type cssTokenizer struct {
	s    []rune
	i    int
	line int
}

func newCSSTokenizer(css string) *cssTokenizer {
	css = strings.ReplaceAll(css, "\r\n", "\n")
	css = strings.NewReplacer("\r", "\n", "\f", "\n", "\x00", "�").Replace(css)
	// Invalid UTF-8 becomes U+FFFD when converted to runes.
	return &cssTokenizer{s: []rune(css), line: 1}
}

func (t *cssTokenizer) at(k int) rune {
	if t.i+k < len(t.s) && t.i+k >= 0 {
		return t.s[t.i+k]
	}
	return -1
}

func isNameStart(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c >= 0x80
}

func isName(c rune) bool { return isNameStart(c) || c >= '0' && c <= '9' || c == '-' }

func isDigit(c rune) bool { return c >= '0' && c <= '9' }

func isHex(c rune) bool { return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

func isWS(c rune) bool { return c == ' ' || c == '\t' || c == '\n' }

func validEscape(a, b rune) bool { return a == '\\' && b != '\n' && b != -1 }

func startsIdent(a, b, c rune) bool {
	switch {
	case a == '-':
		return isNameStart(b) || b == '-' || validEscape(b, c)
	case isNameStart(a):
		return true
	case a == '\\':
		return validEscape(a, b)
	}
	return false
}

func startsNumber(a, b, c rune) bool {
	switch {
	case a == '+' || a == '-':
		return isDigit(b) || b == '.' && isDigit(c)
	case a == '.':
		return isDigit(b)
	}
	return isDigit(a)
}

// advance moves past one code point, counting lines.
func (t *cssTokenizer) advance() rune {
	c := t.at(0)
	if c == '\n' {
		t.line++
	}
	t.i++
	return c
}

// escape decodes an escape after its backslash.
func (t *cssTokenizer) escape() rune {
	c := t.advance()
	if c == -1 {
		return 0xFFFD
	}
	if !isHex(c) {
		return c
	}
	hex := string(c)
	for len(hex) < 6 && isHex(t.at(0)) {
		hex += string(t.advance())
	}
	if isWS(t.at(0)) {
		t.advance()
	}
	v, _ := strconv.ParseUint(hex, 16, 32)
	if v == 0 || v >= 0xD800 && v <= 0xDFFF || v > 0x10FFFF {
		return 0xFFFD
	}
	return rune(v)
}

func (t *cssTokenizer) name() string {
	var b strings.Builder
	for {
		c := t.at(0)
		switch {
		case isName(c):
			b.WriteRune(t.advance())
		case validEscape(c, t.at(1)):
			t.advance()
			b.WriteRune(t.escape())
		default:
			return b.String()
		}
	}
}

func (t *cssTokenizer) next() cssToken {
	line := t.line
	tok := func(k tokenKind, v string) cssToken { return cssToken{kind: k, value: v, line: line} }
	c := t.at(0)
	switch {
	case c == -1:
		return tok(tkEOF, "")
	case c == '/' && t.at(1) == '*':
		t.i += 2
		for t.at(0) != -1 && !(t.at(0) == '*' && t.at(1) == '/') {
			t.advance()
		}
		if t.at(0) != -1 {
			t.i += 2
		}
		return tok(tkComment, "")
	case isWS(c):
		nl := false
		for isWS(t.at(0)) {
			if t.advance() == '\n' {
				nl = true
			}
		}
		w := tok(tkWS, " ")
		w.newline = nl
		return w
	case c == '"' || c == '\'':
		t.advance()
		return t.str(c, line)
	case c == '#':
		if isName(t.at(1)) || validEscape(t.at(1), t.at(2)) {
			t.advance()
			return tok(tkHash, t.name())
		}
	case c == '(':
		t.advance()
		return tok(tkOpenParen, "(")
	case c == ')':
		t.advance()
		return tok(tkCloseParen, ")")
	case c == '[':
		t.advance()
		return tok(tkOpenSquare, "[")
	case c == ']':
		t.advance()
		return tok(tkCloseSquare, "]")
	case c == '{':
		t.advance()
		return tok(tkOpenCurly, "{")
	case c == '}':
		t.advance()
		return tok(tkCloseCurly, "}")
	case c == ',':
		t.advance()
		return tok(tkComma, ",")
	case c == ':':
		t.advance()
		return tok(tkColon, ":")
	case c == ';':
		t.advance()
		return tok(tkSemicolon, ";")
	case c == '<' && t.at(1) == '!' && t.at(2) == '-' && t.at(3) == '-':
		t.i += 4
		return tok(tkCDO, "")
	case c == '-' && t.at(1) == '-' && t.at(2) == '>':
		t.i += 3
		return tok(tkCDC, "")
	case c == '@':
		if startsIdent(t.at(1), t.at(2), t.at(3)) {
			t.advance()
			return tok(tkAt, t.name())
		}
	}
	if startsNumber(c, t.at(1), t.at(2)) {
		return t.numeric(line)
	}
	if startsIdent(c, t.at(1), t.at(2)) {
		return t.identLike(line)
	}
	t.advance()
	return tok(tkDelim, string(c))
}

func (t *cssTokenizer) str(quote rune, line int) cssToken {
	var b strings.Builder
	for {
		c := t.at(0)
		switch {
		case c == -1:
			return cssToken{kind: tkString, value: b.String(), line: line}
		case c == quote:
			t.advance()
			return cssToken{kind: tkString, value: b.String(), line: line}
		case c == '\n':
			return cssToken{kind: tkBadString, line: line}
		case c == '\\':
			t.advance()
			if t.at(0) == -1 {
				continue
			}
			if t.at(0) == '\n' {
				t.advance()
				continue
			}
			b.WriteRune(t.escape())
		default:
			b.WriteRune(t.advance())
		}
	}
}

func (t *cssTokenizer) numeric(line int) cssToken {
	start := t.i
	if t.at(0) == '+' || t.at(0) == '-' {
		t.i++
	}
	for isDigit(t.at(0)) {
		t.i++
	}
	if t.at(0) == '.' && isDigit(t.at(1)) {
		t.i++
		for isDigit(t.at(0)) {
			t.i++
		}
	}
	if (t.at(0) == 'e' || t.at(0) == 'E') && (isDigit(t.at(1)) || (t.at(1) == '+' || t.at(1) == '-') && isDigit(t.at(2))) {
		t.i += 2
		for isDigit(t.at(0)) {
			t.i++
		}
	}
	repr := string(t.s[start:t.i])
	switch {
	case startsIdent(t.at(0), t.at(1), t.at(2)):
		return cssToken{kind: tkDimension, repr: repr, unit: t.name(), line: line}
	case t.at(0) == '%':
		t.i++
		return cssToken{kind: tkPercent, repr: repr, line: line}
	}
	return cssToken{kind: tkNumber, repr: repr, line: line}
}

func (t *cssTokenizer) identLike(line int) cssToken {
	name := t.name()
	if strings.EqualFold(name, "url") && t.at(0) == '(' {
		t.advance()
		for isWS(t.at(0)) && isWS(t.at(1)) {
			t.advance()
		}
		if q := t.at(0); q == '"' || q == '\'' || isWS(q) && (t.at(1) == '"' || t.at(1) == '\'') {
			return cssToken{kind: tkFunction, value: name, line: line}
		}
		return t.url(line)
	}
	if t.at(0) == '(' {
		t.advance()
		return cssToken{kind: tkFunction, value: name, line: line}
	}
	return cssToken{kind: tkIdent, value: name, line: line}
}

func (t *cssTokenizer) url(line int) cssToken {
	var b strings.Builder
	for isWS(t.at(0)) {
		t.advance()
	}
	bad := func() cssToken {
		// Consume the remnants of a bad URL.
		for t.at(0) != -1 && t.at(0) != ')' {
			if validEscape(t.at(0), t.at(1)) {
				t.advance()
				t.escape()
				continue
			}
			t.advance()
		}
		if t.at(0) == ')' {
			t.advance()
		}
		return cssToken{kind: tkBadURL, line: line}
	}
	for {
		c := t.at(0)
		switch {
		case c == ')':
			t.advance()
			return cssToken{kind: tkURL, value: b.String(), line: line}
		case c == -1:
			return cssToken{kind: tkURL, value: b.String(), line: line}
		case isWS(c):
			for isWS(t.at(0)) {
				t.advance()
			}
			if t.at(0) == ')' || t.at(0) == -1 {
				t.advance()
				return cssToken{kind: tkURL, value: b.String(), line: line}
			}
			return bad()
		case c == '"' || c == '\'' || c == '(' || c < 0x20 && c != '\t' || c == 0x7F:
			return bad()
		case c == '\\':
			if !validEscape(c, t.at(1)) {
				return bad()
			}
			t.advance()
			b.WriteRune(t.escape())
		default:
			b.WriteRune(t.advance())
		}
	}
}

// hexEscape writes c as a CSS hex escape followed by the terminating space.
func hexEscape(b *strings.Builder, c rune) {
	b.WriteString(`\` + strconv.FormatInt(int64(c), 16) + " ")
}

// serializeName writes a name, escaping every code point that is not a
// name character.
func serializeName(b *strings.Builder, name string, ident bool) {
	if ident && name == "-" {
		b.WriteString(`\-`)
		return
	}
	runes := []rune(name)
	for i, c := range runes {
		switch {
		case c == 0:
			b.WriteRune(0xFFFD)
		case ident && i == 0 && isDigit(c), ident && i == 1 && isDigit(c) && runes[0] == '-':
			hexEscape(b, c)
		case isName(c):
			b.WriteRune(c)
		default:
			hexEscape(b, c)
		}
	}
}

func serializeString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, c := range s {
		switch {
		case c == 0:
			b.WriteRune(0xFFFD)
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteRune(c)
		case c < 0x20 || c == 0x7F || c == '<' || c == '>' || c == '&':
			hexEscape(b, c)
		default:
			b.WriteRune(c)
		}
	}
	b.WriteByte('"')
}

var (
	allowedAtRules = []string{"media", "supports", "font-face", "keyframes", "-webkit-keyframes", "-moz-keyframes", "layer", "container",
		"page", "property", "counter-style", "font-feature-values", "font-palette-values", "scope", "starting-style", "view-transition",
		"position-try", "stylistic", "styleset", "character-variant", "swash", "ornaments", "annotation",
		"top-left-corner", "top-left", "top-center", "top-right", "top-right-corner", "bottom-left-corner", "bottom-left", "bottom-center",
		"bottom-right", "bottom-right-corner", "left-top", "left-middle", "left-bottom", "right-top", "right-middle", "right-bottom"}
	// Functions whose string arguments are URLs.
	urlFunctions   = []string{"url", "src", "image", "image-set", "-webkit-image-set", "cross-fade", "-webkit-cross-fade"}
	cssAssetPath   = regexp.MustCompile(`^/status/([a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?)/assets/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)
	cssAssetRel    = regexp.MustCompile(`^(?:\./)?assets/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)
	cssDataURL     = regexp.MustCompile(`^data:(?:image/(?:png|jpeg|gif|webp)|font/[a-z0-9.+-]{1,40}|application/(?:font-woff2?|x-font-woff))(?:;base64)?,[A-Za-z0-9+/=%._~-]*$`)
	cssFragmentURL = regexp.MustCompile(`^#[A-Za-z][A-Za-z0-9_-]{0,100}$`)
)

// checkURL decides whether a stylesheet may load u and returns the URL to
// write.
func (o cssOptions) checkURL(u string, fontFace bool) (string, error) {
	u = strings.TrimSpace(u)
	switch {
	case u == "":
		return "", errors.New("an empty url()")
	case cssFragmentURL.MatchString(u):
		return u, nil
	case cssAssetRel.MatchString(u):
		if o.slug != "" {
			return "/status/" + o.slug + "/assets/" + cssAssetRel.FindStringSubmatch(u)[1], nil
		}
		return u, nil
	case cssAssetPath.MatchString(u):
		if o.slug != "" && cssAssetPath.FindStringSubmatch(u)[1] != o.slug {
			return "", fmt.Errorf("url(%s), another page's file", clip(u))
		}
		return u, nil
	case len(u) > 5 && strings.EqualFold(u[:5], "data:"):
		if i := strings.IndexByte(u, ','); i > 0 {
			if clean := strings.ToLower(u[:i]) + u[i:]; cssDataURL.MatchString(clean) {
				return clean, nil
			}
		}
		return "", fmt.Errorf("url(%s): data: URLs may only hold PNG, JPEG, GIF or WebP images or fonts", clip(u))
	case len(u) > 6 && strings.EqualFold(u[:6], "https:"):
		if !o.external {
			return "", fmt.Errorf("url(%s): external images are off for this page (upload the file or turn on external images)", clip(u))
		}
		if fontFace {
			return "", fmt.Errorf("url(%s): fonts must be the page's own files", clip(u))
		}
		p, err := url.Parse(u)
		if err != nil || p.Host == "" || p.User != nil {
			return "", fmt.Errorf("url(%s) is not a valid https address", clip(u))
		}
		return "https:" + u[6:], nil
	}
	return "", fmt.Errorf("url(%s): only the page's files (assets/<id>), data: images and fonts%s may be used", clip(u),
		map[bool]string{true: " and https: images", false: ""}[o.external])
}

func clip(s string) string {
	if utf8.RuneCountInString(s) > 60 {
		return string([]rune(s)[:57]) + "…"
	}
	return s
}

func sanitizeCSS(css string, o cssOptions) (string, error) {
	out, problems, err := sanitizeCSSProblems(css, o)
	if err != nil {
		return "", err
	}
	if len(problems) > 0 {
		list := make([]string, 0, min(len(problems), 10))
		for _, p := range problems[:min(len(problems), 10)] {
			list = append(list, fmt.Sprintf("line %d: %s", p.Line, p.Message))
		}
		return "", errors.New(strings.Join(list, "; "))
	}
	return out, nil
}

// cssFindings checks a stylesheet for the editor: the rebuilt CSS when it
// is clean, and each refusal as a Finding.
func cssFindings(css string, o cssOptions) (string, []Finding) {
	out, problems, err := sanitizeCSSProblems(css, o)
	if err != nil {
		return "", []Finding{{Kind: "limit", Message: "The CSS: " + err.Error()}}
	}
	for i, p := range problems {
		problems[i].Message = fmt.Sprintf("CSS line %d: %s", p.Line, p.Message)
	}
	return out, problems
}

// sanitizeCSSProblems rebuilds a stylesheet and lists what it refuses (as
// css findings with their line); the error is a limit.
func sanitizeCSSProblems(css string, o cssOptions) (string, []Finding, error) {
	if len(css) > MaxCSS {
		return "", nil, fmt.Errorf("the CSS is %d KiB; the limit is 256 KiB", len(css)>>10)
	}
	t := newCSSTokenizer(css)
	var toks []cssToken
	for {
		tok := t.next()
		if tok.kind == tkEOF {
			break
		}
		toks = append(toks, tok)
	}
	var b strings.Builder
	var problems []Finding
	refuse := func(line int, format string, args ...any) {
		if len(problems) < 100 {
			problems = append(problems, Finding{Kind: "css", Message: fmt.Sprintf(format, args...), Line: line})
		}
	}
	// blocks holds each open block's at-rule (or "" for a style rule);
	// funcs each open parenthesis's function name.
	var blocks, funcs []string
	pendingAt := ""
	prev := tkWS
	emit := func(k tokenKind, s string) {
		b.WriteString(s)
		prev = k
	}
	for i, tok := range toks {
		low := strings.ToLower(tok.value)
		switch tok.kind {
		case tkWS:
			if tok.newline {
				emit(tkWS, "\n")
			} else {
				emit(tkWS, " ")
			}
		case tkComment, tkCDO, tkCDC:
			// A comment between two tokens keeps them apart.
			if prev != tkWS && i+1 < len(toks) && toks[i+1].kind != tkWS {
				emit(tkComment, "/**/")
			}
		case tkIdent:
			switch low {
			case "behavior", "-ms-behavior", "-moz-binding", "binding":
				refuse(tok.line, "%s is not allowed", tok.value)
			case "javascript", "vbscript":
				refuse(tok.line, "%s: is not allowed", tok.value)
			}
			serializeName(&b, tok.value, true)
			prev = tkIdent
		case tkFunction:
			if strings.Contains(low, "expression") {
				refuse(tok.line, "%s() is not allowed", tok.value)
			}
			// A value computed later could hold any URL.
			if slices.Contains([]string{"var", "env", "attr", "if"}, low) && slices.ContainsFunc(funcs, func(f string) bool { return slices.Contains(urlFunctions, f) }) {
				refuse(tok.line, "%s() inside %s() is not allowed; write the address itself", tok.value, funcs[len(funcs)-1])
			}
			funcs = append(funcs, low)
			serializeName(&b, tok.value, true)
			emit(tkFunction, "(")
		case tkAt:
			switch {
			case low == "import" || low == "charset" || low == "namespace":
				refuse(tok.line, "@%s is not allowed", tok.value)
			case !slices.Contains(allowedAtRules, low):
				refuse(tok.line, "@%s is not a supported at-rule", tok.value)
			}
			pendingAt = low
			b.WriteByte('@')
			serializeName(&b, tok.value, true)
			prev = tkAt
		case tkHash:
			b.WriteByte('#')
			serializeName(&b, tok.value, false)
			prev = tkHash
		case tkString:
			lowv := strings.ToLower(strings.Map(func(r rune) rune {
				if r <= ' ' || r == 0x7F {
					return -1
				}
				return r
			}, tok.value))
			v := tok.value
			if len(funcs) > 0 && slices.Contains(urlFunctions, funcs[len(funcs)-1]) {
				clean, err := o.checkURL(v, slices.Contains(blocks, "font-face"))
				if err != nil {
					refuse(tok.line, "%v", err)
				}
				v = clean
			} else if strings.Contains(lowv, "javascript:") || strings.Contains(lowv, "vbscript:") {
				refuse(tok.line, "javascript: is not allowed")
			}
			serializeString(&b, v)
			prev = tkString
		case tkURL:
			clean, err := o.checkURL(tok.value, slices.Contains(blocks, "font-face"))
			if err != nil {
				refuse(tok.line, "%v", err)
			}
			b.WriteString("url(")
			serializeString(&b, clean)
			emit(tkURL, ")")
		case tkBadString:
			refuse(tok.line, "a string is not closed before the end of the line")
		case tkBadURL:
			refuse(tok.line, "a url() is malformed (quote it, and escape spaces and parentheses)")
		case tkNumber:
			emit(tkNumber, tok.repr)
		case tkPercent:
			emit(tkPercent, tok.repr+"%")
		case tkDimension:
			b.WriteString(tok.repr)
			unit := tok.unit
			// A unit starting with e and a digit would read as an exponent.
			if r := []rune(unit); len(r) > 1 && (r[0] == 'e' || r[0] == 'E') && (isDigit(r[1]) || (r[1] == '-' || r[1] == '+')) {
				hexEscape(&b, r[0])
				unit = string(r[1:])
				serializeName(&b, unit, false)
			} else {
				serializeName(&b, unit, true)
			}
			prev = tkDimension
		case tkDelim:
			switch tok.value {
			case "<":
				// Never "</" or "<!": a space follows unless "<=".
				if i+1 < len(toks) && toks[i+1].kind == tkDelim && toks[i+1].value == "=" {
					emit(tkDelim, "<")
				} else {
					emit(tkDelim, "< ")
				}
			case "\\":
				emit(tkWS, " ")
			default:
				emit(tkDelim, tok.value)
			}
		case tkColon, tkComma:
			emit(tok.kind, tok.value)
		case tkSemicolon:
			pendingAt = ""
			emit(tkSemicolon, ";")
		case tkOpenParen:
			funcs = append(funcs, "")
			emit(tkOpenParen, "(")
		case tkCloseParen:
			if len(funcs) > 0 {
				funcs = funcs[:len(funcs)-1]
			}
			emit(tkCloseParen, ")")
		case tkOpenSquare, tkCloseSquare:
			emit(tok.kind, tok.value)
		case tkOpenCurly:
			blocks = append(blocks, pendingAt)
			pendingAt = ""
			funcs = nil
			emit(tkOpenCurly, "{")
		case tkCloseCurly:
			if len(blocks) > 0 {
				blocks = blocks[:len(blocks)-1]
			}
			pendingAt = ""
			funcs = nil
			emit(tkCloseCurly, "}")
		}
	}
	if len(problems) > 0 {
		return "", problems, nil
	}
	// Close what the author left open, so the page's rules end here.
	for range funcs {
		b.WriteByte(')')
	}
	for range blocks {
		b.WriteByte('}')
	}
	out := b.String()
	if len(out) > 2*MaxCSS {
		return "", nil, errors.New("the CSS grows past 512 KiB when rebuilt; simplify it")
	}
	return out, nil, nil
}
