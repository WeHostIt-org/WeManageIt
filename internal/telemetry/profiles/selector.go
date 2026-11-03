package profiles

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

// Matcher is one label matcher of a selector.
type Matcher struct {
	Name  string
	Op    string // = != =~ !~
	Value string
}

func (m Matcher) String() string { return m.Name + m.Op + strconv.Quote(m.Value) }

// Selector is a label selector such as {service_name="api", env=~"prod.*"}.
type Selector []Matcher

func (s Selector) String() string {
	parts := make([]string, len(s))
	for i, m := range s {
		parts[i] = m.String()
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

const maxSelector = 4096

// ParseSelector reads a label selector. An empty string selects
// everything.
func ParseSelector(s string) (Selector, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "{}" {
		return Selector{}, nil
	}
	if len(s) > maxSelector {
		return nil, errors.New("the selector is too long")
	}
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return nil, errors.New(`a selector looks like {service_name="api"}`)
	}
	p := &selParser{s: s[1 : len(s)-1]}
	var out Selector
	for {
		p.space()
		if p.done() {
			break
		}
		m, err := p.matcher()
		if err != nil {
			return nil, err
		}
		out = append(out, m)
		p.space()
		if p.done() {
			break
		}
		if !p.take(",") {
			return nil, fmt.Errorf("expected a comma at %q", p.rest())
		}
	}
	return out, nil
}

type selParser struct {
	s string
	i int
}

func (p *selParser) done() bool   { return p.i >= len(p.s) }
func (p *selParser) rest() string { return p.s[p.i:] }
func (p *selParser) space() {
	for p.i < len(p.s) && unicode.IsSpace(rune(p.s[p.i])) {
		p.i++
	}
}
func (p *selParser) take(t string) bool {
	if strings.HasPrefix(p.rest(), t) {
		p.i += len(t)
		return true
	}
	return false
}

var labelNameRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.]*`)

func (p *selParser) matcher() (Matcher, error) {
	name := labelNameRe.FindString(p.rest())
	if name == "" {
		return Matcher{}, fmt.Errorf("expected a label name at %q", p.rest())
	}
	p.i += len(name)
	p.space()
	var op string
	for _, o := range []string{"=~", "!~", "!=", "="} {
		if p.take(o) {
			op = o
			break
		}
	}
	if op == "" {
		return Matcher{}, fmt.Errorf("expected =, !=, =~ or !~ after %s", name)
	}
	p.space()
	if p.done() || (p.s[p.i] != '"' && p.s[p.i] != '\'' && p.s[p.i] != '`') {
		return Matcher{}, fmt.Errorf("the value of %s must be quoted", name)
	}
	q := p.s[p.i]
	j := p.i + 1
	for j < len(p.s) && p.s[j] != q {
		if p.s[j] == '\\' && q != '`' {
			j++
		}
		j++
	}
	if j >= len(p.s) {
		return Matcher{}, fmt.Errorf("the value of %s is not closed", name)
	}
	raw := p.s[p.i : j+1]
	if q == '\'' {
		raw = `"` + strings.ReplaceAll(raw[1:len(raw)-1], `"`, `\"`) + `"`
	}
	v, err := strconv.Unquote(raw)
	if err != nil {
		return Matcher{}, fmt.Errorf("the value of %s is not a valid string", name)
	}
	p.i = j + 1
	if op == "=~" || op == "!~" {
		if _, err := regexp.Compile("^(?:" + v + ")$"); err != nil {
			return Matcher{}, fmt.Errorf("the pattern for %s is not a valid regular expression", name)
		}
	}
	return Matcher{name, op, v}, nil
}

// Scope limits a selector to what a person may read. All and the
// environments come from the person's reach. Profiles that name no Server
// (Core's own, targets without a Server) are for administrators only.
type Scope struct {
	promql.Scope
	Admin bool
}

// Restrict adds the scope's matchers to s.
func (sc Scope) Restrict(s Selector) Selector {
	out := append(Selector{}, s...)
	ps := sc.Scope
	if !sc.Admin {
		ps.Instance = false
		if ps.All {
			// Every Server, but not profiles without one.
			out = append(out, Matcher{model.Environment, "!=", ""})
		}
	}
	for _, m := range ps.Matchers() {
		out = append(out, Matcher{m.Name, string(m.Type), m.Value})
	}
	return out
}

// ServiceSelector builds {service_name="..."} plus extra equality labels,
// in a stable order.
func ServiceSelector(service string, labels map[string]string) Selector {
	var s Selector
	if service != "" {
		s = append(s, Matcher{"service_name", "=", service})
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		s = append(s, Matcher{k, "=", labels[k]})
	}
	return s
}

// LegacyName is the name parameter of Pyroscope's /ingest:
// app.cpu{key=value,...}. Core restamps its labels the same way as a push.
type LegacyName struct {
	App    string
	Labels []Label
}

// ParseLegacyName reads app{k=v,...}.
func ParseLegacyName(s string) (LegacyName, error) {
	var n LegacyName
	if len(s) > maxSelector {
		return n, errors.New("the name is too long")
	}
	i := strings.IndexByte(s, '{')
	if i < 0 {
		n.App = s
		return n, checkApp(n.App)
	}
	if !strings.HasSuffix(s, "}") {
		return n, errors.New("the name's labels are not closed")
	}
	n.App = s[:i]
	body := strings.TrimSpace(s[i+1 : len(s)-1])
	if body != "" {
		for _, kv := range strings.Split(body, ",") {
			k, v, ok := strings.Cut(kv, "=")
			k = strings.TrimSpace(k)
			if !ok || !labelNameRe.MatchString(k) || labelNameRe.FindString(k) != k {
				return n, fmt.Errorf("invalid label %q in the name", kv)
			}
			n.Labels = append(n.Labels, Label{k, strings.TrimSpace(v)})
		}
	}
	return n, checkApp(n.App)
}

func checkApp(app string) error {
	if app == "" || strings.ContainsAny(app, "{}=,\n\r") {
		return errors.New("the name needs an application name")
	}
	return nil
}

// String writes the name back. Values may not hold the characters the
// format cannot carry.
func (n LegacyName) String() (string, error) {
	if len(n.Labels) == 0 {
		return n.App, nil
	}
	parts := make([]string, len(n.Labels))
	for i, l := range n.Labels {
		if strings.ContainsAny(l.Value, "{},=\n\r") {
			return "", fmt.Errorf("the label %s has characters the name cannot carry", l.Name)
		}
		parts[i] = l.Name + "=" + l.Value
	}
	return n.App + "{" + strings.Join(parts, ",") + "}", nil
}
