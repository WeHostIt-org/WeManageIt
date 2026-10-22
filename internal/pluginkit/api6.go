package pluginkit

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Plugin API 6 brings plugins inside Core's security boundary: connections
// owned by workspaces and split into scopes, handlers that wait for a
// second person's approval, credentials Core holds and adds on egress,
// pinned WebSockets, list and bounded fields in egress, a Core-to-plugin
// call path (provisioners, import providers, data source credentials), and
// contributions to the inventory, search, compliance and incidents. See
// docs/design/plugin-api-6.md.

// Scopes split a connection into parts that can each belong to a
// workspace: Source, a read handler, lists them as [{id, name}].
type Scopes struct {
	Label  string `json:"label"`
	Source string `json:"source"`
}

// Auth is a credential Core holds for a host and adds to requests to it,
// so handlers never see the fields it names. Host is an egress target
// ({field} or a host); the rest depends on Type.
type Auth struct {
	Host string `json:"host"`
	// Type is bearer, header, basic, query, oauth2-client-credentials or
	// session.
	Type string `json:"type"`
	// Token (bearer); Name and Value (header and query; Value is a
	// template such as "Token {token}"); Username and Password (basic).
	Token    string `json:"token,omitempty"`
	Name     string `json:"name,omitempty"`
	Value    string `json:"value,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	// TokenURL, ClientID, ClientSecret, Scopes and Style
	// (oauth2-client-credentials: body or basic).
	TokenURL     string   `json:"tokenUrl,omitempty"`
	ClientID     string   `json:"clientId,omitempty"`
	ClientSecret string   `json:"clientSecret,omitempty"`
	Scopes       []string `json:"scopes,omitempty"`
	Style        string   `json:"style,omitempty"`
	// Login is the read handler that signs in (session), and TTL how long
	// its session lasts at most, as a Go duration.
	Login string `json:"login,omitempty"`
	TTL   string `json:"ttl,omitempty"`
}

// AuthTypes are the credentials Core can hold.
var AuthTypes = []string{"bearer", "header", "basic", "query", "oauth2-client-credentials", "session"}

// Approval makes a handler wait for someone else's approval: Approvers is
// admins, workspace-admins or group:<name>; When, a read handler, decides
// whether a call needs it; Expires bounds the wait (default 24h).
type Approval struct {
	Approvers string `json:"approvers,omitempty"`
	When      string `json:"when,omitempty"`
	Expires   string `json:"expires,omitempty"`
}

// UnmarshalJSON takes "required" for {approvers: admins}, or the object.
func (a *Approval) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		if s != "required" {
			return errors.New(`approval is "required" or {approvers, when, expires}`)
		}
		*a = Approval{Approvers: "admins"}
		return nil
	}
	type plain Approval
	var p plain
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return fmt.Errorf("approval: %w", err)
	}
	*a = Approval(p)
	if a.Approvers == "" {
		a.Approvers = "admins"
	}
	return nil
}

// Timeout is how long an approval waits.
func (a *Approval) Timeout() time.Duration {
	if d, err := time.ParseDuration(a.Expires); err == nil && d > 0 {
		return d
	}
	return 24 * time.Hour
}

// AssetsContribution is the service map's contributes.assets: asset types,
// the read handler collecting them, its interval and the edge types it may
// report.
type AssetsContribution struct {
	Types    []AssetType `json:"types"`
	Source   string      `json:"source"`
	Interval string      `json:"interval,omitempty"`
	Edges    []string    `json:"edges,omitempty"`
}

// AssetType is one kind of asset a plugin reports.
type AssetType struct {
	ID            string            `json:"id"`
	Label         string            `json:"label"`
	Category      string            `json:"category,omitempty"`
	Icon          string            `json:"icon,omitempty"`
	Hardware      bool              `json:"hardware,omitempty"`
	Facts         []AssetFact       `json:"facts,omitempty"`
	Identifiers   []string          `json:"identifiers,omitempty"`
	HardwareFacts map[string]string `json:"hardwareFacts,omitempty"`
	Health        *AssetHealth      `json:"health,omitempty"`
	Detail        string            `json:"detail,omitempty"`
	Bind          string            `json:"bind,omitempty"`
}

// AssetFact is a declared fact of an asset type; Track records changes.
type AssetFact struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Format string `json:"format,omitempty"`
	Track  bool   `json:"track,omitempty"`
}

// AssetHealth maps a fact's values to ok, maintenance, degraded, down or
// unknown.
type AssetHealth struct {
	Key     string            `json:"key"`
	Map     map[string]string `json:"map,omitempty"`
	Default string            `json:"default,omitempty"`
}

// Interval is the collection interval: 5m to 24h, 15m by default.
func (a *AssetsContribution) Every() time.Duration {
	if a.Interval == "" {
		return 15 * time.Minute
	}
	d, err := time.ParseDuration(a.Interval)
	if err != nil || d < 5*time.Minute || d > 24*time.Hour {
		return 0
	}
	return d
}

// AssetType finds a declared asset type.
func (a *AssetsContribution) AssetType(id string) (AssetType, bool) {
	for _, t := range a.Types {
		if t.ID == id {
			return t, true
		}
	}
	return AssetType{}, false
}

// SearchType is a type of document a plugin adds to Search.
type SearchType struct {
	Type   string        `json:"type"`
	Label  string        `json:"label"`
	Icon   string        `json:"icon,omitempty"`
	Fields []SearchField `json:"fields,omitempty"`
	// Access is who may find its documents: {admin: true} (the default),
	// {kind: server, from: <document field>} or {kind: connection}.
	Access *SearchAccess `json:"access,omitempty"`
	Link   string        `json:"link,omitempty"`
	// Mode is indexed (documents from ctx.search.upsert) or live (Source,
	// a read handler, is asked during a search).
	Mode   string `json:"mode,omitempty"`
	Source string `json:"source,omitempty"`
}

// SearchField is a document field: text, keyword, number, time or enum.
type SearchField struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Facet bool   `json:"facet,omitempty"`
}

// SearchAccess maps documents to a Core permission kind.
type SearchAccess struct {
	Admin bool   `json:"admin,omitempty"`
	Kind  string `json:"kind,omitempty"`
	From  string `json:"from,omitempty"`
}

// DatasourceCredential offers connection fields to Core data sources of
// one kind: Fields maps the data source's field to the connection's.
type DatasourceCredential struct {
	Kind   string            `json:"kind"`
	Fields map[string]string `json:"fields"`
}

// Provisioner creates storage for one of Core's own consumers: Handler, a
// write handler, returns the location and its credentials to Core only.
type Provisioner struct {
	ID        string   `json:"id"`
	Label     string   `json:"label"`
	Consumers []string `json:"consumers"`
	Kind      string   `json:"kind"`
	Fields    []Field  `json:"fields,omitempty"`
	Handler   string   `json:"handler"`
}

// ProvisionerConsumers and ProvisionerKinds are what provisioners serve.
var (
	ProvisionerConsumers = []string{"backup-repository", "log-archive", "workspace-storage"}
	ProvisionerKinds     = []string{"s3", "sftp"}
)

// ImportProvider reads another system for Core's import wizard: Scan, a
// job handler, returns items Core applies through its own API.
type ImportProvider struct {
	ID     string  `json:"id"`
	Label  string  `json:"label"`
	Scan   string  `json:"scan"`
	Fields []Field `json:"fields,omitempty"`
}

// ImportKinds are the item kinds an import provider may return.
var ImportKinds = []string{"group", "alerter", "user", "uptimeMonitor", "thresholdAlert", "observeRule", "maintenanceWindow", "escalationPolicy", "incidentRule", "contactSuggestion", "tag"}

// Compliance is what a plugin adds to Compliance: fact sources, checks
// over their facts, and benchmarks grouping the checks.
type Compliance struct {
	Facts      []FactSource      `json:"facts,omitempty"`
	Checks     []ComplianceCheck `json:"checks,omitempty"`
	Benchmarks []Benchmark       `json:"benchmarks,omitempty"`
}

// FactSource is a read handler reporting facts of one family about assets
// of one kind, run on an interval (1h to 7 days, 6h by default).
type FactSource struct {
	Family string     `json:"family"`
	Asset  string     `json:"asset"`
	Source string     `json:"source"`
	Every  string     `json:"every,omitempty"`
	Facts  []FactDecl `json:"facts"`
}

// FactDecl is a declared fact: string, number, boolean or list.
type FactDecl struct {
	Key   string `json:"key"`
	Type  string `json:"type"`
	Label string `json:"label"`
}

// Interval is a fact source's interval, or zero when it is not valid.
func (f FactSource) Interval() time.Duration {
	if f.Every == "" {
		return 6 * time.Hour
	}
	d, err := time.ParseDuration(f.Every)
	if err != nil || d < time.Hour || d > 7*24*time.Hour {
		return 0
	}
	return d
}

// ComplianceCheck is a check over a plugin's facts, as data: a CEL
// expression the compliance module evaluates.
type ComplianceCheck struct {
	ID        string         `json:"id"`
	Asset     string         `json:"asset"`
	Severity  string         `json:"severity"`
	Title     string         `json:"title"`
	Rationale string         `json:"rationale,omitempty"`
	Facts     []string       `json:"facts"`
	Applies   string         `json:"applies,omitempty"`
	Expr      string         `json:"expr"`
	Evidence  string         `json:"evidence,omitempty"`
	Fix       *CheckFix      `json:"fix,omitempty"`
	Controls  []CheckControl `json:"controls,omitempty"`
}

// CheckFix is a check's suggested fix.
type CheckFix struct {
	Text string `json:"text"`
}

// CheckControl maps a check to a framework's control.
type CheckControl struct {
	Framework string `json:"framework"`
	Control   string `json:"control"`
	Strength  string `json:"strength"`
}

// Benchmark is a named set of a plugin's checks.
type Benchmark struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Asset  string         `json:"asset"`
	Checks []string       `json:"checks"`
	Params map[string]any `json:"params,omitempty"`
}

// ComplianceAssets are the asset kinds plugin facts and checks may be
// about: the compliance design's, and plugin assets (plugin-asset:<type>).
var ComplianceAssets = []string{"server", "container", "stack", "cluster", "endpoint", "workspace"}

// AssetCategories are the service map's asset categories.
var AssetCategories = []string{"compute", "network", "storage", "data", "web", "security", "monitoring", "cloud", "other"}

// EdgeTypes are the relation types plugins may report.
var EdgeTypes = []string{"depends-on", "part-of", "runs-on", "stores-on", "monitored-by", "routes-to", "backed-up-by", "provisions", "runs-as"}

// IdentifierSchemes are the identifier schemes plugin assets may report,
// besides plugin-scoped x-<name> schemes.
var IdentifierSchemes = []string{"smbios-uuid", "machine-id", "serial", "docker-engine-id", "k8s-node-uid", "mac", "fqdn", "hostname", "ip", "cidr",
	"zpool-guid", "zfs-dataset", "nfs-export", "smb-share", "iscsi-iqn", "wwn", "ceph-fsid", "ceph-osd", "rbd-pool", "rbd-image", "cephfs", "s3-endpoint", "s3-bucket"}

// WorkspaceRoles are the least workspace roles a handler may ask for.
var WorkspaceRoles = []string{"operator", "admin"}

var (
	schemePattern  = regexp.MustCompile(`^(x-[a-z][a-z0-9-]{0,39}|cloud-instance:[a-z][a-z0-9-]{0,39})$`)
	labelPattern   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	listRefPattern = regexp.MustCompile(`^\{([A-Za-z][A-Za-z0-9_]{0,63})\[\]\.([A-Za-z][A-Za-z0-9_]{0,63})\}$`)
	patternField   = regexp.MustCompile(`\{([A-Za-z][A-Za-z0-9_]{0,63})\}`)
	templateField  = regexp.MustCompile(`\{([A-Za-z][A-Za-z0-9_]{0,63})\}`)
	checkIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,79}$`)
)

// fieldTypes6 are the field types API 6 adds.
var fieldTypes6 = map[string]bool{"cidr": true}

// listItemTypes are the types a connection list's items may hold.
var listItemTypes = map[string]bool{"text": true, "url": true, "fingerprint": true, "number": true, "boolean": true, "select": true}

// IsIdentifierScheme says whether a plugin asset may report scheme.
func IsIdentifierScheme(scheme string) bool {
	return contains(IdentifierSchemes, scheme) || schemePattern.MatchString(scheme)
}

// connectionFieldProblems6 checks what API 6 allows in the connection:
// list fields (their items may name egress), select with multiple (an
// egress pattern's values), and when.
func (m *Manifest) connectionFieldProblems6(w string, f Field, earlier map[string]Field, bad func(string, ...any)) {
	if m.API < 6 {
		bad("%s: connection fields keep the types and properties of api 4; list, multiple and when need api 6", w)
		return
	}
	if f.Search || f.OptionsArgs != nil || f.OptionsFrom != "" || f.Type == "code" || f.Type == "file" || f.Language != "" || f.Accept != "" || f.MaxBytes != 0 {
		bad("%s: connection fields take list, multiple and when; not code, file, search or options from a handler", w)
	}
	if f.Multiple && f.Type != "select" {
		bad("%s: multiple is for select fields", w)
	}
	if len(f.When) > 5 {
		bad("%s: when names up to 5 fields", w)
	}
	for id, values := range f.When {
		o, ok := earlier[id]
		switch {
		case !ok || id == f.ID:
			bad("%s: when names a field earlier in the connection, not %q", w, id)
		case o.Type == "list" || o.Type == "secret":
			bad("%s: when cannot depend on the %s field %q", w, o.Type, id)
		case len(values) == 0 || len(values) > 20:
			bad("%s: when gives 1-20 values for %q", w, id)
		}
	}
	if f.Type != "list" && (f.Fields != nil || f.Min != 0 || f.Max != 0) {
		bad("%s: fields, min and max are for list fields", w)
	}
	if f.Type == "list" {
		if len(f.Fields) == 0 || len(f.Fields) > 10 {
			bad("%s: a connection list has 1-10 fields per item", w)
		}
		if f.Min < 0 || f.Max < 0 || f.Max > 10 || (f.Max > 0 && f.Min > f.Max) {
			bad("%s: a connection list holds up to 10 items: min and max are 0-10, with min up to max", w)
		}
		seen := map[string]bool{}
		for _, x := range f.Fields {
			xw := w + " item field " + strconv.Quote(x.ID)
			if !namePattern.MatchString(x.ID) || seen[x.ID] || strings.TrimSpace(x.Label) == "" {
				bad("%s: ids are unique names with a label", xw)
			}
			seen[x.ID] = true
			if !listItemTypes[x.Type] {
				bad("%s: a connection list's items hold text, url, fingerprint, number, boolean or select fields", xw)
			}
			if x.Type == "select" && len(x.Options) == 0 {
				bad("%s: a select needs options", xw)
			}
			if x.Fields != nil || x.When != nil || x.Multiple || x.OptionsFrom != "" {
				bad("%s: list item fields are plain", xw)
			}
		}
	}
}

// ListItemFields finds a connection list's item fields.
func (m *Manifest) connectionField(id string) (Field, bool) {
	for _, f := range m.Connection.Fields {
		if f.ID == id {
			return f, true
		}
	}
	return Field{}, false
}

// egress6 checks an egress entry written with API 6 syntax: a list item's
// fields ({mgrs[].url} pin {mgrs[].pin}) or a pattern built from bounded
// select values (ec2.{regions}.amazonaws.com). It reports false for an
// entry in the earlier syntax, which the caller checks.
func (m *Manifest) egress6(e string, conn map[string]Field, targets map[string]bool, bad func(string, ...any)) bool {
	target, via, relayed := strings.Cut(e, " via ")
	target, pin, pinned := strings.Cut(target, " pin ")
	list := strings.Contains(target, "[].")
	pattern := !list && strings.Contains(target, "{") && !(strings.HasPrefix(target, "{") && strings.HasSuffix(target, "}") && strings.Count(target, "{") == 1)
	if !list && !pattern {
		return false
	}
	if m.API < 6 {
		bad("egress %q: list fields and patterns in egress need api 6", e)
		return true
	}
	if targets[target] {
		bad("egress %q: %s is declared twice", e, target)
	}
	targets[target] = true
	if relayed {
		f, ok := conn[strings.Trim(via, "{}")]
		if !strings.HasPrefix(via, "{") || !strings.HasSuffix(via, "}") || !ok || f.Type != "agent" {
			bad("egress %q: via {field} must name an agent field of the connection", e)
		}
	}
	if list {
		sm := listRefPattern.FindStringSubmatch(target)
		if sm == nil {
			bad("egress %q: name a list item's url field as {list[].field}", e)
			return true
		}
		lf, ok := conn[sm[1]]
		item := Field{}
		found := false
		if ok && lf.Type == "list" {
			for _, x := range lf.Fields {
				if x.ID == sm[2] {
					item, found = x, true
				}
			}
		}
		if !found || item.Type != "url" {
			bad("egress %q: {%s[].%s} must name a url field of a connection list", e, sm[1], sm[2])
		}
		if pinned {
			pm := listRefPattern.FindStringSubmatch(pin)
			ok := pm != nil && pm[1] == sm[1]
			if ok {
				ok = false
				for _, x := range lf.Fields {
					ok = ok || (x.ID == pm[2] && x.Type == "fingerprint")
				}
			}
			if !ok {
				bad("egress %q: pin must name a fingerprint field of the same list's items, as {%s[].field}", e, sm[1])
			}
		}
		return true
	}
	// A pattern: every {field} is a connection select whose options are
	// DNS labels; the host it makes must be a plain host name.
	if pinned {
		bad("egress %q: a pattern names public provider hosts, which are not pinned", e)
	}
	names := patternField.FindAllStringSubmatch(target, -1)
	if len(names) == 0 || len(names) > 2 || strings.HasPrefix(target, "{") && strings.HasSuffix(target, "}") {
		bad("egress %q: a pattern names one or two select fields inside a host name, such as ec2.{regions}.amazonaws.com", e)
		return true
	}
	sample := target
	for _, n := range names {
		f, ok := conn[n[1]]
		if !ok || f.Type != "select" || len(f.Options) == 0 {
			bad("egress %q: {%s} must name a select field of the connection with options", e, n[1])
			continue
		}
		if len(f.Options) > 200 {
			bad("egress %q: {%s} offers up to 200 options", e, n[1])
		}
		for _, o := range f.Options {
			if !labelPattern.MatchString(o.Value) {
				bad("egress %q: option %q of {%s} is not a DNS label", e, o.Value, n[1])
			}
		}
		sample = strings.ReplaceAll(sample, n[0], "x")
	}
	if !validHost(sample) || strings.Count(sample, ".") < 2 {
		bad("egress %q: a pattern makes a host name under a provider's domain, without a scheme, port or path", e)
	}
	return true
}

// routes6 expands an API 6 egress entry against connection values: one
// route per list item, or per chosen value of a pattern's fields. ok is
// false for an entry in the earlier syntax.
func (m *Manifest) routes6(e string, values map[string]string) ([]Route, bool) {
	target, via, _ := strings.Cut(e, " via ")
	target, pin, _ := strings.Cut(target, " pin ")
	relay := ""
	if via != "" {
		relay = strings.TrimSpace(values[strings.Trim(via, "{}")])
	}
	if sm := listRefPattern.FindStringSubmatch(target); sm != nil {
		pm := listRefPattern.FindStringSubmatch(pin)
		out := []Route{}
		for _, item := range ListValue(values[sm[1]]) {
			host := URLHost(fmt.Sprint(item[sm[2]]))
			if host == "" {
				continue
			}
			r := Route{Host: host, Via: relay}
			if pm != nil {
				if s, ok := item[pm[2]].(string); ok {
					r.Pin = Fingerprint(s)
				}
			}
			out = append(out, r)
		}
		return out, true
	}
	if strings.Contains(target, "{") && !(strings.HasPrefix(target, "{") && strings.HasSuffix(target, "}") && strings.Count(target, "{") == 1) {
		hosts := []string{target}
		for _, n := range patternField.FindAllStringSubmatch(target, -1) {
			f, ok := m.connectionField(n[1])
			if !ok {
				return []Route{}, true
			}
			chosen := SelectValues(values[n[1]])
			var next []string
			for _, h := range hosts {
				for _, v := range chosen {
					known := false
					for _, o := range f.Options {
						known = known || o.Value == v
					}
					if known && labelPattern.MatchString(v) {
						next = append(next, strings.ReplaceAll(h, n[0], v))
					}
				}
			}
			hosts = next
		}
		out := []Route{}
		for _, h := range hosts {
			if validHost(h) {
				out = append(out, Route{Host: h, Via: relay})
			}
		}
		return out, true
	}
	return nil, false
}

// ListValue reads a connection list's saved JSON; nil when there is none.
func ListValue(raw string) []map[string]any {
	var out []map[string]any
	if strings.TrimSpace(raw) == "" || json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	return out
}

// SelectValues reads a select's saved value: a JSON list for a multiple
// select, or one value.
func SelectValues(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var list []string
	if strings.HasPrefix(raw, "[") && json.Unmarshal([]byte(raw), &list) == nil {
		return list
	}
	return []string{raw}
}

// NamedURLs are the addresses an administrator typed into the connection:
// url fields and the url fields of list items.
func (m *Manifest) NamedURLs(values map[string]string) []string {
	out := []string{}
	for _, f := range m.Connection.Fields {
		switch f.Type {
		case "url":
			if v := strings.TrimSpace(values[f.ID]); v != "" {
				out = append(out, v)
			}
		case "list":
			for _, item := range ListValue(values[f.ID]) {
				for _, x := range f.Fields {
					if s, ok := item[x.ID].(string); ok && x.Type == "url" && s != "" {
						out = append(out, s)
					}
				}
			}
		}
	}
	return out
}

// HeldFields are the connection fields Core keeps for its own use: those
// an auth entry names, which handlers never see (a session's login
// handler excepted).
func (m *Manifest) HeldFields() map[string]bool {
	out := map[string]bool{}
	for _, a := range m.Connection.Auth {
		for _, v := range []string{a.Token, a.Value, a.Username, a.Password, a.ClientID, a.ClientSecret, a.TokenURL} {
			for _, sm := range templateField.FindAllStringSubmatch(v, -1) {
				out[sm[1]] = true
			}
		}
	}
	return out
}

// AuthFor is the auth entry whose host is target, resolved against the
// connection's values.
func (m *Manifest) AuthFor(host string, values map[string]string) (int, *Auth) {
	for i := range m.Connection.Auth {
		a := &m.Connection.Auth[i]
		h := a.Host
		if strings.HasPrefix(h, "{") {
			h = URLHost(values[strings.Trim(h, "{}")])
		}
		if h != "" && strings.EqualFold(h, host) {
			return i, a
		}
	}
	return -1, nil
}

// Expand fills an auth template ("Token {token}") from connection values.
func Expand(template string, values map[string]string) string {
	return templateField.ReplaceAllStringFunc(template, func(s string) string {
		return values[strings.Trim(s, "{}")]
	})
}

// CheckCIDR checks a cidr field's value: an IPv4 or IPv6 prefix, the whole
// address space only when allowAll.
func CheckCIDR(v string, allowAll bool) error {
	p, err := netip.ParsePrefix(strings.TrimSpace(v))
	if err != nil {
		if a, aerr := netip.ParseAddr(strings.TrimSpace(v)); aerr == nil {
			p = netip.PrefixFrom(a, a.BitLen())
		} else {
			return fmt.Errorf("%q is not an address or a prefix such as 10.0.0.0/24", v)
		}
	}
	if p.Bits() == 0 && !allowAll {
		return fmt.Errorf("%s covers every address", p)
	}
	return nil
}

// ConfirmText is the text a handler's danger action or form asks the
// person to type (API 6), and whether one does.
func (m *Manifest) ConfirmText(handler string) (string, bool) {
	text, found := "", false
	m.eachConfirm(func(h, t string) {
		if h == handler && t != "" {
			text, found = t, true
		}
	})
	return text, found
}

func (m *Manifest) eachConfirm(fn func(handler, text string)) {
	if m.Page == nil {
		return
	}
	var walk func([]View)
	walk = func(views []View) {
		for _, v := range views {
			if v.Type == "form" {
				fn(v.Handler, v.ConfirmText)
			}
			for _, a := range append(append([]Action{}, v.Toolbar...), v.Actions...) {
				fn(a.Handler, a.ConfirmText)
			}
			if v.Detail != nil {
				walk(v.Detail.Sections)
			}
		}
	}
	for _, t := range m.Page.Tabs {
		walk(t.Sections)
	}
}

// CheckConfirmed checks what the person typed against the handler's
// confirmText, filled from the call's input.
func (m *Manifest) CheckConfirmed(handler string, args map[string]any, typed string) error {
	text, ok := m.ConfirmText(handler)
	if !ok {
		return nil
	}
	want := templateField.ReplaceAllStringFunc(text, func(s string) string {
		v := args[strings.Trim(s, "{}")]
		if v == nil {
			return ""
		}
		return fmt.Sprint(v)
	})
	if strings.TrimSpace(want) == "" || strings.TrimSpace(typed) != strings.TrimSpace(want) {
		return fmt.Errorf("Type %q to confirm", want)
	}
	return nil
}

// coreRuns lists the handlers that run without a person's request, or
// that Core calls by itself, with where they are named: they may not need
// step-up or approval (API 6).
func (m *Manifest) coreRuns() map[string]string {
	out := map[string]string{}
	add := func(name, where string) {
		if name != "" {
			if _, ok := out[name]; !ok {
				out[name] = where
			}
		}
	}
	add(m.Startup, "startup")
	add(m.Install, "install")
	add(m.Connection.Test, "connection test")
	for _, s := range m.Schedules {
		add(s.Handler, "a schedule")
	}
	for _, s := range m.Sources {
		add(s.Poll, "source "+s.ID)
		if s.Webhook != nil {
			add(s.Webhook.Handler, "source "+s.ID)
		}
	}
	for _, h := range m.Hooks {
		add(h.Handler, "hook "+h.ID)
	}
	if m.Connection.Scopes != nil {
		add(m.Connection.Scopes.Source, "connection scopes")
	}
	for _, a := range m.Connection.Auth {
		add(a.Login, "connection auth")
	}
	if m.Page != nil {
		add(m.Page.Capabilities, "page capabilities")
		var walk func([]View)
		walk = func(views []View) {
			for _, v := range views {
				add(v.Values, "a form's values")
				for _, f := range append(append([]Field{}, v.Fields...), v.Filters...) {
					add(f.OptionsFrom, "optionsFrom")
				}
				for _, a := range append(append([]Action{}, v.Toolbar...), v.Actions...) {
					for _, f := range a.Fields {
						add(f.OptionsFrom, "optionsFrom")
					}
				}
				if v.Detail != nil {
					walk(v.Detail.Sections)
				}
			}
		}
		for _, t := range m.Page.Tabs {
			walk(t.Sections)
		}
	}
	for name, h := range m.Handlers {
		if h.Approval != nil {
			add(h.Approval.When, "an approval's when of "+name)
		}
	}
	c := m.Contributes
	if c == nil {
		return out
	}
	for _, p := range []*Panel{c.ContainerPanel, c.IdentityTab} {
		if p != nil {
			add(p.Source, "a panel")
		}
	}
	for _, s := range c.ProcedureSteps {
		add(s.Targets, "procedure step "+s.ID)
		add(s.Run, "procedure step "+s.ID)
	}
	for _, s := range c.FlowSteps {
		add(s.Handler, "flow step "+s.ID)
	}
	for _, k := range c.SyncKinds {
		add(k.Plan, "sync kind "+k.Kind)
		add(k.Apply, "sync kind "+k.Kind)
		add(k.Release, "sync kind "+k.Kind)
	}
	if c.Exposure != nil {
		add(c.Exposure.Source, "exposure")
	}
	if x := c.Containment; x != nil {
		add(x.Validate, "containment")
		add(x.Apply, "containment")
		add(x.Release, "containment")
	}
	for _, a := range c.Apps {
		add(a.Releases, "app "+a.ID)
	}
	if c.Assets != nil {
		add(c.Assets.Source, "contributes.assets")
	}
	for _, s := range c.Search {
		add(s.Source, "search type "+s.Type)
	}
	if c.Compliance != nil {
		for _, f := range c.Compliance.Facts {
			add(f.Source, "compliance facts "+f.Family)
		}
	}
	return out
}

// api6Problems checks what API 6 adds.
func (m *Manifest) api6Problems(conn map[string]Field, handler func(where, name, mode string), fields func(string, []Field) map[string]Field, bad func(string, ...any)) {
	c := m.Contributes
	uses := m.Connection.Scopes != nil || len(m.Connection.Auth) > 0
	for _, h := range m.Handlers {
		uses = uses || h.Approval != nil || h.WorkspaceRole != ""
	}
	m.eachConfirm(func(_, t string) { uses = uses || t != "" })
	if c != nil {
		uses = uses || c.Assets != nil || len(c.Search) > 0 || len(c.DatasourceCredentials) > 0 || len(c.Provisioners) > 0 || len(c.Imports) > 0 || c.Compliance != nil
	}
	if m.API < 6 {
		if uses {
			bad("connection scopes and auth, handler approval and workspaceRole, confirmText, and contributes.assets, search, datasourceCredentials, provisioners, imports and compliance need api 6")
		}
		return
	}
	if s := m.Connection.Scopes; s != nil {
		if !m.Connection.Multiple {
			bad("connection scopes: a plugin with scopes keeps several connections (multiple)")
		}
		if strings.TrimSpace(s.Label) == "" || len(s.Label) > 40 {
			bad("connection scopes: label is required, up to 40 characters")
		}
		handler("connection scopes", s.Source, "read")
	}
	m.authProblems(conn, handler, bad)
	for name, h := range m.Handlers {
		w := "handler " + strconv.Quote(name)
		if h.WorkspaceRole != "" && !contains(WorkspaceRoles, h.WorkspaceRole) {
			bad("%s: workspaceRole is operator or admin", w)
		}
		if h.WorkspaceRole == "operator" && (h.StepUp || h.Approval != nil) {
			bad("%s: stepUp and approval handlers are for workspace administrators", w)
		}
		if a := h.Approval; a != nil {
			if h.Mode == "read" {
				bad("%s: approval is for write and job handlers", w)
			}
			if a.Approvers != "admins" && a.Approvers != "workspace-admins" && !(strings.HasPrefix(a.Approvers, "group:") && len(a.Approvers) > 6 && len(a.Approvers) <= 86) {
				bad("%s: approval approvers are admins, workspace-admins or group:<name>", w)
			}
			if a.When != "" {
				handler(w+" approval when", a.When, "read")
			}
			if a.Expires != "" {
				if d, err := time.ParseDuration(a.Expires); err != nil || d < 5*time.Minute || d > 30*24*time.Hour {
					bad("%s: approval expires is a duration from 5m to 720h", w)
				}
			}
		}
	}
	// Item 42: what runs without a person's request needs neither step-up
	// nor approval, so the manifest cannot expose them by accident.
	runs := m.coreRuns()
	names := make([]string, 0, len(runs))
	for name := range runs {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if h, ok := m.Handlers[name]; ok && (h.StepUp || h.Approval != nil) {
			bad("handler %q: it needs step-up or approval, so it cannot be used by %s, which runs without a person to ask", name, runs[name])
		}
	}
	m.confirmProblems(bad)
	if c != nil {
		m.contributionProblems6(c, conn, handler, fields, bad)
	}
}

// authProblems checks Core-held credentials.
func (m *Manifest) authProblems(conn map[string]Field, handler func(where, name, mode string), bad func(string, ...any)) {
	if len(m.Connection.Auth) > 10 {
		bad("connection auth: up to 10 entries")
	}
	egress := map[string]bool{}
	for _, e := range m.Egress {
		target, _, _ := strings.Cut(e, " via ")
		target, _, _ = strings.Cut(target, " pin ")
		egress[target] = true
	}
	hosts := map[string]bool{}
	for i, a := range m.Connection.Auth {
		w := fmt.Sprintf("connection auth %d", i+1)
		if !egress[a.Host] {
			bad("%s: host %q must be an egress target as written there ({field} or a host)", w, a.Host)
		}
		if strings.Contains(a.Host, "[].") || (strings.Contains(a.Host, "{") && !strings.HasPrefix(a.Host, "{")) {
			bad("%s: credentials are for a url field's host or a fixed host, not a list or pattern", w)
		}
		if hosts[a.Host] {
			bad("%s: %s has one credential", w, a.Host)
		}
		hosts[a.Host] = true
		field := func(name, v string, secret bool) {
			if v == "" {
				bad("%s: %s is required for %s", w, name, a.Type)
				return
			}
			for _, sm := range templateField.FindAllStringSubmatch(v, -1) {
				f, ok := conn[sm[1]]
				if !ok {
					bad("%s: %s names %q, which is not a connection field", w, name, sm[1])
					continue
				}
				if secret && f.Type != "secret" && f.Type != "sharedValue" {
					bad("%s: %s names %q, which must be a secret field", w, name, sm[1])
				}
			}
			if secret && !templateField.MatchString(v) {
				bad("%s: %s must name a secret field, as {field}", w, name)
			}
		}
		plain := func(name, v string) {
			if v != "" {
				bad("%s: %s is not used by %s", w, name, a.Type)
			}
		}
		switch a.Type {
		case "bearer":
			field("token", a.Token, true)
			plain("value", a.Value)
		case "header", "query":
			if !headerPattern.MatchString(a.Name) {
				bad("%s: name is a header or parameter name of letters, digits and hyphens", w)
			}
			if strings.EqualFold(a.Name, "host") || strings.EqualFold(a.Name, "cookie") {
				bad("%s: Core does not set %s", w, a.Name)
			}
			field("value", a.Value, true)
		case "basic":
			field("username", a.Username, false)
			field("password", a.Password, true)
		case "oauth2-client-credentials":
			if strings.HasPrefix(a.TokenURL, "{") {
				f, ok := conn[strings.Trim(a.TokenURL, "{}")]
				if !ok || f.Type != "url" {
					bad("%s: tokenUrl is an https address or names a url field", w)
				}
			} else if host := URLHost(a.TokenURL); host == "" || !strings.HasPrefix(a.TokenURL, "https://") || !egress[host] {
				bad("%s: tokenUrl is an https address on an egress host", w)
			}
			field("clientId", a.ClientID, false)
			field("clientSecret", a.ClientSecret, true)
			if len(a.Scopes) > 20 {
				bad("%s: up to 20 scopes", w)
			}
			if a.Style != "" && a.Style != "body" && a.Style != "basic" {
				bad("%s: style is body or basic", w)
			}
		case "session":
			handler(w+" login", a.Login, "read")
			if d, err := time.ParseDuration(a.TTL); a.TTL != "" && (err != nil || d < time.Minute || d > 24*time.Hour) {
				bad("%s: ttl is a duration from 1m to 24h", w)
			}
		default:
			bad("%s: type is %s", w, strings.Join(AuthTypes, ", "))
		}
	}
}

// confirmProblems checks confirmText: each handler asks one text, which
// may name inputs as {name}.
func (m *Manifest) confirmProblems(bad func(string, ...any)) {
	texts := map[string]string{}
	m.eachConfirm(func(h, t string) {
		if t == "" {
			return
		}
		if len(t) > 120 {
			bad("handler %q: confirmText is up to 120 characters", h)
		}
		if old, ok := texts[h]; ok && old != t {
			bad("handler %q: every action and form using it asks the same confirmText", h)
		}
		texts[h] = t
		if hd, ok := m.Handlers[h]; ok && hd.Mode == "read" {
			bad("handler %q: confirmText is for write and job handlers", h)
		}
	})
	for h := range texts {
		m.eachConfirm(func(other, t string) {
			if other == h && t == "" {
				bad("handler %q: every action and form using it asks its confirmText", h)
			}
		})
	}
}

// contributionProblems6 checks API 6 contributions.
func (m *Manifest) contributionProblems6(c *Contributes, conn map[string]Field, handler func(where, name, mode string), fields func(string, []Field) map[string]Field, bad func(string, ...any)) {
	if a := c.Assets; a != nil {
		handler("contributes.assets", a.Source, "read")
		if a.Every() == 0 {
			bad("contributes.assets: interval is a duration from 5m to 24h")
		}
		if len(a.Types) == 0 || len(a.Types) > 30 {
			bad("contributes.assets: declare 1-30 asset types")
		}
		for _, e := range a.Edges {
			if !contains(EdgeTypes, e) {
				bad("contributes.assets: edge type %q is not one of %s", e, strings.Join(EdgeTypes, ", "))
			}
		}
		ids := map[string]bool{}
		for _, t := range a.Types {
			w := "asset type " + strconv.Quote(t.ID)
			if !tabPattern.MatchString(t.ID) || ids[t.ID] || strings.TrimSpace(t.Label) == "" || len(t.Label) > 60 {
				bad("%s: ids are unique lowercase letters, digits and hyphens, with a label of up to 60 characters", w)
			}
			ids[t.ID] = true
			if t.Category != "" && !contains(AssetCategories, t.Category) {
				bad("%s: category is one of %s", w, strings.Join(AssetCategories, ", "))
			}
			if len(t.Facts) > 40 {
				bad("%s: up to 40 facts", w)
			}
			facts := map[string]bool{}
			for _, f := range t.Facts {
				if !namePattern.MatchString(f.Key) || facts[f.Key] || strings.TrimSpace(f.Label) == "" {
					bad("%s fact %q: keys are unique names with a label", w, f.Key)
				}
				facts[f.Key] = true
				if !formats[f.Format] && f.Format != "duration" {
					bad("%s fact %q: format is a column format or duration", w, f.Key)
				}
			}
			for _, s := range t.Identifiers {
				if !IsIdentifierScheme(s) {
					bad("%s: identifier scheme %q is not one of %s, nor x-<name>", w, s, strings.Join(IdentifierSchemes, ", "))
				}
			}
			for k, v := range t.HardwareFacts {
				if k != "manufacturer" && k != "model" && k != "serial" {
					bad("%s: hardwareFacts are manufacturer, model and serial", w)
				}
				if k != "manufacturer" && !facts[v] {
					bad("%s: hardwareFacts %s names fact %q, which is not declared", w, k, v)
				}
			}
			if h := t.Health; h != nil {
				if !facts[h.Key] {
					bad("%s: health key %q is not a declared fact", w, h.Key)
				}
				for _, v := range append(mapValues(h.Map), h.Default) {
					if v != "" && !contains([]string{"ok", "maintenance", "degraded", "down", "unknown"}, v) {
						bad("%s: health maps to ok, maintenance, degraded, down or unknown", w)
					}
				}
			}
			if t.Bind != "" && t.Bind != "server" && t.Bind != "stack" && t.Bind != "swarm" {
				bad("%s: bind is server, stack or swarm", w)
			}
			if t.Detail != "" && !tabPattern.MatchString(t.Detail) {
				bad("%s: detail names a tab of the plugin's page", w)
			}
		}
	}
	if len(c.Search) > 20 {
		bad("contributes.search: up to 20 types")
	}
	types := map[string]bool{}
	for _, s := range c.Search {
		w := "search type " + strconv.Quote(s.Type)
		if !tabPattern.MatchString(s.Type) || types[s.Type] || strings.TrimSpace(s.Label) == "" || len(s.Label) > 60 {
			bad("%s: types are unique lowercase letters, digits and hyphens, with a label", w)
		}
		types[s.Type] = true
		switch s.Mode {
		case "", "indexed":
			if s.Source != "" {
				bad("%s: indexed documents come from ctx.search.upsert; source is for live types", w)
			}
		case "live":
			handler(w+" source", s.Source, "read")
		default:
			bad("%s: mode is indexed or live", w)
		}
		if len(s.Fields) > 20 {
			bad("%s: up to 20 fields", w)
		}
		names := map[string]bool{}
		for _, f := range s.Fields {
			if !namePattern.MatchString(f.Name) || names[f.Name] || !contains([]string{"text", "keyword", "number", "time", "enum"}, f.Kind) {
				bad("%s field %q: names are unique, kinds are text, keyword, number, time or enum", w, f.Name)
			}
			names[f.Name] = true
		}
		if a := s.Access; a != nil {
			switch {
			case a.Admin && (a.Kind != "" || a.From != ""):
				bad("%s: access is {admin: true} or a permission kind", w)
			case a.Kind == "server" && !namePattern.MatchString(a.From):
				bad("%s: access kind server names the document field holding the server's ID in from", w)
			case a.Kind == "connection" && a.From != "":
				bad("%s: access kind connection takes no from", w)
			case !a.Admin && a.Kind != "server" && a.Kind != "connection":
				bad("%s: access kind is server or connection", w)
			}
		}
		if s.Link != "" && (!strings.HasPrefix(s.Link, "#plugin/") || len(s.Link) > 200) {
			bad("%s: link is a deep link into the plugin's page, #plugin/<id>/<tab>…", w)
		}
	}
	kinds := map[string]bool{}
	for _, d := range c.DatasourceCredentials {
		w := "datasource credentials " + strconv.Quote(d.Kind)
		if !tabPattern.MatchString(d.Kind) || kinds[d.Kind] {
			bad("%s: kinds are unique data source kinds, such as zabbix", w)
		}
		kinds[d.Kind] = true
		if len(d.Fields) == 0 || len(d.Fields) > 10 {
			bad("%s: share 1-10 fields", w)
		}
		for target, source := range d.Fields {
			if !namePattern.MatchString(target) {
				bad("%s: %q is not a data source field name", w, target)
			}
			f, ok := conn[source]
			if !ok || f.Type == "list" || f.Type == "agent" {
				bad("%s: %q must name a connection field (not a list or agent field)", w, source)
			}
		}
	}
	ids := map[string]bool{}
	for _, p := range c.Provisioners {
		w := "provisioner " + strconv.Quote(p.ID)
		if !tabPattern.MatchString(p.ID) || ids[p.ID] || strings.TrimSpace(p.Label) == "" || len(p.Label) > 60 {
			bad("%s: ids are unique lowercase letters, digits and hyphens, with a label", w)
		}
		ids[p.ID] = true
		if len(p.Consumers) == 0 {
			bad("%s: name the consumers it serves: %s", w, strings.Join(ProvisionerConsumers, ", "))
		}
		for _, x := range p.Consumers {
			if !contains(ProvisionerConsumers, x) {
				bad("%s: consumer %q is not one of %s", w, x, strings.Join(ProvisionerConsumers, ", "))
			}
		}
		if !contains(ProvisionerKinds, p.Kind) {
			bad("%s: kind is s3 or sftp", w)
		}
		handler(w, p.Handler, "write")
		if h, ok := m.Handlers[p.Handler]; ok && h.Approval != nil {
			bad("%s: handler %q waits for approval, which a Core editor cannot", w, p.Handler)
		}
		fields(w, p.Fields)
	}
	imports := map[string]bool{}
	for _, x := range c.Imports {
		w := "import " + strconv.Quote(x.ID)
		if !tabPattern.MatchString(x.ID) || imports[x.ID] || strings.TrimSpace(x.Label) == "" || len(x.Label) > 60 {
			bad("%s: ids are unique lowercase letters, digits and hyphens, with a label", w)
		}
		imports[x.ID] = true
		handler(w+" scan", x.Scan, "job")
		if h, ok := m.Handlers[x.Scan]; ok && h.Approval != nil {
			bad("%s: scan reads, so it waits for no approval", w)
		}
		fields(w, x.Fields)
	}
	if x := c.Compliance; x != nil {
		m.complianceProblems(x, handler, bad)
	}
}

func (m *Manifest) complianceProblems(x *Compliance, handler func(where, name, mode string), bad func(string, ...any)) {
	asset := func(w, a string) {
		if !contains(ComplianceAssets, a) {
			if t, ok := strings.CutPrefix(a, "plugin-asset:"); ok {
				if m.Contributes.Assets == nil {
					bad("%s: asset %q needs contributes.assets", w, a)
				} else if _, ok := m.Contributes.Assets.AssetType(t); !ok {
					bad("%s: asset %q names no declared asset type", w, a)
				}
				return
			}
			bad("%s: asset is one of %s, or plugin-asset:<type>", w, strings.Join(ComplianceAssets, ", "))
		}
	}
	if len(x.Facts) > 10 || len(x.Checks) > 200 || len(x.Benchmarks) > 20 {
		bad("contributes.compliance: up to 10 fact sources, 200 checks and 20 benchmarks")
	}
	facts := map[string]string{}
	families := map[string]bool{}
	for _, f := range x.Facts {
		w := "compliance facts " + strconv.Quote(f.Family)
		if !namePattern.MatchString(f.Family) || families[f.Family] {
			bad("%s: families are unique names of letters, digits and _", w)
		}
		families[f.Family] = true
		asset(w, f.Asset)
		handler(w+" source", f.Source, "read")
		if f.Interval() == 0 {
			bad("%s: every is a duration from 1h to 168h", w)
		}
		if len(f.Facts) == 0 || len(f.Facts) > 50 {
			bad("%s: declare 1-50 facts", w)
		}
		for _, d := range f.Facts {
			if !namePattern.MatchString(d.Key) || strings.TrimSpace(d.Label) == "" || !contains([]string{"string", "number", "boolean", "list"}, d.Type) {
				bad("%s fact %q: keys are names with a label and a type of string, number, boolean or list", w, d.Key)
			}
			facts[f.Family+"."+d.Key] = f.Asset
		}
	}
	checks := map[string]string{}
	for _, c := range x.Checks {
		w := "compliance check " + strconv.Quote(c.ID)
		if !checkIDPattern.MatchString(c.ID) || checks[c.ID] != "" {
			bad("%s: ids are unique lowercase letters, digits, dots and hyphens", w)
		}
		checks[c.ID] = c.Asset
		asset(w, c.Asset)
		if !contains([]string{"critical", "high", "medium", "low", "info"}, c.Severity) {
			bad("%s: severity is critical, high, medium, low or info", w)
		}
		if strings.TrimSpace(c.Title) == "" || len(c.Title) > 160 || len(c.Rationale) > 2000 {
			bad("%s: a title of up to 160 characters, a rationale of up to 2000", w)
		}
		if strings.TrimSpace(c.Expr) == "" || len(c.Expr) > 2000 || len(c.Applies) > 1000 || len(c.Evidence) > 1000 {
			bad("%s: expr is required, up to 2000 characters; applies and evidence up to 1000", w)
		}
		if len(c.Facts) == 0 {
			bad("%s: name the facts it reads, as family.key", w)
		}
		for _, f := range c.Facts {
			a, ok := facts[f]
			if !ok {
				bad("%s: fact %q is not one of the plugin's declared facts", w, f)
			} else if a != c.Asset {
				bad("%s: fact %q is about %s assets, not %s", w, f, a, c.Asset)
			}
		}
		if c.Fix != nil && len(c.Fix.Text) > 2000 {
			bad("%s: fix text is up to 2000 characters", w)
		}
		for _, k := range c.Controls {
			if k.Framework == "" || k.Control == "" || (k.Strength != "direct" && k.Strength != "partial") {
				bad("%s: controls name a framework and control, with strength direct or partial", w)
			}
		}
	}
	for _, b := range x.Benchmarks {
		w := "compliance benchmark " + strconv.Quote(b.ID)
		if !checkIDPattern.MatchString(b.ID) || strings.TrimSpace(b.Name) == "" {
			bad("%s: ids are lowercase letters, digits, dots and hyphens, with a name", w)
		}
		asset(w, b.Asset)
		if len(b.Checks) == 0 {
			bad("%s: list its checks", w)
		}
		for _, c := range b.Checks {
			a, ok := checks[c]
			if !ok {
				bad("%s: check %q is not declared", w, c)
			} else if a != b.Asset {
				bad("%s: check %q is about %s assets", w, c, a)
			}
		}
	}
}

// webhookProblems6 checks a webhook's API 6 signature options.
func (m *Manifest) webhookProblems6(w string, h *Webhook, bad func(string, ...any)) {
	if h.Verify != "timestamped-hmac-sha256" && h.Prefix == "" && h.Encoding == "" && h.Format == "" {
		return
	}
	if m.API < 6 {
		bad("%s webhook: timestamped-hmac-sha256, prefix, encoding and format need api 6", w)
		return
	}
	if h.Verify != "hmac-sha256" && h.Verify != "timestamped-hmac-sha256" && (h.Prefix != "" || h.Encoding != "") {
		bad("%s webhook: prefix and encoding are for HMAC signatures", w)
	}
	if len(h.Prefix) > 20 || strings.ContainsAny(h.Prefix, " \t\r\n") {
		bad("%s webhook: prefix is up to 20 characters without spaces", w)
	}
	if h.Encoding != "" && h.Encoding != "hex" && h.Encoding != "base64" {
		bad("%s webhook: encoding is hex or base64", w)
	}
	if h.Format != "" {
		if h.Verify != "timestamped-hmac-sha256" {
			bad("%s webhook: format is for timestamped-hmac-sha256", w)
		} else if !strings.Contains(h.Format, "{t}") || !strings.Contains(h.Format, "{sig}") || len(h.Format) > 60 {
			bad("%s webhook: format names {t} and {sig}, such as t={t},v1={sig}", w)
		}
	}
}

func mapValues(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// grants6 are the review keys API 6 adds (see Grants).
func (m *Manifest) grants6() []string {
	out := []string{}
	for _, a := range m.Connection.Auth {
		out = append(out, "auth:"+a.Host+":"+a.Type)
	}
	if m.Connection.Scopes != nil {
		out = append(out, "scopes")
	}
	for name, h := range m.Handlers {
		if h.Approval != nil {
			out = append(out, "approval:"+name)
		}
	}
	c := m.Contributes
	if c == nil {
		return out
	}
	if c.Assets != nil {
		out = append(out, "assets")
	}
	for _, s := range c.Search {
		out = append(out, "search:"+s.Type)
	}
	for _, d := range c.DatasourceCredentials {
		for target, source := range d.Fields {
			out = append(out, "datasource:"+d.Kind+":"+target+"="+source)
		}
	}
	for _, p := range c.Provisioners {
		out = append(out, "provisioner:"+p.ID)
	}
	for _, x := range c.Imports {
		out = append(out, "import:"+x.ID)
	}
	if c.Compliance != nil {
		out = append(out, "compliance")
	}
	return out
}

// Datasource finds a data source kind's shared fields.
func (m *Manifest) Datasource(kind string) (DatasourceCredential, bool) {
	if m.Contributes != nil {
		for _, d := range m.Contributes.DatasourceCredentials {
			if d.Kind == kind {
				return d, true
			}
		}
	}
	return DatasourceCredential{}, false
}

// Provisioner finds a provisioner.
func (m *Manifest) Provisioner(id string) (Provisioner, bool) {
	if m.Contributes != nil {
		for _, p := range m.Contributes.Provisioners {
			if p.ID == id {
				return p, true
			}
		}
	}
	return Provisioner{}, false
}

// ImportProvider finds an import provider.
func (m *Manifest) ImportProvider(id string) (ImportProvider, bool) {
	if m.Contributes != nil {
		for _, x := range m.Contributes.Imports {
			if x.ID == id {
				return x, true
			}
		}
	}
	return ImportProvider{}, false
}

// SearchType finds a search type.
func (m *Manifest) SearchType(t string) (SearchType, bool) {
	if m.Contributes != nil {
		for _, s := range m.Contributes.Search {
			if s.Type == t {
				return s, true
			}
		}
	}
	return SearchType{}, false
}
