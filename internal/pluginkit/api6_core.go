package pluginkit

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// API 6 interfaces agreed with the Core builds that consume them: the
// credential share for Observability data sources (§7.5), compliance fact
// collectors and check bundles, OAuth token addresses chosen by a
// connection field, and auth entries with when.

// TokenURL is an OAuth 2 token address: a fixed https address, a {field}
// naming a url field, or {field, map}, the address for each value of a
// connection select (such as OVHcloud's region).
type TokenURL struct {
	URL   string            `json:"-"`
	Field string            `json:"field,omitempty"`
	Map   map[string]string `json:"map,omitempty"`
}

// UnmarshalJSON takes a string or {field, map}.
func (t *TokenURL) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*t = TokenURL{URL: s}
		return nil
	}
	var o struct {
		Field string            `json:"field"`
		Map   map[string]string `json:"map"`
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if err := d.Decode(&o); err != nil {
		return errors.New("tokenUrl is an address or {field, map}")
	}
	*t = TokenURL{Field: o.Field, Map: o.Map}
	return nil
}

// MarshalJSON writes an address as a string.
func (t TokenURL) MarshalJSON() ([]byte, error) {
	if t.Field == "" && t.Map == nil {
		return json.Marshal(t.URL)
	}
	return json.Marshal(map[string]any{"field": t.Field, "map": t.Map})
}

// IsZero lets omitempty leave an unset address out.
func (t TokenURL) IsZero() bool { return t.URL == "" && t.Field == "" && t.Map == nil }

// Resolve is the address for the connection's values; "" when its field
// has no mapped value.
func (t TokenURL) Resolve(values map[string]string) string {
	switch {
	case t.Map != nil:
		return t.Map[strings.TrimSpace(values[t.Field])]
	case strings.HasPrefix(t.URL, "{"):
		return values[strings.Trim(t.URL, "{}")]
	}
	return t.URL
}

// WhenHolds says whether connection values match a when: every named
// field has one of the listed values (a multiple select: any of them).
func WhenHolds(when map[string]Match, values map[string]string) bool {
	for id, allowed := range when {
		if !slices.ContainsFunc(SelectValues(values[id]), func(v string) bool { return slices.Contains(allowed, v) }) {
			return false
		}
	}
	return true
}

func (m *Manifest) tokenURLProblems(w string, t TokenURL, conn map[string]Field, egress map[string]bool, bad func(string, ...any)) {
	onEgress := func(u string) bool {
		host := URLHost(u)
		return host != "" && strings.HasPrefix(u, "https://") && egress[host]
	}
	switch {
	case t.Map != nil:
		f, ok := conn[t.Field]
		if !ok || f.Type != "select" || f.Multiple {
			bad("%s: tokenUrl's field must name a single select of the connection", w)
			return
		}
		for _, o := range f.Options {
			if _, ok := t.Map[o.Value]; !ok {
				bad("%s: tokenUrl maps no address for option %q of %s", w, o.Value, t.Field)
			}
		}
		keys := make([]string, 0, len(t.Map))
		for k := range t.Map {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !onEgress(t.Map[k]) {
				bad("%s: tokenUrl for %q must be an https address on an egress host", w, k)
			}
		}
	case strings.HasPrefix(t.URL, "{"):
		f, ok := conn[strings.Trim(t.URL, "{}")]
		if !ok || f.Type != "url" {
			bad("%s: tokenUrl is an https address or names a url field", w)
		}
	case !onEgress(t.URL):
		bad("%s: tokenUrl is an https address on an egress host", w)
	}
}

func (m *Manifest) authWhenProblems(w string, when map[string]Match, conn map[string]Field, bad func(string, ...any)) {
	if len(when) > 5 {
		bad("%s: when names up to 5 fields", w)
	}
	for id, values := range when {
		f, ok := conn[id]
		switch {
		case !ok || f.Type == "secret" || f.Type == "list":
			bad("%s: when names a connection field that is not a secret or list, not %q", w, id)
		case len(values) == 0 || len(values) > 20:
			bad("%s: when gives 1-20 values for %q", w, id)
		}
	}
}

// Share offers fields of a plugin's connections to one kind of Core
// consumer, for now Observability data sources of Kind (§7.5): Fields maps
// the data source's field (url, token, pin, via, …) to the connection
// field. Core opens a shared secret only through plugins.SharedSecret.
type Share struct {
	Kind   string            `json:"kind"`
	Fields map[string]string `json:"fields"`
}

func (m *Manifest) shareProblems(conn map[string]Field, bad func(string, ...any)) {
	s := m.Connection.Share
	if s == nil {
		return
	}
	if !tabPattern.MatchString(s.Kind) {
		bad("connection share: kind names a data source kind, such as zabbix")
	}
	if len(s.Fields) == 0 || len(s.Fields) > 10 {
		bad("connection share: share 1-10 fields")
	}
	keys := make([]string, 0, len(s.Fields))
	for k := range s.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, target := range keys {
		source := s.Fields[target]
		f, ok := conn[source]
		w := "connection share field " + strconv.Quote(target)
		switch {
		case !namePattern.MatchString(target):
			bad("%s: not a data source field name", w)
		case !ok || f.Type == "list":
			bad("%s: %q must name a connection field (not a list)", w, source)
		case target == "url" && f.Type != "url":
			bad("%s: url shares a url field", w)
		case target == "pin" && f.Type != "fingerprint":
			bad("%s: pin shares a fingerprint field", w)
		case target == "via" && f.Type != "agent":
			bad("%s: via shares an agent field", w)
		}
	}
}

// ComplianceFact is a fact family a plugin collects for Compliance: Core
// calls Handler (a read handler) with {assetKey} and the connection, and
// checks the value against Schema (JSON Schema) before redacting and
// keeping it.
type ComplianceFact struct {
	Family    string          `json:"family"`
	AssetKind string          `json:"assetKind"`
	Handler   string          `json:"handler"`
	Schema    json.RawMessage `json:"schema"`
	MaxBytes  int             `json:"maxBytes,omitempty"`
}

// Limit is the largest value the fact may have: MaxBytes, or 64 KiB.
func (f ComplianceFact) Limit() int {
	if f.MaxBytes > 0 {
		return f.MaxBytes
	}
	return 64 << 10
}

// ComplianceCheck is a check over a plugin's own facts: a CEL expression
// the compliance module type-checks at install and evaluates. Controls are
// "<framework> <control> [direct|partial]".
type ComplianceCheck struct {
	ID        string    `json:"id"`
	AssetKind string    `json:"assetKind"`
	Severity  string    `json:"severity"`
	Title     string    `json:"title"`
	Rationale string    `json:"rationale,omitempty"`
	Facts     []string  `json:"facts"`
	Applies   string    `json:"applies,omitempty"`
	Expr      string    `json:"expr"`
	Evidence  string    `json:"evidence,omitempty"`
	Fix       *CheckFix `json:"fix,omitempty"`
	Controls  []string  `json:"controls,omitempty"`
}

// CheckFix is a check's suggested fix.
type CheckFix struct {
	Text string `json:"text"`
}

// ComplianceBenchmark is a named set of a plugin's checks.
type ComplianceBenchmark struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	AssetKind string   `json:"assetKind"`
	Checks    []string `json:"checks"`
}

// ComplianceAssetKinds are the asset kinds plugin facts and checks are
// about, besides the plugin's own asset types (plugin:<id>:<type>).
var ComplianceAssetKinds = []string{"domain", "server", "endpoint"}

var controlPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,63} [A-Za-z0-9][A-Za-z0-9.()-]{0,31}( (direct|partial))?$`)

// ComplianceFactFamily finds a declared fact family.
func (m *Manifest) ComplianceFactFamily(family string) (ComplianceFact, bool) {
	if m.Contributes != nil {
		for _, f := range m.Contributes.ComplianceFacts {
			if f.Family == family {
				return f, true
			}
		}
	}
	return ComplianceFact{}, false
}

func (m *Manifest) complianceProblems(c *Contributes, handler func(where, name, mode string), bad func(string, ...any)) {
	prefix := m.ID + "."
	kind := func(w, k string) {
		if contains(ComplianceAssetKinds, k) {
			return
		}
		if t, ok := strings.CutPrefix(k, "plugin:"+m.ID+":"); ok && tabPattern.MatchString(t) {
			if c.Assets != nil {
				if _, ok := c.Assets.AssetType(t); !ok {
					bad("%s: assetKind %q names no declared asset type", w, k)
				}
			}
			return
		}
		bad("%s: assetKind is domain, server, endpoint or plugin:%s:<type>", w, m.ID)
	}
	if len(c.ComplianceFacts) > 20 || len(c.ComplianceChecks) > 200 || len(c.ComplianceBenchmarks) > 20 {
		bad("contributes: up to 20 complianceFacts, 200 complianceChecks and 20 complianceBenchmarks")
	}
	families := map[string]string{}
	for _, f := range c.ComplianceFacts {
		w := "compliance facts " + strconv.Quote(f.Family)
		name, ok := strings.CutPrefix(f.Family, prefix)
		if !ok || !namePattern.MatchString(name) || families[f.Family] != "" {
			bad("%s: families are unique, named %s<name>", w, prefix)
		}
		families[f.Family] = f.AssetKind
		kind(w, f.AssetKind)
		handler(w, f.Handler, "read")
		if f.MaxBytes < 0 || f.MaxBytes > 1<<20 {
			bad("%s: maxBytes is up to 1 MiB", w)
		}
		if err := CheckSchema(f.Schema); err != nil {
			bad("%s: schema: %v", w, err)
		}
	}
	checks := map[string]string{}
	for _, k := range c.ComplianceChecks {
		w := "compliance check " + strconv.Quote(k.ID)
		name, ok := strings.CutPrefix(k.ID, prefix)
		if !ok || !checkIDPattern.MatchString(name) || checks[k.ID] != "" {
			bad("%s: ids are unique, named %s<check>", w, prefix)
		}
		checks[k.ID] = k.AssetKind
		kind(w, k.AssetKind)
		if !contains([]string{"critical", "high", "medium", "low", "info"}, k.Severity) {
			bad("%s: severity is critical, high, medium, low or info", w)
		}
		if strings.TrimSpace(k.Title) == "" || len(k.Title) > 160 || len(k.Rationale) > 2000 {
			bad("%s: a title of up to 160 characters, a rationale of up to 2000", w)
		}
		if strings.TrimSpace(k.Expr) == "" || len(k.Expr) > 2000 || len(k.Applies) > 1000 || len(k.Evidence) > 1000 {
			bad("%s: expr is required, up to 2000 characters; applies and evidence up to 1000", w)
		}
		if len(k.Facts) == 0 {
			bad("%s: name the fact families it reads", w)
		}
		for _, f := range k.Facts {
			family := f
			for family != "" && families[family] == "" {
				i := strings.LastIndex(family, ".")
				if i < 0 {
					family = ""
					break
				}
				family = family[:i]
			}
			switch {
			case family == "":
				bad("%s: fact %q is not one of the plugin's own fact families", w, f)
			case families[family] != k.AssetKind:
				bad("%s: fact family %q is about %s assets, not %s", w, family, families[family], k.AssetKind)
			}
		}
		if k.Fix != nil && len(k.Fix.Text) > 2000 {
			bad("%s: fix text is up to 2000 characters", w)
		}
		for _, ctl := range k.Controls {
			if !controlPattern.MatchString(ctl) {
				bad("%s: control %q is \"<framework> <control> [direct|partial]\"", w, ctl)
			}
		}
	}
	for _, b := range c.ComplianceBenchmarks {
		w := "compliance benchmark " + strconv.Quote(b.ID)
		name, ok := strings.CutPrefix(b.ID, prefix)
		if !ok || !checkIDPattern.MatchString(name) || strings.TrimSpace(b.Name) == "" {
			bad("%s: ids are named %s<benchmark>, with a name", w, prefix)
		}
		kind(w, b.AssetKind)
		if len(b.Checks) == 0 {
			bad("%s: list its checks", w)
		}
		for _, k := range b.Checks {
			a, ok := checks[k]
			if !ok {
				bad("%s: check %q is not declared", w, k)
			} else if a != b.AssetKind {
				bad("%s: check %q is about %s assets", w, k, a)
			}
		}
	}
}

// grantsCore are review keys for the share and compliance.
func (m *Manifest) grantsCore() []string {
	out := []string{}
	if s := m.Connection.Share; s != nil {
		for target, source := range s.Fields {
			out = append(out, "share:"+s.Kind+":"+target+"="+source)
		}
	}
	if c := m.Contributes; c != nil {
		for _, f := range c.ComplianceFacts {
			out = append(out, "compliance:"+f.Family)
		}
		if len(c.ComplianceChecks) > 0 {
			out = append(out, "compliance:checks")
		}
	}
	return out
}

// CheckSchema checks that a fact's JSON Schema uses only what Core
// validates: type, properties, required, additionalProperties, items,
// enum, minimum, maximum, maxLength, maxItems, pattern, description.
func CheckSchema(raw json.RawMessage) error {
	if len(raw) == 0 {
		return errors.New("a JSON Schema of the value is required")
	}
	var s map[string]any
	if err := json.Unmarshal(raw, &s); err != nil {
		return errors.New("not a JSON object")
	}
	return checkSchemaNode(s, 0)
}

var schemaKeys = map[string]bool{"type": true, "properties": true, "required": true, "additionalProperties": true, "items": true, "enum": true,
	"minimum": true, "maximum": true, "maxLength": true, "maxItems": true, "pattern": true, "description": true, "title": true, "$schema": true}

var schemaTypes = map[string]bool{"object": true, "array": true, "string": true, "number": true, "integer": true, "boolean": true, "null": true}

func checkSchemaNode(s map[string]any, depth int) error {
	if depth > 10 {
		return errors.New("nested more than 10 deep")
	}
	for k := range s {
		if !schemaKeys[k] {
			return fmt.Errorf("%q is not supported", k)
		}
	}
	switch t := s["type"].(type) {
	case string:
		if !schemaTypes[t] {
			return fmt.Errorf("type %q is not a JSON type", t)
		}
	case []any:
		for _, x := range t {
			if n, _ := x.(string); !schemaTypes[n] {
				return errors.New("type lists JSON types")
			}
		}
	case nil:
	default:
		return errors.New("type is a JSON type or a list of them")
	}
	if p, ok := s["pattern"].(string); ok {
		if _, err := regexp.Compile(p); err != nil {
			return fmt.Errorf("pattern: %v", err)
		}
	}
	if props, ok := s["properties"].(map[string]any); ok {
		for name, sub := range props {
			o, ok := sub.(map[string]any)
			if !ok {
				return fmt.Errorf("property %q is not a schema", name)
			}
			if err := checkSchemaNode(o, depth+1); err != nil {
				return fmt.Errorf("%s: %v", name, err)
			}
		}
	}
	if items, ok := s["items"].(map[string]any); ok {
		if err := checkSchemaNode(items, depth+1); err != nil {
			return fmt.Errorf("items: %v", err)
		}
	}
	if ap, ok := s["additionalProperties"].(map[string]any); ok {
		if err := checkSchemaNode(ap, depth+1); err != nil {
			return fmt.Errorf("additionalProperties: %v", err)
		}
	}
	return nil
}

// ValidateValue checks a value against a schema CheckSchema accepted.
func ValidateValue(raw json.RawMessage, v any) error {
	var s map[string]any
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	return validateNode(s, v, "value")
}

func jsonType(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64:
		if x == float64(int64(x)) {
			return "integer"
		}
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return "unknown"
}

func validateNode(s map[string]any, v any, at string) error {
	got := jsonType(v)
	if t, ok := s["type"]; ok {
		var types []string
		switch x := t.(type) {
		case string:
			types = []string{x}
		case []any:
			for _, e := range x {
				n, _ := e.(string)
				types = append(types, n)
			}
		}
		if !slices.Contains(types, got) && !(got == "integer" && slices.Contains(types, "number")) {
			return fmt.Errorf("%s is %s, not %s", at, got, strings.Join(types, " or "))
		}
	}
	if enum, ok := s["enum"].([]any); ok {
		a, _ := json.Marshal(v)
		found := false
		for _, e := range enum {
			b, _ := json.Marshal(e)
			found = found || string(a) == string(b)
		}
		if !found {
			return fmt.Errorf("%s is not one of its allowed values", at)
		}
	}
	switch x := v.(type) {
	case float64:
		if min, ok := s["minimum"].(float64); ok && x < min {
			return fmt.Errorf("%s is below %v", at, min)
		}
		if max, ok := s["maximum"].(float64); ok && x > max {
			return fmt.Errorf("%s is above %v", at, max)
		}
	case string:
		if n, ok := s["maxLength"].(float64); ok && float64(len([]rune(x))) > n {
			return fmt.Errorf("%s is longer than %v", at, n)
		}
		if p, ok := s["pattern"].(string); ok {
			if re, err := regexp.Compile(p); err == nil && !re.MatchString(x) {
				return fmt.Errorf("%s does not match %s", at, p)
			}
		}
	case []any:
		if n, ok := s["maxItems"].(float64); ok && float64(len(x)) > n {
			return fmt.Errorf("%s has more than %v items", at, n)
		}
		if items, ok := s["items"].(map[string]any); ok {
			for i, e := range x {
				if err := validateNode(items, e, fmt.Sprintf("%s[%d]", at, i)); err != nil {
					return err
				}
			}
		}
	case map[string]any:
		props, _ := s["properties"].(map[string]any)
		if req, ok := s["required"].([]any); ok {
			for _, r := range req {
				if n, _ := r.(string); n != "" {
					if _, ok := x[n]; !ok {
						return fmt.Errorf("%s.%s is required", at, n)
					}
				}
			}
		}
		for k, e := range x {
			if sub, ok := props[k].(map[string]any); ok {
				if err := validateNode(sub, e, at+"."+k); err != nil {
					return err
				}
				continue
			}
			switch ap := s["additionalProperties"].(type) {
			case bool:
				if !ap {
					return fmt.Errorf("%s.%s is not allowed", at, k)
				}
			case map[string]any:
				if err := validateNode(ap, e, at+"."+k); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// AssetRelation is a relation verb an asset collection reports, mapped to
// a Core edge type (or same-as); Reverse swaps its ends.
type AssetRelation struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Label   string `json:"label,omitempty"`
	Reverse bool   `json:"reverse,omitempty"`
}
