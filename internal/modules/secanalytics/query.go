package secanalytics

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The rule condition language. A condition is text such as
//
//	source = "pangolin" and action in ("auth_failed", "denied") and not srcIp in (10.0.0.0/8)
//
// It is parsed into a tree, checked against the source's fields and compiled
// to a Go predicate. It is never handed to SQL or a shell as text: the only
// SQL it reaches is the equality pre-filter (pushdown), which binds values as
// parameters against a fixed list of columns. Every input is bounded.
const (
	maxQueryBytes   = 4096
	maxTokens       = 1024
	maxDepth        = 32
	maxListItems    = 256
	maxLiteralBytes = 1024
	maxRegexBytes   = 512
	maxRegexes      = 16
)

// Field types.
const (
	tText = iota
	tNum
	tIP
)

// Field is one field a source's records carry, as the editor lists it.
type Field struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Label string `json:"label"`
	// column, when set, is the SQL column an equality pre-filter may use.
	column string
	kind   int
}

func text(name, label, column string) Field {
	return Field{Name: name, Type: "text", Label: label, column: column, kind: tText}
}
func num(name, label string) Field {
	return Field{Name: name, Type: "number", Label: label, kind: tNum}
}
func ip(name, label string) Field { return Field{Name: name, Type: "address", Label: label, kind: tIP} }

// Sources are the stores a rule reads, all already kept by WeManageIt:
// security events (sec_events), per-minute traffic (sec_flows), the audit
// trail and Observe's logs.
var Sources = []string{"events", "flows", "audit", "logs", "fim"}

// catalogs are each source's fields.
var catalogs = map[string][]Field{
	"events": {
		text("source", "Event source (fail2ban, crowdsec, pangolin, cloudflare, traefik, host_fw, ids, netflow)", "source"),
		text("action", "What happened (block, allow, ban, denied, auth_failed, rate_limited, new_destination…)", "action"),
		ip("srcIp", "Source address"), ip("dstIp", "Destination address"), num("port", "Port"),
		text("proto", "Protocol", "proto"), text("rule", "Rule, jail or scenario", ""),
		text("environment", "Server ID", ""), text("server", "Server name", ""),
		text("geo", "Country of the source address", "geo"), num("asn", "Network (AS number)"), text("asOrg", "Network owner", ""),
		text("host", "HTTP host", ""), text("method", "HTTP method", ""), text("path", "HTTP path", ""),
		num("status", "HTTP status"), text("userAgent", "User agent", ""),
	},
	"flows": {
		text("direction", "Direction (out, in, local, forward)", "direction"), text("proto", "Protocol", "proto"),
		ip("remote", "Remote address"), num("port", "Service port"), text("process", "Process", ""), text("container", "Container", ""),
		text("environment", "Server ID", ""), text("server", "Server name", ""),
		text("geo", "Country of the remote address", ""), num("asn", "Network (AS number)"), text("asOrg", "Network owner", ""),
		num("bytesIn", "Bytes received"), num("bytesOut", "Bytes sent"), num("connections", "New connections"),
	},
	"audit": {
		text("actor", "Who acted", ""), text("actorRole", "Their role (admin, operator, viewer)", ""),
		text("action", "Audited action, such as auth.login", "action"), text("resource", "What it acted on", ""),
		text("outcome", "Outcome, such as success or failed", ""), text("category", "Category", ""),
		ip("address", "Client address"), text("geo", "Country of the client address", ""), num("asn", "Network (AS number)"), text("asOrg", "Network owner", ""),
	},
	"logs": {
		text("body", "The log line", ""), text("severity", "Severity", ""), ip("bodyIp", "First address in the line"),
		text("environment", "Server ID", ""), text("server", "Server name", ""),
	},
	// fim is file integrity monitoring's changes (phase SA2).
	"fim": {
		text("path", "Path, or user:, group:, module: or container: and a name", ""),
		text("change", "Change (added, modified, metadata, removed)", "change"),
		text("category", "Category (ssh_keys, ssh, cron, systemd, sudo, account, docker, binary, boot, kernel_module, container, application, config, other)", "category"),
		text("kind", "Kind (file, directory, link, other, user, group, module, container)", "kind"),
		text("duringUpdate", "During a package update (yes or no)", ""), text("mode", "Permissions, such as 0644", ""),
		text("owner", "Owner and group IDs, such as 0:0", ""), text("hashBefore", "SHA-256 before", ""), text("hashAfter", "SHA-256 after", ""),
		text("detail", "What a sensor reports (users, groups, containers)", ""),
		text("environment", "Server ID", ""), text("server", "Server name", ""),
	},
}

var labelField = regexp.MustCompile(`^label\.[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// fieldOf finds a field of a source; logs also take label.<name>.
func fieldOf(source, name string) (Field, bool) {
	for _, f := range catalogs[source] {
		if f.Name == name {
			return f, true
		}
	}
	if source == "logs" && labelField.MatchString(name) {
		return text(name, "Log label", ""), true
	}
	return Field{}, false
}

func fieldNames(source string) string {
	var n []string
	for _, f := range catalogs[source] {
		n = append(n, f.Name)
	}
	if source == "logs" {
		n = append(n, "label.<name>")
	}
	return strings.Join(n, ", ")
}

// Record is one event, flow, audit entry or log line, with its fields.
// Values are string, int64, netip.Addr or netip.Prefix (a truncated
// address).
type Record struct {
	// Key is unique within the source, for de-duplication.
	Key    string
	At     time.Time
	Env    string
	Server string
	// Weight is how many events the record stands for (sampled events).
	Weight int
	F      map[string]any
}

func (r *Record) text(name string) string {
	switch v := r.F[name].(type) {
	case string:
		return v
	case int64:
		return strconv.FormatInt(v, 10)
	case netip.Addr:
		return v.String()
	case netip.Prefix:
		return v.String()
	}
	return ""
}

func (r *Record) number(name string) (float64, bool) {
	switch v := r.F[name].(type) {
	case int64:
		return float64(v), true
	case string:
		f, err := strconv.ParseFloat(v, 64)
		return f, err == nil
	}
	return 0, false
}

// Node is a parsed condition.
type Node struct {
	// Op is and, or, not, kw (a keyword: a quoted string alone) or a
	// comparison: = != > >= < <= contains startswith endswith like matches
	// in.
	Op     string
	Kids   []*Node
	Field  string
	Values []string
}

type token struct {
	kind string // ident, string, word, op, ( ) ,
	text string
	pos  int
}

var wordChars = func() [256]bool {
	var t [256]bool
	for c := 'a'; c <= 'z'; c++ {
		t[c] = true
	}
	for c := 'A'; c <= 'Z'; c++ {
		t[c] = true
	}
	for c := '0'; c <= '9'; c++ {
		t[c] = true
	}
	for _, c := range "_.:/-*?" {
		t[c] = true
	}
	return t
}()

func lex(src string) ([]token, error) {
	var out []token
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '(' || c == ')' || c == ',':
			out = append(out, token{string(c), string(c), i})
			i++
		case c == '=':
			out = append(out, token{"op", "=", i})
			i++
		case c == '!' || c == '>' || c == '<':
			if i+1 < len(src) && src[i+1] == '=' {
				out = append(out, token{"op", src[i : i+2], i})
				i += 2
			} else if c == '!' {
				return nil, fmt.Errorf("Unexpected ! at %d; use != or not", i+1)
			} else {
				out = append(out, token{"op", string(c), i})
				i++
			}
		case c == '"' || c == '\'':
			j := i + 1
			var b strings.Builder
			for ; j < len(src) && src[j] != c; j++ {
				if src[j] == '\\' && j+1 < len(src) {
					j++
					switch src[j] {
					case 'n':
						b.WriteByte('\n')
					case 't':
						b.WriteByte('\t')
					default:
						b.WriteByte(src[j])
					}
					continue
				}
				b.WriteByte(src[j])
			}
			if j >= len(src) {
				return nil, fmt.Errorf("Unclosed quote at %d", i+1)
			}
			if b.Len() > maxLiteralBytes {
				return nil, fmt.Errorf("A value is longer than %d bytes", maxLiteralBytes)
			}
			out = append(out, token{"string", b.String(), i})
			i = j + 1
		case wordChars[c]:
			j := i
			for j < len(src) && wordChars[src[j]] {
				j++
			}
			if j-i > maxLiteralBytes {
				return nil, fmt.Errorf("A value is longer than %d bytes", maxLiteralBytes)
			}
			out = append(out, token{"word", src[i:j], i})
			i = j
		default:
			return nil, fmt.Errorf("Unexpected character %q at %d", c, i+1)
		}
		if len(out) > maxTokens {
			return nil, fmt.Errorf("The condition is longer than %d parts", maxTokens)
		}
	}
	return out, nil
}

var identPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)

var wordOps = map[string]bool{"contains": true, "startswith": true, "endswith": true, "like": true, "matches": true, "in": true}

type parser struct {
	toks []token
	i    int
}

func (p *parser) peek() *token {
	if p.i < len(p.toks) {
		return &p.toks[p.i]
	}
	return nil
}

func (p *parser) keyword(w string) bool {
	t := p.peek()
	return t != nil && t.kind == "word" && strings.EqualFold(t.text, w)
}

// Parse reads a condition. An empty condition is nil (every record).
func Parse(src string) (*Node, error) {
	if len(src) > maxQueryBytes {
		return nil, fmt.Errorf("A condition is at most %d bytes", maxQueryBytes)
	}
	toks, err := lex(src)
	if err != nil {
		return nil, err
	}
	if len(toks) == 0 {
		return nil, nil
	}
	p := &parser{toks: toks}
	n, err := p.or(0)
	if err != nil {
		return nil, err
	}
	if t := p.peek(); t != nil {
		return nil, fmt.Errorf("Unexpected %q at %d", t.text, t.pos+1)
	}
	return n, nil
}

func (p *parser) or(depth int) (*Node, error) {
	if depth > maxDepth {
		return nil, errors.New("The condition is nested too deeply")
	}
	left, err := p.and(depth + 1)
	if err != nil {
		return nil, err
	}
	kids := []*Node{left}
	for p.keyword("or") {
		p.i++
		n, err := p.and(depth + 1)
		if err != nil {
			return nil, err
		}
		kids = append(kids, n)
	}
	if len(kids) == 1 {
		return left, nil
	}
	return &Node{Op: "or", Kids: kids}, nil
}

func (p *parser) and(depth int) (*Node, error) {
	left, err := p.unary(depth + 1)
	if err != nil {
		return nil, err
	}
	kids := []*Node{left}
	for p.keyword("and") {
		p.i++
		n, err := p.unary(depth + 1)
		if err != nil {
			return nil, err
		}
		kids = append(kids, n)
	}
	if len(kids) == 1 {
		return left, nil
	}
	return &Node{Op: "and", Kids: kids}, nil
}

func (p *parser) unary(depth int) (*Node, error) {
	if depth > maxDepth {
		return nil, errors.New("The condition is nested too deeply")
	}
	t := p.peek()
	if t == nil {
		return nil, errors.New("The condition ends too early")
	}
	switch {
	case t.kind == "word" && strings.EqualFold(t.text, "not"):
		p.i++
		n, err := p.unary(depth + 1)
		if err != nil {
			return nil, err
		}
		return &Node{Op: "not", Kids: []*Node{n}}, nil
	case t.kind == "(":
		p.i++
		n, err := p.or(depth + 1)
		if err != nil {
			return nil, err
		}
		if c := p.peek(); c == nil || c.kind != ")" {
			return nil, fmt.Errorf("Missing ) for the ( at %d", t.pos+1)
		}
		p.i++
		return n, nil
	case t.kind == "string":
		p.i++
		return &Node{Op: "kw", Values: []string{t.text}}, nil
	case t.kind == "word" && identPattern.MatchString(t.text):
		return p.comparison()
	}
	return nil, fmt.Errorf("Expected a field, a quoted keyword, not or ( at %d", t.pos+1)
}

func (p *parser) comparison() (*Node, error) {
	f := p.toks[p.i]
	p.i++
	t := p.peek()
	if t == nil {
		return nil, fmt.Errorf("Expected an operator after %s", f.text)
	}
	var op string
	switch {
	case t.kind == "op":
		op = t.text
	case t.kind == "word" && wordOps[strings.ToLower(t.text)]:
		op = strings.ToLower(t.text)
	default:
		return nil, fmt.Errorf("Expected an operator after %s at %d", f.text, t.pos+1)
	}
	p.i++
	n := &Node{Op: op, Field: f.text}
	if op == "in" {
		if c := p.peek(); c == nil || c.kind != "(" {
			return nil, fmt.Errorf("in takes a list in parentheses, after %s", f.text)
		}
		p.i++
		for {
			v, err := p.value()
			if err != nil {
				return nil, err
			}
			n.Values = append(n.Values, v)
			if len(n.Values) > maxListItems {
				return nil, fmt.Errorf("A list has at most %d values", maxListItems)
			}
			c := p.peek()
			if c != nil && c.kind == "," {
				p.i++
				continue
			}
			if c != nil && c.kind == ")" {
				p.i++
				break
			}
			return nil, fmt.Errorf("Expected , or ) in the list after %s", f.text)
		}
		return n, nil
	}
	v, err := p.value()
	if err != nil {
		return nil, err
	}
	n.Values = []string{v}
	return n, nil
}

func (p *parser) value() (string, error) {
	t := p.peek()
	if t == nil || (t.kind != "string" && t.kind != "word") {
		return "", errors.New("Expected a value")
	}
	p.i++
	return t.text, nil
}

// String writes a condition in its canonical form.
func (n *Node) String() string {
	if n == nil {
		return ""
	}
	return n.write(0)
}

func quote(v string) string {
	if v != "" && identPattern.MatchString(v) && !wordOps[strings.ToLower(v)] && !isKeyword(v) {
		return quoted(v)
	}
	if _, err := strconv.ParseFloat(v, 64); err == nil {
		return v
	}
	if _, err := netip.ParsePrefix(v); err == nil {
		return v
	}
	if _, err := netip.ParseAddr(v); err == nil {
		return v
	}
	return quoted(v)
}

var quoter = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`)

// quoted writes a literal the way lex reads it back.
func quoted(v string) string { return `"` + quoter.Replace(v) + `"` }

func isKeyword(v string) bool {
	switch strings.ToLower(v) {
	case "and", "or", "not":
		return true
	}
	return false
}

func (n *Node) write(parent int) string {
	// precedence: or 1, and 2, not 3
	switch n.Op {
	case "or", "and":
		prec, sep := 1, " or "
		if n.Op == "and" {
			prec, sep = 2, " and "
		}
		parts := make([]string, len(n.Kids))
		for i, k := range n.Kids {
			parts[i] = k.write(prec)
		}
		s := strings.Join(parts, sep)
		if parent > prec {
			return "(" + s + ")"
		}
		return s
	case "not":
		return "not " + n.Kids[0].write(3)
	case "kw":
		return quoted(n.Values[0])
	case "in":
		vals := make([]string, len(n.Values))
		for i, v := range n.Values {
			vals[i] = quote(v)
		}
		return n.Field + " in (" + strings.Join(vals, ", ") + ")"
	}
	return n.Field + " " + n.Op + " " + quote(n.Values[0])
}

// pred is a compiled condition.
type pred func(*Record) bool

// compiler keeps the budget of regular expressions.
type compiler struct {
	source  string
	regexes int
}

// Compile checks a condition against a source's fields and turns it into
// a predicate. A nil node matches every record.
func Compile(source string, n *Node) (pred, error) {
	if _, ok := catalogs[source]; !ok {
		return nil, fmt.Errorf("Unknown source %q", source)
	}
	if n == nil {
		return func(*Record) bool { return true }, nil
	}
	c := &compiler{source: source}
	return c.node(n)
}

// CompileText parses and compiles.
func CompileText(source, where string) (pred, *Node, error) {
	n, err := Parse(where)
	if err != nil {
		return nil, nil, err
	}
	p, err := Compile(source, n)
	return p, n, err
}

func (c *compiler) node(n *Node) (pred, error) {
	switch n.Op {
	case "and", "or":
		kids := make([]pred, len(n.Kids))
		for i, k := range n.Kids {
			p, err := c.node(k)
			if err != nil {
				return nil, err
			}
			kids[i] = p
		}
		if n.Op == "and" {
			return func(r *Record) bool {
				for _, k := range kids {
					if !k(r) {
						return false
					}
				}
				return true
			}, nil
		}
		return func(r *Record) bool {
			for _, k := range kids {
				if k(r) {
					return true
				}
			}
			return false
		}, nil
	case "not":
		k, err := c.node(n.Kids[0])
		if err != nil {
			return nil, err
		}
		return func(r *Record) bool { return !k(r) }, nil
	case "kw":
		lit := strings.ToLower(n.Values[0])
		var fields []string
		if c.source == "logs" {
			fields = []string{"body"}
		} else {
			for _, f := range catalogs[c.source] {
				if f.kind == tText {
					fields = append(fields, f.Name)
				}
			}
		}
		return func(r *Record) bool {
			for _, f := range fields {
				if containsFold(r.text(f), lit) {
					return true
				}
			}
			return false
		}, nil
	}
	f, ok := fieldOf(c.source, n.Field)
	if !ok {
		return nil, fmt.Errorf("Unknown field %s; %s records have %s", n.Field, c.source, fieldNames(c.source))
	}
	if f.kind == tNum && (n.Op == "contains" || n.Op == "startswith" || n.Op == "endswith" || n.Op == "like" || n.Op == "matches") {
		return nil, fmt.Errorf("%s is a number; compare it with = != > >= < <= or in", n.Field)
	}
	if f.kind == tNum && (n.Op == "contains" || n.Op == "startswith" || n.Op == "endswith" || n.Op == "like" || n.Op == "matches") {
		return nil, fmt.Errorf("%s is a number; compare it with = != > >= < <= or in", n.Field)
	}
	switch n.Op {
	case "contains", "startswith", "endswith":
		lit := strings.ToLower(n.Values[0])
		name := f.Name
		switch n.Op {
		case "contains":
			return func(r *Record) bool { return containsFold(r.text(name), lit) }, nil
		case "startswith":
			return func(r *Record) bool { return hasPrefixFold(r.text(name), lit) }, nil
		default:
			return func(r *Record) bool { return hasSuffixFold(r.text(name), lit) }, nil
		}
	case "like", "matches":
		if c.regexes++; c.regexes > maxRegexes {
			return nil, fmt.Errorf("A condition uses at most %d patterns", maxRegexes)
		}
		pattern := n.Values[0]
		if n.Op == "like" {
			pattern = globRegexp(pattern)
		} else if len(pattern) > maxRegexBytes {
			return nil, fmt.Errorf("A regular expression is at most %d bytes", maxRegexBytes)
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", n.Field, err)
		}
		name := f.Name
		return func(r *Record) bool { return re.MatchString(r.text(name)) }, nil
	}
	switch f.kind {
	case tNum:
		return c.numeric(f, n)
	case tIP:
		return c.address(f, n)
	}
	name := f.Name
	switch n.Op {
	case "=", "!=":
		lit, neg := n.Values[0], n.Op == "!="
		return func(r *Record) bool { return strings.EqualFold(r.text(name), lit) != neg }, nil
	case "in":
		set := make(map[string]bool, len(n.Values))
		for _, v := range n.Values {
			set[strings.ToLower(v)] = true
		}
		return func(r *Record) bool { return set[strings.ToLower(r.text(name))] }, nil
	}
	return nil, fmt.Errorf("%s is text; compare it with =, !=, in, contains, startswith, endswith, like or matches", n.Field)
}

func (c *compiler) numeric(f Field, n *Node) (pred, error) {
	vals := make([]float64, len(n.Values))
	for i, v := range n.Values {
		x, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, fmt.Errorf("%s is a number; %q is not", n.Field, v)
		}
		vals[i] = x
	}
	name, x := f.Name, vals[0]
	get := func(r *Record) (float64, bool) { return r.number(name) }
	switch n.Op {
	case "=":
		return func(r *Record) bool { v, ok := get(r); return ok && v == x }, nil
	case "!=":
		return func(r *Record) bool { v, ok := get(r); return !ok || v != x }, nil
	case ">":
		return func(r *Record) bool { v, ok := get(r); return ok && v > x }, nil
	case ">=":
		return func(r *Record) bool { v, ok := get(r); return ok && v >= x }, nil
	case "<":
		return func(r *Record) bool { v, ok := get(r); return ok && v < x }, nil
	case "<=":
		return func(r *Record) bool { v, ok := get(r); return ok && v <= x }, nil
	case "in":
		return func(r *Record) bool {
			v, ok := get(r)
			if !ok {
				return false
			}
			for _, y := range vals {
				if v == y {
					return true
				}
			}
			return false
		}, nil
	}
	return nil, fmt.Errorf("Unknown operator %s", n.Op)
}

// address compares an address field with addresses and ranges. A stored
// address that was truncated to its network matches an address inside it.
func (c *compiler) address(f Field, n *Node) (pred, error) {
	var prefixes []netip.Prefix
	for _, v := range n.Values {
		p, err := parseNet(v)
		if err != nil {
			return nil, fmt.Errorf("%s is an address; %q is not an address or range", n.Field, v)
		}
		prefixes = append(prefixes, p)
	}
	name := f.Name
	in := func(r *Record) bool {
		switch v := r.F[name].(type) {
		case netip.Addr:
			for _, p := range prefixes {
				if p.Contains(v) {
					return true
				}
			}
		case netip.Prefix:
			for _, p := range prefixes {
				if p.Overlaps(v) {
					return true
				}
			}
		}
		return false
	}
	switch n.Op {
	case "=", "in":
		return in, nil
	case "!=":
		return func(r *Record) bool { return !in(r) }, nil
	}
	return nil, fmt.Errorf("%s is an address; compare it with =, !=, in, contains, startswith, endswith, like or matches", n.Field)
}

// parseNet reads an address as a one-address range, or a range.
func parseNet(v string) (netip.Prefix, error) {
	if p, err := netip.ParsePrefix(v); err == nil {
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(v)
	if err != nil {
		return netip.Prefix{}, err
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// globRegexp turns a Sigma-style wildcard (* any run, ? one character, \
// escapes) into a case-insensitive anchored regular expression.
func globRegexp(g string) string {
	var b strings.Builder
	b.WriteString("(?is)^")
	for i := 0; i < len(g); i++ {
		switch c := g[i]; c {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		case '\\':
			if i+1 < len(g) {
				i++
				b.WriteString(regexp.QuoteMeta(string(g[i])))
			} else {
				b.WriteString(`\\`)
			}
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return b.String()
}

func containsFold(s, lower string) bool {
	if lower == "" {
		return true
	}
	if len(s) < len(lower) {
		return false
	}
	return strings.Contains(strings.ToLower(s), lower)
}

func hasPrefixFold(s, lower string) bool {
	return len(s) >= len(lower) && strings.EqualFold(s[:len(lower)], lower)
}

func hasSuffixFold(s, lower string) bool {
	return len(s) >= len(lower) && strings.EqualFold(s[len(s)-len(lower):], lower)
}

// pushdown is an equality pre-filter on a fixed column: lower(column) =
// ANY(values), with the values bound as a parameter.
type pushdown struct {
	Column string
	Values []string
}

// pushdowns are the top-level equality conditions on pre-filter columns:
// records failing them cannot match, so the store need not return them.
func pushdowns(source string, n *Node) []pushdown {
	if n == nil {
		return nil
	}
	var conj []*Node
	if n.Op == "and" {
		conj = n.Kids
	} else {
		conj = []*Node{n}
	}
	var out []pushdown
	for _, k := range conj {
		if k.Op != "=" && k.Op != "in" {
			continue
		}
		f, ok := fieldOf(source, k.Field)
		if !ok || f.column == "" {
			continue
		}
		vals := make([]string, len(k.Values))
		for i, v := range k.Values {
			vals[i] = strings.ToLower(v)
		}
		sort.Strings(vals)
		out = append(out, pushdown{Column: f.column, Values: vals})
	}
	return out
}

// mergePushdowns keeps only pre-filters every rule shares, so one read
// serves them all: a column filtered by every rule, with the union of
// their values.
func mergePushdowns(sets [][]pushdown) []pushdown {
	if len(sets) == 0 {
		return nil
	}
	union := map[string]map[string]bool{}
	count := map[string]int{}
	for _, set := range sets {
		seen := map[string]bool{}
		for _, p := range set {
			if union[p.Column] == nil {
				union[p.Column] = map[string]bool{}
			}
			for _, v := range p.Values {
				union[p.Column][v] = true
			}
			if !seen[p.Column] {
				seen[p.Column] = true
				count[p.Column]++
			}
		}
	}
	var out []pushdown
	for col, n := range count {
		if n != len(sets) {
			continue
		}
		var vals []string
		for v := range union[col] {
			vals = append(vals, v)
		}
		sort.Strings(vals)
		out = append(out, pushdown{Column: col, Values: vals})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Column < out[j].Column })
	return out
}
