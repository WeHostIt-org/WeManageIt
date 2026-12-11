package secanalytics

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Sigma import: a Sigma rule (https://sigmahq.io, the YAML format of the
// Sigma specification) is converted into a native rule over one of the
// sources. Only what the sources can answer is accepted; anything else is
// refused with the reason, never guessed. The original YAML is kept with
// the rule, so its author, licence and references stay with it.

const maxSigmaBytes = 64 << 10

// SigmaResult is a converted rule, not saved yet.
type SigmaResult struct {
	Rule     RuleInput `json:"rule"`
	Warnings []string  `json:"warnings"`
}

type sigmaDoc struct {
	Title          string         `yaml:"title"`
	ID             string         `yaml:"id"`
	Status         string         `yaml:"status"`
	Description    string         `yaml:"description"`
	References     []string       `yaml:"references"`
	Author         string         `yaml:"author"`
	License        string         `yaml:"license"`
	Tags           []string       `yaml:"tags"`
	Level          string         `yaml:"level"`
	Falsepositives any            `yaml:"falsepositives"`
	Logsource      sigmaLogsource `yaml:"logsource"`
	Detection      map[string]any `yaml:"detection"`
	Correlation    any            `yaml:"correlation"`
}

type sigmaLogsource struct {
	Category string `yaml:"category"`
	Product  string `yaml:"product"`
	Service  string `yaml:"service"`
}

// sigmaMapping is how one log source's Sigma fields map to a source's.
type sigmaMapping struct {
	source string
	fields map[string]string
	// extra is a condition the source adds (such as the proxy sources).
	extra string
	note  string
}

var sigmaFirewall = sigmaMapping{source: "events", fields: map[string]string{
	"src_ip": "srcIp", "dst_ip": "dstIp", "dst_port": "port", "action": "action", "protocol": "proto", "proto": "proto",
}}

var sigmaWeb = sigmaMapping{source: "events", extra: `source in ("traefik", "pangolin", "cloudflare")`, fields: map[string]string{
	"c-ip": "srcIp", "cs-method": "method", "c-uri": "path", "cs-uri-stem": "path", "cs-uri": "path", "sc-status": "status",
	"c-useragent": "userAgent", "cs-user-agent": "userAgent", "cs-host": "host", "cs-uri-host": "host",
}, note: "Web requests are the proxies' refused requests and Cloudflare's security events; query strings are never kept."}

var sigmaLinux = sigmaMapping{source: "logs", fields: map[string]string{"message": "body", "msg": "body", "Message": "body"},
	note: "Linux rules read Observe's logs (the journal and log files you collect); their keywords match the log line."}

var sigmaAudit = sigmaMapping{source: "audit", fields: map[string]string{
	"actor": "actor", "actorRole": "actorRole", "action": "action", "resource": "resource", "outcome": "outcome", "category": "category", "address": "address",
}}

func mappingFor(ls sigmaLogsource) (sigmaMapping, error) {
	cat, prod, svc := strings.ToLower(ls.Category), strings.ToLower(ls.Product), strings.ToLower(ls.Service)
	switch {
	case cat == "firewall":
		return sigmaFirewall, nil
	case cat == "webserver" || cat == "proxy":
		return sigmaWeb, nil
	case prod == "wemanageit" && (svc == "" || svc == "audit"):
		return sigmaAudit, nil
	case cat == "process_creation" || cat == "file_event" || cat == "network_connection" || cat == "registry_event" || cat == "image_load":
		return sigmaMapping{}, fmt.Errorf("The log source category %s needs process or file events, which WeManageIt does not collect", cat)
	case prod == "windows" || prod == "macos" || prod == "aws" || prod == "azure" || prod == "gcp" || prod == "m365" || prod == "okta":
		return sigmaMapping{}, fmt.Errorf("The product %s is not one WeManageIt reads", prod)
	case prod == "linux" || prod == "" && cat == "":
		return sigmaLinux, nil
	}
	return sigmaLinux, nil
}

var sigmaLevels = map[string]string{"informational": "informational", "low": "low", "medium": "medium", "high": "high", "critical": "critical"}

// ConvertSigma converts one Sigma rule.
func ConvertSigma(src string) (SigmaResult, error) {
	if len(src) > maxSigmaBytes {
		return SigmaResult{}, fmt.Errorf("A Sigma rule is at most %d KiB", maxSigmaBytes>>10)
	}
	var doc sigmaDoc
	dec := yaml.NewDecoder(strings.NewReader(src))
	if err := dec.Decode(&doc); err != nil {
		return SigmaResult{}, fmt.Errorf("The Sigma rule is not valid YAML: %v", err)
	}
	if doc.Correlation != nil {
		return SigmaResult{}, errors.New("Sigma correlation rules are not supported; write a threshold rule instead")
	}
	if strings.TrimSpace(doc.Title) == "" || len(doc.Detection) == 0 {
		return SigmaResult{}, errors.New("A Sigma rule needs a title and a detection")
	}
	mp, err := mappingFor(doc.Logsource)
	if err != nil {
		return SigmaResult{}, err
	}
	cv := &sigmaConverter{mapping: mp, idents: map[string]*Node{}}
	condRaw, ok := doc.Detection["condition"]
	if !ok {
		return SigmaResult{}, errors.New("The detection has no condition")
	}
	timeframe, _ := doc.Detection["timeframe"].(string)
	names := make([]string, 0, len(doc.Detection))
	for k := range doc.Detection {
		if k != "condition" && k != "timeframe" {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	for _, k := range names {
		n, err := cv.identifier(doc.Detection[k])
		if err != nil {
			return SigmaResult{}, fmt.Errorf("%s: %w", k, err)
		}
		cv.idents[k] = n
	}
	var conds []string
	switch c := condRaw.(type) {
	case string:
		conds = []string{c}
	case []any:
		for _, x := range c {
			s, ok := x.(string)
			if !ok {
				return SigmaResult{}, errors.New("The condition is text")
			}
			conds = append(conds, s)
		}
	default:
		return SigmaResult{}, errors.New("The condition is text")
	}
	def := Definition{Source: mp.source, Kind: "match", WindowMinutes: 15}
	var parts []*Node
	for _, c := range conds {
		expr, agg, _ := strings.Cut(c, "|")
		n, err := cv.condition(expr)
		if err != nil {
			return SigmaResult{}, fmt.Errorf("Condition %q: %w", c, err)
		}
		parts = append(parts, n)
		if strings.TrimSpace(agg) != "" {
			if len(conds) > 1 {
				return SigmaResult{}, errors.New("An aggregation is supported in a single condition only")
			}
			if err := cv.aggregation(strings.TrimSpace(agg), timeframe, &def); err != nil {
				return SigmaResult{}, err
			}
		}
	}
	root := parts[0]
	if len(parts) > 1 {
		root = &Node{Op: "or", Kids: parts}
	}
	if mp.extra != "" {
		extra, _ := Parse(mp.extra)
		root = &Node{Op: "and", Kids: []*Node{extra, root}}
	}
	def.Where = simplify(root).String()
	sev := sigmaLevels[strings.ToLower(doc.Level)]
	if sev == "" {
		sev = "medium"
		cv.warn("The rule has no level; it is imported as medium")
	}
	desc := strings.TrimSpace(doc.Description)
	if fp := falsePositives(doc.Falsepositives); fp != "" {
		desc = strings.TrimSpace(desc + "\n\nFalse positives: " + fp)
	}
	var tags []string
	for _, t := range doc.Tags {
		if tagPattern.MatchString(t) && len(tags) < 32 {
			tags = append(tags, t)
		}
	}
	var refs []string
	for _, r := range doc.References {
		if len(refs) < 20 && len(r) <= 500 {
			refs = append(refs, r)
		}
	}
	if mp.note != "" {
		cv.warn(mp.note)
	}
	in := RuleInput{Name: clip(strings.TrimSpace(doc.Title), 200), Description: clip(desc, 4000), Severity: sev, Status: "draft", Tags: tags, References: refs,
		Definition: def, Alert: true, Origin: "sigma", SigmaID: clip(doc.ID, 100), Author: clip(doc.Author, 200), License: clip(doc.License, 100), OriginText: src}
	if _, err := compile(def); err != nil {
		return SigmaResult{}, fmt.Errorf("The converted rule does not compile: %w", err)
	}
	if cv.warnings == nil {
		cv.warnings = []string{}
	}
	return SigmaResult{Rule: in, Warnings: cv.warnings}, nil
}

func falsePositives(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var s []string
		for _, i := range x {
			if t, ok := i.(string); ok {
				s = append(s, t)
			}
		}
		return strings.Join(s, "; ")
	}
	return ""
}

type sigmaConverter struct {
	mapping  sigmaMapping
	idents   map[string]*Node
	warnings []string
	nodes    int
}

func (c *sigmaConverter) warn(s string) {
	for _, w := range c.warnings {
		if w == s {
			return
		}
	}
	c.warnings = append(c.warnings, s)
}

func (c *sigmaConverter) count() error {
	if c.nodes++; c.nodes > 500 {
		return errors.New("The detection is too large")
	}
	return nil
}

// identifier converts one search identifier: a map (all fields), a list
// of maps (any of them), or keywords (a list or a single value).
func (c *sigmaConverter) identifier(v any) (*Node, error) {
	if err := c.count(); err != nil {
		return nil, err
	}
	switch x := v.(type) {
	case map[string]any:
		return c.fieldMap(x)
	case []any:
		if len(x) == 0 {
			return nil, errors.New("An empty list")
		}
		var kids []*Node
		for _, item := range x {
			switch it := item.(type) {
			case map[string]any:
				n, err := c.fieldMap(it)
				if err != nil {
					return nil, err
				}
				kids = append(kids, n)
			default:
				kids = append(kids, &Node{Op: "kw", Values: []string{scalar(it)}})
			}
		}
		if len(kids) == 1 {
			return kids[0], nil
		}
		return &Node{Op: "or", Kids: kids}, nil
	case nil:
		return nil, errors.New("An empty search identifier")
	default:
		return &Node{Op: "kw", Values: []string{scalar(x)}}, nil
	}
}

func scalar(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

var supportedModifiers = map[string]bool{"contains": true, "startswith": true, "endswith": true, "all": true, "re": true, "cidr": true, "gt": true, "gte": true, "lt": true, "lte": true, "exists": true}

func (c *sigmaConverter) fieldMap(m map[string]any) (*Node, error) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var kids []*Node
	for _, k := range keys {
		n, err := c.field(k, m[k])
		if err != nil {
			return nil, err
		}
		kids = append(kids, n)
	}
	if len(kids) == 1 {
		return kids[0], nil
	}
	return &Node{Op: "and", Kids: kids}, nil
}

func (c *sigmaConverter) field(key string, v any) (*Node, error) {
	if err := c.count(); err != nil {
		return nil, err
	}
	parts := strings.Split(key, "|")
	name := parts[0]
	mods := map[string]bool{}
	for _, m := range parts[1:] {
		m = strings.ToLower(m)
		if !supportedModifiers[m] {
			return nil, fmt.Errorf("The modifier %s is not supported", m)
		}
		mods[m] = true
	}
	field, ok := c.mapping.fields[name]
	if !ok {
		if _, direct := fieldOf(c.mapping.source, name); direct {
			field = name
		} else {
			return nil, fmt.Errorf("The field %s has no equivalent in %s records (%s)", name, c.mapping.source, fieldNames(c.mapping.source))
		}
	}
	var values []string
	switch x := v.(type) {
	case []any:
		for _, i := range x {
			values = append(values, scalar(i))
		}
	default:
		values = []string{scalar(x)}
	}
	if len(values) == 0 || len(values) > maxListItems {
		return nil, fmt.Errorf("%s has %d values", name, len(values))
	}
	if mods["exists"] {
		want := strings.EqualFold(values[0], "true")
		n := &Node{Op: "!=", Field: field, Values: []string{""}}
		if !want {
			n.Op = "="
		}
		return n, nil
	}
	f, _ := fieldOf(c.mapping.source, field)
	var kids []*Node
	for _, val := range values {
		n, err := c.value(field, f, val, mods)
		if err != nil {
			return nil, err
		}
		kids = append(kids, n)
	}
	if len(kids) == 1 {
		return kids[0], nil
	}
	if mods["all"] {
		return &Node{Op: "and", Kids: kids}, nil
	}
	// Plain equality on many values reads better as in (...).
	same := true
	for _, k := range kids {
		same = same && k.Op == "="
	}
	if same {
		n := &Node{Op: "in", Field: field}
		for _, k := range kids {
			n.Values = append(n.Values, k.Values[0])
		}
		return n, nil
	}
	return &Node{Op: "or", Kids: kids}, nil
}

var sigmaWildcard = regexp.MustCompile(`(^|[^\\])[*?]`)

func (c *sigmaConverter) value(field string, f Field, val string, mods map[string]bool) (*Node, error) {
	switch {
	case mods["re"]:
		if len(val) > maxRegexBytes {
			return nil, fmt.Errorf("A regular expression is at most %d bytes", maxRegexBytes)
		}
		if _, err := regexp.Compile(val); err != nil {
			return nil, fmt.Errorf("The regular expression of %s does not compile in RE2: %v", field, err)
		}
		return &Node{Op: "matches", Field: field, Values: []string{val}}, nil
	case mods["cidr"]:
		if _, err := parseNet(val); err != nil {
			return nil, fmt.Errorf("%q is not a range", val)
		}
		if f.kind != tIP {
			return nil, fmt.Errorf("%s is not an address", field)
		}
		return &Node{Op: "in", Field: field, Values: []string{val}}, nil
	case mods["gt"], mods["gte"], mods["lt"], mods["lte"]:
		if _, err := strconv.ParseFloat(val, 64); err != nil || f.kind != tNum {
			return nil, fmt.Errorf("%s compares numbers", field)
		}
		op := map[string]string{"gt": ">", "gte": ">=", "lt": "<", "lte": "<="}
		for k, o := range op {
			if mods[k] {
				return &Node{Op: o, Field: field, Values: []string{val}}, nil
			}
		}
	}
	wild := sigmaWildcard.MatchString(val)
	switch {
	case mods["contains"] && !wild:
		return &Node{Op: "contains", Field: field, Values: []string{unescape(val)}}, nil
	case mods["startswith"] && !wild:
		return &Node{Op: "startswith", Field: field, Values: []string{unescape(val)}}, nil
	case mods["endswith"] && !wild:
		return &Node{Op: "endswith", Field: field, Values: []string{unescape(val)}}, nil
	case mods["contains"]:
		val = "*" + val + "*"
	case mods["startswith"]:
		val = val + "*"
	case mods["endswith"]:
		val = "*" + val
	}
	if wild || mods["contains"] || mods["startswith"] || mods["endswith"] {
		return &Node{Op: "like", Field: field, Values: []string{val}}, nil
	}
	if f.kind == tNum {
		if _, err := strconv.ParseFloat(val, 64); err != nil {
			return nil, fmt.Errorf("%s is a number; %q is not", field, val)
		}
	}
	if f.kind == tIP {
		if _, err := parseNet(val); err != nil {
			return &Node{Op: "like", Field: field, Values: []string{val}}, nil
		}
	}
	return &Node{Op: "=", Field: field, Values: []string{unescape(val)}}, nil
}

func unescape(s string) string {
	return strings.NewReplacer(`\*`, `*`, `\?`, `?`, `\\`, `\`).Replace(s)
}

// condition parses Sigma's condition expression: identifiers, and, or,
// not, parentheses, "1 of x*", "all of x*", "1 of them", "all of them".
func (c *sigmaConverter) condition(expr string) (*Node, error) {
	toks := sigmaTokens(expr)
	if len(toks) == 0 {
		return nil, errors.New("An empty condition")
	}
	if len(toks) > maxTokens {
		return nil, errors.New("The condition is too long")
	}
	p := &sigmaParser{c: c, toks: toks}
	n, err := p.or(0)
	if err != nil {
		return nil, err
	}
	if p.i < len(p.toks) {
		return nil, fmt.Errorf("Unexpected %q", p.toks[p.i])
	}
	return n, nil
}

func sigmaTokens(s string) []string {
	var out []string
	cur := strings.Builder{}
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		switch r {
		case '(', ')':
			flush()
			out = append(out, string(r))
		case ' ', '\t', '\n', '\r':
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

type sigmaParser struct {
	c    *sigmaConverter
	toks []string
	i    int
}

func (p *sigmaParser) is(w string) bool {
	return p.i < len(p.toks) && strings.EqualFold(p.toks[p.i], w)
}

func (p *sigmaParser) or(d int) (*Node, error) {
	if d > maxDepth {
		return nil, errors.New("The condition is nested too deeply")
	}
	n, err := p.and(d + 1)
	if err != nil {
		return nil, err
	}
	kids := []*Node{n}
	for p.is("or") {
		p.i++
		m, err := p.and(d + 1)
		if err != nil {
			return nil, err
		}
		kids = append(kids, m)
	}
	if len(kids) == 1 {
		return n, nil
	}
	return &Node{Op: "or", Kids: kids}, nil
}

func (p *sigmaParser) and(d int) (*Node, error) {
	n, err := p.unary(d + 1)
	if err != nil {
		return nil, err
	}
	kids := []*Node{n}
	for p.is("and") {
		p.i++
		m, err := p.unary(d + 1)
		if err != nil {
			return nil, err
		}
		kids = append(kids, m)
	}
	if len(kids) == 1 {
		return n, nil
	}
	return &Node{Op: "and", Kids: kids}, nil
}

func (p *sigmaParser) unary(d int) (*Node, error) {
	if d > maxDepth {
		return nil, errors.New("The condition is nested too deeply")
	}
	if p.i >= len(p.toks) {
		return nil, errors.New("The condition ends too early")
	}
	t := p.toks[p.i]
	switch {
	case strings.EqualFold(t, "not"):
		p.i++
		n, err := p.unary(d + 1)
		if err != nil {
			return nil, err
		}
		return &Node{Op: "not", Kids: []*Node{n}}, nil
	case t == "(":
		p.i++
		n, err := p.or(d + 1)
		if err != nil {
			return nil, err
		}
		if !p.is(")") {
			return nil, errors.New("Missing )")
		}
		p.i++
		return n, nil
	case (t == "1" || strings.EqualFold(t, "all") || strings.EqualFold(t, "any")) && p.i+2 < len(p.toks) && strings.EqualFold(p.toks[p.i+1], "of"):
		pattern := p.toks[p.i+2]
		p.i += 3
		var names []string
		for k := range p.c.idents {
			if strings.EqualFold(pattern, "them") || globMatch(pattern, k) {
				if strings.EqualFold(pattern, "them") && strings.HasPrefix(k, "_") {
					continue
				}
				names = append(names, k)
			}
		}
		if len(names) == 0 {
			return nil, fmt.Errorf("No search identifier matches %s", pattern)
		}
		sort.Strings(names)
		var kids []*Node
		for _, k := range names {
			kids = append(kids, p.c.idents[k])
		}
		if len(kids) == 1 {
			return kids[0], nil
		}
		op := "or"
		if strings.EqualFold(t, "all") {
			op = "and"
		}
		return &Node{Op: op, Kids: kids}, nil
	}
	n, ok := p.c.idents[t]
	if !ok {
		return nil, fmt.Errorf("Unknown search identifier %s", t)
	}
	p.i++
	return n, nil
}

func globMatch(pattern, s string) bool {
	re, err := regexp.Compile(globRegexp(pattern))
	return err == nil && re.MatchString(s)
}

var aggregation = regexp.MustCompile(`(?i)^count\(\s*([A-Za-z0-9_.-]*)\s*\)(?:\s+by\s+([A-Za-z0-9_.-]+))?\s*(>=|>|==|=)\s*(\d+)$`)

// aggregation converts Sigma's count() aggregation into a threshold rule.
func (c *sigmaConverter) aggregation(agg, timeframe string, def *Definition) error {
	m := aggregation.FindStringSubmatch(agg)
	if m == nil {
		return fmt.Errorf("Only count() [by field] > n aggregations are supported, not %q", agg)
	}
	mapField := func(name string) (string, error) {
		if f, ok := c.mapping.fields[name]; ok {
			return f, nil
		}
		if _, ok := fieldOf(c.mapping.source, name); ok {
			return name, nil
		}
		return "", fmt.Errorf("The field %s has no equivalent in %s records", name, c.mapping.source)
	}
	n, _ := strconv.Atoi(m[4])
	if m[3] == ">" {
		n++
	}
	if n < 1 {
		n = 1
	}
	t := Threshold{Min: n}
	if m[1] != "" {
		f, err := mapField(m[1])
		if err != nil {
			return err
		}
		t.Distinct = f
	}
	if m[2] != "" {
		f, err := mapField(m[2])
		if err != nil {
			return err
		}
		def.GroupBy = []string{f}
	}
	def.Kind, def.Thresholds = "threshold", []Threshold{t}
	if timeframe != "" {
		mins, err := sigmaMinutes(timeframe)
		if err != nil {
			return err
		}
		def.WindowMinutes = mins
	} else {
		c.warn("The rule has no timeframe; a 15-minute window is used")
	}
	return nil
}

func sigmaMinutes(tf string) (int, error) {
	tf = strings.TrimSpace(tf)
	if len(tf) < 2 {
		return 0, fmt.Errorf("Unknown timeframe %q", tf)
	}
	n, err := strconv.Atoi(tf[:len(tf)-1])
	if err != nil || n < 1 {
		return 0, fmt.Errorf("Unknown timeframe %q", tf)
	}
	mins := 0
	switch tf[len(tf)-1] {
	case 's':
		mins = (n + 59) / 60
	case 'm':
		mins = n
	case 'h':
		mins = n * 60
	case 'd':
		mins = n * 1440
	default:
		return 0, fmt.Errorf("Unknown timeframe %q", tf)
	}
	if mins > 1440 {
		return 0, errors.New("The timeframe is at most a day")
	}
	return mins, nil
}

// simplify flattens nested and/or of the same kind.
func simplify(n *Node) *Node {
	if n == nil || (n.Op != "and" && n.Op != "or" && n.Op != "not") {
		return n
	}
	if n.Op == "not" {
		return &Node{Op: "not", Kids: []*Node{simplify(n.Kids[0])}}
	}
	var kids []*Node
	for _, k := range n.Kids {
		k = simplify(k)
		if k.Op == n.Op {
			kids = append(kids, k.Kids...)
		} else {
			kids = append(kids, k)
		}
	}
	return &Node{Op: n.Op, Kids: kids}
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
