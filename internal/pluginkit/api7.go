package pluginkit

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Plugin API 7 adds nodes to the Flow Builder: integration nodes whose
// operations are mostly described as data (HTTP requests Core sends) or
// run by a node handler, trigger nodes (polling, webhooks or the plugin's
// API 4 events), credential types listed with Core's own, and icons. See
// docs/design/plugin-api-7.md.

// CredentialType is a kind of Credential the plugin adds to Core's
// credential catalogue as plugin:<plugin>:<id>. Its form is Fields; Hosts
// (a url field as {field}, or a host) are the only hosts it is sent to;
// Auth says how Core adds it to requests, or OAuth2 that it is an OAuth2
// client for the provider the plugin names.
type CredentialType struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Fields      []Field  `json:"fields,omitempty"`
	Hosts       []string `json:"hosts"`
	Auth        []Auth   `json:"auth,omitempty"`
	OAuth2      *OAuth2  `json:"oauth2,omitempty"`
	// Test is a request Core sends with the Credential when someone tests
	// it; any 2xx answer passes.
	Test *Request `json:"test,omitempty"`
}

// OAuth2 is an OAuth2 provider: the person creating a Credential brings
// only a client ID and secret.
type OAuth2 struct {
	// Grant is authorization_code (the default) or client_credentials.
	Grant      string   `json:"grant,omitempty"`
	AuthURL    string   `json:"authUrl,omitempty"`
	TokenURL   string   `json:"tokenUrl"`
	Scopes     []string `json:"scopes,omitempty"`
	AuthParams string   `json:"authParams,omitempty"`
	// ClientAuth is header (the default) or body; PKCE defaults to on.
	ClientAuth string `json:"clientAuth,omitempty"`
	PKCE       *bool  `json:"pkce,omitempty"`
	// TokenPrefix is what Authorization says before the token: Bearer by
	// default (Zoho wants Zoho-oauthtoken).
	TokenPrefix string `json:"tokenPrefix,omitempty"`
	// TokenHeader sends the token in another header, with no prefix
	// unless TokenPrefix gives one (Shopify's X-Shopify-Access-Token).
	TokenHeader string `json:"tokenHeader,omitempty"`
	// TokenParams are fixed fields added to each token request (Shopify's
	// expiring=1). They are plain text, never templates.
	TokenParams map[string]string `json:"tokenParams,omitempty"`
}

// reservedTokenParams are token request fields Core sets.
var reservedTokenParams = map[string]bool{"grant_type": true, "code": true, "redirect_uri": true, "refresh_token": true,
	"client_id": true, "client_secret": true, "code_verifier": true, "scope": true}

// CredentialAuthTypes are the auth entries a credential type may use.
var CredentialAuthTypes = []string{"bearer", "header", "basic", "query", "body", "token-exchange", "hmac", "jwt", "aws-sigv4", "azure-shared-key", "snowflake-jwt"}

// Node is a Builder node: one entry in the node panel, with operations
// grouped by resource, or a trigger.
type Node struct {
	ID          string           `json:"id"`
	Version     int              `json:"version,omitempty"`
	Title       string           `json:"title"`
	Description string           `json:"description,omitempty"`
	Icon        string           `json:"icon,omitempty"`
	Group       string           `json:"group,omitempty"`
	Credentials []NodeCredential `json:"credentials,omitempty"`
	// Request holds defaults every operation's request starts from.
	Request *Request `json:"request,omitempty"`
	// Parameters are shared by every operation.
	Parameters []NodeParam  `json:"parameters,omitempty"`
	Operations []Operation  `json:"operations,omitempty"`
	Trigger    *NodeTrigger `json:"trigger,omitempty"`
}

// NodeVersion is a node's version, 1 when it gives none.
func (n Node) NodeVersion() int { return max(n.Version, 1) }

// NodeCredential is a credential slot: Types are the plugin's credential
// types by id, Core's built-in credential types, or connection for the
// plugin's own connection.
type NodeCredential struct {
	Name     string   `json:"name"`
	Label    string   `json:"label,omitempty"`
	Types    []string `json:"types"`
	Required bool     `json:"required,omitempty"`
}

// BuiltinCredentialTypes are Core's credential types a slot may name.
var BuiltinCredentialTypes = []string{"api_key", "bearer_token", "basic_auth", "header_auth", "oauth2"}

// NodeParam is one of a node's parameters: Core's node parameter, plus
// choices loaded from the service, a collapsed Options section and where
// a declarative request sends the value.
type NodeParam struct {
	Name        string           `json:"name"`
	Label       string           `json:"label"`
	Type        string           `json:"type"`
	Description string           `json:"description,omitempty"`
	Required    bool             `json:"required,omitempty"`
	Default     any              `json:"default,omitempty"`
	Placeholder string           `json:"placeholder,omitempty"`
	Options     []NodeOption     `json:"options,omitempty"`
	OptionsFrom *OptionsFrom     `json:"optionsFrom,omitempty"`
	Search      bool             `json:"search,omitempty"`
	DependsOn   []string         `json:"dependsOn,omitempty"`
	ShowWhen    map[string][]any `json:"showWhen,omitempty"`
	Advanced    bool             `json:"advanced,omitempty"`
	Send        *Send            `json:"send,omitempty"`
	// Fields are a list's row fields.
	Fields []NodeParam `json:"fields,omitempty"`
}

// NodeParamTypes are the parameter types a plugin node may use.
var NodeParamTypes = []string{"string", "number", "boolean", "options", "multiOptions", "json", "code", "list", "keyValues", "dateTime", "color"}

// NodeOption is a fixed choice; in JSON a string or {value, label,
// description}.
type NodeOption struct {
	Value       string `json:"value"`
	Label       string `json:"label,omitempty"`
	Description string `json:"description,omitempty"`
}

// UnmarshalJSON takes a plain string as a choice whose label is its value.
func (o *NodeOption) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*o = NodeOption{Value: s}
		return nil
	}
	type plain NodeOption
	var p plain
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return fmt.Errorf("option: %w", err)
	}
	*o = NodeOption(p)
	return nil
}

// OptionsFrom loads a parameter's choices as the person editing the node:
// a read handler returning {options: [{value, label}], cursor?}, or a
// request whose Items are mapped by Value and Label expressions over
// $item.
type OptionsFrom struct {
	Handler     string   `json:"handler,omitempty"`
	Request     *Request `json:"request,omitempty"`
	Items       string   `json:"items,omitempty"`
	Value       string   `json:"value,omitempty"`
	Label       string   `json:"label,omitempty"`
	Description string   `json:"description,omitempty"`
}

// Send says where a declarative request puts a parameter's value: In is
// query, body, header or path; Name defaults to the parameter's name;
// Type converts it (string, number, boolean or json).
type Send struct {
	In   string `json:"in"`
	Name string `json:"name,omitempty"`
	Type string `json:"type,omitempty"`
}

// SendTargets are where a parameter may be sent.
var SendTargets = []string{"query", "body", "header", "path"}

// Request is a declarative HTTP request. Every string may hold {{ }}
// expressions over $parameter, $json, $item, $credential (non-secret
// fields only), $node and $execution.
type Request struct {
	Method  string            `json:"method,omitempty"`
	BaseURL string            `json:"baseUrl,omitempty"`
	URL     string            `json:"url,omitempty"`
	Query   map[string]any    `json:"query,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    any               `json:"body,omitempty"`
	// BodyType is json (the default), form or text.
	BodyType string `json:"bodyType,omitempty"`
}

// Response maps a declarative request's response to items: Items is a
// path into it (body.data.list) or an expression over $response; Map an
// expression or object template per item over $item and $response.
type Response struct {
	Items      string          `json:"items,omitempty"`
	Map        any             `json:"map,omitempty"`
	Errors     *ResponseErrors `json:"errors,omitempty"`
	Pagination *Pagination     `json:"pagination,omitempty"`
}

// ResponseErrors fail a request whose answer When is true for, with
// Message, beyond a status of 400 or more.
type ResponseErrors struct {
	When    string `json:"when"`
	Message string `json:"message,omitempty"`
}

// Pagination follows further pages: offset and page send a number (from
// Start, by Step or by the page's item count), cursor sends the value at
// Cursor, nextUrl requests the address at Next and linkHeader the Link
// header's rel=next. While is an expression that must stay true; Max
// bounds the pages (at most 1000).
type Pagination struct {
	Type   string `json:"type"`
	Send   *Send  `json:"send,omitempty"`
	Cursor string `json:"cursor,omitempty"`
	Next   string `json:"next,omitempty"`
	Start  int    `json:"start,omitempty"`
	Step   int    `json:"step,omitempty"`
	While  string `json:"while,omitempty"`
	Max    int    `json:"max,omitempty"`
}

// PaginationTypes are the ways a response is paged.
var PaginationTypes = []string{"offset", "page", "cursor", "nextUrl", "linkHeader"}

// Operation is one thing a node does. Action is read, write or infra
// (changes infrastructure: an Approval on every run).
type Operation struct {
	ID          string      `json:"id"`
	Resource    string      `json:"resource,omitempty"`
	Title       string      `json:"title"`
	Description string      `json:"description,omitempty"`
	Action      string      `json:"action"`
	Parameters  []NodeParam `json:"parameters,omitempty"`
	Request     *Request    `json:"request,omitempty"`
	Response    *Response   `json:"response,omitempty"`
	Handler     string      `json:"handler,omitempty"`
	// Mode is perItem (the default: one request per item) or once.
	Mode string `json:"mode,omitempty"`
	// Batch bounds concurrent requests (Size) and spaces groups of them
	// (Interval, a duration).
	Batch         *Batch    `json:"batch,omitempty"`
	Approval      *Approval `json:"approval,omitempty"`
	WorkspaceRole string    `json:"workspaceRole,omitempty"`
	// Right, EnabledBy and Change guard an infra handler operation as API
	// 11 guards a handler, checked for the run's owner (API 12,
	// api12nodes.go).
	Right     string `json:"right,omitempty"`
	EnabledBy string `json:"enabledBy,omitempty"`
	Change    bool   `json:"change,omitempty"`
}

// Batch limits a declarative operation's request rate.
type Batch struct {
	Size     int    `json:"size,omitempty"`
	Interval string `json:"interval,omitempty"`
}

// Actions are what an operation may do.
var Actions = []string{"read", "write", "infra"}

// NodeTrigger starts Flows: exactly one of Poll, Webhook or Event.
type NodeTrigger struct {
	Poll    *PollTrigger    `json:"poll,omitempty"`
	Webhook *WebhookTrigger `json:"webhook,omitempty"`
	// Event is one of the plugin's API 4 events.
	Event string `json:"event,omitempty"`
}

// PollTrigger asks the service for new items every Every (at least 1m;
// 5m by default): a read handler given {parameters, state, first} that
// returns {items, state}, or a request whose items Core tells apart by
// Dedupe (a key path) or Since (a timestamp path).
type PollTrigger struct {
	Every    string    `json:"every,omitempty"`
	Handler  string    `json:"handler,omitempty"`
	Request  *Request  `json:"request,omitempty"`
	Response *Response `json:"response,omitempty"`
	Dedupe   string    `json:"dedupe,omitempty"`
	Since    string    `json:"since,omitempty"`
}

// Interval is how often the trigger polls by default.
func (p PollTrigger) Interval() time.Duration {
	if d, err := time.ParseDuration(p.Every); err == nil && d >= time.Minute {
		return d
	}
	return 5 * time.Minute
}

// WebhookTrigger gives each trigger node its own address and secret,
// verified as Webhook is. Handler may reshape a request into items;
// Subscribe and Unsubscribe register the address with the service.
type WebhookTrigger struct {
	Verify      string `json:"verify"`
	Header      string `json:"header,omitempty"`
	Prefix      string `json:"prefix,omitempty"`
	Encoding    string `json:"encoding,omitempty"`
	Format      string `json:"format,omitempty"`
	Handler     string `json:"handler,omitempty"`
	Subscribe   string `json:"subscribe,omitempty"`
	Unsubscribe string `json:"unsubscribe,omitempty"`
}

// NodeType is a plugin node's type name in a Flow's graph.
func NodeType(plugin, node string) string { return "plugin:" + plugin + ":" + node }

// ParseNodeType splits a plugin node's type name.
func ParseNodeType(t string) (plugin, node string, ok bool) {
	rest, ok := strings.CutPrefix(t, "plugin:")
	if !ok {
		return "", "", false
	}
	plugin, node, ok = strings.Cut(rest, ":")
	return plugin, node, ok && plugin != "" && node != ""
}

// CredentialTypeName is a plugin credential type's name in Core.
func CredentialTypeName(plugin, id string) string { return "plugin:" + plugin + ":" + id }

// NodeByID finds a declared node.
func (m *Manifest) NodeByID(id string) (Node, bool) {
	for _, n := range m.Nodes {
		if n.ID == id {
			return n, true
		}
	}
	return Node{}, false
}

// Operation finds a node's operation; a node with one operation has it
// whatever id is asked for, so a trigger or a lone operation needs none.
func (n Node) Operation(id string) (Operation, bool) {
	if len(n.Operations) == 1 && id == "" {
		return n.Operations[0], true
	}
	for _, o := range n.Operations {
		if o.ID == id {
			return o, true
		}
	}
	return Operation{}, false
}

// Credential finds a plugin's credential type.
func (m *Manifest) Credential(id string) (CredentialType, bool) {
	for _, c := range m.Credentials {
		if c.ID == id {
			return c, true
		}
	}
	return CredentialType{}, false
}

// DefaultAction is an operation's action when it gives none: reads stay
// reads, and writes of plugins that run infrastructure are infra.
func (m *Manifest) DefaultAction(o Operation) string {
	if o.Action != "" {
		return o.Action
	}
	if h, ok := m.Handlers[o.Handler]; ok && h.Mode == "read" {
		return "read"
	}
	if o.Request != nil && (o.Request.Method == "" || strings.EqualFold(o.Request.Method, "GET")) {
		return "read"
	}
	if InfraCategories[m.Category] {
		return "infra"
	}
	return "write"
}

// InfraCategories are the plugin categories whose writes change
// infrastructure.
var InfraCategories = map[string]bool{"dns": true, "storage": true, "cloud": true, "security": true, "access": true, "identity": true}

var (
	nodeIDPattern  = regexp.MustCompile(`^[a-z][a-zA-Z0-9-]{0,39}$`)
	paramPattern   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
	lucidePattern  = regexp.MustCompile(`^lucide:[a-z0-9-]{1,40}$`)
	exprPattern    = regexp.MustCompile(`\{\{([\s\S]*?)\}\}`)
	credRefPattern = regexp.MustCompile(`\$credential(?:\.([A-Za-z_][A-Za-z0-9_]*)|\[["']([^"']+)["']\])`)
	methods        = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD"}
)

// api7Problems checks icons, credential types and nodes.
func (m *Manifest) api7Problems(files map[string]bool, handler func(where, name, mode string), fields func(where string, list []Field) map[string]Field, bad func(string, ...any)) {
	uses := m.Icon != "" || len(m.Credentials) > 0 || len(m.Nodes) > 0
	for name, h := range m.Handlers {
		if h.Mode == "node" {
			uses = true
			if m.API >= 7 && (h.Approval != nil || h.StepUp) {
				bad("handler %q: node handlers are gated by their operation's action and approval, not stepUp or their own approval", name)
			}
		}
	}
	if !uses {
		return
	}
	if m.API < 7 {
		bad("icon, credentials, nodes and node handlers need api 7")
		return
	}
	if m.Icon != "" {
		m.iconProblems("icon", m.Icon, files, bad)
	}
	egress := m.egressTargets()
	if len(m.Credentials) > 20 {
		bad("credentials: up to 20 types")
	}
	creds := map[string]CredentialType{}
	for _, c := range m.Credentials {
		w := "credential " + strconv.Quote(c.ID)
		if !nodeIDPattern.MatchString(c.ID) || creds[c.ID].ID != "" {
			bad("%s: ids are unique, start with a lowercase letter and use letters, digits and hyphens", w)
		}
		creds[c.ID] = c
		if strings.TrimSpace(c.Title) == "" || len(c.Title) > 60 {
			bad("%s: title is required, up to 60 characters", w)
		}
		m.credentialProblems(w, c, egress, fields, bad)
	}
	if len(m.Nodes) > 50 {
		bad("nodes: up to 50")
	}
	seen := map[string]bool{}
	for _, n := range m.Nodes {
		w := "node " + strconv.Quote(n.ID)
		if !nodeIDPattern.MatchString(n.ID) || seen[n.ID] {
			bad("%s: ids are unique, start with a lowercase letter and use letters, digits and hyphens", w)
		}
		seen[n.ID] = true
		m.nodeProblems(w, n, creds, egress, files, handler, bad)
	}
}

// egressTargets are the egress entries' targets, as written.
func (m *Manifest) egressTargets() map[string]bool {
	out := map[string]bool{}
	for _, e := range m.Egress {
		target, _, _ := strings.Cut(e, " via ")
		target, _, _ = strings.Cut(target, " pin ")
		out[target] = true
	}
	return out
}

func (m *Manifest) iconProblems(w, icon string, files map[string]bool, bad func(string, ...any)) {
	if lucidePattern.MatchString(icon) {
		return
	}
	if !strings.HasSuffix(icon, ".svg") || strings.Contains(icon, "\\") || strings.HasPrefix(icon, "/") || strings.Contains(icon, "..") {
		bad("%s: an .svg file inside the plugin, or lucide:<name>", w)
		return
	}
	if files != nil && !files[icon] {
		bad("%s: %s is not in the plugin", w, icon)
	}
}

func (m *Manifest) credentialProblems(w string, c CredentialType, egress map[string]bool, fields func(string, []Field) map[string]Field, bad func(string, ...any)) {
	f := fields(w, c.Fields)
	for _, x := range c.Fields {
		if !fieldTypes[x.Type] {
			bad("%s field %q: type is text, url, secret, number, select, textarea, boolean or email", w, x.ID)
		}
		if x.ID == "allowedHosts" || (c.OAuth2 != nil && (x.ID == "clientId" || x.ID == "clientSecret")) {
			bad("%s field %q: Core sets this field", w, x.ID)
		}
	}
	if len(c.Hosts) == 0 || len(c.Hosts) > 10 {
		bad("%s: hosts names 1-10 hosts it is sent to", w)
	}
	for _, h := range c.Hosts {
		credentialHostProblems(w, h, f, egress, bad)
	}
	switch {
	case c.OAuth2 != nil && len(c.Auth) > 0:
		bad("%s: give auth or oauth2, not both", w)
	case c.OAuth2 == nil && len(c.Auth) == 0:
		bad("%s: say how Core sends it, with auth or oauth2", w)
	}
	credentialAuthProblems(w, c, f, bad)
	if o := c.OAuth2; o != nil {
		ow := w + " oauth2"
		grant := o.Grant
		if grant == "" {
			grant = "authorization_code"
		}
		if grant != "authorization_code" && grant != "client_credentials" {
			bad("%s: grant is authorization_code or client_credentials", ow)
		}
		m.oauthTemplateProblems(ow, "authUrl", o.AuthURL, grant == "authorization_code", f, bad)
		m.oauthTemplateProblems(ow, "tokenUrl", o.TokenURL, true, f, bad)
		if len(o.Scopes) > 50 {
			bad("%s: up to 50 scopes", ow)
		}
		m.scopeProblems(ow, o.Scopes, f, bad)
		if o.TokenPrefix != "" && !tokenPrefixPattern.MatchString(o.TokenPrefix) {
			bad("%s: tokenPrefix is a word of up to 40 letters, digits, dots, hyphens and underscores, such as Zoho-oauthtoken", ow)
		}
		if h := o.TokenHeader; h != "" && (!headerPattern.MatchString(h) || slices.ContainsFunc([]string{"host", "cookie", "content-length", "content-type", "transfer-encoding", "connection"}, func(r string) bool { return strings.EqualFold(r, h) })) {
			bad("%s: tokenHeader is a header name of letters, digits and hyphens, such as X-Shopify-Access-Token", ow)
		}
		if len(o.TokenParams) > 10 {
			bad("%s: up to 10 tokenParams", ow)
		}
		for k, v := range o.TokenParams {
			switch {
			case !paramNamePattern.MatchString(k):
				bad("%s: tokenParams %q: a name of letters, digits, hyphens and underscores", ow, k)
			case reservedTokenParams[k]:
				bad("%s: tokenParams %q: Core sets this field", ow, k)
			case len(v) > 200 || strings.ContainsAny(v, "{}\r\n"):
				bad("%s: tokenParams %q: a fixed value of up to 200 characters, without {field}s", ow, k)
			}
		}
		if o.ClientAuth != "" && o.ClientAuth != "header" && o.ClientAuth != "body" {
			bad("%s: clientAuth is header or body", ow)
		}
		if _, err := url.ParseQuery(o.AuthParams); err != nil {
			bad("%s: authParams is a query string", ow)
		}
	}
	if c.Test != nil {
		m.requestProblems(w+" test", c.Test, nil, f, true, bad)
	}
}

// egressCovers reports whether a fixed host is an egress target; a
// *.domain host needs the same in egress.
func egressCovers(egress map[string]bool, host string) bool {
	if egress[host] {
		return true
	}
	// A *.domain entry covers the hosts under it, and narrower wildcards
	// (*.s3.amazonaws.com under *.amazonaws.com).
	for e := range egress {
		if WildcardHost(e) && HostMatches(e, host) {
			return true
		}
	}
	return false
}

func (m *Manifest) nodeProblems(w string, n Node, creds map[string]CredentialType, egress map[string]bool, files map[string]bool, handler func(where, name, mode string), bad func(string, ...any)) {
	if strings.TrimSpace(n.Title) == "" || len(n.Title) > 60 {
		bad("%s: title is required, up to 60 characters", w)
	}
	if len(n.Description) > 300 {
		bad("%s: description is up to 300 characters", w)
	}
	if n.Version < 0 || n.Version > 1000 {
		bad("%s: version is 1-1000", w)
	}
	if n.Icon != "" {
		m.iconProblems(w+" icon", n.Icon, files, bad)
	}
	if len(n.Group) > 40 {
		bad("%s: group is up to 40 characters", w)
	}
	credFields := map[string]Field{}
	slots := map[string]bool{}
	if len(n.Credentials) > 3 {
		bad("%s: up to 3 credential slots", w)
	}
	for _, s := range n.Credentials {
		sw := w + " credential " + strconv.Quote(s.Name)
		if !paramPattern.MatchString(s.Name) || slots[s.Name] {
			bad("%s: names are unique letters, digits and _", sw)
		}
		slots[s.Name] = true
		if len(s.Types) == 0 {
			bad("%s: types names the credential types it takes", sw)
		}
		for _, t := range s.Types {
			switch {
			case t == "connection":
				if len(m.Connection.Fields) == 0 {
					bad("%s: connection: the plugin has no connection", sw)
				}
			case slices.Contains(BuiltinCredentialTypes, t):
			case creds[t].ID != "":
				for _, f := range creds[t].Fields {
					credFields[f.ID] = f
				}
			default:
				bad("%s: %q is not one of the plugin's credential types, %s or connection", sw, t, strings.Join(BuiltinCredentialTypes, ", "))
			}
		}
	}
	shared := m.paramProblems(w, n.Parameters, nil, handler, bad)
	if n.Request != nil {
		m.requestProblems(w+" request", n.Request, shared, credFields, false, bad)
	}
	if n.Trigger != nil {
		if len(n.Operations) > 0 {
			bad("%s: a trigger node has no operations", w)
		}
		m.triggerProblems(w+" trigger", n, shared, credFields, handler, bad)
		return
	}
	if len(n.Operations) == 0 || len(n.Operations) > 100 {
		bad("%s: declare 1-100 operations", w)
	}
	ops := map[string]bool{}
	for _, o := range n.Operations {
		ow := w + " operation " + strconv.Quote(o.ID)
		if !nodeIDPattern.MatchString(o.ID) || ops[o.ID] {
			bad("%s: ids are unique, start with a lowercase letter and use letters, digits and hyphens", ow)
		}
		ops[o.ID] = true
		if strings.TrimSpace(o.Title) == "" || len(o.Title) > 60 {
			bad("%s: title is required, up to 60 characters", ow)
		}
		if len(o.Resource) > 40 {
			bad("%s: resource is up to 40 characters", ow)
		}
		if o.Action != "" && !slices.Contains(Actions, o.Action) {
			bad("%s: action is read, write or infra", ow)
		}
		if o.Mode != "" && o.Mode != "perItem" && o.Mode != "once" {
			bad("%s: mode is perItem or once", ow)
		}
		if o.WorkspaceRole != "" && !contains(WorkspaceRoles, o.WorkspaceRole) {
			bad("%s: workspaceRole is operator or admin", ow)
		}
		if a := o.Approval; a != nil {
			if m.DefaultAction(o) == "read" {
				bad("%s: approval is for write and infra operations", ow)
			}
			// A Flow asks the approvers the operation names, never whoever
			// started the run; a when handler is for a page's calls.
			if a.Approvers != "admins" && a.Approvers != "workspace-admins" && !(strings.HasPrefix(a.Approvers, "group:") && len(a.Approvers) > 6 && len(a.Approvers) <= 86) {
				bad("%s: approval approvers are admins, workspace-admins or group:<name>", ow)
			}
			if a.When != "" {
				bad("%s: an operation's approval has no when; every run is approved", ow)
			}
			if d, err := time.ParseDuration(a.Expires); a.Expires != "" && (err != nil || d < 5*time.Minute || d > 30*24*time.Hour) {
				bad("%s: approval expires is a duration from 5m to 720h", ow)
			}
		}
		if b := o.Batch; b != nil {
			if b.Size < 0 || b.Size > 16 {
				bad("%s: batch size is 1-16", ow)
			}
			if d, err := time.ParseDuration(b.Interval); b.Interval != "" && (err != nil || d < 0 || d > time.Minute) {
				bad("%s: batch interval is a duration up to 1m", ow)
			}
		}
		own := m.paramProblems(ow, o.Parameters, shared, handler, bad)
		all := map[string]NodeParam{}
		for k, v := range shared {
			all[k] = v
		}
		for k, v := range own {
			all[k] = v
		}
		switch {
		case o.Handler != "" && (o.Request != nil || o.Response != nil):
			bad("%s: give a handler or a request, not both", ow)
		case o.Handler != "":
			handler(ow, o.Handler, "node")
			if !m.anySend(all) {
				break
			}
			bad("%s: send is for declarative requests; a handler gets every parameter", ow)
		case o.Request == nil && n.Request == nil:
			bad("%s: give a request or a handler", ow)
		default:
			r := mergeRequests(n.Request, o.Request)
			if r.URL == "" && r.BaseURL == "" {
				bad("%s: the request has no url", ow)
			}
			m.requestProblems(ow+" request", o.Request, all, credFields, false, bad)
			m.sendProblems(ow, all, r, bad)
			if o.Response != nil {
				m.responseProblems(ow+" response", o.Response, all, bad)
			}
		}
		// Hosts it reaches must be the plugin's.
		if o.Handler == "" {
			r := mergeRequests(n.Request, o.Request)
			m.hostProblems(ow, r, egress, slots, n.Credentials, creds, bad)
		}
	}
}

// anySend reports whether a parameter says where a request sends it.
func (m *Manifest) anySend(params map[string]NodeParam) bool {
	for _, p := range params {
		if p.Send != nil {
			return true
		}
	}
	return false
}

func (m *Manifest) paramProblems(w string, list []NodeParam, outer map[string]NodeParam, handler func(where, name, mode string), bad func(string, ...any)) map[string]NodeParam {
	if len(list) > 100 {
		bad("%s: up to 100 parameters", w)
	}
	seen := map[string]NodeParam{}
	for _, p := range list {
		pw := w + " parameter " + strconv.Quote(p.Name)
		_, dupOuter := outer[p.Name]
		if !paramPattern.MatchString(p.Name) || seen[p.Name].Name != "" || dupOuter || reservedParams[p.Name] {
			bad("%s: names are unique letters, digits and _, not operation or a node setting", pw)
		}
		seen[p.Name] = p
		if strings.TrimSpace(p.Label) == "" || len(p.Label) > 60 {
			bad("%s: label is required, up to 60 characters", pw)
		}
		if !slices.Contains(NodeParamTypes, p.Type) {
			bad("%s: type is %s", pw, strings.Join(NodeParamTypes, ", "))
		}
		if (p.Type == "options" || p.Type == "multiOptions") && len(p.Options) == 0 && p.OptionsFrom == nil {
			bad("%s: options and multiOptions need options or optionsFrom", pw)
		}
		if len(p.Options) > 500 {
			bad("%s: up to 500 options", pw)
		}
		if o := p.OptionsFrom; o != nil {
			if p.Type != "options" && p.Type != "multiOptions" {
				bad("%s: optionsFrom is for options and multiOptions", pw)
			}
			switch {
			case (o.Handler == "") == (o.Request == nil):
				bad("%s optionsFrom: give a handler or a request", pw)
			case o.Handler != "":
				handler(pw+" optionsFrom", o.Handler, "read")
			default:
				if o.Value == "" || o.Label == "" {
					bad("%s optionsFrom: a request maps each item with value and label", pw)
				}
			}
		} else if p.Search {
			bad("%s: search is for optionsFrom", pw)
		}
		if p.Type == "list" {
			if len(p.Fields) == 0 || len(p.Fields) > 20 {
				bad("%s: a list has 1-20 fields", pw)
			}
			m.paramProblems(pw, p.Fields, nil, handler, bad)
		} else if len(p.Fields) > 0 {
			bad("%s: fields are for lists", pw)
		}
		if s := p.Send; s != nil {
			if !slices.Contains(SendTargets, s.In) {
				bad("%s: send in is query, body, header or path", pw)
			}
			if s.Type != "" && !slices.Contains([]string{"string", "number", "boolean", "json"}, s.Type) {
				bad("%s: send type is string, number, boolean or json", pw)
			}
			if s.In == "header" && !headerPattern.MatchString(cmpOr(s.Name, p.Name)) {
				bad("%s: a header name is letters, digits and hyphens", pw)
			}
		}
		if len(p.Description) > 300 {
			bad("%s: description is up to 300 characters", pw)
		}
	}
	all := map[string]NodeParam{}
	for k, v := range outer {
		all[k] = v
	}
	for k, v := range seen {
		all[k] = v
	}
	for _, p := range list {
		pw := w + " parameter " + strconv.Quote(p.Name)
		for k := range p.ShowWhen {
			if _, ok := all[k]; !ok && k != "operation" && k != "resource" {
				bad("%s: showWhen names %q, which is not a parameter", pw, k)
			}
		}
		for _, k := range p.DependsOn {
			if _, ok := all[k]; !ok {
				bad("%s: dependsOn names %q, which is not a parameter", pw, k)
			}
		}
	}
	return seen
}

// reservedParams are node settings and selectors parameters cannot use.
var reservedParams = map[string]bool{"operation": true, "resource": true, "credential": true, "connection": true, "approvers": true, "approvalTimeout": true, "approverNotStarter": true}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// mergeRequests is an operation's request over its node's defaults.
func mergeRequests(base, over *Request) Request {
	var out Request
	if base != nil {
		out = *base
		out.Query = maps(base.Query)
		out.Headers = mapsS(base.Headers)
	}
	if over == nil {
		return out
	}
	if over.Method != "" {
		out.Method = over.Method
	}
	if over.BaseURL != "" {
		out.BaseURL = over.BaseURL
	}
	if over.URL != "" {
		out.URL = over.URL
	}
	if over.Body != nil {
		out.Body = over.Body
	}
	if over.BodyType != "" {
		out.BodyType = over.BodyType
	}
	for k, v := range over.Query {
		if out.Query == nil {
			out.Query = map[string]any{}
		}
		out.Query[k] = v
	}
	for k, v := range over.Headers {
		if out.Headers == nil {
			out.Headers = map[string]string{}
		}
		out.Headers[k] = v
	}
	return out
}

// MergeRequests is an operation's request over its node's defaults.
func MergeRequests(base, over *Request) Request { return mergeRequests(base, over) }

func maps(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func mapsS(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// requestProblems checks a request's method, body type, headers and
// expressions; credFields are the fields $credential may read.
func (m *Manifest) requestProblems(w string, r *Request, params map[string]NodeParam, credFields map[string]Field, needURL bool, bad func(string, ...any)) {
	if r == nil {
		return
	}
	if r.Method != "" && !slices.Contains(methods, strings.ToUpper(r.Method)) {
		bad("%s: method is %s", w, strings.Join(methods, ", "))
	}
	if r.BodyType != "" && r.BodyType != "json" && r.BodyType != "form" && r.BodyType != "text" {
		bad("%s: bodyType is json, form or text", w)
	}
	if needURL && r.URL == "" {
		bad("%s: url is required", w)
	}
	for k := range r.Headers {
		if !headerPattern.MatchString(k) || slices.Contains([]string{"host", "authorization", "cookie", "content-length", "transfer-encoding"}, strings.ToLower(k)) {
			bad("%s: header %q: a name of letters, digits and hyphens; Core sets Host, Authorization, Cookie and lengths", w, k)
		}
	}
	m.expressionProblems(w, r, credFields, bad)
}

// expressionProblems checks every {{ }} in v: balanced, and reading only
// non-secret credential fields.
func (m *Manifest) expressionProblems(w string, v any, credFields map[string]Field, bad func(string, ...any)) {
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case string:
			if strings.Count(t, "{{") != strings.Count(t, "}}") {
				bad("%s: %q has unbalanced {{ }}", w, t)
				return
			}
			for _, e := range exprPattern.FindAllStringSubmatch(t, -1) {
				if strings.TrimSpace(e[1]) == "" {
					bad("%s: an empty {{ }}", w)
				}
				for _, c := range credRefPattern.FindAllStringSubmatch(e[1], -1) {
					name := c[1] + c[2]
					if f, ok := credFields[name]; ok && f.Type == "secret" {
						bad("%s: $credential.%s is a secret; Core adds secrets to requests through auth, and expressions never see them", w, name)
					}
				}
			}
		case *Request:
			if t == nil {
				return
			}
			walk(t.BaseURL)
			walk(t.URL)
			for _, q := range t.Query {
				walk(q)
			}
			for _, h := range t.Headers {
				walk(h)
			}
			walk(t.Body)
		case map[string]any:
			for _, e := range t {
				walk(e)
			}
		case []any:
			for _, e := range t {
				walk(e)
			}
		case map[string]string:
			for _, e := range t {
				walk(e)
			}
		}
	}
	walk(v)
}

func (m *Manifest) sendProblems(w string, params map[string]NodeParam, r Request, bad func(string, ...any)) {
	for _, p := range params {
		if p.Send == nil {
			continue
		}
		if p.Send.In == "path" && !strings.Contains(r.URL, "{"+cmpOr(p.Send.Name, p.Name)+"}") {
			bad("%s parameter %q: send in path needs {%s} in the url", w, p.Name, cmpOr(p.Send.Name, p.Name))
		}
		if p.Send.In == "body" && strings.EqualFold(r.Method, "GET") {
			bad("%s parameter %q: a GET request has no body", w, p.Name)
		}
	}
}

func (m *Manifest) responseProblems(w string, r *Response, params map[string]NodeParam, bad func(string, ...any)) {
	m.expressionProblems(w, map[string]any{"items": r.Items, "map": r.Map}, nil, bad)
	if e := r.Errors; e != nil && strings.TrimSpace(e.When) == "" {
		bad("%s errors: when is required", w)
	}
	if p := r.Pagination; p != nil {
		pw := w + " pagination"
		if !slices.Contains(PaginationTypes, p.Type) {
			bad("%s: type is %s", pw, strings.Join(PaginationTypes, ", "))
		}
		switch p.Type {
		case "offset", "page", "cursor":
			if p.Send == nil || !slices.Contains([]string{"query", "body", "header"}, p.Send.In) || p.Send.Name == "" {
				bad("%s: send says where the %s goes, with in (query, body or header) and name", pw, p.Type)
			}
		}
		if p.Type == "cursor" && p.Cursor == "" {
			bad("%s: cursor is the path of the next cursor in the response", pw)
		}
		if p.Type == "nextUrl" && p.Next == "" {
			bad("%s: next is the path of the next page's address in the response", pw)
		}
		if p.Max < 0 || p.Max > 1000 {
			bad("%s: max is 1-1000 pages", pw)
		}
		m.expressionProblems(pw, p.While, nil, bad)
	}
}

// hostProblems checks that a declarative request's fixed host is one the
// plugin or its credentials may reach.
func (m *Manifest) hostProblems(w string, r Request, egress map[string]bool, slots map[string]bool, nc []NodeCredential, creds map[string]CredentialType, bad func(string, ...any)) {
	target := r.URL
	if r.BaseURL != "" && !strings.Contains(r.URL, "://") {
		target = r.BaseURL
	}
	if strings.Contains(target, "{{") {
		// Built from the credential or a parameter: checked at run time.
		return
	}
	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		bad("%s: the request's url (or baseUrl) is an absolute address", w)
		return
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		bad("%s: the request's address is http or https", w)
	}
	if egress[u.Host] || egress[u.Hostname()] {
		return
	}
	for _, s := range nc {
		for _, t := range s.Types {
			for _, h := range creds[t].Hosts {
				if h == u.Host || strings.HasPrefix(h, "*.") && strings.HasSuffix(u.Hostname(), h[1:]) {
					return
				}
			}
		}
	}
	bad("%s: %s is not in egress", w, u.Host)
}

func (m *Manifest) triggerProblems(w string, n Node, params map[string]NodeParam, credFields map[string]Field, handler func(where, name, mode string), bad func(string, ...any)) {
	t := n.Trigger
	count := 0
	if t.Poll != nil {
		count++
	}
	if t.Webhook != nil {
		count++
	}
	if t.Event != "" {
		count++
	}
	if count != 1 {
		bad("%s: give exactly one of poll, webhook or event", w)
		return
	}
	switch {
	case t.Poll != nil:
		p := t.Poll
		if d, err := time.ParseDuration(p.Every); p.Every != "" && (err != nil || d < time.Minute || d > 24*time.Hour) {
			bad("%s poll: every is a duration from 1m to 24h", w)
		}
		switch {
		case (p.Handler == "") == (p.Request == nil && n.Request == nil):
			bad("%s poll: give a handler or a request", w)
		case p.Handler != "":
			handler(w+" poll", p.Handler, "read")
			if p.Dedupe != "" || p.Since != "" || p.Response != nil {
				bad("%s poll: dedupe, since and response are for requests; a handler keeps its own state", w)
			}
		default:
			m.requestProblems(w+" poll request", p.Request, params, credFields, false, bad)
			if p.Response != nil {
				m.responseProblems(w+" poll response", p.Response, params, bad)
			}
			if p.Dedupe == "" && p.Since == "" {
				bad("%s poll: dedupe or since tells new items from ones already seen", w)
			}
		}
	case t.Webhook != nil:
		h := t.Webhook
		if !contains(Verifications, h.Verify) {
			bad("%s webhook: verify is %s", w, strings.Join(Verifications, ", "))
		}
		if h.Header != "" && !headerPattern.MatchString(h.Header) {
			bad("%s webhook: header is a header name", w)
		}
		if h.Verify == "hmac-sha1" && h.Header == "" {
			bad("%s webhook: hmac-sha1 needs the header that carries the signature", w)
		}
		if h.Encoding != "" && h.Encoding != "hex" && h.Encoding != "base64" {
			bad("%s webhook: encoding is hex or base64", w)
		}
		for name, v := range map[string]string{"handler": h.Handler, "subscribe": h.Subscribe, "unsubscribe": h.Unsubscribe} {
			if v != "" {
				handler(w+" webhook "+name, v, map[string]string{"handler": "read", "subscribe": "write", "unsubscribe": "write"}[name])
			}
		}
		if (h.Subscribe == "") != (h.Unsubscribe == "") {
			bad("%s webhook: subscribe and unsubscribe go together", w)
		}
	default:
		if _, ok := m.Event(t.Event); !ok {
			bad("%s: event %q is not one of the plugin's events", w, t.Event)
		}
	}
}

// ErrNoNode is a node type that is not among the installed plugins'.
var ErrNoNode = errors.New("the plugin node is not installed")

// iconElements are the SVG elements an icon may use: shapes, groups,
// gradients and clips; never scripts, foreign objects, images or links.
var iconElements = map[string]bool{"svg": true, "g": true, "path": true, "circle": true, "ellipse": true, "rect": true, "line": true,
	"polyline": true, "polygon": true, "defs": true, "lineargradient": true, "radialgradient": true, "stop": true, "title": true,
	"desc": true, "clippath": true, "mask": true, "use": true, "symbol": true}

// MaxIconBytes bounds an icon's size.
const MaxIconBytes = 64 << 10

// CheckIcon checks a plugin's SVG icon is safe to draw: an svg of shapes,
// with no scripts, event handlers, foreign objects, external references or
// document types. Core serves icons as images only, too.
func CheckIcon(b []byte) error {
	if len(b) > MaxIconBytes {
		return fmt.Errorf("an icon is at most %d KiB", MaxIconBytes>>10)
	}
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = true
	root := true
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("the icon is not valid SVG: %v", err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			return errors.New("an icon has no document type or entities")
		case xml.ProcInst:
			if t.Target != "xml" {
				return errors.New("an icon has no processing instructions")
			}
		case xml.StartElement:
			name := strings.ToLower(t.Name.Local)
			if root && name != "svg" {
				return errors.New("an icon is an <svg>")
			}
			root = false
			if !iconElements[name] {
				return fmt.Errorf("an icon cannot use <%s>", t.Name.Local)
			}
			for _, a := range t.Attr {
				an, v := strings.ToLower(a.Name.Local), strings.ToLower(strings.Join(strings.Fields(a.Value), ""))
				switch {
				case strings.HasPrefix(an, "on"):
					return fmt.Errorf("an icon has no event handlers (%s)", a.Name.Local)
				case an == "href" && !strings.HasPrefix(a.Value, "#"):
					return errors.New("an icon links only to its own parts (#id)")
				case strings.Contains(v, "javascript:") || strings.Contains(v, "data:") || strings.Contains(v, "@import"):
					return errors.New("an icon cannot load anything")
				case strings.Contains(v, "url(") && !strings.Contains(v, "url(#"):
					return errors.New("an icon refers only to its own gradients and clips")
				}
			}
		}
	}
	if root {
		return errors.New("an icon is an <svg>")
	}
	return nil
}

// Icons are the SVG files the plugin and its nodes use as icons.
func (m *Manifest) Icons() []string {
	var out []string
	add := func(icon string) {
		if icon != "" && !strings.HasPrefix(icon, "lucide:") && !slices.Contains(out, icon) {
			out = append(out, icon)
		}
	}
	add(m.Icon)
	for _, n := range m.Nodes {
		add(n.Icon)
	}
	return out
}

// grants7 are what an API 7 plugin is allowed: its credential types and
// the hosts they are sent to, and its nodes' changes, so an update that
// widens them asks the administrator again.
func (m *Manifest) grants7() []string {
	var out []string
	for _, c := range m.Credentials {
		out = append(out, "credential:"+c.ID+":"+strings.Join(c.Hosts, ","))
	}
	for _, n := range m.Nodes {
		if n.Trigger != nil && n.Trigger.Webhook != nil {
			out = append(out, "node:"+n.ID+":webhook")
		}
		for _, o := range n.Operations {
			if a := m.DefaultAction(o); a != "read" {
				out = append(out, "node:"+n.ID+":"+o.ID+":"+a)
			}
		}
	}
	return out
}
